package superauto

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A design step whose agent reports blocked, or whose hand-back fails or is
// refused until its attempts are spent, does not end an autonomous run
// (guard-audit: "a design gate never ends an autonomous run"). Its exhausted
// and Blocked edges enter the step's Spent state, which records in the
// level's promotion ledger what the step needed and what the design goes on
// without, and takes the route a later step can act from. The entry is the
// gate routes' own (gateLedgerEffect): a `[gap]` line makes the final report
// read not ready.
//
// A run with a person present keeps the stop the step had: the Spent state
// ends the design and records nothing.
//
// A failed effect on the step's own edge is a Blocked failure too, so it
// enters the Spent state as the agent's blocked report does (as at the
// promotion repair, repairState). The Spent state's edge writes the ledger: a
// records dir that cannot be written stops the design there.

// The Spent states of the root design's steps.
type (
	PromoReviewSpent         struct{}
	CoverageCanonSpent       struct{}
	CoverageReviewSpent      struct{}
	CoverageReview2Spent     struct{}
	CoverageUnionSpent       struct{}
	CoverageApplySpent       struct{}
	CoverageScriptSpent      struct{}
	CoverageDispositionSpent struct{}
	StepKeysSpent            struct{}
	Step1Spent               struct{}
	FixProposeSpent          struct{}
	FixSpent                 struct{}
	DescendSpent             struct{}
	// ConflictStepBackBlocked tells a blocked conflict step-back (an
	// impasse) from a failed write of its record (an environment stop).
	ConflictStepBackBlocked struct{}
)

// The engine gives a write of a state's own edge that did not land a Blocked
// cause in one of three wordings; an agent's blocked report carries the
// agent's own words. The cause has no typed origin yet, so the wording is
// matched, and TestEngineWordingOfAWriteFaultIsPinned holds the engine to it.
//
// effectFaultPrefix starts the cause of an effect that failed when applied
// ("edge effect <adapter>.<op> failed: ...", wf/engine.go edgeFailed; an
// unavailable effect with no Unavailable route is worded the same).
const effectFaultPrefix = "edge effect "

// effectNotApplied is the cause of an effect whose intent was journaled,
// whose outcome was uncertain, and which was then settled as not applied
// ("effect <seq> settled as not applied", wf/engine_effects.go settle).
var effectNotApplied = regexp.MustCompile(`^effect [0-9]+ settled as not applied($|; )`)

// effectUncertain is the cause of an effect whose outcome stayed uncertain and
// that reached the state by OnFailureAs(Uncertain, Blocked) (sw-478p): "effect
// <seq> (<adapter>.<op>): ..." or "effect <seq> (<adapter>.<op>) is not
// idempotent and ...", wf/engine_effects.go checkThenApply. A write that may or
// may not have landed is the environment's, as one that did not.
var effectUncertain = regexp.MustCompile(`^effect [0-9]+ \([^ ()]+\.[^ ()]+\)(: | is not idempotent )`)

// effectFault is the edge write that did not land (failed, settled as not
// applied, or uncertain) whose Blocked route entered the current state, "" when the state
// was entered by an agent's blocked report or any other way. A state whose Blocked class is shared with its edge's
// writes reads it to keep an environment fault (a records file, the tracker,
// git) a stop: only an agent's refusal or exhaustion is routed on.
func effectFault(c wf.Ctx) string {
	if why := wf.BlockedCause(c); isEffectFault(why) {
		return why
	}
	return ""
}

// isEffectFault reports whether why, a Blocked cause, is one of the engine's
// wordings of an edge write that did not land, or may not have.
func isEffectFault(why string) bool {
	return strings.HasPrefix(why, effectFaultPrefix) || effectNotApplied.MatchString(why) || effectUncertain.MatchString(why)
}

// effectFaultLabel labels the edge an effect fault takes to the stop.
const effectFaultLabel = "a write on its edge failed (a records file, the tracker or git): repair it, then resume"

// The Spent states of a local design level's steps.
type (
	LocalPromoReviewSpent struct{}
)

// stepSpentOut is what a step's Spent state found: the cause and what the
// design goes on without, whether the run goes on (autonomous) or stops for
// the person present, and whether a later round still acts on it.
type stepSpentOut struct {
	Cause   string `json:"cause"`
	Proceed bool   `json:"proceed"`
	// Fault is the failed effect of the step's own edge that entered the
	// state (effectFault): the environment's, never recorded as a gap.
	Fault string `json:"fault,omitempty"`
	// Park lists the beads the state's edge parks on its way on (a level set
	// aside parks the children filed under it, levelChildrenLeft).
	Park []string `json:"park,omitempty"`
}

// stepSpent is one step's Spent state and what its routing needs.
type stepSpent[G any] struct {
	s    *wf.Compute[G, stepSpentOut]
	step string
	r    gateRoute
	// park, when set, is the park of one bead of the state's output
	// (stepSpentOut.Park), applied on the way on before the entry.
	park func(c wf.Ctx, id string) wf.Effect
}

// State is the Spent state, the target of the step's exhausted and Blocked
// edges.
func (sp stepSpent[G]) State() wf.State { return sp.s }

// handBackSpent is the cause a Spent state records for an agent whose
// attempts ran out with no blocked report.
const handBackSpent = "its hand-back failed or was refused twice"

// newStepSpent declares step's Spent state under r. auto reports an
// autonomous run; failed is the cause recorded when no blocked report
// entered the state; lost says what the design goes on without; open, when set,
// reports that a later round still acts on the step's work, so the entry is
// recorded open and not as a gap. The state is declared before the step's
// Spec (its retry names it); goesOn wires its edges once the onward state
// exists.
func newStepSpent[G any](d *wf.Def, step string, r gateRoute, auto func(wf.Ctx) bool, failed string, lost func(wf.Ctx) string) stepSpent[G] {
	return newStepSpentParking[G](d, step, r, auto, failed, func(c wf.Ctx) (string, []string, error) { return lost(c), nil, nil })
}

// newStepSpentParking is newStepSpent for a step whose way on parks beads:
// found also returns their ids (stepSpentOut.Park), read by the state itself
// so the entry names them. found is asked only in a run that goes on.
func newStepSpentParking[G any](d *wf.Def, step string, r gateRoute, auto func(wf.Ctx) bool, failed string, found func(wf.Ctx) (lost string, park []string, err error)) stepSpent[G] {
	s := wf.NewCompute[G](d, func(c wf.Ctx) (stepSpentOut, error) {
		cause := failed
		if why := wf.BlockedCause(c); why != "" {
			cause = "blocked: " + why
		}
		o := stepSpentOut{Proceed: auto(c), Fault: effectFault(c)}
		if !o.Proceed || o.Fault != "" {
			o.Cause = cause
			return o, nil
		}
		lost, park, err := found(c)
		if err != nil {
			return stepSpentOut{}, err
		}
		o.Cause, o.Park = cause+"; "+lost, park
		return o, nil
	})
	return stepSpent[G]{s: s, step: step, r: r}
}

// goesOn wires the Spent state: an autonomous run goes to onward and an
// attended run stops. The entry is always a gap: a later round may still act
// on the step's work, but nothing reads an open entry at the end of the run,
// so only a gap keeps a spent step from ending ready. The edge's own effects
// (declared is their template candidate) come before the entry: when one
// fails, as the step's own edge may just have (a commit, a records write),
// nothing is recorded and the state's Blocked route stops the run for the
// environment.
func (sp stepSpent[G]) goesOn(onward wf.State, label string, effects func(wf.Ctx) []wf.Effect, declared ...wf.Effect) {
	s, r := sp.s, sp.r
	on := s.To(onward, label)
	stop := s.To(r.Stop, sp.step+" could not act and a person is present: stop for the person").Ends(wf.Stopped, endsHuman)
	fault := s.To(r.Stop, sp.step+": "+effectFaultLabel).Ends(endsEnvironment)
	s.Route(func(o stepSpentOut, c wf.Ctx) wf.Edge[G] {
		if o.Fault != "" {
			return fault
		}
		if !o.Proceed {
			return stop
		}
		var effs []wf.Effect
		if effects != nil {
			effs = effects(c)
		}
		for _, id := range o.Park {
			effs = append(effs, sp.park(c, id))
		}
		return on.With(append(effs, gateLedgerEffect(r.at(c), sp.step, fmt.Sprint(c.Count(r.Entries)+1), gateGap, gateSpentOut{Cause: o.Cause}), r.Entries.Inc())...)
	}, on.With(append(append([]wf.Effect{}, declared...), gateLedgerDeclared(r, sp.step, gateGap), r.Entries.Inc())...), stop, fault)
	s.Retry(wf.Attempts(1, s.To(r.Stop, sp.step+" spent: its entry could not be recorded").Ends(endsEnvironment)).
		OnClass(wf.Blocked, s.To(r.Stop, sp.step+" spent and a write on its way on failed (the design ledger, the records or the specs commit): make the run's records dir and the integration worktree writable, then resume").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, s.To(r.Stop, sp.step+" spent: tracker reconciliation unavailable")))
}

// spentRetry is the retry policy of a step with a Spent state: two attempts,
// then the Spent state; a blocked report goes there at once.
func spentRetry[S any](to func(wf.State, string) wf.Edge[S], spent wf.State, failedTwice, blocked string) wf.RetryPolicy[S] {
	return wf.Attempts(2, to(spent, failedTwice)).OnClass(wf.Blocked, to(spent, blocked))
}

// coverageSpent is the Spent state of one step of a coverage round. The round
// is finished as it stands: the design re-reads the tree at the cursor, the
// round's counters rise as a settled round's do (so the next round, if one is
// left, runs under fresh artifact names), and two spent rounds go on to the
// sweep as two settled ones do.
func coverageSpent[G any](d *wf.Def, step, failed string, r gateRoute, auto func(wf.Ctx) bool, cursor wf.State, finished, round wf.Counter, audit ...trackerSpentAudit) wf.State {
	sp := newStepSpentParking[G](d, step, r, auto, failed, func(c wf.Ctx) (string, []string, error) {
		if len(audit) > 0 {
			if err := audit[0].check(c); err != nil {
				return "", nil, err
			}
		}
		return fmt.Sprintf("coverage round %d did not complete, so the requirements were not checked against the task tree in it", c.Count(round)+1), nil, nil
	})
	if len(audit) > 0 {
		sp.s.Observes(audit[0].Observe)
	}
	sp.goesOn(cursor, "coverage round spent, the gap recorded: re-read the tree",
		func(wf.Ctx) []wf.Effect { return []wf.Effect{finished.Inc(), round.Inc()} }, finished.Inc(), round.Inc())
	wf.Measure(sp.s, "2 - coverageFinished: the edge to the cursor raises the counter, and admission sends a tree with two finished coverage rounds to the sweep")
	return sp.s
}
