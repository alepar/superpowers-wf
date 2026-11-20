package superauto

import (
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
func repairState[S any](d *wf.Def, name string, review, spent wf.State, round wf.Counter, inputs []wf.Input, repairMode, retryLabel, label string,
	dump func(o designPlan, c wf.Ctx) []wf.Effect, declared []wf.Effect, checks ...wf.Check[designPlan]) *wf.Agent[S, designPlan] {
	repair := wf.NewAgent[S, designPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	repair.Spec(tieredPromptFile(stateOf(d, name), SkillPrompt("super-design/decompose-prompt.md"),
		append(append([]wf.Input{}, inputs...), wf.Out(review), wf.Bound("REPAIR_MODE", repairMode))...),
		wf.Retry[S](wf.Const(2), repair.To(spent, retryLabel)).
			OnClass(wf.Blocked, repair.To(spent, "repair blocked: route the gate lines by the level's rounds")), checks...)
	next := repair.To(review, label)
	repair.Route(func(o designPlan, c wf.Ctx) wf.Edge[S] {
		return next.With(append([]wf.Effect{round.Inc()}, dump(o, c)...)...)
	}, next.With(append([]wf.Effect{round.Inc()}, declared...)...))
	return repair
}
