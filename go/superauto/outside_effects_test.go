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
	outsideKeys := []string{"key=finish-push/", "key=finish-pr/", "key=finish-merge/"}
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
			t.Errorf("no effect with %s found: the check sees nothing to mark", k)
		}
	}
}

// sw-llwv (r2-hermes-flash): CoveragePre runs coverage-precheck, a pure read
// (it prints findings and writes nothing), so the run declares it safe to
// run again: a crash re-runs it rather than asking anyone to settle it. The
// engine re-issues no other command a not-applied settlement leaves open.
func TestCoveragePrecheckIsDeclaredSafeToRerun(t *testing.T) {
	t.Parallel()
	found := false
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Name == "CoveragePre" {
				found = true
				if !s.Idempotent {
					t.Errorf("%s/%s: a pure read not declared Idempotent", v.Name, s.Name)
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
	if !found {
		t.Fatal("no CoveragePre state found")
	}
}
