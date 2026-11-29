package superauto

import (
	"fmt"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// capWalk follows declared edges from start through states, counting entries.
// At each arrival at a state with a MaxVisits Budget it evaluates the Budget
// string ("2 + roastCodeRound") over the counters; arrival N+1 takes the edge
// labelled over[state] instead of entering (counted as entries["over:"+state]).
// Otherwise the state is entered and the edge labelled pick(state, entry,
// counters) is taken, applying the "inc <name>" effects the view shows on it.
// It stops at a terminal or where pick returns "", and fails the test after 500
// arrivals.
//
// Route candidates (OnRoute, Route) are declared edges, so their effects are in
// the view and take applies them like any other edge's; pick only chooses the
// label the closure would return. The helpers the closures call
// (onceLeft) are called from pick, so the walk exercises the
// shipped decision. A scoped counter ("name/scope") is zeroed when its scope
// counter rises, as the executor must; the view lists a scope Inc before the
// scoped Incs on one edge, so applying effects in order is the documented order.
func capWalk(t *testing.T, states []wf.StateView, start string, over map[string]string,
	pick func(state string, entry int, counters map[string]int) string,
	counters map[string]int) (entries map[string]int, end string) {
	t.Helper()
	byName := map[string]wf.StateView{}
	for _, s := range states {
		byName[s.Name] = s
	}
	eval := func(budget string) int {
		n := 0
		for _, term := range strings.Split(budget, " + ") {
			if k, err := strconv.Atoi(term); err == nil {
				n += k
			} else {
				n += counters[term]
			}
		}
		return n
	}
	take := func(s wf.StateView, label string) string {
		for _, e := range s.Edges {
			if e.Label != label {
				continue
			}
			for _, ef := range e.Effects {
				if name, ok := strings.CutPrefix(ef, "inc "); ok {
					counters[name]++
					for k := range counters {
						if strings.HasSuffix(k, "/"+name) {
							counters[k] = 0
						}
					}
				}
			}
			return e.To
		}
		t.Fatalf("%s has no edge %q", s.Name, label)
		return ""
	}
	entries = map[string]int{}
	at := start
	for arrivals := 0; arrivals < 2000; arrivals++ {
		s, ok := byName[at]
		if !ok {
			t.Fatalf("no state %s", at)
		}
		if s.Kind == "terminal" {
			return entries, at
		}
		if s.MaxVisits != "" && entries[at] >= eval(s.MaxVisits) {
			label, ok := over[at]
			if !ok {
				t.Fatalf("%s reached its cap %q with no over edge named", at, s.MaxVisits)
			}
			entries["over:"+at]++
			at = take(s, label)
			continue
		}
		entries[at]++
		label := pick(at, entries[at], counters)
		// Snapshot states are deterministic persistence barriers, not decisions.
		if len(s.Edges) == 1 && (s.Edges[0].Label == "write snapshot" || s.Edges[0].Label == "snapshot persisted") {
			label = s.Edges[0].Label
		}
		if s.Kind == "compute" && len(s.Route) == 1 && s.Route[0] == "snapshot persisted" {
			requireSnapshotStopEdges(t, s, "snapshot verification failed", "snapshot readback unavailable")
			label = "snapshot persisted" // this walk models verified file readback
		}
		if isGraphGate(s) {
			label = GraphGateSoundLabel // and where every write left the tree sound
		}
		if at == "StepTriggers" {
			label = "ledger triggers read" // a deterministic read: this walk models a readable ledger
		}
		if at == "StepSelect" {
			label = "step-back dispatched" // this walk's rounds keep a finding open above Nit
		}
		if label == "" {
			return entries, at
		}
		at = take(s, label)
	}
	t.Fatalf("walk from %s did not end in 2000 arrivals", start)
	return nil, ""
}

// follow builds a pick that takes table[state]; special sees the state first
// and returns ("", false) to defer to the table. A state in neither stops the
// walk.
func follow(table map[string]string, special func(state string, entry int, c map[string]int) (string, bool)) func(string, int, map[string]int) string {
	return func(state string, entry int, c map[string]int) string {
		if special != nil {
			if l, ok := special(state, entry, c); ok {
				return l
			}
		}
		return table[state]
	}
}

func assertWalk(t *testing.T, entries map[string]int, end, wantEnd string, want map[string]int) {
	t.Helper()
	if end != wantEnd {
		t.Errorf("walk ended at %s, want %s (entries %v)", end, wantEnd, entries)
	}
	for k, v := range want {
		if entries[k] != v {
			t.Errorf("entries[%s] = %d, want %d (entries %v)", k, entries[k], v, entries)
		}
	}
}

var topCapOver = map[string]string{
	"Code":           "relaunch bound spent: collect with the stalled status",
	"ReportCollect":  "collection call never repaired: recover landed fixes",
	"StepLedger":     "ledger degraded: step-back without it",
	"StepBack":       "step-back call never repaired: cap and thrash test",
	"CapThrashTest":  "round cap reached: past the deepest depth schedule",
	"ReenterCode":    "relaunch bound spent: collect with the stalled status",
	"AmendDesign":    "redesign budget spent: park, local fix",
	"RegressionPass": "relaunch bound spent",
	"Report":         "status call never repaired: nothing can move",
}

// fixLoop is the normal path of one fix-loop round, from CodeLanded back to it.
var fixLoop = map[string]string{
	"CodeLanded":            "code landed: roast round",
	"ScopeGradeFirstReview": "revalidate scope receipt at the original edge",
	"ScopeApplyReview":      "scope-approved first integrated review",
	"CodeRoastCycle":        "dispatch the frozen code roast",

	"RoastCode":         "findings: read the report result",
	"RoundArg":          "round named, select its current work",
	"CodeRoundWork":     "inspect the current report",
	"ConvergedTest":     "not converged: step back",
	"StepKeys":          "keys file written",
	"StepLedger":        "ledger rebuilt",
	"StepBackAgent":     "step-back written",
	"StepBack":          "record valid",
	"CapThrashTest":     "local fix",
	"RedesignGate":      "redesign cycle",
	"AmendDesign":       "amend applied: count its rounds",
	"AmendRounds":       "amend applied: re-enter code",
	"ScopeAgent":        "filter returned",
	"ScopeFilter":       "dispositions computed",
	"PunchProject":      "punch list projected",
	"PunchItems":        "punch list and beads read",
	"FileFixBeads":      "grade exact effective fix batch",
	"ScopeGradeFix":     "revalidate scope receipt at the original edge",
	"ScopeApplyFix":     "scope-approved fix beads filed",
	"FixWire":           "fix beads wired to the sweep",
	"ReenterCode":       "drained: collect the review, then the next roast round",
	"ReportCollect":     "review collection preserved",
	"LedgerCheck":       "no open work: onward",
	"CodeKeptAdmission": "no kept findings need a brief",
}

func followFixLoop(special func(string, int, map[string]int) (string, bool)) func(string, int, map[string]int) string {
	return follow(fixLoop, func(state string, entry int, counters map[string]int) (string, bool) {
		if state == "CodeLanded" && counters[roastCodeRoundName] == 0 {
			return "grade first integrated review before starting the roast", true
		}
		return special(state, entry, counters)
	})
}

// TestCapDispatchCounts pins, for every cap, how many times the capped state is
// dispatched and where the arrival past the cap goes, by walking the declared
// edges; it is the dispatch count that matters, not the Budget string.
func TestCapDispatchCounts(t *testing.T) {
	t.Parallel()
	top := topView(t).States

	// The persisted measurement/repair budgets are exercised by engine traces,
	// including an unchanged failure and both outcomes of the third suite.
	t.Run("reviewed sweep repair bounds", TestReportSweepRegressionBound)

	// The depth schedule (a closure on the run's depth param) routes the loop's
	// exit well inside this backstop; the walk pins the backstop alone.
	t.Run("CapThrashTest: the backstop past the deepest schedule", func(t *testing.T) {
		local := followFixLoop(func(state string, _ int, _ map[string]int) (string, bool) {
			return "", state == "FinalSHAGate"
		})
		entries, end := capWalk(t, top, "CodeLanded", topCapOver, local, map[string]int{})
		assertWalk(t, entries, end, "FinalSHAGate", map[string]int{
			"RoastCode": maxFixRounds + 2, "CapThrashTest": maxFixRounds + 1, "over:CapThrashTest": 1, "ReenterCode": maxFixRounds + 1, "AmendDesign": 0,
			"ScopeGradeFirstReview": 1, "ScopeGradeFix": maxFixRounds + 1})

		oneRedesign := followFixLoop(func(state string, entry int, _ map[string]int) (string, bool) {
			if state == "CapThrashTest" && entry == 1 {
				return "redesign recommended, budget left", true
			}
			return "", state == "FinalSHAGate"
		})
		entries, end = capWalk(t, top, "CodeLanded", topCapOver, oneRedesign, map[string]int{})
		assertWalk(t, entries, end, "FinalSHAGate", map[string]int{
			"RoastCode": maxFixRounds + 2, "CapThrashTest": maxFixRounds + 1, "over:CapThrashTest": 1, "AmendDesign": 1, "ReenterCode": maxFixRounds + 1,
			"ScopeGradeFirstReview": 1, "ScopeGradeFix": maxFixRounds})
	})

	t.Run("StepBack: one re-dispatch per round, one repair per run", func(t *testing.T) {
		agent := func(rejects func(entry int) string) func(string, int, map[string]int) string {
			return func(state string, entry int, c map[string]int) string {
				switch state {
				case "StepBackAgent":
					return "step-back written" // its inc stepBackRecords is on a declared edge
				case "StepBack":
					switch rejects(entry) {
					case "rejected":
						if onceLeft(c["stepBackRedispatches/"+roastCodeRoundName]) {
							return "rejected: one re-dispatch"
						}
						return "rejected twice: forced redesign only on a trigger, else local"
					case "bad":
						return "bad invocation: fix the call and re-run"
					}
					return "record valid"
				}
				return ""
			}
		}
		round1 := func() map[string]int { return map[string]int{roastCodeRoundName: 1} }

		entries, end := capWalk(t, top, "StepBackAgent", topCapOver, agent(func(int) string { return "rejected" }), round1())
		assertWalk(t, entries, end, "CapThrashTest", map[string]int{"StepBackAgent": 2, "StepBack": 2, "over:StepBack": 0})

		entries, end = capWalk(t, top, "StepBackAgent", topCapOver, agent(func(e int) string {
			if e == 1 {
				return "bad"
			}
			return "ok"
		}), round1())
		assertWalk(t, entries, end, "CapThrashTest", map[string]int{"StepBackAgent": 1, "StepBack": 2, "over:StepBack": 0})

		entries, end = capWalk(t, top, "StepBackAgent", topCapOver, agent(func(int) string { return "bad" }), round1())
		assertWalk(t, entries, end, "CapThrashTest", map[string]int{"StepBackAgent": 1, "StepBack": 2, "over:StepBack": 1})

		// A rejection in round 1 whose re-dispatch is then wrongly called: the
		// repair is still one per run.
		entries, end = capWalk(t, top, "StepBackAgent", topCapOver, agent(func(e int) string {
			if e == 1 {
				return "rejected"
			}
			return "bad"
		}), round1())
		assertWalk(t, entries, end, "CapThrashTest", map[string]int{"StepBackAgent": 2, "StepBack": 3, "over:StepBack": 1})
	})

	t.Run("StepBack round 2: a clean round 1 leaves exactly one re-dispatch", func(t *testing.T) {
		pick := followFixLoop(func(state string, _ int, c map[string]int) (string, bool) {
			switch state {
			case "StepBack":
				if c[roastCodeRoundName] == 1 {
					return "record valid", true
				}
				if onceLeft(c["stepBackRedispatches/"+roastCodeRoundName]) {
					return "rejected: one re-dispatch", true
				}
				return "rejected twice: forced redesign only on a trigger, else local", true
			case "CapThrashTest":
				return "", c[roastCodeRoundName] == 2
			}
			return "", false
		})
		entries, end := capWalk(t, top, "CodeLanded", topCapOver, pick, map[string]int{})
		assertWalk(t, entries, end, "CapThrashTest", map[string]int{"StepBackAgent": 3, "StepBack": 3, "RoastCode": 2,
			"ScopeGradeFirstReview": 1, "ScopeGradeFix": 1})
	})

	t.Run("Code, ReenterCode and RegressionPass: three launches, two relaunches", func(t *testing.T) {
		stop := func(state string) func(string, int, map[string]int) string {
			return func(s string, _ int, _ map[string]int) string {
				switch {
				case s == state && s == "ReenterCode":
					return "budget stop: retain task ranges"
				case s == state:
					return "budget stop: relaunch"
				case s == "CodeFixLandingHistory":
					return "accepted task ranges retained: relaunch code"
				default:
					return ""
				}
			}
		}
		entries, end := capWalk(t, top, "Code", topCapOver, stop("Code"), map[string]int{})
		assertWalk(t, entries, end, "ReportCollect", map[string]int{"Code": 3, "over:Code": 1})

		entries, end = capWalk(t, top, "ReenterCode", topCapOver, stop("ReenterCode"), map[string]int{roastCodeRoundName: 1})
		assertWalk(t, entries, end, "ReportCollect", map[string]int{"ReenterCode": 3, "over:ReenterCode": 1})

		entries, end = capWalk(t, top, "RegressionPass", topCapOver, stop("RegressionPass"), map[string]int{})
		assertWalk(t, entries, end, "LedgerCheck", map[string]int{"RegressionPass": 3, "over:RegressionPass": 1})
	})

	t.Run("AmendDesign forced past its budget: one per cycle of the deepest schedule, then local", func(t *testing.T) {
		redesign := follow(fixLoop, func(state string, _ int, _ map[string]int) (string, bool) {
			switch state {
			case "CapThrashTest":
				return "redesign recommended, budget left", true
			case "ScopeAgent":
				return "", true
			}
			return "", false
		})
		entries, end := capWalk(t, top, "AmendDesign", topCapOver, redesign, map[string]int{roastCodeRoundName: 1})
		assertWalk(t, entries, end, "ScopeAgent", map[string]int{"AmendDesign": MaxFixDepthCycles, "over:AmendDesign": 1})
	})

	t.Run("one-repair sites: a bad call is fixed once, a second takes the over edge", func(t *testing.T) {
		for _, c := range []struct {
			state, bad, ok, endOK, endOver string
			round                          int
		}{
			{"ReportCollect", "bad invocation: fix the call and re-run", "review collection preserved", "CodeLanded", "StopHard", 0},
			{"StepLedger", "bad input: drop the named report and retry", "ledger rebuilt", "StepBackAgent", "StepBackAgent", 1},
			{"Report", "bad invocation: fix the call and re-run", "status line spliced; gate I2 holds", "Finish", "ReportStalled", 0},
		} {
			counters := func() map[string]int { return map[string]int{roastCodeRoundName: c.round} }
			always := func(state string, _ int, _ map[string]int) string {
				if state == c.state {
					return c.bad
				}
				if c.state == "ReportCollect" && state == "CodeLanded" {
					return "collection call never repaired"
				}
				return ""
			}
			entries, end := capWalk(t, top, c.state, topCapOver, always, counters())
			assertWalk(t, entries, end, c.endOver, map[string]int{c.state: 2, "over:" + c.state: 1})

			once := func(state string, entry int, _ map[string]int) string {
				if state != c.state {
					return ""
				}
				if entry == 1 {
					return c.bad
				}
				return c.ok
			}
			entries, end = capWalk(t, top, c.state, topCapOver, once, counters())
			assertWalk(t, entries, end, c.endOK, map[string]int{c.state: 2, "over:" + c.state: 0})
		}
	})

	t.Run("super-code RoundEnd: two null retries, the third null round stops; progress resets", func(t *testing.T) {
		code := findDef(t, topView(t), "super-code").States
		// Every round ends no-progress with a null: the first two take the
		// retry edge (nullRounds 0 then 1); the third is the stop, which
		// reduceRound routes by the reduceRound table (here: outage).
		retry := "no progress, null swallowed: one more round"
		lastRound := ""
		round := func(state string, entry int, c map[string]int) string {
			switch state {
			case "RoundEnd":
				lastRound = "third null round, most dispatches null"
				if c["nullRounds/progressRounds"] < nullRetryRounds {
					lastRound = retry
				}
				return lastRound
			case "RoundSnapshotWritten":
				return map[string]string{retry: "null retry snapshot persisted", "progress": "progress snapshot persisted", "third null round, most dispatches null": "outage snapshot persisted"}[lastRound]
			}
			return map[string]string{
				"CloseReady": "closed eligible epics", "RootState": "root open",
				"ReadyProbe": "ready listed", "Round": "round settled",
				"RoundSuiteGate": "no suite command: round not measured",
				"ExternalRepair": "no task changed outside the run",
			}[state]
		}
		entries, end := capWalk(t, code, "RoundEnd", nil, round, map[string]int{})
		assertWalk(t, entries, end, "CodeOutage", map[string]int{"RoundEnd": 3, "RoundSnapshotWritten": 3, "Round": 2})

		// Progress between null rounds zeroes nullRounds: retry, progress, then
		// two more retries are available before the stop.
		seq := []string{retry, "progress", retry, retry, "third null round, most dispatches null"}
		i := 0
		reset := func(state string, entry int, c map[string]int) string {
			if state == "RoundEnd" {
				l := seq[i]
				lastRound = l
				i++
				return l
			}
			return round(state, entry, c)
		}
		entries, end = capWalk(t, code, "RoundEnd", nil, reset, map[string]int{})
		assertWalk(t, entries, end, "CodeOutage", map[string]int{"RoundEnd": 5, "RoundSnapshotWritten": 5})

		// A no-progress round with no null stalls at once.
		entries, end = capWalk(t, code, "RoundEnd", nil, follow(map[string]string{"RoundEnd": "no progress", "RoundSnapshotWritten": "stalled snapshot persisted"}, nil), map[string]int{})
		assertWalk(t, entries, end, "CodeStalled", map[string]int{"RoundEnd": 1, "RoundSnapshotWritten": 1, "Round": 0})
	})

	t.Run("task Review: exhausted attempts block, a RESOLVE buys a fresh pass, Triage once", func(t *testing.T) {
		task := findDef(t, topView(t), "task").States
		exhausted := follow(map[string]string{
			"Blocker": "blocker filed", "BlockerEdge": "blocker edged: quarantined", "Triage": "RESOLVE: re-implement", "Implement": "implemented", "ReviewPackage": "review package built",
			"Review": "review failed twice or INVALID twice",
		}, nil)
		over := map[string]string{"Triage": "RESOLVE already used: quarantine"}
		entries, end := capWalk(t, task, "Review", over, exhausted, map[string]int{})
		assertWalk(t, entries, end, "TaskQuarantined", map[string]int{
			"Review": 2, "Blocker": 2, "Triage": 1, "over:Triage": 1, "Implement": 1})
	})

	t.Run("redesign AmendChecked: one repair of a wrong call", func(t *testing.T) {
		amend := findDef(t, topView(t), "redesign-cycle").States
		over := map[string]string{"AmendChecked": "aborted — amend-check bad invocation not fixed"}
		bad := func(state string, _ int, _ map[string]int) string {
			switch state {
			case "AmendChecked":
				return "bad invocation: fix the call and re-run, no restore"
			case "AmendGiveUp": // a first attempt (no route-back) aborts
				return "first attempt: aborted, specs restored"
			}
			return ""
		}
		entries, end := capWalk(t, amend, "AmendChecked", over, bad, map[string]int{})
		assertWalk(t, entries, end, "RedesignAborted", map[string]int{"AmendChecked": 2, "over:AmendChecked": 1})

		// Reject once (the re-dispatch), then a wrong call twice: arrivals 1, 2
		// and 3 enter, the fourth takes the over edge.
		rejectThenBad := func(state string, entry int, c map[string]int) string {
			switch state {
			case "AmendChecked":
				if entry == 1 {
					return "rejected: restore specs, re-dispatch Amend Mode once"
				}
				return "bad invocation: fix the call and re-run, no restore"
			case "Started":
				return "amend written"
			case "AmendGiveUp":
				return "first attempt: aborted, specs restored"
			}
			return ""
		}
		entries, end = capWalk(t, amend, "AmendChecked", over, rejectThenBad, map[string]int{})
		assertWalk(t, entries, end, "RedesignAborted", map[string]int{"AmendChecked": 3, "over:AmendChecked": 1})
	})
}

// TestDesignCapDispatchCounts is the same walk over the super-design caps.
func TestDesignCapDispatchCounts(t *testing.T) {
	t.Parallel()
	design := findDef(t, topView(t), "super-design").States
	over := map[string]string{
		"PromoReview":    promoIssuesParkedLabel,
		"PromoRoundOpen": promoIssuesParkedLabel,
		"PromoRepair":    promoIssuesParkedLabel,
		"PromoStepBack":  promoIssuesParkedLabel,
		"StepLedger":     "ledger input never repaired",
		"StepCheck":      "step-back call never repaired: branch decides (local without a record)",
		"DesignRoast":    "cap reached",
		"Amend":          "redesign budget spent: park, local fix",
		"Coverage":       "two coverage rounds spent: no round 3",
	}

	// The depth schedule routes inside these caps; the caps are backstops
	// past the deepest schedule, and they park rather than stop.
	t.Run("PromoReview: the backstop parks and applies, never stops", func(t *testing.T) {
		issues := follow(map[string]string{"PromoReview": "ISSUES: record the review in the promotion ledger, then the fix round", "PromoRoundOpen": "ISSUES: repair before fresh review",
			"PromoRepair": "promotion issues repaired: fresh review", "PromoStopWrite": promoIssuesParkedLabel}, nil)
		entries, end := capWalk(t, design, "PromoReview", over, issues, map[string]int{})
		assertWalk(t, entries, end, "ApplyPromo", map[string]int{"PromoReview": maxFixRounds + 1, "PromoRoundOpen": maxFixRounds, "over:PromoRoundOpen": 1, "PromoRepair": maxFixRounds, "PromoStopWrite": 1})
	})

	roastLoop := map[string]string{
		"DesignRoast": "findings: Step 1", "ReportsArg": "round named, reports joined", "StepKeys": "report keys written",
		"StepLedger": "ledger rebuilt", "StepCheck": "record valid", "StepBranch": "local",
		"DesignFixItems": "work items written", "FixPropose": "plan written: cross-check it", "FixCrossCheck": "plan cross-checked",
		"FixConflicts": "no conflicts: apply the plan", "DesignFixBaseline": "fix write baseline read", "Fix": "fixed: record the claims", "DesignFixClaims": "fixed: re-roast",
	}

	t.Run("DesignRoast: the backstop hands the loop to RoastExit, which parks at the ledger exit", func(t *testing.T) {
		pick := follow(roastLoop, func(state string, _ int, c map[string]int) (string, bool) {
			switch state {
			case "Step1":
				return "step-back returned", true
			case "Step1File":
				return "step-back written", true
			case "Fix":
				return "fixed: record the claims", true
			case "RoastExitRound":
				return "round named: the roast exit", true
			case "RoastExit":
				return "fix budget spent: the ledger exit parks the open findings", true
			case "LedgerCheck":
				return "", true
			}
			return "", false
		})
		entries, end := capWalk(t, design, "DesignRoast", over, pick, map[string]int{"roastDesignRound": 1})
		assertWalk(t, entries, end, "LedgerCheck", map[string]int{
			"DesignRoast": maxFixRounds + 1, "over:DesignRoast": 1, "RoastExitRound": 1, "RoastExit": 1, "StepLedger": maxFixRounds + 1, "over:StepLedger": 0})
	})

	t.Run("StepCheck: one re-dispatch per round, one repair per run", func(t *testing.T) {
		mk := func(check func(entry int) string) func(string, int, map[string]int) string {
			return func(state string, entry int, c map[string]int) string {
				switch state {
				case "Step1":
					return "step-back returned"
				case "Step1File":
					return "step-back written"
				case "StepCheck":
					switch check(entry) {
					case "rejected":
						if onceLeft(c["stepBackRedispatches/roastDesignRound"]) {
							return "rejected: one re-dispatch"
						}
						return "rejected twice: branch decides (local without a record)"
					case "bad":
						return "bad invocation: fix the call and re-run"
					}
					return "record valid"
				}
				return ""
			}
		}
		round1 := func() map[string]int { return map[string]int{"roastDesignRound": 1} }
		entries, end := capWalk(t, design, "Step1", over, mk(func(int) string { return "rejected" }), round1())
		assertWalk(t, entries, end, "StepBranch", map[string]int{"Step1": 2, "StepCheck": 2, "over:StepCheck": 0})

		entries, end = capWalk(t, design, "Step1", over, mk(func(e int) string {
			if e == 1 {
				return "bad"
			}
			return "ok"
		}), round1())
		assertWalk(t, entries, end, "StepBranch", map[string]int{"Step1": 1, "StepCheck": 2, "over:StepCheck": 0})

		entries, end = capWalk(t, design, "Step1", over, mk(func(int) string { return "bad" }), round1())
		assertWalk(t, entries, end, "StepBranch", map[string]int{"Step1": 1, "StepCheck": 2, "over:StepCheck": 1})
	})

	t.Run("StepCheck round 2: one re-dispatch", func(t *testing.T) {
		pick := follow(roastLoop, func(state string, _ int, c map[string]int) (string, bool) {
			switch state {
			case "Step1":
				return "step-back returned", true
			case "Step1File":
				return "step-back written", true
			case "StepCheck":
				if c["roastDesignRound"] == 1 {
					return "record valid", true
				}
				if onceLeft(c["stepBackRedispatches/roastDesignRound"]) {
					return "rejected: one re-dispatch", true
				}
				return "rejected twice: branch decides (local without a record)", true
			case "StepBranch":
				return "", c["roastDesignRound"] == 2
			}
			return "", false
		})
		entries, end := capWalk(t, design, "DesignRoast", over, pick, map[string]int{"roastDesignRound": 1})
		assertWalk(t, entries, end, "StepBranch", map[string]int{"Step1": 3, "StepCheck": 3})
	})

	t.Run("one applied amendment reaches settlement without another design roast", func(t *testing.T) {
		pick := follow(map[string]string{
			"Amend":       "amend applied: count its rounds",
			"AmendRounds": "amend applied: settle the design ledger",
		}, func(state string, _ int, _ map[string]int) (string, bool) {
			return "", state == "LedgerCheck"
		})
		entries, end := capWalk(t, design, "Amend", over, pick, map[string]int{"roastDesignRound": 1})
		assertWalk(t, entries, end, "LedgerCheck", map[string]int{"Amend": 1, "AmendRounds": 1, "DesignRoast": 0})
	})

	t.Run("Coverage: two rounds, never a third", func(t *testing.T) {
		mk := func(force bool) func(string, int, map[string]int) string {
			table := map[string]string{
				"CoverageRound": "coverage round named", "Coverage": "inputs assembled", "CoveragePre": "mechanical findings computed", "CoverageBrief": "reviewer inputs read",
				"CoverageCanon": "canonical list written: dispatch reviewer 1", "CoverageReview": "reviewer 1 returned: dispatch reviewer 2",
				"CoverageReview2": "reviewer 2 returned", "CoverageUnion": "two reviews unioned (a degraded round is advisory)",
				"CoverageTally": "requirements tallied", "CoverageDiverge": "divergence computed",
				"CoverageApplyBaseline": "coverage write baseline read",
				"CoverageApply":         "ordinary fixes verified: process scope requests", "CoverageScope": "scope requests disposed",
				"DescendCursor":  "check scope before descent or coverage",
				"ScopeAdmission": "scope admitted: tree settled",
			}
			return func(state string, _ int, c map[string]int) string {
				if state != "CoverageSettled" {
					return table[state]
				}
				// Scope dispositions settle before the existing two-round budget.
				if force || c["coverageRound"] < 1 {
					return "round 1 changed the tree: descend before round 2"
				}
				return "coverage settled"
			}
		}
		entries, end := capWalk(t, design, "Coverage", over, mk(false), map[string]int{})
		assertWalk(t, entries, end, "Sweep", map[string]int{"Coverage": 2, "over:Coverage": 0})
		entries, end = capWalk(t, design, "Coverage", over, mk(true), map[string]int{})
		assertWalk(t, entries, end, "Sweep", map[string]int{"Coverage": 2, "over:Coverage": 1})
	})
}

// No state of the super-auto definition, at any depth, caps its own
// throughput: the window is the coordinator's own limit (the n it passes to wf next).
func TestNoThroughputCaps(t *testing.T) {
	t.Parallel()
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Parallel > 0 {
				t.Errorf("%s declares Parallel(%d)", s.Path, s.Parallel)
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(Definition()))
}

// Exercise the executor, rather than a declaration walk: validation failures
// spend Const(2)'s two attempts and keep malformed output within the same bound.
func TestConflictCaps(t *testing.T) {
	t.Parallel()
	for _, output := range []any{map[string]any{"reason": "merge disagreed"}, topConflictOut{Resolved: new(false)}, "malformed"} {
		t.Run(fmt.Sprint(output), func(t *testing.T) {
			r := newTopRun(t)
			r.verdictClean(topReport1)
			movedBase(r)
			wftest.FailApply(r.world, "git", "merge", "CONFLICT")
			// Two attempts (C3: no delegated one), each refused refusedSubmissions times.
			tr := r.run(t, Options{Autonomous: true}, script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
				exhaust(2, wftest.SubmitAt("ConflictAgent", output)))...)
			if tr.Terminal() != "StopStalled" || tr.RetriesSpent() != 2 || routeHas(tr, "ReportSweep") || appliedWrites(r.world, "baseAbsorbed") {
				t.Errorf("terminal=%s spent=%d route=%v: want two failures then stall without absorption", tr.Terminal(), tr.RetriesSpent(), tr.Route())
			}
			attempts := 0
			for _, rec := range tr.Journal() {
				if rec.State == "ConflictAgent" && rec.Kind == wf.JournalInstructionIssued {
					attempts++
				}
			}
			if attempts != 2 {
				t.Errorf("attempts=%d want 2", attempts)
			}
		})
	}
}
