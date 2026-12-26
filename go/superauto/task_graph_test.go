package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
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
	return runLandSubWithHandlers(t, repo, intTree, taskTree, branch, taskHead, buildCmd, git.Runtime(git.Config{}), rebaseHandler, nil)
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
		if gotKind := strings.TrimSpace(in.Inputs["FAILURE_KIND"]); gotKind != landFailureMergeConflict {
			t.Errorf("RebaseFix FAILURE_KIND = %q, want %q", gotKind, landFailureMergeConflict)
		}
		if diag := in.Inputs["DIAGNOSTICS"]; !strings.Contains(diag, "git.merge failed") {
			t.Errorf("RebaseFix DIAGNOSTICS = %q, want git.merge failure details", diag)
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

type failMergeGitRuntime struct {
	wf.AdapterRuntime
	mergeErr error
	fail     *atomic.Bool
}

func (f failMergeGitRuntime) Apply(workspace string, e wf.ExternalEffect) (json.RawMessage, error) {
	if e.Adapter == "git" && e.Op == "merge" && (f.fail == nil || f.fail.Load()) {
		return nil, f.mergeErr
	}
	return f.AdapterRuntime.Apply(workspace, e)
}

func runLandSubWithHandlers(t *testing.T, repo, intTree, taskTree, branch, taskHead, buildCmd string, gitRT wf.AdapterRuntime, agentHandler func(in wf.Instruction) (json.RawMessage, error), gateHandler func(x wf.Executor, runID wf.RunID, in wf.Instruction) error) (LandTaskResult, []wf.JournalRecord) {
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
		Template("land-task", landTaskChild().Def()).
		Bounds(wf.GraphBounds{MaxNodes: 4, MaxDepth: 2, MaxExpandRounds: 2}).
		OnSiblingFailure(wf.ContinueSiblings)
	done := wf.NewTerminal[Done](d, wf.Success)
	sg.Join(wf.AllSettled(), sg.To(done, "settled"), sg.To(done, "partial"))

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{shell.Runtime(shell.Config{}), gitRT} {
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
		switch in.Kind {
		case wf.InstructionAgent:
			out, err := agentHandler(in)
			if err != nil {
				t.Fatalf("agent handler: %v", err)
			}
			if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
				t.Fatalf("submit: %v", err)
			}
		case wf.InstructionHumanGate:
			if gateHandler == nil {
				t.Fatalf("unexpected gate %s: %s", in.State, in.Prompt)
			}
			if err := gateHandler(x, runID, in); err != nil {
				t.Fatalf("gate handler: %v", err)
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

func TestLandTaskInfraErrorSkipsRebaseFixAndGateAbortStopsLandBlocked(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		mergeErr error
	}{
		{
			name:     "erofs_ownership_marker",
			mergeErr: fmt.Errorf("git.merge: record ownership: open .git/worktrees/demo/workflow-merge-owner: read-only file system"),
		},
		{
			name:     "erofs_index_lock",
			mergeErr: fmt.Errorf("git merge --no-edit --no-ff abc: exit 128: fatal: Unable to create '.git/worktrees/demo/index.lock': Read-only file system"),
		},
		{
			name:     "eperm_ref_lock",
			mergeErr: fmt.Errorf("git merge --no-edit --no-ff abc: exit 128: fatal: cannot lock ref 'refs/heads/super-auto/demo': Operation not permitted"),
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo, intTree, taskTree, branch, _, taskHead := setupLandRepo(t, "true", false)
			rebases := 0
			gates := 0
			rt := failMergeGitRuntime{
				AdapterRuntime: git.Runtime(git.Config{}),
				mergeErr:       tc.mergeErr,
			}
			res, recs := runLandSubWithHandlers(t, repo, intTree, taskTree, branch, taskHead, "true", rt,
				func(in wf.Instruction) (json.RawMessage, error) {
					rebases++
					return nil, fmt.Errorf("RebaseFix must not be dispatched on infra failure (state=%s)", in.State)
				},
				func(x wf.Executor, runID wf.RunID, in wf.Instruction) error {
					gates++
					if !strings.HasSuffix(in.State, "LandInfraGate") {
						return fmt.Errorf("unexpected gate state %q", in.State)
					}
					if !slices.Equal(in.Answers, []string{string(LandInfraRetry), string(LandInfraAbort)}) {
						return fmt.Errorf("gate answers = %v, want [retry abort]", in.Answers)
					}
					return x.AnswerVisit(runID, wf.GateAnswer{Gate: in.State, Child: in.Child, Visit: in.Visit, Value: string(LandInfraAbort)})
				},
			)
			if rebases != 0 {
				t.Fatalf("RebaseFix dispatches = %d, want 0 on infra/sandbox error", rebases)
			}
			if gates != 1 {
				t.Fatalf("LandInfraGate offers = %d, want 1", gates)
			}
			if res.Landed {
				t.Fatalf("expected Landed=false on abort, got %+v", res)
			}
			if !strings.Contains(res.Reason, "infrastructure/sandbox error") {
				t.Errorf("LandTaskResult.Reason = %q, want infrastructure/sandbox error explanation", res.Reason)
			}
			var terminals []string
			var resetEffects []string
			var resetFailureKind string
			for _, r := range recs {
				var d wf.ChildSettledData
				if r.Kind == wf.JournalChildSettled && json.Unmarshal(r.Data, &d) == nil {
					terminals = append(terminals, d.Terminal)
				}
				if r.Kind == wf.JournalEffectIntent {
					var ei wf.EffectIntentData
					if json.Unmarshal(r.Data, &ei) == nil && strings.HasPrefix(ei.Effect.Key, "land-reset/") {
						resetEffects = append(resetEffects, ei.Effect.Key)
					}
				}
				if r.Kind == wf.JournalAccepted && r.State == "LandReset" {
					var ad wf.AcceptedData
					if json.Unmarshal(r.Data, &ad) == nil {
						var lr landResetOut
						if json.Unmarshal(ad.Output, &lr) == nil {
							resetFailureKind = lr.FailureKind
						}
					}
				}
			}
			if resetFailureKind != landFailureInfra {
				t.Errorf("LandReset FailureKind = %q, want %q", resetFailureKind, landFailureInfra)
			}
			if !slices.Contains(terminals, "LandBlocked") {
				t.Errorf("expected LandBlocked terminal, got %v", terminals)
			}
			if slices.Contains(terminals, "LandFailed") {
				t.Errorf("did not expect LandFailed terminal on infra error, got %v", terminals)
			}
			if len(resetEffects) != 0 {
				t.Errorf("expected no land-reset effects on infra error, got %v", resetEffects)
			}
		})
	}
}

func TestLandTaskInfraErrorGateRetryPreservesDownstreamNodes(t *testing.T) {
	t.Parallel()
	isolate(t)
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", "base.txt")
	testGitCmd(t, repo, "commit", "-q", "-m", "base")

	intTree := ".worktrees/super-auto/demo"
	intBranch := "super-auto/demo"
	testGitCmd(t, repo, "worktree", "add", "-q", "-b", intBranch, filepath.Join(repo, intTree), "main")
	baseSHA := testGitCmd(t, filepath.Join(repo, intTree), "rev-parse", "HEAD")

	type (
		RunGraph struct{}
		Done     struct{}
	)
	d := wf.New("land-retry-harness")
	d.Param("slug")
	specPath, err := form.Parse[form.RepoPath]("docs/spec.md")
	if err != nil {
		t.Fatal(err)
	}
	sg := wf.NewSpawnGraph[RunGraph](d, func(wf.Ctx) (wf.GraphSpec, error) {
		return buildInitialTaskGraph(DesignPlan{
			SpecPath: &specPath,
			Summary:  "two dependent tasks",
			Tasks: []TaskSpec{
				{ID: "T1", Title: "first", Goal: "write t1"},
				{ID: "T2", Title: "second", Goal: "write t2", After: []string{"T1"}},
			},
		}, "demo", intTree, intBranch, baseSHA, "true", ""), nil
	}).
		Template("task-worker", taskWorkerChild().Def()).
		Template("land-task", landTaskChild().Def()).
		Bounds(wf.GraphBounds{MaxNodes: 8, MaxDepth: 4, MaxExpandRounds: 4}).
		OnSiblingFailure(wf.ContinueSiblings).
		OnNodeSettled(onTaskNodeSettled)
	done := wf.NewTerminal[Done](d, wf.Success)
	sg.Join(wf.AllSettled(), sg.To(done, "settled"), sg.To(done, "partial"))

	var failMerge atomic.Bool
	failMerge.Store(true)
	rt := failMergeGitRuntime{
		AdapterRuntime: git.Runtime(git.Config{}),
		mergeErr:       fmt.Errorf("git.merge: record ownership: open .git/worktrees/demo/workflow-merge-owner: read-only file system"),
		fail:           &failMerge,
	}
	reg := wf.NewAdapters()
	for _, r := range []wf.AdapterRuntime{shell.Runtime(shell.Config{}), rt} {
		if err := reg.Register(r); err != nil {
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

	gates := 0
	rebases := 0
	var workers []string
	ended := false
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
			ended = true
			break
		}
		switch in.Kind {
		case wf.InstructionAgent:
			if strings.HasSuffix(in.State, "RebaseFix") {
				rebases++
				t.Fatalf("RebaseFix must not run on infra error: %+v", in)
			}
			taskID := strings.TrimSpace(in.Inputs["TASK_ID"])
			workers = append(workers, taskID)
			wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
			fname := taskID + ".txt"
			if err := os.WriteFile(filepath.Join(wt, fname), []byte(taskID+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			testGitCmd(t, wt, "add", fname)
			testGitCmd(t, wt, "commit", "-q", "-m", taskID)
			head := testGitCmd(t, wt, "rev-parse", "HEAD")
			out, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done " + taskID})
			if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
				t.Fatalf("submit %s: %v", taskID, err)
			}
		case wf.InstructionHumanGate:
			gates++
			if !strings.HasSuffix(in.State, "LandInfraGate") {
				t.Fatalf("unexpected gate: %+v", in)
			}
			// Simulate fixing the .git/sandbox permissions, then retry landing.
			failMerge.Store(false)
			if err := x.AnswerVisit(runID, wf.GateAnswer{Gate: in.State, Child: in.Child, Visit: in.Visit, Value: string(LandInfraRetry)}); err != nil {
				t.Fatalf("answer retry: %v", err)
			}
		}
	}
	if !ended {
		t.Fatal("run did not end")
	}
	if gates != 1 {
		t.Fatalf("LandInfraGate offers = %d, want 1", gates)
	}
	if rebases != 0 {
		t.Fatalf("RebaseFix dispatches = %d, want 0", rebases)
	}
	if !slices.Equal(workers, []string{"T1", "T2"}) {
		t.Fatalf("workers = %v, want [T1 T2] (T2 must not be dropped)", workers)
	}
	if got := testGitCmd(t, filepath.Join(repo, intTree), "show", "HEAD:T1.txt"); got != "T1" {
		t.Errorf("integration T1.txt = %q, want T1", got)
	}
	if got := testGitCmd(t, filepath.Join(repo, intTree), "show", "HEAD:T2.txt"); got != "T2" {
		t.Errorf("integration T2.txt = %q, want T2", got)
	}
	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range recs {
		if r.Kind == wf.JournalGraphNodeDropped {
			t.Fatalf("unexpected dropped SpawnGraph node after LandInfraGate retry: %s", string(r.Data))
		}
	}
}

func TestAssignFixGroupsFileOverlapBundling(t *testing.T) {
	t.Parallel()
	pA := form.MustParse[form.RepoPath]("a.go")
	pHub := form.MustParse[form.RepoPath]("hub.go")
	pB := form.MustParse[form.RepoPath]("b.go")
	pC := form.MustParse[form.RepoPath]("c.go")
	pDisjoint1 := form.MustParse[form.RepoPath]("disjoint/one.go")
	pDisjoint2 := form.MustParse[form.RepoPath]("disjoint/two.go")

	// Overlapping chain {a, hub} + {hub, b} + {b, c} must bundle into one fix task,
	// while disjoint files remain separate parallel fix tasks.
	findings := []ReportFinding{
		{Severity: SeverityBlocking, Location: "a.go:1", Paths: []form.Of[form.RepoPath]{pA, pHub}, Claim: "f0", Evidence: "e0"},
		{Severity: SeverityBlocking, Location: "disjoint/one.go:1", Paths: []form.Of[form.RepoPath]{pDisjoint1}, Claim: "d0", Evidence: "ed0"},
		{Severity: SeverityBlocking, Location: "hub.go:1", Paths: []form.Of[form.RepoPath]{pHub, pB}, Claim: "f1", Evidence: "e1"},
		{Severity: SeverityShouldFix, Location: "disjoint/two.go:1", Paths: []form.Of[form.RepoPath]{pDisjoint2}, Claim: "d1", Evidence: "ed1"},
		{Severity: SeverityShouldFix, Location: "b.go:1", Paths: []form.Of[form.RepoPath]{pB, pC}, Claim: "f2", Evidence: "e2"},
	}
	groups, byIdx := assignFixGroups(findings, 1)
	if len(groups) != 3 {
		t.Fatalf("groups = %d, want 3 (1 bundled overlap + 2 disjoint); got %+v", len(groups), groups)
	}
	if groups[0].TaskID != "fix-r1-1" || len(groups[0].Findings) != 3 {
		t.Errorf("groups[0] = %+v, want fix-r1-1 with 3 overlapping findings", groups[0])
	}
	if !slices.Equal(groups[0].Paths, []string{"a.go", "b.go", "c.go", "hub.go"}) {
		t.Errorf("groups[0].Paths = %v, want [a.go b.go c.go hub.go]", groups[0].Paths)
	}
	if groups[1].TaskID != "fix-r1-2" || !slices.Equal(groups[1].Paths, []string{"disjoint/one.go"}) {
		t.Errorf("groups[1] = %+v, want fix-r1-2 on disjoint/one.go", groups[1])
	}
	if groups[2].TaskID != "fix-r1-3" || !slices.Equal(groups[2].Paths, []string{"disjoint/two.go"}) {
		t.Errorf("groups[2] = %+v, want fix-r1-3 on disjoint/two.go", groups[2])
	}
	for idx, wantID := range map[int]string{0: "fix-r1-1", 2: "fix-r1-1", 4: "fix-r1-1", 1: "fix-r1-2", 3: "fix-r1-3"} {
		if byIdx[idx] != wantID {
			t.Errorf("byIdx[%d] = %q, want %q", idx, byIdx[idx], wantID)
		}
	}
}

func TestAssignFixGroupsCohesiveFileComponentsAndOverflow(t *testing.T) {
	t.Parallel()
	pHub := form.MustParse[form.RepoPath]("hub.go")

	// 11 findings on hub.go (plus 1 Nit that should be skipped) stay bundled in 1 cohesive fix task with 0 After edges.
	var findings []ReportFinding
	for i := range 11 {
		findings = append(findings, ReportFinding{
			Severity: SeverityBlocking,
			Location: fmt.Sprintf("hub.go:%d", i+1),
			Paths:    []form.Of[form.RepoPath]{pHub},
			Claim:    fmt.Sprintf("hub finding %d", i),
			Evidence: "ev",
		})
		if i == 2 {
			findings = append(findings, ReportFinding{
				Severity: SeverityNit,
				Location: "hub.go:99",
				Paths:    []form.Of[form.RepoPath]{pHub},
				Claim:    "nit",
				Evidence: "ev",
			})
		}
	}
	groups, byIdx := assignFixGroups(findings, 3)
	if len(groups) != 1 {
		t.Fatalf("groups = %d, want 1 cohesive group for hub.go", len(groups))
	}
	if groups[0].TaskID != "fix-r3-1" || len(groups[0].Findings) != 11 {
		t.Fatalf("groups[0] = %+v, want fix-r3-1 with all 11 findings", groups[0])
	}
	fgs := groupFindingsIntoFixTasks(findings, 3, "", "demo", "spec.md", "wt", "br", strings.Repeat("a", 40), "true", "")
	if len(fgs.Nodes) != 1 || len(fgs.Edges) != 0 {
		t.Fatalf("GraphSpec = %d nodes / %d edges, want 1 node / 0 edges", len(fgs.Nodes), len(fgs.Edges))
	}
	wantIndices := []int{0, 1, 2, 4, 5, 6, 7, 8, 9, 10, 11}
	if len(byIdx) != len(wantIndices) {
		t.Fatalf("len(byIdx) = %d, want %d (%v)", len(byIdx), len(wantIndices), byIdx)
	}
	for _, idx := range wantIndices {
		if byIdx[idx] != "fix-r3-1" {
			t.Errorf("byIdx[%d] = %q, want fix-r3-1", idx, byIdx[idx])
		}
	}
	if _, hasNit := byIdx[3]; hasNit {
		t.Errorf("Nit finding index 3 should not be assigned a fix task, got %q", byIdx[3])
	}

	// Overflow folding beyond MaxJudgeCap still maps every index to a valid fix-r{round}-{i} group.
	var overflow []ReportFinding
	for i := range MaxJudgeCap + 4 {
		p := form.MustParse[form.RepoPath](fmt.Sprintf("f%03d.go", i))
		overflow = append(overflow, ReportFinding{
			Severity: SeverityShouldFix,
			Location: fmt.Sprintf("f%03d.go:1", i),
			Paths:    []form.Of[form.RepoPath]{p},
			Claim:    fmt.Sprintf("c%d", i),
			Evidence: "ev",
		})
	}
	overGroups, overByIdx := assignFixGroups(overflow, 1)
	if len(overGroups) != MaxJudgeCap {
		t.Fatalf("overflow groups = %d, want %d", len(overGroups), MaxJudgeCap)
	}
	if overByIdx[MaxJudgeCap] != "fix-r1-1" || overByIdx[MaxJudgeCap+3] != "fix-r1-4" {
		t.Errorf("overflow folding attribution mismatch: idx %d=%q, idx %d=%q", MaxJudgeCap, overByIdx[MaxJudgeCap], MaxJudgeCap+3, overByIdx[MaxJudgeCap+3])
	}
}

func TestParallelParam(t *testing.T) {
	t.Parallel()
	wantDefault := min(MaxParallel, max(4, runtime.NumCPU()*2))
	if got := DefaultParallel(); got != wantDefault {
		t.Fatalf("DefaultParallel() = %d, want %d", got, wantDefault)
	}
	if got, err := ParseParallel(""); err != nil || got != wantDefault {
		t.Errorf("ParseParallel(\"\") = (%d, %v), want (%d, nil)", got, err, wantDefault)
	}
	if got, err := ParseParallel("16"); err != nil || got != 16 {
		t.Errorf("ParseParallel(\"16\") = (%d, %v), want (16, nil)", got, err)
	}
	for _, bad := range []string{"0", "-1", "65", "abc"} {
		if _, err := ParseParallel(bad); err == nil {
			t.Errorf("ParseParallel(%q) expected error, got nil", bad)
		}
		if got := parallelValue(bad); got != wantDefault {
			t.Errorf("parallelValue(%q) = %d, want %d", bad, got, wantDefault)
		}
	}
	if got := parallelValue("12"); got != 12 {
		t.Errorf("parallelValue(\"12\") = %d, want 12", got)
	}

	wantHasParallel := map[string]bool{
		EntrySuperAuto:   true,
		EntrySuperCode:   true,
		EntrySuperDesign: false,
		EntrySuperRoast:  false,
	}
	for _, reg := range Registrations() {
		name := reg.Def.Name()
		var spec *wf.ParamSpec
		for i := range reg.Params {
			if reg.Params[i].Name == ParallelParam {
				spec = &reg.Params[i]
				break
			}
		}
		var pre *wf.PreflightCheck
		for i := range reg.Preflight {
			if reg.Preflight[i].Name == ParallelParam {
				pre = &reg.Preflight[i]
				break
			}
		}
		want := wantHasParallel[name]
		if (spec != nil) != want || (pre != nil) != want {
			t.Errorf("%s: param=%v preflight=%v, want both=%v", name, spec != nil, pre != nil, want)
		}
		if spec != nil {
			derived, err := spec.Derive(wf.RunContext{})
			if err != nil || derived != strconv.Itoa(wantDefault) {
				t.Errorf("%s: Derive() = (%q, %v), want (%q, nil)", name, derived, err, strconv.Itoa(wantDefault))
			}
		}
		if pre != nil {
			if r := pre.Run(wf.PreflightContext{Params: map[string]string{ParallelParam: "0"}}); r == nil {
				t.Errorf("%s: parallel preflight accepted 0", name)
			}
			if r := pre.Run(wf.PreflightContext{Params: map[string]string{ParallelParam: "16"}}); r != nil {
				t.Errorf("%s: parallel preflight rejected 16: %+v", name, r)
			}
		}
	}
}

func TestTaskGraphEnforcesParallelParam(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, tc := range []struct {
		parallel       string
		wantMaxWorkers int
	}{
		{parallel: "1", wantMaxWorkers: 1},
		{parallel: "3", wantMaxWorkers: 3},
	} {
		t.Run("parallel="+tc.parallel, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			def := Definition()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			runID, err := x.Run(def, map[string]string{
				"goal":           "Parallel task graph check",
				"slug":           "par-check",
				"base":           "main",
				"repo":           ".",
				ParallelParam:    tc.parallel,
				DesignRoastParam: string(DepthOff),
				CodeRoastParam:   string(DepthOff),
				"suite-command":  "true",
				"build-command":  "",
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			maxTaskWorkers := 0
			var seenTasks []string
			ended := false
			for range 200 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatalf("next: %v", err)
				}
				if len(ins) == 0 {
					continue
				}
				if ins[0].Kind == wf.InstructionEnded {
					ended = true
					break
				}
				var taskWorkerIns []wf.Instruction
				for _, in := range ins {
					if in.Kind == wf.InstructionAgent && strings.HasSuffix(in.State, "TaskWorker") {
						taskWorkerIns = append(taskWorkerIns, in)
					}
				}
				if len(taskWorkerIns) > maxTaskWorkers {
					maxTaskWorkers = len(taskWorkerIns)
				}
				for _, in := range ins {
					switch in.Kind {
					case wf.InstructionHumanGate:
						if err := x.Answer(runID, in.State, "coordinator"); err != nil {
							t.Fatalf("answer %s: %v", in.State, err)
						}
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							wt := filepath.Join(repo, ".worktrees/super-auto/par-check")
							specRel := "docs/superpowers/specs/par-check/design.md"
							if err := os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755); err != nil {
								t.Fatal(err)
							}
							if err := os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644); err != nil {
								t.Fatal(err)
							}
							testGitCmd(t, wt, "add", specRel)
							testGitCmd(t, wt, "commit", "-q", "-m", "add spec")
							out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[` +
								`{"id":"T1","title":"task 1","goal":"g1","paths":["t1.txt"]},` +
								`{"id":"T2","title":"task 2","goal":"g2","paths":["t2.txt"]},` +
								`{"id":"T3","title":"task 3","goal":"g3","paths":["t3.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case in.State == "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						case in.State == "SpecOracle":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
								t.Fatalf("submit SpecOracle: %v", err)
							}
						case in.State == "SpecExplore":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)}); err != nil {
								t.Fatalf("submit SpecExplore: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskWorker"):
							taskID := strings.TrimSpace(in.Inputs["TASK_ID"])
							seenTasks = append(seenTasks, taskID)
							wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							fname := taskID + ".txt"
							if err := os.WriteFile(filepath.Join(wt, fname), []byte(taskID+"\n"), 0o644); err != nil {
								t.Fatal(err)
							}
							testGitCmd(t, wt, "add", fname)
							testGitCmd(t, wt, "commit", "-q", "-m", taskID)
							sha := testGitCmd(t, wt, "rev-parse", "HEAD")
							out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done " + taskID})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit %s: %v", taskID, err)
							}
						case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
							out := json.RawMessage(`{"verdict":"pass","summary":"Verified end-to-end checks against GOAL; all outputs matched.","defects":[]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit ProductCritique: %v", err)
							}
						default:
							t.Fatalf("unexpected agent instruction %s", in.State)
						}
					}
				}
			}
			if !ended {
				t.Fatal("run did not end")
			}
			if maxTaskWorkers != tc.wantMaxWorkers {
				t.Fatalf("max concurrent TaskWorker batch = %d, want %d (parallel=%s)", maxTaskWorkers, tc.wantMaxWorkers, tc.parallel)
			}
			slices.Sort(seenTasks)
			if !slices.Equal(seenTasks, []string{"T1", "T2", "T3"}) {
				t.Fatalf("seenTasks = %v, want [T1 T2 T3]", seenTasks)
			}
			intWT := filepath.Join(repo, ".worktrees/super-auto/par-check")
			for _, id := range []string{"T1", "T2", "T3"} {
				if got := testGitCmd(t, intWT, "show", "HEAD:"+id+".txt"); got != id {
					t.Errorf("integration branch %s.txt = %q, want %q", id, got, id)
				}
			}
		})
	}
}
