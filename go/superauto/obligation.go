package superauto

import (
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Obligation is the author's evidence for making work required. The workflow
// checks its shape and uses the claimed evidence as given.
type Obligation struct {
	Requirement string `json:"requirement" maxlen:"1000" description:"The accepted requirement the work serves: its ID and name, or the quoted requirement."`
	Failure     string `json:"failure" maxlen:"1100" description:"The failure observed under supported conditions."`
	DirectCheck string `json:"directCheck" maxlen:"1300" description:"The direct check already attempted."`
}

func (o *Obligation) complete() bool {
	return o != nil && strings.TrimSpace(o.Requirement) != "" &&
		strings.TrimSpace(o.Failure) != "" && strings.TrimSpace(o.DirectCheck) != ""
}

func (l Ledger) admits(e LedgerEntry) bool {
	return !e.Advisory && (!l.requireObligation || e.Obligation.complete())
}

func (d taskReviewDemand) admitted() bool {
	return strings.TrimSpace(d.Reason) != "" && d.Obligation.complete()
}

func (r codeReviewVerdict) requiresFix(requireObligation bool) bool {
	return r.Verdict == verdictNeedsFix && (!requireObligation || slices.ContainsFunc(r.Demands, taskReviewDemand.admitted))
}

func (r codeReviewVerdict) forFix() codeReviewVerdict {
	if r.Verdict != verdictNeedsFix {
		return r
	}
	out := codeReviewVerdict{Verdict: verdictClean, Head: r.Head}
	var reasons []string
	for _, d := range r.Demands {
		if d.admitted() {
			out.Demands = append(out.Demands, d)
			reasons = append(reasons, d.Reason)
		}
	}
	if len(out.Demands) != 0 {
		out.Verdict = verdictNeedsFix
		out.Reason = strings.Join(reasons, "\n")
	}
	return out
}

const noAdmittedWorkQualifier = "no admitted findings"

func admittedReportFindings(findings []ReportFinding) []ReportFinding {
	return slices.DeleteFunc(slices.Clone(findings), func(f ReportFinding) bool {
		return !f.Obligation.complete()
	})
}

func attachReportObligations(report, panels []ReportFinding) {
	for i := range report {
		f := &report[i]
		f.Obligation, f.FindingID = nil, ""
		var match *ReportFinding
		for j := range panels {
			panel := &panels[j]
			if RoastID(f.Location, f.Claim) != RoastID(panel.Location, panel.Claim) {
				continue
			}
			if match != nil {
				match = nil
				break
			}
			match = panel
		}
		if match != nil {
			f.Obligation, f.FindingID = match.Obligation, match.ledgerID
			f.Claim = strings.TrimSpace(strings.ReplaceAll(f.Claim, regressionTag, ""))
			if strings.Contains(match.Claim, regressionTag) {
				f.Claim = regressionTag + " " + f.Claim
			}
		}
	}
}

// attachReportPaths gives each reporter row the paths of the one panel
// finding it is (same identity as attachReportObligations matches by), and
// none when it matches no finding or more than one (sw-tagk).
func attachReportPaths(report, panels []ReportFinding) {
	for i := range report {
		f := &report[i]
		f.Paths, f.Lines = nil, nil
		var match *ReportFinding
		for j := range panels {
			if RoastID(f.Location, f.Claim) != RoastID(panels[j].Location, panels[j].Claim) {
				continue
			}
			if match != nil {
				match = nil
				break
			}
			match = &panels[j]
		}
		if match != nil {
			f.Paths, f.Lines = slices.Clone(match.Paths), slices.Clone(match.Lines)
		}
	}
}

// currentRoastClaim identifies both the panel claim and its regression tag.
func currentRoastClaim(location, claim string) string {
	id := RoastID(location, claim)
	if strings.Contains(claim, regressionTag) {
		return id + "/regression"
	}
	return id
}

func admittedRoastReport(report RoastReportResult, ledger Ledger) RoastReportResult {
	report.Confirmed = slices.DeleteFunc(slices.Clone(report.Confirmed), func(f ReportFinding) bool {
		e, ok := ledger.Entry(f.FindingID)
		if !ok || !live(e) || e.Advisory || !e.Obligation.complete() || !f.Obligation.complete() {
			return true
		}
		identity := e.CurrentRoastClaim
		if identity == "" {
			identity = currentRoastClaim(e.Anchor, e.Text)
		}
		return identity != currentRoastClaim(f.Location, f.Claim)
	})
	return report
}

func obligationRoastVerdict(report RoastReportResult, ledger Ledger) topVerdict {
	filtered := admittedRoastReport(report, ledger)
	if len(regressionItemsFrom(filtered)) != 0 && slices.Contains(report.Qualifiers, "converged") {
		return verdictRegression
	}
	if len(filtered.Confirmed) != 0 {
		return verdictOpen
	}
	return verdictConverged
}

var promotionStatusCheck = wf.Checkf("promotion-review-status", func(o promoOut, _ wf.Ctx) error {
	if o.Status != promoComplete && o.Status != promoIssues {
		return fmt.Errorf("invalid promotion review status %q, want complete or issues", o.Status)
	}
	return nil
}).Accepts(promoOut{Status: promoComplete}).Refuses(promoOut{}, "invalid promotion review status")

func (o promoOut) requiredIssues(requireObligation bool) []string {
	if !requireObligation {
		return o.Issues
	}
	var issues []string
	for _, demand := range o.Demands {
		if demand.admitted() {
			issues = append(issues, demand.Reason)
		}
	}
	return issues
}

func (o promoOut) advisoryIssues(requireObligation bool) []string {
	if !requireObligation {
		return nil
	}
	issues := slices.Clone(o.Issues)
	for _, demand := range o.Demands {
		if !demand.admitted() {
			issues = append(issues, demand.Reason)
		}
	}
	return issues
}

func observedProductDone(c wf.Ctx, r StepBackResult, obs, specObs wf.Observation[shell.Result], headObs wf.Observation[string], owner Owner) bool {
	if r.Decision != "product-done" || checkStepBack(r) != nil {
		return false
	}
	l, err := observedLedger(c, obs)
	if err != nil {
		return false
	}
	l.requireObligation = true
	if len(l.OpenSet(owner)) != 0 {
		return false
	}
	head, err := wf.Observed(c, headObs)
	if err != nil || head == "" {
		return false
	}
	spec, err := wf.Observed(c, specObs)
	if err != nil || spec.Exit != 0 {
		return false
	}
	required := acceptedRequirementIDs(spec.Stdout)
	if len(required) == 0 {
		return false
	}
	return !slices.ContainsFunc(required, func(id string) bool {
		return !slices.ContainsFunc(r.Receipts, func(receipt StepBackReceipt) bool {
			return receipt.Requirement == id && receipt.Identity == head
		})
	})
}

func acceptedRequirementIDs(spec string) []string {
	var ids []string
	for _, row := range requirementBaselineRows(spec) {
		if strings.HasPrefix(row.ID, "B") {
			ids = append(ids, row.ID)
		}
	}
	return ids
}

func admittedPromotionDecision(review promoOut, tree gateTree, parent string, limits leafSizeLimits, requireObligation bool) (applyOut, error) {
	result, err := parkedPromotionDecision(review, tree, parent, limits)
	if err != nil || !requireObligation {
		return result, err
	}
	allowed := map[string]bool{}
	result.Split = false
	for _, row := range review.Rows {
		if row.Obligation.complete() {
			allowed[row.ID] = true
			result.Split = result.Split || row.Verdict == promoSplit
		}
	}
	result.Promoted = slices.DeleteFunc(result.Promoted, func(id string) bool { return !allowed[id] })
	result.Corrections = slices.DeleteFunc(result.Corrections, func(c sizeCorrection) bool { return !allowed[c.ID] })
	return result, nil
}

func admittedAmendPlan(plan BeadPlan) BeadPlan {
	plan.Items = slices.DeleteFunc(plan.Items, func(w WorkItem) bool { return !w.Obligation.complete() || !validSeamClass(w.SeamClass) })
	titles := map[string]bool{}
	for _, item := range plan.Items {
		titles[item.Title] = true
	}
	for i := range plan.Items {
		item := &plan.Items[i]
		item.BlockedBy = slices.DeleteFunc(item.BlockedBy, func(blocker string) bool {
			return !titles[blocker] || !item.admitsDependency(blocker)
		})
	}
	plan.Supersedes = slices.DeleteFunc(plan.Supersedes, func(old beadReplacement) bool { return !titles[old.Replacement] })
	return plan
}

func (item WorkItem) admitsDependency(blocker string) bool {
	return slices.ContainsFunc(item.EdgeObligations, func(edge WorkDependency) bool {
		return edge.Blocker == blocker && edge.Obligation.complete()
	})
}
