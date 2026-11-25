package superauto

import (
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// specEditorPrompt matches a prompt that tells its agent to change a spec
// file in the integration worktree.
var specEditorPrompt = regexp.MustCompile(`(?i)\b(amend|edit|rewrite|revise|update|write|patch)\w*\b[^.\n]{0,80}(\bspecs?\b|\[SPEC_FILE_PATH\]|\[ROOT_SPEC_PATH\]|\[SPEC_PATHS\])`)

// specCommittedElsewhere are spec-editing agents whose edits are committed
// by a later state, not on their own success edge, each with where.
var specCommittedElsewhere = map[string]string{
	"super-design/RootBrainstorm": "the brainstorm commits its own spec before answering",
	// The amend's specs are committed by the cycle's specs commit
	// (git.Commit redesign/.../specs), after the amend check.
	"redesign-cycle/Started": "the redesign cycle's specs commit",
}

// notSpecEditors are prompts the pattern matches that edit no spec, each
// with why.
var notSpecEditors = map[string]string{
	"super-design/promotion-reviewer-prompt.md": "\"you did not write this spec\" is about authorship; it reviews",
	"super-design/step-back-prompt.md":          "\"concretely enough to write into the spec\" describes its proposal; it edits nothing",
}

// commits reports whether an edge commits to git.
func commits(e wf.EdgeView) bool {
	return slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "git.commit") })
}

// Scoped Fix submits read-only proposals. Its grade's approval path must
// reach the verified spec commit before claims. Legacy Fix still commits
// directly on each ordinary success edge.
func scopedFixReachesCheckedSpecCommit(v wf.DefView, e wf.EdgeView) bool {
	if v.Name != "super-design" || e.To != "ScopeGraphPrepare[Fix]" {
		return false
	}
	for _, step := range []struct {
		from, to string
		requires string
	}{
		{"ScopeGraphPrepare[Fix]", "ScopeGraphGrade[Fix]", ""},
		{"ScopeGraphGrade[Fix]", "ScopeGraphApply[Fix]", "scope approved the exact tracker delta"},
		{"ScopeGraphApply[Fix]", "ScopeGraphReadBack[Fix]", ""},
		{"ScopeGraphReadBack[Fix]", "DesignFixSpecCommit", ""},
		{"DesignFixSpecCommit", "DesignFixClaims", "scope-design-spec-commit"},
	} {
		index := slices.IndexFunc(v.States, func(s wf.StateView) bool { return s.Name == step.from })
		if index < 0 || !slices.ContainsFunc(v.States[index].Edges, func(next wf.EdgeView) bool {
			return next.To == step.to && (step.requires == "" || next.Label == step.requires ||
				slices.ContainsFunc(next.Effects, func(effect string) bool { return strings.Contains(effect, step.requires) }))
		}) {
			return false
		}
	}
	return true
}

// Every agent that edits a spec in the integration worktree commits it on
// each of its success edges (h3c: the design fix's inline spec amendments
// were never committed, and a later merge lost them).
func TestSpecEditorsCommit(t *testing.T) {
	t.Parallel()
	root := "../../skills"
	walkDefs(topView(t), func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" || !strings.HasPrefix(s.Prompt, "{assets}/") {
				continue
			}
			rel := strings.TrimPrefix(s.Prompt, "{assets}/")
			if _, ok := notSpecEditors[rel]; ok {
				continue
			}
			b, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatal(err)
			}
			m := specEditorPrompt.Find(b)
			if m == nil {
				continue
			}
			if _, ok := specCommittedElsewhere[v.Name+"/"+s.Name]; ok {
				continue
			}
			for _, e := range s.Edges {
				if e.Fallback != "" || e.Class != "" || e.Unreachable {
					continue
				}
				if !commits(e) && !(s.Name == "Fix" && scopedFixReachesCheckedSpecCommit(v, e)) {
					t.Errorf("%s/%s: its prompt %s edits a spec (%q), and its edge %q commits nothing", v.Name, s.Name, rel, m, e.Label)
				}
			}
		}
	})
}
