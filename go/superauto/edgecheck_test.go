package superauto

import (
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// isEdgeCheck reports whether s is a state built by edgeCheck.
func isEdgeCheck(s wf.StateView) bool {
	if !s.ChecksEdge || s.Kind != "compute" {
		return false
	}
	return slices.ContainsFunc(s.Edges, func(e wf.EdgeView) bool { return e.Label == EdgeAppliedLabel })
}

// checkTarget is where an edge into to ends up when its effects applied and
// the tree is sound: to itself, or the state after the edge check and the
// graph gate that stand at to.
func checkTarget(states []wf.StateView, to string) string {
	for _, s := range states {
		if s.Name != to || !isEdgeCheck(s) {
			continue
		}
		for _, e := range s.Edges {
			if e.Label == EdgeAppliedLabel {
				return gateTarget(states, e.To)
			}
		}
	}
	return gateTarget(states, to)
}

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

// leftUnchecked says an external effect may ride an edge nothing checks: the
// run.md phase and field writes and the superdesign terminal status JSON (a
// failed one falsifies no target: the terminal is reached either way, and a real
// one then fails verify as an unchecked edge failure), the upstream-feedback
// filing, which never blocks a run, and three derived files whose absence the
// next reader reports itself: the task-tree dump (a prompt names it), the
// codeBuckets block (report-status prints the missing-bucket qualifier), the
// code ledger's Launch line (dispatch-text exits 2) and the task-worktree sweep
// (leftovers stay on disk and an absent kept file reads as an empty
// worktreesKept). Each of those four has a
// failure test below (Test*FailureIsJournaledUnchecked): the run goes on, and
// the engine journals the failure as unchecked, which the eval verifier fails.
// The redesign cycle's spec restores ride the re-dispatch edge (into the Amend
// Mode agent) and the abort edges (into terminals); neither target can check an
// edge, and a failed restore there is journaled unchecked the same way. The
// graph gate's stop record rides the edge into the stop it records: the stop
// is reached either way, and the findings are the gate state's journaled
// output too.
func leftUnchecked(effect string) bool {
	for _, p := range []string{"shell.run key=run-phase/", "shell.run key=run-field/", "shell.run key=design-status/", "gh.issue_create key=upstream-feedback/",
		"shell.run key=tree-dump/", "shell.run key=run-buckets/", "shell.run key=progress-launch/", "shell.run key=task-worktree-sweep/",
		"shell.run key=redesign/{loop}/{cycle}/restore/", "shell.run key=graph-gate-stop/"} {
		if strings.HasPrefix(effect, p) {
			return true
		}
	}
	return false
}

// wantChecked is every edge that carries an external effect and its check, with
// where a failure goes. A new external effect on an edge, or a check that moved,
// fails TestEdgeCheckTable until this table says so.
var wantChecked = []string{
	"design-local-s1/LocalBrainstorm: local spec committed => check -> LocalKeyAbs | failed -> LocalDesignStopped",
	"design-local-s1/LocalClear: clear completed local marker last => check -> LocalDesignComplete | failed -> LocalDesignStopped",
	"design-local-s1/LocalDecompose: local tree filed => check -> LocalPromoReview | failed -> LocalDesignStopped",
	"design-local-s1/LocalKeyAbs: local abstractions applied synced and committed => check -> LocalDecompose | failed -> LocalDesignStopped",
	"design-local-s1/LocalPromote: local promotions applied => check -> LocalClear | failed -> LocalDesignStopped",
	"design-local-s1/LocalRepair: local issues repaired: fresh review => check -> LocalPromoReview | failed -> LocalDesignStopped",
	"finish/LedgerCheck: no open work: onward => check -> RootPendingLine | failed -> StallStatus",
	"finish/LedgerCheck: undecided escalations: FindingDecision => check -> FindingDecision | failed -> StallStatus",
	"finish/LedgerDecide: decided: onward => check -> RootPendingLine | failed -> StallStatus",
	"finish/LedgerDecide: decided: undecided entries: ask again => check -> FindingDecision | failed -> StallStatus",
	"finish/LedgerKeep: kept: onward => check -> RootPendingLine | failed -> StallStatus",
	"finish/Merge: merged => check -> CleanupStop | failed -> FinishStalled",
	"finish/OpenPR: pr-opened => check -> Disposition | failed -> FinishStalled",
	"finish/RootAcceptance: close-root => check -> ClearMarker | failed -> FinishStalled",
	"finish/VerifyTests: suite-recorded => target checks",
	"redesign-cycle/AmendChecked: ok => target checks",
	"redesign-cycle/AmendClaims: claims recorded => check -> BeadsFiled | failed -> RedesignUnfiled",
	"redesign-cycle/AmendItems: work items written => check -> Started | failed -> AmendGiveUp",
	"redesign-cycle/BeadsFiled: beads filed => check -> BeadsWire | failed -> RedesignUnfiled",
	"redesign-cycle/BeadsWire: beads blocked on the items they consume => check -> AmendDelta | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerCheck: no open work: onward => check -> RedesignApplied | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerCheck: route-back: the fixer => check -> AmendRouteBack | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerCheck: undecided escalations: FindingDecision => check -> FindingDecision | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerDecide: decided: onward => check -> RedesignApplied | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerDecide: decided: route-back: the fixer => check -> AmendRouteBack | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerDecide: decided: undecided entries: ask again => check -> FindingDecision | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerKeep: kept: onward => check -> RedesignApplied | failed -> RedesignUnfiled",
	"redesign-cycle/LedgerKeep: kept: route-back: the fixer => check -> AmendRouteBack | failed -> RedesignUnfiled",
	"super-code/BlockedSnapshot: write snapshot => target checks",
	"super-code/BudgetSnapshot: write snapshot => target checks",
	"super-code/DrainedSnapshot: write snapshot => target checks",
	"super-code/FinalRev: review returned => check -> FinalRevLedger | failed -> BlockedSnapshot",
	"super-code/FinalRevLedger: review findings merged => check -> ReviewShape | failed -> BlockedSnapshot",
	"super-code/OutageSnapshot: write snapshot => target checks",
	"super-code/ReviewSnapshot: write snapshot => target checks",
	"super-code/RoundEnd: budget stop => target checks",
	"super-code/RoundEnd: no progress => target checks",
	"super-code/RoundEnd: no progress, null swallowed: one more round => target checks",
	"super-code/RoundEnd: only blocked work remains => target checks",
	"super-code/RoundEnd: progress => target checks",
	"super-code/RoundEnd: ready drained => target checks",
	"super-code/RoundEnd: third null round, most dispatches null => target checks",
	"super-code/StalledSnapshot: write snapshot => target checks",
	"super-code/StandaloneSuite: retain standalone suite receipt => check -> StandaloneReviewSource | failed -> BlockedSnapshot",
	"super-code/StandaloneSuite: retain unsuccessful standalone suite receipt => check -> StandaloneReviewSource | failed -> BlockedSnapshot",
	"super-design/ApplyPromo: promotions applied => check -> TopSplit | failed -> DesignStopped",
	"super-design/CoverageApplyDecision: apply answer recorded => check -> CoverageDisposition | failed -> DesignStopped",
	"super-design/CoverageParkDecision: park answer recorded => check -> CoverageDisposition | failed -> DesignStopped",
	"super-design/CoverageRetainDecision: retain answer recorded => check -> CoverageDisposition | failed -> DesignStopped",
	"super-design/CoverageScope: unsafe baseline GAP requires scope decision => target checks",
	"super-design/CoverageScope: verified ORPHAN requires scope decision => target checks",
	"super-design/CoverageStopDecision: stop answer recorded => check -> CoverageDisposition | failed -> DesignStopped",
	"super-design/CoverageUnion: two reviews unioned (a degraded round is advisory) => check -> CoverageTally | failed -> DesignStopped",
	"super-design/Decompose: tree filed => check -> PromoReview | failed -> DesignStopped",
	"super-design/DesignFixClaims: fixed: re-roast => check -> DesignRoast | failed -> DesignStopped",
	"super-design/DesignFixItems: work items written => check -> Fix | failed -> DesignStopped",
	"super-design/GraphJudge: graph pass recorded => check -> DesignReadyState | failed -> DesignStopped",
	"super-design/KeyAbs: abstractions applied => check -> Decompose | failed -> DesignStopped",
	"super-design/LedgerCheck: no open work: onward => check -> GraphPass | failed -> DesignStopped",
	"super-design/LedgerCheck: route-back: the fixer => check -> Fix | failed -> DesignStopped",
	"super-design/LedgerCheck: undecided escalations: FindingDecision => check -> FindingDecision | failed -> DesignStopped",
	"super-design/LedgerDecide: decided: onward => check -> GraphPass | failed -> DesignStopped",
	"super-design/LedgerDecide: decided: route-back: the fixer => check -> Fix | failed -> DesignStopped",
	"super-design/LedgerDecide: decided: undecided entries: ask again => check -> FindingDecision | failed -> DesignStopped",
	"super-design/LedgerKeep: kept: onward => check -> GraphPass | failed -> DesignStopped",
	"super-design/LedgerKeep: kept: route-back: the fixer => check -> Fix | failed -> DesignStopped",
	"super-design/PromoRepair: promotion issues repaired: fresh review => check -> PromoReview | failed -> DesignStopped",
	"super-design/ScopeAdmission: first scope checkpoint => check -> TripwireFirst | failed -> DesignStopped",
	"super-design/ScopeAdmission: later scope checkpoint => check -> TripwireLater | failed -> DesignStopped",
	"super-design/Step1: step-back written => check -> StepCheck | failed -> StepBranch",
	"super-design/StepKeys: report keys written => check -> StepLedger | failed -> DesignStopped",
	"super-design/Sweep: sweep bead ensured => check -> SweepWire | failed -> DesignStopped",
	"super-design/SweepWire: sweep blocked on every leaf => check -> RoastOffer | failed -> DesignStopped",
	"super-design/TripwireFirst: continue: double thresholds and re-read human edits => check -> DescendCursor | failed -> DesignStopped",
	"super-design/TripwireFirst: stop: guard every remaining promotion => check -> TripwireFrozen | failed -> DesignStopped",
	"super-design/TripwireFrozen: freeze only empty-child promotions and stop => check -> DesignStopped | failed -> DesignStopped",
	"super-design/TripwireLater: continue: double thresholds and re-read human edits => check -> DescendCursor | failed -> DesignStopped",
	"super-design/TripwireLater: stop: guard every remaining promotion => check -> TripwireFrozen | failed -> DesignStopped",
	"super-roast/RoastLedgerMerge: ledger merged => check -> RoastVerdictRoute | failed -> RoastDegraded",
	"superauto/FileFixBeads: fix beads filed => check -> FixWire | failed -> StopRestart",
	"superauto/FinalSHAGate: base moved: absorb it => check -> SweepPrepare | failed -> ReportStalled",
	"superauto/FinalSHAGate: base unmoved => check -> SweepPrepare | failed -> ReportStalled",
	"superauto/FixWire: fix beads wired to the sweep => check -> ReenterCode | failed -> StopRestart",
	"superauto/LedgerCheck: no open work: onward => check -> FinalSHAGate | failed -> StopRestart",
	"superauto/LedgerCheck: route-back: the fixer => check -> CodeRouteBack | failed -> StopRestart",
	"superauto/LedgerCheck: undecided escalations: FindingDecision => check -> FindingDecision | failed -> StopRestart",
	"superauto/LedgerDecide: decided: onward => check -> FinalSHAGate | failed -> StopRestart",
	"superauto/LedgerDecide: decided: route-back: the fixer => check -> CodeRouteBack | failed -> StopRestart",
	"superauto/LedgerDecide: decided: undecided entries: ask again => check -> FindingDecision | failed -> StopRestart",
	"superauto/LedgerKeep: kept: onward => check -> FinalSHAGate | failed -> StopRestart",
	"superauto/LedgerKeep: kept: route-back: the fixer => check -> CodeRouteBack | failed -> StopRestart",
	"superauto/RegressionItems: converged with [fix-regression], collection gap retained: re-entry blocked => check -> LedgerCheck | failed -> StopRestart",
	"superauto/RegressionItems: converged with [fix-regression]: file only those => check -> RegressionPass | failed -> StopRestart",
	"superauto/ReportInputs: report inputs computed => check -> ReportHead | failed -> ReportStalled",
	"superauto/ReportMeasurementGate: post-draft product pair changed => target checks",
	"superauto/ReportRender: report rendered: write report.md => check -> ReportMeasurementGate | failed -> ReportStalled",
	"superauto/ReportSweep: validate measured pair => check -> SweepMeasurementRead | failed -> ReportStalled",
	"superauto/ResumeDiscovery: no run found: a fresh run => check -> Flags | failed -> Flags",
	"superauto/ResumeDiscovery: successor at code: super-code over the epic, bd ready decides what runs => check -> Code | failed -> Code",
	"superauto/ScopeFilter: dispositions computed => check -> PunchProject | failed -> LedgerCheck",
	"superauto/StepBackAgent: step-back written => check -> StepBack | failed -> CapThrashTest",
	"superauto/StepKeys: keys file written => check -> StepLedger | failed -> StopRestart",
	"superauto/SweepDiagnosis: cause-grouped sweep repairs filed => check -> SweepRepairBeads | failed -> ReportStalled",
	"superauto/SweepDiagnosis: no eligible repair or regression => check -> ReportStalled | failed -> ReportStalled",
	"superauto/SweepMeasurementRead: green measured pair revalidated => check -> ReportStatusSnapshot | failed -> ReportStalled",
	"superauto/SweepMeasurementRead: invalid, stale or exhausted measurement => check -> ReportStalled | failed -> ReportStalled",
	"superauto/SweepMeasurementRead: valid failing pair: diagnose without edits => check -> SweepFix | failed -> ReportStalled",
	"superauto/SweepRepairSettled: remeasure unified suite after settled repair => check -> SweepPrepare | failed -> ReportStalled",
	"superauto/Workspace: worktree cut, base observed => check -> WriteRunMD | failed -> StopHard",
	"task/Blocker: blocker filed => check -> Triage | failed -> TaskBlocked",
	"task/BlockerEdge: blocker edged: held => check -> TaskBlocked | failed -> TaskBlocked",
	"task/BlockerEdge: blocker edged: quarantined => check -> TaskQuarantined | failed -> TaskQuarantined",
	"task/BlockerEdge: blocker reopened and edged: held => check -> TaskBlocked | failed -> TaskBlocked",
	"task/BlockerEdge: blocker reopened and edged: quarantined => check -> TaskQuarantined | failed -> TaskQuarantined",
	"task/BuildCheck: integration tip does not build: reset the merge => target checks",
	"task/Close: closed (already merged) => check -> TaskAlready | failed -> Blocker",
	"task/Close: closed (superseded) => check -> TaskAlready | failed -> Blocker",
	"task/Close: closed => check -> TaskDone | failed -> Blocker",
	"task/Implement: implemented => check -> Review | failed -> Blocker",
	"task/MergeGuard: bead open: merge => target checks",
	"task/TaskPrepare: task worktree prepared => check -> Implement | failed -> TaskBlocked",
}

// TestEdgeCheckTable sweeps every edge of the definition tree that carries an
// external effect: its target must check the outcome (an edge-check state, or a
// state that declared ChecksEdge because its own work owns the check), except
// the run.md writes and the feedback filing, which are left unchecked on
// purpose. wantChecked pins which edges those are and where a failure goes.
func TestEdgeCheckTable(t *testing.T) {
	got := map[string]bool{}
	walkDefs(topView(t), func(v wf.DefView) {
		for _, s := range v.States {
			for _, e := range s.Edges {
				ext := externals(e)
				if len(ext) == 0 {
					continue
				}
				var target wf.StateView
				for _, c := range v.States {
					if c.Name == e.To {
						target = c
					}
				}
				switch {
				case isEdgeCheck(target):
					got[edgeKey(v.Name, s, e)+" => check -> "+checkTarget(v.States, e.To)+" | failed -> "+failedTarget(target)] = true
				case target.ChecksEdge:
					got[edgeKey(v.Name, s, e)+" => target checks"] = true
				default:
					for _, ef := range ext {
						if !leftUnchecked(ef) {
							t.Errorf("%s carries %.80q, whose failure would falsify %s, and nothing checks it", edgeKey(v.Name, s, e), ef, e.To)
						}
					}
				}
			}
		}
	})
	var lines []string
	for l := range got {
		lines = append(lines, l)
	}
	slices.Sort(lines)
	if !slices.Equal(lines, wantChecked) {
		t.Errorf("checked edges differ from wantChecked\ngot:\n%s", strings.Join(lines, "\n"))
	}
}

// failedTarget is where the edge check s sends a failed edge.
func failedTarget(s wf.StateView) string {
	for _, e := range s.Edges {
		if e.Label != EdgeAppliedLabel {
			return e.To
		}
	}
	return ""
}

// routeHas reports whether the run visited a state whose path ends in name.
func routeHas(tr *wftest.Trace, name string) bool {
	return slices.ContainsFunc(tr.Route(), func(s string) bool { return s == name || strings.HasSuffix(s, "/"+name) })
}

// noUnchecked fails if any transition of the run took a failed edge effect
// into a state that did not check it (what the eval verifier fails on).
func noUnchecked(t *testing.T, tr *wftest.Trace) {
	t.Helper()
	for _, r := range records(tr, wf.JournalTransition) {
		var d wf.TransitionData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.UncheckedFailure != "" {
			t.Errorf("transition %s -> %s left a failed edge effect unchecked: %s", r.State, d.To, d.UncheckedFailure)
		}
	}
}

// A bd.close that fails does not land the task: it goes to the blocker, never
// to TaskDone.
func TestFailedCloseGoesToBlocker(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.FailApply(w, "bd", "close", "bd close: database is locked")
	steps := append(taskScript(headH1), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	for _, want := range []string{"CloseChecked", "Blocker", "BlockerFiled", "Triage"} {
		if !routeHas(tr, want) {
			t.Errorf("route lacks %s: %v", want, tr.Route())
		}
	}
	if routeHas(tr, "TaskDone") {
		t.Errorf("a task whose bead did not close reached TaskDone: %v", tr.Route())
	}
	noUnchecked(t, tr)
}

// A blocker bead that fails to file leaves the task blocked without a triage.
func TestFailedBlockerFilingStopsTheTask(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.FailApply(w, "bd", "create", "bd create: no database")
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).
		Run(exhaust(2, implRefused)...)
	if tr.Terminal() != "harnessBlocked" {
		t.Fatalf("terminal %q, want harnessBlocked (route %v)", tr.Terminal(), tr.Route())
	}
	if !routeHas(tr, "BlockerFiled") || routeHas(tr, "Triage") {
		t.Errorf("route %v: want BlockerFiled and no Triage", tr.Route())
	}
	noUnchecked(t, tr)
}

// A worktree that was not cut stops the run hard, before run.md is written.
func TestFailedWorktreeAddStopsHard(t *testing.T) {
	r := newTopRun(t)
	wftest.FailApply(r.world, "git", "worktree_add", "fatal: not a git repository")
	tr := r.run(t, Options{}, wftest.Resume())
	if tr.Terminal() != "StopHard" {
		t.Fatalf("terminal %q, want StopHard (route %v)", tr.Terminal(), tr.Route())
	}
	if !routeHas(tr, "WorktreeChecked") || routeHas(tr, "WriteRunMD") {
		t.Errorf("route %v: want WorktreeChecked and no WriteRunMD", tr.Route())
	}
	noUnchecked(t, tr)
}

// A gh pr create that exits non-zero is not a pull request: the finish stalls.
func TestFailedPRStalls(t *testing.T) {
	params := finishParams(t)
	w := finishWorld(params[SkillsRootParam])
	wftest.Exit(w, 1, "gh", "pr", "create")
	tr := runFinish(t, w, params, false, wftest.AnswerAt("finish/Menu", "pr"))
	if tr.Terminal() != "finishHStalled" {
		t.Fatalf("terminal %q, want finishHStalled (route %v)", tr.Terminal(), tr.Route())
	}
	if !routeHas(tr, "PRChecked") || routeHas(tr, "Disposition") {
		t.Errorf("route %v: want PRChecked and no Disposition", tr.Route())
	}
	noUnchecked(t, tr)
}

// A merge into the base that fails is not a merge: no cleanup runs, the finish stalls.
func TestFailedFinishMergeStalls(t *testing.T) {
	params := finishParams(t)
	w := finishWorld(params[SkillsRootParam])
	wftest.FailApply(w, "git", "merge", "merge: not possible to fast-forward")
	tr := runFinish(t, w, params, false, wftest.AnswerAt("finish/Menu", "merge"))
	if tr.Terminal() != "finishHStalled" {
		t.Fatalf("terminal %q, want finishHStalled (route %v)", tr.Terminal(), tr.Route())
	}
	if !routeHas(tr, "MergeChecked") || routeHas(tr, "CleanupStop") {
		t.Errorf("route %v: want MergeChecked and no CleanupStop", tr.Route())
	}
	noUnchecked(t, tr)
}

// Fix beads that fail to file must not send the run back into super-code over a
// tracker that has none of them: the run stops for a restart.
func TestFailedFixFilingRestarts(t *testing.T) {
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
	if !routeHas(tr, "FixFiled") || routeHas(tr, "ReenterCode") {
		t.Errorf("route %v: want FixFiled and no ReenterCode", tr.Route())
	}
	noUnchecked(t, tr)
}

// A failed dependency edge means the sweep is not blocked on the fix beads:
// the run stops for a restart instead of re-entering the code loop.
func TestFailedFixWiringRestarts(t *testing.T) {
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
	if !routeHas(tr, "FixWired") || routeHas(tr, "ReenterCode") {
		t.Errorf("route %v: want FixWired and no ReenterCode", tr.Route())
	}
	noUnchecked(t, tr)
}

// ownChecks are the states that declare wf.ChecksEdge without reading
// wf.EdgeOutcome, each with the work that is its check. Nothing else may.
var ownChecks = map[string]string{
	"merge":      "task/Merge's containment check (git merge-base --is-ancestor) is the outcome of the git.Merge on the edges into it",
	"buildReset": "task/BuildReset's script is the check of the build-output write on the red edge into it: it leaves a stub log when the write failed",
}

// TestChecksEdgeOnlyOnOutcomeReaders parses the package and fails on a
// wf.ChecksEdge(x) whose x is not built, in the same function, by a
// wf.NewCompute whose closure calls wf.EdgeOutcome directly or through an
// inspected package helper, unless x is in ownChecks.
// The flag alone silences the engine's UncheckedFailure record, so a state that
// declares it and reads nothing hides a failed effect.
func TestChecksEdgeOnlyOnOutcomeReaders(t *testing.T) {
	fset := token.NewFileSet()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	isCall := func(e ast.Expr, name string) bool {
		switch x := e.(type) {
		case *ast.IndexExpr:
			e = x.X
		case *ast.IndexListExpr:
			e = x.X
		}
		sel, ok := e.(*ast.SelectorExpr)
		return ok && sel.Sel.Name == name
	}
	// A Compute may delegate to a package helper that actually reads the
	// incoming outcome. Discover the read in source, rather than exempting a
	// state name; removing the helper's read must make this audit fail again.
	helperReadsOutcome := map[string]bool{}
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Recv != nil || fd.Body == nil {
				continue
			}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if _, nested := n.(*ast.FuncLit); nested {
					return false
				}
				if call, ok := n.(*ast.CallExpr); ok && isCall(call.Fun, "EdgeOutcome") {
					helperReadsOutcome[fd.Name.Name] = true
				}
				return true
			})
		}
	}
	readsOutcome := func(e ast.Expr) bool {
		call, ok := e.(*ast.CallExpr)
		if !ok || !isCall(call.Fun, "NewCompute") {
			return false
		}
		found := false
		for _, a := range call.Args {
			if fn, ok := a.(*ast.FuncLit); ok {
				ast.Inspect(fn.Body, func(n ast.Node) bool {
					if c, ok := n.(*ast.CallExpr); ok {
						if isCall(c.Fun, "EdgeOutcome") {
							found = true
						}
						if helper, ok := c.Fun.(*ast.Ident); ok && helperReadsOutcome[helper.Name] {
							found = true
						}
					}
					return true
				})
			}
		}
		return found
	}
	declared := 0
	for _, name := range files {
		if strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fd, ok := decl.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			built := map[string]ast.Expr{}
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				if as, ok := n.(*ast.AssignStmt); ok && len(as.Lhs) == len(as.Rhs) {
					for i, l := range as.Lhs {
						if id, ok := l.(*ast.Ident); ok {
							built[id.Name] = as.Rhs[i]
						}
					}
				}
				return true
			})
			ast.Inspect(fd.Body, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || !isCall(call.Fun, "ChecksEdge") || len(call.Args) != 1 {
					return true
				}
				declared++
				id, ok := call.Args[0].(*ast.Ident)
				switch {
				case !ok:
					t.Errorf("%s: wf.ChecksEdge on %T, want a named state", fset.Position(call.Pos()), call.Args[0])
				case ownChecks[id.Name] != "":
				case !readsOutcome(built[id.Name]):
					t.Errorf("%s: wf.ChecksEdge(%s): %s is not a Compute that reads wf.EdgeOutcome, and no ownChecks entry says what checks its edge", fset.Position(call.Pos()), id.Name, id.Name)
				}
				return true
			})
		}
	}
	// edgeCheck, AbsorbChecked, redesign's SpecsCommitted and task/Merge.
	if declared < 4 {
		t.Errorf("found %d wf.ChecksEdge calls, want at least 4", declared)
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
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	tr := r.run(t, Options{Autonomous: true}, happySteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done (route %v)", tr.Terminal(), tr.Route())
	}
	if !routeHas(tr, "AbsorbChecked") || routeHas(tr, "ConflictAgent") {
		t.Errorf("route %v: want AbsorbChecked and no ConflictAgent", tr.Route())
	}
	if !slices.Contains(appliedOps(r.world), "git.merge") {
		t.Errorf("applied %v: the base was not absorbed", appliedOps(r.world))
	}
	noUnchecked(t, tr)
}

// A failed absorb merge is what the conflict agent is for.
func TestBaseMovedFailedAbsorbGoesToConflictAgent(t *testing.T) {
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
	assertRouteOrderIn(t, tr.Route(), "", "FinalSHAGate", "AbsorbChecked", "ConflictAgent", "ReportSweep")
	if !appliedWrites(r.world, "baseAbsorbed") {
		t.Errorf("applied %v: a resolved conflict did not record baseAbsorbed", wftest.Applied(r.world))
	}
	noUnchecked(t, tr)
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
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "git", "merge", "git merge: CONFLICT (content) in a.go")
	tr := r.run(t, Options{Autonomous: true}, script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		exhaust(2, wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false})))...)
	// Two attempts and the autonomous delegated one, each refused refusedSubmissions times.
	assertConflictAttempts(t, tr, 3, 3*refusedSubmissions, 3)
	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled (route %v)", tr.Terminal(), tr.Route())
	}
	if routeHas(tr, "ReportSweep") {
		t.Errorf("route %v: an unresolved conflict reached the sweep", tr.Route())
	}
	if appliedWrites(r.world, "baseAbsorbed") {
		t.Errorf("applied %v: baseAbsorbed recorded for an absorb that did not land", wftest.Applied(r.world))
	}
	noUnchecked(t, tr)
}

// Const(2) is two unsuccessful attempts, rather than two retries after the
// initial dispatch. A refused false is retained in the journal for redispatch.
func TestConflictFalseThenTrueRetries(t *testing.T) {
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "git", "merge", "git merge: CONFLICT (content) in a.go")
	steps := script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		exhaust(0, wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false}))[:refusedSubmissions],
		wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: true}), reportSteps())
	tr := r.run(t, Options{Autonomous: true}, steps...)
	assertConflictAttempts(t, tr, 2, refusedSubmissions, 1)
	if tr.Terminal() != "Done" || !routeHas(tr, "ReportSweep") {
		t.Fatalf("terminal %q route %v: want sweep after retry succeeds", tr.Terminal(), tr.Route())
	}
	if !appliedWrites(r.world, "baseAbsorbed") {
		t.Error("successful retry did not record baseAbsorbed")
	}
	noUnchecked(t, tr)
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
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "bd", "close", "bd close: database is locked")
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(), roastRound(Converged, 0, topReport1))
	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled (route %v)", tr.Terminal(), tr.Route())
	}
	if !routeHas(tr, "AbsorbChecked") || routeHas(tr, "ConflictAgent") || routeHas(tr, "ReportSweep") {
		t.Errorf("route %v: want AbsorbChecked, then the stall, and no ConflictAgent or ReportSweep", tr.Route())
	}
	noUnchecked(t, tr)
}

// The adapter error of a failed edge effect reaches the blocker bead and the
// triage prompt, not only the generic reason.
func TestEdgeCheckErrorReachesTheBlocker(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.FailApply(w, "bd", "close", "bd close: database is locked")
	steps := append(taskScript(headH1), wftest.SubmitAt("Triage", codeTriageOut{Verdict: triageEscalate}))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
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

// unchecked lists the transitions that took a failed edge effect into a state
// that does not check it, as "<from> -> <to>: <failure>".
func unchecked(t *testing.T, tr *wftest.Trace) []string {
	t.Helper()
	var out []string
	for _, r := range records(tr, wf.JournalTransition) {
		var d wf.TransitionData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.UncheckedFailure != "" {
			out = append(out, r.State+" -> "+d.To+": "+d.UncheckedFailure)
		}
	}
	return out
}

// The exemptions in leftUnchecked: a failed tree dump, codeBuckets write or
// Launch line does not stop the run (the next reader reports the missing file
// itself), and the engine journals it as an unchecked failure, which is what
// the eval verifier fails a run on. Each test fails one and pins both halves.
func TestTreeDumpFailureIsJournaledUnchecked(t *testing.T) {
	steps := append(designThroughCoverage(),
		roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", stepBackLocal()),
		wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(Converged, 0, "/records/demo-roast-design-2.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}),
	)
	w := designWorld(bd.Issue{ID: "l1"})
	// The first dump rides Decompose's checked edge (DecomposeChecked stops the
	// design on it); every later one rides an exempt edge, and fails.
	wftest.Exit(w, 1, "bash", "-c", treeDumpScript)
	wftest.ExitOnce(w, 0, "bash", "-c", treeDumpScript)
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("terminal %q, want DesignReady (route %v)", tr.Terminal(), tr.Route())
	}
	if got := unchecked(t, tr); len(got) == 0 || !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "shell.run") }) {
		t.Errorf("unchecked failures %v: want the failed tree dump journaled", got)
	}
}

func TestRunBucketsFailureIsJournaledUnchecked(t *testing.T) {
	r := newTopRun(t)
	r.verdictClean(topReport1)
	wftest.Exit(r.world, 1, "bash", "-c", runBucketsScript)
	tr := r.run(t, Options{Autonomous: true}, happySteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done (route %v)", tr.Terminal(), tr.Route())
	}
	if got := unchecked(t, tr); !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "-> ReportCollect: shell.run") }) {
		t.Errorf("unchecked failures %v: want the failed codeBuckets write on the edge into ReportCollect", got)
	}
}

func TestTaskSweepFailureIsJournaledUnchecked(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 2, "bash", "-c", taskSweepScript)
	steps := append(taskScript(headH1), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := unchecked(t, tr); !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "Finish -> Sweep: shell.run") }) {
		t.Errorf("unchecked failures %v: want the failed task-worktree sweep journaled", got)
	}
}

func TestProgressLaunchFailureIsJournaledUnchecked(t *testing.T) {
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Exit(w, 1, "bash", "-c", progressLaunchScript)
	steps := append(taskScript(headH1), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if got := unchecked(t, tr); !slices.ContainsFunc(got, func(s string) bool { return strings.Contains(s, "shell.run") }) {
		t.Errorf("unchecked failures %v: want the failed Launch line journaled", got)
	}
}

// A durable refusal survives coordinator loss without resetting its budget or
// dropping the prior false submission needed by the next conflict agent.
func TestConflictFalseRetrySurvivesResume(t *testing.T) {
	r := newTopRun(t)
	r.verdictClean(topReport1)
	movedBase(r)
	wftest.FailApply(r.world, "git", "merge", "CONFLICT")
	refused := wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false})
	tr := r.run(t, Options{Autonomous: true}, script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
		exhaust(0, refused)[:refusedSubmissions], // the first attempt's last refusal spends it
		wftest.CrashAt(wf.JournalRefused), wftest.Resume(),
		exhaust(1, refused))...) // the second attempt and the autonomous delegated one
	assertConflictAttempts(t, tr, 3, 3*refusedSubmissions, 3)
	if len(tr.Crashes()) != 1 || tr.Terminal() != "StopStalled" || routeHas(tr, "ReportSweep") || appliedWrites(r.world, "baseAbsorbed") {
		t.Errorf("crashes=%v terminal=%s route=%v: want durable refusal then exhaustion", tr.Crashes(), tr.Terminal(), tr.Route())
	}
	noUnchecked(t, tr)
}
