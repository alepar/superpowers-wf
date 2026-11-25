package superauto

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestTargetedReceiptSettlesWithoutLaterRound(t *testing.T) {
	t.Parallel()
	for _, severity := range []string{"Should-fix", "Blocking"} {
		t.Run(severity, func(t *testing.T) {
			finding := roastIn("a.go:1", "earlier defect", severity)
			ledger := NewLedger().Merge(SourceCodeRoast, 2, []Finding{finding}).Attempt("code-roast", []string{finding.ID})
			ledger = ledger.RequireFixVerification([]string{finding.ID})
			pinned, key, ok := ledger.BindFixVerification(finding.ID, "fixed-tip")
			if !ok {
				t.Fatal("landed fix did not bind to its claim and attempt")
			}
			pinned, replayed, ok := pinned.BindFixVerification(finding.ID, "advanced-tip")
			if !ok || replayed != key {
				t.Fatalf("replay changed the frozen verification key: %+v to %+v", key, replayed)
			}
			ledger = pinned.RecordFixVerification([]FixVerificationReceipt{
				{FixVerificationKey: key, Disposition: FixVerified, Evidence: "reviewed the named fix"},
			})
			ledger, err := Parse(ledger.Render())
			if err != nil {
				t.Fatal(err)
			}
			landing := func(LedgerEntry) (string, string, bool) { return "fix-bead", "advanced-tip", true }
			got := mustEntry(t, ledger.Settle(OwnerCode, landing), finding.ID)
			if got.Status != StatusApplied || got.FixSHA != "fixed-tip" {
				t.Fatalf("matching receipt after zero post-claim rounds should settle at the fixed tip, got %s at %q", got.Status, got.FixSHA)
			}
		})
	}
}

func TestTargetedReceiptCannotBeReplacedByCleanRound(t *testing.T) {
	t.Parallel()
	for _, badField := range []string{"missing", "id", "claimSeq", "attemptSeq", "tip", "disposition"} {
		t.Run(badField, func(t *testing.T) {
			blocking := roastIn("a.go:1", "earlier blocker", "Blocking")
			qualifying := roastIn("b.go:2", "independent cycle change", "Blocking")
			ledger := NewLedger().Merge(SourceCodeRoast, 2, []Finding{blocking, qualifying}).
				Attempt("code-roast", []string{blocking.ID, qualifying.ID})
			claim := claimSeq(mustEntry(t, ledger, blocking.ID))
			key := map[string]any{"id": blocking.ID, "claimSeq": claim, "attemptSeq": claim, "tip": "fixed-tip"}
			receipt := map[string]any{"id": blocking.ID, "claimSeq": claim, "attemptSeq": claim,
				"tip": "fixed-tip", "disposition": "verified", "evidence": "reviewed the named fix"}
			switch badField {
			case "missing":
				receipt = nil
			case "id":
				receipt[badField] = qualifying.ID
			case "claimSeq", "attemptSeq":
				receipt[badField] = claim + 1
			case "tip":
				receipt[badField] = "other-tip"
			case "disposition":
				receipt[badField] = "unverified"
			}
			ledger = ledgerWithVerification(t, ledger, key, receipt)
			landing := func(LedgerEntry) (string, string, bool) { return "fix-bead", "fixed-tip", true }
			midLoop := ledger.Settle(OwnerCode, landing)
			if got := mustEntry(t, midLoop, blocking.ID).Status; got != StatusOpen {
				t.Fatalf("invalid receipt settled the blocker in-loop: %s", got)
			}
			finished := midLoop.Merge(SourceCodeRoast, 3, nil).Settle(OwnerAll, landing)
			if got := mustEntry(t, finished, blocking.ID).Status; got != StatusOpen {
				t.Errorf("independent clean round settled the blocker with %s receipt: %s", badField, got)
			}
			if got := mustEntry(t, finished, qualifying.ID).Status; got != StatusApplied {
				t.Errorf("independent fix should still settle: %s", got)
			}
		})
	}
}

// Seed the persisted verification shape so both tests exercise the actual
// Parse and Settle behavior, including a replay after the receipt arrives.
func ledgerWithVerification(t *testing.T, ledger Ledger, key, receipt map[string]any) Ledger {
	t.Helper()
	var doc map[string]any
	if err := json.Unmarshal([]byte(ledger.Render()), &doc); err != nil {
		t.Fatal(err)
	}
	doc["entries"].([]any)[0].(map[string]any)["verification"] = map[string]any{"key": key, "receipt": receipt}
	raw, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	persisted, err := Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	return persisted
}

func TestScopedAmendRoundSettlesOnlyReviewedClaims(t *testing.T) {
	t.Parallel()
	reviewed := roastIn("Goal", "reviewed design issue", "Should-fix")
	other := roastIn("Rollback", "unrelated design issue", "Blocking")
	ledger := NewLedger().Merge(SourceDesignRoast, 1, []Finding{reviewed, other}).
		Claim([]string{reviewed.ID, other.ID}).Merge(SourceAmendRoast, 2, nil)
	ledger = ledger.WithScopedReview([]string{reviewed.ID})
	landing := func(LedgerEntry) (string, string, bool) { return "", "amend-tip", true }
	settled := ledger.Settle(OwnerDesign, landing)
	if got := mustEntry(t, settled, reviewed.ID).Status; got != StatusApplied {
		t.Errorf("reviewed claim should settle: %s", got)
	}
	if got := mustEntry(t, settled, other.ID).Status; got != StatusOpen {
		t.Errorf("scoped amend round settled an unrelated claim: %s", got)
	}
}

func TestCompletedAmendAttemptCanEstablishLimitation(t *testing.T) {
	t.Parallel()
	tried := roastIn("Goal", "amend did not solve this", "Should-fix")
	offered := roastIn("Rollback", "amend offered this", "Should-fix")
	ledger := NewLedger().Merge(SourceAmendRoast, 2, []Finding{tried, offered}).
		Attempt("amend", []string{tried.ID, offered.ID})
	ledger = ledger.RecordAmendAttempt([]string{tried.ID}, "amend", "no-op").
		RecordAmendAttempt([]string{tried.ID}, "amend", "no-op")
	ledger, err := Parse(ledger.Render())
	if err != nil {
		t.Fatal(err)
	}
	limited := Limit(EscalateSpent(ledger, OwnerDesign, 2), func(LedgerEntry) []string { return nil })
	for _, c := range []struct {
		id   string
		want string
	}{
		{tried.ID, LimitationCause(1, SpentCause(2)+"; no-op")},
		{offered.ID, SpentCause(2)},
	} {
		if got := mustEntry(t, limited, c.id).Reason; got != c.want {
			t.Errorf("%s: reason %q, want %q", c.id, got, c.want)
		}
	}
}

func TestTargetedReceiptExpiresWhenSuperseded(t *testing.T) {
	t.Parallel()
	finding := roastIn("a.go:1", "earlier issue", "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 2, []Finding{finding}).
		RequireFixVerification([]string{finding.ID}).Attempt("code-roast", []string{finding.ID})
	ledger, first, ok := ledger.BindFixVerification(finding.ID, "first-tip")
	if !ok {
		t.Fatal("first landed attempt failed to bind")
	}
	ledger = ledger.RecordFixVerification([]FixVerificationReceipt{
		{FixVerificationKey: first, Disposition: FixVerified, Evidence: "first fix was reviewed"},
	})
	ledger = ledger.Attempt("code-roast", []string{finding.ID}).Merge(SourceCodeRoast, 3, nil)
	landing := func(LedgerEntry) (string, string, bool) { return "second-bead", "second-tip", true }
	if status := mustEntry(t, ledger.Settle(OwnerAll, landing), finding.ID).Status; status != StatusOpen {
		t.Fatalf("earlier receipt settled a new attempt: %s", status)
	}
	ledger, second, ok := ledger.BindFixVerification(finding.ID, "second-tip")
	if !ok || second.AttemptSeq == first.AttemptSeq || second.ClaimSeq != second.AttemptSeq {
		t.Fatalf("new attempt key %+v does not follow %+v", second, first)
	}
	ledger = ledger.RecordFixVerification([]FixVerificationReceipt{
		{FixVerificationKey: first, Disposition: FixVerified, Evidence: "stale review"},
		{FixVerificationKey: second, Disposition: FixRegressed, Evidence: "second fix restores the original panic"},
	})
	if status := mustEntry(t, ledger.Settle(OwnerAll, landing), finding.ID).Status; status != StatusOpen {
		t.Errorf("regressed receipt settled a new attempt: %s", status)
	}
	if issue := strings.Join(RenderOpenIssues(ledger), "\n"); !strings.Contains(issue, "second fix restores the original panic") {
		t.Errorf("open issue lost failed review evidence: %s", issue)
	}
}

func TestFixVerificationRoutesExactReceipts(t *testing.T) {
	t.Parallel()
	type (
		verifySub        struct{}
		verifyOK         struct{}
		verifyFailed     struct{}
		verifyReadResult struct{}
	)
	fix := FixVerificationItem{
		FixVerificationKey: FixVerificationKey{ID: "blocker", ClaimSeq: 5, AttemptSeq: 4, Tip: "fixed-tip"},
		Site:               "code-roast", Cycle: "r2", Base: "before-fix", Changes: "named patch",
		Claim: "fix the blocker",
	}
	in := FixVerificationInput{
		CycleBase: "cycle-start",
		CycleTip:  "cycle-current",
		CycleDiff: "previously landed guard and the named patch",
		Items:     []FixVerificationItem{fix},
	}
	d := wf.New("verification-harness").Assets(buildAssets())
	d.Param("integrationWorktree")
	sub := wf.NewSub[verifySub](d, FixVerification(), func(wf.Ctx) FixVerificationInput { return in })
	ok := wf.NewTerminal[verifyOK](d, wf.Success)
	failed := wf.NewTerminal[verifyFailed](d, wf.Stopped)
	result := wf.NewCompute[verifyReadResult](d, func(c wf.Ctx) (FixVerificationResult, error) {
		got := wf.ChildResult(c, sub)
		if len(got.Receipts) != 1 || got.Receipts[0].FixVerificationKey != fix.FixVerificationKey ||
			got.Receipts[0].Disposition != FixUnverified || got.Receipts[0].Evidence == "" {
			return FixVerificationResult{}, fmt.Errorf("unverified terminal lost receipt identity or gap evidence: %+v", got)
		}
		return got, nil
	})
	sub.Exits(wf.OnExit[FixesReviewed](sub.To(ok, "reviewed")), wf.OnExit[FixesUnverified](sub.To(result, "unverified")))
	result.Then(result.To(failed, "gap observed"))

	valid := FixVerificationReceipt{FixVerificationKey: fix.FixVerificationKey, Disposition: FixVerified, Evidence: "named path and test"}
	wrong := valid
	wrong.Tip = "different-tip"
	for _, tc := range []struct {
		name       string
		receipts   []FixVerificationReceipt
		terminal   string
		unverified bool
	}{
		{name: "exact receipt", receipts: []FixVerificationReceipt{valid}, terminal: "verifyOK"},
		{name: "wrong tip", receipts: []FixVerificationReceipt{wrong}, terminal: "verifyFailed", unverified: true},
		{name: "duplicate", receipts: []FixVerificationReceipt{valid, valid}, terminal: "verifyFailed", unverified: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			out := FixVerificationResult{Receipts: tc.receipts}
			steps := []wftest.Step{wftest.SubmitAt("ReviewFixes", out)}
			if tc.unverified {
				steps = append(steps, wftest.SubmitAt("ReviewFixes", out))
			}
			trace := wftest.New(d, wftest.WithParams(map[string]string{"integrationWorktree": "."}), wftest.WithTB(t)).Run(steps...)
			if trace.Terminal() != tc.terminal {
				t.Fatalf("terminal %q, want %q, trace %v", trace.Terminal(), tc.terminal, trace.Route())
			}
			if tc.unverified {
				wftest.AssertClass(t, trace, "ReviewFixes", wf.Refused)
				return
			}
			instructions := issued(t, trace, "ReviewFixes")
			if len(instructions) != 1 {
				t.Fatalf("one verification dispatch should cover both lenses, got %d", len(instructions))
			}
			instruction := instructions[0]
			var request struct {
				CycleBase string
				CycleTip  string
				CycleDiff string
				Items     []FixVerificationItem
			}
			if err := json.Unmarshal([]byte(instruction.Inputs["item"]), &request); err != nil {
				t.Fatal(err)
			}
			if request.CycleBase != "cycle-start" || request.CycleTip != "cycle-current" ||
				request.CycleDiff != "previously landed guard and the named patch" || len(request.Items) != 1 ||
				request.Items[0].Changes != "named patch" || request.Items[0].Tip != "fixed-tip" {
				t.Errorf("dispatched request should distinguish cumulative context and the exact named fix: %+v", request)
			}
			prompt := strings.ToLower(instruction.Prompt)
			if !strings.Contains(prompt, "regression") || !strings.Contains(prompt, "failure-mode") {
				t.Errorf("dispatch should request regression and failure-mode review")
			}
		})
	}
}

func TestAppliedTargetedFixCanReopenAsAnOrdinaryRegression(t *testing.T) {
	t.Parallel()
	finding := roastIn("a.go:1", "early blocker", "Blocking")
	ledger := NewLedger().Merge(SourceCodeRoast, 2, []Finding{finding}).
		RequireFixVerification([]string{finding.ID}).Attempt("code-roast", []string{finding.ID})
	ledger, key, ok := ledger.BindFixVerification(finding.ID, "first-tip")
	if !ok {
		t.Fatal("landed attempt failed to bind")
	}
	ledger = ledger.RecordFixVerification([]FixVerificationReceipt{
		{FixVerificationKey: key, Disposition: FixVerified, Evidence: "first fix met the focused review"},
	})
	firstLanding := func(LedgerEntry) (string, string, bool) { return "first-bead", "first-tip", true }
	ledger = ledger.Settle(OwnerCode, firstLanding)
	if status := mustEntry(t, ledger, finding.ID).Status; status != StatusApplied {
		t.Fatalf("first attempt remains %s", status)
	}
	secondLanding := func(LedgerEntry) (string, string, bool) { return "second-bead", "second-tip", true }
	ledger = ledger.Merge(SourceCodeRoast, 3, []Finding{finding}).Attempt("code-roast", []string{finding.ID}).
		Merge(SourceCodeRoast, 4, nil).Settle(OwnerCode, secondLanding)
	if got := mustEntry(t, ledger, finding.ID); got.Status != StatusApplied || got.FixSHA != "second-tip" {
		t.Errorf("discharged verification prevented ordinary settlement of the reopened claim: %s at %q", got.Status, got.FixSHA)
	}
}
