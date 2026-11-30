package superauto

import (
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// TestEveryAgentPromptBindsScratch: every agent state of every registered
// definition binds its own SCRATCH dir, whatever constructor built its prompt
// (file, PromptFor candidates or inline text). The scope grader uses a
// private workspace and binds only its packet. Contract stub children are skipped.
func TestEveryAgentPromptBindsScratch(t *testing.T) {
	t.Parallel()
	bound := 0
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" || strings.HasPrefix(v.Name, "stub-") {
				continue
			}
			if v.Name == "scope-grade-unit" && s.Name == "ScopeGradeReview" {
				if v.Version < 1 {
					t.Errorf("%s must pin its private workspace and packet definition", s.Path)
				}
				if len(s.Inputs) != 1 || s.Inputs[0] != "bound SCOPE_PACKET = {isolatedScopePacket}" {
					t.Errorf("%s must bind only the sealed packet, got %q", s.Path, s.Inputs)
				}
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
			// A typed template binds the dir alone, as a path; scratch.tmpl.md
			// carries the instruction.
			if got == "bound SCRATCH = "+strings.TrimPrefix(dir, "`") {
				bound++
				continue
			}
			dir += "/`"
			if !strings.Contains(got, "Use "+dir+" for temporary files.") ||
				!strings.Contains(got, "When the dispatch grants writes in the assigned worktree, you may edit or delete files there as the task requires.") ||
				!strings.Contains(got, "Protect engine state and coordinator files. Stay within your granted write scope.") {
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
