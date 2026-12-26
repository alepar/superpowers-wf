package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func newWave1Engine(t *testing.T, def *wf.Def, repo string) (*wf.Engine, string) {
	t.Helper()
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{
		fsx.Runtime(fsx.Config{}),
		shell.Runtime(shell.Config{}),
		git.Runtime(git.Config{}),
	} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		StateRoot: stateDir,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	}).(*wf.Engine)
	return x, stateDir
}

func commitInWorktree(t *testing.T, wt, rel, content, msg string) string {
	t.Helper()
	p := filepath.Join(wt, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, wt, "add", rel)
	testGitCmd(t, wt, "commit", "-q", "-m", msg)
	return testGitCmd(t, wt, "rev-parse", "HEAD")
}

func readWave1Assessment(t *testing.T, stateDir string, runID wf.RunID) (ReadinessFacts, ReadinessAssessment, string) {
	t.Helper()
	recDir := filepath.Join(stateDir, "runs", string(runID), "records")
	rawAssess, err := os.ReadFile(filepath.Join(recDir, AssessmentPath))
	if err != nil {
		t.Fatalf("read assessment.json: %v", err)
	}
	var payload struct {
		Facts      ReadinessFacts      `json:"facts"`
		Assessment ReadinessAssessment `json:"assessment"`
	}
	if err := json.Unmarshal(rawAssess, &payload); err != nil {
		t.Fatalf("unmarshal assessment.json: %v", err)
	}
	rawReport, err := os.ReadFile(filepath.Join(recDir, ReportPath))
	if err != nil {
		t.Fatalf("read report.md: %v", err)
	}
	return payload.Facts, payload.Assessment, string(rawReport)
}

// ---- spw-ci98.1: BaselineSuite, VerifyRecover loop, slow-suite warning ----

func TestWave1BaselineSuiteParamAndValidation(t *testing.T) {
	t.Parallel()

	for _, raw := range []string{"", "off", " off "} {
		on, err := ParseBaselineSuite(raw)
		if err != nil || on {
			t.Errorf("ParseBaselineSuite(%q) = (%v, %v), want (false, nil)", raw, on, err)
		}
	}
	if on, err := ParseBaselineSuite("on"); err != nil || !on {
		t.Errorf("ParseBaselineSuite(\"on\") = (%v, %v), want (true, nil)", on, err)
	}
	if _, err := ParseBaselineSuite("always"); err == nil {
		t.Error("expected ParseBaselineSuite(\"always\") to fail")
	}
	pf := baselineSuitePreflight()
	if ref := pf.Run(wf.PreflightContext{Params: map[string]string{BaselineSuiteParam: "bogus"}}); ref == nil {
		t.Error("expected baselineSuitePreflight to refuse invalid value")
	}
	if ref := pf.Run(wf.PreflightContext{Params: map[string]string{BaselineSuiteParam: "on"}}); ref != nil {
		t.Errorf("unexpected preflight refusal for on: %+v", ref)
	}

	validSHA := strings.Repeat("a", 40)
	if err := validateVerifyRecover(VerifyRecoverOutput{Head: validSHA, TestsPassed: true, Summary: "fixed"}); err != nil {
		t.Errorf("valid VerifyRecoverOutput rejected: %v", err)
	}
	if err := validateVerifyRecover(VerifyRecoverOutput{PreExistingOnly: true, Summary: "matches baseline"}); err != nil {
		t.Errorf("valid preExistingOnly VerifyRecoverOutput rejected: %v", err)
	}
	for _, bad := range []VerifyRecoverOutput{
		{Head: validSHA, TestsPassed: true, Summary: ""},
		{Head: validSHA, TestsPassed: false, Summary: "not green"},
		{Head: "short", TestsPassed: true, Summary: "bad sha"},
		{Head: validSHA, PreExistingOnly: true, Summary: "head must be empty"},
		{TestsPassed: true, PreExistingOnly: true, Summary: "testsPassed must be false"},
	} {
		if err := validateVerifyRecover(bad); err == nil {
			t.Errorf("expected validateVerifyRecover(%+v) to fail", bad)
		}
	}
}

func TestWave1VerifyRecoverFixesRedSuiteAndPreservesReviewedAncestor(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	def := Definition()
	x, stateDir := newWave1Engine(t, def, repo)

	slug := "vr-fix"
	runID, err := x.Run(def, map[string]string{
		"goal":               "Ship app.txt containing FIXED",
		"slug":               slug,
		"base":               "main",
		"repo":               ".",
		DesignRoastParam:     string(DepthOff),
		ProductCritiqueParam: string(DepthOff),
		CodeRoastParam:       string(DepthQuick),
		"suite-command":      `grep -q FIXED app.txt || { echo "FAIL: app.txt missing FIXED token"; exit 1; }`,
	}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
	var (
		recoverVisits int
		recoverPrompt string
		reviewedHead  string
		fixedHead     string
		ended         bool
		endOutcome    wf.Outcome
	)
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
				if err := x.Answer(runID, in.State, "coordinator"); err != nil {
					t.Fatalf("answer %s: %v", in.State, err)
				}
			case wf.InstructionAgent:
				switch {
				case in.State == "Design":
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					_ = os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755)
					_ = os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644)
					testGitCmd(t, intWT, "add", specRel)
					testGitCmd(t, intWT, "commit", "-q", "-m", "add spec")
					out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"write app","goal":"g1","paths":["app.txt"]}]}`)
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit Design: %v", err)
					}
				case in.State == "DesignTrim":
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
						t.Fatalf("submit DesignTrim: %v", err)
					}
				case strings.HasSuffix(in.State, "TaskWorker"):
					wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					// Intentionally omit FIXED so VerifySuite fails first!
					sha := commitInWorktree(t, wt, "app.txt", "BROKEN\n", "task T1")
					out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "wrote app.txt"})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit TaskWorker: %v", err)
					}
				case strings.HasSuffix(in.State, "RoastExplore"):
					reviewedHead = strings.TrimSpace(in.Inputs["HEAD_SHA"])
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
						t.Fatalf("submit RoastExplore: %v", err)
					}
				case strings.HasSuffix(in.State, "RoastScoutRun"):
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"findings":[]}`)}); err != nil {
						t.Fatalf("submit RoastScoutRun: %v", err)
					}
				case in.State == "VerifyRecover":
					recoverVisits++
					recoverPrompt = in.Prompt
					if in.Dispatch.Tier != wf.TierStandard {
						t.Errorf("VerifyRecover tier = %q, want %q", in.Dispatch.Tier, wf.TierStandard)
					}
					// Commit a new commit on top of reviewedHead in integration worktree.
					fixedHead = commitInWorktree(t, intWT, "app.txt", "FIXED\n", "fix final suite failure")
					out, _ := json.Marshal(VerifyRecoverOutput{
						Head:        fixedHead,
						TestsPassed: true,
						Summary:     "Added FIXED token to app.txt and verified suite.",
					})
					if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
						t.Fatalf("submit VerifyRecover: err=%v refusal=%v", err, sub.Refusal)
					}
				default:
					t.Fatalf("unexpected agent instruction %s", in.State)
				}
			}
		}
	}

	if !ended || endOutcome != wf.Success {
		t.Fatalf("ended=%v outcome=%s, want Success", ended, endOutcome)
	}
	if recoverVisits != 1 {
		t.Fatalf("recoverVisits = %d, want 1", recoverVisits)
	}
	if !strings.Contains(recoverPrompt, "FAIL: app.txt missing FIXED token") {
		t.Errorf("VerifyRecover prompt missing captured suite failure output:\n%s", recoverPrompt)
	}

	// Verify suite-receipt.json was persisted with the green re-run measurement at fixedHead.
	recPath := filepath.Join(stateDir, "runs", string(runID), "records", SuiteReceiptFile)
	rawRec, err := os.ReadFile(recPath)
	if err != nil {
		t.Fatalf("missing suite-receipt.json: %v", err)
	}
	rr, err := ParseSuiteReceiptFile(string(rawRec))
	if err != nil || rr.Exit != 0 {
		t.Fatalf("suite-receipt.json RunResult = (%+v, %v), want Exit 0", rr, err)
	}
	meas, err := ParseSuiteReceipt(rr)
	if err != nil || meas.Status != "pass" || meas.Tip != fixedHead {
		t.Errorf("suite-receipt measurement = (%+v, %v), want status=pass tip=%s", meas, err, fixedHead)
	}

	facts, assess, reportMD := readWave1Assessment(t, stateDir, runID)
	if !assess.Ready || !facts.SuiteGreen || !facts.ReviewedAncestor {
		t.Fatalf("Ready=%v SuiteGreen=%v ReviewedAncestor=%v (reasons=%v)",
			assess.Ready, facts.SuiteGreen, facts.ReviewedAncestor, assess.Reasons)
	}
	if facts.ReviewedSHA != reviewedHead || facts.TipSHA != fixedHead || reviewedHead == fixedHead {
		t.Errorf("ReviewedSHA=%s TipSHA=%s, want distinct ancestor %s -> %s",
			facts.ReviewedSHA, facts.TipSHA, reviewedHead, fixedHead)
	}
	if facts.VerifyRecoverVisits != 1 || !strings.Contains(reportMD, "Suite recovery attempts: 1") {
		t.Errorf("VerifyRecoverVisits=%d, reportMD:\n%s", facts.VerifyRecoverVisits, reportMD)
	}
}

func TestWave1VerifySuiteUnavailableAndExhaustedBounds(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, tc := range []struct {
		name              string
		suiteCmd          string
		wantRecoverVisits int
	}{
		{
			name:              "unavailable_exit_127_skips_recover",
			suiteCmd:          "exit 127",
			wantRecoverVisits: 0,
		},
		{
			name:              "persistent_red_caps_at_2_recover_visits",
			suiteCmd:          "echo STILL_RED; exit 1",
			wantRecoverVisits: 2,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			repo := preflightReadyRepo(t, "main")
			def := Definition()
			x, stateDir := newWave1Engine(t, def, repo)
			slug := Slug(tc.name)

			runID, err := x.Run(def, map[string]string{
				"goal":               "Test verify recover bounds",
				"slug":               slug,
				"base":               "main",
				"repo":               ".",
				DesignRoastParam:     string(DepthOff),
				ProductCritiqueParam: string(DepthOff),
				CodeRoastParam:       string(DepthOff),
				"suite-command":      tc.suiteCmd,
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipCodeRoast: true, SkipSpecOracle: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
			recoverVisits := 0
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
						_ = x.Answer(runID, in.State, "coordinator")
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							specRel := "docs/superpowers/specs/" + slug + "/design.md"
							_ = os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755)
							_ = os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644)
							testGitCmd(t, intWT, "add", specRel)
							testGitCmd(t, intWT, "commit", "-q", "-m", "add spec")
							out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"t1","goal":"g1","paths":["app.txt"]}]}`)
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
						case in.State == "DesignTrim":
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
						case strings.HasSuffix(in.State, "TaskWorker"):
							wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
							sha := commitInWorktree(t, wt, "app.txt", "v1\n", "task T1")
							out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "t1"})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
						case in.State == "VerifyRecover":
							recoverVisits++
							sha := commitInWorktree(t, intWT, "app.txt", fmt.Sprintf("attempt-%d\n", recoverVisits), "recover attempt")
							out, _ := json.Marshal(VerifyRecoverOutput{Head: sha, TestsPassed: true, Summary: "attempted fix"})
							_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
						default:
							t.Fatalf("unexpected state %s", in.State)
						}
					}
				}
			}

			if !ended || endOutcome != wf.Partial {
				t.Fatalf("ended=%v outcome=%s, want Partial", ended, endOutcome)
			}
			if recoverVisits != tc.wantRecoverVisits {
				t.Errorf("recoverVisits = %d, want %d", recoverVisits, tc.wantRecoverVisits)
			}
			facts, assess, _ := readWave1Assessment(t, stateDir, runID)
			if assess.Ready || facts.SuiteGreen {
				t.Errorf("expected Ready=false SuiteGreen=false, got Ready=%v SuiteGreen=%v", assess.Ready, facts.SuiteGreen)
			}
			if facts.VerifyRecoverVisits != tc.wantRecoverVisits {
				t.Errorf("Facts.VerifyRecoverVisits = %d, want %d", facts.VerifyRecoverVisits, tc.wantRecoverVisits)
			}
		})
	}
}

func TestWave1BaselineSuiteOptInAndPreExistingOnlyEscape(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD")
	def := Definition()
	x, stateDir := newWave1Engine(t, def, repo)

	slug := "base-red"
	runID, err := x.Run(def, map[string]string{
		"goal":               "Add feature atop broken baseline",
		"slug":               slug,
		"base":               "main",
		"repo":               ".",
		BaselineSuiteParam:   "on",
		DesignRoastParam:     string(DepthOff),
		ProductCritiqueParam: string(DepthOff),
		CodeRoastParam:       string(DepthOff),
		"suite-command":      `echo "PRE_EXISTING_BASELINE_FAILURE: TestLegacyBroken"; exit 1`,
	}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipCodeRoast: true, SkipSpecOracle: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
	var (
		sawRecover      bool
		baselineSummary string
		ended           bool
		endOutcome      wf.Outcome
	)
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
				_ = x.Answer(runID, in.State, "coordinator")
			case wf.InstructionAgent:
				switch {
				case in.State == "Design":
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					_ = os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755)
					_ = os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644)
					testGitCmd(t, intWT, "add", specRel)
					testGitCmd(t, intWT, "commit", "-q", "-m", "add spec")
					out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"t1","goal":"g1","paths":["app.txt"]}]}`)
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
				case in.State == "DesignTrim":
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
				case strings.HasSuffix(in.State, "TaskWorker"):
					wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					sha := commitInWorktree(t, wt, "app.txt", "feature\n", "task T1")
					out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "t1"})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
				case in.State == "VerifyRecover":
					sawRecover = true
					baselineSummary = in.Inputs["BASELINE_SUMMARY"]
					out, _ := json.Marshal(VerifyRecoverOutput{
						PreExistingOnly: true,
						Summary:         "TestLegacyBroken already failed identically in baseline-suite-receipt.json at base commit.",
					})
					if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
						t.Fatalf("submit preExistingOnly VerifyRecover: err=%v refusal=%v", err, sub.Refusal)
					}
				default:
					t.Fatalf("unexpected state %s", in.State)
				}
			}
		}
	}

	if !ended || endOutcome != wf.Partial {
		t.Fatalf("ended=%v outcome=%s, want Partial", ended, endOutcome)
	}
	if !sawRecover {
		t.Fatal("expected VerifyRecover to run once")
	}
	if !strings.Contains(baselineSummary, "PRE_EXISTING_BASELINE_FAILURE") || !strings.Contains(baselineSummary, baseSHA) {
		t.Errorf("BASELINE_SUMMARY missing baseline output or base SHA (%s):\n%s", baseSHA, baselineSummary)
	}

	baseRecPath := filepath.Join(stateDir, "runs", string(runID), "records", BaselineSuiteReceiptFile)
	if _, err := os.Stat(baseRecPath); err != nil {
		t.Fatalf("missing baseline-suite-receipt.json: %v", err)
	}

	facts, assess, reportMD := readWave1Assessment(t, stateDir, runID)
	if facts.BaselineSuiteStatus != "fail" || !facts.SuitePreExistingOnly {
		t.Errorf("BaselineSuiteStatus=%q SuitePreExistingOnly=%v, want fail/true",
			facts.BaselineSuiteStatus, facts.SuitePreExistingOnly)
	}
	if !strings.Contains(strings.Join(assess.Reasons, "; "), "confirmed pre-existing at base") {
		t.Errorf("Reasons missing pre-existing annotation: %v", assess.Reasons)
	}
	if !strings.Contains(reportMD, "Baseline suite: fail") {
		t.Errorf("report.md missing baseline suite status:\n%s", reportMD)
	}
}

func TestWave1SlowSuiteDurationFrictionDoesNotBlockReady(t *testing.T) {
	t.Parallel()

	facts := ReadinessFacts{
		Slug:            "slow-suite",
		Goal:            "goal",
		Branch:          "super-auto/slow-suite",
		BaseBranch:      "main",
		TipSHA:          strings.Repeat("b", 40),
		SuiteGreen:      true,
		SuiteDurationMs: 11 * 60 * 1000,
		SuiteSlow:       true,
		SkipCodeRoast:   true,
		StatusReadable:  true,
	}
	assess := ComputeAssessment(facts)
	if !assess.Ready || assess.Outcome != wf.Success {
		t.Fatalf("slow green suite must stay Ready/Success, got Ready=%v Outcome=%s Reasons=%v",
			assess.Ready, assess.Outcome, assess.Reasons)
	}
	if !slices.ContainsFunc(assess.Friction, func(s string) bool { return strings.Contains(s, "[slow-suite]") && strings.Contains(s, "11m00s") }) {
		t.Errorf("expected [slow-suite] 11m00s warning in Friction, got %v", assess.Friction)
	}
	doc := RenderReport(facts, assess)
	if !strings.Contains(doc.ReportMarkdown, "WARNING: >10m slow suite") {
		t.Errorf("ReportMarkdown missing slow suite warning:\n%s", doc.ReportMarkdown)
	}
}

// ---- spw-ci98.2: TierLight TestDiffAudit 0-token gate + Roast injection ----

func TestWave1TestDiffAuditValidation(t *testing.T) {
	t.Parallel()

	if err := validateTestDiffAudit(TestDiffAuditOutput{
		Clean:    true,
		Summary:  "All test additions verify concrete error paths.",
		Findings: []TestAuditFinding{},
	}); err != nil {
		t.Errorf("valid clean TestDiffAuditOutput rejected: %v", err)
	}
	if err := validateTestDiffAudit(TestDiffAuditOutput{
		Clean:   false,
		Summary: "Found t.Skip and time.Sleep in calc_test.go.",
		Findings: []TestAuditFinding{{
			Kind:     "skipped-test",
			Location: "calc_test.go:14",
			Summary:  "Added unconditional t.Skip() bypassing regression check.",
		}},
	}); err != nil {
		t.Errorf("valid flagged TestDiffAuditOutput rejected: %v", err)
	}
	for _, bad := range []TestDiffAuditOutput{
		{Clean: true, Summary: "", Findings: []TestAuditFinding{}},
		{Clean: true, Summary: "nil slice", Findings: nil},
		{Clean: true, Summary: "contradiction", Findings: []TestAuditFinding{{Kind: "sleep-hack", Location: "a_test.go:1", Summary: "sleep"}}},
		{Clean: false, Summary: "empty findings", Findings: []TestAuditFinding{}},
		{Clean: false, Summary: "bad kind", Findings: []TestAuditFinding{{Kind: "bogus", Location: "a_test.go:1", Summary: "s"}}},
		{Clean: false, Summary: "no loc", Findings: []TestAuditFinding{{Kind: "sleep-hack", Location: "", Summary: "s"}}},
	} {
		if err := validateTestDiffAudit(bad); err == nil {
			t.Errorf("expected validateTestDiffAudit(%+v) to fail", bad)
		}
	}
}

func TestWave1TestDiffAuditZeroTokenSkipAndRoastForwarding(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("skips_at_zero_tokens_when_only_prod_files_changed", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, _ := newWave1Engine(t, def, repo)
		slug := "tda-skip"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Modify prod file only",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			ProductCritiqueParam: string(DepthOff),
			CodeRoastParam:       string(DepthQuick),
			"suite-command":      "true",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		sawAudit := false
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
			for _, in := range ins {
				switch in.Kind {
				case wf.InstructionHumanGate:
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					switch {
					case in.State == "Design":
						specRel := "docs/superpowers/specs/" + slug + "/design.md"
						_ = os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755)
						_ = os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644)
						testGitCmd(t, intWT, "add", specRel)
						testGitCmd(t, intWT, "commit", "-q", "-m", "spec")
						out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"t1","goal":"g1","paths":["prod.go"]}]}`)
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case strings.HasSuffix(in.State, "TaskWorker"):
						wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						sha := commitInWorktree(t, wt, "prod.go", "package app\nfunc Val() int { return 1 }\n", "prod")
						out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "prod"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
					case strings.HasSuffix(in.State, "TestDiffAudit"):
						sawAudit = true
					case strings.HasSuffix(in.State, "RoastExplore"):
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)})
					case strings.HasSuffix(in.State, "RoastScoutRun"):
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"findings":[]}`)})
					}
				}
			}
		}
		if !ended {
			t.Fatal("run did not end")
		}
		if sawAudit {
			t.Error("TestDiffAudit should be skipped at 0 tokens when no test or CI/harness files changed")
		}
	})

	t.Run("runs_tier_light_audit_in_parallel_and_routes_findings_to_fix_tasks", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, _ := newWave1Engine(t, def, repo)
		slug := "tda-flag"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Add feature with tests",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			ProductCritiqueParam: string(DepthOff),
			CodeRoastParam:       string(DepthQuick),
			"suite-command":      "true",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		var (
			auditTier  wf.Tier
			auditFiles string
			auditDiff  string
			fixSummary string
			ended      bool
		)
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
			for _, in := range ins {
				switch in.Kind {
				case wf.InstructionHumanGate:
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					switch {
					case in.State == "Design":
						specRel := "docs/superpowers/specs/" + slug + "/design.md"
						_ = os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755)
						_ = os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644)
						testGitCmd(t, intWT, "add", specRel)
						testGitCmd(t, intWT, "commit", "-q", "-m", "spec")
						out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"t1","goal":"g1","paths":["prod.go","prod_test.go",".github/workflows/ci.yml"]}]}`)
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case strings.HasSuffix(in.State, "TaskWorker") && !strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						_ = os.WriteFile(filepath.Join(wt, "prod.go"), []byte("package app\nfunc SECRET_PROD_BODY() {}\n"), 0o644)
						_ = os.WriteFile(filepath.Join(wt, "prod_test.go"), []byte("package app\nimport \"testing\"\nfunc TestProd(t *testing.T) { t.Skip(\"flaky\") }\n"), 0o644)
						_ = os.MkdirAll(filepath.Join(wt, ".github/workflows"), 0o755)
						_ = os.WriteFile(filepath.Join(wt, ".github/workflows/ci.yml"), []byte("name: ci\n"), 0o644)
						testGitCmd(t, wt, "add", ".")
						testGitCmd(t, wt, "commit", "-q", "-m", "impl + skipped test")
						sha := testGitCmd(t, wt, "rev-parse", "HEAD")
						out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
					case strings.HasSuffix(in.State, "TaskWorker") && strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-"):
						fixSummary = in.Inputs["FINDINGS_SUMMARY"]
						wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						_ = os.WriteFile(filepath.Join(wt, "prod_test.go"), []byte("package app\nimport \"testing\"\nfunc TestProd(t *testing.T) { SECRET_PROD_BODY() }\n"), 0o644)
						testGitCmd(t, wt, "add", "prod_test.go")
						testGitCmd(t, wt, "commit", "-q", "-m", "unskip TestProd")
						sha := testGitCmd(t, wt, "rev-parse", "HEAD")
						out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "removed t.Skip"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: out})
					case strings.HasSuffix(in.State, "TestDiffAudit"):
						auditTier = in.Dispatch.Tier
						auditFiles = in.Inputs["FILES_TEXT"]
						auditDiff = in.Inputs["TEST_DIFF"]
						tp := form.MustParse[form.RepoPath]("prod_test.go")
						out, _ := json.Marshal(TestDiffAuditOutput{
							Clean:   false,
							Summary: "TestProd added unconditional t.Skip.",
							Findings: []TestAuditFinding{{
								Kind:     "skipped-test",
								Location: "prod_test.go:3",
								Paths:    []form.Of[form.RepoPath]{tp},
								Summary:  "TestProd calls t.Skip(\"flaky\") without testing behavior.",
							}},
						})
						if sub, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(sub.Refusal) > 0 {
							t.Fatalf("submit TestDiffAudit: err=%v refusal=%v", err, sub.Refusal)
						}
					case strings.HasSuffix(in.State, "RoastExplore"):
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)})
					case strings.HasSuffix(in.State, "RoastScoutRun"):
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"findings":[]}`)})
					}
				}
			}
		}
		if !ended {
			t.Fatal("run did not end")
		}
		if auditTier != wf.TierLight {
			t.Errorf("TestDiffAudit tier = %q, want %q", auditTier, wf.TierLight)
		}
		if !strings.Contains(auditFiles, "prod_test.go") || !strings.Contains(auditFiles, ".github/workflows/ci.yml") {
			t.Errorf("TestDiffAudit FILES_TEXT = %q, want prod_test.go and .github/workflows/ci.yml", auditFiles)
		}
		if strings.Contains(auditDiff, "SECRET_PROD_BODY") || !strings.Contains(auditDiff, `t.Skip("flaky")`) {
			t.Errorf("TestDiffAudit TEST_DIFF must include test hunk and exclude prod.go:\n%s", auditDiff)
		}
		for _, want := range []string{
			"[TA1]",
			"[TestDiffAudit skipped-test]",
			"prod_test.go:3",
		} {
			if !strings.Contains(fixSummary, want) {
				t.Errorf("FixTasks FINDINGS_SUMMARY missing %q:\n%s", want, fixSummary)
			}
		}
	})
}

// ---- spw-ci98.3: DeterministicAudit 0-token static signals + dormant lane router ----

func TestWave1DeterministicAuditStaticSignals(t *testing.T) {
	t.Parallel()

	runAudit := func(req roastPrebundleReq) deterministicAuditRaw {
		t.Helper()
		cmd := exec.Command("python3", "-c", deterministicAuditPy, "roast-det-audit")
		cmd.Stdin = strings.NewReader(buildRoastPrebundleReqJSON(req))
		var out bytes.Buffer
		cmd.Stdout = &out
		if err := cmd.Run(); err != nil {
			t.Fatalf("deterministicAuditPy failed: %v", err)
		}
		return decodeDeterministicAudit(shell.Result{Exit: 0, Stdout: out.String()}, nil)
	}

	// 1. Fake/synthetic SHAs or design mode exit 0 cleanly with empty output.
	fakeRaw := runAudit(roastPrebundleReq{
		Mode:         ModePR,
		Workdir:      t.TempDir(),
		ReviewBase:   strings.Repeat("0", 40),
		CapturedHead: strings.Repeat("1", 40),
	})
	if full, judge := formatDeterministicAudit(fakeRaw); full != "" || judge != "" {
		t.Fatalf("expected empty output on synthetic repo, got full=%q judge=%q", full, judge)
	}

	// 2. Real git repo with go vet defect, new/unpinned dependencies, Python syntax check, and unwired export.
	repo := preflightReadyRepo(t, "main")
	mustWrite := func(rel, content string) {
		p := filepath.Join(repo, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	mustWrite("go.mod", "module example.com/w1demo\n\ngo 1.24\n")
	mustWrite("package.json", "{\n  \"name\": \"w1demo\",\n  \"dependencies\": {}\n}\n")
	mustWrite("pkg/caller.go", "package pkg\n\nfunc Run() int { return 1 }\n")
	testGitCmd(t, repo, "add", ".")
	testGitCmd(t, repo, "commit", "-q", "-m", "base")
	baseSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	mustWrite("go.mod", "module example.com/w1demo\n\ngo 1.24\n\nrequire github.com/acme/foo v0.0.0-20260101000000-abcdef012345\nreplace github.com/acme/foo => ../local-foo\n")
	mustWrite("package.json", "{\n  \"name\": \"w1demo\",\n  \"dependencies\": {\n    \"left-pad\": \"*\",\n    \"zod\": \"^3.22.0\"\n  }\n}\n")
	mustWrite("pkg/caller.go", "package pkg\n\nimport \"fmt\"\n\nfunc Run() int {\n\tfmt.Printf(\"%d\", \"not-an-int\")\n\treturn WiredHelper()\n}\n")
	mustWrite("pkg/helpers.go", "package pkg\n\nfunc WiredHelper() int { return 42 }\nfunc OrphanUnwiredExport() int { return 99 }\n")
	mustWrite("scripts/bad.py", "def broken(:\n    pass\n")
	testGitCmd(t, repo, "add", ".")
	testGitCmd(t, repo, "commit", "-q", "-m", "head with signals")
	headSHA := testGitCmd(t, repo, "rev-parse", "HEAD")

	raw := runAudit(roastPrebundleReq{
		Mode:           ModePR,
		Workdir:        repo,
		ReviewBase:     baseSHA,
		CapturedHead:   headSHA,
		ReviewExcludes: ReviewExcludes,
	})
	full, judge := formatDeterministicAudit(raw)
	for _, want := range []string{
		"=== Deterministic Static Audit (0-token) ===",
		"go vet: FAIL",
		"python3 -m py_compile: FAIL",
		"github.com/acme/foo v0.0.0-20260101000000-abcdef012345 [pseudo-version]",
		"new replace directive",
		"left-pad@* [unpinned/floating (*)]",
		"zod@^3.22.0 [range-pinned (^3.22.0)]",
		"pkg/helpers.go: OrphanUnwiredExport",
	} {
		if !strings.Contains(full, want) {
			t.Errorf("DeterministicAudit block missing %q:\n%s", want, full)
		}
	}
	if strings.Contains(full, "WiredHelper") {
		t.Errorf("WiredHelper has an external caller in pkg/caller.go and must NOT be flagged unwired:\n%s", full)
	}
	if !strings.Contains(judge, "go vet: FAIL") || !strings.Contains(judge, "python3 -m py_compile: FAIL") {
		t.Errorf("Judge excerpt should include static tool failures:\n%s", judge)
	}
}

func TestWave1DormantRoastLanesRouterAndSmartBundling(t *testing.T) {
	t.Parallel()

	namesOf := func(specs []RoastLaneSpec) []string {
		out := make([]string, len(specs))
		for i, s := range specs {
			out[i] = s.Name
		}
		return out
	}

	// 1. Plain Go production file -> exact 5 baseline bundles, single-lens testing.
	prodOnly := bundlePRScoutLanes(selectPRLanes(1, nil, []string{"pkg/service.go"}))
	wantBase := []string{"correctness-premortem", "concurrency-perf", "security-formats", "design-guarantees", "testing"}
	if !slices.Equal(namesOf(prodOnly), wantBase) {
		t.Fatalf("prod-only scouts = %v, want %v", namesOf(prodOnly), wantBase)
	}
	if strings.Contains(prodOnly[4].Checklist, "test-causality-lifecycle") {
		t.Errorf("prod-only testing scout should not expand dormant test sub-lanes")
	}

	// 2. Test file touched -> STILL 5 scouts (0 extra TierStrong spawns!), testing bundle folds in causality + suite-cost!
	withTests := bundlePRScoutLanes(selectPRLanes(1, nil, []string{"pkg/service.go", "pkg/service_test.go"}))
	if !slices.Equal(namesOf(withTests), wantBase) {
		t.Fatalf("test-change scouts = %v, want %v (0 extra scout spawns)", namesOf(withTests), wantBase)
	}
	for _, want := range []string{"### testing", "### test-causality-lifecycle", "### test-suite-cost"} {
		if !strings.Contains(withTests[4].Checklist, want) {
			t.Errorf("expanded testing bundle missing %q:\n%s", want, withTests[4].Checklist)
		}
	}

	// 3. Manifest, migration, and API contract files wake their dedicated dormant scouts.
	allTriggered := bundlePRScoutLanes(selectPRLanes(1, nil, []string{
		"go.mod",
		"db/migrations/001_users.sql",
		"api/v1/users.proto",
		"pkg/service_test.go",
	}))
	gotAll := namesOf(allTriggered)
	for _, wantDormant := range []string{"data-migrations", "api-contract", "dependency"} {
		if !slices.Contains(gotAll, wantDormant) {
			t.Errorf("expected dormant lane %q to wake, got %v", wantDormant, gotAll)
		}
	}

	// 4. Round 2 narrowing preserves priorFindingLanes for woken dormant lanes.
	r2 := bundlePRScoutLanes(selectPRLanes(2, []string{"dependency", "testing"}, []string{"go.mod", "pkg/service_test.go"}))
	gotR2 := namesOf(r2)
	for _, want := range []string{"regression", "dependency", "correctness", "concurrency-async", "testing"} {
		if !slices.Contains(gotR2, want) {
			t.Errorf("round 2 narrowed lanes missing %q: %v", want, gotR2)
		}
	}
}

// ---- spw-ci98.4: Forward RequirementChecklist, trim check, critique & report ----

func TestWave1RequirementChecklistValidationTrimForwardingAndReport(t *testing.T) {
	t.Parallel()
	isolate(t)

	sp := form.MustParse[form.RepoPath]("docs/spec.md")
	pA := form.MustParse[form.RepoPath]("app.go")
	baseTask := []TaskSpec{{ID: "T1", Title: "core", Goal: "g", Paths: []form.Of[form.RepoPath]{pA}}}

	// 1. checkDesignPlan rejects blank text, bad/duplicate IDs, and >40 items.
	for _, badReqs := range [][]RequirementItem{
		{{ID: "R1", Text: "Valid item"}, {ID: "R2", Text: "   "}},
		{{ID: "R1", Text: "First"}, {ID: "R1", Text: "Duplicate ID"}},
		{{ID: "REQ-1", Text: "Malformed ID"}},
		{{ID: "R0", Text: "Zero ID"}},
		{{ID: "", Text: "Missing ID"}},
	} {
		if err := checkDesignPlan(DesignPlan{
			SpecPath:             &sp,
			Summary:              "s",
			RequirementChecklist: badReqs,
			Tasks:                baseTask,
		}); err == nil {
			t.Errorf("expected checkDesignPlan to reject bad requirementChecklist %+v", badReqs)
		}
	}
	tooMany := make([]RequirementItem, 41)
	for i := range tooMany {
		tooMany[i] = RequirementItem{ID: fmt.Sprintf("R%d", i+1), Text: fmt.Sprintf("Req %d", i+1)}
	}
	if err := checkDesignPlan(DesignPlan{
		SpecPath:             &sp,
		Summary:              "s",
		RequirementChecklist: tooMany,
		Tasks:                baseTask,
	}); err == nil {
		t.Error("expected checkDesignPlan to reject >40 requirementChecklist entries")
	}

	// 2. renderDesignGateBrief includes ## Requirements with R1..RN IDs.
	brief := renderDesignGateBrief(DesignPlan{
		SpecPath: &sp,
		Summary:  "summary",
		RequirementChecklist: []RequirementItem{
			{ID: "R1", Text: "Support JSON output"},
			{ID: "R2", Text: "Exit 2 on bad args"},
		},
		Tasks: baseTask,
	}, ".worktrees/super-auto/demo", 1)
	if !strings.Contains(brief, "## Requirements\n\n- R1: Support JSON output\n- R2: Exit 2 on bad args\n") {
		t.Errorf("renderDesignGateBrief missing ## Requirements:\n%s", brief)
	}

	// 2b. Dropping R1 does NOT shift R2's verification badges in RenderReport.
	nonShiftFacts := baseGreenFacts()
	nonShiftFacts.ProductCritiqueRan = true
	nonShiftFacts.ProductCritiquePassed = true
	nonShiftFacts.RequirementChecklist = []RequirementItem{
		{ID: "R2", Text: "Clarified second requirement"},
		{ID: "R3", Text: "Third requirement"},
	}
	nonShiftFacts.DroppedRequirements = []RequirementItem{{ID: "R1", Text: "Removed first requirement"}}
	nonShiftFacts.OracleVerifiedRequirements = []string{"R2"}
	nonShiftFacts.ScenarioVerifiedRequirements = []string{"R3"}
	nonShiftDoc := RenderReport(nonShiftFacts, ComputeAssessment(nonShiftFacts))
	for _, wantLine := range []string{
		"- [critique-checked, oracle-verified] R2: Clarified second requirement",
		"- [critique-checked, scenario-verified] R3: Third requirement",
		"- R1: Removed first requirement",
	} {
		if !strings.Contains(nonShiftDoc.ReportMarkdown, wantLine) {
			t.Errorf("RenderReport shifted or missed ID-keyed requirement badge %q:\n%s", wantLine, nonShiftDoc.ReportMarkdown)
		}
	}

	// 3. designTrimCheck rejects silent requirement ID drop, accepts rewording Text with same ID (0 disagreements!), and accepts drop noted in Disagreements.
	type (
		Prep struct{}
		Trim struct{}
		Done struct{}
	)
	d := wf.New("trim-req-test")
	priorPlan := DesignPlan{
		SpecPath: &sp,
		Summary:  "prior",
		RequirementChecklist: []RequirementItem{
			{ID: "R1", Text: "Support JSON output"},
			{ID: "R2", Text: "Support YAML output"},
			{ID: "R3", Text: "Speculative XML output"},
		},
		Tasks: baseTask,
	}
	prep := wf.NewCompute[Prep](d, func(wf.Ctx) (designTrimPrepOut, error) {
		return buildDesignTrimPrep(priorPlan, false, 0, 1), nil
	})
	trim := wf.NewAgent[Trim, DesignTrimResult](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.NoMCP())
	done := wf.NewTerminal[Done](d, wf.Success)
	prep.ThenTo(trim, "ready")
	trim.Spec(
		wf.PromptText("trim"),
		wf.Attempts(3, trim.To(done, "exhausted")),
		designTrimCheck(prep),
	)
	trim.ThenTo(done, "ok")

	w := wftest.NewWorld()
	wftest.Set(w, observeDesignTrimSpec(), shell.Result{Exit: 0, Stdout: "absent"})
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	stateDir := filepath.Join(t.TempDir(), "trim-state")
	eng := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Harness:   "claude",
		Workspace: t.TempDir(),
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	}).(*wf.Engine)
	runID, err := eng.Run(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	ins, err := eng.Next(runID, "")
	if err != nil || len(ins) != 1 {
		t.Fatalf("Next: %v %+v", err, ins)
	}

	// Rewording R2.Text while keeping R1, R2, R3 produces 0 dropped items!
	reworded := []RequirementItem{
		{ID: "R1", Text: "Support JSON output"},
		{ID: "R2", Text: "Support strict YAML 1.2 output on --format=yaml"},
		{ID: "R3", Text: "Speculative XML output"},
	}
	if diff := diffRequirementChecklist(priorPlan.RequirementChecklist, reworded); len(diff) != 0 {
		t.Fatalf("rewording R2.Text produced non-empty diff: %+v", diff)
	}

	droppedPlan := priorPlan
	droppedPlan.RequirementChecklist = []RequirementItem{
		{ID: "R1", Text: "Support JSON output"},
		{ID: "R2", Text: "Support strict YAML 1.2 output"},
	}
	decs := []DesignTrimDecision{{Item: "T1", Requirement: "Goal", Action: "kept", Reason: "needed"}}

	// Silent drop without Disagreements -> MUST refuse!
	silentRaw, _ := json.Marshal(DesignTrimResult{Plan: droppedPlan, Decisions: decs})
	sub, err := eng.Submit(runID, wf.Submission{Token: ins[0].Token, Output: silentRaw})
	if err != nil {
		t.Fatal(err)
	}
	if len(sub.Refusal) == 0 || !strings.Contains(strings.Join(sub.Refusal, " "), "R3: Speculative XML output") {
		t.Fatalf("expected silent requirement drop refusal naming dropped item, got %v", sub.Refusal)
	}

	// Re-fetch retry prompt and submit with explicit Disagreements note (plus reworded R2!) -> MUST accept!
	ins2, err := eng.Next(runID, "")
	if err != nil || len(ins2) != 1 {
		t.Fatalf("Next retry: %v %+v", err, ins2)
	}
	notedRaw, _ := json.Marshal(DesignTrimResult{
		Plan:          droppedPlan,
		Decisions:     decs,
		Disagreements: []string{"Dropped R3 'Speculative XML output': not requested in GOAL or NFRs."},
	})
	sub2, err := eng.Submit(runID, wf.Submission{Token: ins2[0].Token, Output: notedRaw})
	if err != nil || len(sub2.Refusal) > 0 {
		t.Fatalf("expected noted requirement drop to be accepted, err=%v refusal=%v", err, sub2.Refusal)
	}

	// Also verify a fresh run where DesignTrim ONLY rewords R2.Text with zero Disagreements -> accepted immediately!
	runIDReword, err := eng.Run(d, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	insReword, err := eng.Next(runIDReword, "")
	if err != nil || len(insReword) != 1 {
		t.Fatalf("Next reword run: %v %+v", err, insReword)
	}
	rewordPlan := priorPlan
	rewordPlan.RequirementChecklist = reworded
	rewordRaw, _ := json.Marshal(DesignTrimResult{Plan: rewordPlan, Decisions: decs})
	subReword, err := eng.Submit(runIDReword, wf.Submission{Token: insReword[0].Token, Output: rewordRaw})
	if err != nil || len(subReword.Refusal) > 0 {
		t.Fatalf("expected reworded requirement Text with preserved ID and zero disagreements to be accepted, err=%v refusal=%v", err, subReword.Refusal)
	}

	// 4. Full offline Definition() run verifying forwarding to ProductCritique (TierStrong) and Assess report rendering.
	repo := preflightReadyRepo(t, "main")
	fullDef := Definition()
	x, fullState := newWave1Engine(t, fullDef, repo)
	slug := "req-e2e"

	fRunID, err := x.Run(fullDef, map[string]string{
		"goal":               "Build CLI supporting JSON output and remote webhook sync",
		"slug":               slug,
		"base":               "main",
		"repo":               ".",
		DesignRoastParam:     string(DepthOff),
		CodeRoastParam:       string(DepthOff),
		ProductCritiqueParam: string(DepthQuick),
		"suite-command":      "true",
	}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipSpecOracle: true})
	if err != nil {
		t.Fatalf("run fullDef: %v", err)
	}

	intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
	var (
		critChecklistInput string
		critPrompt         string
		ended              bool
		endOutcome         wf.Outcome
	)
	for range 200 {
		stepIns, err := x.Next(fRunID, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(stepIns) == 0 {
			continue
		}
		if stepIns[0].Kind == wf.InstructionEnded {
			ended = true
			endOutcome = stepIns[0].Outcome
			break
		}
		for _, in := range stepIns {
			switch in.Kind {
			case wf.InstructionHumanGate:
				_ = x.Answer(fRunID, in.State, "coordinator")
			case wf.InstructionAgent:
				switch {
				case in.State == "Design":
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					_ = os.MkdirAll(filepath.Dir(filepath.Join(intWT, specRel)), 0o755)
					_ = os.WriteFile(filepath.Join(intWT, specRel), []byte("# Spec\n"), 0o644)
					testGitCmd(t, intWT, "add", specRel)
					testGitCmd(t, intWT, "commit", "-q", "-m", "spec")
					out := json.RawMessage(`{
						"specPath":"` + specRel + `",
						"summary":"CLI with JSON and webhook sync",
						"requirementChecklist":[
							{"id":"R1","text":"CLI prints JSON output"},
							{"id":"R2","text":"Webhook sync posts payload to external HTTPS endpoint"},
							{"id":"R3","text":"Speculative CSV export"}
						],
						"tasks":[{"id":"T1","title":"cli","goal":"g1","paths":["app.txt"]}]
					}`)
					_, _ = x.Submit(fRunID, wf.Submission{Token: in.Token, Output: out})
				case in.State == "DesignTrim":
					specRel := "docs/superpowers/specs/" + slug + "/design.md"
					out := json.RawMessage(`{
						"plan":{
							"specPath":"` + specRel + `",
							"summary":"CLI with JSON and webhook sync",
							"requirementChecklist":[
								{"id":"R1","text":"CLI prints valid JSON output on --format=json"},
								{"id":"R2","text":"Webhook sync posts payload to external HTTPS endpoint"}
							],
							"tasks":[{"id":"T1","title":"cli","goal":"g1","paths":["app.txt"]}]
						},
						"decisions":[{"item":"T1","requirement":"Goal","action":"kept","reason":"core CLI"}],
						"disagreements":["Excluded R3 'Speculative CSV export': unrequested in GOAL."]
					}`)
					if s, err := x.Submit(fRunID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(s.Refusal) > 0 {
						t.Fatalf("submit DesignTrim: err=%v refusal=%v", err, s.Refusal)
					}
				case strings.HasSuffix(in.State, "TaskWorker"):
					wt := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
					sha := commitInWorktree(t, wt, "app.txt", "json-ok\n", "task T1")
					out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
					_, _ = x.Submit(fRunID, wf.Submission{Token: in.Token, Output: out})
				case strings.HasSuffix(in.State, "ProductCritique"):
					critChecklistInput = in.Inputs["REQUIREMENT_CHECKLIST"]
					critPrompt = in.Prompt
					out, _ := json.Marshal(ProductCritiqueOutput{
						Verdict: "pass",
						Summary: "Exercised CLI --format=json end-to-end and verified output; external HTTPS webhook unreachable in offline sandbox.",
						Defects: []ProductDefect{},
						UnverifiedRequirements: []string{
							"R2",
						},
					})
					if s, err := x.Submit(fRunID, wf.Submission{Token: in.Token, Output: out}); err != nil || len(s.Refusal) > 0 {
						t.Fatalf("submit ProductCritique: err=%v refusal=%v", err, s.Refusal)
					}
				default:
					t.Fatalf("unexpected state %s", in.State)
				}
			}
		}
	}

	if !ended || endOutcome != wf.Success {
		t.Fatalf("ended=%v outcome=%s, want Success", ended, endOutcome)
	}
	wantChecklist := "R1: CLI prints valid JSON output on --format=json\nR2: Webhook sync posts payload to external HTTPS endpoint"
	if critChecklistInput != wantChecklist || !strings.Contains(critPrompt, "### Requirement checklist") || !strings.Contains(critPrompt, wantChecklist) {
		t.Errorf("ProductCritique (TierStrong) did not receive expected REQUIREMENT_CHECKLIST:\ninput=%q\nprompt=%s", critChecklistInput, critPrompt)
	}

	facts, assess, reportMD := readWave1Assessment(t, fullState, fRunID)
	if !assess.Ready || assess.DroppedRequirementCount != 1 || assess.UnverifiedRequirementCount != 1 {
		t.Errorf("Assessment = %+v, want Ready=true Dropped=1 Unverified=1", assess)
	}
	wantDropped := []RequirementItem{{ID: "R3", Text: "Speculative CSV export"}}
	if !slices.Equal(facts.DroppedRequirements, wantDropped) {
		t.Errorf("DroppedRequirements = %+v, want %+v", facts.DroppedRequirements, wantDropped)
	}
	for _, want := range []string{
		"## Requirements",
		"- [critique-checked] R1: CLI prints valid JSON output on --format=json",
		"- [unverified] R2: Webhook sync posts payload to external HTTPS endpoint",
		"### Dropped during design trim/refinement",
		"- R3: Speculative CSV export",
		"### Unverified requirements",
	} {
		if !strings.Contains(reportMD, want) {
			t.Errorf("report.md missing %q:\n%s", want, reportMD)
		}
	}
}
