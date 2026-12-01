package superauto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// writeRootsEnv points the routine write targets at fresh writable dirs and
// puts a bd on PATH that answers `where` with store (none when store is "").
func writeRootsEnv(t *testing.T, store string) {
	t.Helper()
	base := t.TempDir()
	for _, k := range []string{"GOCACHE", "GOMODCACHE", "TMPDIR"} {
		d := filepath.Join(base, strings.ToLower(k))
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
		t.Setenv(k, d)
	}
	bin := filepath.Join(base, "bin")
	if err := os.MkdirAll(bin, 0o755); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nexit 1\n"
	if store != "" {
		script = "#!/bin/sh\n[ \"$1\" = where ] && echo '" + store + "' && echo '  prefix: t'\n"
	}
	if err := os.WriteFile(filepath.Join(bin, "bd"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
}

func runWriteRoots(dir string) *wf.Refusal {
	return WriteRootsCheck().Run(wf.PreflightContext{Workspace: dir, Harness: "codex"})
}

// readOnly makes dir unwritable for the rest of the test.
func readOnly(t *testing.T, dir string) {
	t.Helper()
	if err := os.Chmod(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o755) })
	if f, err := os.CreateTemp(dir, "root-"); err == nil {
		f.Close()
		os.Remove(f.Name())
		t.Skip("a read-only dir is writable here (running as root)")
	}
}

func TestWriteRootsPassesALinkedWorktree(t *testing.T) {
	dir := probeRepo(t)
	store := filepath.Join(dir, ".beads")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRootsEnv(t, store)
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, dir, "worktree", "add", "-q", "--detach", linked)
	if r := runWriteRoots(linked); r != nil {
		t.Fatalf("refused a writable layout: %+v", r)
	}
	if left, _ := filepath.Glob(filepath.Join(store, ".write-roots-*")); len(left) != 0 {
		t.Errorf("probe files left behind: %v", left)
	}
}

// A linked worktree's .git is a pointer: git writes its metadata dir in the
// main checkout (index, HEAD), which the worktree's own roots do not cover.
func TestWriteRootsRefusesALinkedWorktreesGitDir(t *testing.T) {
	dir := probeRepo(t)
	writeRootsEnv(t, "")
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, dir, "worktree", "add", "-q", "--detach", linked)
	gitDir := gitIn(t, linked, "rev-parse", "--absolute-git-dir")
	readOnly(t, gitDir)
	r := runWriteRoots(linked)
	if r == nil || !strings.Contains(r.Cause, "git dir "+gitDir) ||
		!strings.Contains(r.Remedy, "--add-dir") ||
		!strings.Contains(r.Remedy, "Antigravity") ||
		!strings.Contains(r.Remedy, "read-only") {
		t.Fatalf("refusal = %+v, want git dir named and Codex/Antigravity guidance in remedy", r)
	}
	// Harness-agnostic check: agy receives the same guidance without hardcoded harness switching.
	if rAgy := WriteRootsCheck().Run(wf.PreflightContext{Workspace: linked, Harness: "agy"}); rAgy == nil || rAgy.Remedy != r.Remedy {
		t.Fatalf("agy refusal = %+v, want same harness-agnostic remedy as %+v", rAgy, r)
	}
}

func TestWriteRootsRefusesTheBdStore(t *testing.T) {
	dir := probeRepo(t)
	store := filepath.Join(t.TempDir(), "beads")
	if err := os.MkdirAll(store, 0o755); err != nil {
		t.Fatal(err)
	}
	writeRootsEnv(t, store)
	readOnly(t, store)
	if r := runWriteRoots(dir); r == nil || !strings.Contains(r.Cause, "bd store "+store) {
		t.Fatalf("refusal = %+v, want the bd store named", r)
	}
}

func TestWriteRootsRefusesTMPDIR(t *testing.T) {
	dir := probeRepo(t)
	writeRootsEnv(t, "")
	tmp := os.Getenv("TMPDIR")
	readOnly(t, tmp)
	if r := runWriteRoots(dir); r == nil || !strings.Contains(r.Cause, "TMPDIR "+tmp) {
		t.Fatalf("refusal = %+v, want TMPDIR named", r)
	}
}

// The Go caches count only in a repo with Go code, and only as a warning: a
// populated read-only module cache builds fine offline, so a cache the run may
// never write never refuses it (post-cap 1). A missing cache dir is judged by
// its nearest existing parent and never created.
func TestWriteRootsGoCachesWarnOnlyForGoRepos(t *testing.T) {
	dir := probeRepo(t)
	writeRootsEnv(t, "")
	ro := filepath.Join(t.TempDir(), "ro")
	if err := os.MkdirAll(ro, 0o755); err != nil {
		t.Fatal(err)
	}
	readOnly(t, ro)
	cache := filepath.Join(ro, "go-build")
	t.Setenv("GOCACHE", cache)
	t.Setenv("GOMODCACHE", ro)
	if r := runWriteRoots(dir); r != nil {
		t.Fatalf("a repo with no Go code got %+v over its Go caches", r)
	}
	if err := os.WriteFile(filepath.Join(dir, "go.mod"), []byte("module m\n\ngo 1.22\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	gitIn(t, dir, "add", "go.mod")
	gitIn(t, dir, "commit", "-q", "-m", "go")
	r := runWriteRoots(dir)
	if r == nil || !r.Warn || !strings.Contains(r.Cause, "GOCACHE "+cache) || !strings.Contains(r.Cause, "GOMODCACHE "+ro) {
		t.Fatalf("result = %+v, want a warning naming both Go caches", r)
	}
	if _, err := os.Stat(cache); !os.IsNotExist(err) {
		t.Errorf("the check created %s", cache)
	}
	// A hard target still refuses, and the cache warning does not soften it.
	readOnly(t, os.Getenv("TMPDIR"))
	if r := runWriteRoots(dir); r == nil || r.Warn || !strings.Contains(r.Cause, "TMPDIR ") {
		t.Fatalf("result = %+v, want a refusal naming TMPDIR", r)
	}
}

// Post-cap 3: a path that exists but is not a directory, or that cannot be
// read, is unwritable; only missing components are walked up.
func TestWriteRootsRefusesAFileOrAnUnreadablePath(t *testing.T) {
	dir := probeRepo(t)
	writeRootsEnv(t, "")
	file := filepath.Join(t.TempDir(), "tmpfile")
	if err := os.WriteFile(file, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TMPDIR", file)
	if r := runWriteRoots(dir); r == nil || r.Warn || !strings.Contains(r.Cause, "TMPDIR "+file) {
		t.Fatalf("TMPDIR a regular file: result = %+v, want a refusal", r)
	}
	locked := filepath.Join(t.TempDir(), "locked")
	if err := os.MkdirAll(filepath.Join(locked, "sub"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(locked, 0); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(locked, 0o755) })
	if _, err := os.Stat(filepath.Join(locked, "sub")); err == nil {
		t.Skip("an unsearchable dir is searchable here (running as root)")
	}
	t.Setenv("TMPDIR", filepath.Join(locked, "sub", "tmp"))
	if r := runWriteRoots(dir); r == nil || r.Warn || !strings.Contains(r.Cause, "TMPDIR ") {
		t.Fatalf("TMPDIR under an unsearchable dir: result = %+v, want a refusal", r)
	}
}

// Post-cap 2: the store is the one bd resolves (a redirect, a symlinked
// .beads), canonicalized, and the refusal names the real directory.
func TestWriteRootsResolvesTheBdStore(t *testing.T) {
	dir := probeRepo(t)
	real := filepath.Join(t.TempDir(), "real-beads")
	if err := os.MkdirAll(real, 0o755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(dir, ".beads")
	if err := os.Symlink(real, link); err != nil {
		t.Fatal(err)
	}
	writeRootsEnv(t, link)
	readOnly(t, real)
	canon, err := filepath.EvalSymlinks(real)
	if err != nil {
		t.Fatal(err)
	}
	if r := runWriteRoots(dir); r == nil || r.Warn || !strings.Contains(r.Cause, "bd store "+canon) {
		t.Fatalf("result = %+v, want a refusal naming the resolved store %s", r, canon)
	}
}

func TestWriteRootsRunsBeforeEveryCommittingEntry(t *testing.T) {
	t.Parallel()
	for _, reg := range Registrations() {
		has := false
		for _, c := range reg.Preflight {
			has = has || c.Name == "write-roots"
		}
		if want := reg.Def.Name() != "superroast"; has != want {
			t.Errorf("%s: write-roots preflight = %v, want %v", reg.Def.Name(), has, want)
		}
	}
}
