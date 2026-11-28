package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// isGraphGate reports whether s is a state built by graphGateState.
func isGraphGate(s wf.StateView) bool {
	return s.Kind == "compute" && slices.ContainsFunc(s.Edges, func(e wf.EdgeView) bool { return e.Label == GraphGateSoundLabel })
}

// gateTarget is to, or the state after the graph gate that stands at to.
func gateTarget(states []wf.StateView, to string) string {
	for _, s := range states {
		if s.Name == to && isGraphGate(s) {
			for _, e := range s.Edges {
				if e.Label == GraphGateSoundLabel {
					return e.To
				}
			}
		}
	}
	return to
}

// edgeKey names an edge: "<def>/<state>: <label>".
func edgeKey(def string, s wf.StateView, e wf.EdgeView) string {
	return def + "/" + s.Name + ": " + e.Label
}

// externals are the effects of e that touch the world (everything but a counter).
func externals(e wf.EdgeView) []string {
	var out []string
	for _, ef := range e.Effects {
		if !strings.HasPrefix(ef, "inc ") {
			out = append(out, ef)
		}
	}
	return out
}

// wantFailureRoutes is every edge of the super-auto tree that carries an
// external effect and is not Optional, with where a failure of that effect
// goes: the source state's Blocked route (its own OnClass(wf.Blocked) or the
// definition's OnFailure default). A failed effect stops the edge (loud-failures
// A1), so the run never believes a failed bd.Close, commit or gh call happened.
// A new effect edge, or a route that moved, fails TestEdgeFailureRoutes until
// this table says so.
var wantFailureRoutes = []string{
	"design-local-s1/LocalBrainstorm: local spec committed: decompose => LocalDecompose | blocked -> LocalAgentBlocked",
	"design-local-s1/LocalBrainstorm: local spec committed: read the tracker baseline => LocalDecomposeBaseline | blocked -> LocalAgentBlocked",
	"design-local-s1/LocalClear: clear completed local marker last => LocalDesignComplete | blocked -> LocalClearTrackerRefused",
	"design-local-s1/LocalDecompose: local tree filed => LocalPromoReview | blocked -> LocalAgentBlocked",
	"design-local-s1/LocalPromoPark: local promotion ISSUES parked after the depth's fix rounds: apply the settled verdicts => LocalPromote | blocked -> LocalDesignStopped",
	"design-local-s1/LocalPromoReview: ISSUES: record the review in the promotion ledger, then the fix round => LocalPromoRoundOpen | blocked -> LocalPromoReviewSpent",
	"design-local-s1/LocalPromoReview: local promotion ISSUES parked after the depth's fix rounds: apply the settled verdicts => LocalPromoPark | blocked -> LocalPromoReviewSpent",
	"design-local-s1/LocalPromoReview: local verdicts complete => LocalPromote | blocked -> LocalPromoReviewSpent",
	"design-local-s1/LocalPromoReviewSpent: local promotion review unavailable: nothing promoted, the gap recorded in the level's ledger => LocalClear | blocked -> LocalDesignStopped",
	"design-local-s1/LocalPromoRoundOpen: ISSUES at the cycle's step-back round: regenerate the decomposition => LocalStepBack | blocked -> LocalDesignStopped",
	"design-local-s1/LocalPromoRoundOpen: ISSUES: repair before fresh review => LocalRepair | blocked -> LocalDesignStopped",
	"design-local-s1/LocalPromote: local promotions applied => LocalPromoteGated | blocked -> LocalPromoteTrackerRefused",
	"design-local-s1/LocalPromoteGateSpent: gate lines returned to the step that can act on them => LocalPromoRoundOpen | blocked -> LocalDesignStopped",
	"design-local-s1/LocalPromoteGateSpent: rounds spent: the design proceeds with the gap recorded in its ledger => LocalClear | blocked -> LocalDesignStopped",
	"design-local-s1/LocalPromoteTrackerSpent: repair spent: write once more on the tree it left => LocalPromote | blocked -> LocalDesignStopped",
	"design-local-s1/LocalPromoteTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => LocalPromoteGated | blocked -> LocalDesignStopped",
	"design-local-s1/LocalRepair: local issues repaired: fresh review => LocalPromoReview | blocked -> LocalRepairSpent",
	"design-local-s1/LocalRepairSpent: gate lines returned to the step that can act on them => LocalPromoRoundOpen | blocked -> LocalDesignStopped",
	"design-local-s1/LocalRepairSpent: rounds spent: the design proceeds with the gap recorded in its ledger => LocalPromoPark | blocked -> LocalDesignStopped",
	"design-local-s1/LocalStepBack: local step-back: fresh review => LocalPromoReview | blocked -> LocalRepairSpent",
	"design-local-s1/ScopeGraphApply[LocalPromoteGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LocalPromoteGateRepair] | blocked -> ScopeGraphHeld[LocalPromoteGateRepair]",
	"design-local-s1/ScopeGraphApply[LocalPromoteTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LocalPromoteTrackerRepair] | blocked -> ScopeGraphHeld[LocalPromoteTrackerRepair]",
	"design-local-s1/ScopeGraphApply[LocalRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LocalRepair] | blocked -> ScopeGraphHeld[LocalRepair]",
	"design-local-s1/ScopeGraphApply[LocalStepBack]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LocalStepBack] | blocked -> ScopeGraphHeld[LocalStepBack]",
	"design-local-s1/ScopeGraphHeld[LocalPromoteGateRepair]: approved tracker writes stopped: name what was written => LocalDesignStopped | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeGraphHeld[LocalPromoteTrackerRepair]: approved tracker writes stopped: name what was written => LocalDesignStopped | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeGraphHeld[LocalRepair]: approved tracker writes stopped: name what was written => LocalDesignStopped | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeGraphHeld[LocalStepBack]: approved tracker writes stopped: name what was written => LocalDesignStopped | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeGraphReadBack[LocalRepair]: local issues repaired: fresh review => LocalPromoReview | blocked -> ScopeGraphHeld[LocalRepair]",
	"design-local-s1/ScopeGraphReadBack[LocalStepBack]: local step-back: fresh review => LocalPromoReview | blocked -> ScopeGraphHeld[LocalStepBack]",
	"design-local-s1/ScopeKeptReadBack[LocalPromoteGateSpent]: gate lines returned to the step that can act on them => LocalPromoRoundOpen | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeKeptReadBack[LocalPromoteGateSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => LocalClear | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeKeptReadBack[LocalPromoteTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => LocalPromoteGated | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeKeptReadBack[LocalRepairSpent]: gate lines returned to the step that can act on them => LocalPromoRoundOpen | blocked -> LocalDesignStopped",
	"design-local-s1/ScopeKeptReadBack[LocalRepairSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => LocalPromoPark | blocked -> LocalDesignStopped",
	"finish/CoordinatorCheck: coordinator recorded: hand off => HandOff | blocked -> StallStatus",
	"finish/HandOffCheck: coordinator recorded: hand off => HandOff | blocked -> Menu",
	"finish/LedgerCheck: no open work: onward => LedgerOnwardGated | blocked -> StallStatus",
	"finish/LedgerCheck: undecided escalations: FindingDecision => LedgerDecisionGated | blocked -> StallStatus",
	"finish/LedgerDecide: decided: onward => LedgerOnwardGated | blocked -> StallStatus",
	"finish/LedgerDecide: decided: undecided entries: ask again => LedgerDecisionGated | blocked -> StallStatus",
	"finish/LedgerKeep: kept: onward => LedgerOnwardGated | blocked -> StallStatus",
	"finish/Merge: merged => CleanupStop | blocked -> FinishStalled",
	"finish/OpenPR: pr-opened => Disposition | blocked -> FinishStalled",
	"finish/RootAcceptance: close-root => ClearMarker | blocked -> FinishStalled",
	"finish/VerifyRecorded: suite-failed: on to the menu, reported => LedgerCheck | blocked -> HandOffCheck",
	"finish/VerifyTests: suite failed to run twice: not verified, on to the menu => LedgerCheck | blocked -> StallStatus",
	"redesign-cycle/AmendClaims: claims recorded => BeadsFiled | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendConflictSettled: no positive receipt for the committed conflict amendment => RedesignUnfiled | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendConflictSettled: the conflict amendment is verified: file and wire its work => BeadsFiled | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendCoverageProposed: ask a person about proposed coverage changes => AmendCoverageApproval | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendItems: work items written => Started | blocked -> AmendGiveUp",
	"redesign-cycle/AmendRejectedAttempt: rejected fix attempt recorded => AmendGiveUp | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendScopeFileApply: file approved amendment work => BeadsWire | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendScopeFileRedirect: filing partition still unusable after its return: proceed with the candidate, the grader's asks recorded open => BeadsFiled | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendScopePublished: approved frozen amendment published => SpecsCommitted | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendScopeWireApply: write approved amendment wiring => RedesignGated | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendScopeWireApply: write approved conflict amendment wiring => AmendConflictWired | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendVerificationItems: landed amend fixes: focused verification => AmendVerifyFixes | blocked -> RedesignUnfiled",
	"redesign-cycle/AmendVerificationSettled: focused receipts recorded: settle the batch => LedgerCheck | blocked -> RedesignUnfiled",
	"redesign-cycle/BeadsFiled: beads filed => BeadsWire | blocked -> BeadsFiledTrackerRefused",
	"redesign-cycle/BeadsFiled: no work items => AmendDelta | blocked -> BeadsFiledTrackerRefused",
	"redesign-cycle/BeadsFiledTrackerSpent: repair spent: write once more on the tree it left => BeadsFiled | blocked -> RedesignUnfiled",
	"redesign-cycle/BeadsFiledTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => AmendDelta | blocked -> RedesignUnfiled",
	"redesign-cycle/BeadsWire: beads blocked on the items they consume => RedesignGated | blocked -> BeadsWireTrackerRefused",
	"redesign-cycle/BeadsWireTrackerSpent: repair spent: write once more on the tree it left => BeadsWire | blocked -> RedesignUnfiled",
	"redesign-cycle/BeadsWireTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => RedesignGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerCheck: fix budget spent: keep, park and file the open findings => LedgerSpentKeep | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerCheck: no open work: onward => LedgerOnwardGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerCheck: route-back: the fixer => LedgerFixerGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerCheck: undecided escalations: FindingDecision => LedgerDecisionGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerDecide: decided: onward => LedgerOnwardGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerDecide: decided: route-back: the fixer => LedgerFixerGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerDecide: decided: undecided entries: ask again => LedgerDecisionGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerKeep: kept: onward => LedgerOnwardGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerKeep: kept: route-back: the fixer => LedgerFixerGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerSpentKeep: spent kept: onward => LedgerOnwardGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerSpentKeep: spent kept: route-back: the fixer => LedgerFixerGated | blocked -> RedesignUnfiled",
	"redesign-cycle/LedgerSpentKeep: spent kept: undecided entries: ask again => LedgerDecisionGated | blocked -> RedesignUnfiled",
	"redesign-cycle/RedesignGateSpent: rounds spent: the design proceeds with the gap recorded in its ledger => AmendDelta | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeGraphApply[BeadsFiledTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[BeadsFiledTrackerRepair] | blocked -> ScopeGraphHeld[BeadsFiledTrackerRepair]",
	"redesign-cycle/ScopeGraphApply[BeadsWireTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[BeadsWireTrackerRepair] | blocked -> ScopeGraphHeld[BeadsWireTrackerRepair]",
	"redesign-cycle/ScopeGraphApply[LedgerDecisionGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LedgerDecisionGateRepair] | blocked -> ScopeGraphHeld[LedgerDecisionGateRepair]",
	"redesign-cycle/ScopeGraphApply[LedgerFixerGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LedgerFixerGateRepair] | blocked -> ScopeGraphHeld[LedgerFixerGateRepair]",
	"redesign-cycle/ScopeGraphApply[LedgerOnwardGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LedgerOnwardGateRepair] | blocked -> ScopeGraphHeld[LedgerOnwardGateRepair]",
	"redesign-cycle/ScopeGraphApply[RedesignGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[RedesignGateRepair] | blocked -> ScopeGraphHeld[RedesignGateRepair]",
	"redesign-cycle/ScopeGraphHeld[BeadsFiledTrackerRepair]: approved tracker writes stopped: name what was written => RedesignUnfiled | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeGraphHeld[BeadsWireTrackerRepair]: approved tracker writes stopped: name what was written => RedesignUnfiled | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeGraphHeld[LedgerDecisionGateRepair]: approved tracker writes stopped: name what was written => RedesignUnfiled | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeGraphHeld[LedgerFixerGateRepair]: approved tracker writes stopped: name what was written => RedesignUnfiled | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeGraphHeld[LedgerOnwardGateRepair]: approved tracker writes stopped: name what was written => RedesignUnfiled | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeGraphHeld[RedesignGateRepair]: approved tracker writes stopped: name what was written => RedesignUnfiled | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeKeptReadBack[BeadsFiledTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => AmendDelta | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeKeptReadBack[BeadsWireTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => RedesignGated | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeKeptReadBack[RedesignGateSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => AmendDelta | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeKeptReadBack[gateSpentOf[LedgerDecisionGated]]: rounds spent: the design proceeds with the gap recorded in its ledger => FindingDecision | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeKeptReadBack[gateSpentOf[LedgerFixerGated]]: rounds spent: the design proceeds with the gap recorded in its ledger => AmendRouteBack | blocked -> RedesignUnfiled",
	"redesign-cycle/ScopeKeptReadBack[gateSpentOf[LedgerOnwardGated]]: rounds spent: the design proceeds with the gap recorded in its ledger => RedesignApplied | blocked -> RedesignUnfiled",
	"redesign-cycle/gateSpentOf[LedgerDecisionGated]: rounds spent: the design proceeds with the gap recorded in its ledger => FindingDecision | blocked -> RedesignUnfiled",
	"redesign-cycle/gateSpentOf[LedgerFixerGated]: rounds spent: the design proceeds with the gap recorded in its ledger => AmendRouteBack | blocked -> RedesignUnfiled",
	"redesign-cycle/gateSpentOf[LedgerOnwardGated]: rounds spent: the design proceeds with the gap recorded in its ledger => RedesignApplied | blocked -> RedesignUnfiled",
	"scope-grade/scopeGradeCollect: scope hand-back => ScopeGradeStop | blocked -> ScopeGradeStop",
	"scope-grade/scopeGradeCollect: scope plan approved => ScopeGradeProceed | blocked -> ScopeGradeStop",
	"scope-grade/scopeGradeCollect: scope replacement approved => ScopeGradeRedirect | blocked -> ScopeGradeStop",
	"super-code/ConflictFinishDependenciesChecked: graph gate: tree sound => CloseReady | blocked -> RequirementConflictSnapshot",
	"super-code/ConflictTasksRewired: graph gate: tree sound => ConflictFinishDependenciesChecked | blocked -> RequirementConflictSnapshot",
	"super-code/FinalRev: review returned => FinalRevLedger | blocked -> BlockedSnapshot",
	"super-code/FinalRevLedger: review findings merged => ReviewShape | blocked -> BlockedSnapshot",
	"super-code/FinishBuild: integration tip builds: the design's smoke command => FinishSmokeGate | blocked -> Finish",
	"super-code/FinishBuild: integration tip does not build: a fix bead, back to the round => ExternalRepair | blocked -> Finish",
	"super-code/FinishBuild: integration tip still does not build after its fix rounds: Finish, not ready => Finish | blocked -> Finish",
	"super-code/FinishBuildGate: build producer evidence incomplete: check smoke => FinishSmokeGate | blocked -> BlockedSnapshot",
	"super-code/FinishSmoke: no smoke command: Finish => Finish | blocked -> Finish",
	"super-code/FinishSmoke: the smoke command fails: a fix bead, back to the round => ExternalRepair | blocked -> Finish",
	"super-code/FinishSmoke: the smoke command passes on the integration tip: Finish => Finish | blocked -> Finish",
	"super-code/FinishSmoke: the smoke command still fails after its fix rounds: Finish, not ready => Finish | blocked -> Finish",
	"super-code/FinishSmoke: the smoke command was not checked: Finish, not ready => Finish | blocked -> Finish",
	"super-code/FinishSmokeGate: smoke producer evidence incomplete: Finish, not ready => Finish | blocked -> BlockedSnapshot",
	"super-code/ParkTasks: the rest parked: carry on to Finish => FinishBuildGate | blocked -> BlockedSnapshot",
	"super-code/PinRequirementConflict: one scoped conflict amendment => AmendRequirementConflict | blocked -> RequirementConflictSnapshot",
	"super-code/RecordRequirementConflictDirection: person requested direction with acceptance open => RequirementConflictSnapshot | blocked -> RequirementConflictSnapshot",
	"super-code/RederiveConflictTasks: revised affected briefs accepted => ConflictTasksRewired | blocked -> RequirementConflictSnapshot",
	"super-code/RefixPlan: a blocked fix bead with no dependents: closed unlanded, its finding back to the fix loop => ExternalRepair | blocked -> BlockedSnapshot",
	"super-code/RefixPlan: a blocked task has open dependents: back to the fix loop, nothing parked => ExternalRepair | blocked -> BlockedSnapshot",
	"super-code/ResolveRequirementConflict: requirement conflict needs a person decision => RequirementConflictDecision | blocked -> RequirementConflictSnapshot",
	"super-code/ReviewShape: reviewed => DrainedSnapshot | blocked -> BlockedSnapshot",
	"super-code/RoundSuite: round suite red => RoundSuiteRed | blocked -> ExternalRepair",
	"super-code/RoundSuiteRed: fix bead filed => ExternalRepair | blocked -> RoundSuiteTrackerRefused",
	"super-code/StandaloneSuite: retain standalone suite receipt => StandaloneReviewSource | blocked -> BlockedSnapshot",
	"super-code/StandaloneSuite: retain unsuccessful standalone suite receipt => StandaloneReviewSource | blocked -> BlockedSnapshot",
	"super-design/AmendUnfiledState: specs committed, tasks filed but the cycle did not finish: stop, the hand-back names them (resume replays specs-committed) => DesignStopped | blocked -> DesignStopped",
	"super-design/ApplyPromo: promotions applied => PromoGated | blocked -> ApplyPromoTrackerRefused",
	"super-design/ApplyPromoTrackerSpent: repair spent: write once more on the tree it left => ApplyPromo | blocked -> DesignStopped",
	"super-design/ApplyPromoTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => PromoGated | blocked -> DesignStopped",
	"super-design/ConflictStepBack: conflict step-back written => ConflictStepCheck | blocked -> ConflictStepBackBlocked",
	"super-design/CoverageApplyDecision: apply answer recorded => CoverageDispositionBaseline | blocked -> DesignStopped",
	"super-design/CoverageApplySpent: coverage round spent, the gap recorded: re-read the tree => DescendCursor | blocked -> DesignStopped",
	"super-design/CoverageCanonSpent: coverage round spent, the gap recorded: re-read the tree => DescendCursor | blocked -> DesignStopped",
	"super-design/CoverageDispositionSpent: disposition unavailable, the gap recorded: next request => CoverageScope | blocked -> DesignStopped",
	"super-design/CoverageParkDecision: park answer recorded => CoverageDispositionBaseline | blocked -> DesignStopped",
	"super-design/CoverageRetainDecision: retain answer recorded => CoverageDispositionBaseline | blocked -> DesignStopped",
	"super-design/CoverageReview2Spent: coverage round spent, the gap recorded: re-read the tree => DescendCursor | blocked -> DesignStopped",
	"super-design/CoverageReviewSpent: coverage round spent, the gap recorded: re-read the tree => DescendCursor | blocked -> DesignStopped",
	"super-design/CoverageScriptSpent: coverage round spent, the gap recorded: re-read the tree => DescendCursor | blocked -> DesignStopped",
	"super-design/CoverageSettled: coverage settled => Sweep | blocked -> DesignStopped",
	"super-design/CoverageSettled: round 1 changed the tree: descend before round 2 => DescendCursor | blocked -> DesignStopped",
	"super-design/CoverageSettled: round 2 changed the tree: descend without round 3 => DescendCursor | blocked -> DesignStopped",
	"super-design/CoverageStopDecision: stop answer recorded => CoverageDispositionBaseline | blocked -> DesignStopped",
	"super-design/CoverageUnion: two reviews unioned (a degraded round is advisory) => CoverageTally | blocked -> CoverageUnionSpent",
	"super-design/CoverageUnionSpent: coverage round spent, the gap recorded: re-read the tree => DescendCursor | blocked -> DesignStopped",
	"super-design/CursorGateSpent: rounds spent: the design proceeds with the gap recorded in its ledger => DescendCursor | blocked -> DesignStopped",
	"super-design/CursorRepair: cursor task corrected: check tree => CursorRepairGated | blocked -> CursorTrackerRefused",
	"super-design/CursorSetAside: selected bead excluded from this run's descent in the run's records: retry descent => DescendCursor | blocked -> DesignStopped",
	"super-design/CursorSizeDefault: default size written, marked undeclared, and recorded as a gap: check tree => CursorRepairGated | blocked -> DesignStopped",
	"super-design/CursorSizeRepair: selected task sized: check tree => CursorRepairGated | blocked -> CursorSizeDefault",
	"super-design/CursorTrackerSpent: repair spent: write once more on the tree it left => DescendCursor | blocked -> DesignStopped",
	"super-design/CursorTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => CursorSetAside | blocked -> DesignStopped",
	"super-design/Decompose: tree filed => PromoReview | blocked -> DesignBaselineStopped",
	"super-design/DescendSpent: local design unfinished: the level is excluded from this run's descent, its filed children parked, the gap recorded => DescendCursor | blocked -> DesignStopped",
	"super-design/DesignFixClaims: fixed: re-roast => DesignRoast | blocked -> DesignStopped",
	"super-design/DesignFixItems: work items written => FixPropose | blocked -> DesignStopped",
	"super-design/DesignFixSpecCommit: approved design fixes committed: record the claims => DesignFixClaims | blocked -> DesignStopped",
	"super-design/Fix: fixed: record the claims => DesignFixClaims | blocked -> FixSpent",
	"super-design/FixConflicts: conflicts: an early step-back (the cycle's) => ConflictStepBack | blocked -> DesignStopped",
	"super-design/FixCrossCheck: cross-check blocked: unavailable, apply the plan => DesignFixBaseline | blocked -> DesignFixBaseline",
	"super-design/FixCrossCheck: cross-check failed twice: unavailable, apply the plan => DesignFixBaseline | blocked -> DesignFixBaseline",
	"super-design/FixImpasse: impasse: conflicting fixes escalated, the rest applies => DesignFixBaseline | blocked -> DesignStopped",
	"super-design/FixPropose: plan written: cross-check it => FixCrossCheck | blocked -> FixProposeSpent",
	"super-design/FixProposeSpent: fix round spent without a plan: re-roast => DesignRoast | blocked -> DesignStopped",
	"super-design/FixSpent: fix round spent without a hand-back: commit what it left, re-roast => DesignRoast | blocked -> DesignStopped",
	"super-design/GraphPassApply: graph pass recorded => GraphPassGated | blocked -> GraphPassTrackerRefused",
	"super-design/GraphPassGateSpent: rounds spent: the design proceeds with the gap recorded in its ledger => DesignReadyState | blocked -> DesignStopped",
	"super-design/GraphPassTrackerSpent: repair spent: write once more on the tree it left => GraphPassApply | blocked -> DesignStopped",
	"super-design/GraphPassTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => GraphPassGated | blocked -> DesignStopped",
	"super-design/KeyAbs: retired key abstractions: decompose => Decompose | blocked -> DesignStopped",
	"super-design/KeyAbs: retired key abstractions: read the existing root => DecomposeBaseline | blocked -> DesignStopped",
	"super-design/LedgerCheck: fix budget spent: keep, park and file the open findings => LedgerSpentKeep | blocked -> DesignStopped",
	"super-design/LedgerCheck: no open work: onward => LedgerOnwardGated | blocked -> DesignStopped",
	"super-design/LedgerCheck: route-back: the fixer => LedgerFixerGated | blocked -> DesignStopped",
	"super-design/LedgerCheck: undecided escalations: FindingDecision => LedgerDecisionGated | blocked -> DesignStopped",
	"super-design/LedgerDecide: decided: onward => LedgerOnwardGated | blocked -> DesignStopped",
	"super-design/LedgerDecide: decided: route-back: the fixer => LedgerFixerGated | blocked -> DesignStopped",
	"super-design/LedgerDecide: decided: undecided entries: ask again => LedgerDecisionGated | blocked -> DesignStopped",
	"super-design/LedgerKeep: kept: onward => LedgerOnwardGated | blocked -> DesignStopped",
	"super-design/LedgerKeep: kept: route-back: the fixer => LedgerFixerGated | blocked -> DesignStopped",
	"super-design/LedgerSpentKeep: spent kept: onward => LedgerOnwardGated | blocked -> DesignStopped",
	"super-design/LedgerSpentKeep: spent kept: route-back: the fixer => LedgerFixerGated | blocked -> DesignStopped",
	"super-design/LedgerSpentKeep: spent kept: undecided entries: ask again => LedgerDecisionGated | blocked -> DesignStopped",
	"super-design/PrepareBaselineSource: frozen launch source prepared => RootBrainstorm | blocked -> DesignBaselineStopped",
	"super-design/PromoGateSpent: gate lines returned to the step that can act on them => PromoRoundOpen | blocked -> DesignStopped",
	"super-design/PromoGateSpent: rounds spent: the design proceeds with the gap recorded in its ledger => TopSplit | blocked -> DesignStopped",
	"super-design/PromoRepair: promotion issues repaired: fresh review => PromoReview | blocked -> PromoRepairSpent",
	"super-design/PromoRepairSpent: gate lines returned to the step that can act on them => PromoRoundOpen | blocked -> DesignStopped",
	"super-design/PromoRepairSpent: rounds spent: the design proceeds with the gap recorded in its ledger => PromoStopWrite | blocked -> DesignStopped",
	"super-design/PromoReview: ISSUES: record the review in the promotion ledger, then the fix round => PromoRoundOpen | blocked -> PromoReviewSpent",
	"super-design/PromoReview: promotion ISSUES parked after the depth's fix rounds: apply the settled verdicts => PromoStopWrite | blocked -> PromoReviewSpent",
	"super-design/PromoReview: verdicts settled => ApplyPromo | blocked -> PromoReviewSpent",
	"super-design/PromoReviewSpent: promotion review unavailable: nothing promoted, the gap recorded in the design ledger => TopSplit | blocked -> DesignStopped",
	"super-design/PromoRoundOpen: ISSUES at the cycle's step-back round: regenerate the decomposition => PromoStepBack | blocked -> DesignStopped",
	"super-design/PromoRoundOpen: ISSUES: repair before fresh review => PromoRepair | blocked -> DesignStopped",
	"super-design/PromoStepBack: promotion step-back: fresh review => PromoReview | blocked -> PromoRepairSpent",
	"super-design/PromoStopWrite: promotion ISSUES parked after the depth's fix rounds: apply the settled verdicts => ApplyPromo | blocked -> DesignStopped",
	"super-design/RootBrainstorm: checked spec committed: freeze it and file the root => VerifyBaselineDelivery | blocked -> DesignBaselineStopped",
	"super-design/RootBrainstorm: spec committed: decompose => Decompose | blocked -> DesignBaselineStopped",
	"super-design/RootBrainstorm: spec committed: read the existing root => DecomposeBaseline | blocked -> DesignBaselineStopped",
	"super-design/ScopeAdmission: scope budget exceeded, autonomous: freeze recorded without asking => ScopeFrozen | blocked -> DesignStopped",
	"super-design/ScopeBriefClose: brief gates of briefed kept beads closed: check the tree => ScopeSizeGated | blocked -> DesignStopped",
	"super-design/ScopeBriefPark: unbriefable kept findings parked: check the tree => ScopeSizeGated | blocked -> DesignStopped",
	"super-design/ScopeExtended: extension recorded: re-read tree => DescendCursor | blocked -> DesignStopped",
	"super-design/ScopeExtension: person froze decomposition: continue with current tree => ScopeFrozen | blocked -> DesignStopped",
	"super-design/ScopeExtension: person stopped scope expansion => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeFreezeChecked: freeze read back: continue coverage => CoverageRound | blocked -> DesignStopped",
	"super-design/ScopeFreezeChecked: frozen final scope: recheck current tree => DescendCursor | blocked -> DesignStopped",
	"super-design/ScopeFrozen: pending childless promotions frozen: read the tree back => ScopeFreezeChecked | blocked -> DesignStopped",
	"super-design/ScopeGraphApply[ApplyPromoTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[ApplyPromoTrackerRepair] | blocked -> ScopeGraphHeld[ApplyPromoTrackerRepair]",
	"super-design/ScopeGraphApply[CoverageApply]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[CoverageApply] | blocked -> ScopeGraphHeld[CoverageApply]",
	"super-design/ScopeGraphApply[CoverageDisposition]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[CoverageDisposition] | blocked -> ScopeGraphHeld[CoverageDisposition]",
	"super-design/ScopeGraphApply[CursorGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[CursorGateRepair] | blocked -> ScopeGraphHeld[CursorGateRepair]",
	"super-design/ScopeGraphApply[CursorTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[CursorTrackerRepair] | blocked -> ScopeGraphHeld[CursorTrackerRepair]",
	"super-design/ScopeGraphApply[Fix]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[Fix] | blocked -> ScopeGraphHeld[Fix]",
	"super-design/ScopeGraphApply[GraphPassApply]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[GraphPassApply] | blocked -> ScopeGraphHeld[GraphPassApply]",
	"super-design/ScopeGraphApply[GraphPassGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[GraphPassGateRepair] | blocked -> ScopeGraphHeld[GraphPassGateRepair]",
	"super-design/ScopeGraphApply[GraphPassTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[GraphPassTrackerRepair] | blocked -> ScopeGraphHeld[GraphPassTrackerRepair]",
	"super-design/ScopeGraphApply[LedgerDecisionGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LedgerDecisionGateRepair] | blocked -> ScopeGraphHeld[LedgerDecisionGateRepair]",
	"super-design/ScopeGraphApply[LedgerFixerGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LedgerFixerGateRepair] | blocked -> ScopeGraphHeld[LedgerFixerGateRepair]",
	"super-design/ScopeGraphApply[LedgerOnwardGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[LedgerOnwardGateRepair] | blocked -> ScopeGraphHeld[LedgerOnwardGateRepair]",
	"super-design/ScopeGraphApply[PromoGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[PromoGateRepair] | blocked -> ScopeGraphHeld[PromoGateRepair]",
	"super-design/ScopeGraphApply[PromoRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[PromoRepair] | blocked -> ScopeGraphHeld[PromoRepair]",
	"super-design/ScopeGraphApply[PromoStepBack]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[PromoStepBack] | blocked -> ScopeGraphHeld[PromoStepBack]",
	"super-design/ScopeGraphApply[ScopeSizeGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[ScopeSizeGateRepair] | blocked -> ScopeGraphHeld[ScopeSizeGateRepair]",
	"super-design/ScopeGraphApply[SweepGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[SweepGateRepair] | blocked -> ScopeGraphHeld[SweepGateRepair]",
	"super-design/ScopeGraphApply[SweepTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[SweepTrackerRepair] | blocked -> ScopeGraphHeld[SweepTrackerRepair]",
	"super-design/ScopeGraphApply[SweepWireTrackerRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[SweepWireTrackerRepair] | blocked -> ScopeGraphHeld[SweepWireTrackerRepair]",
	"super-design/ScopeGraphHeld[ApplyPromoTrackerRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[CoverageApply]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[CoverageDisposition]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[CursorGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[CursorTrackerRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[Fix]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[GraphPassApply]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[GraphPassGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[GraphPassTrackerRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[LedgerDecisionGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[LedgerFixerGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[LedgerOnwardGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[PromoGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[PromoRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[PromoStepBack]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[ScopeSizeGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[SweepGateRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[SweepTrackerRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphHeld[SweepWireTrackerRepair]: approved tracker writes stopped: name what was written => DesignStopped | blocked -> DesignStopped",
	"super-design/ScopeGraphReadBack[CoverageApply]: approved coverage operations verified: process scope requests => CoverageScope | blocked -> ScopeGraphHeld[CoverageApply]",
	"super-design/ScopeGraphReadBack[CoverageDisposition]: approved disposition operations verified: next request => CoverageScope | blocked -> ScopeGraphHeld[CoverageDisposition]",
	"super-design/ScopeGraphReadBack[CoverageDisposition]: human scope amendment required: scoped disposition recorded => DesignStopped | blocked -> ScopeGraphHeld[CoverageDisposition]",
	"super-design/ScopeGraphReadBack[PromoRepair]: promotion issues repaired: fresh review => PromoReview | blocked -> ScopeGraphHeld[PromoRepair]",
	"super-design/ScopeGraphReadBack[PromoStepBack]: promotion step-back: fresh review => PromoReview | blocked -> ScopeGraphHeld[PromoStepBack]",
	"super-design/ScopeKeptReadBack[ApplyPromoTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => PromoGated | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[CursorGateSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => DescendCursor | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[CursorTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => CursorSetAside | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[GraphPassGateSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => DesignReadyState | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[GraphPassTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => GraphPassGated | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[PromoGateSpent]: gate lines returned to the step that can act on them => PromoRoundOpen | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[PromoGateSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => TopSplit | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[PromoRepairSpent]: gate lines returned to the step that can act on them => PromoRoundOpen | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[PromoRepairSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => PromoStopWrite | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[ScopeSizeGateSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => ScopeAdmission | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[SweepGateSpent]: rounds spent: the design proceeds with the gap recorded in its ledger => RoastOffer | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[SweepTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => RoastOffer | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[SweepWireTrackerSpent]: tracker still refuses: the write is skipped, the gap recorded in the design ledger => SweepGated | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[gateSpentOf[LedgerDecisionGated]]: rounds spent: the design proceeds with the gap recorded in its ledger => FindingDecision | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[gateSpentOf[LedgerFixerGated]]: rounds spent: the design proceeds with the gap recorded in its ledger => FixPropose | blocked -> DesignStopped",
	"super-design/ScopeKeptReadBack[gateSpentOf[LedgerOnwardGated]]: rounds spent: the design proceeds with the gap recorded in its ledger => GraphPass | blocked -> DesignStopped",
	"super-design/ScopeMeasured: scope checkpoint ready: explain extension => ScopeReason | blocked -> DesignStopped",
	"super-design/ScopeReason: person decides scope => ScopeExtension | blocked -> DesignStopped",
	"super-design/ScopeRepairFailed: size repair failed on kept briefs only: check the tree => ScopeSizeGated | blocked -> DesignStopped",
	"super-design/ScopeRepairFailed: size repair failed with sizes missing: write the default size => ScopeSizeDefault | blocked -> DesignStopped",
	"super-design/ScopeSizeDefault: default sizes written, marked undeclared, and recorded as a gap: check the tree => ScopeSizeGated | blocked -> DesignStopped",
	"super-design/ScopeSizeGateSpent: rounds spent: the design proceeds with the gap recorded in its ledger => ScopeAdmission | blocked -> DesignStopped",
	"super-design/ScopeSizeRepair: leaf sizes declared: check the tree => ScopeSizeGated | blocked -> ScopeRepairFailed",
	"super-design/ScopeStart: initial scope limits recorded => DescendCursor | blocked -> DesignStopped",
	"super-design/ScopeUsage: scope usage captured => ScopeMeasured | blocked -> ScopeMeasured",
	"super-design/Step1File: step-back written => StepCheck | blocked -> StepBranch",
	"super-design/Step1Spent: step-back unavailable: branch decides (local without a record) => StepBranch | blocked -> DesignStopped",
	"super-design/StepKeys: report keys written => StepLedger | blocked -> DesignStopped",
	"super-design/StepKeysSpent: roast round unreadable or degraded, the gap recorded: the roast exit => RoastExitRound | blocked -> DesignStopped",
	"super-design/Sweep: sweep bead ensured => SweepWire | blocked -> SweepTrackerRefused",
	"super-design/SweepGateSpent: rounds spent: the design proceeds with the gap recorded in its ledger => RoastOffer | blocked -> DesignStopped",
	"super-design/SweepTrackerSpent: repair spent: write once more on the tree it left => Sweep | blocked -> DesignStopped",
	"super-design/SweepTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => RoastOffer | blocked -> DesignStopped",
	"super-design/SweepWire: sweep blocked on every leaf => SweepGated | blocked -> SweepWireTrackerRefused",
	"super-design/SweepWireTrackerSpent: repair spent: write once more on the tree it left => SweepWire | blocked -> DesignStopped",
	"super-design/SweepWireTrackerSpent: tracker still refuses: the write is skipped, the gap recorded in the design ledger => SweepGated | blocked -> DesignStopped",
	"super-design/gateSpentOf[LedgerDecisionGated]: rounds spent: the design proceeds with the gap recorded in its ledger => FindingDecision | blocked -> DesignStopped",
	"super-design/gateSpentOf[LedgerFixerGated]: rounds spent: the design proceeds with the gap recorded in its ledger => FixPropose | blocked -> DesignStopped",
	"super-design/gateSpentOf[LedgerOnwardGated]: rounds spent: the design proceeds with the gap recorded in its ledger => GraphPass | blocked -> DesignStopped",
	"super-roast/RoastLedgerMerge: ledger merged => RoastVerdictRoute | blocked -> RoastDegraded",
	"super-roast/RoastRunFacts: prompt facts read => RoastTriage | blocked -> RoastDegraded",
	"superauto/CodeAfterFix: collection call never repaired after checking landed fixes => StopHard | blocked -> StopRestart",
	"superauto/CodeAfterFix: collection gap retained after fix verification => LedgerCheck | blocked -> StopRestart",
	"superauto/CodeAfterFix: finish the current fix batch => LedgerCheck | blocked -> StopRestart",
	"superauto/CodeAfterFix: qualifying fix landed: roast round => CodeRoastCycle | blocked -> StopRestart",
	"superauto/CodeAfterFix: re-entry did not drain: finish the current fix batch => LedgerCheck | blocked -> StopRestart",
	"superauto/CodeAfterFix: verify only the landed Blocking fixes => CodeVerifyBlockingFixes | blocked -> StopRestart",
	"superauto/CodeConflictStepBack: conflict step-back written => CodeConflictStepCheck | blocked -> CodeFixImpasse",
	"superauto/CodeDisputesSettled: dispute decisions recorded => LedgerCheck | blocked -> StopRestart",
	"superauto/CodeFixConflicts: conflicts: an early step-back (the cycle's) => CodeConflictStepBack | blocked -> CodeFixImpasse",
	"superauto/CodeFixImpasse: impasse: conflicting fixes escalated, the rest applies => FileFixBeads | blocked -> StopRestart",
	"superauto/CodeFixPropose: plan written: cross-check it => CodeFixCrossCheck | blocked -> CodeFixUnavailable",
	"superauto/CodeFixUnavailable: apply the plan unchecked => FileFixBeads | blocked -> StopRestart",
	"superauto/CodeFixUnavailable: file the items unplanned => FileFixBeads | blocked -> StopRestart",
	"superauto/CodeFixUnavailable: retain unanswered fixer disputes => LedgerCheck | blocked -> StopRestart",
	"superauto/CodeFixWorkItems: work items written: plan the fixes => CodeFixPropose | blocked -> CodeFixUnavailable",
	"superauto/CodeKeptBrief: kept briefs and limitations written: check the tracker => CodeKeptChecked | blocked -> CodeKeptFailed",
	"superauto/CodeKeptChecked: brief gate changes written: re-admit => CodeKeptAdmission | blocked -> StopRestart",
	"superauto/CodeKeptFailed: unbriefed kept findings recorded and parked: check the tracker => CodeKeptChecked | blocked -> StopRestart",
	"superauto/FinalSHAGate: base unmoved => SweepPrepare | blocked -> ReportStalled",
	"superauto/FixWire: fix beads wired to the sweep => FixGated | blocked -> ScopeFixHold",
	"superauto/LedgerCheck: autonomous fixer disputes: propose and cross-check => CodeRouteBack | blocked -> StopRestart",
	"superauto/LedgerCheck: fix budget spent: keep, park and file the open findings => LedgerSpentKeep | blocked -> StopRestart",
	"superauto/LedgerCheck: no open work: onward => LedgerOnwardGated | blocked -> StopRestart",
	"superauto/LedgerCheck: route-back: the fixer => LedgerFixerGated | blocked -> StopRestart",
	"superauto/LedgerCheck: undecided escalations: FindingDecision => LedgerDecisionGated | blocked -> StopRestart",
	"superauto/LedgerDecide: decided: onward => LedgerOnwardGated | blocked -> StopRestart",
	"superauto/LedgerDecide: decided: route-back: the fixer => LedgerFixerGated | blocked -> StopRestart",
	"superauto/LedgerDecide: decided: undecided entries: ask again => LedgerDecisionGated | blocked -> StopRestart",
	"superauto/LedgerKeep: kept: onward => LedgerOnwardGated | blocked -> StopRestart",
	"superauto/LedgerKeep: kept: route-back: the fixer => LedgerFixerGated | blocked -> StopRestart",
	"superauto/LedgerSpentKeep: spent kept: onward => LedgerOnwardGated | blocked -> StopRestart",
	"superauto/LedgerSpentKeep: spent kept: route-back: the fixer => LedgerFixerGated | blocked -> StopRestart",
	"superauto/LedgerSpentKeep: spent kept: undecided entries: ask again => LedgerDecisionGated | blocked -> StopRestart",
	"superauto/ReportInputs: report inputs computed => ReportHead | blocked -> ReportStalled",
	"superauto/ReportRender: report rendered: write report.md => ReportMeasurementGate | blocked -> ReportStalled",
	"superauto/ReportRender: scope grading handed the work back: report with acceptance open => ReportStalled | blocked -> ReportStalled",
	"superauto/ReportRender: unresolved requirement or scope decision: hand back with acceptance open => ReportStalled | blocked -> ReportStalled",
	"superauto/ReportStatusSnapshot: status snapshot written => ScopeReadReplacement | blocked -> ScopeReadReplacement",
	"superauto/ReportSweep: suite failed to run twice: not measured, report it not ready => ReportStatusSnapshot | blocked -> ReportStalled",
	"superauto/ReportSweep: validate measured pair => SweepMeasurementRead | blocked -> ReportStalled",
	"superauto/ScopeAmendmentHandback: scope stopped the amendment: hand back with original findings open => ReportStatusSnapshot | blocked -> StopStalled",
	"superauto/ScopeApplyDesign: return the design to a bounded graph correction => ScopeRetainDesign | blocked -> StopDesign",
	"superauto/ScopeApplyDesign: scope decision holds the design hand-back => StopDesign | blocked -> StopDesign",
	"superauto/ScopeApplyDesign: scope-approved design ready => Code | blocked -> StopDesign",
	"superauto/ScopeApplyDesign: scope-approved successor at code => Code | blocked -> StopDesign",
	"superauto/ScopeApplyFix: nothing in the fix batch is in scope: revise the plan => CodeFixPropose | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyFix: replace only the scope-disapproved proposed fixes => ScopeReviseFix | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyFix: scope decision holds the fix batch for hand-back => ReportStatusSnapshot | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyFix: scope-approved fix beads filed => FixWire | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyRegression: replace only the scope-disapproved regressions => ScopeReviseRegression | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyRegression: scope decision holds the regressions for hand-back => ReportStatusSnapshot | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyRegression: scope-approved regression repairs filed => RegressionGated | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyRegression: scope-approved regression repairs filed, collection gap retained => RegressionBlockedGated | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyReview: scope decision holds code review for hand-back => ReportStatusSnapshot | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplyReview: scope-approved first integrated review => CodeRoastCycle | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplySweep: nothing in the sweep repair is in scope: revise the diagnosis => SweepFix | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplySweep: replace only the scope-disapproved sweep work => ScopeReviseSweep | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplySweep: scope decision holds the sweep repair for hand-back => ReportStatusSnapshot | blocked -> ReportStatusSnapshot",
	"superauto/ScopeApplySweep: scope-approved cause-grouped sweep repairs filed => SweepRepairGated | blocked -> ReportStatusSnapshot",
	"superauto/ScopeCorrectionGate: graph findings survive the repair round: record them open and regrade => ScopeGradeDesign | blocked -> StopDesign",
	"superauto/ScopeFilter: dispositions computed => PunchProject | blocked -> LedgerCheck",
	"superauto/ScopeFixHold: scope fix filing held: name what was filed => ReportStatusSnapshot | blocked -> ReportStatusSnapshot",
	"superauto/ScopeGraphApply[FixGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[FixGateRepair] | blocked -> ScopeGraphHeld[FixGateRepair]",
	"superauto/ScopeGraphApply[RegressionBlockedGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[RegressionBlockedGateRepair] | blocked -> ScopeGraphHeld[RegressionBlockedGateRepair]",
	"superauto/ScopeGraphApply[RegressionGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[RegressionGateRepair] | blocked -> ScopeGraphHeld[RegressionGateRepair]",
	"superauto/ScopeGraphApply[ScopeCorrectDesign]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[ScopeCorrectDesign] | blocked -> ScopeGraphHeld[ScopeCorrectDesign]",
	"superauto/ScopeGraphApply[SweepRepairGateRepair]: apply and re-read only the approved tracker delta => ScopeGraphReadBack[SweepRepairGateRepair] | blocked -> ScopeGraphHeld[SweepRepairGateRepair]",
	"superauto/ScopeGraphHeld[FixGateRepair]: approved tracker writes stopped: name what was written => StopRestart | blocked -> StopRestart",
	"superauto/ScopeGraphHeld[RegressionBlockedGateRepair]: approved tracker writes stopped: name what was written => StopRestart | blocked -> StopRestart",
	"superauto/ScopeGraphHeld[RegressionGateRepair]: approved tracker writes stopped: name what was written => StopRestart | blocked -> StopRestart",
	"superauto/ScopeGraphHeld[ScopeCorrectDesign]: approved tracker writes stopped: name what was written => StopDesign | blocked -> StopDesign",
	"superauto/ScopeGraphHeld[SweepRepairGateRepair]: approved tracker writes stopped: name what was written => ReportStalled | blocked -> ReportStalled",
	"superauto/ScopeReviseFix: no safe scope partition for the fix batch => ReportStatusSnapshot | blocked -> StopRestart",
	"superauto/ScopeReviseRegression: no safe scope correction for the regressions => ReportStatusSnapshot | blocked -> StopRestart",
	"superauto/ScopeSettleReplacement: report exact original and deferred findings => ReportInputs | blocked -> ReportInputs",
	"superauto/StepBackAgent: step-back written => StepBack | blocked -> CapThrashTest",
	"superauto/StepKeys: keys file written => StepLedger | blocked -> StopRestart",
	"superauto/SweepDiagnosis: no eligible repair or regression: report it not ready => ReportStatusSnapshot | blocked -> ReportStalled",
	"superauto/SweepMeasurementRead: green measured pair revalidated => ReportStatusSnapshot | blocked -> ReportStalled",
	"superauto/SweepMeasurementRead: invalid, stale or exhausted measurement: report it not ready => ReportStatusSnapshot | blocked -> ReportStalled",
	"superauto/SweepMeasurementRead: valid failing pair: diagnose without edits => SweepFix | blocked -> ReportStalled",
	"superauto/SweepPrepare: pending collection or suite budget exhausted: report it not ready => ReportStatusSnapshot | blocked -> ReportStalled",
	"superauto/SweepRepairBeads: actual sweep bead IDs recorded => SweepRepairIntent | blocked -> ReportStalled",
	"superauto/SweepRepairSettled: remeasure unified suite after settled repair => SweepPrepare | blocked -> ReportStalled",
	"superauto/Workspace: worktree cut, base observed => WriteRunMD | blocked -> StopHard",
	"task/Blocker: blocker filed => Triage | blocked -> TaskBlocked",
	"task/Close: closed (already merged) => TaskAlready | blocked -> Blocker",
	"task/Close: closed (superseded) => TaskAlready | blocked -> Blocker",
	"task/Close: closed => TaskDone | blocked -> Blocker",
	"task/ClosedCheck: closed elsewhere and integrated: done => TaskClosedElsewhere | blocked -> Blocker",
	"task/ClosedCheck: closed elsewhere, not integrated: record it and ask => ClosedUnmerged | blocked -> Blocker",
	"task/Implement: implemented => ReviewPackage | blocked -> Blocker",
	"task/TaskPrepare: task worktree prepared => Implement | blocked -> TaskBlocked",
	"task/Triage: ESCALATE => BlockerEdge | blocked -> BlockerEdge",
	"task/Triage: RESOLVE: re-implement => Implement | blocked -> BlockerEdge",
}

// TestEdgeFailureRoutes pins wantFailureRoutes and checks, across every entry
// definition, that each non-Optional edge with an external effect leaves a
// state that resolves a Blocked route: none halts the run on a failed effect.
func TestEdgeFailureRoutes(t *testing.T) {
	t.Parallel()
	var got []string
	walkDefs(topView(t), func(v wf.DefView) {
		for _, s := range v.States {
			for _, e := range s.Edges {
				if e.Optional || len(externals(e)) == 0 {
					continue
				}
				got = append(got, v.Name+"/"+s.Name+": "+e.Label+" => "+e.To+" | blocked -> "+blockedRoute(s))
			}
		}
	})
	got = slices.Compact(slices.Sorted(slices.Values(got)))
	if !slices.Equal(got, wantFailureRoutes) {
		t.Errorf("failure routes differ from wantFailureRoutes\ngot:\n%s", strings.Join(got, "\n"))
	}
	for _, d := range append(entryDefs(), Definition()) {
		walkDefs(wf.Inspect(d), func(v wf.DefView) {
			for _, s := range v.States {
				for _, e := range s.Edges {
					if !e.Optional && len(externals(e)) > 0 && blockedRoute(s) == "" {
						t.Errorf("%s: %s carries an external effect and %s has no Blocked route: a failed effect would halt the run", d.Name(), edgeKey(v.Name, s, e), s.Name)
					}
				}
			}
		})
	}
}

// blockedRoute is where s goes on a Blocked failure: the target of its
// Blocked-class edge (own or the definition default), "" when it has none.
func blockedRoute(s wf.StateView) string {
	for _, e := range s.Edges {
		if e.Class == "blocked" {
			return e.To
		}
	}
	return ""
}

// routeHas reports whether the run visited a state whose path ends in name.
func routeHas(tr *wftest.Trace, name string) bool {
	return slices.ContainsFunc(tr.Route(), func(s string) bool { return s == name || strings.HasSuffix(s, "/"+name) })
}

// A bd.close that fails does not land the task: it goes to the blocker, never
// to TaskDone.
func TestFailedCloseGoesToBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.FailApply(w, "bd", "close", "bd close: database is locked")
	steps := append(taskScript(headH1), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	for _, want := range []string{"Blocker", "Triage"} {
		if !routeHas(tr, want) {
			t.Errorf("route lacks %s: %v", want, tr.Route())
		}
	}
	if routeHas(tr, "TaskDone") {
		t.Errorf("a task whose bead did not close reached TaskDone: %v", tr.Route())
	}
}

// A blocker bead that fails to file leaves the task blocked without a triage.
func TestFailedBlockerFilingStopsTheTask(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.FailApply(w, "bd", "create", "bd create: no database")
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).
		Run(exhaust(2, implRefused)...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "Blocker") || routeHas(tr, "Triage") {
		t.Errorf("route %v: want Blocker and no Triage", tr.Route())
	}
}

// A worktree that was not cut stops the run hard, before run.md is written.
func TestFailedWorktreeAddStopsHard(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.FailApply(r.world, "git", "worktree_add", "fatal: not a git repository")
	tr := r.run(t, Options{}, wftest.Resume())
	if tr.Terminal() != "StopHard" {
		t.Fatalf("terminal %q, want StopHard (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "Workspace") || routeHas(tr, "WriteRunMD") {
		t.Errorf("route %v: want Workspace and no WriteRunMD", tr.Route())
	}
}

// A gh pr create that exits non-zero is not a pull request: the finish stalls.
func TestFailedPRStalls(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Exit(w, 1, "bash", "-c", finishPRScript, "finish-pr")
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "pr"))
	if tr.Terminal() != "finishHStalled" {
		t.Fatalf("terminal %q, want finishHStalled (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "OpenPR") || routeHas(tr, "Disposition") {
		t.Errorf("route %v: want OpenPR and no Disposition", tr.Route())
	}
}

// A merge into the base that fails is not a merge: no cleanup runs, the finish stalls.
func TestFailedFinishMergeStalls(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.FailApply(w, "git", "merge", "merge: not possible to fast-forward")
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "merge"))
	if tr.Terminal() != "finishHStalled" {
		t.Fatalf("terminal %q, want finishHStalled (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "Merge") || routeHas(tr, "CleanupStop") {
		t.Errorf("route %v: want Merge and no CleanupStop", tr.Route())
	}
}

// Fix beads that fail to file must not send the run back into super-code over a
// tracker that has none of them: the run stops for a restart.
func TestFailedFixFilingRestarts(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport2)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "")
	wftest.FailApply(r.world, "bd", "create", "bd create: database is locked")
	tr := r.run(t, Options{Autonomous: true},
		designDone(), codeDrained(),
		roastRound(NotConverged, 1, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()),
		r.scopeStep())
	if tr.Terminal() != "StopRestart" {
		t.Fatalf("terminal %q, want StopRestart (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "FileFixBeads") || routeHas(tr, "FixWire") || routeHas(tr, "ReenterCode") {
		t.Errorf("route %v: want FileFixBeads and no FixWire or ReenterCode", tr.Route())
	}
}

// A failed dependency edge means the sweep is not blocked on the fix beads:
// the run stops for a restart instead of re-entering the code loop.
func TestFailedFixWiringRestarts(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport2)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "",
		bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	wftest.FailApply(r.world, "bd", "dep_add", "bd dep: database is locked")
	tr := r.run(t, Options{Autonomous: true},
		designDone(), codeDrained(),
		roastRound(NotConverged, 1, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()),
		r.scopeStep())
	if tr.Terminal() != "StopRestart" {
		t.Fatalf("terminal %q, want StopRestart (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "FixWire") || routeHas(tr, "FixGated") || routeHas(tr, "ReenterCode") {
		t.Errorf("route %v: want FixWire and no FixGated or ReenterCode", tr.Route())
	}
}

// movedBase makes the base move under the integration branch: its tip is no
// longer the merge base FinalSHAGate observes.
func movedBase(r *topRun) { wftest.Set(r.world, git.RevParse(topWT, "main"), "base2") }

func happySteps() []wftest.Step {
	return append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}, reportSteps()...)
}

// A base that moved and merged cleanly goes straight to the sweep: no conflict
// agent is dispatched over a merge that worked.
func TestBaseMovedCleanAbsorbSkipsConflictAgent(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	tr := r.run(t, Options{Autonomous: true}, happySteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "AbsorbChecked") || routeHas(tr, "ConflictAgent") {
		t.Errorf("route %v: want AbsorbChecked and no ConflictAgent", tr.Route())
	}
	if !slices.Contains(appliedOps(r.world), "git.merge") {
		t.Errorf("applied %v: the base was not absorbed", appliedOps(r.world))
	}
}

// A failed absorb merge is what the conflict agent is for.
func TestBaseMovedFailedAbsorbGoesToConflictAgent(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "git", "merge", "git merge: CONFLICT (content) in a.go")
	steps := append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: true})}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	assertRouteOrderIn(t, tr.Route(), "", "FinalSHAGate", "AbsorbChecked", "ConflictAgent", "ReportSweep")
	if !appliedWrites(r.world, "baseAbsorbed") {
		t.Errorf("applied %v: a resolved conflict did not record baseAbsorbed", wftest.Applied(r.world))
	}
}

// appliedWrites reports whether any applied effect carried field in its args:
// a run.md field write names the field as an argv word.
func appliedWrites(w *wftest.World, field string) bool {
	for _, e := range wftest.Applied(w) {
		if strings.Contains(fmt.Sprint(e.Args), field) {
			return true
		}
	}
	return false
}

// A conflict agent that aborted the merge (resolved:false) absorbed nothing:
// the run stalls and baseAbsorbed is never recorded.
func TestConflictFalseExhaustsRetryBudget(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "git", "merge", "git merge: CONFLICT (content) in a.go")
	tr := r.run(t, Options{Autonomous: true}, script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		exhaust(2, wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false})))...)
	// Two attempts (C3: no delegated one), each refused refusedSubmissions times.
	assertConflictAttempts(t, tr, 2, 2*refusedSubmissions, 2)
	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if routeHas(tr, "ReportSweep") {
		t.Errorf("route %v: an unresolved conflict reached the sweep", tr.Route())
	}
	if appliedWrites(r.world, "baseAbsorbed") {
		t.Errorf("applied %v: baseAbsorbed recorded for an absorb that did not land", wftest.Applied(r.world))
	}
}

// Const(2) is two unsuccessful attempts, rather than two retries after the
// initial dispatch. A refused false is retained in the journal for redispatch.
func TestConflictFalseThenTrueRetries(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "git", "merge", "git merge: CONFLICT (content) in a.go")
	steps := script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		exhaust(1, wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false})),
		wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: true}), reportSteps())
	tr := r.run(t, Options{Autonomous: true}, steps...)
	assertConflictAttempts(t, tr, 2, refusedSubmissions, 1)
	if tr.Terminal() != "Done" || !routeHas(tr, "ReportSweep") {
		t.Fatalf("terminal %q route %v: want sweep after retry succeeds", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !appliedWrites(r.world, "baseAbsorbed") {
		t.Error("successful retry did not record baseAbsorbed")
	}
}

func assertConflictAttempts(t *testing.T, tr *wftest.Trace, wantAttempts, wantFalse, wantSpent int) {
	t.Helper()
	tokens := map[string]bool{}
	falseCount := 0
	accepted := false
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalEffectIntent && !accepted {
			var intent wf.EffectIntentData
			if err := json.Unmarshal(rec.Data, &intent); err != nil {
				t.Fatal(err)
			}
			if strings.Contains(intent.Effect.Key, "/baseAbsorbed/") || intent.Effect.Key == "run-phase/demo/report" {
				t.Errorf("successful effect %s before evidenced true", intent.Effect.Key)
			}
		}
		if rec.State != "ConflictAgent" {
			continue
		}
		switch rec.Kind {
		case wf.JournalInstructionIssued:
			var issued wf.InstructionIssuedData
			if err := json.Unmarshal(rec.Data, &issued); err != nil {
				t.Fatal(err)
			}
			if tokens[issued.Token] {
				t.Errorf("reused conflict token %q", issued.Token)
			}
			tokens[issued.Token] = true
		case wf.JournalSubmitted:
			var submitted wf.SubmittedData
			if err := json.Unmarshal(rec.Data, &submitted); err != nil {
				t.Fatal(err)
			}
			var out topConflictOut
			if err := json.Unmarshal(submitted.Output, &out); err != nil {
				t.Fatal(err)
			}
			if !out.Resolved {
				falseCount++
			}
		case wf.JournalAccepted:
			var data wf.AcceptedData
			if err := json.Unmarshal(rec.Data, &data); err != nil {
				t.Fatal(err)
			}
			var out topConflictOut
			if err := json.Unmarshal(data.Output, &out); err != nil {
				t.Fatal(err)
			}
			if !out.Resolved {
				t.Error("unresolved conflict accepted with successful effects")
			}
			accepted = out.Resolved
		}
	}
	if len(tokens) != wantAttempts || falseCount != wantFalse || tr.RetriesSpent() != wantSpent {
		t.Errorf("conflict attempts=%d false=%d spent=%d; want %d/%d/%d", len(tokens), falseCount, tr.RetriesSpent(), wantAttempts, wantFalse, wantSpent)
	}
	if wantSpent == wantAttempts && accepted {
		t.Error("exhausted false attempts accepted")
	}
}

// A gate close that fails on the moved path stalls, as on the unmoved one: the
// run does not go on to the sweep with the gate bead open.
func TestBaseMovedFailedGateCloseStalls(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "bd", "close", "bd close: database is locked")
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(), roastRound(Converged, 0, topReport1))
	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	if !routeHas(tr, "AbsorbChecked") || routeHas(tr, "ConflictAgent") || routeHas(tr, "ReportSweep") {
		t.Errorf("route %v: want AbsorbChecked, then the stall, and no ConflictAgent or ReportSweep", tr.Route())
	}
}

// The adapter error of a failed edge effect reaches the blocker bead and the
// triage prompt, not only the generic reason.
func TestEdgeEffectErrorReachesTheBlocker(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.FailApply(w, "bd", "close", "bd close: database is locked")
	steps := append(taskScript(headH1), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	created := false
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			created = true
			if got := fmt.Sprint(e.Args); !strings.Contains(got, "bd.close failed: bd close: database is locked") {
				t.Errorf("blocker bead %s lacks the failed effect's error", got)
			}
		}
	}
	if !created {
		t.Fatal("no blocker bead was filed")
	}
	for _, r := range records(tr, wf.JournalInstructionIssued) {
		if strings.HasSuffix(r.State, "Triage") && !strings.Contains(issuedAt(t, r).Prompt, "database is locked") {
			t.Errorf("the triage prompt lacks the failed effect's error")
		}
	}
}

// optionalFailures lists the transitions taken past a failed effect on an
// Optional edge, as "<from> -> <to>: <adapter>.<op> <outcome>".
func optionalFailures(t *testing.T, tr *wftest.Trace) []string {
	t.Helper()
	var out []string
	intent := map[string]wf.EffectData{}
	failed := map[string]string{}
	for _, r := range tr.Journal() {
		switch r.Kind {
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			intent[r.Instance] = d.Effect
		case wf.JournalEffectResult:
			var d wf.EffectResultData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			if e := intent[r.Instance]; !d.OK && failed[r.Instance] == "" {
				failed[r.Instance] = e.Adapter + "." + e.Op + " " + d.Outcome
			}
		case wf.JournalRefused:
			delete(failed, r.Instance) // the edge stopped: its source took a failure route
		case wf.JournalTransition:
			var d wf.TransitionData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			if f := failed[r.Instance]; f != "" {
				out = append(out, r.State+" -> "+d.To+": "+f)
			}
			delete(failed, r.Instance)
		}
	}
	return out
}

// outcomeReaders are the states entered on an Optional edge that read
// wf.EdgeOutcome (or read back what the edge wrote) and route a failure
// themselves.
var outcomeReaders = []string{"AbsorbChecked", "CoverageRequestChecked", "ReportPairInvalidChecked", "RoundSnapshotWritten",
	"codeSnapshotWritten", "SpecsCommitted", "VerifyRecorded", "Merge", "BuildReset"}

// noFailurePassed fails if any transition of the run went on past a failed
// edge effect into a state that does not read the outcome itself: a test that
// pins a run where every effect that matters applied or was handled.
func noFailurePassed(t *testing.T, tr *wftest.Trace) {
	t.Helper()
	var got []string
	for _, f := range optionalFailures(t, tr) {
		to := f[strings.Index(f, " -> ")+4 : strings.Index(f, ": ")]
		if !slices.ContainsFunc(outcomeReaders, func(r string) bool { return strings.HasPrefix(to, r) }) {
			got = append(got, f)
		}
	}
	if len(got) > 0 {
		t.Errorf("transitions went on past a failed edge effect: %v", got)
	}
}

// Best-effort writes ride Optional edges: a failed tree dump, codeBuckets
// write, task-worktree sweep or Launch line does not stop the run (the next
// reader reports the missing file itself), and the failure stays in the
// journal. Each test fails one and pins both halves.
func TestTreeDumpFailureIsBestEffort(t *testing.T) {
	t.Parallel()
	steps := append(designThroughCoverage(),
		roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", stepBackLocal()),
		proposeStep(), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(Converged, 0, "/records/demo-roast-design-2.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}),
	)
	w := designWorld(bd.Issue{ID: "l1"})
	// The first dump rides Decompose's edge, which is not Optional (a failure
	// there stops the design); every later one rides an Optional edge, and fails.
	wftest.Exit(w, 1, "bash", "-c", treeDumpScript)
	wftest.ExitOnce(w, 0, "bash", "-c", treeDumpScript)
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady (route %v)", tr.Terminal(), tr.Route())
	}
	if got := optionalFailures(t, tr); len(got) == 0 || !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "shell.run") }) {
		t.Errorf("failures past an Optional edge %v: want the failed tree dump journaled", got)
	}
}

func TestRunBucketsFailureIsBestEffort(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	wftest.Exit(r.world, 1, "bash", "-c", runBucketsScript)
	tr := r.run(t, Options{Autonomous: true}, happySteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done (route %v)", tr.Terminal(), tr.Route())
	}
	if got := optionalFailures(t, tr); !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "-> ReportCollect: shell.run") }) {
		t.Errorf("failures past an Optional edge %v: want the failed codeBuckets write on the edge into ReportCollect", got)
	}
}

func TestTaskSweepFailureIsBestEffort(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 2, "bash", "-c", taskSweepScript)
	steps := append(taskScript(headH1), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := optionalFailures(t, tr); !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "Finish -> Sweep: shell.run") }) {
		t.Errorf("failures past an Optional edge %v: want the failed task-worktree sweep journaled", got)
	}
}

func TestProgressLaunchFailureIsBestEffort(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	assets := skillsRootDir(t)
	wftest.Exit(w, 1, "node", assets+"/super-code/scripts/progress-ledger.mjs", "launch")
	steps := append(taskScript(headH1), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(assets), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := optionalFailures(t, tr); !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "shell.run") }) {
		t.Errorf("failures past an Optional edge %v: want the failed Launch line journaled", got)
	}
}

// A durable refusal survives coordinator loss without resetting its budget or
// dropping the prior false submission needed by the next conflict agent.
func TestConflictFalseRetrySurvivesResume(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "git", "merge", "CONFLICT")
	refused := wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false})
	tr := r.run(t, Options{Autonomous: true}, script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		exhaust(1, refused), // the first attempt's last refusal spends it
		wftest.CrashAt(wf.JournalRefused), wftest.Resume(),
		exhaust(1, refused))...) // the second attempt
	assertConflictAttempts(t, tr, 2, 2*refusedSubmissions, 2)
	if len(tr.Crashes()) != 1 || tr.Terminal() != "StopStalled" || routeHas(tr, "ReportSweep") || appliedWrites(r.world, "baseAbsorbed") {
		t.Errorf("crashes=%v terminal=%s route=%v: want durable refusal then exhaustion", tr.Crashes(), tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
}
