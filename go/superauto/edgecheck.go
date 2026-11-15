package superauto

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// EdgeAppliedLabel labels the edge an edge-check state takes when every effect
// on the edge into it applied.
const EdgeAppliedLabel = "edge effects applied"

// edgeChecked is what an edge-check state computes: whether an external effect
// on the edge that entered it failed.
type edgeChecked struct {
	Failed bool   `json:"failed"`
	Error  string `json:"error,omitempty"`
}

// edgeCheck builds the state that checks the outcome of the external effects on
// the edge into it: a Compute that declares wf.ChecksEdge, reads
// wf.EdgeOutcome and routes to ok when every effect applied, else to failed.
// Insert one where the target of an edge cannot check for itself (a terminal,
// an agent): the edge goes to the check, and the check goes on to the target.
//
// A failed or skipped effect on an edge is never fatal to the transition (the
// Engine takes the edge anyway), so without this check a failed bd.Close, a
// failed commit or a failed gh call would leave the run believing it happened;
// the eval verifier fails a run that took such an edge into a state that did
// not check.
func edgeCheck[S any](d *wf.Def, ok, failed wf.State) *wf.Compute[S, edgeChecked] {
	c := wf.NewCompute[S, edgeChecked](d, func(x wf.Ctx) (edgeChecked, error) {
		r := wf.EdgeOutcome(x)
		return edgeChecked{Failed: r.Failed(), Error: edgeError(r)}, nil
	})
	wf.ChecksEdge(c)
	failedEnum := wf.NewEnum(d, "edge-failed/"+reflect.TypeFor[S]().Name(), false, true)
	c.RouteCases(wf.Cases[S, edgeChecked](func(o edgeChecked) bool { return o.Failed }, failedEnum,
		wf.On(false, c.To(ok, EdgeAppliedLabel)),
		wf.On(true, c.To(failed, "an edge effect failed")),
	))
	return c
}

// edgeError is the failed effects of r as one line ("adapter.op outcome:
// error", joined by "; "), plus the count skipped after them; "" when every
// effect applied.
func edgeError(r wf.EdgeResult) string {
	var parts []string
	for _, e := range r.Effects {
		if e.Outcome == "failed" || e.Outcome == "unavailable" {
			parts = append(parts, fmt.Sprintf("%s.%s %s: %s", e.Adapter, e.Op, e.Outcome, e.Error))
		}
	}
	if r.Skipped > 0 {
		parts = append(parts, fmt.Sprintf("%d effect(s) skipped after it", r.Skipped))
	}
	return strings.Join(parts, "; ")
}

// The edge-check states. Each sits on the edge named in its comment; the table
// in edgecheck_test.go pins which edges carry one and where a failure goes.
type (
	// PrepareChecked: TaskPrepare to Implement (git.WorktreeAdd, the brief file).
	PrepareChecked struct{}
	// DiffChecked: Implement to Review (the diff file the reviewer reads).
	DiffChecked struct{}
	// CloseChecked: Close to TaskDone (bd.Close, worktree removal).
	CloseChecked struct{}
	// AlreadyChecked: Close to TaskAlready (bd.Close, worktree removal).
	AlreadyChecked struct{}
	// BlockerFiled: Blocker to Triage (bd.Create of the blocker bead).
	BlockerFiled struct{}
	// BlockerEdged: BlockerEdge to TaskBlocked (bd.DepAdd, and a reopen of a
	// bead cleared earlier: the held task blocked by its blocker bead).
	BlockerEdged struct{}
	// BlockerEdgedQuarantine: BlockerEdge to TaskQuarantined, the same effects.
	BlockerEdgedQuarantine struct{}

	// SuccessorCodeReset: ResumeDiscovery to Code on a successor's code entry
	// (the emptied sweep record).
	SuccessorCodeReset struct{}
	// SuccessorFinishReset: ResumeDiscovery to SweepPrepare on a successor's
	// finish entry (the emptied sweep record).
	SuccessorFinishReset struct{}
	// FreshSweepReset: ResumeDiscovery to Flags on the fresh path (the emptied
	// sweep record a successor that finds no worktree carries).
	FreshSweepReset struct{}
	// WorktreeChecked: Workspace to WriteRunMD (git.WorktreeAdd).
	WorktreeChecked struct{}
	// KeysFiled: StepKeys to StepLedger (the round's keys file, rendered from the roast result).
	KeysFiled struct{}
	// StepBackFiled: StepBackAgent to StepBack (the step-back file, rendered from the typed result).
	StepBackFiled struct{}
	// StepKeysFiled: the design loop's StepKeys to StepLedger (the round's keys file).
	StepKeysFiled struct{}
	// Step1Filed: the design loop's Step1 to StepCheck (the step-back file).
	Step1Filed struct{}
	// ScopeFiled: ScopeFilter to PunchProject (the round's JSON record and lines).
	ScopeFiled struct{}
	// FixFiled: FileFixBeads to FixWire (bd.UpdateStatus, bd.Create).
	FixFiled struct{}
	// FixWired: FixWire to the re-entry (bd.DepAdd).
	FixWired struct{}
	// RegressionFiled: RegressionItems to the regression pass (bd.Create).
	RegressionFiled struct{}
	// RegressionBlockedFiled: RegressionItems to the gate when re-entry is blocked (bd.Create).
	RegressionBlockedFiled struct{}
	// GateChecked: FinalSHAGate to the report sweep (the gate bead close, the phase write).
	GateChecked struct{}
	// AbsorbChecked: FinalSHAGate to the report sweep or the conflict agent
	// when the base moved (the gate bead close, the absorb git.Merge). Built in
	// superauto.go, not by edgeCheck: it has three ways out.
	AbsorbChecked struct{}

	// SweepReceiptChecked: ReportSweep to SweepMeasurement (the suite receipt).
	SweepReceiptChecked struct{}
	// SweepReportChecked: SweepMeasurementRead to ReportStatusSnapshot (record and facts).
	SweepReportChecked struct{}
	// ReadinessRecorded: ReportInputs to ReportHead (the computed readiness record).
	ReadinessRecorded struct{}
	// ReportWritten: ReportRender to ReportMeasurementGate (report.md).
	ReportWritten struct{}
	// FinalReviewWritten: FinalRev to ReviewShape (the rendered review markdown).
	FinalReviewWritten struct{}
	// SweepFixChecked: SweepMeasurementRead to SweepFix (record and facts).
	SweepFixChecked struct{}
	// SweepStalledChecked: invalid measurement or ineligible diagnosis to ReportStalled.
	SweepStalledChecked struct{}
	// SweepSettledChecked: SweepRepairSettled to SweepPrepare (settled repair record).
	SweepSettledChecked struct{}

	// KeyAbsChecked: KeyAbs to Decompose (git.Commit, the root epic).
	KeyAbsChecked struct{}
	// DecomposeChecked: Decompose to PromoReview (the filed tree).
	DecomposeChecked struct{}
	// ApplyChecked: ApplyPromo to the top split (the promotions).
	ApplyChecked struct{}
	// SweepChecked: Sweep to SweepWire (the sweep bead).
	SweepChecked struct{}
	// WireChecked: SweepWire to the roast offer (the sweep dependencies).
	WireChecked struct{}
	// DesignFixChecked: DesignFixClaims to the re-roast (the fixer's claims in
	// the ledger).
	DesignFixChecked struct{}
	// DesignFixItemsChecked: DesignFixItems to Fix (the work items file).
	DesignFixItemsChecked struct{}
	// AmendItemsChecked: AmendItems to Started (the work items file).
	AmendItemsChecked struct{}
	// AmendClaimsChecked: AmendClaims to BeadsFiled (the designer's claims).
	AmendClaimsChecked struct{}

	// FiledChecked: BeadsFiled to BeadsWire (bd.Create of the amend's beads).
	FiledChecked struct{}
	// WiredChecked: BeadsWire to the amend roast (bd.DepAdd between them).
	WiredChecked struct{}

	// MergeChecked: Merge to the cleanup stop (git.Merge of the branch into the base).
	MergeChecked struct{}
	// PRChecked: OpenPR to Disposition (gh pr create).
	PRChecked struct{}
	// RootClosed: RootAcceptance to ClearMarker (bd.Close of the root epic).
	RootClosed struct{}
)
