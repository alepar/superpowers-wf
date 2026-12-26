package superauto

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func runLinkNodeModules(t *testing.T, wt string) {
	t.Helper()
	cmd := exec.Command("python3", "-c", linkWorktreeNodeModulesPy, wt)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("linkWorktreeNodeModulesPy failed: %v\n%s", err, string(out))
	}
}

func TestWorktreeNodeModulesSymlinkCleanStatusAndExclude(t *testing.T) {
	t.Parallel()
	if strings.ContainsAny(pyLinkNodeModulesHelper, "{}'") || strings.ContainsAny(linkWorktreeNodeModulesPy, "{}'") {
		t.Fatalf("worktree link scripts must contain zero braces or single quotes")
	}

	// Case 1: Repo with git-ignored node_modules/ -> symlink created, clean status, survives git clean -fdq, clean removal.
	t.Run("ignored_node_modules", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		_ = commitInWorktree(t, repo, ".gitignore", "node_modules/\n.worktrees/\n", "ignore node_modules")
		nmPkg := filepath.Join(repo, "node_modules", "demo-pkg")
		if err := os.MkdirAll(nmPkg, 0o755); err != nil {
			t.Fatal(err)
		}
		markerFile := filepath.Join(nmPkg, "index.js")
		if err := os.WriteFile(markerFile, []byte("module.exports = 42;\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		wt := filepath.Join(repo, ".worktrees", "task-1")
		testGitCmd(t, repo, "worktree", "add", "-q", "-b", "task/one", wt, "main")
		runLinkNodeModules(t, wt)
		// Idempotent second call.
		runLinkNodeModules(t, wt)

		wtNM := filepath.Join(wt, "node_modules")
		fi, err := os.Lstat(wtNM)
		if err != nil || fi.Mode()&os.ModeSymlink == 0 {
			t.Fatalf("expected %s to be a symlink, got fi=%v err=%v", wtNM, fi, err)
		}
		if got, err := os.ReadFile(filepath.Join(wtNM, "demo-pkg", "index.js")); err != nil || !strings.Contains(string(got), "42") {
			t.Fatalf("read through node_modules symlink failed: %q %v", string(got), err)
		}
		if status := testGitCmd(t, wt, "status", "--porcelain", "--untracked-files=all"); status != "" {
			t.Fatalf("linked worktree git status dirty after symlink: %q", status)
		}
		id, err := CaptureSuiteIdentity(context.Background(), wt, filepath.Join(t.TempDir(), "records"))
		if err != nil || !validSuiteIdentity(id) {
			t.Fatalf("CaptureSuiteIdentity saw dirty/invalid worktree: %+v err=%v", id, err)
		}

		// git clean -fdq (used by replay harnesses) must preserve the ignored node_modules symlink.
		if err := os.WriteFile(filepath.Join(wt, "scratch.tmp"), []byte("tmp"), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, wt, "clean", "-fdq")
		if _, err := os.Lstat(wtNM); err != nil {
			t.Fatalf("git clean -fdq removed node_modules symlink: %v", err)
		}

		// Removing the linked worktree leaves root node_modules untouched.
		testGitCmd(t, repo, "worktree", "remove", wt)
		if _, err := os.Stat(markerFile); err != nil {
			t.Fatalf("root node_modules marker missing after worktree remove: %v", err)
		}
	})

	// Case 2: Repo WITHOUT node_modules in .gitignore -> /node_modules appended idempotently to info/exclude, status stays clean.
	t.Run("unignored_node_modules_updates_info_exclude", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		if err := os.MkdirAll(filepath.Join(repo, "node_modules", "pkg"), 0o755); err != nil {
			t.Fatal(err)
		}
		wt := filepath.Join(t.TempDir(), "ext-wt")
		testGitCmd(t, repo, "worktree", "add", "-q", "--detach", wt, "main")
		runLinkNodeModules(t, wt)
		runLinkNodeModules(t, wt)

		if status := testGitCmd(t, wt, "status", "--porcelain", "--untracked-files=all"); status != "" {
			t.Fatalf("linked worktree git status dirty when .gitignore lacks node_modules: %q", status)
		}
		exclPath := testGitCmd(t, wt, "rev-parse", "--git-path", "info/exclude")
		if !filepath.IsAbs(exclPath) {
			exclPath = filepath.Join(wt, exclPath)
		}
		exclRaw, err := os.ReadFile(exclPath)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, ln := range strings.Split(string(exclRaw), "\n") {
			if strings.TrimSpace(ln) == "/node_modules" {
				count++
			}
		}
		if count != 1 {
			t.Fatalf("info/exclude has %d /node_modules lines, want 1:\n%s", count, string(exclRaw))
		}
		testGitCmd(t, repo, "worktree", "remove", wt)
	})

	// Case 3: Repo without node_modules/ -> no symlink created and info/exclude untouched.
	t.Run("no_node_modules_noop", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		wt := filepath.Join(t.TempDir(), "plain-wt")
		testGitCmd(t, repo, "worktree", "add", "-q", "--detach", wt, "main")
		runLinkNodeModules(t, wt)
		if _, err := os.Lstat(filepath.Join(wt, "node_modules")); !os.IsNotExist(err) {
			t.Fatalf("unexpected node_modules in non-Node repo: %v", err)
		}
		testGitCmd(t, repo, "worktree", "remove", wt)
	})
}
