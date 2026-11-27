package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// scopeDesignSpecTreeScript reads the committed run specs at HEAD. It is a
// skill asset, not an inline argument: the engine binds {name} placeholders in
// every argv string, and script source must never pass through that binder.
const scopeDesignSpecTreeScript = "{assets}/super-auto/scripts/scope-spec-tree.cjs"

type scopeDesignSpecTree struct {
	Head  string            `json:"head"`
	Specs map[string][]byte `json:"specs"`
}

func readScopeDesignSpecTree() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("node", scopeDesignSpecTreeScript, SpecDirPath, fmt.Sprint(baselineSpecLimit)).In("{integrationWorktree}"))
}

func observeScopeDesignSpecTree(c wf.Ctx, read wf.Observation[shell.Result]) scopeDesignSpecTree {
	result, err := wf.Observed(c, read)
	if err != nil || result.Exit != 0 {
		return scopeDesignSpecTree{}
	}
	raw, err := topScopeObservationText(result)
	if err != nil {
		return scopeDesignSpecTree{}
	}
	var out scopeDesignSpecTree
	if json.Unmarshal([]byte(raw), &out) != nil {
		return scopeDesignSpecTree{}
	}
	return out
}

// scopeSpecFault is a spec edit that cannot be graded at all: its committed
// bytes are unreadable, or it changes the person's accepted launch baseline.
// It is a candidate fault, not an ungraded item.
type scopeSpecFault struct{ error }

func scopeDesignSpecDiff(head string, edit designScopedSpecEdit, source scopeDesignSpecTree) (ScopeGradeHunk, error) {
	hunk := ScopeGradeHunk{
		ID:   "spec-diff:" + topScopeDigest([]string{edit.Path, edit.BeforeSHA256, baselineDigest(edit.Replacement)})[:20],
		Path: edit.Path, Status: "modified", Category: "product",
	}
	old, ok := source.Specs[edit.Path]
	if source.Head != head || !ok || baselineDigest(string(old)) != edit.BeforeSHA256 {
		return hunk, scopeSpecFault{fmt.Errorf("committed spec bytes unavailable at candidate head for %s", edit.Path)}
	}
	before := string(old)
	if base := baselineLaunchIdentity(before); base != "" && baselineLaunchIdentity(edit.Replacement) != base {
		return hunk, scopeSpecFault{fmt.Errorf("proposed edit to %s changes the accepted launch baseline", edit.Path)}
	}
	if before == edit.Replacement {
		return hunk, fmt.Errorf("proposed edit to %s has no byte changes", edit.Path)
	}
	oldLines := scopeDesignSpecLines(old)
	newLines := scopeDesignSpecLines([]byte(edit.Replacement))
	if oldLines == nil || newLines == nil {
		return hunk, fmt.Errorf("spec edit %s cannot be projected", edit.Path)
	}
	removed, added, ok := scopeChangedSpecLines(strings.Split(before, "\n"), strings.Split(edit.Replacement, "\n"))
	if !ok {
		return hunk, fmt.Errorf("spec edit %s exceeds the scope projection limit", edit.Path)
	}
	hunk.Deleted, hunk.Added = len(removed), len(added)
	var operative []string
	for _, side := range []struct {
		prefix  string
		indices []int
		lines   []scopeSourceLine
	}{{"-", removed, oldLines}, {"+", added, newLines}} {
		for _, at := range side.indices {
			line := side.lines[at]
			if !line.known {
				return hunk, fmt.Errorf("changed spec text at %s:%d (%s side) mixes rationale with operative text or sits in an HTML comment: "+
					"state the requirement on its own line and move the justification (because, rationale:, we chose) under a Rationale heading", edit.Path, at+1, map[string]string{"-": "committed", "+": "proposed"}[side.prefix])
			}
			if text := strings.TrimSpace(line.text); text != "" {
				operative = append(operative, side.prefix+text)
			}
		}
	}
	hunk.Excerpt = strings.Join(operative, "\n")
	return hunk, nil
}

// scopeDesignSpecLines projects a run spec's markdown for the scope grader.
func scopeDesignSpecLines(data []byte) []scopeSourceLine {
	if !utf8.Valid(data) || bytes.ContainsRune(data, 0) {
		return nil
	}
	return scopeSpecMarkdownLines(string(data))
}

// Skip the unchanged ends and compute a bounded common subsequence for the
// middle. Indices refer to the original blobs so redaction uses real headings.
func scopeChangedSpecLines(old, next []string) (removed, added []int, ok bool) {
	start := 0
	for start < len(old) && start < len(next) && old[start] == next[start] {
		start++
	}
	oldEnd, nextEnd := len(old), len(next)
	for oldEnd > start && nextEnd > start && old[oldEnd-1] == next[nextEnd-1] {
		oldEnd--
		nextEnd--
	}
	rows, cols := oldEnd-start+1, nextEnd-start+1
	if rows > (1<<20)/cols {
		return nil, nil, false
	}
	common := make([]int, rows*cols)
	for i := rows - 2; i >= 0; i-- {
		for j := cols - 2; j >= 0; j-- {
			at := i*cols + j
			if old[start+i] == next[start+j] {
				common[at] = 1 + common[at+cols+1]
			} else {
				common[at] = max(common[at+cols], common[at+1])
			}
		}
	}
	for i, j := 0, 0; i < rows-1 || j < cols-1; {
		switch {
		case i < rows-1 && j < cols-1 && old[start+i] == next[start+j]:
			i++
			j++
		case j == cols-1 || i < rows-1 && common[(i+1)*cols+j] >= common[i*cols+j+1]:
			removed = append(removed, start+i)
			i++
		default:
			added = append(added, start+j)
			j++
		}
	}
	return removed, added, true
}

// designFixGraphPlan is the exact proposal a scoped design fix submits.
func designFixGraphPlan(o fixOut) designGraphPlan {
	p := designGraphPlan{Ops: o.Operations, SpecEdits: o.SpecEdits}
	if len(o.Items) != 0 || len(o.Edges) != 0 || len(o.Applied) != 0 {
		p.Unavailable = "local design repair returned legacy write or claim fields: leave items, edges and applied empty and propose operations and specEdits"
	}
	return p
}

// designFixSettlementsCheck binds each claim to proposed spec bytes and each
// hand-off to a proposed task write.
func designFixSettlementsCheck(o fixOut, p designGraphPlan) error {
	for _, id := range o.Claimed {
		if !slices.ContainsFunc(p.SpecEdits, func(edit designScopedSpecEdit) bool { return slices.Contains(edit.FindingIDs, id) }) {
			return fmt.Errorf("fix %s claims a spec change without exact proposed bytes", id)
		}
	}
	for _, handoff := range o.HandOff {
		if !slices.ContainsFunc(p.Ops, func(op designGraphOp) bool {
			return (op.Kind == "create-task" || op.Kind == "update-task") && op.ID == handoff.Bead && slices.Contains(op.FindingIDs, handoff.Entry)
		}) {
			return fmt.Errorf("fix %s hand-off names bead %s without a matching proposed write", handoff.Entry, handoff.Bead)
		}
	}
	return nil
}

// designFixSpecCheck refuses, at submission, a scoped design fix whose spec
// edits or settlements ScopeGraphPrepare could not project: the same committed
// spec read at the same integration HEAD, so the fixer can correct the bytes
// instead of the design parking in scope quarantine (r21-terra).
func designFixSpecCheck(head wf.Observation[string], specs wf.Observation[shell.Result]) wf.Check[fixOut] {
	check := wf.Checkf("fix-scoped-spec", func(o fixOut, c wf.Ctx) error {
		p := designFixGraphPlan(o)
		if err := designFixSettlementsCheck(o, p); err != nil {
			return err
		}
		if len(p.SpecEdits) == 0 {
			return nil
		}
		tip, err := wf.Observed(c, head)
		if err != nil {
			return err
		}
		source := observeScopeDesignSpecTree(c, specs)
		for _, edit := range p.SpecEdits {
			if _, err := scopeDesignSpecDiff(tip, edit, source); err != nil {
				return err
			}
		}
		return nil
	}).Observes(head, specs)
	const name = "docs/superpowers/specs/demo/demo-design.md"
	const before = "## Goal\n\nPrint the total.\n"
	tree, _ := json.Marshal(map[string]any{"head": "headsha", "specs": map[string][]byte{name: []byte(before)}})
	edit := func(replacement string) fixOut {
		return fixOut{Claimed: []string{"0000000000a1"}, SpecEdits: []designScopedSpecEdit{{Path: name, BeforeSHA256: baselineDigest(before),
			Replacement: replacement, Behavior: "prints the sum", FindingIDs: []string{"0000000000a1"}}}}
	}
	observed := []wf.ExampleRead{wf.ExampleObserved(head, "headsha"), wf.ExampleObserved(specs, shell.Result{Stdout: string(tree)})}
	return check.Accepts(edit("## Goal\n\nPrint the sum.\n"), observed...).
		Refuses(edit("## Goal\n\nPrint the sum because totals confuse.\n"), "changed spec text at "+name+":3 (proposed side) mixes rationale with operative text or sits in an HTML comment: "+
			"state the requirement on its own line and move the justification (because, rationale:, we chose) under a Rationale heading", observed...).
		Refuses(fixOut{Claimed: []string{"0000000000a1"}}, "fix 0000000000a1 claims a spec change without exact proposed bytes", observed...)
}
