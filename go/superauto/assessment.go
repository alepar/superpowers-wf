package superauto

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// ReadinessFacts is the single immutable typed-facts snapshot fed into ComputeAssessment.
type ReadinessFacts struct {
	Slug         string `json:"slug"`
	Goal         string `json:"goal"`
	Summary      string `json:"summary,omitempty"`
	Branch       string `json:"branch"`
	BaseBranch   string `json:"baseBranch"`
	Worktree     string `json:"worktree"`
	TipSHA       string `json:"tipSha"`
	RecordsDir   string `json:"recordsDir"`
	BeadOrEpicID string `json:"beadOrEpicId,omitempty"`

	// Guard 1: suite & optional build green at tip.
	SuiteGreen      bool   `json:"suiteGreen"`
	BuildConfigured bool   `json:"buildConfigured"`
	BuildGreen      bool   `json:"buildGreen"`
	SuiteError      string `json:"suiteError,omitempty"`

	// Guard 2: reviewed SHA ancestor of tip (unless SkipCodeRoast).
	SkipCodeRoast    bool   `json:"skipCodeRoast"`
	RoastRan         bool   `json:"roastRan"`
	ReviewedSHA      string `json:"reviewedSha,omitempty"`
	ReviewedAncestor bool   `json:"reviewedAncestor"`
	RoastDegraded    bool   `json:"roastDegraded"`
	RoastDegradedWhy string `json:"roastDegradedWhy,omitempty"`

	// Product critique / polish gate (unless SkipProductCritique).
	SkipProductCritique   bool   `json:"skipProductCritique,omitempty"`
	ProductCritiqueRan    bool   `json:"productCritiqueRan,omitempty"`
	ProductCritiquePassed bool   `json:"productCritiquePassed,omitempty"`
	ProductCritiqueReason string `json:"productCritiqueReason,omitempty"`

	// Guard 3: zero open/dropped Blocking findings or panel gaps.
	OpenBlocking            []ReportFinding `json:"openBlocking,omitempty"`
	OpenShouldFix           []ReportFinding `json:"openShouldFix,omitempty"`
	AddressedBlockingCount  int             `json:"addressedBlockingCount,omitempty"`
	AddressedShouldFixCount int             `json:"addressedShouldFixCount,omitempty"`
	NitCount                int             `json:"nitCount"`
	PanelGaps               []string        `json:"panelGaps,omitempty"`

	// SpawnGraph failed/dropped accounting across TaskGraph and FixTasks.
	TaskGraphFailed  []string `json:"taskGraphFailed,omitempty"`
	TaskGraphDropped []string `json:"taskGraphDropped,omitempty"`
	FixTasksFailed   []string `json:"fixTasksFailed,omitempty"`
	FixTasksDropped  []string `json:"fixTasksDropped,omitempty"`

	// Requirement conflicts surfaced at Design, DesignRefine, TaskGraph, StepBack, or FixTasks.
	RequirementConflicts []ReportedConflict `json:"requirementConflicts,omitempty"`

	// Journal status.json degraded accounting.
	StatusReadable  bool              `json:"statusReadable"`
	StatusReadError string            `json:"statusReadError,omitempty"`
	Degraded        []wf.DegradedData `json:"degraded,omitempty"`
}

// ReadinessAssessment is the single immutable outcome computed by ComputeAssessment.
type ReadinessAssessment struct {
	Ready              bool             `json:"ready"`
	Outcome            wf.Outcome       `json:"outcome"`
	StatusLine         string           `json:"statusLine"`
	Reasons            []string         `json:"reasons"`
	Friction           []string         `json:"friction,omitempty"`
	UnrecoveredCount   int              `json:"unrecoveredCount,omitempty"`
	Guards             AssessmentGuards `json:"guards"`
	OpenBlockingCount  int              `json:"openBlockingCount"`
	OpenShouldFixCount int              `json:"openShouldFixCount"`
	PanelGapCount      int              `json:"panelGapCount"`
	SpawnGraphFailures int              `json:"spawnGraphFailures"`
	ConflictCount      int              `json:"conflictCount"`
	TipSHA             string           `json:"tipSha"`
	ReviewedSHA        string           `json:"reviewedSha,omitempty"`
}

type AssessmentGuards struct {
	SuiteBuildGreen  bool `json:"suiteBuildGreen"`
	ReviewedAncestor bool `json:"reviewedAncestor"`
	ZeroBlockingGaps bool `json:"zeroBlockingGaps"`
}

// ReportDocument is the immutable closeout bundle produced by RenderReport and
// persisted atomically once.
type ReportDocument struct {
	Assessment     ReadinessAssessment `json:"assessment"`
	StatusLine     string              `json:"statusLine"`
	OutcomeLine    string              `json:"outcomeLine"`
	ReportMarkdown string              `json:"reportMarkdown"`
	AssessmentJSON string              `json:"assessmentJson"`
	HandoffMsg     string              `json:"handoffMsg"`
	HandbackText   string              `json:"handbackText"`
}

func isUnrecoveredDegradedKind(k wf.DegradedKind) bool {
	switch k {
	case wf.DegradedExhausted, wf.DegradedJoin, wf.DegradedOptional:
		return true
	default:
		return false
	}
}

// ComputeAssessment is the pure Go assessment function: ReadinessFacts -> ReadinessAssessment.
func ComputeAssessment(f ReadinessFacts) ReadinessAssessment {
	var reasons []string
	var friction []string
	unrecovered := 0

	// C12 Guard 1: suite & build green at tip.
	g1 := f.SuiteGreen && (!f.BuildConfigured || f.BuildGreen)
	if !f.SuiteGreen {
		msg := "suite failed at branch tip"
		if f.SuiteError != "" {
			msg += ": " + oneLine(f.SuiteError)
		}
		reasons = append(reasons, msg)
	} else if f.BuildConfigured && !f.BuildGreen {
		reasons = append(reasons, "build failed at branch tip")
	}

	// C12 Guard 2: reviewed SHA is an ancestor of tip (when roast enabled).
	g2 := f.SkipCodeRoast || (f.RoastRan && f.ReviewedSHA != "" && f.ReviewedAncestor && !f.RoastDegraded)
	if !f.SkipCodeRoast {
		switch {
		case !f.RoastRan:
			reasons = append(reasons, "code roast did not run")
		case f.RoastDegraded:
			msg := "code roast degraded"
			if f.RoastDegradedWhy != "" {
				msg += ": " + f.RoastDegradedWhy
			}
			reasons = append(reasons, msg)
		case f.ReviewedSHA == "":
			reasons = append(reasons, "reviewed commit SHA missing")
		case !f.ReviewedAncestor:
			reasons = append(reasons, fmt.Sprintf("reviewed commit %s is not an ancestor of tip %s", f.ReviewedSHA, f.TipSHA))
		}
	}

	// C12 Guard 3: zero open/dropped Blocking findings or panel gaps.
	g3 := len(f.OpenBlocking) == 0 && len(f.PanelGaps) == 0
	if len(f.OpenBlocking) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d Blocking finding(s) unresolved", len(f.OpenBlocking)))
	}
	if len(f.PanelGaps) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d judge panel gap(s)/unverified finding(s)", len(f.PanelGaps)))
	}

	// Product critique / polish gate -> wf.Partial unless confirmed pass.
	if !f.SkipProductCritique && f.ProductCritiqueRan && !f.ProductCritiquePassed {
		msg := strings.TrimSpace(f.ProductCritiqueReason)
		if msg == "" {
			msg = "product critique did not confirm pass"
		}
		reasons = append(reasons, msg)
	}

	// Open Should-fix findings -> wf.Partial.
	if len(f.OpenShouldFix) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d Should-fix finding(s) unresolved", len(f.OpenShouldFix)))
	}

	// Requirement conflicts -> wf.Partial.
	if len(f.RequirementConflicts) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d requirement conflict(s) unresolved", len(f.RequirementConflicts)))
	}

	// SpawnGraph failed/dropped nodes -> wf.Partial.
	sgFailCount := len(f.TaskGraphFailed) + len(f.TaskGraphDropped) + len(f.FixTasksFailed) + len(f.FixTasksDropped)
	if len(f.TaskGraphFailed) > 0 || len(f.TaskGraphDropped) > 0 {
		reasons = append(reasons, fmt.Sprintf("TaskGraph had %d failed and %d dropped node(s)", len(f.TaskGraphFailed), len(f.TaskGraphDropped)))
	}
	if len(f.FixTasksFailed) > 0 || len(f.FixTasksDropped) > 0 {
		reasons = append(reasons, fmt.Sprintf("FixTasks had %d failed and %d dropped node(s)", len(f.FixTasksFailed), len(f.FixTasksDropped)))
	}

	// Status snapshot & DegradedData mapping.
	if !f.StatusReadable {
		unrecovered++
		msg := "status.json unreadable"
		if f.StatusReadError != "" {
			msg += ": " + oneLine(f.StatusReadError)
		}
		reasons = append(reasons, msg)
	}
	for _, d := range f.Degraded {
		line := fmt.Sprintf("[%s] %s: %s (action: %s)", d.Kind, d.Unit, oneLine(d.Cause), oneLine(d.Action))
		friction = append(friction, line)
		if isUnrecoveredDegradedKind(d.Kind) {
			unrecovered++
			reasons = append(reasons, fmt.Sprintf("unrecovered degraded (%s) on %s", d.Kind, d.Unit))
		}
	}

	ready := len(reasons) == 0 && g1 && g2 && g3
	outcome := wf.Partial
	if ready {
		outcome = wf.Success
	}
	if reasons == nil {
		reasons = []string{}
	}
	statusLine := "status: ready"
	if !ready {
		joined := strings.Join(reasons, "; ")
		if len(joined) > 180 {
			joined = joined[:177] + "..."
		}
		statusLine = "status: not ready (" + joined + ")"
	}

	return ReadinessAssessment{
		Ready:              ready,
		Outcome:            outcome,
		StatusLine:         statusLine,
		Reasons:            reasons,
		Friction:           friction,
		UnrecoveredCount:   unrecovered,
		Guards:             AssessmentGuards{SuiteBuildGreen: g1, ReviewedAncestor: g2, ZeroBlockingGaps: g3},
		OpenBlockingCount:  len(f.OpenBlocking),
		OpenShouldFixCount: len(f.OpenShouldFix),
		PanelGapCount:      len(f.PanelGaps),
		SpawnGraphFailures: sgFailCount,
		ConflictCount:      len(f.RequirementConflicts),
		TipSHA:             f.TipSHA,
		ReviewedSHA:        f.ReviewedSHA,
	}
}

// RenderReport is the pure Go renderer: (ReadinessFacts, ReadinessAssessment) -> ReportDocument.
func RenderReport(f ReadinessFacts, a ReadinessAssessment) ReportDocument {
	outcomeLine := "outcome: partial (not ready: the run does not end success)"
	if a.Ready {
		outcomeLine = "outcome: success (ready)"
	}

	recordsDir := f.RecordsDir
	if recordsDir == "" {
		recordsDir = "{records}"
	}
	reportPath := strings.TrimRight(recordsDir, "/") + "/" + ReportPath

	var md strings.Builder
	md.WriteString(a.StatusLine + "\n")
	md.WriteString(outcomeLine + "\n\n")
	md.WriteString("## Verdict\n\n")
	if a.Ready {
		md.WriteString("- Ready: all mechanical gates and review checks passed at tip `" + f.TipSHA + "`.\n")
	} else {
		md.WriteString("- Not ready (`wf.Partial`):\n")
		for _, r := range a.Reasons {
			md.WriteString("  - " + r + "\n")
		}
	}

	md.WriteString("\n## Gates\n\n")
	md.WriteString(fmt.Sprintf("- Suite & build at tip: %v\n", a.Guards.SuiteBuildGreen))
	if f.SkipProductCritique {
		md.WriteString("- Product critique: skipped (`skipProductCritique=true`)\n")
	} else if f.ProductCritiqueRan {
		if f.ProductCritiquePassed {
			md.WriteString("- Product critique: passed\n")
		} else {
			msg := strings.TrimSpace(f.ProductCritiqueReason)
			if msg == "" {
				msg = "did not confirm pass"
			}
			md.WriteString("- Product critique: not confirmed (" + msg + ")\n")
		}
	}
	if f.SkipCodeRoast {
		md.WriteString("- Code roast: skipped (`skipCodeRoast=true`)\n")
	} else {
		md.WriteString(fmt.Sprintf("- Code roast reviewed SHA ancestor: %v (reviewed=%q, tip=%q)\n", a.Guards.ReviewedAncestor, f.ReviewedSHA, f.TipSHA))
	}
	md.WriteString(fmt.Sprintf("- Zero Blocking findings & panel gaps: %v (blocking=%d, panelGaps=%d)\n", a.Guards.ZeroBlockingGaps, len(f.OpenBlocking), len(f.PanelGaps)))
	md.WriteString(fmt.Sprintf("- Status snapshot readable: %v\n", f.StatusReadable))

	md.WriteString("\n## Open issues\n\n")
	if len(f.OpenBlocking) == 0 && len(f.OpenShouldFix) == 0 && len(f.RequirementConflicts) == 0 && len(f.PanelGaps) == 0 {
		md.WriteString("- none\n")
	} else {
		for _, bf := range f.OpenBlocking {
			fmt.Fprintf(&md, "- [Blocking] %s — %s\n", bf.Location, bf.Claim)
		}
		for _, sf := range f.OpenShouldFix {
			fmt.Fprintf(&md, "- [Should-fix] %s — %s\n", sf.Location, sf.Claim)
		}
		for _, rc := range f.RequirementConflicts {
			fmt.Fprintf(&md, "- [RequirementConflict] (%s): %s vs %s under %s\n",
				rc.Source, rc.Conflict.Requirements[0].Ref, rc.Conflict.Requirements[1].Ref, oneLine(rc.Conflict.Condition))
		}
		for _, pg := range f.PanelGaps {
			fmt.Fprintf(&md, "- [PanelGap] %s\n", pg)
		}
	}
	if f.AddressedBlockingCount > 0 || f.AddressedShouldFixCount > 0 {
		md.WriteString(fmt.Sprintf("- %d Blocking, %d Should-fix finding(s) (addressed in final fix round)\n",
			f.AddressedBlockingCount, f.AddressedShouldFixCount))
	}

	if a.SpawnGraphFailures > 0 {
		md.WriteString("\n## SpawnGraph failures and drops\n\n")
		for _, s := range f.TaskGraphFailed {
			md.WriteString("- TaskGraph failed: " + s + "\n")
		}
		for _, s := range f.TaskGraphDropped {
			md.WriteString("- TaskGraph dropped: " + s + "\n")
		}
		for _, s := range f.FixTasksFailed {
			md.WriteString("- FixTasks failed: " + s + "\n")
		}
		for _, s := range f.FixTasksDropped {
			md.WriteString("- FixTasks dropped: " + s + "\n")
		}
	}

	if len(a.Friction) > 0 {
		md.WriteString("\n## Friction\n\n")
		for _, line := range a.Friction {
			md.WriteString("- " + line + "\n")
		}
	}

	md.WriteString("\n## Details\n\n")
	if f.Summary != "" {
		md.WriteString("- Design summary: " + oneLine(f.Summary) + "\n")
	}
	md.WriteString(fmt.Sprintf("- Branch: `%s` (base `%s`)\n", f.Branch, f.BaseBranch))
	md.WriteString(fmt.Sprintf("- Tip: `%s`\n", f.TipSHA))
	if f.BeadOrEpicID != "" {
		md.WriteString(fmt.Sprintf("- External bead/epic: `%s`\n", f.BeadOrEpicID))
	}

	payload := struct {
		Facts      ReadinessFacts      `json:"facts"`
		Assessment ReadinessAssessment `json:"assessment"`
	}{Facts: f, Assessment: a}
	rawJSON, _ := json.MarshalIndent(payload, "", "  ")

	handoffLines := []string{
		"Branch for merging (this run did not merge or push; the status line says whether it is ready):",
		"branch: " + f.Branch,
		"base: " + f.BaseBranch,
		"head: " + f.TipSHA,
		"report: " + reportPath,
		a.StatusLine,
		outcomeLine,
		"Before landing, verify git rev-parse --verify refs/heads/" + f.Branch + " prints " + f.TipSHA + ". Merge commit " + f.TipSHA + ".",
	}
	if f.BeadOrEpicID != "" {
		if a.Ready {
			handoffLines = append(handoffLines, "bead "+f.BeadOrEpicID+" stays open until landed.")
		} else {
			handoffLines = append(handoffLines, "bead "+f.BeadOrEpicID+" stays open: "+a.StatusLine+".")
		}
	}
	handoffMsg := strings.Join(handoffLines, "\n") + "\n"

	handback := fmt.Sprintf("%s\n%s\n\nrecords: %s\nreport: %s\n", a.StatusLine, outcomeLine, recordsDir, reportPath)

	return ReportDocument{
		Assessment:     a,
		StatusLine:     a.StatusLine,
		OutcomeLine:    outcomeLine,
		ReportMarkdown: md.String(),
		AssessmentJSON: string(rawJSON) + "\n",
		HandoffMsg:     handoffMsg,
		HandbackText:   handback,
	}
}
