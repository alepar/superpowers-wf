package superauto

import (
	"encoding/json"
	"fmt"
	"strings"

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

func scopeDesignSpecDiff(head string, edit designScopedSpecEdit, source scopeDesignSpecTree) (ScopeGradeHunk, error) {
	hunk := ScopeGradeHunk{
		ID:   "spec-diff:" + topScopeDigest([]string{edit.Path, edit.BeforeSHA256, baselineDigest(edit.Replacement)})[:20],
		Path: edit.Path, Status: "modified", Category: "product",
	}
	old, ok := source.Specs[edit.Path]
	if source.Head != head || !ok || baselineDigest(string(old)) != edit.BeforeSHA256 {
		return hunk, fmt.Errorf("committed spec bytes unavailable at candidate head for %s", edit.Path)
	}
	before := string(old)
	if base := baselineLaunchIdentity(before); base != "" && baselineLaunchIdentity(edit.Replacement) != base {
		return hunk, fmt.Errorf("proposed edit to %s changes the accepted launch baseline", edit.Path)
	}
	if before == edit.Replacement {
		return hunk, fmt.Errorf("proposed edit to %s has no byte changes", edit.Path)
	}
	oldLines := scopeReviewSourceLines(edit.Path, old)
	newLines := scopeReviewSourceLines(edit.Path, []byte(edit.Replacement))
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
				return hunk, fmt.Errorf("changed spec text at %s:%d has no operative projection", edit.Path, at+1)
			}
			if text := strings.TrimSpace(line.text); text != "" {
				operative = append(operative, side.prefix+text)
			}
		}
	}
	hunk.Excerpt = strings.Join(operative, "\n")
	return hunk, nil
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
