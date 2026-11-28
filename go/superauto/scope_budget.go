package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
)

func parseScopeLimits(epics, depth, files string) (scopeLimits, error) {
	o := scopeLimits{10, 3, 80}
	for i, raw := range []string{epics, depth, files} {
		if raw == "" {
			continue
		}
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			return scopeLimits{}, fmt.Errorf("scope-%s must be a positive integer", []string{"epics", "depth", "files"}[i])
		}
		*[]*int{&o.Epics, &o.Depth, &o.Files}[i] = n
	}
	return o, nil
}

type scopeDecision struct {
	RawTree   string      `json:"rawTree,omitempty"`
	Before    scopeLimits `json:"before"`
	Answer    string      `json:"answer"`
	Dimension string      `json:"dimension"`
	Value     int         `json:"value,omitempty"`
	Reason    string      `json:"reason,omitempty"`
	Counts    scopeLimits `json:"counts"`
	Degraded  bool        `json:"degraded,omitempty"`
	// Policy marks a freeze an autonomous run recorded without asking.
	Policy bool `json:"policy,omitempty"`
}

// policyFreezeReason is the reason recorded with an autonomous run's freeze.
const policyFreezeReason = "autonomous run: the scope budget gate was answered freeze without asking"

// policyFreezeDecision is the freeze an autonomous run records at the
// checkpoint o instead of asking: the record a person's freeze answer writes,
// marked Policy.
func policyFreezeDecision(o scopeCheckpoint) scopeDecision {
	return scopeDecision{RawTree: o.RawTree, Before: o.Budget.Limits, Answer: string(freezeScope), Dimension: o.Dimension, Reason: policyFreezeReason,
		Counts: o.Counts, Degraded: true, Policy: true}
}

type scopeBudget struct {
	Initial   scopeLimits     `json:"initial"`
	Limits    scopeLimits     `json:"limits"`
	Frozen    bool            `json:"frozen"`
	Decisions []scopeDecision `json:"decisions"`
}

func readScopeBudget(history string, initial scopeLimits) (scopeBudget, error) {
	b := scopeBudget{Initial: initial, Limits: initial}
	for _, line := range strings.Split(history, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var row struct {
			ID     string          `json:"id"`
			Record json.RawMessage `json:"record"`
		}
		if err := json.Unmarshal([]byte(line), &row); err != nil {
			return b, fmt.Errorf("scope history: %w", err)
		}
		if !strings.HasPrefix(row.ID, "scope/") {
			continue
		}
		var decision scopeDecision
		if err := json.Unmarshal(row.Record, &decision); err != nil {
			return b, err
		}
		switch decision.Answer {
		case "extend":
			var limit *int
			switch decision.Dimension {
			case "epics":
				limit = &b.Limits.Epics
			case "depth":
				limit = &b.Limits.Depth
			case "files":
				limit = &b.Limits.Files
			default:
				return b, fmt.Errorf("unknown scope dimension %q", decision.Dimension)
			}
			if decision.Value <= *limit {
				return b, fmt.Errorf("scope extension must increase %s", decision.Dimension)
			}
			*limit = decision.Value
		case "freeze":
			b.Frozen = true
		case "stop":
		default:
			return b, fmt.Errorf("unknown scope answer %q", decision.Answer)
		}
		b.Decisions = append(b.Decisions, decision)
	}
	return b, nil
}

// scopeLimits uses the same units for observed scope and the person's budget.
type scopeLimits struct {
	Epics int `json:"epics"`
	Depth int `json:"depth"`
	Files int `json:"files"`
}

func scopeExceeded(observed, limits scopeLimits) string {
	if observed.Epics > limits.Epics {
		return "epics"
	}
	if observed.Depth > limits.Depth {
		return "depth"
	}
	if observed.Files > limits.Files {
		return "files"
	}
	return ""
}

type scopeDepthCount struct {
	Depth int `json:"depth"`
	Epics int `json:"epics"`
	Tasks int `json:"tasks"`
}

type scopeSubtree struct {
	ID    string `json:"id"`
	Items int    `json:"items"`
}

type scopeFacts struct {
	Counts            scopeLimits       `json:"counts"`
	ByDepth           []scopeDepthCount `json:"byDepth"`
	LargestSubtrees   []scopeSubtree    `json:"largestSubtrees"`
	PendingPromotions int               `json:"pendingPromotions"`
	MissingSize       []string          `json:"missingSize"`
	// MalformedSize lists leaves whose sp_size is present but unreadable
	// (malformed text, a non-object, an empty file path). Like MissingSize
	// it is data, not an error: only a person can say what was meant, so
	// admission holds for one instead of retrying into a stop.
	MalformedSize []scopeMalformedSize `json:"malformedSize,omitempty"`
	// BriefNeeded lists open kept beads still carrying the needs-brief label
	// that the size repair has not declined; the repair briefs them.
	// Unbriefable lists those it declined, with the reason (keptBriefDeclinedPath).
	BriefNeeded []string        `json:"briefNeeded,omitempty"`
	Unbriefable []keptUnbriefed `json:"unbriefable,omitempty"`
	// GateOpen lists kept beads without the needs-brief label whose brief
	// gate is still open: admission has the gate closed.
	GateOpen []string `json:"gateOpen,omitempty"`
}

type scopeMalformedSize struct {
	ID  string `json:"id"`
	Raw string `json:"raw"`
}

// collectScopeFacts reads one root-scoped tracker snapshot. File scope sums
// declarations at the material frontier; parent estimates are replaced by their
// children. Missing declarations stay visible rather than becoming zero work.
func collectScopeFacts(root, raw string) (scopeFacts, error) {
	var rows []bdDumpIssue
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return scopeFacts{}, fmt.Errorf("scope tree: %w", err)
	}
	byID := map[string]bdDumpIssue{}
	children := map[string]int{}
	for _, row := range rows {
		if row.ID == "" {
			return scopeFacts{}, fmt.Errorf("scope tree: empty id")
		}
		if _, exists := byID[row.ID]; exists {
			return scopeFacts{}, fmt.Errorf("scope tree: duplicate %s", row.ID)
		}
		for _, dep := range row.Dependencies {
			if row.Parent == "" && dep.Type == "parent-child" {
				row.Parent = dep.DependsOn
			}
		}
		// A blocker or verify-elsewhere follow-up is filed with no parent,
		// off the tree; it can still carry the root's sp label and so be
		// listed. That shape is no scope. Only that shape, judged on the
		// effective parent (the field or a parent-child dependency): a
		// labelled bead that has a parent, or one that is not a task, is
		// read like any other row, so a misfiled one stays visible.
		if row.ID != root && offTreeBead(row) {
			continue
		}
		byID[row.ID] = row
		if row.Status != "closed" {
			children[row.Parent]++
		}
	}
	if _, ok := byID[root]; !ok {
		return scopeFacts{}, fmt.Errorf("scope tree: missing root %s", root)
	}
	f := scopeFacts{}
	depths := map[int]scopeDepthCount{}
	subtrees := map[string]int{}
	for _, row := range rows {
		row, listed := byID[row.ID]
		if !listed || row.Status == "closed" {
			continue
		}
		depth := 0
		seen := map[string]bool{row.ID: true}
		for at := row.ID; at != root; {
			p := byID[at].Parent
			if _, ok := byID[p]; !ok || seen[p] {
				return scopeFacts{}, fmt.Errorf("scope tree: invalid ancestry for %s", row.ID)
			}
			seen[p] = true
			if p != root {
				subtrees[p]++
			}
			depth++
			at = p
		}
		d := depths[depth]
		d.Depth = depth
		if row.IssueType == "epic" {
			f.Counts.Epics++
			f.Counts.Depth = max(f.Counts.Depth, depth)
			d.Epics++
			if slices.Contains(row.Labels, "sp:needs-design") {
				f.PendingPromotions++
			}
		} else {
			d.Tasks++
		}
		depths[depth] = d
		// The off-tree beads are gone by here: a row still carrying the
		// blocker or verify-elsewhere label sits in the tree and is material.
		kind := structuralKind(gateBead{Title: row.Title, Labels: row.Labels})
		if row.ID == root || children[row.ID] > 0 || (kind != "" && kind != kindBlocker && kind != kindVerifyElsewhere) {
			continue
		}
		if row.IssueType == "epic" && !slices.Contains(row.Labels, "sp:needs-design") {
			continue
		}
		if slices.Contains(row.Labels, labelNeedsBrief) {
			// A kept bead awaiting its brief: its size is the placeholder the
			// brief replaces. A parked (deferred) or claimed one is not
			// offered again.
			if row.Status == "open" && row.Assignee == "" {
				f.BriefNeeded = append(f.BriefNeeded, row.ID)
			}
			continue
		}
		files, declared, err := scopeSizeFiles(row.Metadata["sp_size"])
		if err == nil && slices.ContainsFunc(files, func(file string) bool { return strings.TrimSpace(file) == "" }) {
			err = fmt.Errorf("empty file scope")
		}
		if err != nil {
			f.MalformedSize = append(f.MalformedSize, scopeMalformedSize{ID: row.ID, Raw: string(row.Metadata["sp_size"])})
			continue
		}
		if !declared {
			f.MissingSize = append(f.MissingSize, row.ID)
			continue
		}
		f.Counts.Files += len(files)
	}
	for _, d := range depths {
		f.ByDepth = append(f.ByDepth, d)
	}
	slices.SortFunc(f.ByDepth, func(a, b scopeDepthCount) int { return a.Depth - b.Depth })
	for id, n := range subtrees {
		f.LargestSubtrees = append(f.LargestSubtrees, scopeSubtree{ID: id, Items: n})
	}
	slices.SortFunc(f.LargestSubtrees, func(a, b scopeSubtree) int {
		if a.Items != b.Items {
			return b.Items - a.Items
		}
		return strings.Compare(a.ID, b.ID)
	})
	if len(f.LargestSubtrees) > 5 {
		f.LargestSubtrees = f.LargestSubtrees[:5]
	}
	slices.Sort(f.MissingSize)
	slices.Sort(f.BriefNeeded)
	return f, nil
}

// scopeSizeFiles classifies a bead's sp_size as admission counts it: missing
// (absent, null, the "null" string bd stores, or an object without a files
// list) or declared with its files; anything else is an error. The size
// repair's write script does not mirror it: it writes only over an absent or
// null size and leaves any other present value to a person.
func scopeSizeFiles(v json.RawMessage) (files []string, declared bool, err error) {
	if len(v) == 0 || string(v) == "null" {
		return nil, false, nil
	}
	if v[0] == '"' {
		var encoded string
		if err := json.Unmarshal(v, &encoded); err != nil {
			return nil, false, err
		}
		v = []byte(encoded)
	}
	var size struct {
		Files   []string                 `json:"files"`
		Imports []form.Of[form.RepoPath] `json:"imports"`
	}
	if err := json.Unmarshal(v, &size); err != nil {
		return nil, false, err
	}
	if size.Files == nil {
		return nil, false, nil
	}
	// Each import root is one file scope (sw-d3yv).
	files = slices.Clone(size.Files)
	for _, root := range size.Imports {
		files = append(files, root.String())
	}
	return files, true, nil
}

// offTreeBead reports whether row is a bead the workflow files off the tree:
// a blocker or a verify-elsewhere follow-up, a task with no parent (call it
// after the parent-child dependency has been folded into Parent). The label
// alone does not make it so.
func offTreeBead(row bdDumpIssue) bool {
	return !(gateBead{Labels: row.Labels}).task() && row.Parent == "" && row.IssueType == "task"
}
