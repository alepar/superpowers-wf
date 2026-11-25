package superauto

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func statusDoc(units ...map[string]string) string {
	b, _ := json.Marshal(map[string]any{"Run": "r1", "Units": units})
	return string(b)
}

func unit(name, class, state, ctx string) map[string]string {
	u := map[string]string{"Name": name, "Class": class, "State": state}
	if ctx != "" {
		u["Context"] = ctx
	}
	return u
}

func TestReviewContextGaps(t *testing.T) {
	t.Parallel()
	doc := statusDoc(
		unit("Code/Round/t1/Review#1", "super-code/Round/Review", "done", "fresh"),
		unit("Code/Round/t2/Review#1", "super-code/Round/Review", "done", "unrecorded"),
		unit("Code/Round/t3/Review#1", "super-code/Round/Review", "running", "inherited"),
		unit("Code/FinalRev#1", "super-code/FinalRev", "done", "unrecorded"),
		unit("Roast/Seat#1", "super-roast/RoastSeatJudge", "done", "inherited"),
		unit("Roast/Scout#1", "super-roast/RoastScoutRun", "done", ""),
		unit("Design/CoverageReview2#1", "super-design/CoverageReview2", "done", "unrecorded"),
		unit("Code/Round/t4/Implement#1", "super-code/Round/Implement", "done", "inherited"), // not review-class
		unit("Code/Round/t5/Review#1", "super-code/Round/Review", "pending", ""),             // not yet claimed
		unit("Code/Round/t6/Review#1", "super-code/Round/Review", "future", ""),
	)
	got, err := ReviewContextGaps([]byte(doc))
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"Code/Round/t2/Review#1 (unrecorded)", "Code/Round/t3/Review#1 (inherited)", "Code/FinalRev#1 (unrecorded)",
		"Roast/Seat#1 (inherited)", "Roast/Scout#1 (unrecorded)", "Design/CoverageReview2#1 (unrecorded)",
	}
	if !slices.Equal(got, want) {
		t.Errorf("gaps\n got %q\nwant %q", got, want)
	}
	if none, _ := ReviewContextGaps([]byte(statusDoc(unit("Code/Round/t1/Review#1", "super-code/Round/Review", "done", "fresh")))); len(none) != 0 {
		t.Errorf("all-fresh status listed %q", none)
	}
	if _, err := ReviewContextGaps([]byte("not json")); err == nil {
		t.Error("garbage status accepted")
	}
	if _, err := ReviewContextGaps([]byte(`{"foo":1}`)); err == nil {
		t.Error("a document without Run accepted as a status")
	}
}

func TestContextGapsTextNeverReadsUnavailableAsClean(t *testing.T) {
	t.Parallel()
	for name, text := range map[string]string{
		"empty":   contextGapsText("", nil),
		"garbage": contextGapsText("{", nil),
	} {
		if !strings.HasPrefix(text, "unavailable") {
			t.Errorf("%s: %q does not say unavailable", name, text)
		}
	}
	if got := contextGapsText(statusDoc(), nil); !strings.HasPrefix(got, "none") {
		t.Errorf("empty unit list = %q, want none", got)
	}
}

// Every name in reviewClassStates is a served agent state; the list cannot
// drift from the definitions it classifies.
func TestReviewClassStatesAreServedStates(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind == "agent" {
				seen[s.Name] = true
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, r := range Registrations() {
		walk(wf.Inspect(r.Def))
	}
	for _, n := range reviewClassStates {
		if !seen[n] {
			t.Errorf("review-class state %q is not an agent state of any served definition", n)
		}
	}
}

func renderedReport(t *testing.T, r *topRun) string {
	t.Helper()
	steps := append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "ReportSweep", "ReportStatusSnapshot", "ReportInputs", "ReportHead", "ReportRender")
	return appliedReport(t, r.world)
}

func TestReportCarriesContextGaps(t *testing.T) {
	t.Parallel()
	status := func(r *topRun, doc string) {
		wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/status.json").In(topWT)), shell.Result{Stdout: doc})
	}
	r := newTopRun(t)
	status(r, statusDoc(unit("Code/Round/t2/Review#1", "super-code/Round/Review", "done", "unrecorded")))
	if p := renderedReport(t, r); !strings.Contains(p, "| review contexts | Code/Round/t2/Review#1 (unrecorded) |") {
		t.Errorf("report lacks the unrecorded review unit:\n%s", p)
	}
	r = newTopRun(t)
	status(r, statusDoc(unit("Code/Round/t1/Review#1", "super-code/Round/Review", "done", "fresh")))
	if p := renderedReport(t, r); !strings.Contains(p, "none: every review-class unit was confirmed fresh") {
		t.Errorf("clean status not reported as none:\n%s", p)
	}
	r = newTopRun(t) // no snapshot readable
	if p := renderedReport(t, r); !strings.Contains(p, "unavailable: wf status --json snapshot not readable") {
		t.Errorf("missing snapshot not reported as unavailable:\n%s", p)
	}
}

// reportInputsComputed is the ReportInputs output the run journaled.
func reportInputsComputed(t *testing.T, tr *wftest.Trace) topReportInputs {
	t.Helper()
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalAccepted || !strings.HasSuffix(rec.State, "ReportInputs") {
			continue
		}
		var d wf.AcceptedData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		var out topReportInputs
		if err := tr.DecodeValue(d.Output, &out); err != nil {
			t.Fatal(err)
		}
		return out
	}
	t.Fatal("ReportInputs computed nothing")
	return topReportInputs{}
}

// ContextSnapshot is true only when the status snapshot was read, and the
// review-contexts gate row then names it; the suite row names the receipt.
func TestReportGatesNameTheirWrittenFiles(t *testing.T) {
	t.Parallel()
	run := func(r *topRun) topReportInputs {
		steps := append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)
		tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
		if tr.Terminal() != "Done" {
			t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
		}
		return reportInputsComputed(t, tr)
	}
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/status.json").In(topWT)), shell.Result{Stdout: statusDoc(unit("Code/Round/t1/Review#1", "super-code/Round/Review", "done", "fresh"))})
	read := run(r)
	if !read.ContextSnapshot {
		t.Errorf("a readable status snapshot left ContextSnapshot false: %+v", read)
	}
	if unset := run(newTopRun(t)); unset.ContextSnapshot {
		t.Errorf("an unset status observation set ContextSnapshot: %+v", unset)
	}

	want := []ReportGate{{Name: "suite", Result: "pass", File: resolveRecords("/records", SuiteReceiptPath)}, {Name: "review contexts", Result: read.ContextGaps, File: "/records/" + statusFileName}}
	if got := reportGates("/records", "pass", read); !slices.Equal(got, want) {
		t.Errorf("gates %+v, want %+v", got, want)
	}
	read.ContextSnapshot = false
	if got := reportGates("/records", "", read); len(got) != 1 || got[0].File != "" {
		t.Errorf("an unread snapshot or unmeasured suite still names a file: %+v", got)
	}
}

// degradedStatusDoc is a status snapshot holding one escalated degraded record.
func degradedStatusDoc() string {
	b, _ := json.Marshal(wf.RunStatus{Run: "r1", Degraded: []wf.DegradedData{
		{Unit: "Code/Round/t1/Implement#1", Kind: wf.DegradedEscalated, Cause: "go test ./...: no network in the sandbox", Action: "approved, ran"},
	}})
	return string(b)
}

// degradedReportLine is the Friction line degradedStatusDoc renders.
// The report escapes it as Markdown text (mdItem).
var degradedReportLine = mdItem("Code/Round/t1/Implement#1: escalated: go test ./...: no network in the sandbox -> approved, ran")

// The super-auto report lists each degraded record of its status snapshot
// under Friction (loud-failures D1).
func TestSuperAutoReportCarriesFriction(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/status.json").In(topWT)), shell.Result{Stdout: degradedStatusDoc()})
	p := renderedReport(t, r)
	if !strings.Contains(p, "## Friction\n") || !strings.Contains(p, degradedReportLine) {
		t.Errorf("report lacks the Friction section and its line:\n%s", p)
	}
}

// A successor's report lists its predecessors' friction too, each line
// prefixed with that run's id.
func TestSuccessorReportCarriesPredecessorFriction(t *testing.T) {
	t.Parallel()
	pred, _ := json.Marshal(wf.RunStatus{Run: "r0", Degraded: []wf.DegradedData{{Unit: "Review#3", Kind: wf.DegradedEscalated, Cause: "git fetch: refused", Action: "refused"}}})
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/status.json").In(topWT)), shell.Result{Stdout: `{"Run":"r0.2","Predecessors":[` + string(pred) + `]}`})
	if p := renderedReport(t, r); !strings.Contains(p, "## Friction\n") || !strings.Contains(p, mdItem("r0: Review#3: escalated: git fetch: refused -> refused")) {
		t.Errorf("report lacks the predecessor's friction line:\n%s", p)
	}
}

// Fix-loop-depth 2, review round 2: the super-auto reporter (not only the
// standalone super-code one) lists every parked promotion finding, root and
// local, in its rendered report.md.
func TestSuperAutoReportListsParkedPromotionFindings(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	ledgers := "== " + promoLedgerPath + "\n## Review 6: parked\n- [parked] UNIQ-ROOT the sweep owns no file\n<!-- end: ## Review 6: parked -->\n\n" +
		"== E1.2-" + promoLedgerPath + "\n## Review 1: repaired\n- [open] UNIQ-REPAIRED fixed\n<!-- end: ## Review 1: repaired -->\n\n## Review 3: parked\n- [parked] UNIQ-LOCAL lacks a criterion\n<!-- end: ## Review 3: parked -->\n\n"
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if b, _ := json.Marshal(d.Args); strings.Contains(string(b), `"promo-ledgers"`) {
				out, _ := json.Marshal(shell.Result{Stdout: ledgers})
				return out, true
			}
			return next(d)
		}
	})
	p := renderedReport(t, r)
	for _, want := range []string{"(" + promoLedgerPath + "): UNIQ-ROOT the sweep owns no file", "(E1.2-" + promoLedgerPath + "): UNIQ-LOCAL lacks a criterion"} {
		if !strings.Contains(p, want) {
			t.Errorf("report.md lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "UNIQ-REPAIRED") {
		t.Errorf("a repaired finding reached the report:\n%s", p)
	}
}

// Parking (fix-loop-depth §7): the super-auto reporter lists every bead still
// parked in records/parked.json under Needs your decision, with its count, and
// leaves out one that was un-parked.
func TestSuperAutoReportListsParkedBeads(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	parked := `[{"id":"E1.4","title":"UNIQ-PARKED wire the CLI","kind":"task-blocked","step":"Blocker","reason":"BLOCKED_CONFLICT: main.go","parked":true,"prior":"open"},` +
		`{"id":"E1.5","title":"UNIQ-UNPARKED","kind":"task-stranded","step":"Blocker","reason":"behind E1.4","parked":false,"unparked":"direction given","prior":"open"}]`
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if b, _ := json.Marshal(d.Args); strings.Contains(string(b), `"parked-read"`) {
				out, _ := json.Marshal(shell.Result{Stdout: parked})
				return out, true
			}
			return next(d)
		}
	})
	p := renderedReport(t, r)
	for _, want := range []string{"Parked: 1 (bd status deferred", "epic left open: 1 tasks parked", mdText("parked E1.4 UNIQ-PARKED wire the CLI (task-blocked): BLOCKED_CONFLICT: main.go")} {
		if !strings.Contains(p, want) {
			t.Errorf("report.md lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "UNIQ-UNPARKED") {
		t.Errorf("an un-parked bead reached the report:\n%s", p)
	}
}
