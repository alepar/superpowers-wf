package superauto

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// An imported tree is a directory the run imports rather than writes: a Go
// module vendor tree, or a local copy of a module that a go.mod replace
// directive points at (sw-d3yv, sw-n892). Decompose plans it as one import
// task, scope grading and review see it as one summary, and the files the run
// itself patched under it come back to review as ordinary diffs.

// Paths and commits are the engine's: form.RepoPath (a clean path relative
// to the top level) and form.CommitID (a full object name), sw-tagk.

// ImportSource is how an imported tree can be reproduced: go-vendor (a Go
// module vendor tree, each module compared with the module cache), go-module
// (a local module copy a replace directive points at) or shape (nothing
// reproduces it: only the run's history and the import task's declaration
// say what it patched).
type ImportSource struct{}

const (
	importGoVendor = "go-vendor"
	importGoModule = "go-module"
	importShape    = "shape"
)

func (ImportSource) Name() string     { return "superauto.import-source" }
func (ImportSource) Values() []string { return []string{importGoVendor, importGoModule, importShape} }
func (g ImportSource) Check(s string) error {
	return form.CheckWord(s, g.Values()...)
}
func (g ImportSource) Samples() []string { return g.Values() }

func init() {
	form.Register[ImportSource]()
}

// ImportTree is one imported tree the run changed, as the import-trees
// script reports it. Patched files are reviewed and graded in full; every
// other file under Root counts only toward the summary.
type ImportTree struct {
	Root   form.Of[form.RepoPath] `json:"root"`
	Source form.Of[ImportSource]  `json:"source"`
	// Commit is the first run commit that added a file under Root.
	Commit  form.Of[form.CommitID] `json:"commit"`
	Files   int                    `json:"files"`
	Added   int                    `json:"added"`
	Deleted int                    `json:"deleted"`
	// Patched is every file under Root the run authored: modified after
	// Commit, differing from the reproduction, or declared by a task.
	Patched []form.Of[form.RepoPath] `json:"patched"`
	// Verified is true when Source reproduced the tree offline.
	Verified bool `json:"verified"`
}

// underRoot reports whether p is root or lies beneath it.
func underRoot(p, root form.Of[form.RepoPath]) bool {
	r := root.String()
	return p == root || strings.HasPrefix(p.String(), r+"/")
}

// importTreeOf returns the tree whose root holds p, the deepest one when
// roots nest.
func importTreeOf(trees []ImportTree, p form.Of[form.RepoPath]) (ImportTree, bool) {
	var best ImportTree
	found := false
	for _, t := range trees {
		if underRoot(p, t.Root) && (!found || len(t.Root.String()) > len(best.Root.String())) {
			best, found = t, true
		}
	}
	return best, found
}

// errImportTrees is the refusal of an import-trees report that is not in its
// form.
var errImportTrees = errors.New("import trees")

// decodeImportTrees reads the import-trees script's report. Every tree's root
// lies under a summarized root, no root repeats, and every patched file lies
// under its own tree's root and no deeper tree's.
func decodeImportTrees(raw string) ([]ImportTree, error) {
	var report struct {
		Trees []ImportTree `json:"trees"`
	}
	dec := json.NewDecoder(strings.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil {
		return nil, fmt.Errorf("%w: %v", errImportTrees, err)
	}
	if report.Trees == nil {
		return nil, fmt.Errorf("%w: no trees list", errImportTrees)
	}
	seen := map[form.Of[form.RepoPath]]bool{}
	for _, t := range report.Trees {
		if t.Root.IsZero() || t.Source.IsZero() || t.Commit.IsZero() || t.Patched == nil {
			return nil, fmt.Errorf("%w: a tree lacks root, source, commit or patched", errImportTrees)
		}
		if seen[t.Root] || !importRootAllowed(t.Root) {
			return nil, fmt.Errorf("%w: root %q repeats or lies under no summarized root", errImportTrees, t.Root)
		}
		seen[t.Root] = true
		if t.Files < 1 || t.Added < 0 || t.Deleted < 0 {
			return nil, fmt.Errorf("%w: %q counts", errImportTrees, t.Root)
		}
		if t.Verified && t.Source.String() == importShape {
			return nil, fmt.Errorf("%w: %q is verified with no source", errImportTrees, t.Root)
		}
	}
	for _, t := range report.Trees {
		for _, p := range t.Patched {
			if owner, ok := importTreeOf(report.Trees, p); !ok || owner.Root != t.Root {
				return nil, fmt.Errorf("%w: patched %q lies outside %q", errImportTrees, p, t.Root)
			}
		}
	}
	return report.Trees, nil
}

// importPatched reports whether p is a patched file of one of trees.
func importPatched(trees []ImportTree, p form.Of[form.RepoPath]) bool {
	t, ok := importTreeOf(trees, p)
	return ok && slices.Contains(t.Patched, p)
}

// importPatchedEffect records a task's declared patches as
// {records}/import-patched/task-<id>.json, which the import-trees script
// reads.
func importPatchedEffect(patched []form.Of[form.RepoPath]) wf.Effect {
	raw, _ := json.Marshal(struct {
		Patched []form.Of[form.RepoPath] `json:"patched"`
	}{patched})
	return importPatchedFile(wf.KeyOf("import-patched", "{id}", topScopeDigest(string(raw))[:16]), base64.StdEncoding.EncodeToString(append(raw, '\n')))
}

// importPatchedDeclared is importPatchedEffect's declared form.
func importPatchedDeclared() wf.Effect {
	return importPatchedFile(wf.KeyOf("import-patched", "{id}", "{digest}"), "{content}")
}

func importPatchedFile(key wf.Key, content string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", scopePresentScript, "import-patched",
		effectRecordPath(importPatchedDir+"/task-{id}.json")).WithStdin(content).InTemplate(wf.Template("{workdir}")))
}
