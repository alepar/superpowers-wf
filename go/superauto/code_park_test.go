package superauto

import (
	"slices"
	"testing"
)

// planParking parks the round's blocked tasks and the open, unassigned tasks
// whose dependencies reach a stuck one; it never parks another actor's task
// or an independent one, and a task ready again means the round is not done.
func TestPlanParkingDependencyClosure(t *testing.T) {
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
	want := []string{"b=" + ParkTaskBlocked, "s1=" + ParkTaskStranded, "s2=" + ParkTaskStranded, "s3=" + ParkTaskStranded}
	if !slices.Equal(got, want) || len(p.Ready) != 0 {
		t.Fatalf("items %v ready %v, want %v", got, p.Ready, want)
	}
	if r := p.Items[3].Reason; r != "stranded behind h" {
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
