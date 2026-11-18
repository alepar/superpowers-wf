package superauto

import (
	"encoding/base64"
	"encoding/json"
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
// exit routes it back again, and once the site's route-back visits reach the
// budget (FixRoundCap + redesignCycles.code) it is escalated and kept.
func TestSiteThreeRoutesBackToFixLoop(t *testing.T) {
	f := roastIn("calc.go:7", "Div by zero panics", "Should-fix")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRun(t)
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
	for range FixRoundCap { // each route-back re-enters code and roasts again
		steps = append(steps, codeDrained(), roastRound(Converged, 0, topReport1))
	}
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if testing.Verbose() {
		t.Logf("ROUTE %v", tr.Route())
	}
	if n := routeVisits(tr, "ReenterCode"); n != FixRoundCap {
		t.Errorf("ReenterCode ran %d times, want %d (one per route-back)", n, FixRoundCap)
	}
	var routeBeads []bd.Issue
	for _, is := range created {
		if strings.Contains(is.Title, "[a") && strings.Contains(is.Description, "entry: "+f.ID+" seq: ") {
			routeBeads = append(routeBeads, is)
		}
	}
	if len(routeBeads) != FixRoundCap || routeBeads[0].Title == routeBeads[1].Title {
		t.Errorf("route-back beads %+v, want %d with distinct titles", routeBeads, FixRoundCap)
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	e := mustEntry(t, l, f.ID)
	if l.RouteBacks["code-roast"] != FixRoundCap || e.Status != StatusEscalated || e.Reason != "cap reached" {
		t.Errorf("visits %d, entry %+v", l.RouteBacks["code-roast"], e)
	}
}
