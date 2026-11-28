package superauto

import (
	"slices"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// repairState builds a design level's "ISSUES -> writer -> fresh review" step
// and returns the repair agent for the caller to route the review's ISSUES to.
// It is the one builder the root design (PromoRepair) and the local S1 design
// (LocalRepair) share, so the two cannot drift apart again.
//
// Owns: the repair agent on the decompose prompt with its REPAIR_MODE binding
// to the preceding review's typed findings (wf.Out(review)), its retry and
// Blocked routes to spent, the edge back into the review, and the tree dump
// (with the round counter rising) on the edge out of the repair.
//
// Does not own: the review, the visit caps, the depth schedule that routes a
// review's ISSUES to a repair, a step-back or parking (each caller keeps
// those, identically), or the decompose state itself. A level's forced
// step-back is a second repairState with a STEP-BACK REPAIR_MODE sharing the
// round counter.
//
// New behavior goes in the values each caller passes: prompt inputs, the
// REPAIR_MODE text, the dump effect, the review and spent states, the round
// counter, the submission checks. A new design level calls repairState with its own; it never
// hand-wires a repair agent and never passes a level-kind flag. S is the
// repair state's marker type.
//
// name is the repair state's own name, which its scratch dir is named by.
//
// dump builds the round's effects (the tree dump and the ledger entry) for the
// round the runtime is in; declared is the same effects with template binds,
// the candidate the edge is hashed and rendered with.
//
// spent is where a round goes that could not hand back a sound tree (refused
// twice, or blocked): the level's gateSpentState, which returns the gate
// lines to the next fix round or parks them. A repair never stops the design.
func repairState[S any](d *wf.Def, name string, review, spent wf.State, round wf.Counter, inputs []wf.Input, scope designPlanScope, repairMode, retryLabel, label string,
	dump func(o designPlan, c wf.Ctx) []wf.Effect, declared []wf.Effect, checks ...wf.Check[designPlan]) *wf.Agent[S, designPlan] {
	repair := wf.NewAgent[S, designPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	plan := func(o designPlan, parent string) designGraphPlan {
		p := designGraphPlan{Ops: o.Operations, Drop: o.Drop, Parent: parent}
		if len(o.Items) != 0 || len(o.Edges) != 0 {
			p.Unavailable = "promotion repair returned legacy write fields instead of proposed operations: leave items and edges empty and propose operations"
		}
		return p
	}
	scoped := buildScopeGraphWriter[S](d, name, scope.Epic, scope.Graph, scope.Stop, scope.Baseline, func(c wf.Ctx) designGraphPlan {
		return plan(wf.OutputOf(c, repair), scope.Parent(c))
	}, scope.Gate, scope.Require, repair, keptSpent(scope.Keep, spent))
	scope.Keep.add(scoped)
	checks = append(slices.Clone(checks), scopeGraphFormCheck(scope.Graph.Enabled != nil, func(o designPlan, c wf.Ctx) designGraphPlan {
		if !scope.Graph.enabled(c) {
			return designGraphPlan{}
		}
		// The form check needs the parent only to bind a step-back drop.
		parent := ""
		if len(o.Drop) != 0 {
			parent = scope.Parent(c)
		}
		return plan(o, parent)
	}, scope.Require, designPlan{EpicID: "spw-example", Operations: scopeGraphExampleGood}, designPlan{EpicID: "spw-example", Operations: scopeGraphExampleBad}, scopeGraphExampleRefusal)...)
	checks = append(checks, scopeGraphRedirectCheck(scoped, func(o designPlan, c wf.Ctx) designGraphPlan {
		return plan(o, scope.Parent(c))
	}, designPlan{EpicID: "spw-example", Operations: scopeGraphExampleGood}, scopeGraphExampleGood)...)
	repair.Spec(tieredPromptFile(stateOf(d, name), SkillPrompt("super-design/decompose-prompt.md"),
		append(append([]wf.Input{}, inputs...), wf.Out(review), wf.Bound("REPAIR_MODE", repairMode), wf.As("SCOPE_REDIRECT", wf.Out(scoped.Redirect)))...),
		wf.Attempts(2, repair.To(spent, retryLabel)).
			OnClass(wf.Blocked, repair.To(spent, "repair blocked: route the gate lines by the level's rounds")), checks...)
	next := repair.To(review, label)
	grade := repair.To(scoped.Prepare, "scope-grade the exact proposed promotion repair")
	repair.Route(func(o designPlan, c wf.Ctx) wf.Edge[S] {
		if scope.Graph.enabled(c) {
			return grade
		}
		return next.With(append([]wf.Effect{round.Inc()}, dump(o, c)...)...)
	}, grade, next.With(append([]wf.Effect{round.Inc()}, declared...)...))
	verified := scoped.Done.To(review, label)
	scoped.Done.Route(func(_ bool, c wf.Ctx) wf.Edge[ScopeGraphReadBack[S]] {
		o := wf.OutputOf(c, repair)
		o.Drop = nil // the approved drop operations were already applied and re-read
		return verified.With(append([]wf.Effect{round.Inc()}, dump(o, c)...)...)
	}, verified.With(append([]wf.Effect{round.Inc()}, declared...)...))
	return repair
}

type designPlanScope struct {
	Epic     string
	Graph    designGraphScope
	Stop     wf.State
	Baseline func(wf.Ctx) trackerBaseline
	Parent   func(wf.Ctx) string
	Gate     func(gateTree) []gateFinding
	Require  func(wf.Ctx) bool
	// Keep is the spent state's registry (gateRoute.Keep): the writer adds
	// itself, so a failed revision writes what its grade kept (sw-tu03).
	Keep *scopeKeepers
}

func newDesignPlanScope(epic string, scope designGraphScope, stop wf.State, baseline func(wf.Ctx) trackerBaseline,
	parent func(wf.Ctx) string, gate func(gateTree) []gateFinding, require func(wf.Ctx) bool) designPlanScope {
	return designPlanScope{Epic: epic, Graph: scope, Stop: stop, Baseline: baseline, Parent: parent, Gate: gate, Require: require}
}
