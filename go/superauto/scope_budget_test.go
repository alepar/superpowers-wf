package superauto

import (
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestScopeReportIncludesLimitsAndEveryDecision(t *testing.T) {
	t.Parallel()
	history := `{"id":"scope-initial","record":{"epics":10,"depth":3,"files":80}}
{"id":"scope/1","record":{"answer":"extend","dimension":"files","value":100,"reason":"The goal needs 81 files.","counts":{"epics":1,"depth":0,"files":81}}}
{"id":"scope/2","record":{"answer":"freeze","dimension":"depth","counts":{"epics":5,"depth":4,"files":90},"degraded":true}}`
	lines, err := scopeReportLines(history)
	if err != nil {
		t.Fatal(err)
	}
	report := composeReport(ReportInput{Scope: lines})
	for _, want := range []string{"epics 10, depth 3, files 80", "epics 10, depth 3, files 100", "extend files to 100", "freeze", "epics 5, depth 4, files 90", "Degraded"} {
		if !strings.Contains(report, want) {
			t.Errorf("scope report missing %q: %s", want, report)
		}
	}
	if _, err := scopeReportLines("broken"); err == nil {
		t.Fatal("malformed history silently reported")
	}
}

func TestScopeExtensionIsPersonOnly(t *testing.T) {
	t.Parallel()
	s := designState(t, "ScopeExtension")
	if s.Reservation != "reserved" {
		t.Fatalf("scope gate reservation: %s", s.Reservation)
	}
	for _, p := range designView(t).Policy {
		if p.Gate == "ScopeExtension" {
			t.Fatal("scope budget has an automatic answer")
		}
	}
	for _, e := range designState(t, "DescendCursor").Edges {
		if e.To == "CoverageRound" || e.To == "Sweep" || e.To == "Descend" {
			t.Fatalf("cursor bypasses scope budget: %+v", e)
		}
	}
}

func TestScopeRunParameters(t *testing.T) {
	t.Parallel()
	for _, r := range paramsWith(BuildCheckout{}, false) {
		if r.Def.Name() != EntrySuperAuto && r.Def.Name() != EntrySuperDesign {
			continue
		}
		found := map[string]string{}
		for _, p := range r.Params {
			found[p.Name] = p.Value
		}
		for name, want := range map[string]string{"scope-epics": "10", "scope-depth": "3", "scope-files": "80"} {
			if found[name] != want {
				t.Errorf("%s %s=%q want %q", r.Def.Name(), name, found[name], want)
			}
		}
		// Both design entry points issue the source pager from their binary.
		if found[measurementExecutableParam] == "" {
			t.Errorf("%s does not declare the baseline pager executable", r.Def.Name())
		}
	}
}

func TestScopePersonLimitsAndHistory(t *testing.T) {
	t.Parallel()
	limits, err := parseScopeLimits("4", "3", "80")
	if err != nil || limits != (scopeLimits{4, 3, 80}) {
		t.Fatalf("limits %+v: %v", limits, err)
	}
	for _, bad := range []string{"0", "-1", "many"} {
		if _, err := parseScopeLimits(bad, "3", "80"); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
	history := `{"id":"scope/1","record":{"answer":"extend","dimension":"epics","value":9}}
{"id":"r1/GAP/B1","record":{"scopeDecision":"park"}}
{"id":"scope/2","record":{"answer":"extend","dimension":"files","value":100}}
{"id":"scope/3","record":{"answer":"freeze"}}`
	s, err := readScopeBudget(history, limits)
	if err != nil {
		t.Fatal(err)
	}
	if s.Limits != (scopeLimits{9, 3, 100}) || !s.Frozen || len(s.Decisions) != 3 {
		t.Fatalf("history: %+v", s)
	}
	if _, err := readScopeBudget(`{"id":"scope/1","record":{"answer":"extend","dimension":"epics","value":2}}`, limits); err == nil {
		t.Fatal("accepted shrinking extension")
	}
}

func TestScopeFactsMissingAndEncodedDeclarations(t *testing.T) {
	t.Parallel()
	f, err := collectScopeFacts("r", `[{"id":"r","issue_type":"epic"},{"id":"a","parent":"r","issue_type":"task"},{"id":"b","parent":"r","issue_type":"task","metadata":{"sp_size":"{\"files\":[\"x.go\"]}"}},{"id":"c","parent":"r","issue_type":"task","metadata":{"sp_size":{"files":[]}}}]`)
	if err != nil {
		t.Fatal(err)
	}
	if f.Counts.Files != 1 || len(f.MissingSize) != 1 || f.MissingSize[0] != "a" {
		t.Fatalf("missing size masked: %+v", f)
	}
}

// Catch inclusive limits and a budget check that skips flat trees.
func TestScopeBudgetBoundaries(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		counts scopeLimits
		want   string
	}{
		{scopeLimits{10, 3, 80}, ""},
		{scopeLimits{11, 4, 81}, "epics"},
		{scopeLimits{10, 4, 81}, "depth"},
		{scopeLimits{1, 0, 81}, "files"},
	} {
		if got := scopeExceeded(tc.counts, scopeLimits{10, 3, 80}); got != tc.want {
			t.Errorf("counts %+v: got %q, want %q", tc.counts, got, tc.want)
		}
	}
}

// Count current work once: decomposed epics must not double-count children;
// pending promotions must retain their estimate until decomposition replaces it.
func TestScopeFactsUseLeafDeclarations(t *testing.T) {
	t.Parallel()
	raw := `[
 {"id":"r","issue_type":"epic","status":"open"},
 {"id":"r.a","parent":"r","issue_type":"epic","status":"open","metadata":{"sp_size":{"files":["old1","old2","old3"]}}},
 {"id":"r.a.t","parent":"r.a","issue_type":"task","status":"open","metadata":{"sp_size":{"files":["a.go","a_test.go"]}}},
 {"id":"r.b","parent":"r","issue_type":"epic","status":"open","labels":["sp:needs-design"],"metadata":{"sp_size":{"files":["b.go"]}}},
 {"id":"r.s","parent":"r","issue_type":"task","title":"integration-sweep: root","status":"open","labels":["sp-kind:sweep"]},
 {"id":"r.closed","parent":"r","issue_type":"task","status":"closed"}
]`
	f, err := collectScopeFacts("r", raw)
	if err != nil {
		t.Fatal(err)
	}
	if f.Counts != (scopeLimits{3, 1, 3}) || f.PendingPromotions != 1 {
		t.Fatalf("wrong scope: %+v", f)
	}
	if len(f.MissingSize) != 0 {
		t.Fatalf("unexpected undeclared work: %v", f.MissingSize)
	}
	if len(f.LargestSubtrees) == 0 || f.LargestSubtrees[0].ID != "r.a" {
		t.Fatalf("largest subtree: %+v", f.LargestSubtrees)
	}
}

func TestScopeFactsRejectMalformedTree(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{`{}`, `[{"id":"r","issue_type":"epic"},{"id":"x","parent":"x","issue_type":"task"}]`} {
		if _, err := collectScopeFacts("r", raw); err == nil {
			t.Fatalf("accepted %s", raw)
		}
	}
}

func TestFrozenScopeRefusesDecomposition(t *testing.T) {
	t.Parallel()
	before := `[{"id":"r","issue_type":"epic"},{"id":"a","parent":"r","issue_type":"task"}]`
	for _, after := range []string{
		`[{"id":"r","issue_type":"epic"},{"id":"a","parent":"r","issue_type":"epic"}]`,
		`[{"id":"r","issue_type":"epic"},{"id":"a","parent":"r","issue_type":"task"},{"id":"b","parent":"a","issue_type":"task"}]`,
	} {
		if err := checkFrozenScope(before, after); err == nil {
			t.Fatalf("frozen tree expanded: %s", after)
		}
	}
	after := `[{"id":"r","issue_type":"epic"},{"id":"a","parent":"r","issue_type":"task","description":"corrected","dependencies":[{"depends_on_id":"r.s","type":"blocks"}]},{"id":"r.s","parent":"r","issue_type":"task","labels":["sp-kind:sweep"]}]`
	if err := checkFrozenScope(before, after); err != nil {
		t.Fatalf("safe correction refused: %v", err)
	}
}

func TestFrozenScopeCannotRevivePromotionOrReclassifyRows(t *testing.T) {
	t.Parallel()
	before := `[{"id":"r","issue_type":"epic"},{"id":"p","parent":"r","issue_type":"epic","labels":["sp:needs-design"]},{"id":"s","parent":"r","issue_type":"task","labels":["sp-kind:sweep"]}]`
	if err := checkFrozenScope(before, before); err == nil {
		t.Fatal("pending childless epic revived after freeze")
	}
	changed := `[{"id":"r","issue_type":"epic"},{"id":"p","parent":"r","issue_type":"task"},{"id":"s","parent":"r","issue_type":"task"}]`
	if err := checkFrozenScope(before, changed); err == nil {
		t.Fatal("structural work became material after freeze")
	}
	safe := `[{"id":"r","issue_type":"epic"},{"id":"p","parent":"r","issue_type":"task"},{"id":"s","parent":"r","issue_type":"task","labels":["sp-kind:sweep"]}]`
	if err := checkFrozenScope(before, safe); err != nil {
		t.Fatalf("pending promotion safely demoted: %v", err)
	}
}

// r3-hermes-flash finding 30: Decompose filed a verify-elsewhere follow-up
// with no parent, as its prompt says, and the bead carried the root's sp
// label, so the scope tree listing returned it. The scope facts walked it to
// the root, failed on its ancestry and ScopeAdmission stopped the design. A
// follow-up or blocker bead is off the tree: the facts read the tree as if
// it were not listed, as the graph gate does.
func TestScopeFactsSkipOffTreeBeads(t *testing.T) {
	t.Parallel()
	size := `{"sp_size":{"files":["a.go"],"criteria":1,"interfaces":[],"open_questions":[]}}`
	tree := func(extra string) string {
		return `[{"id":"e1","title":"root","status":"open","issue_type":"epic","labels":["sp:e1"]},` +
			`{"id":"e1.1","title":"build it","status":"open","issue_type":"task","parent":"e1","labels":["sp:e1"],"metadata":` + size + `}` + extra + `]`
	}
	want, err := collectScopeFacts("e1", tree(""))
	if err != nil {
		t.Fatal(err)
	}
	offTree := `,{"id":"v-89o","title":"not verified: no host: the Windows smoke test","status":"open","issue_type":"task","labels":["sp:e1","verify-elsewhere","verify-for:e1"]}` +
		`,{"id":"b-1","title":"blocker: e1.1","status":"open","issue_type":"task","labels":["sp:e1","blocker"]}`
	got, err := collectScopeFacts("e1", tree(offTree))
	if err != nil {
		t.Fatalf("a parentless follow-up and a blocker carrying the root label: %v", err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("off-tree beads changed the scope facts:\n got %+v\nwant %+v", got, want)
	}
	// Only the off-tree shape is skipped. A labelled bead that sits in the
	// tree (an epic, or a bead with a parent) counts like any other row.
	attached := `,{"id":"e1.2","title":"wrongly labelled epic","status":"open","issue_type":"epic","parent":"e1","labels":["sp:e1","blocker"]}` +
		`,{"id":"e1.3","title":"wrongly labelled task","status":"open","issue_type":"task","parent":"e1","labels":["sp:e1","verify-elsewhere"]}`
	in, err := collectScopeFacts("e1", tree(attached))
	if err != nil {
		t.Fatal(err)
	}
	onlyEpic, err := collectScopeFacts("e1", tree(`,{"id":"e1.2","title":"wrongly labelled epic","status":"open","issue_type":"epic","parent":"e1","labels":["sp:e1","blocker"]}`))
	if err != nil {
		t.Fatal(err)
	}
	if in.Counts.Epics != want.Counts.Epics+1 || reflect.DeepEqual(in, onlyEpic) {
		t.Errorf("labelled beads inside the tree were excluded: epics %d (want %d); the labelled task changed nothing: %v", in.Counts.Epics, want.Counts.Epics+1, reflect.DeepEqual(in, onlyEpic))
	}
	// Final review: the parent may be recorded only as a parent-child
	// dependency; a labelled task whose such parent is missing is a material
	// orphan, not an off-tree bead.
	depOrphan := `,{"id":"d1","title":"labelled, parent by dependency","status":"open","issue_type":"task","labels":["sp:e1","verify-elsewhere"],"dependencies":[{"type":"parent-child","depends_on_id":"gone"}]}`
	if _, err := collectScopeFacts("e1", tree(depOrphan)); err == nil || !strings.Contains(err.Error(), "invalid ancestry for d1") {
		t.Errorf("a labelled task whose parent is a missing dependency: %v, want the ancestry error", err)
	}
	// Only a task is an off-tree bead: a labelled parentless bug is not skipped.
	bug := `,{"id":"g1","title":"labelled bug","status":"open","issue_type":"bug","labels":["sp:e1","blocker"]}`
	if _, err := collectScopeFacts("e1", tree(bug)); err == nil || !strings.Contains(err.Error(), "invalid ancestry for g1") {
		t.Errorf("a labelled parentless bug: %v, want it kept in the walk (the ancestry error)", err)
	}
	// An attached blocker-labelled task is material: its missing size shows.
	unsized := `,{"id":"e1.4","title":"attached, labelled, unsized","status":"open","issue_type":"task","parent":"e1","labels":["sp:e1","blocker"]}`
	u, err := collectScopeFacts("e1", tree(unsized))
	if err != nil || !slices.Contains(u.MissingSize, "e1.4") {
		t.Errorf("an attached blocker-labelled task: missing sizes %v, err %v; want e1.4 listed", u.MissingSize, err)
	}
	// A material task with a broken parent chain is still an error.
	orphan := `,{"id":"x1","title":"lost task","status":"open","issue_type":"task","parent":"gone","labels":["sp:e1"]}`
	if _, err := collectScopeFacts("e1", tree(orphan)); err == nil || !strings.Contains(err.Error(), "invalid ancestry for x1") {
		t.Errorf("an orphaned material task: %v, want the ancestry error", err)
	}
}
