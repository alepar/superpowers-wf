// Package evalenv is the one environment every eval tier and its tests run
// under, so a run touches only the directories it prints.
//
// Owns: which inherited variables a run must not see (session ids, harness
// markers, git repository selectors), the assignments that pin HOME, XDG state
// and config and git's global and system config under one root, and turning
// bd metrics off there (bd has no environment opt-out, it writes $HOME/.config/bd), and
// pinning bd to the eval repo's tracker in the state-dir sidecar (StateFile).
// Does not: create the repo, start the run or decide the root; the caller does.
// Extend by: a new inherited variable is one name in Scrubbed, a new pinned
// assignment is one line in Pinned, and a new per-test guarantee is one step
// in Isolate, the one entry point every test that execs git, bd or gh calls.
package evalenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Scrubbed are inherited variables a run must not see. The harness markers
// (CLAUDECODE, CLAUDE_CODE_ENTRYPOINT, CODEX_THREAD_ID) are among them: a run
// that depends on a harness names it with --harness instead of inheriting
// whichever session launched the tests.
var Scrubbed = []string{"CLAUDE_CODE_SESSION_ID", "CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_THREAD_ID", "ANTIGRAVITY_CONVERSATION_ID", "ANTIGRAVITY_APP_DATA_DIR", "PI_SESSION_ID", "HERMES_SESSION_ID", "HERMES_DELEGATED_CHILD_CONTEXT", "OPENCODE", "GIT_DIR", "GIT_WORK_TREE",
	"GIT_INDEX_FILE", "GIT_COMMON_DIR", "GIT_OBJECT_DIRECTORY", "GIT_ALTERNATE_OBJECT_DIRECTORIES", "BEADS_DIR"}

// Pinned are the assignments that keep a run under root.
func Pinned(root string) []string {
	home := filepath.Join(root, "home")
	return []string{
		"HOME=" + home,
		"XDG_STATE_HOME=" + filepath.Join(root, "state"),
		"XDG_CONFIG_HOME=" + filepath.Join(home, ".config"),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_CONFIG_GLOBAL=" + os.DevNull,
		"GIT_AUTHOR_NAME=eval", "GIT_AUTHOR_EMAIL=eval@example.invalid", "GIT_AUTHOR_DATE=2026-01-01T00:00:00Z",
		"GIT_COMMITTER_NAME=eval", "GIT_COMMITTER_EMAIL=eval@example.invalid", "GIT_COMMITTER_DATE=2026-01-01T00:00:00Z",
	}
}

func name(kv string) string {
	k, _, _ := strings.Cut(kv, "=")
	return k
}

// Build returns base with Scrubbed removed and Pinned applied.
func Build(base []string, root string) []string {
	drop := map[string]bool{}
	for _, k := range Scrubbed {
		drop[k] = true
	}
	for _, kv := range Pinned(root) {
		drop[name(kv)] = true
	}
	var env []string
	for _, kv := range base {
		if !drop[name(kv)] {
			env = append(env, kv)
		}
	}
	return append(env, Pinned(root)...)
}

// StateFile is the content of the state-dir `env` sidecar the workflow binary
// applies to itself (and so to the scripts it runs): a K=V line per pinned
// assignment and a -K line per scrubbed variable, then BEADS_DIR=<repo>/.beads
// last (the scrub of an inherited BEADS_DIR comes first, the pin wins), so bd
// in a run worktree reads the eval repo's tracker and not a fork of its own.
func StateFile(root, repo string) string {
	var b strings.Builder
	for _, kv := range Pinned(root) {
		b.WriteString(kv + "\n")
	}
	for _, k := range Scrubbed {
		b.WriteString("-" + k + "\n")
	}
	b.WriteString("BEADS_DIR=" + filepath.Join(repo, ".beads") + "\n")
	return b.String()
}

// Setup makes the directories and turns bd metrics off under root. It skips the
// metrics step when bd is absent.
func Setup(root string) error {
	for _, kv := range Pinned(root) {
		if k, v, _ := strings.Cut(kv, "="); k == "HOME" || k == "XDG_STATE_HOME" || k == "XDG_CONFIG_HOME" {
			if err := os.MkdirAll(v, 0o755); err != nil {
				return err
			}
		}
	}
	bd, err := exec.LookPath("bd")
	if err != nil {
		return nil
	}
	cmd := exec.Command(bd, "metrics", "off")
	cmd.Env = Build(os.Environ(), root)
	cmd.Dir = root
	if out, err := cmd.CombinedOutput(); err != nil {
		return &setupError{err, strings.TrimSpace(string(out))}
	}
	return nil
}

type setupError struct {
	err error
	out string
}

func (e *setupError) Error() string { return "bd metrics off: " + e.err.Error() + "\n" + e.out }
func (e *setupError) Unwrap() error { return e.err }

// Apply is Build for a test: t.Setenv per pair, and t.Setenv(k, "") plus
// os.Unsetenv(k) per scrubbed name. The interface keeps package testing out of
// the binary, since live.go imports this package.
func Apply(t interface{ Setenv(key, value string) }, root string) {
	for _, kv := range Pinned(root) {
		k, v, _ := strings.Cut(kv, "=")
		t.Setenv(k, v)
	}
	for _, k := range Scrubbed {
		t.Setenv(k, "") // registers the restore of the original value
		os.Unsetenv(k)
	}
}

// TB is the part of testing.TB that Isolate uses; the interface keeps package
// testing out of the binary, since live.go imports this package.
type TB interface {
	Helper()
	TempDir() string
	Setenv(key, value string)
	Fatal(args ...any)
}

// IsolateProcess is Isolate for a whole test binary, called from TestMain: it
// makes a root under the system temp dir, applies the scrub and the pins with
// os.Setenv, puts the failing gh shim first on PATH and runs Setup. It keeps the
// caller's Go build and module caches (read before HOME moves), so a binary the
// tests build afterwards neither rebuilds the standard library nor downloads
// modules. Tests of that binary then need no per-test t.Setenv and may run in
// parallel. The caller removes the returned root with RemoveRoot.
func IsolateProcess() (string, error) {
	root, err := isolateProcess()
	if err != nil && root != "" {
		// A failed isolation leaves nothing behind for the caller to remove.
		RemoveRoot(root)
		return "", err
	}
	return root, err
}

func isolateProcess() (string, error) {
	var caches []string
	if out, err := exec.Command("go", "env", "GOCACHE", "GOMODCACHE").Output(); err == nil {
		if v := strings.Fields(string(out)); len(v) == 2 {
			caches = []string{"GOCACHE=" + v[0], "GOMODCACHE=" + v[1]}
		}
	}
	root, err := os.MkdirTemp("", "evalenv-")
	if err != nil {
		return "", err
	}
	for _, k := range Scrubbed {
		os.Unsetenv(k)
	}
	for _, kv := range Pinned(root) {
		k, v, _ := strings.Cut(kv, "=")
		os.Setenv(k, v)
	}
	shim := filepath.Join(root, "shim")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		return root, err
	}
	if err := os.WriteFile(filepath.Join(shim, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		return root, err
	}
	os.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, kv := range caches {
		k, v, _ := strings.Cut(kv, "=")
		os.Setenv(k, v)
	}
	return root, Setup(root)
}

// RemoveRoot removes an IsolateProcess root, first making every directory in it
// writable (a Go module cache under it is read-only).
func RemoveRoot(root string) error {
	_ = filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			os.Chmod(p, 0o755)
		}
		return nil
	})
	return os.RemoveAll(root)
}

// Isolate is the one per-test entry point for a test that execs git, bd or gh:
// it makes a root under t.TempDir(), applies the scrub and the pins (restored
// when the test ends), puts a gh that always fails first on PATH so nothing
// reaches the network, and runs Setup. It returns the root.
func Isolate(t TB) string {
	t.Helper()
	root := t.TempDir()
	Apply(t, root)
	shim := filepath.Join(root, "shim")
	if err := os.MkdirAll(shim, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(shim, "gh"), []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", shim+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := Setup(root); err != nil {
		t.Fatal(err)
	}
	return root
}
