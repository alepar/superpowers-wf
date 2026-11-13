package superauto

import (
	"encoding/json"
	"slices"
	"sort"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// noHaltOptOuts is the opt-out list of spec vrr-design 31.2: the agent states
// whose exhausted edge is a designed degradation that continues the run, so the
// failure is itself the answer. Every other agent state halts on exhaustion for
// a retry-or-stop answer. Each entry carries its reason.
var noHaltOptOuts = map[string]string{
	"RoastScoutRun":     "scout dead: counted, the lane is lost and the panel goes on",
	"RoastSeatJudge":    "seat dead: the judge is lost and the remaining seats vote",
	"RoastTriage":       "triage dead: core lanes only, low coverage",
	"RoastDedupe":       "dedupe failed: raw findings, not verified",
	"RoastReporter":     "reporter dead: the fallback report",
	"RoastAssembler":    "assembler dead: degraded readiness",
	"RoastHandAssemble": "hand assembly failed: degraded readiness",
	"GraphJudge":        "graph judge failed: the pass is skipped and the design is ready",
	"StepBackAgent":     "step-back failed: the cap and thrash test decides without a record",
	"ScopeAgent":        "scope filter failed: no routes, a recorded gap, and the run goes to drift",
	"UpstreamFeedback":  "feedback skipped: the finish menu follows",
	"Started":           "redesign Amend: aborted with the specs restored, the parent falls back to a local fix",
}

// TestNoHaltOptOutTable audits every agent state across all entry definitions:
// the set of .NoHalt() agent states equals noHaltOptOuts, so a new opt-out or a
// dropped one fails here until the list (and its reason) says so.
func TestNoHaltOptOutTable(t *testing.T) {
	got := map[string]bool{}
	agents := 0
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Kind != "agent" {
				continue
			}
			agents++
			if s.Retry == nil {
				t.Errorf("%s: agent state without a retry policy has no exhausted edge to audit", s.Path)
				continue
			}
			if s.Retry.NoHalt {
				got[s.Name] = true
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, d := range []*wf.Def{Definition(), SuperDesign(), SuperCode(), SuperRoast()} {
		walk(wf.Inspect(d))
	}
	if agents < 50 {
		t.Fatalf("walked only %d agent states: the audit is not reaching the definitions", agents)
	}
	var have, want []string
	for n := range got {
		have = append(have, n)
	}
	for n, why := range noHaltOptOuts {
		want = append(want, n)
		if why == "" {
			t.Errorf("%s: opt-out without a reason", n)
		}
	}
	sort.Strings(have)
	sort.Strings(want)
	if !slices.Equal(have, want) {
		t.Errorf(".NoHalt() agent states = %v\nopt-out list          = %v", have, want)
	}
}

// An autonomous superauto run takes one delegated retry when an agent state
// exhausts its budget (the engine reads Options.Autonomous as the run mode), and
// a run that is not autonomous halts for the answer instead.
func TestAutonomousExhaustionJournalsDelegatedRetry(t *testing.T) {
	retried := func(auto bool) (delegated, halts int, tr *wftest.Trace) {
		r := newTopRun(t)
		r.verdictClean(topReport1)
		movedBase(r)
		wftest.FailApply(r.world, "git", "merge", "CONFLICT")
		refused := wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false})
		attempts := exhaust(1, refused) // ConflictAgent's two attempts, refused
		if auto {
			attempts = exhaust(2, refused) // and the delegated one
		}
		tr = r.run(t, Options{Autonomous: auto}, script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1), attempts)...)
		for _, rec := range tr.Journal() {
			if rec.Kind == wf.JournalRefused {
				var d wf.RefusedData
				if err := json.Unmarshal(rec.Data, &d); err != nil {
					t.Fatal(err)
				}
				if d.Halt && d.Exhausted != "" {
					halts++
				}
			}
			if rec.Kind != wf.JournalRetried {
				continue
			}
			var d wf.RetriedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d.Delegated {
				delegated++
			}
		}
		return delegated, halts, tr
	}
	if n, _, tr := retried(true); n != 1 || tr.Terminal() != "StopStalled" {
		t.Errorf("autonomous: %d delegated retries, terminal %q; want one delegated retry, then the exhausted edge to StopStalled", n, tr.Terminal())
	}
	// The interactive run must show the exhaustion halt itself in the journal
	// (a refusal marked Halt with Exhausted set); a run that merely stopped
	// scripting, with no terminal and no retry, would pass the other checks.
	if n, halts, tr := retried(false); n != 0 || halts != 1 || tr.Terminal() != "" {
		t.Errorf("interactive: %d delegated retries, %d exhaustion halts, terminal %q; want none, one exhaustion halt, and a run halted for the answer", n, halts, tr.Terminal())
	}
}

// Each client entry declares the Options struct with its Autonomous field, the
// run mode the engine reads for the exhaustion halt (c.autonomous()).
func TestEntriesDeclareTheAutonomousRunMode(t *testing.T) {
	for name, d := range map[string]*wf.Def{"superauto": Definition(), "superdesign": SuperDesign(), "supercode": SuperCode(), "superroast": SuperRoast()} {
		if v := wf.Inspect(d); !slices.Contains(v.Options, "Autonomous bool") {
			t.Errorf("%s: options %v lack Autonomous", name, v.Options)
		}
	}
}
