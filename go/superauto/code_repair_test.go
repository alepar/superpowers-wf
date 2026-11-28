package superauto

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// scratchBD is a throwaway git repo with a bd database, whose git user.name
// (bd's default actor) is "runner". It skips when bd, jq or git is missing.
type scratchBD struct {
	t   *testing.T
	dir string
}

func newScratchBD(t *testing.T) scratchBD {
	t.Helper()
	for _, tool := range []string{"bd", "jq", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	s := scratchBD{t: t, dir: t.TempDir()}
	s.run(nil, "git", "init", "-q")
	s.run(nil, "git", "config", "user.name", "runner")
	s.run(nil, "bd", "init", "--prefix", "tt")
	return s
}

func (s scratchBD) run(env []string, name string, args ...string) string {
	s.t.Helper()
	cmd := exec.Command(name, args...)
	cmd.Dir = s.dir
	cmd.Env = append(append(os.Environ(), "BEADS_ACTOR="), env...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("%s %v: %v\n%s", name, args, err, out)
	}
	return string(out)
}

func (s scratchBD) create(title string) string {
	var is struct{ ID string }
	if err := json.Unmarshal([]byte(s.run(nil, "bd", "create", "--title", title, "--json")), &is); err != nil {
		s.t.Fatal(err)
	}
	return is.ID
}

func (s scratchBD) state(id string) (string, string) {
	out := s.run(nil, "bd", "show", id, "--json")
	var v []struct{ Status, Assignee string }
	if json.Unmarshal([]byte(out), &v) != nil || len(v) != 1 {
		var one struct{ Status, Assignee string }
		if err := json.Unmarshal([]byte(out), &one); err != nil {
			s.t.Fatalf("bd show %s: %s", id, out)
		}
		return one.Status, one.Assignee
	}
	return v[0].Status, v[0].Assignee
}

// repair runs the real externalRepairScript as the effect does, with run.md
// under the scratch dir; it returns stdout and the exit code.
func (s scratchBD) repair(mode, pairs string) (string, int) {
	s.t.Helper()
	cmd := exec.Command("bash", "-c", externalRepairScript, "external-repair", mode, filepath.Join(s.dir, "run.md"), pairs)
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
	out, err := cmd.Output()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		s.t.Fatal(err)
	}
	return string(out), code
}

func (s scratchBD) externalChange() string {
	raw, _ := os.ReadFile(filepath.Join(s.dir, "run.md"))
	for _, l := range strings.Split(string(raw), "\n") {
		if v, ok := strings.CutPrefix(l, "  externalChange: "); ok {
			return v
		}
	}
	return ""
}

// The real repair script against a real tracker. record leaves every task as
// it is and notes it in run.md with its claim's holder. person reopens a
// close still closed, and releases a claim only from the holder that was
// shown: a claim a third actor took since, and a task a person deferred since,
// are left as they are and noted. A replay after a partial apply changes
// nothing more and keeps one note per task. A failed bd write and a failed
// run.md write both fail the script.
func TestExternalRepairScript(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	closed, foreign, taken, deferred := s.create("closed"), s.create("foreign"), s.create("taken"), s.create("deferred")
	s.run(nil, "bd", "close", closed)
	s.run([]string{"BEADS_ACTOR=someone-else"}, "bd", "update", foreign, "--claim")
	s.run([]string{"BEADS_ACTOR=someone-else"}, "bd", "update", taken, "--claim")
	s.run(nil, "bd", "close", deferred)
	shown := func(id, who string) string { return id + "=in_progress=" + hex.EncodeToString([]byte(who)) }
	pairs := closed + "=closed " + shown(foreign, "someone-else") + " " + shown(taken, "someone-else") + " " + deferred + "=closed"

	if _, code := s.repair("record", pairs); code != 0 {
		t.Fatalf("record exited %d", code)
	}
	if st, _ := s.state(closed); st != "closed" {
		t.Errorf("record changed %s to %s", closed, st)
	}
	if note := s.externalChange(); !strings.Contains(note, foreign+" (claimed by someone-else outside the run)") || !strings.Contains(note, closed+" (closed outside the run)") || strings.Contains(note, "left as it is") {
		t.Errorf("externalChange %q: want each observation recorded neutrally, no decision yet", note)
	}

	// Between the record and the person's answer: a third actor takes over
	// one claim and a person defers one close.
	s.run(nil, "bd", "update", taken, "--status", "open", "--assignee", "", "--force")
	s.run([]string{"BEADS_ACTOR=third"}, "bd", "update", taken, "--claim")
	s.run(nil, "bd", "update", deferred, "--status", "deferred")
	// A partial apply, then the whole effect again (a recovery re-run).
	if _, code := s.repair("person", closed+"=closed"); code != 0 {
		t.Fatalf("partial person exited %d", code)
	}
	out, code := s.repair("person", pairs)
	if code != 0 {
		t.Fatalf("person exited %d: %s", code, out)
	}
	for id, want := range map[string][2]string{closed: {"open", ""}, foreign: {"open", ""}, taken: {"in_progress", "third"}, deferred: {"deferred", ""}} {
		if st, who := s.state(id); st != want[0] || who != want[1] {
			t.Errorf("%s: %s held by %q, want %s held by %q", id, st, who, want[0], want[1])
		}
	}
	note := s.externalChange()
	// A successful reopen replaces the observation with the outcome, so
	// run.md agrees with what the command printed.
	byID := map[string][]string{}
	for _, seg := range strings.Split(note, "; ") {
		id, _, _ := strings.Cut(seg, " ")
		byID[id] = append(byID[id], seg)
	}
	for id, want := range map[string]string{closed: closed + " (closed outside the run, reopened by a person)", foreign: foreign + " (claimed by someone-else outside the run, reopened by a person)"} {
		if !slices.Equal(byID[id], []string{want}) {
			t.Errorf("externalChange notes for %s %q, want only %q", id, byID[id], want)
		}
	}
	for _, id := range []string{taken, deferred} {
		if strings.Count(note, id+" (") != 1 || !strings.Contains(note, id+" (changed again after it was shown") {
			t.Errorf("externalChange %q: want one note that %s changed again", note, id)
		}
	}

	if _, code := s.repair("person", "tt-missing=closed"); code == 0 {
		t.Error("a bd update failing for another reason than its guard exited 0")
	}
	cmd := exec.Command("bash", "-c", externalRepairScript, "external-repair", "record", filepath.Join(s.dir, "missing", "run.md"), closed+"=closed")
	if err := cmd.Run(); err == nil {
		t.Error("a run.md write that fails exited 0")
	}
}

// A task a person closes while the run works ("human cancelled scope", the
// shape round-2 review reproduced) is left closed: nothing the run reads
// shows who closed it. Autonomous, the gate parks; the task is recorded under
// externalChange and never reopened.
func TestHumanCloseIsLeftAlone(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
	tk.liveTree = true
	moved := false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		tk.apply(e)
		if e.Adapter == "git" && e.Op == "worktree_add" && !moved {
			moved = true
			tk.closed["t2"] = true // human cancelled scope
		}
	})
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t), wftest.Cap(1)).
		Run(append(taskScript(headH1), finishScript()...)...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if len(tk.reopened) != 0 || !slices.Equal(tk.surfaced, []string{"t2"}) || !tk.closed["t2"] {
		t.Errorf("reopened %v, surfaced %v, t2 closed %v; want t2 recorded and left closed", tk.reopened, tk.surfaced, tk.closed["t2"])
	}
	if !slices.Contains(tr.Route(), "super-code/ExternalChange") {
		t.Errorf("route %v never reached the ExternalChange gate", tr.Route())
	}
}

// Another actor's live claim is never cleared by the run. Attended, the gate
// asks the person; their reopen releases it from the holder shown and the
// task runs. Autonomous, it is left claimed: the run ends blocked on it,
// never in an outage.
func TestForeignClaimGoesToAPerson(t *testing.T) {
	t.Parallel()
	run := func(autonomous bool, steps ...wftest.Step) (*wftest.Trace, *tracker, *wftest.World) {
		w := newGateWorld()
		tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
		tk.liveTree = true
		claimed := false
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			tk.apply(e)
			if e.Adapter == "git" && e.Op == "worktree_add" && !claimed {
				claimed = true
				tk.claimed["t2"], tk.foreign["t2"] = true, true
			}
		})
		tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: autonomous}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t), wftest.Cap(1)).Run(steps...)
		return tr, tk, w
	}
	tr, tk, w := run(false, append(append(append(taskScript(headH1), wftest.AnswerAt("ExternalChange", string(externalReopenAns))), taskScript(headH2)...), finishScript()...)...)
	if tr.Terminal() != "harnessDrained" || !slices.Equal(tk.reopened, []string{"t2"}) {
		t.Errorf("attended: terminal %q, reopened %v; want the person's reopen and t2 merged (route %v)", tr.Terminal(), tk.reopened, tr.Route())
	}
	pinned := false
	for _, e := range wftest.Applied(w) {
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if len(argv) == 8 && argv[2] == externalRepairScript && argv[4] == "person" {
			pinned = argv[6] == "t2=in_progress="+hex.EncodeToString([]byte("someone-else"))
		}
	}
	if !pinned {
		t.Error("the person's reopen does not carry the holder they were shown")
	}
	// Autonomous: t2 is left claimed and, since t1 landed, the round is
	// partial. t2 is someone else's, so the run never parks it (it is left
	// alone, claimed) and carries on to Finish instead of stopping blocked
	// (fix-loop-depth §7).
	tr, tk, w = run(true, append(taskScript(headH1), finishScript()...)...)
	if tr.Terminal() != "harnessDrained" || len(tk.reopened) != 0 || !tk.claimed["t2"] {
		t.Errorf("autonomous: terminal %q, reopened %v, t2 claimed %v; want t2 left claimed and Code drained past it", tr.Terminal(), tk.reopened, tk.claimed["t2"])
	}
	if !slices.Contains(tr.Route(), "super-code/ParkTasks") {
		t.Errorf("autonomous: the partial round did not reach ParkTasks: %v", tr.Route())
	}
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "park/") {
			t.Errorf("autonomous: parked %s, which another actor holds", e.KeyID())
		}
	}
}

// A failed record (or a failed reopen) is never swallowed: the run stops
// blocked instead of going round to a drain with the last task closed
// outside the run.
func TestFailedRepairStopsTheRun(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2"})
	tk.liveTree = true
	moved := false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		tk.apply(e)
		if e.Adapter == "git" && e.Op == "worktree_add" && !moved {
			moved = true
			tk.closed["t2"] = true
		}
	})
	wftest.ExitOnce(w, 1, "bash", "-c", externalRepairScript)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t), wftest.Cap(1)).
		Run(taskScript(headH1)...)
	if tr.Terminal() != "harnessBlocked" || slices.Contains(tr.Route(), "super-code/ExternalChange") {
		t.Errorf("terminal %q, route %v; want the run blocked at the failed record, before the gate", tr.Terminal(), tr.Route())
	}
}

// A bead closed elsewhere again after ClosedCheck reopened it takes Blocker,
// not a second reopen: one ClosedCheck visit per implementation pass.
func TestClosedElsewhereTwiceGoesToBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"})
	tk.closedElsewhere["t1"] = true
	tk.reclose = map[string]bool{"t1": true}
	wftest.Exit(w, 1, "git", "merge-base", "--is-ancestor") // never integrated
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).
		Run(append(taskScript(headH1), wftest.AnswerAt("ClosedUnmerged", string(externalReopenAns)), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" {
			t.Errorf("merged %v although the bead was closed again", e.Args)
		}
	}
	// MaxVisits takes the second entry straight to Blocker: MergeGuard reads
	// the bead closed twice, ClosedCheck and ClosedReopen run once.
	if countRoute(tr.Route(), "super-code/task/MergeGuard") != 2 || countRoute(tr.Route(), "super-code/task/ClosedReopen") != 1 || !slices.Contains(tr.Route(), "super-code/task/Blocker") {
		t.Errorf("route %v; want one reopen, then Blocker on the second close", tr.Route())
	}
}

// ClosedReopen reopens only while the bead is still closed: a bead a person
// changed between MergeGuard and the reopen (bd exit 13) takes Blocker and
// is not merged over.
func TestClosedReopenGuardMismatchGoesToBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"})
	tk.closedElsewhere["t1"] = true
	wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
	wftest.ExitOnce(w, 13, "bd", "update")
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).
		Run(append(taskScript(headH1), wftest.AnswerAt("ClosedUnmerged", string(externalReopenAns)), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" {
			t.Errorf("merged %v over a bead that changed before its reopen", e.Args)
		}
	}
	if !slices.Contains(tr.Route(), "super-code/task/Blocker") {
		t.Errorf("route %v, want Blocker", tr.Route())
	}
}

// Only exit 1 (not an ancestor) authorizes a reopen; exit 128 (an unknown
// object) is a failed check and goes to Blocker with the bead left closed.
func TestClosedCheckGitErrorGoesToBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	tk := newTracker(w, trackedBead{ID: "t1"})
	tk.closedElsewhere["t1"] = true
	wftest.ExitOnce(w, 128, "git", "merge-base", "--is-ancestor")
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).
		Run(append(taskScript(headH1), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))...)
	if slices.Contains(tr.Route(), "super-code/task/ClosedReopen") || !slices.Contains(tr.Route(), "super-code/task/Blocker") {
		t.Errorf("route %v, want Blocker and no reopen", tr.Route())
	}
}

// ClosedCheck reads the integration tip, so it holds the merge lock with
// Merge, BuildCheck and BuildReset: a sibling's red merge that carries {head}
// is merged and reset inside one lock span, never around this read.
func TestClosedCheckHoldsTheMergeLock(t *testing.T) {
	t.Parallel()
	task := wf.Inspect(taskChild().Def())
	for _, name := range []string{"ClosedCheck", "Merge", "BuildCheck", "BuildReset"} {
		i := slices.IndexFunc(task.States, func(s wf.StateView) bool { return s.Name == name })
		if i < 0 || !slices.Contains(task.States[i].Locks, "merge") {
			t.Errorf("task/%s does not hold the merge lock", name)
		}
	}
}

// The person-cancel shape of D2: a person closes a task whose reviewed work is
// not on the integration branch yet. The run cannot tell that from a child's
// mistaken close, so it never merges over it: attended, the person answers
// leave; autonomous, the policy does and parks it. Either way the task ends
// left closed and parked, no merge, no bd close, and run.md lists it under
// externalChange.
func TestPersonCancelIsNeverMerged(t *testing.T) {
	t.Parallel()
	for _, autonomous := range []bool{false, true} {
		w := newGateWorld()
		tk := newTracker(w, trackedBead{ID: "t1"})
		tk.closedElsewhere["t1"] = true // a person: "cancelled, not needed"
		wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
		steps := taskScript(headH1)
		if !autonomous {
			steps = append(steps, wftest.AnswerAt("ClosedUnmerged", string(externalLeave)))
		}
		tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: autonomous}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
		for _, e := range wftest.Applied(w) {
			if e.Adapter == "git" && e.Op == "merge" || e.Adapter == "bd" && e.Op == "close" || strings.Contains(argvString(e), "--if-status closed") {
				t.Errorf("autonomous=%v: applied %s.%s %v over a person's cancel", autonomous, e.Adapter, e.Op, e.Args)
			}
		}
		if !slices.Contains(tr.Route(), "super-code/task/TaskLeftClosed") || !slices.Equal(tk.surfaced, []string{"t1"}) {
			t.Errorf("autonomous=%v: route %v, recorded %v; want TaskLeftClosed and t1 under externalChange", autonomous, tr.Route(), tk.surfaced)
		}
	}
}

// sw-xjwn slice 5c: the record is external-change.json, a JSON array; the
// run.md line is rendered from it and never split. A holder whose name holds
// "; " stays one entry, and a reopen replaces it. A run.md line a run wrote
// before the record is read once into it, verbatim.
func TestExternalChangeIsARecord(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	claimed := s.create("claimed")
	odd := "ops; team"
	s.run([]string{"BEADS_ACTOR=" + odd}, "bd", "update", claimed, "--claim")
	pair := claimed + "=in_progress=" + hex.EncodeToString([]byte(odd))
	if _, code := s.repair("record", pair); code != 0 {
		t.Fatalf("record exited %d", code)
	}
	read := func() []map[string]string {
		t.Helper()
		raw, err := os.ReadFile(filepath.Join(s.dir, externalChangePath))
		if err != nil {
			t.Fatal(err)
		}
		var v []map[string]string
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatalf("%s: %v", raw, err)
		}
		return v
	}
	if v := read(); len(v) != 1 || v[0]["task"] != claimed || v[0]["holder"] != odd || v[0]["outcome"] != "recorded" {
		t.Errorf("record %v, want one entry with the holder %q verbatim", v, odd)
	}
	if note := s.externalChange(); note != claimed+" (claimed by "+odd+" outside the run)" {
		t.Errorf("rendered line %q", note)
	}
	if out, code := s.repair("person", pair); code != 0 {
		t.Fatalf("person exited %d: %s", code, out)
	}
	if v := read(); len(v) != 1 || v[0]["outcome"] != "reopened" {
		t.Errorf("after the reopen %v, want the one entry replaced", v)
	}

	// A run.md from before the record: its line's notes are kept, and a new
	// observation of one of its tasks replaces that task's note.
	legacy := newScratchBD(t)
	a, b := legacy.create("a"), legacy.create("b")
	legacy.run(nil, "bd", "close", a)
	if err := os.WriteFile(filepath.Join(legacy.dir, "run.md"), []byte("phase: code\ncodeBuckets:\n  completed: x\n  externalChange: "+a+" (closed outside the run); "+b+" (closed outside the run, reopened by a person)\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, code := legacy.repair("person", a+"=closed"); code != 0 {
		t.Fatal("person on the legacy run.md failed")
	}
	if note := legacy.externalChange(); note != a+" (closed outside the run, reopened by a person); "+b+" (closed outside the run, reopened by a person)" {
		t.Errorf("legacy line rendered %q", note)
	}
}
