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
	for arrivals := 0; arrivals < 500; arrivals++ {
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
		if s.ChecksEdge && len(s.Route) == 1 && s.Route[0] == "snapshot persisted" {
			requireSnapshotStopEdges(t, s, "snapshot verification failed", "snapshot readback unavailable")
			label = "snapshot persisted" // this walk models verified file readback
		}
		if isEdgeCheck(s) {
			label = EdgeAppliedLabel // a walk follows the world where every effect applied
		}
		if label == "" {
			return entries, at
		}
		at = take(s, label)
	}
	t.Fatalf("walk from %s did not end in 500 arrivals", start)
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
	"ReportCollect":  "collection call never repaired",
	"StepKeys":       "keys call never repaired: degrade",
	"StepLedger":     "ledger degraded: step-back without it",
	"StepBack":       "step-back call never repaired: cap and thrash test",
	"CapThrashTest":  "round cap reached: roastCodeRound >= 3 + redesignCycles.code",
	"ScopeFilter":    "scope call never repaired: no routes, a gap",
	"ReenterCode":    "relaunch bound spent: collect with the stalled status",
	"RedesignCode":   "redesign budget spent: park, local fix",
	"RegressionPass": "relaunch bound spent",
	"Report":         "status call never repaired: nothing can move",
}

// fixLoop is the normal path of one fix-loop round, from CodeLanded back to it.
var fixLoop = map[string]string{
	"CodeLanded":    "code landed: roast round",
	"RoastCode":     "findings: report-verdict",
	"RoundArg":      "round named, report path and flags bound",
	"ConvergedTest": "not converged: step back",
	"StepKeys":      "keys file written",
	"StepLedger":    "ledger rebuilt",
	"StepBackAgent": "step-back written",
	"StepBack":      "record valid",
	"CapThrashTest": "local fix",
	"RedesignGate":  "redesign cycle",
	"RedesignCode":  "amend applied: re-enter code",
	"ScopeAgent":    "filter JSON written",
	"ScopeFilter":   "dispositions validated",
	"PunchProject":  "punch list projected",
	"PunchItems":    "punch list and beads read",
	"FileFixBeads":  "fix beads filed",
	"FixWire":       "fix beads wired to the sweep",
	"ReenterCode":   "drained: collect the review, then the next roast round",
	"ReportCollect": "review collection preserved",
}

// TestCapDispatchCounts pins, for every cap, how many times the capped state is
// dispatched and where the arrival past the cap goes, by walking the declared
// edges; it is the dispatch count that matters, not the Budget string.
func TestCapDispatchCounts(t *testing.T) {
	top := topView(t).States

	// The persisted measurement/repair budgets are exercised by engine traces,
	// including an unchanged failure and both outcomes of the third suite.
	t.Run("reviewed sweep repair bounds", TestReportSweepRegressionBound)

	t.Run("CapThrashTest: round 3 exits, a redesign adds a round", func(t *testing.T) {
		local := follow(fixLoop, func(state string, _ int, _ map[string]int) (string, bool) {
			return "", state == "FinalSHAGate"
		})
		entries, end := capWalk(t, top, "CodeLanded", topCapOver, local, map[string]int{})
		assertWalk(t, entries, end, "FinalSHAGate", map[string]int{
			"RoastCode": 3, "CapThrashTest": 2, "over:CapThrashTest": 1, "ReenterCode": 2, "RedesignCode": 0})

		oneRedesign := follow(fixLoop, func(state string, entry int, _ map[string]int) (string, bool) {
			if state == "CapThrashTest" && entry == 1 {
				return "redesign recommended, budget left", true
			}
			return "", state == "FinalSHAGate"
		})
		entries, end = capWalk(t, top, "CodeLanded", topCapOver, oneRedesign, map[string]int{})
		assertWalk(t, entries, end, "FinalSHAGate", map[string]int{
			"RoastCode": 4, "CapThrashTest": 3, "over:CapThrashTest": 1, "RedesignCode": 1, "ReenterCode": 3})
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
		pick := follow(fixLoop, func(state string, _ int, c map[string]int) (string, bool) {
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
		assertWalk(t, entries, end, "CapThrashTest", map[string]int{"StepBackAgent": 3, "StepBack": 3, "RoastCode": 2})
	})

	t.Run("Code, ReenterCode and RegressionPass: three launches, two relaunches", func(t *testing.T) {
		stop := func(state string) func(string, int, map[string]int) string {
			return func(s string, _ int, _ map[string]int) string {
				if s == state {
					return "budget stop: relaunch"
				}
				return ""
			}
		}
		entries, end := capWalk(t, top, "Code", topCapOver, stop("Code"), map[string]int{})
		assertWalk(t, entries, end, "ReportCollect", map[string]int{"Code": 3, "over:Code": 1})

		entries, end = capWalk(t, top, "ReenterCode", topCapOver, stop("ReenterCode"), map[string]int{roastCodeRoundName: 1})
		assertWalk(t, entries, end, "ReportCollect", map[string]int{"ReenterCode": 3, "over:ReenterCode": 1})

		entries, end = capWalk(t, top, "RegressionPass", topCapOver, stop("RegressionPass"), map[string]int{})
		assertWalk(t, entries, end, "FinalSHAGate", map[string]int{"RegressionPass": 3, "over:RegressionPass": 1})
	})

	t.Run("RedesignCode forced past its budget: two cycles, then local", func(t *testing.T) {
		redesign := follow(fixLoop, func(state string, _ int, _ map[string]int) (string, bool) {
			switch state {
			case "CapThrashTest":
				return "redesign recommended, budget left", true
			case "ScopeAgent":
				return "", true
			}
			return "", false
		})
		entries, end := capWalk(t, top, "RedesignCode", topCapOver, redesign, map[string]int{roastCodeRoundName: 1})
		assertWalk(t, entries, end, "ScopeAgent", map[string]int{"RedesignCode": 2, "over:RedesignCode": 1})
	})

	t.Run("one-repair sites: a bad call is fixed once, a second takes the over edge", func(t *testing.T) {
		for _, c := range []struct {
			state, bad, ok, endOK, endOver string
			round                          int
		}{
			{"ReportCollect", "bad invocation: fix the call and re-run", "review collection preserved", "CodeLanded", "StopHard", 0},
			{"StepKeys", "bad invocation: fix the call and re-run", "keys file written", "StepLedger", "FinalSHAGate", 1},
			{"StepLedger", "bad input: drop the named report and retry", "ledger rebuilt", "StepBackAgent", "StepBackAgent", 1},
			{"ScopeFilter", "bad invocation: fix the call and re-run", "dispositions validated", "PunchProject", "FinalSHAGate", 1},
			{"Report", "bad invocation: fix the call and re-run", "status line spliced; gate I2 holds", "Finish", "ReportStalled", 0},
		} {
			counters := func() map[string]int { return map[string]int{roastCodeRoundName: c.round} }
			always := func(state string, _ int, _ map[string]int) string {
				if state == c.state {
					return c.bad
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

	t.Run("task Review: INVALID twice blocks, a RESOLVE buys a fresh pair, Triage once", func(t *testing.T) {
		task := findDef(t, topView(t), "task").States
		invalid := follow(map[string]string{
			"Blocker": "blocker filed", "Triage": "RESOLVE: re-implement", "Implement": "implemented",
		}, func(state string, _ int, c map[string]int) (string, bool) {
			if state != "Review" {
				return "", false
			}
			if onceLeft(c["invalidRetries/resolves"]) {
				return "INVALID: re-dispatch once", true
			}
			return "INVALID twice in this pass", true
		})
		over := map[string]string{"Triage": "RESOLVE already used: quarantine"}
		entries, end := capWalk(t, task, "Review", over, invalid, map[string]int{})
		assertWalk(t, entries, end, "TaskQuarantined", map[string]int{
			"Review": 4, "Blocker": 2, "Triage": 1, "over:Triage": 1, "Implement": 1})
	})

	t.Run("task Review: second pass gets exactly one INVALID re-dispatch", func(t *testing.T) {
		task := findDef(t, topView(t), "task").States
		pick := follow(map[string]string{
			"Fix": "fix blocked", "Blocker": "blocker filed",
			"Triage": "RESOLVE: re-implement", "Implement": "implemented",
		}, func(state string, entry int, c map[string]int) (string, bool) {
			if state != "Review" {
				return "", false
			}
			if c["resolves"] == 0 && entry == 1 {
				return "needs fix", true
			}
			if onceLeft(c["invalidRetries/resolves"]) {
				return "INVALID: re-dispatch once", true
			}
			return "INVALID twice in this pass", true
		})
		over := map[string]string{"Triage": "RESOLVE already used: quarantine"}
		entries, end := capWalk(t, task, "Review", over, pick, map[string]int{})
		assertWalk(t, entries, end, "TaskQuarantined", map[string]int{"Review": 3, "Blocker": 2, "Triage": 1, "Implement": 1})
	})

	t.Run("redesign AmendChecked: one repair of a wrong call", func(t *testing.T) {
		amend := findDef(t, topView(t), "redesign-cycle").States
		over := map[string]string{"AmendChecked": "aborted — amend-check bad invocation not fixed"}
		bad := func(state string, _ int, _ map[string]int) string {
			if state == "AmendChecked" {
				return "bad invocation: fix the call and re-run, no restore"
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
			}
			return ""
		}
		entries, end = capWalk(t, amend, "AmendChecked", over, rejectThenBad, map[string]int{})
		assertWalk(t, entries, end, "RedesignAborted", map[string]int{"AmendChecked": 3, "over:AmendChecked": 1})
	})
}

// TestDesignCapDispatchCounts is the same walk over the super-design caps.
func TestDesignCapDispatchCounts(t *testing.T) {
	design := findDef(t, topView(t), "super-design").States
	over := map[string]string{
		"PromoReview": "ISSUES not fixed after three reviews",
		"StepLedger":  "ledger input never repaired",
		"StepCheck":   "step-back call never repaired: branch decides (local without a record)",
		"DesignRoast": "cap reached",
		"Amend":       "redesign budget spent: park, local fix",
		"Coverage":    "two coverage rounds spent: no round 3",
	}

	t.Run("PromoReview: three reviews, then stop", func(t *testing.T) {
		issues := follow(map[string]string{"PromoReview": "ISSUES: fix and re-review"}, nil)
		entries, end := capWalk(t, design, "PromoReview", over, issues, map[string]int{})
		assertWalk(t, entries, end, "DesignStopped", map[string]int{"PromoReview": 3, "over:PromoReview": 1})
	})

	roastLoop := map[string]string{
		"DesignRoast": "findings: Step 1", "ReportsArg": "round named, reports joined", "StepKeys": "report keys written",
		"StepLedger": "ledger rebuilt", "StepCheck": "record valid", "StepBranch": "local", "Fix": "fixed: re-roast",
	}

	t.Run("DesignRoast: round 4 takes the cap, the extension lets StepLedger reach round 4", func(t *testing.T) {
		pick := follow(roastLoop, func(state string, _ int, c map[string]int) (string, bool) {
			switch state {
			case "Step1":
				return "step-back written", true
			case "Fix":
				return "fixed: re-roast", true
			case "RoastExit":
				if c["extensionRound"] < 1 {
					return "extension round (extensionRound < 1)", true
				}
				return "cap spent with Blocking findings", true
			case "CappedGate":
				return "", true
			}
			return "", false
		})
		entries, end := capWalk(t, design, "DesignRoast", over, pick, map[string]int{"roastDesignRound": 1})
		assertWalk(t, entries, end, "CappedGate", map[string]int{
			"DesignRoast": 4, "over:DesignRoast": 2, "RoastExit": 2, "StepLedger": 4, "over:StepLedger": 0})
	})

	t.Run("StepCheck: one re-dispatch per round, one repair per run", func(t *testing.T) {
		mk := func(check func(entry int) string) func(string, int, map[string]int) string {
			return func(state string, entry int, c map[string]int) string {
				switch state {
				case "Step1":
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

	t.Run("Amend forced past its budget: two cycles, then local", func(t *testing.T) {
		pick := follow(map[string]string{
			"Amend": "amend applied: re-roast", "DesignRoast": "findings: Step 1", "ReportsArg": "round named, reports joined",
			"StepKeys": "report keys written", "StepLedger": "ledger rebuilt",
			"StepCheck": "record valid", "StepBranch": "redesign inside",
		}, func(state string, _ int, c map[string]int) (string, bool) {
			if state == "Step1" {
				return "step-back written", true
			}
			return "", state == "Fix"
		})
		entries, end := capWalk(t, design, "Amend", over, pick, map[string]int{"roastDesignRound": 1})
		assertWalk(t, entries, end, "Fix", map[string]int{"Amend": 2, "over:Amend": 1, "DesignRoast": 2, "over:DesignRoast": 0})
	})

	t.Run("Coverage: two rounds, never a third", func(t *testing.T) {
		mk := func(force bool) func(string, int, map[string]int) string {
			table := map[string]string{
				"CoverageRound": "coverage round named", "Coverage": "inputs assembled", "CoveragePre": "mechanical findings computed", "CoverageBrief": "reviewer inputs read",
				"CoverageCanon": "canonical list written: dispatch reviewer 1", "CoverageReview": "reviewer 1 returned: dispatch reviewer 2",
				"CoverageReview2": "reviewer 2 returned", "CoverageUnion": "two reviews unioned (a degraded round is advisory)",
				"CoverageTally": "requirements tallied", "CoverageDiverge": "divergence computed",
				"CoverageApply": "ordinary fixes verified: process scope requests", "CoverageScope": "scope requests disposed",
				"DescendCursor": "no eligible epic: tree settled",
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
// throughput: the window is the coordinator's slot count (wf next <n>).
func TestNoThroughputCaps(t *testing.T) {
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
	for _, output := range []any{topConflictOut{Resolved: false}, "malformed"} {
		t.Run(fmt.Sprint(output), func(t *testing.T) {
			r := newTopRun(t)
			r.verdictClean(topReport1)
			movedBase(r)
			wftest.FailApply(r.world, "git", "merge", "CONFLICT")
			tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
				wftest.SubmitAt("ConflictAgent", output), wftest.SubmitAt("ConflictAgent", output))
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
