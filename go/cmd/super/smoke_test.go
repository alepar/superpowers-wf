package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// superRun runs the built binary with HOME and every XDG dir under home, so
// nothing it starts touches the real home directory.
func superRun(t *testing.T, bin, home, dir string, args ...string) (stdout, stderr string) {
	t.Helper()
	cmd := exec.Command(bin, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "HOME="+home, "XDG_CONFIG_HOME="+home+"/c", "XDG_DATA_HOME="+home+"/d",
		"XDG_STATE_HOME="+home+"/s", "XDG_CACHE_HOME="+home+"/ca")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	if err := cmd.Run(); err != nil {
		t.Fatalf("%s %s: %v\nstdout:\n%s\nstderr:\n%s", bin, strings.Join(args, " "), err, out.String(), errb.String())
	}
	return out.String(), errb.String()
}

// TestConfigurationSmoke is the shipped path end to end: a plain `go build` of
// cmd/super from this checkout, `super install` with no --skills-root, the
// derived skillsRoot, and an offline superauto start whose first agent state
// binds a fork-owned prompt file from the build checkout.
func TestConfigurationSmoke(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the super binary")
	}
	build, ok := superauto.Build()
	if !ok {
		t.Skip("no build checkout: the binary was built with -trimpath or the source tree moved")
	}
	for _, tool := range []string{"git", "bd"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH", tool)
		}
	}
	cache, err := exec.Command("go", "env", "GOCACHE").Output() // before Isolate pins HOME
	if err != nil {
		t.Fatal(err)
	}
	evalenv.Isolate(t)
	t.Setenv("GOCACHE", strings.TrimSpace(string(cache)))
	tmp := t.TempDir()
	// evalenv.Isolate's root can hold a read-only Go module cache that the
	// build populates; make the whole test temp tree removable before the
	// TempDir cleanups run (they were registered earlier, so run later).
	t.Cleanup(func() {
		filepath.WalkDir(filepath.Dir(tmp), func(p string, d os.DirEntry, err error) error {
			if err == nil && d.IsDir() {
				os.Chmod(p, 0o755)
			}
			return nil
		})
	})
	home := filepath.Join(tmp, "home")
	if err := os.MkdirAll(home, 0o755); err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(tmp, "super")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil { // plain: no -trimpath
		t.Fatalf("go build: %v\n%s", err, out)
	}

	// Install with no --skills-root: the drivers come from the build checkout.
	repo := filepath.Join(tmp, "repo")
	superRun(t, bin, home, tmp, "run", "--help", "superauto") // the binary starts at all
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v\n%s", err, out)
	}
	superRun(t, bin, home, tmp, "install", "--into", repo)
	for _, d := range driverSkills {
		want, err := os.ReadFile(filepath.Join(build.SkillsDir, d.Skill, "SKILL.md"))
		if err != nil {
			t.Fatal(err)
		}
		for _, dir := range skillDirs {
			got, err := os.ReadFile(filepath.Join(repo, dir, d.Skill, "SKILL.md"))
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s/%s/SKILL.md differs from %s/%s/SKILL.md", dir, d.Skill, build.SkillsDir, d.Skill)
			}
		}
	}
	ignore, err := os.ReadFile(filepath.Join(repo, ".gitignore"))
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(string(ignore), "\n")
	for _, entry := range []string{".superpowers/bin/", ".superpowers/state/", ".worktrees/"} {
		if !slices.Contains(lines, entry) {
			t.Errorf(".gitignore lacks %q:\n%s", entry, ignore)
		}
	}

	// The CLI exposes the asset override separately from run parameters.
	help, _ := superRun(t, bin, home, tmp, "run", "--help", "superauto")
	if !strings.Contains(help, "-assets") {
		t.Fatalf("run help lacks --assets override:\n%s", help)
	}
	if regexp.MustCompile(`(?m)^\s*skillsRoot\s+`).MatchString(help) {
		t.Fatalf("run help still lists skillsRoot as a parameter:\n%s", help)
	}

	// An offline superauto start: the first agent state binds the fork-owned
	// root-brainstorm prompt, which the run reads from the build checkout.
	evalDir := filepath.Join(tmp, "eval")
	superRun(t, bin, home, tmp, "eval", "tinycalc", "prepare", "--skills-root", build.SkillsDir, "--super-bin", bin, "--dir", evalDir)
	state := evalDir + ".state"
	next, _ := superRun(t, bin, home, evalDir, "wf", "next", "--state-dir", state, "1", "--json")
	var offers []wf.Instruction
	if err := json.Unmarshal([]byte(next), &offers); err != nil || len(offers) != 1 {
		t.Fatalf("handout: %s %v", next, err)
	}
	const unit = "Design/RootBrainstorm#1"
	if !strings.Contains(next, `"state": "super-design/RootBrainstorm"`) || !strings.Contains(next, unit) {
		t.Fatalf("the first agent state is not super-design/RootBrainstorm:\n%s", next)
	}
	// The models verb names the flag and the tiers the entry uses.
	if out, _ := superRun(t, bin, home, tmp, "models", "superauto"); !strings.Contains(out, modelMapFlag+" <key>=<value>") || !strings.Contains(out, "  standard  ") {
		t.Errorf("super models superauto:\n%s", out)
	}
	superRun(t, bin, home, evalDir, "wf", "dev", "started", "--state-dir", state, unit,
		"--harness", "smoke", "--session", "s1", "--agent", "a1", "--transcript", filepath.Join(tmp, "transcript"))
	// The full rendered prompt (--json); the child is shown one page under
	// 2 KB that names the body file holding it (E1).
	fetched, _ := superRun(t, bin, home, evalDir, "wf", "prompt", "--state-dir", state, "--claim", handedClaim(t, offers[0]), "--json")
	var fetch wf.PromptFetch
	if err := json.Unmarshal([]byte(fetched), &fetch); err != nil {
		t.Fatalf("wf prompt --json: %v\n%s", err, fetched)
	}
	prompt := fetch.Prompt
	if len(fetch.Delivered) > 2048 || !strings.Contains(fetch.Delivered, "/prompt.md\n") {
		t.Errorf("wf prompt did not deliver one page naming the body file (%d bytes):\n%s", len(fetch.Delivered), fetch.Delivered)
	}

	promptFile := filepath.Join(build.SkillsDir, "super-design", "root-brainstorm-prompt.md")
	raw, err := os.ReadFile(promptFile)
	if err != nil {
		t.Fatalf("the fork-owned prompt is missing: %v", err)
	}
	// The file's opening, up to its first parameter-bearing line, is the
	// prompt's opening: the run read this file, not inline text.
	var opening []string
	for _, l := range strings.Split(string(raw), "\n") {
		if strings.Contains(l, "[") {
			break
		}
		opening = append(opening, l)
	}
	head := strings.TrimSpace(strings.Join(opening, "\n"))
	if !strings.HasPrefix(head, "# Root brainstorm prompt") || len(head) < 80 {
		t.Fatalf("unexpected opening of %s:\n%s", promptFile, head)
	}
	// An engine that opens every agent prompt with the rules for the run
	// (wf.RulesForAnyAgent, then a blank line) puts them ahead of the file.
	prompt = strings.TrimPrefix(prompt, wf.RulesForAnyAgent+"\n\n")
	if !strings.HasPrefix(prompt, head) {
		t.Errorf("the bound prompt does not start with the opening of %s:\nwant prefix:\n%s\ngot:\n%.400s", promptFile, head, prompt)
	}
}
