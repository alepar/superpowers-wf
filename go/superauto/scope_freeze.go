package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func checkFrozenScope(before, after string) error {
	if before == "" {
		return nil
	}
	decode := func(raw string) (map[string]bdDumpIssue, error) {
		var rows []bdDumpIssue
		if err := json.Unmarshal([]byte(raw), &rows); err != nil {
			return nil, err
		}
		out := map[string]bdDumpIssue{}
		for _, r := range rows {
			for _, dep := range r.Dependencies {
				if r.Parent == "" && dep.Type == "parent-child" {
					r.Parent = dep.DependsOn
				}
			}
			out[r.ID] = r
		}
		return out, nil
	}
	old, err := decode(before)
	if err != nil {
		return err
	}
	now, err := decode(after)
	if err != nil {
		return err
	}
	children := map[string]int{}
	for _, row := range old {
		children[row.Parent]++
	}
	for id, row := range now {
		if row.Status == "closed" {
			continue
		}
		prior, exists := old[id]
		kind := structuralKind(gateBead{Title: row.Title, Labels: row.Labels})
		if exists && kind != structuralKind(gateBead{Title: prior.Title, Labels: prior.Labels}) {
			return fmt.Errorf("scope frozen: %s changed between structural and material work", id)
		}
		if kind != "" {
			continue
		}
		if exists && prior.IssueType == "epic" && children[id] == 0 && slices.Contains(prior.Labels, "sp:needs-design") && row.IssueType == "epic" {
			return fmt.Errorf("scope frozen: %s revives a pending promotion", id)
		}
		if !exists || (prior.Status == "closed" && row.Status != "closed") || row.Parent != prior.Parent || (row.IssueType == "epic" && prior.IssueType != "epic") {
			return fmt.Errorf("scope frozen: %s adds, promotes, reopens or reparents material work; retain the frozen tree and park decomposition findings", id)
		}
	}
	return nil
}

func frozenScopeBaseline(history string) (string, error) {
	for _, line := range strings.Split(history, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct {
			Record scopeDecision `json:"record"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return "", err
		}
		if row.Record.Answer == "freeze" {
			return row.Record.RawTree, nil
		}
	}
	return "", nil
}

func frozenScopeCheck[O any](tree wf.Observation[shell.Result], example O) wf.Check[O] {
	check := wf.Checkf("frozen-scope", func(_ O, c wf.Ctx) error {
		history, err := wf.Observed(c, reportScopeObs)
		if err != nil {
			return err
		}
		if history.Exit != 0 {
			return fmt.Errorf("scope history unavailable")
		}
		before, err := frozenScopeBaseline(history.Stdout)
		if err != nil || before == "" {
			return err
		}
		after, err := wf.Observed(c, tree)
		if err != nil {
			return err
		}
		if after.Exit != 0 {
			return fmt.Errorf("scope tree unavailable")
		}
		return checkFrozenScope(before, after.Stdout)
	}).Observes(reportScopeObs, tree)
	before := `[{"id":"r","issue_type":"epic"},{"id":"a","parent":"r","issue_type":"task"}]`
	b, _ := json.Marshal(map[string]any{"id": "scope/1", "record": scopeDecision{Answer: "freeze", RawTree: before}})
	return check.Accepts(example, wf.ExampleObserved(reportScopeObs, shell.Result{Stdout: string(b)}), wf.ExampleObserved(tree, shell.Result{Stdout: before})).
		Refuses(example, "material work added after freeze", wf.ExampleObserved(reportScopeObs, shell.Result{Stdout: string(b)}), wf.ExampleObserved(tree, shell.Result{Stdout: `[{"id":"r","issue_type":"epic"},{"id":"b","parent":"r","issue_type":"task"}]`}))
}
