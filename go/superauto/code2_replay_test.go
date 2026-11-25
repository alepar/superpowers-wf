package superauto

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// code2Recording is the flash super-code rerun Code2 (engine 568c565, fork
// cddf4530), trimmed from its journal: the shape run_started recorded, the
// first round's join (seq 752) and RoundEnd output (756), the two withdrawals
// (569, 571), lf2-eoe.14's MergeGuard read (747) and closed-elsewhere head
// (750), the root terminal (813), and the tracker at the end of the run
// (final-tree.json, with each task's blocks edges).
type code2Recording struct {
	Source    string            `json:"source"`
	SHA256    string            `json:"sha256"`
	Sequences []int             `json:"sequences"`
	Shape     map[string]string `json:"shape"`
	Join      map[string]struct {
		Class    wf.OutcomeClass `json:"class"`
		Terminal string          `json:"terminal"`
		Result   *TaskResult     `json:"result"`
	} `json:"join"`
	RoundEnd struct {
		Completed    []string  `json:"completed"`
		PendingRetry []string  `json:"pendingRetry"`
		Escalated    []string  `json:"escalated"`
		Parked       []string  `json:"parked"`
		Round        codeRound `json:"round"`
	} `json:"roundEnd"`
	Withdrawn      []wf.WithdrawnData `json:"withdrawn"`
	MergeGuardBead bd.Issue           `json:"mergeGuardBead"`
	ClosedHead     string             `json:"closedHead"`
	Terminal       string             `json:"terminal"`
	Tree           []struct {
		ID        string    `json:"ID"`
		Status    bd.Status `json:"Status"`
		Assignee  string    `json:"Assignee"`
		BlockedBy []string  `json:"BlockedBy"`
	} `json:"tree"`
}

func loadCode2(t *testing.T) code2Recording {
	t.Helper()
	raw, err := os.ReadFile("testdata/replay/code2-flash.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec code2Recording
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	if rec.Terminal != "Blocked" || len(rec.Withdrawn) != 2 || rec.MergeGuardBead.Status != bd.Closed {
		t.Fatalf("fixture: terminal %q, %d withdrawals, MergeGuard read %q", rec.Terminal, len(rec.Withdrawn), rec.MergeGuardBead.Status)
	}
	return rec
}

func (rec code2Recording) tree() []treeRow {
	out := make([]treeRow, 0, len(rec.Tree))
	for _, b := range rec.Tree {
		out = append(out, treeRow{ID: b.ID, Status: string(b.Status), Assignee: b.Assignee, Type: "task"})
	}
	return out
}

// The current graph intentionally changes the landing results. A run on the
// recorded shape stays pinned. Compare the contract with and without exactly
// those fields so any other replay shape change still fails this test.
func TestReplayCode2ShapeRequiresPinForLandingEvidence(t *testing.T) {
	t.Parallel()
	rec := loadCode2(t)
	if len(rec.Shape) < 100 || rec.Shape["task/MergeGuard"] != "compute bool" {
		t.Fatalf("fixture shape: %d entries, MergeGuard %q", len(rec.Shape), rec.Shape["task/MergeGuard"])
	}
	var now map[string]string
	for _, r := range Registrations() {
		if r.Def.Name() != EntrySuperCode {
			continue
		}
		for _, j := range registeredCheckerFactory(t, r)().Run().Journal() {
			if j.Kind != wf.JournalRunStarted {
				continue
			}
			var data wf.RunStartedData
			if err := json.Unmarshal(j.Data, &data); err != nil {
				t.Fatal(err)
			}
			now = data.Shape
			break
		}
	}
	if len(now) == 0 {
		t.Fatal("the engine recorded no run_started shape")
	}
	was := withoutRetiredFeedback(rec.Shape)
	_, pinned := adoptableShape(was, now)
	if len(pinned) == 0 {
		t.Fatal("recorded shape unexpectedly adopts the new landing results")
	}
	for state, recorded := range was {
		name, field := "", ""
		switch {
		case strings.Contains(recorded, "superauto.CodeResult{"):
			name, field = "superauto.CodeResult{", "; Landings []superauto.TaskLanding"
		case strings.Contains(recorded, "superauto.TaskResult{"):
			name, field = "superauto.TaskResult{", "; Base string; Review superauto.TaskLandingReview"
		default:
			continue
		}
		// Shape diagnostics recognize the legacy renamed snapshots. The changed
		// results are terminal yields and seams which keep their recorded names.
		current := now[state]
		if !strings.Contains(current, name) || strings.Count(current, field) != 1 {
			t.Errorf("%s: missing landing evidence field %q", state, field)
			continue
		}
		current = strings.Replace(current, field, "", 1)
		current = strings.Replace(current, "superauto.CodeResult{ConflictSummary string; ", "superauto.CodeResult{", 1)
		now[state] = strings.Replace(current, "; RequirementConflict *superauto.requirementConflict", "", 1)
	}
	added, problems := adoptableShape(was, now)
	// This fixture pins Code and Finish. The amendment child and its nested
	// verifier and roast have their own pinned B3 shape check.
	added = slices.DeleteFunc(added, func(key string) bool {
		return !strings.HasPrefix(key, "finish/") && !strings.HasPrefix(key, "super-code/") && !strings.HasPrefix(key, "task/")
	})
	for _, p := range problems {
		t.Error(p)
	}
	if !slices.Equal(added, []string{"finish/CoordinatorCheck", "finish/FinalizeDroppedNits", "finish/FinishHandedOff", "finish/HandOff", "finish/HandOffCheck", "finish/HandedOff", "super-code/AmendRequirementConflict", "super-code/CodeConflictUnresolved", "super-code/CodeRequirementConflictHold", "super-code/ConflictFinishDependenciesChecked", "super-code/ConflictTasksRewired", "super-code/ExternalChange", "super-code/ExternalRecord", "super-code/ExternalReopen", "super-code/ExternalRepair", "super-code/FinishBuild", "super-code/FinishBuildGate", "super-code/FinishSmoke", "super-code/FinishSmokeGate", "super-code/ParkGate", "super-code/ParkTasks", "super-code/ParkedOnlyCheck", "super-code/PinRequirementConflict", "super-code/RecordRequirementConflictDirection", "super-code/RederiveConflictTasks", "super-code/RefixPlan", "super-code/RequirementConflictDecision", "super-code/RequirementConflictSnapshot", "super-code/ResolveRequirementConflict", "super-code/ResumeAfterRequirementConflict", "super-code/codeSnapshotWritten[RequirementConflictSnapshot]", "task/ClosedCheck", "task/ClosedReopen", "task/ClosedUnmerged", "task/RebaseCleanup", "task/RebaseReset", "task/ReviewPackage", "task/TaskLeftClosed", "task/TaskRequirementConflict"}) {
		t.Errorf("shape entries added since Code2: %v", added)
	}
}

// D1 on the recorded state. The round's join reproduces RoundEnd's recorded
// pendingRetry (lf2-eoe.10 and .11), and against the recorded tracker (.10
// closed and .11 claimed by "e2e fixture", through bd and not the workflow)
// ExternalRepair surfaces both, with the claim's holder. Nothing the run reads
// shows who made the changes, so neither is reopened without a person. Code2
// had no such state: the next round read an empty ready set and ended Blocked
// with no word of why.
func TestReplayCode2SurfacesExternalChanges(t *testing.T) {
	t.Parallel()
	rec := loadCode2(t)
	for _, w := range rec.Withdrawn {
		if w.Reason != "item left the source" {
			t.Fatalf("fixture withdrawal %+v", w)
		}
	}
	j := wf.MapResult[string, TaskResult]{Items: map[string]wf.Instance[TaskResult]{}}
	for id, in := range rec.Join {
		var r TaskResult
		if in.Result != nil {
			r = *in.Result
		}
		j.Items[id] = wf.Instance[TaskResult]{Class: in.Class, Terminal: in.Terminal, Result: r}
	}
	round := reduceRound(j, false, 0)
	out := tallyRound(codeRoundOut{}, j, round)
	if round != rec.RoundEnd.Round || !slices.Equal(out.PendingRetry, rec.RoundEnd.PendingRetry) || !slices.Equal(out.Completed, rec.RoundEnd.Completed) {
		t.Fatalf("join reduces to %s pending %v completed %v, recorded %s %v %v", round, out.PendingRetry, out.Completed, rec.RoundEnd.Round, rec.RoundEnd.PendingRetry, rec.RoundEnd.Completed)
	}
	got := externalChanges(out.PendingRetry, slices.Concat(out.Completed, out.Escalated, out.Parked), rec.tree(), 1)
	want := "lf2-eoe.10=closed lf2-eoe.11=in_progress=" + hex.EncodeToString([]byte("e2e fixture"))
	if got.Surface != want {
		t.Errorf("ExternalRepair surfaces %q, want %q", got.Surface, want)
	}
}

// D1 end to end on the recorded ids: lf2-eoe.9 runs first; .10 and .11 are
// changed through bd by their children (Code2 calls 34471, 34479, 34502) and
// withdrawn. Attended, the ExternalChange gate asks; the person reopens them,
// and they and .12 (blocked by .11, never offered in Code2) run and merge:
// the run drains. Autonomous, they are recorded and left as they are, and the
// run ends blocked on them, saying so, never in an outage.
func TestReplayCode2DirectTrackerWritesGoToAPerson(t *testing.T) {
	t.Parallel()
	loadCode2(t)
	run := func(autonomous bool, steps ...wftest.Step) (*wftest.Trace, *tracker, *wftest.World) {
		w := newGateWorld()
		tk := newTracker(w, trackedBead{ID: "lf2-eoe.9"}, trackedBead{ID: "lf2-eoe.10"}, trackedBead{ID: "lf2-eoe.11"}, trackedBead{ID: "lf2-eoe.12", BlockedBy: "lf2-eoe.11"})
		tk.liveTree = true
		wrote := false
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			tk.apply(e)
			if e.Adapter == "git" && e.Op == "worktree_add" && !wrote {
				wrote = true
				tk.closed["lf2-eoe.10"] = true  // bd update --claim, then bd close
				tk.claimed["lf2-eoe.11"] = true // bd update --claim
			}
		})
		tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: autonomous}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t), wftest.Cap(1)).Run(steps...)
		return tr, tk, w
	}
	var steps []wftest.Step
	steps = append(steps, taskScript(headH1)...)
	steps = append(steps, wftest.AnswerAt("ExternalChange", string(externalReopenAns)))
	for _, h := range []string{headH2, headH3, headHR} {
		steps = append(steps, taskScript(h)...)
	}
	tr, tk, w := run(false, append(steps, finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("attended: terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if !slices.Equal(tk.surfaced, []string{"lf2-eoe.10", "lf2-eoe.11"}) || !slices.Equal(tk.reopened, []string{"lf2-eoe.10", "lf2-eoe.11"}) {
		t.Errorf("attended: surfaced %v, reopened %v; want both surfaced, then reopened by the person", tk.surfaced, tk.reopened)
	}
	var closed []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "close" {
			closed = append(closed, e.Args["id"].(string))
		}
	}
	for _, id := range []string{"lf2-eoe.9", "lf2-eoe.10", "lf2-eoe.11", "lf2-eoe.12"} {
		if !slices.Contains(closed, id) {
			t.Errorf("attended: %s was not merged and closed by the run; closed %v", id, closed)
		}
	}

	// Autonomous: the changes are recorded and left as they are, and since
	// lf2-eoe.9 landed, the round that leaves only stuck work is partial: the
	// run parks the rest (lf2-eoe.12, stranded behind the claimed lf2-eoe.11)
	// and carries on to Finish instead of stopping blocked (fix-loop-depth §7).
	tr, tk, w = run(true, append(taskScript(headH1), finishScript()...)...)
	if tr.Terminal() != "harnessDrained" || len(tk.reopened) != 0 || !slices.Equal(tk.surfaced, []string{"lf2-eoe.10", "lf2-eoe.11"}) {
		t.Errorf("autonomous: terminal %q, surfaced %v, reopened %v; want both recorded, none reopened, the rest parked and Code drained (route %v)", tr.Terminal(), tk.surfaced, tk.reopened, tr.Route())
	}
	parked := false
	for _, e := range wftest.Applied(w) {
		parked = parked || (e.Adapter == "shell" && e.KeyID() == "park/"+ParkTaskStranded+"/lf2-eoe.12")
	}
	if !parked || !slices.Contains(tr.Route(), "super-code/ParkTasks") {
		t.Errorf("autonomous: lf2-eoe.12 was not parked (route %v)", tr.Route())
	}
}

// D2 on the recorded ids: lf2-eoe.14's review child closed the bead, MergeGuard
// read it closed (seq 747), and Code2 ended the task closed-elsewhere (750)
// with cdf7418 only on the task branch. The ancestry test now fails and the
// ClosedUnmerged gate asks; on the person's reopen the recorded head merges
// and closes as merged. (TestPersonCancelIsNeverMerged covers leave.)
func TestReplayCode2ClosedElsewhereUnintegratedMerges(t *testing.T) {
	t.Parallel()
	rec := loadCode2(t)
	if in := rec.Join["lf2-eoe.14"]; in.Terminal != "TaskClosedElsewhere" || in.Result == nil || in.Result.Head != rec.ClosedHead {
		t.Fatalf("fixture: lf2-eoe.14 settled %+v", in)
	}
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "lf2-eoe.14"})
	tk.liveTree = true
	tk.closedElsewhere["lf2-eoe.14"] = true
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor") // ClosedCheck: not on the integration branch
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(append(taskScript(rec.ClosedHead), wftest.AnswerAt("ClosedUnmerged", string(externalReopenAns))), finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if slices.ContainsFunc(tr.Route(), func(s string) bool { return strings.HasSuffix(s, "task/TaskClosedElsewhere") }) {
		t.Errorf("route %v counts the unmerged task done", tr.Route())
	}
	var merged bool
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" && e.Args["commit"] == rec.ClosedHead {
			merged = true
		}
	}
	if !merged {
		t.Errorf("the recorded head %s was never merged", rec.ClosedHead)
	}
}

// Why the checker missed D1 and D2. Every registered checker world keeps the
// tracker still apart from the run's own bd effects: a bead leaves bd ready
// only through the run's bd.close, and every bd show of a task reads open, so
// no run ever saw a withdrawal for a bead claimed or closed by someone else, or
// a closed bead at MergeGuard. And the stops those caused are sanctioned:
// CodeBlocked is a declared Stopped terminal reached by a "blocked" round, and
// TaskClosedElsewhere a declared Success, so neither lint nor a hostile run's
// liveness has a finding there.
//
// This is the registered supercode checker world, attended, with the tracker
// written the way Code2's children did: when t2 and t3 are cut, their
// children claim t2 and close t3 through bd, and t4 waits on t2. Under the
// all-good premise, liveness reports any route that does not end in success
// or a human gate. Without ExternalRepair the run ends Blocked here with no
// person asked (fuzz: liveness, all-good results cannot recover this run);
// with it, the ExternalChange gate is the human gate.
//
// D2 has no checker case: a task counted closed-elsewhere with its work
// unmerged still drains the run, a success, so no liveness premise separates
// it from a correct close. TestReplayCode2ClosedElsewhereUnintegratedMerges
// asserts the merge instead.
func TestCheckerChildWritesTrackerDirectly(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	var code wf.Registration
	for _, r := range Registrations() {
		if r.Def.Name() == EntrySuperCode {
			code = r
		}
	}
	code.DefaultOptions = Options{} // attended: a person answers the gate
	factory := registeredCheckerFactory(t, code, func(w *wftest.World) *tracker {
		tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"}, trackedBead{ID: "t3"}, trackedBead{ID: "t4", BlockedBy: "t2"})
		tk.liveTree = true
		// Each child writes its own bead when its task is cut, before its
		// first unit, as Code2's lf2-eoe.10 and .11 children did.
		wrote := map[string]bool{}
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			tk.apply(e)
			if e.Adapter != "git" || e.Op != "worktree_add" {
				return
			}
			path, _ := e.Args["path"].(string)
			for id, write := range map[string]map[string]bool{"t2": tk.claimed, "t3": tk.closed} {
				if strings.HasSuffix(path, "task-"+id) && !wrote[id] {
					wrote[id] = true
					write[id] = true
				}
			}
		})
		return tk
	})
	result := wftest.Check(factory, wftest.CheckConfig{MaxRuns: 16, CalibrationConfig: wftest.CalibrationConfig{Progress: checkerProgress(EntrySuperCode), Seeds: 4, MaxSteps: 128}})
	for _, p := range result.RealProblems {
		t.Errorf("child tracker writes: %s", p)
	}
	if result.LivenessSeeds == 0 {
		t.Errorf("no liveness simulation ran: %v", result)
	}
}
