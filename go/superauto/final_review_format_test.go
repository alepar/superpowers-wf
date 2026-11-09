package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
)

// endHeadingRE matches a bullet that names one end heading in the prompt's
// "Review file format" section: - `## Heading`.
var endHeadingRE = regexp.MustCompile("(?m)^- `(## [^`]+)`$")

// TestFinalReviewFixtureMatchesPromptFormat: the fixture is written in the
// format final-review-prompt.md instructs, so (1) its last four headings are the
// four end headings the prompt names, in order, and (2) report-verdict's
// format-check accepts it, which is the self-check the prompt tells the agent
// to run.
func TestFinalReviewFixtureMatchesPromptFormat(t *testing.T) {
	prompt, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", "final-review-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	var want []string
	for _, m := range endHeadingRE.FindAllStringSubmatch(string(prompt), -1) {
		want = append(want, m[1])
	}
	if len(want) != 4 {
		t.Fatalf("final-review-prompt.md names %d end headings %q, want 4", len(want), want)
	}

	fixture := filepath.Join("testdata", "final-review-format.md")
	text, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	var headings []string
	for _, l := range strings.Split(string(text), "\n") {
		if strings.HasPrefix(l, "## ") {
			headings = append(headings, l)
		}
	}
	if len(headings) < 4 || !slices.Equal(headings[len(headings)-4:], want) {
		t.Errorf("fixture ends with headings %q, want the prompt's four %q", headings, want)
	}

	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed; report-verdict --complete needs it")
	}
	script := filepath.Join("..", "..", "skills", "super-code", "scripts", "report-verdict")
	out, err := exec.Command("bash", script, "--complete", "--source", "format-check", fixture).CombinedOutput()
	if err != nil {
		t.Fatalf("report-verdict --complete --source format-check rejected the fixture: %v\n%s", err, out)
	}
}
