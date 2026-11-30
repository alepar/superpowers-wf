package superauto

import (
	"errors"
	"fmt"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// commitSubmissionCheck reads the reported object after the child has worked.
// ResolveCommit must return the very same name, which excludes abbreviations
// in SHA-256 repositories and object names that peel to a different commit.
// An empty ref means the field does not apply to this result.
func commitSubmissionCheck[O any](field, worktree string, target func(O) (sha, ref string), accepted, refused O) wf.Check[O] {
	formError := func(sha string) error {
		return fmt.Errorf("%s %q is not a full commit SHA; copy the full lowercase SHA from git rev-parse", field, sha)
	}
	check := wf.Checkf(field, func(out O, c wf.Ctx) error {
		sha, ref := target(out)
		if ref == "" {
			return nil
		}
		if !isCommitID(sha) {
			return formError(sha)
		}
		resolved, err := wf.Observed(c, git.ResolveCommit(worktree, sha))
		switch {
		case errors.Is(err, wf.ErrUnavailable):
			return err
		case err != nil:
			return fmt.Errorf("%s %s does not resolve to a commit when checking against %s; copy the full SHA of a commit in that history: %v", field, sha, ref, err)
		case resolved != sha:
			return fmt.Errorf("%s %s resolves to %s when checking against %s; copy the full commit SHA", field, sha, resolved, ref)
		}
		reachable, err := wf.Observed(c, git.IsAncestor(worktree, sha, ref))
		if err != nil {
			return fmt.Errorf("check %s %s against %s: %w", field, sha, ref, err)
		}
		if !reachable {
			return fmt.Errorf("%s %s is not reachable from %s; report the full SHA of a commit in that history", field, sha, ref)
		}
		return nil
	}).ObservesFrom(func(out O) []wf.Reader {
		sha, ref := target(out)
		if ref == "" || !isCommitID(sha) {
			return nil
		}
		return []wf.Reader{git.ResolveCommit(worktree, sha), git.IsAncestor(worktree, sha, ref)}
	})
	sha, ref := target(accepted)
	badSHA, _ := target(refused)
	return check.Accepts(accepted, wf.ExampleObserved(git.ResolveCommit(worktree, sha), sha),
		wf.ExampleObserved(git.IsAncestor(worktree, sha, ref), true)).
		Refuses(refused, formError(badSHA).Error())
}

func commitAt[O any](ref string, sha func(O) string) func(O) (string, string) {
	return func(out O) (string, string) { return sha(out), ref }
}

func isCommitID(s string) bool {
	if len(s) != 40 && len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}
