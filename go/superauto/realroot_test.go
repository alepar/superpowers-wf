package superauto

import (
	"testing"

	"github.com/alepar/superpowers-wf/go/internal/testroot"
)

// realRoot is the real-root tier's skills root, or skips t with the reason.
func realRoot(t *testing.T) string {
	t.Helper()
	var skills string
	if bc, ok := Build(); ok {
		skills = bc.SkillsDir
	}
	return testroot.Resolve(t, skills)
}

// tryRealRoot is the real-root tier's skills root when it resolves; when it
// does not, ok is false and t keeps running (the skip lands on a subtest).
func tryRealRoot(t *testing.T) (root string, ok bool) {
	t.Helper()
	t.Run("real-root", func(t *testing.T) { root = realRoot(t) })
	return root, root != ""
}
