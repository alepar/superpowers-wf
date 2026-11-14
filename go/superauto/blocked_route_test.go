package superauto

import (
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// blockedRouteExceptions lists the agent states, and the command states with a
// keyed effect, that declare no Blocked route (section A3 of the
// escalation-and-recovery plan), by state path, each with its reason. Such a state
// waits on a human when it fails blocked (A2) instead of taking its failure
// path. None is needed today: every audited state's designed failure path is
// also the right answer to a cause only a human can clear.
var blockedRouteExceptions = map[string]string{}

// TestEveryAgentStateRoutesBlocked is the A3 lint. Every agent state, and every
// command state with a keyed effect (G4: a not-applied effect that is not
// re-issued settles Blocked), across all entry definitions routes wf.Blocked:
//   - to the same state as its exhausted edge, the designed failure path the
//     NoHalt audit and the invariants already pin: the task stages go to
//     Blocker (Triage to BlockerEdge: held), the design agents to the design
//     stop, the roast agents to their degraded lane or report, and the
//     code-roast loop, report and finish states to the path that continues to
//     Finish or to its stalled stop;
//   - and from there to a terminal of the same definition, so an autonomous
//     run reaches a hand-back instead of waiting mid-flight.
//
// A state listed in blockedRouteExceptions must declare no Blocked route.
func TestEveryAgentStateRoutesBlocked(t *testing.T) {
	audited := 0
	seen := map[string]bool{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" && (s.Kind != "command" || len(s.CommandKey) == 0) {
				continue
			}
			if seen[s.Path] {
				continue
			}
			seen[s.Path] = true
			audited++
			blocked, exhausted := blockedAndExhausted(s)
			if why, ok := blockedRouteExceptions[s.Path]; ok {
				if why == "" {
					t.Errorf("%s: exception without a reason", s.Path)
				}
				if blocked != nil {
					t.Errorf("%s: listed as an exception but routes Blocked to %s; drop the exception", s.Path, blocked.To)
				}
				continue
			}
			switch {
			case blocked == nil:
				t.Errorf("%s (%s): no OnClass(wf.Blocked, ...) route: a blocked failure would wait mid-flight", s.Path, s.Kind)
			case exhausted == nil:
				t.Errorf("%s: Blocked routes to %s but the state has no exhausted edge to compare it with", s.Path, blocked.To)
			case blocked.To != exhausted.To:
				t.Errorf("%s: Blocked routes to %s, its failure path (exhausted edge) to %s", s.Path, blocked.To, exhausted.To)
			case !reachesTerminal(v, blocked.To):
				t.Errorf("%s: Blocked route target %s reaches no terminal of %s", s.Path, blocked.To, v.Name)
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, d := range []*wf.Def{Definition(), SuperDesign(), SuperCode(), SuperRoast()} {
		walk(wf.Inspect(d))
	}
	if audited < 60 {
		t.Fatalf("audited only %d states: the lint is not reaching the definitions", audited)
	}
	for path := range blockedRouteExceptions {
		if !seen[path] {
			t.Errorf("exception %s names no audited state", path)
		}
	}
}

// The task stages' Blocked routes are the phase's blocker path, by name.
func TestTaskStagesRouteBlockedToBlocker(t *testing.T) {
	v := wf.Inspect(taskChild().Def())
	for name, want := range map[string]string{"Implement": "Blocker", "Review": "Blocker", "Fix": "Blocker", "Rebase": "Blocker", "Triage": "BlockerEdge"} {
		blocked, _ := blockedAndExhausted(findState(t, v, name))
		if blocked == nil || blocked.To != want {
			t.Errorf("task %s: Blocked route %+v, want one to %s", name, blocked, want)
		}
	}
}

// blockedAndExhausted returns s's Blocked class edge and its exhausted edge.
func blockedAndExhausted(s wf.StateView) (blocked, exhausted *wf.EdgeView) {
	for i, e := range s.Edges {
		switch {
		case e.Class == wf.Blocked.String():
			blocked = &s.Edges[i]
		case e.Fallback == "exhausted":
			exhausted = &s.Edges[i]
		}
	}
	return blocked, exhausted
}

// reachesTerminal reports whether a terminal of v is reachable from the state
// named from along v's edges.
func reachesTerminal(v wf.DefView, from string) bool {
	byName := map[string]wf.StateView{}
	for _, s := range v.States {
		byName[s.Name] = s
	}
	seen := map[string]bool{}
	queue := []string{from}
	for len(queue) > 0 {
		n := queue[0]
		queue = queue[1:]
		if seen[n] {
			continue
		}
		seen[n] = true
		s, ok := byName[n]
		if !ok {
			continue
		}
		if s.Kind == "terminal" {
			return true
		}
		for _, e := range s.Edges {
			queue = append(queue, e.To)
		}
	}
	return false
}
