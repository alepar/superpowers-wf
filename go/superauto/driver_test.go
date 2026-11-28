package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The configuration smoke: the roast round (super-auto's judge Map over the
// findings files, a sub-definition of Definition()) played by the paged
// coordinator of wftest under harness caps of 1, 4 and 16, with the
// coordinator dying at each attempt-machine point, and with its dynamic sources
// moving. A cap or a death changes timing and unit names, never the outcome.

// roundParams are the run parameters of the roast harness.
func roundParams() map[string]string {
	return map[string]string{"slug": roastTestSlug, "runTag": "tag1", "coordinatorSource": "none: test run", "records": "records", "workdir": ".", "integrationWorktree": ".", "base": "main"}
}

// pagedRound plays one PR roast round (the round of TestRoastPRConverged) under
// a paged coordinator with harness cap n. The RoastAssembler answer is added
// ahead of script.
func pagedRound(t *testing.T, r *roastRun, n int, script ...wftest.Step) *wftest.Trace {
	t.Helper()
	steps := append([]wftest.Step{wftest.SubmitAt("RoastAssembler", r.assembled)}, script...)
	return wftest.New(roastHarness(r.in), wftest.WithAssets(r.skills), wftest.WithParams(roundParams()),
		wftest.WithWorld(r.world), wftest.WithTB(t), wftest.Cap(n)).Run(steps...)
}

// roundHead is the round's script up to the findings being deduped: triage, two
// scouts, the dedupe. The writer and the judge Map follow inline.
// pagedInput is round 2 with the fixture's finding applied by the previous fix
// pass: these tests compare scheduling outcomes, not convergence, and need a
// converged baseline.
func pagedInput() RoastInput { return settledByFix(prInput(2), prRoundKey) }

func roundHead() []wftest.Step {
	return prRound(nil, okReport)[:4]
}

// roundTail is the reporter's answer after the panels.
func roundTail() wftest.Step {
	return wftest.SubmitAt("RoastReporter", okReport)
}

// roundOutcome is what a configuration must not change: the terminal, the route
// and, per state, the multiset of outputs the engine accepted. Unit names,
// attempt numbers, tokens and timing are left out on purpose.
type roundOutcome struct {
	Terminal string
	Route    []string
	Accepted map[string][]string
}

func outcome(tr *wftest.Trace) roundOutcome {
	o := roundOutcome{Terminal: tr.Terminal(), Route: tr.Route(), Accepted: map[string][]string{}}
	wd, _ := os.Getwd()
	type key struct {
		instance, state string
		attempt         int
	}
	out := map[key]string{} // the last submitted output per attempt
	for _, rec := range tr.Journal() {
		k := key{rec.Instance, rec.State, rec.Attempt}
		switch rec.Kind {
		case wf.JournalSubmitted:
			var d struct{ Output json.RawMessage }
			if json.Unmarshal(rec.Data, &d) == nil {
				out[k] = strings.ReplaceAll(string(d.Output), wd, "<wd>")
			}
		case wf.JournalAccepted:
			if s, ok := out[k]; ok {
				o.Accepted[rec.State] = append(o.Accepted[rec.State], s)
			}
		}
	}
	for _, v := range o.Accepted {
		slices.Sort(v)
	}
	return o
}

// waveOutcome is the round's outcome under wave play (no paged coordinator).
func waveOutcome(t *testing.T, script []wftest.Step) roundOutcome {
	t.Helper()
	r := newRoastRun(t, pagedInput(), []string{"correctness"}, readyOK, false)
	tr := r.run(script...)
	o := outcome(tr)
	if o.Terminal != "rhConverged" || len(o.Accepted["RoastSeatJudge"]) != 3 {
		t.Fatalf("wave baseline %s is not a converged round with three seat votes: %v", o.Terminal, o.Accepted["RoastSeatJudge"])
	}
	return o
}

func fullScript() []wftest.Step {
	return append(append(roundHead(), panelSteps(true, false, false)...), roundTail())
}

func assertSameOutcome(t *testing.T, what string, got, want roundOutcome) {
	t.Helper()
	if got.Terminal != want.Terminal {
		t.Errorf("%s: terminal %q, want %q", what, got.Terminal, want.Terminal)
	}
	if !slices.Equal(got.Route, want.Route) {
		t.Errorf("%s: route differs\n got: %v\nwant: %v", what, got.Route, want.Route)
	}
	for state, w := range want.Accepted {
		if !slices.Equal(got.Accepted[state], w) {
			t.Errorf("%s: accepted outputs of %s\n got: %v\nwant: %v", what, state, got.Accepted[state], w)
		}
	}
	for state := range got.Accepted {
		if _, ok := want.Accepted[state]; !ok {
			t.Errorf("%s: accepted outputs of %s that wave play never accepted", what, state)
		}
	}
}

func assertCapOutcome(t *testing.T, n int) {
	t.Helper()
	want := waveOutcome(t, fullScript())
	r := newRoastRun(t, pagedInput(), []string{"correctness"}, readyOK, false)
	tr := pagedRound(t, r, n, fullScript()...)
	assertSameOutcome(t, fmt.Sprintf("cap %d", n), outcome(tr), want)
	if lost := tr.Lost(); len(lost) != 0 {
		t.Errorf("cap %d lost %v, want nothing", n, lost)
	}
	if spent := tr.RetriesSpent(); spent != 0 {
		t.Errorf("cap %d spent %d retries, want 0", n, spent)
	}
}

func TestSuperautoCap1(t *testing.T)  { assertCapOutcome(t, 1) }
func TestSuperautoCap4(t *testing.T)  { assertCapOutcome(t, 4) }
func TestSuperautoCap16(t *testing.T) { assertCapOutcome(t, 16) }

// assertDeathOutcome kills the coordinator at at during the roast judges, starts
// a new one and finishes the round: the same outcome as wave play, the lost
// attempts recovered, no retry spent. votesBefore is how many seat votes land
// before the new coordinator (AfterDone dies inside the first of them).
// A seat only handed out when the coordinator died is re-offered under the same
// name, not lost; a claimed seat is lost (with wantCause, when given) and
// reissued.
func assertDeathOutcome(t *testing.T, at wftest.KillPoint, votesBefore int, wantLost int, wantCause string) {
	t.Helper()
	want := waveOutcome(t, fullScript())
	panel := panelSteps(true, false, false)
	steps := append(roundHead(), wftest.KillCoordinator(at))
	steps = append(steps, panel[:votesBefore]...)
	steps = append(steps, wftest.NewCoordinator())
	steps = append(steps, panel[votesBefore:]...)
	steps = append(steps, roundTail())
	r := newRoastRun(t, pagedInput(), []string{"correctness"}, readyOK, false)
	tr := pagedRound(t, r, 4, steps...)
	assertSameOutcome(t, at.String(), outcome(tr), want)
	if spent := tr.RetriesSpent(); spent != 0 {
		t.Errorf("%s: %d retries spent, want 0 on lost attempts", at, spent)
	}
	if lost := tr.Lost(); len(lost) != wantLost {
		t.Errorf("%s: lost %v, want %d lost attempts", at, lost, wantLost)
	} else if wantCause != "" {
		for _, l := range lost {
			if !strings.HasSuffix(l, ": "+wantCause) {
				t.Errorf("%s: lost %s, want cause %q", at, l, wantCause)
			}
		}
	}
	if got := tr.Sessions(); !slices.Equal(got, []string{"wftest-1", "wftest-2"}) {
		t.Errorf("%s: sessions %v, want wftest-1 and wftest-2", at, got)
	}
	if n := len(issued(t, tr, "RoastSeatJudge")); n < 3+wantLost {
		t.Errorf("%s: %d seat instructions issued, want the 3 seats plus a reissue per lost attempt", at, n)
	}
}

func TestSuperautoDeathAfterNext(t *testing.T)  { assertDeathOutcome(t, wftest.AfterNext, 0, 0, "") }
func TestSuperautoDeathAfterSpawn(t *testing.T) { assertDeathOutcome(t, wftest.AfterSpawn, 0, 0, "") }
func TestSuperautoDeathAfterStarted(t *testing.T) {
	assertDeathOutcome(t, wftest.AfterStarted, 0, 1, wf.LostCauseSpawn)
}
func TestSuperautoDeathWhileRunning(t *testing.T) {
	assertDeathOutcome(t, wftest.WhileRunning, 0, 1, wf.LostCauseOrphan)
}
func TestSuperautoDeathAfterDone(t *testing.T) { assertDeathOutcome(t, wftest.AfterDone, 1, 1, "") }

// The code round's bead source moves between hand-outs: t1 is handed out, then
// t2 is closed elsewhere and t3 becomes ready. The new bead runs; the closed one
// is withdrawn and never handed out. No unit of it ran, so nothing links the
// close to the run's own child: ExternalRepair surfaces it (the autonomous
// policy leaves it closed and records it) and never undoes the close.
func TestSuperautoReadySetChangesBetweenNext(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
	tk.liveTree = true
	wftest.Set(w, bd.Show("t3"), bd.Issue{ID: "t3", Title: "Task t3", Description: "Body of t3", Status: bd.Open})
	moved := false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		tk.apply(e)
		switch {
		case e.Adapter == "git" && e.Op == "worktree_add" && !moved:
			moved = true // t1 was handed out: the source changes before the next hand-out
			tk.closed["t2"] = true
			tk.beads = append(tk.beads, trackedBead{ID: "t3"})
		}
	})
	steps := append(append(taskScript(headH1), taskScript(headH3)...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t), wftest.Cap(1)).Run(steps...)

	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if !moved {
		t.Fatal("the source never moved: no task worktree was cut")
	}
	var closed []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "close" {
			closed = append(closed, e.Args["id"].(string))
		}
	}
	if !slices.Equal(closed, []string{"t1", "t3"}) {
		t.Errorf("beads closed by the round %v, want t1 and t3 (t2 was closed elsewhere)", closed)
	}
	if len(tk.reopened) != 0 || !slices.Equal(tk.surfaced, []string{"t2"}) {
		t.Errorf("reopened %v, surfaced %v; want t2 surfaced and left closed", tk.reopened, tk.surfaced)
	}
	var withdrawn []string
	for _, r := range records(tr, wf.JournalWithdrawn) {
		var d wf.WithdrawnData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		withdrawn = append(withdrawn, d.Name)
	}
	if len(withdrawn) != 1 || !strings.Contains(withdrawn[0], "t2") {
		t.Errorf("withdrawn %v, want exactly t2's unit", withdrawn)
	}
	var handed []string
	for _, r := range records(tr, wf.JournalHandedOut) {
		handed = append(handed, r.Instance)
		if strings.Contains(r.Instance, "t2") {
			t.Errorf("t2 was handed out as %s although it left the source first", r.Instance)
		}
	}
	for _, id := range []string{"t1", "t3"} {
		if !slices.ContainsFunc(handed, func(h string) bool { return strings.Contains(h, id) }) {
			t.Errorf("%s was never handed out; handed %v", id, handed)
		}
	}
	if spent := tr.RetriesSpent(); spent != 0 {
		t.Errorf("%d retries spent, want 0", spent)
	}
}

// confirmVotes scripts n confirming seat votes.
func confirmVotes(n int) []wftest.Step {
	var steps []wftest.Step
	for range n {
		steps = append(steps, wftest.SubmitAt("RoastSeatJudge",
			RoastSeatVote{Verdict: "CONFIRM", Severity: "Should-fix", Evidence: "seat evidence"}))
	}
	return steps
}

// growFindings makes a second findings file, a copy of f1, appear the second
// time the round lists its findings dir: after the first panel is handed out.
func growFindings(t *testing.T, r *roastRun) (grown func() bool) {
	t.Helper()
	reads, done := 0, false
	r.onGlob = func() {
		if reads++; reads < 2 || done {
			return
		}
		data, err := os.ReadFile(filepath.Join(roundFindingsDir(), "f000000001.json"))
		if err != nil {
			t.Errorf("the writer's f1.json is missing when the source grows: %v", err)
			return
		}
		data = []byte(strings.Replace(string(data), `"f1"`, `"f2"`, 1))
		if err := os.WriteFile(filepath.Join(roundFindingsDir(), "f000000002.json"), data, 0o644); err != nil {
			t.Error(err)
		}
		done = true
	}
	return func() bool { return done }
}

// The findings file set grows while the judges run: the new file gets its
// own initial seats, and agreement on both panels dispatches no refute.
func TestSuperautoFindingsGrowWhileJudging(t *testing.T) {
	r := newRoastRun(t, pagedInput(), []string{"correctness"}, readyOK, false)
	grown := growFindings(t, r)
	steps := append(roundHead(), append(panelSteps(false, false, false)[:2], panelSteps(false, false, false)[:2]...)...)
	tr := pagedRound(t, r, 1, append(steps, roundTail())...)

	if !grown() {
		t.Fatal("the findings dir was never listed a second time: the source did not grow")
	}
	if tr.Terminal() != "rhConverged" {
		t.Fatalf("terminal %q, want rhConverged; route %v", tr.Terminal(), tr.Route())
	}
	panels := 0
	for _, s := range tr.Route() {
		if strings.HasSuffix(s, "/RoastPanelSettled") {
			panels++
		}
	}
	if panels != 2 {
		t.Errorf("%d confirmed panels, want 2: f1 and the file that appeared mid-round", panels)
	}
	for _, seat := range issued(t, tr, "RoastSeatJudge") {
		if strings.Contains(seat.Prompt, "SEAT refute") {
			t.Error("agreeing panel dispatched refute")
		}
	}
	if votes := len(outcome(tr).Accepted["RoastSeatJudge"]); votes != 4 {
		t.Errorf("%d seat votes accepted, want 4 (two per panel)", votes)
	}
	if spent := tr.RetriesSpent(); spent != 0 {
		t.Errorf("%d retries spent, want 0", spent)
	}
}

// Disagreement waits for one fresh refute decision rather than settling on
// the first initial vote or treating the tiebreak as a late vote.
func TestSuperautoSplitWaitsForRefute(t *testing.T) {
	r := newRoastRun(t, pagedInput(), []string{"correctness"}, readyOK, false)
	steps := append(roundHead(), panelSteps(true, false, false)...)
	tr := pagedRound(t, r, 2, append(steps, roundTail())...)
	if tr.Terminal() != "rhConverged" || !routed(tr, "super-roast/super-roast-judge-panel/RoastPanelSettled") {
		t.Fatalf("terminal %q, route %v: want settled panel", tr.Terminal(), tr.Route())
	}
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) != 3 {
		t.Fatalf("got %d seats, want two initial seats and one tiebreak", len(seats))
	}
	mustContain(t, "tiebreak prompt", seats[2].Prompt, "SEAT refute")
	if n := len(records(tr, wf.JournalLateVote)); n != 0 {
		t.Errorf("%d late votes, want none", n)
	}
	if votes := len(outcome(tr).Accepted["RoastSeatJudge"]); votes != 3 {
		t.Errorf("%d votes, want all 3 before settling", votes)
	}
	if spent := tr.RetriesSpent(); spent != 0 {
		t.Errorf("%d retries, want 0", spent)
	}
}

// A crash after filing intent must replay the keyed bead and the original
// invocation, rather than diagnose again or spend another suite/repair budget.
func TestSuperautoSweepRepairFilingReplay(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	record := repairWorld(t, r, "fail", "pass")
	// If the crash is not taken this effect would be applied. Recovery instead
	// observes the already-filed keyed bead, proving the replay path was used.
	// The key as engine v0.4.18 binds it: the bound title's "/" escaped.
	wftest.EffectDone(r.world, "bd", "create", bd.IssueKey("sp:E1", "sweep-sweep-repair-1%2Fparser: repair parser"))
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{{ID: "F1", Title: "sweep-sweep-repair-1/parser: repair parser"}})
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), wftest.CrashAfterIntent("bd", "create"), wftest.Resume(), codeDrained())
	if count(tr.Route(), "SweepFix") != 1 || count(tr.Route(), "SweepRepairCode") != 1 || count(tr.Route(), "ReportSweep") != 2 || !slices.Contains(tr.Route(), "ReportRender") {
		t.Fatalf("replayed route %v", tr.Route())
	}
	if len(record.Measurements) != 2 || !slices.Equal(record.Invocations, []string{"sweep-repair-1"}) {
		t.Fatalf("replayed record %+v", record)
	}
	issues, _ := regressionEffects(r)
	if len(issues) != 0 {
		t.Fatalf("reapplied already-filed bead: %+v", issues)
	}
	intents := 0
	done := 0
	for _, event := range tr.Journal() {
		if event.Kind == wf.JournalEffectIntent && strings.Contains(string(event.Data), `"create"`) && strings.Contains(string(event.Data), "sweep-sweep-repair-1/parser: repair parser") {
			intents++
		}
		if event.Kind == wf.JournalEffectResult && strings.Contains(string(event.Data), `"done"`) {
			done++
		}
	}
	if intents != 1 || done != 1 {
		t.Fatalf("filing replay intents=%d done-check results=%d", intents, done)
	}
}
