package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

const (
	fixerDisputeCause = "disputed by fixer"
	notADefectCause   = "disputed: not a defect"
	disputeUpheld     = "upheld"
	disputeDismissed  = "not-a-defect"
)

// fixDisputeVerdict is the code cross-check's decision on one requested
// dispute. Entry binds the verdict to the ledger snapshot it was asked about.
type fixDisputeVerdict struct {
	Entry    string `json:"entry" maxlen:"2000"`
	Verdict  string `json:"verdict" maxlen:"2000"`
	Reason   string `json:"reason" maxlen:"2000"`
	Severity string `json:"severity,omitempty" maxlen:"2000"`
}

// reviewedDisputeSeverity recognizes a match to a labelled line of the
// original verdict. The fixer's choice of text cannot establish a lower
// severity on a paraphrase, missing label, or conflicting reviewer labels.
func reviewedDisputeSeverity(review, finding string) string {
	if severity := labelledReviewSeverity(review, finding); severity != "" {
		return severity
	}
	return "Blocking"
}

func reviewClaim(text string) string {
	text = oneLineText(text)
	if label, claim, _ := strings.Cut(text, ":"); label == "Critical" || label == "Important" {
		return strings.TrimSpace(claim)
	}
	return text
}

func labelledReviewSeverity(review, finding string) string {
	finding = reviewClaim(finding)
	important := false
	for _, row := range strings.Split(review, "\n") {
		row = oneLineText(row)
		label, claim, ok := strings.Cut(row, ":")
		if !ok || finding == "" || finding != strings.TrimSpace(claim) {
			continue
		}
		if label == "Critical" {
			return "Blocking"
		}
		important = important || label == "Important"
	}
	if important {
		return "Should-fix"
	}
	return ""
}

// retainDisputeReview takes stronger reviewer evidence without altering the
// verdict or using another fix attempt. A later weak report cannot erase it.
func retainDisputeReview(e LedgerEntry, report codeDispute) (LedgerEntry, bool) {
	if strings.TrimSpace(report.ReviewReason) == "" {
		return e, false
	}
	incoming := labelledReviewSeverity(report.ReviewReason, report.Finding)
	retained := labelledReviewSeverity(e.ReviewReason, e.Text)
	raise := e.Severity != "Blocking" && incoming != "Should-fix"
	strongerEvidence := ledgerSeverityRank(incoming) > ledgerSeverityRank(retained)
	if strongerEvidence || raise && retained == "" {
		e.ReviewReason = report.ReviewReason
	}
	if raise {
		e = blockingDispute(e)
	}
	return e, raise || strongerEvidence
}

// A later review can change the severity label on the same claim. Match that
// claim within its original task without changing any recorded ledger ID.
func (l Ledger) adjudicatedTaskDispute(task, finding string) (LedgerEntry, bool) {
	claim := reviewClaim(finding)
	for _, text := range []string{finding, claim, "Critical: " + claim, "Important: " + claim} {
		e, ok := l.Entry(DisputeID(task, text))
		if !ok || e.Source != SourceTaskFix {
			continue
		}
		if _, upheld := upheldDispute(e); upheld || strings.HasPrefix(e.Reason, notADefectCause) {
			return e, true
		}
	}
	return LedgerEntry{}, false
}

func blockingDispute(e LedgerEntry) LedgerEntry {
	e.Severity = "Blocking"
	e.Reason, e.Limited = limitationOf(e.Reason), nil
	return e
}

func disputeSeverity(e LedgerEntry) string {
	if e.Severity == "Blocking" {
		return e.Severity
	}
	return reviewedDisputeSeverity(e.ReviewReason, e.Text)
}

// disputeSeverityFloor repairs legacy live disputes before code-roast
// readiness. A prior judge's higher severity is retained.
func (l Ledger) disputeSeverityFloor() Ledger {
	for _, e := range l.Entries {
		_, upheld := upheldDispute(e)
		if live(e) && (isFixerDispute(e) || upheld) && e.Severity != "Blocking" &&
			disputeSeverity(e) == "Blocking" {
			l = l.Update(blockingDispute(e))
		}
	}
	return l
}

func isFixerDispute(e LedgerEntry) bool {
	return e.Source == SourceTaskFix && (e.Reason == fixerDisputeCause || strings.HasPrefix(e.Reason, fixerDisputeCause+":"))
}

func pendingFixerDisputes(l Ledger) []string {
	var ids []string
	for _, e := range l.Entries {
		if NeedsDecision(e) && isFixerDispute(e) {
			ids = append(ids, e.ID)
		}
	}
	return ids
}

func checkFixDisputeVerdicts(votes []fixDisputeVerdict, ids []string, l Ledger) error {
	pending := make(map[string]bool, len(ids))
	for _, id := range ids {
		pending[id] = true
	}
	for _, v := range votes {
		if !pending[v.Entry] {
			return fmt.Errorf("unexpected or repeated fixer dispute %q", v.Entry)
		}
		if v.Verdict != disputeUpheld && v.Verdict != disputeDismissed {
			return fmt.Errorf("fixer dispute %s needs upheld or not-a-defect", v.Entry)
		}
		if strings.TrimSpace(v.Reason) == "" {
			return fmt.Errorf("fixer dispute %s needs the judge's reason", v.Entry)
		}
		if v.Severity != "" {
			if v.Severity != "Blocking" && v.Severity != "Should-fix" {
				return fmt.Errorf("fixer dispute %s needs Blocking or Should-fix severity", v.Entry)
			}
			e, ok := l.Entry(v.Entry)
			if !ok || ledgerSeverityRank(v.Severity) < ledgerSeverityRank(disputeSeverity(e)) {
				return fmt.Errorf("fixer dispute %s cannot lower the review severity", v.Entry)
			}
		}
		delete(pending, v.Entry)
	}
	if len(pending) != 0 {
		return fmt.Errorf("judge must answer every requested fixer dispute")
	}
	return nil
}

// parkFixerDisputes retains unanswered disputes when autonomous cross-check
// is unavailable. They prevent readiness without another person gate.
func (l Ledger) parkFixerDisputes(ids []string) Ledger {
	for _, id := range ids {
		if e, ok := l.Entry(id); ok && NeedsDecision(e) && isFixerDispute(e) {
			e.Reason += ". Autonomous cross-check unavailable."
			if kept, err := KeepEntry(e, true); err == nil {
				l = l.Update(kept)
			}
		}
	}
	return l
}

func (l Ledger) recordUnlandedDispute(report codeDispute) (Ledger, bool) {
	e, ok := l.Entry(report.FixEntry)
	if !ok || !live(e) || normText(reviewClaim(report.Finding)) != normText(reviewClaim(e.Text)) {
		return l, false
	}
	judgment, upheld := upheldDispute(e)
	if !upheld || report.FixSeq <= judgment.Seq || report.FixSeq != lastAttemptSeq(e, "code-roast") {
		return l, false
	}
	e, revised := retainDisputeReview(e, report)
	if _, recorded := unlandedDispute(e); recorded {
		if revised {
			l = l.Update(e)
		}
		return l, true
	}
	ev := stand(e, EventDisputeUnlanded)
	ev.Reason = report.Reason
	e.History = append(e.History, ev)
	return l.Update(e), true
}

func unlandedDispute(e LedgerEntry) (LedgerEvent, bool) {
	for _, ev := range e.History {
		if ev.Event == EventDisputeUnlanded {
			return ev, true
		}
	}
	return LedgerEvent{}, false
}

func (l Ledger) decideFixerDisputes(votes []fixDisputeVerdict) Ledger {
	for _, v := range votes {
		e, ok := l.Entry(v.Entry)
		if !ok || e.Status != StatusEscalated || !isFixerDispute(e) {
			continue
		}
		reasons := e.Reason + ". Cross-check: " + strings.Join(strings.Fields(v.Reason), " ")
		if v.Verdict == disputeDismissed {
			e = setDeferred(e, notADefectCause+". "+reasons)
			e.Parked = false
		} else {
			e.Severity = disputeSeverity(e)
			if v.Severity == "Blocking" {
				e.Severity = v.Severity
			}
			e.Status, e.Parked, e.Reason = StatusOpen, false, reasons
			ev := stand(e, EventDisputeUpheld)
			ev.Reason = reasons
			e.History = append(e.History, ev)
		}
		l = l.Update(e)
	}
	return l
}

func upheldDispute(e LedgerEntry) (LedgerEvent, bool) {
	for i := len(e.History) - 1; i >= 0; i-- {
		if ev := e.History[i]; ev.Event == EventDisputeUpheld {
			return ev, true
		}
	}
	return LedgerEvent{}, false
}

// finishDisputeAttempts confines an upheld dispute to one fix pass. Settlement
// of a landed fix already ran; a failed attempt proceeds through the same
// spent/limitation handling as ordinary fixes.
func finishDisputeAttempts(l Ledger, site string, round int, canTry bool, beads []bd.Issue, epic string, ran map[string]bool) (Ledger, []string, bool) {
	var ready []string
	var spent bool
	for _, e := range l.Entries {
		judgment, upheld := upheldDispute(e)
		if !upheld || e.Status != StatusOpen {
			continue
		}
		if canTry {
			if lastAttemptSeq(e, site) <= judgment.Seq {
				l = l.Attempt(site, []string{e.ID})
				ready = append(ready, e.ID)
				continue
			}
			// A restart before filing or dispatch reuses the exact attempt
			// and any bead it already filed instead of spending another.
			fixes := attemptedFixBeads(e, beads, epic)
			_, unlanded := unlandedDispute(e)
			notRun := !unlanded
			for _, b := range fixes {
				if ran[b.ID] || b.Status == bd.Closed || b.Status == "deferred" {
					notRun = false
				}
			}
			if notRun {
				ready = append(ready, e.ID)
				continue
			}
		}
		cause := SpentCause(round) + ". Judge upheld: " + judgment.Reason
		if unlanded, ok := unlandedDispute(e); ok {
			cause += ". Fix did not land: " + oneLineText(unlanded.Reason)
		}
		esc, _ := Escalate(e, cause)
		l = l.Update(esc)
		spent = true
	}
	return l, ready, spent
}
