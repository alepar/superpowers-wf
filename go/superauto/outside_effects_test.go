package superauto

import (
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// sw-llwv: an uncertain effect is the coordinator's to settle, except one
// outside the run: the branch push, the PR create and the merge to base stay
// a person's. Every other effect is inside the run.
func TestOnlyThePushPRAndBaseMergeAreOutsideTheRun(t *testing.T) {
	t.Parallel()
	outsideKeys := []string{`"git", "push"`, `"finish-pr"`, "key=finish-merge/"}
	const marker = "(outside the run"
	seen := map[string]bool{}
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			for _, e := range s.Edges {
				for _, eff := range e.Effects {
					want := false
					for _, k := range outsideKeys {
						if strings.Contains(eff, k) {
							want, seen[k] = true, true
						}
					}
					if got := strings.Contains(eff, marker); got != want {
						t.Errorf("%s/%s edge %q effect %s: outside = %v, want %v", v.Name, s.Name, e.Label, eff, got, want)
					}
				}
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, r := range Registrations() {
		walk(wf.Inspect(r.Def))
	}
	for _, k := range outsideKeys {
		if !seen[k] {
			t.Errorf("no effect matching %s found: the check sees nothing to mark", k)
		}
	}
}
