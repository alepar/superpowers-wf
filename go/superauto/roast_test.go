package superauto

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// roastSteps maps every D3 step (dossier D3 state table S0-S11) to its state,
// or to "merged: <why>" when the step is not a state of the graph.
var roastSteps = map[string]string{
	"S0":            "RoastPreFlight",
	"S1":            "RoastAssembleArgs",
	"S1-text":       "RoastAssembleText",
	"S1-assemble":   "RoastAssembler",
	"S1-ready":      "RoastReadinessFacts",
	"S1-standalone": "RoastStandaloneReadiness",
	"S1-hand":       "RoastHandAssemble",
	"S2":            "merged: rung select is the dispatch adapter the executor picks per Map",
	"S3":            "RoastCoreScouts",
	"S3-triage":     "RoastTriage",
	"S4":            "RoastExtraScouts",
	"S5":            "RoastDedupe",
	"S6":            "RoastJudges",
	"S7":            "RoastRouteCoverage",
	"S8":            "RoastReporter",
	"S8-fallback":   "RoastFallbackReport",
	"S9":            "RoastEnforce",
	"S10":           "RoastWriteReport",
	"S10-ledger":    "RoastLedgerMerge",
	"S11":           "merged: handoff is the terminals reached through RoastVerdictRoute",
}

func TestRoastLintsAndRenders(t *testing.T) {
	t.Parallel()
	d := Roast().Def()
	if d.Name() != "super-roast" {
		t.Errorf("name %q", d.Name())
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Fatalf("lint problems: %v", ps)
	}
	out := d.Render()
	for _, want := range []string{"RoastJudges", "RoastPanelDecision", "RoastConverged"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
}

func TestRoastBothModes(t *testing.T) {
	t.Parallel()
	var pre wf.StateView
	for _, s := range wf.Inspect(Roast().Def()).States {
		if s.Name == "RoastPreFlight" {
			pre = s
		}
	}
	if pre.Cases == nil || pre.Cases.Enum != "roast-route" {
		t.Fatalf("PreFlight cases = %+v", pre.Cases)
	}
	got := map[string]bool{}
	for _, c := range pre.Cases.Cases {
		got[c[0]] = true
	}
	if !got[string(RouteDesign)] || !got[string(RoutePRRun)] || !got[string(RoutePRStandalone)] || len(got) != 3 {
		t.Errorf("route rows %v", got)
	}
	out := Roast().Def().Render()
	for _, want := range []string{"design: spec review lanes", "pr: diff review lanes"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
}

func TestRoastStepsNamed(t *testing.T) {
	t.Parallel()
	states := map[string]bool{}
	for _, s := range wf.Inspect(Roast().Def()).States {
		states[s.Name] = true
	}
	for i := 0; i <= 11; i++ {
		k := "S" + string(rune('0'+i%10))
		if i >= 10 {
			k = "S1" + string(rune('0'+i-10))
		}
		if _, ok := roastSteps[k]; !ok {
			t.Errorf("step %s is neither named nor marked merged", k)
		}
	}
	for k, v := range roastSteps {
		if strings.HasPrefix(v, "merged: ") {
			continue
		}
		if !states[v] {
			t.Errorf("step %s names %q, which is not a state", k, v)
		}
	}
}

func TestRoastScriptsViaCases(t *testing.T) {
	t.Parallel()
	n := 0
	for _, s := range wf.Inspect(Roast().Def()).States {
		if s.Kind == "command" {
			n++
			if s.Cases == nil {
				t.Errorf("command %s has no Cases table", s.Name)
			}
		}
	}
	if n != 4 {
		t.Errorf("%d command states, want 4 (dispatch-text assemble, assemble-args, the findings writer, the report writer)", n)
	}
}

func TestRoastConvergedRule(t *testing.T) {
	t.Parallel()
	ok := RoastCoverage{ReadinessComplete: true}
	cases := []struct {
		name     string
		round    int
		degraded bool
		cov      RoastCoverage
		want     bool
	}{
		{"round 2 clean", 2, false, ok, true},
		{"round 1", 1, false, ok, false},
		{"degraded", 2, true, ok, false},
		{"panel capped", 2, false, RoastCoverage{ReadinessComplete: true, PanelCapped: true}, false},
		{"readiness incomplete", 2, false, RoastCoverage{}, false},
		{"blocking", 2, false, RoastCoverage{ReadinessComplete: true, Blocking: 1}, false},
		{"low coverage", 2, false, RoastCoverage{ReadinessComplete: true, LowCoverage: true}, false},
	}
	for _, c := range cases {
		if got := roastConverged(RoastInput{Iteration: c.round}, c.degraded, c.cov); got != c.want {
			t.Errorf("%s: converged=%v, want %v", c.name, got, c.want)
		}
	}
	if v := roastVerdict(RoastInput{Iteration: 3, Cap: 3}, false, RoastCoverage{Blocking: 1}); v != Capped {
		t.Errorf("at cap: %v", v)
	}
	if v := roastVerdict(RoastInput{Iteration: 1, Cap: 3}, false, ok); v != NotConverged {
		t.Errorf("round 1: %v", v)
	}
	if v := roastVerdict(RoastInput{Iteration: 2, Cap: 3}, true, ok); v != Degraded {
		t.Errorf("degraded: %v", v)
	}
}

// openRound builds the panel's output for n Should-fix findings it confirmed,
// the shape of the evidence path: a round 2 with Blocking 0 and confirmed
// Should-fix findings that nothing applied.
func openRound(n int) ([]RoastFinding, wf.MapResult[string, RoastPanelVerdict]) {
	items := make([]RoastFinding, n)
	j := wf.MapResult[string, RoastPanelVerdict]{Items: map[string]wf.Instance[RoastPanelVerdict]{}}
	for i := range items {
		items[i] = RoastFinding{ID: findingKey(i), Location: "spec §" + strconv.Itoa(i), Claim: "gap"}
		j.Items[findingKey(i)] = wf.Instance[RoastPanelVerdict]{Class: wf.Accepted,
			Result: RoastPanelVerdict{Finding: findingKey(i), Confirmed: true, Severity: "Should-fix"}}
	}
	return items, j
}

// A clean final round at the cap ends converged (fix-loop-depth §8;
// bl-sonnet, baseline-1118/sonnet2 journal-rewind1 seq 7860-7893, RoastCode#3):
// the round confirmed nothing, no Blocking, readiness complete, but two Nits
// confirmed in earlier rounds were never applied or deferred
// (openConfirmed 2). The verdict was capped and the code loop stepped back;
// convergence is tested before the cap, and a clean round converges.
func TestRoastCleanFinalRoundAtTheCapConverges(t *testing.T) {
	t.Parallel()
	cov := RoastCoverage{ReadinessComplete: true, RejectedFindings: 1, UnjudgedFindings: 2, OpenConfirmed: 2}
	if v := roastVerdict(RoastInput{Iteration: 3, Cap: 3}, false, cov); v != Converged {
		t.Errorf("clean round 3 of 3: verdict %v, want converged", v)
	}
	// The same round with a finding of its own confirmed is capped.
	cov.RoundConfirmed = 1
	if v := roastVerdict(RoastInput{Iteration: 3, Cap: 3}, false, cov); v != Capped {
		t.Errorf("round 3 of 3 confirming a finding: verdict %v, want capped", v)
	}
	// Clean is not enough on a degraded or low-coverage round.
	cov.RoundConfirmed = 0
	if v := roastVerdict(RoastInput{Iteration: 3, Cap: 3}, true, cov); v != Degraded {
		t.Errorf("degraded clean round: %v", v)
	}
	cov.LowCoverage = true
	if v := roastVerdict(RoastInput{Iteration: 3, Cap: 3}, false, cov); v != Capped {
		t.Errorf("low-coverage clean round: %v, want capped", v)
	}
}

// The recorded round itself: RoastRouteCoverage's output at seq 7860 of
// bl-sonnet's journal (RoastCode#3, cap 3), recomputed under the current rule,
// now converges where the run went capped at seq 7890.
func TestBlSonnetRoastCode3Converges(t *testing.T) {
	t.Parallel()
	const recorded = `{"blocking":0,"confirmedFindings":0,"converged":false,"lowCoverage":false,"notVerifiedCount":0,"openConfirmed":2,"overflowedFindings":0,"panelCapped":false,"qualifiers":null,"readinessComplete":true,"rejectedFindings":1,"unjudgedFindings":2}`
	var cov RoastCoverage
	if err := json.Unmarshal([]byte(recorded), &cov); err != nil {
		t.Fatal(err)
	}
	cov.RoundConfirmed = cov.ConfirmedFindings // the reviewed scope held every finding of the round (none)
	if v := roastVerdict(RoastInput{Iteration: 3, Cap: 3}, false, cov); v != Converged {
		t.Errorf("bl-sonnet RoastCode#3: verdict %v, want converged", v)
	}
}

// The evidence path (wf-impl design roast round 2): no Blocking, readiness
// complete, nine Should-fix findings confirmed and none applied. The old rule
// read only cov.Blocking and stamped it converged, so design routed past the
// fix step; the open-confirmed set now holds it open.
func TestRoastRoundTwoWithOpenConfirmedDoesNotConverge(t *testing.T) {
	t.Parallel()
	items, j := openRound(9)
	cov := RoastCoverage{ReadinessComplete: true}
	tallyJudges(&cov, j)
	cov.RoundConfirmed = len(judgedConfirmed(items, j))
	cov.OpenConfirmed = len(openConfirmed(judgedConfirmed(items, j), FindingDisposition{}))
	if cov.Blocking != 0 || cov.OpenConfirmed != 9 {
		t.Fatalf("blocking %d, open %d; want 0, 9", cov.Blocking, cov.OpenConfirmed)
	}
	if roastConverged(RoastInput{Iteration: 2}, false, cov) {
		t.Error("round 2 with nine open confirmed findings converged")
	}
	if v := roastVerdict(RoastInput{Iteration: 2, Cap: 3}, false, cov); v != NotConverged {
		t.Errorf("verdict %v, want not-converged", v)
	}
	// One confirmed finding unapplied is enough.
	items, j = openRound(1)
	cov = RoastCoverage{ReadinessComplete: true, RoundConfirmed: 1, OpenConfirmed: len(openConfirmed(judgedConfirmed(items, j), FindingDisposition{}))}
	if roastConverged(RoastInput{Iteration: 2}, false, cov) {
		t.Error("round 2 with one open confirmed finding converged")
	}
}

// The evidence path end to end, design and code mode: round 2, readiness
// complete, no Blocking, the panel confirms a Should-fix and nothing applied or
// deferred it. The round is not converged and routes to the fix step. A fixer's
// typed result naming it applied does not close it while the panel confirms it
// again; a panel that refutes it this round does converge.
func TestRoastRoundTwoOpenConfirmedScripted(t *testing.T) {
	for _, mode := range []struct {
		name   string
		roster string
		in     func() RoastInput
		key    string
		run    func(*roastRun, bool) *wftest.Trace
	}{
		{"code", "correctness", func() RoastInput { return prInput(2) }, prRoundKey, func(r *roastRun, confirmed bool) *wftest.Trace {
			return r.run(prRound(panelSteps(true, false, confirmed), okReport)...)
		}},
		{"design", "premortem", func() RoastInput { return designInput(2) }, designRoundKey, func(r *roastRun, confirmed bool) *wftest.Trace {
			return r.run(designRoundWith(panelSteps(true, false, confirmed), okReport)...)
		}},
	} {
		tr := mode.run(newRoastRun(t, mode.in(), []string{mode.roster}, readyOK, false), true)
		if !routed(tr, "super-roast/RoastNotConverged") || routed(tr, "super-roast/RoastConverged") {
			t.Errorf("%s: an unapplied confirmed finding must not converge: route %v", mode.name, tr.Route())
		}
		// Settled explicitly, but the panel confirms it again this round: still open.
		tr = mode.run(newRoastRun(t, settledByFix(mode.in(), mode.key), []string{mode.roster}, readyOK, false), true)
		if !routed(tr, "super-roast/RoastNotConverged") || routed(tr, "super-roast/RoastConverged") {
			t.Errorf("%s: a re-confirmed applied finding must stay open: route %v", mode.name, tr.Route())
		}
		// Settled and not confirmed again: it leaves the open set.
		tr = mode.run(newRoastRun(t, settledByFix(mode.in(), mode.key), []string{mode.roster}, readyOK, false), false)
		if !routed(tr, "super-roast/RoastConverged") {
			t.Errorf("%s: the applied finding must leave the open set: route %v", mode.name, tr.Route())
		}
	}
}

// roastResultOf is the super-roast child's typed result in a roast-harness trace.
func roastResultOf(t *testing.T, tr *wftest.Trace) RoastResult {
	t.Helper()
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalChildSettled {
			continue
		}
		var d wf.ChildSettledData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.State != "rhSub" {
			continue
		}
		var res RoastResult
		if err := tr.DecodeValue(d.Result, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	t.Fatal("the roast child never ended")
	return RoastResult{}
}

// Two real rounds, design and code mode, through the fix loop's path: round 1
// confirms a Should-fix; its result's record plus the fixer's typed result
// (design fixOut, the code loop's drained fix beads) is round 2's
// Disposition, as design.go and superauto.go build it; round 2 confirms
// nothing. Applied: round 2 converges and Open issues is empty. Not applied:
// round 2, clean, still converges (fix-loop-depth §8) and the round-1 finding
// is in Open issues.
func TestRoastFixedFindingAcrossRounds(t *testing.T) {
	type mode struct {
		name, roster string
		in           func(round int) RoastInput
		round1       func(RoastReportResult) []wftest.Step
		quiet        []wftest.Step // round 2: the panel rejects the one judged finding
		finding      ReportFinding
		fixer        func(applied bool, key string) FindingDisposition
	}
	reject := panelSteps(false, false, false)[:2]
	modes := []mode{
		{"code", "correctness", prInput, func(rep RoastReportResult) []wftest.Step { return prRound(panelSteps(true, false, true), rep) },
			prRound(reject, okReport), ReportFinding{Severity: "Should-fix", Location: "a.go:1; b.go:2", Claim: "claim a", Evidence: "evidence a"},
			func(applied bool, key string) FindingDisposition {
				outcome := CodeStalledOutcome
				if applied {
					outcome = CodeDrainedOutcome
				}
				return codeFixSettlement(topFixBeads{Items: []topPunchItem{{Key: key, Title: key}}}, outcome, landedEvidence(key), 1)
			}},
		{"design", "premortem", designInput, designRound,
			designRoundWith(reject, okReport), ReportFinding{Severity: "Should-fix", Location: "a.go:1", Claim: "claim a", Evidence: "evidence a"},
			func(applied bool, key string) FindingDisposition {
				// The design fixer reports the finding by its ledger ID
				// (sw-nnj7); the settlement carries the key only that entry holds.
				l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{RoastFindingInput("a.go:1", "claim a", "Should-fix")})
				if !applied {
					return fixOut{Fixed: true}.settlement(l)
				}
				return fixOut{Fixed: true, Applied: []string{l.Entries[0].ID}}.settlement(l)
			}},
	}
	for _, m := range modes {
		rep1 := okReport
		rep1.Verdict = "Should-fix"
		rep1.Confirmed = []ReportFinding{m.finding}
		tr := newRoastRun(t, m.in(1), []string{m.roster}, readyOK, false).run(m.round1(rep1)...)
		res1 := roastResultOf(t, tr)
		key := roastFindingKey(m.finding)
		if len(res1.Disposition.Confirmed) != 1 || roastFindingKey(res1.Disposition.Confirmed[0]) != key {
			t.Fatalf("%s: round 1 record %+v, want the reporter's finding %q", m.name, res1.Disposition, key)
		}
		for _, applied := range []bool{true, false} {
			in := m.in(2)
			in.Disposition = res1.Disposition.merge(m.fixer(applied, key))
			tr := newRoastRun(t, in, []string{m.roster}, readyOK, false).run(m.quiet...)
			res2 := roastResultOf(t, tr)
			open := openConfirmedFindings([]RoastReportResult{okReport}, res2.Disposition)
			report := composeReport(ReportInput{Roasts: []RoastReportResult{okReport}, Disposition: res2.Disposition})
			if applied {
				if !routed(tr, "super-roast/RoastConverged") {
					t.Errorf("%s: the applied finding kept round 2 open: route %v", m.name, tr.Route())
				}
				if len(open) != 0 || strings.Contains(report, "claim a") {
					t.Errorf("%s: Open issues lists the applied finding: %+v\n%s", m.name, open, report)
				}
				continue
			}
			// A clean round converges even with the round-1 finding unapplied
			// (fix-loop-depth §8); the finding stays open, for the loop's ledger
			// exit and in the report's Open issues.
			if !routed(tr, "super-roast/RoastConverged") {
				t.Errorf("%s: a clean round 2 with an unapplied round-1 finding did not converge: route %v", m.name, tr.Route())
			}
			if len(open) != 1 || !strings.Contains(report, "claim a ("+m.finding.Location+")") {
				t.Errorf("%s: Open issues lacks the unapplied finding: %+v\n%s", m.name, open, report)
			}
		}
	}
}

func TestOpenConfirmedLeavesWhenAppliedOrDeferred(t *testing.T) {
	t.Parallel()
	fs := []ReportFinding{
		{Severity: "Should-fix", Location: "a.go:1", Claim: "applied"},
		{Severity: "Should-fix", Location: "b.go:2", Claim: "deferred"},
		{Severity: "Blocking", Location: "c.go:3", Claim: "open"},
		{Severity: "Nit", Location: "d.go:4", Claim: "nit"},
		{Severity: "Should-fix", Location: ReviewExcludes[1] + "/x.md:1", Paths: repoPaths(".superpowers/x.md"), Claim: "excluded"},
	}
	d := FindingDisposition{Confirmed: fs, Applied: []string{"[Should-fix] a.go:1"}, Deferred: []string{"[Should-fix] b.go:2"}}
	got := openConfirmed(nil, d)
	if len(got) != 2 || got[0].Claim != "open" || got[1].Claim != "nit" {
		t.Fatalf("open = %+v, want the unsettled Blocking and Nit findings", got)
	}
	if n := len(openConfirmed(fs, FindingDisposition{})); n != 4 {
		t.Errorf("no disposition: %d open, want 4 (only the excluded path dropped)", n)
	}
	// An applied key the current round's panel confirmed again is open; a deferred one stays deferred.
	dSettled := FindingDisposition{Applied: d.Applied, Deferred: d.Deferred}
	if n := len(openConfirmed(fs, dSettled)); n != 3 {
		t.Errorf("re-confirmed settled keys: %d open, want 3 (the deferred one left)", n)
	}
	// Both readers share the one function: an earlier round's confirmation is carried (settled
	// leaves), the last round's is current (settled stays).
	if r := openConfirmedFindings([]RoastReportResult{{Confirmed: fs}, {}}, dSettled); !reflect.DeepEqual(r, got) {
		t.Errorf("report input = %+v, want the same set %+v", r, got)
	}
	if r := openConfirmedFindings([]RoastReportResult{{}, {Confirmed: fs[:2]}}, dSettled); len(r) != 1 || r[0].Claim != "applied" {
		t.Errorf("report input with the settled keys re-confirmed in the last round = %+v, want only the applied one open", r)
	}
	// Settled findings let a clean round 2 converge.
	settled := FindingDisposition{Confirmed: fs[:2], Applied: d.Applied, Deferred: d.Deferred}
	cov := RoastCoverage{ReadinessComplete: true, OpenConfirmed: len(openConfirmed(nil, settled))}
	if !roastConverged(RoastInput{Iteration: 2}, false, cov) {
		t.Error("all confirmed findings settled, round 2 did not converge")
	}
}

func TestSeatVotesLost(t *testing.T) {
	t.Parallel()
	mk := func(ins ...wf.Instance[RoastSeatVote]) wf.MapResult[string, RoastSeatVote] {
		m := map[string]wf.Instance[RoastSeatVote]{}
		for i, in := range ins {
			m[string(rune('a'+i))] = in
		}
		return wf.MapResult[string, RoastSeatVote]{Items: m}
	}
	ok := wf.Instance[RoastSeatVote]{Class: wf.Accepted}
	if seatVotesLost(mk(ok, ok, ok)) {
		t.Error("all accepted: votes reported lost")
	}
	if !seatVotesLost(mk(ok, wf.Instance[RoastSeatVote]{Class: wf.Unavailable}, ok)) {
		t.Error("unavailable seat: vote not reported lost")
	}
	if !seatVotesLost(mk(ok, wf.Instance[RoastSeatVote]{BudgetStopped: true}, ok)) {
		t.Error("budget-stopped seat: vote not reported lost")
	}
}

func TestTallyJudges(t *testing.T) {
	t.Parallel()
	j := wf.MapResult[string, RoastPanelVerdict]{Items: map[string]wf.Instance[RoastPanelVerdict]{
		"a": {Result: RoastPanelVerdict{Confirmed: true}, Class: wf.Accepted},
		"b": {Result: RoastPanelVerdict{NotVerified: true}, Class: wf.Accepted},
		"c": {Class: wf.Accepted},
		"d": {BudgetStopped: true},
	}}
	var cov RoastCoverage
	tallyJudges(&cov, j)
	if cov.ConfirmedFindings != 1 || cov.NotVerifiedCount != 2 || cov.RejectedFindings != 1 {
		t.Errorf("tally = confirmed %d, notVerified %d, rejected %d; want 1, 2, 1",
			cov.ConfirmedFindings, cov.NotVerifiedCount, cov.RejectedFindings)
	}
}

// ---------------------------------------------------------------- scripted runs
//
// The scripted-run tests drive the real Engine through wftest. Roast is a
// child definition, so a harness parent supplies its RoastInput through a Sub
// and maps its four exits. Prompts live in an args JSON written to a temp
// directory the test runs in; the world serves the git and fsx reads from that
// directory.

type (
	rhSub          struct{}
	rhConverged    struct{}
	rhNotConverged struct{}
	rhCapped       struct{}
	rhDegraded     struct{}
)

func roastHarness(in RoastInput) *wf.Def {
	d := wf.New("roast-harness")
	sub := wf.NewSub[rhSub](d, Roast(), func(wf.Ctx) RoastInput { return in })
	conv := wf.NewTerminal[rhConverged](d, wf.Success)
	notConv := wf.NewTerminal[rhNotConverged](d, wf.Success)
	capped := wf.NewTerminal[rhCapped](d, wf.Stopped)
	degraded := wf.NewTerminal[rhDegraded](d, wf.Stopped)
	sub.Exits(
		wf.OnExit[RoastConverged](sub.To(conv, "converged")),
		wf.OnExit[RoastNotConverged](sub.To(notConv, "not converged")),
		wf.OnExit[RoastCapped](sub.To(capped, "capped")),
		wf.OnExit[RoastDegraded](sub.To(degraded, "degraded")))
	return d
}

// roastRun is one scripted super-roast round.
type roastRun struct {
	t *testing.T
	// params are run parameters over the harness defaults.
	params map[string]string
	in     RoastInput
	args   map[string]any
	world  *wftest.World
	// assembled is what the PR round's mechanical assembler relays; run
	// answers the RoastAssembler instruction with it ahead of the other steps.
	assembled   RoastAssembled
	assemblyDir string
	// dirty is what git status reports for the design round's worktree.
	dirty []string
	// diff is what the standalone range read (git diff --name-only) answers; the
	// zero value is a clean one-file range.
	diff *wf.RunResult
	// noAssembler skips the RoastAssembler answer (the round never issues it).
	noAssembler bool
	// onGlob, when set, runs before every fsx.glob read answers, so a test can
	// grow the findings file set while the judges run.
	onGlob func()
	// beforeRead, when set, runs before every fsx.read_json read answers, so a
	// test can write the file a stand-in agent was told to write.
	beforeRead func()
	// skills is the explicit asset root used by this simulation. Tests may
	// overwrite prompt files to exercise their contents.
	skills string
	// reads records every observation the world answers, for tests that pin
	// what a route reads.
	reads []wf.ObservationDesc
}

const roastTestSlug = "s1"

// newRoastRun writes the round's args JSON (and the report the reporter would
// write, unless noReport) under a temp directory, makes it the working
// directory and returns the run. roster is the core lanes (PR) or lenses
// (design) the args name.
func newRoastRun(t *testing.T, in RoastInput, roster []string, ready map[string]any, noReport bool) *roastRun {
	t.Helper()
	return newRoastRunIn(t, t.TempDir(), in, roster, ready, noReport)
}

// newRoastRunIn is newRoastRun in a given working directory, so repeated
// runs (the fuzz driver's replays) share the assembled dir's path.
func newRoastRunIn(t *testing.T, dir string, in RoastInput, roster []string, ready map[string]any, noReport bool) *roastRun {
	t.Helper()
	t.Chdir(dir)
	return newRoastRunWithAssets(t, in, roster, ready, noReport, fixtureAssets(t))
}

func newRoastRunWithAssets(t *testing.T, in RoastInput, roster []string, ready map[string]any, noReport bool, assets string) *roastRun {
	t.Helper()
	return newRoastRunWithRecords(t, in, roster, ready, noReport, assets, "records")
}

func roastFixtureArgs(in RoastInput, roster []string, ready map[string]any) map[string]any {
	scouts := map[string]any{}
	for _, n := range append(slices.Clone(PRLanes), DesignLenses...) {
		if n == "regression" && in.Iteration == 1 {
			continue // real assemble-args adds the regression prompt from round 2
		}
		text := "SCOUT " + n + " prior: {{PRIOR_REPORT}}"
		if len(in.Delta) > 0 || in.Cycle != nil {
			text += " sections: {{REVIEW_SECTIONS}}"
		}
		scouts[n] = text
	}
	seats := map[string]any{}
	for _, n := range JudgeSeats {
		prompt := "SEAT " + n + " judges: {{FINDING_JSON}}"
		if in.Mode == ModePR {
			prompt += " | coverage: {{COVERAGE_DISPOSITIONS}} | task coverage: {{TASK_COVERAGE_DISPOSITIONS}}"
		}
		seats[n] = prompt
	}
	key := "coreLanes"
	if in.Mode == ModeDesign {
		key = "coreLenses"
	}
	prompts := map[string]any{
		"triage": "TRIAGE PROMPT {{AMEND_SCOPE}}", "scouts": scouts, "seats": seats,
		"dedupe": "DEDUPE PROMPT {{FINDINGS_JSON}} | candidates {{LEDGER_CANDIDATES_JSON}} | mode {{MODE}} | {{PRIOR_REPORT}}",
		"reporter": "REPORTER {{PACKETS_JSON}} | {{PROFILE}} | mode {{MODE}} | iteration {{ITERATION}} | inputs {{INPUTS}} | " +
			"{{COVERAGE_JSON}} | {{PRIOR_REPORT}} | {{PUNCH_LISTED}} | unlanded [{{UNLANDED}}] | {{COVERAGE_LINE}} | {{SEAT_AGREEMENT}} | " +
			"the literal text {{INDEPENDENCE}}",
	}
	if in.Mode == ModeDesign { // real assemble-args emits the domain template in design mode only
		prompts["scoutDomainTemplate"] = "DOMAIN-TEMPLATE category domain:{{DOMAIN}} prior: {{PRIOR_REPORT}}"
	}
	args := map[string]any{
		"mode": string(in.Mode), "profile": "PROFILE-TEXT", "priorReport": "PRIOR-REPORT-TEXT", "punchListed": "",
		"prompts": prompts,
		"config":  map[string]any{key: roster},
	}
	if ready != nil {
		args["reviewReadiness"] = ready
	}
	return args
}

func newRoastRunWithRecords(t *testing.T, in RoastInput, roster []string, ready map[string]any, noReport bool, assets, base string) *roastRun {
	t.Helper()
	args := roastFixtureArgs(in, roster, ready)
	stem := roastTestSlug + "-roast-" + string(in.Mode) + "-" + itoa(in.Iteration)
	write := func(name string, data []byte) {
		if err := os.MkdirAll(filepath.Dir(filepath.Join(base, name)), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(base, name), data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	b, _ := json.Marshal(args)
	write(stem+"-args.json", b)
	if !noReport {
		write(stem+".md", []byte("# report\n"))
	}
	// The selection file the assembler's relayed dir points at.
	sel, _ := json.Marshal(RoastSelection{Status: "complete", Base: "basesha", Head: "headsha", Gaps: []string{}})
	// dispatch-text's assembly directory: <ledger dir>/assembled/roast-code-<run tag>-r<round>.
	asmRel := filepath.Join(base, "sdd", "-plan", "assembled", "roast-code-tag1-r"+itoa(in.Iteration))
	if err := os.MkdirAll(asmRel, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(asmRel, "review-inputs.json"), sel, 0o644); err != nil {
		t.Fatal(err)
	}
	asmDir, _ := filepath.Abs(asmRel) // the assembler relays its OUT_DIR as given: absolute
	w := newGateWorld()
	rr := &roastRun{t: t, in: in, skills: assets, args: args, world: w, assemblyDir: asmDir, assembled: RoastAssembled{Fits: "yes"}}
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		path, _ := d.Args["path"].(string)
		rr.reads = append(rr.reads, d)
		switch d.Adapter + "." + d.Op {
		case "git.rev_parse":
			return json.RawMessage(`"headsha"`), true
		case "git.merge_base":
			return json.RawMessage(`"basesha"`), true
		case "shell.run":
			res := wf.RunResult{Stdout: "go/x.go\n"}
			if argv, _ := d.Args["argv"].([]any); len(argv) == 5 && argv[2] == receiptReadScript {
				// A receipt read (the ledger, the spec): cat of the file, empty when absent.
				b, _ := os.ReadFile(fmt.Sprint(argv[4]))
				res = wf.RunResult{Stdout: string(b)}
			}
			if rr.diff != nil {
				res = *rr.diff
			}
			out, _ := json.Marshal(res)
			return out, true
		case "git.head":
			return json.RawMessage(`"headsha"`), true
		case "git.diff_names":
			return json.RawMessage(`["go/x.go"]`), true
		case "git.status":
			out, _ := json.Marshal(map[string]any{"Clean": len(rr.dirty) == 0, "Paths": append([]string{}, rr.dirty...)})
			return out, true
		case "fsx.exists":
			_, err := os.Stat(path)
			return json.RawMessage(map[bool]string{true: "true", false: "false"}[err == nil]), true
		case "fsx.glob":
			if rr.onGlob != nil {
				rr.onGlob()
			}
			// As fsx/runtime.go's glob: regular files matching the pattern, sorted.
			dir, _ := d.Args["dir"].(string)
			pattern, _ := d.Args["pattern"].(string)
			ents, _ := os.ReadDir(dir) // an absent dir is an empty set
			files := []fsx.File{}
			for _, e := range ents {
				if ok, _ := filepath.Match(pattern, e.Name()); ok && e.Type().IsRegular() {
					files = append(files, fsx.File{Name: e.Name(), Path: filepath.Join(dir, e.Name())})
				}
			}
			out, _ := json.Marshal(files)
			return out, true
		case "fsx.read_json":
			if rr.beforeRead != nil {
				rr.beforeRead()
			}
			data, err := os.ReadFile(path)
			if err != nil {
				return nil, false
			}
			var doc any
			if json.Unmarshal(data, &doc) != nil {
				return nil, false
			}
			ptr, _ := d.Args["pointer"].(string)
			for _, tok := range strings.Split(strings.TrimPrefix(ptr, "/"), "/") {
				if tok == "" {
					continue
				}
				m, ok := doc.(map[string]any)
				if !ok {
					return nil, false
				}
				if doc, ok = m[tok]; !ok {
					return nil, false
				}
			}
			out, _ := json.Marshal(doc)
			return out, true
		}
		return nil, false
	})
	// The findings, report and ledger writers are real scripts: run them so the files land on disk.
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Adapter != "shell" || e.Op != "run" {
			return
		}
		var argv []string
		switch v := e.Args["argv"].(type) {
		case []string:
			argv = v
		case []any:
			for _, a := range v {
				argv = append(argv, fmt.Sprint(a))
			}
		}
		if len(argv) > 3 && (argv[3] == "roast-write-findings" || argv[3] == "roast-write-report" || argv[3] == "coverage-file") {
			cmd := exec.Command(argv[0], argv[1:]...)
			if in, ok := e.Args["stdin"].(string); ok {
				cmd.Stdin = strings.NewReader(in)
			}
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Errorf("%s: %v\n%s", argv[3], err, out)
			}
		}
	})
	return rr
}

func itoa(n int) string { b, _ := json.Marshal(n); return string(b) }

func (r *roastRun) run(steps ...wftest.Step) *wftest.Trace {
	if r.in.Mode == ModePR && !r.noAssembler {
		// A refused assembly (no fits outcome) spends its attempt only after the open resubmissions.
		n := 1
		if r.assembled.Fits == "" {
			n = refusedSubmissions
		}
		for range n {
			steps = append([]wftest.Step{wftest.SubmitAt("RoastAssembler", r.assembled)}, steps...)
		}
	}
	params := map[string]string{"slug": roastTestSlug, "runTag": "tag1", "coordinatorSource": "none: test run", "records": "records", "workdir": ".", "integrationWorktree": ".", "base": "main"}
	for k, v := range r.params {
		params[k] = v
	}
	return wftest.New(roastHarness(r.in), wftest.WithAssets(r.skills), wftest.WithParams(params),
		wftest.WithWorld(r.world), wftest.WithTB(r.t)).Run(steps...)
}

// issued lists the instructions the engine issued for a state, in order.
func issued(t *testing.T, tr *wftest.Trace, state string) []wf.InstructionIssuedData {
	t.Helper()
	var out []wf.InstructionIssuedData
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalInstructionIssued && rec.State == state {
			var d wf.InstructionIssuedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			out = append(out, d)
		}
	}
	return out
}

func mustContain(t *testing.T, what, text string, wants ...string) {
	t.Helper()
	for _, w := range wants {
		if !strings.Contains(text, w) {
			t.Errorf("%s lacks %q:\n%s", what, w, text)
		}
	}
}

func routed(tr *wftest.Trace, state string) bool { return slices.Contains(tr.Route(), state) }

var (
	// Scout findings in the 6.8 shape: no id, no severity.
	sfA = RoastScoutFinding{Claim: "claim a", Location: "a.go:1", Category: "x", Evidence: "evidence a"}
	sfB = RoastScoutFinding{Claim: "claim b", Location: "b.go:2", Category: "x", Evidence: "evidence b"}
	sfC = RoastScoutFinding{Claim: "claim c", Location: "c.go:3", Category: "x", Evidence: "evidence c"}
	sfD = RoastScoutFinding{Claim: "claim d", Location: "a.go:1", Category: "x", Evidence: "evidence d"}
)

// groupOf is a dedupe answer of the given groups.
func groupOf(gs ...RoastDedupeGroup) RoastDedupeGroups { return RoastDedupeGroups{Groups: gs} }

// group is one dedupe group over raw ids.
func group(sev string, rank int, ids ...int) RoastDedupeGroup {
	return RoastDedupeGroup{IDs: ids, SuggestedSeverity: RoastSeverity(sev), Rank: rank}
}

// panelSteps scripts ground, reproduce, and a conditional refute tiebreak.
func panelSteps(ground, reproduce, refute bool) []wftest.Step {
	return panelStepsAt("Should-fix", ground, reproduce, refute)
}

// panelStepsAt scripts one panel whose confirming seats rate the finding sev.
func panelStepsAt(sev string, ground, reproduce, refute bool) []wftest.Step {
	vote := func(confirm bool) RoastSeatVote {
		if confirm {
			return RoastSeatVote{Verdict: "CONFIRM", Severity: sev, Evidence: "seat evidence"}
		}
		return RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "seat evidence"}
	}
	return []wftest.Step{
		seatStep(vote(ground)),
		seatStep(vote(reproduce)),
		seatStep(vote(refute)),
	}
}

func prInput(round int) RoastInput {
	return RoastInput{Mode: ModePR, Source: SourceCodeRoast, Head: "feat", Iteration: round, Cap: 3,
		Prior: wf.Ref[RoastReport]{Path: "docs/prior.md"}}
}

// The keys the scripted rounds' panels confirm (roastFindingKey): prRound
// dedupes sfA and sfB into one finding; designRound and single-scout rounds
// confirm sfA alone.
const (
	prRoundKey     = "[Should-fix] a.go:1; b.go:2"
	sfAKey         = "[Should-fix] a.go:1"
	designRoundKey = sfAKey
)

// settledByFix is in with keys a previous round's fix pass applied, through
// that loop's typed fixer result: design's fixOut, or the code loop's filed
// fix beads once the code launch drained. A round-2 fixture that re-confirms
// such a finding can converge; each caller names its own keys.
func settledByFix(in RoastInput, keys ...string) RoastInput {
	if in.Mode == ModeDesign {
		in.Disposition = in.Disposition.merge(fixOut{Fixed: true, Applied: keys}.settlement(Ledger{}))
		return in
	}
	var fb topFixBeads
	for _, k := range keys {
		fb.Items = append(fb.Items, topPunchItem{Key: k, Title: k})
	}
	in.Disposition = in.Disposition.merge(codeFixSettlement(fb, CodeDrainedOutcome, landedEvidence(keys...), 1))
	return in
}

var readyOK = map[string]any{"coverage": "complete", "provenance": "available", "basis": "captured diff"}

// prRound scripts a PR round with one core lane (correctness), one triage
// lane (security), two raw findings deduped into f1, and a panel.
// okReport is a reporter answer with nothing confirmed.
var okReport = RoastReportResult{Verdict: "clean", Qualifiers: []string{}, Confirmed: []ReportFinding{}, Rejected: []string{}, Nits: []string{},
	Escalations: []string{}, SeatAgreement: "unavailable"}

func prRound(panel []wftest.Step, report RoastReportResult) []wftest.Step {
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfB}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0, 1))),
	}
	steps = append(steps, panel...)
	return append(steps, wftest.SubmitAt("RoastReporter", report))
}

func TestRoastPRConverged(t *testing.T) {
	// Round 2's panel refutes the finding the previous fix pass applied.
	r := newRoastRun(t, settledByFix(prInput(2), prRoundKey), []string{"correctness"}, readyOK, false)
	tr := r.run(prRound(panelSteps(true, false, false), okReport)...)
	if !routed(tr, "super-roast/RoastConverged") || routed(tr, "super-roast/RoastNotConverged") {
		t.Fatalf("route %v does not end in RoastConverged", tr.Route())
	}
	// Model hints of the 6.8 config.models, per agent.
	for state, model := range map[string]string{"RoastTriage": "sonnet", "RoastScoutRun": "opus",
		"RoastDedupe": "fable", "RoastSeatJudge": "sonnet", "RoastReporter": "fable"} {
		got := issued(t, tr, state)
		if len(got) == 0 {
			t.Errorf("%s: no instruction issued", state)
		}
		for _, in := range got {
			if in.Dispatch.Model != model {
				t.Errorf("%s: model %q, want %q", state, in.Dispatch.Model, model)
			}
		}
	}
	// The assemble-args call: PR source flags, the args path, and the prior report.
	line := strings.Join(shellArgv(r.world, "assemble-args"), " ")
	mustContain(t, "assemble-args argv", line, "--mode pr", "--inputs headsha vs basesha", "--iteration 2",
		"--out "+absoluteTestPath(t, "records/s1-roast-pr-2-args.json"), "--repo . --base basesha --head headsha",
		"--prior-report "+absoluteTestPath(t, "docs/prior.md"))
	// The dispatch-text call that precedes it: this round's captured range.
	mustContain(t, "dispatch-text argv", strings.Join(shellArgv(r.world, "dispatch-text"), " "),
		"--ledger "+absoluteTestPath(t, "records/sdd/-plan/progress.md"), "--run-tag tag1",
		"--out "+absoluteTestPath(t, "records/s1-roast-pr-2-assemble.md"), "assemble --consumer roast-code --instance r2",
		"--base basesha --head headsha") // the captured commits, never the input ref or the base branch param
}

// shellArgv is the argv of the first shell effect whose script is name, or nil.
func shellArgv(w *wftest.World, name string) []string {
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "shell" {
			continue
		}
		var argv []string
		for _, a := range e.Args["argv"].([]any) {
			argv = append(argv, a.(string))
		}
		if len(argv) > 1 && strings.HasSuffix(argv[1], "/"+name) {
			return argv
		}
	}
	return nil
}

// roundFindingsDir is the findings directory of the PR test round (round 2).
func roundFindingsDir() string {
	return filepath.Join("records", roastTestSlug+"-roast-pr-2", "findings")
}

// writerEffects is the keyed findings-writer effects the journal holds.
func writerEffects(w *wftest.World) []wf.ExternalEffect {
	var out []wf.ExternalEffect
	for _, e := range wftest.Applied(w) {
		if argv := argvString(e); e.Adapter == "shell" && strings.Contains(argv, "roast-write-findings") {
			out = append(out, e)
		}
	}
	return out
}

func TestRoastWriterWritesOneFilePerFinding(t *testing.T) {
	// Re-confirms the finding the previous fix pass applied; this test is not about the open set.
	r := newRoastRun(t, settledByFix(prInput(2), prRoundKey), []string{"correctness"}, readyOK, false)
	tr := r.run(prRound(panelSteps(true, false, false), okReport)...)
	if !routed(tr, "super-roast/RoastWriteFindings") || !routed(tr, "super-roast/RoastConverged") {
		t.Fatalf("route %v", tr.Route())
	}
	data, err := os.ReadFile(filepath.Join(roundFindingsDir(), "f000000001.json"))
	if err != nil {
		t.Fatal(err)
	}
	var f RoastFinding
	if err := json.Unmarshal(data, &f); err != nil {
		t.Fatal(err)
	}
	if f.ID != "f1" || f.Claim != "claim a" {
		t.Errorf("findings/f1.json holds %+v, want f1 with the merged group's first claim", f)
	}
	ents, _ := os.ReadDir(roundFindingsDir())
	if len(ents) != 1 {
		t.Errorf("%d entries in the findings dir, want exactly f1.json (no temp leftovers)", len(ents))
	}
	var keyed bool
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalEffectIntent && rec.State == "RoastWriteFindings" && strings.Contains(string(rec.Data), "roast-write-findings") {
			keyed = strings.Contains(string(rec.Data), roastTestSlug)
		}
	}
	if !keyed {
		t.Errorf("the writer's effect_intent carries no key naming the round")
	}
	// The payload travels on stdin, never in argv: argv holds paths only.
	w := writerEffects(r.world)
	if len(w) != 1 {
		t.Fatalf("%d writer effects, want 1", len(w))
	}
	if argv := argvString(w[0]); strings.Contains(argv, "claim a") || strings.Contains(argv, "evidence a") {
		t.Errorf("writer argv carries the findings payload: %.200s", argv)
	}
	if in, _ := w[0].Args["stdin"].(string); !strings.Contains(in, "f000000001\t{") || !strings.Contains(in, "claim a") {
		t.Errorf("writer stdin = %q, want the f1 line with the merged claim", in)
	}
}

// writeFindings runs the writer script on dir with stdin as its payload.
func writeFindings(t *testing.T, dir, stdin string) {
	t.Helper()
	cmd := exec.Command("bash", "-c", roastWriteFindingsScript, "roast-write-findings", dir)
	cmd.Stdin = strings.NewReader(stdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("writer script: %v: %s", err, out)
	}
}

// A second write for the same round with fewer findings leaves exactly the new
// files: the findings of an earlier run do not outlive it. Files that are not
// f*.json are not the writer's to remove.
func TestRoastWriterRemovesStaleFindings(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "findings")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "notes.txt"), []byte("keep"), 0o644); err != nil {
		t.Fatal(err)
	}
	writeFindings(t, dir, "f1\t{\"id\":\"f1\",\"v\":1}\nf2\t{}\nf3\t{}\n")
	writeFindings(t, dir, "f1\t{\"id\":\"f1\",\"v\":2}\n")
	ents, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	var names []string
	for _, e := range ents {
		names = append(names, e.Name())
	}
	if want := []string{"f1.json", "notes.txt"}; !slices.Equal(names, want) {
		t.Errorf("findings dir holds %v, want %v", names, want)
	}
	if b, _ := os.ReadFile(filepath.Join(dir, "f1.json")); !strings.Contains(string(b), `"v":2`) {
		t.Errorf("f1.json = %q, want the second write's content", b)
	}
	// Idempotent: the same input again changes nothing.
	writeFindings(t, dir, "f1\t{\"id\":\"f1\",\"v\":2}\n")
	if ents, _ := os.ReadDir(dir); len(ents) != 2 {
		t.Errorf("%d entries after the repeat write, want 2", len(ents))
	}
}

// A findings file left by an earlier run of the same round is removed by the
// writer before RoastJudges globs, so no panel is handed out for it.
func TestRoastJudgesIgnoreStaleFindings(t *testing.T) {
	// Re-confirms the finding the previous fix pass applied; this test is not about the open set.
	r := newRoastRun(t, settledByFix(prInput(2), prRoundKey), []string{"correctness"}, readyOK, false)
	if err := os.MkdirAll(roundFindingsDir(), 0o755); err != nil {
		t.Fatal(err)
	}
	stale, _ := json.Marshal(RoastFinding{ID: "f7", Claim: "stale claim"})
	if err := os.WriteFile(filepath.Join(roundFindingsDir(), "f7.json"), stale, 0o644); err != nil {
		t.Fatal(err)
	}
	tr := r.run(prRound(panelSteps(true, false, false), okReport)...)
	if !routed(tr, "super-roast/RoastConverged") {
		t.Fatalf("route %v", tr.Route())
	}
	if _, err := os.Stat(filepath.Join(roundFindingsDir(), "f7.json")); !os.IsNotExist(err) {
		t.Errorf("stale f7.json survived the writer: %v", err)
	}
	if n := len(issued(t, tr, "RoastSeatJudge")); n != 3 {
		t.Errorf("%d seat instructions, want 3 (f1 only, none for the stale f7)", n)
	}
	panels := 0
	for _, record := range tr.Journal() {
		if record.Kind != wf.JournalChildSpawned {
			continue
		}
		var spawned wf.ChildSpawnedData
		if err := json.Unmarshal(record.Data, &spawned); err != nil {
			t.Fatal(err)
		}
		if spawned.Def != "super-roast-judge-panel" {
			continue
		}
		panels++
		var input fsx.File
		if err := tr.DecodeValue(spawned.Input, &input); err != nil {
			t.Fatal(err)
		}
		if input.Name != "f000000001.json" || input.Path != "" {
			t.Errorf("judge input retains unnecessary source path: %+v", input)
		}
	}
	if panels != 1 {
		t.Errorf("%d judge panels, want 1", panels)
	}
}

// scoutedRound scripts a PR round with n distinct findings, each its own dedupe
// group, up to the dedupe answer. The claim of finding i is claim(i).
func scoutedRound(n int, claim func(i int) string) []wftest.Step {
	half := n / 2
	finds := func(lo, hi int) []RoastScoutFinding {
		var out []RoastScoutFinding
		for i := lo; i < hi; i++ {
			out = append(out, RoastScoutFinding{Claim: claim(i), Location: "f" + itoa(i) + ".go:1", Category: "x", Evidence: "evidence " + itoa(i)})
		}
		return out
	}
	var groups []RoastDedupeGroup
	for i := 0; i < n; i++ {
		groups = append(groups, group("Should-fix", i+1, i))
	}
	return []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: finds(0, half)}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: finds(half, n)}),
		wftest.SubmitAt("RoastDedupe", groupOf(groups...)),
	}
}

// withPanelCap adds config.panelCap to the round's written args.
func withPanelCap(t *testing.T, n int) {
	t.Helper()
	p := filepath.Join(filepath.Dir(roundFindingsDir()), "..", roastTestSlug+"-roast-pr-2-args.json")
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	var args map[string]any
	if err := json.Unmarshal(data, &args); err != nil {
		t.Fatal(err)
	}
	args["config"].(map[string]any)["panelCap"] = n
	if data, err = json.Marshal(args); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, data, 0o644); err != nil {
		t.Fatal(err)
	}
}

// A round whose findings payload is far past MAX_ARG_STRLEN (128 KiB) still
// writes every file: it reaches the writer on stdin.
func TestRoastWriterLargePayload(t *testing.T) {
	const n = 90
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	r.params = map[string]string{JudgeCapParam: itoa(n)} // the writer's payload is the subject, not the cap
	big := strings.Repeat("x", 2<<10)                    // within the scout claim's maxlen
	tr := r.run(scoutedRound(n, func(i int) string { return "claim " + itoa(i) + " " + big })...)
	w := writerEffects(r.world)
	if len(w) != 1 {
		t.Fatalf("%d writer effects, want 1; route %v", len(w), tr.Route())
	}
	if in, _ := w[0].Args["stdin"].(string); len(in) <= 128<<10 {
		t.Fatalf("writer stdin is %d bytes, want a payload past 128 KiB", len(in))
	}
	ents, _ := os.ReadDir(roundFindingsDir())
	if len(ents) != n {
		t.Errorf("%d files in the findings dir, want %d", len(ents), n)
	}
	for i := 1; i <= n; i++ {
		if _, err := os.Stat(filepath.Join(roundFindingsDir(), fmt.Sprintf("f%09d.json", i))); err != nil {
			t.Fatalf("f%d.json: %v", i, err)
		}
	}
	if !routed(tr, "super-roast/RoastJudges") || routed(tr, "super-roast/RoastDegraded") {
		t.Errorf("route %v: want the judges, not degraded", tr.Route())
	}
}

// A coordinator that dies after the writer's intent is durable loses no
// judges: the stdin payload is in the journal, so the resumed run writes every
// file and the panels run.
func TestRoastCrashBetweenComputeAndWriter(t *testing.T) {
	// Re-confirms the finding the previous fix pass applied; this test is not about the open set.
	r := newRoastRun(t, settledByFix(prInput(2), prRoundKey), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfB}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0, 1))),
		wftest.CrashAt(wf.JournalEffectIntent),
		wftest.Resume(),
	}
	steps = append(steps, panelSteps(true, false, false)...)
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if _, err := os.Stat(filepath.Join(roundFindingsDir(), "f000000001.json")); err != nil {
		t.Errorf("the findings file was not written after the resume: %v", err)
	}
	if n := len(issued(t, tr, "RoastSeatJudge")); n != 3 {
		t.Errorf("%d seat instructions after the resume, want 3; route %v", n, tr.Route())
	}
	if !routed(tr, "super-roast/RoastConverged") {
		t.Errorf("route %v does not end in RoastConverged", tr.Route())
	}
}

// A coordinator that dies after the writer applied loses no judge: the new one
// lists the files and the panels run.
func TestRoastJudgesSurviveCrashAfterWriter(t *testing.T) {
	// Re-confirms the finding the previous fix pass applied; this test is not about the open set.
	r := newRoastRun(t, settledByFix(prInput(2), prRoundKey), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfB}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0, 1))),
		wftest.Resume(),
	}
	steps = append(steps, panelSteps(true, false, false)...)
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if n := len(issued(t, tr, "RoastSeatJudge")); n != 3 {
		t.Fatalf("%d seat instructions after the resume, want 3", n)
	}
	if !routed(tr, "super-roast/RoastConverged") {
		t.Errorf("route %v does not end in RoastConverged", tr.Route())
	}
	if n := len(writerEffects(r.world)); n != 1 {
		t.Errorf("the writer applied %d times, want once", n)
	}
}

// A crash between the writer's intent and its result leaves the outcome
// unknown; the idempotent writer runs again and the panels still run.
func TestRoastWriterRerunsAfterCrashBeforeApply(t *testing.T) {
	// Re-confirms the finding the previous fix pass applied; this test is not about the open set.
	r := newRoastRun(t, settledByFix(prInput(2), prRoundKey), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfB}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0, 1))),
		wftest.CrashAfterIntent("shell", "run"),
		wftest.Resume(),
	}
	steps = append(steps, panelSteps(true, false, false)...)
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if _, err := os.Stat(filepath.Join(roundFindingsDir(), "f000000001.json")); err != nil {
		t.Errorf("the writer did not re-run: %v", err)
	}
	if n := len(issued(t, tr, "RoastSeatJudge")); n != 3 {
		t.Errorf("%d seat instructions, want 3; route %v", n, tr.Route())
	}
	if !routed(tr, "super-roast/RoastConverged") {
		t.Errorf("route %v does not end in RoastConverged", tr.Route())
	}
}

func TestRoastPRNotConverged(t *testing.T) {
	in := prInput(1)
	in.Prior = wf.Ref[RoastReport]{}
	r := newRoastRun(t, in, []string{"correctness"}, readyOK, false)
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)
	if !routed(tr, "super-roast/RoastNotConverged") || routed(tr, "super-roast/RoastConverged") {
		t.Fatalf("round 1 route %v does not end in RoastNotConverged", tr.Route())
	}
	// Round 1 takes no prior report: the argv carries an empty --prior-report.
	argv := shellArgv(r.world, "assemble-args")
	if i := slices.Index(argv, "--prior-report"); i < 0 || argv[i+1] != "" {
		t.Errorf("argv %v: want --prior-report with an empty value on round 1", argv)
	}
}

func TestRoastBlockingFindingBlocksConvergence(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfC}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0))),
	}
	steps = append(steps, panelStepsAt("Blocking", true, true, true)[:2]...) // quorum after two confirms
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if !routed(tr, "super-roast/RoastNotConverged") {
		t.Errorf("a confirmed Blocking finding on round 2 must not converge: route %v", tr.Route())
	}
}

func TestRoastUnreadySourceBlocksConvergence(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, map[string]any{"coverage": "unknown", "provenance": "unknown", "basis": ""}, false)
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)
	if !routed(tr, "super-roast/RoastNotConverged") {
		t.Errorf("unknown review readiness must not converge: route %v", tr.Route())
	}
}

func TestRoastFindingsFlowIntoDedupeAndVerdict(t *testing.T) {
	in := prInput(2)
	in.EpicID = "E1"
	in.Disposition.Unlanded = []string{"[Blocking] x.go:7", "[Nit] y.go:1"}
	r := newRoastRun(t, in, []string{"correctness"}, readyOK, false)
	setTaskCoverageNotes(r.world, in.EpicID, taskCoverageFixtureResult(t))
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)

	// Each scout got its own lane's prompt, with the prior report bound.
	scouts := issued(t, tr, "RoastScoutRun")
	if len(scouts) != 2 {
		t.Fatalf("%d scout instructions, want 2 (one core, one triage lane)", len(scouts))
	}
	mustContain(t, "core scout prompt", scouts[0].Prompt, "SCOUT correctness prior: PRIOR-REPORT-TEXT")
	mustContain(t, "extra scout prompt", scouts[1].Prompt, "SCOUT security prior: PRIOR-REPORT-TEXT")

	// Both scouts' findings are in the dedupe input.
	dedupe := issued(t, tr, "RoastDedupe")
	if len(dedupe) != 1 {
		t.Fatalf("%d dedupe instructions", len(dedupe))
	}
	mustContain(t, "dedupe prompt", dedupe[0].Prompt, "DEDUPE PROMPT [", `"id":0`, `"id":1`, "a.go:1", "b.go:2", `"claim":"claim a"`)

	// Each seat has its own prompt and the finding, without the suggested severity.
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) != 3 {
		t.Fatalf("%d seat instructions, want 3", len(seats))
	}
	for i, name := range []string{"ground", "reproduce", "refute"} {
		coverage := seats[i].Inputs["COVERAGE_DISPOSITIONS"]
		if !strings.HasSuffix(coverage, filepath.Join("records", reviewCoverageDir)) {
			t.Errorf("seat %s has coverage path %q", name, coverage)
		}
		mustContain(t, "seat prompt", seats[i].Prompt, "SEAT "+name+" judges:", `"id":"f1"`, `"claim":"claim a"`,
			`"evidence":"[a.go:1] evidence a`, "a.go:1", "coverage: "+coverage, "task coverage: ",
			"-pr-2.txt")
		for _, hidden := range []string{"suggestedSeverity", `"lanes"`} {
			if strings.Contains(seats[i].Prompt, hidden) {
				t.Errorf("seat %s saw %q:\n%s", name, hidden, seats[i].Prompt)
			}
		}
	}
	snapshots := appliedKeys(r.world, "task-coverage/")
	if len(snapshots) != 1 {
		t.Fatalf("PR judging received %d task coverage snapshots, want one", len(snapshots))
	}
	encoded, _ := snapshots[0].Args["stdin"].(string)
	rows, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil || !strings.Contains(string(rows), `"status":"unmet","source":"task spw-15 coverage-decision note"`) ||
		strings.Contains(string(rows), "foreign-task") {
		t.Fatalf("PR task coverage snapshot = %q (%v)", rows, err)
	}

	// The panel verdict reaches the reporter: the packet, the 2-of-3 seat
	// agreement and the coverage counts, and every placeholder is bound.
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("%d reporter instructions", len(rep))
	}
	mustContain(t, "reporter prompt", rep[0].Prompt,
		`"defaultRoute":"confirmed"`, `"valid":3`, "seat agreement: f1 2/3", "coverage: 1 confirmed, 0 rejected, 0 not verified",
		"PROFILE-TEXT", "mode pr", "iteration 2", "inputs headsha vs basesha", "PRIOR-REPORT-TEXT", `"confirmedFindings":1`,
		"unlanded [\n```\n[Blocking] x.go:7\n[Nit] y.go:1\n```\n]", "the literal text {{INDEPENDENCE}}") // a multi-line value binds as a fenced block
	if strings.Contains(rep[0].Prompt, "{{PACKETS_JSON}}") || strings.Contains(rep[0].Prompt, "{{COVERAGE_LINE}}") {
		t.Errorf("reporter placeholders left unbound:\n%s", rep[0].Prompt)
	}
}

func TestRoastTriageDeadContinuesWithCoreLanes(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(script(
		exhaust(1, wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"no-such-lane"}, Domains: []string{}})),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{}),
		wftest.SubmitAt("RoastDedupe", RoastDedupeGroups{Groups: []RoastDedupeGroup{}}),
		wftest.SubmitAt("RoastReporter", okReport),
	)...)
	wftest.AssertClass(t, tr, "RoastTriage", wf.Refused)
	if !routed(tr, "super-roast/RoastExtraLanes") {
		t.Fatalf("route %v lacks RoastExtraLanes", tr.Route())
	}
	if n := len(issued(t, tr, "RoastScoutRun")); n != 1 {
		t.Errorf("%d scout instructions, want 1 (the core lane only)", n)
	}
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("%d reporter instructions, want 1; route %v", len(rep), tr.Route())
	}
	mustContain(t, "reporter prompt", rep[0].Prompt, "low coverage")
	if !routed(tr, "super-roast/RoastNotConverged") || !routed(tr, "rhNotConverged") {
		t.Errorf("route %v does not end in RoastNotConverged", tr.Route())
	}
}

func TestLateRoundDedupeDropsDoNotReachJudges(t *testing.T) {
	for _, tc := range []struct {
		name      string
		result    string
		wantSeats int
	}{
		{"all", `{"groups":[],"dropped":[{"id":0,"reason":"prior repeat"},{"id":1,"reason":"minor improvement"}]}`, 0},
		{"mixed", `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Blocking"}],"dropped":[{"id":0,"reason":"prior repeat"}]}`, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", json.RawMessage(`{"findings":[
					{"claim":"repeated claim","location":"a.go:1","category":"correctness","external":false,"evidence":"unchanged evidence","changedSincePrior":false},
					{"claim":"novel claim","location":"b.go:2","category":"correctness","external":false,"evidence":"a violated requirement"}]}`)),
				wftest.SubmitAt("RoastDedupe", json.RawMessage(tc.result)),
			}
			steps = append(steps, panelSteps(true, true, false)[:tc.wantSeats]...)
			tr := r.run(steps...)
			wftest.AssertClass(t, tr, "RoastDedupe", wf.Accepted)
			dedupe := issued(t, tr, "RoastDedupe")
			mustContain(t, "dedupe evidence", dedupe[0].Prompt, `"changedSincePrior":false`, "PRIOR-REPORT-TEXT", "mode pr")
			if seats := issued(t, tr, "RoastSeatJudge"); len(seats) != tc.wantSeats {
				t.Errorf("issued %d seats, want %d", len(seats), tc.wantSeats)
			} else if len(seats) != 0 {
				mustContain(t, "kept lead", seats[0].Prompt, "novel claim")
			}
			rep := issued(t, tr, "RoastReporter")
			if len(rep) != 1 {
				t.Fatalf("expected reporter, route %v", tr.Route())
			}
			wantDrops := 2
			if tc.wantSeats != 0 {
				wantDrops = 1
			}
			mustContain(t, "reported drop count", rep[0].Prompt, fmt.Sprintf(`"belowBar":%d`, wantDrops), fmt.Sprintf("%d below late-round bar", wantDrops))
			if strings.Contains(rep[0].Prompt, "repeated claim") ||
				(tc.wantSeats == 0 && strings.Contains(rep[0].Prompt, "novel claim")) {
				t.Error("dropped lead was synthesized into a report packet")
			}
		})
	}
}

func TestLateRoundReportKeepsOnlyCurrentConfirmations(t *testing.T) {
	for _, retained := range []bool{false, true} {
		t.Run(fmt.Sprintf("retained=%t", retained), func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			report := okReport
			report.Verdict = "Blocking"
			report.BelowBar = 99
			report.PriorHistory = []string{sfA.Location + " — " + sfA.Claim + " (unjudged, open)"}
			report.Confirmed = []ReportFinding{
				{Location: sfA.Location, Claim: sfA.Claim, Severity: "Blocking", Evidence: "from the prior report"},
			}
			dedupe := `{"groups":[],"dropped":[{"id":0,"reason":"prior repeat"}]}`
			findings := []RoastScoutFinding{sfA}
			if retained {
				findings = append(findings, sfB)
				dedupe = `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Blocking"}],"dropped":[{"id":0,"reason":"prior repeat"}]}`
				report.Confirmed = append(report.Confirmed, ReportFinding{
					Location: sfB.Location, Claim: sfB.Claim, Severity: "Blocking", Evidence: sfB.Evidence,
				})
			}
			steps := []wftest.Step{
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: findings}),
				wftest.SubmitAt("RoastDedupe", json.RawMessage(dedupe)),
			}
			if retained {
				steps = append(steps, panelSteps(true, true, false)[:2]...)
			}
			r.run(append(steps, wftest.SubmitAt("RoastReporter", report))...)
			b, err := os.ReadFile(filepath.Join("records", roastFileName(roastTestSlug, ModePR, 2)))
			if err != nil {
				t.Fatal(err)
			}
			var got RoastReportResult
			if err := json.Unmarshal(b, &got); err != nil {
				t.Fatal(err)
			}
			if got.BelowBar != 1 {
				t.Errorf("belowBar = %d, want 1", got.BelowBar)
			}
			md, err := os.ReadFile(filepath.Join("records", roastTestSlug+"-roast-pr-2.md"))
			if err != nil {
				t.Fatal(err)
			}
			mustContain(t, "prior history", string(md), "## Prior findings\n- "+report.PriorHistory[0])
			if retained {
				if len(got.Confirmed) != 1 || got.Confirmed[0].Claim != sfB.Claim {
					t.Errorf("confirmed = %+v, want the retained lead only", got.Confirmed)
				}
			} else if len(got.Confirmed) != 0 || got.Verdict != "clean" {
				t.Errorf("report = %+v, want clean with no current confirmations", got)
			}
		})
	}
}

func TestDedupeDropValidation(t *testing.T) {
	for _, tc := range []struct {
		name   string
		late   bool
		result string
	}{
		{"first round", false, `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Nit"}],"dropped":[{"id":0,"reason":"minor"}]}`},
		{"unknown ID", true, `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Nit"}],"dropped":[{"id":2,"reason":"minor"}]}`},
		{"overlap", true, `{"groups":[{"ids":[0,1],"rank":1,"suggestedSeverity":"Nit"}],"dropped":[{"id":0,"reason":"minor"}]}`},
		{"duplicate", true, `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Nit"}],"dropped":[{"id":0,"reason":"minor"},{"id":0,"reason":"repeat"}]}`},
		{"missing ID", true, `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Nit"}],"dropped":[{"reason":"minor"}]}`},
		{"null ID", true, `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Nit"}],"dropped":[{"id":null,"reason":"minor"}]}`},
		{"empty reason", true, `{"groups":[{"ids":[1],"rank":1,"suggestedSeverity":"Nit"}],"dropped":[{"id":0,"reason":" "}]}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := prInput(2)
			if !tc.late {
				in.Iteration = 1
				in.Prior = wf.Ref[RoastReport]{}
			}
			r := newRoastRun(t, in, []string{"correctness"}, readyOK, false)
			tr := r.run(
				wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
				wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA, sfB}}),
				wftest.SubmitAt("RoastDedupe", json.RawMessage(tc.result)),
			)
			wftest.AssertClass(t, tr, "RoastDedupe", wf.Refused)
		})
	}
}

func TestRoastDedupeFailedStillJudges(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		// Dedupe returns no groups for a raw finding on both attempts: the check refuses
		// each submission, and an attempt is spent after its open resubmissions.
	}
	for range 2 * refusedSubmissions {
		steps = append(steps, wftest.SubmitAt("RoastDedupe", RoastDedupeGroups{Groups: []RoastDedupeGroup{}}))
	}
	steps = append(steps, panelSteps(true, true, false)[:2]...) // quorum after two confirms
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if !routed(tr, "super-roast/RoastDedupeFallback") {
		t.Fatalf("route %v lacks RoastDedupeFallback", tr.Route())
	}
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) != 2 {
		t.Fatalf("%d seat instructions after a failed dedupe, want 2: the raw finding still gets a panel", len(seats))
	}
	mustContain(t, "seat prompt", seats[0].Prompt, `"id":"f1"`, `"claim":"claim a"`)
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("%d reporter instructions", len(rep))
	}
	mustContain(t, "reporter prompt", rep[0].Prompt, `"defaultRoute":"confirmed"`, "low coverage")
	if !routed(tr, "super-roast/RoastNotConverged") {
		t.Errorf("a dedupe-failed round lost coverage and must not converge: route %v", tr.Route())
	}
}

// A reporter result that breaks its schema is refused, and the report is never
// rendered or written from it.
func TestRoastReporterResultIsSchemaChecked(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, true)
	bad := okReport
	bad.SeatAgreement = ""
	tr := r.run(prRound(panelSteps(true, false, true), bad)...)
	wftest.AssertClass(t, tr, "RoastReporter", wf.Refused)
	if routed(tr, "super-roast/RoastEnforce") {
		t.Errorf("a reporter result with no seatAgreement reached RoastEnforce: %v", tr.Route())
	}
}

// A reporter refused twice falls back to the engine's report, which confirms
// nothing. Its typed result carries the degraded qualifier, so readiness reads
// it as unreadable and it cannot clear an in-scope key.
func TestRoastReporterFallbackResultIsDegraded(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, true)
	bad := okReport
	bad.SeatAgreement = ""
	steps := prRound(panelSteps(true, false, true), bad)
	for range 2*refusedSubmissions - 1 { // the round's own reporter step is the first
		steps = append(steps, wftest.SubmitAt("RoastReporter", bad))
	}
	tr := r.run(steps...)
	if !routed(tr, "super-roast/RoastFallbackReport") || !routed(tr, "super-roast/RoastDegraded") {
		t.Fatalf("route %v lacks the reporter fallback", tr.Route())
	}
	data, err := os.ReadFile(filepath.Join("records", roastTestSlug+"-roast-pr-2.report.json"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(data), `"`+RoastDegradedQualifier+`"`) {
		t.Errorf("the fallback result lacks the degraded qualifier:\n%s", data)
	}
	if res, err := parseRoastReportJSON(firstLine(string(data))); err != nil || roastVerdictOf(res) == verdictConverged {
		t.Errorf("the fallback result reads as converged (err %v):\n%s", err, data)
	}
	if got := ParseLatestRoastKeys(string(data)); got.Readable {
		t.Errorf("the fallback result reads as readable: %+v", got)
	}
}

// The engine renders the report from the reporter's typed result and writes it:
// the reporter writes no file. A decorative rule and trailing prose in notes
// parse as ordinary fields and never reach the report.
func TestRoastReportIsRenderedAndWrittenByTheEngine(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, true)
	rep := RoastReportResult{Verdict: "Should-fix", Qualifiers: []string{"stale"},
		Confirmed:     []ReportFinding{{Severity: "Should-fix", Location: "a.go:1", Claim: "claim a", Evidence: "evidence a"}},
		Rejected:      []string{"b.go:2 \u2014 claim b: refuted by the ground seat"},
		Nits:          []string{"[suggested Nit] c.go:3 \u2014 claim c (unjudged)"},
		Escalations:   []string{},
		SeatAgreement: "stale agreement line",
		Profile:       "reporter-assumed internal tool",
		Notes:         "---\nthe sections above are final.\nTrailing prose after a rule."}
	tr := r.run(prRound(panelSteps(true, false, true), rep)...)
	wftest.AssertClass(t, tr, "RoastReporter", wf.Accepted)
	if !routed(tr, "super-roast/RoastWriteReport") {
		t.Fatalf("route %v lacks RoastWriteReport", tr.Route())
	}
	data, err := os.ReadFile(filepath.Join("records", roastTestSlug+"-roast-pr-2.md"))
	if err != nil {
		t.Fatal(err)
	}
	md := string(data)
	mustContain(t, "rendered report", md,
		"Scope: code only", "super-roast verdict: Should-fix (1 confirmed)", "mode: pr", "iteration: 2", "profile (assumed): reporter-assumed internal tool (inferred)",
		"inputs: headsha vs basesha", "coverage: 1 confirmed, 0 rejected, 0 not verified", "seat agreement: f1 2/3",
		"## Confirmed findings\n- [Should-fix] a.go:1 \u2014 claim a\n  evidence: evidence a\n",
		"## Rejected (with reason)\n- b.go:2 \u2014 claim b: refuted by the ground seat\n",
		"## Unverified nits (unjudged)\n"+mdItem("[suggested Nit] c.go:3"))
	for _, bad := range []string{"stale", "Trailing prose", "---"} {
		if strings.Contains(md, bad) {
			t.Errorf("the report carries %q, which the engine owns or the notes field holds:\n%s", bad, md)
		}
	}
	// The markdown travels on stdin, never in argv.
	var w []wf.ExternalEffect
	for _, e := range wftest.Applied(r.world) {
		if strings.Contains(argvString(e), "roast-write-report") {
			w = append(w, e)
		}
	}
	if len(w) != 1 {
		t.Fatalf("%d report writer effects, want 1", len(w))
	}
	if strings.Contains(argvString(w[0]), "claim a") {
		t.Errorf("report writer argv carries the report: %.200s", argvString(w[0]))
	}
}

func TestRoastScoutFindingsAreChecked(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	bad := RoastScoutResult{Findings: []RoastScoutFinding{{Location: "a.go:1", Evidence: "e"}}}
	tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}), wftest.SubmitAt("RoastScoutRun", bad))
	wftest.AssertClass(t, tr, "RoastScoutRun", wf.Refused)
}

func TestRoastTriageMustNameKnownLanes(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"no-such-lane"}, Domains: []string{}}))
	wftest.AssertClass(t, tr, "RoastTriage", wf.Refused)
}

func TestRoastSeatVoteFollowsTheContract(t *testing.T) {
	seatRun := func(votes ...RoastSeatVote) *wftest.Trace {
		r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
		steps := []wftest.Step{
			wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
			wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
			wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0))),
		}
		for _, v := range votes {
			steps = append(steps, seatStep(v))
		}
		return r.run(steps...)
	}
	wftest.AssertClass(t, seatRun(RoastSeatVote{Verdict: "maybe", Severity: "Nit", Evidence: "e"}), "RoastSeatJudge", wf.Refused)
	wftest.AssertClass(t, seatRun(RoastSeatVote{Verdict: "CONFIRM", Severity: "Nit"}), "RoastSeatJudge", wf.Refused)
	wftest.AssertClass(t, seatRun(RoastSeatVote{Verdict: "CONFIRM", Severity: "Major", Evidence: "e"}), "RoastSeatJudge", wf.Refused)
	// The 6.8 prompt does not ask for a seat name: a vote without one is accepted.
	wftest.AssertClass(t, seatRun(RoastSeatVote{Verdict: "CONFIRM", Severity: "Nit", Evidence: "e"}), "RoastSeatJudge", wf.Accepted)
}

func TestRoastDedupeGroupsAreChecked(t *testing.T) {
	for name, bad := range map[string]RoastDedupeGroups{
		"a group with no ids":      groupOf(RoastDedupeGroup{SuggestedSeverity: "Nit", Rank: 1}),
		"an unknown severity":      groupOf(group("Major", 1, 0)),
		"no groups for a raw pool": {},
		"a severity left out":      groupOf(RoastDedupeGroup{IDs: []int{0}, Rank: 1}),
	} {
		r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
		tr := r.run(
			wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
			wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
			wftest.SubmitAt("RoastDedupe", bad),
		)
		t.Run(name, func(t *testing.T) { wftest.AssertClass(t, tr, "RoastDedupe", wf.Refused) })
	}
}

func TestMergeGroups(t *testing.T) {
	t.Parallel()
	raw := pooledFindings(nil, wf.MapResult[string, RoastScoutResult]{Items: map[string]wf.Instance[RoastScoutResult]{
		"x": {Result: RoastScoutResult{Findings: []RoastScoutFinding{sfA, sfB, sfC, sfD}}},
	}})
	got := mergeGroups(raw, []RoastDedupeGroup{
		{IDs: []int{0, 3}, SuggestedSeverity: "Blocking", Rank: 2, MergedClaim: "shared"},
		{IDs: []int{3, 9, -1}, SuggestedSeverity: "Nit", Rank: 1}, // 3 is claimed, 9 and -1 are out of range
		{IDs: []int{1}, SuggestedSeverity: "Should-fix", Rank: 1},
	})
	want := []RoastFinding{
		{ID: "f1", Claim: "claim b", Location: "b.go:2", Category: "x", Lanes: []string{"x"}, Evidence: "evidence b", SuggestedSeverity: "Should-fix"},
		{ID: "f2", Claim: "shared", Location: "a.go:1", Category: "x", Lanes: []string{"x"},
			Evidence: "[a.go:1] evidence a\n---\n[a.go:1] evidence d", SuggestedSeverity: "Blocking"},
		{ID: "f3", Claim: "claim c", Location: "c.go:3", Category: "x", Lanes: []string{"x"}, Evidence: "evidence c", SuggestedSeverity: "Nit"},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("mergeGroups =\n%+v\nwant\n%+v", got, want)
	}
}

func TestRoastUnverifiedSeatIsNotARejection(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0))),
		seatStep(RoastSeatVote{Verdict: "CONFIRM", Severity: "Should-fix", Evidence: "e"}),
		seatStep(RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "e"}),
		seatStep(RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "e"}),
		wftest.SubmitAt("RoastReporter", okReport),
	)
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("%d reporter instructions; route %v", len(rep), tr.Route())
	}
	mustContain(t, "reporter prompt", rep[0].Prompt, `"defaultRoute":"unverified"`, "coverage: 0 confirmed, 0 rejected, 1 not verified")
	// spw-1b4.33: the unverified group is named in the round's mark, so the
	// round settles no claim on it.
	l := readRoundLedger(t)
	if len(l.Rounds) != 1 || !slices.Contains(l.Rounds[0].Unjudged, RoastID(sfA.Location, sfA.Claim)) {
		t.Errorf("rounds %+v, want the unverified group's id in Unjudged", l.Rounds)
	}
}

// Seats rate severity themselves: the deduper's Blocking suggestion does not
// make two Nit confirmations block convergence.
func TestRoastSeatSeverityDecidesBlocking(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfC}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Blocking", 1, 0))),
	}
	steps = append(steps, panelStepsAt("Nit", true, true, true)[:2]...)
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	// The confirmed Nit is an open finding, so the round does not converge; the suggested Blocking
	// does not count as one.
	tr := r.run(steps...)
	if res := roastResultOf(t, tr); res.Blocking != 0 {
		t.Errorf("seats rated Nit, so the suggested Blocking must not block: blocking %d, route %v", res.Blocking, tr.Route())
	}
}

// A seat that cannot produce a valid vote twice is dead: it casts no vote, the
// finding remains unverified and the packet counts only actual valid votes.
func TestRoastDeadSeatCastsNoVote(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	wrong := RoastSeatVote{Verdict: "CONFIRM", Severity: "Nit"} // no evidence: the refute seat's vote is refused
	tr := r.run(script(
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0))),
		seatStep(RoastSeatVote{Verdict: "CONFIRM", Severity: "Should-fix", Evidence: "e"}),
		exhaust(2, seatStep(wrong)),
		seatStep(RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "refutation"}),
		wftest.SubmitAt("RoastReporter", okReport),
	)...)
	if !routed(tr, "super-roast/super-roast-judge-panel/super-roast-judge-seat/RoastSeatDead") {
		t.Fatalf("no seat died: %v", tr.Route())
	}
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("%d reporter instructions", len(rep))
	}
	mustContain(t, "reporter prompt", rep[0].Prompt, `"defaultRoute":"unverified"`, `"valid":2`, `"notVerifiedCount":1`)
	if strings.Contains(rep[0].Prompt, "seat agreement: f1") {
		t.Errorf("a two-vote panel was reported as a full panel:\n%s", rep[0].Prompt)
	}
}

func designInput(round int) RoastInput {
	return RoastInput{Mode: ModeDesign, Source: SourceDesignRoast, Head: "HEAD", Iteration: round, Cap: 3,
		Target: wf.Ref[Spec]{Path: "docs/spec.md"}}
}

func designRound(report RoastReportResult) []wftest.Step {
	return designRoundWith(panelSteps(true, false, true), report)
}

// designRoundWith is designRound with the first finding's panel given.
func designRoundWith(panel []wftest.Step, report RoastReportResult) []wftest.Step {
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfB}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0), group("Nit", 2, 1))),
	}
	// Two panels run side by side; each is answered in seat order. The first
	// confirms 2-of-3; the second is refuted by two seats, which ends it.
	steps = append(steps, panel...)
	// Nit candidate remains in the report without a judge.
	return append(steps, wftest.SubmitAt("RoastReporter", report))
}

func TestRoastDesignConverged(t *testing.T) {
	// Round 2's panel refutes sfA, which the previous fix pass applied.
	r := newRoastRun(t, settledByFix(designInput(2), designRoundKey), []string{"premortem"}, readyOK, false)
	tr := r.run(designRoundWith(panelSteps(true, false, false), okReport)...)
	if !routed(tr, "super-roast/RoastConverged") {
		t.Fatalf("design round 2 route %v does not end in RoastConverged", tr.Route())
	}
	mustContain(t, "core lens prompt", issued(t, tr, "RoastScoutRun")[0].Prompt, "SCOUT premortem")
	mustContain(t, "design assemble-args argv", strings.Join(shellArgv(r.world, "assemble-args"), " "),
		"--mode design", "--inputs docs/spec.md", "--spec "+absoluteTestPath(t, "docs/spec.md"))
	if shellArgv(r.world, "dispatch-text") != nil {
		t.Error("a design round ran dispatch-text assemble")
	}
	rep := issued(t, tr, "RoastReporter")
	mustContain(t, "reporter prompt", rep[0].Prompt, "mode design", "coverage: 0 confirmed, 1 rejected, 0 not verified")
}

func TestRoastDesignNotConverged(t *testing.T) {
	r := newRoastRun(t, designInput(1), []string{"premortem"}, readyOK, false)
	tr := r.run(designRound(okReport)...)
	if !routed(tr, "super-roast/RoastNotConverged") || routed(tr, "super-roast/RoastConverged") {
		t.Fatalf("design round 1 route %v does not end in RoastNotConverged", tr.Route())
	}
}

// TestNoStubYieldInRoast scans roast.go for the shapes the stubs had: a
// function literal that only returns a zero composite literal, or only nil.
func TestNoStubYieldInRoast(t *testing.T) {
	t.Parallel()
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, "roast.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	ast.Inspect(f, func(node ast.Node) bool {
		fl, ok := node.(*ast.FuncLit)
		if !ok || len(fl.Body.List) != 1 {
			return true
		}
		ret, ok := fl.Body.List[0].(*ast.ReturnStmt)
		if !ok || len(ret.Results) != 1 {
			return true
		}
		n++
		switch x := ret.Results[0].(type) {
		case *ast.CompositeLit:
			if len(x.Elts) == 0 {
				t.Errorf("roast.go:%d: a function literal that only returns a zero value", fset.Position(fl.Pos()).Line)
			}
		case *ast.Ident:
			if x.Name == "nil" {
				t.Errorf("roast.go:%d: a function literal that only returns nil", fset.Position(fl.Pos()).Line)
			}
		}
		return true
	})
	if n == 0 {
		t.Error("the scan saw no single-return function literals: it is not looking at the right shapes")
	}
}

func TestRoastRenderShowsDispatchAndOneOf(t *testing.T) {
	t.Parallel()
	out := Roast().Def().Render()
	for _, want := range []string{"dispatch: tier=standard", "dispatch: tier=strong", "dispatch: tier=top", "dispatch: tier=light",
		"prompt: one of ", "(by item)", "#/prompts/scouts/correctness", "#/prompts/seats/refute", "#/prompts/reporter"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
	// Both the scouts and the seats pick their prompt by item.
	if n := strings.Count(out, "(by item)"); n != 10 {
		t.Errorf("%d by-item prompts, want 10 (core and extra scout and fix-review scout on each family, initial seats, tiebreak)", n)
	}
	if !strings.Contains(out, "family=other") {
		t.Error("render lacks the other-family scout's dispatch")
	}
}

// ---------------------------------------------------------------- review readiness

const (
	rdBase = "basesha"
	rdHead = "headsha"
)

var rdBounded = roastBoundedCause + "; gaps: x"

func prEvidence(a RoastAssembled, sel RoastSelection, selErr error) roastEvidence {
	return roastEvidence{Mode: ModePR, Base: rdBase, Head: rdHead, AssemblerRan: true, Assembled: a, Selection: sel, SelectionErr: selErr}
}

func TestReadinessOfTable(t *testing.T) {
	t.Parallel()
	asm := RoastAssembled{Fits: "yes"}
	sel := RoastSelection{Status: "complete", Base: rdBase, Head: rdHead}
	complete := RoastReadiness{Coverage: "complete", Provenance: "available",
		Basis: "review-inputs.json: status complete, no gaps, captured basesha..headsha"}
	unavail := func(cause string) RoastReadiness {
		return RoastReadiness{Coverage: "unknown", Provenance: "unavailable", Basis: "assembler: unavailable — " + cause}
	}
	// outOfRange is informational: the selection that carries it decodes to the same facts.
	var withOOR RoastSelection
	if err := json.Unmarshal([]byte(`{"status":"complete","base":"basesha","head":"headsha","gaps":[],"outOfRange":["run-9: stale"]}`), &withOOR); err != nil {
		t.Fatal(err)
	}
	notRan := prEvidence(asm, sel, nil)
	notRan.AssemblerRan = false
	cases := []struct {
		name string
		ev   roastEvidence
		want RoastReadiness
	}{
		{"complete", prEvidence(asm, sel, nil), complete},
		{"outOfRange does not change it", prEvidence(asm, withOOR, nil), complete},
		{"fits never changes it", prEvidence(RoastAssembled{Fits: "no"}, sel, nil), complete},
		{"gaps", prEvidence(asm, RoastSelection{Status: "complete", Base: rdBase, Head: rdHead, Gaps: []string{"g"}}, nil),
			unavail("review-inputs.json: 1 gaps")},
		{"status unavailable", prEvidence(asm, RoastSelection{Status: "unavailable", Base: rdBase, Head: rdHead}, nil),
			unavail(`review-inputs.json: status "unavailable"`)},
		{"base mismatch", prEvidence(asm, RoastSelection{Status: "complete", Base: "other", Head: rdHead}, nil),
			unavail("review-inputs.json: covers other..headsha, not the captured basesha..headsha")},
		{"head mismatch", prEvidence(asm, RoastSelection{Status: "complete", Base: rdBase, Head: "other"}, nil),
			unavail("review-inputs.json: covers basesha..other, not the captured basesha..headsha")},
		{"selection unreadable", prEvidence(asm, RoastSelection{}, errors.New("no file")),
			unavail("review-inputs.json unreadable: no file")},
		{"assembler exit nonzero", prEvidence(RoastAssembled{Exit: 3, Cause: "size script failed"}, sel, nil),
			unavail("size script failed")},
		{"exit nonzero without cause", prEvidence(RoastAssembled{Exit: 3}, sel, nil), unavail("assembler exit 3")},
		{"bounded provenance", prEvidence(RoastAssembled{Exit: 2, Cause: rdBounded}, sel, nil),
			RoastReadiness{Coverage: "bounded", Provenance: "unavailable", Basis: rdBounded}},
		{"other selection failure", prEvidence(RoastAssembled{Exit: 2, Cause: "review input selection: unreadable"}, sel, nil),
			unavail("review input selection: unreadable")},
		{"assembly did not run", notRan, unavail("the assembly did not run")},
	}
	for _, c := range cases {
		got := readinessOf(c.ev)
		if got != c.want {
			t.Errorf("%s: readiness %+v, want %+v", c.name, got, c.want)
		}
		if got.ready() != (got == complete) {
			t.Errorf("%s: ready() = %v for %+v", c.name, got.ready(), got)
		}
	}
	if (RoastReadiness{Coverage: "complete", Provenance: "available"}).ready() {
		t.Error("complete/available with an empty basis counted as ready")
	}
}

// A round whose args carry no readiness cannot converge, however clean it is.
func TestAbsentReadinessIsNotReady(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, nil, false)
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)
	if routed(tr, "super-roast/RoastConverged") {
		t.Fatalf("a round 2 with no review readiness converged: %v", tr.Route())
	}
	if !routed(tr, "super-roast/RoastNotConverged") && !routed(tr, "super-roast/RoastDegraded") {
		t.Errorf("route %v ends in neither not-converged nor degraded", tr.Route())
	}
}

// readinessArg is the readiness the round's assemble-args call is given: JSON
// text, so it rides stdin (--review-readiness @/dev/stdin), never argv (S3a).
func readinessArg(t *testing.T, r *roastRun) RoastReadiness {
	t.Helper()
	argv := shellArgv(r.world, "assemble-args")
	i := slices.Index(argv, "--review-readiness")
	if i < 0 || i+1 >= len(argv) || argv[i+1] != "@/dev/stdin" {
		t.Fatalf("assemble-args argv %v: want --review-readiness @/dev/stdin", argv)
	}
	stdin := shellStdin(r.world, "assemble-args")
	var got RoastReadiness
	if err := json.Unmarshal([]byte(stdin), &got); err != nil {
		t.Fatalf("assemble-args stdin %q is not the readiness JSON: %v", stdin, err)
	}
	return got
}

// shellStdin is the stdin of the first shell call of the named script.
func shellStdin(w *wftest.World, name string) string {
	for _, e := range wftest.Applied(w) {
		argv, _ := e.Args["argv"].([]any)
		if e.Adapter == "shell" && len(argv) > 1 && strings.HasSuffix(fmt.Sprint(argv[1]), "/"+name) {
			s, _ := e.Args["stdin"].(string)
			return s
		}
	}
	return ""
}

func TestAssembleArgsGetsFreshReadiness(t *testing.T) {
	r1 := newRoastRun(t, prInput(1), []string{"correctness"}, readyOK, false)
	r1.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	got1 := readinessArg(t, r1)
	if want := (RoastReadiness{Coverage: "complete", Provenance: "available",
		Basis: "review-inputs.json: status complete, no gaps, captured basesha..headsha"}); got1 != want {
		t.Errorf("round 1 readiness %+v, want %+v", got1, want)
	}

	// Round 2's assembler hits the typed provenance gap: its readiness is its
	// own, not round 1's complete one.
	r2 := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	r2.assembled = RoastAssembled{Exit: 2, Fits: "unavailable", Cause: rdBounded}
	r2.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	if got2, want := readinessArg(t, r2), (RoastReadiness{Coverage: "bounded", Provenance: "unavailable", Basis: rdBounded}); got2 != want {
		t.Errorf("round 2 readiness %+v, want %+v", got2, want)
	}
}

// The assembly brief super-auto's PR round issues binds every workspace path to
// the {records} plan workspace its --ledger names, never to the integration
// worktree's own plan workspace: the real dispatch-text renders the engine's argv.
func TestRoastAssembleBriefBindsRecordsWorkspace(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node unavailable: dispatch-text renders through coordinator.js")
	}
	skills, err := filepath.Abs(filepath.Join("..", "..", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	wt := t.TempDir() // the integration worktree: nothing of the assembly lives here
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	trace := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	argv := shellArgv(r.world, "dispatch-text")
	if argv == nil {
		t.Fatal("no dispatch-text call was issued")
	}
	ws, _ := filepath.Abs(filepath.Join("records", "sdd", "-plan"))
	base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
	launch := "Launch: mechanism workflow \u00b7 epic ep \u00b7 branch feat/x \u00b7 integrationWorktree " + wt +
		" \u00b7 runTag tag1 \u00b7 invocationId inv1 \u00b7 mergeCheck none\n"
	if err := os.WriteFile(filepath.Join(ws, "progress.md"), []byte(launch), 0o644); err != nil {
		t.Fatal(err)
	}
	run := slices.Clone(argv)
	run[1] = filepath.Join(skills, "super-code", "scripts", "dispatch-text")
	for i, a := range run { // dispatch-text wants real commit ids
		switch a {
		case "basesha":
			run[i] = base
		case "headsha":
			run[i] = head
		}
	}
	if out, err := exec.Command(run[0], run[1:]...).CombinedOutput(); err != nil {
		t.Fatalf("dispatch-text %v: %v\n%s", run, err, out)
	}
	brief, err := os.ReadFile(filepath.Join("records", roastTestSlug+"-roast-pr-2-assemble.md"))
	if err != nil {
		t.Fatal(err)
	}
	for _, legacy := range []string{"legacy coordinator fields", "PERMISSION REFUSALS:", "NARROW COMMANDS ONLY", "FINAL ANSWER:", "Return dir,", "RESULT SHAPE (JSON Schema"} {
		if strings.Contains(string(brief), legacy) {
			t.Errorf("engine assembly brief contains legacy text %q", legacy)
		}
	}
	schemas := filepath.Join(skills, AgentSchemaDirectory)
	indexData, err := os.ReadFile(filepath.Join(schemas, agentSchemaIndex))
	if err != nil {
		t.Fatal(err)
	}
	var index map[string]string
	if err := json.Unmarshal(indexData, &index); err != nil {
		t.Fatal(err)
	}
	assemblerSchema := index["superauto/super-roast/RoastAssembler"]
	if assemblerSchema == "" || assemblerSchema != index["superroast/super-roast/RoastAssembler"] {
		t.Fatal("PR-roast assembler schemas are missing or differ across entries")
	}
	schema, err := os.ReadFile(filepath.Join(schemas, assemblerSchema))
	if err != nil {
		t.Fatal(err)
	}
	assembler := issued(t, trace, "RoastAssembler")
	if len(assembler) != 1 || !strings.Contains(assembler[0].Prompt, "\n\n"+strings.TrimSpace(string(schema))+"\n\n") {
		t.Fatalf("RoastAssembler handout must use the exported Go schema: %+v", assembler)
	}
	outDir := ws + "/assembled/roast-code-tag1-r2"
	if outDir != r.assemblyDir {
		t.Fatalf("the brief's OUT_DIR %s is not the dir the round's readiness reads %s", outDir, r.assemblyDir)
	}
	mustContain(t, "assemble brief", string(brief),
		"[OUT_DIR] = "+outDir+";", "[LEDGER] = "+ws+"/progress.md;", "[WORKSPACE] = "+ws+";",
		"review-inputs --ledger '"+ws+"/progress.md'", "--out-dir '"+outDir+"'", "[WORKTREE] = "+wt+";")
	if strings.Contains(string(brief), wt+"/.superpowers") {
		t.Errorf("the assemble brief names the worktree's own plan workspace:\n%s", brief)
	}
}

// A failed dispatch-text, or an assembler agent that dies, leaves the round
// running with unavailable readiness.
func TestAssemblyFailureLeavesReadinessUnavailable(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	wftest.Exit(r.world, 4, "bash", r.skills+"/super-code/scripts/dispatch-text")
	r.noAssembler = true // dispatch-text failed, so no assembler instruction is issued
	r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	got := readinessArg(t, r)
	want := RoastReadiness{Coverage: "unknown", Provenance: "unavailable", Basis: "assembler: unavailable — the assembly did not run"}
	if got != want {
		t.Errorf("readiness %+v, want %+v", got, want)
	}

	dead := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	dead.assembled = RoastAssembled{} // names no fits outcome: refused, and the one retry is spent
	tr := dead.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	if !routed(tr, "super-roast/RoastReadinessFacts") {
		t.Fatalf("a dead assembler did not reach RoastReadinessFacts: %v", tr.Route())
	}
	// A refused, dead or abandoned (wf failed) assembler is lost, never
	// assembled, and its basis says so rather than that nothing ran.
	if incs := assemblerIncs(tr); !slices.Contains(incs, "assemblerLost") || slices.Contains(incs, "assembled") {
		t.Errorf("a dead assembler incremented %v, want assemblerLost and never assembled", incs)
	}
	wantDead := RoastReadiness{Coverage: "unknown", Provenance: "unavailable",
		Basis: "assembler: unavailable \u2014 the assembler relayed no assembly (refused, dead or abandoned)"}
	if got := readinessArg(t, dead); got != wantDead {
		t.Errorf("dead assembler readiness %+v, want %+v", got, wantDead)
	}
}

// assemblerIncs is every counter the round's RoastAssembler transitions
// incremented.
func assemblerIncs(tr *wftest.Trace) []string {
	var incs []string
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalTransition && rec.State == "RoastAssembler" {
			var td wf.TransitionData
			_ = json.Unmarshal(rec.Data, &td)
			incs = append(incs, td.Incs...)
		}
	}
	return incs
}

// An assembler that answers with a failed assembly (dispatch-text's
// review-inputs exited 2) is a lost assembly, never an assembled one: the
// round's readiness keeps the relayed cause, and the report names it.
func TestFailedAssemblyRelayRoutesToAssemblerLost(t *testing.T) {
	cause := "review input selection: review-inputs exited 2: ENOENT progress.md"
	want := readinessOf(roastEvidence{Mode: ModePR, AssemblerRan: true, Assembled: RoastAssembled{Exit: 2, Cause: cause}})
	unready := map[string]any{"coverage": want.Coverage, "provenance": want.Provenance, "basis": want.Basis}
	r := newRoastRun(t, prInput(2), []string{"correctness"}, unready, true)
	r.assembled = RoastAssembled{Exit: 2, Fits: "unavailable", Cause: cause}
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)
	if incs := assemblerIncs(tr); !slices.Contains(incs, "assemblerLost") || slices.Contains(incs, "assembled") {
		t.Errorf("a failed assembly relay incremented %v, want assemblerLost and never assembled", incs)
	}
	if got := readinessArg(t, r); got != want {
		t.Errorf("readiness %+v, want %+v", got, want)
	}
	data, err := os.ReadFile(filepath.Join("records", roastTestSlug+"-roast-pr-2.md"))
	if err != nil {
		t.Fatal(err)
	}
	mustContain(t, "rendered report", string(data), "[review readiness incomplete]",
		"review readiness incomplete: coverage unknown, provenance unavailable; basis: "+want.Basis)
}

// A round whose review inputs could not be verified and which then degrades
// on them (assemble-args exit 2) carries the relayed cause in its result, on
// one line, so the caller records why, never a bare degraded. A round that
// goes on with unavailable readiness and degrades for another reason does not.
func TestDegradedRoundCarriesReviewInputsCause(t *testing.T) {
	cause := "review input selection: review-inputs exited 2:\ndispatch-text: review-inputs cannot verify captured commit e22c0b7:\n  EPERM: spawnSync git EPERM"
	oneLine := "review input selection: review-inputs exited 2: dispatch-text: review-inputs cannot verify captured commit e22c0b7: EPERM: spawnSync git EPERM"
	want := readinessOf(roastEvidence{Mode: ModePR, AssemblerRan: true, Assembled: RoastAssembled{Exit: 2, Cause: cause}})
	unready := map[string]any{"coverage": want.Coverage, "provenance": want.Provenance, "basis": want.Basis}
	for _, c := range []struct {
		name, failing string
		argv          []string
		steps         []wftest.Step
		want          string
	}{
		{"assemble-args exit 2", "assemble-args", []string{"bash", "/skills/super-roast/scripts/assemble-args"}, nil, oneLine},
		{"report write failed", "report write", []string{"bash", "-c", roastWriteReportScript}, prRound(panelSteps(true, false, true), okReport), ""},
	} {
		r := newRoastRun(t, prInput(2), []string{"correctness"}, unready, true)
		r.assembled = RoastAssembled{Exit: 2, Fits: "unavailable", Cause: cause}
		code := 2
		if c.failing == "report write" {
			code = 1
		}
		argv := slices.Clone(c.argv)
		for i := range argv {
			argv[i] = strings.ReplaceAll(argv[i], "/skills/", r.skills+"/")
		}
		wftest.Exit(r.world, code, argv...)
		tr := r.run(c.steps...)
		if !routed(tr, "super-roast/RoastDegraded") {
			t.Fatalf("%s: route %v does not end in RoastDegraded", c.name, tr.Route())
		}
		if got := settledRoastResult(t, tr).ReviewInputsUnavailable; got != c.want {
			t.Errorf("%s: degraded result's review-inputs cause %q, want %q", c.name, got, c.want)
		}
	}
}

// settledRoastResult is the result the harness's roast child settled with.
func settledRoastResult(t *testing.T, tr *wftest.Trace) RoastResult {
	t.Helper()
	for _, rec := range tr.Journal() {
		var d wf.ChildSettledData
		if rec.Kind != wf.JournalChildSettled || json.Unmarshal(rec.Data, &d) != nil || d.State != "rhSub" {
			continue
		}
		var res RoastResult
		if err := tr.DecodeValue(d.Result, &res); err != nil {
			t.Fatal(err)
		}
		return res
	}
	t.Fatal("the roast child never settled")
	return RoastResult{}
}

func TestDesignRoundReadinessFromCleanSpec(t *testing.T) {
	r := newRoastRun(t, designInput(2), []string{"premortem"}, readyOK, false)
	r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	if got, want := readinessArg(t, r), (RoastReadiness{Coverage: "complete", Provenance: "available",
		Basis: "settled tree @headsha: docs/spec.md"}); got != want {
		t.Errorf("clean spec readiness %+v, want %+v", got, want)
	}

	// Another path's changes do not matter; the spec's own do.
	for dirty, wantCov := range map[string]string{"docs/other.md": "complete", "docs/spec.md": "unknown"} {
		d := newRoastRun(t, designInput(2), []string{"premortem"}, readyOK, false)
		d.dirty = []string{dirty}
		d.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
		got := readinessArg(t, d)
		if got.Coverage != wantCov {
			t.Errorf("dirty %s: readiness %+v, want coverage %s", dirty, got, wantCov)
		}
		if wantCov == "unknown" && (got.Provenance != "unknown" || !strings.Contains(got.Basis, "docs/spec.md")) {
			t.Errorf("dirty spec readiness %+v, want unknown/unknown naming the spec", got)
		}
	}
}

func TestRoastConvergesOnRound2(t *testing.T) {
	// Round 2's panel refutes sfA, which the previous fix pass applied.
	r := newRoastRun(t, settledByFix(prInput(2), sfAKey), []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0))),
	}
	steps = append(steps, panelSteps(false, false, false)[:2]...)
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	if tr := r.run(steps...); !routed(tr, "super-roast/RoastConverged") {
		t.Errorf("complete readiness, round 2, no Blocking must converge: route %v", tr.Route())
	}
}

// The stub assemble-args writes the real reviewReadiness shape, from the flag
// or its unknown default.
func TestStubAssembleArgsWritesRealReadinessShape(t *testing.T) {
	t.Parallel()
	// Executable stub scripts live in the evals fixture, a sibling directory
	// of this package.
	script := filepath.Join("..", "evals", "testdata", "skills", "super-roast", "scripts", "assemble-args")
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	script, _ = filepath.Abs(script)
	run := func(extra ...string) RoastReadiness {
		t.Helper()
		out := filepath.Join(t.TempDir(), "args.json")
		argv := append([]string{script, "--mode", "pr", "--inputs", "x", "--out", out}, extra...)
		cmd := exec.Command("bash", argv...)
		cmd.Dir = t.TempDir()
		if b, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("assemble-args %v: %v\n%s", extra, err, b)
		}
		data, err := os.ReadFile(out)
		if err != nil {
			t.Fatal(err)
		}
		var doc struct {
			Readiness *RoastReadiness `json:"reviewReadiness"`
		}
		if err := json.Unmarshal(data, &doc); err != nil || doc.Readiness == nil {
			t.Fatalf("args JSON lacks reviewReadiness (%v): %s", err, data)
		}
		return *doc.Readiness
	}
	if got, want := run(), (RoastReadiness{Coverage: "unknown", Provenance: "unknown"}); got != want {
		t.Errorf("default readiness %+v, want %+v", got, want)
	}
	given := `{"coverage":"complete","provenance":"available","basis":"b"}`
	want := RoastReadiness{Coverage: "complete", Provenance: "available", Basis: "b"}
	if got := run("--review-readiness", given); got != want {
		t.Errorf("inline readiness %+v, want %+v", got, want)
	}
	file := filepath.Join(t.TempDir(), "r.json")
	if err := os.WriteFile(file, []byte(given), 0o644); err != nil {
		t.Fatal(err)
	}
	if got := run("--review-readiness", "@"+file); got != want {
		t.Errorf("@file readiness %+v, want %+v", got, want)
	}
}

func TestDomainLensGetsTemplate(t *testing.T) {
	r := newRoastRun(t, designInput(2), []string{"premortem"}, readyOK, false)
	steps := prRound(panelSteps(true, false, true), okReport)
	steps[0] = wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{"queueing"}})
	tr := r.run(steps...)
	wftest.AssertClass(t, tr, "RoastTriage", wf.Accepted)
	var found bool
	for _, in := range issued(t, tr, "RoastScoutRun") {
		if strings.Contains(in.Prompt, "DOMAIN-TEMPLATE category domain:queueing prior:") {
			found = true
		}
	}
	if !found {
		t.Fatalf("no scout prompt carries the domain template with queueing substituted; route %v", tr.Route())
	}
}

// TestDesignTriageDomainRunsThroughTemplate: triage answers in the shape its
// prompt prescribes, {lanes, domains}; a design-mode domain label becomes a
// domain:<label> lane that runs through the shared domain template.
func TestDesignTriageDomainRunsThroughTemplate(t *testing.T) {
	r := newRoastRun(t, designInput(2), []string{"premortem"}, readyOK, false)
	steps := prRound(panelSteps(true, false, true), okReport)
	steps[0] = wftest.SubmitAt("RoastTriage", json.RawMessage(`{"lanes":[],"domains":["integer-arithmetic"]}`))
	tr := r.run(steps...)
	wftest.AssertClass(t, tr, "RoastTriage", wf.Accepted)
	requireDomainScout(t, tr, "integer-arithmetic")
}

// TestTriageLiveAnswerAccepted: the exact answer the live eval's triage agent
// submitted (evidence/live-1 seq 210), which also carried a stale "activated" key.
func TestTriageLiveAnswerAccepted(t *testing.T) {
	r := newRoastRun(t, designInput(2), []string{"premortem"}, readyOK, false)
	steps := prRound(panelSteps(true, false, true), okReport)
	steps[0] = wftest.SubmitAt("RoastTriage", json.RawMessage(`{"activated":[{"name":"integer-arithmetic","core":false,"domain":"integer-arithmetic"}],"lanes":[],"domains":["integer-arithmetic"]}`))
	tr := r.run(steps...)
	wftest.AssertClass(t, tr, "RoastTriage", wf.Accepted)
	requireDomainScout(t, tr, "integer-arithmetic")
}

func requireDomainScout(t *testing.T, tr *wftest.Trace, domain string) {
	t.Helper()
	for _, in := range issued(t, tr, "RoastScoutRun") {
		if strings.Contains(in.Prompt, "DOMAIN-TEMPLATE category domain:"+domain+" prior:") {
			return
		}
	}
	t.Fatalf("no scout prompt carries the domain template with %s substituted; route %v", domain, tr.Route())
}

func TestEmptyDomainRefused(t *testing.T) {
	for _, name := range []string{"", "domain:"} {
		r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
		tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{name}, Domains: []string{}}))
		wftest.AssertClass(t, tr, "RoastTriage", wf.Refused)
	}
}

// TestTriageLanesAreGatedAgainstTheRoundsArgs: a lane the static tables know
// but this round's assembled args lack (a domain lane in PR mode, round 1's
// regression) is refused by the triage check, not issued as a dead scout.
func TestTriageLanesAreGatedAgainstTheRoundsArgs(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   RoastInput
		res  RoastTriageResult
	}{
		{"domain lane in PR mode", prInput(2), RoastTriageResult{Lanes: []string{}, Domains: []string{"queueing"}}},
		{"regression in round 1", prInput(1), RoastTriageResult{Lanes: []string{"regression"}, Domains: []string{}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRoastRun(t, tc.in, []string{"correctness"}, readyOK, false)
			tr := r.run(wftest.SubmitAt("RoastTriage", tc.res))
			wftest.AssertClass(t, tr, "RoastTriage", wf.Refused)
		})
	}
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"regression"}, Domains: []string{}}))
	wftest.AssertClass(t, tr, "RoastTriage", wf.Accepted)
}

func TestScoutSchemaHasNoSeverity(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	sc := issued(t, tr, "RoastScoutRun")
	if len(sc) == 0 {
		t.Fatal("no RoastScoutRun instruction issued")
	}
	if strings.Contains(sc[0].Prompt, `"severity"`) {
		t.Errorf("scout submission schema mentions severity:\n%s", sc[0].Prompt)
	}
	mustContain(t, "scout prompt", sc[0].Prompt, `"claim"`, `"evidence"`)
}

func TestScoutFindingWithoutSeverityAccepted(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", json.RawMessage(`{"findings":[{"claim":"c","location":"a.go:1","category":"x","external":false,"evidence":"e"}]}`)))
	wftest.AssertClass(t, tr, "RoastScoutRun", wf.Accepted)
	dd := issued(t, tr, "RoastDedupe")
	if len(dd) == 0 {
		t.Fatal("no RoastDedupe instruction issued")
	}
	mustContain(t, "dedupe prompt", dd[0].Prompt, `"id":0`, `"claim":"c"`, `"category":"correctness"`)
}

// TestHandAssembleArgsPathIsWhatFactsReads: the hand-assembly agent is told to
// write the args JSON at the very path the facts state reads, and a round whose
// assemble-args exits 4 goes through the agent to facts, which reads what the
// agent wrote.
func TestHandAssembleArgsPathIsWhatFactsReads(t *testing.T) {
	v := wf.Inspect(Roast().Def())
	hand := findState(t, v, "RoastHandAssemble")
	if !slices.ContainsFunc(hand.Inputs, func(in string) bool { return strings.Contains(in, "ARGS_PATH") && strings.Contains(in, roastArgsPath) }) {
		t.Errorf("RoastHandAssemble does not bind ARGS_PATH to %s: inputs %q", roastArgsPath, hand.Inputs)
	}
	facts := findState(t, v, "RoastRunFacts")
	if !slices.ContainsFunc(facts.Observes, func(o string) bool { return strings.Contains(o, roastArgsPath) }) {
		t.Errorf("RoastRunFacts does not observe %s: %q", roastArgsPath, facts.Observes)
	}

	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	argsFile := filepath.Join("records", roastTestSlug+"-roast-pr-2-args.json")
	data, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(argsFile); err != nil { // assemble-args wrote nothing: it exited 4
		t.Fatal(err)
	}
	r.skills = t.TempDir()
	if err := os.MkdirAll(filepath.Join(r.skills, "super-roast"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.skills, "super-roast", "hand-assemble-prompt.md"), []byte("hand assemble [ARGS_PATH] [ROAST_SKILL_DIR]"), 0o644); err != nil {
		t.Fatal(err)
	}
	wftest.Exit(r.world, 4, "bash", r.skills+"/super-roast/scripts/assemble-args")
	// The hand agent writes the args JSON where it was told to, before facts reads it.
	r.beforeRead = func() {
		if _, err := os.Stat(argsFile); err == nil {
			return
		}
		if err := os.WriteFile(argsFile, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	tr := r.run(wftest.SubmitAt("RoastHandAssemble", RoastHandArgs{}),
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}))
	if !routed(tr, "super-roast/RoastHandAssemble") || !routed(tr, "super-roast/RoastRunFacts") {
		t.Fatalf("exit 4 did not go hand assembly -> facts: %v", tr.Route())
	}
	got := issued(t, tr, "RoastHandAssemble")
	if len(got) != 1 {
		t.Fatalf("RoastHandAssemble issued %d times, want 1", len(got))
	}
	if gotPath := got[0].Inputs["ARGS_PATH"]; gotPath != argsFile {
		t.Errorf("ARGS_PATH bound to %q, want the path facts reads: %q", gotPath, argsFile)
	}
}

func standaloneEvidence(touched []string, touchedErr string) roastEvidence {
	return roastEvidence{Mode: ModePR, Base: "b", Head: "h", Standalone: true, Touched: touched, TouchedErr: touchedErr}
}

func TestStandaloneReadiness(t *testing.T) {
	t.Parallel()
	unavail := func(why string) RoastReadiness {
		return RoastReadiness{Coverage: "unknown", Provenance: "unavailable", Basis: "standalone pr b..h: " + why}
	}
	cases := []struct {
		name string
		ev   roastEvidence
		want RoastReadiness
	}{
		{"clean", standaloneEvidence([]string{"go/x.go"}, ""),
			RoastReadiness{Coverage: "complete", Provenance: "available", Basis: "standalone pr b..h: no run records in range"}},
		{"git error", standaloneEvidence(nil, "exit 128: bad revision"), unavail("git diff failed: exit 128: bad revision")},
		{"git error wins over touched", standaloneEvidence([]string{"go/x.go"}, "exit 128: bad revision"),
			unavail("git diff failed: exit 128: bad revision")},
	}
	for _, c := range cases {
		if got := readinessOf(c.ev); got != c.want {
			t.Errorf("%s: readiness %+v, want %+v", c.name, got, c.want)
		}
	}
}

func standaloneInput() RoastInput {
	// Re-confirms the finding the previous fix pass applied, so a clean round converges.
	in := settledByFix(prInput(2), prRoundKey)
	in.Readiness = ReadinessStandalone
	return in
}

// A standalone PR round reads the range's git diff and never assembles text;
// its readiness is complete, so a clean round converges.
func TestRoastStandalonePRSkipsAssembleText(t *testing.T) {
	r := newRoastRun(t, standaloneInput(), []string{"correctness"}, readyOK, false)
	r.noAssembler = true
	tr := r.run(prRound(panelSteps(true, false, false), okReport)...)
	if routed(tr, "super-roast/RoastAssembleText") || routed(tr, "super-roast/RoastAssembler") {
		t.Fatalf("standalone route %v visited the assembly", tr.Route())
	}
	for _, want := range []string{"super-roast/RoastStandaloneRange", "super-roast/RoastStandaloneReadiness", "super-roast/RoastConverged"} {
		if !routed(tr, want) {
			t.Errorf("route %v lacks %s", tr.Route(), want)
		}
	}
	if argv := shellArgv(r.world, "dispatch-text"); argv != nil {
		t.Errorf("dispatch-text ran: %v", argv)
	}
	// The readiness handed to assemble-args is the standalone derivation.
	mustContain(t, "assemble-args stdin", shellStdin(r.world, "assemble-args"),
		"standalone pr basesha..headsha: no run records in range")
}

// The run-backed code roast (empty readiness source) still assembles.
func TestSuperAutoCodeRoastStillAssembles(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)
	if !routed(tr, "super-roast/RoastAssembleText") || routed(tr, "super-roast/RoastStandaloneRange") {
		t.Fatalf("run-backed route %v", tr.Route())
	}
}

func TestRoastGroundReproduceAgreementSkipsRefute(t *testing.T) {
	for _, confirm := range []bool{true, false} {
		t.Run(strconv.FormatBool(confirm), func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			tr := r.run(prRound(panelSteps(confirm, confirm, confirm)[:2], okReport)...)
			seats := issued(t, tr, "RoastSeatJudge")
			if len(seats) != 2 {
				t.Fatalf("got %d seats, want ground/reproduce only", len(seats))
			}
			for _, seat := range seats {
				if strings.Contains(seat.Prompt, "SEAT refute") {
					t.Error("agreement dispatched refute")
				}
			}
			rep := issued(t, tr, "RoastReporter")
			if len(rep) != 1 {
				t.Fatalf("got %d reporters; route %v", len(rep), tr.Route())
			}
			route := "rejected"
			if confirm {
				route = "confirmed"
			}
			mustContain(t, "reporter", rep[0].Prompt, `"defaultRoute":"`+route+`"`, `"valid":2`)
		})
	}
}

func TestRoastSplitUsesOneRefute(t *testing.T) {
	for _, confirm := range []bool{true, false} {
		t.Run(strconv.FormatBool(confirm), func(t *testing.T) {
			r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
			vote := func(v bool) RoastSeatVote {
				if v {
					return RoastSeatVote{Verdict: "CONFIRM", Severity: "Should-fix", Evidence: "e"}
				}
				return RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "e"}
			}
			steps := []wftest.Step{seatStep(vote(true)), seatStep(vote(false)), seatStep(vote(confirm))}
			tr := r.run(prRound(steps, okReport)...)
			seats := issued(t, tr, "RoastSeatJudge")
			if len(seats) != 3 {
				t.Fatalf("got %d seats, want 3", len(seats))
			}
			mustContain(t, "tiebreak", seats[2].Prompt, "SEAT refute", `"id":"f1"`)
			rep := issued(t, tr, "RoastReporter")
			if len(rep) != 1 {
				t.Fatalf("got %d reporters", len(rep))
			}
			route := "rejected"
			if confirm {
				route = "confirmed"
			}
			mustContain(t, "reporter", rep[0].Prompt, `"defaultRoute":"`+route+`"`)
		})
	}
}

func TestRoastSevereFindingsHaveNoCap(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	withPanelCap(t, 1)
	steps := scoutedRound(12, func(i int) string { return "claim " + itoa(i) })
	for i := 0; i < 12; i++ {
		steps = append(steps, panelSteps(true, true, true)[:2]...)
	}
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if n := len(issued(t, tr, "RoastSeatJudge")); n != 24 {
		t.Fatalf("got %d seats, want 24 across 12 severe findings", n)
	}
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("got %d reporters", len(rep))
	}
	mustContain(t, "reporter", rep[0].Prompt, `"confirmedFindings":12`, `"panelCapped":false`)
}

func TestRoastNitFYIAreUnjudged(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}), wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA, sfB}}), wftest.SubmitAt("RoastDedupe", groupOf(group("Nit", 1, 0), group("FYI", 2, 1))), wftest.SubmitAt("RoastReporter", okReport))
	if n := len(issued(t, tr, "RoastSeatJudge")); n != 0 {
		t.Fatalf("got %d judges for Nit/FYI", n)
	}
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 {
		t.Fatalf("got %d reporters", len(rep))
	}
	mustContain(t, "reporter", rep[0].Prompt, `"unjudgedFindings":2`, `"tier":"unjudged"`, `"defaultRoute":"unjudged"`, `"id":"f1"`, `"id":"f2"`)
}

func TestRoastDispatchPreservesRank12(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	steps := scoutedRound(12, func(i int) string { return "rank claim " + itoa(i) })
	for i := 0; i < 12; i++ {
		steps = append(steps, panelSteps(true, true, true)[:2]...)
	}
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) != 24 {
		t.Fatalf("got %d seats, want 24", len(seats))
	}
	for i := 0; i < 12; i++ {
		for _, seat := range seats[2*i : 2*i+2] {
			mustContain(t, "ranked seat", seat.Prompt, `"id":"f`+itoa(i+1)+`"`)
		}
	}
}

// settledRoastReport is the report ref the harness's roast child settled with.
func settledRoastReport(t *testing.T, tr *wftest.Trace) wf.Ref[RoastReport] {
	t.Helper()
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalChildSettled {
			continue
		}
		var d wf.ChildSettledData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		if d.State != "rhSub" {
			continue // a scout or judge Map child
		}
		var res struct {
			Report wf.Ref[RoastReport] `json:"report"`
		}
		if err := tr.DecodeValue(d.Result, &res); err != nil {
			t.Fatal(err)
		}
		return res.Report
	}
	t.Fatal("the roast child never settled")
	return wf.Ref[RoastReport]{}
}

// A round that degrades because the report write failed wrote no report, so
// its result names none; a round whose write succeeded names the report.
func TestRoastDegradedResultNamesOnlyAWrittenReport(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, true)
	wftest.Exit(r.world, 1, "bash", "-c", roastWriteReportScript)
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)
	if !routed(tr, "super-roast/RoastDegraded") {
		t.Fatalf("route %v does not end in RoastDegraded", tr.Route())
	}
	if p := settledRoastReport(t, tr).Path; p != "" {
		t.Errorf("degraded round names report %q, which was never written", p)
	}

	ok := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, true)
	tr = ok.run(prRound(panelSteps(true, false, true), okReport)...)
	if want := absoluteTestPath(t, "records/"+roastTestSlug+"-roast-pr-2.md"); settledRoastReport(t, tr).Path != want {
		t.Errorf("written round names report %q, want %q", settledRoastReport(t, tr).Path, want)
	}
}

// A redesign cycle settles the carried findings once; the next round keeps its
// own findings, and the stamp stops a second reset.
func TestDispositionResetForRedesign(t *testing.T) {
	t.Parallel()
	f := ReportFinding{Severity: "HIGH", Location: "a.go:1", Claim: "c", Evidence: "e"}
	carried := FindingDisposition{Confirmed: []ReportFinding{f}, Applied: []string{"x"}}
	if got := carried.resetForRedesign(0); len(got.Confirmed) != 1 {
		t.Fatalf("no redesign must keep the record, got %+v", got)
	}
	reset := carried.resetForRedesign(1)
	if len(reset.Confirmed) != 0 || len(reset.Applied) != 0 || len(openConfirmed(nil, reset)) != 0 {
		t.Fatalf("redesign must settle the carried findings, got %+v", reset)
	}
	next := reset.merge(FindingDisposition{Confirmed: []ReportFinding{f}})
	if again := next.resetForRedesign(1); len(again.Confirmed) != 1 {
		t.Fatalf("a later round's findings must survive the same cycle, got %+v", again)
	}
	if again := next.resetForRedesign(2); len(again.Confirmed) != 0 {
		t.Fatalf("a second redesign must reset again, got %+v", again)
	}
}

// pinClaudeHarness checks the harness markers TestMain pins: CLAUDECODE on,
// the other two off, whatever session launched the test.
func pinClaudeHarness(t *testing.T) {
	t.Helper()
	for _, k := range harnessMarkers {
		if want := map[bool]string{true: "1"}[k == "CLAUDECODE"]; os.Getenv(k) != want {
			t.Fatalf("harness marker %s = %q, want %q (TestMain pins them)", k, os.Getenv(k), want)
		}
	}
}

// roastHeader runs one round and returns the rendered report markdown.
func roastHeader(t *testing.T, in RoastInput, roster []string, steps []wftest.Step) (md string, r *roastRun, tr *wftest.Trace) {
	t.Helper()
	pinClaudeHarness(t)
	r = newRoastRun(t, in, roster, readyOK, true)
	tr = r.run(steps...)
	data, err := os.ReadFile(filepath.Join("records", roastTestSlug+"-roast-"+string(in.Mode)+"-"+strconv.Itoa(in.Iteration)+".md"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data), r, tr
}

func profiled(rep RoastReportResult, profile string) RoastReportResult {
	rep.Profile = profile
	return rep
}

// The roast with no profile param shows the reporter's inferred profile, and
// the source is inferred: this is what superauto's roasts render, since it
// passes no profile.
func TestRoastHeaderInferredProfile(t *testing.T) {
	md, _, _ := roastHeader(t, prInput(2), []string{"correctness"}, prRound(panelSteps(true, false, true), profiled(okReport, "single-operator tool")))
	mustContain(t, "PR header", md, "Scope: code only; excluding ", "profile (assumed): single-operator tool (inferred)\n")
	if strings.Contains(md, "(supplied)") {
		t.Errorf("an unsupplied profile rendered as supplied:\n%s", md)
	}
}

// A reporter that returns no profile leaves the header on the observed args
// profile (inferred), not a blank line.
func TestRoastHeaderEmptyReporterProfileFallsBack(t *testing.T) {
	md, _, _ := roastHeader(t, prInput(2), []string{"correctness"}, prRound(panelSteps(true, false, true), profiled(okReport, "")))
	mustContain(t, "PR header", md, "profile (assumed): PROFILE-TEXT (inferred)\n")
}

// A supplied profile wins over whatever the reporter returned, renders as
// supplied, and reaches the reporter's prompt; the source never follows the
// reporter's output.
func TestRoastHeaderSuppliedProfile(t *testing.T) {
	in := prInput(2)
	in.Profile = "  production payments service  "
	rep := profiled(okReport, "reporter guess")
	rep.ProfileSource = ProfileInferred // a reporter that claims inferred must not matter
	md, _, tr := roastHeader(t, in, []string{"correctness"}, prRound(panelSteps(true, false, true), rep))
	mustContain(t, "PR header", md, "profile (assumed): production payments service (supplied)\n")
	if strings.Contains(md, "reporter guess") {
		t.Errorf("the reporter's profile overrode the supplied one:\n%s", md)
	}
	mustContain(t, "reporter prompt", issued(t, tr, "RoastReporter")[0].Prompt, "production payments service")
}

func TestRoastHeaderDesignScope(t *testing.T) {
	md, _, _ := roastHeader(t, designInput(2), []string{"premortem"}, designRound(profiled(okReport, "design spike")))
	first, _, _ := strings.Cut(md, "\n")
	if want := "Scope: design documents: docs/spec.md"; first != want {
		t.Errorf("design header opens with %q, want %q", first, want)
	}
	mustContain(t, "design header", md, "mode: design", "profile (assumed): design spike (inferred)")
}

// The deduper's prompt carries the pooled findings once: the template's
// {{FINDINGS_JSON}} token holds them, and the Inputs block does not repeat
// them (item 59(b)). The instruction's inputs keep them for the record.
func TestRoastDedupeCarriesTheFindingsOnce(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	tr := r.run(prRound(panelSteps(true, false, true), okReport)...)
	got := issued(t, tr, "RoastDedupe")
	if len(got) != 1 {
		t.Fatalf("RoastDedupe issued %d times", len(got))
	}
	p := got[0].Prompt
	if n := strings.Count(p, sfA.Claim); n != 1 {
		t.Errorf("the dedupe prompt carries finding %q %d times, want once:\n%s", sfA.Claim, n, p)
	}
	if strings.Contains(p, "### FINDINGS_JSON") {
		t.Errorf("the Inputs block repeats the findings:\n%s", p)
	}
	if !strings.Contains(got[0].Inputs["FINDINGS_JSON"], sfA.Claim) {
		t.Errorf("the instruction's inputs lost the findings: %v", got[0].Inputs)
	}
}

// ---------------------------------------------------------------- judge filter

// filterLedger is a ledger holding one open entry per (location, claim) pair, then
// the given status moves applied to the named claims.
func filterLedger(t *testing.T, open [][2]string, move map[string]func(LedgerEntry) (LedgerEntry, error)) Ledger {
	t.Helper()
	l := NewLedger()
	for _, lc := range open {
		l = l.Merge(SourceDesignRoast, 1, []Finding{RoastFindingInput(lc[0], lc[1], "Should-fix")})
	}
	for claim, mv := range move {
		for _, lc := range open {
			if lc[1] != claim {
				continue
			}
			e, ok := l.Entry(RoastID(lc[0], lc[1]))
			if !ok {
				t.Fatalf("no entry for %q", claim)
			}
			e, err := mv(e)
			if err != nil {
				t.Fatal(err)
			}
			l = l.Update(e)
		}
	}
	return l
}

func deferEntry(e LedgerEntry) (LedgerEntry, error) { return Defer(e, "infeasible: needs hardware") }
func applyEntry(e LedgerEntry) (LedgerEntry, error) { return Apply(e, "spw-1", "abc123") }

// filterRound runs a design round whose one scout finds the given findings, each
// its own Should-fix group, against the ledger (nil: no findings file) and the
// spec text. Every judged group is confirmed by its first two seats. It returns the claims the
// judges were handed and the reporter prompt.
func filterRound(t *testing.T, in RoastInput, l *Ledger, spec string, finds []RoastScoutFinding, judged int) (claims []string, reporter string, tr *wftest.Trace) {
	t.Helper()
	r := newRoastRun(t, in, []string{"premortem"}, readyOK, false)
	if l != nil {
		if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.MkdirAll("docs", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("docs/spec.md", []byte(spec), 0o644); err != nil {
		t.Fatal(err)
	}
	var groups []RoastDedupeGroup
	for i := range finds {
		groups = append(groups, group("Should-fix", i+1, i))
	}
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: finds}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{}}),
		wftest.SubmitAt("RoastDedupe", groupOf(groups...)),
	}
	for i := 0; i < judged; i++ {
		steps = append(steps, panelSteps(true, true, true)[:2]...)
	}
	tr = r.run(append(steps, wftest.SubmitAt("RoastReporter", okReport))...)
	for _, d := range issued(t, tr, "RoastSeatJudge") {
		for _, f := range finds {
			if strings.Contains(d.Prompt, f.Claim) && !slices.Contains(claims, f.Claim) {
				claims = append(claims, f.Claim)
			}
		}
	}
	slices.Sort(claims)
	return claims, issued(t, tr, "RoastReporter")[0].Prompt, tr
}

func sFind(location, claim string) RoastScoutFinding {
	return RoastScoutFinding{Claim: claim, Location: location, Category: "x", Evidence: "evidence"}
}

func TestRoastJudgeFilterSkipsDeferredAndJudgesApplied(t *testing.T) {
	fs := []RoastScoutFinding{sFind("Alpha", "deferred claim"), sFind("Beta", "applied claim"), sFind("Gamma", "new claim")}
	l := filterLedger(t, [][2]string{{"Alpha", "deferred claim"}, {"Beta", "applied claim"}},
		map[string]func(LedgerEntry) (LedgerEntry, error){"deferred claim": deferEntry, "applied claim": applyEntry})
	claims, reporter, tr := filterRound(t, designInput(1), &l, "# Spec\n", fs, 2)
	if want := []string{"applied claim", "new claim"}; !slices.Equal(claims, want) {
		t.Errorf("judged %v, want %v (the deferred group is dropped, the applied one is judged)", claims, want)
	}
	mustContain(t, "reporter prompt", reporter, "1 known")
	if !routed(tr, "super-roast/RoastNotConverged") {
		t.Errorf("route %v", tr.Route())
	}
}

func TestRoastJudgeFilterMissingLedgerDropsNothing(t *testing.T) {
	fs := []RoastScoutFinding{sFind("Alpha", "claim one"), sFind("Beta", "claim two")}
	claims, reporter, _ := filterRound(t, designInput(1), nil, "# Spec\n", fs, 2)
	if want := []string{"claim one", "claim two"}; !slices.Equal(claims, want) {
		t.Errorf("judged %v, want %v", claims, want)
	}
	if strings.Contains(reporter, "known") {
		t.Errorf("a round that dropped nothing reports known groups:\n%s", reporter)
	}
}

const filterSpec = "# Spec\n\n## Alpha\n\nbody\n\n## Beta\n\nbody\n"

func TestRoastJudgeFilterDeltaJudgesAnchoredOrNew(t *testing.T) {
	in := designInput(2)
	in.Delta = []string{"Alpha"}
	fs := []RoastScoutFinding{
		sFind("Alpha, para 1", "in delta, known"), sFind("Beta, para 2", "out of delta, known"), sFind("Beta, para 3", "out of delta, new")}
	l := filterLedger(t, [][2]string{{"Alpha, para 1", "in delta, known"}, {"Beta, para 2", "out of delta, known"}}, nil)
	claims, reporter, tr := filterRound(t, in, &l, filterSpec, fs, 2)
	if want := []string{"in delta, known", "out of delta, new"}; !slices.Equal(claims, want) {
		t.Errorf("judged %v, want %v (only the out-of-delta known group is dropped)", claims, want)
	}
	mustContain(t, "reporter prompt", reporter, "1 known")
	mustContain(t, "scout prompt", issued(t, tr, "RoastScoutRun")[0].Prompt, "sections: \n```\nReview only these sections", "- Alpha") // a multi-line value binds as a fenced block
}

func TestRoastJudgeFilterDeltaKeepsAppliedAndUnresolvedLocations(t *testing.T) {
	in := designInput(2)
	in.Delta = []string{"Alpha"}
	fs := []RoastScoutFinding{sFind("Beta, para 2", "applied outside delta"), sFind("nowhere at all", "unresolved location")}
	l := filterLedger(t, [][2]string{{"Beta, para 2", "applied outside delta"}, {"nowhere at all", "unresolved location"}},
		map[string]func(LedgerEntry) (LedgerEntry, error){"applied outside delta": applyEntry})
	claims, reporter, _ := filterRound(t, in, &l, filterSpec, fs, 2)
	if want := []string{"applied outside delta", "unresolved location"}; !slices.Equal(claims, want) {
		t.Errorf("judged %v, want %v", claims, want)
	}
	if strings.Contains(reporter, "known") {
		t.Errorf("nothing was dropped, yet the header counts known groups:\n%s", reporter)
	}
}

func TestRoastJudgeFilterPure(t *testing.T) {
	t.Parallel()
	l := filterLedger(t, [][2]string{{"Beta", "open"}, {"Beta", "deferred"}}, map[string]func(LedgerEntry) (LedgerEntry, error){"deferred": deferEntry})
	gs := []RoastFinding{{Location: "Beta", Claim: "open"}, {Location: "Beta", Claim: "deferred"}, {Location: "Beta", Claim: "unseen"}}
	kept, n := judgeFilter(gs, l, filterSpec, nil)
	if n != 1 || len(kept) != 2 || kept[0].Claim != "open" || kept[1].Claim != "unseen" {
		t.Errorf("no delta: kept %v, dropped %d; want only the deferred group dropped", kept, n)
	}
	kept, n = judgeFilter(gs, l, filterSpec, []string{"Alpha"})
	if n != 2 || len(kept) != 1 || kept[0].Claim != "unseen" {
		t.Errorf("delta Alpha: kept %v, dropped %d; want only the new group kept", kept, n)
	}
	if kept, n = judgeFilter(gs, NewLedger(), filterSpec, []string{"Alpha"}); n != 0 || len(kept) != 3 {
		t.Errorf("empty ledger: kept %d, dropped %d; want nothing dropped", len(kept), n)
	}
}

// ---------------------------------------------------------------- round exit ledger merge

// readRoundLedger is the findings ledger a roast round left under records.
func readRoundLedger(t *testing.T) Ledger {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("records", FindingsPath))
	if err != nil {
		t.Fatalf("the round wrote no ledger: %v", err)
	}
	l, err := Parse(string(b))
	if err != nil {
		t.Fatal(err)
	}
	return l
}

// One round's confirmed Blocking lands in findings.json under the passed Source,
// at the panel's severity and the deduper's claim; the reporter's differing
// severity and decorated claim add a key and change no id.
func TestRoastRoundExitMergesConfirmedIntoLedger(t *testing.T) {
	for _, src := range []Source{SourceDesignRoast, SourceAmendRoast} {
		in := designInput(1)
		in.Source = src
		rep := okReport
		rep.Verdict = "Blocking"
		rep.Confirmed = []ReportFinding{{Severity: "Should-fix", Location: "`a.go:1`", Claim: "claim a (still-open, see iteration 1)", Evidence: "e"}}
		r := newRoastRun(t, in, []string{"premortem"}, readyOK, false)
		r.run(designRoundWith(panelStepsAt("Blocking", true, false, true), rep)...)
		l := readRoundLedger(t)
		e, ok := l.Entry(RoastID("a.go:1", "claim a"))
		if !ok || len(l.Entries) != 1 {
			t.Fatalf("%s: ledger %+v, want the one entry for \"claim a\"", src, l.Entries)
		}
		if e.Source != src || e.Severity != "Blocking" || e.Status != StatusOpen || e.Text != "claim a" {
			t.Errorf("%s: entry %+v, want source %s, Blocking, open, the deduper's claim", src, e, src)
		}
		for _, k := range []string{"[Blocking] a.go:1", "[Should-fix] `a.go:1`"} {
			if !slices.Contains(e.Keys, k) {
				t.Errorf("%s: keys %v lack %q", src, e.Keys, k)
			}
		}
		if len(e.History) != 1 || e.History[0].Round != 1 || e.History[0].Source != src || e.History[0].Event != EventMerged {
			t.Errorf("%s: history %+v, want one merged event of round 1", src, e.History)
		}
	}
}

// Spec §I5: a ledger with an applied entry, a round whose scouts re-report it:
// the group passes the pre-judge filter, the judges confirm it, and the round
// exit reopens it. A reporter that decorates the claim changes no id.
func TestRoastRoundExitReopensAppliedEntry(t *testing.T) {
	l := filterLedger(t, [][2]string{{"a.go:1", "claim a"}}, map[string]func(LedgerEntry) (LedgerEntry, error){"claim a": applyEntry})
	if e, _ := l.Entry(RoastID("a.go:1", "claim a")); e.Status != StatusApplied {
		t.Fatalf("fixture entry is %s, want applied", e.Status)
	}
	rep := okReport
	rep.Verdict = "Should-fix"
	rep.Confirmed = []ReportFinding{{Severity: "Should-fix", Location: "a.go:1", Claim: "claim a (still-open, see iteration 1)", Evidence: "e"}}
	r := newRoastRun(t, designInput(2), []string{"premortem"}, readyOK, false)
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := r.run(designRound(rep)...)
	if got := issued(t, tr, "RoastSeatJudge"); len(got) == 0 || !strings.Contains(got[0].Prompt, "claim a") {
		t.Fatalf("the applied entry's group never reached the judges: %v", got)
	}
	out := readRoundLedger(t)
	e, ok := out.Entry(RoastID("a.go:1", "claim a"))
	if !ok || len(out.Entries) != 1 {
		t.Fatalf("ledger %+v, want the one original entry", out.Entries)
	}
	if e.Status != StatusOpen {
		t.Errorf("status %s, want open (reopened)", e.Status)
	}
	last := e.History[len(e.History)-1]
	if last.Event != EventReopened || last.Round != 2 || !slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventMerged && ev.Round == 2 }) {
		t.Errorf("history %+v, want a round-2 merged event then reopened", e.History)
	}
}

// An empty Source, or one that is no roast source, is a definition error: the
// round degrades and writes no ledger.
func TestRoastEmptySourceDegrades(t *testing.T) {
	for _, src := range []Source{"", SourceFinalReview} {
		in := designInput(1)
		in.Source = src
		r := newRoastRun(t, in, []string{"premortem"}, readyOK, false)
		tr := r.run(wftest.Resume()) // drives the run: the pre-flight fails before any agent is asked
		if v := roastResultOf(t, tr).Verdict; v != Degraded {
			t.Errorf("source %q: verdict %q, want %q", src, v, Degraded)
		}
		if _, err := os.Stat(filepath.Join("records", FindingsPath)); err == nil {
			t.Errorf("a round with source %q wrote a ledger", src)
		}
	}
}

// Spec I1 writer 1: a round that confirms nothing still merges, so its
// RoundMark is recorded, for the design and the code roast alike.
func TestRoastRoundExitRecordsMarkWithNothingConfirmed(t *testing.T) {
	for _, mode := range []struct {
		name, roster string
		in           RoastInput
		run          func(*roastRun) *wftest.Trace
	}{
		{"design", "premortem", designInput(2), func(r *roastRun) *wftest.Trace {
			return r.run(designRoundWith(panelSteps(true, false, false), okReport)...)
		}},
		{"code", "correctness", prInput(3), func(r *roastRun) *wftest.Trace {
			return r.run(prRound(panelSteps(true, false, false), okReport)...)
		}},
	} {
		mode.run(newRoastRun(t, mode.in, []string{mode.roster}, readyOK, false))
		l := readRoundLedger(t)
		if len(l.Entries) != 0 {
			t.Errorf("%s: entries %+v, want none", mode.name, l.Entries)
		}
		if len(l.Rounds) != 1 || l.Rounds[0].Source != mode.in.Source || l.Rounds[0].Round != mode.in.Iteration {
			t.Errorf("%s: rounds %+v, want one mark for %s round %d", mode.name, l.Rounds, mode.in.Source, mode.in.Iteration)
		}
	}
}

// Review fix: a scout that re-reports a claimed finding at FYI sends its group
// below the judges; the round's mark names it unjudged, so the round settles
// no claim on it.
func TestRoastSeverityDroppedGroupIsUnjudged(t *testing.T) {
	r := newRoastRun(t, prInput(2), []string{"correctness"}, readyOK, false)
	r.run(
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Nit", 1, 0))),
		wftest.SubmitAt("RoastReporter", okReport),
	)
	l := readRoundLedger(t)
	if len(l.Rounds) != 1 || !slices.Contains(l.Rounds[0].Unjudged, RoastID(sfA.Location, sfA.Claim)) {
		t.Errorf("rounds %+v, want the Nit group's id in Unjudged", l.Rounds)
	}
}

func absoluteTestPath(t *testing.T, value string) string {
	t.Helper()
	result, err := filepath.Abs(value)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

// ---------------------------------------------------------------- scout families

// TestRoastScoutsBothTagsFamilies: with scouts=both each lane also runs on
// the other family, in the same fan-out; the raw pool tags each finding
// with the harness that raised it (wf.HarnessOf: claude for the test
// coordinator, codex for its other family), and a merged finding carries
// both to the deduper, the seats and the reporter.
func TestRoastScoutsBothTagsFamilies(t *testing.T) {
	in := settledByFix(prInput(2), prRoundKey)
	in.Options.Scouts = ScoutsBoth
	r := newRoastRun(t, in, []string{"correctness"}, readyOK, false)
	steps := []wftest.Step{
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastScoutRunOther", RoastScoutResult{Findings: []RoastScoutFinding{sfD}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Should-fix", 1, 0, 1))),
	}
	steps = append(steps, panelSteps(true, false, false)...)
	steps = append(steps, wftest.SubmitAt("RoastReporter", okReport))
	tr := r.run(steps...)
	if n, m := len(issued(t, tr, "RoastScoutRun")), len(issued(t, tr, "RoastScoutRunOther")); n != 1 || m != 1 {
		t.Fatalf("%d home and %d other-family scout instructions, want 1 and 1; route %v", n, m, tr.Route())
	}
	if p := issued(t, tr, "RoastScoutRunOther")[0].Prompt; !strings.Contains(p, "correctness") {
		t.Errorf("the other-family scout did not get the lane's prompt:\n%s", p)
	}
	dd := issued(t, tr, "RoastDedupe")
	if len(dd) != 1 {
		t.Fatalf("%d dedupe instructions; route %v", len(dd), tr.Route())
	}
	mustContain(t, "dedupe prompt", dd[0].Prompt, `"family":"claude"`, `"family":"codex"`)
	seats := issued(t, tr, "RoastSeatJudge")
	if len(seats) == 0 {
		t.Fatalf("no seat instructions; route %v", tr.Route())
	}
	mustContain(t, "seat prompt", seats[0].Prompt, `"families":["claude","codex"]`)
	mustContain(t, "reporter prompt", issued(t, tr, "RoastReporter")[0].Prompt, `"families":["claude","codex"]`)
	if !routed(tr, "super-roast/RoastConverged") {
		t.Errorf("route %v does not end in RoastConverged", tr.Route())
	}
}

// TestRoastScoutsSameRunsNoOtherFamily: the default leaves the other-family
// state unvisited and the pool tagged with the coordinator's harness only.
func TestRoastScoutsSameRunsNoOtherFamily(t *testing.T) {
	r := newRoastRun(t, settledByFix(prInput(2), prRoundKey), []string{"correctness"}, readyOK, false)
	tr := r.run(script(
		wftest.SubmitAt("RoastTriage", RoastTriageResult{Lanes: []string{}, Domains: []string{}}),
		wftest.SubmitAt("RoastScoutRun", RoastScoutResult{Findings: []RoastScoutFinding{sfA}}),
		wftest.SubmitAt("RoastDedupe", groupOf(group("Nit", 1, 0))), // a Nit is reported unjudged
		wftest.SubmitAt("RoastReporter", okReport),
	)...)
	if n := len(issued(t, tr, "RoastScoutRunOther")); n != 0 {
		t.Errorf("%d other-family scout instructions under scouts=same, want 0", n)
	}
	dd := issued(t, tr, "RoastDedupe")
	if len(dd) != 1 {
		t.Fatalf("%d dedupe instructions; route %v", len(dd), tr.Route())
	}
	if p := dd[0].Prompt; !strings.Contains(p, `"family":"claude"`) || strings.Contains(p, `"family":"codex"`) {
		t.Errorf("dedupe pool families under scouts=same:\n%s", p)
	}
}

func TestScoutFamiliesOptionRefusesUnknown(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]ScoutFamilies{`{}`: "", `{"scouts":"same"}`: ScoutsSame, `{"scouts":"both"}`: ScoutsBoth} {
		var o Options
		if err := json.Unmarshal([]byte(in), &o); err != nil || o.Scouts != want {
			t.Errorf("%s: scouts %q, %v; want %q", in, o.Scouts, err, want)
		}
	}
	var o Options
	if err := json.Unmarshal([]byte(`{"scouts":"codex"}`), &o); err == nil || !strings.Contains(err.Error(), `scouts "codex"`) {
		t.Errorf("an unknown scouts value: %v, want a refusal", err)
	}
}

func TestWithOtherFamilyAndPooling(t *testing.T) {
	t.Parallel()
	lanes := []RoastLane{{Name: "correctness"}, {Name: "domain:queueing", Domain: "queueing"}}
	if got := withOtherFamily(lanes, ""); len(got) != 2 {
		t.Fatalf("scouts unset: %d lanes, want 2", len(got))
	}
	both := withOtherFamily(lanes, ScoutsBoth)
	keys := []string{}
	for _, l := range both {
		keys = append(keys, laneKey(l))
	}
	if want := []string{"correctness", "domain:queueing", "correctness@other", "domain:queueing@other"}; !slices.Equal(keys, want) {
		t.Errorf("keys %v, want %v", keys, want)
	}
	if lanes[0].Other {
		t.Error("withOtherFamily changed its input")
	}
	j := wf.MapResult[string, RoastScoutResult]{Items: map[string]wf.Instance[RoastScoutResult]{
		"correctness":       {Result: RoastScoutResult{Lane: "correctness", Family: "claude", Findings: []RoastScoutFinding{sfA}}},
		"correctness@other": {Result: RoastScoutResult{Lane: "correctness", Family: "codex", Findings: []RoastScoutFinding{sfD}}},
		"security@other":    {Result: RoastScoutResult{Lane: "security", Family: "codex", Unavailable: true}},
	}}
	raw := pooledFindings(nil, j)
	if len(raw) != 2 || raw[0].Family != "claude" || raw[1].Family != "codex" || raw[1].Category != "correctness" {
		t.Fatalf("pool %+v", raw)
	}
	if f := mergeGroup(raw, group("Should-fix", 1, 0, 1)); !slices.Equal(f.Families, []string{"claude", "codex"}) || !slices.Equal(f.blind().Families, f.Families) {
		t.Errorf("merged families %v, blind %v", f.Families, f.blind().Families)
	}
	if n := otherFamilyLost(j); n != 1 {
		t.Errorf("otherFamilyLost %d, want 1", n)
	}
}
