package superauto

import (
	"slices"
	"strings"
	"testing"
)

// The plan's E test: a decomposition with an unowned shared helper, a consumer
// without an edge and a seam test outside its task gives all three reasons;
// the repaired graph is closed.
func TestOwnershipClosureFixture(t *testing.T) {
	broken := []WorkItem{
		{Title: "Seam contract: Store", Owns: []string{"store.Store", "store/stub.go"}},
		{Title: "Postgres store", Owns: []string{"store/pg.go"}, Consumes: []string{"store.Store", "util.Retry"},
			Replaces:  []StubReplacement{{Stub: "store/stub.go", Tests: []string{"store/stub_test.go"}}},
			BlockedBy: []string{"Seam contract: Store"}},
		{Title: "HTTP API", Owns: []string{"api/handler.go"}, Consumes: []string{"store.Store", "util.Retry"}},
		{Title: "Store tests", Owns: []string{"store/stub_test.go"}, BlockedBy: []string{"Seam contract: Store"}},
	}
	got := ownershipClosure(broken)
	want := []closureFinding{
		{Kind: closureUnowned, Subject: "util.Retry", Items: []string{"HTTP API", "Postgres store"}},
		{Kind: closureMissingEdge, Subject: "store.Store", Items: []string{"HTTP API", "Seam contract: Store"}},
		{Kind: closureSeamTests, Subject: "store/stub_test.go", Items: []string{"Postgres store", "Store tests"}},
	}
	if !slices.EqualFunc(got, want, func(a, b closureFinding) bool {
		return a.Kind == b.Kind && a.Subject == b.Subject && slices.Equal(a.Items, b.Items)
	}) {
		t.Fatalf("closure findings:\n got %+v\nwant %+v", got, want)
	}
	report := closureReport(broken)
	for _, line := range []string{
		"closure: unowned util.Retry · consumed by HTTP API; Postgres store",
		"closure: missing-edge HTTP API <- Seam contract: Store · consumes store.Store",
		"closure: seam-tests store/stub_test.go · replacer Postgres store · owned by Store tests",
	} {
		if !strings.Contains(report, line) {
			t.Errorf("report lacks %q:\n%s", line, report)
		}
	}

	repaired := []WorkItem{
		{Title: "Seam contract: Store", Owns: []string{"store.Store", "store/stub.go", "util.Retry"}},
		{Title: "Postgres store", Owns: []string{"store/pg.go"}, Consumes: []string{"store.Store", "util.Retry"},
			Replaces:  []StubReplacement{{Stub: "store/stub.go", Tests: []string{"store/stub_test.go"}}},
			BlockedBy: []string{"Seam contract: Store"}},
		// Blocked transitively through Postgres store: the edge is covered.
		{Title: "HTTP API", Owns: []string{"api/handler.go"}, Consumes: []string{"store.Store", "util.Retry"},
			BlockedBy: []string{"Postgres store"}},
	}
	if got := ownershipClosure(repaired); len(got) != 0 {
		t.Fatalf("repaired graph: want closed, got %+v", got)
	}
	if got := closureReport(repaired); got != "closure: closed" {
		t.Fatalf("repaired report = %q", got)
	}
}

// Two owners of one boundary is the other E1 failure: a third allocation or
// the earlier task, never whoever arrives first.
func TestOwnershipClosureOwnedTwice(t *testing.T) {
	items := []WorkItem{
		{Title: "A", Owns: []string{"cfg.Field"}},
		{Title: "B", Owns: []string{"cfg.Field"}},
	}
	got := ownershipClosure(items)
	if len(got) != 1 || got[0].Kind != closureOwnedTwice || got[0].Subject != "cfg.Field" || !slices.Equal(got[0].Items, []string{"A", "B"}) {
		t.Fatalf("got %+v", got)
	}
	if line := got[0].Line(); line != "closure: owned-twice cfg.Field · owners A; B" {
		t.Fatalf("line = %q", line)
	}
}

// A plan with no typed allocation (an older agent, or a tree with no
// boundaries) says so instead of reporting a vacuous pass.
func TestClosureReportUntyped(t *testing.T) {
	if got := closureReport([]WorkItem{{Title: "A"}, {Title: "B", BlockedBy: []string{"A"}}}); got != "closure: no typed allocation" {
		t.Fatalf("got %q", got)
	}
	if got := closureReport(nil); got != "closure: no typed allocation" {
		t.Fatalf("got %q", got)
	}
}

// An item consuming what it owns itself needs no edge, and a self-replaced
// stub's tests owned by the replacer are fine.
func TestOwnershipClosureSelf(t *testing.T) {
	items := []WorkItem{
		{Title: "A", Owns: []string{"x", "x_test.go"}, Consumes: []string{"x"},
			Replaces: []StubReplacement{{Stub: "x", Tests: []string{"x_test.go"}}}},
	}
	if got := ownershipClosure(items); len(got) != 0 {
		t.Fatalf("got %+v", got)
	}
}

// The later typed plan (a repair) replaces an earlier item by title; new
// titles append.
func TestMergeTypedPlans(t *testing.T) {
	a := []WorkItem{{Title: "A", Owns: []string{"x"}}, {Title: "B"}}
	b := []WorkItem{{Title: "B", Consumes: []string{"x"}}, {Title: "C"}}
	got := mergeTypedPlans(a, b)
	titles := []string{}
	for _, it := range got {
		titles = append(titles, it.Title)
	}
	if !slices.Equal(titles, []string{"A", "B", "C"}) || !slices.Equal(got[1].Consumes, []string{"x"}) {
		t.Fatalf("got %+v", got)
	}
}

// Review cases: a repeated consume is one finding; two replacers of one test
// with no other owner are fine together; a consumer of a seam test owned only
// through replaces is held to E2.
func TestOwnershipClosureEdgeCases(t *testing.T) {
	dup := []WorkItem{{Title: "A", Owns: []string{"x"}}, {Title: "B", Consumes: []string{"x", "x"}}}
	if got := ownershipClosure(dup); len(got) != 1 || got[0].Kind != closureMissingEdge {
		t.Errorf("duplicate consumes: got %+v, want one missing-edge", got)
	}
	twoReplacers := []WorkItem{
		{Title: "A", Replaces: []StubReplacement{{Stub: "s", Tests: []string{"s_test.go"}}}},
		{Title: "B", Replaces: []StubReplacement{{Stub: "s", Tests: []string{"s_test.go"}}}},
	}
	if got := ownershipClosure(twoReplacers); len(got) != 1 || got[0].Kind != closureOwnedTwice || !slices.Equal(got[0].Items, []string{"A", "B"}) {
		t.Errorf("two replacers: got %+v, want owned-twice A; B", got)
	}
	seamConsumer := []WorkItem{
		{Title: "A", Replaces: []StubReplacement{{Stub: "s", Tests: []string{"s_test.go"}}}},
		{Title: "B", Consumes: []string{"s_test.go"}},
	}
	got := ownershipClosure(seamConsumer)
	if len(got) != 1 || got[0].Kind != closureMissingEdge || !slices.Equal(got[0].Items, []string{"B", "A"}) {
		t.Errorf("seam-test consumer: got %+v, want missing-edge B <- A", got)
	}
}
