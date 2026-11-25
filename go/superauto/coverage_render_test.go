package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The rendered coverage files are what requirements-tally and coverage-divergence
// read: run the real scripts over them.
func TestRenderedCoverageFilesFeedTheScripts(t *testing.T) {
	t.Parallel()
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
	if want := "requirements: 2 · mapped: 2 · unmapped: 1 (R2)\nr-new: [design: coverage proposal] extra\n"; string(out) != want {
		t.Errorf("tally output %q, want %q", out, want)
	}
	f1 := write("f1.md", renderCoverageUnion(CoverageUnionResult{Findings: review.Findings}, CoverageCanonResult{}))
	f2 := write("f2.md", renderCoverageUnion(CoverageUnionResult{}, CoverageCanonResult{}))
	if b, _ := os.ReadFile(f2); string(b) != "# valid reviews: 0\n# no findings\n" {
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
	t.Parallel()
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

func TestCoverageProvenanceSurvivesRoundRecords(t *testing.T) {
	t.Parallel()
	var canon CoverageCanonResult
	if err := json.Unmarshal([]byte(`{"requirements":[
		{"id":"R8","text":"meaningful examples","source":"human","sourceRef":"B6"},
		{"id":"R9","text":"pressure checks","source":"repository","sourceRef":"AGENTS.md / Skill Changes"},
		{"id":"R48","text":"paired outcomes file","source":"design","sourceRef":"Evidence proposal"}
	]}`), &canon); err != nil {
		t.Fatal(err)
	}
	if err := checkCoverageCanon(canon); err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{
		"R8 [human: B6] meaningful examples",
		"R9 [repository: AGENTS.md / Skill Changes] pressure checks",
		"R48 [design: Evidence proposal] paired outcomes file",
	} {
		if !strings.Contains(renderCoverageCanon(canon), want) {
			t.Errorf("canonical record missing %q: %s", want, renderCoverageCanon(canon))
		}
	}
	var review CoverageReviewResult
	if err := json.Unmarshal([]byte(`{"requirements":[{"id":"R-new","text":"a classifier","source":"design","sourceRef":"Research proposal","tasks":[]}],"findings":[],"needsSpec":[]}`), &review); err != nil {
		t.Fatal(err)
	}
	if err := checkCoverageReview(review); err != nil {
		t.Fatal(err)
	}
	if got := renderCoverageReview(review); !strings.Contains(got, "R-new: [design: Research proposal] a classifier → (unmapped)") {
		t.Errorf("review proposal lost its source: %s", got)
	}
}

func TestCoverageUnionRoutesOnlyAcceptedGaps(t *testing.T) {
	t.Parallel()
	canon := CoverageCanonResult{Requirements: []CoverageRequirement{
		{ID: "R8", Source: "human", SourceRef: "B6", Text: "required examples"},
		{ID: "R9", Source: "repository", SourceRef: "AGENTS.md", Text: "pressure checks"},
		{ID: "R10", Source: "human", SourceRef: "B4", Text: "severity floor"},
		{ID: "R48", Source: "design", SourceRef: "Draft", Text: "paired outcomes file"},
	}}
	u := CoverageUnionResult{Findings: []CoverageFinding{
		{Type: "GAP", Requirement: "R48", BaselineRow: "B4", Evidence: "ledger is empty", ProposedFix: "fill it"},
		{Type: "GAP", Requirement: "R8", BaselineRow: "B6", Evidence: "no docs control", ProposedFix: "add the example"},
		{Type: "GAP", Requirement: "R9", Evidence: "required checks omitted", ProposedFix: "run pressure cases"},
		{Type: "GAP", Requirement: "R10", BaselineRow: "B4", Evidence: "timeout drops floor", ProposedFix: "fix fallback"},
		{Type: "flag-sweep", Label: "t1", Evidence: "flag-sweep: t1 flag", ProposedFix: "check task"},
	}}
	got := renderCoverageUnion(u, canon)
	want := "# valid reviews: 0\nGAP · R8 / B6 · no docs control | fix: add the example\n" +
		"GAP · R9 · required checks omitted | fix: run pressure cases\n" +
		"GAP · R10 / B4 · timeout drops floor | fix: fix fallback\n" +
		"flag-sweep · t1 · flag-sweep: t1 flag | fix: check task\n" +
		"# advisory · GAP · R48 / B4 · ledger is empty | fix: fill it\n"
	if got != want {
		t.Errorf("findings:\n%s\nwant:\n%s", got, want)
	}
}

func TestCoverageUnnumberedDesignProposalStaysInMapping(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	body, err := os.ReadFile(filepath.Join(skills, "super-design", "coverage-reviewer-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	prompt := strings.Join(strings.Fields(string(body)), " ")
	for _, want := range []string{
		"A design `R-new` stays in the proposal mapping until it has a numbered ID.",
		"Do not emit a label-only GAP for an unnumbered design proposal.",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("reviewer prompt lacks %q", want)
		}
	}
	review := CoverageReviewResult{
		Requirements: []CoverageMapping{
			{ID: "R1", Tasks: []string{}},
			{ID: "R-new", Text: "classifier", Source: "design", SourceRef: "Research", Tasks: []string{}},
		},
		Findings:  []CoverageFinding{{Type: "GAP", Requirement: "R1", BaselineRow: "B4", Evidence: "timeout drops floor", ProposedFix: "fix fallback"}},
		NeedsSpec: []string{},
	}
	if err := checkCoverageReview(review); err != nil {
		t.Fatal(err)
	}
	if got := renderCoverageReview(review); !strings.Contains(got, "R-new: [design: Research] classifier → (unmapped)") {
		t.Errorf("review did not preserve the design proposal: %s", got)
	}
	canon := CoverageCanonResult{Requirements: []CoverageRequirement{
		{ID: "R1", Text: "severity floor", Source: "human", SourceRef: "B4"},
	}}
	union := CoverageUnionResult{Valid: 2, Findings: review.Findings}
	if got, want := renderCoverageUnion(union, canon), "# valid reviews: 2\nGAP · R1 / B4 · timeout drops floor | fix: fix fallback\n"; got != want {
		t.Errorf("repair input %q, want %q", got, want)
	}
}

func TestRetiredCoverageRowsStayReadableWithoutRouting(t *testing.T) {
	t.Parallel()
	old := CoverageRequirement{ID: "R2", Source: "design", SourceRef: "spec.md / ## Key abstractions", Text: "add an indirection"}
	active := CoverageRequirement{ID: "R1", Source: "human", SourceRef: "B1", Text: "preserve fallback"}
	canon := CoverageCanonResult{Requirements: []CoverageRequirement{active, old}}
	if got := renderCoverageCanon(canon); !strings.Contains(got, "\n# Archived requirements\n# R2 [design: spec.md / ## Key abstractions] add an indirection\n") {
		t.Errorf("canon did not archive the recorded row: %q", got)
	}
	legacyFinding := CoverageFinding{Type: "GAP", Requirement: "R2", Evidence: "missing", ProposedFix: "add it"}
	union := renderCoverageUnion(CoverageUnionResult{Valid: 2, Findings: []CoverageFinding{legacyFinding}}, canon)
	if strings.Contains(union, "\nGAP · R2") || !strings.Contains(union, "\n# archived · GAP · R2") {
		t.Errorf("union did not retain the archived finding as a comment: %q", union)
	}
	proposal := CoverageMapping{ID: "R-new", Source: "design", SourceRef: "## Key abstractions", Text: "add another adapter", Tasks: []string{}}
	review := renderCoverageReview(CoverageReviewResult{Requirements: []CoverageMapping{proposal}})
	if strings.Contains(review, "\nR-new:") || !strings.Contains(review, "# archived · R-new:") {
		t.Errorf("review did not archive the retired-stage proposal: %q", review)
	}
	newRow := old
	newRow.ID = "R3"
	if err := checkCoverageCanonReuse(CoverageCanonResult{Requirements: []CoverageRequirement{active, old, newRow}}, canon, true); err == nil {
		t.Error("canon assigned a new id to a retired-stage proposal")
	}

	old.Source, old.SourceRef = "", ""
	prior := CoverageCanonResult{Requirements: []CoverageRequirement{old}}
	old.Archived = true
	archived := CoverageCanonResult{Requirements: []CoverageRequirement{old}}
	if err := checkCoverageCanonReuse(archived, prior, true); err != nil {
		t.Fatalf("could not archive an existing unsourced row: %v", err)
	}
	if err := checkCoverageCanonReuse(prior, archived, true); err == nil {
		t.Error("canon reactivated an already archived row")
	}
	dir := t.TempDir()
	canonPath, reviewPath := filepath.Join(dir, "canon.md"), filepath.Join(dir, "review.md")
	for path, contents := range map[string]string{canonPath: renderCoverageCanon(archived), reviewPath: review} {
		if err := os.WriteFile(path, []byte(contents), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("bash", "../../skills/super-design/scripts/requirements-tally", canonPath, reviewPath).CombinedOutput()
	if want := "requirements: 0 · mapped: 0 · unmapped: 0\n"; err != nil || string(out) != want {
		t.Errorf("archive-only tally = %q (%v), want %q", out, err, want)
	}
}

func TestCoverageUnionRendersAttestationWithoutPromotingDraft(t *testing.T) {
	t.Parallel()
	canon := CoverageCanonResult{Requirements: []CoverageRequirement{
		{ID: "R1", Source: "design", SourceRef: "Terminal notes", Text: "retry after the deadline"},
	}}
	var union CoverageUnionResult
	if err := json.Unmarshal([]byte(`{"valid":2,"findings":[
		{"type":"GAP","requirement":"R1","baselineRow":"B1","evidence":"retry missing",
		 "proposedFix":"add retry","claim":"converts-limit","humanQuote":"Wait at most one second."},
		{"type":"GAP","baselineRow":"B1","evidence":"the direct path fails",
		 "proposedFix":"fix path","claim":"scope-gap","humanQuote":"Complete normal work."}
	]}`), &union); err != nil {
		t.Fatal(err)
	}
	got := renderCoverageUnion(union, canon)
	for _, want := range []string{
		"# advisory · GAP · R1 / B1",
		`source: [design: Terminal notes] | human quote: "Wait at most one second."`,
		"\nGAP · B1",
		`source: [human: B1] | human quote: "Complete normal work."`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("findings missing %q: %s", want, got)
		}
	}
	if strings.Contains(got, "\nGAP · R1") {
		t.Errorf("quote made a draft source actionable: %s", got)
	}
}

func TestCoverageApplyReceivesReviewProvenance(t *testing.T) {
	t.Parallel()
	finding := CoverageFinding{Type: "GAP", BaselineRow: "B1", Evidence: "missing", ProposedFix: "fix"}
	copied := finding
	copied.Claim, copied.HumanQuote = coverageScopeGap, "Complete normal work."
	r1 := CoverageReviewResult{
		Findings: []CoverageFinding{copied},
		Requirements: []CoverageMapping{
			{ID: "R-new", Text: "retry forever"},
			{ID: "R-new", Text: "keep required examples", Source: "repository", SourceRef: "AGENTS.md"},
			{ID: "R-new", Text: "bound waits", HumanQuote: "Wait at most one second."},
		},
	}
	r2 := CoverageReviewResult{Requirements: []CoverageMapping{{ID: "R-new", Text: "retry forever"}}}
	got := renderCoverageUnion(CoverageUnionResult{Valid: 2, Findings: []CoverageFinding{finding}}, CoverageCanonResult{}, r1, r2)
	for _, want := range []string{
		`claim: scope-gap | source: [human: B1] | human quote: "Complete normal work."`,
		"# proposal · [design: coverage proposal] retry forever\n",
		"# proposal · [repository: AGENTS.md] keep required examples\n",
		`# proposal · bound waits | source: unverified | human quote: "Wait at most one second."`,
	} {
		if strings.Count(got, want) != 1 {
			t.Errorf("Apply input should contain %q once:\n%s", want, got)
		}
	}
}
