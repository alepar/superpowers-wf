package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// scopeFixture is a two-commit repo whose second commit adds a run record, an
// evidence file, a .superpowers file, vendored vendor/ and third_party/ files
// and one code file. Every Go diff consumer must scope that range to the code
// file.
func scopeFixture(t *testing.T) (run func(args ...string) string) {
	t.Helper()
	dir := t.TempDir()
	run = func(args ...string) string {
		t.Helper()
		cmd := exec.Command(args[0], args[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	run("git", "init", "-q")
	run("git", "commit", "-q", "--allow-empty", "-m", "base")
	for _, f := range []string{"docs/superpowers/runs/s/run.md", "evidence/e/log.txt", ".superpowers/sdd/e-plan/progress.md", "vendor/example.com/lib/lib.go", "third_party/tcell/tscreen.go", "go/code.go"} {
		full := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run("git", "add", "-f", ".")
	run("git", "commit", "-q", "-m", "add")
	return run
}

// The standalone roast range read, run for real on the fixture, scopes the
// range to the code file, standaloneReadiness reads it as available, and the
// route issues no read under the plan workspace.
func TestStandaloneRoastRangeIsScopedAndReadsNoPlanWorkspace(t *testing.T) {
	r := newRoastRun(t, standaloneInput(), []string{"correctness"}, readyOK, false)
	r.noAssembler = true
	r.run(prRound(panelSteps(true, false, true), okReport)...)

	var specs []string
	found := false
	for _, d := range r.reads {
		if d.Adapter == "git" && d.Op == "diff_names" {
			found = true
			if d.Args["a"] != "basesha" || d.Args["b"] != "headsha" {
				t.Fatalf("range read %v is not the captured pair", d.Args)
			}
			raw, _ := json.Marshal(d.Args["specs"])
			_ = json.Unmarshal(raw, &specs)
		}
	}
	if !found {
		t.Fatalf("no range diff read among %d reads", len(r.reads))
	}
	// The same pathspecs, run for real on the fixture, from a subdirectory.
	argv := append([]string{"git", "-C", "go", "diff", "--name-only", "-z", "HEAD~1", "HEAD", "--"}, specs...)
	var paths []string
	for _, p := range strings.Split(scopeFixture(t)(argv...), "\x00") {
		if p = strings.TrimSpace(p); p != "" {
			paths = append(paths, p)
		}
	}
	if !slices.Equal(paths, []string{"go/code.go"}) {
		t.Fatalf("range diff %v = %v, want only go/code.go", argv, paths)
	}
	got := readinessOf(roastEvidence{Mode: ModePR, Base: "b", Head: "h", Standalone: true, Touched: paths})
	if got.Coverage != "complete" || got.Provenance != "available" {
		t.Errorf("standalone readiness = %+v, want complete/available", got)
	}
	for _, d := range r.reads {
		if raw, _ := json.Marshal(d); strings.Contains(string(raw), "-plan") {
			t.Errorf("standalone route read the plan workspace: %s", raw)
		}
	}
}

// The task reviewer's package, built by the very argv the ReviewPackage
// state runs (the real review-package script, on a fixture repository),
// holds the code file and none of the run artifacts, and says it is scoped to
// code.
func TestTaskDiffFileIsScopedToCode(t *testing.T) {
	t.Parallel()
	_, w := runOneTask(t, taskPromptsRoot(t))
	var argv []string
	for _, e := range wftest.Applied(w) {
		raw, _ := json.Marshal(e.Args["argv"])
		var a []string
		if json.Unmarshal(raw, &a) == nil && len(a) > 1 && strings.HasSuffix(a[1], "/review-package") {
			argv = a
		}
	}
	if len(argv) < 6 || argv[0] != "bash" {
		t.Fatalf("no review-package run (argv %v)", argv)
	}
	run := scopeFixture(t)
	top := strings.TrimSpace(run("git", "rev-parse", "--show-toplevel"))
	script, err := filepath.Abs("../../skills/subagent-driven-development/scripts/review-package")
	if err != nil {
		t.Fatal(err)
	}
	brief := filepath.Join(t.TempDir(), "brief.md")
	if err := os.WriteFile(brief, []byte("# Task\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(t.TempDir(), "diff.patch")
	// The script, its --exclude options, then PLAN_FILE BASE HEAD OUTFILE.
	n := len(argv)
	argv[1], argv[n-4], argv[n-3], argv[n-2], argv[n-1] = script, brief, "HEAD~1", "HEAD", out
	run(argv...)
	patch, err := os.ReadFile(out)
	if err != nil {
		t.Fatalf("%v wrote no package in %s: %v", argv, top, err)
	}
	s := string(patch)
	if !strings.Contains(s, "go/code.go") || strings.Contains(s, "run.md") || strings.Contains(s, "evidence/e") || strings.Contains(s, "progress.md") {
		t.Errorf("review package not scoped to code:\n%s", s)
	}
	for _, g := range ReviewExcludes {
		if !strings.Contains(s, g) {
			t.Errorf("the package does not name the excluded glob %s:\n%s", g, s)
		}
	}
}

// A Review carried by adoption from a definition whose Implement edge wrote a
// plain git diff reaches the reviewer without a package. The prompt's
// legacy-only command, as the workflow renders it from the resolved operands
// (renderPackageCommand, every operand quoted), run for real over such a diff
// in a records directory whose path holds a space and a quote, replaces it
// with a package whose header names the captured range. The Review prompt
// carries that very command.
func TestReviewPromptLegacyCommandBuildsThePackage(t *testing.T) {
	t.Parallel()
	tr, _ := runOneTask(t, taskPromptsRoot(t))
	rev := firstIssued(t, tr)["Review"]
	if cmd := rev.Inputs["PACKAGE_COMMAND"]; cmd == "" || !strings.Contains(rev.Prompt, cmd) && strings.Contains(rev.Prompt, "Legacy only") {
		t.Errorf("the Review prompt does not carry its PACKAGE_COMMAND %q", cmd)
	}

	run := scopeFixture(t)
	script, err := filepath.Abs("../../skills/subagent-driven-development/scripts/review-package")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "run records", "it's here")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	brief, diff := filepath.Join(dir, "brief.md"), filepath.Join(dir, "diff.patch")
	if err := os.WriteFile(brief, []byte("# Task\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	base, head := strings.TrimSpace(run("git", "rev-parse", "HEAD~1")), strings.TrimSpace(run("git", "rev-parse", "HEAD"))
	if err := os.WriteFile(diff, []byte(run("git", "diff", base+".."+head, "--", "go/code.go")), 0o644); err != nil {
		t.Fatal(err)
	}
	trees, err := filepath.Abs("../../skills/super-code/scripts/import-trees")
	if err != nil {
		t.Fatal(err)
	}
	cmd, err := renderPackageCommand(shell.Result{Stdout: strings.Join([]string{script, brief, base, head, diff, trees, filepath.Join(dir, "import-patched")}, "\x00") + "\x00"})
	if err != nil {
		t.Fatal(err)
	}
	run("bash", "-c", cmd)
	pkg, err := os.ReadFile(diff)
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(string(pkg), "\n"); first != "# Review package: "+base+".."+head || !strings.Contains(string(pkg), "go/code.go") || strings.Contains(string(pkg), "run.md") {
		t.Errorf("%s left no package for %s..%s:\n%s", cmd, base, head, pkg)
	}
	if _, err := renderPackageCommand(shell.Result{Stdout: "only\x00two\x00"}); err == nil {
		t.Error("a short operand read rendered a command")
	}
}
