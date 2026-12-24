package superauto

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// servedSources are the non-test Go sources of every package the client binary
// serves definitions from: go/superauto and go/cmd/super (which registers them).
func servedSources(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range []string{".", filepath.Join("..", "cmd", "super")} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			out[f] = string(b)
		}
	}
	return out
}

// TestModelSitesMapToTiers: the former wf.Model sites map haiku->light,
// sonnet->standard, opus->strong, fable->top. Roast identity and provenance
// use standard, and focused fix verification uses strong. Auto-research adds
// one strong triage and two standard research workers (doc, spike).
func TestModelSitesMapToTiers(t *testing.T) {
	t.Parallel()
	counts := map[string]int{}
	tierRE := regexp.MustCompile(`wf\.ModelTier\(wf\.(Tier[A-Za-z]+)\)`)
	for f, src := range servedSources(t) {
		if strings.Contains(src, "wf.Model(") {
			t.Errorf("%s still calls wf.Model(", f)
		}
		for _, m := range tierRE.FindAllStringSubmatch(src, -1) {
			counts[m[1]]++
		}
	}
	want := map[string]int{"TierLight": 1, "TierStandard": 16, "TierStrong": 13}
	total := 0
	for k, n := range counts {
		total += n
		if want[k] != n {
			t.Errorf("%s sites = %d, want %d", k, n, want[k])
		}
	}
	if total != 30 {
		t.Errorf("tiered sites = %d, want 30", total)
	}
	for k := range want {
		if counts[k] == 0 {
			t.Errorf("no %s site", k)
		}
	}
}

// TestReachedPromptsNameNoLiteralClaudeModel scans all template files for literal
// Claude model names so non-Claude harnesses only see resolved model tiers.
func TestReachedPromptsNameNoLiteralClaudeModel(t *testing.T) {
	t.Parallel()
	claude := regexp.MustCompile(`(?i)\b(opus|sonnet|haiku|fable)\b`)
	err := filepath.WalkDir(filepath.Join("..", "..", "skills"), func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".tmpl.md") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if m := claude.FindString(string(b)); m != "" {
			t.Errorf("%s names literal model %q", p, m)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
