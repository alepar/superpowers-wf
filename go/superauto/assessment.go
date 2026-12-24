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
	SuiteGreen              bool     `json:"suiteGreen"`
	BuildConfigured         bool     `json:"buildConfigured"`
	BuildGreen              bool     `json:"buildGreen"`
	SuiteError              string   `json:"suiteError,omitempty"`
	SuiteDurationMs         int64    `json:"suiteDurationMs,omitempty"`
	SuiteSlow               bool     `json:"suiteSlow,omitempty"`
	VerifyRecoverVisits     int      `json:"verifyRecoverVisits,omitempty"`
	VerifyRecoverCommits    int      `json:"verifyRecoverCommits,omitempty"`
	VerifyRecoverTestTamper []string `json:"verifyRecoverTestTamper,omitempty"`
	BaselineSuiteStatus     string   `json:"baselineSuiteStatus,omitempty"`
	BaselineSuiteSHA        string   `json:"baselineSuiteSha,omitempty"`
	SuitePreExistingOnly    bool     `json:"suitePreExistingOnly,omitempty"`

	// Guard 2: reviewed SHA ancestor of tip (unless SkipCodeRoast).
	SkipCodeRoast    bool   `json:"skipCodeRoast"`
	RoastRan         bool   `json:"roastRan"`
	ReviewedSHA      string `json:"reviewedSha,omitempty"`
	ReviewedAncestor bool   `json:"reviewedAncestor"`
	RoastDegraded    bool   `json:"roastDegraded"`
	RoastDegradedWhy string `json:"roastDegradedWhy,omitempty"`

	// Product critique / polish gate (unless SkipProductCritique).
	SkipProductCritique          bool     `json:"skipProductCritique,omitempty"`
	ProductCritiqueRan           bool     `json:"productCritiqueRan,omitempty"`
	ProductCritiquePassed        bool     `json:"productCritiquePassed,omitempty"`
	ProductCritiqueReason        string   `json:"productCritiqueReason,omitempty"`
	CritiqueReplayUnavailable    bool     `json:"critiqueReplayUnavailable,omitempty"`
	CritiqueReplayUnavailableWhy string   `json:"critiqueReplayUnavailableWhy,omitempty"`
	CritiqueScenarioRegressions  []string `json:"critiqueScenarioRegressions,omitempty"`
	CritiqueScenarioTimeouts     []string `json:"critiqueScenarioTimeouts,omitempty"`
	ScenarioVerifiedRequirements []string `json:"scenarioVerifiedRequirements,omitempty"`

	// Pre-code frozen SpecOracle gate (when enabled).
	SpecOracleRan              bool     `json:"specOracleRan,omitempty"`
	SpecOracleDisableReason    string   `json:"specOracleDisableReason,omitempty"`
	SpecOracleIntegrityOK      bool     `json:"specOracleIntegrityOk,omitempty"`
	SpecOracleUnavailable      bool     `json:"specOracleUnavailable,omitempty"`
	SpecOracleUnavailableWhy   string   `json:"specOracleUnavailableWhy,omitempty"`
	SpecOraclePassed           int      `json:"specOraclePassed,omitempty"`
	SpecOracleFailed           []string `json:"specOracleFailed,omitempty"`
	SpecOracleWaived           []string `json:"specOracleWaived,omitempty"`
	SpecOracleEnvBlocked       []string `json:"specOracleEnvBlocked,omitempty"`
	OracleVerifiedRequirements []string `json:"oracleVerifiedRequirements,omitempty"`

	// Guard 3: zero open/dropped Blocking findings or panel gaps.
	OpenBlocking            []ReportFinding `json:"openBlocking,omitempty"`
	OpenShouldFix           []ReportFinding `json:"openShouldFix,omitempty"`
	AddressedBlockingCount  int             `json:"addressedBlockingCount,omitempty"`
	AddressedShouldFixCount int             `json:"addressedShouldFixCount,omitempty"`
	ReproVerifiedCount      int             `json:"reproVerifiedCount,omitempty"`
	ReproStillFailingCount  int             `json:"reproStillFailingCount,omitempty"`
	DeclinesUpheldCount     int             `json:"declinesUpheldCount,omitempty"`
	DeclinesOverturnedCount int             `json:"declinesOverturnedCount,omitempty"`
	NitCount                int             `json:"nitCount"`
	PanelGaps               []string        `json:"panelGaps,omitempty"`

	// SpawnGraph failed/dropped accounting across TaskGraph and FixTasks.
	TaskGraphFailed  []string `json:"taskGraphFailed,omitempty"`
	TaskGraphDropped []string `json:"taskGraphDropped,omitempty"`
	FixTasksFailed   []string `json:"fixTasksFailed,omitempty"`
	FixTasksDropped  []string `json:"fixTasksDropped,omitempty"`

	// Requirement conflicts surfaced at Design, DesignRefine, TaskGraph, StepBack, or FixTasks.
	RequirementConflicts []ReportedConflict `json:"requirementConflicts,omitempty"`

	// Forward requirement checklist tracking across Design, DesignTrim/DesignRefine, and ProductCritique.
	RequirementChecklist   []string `json:"requirementChecklist,omitempty"`
	DroppedRequirements    []string `json:"droppedRequirements,omitempty"`
	UnverifiedRequirements []string `json:"unverifiedRequirements,omitempty"`

	// Journal status.json degraded accounting.
	StatusReadable  bool              `json:"statusReadable"`
	StatusReadError string            `json:"statusReadError,omitempty"`
	Degraded        []wf.DegradedData `json:"degraded,omitempty"`
}

// ReadinessAssessment is the single immutable outcome computed by ComputeAssessment.
type ReadinessAssessment struct {
	Ready                      bool             `json:"ready"`
	Outcome                    wf.Outcome       `json:"outcome"`
	StatusLine                 string           `json:"statusLine"`
	Reasons                    []string         `json:"reasons"`
	Friction                   []string         `json:"friction,omitempty"`
	UnrecoveredCount           int              `json:"unrecoveredCount,omitempty"`
	Guards                     AssessmentGuards `json:"guards"`
	OpenBlockingCount          int              `json:"openBlockingCount"`
	OpenShouldFixCount         int              `json:"openShouldFixCount"`
	PanelGapCount              int              `json:"panelGapCount"`
	SpawnGraphFailures         int              `json:"spawnGraphFailures"`
	ConflictCount              int              `json:"conflictCount"`
	DroppedRequirementCount    int              `json:"droppedRequirementCount,omitempty"`
	UnverifiedRequirementCount int              `json:"unverifiedRequirementCount,omitempty"`
	SpecOracleFailedCount      int              `json:"specOracleFailedCount,omitempty"`
	CritiqueRegressionCount    int              `json:"critiqueRegressionCount,omitempty"`
	CritiqueTimeoutCount       int              `json:"critiqueTimeoutCount,omitempty"`
	ReproVerifiedCount         int              `json:"reproVerifiedCount,omitempty"`
	ReproStillFailingCount     int              `json:"reproStillFailingCount,omitempty"`
	DeclinesUpheldCount        int              `json:"declinesUpheldCount,omitempty"`
	DeclinesOverturnedCount    int              `json:"declinesOverturnedCount,omitempty"`
	TipSHA                     string           `json:"tipSha"`
	ReviewedSHA                string           `json:"reviewedSha,omitempty"`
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
		if f.SuitePreExistingOnly {
			if f.BaselineSuiteSHA != "" {
				msg += fmt.Sprintf(" (confirmed pre-existing at base %s)", shortSHA(f.BaselineSuiteSHA))
			} else {
				msg += " (confirmed pre-existing at base)"
			}
		}
		reasons = append(reasons, msg)
	} else if f.BuildConfigured && !f.BuildGreen {
		reasons = append(reasons, "build failed at branch tip")
	}
	if len(f.VerifyRecoverTestTamper) > 0 {
		reasons = append(reasons, fmt.Sprintf("post-roast suite recovery modified or weakened tests/harness (%d issue(s))", len(f.VerifyRecoverTestTamper)))
	}
	if f.SuiteSlow || f.SuiteDurationMs > SuiteSlowThresholdMs {
		friction = append(friction, fmt.Sprintf("[slow-suite] verify suite took %s (exceeds 10m target; inspect tests for fixed sleeps or oversized fixtures)", formatSuiteDuration(f.SuiteDurationMs)))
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
	if f.CritiqueReplayUnavailable {
		why := oneLine(f.CritiqueReplayUnavailableWhy)
		if why == "" {
			why = "final scenario replay did not run at branch tip"
		}
		reasons = append(reasons, "product critique scenario replay unavailable at branch tip: "+why)
	}
	if len(f.CritiqueScenarioRegressions) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d passing product critique scenario(s) regressed at branch tip", len(f.CritiqueScenarioRegressions)))
	}
	if len(f.CritiqueScenarioTimeouts) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d passing product critique scenario(s) timed out at branch tip", len(f.CritiqueScenarioTimeouts)))
	}

	// Pre-code frozen SpecOracle gate -> wf.Partial on tamper, unavailable tip replay, or non-waived failure.
	if f.SpecOracleRan && !f.SpecOracleIntegrityOK {
		reasons = append(reasons, "spec oracle files tampered or missing")
	} else if f.SpecOracleRan && f.SpecOracleUnavailable {
		why := oneLine(f.SpecOracleUnavailableWhy)
		if why == "" {
			why = "final acceptance replay did not run at branch tip"
		}
		reasons = append(reasons, "spec oracle final replay unavailable at branch tip: "+why)
	}
	if f.SpecOracleRan && len(f.SpecOracleFailed) > 0 {
		reasons = append(reasons, fmt.Sprintf("%d non-waived SpecOracle case(s) failed at branch tip", len(f.SpecOracleFailed)))
	}
	if !f.SpecOracleRan && strings.TrimSpace(f.SpecOracleDisableReason) != "" {
		friction = append(friction, "[spec-oracle] disabled: "+oneLine(f.SpecOracleDisableReason))
	}
	if len(f.SpecOracleEnvBlocked) > 0 {
		friction = append(friction, fmt.Sprintf("[spec-oracle] %d SpecOracle case(s) waived as env-blocked", len(f.SpecOracleEnvBlocked)))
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
	if len(f.DroppedRequirements) > 0 {
		friction = append(friction, fmt.Sprintf("[requirements] %d requirement(s) dropped during design trim/refinement", len(f.DroppedRequirements)))
	}
	if len(f.UnverifiedRequirements) > 0 {
		friction = append(friction, fmt.Sprintf("[requirements] %d requirement(s) reported unverified by product critique", len(f.UnverifiedRequirements)))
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
		Ready:                      ready,
		Outcome:                    outcome,
		StatusLine:                 statusLine,
		Reasons:                    reasons,
		Friction:                   friction,
		UnrecoveredCount:           unrecovered,
		Guards:                     AssessmentGuards{SuiteBuildGreen: g1, ReviewedAncestor: g2, ZeroBlockingGaps: g3},
		OpenBlockingCount:          len(f.OpenBlocking),
		OpenShouldFixCount:         len(f.OpenShouldFix),
		PanelGapCount:              len(f.PanelGaps),
		SpawnGraphFailures:         sgFailCount,
		ConflictCount:              len(f.RequirementConflicts),
		DroppedRequirementCount:    len(f.DroppedRequirements),
		UnverifiedRequirementCount: len(f.UnverifiedRequirements),
		SpecOracleFailedCount:      len(f.SpecOracleFailed),
		CritiqueRegressionCount:    len(f.CritiqueScenarioRegressions),
		CritiqueTimeoutCount:       len(f.CritiqueScenarioTimeouts),
		ReproVerifiedCount:         f.ReproVerifiedCount,
		ReproStillFailingCount:     f.ReproStillFailingCount,
		DeclinesUpheldCount:        f.DeclinesUpheldCount,
		DeclinesOverturnedCount:    f.DeclinesOverturnedCount,
		TipSHA:                     f.TipSHA,
		ReviewedSHA:                f.ReviewedSHA,
	}
}

func shortSHA(sha string) string {
	sha = strings.TrimSpace(sha)
	if len(sha) > 12 {
		return sha[:12]
	}
	return sha
}

func formatSuiteDuration(ms int64) string {
	if ms < 1000 {
		return fmt.Sprintf("%dms", ms)
	}
	sec := float64(ms) / 1000.0
	if sec < 60 {
		return fmt.Sprintf("%.1fs", sec)
	}
	mins := ms / 60000
	remSec := (ms % 60000) / 1000
	return fmt.Sprintf("%dm%02ds", mins, remSec)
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
	if f.SuiteDurationMs > 0 || f.SuiteSlow {
		if f.SuiteSlow || f.SuiteDurationMs > SuiteSlowThresholdMs {
			md.WriteString(fmt.Sprintf("- Suite duration: %s (WARNING: >10m slow suite)\n", formatSuiteDuration(f.SuiteDurationMs)))
		} else {
			md.WriteString(fmt.Sprintf("- Suite duration: %s\n", formatSuiteDuration(f.SuiteDurationMs)))
		}
	}
	if f.BaselineSuiteStatus != "" {
		if f.BaselineSuiteSHA != "" {
			md.WriteString(fmt.Sprintf("- Baseline suite: %s (at `%s`)\n", f.BaselineSuiteStatus, shortSHA(f.BaselineSuiteSHA)))
		} else {
			md.WriteString(fmt.Sprintf("- Baseline suite: %s\n", f.BaselineSuiteStatus))
		}
	}
	if f.VerifyRecoverVisits > 0 {
		if f.VerifyRecoverCommits > 0 {
			md.WriteString(fmt.Sprintf("- Suite recovery attempts: %d (%d recovery commit(s))\n", f.VerifyRecoverVisits, f.VerifyRecoverCommits))
		} else {
			md.WriteString(fmt.Sprintf("- Suite recovery attempts: %d\n", f.VerifyRecoverVisits))
		}
	}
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
	if f.CritiqueReplayUnavailable {
		md.WriteString(fmt.Sprintf("- Product critique scenario replay at tip: unavailable (%s)\n", oneLine(f.CritiqueReplayUnavailableWhy)))
	}
	if len(f.CritiqueScenarioRegressions) > 0 {
		md.WriteString(fmt.Sprintf("- Product critique scenario replay at tip: %d regression(s)\n", len(f.CritiqueScenarioRegressions)))
	}
	if len(f.CritiqueScenarioTimeouts) > 0 {
		md.WriteString(fmt.Sprintf("- Product critique scenario replay at tip: %d timeout(s)\n", len(f.CritiqueScenarioTimeouts)))
	}
	if f.SpecOracleRan {
		if f.SpecOracleUnavailable && f.SpecOracleIntegrityOK {
			md.WriteString(fmt.Sprintf("- SpecOracle at tip: final replay unavailable (%s)\n", oneLine(f.SpecOracleUnavailableWhy)))
		} else if len(f.SpecOracleEnvBlocked) > 0 {
			md.WriteString(fmt.Sprintf("- SpecOracle at tip: integrity=%v, passed=%d, failed=%d, waived=%d, env-blocked=%d\n",
				f.SpecOracleIntegrityOK, f.SpecOraclePassed, len(f.SpecOracleFailed), len(f.SpecOracleWaived), len(f.SpecOracleEnvBlocked)))
		} else {
			md.WriteString(fmt.Sprintf("- SpecOracle at tip: integrity=%v, passed=%d, failed=%d, waived=%d\n",
				f.SpecOracleIntegrityOK, f.SpecOraclePassed, len(f.SpecOracleFailed), len(f.SpecOracleWaived)))
		}
	} else if strings.TrimSpace(f.SpecOracleDisableReason) != "" {
		md.WriteString(fmt.Sprintf("- SpecOracle: disabled (%s)\n", oneLine(f.SpecOracleDisableReason)))
	}
	if f.SkipCodeRoast {
		md.WriteString("- Code roast: skipped (`skipCodeRoast=true`)\n")
	} else {
		md.WriteString(fmt.Sprintf("- Code roast reviewed SHA ancestor: %v (reviewed=%q, tip=%q)\n", a.Guards.ReviewedAncestor, f.ReviewedSHA, f.TipSHA))
	}
	md.WriteString(fmt.Sprintf("- Zero Blocking findings & panel gaps: %v (blocking=%d, panelGaps=%d)\n", a.Guards.ZeroBlockingGaps, len(f.OpenBlocking), len(f.PanelGaps)))
	md.WriteString(fmt.Sprintf("- Status snapshot readable: %v\n", f.StatusReadable))

	md.WriteString("\n## Open issues\n\n")
	if len(f.OpenBlocking) == 0 && len(f.OpenShouldFix) == 0 && len(f.RequirementConflicts) == 0 && len(f.PanelGaps) == 0 &&
		len(f.SpecOracleFailed) == 0 && !f.SpecOracleUnavailable && len(f.CritiqueScenarioRegressions) == 0 &&
		len(f.CritiqueScenarioTimeouts) == 0 && !f.CritiqueReplayUnavailable && len(f.VerifyRecoverTestTamper) == 0 {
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
		for _, rt := range f.VerifyRecoverTestTamper {
			fmt.Fprintf(&md, "- [VerifyRecoverTestAudit] %s\n", oneLine(rt))
		}
		if f.SpecOracleUnavailable {
			fmt.Fprintf(&md, "- [SpecOracleUnavailable] %s\n", oneLine(f.SpecOracleUnavailableWhy))
		}
		for _, of := range f.SpecOracleFailed {
			fmt.Fprintf(&md, "- [SpecOracle] %s\n", of)
		}
		if f.CritiqueReplayUnavailable {
			fmt.Fprintf(&md, "- [CritiqueReplayUnavailable] %s\n", oneLine(f.CritiqueReplayUnavailableWhy))
		}
		for _, cr := range f.CritiqueScenarioRegressions {
			fmt.Fprintf(&md, "- [CritiqueRegression] %s\n", cr)
		}
		for _, ct := range f.CritiqueScenarioTimeouts {
			fmt.Fprintf(&md, "- [CritiqueTimeout] %s\n", ct)
		}
	}
	if f.AddressedBlockingCount > 0 || f.AddressedShouldFixCount > 0 {
		md.WriteString(fmt.Sprintf("- %d Blocking, %d Should-fix finding(s) (addressed in final fix round)\n",
			f.AddressedBlockingCount, f.AddressedShouldFixCount))
	}
	if f.ReproVerifiedCount > 0 || f.ReproStillFailingCount > 0 {
		md.WriteString(fmt.Sprintf("- Executable reproductions: %d verified red-to-green, %d still failing at tip\n",
			f.ReproVerifiedCount, f.ReproStillFailingCount))
	}
	if f.DeclinesUpheldCount > 0 || f.DeclinesOverturnedCount > 0 {
		md.WriteString(fmt.Sprintf("- Declined findings judged: %d upheld, %d overturned\n",
			f.DeclinesUpheldCount, f.DeclinesOverturnedCount))
	}

	if (!f.SpecOracleRan && strings.TrimSpace(f.SpecOracleDisableReason) != "") ||
		(f.SpecOracleRan && (!f.SpecOracleIntegrityOK || f.SpecOracleUnavailable || len(f.SpecOracleFailed) > 0 || len(f.SpecOracleWaived) > 0 || len(f.SpecOracleEnvBlocked) > 0)) {
		md.WriteString("\n## SpecOracle\n\n")
		if !f.SpecOracleRan && strings.TrimSpace(f.SpecOracleDisableReason) != "" {
			md.WriteString("- Disabled: " + oneLine(f.SpecOracleDisableReason) + "\n")
		} else {
			if !f.SpecOracleIntegrityOK {
				md.WriteString("- Integrity check failed: frozen oracle files were modified or removed.\n")
			} else if f.SpecOracleUnavailable {
				md.WriteString("- Final replay unavailable: " + oneLine(f.SpecOracleUnavailableWhy) + "\n")
			}
			for _, fail := range f.SpecOracleFailed {
				md.WriteString("- [failed] " + oneLine(fail) + "\n")
			}
			for _, waived := range f.SpecOracleWaived {
				md.WriteString("- [waived] " + oneLine(waived) + "\n")
			}
			for _, eb := range f.SpecOracleEnvBlocked {
				md.WriteString("- [env-blocked] " + oneLine(eb) + "\n")
			}
		}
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

	if len(f.RequirementChecklist) > 0 || len(f.DroppedRequirements) > 0 || len(f.UnverifiedRequirements) > 0 {
		md.WriteString("\n## Requirements\n\n")
		unverifiedSet := make(map[string]bool, len(f.UnverifiedRequirements))
		for _, u := range f.UnverifiedRequirements {
			if k := strings.ToLower(oneLine(u)); k != "" {
				unverifiedSet[k] = true
				if m := leadingReqIDRE.FindStringSubmatch(k); m != nil {
					unverifiedSet["r"+m[1]] = true
					unverifiedSet[strings.TrimSpace(m[2])] = true
				}
			}
		}
		oracleReqSet := make(map[string]bool, len(f.OracleVerifiedRequirements))
		for _, r := range f.OracleVerifiedRequirements {
			if k := strings.ToLower(oneLine(r)); k != "" {
				oracleReqSet[k] = true
				if m := leadingReqIDRE.FindStringSubmatch(k); m != nil {
					oracleReqSet["r"+m[1]] = true
					oracleReqSet[strings.TrimSpace(m[2])] = true
				}
			}
		}
		scenarioReqSet := make(map[string]bool, len(f.ScenarioVerifiedRequirements))
		for _, r := range f.ScenarioVerifiedRequirements {
			if k := strings.ToLower(oneLine(r)); k != "" {
				scenarioReqSet[k] = true
				if m := leadingReqIDRE.FindStringSubmatch(k); m != nil {
					scenarioReqSet["r"+m[1]] = true
					scenarioReqSet[strings.TrimSpace(m[2])] = true
				}
			}
		}
		for idx, req := range f.RequirementChecklist {
			cleaned := oneLine(req)
			if cleaned == "" {
				continue
			}
			low := strings.ToLower(cleaned)
			bareLow := low
			if m := leadingReqIDRE.FindStringSubmatch(low); m != nil {
				bareLow = strings.TrimSpace(m[2])
			}
			rKey := fmt.Sprintf("r%d", idx+1)
			marker := "not critique-checked"
			if unverifiedSet[low] || unverifiedSet[bareLow] || unverifiedSet[rKey] {
				marker = "unverified"
			} else {
				var tags []string
				if f.ProductCritiqueRan && f.ProductCritiquePassed {
					tags = append(tags, "critique-checked")
				}
				if oracleReqSet[low] || oracleReqSet[bareLow] || oracleReqSet[rKey] {
					tags = append(tags, "oracle-verified")
				}
				if scenarioReqSet[low] || scenarioReqSet[bareLow] || scenarioReqSet[rKey] {
					tags = append(tags, "scenario-verified")
				}
				if len(tags) > 0 {
					marker = strings.Join(tags, ", ")
				}
			}
			fmt.Fprintf(&md, "- [%s] %s\n", marker, cleaned)
		}
		if len(f.DroppedRequirements) > 0 {
			md.WriteString("\n### Dropped during design trim/refinement\n\n")
			for _, d := range f.DroppedRequirements {
				fmt.Fprintf(&md, "- %s\n", oneLine(d))
			}
		}
		if len(f.UnverifiedRequirements) > 0 {
			md.WriteString("\n### Unverified requirements\n\n")
			for _, u := range f.UnverifiedRequirements {
				fmt.Fprintf(&md, "- %s\n", oneLine(u))
			}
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
