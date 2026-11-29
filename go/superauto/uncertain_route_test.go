package superauto

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// uncertainBaselinePath lists the sealed states with keyed effects that still
// have no Uncertain route: no route of their own and no Blocked route for
// OnFailureAs(wf.Uncertain, wf.Blocked) to take (sw-478p). A crashed keyed
// effect there waits for manual verification. The list may only shrink:
// route a state and delete its line (sw-478p's follow-up routes them).
const uncertainBaselinePath = "testdata/uncertain-route-baseline.txt"

// statesWithoutUncertainRoute is every sealed state, across the registered
// definitions and their children, with a keyed effect and no Uncertain edge,
// by its path; sorted and unique.
func statesWithoutUncertainRoute() []string {
	var out []string
	var visit func(v wf.DefView)
	visit = func(v wf.DefView) {
		for _, s := range v.States {
			if len(s.KeyedEffectKinds()) == 0 {
				continue
			}
			if !slices.ContainsFunc(s.Edges, func(e wf.EdgeView) bool { return e.Class == wf.Uncertain.String() }) {
				out = append(out, s.Path)
			}
		}
		for _, c := range v.Children {
			visit(c)
		}
	}
	for _, r := range Registrations() {
		visit(wf.Inspect(r.Def))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func readUncertainBaseline(t *testing.T) []string {
	t.Helper()
	b, err := os.ReadFile(uncertainBaselinePath)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, line := range strings.Split(string(b), "\n") {
		if line = strings.TrimSpace(line); line != "" && !strings.HasPrefix(line, "#") {
			out = append(out, line)
		}
	}
	return out
}

// Every state with a keyed effect has an Uncertain route, its own or its
// Blocked route's through OnFailureAs, unless the baseline lists it; a listed
// state that has one now, or no longer exists, is a stale line to delete.
// WF_UNCERTAIN_BASELINE_REGEN=1 rewrites the file (for a deliberate change).
func TestEveryKeyedEffectHasAnUncertainRoute(t *testing.T) {
	got := statesWithoutUncertainRoute()
	if os.Getenv("WF_UNCERTAIN_BASELINE_REGEN") == "1" {
		head := "# States with a keyed effect and no Uncertain route (no Blocked route for OnFailureAs to take).\n" +
			"# A crashed keyed effect there waits for manual verification. Shrink only: route a state, delete its line.\n"
		if err := os.WriteFile(uncertainBaselinePath, []byte(head+strings.Join(got, "\n")+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	base := readUncertainBaseline(t)
	for _, s := range got {
		if !slices.Contains(base, s) {
			t.Errorf("%s has a keyed effect and no Uncertain route: give it a Blocked route (OnFailureAs takes it) or its own Uncertain route", s)
		}
	}
	for _, s := range base {
		if !slices.Contains(got, s) {
			t.Errorf("%s: the baseline lists it but it has an Uncertain route now or no longer exists: delete its line", s)
		}
	}
}
