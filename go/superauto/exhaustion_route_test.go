package superauto

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// C3 (loud-failures): an agent state that spends its budget takes its declared
// exhausted edge at once, in every run mode. The unattended super-auto path the
// old autonomous delegation served (one extra attempt, then the edge) never
// waits on a human: no exhaustion halt, no retried record, and the run reaches
// its exhausted route's terminal. An interactive run routes the same way.
func TestExhaustionTakesTheDeclaredRouteUnattended(t *testing.T) {
	for _, auto := range []bool{true, false} {
		r := newTopRun(t)
		r.verdictClean(topReport1)
		movedBase(r)
		wftest.FailApply(r.world, "git", "merge", "CONFLICT")
		refused := wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: false})
		tr := r.run(t, Options{Autonomous: auto}, script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1), exhaust(2, refused))...)
		halts, retried := 0, 0
		for _, rec := range tr.Journal() {
			switch rec.Kind {
			case wf.JournalRefused:
				var d wf.RefusedData
				if err := json.Unmarshal(rec.Data, &d); err != nil {
					t.Fatal(err)
				}
				if d.Halt {
					halts++
				}
			case wf.JournalRetried:
				retried++
			}
		}
		if halts != 0 || retried != 0 || tr.Terminal() != "StopStalled" {
			t.Errorf("autonomous=%v: %d halts, %d retried records, terminal %q; want the exhausted edge to StopStalled with no halt and no retry", auto, halts, retried, tr.Terminal())
		}
	}
}

// Each client entry declares the Options struct with its Autonomous field: the
// gates' declared autonomy policies (wf.PolicyAnswer) read it. The engine reads
// no run option to decide an exhaustion.
func TestEntriesDeclareTheAutonomousRunMode(t *testing.T) {
	for name, d := range map[string]*wf.Def{"superauto": Definition(), "superdesign": SuperDesign(), "supercode": SuperCode(), "superroast": SuperRoast()} {
		if v := wf.Inspect(d); !slices.Contains(v.Options, "Autonomous bool") {
			t.Errorf("%s: options %v lack Autonomous", name, v.Options)
		}
	}
}
