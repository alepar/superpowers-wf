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
	want = append(want, ".gitignore", ".superpowers/bin/super")
	slices.Sort(want)
	for round := range 2 { // the second install changes nothing
		written, err := installInto(repo, exe, root)
		if err != nil {
			t.Fatal(err)
		}
		if got := files(t, repo); !slices.Equal(got, want) {
			t.Fatalf("round %d: files\n%v\nwant\n%v", round, got, want)
		}
		if len(written) != len(want) {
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
// next prints the bootstrap and the wf verbs answer from the state dir alone.
func TestEntriesThroughTheBinary(t *testing.T) {
	for _, tool := range []string{"git", "bd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	evalenv.Isolate(t) // scrubbed git/bd selectors, pinned identity, failing gh: nothing here reaches the caller's repo or tracker
	repo := t.TempDir()
	for _, argv := range [][]string{{"git", "init", "-q", "-b", "main"},
		{"git", "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "init"},
		{"bd", "init", "--quiet", "--prefix", "en"}} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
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
		args = append(args, "--state-dir", state, "--workspace", repo, "--harness", "claude", "--param", "skillsRoot="+skillsRoot, "--param", "skillVersion=6.8")
		for _, p := range c.params {
			args = append(args, "--param", p)
		}
		code, out := cli(args...)
		if code != 0 {
			t.Fatalf("%v: exit %d: %s", args, code, out)
		}
		run := strings.TrimSpace(out)
		if !strings.HasPrefix(run, def+"-") {
			t.Errorf("%s: started %q", def, run)
		}
		if code, out := cli("next", "--state-dir", state); code != 0 || !strings.Contains(out, "coordinator of workflow run "+run) {
			t.Errorf("%s: next exit %d:\n%s", def, code, out)
		}
		if code, out := cli("wf", "status", "--json", "--state-dir", state); code != 0 || !strings.Contains(out, `"Def": "`+def+`"`) && !strings.Contains(out, `"Def":"`+def+`"`) {
			t.Errorf("%s: wf status exit %d:\n%.400s", def, code, out)
		}
		// A run that has already ended prints its single ended instruction and
		// exits 7; every other entry answers with exit 0.
		code, out = cli("wf", "next", "--state-dir", state)
		ok := code == 0
		if c.ended {
			ok = code == 7 && strings.Contains(out, `"kind": "ended"`)
		}
		if !ok || !strings.HasPrefix(strings.TrimSpace(out), "[") {
			t.Errorf("%s: wf next exit %d:\n%.400s", def, code, out)
		}
	}
}
