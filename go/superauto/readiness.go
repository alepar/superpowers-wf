package superauto

import (
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Severity values of a FinalReview finding.
const (
	SeverityBlocking  = "Blocking"
	SeverityShouldFix = "Should-fix"
	SeverityNit       = "Nit"
	SeverityFYI       = "FYI"
)

type ReviewSeverity string

var reviewSeverities = []ReviewSeverity{SeverityBlocking, SeverityShouldFix, SeverityNit, SeverityFYI}

// Acceptance states of a FinalReview, set by Readiness and never by the agent.
const (
	AcceptancePending = "pending"
	AcceptanceNA      = "n/a"
)

// notCheckedPrefix opens the result of a check the reviewer could not run.
const notCheckedPrefix = "not checked: "

// FinalReview is the final whole-epic review as structured JSON.
//
// Owns: the shape of the review. The agent returns a FinalReviewSubmission
// (Checks, Findings and Notes); Readiness fills Ready, ReadyReasons and
// Acceptance. CheckFinalReview is the wf.Checkf submission check that enforces
// required fields, closed enums and the check-result pattern.
// Does not: validate itself in wf/schema.go (that describes, it does not validate).
// Extend by: a new agent-returned field is a field here and a clause in
// CheckFinalReview; a new gate is a clause in Readiness.
type FinalReview struct {
	ObligationMode bool             `json:"obligationMode,omitempty"`
	Ready          bool             `json:"ready"`        // set by Readiness
	ReadyReasons   []string         `json:"readyReasons"` // set by Readiness: one per unmet gate
	Acceptance     ReviewAcceptance `json:"acceptance"`   // set by Readiness
	Checks         []ReviewCheck    `json:"checks"`
	Findings       []ReviewFinding  `json:"findings"`
	Notes          string           `json:"notes"`
}

// ReviewAcceptance is whether human acceptance follows the review.
type ReviewAcceptance struct {
	State  string `json:"state"` // AcceptancePending | AcceptanceNA
	Reason string `json:"reason"`
}

// ReviewCheck is one check the reviewer ran. Result is "pass", "fail" or
// "not checked: <reason>".
type ReviewCheck struct {
	Name   string `json:"name" maxlen:"1000" description:"The check you ran."`
	Result string `json:"result" maxlen:"1000" description:"pass, fail, or not checked: <reason> for a check you could not run."`
}

// ReviewFinding is one finding: the agent sets all four fields. The key is
// derived by FindingKey. Nothing writes deferrals yet (see FindingDeferral).
type ReviewFinding struct {
	LedgerAdmitted bool           `json:"ledgerAdmitted,omitempty" description:"Set by the workflow on a finding it resolves against an admitted ledger entry; leave it unset."`
	Obligation     *Obligation    `json:"obligation,omitempty" description:"When obligations are required, the evidence that this finding requires work: the requirement, the observed failure and the direct check attempted."`
	Severity       ReviewSeverity `json:"severity" maxlen:"1000" description:"Exactly one of Blocking, Should-fix, Nit or FYI."`
	// Path is the repo-relative file the finding is about, refused at the
	// submission when it is not one ("./a.go", "/abs", ".."): the finding's
	// key (FindingKey) holds it as recorded.
	Path   form.Of[form.RepoPath] `json:"path" description:"The repository-relative file the finding is about."`
	Title  string                 `json:"title" maxlen:"1000" description:"A short title that identifies the finding and stays stable across review rounds."`
	Detail string                 `json:"detail" maxlen:"4500" description:"The evidence for the finding and the fix you expect."`
	// LedgerID is set when the final review re-reports a finding the findings
	// ledger already holds open: the entry's id, cited from the ledger the
	// reviewer is given, so a reworded title keeps its identity. Empty for a
	// new finding.
	LedgerID string `json:"ledgerId,omitempty" pattern:"^(F[1-9][0-9]*|[0-9a-f]{12})?$" maxlen:"1000" description:"The id of the open or escalated findings-ledger entry on the same path that this finding re-reports; empty for a finding the ledger does not hold. Never set together with new."`
	// New marks a Blocking or Should-fix finding as not any open ledger entry
	// on its path: required when its path has one and it cites none.
	New bool `json:"new,omitempty" description:"True for a Blocking or Should-fix finding on a path with open ledger entries when it is none of them. Never set together with ledgerId."`
}

// FindingKey is a finding's identity across review rounds, derived from path
// and title.
func FindingKey(path form.Of[form.RepoPath], title string) string {
	return path.String() + "::" + strings.ToLower(strings.Join(strings.Fields(title), " "))
}

// FinalReviewSubmission is what the final-review agent returns: the declared
// output type of the step. It has no Ready, ReadyReasons or Acceptance, so an
// agent cannot set them; Go builds the FinalReview from it (Review) and
// Readiness fills those fields. Go's JSON decoding ignores unknown keys, so
// Check requires checks and findings to be present: a misspelled key leaves the
// slice nil and is refused instead of reading as a clean review.
type FinalReviewSubmission struct {
	Checks   []ReviewCheck   `json:"checks" description:"One entry per check you ran; use [] for none. A reply without it is refused."`
	Findings []ReviewFinding `json:"findings" description:"Your findings on code, tests, skills and prompts; use [] for none. A reply without it is refused."`
	Notes    string          `json:"notes" maxlen:"11000" description:"Free text for the coordinator, such as parked tasks, matched coverage dispositions and a missing sweep input; use an empty string for none."`
}

// Review is the FinalReview Go builds from the submission, before Readiness.
func (s FinalReviewSubmission) Review() FinalReview {
	return FinalReview{Checks: s.Checks, Findings: s.Findings, Notes: s.Notes}
}

// FinalReviewCheck is the submission Check of the final-review step.
func FinalReviewCheck() wf.Check[FinalReviewSubmission] {
	return wf.Checkf("final-review-schema", func(s FinalReviewSubmission, _ wf.Ctx) error { return CheckFinalReview(s) }).
		Accepts(FinalReviewSubmission{Checks: []ReviewCheck{{Name: "suite", Result: "pass"}}, Findings: []ReviewFinding{}}).
		Refuses(FinalReviewSubmission{}, "checks is required (use [] for none)")
}

// CheckFinalReview refuses a submission with a missing required field, a value
// outside a closed enum, or a malformed check result.
func CheckFinalReview(r FinalReviewSubmission) error {
	if r.Checks == nil {
		return fmt.Errorf("checks is required (use [] for none)")
	}
	if r.Findings == nil {
		return fmt.Errorf("findings is required (use [] for none)")
	}
	for i, c := range r.Checks {
		if strings.TrimSpace(c.Name) == "" {
			return fmt.Errorf("check %d has no name", i)
		}
		if !validCheckResult(c.Result) {
			return fmt.Errorf("check %q: result %q must be pass, fail or %q followed by a reason", c.Name, c.Result, notCheckedPrefix)
		}
	}
	for i, f := range r.Findings {
		switch {
		case !slices.Contains(reviewSeverities, f.Severity):
			return fmt.Errorf("finding %d: severity %q is not one of %v", i, f.Severity, reviewSeverities)
		case f.Path.IsZero():
			return fmt.Errorf("finding %d has no path", i)
		case strings.TrimSpace(f.Title) == "":
			return fmt.Errorf("finding %d has no title", i)
		case strings.TrimSpace(f.Detail) == "":
			return fmt.Errorf("finding %d has no detail", i)
		}
	}
	return nil
}

func validCheckResult(s string) bool {
	if s == "pass" || s == "fail" {
		return true
	}
	reason, ok := strings.CutPrefix(s, notCheckedPrefix)
	return ok && strings.TrimSpace(reason) != ""
}

// SuiteGreen is the suite gate fact. The suite command builds, so it covers
// the build too. Pass is the latest suite receipt's measurement; After is that
// receipt's after identity and Current a current CaptureSuiteIdentity
// observation.
type SuiteGreen struct {
	Pass    bool   `json:"pass"`
	After   string `json:"after"`
	Current string `json:"current"`
}

// Collection is the collection receipt {records}/collection.json.
type Collection struct {
	Complete bool     `json:"complete"`
	Missing  []string `json:"missing"`
}

// ScopeGate is one scope gate (see ScopeGateFrom).
type ScopeGate struct {
	Name   string `json:"name"`
	Met    bool   `json:"met"`
	Reason string `json:"reason"`
}

// FindingDeferral is a row of {records}/final-review-deferrals.json, keyed by
// FindingKey(path, title) of a review finding. Fix beads are not deferrals, and
// the roast fix loop writes none.
type FindingDeferral struct {
	Key   string `json:"key"`
	Issue string `json:"issue"`
}

// ReadinessFacts is the single input of Readiness besides the FinalReview.
// FinishFollows says whether the finish menu follows the review; it decides
// Acceptance and nothing else.
type ReadinessFacts struct {
	RequireObligation bool              `json:"requireObligation,omitempty"`
	AdmittedFindings  map[string]bool   `json:"-"`
	SuiteGreen        SuiteGreen        `json:"suiteGreen"`
	Collection        Collection        `json:"collection"`
	Deferrals         []FindingDeferral `json:"deferrals"`
	ScopeGates        []ScopeGate       `json:"scopeGates"`
	FinishFollows     bool              `json:"finishFollows"`
	// ParkedWork lists the work tasks still parked; FinishBuildRed is the
	// reason when the finish build stayed red, "" otherwise (spw-x5r).
	ParkedWork     []string `json:"parkedWork,omitempty"`
	FinishBuildRed string   `json:"finishBuildRed,omitempty"`
	// DesignGaps lists the gaps the design proceeded past (designGaps): a
	// graph gate line or a refused tracker write left in the task tree.
	DesignGaps []string `json:"designGaps,omitempty"`
	// DesignGapsUnreadable says why the gaps could not be read (a failed
	// listing, a ledger that cannot be read), one entry each: an unknown
	// count is not zero.
	DesignGapsUnreadable []string `json:"designGapsUnreadable,omitempty"`
	// ParkedFindings lists the Blocking and Should-fix findings the ledger
	// exit parked (scanFindingsLedger), each with its park reason: unfinished
	// work report-status counts too.
	ParkedFindings []string `json:"parkedFindings,omitempty"`
	// OpenFindings lists the live open Blocking and Should-fix findings of
	// the ledger (scanFindingsLedger): outstanding as well, and counted by
	// report-status as "findings open".
	OpenFindings []string `json:"openFindings,omitempty"`
	// ParkedFindingsUnreadable says why the findings ledger could not be
	// read, one entry each: an unknown count is not zero.
	ParkedFindingsUnreadable []string `json:"parkedFindingsUnreadable,omitempty"`
	// CoverageReasons names unmet coverage and failed reads of its records.
	CoverageReasons []string `json:"coverageReasons,omitempty"`
}

// Readiness returns review with Ready, ReadyReasons and Acceptance filled.
//
// Owns: the single decision of ready and its readyReasons, by combining
// checkable facts: the suite green at the current identity, every
// Blocking/Should-fix finding of the latest review deferred with a bd issue
// (no deferral writer yet; see FindingDeferral),
// the collection complete, every scope gate met, no work task parked, the
// finish build green, no design gap and no parked or open ledger finding. Ready is true exactly when
// no gate is unmet; each unmet gate adds one reason string.
// Hides: the gate list. A new gate is one clause in this function.
// Does not: read the agent's opinion, Acceptance or the checks (a pending
// acceptance or a "not checked" check never makes Ready false); human
// acceptance stays in the finish menu. No error crosses its boundary.
func Readiness(review FinalReview, f ReadinessFacts) FinalReview {
	reasons := []string{}
	if f.RequireObligation {
		review.Findings = slices.Clone(review.Findings)
		for i := range review.Findings {
			review.Findings[i].LedgerAdmitted = f.AdmittedFindings[review.Findings[i].LedgerID]
		}
	}
	switch s := f.SuiteGreen; {
	case !s.Pass:
		reasons = append(reasons, "suite is not green")
	case s.After == "" || s.After != s.Current:
		reasons = append(reasons, fmt.Sprintf("suite green at %q, not at the current tree %q", s.After, s.Current))
	}
	for _, fd := range unresolvedFindings(review, f.Deferrals) {
		if f.RequireObligation && !fd.Obligation.complete() && !fd.LedgerAdmitted {
			continue
		}
		reasons = append(reasons, fmt.Sprintf("%s finding unresolved: %s (%s)", fd.Severity, fd.Title, fd.Path))
	}
	if !f.Collection.Complete {
		if len(f.Collection.Missing) == 0 {
			reasons = append(reasons, "collection incomplete")
		}
		for _, m := range f.Collection.Missing {
			reasons = append(reasons, "collection missing cluster "+m)
		}
	}
	for _, g := range f.ScopeGates {
		if !g.Met {
			reasons = append(reasons, fmt.Sprintf("scope gate %s unmet: %s", g.Name, g.Reason))
		}
	}
	for _, p := range f.ParkedWork {
		reasons = append(reasons, "work task parked: "+p)
	}
	if f.FinishBuildRed != "" {
		reasons = append(reasons, f.FinishBuildRed)
	}
	for _, g := range f.DesignGaps {
		reasons = append(reasons, "task-tree gap the design proceeded past: "+g)
	}
	for _, why := range f.DesignGapsUnreadable {
		reasons = append(reasons, "task-tree gaps unreadable: "+why)
	}
	for _, p := range f.ParkedFindings {
		reasons = append(reasons, "finding parked: "+p)
	}
	for _, o := range f.OpenFindings {
		reasons = append(reasons, "finding open: "+o)
	}
	for _, why := range f.ParkedFindingsUnreadable {
		reasons = append(reasons, "findings ledger unreadable: "+why)
	}
	reasons = append(reasons, f.CoverageReasons...)
	review.ObligationMode = f.RequireObligation
	review.Ready = len(reasons) == 0
	review.ReadyReasons = reasons
	if f.FinishFollows {
		review.Acceptance = ReviewAcceptance{State: AcceptancePending, Reason: "the finish menu follows the review"}
	} else {
		review.Acceptance = ReviewAcceptance{State: AcceptanceNA, Reason: "no finish menu follows (standalone super-code review)"}
	}
	return review
}

// unresolvedFindings returns the Blocking/Should-fix findings of the latest
// review that have no deferral entry with an issue id. A finding the latest
// review no longer reports is resolved and never appears here.
func unresolvedFindings(review FinalReview, deferrals []FindingDeferral) []ReviewFinding {
	var out []ReviewFinding
	for _, fd := range review.Findings {
		if fd.Severity != SeverityBlocking && fd.Severity != SeverityShouldFix {
			continue
		}
		key := FindingKey(fd.Path, fd.Title)
		if !slices.ContainsFunc(deferrals, func(d FindingDeferral) bool { return d.Key == key && strings.TrimSpace(d.Issue) != "" }) {
			out = append(out, fd)
		}
	}
	return out
}

// ScopeDisposition is one finding's disposition in a scope-dispositions round.
type ScopeDisposition struct {
	Key         string `json:"key"`
	Disposition string `json:"disposition"` // "in-scope" | "punch-list"
}

// ScopeRound is one disposition round's typed scope-dispositions result.
type ScopeRound struct {
	Round        int                `json:"round"`
	Dispositions []ScopeDisposition `json:"dispositions"`
}

// LatestRoast is the newest code-roast round's confirmed roast keys
// (`[SEV] <location>`). Readable is false when that result is missing,
// unreadable or degraded; Cause then says why, when it is more than unreadable.
type LatestRoast struct {
	Readable bool
	Keys     []string
	Cause    string
}

// ScopeGateFrom builds the one scope gate. The latest disposition round's
// in-scope roast keys are judged against the latest code-roast round: the gate
// is unmet while a key is still confirmed there. A key the latest roast no
// longer confirms is resolved. Punch-listed keys never block it, and the final
// review is not read (its findings live in their own key space, FindingKey).
// A latest roast that is present but degraded (Cause set) closes the gate
// whatever the rounds hold: its inspection is unknown. A missing roast does not.
func ScopeGateFrom(rounds []ScopeRound, roast LatestRoast) ScopeGate {
	g := ScopeGate{Name: "scope-dispositions", Met: true}
	if !roast.Readable && roast.Cause != "" {
		g.Met = false
		g.Reason = "the latest code-roast result is unreadable (" + roast.Cause + "); the code inspection is unknown"
		return g
	}
	if len(rounds) == 0 {
		return g
	}
	latest := rounds[0]
	for _, r := range rounds[1:] {
		if r.Round > latest.Round {
			latest = r
		}
	}
	var open []string
	for _, d := range latest.Dispositions {
		if d.Disposition != "in-scope" {
			continue
		}
		if !roast.Readable || slices.Contains(roast.Keys, d.Key) {
			open = append(open, d.Key)
		}
	}
	switch {
	case len(open) == 0:
	case !roast.Readable:
		g.Met = false
		why := "unreadable"
		if roast.Cause != "" {
			why += " (" + roast.Cause + ")"
		}
		g.Reason = fmt.Sprintf("round %d: the latest code-roast result is %s; in-scope findings cannot be judged: %s", latest.Round, why, strings.Join(open, ", "))
	default:
		g.Met = false
		g.Reason = fmt.Sprintf("round %d: in-scope findings still confirmed by the latest roast: %s", latest.Round, strings.Join(open, ", "))
	}
	return g
}
