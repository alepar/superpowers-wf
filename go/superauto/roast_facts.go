package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

// The fix loop reads a roast round from the typed RoastReportResult the roast
// pipeline writes beside the rendered report (RoastReportJSONPath). Nothing
// below reads the report markdown.

// roastReportJSONPathOf is the typed result beside the rendered report at path.
func roastReportJSONPathOf(path string) string {
	if path == "" {
		return ""
	}
	return strings.TrimSuffix(path, ".md") + ".report.json"
}

// parseRoastReportJSON decodes the typed result and holds it to its check, so a
// truncated or hand-edited file is an unreadable report, never a clean one.
func parseRoastReportJSON(s string) (RoastReportResult, error) {
	var r RoastReportResult
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return RoastReportResult{}, fmt.Errorf("roast report result: %w", err)
	}
	if err := checkRoastReport(r); err != nil {
		return RoastReportResult{}, fmt.Errorf("roast report result: %w", err)
	}
	return r, nil
}

// roastFindingKey is a confirmed finding's `[SEV] <location>` key: the form the
// ledger, the step-back and the scope filter carry.
func roastFindingKey(f ReportFinding) string {
	return "[" + f.Severity + "] " + strings.TrimSpace(f.Location)
}

// roastKeys is the round's confirmed finding keys, one per line, in report order.
func roastKeys(r RoastReportResult) []string {
	keys := make([]string, 0, len(r.Confirmed))
	for _, f := range r.Confirmed {
		keys = append(keys, roastFindingKey(f))
	}
	return keys
}

// roastKeysText is the keys file: one key per line.
func roastKeysText(r RoastReportResult) string {
	if len(r.Confirmed) == 0 {
		return ""
	}
	return strings.Join(roastKeys(r), "\n") + "\n"
}

// roastDegraded reports whether the result is the reporter's fallback: it
// confirms nothing because the reporter failed, so its empty findings are
// never clean.
func roastDegraded(r RoastReportResult) bool {
	return slices.Contains(r.Qualifiers, RoastDegradedQualifier)
}

// roastVerdictOf reduces a roast report to the verdict the fix loop routes on.
// converged is the engine's `converged` qualifier; a confirmed finding whose
// claim carries [fix-regression] makes it a regression.
func roastVerdictOf(r RoastReportResult) topVerdict {
	converged := slices.Contains(r.Qualifiers, "converged")
	regression := len(regressionItemsFrom(r)) > 0
	switch {
	case converged && regression:
		return verdictRegression
	case converged:
		return verdictConverged
	}
	return verdictOpen
}

// regressionItemsFrom is the confirmed findings tagged [fix-regression]. The key
// is the finding's key, the text its claim with the evidence.
func regressionItemsFrom(r RoastReportResult) []regressionItem {
	var out []regressionItem
	for _, f := range r.Confirmed {
		if !strings.Contains(f.Claim, regressionTag) {
			continue
		}
		out = append(out, regressionItem{Key: roastFindingKey(f), Text: roastFindingKey(f) + " — " + oneLine(f.Claim) + "\nevidence: " + oneLine(f.Evidence)})
	}
	return out
}
