package superauto

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Site three routes a baseline open finding back through the ledger item
// source. A clean follow-up supplies no qualifying finding for another pass.
func TestSiteThreeRoutesBackToFixLoop(t *testing.T) {
	t.Parallel()
	f := roastIn("calc.go:7", "Div by zero panics", "Should-fix")
	ledger := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}).Render()
	r := newTopRunRealStepBack(t)
	r.verdictClean(topReport1)
	var created []bd.Issue
	rInvalidReads.set(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"findings"`) {
			raw, _ := json.Marshal(shell.Result{Stdout: ledger})
			return raw, true
		}
		return nil, false
	})
	rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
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
	})
	t.Cleanup(func() { rInvalidReads.del(r.world); rInvalidFiles.del(r.world) })

	r.verdictClean(topReport2)
	steps := []wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}
	steps = append(steps, codePlanned(f.ID)...)
	steps = append(steps, codeDrained(), roastRound(Converged, 0, topReport2))
	tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "ReenterCode"); n != 1 {
		t.Errorf("ReenterCode ran %d times, want one ledger route-back", n)
	}

	var routeBeads []bd.Issue
	for _, is := range created {
		if strings.Contains(is.Title, "[a") && filedFor(is, f.ID) {
			routeBeads = append(routeBeads, is)
		}
	}
	if len(routeBeads) != 1 {
		t.Errorf("route-back beads %+v, want one attempted fix", routeBeads)
	}
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	e := mustEntry(t, l, f.ID)
	if l.RouteBacks["code-roast"] != 1 || e.Status != StatusEscalated || !e.Parked || e.Reason != SpentCause(2) { // its fake Code child ran no fix: parked, not a limitation
		t.Errorf("visits %d, entry %+v", l.RouteBacks["code-roast"], e)
	}
}

// filedFor reports whether bead b was filed for ledger entry ref.
func filedFor(b bd.Issue, ref string) bool {
	es, err := beadEntries(b)
	return err == nil && slices.ContainsFunc(es, func(e spEntry) bool { return e.Ref == ref })
}
