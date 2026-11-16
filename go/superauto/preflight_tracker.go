package superauto

import (
	"fmt"
	"regexp"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// trackerTransient matches a bd failure that passes on its own: a read that
// timed out, or contention for a lock another process holds. A bare "lock"
// is not enough: a lock file that cannot be created is permanent.
var trackerTransient = regexp.MustCompile(`(?i)timed out|database is locked|lock held|lock acquisition timeout|resource busy|database is busy`)

// trackerPermanent matches a failure only a person can fix even when it
// mentions a lock: permissions and paths. It takes precedence.
var trackerPermanent = regexp.MustCompile(`(?i)permission denied|no such file|read-only file system`)

// trackerReady is PreflightTracker's reading of the tracker probe, classed by
// what the bd runtime returns. A transient failure (timeout, held lock) is
// Unavailable, so the state backs off and reads again. Anything else that
// fails, a missing bd executable or a workspace with no beads database among
// them, is a tracker that is not there: false, the stop that says to install
// bd and run bd init.
func trackerReady(c wf.Ctx, probe wf.Observation[[]bd.Issue]) (bool, error) {
	_, err := wf.Observed(c, probe)
	switch {
	case err == nil:
		return true, nil
	case trackerPermanent.MatchString(err.Error()):
		return false, nil
	case trackerTransient.MatchString(err.Error()):
		return false, fmt.Errorf("%w: %v", wf.ErrUnavailable, err)
	}
	return false, nil
}
