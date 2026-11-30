package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestOnTaskNodeSettledRewiresPendingDownstreamAndEmitsSerializedLand(t *testing.T) {
	t.Parallel()

	workerRes, _ := json.Marshal(TaskWorkerResult{
		TaskID:            "T1",
		Status:            TaskWorkerCompletedStatus,
		Head:              "1111111111111111111111111111111111111111",
		Worktree:          ".worktrees/super-auto/demo-task-t1",
		Branch:            "super-auto/demo-task-t1",
		IntegrationTree:   ".worktrees/super-auto/demo",
		IntegrationBranch: "super-auto/demo",
		SuiteCommand:      "true",
		BuildCommand:      "",
		Summary:           "implemented T1",
	})
	snap := wf.GraphSnapshot{
		Nodes: map[string]wf.GraphNodeView{
			"T1": {ID: "T1", Template: "task-worker", Status: wf.GraphNodeCompleted},
			"T2": {ID: "T2", Template: "task-worker", Status: wf.GraphNodeActive},
			"T3": {ID: "T3", Template: "task-worker", Status: wf.GraphNodePending},
			"T4": {ID: "T4", Template: "task-worker", Status: wf.GraphNodeActive},
		},
		Edges: []wf.EdgeSpec{
			{After: "T1", Node: "T3"},
			{After: "T1", Node: "T4"}, // already running; should not receive pending edge
			{After: "T2", Node: "T3"},
		},
	}

	delta, err := onTaskNodeSettled(snap, wf.SettledNode{
		ID:       "T1",
		Template: "task-worker",
		Class:    wf.Accepted,
		Result:   workerRes,
	})
	if err != nil {
		t.Fatalf("onTaskNodeSettled: %v", err)
	}
	if len(delta.Nodes) != 1 {
		t.Fatalf("Nodes = %+v, want 1 land-task node", delta.Nodes)
	}
	land := delta.Nodes[0]
	if land.ID != "T1-land" || land.Template != "land-task" || !slices.Equal(land.Writes, []string{"integration-branch"}) {
		t.Fatalf("unexpected land node: %+v", land)
	}
	wantEdges := []wf.EdgeSpec{
		{After: "T1", Node: "T1-land"},
		{After: "T1-land", Node: "T3"},
	}
	if !slices.Equal(delta.Edges, wantEdges) {
		t.Fatalf("Edges = %+v, want %+v", delta.Edges, wantEdges)
	}

	// RequirementConflict or non-Accepted settlement must NOT emit land-task.
	conflictRes, _ := json.Marshal(TaskWorkerResult{
		TaskID: "T1",
		Status: TaskRequirementConflictStatus,
		RequirementConflict: &RequirementConflict{
			Requirements: []ConflictGuarantee{{Ref: "R1", Guarantee: "g1"}, {Ref: "R2", Guarantee: "g2"}},
		},
	})
	deltaConflict, err := onTaskNodeSettled(snap, wf.SettledNode{
		ID: "T1", Template: "task-worker", Class: wf.Accepted, Result: conflictRes,
	})
	if err != nil || len(deltaConflict.Nodes) != 0 || len(deltaConflict.Edges) != 0 {
		t.Fatalf("conflict emitted unexpected delta: %+v %v", deltaConflict, err)
	}
	deltaFailed, err := onTaskNodeSettled(snap, wf.SettledNode{
		ID: "T1", Template: "task-worker", Class: wf.Blocked, Result: workerRes,
	})
	if err != nil || len(deltaFailed.Nodes) != 0 || len(deltaFailed.Edges) != 0 {
		t.Fatalf("failed settlement emitted unexpected delta: %+v %v", deltaFailed, err)
	}
}

func testGitCmd(t *testing.T, dir string, args ...string) string {
	t.Helper()
	argv := append([]string{"-C", dir, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)
	out, err := exec.Command("git", argv...).CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func testGitContinueRebase(t *testing.T, dir string) {
	t.Helper()
	cmd := exec.Command("git", "-C", dir, "-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false", "rebase", "--continue")
	cmd.Env = append(os.Environ(), "GIT_EDITOR=true")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git rebase --continue: %v\n%s", err, out)
	}
}

func setupLandRepo(t *testing.T, buildCmd string, secondAttemptFail bool) (repo, intTree, taskTree, branch, baseHead, taskHead string) {
	t.Helper()
	isolate(t)
	root := t.TempDir()
	repo = filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", "shared.txt")
	testGitCmd(t, repo, "commit", "-q", "-m", "base")

	intTree = ".worktrees/super-auto/demo"
	taskTree = ".worktrees/super-auto/demo-task-t2"
	branch = "super-auto/demo-task-t2"

	testGitCmd(t, repo, "worktree", "add", "-q", "-b", "super-auto/demo", filepath.Join(repo, intTree), "main")
	testGitCmd(t, repo, "worktree", "add", "-q", "-b", branch, filepath.Join(repo, taskTree), "main")

	// Advance integration branch with conflicting edit to shared.txt.
	if err := os.WriteFile(filepath.Join(repo, intTree, "shared.txt"), []byte("from-t1\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, filepath.Join(repo, intTree), "add", "shared.txt")
	testGitCmd(t, filepath.Join(repo, intTree), "commit", "-q", "-m", "t1 land")
	baseHead = testGitCmd(t, filepath.Join(repo, intTree), "rev-parse", "HEAD")

	// Conflicting edit on task branch.
	val := "from-t2\n"
	if secondAttemptFail {
		val = "from-t2-conflict\n"
	}
	if err := os.WriteFile(filepath.Join(repo, taskTree, "shared.txt"), []byte(val), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, filepath.Join(repo, taskTree), "add", "shared.txt")
	testGitCmd(t, filepath.Join(repo, taskTree), "commit", "-q", "-m", "t2 task")
	taskHead = testGitCmd(t, filepath.Join(repo, taskTree), "rev-parse", "HEAD")
	return repo, intTree, taskTree, branch, baseHead, taskHead
}

func runLandSub(t *testing.T, repo, intTree, taskTree, branch, taskHead, buildCmd string, rebaseHandler func(in wf.Instruction) (json.RawMessage, error)) (LandTaskResult, []wf.JournalRecord) {
	t.Helper()
	type (
		RunLand struct{}
		Done    struct{}
	)
	d := wf.New("land-harness")
	d.Param("slug")
	sg := wf.NewSpawnGraph[RunLand](d, func(wf.Ctx) (wf.GraphSpec, error) {
		return wf.GraphSpec{
			Nodes: []wf.NodeSpec{{
				ID:       "T2-land",
				Template: "land-task",
				Writes:   []string{"integration-branch"},
				Input: LandTaskInput{
					TaskID:            "T2",
					Worktree:          taskTree,
					Branch:            branch,
					Head:              taskHead,
					IntegrationTree:   intTree,
					IntegrationBranch: "super-auto/demo",
					SuiteCommand:      "true",
					BuildCommand:      buildCmd,
				},
			}},
		}, nil
	}).
		Template("land-task", landTaskChild()).
		Bounds(wf.GraphBounds{MaxNodes: 4, MaxDepth: 2, MaxExpandRounds: 2}).
		OnSiblingFailure(wf.ContinueSiblings)
	done := wf.NewTerminal[Done](d, wf.Success)
	sg.Join(wf.AllSettled(), sg.To(done, "settled"), sg.To(done, "partial"))

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(d, map[string]string{"slug": "demo"}, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	for range 64 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		in := ins[0]
		if in.Kind == wf.InstructionEnded {
			break
		}
		if in.Kind == wf.InstructionAgent {
			out, err := rebaseHandler(in)
			if err != nil {
				t.Fatalf("rebase handler: %v", err)
			}
			if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
				t.Fatalf("submit: %v", err)
			}
		}
	}
	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var res LandTaskResult
	for _, r := range recs {
		var d wf.ChildSettledData
		if r.Kind == wf.JournalChildSettled && json.Unmarshal(r.Data, &d) == nil && d.State == "RunLand" {
			if err := json.Unmarshal(d.Result, &res); err != nil {
				t.Fatalf("decode LandTaskResult: %v", err)
			}
		}
	}
	return res, recs
}

func TestLandTaskConflictTriggersDeterministicResetAndBoundedRebaseFix(t *testing.T) {
	t.Parallel()
	repo, intTree, taskTree, branch, baseHead, taskHead := setupLandRepo(t, "true", false)

	rebases := 0
	res, recs := runLandSub(t, repo, intTree, taskTree, branch, taskHead, "true", func(in wf.Instruction) (json.RawMessage, error) {
		rebases++
		if !strings.HasSuffix(in.State, "RebaseFix") {
			t.Fatalf("unexpected agent state %q (expected RebaseFix)", in.State)
		}
		wt := filepath.Join(repo, taskTree)
		_ = exec.Command("git", "-C", wt, "rebase", baseHead).Run()
		if err := os.WriteFile(filepath.Join(wt, "shared.txt"), []byte("from-t1\nfrom-t2\n"), 0o644); err != nil {
			return nil, err
		}
		testGitCmd(t, wt, "add", "shared.txt")
		testGitContinueRebase(t, wt)
		newHead := testGitCmd(t, wt, "rev-parse", "HEAD")
		return json.Marshal(RebaseFixOutput{Head: newHead, TestsPassed: true, Summary: "resolved merge conflict"})
	})
	if rebases != 1 {
		t.Fatalf("RebaseFix dispatches = %d, want 1", rebases)
	}
	if !res.Landed || res.TaskID != "T2" {
		t.Fatalf("LandTaskResult = %+v, want Landed=true", res)
	}
	if got := testGitCmd(t, filepath.Join(repo, intTree), "show", "HEAD:shared.txt"); got != "from-t1\nfrom-t2" {
		t.Errorf("integration branch shared.txt = %q, want both edits", got)
	}
	var resetRan bool
	for _, r := range recs {
		if r.Kind == wf.JournalTransition && r.State == "LandReset" {
			resetRan = true
		}
	}
	if !resetRan {
		t.Error("expected deterministic LandReset transition before RebaseFix")
	}
}

func TestLandTaskSecondFailureResetsAndStopsLandFailed(t *testing.T) {
	t.Parallel()
	repo, intTree, taskTree, branch, baseHead, taskHead := setupLandRepo(t, "false", true)

	rebases := 0
	res, recs := runLandSub(t, repo, intTree, taskTree, branch, taskHead, "false", func(in wf.Instruction) (json.RawMessage, error) {
		rebases++
		// Rebase without fixing the red build command ("false") so 2nd attempt fails BuildCheck.
		wt := filepath.Join(repo, taskTree)
		_ = exec.Command("git", "-C", wt, "rebase", baseHead).Run()
		if err := os.WriteFile(filepath.Join(wt, "shared.txt"), []byte("from-t1\nstill-broken\n"), 0o644); err != nil {
			return nil, err
		}
		testGitCmd(t, wt, "add", "shared.txt")
		testGitContinueRebase(t, wt)
		newHead := testGitCmd(t, wt, "rev-parse", "HEAD")
		return json.Marshal(RebaseFixOutput{Head: newHead, TestsPassed: true, Summary: "rebased"})
	})
	if rebases != 1 {
		t.Fatalf("RebaseFix dispatches = %d, want exactly 1 bounded retry", rebases)
	}
	if res.Landed {
		t.Fatalf("expected Landed=false after 2nd failure, got %+v", res)
	}
	// Integration branch HEAD must be deterministically reset back to baseHead.
	if head := testGitCmd(t, filepath.Join(repo, intTree), "rev-parse", "HEAD"); head != baseHead {
		t.Fatalf("integration branch left dirty at %s, want reset to %s", head, baseHead)
	}
	var terminals []string
	var resetKeys []string
	for _, r := range recs {
		var d wf.ChildSettledData
		if r.Kind == wf.JournalChildSettled && json.Unmarshal(r.Data, &d) == nil {
			terminals = append(terminals, d.Terminal)
		}
		if r.Kind == wf.JournalEffectIntent {
			var ei wf.EffectIntentData
			if json.Unmarshal(r.Data, &ei) == nil && strings.HasPrefix(ei.Effect.Key, "land-reset/") {
				resetKeys = append(resetKeys, ei.Effect.Key)
			}
		}
	}
	if !slices.Contains(terminals, "LandFailed") {
		t.Errorf("expected LandFailed terminal, got %v", terminals)
	}
	if !slices.Contains(resetKeys, "land-reset/T2/0") || !slices.Contains(resetKeys, "land-reset/T2/1") {
		t.Errorf("expected distinct LandReset attempt keys for visit 1 and visit 2, got %v", resetKeys)
	}
}
