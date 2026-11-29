package superauto

import (
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The step-back with nothing to trace (sw-0owe, vision's rulings 1 and b).
//
// A step-back round, ordinary or forced, asks whether a higher-level
// correction dissolves the findings local fixes keep failing to close. When
// the round's report confirms no Blocking or Should-fix finding and the
// ledger, read and not empty, holds no live one for the loop's owner, there
// is no finding to trace, so the step-back seat is not dispatched:
// StepSelect records the typed skip and writes the plain local record the
// seat would have answered. The record goes through step-back-check like the
// seat's, so the round's cap test or branch, and the depth schedule after it,
// read a skipped round exactly as a dispatched local one.

// StepSkipReason is why a round's step-back was not dispatched, or
// stepSkipNone when it was. StepSelect routes on it (stepSkipReasons).
type StepSkipReason string

const (
	stepSkipNone StepSkipReason = "none"
	// stepSkipNothingAboveNit: the round's report confirms no Blocking or
	// Should-fix finding and the ledger holds no live one for the loop's owner.
	stepSkipNothingAboveNit StepSkipReason = "nothing-open-above-nit"
)

// stepSkipReasons registers the reasons as d's enum, the key of StepSelect's
// cases.
func stepSkipReasons(d *wf.Def) wf.Enum[StepSkipReason] {
	return wf.NewEnum(d, "step-skip-reason", stepSkipNone, stepSkipNothingAboveNit)
}

// routeStepSelect routes StepSelect on its skip reason: none dispatches the
// seat, any other reason takes the skip edge.
func routeStepSelect[S any](sel *wf.Compute[S, stepSelection], reasons wf.Enum[StepSkipReason], dispatch, skip wf.Edge[S]) {
	sel.RouteCases(wf.Cases(func(s stepSelection) StepSkipReason { return s.Skip }, reasons,
		wf.On(stepSkipNone, dispatch), wf.On(stepSkipNothingAboveNit, skip)))
}

// stepSelection is StepSelect's typed, journaled output: the round it judged
// and, when the seat is not dispatched, why.
type stepSelection struct {
	Round int            `json:"round"`
	Skip  StepSkipReason `json:"skip"`
}

// stepSkipSummary is the skipped round's record summary.
const stepSkipSummary = "local — nothing open above Nit: no Blocking or Should-fix finding to trace"

// stepSkipRecord is the record a skipped round writes: the seat's local answer
// with no trigger, pattern or cluster.
func stepSkipRecord() StepBackResult {
	return StepBackResult{Decision: "local", Triggers: []StepBackTrigger{}, Summary: stepSkipSummary,
		Target: "the current design", Pattern: "none", Clusters: []StepBackCluster{}}
}

// openAboveNit reports whether l holds a live Blocking or Should-fix entry
// owned by owner.
func openAboveNit(l Ledger, owner Owner) bool {
	for _, e := range l.OpenSet(owner) {
		if mustFixSeverity(e.Severity) {
			return true
		}
	}
	return false
}

// reportAboveNit reports whether the round's report confirms a Blocking or
// Should-fix finding.
func reportAboveNit(rep RoastReportResult) bool {
	for _, f := range rep.Confirmed {
		if mustFixSeverity(string(f.Severity)) {
			return true
		}
	}
	return false
}

// selectStepBack is StepSelect's decision. The seat is skipped only on
// positive evidence that nothing is open above Nit: the round's report
// confirms none and the ledger is known (l is nil when it was absent or
// empty, which proves nothing) and holds no live one for owner.
func selectStepBack(round int, reportOpen bool, l *Ledger, owner Owner) stepSelection {
	sel := stepSelection{Round: round, Skip: stepSkipNone}
	if !reportOpen && l != nil && !openAboveNit(*l, owner) {
		sel.Skip = stepSkipNothingAboveNit
	}
	return sel
}

// roundStepBack is the round's step-back result: the skip record when this
// round's StepSelect skipped the seat and no seat record was written since (a
// rejected skip record re-dispatches the seat, whose answer then counts),
// else the seat's latest accepted output. skipped and agentWrites are the
// loop's round-scoped counters on the two edges into the check.
func roundStepBack[S any](c wf.Ctx, agent *wf.Agent[S, StepBackResult], skipped, agentWrites wf.Counter) StepBackResult {
	if c.Count(skipped) > 0 && c.Count(agentWrites) == 0 {
		return stepSkipRecord()
	}
	return wf.OutputOf(c, agent)
}

// knownLedger parses an observed ledger read: nil when the file was absent or
// empty (no evidence either way), an error when it cannot be parsed.
func knownLedger(c wf.Ctx, o wf.Observation[shell.Result]) (*Ledger, error) {
	r, err := wf.Observed(c, o)
	if err != nil {
		return nil, err
	}
	if strings.TrimSpace(r.Stdout) == "" {
		return nil, nil
	}
	l, err := Parse(r.Stdout)
	if err != nil {
		return nil, err
	}
	return &l, nil
}
