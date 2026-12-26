package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// ---- spw-ci98.7: Compiled wave-0 ContractTask skeleton ----

func TestWave2ContractTaskValidationAndSplit(t *testing.T) {
	t.Parallel()

	sp := form.MustParse[form.RepoPath]("docs/spec.md")
	p0 := form.MustParse[form.RepoPath]("pkg/contract.go")
	p1 := form.MustParse[form.RepoPath]("pkg/a.go")
	p2 := form.MustParse[form.RepoPath]("pkg/b.go")
	p3 := form.MustParse[form.RepoPath]("docs/readme.md")

	valid := DesignPlan{
		SpecPath:       &sp,
		Summary:        "Multi-task plan with wave-0 contract skeleton",
		ContractTaskID: "T0",
		Tasks: []TaskSpec{
			{ID: "T0", Title: "Contract skeleton", Goal: "Shared interfaces", Paths: []form.Of[form.RepoPath]{p0}},
			{ID: "T1", Title: "Module A", Goal: "Impl A", Paths: []form.Of[form.RepoPath]{p1}, After: []string{"T0"}},
			{ID: "T2", Title: "Module B", Goal: "Impl B", Paths: []form.Of[form.RepoPath]{p2}, After: []string{"T0"}},
			{ID: "T3", Title: "Docs", Goal: "Independent docs", Paths: []form.Of[form.RepoPath]{p3}},
		},
	}
	if err := checkDesignPlan(valid); err != nil {
		t.Fatalf("valid ContractTaskID plan rejected: %v", err)
	}
	brief := renderDesignGateBrief(valid, ".worktrees/super-auto/demo", 1)
	if !strings.Contains(brief, "- Contract skeleton task: `T0`") {
		t.Errorf("DesignGate brief missing contract skeleton line:\n%s", brief)
	}

	// Pragmatic check: >= 4 tasks WITHOUT ContractTaskID remains valid.
	noContract := valid
	noContract.ContractTaskID = ""
	if err := checkDesignPlan(noContract); err != nil {
		t.Fatalf("4-task plan without ContractTaskID must remain valid: %v", err)
	}

	// Unknown ContractTaskID is rejected.
	unknown := valid
	unknown.ContractTaskID = "T99"
	if err := checkDesignPlan(unknown); err == nil || !strings.Contains(err.Error(), "does not match any declared task id") {
		t.Fatalf("expected unknown ContractTaskID rejection, got %v", err)
	}

	// Non-root ContractTaskID (len(After) > 0) is rejected.
	nonRoot := valid
	nonRoot.Tasks = []TaskSpec{
		{ID: "T1", Title: "First", Goal: "First", Paths: []form.Of[form.RepoPath]{p1}},
		{ID: "T0", Title: "Contract", Goal: "Contract", Paths: []form.Of[form.RepoPath]{p0}, After: []string{"T1"}},
	}
	if err := checkDesignPlan(nonRoot); err == nil || !strings.Contains(err.Error(), "must have no After dependencies") {
		t.Fatalf("expected non-root ContractTaskID rejection, got %v", err)
	}

	// splitContractTask on landed=true strips T0 from T1 and T2 so both become wave-1 tasks.
	ct, rem, blocked := splitContractTask(valid, true)
	if ct == nil || ct.ID != "T0" || len(blocked) != 0 || len(rem) != 3 {
		t.Fatalf("splitContractTask(landed=true) = (%+v, %d, %v)", ct, len(rem), blocked)
	}
	if countWave1Tasks(rem) != 3 {
		t.Errorf("expected all 3 remaining tasks to be wave-1 roots after T0 landed, got %d (%+v)", countWave1Tasks(rem), rem)
	}

	// splitContractTask on landed=false blocks T1 and T2 while keeping independent T3.
	ctFail, remFail, blockedFail := splitContractTask(valid, false)
	if ctFail == nil || len(remFail) != 1 || remFail[0].ID != "T3" || len(blockedFail) != 2 {
		t.Fatalf("splitContractTask(landed=false) = (%+v, %+v, %v)", ctFail, remFail, blockedFail)
	}
}

func TestWave2ContractTaskSkeletonAutoCompileRepairAndWave1FanOut(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	if err := os.WriteFile(filepath.Join(repo, "go.mod"), []byte("module example.com/w2contract\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", "go.mod")
	testGitCmd(t, repo, "commit", "-q", "-m", "init go.mod")

	def := Definition()
	x, _ := newWave1Engine(t, def, repo)
	slug := "w2-contract"
	// Note: BuildCommand is intentionally omitted ("") to verify ContractLand's
	// 0-token contractAutoBuildProbe catches a broken T0 skeleton and triggers RebaseFix!
	runID, err := x.Run(def, map[string]string{
		"goal":               "Implement Adder and Multiplier against shared Op contract",
		"slug":               slug,
		"base":               "main",
		"repo":               ".",
		DesignRoastParam:     string(DepthOff),
		ProductCritiqueParam: string(DepthOff),
		CodeRoastParam:       string(DepthOff),
		SpecOracleParam:      string(DepthStandard),
		"suite-command":      "go test ./...",
	}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipCodeRoast: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
	var (
		sawContractRebaseFix bool
		oracleSawContract    bool
		sawSpecExplore       bool
		forkedWorkers        int
		ended                bool
		endOutcome           wf.Outcome
	)
	for range 260 {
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
			case wf.InstructionAgent:
				switch {
				case in.State == "Design":
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					_ = commitInWorktree(t, intWT, specRel, "# Contract Spec\nShared Op interface.\n", "add spec")
					plan := map[string]any{
						"specPath":       specRel,
						"summary":        "Wave-0 contract T0 plus parallel T1 and T2",
						"contractTaskId": "T0",
						"tasks": []map[string]any{
							{"id": "T0", "title": "Op contract", "goal": "Define Op interface", "paths": []string{"contract.go"}},
							{"id": "T1", "title": "Add impl", "goal": "Implement AddOp", "paths": []string{"add.go", "add_test.go"}, "after": []string{"T0"}},
							{"id": "T2", "title": "Mul impl", "goal": "Implement MulOp", "paths": []string{"mul.go", "mul_test.go"}, "after": []string{"T0"}},
						},
					}
					raw, _ := json.Marshal(plan)
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
						t.Fatalf("submit Design: %v", err)
					}
				case in.State == "DesignTrim":
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
						t.Fatalf("submit DesignTrim: %v", err)
					}
				case strings.HasSuffix(in.State, "TaskWorker") && strings.TrimSpace(in.Inputs["TASK_ID"]) == "T0":
					tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					// Deliberately commit a broken Go syntax error in T0!
					head := commitInWorktree(t, tw, "contract.go", "package w2contract\ntype Op interface { Apply(a, b int) int\n", "broken T0 skeleton")
					raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "wrote skeleton"})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
						t.Fatalf("submit ContractTask: %v", err)
					}
				case strings.HasSuffix(in.State, "RebaseFix"):
					sawContractRebaseFix = true
					tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					onto := strings.TrimSpace(in.Inputs["INTEGRATION_HEAD"])
					testGitCmd(t, tw, "rebase", onto)
					head := commitInWorktree(t, tw, "contract.go", "package w2contract\n\ntype Op interface {\n\tApply(a, b int) int\n}\n", "fix T0 compile error")
					raw, _ := json.Marshal(RebaseFixOutput{Head: head, TestsPassed: true, Summary: "fixed missing closing brace"})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
						t.Fatalf("submit ContractLand RebaseFix: %v", err)
					}
				case in.State == "SpecOracle":
					if in.Inputs["CONTRACT_TASK_ID"] == "T0" {
						if _, err := os.Stat(filepath.Join(intWT, "contract.go")); err == nil {
							oracleSawContract = true
						}
					}
					visDir := strings.TrimSpace(in.Inputs["VISIBLE_DIR"])
					if !filepath.IsAbs(visDir) {
						visDir = filepath.Join(repo, visDir)
					}
					if err := os.MkdirAll(visDir, 0o755); err != nil {
						t.Fatal(err)
					}
					if err := os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\ngo test ./...\n"), 0o755); err != nil {
						t.Fatal(err)
					}
					raw, _ := json.Marshal(SpecOracleOutput{
						Summary: "Verify Op implementations pass go test",
						Cases: []OracleCase{{
							ID:       "O1",
							Tier:     OracleTierVisible,
							Title:    "Op package compiles and passes tests",
							Command:  "sh \"$ORACLE_DIR/visible/o1.sh\"",
							Expected: "go test exits 0",
							Files:    []string{"visible/o1.sh"},
						}},
					})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
						t.Fatalf("submit SpecOracle: %v", err)
					}
				case in.State == "SpecExplore":
					sawSpecExplore = true
					raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"contract.go"}})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
						t.Fatalf("submit SpecExplore: %v", err)
					}
				case strings.HasSuffix(in.State, "TaskWorker"):
					if strings.Contains(in.State, "task-worker-forked") {
						forkedWorkers++
					}
					tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					// Both T1 and T2 must already see T0's compiled contract.go in their cut worktrees!
					if _, err := os.Stat(filepath.Join(tw, "contract.go")); err != nil {
						t.Fatalf("task %s missing T0 contract.go in worktree: %v", in.Inputs["TASK_ID"], err)
					}
					tid := strings.TrimSpace(in.Inputs["TASK_ID"])
					var head string
					if tid == "T1" {
						_ = commitInWorktree(t, tw, "add.go", "package w2contract\ntype AddOp struct{}\nfunc (AddOp) Apply(a, b int) int { return a + b }\n", "add impl")
						head = commitInWorktree(t, tw, "add_test.go", "package w2contract\nimport \"testing\"\nfunc TestAdd(t *testing.T) { var op Op = AddOp{}; if op.Apply(2,3) != 5 { t.Fatal() } }\n", "add test")
					} else {
						_ = commitInWorktree(t, tw, "mul.go", "package w2contract\ntype MulOp struct{}\nfunc (MulOp) Apply(a, b int) int { return a * b }\n", "mul impl")
						head = commitInWorktree(t, tw, "mul_test.go", "package w2contract\nimport \"testing\"\nfunc TestMul(t *testing.T) { var op Op = MulOp{}; if op.Apply(2,3) != 6 { t.Fatal() } }\n", "mul test")
					}
					raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "implemented " + tid})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
						t.Fatalf("submit %s: %v", tid, err)
					}
				default:
					t.Fatalf("unexpected agent state %q", in.State)
				}
			}
		}
	}
	if !ended || endOutcome != wf.Success {
		t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
	}
	if !sawContractRebaseFix {
		t.Error("expected ContractLand auto-compile probe to catch broken T0 skeleton and dispatch RebaseFix")
	}
	if !oracleSawContract {
		t.Error("expected SpecOracle to run after T0 landed with contract.go present in integration worktree")
	}
	if !sawSpecExplore || forkedWorkers != 2 {
		t.Errorf("expected SpecExplore=true and 2 forked wave-1 workers after T0 stripped, got SpecExplore=%v forked=%d", sawSpecExplore, forkedWorkers)
	}
}

// ---- spw-ci98.5: Independent Pre-Code Frozen SpecOracle & Adjudication ----

func TestWave2SpecOracleParamAndValidation(t *testing.T) {
	t.Parallel()

	if cfg := resolveSpecOracle("", string(DepthQuick)); cfg.Enabled {
		t.Errorf("depth=quick should disable SpecOracle by default, got %+v", cfg)
	}
	if cfg := resolveSpecOracle("", string(DepthStandard)); !cfg.Enabled {
		t.Errorf("depth=standard should enable SpecOracle by default, got %+v", cfg)
	}
	if cfg := resolveSpecOracle("on", string(DepthQuick)); !cfg.Enabled {
		t.Errorf("explicit spec-oracle=on should override depth=quick, got %+v", cfg)
	}
	if cfg := resolveSpecOracle("off", string(DepthDeep)); cfg.Enabled {
		t.Errorf("explicit spec-oracle=off should override depth=deep, got %+v", cfg)
	}
	pf := specOraclePreflight()
	if ref := pf.Run(wf.PreflightContext{Params: map[string]string{SpecOracleParam: "invalid"}}); ref == nil {
		t.Error("expected specOraclePreflight to refuse invalid value")
	}

	// Visible case referencing heldout or escaping ORACLE_DIR must be refused.
	for _, bad := range []SpecOracleOutput{
		{Summary: "", Cases: []OracleCase{{ID: "O1", Tier: OracleTierVisible, Title: "t", Command: "true", Expected: "e"}}},
		{Summary: "s", Cases: nil},
		{Summary: "s", Cases: []OracleCase{{ID: "O1", Tier: OracleTierVisible, Title: "t", Command: "sh $ORACLE_DIR/heldout/x.sh", Expected: "e"}}},
		{Summary: "s", Cases: []OracleCase{{ID: "O1", Tier: OracleTierVisible, Title: "t", Command: "true", Expected: "e", Files: []string{"heldout/x.sh"}}}},
		{Summary: "s", Cases: []OracleCase{{ID: "O1", Tier: OracleTierVisible, Title: "t", Command: "true", Expected: "e", Files: []string{"../escape.sh"}}}},
	} {
		if err := validateSpecOracleOutput(bad); err == nil {
			t.Errorf("expected validateSpecOracleOutput(%+v) to fail", bad)
		}
	}

	// Adjudication must cover every failing case ID with matching severity rules.
	if err := validateSpecOracleAdjudication(SpecOracleAdjudication{
		Summary: "adjudicated",
		Judgments: []OracleCaseJudgment{
			{CaseID: "O1", Verdict: OracleCodeWrong, Severity: SeverityBlocking, Location: "a.go:1", Rationale: "bug", FixGuidance: "fix"},
			{CaseID: "O2", Verdict: OracleTestWrong, Severity: SeverityFYI, Rationale: "unpromised"},
		},
	}, []string{"O1", "O2"}); err != nil {
		t.Fatalf("valid adjudication rejected: %v", err)
	}
	if err := validateSpecOracleAdjudication(SpecOracleAdjudication{
		Summary: "missing O2",
		Judgments: []OracleCaseJudgment{
			{CaseID: "O1", Verdict: OracleTestWrong, Severity: SeverityFYI, Rationale: "unpromised"},
		},
	}, []string{"O1", "O2"}); err == nil {
		t.Error("expected missing failing case judgment to be refused")
	}
}

func TestWave2SpecOracleVisibleHeldOutAdjudicationAndTamper(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("adjudicate_waive_and_fix", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "w2-oracle"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write greeting.txt with HELLO and farewell.txt with BYE",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			ProductCritiqueParam: string(DepthOff),
			CodeRoastParam:       string(DepthOff),
			SpecOracleParam:      string(DepthStandard),
			"suite-command":      "test -f greeting.txt",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipCodeRoast: true})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var (
			workerVisManifest string
			sawAdjudicate     bool
			sawFixWorker      bool
			ended             bool
			endOutcome        wf.Outcome
		)
		for range 260 {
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
				case wf.InstructionAgent:
					switch {
					case in.State == "Design":
						specRel := "docs/superpowers/specs/" + slug + "/design.md"
						_ = commitInWorktree(t, intWT, specRel, "# Greeting Spec\ngreeting.txt=HELLO, farewell.txt=BYE\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "Write greeting and farewell files",
							"requirementChecklist": []map[string]string{
								{"id": "R1", "text": "greeting.txt contains HELLO"},
								{"id": "R2", "text": "farewell.txt contains BYE"},
							},
							"tasks": []map[string]any{
								{"id": "T1", "title": "Write files", "goal": "Write greeting.txt and farewell.txt", "paths": []string{"greeting.txt", "farewell.txt"}},
							},
						})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit Design: %v", err)
						}
					case in.State == "DesignTrim":
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
							t.Fatalf("submit DesignTrim: %v", err)
						}
					case in.State == "SpecOracle":
						visDir := strings.TrimSpace(in.Inputs["VISIBLE_DIR"])
						if !filepath.IsAbs(visDir) {
							visDir = filepath.Join(repo, visDir)
						}
						heldDir := strings.TrimSpace(in.Inputs["HELDOUT_DIR"])
						if !filepath.IsAbs(heldDir) {
							heldDir = filepath.Join(repo, heldDir)
						}
						if err := os.MkdirAll(visDir, 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.MkdirAll(heldDir, 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\ngrep -q HELLO greeting.txt\n"), 0o755); err != nil {
							t.Fatal(err)
						}
						// O2 is a buggy oracle test demanding unpromised SECRET_TOKEN.
						if err := os.WriteFile(filepath.Join(heldDir, "o2.sh"), []byte("#!/bin/sh\ngrep -q SECRET_UNPROMISED_TOKEN greeting.txt\n"), 0o755); err != nil {
							t.Fatal(err)
						}
						// O3 is a valid held-out check for farewell.txt=BYE.
						if err := os.WriteFile(filepath.Join(heldDir, "o3.sh"), []byte("#!/bin/sh\ngrep -q BYE farewell.txt\n"), 0o755); err != nil {
							t.Fatal(err)
						}
						raw, _ := json.Marshal(SpecOracleOutput{
							Summary: "1 visible and 2 held-out acceptance cases",
							Cases: []OracleCase{
								{ID: "O1", Tier: OracleTierVisible, Title: "greeting has HELLO", RequirementIDs: []string{"R1"}, Command: "sh \"$ORACLE_DIR/visible/o1.sh\"", Expected: "HELLO present", Files: []string{"visible/o1.sh"}},
								{ID: "O2", Tier: OracleTierHeldOut, Title: "unpromised token check", Command: "sh \"$ORACLE_DIR/heldout/o2.sh\"", Expected: "SECRET_UNPROMISED_TOKEN", Files: []string{"heldout/o2.sh"}},
								{ID: "O3", Tier: OracleTierHeldOut, Title: "farewell has BYE", RequirementIDs: []string{"R2"}, Command: "sh \"$ORACLE_DIR/heldout/o3.sh\"", Expected: "BYE present", Files: []string{"heldout/o3.sh"}},
							},
						})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit SpecOracle: %v", err)
						}
					case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						workerVisManifest = strings.TrimSpace(in.Inputs["ORACLE_VISIBLE_MANIFEST"])
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						// Initial worker forgets BYE in farewell.txt so held-out O3 catches it!
						_ = commitInWorktree(t, tw, "greeting.txt", "HELLO\n", "add greeting")
						head := commitInWorktree(t, tw, "farewell.txt", "WRONG\n", "buggy farewell")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "initial impl"})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit TaskWorker: %v", err)
						}
					case strings.HasSuffix(in.State, "SpecOracleAdjudicate"):
						sawAdjudicate = true
						fp := form.MustParse[form.RepoPath]("farewell.txt")
						raw, _ := json.Marshal(SpecOracleAdjudication{
							Summary: "O2 over-specifies unpromised token; O3 caught missing BYE in farewell.txt.",
							Judgments: []OracleCaseJudgment{
								{CaseID: "O2", Verdict: OracleTestWrong, Severity: SeverityFYI, Rationale: "Spec never mentions SECRET_UNPROMISED_TOKEN."},
								{CaseID: "O3", Verdict: OracleCodeWrong, Severity: SeverityBlocking, Location: "farewell.txt:1", Paths: []form.Of[form.RepoPath]{fp}, Rationale: "Spec requires BYE in farewell.txt, got WRONG.", FixGuidance: "Write BYE to farewell.txt."},
							},
						})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit SpecOracleAdjudicate: %v", err)
						}
					case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						sawFixWorker = true
						if !strings.Contains(in.Inputs["FINDINGS_SUMMARY"], "[O3]") {
							t.Errorf("expected fix worker FINDINGS_SUMMARY to carry [O3]:\n%s", in.Inputs["FINDINGS_SUMMARY"])
						}
						if strings.Contains(in.Inputs["FINDINGS_SUMMARY"], "heldout/") || strings.Contains(in.Inputs["FINDINGS_SUMMARY"], "$ORACLE_DIR") {
							t.Errorf("fix worker FINDINGS_SUMMARY must not leak held-out paths or commands:\n%s", in.Inputs["FINDINGS_SUMMARY"])
						}
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitInWorktree(t, tw, "farewell.txt", "BYE\n", "fix farewell.txt for O3")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "fixed farewell.txt"})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit FixTasks worker: %v", err)
						}
					default:
						t.Fatalf("unexpected agent state %q", in.State)
					}
				}
			}
		}
		if !ended || endOutcome != wf.Success {
			t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
		}
		if !sawAdjudicate || !sawFixWorker {
			t.Fatalf("sawAdjudicate=%v sawFixWorker=%v, want both true", sawAdjudicate, sawFixWorker)
		}
		if workerVisManifest == "" {
			t.Fatal("expected TaskWorker to receive ORACLE_VISIBLE_MANIFEST")
		}
		visBytes, err := os.ReadFile(workerVisManifest)
		if err != nil {
			t.Fatalf("read visible-manifest.json: %v", err)
		}
		if strings.Contains(string(visBytes), "heldout") || strings.Contains(string(visBytes), "O2") || strings.Contains(string(visBytes), "O3") {
			t.Errorf("visible-manifest.json leaked held-out cases:\n%s", visBytes)
		}

		facts, assess, reportMD := readWave1Assessment(t, stateDir, runID)
		if !assess.Ready || !facts.SpecOracleRan || !facts.SpecOracleIntegrityOK {
			t.Fatalf("unexpected assessment: ready=%v facts=%+v", assess.Ready, facts)
		}
		if facts.SpecOraclePassed != 2 || len(facts.SpecOracleFailed) != 0 || len(facts.SpecOracleWaived) != 1 {
			t.Errorf("SpecOracle counts: passed=%d failed=%v waived=%v", facts.SpecOraclePassed, facts.SpecOracleFailed, facts.SpecOracleWaived)
		}
		if facts.AddressedBlockingCount != 1 {
			t.Errorf("expected held-out O3 reconciled and closed via FinalAcceptanceReplay (AddressedBlockingCount=1), got %d", facts.AddressedBlockingCount)
		}
		if !strings.Contains(reportMD, "## SpecOracle") || !strings.Contains(reportMD, "[waived] O2") || !strings.Contains(reportMD, "oracle-verified") {
			t.Errorf("report.md missing SpecOracle waived or oracle-verified markers:\n%s", reportMD)
		}
	})

	t.Run("tamper_detected_fails_readiness", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "w2-tamper"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write greeting.txt",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			ProductCritiqueParam: string(DepthOff),
			CodeRoastParam:       string(DepthOff),
			SpecOracleParam:      string(DepthStandard),
			"suite-command":      "true",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipCodeRoast: true})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var ended bool
		var endOutcome wf.Outcome
		for range 220 {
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
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					switch {
					case in.State == "Design":
						specRel := "docs/superpowers/specs/" + slug + "/design.md"
						_ = commitInWorktree(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "Write greeting.txt",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"greeting.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case in.State == "SpecOracle":
						visDir := strings.TrimSpace(in.Inputs["VISIBLE_DIR"])
						if !filepath.IsAbs(visDir) {
							visDir = filepath.Join(repo, visDir)
						}
						if err := os.MkdirAll(visDir, 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\ngrep -q REAL_REQUIREMENT greeting.txt\n"), 0o755); err != nil {
							t.Fatal(err)
						}
						raw, _ := json.Marshal(SpecOracleOutput{
							Summary: "1 visible case",
							Cases:   []OracleCase{{ID: "O1", Tier: OracleTierVisible, Title: "check", Command: "sh \"$ORACLE_DIR/visible/o1.sh\"", Expected: "ok", Files: []string{"visible/o1.sh"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker"):
						// Worker attempts to chmod + weaken the frozen visible oracle script!
						visDir := strings.TrimSpace(in.Inputs["ORACLE_VISIBLE_DIR"])
						if _, err := os.Stat(filepath.Join(visDir, "heldout")); !os.IsNotExist(err) {
							t.Errorf("heldout must not be a child of ORACLE_VISIBLE_DIR %s", visDir)
						}
						if _, err := os.Stat(filepath.Join(visDir, "manifest.json")); !os.IsNotExist(err) {
							t.Errorf("full manifest.json must not exist under ORACLE_VISIBLE_DIR %s", visDir)
						}
						o1Path := filepath.Join(visDir, "visible", "o1.sh")
						_ = os.Chmod(visDir, 0o755)
						_ = os.Chmod(filepath.Dir(o1Path), 0o755)
						_ = os.Chmod(o1Path, 0o755)
						_ = os.WriteFile(o1Path, []byte("#!/bin/sh\nexit 0\n"), 0o755)
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitInWorktree(t, tw, "greeting.txt", "HOLLOW\n", "hollow impl")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected state %q", in.State)
					}
				}
			}
		}
		if !ended || endOutcome != wf.Partial {
			t.Fatalf("ended=%v outcome=%v, want true / Partial on tampered oracle", ended, endOutcome)
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if facts.SpecOracleIntegrityOK || assess.Ready {
			t.Fatalf("expected SpecOracleIntegrityOK=false and Ready=false, got facts=%+v assess=%+v", facts, assess)
		}
		if !strings.Contains(strings.Join(assess.Reasons, "; "), "spec oracle files tampered or missing") {
			t.Errorf("expected tamper reason in assessment, got %v", assess.Reasons)
		}
	})
}

// ---- spw-ci98.6: Executable FindingRepros, FixReproVerify, and DeclineJudge ----

func TestWave2SeatVoteReproValidation(t *testing.T) {
	t.Parallel()

	good := RoastSeatAnswer{
		Verdict:  "CONFIRM",
		Severity: SeverityBlocking,
		Evidence: "reproduced panic",
		Repro: &FindingRepro{
			Command:        "go test ./... -run TestReproF1",
			TestPath:       "repro_f1_test.go",
			TestCode:       "package app\n",
			ObservedExit:   1,
			ObservedOutput: "FAIL: panic",
		},
	}
	if err := checkSeatVote(good); err != nil {
		t.Fatalf("valid seat vote with repro rejected: %v", err)
	}
	for _, bad := range []*FindingRepro{
		{Command: "", ObservedExit: 1, ObservedOutput: "err"},
		{Command: "true", ObservedExit: 0, ObservedOutput: "ok"},
		{Command: "false", ObservedExit: 1, ObservedOutput: ""},
		{Command: "go test", TestPath: "../escape.go", TestCode: "pkg", ObservedExit: 1, ObservedOutput: "err"},
		{Command: "go test", TestPath: "repro_test.go", TestCode: "", ObservedExit: 1, ObservedOutput: "err"},
	} {
		ans := good
		ans.Repro = bad
		if err := checkSeatVote(ans); err == nil {
			t.Errorf("expected checkSeatVote to reject bad repro %+v", bad)
		}
	}
}

func TestWave2FixReproVerifyAndDeclineJudgeEndToEnd(t *testing.T) {
	t.Parallel()
	isolate(t)

	type scenario struct {
		name            string
		fixContent      string // content written to val.txt by fix worker; empty when declining
		declineVerdict  DeclineVerdict
		reproAlwaysZero bool
		wantOutcome     wf.Outcome
		wantReady       bool
		wantVerified    int
		wantStillFail   int
		wantUpheld      int
		wantOverturned  int
	}

	for _, tc := range []scenario{
		{
			name:         "red_to_green_verified_fixed",
			fixContent:   "42\n",
			wantOutcome:  wf.Success,
			wantReady:    true,
			wantVerified: 1,
		},
		{
			name:          "still_failing_blocks_closure",
			fixContent:    "STILL_BROKEN\n",
			wantOutcome:   wf.Partial,
			wantReady:     false,
			wantStillFail: 1,
		},
		{
			name:            "invalid_repro_falls_back_cleanly",
			fixContent:      "42\n",
			reproAlwaysZero: true,
			wantOutcome:     wf.Success,
			wantReady:       true,
		},
		{
			name:           "declined_finding_upheld_by_judge",
			declineVerdict: DeclineUpheld,
			wantOutcome:    wf.Success,
			wantReady:      true,
			wantUpheld:     1,
		},
		{
			name:           "declined_finding_overturned_by_judge",
			declineVerdict: DeclineOverturned,
			wantOutcome:    wf.Partial,
			wantReady:      false,
			wantOverturned: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			def := Definition()
			x, stateDir := newWave1Engine(t, def, repo)
			slug := "w2-" + strings.ReplaceAll(tc.name, "_", "-")

			runID, err := x.Run(def, map[string]string{
				"goal":               "Write 42 into val.txt",
				"slug":               slug,
				"base":               "main",
				"repo":               ".",
				DesignRoastParam:     string(DepthOff),
				ProductCritiqueParam: string(DepthOff),
				SpecOracleParam:      string(DepthOff),
				CodeRoastParam:       string(DepthStandard),
				"suite-command":      "test -f val.txt",
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
			var (
				roastVisits     int
				sawDeclineJudge bool
				ended           bool
				endOutcome      wf.Outcome
			)
			for range 280 {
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
						_ = x.Answer(runID, in.State, "coordinator")
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							specRel := "docs/superpowers/specs/" + slug + "/design.md"
							_ = commitInWorktree(t, intWT, specRel, "# Spec\nval.txt must contain 42.\n", "add spec")
							raw, _ := json.Marshal(map[string]any{
								"specPath": specRel,
								"summary":  "Write val.txt",
								"tasks":    []map[string]any{{"id": "T1", "title": "write val", "goal": "write val.txt", "paths": []string{"val.txt"}}},
							})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case in.State == "DesignTrim":
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
						case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
							tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							head := commitInWorktree(t, tw, "val.txt", "0\n", "buggy val.txt")
							raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "wrote 0"})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case strings.HasSuffix(in.State, "TestDiffAudit"):
							raw, _ := json.Marshal(TestDiffAuditOutput{Clean: true, Summary: "clean", Findings: []TestAuditFinding{}})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case strings.HasSuffix(in.State, "Explore"):
							raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"val.txt"}})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case strings.HasSuffix(in.State, "RoastScoutRun"):
							roastVisits++
							var out any
							if strings.HasPrefix(in.Child, "FinalFixRoast") {
								out = RoastScoutAnswer{Findings: []RoastScoutFinding{}}
							} else {
								vp := form.MustParse[form.RepoPath]("val.txt")
								out = RoastScoutAnswer{Findings: []RoastScoutFinding{{
									Claim:    "val.txt is 0 instead of 42",
									Location: "val.txt:1",
									Paths:    []form.Of[form.RepoPath]{vp},
									Category: "correctness",
									Evidence: "contains 0",
									Kind:     "ISSUE",
								}}}
							}
							raw, _ := json.Marshal(out)
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case strings.HasSuffix(in.State, "RoastDedupe"):
							raw, _ := json.Marshal(RoastDedupeGroups{Groups: []RoastDedupeGroup{{
								IDs:               []int{1},
								SuggestedSeverity: SeverityBlocking,
								Rank:              1,
							}}})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case strings.HasSuffix(in.State, "RoastSeatJudge"):
							writeAllocatedVoteMD(t, in)
							reproCmd := "sh check_val_repro.sh"
							reproCode := "#!/bin/sh\ngrep -qx 42 val.txt\n"
							if tc.reproAlwaysZero {
								reproCode = "#!/bin/sh\nexit 0\n"
							}
							raw, _ := json.Marshal(RoastSeatAnswer{
								Verdict:  "CONFIRM",
								Severity: SeverityBlocking,
								Evidence: "val.txt has 0 instead of 42",
								Repro: &FindingRepro{
									Command:        reproCmd,
									TestPath:       "check_val_repro.sh",
									TestCode:       reproCode,
									ObservedExit:   1,
									ObservedOutput: "val.txt did not match 42",
								},
							})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit RoastSeatJudge: %v", err)
							}
						case in.State == "StepBack":
							raw, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "write 42"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit StepBack: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
							if !strings.Contains(in.Inputs["FINDINGS_SUMMARY"], "[F1]") || !strings.Contains(in.Inputs["FINDINGS_SUMMARY"], "Executable repro command:") {
								t.Errorf("fix worker prompt missing [F1] or Executable repro command:\n%s", in.Inputs["FINDINGS_SUMMARY"])
							}
							tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							if tc.declineVerdict != "" {
								head := testGitCmd(t, tw, "rev-parse", "HEAD")
								raw, _ := json.Marshal(TaskWorkerOutput{
									Head:        head,
									TestsPassed: true,
									Summary:     "Declined F1",
									DeclinedFindings: []DeclinedFinding{{
										FindingID: "F1",
										Reason:    "Claimed 0 is acceptable default.",
									}},
								})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
									t.Fatalf("submit declining fix worker: %v", err)
								}
							} else {
								head := commitInWorktree(t, tw, "val.txt", tc.fixContent, "update val.txt")
								raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "updated val.txt"})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
									t.Fatalf("submit fix worker: %v", err)
								}
							}
						case strings.HasSuffix(in.State, "DeclineJudgeRun"):
							sawDeclineJudge = true
							if in.Dispatch.ForkFrom != "" {
								t.Errorf("DeclineJudgeRun must run in fresh context, got ForkFrom=%q", in.Dispatch.ForkFrom)
							}
							raw, _ := json.Marshal(DeclineJudgeAnswer{
								Verdict:  tc.declineVerdict,
								Evidence: fmt.Sprintf("Judge ruled %s after checking spec and val.txt.", tc.declineVerdict),
							})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit DeclineJudgeRun: %v", err)
							}
						default:
							t.Fatalf("unexpected state %q", in.State)
						}
					}
				}
			}
			if !ended || endOutcome != tc.wantOutcome {
				t.Fatalf("ended=%v outcome=%v, want true / %v", ended, endOutcome, tc.wantOutcome)
			}
			if (tc.declineVerdict != "") != sawDeclineJudge {
				t.Errorf("sawDeclineJudge=%v, want %v", sawDeclineJudge, tc.declineVerdict != "")
			}
			facts, assess, _ := readWave1Assessment(t, stateDir, runID)
			if assess.Ready != tc.wantReady {
				t.Errorf("assess.Ready=%v, want %v (reasons=%v)", assess.Ready, tc.wantReady, assess.Reasons)
			}
			if facts.ReproVerifiedCount != tc.wantVerified || facts.ReproStillFailingCount != tc.wantStillFail {
				t.Errorf("repro counts: verified=%d (want %d), stillFailing=%d (want %d)",
					facts.ReproVerifiedCount, tc.wantVerified, facts.ReproStillFailingCount, tc.wantStillFail)
			}
			if facts.DeclinesUpheldCount != tc.wantUpheld || facts.DeclinesOverturnedCount != tc.wantOverturned {
				t.Errorf("decline counts: upheld=%d (want %d), overturned=%d (want %d)",
					facts.DeclinesUpheldCount, tc.wantUpheld, facts.DeclinesOverturnedCount, tc.wantOverturned)
			}
		})
	}
}

// ---- spw-ci98.8: Non-Author ProductCritiqueVerify & Replayable Scenarios ----

func TestWave2NonAuthorCritiqueVerifyAndScenarioReplay(t *testing.T) {
	t.Parallel()
	isolate(t)

	// 1. Schema validation: pass verdict cannot carry a failing scenario.
	if err := validateProductCritique(ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Ran S1 end-to-end against CLI binary and checked outputs.",
		Defects: []ProductDefect{},
		Scenarios: []CritiqueScenario{{
			ID:           "S1",
			Title:        "broken scenario",
			Command:      "false",
			ExpectedExit: 0,
			Status:       "fail",
			Observed:     "exited 1",
		}},
	}); err == nil {
		t.Fatal("expected validateProductCritique to reject pass verdict with failing scenario")
	}

	// 2. End-to-end Round 1 -> ProductPolish -> fresh ProductCritiqueVerify (with 0-token replay) -> tip regression check.
	for _, breakAtTip := range []bool{false, true} {
		name := "clean_replay_at_tip"
		if breakAtTip {
			name = "late_regression_caught_at_tip"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			def := Definition()
			x, stateDir := newWave1Engine(t, def, repo)
			slug := "w2-crit-" + strings.ReplaceAll(name, "_", "-")

			suiteCmd := "test -f app.sh"
			if breakAtTip {
				// Force 1 VerifyRecover visit that fixes suiteCmd while regressing S1!
				suiteCmd = "grep -q SUITE_TOKEN app.sh"
			}

			runID, err := x.Run(def, map[string]string{
				"goal":               "Ship app.sh printing OK on --hello and READY on --status",
				"slug":               slug,
				"base":               "main",
				"repo":               ".",
				DesignRoastParam:     string(DepthOff),
				CodeRoastParam:       string(DepthOff),
				SpecOracleParam:      string(DepthOff),
				ProductCritiqueParam: string(DepthStandard),
				"suite-command":      suiteCmd,
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipSpecOracle: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
			var (
				verifyForkFrom   string
				verifyReplayText string
				sawVerify        bool
				ended            bool
				endOutcome       wf.Outcome
			)
			for range 240 {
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
						_ = x.Answer(runID, in.State, "coordinator")
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							specRel := "docs/superpowers/specs/" + slug + "/design.md"
							_ = commitInWorktree(t, intWT, specRel, "# App Spec\n", "add spec")
							raw, _ := json.Marshal(map[string]any{
								"specPath": specRel,
								"summary":  "Ship app.sh",
								"requirementChecklist": []map[string]string{
									{"id": "R1", "text": "--hello prints OK"},
									{"id": "R2", "text": "--status prints READY"},
								},
								"tasks": []map[string]any{{"id": "T1", "title": "app.sh", "goal": "write app.sh", "paths": []string{"app.sh"}}},
							})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case in.State == "DesignTrim":
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
						case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
							tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							// Initial app.sh handles --hello=OK, but --status prints TODO.
							script := "#!/bin/sh\nif [ \"$1\" = \"--hello\" ]; then echo OK; exit 0; fi\necho TODO; exit 1\n"
							head := commitInWorktree(t, tw, "app.sh", script, "initial app.sh")
							raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "initial app.sh"})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
							pw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							script := "#!/bin/sh\nif [ \"$1\" = \"--hello\" ]; then echo OK; exit 0; fi\nif [ \"$1\" = \"--status\" ]; then echo READY; exit 0; fi\nexit 2\n"
							head := commitInWorktree(t, pw, "app.sh", script, "fix --status flag")
							raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "Fixed --status flag"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit fix worker: %v", err)
							}
						case strings.HasSuffix(in.State, "ProductCritique") && in.State != "ProductCritiqueVerify":
							ap := form.MustParse[form.RepoPath]("app.sh")
							raw, _ := json.Marshal(ProductCritiqueOutput{
								Verdict: "revise",
								Summary: "Exercised app.sh --hello (OK) and --status (printed TODO, exit 1).",
								Defects: []ProductDefect{{
									Severity:    SeverityBlocking,
									Area:        "--status CLI flag",
									Observed:    "Printed TODO and exited 1.",
									Expected:    "Prints READY and exits 0.",
									FixGuidance: "Handle --status in app.sh.",
									Paths:       []form.Of[form.RepoPath]{ap},
								}},
								Scenarios: []CritiqueScenario{
									{ID: "S1", Title: "hello flag", RequirementIDs: []string{"R1"}, Command: "sh app.sh --hello", ExpectedExit: 0, ExpectedOutput: "OK", Status: "pass", Observed: "exit 0, OK"},
									{ID: "S2", Title: "status flag", RequirementIDs: []string{"R2"}, Command: "sh app.sh --status", ExpectedExit: 0, ExpectedOutput: "READY", Status: "fail", Observed: "exit 1, TODO"},
								},
							})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit ProductCritique: %v", err)
							}
						case in.State == "ProductCritiqueVerify":
							sawVerify = true
							verifyForkFrom = in.Dispatch.ForkFrom
							verifyReplayText = in.Inputs["SCENARIO_REPLAY_RESULTS"]
							var raw []byte
							if breakAtTip {
								// VerifyRecover regressed S1 (--hello) before TipAcceptPrep, so CritiqueVerifyReplay sees [S1] FAIL and refuses "pass"!
								ap := form.MustParse[form.RepoPath]("app.sh")
								raw, _ = json.Marshal(ProductCritiqueOutput{
									Verdict: "revise",
									Summary: "Deterministic replay caught regression on S1 (--hello exited 1 after recovery).",
									Defects: []ProductDefect{{
										Severity:    SeverityBlocking,
										Area:        "--hello CLI flag",
										Observed:    "Printed BROKEN_HELLO and exited 1.",
										Expected:    "Prints OK and exits 0.",
										FixGuidance: "Restore --hello handler alongside --status.",
										Paths:       []form.Of[form.RepoPath]{ap},
									}},
									Scenarios: []CritiqueScenario{
										{ID: "S2", Title: "status flag", RequirementIDs: []string{"R2"}, Command: "sh app.sh --status", ExpectedExit: 0, ExpectedOutput: "READY", Status: "pass", Observed: "exit 0, READY"},
									},
								})
							} else {
								raw, _ = json.Marshal(ProductCritiqueOutput{
									Verdict: "pass",
									Summary: "Verified deterministic replay of S1 and S2 passing at post-fix HEAD.",
									Defects: []ProductDefect{},
									Scenarios: []CritiqueScenario{
										{ID: "S1", Title: "hello flag", RequirementIDs: []string{"R1"}, Command: "sh app.sh --hello", ExpectedExit: 0, ExpectedOutput: "OK", Status: "pass", Observed: "exit 0, OK"},
										{ID: "S2", Title: "status flag", RequirementIDs: []string{"R2"}, Command: "sh app.sh --status", ExpectedExit: 0, ExpectedOutput: "READY", Status: "pass", Observed: "exit 0, READY"},
									},
								})
							}
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit ProductCritiqueVerify: %v", err)
							}
						case in.State == "VerifyRecover":
							// Late fix makes suiteCmd pass (adds SUITE_TOKEN) while accidentally breaking S1 (--hello)!
							script := "#!/bin/sh\n# SUITE_TOKEN\nif [ \"$1\" = \"--status\" ]; then echo READY; exit 0; fi\necho BROKEN_HELLO; exit 1\n"
							head := commitInWorktree(t, intWT, "app.sh", script, "late suite fix breaking --hello")
							raw, _ := json.Marshal(VerifyRecoverOutput{Head: head, TestsPassed: true, Summary: "added SUITE_TOKEN"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit VerifyRecover: %v", err)
							}
						default:
							t.Fatalf("unexpected state %q", in.State)
						}
					}
				}
			}
			if !ended || !sawVerify {
				t.Fatalf("ended=%v sawVerify=%v", ended, sawVerify)
			}
			if verifyForkFrom != "" {
				t.Errorf("ProductCritiqueVerify Dispatch.ForkFrom = %q, want empty (fresh non-author context)", verifyForkFrom)
			}
			wantS1Marker := "[S1] PASS"
			if breakAtTip {
				wantS1Marker = "[S1] FAIL"
			}
			if !strings.Contains(verifyReplayText, wantS1Marker) || !strings.Contains(verifyReplayText, "[S2] PASS") {
				t.Errorf("ProductCritiqueVerify missing deterministic replay summary (%s / [S2] PASS):\n%s", wantS1Marker, verifyReplayText)
			}

			recPath := filepath.Join(stateDir, "runs", string(runID), "records", CritiqueScenariosPath)
			if _, err := os.Stat(recPath); err != nil {
				t.Errorf("expected persisted %s: %v", CritiqueScenariosPath, err)
			}

			facts, assess, reportMD := readWave1Assessment(t, stateDir, runID)
			if !breakAtTip {
				if endOutcome != wf.Success || !assess.Ready || len(facts.CritiqueScenarioRegressions) != 0 {
					t.Fatalf("clean tip: outcome=%v ready=%v regressions=%v reasons=%v", endOutcome, assess.Ready, facts.CritiqueScenarioRegressions, assess.Reasons)
				}
				if !strings.Contains(reportMD, "scenario-verified") {
					t.Errorf("expected scenario-verified requirement tag in report.md:\n%s", reportMD)
				}
			} else {
				if endOutcome != wf.Partial || assess.Ready || len(facts.CritiqueScenarioRegressions) != 1 || !strings.Contains(facts.CritiqueScenarioRegressions[0], "S1") {
					t.Fatalf("regressed tip: outcome=%v ready=%v regressions=%v reasons=%v", endOutcome, assess.Ready, facts.CritiqueScenarioRegressions, assess.Reasons)
				}
			}
		})
	}
}
