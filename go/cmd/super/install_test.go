package main

import (
	"bytes"
	"encoding/json"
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
		// A driver's prompt stays in the skills root: the binary reads it there.
		if err := writeFile(filepath.Join(root, d.Skill, "a-prompt.md"), []byte("prompt\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// withCompanion adds to root a companion skill "helper" with a prompt and an
// executable script, and a directory without a SKILL.md, which is no skill.
func withCompanion(t *testing.T, root string) string {
	t.Helper()
	for _, f := range []struct {
		rel  string
		mode os.FileMode
	}{{"helper/SKILL.md", 0o644}, {"helper/helper-prompt.md", 0o644}, {"helper/scripts/run", 0o755}, {"notes/README.md", 0o644}} {
		if err := writeFile(filepath.Join(root, f.rel), []byte("content of "+f.rel+"\n"), f.mode); err != nil {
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
	root := withCompanion(t, skillsRootWith(t))
	var want []string
	for _, dir := range skillDirs {
		for _, d := range driverSkills {
			want = append(want, dir+"/"+d.Skill+"/SKILL.md")
		}
		want = append(want, dir+"/helper/SKILL.md", dir+"/helper/helper-prompt.md", dir+"/helper/scripts/run")
	}
	for _, d := range driverSkills {
		want = append(want, ".superpowers/assets/skills/"+d.Skill+"/SKILL.md", ".superpowers/assets/skills/"+d.Skill+"/a-prompt.md")
	}
	want = append(want,
		installAssetsManifest,
		".superpowers/assets/skills/helper/SKILL.md",
		".superpowers/assets/skills/helper/helper-prompt.md",
		".superpowers/assets/skills/helper/scripts/run",
		".superpowers/assets/skills/notes/README.md",
	)
	want = append(want, agentsRuleRel, ".codex/rules/super-workflow.rules", ".gitignore", ".superpowers/bin/super", ".superpowers/install-manifest.json", "AGENTS.md")
	slices.Sort(want)
	for round := range 2 { // the second install changes nothing
		written, err := installInto(repo, exe, root)
		if err != nil {
			t.Fatal(err)
		}
		if got := files(t, repo); !slices.Equal(got, want) {
			t.Fatalf("round %d: files\n%v\nwant\n%v", round, got, want)
		}
		// A driver's SKILL.md is reported by path, a companion by its directory;
		// a current skill, manifest or AGENTS.md section is not rewritten.
		wantWritten := []string{".superpowers/bin/super", ".gitignore"}
		if round == 0 {
			for _, dir := range skillDirs {
				for _, d := range driverSkills {
					wantWritten = append(wantWritten, dir+"/"+d.Skill+"/SKILL.md")
				}
				wantWritten = append(wantWritten, dir+"/helper/")
			}
			wantWritten = append(wantWritten, agentsRuleRel, ".codex/rules/super-workflow.rules", ".superpowers/assets/", ".superpowers/install-manifest.json", "AGENTS.md")
		}
		slices.Sort(wantWritten)
		if slices.Sort(written); !slices.Equal(written, wantWritten) {
			t.Errorf("round %d: install reported\n%v\nwant\n%v", round, written, wantWritten)
		}
		ignore, _ := os.ReadFile(filepath.Join(repo, ".gitignore"))
		if string(ignore) != ".superpowers/bin/\n.superpowers/assets/\n.superpowers/state/\n.worktrees/\n.codex/rules/super-workflow.rules\n" {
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
	for _, dir := range skillDirs {
		for _, rel := range []string{"helper/SKILL.md", "helper/helper-prompt.md", "helper/scripts/run"} {
			src, _ := os.ReadFile(filepath.Join(root, rel))
			got, _ := os.ReadFile(filepath.Join(repo, dir, rel))
			if !bytes.Equal(got, src) {
				t.Errorf("%s/%s differs from the source", dir, rel)
			}
		}
		st, err := os.Stat(filepath.Join(repo, dir, "helper/scripts/run"))
		if err != nil || st.Mode().Perm() != 0o755 {
			t.Errorf("%s: the companion's script lost its mode: %v %v", dir, st, err)
		}
	}
}

// An existing .gitignore keeps its lines; only the missing ones are added.
func TestInstallKeepsGitignore(t *testing.T) {
	root := skillsRootWith(t)
	for _, c := range []struct{ name, have, want string }{
		{"missing lines appended", "node_modules/\n.superpowers/state/", "node_modules/\n.superpowers/state/\n.superpowers/bin/\n.superpowers/assets/\n.worktrees/\n.codex/rules/super-workflow.rules\n"},
		{"only .worktrees/ missing", ".superpowers/bin/\n.superpowers/assets/\n.superpowers/state/\n.codex/rules/super-workflow.rules\n", ".superpowers/bin/\n.superpowers/assets/\n.superpowers/state/\n.codex/rules/super-workflow.rules\n.worktrees/\n"},
		{"all present", ".worktrees/\n.codex/rules/super-workflow.rules\n.superpowers/bin/\n.superpowers/assets/\n.superpowers/state/\n", ".worktrees/\n.codex/rules/super-workflow.rules\n.superpowers/bin/\n.superpowers/assets/\n.superpowers/state/\n"},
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
		// supercode shares the collapsed development workflow and starts at Design.
		{superauto.EntrySuperCode, []string{"epic=en-none", "suite-command=true"}, false},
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
	if !slices.Contains(lines, "AGENTS.md") || !strings.Contains(out.String(), "commit the installed skills with "+installManifest) {
		t.Errorf("output %q", out.String())
	}
}

// writeTree writes each rel -> content under dir (scripts/ files executable).
func writeTree(t *testing.T, dir string, tree map[string]string) {
	t.Helper()
	for rel, content := range tree {
		mode := os.FileMode(0o644)
		if strings.Contains(rel, "/scripts/") {
			mode = 0o755
		}
		if err := writeFile(filepath.Join(dir, rel), []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
}

// A skill destination install does not own (or a symlink on the way to one)
// is a conflict: install writes nothing at all, names every conflicting path,
// and the project's files, and anything a symlink points at, stay as they were.
func TestInstallRefusesUnownedSkillFilesAndSymlinks(t *testing.T) {
	root := withCompanion(t, skillsRootWith(t))
	repo := t.TempDir()
	writeTree(t, repo, map[string]string{".agents/skills/helper/SKILL.md": "the project's own helper\n"})
	shared := t.TempDir()
	writeTree(t, shared, map[string]string{"SKILL.md": "a shared install\n"})
	if err := os.MkdirAll(filepath.Join(repo, ".claude/skills"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(shared, filepath.Join(repo, ".claude/skills/helper")); err != nil {
		t.Fatal(err)
	}
	before := files(t, repo)
	written, err := installInto(repo, fakeExe(t), root)
	if err == nil || len(written) != 0 {
		t.Fatalf("install did not refuse: %v %v", written, err)
	}
	for _, want := range []string{".agents/skills/helper/SKILL.md: exists and was not written by install", ".claude/skills/helper: is a symlink"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("the refusal does not name %q:\n%v", want, err)
		}
	}
	if got := files(t, repo); !slices.Equal(got, before) {
		t.Errorf("install wrote %v", got)
	}
	if raw, _ := os.ReadFile(filepath.Join(repo, ".agents/skills/helper/SKILL.md")); string(raw) != "the project's own helper\n" {
		t.Errorf("the project's file changed: %q", raw)
	}
	if got := files(t, shared); !slices.Equal(got, []string{"SKILL.md"}) {
		t.Errorf("install wrote through the symlink: %v", got)
	}
	// An installed file changed locally is the project's now: a re-install
	// refuses it rather than overwrite it.
	repo = t.TempDir()
	if _, err := installInto(repo, fakeExe(t), root); err != nil {
		t.Fatal(err)
	}
	writeTree(t, repo, map[string]string{".claude/skills/helper/helper-prompt.md": "edited\n"})
	if _, err := installInto(repo, fakeExe(t), root); err == nil || !strings.Contains(err.Error(), ".claude/skills/helper/helper-prompt.md:") {
		t.Errorf("a locally changed file was not refused: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(repo, ".claude/skills/helper/helper-prompt.md")); string(raw) != "edited\n" {
		t.Errorf("the local change was lost: %q", raw)
	}
}

// A repo installed before the manifest existed holds driver SKILL.md files an
// earlier install wrote. Without a manifest, one holding a released version is
// replaced and one already identical adopted; one holding anything else is
// the project's and a conflict. Once a manifest exists, an unrecorded driver
// file is never taken on its content.
func TestInstallAdoptsPreManifestInstall(t *testing.T) {
	saved := releasedDriverSHA256
	t.Cleanup(func() { releasedDriverSHA256 = saved })
	releasedDriverSHA256 = map[string][]string{"super-code": {digest([]byte("a released super-code\n"))}}
	root := withCompanion(t, skillsRootWith(t))
	same, _ := os.ReadFile(filepath.Join(root, "helper/SKILL.md"))
	want, _ := os.ReadFile(filepath.Join(root, "super-code/SKILL.md"))

	repo := t.TempDir()
	writeTree(t, repo, map[string]string{
		".claude/skills/super-code/SKILL.md": "a released super-code\n",
		".agents/skills/helper/SKILL.md":     string(same),
	})
	if _, err := installInto(repo, fakeExe(t), root); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, ".claude/skills/super-code/SKILL.md")); !bytes.Equal(got, want) {
		t.Errorf("the released driver was not replaced: %q", got)
	}

	for _, c := range []struct {
		name     string
		manifest bool
		driver   string
	}{
		{"unknown text, no manifest", false, "the project's own super-code\n"},
		{"released text, manifest present", true, "a released super-code\n"},
	} {
		repo := t.TempDir()
		if c.manifest {
			if _, err := installInto(repo, fakeExe(t), root); err != nil {
				t.Fatal(err)
			}
			if err := os.Remove(filepath.Join(repo, ".claude/skills/super-code/SKILL.md")); err != nil {
				t.Fatal(err)
			}
			raw, _ := os.ReadFile(filepath.Join(repo, installManifest))
			var m manifest
			if err := json.Unmarshal(raw, &m); err != nil {
				t.Fatal(err)
			}
			delete(m.Files, ".claude/skills/super-code/SKILL.md")
			out, _ := json.Marshal(m)
			writeTree(t, repo, map[string]string{installManifest: string(out)})
		}
		writeTree(t, repo, map[string]string{".claude/skills/super-code/SKILL.md": c.driver})
		_, err := installInto(repo, fakeExe(t), root)
		if err == nil || !strings.Contains(err.Error(), ".claude/skills/super-code/SKILL.md: exists and was not written by install") {
			t.Errorf("%s: not a conflict: %v", c.name, err)
		}
		if got, _ := os.ReadFile(filepath.Join(repo, ".claude/skills/super-code/SKILL.md")); string(got) != c.driver {
			t.Errorf("%s: the driver file changed: %q", c.name, got)
		}
	}
}

// The released-driver table names every driver, each hash a sha256.
func TestReleasedDriverSHA256(t *testing.T) {
	for _, d := range driverSkills {
		if len(releasedDriverSHA256[d.Skill]) == 0 {
			t.Errorf("%s has no released versions", d.Skill)
		}
		for _, h := range releasedDriverSHA256[d.Skill] {
			if !sha256Re.MatchString(h) {
				t.Errorf("%s: %q is no sha256", d.Skill, h)
			}
		}
	}
}

// A manifest install did not write is refused before install reads or
// changes anything on its word: a key outside a harness skill directory (even
// one naming an absent file, or a file whose digest it matches), a key that is
// not canonical, a bad hash or version, an unknown field.
func TestInstallRefusesInvalidManifest(t *testing.T) {
	root := withCompanion(t, skillsRootWith(t))
	notes := "keep me\n"
	h := digest([]byte(notes))
	for name, body := range map[string]string{
		"absent file outside":   `{"version":1,"files":{"notes/nonexistent.md":{"sha256":"` + h + `","exec":false}}}`,
		"matching file outside": `{"version":1,"files":{"notes/keep.md":{"sha256":"` + h + `","exec":false}}}`,
		"skills dir itself":     `{"version":1,"files":{".claude/skills/keep.md":{"sha256":"` + h + `","exec":false}}}`,
		"dot-dot":               `{"version":1,"files":{".claude/skills/x/../../../notes/keep.md":{"sha256":"` + h + `","exec":false}}}`,
		"absolute":              `{"version":1,"files":{"/etc/passwd":{"sha256":"` + h + `","exec":false}}}`,
		"bad hash":              `{"version":1,"files":{".claude/skills/helper/SKILL.md":{"sha256":"abc","exec":false}}}`,
		"bad version":           `{"version":2,"files":{}}`,
		"no files":              `{"version":1}`,
		"unknown field":         `{"version":1,"files":{},"owner":"x"}`,
		"not json":              `files: none`,
		"trailing data":         `{"version":1,"files":{}} {"version":1,"files":{"notes/keep.md":{"sha256":"` + h + `","exec":false}}}`,
	} {
		repo := t.TempDir()
		writeTree(t, repo, map[string]string{"notes/keep.md": notes, installManifest: body})
		before := files(t, repo)
		written, err := installInto(repo, fakeExe(t), root)
		if err == nil || !strings.Contains(err.Error(), "is not install's manifest") || len(written) != 0 {
			t.Errorf("%s: install accepted it: %v %v", name, written, err)
		}
		if got := files(t, repo); !slices.Equal(got, before) {
			t.Errorf("%s: install wrote %v", name, got)
		}
		if raw, _ := os.ReadFile(filepath.Join(repo, "notes/keep.md")); string(raw) != notes {
			t.Errorf("%s: the project's file changed", name)
		}
	}
}

// The executable bit is part of what install owns: a locally changed bit on a
// script still shipped is a conflict, not silently reset, and on a script
// retired by the next version keeps the file.
func TestInstallTracksTheExecutableBit(t *testing.T) {
	root := withCompanion(t, skillsRootWith(t))
	repo := t.TempDir()
	if _, err := installInto(repo, fakeExe(t), root); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join(repo, ".claude/skills/helper/scripts/run")
	if err := os.Chmod(script, 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := installInto(repo, fakeExe(t), root); err == nil || !strings.Contains(err.Error(), ".claude/skills/helper/scripts/run: exists and was not written by install") {
		t.Errorf("a changed executable bit was not a conflict: %v", err)
	}
	if st, _ := os.Stat(script); st.Mode().Perm() != 0o644 {
		t.Errorf("the local mode was reset: %v", st.Mode())
	}
	v2 := skillsRootWith(t)
	writeTree(t, v2, map[string]string{"helper/SKILL.md": "content of helper/SKILL.md\n", "helper/helper-prompt.md": "content of helper/helper-prompt.md\n"})
	written, err := installInto(repo, fakeExe(t), v2)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(script); err != nil {
		t.Errorf("the retired script, its bit changed locally, was removed: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, ".agents/skills/helper/scripts")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the unchanged retired script's directory is left: %v", err)
	}
	if !slices.Contains(written, "kept: .claude/skills/helper/scripts/run (no longer installed, but changed locally)") {
		t.Errorf("the kept script is not reported: %v", written)
	}
}

// Upgrading from one skills version to the next removes what the new version
// no longer ships (an auxiliary file, a whole retired skill) from both
// harnesses when unchanged, keeps and reports a removed file changed locally,
// and replaces what changed.
func TestInstallUpgradeRemovesRetiredSkillFiles(t *testing.T) {
	v1 := withCompanion(t, skillsRootWith(t))
	writeTree(t, v1, map[string]string{
		"helper/old-prompt.md":     "retired prompt\n",
		"retired/SKILL.md":         "---\nname: retired\n---\n",
		"retired/retired-notes.md": "notes\n",
	})
	repo := t.TempDir()
	if _, err := installInto(repo, fakeExe(t), v1); err != nil {
		t.Fatal(err)
	}
	writeTree(t, repo, map[string]string{".agents/skills/retired/retired-notes.md": "my notes\n"})
	v2 := withCompanion(t, skillsRootWith(t))
	writeTree(t, v2, map[string]string{"helper/SKILL.md": "---\nname: helper\n---\nversion 2\n"})
	written, err := installInto(repo, fakeExe(t), v2)
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, dir := range skillDirs {
		for _, d := range driverSkills {
			want = append(want, dir+"/"+d.Skill+"/SKILL.md")
		}
		want = append(want, dir+"/helper/SKILL.md", dir+"/helper/helper-prompt.md", dir+"/helper/scripts/run")
	}
	for _, d := range driverSkills {
		want = append(want, ".superpowers/assets/skills/"+d.Skill+"/SKILL.md", ".superpowers/assets/skills/"+d.Skill+"/a-prompt.md")
	}
	want = append(want,
		installAssetsManifest,
		".superpowers/assets/skills/helper/SKILL.md",
		".superpowers/assets/skills/helper/helper-prompt.md",
		".superpowers/assets/skills/helper/scripts/run",
		".superpowers/assets/skills/notes/README.md",
	)
	want = append(want, agentsRuleRel, ".agents/skills/retired/retired-notes.md", ".codex/rules/super-workflow.rules", ".gitignore", ".superpowers/bin/super", ".superpowers/install-manifest.json", "AGENTS.md")
	slices.Sort(want)
	if got := files(t, repo); !slices.Equal(got, want) {
		t.Errorf("files after the upgrade\n%v\nwant\n%v", got, want)
	}
	if _, err := os.Stat(filepath.Join(repo, ".claude/skills/retired")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("the retired skill's emptied directory is left: %v", err)
	}
	if raw, _ := os.ReadFile(filepath.Join(repo, ".claude/skills/helper/SKILL.md")); !strings.Contains(string(raw), "version 2") {
		t.Errorf("the changed SKILL.md was not replaced: %q", raw)
	}
	if !slices.Contains(written, "kept: .agents/skills/retired/retired-notes.md (no longer installed, but changed locally)") {
		t.Errorf("the kept file is not reported: %v", written)
	}
	raw, _ := os.ReadFile(filepath.Join(repo, installManifest))
	if strings.Contains(string(raw), "retired") || strings.Contains(string(raw), "old-prompt") {
		t.Errorf("the manifest still lists retired files:\n%s", raw)
	}
	// The next install is quiet: nothing left to remove or report.
	written, err = installInto(repo, fakeExe(t), v2)
	if err != nil || len(written) != 2 {
		t.Errorf("a repeat upgrade reported %v (%v)", written, err)
	}
}

// Installed as project skills, companions answer to bare names only: a
// plugin-qualified name of an installed skill is rewritten to the bare name in
// every installed Markdown copy; one naming no installed skill is left.
func TestInstallNamesCompanionsBare(t *testing.T) {
	root := withCompanion(t, skillsRootWith(t))
	writeTree(t, root, map[string]string{
		"other/SKILL.md":   "---\nname: other\n---\nThen invoke superpowers:helper, not superpowers:absent.\n",
		"other/scripts/go": "echo superpowers:helper\n",
	})
	repo := t.TempDir()
	if _, err := installInto(repo, fakeExe(t), root); err != nil {
		t.Fatal(err)
	}
	for _, dir := range skillDirs {
		raw, _ := os.ReadFile(filepath.Join(repo, dir, "other/SKILL.md"))
		if !strings.Contains(string(raw), "Then invoke helper, not superpowers:absent.") {
			t.Errorf("%s: %q", dir, raw)
		}
		script, _ := os.ReadFile(filepath.Join(repo, dir, "other/scripts/go"))
		if string(script) != "echo superpowers:helper\n" {
			t.Errorf("%s: a script was rewritten: %q", dir, script)
		}
	}
}

// Snapshot forks reinstall the running binary where install puts it, so a
// restored or fanned-out world can run the printed .superpowers/bin/super
// commands (engine sw-75a).
func TestConfigInstallsBinaryOnFork(t *testing.T) {
	if got := config().InstalledBinary; got != installBinPath {
		t.Errorf("MainConfig.InstalledBinary = %q, want %q", got, installBinPath)
	}
}

func TestInstallWritesAgentsRuleAndKeepsProjectsFile(t *testing.T) {
	root := withCompanion(t, skillsRootWith(t))
	repo := t.TempDir()
	if _, err := installInto(repo, fakeExe(t), root); err != nil {
		t.Fatal(err)
	}
	ruleRaw, err := os.ReadFile(filepath.Join(repo, agentsRuleRel))
	if err != nil {
		t.Fatal(err)
	}
	rule := string(ruleRaw)
	for _, want := range []string{".superpowers/bin/super", "git status", "git add", `git commit -m "..."`, "git rebase"} {
		if !strings.Contains(rule, want) {
			t.Errorf("%s lacks %q:\n%s", agentsRuleRel, want, rule)
		}
	}

	// Uninstall leaves the committed .agents/rules/super-workflow.md in place.
	if _, err := uninstallFrom(repo); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(repo, agentsRuleRel)); err != nil {
		t.Errorf("uninstall removed %s: %v", agentsRuleRel, err)
	}

	// An older managed rule is upgraded in place.
	stale := agentsRuleBeginMarker + "\nold rule\n" + agentsRuleEndMarker + "\n"
	writeTree(t, repo, map[string]string{agentsRuleRel: stale})
	written, err := installInto(repo, fakeExe(t), root)
	if err != nil || !slices.Contains(written, agentsRuleRel) {
		t.Fatalf("upgrade stale agents rule: written=%v err=%v", written, err)
	}
	if got, _ := os.ReadFile(filepath.Join(repo, agentsRuleRel)); string(got) != agentsRuleContent {
		t.Errorf("stale agents rule not replaced: %q", got)
	}

	// An unowned .agents/rules/super-workflow.md is refused before writing anything.
	customRepo := t.TempDir()
	custom := "# Project custom rule\n"
	writeTree(t, customRepo, map[string]string{agentsRuleRel: custom})
	if written, err := installInto(customRepo, fakeExe(t), root); err == nil || len(written) != 0 || !strings.Contains(err.Error(), "not written by install") {
		t.Fatalf("install over custom agents rule: written=%v err=%v", written, err)
	}
	if got := files(t, customRepo); !slices.Equal(got, []string{agentsRuleRel}) {
		t.Errorf("refused install wrote %v", got)
	}
}

func TestInstallGitignoreNarrowsSuperpowersAndAgentsIgnores(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	root := withCompanion(t, skillsRootWith(t))
	repo := gitRepo(t, false)
	if err := os.WriteFile(filepath.Join(repo, ".gitignore"), []byte(".superpowers/\n.agents/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for round := range 2 {
		if _, err := installInto(repo, fakeExe(t), root); err != nil {
			t.Fatalf("round %d: %v", round, err)
		}
		ignore, err := os.ReadFile(filepath.Join(repo, ".gitignore"))
		if err != nil {
			t.Fatal(err)
		}
		got := string(ignore)
		for _, want := range []string{
			".superpowers/*\n",
			"!" + installManifest + "\n",
			".agents/*\n",
			"!.agents/skills/\n",
			"!.agents/rules/\n",
			".agents/rules/*\n",
			"!" + agentsRuleRel + "\n",
		} {
			if !strings.Contains(got, want) {
				t.Errorf("round %d: .gitignore missing %q:\n%s", round, want, got)
			}
		}
		if strings.Contains(got, "\n.superpowers/\n") || strings.HasPrefix(got, ".superpowers/\n") {
			t.Errorf("round %d: broad .superpowers/ still present:\n%s", round, got)
		}
	}

	if err := os.WriteFile(filepath.Join(repo, ".agents/rules/private-local.md"), []byte("# private\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	checkIgnored := func(rel string, wantIgnored bool) {
		t.Helper()
		cmd := exec.Command("git", "-C", repo, "check-ignore", "--no-index", rel)
		out, err := cmd.CombinedOutput()
		ignored := err == nil
		if ignored != wantIgnored {
			t.Errorf("git check-ignore %q = %v (want %v)\n%s", rel, ignored, wantIgnored, out)
		}
	}
	checkIgnored(installManifest, false)
	checkIgnored(agentsRuleRel, false)
	checkIgnored(".agents/skills/super-auto/SKILL.md", false)
	checkIgnored(".agents/rules/private-local.md", true)
	checkIgnored(installBinPath, true)
	checkIgnored(".superpowers/assets/skills/super-auto/SKILL.md", true)
	checkIgnored(".superpowers/state/run.db", true)
}

func TestInstallSelfContainedAssetsSurviveDeletedCheckout(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the super binary")
	}
	for _, tool := range []string{"git", "bd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	build, ok := superauto.Build()
	if !ok {
		t.Skip("no build checkout")
	}
	bin := setup(t)
	tmp := t.TempDir()
	home := filepath.Join(tmp, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}

	// Stage a disposable source checkout with its own plugin.json version.
	srcCheckout := filepath.Join(tmp, "src-checkout")
	if err := os.CopyFS(filepath.Join(srcCheckout, "skills"), os.DirFS(build.SkillsDir)); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(srcCheckout, ".claude-plugin"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcCheckout, ".claude-plugin", "plugin.json"), []byte(`{"version":"7.7.7-selfcontained"}`), 0o644); err != nil {
		t.Fatal(err)
	}

	repoA := gitRepo(t, true)
	superRun(t, bin, home, tmp, "install", "--into", repoA, "--skills-root", filepath.Join(srcCheckout, "skills"))

	// Delete the source checkout completely; the installed binary in repoA must remain self-contained.
	if err := os.RemoveAll(srcCheckout); err != nil {
		t.Fatal(err)
	}
	binA := filepath.Join(repoA, installBinPath)

	// Chained install from repoA's installed binary into repoB with NO --skills-root flag,
	// plus a self-reinstall into repoA itself (which must be a clean no-op on assets).
	superRun(t, binA, home, repoA, "install", "--into", repoA)
	repoB := gitRepo(t, true)
	superRun(t, binA, home, repoA, "install", "--into", repoB)
	binB := filepath.Join(repoB, installBinPath)

	// Commit the install artifacts in repoB so preflight accepts the workspace, then run
	// `super run` without --assets or --param skillVersion=... and confirm it derives 7.7.7-selfcontained.
	for _, args := range [][]string{
		{"add", "-A"},
		{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false", "commit", "-qm", "install"},
	} {
		if out, err := exec.Command("git", append([]string{"-C", repoB}, args...)...).CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	stateB := filepath.Join(tmp, "state-b")
	runOut, _ := superRun(t, binB, home, repoB, "run", "--state-dir", stateB, "--workspace", repoB, "--harness", "claude", "--param", "goal=self-contained", "--param", "suite-command=true")
	runID := wf.RunID(strings.TrimSpace(runOut))
	recs, err := wf.ReadJournal(stateB, runID)
	if err != nil || len(recs) == 0 {
		t.Fatalf("read journal: %v", err)
	}
	var started wf.RunStartedData
	if err := json.Unmarshal(recs[0].Data, &started); err != nil {
		t.Fatal(err)
	}
	if started.Params["skillVersion"] != "7.7.7-selfcontained" {
		t.Fatalf("skillVersion = %q, want 7.7.7-selfcontained (params=%v)", started.Params["skillVersion"], started.Params)
	}
}

func TestInstallNotesGitInfoExcludeIgnoringSuperpowers(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not on PATH")
	}
	root := withCompanion(t, skillsRootWith(t))
	repo := gitRepo(t, false)
	excludePath := filepath.Join(repo, ".git", "info", "exclude")
	if err := os.MkdirAll(filepath.Dir(excludePath), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(excludePath, []byte(".superpowers/\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	var out, er bytes.Buffer
	if code := install([]string{"--into", repo, "--skills-root", root}, &out, &er); code != 0 {
		t.Fatalf("install exit %d: %s", code, er.String())
	}
	if !strings.Contains(out.String(), "info/exclude") || !strings.Contains(out.String(), installManifest) {
		t.Errorf("expected actionable note about info/exclude and %s, got:\n%s", installManifest, out.String())
	}
}

func TestInstallAndUninstallPreserveUnownedAssets(t *testing.T) {
	root := withCompanion(t, skillsRootWith(t))

	t.Run("direct_copyAssets_and_uninstallFrom", func(t *testing.T) {
		for _, action := range []string{"install", "uninstall"} {
			t.Run(action, func(t *testing.T) {
				repo := t.TempDir()
				assets := filepath.Join(repo, installAssetsDir)
				if err := os.MkdirAll(assets, 0o755); err != nil {
					t.Fatal(err)
				}
				path := filepath.Join(assets, "user-data.txt")
				if err := os.WriteFile(path, []byte("user data"), 0o644); err != nil {
					t.Fatal(err)
				}
				var err error
				if action == "install" {
					src := t.TempDir()
					if err := os.WriteFile(filepath.Join(src, "prompt.md"), []byte("bundled asset"), 0o644); err != nil {
						t.Fatal(err)
					}
					_, err = copyAssets(repo, src, assets)
				} else {
					_, err = uninstallFrom(repo)
				}
				if err == nil || !strings.Contains(err.Error(), "not written by install") {
					t.Fatalf("%s accepted unowned assets dir: err=%v", action, err)
				}
				data, readErr := os.ReadFile(path)
				if readErr != nil || string(data) != "user data" {
					t.Fatalf("%s returned %v and changed user assets: data=%q error=%v", action, err, data, readErr)
				}
				if got := files(t, repo); !slices.Equal(got, []string{installAssetsDir + "/user-data.txt"}) {
					t.Fatalf("%s mutated repo files: %v", action, got)
				}
			})
		}
	})

	t.Run("installInto_and_uninstallFrom_refuse_before_mutating_project", func(t *testing.T) {
		repo := t.TempDir()
		writeTree(t, repo, map[string]string{installAssetsDir + "/user-data.txt": "user data"})
		written, err := installInto(repo, fakeExe(t), root)
		if err == nil || len(written) != 0 || !strings.Contains(err.Error(), "not written by install") {
			t.Fatalf("installInto over unowned assets: written=%v err=%v", written, err)
		}
		if got := files(t, repo); !slices.Equal(got, []string{installAssetsDir + "/user-data.txt"}) {
			t.Fatalf("refused installInto mutated repo: %v", got)
		}

		// Even if an owned Codex rule and installed binary exist, an unowned
		// .superpowers/assets directory aborts uninstallFrom before removing anything.
		repoWithBin := t.TempDir()
		_, rule, err := codexRule(repoWithBin)
		if err != nil {
			t.Fatal(err)
		}
		writeTree(t, repoWithBin, map[string]string{
			codexRuleRel:                        rule,
			installBinPath:                      "binary",
			installAssetsDir + "/user-data.txt": "user data",
		})
		before := files(t, repoWithBin)
		removed, err := uninstallFrom(repoWithBin)
		if err == nil || len(removed) != 0 || !strings.Contains(err.Error(), "not written by install") {
			t.Fatalf("uninstallFrom over unowned assets: removed=%v err=%v", removed, err)
		}
		if got := files(t, repoWithBin); !slices.Equal(got, before) {
			t.Fatalf("refused uninstallFrom mutated repo: got=%v want=%v", got, before)
		}
	})

	t.Run("invalid_assets_manifest_refused_without_mutation", func(t *testing.T) {
		repo := t.TempDir()
		writeTree(t, repo, map[string]string{
			installAssetsDir + "/user-data.txt": "user data",
			installAssetsManifest:               `{"version":1,"files":{"../outside.txt":{"sha256":"` + digest([]byte("x")) + `","exec":false}}}`,
		})
		before := files(t, repo)
		if written, err := installInto(repo, fakeExe(t), root); err == nil || len(written) != 0 || !strings.Contains(err.Error(), "is not install's assets manifest") {
			t.Fatalf("installInto accepted bad assets manifest: written=%v err=%v", written, err)
		}
		if removed, err := uninstallFrom(repo); err == nil || len(removed) != 0 || !strings.Contains(err.Error(), "is not install's assets manifest") {
			t.Fatalf("uninstallFrom accepted bad assets manifest: removed=%v err=%v", removed, err)
		}
		if got := files(t, repo); !slices.Equal(got, before) {
			t.Fatalf("repo mutated after invalid assets manifest: %v", got)
		}
	})
}

func TestInstallAndUninstallPreserveUserFilesInMixedAssetsTree(t *testing.T) {
	v1 := withCompanion(t, skillsRootWith(t))
	writeTree(t, v1, map[string]string{
		"retired/SKILL.md":  "---\nname: retired\n---\n",
		"retired/prompt.md": "retired v1\n",
	})
	repo := t.TempDir()
	exe := fakeExe(t)
	if _, err := installInto(repo, exe, v1); err != nil {
		t.Fatal(err)
	}

	// User adds files inside the previously installed .superpowers/assets tree.
	userRootFile := filepath.Join(repo, installAssetsDir, "user-data.txt")
	userNestedFile := filepath.Join(repo, installAssetsDir, "skills", "user-extra", "note.md")
	writeTree(t, repo, map[string]string{
		installAssetsDir + "/user-data.txt":             "user data",
		installAssetsDir + "/skills/user-extra/note.md": "user nested note",
	})

	// Managed upgrade (v1 -> v2) updates managed assets, prunes retired managed
	// assets, and preserves both user-added files.
	v2 := withCompanion(t, skillsRootWith(t))
	writeTree(t, v2, map[string]string{
		"helper/helper-prompt.md": "helper v2\n",
	})
	written, err := installInto(repo, exe, v2)
	if err != nil {
		t.Fatalf("upgrade mixed tree: %v", err)
	}
	if !slices.Contains(written, installAssetsDir+"/") {
		t.Errorf("upgrade did not report %s/: %v", installAssetsDir, written)
	}
	if _, err := os.Stat(filepath.Join(repo, installAssetsDir, "skills/retired")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("retired managed asset directory still exists: %v", err)
	}
	if got, err := os.ReadFile(filepath.Join(repo, installAssetsDir, "skills/helper/helper-prompt.md")); err != nil || string(got) != "helper v2\n" {
		t.Errorf("managed asset not updated: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(userRootFile); err != nil || string(got) != "user data" {
		t.Fatalf("upgrade lost user-data.txt: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(userNestedFile); err != nil || string(got) != "user nested note" {
		t.Fatalf("upgrade lost user nested file: %q (%v)", got, err)
	}

	// Idempotent re-install on the mixed tree makes zero asset changes and preserves user files.
	writtenAgain, err := installInto(repo, exe, v2)
	if err != nil {
		t.Fatalf("idempotent reinstall mixed tree: %v", err)
	}
	if slices.Contains(writtenAgain, installAssetsDir+"/") {
		t.Errorf("idempotent reinstall unexpectedly rewrote %s/: %v", installAssetsDir, writtenAgain)
	}

	// A user-added file colliding with a new managed asset path refuses before mutating the project.
	v3Collide := withCompanion(t, skillsRootWith(t))
	writeTree(t, v3Collide, map[string]string{
		"user-extra/note.md": "bundled collision\n",
	})
	beforeCollide := files(t, repo)
	if w, err := installInto(repo, exe, v3Collide); err == nil || len(w) != 0 || !strings.Contains(err.Error(), installAssetsDir+"/skills/user-extra/note.md") {
		t.Fatalf("expected collision refusal before mutation: written=%v err=%v", w, err)
	}
	if got := files(t, repo); !slices.Equal(got, beforeCollide) {
		t.Fatalf("refused colliding upgrade mutated repo: %v", got)
	}
	if got, _ := os.ReadFile(userNestedFile); string(got) != "user nested note" {
		t.Fatalf("colliding upgrade overwrote user file: %q", got)
	}

	// Even when a user-added file has byte-for-byte identical content and mode to
	// a newly introduced asset in the next release, install must refuse to adopt
	// it into the manifest so a subsequent uninstall never deletes it.
	userIdenticalFile := filepath.Join(repo, installAssetsDir, "skills", "same-content", "doc.md")
	writeTree(t, repo, map[string]string{
		installAssetsDir + "/skills/same-content/doc.md": "identical content\n",
	})
	v3Identical := withCompanion(t, skillsRootWith(t))
	writeTree(t, v3Identical, map[string]string{
		"helper/helper-prompt.md": "helper v2\n",
		"same-content/doc.md":     "identical content\n",
	})
	beforeIdentical := files(t, repo)
	if _, err := copyAssets(repo, v3Identical, filepath.Join(repo, installAssetsDir)); err == nil || !strings.Contains(err.Error(), installAssetsDir+"/skills/same-content/doc.md") {
		t.Fatalf("expected identical-content unowned file refusal: err=%v", err)
	}
	if got := files(t, repo); !slices.Equal(got, beforeIdentical) {
		t.Fatalf("refused identical-content upgrade mutated repo: %v", got)
	}

	// Locally modified managed asset is preserved (not deleted) on uninstall,
	// alongside user-added files, while all unmodified managed assets are removed.
	editedManaged := filepath.Join(repo, installAssetsDir, "skills/notes/README.md")
	if err := os.WriteFile(editedManaged, []byte("locally edited readme"), 0o644); err != nil {
		t.Fatal(err)
	}
	removed, err := uninstallFrom(repo)
	if err != nil {
		t.Fatalf("uninstall mixed tree: %v", err)
	}
	if want := []string{codexRuleRel, installBinPath, installAssetsDir + "/"}; !slices.Equal(removed, want) {
		t.Errorf("uninstall removed %v, want %v", removed, want)
	}
	if _, err := os.Stat(filepath.Join(repo, installAssetsManifest)); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("assets manifest left behind after uninstall: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repo, installAssetsDir, "skills/helper")); !errors.Is(err, os.ErrNotExist) {
		t.Errorf("unmodified managed asset dir left behind after uninstall: %v", err)
	}
	if got, err := os.ReadFile(userRootFile); err != nil || string(got) != "user data" {
		t.Fatalf("uninstall lost user-data.txt: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(userNestedFile); err != nil || string(got) != "user nested note" {
		t.Fatalf("uninstall lost user nested file: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(userIdenticalFile); err != nil || string(got) != "identical content\n" {
		t.Fatalf("uninstall lost identical-content user file: %q (%v)", got, err)
	}
	if got, err := os.ReadFile(editedManaged); err != nil || string(got) != "locally edited readme" {
		t.Fatalf("uninstall lost locally edited asset: %q (%v)", got, err)
	}
}

func TestFreshCopyAssetsStagesAtomicallyWithoutPartialDir(t *testing.T) {
	// A failing fresh copyAssets leaves no partial .superpowers/assets directory
	// and no leftover .assets-stage-* staging directory.
	badSrc := t.TempDir()
	outside := filepath.Join(t.TempDir(), "secret.md")
	if err := os.WriteFile(outside, []byte("secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(badSrc, "a-first.md"), []byte("first"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(badSrc, "z-escape.md")); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	assets := filepath.Join(repo, installAssetsDir)
	if _, err := copyAssets(repo, badSrc, assets); err == nil {
		t.Fatal("expected escaping symlink failure")
	}
	if _, err := os.Lstat(assets); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("failed fresh copyAssets left partial assets path: %v", err)
	}
	if got := files(t, repo); len(got) != 0 {
		t.Fatalf("failed fresh copyAssets left files in repo: %v", got)
	}

	// A succeeding fresh copyAssets atomically renames the staged directory with
	// 0755 permissions and leaves no .assets-stage-* siblings under .superpowers/.
	goodSrc := t.TempDir()
	if err := os.WriteFile(filepath.Join(goodSrc, "prompt.md"), []byte("ok"), 0o644); err != nil {
		t.Fatal(err)
	}
	changed, err := copyAssets(repo, goodSrc, assets)
	if err != nil || !changed {
		t.Fatalf("fresh copyAssets: changed=%v err=%v", changed, err)
	}
	st, err := os.Stat(assets)
	if err != nil || st.Mode().Perm() != 0o755 {
		t.Fatalf("staged assets dir mode = %v (%v), want 0755", st, err)
	}
	entries, err := os.ReadDir(filepath.Dir(assets))
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if strings.HasPrefix(e.Name(), ".assets-stage-") {
			t.Errorf("leftover staging dir: %s", e.Name())
		}
	}
}
