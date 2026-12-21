package superauto

import (
	"encoding/json"
	"fmt"
	"path"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Options are the typed run options of superauto.
type Options struct {
	RequireObligation   bool          `json:"requireObligation,omitempty"`
	Autonomous          bool          `json:"autonomous"`
	PlanOneShot         bool          `json:"planOneShot"`
	SkipPlanRoast       bool          `json:"skipPlanRoast"`
	SkipCodeRoast       bool          `json:"skipCodeRoast"`
	SkipProductCritique bool          `json:"skipProductCritique,omitempty"`
	Scouts              ScoutFamilies `json:"scouts,omitempty"`
	RunBrief            bool          `json:"runBrief,omitempty"`
}

// ScoutFamilies selects which model families run roast scouts.
type ScoutFamilies string

const (
	ScoutsSame ScoutFamilies = "same"
	ScoutsBoth ScoutFamilies = "both"
)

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

// Phase identifies a coarse workflow phase.
type Phase string

const (
	PhaseDesign      Phase = "design"
	PhaseRoastDesign Phase = "roast-design"
	PhaseCode        Phase = "code"
	PhaseRoastCode   Phase = "roast-code"
	PhaseFixLoop     Phase = "fix-loop"
	PhaseReport      Phase = "report"
	PhaseFinish      Phase = "finish"
	PhaseDone        Phase = "done"
)

var Phases = []Phase{PhaseDesign, PhaseRoastDesign, PhaseCode, PhaseRoastCode, PhaseFixLoop, PhaseReport, PhaseFinish, PhaseDone}

// Run-record and worktree path templates.
const (
	RunMDPath           = "run.md"
	SpecDirPath         = "docs/superpowers/specs/{slug}"
	SpecPath            = SpecDirPath + "/{slug}-design.md"
	RoastReportPath     = "roast-{mode}-{round}.md"
	RoastReportJSONPath = "roast-{mode}-{round}.report.json"
	ReportPath          = "report.md"
	AssessmentPath      = "assessment.json"
	StatusSnapshotPath  = "status.json"
	HandbackPath        = "handback.md"
	DesignGateBriefPath = "design-gate-{visit}.md"
	DesignFeedbackPath  = "design-feedback-{visit}.md"
	DesignTrimSpecPath  = "design-trim-spec-{trimVisit}.md"
	LandInfraDiagPath   = "land-infra-{taskSlug}.txt"
	BaseRecordPath      = RunMDPath + "#base"
	WorktreeRecordPath  = RunMDPath + "#integrationWorktree"
	CleanupFactsPath    = RunMDPath + "#cleanup"
)

// Spec is a committed design spec reference.
type Spec struct {
	Goal string `json:"goal" maxlen:"1400"`
	Path string `json:"path,omitempty"`
}

// BaseRecord is the base branch, merge-base commit, and integration worktree.
// Field JSON tag "integrationWorktree" is part of the eval.py Workspace contract.
type BaseRecord struct {
	Branch   string `json:"base"`
	Commit   string `json:"commit"`
	Worktree string `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir  string `json:"workdir"`
}

// WorktreeRecord identifies the integration worktree and branch.
type WorktreeRecord struct {
	Path   string `json:"path"`
	Branch string `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
}

// ConflictGuarantee names one requirement and the guarantee it requires.
type ConflictGuarantee struct {
	Ref       string `json:"ref" maxlen:"2000" description:"The requirement reference or clause."`
	Guarantee string `json:"guarantee" maxlen:"2000" description:"The outcome that requirement demands."`
}

// RequirementConflict records an irreducible contradiction between two requirements.
type RequirementConflict struct {
	Requirements          []ConflictGuarantee `json:"requirements" description:"Two incompatible requirements with distinct refs and guarantees."`
	Condition             string              `json:"condition" maxlen:"2000" description:"The shared condition under which both guarantees collide."`
	SupportedCondition    string              `json:"supportedCondition" maxlen:"2000" description:"Where both guarantees can hold; distinct from condition."`
	ExceptionalLimitation string              `json:"exceptionalLimitation" maxlen:"2000" description:"What cannot be guaranteed under the conflicting condition."`
	DirectCheck           string              `json:"directCheck" maxlen:"2000" description:"The direct check or worked case establishing the incompatibility."`
}

func (r RequirementConflict) check() error {
	if len(r.Requirements) != 2 {
		return fmt.Errorf("requirementConflict needs exactly two requirements")
	}
	for i, req := range r.Requirements {
		if strings.TrimSpace(req.Ref) == "" || strings.TrimSpace(req.Guarantee) == "" {
			return fmt.Errorf("requirementConflict requirement %d needs non-empty ref and guarantee", i)
		}
	}
	if strings.TrimSpace(r.Requirements[0].Ref) == strings.TrimSpace(r.Requirements[1].Ref) {
		return fmt.Errorf("requirementConflict needs distinct requirement refs")
	}
	if strings.TrimSpace(r.Condition) == "" || strings.TrimSpace(r.DirectCheck) == "" {
		return fmt.Errorf("requirementConflict needs condition and directCheck")
	}
	if strings.TrimSpace(r.SupportedCondition) == "" || strings.TrimSpace(r.ExceptionalLimitation) == "" ||
		strings.EqualFold(oneLine(r.SupportedCondition), oneLine(r.Condition)) {
		return fmt.Errorf("requirementConflict needs distinct supportedCondition and exceptionalLimitation")
	}
	return nil
}

// ReportedConflict attributes a RequirementConflict to the stage or task that surfaced it.
type ReportedConflict struct {
	Source   string              `json:"source"`
	Conflict RequirementConflict `json:"conflict"`
}

// TaskSpec is one coarse implementation unit produced by Design / DesignRefine.
type TaskSpec struct {
	ID     string                   `json:"id" pattern:"^[A-Za-z][A-Za-z0-9_-]*$" maxlen:"64" description:"Short unique task ID (e.g. T1, T2)."`
	Title  string                   `json:"title" maxlen:"200" description:"Short task title."`
	Goal   string                   `json:"goal" maxlen:"4000" description:"Concrete implementation and verification goal."`
	Paths  []form.Of[form.RepoPath] `json:"paths" description:"Repository-relative paths this task owns or modifies."`
	After  []string                 `json:"after,omitempty" pattern:"^[A-Za-z][A-Za-z0-9_-]*$" maxlen:"64" description:"Optional IDs of prerequisite tasks that must land before this task starts."`
	Effort string                   `json:"effort,omitempty" pattern:"^(low|medium|)$" maxlen:"16" description:"Optional downward reasoning effort hint: low for mechanical scaffolding, wiring, config, or fixtures; omit (default medium) for standard or complex tasks."`
}

func normalizeTaskEffort(s string) string {
	switch v := strings.ToLower(strings.TrimSpace(s)); v {
	case "low", "medium":
		return v
	default:
		return ""
	}
}

func checkTaskEffort(s string) error {
	switch strings.TrimSpace(s) {
	case "", "low", "medium":
		return nil
	default:
		return fmt.Errorf("effort %q must be low, medium, or empty", s)
	}
}

// DesignPlan is the typed output of Design and DesignRefine.
type DesignPlan struct {
	SpecPath            *form.Of[form.RepoPath] `json:"specPath,omitempty" description:"Repository-relative path to the committed design spec file."`
	Summary             string                  `json:"summary" maxlen:"4000" description:"Concise summary of the design and task breakdown."`
	Tasks               []TaskSpec              `json:"tasks" description:"1 to 20 coarse implementation tasks; empty only when requirementConflict is set."`
	RequirementConflict *RequirementConflict    `json:"requirementConflict,omitempty" description:"Set only when the requirements contain an irreducible contradiction."`
}

func (p DesignPlan) SpecPathString() string {
	if p.SpecPath == nil || p.SpecPath.IsZero() {
		return ""
	}
	return p.SpecPath.String()
}

type DesignTrimDecision struct {
	Item        string `json:"item" maxlen:"400" description:"Task ID or introduced mechanism checked."`
	Requirement string `json:"requirement" maxlen:"600" description:"Specific original goal item, stated NFR, or named repository invariant it serves, or 'none' when unsupported."`
	Action      string `json:"action" pattern:"^(removed|kept)$" description:"'removed' if stripped from the spec and task DAG; 'kept' if retained with a reason."`
	Reason      string `json:"reason" maxlen:"1000" description:"Answer to whether the requirement would still be met if removed, and why the item was removed or kept."`
}

type DesignTrimResult struct {
	Plan          DesignPlan           `json:"plan" description:"Resulting DesignPlan (specPath, summary, tasks) after removing unsupported work or retaining it with a reason."`
	Decisions     []DesignTrimDecision `json:"decisions" description:"Per-item reverse-coverage decisions for each checked task and introduced mechanism."`
	Disagreements []string             `json:"disagreements,omitempty" maxlen:"1000" description:"Optional recorded disagreements when an item is disputed or kept despite weak support; never blocks continuation."`
}

// ---------------------------------------------------------------- roast contracts

type RoastMode string

const (
	ModeDesign RoastMode = "design"
	ModePR     RoastMode = "pr"
)

type RoastVerdict string

const (
	Converged    RoastVerdict = "converged"
	NotConverged RoastVerdict = "not-converged"
	Capped       RoastVerdict = "capped"
	Degraded     RoastVerdict = "degraded"
)

const RoastDegradedQualifier = string(Degraded)

var RoastVerdicts = []RoastVerdict{Converged, NotConverged, Capped, Degraded}

func roastOutcomes(d *wf.Def) wf.Enum[RoastVerdict] {
	return wf.NewEnum(d, "roast-verdict", RoastVerdicts...)
}

type RoastSeverity string
type RoastHeadlineVerdict string
type ProfileSource string

const (
	ProfileSupplied ProfileSource = "supplied"
	ProfileInferred ProfileSource = "inferred"
)

const (
	SeverityBlocking  RoastSeverity = "Blocking"
	SeverityShouldFix RoastSeverity = "Should-fix"
	SeverityNit       RoastSeverity = "Nit"
	SeverityFYI       RoastSeverity = "FYI"
)

type Obligation struct {
	Requirement string `json:"requirement" maxlen:"2000" description:"The stated requirement that could not be met."`
	Failure     string `json:"failure" maxlen:"2000" description:"The observed failure or contradiction."`
	DirectCheck string `json:"directCheck" maxlen:"2000" description:"The direct check establishing the obligation failure."`
}

func (o *Obligation) complete() bool {
	return o != nil && strings.TrimSpace(o.Requirement) != "" &&
		strings.TrimSpace(o.Failure) != "" && strings.TrimSpace(o.DirectCheck) != ""
}

type ReportFinding struct {
	FindingID string                   `json:"findingId,omitempty" maxlen:"2000" description:"Canonical finding ID filled by the workflow."`
	Severity  RoastSeverity            `json:"severity" maxlen:"1000" description:"Final severity after seat evidence and environment profile."`
	Location  string                   `json:"location" maxlen:"5000" description:"Location copied from the confirmed panel finding."`
	Paths     []form.Of[form.RepoPath] `json:"paths,omitempty" description:"Repository-relative paths filled by the workflow."`
	Lines     []FindingLines           `json:"lines,omitempty" description:"Line ranges filled by the workflow."`
	Claim     string                   `json:"claim" maxlen:"2600" description:"Confirmed panel claim."`
	Evidence  string                   `json:"evidence" maxlen:"6700" description:"Strongest seat evidence."`
	Votes     string                   `json:"votes,omitempty" maxlen:"1000" description:"Optional one-line seat tally."`
	FixShape  string                   `json:"fixShape,omitempty" maxlen:"1300" description:"Optional one-line advisory hint on fix shape."`
	LedgerID  string                   `json:"ledgerId,omitempty" maxlen:"1000" description:"Optional ledger ID matching a prior confirmed finding."`
}

type RoastReportResult struct {
	Verdict       RoastHeadlineVerdict `json:"verdict" maxlen:"1000" description:"Highest confirmed severity when any finding is confirmed, else clean."`
	Qualifiers    []string             `json:"qualifiers" maxlen:"1000" description:"Coverage qualifiers (empty array when none)."`
	Confirmed     []ReportFinding      `json:"confirmed" description:"Confirmed findings from settled current panels (empty array when none)."`
	Rejected      []string             `json:"rejected" maxlen:"7000" description:"One line per rejected finding (empty array when none)."`
	Nits          []string             `json:"nits" maxlen:"6500" description:"One line per unjudged Nit/FYI packet (empty array when none)."`
	Escalations   []string             `json:"escalations" maxlen:"4400" description:"One line per unverified, overflowed, or material-dissent packet (empty array when none)."`
	SeatAgreement string               `json:"seatAgreement" maxlen:"20000" description:"Seat agreement summary or 'not available'."`
	Delta         string               `json:"delta,omitempty" maxlen:"1000" description:"Iteration 2+ delta counts line."`
	PriorHistory  []string             `json:"priorHistory,omitempty" maxlen:"1000" description:"Optional statuses for earlier findings without current confirmation."`
	Notes         string               `json:"notes,omitempty" maxlen:"7800" description:"Optional free prose."`
	Profile       string               `json:"profile,omitempty" maxlen:"1900" description:"Environment profile judged against."`
	ProfileSource ProfileSource        `json:"profileSource,omitempty" maxlen:"1000" description:"Origin of profile (supplied or inferred)."`
}

type RoastReport struct {
	Mode     RoastMode    `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
	Round    int          `json:"round"`
	Path     string       `json:"path"`
	Verdict  RoastVerdict `json:"verdict"`
	Head     string       `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Coverage string       `json:"coverage"`
}

type FindingsLedger struct {
	Loop          string `json:"loop"`
	Path          string `json:"path"`
	BlockingCount int    `json:"blockingCount"`
	Degraded      bool   `json:"degraded"`
}

type FindingDisposition struct {
	Confirmed []ReportFinding `json:"confirmed,omitempty"`
	Applied   []string        `json:"applied,omitempty"`
	Deferred  []string        `json:"deferred,omitempty"`
	Unlanded  []string        `json:"unlanded,omitempty"`
}

type RoastInput struct {
	SinglePass        bool               `json:"singlePass,omitempty"`
	SingleJudge       bool               `json:"singleJudge,omitempty"`
	SingleScout       bool               `json:"singleScout,omitempty"`
	RoundCap          int                `json:"roundCap,omitempty"`
	Mode              RoastMode          `json:"mode" pattern:"^[a-z][a-z0-9-]*$"`
	SpecPath          string             `json:"specPath"`
	Worktree          string             `json:"worktree"`
	Base              string             `json:"base"`
	Head              string             `json:"head,omitempty"`
	Target            string             `json:"target"`
	Iteration         int                `json:"round"`
	PriorReport       string             `json:"priorReport,omitempty"`
	PriorPath         string             `json:"priorPath,omitempty"`
	PriorLedger       []RoastLedgerEntry `json:"priorLedger,omitempty"`
	PriorFindingLanes []string           `json:"priorFindingLanes,omitempty"`
	Options           Options            `json:"options"`
	Cap               int                `json:"cap"`
	MinSeverity       string             `json:"minSeverity,omitempty"`
	Profile           string             `json:"profile,omitempty"`
	Goal              string             `json:"goal,omitempty"`
	NFR               string             `json:"nfr,omitempty"`
	RegressionOnly    bool               `json:"regressionOnly,omitempty"`
	PrevRoastHead     string             `json:"prevRoastHead,omitempty" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$|^$"`
	PriorConfirmed    []ReportFinding    `json:"priorConfirmed,omitempty"`
	// Research (design mode, design-research arms only): the research mode,
	// the triage dossier, its committed path and the counter-spike budget.
	ResearchMode        string           `json:"researchMode,omitempty"`
	ResearchDossier     *ResearchDossier `json:"researchDossier,omitempty"`
	ResearchDossierPath string           `json:"researchDossierPath,omitempty"`
	SpikeCap            int              `json:"spikeCap,omitempty"`
}

type RoastLedgerEntry struct {
	ID       string   `json:"id"`
	Anchor   string   `json:"anchor"`
	Claim    string   `json:"claim"`
	Severity string   `json:"severity"`
	Status   string   `json:"status"`
	Keys     []string `json:"keys,omitempty"`
	Round    int      `json:"round"`
}

type RoastResult struct {
	Verdict        RoastVerdict       `json:"verdict"`
	Blocking       int                `json:"blocking"`
	ShouldFix      int                `json:"shouldFix"`
	ReviewedHead   string             `json:"reviewedHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	ReviewedBase   string             `json:"reviewedBase,omitempty" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	ReportPath     string             `json:"reportPath,omitempty"`
	ReportMarkdown string             `json:"reportMarkdown,omitempty"`
	Report         RoastReportResult  `json:"report"`
	PanelGaps      []string           `json:"panelGaps,omitempty"`
	LedgerEntries  []RoastLedgerEntry `json:"ledgerEntries,omitempty"`
	FindingLanes   []string           `json:"findingLanes,omitempty"`
	DegradedReason string             `json:"degradedReason,omitempty"`
	// Research holds the external facts and counter-spikes judge seats
	// verified (design-research arms only).
	Research []ResearchFinding `json:"research,omitempty"`
}

type (
	RoastConverged    struct{}
	RoastNotConverged struct{}
	RoastCapped       struct{}
	RoastDegraded     struct{}
)

// ---------------------------------------------------------------- design & code contracts

type DesignOutcome string

const (
	DesignReadyOutcome   DesignOutcome = "ready"
	DesignStoppedOutcome DesignOutcome = "stopped"
)

var DesignOutcomes = []DesignOutcome{DesignReadyOutcome, DesignStoppedOutcome}

type DesignGateAnswer string

const (
	DesignGateApprove DesignGateAnswer = "approve"
	DesignGateRevise  DesignGateAnswer = "revise"
	DesignGateAbort   DesignGateAnswer = "abort"
)

var DesignGateAnswers = []DesignGateAnswer{DesignGateApprove, DesignGateRevise, DesignGateAbort}

type DesignResult struct {
	Outcome  DesignOutcome `json:"outcome"`
	EpicID   string        `json:"epicId,omitempty"`
	SpecPath string        `json:"specPath,omitempty"`
	Summary  string        `json:"summary,omitempty"`
}

type CodeOutcome string

const (
	CodeDrainedOutcome CodeOutcome = "drained"
	CodeBlockedOutcome CodeOutcome = "blocked"
	CodeStalledOutcome CodeOutcome = "stalled"
)

// ProductDefect is one concrete, observable end-product defect found by
// exercising the built artifact end-to-end.
type ProductDefect struct {
	Severity    RoastSeverity            `json:"severity" pattern:"^(Blocking|Should-fix|Nit)$" description:"Defect severity: Blocking, Should-fix, or Nit."`
	Area        string                   `json:"area" maxlen:"200" description:"Short product area or user workflow affected."`
	Observed    string                   `json:"observed" maxlen:"2000" description:"Concrete behavior observed when exercising the built artifact end-to-end."`
	Expected    string                   `json:"expected" maxlen:"2000" description:"Expected behavior required by GOAL and its stated quality bar."`
	FixGuidance string                   `json:"fixGuidance" maxlen:"2000" description:"Actionable guidance for fixing the defect in the implementation."`
	Paths       []form.Of[form.RepoPath] `json:"paths,omitempty" description:"Optional repository-relative paths likely involved."`
}

// ProductCritiqueOutput is the typed output of ProductCritique.
type ProductCritiqueOutput struct {
	Verdict string          `json:"verdict" pattern:"^(pass|revise)$" description:"'pass' when the built artifact meets GOAL and its quality bar with no Blocking or Should-fix defects; 'revise' otherwise."`
	Summary string          `json:"summary" maxlen:"4000" description:"Concrete summary of the end-to-end checks actually executed against the built artifact and overall assessment."`
	Defects []ProductDefect `json:"defects" description:"Concrete observable end-product defects found; must be non-empty when verdict is 'revise'."`
}

// ProductPolishOutput is the typed output of ProductPolish.
type ProductPolishOutput struct {
	Head        string `json:"head" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$" description:"Full lowercase commit SHA on your polish branch."`
	TestsPassed bool   `json:"testsPassed" description:"True only when the build (if configured), test suite, and end-to-end verification passed at head."`
	Summary     string `json:"summary" maxlen:"4000" description:"Concise summary of defects fixed, tests updated, and end-to-end verification."`
}

// ---------------------------------------------------------------- finish contracts

type FinishOutcome string

const (
	FinishMergedOutcome    FinishOutcome = "merged"
	FinishPROutcome        FinishOutcome = "pr"
	FinishKeptOutcome      FinishOutcome = "kept"
	FinishHandedOffOutcome FinishOutcome = "handed-off"
	FinishDiscardedOutcome FinishOutcome = "discarded"
	FinishStalledOutcome   FinishOutcome = "stalled"
)

var FinishOutcomes = []FinishOutcome{
	FinishMergedOutcome, FinishPROutcome, FinishKeptOutcome,
	FinishDiscardedOutcome, FinishStalledOutcome, FinishHandedOffOutcome,
}

func finishOutcomes(d *wf.Def) wf.Enum[FinishOutcome] {
	return wf.NewEnum(d, "finish-outcome", FinishOutcomes...)
}

type CleanupFacts struct {
	WorktreeClean    bool     `json:"worktreeClean"`
	ProcessesStopped bool     `json:"processesStopped"`
	Retained         []string `json:"retained"`
	Workdir          string   `json:"workdir"`
}

type FinishInput struct {
	Assessment   ReadinessAssessment `json:"assessment"`
	ReportPath   string              `json:"reportPath"`
	HandoffMsg   string              `json:"handoffMsg"`
	Branch       string              `json:"branch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	BaseBranch   string              `json:"base"`
	BeadOrEpicID string              `json:"beadOrEpicId,omitempty"`
	WorktreePath string              `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Tip          string              `json:"tip" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Options      Options             `json:"options"`
}

// FinishResult carries the fields eval.py reads: workdir, head, rootAcceptance.
type FinishResult struct {
	Outcome        FinishOutcome `json:"outcome"`
	Cleanup        CleanupFacts  `json:"cleanup"`
	Workdir        string        `json:"workdir"`
	Head           string        `json:"head"`
	RootAcceptance string        `json:"rootAcceptance,omitempty"`
}

type (
	FinishDone      struct{}
	FinishMerged    struct{}
	FinishPR        struct{}
	FinishKept      struct{}
	FinishDiscarded struct{}
	FinishStalled   struct{}
	FinishHandedOff struct{}
)

// ---------------------------------------------------------------- run surface

type RunSurface struct {
	Terminals    []string
	Success      string
	EpicState    string
	EpicField    string
	BranchParam  string
	BranchPrefix string
	KeptField    string
}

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

// ReviewExcludes lists globs of run artifacts and vendored trees excluded from PR review.
var ReviewExcludes = []string{"docs/superpowers/runs/**", ".superpowers/**", "evidence/**", "vendor/**", "third_party/**"}

func reviewPathspec() []git.Pathspec {
	out := make([]git.Pathspec, len(ReviewExcludes))
	for i, g := range ReviewExcludes {
		out[i] = git.ExcludeGlob(form.MustParse[form.RepoGlob](g))
	}
	return out
}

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

func oneLine(s string) string {
	return strings.Join(strings.Fields(s), " ")
}
