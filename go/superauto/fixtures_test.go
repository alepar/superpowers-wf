package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// preflightReadyRepo is the one place a scripted entry test gets a repo that
// passes the entry's preflight: a git repo on branch with one empty commit,
// isolated from the host environment. Every scripted entry test that needs a
// workspace builds it here, so a new preflight requirement is satisfied once,
// in this file, and no test needs editing.
//
// Extend by: a new preflight requirement on the workspace is one more call
// below, next to writeGitAuthoritySection; never a per-test setup step.
func preflightReadyRepo(t *testing.T, branch string) string {
	t.Helper()
	isolate(t)
	dir := t.TempDir()
	for _, argv := range [][]string{{"init", "-q", "-b", branch}, {"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "x"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, argv...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", argv, err, out)
		}
	}
	writeGitAuthoritySection(t, dir)
	return dir
}

// writeGitAuthoritySection is the single place the managed git-authority
// section of the fixture's AGENTS.md is written and committed (the preflight
// reads the committed base, never the working tree). CLAUDE.md is left absent, so
// AGENTS.md alone carries the section.
func writeGitAuthoritySection(t *testing.T, dir string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(ApplyGitAuthority("")), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, argv := range [][]string{{"add", "AGENTS.md"}, {"-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "git authority"}} {
		if out, err := exec.Command("git", append([]string{"-C", dir}, argv...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", argv, err, out)
		}
	}
}

// fixtureAssets supplies every statically referenced asset. Simulations mock shell
// commands, so stable placeholder bytes suffice; prompt tests overwrite the files
// whose contents they exercise.
var fixtureAssetPaths = sync.OnceValue(func() []string {
	seen := map[string]bool{}
	var visit func(wf.DefView)
	visit = func(v wf.DefView) {
		for path := range v.Assets {
			seen[path] = true
		}
		for _, child := range v.Children {
			visit(child)
		}
	}
	for _, r := range Registrations() {
		visit(wf.Inspect(r.Def))
	}
	paths := make([]string, 0, len(seen))
	for path := range seen {
		paths = append(paths, path)
	}
	return paths
})

func fixtureAssets(t *testing.T) string {
	t.Helper()
	root := t.TempDir()
	_, source, _, _ := runtime.Caller(0)
	for _, rel := range fixtureAssetPaths() {
		path := filepath.Join(root, rel)
		info, err := os.Stat(filepath.Join(filepath.Dir(source), "..", "..", "skills", rel))
		if err == nil && info.IsDir() {
			if err := os.MkdirAll(path, 0o755); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		body := []byte("fixture asset " + rel + "\n")
		// The progress ledger's writer, the format marker and the run record's
		// writer (sw-y7pu 6c) run for real in effects: they, the record kinds
		// the progress writer imports and the vocabulary they load are the
		// real files, whichever of them the walk meets first (a placeholder
		// never overwrites one).
		// A typed template is checked when its state issues, so it keeps
		// its real bytes, as do the files it includes.
		if strings.HasSuffix(rel, ".tmpl.md") {
			data, err := os.ReadFile(filepath.Join(filepath.Dir(source), "..", "..", "skills", rel))
			if err != nil {
				t.Fatal(err)
			}
			body = data
		}
		if slices.Contains(realFixtureAssets, rel) {
			for _, real := range realFixtureAssets {
				data, err := os.ReadFile(filepath.Join(filepath.Dir(source), "..", "..", "skills", real))
				if err != nil {
					t.Fatal(err)
				}
				if err := os.MkdirAll(filepath.Dir(filepath.Join(root, real)), 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(root, real), data, 0o644); err != nil {
					t.Fatal(err)
				}
			}
			continue
		}
		if err := os.WriteFile(path, body, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// realFixtureAssets are the asset files a fixture tree holds for real: they
// run in effects (progress-ledger.mjs with its imports, format-marker.mjs,
// run-record.mjs).
var realFixtureAssets = []string{"super-code/scripts/progress-ledger.mjs", "super-code/scripts/format-marker.mjs", "super-auto/scripts/run-record.mjs", VocabularyJSONPath}
