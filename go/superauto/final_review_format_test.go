package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestRenderedFinalReviewIsCollectable: the archived review markdown is
// rendered by Go from the typed FinalReview, and the collection script's
// reader (report-verdict --complete, which report-status --collect runs on
// the archive) accepts it, for a clean review and for one with findings.
func TestRenderedFinalReviewIsCollectable(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed; report-verdict --complete needs it")
	}
	script, err := filepath.Abs(filepath.Join("..", "..", "skills", "super-code", "scripts", "report-verdict"))
	if err != nil {
		t.Fatal(err)
	}
	blocking := FinalReview{
		Checks:   []ReviewCheck{{Name: "suite", Result: "pass"}, {Name: "live smoke", Result: "not checked: no network"}},
		Findings: []ReviewFinding{{Severity: SeverityBlocking, Path: repoPath("a.go"), Title: "broken seam", Detail: "x"}, {Severity: SeverityNit, Path: repoPath("b.go"), Title: "naming", Detail: "y"}},
	}
	for name, want := range map[string]struct {
		review  FinalReview
		verdict string
	}{
		"clean":    {cleanReview(), "ready"},
		"findings": {blocking, "not ready"},
	} {
		t.Run(name, func(t *testing.T) {
			text := renderFinalReview(archiveReview(want.review))
			path := filepath.Join(t.TempDir(), "final-review-x.md")
			if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
				t.Fatal(err)
			}
			out, err := exec.Command("bash", script, "--complete", "--source", "format-check", path).CombinedOutput()
			if err != nil {
				t.Fatalf("report-verdict --complete rejected the rendered review: %v\n%s\n%s", err, out, text)
			}
			if !strings.Contains(string(out), `"verdict":"`+want.verdict) {
				t.Errorf("collected verdict %s, want %q", out, want.verdict)
			}
			if got := verdictText(archiveReview(want.review)); !strings.HasPrefix(got, want.verdict) {
				t.Errorf("verdictText %q, want prefix %q", got, want.verdict)
			}
		})
	}
}
