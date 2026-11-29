package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// setAsideRecords runs a real design set-aside (level e1.1, whose
// decomposition agent blocked with children filed: setAsideWithFiledChildren;
// TestSpentRoutesEndNotReady runs a design past one to its end) and writes
// into dir what it left in the run's records: the design ledger with its gap, by the real ledger script, and
// parked.json with a row for each park the set-aside applied, as parkScript
// writes them on a tracker that takes the park
// (TestSetAsideLevelChildrenAgainstRealBd). It returns the ledgers' listing,
// parked.json and the real report-status line over the directory.
func setAsideRecords(t *testing.T, dir string) (listing, parked, status string) {
	t.Helper()
	tr, dw := setAsideWithFiledChildren(t)
	if !routeHas(tr, "DescendSpent") || tr.Terminal() == "DesignStopped" {
		t.Fatalf("the level was not set aside: terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	listing = writtenLedgers(t, dw, dir)
	var rows []ParkedEntry
	for _, e := range appliedKeys(dw, "park/") {
		argv := argvOf(e)
		reason, _ := e.Args["stdin"].(string)
		rows = append(rows, ParkedEntry{ID: argv[4], Title: "task " + argv[4], Kind: argv[5], Step: argv[6], Reason: reason, Parked: true, Prior: "open"})
	}
	if len(rows) != 2 || rows[0].ID != "e1.1.1" || rows[1].ID != "e1.1.3.1" || rows[0].Kind != ParkTaskStranded {
		t.Fatalf("the set-aside parked %+v, want e1.1.1 and e1.1.3.1 as stranded tasks", rows)
	}
	raw, err := json.Marshal(rows)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ParkedPath), raw, 0o644); err != nil {
		t.Fatal(err)
	}
	status = gapStatus(t, dir)
	if !strings.HasPrefix(status, "status: not ready") {
		t.Fatalf("report-status printed %q over the set-aside's records", status)
	}
	return listing, string(raw), status
}

// setAsideTrackerReads answers the code phase's tracker reads as real bd
// answers them after that set-aside (TestSetAsideLevelChildrenAgainstRealBd
// shows the real replies): nothing ready, nothing close-eligible (the root
// and the level each keep a child that is not closed), the tree with the
// level a pending epic, its two parked children deferred under the run's
// marker and the child someone holds in progress, and parked.json.
func setAsideTrackerReads(w *wftest.World, parked string) {
	tree, _ := json.Marshal([]treeRow{
		{ID: "e1.1", Status: "open", Type: "epic", Labels: []string{"sp:E1", "sp:needs-design"}},
		{ID: "e1.1.1", Status: "deferred", Type: "task", Labels: []string{"sp:E1", "sp:parked:s1"}},
		{ID: "e1.1.2", Status: "in_progress", Assignee: "someone", Type: "task", Labels: []string{"sp:E1"}},
		{ID: "e1.1.3", Status: "open", Type: "epic", Labels: []string{"sp:E1"}},
		{ID: "e1.1.3.1", Status: "deferred", Type: "task", Labels: []string{"sp:E1", "sp:parked:s1"}},
		{ID: "e1.1.4", Status: "closed", Type: "task", Labels: []string{"sp:E1"}},
	})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			var value any
			argv := argvOfRead(d)
			switch {
			case d.Adapter == "bd" && d.Op == "ready":
				value = []TaskItem{}
			case d.Adapter == "bd" && d.Op == "epic_close_eligible":
				value = []string{}
			case isTreeRead(d):
				value = shell.Result{Stdout: string(tree)}
			case d.Adapter == "shell" && len(argv) > 3 && argv[3] == "parked-read":
				value = shell.Result{Stdout: parked}
			case isArgvRead(d, refixFactsScript):
				// No task is left open, so no prerequisite is listed.
				value = shell.Result{Stdout: "{}"}
			default:
				return next(d)
			}
			raw, _ := json.Marshal(value)
			return raw, true
		}
	})
}

// A code phase that starts over a tree whose only work the design set-aside
// parked has nothing to dispatch and nothing to close. The real Code child,
// under the standalone super-code entry, must hand off partial: through the
// finish, never CodeBlocked (which the entry ends as a stop held on a
// blocker bead for a person), with the report not ready naming the gap and
// the parked tasks.
func TestStandaloneCodeOverASetAsideLevelHandsOffPartial(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	listing, parked, status := setAsideRecords(t, dir)
	w, params, assets := standaloneWorld(t, "")
	wftest.Set(w, fsx.Exists("/wt"), false)
	setAsideTrackerReads(w, parked)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			argv := argvOfRead(d)
			switch {
			case d.Adapter == "shell" && len(argv) > 3 && argv[3] == "promo-ledgers":
				v, _ := json.Marshal(shell.Result{Stdout: listing})
				return v, true
			case d.Adapter == "shell" && len(argv) > 3 && strings.HasSuffix(argv[1], "/super-auto/scripts/report-status") && argv[3] == "--tip":
				out, err := exec.Command("bash", "../../skills/super-auto/scripts/report-status", filepath.Join(dir, RunMDPath), "--tip", "3f9c2e1").Output()
				if err != nil {
					t.Errorf("report-status: %v", err)
				}
				v, _ := json.Marshal(shell.Result{Stdout: string(out)})
				return v, true
			}
			return next(d)
		}
	})
	tr := wftest.New(SuperCode(), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(assets), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(
		wftest.SubmitAt("FinalRev", cleanReview()), wftest.AnswerAt("finish/Menu", "coordinator"))
	endsPartialOverTheSetAside(t, tr, "Drained", status, deliveredText(t, wftest.Applied(w), "report", "/records/"+ReportPath))
}

// endsPartialOverTheSetAside asserts the end of a run whose code phase had
// only set-aside work: the Code child went from the empty round through
// RefixPlan and ParkedOnlyCheck to the finish and drained, never blocked and never through a
// person's gate inside it; the run ended partial at terminal; and report.md
// carries the real status line, a not-ready verdict, the gap and both parked
// tasks.
func endsPartialOverTheSetAside(t *testing.T, tr *wftest.Trace, terminal, status, report string) {
	t.Helper()
	route := tr.Route()
	at := func(name string) int { return slices.Index(route, "super-code/"+name) }
	if tr.Terminal() != terminal || at("RefixPlan") < 0 || at("ParkedOnlyCheck") != at("RefixPlan")+1 || at("FinishBuildGate") != at("RefixPlan")+2 || at("FinalRev") < 0 || at("CodeDrained") < 0 {
		t.Fatalf("terminal %q, want %s with the Code child going RefixPlan -> ParkedOnlyCheck -> FinishBuildGate -> ... -> FinalRev -> CodeDrained: %v", tr.Terminal(), terminal, route)
	}
	for _, s := range []string{"CodeBlocked", "CodeStalled", "ParkGate", "ExternalChange", "Blocked", "Stalled"} {
		if routeHas(tr, s) {
			t.Errorf("the run went through %s: %v", s, route)
		}
	}
	if got := runEndedOutcome(t, tr); got != wf.Partial {
		t.Errorf("run_ended outcome = %s, want partial", got)
	}
	if line := firstLine(report); line != status {
		t.Errorf("report.md's status line is %q, want the real script's %q", line, status)
	}
	if verdict := scSection(report, "Verdict"); !strings.HasPrefix(strings.TrimSpace(verdict), "Not ready.") || !strings.Contains(verdict, "work task parked: e1.1.1 (task-stranded)") {
		t.Errorf("Verdict is not a not-ready one naming the parked work:\n%s", verdict)
	}
	for _, s := range []string{"\noutcome: partial", "Descend could not act", "children filed before the level was left unfinished, deferred: e1.1.1, e1.1.3.1", "in progress, not deferred: e1.1.2",
		"epic left open: 2 tasks parked", "parked e1.1.1 task e1.1.1 (task-stranded)", "parked e1.1.3.1 task e1.1.3.1 (task-stranded)"} {
		if !strings.Contains(report, s) {
			t.Errorf("report.md lacks %q:\n%s", s, report)
		}
	}
	for _, s := range []string{"Ready to land", "No work was dropped"} {
		if strings.Contains(report, s) {
			t.Errorf("report.md says %q:\n%s", s, report)
		}
	}
	t.Logf("route: %v", route)
	t.Logf("report.md:\n%s", report)
}

// The same end under super-auto, with the real Code child in place of the
// fake one the other top-level tests run: the parent collects a drained Code
// and reports, where before it collected a blocked one with the stalled
// status and no final review.
func TestSuperAutoOverASetAsideLevelHandsOffPartial(t *testing.T) {
	t.Parallel()
	needBash(t)
	dir := t.TempDir()
	listing, parked, status := setAsideRecords(t, dir)
	r := newTopRun(t)
	setAsideTrackerReads(r.world, parked)
	wftest.Set(r.world, bd.Show("E1"), bd.Issue{ID: "E1", Status: bd.Open})
	// The Code child's snapshot writes land in files and are read back from
	// it, as its snapshot verification requires.
	files := make(codeSnapshotFiles)
	r.onApply = files.apply
	stamps := &tracker{files: files, reviewWrites: map[string]int{}}
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if raw, ok := files.read(d); ok {
				var res wf.RunResult
				if argv := argvOfRead(d); len(argv) == 2 && argv[1] == topRun1 && json.Unmarshal(raw, &res) == nil {
					// run.md keeps the phase line the finish reads.
					res.Stdout = "phase: finish\n" + res.Stdout
					raw, _ = json.Marshal(res)
				}
				return raw, true
			}
			if raw, ok := stamps.stampRead(d); ok {
				return raw, true
			}
			if argv := argvOfRead(d); d.Adapter == "shell" && len(argv) > 3 && argv[3] == "promo-ledgers" {
				v, _ := json.Marshal(shell.Result{Stdout: listing})
				return v, true
			}
			return next(d)
		}
	})
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1", "--predecessor", "").In(topWT)),
		shell.Result{Stdout: status + "\n"})
	def := buildDefinition(fakeDesign(), Code(), fakeRoastNamed("fake-super-roast"), fakeRedesignNamed("fake-redesign-cycle"), Finish())
	tr := wftest.New(def, wftest.WithOptions(Options{Autonomous: true, SkipCodeRoast: true}), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t)).
		Run(append([]wftest.Step{designDone(), wftest.SubmitAt("FinalRev", cleanReview())}, reportSteps()...)...)
	endsPartialOverTheSetAside(t, tr, "Done", status, appliedReport(t, r.world))
}

// The hand-off is only for work that waits on no blocker. An open,
// unassigned task left after a launch that dispatched nothing is held by a
// blocker, and keeps the blocked stop; so does a tree with nothing parked by
// the run.
func TestOnlyParkedWorkLeft(t *testing.T) {
	t.Parallel()
	parked := []ParkedEntry{{ID: "p1", Kind: ParkTaskStranded, Parked: true}, {ID: "p2", Kind: ParkTaskStranded, Parked: false, NotParked: "changed meanwhile"}}
	epic := treeRow{ID: "E1.1", Status: "open", Type: "epic"}
	p1 := treeRow{ID: "p1", Status: "deferred", Type: "task"}
	for _, tc := range []struct {
		name string
		tree []treeRow
		want bool
	}{
		{"the run's parked task alone", []treeRow{epic, p1}, true},
		{"with a closed task", []treeRow{epic, p1, {ID: "c", Status: "closed", Type: "task"}}, true},
		{"with a task someone holds", []treeRow{epic, p1, {ID: "h", Status: "in_progress", Assignee: "someone", Type: "task"}}, true},
		{"with a task someone else deferred", []treeRow{epic, p1, {ID: "d", Status: "deferred", Type: "task"}}, true},
		{"with a blocker bead", []treeRow{epic, p1, {ID: "b", Status: "open", Type: "task", Labels: []string{"blocker"}}}, true},
		{"with an open, unassigned task", []treeRow{epic, p1, {ID: "o", Status: "open", Type: "task"}}, false},
		{"with a task in bd's blocked status", []treeRow{epic, p1, {ID: "o", Status: "blocked", Type: "task"}}, false},
		{"a park that did not take, reopened", []treeRow{epic, {ID: "p2", Status: "open", Type: "task"}}, false},
		{"a parked row brought back to open", []treeRow{epic, {ID: "p1", Status: "open", Type: "task"}}, false},
		{"nothing parked by the run", []treeRow{epic, {ID: "d", Status: "deferred", Type: "task"}}, false},
		{"no work at all", []treeRow{epic}, false},
	} {
		if got := onlyParkedWorkLeft(tc.tree, parked); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// A launch that dispatched nothing over an open task nobody parked still
// stops blocked: ParkedOnlyCheck hands off only the run's own parked work.
func TestNothingDispatchedOverUnparkedWorkStillStopsBlocked(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w)
	tree, _ := json.Marshal([]treeRow{{ID: "t1", Status: "open", Type: "task", Deps: []string{"x1"}}})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			var value any
			argv := argvOfRead(d)
			switch {
			case d.Adapter == "bd" && d.Op == "epic_close_eligible":
				value = []string{}
			case isTreeRead(d):
				value = shell.Result{Stdout: string(tree)}
			case d.Adapter == "shell" && len(argv) > 3 && argv[3] == "parked-read":
				value = shell.Result{}
			default:
				return next(d)
			}
			raw, _ := json.Marshal(value)
			return raw, true
		}
	})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(wftest.Resume())
	route := tr.Route()
	if i := slices.Index(route, "super-code/ParkedOnlyCheck"); tr.Terminal() != "harnessBlocked" || i < 1 || route[i-1] != "super-code/RefixPlan" || !routeHas(tr, "CodeBlocked") {
		t.Fatalf("terminal %q, want the blocked stop through RefixPlan and ParkedOnlyCheck: %v", tr.Terminal(), route)
	}
}
