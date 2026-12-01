package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/superpowers-wf/go/superauto"
)

// gitRepo makes a repo with one commit in a temp dir; bd adds a tracker.
func gitRepo(t *testing.T, bd bool) string {
	t.Helper()
	dir := t.TempDir()
	argvs := [][]string{{"git", "init", "-q", "-b", "main"},
		{"git", "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "init"}}
	if bd {
		argvs = append(argvs, []string{"bd", "init", "--quiet", "--prefix", "en"})
	}
	for _, argv := range argvs {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
	writeGitAuthoritySection(t, dir)
	return dir
}

// writeGitAuthoritySection is the binary-level mirror of superauto's fixture
// hook of the same name (go/superauto/fixtures_test.go, preflightReadyRepo): the
// one place this package's repo fixtures get the managed git-authority section,
// committed because the preflight reads the committed base. It applies the
// section to whatever AGENTS.md (and CLAUDE.md, when it carries its own bd block)
// the fixture already has, so a bd init's files are kept.
func writeGitAuthoritySection(t *testing.T, dir string) {
	t.Helper()
	read := func(f string) string {
		b, _ := os.ReadFile(filepath.Join(dir, f))
		return string(b)
	}
	files := superauto.GitAuthorityFiles(read("CLAUDE.md"))
	for _, f := range files {
		if err := os.WriteFile(filepath.Join(dir, f), []byte(superauto.ApplyGitAuthority(read(f))), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	for _, argv := range [][]string{append([]string{"git", "add"}, files...), {"git", "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "-m", "git authority"}} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
}

// superBin runs the built binary in dir and returns stdout, stderr and the exit code.
func superBin(t *testing.T, bin, dir string, args ...string) (string, string, int) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	var out, er bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &er
	err := cmd.Run()
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		t.Fatalf("%s %v: %v", bin, args, err)
	}
	return out.String(), er.String(), cmd.ProcessState.ExitCode()
}

func stubAssets(t *testing.T) string {
	t.Helper()
	skillsRoot, err := filepath.Abs(filepath.Join("..", "..", "evals", "testdata", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	return skillsRoot
}

func superautoArgs(t *testing.T, repo, state string, extra ...string) []string {
	t.Helper()
	return append([]string{"run", "superauto", "--state-dir", state, "--workspace", repo,
		"--assets", stubAssets(t), "--param", "skillVersion=6.8",
		"--param", "goal=Add a tiny calculator", "--param", "suite-command=true"}, extra...)
}

// A repo whose .git is read-only is refused through the real binary before the
// run exists: exit 2, the git-writable cause and a fix line, no state written.
func TestReadOnlyGitRefusedThroughTheBinary(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	bin := setup(t)
	repo := gitRepo(t, false)
	gitDir := filepath.Join(repo, ".git")
	var dirs []string
	if err := filepath.WalkDir(gitDir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			dirs = append(dirs, p)
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	for _, d := range dirs {
		if err := os.Chmod(d, 0o555); err != nil {
			t.Fatal(err)
		}
	}
	t.Cleanup(func() {
		for _, d := range dirs {
			os.Chmod(d, 0o755)
		}
	})
	state := filepath.Join(t.TempDir(), "state")
	_, stderr, code := superBin(t, bin, repo, superautoArgs(t, repo, state, "--harness", "codex")...)
	if code != 2 {
		t.Fatalf("exit %d, want 2; stderr:\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "refused: git-writable:") || !strings.Contains("\n"+stderr, "\nfix: ") {
		t.Errorf("stderr lacks the git-writable refusal and its fix line:\n%s", stderr)
	}
	if _, err := os.Stat(state); !os.IsNotExist(err) {
		t.Errorf("state dir %s exists after a refused start (stat err %v)", state, err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".superpowers")); !os.IsNotExist(err) {
		t.Errorf("the refused start wrote .superpowers in the workspace (stat err %v)", err)
	}
}

func TestReadOnlyWorktreesDirRefusedForSuperAutoAndSuperCode(t *testing.T) {
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	bin := setup(t)
	repo := gitRepo(t, false)
	wtDir := filepath.Join(repo, ".git", "worktrees")
	if err := os.MkdirAll(wtDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(wtDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(wtDir, 0o755) })

	for _, tc := range []struct {
		entry string
		args  []string
	}{
		{"superauto", superautoArgs(t, repo, filepath.Join(t.TempDir(), "state-auto"), "--harness", "claude")},
		{"supercode", []string{"run", "supercode", "--state-dir", filepath.Join(t.TempDir(), "state-code"), "--workspace", repo,
			"--assets", stubAssets(t), "--harness", "claude", "--param", "skillVersion=6.8",
			"--param", "epic=en-none", "--param", "suite-command=true"}},
	} {
		t.Run(tc.entry, func(t *testing.T) {
			_, stderr, code := superBin(t, bin, repo, tc.args...)
			if code != 2 {
				t.Fatalf("%s: exit %d, want 2; stderr:\n%s", tc.entry, code, stderr)
			}
			if !strings.Contains(stderr, "refused: git-writable:") {
				t.Errorf("%s: stderr lacks git-writable refusal:\n%s", tc.entry, stderr)
			}
		})
	}
}

// A worktree add that git itself refuses stops the real superauto run hard, and
// the ended cause names git's error, not just the edge label.
func TestWorktreeAddGitErrorIsTheEndedCause(t *testing.T) {
	bin := setup(t)
	repo := gitRepo(t, true)
	// refs/heads/super-auto/<slug>/x blocks creating the run branch super-auto/<slug>.
	if out, err := exec.Command("git", "-C", repo, "branch", "super-auto/calc/x").CombinedOutput(); err != nil {
		t.Fatalf("git branch: %v\n%s", err, out)
	}
	state := filepath.Join(t.TempDir(), "state")
	if out, stderr, code := superBin(t, bin, repo, superautoArgs(t, repo, state, "--harness", "claude", "--param", "slug=calc")...); code != 0 {
		t.Fatalf("run: exit %d: %s%s", code, out, stderr)
	}
	out, stderr, code := superBin(t, bin, repo, "wf", "next", "--state-dir", state, "--assets", stubAssets(t), "0", "--json")
	if code != 7 || !strings.Contains(out, `"terminal": "StopHard"`) {
		t.Fatalf("wf next: exit %d, want 7 ended at StopHard:\n%s%s", code, out, stderr)
	}
	for _, want := range []string{"git.worktree_add failed", "cannot lock ref", "refs/heads/super-auto/calc/x"} {
		if !strings.Contains(out, want) {
			t.Errorf("ended cause lacks %q:\n%s", want, out)
		}
	}
}
