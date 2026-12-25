package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func trimPlanJSON(t *testing.T, specRel, summary string, tasks []TaskSpec) json.RawMessage {
	t.Helper()
	sp, err := form.Parse[form.RepoPath](specRel)
	if err != nil {
		t.Fatal(err)
	}
	b, err := json.Marshal(DesignPlan{SpecPath: &sp, Summary: summary, Tasks: tasks})
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func trimTaskSpec(t *testing.T, id, title, goal, p string, after ...string) TaskSpec {
	t.Helper()
	rp, err := form.Parse[form.RepoPath](p)
	if err != nil {
		t.Fatal(err)
	}
	return TaskSpec{ID: id, Title: title, Goal: goal, Paths: []form.Of[form.RepoPath]{rp}, After: after}
}

// passThroughDesignTrim returns a valid DesignTrimResult retaining PRIOR_PLAN
// unchanged, for existing offline tests that drive through DesignTrim.
func passThroughDesignTrim(t *testing.T, in wf.Instruction) json.RawMessage {
	t.Helper()
	return passThroughDesignTrimInputs(t, in.Inputs)
}

func passThroughDesignTrimInputs(t *testing.T, inputs map[string]string) json.RawMessage {
	t.Helper()
	var prior DesignPlan
	if err := json.Unmarshal([]byte(inputs["PRIOR_PLAN"]), &prior); err != nil {
		t.Fatalf("unmarshal PRIOR_PLAN for DesignTrim: %v", err)
	}
	decs := make([]DesignTrimDecision, 0, len(prior.Tasks))
	for _, task := range prior.Tasks {
		decs = append(decs, DesignTrimDecision{
			Item:        task.ID,
			Requirement: "Goal",
			Action:      "kept",
			Reason:      "Retained in offline test.",
		})
	}
	if len(decs) == 0 {
		decs = append(decs, DesignTrimDecision{
			Item:        "design",
			Requirement: "Goal",
			Action:      "kept",
			Reason:      "Retained in offline test.",
		})
	}
	b, err := json.Marshal(DesignTrimResult{Plan: prior, Decisions: decs})
	if err != nil {
		t.Fatalf("marshal DesignTrimResult: %v", err)
	}
	return b
}

// passThroughSpecOracle authors a minimal green visible oracle case for offline
// tests that drive through SpecOracle without focusing on oracle failures.
func passThroughSpecOracle(t *testing.T, in wf.Instruction) json.RawMessage {
	t.Helper()
	return passThroughSpecOracleInputs(t, in.Workspace, in.Inputs)
}

func passThroughSpecOracleInputs(t *testing.T, workspace string, inputs map[string]string) json.RawMessage {
	t.Helper()
	visDir := strings.TrimSpace(inputs["VISIBLE_DIR"])
	if visDir != "" {
		if !filepath.IsAbs(visDir) && workspace != "" {
			visDir = filepath.Join(workspace, visDir)
		}
		if err := os.MkdirAll(visDir, 0o755); err != nil {
			t.Fatalf("mkdir VISIBLE_DIR: %v", err)
		}
		if err := os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write o1.sh: %v", err)
		}
	}
	raw, err := json.Marshal(SpecOracleOutput{
		Summary: "Authored baseline public contract smoke check.",
		Cases: []OracleCase{{
			ID:       "O1",
			Tier:     OracleTierVisible,
			Title:    "Workspace public contract smoke check",
			Command:  "true",
			Expected: "Workspace contract check exits 0.",
			Files:    []string{"visible/o1.sh"},
		}},
	})
	if err != nil {
		t.Fatalf("marshal passThroughSpecOracle: %v", err)
	}
	return raw
}

// TestDesignTrimRemovesUnsupportedWorkAndFeedsDownstream verifies sw-x28g on
// SuperAuto: DesignTrim renders the goal/NFR/reverse-coverage prompt, removes
// an unsupported task + spec mechanism, records decisions and disagreements,
// and downstream TaskGraph executes only the retained task against the updated spec.
func TestDesignTrimRemovesUnsupportedWorkAndFeedsDownstream(t *testing.T) {
	t.Parallel()
	isolate(t)

	const (
		userGoal = "Add a --quiet flag to suppress status banners."
		userNFR  = "Zero new runtime dependencies."
		specRel  = "docs/superpowers/specs/trim-demo/spec.md"
	)

	repo := preflightReadyRepo(t, "main")
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	d := Definition()
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(d, map[string]string{
		"slug":         "trim-demo",
		"base":         "main",
		"repo":         ".",
		"goal":         userGoal,
		"nfr":          userNFR,
		"design-mode":  "autonomous",
		"design-roast": "off",
	}, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees", "super-auto", "trim-demo")
	specAbs := filepath.Join(intWT, specRel)
	t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet flag", "cmd/flag.go")
	t2 := trimTaskSpec(t, "T2", "Add telemetry cache", "Build unused telemetry cache", "cmd/cache.go", "T1")

	var sawTrim bool
	var spawnedTasks []string
	for range 64 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				goto done
			}
			if in.Kind != wf.InstructionAgent {
				t.Fatalf("unexpected non-agent instruction %v in %s", in.Kind, in.State)
			}
			switch in.State {
			case "Design":
				if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(specAbs, []byte("# Spec\n\n## Flag\nAdd --quiet.\n\n## Telemetry Cache\nUnrequested.\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				out := trimPlanJSON(t, specRel, "initial with extra cache", []TaskSpec{t1, t2})
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit Design: err=%v refusal=%v", err, sub.Refusal)
				}
			case "DesignTrim":
				sawTrim = true
				for _, want := range []string{
					"### Original user goal",
					userGoal,
					"### Non-functional requirements (NFRs)",
					userNFR,
					"Would the requirement still be met if this mechanism or task were removed?",
					"persisted artifact or state file not named",
					"cite the specific goal sentence that",
					"Build unused telemetry cache",
				} {
					if !strings.Contains(in.Prompt, want) {
						t.Errorf("DesignTrim prompt missing %q", want)
					}
				}
				// Write the revised spec to TRIM_SPEC_PATH; DesignTrim must not edit specAbs directly.
				candRel := strings.TrimSpace(in.Inputs["TRIM_SPEC_PATH"])
				if candRel == "" {
					t.Fatal("DesignTrim missing TRIM_SPEC_PATH input")
				}
				candAbs := candRel
				if !filepath.IsAbs(candAbs) {
					candAbs = filepath.Join(repo, candAbs)
				}
				if err := os.MkdirAll(filepath.Dir(candAbs), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(candAbs, []byte("# Spec\n\n## Flag\nAdd --quiet.\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				// Before accepted submission, the live spec file must still be untouched.
				beforeBytes, err := os.ReadFile(specAbs)
				if err != nil {
					t.Fatalf("read spec before submit: %v", err)
				}
				if !strings.Contains(string(beforeBytes), "Telemetry Cache") {
					t.Fatalf("spec was modified before DesignTrim submission: %s", string(beforeBytes))
				}
				trimTarget := strings.TrimSpace(in.Inputs["TRIM_SPEC_TARGET"])
				if trimTarget == "" {
					t.Fatal("DesignTrim missing TRIM_SPEC_TARGET input")
				}
				sp, _ := form.Parse[form.RepoPath](trimTarget)
				res := DesignTrimResult{
					Plan: DesignPlan{SpecPath: &sp, Summary: "trimmed to --quiet only", Tasks: []TaskSpec{t1}},
					Decisions: []DesignTrimDecision{
						{Item: "T1", Requirement: "Goal: add --quiet flag", Action: "kept", Reason: "Removing T1 leaves --quiet unimplemented."},
						{Item: "T2 (Telemetry Cache)", Requirement: "none", Action: "removed", Reason: "Removing T2 still satisfies the goal, NFRs, and repo invariants."},
					},
					Disagreements: []string{"Noted T1 keeps flag parsing simple without a config struct."},
				}
				out, _ := json.Marshal(res)
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit DesignTrim: err=%v refusal=%v", err, sub.Refusal)
				}
			case "SpecOracle":
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
					t.Fatalf("submit SpecOracle: %v", err)
				}
			case "SpecExplore":
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)}); err != nil {
					t.Fatalf("submit SpecExplore: %v", err)
				}
			case "task-worker/TaskWorker", "task-worker-forked/TaskWorker":
				spawnedTasks = append(spawnedTasks, strings.TrimSpace(in.Inputs["TASK_ID"]))
				if gotSpec := strings.TrimSpace(in.Inputs["SPEC_PATH"]); !strings.HasSuffix(gotSpec, "spec-trim-1.md") {
					t.Errorf("TaskWorker SPEC_PATH = %q, want versioned spec-trim-1.md", gotSpec)
				}
				goto done
			default:
				t.Fatalf("unexpected agent state %s", in.State)
			}
		}
	}
done:
	if !sawTrim {
		recs, _ := wf.ReadJournal(stateDir, runID)
		for _, r := range recs {
			if r.State == "DesignTrim" || r.State == "DesignTrimPrep" || r.Kind == wf.JournalDegraded || r.Kind == wf.JournalRefused {
				t.Logf("journal: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
			}
		}
		t.Fatal("DesignTrim did not run")
	}
	if len(spawnedTasks) != 1 || spawnedTasks[0] != "T1" {
		recs, _ := wf.ReadJournal(stateDir, runID)
		for _, r := range recs {
			t.Logf("journal: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
		}
		t.Fatalf("TaskGraph spawned %v, want only [T1] after DesignTrim removed T2", spawnedTasks)
	}
	// Original spec remains untouched; versioned spec-trim-1.md is committed without removed mechanism.
	origData, err := os.ReadFile(specAbs)
	if err != nil {
		t.Fatalf("read original spec: %v", err)
	}
	if !strings.Contains(string(origData), "Telemetry Cache") {
		t.Fatalf("original spec should remain untouched:\n%s", string(origData))
	}
	versionedAbs := filepath.Join(intWT, "docs/superpowers/specs/trim-demo/spec-trim-1.md")
	specData, err := os.ReadFile(versionedAbs)
	if err != nil {
		t.Fatalf("read versioned trimmed spec: %v", err)
	}
	if strings.Contains(string(specData), "Telemetry Cache") {
		t.Fatalf("trimmed spec still contains removed mechanism:\n%s", string(specData))
	}
	if committed := testGitCmd(t, intWT, "show", "HEAD:docs/superpowers/specs/trim-demo/spec-trim-1.md"); committed != strings.TrimSpace(string(specData)) {
		t.Fatalf("versioned trimmed spec not committed on HEAD:\ngot:\n%s\nwant:\n%s", committed, string(specData))
	}
}

// TestDesignTrimUnavailableContinuesWithoutStalePlan verifies that:
//  1. An Unavailable DesignTrim after Design continues on the existing route keeping Design's plan.
//  2. DesignTrim is single-pass (does NOT re-run after DesignRefine).
//  3. Subsequent DesignRefine outputs replace the active plan cleanly without stale disagreements.
func TestDesignTrimUnavailableContinuesWithoutStalePlan(t *testing.T) {
	t.Parallel()
	isolate(t)

	const specRel = "docs/superpowers/specs/unavail-demo/spec.md"
	repo := preflightReadyRepo(t, "main")
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	d := SuperDesign()
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(d, map[string]string{
		"slug":         "unavail-demo",
		"base":         "main",
		"repo":         ".",
		"goal":         "Add --quiet flag.",
		"design-mode":  "interactive",
		"design-roast": "off",
	}, Options{Autonomous: false})
	if err != nil {
		t.Fatalf("start run: %v", err)
	}

	t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
	trimVisits := 0
	refineVisits := 0
	gateVisits := 0
	var gateBriefs []string

	for range 64 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				goto done
			}
			if in.Kind == wf.InstructionHumanGate && in.State == "DesignGate" {
				gateVisits++
				briefPath := filepath.Join(stateDir, "runs", string(runID), "records", "design-gate-"+itoa(gateVisits)+".md")
				raw, err := os.ReadFile(briefPath)
				if err != nil {
					t.Fatalf("read gate brief %d: %v", gateVisits, err)
				}
				gateBriefs = append(gateBriefs, string(raw))
				ans := DesignGateRevise
				if gateVisits == 3 {
					ans = DesignGateApprove
				}
				if err := x.Answer(runID, in.State, string(ans)); err != nil {
					t.Fatalf("answer gate %d: %v", gateVisits, err)
				}
				continue
			}
			if in.Kind == wf.InstructionRecovery {
				if err := x.(*wf.Engine).Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
					t.Fatalf("recover %s: %v", in.Name, err)
				}
				continue
			}
			if in.Kind != wf.InstructionAgent {
				t.Fatalf("unexpected instruction %v in %s", in.Kind, in.State)
			}
			switch in.State {
			case "Design":
				out := trimPlanJSON(t, specRel, "initial v1", []TaskSpec{t1})
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit Design: err=%v refusal=%v", err, sub.Refusal)
				}
			case "DesignRefine":
				refineVisits++
				summary := "refined v2"
				if refineVisits == 2 {
					summary = "refined v3"
				}
				out := trimPlanJSON(t, specRel, summary, []TaskSpec{t1})
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit DesignRefine %d: err=%v refusal=%v", refineVisits, err, sub.Refusal)
				}
			case "DesignTrim":
				trimVisits++
				if _, err := x.(*wf.Engine).FailedAs(runID, in.Name, "reviewer unavailable", wf.FailBlocked); err != nil {
					t.Fatalf("fail DesignTrim %d: %v", trimVisits, err)
				}
			default:
				t.Fatalf("unexpected agent state %s", in.State)
			}
		}
	}
done:
	if trimVisits != 1 || refineVisits != 2 || gateVisits != 3 {
		t.Fatalf("counts trim=%d refine=%d gate=%d, want 1/2/3", trimVisits, refineVisits, gateVisits)
	}
	if !strings.Contains(gateBriefs[0], "initial v1") {
		t.Errorf("gate brief 1 should carry initial v1 after unavailable trim:\n%s", gateBriefs[0])
	}
	if !strings.Contains(gateBriefs[1], "refined v2") || strings.Contains(gateBriefs[1], "Trim Disagreements") {
		t.Errorf("gate brief 2 should carry refined v2 with no stale trim disagreements:\n%s", gateBriefs[1])
	}
	if !strings.Contains(gateBriefs[2], "refined v3") || strings.Contains(gateBriefs[2], "Trim Disagreements") {
		t.Errorf("gate brief 3 should carry refined v3 with no stale trim disagreements:\n%s", gateBriefs[2])
	}
}

// TestDesignTrimCountsAcrossRoastAndRefineConfigs verifies bounded DesignTrim
// pass counts (1 after Design, +1 after DesignRefine) across roast=off,
// roast=standard clean, and roast=standard blocking->refine.
func TestDesignTrimCountsAcrossRoastAndRefineConfigs(t *testing.T) {
	t.Parallel()
	const specRel = "docs/superpowers/specs/counts-demo/spec.md"

	for _, tc := range []struct {
		name        string
		roast       string
		blocking    bool
		wantTrims   int
		wantRoasts  int
		wantRefines int
	}{
		{name: "roast_off", roast: "off", wantTrims: 1, wantRoasts: 0, wantRefines: 0},
		{name: "roast_clean", roast: "standard", blocking: false, wantTrims: 1, wantRoasts: 1, wantRefines: 0},
		{name: "roast_blocking_refine", roast: "standard", blocking: true, wantTrims: 1, wantRoasts: 1, wantRefines: 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			isolate(t)

			repo := preflightReadyRepo(t, "main")
			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			d := SuperDesign()
			stateDir := filepath.Join(t.TempDir(), "state")
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{d},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			runID, err := x.Run(d, map[string]string{
				"slug":         "counts-demo",
				"base":         "main",
				"repo":         ".",
				"goal":         "Add --quiet flag.",
				"design-mode":  "autonomous",
				"design-roast": tc.roast,
			}, Options{Autonomous: true})
			if err != nil {
				t.Fatalf("start: %v", err)
			}

			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
			trims, roasts, refines := 0, 0, 0
			emitted := false
			for range 128 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatalf("next: %v", err)
				}
				if len(ins) == 0 {
					continue
				}
				for _, in := range ins {
					if in.Kind == wf.InstructionEnded {
						t.Logf("ended early: state=%s outcome=%s brief=%s", in.State, in.Outcome, in.Brief)
						goto done
					}
					if in.Kind == wf.InstructionRecovery {
						if err := x.(*wf.Engine).Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
							t.Fatalf("Recover give-up %s: %v", in.State, err)
						}
						continue
					}
					if in.Kind != wf.InstructionAgent {
						t.Fatalf("unexpected non-agent instruction kind=%v state=%s brief=%s", in.Kind, in.State, in.Brief)
					}
					if in.Kind != wf.InstructionAgent {
						t.Fatalf("unexpected non-agent instruction %v in %s", in.Kind, in.State)
					}
					switch {
					case in.State == "Design":
						out := trimPlanJSON(t, specRel, "initial", []TaskSpec{t1})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit Design: err=%v refusal=%v", err, sub.Refusal)
						}
					case in.State == "DesignTrim":
						trims++
						sp, _ := form.Parse[form.RepoPath](specRel)
						res := DesignTrimResult{
							Plan:      DesignPlan{SpecPath: &sp, Summary: "trimmed", Tasks: []TaskSpec{t1}},
							Decisions: []DesignTrimDecision{{Item: "T1", Requirement: "Goal", Action: "kept", Reason: "Required."}},
						}
						out, _ := json.Marshal(res)
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit DesignTrim: err=%v refusal=%v", err, sub.Refusal)
						}
					case in.State == "DesignStepBack":
						out, _ := json.Marshal(designStepBackAdvice{
							Diagnosis: "Missing error handling stems from underspecified exit codes.",
							Guidance:  "Specify exit codes and error reporting in spec.md.",
						})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit DesignStepBack: err=%v refusal=%v", err, sub.Refusal)
						}
					case in.State == "DesignRefine":
						refines++
						out := trimPlanJSON(t, specRel, "refined", []TaskSpec{t1})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit DesignRefine: err=%v refusal=%v", err, sub.Refusal)
						}
					case strings.HasSuffix(in.State, "RoastExplore"):
						out, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"spec.md"}})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit explore: err=%v refusal=%v", err, sub.Refusal)
						}
					case strings.HasSuffix(in.State, "RoastScoutRun") || strings.HasSuffix(in.State, "RoastScoutRunOther"):
						if roasts == 0 {
							roasts = 1
						}
						findings := []RoastScoutFinding{}
						if tc.blocking && !emitted {
							emitted = true
							findings = []RoastScoutFinding{{
								Claim:    "Missing error handling",
								Location: "spec.md:1",
								Category: "completeness",
								Evidence: "No error path",
								Kind:     "ISSUE",
							}}
						}
						out, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit scout: err=%v refusal=%v", err, sub.Refusal)
						}
					case strings.HasSuffix(in.State, "RoastDedupe"):
						var pool []struct {
							ID int `json:"id"`
						}
						_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
						var groups []RoastDedupeGroup
						for i, p := range pool {
							groups = append(groups, RoastDedupeGroup{IDs: []int{p.ID}, SuggestedSeverity: SeverityBlocking, Rank: i + 1})
						}
						out, _ := json.Marshal(RoastDedupeGroups{Groups: groups})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit dedupe: err=%v refusal=%v", err, sub.Refusal)
						}
					case strings.HasSuffix(in.State, "RoastSeatJudge"):
						for _, f := range strings.Fields(in.Prompt) {
							f = strings.Trim(f, "`.,:;()[]\"'")
							if filepath.IsAbs(f) && strings.HasSuffix(f, "/vote.md") {
								_ = os.MkdirAll(filepath.Dir(f), 0o755)
								_ = os.WriteFile(f, []byte("evidence\n"), 0o644)
							}
						}
						out, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking, Evidence: "confirmed blocking"})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit judge: err=%v refusal=%v", err, sub.Refusal)
						}
					case strings.HasSuffix(in.State, "RoastReport"):
						out, _ := json.Marshal(RoastReportResult{
							Verdict:       RoastHeadlineVerdict(SeverityBlocking),
							Qualifiers:    []string{},
							Confirmed:     []ReportFinding{{FindingID: "F1", Severity: SeverityBlocking, Location: "spec.md:1", Claim: "Missing error handling", Evidence: "confirmed blocking"}},
							Rejected:      []string{},
							Nits:          []string{},
							Escalations:   []string{},
							SeatAgreement: "1/1",
						})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit report: err=%v refusal=%v", err, sub.Refusal)
						}
					default:
						t.Fatalf("unexpected agent state %s", in.State)
					}
				}
			}
		done:
			if trims != tc.wantTrims || roasts != tc.wantRoasts || refines != tc.wantRefines {
				t.Fatalf("%s: got trims=%d roasts=%d refines=%d, want %d/%d/%d",
					tc.name, trims, roasts, refines, tc.wantTrims, tc.wantRoasts, tc.wantRefines)
			}
		})
	}
}

// TestDesignTrimPartialSpecEditNotPromotedOnFailure verifies that if the
// DesignTrim reviewer writes a revised spec to TRIM_SPEC_PATH and then cannot
// submit (blocked) or is exhausted, the live spec in the integration worktree
// remains untouched and consistent with the fallback earlier task DAG.
func TestDesignTrimPartialSpecEditNotPromotedOnFailure(t *testing.T) {
	t.Parallel()
	isolate(t)

	cases := []struct {
		name      string
		failClass wf.FailureClass
	}{
		{name: "blocked_cannot_submit", failClass: wf.FailBlocked},
		{name: "exhausted_give_up", failClass: wf.FailTransient},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			stateDir := filepath.Join(t.TempDir(), "state")

			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			def := Definition()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})

			runID, err := x.Run(def, map[string]string{
				"goal":           "Add --quiet flag",
				"slug":           "trim-fail-" + tc.name,
				"base":           "main",
				"repo":           ".",
				DesignModeParam:  string(DesignModeAutonomous),
				DesignRoastParam: string(DepthOff),
				CodeRoastParam:   string(DepthOff),
				"suite-command":  "true",
			}, Options{Autonomous: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto/trim-fail-"+tc.name)
			specRel := "docs/superpowers/specs/trim-fail-" + tc.name + "/design.md"
			specAbs := filepath.Join(intWT, specRel)
			origSpec := "# Spec\n\n## Flag\nAdd --quiet.\n\n## Extra\nStill in original DAG.\n"
			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet flag", "cmd/flag.go")
			t2 := trimTaskSpec(t, "T2", "Add extra", "Implement extra", "cmd/extra.go")

			var candWritten string
			spawned := map[string]bool{}
			for range 64 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatalf("next: %v", err)
				}
				if len(ins) == 0 {
					continue
				}
				for _, in := range ins {
					if in.Kind == wf.InstructionEnded {
						t.Logf("ended early: state=%s outcome=%s brief=%s", in.State, in.Outcome, in.Brief)
						goto done
					}
					if in.Kind == wf.InstructionRecovery {
						if err := x.(*wf.Engine).Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
							t.Fatalf("Recover give-up %s: %v", in.State, err)
						}
						continue
					}
					if in.Kind != wf.InstructionAgent {
						t.Fatalf("unexpected non-agent instruction kind=%v state=%s brief=%s", in.Kind, in.State, in.Brief)
					}
					switch in.State {
					case "Design":
						if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
							t.Fatal(err)
						}
						testGitCmd(t, intWT, "add", specRel)
						testGitCmd(t, intWT, "commit", "-q", "-m", "add original spec")
						out := trimPlanJSON(t, specRel, "original two-task plan", []TaskSpec{t1, t2})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit Design: err=%v refusal=%v", err, sub.Refusal)
						}
					case "DesignTrim":
						candRel := strings.TrimSpace(in.Inputs["TRIM_SPEC_PATH"])
						if candRel == "" {
							t.Fatal("DesignTrim missing TRIM_SPEC_PATH")
						}
						candAbs := candRel
						if !filepath.IsAbs(candAbs) {
							candAbs = filepath.Join(repo, candAbs)
						}
						if err := os.MkdirAll(filepath.Dir(candAbs), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(candAbs, []byte("# Spec\n\n## Flag\nPartially trimmed.\n"), 0o644); err != nil {
							t.Fatal(err)
						}
						candWritten = candAbs
						if _, err := x.(*wf.Engine).FailedAs(runID, in.Name, "reviewer failed after writing candidate spec", tc.failClass); err != nil {
							t.Fatalf("FailedAs DesignTrim: %v", err)
						}
					case "SpecOracle":
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
							t.Fatalf("submit SpecOracle: %v", err)
						}
					case "SpecExplore":
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)}); err != nil {
							t.Fatalf("submit SpecExplore: %v", err)
						}
					case "task-worker/TaskWorker", "task-worker-forked/TaskWorker":
						spawned[strings.TrimSpace(in.Inputs["TASK_ID"])] = true
						if len(spawned) == 2 {
							goto done
						}
					default:
						t.Fatalf("unexpected agent state %s", in.State)
					}
				}
			}
		done:
			if candWritten == "" {
				t.Fatal("DesignTrim never ran")
			}
			if _, err := os.Stat(candWritten); err != nil {
				t.Fatalf("expected candidate spec at %s: %v", candWritten, err)
			}
			specBytes, err := os.ReadFile(specAbs)
			if err != nil {
				t.Fatalf("read live spec: %v", err)
			}
			if string(specBytes) != origSpec {
				t.Fatalf("live spec was mutated despite DesignTrim failure:\ngot:\n%s\nwant:\n%s", string(specBytes), origSpec)
			}
			if !spawned["T1"] || !spawned["T2"] {
				t.Fatalf("TaskGraph did not fall back to original [T1, T2] DAG: got %v", spawned)
			}
		})
	}
}

// TestDesignTrimRejectsRemovalWithoutStagedSpec verifies that DesignTrim
// rejects any submission removing a task or marking a mechanism "removed" when
// TRIM_SPEC_PATH is absent, and keeps the original spec + DAG pair on fallback.
func TestDesignTrimRejectsRemovalWithoutStagedSpec(t *testing.T) {
	t.Parallel()
	isolate(t)

	cases := []struct {
		name      string
		tasks     func(t1, t2 TaskSpec) []TaskSpec
		decisions []DesignTrimDecision
	}{
		{
			name:  "task_removed_without_staged_spec",
			tasks: func(t1, _ TaskSpec) []TaskSpec { return []TaskSpec{t1} },
			decisions: []DesignTrimDecision{
				{Item: "T1", Requirement: "Goal", Action: "kept", Reason: "Required."},
				{Item: "T2", Requirement: "none", Action: "removed", Reason: "Unsupported."},
			},
		},
		{
			name:  "mechanism_removed_without_staged_spec",
			tasks: func(t1, t2 TaskSpec) []TaskSpec { return []TaskSpec{t1, t2} },
			decisions: []DesignTrimDecision{
				{Item: "T1", Requirement: "Goal", Action: "kept", Reason: "Required."},
				{Item: "Extra cache", Requirement: "none", Action: "removed", Reason: "Unsupported mechanism."},
			},
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			stateDir := filepath.Join(t.TempDir(), "state")

			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			def := Definition()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})

			slug := "trim-noart-" + tc.name
			runID, err := x.Run(def, map[string]string{
				"goal":           "Add --quiet flag",
				"slug":           slug,
				"base":           "main",
				"repo":           ".",
				DesignModeParam:  string(DesignModeAutonomous),
				DesignRoastParam: string(DepthOff),
				CodeRoastParam:   string(DepthOff),
				"suite-command":  "true",
			}, Options{Autonomous: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto/"+slug)
			specRel := "docs/superpowers/specs/" + slug + "/design.md"
			specAbs := filepath.Join(intWT, specRel)
			origSpec := "# Spec\n\n## Flag\nAdd --quiet.\n\n## Extra\nOriginal.\n"
			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet flag", "cmd/flag.go")
			t2 := trimTaskSpec(t, "T2", "Add extra", "Implement extra", "cmd/extra.go")

			var refused bool
			spawned := map[string]bool{}
			for range 64 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatalf("next: %v", err)
				}
				if len(ins) == 0 {
					continue
				}
				for _, in := range ins {
					if in.Kind == wf.InstructionEnded {
						goto done
					}
					if in.Kind == wf.InstructionRecovery {
						if err := x.(*wf.Engine).Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
							t.Fatalf("Recover give-up %s: %v", in.State, err)
						}
						continue
					}
					if in.Kind != wf.InstructionAgent {
						t.Fatalf("unexpected instruction kind=%v state=%s", in.Kind, in.State)
					}
					switch in.State {
					case "Design":
						if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
							t.Fatal(err)
						}
						testGitCmd(t, intWT, "add", specRel)
						testGitCmd(t, intWT, "commit", "-q", "-m", "add original spec")
						out := trimPlanJSON(t, specRel, "original two-task plan", []TaskSpec{t1, t2})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit Design: err=%v refusal=%v", err, sub.Refusal)
						}
					case "DesignTrim":
						trimTarget := strings.TrimSpace(in.Inputs["TRIM_SPEC_TARGET"])
						sp, _ := form.Parse[form.RepoPath](trimTarget)
						out, _ := json.Marshal(DesignTrimResult{
							Plan:      DesignPlan{SpecPath: &sp, Summary: "removed without staged file", Tasks: tc.tasks(t1, t2)},
							Decisions: tc.decisions,
						})
						sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
						if err != nil {
							t.Fatalf("submit DesignTrim: %v", err)
						}
						if len(sub.Refusal) == 0 {
							t.Fatalf("expected refusal when removal has no staged spec at TRIM_SPEC_PATH, got accepted")
						}
						refused = true
					case "SpecOracle":
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
							t.Fatalf("submit SpecOracle: %v", err)
						}
					case "SpecExplore":
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)}); err != nil {
							t.Fatalf("submit SpecExplore: %v", err)
						}
					case "task-worker/TaskWorker", "task-worker-forked/TaskWorker":
						spawned[strings.TrimSpace(in.Inputs["TASK_ID"])] = true
						if len(spawned) == 2 {
							goto done
						}
					default:
						t.Fatalf("unexpected agent state %s", in.State)
					}
				}
			}
		done:
			if !refused {
				t.Fatal("DesignTrim refusal path never ran")
			}
			specBytes, err := os.ReadFile(specAbs)
			if err != nil {
				t.Fatalf("read live spec: %v", err)
			}
			if string(specBytes) != origSpec {
				t.Fatalf("live spec changed:\ngot:\n%s\nwant:\n%s", string(specBytes), origSpec)
			}
			if !spawned["T1"] || !spawned["T2"] {
				t.Fatalf("TaskGraph did not keep original [T1, T2] DAG: got %v", spawned)
			}
		})
	}
}

// TestDesignTrimRejectsMismatchedSpecPath verifies that DesignTrim rejects a
// submission whose plan.specPath differs from DesignTrimPrep's specPath, and
// preserves the original spec + DAG pair on fallback.
func TestDesignTrimRejectsMismatchedSpecPath(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	stateDir := filepath.Join(t.TempDir(), "state")

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	def := Definition()
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})

	const slug = "trim-mismatch"
	runID, err := x.Run(def, map[string]string{
		"goal":           "Add --quiet flag",
		"slug":           slug,
		"base":           "main",
		"repo":           ".",
		DesignModeParam:  string(DesignModeAutonomous),
		DesignRoastParam: string(DepthOff),
		CodeRoastParam:   string(DepthOff),
		"suite-command":  "true",
	}, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees/super-auto/"+slug)
	specRel := "docs/superpowers/specs/" + slug + "/design.md"
	otherRel := "docs/superpowers/specs/" + slug + "/other.md"
	specAbs := filepath.Join(intWT, specRel)
	origSpec := "# Spec\n\n## Flag\nAdd --quiet.\n"
	t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet flag", "cmd/flag.go")
	t2 := trimTaskSpec(t, "T2", "Add extra", "Implement extra", "cmd/extra.go")

	var refused bool
	spawned := map[string]bool{}
	for range 64 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				goto done
			}
			if in.Kind == wf.InstructionRecovery {
				if err := x.(*wf.Engine).Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
					t.Fatalf("Recover give-up %s: %v", in.State, err)
				}
				continue
			}
			if in.Kind != wf.InstructionAgent {
				t.Fatalf("unexpected instruction kind=%v state=%s", in.Kind, in.State)
			}
			switch in.State {
			case "Design":
				if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
					t.Fatal(err)
				}
				testGitCmd(t, intWT, "add", specRel)
				testGitCmd(t, intWT, "commit", "-q", "-m", "add original spec")
				out := trimPlanJSON(t, specRel, "original two-task plan", []TaskSpec{t1, t2})
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit Design: err=%v refusal=%v", err, sub.Refusal)
				}
			case "DesignTrim":
				otherSP, _ := form.Parse[form.RepoPath](otherRel)
				out, _ := json.Marshal(DesignTrimResult{
					Plan: DesignPlan{SpecPath: &otherSP, Summary: "mismatched specPath", Tasks: []TaskSpec{t1, t2}},
					Decisions: []DesignTrimDecision{
						{Item: "T1", Requirement: "Goal", Action: "kept", Reason: "Required."},
					},
				})
				sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
				if err != nil {
					t.Fatalf("submit DesignTrim: %v", err)
				}
				if len(sub.Refusal) == 0 {
					t.Fatalf("expected refusal for mismatched plan.specPath %q vs %q, got accepted", otherRel, specRel)
				}
				refused = true
			case "SpecOracle":
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
					t.Fatalf("submit SpecOracle: %v", err)
				}
			case "SpecExplore":
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)}); err != nil {
					t.Fatalf("submit SpecExplore: %v", err)
				}
			case "task-worker/TaskWorker", "task-worker-forked/TaskWorker":
				spawned[strings.TrimSpace(in.Inputs["TASK_ID"])] = true
				if len(spawned) == 2 {
					goto done
				}
			default:
				t.Fatalf("unexpected agent state %s", in.State)
			}
		}
	}
done:
	if !refused {
		t.Fatal("DesignTrim refusal path never ran")
	}
	specBytes, err := os.ReadFile(specAbs)
	if err != nil {
		t.Fatalf("read live spec: %v", err)
	}
	if string(specBytes) != origSpec {
		t.Fatalf("live spec changed:\ngot:\n%s\nwant:\n%s", string(specBytes), origSpec)
	}
	if !spawned["T1"] || !spawned["T2"] {
		t.Fatalf("TaskGraph did not keep original [T1, T2] DAG: got %v", spawned)
	}
}

// TestDesignTrimPromoteCommitFailureKeepsOriginalPair verifies that when
// DesignTrim stages a valid revised spec and submits an accepted removal, an
// actual git commit failure AFTER git add (triggered via pre-commit hook)
// leaves HEAD and the original spec untouched, unstages and removes only our
// owned versioned candidate, preserves any unrelated staged file, and falls
// back to the original [T1, T2] DAG.
func TestDesignTrimPromoteCommitFailureKeepsOriginalPair(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	stateDir := filepath.Join(t.TempDir(), "state")

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	def := Definition()
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})

	const slug = "trim-commit-fail"
	runID, err := x.Run(def, map[string]string{
		"goal":           "Add --quiet flag",
		"slug":           slug,
		"base":           "main",
		"repo":           ".",
		DesignModeParam:  string(DesignModeAutonomous),
		DesignRoastParam: string(DepthOff),
		CodeRoastParam:   string(DepthOff),
		"suite-command":  "true",
	}, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees/super-auto/"+slug)
	specRel := "docs/superpowers/specs/" + slug + "/design.md"
	versionedRel := "docs/superpowers/specs/" + slug + "/design-trim-1.md"
	specAbs := filepath.Join(intWT, specRel)
	versionedAbs := filepath.Join(intWT, versionedRel)
	origSpec := "# Spec\n\n## Flag\nAdd --quiet.\n\n## Extra\nStill in original DAG.\n"
	t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet flag", "cmd/flag.go")
	t2 := trimTaskSpec(t, "T2", "Add extra", "Implement extra", "cmd/extra.go")

	var origHead string
	hookPath := filepath.Join(repo, ".git", "hooks", "pre-commit")
	removeHook := func() {
		_ = os.Remove(hookPath)
	}
	t.Cleanup(removeHook)

	spawned := map[string]bool{}
	var trimSubmitted bool
	for range 64 {
		ins, err := x.Next(runID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		for _, in := range ins {
			if in.Kind == wf.InstructionEnded {
				goto done
			}
			if in.Kind == wf.InstructionRecovery {
				if err := x.(*wf.Engine).Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
					t.Fatalf("Recover give-up %s: %v", in.State, err)
				}
				continue
			}
			if in.Kind != wf.InstructionAgent {
				t.Fatalf("unexpected instruction kind=%v state=%s", in.Kind, in.State)
			}
			switch in.State {
			case "Design":
				if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
					t.Fatal(err)
				}
				testGitCmd(t, intWT, "add", specRel)
				testGitCmd(t, intWT, "commit", "-q", "-m", "add original spec")
				origHead = testGitCmd(t, intWT, "rev-parse", "HEAD")
				out := trimPlanJSON(t, specRel, "original two-task plan", []TaskSpec{t1, t2})
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit Design: err=%v refusal=%v", err, sub.Refusal)
				}
			case "DesignTrim":
				candRel := strings.TrimSpace(in.Inputs["TRIM_SPEC_PATH"])
				candAbs := candRel
				if !filepath.IsAbs(candAbs) {
					candAbs = filepath.Join(repo, candAbs)
				}
				if err := os.MkdirAll(filepath.Dir(candAbs), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(candAbs, []byte("# Spec\n\n## Flag\nTrimmed.\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				// Stage an unrelated file in the integration worktree to verify
				// failure cleanup unstages only our owned versioned candidate.
				if err := os.WriteFile(filepath.Join(intWT, "keep-me.txt"), []byte("unrelated staged\n"), 0o644); err != nil {
					t.Fatal(err)
				}
				testGitCmd(t, intWT, "add", "keep-me.txt")
				// Install a failing pre-commit hook so git.Commit succeeds at git add
				// (staging design-trim-1.md) and fails at git commit.
				if err := os.MkdirAll(filepath.Dir(hookPath), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(hookPath, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
					t.Fatal(err)
				}
				sp, _ := form.Parse[form.RepoPath](versionedRel)
				out, _ := json.Marshal(DesignTrimResult{
					Plan: DesignPlan{SpecPath: &sp, Summary: "trimmed to T1", Tasks: []TaskSpec{t1}},
					Decisions: []DesignTrimDecision{
						{Item: "T1", Requirement: "Goal", Action: "kept", Reason: "Required."},
						{Item: "T2", Requirement: "none", Action: "removed", Reason: "Unsupported."},
					},
				})
				if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
					t.Fatalf("submit DesignTrim: err=%v refusal=%v", err, sub.Refusal)
				}
				trimSubmitted = true
			case "SpecOracle":
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
					t.Fatalf("submit SpecOracle: %v", err)
				}
			case "SpecExplore":
				if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)}); err != nil {
					t.Fatalf("submit SpecExplore: %v", err)
				}
			case "task-worker/TaskWorker", "task-worker-forked/TaskWorker":
				removeHook()
				if gotSpec := strings.TrimSpace(in.Inputs["SPEC_PATH"]); !strings.HasSuffix(gotSpec, "/design.md") {
					t.Errorf("fallback TaskWorker SPEC_PATH = %q, want original design.md", gotSpec)
				}
				spawned[strings.TrimSpace(in.Inputs["TASK_ID"])] = true
				if len(spawned) == 2 {
					goto done
				}
			default:
				t.Fatalf("unexpected agent state %s", in.State)
			}
		}
	}
done:
	removeHook()
	if !trimSubmitted {
		t.Fatal("DesignTrim did not run")
	}
	if gotHead := testGitCmd(t, intWT, "rev-parse", "HEAD"); gotHead != origHead {
		t.Fatalf("HEAD moved despite commit failure: got %s, want %s", gotHead, origHead)
	}
	specBytes, err := os.ReadFile(specAbs)
	if err != nil {
		t.Fatalf("read live spec: %v", err)
	}
	if string(specBytes) != origSpec {
		t.Fatalf("original spec was mutated:\ngot:\n%s\nwant:\n%s", string(specBytes), origSpec)
	}
	if _, err := os.Stat(versionedAbs); !os.IsNotExist(err) {
		t.Fatalf("failed versioned candidate %s was not cleaned up (stat err=%v)", versionedAbs, err)
	}
	if status := testGitCmd(t, intWT, "status", "--porcelain"); strings.TrimSpace(status) != "A  keep-me.txt" {
		t.Fatalf("expected only unrelated keep-me.txt staged after cleanup, got:\n%s", status)
	}
	if !spawned["T1"] || !spawned["T2"] {
		t.Fatalf("TaskGraph did not fall back to original [T1, T2] DAG: got %v", spawned)
	}
}

// TestDesignTrimPromoteCollisionAndIdempotentRetry verifies:
//   - If the proposed versioned filename already exists in the repo with
//     different content, copyTrimSpecScript refuses and cleanupTrimSpecScript
//     preserves that pre-existing file.
//   - If interrupted after copy (before commit) or after git.Commit, retrying
//     with the exact same candidate converges cleanly with no duplicate commit.
func TestDesignTrimPromoteCollisionAndIdempotentRetry(t *testing.T) {
	t.Parallel()
	isolate(t)

	const (
		specRel      = "docs/superpowers/specs/collision/design.md"
		versionedRel = "docs/superpowers/specs/collision/design-trim-1.md"
		origSpec     = "# Spec\n\n## Flag\nAdd --quiet.\n\n## Extra\nOriginal.\n"
		trimSpec     = "# Spec\n\n## Flag\nAdd --quiet.\n"
	)

	t.Run("refuses_existing_file_with_different_content", func(t *testing.T) {
		t.Parallel()
		wt := preflightReadyRepo(t, "main")
		specAbs := filepath.Join(wt, specRel)
		versionedAbs := filepath.Join(wt, versionedRel)
		if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		const preexisting = "# Pre-existing user file\n"
		if err := os.WriteFile(versionedAbs, []byte(preexisting), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", specRel, versionedRel)
		testGitCmd(t, wt, "commit", "-q", "-m", "add specs")

		candPath := filepath.Join(t.TempDir(), "design-trim-spec-1.md")
		if err := os.WriteFile(candPath, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}

		copyCmd := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copyCmd.CombinedOutput(); err == nil {
			t.Fatalf("expected copyTrimSpecScript to refuse existing file with different content, succeeded:\n%s", out)
		}
		cleanCmd := exec.Command("bash", "-c", cleanupTrimSpecScript, "design-trim-cleanup", candPath, wt, versionedRel)
		if out, err := cleanCmd.CombinedOutput(); err != nil {
			t.Fatalf("cleanupTrimSpecScript failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(versionedAbs)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != preexisting {
			t.Fatalf("pre-existing file was modified:\ngot:\n%s\nwant:\n%s", string(got), preexisting)
		}
	})

	t.Run("refuses_same_target_with_different_staged_content_even_when_worktree_matches", func(t *testing.T) {
		t.Parallel()
		wt := preflightReadyRepo(t, "main")
		specAbs := filepath.Join(wt, specRel)
		versionedAbs := filepath.Join(wt, versionedRel)
		if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", specRel)
		testGitCmd(t, wt, "commit", "-q", "-m", "add original spec")

		// Stage different bytes at versionedRel, then overwrite worktree with trimSpec bytes.
		const stagedContent = "# User staged version\n"
		if err := os.WriteFile(versionedAbs, []byte(stagedContent), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", versionedRel)
		if err := os.WriteFile(versionedAbs, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}

		candPath := filepath.Join(t.TempDir(), "design-trim-spec-1.md")
		if err := os.WriteFile(candPath, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}

		copyCmd := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copyCmd.CombinedOutput(); err == nil {
			t.Fatalf("expected copyTrimSpecScript to refuse target with different staged content, succeeded:\n%s", out)
		}
		cleanCmd := exec.Command("bash", "-c", cleanupTrimSpecScript, "design-trim-cleanup", candPath, wt, versionedRel)
		if out, err := cleanCmd.CombinedOutput(); err != nil {
			t.Fatalf("cleanupTrimSpecScript failed: %v\n%s", err, out)
		}
		// Both staged content and worktree file must be preserved intact.
		if staged := testGitCmd(t, wt, "show", ":"+versionedRel); staged != strings.TrimSpace(stagedContent) {
			t.Fatalf("staged content was modified:\ngot:\n%s\nwant:\n%s", staged, stagedContent)
		}
		got, err := os.ReadFile(versionedAbs)
		if err != nil {
			t.Fatal(err)
		}
		if string(got) != trimSpec {
			t.Fatalf("worktree file was modified:\ngot:\n%s\nwant:\n%s", string(got), trimSpec)
		}
	})

	t.Run("refuses_preexisting_identical_file_and_cleanup_preserves_it", func(t *testing.T) {
		t.Parallel()
		wt := preflightReadyRepo(t, "main")
		specAbs := filepath.Join(wt, specRel)
		versionedAbs := filepath.Join(wt, versionedRel)
		if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", specRel)
		testGitCmd(t, wt, "commit", "-q", "-m", "add original spec")

		// Pre-existing untracked file with bytes identical to cand (not owned by this attempt).
		if err := os.WriteFile(versionedAbs, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		candPath := filepath.Join(t.TempDir(), "design-trim-spec-1.md")
		if err := os.WriteFile(candPath, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}

		copyCmd := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copyCmd.CombinedOutput(); err == nil {
			t.Fatalf("expected first-attempt copyTrimSpecScript to refuse pre-existing identical file, succeeded:\n%s", out)
		}
		cleanCmd := exec.Command("bash", "-c", cleanupTrimSpecScript, "design-trim-cleanup", candPath, wt, versionedRel)
		if out, err := cleanCmd.CombinedOutput(); err != nil {
			t.Fatalf("cleanupTrimSpecScript failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(versionedAbs)
		if err != nil {
			t.Fatalf("pre-existing identical file was deleted by cleanup: %v", err)
		}
		if string(got) != trimSpec {
			t.Fatalf("pre-existing identical file modified:\ngot:\n%s\nwant:\n%s", string(got), trimSpec)
		}
	})

	t.Run("refuses_destination_directory_without_linking_inside_it", func(t *testing.T) {
		t.Parallel()
		wt := preflightReadyRepo(t, "main")
		specAbs := filepath.Join(wt, specRel)
		versionedAbs := filepath.Join(wt, versionedRel)
		if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", specRel)
		testGitCmd(t, wt, "commit", "-q", "-m", "add original spec")

		// Destination path is a directory (both first-attempt and simulated race via direct link).
		if err := os.MkdirAll(versionedAbs, 0o755); err != nil {
			t.Fatal(err)
		}
		candPath := filepath.Join(t.TempDir(), "design-trim-spec-1.md")
		if err := os.WriteFile(candPath, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}

		copyCmd := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copyCmd.CombinedOutput(); err == nil {
			t.Fatalf("expected copyTrimSpecScript to refuse destination directory, succeeded:\n%s", out)
		}
		entries, err := os.ReadDir(versionedAbs)
		if err != nil {
			t.Fatalf("read destination dir: %v", err)
		}
		if len(entries) != 0 {
			t.Fatalf("copyTrimSpecScript created entries inside destination directory: %v", entries)
		}
		// Also verify exact-path os.link directly fails when dest is a directory (race case).
		tmpFile := filepath.Join(filepath.Dir(versionedAbs), "race.tmp")
		if err := os.WriteFile(tmpFile, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Remove(tmpFile) })
		linkCmd := exec.Command("python3", "-c", "import os, sys; os.link(sys.argv[1], sys.argv[2])", tmpFile, versionedAbs)
		if out, err := linkCmd.CombinedOutput(); err == nil {
			t.Fatalf("expected exact-path os.link into directory to fail, succeeded:\n%s", out)
		}
		entries, err = os.ReadDir(versionedAbs)
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != 0 {
			t.Fatalf("os.link created entries inside destination directory: %v", entries)
		}
	})

	t.Run("crash_before_link_with_concurrent_identical_file_not_claimed", func(t *testing.T) {
		t.Parallel()
		wt := preflightReadyRepo(t, "main")
		specAbs := filepath.Join(wt, specRel)
		versionedAbs := filepath.Join(wt, versionedRel)
		if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", specRel)
		testGitCmd(t, wt, "commit", "-q", "-m", "add original spec")

		candPath := filepath.Join(t.TempDir(), "design-trim-spec-1.md")
		if err := os.WriteFile(candPath, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		candBlob := testGitCmd(t, wt, "hash-object", candPath)
		// Simulate crash after writing owner marker (with a different prepared file's dev:ino)
		// and before os.link, followed by another process creating versionedAbs with identical bytes.
		if err := os.WriteFile(candPath+".owner", []byte(candBlob+" 0:0\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(versionedAbs, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}

		copyCmd := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copyCmd.CombinedOutput(); err == nil {
			t.Fatalf("expected retry to refuse unowned identical file with mismatched dev:ino, succeeded:\n%s", out)
		}
		cleanCmd := exec.Command("bash", "-c", cleanupTrimSpecScript, "design-trim-cleanup", candPath, wt, versionedRel)
		if out, err := cleanCmd.CombinedOutput(); err != nil {
			t.Fatalf("cleanupTrimSpecScript failed: %v\n%s", err, out)
		}
		got, err := os.ReadFile(versionedAbs)
		if err != nil {
			t.Fatalf("concurrent identical file was deleted by cleanup: %v", err)
		}
		if string(got) != trimSpec {
			t.Fatalf("concurrent identical file modified:\ngot:\n%s\nwant:\n%s", string(got), trimSpec)
		}
	})

	t.Run("restart_after_copy_and_after_commit_is_idempotent", func(t *testing.T) {
		t.Parallel()
		wt := preflightReadyRepo(t, "main")
		specAbs := filepath.Join(wt, specRel)
		versionedAbs := filepath.Join(wt, versionedRel)
		if err := os.MkdirAll(filepath.Dir(specAbs), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(specAbs, []byte(origSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "add", specRel)
		testGitCmd(t, wt, "commit", "-q", "-m", "add original spec")

		candPath := filepath.Join(t.TempDir(), "design-trim-spec-1.md")
		if err := os.WriteFile(candPath, []byte(trimSpec), 0o644); err != nil {
			t.Fatal(err)
		}

		// First copy succeeds (simulating interruption right after copy, before commit).
		copy1 := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copy1.CombinedOutput(); err != nil {
			t.Fatalf("copy 1 failed: %v\n%s", err, out)
		}
		// Retry copy with exact same candidate succeeds idempotently.
		copy2 := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copy2.CombinedOutput(); err != nil {
			t.Fatalf("copy retry failed: %v\n%s", err, out)
		}

		// Engine-native git.Commit commits the versioned file with Effect-Key trailer.
		rt := git.Runtime(git.Config{})
		eff := git.Commit(wf.KeyOf("design-trim-commit", "collision", "run1", "1"), ".", "docs: trim design spec", versionedRel)
		if _, err := rt.Apply(wt, eff); err != nil {
			t.Fatalf("git.Commit Apply: %v", err)
		}
		headAfterCommit := testGitCmd(t, wt, "rev-parse", "HEAD")

		// Simulated restart after commit: copy is idempotent and git.Commit.Check reports EffectDone.
		copy3 := exec.Command("bash", "-c", copyTrimSpecScript, "design-trim-copy", candPath, wt, versionedRel)
		if out, err := copy3.CombinedOutput(); err != nil {
			t.Fatalf("copy after commit failed: %v\n%s", err, out)
		}
		st, err := rt.Check(wt, eff)
		if err != nil {
			t.Fatalf("git.Commit Check: %v", err)
		}
		if st != wf.EffectDone {
			t.Fatalf("git.Commit Check = %v, want EffectDone", st)
		}
		if gotHead := testGitCmd(t, wt, "rev-parse", "HEAD"); gotHead != headAfterCommit {
			t.Fatalf("HEAD changed on restart: got %s, want %s", gotHead, headAfterCommit)
		}
		if gotSpec, err := os.ReadFile(versionedAbs); err != nil || string(gotSpec) != trimSpec {
			t.Fatalf("versioned spec mismatch: err=%v got=%q", err, string(gotSpec))
		}
		if status := testGitCmd(t, wt, "status", "--porcelain"); status != "" {
			t.Fatalf("expected clean worktree after restart, got:\n%s", status)
		}
	})
}
