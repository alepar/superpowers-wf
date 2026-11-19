package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// scopeFixture is a two-commit repo whose second commit adds a run record, an
// evidence file, a .superpowers file and one code file. Every Go diff consumer
// must scope that range to the code file.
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
	for _, f := range []string{"docs/superpowers/runs/s/run.md", "evidence/e/log.txt", ".superpowers/sdd/e-plan/progress.md", "go/code.go"} {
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

	var argv []string
	for _, d := range r.reads {
		if d.Adapter == "shell" && d.Op == "run" {
			raw, _ := json.Marshal(d.Args["argv"])
			var a []string
			_ = json.Unmarshal(raw, &a)
			if len(a) > 1 && a[0] == "git" && a[1] == "diff" {
				argv = a
			}
		}
	}
	if argv == nil {
		t.Fatalf("no range diff read among %d reads", len(r.reads))
	}
	i := slices.IndexFunc(argv, func(a string) bool { return strings.Contains(a, "...") })
	if i < 0 {
		t.Fatalf("range diff argv %v has no base...head", argv)
	}
	argv[i] = "HEAD~1...HEAD"
	paths := strings.Fields(scopeFixture(t)(argv...))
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
// legacy-only command, as the definition renders it (quoted, every parameter
// bound), run for real over such a diff, replaces it with a package whose
// header names the captured range.
func TestReviewPromptLegacyCommandBuildsThePackage(t *testing.T) {
	tr, _ := runOneTask(t, taskPromptsRoot(t))
	rev := firstIssued(t, tr)["Review"]
	m := regexp.MustCompile("`(bash '[^`]*/review-package' [^`]*)`").FindStringSubmatch(rev.Prompt)
	if m == nil {
		if strings.Contains(rev.Prompt, "[SDD_SCRIPTS]") || !strings.Contains(rev.Prompt, "Legacy only") {
			t.Fatalf("the Review prompt carries no bound legacy package command:\n%s", rev.Prompt)
		}
		t.Skip("stub prompts name no command; the real-root tier checks it")
	}
	cmd := m[1]
	for _, want := range []string{"'" + rev.Inputs["SDD_SCRIPTS"] + "/review-package'", "'" + rev.Inputs["PLAN_FILE"] + "'", " " + rev.Inputs["BASE"] + " " + rev.Inputs["HEAD"] + " ", "'" + rev.Inputs["DIFF_FILE"] + "'", "'--exclude' 'evidence/**'"} {
		if !strings.Contains(cmd, want) {
			t.Errorf("legacy command %q lacks %q", cmd, want)
		}
	}
	run := scopeFixture(t)
	script, err := filepath.Abs("../../skills/subagent-driven-development/scripts/review-package")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join(t.TempDir(), "run records")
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
	cmd = strings.NewReplacer(rev.Inputs["SDD_SCRIPTS"]+"/review-package", script, rev.Inputs["PLAN_FILE"], brief,
		" "+rev.Inputs["BASE"]+" "+rev.Inputs["HEAD"]+" ", " "+base+" "+head+" ", rev.Inputs["DIFF_FILE"], diff).Replace(cmd)
	run("bash", "-c", cmd)
	pkg, err := os.ReadFile(diff)
	if err != nil {
		t.Fatal(err)
	}
	if first, _, _ := strings.Cut(string(pkg), "\n"); first != "# Review package: "+base+".."+head || !strings.Contains(string(pkg), "go/code.go") || strings.Contains(string(pkg), "run.md") {
		t.Errorf("the legacy command left no package for %s..%s:\n%s", base, head, pkg)
	}
}
