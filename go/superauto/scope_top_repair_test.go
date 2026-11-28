package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestScopeReplacementKeepsOriginalsThroughFilingAndDirectCheck(t *testing.T) {
	t.Parallel()
	base, accepted, moved := strings.Repeat("a", 40), strings.Repeat("b", 40), strings.Repeat("c", 40)
	replaced := ScopeGradeWork{ID: "retry-op", FindingIDs: []string{"duplicate-retry"}}
	deferWork := ScopeGradeWork{ID: "downstream-op", FindingIDs: []string{"downstream-check"}, BlockedBy: []string{"retry-op"}}
	kept := ScopeGradeWork{ID: "keep-op", Paths: []string{"keep.go"}}
	decision := topScopeDecision{Redirect: true,
		Input: ScopeGradeInput{Head: base, Checkpoint: "before-regression-filing", Next: []ScopeGradeWork{kept, replaced, deferWork}},
		Output: scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: "accepted-candidate", Partition: &ScopeGradePartition{
			Kept: []string{"keep-op"}, Replaced: []string{"retry-op", "duplicate-retry"}, Deferred: []string{"downstream-op", "downstream-check"},
			Replacement: "remove duplicate retry", DirectCheck: "submit request and count retries",
			Deferrals: []ScopeGradeDeferral{
				{ID: "downstream-op", Prerequisite: "retry-op", Reason: "waiting", Reentry: "check downstream after retry"},
				{ID: "downstream-check", Prerequisite: "retry-op", Reason: "waiting", Reentry: "check downstream after retry"},
			},
		}}}}
	replaced.Paths = []string{"retry.go"}
	if err := checkScopeGradePartition(decision.Input.Next, *decision.Output.Receipt.Partition, false); err != nil {
		t.Fatal(err)
	}
	items, err := reviseTopScopeRegression(decision, []regressionItem{{Key: "keep-original", Text: "keep the existing change", Work: &kept},
		{Key: "retry-original", Work: &replaced}, {Key: "downstream-original", Work: &deferWork}}, "EPIC")
	if err != nil || len(items) != 2 {
		t.Fatalf("wrong rewritten batch: %+v, %v", items, err)
	}
	replacement := items[1]
	decision.Approved = true
	decision.Redirect = false
	decision.Output.Receipt.CandidateID = "approved-regrade"
	for _, tc := range []struct {
		name        string
		disposition string
		moveHead    bool
		noLanding   bool
		unavailable bool
		want        string
	}{
		{"pass", FixVerified, false, false, false, "Verified replacement for IDs: duplicate-retry, retry-op"},
		{"regression", FixRegressed, false, false, false, "Open replaced IDs: duplicate-retry, retry-op (counted retries)"},
		{"unverified", FixUnverified, false, false, false, "Open replaced IDs: duplicate-retry, retry-op (counted retries)"},
		{"stale", FixVerified, true, false, false, "Integration head changed or could not be confirmed"},
		{"no landing", "", false, true, false, "No matching accepted replacement and direct-check receipt"},
		{"unavailable", "", false, false, true, "Focused review returned no usable evidence"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type Write struct{}
			type Report struct{}
			d := wf.New("scope-replacement-regression").Assets(buildAssets())
			d.Param("integrationWorktree")
			d.Param("records")
			d.Param("workdir")
			d.Param("slug")
			d.Param("run")
			pending := d.Counter("pending")
			w := wftest.NewWorld()
			var saved string
			var created []string
			record := shell.Observe(shell.Run("scope-test-run-record"))
			head := git.Head("scope-test-integration")
			tracker := bd.ListByLabel("scope-test-epic")
			issue := designIssueIn("EPIC", "fix-regression-1: "+replacement.Key, replacement.Text, "sp:EPIC")
			issue.ID = "EPIC.2"
			reads := 0
			wftest.OnRead(w, func(o wf.ObservationDesc) (json.RawMessage, bool) {
				var out any
				switch {
				case o.Adapter == head.Desc().Adapter && o.Op == head.Desc().Op:
					reads++
					out = accepted
					if tc.moveHead && reads > 1 {
						out = moved
					}
				case o.Adapter == record.Desc().Adapter && o.Op == record.Desc().Op:
					out = shell.Result{Stdout: saved}
				case o.Adapter == tracker.Desc().Adapter && o.Op == tracker.Desc().Op:
					out = []bd.Issue{issue}
				default:
					return nil, false
				}
				raw, _ := json.Marshal(out)
				return raw, true
			})
			wftest.OnApply(w, func(e wf.ExternalEffect) {
				if value, ok := e.Args["stdin"].(string); ok {
					raw, _ := base64.StdEncoding.DecodeString(value)
					if strings.Contains(string(raw), `"candidateId":"approved-regrade"`) {
						saved = string(raw)
					}
				}
				if e.Adapter == "bd" && e.Op == "create" {
					if !strings.Contains(saved, `"id":"downstream-check"`) {
						t.Errorf("writer ran before persisting the exact deferred roster: %s", saved)
					}
					raw, _ := json.Marshal(e.Args)
					created = append(created, string(raw))
				}
			})
			writer := wf.NewCompute[Write](d, func(wf.Ctx) (bool, error) { return true, nil })
			report := wf.NewTerminal[Report](d, wf.Stopped)
			verify := scopeRepairReview(d, record, head, tracker, func(wf.Ctx) string { return "EPIC" }, func(wf.Ctx) []TaskLanding {
				if tc.noLanding {
					return nil
				}
				return []TaskLanding{{ID: "EPIC.2", Base: base, Head: accepted}}
			}, report)
			effects := scopeRepairFiling(decision,
				scopeFiledRepair(issue.Title, issue.Description, replacement.ScopeRepair), pending, scopeReplacementBatch{})
			for _, item := range items {
				effects = append(effects, regressionBead("EPIC", 1, item))
			}
			writer.Then(writer.To(verify, "write approved regressions and check the accepted repair").With(effects...))
			steps := []wftest.Step{wftest.Resume()}
			if tc.unavailable {
				marker := wf.NewAgent[ReviewFixes, FixVerificationResult](wf.New("review-failure-marker"))
				steps = append(steps, wftest.Fail(marker, wf.FailBlocked, "checker unavailable"))
			} else if !tc.noLanding {
				steps = append(steps, wftest.SubmitAt("ReviewFixes", FixVerificationResult{Receipts: []FixVerificationReceipt{{
					FixVerificationKey: FixVerificationKey{ID: replacement.Key, ClaimSeq: 1, AttemptSeq: 1, Tip: accepted},
					Disposition:        FixVerificationDisposition(tc.disposition), Evidence: "counted retries",
				}}}))
			}
			trace := wftest.New(d, wftest.WithWorld(w), wftest.WithTB(t),
				wftest.WithParams(map[string]string{"integrationWorktree": ".", "records": t.TempDir(), "workdir": ".", "slug": "mixed", "run": "test"})).Run(steps...)
			if trace.Terminal() != "Report" {
				t.Fatalf("redirect did not reach hand-back: %v", trace.Route())
			}
			if len(created) != 2 || !strings.Contains(created[0], "keep-original") || strings.Contains(strings.Join(created, " "), "downstream-original") {
				t.Fatalf("wrong tracker batch: %v", created)
			}
			var settled scopeReplacementBatch
			if err := json.Unmarshal([]byte(saved), &settled); err != nil {
				t.Fatal(err)
			}
			note := settled.handback()
			for _, required := range []string{tc.want, "downstream-op", "downstream-check", "prerequisite retry-op", "re-entry check downstream after retry", "retry-original", "downstream-original"} {
				if !strings.Contains(note, required) {
					t.Errorf("hand-back lost %q: %s", required, note)
				}
			}
			dispatched := issued(t, trace, "ReviewFixes")
			if tc.noLanding {
				if len(dispatched) != 0 {
					t.Fatal("requested a direct check without an accepted landing")
				}
			} else {
				if len(dispatched) != 1 {
					t.Fatalf("wanted one named direct check, got %d", len(dispatched))
				}
				var input FixVerificationInput
				if err := json.Unmarshal([]byte(dispatched[0].Inputs["item"]), &input); err != nil {
					t.Fatal(err)
				}
				if input.CycleTip != accepted || len(input.Items) != 1 || input.Items[0].Tip != accepted ||
					input.Items[0].Changes != fmt.Sprintf("EPIC.2 %s..%s", base, accepted) ||
					!strings.Contains(input.Items[0].Claim, "submit request and count retries") {
					t.Fatalf("direct check was not pinned to the accepted replacement: %+v", input)
				}
			}
			if tc.moveHead && slices.ContainsFunc(settled.Settlement, func(r FixVerificationReceipt) bool {
				return r.Disposition == FixVerified
			}) {
				t.Fatalf("stale received verification survived settlement: %+v", settled.Settlement)
			}
		})
	}
}

func TestSecondScopeRedirectDoesNotCreditDeferredReplacementOriginals(t *testing.T) {
	t.Parallel()
	first := &scopeRepairReplacement{ID: "first-replacement",
		Originals: []ScopeGradeWork{{ID: "original-operation", FindingIDs: []string{"original-finding"}}}}
	prerequisite := ScopeGradeWork{ID: "prerequisite"}
	deferred := ScopeGradeWork{ID: first.ID, FindingIDs: []string{"original-finding"}, BlockedBy: []string{prerequisite.ID}}
	decision := topScopeDecision{Input: ScopeGradeInput{Next: []ScopeGradeWork{prerequisite, deferred}}, Redirect: true,
		Output: scopeGateOutput{Receipt: ScopeGradeReceipt{Partition: &ScopeGradePartition{
			Replaced: []string{"prerequisite"}, Deferred: []string{first.ID, "original-finding"},
			Replacement: "repair prerequisite", DirectCheck: "check prerequisite",
			Deferrals: []ScopeGradeDeferral{
				{ID: first.ID, Prerequisite: prerequisite.ID, Reason: "wait", Reentry: "recheck after prerequisite"},
				{ID: "original-finding", Prerequisite: prerequisite.ID, Reason: "wait", Reentry: "recheck after prerequisite"},
			},
		}}}}
	if err := checkScopeGradePartition(decision.Input.Next, *decision.Output.Receipt.Partition, false); err != nil {
		t.Fatal(err)
	}
	repair := scopeRepairRoster(decision, "second-replacement", []*scopeRepairReplacement{first}, nil)
	batch := scopeReplacementBatch{
		Replacements: scopeFiledRepair("filed prerequisite repair", "test the prerequisite", repair),
		Settlement: []FixVerificationReceipt{{FixVerificationKey: FixVerificationKey{ID: repair.ID, Tip: "checked-head"},
			Disposition: FixVerified, Evidence: "prerequisite check passed"}},
	}
	note := batch.handback()
	if !strings.Contains(note, "Verified replacement for IDs: prerequisite at checked-head") ||
		!strings.Contains(note, "Open deferred work:") || !strings.Contains(note, "original-operation") || !strings.Contains(note, "original-finding") {
		t.Fatalf("the second check credited the previously deferred original work: %s", note)
	}
}

// A replacement filed while an earlier one is still unchecked joins its
// batch: both reach the report's direct check (sw-cl86).
func TestScopeRepairFilingJoinsAnUncheckedBatch(t *testing.T) {
	t.Parallel()
	prior := scopeReplacementBatch{Base: "base1", Checkpoint: "before-code-fix-filing", Receipt: "fix-receipt",
		Replacements: scopeFiledRepair("fix", "d1", &scopeRepairReplacement{ID: "scope-fix:a", Check: "c1"})}
	decision := topScopeDecision{Input: ScopeGradeInput{Head: "head2", Checkpoint: "before-regression-filing"},
		Output: scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: "regression-receipt"}}}
	d := wf.New("scope-repair-join")
	effects := scopeRepairFiling(decision, scopeFiledRepair("regression", "d2", &scopeRepairReplacement{ID: "scope-regression:b", Check: "c2"}),
		d.Counter("pending"), prior)
	var batch scopeReplacementBatch
	for _, effect := range effects {
		raw, _ := json.Marshal(effect)
		if s := string(raw); strings.Contains(s, "scope-repair") {
			var desc struct {
				Args map[string]any `json:"Args"`
			}
			_ = json.Unmarshal(raw, &desc)
			if value, ok := desc.Args["stdin"].(string); ok {
				body, _ := base64.StdEncoding.DecodeString(value)
				_ = json.Unmarshal(body, &batch)
			}
		}
	}
	if batch.Base != "base1" || len(batch.Replacements) != 2 || batch.Replacements[1].Checkpoint != "before-regression-filing" ||
		batch.Replacements[1].Receipt != "regression-receipt" || batch.Replacements[0].Checkpoint != "" {
		t.Fatalf("joined batch = %+v", batch)
	}
	if open := batch.unverified(); len(open) != 2 {
		t.Fatalf("unverified = %v, want both", open)
	}
}
