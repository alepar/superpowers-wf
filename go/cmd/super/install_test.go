package main

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// skillsRootWith is a temp skills root holding a SKILL.md for each driver skill
// except those in omit.
func skillsRootWith(t *testing.T, omit ...string) string {
	t.Helper()
	root := t.TempDir()
	for _, d := range driverSkills {
		if slices.Contains(omit, d.Skill) {
			continue
		}
		if err := writeFile(filepath.Join(root, d.Skill, "SKILL.md"), []byte("---\nname: "+d.Skill+"\n---\nbody of "+d.Skill+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// fakeExe is a stand-in binary to install.
func fakeExe(t *testing.T) string {
	t.Helper()
	exe := filepath.Join(t.TempDir(), "super")
	if err := os.WriteFile(exe, []byte("binary"), 0o755); err != nil {
		t.Fatal(err)
	}
	return exe
}

// files lists every file under dir, relative and slash-separated.
func files(t *testing.T, dir string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(dir, func(p string, e fs.DirEntry, err error) error {
		if err != nil || e.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		out = append(out, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(out)
	return out
}

func TestInstallWritesSkillsBinaryAndIgnore(t *testing.T) {
	repo := t.TempDir()
	exe := fakeExe(t)
	root := skillsRootWith(t)
	var want []string
	for _, dir := range skillDirs {
		for _, d := range driverSkills {
			want = append(want, dir+"/"+d.Skill+"/SKILL.md")
		}
	}
	want = append(want, ".gitignore", ".superpowers/bin/super", "AGENTS.md")
	slices.Sort(want)
	for round := range 2 { // the second install changes nothing
		written, err := installInto(repo, exe, root)
		if err != nil {
			t.Fatal(err)
		}
		if got := files(t, repo); !slices.Equal(got, want) {
			t.Fatalf("round %d: files\n%v\nwant\n%v", round, got, want)
		}
		wantWritten := len(want)
		if round > 0 {
			wantWritten-- // the current AGENTS.md section is not rewritten
		}
		if len(written) != wantWritten {
			t.Errorf("round %d: install reported %v", round, written)
		}
		ignore, _ := os.ReadFile(filepath.Join(repo, ".gitignore"))
		if string(ignore) != ".superpowers/bin/\n.superpowers/state/\n.worktrees/\n" {
			t.Errorf("round %d: .gitignore = %q", round, ignore)
		}
	}
	raw, _ := os.ReadFile(filepath.Join(repo, ".superpowers/bin/super"))
	st, _ := os.Stat(filepath.Join(repo, ".superpowers/bin/super"))
	if string(raw) != "binary" || st.Mode().Perm()&0o111 == 0 {
		t.Errorf("installed binary %q mode %v", raw, st.Mode())
	}
	for _, d := range driverSkills {
		src, _ := os.ReadFile(filepath.Join(root, d.Skill, "SKILL.md"))
		claude, _ := os.ReadFile(filepath.Join(repo, ".claude/skills", d.Skill, "SKILL.md"))
		agents, _ := os.ReadFile(filepath.Join(repo, ".agents/skills", d.Skill, "SKILL.md"))
		if !bytes.Equal(claude, src) || !bytes.Equal(agents, src) || len(src) == 0 {
			t.Errorf("%s: harness copies differ from the source or are empty", d.Skill)
		}
	}
}

// An existing .gitignore keeps its lines; only the missing ones are added.
func TestInstallKeepsGitignore(t *testing.T) {
	root := skillsRootWith(t)
	for _, c := range []struct{ name, have, want string }{
		{"missing lines appended", "node_modules/\n.superpowers/state/", "node_modules/\n.superpowers/state/\n.superpowers/bin/\n.worktrees/\n"},
		{"only .worktrees/ missing", ".superpowers/bin/\n.superpowers/state/\n", ".superpowers/bin/\n.superpowers/state/\n.worktrees/\n"},
		{"all present", ".worktrees/\n.superpowers/bin/\n.superpowers/state/\n", ".worktrees/\n.superpowers/bin/\n.superpowers/state/\n"},
	} {
		repo := t.TempDir()
		os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(c.have), 0o644)
		if _, err := installInto(repo, fakeExe(t), root); err != nil {
			t.Fatal(err)
		}
		if got, _ := os.ReadFile(filepath.Join(repo, ".gitignore")); string(got) != c.want {
			t.Errorf("%s: .gitignore = %q, want %q", c.name, got, c.want)
		}
	}
}

// With no flag the root is the build checkout's skills, copied byte for byte.
func TestInstallDefaultsToBuildCheckout(t *testing.T) {
	b, ok := superauto.Build()
	if !ok {
		t.Skip("no build checkout")
	}
	repo := t.TempDir()
	var out, er bytes.Buffer
	if code := install([]string{"--into", repo}, &out, &er); code != 0 {
		t.Fatalf("install exit %d: %s", code, er.String())
	}
	for _, d := range driverSkills {
		src, err := os.ReadFile(filepath.Join(b.SkillsDir, d.Skill, "SKILL.md"))
		if err != nil || len(src) == 0 {
			t.Fatalf("%s: source %v", d.Skill, err)
		}
		for _, dir := range skillDirs {
			got, _ := os.ReadFile(filepath.Join(repo, dir, d.Skill, "SKILL.md"))
			if !bytes.Equal(got, src) {
				t.Errorf("%s/%s differs from the checkout's SKILL.md", dir, d.Skill)
			}
		}
	}
}

// A root lacking a driver skill, or no root at all, is bad input: exit 2 and
// nothing written under the repo.
func TestInstallRefusesBadSkillsRoot(t *testing.T) {
	missing := skillsRootWith(t, "super-roast")
	empty := t.TempDir()
	for _, c := range []struct{ name, flag, want string }{
		{"missing skill", missing, "install: " + missing + " has no super-roast/SKILL.md"},
		{"empty root dir", empty, "install: " + empty + " has no super-auto/SKILL.md"},
	} {
		repo := t.TempDir()
		var out, er bytes.Buffer
		code := install([]string{"--into", repo, "--skills-root", c.flag}, &out, &er)
		if code != 2 || !strings.Contains(er.String(), c.want) {
			t.Errorf("%s: exit %d: %s", c.name, code, er.String())
		}
		if got := files(t, repo); len(got) != 0 {
			t.Errorf("%s: wrote %v", c.name, got)
		}
	}
	// No root at all: what the verb passes when --skills-root is absent and the build is -trimpath.
	repo := t.TempDir()
	_, err := installInto(repo, fakeExe(t), "")
	var u *usageErr
	if !errors.As(err, &u) || u.Error() != "no skills root: pass --skills-root <dir>" {
		t.Errorf("empty root: %v", err)
	}
	if got := files(t, repo); len(got) != 0 {
		t.Errorf("empty root: wrote %v", got)
	}
}

// A write failure is not bad input: exit 6.
func TestInstallUnwritableTargetExits6(t *testing.T) {
	repo := t.TempDir()
	dir := filepath.Join(repo, ".claude")
	if err := os.Mkdir(dir, 0o555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o755) })
	if f, err := os.Create(filepath.Join(dir, "probe")); err == nil {
		f.Close()
		t.Skip("directory permissions are not enforced (root?)")
	}
	var out, er bytes.Buffer
	if code := install([]string{"--into", repo, "--skills-root", skillsRootWith(t)}, &out, &er); code != 6 {
		t.Errorf("exit %d, want 6: %s", code, er.String())
	}
}

func TestInstallRefusesMissingRepo(t *testing.T) {
	var out, er bytes.Buffer
	if code := install([]string{"--into", filepath.Join(t.TempDir(), "nope"), "--skills-root", skillsRootWith(t)}, &out, &er); code != 6 {
		t.Errorf("install into a missing dir: exit %d, want 6", code)
	}
	if code := install(nil, &out, &er); code != 2 || !strings.Contains(er.String(), "usage: super install --into <repo> [--skills-root <dir>]") {
		t.Errorf("install without --into: exit %d: %s", code, er.String())
	}
}

// The binary serves every entry: run starts each (superauto by default), and
// next prints the bootstrap and the wf verbs answer from the state dir alone
// (wf next with a count of 0: a hand-out of nothing still reports the run).
func TestEntriesThroughTheBinary(t *testing.T) {
	for _, tool := range []string{"git", "bd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	evalenv.Isolate(t) // scrubbed git/bd selectors, pinned identity, failing gh: nothing here reaches the caller's repo or tracker
	repo := gitRepo(t, true)
	os.WriteFile(filepath.Join(repo, "idea.md"), []byte("Add a tiny calculator\n"), 0o644)
	skillsRoot, _ := filepath.Abs(filepath.Join("..", "..", "evals", "testdata", "skills"))
	cli := func(args ...string) (int, string) {
		var out, er bytes.Buffer
		code := wf.CLI(config(), args, &out, &er)
		return code, out.String() + er.String()
	}
	for _, c := range []struct {
		entry  string
		params []string
		ended  bool // the run has already ended by its first wf next
	}{
		{"", []string{"goal=@idea.md", "suite-command=true"}, false},
		{superauto.EntrySuperDesign, []string{"goal=Design it"}, false},
		// super-code on an epic that does not exist ends at once.
		{superauto.EntrySuperCode, []string{"epic=en-none", "suite-command=true"}, true},
		{superauto.EntrySuperRoast, []string{"mode=design", "target=idea.md"}, false},
	} {
		def := c.entry
		if def == "" {
			def = superauto.EntrySuperAuto
		}
		state := filepath.Join(t.TempDir(), def)
		args := []string{"run"}
		if c.entry != "" {
			args = append(args, c.entry)
		}
		args = append(args, "--state-dir", state, "--workspace", repo, "--harness", "claude", "--assets", skillsRoot, "--param", "skillVersion=6.8")
		for _, p := range c.params {
			args = append(args, "--param", p)
		}
		code, out := cli(args...)
		if code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, out)
		}
		// run prints the run id on stdout and the coordinator bootstrap on
		// stderr; cli returns both, so pick the id line.
		run := ""
		for _, line := range strings.Split(out, "\n") {
			if line = strings.TrimSpace(line); strings.HasPrefix(line, def+"-") {
				run = line
				break
			}
		}
		if !strings.HasPrefix(run, def+"-") {
			t.Errorf("%s: started %q", def, run)
		}
		if code, out := cli("next", "--state-dir", state, "--assets", skillsRoot); code != 0 || !strings.Contains(out, "coordinator of workflow run "+run) {
			t.Errorf("%s: next exit %d:\n%s", def, code, out)
		}
		if code, out := cli("wf", "status", "--json", "--state-dir", state, "--assets", skillsRoot); code != 0 || !strings.Contains(out, `"Def": "`+def+`"`) && !strings.Contains(out, `"Def":"`+def+`"`) {
			t.Errorf("%s: wf status exit %d:\n%.400s", def, code, out)
		}
		// A run that has already ended prints its single ended instruction and
		// exits 7; every other entry answers with exit 0.
		code, out = cli("wf", "next", "--state-dir", state, "--assets", skillsRoot, "0", "--json")
		ok := code == 0
		if c.ended {
			ok = code == 7 && strings.Contains(out, `"kind": "ended"`)
		}
		if !ok || !strings.HasPrefix(strings.TrimSpace(out), "[") {
			t.Errorf("%s: wf next exit %d:\n%.400s", def, code, out)
		}
	}
}

// install writes the managed git-authority section into AGENTS.md of a bd-init style repo, a
// rerun replaces it in place, and CLAUDE.md gets it only when it carries its own bd block.
func TestInstallWritesGitAuthoritySection(t *testing.T) {
	repo := t.TempDir()
	agents := "# Agents\n\n## Beads Issue Tracker\n\nUse bd.\n"
	if err := os.WriteFile(filepath.Join(repo, "AGENTS.md"), []byte(agents), 0o644); err != nil {
		t.Fatal(err)
	}
	pointer := "See AGENTS.md.\n"
	if err := os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte(pointer), 0o644); err != nil {
		t.Fatal(err)
	}
	exe, root := fakeExe(t), skillsRootWith(t)
	for round := range 2 {
		written, err := installInto(repo, exe, root)
		if err != nil {
			t.Fatal(err)
		}
		got, _ := os.ReadFile(filepath.Join(repo, "AGENTS.md"))
		if n := strings.Count(string(got), superauto.GitAuthorityBeginMarker); n != 1 {
			t.Fatalf("round %d: %d sections in AGENTS.md", round, n)
		}
		if !strings.HasPrefix(string(got), agents) || !superauto.GitAuthorityCurrent(string(got)) {
			t.Errorf("round %d: AGENTS.md = %q", round, got)
		}
		if slices.Contains(written, "AGENTS.md") != (round == 0) || slices.Contains(written, "CLAUDE.md") {
			t.Errorf("round %d: written %v", round, written)
		}
		claude, _ := os.ReadFile(filepath.Join(repo, "CLAUDE.md"))
		if string(claude) != pointer {
			t.Errorf("round %d: pointer CLAUDE.md changed: %q", round, claude)
		}
	}
	// A CLAUDE.md with its own bd block gets the section too, and a stale one is replaced.
	own := "# Claude\n\n## Beads Issue Tracker\n\nbd prime\n\n" + superauto.GitAuthorityBeginMarker + "\nold\n" + superauto.GitAuthorityEndMarker + "\n\ntail\n"
	if err := os.WriteFile(filepath.Join(repo, "CLAUDE.md"), []byte(own), 0o644); err != nil {
		t.Fatal(err)
	}
	written, err := installInto(repo, exe, root)
	if err != nil {
		t.Fatal(err)
	}
	claude, _ := os.ReadFile(filepath.Join(repo, "CLAUDE.md"))
	if !slices.Contains(written, "CLAUDE.md") || !superauto.GitAuthorityCurrent(string(claude)) ||
		strings.Contains(string(claude), "\nold\n") || !strings.HasSuffix(string(claude), "\n\ntail\n") {
		t.Errorf("written %v, CLAUDE.md = %q", written, claude)
	}
}

// A current section is not rewritten: a symlinked AGENTS.md stays a symlink, and the file is
// not in the written list.
func TestInstallLeavesCurrentGitAuthoritySymlinkAlone(t *testing.T) {
	repo := t.TempDir()
	real := filepath.Join(repo, "real.md")
	if err := os.WriteFile(real, []byte(superauto.ApplyGitAuthority("# Agents\n")), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("real.md", filepath.Join(repo, "AGENTS.md")); err != nil {
		t.Fatal(err)
	}
	written, err := installInto(repo, fakeExe(t), skillsRootWith(t))
	if err != nil {
		t.Fatal(err)
	}
	if slices.Contains(written, "AGENTS.md") {
		t.Errorf("current AGENTS.md reported written: %v", written)
	}
	if fi, err := os.Lstat(filepath.Join(repo, "AGENTS.md")); err != nil || fi.Mode()&os.ModeSymlink == 0 {
		t.Errorf("AGENTS.md no longer a symlink: %v %v", fi, err)
	}
	if fi, _ := os.Stat(real); fi.Mode().Perm() != 0o600 {
		t.Errorf("mode changed to %v", fi.Mode().Perm())
	}
}

// Malformed markers are refused with a cause and the file is left as it was.
func TestInstallRefusesMalformedGitAuthorityMarkers(t *testing.T) {
	begin, end := superauto.GitAuthorityBeginMarker, superauto.GitAuthorityEndMarker
	for name, content := range map[string]string{
		"orphan begin": "# A\n" + begin + "\ntext\n",
		"orphan end":   "# A\n" + end + "\n",
		"end first":    end + "\n" + begin + "\n",
		"two pairs":    begin + "\n" + end + "\n" + begin + "\n" + end + "\n",
	} {
		repo := t.TempDir()
		path := filepath.Join(repo, "AGENTS.md")
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		_, err := installInto(repo, fakeExe(t), skillsRootWith(t))
		if err == nil || !strings.Contains(err.Error(), "AGENTS.md") || !strings.Contains(err.Error(), "markers") {
			t.Errorf("%s: err = %v", name, err)
		}
		if got, _ := os.ReadFile(path); string(got) != content {
			t.Errorf("%s: file changed: %q", name, got)
		}
	}
}

// The install verb lists what it wrote and tells the user to commit the section.
func TestInstallVerbPrintsFilesAndCommitReminder(t *testing.T) {
	repo := t.TempDir()
	var out, errb bytes.Buffer
	if code := install([]string{"--into", repo, "--skills-root", skillsRootWith(t)}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	lines := strings.Split(out.String(), "\n")
	if !slices.Contains(lines, "AGENTS.md") || !strings.Contains(out.String(), "commit") {
		t.Errorf("output %q", out.String())
	}
}
