package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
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
