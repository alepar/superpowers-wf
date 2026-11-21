package superauto

import (
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// TestEveryAgentPromptBindsScratch: every agent state of every registered
// definition binds its own SCRATCH dir, whatever constructor built its prompt
// (file, PromptFor candidates or inline text). Only the contract stub children
// (stubChild, test doubles named "stub-...") are skipped.
func TestEveryAgentPromptBindsScratch(t *testing.T) {
	bound := 0
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" || strings.HasPrefix(v.Name, "stub-") {
				continue
			}
			var got string
			for _, in := range s.Inputs {
				if strings.HasPrefix(in, "bound SCRATCH = ") {
					got = in
				}
			}
			dir := "`{records}/scratch/" + v.Name + "-" + s.Name
			if v.Name == "task" {
				dir += "-{id}"
			}
			if v.Name == "super-roast-judge-seat" {
				// Executable probes must not share files across findings or seats.
				dir += "-{mode}-{round}-{finding.id}-{name}"
			}
			if v.Name == "super-roast-identity" {
				dir += "-{mode}-{round}-{key}"
			}
			dir += "/`"
			if !strings.Contains(got, "Use only "+dir+" and your task worktree; never delete a file you did not create; never touch the coordinator's files.") {
				t.Errorf("%s does not bind its SCRATCH dir %s; got %q", s.Path, dir, got)
				continue
			}
			bound++
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, r := range Registrations() {
		walk(wf.Inspect(r.Def))
	}
	if bound < 50 {
		t.Fatalf("only %d agent states bound SCRATCH; the walk matched too little", bound)
	}
}
