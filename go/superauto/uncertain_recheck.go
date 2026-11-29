package superauto

import (
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// uncertainRecheck is the result of a re-check after an idempotent command
// the engine cannot say ran (sw-y1sf): Found when a typed read of the world
// (existence, id-set equality, byte equality; never content) shows the
// command's product, else Cause names what is missing. The Blocked-style exit
// that follows a failed re-check carries Cause in the journal.
type uncertainRecheck struct {
	Found bool   `json:"found"`
	Cause string `json:"cause,omitempty"`
}

// recheckOf reads an observation whose script exits 0 when the product is
// there and prints, otherwise, the cause on its last line.
func recheckOf(c wf.Ctx, obs wf.Observation[shell.Result], what string) (uncertainRecheck, error) {
	r, err := wf.Observed(c, obs)
	return recheckCause(r.Exit, r.Stdout, err, what), nil
}

// recheckCause types a re-check read: exit 0 is found; any other exit
// carries the last line the script printed; a read that is unavailable is a
// cause too, never found.
func recheckCause(exit int, stdout string, err error, what string) uncertainRecheck {
	if err != nil {
		return uncertainRecheck{Cause: what + ": re-check unavailable: " + err.Error()}
	}
	if exit == 0 {
		return uncertainRecheck{Found: true}
	}
	cause := strings.TrimSpace(stdout)
	if i := strings.LastIndex(cause, "\n"); i >= 0 {
		cause = cause[i+1:]
	}
	if cause == "" {
		cause = "re-check failed"
	}
	return uncertainRecheck{Cause: what + ": " + cause}
}

// routeRecheck routes a re-check: on to cont when the product is there,
// otherwise to blocked, marked Ends(ends) when ends is set (a stop no human
// gate or budget reaches). A re-check whose own read is unavailable takes
// the blocked edge too: it does not show the product.
func routeRecheck[S any](chk *wf.Compute[S, uncertainRecheck], cont, blocked wf.State, contLabel, blockedLabel, ends string) {
	stop := func(label string) wf.Edge[S] {
		e := chk.To(blocked, label)
		if ends != "" {
			e = e.Ends(ends)
		}
		return e
	}
	chk.Retry(wf.Attempts(1, stop(blockedLabel+" (re-check unavailable)")))
	chk.RouteCases(wf.CasesOpen(func(u uncertainRecheck) bool { return u.Found },
		wf.On(true, chk.To(cont, contLabel))).
		Otherwise(stop(blockedLabel)))
}
