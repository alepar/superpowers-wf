package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func gitIn(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
		"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func probeRepo(t *testing.T) string {
	t.Helper()
	return preflightReadyRepo(t, "main")
}

func runGitWritable(dir, harness string) *wf.Refusal {
	return GitWritableCheck().Run(wf.PreflightContext{Workspace: dir, Harness: harness})
}

// assertProbeClean fails if the probe left a ref or a worktrees dir behind.
func assertProbeClean(t *testing.T, dir string, worktreesExisted bool) {
	t.Helper()
	if refs := gitIn(t, dir, "for-each-ref", "refs/superpowers/"); refs != "" {
		t.Errorf("probe ref left behind: %q", refs)
	}
	_, err := os.Stat(filepath.Join(dir, ".git", "worktrees"))
	if got := err == nil; got != worktreesExisted {
		t.Errorf("worktrees dir exists = %v, want %v", got, worktreesExisted)
	}
}

func TestGitWritablePassesAndCleansUp(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	if r := runGitWritable(dir, "claude"); r != nil {
		t.Fatalf("refused a writable repo: %+v", r)
	}
	assertProbeClean(t, dir, false)
}

func TestGitWritableKeepsExistingWorktreesDir(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	// A real linked worktree: git prunes a hand-made entry as stale.
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, dir, "worktree", "add", "-q", "--detach", linked)
	wt := filepath.Join(dir, ".git", "worktrees")
	before, err := os.ReadDir(wt)
	if err != nil || len(before) != 1 {
		t.Fatalf("fixture: worktrees dir = %v, %v", before, err)
	}
	if r := runGitWritable(dir, "claude"); r != nil {
		t.Fatalf("refused a writable repo: %+v", r)
	}
	assertProbeClean(t, dir, true)
	after, _ := os.ReadDir(wt)
	if len(after) != 1 || after[0].Name() != before[0].Name() {
		t.Errorf("worktrees dir entries = %v, want exactly %v", after, before)
	}
}

func TestGitWritableLinkedWorktreeUsesCommonDir(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, dir, "worktree", "add", "-q", "--detach", linked)
	if r := runGitWritable(linked, "claude"); r != nil {
		t.Fatalf("refused a writable linked worktree: %+v", r)
	}
	if refs := gitIn(t, dir, "for-each-ref", "refs/superpowers/"); refs != "" {
		t.Errorf("probe ref left behind: %q", refs)
	}
	entries, err := os.ReadDir(filepath.Join(dir, ".git", "worktrees"))
	if err != nil || len(entries) != 1 {
		t.Errorf("common worktrees dir = %v, %v; want only the linked worktree's entry", entries, err)
	}
}

func TestGitWritableRefusesNotARepo(t *testing.T) {
	t.Parallel()
	r := runGitWritable(t.TempDir(), "claude")
	if r == nil {
		t.Fatal("accepted a directory that is not a git repo")
	}
	if !strings.Contains(r.Cause, "git rev-parse --git-common-dir") {
		t.Errorf("cause %q does not carry the git error", r.Cause)
	}
	if r.Remedy != wf.GitWritableRemedy("claude") {
		t.Errorf("remedy %q is not the shared remedy", r.Remedy)
	}
}

func TestGitWritableRefusesReadOnlyRefs(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	dir := probeRepo(t)
	refs := filepath.Join(dir, ".git", "refs")
	if err := os.Chmod(refs, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(refs, 0o755) })
	r := runGitWritable(dir, "codex")
	if r == nil {
		t.Fatal("accepted a repo whose refs dir is read-only")
	}
	if !strings.Contains(r.Cause, "update-ref") {
		t.Errorf("cause %q does not carry the update-ref error", r.Cause)
	}
	if r.Remedy != wf.GitWritableRemedy("codex") {
		t.Errorf("remedy %q is not the codex shared remedy", r.Remedy)
	}
}

// A failure after the ref was created must still delete the ref.
func TestGitWritableCleansRefWhenWorktreesStepFails(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	// A file where the worktrees dir belongs: stat succeeds, creating a file in it fails.
	if err := os.WriteFile(filepath.Join(dir, ".git", "worktrees"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	r := runGitWritable(dir, "claude")
	if r == nil {
		t.Fatal("accepted a repo whose worktrees path is not a directory")
	}
	if refs := gitIn(t, dir, "for-each-ref", "refs/superpowers/"); refs != "" {
		t.Errorf("probe ref left behind after a later failure: %q", refs)
	}
}

func TestGitWritableRefusesReadOnlyWorktreesDirAndObjects(t *testing.T) {
	t.Parallel()
	if os.Geteuid() == 0 {
		t.Skip("root ignores directory permission bits")
	}
	dir := probeRepo(t)
	linked := filepath.Join(t.TempDir(), "linked")
	gitIn(t, dir, "worktree", "add", "-q", "--detach", linked)
	wtDir := filepath.Join(dir, ".git", "worktrees")
	if err := os.Chmod(wtDir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(wtDir, 0o755) })
	for _, ws := range []struct {
		name string
		path string
	}{{"main", dir}, {"linked", linked}} {
		r := runGitWritable(ws.path, "claude")
		if r == nil {
			t.Fatalf("%s: accepted a repo whose common worktrees dir is read-only", ws.name)
		}
		if refs := gitIn(t, dir, "for-each-ref", "refs/superpowers/"); refs != "" {
			t.Errorf("%s: probe ref left behind: %q", ws.name, refs)
		}
	}

	objRepo := probeRepo(t)
	objDir := filepath.Join(objRepo, ".git", "objects")
	if err := filepath.WalkDir(objDir, func(p string, d os.DirEntry, err error) error {
		if err == nil && d.IsDir() {
			if cerr := os.Chmod(p, 0o555); cerr != nil {
				return cerr
			}
			t.Cleanup(func() { _ = os.Chmod(p, 0o755) })
		}
		return err
	}); err != nil {
		t.Fatal(err)
	}
	if r := runGitWritable(objRepo, "agy"); r == nil || !strings.Contains(r.Cause, "hash-object") {
		t.Fatalf("read-only objects dir: refusal = %+v, want hash-object failure", r)
	}
}

func TestGitWritableRegistrations(t *testing.T) {
	t.Parallel()
	want := map[string]bool{"superauto": true, "supercode": true, "superdesign": true, "superroast": false}
	for _, reg := range Registrations() {
		has := false
		for _, c := range reg.Preflight {
			if c.Name == "git-writable" {
				has = true
			}
		}
		w, ok := want[reg.Def.Name()]
		if !ok {
			t.Errorf("unexpected registration %q", reg.Def.Name())
			continue
		}
		if has != w {
			t.Errorf("%s: git-writable registered = %v, want %v", reg.Def.Name(), has, w)
		}
		delete(want, reg.Def.Name())
	}
	for n := range want {
		t.Errorf("registration %q missing", n)
	}
}

// A fresh repo with no commits has no HEAD to point a ref at; the probe must
// not mistake that for an unwritable .git.
func TestGitWritablePassesUnbornHead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q")
	if r := runGitWritable(dir, "claude"); r != nil {
		t.Fatalf("refused a writable repo with an unborn HEAD: %+v", r)
	}
	assertProbeClean(t, dir, false)
}

// Concurrent probes share <common-dir>/worktrees: none may refuse a writable
// repo because another made or removed that dir under it.
func TestGitWritableConcurrentProbes(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	errs := make(chan *wf.Refusal, 16)
	for i := 0; i < cap(errs); i++ {
		go func() { errs <- runGitWritable(dir, "claude") }()
	}
	for i := 0; i < cap(errs); i++ {
		if r := <-errs; r != nil {
			t.Errorf("concurrent probe refused a writable repo: %+v", r)
		}
	}
	if refs := gitIn(t, dir, "for-each-ref", "refs/superpowers/"); refs != "" {
		t.Errorf("probe ref left behind: %q", refs)
	}
	if entries, err := os.ReadDir(filepath.Join(dir, ".git", "worktrees")); err == nil && len(entries) != 0 {
		t.Errorf("probe files left behind: %v", entries)
	}
}

func runGitAuthority(dir, base string) *wf.Refusal {
	return GitAuthorityCheck().Run(wf.PreflightContext{Workspace: dir, Harness: "claude", Params: map[string]string{"base": base}})
}

func commitAll(t *testing.T, dir, msg string) {
	t.Helper()
	gitIn(t, dir, "add", "-A")
	gitIn(t, dir, "commit", "-q", "-m", msg)
}

func wantRefusal(t *testing.T, r *wf.Refusal, remedy string) {
	t.Helper()
	if r == nil {
		t.Fatalf("accepted; want a refusal with remedy %q", remedy)
	}
	if !strings.Contains(r.Remedy, remedy) {
		t.Errorf("remedy %q does not contain %q", r.Remedy, remedy)
	}
}

func TestGitAuthorityPassesWithSection(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	if r := runGitAuthority(dir, "main"); r != nil {
		t.Fatalf("refused a repo with the committed section: %+v", r)
	}
}

func TestGitAuthorityRefusesWithoutSectionAndLeavesFilesAlone(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	agents := "# agents\n"
	claude := "# claude\n## Beads Issue Tracker\nbd prime\n"
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(agents), 0o644)
	os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte(claude), 0o644)
	commitAll(t, dir, "x")
	r := runGitAuthority(dir, "main")
	wantRefusal(t, r, ".superpowers/bin/super install --into "+dir)
	for f, want := range map[string]string{"AGENTS.md": agents, "CLAUDE.md": claude} {
		if got, _ := os.ReadFile(filepath.Join(dir, f)); string(got) != want {
			t.Errorf("%s changed by the refused check: %q", f, got)
		}
	}
	// Carrying CLAUDE.md is checked too: AGENTS.md current alone is not enough.
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(ApplyGitAuthority(agents)), 0o644)
	commitAll(t, dir, "agents")
	wantRefusal(t, runGitAuthority(dir, "main"), ".superpowers/bin/super install --into "+dir)
	os.WriteFile(filepath.Join(dir, "CLAUDE.md"), []byte(ApplyGitAuthority(claude)), 0o644)
	commitAll(t, dir, "claude")
	before := map[string][]byte{}
	for _, f := range []string{"AGENTS.md", "CLAUDE.md"} {
		before[f], _ = os.ReadFile(filepath.Join(dir, f))
	}
	if r := runGitAuthority(dir, "main"); r != nil {
		t.Fatalf("refused with both files current: %+v", r)
	}
	for f, b := range before {
		if got, _ := os.ReadFile(filepath.Join(dir, f)); string(got) != string(b) {
			t.Errorf("%s changed by the passing check", f)
		}
	}
}

func TestGitAuthorityRefusesStaleSection(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	stale := GitAuthorityBeginMarker + "\nold wording\n" + GitAuthorityEndMarker + "\n"
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(stale), 0o644)
	commitAll(t, dir, "stale")
	r := runGitAuthority(dir, "main")
	wantRefusal(t, r, ".superpowers/bin/super install --into "+dir)
	if !strings.Contains(r.Cause, "stale") {
		t.Errorf("cause %q does not say stale", r.Cause)
	}
}

func TestGitAuthorityRegisteredRefusesStaleWithFixLine(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t)
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(GitAuthorityBeginMarker+"\nold\n"+GitAuthorityEndMarker+"\n"), 0o644)
	commitAll(t, dir, "stale")
	for _, reg := range Registrations() {
		for _, c := range reg.Preflight {
			if c.Name != "git-authority" {
				continue
			}
			r := c.Run(wf.PreflightContext{Workspace: dir, Params: map[string]string{"base": "main"}})
			if r == nil {
				t.Fatalf("%s: registered check passed a stale section", reg.Def.Name())
			}
			if got := "fix: " + r.Remedy; got != "fix: .superpowers/bin/super install --into "+dir {
				t.Errorf("%s: printed fix line %q", reg.Def.Name(), got)
			}
		}
	}
}

func TestGitAuthorityUncommittedSectionRefusesWithCommitHint(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "README"), []byte("x"), 0o644)
	commitAll(t, dir, "x")
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(ApplyGitAuthority("")), 0o644) // install output, uncommitted
	wantRefusal(t, runGitAuthority(dir, "main"), "commit the .superpowers/bin/super install output")
	commitAll(t, dir, "commit install output")
	if r := runGitAuthority(dir, "main"); r != nil {
		t.Fatalf("refused the committed section: %+v", r)
	}
}

func TestGitAuthorityReadsExplicitBaseNotCheckedOutBranch(t *testing.T) {
	t.Parallel()
	dir := probeRepo(t) // main carries the section
	gitIn(t, dir, "checkout", "-q", "-b", "bare")
	gitIn(t, dir, "rm", "-q", "AGENTS.md")
	gitIn(t, dir, "commit", "-q", "-m", "drop")
	if r := runGitAuthority(dir, "main"); r != nil {
		t.Errorf("explicit base main (has section) refused while bare is checked out: %+v", r)
	}
	wantRefusal(t, runGitAuthority(dir, "bare"), ".superpowers/bin/super install --into "+dir)
}

func TestGitAuthorityUnbornBaseRefusesWithCommitHint(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	gitIn(t, dir, "init", "-q", "-b", "main")
	os.WriteFile(filepath.Join(dir, "AGENTS.md"), []byte(ApplyGitAuthority("")), 0o644)
	wantRefusal(t, runGitAuthority(dir, "main"), "commit the .superpowers/bin/super install output")
}

func TestGitAuthorityRegistrations(t *testing.T) {
	t.Parallel()
	want := map[string]bool{"superauto": true, "supercode": true, "superdesign": true, "superroast": false}
	for _, reg := range Registrations() {
		has := false
		for _, c := range reg.Preflight {
			if c.Name == "git-authority" {
				has = true
			}
		}
		if w, ok := want[reg.Def.Name()]; !ok || has != w {
			t.Errorf("%s: git-authority registered = %v, want %v", reg.Def.Name(), has, w)
		}
	}
}
