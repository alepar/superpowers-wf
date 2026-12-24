package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// TestEveryAgentPromptBindsScratch: every agent state of every registered
// definition binds its own SCRATCH dir, whatever constructor built its prompt
// (file, PromptFor candidates or inline text). The scope grader uses a
// private workspace and binds only its packet. Contract stub children are skipped.
func TestEveryAgentPromptBindsScratch(t *testing.T) {
	t.Parallel()
	bound := 0
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" || strings.HasPrefix(v.Name, "stub-") {
				continue
			}
			var got string
			for _, in := range s.Inputs {
				if strings.HasPrefix(in, "bound SCRATCH = ") {
					got = in
				}
			}
			if got != "bound SCRATCH = {scratch}" {
				t.Errorf("%s does not bind its SCRATCH dir {scratch}; got %q", s.Path, got)
				continue
			}
			bound++
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, r := range Registrations() {
		walk(wf.Inspect(r.Def))
	}
	if bound < 10 {
		t.Fatalf("only %d agent states bound SCRATCH; the walk matched too little", bound)
	}
}

// renderedScratchPath extracts the rendered SCRATCH directory from a worker
// prompt that includes scratch.tmpl.md ("Use `<path>` for temporary files.").
func renderedScratchPath(t *testing.T, prompt string) string {
	t.Helper()
	const prefix = "\nUse `"
	const suffix = "` for temporary files."
	_, rest, ok := strings.Cut(prompt, prefix)
	if !ok {
		t.Fatalf("rendered prompt missing %q:\n%s", prefix, prompt)
	}
	p, _, ok := strings.Cut(rest, suffix)
	if !ok || p == "" {
		t.Fatalf("rendered prompt missing %q after %q:\n%s", suffix, prefix, prompt)
	}
	return p
}

// TestWorkerScratchExcludedFromSnapshotFork is the sw-sxao regression: a real
// TaskWorker renders SCRATCH under <runDir>/scratch/ (outside records/), two
// task workers get isolated scratch directories, and an offline snapshot fork
// drops disposable files written to rendered SCRATCH while restoring a
// deliberate file written under <runDir>/records/.
func TestWorkerScratchExcludedFromSnapshotFork(t *testing.T) {
	isolate(t)
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	if err := os.MkdirAll(repo, 0o755); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".worktrees/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "base.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", ".gitignore", "base.txt")
	testGitCmd(t, repo, "commit", "-q", "-m", "base")

	intTree := ".worktrees/super-auto/demo"
	intBranch := "super-auto/demo"
	testGitCmd(t, repo, "worktree", "add", "-q", "-b", intBranch, filepath.Join(repo, intTree), "main")
	baseSHA := testGitCmd(t, filepath.Join(repo, intTree), "rev-parse", "HEAD")

	type (
		RunGraph struct{}
		Done     struct{}
	)
	d := wf.New("scratch-fork-harness")
	d.Param("slug")
	specPath, err := form.Parse[form.RepoPath]("docs/spec.md")
	if err != nil {
		t.Fatal(err)
	}
	sg := wf.NewSpawnGraph[RunGraph](d, func(wf.Ctx) (wf.GraphSpec, error) {
		return buildInitialTaskGraph(DesignPlan{
			SpecPath: &specPath,
			Summary:  "two sequential tasks for scratch fork regression",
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

	reg := wf.NewAdapters()
	for _, r := range []wf.AdapterRuntime{shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(r); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	eng := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		StateRoot: stateDir,
		Snapshots: true,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	}).(*wf.Engine)
	runID, err := eng.Run(d, map[string]string{"slug": "demo"}, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}
	runDir := filepath.Join(stateDir, "runs", string(runID))

	var t1Scratch, t2Scratch string
	for range 64 {
		ins, err := eng.Next(runID, "")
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
		if in.Kind != wf.InstructionAgent {
			t.Fatalf("unexpected instruction %v in state %s", in.Kind, in.State)
		}
		if in.State != "task-worker/TaskWorker" {
			t.Fatalf("unexpected agent state %s", in.State)
		}
		scratchPath := renderedScratchPath(t, in.Prompt)
		if !strings.HasPrefix(scratchPath, filepath.Join(runDir, "scratch")+string(filepath.Separator)) {
			t.Fatalf("rendered SCRATCH %q is not under %q", scratchPath, filepath.Join(runDir, "scratch"))
		}
		if strings.Contains(scratchPath, string(filepath.Separator)+"records"+string(filepath.Separator)) {
			t.Fatalf("rendered SCRATCH %q must not live under records/", scratchPath)
		}
		if st, err := os.Stat(scratchPath); err != nil || !st.IsDir() {
			t.Fatalf("rendered SCRATCH %q not pre-created as dir: %v", scratchPath, err)
		}

		if t1Scratch == "" {
			t1Scratch = scratchPath
			// Write disposable scratch (simulating Rust target/ artifacts) and a deliberate record.
			scratchBlob := filepath.Join(t1Scratch, "target", "huge.o")
			if err := os.MkdirAll(filepath.Dir(scratchBlob), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(scratchBlob, []byte("disposable rust target"), 0o600); err != nil {
				t.Fatal(err)
			}
			recFile := filepath.Join(runDir, "records", "deliberate-record.txt")
			if err := os.MkdirAll(filepath.Dir(recFile), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(recFile, []byte("keep-me"), 0o600); err != nil {
				t.Fatal(err)
			}
			// Commit a change on T1's task worktree and submit.
			matches, err := filepath.Glob(filepath.Join(repo, ".worktrees", "super-auto", "demo-task-t1-*"))
			if err != nil || len(matches) != 1 {
				t.Fatalf("expected 1 T1 task worktree, got %v (err=%v)", matches, err)
			}
			t1WT := matches[0]
			if err := os.WriteFile(filepath.Join(t1WT, "t1.txt"), []byte("t1\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			testGitCmd(t, t1WT, "add", "t1.txt")
			testGitCmd(t, t1WT, "commit", "-q", "-m", "t1")
			head := testGitCmd(t, t1WT, "rev-parse", "HEAD")
			out, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "t1 done"})
			if _, err := eng.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
				t.Fatalf("submit T1: %v", err)
			}
			continue
		}

		// T2 reached: verify task isolation, then stop driving and fork from the snapshot taken after T1.
		t2Scratch = scratchPath
		if t2Scratch == t1Scratch {
			t.Fatalf("T1 and T2 share SCRATCH dir %q", t1Scratch)
		}
		break
	}
	if t1Scratch == "" || t2Scratch == "" {
		t.Fatalf("expected both T1 and T2 TaskWorker prompts; got t1=%q t2=%q", t1Scratch, t2Scratch)
	}

	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var snapSeq int64
	for _, r := range recs {
		if r.Kind == wf.JournalWorldSnapshot {
			snapSeq = r.Seq
		}
	}
	if snapSeq == 0 {
		t.Fatal("no JournalWorldSnapshot recorded after T1")
	}

	fork, err := eng.ForkSnapshot(runID, snapSeq, filepath.Join(t.TempDir(), "fork"))
	if err != nil {
		t.Fatalf("fork snapshot %d: %v", snapSeq, err)
	}
	forkRunDir := filepath.Join(fork.StateDir, "runs", string(runID))

	// Disposable scratch must be absent from the fork.
	if _, err := os.Stat(filepath.Join(forkRunDir, "scratch")); !os.IsNotExist(err) {
		t.Fatalf("fork unexpectedly contains scratch tree: %v", err)
	}
	relScratch, err := filepath.Rel(runDir, filepath.Join(t1Scratch, "target", "huge.o"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(forkRunDir, relScratch)); !os.IsNotExist(err) {
		t.Fatalf("fork unexpectedly contains worker scratch file %q: %v", relScratch, err)
	}

	// Deliberate record must survive in the fork.
	gotRec, err := os.ReadFile(filepath.Join(forkRunDir, "records", "deliberate-record.txt"))
	if err != nil {
		t.Fatalf("deliberate record missing from fork: %v", err)
	}
	if string(gotRec) != "keep-me" {
		t.Fatalf("deliberate record content = %q, want %q", string(gotRec), "keep-me")
	}
}
