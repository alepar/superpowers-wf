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
		if err := json.Unmarshal(d.Output, &out); err != nil {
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
const degradedReportLine = "- Code/Round/t1/Implement#1: escalated: go test ./...: no network in the sandbox -> approved, ran"

// The super-auto report lists each degraded record of its status snapshot
// under Friction (loud-failures D1).
func TestSuperAutoReportCarriesFriction(t *testing.T) {
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/status.json").In(topWT)), shell.Result{Stdout: degradedStatusDoc()})
	p := renderedReport(t, r)
	if !strings.Contains(p, "## Friction\n") || !strings.Contains(p, degradedReportLine) {
		t.Errorf("report lacks the Friction section and its line:\n%s", p)
	}
}
