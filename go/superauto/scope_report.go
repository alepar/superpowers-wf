package superauto

import (
	"encoding/json"
	"fmt"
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
	return lines, nil
}

var reportScopeObs = shell.Observe(shell.Run("bash", "-c", scopeHistoryReadScript, "scope-history", inRecords(scopeBudgetHistoryPath)).In("{workdir}"))

func reportScope(c wf.Ctx, in *ReportInput) {
	r, err := wf.Observed(c, reportScopeObs)
	if err == nil && r.Exit == 0 {
		in.Scope, err = scopeReportLines(r.Stdout)
	}
	if err != nil || r.Exit != 0 {
		in.Untested = append(in.Untested, "design scope history unavailable; limits and decisions could not be reported")
	}
}
