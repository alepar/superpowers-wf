package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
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

// The status snapshot names its run with --run-id: under `wf` a positional
// run id is an extra argument, and every report's snapshot failed with
// `status: unexpected argument "<run>"` (sw-2ku item 101, seen on the
// successor superauto-158eea91b436.2). A successor follows each document's
// Predecessor field and adds the predecessors' documents, newest first, a
// stub for one that cannot be read, and a carried status.json never survives
// a snapshot, not even a failed one. The fake super keeps the CLI's contract:
// exactly `wf status --run-id <id> --state-dir <dir> --assets <root> --json`.
func TestStatusSnapshotScriptCarriesPredecessors(t *testing.T) {
	needBash(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Fatal("node is not on PATH: the snapshot merges predecessor documents with node")
	}
	state := t.TempDir()
	for _, r := range []string{"r", "r.2", "r.3"} {
		if err := os.MkdirAll(filepath.Join(state, "runs", r, "records"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	records := filepath.Join(state, "runs", "r.3", "records")
	if err := os.WriteFile(filepath.Join(records, statusFileName), []byte(`{"Run":"carried"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	super := filepath.Join(t.TempDir(), "super")
	fake := `#!/bin/bash
if [ $# -ne 9 ] || [ "$1 $2 $3" != "wf status --run-id" ] || [ "$5" != --state-dir ] || [ "$6" != "` + state + `" ] || [ "$7" != --assets ] || [ "$8" != "assets with spaces" ] || [ "$9" != --json ]; then
  echo "status: unexpected argument \"$3\"" >&2; exit 2
fi
case "$4" in x|broken) echo "journal unreadable" >&2; exit 4 ;; r.3) p=r.2 ;; r.2|q.2) p=r ;; q.3) p=x ;; *) p= ;; esac
printf '{"Run":"%s","Predecessor":"%s","Outcome":"stalled","Terminal":"StopStalled","Tokens":7,"Progress":{"Done":3,"Total":4},"Degraded":[{"Unit":"U#1","Kind":"escalated","Cause":"go test: no network","Action":"ran"}]}\n' "$4" "$p"
`
	if err := os.WriteFile(super, []byte(fake), 0o755); err != nil {
		t.Fatal(err)
	}
	snap := func(run, dir string) string {
		t.Helper()
		out, err := exec.Command("bash", "-c", statusSnapshotScript, "status-snapshot", super, run, dir, "assets with spaces").CombinedOutput()
		if err != nil {
			t.Fatalf("snapshot of %s: %v\n%s", run, err, out)
		}
		raw, err := os.ReadFile(filepath.Join(dir, statusFileName))
		if err != nil {
			t.Fatal(err)
		}
		return string(raw)
	}
	doc := snap("r.3", records)
	st, ok := parseRunSnapshot(doc)
	if !ok || st.Run != "r.3" || len(st.Predecessors) != 2 || st.Predecessors[0].Run != "r.2" ||
		st.Predecessors[1].Run != "r" || st.Predecessors[1].Tokens != 7 {
		t.Fatalf("snapshot %s, want r.3 with predecessors r.2 then r", doc)
	}
	if entries, _ := os.ReadDir(records); len(entries) != 1 {
		t.Errorf("records hold %v, want status.json alone (no temp files)", entries)
	}
	want := []string{"r: U#1: escalated: go test: no network -> ran", "r.2: U#1: escalated: go test: no network -> ran", "U#1: escalated: go test: no network -> ran"}
	if got := frictionLines(doc); !slices.Equal(got, want) {
		t.Errorf("friction %q, want %q", got, want)
	}
	// A run that is no successor adds no predecessors.
	if st, _ := parseRunSnapshot(snap("r", filepath.Join(state, "runs", "r", "records"))); st.Run != "r" || len(st.Predecessors) != 0 {
		t.Errorf("first run's snapshot %+v, want no predecessors", st)
	}
	// The chain is the documents' Predecessor field, not the id's shape: q.2
	// succeeds r.
	if st, _ := parseRunSnapshot(snap("q.2", records)); len(st.Predecessors) != 1 || st.Predecessors[0].Run != "r" {
		t.Errorf("q.2's snapshot carries %+v, want r", st.Predecessors)
	}
	// A predecessor whose status cannot be read is a stub that ends the walk.
	unread := snap("q.3", records)
	if st, _ := parseRunSnapshot(unread); len(st.Predecessors) != 1 || st.Predecessors[0].Run != "x" || !st.Predecessors[0].Unreadable {
		t.Errorf("q.3's snapshot carries %+v, want x unreadable", st.Predecessors)
	}
	if got := frictionLines(unread); len(got) == 0 || got[0] != "x: status unreadable: its friction and metrics were not carried" {
		t.Errorf("friction %q, want the unreadable predecessor first", got)
	}
	// The run's own status fails: the script fails and no status.json is
	// left, so the carried one is never read as this run's.
	if err := os.WriteFile(filepath.Join(records, statusFileName), []byte(`{"Run":"carried"}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", "-c", statusSnapshotScript, "status-snapshot", super, "broken", records, "assets with spaces").CombinedOutput(); err == nil {
		t.Errorf("a failed own status exited 0:\n%s", out)
	}
	if entries, _ := os.ReadDir(records); len(entries) != 0 {
		t.Errorf("a failed snapshot left %v, want nothing (the carried status.json removed, no temp files)", entries)
	}
}

// The upstream-feedback packet's friction log and run metrics carry the
// snapshot's lines, predecessors first, after the records file's text; with no
// file they are the snapshot's alone and nothing is missing; with neither both
// are not recorded and listed as missing (sw-2ku item 102).
func TestFeedbackFactsCarryFrictionAndMetrics(t *testing.T) {
	pred, _ := json.Marshal(wf.RunStatus{Run: "r", Outcome: wf.Stalled, Terminal: "StopStalled", Cause: "stalled status written", Tokens: 9,
		Progress: wf.Progress{Done: 111, Total: 111}, Degraded: []wf.DegradedData{{Unit: "U#1", Kind: wf.DegradedEscalated, Cause: "c", Action: "ran"}}})
	snapshot := func(doc string) func(*wftest.World) {
		return func(w *wftest.World) {
			wftest.Set(w, shell.Observe(shell.Run("cat", "/records/"+statusFileName)), shell.Result{Stdout: doc})
		}
	}
	doc := `{"Run":"r.2","Progress":{"Done":2,"Total":5},"Predecessors":[` + string(pred) + `]}`
	got := feedbackFactsOf(t, map[string]bool{"friction": true, "metrics": true}, snapshot(doc))
	if got.Friction != "r: U#1: escalated: c -> ran" {
		t.Errorf("friction log %q", got.Friction)
	}
	if !strings.HasPrefix(got.Metrics, "r: stalled at StopStalled (stalled status written); units 111/111; tokens 9; started ") ||
		!strings.Contains(got.Metrics, "\nr.2: running; units 2/5; tokens not recorded; started ") {
		t.Errorf("run metrics %q", got.Metrics)
	}
	if got.MissingSources != "detector lines (not recorded)" {
		t.Errorf("missing sources %q", got.MissingSources)
	}
	// The records files come first, the snapshot's lines after them.
	if both := feedbackFactsOf(t, nil, snapshot(doc)); both.Friction != "friction text\nr: U#1: escalated: c -> ran" ||
		!strings.HasPrefix(both.Metrics, "metrics text\nr: stalled at StopStalled") {
		t.Errorf("file and snapshot: friction %q, metrics %q", both.Friction, both.Metrics)
	}
	if got := feedbackFactsOf(t, map[string]bool{"friction": true}, snapshot(`{"Run":"r"}`)); got.Friction != "none recorded" {
		t.Errorf("an empty snapshot's friction log %q, want none recorded", got.Friction)
	}
	none := feedbackFactsOf(t, map[string]bool{"friction": true, "metrics": true, "status": true})
	if none.Friction != "not recorded" || none.Metrics != "not recorded" ||
		none.MissingSources != "detector lines, friction log, run metrics (not recorded)" {
		t.Errorf("no snapshot: %+v", none)
	}
}

// A successor's report lists its predecessors' friction too, each line
// prefixed with that run's id.
func TestSuccessorReportCarriesPredecessorFriction(t *testing.T) {
	pred, _ := json.Marshal(wf.RunStatus{Run: "r0", Degraded: []wf.DegradedData{{Unit: "Review#3", Kind: wf.DegradedEscalated, Cause: "git fetch: refused", Action: "refused"}}})
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/status.json").In(topWT)), shell.Result{Stdout: `{"Run":"r0.2","Predecessors":[` + string(pred) + `]}`})
	if p := renderedReport(t, r); !strings.Contains(p, "## Friction\n") || !strings.Contains(p, "- r0: Review#3: escalated: git fetch: refused -> refused") {
		t.Errorf("report lacks the predecessor's friction line:\n%s", p)
	}
}

// The Finish's upstream-feedback dispatch carries the friction log and the run
// metrics its FeedbackFacts read from status.json, a predecessor's first
// (sw-2ku item 102): never the absent value when the snapshot is there, even
// with no friction.md or metrics.md in the records.
func TestUpstreamFeedbackPromptCarriesFrictionAndMetrics(t *testing.T) {
	result := scResult(cleanReview(), scReportTip)
	r := newSuperCodeReportWorld(t, result)
	pred, _ := json.Marshal(wf.RunStatus{Run: "r0", Outcome: wf.Stalled, Terminal: "StopStalled", Tokens: 9, Progress: wf.Progress{Done: 4, Total: 4},
		Degraded: []wf.DegradedData{{Unit: "Review#3", Kind: wf.DegradedEscalated, Cause: "git fetch: refused", Action: "refused"}}})
	feedbackSourcesAre(r.world, scReportWT, "/records", map[string]bool{"friction": true, "metrics": true})
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/"+statusFileName)), shell.Result{Stdout: `{"Run":"r0.2","Predecessors":[` + string(pred) + `]}`})
	tr := r.run(t, Options{Autonomous: true}, result, wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}))
	ins, ok := firstIssued(t, tr)["UpstreamFeedback"]
	if !ok {
		t.Fatalf("no UpstreamFeedback dispatch: %v", tr.Route())
	}
	for _, want := range []string{"r0: Review#3: escalated: git fetch: refused -> refused", "r0: stalled at StopStalled; units 4/4; tokens 9; started ", "r0.2: running; units 0/0"} {
		if !strings.Contains(ins.Prompt, want) {
			t.Errorf("the UpstreamFeedback prompt lacks %q:\n%s", want, ins.Prompt)
		}
	}
	if !strings.Contains(ins.Prompt, "detector lines (not recorded)") {
		t.Errorf("the UpstreamFeedback prompt lists the friction log or the run metrics as missing:\n%s", ins.Prompt)
	}
}

// Fix-loop-depth 2, review round 2: the super-auto reporter (not only the
// standalone super-code one) lists every parked promotion finding, root and
// local, in its rendered report.md.
func TestSuperAutoReportListsParkedPromotionFindings(t *testing.T) {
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
	for _, want := range []string{"Parked: 1 (bd status deferred", "epic left open: 1 tasks parked", "parked E1.4 UNIQ-PARKED wire the CLI (task-blocked): BLOCKED_CONFLICT: main.go"} {
		if !strings.Contains(p, want) {
			t.Errorf("report.md lacks %q:\n%s", want, p)
		}
	}
	if strings.Contains(p, "UNIQ-UNPARKED") {
		t.Errorf("an un-parked bead reached the report:\n%s", p)
	}
}
