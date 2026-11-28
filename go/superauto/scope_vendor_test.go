package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// A candidate that vendors dependency trees is graded from one summary per
// imported tree: its imported files are never diffed or cat-filed, the
// evidence/ tree and the product file still project as hunks, a vendored file
// the run edited projects as its own hunk, and a review finding on an
// imported, unedited file fails its tree's summary (sw-esqo, sw-d3yv).
func TestScopePatchSummarizesVendoredTrees(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, "main")
	runGit := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	write := func(name, text string) {
		t.Helper()
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("main.go", "package main\nfunc main() { run(1) }\n")
	write("vendor/example.com/lib/old.go", "package lib\n// edited old\n")
	runGit("add", ".")
	runGit("commit", "-m", "base")
	runGit("switch", "-c", "candidate")
	write("main.go", "package main\nfunc main() { run(2) }\n")
	write("vendor/example.com/lib/old.go", "package lib\n// edited changed\nfunc Old() {}\n")
	write("vendor/example.com/lib/new.go", "package lib\nfunc New() {} // vendored-canary\n")
	write("vendor/example.com/lib/logo.bin", "\x00\x01vendored-canary\x00")
	write("vendor/modules.txt", "# example.com/lib v1.0.0\n")
	write("third_party/tcell/tscreen.go", "package tcell\nfunc Init() {} // vendored-canary\n")
	write("evidence/check.log", "exit 0\n")
	runGit("add", ".")
	runGit("commit", "-m", "vendor the library")
	head := runGit("rev-parse", "HEAD")

	cmd, _ := scopePatchCmd(t, "main")
	cmd.Dir = dir
	raw, err := cmd.Output()
	if err != nil {
		t.Fatalf("freeze committed diff: %v", err)
	}
	patch := string(raw)
	if strings.Contains(patch, "vendored-canary") || strings.Contains(patch, "diff --git a/third_party/") ||
		strings.Count(patch, "diff --git a/vendor/") != 1 || !strings.Contains(patch, "diff --git a/vendor/example.com/lib/old.go") {
		t.Fatalf("an imported file was diffed or cat-filed, or the edited one was not:\n%s", patch)
	}

	world := newGateWorld()
	first := shell.Observe(shell.Run("test-vendor-first"))
	repair := shell.Observe(shell.Run("test-vendor-repair"))
	receipt := shell.Observe(shell.Run("test-vendor-review-receipt"))
	wftest.Set(world, first, shell.Result{Stdout: patch})
	wftest.Set(world, repair, shell.Result{Stdout: patch})
	vendored := ReviewFinding{Path: repoPath("vendor/example.com/lib/new.go"), Title: "vendored rollback differs from the pinned module"}
	code := CodeResult{InvocationID: "code", Review: wf.Ref[FinalReview]{Path: "final-review.md"},
		ReviewResult: &FinalReview{Findings: []ReviewFinding{vendored}}}
	source, err := json.Marshal(scopedReviewSource{
		Base: runGit("rev-parse", "main"), Head: head, ReviewSHA256: topScopeDigest(*code.ReviewResult),
	})
	if err != nil {
		t.Fatal(err)
	}
	wftest.Set(world, receipt, shell.Result{Stdout: string(source)})
	type Projection struct{}
	type Done struct{}
	d := wf.New("scope-test-vendor-summary")
	project := wf.NewCompute[Projection](d, func(c wf.Ctx) ([2]ScopeGradeInput, error) {
		return [2]ScopeGradeInput{
			topScopeReview(c, first, receipt, code, ScopeGradeInput{Head: head}),
			topScopeRepairDiff(c, repair, ScopeGradeInput{Head: head}),
		}, nil
	}).Observes(first, repair, receipt)
	end := project.To(wf.NewTerminal[Done](d, wf.Success), "project the vendored candidate")
	var projections [2]ScopeGradeInput
	project.Route(func(out [2]ScopeGradeInput, _ wf.Ctx) wf.Edge[Projection] {
		projections = out
		return end
	}, end)
	wftest.New(d, wftest.WithWorld(world), wftest.WithTB(t)).Run(wftest.Resume())

	findingID := "final-review:" + topScopeDigest(FindingKey(vendored.Path, vendored.Title))[:12]
	for i, name := range []string{"first review", "repair"} {
		t.Run(name, func(t *testing.T) {
			out := projections[i]
			if len(out.UnresolvedIDs) != 0 {
				t.Fatalf("unresolved IDs: %v", out.UnresolvedIDs)
			}
			byPath := map[string]ScopeGradeHunk{}
			for _, hunk := range out.Current.Diff {
				if strings.Contains(hunk.Excerpt, "vendored-canary") {
					t.Errorf("vendored text entered the projection: %+v", hunk)
				}
				if strings.HasPrefix(hunk.Path, "vendor/") && hunk.Path != "vendor/" && hunk.Path != "vendor/example.com/lib/old.go" ||
					strings.HasPrefix(hunk.Path, "third_party/") && hunk.Path != "third_party/" {
					t.Errorf("a vendored file projected as its own hunk: %+v", hunk)
				}
				byPath[hunk.Path] = hunk
			}
			for _, want := range []ScopeGradeHunk{
				{ID: "summary:vendor", Path: "vendor/", Status: "summary", Category: "unknown", Added: 5, Deleted: 1,
					Excerpt: "vendor/: 4 files changed, +5 -1 lines; imported at " + head[:12] + ", unverified: no offline reproduction (go-vendor), patched files from history and declarations only; 1 patched files graded from their own hunks, the rest from this summary only"},
				{ID: "summary:third_party", Path: "third_party/", Status: "summary", Category: "unknown", Added: 2,
					Excerpt: "third_party/: 1 files changed, +2 -0 lines; imported at " + head[:12] + ", unverified: no offline reproduction (shape), patched files from history and declarations only; 0 patched files graded from their own hunks, the rest from this summary only"},
			} {
				if got := byPath[want.Path]; got != want {
					t.Errorf("summary for %s = %+v, want %+v", want.Path, got, want)
				}
			}
			for _, file := range []string{"main.go", "evidence/check.log", "vendor/example.com/lib/old.go"} {
				if _, ok := byPath[file]; !ok {
					t.Errorf("%s did not project: %v", file, out.Current.Diff)
				}
			}
			mechanisms := map[string]ScopeGradeMechanism{}
			for _, m := range out.Mechanisms {
				mechanisms[m.ID] = m
			}
			for _, id := range []string{"summary:vendor", "summary:third_party"} {
				if m, ok := mechanisms[id]; !ok || len(m.HunkIDs) != 1 || m.HunkIDs[0] != id {
					t.Errorf("no single-hunk mechanism for %s: %+v", id, m)
				}
			}
			if i == 0 {
				if got := mechanisms["summary:vendor"].FailureIDs; len(got) != 1 || got[0] != findingID {
					t.Errorf("vendored finding fails %v, want the vendor summary to carry %s", got, findingID)
				}
				if _, ok := mechanisms["review-failures-outside-diff"]; ok {
					t.Error("a finding inside a summarized root was reported outside the diff")
				}
			}
		})
	}
}
