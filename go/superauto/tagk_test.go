package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A pr target is read as one revision range (sw-tagk): "main...feat" names
// base main and head feat, never head ".feat"; a target with ".." that is
// not a range is refused.
func TestRoastTargetIsARevRange(t *testing.T) {
	t.Parallel()
	for in, want := range map[string][2]string{"main..feat": {"main", "feat"}, "main...feat": {"main", "feat"}, "v1.0..HEAD~1": {"v1.0", "HEAD~1"}} {
		r, ranged, err := roastTarget(in)
		if err != nil || !ranged || r.Base.String() != want[0] || r.Head.String() != want[1] {
			t.Errorf("roastTarget(%q) = %+v %v %v, want base %q head %q", in, r, ranged, err, want[0], want[1])
		}
	}
	if _, ranged, err := roastTarget("feat"); ranged || err != nil {
		t.Errorf("a single revision read as a range (%v, %v)", ranged, err)
	}
	for _, bad := range []string{"..feat", "main..", "a..b..c", "main....feat", "-x..main"} {
		if _, ranged, err := roastTarget(bad); !ranged || err == nil {
			t.Errorf("roastTarget(%q) accepted", bad)
		}
	}
	base, err := deriveRoastBase(wf.RunContext{Params: map[string]string{"mode": string(ModePR), "target": "main...feat"}})
	if err != nil || base != "main" {
		t.Errorf("deriveRoastBase = %q, %v", base, err)
	}
}

// Report and roast review one recorded pair (sw-tagk). Before, the report
// diffed {base}..{tip} on the base branch's name: once the base branch
// moved, it listed the base side's changes as the run's, while the roast
// (merge base ... head) did not. Both now diff merge-base(base, head) and
// head, the pair ReportHead records.
func TestReportAndRoastReviewTheSamePair(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t", "GIT_CONFIG_GLOBAL=/dev/null")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	commit := func(name string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(name+"\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		git("add", name)
		git("commit", "-q", "-m", name)
	}
	git("init", "-q", "-b", "main")
	commit("start.go")
	git("checkout", "-q", "-b", "run")
	commit("run.go")
	git("checkout", "-q", "main")
	commit("base-moved.go") // the base branch moves after the run branched
	git("checkout", "-q", "run")
	names := func(args ...string) []string {
		out := strings.Fields(git(append([]string{"diff", "--name-only"}, args...)...))
		slices.Sort(out)
		return out
	}
	if before := names("main..HEAD"); !slices.Contains(before, "base-moved.go") {
		t.Fatalf("the old two-dot report range = %v; the fixture should show it listing the base side", before)
	}
	pairBase, tip := git("merge-base", "main", "HEAD"), git("rev-parse", "HEAD")
	report, roast := names(pairBase, tip), names(pairBase+"..."+tip)
	if !slices.Equal(report, []string{"run.go"}) || !slices.Equal(report, roast) {
		t.Errorf("report pair %v, roast %v: want both only run.go", report, roast)
	}
}

// A run starts only at its worktree's top level (sw-tagk): git names paths
// from there, the workflow from the workspace.
func TestWorkspaceTopLevelCheck(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not on PATH")
	}
	dir := t.TempDir()
	if out, err := exec.Command("git", "init", "-q", dir).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	sub := filepath.Join(dir, "docs")
	if err := os.MkdirAll(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	check := WorkspaceTopLevelCheck()
	if r := check.Run(wf.PreflightContext{Workspace: dir}); r != nil {
		t.Errorf("the top level was refused: %+v", r)
	}
	top, _ := filepath.EvalSymlinks(dir)
	if r := check.Run(wf.PreflightContext{Workspace: sub}); r == nil || !strings.Contains(r.Cause, "not the top level") ||
		!(strings.Contains(r.Remedy, "--workspace "+dir) || strings.Contains(r.Remedy, "--workspace "+top)) {
		t.Errorf("an explicit subdirectory = %+v, want refused naming the top level", r)
	}
	if r := check.Run(wf.PreflightContext{Workspace: t.TempDir()}); r == nil {
		t.Error("a directory outside any git worktree was accepted")
	}
}

// A size's files are repository paths by form.RepoPath (sw-tagk): a control
// byte is refused, so the import-root test can never skip an entry; a
// correction listing one is refused at the promotion rows.
func TestSizeFilesAreRepoPaths(t *testing.T) {
	t.Parallel()
	size := func(files ...string) TaskSize {
		return TaskSize{Files: files, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	}
	for _, ok := range [][]string{{"a.go"}, {"app/[id]/page.tsx"}, {"my file.go"}} {
		if err := validateTaskSize(size(ok...)); err != nil {
			t.Errorf("%q refused: %v", ok, err)
		}
	}
	for _, bad := range []string{"vendor/a\tb.go", "a\nb.go", "./a.go", "/abs.go", " ", "a\\b.go", "src/*.go"} {
		if err := validateTaskSize(size(bad)); err == nil {
			t.Errorf("%q accepted", bad)
		}
	}
	tree := vendorImportTree()
	row := promoRow{ID: "root.1", Verdict: promoLeaf, Test: promoNone, Reason: "r", Size: &TaskSize{Files: []string{"go.mod", "vendor/a\tb.go"},
		Criteria: 3, Interfaces: []string{}, OpenQuestions: []string{}}}
	if err := validatePromotionRows(promoOut{Status: promoComplete, Rows: []promoRow{row}}, tree, "root"); err == nil {
		t.Error("a correction with a file that is not a repository path skipped the import-root check")
	}
}
