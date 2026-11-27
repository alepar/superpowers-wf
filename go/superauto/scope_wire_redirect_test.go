package superauto

import (
	"slices"
	"strings"
	"testing"
)

// r3WiringFixture is the shape of r3-sol-reliability-retry1 rewind7: three
// sweep dependencies, three supersedes and three task allocations, with a
// redirect that keeps eight items and narrows one allocation (sw-9mpv).
func r3WiringFixture() beadWiring {
	sweep := "all leaves (integration sweep)"
	return beadWiring{
		Deps: []beadDep{
			{Work: "Integration sweep", Blocker: sweep, WorkID: "ev.3", BlockerID: "ev.5"},
			{Work: "Integration sweep", Blocker: sweep, WorkID: "ev.3", BlockerID: "ev.6"},
			{Work: "Integration sweep", Blocker: sweep, WorkID: "ev.3", BlockerID: "ev.7"},
		},
		Supersedes: []beadReplacement{{Old: "ev.1", Replacement: "ev.5"}, {Old: "ev.2", Replacement: "ev.6"}, {Old: "ev.4", Replacement: "ev.7"}},
		Facts:      []beadFacts{{ID: "ev.5", Owns: []string{"a.md"}}, {ID: "ev.6", Owns: []string{"b.md"}}, {ID: "ev.7", Owns: []string{"c.md"}}},
	}
}

func r3WiringRequest(w beadWiring, k amendWireCorrection) ScopeGradeInput {
	return frozenAmendWiringRequest("Add three reliability scouts.", RedesignInput{EpicID: "ev"},
		frozenAmendCandidateOut{Digest: strings.Repeat("a", 64), Record: strings.Repeat("b", 64)}, "head", w, k)
}

func TestAmendWiringRedirectNarrowsInPlace(t *testing.T) {
	t.Parallel()
	w := r3WiringFixture()
	request := r3WiringRequest(w, amendWireCorrection{})
	if len(request.Next) != 9 {
		t.Fatalf("wiring items = %d, want 9", len(request.Next))
	}
	narrowed := amendWireID("Publish task allocation", "ev.7", "")
	var kept []string
	for _, work := range request.Next {
		if work.ID != narrowed {
			kept = append(kept, work.ID)
		}
	}
	receipt := ScopeGradeReceipt{CandidateID: "c1", Route: "redirect", Partition: &ScopeGradePartition{
		Kept: kept, Replaced: []string{narrowed},
		Replacement: "Publish the scope task as a focused compatibility check.",
		DirectCheck: "Run the scope disposition fixture.",
	}}
	k, err := correctAmendWiring(amendWireCorrection{}, request, receipt)
	if err != nil {
		t.Fatal(err)
	}
	corrected := r3WiringRequest(w, k)
	if corrected.Binding == request.Binding || len(corrected.Next) != 9 {
		t.Fatalf("corrected request must regrade a new candidate with every item: binding changed=%v, items=%d",
			corrected.Binding != request.Binding, len(corrected.Next))
	}
	i := slices.IndexFunc(corrected.Next, func(work ScopeGradeWork) bool { return work.ID == narrowed })
	if got := corrected.Next[i]; got.Expected != "Run the scope disposition fixture." ||
		!strings.Contains(got.Behavior, "Scope correction (amendment wiring): Publish the scope task") {
		t.Fatalf("narrowed item = %+v", got)
	}
	notes := amendWireNarrowings(corrected, k)
	if len(notes) != 1 || len(notes["ev.7"]) != 1 {
		t.Fatalf("narrowing notes = %v, want one on ev.7", notes)
	}
	if got := withoutDeferredWiring(w, k); len(got.Deps)+len(got.Supersedes)+len(got.Facts) != 9 {
		t.Fatalf("a replaced item keeps its tracker operation: %+v", got)
	}
	// The uncorrected request keeps its recorded binding.
	if again := r3WiringRequest(w, amendWireCorrection{}); again.Binding != request.Binding {
		t.Fatal("an uncorrected wiring request changed its binding")
	}
	if _, err := correctAmendWiring(k, corrected, receipt); err == nil {
		t.Fatal("a repeated redirect receipt was applied twice")
	}
}

func TestAmendWiringRedirectDefersAndRefuses(t *testing.T) {
	t.Parallel()
	w := r3WiringFixture()
	request := r3WiringRequest(w, amendWireCorrection{})
	var ids []string
	for _, work := range request.Next {
		ids = append(ids, work.ID)
	}
	deferred := amendWireID("Add dependency", "ev.3", "ev.7")
	rest := slices.DeleteFunc(slices.Clone(ids), func(id string) bool { return id == deferred })
	k, err := correctAmendWiring(amendWireCorrection{}, request,
		ScopeGradeReceipt{CandidateID: "c1", Route: "redirect", Partition: &ScopeGradePartition{Kept: rest, Deferred: []string{deferred}}})
	if err != nil {
		t.Fatal(err)
	}
	if got := withoutDeferredWiring(w, k); len(got.Deps) != 2 || slices.ContainsFunc(got.Deps, func(d beadDep) bool { return d.BlockerID == "ev.7" }) {
		t.Fatalf("deferred dependency was kept: %+v", got.Deps)
	}
	if got := r3WiringRequest(w, k); len(got.Next) != 8 {
		t.Fatalf("deferred item still graded: %d items", len(got.Next))
	}
	for name, p := range map[string]*ScopeGradePartition{
		"no partition":          nil,
		"unaccounted item":      {Kept: ids[1:]},
		"unknown item":          {Kept: append(slices.Clone(ids), "amend-wire-unknown")},
		"item named twice":      {Kept: ids, Deferred: ids[:1]},
		"replacement no check":  {Kept: ids[1:], Replaced: ids[:1], Replacement: "narrow it"},
		"replacement no action": {Kept: ids[1:], Replaced: ids[:1], DirectCheck: "check it"},
	} {
		if _, err := correctAmendWiring(amendWireCorrection{}, request, ScopeGradeReceipt{CandidateID: "c2", Route: "redirect", Partition: p}); err == nil {
			t.Errorf("%s: partition was applied", name)
		}
	}
}
