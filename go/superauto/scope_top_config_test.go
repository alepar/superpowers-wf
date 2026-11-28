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

func TestTopScopeCommittedConfigProjectsInFirstReviewAndRepair(t *testing.T) {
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
	commit := func(version, note, secret string) {
		t.Helper()
		files := map[string]string{
			"package.json":         `{"dependencies":{"demo":"^` + version + `"},"description":"` + note + `","config":{"api_key":"` + secret + `","source":"` + secret + `"}}` + "\n",
			"testdata/config.yaml": "enabled: true # " + note + "\nretries: " + version[:1] + "\n",
			"settings.toml":        "[http]\nretries = " + version[:1] + " # " + note + "\ntoken = '" + secret + "'\n",
		}
		for file, data := range files {
			p := filepath.Join(dir, file)
			if err := os.MkdirAll(filepath.Dir(p), 0700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(p, []byte(data), 0600); err != nil {
				t.Fatal(err)
			}
		}
		runGit("add", "package.json", "testdata/config.yaml", "settings.toml")
		runGit("commit", "-m", "config "+version)
	}
	observe := func(base string) string {
		t.Helper()
		cmd := exec.Command("bash", append([]string{"-c", topReviewPatchScript, "scope-review-patch"}, scopePatchArgs(base)...)...)
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("freeze committed diff: %v", err)
		}
		return string(out)
	}
	commit("1.0.0", "author rationale canary one", "private-credential-canary-one")
	runGit("switch", "-c", "candidate")
	commit("2.0.0", "author rationale canary two", "private-credential-canary-two")
	firstHead := runGit("rev-parse", "HEAD")
	firstPatch := observe("main")
	if err := os.WriteFile(filepath.Join(dir, "repair.sh"), []byte("exit 0\n"), 0600); err != nil {
		t.Fatal(err)
	}
	runGit("add", "repair.sh")
	runGit("commit", "-m", "later unrelated repair")
	repairPatch := observe("main")
	repairHead := runGit("rev-parse", "HEAD")

	world := newGateWorld()
	first := shell.Observe(shell.Run("test-config-first"))
	repair := shell.Observe(shell.Run("test-config-repair"))
	receipt := shell.Observe(shell.Run("test-config-review-receipt"))
	wftest.Set(world, first, shell.Result{Stdout: firstPatch})
	wftest.Set(world, repair, shell.Result{Stdout: repairPatch})
	code := CodeResult{InvocationID: "code", Review: wf.Ref[FinalReview]{Path: "final-review.md"}, ReviewResult: &FinalReview{}}
	raw, err := json.Marshal(scopedReviewSource{
		Base: runGit("rev-parse", "main"), Head: firstHead, ReviewSHA256: topScopeDigest(*code.ReviewResult),
	})
	if err != nil {
		t.Fatal(err)
	}
	wftest.Set(world, receipt, shell.Result{Stdout: string(raw)})
	type Projection struct{}
	type Done struct{}
	d := wf.New("scope-test-config-projection")
	project := wf.NewCompute[Projection](d, func(c wf.Ctx) ([2]ScopeGradeInput, error) {
		return [2]ScopeGradeInput{
			topScopeReview(c, first, receipt, code, ScopeGradeInput{Head: firstHead}),
			topScopeRepairDiff(c, repair, ScopeGradeInput{Head: repairHead}),
		}, nil
	}).Observes(first, repair, receipt)
	end := project.To(wf.NewTerminal[Done](d, wf.Success), "project committed config")
	var projections [2]ScopeGradeInput
	project.Route(func(out [2]ScopeGradeInput, _ wf.Ctx) wf.Edge[Projection] {
		projections = out
		return end
	}, end)
	wftest.New(d, wftest.WithWorld(world), wftest.WithTB(t)).Run(wftest.Resume())

	for i, name := range []string{"first review", "repair"} {
		t.Run(name, func(t *testing.T) {
			out := projections[i]
			if len(out.UnresolvedIDs) != 0 || len(out.Current.Diff) == 0 {
				t.Fatalf("committed config was not projected: %+v", out)
			}
			byPath := map[string]string{}
			for _, hunk := range out.Current.Diff {
				if strings.Contains(hunk.Excerpt, "rationale canary") || strings.Contains(hunk.Excerpt, "private-credential-canary") {
					t.Errorf("private material entered the projection: %+v", hunk)
				}
				byPath[hunk.Path] += hunk.Excerpt
			}
			for _, text := range []string{"dependencies", "demo", "^1.0.0", "^2.0.0", "config.source = <string> (changed)"} {
				if !strings.Contains(byPath["package.json"], text) {
					t.Errorf("package.json projection missing %q: %q", text, byPath["package.json"])
				}
			}
			for _, file := range []string{"testdata/config.yaml", "settings.toml"} {
				if !strings.Contains(byPath[file], "retries") {
					t.Errorf("%s projection missing changed setting: %q", file, byPath[file])
				}
			}
			if i == 1 && !strings.Contains(byPath["repair.sh"], "exit 0") {
				t.Error("the latest repair was absent from the base-to-head projection")
			}
		})
	}
}

func TestTopScopeMalformedAndUnsupportedConfigStaysUnresolved(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, source string }{
		{"package.json", `{"broken": }`},
		{"settings.yaml", "bad: [unterminated"},
		{"settings.toml", "bad = [unterminated"},
		{"testdata/fixture.txt", "unsupported fixture content"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			diff := "diff --git a/" + tc.name + " b/" + tc.name + "\n" +
				"new file mode 100644\nindex 0000..bbbb\n--- /dev/null\n+++ b/" + tc.name + "\n" +
				"@@ -0,0 +1 @@\n+" + tc.source + "\n"
			hunks, unresolved := topScopeHunks(diff, map[string][]byte{"bbbb": []byte(tc.source + "\n")})
			if len(hunks) != 1 || hunks[0].Excerpt != "" || len(unresolved) != 1 || unresolved[0] != hunks[0].ID {
				t.Fatalf("expected a named unresolved config hunk, got %+v, %v", hunks, unresolved)
			}
		})
	}
}
