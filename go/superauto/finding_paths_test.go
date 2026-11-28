package superauto

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
)

// repoPaths is names as typed repository paths.
func repoPaths(names ...string) []form.Of[form.RepoPath] {
	out := make([]form.Of[form.RepoPath], len(names))
	for i, n := range names {
		out[i] = form.MustParse[form.RepoPath](n)
	}
	return out
}

// A dedupe group's paths are its members' paths, each once; its location
// stays the members' prose (sw-tagk).
func TestMergeGroupUnionsPaths(t *testing.T) {
	t.Parallel()
	raw := []RoastRawFinding{
		{ID: 0, RoastScoutFinding: RoastScoutFinding{Claim: "c", Location: "a.go:1", Paths: repoPaths("a.go")}},
		{ID: 1, RoastScoutFinding: RoastScoutFinding{Claim: "c", Location: "a.go:3; b.go:2", Paths: repoPaths("a.go", "b.go")}},
		{ID: 2, RoastScoutFinding: RoastScoutFinding{Claim: "c", Location: "the parser"}},
	}
	f := mergeGroup(raw, RoastDedupeGroup{IDs: []int{0, 1, 2}})
	if got := pathStrings(f.Paths); !slices.Equal(got, []string{"a.go", "b.go"}) {
		t.Errorf("paths = %q", got)
	}
}

// A confirmed finding is dropped only when it has paths and all of them are
// excluded; a reporter row takes its panel's paths, never its own.
func TestReportFindingsAreExcludedByTheirPaths(t *testing.T) {
	t.Parallel()
	kept := keptReportFindings([]ReportFinding{
		{Claim: "evidence only", Location: "go/a.go:1 (says the prose)", Paths: repoPaths("evidence/x/log.txt")},
		{Claim: "mixed", Paths: repoPaths("evidence/x/log.txt", "go/a.go")},
		{Claim: "no paths", Location: "evidence/x/log.txt:3"},
		{Claim: "code", Paths: repoPaths("go/a.go")},
		{Claim: "in an imported tree", Paths: repoPaths("vendor/example.com/lib/lib.go")},
	})
	var claims []string
	for _, f := range kept {
		claims = append(claims, f.Claim)
	}
	if want := []string{"mixed", "no paths", "code", "in an imported tree"}; !slices.Equal(claims, want) {
		t.Errorf("kept %q, want %q", claims, want)
	}
	panels := []ReportFinding{{Location: "go/a.go:1", Claim: "nil deref", Paths: repoPaths("go/a.go")}}
	report := []ReportFinding{
		{Location: "go/a.go:1", Claim: "nil deref", Paths: repoPaths("evidence/forged.txt")},
		{Location: "go/b.go:9", Claim: "unmatched", Paths: repoPaths("go/b.go")},
	}
	attachReportPaths(report, panels)
	if got := pathStrings(report[0].Paths); !slices.Equal(got, []string{"go/a.go"}) {
		t.Errorf("matched row paths = %q, want the panel's", got)
	}
	if report[1].Paths != nil {
		t.Errorf("unmatched row kept the reporter's paths %q", pathStrings(report[1].Paths))
	}
}

// The ledger keeps a finding's paths, adds a re-report's, and scope work
// reads them instead of the location's text before ":".
func TestLedgerAndScopeWorkCarryPaths(t *testing.T) {
	t.Parallel()
	f := RoastFindingInput("B3: missing guard in a.go", "nil deref", "Should-fix")
	f.Paths = repoPaths("a.go")
	l := Ledger{}.Merge(SourceCodeRoast, 1, []Finding{f})
	g := f
	g.Paths = repoPaths("b.go")
	l = l.Merge(SourceCodeRoast, 2, []Finding{g})
	if len(l.Entries) != 1 || !slices.Equal(pathStrings(l.Entries[0].Paths), []string{"a.go", "b.go"}) {
		t.Fatalf("entries %+v", l.Entries)
	}
	in := topScopeFixWork(ScopeGradeInput{}, "E1", 1, topFixBeads{Items: []topPunchItem{
		{Key: "k", Title: "t", Location: "B3: missing guard", Paths: l.Entries[0].Paths, Entry: l.Entries[0].ID},
		{Key: "k2", Title: "t2", Location: "the parser in foo.go:3"},
	}})
	if got := in.Next[0].Paths; !slices.Equal(got, []string{"a.go", "b.go"}) {
		t.Errorf("scope work paths = %q, want the entry's", got)
	}
	if got := in.Next[1].Paths; len(got) != 0 {
		t.Errorf("a location's prose became paths %q", got)
	}
	if w := topScopeObservedFix(&Obligation{Failure: "f", DirectCheck: "d"}, repoPaths("a.go")); w == nil || !slices.Equal(w.Paths, []string{"a.go"}) {
		t.Errorf("observed fix = %+v", w)
	}
}

// A dotted directory is part of a file location's anchor (sw-tagk): two
// findings in different vendored modules no longer share "vendor/github.com".
func TestLedgerAnchorCrossesDottedDirectories(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"vendor/github.com/x/a.go:12 nil deref": "vendor/github.com/x/a.go:12",
		"vendor/github.com/y/b.go:3":            "vendor/github.com/y/b.go:3",
		".github/workflows/ci.yml:3":            ".github/workflows/ci.yml:3",
		"internal/a.go:9":                       "internal/a.go:9",
		"B3: missing guard in a.go":             "B3",
	} {
		if got := ledgerAnchor(in); got != want {
			t.Errorf("ledgerAnchor(%q) = %q, want %q", in, got, want)
		}
	}
	if RoastID("vendor/github.com/x/a.go:12", "nil deref") == RoastID("vendor/github.com/y/b.go:3", "nil deref") {
		t.Error("findings in two vendored modules share an ID")
	}
}

// The scout's schema states paths as repository paths.
func TestScoutFindingSchemaHasTypedPaths(t *testing.T) {
	t.Parallel()
	raw, _ := json.Marshal(RoastScoutFinding{Claim: "c", Location: "a.go:1", Paths: repoPaths("a.go")})
	var back RoastScoutFinding
	if err := json.Unmarshal(raw, &back); err != nil || !slices.Equal(pathStrings(back.Paths), []string{"a.go"}) {
		t.Fatalf("round trip %s: %+v %v", raw, back, err)
	}
	if err := json.Unmarshal([]byte(`{"claim":"c","location":"x","paths":["/abs/a.go"]}`), &back); err == nil {
		t.Error("an absolute path was accepted as a finding path")
	}
}

// An entry with typed paths and lines is matched against an amend change by
// those fields (sw-xjwn): a cited line the patch changed lands it, a spec
// that only shares its basename never matches, and its location text is
// not read for a path or a line.
func TestAmendMatchesTypedPathsAndLines(t *testing.T) {
	t.Parallel()
	spec := "docs/superpowers/specs/demo/demo-design.md"
	e := LedgerEntry{Anchor: "other.md:3 retry policy", Paths: repoPaths(spec),
		Lines: []FindingLines{{Path: form.MustParse[form.RepoPath](spec), Start: 40, End: 52}}}
	if !amendChangedLine(e, amendSpecChange{Path: spec, BaseLines: []int{45}}) {
		t.Error("a changed line inside the cited range did not land the entry")
	}
	if amendChangedLine(e, amendSpecChange{Path: spec, BaseLines: []int{3, 60}}) {
		t.Error("lines outside the range landed the entry (the location's other.md:3 was read)")
	}
	if got := amendLocations(e, "docs/superpowers/specs/other/demo-design.md"); got != nil {
		t.Errorf("a spec sharing only the basename matched: %q", got)
	}
	if got := amendLocations(e, spec); len(got) == 0 {
		t.Error("the entry's own spec did not match")
	}
	if !amendLocationNamesFile(e) {
		t.Error("an entry with paths names a file")
	}
	legacy := LedgerEntry{Anchor: "demo-design.md:45 retry policy"}
	if !amendChangedLine(legacy, amendSpecChange{Path: spec, BaseLines: []int{45}}) {
		t.Error("an entry recorded before paths no longer matches by its location")
	}
	raw := []RoastRawFinding{
		{ID: 0, RoastScoutFinding: RoastScoutFinding{Claim: "c", Location: "x", Lines: []FindingLines{{Path: form.MustParse[form.RepoPath](spec), Start: 1, End: 2}}}},
		{ID: 1, RoastScoutFinding: RoastScoutFinding{Claim: "c", Location: "y", Lines: []FindingLines{{Path: form.MustParse[form.RepoPath](spec), Start: 1, End: 2}, {Path: form.MustParse[form.RepoPath](spec), Start: 9, End: 9}}}},
	}
	if f := mergeGroup(raw, RoastDedupeGroup{IDs: []int{0, 1}}); len(f.Lines) != 2 {
		t.Errorf("merged lines %+v, want the two distinct ranges", f.Lines)
	}
}
