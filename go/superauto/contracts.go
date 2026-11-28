// Package superauto is super-auto (superpowers@34fd607, release 6.8) written against the wf API: a top-level definition composing sub-definitions for super-design, super-roast, super-code, the redesign cycle and the phase-7 finish. State mapping to lane A §3 is in each file's comments.
//
// This file is the seam: the run options, the run-state artifact types and
// path templates, and one input type, result type, outcome Enum and terminal
// marker set per sub-definition. Sub-definition files (roast.go, redesign.go,
// design.go, code.go, finish.go) start as stubs built by stubChild and are
// replaced in place by their implementing tasks; the exported names here do
// not change when they are.
package superauto

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Options are the typed run options of super-auto (lane A §3 P4, flags).
//
// Owns: the four flags a run resolves once at P4, as typed fields. They are
// declared with wf.Options[Options] on the top-level Def and travel into
// every Sub through its input's Options field.
// Does not: carry untyped flags or per-sub tuning; routes and policies read
// only these fields.
// Extend by: a new option is a field here.
type Options struct {
	RequireObligation bool `json:"requireObligation,omitempty"`
	Autonomous        bool `json:"autonomous"`    // answer policy-answerable gates from the AutonomyPolicy
	PlanOneShot       bool `json:"planOneShot"`   // super-design Mode B: one design pass, no plan review round
	SkipPlanRoast     bool `json:"skipPlanRoast"` // write the skipped token instead of S2 roast-design
	SkipCodeRoast     bool `json:"skipCodeRoast"` // skip S4 roast-code and the fix loop
	// Scouts picks the model families a roast's scouts run on: unset or
	// "same", the coordinator's own; "both", also the other family's (each
	// lane once per family, its findings tagged with the family).
	Scouts ScoutFamilies `json:"scouts,omitempty"`
	// RunBrief gives the implementers, reviewers, fixers and roast agents the
	// run brief: the person's request verbatim under a fixed ceiling
	// (sw-a564). Off by default while it is measured.
	RunBrief bool `json:"runBrief,omitempty"`
}

// ScoutFamilies is the roast scouts option: "" or ScoutsSame, or ScoutsBoth.
type ScoutFamilies string

const (
	ScoutsSame ScoutFamilies = "same"
	ScoutsBoth ScoutFamilies = "both"
)

// UnmarshalJSON refuses a value outside the set, so a mistyped --options
// file stops the run at its start instead of silently roasting one family.
func (s *ScoutFamilies) UnmarshalJSON(b []byte) error {
	var v string
	if err := json.Unmarshal(b, &v); err != nil {
		return fmt.Errorf("scouts: %w", err)
	}
	switch ScoutFamilies(v) {
	case "", ScoutsSame, ScoutsBoth:
		*s = ScoutFamilies(v)
		return nil
	}
	return fmt.Errorf("scouts %q: want %q or %q", v, ScoutsSame, ScoutsBoth)
}

// scopeGraderInput binds [SCOPE_GRADER] for the prompts whose caller-scoped
// proposal section applies only under scope grading. Scope mode is fixed when
// the definition is built, not carried in the run input, so the prompt learns
// it from this binding.
func scopeGraderInput(enabled bool) wf.Input {
	if enabled {
		return wf.Bound("SCOPE_GRADER", "on")
	}
	return wf.Bound("SCOPE_GRADER", "off")
}

// scopeRequestFor enables caller-scoped grading without adding fields to
// the child inputs already pinned by historical run journals.
func scopeRequestFor(d *wf.Def, mode []bool) (bool, func(wf.Ctx) string) {
	if len(mode) == 0 || !mode[0] {
		return false, func(wf.Ctx) string { return "" }
	}
	goal := d.Param("goal")
	return true, func(c wf.Ctx) string { return c.Param(goal) }
}

// Phase is a run.md `phase:` token (lane A §3: states are phase tokens).
type Phase string

// The run.md phase tokens, in run order.
const (
	PhaseDesign      Phase = "design"       // S1
	PhaseRoastDesign Phase = "roast-design" // S2
	PhaseCode        Phase = "code"         // S3
	PhaseRoastCode   Phase = "roast-code"   // S4
	PhaseFixLoop     Phase = "fix-loop"     // S5
	PhaseReport      Phase = "report"       // S6
	PhaseFinish      Phase = "finish"       // S7
	PhaseDone        Phase = "done"         // S8
)

// Phases lists every phase token in run order.
var Phases = []Phase{PhaseDesign, PhaseRoastDesign, PhaseCode, PhaseRoastCode, PhaseFixLoop, PhaseReport, PhaseFinish, PhaseDone}

// ---------------------------------------------------------------- run-state artifacts
//
// Artifacts pass by reference (wf.Ref[T]); the structs below are the content
// types a consumer reads with wf.Read. Path templates use {slug}, {mode},
// {round}, {loop}, {cycle}; run.md-resident records use a "#fragment" of
// RunMDPath. File names follow lane A §3 and dossiers D1/D2.

// PlanWorkspacePath is super-code's plan workspace, relative to the records
// root: the directory its scripts and `report-status --collect --workspace`
// know, and where the final review's bundle `final-review-<invocationId>.md` lives.
const PlanWorkspacePath = "sdd/{epic}-plan"

// Run-record path templates, all relative to the run's records root; consumers
// compose them with inRecords. SpecPath is the one exception: a spec is a
// committed product file, relative to the integration worktree (inWorktree).
const (
	RunMDPath       = "run.md"
	SpecDirPath     = "docs/superpowers/specs/{slug}"
	SpecPath        = SpecDirPath + "/{slug}-design.md"
	RoastReportPath = "{slug}-roast-{mode}-{round}.md"
	// RoastReportJSONPath is the typed RoastReportResult beside the rendered
	// report: the fix loop reads it, never the markdown.
	RoastReportJSONPath = "{slug}-roast-{mode}-{round}.report.json"
	// RoastReportViewPath and FinalReviewViewPath are each rendered report's
	// reader view (ReportView), written before the markdown: report-verdict
	// and findings-ledger read it, never the markdown (sw-y7pu slice 6d).
	RoastReportViewPath = "{slug}-roast-{mode}-{round}.view.json"
	FinalReviewViewPath = PlanWorkspacePath + "/final-review-{invocationId}.view.json"
	FindingsLedgerPath  = "findings-ledger-{loop}.md"
	PunchListPath       = "{slug}-roast-{mode}-{round}-punch-list.json"
	StepBackPath        = "{slug}-roast-{mode}-{round}-step-back.md"
	ScopeFilterPath     = "scopeFilter-round-{round}.json"
	ScopeOutPath        = "scopeFilter-round-{round}.txt"
	AmendPath           = "amend-{loop}-{cycle}.json"
	FinalReviewPath     = PlanWorkspacePath + "/final-review-{invocationId}.md"
	ReportPath          = "report.md"
	EpicRecordPath      = RunMDPath + "#epic"
	BaseRecordPath      = RunMDPath + "#base"
	WorktreeRecordPath  = RunMDPath + "#integrationWorktree"
	CodeLedgerPath      = RunMDPath + "#codeBuckets"
	CleanupFactsPath    = RunMDPath + "#cleanup"
)

// treePath is a product path read in the run's tree: {workdir} is the integration
// worktree while it exists, and the base checkout once cleanup removed it. Run
// records are never read here; they live under {records} (inRecords).
func treePath(p string) string { return "{workdir}/" + p }

// RunMD is run.md, the single committed state file (D1 §2).
//
// Owns: the phase token, the monotone round and redesign counters, the loop
// exit markers and the identity fields every phase needs.
// Does not: hold the records that have their own artifact (epic, base,
// worktree, ledgers) beyond the values a resume reads first.
// Extend by: a new run.md field is a field here.
type RunMD struct {
	Slug                  string `json:"slug"`
	Branch                string `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	RunTag                string `json:"runTag"`
	Phase                 Phase  `json:"phase"`
	RoastDesignRound      int    `json:"roastDesignRound"`     // never reset
	RoastCodeRound        int    `json:"roastCodeRound"`       // never reset
	RedesignCyclesDesign  int    `json:"redesignCyclesDesign"` // never reset; budget <= 2
	RedesignCyclesCode    int    `json:"redesignCyclesCode"`   // never reset; budget <= 2
	RoastCodeExit         string `json:"roastCodeExit"`
	RoastCodeCapped       bool   `json:"roastCodeCapped"`
	RoastDesignCapped     bool   `json:"roastDesignCapped"`
	DesignReview          string `json:"designReview"` // "pending" or "approved" while at the design-review gate
	SkippedPlanRoastToken bool   `json:"skippedPlanRoastToken"`
}

// Spec is the committed design spec (S1 output).
type Spec struct {
	Goal string `json:"goal" maxlen:"1400"`
}

// EpicRecord is the root epic super-design filed (the run.md `epic:` line).
type EpicRecord struct {
	ID string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000"`
}

// BaseRecord is the base branch and merge-base commit observed at P5.
type BaseRecord struct {
	Branch string `json:"base"` // binds {base}
	Commit string `json:"commit"`
	// Worktree is the integration worktree path; it binds {integrationWorktree}.
	Worktree string `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	// Workdir is the same path under the name the Engine reserves: it binds
	// {workdir}, so every agent, command and tree read after P5 resolves in the
	// integration worktree.
	Workdir string `json:"workdir"`
}

// WorktreeRecord is the integration worktree (P5) super-code is passed explicitly.
type WorktreeRecord struct {
	Path   string `json:"path"`
	Branch string `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
}

// FindingsLedger is findings-ledger-{loop}.md: per-key status across rounds.
type FindingsLedger struct {
	Loop          LoopKind `json:"loop" pattern:"^[a-z][a-z0-9-]*$"`
	Path          string   `json:"path"`
	BlockingCount int      `json:"blockingCount"`
	Degraded      bool     `json:"degraded"`
}

// RoastReport is one super-roast report ({slug}-roast-{mode}-{round}.md).
type RoastReport struct {
	Mode     RoastMode    `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
	Round    int          `json:"round"`
	Path     string       `json:"path"`
	Verdict  RoastVerdict `json:"verdict"`
	Head     string       `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"` // commit SHA the review covered (PR mode)
	Coverage string       `json:"coverage"`                                     // "full" or "unknown"
}

// PunchList is the in-scope findings derived from scope-dispositions.
type PunchList struct {
	Path string `json:"path"`
}

// StepBackRecord is the validated step-back decision (step-back-check exit 0).
type StepBackRecord struct {
	Path     string `json:"path"`
	Decision string `json:"decision"` // "local" or "redesign"
}

// ScopeFilter is the scope-filter record (the filter result as filed, ScopeFilterPath).
type ScopeFilter struct {
	Path string `json:"path"`
}

// AmendRecord is a redesign cycle's amend record (amend-check exit 0).
type AmendRecord struct {
	Loop  LoopKind `json:"loop" pattern:"^[a-z][a-z0-9-]*$" maxlen:"1000"`
	Cycle int      `json:"cycle"`
}

// CodeLedger is the authoritative structured codeBuckets result, separate from progress.md.
type CodeLedger struct {
	Completed    []string `json:"completed"`
	Escalated    []string `json:"escalated"`
	PendingRetry []string `json:"pendingRetry"`
	Parked       []string `json:"parked"`
	Closed       int      `json:"closed"`
	Blocked      int      `json:"blocked"`
	Deferred     int      `json:"deferred"`
	StopReason   string   `json:"stopReason"`
}

// FinalReport is report.md (S6 output, S7 input).
type FinalReport struct {
	Path   string `json:"path"`
	Status string `json:"status"` // the computed report-status line, never composed
}

// CleanupFacts are the facts the finisher gathers before removing resources.
type CleanupFacts struct {
	WorktreeClean    bool     `json:"worktreeClean"`
	ProcessesStopped bool     `json:"processesStopped"`
	Retained         []string `json:"retained"`
	// Workdir is where the steps after cleanup run: "." once the worktree is
	// removed, the worktree itself while it is kept. It binds {workdir}.
	Workdir string `json:"workdir"`
}

// ---------------------------------------------------------------- sub-definition seams
//
// Per sub-definition: input struct, result struct, outcome value type, the
// outcome slice, <x>Outcomes (the one Enum registration of the set), terminal
// marker types (one per outcome; parents map them with wf.OnExit[T]) and a
// constructor in <x>.go.

// RoastMode selects what super-roast reviews (S2 design, S4 PR).
type RoastMode string

// The super-roast modes.
const (
	ModeDesign RoastMode = "design"
	ModePR     RoastMode = "pr"
)

// RoastVerdict is a super-roast round's outcome.
type RoastVerdict string

// The super-roast verdicts.
const (
	Converged    RoastVerdict = "converged"
	NotConverged RoastVerdict = "not-converged"
	Capped       RoastVerdict = "capped"
	Degraded     RoastVerdict = "degraded"
)

// RoastDegradedQualifier is the engine's qualifier on a roast result the
// reporter's fallback produced: it confirms nothing because the reporter
// failed, so no consumer may read its empty findings as clean.
const RoastDegradedQualifier = string(Degraded)

// RoastVerdicts lists every RoastVerdict.
var RoastVerdicts = []RoastVerdict{Converged, NotConverged, Capped, Degraded}

func roastOutcomes(d *wf.Def) wf.Enum[RoastVerdict] {
	return wf.NewEnum(d, "roast-verdict", RoastVerdicts...)
}

// ReadinessSource names where a PR round's review readiness comes from.
type ReadinessSource string

// The readiness sources. The empty value is ReadinessRunBacked.
const (
	// ReadinessRunBacked: the round assembles the captured range itself and
	// derives readiness from the assembly (superauto's code roast).
	ReadinessRunBacked ReadinessSource = "run-backed"
	// ReadinessStandalone: no run produced the range (superroast mode=pr);
	// readiness derives from the range's git diff.
	ReadinessStandalone ReadinessSource = "standalone"
)

// orRunBacked normalizes the empty source to run-backed.
func (s ReadinessSource) orRunBacked() ReadinessSource {
	if s == "" {
		return ReadinessRunBacked
	}
	return s
}

// RoastInput is the input of the super-roast sub-definition (S2, S4).
type RoastInput struct {
	// SinglePass allows a clean standalone review to converge without a prior fix round.
	SinglePass bool                `json:"singlePass,omitempty"`
	Mode       RoastMode           `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
	Readiness  ReadinessSource     `json:"readinessSource,omitempty"` // empty = run-backed
	Target     wf.Ref[Spec]        `json:"target"`
	Head       string              `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Iteration  int                 `json:"round"`
	EpicID     string              `json:"epic" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Prior      wf.Ref[RoastReport] `json:"prior"`
	PunchList  wf.Ref[PunchList]   `json:"punchList"`
	Run        wf.Ref[RunMD]       `json:"run"`
	Options    Options             `json:"options"`
	Cap        int                 `json:"cap"` // the caller's iteration cap (D3 invariant 16)
	// Disposition is the caller's fix-loop record: the earlier rounds'
	// confirmed findings (the previous RoastResult.Disposition) and the keys
	// its fixer's typed result names as applied or a deferral record covers.
	// Empty means a first round: every confirmed finding is open.
	Disposition FindingDisposition `json:"disposition"`
	// Profile is the optional environment profile the caller supplied for the
	// reporter and the report header; empty means the reporter infers it.
	// superroast threads its profile param here; superauto sets none.
	Profile string `json:"profile,omitempty"`
	// Delta is the changed spec sections of a delta amend roast (ModeDesign):
	// scouts review only these, and the judge filter judges only the groups
	// anchored in them or new to the ledger. Empty means a full-spec roast.
	Delta []string `json:"delta,omitempty"`
	// Cycle opts a later run-backed code or amendment round into provenance.
	Cycle *RoastCycle `json:"cycle,omitempty"`
	// Source is the ledger Source the round's confirmed findings are merged
	// under at the round exit: design-roast, amend-roast or code-roast. The
	// caller names it and nothing else of the merge; empty is a definition
	// error (the pre-flight fails), never a default.
	Source Source `json:"source,omitempty"`
}

// RoastCycle is the caller's frozen evidence for the reviewed fixes. Sections
// uses worktree-relative spec paths. Reviewed names the prior fixes requested
// of the scoped regression scout. Gap retains any missing cycle evidence.
type RoastCycle struct {
	Base     string              `json:"base"`
	Fixes    []string            `json:"fixes,omitempty"`
	Diff     string              `json:"diff,omitempty"`
	Sections map[string][]string `json:"sections,omitempty"`
	Reviewed []string            `json:"reviewed,omitempty"`
	Gap      string              `json:"gap,omitempty"`
}

type FindingProvenance string

const (
	ProvenanceRegression FindingProvenance = "regression"
	ProvenanceIntroduced FindingProvenance = "introduced-or-modified-this-cycle"
	ProvenanceEarlier    FindingProvenance = "earlier"
)

// RoundFinding is a panel confirmation in this round, under its canonical
// ledger identity. Missing provenance leaves the finding's severity intact.
type RoundFinding struct {
	ID         string            `json:"id"`
	Severity   string            `json:"severity"`
	Provenance FindingProvenance `json:"provenance,omitempty"`
	Evidence   string            `json:"evidence,omitempty"`
}

// ProfileSource says where a roast report's profile line came from.
//
// Owns: the closed set of origins of the header's profile: supplied by the
// caller, or inferred by the reporter.
// Does not: hold the profile text, or decide the origin from the reporter's
// output: Go sets it from whether RoastInput.Profile was set.
// Extend by: a new origin adds one value here and its suffix in
// renderRoastReport.
type ProfileSource string

const (
	ProfileSupplied ProfileSource = "supplied"
	ProfileInferred ProfileSource = "inferred"
)

// RoastResult is the result of the super-roast sub-definition.
type RoastResult struct {
	Verdict  RoastVerdict           `json:"verdict"`
	Blocking int                    `json:"blocking"`
	Report   wf.Ref[RoastReport]    `json:"report"`
	Findings wf.Ref[FindingsLedger] `json:"findings"`
	// ReviewedHead is the captured commit used for the review. It is empty
	// when the round did not commit its report and ledger record.
	ReviewedHead string `json:"reviewedHead,omitempty"`
	// Disposition is the input's record with this round's confirmed findings
	// added; the caller merges its fixer's settlement into it for the next
	// round's RoastInput.Disposition.
	Disposition FindingDisposition `json:"disposition"`
	// RoundFindings is set on the committed round's opt-in record. An empty
	// opted-in round yields [], and opt-out or an uncommitted round yields null.
	RoundFindings []RoundFinding `json:"roundFindings"`
	// ReviewInputsUnavailable is why a round's review inputs could not be
	// verified (its readiness provenance unavailable), on one line, when the
	// round degraded on those inputs (assemble-args exit 2); empty otherwise. The caller records it as roastCodeExit
	// `unavailable (<cause>)`.
	ReviewInputsUnavailable string `json:"reviewInputsUnavailable,omitempty"`
}

// Terminal markers of the super-roast sub-definition, one per RoastVerdict.
type (
	RoastConverged    struct{}
	RoastNotConverged struct{}
	RoastCapped       struct{}
	RoastDegraded     struct{}
)

// LoopKind names which fix loop a redesign cycle belongs to.
type LoopKind string

// The loop kinds.
const (
	LoopDesign              LoopKind = "design"
	LoopCode                LoopKind = "code"
	LoopRequirementConflict LoopKind = "requirement-conflict"
)

// RedesignOutcome is how a redesign cycle ended (S5.D).
type RedesignOutcome string

// The redesign outcomes.
const (
	Applied      RedesignOutcome = "applied"
	Aborted      RedesignOutcome = "aborted"
	Thrash       RedesignOutcome = "thrash"
	Unfiled      RedesignOutcome = "unfiled"
	ScopeUnfiled RedesignOutcome = "scope-unfiled"
)

// RedesignOutcomes lists every RedesignOutcome.
var RedesignOutcomes = []RedesignOutcome{Applied, Aborted, Thrash, Unfiled, ScopeUnfiled}

func redesignOutcomes(d *wf.Def) wf.Enum[RedesignOutcome] {
	return wf.NewEnum(d, "redesign-outcome", RedesignOutcomes...)
}

// RedesignInput is the input of the redesign-cycle sub-definition.
type RedesignInput struct {
	Conflict *ConflictAmendment `json:"conflict,omitempty"`
	Loop     LoopKind           `json:"loop" pattern:"^[a-z][a-z0-9-]*$"`
	Cycle    int                `json:"cycle"`
	Round    int                `json:"round"` // the caller's design roast rounds so far, after RoundBase
	// RoundBase is the carried design rounds the caller's numbering starts
	// after (spw-666): the amend roast's cap is counted from it.
	RoundBase int                    `json:"roundBase,omitempty"`
	EpicID    string                 `json:"epic" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Spec      wf.Ref[Spec]           `json:"spec"`
	Findings  wf.Ref[FindingsLedger] `json:"findings"`
	Run       wf.Ref[RunMD]          `json:"run"`
	Options   Options                `json:"options"`
	// IntegrationWorktree is the integration worktree path git reads run in.
	IntegrationWorktree string `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
}

// RedesignResult is the result of the redesign-cycle sub-definition.
type RedesignResult struct {
	ConflictVerified bool                `json:"conflictVerified,omitempty"`
	Outcome          RedesignOutcome     `json:"outcome"`
	Amend            wf.Ref[AmendRecord] `json:"amend"`
	// Base is the pre-amendment revision. Head is the last committed spec
	// change of the applied cycle, which can be empty for a no-op.
	Base string `json:"redesignBase,omitempty" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$"`
	Head string `json:"redesignHead,omitempty" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$"`
	// AmendRounds counts the dispatched scoped roast, including a dispatch
	// that emitted no report. A no-op and focused verification spend no
	// roast round.
	AmendRounds int `json:"amendRounds"`
	// Uncommitted says why an unfiled cycle committed no specs: "restored"
	// (scope grading stopped the checked amendment and its draft was
	// restored) or "quarantined" (the draft could not be restored). Empty
	// means the specs commit landed (sw-cl86).
	Uncommitted string `json:"uncommitted,omitempty" enum:"restored,quarantined"`
	// Filed names the tasks an unfiled cycle had already filed before it
	// stopped (IDs when they were read back, otherwise titles), and
	// Reopened the epic it reopened for them, so the hand-back accounts for
	// them (sw-cl86).
	Filed    []string `json:"filed,omitempty"`
	Reopened string   `json:"reopened,omitempty"`
}

// Terminal markers of the redesign sub-definition. Both unfiled outcomes
// leave through RedesignUnfiled.
type (
	RedesignApplied struct{}
	RedesignAborted struct{}
	RedesignThrash  struct{}
	// RedesignUnfiled: the specs commit landed but bead filing was exhausted;
	// run.md's redesign record stays specs-committed, which resume replays.
	RedesignUnfiled struct{}
)

// DesignOutcome is how super-design returned (S1, S2).
type DesignOutcome string

// The super-design outcomes.
const (
	DesignReadyOutcome          DesignOutcome = "ready"
	DesignReviewOutcome         DesignOutcome = "design-review"
	DesignCappedBlockingOutcome DesignOutcome = "capped-blocking"
	DesignStoppedOutcome        DesignOutcome = "stopped"
)

// DesignOutcomes lists every DesignOutcome.
var DesignOutcomes = []DesignOutcome{DesignReadyOutcome, DesignReviewOutcome, DesignCappedBlockingOutcome, DesignStoppedOutcome}

func designOutcomes(d *wf.Def) wf.Enum[DesignOutcome] {
	return wf.NewEnum(d, "design-outcome", DesignOutcomes...)
}

// DesignInput is the input of the super-design sub-definition.
type DesignInput struct {
	Goal    string        `json:"goal"`
	EpicID  string        `json:"epic" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"` // set only for a handed-in root epic
	Run     wf.Ref[RunMD] `json:"run"`
	Options Options       `json:"options"`
	// IntegrationWorktree is the integration worktree path git reads run in.
	IntegrationWorktree string `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	// RoundBase is the highest design-roast round the carried records hold
	// (a predecessor's), and CarriedReport that round's report: a successor
	// numbers its design rounds after it, and its first round's prior is it
	// (spw-666). The round budget stays this run's own. 0 and "" otherwise.
	RoundBase     int    `json:"roundBase,omitempty"`
	CarriedReport string `json:"carriedReport,omitempty"`
}

// DesignResult is the result of the super-design sub-definition.
type DesignResult struct {
	Outcome DesignOutcome          `json:"outcome"`
	EpicID  string                 `json:"epicId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Spec    wf.Ref[Spec]           `json:"spec"`
	Epic    wf.Ref[EpicRecord]     `json:"epic"`
	Ledger  wf.Ref[FindingsLedger] `json:"ledger"`
}

// Terminal markers of the super-design sub-definition, one per DesignOutcome.
type (
	DesignReady           struct{}
	DesignReview          struct{}
	DesignCappedBlocking  struct{}
	DesignStopped         struct{}
	DesignBaselineStopped struct{}
)

// CodeOutcome is super-code's stop reason (S3, S5.5).
type CodeOutcome string

// The super-code outcomes.
const (
	CodeDrainedOutcome            CodeOutcome = "drained"
	CodeBudgetOutcome             CodeOutcome = "budget"
	CodeOutageOutcome             CodeOutcome = "outage"
	CodeBlockedOutcome            CodeOutcome = "blocked"
	CodeStalledOutcome            CodeOutcome = "stalled"
	CodeConflictUnresolvedOutcome CodeOutcome = "requirement-conflict-unresolved"
)

// CodeOutcomes lists every CodeOutcome.
var CodeOutcomes = []CodeOutcome{CodeDrainedOutcome, CodeBudgetOutcome, CodeOutageOutcome, CodeBlockedOutcome, CodeStalledOutcome, CodeConflictUnresolvedOutcome}

func codeOutcomes(d *wf.Def) wf.Enum[CodeOutcome] {
	return wf.NewEnum(d, "code-outcome", CodeOutcomes...)
}

// CodeInput is the input of the super-code sub-definition.
type CodeInput struct {
	EpicID         string                 `json:"epic" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Epic           wf.Ref[EpicRecord]     `json:"epicRecord"`
	WorktreePath   string                 `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Worktree       wf.Ref[WorktreeRecord] `json:"worktreeRecord"`
	RunTag         string                 `json:"runTag"`
	LedgerPath     string                 `json:"ledger"`       // structured run.md#codeBuckets reference, never opened
	ProgressPath   string                 `json:"progressPath"` // real integration-worktree progress ledger
	InvocationID   string                 `json:"invocationId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	DeferSweep     bool                   `json:"deferSweep"`
	RootAcceptance string                 `json:"rootAcceptance"` // "super-code" (also the omitted default) or "caller"; independent of DeferSweep
	Options        Options                `json:"options"`
}

// TaskLanding identifies the diff accepted and merged for a task in this Code invocation.
type TaskLanding struct {
	ID     string            `json:"id"`
	Base   string            `json:"base"`
	Head   string            `json:"head"`
	Review TaskLandingReview `json:"review,omitzero"`
}

// TaskLandingReview binds the reviewer's verdict to the named fix attempt and
// the commit the reviewer saw. Fix or Rebase can land a different commit.
type TaskLandingReview struct {
	Entry      string      `json:"entry"`
	AttemptSeq int         `json:"attemptSeq"`
	Head       string      `json:"head"`
	Verdict    codeVerdict `json:"verdict"`
}

// CodeResult is the result of the super-code sub-definition.
type CodeResult struct {
	ConflictSummary string              `json:"conflictSummary,omitempty"`
	Outcome         CodeOutcome         `json:"outcome"`
	Ledger          wf.Ref[CodeLedger]  `json:"ledger"`
	Review          wf.Ref[FinalReview] `json:"review"`
	// Counts are the codeBuckets facts of the launch: tasks closed, blocked and
	// deferred as unique latest task identities, and the stop reason.
	Counts      CodeLedger        `json:"counts"`
	Sweep       string            `json:"sweep"`
	Measurement *SuiteMeasurement `json:"measurement,omitempty"`
	// Landings carries the accepted task diffs by ID across this invocation's rounds.
	Landings []TaskLanding `json:"landings,omitempty"`
	// ReviewVerdict is the review's verdict line ("not-run" when no review
	// ran): for a standalone run, verdictText of the computed readiness in
	// ReviewResult (ready flag, reasons); for a caller-owned run, the archived
	// markdown's findings gate, and the caller's Readiness decides ready.
	ReviewVerdict string `json:"reviewVerdict,omitempty"`
	// ReviewResult is the final review as typed data, findings on excluded
	// paths dropped; nil when no review ran. Standalone runs carry it after
	// Readiness, caller runs before (the caller owns the suite and collection
	// facts).
	ReviewResult *FinalReview `json:"reviewResult,omitempty"`
	// ReviewArg is the --review value of the real collect script: the review's
	// path, or the literal "none" when no review ran (6.8: never manufacture a
	// clean review). The script rejects an empty value.
	ReviewArg string `json:"reviewArg,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	// InvocationID is the id the launch ran under; it binds {invocationId} for
	// the report-status --collect that settles it.
	InvocationID string `json:"invocationId,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	// EpicID binds {epic} beside {invocationId} where the final review's path
	// (FinalReviewPath) is resolved after the launch.
	EpicID string `json:"epic,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
}

// Terminal markers of the super-code sub-definition, one per CodeOutcome.
type (
	CodeDrained            struct{}
	CodeBudget             struct{}
	CodeOutage             struct{}
	CodeBlocked            struct{}
	CodeStalled            struct{}
	CodeConflictUnresolved struct{}
)

// FinishOutcome is how the phase-7 finish ended.
type FinishOutcome string

// The finish outcomes.
const (
	FinishMergedOutcome FinishOutcome = "merged"
	FinishPROutcome     FinishOutcome = "pr"
	FinishKeptOutcome   FinishOutcome = "kept" // the branch kept: menu option 1 with no coordinator recorded
	// FinishHandedOffOutcome: the hand-off reached the recorded coordinator,
	// who lands the branch; the run neither merged nor pushed.
	FinishHandedOffOutcome FinishOutcome = "handed-off"
	FinishDiscardedOutcome FinishOutcome = "discarded"
	FinishStalledOutcome   FinishOutcome = "stalled"
)

// FinishOutcomes lists every FinishOutcome.
var FinishOutcomes = []FinishOutcome{FinishMergedOutcome, FinishPROutcome, FinishKeptOutcome, FinishDiscardedOutcome, FinishStalledOutcome, FinishHandedOffOutcome}

func finishOutcomes(d *wf.Def) wf.Enum[FinishOutcome] {
	return wf.NewEnum(d, "finish-outcome", FinishOutcomes...)
}

// FinishInput is the input of the phase-7 finish sub-definition.
type FinishInput struct {
	Report       wf.Ref[FinalReport]    `json:"report"`
	Branch       string                 `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	BaseBranch   string                 `json:"base"`
	Base         wf.Ref[BaseRecord]     `json:"baseRecord"`
	EpicID       string                 `json:"epic" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	WorktreePath string                 `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Worktree     wf.Ref[WorktreeRecord] `json:"worktreeRecord"`
	Outermost    bool                   `json:"outermost"`
	// Phase is the run.md phase the caller reached; gate I2 requires report.
	Phase Phase `json:"phase"`
	// Tip is the run branch's HEAD observed at report time, the commit the
	// report describes. It is not a head the final review recorded.
	Tip string `json:"tip" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	// Review is the final review after Readiness (computed, never the
	// agent's verdict). Human acceptance stays in the finish menu whatever
	// it says.
	Review FinalReview `json:"review"`
	// RequireLandedTip adds one condition to the root gate (RootGateOf): a
	// merge or pr closes the root only when the branch tip it landed is the
	// reported Tip. Standalone super-code sets it: its menu can sit parked
	// while the branch moves.
	RequireLandedTip bool    `json:"requireLandedTip"`
	Options          Options `json:"options"`
}

// FinishResult is the result of the phase-7 finish sub-definition.
type FinishResult struct {
	Outcome FinishOutcome        `json:"outcome"`
	Cleanup wf.Ref[CleanupFacts] `json:"cleanup"`
	// Workdir is where the caller's later steps run: "." once finish removed the
	// worktree, the worktree itself otherwise. It binds {workdir}.
	Workdir string `json:"workdir"`
	// RootAcceptance is the root gate's decision, run.md's root line: closed,
	// or open and why. A stalled finish reports it open with the stage that
	// stalled; empty when no menu answer reached the gate.
	RootAcceptance string `json:"rootAcceptance,omitempty"`
}

// Terminal markers of the finish sub-definition, one per FinishOutcome.
type (
	FinishMerged    struct{}
	FinishPR        struct{}
	FinishKept      struct{}
	FinishDiscarded struct{}
	FinishStalled   struct{}
	FinishHandedOff struct{}
)

// ---------------------------------------------------------------- stubs

// stubEnd declares one stub terminal and the agent edge to it.
type stubEnd[S, R any, V comparable] func(d *wf.Def, a *wf.Agent[S, V]) (V, wf.Edge[S])

// endAt makes the stub terminal with marker T, outcome o, reached on value v.
func endAt[T, S, R any, V comparable](v V, o wf.Outcome) stubEnd[S, R, V] {
	return func(d *wf.Def, a *wf.Agent[S, V]) (V, wf.Edge[S]) {
		t := wf.NewTerminal[T](d, o)
		wf.Yield(t, func(wf.Ctx) R { var r R; return r })
		return v, a.To(t, fmt.Sprint(v))
	}
}

// stubChild builds a minimal lint-clean child Def named "stub-"+name: one
// agent state S whose output is the outcome value, routed through the outcome
// Enum to one terminal per outcome, each yielding the zero R. The "stub-" name
// prefix is how sw-95n.10 asserts that no stub is reachable from the top-level
// Def.
func stubChild[S, I, R any, V comparable](name string, outcomes func(*wf.Def) wf.Enum[V], ends ...stubEnd[S, R, V]) wf.Child[I, R] {
	d := wf.New("stub-" + name)
	enum := outcomes(d)
	a := wf.NewAgent[S, V](d)
	cases := make([]wf.Case[S, V], len(ends))
	var first wf.Edge[S]
	for i, end := range ends {
		v, e := end(d, a)
		if i == 0 {
			first = e
		}
		cases[i] = wf.On(v, e)
	}
	a.Spec(wf.PromptText("stub "+name+": choose the outcome"), wf.Attempts(1, first))
	a.RouteCases(wf.Cases(func(v V) V { return v }, enum, cases...))
	return wf.Typed[I, R](d)
}

// ---------------------------------------------------------------- run result surface

// RunSurface says where a finished run's result lives in its journal. The eval
// verifier reads these names; it hardcodes none of them.
//
// Owns: the closed set of top-level terminals and the journaled fields that
// carry the epic id, the run branch and the finish outcome.
// Does not: read a journal; the verifier does.
// Extend by: a new result datum is a field here and a test in contracts_test.go.
type RunSurface struct {
	Terminals    []string // stopSet: the closed set of top-level terminals
	Success      string   // the terminal of a completed run
	EpicState    string   // the Sub whose child_settled result carries EpicField
	EpicField    string   // the epic id field of the Design result (DesignResult.EpicID)
	BranchParam  string   // the run branch is BranchPrefix + this param's value
	BranchPrefix string   // the run branch prefix
	KeptField    string   // the outcome field of the Finish child_settled result (FinishResult.Outcome)
}

// Surface returns the run result surface of the top-level definition.
func Surface() RunSurface {
	return RunSurface{
		Terminals:    slices.Clone(stopSet),
		Success:      "Done",
		EpicState:    "Design",
		EpicField:    "epicId",
		BranchParam:  "slug",
		BranchPrefix: topSkillBranchPrefix,
		KeptField:    "outcome",
	}
}

// ReviewExcludes is the one review-scope exclusion set: the globs of paths
// that are run artifacts, or vendored third-party trees, rather than code
// under review.
//
// Owns: the excluded globs and every rendering of them: reviewPathspec()
// (git `:(exclude,glob)` pathspecs for Go diff sites), reviewExcludeArgs() (the
// argv a definition passes to the review-scope scripts, one entry per glob) and
// ReviewExcluded (glob match used to drop typed findings on excluded paths).
// Hides: which paths are run artifacts.
// Does not: let any script or call site keep its own copy; shell diff sites
// receive the list as argv from the definition, Go diff sites append
// reviewPathspec().
// Extend by: a new exclusion is one entry in this list.
var ReviewExcludes = []string{"docs/superpowers/runs/**", ".superpowers/**", "evidence/**", "vendor/**", "third_party/**"}

// ScopeSummaryRoots are the excluded roots whose changes remain a scope fact:
// scope grading sees each changed root once, as a summary of its file count
// and line counts, never its text (sw-esqo). Each is a ReviewExcludes root.
var ScopeSummaryRoots = []string{"vendor", "third_party"}

// reviewPathspec renders ReviewExcludes as git exclude pathspecs, anchored at
// the top level so they mean the same from any directory (sw-tagk).
func reviewPathspec() []git.Pathspec {
	out := make([]git.Pathspec, len(ReviewExcludes))
	for i, g := range ReviewExcludes {
		out[i] = git.ExcludeGlob(form.MustParse[form.RepoGlob](g))
	}
	return out
}

// reviewExcludeArgs renders ReviewExcludes as script argv, one entry per glob.
func reviewExcludeArgs() []string { return slices.Clone(ReviewExcludes) }

// reviewExcludeFlags renders reviewExcludeArgs() as the repeatable `--exclude GLOB`
// options review-package, task-surface and assemble-args take.
func reviewExcludeFlags() []string {
	var out []string
	for _, g := range reviewExcludeArgs() {
		out = append(out, "--exclude", g)
	}
	return out
}

// reviewImportFlags are the options review-package and assemble-args take to
// bring the files a run patched under an imported tree back into review: the
// import-trees script, the tasks' declared patches and each summarized root
// (sw-n892).
func reviewImportFlags() []string {
	out := []string{"--import-trees", importTreesScript, "--declared-dir", inRecords(importPatchedDir)}
	for _, r := range ScopeSummaryRoots {
		out = append(out, "--import-root", r)
	}
	return out
}

// findingExcluded reports whether a finding on p is dropped: p is under
// ReviewExcludes and not under a summarized root. A finding inside an
// imported tree is kept, since review is shown only that tree's patched
// files (sw-n892).
func findingExcluded(p string) bool {
	return ReviewExcluded(p) && !inSummaryRoot(path.Clean(strings.TrimPrefix(p, "./")))
}

// reviewExcludeShell is reviewExcludeFlags() as shell words (sink.Argv), for
// prompt parameters a dispatched agent pastes into a script command line.
func reviewExcludeShell() string { return sink.Argv(reviewExcludeFlags()).Line() }

// ReviewExcluded reports whether a repo-relative path falls under
// ReviewExcludes. A trailing "/**" matches the directory's whole subtree.
func ReviewExcluded(p string) bool {
	p = path.Clean(strings.TrimPrefix(p, "./"))
	for _, g := range ReviewExcludes {
		if dir, ok := strings.CutSuffix(g, "/**"); ok {
			if p == dir || strings.HasPrefix(p, dir+"/") {
				return true
			}
		} else if m, _ := path.Match(g, p); m {
			return true
		}
	}
	return false
}
