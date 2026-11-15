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
// to the preceding review's typed findings (wf.Out(review)), its retry route to
// stop, the edge check back into the review, and the tree dump (with the round
// counter rising) on the edge out of the repair.
//
// Does not own: the review, its wf.MaxVisits(3), the repair's wf.MaxVisits(2)
// and the over-cap stops (each caller keeps those, identically: two repairs
// follow reviews 1 and 2, the third review's ISSUES stops unrepaired), the review's
// route into repair, or the decompose state itself.
//
// New behavior goes in the values each caller passes: prompt inputs, the
// REPAIR_MODE text, the dump effect, the review and stop states, the round
// counter, the submission checks. A new design level calls repairState with its own; it never
// hand-wires a repair agent and never passes a level-kind flag. S is the
// repair state's marker type, C the marker type of its edge check.
//
// name is the repair state's own name, which its scratch dir is named by.
//
// dump builds the tree-dump effect for the round the runtime is in; declared is
// the same effect with template binds, the candidate the edge is hashed and
// rendered with.
func repairState[S, C any](d *wf.Def, name string, review, stop wf.State, round wf.Counter, inputs []wf.Input, repairMode, retryLabel, label string,
	dump func(c wf.Ctx) wf.Effect, declared wf.Effect, checks ...wf.Check[designPlan]) *wf.Agent[S, designPlan] {
	repair := wf.NewAgent[S, designPlan](d).Dispatch(wf.ModelTier(wf.TierStrong))
	repair.Spec(tieredPromptFile(stateOf(d, name), SkillPrompt("super-design/decompose-prompt.md"),
		append(append([]wf.Input{}, inputs...), wf.Out(review), wf.Bound("REPAIR_MODE", repairMode))...),
		wf.Retry[S](wf.Const(2), repair.To(stop, retryLabel)).
			OnClass(wf.Blocked, repair.To(stop, "repair blocked: the design stops")), checks...)
	checked := edgeCheck[C](d, review, stop)
	next := repair.To(checked, label)
	repair.Route(func(_ designPlan, c wf.Ctx) wf.Edge[S] {
		return next.With(round.Inc(), dump(c))
	}, next.With(round.Inc(), declared))
	return repair
}
