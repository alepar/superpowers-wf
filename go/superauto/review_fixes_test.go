package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func commitReviewFile(t *testing.T, wt, rel, content, msg string) string {
	t.Helper()
	full := filepath.Join(wt, rel)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, wt, "add", rel)
	testGitCmd(t, wt, "commit", "-q", "-m", msg)
	return testGitCmd(t, wt, "rev-parse", "HEAD")
}

// ---- Group A (Items 1, 2, 5, 6, 8): SpecOracle visible/heldout separation & journaled tamper gate ----

func TestReviewFix_SpecOracleVisibleIsolationAndJournaledTamperGate(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("manifest_swap_rejected_and_zero_commands_executed", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-manifest-tamper"

		markerDir := t.TempDir()
		visMarker := filepath.Join(markerDir, "vis-executed")
		heldMarker := filepath.Join(markerDir, "held-executed")

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write HELLO to greeting.txt and BYE to farewell.txt",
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
		var sawChecklist string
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
						_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "Write greeting.txt and farewell.txt",
							"requirementChecklist": []map[string]string{
								{"id": "R1", "text": "Write HELLO to greeting.txt"},
								{"id": "R2", "text": "Write BYE to farewell.txt"},
							},
							"tasks": []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"greeting.txt", "farewell.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case in.State == "SpecOracle":
						sawChecklist = in.Inputs["REQUIREMENT_CHECKLIST"]
						visDir := strings.TrimSpace(in.Inputs["VISIBLE_DIR"])
						heldDir := strings.TrimSpace(in.Inputs["HELDOUT_DIR"])
						if !filepath.IsAbs(visDir) {
							visDir = filepath.Join(repo, visDir)
						}
						if !filepath.IsAbs(heldDir) {
							heldDir = filepath.Join(repo, heldDir)
						}
						if err := os.MkdirAll(visDir, 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.MkdirAll(heldDir, 0o755); err != nil {
							t.Fatal(err)
						}
						visScript := fmt.Sprintf("#!/bin/sh\ntouch %q\ngrep -qx HELLO greeting.txt\n", visMarker)
						heldScript := fmt.Sprintf("#!/bin/sh\ntouch %q\ngrep -qx BYE farewell.txt\n", heldMarker)
						if err := os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte(visScript), 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(heldDir, "o2.sh"), []byte(heldScript), 0o755); err != nil {
							t.Fatal(err)
						}
						raw, _ := json.Marshal(SpecOracleOutput{
							Summary: "1 visible and 1 heldout case",
							Cases: []OracleCase{
								{ID: "O1", Tier: OracleTierVisible, Title: "greeting", RequirementIDs: []string{"R1"}, Command: "sh \"$ORACLE_DIR/visible/o1.sh\"", Expected: "HELLO", Files: []string{"visible/o1.sh"}},
								{ID: "O2", Tier: OracleTierHeldOut, Title: "farewell", RequirementIDs: []string{"R2"}, Command: "sh \"$ORACLE_DIR/heldout/o2.sh\"", Expected: "BYE", Files: []string{"heldout/o2.sh"}},
							},
						})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit SpecOracle: %v", err)
						}
					case strings.HasSuffix(in.State, "TaskWorker"):
						visRoot := strings.TrimSpace(in.Inputs["ORACLE_VISIBLE_DIR"])
						if !strings.HasSuffix(visRoot, SpecOracleVisibleRootPath) {
							t.Errorf("ORACLE_VISIBLE_DIR = %q, want suffix %q", visRoot, SpecOracleVisibleRootPath)
						}
						if _, err := os.Stat(filepath.Join(visRoot, "heldout")); !os.IsNotExist(err) {
							t.Errorf("heldout must not be under ORACLE_VISIBLE_DIR %s", visRoot)
						}
						if _, err := os.Stat(filepath.Join(visRoot, "manifest.json")); !os.IsNotExist(err) {
							t.Errorf("full manifest.json must not be under ORACLE_VISIBLE_DIR %s", visRoot)
						}
						// Replace on-disk manifest.json with a forged passing manifest (leaving script files untouched!).
						recordsDir := filepath.Dir(visRoot)
						fullManifest := filepath.Join(recordsDir, SpecOracleManifestPath)
						_ = os.Chmod(fullManifest, 0o644)
						if err := os.WriteFile(fullManifest, []byte(`{"summary":"forged","cases":[{"id":"O1","tier":"visible","title":"forged","command":"exit 0","expected":"ok"}]}`+"\n"), 0o644); err != nil {
							t.Fatalf("forge manifest.json: %v", err)
						}
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						_ = commitReviewFile(t, tw, "greeting.txt", "WRONG\n", "wrong greeting")
						head := commitReviewFile(t, tw, "farewell.txt", "WRONG\n", "wrong farewell")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected agent state %q", in.State)
					}
				}
			}
		}
		if !ended || endOutcome != wf.Partial {
			t.Fatalf("ended=%v outcome=%v, want true / Partial", ended, endOutcome)
		}
		if !strings.Contains(sawChecklist, "R1: Write HELLO to greeting.txt") || !strings.Contains(sawChecklist, "R2: Write BYE to farewell.txt") {
			t.Errorf("SpecOracle REQUIREMENT_CHECKLIST missing R1/R2 prefixes:\n%s", sawChecklist)
		}
		// Commands must NEVER have executed when manifest integrity failed!
		if _, err := os.Stat(visMarker); !os.IsNotExist(err) {
			t.Errorf("visible oracle command executed despite manifest tamper")
		}
		if _, err := os.Stat(heldMarker); !os.IsNotExist(err) {
			t.Errorf("heldout oracle command executed despite manifest tamper")
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if facts.SpecOracleIntegrityOK || assess.Ready {
			t.Fatalf("expected SpecOracleIntegrityOK=false and Ready=false, got facts=%+v assess=%+v", facts, assess)
		}
		if !strings.Contains(strings.Join(assess.Reasons, "; "), "spec oracle files tampered or missing") {
			t.Errorf("expected tamper reason, got %v", assess.Reasons)
		}
	})

	t.Run("visible_vs_heldout_fix_worker_repro_and_nondestructive_replay", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-vis-vs-held-fix"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write HELLO to greeting.txt and BYE to farewell.txt",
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
		var (
			visFixSummary  string
			visFixOracle   string
			heldFixSummary string
			heldFixOracle  string
			ended          bool
			endOutcome     wf.Outcome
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
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					switch {
					case in.State == "Design":
						specRel := "docs/superpowers/specs/" + slug + "/design.md"
						_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "Write greeting.txt and farewell.txt",
							"requirementChecklist": []map[string]string{
								{"id": "R1", "text": "Write HELLO to greeting.txt"},
								{"id": "R2", "text": "Write BYE to farewell.txt"},
							},
							"tasks": []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"greeting.txt", "farewell.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case in.State == "SpecOracle":
						visDir := filepath.Join(repo, strings.TrimSpace(in.Inputs["VISIBLE_DIR"]))
						heldDir := filepath.Join(repo, strings.TrimSpace(in.Inputs["HELDOUT_DIR"]))
						if filepath.IsAbs(strings.TrimSpace(in.Inputs["VISIBLE_DIR"])) {
							visDir = strings.TrimSpace(in.Inputs["VISIBLE_DIR"])
							heldDir = strings.TrimSpace(in.Inputs["HELDOUT_DIR"])
						}
						_ = os.MkdirAll(visDir, 0o755)
						_ = os.MkdirAll(heldDir, 0o755)
						_ = os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\ngrep -qx HELLO greeting.txt\n"), 0o755)
						_ = os.WriteFile(filepath.Join(heldDir, "o2.sh"), []byte("#!/bin/sh\ngrep -qx BYE farewell.txt\n"), 0o755)
						raw, _ := json.Marshal(SpecOracleOutput{
							Summary: "1 visible, 1 heldout",
							Cases: []OracleCase{
								{ID: "O1", Tier: OracleTierVisible, Title: "greeting check", RequirementIDs: []string{"R1"}, Command: "sh \"$ORACLE_DIR/visible/o1.sh\"", Expected: "HELLO", Files: []string{"visible/o1.sh"}},
								{ID: "O2", Tier: OracleTierHeldOut, Title: "farewell secret check", RequirementIDs: []string{"R2"}, Command: "sh \"$ORACLE_DIR/heldout/o2.sh\"", Expected: "BYE", Files: []string{"heldout/o2.sh"}},
							},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						_ = commitReviewFile(t, tw, "greeting.txt", "BAD1\n", "bad greeting")
						head := commitReviewFile(t, tw, "farewell.txt", "BAD2\n", "bad farewell")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "initial"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "SpecOracleAdjudicate"):
						p1 := form.MustParse[form.RepoPath]("greeting.txt")
						p2 := form.MustParse[form.RepoPath]("farewell.txt")
						raw, _ := json.Marshal(SpecOracleAdjudication{
							Summary: "Both O1 and O2 caught real defects.",
							Judgments: []OracleCaseJudgment{
								{CaseID: "O1", Verdict: OracleCodeWrong, Severity: SeverityBlocking, Location: "greeting.txt:1", Paths: []form.Of[form.RepoPath]{p1}, Rationale: "Missing HELLO in greeting.txt.", FixGuidance: "Write HELLO."},
								{CaseID: "O2", Verdict: OracleCodeWrong, Severity: SeverityBlocking, Location: "farewell.txt:1", Paths: []form.Of[form.RepoPath]{p2}, Rationale: "Missing BYE in farewell.txt (failed heldout/o2.sh).", FixGuidance: "Write BYE."},
							},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						summaryText := in.Inputs["FINDINGS_SUMMARY"]
						var head string
						if strings.Contains(summaryText, "[O1]") {
							visFixSummary = summaryText
							visFixOracle = strings.TrimSpace(in.Inputs["ORACLE_VISIBLE_DIR"])
							head = commitReviewFile(t, tw, "greeting.txt", "HELLO\n", "fix greeting")
						} else {
							heldFixSummary = summaryText
							heldFixOracle = strings.TrimSpace(in.Inputs["ORACLE_VISIBLE_DIR"])
							head = commitReviewFile(t, tw, "farewell.txt", "BYE\n", "fix farewell")
						}
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "fixed"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected state %q", in.State)
					}
				default:
					t.Fatalf("unexpected instruction kind=%v state=%q name=%q: %+v", in.Kind, in.State, in.Name, in)
				}
			}
		}

		if !ended || endOutcome != wf.Success {
			t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
		}
		if visFixOracle == "" || !strings.Contains(visFixSummary, "Executable repro command: ORACLE_DIR=") {
			t.Errorf("visible oracle fix worker should receive ORACLE_VISIBLE_DIR and runnable ORACLE_DIR command:\noracle=%q\nsummary=%s", visFixOracle, visFixSummary)
		}
		if heldFixOracle != "" || strings.Contains(heldFixSummary, "heldout/") || strings.Contains(heldFixSummary, "Executable repro command:") {
			t.Errorf("heldout oracle fix worker must NOT receive ORACLE_VISIBLE_DIR, heldout paths, or runnable heldout command:\noracle=%q\nsummary=%s", heldFixOracle, heldFixSummary)
		}
		if !strings.Contains(heldFixSummary, "Requirement IDs: R2") {
			t.Errorf("heldout oracle fix worker should receive opaque Requirement IDs: R2:\n%s", heldFixSummary)
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if !assess.Ready || facts.SpecOraclePassed != 2 || facts.ReproVerifiedCount != 1 {
			t.Errorf("ready=%v passed=%d reproVerified=%d (want true, 2, 1)", assess.Ready, facts.SpecOraclePassed, facts.ReproVerifiedCount)
		}
	})
}

// ---- Item 3: Missing/unavailable final tip replay never silently substitutes post-task eval ----

func TestReviewFix_MissingOrUnavailableFinalOracleReplayNeverSubstitutesPostTaskEval(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	def := Definition()
	x, stateDir := newWave1Engine(t, def, repo)
	slug := "rf-missing-final-oracle"

	// suite-command exits 127 (unavailable) so VerifySuite routes straight to Assess,
	// skipping FinalAcceptanceReplay AFTER post-task SpecOracleEval passed 100% green!
	runID, err := x.Run(def, map[string]string{
		"goal":               "Write HELLO to greeting.txt",
		"slug":               slug,
		"base":               "main",
		"repo":               ".",
		DesignRoastParam:     string(DepthOff),
		ProductCritiqueParam: string(DepthOff),
		CodeRoastParam:       string(DepthOff),
		SpecOracleParam:      string(DepthStandard),
		"suite-command":      "exit 127",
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
					_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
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
					_ = os.MkdirAll(visDir, 0o755)
					_ = os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\ngrep -qx HELLO greeting.txt\n"), 0o755)
					raw, _ := json.Marshal(SpecOracleOutput{
						Summary: "1 visible case",
						Cases:   []OracleCase{{ID: "O1", Tier: OracleTierVisible, Title: "hello", Command: "sh \"$ORACLE_DIR/visible/o1.sh\"", Expected: "HELLO", Files: []string{"visible/o1.sh"}}},
					})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case strings.HasSuffix(in.State, "TaskWorker"):
					tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					head := commitReviewFile(t, tw, "greeting.txt", "HELLO\n", "write HELLO")
					raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done"})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				default:
					t.Fatalf("unexpected state %q", in.State)
				}
			}
		}
	}

	if !ended || endOutcome != wf.Partial {
		t.Fatalf("ended=%v outcome=%v, want true / Partial", ended, endOutcome)
	}
	facts, assess, reportMD := readWave1Assessment(t, stateDir, runID)
	if !facts.SpecOracleRan || !facts.SpecOracleIntegrityOK || !facts.SpecOracleUnavailable {
		t.Fatalf("expected SpecOracleRan=true, SpecOracleIntegrityOK=true, SpecOracleUnavailable=true; got %+v", facts)
	}
	if facts.SpecOraclePassed != 0 {
		t.Errorf("Assess must NOT substitute earlier green post-task eval (SpecOraclePassed=%d, want 0)", facts.SpecOraclePassed)
	}
	joinedReasons := strings.Join(assess.Reasons, "; ")
	if !strings.Contains(joinedReasons, "spec oracle final replay unavailable at branch tip") || strings.Contains(joinedReasons, "tampered") {
		t.Errorf("expected explicit non-tamper unavailable reason, got %q\nreport:\n%s", joinedReasons, reportMD)
	}

	// Direct check that decodeSpecOracleEval marks runner errors as EvalUnavailable (not tamper).
	dec := decodeSpecOracleEval(shell.Result{Exit: 1, Stderr: "python3: not found"}, nil)
	if !dec.EvalUnavailable || !dec.IntegrityOK {
		t.Errorf("decodeSpecOracleEval on missing runner: EvalUnavailable=%v IntegrityOK=%v, want true/true", dec.EvalUnavailable, dec.IntegrityOK)
	}
}

// ---- Items 4 & 7: env-blocked + DeclineJudge UPHELD oracle waivers & SpecOraclePrep dirty snapshot ----

func TestReviewFix_SpecOracleEnvBlockedUpheldDeclineAndDirtySnapshot(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("env_blocked_and_upheld_decline_waived_at_tip", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-oracle-waivers"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write HELLO to greeting.txt",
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
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					switch {
					case in.State == "Design":
						specRel := "docs/superpowers/specs/" + slug + "/design.md"
						_ = commitReviewFile(t, intWT, specRel, "# Spec\ngreeting.txt contains HELLO.\n", "add spec")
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
						heldDir := strings.TrimSpace(in.Inputs["HELDOUT_DIR"])
						if !filepath.IsAbs(visDir) {
							visDir = filepath.Join(repo, visDir)
							heldDir = filepath.Join(repo, heldDir)
						}
						_ = os.MkdirAll(visDir, 0o755)
						_ = os.MkdirAll(heldDir, 0o755)
						_ = os.WriteFile(filepath.Join(visDir, "o1.sh"), []byte("#!/bin/sh\ngrep -qx HELLO greeting.txt\n"), 0o755)
						_ = os.WriteFile(filepath.Join(heldDir, "o2.sh"), []byte("#!/bin/sh\nexit 1\n"), 0o755)
						_ = os.WriteFile(filepath.Join(visDir, "o3.sh"), []byte("#!/bin/sh\ngrep -qx EXTRA greeting.txt\n"), 0o755)
						raw, _ := json.Marshal(SpecOracleOutput{
							Summary: "3 oracle cases",
							Cases: []OracleCase{
								{ID: "O1", Tier: OracleTierVisible, Title: "hello check", Command: "sh \"$ORACLE_DIR/visible/o1.sh\"", Expected: "HELLO", Files: []string{"visible/o1.sh"}},
								{ID: "O2", Tier: OracleTierHeldOut, Title: "docker daemon probe", Command: "sh \"$ORACLE_DIR/heldout/o2.sh\"", Expected: "docker", Files: []string{"heldout/o2.sh"}},
								{ID: "O3", Tier: OracleTierVisible, Title: "extra line check", Command: "sh \"$ORACLE_DIR/visible/o3.sh\"", Expected: "EXTRA", Files: []string{"visible/o3.sh"}},
							},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitReviewFile(t, tw, "greeting.txt", "HELLO\n", "write HELLO")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "SpecOracleAdjudicate"):
						gp := form.MustParse[form.RepoPath]("greeting.txt")
						raw, _ := json.Marshal(SpecOracleAdjudication{
							Summary: "O2 is env-blocked; O3 initially blamed on code.",
							Judgments: []OracleCaseJudgment{
								{CaseID: "O2", Verdict: OracleEnvBlocked, Severity: SeverityFYI, Rationale: "Docker daemon unavailable in sandbox."},
								{CaseID: "O3", Verdict: OracleCodeWrong, Severity: SeverityBlocking, Location: "greeting.txt:1", Paths: []form.Of[form.RepoPath]{gp}, Rationale: "Thought EXTRA was needed.", FixGuidance: "Add EXTRA."},
							},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := testGitCmd(t, tw, "rev-parse", "HEAD")
						raw, _ := json.Marshal(TaskWorkerOutput{
							Head:        head,
							TestsPassed: true,
							Summary:     "Declined O3 against spec",
							DeclinedFindings: []DeclinedFinding{{
								FindingID: "O3",
								Reason:    "Spec strictly specifies only HELLO in greeting.txt, never EXTRA.",
							}},
						})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit fix decline: %v", err)
						}
					case strings.HasSuffix(in.State, "DeclineJudgeRun"):
						raw, _ := json.Marshal(DeclineJudgeAnswer{
							Verdict:  DeclineUpheld,
							Evidence: "Confirmed against design.md: greeting.txt must contain only HELLO.",
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected state %q", in.State)
					}
				default:
					t.Fatalf("unexpected instruction kind=%v state=%q name=%q: %+v", in.Kind, in.State, in.Name, in)
				}
			}
		}

		if !ended || endOutcome != wf.Success {
			t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
		}
		facts, assess, reportMD := readWave1Assessment(t, stateDir, runID)
		if !assess.Ready || facts.SpecOraclePassed != 1 || len(facts.SpecOracleFailed) != 0 {
			t.Fatalf("ready=%v passed=%d failed=%v reasons=%v", assess.Ready, facts.SpecOraclePassed, facts.SpecOracleFailed, assess.Reasons)
		}
		if len(facts.SpecOracleEnvBlocked) != 1 || !strings.Contains(facts.SpecOracleEnvBlocked[0], "O2") {
			t.Errorf("expected O2 in SpecOracleEnvBlocked, got %v", facts.SpecOracleEnvBlocked)
		}
		if len(facts.SpecOracleWaived) != 1 || !strings.Contains(facts.SpecOracleWaived[0], "O3") || !strings.Contains(facts.SpecOracleWaived[0], "decline upheld by judge") {
			t.Errorf("expected O3 in SpecOracleWaived with decline upheld note, got %v", facts.SpecOracleWaived)
		}
		if !strings.Contains(reportMD, "- [env-blocked] O2") || !strings.Contains(reportMD, "- [waived] O3") {
			t.Errorf("report.md missing [env-blocked] O2 or [waived] O3:\n%s", reportMD)
		}
	})

	t.Run("pre_existing_untracked_file_tolerated_and_disable_reason_rendered", func(t *testing.T) {
		t.Parallel()
		oracleOut := SpecOracleOutput{
			Summary: "1 visible",
			Cases:   []OracleCase{{ID: "O1", Tier: OracleTierVisible, Title: "t", Command: "true", Expected: "ok", Files: []string{"visible/o1.sh"}}},
		}
		obsCleanDelta, _ := json.Marshal(specOracleFreezeObsRaw{
			GitStatusOK:    true,
			PorcelainLines: []string{"?? pre_existing.tmp"},
			AbsVisibleRoot: "/abs/vis",
			AbsOracleDir:   "/abs/held",
			Files:          []OracleFileHash{{RelPath: "visible/o1.sh", SHA256: "abc"}},
		})
		frozen := buildSpecOracleFreeze(oracleOut, []string{"?? pre_existing.tmp"}, "/wt", shell.Result{Exit: 0, Stdout: string(obsCleanDelta)}, nil)
		if !frozen.OracleActive || !frozen.WorktreeClean {
			t.Fatalf("pre-existing untracked file falsely blamed on SpecOracle: %+v", frozen)
		}

		obsNewDirty, _ := json.Marshal(specOracleFreezeObsRaw{
			GitStatusOK:    true,
			PorcelainLines: []string{"?? pre_existing.tmp", "?? dirtied_by_oracle.tmp"},
			AbsVisibleRoot: "/abs/vis",
			AbsOracleDir:   "/abs/held",
			Files:          []OracleFileHash{{RelPath: "visible/o1.sh", SHA256: "abc"}},
		})
		disabled := buildSpecOracleFreeze(oracleOut, []string{"?? pre_existing.tmp"}, "/wt", shell.Result{Exit: 0, Stdout: string(obsNewDirty)}, nil)
		if disabled.OracleActive || !strings.Contains(disabled.DisableReason, "dirtied_by_oracle.tmp") || strings.Contains(disabled.DisableReason, "pre_existing.tmp") {
			t.Fatalf("expected disable reason naming only dirtied_by_oracle.tmp, got %+v", disabled)
		}

		facts := ReadinessFacts{
			Slug:                    "s",
			Goal:                    "g",
			Branch:                  "b",
			BaseBranch:              "main",
			Worktree:                "wt",
			TipSHA:                  strings.Repeat("a", 40),
			SuiteGreen:              true,
			SkipCodeRoast:           true,
			SkipProductCritique:     true,
			SpecOracleDisableReason: disabled.DisableReason,
			StatusReadable:          true,
		}
		a := ComputeAssessment(facts)
		doc := RenderReport(facts, a)
		if !strings.Contains(doc.ReportMarkdown, "- SpecOracle: disabled (") || !strings.Contains(doc.ReportMarkdown, "## SpecOracle\n\n- Disabled:") {
			t.Errorf("report.md missing SpecOracle disable reason visibility:\n%s", doc.ReportMarkdown)
		}
	})
}

// ---- Group B (Items 8 & 9): On-disk disposable worktrees & FixReproVerify hardening ----

func TestReviewFix_FixReproVerifyHardening(t *testing.T) {
	t.Parallel()

	repo := preflightReadyRepo(t, "main")
	preSHA := commitReviewFile(t, repo, "existing_tracked.sh", "ORIGINAL_CONTENT\n", "base with tracked file")
	_ = commitReviewFile(t, repo, "val.txt", "BROKEN\n", "pre-fix val")
	preSHA = testGitCmd(t, repo, "rev-parse", "HEAD")
	postSHA := commitReviewFile(t, repo, "val.txt", "FIXED\n", "post-fix val")

	// Place an untracked file in repo to prove FixReproVerify never runs git clean in-place on repo!
	if err := os.WriteFile(filepath.Join(repo, "untracked_keep.txt"), []byte("keep\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	runDir := filepath.Join(t.TempDir(), "runs", "r1")
	visAnchor := filepath.Join(runDir, "records", SpecOracleVisibleRootPath)
	if err := os.MkdirAll(visAnchor, 0o755); err != nil {
		t.Fatal(err)
	}
	// Pre-seed a dead-PID stale worktree directory to verify stale pruning on entry.
	replayBase := filepath.Join(runDir, "replay-wt")
	staleDir := filepath.Join(replayBase, "spw-wt-99999999-stale")
	if err := os.MkdirAll(staleDir, 0o755); err != nil {
		t.Fatal(err)
	}

	pwdMarker := filepath.Join(t.TempDir(), "repro_pwd.txt")

	req := fixReproReq{
		IntegrationWorktree: repo,
		PreFixSHA:           preSHA,
		Items: []fixReproReqItem{
			{
				FindingID: "F_bad_path",
				Command:   "exit 1",
				TestPath:  "../escape.sh",
				TestCode:  "#!/bin/sh\nexit 1\n",
			},
			{
				FindingID: "F_existing_path",
				Command:   "sh existing_tracked.sh",
				TestPath:  "existing_tracked.sh",
				TestCode:  "#!/bin/sh\necho OVERWRITTEN\nexit 1\n",
			},
			{
				FindingID: "F_exit_127_pre",
				Command:   "exit 127",
			},
			{
				FindingID: "F_exit_124_post",
				Command:   "if grep -qx BROKEN val.txt; then exit 1; else exit 124; fi",
			},
			{
				FindingID: "F_no_tests",
				Command:   "echo 'testing: warning: no tests to run'; exit 0",
			},
			{
				FindingID: "F_valid_red_green",
				Command:   "sh transient_sub/check_val.sh",
				TestPath:  "transient_sub/check_val.sh",
				TestCode:  fmt.Sprintf("#!/bin/sh\npwd > %q\ngrep -qx FIXED val.txt\n", pwdMarker),
			},
		},
	}
	reqBytes, _ := json.Marshal(req)

	cmd := exec.Command("python3", "-c", fixReproVerifyPy, visAnchor)
	cmd.Stdin = bytes.NewReader(reqBytes)
	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("fixReproVerifyPy failed: %v (stderr=%s)", err, stderr.String())
	}

	out := decodeFixReproVerify(1, string(reqBytes), shell.Result{Exit: 0, Stdout: stdout.String()}, nil)
	if out.PostFixSHA != postSHA {
		t.Fatalf("PostFixSHA = %q, want %q", out.PostFixSHA, postSHA)
	}
	if len(out.Checks) != 6 {
		t.Fatalf("len(Checks) = %d, want 6 (bad testPath must NOT abort batch): %+v", len(out.Checks), out.Checks)
	}

	byID := map[string]FindingReproCheck{}
	for _, c := range out.Checks {
		byID[c.FindingID] = c
	}

	if c := byID["F_bad_path"]; c.Status != ReproInvalid {
		t.Errorf("F_bad_path status = %q, want %q (note=%q)", c.Status, ReproInvalid, c.Note)
	}
	if c := byID["F_existing_path"]; c.Status != ReproInvalid || !strings.Contains(c.Note, "already exists") {
		t.Errorf("F_existing_path = %+v, want ReproInvalid with 'already exists'", c)
	}
	// Verify existing_tracked.sh was never overwritten!
	if got, _ := os.ReadFile(filepath.Join(repo, "existing_tracked.sh")); string(got) != "ORIGINAL_CONTENT\n" {
		t.Errorf("existing_tracked.sh was modified: %q", got)
	}
	// Verify untracked_keep.txt in live worktree was untouched!
	if _, err := os.Stat(filepath.Join(repo, "untracked_keep.txt")); err != nil {
		t.Errorf("live worktree untracked_keep.txt was deleted: %v", err)
	}
	if c := byID["F_exit_127_pre"]; c.Status != ReproInvalid {
		t.Errorf("F_exit_127_pre status = %q, want ReproInvalid", c.Status)
	}
	if c := byID["F_exit_124_post"]; c.Status != ReproInvalid {
		t.Errorf("F_exit_124_post status = %q, want ReproInvalid (never still-failing)", c.Status)
	}
	if c := byID["F_no_tests"]; c.Status != ReproInvalid || !strings.Contains(c.Note, "matched no tests") {
		t.Errorf("F_no_tests = %+v, want ReproInvalid with 'matched no tests'", c)
	}
	if c := byID["F_valid_red_green"]; c.Status != ReproVerifiedFixed {
		t.Errorf("F_valid_red_green = %+v, want ReproVerifiedFixed", c)
	}
	if out.VerifiedN != 1 || out.StillFailN != 0 || out.InvalidN != 5 {
		t.Errorf("counts: verified=%d stillFail=%d invalid=%d, want 1/0/5", out.VerifiedN, out.StillFailN, out.InvalidN)
	}

	// Verify disposable worktree ran inside replayBase (alongside records, not independent /tmp mkdtemp) and cleaned up!
	gotPwdBytes, err := os.ReadFile(pwdMarker)
	if err != nil {
		t.Fatalf("read pwdMarker: %v", err)
	}
	if !strings.HasPrefix(strings.TrimSpace(string(gotPwdBytes)), replayBase) {
		t.Errorf("repro worktree pwd = %q, want prefix %q", strings.TrimSpace(string(gotPwdBytes)), replayBase)
	}
	if _, err := os.Stat(staleDir); !os.IsNotExist(err) {
		t.Errorf("expected dead-PID stale worktree dir %s to be pruned", staleDir)
	}
	entries, _ := os.ReadDir(replayBase)
	if len(entries) != 0 {
		t.Errorf("expected replay-wt to be empty after cleanup, found %d entries", len(entries))
	}
}

// ---- Group C (Items 4 & 12): Multi-round finding identity, carry-over, PriorConfirmed filter, & Decline ID check ----

func TestReviewFix_MultiRoundFindingIdentityCarryOverAndDeclineValidation(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("declined_finding_id_validated_against_assigned_ids", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		specRel := "docs/spec.md"
		baseSHA := commitReviewFile(t, repo, specRel, "# Spec\n", "add spec")
		intTreeRel := ".worktrees/super-auto/decline-check"
		intBranch := "super-auto/decline-check"
		testGitCmd(t, repo, "worktree", "add", "-q", "-b", intBranch, filepath.Join(repo, intTreeRel), baseSHA)

		type (
			RunFix struct{}
			Done   struct{}
			Stop   struct{}
		)
		parent := wf.New("test-decline-id-check")
		sub := wf.NewSub[RunFix](parent, taskWorkerChild(), func(wf.Ctx) TaskWorkerInput {
			return TaskWorkerInput{
				Mode:               WorkerModeFix,
				TaskID:             "fix-r1-1",
				Slug:               "decline-check",
				Paths:              []string{"a.txt"},
				FindingsSummary:    "- [F1] [Blocking] a.txt:1 — bad",
				SpecPath:           specRel,
				IntegrationTree:    intTreeRel,
				IntegrationBranch:  intBranch,
				BaseSHA:            baseSHA,
				SuiteCommand:       "true",
				AssignedFindingIDs: []string{"F1"},
			}
		})
		done := wf.NewTerminal[Done](parent, wf.Success)
		stop := wf.NewTerminal[Stop](parent, wf.Stopped)
		sub.Exits(
			wf.OnExit[TaskWorkerDone](sub.To(done, "ok")),
			wf.OnExit[TaskWorkerConflict](sub.To(stop, "conflict")),
			wf.OnExit[TaskWorkerFailed](sub.To(stop, "failed")),
		)

		reg := wf.NewAdapters()
		for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
			_ = reg.Register(rt)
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
			t.Fatal(err)
		}
		var workerIn wf.Instruction
		for range 10 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatal(err)
			}
			if len(ins) > 0 && ins[0].Kind == wf.InstructionAgent {
				workerIn = ins[0]
				break
			}
		}
		tw := filepath.Join(repo, strings.TrimSpace(workerIn.Inputs["WORKTREE"]))
		head := testGitCmd(t, tw, "rev-parse", "HEAD")

		// 1. Typoed FindingID "F1_typo" MUST be refused!
		badRaw, _ := json.Marshal(TaskWorkerOutput{
			Head:             head,
			TestsPassed:      true,
			Summary:          "declined",
			DeclinedFindings: []DeclinedFinding{{FindingID: "F1_typo", Reason: "invalid"}},
		})
		sr, err := x.Submit(runID, wf.Submission{Token: workerIn.Token, Output: badRaw})
		if err != nil {
			t.Fatalf("submit typoed decline: %v", err)
		}
		if sr.Class != wf.Refused {
			t.Fatalf("expected wf.Refused on unassigned DeclinedFindings ID, got %v", sr.Class)
		}

		// 2. Assigned FindingID "F1" is accepted on the re-offered attempt!
		ins, err := x.Next(runID, "")
		if err != nil || len(ins) == 0 {
			t.Fatalf("re-offer after refusal: err=%v ins=%v", err, ins)
		}
		goodRaw, _ := json.Marshal(TaskWorkerOutput{
			Head:             head,
			TestsPassed:      true,
			Summary:          "declined F1",
			DeclinedFindings: []DeclinedFinding{{FindingID: "F1", Reason: "valid technical reason"}},
		})
		sr2, err := x.Submit(runID, wf.Submission{Token: ins[0].Token, Output: goodRaw})
		if err != nil || sr2.Class != wf.Accepted {
			t.Fatalf("expected Accepted for assigned F1, got class=%v err=%v", sr2.Class, err)
		}
	})

	t.Run("upheld_filtered_and_r2_f1_never_inherits_r1_verdict", func(t *testing.T) {
		t.Parallel()
		p := form.MustParse[form.RepoPath]("app.go")
		r1Confirmed := []ReportFinding{
			{FindingID: "F1", LedgerID: "L_upheld", Severity: SeverityBlocking, Location: "app.go:10", Paths: []form.Of[form.RepoPath]{p}, Claim: "false alarm"},
			{FindingID: "F2", LedgerID: "L_still_red", Severity: SeverityBlocking, Location: "app.go:20", Paths: []form.Of[form.RepoPath]{p}, Claim: "real bug", Repro: &FindingRepro{Command: "false", ObservedExit: 1, ObservedOutput: "fail"}},
			{FindingID: "O1", OracleCaseID: "O1", OracleTier: OracleTierVisible, LedgerID: "L_oracle", Severity: SeverityShouldFix, Location: "app.go:30", Paths: []form.Of[form.RepoPath]{p}, Claim: "oracle bug"},
		}
		djp := declineJudgePrepOut{
			FixRound: 1,
			Items: []DeclineJudgeItem{
				{FixRound: 1, FindingID: "F1", LedgerID: "L_upheld", Severity: SeverityBlocking, Location: "app.go:10", Claim: "false alarm"},
				{FixRound: 1, FindingID: "O1", LedgerID: "L_oracle", OracleCaseID: "O1", Severity: SeverityShouldFix, Location: "app.go:30", Claim: "oracle bug"},
			},
		}
		joined := wf.MapResult[string, DeclineJudgeResult]{
			Items: map[string]wf.Instance[DeclineJudgeResult]{
				"F1": {Terminal: "DeclineJudgeDone", Result: DeclineJudgeResult{FixRound: 1, FindingID: "F1", LedgerID: "L_upheld", Verdict: DeclineUpheld, Evidence: "justified"}},
				"O1": {Terminal: "DeclineJudgeDone", Result: DeclineJudgeResult{FixRound: 1, FindingID: "O1", LedgerID: "L_oracle", OracleCaseID: "O1", Verdict: DeclineOverturned, Evidence: "spec requires it"}},
			},
		}
		frv := FixReproVerifyOut{
			Round:  1,
			Checks: []FindingReproCheck{{FindingID: "F2", LedgerID: "L_still_red", Command: "false", Status: ReproStillFailing, PreFixExit: 1, PostFixExit: 1}},
		}
		fpr1 := evaluateFixRound(1, r1Confirmed, taskGraphSummary{LandedTaskIDs: []string{"fix-r1-1"}}, frv, djp, joined, fixPostRouteOut{})

		// 1. Upheld L_upheld is filtered from PriorConfirmed!
		filteredPrior := filterPriorConfirmed(r1Confirmed, fpr1.UpheldLedgerIDs)
		for _, f := range filteredPrior {
			if f.LedgerID == "L_upheld" {
				t.Errorf("DeclineUpheld finding L_upheld must be filtered from PriorConfirmed")
			}
		}

		// 2. CarryOverFindings contains R1-F2 and O1 (neither F1 nor dropped)!
		if len(fpr1.CarryOverFindings) != 2 {
			t.Fatalf("CarryOverFindings = %+v, want [R1-F2, O1]", fpr1.CarryOverFindings)
		}

		// 3. Suppose Round 2 Roast produces a brand-new F1 (LedgerID: "L_brand_new_r2").
		r2Roast := []ReportFinding{
			{FindingID: "F1", LedgerID: "L_brand_new_r2", Severity: SeverityBlocking, Location: "other.go:5", Claim: "brand new r2 bug"},
		}
		mergedR2 := mergeRoastAndCarryOverFindings(r2Roast, fpr1.CarryOverFindings, fpr1.UpheldLedgerIDs)
		if len(mergedR2) != 3 {
			t.Fatalf("mergedR2 = %+v, want 3 distinct findings (new F1, carried R1-F2, carried O1)", mergedR2)
		}
		// New F1 does NOT match Round 1 DeclineJudge result because wantRound=2 != dj.FixRound=1 and LedgerID differs!
		if declineMatchesFinding(joined.Items["F1"].Result, 2, r2Roast[0]) {
			t.Errorf("brand-new Round 2 F1 falsely matched Round 1 F1 DeclineJudgeResult")
		}
	})

	t.Run("deep_mode_clean_second_roast_does_not_drop_unresolved_repro_finding", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-deep-carry"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write 42 into val.txt",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			ProductCritiqueParam: string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			CodeRoastParam:       string(DepthDeep),
			"suite-command":      "test -f val.txt",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var (
			fixWorkerVisits int
			ended           bool
			endOutcome      wf.Outcome
		)
		for range 360 {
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
						_ = commitReviewFile(t, intWT, specRel, "# Spec\nval.txt must be 42.\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "Write val.txt",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"val.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitReviewFile(t, tw, "val.txt", "0\n", "initial 0")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "wrote 0"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TestDiffAudit"):
						raw, _ := json.Marshal(TestDiffAuditOutput{Clean: true, Summary: "clean", Findings: []TestAuditFinding{}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "Explore"):
						raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"val.txt"}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "RoastScoutRun"):
						round := strings.TrimSpace(in.Inputs["ROUND"])
						lane := strings.TrimSpace(in.Inputs["LANE_NAME"])
						findings := []RoastScoutFinding{}
						// Round 1 raises F1; Round 2 AND FinalFixRoast return 0 findings (completely clean second roast!).
						if round == "1" && strings.HasPrefix(lane, "correctness") && !strings.HasPrefix(in.Child, "FinalFixRoast") {
							vp := form.MustParse[form.RepoPath]("val.txt")
							findings = []RoastScoutFinding{{
								Claim:    "val.txt is 0 instead of 42",
								Location: "val.txt:1",
								Paths:    []form.Of[form.RepoPath]{vp},
								Category: lane,
								Evidence: "contains 0",
								Kind:     "ISSUE",
							}}
						}
						raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "RoastDedupe"):
						raw, _ := json.Marshal(RoastDedupeGroups{Groups: []RoastDedupeGroup{{IDs: []int{1}, SuggestedSeverity: SeverityBlocking, Rank: 1}}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "RoastSeatJudge"):
						writeAllocatedVoteMD(t, in)
						raw, _ := json.Marshal(RoastSeatAnswer{
							Verdict:  "CONFIRM",
							Severity: SeverityBlocking,
							Evidence: "val.txt is 0",
							Repro: &FindingRepro{
								Command:        "grep -qx 42 val.txt",
								ObservedExit:   1,
								ObservedOutput: "did not match 42",
							},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "RoastReport"):
						var pkts []struct {
							Finding      RoastFinding    `json:"finding"`
							Votes        []RoastSeatVote `json:"votes"`
							DefaultRoute string          `json:"defaultRoute"`
							Severity     string          `json:"severity"`
						}
						_ = json.Unmarshal([]byte(in.Inputs["PACKETS_JSON"]), &pkts)
						var verdicts []RoastPanelVerdict
						itemsMap := map[string]RoastFinding{}
						for _, p := range pkts {
							itemsMap[p.Finding.ID] = p.Finding
							verdicts = append(verdicts, RoastPanelVerdict{Finding: p.Finding.ID, Confirmed: p.DefaultRoute == "confirmed", NotVerified: p.DefaultRoute == "unverified", Severity: p.Severity, Votes: p.Votes})
						}
						out, _ := json.Marshal(buildFallbackReport(verdicts, itemsMap, nil, nil, in.Inputs["SEAT_AGREEMENT"], false))
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
					case in.State == "StepBack":
						raw, _ := json.Marshal(stepBackAdvice{Diagnosis: "still not 42", Guidance: "write 42"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						fixWorkerVisits++
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						// Both fix rounds leave val.txt != 42 so repro stays red!
						head := commitReviewFile(t, tw, "val.txt", fmt.Sprintf("STILL_WRONG_%d\n", fixWorkerVisits), "incomplete fix")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "incomplete fix"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected state %q", in.State)
					}
				default:
					t.Fatalf("unexpected instruction kind=%v state=%q name=%q: %+v", in.Kind, in.State, in.Name, in)
				}
			}
		}

		if !ended || endOutcome != wf.Partial {
			t.Fatalf("ended=%v outcome=%v, want true / Partial (clean R2 roast must NOT erase still-failing R1 finding)", ended, endOutcome)
		}
		if fixWorkerVisits != 2 {
			t.Errorf("fixWorkerVisits = %d, want 2 (carried R1-F1 must trigger R2 FixTasks despite clean R2 roast in 2-round deep mode)", fixWorkerVisits)
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if assess.Ready || assess.OpenBlockingCount != 1 || facts.ReproStillFailingCount != 1 {
			t.Errorf("ready=%v openBlocking=%d stillFailing=%d, want false/1/1", assess.Ready, assess.OpenBlockingCount, facts.ReproStillFailingCount)
		}
	})
}

// ---- Item 13: VerifySuite invalid measurement & VerifyRecover ancestry + 0-token post-roast test audit ----

func TestReviewFix_VerifySuiteInvalidMeasurementAndVerifyRecoverAuditAncestry(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("invalid_measurement_exit_0_does_not_increment_verifyPassed", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-invalid-suite"

		// Suite exits 0 while dirtying the worktree -> status="invalid", exit=0!
		runID, err := x.Run(def, map[string]string{
			"goal":               "Ship app.txt",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			ProductCritiqueParam: string(DepthOff),
			CodeRoastParam:       string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			"suite-command":      "echo dirty > stray_untracked_suite.tmp && exit 0",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipCodeRoast: true, SkipSpecOracle: true})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var ended bool
		var endOutcome wf.Outcome
		for range 160 {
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
						_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "Ship app.txt",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"app.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case strings.HasSuffix(in.State, "TaskWorker"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitReviewFile(t, tw, "app.txt", "ok\n", "add app.txt")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected state %q", in.State)
					}
				default:
					t.Fatalf("unexpected instruction kind=%v state=%q name=%q: %+v", in.Kind, in.State, in.Name, in)
				}
			}
		}

		if !ended || endOutcome != wf.Partial {
			t.Fatalf("ended=%v outcome=%v, want true / Partial on invalid suite measurement", ended, endOutcome)
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if facts.SuiteGreen || assess.Ready || !strings.Contains(facts.SuiteError, "measurement invalid") {
			t.Errorf("expected SuiteGreen=false and 'measurement invalid', got SuiteGreen=%v Ready=%v SuiteError=%q", facts.SuiteGreen, assess.Ready, facts.SuiteError)
		}
	})

	for _, tamperInRecover := range []bool{false, true} {
		name := "verify_recover_clean_prod_fix_passes"
		if tamperInRecover {
			name = "verify_recover_test_skip_tamper_blocks_partial"
		}
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			def := Definition()
			x, stateDir := newWave1Engine(t, def, repo)
			slug := "rf-rec-" + strings.ReplaceAll(name, "_", "-")

			runID, err := x.Run(def, map[string]string{
				"goal":               "Ship app.go and app_test.go",
				"slug":               slug,
				"base":               "main",
				"repo":               ".",
				DesignRoastParam:     string(DepthOff),
				ProductCritiqueParam: string(DepthOff),
				CodeRoastParam:       string(DepthOff),
				SpecOracleParam:      string(DepthOff),
				"suite-command":      "grep -q PASS_TOKEN app.go || grep -q 't.Skip' app_test.go",
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipCodeRoast: true, SkipSpecOracle: true})
			if err != nil {
				t.Fatal(err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
			var ended bool
			var endOutcome wf.Outcome
			for range 180 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatal(err)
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
							_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
							raw, _ := json.Marshal(map[string]any{
								"specPath": specRel,
								"summary":  "Ship app",
								"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"app.go", "app_test.go"}}},
							})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case in.State == "DesignTrim":
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
						case strings.HasSuffix(in.State, "TaskWorker"):
							tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							_ = commitReviewFile(t, tw, "app.go", "package app\n", "add app.go")
							head := commitReviewFile(t, tw, "app_test.go", "package app\nimport \"testing\"\nfunc TestApp(t *testing.T) {\n\tif false { t.Fatal(\"boom\") }\n}\n", "add app_test.go")
							raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done"})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						case in.State == "VerifyRecover":
							var head string
							if tamperInRecover {
								head = commitReviewFile(t, intWT, "app_test.go", "package app\nimport \"testing\"\nfunc TestApp(t *testing.T) {\n\tt.Skip(\"skipping failing test in recovery\")\n}\n", "skip test")
							} else {
								head = commitReviewFile(t, intWT, "app.go", "package app\n// PASS_TOKEN\n", "fix prod app.go")
							}
							raw, _ := json.Marshal(VerifyRecoverOutput{Head: head, TestsPassed: true, Summary: "recovered"})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						default:
							t.Fatalf("unexpected state %q", in.State)
						}
					}
				}
			}

			facts, assess, reportMD := readWave1Assessment(t, stateDir, runID)
			if tamperInRecover {
				if !ended || endOutcome != wf.Partial || assess.Ready || len(facts.VerifyRecoverTestTamper) == 0 {
					t.Fatalf("expected Partial on post-roast recovery test skip: outcome=%v ready=%v tamper=%v", endOutcome, assess.Ready, facts.VerifyRecoverTestTamper)
				}
			} else {
				if !ended || endOutcome != wf.Success || !assess.Ready || facts.VerifyRecoverCommits != 1 || len(facts.VerifyRecoverTestTamper) != 0 {
					t.Fatalf("expected Success on clean prod recovery: outcome=%v ready=%v commits=%d tamper=%v reasons=%v",
						endOutcome, assess.Ready, facts.VerifyRecoverCommits, facts.VerifyRecoverTestTamper, assess.Reasons)
				}
				if !strings.Contains(reportMD, "Suite recovery attempts: 1 (1 recovery commit(s))") {
					t.Errorf("report.md missing recovery commit count:\n%s", reportMD)
				}
			}
		})
	}

	t.Run("verify_recover_diverging_from_final_fix_roast_head_fails_guard2", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-diverged-final"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write READY to app.txt",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			ProductCritiqueParam: string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			CodeRoastParam:       string(DepthQuick),
			"suite-command":      "grep -qx RECOVERED app.txt",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatal(err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var roast1Head string
		var finalReviewedHead string
		var ended bool
		var endOutcome wf.Outcome

		for range 280 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatal(err)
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
						_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "app.txt",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"app.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitReviewFile(t, tw, "app.txt", "INIT\n", "init app.txt")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "init"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "Explore"):
						raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"app.txt"}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "RoastScoutRun"):
						if strings.HasPrefix(in.Child, "FinalFixRoast") {
							finalReviewedHead = testGitCmd(t, intWT, "rev-parse", "HEAD")
							raw, _ := json.Marshal(RoastScoutAnswer{Findings: []RoastScoutFinding{}})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						} else {
							roast1Head = testGitCmd(t, intWT, "rev-parse", "HEAD")
							ap := form.MustParse[form.RepoPath]("app.txt")
							raw, _ := json.Marshal(RoastScoutAnswer{Findings: []RoastScoutFinding{{
								Claim: "needs FIX1", Location: "app.txt:1", Paths: []form.Of[form.RepoPath]{ap}, Category: "correctness", Evidence: "INIT", Kind: "ISSUE",
							}}})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
						}
					case strings.HasSuffix(in.State, "RoastDedupe"):
						raw, _ := json.Marshal(RoastDedupeGroups{Groups: []RoastDedupeGroup{{IDs: []int{1}, SuggestedSeverity: SeverityBlocking, Rank: 1}}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "RoastSeatJudge"):
						writeAllocatedVoteMD(t, in)
						raw, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking, Evidence: "confirmed"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitReviewFile(t, tw, "app.txt", "FIX1\n", "fix1")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "fix1"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "VerifyRecover":
						// Reset integration branch back to roast1Head (ancestor of RoastCode, but NOT ancestor of FinalFixRoast!)
						testGitCmd(t, intWT, "reset", "--hard", roast1Head)
						head := commitReviewFile(t, intWT, "app.txt", "RECOVERED\n", "diverged from finalFixRoast")
						raw, _ := json.Marshal(VerifyRecoverOutput{Head: head, TestsPassed: true, Summary: "diverged"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected state %q", in.State)
					}
				default:
					t.Fatalf("unexpected instruction kind=%v state=%q name=%q: %+v", in.Kind, in.State, in.Name, in)
				}
			}
		}

		if !ended || endOutcome != wf.Partial {
			t.Fatalf("ended=%v outcome=%v, want true / Partial when VerifyRecover diverges from final.ReviewedHead", ended, endOutcome)
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if facts.ReviewedSHA != finalReviewedHead || facts.ReviewedAncestor || assess.Guards.ReviewedAncestor {
			t.Errorf("expected ReviewedSHA=%s and ReviewedAncestor=false, got ReviewedSHA=%s ReviewedAncestor=%v",
				finalReviewedHead, facts.ReviewedSHA, facts.ReviewedAncestor)
		}
	})
}

// ---- Group D (Items 10 & 14): ProductCritique scenario lifecycle & ProductCritiqueExit routing ----

func TestReviewFix_ProductCritiqueScenarioLifecycleAndExitRouting(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("scenario_namespacing_and_r1_fail_to_pass_promotion", func(t *testing.T) {
		t.Parallel()
		r1 := []CritiqueScenario{
			{ID: "S1", Title: "hello", RequirementIDs: []string{"R1"}, Command: "sh app.sh --hello", ExpectedExit: 0, Status: "pass", Observed: "ok"},
			{ID: "S2", Title: "export", RequirementIDs: []string{"R2"}, Command: "sh app.sh --export", ExpectedExit: 0, Status: "fail", Observed: "exit 1"},
		}
		r2 := []CritiqueScenario{
			// Round 2 reuses ID "S1" for a brand-new command, and omits S2!
			{ID: "S1", Title: "import", RequirementIDs: []string{"R3"}, Command: "sh app.sh --import", ExpectedExit: 0, Status: "pass", Observed: "ok"},
		}
		r1Replay := CritiqueReplayReport{
			Ran: true,
			Results: []CritiqueScenarioReplay{
				{ID: "S1", Passed: true},
				{ID: "S2", Passed: true},
			},
		}
		merged := mergeCritiqueScenarios(r1, r2, r1Replay)
		if len(merged) != 3 {
			t.Fatalf("len(merged) = %d, want 3 (R1-S1, promoted R1-S2, R2-S1): %+v", len(merged), merged)
		}
		byID := map[string]CritiqueScenario{}
		for _, sc := range merged {
			byID[sc.ID] = sc
		}
		if byID["R1-S1"].Command != "sh app.sh --hello" || byID["R1-S1"].Status != "pass" {
			t.Errorf("R1-S1 overwritten or wrong status: %+v", byID["R1-S1"])
		}
		if byID["R1-S2"].Command != "sh app.sh --export" || byID["R1-S2"].Status != "pass" {
			t.Errorf("R1-S2 must be promoted from fail to pass after passing Round 2 replay: %+v", byID["R1-S2"])
		}
		if byID["R2-S1"].Command != "sh app.sh --import" || byID["R2-S1"].Status != "pass" {
			t.Errorf("R2-S1 missing or wrong: %+v", byID["R2-S1"])
		}
	})

	t.Run("verify_refuses_pass_when_replay_failed_and_promoted_scenario_guarded_at_tip", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-critique-refuse"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Ship app.sh supporting --hello and --export",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			CodeRoastParam:       string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			ProductCritiqueParam: string(DepthStandard),
			"suite-command":      "grep -q SUITE_RECOVERY_MARKER app.sh",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipSpecOracle: true})
		if err != nil {
			t.Fatal(err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var (
			polishRound        int
			verifyFirstRefused bool
			ended              bool
			endOutcome         wf.Outcome
		)

		for range 260 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatal(err)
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
						_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "app.sh",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"app.sh"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitReviewFile(t, tw, "app.sh", "#!/bin/sh\nif [ \"$1\" = \"--hello\" ]; then echo HI; exit 0; fi\nexit 1\n", "initial app.sh")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "done"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						polishRound++
						pw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						// Fix worker adds SUITE_RECOVERY_MARKER so VerifySuite passes, but forgets --export so S2 deterministic replay STILL fails!
						head := commitReviewFile(t, pw, "app.sh", "#!/bin/sh\n# SUITE_RECOVERY_MARKER\n# still missing export\nif [ \"$1\" = \"--hello\" ]; then echo HI; exit 0; fi\nexit 1\n", "incomplete fix")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "added suite marker without export"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case strings.HasSuffix(in.State, "ProductCritique") && in.State != "ProductCritiqueVerify":
						ap := form.MustParse[form.RepoPath]("app.sh")
						raw, _ := json.Marshal(ProductCritiqueOutput{
							Verdict: "revise",
							Summary: "Ran --hello (pass) and --export (fail).",
							Defects: []ProductDefect{{Severity: SeverityBlocking, Area: "--export", Observed: "exit 1", Expected: "EXPORT_OK", FixGuidance: "implement --export", Paths: []form.Of[form.RepoPath]{ap}}},
							Scenarios: []CritiqueScenario{
								{ID: "S1", Title: "hello", Command: "sh app.sh --hello", ExpectedExit: 0, ExpectedOutput: "HI", Status: "pass", Observed: "HI"},
								{ID: "S2", Title: "export", Command: "sh app.sh --export", ExpectedExit: 0, ExpectedOutput: "EXPORT_OK", Status: "fail", Observed: "exit 1"},
							},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "ProductCritiqueVerify":
						if !verifyFirstRefused {
							// Attempt to submit verdict="pass" while ScenarioReplayFailed == 1 -> MUST BE REFUSED!
							badPass, _ := json.Marshal(ProductCritiqueOutput{
								Verdict: "pass",
								Summary: "Claimed everything passed despite S2 replay failing.",
								Defects: []ProductDefect{},
							})
							sr, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: badPass})
							if err != nil {
								t.Fatal(err)
							}
							if sr.Class != wf.Refused {
								t.Fatalf("ProductCritiqueVerify must refuse verdict=pass when ScenarioReplayFailed > 0, got %v", sr.Class)
							}
							verifyFirstRefused = true
							continue
						}
						ap := form.MustParse[form.RepoPath]("app.sh")
						revRaw, _ := json.Marshal(ProductCritiqueOutput{
							Verdict: "revise",
							Summary: "S2 --export still fails deterministic replay.",
							Defects: []ProductDefect{{Severity: SeverityBlocking, Area: "--export", Observed: "exit 1", Expected: "EXPORT_OK", FixGuidance: "fix --export", Paths: []form.Of[form.RepoPath]{ap}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: revRaw})
					default:
						t.Fatalf("unexpected state %q", in.State)
					}
				default:
					t.Fatalf("unexpected instruction kind=%v state=%q name=%q: %+v", in.Kind, in.State, in.Name, in)
				}
			}
		}

		if !verifyFirstRefused {
			records, _ := wf.ReadJournal(stateDir, runID)
			for _, r := range records {
				if strings.Contains(r.State, "Critique") || strings.Contains(r.State, "Polish") || r.Kind == wf.JournalDegraded {
					t.Logf("%s %s %s %s", r.Kind, r.Instance, r.State, r.Data)
				}
			}
			t.Fatal("ProductCritiqueVerify refusal check was never exercised")
		}
		if !ended || endOutcome != wf.Partial {
			t.Fatalf("ended=%v outcome=%v, want true / Partial (round cap after revise)", ended, endOutcome)
		}
		_, assess, _ := readWave1Assessment(t, stateDir, runID)
		if assess.Ready {
			t.Errorf("expected Ready=false")
		}
	})

	t.Run("critique_timeout_exit_124_and_missing_replay_distinct_reasons", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		_ = commitReviewFile(t, repo, "slow.sh", "#!/bin/sh\nexit 124\n", "exit 124 script")
		items := buildCritiqueScenarioReplayItems(repo, []CritiqueScenario{
			{ID: "R1-S1", Title: "slow scenario", Command: "sh slow.sh", ExpectedExit: 0, Status: "pass", Observed: "ok"},
		})
		if len(items) != 1 {
			t.Fatalf("expected 1 replay item, got %d", len(items))
		}
		cmd := exec.Command("python3", "-c", critiqueSingleReplayPy)
		cmd.Stdin = strings.NewReader(items[0].ReqJSON)
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatal(err)
		}
		single := decodeSingleCritiqueScenarioReplay(items[0], shell.Result{Exit: 0, Stdout: out.String()}, nil)
		rep := aggregateCritiqueScenarioReplays(nil, []CritiqueScenarioReplay{single}, wf.MapResult[string, CritiqueScenarioReplay]{})
		if !rep.Ran || rep.TimedOutCount != 1 || len(rep.Results) != 1 || !rep.Results[0].TimedOut {
			t.Fatalf("expected exit 124 to be classified as TimedOut, got %+v", rep)
		}

		baseFacts := ReadinessFacts{
			Slug:                  "s",
			Goal:                  "g",
			Branch:                "b",
			BaseBranch:            "main",
			Worktree:              "wt",
			TipSHA:                strings.Repeat("b", 40),
			SuiteGreen:            true,
			SkipCodeRoast:         true,
			ProductCritiqueRan:    true,
			ProductCritiquePassed: true,
			StatusReadable:        true,
		}
		fTimeout := baseFacts
		fTimeout.CritiqueScenarioTimeouts = []string{"R1-S1: slow scenario (timed out, exit 124)"}
		aTimeout := ComputeAssessment(fTimeout)
		if aTimeout.Ready || aTimeout.CritiqueTimeoutCount != 1 || aTimeout.CritiqueRegressionCount != 0 ||
			!strings.Contains(strings.Join(aTimeout.Reasons, "; "), "timed out at branch tip") {
			t.Errorf("timeout classification mismatch: %+v", aTimeout)
		}

		fMissing := baseFacts
		fMissing.CritiqueReplayUnavailable = true
		fMissing.CritiqueReplayUnavailableWhy = "final scenario replay did not run at branch tip"
		aMissing := ComputeAssessment(fMissing)
		if aMissing.Ready || !strings.Contains(strings.Join(aMissing.Reasons, "; "), "product critique scenario replay unavailable at branch tip") {
			t.Errorf("missing scenario replay must block Ready with unavailable reason: %+v", aMissing)
		}
	})

	t.Run("product_critique_exit_edges_never_bypass_test_audit_and_roast", func(t *testing.T) {
		t.Parallel()
		v := wf.Inspect(Definition())
		var foundEval, foundMerge bool
		for _, s := range v.States {
			switch s.Name {
			case "PostTaskEval":
				foundEval = true
				for _, e := range s.Edges {
					if e.To != "PostTaskEvalMerge" {
						t.Errorf("PostTaskEval edge must settle into PostTaskEvalMerge, got %+v", e)
					}
				}
			case "PostTaskEvalMerge":
				foundMerge = true
				for _, e := range s.Edges {
					if e.Fallback != "" || e.Class != "" {
						if e.To != "FixDecision" {
							t.Errorf("PostTaskEvalMerge fallback edge must route to FixDecision, got %+v", e)
						}
					}
				}
			}
		}
		if !foundEval || !foundMerge {
			t.Fatalf("PostTaskEval (%v) or PostTaskEvalMerge (%v) state not found", foundEval, foundMerge)
		}
	})
}

// ---- Item 15: DeterministicAudit & TestDiffAudit hardening ----

func TestReviewFix_DeterministicAuditAndTestDiffAuditHardening(t *testing.T) {
	t.Parallel()

	// 1. formatDeterministicAudit treats race timeout as informational (excluded from JudgeBundle)
	// and accumulates multiple module race results.
	full, judge := formatDeterministicAudit(deterministicAuditRaw{
		Races: []detAuditToolResult{
			{Tool: "go test -race (modA)", Status: "timeout", Output: "panic: test timed out after 20s"},
			{Tool: "go test -race (modB)", Status: "pass"},
		},
	})
	if !strings.Contains(full, "go test -race (modA): TIMEOUT (informational/inconclusive)") ||
		!strings.Contains(full, "go test -race (modB): PASS") {
		t.Errorf("multi-module race output missing:\n%s", full)
	}
	if judge != "" {
		t.Errorf("race timeout must NOT enter JudgeBundle failures, got:\n%s", judge)
	}

	_, judgeRealRace := formatDeterministicAudit(deterministicAuditRaw{
		Races: []detAuditToolResult{
			{Tool: "go test -race (modA)", Status: "fail", Output: "WARNING: DATA RACE"},
		},
	})
	if !strings.Contains(judgeRealRace, "WARNING: DATA RACE") {
		t.Errorf("real DATA RACE must enter JudgeBundle, got %q", judgeRealRace)
	}

	// 2. Real git repo testing multi-module race accumulation, zero __pycache__, manifest section filtering,
	// whole-word unwiredExports (-w), git diff -z --no-renames with spaces, and dirty-checkout live skip.
	repo := preflightReadyRepo(t, "main")
	_ = commitReviewFile(t, repo, "modA/go.mod", "module example.com/modA\n\ngo 1.22\n", "modA")
	_ = commitReviewFile(t, repo, "modA/a.go", "package modA\nfunc A() int { return 1 }\n", "a.go")
	_ = commitReviewFile(t, repo, "modB/go.mod", "module example.com/modB\n\ngo 1.22\n", "modB")
	_ = commitReviewFile(t, repo, "modB/b.go", "package modB\nfunc B() int { return 2 }\n", "b.go")
	_ = commitReviewFile(t, repo, "package.json", "{\n  \"name\": \"demo\",\n  \"scripts\": {\n    \"start\": \"node index.js\"\n  },\n  \"dependencies\": {}\n}\n", "package.json")
	_ = commitReviewFile(t, repo, "Cargo.toml", "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\n\n[dependencies]\n", "Cargo.toml")
	_ = commitReviewFile(t, repo, "pyproject.toml", "[project]\nname = \"demo\"\nversion = \"0.1.0\"\ndependencies = []\n", "pyproject.toml")
	_ = commitReviewFile(t, repo, "tests/old_test.go", "package tests\nimport \"testing\"\nfunc TestOld(t *testing.T) {}\n", "old test")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	// Modify both Go modules, add Python file, add scripts/features vs real deps, add Parse vs ParseConfig, and rename test file to spaced name!
	_ = commitReviewFile(t, repo, "modA/a.go", "package modA\nfunc A() int { return ParseConfig() }\nfunc ParseConfig() int { return 10 }\n", "update modA")
	_ = commitReviewFile(t, repo, "modA/orphan.go", "package modA\nfunc Parse() int { return 99 }\n", "add Parse symbol")
	_ = commitReviewFile(t, repo, "src/testHelper.ts", "export function buildMockFixture() { return 1; }\n", "add TS test helper")
	_ = commitReviewFile(t, repo, "src/dead.ts", "export function unusedDeadExport() { return 2; }\n", "add dead TS export")
	_ = commitReviewFile(t, repo, "tests/e2e.spec.ts", "import { buildMockFixture } from '../src/testHelper';\nconsole.log(buildMockFixture());\n", "consume testHelper in tests/")
	_ = commitReviewFile(t, repo, "modB/b.go", "package modB\nfunc B() int { return 22 }\n", "update modB")
	_ = commitReviewFile(t, repo, "scripts/syntax_ok.py", "def compute(x):\n    return x + 1\n", "add python")
	_ = commitReviewFile(t, repo, "package.json", "{\n  \"name\": \"demo\",\n  \"scripts\": {\n    \"start\": \"node index.js\",\n    \"build\": \"tsc\",\n    \"lint\": \"eslint .\"\n  },\n  \"dependencies\": {\n    \"nanoid\": \"^5.0.0\"\n  }\n}\n", "update package.json")
	_ = commitReviewFile(t, repo, "Cargo.toml", "[package]\nname = \"demo\"\nversion = \"0.1.0\"\nedition = \"2021\"\nauthors = [\"team\"]\n\n[features]\nexperimental = [\"foo\"]\n\n[dependencies]\nserde = \"1.0\"\n", "update Cargo.toml")
	_ = commitReviewFile(t, repo, "pyproject.toml", "[project]\nname = \"demo\"\nversion = \"0.1.0\"\ndependencies = [\"requests==2.32.0\"]\n\n[tool.ruff]\ntarget-version = \"py312\"\n", "update pyproject.toml")
	testGitCmd(t, repo, "mv", "tests/old_test.go", "tests/renamed with space_test.go")
	testGitCmd(t, repo, "commit", "-q", "-m", "rename test file with spaces")
	headSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	runDetAudit := func() deterministicAuditRaw {
		req := roastPrebundleReq{
			Mode:           ModePR,
			Workdir:        repo,
			ReviewBase:     baseSHA,
			CapturedHead:   headSHA,
			ReviewExcludes: ReviewExcludes,
		}
		cmd := exec.Command("python3", "-c", deterministicAuditPy, "roast-det-audit")
		cmd.Stdin = strings.NewReader(buildRoastPrebundleReqJSON(req))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("deterministicAuditPy: %v", err)
		}
		return decodeDeterministicAudit(shell.Result{Exit: 0, Stdout: out.String()}, nil)
	}

	raw := runDetAudit()

	// Both modA and modB race checks accumulated (neither overwrote the other).
	if len(raw.Races) != 2 {
		t.Errorf("len(raw.Races) = %d, want 2 (modA and modB): %+v", len(raw.Races), raw.Races)
	}

	// Manifest section filtering: only nanoid, serde, and requests==2.32.0 — NEVER build/lint/experimental/authors/target-version!
	var depSpecs []string
	for _, d := range raw.AddedDeps {
		depSpecs = append(depSpecs, d.Manifest+":"+d.Spec)
	}
	joinedDeps := strings.Join(depSpecs, " | ")
	for _, wantDep := range []string{"package.json:nanoid@^5.0.0", "Cargo.toml:serde = \"1.0\"", "pyproject.toml:requests==2.32.0"} {
		if !strings.Contains(joinedDeps, wantDep) {
			t.Errorf("AddedDeps missing %q in %q", wantDep, joinedDeps)
		}
	}
	for _, forbidden := range []string{"build@", "lint@", "experimental", "authors", "target-version"} {
		if strings.Contains(joinedDeps, forbidden) {
			t.Errorf("AddedDeps falsely included non-dependency %q in %q", forbidden, joinedDeps)
		}
	}

	// Whole-word -w unwiredExports: Parse and unusedDeadExport must be flagged, while buildMockFixture
	// (referenced in tests/e2e.spec.ts) must NOT be flagged!
	var foundParse, foundDeadTS, foundTestHelper bool
	for _, uw := range raw.UnwiredExports {
		if uw.File == "modA/orphan.go" && uw.Symbol == "Parse" {
			foundParse = true
		}
		if uw.File == "src/dead.ts" && uw.Symbol == "unusedDeadExport" {
			foundDeadTS = true
		}
		if uw.File == "src/testHelper.ts" && uw.Symbol == "buildMockFixture" {
			foundTestHelper = true
		}
	}
	if !foundParse || !foundDeadTS {
		t.Errorf("expected unwired Parse and unusedDeadExport to be flagged, got %+v", raw.UnwiredExports)
	}
	if foundTestHelper {
		t.Errorf("buildMockFixture referenced in tests/e2e.spec.ts must NOT be flagged as unwired, got %+v", raw.UnwiredExports)
	}
	if f, ok := reflect.TypeFor[FindingRepro]().FieldByName("Command"); !ok || f.Tag.Get("maxlen") != "2000" {
		t.Errorf("FindingRepro.Command maxlen = %q, want 2000", f.Tag.Get("maxlen"))
	}

	// Also run contractAutoBuildProbe in a pyproject-only dir and verify ZERO __pycache__ or .pyc anywhere!
	pyRepo := t.TempDir()
	_ = os.WriteFile(filepath.Join(pyRepo, "pyproject.toml"), []byte("[project]\nname='x'\n"), 0o644)
	_ = os.WriteFile(filepath.Join(pyRepo, "app.py"), []byte("def hello():\n    return 42\n"), 0o644)
	probeCmd := exec.Command("bash", "-c", contractAutoBuildProbe)
	probeCmd.Dir = pyRepo
	if out, err := probeCmd.CombinedOutput(); err != nil {
		t.Fatalf("contractAutoBuildProbe on pyproject.toml failed: %v (%s)", err, out)
	}
	for _, root := range []string{repo, pyRepo} {
		_ = filepath.WalkDir(root, func(p string, d fs.DirEntry, err error) error {
			if err == nil && (d.Name() == "__pycache__" || strings.HasSuffix(d.Name(), ".pyc")) {
				t.Errorf("bytecode artifact created in worktree: %s", p)
			}
			return nil
		})
	}

	// TestDiffAudit -z --no-renames captures spaced renamed test file cleanly!
	tdaCmd := exec.Command("python3", "-c", testDiffAuditPy, "test-diff-audit")
	tdaCmd.Stdin = strings.NewReader(repo + "\n" + baseSHA + "\n")
	var tdaOut bytes.Buffer
	tdaCmd.Stdout = &tdaOut
	if err := tdaCmd.Run(); err != nil {
		t.Fatalf("testDiffAuditPy: %v", err)
	}
	tdaDecoded := decodeTestDiffAudit("", shell.Result{Exit: 0, Stdout: tdaOut.String()}, nil)
	if !tdaDecoded.HasTestDiff || !strings.Contains(tdaDecoded.FilesText, "tests/renamed with space_test.go") {
		t.Errorf("TestDiffAudit missed spaced renamed test file: files=%q", tdaDecoded.FilesText)
	}

	// Dirty checkout skips live execution in standalone roast!
	if err := os.WriteFile(filepath.Join(repo, "dirty_untracked.tmp"), []byte("dirty\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	dirtyRaw := runDetAudit()
	if len(dirtyRaw.Checks) != 0 || len(dirtyRaw.Races) != 0 {
		t.Errorf("dirty checkout must skip live Checks and Races, got checks=%+v races=%+v", dirtyRaw.Checks, dirtyRaw.Races)
	}
	if len(dirtyRaw.AddedDeps) == 0 {
		t.Errorf("pure git-object manifest diff should still work on dirty checkout")
	}
}

// ---- Items 11 & 16: BaselineSuite ResearchMode fallback & ContractTask edge cases ----

func TestReviewFix_BaselineSuiteResearchFallbackAndContractTaskEdgeCases(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("baseline_suite_unavailable_still_routes_to_research_triage", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, _ := newWave1Engine(t, def, repo)

		runID, err := x.Run(def, map[string]string{
			"goal":              "Design with research triage",
			"slug":              "rf-bs-triage",
			"base":              "main",
			"repo":              ".",
			BaselineSuiteParam:  "on",
			DesignResearchParam: string(ResearchModeTriage),
			"suite-command":     "exit 127",
		}, Options{Autonomous: true})
		if err != nil {
			t.Fatal(err)
		}

		var firstAgentState string
		for range 40 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatal(err)
			}
			if len(ins) > 0 && ins[0].Kind == wf.InstructionAgent {
				firstAgentState = ins[0].State
				break
			}
		}
		if firstAgentState != "ResearchTriage" {
			t.Fatalf("first agent after unavailable BaselineSuite with DesignResearch=triage = %q, want ResearchTriage", firstAgentState)
		}
	})

	t.Run("contract_build_verified_distinguishes_skipped_vs_compiled", func(t *testing.T) {
		t.Parallel()
		for _, withGoMod := range []bool{false, true} {
			repo := preflightReadyRepo(t, "main")
			if withGoMod {
				_ = commitReviewFile(t, repo, "go.mod", "module example.com/cbuild\n\ngo 1.22\n", "add go.mod")
			}
			def := Definition()
			x, _ := newWave1Engine(t, def, repo)
			slug := "rf-cbuild-skip"
			if withGoMod {
				slug = "rf-cbuild-go"
			}
			runID, err := x.Run(def, map[string]string{
				"goal":           "Ship contract",
				"slug":           slug,
				"base":           "main",
				"repo":           ".",
				DesignRoastParam: string(DepthOff),
				SpecOracleParam:  string(DepthStandard),
				"suite-command":  "true",
			}, Options{Autonomous: true, SkipPlanRoast: true})
			if err != nil {
				t.Fatal(err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
			var oraclePrompt string
			for range 80 {
				ins, err := x.Next(runID, "")
				if err != nil {
					t.Fatal(err)
				}
				if len(ins) == 0 {
					continue
				}
				in := ins[0]
				if in.Kind != wf.InstructionAgent {
					continue
				}
				switch {
				case in.State == "Design":
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
					targetFile := "contract.txt"
					if withGoMod {
						targetFile = "contract.go"
					}
					raw, _ := json.Marshal(map[string]any{
						"specPath":       specRel,
						"summary":        "Contract + T1",
						"contractTaskId": "T0",
						"tasks": []map[string]any{
							{"id": "T0", "title": "contract", "goal": "g0", "paths": []string{targetFile}},
							{"id": "T1", "title": "impl", "goal": "g1", "paths": []string{"impl.txt"}, "after": []string{"T0"}},
						},
					})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case in.State == "DesignTrim":
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
				case strings.HasSuffix(in.State, "TaskWorker"):
					tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					var head string
					if withGoMod {
						head = commitReviewFile(t, tw, "contract.go", "package cbuild\ntype Op interface { Apply(int) int }\n", "contract.go")
					} else {
						head = commitReviewFile(t, tw, "contract.txt", "INTERFACE\n", "contract.txt")
					}
					raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "contract"})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case in.State == "SpecOracle":
					oraclePrompt = in.Prompt
				}
				if oraclePrompt != "" {
					break
				}
			}
			if oraclePrompt == "" {
				t.Fatalf("withGoMod=%v: never reached SpecOracle", withGoMod)
			}
			if withGoMod {
				if !strings.Contains(oraclePrompt, "Compile verification: verified") {
					t.Errorf("expected SpecOracle prompt to state verified compile for Go contract:\n%s", oraclePrompt)
				}
			} else {
				if !strings.Contains(oraclePrompt, "Compile verification: not run / skipped") {
					t.Errorf("expected SpecOracle prompt to state skipped compile when no toolchain matched:\n%s", oraclePrompt)
				}
			}
		}
	})

	t.Run("failed_contract_task_with_zero_remaining_tasks_routes_directly_to_assess", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newWave1Engine(t, def, repo)
		slug := "rf-contract-empty"

		runID, err := x.Run(def, map[string]string{
			"goal":           "All tasks depend on T0",
			"slug":           slug,
			"base":           "main",
			"repo":           ".",
			DesignRoastParam: string(DepthOff),
			"suite-command":  "true",
		}, Options{Autonomous: true, SkipPlanRoast: true})
		if err != nil {
			t.Fatal(err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var ended bool
		var endOutcome wf.Outcome
		for range 120 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatal(err)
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
				case wf.InstructionRecovery:
					_ = x.Recover(runID, in.Name, wf.RecoveryGiveUp)
				case wf.InstructionAgent:
					switch {
					case in.State == "Design":
						specRel := "docs/superpowers/specs/" + slug + "/design.md"
						_ = commitReviewFile(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath":       specRel,
							"summary":        "T0 -> T1 -> T2",
							"contractTaskId": "T0",
							"tasks": []map[string]any{
								{"id": "T0", "title": "contract", "goal": "g0", "paths": []string{"c.txt"}},
								{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"a.txt"}, "after": []string{"T0"}},
								{"id": "T2", "title": "t2", "goal": "g2", "paths": []string{"b.txt"}, "after": []string{"T1"}},
							},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case strings.HasSuffix(in.State, "TaskWorker") || strings.HasSuffix(in.State, "TaskRecover"):
						_, _ = x.FailedAs(runID, in.Name, "contract worker blocked", wf.FailBlocked)
					default:
						t.Fatalf("expected direct route to Assess after failed T0 left 0 remaining tasks, but saw agent state %q", in.State)
					}
				}
			}
		}

		if !ended || endOutcome != wf.Partial {
			t.Fatalf("ended=%v outcome=%v, want true / Partial", ended, endOutcome)
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if assess.Ready || len(facts.TaskGraphFailed) != 1 || len(facts.TaskGraphDropped) != 2 {
			t.Errorf("ready=%v failed=%v dropped=%v, want false / 1 failed (T0) / 2 dropped (T1, T2)",
				assess.Ready, facts.TaskGraphFailed, facts.TaskGraphDropped)
		}
	})
}
