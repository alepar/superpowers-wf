package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func scopeReportLines(history string) ([]string, error) {
	if strings.TrimSpace(history) == "" {
		return nil, nil
	}
	var initial *scopeLimits
	for _, line := range strings.Split(history, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct {
			ID     string          `json:"id"`
			Record json.RawMessage `json:"record"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return nil, err
		}
		if row.ID == "scope-initial" {
			if err := json.Unmarshal(row.Record, &initial); err != nil {
				return nil, err
			}
		}
	}
	if initial == nil {
		return nil, nil
	} // older runs only had coverage decisions
	b, err := readScopeBudget(history, *initial)
	if err != nil {
		return nil, err
	}
	format := func(v scopeLimits) string {
		return fmt.Sprintf("epics %d, depth %d, files %d", v.Epics, v.Depth, v.Files)
	}
	lines := []string{"initial limits: " + format(b.Initial), "limits in force: " + format(b.Limits)}
	for _, d := range b.Decisions {
		line := d.Answer
		if d.Answer == "extend" {
			line += fmt.Sprintf(" %s to %d", d.Dimension, d.Value)
		}
		line += "; observed " + format(d.Counts)
		if d.Degraded {
			line += "; Degraded: decomposition frozen"
		}
		if d.Reason != "" {
			line += "; " + d.Reason
		}
		lines = append(lines, line)
	}
	if out, read, err := freezeOutcomes(history); err != nil {
		return nil, err
	} else if read {
		line := "freeze read back from the tree"
		if len(out.Converted) > 0 {
			line += "; pending promotions kept as tasks: " + strings.Join(out.Converted, ", ")
		}
		if len(out.Failed) > 0 {
			line += "; not converted, still undesigned epics: " + strings.Join(out.Failed, ", ")
		}
		if len(out.Converted)+len(out.Failed) == 0 {
			line += "; no pending promotion to convert"
		}
		lines = append(lines, line)
	}
	return lines, nil
}

// freezeOutcomes is what the run's freezes did, from the freeze/<pass> rows
// ScopeFreezeChecked wrote: the latest read-back (each lists everything
// converted so far and what is still unconverted). read is false when the
// history holds no such row: nothing is known, and nothing is claimed.
func freezeOutcomes(history string) (out scopeFreezeOut, read bool, err error) {
	for _, raw := range strings.Split(history, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var row struct {
			ID     string          `json:"id"`
			Record json.RawMessage `json:"record"`
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return scopeFreezeOut{}, false, err
		}
		if !strings.HasPrefix(row.ID, "freeze/") {
			continue
		}
		var o scopeFreezeOut
		if err := json.Unmarshal(row.Record, &o); err != nil {
			return scopeFreezeOut{}, false, err
		}
		if !read || o.Pass >= out.Pass {
			out, read = o, true
		}
	}
	return out, read, nil
}

// policyFreezeLines is one line per freeze an autonomous run recorded
// without asking (policyFreezeDecision). What it says of the pending
// promotions is what the freeze did, read back from the tree
// (freezeOutcomes): the ids kept as tasks and the ids it could not convert.
// With everything converted the freeze left out further splitting only, so
// the line is a note for the person and no gap. A pending epic it could not
// convert is not built by the code phase: the line says so, and
// ScopeFreezeChecked recorded the gap that makes the run not ready. The
// report and the handback show the line under Needs your decision.
func policyFreezeLines(history string) ([]string, error) {
	out, _, err := freezeOutcomes(history)
	if err != nil {
		return nil, err
	}
	var lines []string
	for _, raw := range strings.Split(history, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var row struct {
			ID     string          `json:"id"`
			Record json.RawMessage `json:"record"`
		}
		if err := json.Unmarshal([]byte(raw), &row); err != nil {
			return nil, err
		}
		if !strings.HasPrefix(row.ID, "scope/") {
			continue
		}
		var d scopeDecision
		if err := json.Unmarshal(row.Record, &d); err != nil {
			return nil, err
		}
		if d.Answer != "freeze" || !d.Policy {
			continue
		}
		count, limit := d.Counts.Epics, d.Before.Epics
		switch d.Dimension {
		case "depth":
			count, limit = d.Counts.Depth, d.Before.Depth
		case "files":
			count, limit = d.Counts.Files, d.Before.Files
		}
		did := "No work was dropped: decomposition stopped and no task was split further"
		if len(out.Failed) > 0 {
			did = "Decomposition stopped and no task was split further"
		}
		if len(out.Converted) > 0 {
			did += "; pending promotions kept as single larger tasks: " + strings.Join(out.Converted, ", ")
		}
		if len(out.Failed) > 0 {
			did += "; these pending promotions could not be turned back into tasks and are still undesigned epics the code phase does not build: " + strings.Join(out.Failed, ", ") + " (recorded as a gap: the run is not ready)"
		}
		lines = append(lines, fmt.Sprintf("design scope frozen without asking (autonomous run): the task tree reached %s %d against a budget of %d. %s. To split further, rerun the design with a larger scope-%s.",
			d.Dimension, count, limit, did, d.Dimension))
	}
	return lines, nil
}

// scopeGradeReceiptsScript prints each recorded scope-grade receipt under
// records directory $1 on its own line.
const scopeGradeReceiptsScript = `set -e; for f in "$1"/scope-grade/*.json; do [ -e "$f" ] || continue; tr -d '\n' < "$f"; printf '\n'; done`

var reportScopeGradeObs = shell.Observe(shell.Run("bash", "-c", scopeGradeReceiptsScript, "scope-grade-receipts", inRecords("")).In("{workdir}"))

// scopeUngradedShown bounds how many ungraded IDs one checkpoint line names.
const scopeUngradedShown = 8

// scopeUngradedLines is one line per grading checkpoint whose receipts
// recorded ungraded items: the IDs, each reason, and where the rest are.
func scopeUngradedLines(receipts string) ([]string, error) {
	return scopeReceiptLines(receipts, func(r ScopeGradeReceipt) []ScopeGradeUngraded { return r.Ungraded }, "item(s) not fully graded, not blocking")
}

// scopeGradeUnappliedReason marks the record of a redirect whose partition
// the run could not apply: it proceeded with the candidate, and the record
// holds the grader's asks as open (sw-lwhe).
const scopeGradeUnappliedReason = "scope redirect partition could not be applied after its return: proceeding with the candidate as it stands; the replaced and deferred work is recorded as open"

// scopeOpenLines is one line per grading checkpoint whose receipts left work
// the grader asked to change open: the IDs and what the grader asked.
func scopeOpenLines(receipts string) ([]string, error) {
	unapplied := map[string]bool{}
	for _, raw := range strings.Split(receipts, "\n") {
		var out scopeGateOutput
		if json.Unmarshal([]byte(raw), &out) == nil && slices.Contains([]string{scopeGradeUnappliedReason, scopeGraphKeptReason, scopeGraphUnwrittenReason}, out.Reason) {
			unapplied[out.Receipt.CandidateID] = true
		}
	}
	return scopeReceiptLines(receipts, func(r ScopeGradeReceipt) []ScopeGradeUngraded {
		open := slices.Clone(r.Open)
		// Work an applied redirect deferred reaches the report with its
		// prerequisite and re-entry (sw-cl86); an unapplied one's record
		// says what it left open.
		if r.Route == "redirect" && r.Partition != nil && !unapplied[r.CandidateID] {
			for _, id := range r.Partition.Deferred {
				reason := "deferred by the scope grade"
				for _, d := range r.Partition.Deferrals {
					if d.ID == id {
						reason += fmt.Sprintf(": prerequisite %s, reason %s, re-entry %s", d.Prerequisite, d.Reason, d.Reentry)
					}
				}
				open = append(open, ScopeGradeUngraded{ID: id, Reason: reason})
			}
		}
		return open
	}, "item(s) left open or deferred")
}

func scopeReceiptLines(receipts string, items func(ScopeGradeReceipt) []ScopeGradeUngraded, what string) ([]string, error) {
	type entry struct{ id, reason string }
	var checkpoints []string
	byCheckpoint := map[string][]entry{}
	seen := map[string]bool{}
	for _, raw := range strings.Split(receipts, "\n") {
		if strings.TrimSpace(raw) == "" {
			continue
		}
		var out scopeGateOutput
		if err := json.Unmarshal([]byte(raw), &out); err != nil {
			return nil, err
		}
		checkpoint := out.Receipt.Checkpoint
		for _, u := range items(out.Receipt) {
			key := checkpoint + "\x00" + u.ID + "\x00" + u.Reason
			if seen[key] {
				continue
			}
			seen[key] = true
			if len(byCheckpoint[checkpoint]) == 0 {
				checkpoints = append(checkpoints, checkpoint)
			}
			byCheckpoint[checkpoint] = append(byCheckpoint[checkpoint], entry{u.ID, u.Reason})
		}
	}
	var lines []string
	for _, checkpoint := range checkpoints {
		entries := byCheckpoint[checkpoint]
		var named []string
		for _, e := range entries[:min(len(entries), scopeUngradedShown)] {
			named = append(named, e.id+" ("+e.reason+")")
		}
		line := fmt.Sprintf("%s: %d %s: %s", checkpoint, len(entries), what, strings.Join(named, "; "))
		if rest := len(entries) - scopeUngradedShown; rest > 0 {
			line += fmt.Sprintf("; %d more in the scope-grade receipts", rest)
		}
		lines = append(lines, line)
	}
	return lines, nil
}

var reportScopeObs = shell.Observe(shell.Run("bash", "-c", scopeHistoryReadScript, "scope-history", inRecords(scopeBudgetHistoryPath)).In("{workdir}"))

func reportScope(c wf.Ctx, in *ReportInput) {
	r, err := wf.Observed(c, reportScopeObs)
	if err == nil && r.Exit == 0 {
		in.Scope, err = scopeReportLines(r.Stdout)
	}
	if err == nil && r.Exit == 0 {
		in.ScopeFrozen, err = policyFreezeLines(r.Stdout)
	}
	if err != nil || r.Exit != 0 {
		in.Untested = append(in.Untested, "design scope history unavailable; limits and decisions could not be reported")
	}
	g, err := wf.Observed(c, reportScopeGradeObs)
	if err == nil && g.Exit == 0 {
		in.ScopeUngraded, err = scopeUngradedLines(g.Stdout)
	}
	if err == nil && g.Exit == 0 {
		in.ScopeOpen, err = scopeOpenLines(g.Stdout)
	}
	if err != nil || g.Exit != 0 {
		in.Untested = append(in.Untested, "scope-grade receipts unavailable; ungraded scope items could not be reported")
	}
}
