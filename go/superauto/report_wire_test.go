package superauto

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// setReportFacts scripts what ReportRender observes for a run whose branch
// head is tip: the records root, the log and the diff stat of main..tip.
// Empty log or stat leave the facts empty.
func setReportFacts(w *wftest.World, tip, log, stat string) {
	setReportPair(w, topWT, "main", tip, log, stat)
	wftest.Set(w, shell.Observe(shell.Run("printf", "%s", "/records").In(topWT)), shell.Result{Stdout: "/records"})
}

// reportTestBase is the merge base the report fixtures resolve.
const reportTestBase = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"

// setReportPair scripts the report's pair in worktree wt: the merge base of
// base and HEAD, then the log and the changed names of that base..tip (stat
// holds NUL-terminated names, as git prints them).
func setReportPair(w *wftest.World, wt, base, tip, log, stat string) {
	wftest.Set(w, git.MergeBase(wt, base, "HEAD"), reportTestBase)
	wftest.Set(w, shell.Observe(shell.Run("git", "log", "--format=%H %s", "--end-of-options", reportTestBase+".."+tip).In(wt)), shell.Result{Stdout: log})
	names := []form.Of[form.RepoPath]{}
	for _, n := range strings.Split(stat, "\x00") {
		if n != "" {
			names = append(names, form.MustParse[form.RepoPath](n))
		}
	}
	wftest.Set(w, git.DiffNames(wt, reportTestBase, tip, reviewPathspec()...), names)
}

// deliveredText runs the production writer of the applied effect named name
// for records path (argv: bash -c reportWriteScript <name> <path> <records>)
// and returns the file it writes: the text as delivered.
func deliveredText(t *testing.T, applied []wf.ExternalEffect, name, path string) string {
	t.Helper()
	for _, e := range applied {
		if e.Adapter != "shell" {
			continue
		}
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if len(argv) != 6 || argv[3] != name || argv[4] != path {
			continue
		}
		out := filepath.Join(t.TempDir(), "out", filepath.Base(path))
		cmd := exec.Command(argv[0], argv[1], argv[2], argv[3], out, argv[5])
		stdin, _ := e.Args["stdin"].(string)
		cmd.Stdin = strings.NewReader(stdin)
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%s writer: %v\n%s", name, err, b)
		}
		b, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	t.Fatalf("no effect wrote %s", path)
	return ""
}

// appliedReport is report.md as its production writer writes it.
func appliedReport(t *testing.T, w *wftest.World) string {
	t.Helper()
	return deliveredText(t, wftest.Applied(w), "report", rec(ReportPath))
}

// deliveredHandback is the handback as delivered: handback.md as its
// production writer writes it.
func deliveredHandback(t *testing.T, w *wftest.World) string {
	t.Helper()
	return deliveredText(t, wftest.Applied(w), "handback", rec(HandbackPath))
}

// computedHandback is the handback exactly as ReportRender journaled it.
func computedHandback(t *testing.T, tr *wftest.Trace) string {
	t.Helper()
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalAccepted && strings.HasSuffix(r.State, "ReportRender") {
			var out struct{ Output topReportOut }
			if err := json.Unmarshal(r.Data, &out); err == nil && out.Output.Handback != "" {
				return out.Output.Handback
			}
			var bare topReportOut
			if err := json.Unmarshal(r.Data, &bare); err == nil && bare.Handback != "" {
				return bare.Handback
			}
		}
	}
	t.Fatal("ReportRender computed no handback")
	return ""
}

const (
	reportLog  = "1111111111111111111111111111111111111111 add the parser\n2222222222222222222222222222222222222222 wire the parser into main\n"
	reportStat = "go/parse/parse.go\x00go/main.go\x00README.md\x00"
)

func scriptedReportRun(t *testing.T) (*topRun, *wftest.Trace) {
	t.Helper()
	r := newTopRun(t)
	setReportFacts(r.world, "tip1", reportLog, reportStat)
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{
		{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"},
		{ID: "T1", Title: "parser", Status: bd.Closed}, {ID: "T2", Title: "wiring", Status: bd.Closed},
		{ID: "R1", Title: "review: T1", Status: bd.Closed, Labels: []string{"sp:review"}},
		{ID: "T3", Title: "open work", Status: bd.Open},
	})
	steps := append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	return r, tr
}

// No agent drafts the report: ReportRender is a compute, no instruction is
// issued for it, and the text written to report.md is the renderer's output
// over the observed change facts.
func TestReportIsRenderedAndWrittenNotDrafted(t *testing.T) {
	t.Parallel()
	r, tr := scriptedReportRun(t)
	if k := topState(t, "ReportRender").Kind; k != "compute" {
		t.Fatalf("ReportRender kind %q, want compute", k)
	}
	for _, rec := range records(tr, wf.JournalInstructionIssued) {
		if strings.Contains(rec.State, "Report") && !strings.Contains(rec.State, "Roast") {
			t.Errorf("an agent was instructed at %s: the report is rendered, not drafted", rec.State)
		}
	}
	assertRouteOrderIn(t, tr.Route(), "", "ReportInputs", "ReportHead", "ReportRender", "ReportMeasurementGate", "Report", "Finish")
	text := appliedReport(t, r.world)
	for _, want := range []string{
		"status: clean\n",
		"- 11111111 add the parser", "- 22222222 wire the parser into main",
		"Files: 3 changed; areas: (root), go/", "Beads closed (2): T1, T2", "| suite | pass |",
		"records: /records\nreport: /records/report.md\n",
	} {
		if !strings.Contains(text, want) {
			t.Errorf("report.md lacks %q:\n%s", want, text)
		}
	}
	for _, unwanted := range []string{"R1", "T3"} {
		if strings.Contains(text, unwanted) {
			t.Errorf("report.md lists %q, which is not a closed task bead:\n%s", unwanted, text)
		}
	}
}

// The report opens with the computed report-status line (section 1), and the
// handback is sections 1, 2, 5 and 6 followed by the records and report lines.
func TestHandbackIsSectionsOneTwoFiveSixThenLocations(t *testing.T) {
	t.Parallel()
	r, _ := scriptedReportRun(t)
	report := appliedReport(t, r.world)
	if !strings.HasPrefix(report, "status: clean\n") {
		t.Errorf("section 1 is not the computed status line:\n%s", report)
	}
	hand := deliveredHandback(t, r.world)
	if !strings.HasPrefix(hand, "status: clean\n") || !strings.HasSuffix(hand, "\nrecords: /records\nreport: /records/report.md\n") {
		t.Errorf("handback lacks the status opener or the location lines:\n%s", hand)
	}
	for _, heading := range []string{"## Verdict", "## Open issues", "## Needs your decision"} {
		if !strings.Contains(hand, heading) {
			t.Errorf("handback lacks %s:\n%s", heading, hand)
		}
	}
	for _, heading := range []string{"## What changed", "## Gates", "## Details"} {
		if strings.Contains(hand, heading) {
			t.Errorf("handback carries %s, which is not a handback section:\n%s", heading, hand)
		}
	}
	if !strings.Contains(report, "## What changed") || !strings.HasSuffix(report, "\nrecords: /records\nreport: /records/report.md\n") {
		t.Errorf("report.md lacks its sections or location lines:\n%s", report)
	}
}

// {tip} is bound by the HEAD observation at report time: the change range,
// report-status --tip and FinishInput.Tip all read it. The scripted world
// answers only for tip9, so any other binding leaves an observation unscripted.
func TestTipIsBoundByTheHeadObservation(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Set(r.world, git.Head(topWT), "tip9")
	setReportFacts(r.world, "tip9", reportLog, reportStat)
	statusAt := func(tip string) wf.Observation[shell.Result] {
		return shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", tip, "--predecessor", "").In(topWT))
	}
	wftest.Set(r.world, statusAt("tip9"), shell.Result{Stdout: "status: clean at tip9\n"})
	wftest.Set(r.world, statusAt("tip1"), shell.Result{Stdout: "status: stale tip1\n", Exit: 2})
	steps := append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if text := appliedReport(t, r.world); !strings.HasPrefix(text, "status: clean at tip9\n") || !strings.Contains(text, "- 11111111 add the parser") {
		t.Errorf("report was not built at the observed head:\n%s", text)
	}
}

// The render Compute is driven from real step results: the code-roast child's
// report path and typed result fill the Roasts and the roast pointer, the code
// child's ReviewArg is the final-review pointer and the suite ran, so its
// receipt is listed. Every pointer is built from the contract constants.
func TestReportPointersAndRoastsFromStepResults(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	setReportFacts(r.world, "tip1", reportLog, reportStat)
	wantReview := "/records/" + strings.NewReplacer("{epic}", "demo-1", "{invocationId}", "code").Replace(FinalReviewPath)
	wantReceipt := resolveRecords("/records", SuiteReceiptPath)
	tr := regressionRun(t, r, shell.Result{Stdout: mustJSONString(t, roastResult("Nit", []string{"converged"}, roastFinding("Nit", "go/a.go:1")))}, reportSteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	text := appliedReport(t, r.world)
	_, details, _ := strings.Cut(text, "## Details")
	for _, want := range []string{"- final review: " + wantReview, "- roast report: " + topReport1, "- suite receipt: " + wantReceipt, "- run state: /records/" + RunMDPath} {
		if !strings.Contains(details, want) {
			t.Errorf("Details lacks %q:\n%s", want, details)
		}
	}
	if issues := section(text, "Open issues"); !strings.Contains(issues, mdText("claim at go/a.go:1 (go/a.go:1) ["+topReport1+"]")) {
		t.Errorf("the roast's confirmed finding is not listed from the child result:\n%s", issues)
	}
}

// A run that skipped the code roast points at no roast report and nothing
// hard-coded: the only final-review pointer is the one the code result carries.
func TestReportPointsAtNoRoastWhenNoneRan(t *testing.T) {
	t.Parallel()
	r, _ := scriptedReportRun(t)
	text := appliedReport(t, r.world)
	if strings.Contains(text, "roast report") || strings.Contains(text, "roast-report") {
		t.Errorf("report points at a roast report no roast wrote:\n%s", text)
	}
}

func mustJSONString(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

// The findings ledger is written by the step-back's ledger rebuild, which only
// a not-converged code roast reaches. A round-1 converged roast never wrote it,
// so section 7 does not point at it.
func TestReportListsNoLedgerWhenRoastConvergedFirstRound(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	setReportFacts(r.world, "tip1", reportLog, reportStat)
	tr := regressionRun(t, r, shell.Result{Stdout: mustJSONString(t, roastResult("clean", []string{"converged"}))}, reportSteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if slices.Contains(tr.Route(), "StepLedger") {
		t.Fatalf("a round-1 converged roast reached the ledger rebuild: %v", tr.Route())
	}
	_, details, _ := strings.Cut(appliedReport(t, r.world), "## Details")
	if strings.Contains(details, "findings ledger") || strings.Contains(details, topLedgerPath) {
		t.Errorf("Details points at a findings ledger no step wrote:\n%s", details)
	}
}

// A not-converged round rebuilds the ledger before the step-back, so the
// report points at it.
func TestReportListsLedgerAfterNotConvergedRound(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport2)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "", bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	steps := append([]wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 1, topReport1), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(), wftest.SubmitAt("fakeCodeRun", drainedCodeResult()), roastRound(Converged, 0, topReport2)}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	_, details, _ := strings.Cut(appliedReport(t, r.world), "## Details")
	if want := "- findings ledger: /records/" + topLedgerPath; !strings.Contains(details, want) {
		t.Errorf("Details lacks %q:\n%s", want, details)
	}
}

// notConvergedThen runs a not-converged round 1 (report topReport1) through
// the step-back and the fix, then round 2 as last.
func notConvergedThen(t *testing.T, r *topRun, last wftest.Step) *wftest.Trace {
	t.Helper()
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "", bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	steps := append([]wftest.Step{designDone(), codeDrained(), roastRound(NotConverged, 1, topReport1), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(), wftest.SubmitAt("fakeCodeRun", drainedCodeResult()), last}, reportSteps()...)
	return r.run(t, Options{Autonomous: true}, steps...)
}

// A ledger rebuild that degrades past its MaxVisits cap wrote no ledger, so
// the report does not point at one.
func TestReportListsNoLedgerWhenLedgerDegraded(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport2)
	wftest.Exit(r.world, 2, "bash", "-c", ledgerCallScript("code"))
	tr := notConvergedThen(t, r, roastRound(Converged, 0, topReport2))
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := count(tr.Route(), "StepLedger"); n < 2 {
		t.Fatalf("the ledger was not retried into its cap (%d visits): %v", n, tr.Route())
	}
	_, details, _ := strings.Cut(appliedReport(t, r.world), "## Details")
	if strings.Contains(details, "findings ledger") {
		t.Errorf("Details points at a ledger no rebuild wrote:\n%s", details)
	}
}

// Round 2 degrades before writing its report: the report points at round 1's
// written report and says the last round wrote none, never "no roast ran".
func TestReportFallsBackToNewestWrittenRoundReport(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := notConvergedThen(t, r, roastRound(Degraded, 0, ""))
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	text := appliedReport(t, r.world)
	_, details, _ := strings.Cut(text, "## Details")
	if !strings.Contains(details, "- roast report: "+topReport1) {
		t.Errorf("Details does not point at round 1's written report:\n%s", details)
	}
	if issues := section(text, "Open issues"); !strings.Contains(issues, "- Untested: the last code roast round wrote no report") {
		t.Errorf("Open issues lacks the unwritten-round line:\n%s", issues)
	}
}

// A code result that carries a measurement wrote the sweep evidence beside the
// progress ledger; Details points at it. A run with no measurement does not.
func TestReportPointsAtSweepEvidenceWhenMeasured(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	setReportFacts(r.world, "tip1", reportLog, reportStat)
	res := drainedCodeResult()
	res.Measurement = &SuiteMeasurement{Command: "go test ./...", Status: "pass"}
	steps := append([]wftest.Step{designDone(), wftest.SubmitAt("fakeCodeRun", res)}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	want := "- sweep evidence: /records/" + strings.ReplaceAll(PlanWorkspacePath, "{epic}", "E1") + "/" + evidenceFile
	if _, details, _ := strings.Cut(appliedReport(t, r.world), "## Details"); !strings.Contains(details, want) {
		t.Errorf("Details lacks %q:\n%s", want, details)
	}
	r2, _ := scriptedReportRun(t)
	if text := appliedReport(t, r2.world); strings.Contains(text, "sweep evidence") {
		t.Errorf("an unmeasured run points at sweep evidence:\n%s", text)
	}
}

// bl-terra2's fork stopped at ReportRender: the computed report and handback
// named the records directory as absolute text. The computed text carries an
// encoded reference instead, which the production writer resolves into
// report.md and the delivered handback.md, and literal text (a "<records>",
// a sentinel byte) survives the round trip unchanged.
func TestReportTextRecordsReference(t *testing.T) {
	t.Parallel()
	r, tr := scriptedReportRun(t)
	hand := computedHandback(t, tr)
	if strings.Contains(hand, "/records") || !strings.HasSuffix(hand, "\nrecords: "+reportSentinel+"r\nreport: "+reportSentinel+"r/report.md\n") {
		t.Errorf("the computed handback names an absolute records path:\n%q", hand)
	}
	if got := deliveredHandback(t, r.world); !strings.HasSuffix(got, "\nrecords: /records\nreport: /records/report.md\n") {
		t.Errorf("the delivered handback lacks its absolute locations:\n%s", got)
	}
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalAccepted || !strings.HasSuffix(rec.State, "ReportRender") {
			continue
		}
		roots := wf.PathRoots{Workspace: "/repo", State: "/records"}
		start := wf.JournalRecord{Roots: &roots, Kind: wf.JournalRunStarted, Run: "r", Data: json.RawMessage(`{}`)}
		var out struct{ Output json.RawMessage }
		_ = json.Unmarshal(rec.Data, &out)
		data, _ := json.Marshal(map[string]any{"Output": out.Output})
		if err := wf.CheckJournalRelocation([]wf.JournalRecord{start, {Seq: 1, Kind: wf.JournalAccepted, Run: "r", State: rec.State, Data: data}}, wf.PathRoots{}); err != nil {
			t.Errorf("ReportRender's output is not relocatable: %v", err)
		}
	}
	// Lossless: literal text that looks like a reference is written as it is,
	// through the production writer.
	dir := t.TempDir()
	records := filepath.Join(dir, "records")
	text := "preserve literal \"<records>\" in XML; a sentinel " + reportSentinel + "r stays; see " + records + "/reviews/x.md\nrecords: " + records + "\n"
	encoded := portableReportText(text, records)
	if resolveReportText(encoded, records) != text || strings.Contains(encoded, records) {
		t.Fatalf("not lossless: %q", encoded)
	}
	if portableReportText("a <records> b", records) == portableReportText("a "+records+" b", records) {
		t.Error("a literal and a reference encode alike")
	}
	// Only the records directory relocates: a sibling with a longer name and
	// a longer path that ends in the same directory are text, written as
	// they were, while the real link moves to the destination root.
	source := "/source/run/records"
	sibling := "quoted \"/source/run/records-old/sample\", /mnt/source/run/records/x and (" + source + ") " + source + "/report.md"
	moved := resolveReportText(portableReportText(sibling, source), "/fork/run/records")
	if want := "quoted \"/source/run/records-old/sample\", /mnt/source/run/records/x and (/fork/run/records) /fork/run/records/report.md"; moved != want {
		t.Errorf("relocated text:\n%s\nwant:\n%s", moved, want)
	}
	path := filepath.Join(records, "report.md")
	cmd := exec.Command("bash", "-c", reportWriteScript, "report", path, records)
	cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte(encoded)))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	if got, _ := os.ReadFile(path); string(got) != text {
		t.Errorf("report.md:\n%q\nwant:\n%q", got, text)
	}
}

func TestUnresolvedRequirementConflictWritesHandbackWithoutFinish(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	detail := "B1 and B3 need a decision under permanent terminal output stall"
	trace := r.run(t, Options{Autonomous: true}, designDone(),
		wftest.SubmitAt("fakeCodeRun", CodeResult{
			Outcome: CodeConflictUnresolvedOutcome, ConflictSummary: detail, EpicID: "E1",
			ReviewVerdict: "not-run", ReviewArg: "none",
		}))
	if trace.Terminal() != "StopStalled" || routeHas(trace, "Finish") || routeHas(trace, "RoastCode") {
		t.Fatalf("want unresolved handback before review and Finish, terminal %q, route %v", trace.Terminal(), trace.Route())
	}
	if handback := deliveredHandback(t, r.world); !strings.Contains(handback, detail) {
		t.Fatalf("handback omitted the requirement conflict:\n%s", handback)
	}
}
