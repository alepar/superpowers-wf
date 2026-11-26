package superauto

import (
	"testing"
)

// TestExecLint (reference workflow S3a): no served entry passes a value an
// agent could have shaped into a shell argv. Every placeholder in a shell or
// command argv is a param, a builtin, or a field of a validated type
// (pattern-tagged, an integer, an enum) everywhere it can bind; free text
// rides stdin. Every placeholder binds something: one that nothing binds
// halts the run when its state runs (sw-j95s: inline script source read as
// a placeholder). Each entry is linted with the params it supplies. There is
// no allowlist: a new finding is fixed, not pinned.
func TestExecLint(t *testing.T) {
	t.Parallel()
	for _, r := range paramsWith(BuildCheckout{}, false) {
		var params []string
		for _, p := range r.Params {
			params = append(params, p.Name)
		}
		for _, p := range r.Def.LintExec(params...) {
			t.Error(p.Line())
		}
	}
}
