package superauto

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// planParking parks the round's blocked tasks and the open, unassigned tasks
// whose dependencies reach a stuck one; it never parks another actor's task,
// an independent one, or one with open dependents (a blocked one goes back to
// the fix loop, and the tasks behind it wait), and a task ready again means
// the round is not done.
func TestPlanParkingDependencyClosure(t *testing.T) {
	t.Parallel()
	round := codeRoundOut{Round: roundPartial, Completed: []string{"done"}, Escalated: []string{"b"}}
	row := func(id, status, assignee string, deps ...string) treeRow {
		return treeRow{ID: id, Status: status, Assignee: assignee, Type: "task", Deps: deps}
	}
	base := []treeRow{
		row("done", "closed", ""),
		row("b", "open", ""),
		row("s1", "open", "", "b"),           // directly behind the blocked task
		row("s2", "open", "", "s1"),          // transitively behind it
		row("h", "in_progress", "someone"),   // held outside the run
		row("s3", "open", "", "h"),           // behind the held one
		row("mine", "open", "a-person", "b"), // assigned: left alone
		row("indep", "open", "", "x"),        // depends outside the tree: left alone
	}
	p := planParking(round, base)
	var got []string
	for _, it := range p.Items {
		got = append(got, it.ID+"="+it.Kind)
		if !it.Unclaimed {
			t.Errorf("%s parked without the unclaimed guard", it.ID)
		}
	}
	// b has open dependents: it goes back to the fix loop, and nothing is
	// parked while it does.
	if len(got) != 0 || len(p.Ready) != 0 || len(p.Refix) != 1 || p.Refix[0].ID != "b" {
		t.Fatalf("items %v ready %v refix %+v, want nothing parked and b back to the fix loop", got, p.Ready, p.Refix)
	}
	// Without b's dependents, b and the task stranded behind the hold park.
	leaves := planParking(round, []treeRow{base[0], base[1], base[4], base[5]})
	got = nil
	for _, it := range leaves.Items {
		got = append(got, it.ID+"="+it.Kind)
		if !it.Unclaimed {
			t.Errorf("%s parked without the unclaimed guard", it.ID)
		}
	}
	if want := []string{"b=" + ParkTaskBlocked, "s3=" + ParkTaskStranded}; !slices.Equal(got, want) || !leaves.parkable() {
		t.Fatalf("items %v, want %v", got, want)
	}
	if r := leaves.Items[1].Reason; r != "stranded behind h" {
		t.Errorf("s3 reason %q", r)
	}

	ready := planParking(round, append(slices.Clone(base), row("new", "open", "", "done")))
	if !slices.Equal(ready.Ready, []string{"new"}) || len(ready.Items) != 0 {
		t.Errorf("a ready task: items %+v ready %v, want nothing parked and new ready", ready.Items, ready.Ready)
	}
}

// Review round 2's two reproduced cases: an escalated task assigned to a
// person is never parked, and a dependency the round saw blocked but that is
// closed now strands nothing: its dependent is ready, so nothing is parked.
func TestPlanParkingCurrentFacts(t *testing.T) {
	t.Parallel()
	row := func(id, status, assignee string, deps ...string) treeRow {
		return treeRow{ID: id, Status: status, Assignee: assignee, Type: "task", Deps: deps}
	}
	assigned := planParking(codeRoundOut{Completed: []string{"done"}, Escalated: []string{"b"}},
		[]treeRow{row("done", "closed", ""), row("b", "open", "a-person")})
	if len(assigned.Items) != 0 {
		t.Errorf("an escalated task assigned to a person was planned: %+v", assigned.Items)
	}
	closed := planParking(codeRoundOut{Completed: []string{"done"}, Escalated: []string{"b"}},
		[]treeRow{row("done", "closed", ""), row("b", "closed", ""), row("dep", "open", "", "b")})
	if len(closed.Items) != 0 || !slices.Equal(closed.Ready, []string{"dep"}) {
		t.Errorf("behind a closed former blocker: items %+v ready %v, want dep ready and nothing parked", closed.Items, closed.Ready)
	}
	held := planParking(codeRoundOut{Completed: []string{"done"}},
		[]treeRow{row("done", "closed", ""), row("h", "open", "someone"), row("dep", "open", "", "h")})
	if len(held.Items) != 1 || held.Items[0].ID != "dep" || held.Items[0].Kind != ParkTaskStranded {
		t.Errorf("behind a held open task: %+v", held.Items)
	}
}

// The Hermes flash shape (round-1119 r1-hermes-flash): the scaffold task
// r1h-76u.6 stayed blocked after a red post-rebase build, and the player loop
// and integration sweep depend on it. While re-fix rounds are left, a task
// with open dependents is not parked: it goes back to the fix loop (Refix),
// the tasks behind it wait, and nothing is parked, so Code does not carry on
// to Finish without the scaffold. Past the re-fix rounds it parks as
// task-redesign, the cause the partial hand-off names.
func TestPlanParkingNeverParksATaskWithOpenDependents(t *testing.T) {
	t.Parallel()
	row := func(id, status string, deps ...string) treeRow {
		return treeRow{ID: id, Status: status, Type: "task", Deps: deps}
	}
	round := codeRoundOut{Round: roundPartial, Completed: []string{"r1h-76u.1"}, Escalated: []string{"r1h-76u.6"}}
	tree := []treeRow{
		row("r1h-76u.1", "closed"),
		row("r1h-76u.6", "open"),
		row("r1h-76u.15", "open", "r1h-76u.6"),
		row("r1h-76u.16", "open", "r1h-76u.15"),
	}
	p := planParking(round, tree)
	if len(p.Items) != 0 || p.parkable() {
		t.Errorf("parked %+v: a task with open dependents, and the tasks behind it, must not be parked", p.Items)
	}
	if len(p.Refix) != 1 || p.Refix[0].ID != "r1h-76u.6" || len(p.Ready) != 0 {
		t.Fatalf("refix %+v ready %v, want r1h-76u.6 back to the fix loop", p.Refix, p.Ready)
	}

	spent := planParking(round, refixesSpent(tree))
	var got []string
	for _, it := range spent.Items {
		got = append(got, it.ID+"="+it.Kind)
	}
	want := []string{"r1h-76u.15=" + ParkTaskStranded, "r1h-76u.16=" + ParkTaskStranded, "r1h-76u.6=" + ParkTaskRedesign}
	if !slices.Equal(got, want) || len(spent.Refix) != 0 || !spent.parkable() {
		t.Fatalf("re-fix rounds spent: items %v refix %+v, want %v", got, spent.Refix, want)
	}
	if r := spent.Items[2].Reason; !strings.Contains(r, "needs redesign") || !strings.Contains(r, "r1h-76u.15") {
		t.Errorf("task-redesign reason %q names neither the redesign nor the dependents", r)
	}

	// A blocked leaf (no open dependents) is still parked as before.
	leaf := planParking(codeRoundOut{Completed: []string{"done"}, Escalated: []string{"b"}},
		[]treeRow{row("done", "closed"), row("b", "open")})
	if len(leaf.Items) != 1 || leaf.Items[0].Kind != ParkTaskBlocked || len(leaf.Refix) != 0 {
		t.Errorf("blocked leaf: items %+v refix %+v, want b parked task-blocked", leaf.Items, leaf.Refix)
	}
}

// refixesSpent gives every row of tree the labels of RefixRoundCap re-fixes.
func refixesSpent(tree []treeRow) []treeRow {
	out := slices.Clone(tree)
	for i := range out {
		out[i].Labels = slices.Clone(out[i].Labels)
		for n := 1; n <= RefixRoundCap; n++ {
			out[i].Labels = append(out[i].Labels, refixLabelPrefix+strconv.Itoa(n))
		}
	}
	return out
}

// review-wf-code round 1, item 3: the re-fix count is per task, and a task
// that cannot dispatch (an open prerequisite) is not charged one. Scaffold a
// spent its re-fixes and landed on its second; b, newly blocked with c behind
// it, still gets its own first re-fix. d, blocked behind e (held outside the
// run), with f behind it, cannot dispatch: it is not re-fixed, it parks as
// task-blocked naming what it waits on.
func TestPlanParkingRefixIsPerTaskAndDispatchable(t *testing.T) {
	t.Parallel()
	row := func(id, status string, deps ...string) treeRow {
		return treeRow{ID: id, Status: status, Type: "task", Deps: deps}
	}
	a := row("a", "closed")
	a.Labels = []string{refixLabelPrefix + "1"}
	tree := []treeRow{a, row("b", "open", "a"), row("c", "open", "b")}
	p := planParking(codeRoundOut{Completed: []string{"a"}, Escalated: []string{"b"}}, tree)
	if len(p.Refix) != 1 || p.Refix[0].ID != "b" || p.Refix[0].Attempt != 1 {
		t.Errorf("refix %+v, want b's own first re-fix", p.Refix)
	}

	e := treeRow{ID: "e", Status: "in_progress", Assignee: "someone", Type: "task"}
	held := planParking(codeRoundOut{Completed: []string{"x"}, Escalated: []string{"d"}},
		[]treeRow{row("x", "closed"), e, row("d", "open", "e"), row("f", "open", "d")})
	if len(held.Refix) != 0 {
		t.Errorf("refix %+v: d cannot dispatch while e is open", held.Refix)
	}
	if len(held.Items) == 0 || held.Items[0].ID != "d" || held.Items[0].Kind != ParkTaskBlocked || !strings.Contains(held.Items[0].Reason, "waits on e") {
		t.Errorf("items %+v, want d parked task-blocked, waiting on e", held.Items)
	}
}

// The real refix script against a real tracker. It acts only on the blocker
// this run filed for the task (its key label): the task is labelled with its
// re-fix, the cause goes on it as a comment, and the blocker is retired (key
// label removed) and closed. A second, shared blocker labelled blocker but
// not this run's stays open (review-wf-code round 1, item 1). A replay finds
// no open blocker of this run and changes nothing more.
func TestRefixScript(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	task := s.create("scaffold")
	key := blockerKeyLabelFor(task, "run1")
	blocker := func(title, labels, desc string) string {
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", "create", "--title", title, "--labels", labels, "--description", desc, "--json")), &b); err != nil {
			t.Fatal(err)
		}
		s.run(nil, "bd", "dep", "add", task, b.ID)
		return b.ID
	}
	own := blocker("blocker: "+task, "blocker,"+key, "Blocked task: "+task+"\nstage Build failed: undefined: Player")
	shared := blocker("shared blocker", "blocker", "a person's hold on several tasks")
	refix := func() string {
		cmd := exec.Command("bash", "-c", refixScript, "refix", task, "1", "run1", blockerKeyIDFor(task, "run1"))
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("refix: %v\n%s", err, out)
		}
		return string(out)
	}
	refix()
	if st, _ := s.state(own); st != "closed" {
		t.Errorf("own blocker %s is %s, want closed", own, st)
	}
	if st, _ := s.state(shared); st != "open" {
		t.Errorf("shared blocker %s is %s, want it left open", shared, st)
	}
	if show := s.run(nil, "bd", "show", own, "--json"); strings.Contains(show, key) {
		t.Errorf("own blocker still carries its key label %s: the next block would reuse it", key)
	}
	if show := s.run(nil, "bd", "show", task, "--json"); !strings.Contains(show, refixLabelPrefix+"1") {
		t.Errorf("task lacks its re-fix label: %s", show)
	}
	comments := s.run(nil, "bd", "comments", task, "--json")
	if !strings.Contains(comments, "undefined: Player") || !strings.Contains(comments, "refix 1") || strings.Contains(comments, "a person's hold") {
		t.Errorf("comments %q: want the own blocker's cause only", comments)
	}
	if out := refix(); !strings.Contains(out, "no blocker of this run") {
		t.Errorf("replay: %q, want nothing more to do", out)
	}
	if n := strings.Count(s.run(nil, "bd", "comments", task, "--json"), "refix 1"); n != 1 {
		t.Errorf("replay added a comment: %d refix comments", n)
	}
}

// spw-x5r review round 2, item 2: dispatchability reads the task's actual
// open prerequisites, inside the tree or not, with ownership. A task whose
// open prerequisites are only this run's own blocker is re-fixed; one also
// held by a shared blocker outside the tree is not re-fixed or charged, and
// parks as task-blocked naming what holds it.
func TestPlanParkingDispatchReadsOutsidePrerequisites(t *testing.T) {
	t.Parallel()
	row := func(id, status string, deps ...string) treeRow {
		return treeRow{ID: id, Status: status, Type: "task", Deps: deps}
	}
	round := codeRoundOut{Completed: []string{"x"}, Escalated: []string{"s"}}
	tree := []treeRow{row("x", "closed"), row("s", "open", "own-blk", "shared-blk"), row("d", "open", "s")}
	own := map[string][]openPrereq{"s": {{ID: "own-blk", Owned: true}}}
	if p := planParkingWith("", round, tree, own, nil); len(p.Refix) != 1 || p.Refix[0].ID != "s" {
		t.Errorf("own blocker only: refix %+v, want s", p.Refix)
	}
	held := map[string][]openPrereq{"s": {{ID: "own-blk", Owned: true}, {ID: "shared-blk"}}}
	p := planParkingWith("", round, tree, held, nil)
	if len(p.Refix) != 0 {
		t.Fatalf("refix %+v: s is also held by shared-blk, which the run does not own", p.Refix)
	}
	i := slices.IndexFunc(p.Items, func(it codeParkItem) bool { return it.ID == "s" })
	if i < 0 || p.Items[i].Kind != ParkTaskBlocked || !strings.Contains(p.Items[i].Reason, "shared-blk") {
		t.Errorf("items %+v, want s parked task-blocked naming shared-blk", p.Items)
	}
}

// spw-x5r review round 2, item 4: prior landings are durable merge evidence
// (the progress ledger's code-merge lines), not closed beads: a task closed
// outside the run with no merge does not count.
func TestPlanParkingEpicLandedNeedsMergeEvidence(t *testing.T) {
	t.Parallel()
	tree := []treeRow{{ID: "merged", Status: "closed", Type: "task"}, {ID: "cancelled", Status: "closed", Type: "task"}, {ID: "b", Status: "open", Type: "task"}}
	p := planParkingWith("", codeRoundOut{Escalated: []string{"b"}}, tree, nil, map[string]bool{"merged": true})
	if p.EpicLanded != 1 {
		t.Errorf("EpicLanded %d, want 1 (the cancelled task has no merge)", p.EpicLanded)
	}
}

// spw-x5r review round 2, item 4 (reverse case): a blocked round with
// nothing landed stops blocked, unless the finish build already went red: its
// fix bead blocked is a partial hand-off, never CodeBlocked.
func TestRefixStepRedFinishBuildIsNeverBlocked(t *testing.T) {
	t.Parallel()
	empty := codeParkPlan{Ready: []string{}}
	if got := refixStep(empty, roundBlocked, 0); got != refixStop {
		t.Errorf("nothing landed, no red finish build: %v, want stop", got)
	}
	if got := refixStep(empty, roundBlocked, 1); got != refixPark {
		t.Errorf("nothing landed after a red finish build: %v, want park and hand off", got)
	}
	if got := refixStep(codeParkPlan{Refix: []codeRefixItem{{ID: "s"}}}, roundBlocked, 0); got != refixAgain {
		t.Errorf("refix with nothing landed: %v, want the re-fix", got)
	}
}

// spw-x5r review round 2, item 3: a close that fails leaves the blocker open
// with its key, so the retry still finds it; the retry closes it, charges the
// task once, records the cause once, and retires the key.
func TestRefixScriptRecoversAFailedClose(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	task := s.create("scaffold")
	key := blockerKeyLabelFor(task, "run1")
	var b struct{ ID string }
	if err := json.Unmarshal([]byte(s.run(nil, "bd", "create", "--title", "blocker: "+task, "--labels", "blocker,"+key, "--description", "Blocked task: "+task+"\nCause: red build", "--json")), &b); err != nil {
		t.Fatal(err)
	}
	s.run(nil, "bd", "dep", "add", task, b.ID)
	real, err := exec.LookPath("bd")
	if err != nil {
		t.Skip("bd not on PATH")
	}
	shim := t.TempDir()
	marker := filepath.Join(shim, "failed-once")
	if err := os.WriteFile(filepath.Join(shim, "bd"), []byte("#!/bin/bash\nif [ \"$1\" = close ] && [ ! -e "+marker+" ]; then touch "+marker+"; exit 1; fi\nexec "+real+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	refix := func() error {
		cmd := exec.Command("bash", "-c", refixScript, "refix", task, "1", "run1", blockerKeyIDFor(task, "run1"))
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=", "PATH="+shim+":"+os.Getenv("PATH"))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Logf("refix: %v\n%s", err, out)
		}
		return err
	}
	if refix() == nil {
		t.Fatal("the failed close was not reported")
	}
	if show := s.run(nil, "bd", "show", b.ID, "--json"); !strings.Contains(show, key) || strings.Contains(show, `"closed"`) {
		t.Fatalf("after the failed close the blocker lost its key or closed: %s", show)
	}
	if refix() != nil {
		t.Fatal("the retry failed")
	}
	if st, _ := s.state(b.ID); st != "closed" {
		t.Errorf("blocker %s, want closed after the retry", st)
	}
	if show := s.run(nil, "bd", "show", b.ID, "--json"); strings.Contains(show, key) {
		t.Errorf("the retry left the key on the closed blocker")
	}
	if show := s.run(nil, "bd", "show", task, "--json"); strings.Count(show, refixLabelPrefix+"1") != 1 {
		t.Errorf("task labels after the retry: %s", show)
	}
	if n := strings.Count(s.run(nil, "bd", "comments", task, "--json"), "refix 1:"); n != 1 {
		t.Errorf("%d refix comments, want 1", n)
	}
}

// The real refix facts script against a real tracker: each open task of the
// epic maps to its open prerequisites with ownership, the run's own keyed
// blocker owned, a shared blocker and an open task not; closed ones drop out.
func TestRefixFactsScript(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	create := func(title string, labels ...string) string {
		args := []string{"create", "--title", title, "--json"}
		for _, l := range labels {
			args = append(args, "--labels", l)
		}
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	task := create("scaffold", "sp:E1")
	dep := create("player", "sp:E1")
	key := blockerKeyLabelFor(task, "run1")
	own := create("blocker: "+task, "blocker", key)
	s.run(nil, "bd", "update", own, "--description", "Blocked task: "+task+"\nCause: red build")
	shared := create("shared hold", "blocker")
	gone := create("old blocker", "blocker")
	s.run(nil, "bd", "close", gone)
	for _, p := range []string{own, shared, gone} {
		s.run(nil, "bd", "dep", "add", task, p)
	}
	s.run(nil, "bd", "dep", "add", dep, task)
	before, after, _ := strings.Cut(blockerKeyID(), "{id}")
	cmd := exec.Command("bash", "-c", refixFactsScript, "refix-facts", "E1", before, strings.ReplaceAll(after, "{run}", "run1"), "run1")
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("refix-facts: %v", err)
	}
	facts, err := parsePrereqs(shell.Result{Stdout: string(out)})
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]bool{}
	for _, p := range facts[task] {
		got[p.ID] = p.Owned
	}
	if len(got) != 2 || !got[own] || got[shared] {
		t.Errorf("%s prerequisites %v, want %s owned and %s not, %s (closed) absent", task, facts[task], own, shared, gone)
	}
	if ps := facts[dep]; len(ps) != 1 || ps[0].ID != task || ps[0].Owned {
		t.Errorf("%s prerequisites %v, want %s, not owned", dep, ps, task)
	}
}

// The r3-terra shape against a real tracker: a fix-loop fix bead (its entry
// line) blocked by the run's own blocker (its Cause: line). The tree read
// carries the entry, the refix facts the cause, and unlandedScript puts the
// cause on the fix bead as its "not landed:" line and closes it, once.
func TestUnlandedFixBeadScripts(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	create := func(title, desc string, labels ...string) string {
		args := []string{"create", "--title", title, "--description", desc, "--json"}
		for _, l := range labels {
			args = append(args, "--labels", l)
		}
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	fix := create("e7 [Blocking] playback.go", "Bounded presentation.\nCovers: [Blocking] playback.go\nentry: e7 seq: 3", "sp:E1")
	plain := create("worker", "Plain task.", "sp:E1")
	key := blockerKeyLabelFor(fix, "run1")
	blocker := create("blocker: "+fix, "Blocked task: "+fix+"\nCause: task "+fix+": stage Implement blocked: needs an interruptible transport {x}\n\nWhat to do: ...", "blocker", key)
	s.run(nil, "bd", "dep", "add", fix, blocker)
	sh := func(stdin, script string, args ...string) string {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"-c", script}, args...)...)
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		if err != nil {
			var ee *exec.ExitError
			_ = errors.As(err, &ee)
			t.Fatalf("%s: %v: %s", args[0], err, func() string {
				if ee != nil {
					return string(ee.Stderr)
				}
				return ""
			}())
		}
		return string(out)
	}
	tree, err := parseTree(shell.Result{Stdout: sh("", externalTreeScript, "external-tree", "E1")})
	if err != nil {
		t.Fatal(err)
	}
	entries := map[string]string{}
	for _, r := range tree {
		entries[r.ID] = r.Entry
	}
	if entries[fix] != "e7" || entries[plain] != "" {
		t.Errorf("tree entries %v, want %s on e7 and %s on none", entries, fix, plain)
	}
	before, after, _ := strings.Cut(blockerKeyID(), "{id}")
	facts, err := parsePrereqs(shell.Result{Stdout: sh("", refixFactsScript, "refix-facts", "E1", before, strings.ReplaceAll(after, "{run}", "run1"), "run1")})
	if err != nil {
		t.Fatal(err)
	}
	want := "task " + fix + ": stage Implement blocked: needs an interruptible transport {x}"
	if ps := facts[fix]; len(ps) != 1 || !ps[0].Owned || ps[0].Cause != want {
		t.Errorf("%s prerequisites %+v, want its owned blocker with cause %q", fix, ps, want)
	}
	for range 2 {
		sh(want+"\n", unlandedScript, "unlanded", fix, "run1", blockerKeyIDFor(fix, "run1"))
	}
	var shown []struct {
		Status, Description string
		Metadata            json.RawMessage
	}
	if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", fix, "--json")), &shown); err != nil || len(shown) != 1 {
		t.Fatalf("bd show: %v", err)
	}
	// The cause goes into the bead's record, which keeps its entry; the
	// description is not edited.
	d, _, derr := beadSPData(bd.Issue{ID: fix, Metadata: shown[0].Metadata})
	// (Its entry ref "e7" is not an entry id, so no reader ever took it as
	// one; TestUnlandedRecordsTheCauseInTheRecord moves a real one.)
	if shown[0].Status != "closed" || derr != nil || d.NotLanded != want || !slices.Equal(d.Covers, []string{"[Blocking] playback.go"}) ||
		shown[0].Description != "Bounded presentation.\nCovers: [Blocking] playback.go\nentry: e7 seq: 3" {
		t.Errorf("after the unlanded close: status %q record %+v (%v) description %q, want closed with the cause and the entry in its record", shown[0].Status, d, derr, shown[0].Description)
	}
	if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", blocker, "--json")), &shown); err != nil || len(shown) != 1 || shown[0].Status != "closed" {
		t.Errorf("the run's blocker %s: %+v, want closed", blocker, shown)
	}
}

// fix-replan review round 1, item 2: the Unlanded path needs positive fix-loop
// provenance, the bd adapter's key label for a fix-loop title, not the entry
// line alone. A plain task or a kept-finding bead with the same line keeps
// its path (parked task-blocked); so does a fix bead some prerequisite the run
// does not own still holds.
func TestPlanParkingUnlandedNeedsFixLoopProvenance(t *testing.T) {
	t.Parallel()
	round := codeRoundOut{Completed: []string{"x"}, Escalated: []string{"b"}}
	plan := func(title string, labels []string, prereqs ...openPrereq) codeParkPlan {
		tree := []treeRow{{ID: "x", Status: "closed", Type: "task"}, {ID: "b", Status: "open", Type: "task", Title: title, Entry: "e7", Labels: labels}}
		return planParkingWith("", round, tree, map[string][]openPrereq{"b": append([]openPrereq{{ID: "blk", Owned: true, Cause: "needs a transport"}}, prereqs...)}, map[string]bool{"x": true})
	}
	keyed := func(title string) []string {
		return []string{"sp:E1", keptKeyLabel(issueKeyID("sp:E1", title))}
	}
	fix := "fix-code-2: e7 [Blocking] playback.go"
	// fix-replan round 2: the adapter hashes a key label past 200 bytes.
	long := "fix-code-2: e7 [Blocking] internal/terminal/platform/transport/interruptible/presentation_writer_windows.go, internal/terminal/platform/transport/interruptible/presentation_writer_unix.go"
	if !strings.HasPrefix(keyed(long)[1], "key:sha256-") {
		t.Fatalf("fixture: %q is not a hashed key label", keyed(long)[1])
	}
	for _, title := range []string{fix, long} {
		if p := plan(title, keyed(title)); len(p.Unlanded) != 1 || p.Unlanded[0].Cause != "needs a transport" {
			t.Errorf("fix-loop bead %q: unlanded %+v, want b with its cause", title, p.Unlanded)
		}
	}
	for name, c := range map[string]struct {
		title  string
		labels []string
	}{
		"plain task":          {"worker", []string{"sp:E1"}},
		"kept finding":        {"ledger-kept: [k4] e7 [Should-fix] a.go", keyed("ledger-kept: [k4] e7 [Should-fix] a.go")},
		"fix title, no key":   {fix, []string{"sp:E1"}},
		"another title's key": {fix, keyed("fix-code-3: e7 [Blocking] playback.go")},
		"key of another epic": {fix, []string{"sp:E1", keptKeyLabel(issueKeyID("sp:E2", fix))}},
	} {
		p := plan(c.title, c.labels)
		if len(p.Unlanded) != 0 || !slices.ContainsFunc(p.Items, func(it codeParkItem) bool { return it.ID == "b" && it.Kind == ParkTaskBlocked }) {
			t.Errorf("%s: unlanded %+v items %+v, want b parked task-blocked", name, p.Unlanded, p.Items)
		}
	}
	if p := plan(fix, keyed(fix), openPrereq{ID: "shared"}); len(p.Unlanded) != 0 {
		t.Errorf("held by an unowned prerequisite: unlanded %+v", p.Unlanded)
	}
}

// fix-replan review round 1, item 3: unlandedScript revalidates before any
// write. A fix bead reassigned to a peer after planning, given an open
// dependent, or held by a prerequisite the run does not own is left exactly
// as it was: open, its blocker open, its description unchanged.
func TestUnlandedScriptRevalidatesBeforeWriting(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"assigned", "dependent", "unowned prerequisite", "blocker assigned"} {
		t.Run(change, func(t *testing.T) {
			s := newScratchBD(t)
			create := func(title, desc string, labels ...string) string {
				args := []string{"create", "--title", title, "--description", desc, "--json"}
				for _, l := range labels {
					args = append(args, "--labels", l)
				}
				var b struct{ ID string }
				if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
					t.Fatal(err)
				}
				return b.ID
			}
			desc := "Bounded presentation.\nentry: e7 seq: 3"
			fix := create("fix-code-2: e7", desc, "sp:E1")
			key := blockerKeyLabelFor(fix, "run1")
			bdesc := "Blocked task: " + fix + "\nCause: needs a transport"
			blocker := create("blocker: "+fix, bdesc, "blocker", key)
			s.run(nil, "bd", "dep", "add", fix, blocker)
			switch change {
			case "assigned":
				s.run(nil, "bd", "update", fix, "--assignee", "peer")
			case "dependent":
				s.run(nil, "bd", "dep", "add", create("consumer", "x", "sp:E1"), fix)
			case "unowned prerequisite":
				s.run(nil, "bd", "dep", "add", fix, create("shared hold", "x", "blocker"))
			case "blocker assigned":
				s.run(nil, "bd", "update", blocker, "--assignee", "peer")
			}
			cmd := exec.Command("bash", "-c", unlandedScript, "unlanded", fix, "run1", blockerKeyIDFor(fix, "run1"))
			cmd.Dir = s.dir
			cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
			cmd.Stdin = strings.NewReader("needs a transport\n")
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("unlanded: %v: %s", err, out)
			}
			var shown []struct{ Status, Description string }
			// Each case skips for its own change, not for an inexact blocker.
			if want := map[string]string{"assigned": "assigned to peer", "dependent": "open dependents", "unowned prerequisite": "which the run does not own", "blocker assigned": "its blocker is assigned"}[change]; !strings.Contains(string(out), want) {
				t.Errorf("%s: output %q, want the skip %q", change, out, want)
			}
			for id, want := range map[string]string{fix: desc, blocker: bdesc} {
				if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", id, "--json")), &shown); err != nil || len(shown) != 1 {
					t.Fatalf("bd show %s: %v", id, err)
				}
				if shown[0].Status == "closed" || shown[0].Description != want {
					t.Errorf("%s after a %s change: %+v, want untouched", id, change, shown[0])
				}
			}
		})
	}
}

// fix-replan review round 2, item 2: once unlandedScript has written, any
// failure undoes all of it. Two run blockers, one of which bd refuses to close
// (it is itself blocked): the script fails, every blocker is open again, and
// the fix bead is open with its description as it was, so it can still settle
// if it merges later.
func TestUnlandedScriptRollsBackAFailedClose(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	create := func(title, desc string, labels ...string) string {
		args := []string{"create", "--title", title, "--description", desc, "--json"}
		for _, l := range labels {
			args = append(args, "--labels", l)
		}
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	desc := "Bounded presentation.\nentry: e7 seq: 3"
	fix := create("fix-code-2: e7", desc, "sp:E1")
	key := blockerKeyLabelFor(fix, "run1")
	b1 := create("blocker: "+fix, "Blocked task: "+fix+"\nCause: needs a transport", "blocker", key)
	b2 := create("blocker: "+fix, "Blocked task: "+fix+"\nCause: needs a transport again", "blocker", key)
	s.run(nil, "bd", "dep", "add", fix, b1)
	s.run(nil, "bd", "dep", "add", fix, b2)
	s.run(nil, "bd", "dep", "add", b2, create("unrelated hold", "x"))
	cmd := exec.Command("bash", "-c", unlandedScript, "unlanded", fix, "run1", blockerKeyIDFor(fix, "run1"))
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
	cmd.Stdin = strings.NewReader("needs a transport\n")
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("unlanded succeeded with a blocker bd cannot close: %s", out)
	}
	var shown []struct{ Status, Description string }
	for id, want := range map[string]string{fix: desc, b1: "Blocked task: " + fix + "\nCause: needs a transport", b2: "Blocked task: " + fix + "\nCause: needs a transport again"} {
		if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", id, "--json")), &shown); err != nil || len(shown) != 1 {
			t.Fatalf("bd show %s: %v", id, err)
		}
		if shown[0].Status == "closed" || shown[0].Description != want {
			t.Errorf("%s after the failed close: %+v, want open and unchanged", id, shown[0])
		}
	}
}

// issueKeyID is the ID bd.IssueKey builds.
func TestIssueKeyIDMatchesBdIssueKey(t *testing.T) {
	t.Parallel()
	e := shell.Effect(bd.IssueKey("sp:E1", "fix-code-2: x"), shell.Run("true"))
	if got := e.KeyID(); got != issueKeyID("sp:E1", "fix-code-2: x") {
		t.Errorf("bd.IssueKey ID %q, issueKeyID %q", got, issueKeyID("sp:E1", "fix-code-2: x"))
	}
}

// r3-sonnet, review round 1: a blocked task with no dependents is re-dispatched
// only for a recorded prerequisite (a blocks edge to it, or a structured
// "prerequisite: <id>" line in its own blocker) that closed with merge
// evidence after the blocker opened. A mere mention, a prerequisite that
// merged before the block, or one with no merge never spends a retry.
func TestPlanParkingRedispatchesOnARecordedPrerequisiteMerge(t *testing.T) {
	t.Parallel()
	round := codeRoundOut{Completed: []string{"t1"}, Escalated: []string{"t2"}}
	const opened, before, after = "2026-11-20T10:00:00Z", "2026-11-20T09:59:00Z", "2026-11-20T10:05:00Z"
	plan := func(t1Closed string, merged bool, deps []string, blk openPrereq) codeParkPlan {
		tree := []treeRow{{ID: "t1", Status: "closed", Type: "task", ClosedAt: t1Closed}, {ID: "t2", Status: "open", Type: "task", Deps: deps}}
		return planParkingWith("", round, tree, map[string][]openPrereq{"t2": {blk}}, map[string]bool{"t1": merged})
	}
	structured := openPrereq{ID: "blk", Owned: true, Opened: opened, Prereqs: []string{"t1"}, Cause: "task t2: blocked: display.go is t1's"}
	mention := openPrereq{ID: "blk", Owned: true, Opened: opened, Cause: "log: previous test t1 passed. Needed: a display device"}
	for name, p := range map[string]codeParkPlan{
		"structured prerequisite merged after": plan(after, true, nil, structured),
		"blocks edge merged after":             plan(after, true, []string{"t1"}, mention),
	} {
		if len(p.Refix) != 1 || p.Refix[0].ID != "t2" || !strings.Contains(p.Refix[0].Reason, "t1") {
			t.Errorf("%s: refix %+v, want t2 naming t1", name, p.Refix)
		}
	}
	for name, p := range map[string]codeParkPlan{
		"a mention only":            plan(after, true, nil, mention),
		"merged before the block":   plan(before, true, nil, structured),
		"closed without a merge":    plan(after, false, nil, structured),
		"edge merged before":        plan(before, true, []string{"t1"}, mention),
		"blocker without open time": plan(after, true, nil, openPrereq{ID: "blk", Owned: true, Prereqs: []string{"t1"}}),
		// fix-redispatch round 2: the tracker clock has whole seconds, so a
		// close in the blocker's own second is indeterminate.
		"closed in the blocker's second": plan(opened, true, nil, structured),
	} {
		if len(p.Refix) != 0 {
			t.Errorf("%s: refix %+v, want none", name, p.Refix)
		}
	}
}

// fix-redispatch round 2, item 1: every recorded prerequisite must be met
// (closed with merge evidence), at least one of them newly (after the block),
// before the retry is spent: t1 merged while t3 is still open is not enough,
// and neither is a named id the tree does not hold.
func TestPlanParkingRedispatchNeedsEveryRecordedPrerequisite(t *testing.T) {
	t.Parallel()
	round := codeRoundOut{Completed: []string{"t1"}, Escalated: []string{"t2"}}
	const opened, before, after = "2026-11-20T10:00:00Z", "2026-11-20T09:59:00Z", "2026-11-20T10:05:00Z"
	plan := func(t3 treeRow, merged map[string]bool, prereqs ...string) codeParkPlan {
		tree := []treeRow{{ID: "t1", Status: "closed", Type: "task", ClosedAt: after}, {ID: "t2", Status: "open", Type: "task"}, t3}
		return planParkingWith("", round, tree, map[string][]openPrereq{"t2": {{ID: "blk", Owned: true, Opened: opened, Prereqs: prereqs}}}, merged)
	}
	open3 := treeRow{ID: "t3", Status: "open", Type: "task"}
	old3 := treeRow{ID: "t3", Status: "closed", Type: "task", ClosedAt: before}
	both := map[string]bool{"t1": true, "t3": true}
	for name, p := range map[string]codeParkPlan{
		"t3 still open":      plan(open3, map[string]bool{"t1": true}, "t1", "t3"),
		"t3 closed unmerged": plan(old3, map[string]bool{"t1": true}, "t1", "t3"),
		"an unknown id":      plan(open3, map[string]bool{"t1": true}, "t1", "t9"),
		"none newly met":     plan(old3, map[string]bool{"t1": true, "t3": true}, "t3"),
	} {
		if len(p.Refix) != 0 {
			t.Errorf("%s: refix %+v, want none", name, p.Refix)
		}
	}
	if p := plan(old3, both, "t1", "t3"); len(p.Refix) != 1 || p.Refix[0].ID != "t2" {
		t.Errorf("both met, t1 newly: refix %+v, want t2", p.Refix)
	}
}

// The refix facts carry each owned blocker's structured prerequisites and
// when it opened, and the tree read each bead's close time, on a real tracker.
func TestRefixFactsCarryRecordedPrerequisites(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	create := func(title, desc string, labels ...string) string {
		args := []string{"create", "--title", title, "--description", desc, "--json"}
		for _, l := range labels {
			args = append(args, "--labels", l)
		}
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	t1 := create("tty adapter", "x", "sp:E1")
	t2 := create("glyphs", "y", "sp:E1")
	key := blockerKeyLabelFor(t2, "run1")
	blk := create("blocker: "+t2, "Blocked task: "+t2+"\nCause: task "+t2+": stage Implement blocked: BLOCKED: display.go is "+t1+"'s\nprerequisite: "+t1+"\n\nWhat to do: ...", "blocker", key)
	s.run(nil, "bd", "dep", "add", t2, blk)
	s.run(nil, "bd", "close", t1)
	sh := func(script string, args ...string) string {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"-c", script}, args...)...)
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s: %v", args[0], err)
		}
		return string(out)
	}
	before, after, _ := strings.Cut(blockerKeyID(), "{id}")
	facts, err := parsePrereqs(shell.Result{Stdout: sh(refixFactsScript, "refix-facts", "E1", before, strings.ReplaceAll(after, "{run}", "run1"), "run1")})
	if err != nil {
		t.Fatal(err)
	}
	if ps := facts[t2]; len(ps) != 1 || !slices.Equal(ps[0].Prereqs, []string{t1}) || ps[0].Opened == "" {
		t.Errorf("%s facts %+v, want its blocker with prerequisite %s and its open time", t2, ps, t1)
	}
	tree, err := parseTree(shell.Result{Stdout: sh(externalTreeScript, "external-tree", "E1")})
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range tree {
		if r.ID == t1 && r.ClosedAt == "" {
			t.Errorf("%s: no close time in the tree read", t1)
		}
	}
}

// r3-sonnet r1s-ixz: a task that closes retires the run's own blockers of it.
// Every integrated exit's close carries the retire effect, and the script
// closes exactly the open beads with the task's blocker key label.
func TestAClosedTaskRetiresItsBlockers(t *testing.T) {
	t.Parallel()
	for _, st := range wf.Inspect(taskChild().Def()).States {
		for _, e := range st.Edges {
			closes := slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "bd.close key=close/") })
			retires := slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "shell.run key=blocker-retire/") })
			if closes && !retires {
				t.Errorf("%s -> %s closes the task without retiring its blockers: %v", st.Name, e.To, e.Effects)
			}
		}
	}
	s := newScratchBD(t)
	create := func(title, desc string, labels ...string) string {
		args := []string{"create", "--title", title, "--description", desc, "--json"}
		for _, l := range labels {
			args = append(args, "--labels", l)
		}
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	// The tasks are real beads: the script reads the task's blocks edges.
	t14, t15 := create("task 14", "t"), create("task 15", "t")
	key := blockerKeyLabelFor(t14, "run1")
	own := create("blocker: "+t14, "Blocked task: "+t14+"\nCause: x", "blocker", key)
	other := create("blocker: "+t15, "Blocked task: "+t15+"\nCause: x", "blocker", blockerKeyLabelFor(t15, "run1"))
	for range 2 {
		cmd := exec.Command("bash", "-c", blockerRetireScript, "blocker-retire", t14, "run1", blockerKeyIDFor(t14, "run1"))
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("blocker-retire: %v: %s", err, out)
		}
	}
	var shown []struct{ Status string }
	for id, want := range map[string]string{own: "closed", other: "open"} {
		if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", id, "--json")), &shown); err != nil || len(shown) != 1 || shown[0].Status != want {
			t.Errorf("%s: %+v, want %s", id, shown, want)
		}
	}
}

// Review round 1, item 2: a match that is not exactly the task's blocker makes
// the cleanup close nothing (fail closed), and it never fails the landing.
func TestBlockerRetireFailsClosedOnAnAmbiguousMatch(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	create := func(title, desc string, labels ...string) string {
		args := []string{"create", "--title", title, "--description", desc, "--json"}
		for _, l := range labels {
			args = append(args, "--labels", l)
		}
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	t14 := create("task 14", "t")
	key := blockerKeyLabelFor(t14, "run1")
	for name, odd := range map[string][]string{
		"wrong title":      {"blocker: T99", "Blocked task: " + t14, "blocker"},
		"wrong task line":  {"blocker: " + t14, "Blocked task: T99", "blocker"},
		"no blocker label": {"blocker: " + t14, "Blocked task: " + t14},
		// The reviewer's probe: an open task of another epic carrying the key.
		"another epic's task": {"worker", "a task of another epic", "sp:E2"},
	} {
		t.Run(name, func(t *testing.T) {
			own := create("blocker: "+t14, "Blocked task: "+t14+"\nCause: x", "blocker", key)
			bad := create(odd[0], odd[1], append(odd[2:], key)...)
			cmd := exec.Command("bash", "-c", blockerRetireScript, "blocker-retire", t14, "run1", blockerKeyIDFor(t14, "run1"))
			cmd.Dir = s.dir
			cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("blocker-retire failed the landing: %v: %s", err, out)
			}
			var shown []struct{ Status string }
			for _, id := range []string{own, bad} {
				if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", id, "--json")), &shown); err != nil || len(shown) != 1 || shown[0].Status != "open" {
					t.Errorf("%s: %+v, want open (an ambiguous match closes nothing)", id, shown)
				}
				s.run(nil, "bd", "close", id)
			}
		})
	}
}

// r3-sonnet successor .2: the predecessor parked t (task-blocked); the
// successor carried parked.json over, landed t, and its report still listed
// t as parked. A park record is current only while its task has not landed:
// every integrated exit of a task clears the task's record (parked false,
// why), so readiness, the parked count, report-status and the hand-off read
// t as landed, not parked.
func TestALandedTaskClearsItsParkRecord(t *testing.T) {
	t.Parallel()
	for _, st := range wf.Inspect(taskChild().Def()).States {
		for _, e := range st.Edges {
			closes := slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "bd.close key=close/") })
			if (closes || st.Name == "ClosedCheck" && e.To == "TaskClosedElsewhere") &&
				!slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "shell.run key=park-landed/") }) {
				t.Errorf("%s -> %s lands the task without clearing its park record: %v", st.Name, e.To, e.Effects)
			}
		}
	}
	rec := filepath.Join(t.TempDir(), "records", ParkedPath)
	if err := os.MkdirAll(filepath.Dir(rec), 0o755); err != nil {
		t.Fatal(err)
	}
	before := `[{"id":"t","title":"glyphs","kind":"task-blocked","step":"ParkTasks","reason":"blocked","parked":true,"prior":"open"},
{"id":"u","title":"size","kind":"task-blocked","step":"ParkTasks","reason":"blocked","parked":true,"prior":"open"}]`
	if err := os.WriteFile(rec, []byte(before), 0o644); err != nil {
		t.Fatal(err)
	}
	if es, _ := readParked(shell.Result{Stdout: before}); parkedTasks(es) != 2 {
		t.Fatalf("fixture: %d parked", parkedTasks(es))
	}
	for range 2 {
		if out, err := exec.Command("bash", "-c", parkLandedScript, "park-landed", "t", rec).CombinedOutput(); err != nil {
			t.Fatalf("park-landed: %v: %s", err, out)
		}
	}
	// No record at all is nothing to clear.
	if out, err := exec.Command("bash", "-c", parkLandedScript, "park-landed", "t", filepath.Join(t.TempDir(), ParkedPath)).CombinedOutput(); err != nil {
		t.Fatalf("park-landed with no parked.json: %v: %s", err, out)
	}
	raw, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	es, err := readParked(shell.Result{Stdout: string(raw)})
	if err != nil {
		t.Fatal(err)
	}
	if n := parkedTasks(es); n != 1 {
		t.Errorf("parked count %d after t landed, want 1 (u only)", n)
	}
	for _, line := range parkedWork(string(raw)) {
		if strings.Contains(line, "t (") {
			t.Errorf("readiness still lists t parked: %q", line)
		}
	}
	for _, e := range es {
		if e.ID == "t" && (e.Parked || !strings.Contains(e.Unparked, "landed")) {
			t.Errorf("t's record %+v, want parked false with the landing as why", e)
		}
	}
}

// fix-stale-park review round 1, item 1: parked.json has one writer at a
// time. A landing's clear is paused just before its rename while a park of B
// runs; without a shared lock the clear's stale copy replaced the file and B
// vanished. Every writer (park, unpark, landed) takes the lock from its last
// read through its rename, so B's park waits and both changes survive, with
// flock and with the mkdir fallback.
func TestParkedJSONWritersShareALock(t *testing.T) {
	t.Parallel()
	for _, mode := range []string{"flock", "mkdir"} {
		t.Run(mode, func(t *testing.T) {
			s := newScratchBD(t)
			var b struct{ ID string }
			if err := json.Unmarshal([]byte(s.run(nil, "bd", "create", "--title", "size", "--json")), &b); err != nil {
				t.Fatal(err)
			}
			rec := filepath.Join(s.dir, "records", ParkedPath)
			if err := os.MkdirAll(filepath.Dir(rec), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(rec, []byte(`[{"id":"A","title":"glyphs","kind":"task-blocked","step":"ParkTasks","reason":"r","parked":true,"prior":"open"}]`), 0o644); err != nil {
				t.Fatal(err)
			}
			// The stand-in mv: on the landing's rename it starts B's park, an
			// independent writer (it does not inherit the landing's lock fd),
			// and gives it a second to reach parked.json before the rename.
			bin := t.TempDir()
			realMv, _ := exec.LookPath("mv")
			parkB := filepath.Join(bin, "park-b")
			if err := os.WriteFile(parkB, []byte("#!/bin/bash\ncd "+s.dir+"\nexport PATH="+os.Getenv("PATH")+"\necho reason | bash -c \"$PARK_SCRIPT\" park "+b.ID+" task-blocked ParkTasks false "+rec+" sp:parked:run1 > "+bin+"/park-b.out 2>&1\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(bin, "mv"), []byte("#!/bin/bash\nif [ -z \"$RACED\" ]; then export RACED=1; ( exec 9>&-; exec "+parkB+" ) & sleep 1; fi\nexec "+realMv+" \"$@\"\n"), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", parkLandedScript, "park-landed", "A", rec)
			cmd.Dir = s.dir
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "PARK_SCRIPT="+parkScript, "BEADS_ACTOR=", "SP_PARKED_LOCK="+mode)
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("park-landed: %v: %s", err, out)
			}
			// Wait for B's park to finish: a 20ms condition poll with a 10s deadline.
			deadline := time.Now().Add(10 * time.Second)
			for {
				raw, _ := os.ReadFile(filepath.Join(bin, "park-b.out"))
				if strings.Contains(string(raw), b.ID) {
					break
				}
				if time.Now().After(deadline) {
					t.Fatalf("B's park did not finish within 10s: %s", raw)
				}
				time.Sleep(20 * time.Millisecond)
			}
			raw, err := os.ReadFile(rec)
			if err != nil {
				t.Fatal(err)
			}
			es, err := readParked(shell.Result{Stdout: string(raw)})
			if err != nil {
				t.Fatal(err)
			}
			got := map[string]bool{}
			for _, e := range es {
				got[e.ID] = e.Parked
			}
			if p, ok := got["A"]; !ok || p {
				t.Errorf("A %v (present %v), want cleared: %s", p, ok, raw)
			}
			if !got[b.ID] {
				out, _ := os.ReadFile(filepath.Join(bin, "park-b.out"))
				t.Errorf("B's park vanished: %s (park: %s)", raw, out)
			}
		})
	}
}

// fix-stale-park review round 1, item 2: an unreadable parked.json keeps the
// landing (exit 0) but says so on stderr, which the effect result records.
func TestParkLandedReportsAnUnreadableRecord(t *testing.T) {
	t.Parallel()
	rec := filepath.Join(t.TempDir(), ParkedPath)
	if err := os.WriteFile(rec, []byte(`[{"id": "t", "parked": tru`), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", parkLandedScript, "park-landed", "t", rec)
	var stderr strings.Builder
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("park-landed failed the landing: %v", err)
	}
	if !strings.Contains(stderr.String(), "park-landed") || !strings.Contains(stderr.String(), rec) {
		t.Errorf("stderr %q, want the unreadable record named", stderr.String())
	}
}

// spw-zqc: the refix facts, refixScript and unlandedScript treat a bead as the
// run's blocker of task X only on the exact match blockerRetireScript uses
// (the blocker label, the run key, title "blocker: X", first line "Blocked
// task: X"). A prerequisite that carries the key but is not that bead is not
// owned, and both scripts write nothing while one is there.
func TestOnlyAnExactBlockerIsTheRunsOwn(t *testing.T) {
	t.Parallel()
	setup := func(t *testing.T) (s scratchBD, task, blk, odd, key string) {
		s = newScratchBD(t)
		create := func(title, desc string, labels ...string) string {
			args := []string{"create", "--title", title, "--description", desc, "--json"}
			for _, l := range labels {
				args = append(args, "--labels", l)
			}
			var b struct{ ID string }
			if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
				t.Fatal(err)
			}
			return b.ID
		}
		task = create("fix-code-2: e7", "Plan.\nentry: e7 seq: 3", "sp:E1")
		key = blockerKeyLabelFor(task, "run1")
		blk = create("blocker: "+task, "Blocked task: "+task+"\nCause: needs a transport", "blocker", key)
		odd = create("worker", "a task of another epic", "sp:E2", key)
		s.run(nil, "bd", "dep", "add", task, blk)
		s.run(nil, "bd", "dep", "add", task, odd)
		return s, task, blk, odd, key
	}
	sh := func(t *testing.T, s scratchBD, stdin, script string, args ...string) string {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"-c", script}, args...)...)
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
		return string(out)
	}
	status := func(t *testing.T, s scratchBD, id string) (string, []string) {
		var shown []struct {
			Status string
			Labels []string
		}
		if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", id, "--json")), &shown); err != nil || len(shown) != 1 {
			t.Fatalf("bd show %s: %v", id, err)
		}
		return shown[0].Status, shown[0].Labels
	}
	t.Run("facts", func(t *testing.T) {
		s, task, blk, odd, _ := setup(t)
		before, after, _ := strings.Cut(blockerKeyID(), "{id}")
		facts, err := parsePrereqs(shell.Result{Stdout: sh(t, s, "", refixFactsScript, "refix-facts", "E1", before, strings.ReplaceAll(after, "{run}", "run1"), "run1")})
		if err != nil {
			t.Fatal(err)
		}
		owned := map[string]bool{}
		for _, p := range facts[task] {
			owned[p.ID] = p.Owned
		}
		if !owned[blk] || owned[odd] {
			t.Errorf("owned %v: want %s owned and %s not", owned, blk, odd)
		}
	})
	for _, script := range []string{"refix", "unlanded"} {
		t.Run(script, func(t *testing.T) {
			s, task, blk, odd, key := setup(t)
			if script == "refix" {
				sh(t, s, "", refixScript, "refix", task, "1", "run1", blockerKeyIDFor(task, "run1"))
			} else {
				sh(t, s, "needs a transport\n", unlandedScript, "unlanded", task, "run1", blockerKeyIDFor(task, "run1"))
			}
			for _, id := range []string{task, blk, odd} {
				if st, labels := status(t, s, id); st != "open" || slices.ContainsFunc(labels, func(l string) bool { return strings.HasPrefix(l, refixLabelPrefix) }) {
					t.Errorf("%s: %s %v, want open and untouched", id, st, labels)
				}
			}
			if _, labels := status(t, s, odd); !slices.Contains(labels, key) {
				t.Errorf("%s lost the key label %q: %v", odd, key, labels)
			}
		})
	}
}

// spw-zqc review round 1, item 1: a closed foreign prerequisite carrying the
// task's key must not stall the re-fix. The planner picks the task (its open
// blocker is exact; the foreign row is closed, so not a prerequisite), and
// refixScript closes that blocker and advances the attempt; when the task
// blocks again, the next plan picks attempt 2.
func TestRefixAdvancesPastAClosedForeignKeyedRow(t *testing.T) {
	t.Parallel()
	s := newScratchBD(t)
	create := func(title, desc string, labels ...string) string {
		args := []string{"create", "--title", title, "--description", desc, "--json"}
		for _, l := range labels {
			args = append(args, "--labels", l)
		}
		var b struct{ ID string }
		if err := json.Unmarshal([]byte(s.run(nil, "bd", args...)), &b); err != nil {
			t.Fatal(err)
		}
		return b.ID
	}
	sh := func(script string, args ...string) string {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"-c", script}, args...)...)
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s: %v: %s", args[0], err, out)
		}
		return string(out)
	}
	task := create("scaffold", "x", "sp:E1")
	dep := create("player", "y", "sp:E1")
	s.run(nil, "bd", "dep", "add", dep, task)
	key := blockerKeyLabelFor(task, "run1")
	foreign := create("worker", "a task of another epic", "sp:E2", key)
	s.run(nil, "bd", "dep", "add", task, foreign)
	s.run(nil, "bd", "close", foreign)
	plan := func() codeParkPlan {
		t.Helper()
		tree, err := parseTree(shell.Result{Stdout: sh(externalTreeScript, "external-tree", "E1")})
		if err != nil {
			t.Fatal(err)
		}
		before, after, _ := strings.Cut(blockerKeyID(), "{id}")
		facts, err := parsePrereqs(shell.Result{Stdout: sh(refixFactsScript, "refix-facts", "E1", before, strings.ReplaceAll(after, "{run}", "run1"), "run1")})
		if err != nil {
			t.Fatal(err)
		}
		return planParkingWith("", codeRoundOut{Escalated: []string{task}}, tree, facts, nil)
	}
	for attempt := 1; attempt <= 2; attempt++ {
		blk := create("blocker: "+task, "Blocked task: "+task+"\nCause: red build", "blocker", key)
		s.run(nil, "bd", "dep", "add", task, blk)
		p := plan()
		if len(p.Refix) != 1 || p.Refix[0].ID != task || p.Refix[0].Attempt != attempt {
			t.Fatalf("round %d: refix %+v, want %s attempt %d", attempt, p.Refix, task, attempt)
		}
		sh(refixScript, "refix", task, strconv.Itoa(attempt), "run1", blockerKeyIDFor(task, "run1"))
		var shown []struct {
			Status string
			Labels []string
		}
		if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", blk, "--json")), &shown); err != nil || len(shown) != 1 || shown[0].Status != "closed" {
			t.Errorf("round %d: blocker %s %+v, want closed", attempt, blk, shown)
		}
		if err := json.Unmarshal([]byte(s.run(nil, "bd", "show", foreign, "--json")), &shown); err != nil || len(shown) != 1 || !slices.Contains(shown[0].Labels, key) {
			t.Errorf("round %d: the foreign row's labels changed: %+v", attempt, shown)
		}
	}
}

// blockerKeyIDFor is task id's bound blocker key ID in run run: what the run
// passes its blocker scripts.
func blockerKeyIDFor(id, run string) string {
	return strings.NewReplacer("{id}", id, "{run}", run).Replace(blockerKeyID())
}
