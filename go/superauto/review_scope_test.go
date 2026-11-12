package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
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

// The task reviewer's diff file, built by the very argv the Implement edge
// issues, holds the code file and none of the run artifacts.
func TestTaskDiffFileIsScopedToCode(t *testing.T) {
	_, w := runOneTask(t, taskPromptsRoot(t))
	var argv []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "shell" && strings.HasPrefix(fmt.Sprint(e.Key), "task-diff") {
			raw, _ := json.Marshal(e.Args["argv"])
			_ = json.Unmarshal(raw, &argv)
		}
	}
	if len(argv) < 7 {
		t.Fatalf("no task-diff effect (argv %v)", argv)
	}
	run := scopeFixture(t)
	// $1 base, $2 head, $3 output file; the rest is the pathspec.
	argv[4], argv[5], argv[6] = "HEAD~1", "HEAD", "out/diff.patch"
	run(argv...)
	patch, err := os.ReadFile(filepath.Join(strings.TrimSpace(run("git", "rev-parse", "--show-toplevel")), "out", "diff.patch"))
	if err != nil {
		t.Fatal(err)
	}
	if s := string(patch); !strings.Contains(s, "go/code.go") || strings.Contains(s, "run.md") || strings.Contains(s, "evidence/") || strings.Contains(s, ".superpowers") {
		t.Errorf("task diff not scoped to code:\n%s", s)
	}
}
