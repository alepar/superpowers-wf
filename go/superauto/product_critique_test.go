package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestShape1DefinitionLintAndStates(t *testing.T) {
	t.Parallel()
	for _, d := range []*wf.Def{Definition(), SuperCode(), SuperDesign()} {
		if probs := d.Lint(); len(probs) > 0 {
			for _, p := range probs {
				t.Errorf("%s Lint: %s", d.Name(), p.Line())
			}
		}
	}

	view := wf.Inspect(Definition())
	states := map[string]wf.StateView{}
	var walk func(wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			states[v.Name+"/"+s.Name] = s
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(view)

	for _, want := range []string{
		"superauto/ProductCritiquePrep",
		"superauto/ProductCritique",
		"superauto/ProductPolishPrep",
		"superauto/ProductPolish",
		"superauto/ProductPolishLand",
		"superauto/ProductPolishRemoveWT",
		"superauto/ProductCritiqueExit",
		"task-worker/TaskRecoverPrep",
		"task-worker/TaskRecover",
	} {
		if _, ok := states[want]; !ok {
			t.Errorf("missing expected state %q", want)
		}
	}

	if strings.Contains(states["superauto/ProductCritique"].Dispatch, "writable") {
		t.Errorf("ProductCritique must be non-writable on the integration tree, got dispatch=%q", states["superauto/ProductCritique"].Dispatch)
	}
	if !strings.Contains(states["superauto/ProductPolish"].Dispatch, "writable") {
		t.Errorf("ProductPolish must be writable, got dispatch=%q", states["superauto/ProductPolish"].Dispatch)
	}
}

func TestProductCritiqueAndPolishChecks(t *testing.T) {
	t.Parallel()
	validSHA := "0123456789abcdef0123456789abcdef01234567"

	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran CLI with --help, valid input, and malformed input; all passed.",
		Defects: []ProductDefect{},
	}); err != nil {
		t.Errorf("valid pass rejected: %v", err)
	}
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran CLI with --help, valid input, and malformed input; all passed.",
		Defects: []ProductDefect{{
			Severity:    SeverityNit,
			Area:        "Help spacing",
			Observed:    "Extra blank line in --help output.",
			Expected:    "Single blank line.",
			FixGuidance: "Trim trailing newline in usage text.",
		}},
	}); err != nil {
		t.Errorf("valid pass with Nit-only defect rejected: %v", err)
	}
	for _, badSev := range []RoastSeverity{SeverityBlocking, SeverityShouldFix, RoastSeverity("blocking"), RoastSeverity("should-fix")} {
		if err := validateProductCritique(ProductCritiqueOutput{
			Verdict: "pass",
			Summary: "Built binary and ran CLI with --help, valid input, and malformed input; all passed.",
			Defects: []ProductDefect{{
				Severity:    badSev,
				Area:        "CLI flags",
				Observed:    "Broken flag.",
				Expected:    "Works.",
				FixGuidance: "Fix flag.",
			}},
		}); err == nil {
			t.Errorf("pass verdict with %q defect should be rejected", badSev)
		}
	}
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "ok",
		Defects: []ProductDefect{},
	}); err == nil {
		t.Error("trivial pass summary should be rejected")
	}
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "revise",
		Summary: "Found broken flag.",
		Defects: nil,
	}); err == nil {
		t.Error("revise with empty defects should be rejected")
	}
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "revise",
		Summary: "Found broken flag.",
		Defects: []ProductDefect{{
			Severity:    SeverityBlocking,
			Area:        "CLI flags",
			Observed:    "Passing --format json exits 2.",
			Expected:    "Emits valid JSON and exits 0.",
			FixGuidance: "Wire --format flag in main.go.",
		}},
	}); err != nil {
		t.Errorf("valid revise rejected: %v", err)
	}

	if err := validateProductPolish(ProductPolishOutput{
		Head:        validSHA,
		TestsPassed: true,
		Summary:     "Wired --format flag, added CLI test, re-ran end-to-end.",
	}); err != nil {
		t.Errorf("valid polish rejected: %v", err)
	}
	if err := validateProductPolish(ProductPolishOutput{
		Head:        validSHA,
		TestsPassed: false,
		Summary:     "Wired --format flag.",
	}); err == nil {
		t.Error("polish with testsPassed=false should be rejected")
	}

	rendered := formatProductDefects([]ProductDefect{{
		Severity:    SeverityShouldFix,
		Area:        "Error messages",
		Observed:    "Prints stack trace on missing file.",
		Expected:    "Prints concise user-facing error and exits 1.",
		FixGuidance: "Handle os.ErrNotExist cleanly.",
	}})
	if !strings.Contains(rendered, "[Should-fix] Error messages") || !strings.Contains(rendered, "Handle os.ErrNotExist cleanly.") {
		t.Errorf("unexpected formatted defects: %q", rendered)
	}
}

func TestShape1ModelClassWiring(t *testing.T) {
	t.Parallel()
	view := wf.Inspect(Definition())
	states := map[string]wf.StateView{}
	var walk func(wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			states[v.Name+"/"+s.Name] = s
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(view)

	for _, name := range []string{
		"superauto/Design",
		"superauto/DesignRefine",
		"task-worker/TaskWorker",
		"task-worker/TaskRecover",
		"superauto/ProductCritique",
		"superauto/ProductPolish",
	} {
		s, ok := states[name]
		if !ok {
			t.Fatalf("missing state %q", name)
		}
		found := false
		for _, in := range s.Inputs {
			if strings.Contains(in, "model-class MODEL_CLASS") {
				found = true
				break
			}
		}
		if !found {
			t.Errorf("state %q missing model-class MODEL_CLASS input (inputs=%v)", name, s.Inputs)
		}
	}
}

func TestTaskWorkerBlockedRoutesToRecoverWithoutRecoveryPause(t *testing.T) {
	t.Parallel()

	repo := preflightReadyRepo(t, "main")
	specRel := "docs/spec.md"
	if err := os.MkdirAll(filepath.Dir(filepath.Join(repo, specRel)), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, specRel), []byte("# Spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", specRel)
	testGitCmd(t, repo, "commit", "-q", "-m", "add spec")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	intTreeRel := ".worktrees/super-auto/rec-test"
	intBranch := "super-auto/rec-test"
	testGitCmd(t, repo, "worktree", "add", "-q", "-b", intBranch, filepath.Join(repo, intTreeRel), baseSHA)

	type (
		RunGraph struct{}
		AllDone  struct{}
		Partial  struct{}
	)
	parent := wf.New("test-task-worker-recovery")
	g := wf.NewSpawnGraph[RunGraph](parent, func(wf.Ctx) (wf.GraphSpec, error) {
		return wf.GraphSpec{
			Nodes: []wf.NodeSpec{{
				ID:       "T1",
				Template: "task-worker",
				Tier:     wf.TierStandard,
				Input: TaskWorkerInput{
					Mode:              WorkerModeTask,
					TaskID:            "T1",
					Slug:              "rec-test",
					Title:             "Test task",
					Goal:              "Verify recovery routing",
					Paths:             []string{"README.md"},
					SpecPath:          specRel,
					IntegrationTree:   intTreeRel,
					IntegrationBranch: intBranch,
					BaseSHA:           baseSHA,
					SuiteCommand:      "true",
					BuildCommand:      "",
				},
			}},
		}, nil
	}).
		Template("task-worker", taskWorkerChild().Def()).
		Bounds(wf.GraphBounds{MaxNodes: 4, MaxDepth: 2, MaxExpandRounds: 2})
	allDone := wf.NewTerminal[AllDone](parent, wf.Success)
	partial := wf.NewTerminal[Partial](parent, wf.Partial)
	g.Join(wf.AllSettled(), g.To(allDone, "all done"), g.To(partial, "partial"))

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{parent},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(parent, nil, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	next := func() wf.Instruction {
		t.Helper()
		for range 16 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if len(ins) != 1 {
				t.Fatalf("expected 1 instruction, got %d: %+v", len(ins), ins)
			}
			return ins[0]
		}
		t.Fatalf("no instruction after 16 Next calls")
		return wf.Instruction{}
	}

	// 1. TaskWorker is offered and fails Blocked.
	in := next()
	if in.Kind != wf.InstructionAgent || !strings.HasSuffix(in.State, "TaskWorker") {
		t.Fatalf("step 1: got %v %s, want Agent TaskWorker", in.Kind, in.State)
	}
	if _, err := x.FailedAs(runID, in.Name, "worker stuck on build", wf.FailBlocked); err != nil {
		t.Fatalf("FailedAs TaskWorker: %v", err)
	}

	// 2. Because TaskWorker has .GraphRecovery(), Next MUST route straight into TaskRecover
	// without offering wf.InstructionRecovery for TaskWorker.
	in = next()
	if in.Kind != wf.InstructionAgent || !strings.HasSuffix(in.State, "TaskRecover") {
		t.Fatalf("step 2: got %v %s, want Agent TaskRecover directly (no intermediate coordinator recovery pause)", in.Kind, in.State)
	}

	// 3. TaskRecover itself keeps default sw-kqck coordinator recovery on Blocked.
	if _, err := x.FailedAs(runID, in.Name, "recover also blocked", wf.FailBlocked); err != nil {
		t.Fatalf("FailedAs TaskRecover: %v", err)
	}
	in = next()
	if in.Kind != wf.InstructionRecovery || !strings.HasSuffix(in.State, "TaskRecover") {
		t.Fatalf("step 3: got %v %s, want InstructionRecovery for TaskRecover", in.Kind, in.State)
	}

	// 4. Coordinator gives up -> TaskWorkerFailed -> graph settles and run ends.
	if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
		t.Fatalf("Recover TaskRecover: %v", err)
	}
	in = next()
	if in.Kind != wf.InstructionEnded {
		t.Fatalf("step 4: got %v outcome=%s, want Ended", in.Kind, in.Outcome)
	}
	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatalf("ReadJournal: %v", err)
	}
	settledFailed := false
	for _, r := range recs {
		if r.Kind == wf.JournalChildSettled && strings.Contains(string(r.Data), `"Terminal":"TaskWorkerFailed"`) {
			settledFailed = true
			break
		}
	}
	if !settledFailed {
		t.Fatalf("expected T1 to settle at TaskWorkerFailed after TaskRecover give-up")
	}
}

func TestProductCritiqueReadinessAndWorktreeIsolation(t *testing.T) {
	t.Parallel()

	type scenario struct {
		name               string
		critiqueBehavior   func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction)
		polishBehavior     func(round int, repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction)
		suiteCommand       string
		wantOutcome        wf.Outcome
		wantReady          bool
		wantBlocking       int
		wantShouldFix      int
		wantReasonContains string
		wantPolishedFile   bool
		wantPolishRounds   int
		wantPolishFiles    []string
	}

	commitInWorktree := func(t *testing.T, wt, file, body, msg string) string {
		t.Helper()
		if err := os.WriteFile(filepath.Join(wt, file), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", file)
		testGitCmd(t, wt, "commit", "-q", "-m", msg)
		return testGitCmd(t, wt, "rev-parse", "HEAD")
	}

	cases := []scenario{
		{
			name:         "round_cap_without_confirming_pass_is_partial",
			suiteCommand: "true",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				sev := SeverityBlocking
				area := "CLI output"
				if round == 2 {
					sev = SeverityShouldFix
					area = "Error formatting"
				}
				out, _ := json.Marshal(ProductCritiqueOutput{
					Verdict: "revise",
					Summary: fmt.Sprintf("Round %d critique found concrete defect.", round),
					Defects: []ProductDefect{{
						Severity:    sev,
						Area:        area,
						Observed:    fmt.Sprintf("Round %d defect observed", round),
						Expected:    "Matches GOAL cleanly",
						FixGuidance: "Fix implementation and verify end-to-end",
					}},
				})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductCritique r%d: %v", round, err)
				}
			},
			polishBehavior: func(round int, repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				wtRel := strings.TrimSpace(in.Inputs["WORKTREE"])
				if wtRel == "" || filepath.Join(repo, wtRel) == intWT {
					t.Fatalf("ProductPolish must run in isolated worktree, got %q (integration=%q)", wtRel, intWT)
				}
				sha := commitInWorktree(t, filepath.Join(repo, wtRel), fmt.Sprintf("polish-r%d.txt", round), "fixed\n", fmt.Sprintf("polish r%d", round))
				out, _ := json.Marshal(ProductPolishOutput{Head: sha, TestsPassed: true, Summary: fmt.Sprintf("polished round %d", round)})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductPolish r%d: %v", round, err)
				}
			},
			wantOutcome:        wf.Partial,
			wantReady:          false,
			wantBlocking:       0,
			wantShouldFix:      1,
			wantReasonContains: "round cap (2)",
			wantPolishedFile:   true,
			wantPolishRounds:   2,
			wantPolishFiles:    []string{"polish-r1.txt", "polish-r2.txt"},
		},
		{
			name:         "critique_blocked_give_up_is_partial",
			suiteCommand: "true",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				if _, err := x.FailedAs(runID, in.Name, "critique environment blocked", wf.FailBlocked); err != nil {
					t.Fatalf("FailedAs ProductCritique: %v", err)
				}
			},
			wantOutcome:        wf.Partial,
			wantReady:          false,
			wantBlocking:       0,
			wantShouldFix:      0,
			wantReasonContains: "product critique failed or was blocked",
		},
		{
			name:         "polish_blocked_with_dirty_files_keeps_integration_tree_clean_and_is_partial",
			suiteCommand: "test ! -e dirty-leak.txt",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				out, _ := json.Marshal(ProductCritiqueOutput{
					Verdict: "revise",
					Summary: "Round 1 critique found blocking defect.",
					Defects: []ProductDefect{{
						Severity:    SeverityBlocking,
						Area:        "Core command",
						Observed:    "Exits non-zero on valid input",
						Expected:    "Exits 0 with formatted output",
						FixGuidance: "Fix argument parsing",
					}},
				})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductCritique: %v", err)
				}
			},
			polishBehavior: func(round int, repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				wtRel := strings.TrimSpace(in.Inputs["WORKTREE"])
				polishWT := filepath.Join(repo, wtRel)
				if wtRel == "" || polishWT == intWT {
					t.Fatalf("ProductPolish must run in isolated worktree, got %q (integration=%q)", wtRel, intWT)
				}
				// Leave dirty uncommitted files in the polish worktree before failing.
				if err := os.WriteFile(filepath.Join(polishWT, "dirty-leak.txt"), []byte("uncommitted\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(polishWT, "T1.txt"), []byte("dirty modification\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				if _, err := x.FailedAs(runID, in.Name, "polish blocked mid-edit", wf.FailBlocked); err != nil {
					t.Fatalf("FailedAs ProductPolish: %v", err)
				}
			},
			wantOutcome:        wf.Partial,
			wantReady:          false,
			wantBlocking:       1,
			wantShouldFix:      0,
			wantReasonContains: "product polish failed or was blocked",
		},
		{
			name:         "round_1_revise_then_round_2_pass_is_success",
			suiteCommand: "test -f polish-r1.txt",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				var out json.RawMessage
				if round == 1 {
					out, _ = json.Marshal(ProductCritiqueOutput{
						Verdict: "revise",
						Summary: "Round 1 critique found a missing polish file.",
						Defects: []ProductDefect{{
							Severity:    SeverityBlocking,
							Area:        "Artifact output",
							Observed:    "polish-r1.txt missing",
							Expected:    "polish-r1.txt present",
							FixGuidance: "Add polish-r1.txt",
						}},
					})
				} else {
					out, _ = json.Marshal(ProductCritiqueOutput{
						Verdict: "pass",
						Summary: "Round 2 verified polish-r1.txt end-to-end and all GOAL checks passed.",
						Defects: []ProductDefect{},
					})
				}
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductCritique r%d: %v", round, err)
				}
			},
			polishBehavior: func(round int, repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				wtRel := strings.TrimSpace(in.Inputs["WORKTREE"])
				if wtRel == "" || filepath.Join(repo, wtRel) == intWT {
					t.Fatalf("ProductPolish must run in isolated worktree, got %q (integration=%q)", wtRel, intWT)
				}
				sha := commitInWorktree(t, filepath.Join(repo, wtRel), "polish-r1.txt", "polished\n", "polish r1")
				out, _ := json.Marshal(ProductPolishOutput{Head: sha, TestsPassed: true, Summary: "added polish-r1.txt"})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductPolish: %v", err)
				}
			},
			wantOutcome:      wf.Success,
			wantReady:        true,
			wantBlocking:     0,
			wantShouldFix:    0,
			wantPolishedFile: true,
			wantPolishRounds: 1,
		},
		{
			name:         "two_revise_verdicts_land_both_polishes_and_cap_partial",
			suiteCommand: "test -f polish-r1.txt && test -f polish-r2.txt",
			critiqueBehavior: func(round int, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				if round == 1 && in.State != "ProductCritique" {
					t.Errorf("round 1 state = %q, want ProductCritique", in.State)
				}
				if round == 2 && in.State != "ProductCritiqueVerify" {
					t.Errorf("round 2 state = %q, want ProductCritiqueVerify", in.State)
				}
				sev := SeverityBlocking
				obs := "r1-unique-defect-missing-flag"
				if round == 2 {
					sev = SeverityShouldFix
					obs = "r2-unique-defect-bad-error-text"
				}
				out, _ := json.Marshal(ProductCritiqueOutput{
					Verdict: "revise",
					Summary: fmt.Sprintf("Round %d critique observed %s.", round, obs),
					Defects: []ProductDefect{{
						Severity:    sev,
						Area:        fmt.Sprintf("Round %d area", round),
						Observed:    obs,
						Expected:    "Clean end-to-end UX",
						FixGuidance: fmt.Sprintf("Repair %s", obs),
					}},
				})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductCritique r%d: %v", round, err)
				}
			},
			polishBehavior: func(round int, repo, intWT string, x *wf.Engine, runID wf.RunID, in wf.Instruction) {
				wtRel := strings.TrimSpace(in.Inputs["WORKTREE"])
				if wtRel == "" || filepath.Join(repo, wtRel) == intWT {
					t.Fatalf("ProductPolish must run in isolated worktree, got %q (integration=%q)", wtRel, intWT)
				}
				// Round 2 polish MUST receive Round 2 ProductCritiqueVerify's defect, not stale Round 1 defects.
				if round == 2 {
					if !strings.Contains(in.Inputs["DEFECTS_SUMMARY"], "r2-unique-defect-bad-error-text") {
						t.Errorf("round 2 ProductPolish DEFECTS_SUMMARY did not receive ProductCritiqueVerify defect: %q", in.Inputs["DEFECTS_SUMMARY"])
					}
					if strings.Contains(in.Inputs["DEFECTS_SUMMARY"], "r1-unique-defect-missing-flag") {
						t.Errorf("round 2 ProductPolish DEFECTS_SUMMARY still contains stale Round 1 defect: %q", in.Inputs["DEFECTS_SUMMARY"])
					}
				}
				file := fmt.Sprintf("polish-r%d.txt", round)
				sha := commitInWorktree(t, filepath.Join(repo, wtRel), file, fmt.Sprintf("polished r%d\n", round), fmt.Sprintf("polish r%d", round))
				out, _ := json.Marshal(ProductPolishOutput{Head: sha, TestsPassed: true, Summary: fmt.Sprintf("added %s", file)})
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
					t.Fatalf("submit ProductPolish r%d: %v", round, err)
				}
			},
			wantOutcome:        wf.Partial,
			wantReady:          false,
			wantBlocking:       0,
			wantShouldFix:      1,
			wantReasonContains: "round cap (2)",
			wantPolishedFile:   true,
			wantPolishRounds:   2,
			wantPolishFiles:    []string{"polish-r1.txt", "polish-r2.txt"},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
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
			slug := "pc-iso"
			runID, err := x.Run(def, map[string]string{
				"goal":           "Verify product critique readiness and worktree isolation",
				"slug":           slug,
				"base":           "main",
				"repo":           ".",
				DesignRoastParam: string(DepthOff),
				CodeRoastParam:   string(DepthOff),
				SpecOracleParam:  string(DepthOff),
				"suite-command":  tc.suiteCommand,
				"build-command":  "",
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipSpecOracle: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
			critiqueRounds := 0
			polishRounds := 0
			ended := false
			var endOutcome wf.Outcome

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
					endOutcome = ins[0].Outcome
					break
				}
				for _, in := range ins {
					switch in.Kind {
					case wf.InstructionHumanGate:
						if err := x.Answer(runID, in.State, "coordinator"); err != nil {
							t.Fatalf("answer %s: %v", in.State, err)
						}
					case wf.InstructionRecovery:
						if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
							t.Fatalf("recover %s: %v", in.Name, err)
						}
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							specRel := "docs/superpowers/specs/" + slug + "/design.md"
							if err := os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755); err != nil {
								t.Fatal(err)
							}
							if err := os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644); err != nil {
								t.Fatal(err)
							}
							testGitCmd(t, intWT, "add", specRel)
							testGitCmd(t, intWT, "commit", "-q", "-m", "add spec")
							out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"task 1","goal":"g1","paths":["T1.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case in.State == "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskWorker"):
							wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							sha := commitInWorktree(t, wt, "T1.txt", "t1\n", "task T1")
							out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done T1"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit TaskWorker: %v", err)
							}
						case in.State == "ProductCritique" || in.State == "ProductCritiqueVerify":
							critiqueRounds++
							if tc.critiqueBehavior != nil {
								tc.critiqueBehavior(critiqueRounds, x.(*wf.Engine), runID, in)
							}
						case in.State == "ProductPolish":
							polishRounds++
							if tc.polishBehavior != nil {
								tc.polishBehavior(polishRounds, repo, intWT, x.(*wf.Engine), runID, in)
							}
						default:
							t.Fatalf("unexpected agent state %s", in.State)
						}
					}
				}
			}

			if !ended || endOutcome != tc.wantOutcome {
				t.Fatalf("ended=%v outcome=%s, want %s", ended, endOutcome, tc.wantOutcome)
			}

			// Verify integration worktree is completely clean (zero dirty uncommitted files).
			if st := testGitCmd(t, intWT, "status", "--porcelain"); st != "" {
				t.Errorf("integration worktree is dirty:\n%s", st)
			}
			if _, err := os.Stat(filepath.Join(intWT, "dirty-leak.txt")); err == nil {
				t.Errorf("dirty-leak.txt leaked into integration worktree")
			}
			if tc.wantPolishRounds > 0 && polishRounds != tc.wantPolishRounds {
				t.Errorf("polishRounds = %d, want %d", polishRounds, tc.wantPolishRounds)
			}
			for i, f := range tc.wantPolishFiles {
				if _, err := os.Stat(filepath.Join(intWT, f)); err != nil {
					t.Errorf("expected %s merged into integration worktree: %v", f, err)
				}
				wt := filepath.Join(repo, ".worktrees/super-auto", fmt.Sprintf("%s-polish-r%d", slug, i+1))
				if _, err := os.Stat(wt); err == nil {
					t.Errorf("polish-r%d worktree was not removed after landing", i+1)
				}
			}
			if tc.wantPolishedFile {
				if _, err := os.Stat(filepath.Join(intWT, "polish-r1.txt")); err != nil {
					t.Errorf("expected polish-r1.txt merged into integration worktree: %v", err)
				}
				// Verify clean polish worktree was removed after landing.
				if _, err := os.Stat(filepath.Join(repo, ".worktrees/super-auto", slug+"-polish-r1")); err == nil {
					t.Errorf("polish-r1 worktree was not removed after landing")
				}
			}

			rawAssess, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", AssessmentPath))
			if err != nil {
				t.Fatalf("read assessment.json: %v", err)
			}
			var payload struct {
				Facts      ReadinessFacts      `json:"facts"`
				Assessment ReadinessAssessment `json:"assessment"`
			}
			if err := json.Unmarshal(rawAssess, &payload); err != nil {
				t.Fatalf("decode assessment.json: %v", err)
			}
			if payload.Assessment.Ready != tc.wantReady {
				t.Errorf("assessment.Ready = %v, want %v (reasons=%v)", payload.Assessment.Ready, tc.wantReady, payload.Assessment.Reasons)
			}
			if payload.Assessment.OpenBlockingCount != tc.wantBlocking {
				t.Errorf("OpenBlockingCount = %d, want %d", payload.Assessment.OpenBlockingCount, tc.wantBlocking)
			}
			if payload.Assessment.OpenShouldFixCount != tc.wantShouldFix {
				t.Errorf("OpenShouldFixCount = %d, want %d", payload.Assessment.OpenShouldFixCount, tc.wantShouldFix)
			}
			if tc.wantReasonContains != "" {
				joined := strings.Join(payload.Assessment.Reasons, "; ")
				if !strings.Contains(joined, tc.wantReasonContains) {
					t.Errorf("assessment.Reasons = %q, want substring %q", joined, tc.wantReasonContains)
				}
			}
		})
	}
}
