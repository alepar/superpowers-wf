package superauto

import (
	"encoding/json"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"slices"
	"strings"
	"testing"
)

func greenFacts() ReadinessFacts {
	return ReadinessFacts{
		SuiteGreen: SuiteGreen{Pass: true, After: "t1", Current: "t1"},
		Collection: Collection{Complete: true},
	}
}

func blocking(title string) ReviewFinding {
	return ReviewFinding{Severity: SeverityBlocking, Path: repoPath("a.go"), Title: title, Detail: "d"}
}

func wantReasons(t *testing.T, got FinalReview, n int, sub string) {
	t.Helper()
	if len(got.ReadyReasons) != n || got.Ready == (n > 0) {
		t.Fatalf("ready=%v reasons=%q, want %d reasons", got.Ready, got.ReadyReasons, n)
	}
	if n > 0 && !strings.Contains(strings.Join(got.ReadyReasons, "|"), sub) {
		t.Fatalf("reasons %q lack %q", got.ReadyReasons, sub)
	}
}

func TestReadinessAllGatesHold(t *testing.T) {
	t.Parallel()
	got := Readiness(FinalReview{Findings: []ReviewFinding{{Severity: SeverityNit, Path: repoPath("a"), Title: "t", Detail: "d"}}}, greenFacts())
	wantReasons(t, got, 0, "")
}

func TestReadinessIgnoresAcceptanceAndNotChecked(t *testing.T) {
	t.Parallel()
	r := FinalReview{
		Ready:      false,
		Acceptance: ReviewAcceptance{State: AcceptancePending},
		Checks:     []ReviewCheck{{Name: "live", Result: "not checked: no network"}, {Name: "x", Result: "fail"}},
	}
	f := greenFacts()
	f.FinishFollows = true
	wantReasons(t, Readiness(r, f), 0, "")
}

func TestReadinessSuiteGate(t *testing.T) {
	t.Parallel()
	f := greenFacts()
	f.SuiteGreen.Pass = false
	wantReasons(t, Readiness(FinalReview{}, f), 1, "suite is not green")
	f = greenFacts()
	f.SuiteGreen.After = "old"
	wantReasons(t, Readiness(FinalReview{}, f), 1, "not at the current tree")
	f = greenFacts()
	f.SuiteGreen = SuiteGreen{Pass: true}
	wantReasons(t, Readiness(FinalReview{}, f), 1, "not at the current tree")
}

func TestReadinessCollectionNamesEachMissingCluster(t *testing.T) {
	t.Parallel()
	f := greenFacts()
	f.Collection = Collection{Complete: false, Missing: []string{"c1", "c2"}}
	got := Readiness(FinalReview{}, f)
	wantReasons(t, got, 2, "cluster c1")
	if !strings.Contains(got.ReadyReasons[1], "c2") {
		t.Fatalf("reasons %q", got.ReadyReasons)
	}
	f.Collection = Collection{}
	wantReasons(t, Readiness(FinalReview{}, f), 1, "collection incomplete")
}

func TestReadinessScopeGateUnmet(t *testing.T) {
	t.Parallel()
	f := greenFacts()
	f.ScopeGates = []ScopeGate{{Name: "g", Met: true}, {Name: "h", Met: false, Reason: "because"}}
	wantReasons(t, Readiness(FinalReview{}, f), 1, "scope gate h unmet: because")
}

func TestReadinessFindingsGate(t *testing.T) {
	t.Parallel()
	still := blocking("still open")
	key := FindingKey(still.Path, still.Title)
	f := greenFacts()
	// absent from the post-fix review: resolved
	wantReasons(t, Readiness(FinalReview{}, f), 0, "")
	// present, no deferral entry: a reason (Should-fix too)
	sf := ReviewFinding{Severity: SeverityShouldFix, Path: repoPath("b.go"), Title: "other", Detail: "d"}
	wantReasons(t, Readiness(FinalReview{Findings: []ReviewFinding{still, sf}}, f), 2, "unresolved")
	// present with a deferral entry holding an issue: deferred
	f.Deferrals = []FindingDeferral{{Key: key, Issue: "spw-9"}}
	wantReasons(t, Readiness(FinalReview{Findings: []ReviewFinding{still}}, f), 0, "")
	// a deferral without an issue id does not count
	f.Deferrals = []FindingDeferral{{Key: key}}
	wantReasons(t, Readiness(FinalReview{Findings: []ReviewFinding{still}}, f), 1, "unresolved")
	// a deferral for another key does not count
	f.Deferrals = []FindingDeferral{{Key: "zzz", Issue: "spw-9"}}
	wantReasons(t, Readiness(FinalReview{Findings: []ReviewFinding{still}}, f), 1, "unresolved")
}

func TestReadinessSetsAcceptanceInGo(t *testing.T) {
	t.Parallel()
	agent := FinalReview{Acceptance: ReviewAcceptance{State: "bogus"}}
	f := greenFacts()
	f.FinishFollows = true
	if got := Readiness(agent, f).Acceptance; got.State != AcceptancePending || got.Reason == "" {
		t.Fatalf("acceptance %+v", got)
	}
	f.FinishFollows = false
	if got := Readiness(agent, f).Acceptance; got.State != AcceptanceNA || got.Reason == "" {
		t.Fatalf("acceptance %+v", got)
	}
}

func TestScopeGateFrom(t *testing.T) {
	t.Parallel()
	ka, kb := "[Blocking] a.go:1", "[Should-fix] b.go:2"
	roast := LatestRoast{Readable: true, Keys: []string{ka, kb}}
	// punch-listed keys never block, even while the latest roast confirms them
	rounds := []ScopeRound{{Round: 1, Dispositions: []ScopeDisposition{{ka, "punch-list"}, {kb, "punch-list"}}}}
	if g := ScopeGateFrom(rounds, roast); !g.Met {
		t.Fatalf("punch-listed blocked: %+v", g)
	}
	// an in-scope key the latest roast still confirms does
	rounds = []ScopeRound{{Round: 1, Dispositions: []ScopeDisposition{{ka, "in-scope"}, {kb, "punch-list"}}}}
	if g := ScopeGateFrom(rounds, roast); g.Met || !strings.Contains(g.Reason, ka) || strings.Contains(g.Reason, kb) {
		t.Fatalf("still-confirmed key: %+v", g)
	}
	// an in-scope key the latest roast no longer confirms is resolved
	if g := ScopeGateFrom(rounds, LatestRoast{Readable: true, Keys: []string{kb}}); !g.Met {
		t.Fatalf("no-longer-confirmed key blocked: %+v", g)
	}
	if g := ScopeGateFrom(rounds, LatestRoast{Readable: true}); !g.Met {
		t.Fatalf("clean latest roast blocked: %+v", g)
	}
	// an unreadable latest roast cannot clear an in-scope key
	if g := ScopeGateFrom(rounds, LatestRoast{}); g.Met || !strings.Contains(g.Reason, "unreadable") {
		t.Fatalf("unreadable roast: %+v", g)
	}
	// a degraded latest roast fails closed even with nothing open: with no
	// in-scope key, and with no scope round at all; a missing roast does not
	degraded := LatestRoast{Cause: "degraded: reporter failed"}
	for _, rs := range [][]ScopeRound{nil, {{Round: 1, Dispositions: []ScopeDisposition{{kb, "punch-list"}}}}} {
		if g := ScopeGateFrom(rs, degraded); g.Met || !strings.Contains(g.Reason, "degraded") {
			t.Fatalf("degraded roast over %v: %+v", rs, g)
		}
	}
	if g := ScopeGateFrom(nil, LatestRoast{}); !g.Met {
		t.Fatalf("no roast and no scope rounds blocked: %+v", g)
	}
	// only the latest disposition round is read, whatever the slice order
	rounds = []ScopeRound{
		{Round: 2, Dispositions: []ScopeDisposition{{ka, "punch-list"}}},
		{Round: 1, Dispositions: []ScopeDisposition{{ka, "in-scope"}}},
	}
	if g := ScopeGateFrom(rounds, roast); !g.Met {
		t.Fatalf("stale round read: %+v", g)
	}
	rounds = slices.Clone(rounds)
	rounds[0].Round = 0
	if g := ScopeGateFrom(rounds, roast); g.Met {
		t.Fatalf("latest in-scope round ignored: %+v", g)
	}
}

func validReview() FinalReviewSubmission {
	return FinalReviewSubmission{
		Checks:   []ReviewCheck{{Name: "a", Result: "pass"}, {Name: "b", Result: "fail"}, {Name: "c", Result: "not checked: no network"}},
		Findings: []ReviewFinding{blocking("t")},
	}
}

func TestCheckFinalReview(t *testing.T) {
	t.Parallel()
	if err := CheckFinalReview(validReview()); err != nil {
		t.Fatal(err)
	}
	cases := map[string]func(*FinalReviewSubmission){
		"nil checks":        func(r *FinalReviewSubmission) { r.Checks = nil },
		"nil findings":      func(r *FinalReviewSubmission) { r.Findings = nil },
		"unnamed check":     func(r *FinalReviewSubmission) { r.Checks[0].Name = " " },
		"bad result":        func(r *FinalReviewSubmission) { r.Checks[0].Result = "passed" },
		"empty not checked": func(r *FinalReviewSubmission) { r.Checks[0].Result = "not checked: " },
		"bare not checked":  func(r *FinalReviewSubmission) { r.Checks[0].Result = "not checked" },
		"bad severity":      func(r *FinalReviewSubmission) { r.Findings[0].Severity = "Major" },
		"missing path":      func(r *FinalReviewSubmission) { r.Findings[0].Path = form.Of[form.RepoPath]{} },
		"missing title":     func(r *FinalReviewSubmission) { r.Findings[0].Title = "" },
		"missing detail":    func(r *FinalReviewSubmission) { r.Findings[0].Detail = "" },
	}
	for name, mut := range cases {
		r := validReview()
		mut(&r)
		if err := CheckFinalReview(r); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
}

// Go's JSON decoding ignores unknown keys, so a misspelled "findings" key leaves
// the slice nil. Check must refuse that and accept an explicit [].
func TestCheckFinalReviewFindingsPresence(t *testing.T) {
	t.Parallel()
	var misspelled FinalReviewSubmission
	if err := json.Unmarshal([]byte(`{"checks":[],"finding":[{"severity":"Blocking","path":"p","title":"t","detail":"d"}],"notes":""}`), &misspelled); err != nil {
		t.Fatal(err)
	}
	if err := CheckFinalReview(misspelled); err == nil || !strings.Contains(err.Error(), "findings is required") {
		t.Fatalf("misspelled findings key: err %v", err)
	}
	var explicit FinalReviewSubmission
	if err := json.Unmarshal([]byte(`{"checks":[],"findings":[],"notes":""}`), &explicit); err != nil {
		t.Fatal(err)
	}
	if err := CheckFinalReview(explicit); err != nil {
		t.Fatalf("explicit empty findings refused: %v", err)
	}
}

func TestFinalReviewSubmissionBuildsReview(t *testing.T) {
	t.Parallel()
	s := validReview()
	s.Notes = "n"
	r := s.Review()
	if r.Ready || r.ReadyReasons != nil || r.Acceptance != (ReviewAcceptance{}) {
		t.Fatalf("Go-owned fields set before Readiness: %+v", r)
	}
	if len(r.Checks) != 3 || len(r.Findings) != 1 || r.Notes != "n" {
		t.Fatalf("submission fields lost: %+v", r)
	}
}

// cleanReview is a FinalReview as an agent returns it: no findings, one passing check.
func cleanReview() FinalReview {
	return FinalReview{Checks: []ReviewCheck{{Name: "suite", Result: "pass"}}, Findings: []ReviewFinding{}}
}
