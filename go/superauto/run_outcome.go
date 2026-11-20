package superauto

import (
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// RunOutcomeOf is the outcome a run that reached its finish ends with, read
// from its report-status line (sw-q8l8, vision ruling 1): partial when the
// line reads not ready (parked tasks, an unresolved Blocking finding, a final
// review not ready, escalations, tasks pending retry, a failed or unmeasured
// sweep), stalled when it reads stalled, success when it reads clean or
// degraded, and "" for a line that is no status line. report-status is the
// one definition of not ready; this only names its verdict, so the run's
// terminal outcome, report.md and the hand-off never disagree.
func RunOutcomeOf(statusLine string) wf.Outcome {
	s := strings.TrimSpace(statusLine)
	switch {
	case strings.HasPrefix(s, "status: not ready"):
		return wf.Partial
	case strings.HasPrefix(s, "status: stalled"):
		return wf.Stalled
	case strings.HasPrefix(s, "status: clean"), strings.HasPrefix(s, "status: degraded"):
		return wf.Success
	}
	return ""
}

// outcomeLine is the line report.md and the hand-off show after the status
// line: the outcome the run ends with ("" when the status line is none).
func outcomeLine(statusLine string) string {
	switch o := RunOutcomeOf(statusLine); o {
	case "":
		return ""
	case wf.Partial:
		return "outcome: partial (handed off not ready: the run does not end success)"
	default:
		return "outcome: " + string(o)
	}
}

// renderedStatus is the status line a ReportRender output shows: its Status,
// or, for an output an older definition saved without one (a run adopted
// after its render), its report text's first line, which is the status line.
func renderedStatus(out topReportOut) string {
	if out.Status != "" {
		return out.Status
	}
	return firstLine(out.Report)
}

// endsPartial reports whether the run ends partial. A Finish child that
// ended partial (finishOutcome, its ChildOutcome) is kept whatever ending it
// chose: a not-ready finish gate makes the kept, merged and PR endings
// partial too (vision A3, spw-x5r). A finish that handed off judged the
// status it sent, partial or not; any other finish leaves the report's
// status line to decide.
func endsPartial(fin FinishResult, finishOutcome wf.Outcome, render topReportOut) bool {
	if finishOutcome == wf.Partial {
		return true
	}
	if fin.Outcome == FinishHandedOffOutcome && finishOutcome != "" {
		return finishOutcome == wf.Partial
	}
	return RunOutcomeOf(renderedStatus(render)) == wf.Partial
}

// partialWhenNotReady ends a finish terminal partial when the run handed off,
// or reported, not ready (endsPartial).
func partialWhenNotReady[S, F, R any](t *wf.Terminal[S], finish *wf.Sub[F, FinishInput, FinishResult], render *wf.Compute[R, topReportOut]) {
	t.PartialWhen(func(c wf.Ctx) bool {
		return endsPartial(wf.ChildResult(c, finish), wf.ChildOutcome(c, finish), wf.ComputedOf(c, render))
	})
}

// sentStatus is the status line plan p sends: its Status, or for a plan an
// older definition saved without one, the message's status line.
func sentStatus(p handoffPlan) string {
	if p.Status != "" {
		return p.Status
	}
	for _, l := range strings.Split(p.Message, "\n") {
		if strings.HasPrefix(l, "status:") {
			return l
		}
	}
	return ""
}
