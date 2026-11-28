package superauto

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func greenSuite() SuiteGreen { return SuiteGreen{Pass: true, After: "t", Current: "t"} }

func blockingReview() FinalReview {
	r := cleanReview()
	r.Findings = []ReviewFinding{{Severity: SeverityBlocking, Path: repoPath("a.go"), Title: "broken seam", Detail: "d"}}
	return r
}

func reasons(r FinalReview) string { return strings.Join(r.ReadyReasons, "; ") }

// One test per ReadinessFacts field: each fact is filled from its producer's
// receipt, and breaking only that receipt flips ready.
func TestComputeReadinessFillsEveryFact(t *testing.T) {
	t.Parallel()
	base := ReadinessSources{Review: cleanReview(), Suite: greenSuite(), Collection: `{"complete":true,"missing":[]}`, ScopeRounds: "[]", FinishFollows: true}
	if got := ComputeReadiness(base); !got.Ready || got.Acceptance.State != AcceptancePending {
		t.Fatalf("all gates green: ready=%v acceptance=%q reasons=%q", got.Ready, got.Acceptance.State, reasons(got))
	}
	t.Run("suite", func(t *testing.T) {
		s := base
		s.Suite = SuiteGreenFrom(SuiteEvidence{Measurement: &SuiteMeasurement{Status: "fail", Exit: 1}})
		if got := ComputeReadiness(s); got.Ready || !strings.Contains(reasons(got), "suite is not green") {
			t.Errorf("red suite: ready=%v %q", got.Ready, reasons(got))
		}
	})
	t.Run("collection", func(t *testing.T) {
		for _, text := range []string{"", `{"complete":false,"missing":["beta: no valid state"]}`} {
			s := base
			s.Collection = text
			if got := ComputeReadiness(s); got.Ready || !strings.Contains(reasons(got), "collection") {
				t.Errorf("collection %q: ready=%v %q", text, got.Ready, reasons(got))
			}
		}
		s := base
		s.Collection, s.NoCollection = "", true
		if !ComputeReadiness(s).Ready {
			t.Error("a run with no collection step is complete by construction")
		}
	})
	t.Run("scope gate", func(t *testing.T) {
		s := base
		s.Review = blockingReview()
		s.Review = cleanReview()
		s.ScopeRounds = `[{"round":1,"dispositions":[{"key":"[Blocking] a.go:1","disposition":"in-scope"}]}]`
		s.LatestRoast = roastJSONOf(t, roastResult("Blocking", nil, roastFinding("Blocking", "a.go:1")))
		if got := ComputeReadiness(s); got.Ready || !strings.Contains(reasons(got), "scope gate scope-dispositions unmet") {
			t.Errorf("still-confirmed in-scope key: ready=%v %q", got.Ready, reasons(got))
		}
		s.LatestRoast = roastJSONOf(t, roastResult("clean", []string{"converged"}))
		if got := ComputeReadiness(s); !got.Ready {
			t.Errorf("no-longer-confirmed in-scope key: %q", reasons(got))
		}
		s.LatestRoast = ""
		if got := ComputeReadiness(s); got.Ready {
			t.Error("a missing latest roast result must not clear an in-scope key")
		}
		// The reporter's fallback result confirms nothing because the reporter
		// failed, not because the findings are gone: it cannot clear a key.
		degraded := roastResult("clean", []string{"converged", RoastDegradedQualifier})
		s.LatestRoast = roastJSONOf(t, degraded)
		if got := ComputeReadiness(s); got.Ready || !strings.Contains(reasons(got), "degraded") {
			t.Errorf("a degraded latest roast cleared an in-scope key: ready=%v %q", got.Ready, reasons(got))
		}
		// A roast that exited degraded closes the gate even when the result
		// read is an older round's clean one, or none at all.
		for _, latest := range []string{roastJSONOf(t, roastResult("clean", []string{"converged"})), ""} {
			d := s
			d.LatestRoast, d.RoastDegraded, d.ScopeRounds = latest, true, "[]"
			if got := ComputeReadiness(d); got.Ready || !strings.Contains(reasons(got), "degraded") {
				t.Errorf("a degraded roast exit over %q is ready: %q", latest, reasons(got))
			}
		}
		// A real reporter's clean result stays readable, whatever its seat
		// agreement line says.
		clean := roastResult("clean", []string{"converged"})
		clean.SeatAgreement = "unavailable"
		s.LatestRoast = roastJSONOf(t, clean)
		if got := ComputeReadiness(s); !got.Ready {
			t.Errorf("a converged zero-key roast blocked: %q", reasons(got))
		}
	})
	t.Run("deferrals", func(t *testing.T) {
		s := base
		s.Review = blockingReview()
		if got := ComputeReadiness(s); got.Ready || !strings.Contains(reasons(got), "Blocking finding unresolved") {
			t.Errorf("unrecorded deferral: ready=%v %q", got.Ready, reasons(got))
		}
		s.Deferrals = `[{"key":"a.go::broken seam","issue":"spw-9"}]`
		if got := ComputeReadiness(s); !got.Ready {
			t.Errorf("deferral with an issue: %q", reasons(got))
		}
	})
}

// The suite fact is the latest receipt's measurement against the identity
// observed now: green only when it passed and its after identity is current.
func TestSuiteGreenFromTreeIdentity(t *testing.T) {
	t.Parallel()
	old, now := testIdentity("old"), testIdentity("new")
	m := &SuiteMeasurement{Status: "pass", Exit: 0, Before: old, After: old}
	stale := SuiteEvidence{Measurement: m, Current: now}
	if got := ComputeReadiness(ReadinessSources{Review: cleanReview(), Suite: SuiteGreenFrom(stale), NoCollection: true}); got.Ready {
		t.Error("suite measured at old, tree now new: ready")
	}
	if g := SuiteGreenFrom(stale); g.Pass || g.After != "old" || g.Current != "new" {
		t.Errorf("stale receipt: %+v", g)
	}
	current := SuiteEvidence{Measurement: m, Current: old}
	if g := SuiteGreenFrom(current); !g.Pass || g.After != g.Current {
		t.Errorf("receipt at the current identity: %+v", g)
	}
	if got := ComputeReadiness(ReadinessSources{Review: cleanReview(), Suite: SuiteGreenFrom(current), NoCollection: true}); !got.Ready {
		t.Errorf("green at the current identity: %q", reasons(got))
	}
	if g := SuiteGreenFrom(SuiteEvidence{Error: "suite receipt unavailable", Current: old}); g.Pass {
		t.Error("no receipt: green")
	}
}

// With no measurement file anywhere, the Readiness suite fact is driven by a
// receipt as the observations return it, including after resume: the same
// observations read back the same receipt.
func TestSuiteGreenFromReceiptObservation(t *testing.T) {
	t.Parallel()
	id := testIdentity("abc")
	receipt := receiptOf(t, "ok\n"+measurementLine(t, SuiteMeasurement{Before: id, After: id, Command: "t", Status: "pass", Tip: "abc", DurationMs: 5}))
	for _, phase := range []string{"first run", "after resume"} {
		if g := SuiteGreenFrom(NewSuiteEvidence(receipt, identityResult(t, id))); !g.Pass || g.After != "abc" {
			t.Errorf("%s: %+v, want green at abc", phase, g)
		}
	}
	if g := SuiteGreenFrom(NewSuiteEvidence(receipt, identityResult(t, testIdentity("abd")))); g.Pass {
		t.Errorf("a commit after the receipt left the suite green: %+v", g)
	}
}

// Nothing the agent says reaches ready: its ready, reasons, acceptance and a
// "ready" in its notes are overwritten or ignored.
func TestAgentVerdictNeverReachesReady(t *testing.T) {
	t.Parallel()
	r := blockingReview()
	r.Ready, r.ReadyReasons, r.Notes = true, []string{}, "ready"
	r.Acceptance = ReviewAcceptance{State: "accepted", Reason: "agent says so"}
	got := ComputeReadiness(ReadinessSources{Review: r, Suite: greenSuite(), Collection: `{"complete":true}`, FinishFollows: true})
	if got.Ready || got.Acceptance.State != AcceptancePending {
		t.Errorf("agent verdict leaked: ready=%v acceptance=%q", got.Ready, got.Acceptance.State)
	}
}

func TestExcludedFindingsDroppedBeforeReadiness(t *testing.T) {
	t.Parallel()
	r := cleanReview()
	r.Findings = []ReviewFinding{
		{Severity: SeverityBlocking, Path: repoPath("docs/superpowers/runs/demo/report.md"), Title: "run record", Detail: "d"},
		{Severity: SeverityBlocking, Path: repoPath("evidence/x/log.txt"), Title: "evidence", Detail: "d"},
		{Severity: SeverityNit, Path: repoPath("a.go"), Title: "kept", Detail: "d"},
	}
	got := ComputeReadiness(ReadinessSources{Review: r, Suite: greenSuite(), NoCollection: true})
	if !got.Ready || len(got.Findings) != 1 || got.Findings[0].Path.String() != "a.go" {
		t.Errorf("excluded findings: ready=%v findings=%+v reasons=%q", got.Ready, got.Findings, reasons(got))
	}
	if md := renderFinalReview(got); strings.Contains(md, "run record") || strings.Contains(md, "evidence/x") {
		t.Errorf("excluded finding rendered:\n%s", md)
	}
}

// The real collection receipt of a manifest cluster with no state (written by
// report-status --collect --receipt, pinned in tests/super-auto/test-scripts.sh)
// makes the run not ready, with a reason that names the cluster.
func TestManifestClusterWithoutStateIsNotReady(t *testing.T) {
	t.Parallel()
	receipt := `{"complete":false,"missing":["beta: no valid state (dispatched or skipped required; skip is never inferred from absence)"]}`
	got := ComputeReadiness(ReadinessSources{Review: cleanReview(), Suite: greenSuite(), Collection: receipt, FinishFollows: true})
	if got.Ready || !strings.Contains(reasons(got), "beta: no valid state") {
		t.Errorf("ready=%v reasons=%q, want a reason naming cluster beta", got.Ready, reasons(got))
	}
}

func roastJSONOf(t *testing.T, r RoastReportResult) string {
	t.Helper()
	b, err := json.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The roast fix loop files fix beads and records no deferral: a real round's
// scope record, run through Readiness, is judged by roast key against the
// latest roast, and final-review-deferrals.json is untouched.
func TestFixLoopRoundFeedsReadinessWithoutDeferral(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "",
		bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	r.verdictClean(topReport2)
	steps := append([]wftest.Step{
		designDone(), codeDrained(),
		roastRound(NotConverged, 1, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()),
		r.scopeStep(),
		wftest.SubmitAt("fakeCodeRun", drainedCodeResult()),
		roastRound(Converged, 0, topReport2),
	}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	for _, e := range wftest.Applied(r.world) {
		if a := argvString(e); strings.Contains(a, "final-review-deferrals.json") {
			t.Errorf("the fix loop wrote a deferral record: %s", a)
		}
	}
	record := appliedStdin(t, r.world, "scopeFilter-round-1.json")
	if !strings.Contains(record, `"key":"[Blocking] a.go:1"`) {
		t.Fatalf("scope record %q, want the roast key", record)
	}
	var rec struct {
		Round    int                                 `json:"round"`
		Findings []struct{ Key, Disposition string } `json:"findings"`
	}
	if err := json.Unmarshal([]byte(record), &rec); err != nil {
		t.Fatal(err)
	}
	rounds := []ScopeRound{{Round: rec.Round}}
	for _, f := range rec.Findings {
		rounds[0].Dispositions = append(rounds[0].Dispositions, ScopeDisposition{Key: f.Key, Disposition: f.Disposition})
	}
	scopeJSON, _ := json.Marshal(rounds)
	src := ReadinessSources{Review: cleanReview(), Suite: greenSuite(), Collection: `{"complete":true,"missing":[]}`,
		ScopeRounds: string(scopeJSON), FinishFollows: true,
		LatestRoast: roastJSONOf(t, roastResult("Blocking", nil, roastFinding("Blocking", "a.go:1")))}
	if got := ComputeReadiness(src); got.Ready {
		t.Errorf("round 1 roast still confirms the in-scope key: ready=%v", got.Ready)
	}
	src.LatestRoast = roastJSONOf(t, roastResult("clean", []string{"converged"}))
	if got := ComputeReadiness(src); !got.Ready {
		t.Errorf("round 2 roast is clean: %q", reasons(got))
	}
}

// A deferral is keyed FindingKey(path, title) of the review finding, nothing else.
func TestDeferralIsKeyedByFindingKey(t *testing.T) {
	t.Parallel()
	review := blockingReview()
	s := ReadinessSources{Review: review, Suite: greenSuite(), Collection: `{"complete":true,"missing":[]}`, ScopeRounds: "[]", FinishFollows: true}
	s.Deferrals = `[{"key":"[Blocking] a.go","issue":"spw-9"}]`
	if got := ComputeReadiness(s); got.Ready {
		t.Error("a roast-keyed deferral must not defer a review finding")
	}
	s.Deferrals = `[{"key":"` + FindingKey(repoPath("a.go"), "broken seam") + `","issue":"spw-9"}]`
	if got := ComputeReadiness(s); !got.Ready {
		t.Errorf("FindingKey deferral: %q", reasons(got))
	}
}

func appliedStdin(t *testing.T, w *wftest.World, marker string) string {
	t.Helper()
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "shell" && strings.Contains(argvString(e), marker) {
			s, _ := e.Args["stdin"].(string)
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	return ""
}

// The scripted autonomous run with every gate green ends with the computed
// review ready:true and acceptance pending, recorded at ReadinessPath, and the
// finish menu still asks the human.
func TestScriptedRunComputesReadyAndAcceptancePending(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var got FinalReview
	text := appliedStdin(t, r.world, "final-readiness")
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("readiness record %q: %v", text, err)
	}
	if !got.Ready || got.Acceptance.State != AcceptancePending {
		t.Errorf("readiness %+v, want ready with acceptance pending (reasons %q)", got, reasons(got))
	}
	assertRouteOrderIn(t, tr.Route(), "", "ReportInputs", "ReportRender", "Finish", "Done")
	if !routeHas(tr, "Menu") {
		t.Errorf("finish menu never offered human acceptance: %v", tr.Route())
	}
}

func TestScriptedRunKeepsUnmetCoverageInReadiness(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", reviewCoverageReadScript, "review-coverage", "/records/"+reviewCoverageDir)),
		shell.Result{Stdout: `[{"id":"B2","status":"unmet","source":"amend-code-2.json","condition":"Windows TTY","behavior":"synchronous cancellation"}]` + "\n"})
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true},
		append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	got := finalReadiness(t, r, tr)
	if got.Ready || !strings.Contains(reasons(got), "coverage B2 unmet (amend-code-2.json, Windows TTY)") || len(got.Findings) != 0 {
		t.Fatalf("readiness = %+v, want an unmet baseline with no duplicate finding", got)
	}
}

func TestScriptedRunKeepsClosedTaskDecisionInReadiness(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	setTaskCoverageNotes(r.world, "E1", taskCoverageFixtureResult(t))
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true},
		append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	got := finalReadiness(t, r, tr)
	if got.Ready || !strings.Contains(reasons(got), "coverage B2 unmet (task spw-15 coverage-decision note, Windows TTY)") ||
		strings.Contains(reasons(got), "foreign-task") {
		t.Fatalf("readiness = %+v, want the closed task's known unmet disposition", got)
	}
}

func TestScriptedRunIgnoresClosedTaskDecisionFromForeignParent(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	foreign := taskCoverageFixture()
	foreign.Parent = "OTHER"
	foreign.Labels = []string{"sp:E1"}
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{foreign})
	setTaskCoverageNotes(r.world, "E1", readTaskCoverageThroughTracker(t, foreign))
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true},
		append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	if got := finalReadiness(t, r, tr); !got.Ready {
		t.Fatalf("foreign task blocked readiness: %s", reasons(got))
	}
}

func TestScriptedRunIsNotReadyWhenTaskAncestryIsUnreadable(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	task := taskCoverageFixture()
	task.Parent = "UNAVAILABLE"
	task.Labels = []string{"sp:E1"}
	probe := readTaskCoverageThroughTracker(t, task)
	setTaskCoverageNotes(r.world, "E1", probe)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true},
		append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	got := finalReadiness(t, r, tr)
	if probe.Exit == 0 || got.Ready || !strings.Contains(reasons(got), "tracker unavailable") {
		t.Fatalf("tracker probe = %+v, readiness = %+v, want an unreadable ancestry reason", probe, got)
	}
}

// A blocking finding in the typed review makes the run not ready, whatever the
// agent's notes claim.
func TestScriptedRunWithBlockingFindingIsNotReady(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	code := drainedCodeResult()
	review := blockingReview()
	review.Notes = "ready"
	code.ReviewResult = &review
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), wftest.SubmitAt("fakeCodeRun", code)}, reportSteps()...)...)
	var got FinalReview
	text := appliedStdin(t, r.world, "final-readiness")
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("readiness record %q: %v (route %v)", text, err, tr.Route())
	}
	if got.Ready || !strings.Contains(reasons(got), "Blocking finding unresolved") {
		t.Errorf("readiness %+v, want not ready", got)
	}
}

// With ready:true and acceptance:pending the finish still stops at the
// reserved menu: human acceptance is not skipped.
func TestFinishMenuOffersAcceptanceWhenReadyAndPending(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	ready := ComputeReadiness(ReadinessSources{Review: cleanReview(), Suite: greenSuite(), NoCollection: true, FinishFollows: true})
	if !ready.Ready || ready.Acceptance.State != AcceptancePending {
		t.Fatalf("setup: %+v", ready)
	}
	tr := wftest.New(finishHarnessWith(false, ready), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(wftest.AnswerAt("finish/Menu", "coordinator"))
	assertRouteOrder(t, tr.Route(), "finish/FinishReady", "finish/VerifyTests", "finish/Menu", "finish/Keep")
}

// The step validates its output as a FinalReviewSubmission: an agent reply with a missing
// required field is refused, not accepted.
func TestFinalRevRejectsInvalidReview(t *testing.T) {
	t.Parallel()
	bad := FinalReviewSubmission{Checks: []ReviewCheck{}}
	if err := CheckFinalReview(bad); err == nil {
		t.Fatal("a submission without findings passed the check")
	}
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	setTaskCoverageNotes(w, "E1", taskCoverageFixtureResult(t))
	steps := append(taskScript(headH1), wftest.SubmitAt("Sweep", codeSweepOut{Tip: headH1, Line: "sweep @ h1"}), wftest.SubmitAt("FinalRev", bad))
	root := skillsRootDir(t)
	prompt, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", "final-review-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(root, "super-code", "final-review-prompt.md"), string(prompt))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(root), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if got := issued(t, tr, "FinalRev"); len(got) == 0 || got[0].Inputs["COVERAGE_DISPOSITIONS"] != "/records/"+reviewCoverageDir {
		t.Errorf("FinalRev lacks the shared coverage disposition path")
	} else if !strings.Contains(got[0].Inputs[taskCoverageInput], `"status":"unmet","source":"task spw-15 coverage-decision note"`) ||
		strings.Contains(got[0].Inputs[taskCoverageInput], "foreign-task") {
		t.Errorf("FinalRev lacks the task coverage decision: %s", got[0].Inputs[taskCoverageInput])
	} else if !strings.Contains(got[0].Prompt, "Task coverage dispositions: "+got[0].Inputs[taskCoverageInput]) {
		t.Errorf("FinalRev did not render the task coverage input inline")
	}
	if tr.Terminal() == "harnessDrained" || routeHas(tr, "super-code/ReviewShape") {
		t.Errorf("invalid review accepted: %v", tr.Route())
	}
}

// roastFileName is the typed result's file name as the roast pipeline builds it.
func roastFileName(slug string, mode RoastMode, round int) string {
	return strings.NewReplacer("{slug}", slug, "{mode}", string(mode), "{round}", strconv.Itoa(round)).Replace(RoastReportJSONPath)
}

// The newest code-roast round's typed result is the one printed; design-mode
// results and older rounds are ignored. The names are the producer's.
func TestLatestRoastScriptPrintsNewestCodeRound(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for name, body := range map[string]string{
		roastFileName("x", ModePR, 2):      "two",
		roastFileName("x", ModePR, 10):     "ten",
		roastFileName("x", ModeDesign, 11): "design",
		strings.Replace(roastFileName("x", ModePR, 3), ".report.json", ".report.md", 1): "md",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("bash", "-c", latestRoastScript, "latest-roast", dir).CombinedOutput()
	if err != nil || string(out) != "ten" {
		t.Errorf("latest roast %q (%v), want the round-10 result", out, err)
	}
	if out, err := exec.Command("bash", "-c", latestRoastScript, "latest-roast", filepath.Join(dir, "none")).CombinedOutput(); err != nil || len(out) != 0 {
		t.Errorf("no run directory: %q (%v), want empty", out, err)
	}
}

// A real-named code-roast result in the records directory reaches Readiness
// through the latestRoastFile observation: the script's output, not an
// injected LatestRoast, clears the in-scope key the round-2 roast no longer
// confirms. A pattern that misses the file leaves the roast unreadable and the
// scope gate closed.
func TestRealNamedRoastFileFeedsReadinessThroughObservation(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	clean := roastJSONOf(t, roastResult("clean", []string{"converged"}))
	for name, body := range map[string]string{
		roastFileName("demo", ModePR, 1): roastJSONOf(t, roastResult("Blocking", nil, roastFinding("Blocking", "a.go:1"))),
		roastFileName("demo", ModePR, 2): clean,
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("bash", "-c", latestRoastScript, "latest-roast", dir).Output()
	if err != nil {
		t.Fatal(err)
	}
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", latestRoastScript, "latest-roast", rec("")).In(topWT)), shell.Result{Stdout: string(out)})
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", scopeRoundsScript, "scope-rounds", rec("")).In(topWT)),
		shell.Result{Stdout: `[{"round":1,"dispositions":[{"key":"[Blocking] a.go:1","disposition":"in-scope"}]}]`})
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	var got FinalReview
	text := appliedStdin(t, r.world, "final-readiness")
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("readiness record %q: %v (route %v)", text, err, tr.Route())
	}
	if !got.Ready {
		t.Errorf("round-2 roast file read through the observation should clear the scope gate: %q", reasons(got))
	}
}

// degradedRoast is the typed result the reporter's fallback leaves: nothing
// confirmed, marked degraded by the engine.
func degradedRoast() RoastReportResult {
	return roastResult("Should-fix", []string{RoastDegradedQualifier})
}

// convergedTestVerdict is what ConvergedTest returned in the trace.
func convergedTestVerdicts(t *testing.T, tr *wftest.Trace) []topVerdict {
	t.Helper()
	var out []topVerdict
	for _, rr := range records(tr, wf.JournalAccepted) {
		if rr.State != "ConvergedTest" {
			continue
		}
		var accepted wf.AcceptedData
		if err := json.Unmarshal(rr.Data, &accepted); err != nil {
			t.Fatal(err)
		}
		var verdict topVerdict
		if err := tr.DecodeValue(accepted.Output, &verdict); err != nil {
			t.Fatal(err)
		}
		out = append(out, verdict)
	}
	return out
}

// A degraded code roast ends the fix loop degraded, never with an empty scope
// round, and readiness over it is not ready: below the cap at round 2 (after a
// fix round with an in-scope key) and at round 1 (no scope rounds yet).
func TestDegradedCodeRoastIsNeverReady(t *testing.T) {
	t.Parallel()
	inScope := `[{"round":1,"dispositions":[{"key":"[Blocking] a.go:1","disposition":"in-scope"}]}]`
	for _, c := range []struct {
		name        string
		scopeRounds string
		verdicts    []topVerdict
		steps       func(r *topRun) []wftest.Step
	}{
		{"round 2 below the cap", inScope, []topVerdict{verdictOpen, verdictBad}, func(r *topRun) []wftest.Step {
			r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "",
				bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
			r.setRoast(topReport2, degradedRoast())
			return []wftest.Step{designDone(), codeDrained(),
				roastRound(NotConverged, 1, topReport1),
				wftest.SubmitAt("StepBackAgent", stepBackLocal()),
				r.scopeStep(),
				wftest.SubmitAt("fakeCodeRun", drainedCodeResult()),
				wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: Degraded,
					Report: wf.Ref[RoastReport]{Path: topReport2}, RoundFindings: []RoundFinding{}})}
		}},
		{"round 1", "[]", []topVerdict{verdictBad}, func(r *topRun) []wftest.Step {
			r.setRoast(topReport1, degradedRoast())
			return []wftest.Step{designDone(), codeDrained(), roastRound(Degraded, 0, topReport1)}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newTopRun(t)
			steps := c.steps(r)
			wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", latestRoastScript, "latest-roast", rec("")).In(topWT)),
				shell.Result{Stdout: roastJSONOf(t, degradedRoast())})
			wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", scopeRoundsScript, "scope-rounds", rec("")).In(topWT)),
				shell.Result{Stdout: c.scopeRounds})
			tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
			route := tr.Route()
			last := -1
			for i, s := range route {
				if s == "ConvergedTest" {
					last = i
				}
			}
			if last < 0 || last+1 >= len(route) || route[last+1] == "StepKeys" {
				t.Fatalf("the degraded round reached the step-back: route %v", route)
			}
			if got := convergedTestVerdicts(t, tr); !slices.Equal(got, c.verdicts) {
				t.Errorf("ConvergedTest returned %v, want %v; route %v", got, c.verdicts, route)
			}
			var exit bool
			for _, e := range wftest.Applied(r.world) {
				a := argvString(e)
				exit = exit || strings.Contains(a, "roastCodeExit") && strings.Contains(a, "degraded")
				if strings.Contains(a, "no-in-scope") || strings.Contains(a, "scopeFilter-round-2.json") {
					t.Errorf("a degraded round built a scope round or exited no-in-scope: %s", a)
				}
			}
			if !exit {
				t.Errorf("roastCodeExit degraded not written; route %v", route)
			}
			var got FinalReview
			text := appliedStdin(t, r.world, "final-readiness")
			if err := json.Unmarshal([]byte(text), &got); err != nil {
				t.Fatalf("readiness record %q: %v (route %v)", text, err, route)
			}
			if got.Ready || !strings.Contains(reasons(got), "degraded") {
				t.Errorf("a degraded latest roast is ready: ready=%v %q", got.Ready, reasons(got))
			}
		})
	}
}

// finalReadiness is the readiness record the run wrote.
func finalReadiness(t *testing.T, r *topRun, tr *wftest.Trace) FinalReview {
	t.Helper()
	var got FinalReview
	text := appliedStdin(t, r.world, "final-readiness")
	if err := json.Unmarshal([]byte(text), &got); err != nil {
		t.Fatalf("readiness record %q: %v (route %v)", text, err, tr.Route())
	}
	return got
}

// A code roast that degrades before it writes a report leaves no result file
// and no scope round: readiness is still not ready, because a roast ran. A run
// that skips the code roast has neither either, and stays ready.
func TestEarlyDegradedCodeRoastIsNeverReady(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := r.run(t, Options{Autonomous: true}, append([]wftest.Step{designDone(), codeDrained(), roastRound(Degraded, 0, "")}, reportSteps()...)...)
	if got := finalReadiness(t, r, tr); got.Ready || !strings.Contains(reasons(got), "degraded") {
		t.Errorf("a roast that degraded without a report is ready: ready=%v %q", got.Ready, reasons(got))
	}

	r = newTopRun(t)
	tr = r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	if got := finalReadiness(t, r, tr); !got.Ready {
		t.Errorf("a run that skipped the code roast is not ready: %q", reasons(got))
	}
}

// sw-xjwn slice 5c: a final-review finding's path is a typed RepoPath, so an
// unclean one is refused when the submission is decoded, never keyed under a
// second spelling of the same file.
func TestReviewFindingPathIsARepoPath(t *testing.T) {
	t.Parallel()
	for _, p := range []string{"./a.go", "/abs/a.go", "a/../b.go", "a//b.go", ""} {
		raw := `{"checks":[],"findings":[{"severity":"Blocking","path":` + strconv.Quote(p) + `,"title":"t","detail":"d"}]}`
		var s FinalReviewSubmission
		if err := json.Unmarshal([]byte(raw), &s); err == nil {
			t.Errorf("path %q was accepted: %+v", p, s.Findings)
		}
	}
	var s FinalReviewSubmission
	if err := json.Unmarshal([]byte(`{"checks":[],"findings":[{"severity":"Blocking","path":"go/a.go","title":"Leaks  The Handle","detail":"d"}]}`), &s); err != nil {
		t.Fatal(err)
	}
	if k := FindingKey(s.Findings[0].Path, s.Findings[0].Title); k != "go/a.go::leaks the handle" {
		t.Errorf("key %q, want the path as recorded", k)
	}
}
