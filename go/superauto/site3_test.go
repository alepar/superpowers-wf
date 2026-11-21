package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// spw-9i7, site 3 restored: an open code-roast entry at the loop's exit routes
// back to FixLoop's ledger item source, which files its bead (carrying the
// attempt Seq in title and entry line) and re-enters code; the next round's
// exit routes it back again. Every route-back is a fix round of the depth
// schedule (fix-loop-depth §4): the route-back of a cycle's third fix round
// steps back first (review round 1: a route-back skipped the forced
// step-back), and the round after the last one is spent, the entry parked as
// "fix budget spent (round N)".
func TestSiteThreeRoutesBackToFixLoop(t *testing.T) {
	f := roastIn("calc.go:7", "Div by zero panics", "Should-fix")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRunRealStepBack(t)
	r.verdictClean(topReport1)
	var created []bd.Issue
	rInvalidReads[r.world] = func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"findings"`) {
			raw, _ := json.Marshal(shell.Result{Stdout: ledger})
			return raw, true
		}
		return nil, false
	}
	rInvalidFiles[r.world] = func(e wf.ExternalEffect) {
		if is, ok := keptCreatedIssue(e); ok {
			created = append(created, is)
			return
		}
		argv, _ := json.Marshal(e.Args["argv"])
		if e.Adapter == "shell" && strings.Contains(string(argv), "/"+FindingsPath) {
			if b, err := base64.StdEncoding.DecodeString(e.Args["stdin"].(string)); err == nil {
				ledger = string(b)
			}
		}
		if e.Adapter == "bd" && e.Op == "create" {
			raw, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(raw, &is)
			created = append(created, is)
		}
	}
	t.Cleanup(func() { delete(rInvalidReads, r.world); delete(rInvalidFiles, r.world) })

	steps := []wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}
	fixes := FixDepth{Cycles: 1}.FixRounds() // the standard depth
	// Each route-back plans its fix, re-enters code and roasts again.
	for i := range fixes {
		if i == 2 { // fix round 3: the cycle's forced step-back, taken local
			steps = append(steps, wftest.SubmitAt("StepBackAgent", stepBackLocal()))
		}
		report := fmt.Sprintf("/records/demo-roast-pr-%d.md", i+2)
		r.verdictClean(report)
		steps = append(append(steps, codePlanned(f.ID)...), codeDrained(), roastRound(Converged, 0, report))
	}
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if testing.Verbose() {
		t.Logf("ROUTE %v", tr.Route())
	}
	var kinds []string
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalInstructionIssued && j.State == "StepBackAgent" {
			var d struct{ Prompt string }
			_ = json.Unmarshal(j.Data, &d)
			kinds = append(kinds, map[bool]string{true: roundKindForced, false: "other"}[strings.Contains(d.Prompt, "This round is: "+roundKindForced)])
		}
	}
	if len(kinds) != 1 || kinds[0] != roundKindForced {
		t.Errorf("step-backs %v, want exactly one, forced (fix round 3's route-back)", kinds)
	}
	if n := routeVisits(tr, "ReenterCode"); n != fixes {
		t.Errorf("ReenterCode ran %d times, want %d (one per route-back)", n, fixes)
	}
	var routeBeads []bd.Issue
	for _, is := range created {
		if strings.Contains(is.Title, "[a") && strings.Contains(is.Description, "entry: "+f.ID+" seq: ") {
			routeBeads = append(routeBeads, is)
		}
	}
	if len(routeBeads) != fixes || routeBeads[0].Title == routeBeads[1].Title {
		t.Errorf("route-back beads %+v, want %d with distinct titles", routeBeads, fixes)
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	e := mustEntry(t, l, f.ID)
	if l.RouteBacks["code-roast"] != fixes || e.Status != StatusEscalated || !e.Parked || e.Reason != SpentCause(fixes+1) { // its fake Code child ran no fix: parked, not a limitation
		t.Errorf("visits %d, entry %+v", l.RouteBacks["code-roast"], e)
	}
}
