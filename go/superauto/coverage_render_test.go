package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The rendered coverage files are what requirements-tally and coverage-divergence
// read: run the real scripts over them.
func TestRenderedCoverageFilesFeedTheScripts(t *testing.T) {
	dir := t.TempDir()
	write := func(name, s string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	canon := write("canon.md", renderCoverageCanon(CoverageCanonResult{Requirements: []CoverageRequirement{
		{ID: "R1", Text: "first\noutcome"}, {ID: "R2", Text: "second"}}}))
	review := CoverageReviewResult{
		Requirements: []CoverageMapping{{ID: "R1", Tasks: []string{"a1", "a2"}}, {ID: "R2", Tasks: []string{}}, {ID: "R-new", Text: "extra", Tasks: []string{"a3"}}},
		Findings:     []CoverageFinding{{Type: "GAP", Requirement: "R2", Evidence: "nothing delivers it", ProposedFix: "add a leaf"}},
		NeedsSpec:    []string{"e1 — unclear"},
	}
	r1, r2 := write("r1.md", renderCoverageReview(review)), write("r2.md", renderCoverageReview(CoverageReviewResult{
		Requirements: []CoverageMapping{{ID: "R1", Tasks: []string{"a1"}}, {ID: "R2", Tasks: []string{"a2"}}}}))
	out, err := exec.Command("bash", "../../skills/super-design/scripts/requirements-tally", canon, r1, r2).CombinedOutput()
	if err != nil {
		t.Fatalf("tally: %v\n%s", err, out)
	}
	// R2 is unmapped in reviewer 1: both counts are kept. Both reviews have a block.
	if want := "requirements: 2 · mapped: 2 · unmapped: 1 (R2)\nr-new: extra\n"; string(out) != want {
		t.Errorf("tally output %q, want %q", out, want)
	}
	f1 := write("f1.md", renderCoverageUnion(CoverageUnionResult{Findings: review.Findings}))
	f2 := write("f2.md", renderCoverageUnion(CoverageUnionResult{Findings: []CoverageFinding{}}))
	if b, _ := os.ReadFile(f2); string(b) != "# no findings\n" {
		t.Errorf("empty findings rendered %q", b)
	}
	out, err = exec.Command("bash", "../../skills/super-design/scripts/coverage-divergence", f1, f2).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "findings: 1 → 0") {
		t.Errorf("divergence: %v\n%s", err, out)
	}
}

// Two requirement GAPs on one baseline row stay distinct through
// coverage-divergence: its key is type plus the rendered slot.
func TestDivergenceKeepsRequirementGapsOnOneRowDistinct(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, fs ...CoverageFinding) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(renderCoverageFindingLines(fs)), 0o644); err != nil {
			t.Fatal(err)
		}
		return p
	}
	g := func(r, b string) CoverageFinding {
		return CoverageFinding{Type: "GAP", Requirement: r, BaselineRow: b, Evidence: "e", ProposedFix: "f"}
	}
	both := write("both.md", g("R2", "B1"), g("R5", "B1"))
	one := write("one.md", g("R2", "B1"))
	out, err := exec.Command("bash", "../../skills/super-design/scripts/coverage-divergence", one, both).CombinedOutput()
	if err != nil || !strings.Contains(string(out), "findings: 1 → 2") || !strings.Contains(string(out), "novel: 1/2") {
		t.Errorf("divergence: %v\n%s", err, out)
	}
}
