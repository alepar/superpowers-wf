package superauto

import (
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The seat is skipped only when the owner holds no live Blocking or
// Should-fix entry: an applied entry, a Nit and another owner's finding do
// not hold it open; an escalated one does.
func TestSelectStepBackSkipsOnlyWithNothingOpenAboveNit(t *testing.T) {
	t.Parallel()
	nit := roastIn("n.go:1", "a nit", "Nit")
	should := roastIn("s.go:1", "a should-fix", "Should-fix")
	block := roastIn("b.go:1", "a blocking", "Blocking")
	base := NewLedger().Merge(SourceCodeRoast, 1, []Finding{nit, should, block})
	asRecorded(base, &nit, &should, &block)
	settle := func(l Ledger, ids ...string) Ledger {
		for _, id := range ids {
			e, err := Apply(mustEntry(t, l, id), "b", "s")
			if err != nil {
				t.Fatal(err)
			}
			l = l.Update(e)
		}
		return l
	}
	escalated := func(l Ledger, id string) Ledger {
		e, err := Escalate(mustEntry(t, l, id), "cap reached")
		if err != nil {
			t.Fatal(err)
		}
		return l.Update(e)
	}
	for _, tc := range []struct {
		name  string
		l     Ledger
		owner Owner
		want  StepSkipReason
	}{
		{"open Blocking and Should-fix", base, OwnerCode, stepSkipNone},
		{"only the Should-fix open", settle(base, block.ID), OwnerCode, stepSkipNone},
		{"only a Nit open", settle(base, block.ID, should.ID), OwnerCode, stepSkipNothingAboveNit},
		{"an escalated Blocking is still live", escalated(settle(base, should.ID), block.ID), OwnerCode, stepSkipNone},
		{"another owner's findings", base, OwnerDesign, stepSkipNothingAboveNit},
		{"a known ledger with no entries", NewLedger(), OwnerCode, stepSkipNothingAboveNit},
	} {
		l := tc.l
		if got := selectStepBack(7, false, &l, tc.owner); got.Skip != tc.want || got.Round != 7 {
			t.Errorf("%s: selection %+v, want skip %q at round 7", tc.name, got, tc.want)
		}
	}
	// Positive evidence only: a report confirming a Should-fix, or a ledger
	// that was absent or empty (nil), dispatches the seat.
	empty := NewLedger()
	if got := selectStepBack(7, true, &empty, OwnerCode); got.Skip != stepSkipNone {
		t.Errorf("report with a Should-fix: %+v, want the seat dispatched", got)
	}
	if got := selectStepBack(7, false, nil, OwnerCode); got.Skip != stepSkipNone {
		t.Errorf("unknown ledger: %+v, want the seat dispatched", got)
	}
	if !reportAboveNit(roastResult("Should-fix", nil, roastFinding("Should-fix", "a.go:1"))) || reportAboveNit(roastResult("clean", nil, roastFinding("Nit", "a.go:1"))) {
		t.Error("reportAboveNit: want true for a confirmed Should-fix and false for a Nit")
	}
}

// The skipped round's record is the plain local answer: it passes the seat's
// submission check and step-back-check reads it as a valid record against an
// empty round list.
func TestStepSkipRecordIsAValidLocalRecord(t *testing.T) {
	t.Parallel()
	r := stepSkipRecord()
	if err := checkStepBack(r); err != nil {
		t.Fatalf("skip record refused by the seat's check: %v", err)
	}
	if r.Decision != "local" || len(r.Clusters) != 0 || len(r.Triggers) != 0 || r.Redesign != nil {
		t.Fatalf("skip record %+v, want a local answer with no trigger, cluster or redesign", r)
	}
	dir := t.TempDir()
	sb, ledger := filepath.Join(dir, "step-back.md"), filepath.Join(dir, "ledger.md")
	writeFile(t, sb, renderStepBack(r))
	writeFile(t, ledger, "# Findings ledger\n\ntriggers: none\n")
	out, err := exec.Command("bash", "../../skills/super-design/scripts/step-back-check", "--step-back", sb, "--ledger", ledger).CombinedOutput()
	if err != nil {
		t.Fatalf("step-back-check refused the skip record: %v\n%s\nrecord:\n%s", err, out, renderStepBack(r))
	}
}

// sw-0owe, rulings 1 and b: a step-back round with nothing open above Nit
// dispatches no seat. Standard depth makes round 3 the cycle's forced
// step-back. Round 3's Blocking was fixed and only a Nit is confirmed:
// StepSelect journals the typed skip, the record goes through step-back-check
// as the seat's would, and the cap test reads it as a dispatched local, so
// the cycle's step-back is taken (local-forced) exactly as when the seat
// answers local. Rounds 1 and 2, with the Blocking open, dispatch the seat.
func TestStepBackWithNothingAboveNitIsSkippedAndCountsAsLocal(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, "Blocking")
	nit := roastIn("b.go:3", "a nit at b.go:3", "Nit")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRunRealStepBack(t)
	r.params[DepthParam] = DepthStandard
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 2, rf)
	r.setRoast("/records/demo-roast-pr-3.md", roastResult("Nit", nil, roastFinding("Nit", "b.go:3")))
	wftest.Set(r.world, punchFileRead(rec(strings.NewReplacer("{mode}", "pr", "{round}", "3").Replace(PunchListPath))), shell.Result{})
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}})
	land := codePlanLandings(t, r, &ledger, f.ID)
	steps := []wftest.Step{designDone(), codeDrained()}
	for k := 1; k <= 2; k++ {
		steps = append(steps, codePlanRoast(t, &ledger, k, f), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
		steps = append(append(steps, codePlanned(f.ID)...), land(k))
	}
	// Round 3: the Blocking's fix stands and the roast confirms only a Nit.
	written := false
	steps = append(steps, wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
		if !written {
			l, err := Parse(ledger)
			if err != nil {
				t.Fatal(err)
			}
			if e := mustEntry(t, l, f.ID); live(e) {
				ap, err := Apply(e, "F2-0", "fixsha")
				if err != nil {
					t.Fatal(err)
				}
				l = l.Update(ap)
			}
			ledger = l.Merge(SourceCodeRoast, 3, []Finding{nit}).Render()
			written = true
		}
		l, _ := Parse(ledger)
		id := l.canon(nit.ID)
		return RoastResult{Verdict: NotConverged, RoundFindings: []RoundFinding{{ID: id, Severity: "Nit", Provenance: ProvenanceRegression}},
			Report: wf.Ref[RoastReport]{Path: "/records/demo-roast-pr-3.md"}}
	})), r.scopeStep())
	tr := r.run(t, Options{Autonomous: true}, steps...)

	issued := 0
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalInstructionIssued && j.State == "StepBackAgent" {
			issued++
		}
	}
	if issued != 2 {
		t.Errorf("step-back seat issued %d times, want 2 (rounds 1 and 2 only); route %v", issued, tr.Route())
	}
	selections := acceptedOutputs[stepSelection](t, tr, "StepSelect")
	want := []StepSkipReason{stepSkipNone, stepSkipNone, stepSkipNothingAboveNit}
	if len(selections) < 3 {
		t.Fatalf("StepSelect selections %+v, want three rounds; route %v", selections, tr.Route())
	}
	for i, w := range want {
		if selections[i].Skip != w || selections[i].Round != i+1 {
			t.Errorf("round %d selection %+v, want skip %q", i+1, selections[i], w)
		}
	}
	caps := acceptedOutputs[topCap](t, tr, "CapThrashTest")
	if len(caps) < 3 || caps[2] != capLocalForced {
		t.Errorf("cap test outputs %v, want round 3's %q: the skipped forced round is the cycle's step-back, as a dispatched local is", caps, capLocalForced)
	}
	if got := routeVisits(tr, "StepBack"); got != 3 {
		t.Errorf("step-back-check ran %d times, want 3 (the skip record is checked as the seat's are)", got)
	}
}

// acceptedOutputs is every accepted output of state in run order, decoded.
func acceptedOutputs[O any](t *testing.T, tr *wftest.Trace, state string) []O {
	t.Helper()
	var out []O
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalAccepted || j.State != state {
			continue
		}
		var d struct {
			Output json.RawMessage `json:"Output"`
		}
		if err := json.Unmarshal(j.Data, &d); err != nil {
			t.Fatal(err)
		}
		var o O
		if err := json.Unmarshal(d.Output, &o); err != nil {
			t.Fatal(fmt.Errorf("%s output %s: %w", state, d.Output, err))
		}
		out = append(out, o)
	}
	return out
}

// The design loop's counterpart, on an ordinary round (ruling b): round 1's
// ledger holds only a Nit, so Step1 is not dispatched; the skip record goes
// through Step1File and step-back-check like the seat's, and the branch reads
// it as a local answer. An ordinary round's local spends nothing.
func TestDesignStepBackWithNothingAboveNitIsSkipped(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Wording", "a wording nit", "Nit")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	report, err := json.Marshal(roastResult("Nit", nil, roastFinding("Nit", "§ Wording")))
	if err != nil {
		t.Fatal(err)
	}
	// The round's typed report confirms only the Nit.
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), ".report.json") {
				out, _ := json.Marshal(shell.Result{Stdout: string(report)})
				return out, true
			}
			return next(d)
		}
	})
	steps := append(designThroughCoverage(), roastRound(NotConverged, 0, "/records/demo-roast-design-1.md"))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalInstructionIssued && j.State == "Step1" {
			t.Fatalf("Step1 dispatched with nothing open above Nit; route %v", tr.Route())
		}
	}
	sel := acceptedOutputs[stepSelection](t, tr, "StepSelect")
	if len(sel) != 1 || sel[0].Skip != stepSkipNothingAboveNit {
		t.Fatalf("StepSelect %+v, want one skip; route %v", sel, tr.Route())
	}
	filed := acceptedOutputs[StepBackResult](t, tr, "Step1File")
	if len(filed) != 1 || filed[0].Summary != stepSkipSummary {
		t.Errorf("Step1File %+v, want the skip record", filed)
	}
	if routeVisits(tr, "StepCheck") != 1 {
		t.Errorf("step-back-check ran %d times, want 1", routeVisits(tr, "StepCheck"))
	}
	branches := acceptedOutputs[stepBranchKind](t, tr, "StepBranch")
	if len(branches) != 1 || branches[0] != branchLocal {
		t.Errorf("branch %v, want local", branches)
	}
}
