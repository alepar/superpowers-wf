package superauto

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// failedOutputReaders lists every state that a failure route can reach and
// that reads the failed state's output: a Map sourced from it ("output of S",
// "computed value of S"), or a prompt input "out S". A failure route is an
// edge with a Fallback (exhausted, stalled) or a Class. The walk follows edges
// from the route's target within the same definition and never passes back
// through the failed state, whose re-entry would produce a new output.
func failedOutputReaders(v wf.DefView) []string {
	var out []string
	byName := map[string]wf.StateView{}
	for _, s := range v.States {
		byName[s.Name] = s
	}
	reads := func(r wf.StateView, s string) bool {
		if r.Source == "output of "+s || r.Source == "computed value of "+s {
			return true
		}
		for _, in := range r.Inputs {
			if in == "out "+s || strings.HasPrefix(in, "out "+s+" ") {
				return true
			}
		}
		return false
	}
	for _, s := range v.States {
		for _, e := range s.Edges {
			if e.Fallback == "" && e.Class == "" {
				continue
			}
			seen := map[string]bool{s.Name: true}
			for queue := []string{e.To}; len(queue) > 0; queue = queue[1:] {
				n := queue[0]
				if seen[n] {
					continue
				}
				seen[n] = true
				r, ok := byName[n]
				if !ok {
					continue
				}
				if reads(r, s.Name) {
					out = append(out, fmt.Sprintf("%s: %s --[%s]--> ... %s reads its output (%s)", v.Name, s.Name, e.Label, r.Name, r.Source))
				}
				for _, x := range r.Edges {
					queue = append(queue, x.To)
				}
			}
		}
	}
	for _, c := range v.Children {
		out = append(out, failedOutputReaders(c)...)
	}
	return out
}

func TestFailureRoutesReadNoFailedOutput(t *testing.T) {
	t.Parallel()
	got := failedOutputReaders(wf.Inspect(Definition()))
	slices.Sort(got)
	for _, p := range slices.Compact(got) {
		t.Errorf("a failure route reaches a reader of the failed state's output: %s", p)
	}
}

func TestFailedOutputReadersFlagsAMapOverAFailedState(t *testing.T) {
	t.Parallel()
	v := wf.DefView{Name: "x", States: []wf.StateView{
		{Name: "A", Edges: []wf.EdgeView{{Label: "dead", To: "M", Fallback: "exhausted"}}},
		{Name: "M", Source: "output of A"},
	}}
	got := failedOutputReaders(v)
	if len(got) != 1 || !strings.Contains(got[0], "A") || !strings.Contains(got[0], "M") {
		t.Fatalf("got %v, want one problem naming A and M", got)
	}
	v.States[0].Edges[0].Fallback = ""
	if got := failedOutputReaders(v); len(got) != 0 {
		t.Fatalf("a normal edge is not a failure route: %v", got)
	}
}
