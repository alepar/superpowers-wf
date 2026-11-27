package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// DesignFixScopePrepare (sw-ea3j): FixPropose's own check skips the scope
// redirect's partition when the ledger is unreadable at submission, so a
// revision that drops a kept fix reaches Prepare. Prepare returns it to
// FixPropose once with the reason; the same revision again spends the
// return and the design stops on Prepare's old failure route.
func TestDesignFixScopePrepareReturnsThenStops(t *testing.T) {
	t.Parallel()
	w, _, f, _ := crossCheckWorld(t)
	spec := checkerBaselineSpec(scopedRollbackRequest)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if raw, ok := checkerBaselineRead(d, scopedRollbackRequest); ok {
				return raw, true
			}
			return next(d)
		}
	})
	mockScopeBaseline(t, w, "headsha", scopedRollbackRequest, spec)
	kept := plannedFix{Entry: f.ID, Change: "define the rollback order", Files: []string{}}
	replaced := plannedFix{Entry: crossCheckOther.ID, Change: "state the retry budget", Files: []string{}}
	replay := &scopeReplay{identity: scopeBaselineFixtureIdentity(scopedRollbackRequest, spec), head: "headsha",
		routes:    map[string][]string{"design-local-fix": {"redirect"}},
		partition: map[string]*ScopeGradePartition{"design-local-fix": {Kept: []string{kept.Entry}, Replaced: []string{replaced.Entry}, Replacement: "a smaller budget", DirectCheck: "check the budget"}}}
	redirected := false
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if args := scopedGradeRead(d); args != nil && args[6] == "design-local-fix" {
				redirected = true
			}
			if raw, ok := replay.read(d); ok {
				return raw, true
			}
			// From the redirect on, the ledger cannot be read.
			if redirected && isArgvRead(d, receiptReadScript) && strings.HasSuffix(argvOfRead(d)[len(argvOfRead(d))-1], FindingsPath) {
				out, _ := json.Marshal(shell.Result{Stdout: "{"}) // malformed: unreadable
				return out, true
			}
			return next(d)
		}
	})
	steps := designThroughCoverage()
	steps[0] = wftest.SubmitAt("RootBrainstorm", checkerRootBrainstorm(scopedRollbackRequest))
	dropsKept := wftest.SubmitAt("FixPropose", fixPlan{Fixes: []plannedFix{{Entry: replaced.Entry, Change: "a smaller budget", Files: []string{}}}})
	clean := wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{}})
	steps = append(steps, roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", stepBackLocal()),
		wftest.SubmitAt("FixPropose", fixPlan{Fixes: []plannedFix{kept, replaced}}), clean,
		dropsKept, clean, dropsKept, clean)
	tr := runDesignInMode(t, "", Options{Autonomous: true}, w, map[string]string{"goal": scopedRollbackRequest}, true, steps...)
	assertOneReturn(t, tr, "DesignFixScopePrepare", "FixPropose", "changed or dropped kept local design fix "+kept.Entry)
	if visitsOf(tr, "DesignFixScopePrepare") != 3 || tr.Terminal() == "" || !strings.Contains(strings.Join(tr.Route(), " "), "DesignStopped") {
		t.Fatalf("terminal %q; want the graded plan, the returned revision and the stop; route %v", tr.Terminal(), tr.Route())
	}
}
