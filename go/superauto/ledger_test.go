package superauto

import (
	"encoding/base64"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func roastIn(loc, claim, sev string) Finding { return RoastFindingInput(loc, claim, sev) }

func mustEntry(t *testing.T, l Ledger, id string) LedgerEntry {
	t.Helper()
	e, ok := l.Entry(id)
	if !ok {
		t.Fatalf("no entry %s in %+v", id, l.Entries)
	}
	return e
}

func lastEvent(e LedgerEntry) EventKind { return e.History[len(e.History)-1].Event }

func TestIdentity(t *testing.T) {
	t.Parallel()
	if RoastID("foo.go:10", "[Should-fix] Leaks the handle") != RoastID("foo.go:10", "leaks   the handle") {
		t.Error("severity label and whitespace changed the id")
	}
	if a, b := RoastID("foo.go:10", "leaks the handle"), RoastID("foo.go:10", "leaks the handle (still-open, see iteration 2)"); a != b {
		t.Errorf("status suffix changed the id: %s vs %s", a, b)
	}
	if RoastID("foo.go:10", "leaks the handle") != RoastID("foo.go:10", "[fix-regression] leaks the handle") {
		t.Error("[fix-regression] changed the id")
	}
	if RoastID("foo.go:10", "leaks the handle") == RoastID("foo.go:80", "leaks the handle") {
		t.Error("same claim at two lines shares an id")
	}
	if RoastID("foo.go:10", "leaks (all handles)") == RoastID("foo.go:10", "leaks") {
		t.Error("a non-status parenthesis was stripped")
	}
	if got := len(RoastID("a.go", "x")); got != 12 {
		t.Errorf("id length %d", got)
	}
	// Different shapes with the same inputs hash the same: one hash, three entry points.
	if RoastID("a.go:1", "t") != ReviewID("a.go:1", "t") || ReviewID("a.go:1", "t") != DisputeID("a.go:1", "t") {
		t.Error("shape id functions diverge")
	}
}

func TestAnchor(t *testing.T) {
	t.Parallel()
	for _, c := range []struct{ loc, want string }{
		{"B3", "B3"},
		{"spec I4; go/superauto/x.go:12", "go/superauto/x.go:12"},
		{"go/superauto/x.go:12; y.go:3", "go/superauto/x.go:12"},
		{"go/superauto/x.go", "go/superauto/x.go"},
		{"covers R12 in docs/a.md:4", "R12"},
		{"Spec  Section   I4; nothing else", "spec section i4"},
	} {
		if got := ledgerAnchor(c.loc); got != c.want {
			t.Errorf("ledgerAnchor(%q) = %q, want %q", c.loc, got, c.want)
		}
	}
}

func TestRoastFindingAndJudgedConfirmedShareAnId(t *testing.T) {
	t.Parallel()
	rf := RoastFinding{ID: "f1", Claim: "Leaks the handle", Location: "a.go:5; b.go:9", Evidence: "e"}
	items := []RoastFinding{rf}
	j := wf.MapResult[string, RoastPanelVerdict]{Items: map[string]wf.Instance[RoastPanelVerdict]{
		findingKey(0): {Class: wf.Accepted, Result: RoastPanelVerdict{Finding: findingKey(0), Confirmed: true, Severity: "Should-fix"}},
	}}
	confirmed := judgedConfirmed(items, j)
	if len(confirmed) != 1 {
		t.Fatalf("judgedConfirmed = %+v", confirmed)
	}
	if RoastID(rf.Location, rf.Claim) != RoastID(confirmed[0].Location, confirmed[0].Claim) {
		t.Error("RoastFinding and its judgedConfirmed form hash differently")
	}
}

func TestAdaptersKeys(t *testing.T) {
	t.Parallel()
	f := RoastFindingInput(" a.go:1 ", "claim", "Blocking", "Should-fix", "Blocking")
	want := []string{"[Blocking] a.go:1", "[Should-fix] a.go:1"}
	if strings.Join(f.Keys, "|") != strings.Join(want, "|") {
		t.Errorf("roast keys %q, want %q", f.Keys, want)
	}
	r := ReviewInput(ReviewFinding{Severity: "Should-fix", Path: repoPath("x/y.go"), Title: "Bad  Thing", Detail: "d"})
	if len(r.Keys) != 1 || r.Keys[0] != FindingKey(repoPath("x/y.go"), "Bad  Thing") || r.ID != ReviewID("x/y.go", "Bad  Thing") {
		t.Errorf("review input %+v", r)
	}
	d := DisputeInput("z.go:3", "disputed", "Should-fix")
	if d.ID != DisputeID("z.go:3", "disputed") || d.Anchor != "z.go:3" {
		t.Errorf("dispute input %+v", d)
	}
}

func TestMergeNewKnownAndCounts(t *testing.T) {
	t.Parallel()
	a := roastIn("a.go:1", "first", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{a, roastIn("n.go:1", "nit", "Nit"), roastIn("m.go:1", "minor", "Minor")})
	if len(l.Entries) != 1 || l.Counts["Nit"] != 1 || l.Counts["Minor"] != 1 {
		t.Fatalf("after round 1: entries %d counts %v", len(l.Entries), l.Counts)
	}
	l2 := l.Merge(SourceCodeRoast, 2, []Finding{a})
	if len(l2.Entries) != 1 || len(l2.Entries[0].History) != 2 || lastEvent(l2.Entries[0]) != EventMerged {
		t.Errorf("merging the same finding twice: %+v", l2.Entries)
	}
	if len(l.Entries[0].History) != 1 {
		t.Error("Merge mutated its input")
	}
	e := l2.Entries[0]
	if e.Status != StatusOpen || e.Owner != OwnerCode || e.Source != SourceCodeRoast || e.Anchor != "a.go:1" {
		t.Errorf("entry %+v", e)
	}
}

func TestOwnerPerSource(t *testing.T) {
	t.Parallel()
	for src, want := range map[Source]Owner{
		SourceDesignRoast: OwnerDesign, SourceAmendRoast: OwnerDesign,
		SourceCodeRoast: OwnerCode, SourceFinalReview: OwnerCode, SourceTaskFix: OwnerCode,
	} {
		l := NewLedger().Merge(src, 1, []Finding{roastIn("a.go:1", "c", "Blocking")})
		if got := l.Entries[0].Owner; got != want {
			t.Errorf("%s owner = %q, want %q", src, got, want)
		}
	}
	defer func() {
		if recover() == nil {
			t.Error("an unknown source did not panic")
		}
	}()
	NewLedger().Merge(Source("bogus"), 1, []Finding{roastIn("a.go:1", "c", "Blocking")})
}

func TestReopenAppliedOnMerge(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	asRecorded(l, &f)
	e, err := Apply(mustEntry(t, l, f.ID), "spw-1", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(e)
	if mustEntry(t, l, f.ID).Status != StatusApplied {
		t.Fatal("not applied")
	}
	l = l.Merge(SourceFinalReview, 2, []Finding{f})
	got := mustEntry(t, l, f.ID)
	if got.Status != StatusOpen || len(l.Entries) != 1 || got.FixSHA != "abc123" || got.Bead != "spw-1" {
		t.Errorf("reopened entry %+v", got)
	}
	var kinds []EventKind
	for _, ev := range got.History {
		kinds = append(kinds, ev.Event)
	}
	if fmt.Sprint(kinds) != "[merged applied merged reopened]" {
		t.Errorf("history %v", kinds)
	}
	// The Reopen transition on its own, and refused on a non-applied entry.
	if _, err := Reopen(got); !errors.Is(err, ErrIllegalTransition) {
		t.Errorf("reopen of open entry: %v", err)
	}
	ap, _ := Apply(got, "b", "s")
	if r, err := Reopen(ap); err != nil || r.Status != StatusOpen || lastEvent(r) != EventReopened {
		t.Errorf("Reopen: %+v %v", r, err)
	}
}

func TestNoDowngrade(t *testing.T) {
	t.Parallel()
	hi, lo := roastIn("a.go:1", "c", "Blocking"), roastIn("a.go:1", "c", "Should-fix")
	if hi.ID != lo.ID {
		t.Fatal("setup: ids differ")
	}
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{hi}).Merge(SourceCodeRoast, 2, []Finding{lo})
	e := mustEntry(t, l, hi.ID)
	if e.Severity != "Blocking" || e.Status != StatusEscalated || !strings.HasPrefix(e.Reason, "contested by code-roast: ") {
		t.Errorf("downgrade: %+v", e)
	}
	if !NeedsDecision(e) {
		t.Error("contested entry does not need a decision")
	}
	// An applied entry confirmed lower is reopened, then contested.
	f := roastIn("b.go:1", "c", "Blocking")
	l = NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	asRecorded(l, &f)
	ap, _ := Apply(mustEntry(t, l, f.ID), "b", "s")
	l = l.Update(ap).Merge(SourceFinalReview, 2, []Finding{roastIn("b.go:1", "c", "Should-fix")})
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || e.Severity != "Blocking" {
		t.Errorf("applied + lower: %+v", e)
	}
	// A higher severity is not a downgrade.
	l = NewLedger().Merge(SourceCodeRoast, 1, []Finding{lo}).Merge(SourceCodeRoast, 2, []Finding{hi})
	if e := mustEntry(t, l, lo.ID); e.Status != StatusOpen || e.Severity != "Blocking" {
		t.Errorf("upgrade: %+v", e)
	}
	// A Nit for a known id is a downgrade too, not a count.
	l = NewLedger().Merge(SourceCodeRoast, 1, []Finding{lo}).Merge(SourceCodeRoast, 2, []Finding{roastIn("a.go:1", "c", "Nit")})
	if e := mustEntry(t, l, lo.ID); e.Status != StatusEscalated || l.Counts["Nit"] != 0 {
		t.Errorf("nit for known id: %+v counts %v", e, l.Counts)
	}
}

func TestParseDeferral(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		in     string
		class  DeferClass
		detail string
		ok     bool
	}{
		{"out-of-scope: not a goal", DeferOutOfScope, "not a goal", true},
		{"superseded: abc123def456", DeferSuperseded, "abc123def456", true},
		{"infeasible:  needs a time machine ", DeferInfeasible, "needs a time machine", true},
		{"out-of-scope:", "", "", false},
		{"out-of-scope", "", "", false},
		{"later", "", "", false},
		{"wontfix: nope", "", "", false},
		{"", "", "", false},
	} {
		class, detail, err := ParseDeferral(c.in)
		var ref *DeferRefusal
		if c.ok != (err == nil) || class != c.class || detail != c.detail || (!c.ok && !errors.As(err, &ref)) {
			t.Errorf("ParseDeferral(%q) = %q %q %v", c.in, class, detail, err)
		}
	}
}

func TestDeferTransition(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	e := mustEntry(t, NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}), f.ID)
	got, err := Defer(e, "infeasible: needs hardware")
	if err != nil || got.Status != StatusDeferred || got.Reason != "infeasible: needs hardware" || lastEvent(got) != EventDeferred {
		t.Errorf("defer: %+v %v", got, err)
	}
	bad, err := Defer(e, "someday")
	var ref *DeferRefusal
	if !errors.As(err, &ref) || ref.Narrows != "" || bad.Status != StatusOpen || len(bad.History) != len(e.History) {
		t.Errorf("refused defer: %+v %v", bad, err)
	}
	if _, err := Defer(got, "infeasible: x"); !errors.Is(err, ErrIllegalTransition) {
		t.Errorf("defer of deferred: %v", err)
	}
}

func TestDeferNamingBaselineRowEscalates(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	e := mustEntry(t, NewLedger().Merge(SourceDesignRoast, 1, []Finding{f}), f.ID)
	got, err := Defer(e, "out-of-scope: B3 is not needed")
	var ref *DeferRefusal
	if !errors.As(err, &ref) || ref.Narrows != "B3" {
		t.Fatalf("err %v", err)
	}
	if got.Status != StatusEscalated || got.Reason != "narrows baseline row B3" || got.ID != e.ID || got.Anchor != e.Anchor || got.Source != SourceDesignRoast {
		t.Errorf("narrowing defer: %+v", got)
	}
}

func TestNarrow(t *testing.T) {
	t.Parallel()
	// Matches a known entry (by key): that entry escalates, keeping id, anchor, source.
	f := roastIn("a.go:1", "c", "Should-fix")
	l := NewLedger().Merge(SourceAmendRoast, 1, []Finding{f})
	asRecorded(l, &f)
	got, err := Narrow(l, SourceAmendRoast, 2, f.Keys[0], "B3", NarrowingRow("B3", "row text", "Should-fix"))
	if err != nil || len(got.Entries) != 1 {
		t.Fatalf("matched: %v %+v", err, got.Entries)
	}
	if e := got.Entries[0]; e.ID != f.ID || e.Status != StatusEscalated || e.Reason != "narrows baseline row B3" {
		t.Errorf("matched entry %+v", e)
	}
	// Matches none: one new escalated entry anchored B3, of the producer's source.
	got, err = Narrow(NewLedger(), SourceCodeRoast, 4, "[Should-fix] nowhere", "B3", NarrowingRow("B3", "the row", "Should-fix"))
	if err != nil || len(got.Entries) != 1 {
		t.Fatalf("unmatched: %v %+v", err, got.Entries)
	}
	e := got.Entries[0]
	if e.Anchor != "B3" || e.Status != StatusEscalated || e.Source != SourceCodeRoast || e.Owner != OwnerCode || e.Text != "the row" || e.Reason != "narrows baseline row B3" {
		t.Errorf("unmatched entry %+v", e)
	}
	// A key two entries hold settles neither.
	g, h := roastIn("a.go:1", "one", "Should-fix"), roastIn("a.go:1", "two", "Should-fix")
	l = NewLedger().Merge(SourceCodeRoast, 1, []Finding{g, h})
	asRecorded(l, &g, &h)
	amb, _, r := l.Resolve(OwnerCode, g.Keys[0])
	if r != Ambiguous {
		t.Fatalf("ambiguous key resolved: %v", r)
	}
	for _, id := range []string{g.ID, h.ID} {
		if e := mustEntry(t, amb, id); lastEvent(e) != EventKeyAmbiguous || e.Status != StatusOpen {
			t.Errorf("holder %s: %+v", id, e)
		}
	}
	if _, e, r := l.Resolve(OwnerCode, g.ID); r != Resolved || e.ID != g.ID {
		t.Error("id lookup failed")
	}
	// A narrowing row on the ambiguous key escalates neither holder.
	nar, err := Narrow(l, SourceCodeRoast, 2, g.Keys[0], "B3", NarrowingRow("B3", "the row", "Should-fix"))
	if err != nil || len(nar.Entries) != 2 || mustEntry(t, nar, g.ID).Status != StatusOpen || mustEntry(t, nar, h.ID).Status != StatusOpen {
		t.Errorf("ambiguous narrowing: %v %+v", err, nar.Entries)
	}
}

func TestCapEscalate(t *testing.T) {
	t.Parallel()
	d, c := roastIn("a.go:1", "d", "Should-fix"), roastIn("b.go:1", "c", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{d}).Merge(SourceCodeRoast, 1, []Finding{c})
	ap, _ := Apply(mustEntry(t, l, c.ID), "b", "s")
	l = l.Update(ap)
	got := CapEscalate(l, OwnerDesign)
	if e := mustEntry(t, got, d.ID); e.Status != StatusEscalated || e.Reason != "cap reached" {
		t.Errorf("design entry %+v", e)
	}
	if mustEntry(t, got, c.ID).Status != StatusApplied || len(got.Entries) != 2 {
		t.Error("cap escalation touched another owner or dropped an entry")
	}
	l = NewLedger().Merge(SourceDesignRoast, 1, []Finding{d}).Merge(SourceCodeRoast, 1, []Finding{c})
	all := CapEscalate(l, OwnerAll)
	if len(all.Entries) != 2 || all.Entries[0].Status != StatusEscalated || all.Entries[1].Status != StatusEscalated {
		t.Errorf("all: %+v", all.Entries)
	}
	if l.Entries[0].Status != StatusOpen {
		t.Error("CapEscalate mutated its input")
	}
}

func TestKnownPredicate(t *testing.T) {
	t.Parallel()
	d, a, o := roastIn("a.go:1", "d", "Should-fix"), roastIn("b.go:1", "a", "Should-fix"), roastIn("c.go:1", "o", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{d, a, o})
	asRecorded(l, &d, &a, &o)
	de, _ := Defer(mustEntry(t, l, d.ID), "out-of-scope: non-goal")
	ap, _ := Apply(mustEntry(t, l, a.ID), "b", "s")
	l = l.Update(de).Update(ap)
	if !l.Known(d.ID) {
		t.Error("deferred entry is not known")
	}
	if l.Known(a.ID) || l.Known(o.ID) || l.Known("nosuchid") {
		t.Error("applied, open or absent id is known")
	}
}

func TestHandoff(t *testing.T) {
	t.Parallel()
	f := roastIn("spec §I2", "design should-fix", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	asRecorded(l, &f)
	if len(l.OpenSet(OwnerDesign)) != 1 || len(l.OpenSet(OwnerCode)) != 0 {
		t.Fatal("setup open sets")
	}
	h, err := Handoff(mustEntry(t, l, f.ID), "spw-9")
	if err != nil || h.Owner != OwnerCode || h.Bead != "spw-9" || h.Status != StatusOpen || lastEvent(h) != EventHandedOff {
		t.Fatalf("handoff: %+v %v", h, err)
	}
	l = l.Update(h)
	if len(l.OpenSet(OwnerDesign)) != 0 || len(l.OpenSet(OwnerCode)) != 1 || len(l.OpenSet(OwnerAll)) != 1 {
		t.Error("open sets after hand-off")
	}
	ap, err := Apply(mustEntry(t, l, f.ID), "spw-9", "sha")
	if err != nil || ap.Status != StatusApplied {
		t.Errorf("apply after hand-off: %+v %v", ap, err)
	}
	if _, err := Handoff(h, "again"); !errors.Is(err, ErrIllegalTransition) {
		t.Errorf("second hand-off: %v", err)
	}
	c := mustEntry(t, NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}), f.ID)
	if _, err := Handoff(c, "x"); !errors.Is(err, ErrIllegalTransition) {
		t.Errorf("hand-off of code entry: %v", err)
	}
}

func TestDecisionTransitions(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	e := mustEntry(t, NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}), f.ID)
	if _, err := KeepEntry(e, true); !errors.Is(err, ErrIllegalTransition) {
		t.Errorf("keep of open entry: %v", err)
	}
	esc, _ := Escalate(e, "cap reached")
	if !NeedsDecision(esc) {
		t.Error("fresh escalation needs no decision")
	}
	kept, err := KeepEntry(esc, true)
	if err != nil || !kept.Parked || kept.Status != StatusEscalated || lastEvent(kept) != EventKept {
		t.Fatalf("keep: %+v %v", kept, err)
	}
	if NeedsDecision(kept) {
		t.Error("kept entry still needs a decision")
	}
	if k2, _ := KeepEntry(esc, false); k2.Parked {
		t.Error("keep without parked set Parked")
	}
	again, _ := Escalate(kept, "contested by x: y")
	if !NeedsDecision(again) || !again.Parked {
		t.Errorf("re-escalation: needs=%v parked=%v", NeedsDecision(again), again.Parked)
	}
	acc, err := Accept(esc, "ship it")
	if err != nil || acc.Status != StatusDeferred || acc.Reason != "out-of-scope: human accepted ship it" {
		t.Errorf("accept: %+v %v", acc, err)
	}
	if _, err := Accept(esc, "  "); err == nil {
		t.Error("accept with empty reason succeeded")
	}
	// Defer is valid from escalated.
	if d, err := Defer(kept, "superseded: abc"); err != nil || d.Status != StatusDeferred {
		t.Errorf("defer from escalated: %+v %v", d, err)
	}
	if NeedsDecision(e) {
		t.Error("open entry needs a decision")
	}
}

func TestOpenFindingsAndRendering(t *testing.T) {
	t.Parallel()
	b := roastIn("a.go:1", "blocking one", "Blocking")
	s := roastIn("b.go:1", "should one", "Should-fix")
	x := roastIn("c.go:1", "deferred one", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{b, s, x, roastIn("n.go:1", "nit", "Nit")})
	asRecorded(l, &b, &s, &x)
	d, _ := Defer(mustEntry(t, l, x.ID), "out-of-scope: non-goal")
	esc, _ := Escalate(mustEntry(t, l, s.ID), "cap reached")
	esc, _ = KeepEntry(esc, true)
	l = l.Update(d).Update(esc)

	want := []string{b.ID + " [Blocking] a.go:1", s.ID + " [Should-fix] b.go:1"}
	if got := l.OpenFindings(); fmt.Sprint(got) != fmt.Sprint(want) {
		t.Errorf("OpenFindings = %q, want %q", got, want)
	}
	if got := RenderOpenIssues(l); len(got) != 2 || !strings.Contains(got[1], "(escalated: cap reached)") || strings.Contains(got[0], "escalated") {
		t.Errorf("RenderOpenIssues = %q", got)
	}
	if got := RenderNeedsDecision(l); len(got) != 1 || !strings.HasPrefix(got[0], s.ID) {
		t.Errorf("RenderNeedsDecision = %q", got)
	}
	if got := RenderDeferred(l); len(got) != 1 || !strings.HasSuffix(got[0], "deferred: out-of-scope: non-goal") {
		t.Errorf("RenderDeferred = %q", got)
	}
	// Applied and deferred entries leave the open findings.
	ap, _ := Apply(mustEntry(t, l, b.ID), "x", "y")
	if got := l.Update(ap).OpenFindings(); len(got) != 1 {
		t.Errorf("after apply: %q", got)
	}
}

func TestParseAndRender(t *testing.T) {
	t.Parallel()
	for _, in := range []string{"", "  \n"} {
		l, err := Parse(in)
		if err != nil || len(l.Entries) != 0 || l.Counts == nil || l.Version != ledgerVersion {
			t.Errorf("Parse(%q) = %+v, %v", in, l, err)
		}
	}
	for _, bad := range []string{
		"{not json", `{"version":1,"entries":[`, `[]`, `{"version":3,"entries":[]}`, `{"version":1,"entries":[]}`, `{"entries":[]}`,
		`{"version":2,"entries":[{"id":"a","source":"x","owner":"code","status":"open"}]}`,
		`{"version":2,"entries":[{"id":"a","source":"code-roast","owner":"code","status":"weird"}]}`,
		`{"version":2,"entries":[{"id":"a","source":"code-roast","owner":"","status":"open"}]}`,
		`{"version":2,"entries":[{"id":"a","source":"code-roast","owner":"code","status":"open","history":[{"event":"bogus","source":"code-roast"}]}]}`,
	} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) succeeded", bad)
		}
	}
	f := roastIn("a.go:1", "c", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 3, []Finding{f, roastIn("n.go:1", "n", "Nit")})
	back, err := Parse(l.Render())
	if err != nil || back.Render() != l.Render() || back.Counts["Nit"] != 1 || mustEntry(t, back, f.ID).History[0].Round != 3 {
		t.Errorf("round trip: %v\n%s\n%s", err, l.Render(), back.Render())
	}
	if s := NewLedger().Render(); !strings.Contains(s, `"entries": []`) {
		t.Errorf("empty ledger renders entries as %s", s)
	}
}

// ------------------------------------------------------------------ I/O pair

// runWrite runs the ledger write effect's script on a records dir, as the
// engine runs the effect; runRead runs the observation's script.
func runWrite(t *testing.T, dir string, l Ledger) {
	t.Helper()
	cmd := exec.Command("bash", "-c", scopePresentScript, "coverage-file", filepath.Join(dir, FindingsPath))
	cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte(l.Render())))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("write: %v\n%s", err, out)
	}
}

func runRead(t *testing.T, dir string) Ledger {
	t.Helper()
	out, err := exec.Command("bash", "-c", receiptReadScript, "findings", filepath.Join(dir, FindingsPath)).Output()
	if err != nil {
		t.Fatalf("observation of %s failed: %v", dir, err)
	}
	l, err := Parse(string(out))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

func TestLedgerIOMissingFileIsEmpty(t *testing.T) {
	t.Parallel()
	l := runRead(t, t.TempDir())
	if len(l.Entries) != 0 {
		t.Errorf("missing file read as %+v", l)
	}
	if got := inRecords(FindingsPath); got != wf.PathTemplate("{records}/findings.json") {
		t.Errorf("path %q", got)
	}
}

func TestLedgerIOSiblingDisputesInOneRoundEndWritePersist(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	runWrite(t, dir, NewLedger().Merge(SourceCodeRoast, 1, []Finding{roastIn("a.go:1", "earlier", "Should-fix")}))
	// RoundEnd observes the file, merges both tasks' disputes into one value, writes once.
	l := runRead(t, dir).Merge(SourceTaskFix, 2, []Finding{
		DisputeInput("t1.go:1", "task one disputes", "Should-fix"),
		DisputeInput("t2.go:2", "task two disputes", "Should-fix"),
	})
	runWrite(t, dir, l)
	got := runRead(t, dir)
	if len(got.Entries) != 3 {
		t.Fatalf("persisted %d entries: %s", len(got.Entries), got.Render())
	}
	for _, id := range []string{DisputeID("t1.go:1", "task one disputes"), DisputeID("t2.go:2", "task two disputes")} {
		if mustEntry(t, got, id).Source != SourceTaskFix {
			t.Errorf("dispute %s lost", id)
		}
	}
}

func TestLedgerIOTwoDecisionWritesInOneRoundPersistAndKeysDiffer(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	a, b := roastIn("a.go:1", "one", "Should-fix"), roastIn("b.go:1", "two", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{a, b})
	asRecorded(l, &a, &b)
	l = CapEscalate(l, OwnerAll)
	runWrite(t, dir, l)

	keyOf := func(e wf.Effect) string {
		x, ok := e.(wf.ExternalEffect)
		if !ok {
			t.Fatalf("effect is %T", e)
		}
		return fmt.Sprint(x.Key)
	}
	// Two FindingDecision writes in round 5: one per entry, then a re-asked line.
	l1 := runRead(t, dir)
	ka, _ := KeepEntry(mustEntry(t, l1, a.ID), true)
	l1 = l1.Update(ka)
	k1 := keyOf(ledgerWriteEffect(ledgerWriteKey("finding-decision", "5", a.ID, "1"), l1))
	runWrite(t, dir, l1)
	l2 := runRead(t, dir)
	db, _ := Defer(mustEntry(t, l2, b.ID), "out-of-scope: non-goal")
	l2 = l2.Update(db)
	k2 := keyOf(ledgerWriteEffect(ledgerWriteKey("finding-decision", "5", b.ID, "2"), l2))
	k3 := keyOf(ledgerWriteEffect(ledgerWriteKey("finding-decision", "5", b.ID, "3"), l2))
	runWrite(t, dir, l2)

	if k1 == k2 || k2 == k3 || k1 == k3 {
		t.Errorf("keys collide: %q %q %q", k1, k2, k3)
	}
	if k1 != "ledger/finding-decision/5/"+a.ID+"/1" {
		t.Errorf("key scheme %q", k1)
	}
	got := runRead(t, dir)
	if !mustEntry(t, got, a.ID).Parked || mustEntry(t, got, b.ID).Status != StatusDeferred {
		t.Errorf("a decision write was lost: %s", got.Render())
	}
	// The writer and round alone distinguish a roast exit from a RoundEnd write.
	if keyOf(ledgerWriteEffect(ledgerWriteKey("round-end", "5"), l2)) == keyOf(ledgerWriteEffect(ledgerWriteKey("round-end", "6"), l2)) {
		t.Error("RoundEnd writes of two rounds share a key")
	}
}

func kindsOf(e LedgerEntry) string {
	var k []string
	for _, ev := range e.History {
		k = append(k, string(ev.Event))
	}
	return strings.Join(k, " ")
}

func TestSeqOrdersEventsAndRoundMarks(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	asRecorded(l, &f)
	l = l.Attempt("code-roast", []string{f.ID})
	l = l.Merge(SourceCodeRoast, 2, nil) // a round that confirms nothing still marks
	e := mustEntry(t, l, f.ID)
	if len(l.Rounds) != 2 || !reflect.DeepEqual(l.Rounds[0], RoundMark{Seq: 2, Source: SourceCodeRoast, Round: 1}) || l.Rounds[1].Seq != 4 {
		t.Fatalf("rounds %+v", l.Rounds)
	}
	if e.History[0].Seq != 1 || e.History[1].Seq != 3 || e.History[1].Site != "code-roast" || l.Seq != 4 {
		t.Errorf("seqs %+v (ledger seq %d)", e.History, l.Seq)
	}
	back, err := Parse(l.Render())
	if err != nil || back.Render() != l.Render() {
		t.Errorf("round trip: %v", err)
	}
	if _, err := Parse(`{"version":2,"entries":[],"rounds":[{"seq":1,"source":"nope","round":1}]}`); err == nil {
		t.Error("a round mark with an unknown source parsed")
	}
}

func TestClaimAndAttemptAreHistoryOnly(t *testing.T) {
	t.Parallel()
	d, c := roastIn("§ Goal", "d", "Should-fix"), roastIn("a.go:1", "c", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{d}).Merge(SourceCodeRoast, 1, []Finding{c})
	l = l.Claim([]string{d.ID, c.ID, "nope"}) // a code entry and an unknown id are ignored
	if got := kindsOf(mustEntry(t, l, d.ID)); got != "merged claimed" {
		t.Errorf("design claim %q", got)
	}
	if got := kindsOf(mustEntry(t, l, c.ID)); got != "merged" {
		t.Errorf("claim on a code entry %q", got)
	}
	l = l.Attempt("code-roast", []string{c.ID}).Attempt("code-roast", []string{c.ID}).Attempt("final-review", []string{c.ID})
	e := mustEntry(t, l, c.ID)
	if e.Status != StatusOpen || Attempts(e, "code-roast") != 2 || Attempts(e, "final-review") != 1 || Attempts(e, "design") != 0 {
		t.Errorf("attempts %+v", e.History)
	}
}

func TestSettlement(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	landed := func(LedgerEntry) (string, string, bool) { return "spw-9", "tip1", true }
	notLanded := func(LedgerEntry) (string, string, bool) { return "", "", false }
	base := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	asRecorded(base, &f)
	claimed := base.Attempt("code-roast", []string{f.ID})
	judged := claimed.Merge(SourceCodeRoast, 2, nil)

	got := mustEntry(t, judged.Settle(OwnerCode, landed), f.ID)
	if got.Status != StatusApplied || got.Bead != "spw-9" || got.FixSHA != "tip1" {
		t.Errorf("all three hold: %+v", got)
	}
	// Each condition missing alone leaves it open.
	cases := map[string]struct {
		l    Ledger
		land Landing
	}{
		"no landed change":       {judged, notLanded},
		"no later judging round": {claimed, landed},
		"no claim":               {base.Merge(SourceCodeRoast, 2, nil), landed},
		"re-confirmed after":     {claimed.Merge(SourceCodeRoast, 2, []Finding{f}), landed},
		"only a design round":    {claimed.Merge(SourceDesignRoast, 2, nil), landed},
		"only a task-fix merge":  {claimed.Merge(SourceTaskFix, 2, nil), landed},
	}
	for name, c := range cases {
		if e := mustEntry(t, c.l.Settle(OwnerCode, c.land), f.ID); e.Status != StatusOpen {
			t.Errorf("%s: %+v", name, e)
		}
	}
	// A design claim settles on a later design or amend round.
	d := roastIn("§ Goal", "d", "Should-fix")
	dl := NewLedger().Merge(SourceDesignRoast, 1, []Finding{d}).Claim([]string{d.ID}).Merge(SourceAmendRoast, 1, nil)
	if e := mustEntry(t, dl.Settle(OwnerDesign, landed), d.ID); e.Status != StatusApplied {
		t.Errorf("design settlement: %+v", e)
	}
	// The owner filter: a code visit leaves design entries alone.
	if e := mustEntry(t, dl.Settle(OwnerCode, landed), d.ID); e.Status != StatusOpen {
		t.Errorf("code visit settled a design entry: %+v", e)
	}
	// A handed-off design entry settles on a code round once its bead lands.
	ho, _ := Handoff(mustEntry(t, NewLedger().Merge(SourceDesignRoast, 1, []Finding{d}), d.ID), "spw-3")
	hl := NewLedger().Merge(SourceDesignRoast, 1, []Finding{d}).Update(ho).Merge(SourceCodeRoast, 1, nil)
	if e := mustEntry(t, hl.Settle(OwnerAll, landed), d.ID); e.Status != StatusApplied {
		t.Errorf("handed-off settlement: %+v", e)
	}
}

func TestAppliedReconfirmedLowerIsReopenedThenContested(t *testing.T) {
	t.Parallel()
	hi, lo := roastIn("a.go:1", "c", "Blocking"), roastIn("a.go:1", "c", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{hi})
	asRecorded(l, &hi)
	ap, _ := Apply(mustEntry(t, l, hi.ID), "b", "s")
	l = l.Update(ap).Merge(SourceFinalReview, 1, []Finding{lo})
	e := mustEntry(t, l, hi.ID)
	if e.Status != StatusEscalated || e.Severity != "Blocking" || !strings.HasPrefix(e.Reason, "contested by final-review") {
		t.Errorf("entry %+v", e)
	}
	if got := kindsOf(e); got != "merged applied merged reopened escalated" {
		t.Errorf("history %q", got)
	}
}

func TestWorkSet(t *testing.T) {
	t.Parallel()
	a, b, c, d := roastIn("a.go:1", "a", "Should-fix"), roastIn("b.go:1", "b", "Blocking"), roastIn("c.go:1", "c", "Should-fix"), roastIn("§ Goal", "d", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{a, b, c}).Merge(SourceDesignRoast, 1, []Finding{d})
	asRecorded(l, &a, &b, &c, &d)
	l = l.Attempt("code-roast", []string{b.ID}).Attempt("code-roast", []string{b.ID})
	ce, _ := Escalate(mustEntry(t, l, c.ID), "disputed by fixer")
	l = l.Update(ce)

	out, w := l.WorkSet(OwnerCode, "code-roast", 2)
	if len(w.RouteBack) != 1 || w.RouteBack[0].ID != a.ID {
		t.Errorf("route-back %+v", w.RouteBack)
	}
	ids := map[string]bool{}
	for _, e := range w.Decide {
		ids[e.ID] = true
	}
	if len(w.Decide) != 2 || !ids[b.ID] || !ids[c.ID] {
		t.Errorf("decide %+v", w.Decide)
	}
	if e := mustEntry(t, out, b.ID); e.Status != StatusEscalated || e.Reason != "cap reached" {
		t.Errorf("at budget: %+v", e)
	}
	if mustEntry(t, out, d.ID).Status != StatusOpen {
		t.Error("a code visit touched a design entry")
	}
	// A kept escalation needs no decision; budget 0 escalates every open entry.
	kept, _ := KeepEntry(mustEntry(t, out, c.ID), true)
	out2, w2 := out.Update(kept).WorkSet(OwnerAll, "finish", 0)
	if len(w2.RouteBack) != 0 || len(w2.Decide) != 3 { // a, d (cap reached) and b (still undecided)
		t.Errorf("finish work set %+v", w2)
	}
	for _, id := range []string{a.ID, d.ID} {
		if mustEntry(t, out2, id).Reason != "cap reached" {
			t.Errorf("finish left %s unescalated", id)
		}
	}
}

func TestWorkItemsCarryText(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Goal; B2", "the goal\nomits the rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	asRecorded(l, &f)
	got := WorkItems(l.OpenSet(OwnerDesign))
	want := f.ID + " [Should-fix] B2\n  the goal\n  omits the rollback\n"
	if got != want {
		t.Errorf("work items:\n%q\nwant\n%q", got, want)
	}
}

// Spec I2 Claims: a design entry is claimed only by a fixer's claimed event. A
// route-back attempt the exit recorded is no claim, so a later design round
// that happens not to re-find it leaves it open.
func TestDesignAttemptIsNoClaim(t *testing.T) {
	t.Parallel()
	d := roastIn("§ Goal", "d", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{d}).Attempt("design", []string{d.ID}).Merge(SourceDesignRoast, 2, nil)
	landed := func(LedgerEntry) (string, string, bool) { return "", "head", true }
	if e := mustEntry(t, l.Settle(OwnerAll, landed), d.ID); e.Status != StatusOpen {
		t.Errorf("an unclaimed design entry settled: %+v", e)
	}
	if e := mustEntry(t, l.Claim([]string{d.ID}).Merge(SourceDesignRoast, 3, nil).Settle(OwnerDesign, landed), d.ID); e.Status != StatusApplied {
		t.Errorf("a claimed design entry did not settle: %+v", e)
	}
}

func TestDeferByHumanNamingARowDefers(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	e := mustEntry(t, CapEscalate(NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}), OwnerCode), f.ID)
	got, err := DeferByHuman(e, "superseded: see B2")
	if err != nil || got.Status != StatusDeferred || got.Reason != "superseded: see B2" {
		t.Errorf("%+v %v", got, err)
	}
	if _, err := DeferByHuman(e, "later"); err == nil {
		t.Error("an unclassed human deferral was accepted")
	}
}

// spw-1b4.33: a mark that left the claimed entry unjudged is no judging round
// for it; a later mark that judged it settles it.
func TestSettlementNeedsAJudgingMark(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "c", "Should-fix")
	landed := func(LedgerEntry) (string, string, bool) { return "spw-1", "tip", true }
	claimed := codeEntryLedger(f).Attempt("code-roast", []string{f.ID})
	unjudged := claimed.Merge(SourceCodeRoast, 2, nil).WithUnjudged([]string{f.ID})
	if e := mustEntry(t, unjudged.Settle(OwnerCode, landed), f.ID); e.Status != StatusOpen {
		t.Errorf("settled on a round that left it unjudged: %+v", e)
	}
	judged := unjudged.Merge(SourceCodeRoast, 3, nil)
	if e := mustEntry(t, judged.Settle(OwnerCode, landed), f.ID); e.Status != StatusApplied {
		t.Errorf("not settled after a judging round: %+v", e)
	}
	back, err := Parse(unjudged.Render())
	if err != nil || !reflect.DeepEqual(back.Rounds[1].Unjudged, []string{unjudged.canon(f.ID)}) {
		t.Errorf("unjudged ids did not round-trip: %v %+v", err, back.Rounds)
	}
}

// spw-1b4.34: the site's route-back visits bound the loop independently of
// entry ids: a finding whose id drifts every pass is escalated once the
// visits reach the budget.
func TestRouteBackVisitsBoundTheSite(t *testing.T) {
	t.Parallel()
	l := NewLedger()
	for pass := 1; pass <= 3; pass++ {
		f := roastIn("a.go:"+fmt.Sprint(pass), "the same finding", "Should-fix") // the line drifted: a new id
		l = l.Merge(SourceCodeRoast, pass, []Finding{f})
		next, w := l.WorkSet(OwnerCode, "code-roast", 2)
		if pass <= 2 {
			// Every earlier id is still open (never confirmed again, never fixed).
			if len(w.RouteBack) != pass || len(w.Decide) != 0 {
				t.Fatalf("pass %d: work %+v", pass, w)
			}
			var ids []string
			for _, e := range w.RouteBack {
				ids = append(ids, e.ID)
			}
			l = next.RouteBack("code-roast", ids)
			continue
		}
		if len(w.RouteBack) != 0 || len(w.Decide) != 3 || next.RouteBacks["code-roast"] != 2 {
			t.Errorf("pass 3: work %+v, visits %d, want every entry escalated", w, next.RouteBacks["code-roast"])
		}
	}
	// FixLoop's own-round attempts count per entry, never as visits.
	f := roastIn("b.go:1", "x", "Should-fix")
	own := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Attempt("code-roast", []string{f.ID})
	if own.RouteBacks["code-roast"] != 0 {
		t.Errorf("an own-round attempt counted a visit")
	}
}

// A fix loop whose depth schedule is spent escalates its owner's open
// entries with the cause naming the round; a set of only such escalations is
// kept without a gate (spentOnly), and any other escalation in it brings the
// set to FindingDecision. Other owners' and settled entries are left.
func TestEscalateSpent(t *testing.T) {
	t.Parallel()
	d, c, a := roastIn("a.go:1", "d", "Blocking"), roastIn("b.go:1", "c", "Should-fix"), roastIn("e.go:1", "a", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{d, a}).Merge(SourceCodeRoast, 1, []Finding{c})
	ap, _ := Apply(mustEntry(t, l, a.ID), "b", "s")
	l = l.Update(ap)
	got := EscalateSpent(l, OwnerDesign, 6)
	e := mustEntry(t, got, d.ID)
	if e.Status != StatusEscalated || e.Reason != "fix budget spent (round 6)" || !NeedsDecision(e) {
		t.Errorf("design entry %+v", e)
	}
	if mustEntry(t, got, c.ID).Status != StatusOpen || mustEntry(t, got, a.ID).Status != StatusApplied {
		t.Error("escalation touched another owner's or a settled entry")
	}
	_, w := got.WorkSet(OwnerDesign, "design", 0)
	if len(w.Decide) != 1 || !spentOnly(w.Decide) {
		t.Errorf("decide set %+v is not spent-only", w.Decide)
	}
	other, _ := Escalate(mustEntry(t, got, c.ID), "needs a decision: the cache key")
	if spentOnly(append(w.Decide, other)) || spentOnly(nil) {
		t.Error("a real escalation, or no escalation, reads as spent-only")
	}
	if l.Entries[0].Status != StatusOpen {
		t.Error("EscalateSpent mutated its input")
	}
}
