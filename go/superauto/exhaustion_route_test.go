package superauto

import (
	"encoding/json"
	"slices"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// C3 and B2 (loud-failures): an agent state that spends its budget is offered
// to the coordinator once, then takes its declared exhausted edge. The
// unattended super-auto path never waits on a human: the offer is a recovery
// instruction the coordinator answers (no blocked halt, no retried-by-human),
// a restart is the one extra attempt the old delegated retry gave, and give up
// takes the edge at once. ConflictAgent's budget is 2.
func TestExhaustionTakesTheDeclaredRouteUnattended(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		choice   string
		attempts int
	}{{wf.RecoveryGiveUp, 2}, {wf.RecoveryRestart, 3}} {
		for _, auto := range []bool{true, false} {
			r := newTopRun(t)
			r.verdictClean(topReport1)
			movedBase(r)
			wftest.FailApply(r.world, "git", "merge", "CONFLICT")
			refused := wftest.SubmitAt("ConflictAgent", topConflictOut{Resolved: new(false)})
			tr := wftest.New(fakedDefinition(), wftest.WithOptions(Options{Autonomous: auto}), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world),
				wftest.WithTB(t), wftest.WithRecovery(c.choice)).
				Run(script(designDone(), codeDrained(), roastRound(Converged, 0, topReport1), exhaust(c.attempts, refused))...)
			humanHalts, offers, issued := 0, 0, 0
			for _, rec := range tr.Journal() {
				switch {
				case rec.Kind == wf.JournalRefused:
					var d wf.RefusedData
					if err := json.Unmarshal(rec.Data, &d); err != nil {
						t.Fatal(err)
					}
					switch {
					case d.Halt && d.Recovery:
						offers++
					case d.Halt:
						humanHalts++
					}
				case rec.Kind == wf.JournalInstructionIssued && rec.State == "ConflictAgent":
					issued++
				}
			}
			if humanHalts != 0 || offers != 1 || issued != c.attempts || tr.Terminal() != "StopStalled" {
				t.Errorf("%s autonomous=%v: %d human halts, %d offers, %d attempts, terminal %q; want none, one, %d, StopStalled",
					c.choice, auto, humanHalts, offers, issued, tr.Terminal(), c.attempts)
			}
		}
	}
}

// Each client entry declares the Options struct with its Autonomous field: the
// gates' declared autonomy policies (wf.PolicyAnswer) read it. The engine reads
// no run option to decide an exhaustion.
func TestEntriesDeclareTheAutonomousRunMode(t *testing.T) {
	t.Parallel()
	for name, d := range map[string]*wf.Def{"superauto": Definition(), "superdesign": SuperDesign(), "supercode": SuperCode(), "superroast": SuperRoast()} {
		if v := wf.Inspect(d); !slices.Contains(v.Options, "Autonomous bool") {
			t.Errorf("%s: options %v lack Autonomous", name, v.Options)
		}
	}
}
