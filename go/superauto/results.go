package superauto

import (
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Typed agent results (III1): the machine contract of every agent step whose
// output a parser reads. Callers read fields; they never scrape agent
// markdown. Each struct is the step's output type (the engine derives the
// output schema the agent is shown from its json tags, wf/schema.go) and has a
// Check, a wf.Checkf submission check, because the schema describes the shape
// but does not validate a submission: the Check refuses a missing required
// field, a value outside a closed enum and a verification stated without a
// reason. A refusal is the engine's existing invalid-output failure; callers do
// not tell kinds apart. Every struct carries an optional `notes` string for
// free prose; no parser reads it.
//
// A new parsed agent step is one struct here, its Check, and the output
// declaration on its step (wf.NewAgent[S, T] plus Spec(..., TCheck)). There is
// no shared result interface. A check the agent cannot run is stated as
// `not checked: <reason>` in the field that would carry its result; it is
// accepted and never blocks.
//
// Inventory of the agent steps whose output is parsed today, each mapped to its
// struct. The steps are the definitions' agent states; a step that already
// returns typed JSON is listed so the inventory is complete.
//
//	step (definition)                          parsed by                                  result
//	RoastReporter (roast.go)                   the engine, from JSON; the roast report    RoastReportResult
//	                                           markdown is rendered from it
//	RoastTriage (roast.go)                     the engine, from JSON                      RoastTriageResult
//	RoastDedupe (roast.go)                     the engine, from JSON                      RoastDedupeGroups
//	StepBackAgent (superauto.go), Step1        the definition, from JSON; the record      StepBackResult
//	  (design.go)                              file is rendered from it (renderStepBack)
//	ScopeAgent (superauto.go)                  the definition, from JSON (ComputeScope)   ScopeFilterResult
//	CoverageCanon (design.go)                  requirements-tally, from the file the      CoverageCanonResult
//	                                           definition renders from the result
//	CoverageReview, CoverageReview2            requirements-tally, same                   CoverageReviewResult
//	CoverageUnion (design.go)                  coverage-divergence, same                  CoverageUnionResult
//
// Not in the inventory, with the reason: FinalRev / final review (codeReviewOut)
// is FinalReview, owned elsewhere. Implement, Review, Fix, Rebase, Triage
// (code.go), RoastScout, RoastSeatJudge, RoastAssembler and RoastHandAssemble
// already return typed JSON that the engine reads by field and that no script
// scrapes. The design agents (RootBrainstorm, Decompose, PromoReview,
// CoverageApply, CoverageDisposition, GraphJudge, Fix),
// ConflictAgent, SweepFix and UpstreamFeedback return typed JSON or write
// prose no parser reads.
//
// Non-definition callers of each parser, and the typed result each reads after
// the step conversions:
//
//	report-status extract (requires kind final-review)       FinalReview, not here (still reads the rendered review; see report-verdict)
//	findings-ledger --keys (super-design/scripts)            RoastReportResult.Confirmed (still reads the rendered report)
//	go/evals/oracle/tinycalc.go (offline agent answers)      one sample per struct, built from the schema
//	go/evals/testdata/skills/** (script mirrors)             the same results the mirrored scripts read
//	go/evals/skillsroot_test.go (stub-contract tests)        the same results the stubbed scripts read
//
// Completeness of this inventory is guarded by spw-4dv.24.
//
// Validator audit (every wf.Checkf in this package that matches an id, by the
// typed field it reads; each field's `pattern` tag equals its regex, asserted
// by a test):
//
//	coverage-canon-schema   CoverageRequirement.ID    requirementIDRE  ^R[0-9]+$
//	coverage-review-schema  CoverageMapping.ID        mappingIDRE      ^(R[0-9]+|R-new)$
//	coverage-review-schema  CoverageFinding.Requirement  requirementIDRE  ^R[0-9]+$ (GAP set keys on it)
//	coverage-review-schema  CoverageFinding.BaselineRow  baselineRowIDRE  ^B[0-9]+$
//	coverage-union-schema   CoverageFinding.Requirement and .BaselineRow, as above
//
// Matching a typed field without an id class of the plan, so no pattern:
// review-head-is-implemented and taskHeadCheck compare a typed head (a commit
// id) exactly; triage-lanes matches typed lane names (names, not ids). No
// validator matches a bead, finding or cluster id; checkDedupeGroups,
// checkStepBack, checkScopeFilter and CheckFinalReview check presence and
// enums only. Join-key computes (ComputeScope over `[SEV] <location>`,
// selectCoverageScope) are not validators and are out of scope.

// --------------------------------------------------------------- roast report

// ReportFinding is one confirmed finding of the roast report: its severity, its
// location (the pointer a reader follows) and claim, and the evidence for it or
// `not checked: <reason>`. Votes is the seat tally as one line, e.g. `confirmed
// (reproduce ✓ / refute ✗-survived / ground ✓)`; FixShape is one advisory line.
type RoastSeverity string
type RoastHeadlineVerdict string

type ReportFinding struct {
	Obligation *Obligation   `json:"obligation,omitempty" description:"Workflow-filled panel obligation evidence when present; leave to the workflow."`
	FindingID  string        `json:"findingId,omitempty" maxlen:"2000" description:"Workflow-filled canonical finding ID; leave to the workflow."`
	Severity   RoastSeverity `json:"severity" maxlen:"1000" description:"Final severity after seat evidence, severity floors, and environment profile."`
	Location   string        `json:"location" maxlen:"5000" description:"Location copied from the confirmed panel finding."`
	// Paths are the files the finding is about, from its panel's finding:
	// the workflow fills them; a reporter's value is replaced (sw-tagk).
	Paths    []form.Of[form.RepoPath] `json:"paths,omitempty" description:"Workflow-filled repository-relative paths; leave to the workflow."`
	Lines    []FindingLines           `json:"lines,omitempty" description:"Workflow-filled line ranges; leave to the workflow."`
	Claim    string                   `json:"claim" maxlen:"2600" description:"Confirmed panel claim with any [fix-regression] tag or prior-report status suffix preserved."`
	Evidence string                   `json:"evidence" maxlen:"6700" description:"Strongest seat evidence (file:line, URL+quote, or 'not checked: <reason>'), including any profile demotion fact."`
	Votes    string                   `json:"votes,omitempty" maxlen:"1000" description:"Optional one-line seat tally from the packet's votes."`
	FixShape string                   `json:"fixShape,omitempty" maxlen:"1300" description:"Optional one-line advisory hint on the shape of the fix."`
	ledgerID string                   // judge-stage ledger match, omitted from the report contract
}

// RoastReportResult is the roast reporter's return: the headline verdict, the
// confirmed findings, the rejected and unjudged ones, the escalations that need
// a human and the seat agreement line. The report markdown is rendered from it
// and written by the engine, never parsed and never written by the agent.
type RoastReportResult struct {
	ObligationMode bool `json:"obligationMode,omitempty" description:"Workflow-filled flag indicating obligation-enabled mode; leave to the workflow."`
	BelowBar       int  `json:"belowBar,omitempty" description:"Workflow-filled count of late-round materiality drops; leave to the workflow."` // engine-owned count of late-round drops
	// Verdict is the headline severity of the report: the highest confirmed
	// severity when any finding is confirmed, or "clean" when none were confirmed.
	Verdict    RoastHeadlineVerdict `json:"verdict" maxlen:"1000" description:"Highest confirmed severity when any finding is confirmed, else clean."`
	Qualifiers []string             `json:"qualifiers" maxlen:"1000" description:"coverage.qualifiers copied verbatim (empty array when none); the engine overwrites it."` // e.g. "low coverage", "converged"; the engine sets them
	Confirmed  []ReportFinding      `json:"confirmed" description:"Confirmed findings from settled current packets (empty array when none)."`
	// Rejected is one `<location> — <claim>: <reason>` line per rejected
	// finding, so a later round does not re-litigate it. Nits is one
	// `[suggested Nit|FYI] <location> — <claim> (unjudged)` line per unjudged
	// candidate.
	Rejected      []string `json:"rejected" maxlen:"7000" description:"One '<location> — <claim>: <reason>' line per rejected finding (empty array when none)."`
	Nits          []string `json:"nits" maxlen:"6500" description:"One '[suggested Nit|FYI] <location> — <claim> (unjudged)' line per unjudged packet (empty array when none)."`
	Escalations   []string `json:"escalations" maxlen:"4400" description:"One line per unverified packet, overflowed candidate, or material dissent (empty array when none)."`
	SeatAgreement string   `json:"seatAgreement" maxlen:"20000" description:"SEAT_AGREEMENT copied verbatim, or 'not available' when empty."`
	// Delta is the `delta vs prior` line's text: omitted on round 1.
	Delta string `json:"delta,omitempty" maxlen:"1000" description:"Iteration 2+ delta counts line; omit on iteration 1."`
	// PriorHistory records statuses of earlier claims without current confirmation.
	PriorHistory []string `json:"priorHistory,omitempty" maxlen:"1000" description:"Optional one-line statuses for earlier findings without a current confirmation."`
	Notes        string   `json:"notes,omitempty" maxlen:"7800" description:"Optional free prose."`
	// Profile is the environment profile the header shows: the reporter's
	// inference, or the caller's supplied text. ProfileSource is set by the
	// engine from RoastInput.Profile, never by the reporter.
	Profile       string        `json:"profile,omitempty" maxlen:"1900" description:"Environment profile judged against, one line (copied verbatim when supplied, inferred from repo otherwise)."`
	ProfileSource ProfileSource `json:"profileSource,omitempty" maxlen:"1000" description:"Engine-set origin of profile (supplied or inferred); omit it."`
}

// roastReportVerdicts is the headline verdicts of a roast report.
var roastReportVerdicts = append(slices.Clone(roastSeverities), "clean")

func checkRoastReport(r RoastReportResult) error {
	switch {
	case !slices.Contains(roastReportVerdicts, string(r.Verdict)):
		return fmt.Errorf("verdict %q is not one of %v", r.Verdict, roastReportVerdicts)
	case r.Qualifiers == nil:
		return fmt.Errorf("qualifiers is required (an empty list when none)")
	case r.Confirmed == nil:
		return fmt.Errorf("confirmed is required (an empty list when none)")
	case r.Rejected == nil:
		return fmt.Errorf("rejected is required (an empty list when none)")
	case r.Nits == nil:
		return fmt.Errorf("nits is required (an empty list when none)")
	case r.Escalations == nil:
		return fmt.Errorf("escalations is required (an empty list when none)")
	case strings.TrimSpace(r.SeatAgreement) == "":
		return fmt.Errorf("seatAgreement is required")
	}
	// Each entry is one list item; an entry that folds to nothing would render
	// as an empty item, which the report's readers refuse.
	for _, l := range []struct {
		name    string
		entries []string
	}{{"rejected", r.Rejected}, {"nits", r.Nits}, {"escalations", r.Escalations}, {"priorHistory", r.PriorHistory}} {
		for i, e := range l.entries {
			if oneLine(e) == "" {
				return fmt.Errorf("%s %d is empty; drop it or give its text", l.name, i)
			}
		}
	}
	seen := map[string]int{}
	for i, f := range r.Confirmed {
		switch {
		case !slices.Contains(roastSeverities, string(f.Severity)):
			return fmt.Errorf("confirmed %d: severity %q is not one of %v", i, f.Severity, roastSeverities)
		case strings.TrimSpace(f.Location) == "":
			return fmt.Errorf("confirmed %d has no location", i)
		case strings.TrimSpace(f.Claim) == "":
			return fmt.Errorf("confirmed %d has no claim", i)
		}
		if err := checkStated(fmt.Sprintf("confirmed %d evidence", i), f.Evidence); err != nil {
			return err
		}
		key := roastFindingKey(f)
		if j, dup := seen[key]; dup {
			return fmt.Errorf("confirmed %d repeats the key %q of confirmed %d; each finding needs its own location", i, key, j)
		}
		seen[key] = i
	}
	return nil
}

// RoastReportResultCheck is RoastReportResult's submission check.
var RoastReportResultCheck = wf.Checkf("roast-report-schema", func(r RoastReportResult, _ wf.Ctx) error { return checkRoastReport(r) }).
	Accepts(RoastReportResult{Verdict: "clean", Qualifiers: []string{}, Confirmed: []ReportFinding{}, Rejected: []string{}, Nits: []string{}, Escalations: []string{}, SeatAgreement: "no findings"}).
	Refuses(RoastReportResult{Verdict: "clean"}, "qualifiers is required (an empty list when none)")

// --------------------------------------------------------- roast triage, dedupe

// RoastTriageResultCheck is RoastTriageResult's submission check: both lists are
// required (the prompt leaves the one it does not use empty) and every
// activated lane names a lane with a scout prompt.
var RoastTriageResultCheck = wf.Checkf("roast-triage-schema", func(r RoastTriageResult, _ wf.Ctx) error {
	switch {
	case r.Lanes == nil:
		return fmt.Errorf("lanes is required (an empty list when none)")
	case r.Domains == nil:
		return fmt.Errorf("domains is required (an empty list when none)")
	}
	for _, l := range r.Lanes {
		if !roastKnownLane(l) {
			return fmt.Errorf("lane %q has no scout prompt", l)
		}
	}
	return nil
}).Accepts(RoastTriageResult{Lanes: []string{}, Domains: []string{}}).
	Refuses(RoastTriageResult{}, "lanes is required (an empty list when none)")

// RoastDedupeGroupsCheck is RoastDedupeGroups' submission check: groups is required
// and checkDedupeGroups holds each group to its ids and severity enum. How many
// groups the raw pool needs is the step's own check.
var RoastDedupeGroupsCheck = wf.Checkf("roast-dedupe-schema", func(g RoastDedupeGroups, _ wf.Ctx) error {
	if g.Groups == nil {
		return fmt.Errorf("groups is required (an empty list when none)")
	}
	return checkDedupeGroups(g.Groups, 0)
}).Accepts(RoastDedupeGroups{Groups: []RoastDedupeGroup{}}).
	Refuses(RoastDedupeGroups{}, "groups is required (an empty list when none)")

// ----------------------------------------------------------------- step back

// StepBackCluster is findings that share one cause and one fix.
type StepBackCluster struct {
	ID      string        `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"1000"`
	Members []RoundItemID `json:"members"`            // this round's findings, by their round item IDs (sw-nnj7)
	Rule    string        `json:"rule" maxlen:"4300"` // the one fix that applies to every instance
}

// StepBackRedesign is the part of a redesign decision.
type StepBackRedesign struct {
	Changes          string        `json:"changes" maxlen:"2400"` // the owning decision that changes, and where it is stated
	To               string        `json:"to" maxlen:"5900"`      // what replaces it
	Dissolves        []RoundItemID `json:"dissolves"`             // by round item ID
	Remains          []RoundItemID `json:"remains"`               // by round item ID
	Scope            StepBackScope `json:"scope" maxlen:"1000"`   // inside | outside the root goal
	Recommendation   string        `json:"recommendation" maxlen:"1500"`
	LocalAlternative string        `json:"localAlternative,omitempty" maxlen:"2400" description:"The smallest local fix that removes the reported harm now, when one exists."`
}

// StepBackResult is the step-back agent's decision: local fixes or a redesign.
type StepBackReceipt struct {
	Requirement string `json:"requirement" maxlen:"2000"`
	Evidence    string `json:"evidence" maxlen:"2000"`
	Identity    string `json:"identity" maxlen:"2000"`
}

type StepBackDecision string
type StepBackTrigger string
type StepBackScope string

type StepBackResult struct {
	Receipts []StepBackReceipt `json:"receipts,omitempty"`
	Decision StepBackDecision  `json:"decision" maxlen:"1000"`
	Triggers []StepBackTrigger `json:"triggers" maxlen:"1000"` // empty for none
	Target   string            `json:"target" maxlen:"2400" description:"The simplest design that prevents findings of this kind and what it gives up. Use the current design if it already meets the target or the requested product outcome is demonstrated."`
	Summary  string            `json:"summary" maxlen:"1300"`
	Pattern  string            `json:"pattern" maxlen:"5200"`
	Clusters []StepBackCluster `json:"clusters"`
	Redesign *StepBackRedesign `json:"redesign,omitempty"` // required when Decision is redesign
	Notes    string            `json:"notes,omitempty" maxlen:"3900"`
}

var (
	stepBackDecisions = []StepBackDecision{"local", "redesign", "product-done"}
	stepBackTriggers  = []StepBackTrigger{"no-progress", "recurrence", "shared-cause", "defect-type"}
	stepBackScopes    = []StepBackScope{"inside", "outside"}
)

func registerStepBackEnums(d *wf.Def) {
	wf.NewEnum(d, "step-back-decision", stepBackDecisions...)
	wf.NewEnum(d, "step-back-trigger", stepBackTriggers...)
	wf.NewEnum(d, "step-back-redesign-scope", stepBackScopes...)
}

func checkStepBack(r StepBackResult) error {
	switch {
	case !slices.Contains(stepBackDecisions, r.Decision):
		return fmt.Errorf("decision %q is not one of %v", r.Decision, stepBackDecisions)
	case r.Triggers == nil:
		return fmt.Errorf("triggers is required (an empty list for none)")
	case strings.TrimSpace(r.Target) == "":
		return fmt.Errorf("target is required")
	case strings.TrimSpace(r.Summary) == "":
		return fmt.Errorf("summary is required")
	case strings.TrimSpace(r.Pattern) == "":
		return fmt.Errorf("pattern is required (\"none\" when none)")
	case r.Clusters == nil:
		return fmt.Errorf("clusters is required (an empty list for none)")
	}
	for _, tr := range r.Triggers {
		if !slices.Contains(stepBackTriggers, tr) {
			return fmt.Errorf("trigger %q is not one of %v", tr, stepBackTriggers)
		}
	}
	for i, c := range r.Clusters {
		switch {
		case strings.TrimSpace(c.ID) == "":
			return fmt.Errorf("cluster %d has no id", i)
		case len(c.Members) == 0:
			return fmt.Errorf("cluster %d has no members", i)
		case strings.TrimSpace(c.Rule) == "":
			return fmt.Errorf("cluster %d has no rule", i)
		}
	}
	if r.Decision == "product-done" {
		if len(r.Receipts) == 0 {
			return fmt.Errorf("product-done needs at least one acceptance receipt")
		}
		for _, receipt := range r.Receipts {
			if strings.TrimSpace(receipt.Requirement) == "" || strings.TrimSpace(receipt.Evidence) == "" || strings.TrimSpace(receipt.Identity) == "" {
				return fmt.Errorf("product-done receipt needs requirement, evidence and identity")
			}
		}
	}
	if r.Decision != "redesign" {
		return nil
	}
	d := r.Redesign
	switch {
	case d == nil:
		return fmt.Errorf("a redesign decision needs the redesign object")
	case strings.TrimSpace(d.Changes) == "" || strings.TrimSpace(d.To) == "" || strings.TrimSpace(d.Recommendation) == "":
		return fmt.Errorf("redesign needs changes, to and recommendation")
	case d.Dissolves == nil || d.Remains == nil:
		return fmt.Errorf("redesign needs dissolves and remains (empty lists for none)")
	case !slices.Contains(stepBackScopes, d.Scope):
		return fmt.Errorf("redesign scope %q is not one of %v", d.Scope, stepBackScopes)
	}
	return nil
}

// checkStepBackRefs holds the step-back to the round's recorded list: every
// cluster member and every dissolved or remaining finding is one of this
// round's findings, by round item ID.
func checkStepBackRefs(r StepBackResult, items []roundListItem) error {
	for i, c := range r.Clusters {
		if err := checkRoundRefs(fmt.Sprintf("cluster %d members", i), c.Members, items); err != nil {
			return err
		}
	}
	if d := r.Redesign; r.Decision == "redesign" && d != nil {
		if err := checkRoundRefs("redesign dissolves", d.Dissolves, items); err != nil {
			return err
		}
		if err := checkRoundRefs("redesign remains", d.Remains, items); err != nil {
			return err
		}
	}
	return nil
}

// StepBackResultCheck is StepBackResult's submission check.
var StepBackResultCheck = wf.Checkf("step-back-schema", func(r StepBackResult, _ wf.Ctx) error { return checkStepBack(r) }).
	Accepts(StepBackResult{Decision: "local", Triggers: []StepBackTrigger{}, Summary: "fix locally", Target: "the current design", Pattern: "none", Clusters: []StepBackCluster{}}).
	Refuses(StepBackResult{Decision: "local"}, "triggers is required (an empty list for none)")

// -------------------------------------------------------------- scope filter

// ScopeFilterEntry is the scope filter's disposition of one finding, named by
// its round item ID (sw-nnj7).
type ScopeFilterDisposition string

type ScopeFilterEntry struct {
	ID              RoundItemID            `json:"id"`
	Disposition     ScopeFilterDisposition `json:"disposition" maxlen:"1000"`
	Reason          string                 `json:"reason" maxlen:"1000"`
	ClusterOverride string                 `json:"clusterOverride,omitempty" maxlen:"2000"` // only on a punch-list cluster member
}

// ScopeFilterResult is the scope filter's answer.
type ScopeFilterResult struct {
	Findings []ScopeFilterEntry `json:"findings"`
	Notes    string             `json:"notes,omitempty" maxlen:"2000"`
}

var scopeDispositions = []ScopeFilterDisposition{"in-scope", "punch-list"}

func checkScopeFilter(r ScopeFilterResult) error {
	if r.Findings == nil {
		return fmt.Errorf("findings is required (an empty list for none)")
	}
	for i, f := range r.Findings {
		switch {
		case f.ID.IsZero():
			return fmt.Errorf("finding %d has no id", i)
		case !slices.Contains(scopeDispositions, f.Disposition):
			return fmt.Errorf("finding %d: disposition %q is not one of %v", i, f.Disposition, scopeDispositions)
		case strings.TrimSpace(f.Reason) == "":
			return fmt.Errorf("finding %d has no reason", i)
		case f.ClusterOverride != "" && f.Disposition != "punch-list":
			return fmt.Errorf("finding %d: clusterOverride belongs on a punch-list member", i)
		}
	}
	return nil
}

// checkScopeFilterRefs holds the filter to the round's recorded list: each
// entry names one of its findings by round item ID, once.
func checkScopeFilterRefs(r ScopeFilterResult, items []roundListItem) error {
	seen := map[RoundItemID]bool{}
	for i, f := range r.Findings {
		if err := checkRoundRefs(fmt.Sprintf("finding %d", i), []RoundItemID{f.ID}, items); err != nil {
			return err
		}
		if seen[f.ID] {
			return fmt.Errorf("finding %d: %s is listed twice: one entry per finding", i, f.ID)
		}
		seen[f.ID] = true
	}
	return nil
}

// scopeDisposition is one filter entry resolved to the key of the finding
// its ID names in the round's recorded list: what ComputeScope applies.
type scopeDisposition struct {
	Key, Disposition, Reason, ClusterOverride string
}

// resolveScopeFilter reads the filter's entries as keyed dispositions through
// the recorded list; an entry the list does not hold (refused at submission)
// is left out.
func resolveScopeFilter(r ScopeFilterResult, items []roundListItem) []scopeDisposition {
	var out []scopeDisposition
	for _, f := range r.Findings {
		if k, ok := roundListKey(items, f.ID); ok {
			out = append(out, scopeDisposition{Key: k, Disposition: string(f.Disposition), Reason: f.Reason, ClusterOverride: f.ClusterOverride})
		}
	}
	return out
}

// ScopeFilterResultCheck is ScopeFilterResult's submission check.
var ScopeFilterResultCheck = wf.Checkf("scope-filter-schema", func(r ScopeFilterResult, _ wf.Ctx) error { return checkScopeFilter(r) }).
	Accepts(ScopeFilterResult{Findings: []ScopeFilterEntry{}}).
	Refuses(ScopeFilterResult{}, "findings is required (an empty list for none)")

// ------------------------------------------------------------------ coverage

const (
	coverageSourceDesign  = "design"
	coverageScopeGap      = "scope-gap"
	coverageConvertsLimit = "converts-limit"
)

type CoverageSource string
type CoverageClaim string

var (
	coverageSources = []CoverageSource{"human", "repository", coverageSourceDesign, ""}
	coverageClaims  = []CoverageClaim{coverageScopeGap, coverageConvertsLimit, ""}
)

func registerCoverageEnums(d *wf.Def) {
	wf.NewEnum(d, "coverage-source", coverageSources...)
	wf.NewEnum(d, "coverage-claim", coverageClaims...)
}

// CoverageRequirement is one line of the round's canonical requirement list.
type CoverageRequirement struct {
	ID        string         `json:"id" pattern:"^R[0-9]+$" maxlen:"1000"`
	Text      string         `json:"text" maxlen:"1300"`
	Source    CoverageSource `json:"source,omitempty" maxlen:"1000"`
	SourceRef string         `json:"sourceRef,omitempty" maxlen:"1000"`
	Archived  bool           `json:"archived,omitempty"`
}

// retiredAbstractionSource recognizes references to the retired generated
// section. An independent human or repository source keeps its authority.
func retiredAbstractionSource(source CoverageSource, reference string) bool {
	if source != "" && source != coverageSourceDesign {
		return false
	}
	ref := strings.ToLower(strings.TrimSpace(reference))
	return ref == "key abstractions" || strings.Contains(ref, "## key abstractions") ||
		strings.HasSuffix(ref, "#key-abstractions")
}

func (q CoverageRequirement) archived() bool {
	return q.Archived || retiredAbstractionSource(q.Source, q.SourceRef)
}

// CoverageCanonResult is the canonical requirement list.
type CoverageCanonResult struct {
	Requirements []CoverageRequirement `json:"requirements"`
	Notes        string                `json:"notes,omitempty" maxlen:"2500"`
}

// CoverageMapping is one reviewer's mapping of a requirement to the tasks that
// deliver it; no tasks means unmapped. A proposed requirement has the id R-new
// and its text.
type CoverageMapping struct {
	ID         string         `json:"id" pattern:"^(R[0-9]+|R-new)$" maxlen:"1000"`
	Text       string         `json:"text,omitempty" maxlen:"1100"`      // only for R-new
	Source     CoverageSource `json:"source,omitempty" maxlen:"2000"`    // only for R-new
	SourceRef  string         `json:"sourceRef,omitempty" maxlen:"2000"` // only for R-new
	Tasks      []string       `json:"tasks" maxlen:"1000"`
	Claim      CoverageClaim  `json:"claim,omitempty" maxlen:"2000"`      // only for R-new
	HumanQuote string         `json:"humanQuote,omitempty" maxlen:"2000"` // only for R-new
}

// CoverageFinding is one coverage finding. Requirement and BaselineRow are the
// typed ids a finding about a requirement or a baseline row carries (both
// optional); Label is free words. At least one of the three is set.
type CoverageFinding struct {
	Type        string        `json:"type" maxlen:"1000"`
	Requirement string        `json:"requirement,omitempty" pattern:"^R[0-9]+$" maxlen:"1000"`
	BaselineRow string        `json:"baselineRow,omitempty" pattern:"^B[0-9]+$" maxlen:"1000"`
	Label       string        `json:"label,omitempty" maxlen:"1000"`
	Evidence    string        `json:"evidence" maxlen:"4300"` // or `not checked: <reason>`
	ProposedFix string        `json:"proposedFix" maxlen:"2000"`
	Claim       CoverageClaim `json:"claim,omitempty" maxlen:"1000"`
	HumanQuote  string        `json:"humanQuote,omitempty" maxlen:"2000"`
}

// subject owns the finding's identity slot: the set parts of Requirement,
// BaselineRow and Label, in that order, joined with " / " (for example
// `R2 / B1 / cross-platform terminal`). It is the one derivation of the
// `<TYPE> · <subject> · ...` slot of the rendered line, so anything that needs
// a finding's identity (the findings file, coverage-divergence's key) calls it.
// A GAP with both Requirement and BaselineRow is a requirement GAP: its slot
// keeps both, so R2 / B1 and R5 / B1 stay distinct. checkCoverageReview's GAP
// set must not use it; that keys on Requirement only.
func (f CoverageFinding) subject() string {
	var parts []string
	for _, p := range []string{f.Requirement, f.BaselineRow, f.Label} {
		if p = strings.TrimSpace(p); p != "" {
			parts = append(parts, p)
		}
	}
	return strings.Join(parts, " / ")
}

// CoverageReviewResult is one coverage reviewer's return.
type CoverageReviewResult struct {
	Requirements []CoverageMapping `json:"requirements"`
	Findings     []CoverageFinding `json:"findings"`
	NeedsSpec    []string          `json:"needsSpec" maxlen:"1000"` // `<subepic id> — <what could not be judged>`
	Notes        string            `json:"notes,omitempty" maxlen:"4700"`
}

// CoverageUnionResult is the union of the round's valid reviews.
type CoverageUnionResult struct {
	Valid    int               `json:"valid"`
	Findings []CoverageFinding `json:"findings"`
	Notes    string            `json:"notes,omitempty" maxlen:"5900"`
}

var (
	coverageFindingTypes = []string{"GAP", "ORPHAN", "UNOWNED-SEAM"}
	// The union also carries the mechanical precheck findings (coverage-precheck).
	coverageUnionTypes = append(slices.Clone(coverageFindingTypes), "flag-sweep", "unstated", "citation")
	requirementIDRE    = regexp.MustCompile(`^R[0-9]+$`)
	baselineRowIDRE    = regexp.MustCompile(`^B[0-9]+$`)
	mappingIDRE        = regexp.MustCompile(`^(R[0-9]+|R-new)$`)
)

func checkCoverageFindings(fs []CoverageFinding, types []string) error {
	for i, f := range fs {
		switch {
		case !slices.Contains(types, f.Type):
			return fmt.Errorf("finding %d: type %q is not one of %v", i, f.Type, types)
		case f.Requirement != "" && !requirementIDRE.MatchString(f.Requirement):
			return fmt.Errorf("finding %d: requirement %q is not R<n>", i, f.Requirement)
		case f.BaselineRow != "" && !baselineRowIDRE.MatchString(f.BaselineRow):
			return fmt.Errorf("finding %d: baselineRow %q is not B<n>", i, f.BaselineRow)
		case f.subject() == "":
			return fmt.Errorf("finding %d has none of requirement, baselineRow and label (subject is no longer a field)", i)
		case strings.TrimSpace(f.ProposedFix) == "":
			return fmt.Errorf("finding %d has no proposedFix", i)
		}
		if err := checkCoverageClaim(f.Claim, f.HumanQuote); err != nil {
			return fmt.Errorf("finding %d: %w", i, err)
		}
		if err := checkStated(fmt.Sprintf("finding %d evidence", i), f.Evidence); err != nil {
			return err
		}
	}
	return nil
}

// A quote attests to the claim. This check validates only its form.
func checkCoverageClaim(claim CoverageClaim, quote string) error {
	switch claim {
	case "", coverageScopeGap, coverageConvertsLimit:
	default:
		return fmt.Errorf("claim %q is not scope-gap or converts-limit", claim)
	}
	if strings.TrimSpace(quote) == "" && (claim != "" || quote != "") {
		return fmt.Errorf("humanQuote must contain the person's quoted words")
	}
	return nil
}

// Both source fields may be absent on historical results.
func checkCoverageSource(source CoverageSource, ref string) error {
	if source == "" && ref == "" {
		return nil
	}
	switch source {
	case "human", "repository", coverageSourceDesign:
		if strings.TrimSpace(ref) == "" {
			return fmt.Errorf("sourceRef is required with source %q", source)
		}
		return nil
	default:
		return fmt.Errorf("source %q is not human, repository, or design", source)
	}
}

func checkCoverageCanon(r CoverageCanonResult) error {
	if r.Requirements == nil {
		return fmt.Errorf("requirements is required")
	}
	for i, q := range r.Requirements {
		switch {
		case !requirementIDRE.MatchString(q.ID):
			return fmt.Errorf("requirement %d: id %q is not R<n>", i, q.ID)
		case q.Archived && q.Source != "" && q.Source != coverageSourceDesign:
			return fmt.Errorf("requirement %s has independent authority and cannot be archived", q.ID)
		case strings.TrimSpace(q.Text) == "":
			return fmt.Errorf("requirement %d has no text", i)
		}
		if err := checkCoverageSource(q.Source, q.SourceRef); err != nil {
			return fmt.Errorf("requirement %s: %w", q.ID, err)
		}
	}
	return nil
}

func checkCoverageReview(r CoverageReviewResult) error {
	switch {
	case r.Requirements == nil:
		return fmt.Errorf("requirements is required (an empty list when the pass has none)")
	case r.Findings == nil:
		return fmt.Errorf("findings is required (an empty list for none)")
	case r.NeedsSpec == nil:
		return fmt.Errorf("needsSpec is required (an empty list for none)")
	}
	if err := checkCoverageFindings(r.Findings, coverageFindingTypes); err != nil {
		return err
	}
	gaps := map[string]bool{}
	for _, f := range r.Findings {
		if f.Type == "GAP" && f.Requirement != "" {
			gaps[f.Requirement] = true
		}
	}
	for i, m := range r.Requirements {
		switch {
		case !mappingIDRE.MatchString(m.ID):
			return fmt.Errorf("requirement %d: id %q is not R<n> or R-new", i, m.ID)
		case m.Tasks == nil:
			return fmt.Errorf("requirement %d: tasks is required (an empty list when unmapped)", i)
		case m.ID == "R-new" && strings.TrimSpace(m.Text) == "":
			return fmt.Errorf("requirement %d: R-new needs its text", i)
		case m.ID != "R-new" && len(m.Tasks) == 0 && !gaps[m.ID]:
			return fmt.Errorf("requirement %s is unmapped and has no GAP finding with \"requirement\": \"%s\"", m.ID, m.ID)
		case m.ID != "R-new" && (m.Source != "" || m.SourceRef != ""):
			return fmt.Errorf("requirement %s: source belongs to the canonical row", m.ID)
		case m.ID != "R-new" && (m.Claim != "" || m.HumanQuote != ""):
			return fmt.Errorf("requirement %s: claim and humanQuote belong on a finding or R-new", m.ID)
		}
		if err := checkCoverageSource(m.Source, m.SourceRef); err != nil {
			return fmt.Errorf("proposed requirement: %w", err)
		}
		if err := checkCoverageClaim(m.Claim, m.HumanQuote); err != nil {
			return fmt.Errorf("proposed requirement: %w", err)
		}
	}
	return nil
}

func checkCoverageUnion(r CoverageUnionResult) error {
	switch {
	case r.Valid < 0:
		return fmt.Errorf("valid is %d", r.Valid)
	case r.Findings == nil:
		return fmt.Errorf("findings is required (an empty list for none)")
	}
	return checkCoverageFindings(r.Findings, coverageUnionTypes)
}

// checkCoverageCanonReuse compares submitted rows with the last accepted
// canonical result in this design. Only rows already recorded without a
// source may be copied without one in an obligation-enabled run.
func checkCoverageCanonReuse(r, previous CoverageCanonResult, requireSource bool) error {
	recorded := make(map[string]CoverageRequirement, len(previous.Requirements))
	for _, q := range previous.Requirements {
		recorded[q.ID] = q
	}
	seen := make(map[string]bool, len(r.Requirements))
	for _, q := range r.Requirements {
		if seen[q.ID] {
			return fmt.Errorf("requirement %s appears more than once", q.ID)
		}
		seen[q.ID] = true
		if prior, ok := recorded[q.ID]; ok {
			if q.Source != prior.Source || oneLine(q.SourceRef) != oneLine(prior.SourceRef) {
				return fmt.Errorf("requirement %s must retain its recorded source and sourceRef (source %q, sourceRef %q)", q.ID, prior.Source, prior.SourceRef)
			}
			if oneLine(q.Text) != oneLine(prior.Text) {
				return fmt.Errorf("requirement %s must retain its recorded text", q.ID)
			}
			if prior.archived() && !q.archived() {
				return fmt.Errorf("requirement %s must remain archived", q.ID)
			}
		} else {
			if q.archived() {
				return fmt.Errorf("requirement %s would give retired material a new id", q.ID)
			}
			if q.Source == "" && requireSource {
				return fmt.Errorf("requirement %s needs source and sourceRef", q.ID)
			}
		}
	}
	for _, q := range previous.Requirements {
		if !seen[q.ID] {
			return fmt.Errorf("requirement %s is missing: copy every recorded row", q.ID)
		}
	}
	return nil
}

func coverageCanonResultCheck(checkReuse func(CoverageCanonResult, wf.Ctx) error) wf.Check[CoverageCanonResult] {
	return wf.Checkf("coverage-canon-schema", func(r CoverageCanonResult, c wf.Ctx) error {
		if err := checkCoverageCanon(r); err != nil {
			return err
		}
		if checkReuse != nil {
			return checkReuse(r, c)
		}
		return nil
	}).Accepts(CoverageCanonResult{Requirements: []CoverageRequirement{
		{ID: "R1", Text: "preserve the contract", Source: "human", SourceRef: "B1"},
	}}).Refuses(CoverageCanonResult{}, "requirements is required")
}

func coverageReviewResultCheck(requireAttestation bool) wf.Check[CoverageReviewResult] {
	return wf.Checkf("coverage-review-schema", func(r CoverageReviewResult, _ wf.Ctx) error {
		if err := checkCoverageReview(r); err != nil {
			return err
		}
		if !requireAttestation {
			return nil
		}
		for _, f := range r.Findings {
			if f.Type == "GAP" && f.BaselineRow != "" && strings.TrimSpace(f.HumanQuote) == "" {
				return fmt.Errorf("baseline GAP %s needs humanQuote", f.BaselineRow)
			}
		}
		for _, m := range r.Requirements {
			if m.ID == "R-new" && m.Source == "human" && strings.TrimSpace(m.HumanQuote) == "" {
				return fmt.Errorf("human-sourced R-new %q needs humanQuote", m.Text)
			}
		}
		return nil
	}).Accepts(CoverageReviewResult{Requirements: []CoverageMapping{}, Findings: []CoverageFinding{}, NeedsSpec: []string{}}).
		Refuses(CoverageReviewResult{}, "requirements is required (an empty list when the pass has none)")
}

// The standalone shape checks also accept legacy coverage records.
var (
	CoverageCanonResultCheck  = coverageCanonResultCheck(nil)
	CoverageReviewResultCheck = coverageReviewResultCheck(false)
	CoverageUnionResultCheck  = wf.Checkf("coverage-union-schema", func(r CoverageUnionResult, _ wf.Ctx) error { return checkCoverageUnion(r) }).
					Accepts(CoverageUnionResult{Findings: []CoverageFinding{}}).
					Refuses(CoverageUnionResult{}, "findings is required (an empty list for none)")
)

// checkStated holds a verification field to the plan's rule: it states its
// result, or `not checked: <reason>` with a reason. A check the agent cannot run
// is accepted and never blocks.
func checkStated(field, v string) error {
	v = strings.TrimSpace(v)
	switch {
	case v == "":
		return fmt.Errorf("%s is empty (state it, or `not checked: <reason>`)", field)
	case strings.HasPrefix(v, "not checked") && strings.TrimSpace(strings.TrimPrefix(v, "not checked:")) == "":
		return fmt.Errorf("%s: `not checked` needs a reason (`not checked: <reason>`)", field)
	case strings.HasPrefix(v, "not checked") && !strings.HasPrefix(v, "not checked:"):
		return fmt.Errorf("%s: write `not checked: <reason>`", field)
	}
	return nil
}
