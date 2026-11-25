package superauto

import (
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// TestExecLint (reference workflow S3a): no served entry passes a value an
// agent could have shaped into a shell argv. Every placeholder in a shell or
// command argv is a param, a builtin, or a field of a validated type
// (pattern-tagged, an integer, an enum) everywhere it can bind; free text
// rides stdin. There is no allowlist: a new finding is fixed, not pinned.
func TestExecLint(t *testing.T) {
	t.Parallel()
	for _, d := range []*wf.Def{Definition(), SuperDesign(), SuperCode(), SuperRoast()} {
		for _, p := range d.LintExec() {
			t.Error(p.Line())
		}
	}
}
