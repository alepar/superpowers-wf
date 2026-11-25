package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// parkReplay is a recorded partial round (testdata/park): the RoundEnd output
// a run computed as blocked and the tree read before it, with the blocks
// dependencies recovered from a copy of that run's tracker.
type parkReplay struct {
	Source string       `json:"source"`
	Round  codeRoundOut `json:"round"`
	Tree   []treeRow    `json:"tree"`
}

func loadParkReplay(t *testing.T, name string) parkReplay {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "park", name+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var r parkReplay
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

// The acceptance replays (fix-loop-depth §7, §8; fixture fallback: a live
// replay needs fresh agent sessions). bl-terra2 seq 2508 and the baseline B3
// run at seq 7073 both ended Code blocked with work landed, and their reports
// stalled. Each round is now partial: the blocked tasks and the ones stranded
// behind them park, nothing else is touched, and nothing is ready. Both are
// read past the re-fix rounds (spw-x5r): a blocked task with open dependents
// parks as task-redesign; before that it goes back to the fix loop instead.
func TestReplayRecordedBlockedRoundsPark(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name             string
		blocked, strands []string
		landed, total    int
	}{
		{"terra2-seq2508", []string{"blu-a6n.10", "blu-a6n.7", "blu-a6n.9"}, []string{"blu-a6n.8"}, 6, 10},
		{"b3-seq7073", []string{"fo2b3-yb8.21", "fo2b3-yb8.26", "fo2b3-yb8.4"}, []string{"fo2b3-yb8.14", "fo2b3-yb8.7", "fo2b3-yb8.8", "fo2b3-yb8.9"}, 22, 29},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			rp := loadParkReplay(t, tc.name)
			if rp.Round.Round != roundBlocked {
				t.Fatalf("fixture round %q, want the recorded blocked", rp.Round.Round)
			}
			if got := partialRound(rp.Round).Round; got != roundPartial {
				t.Fatalf("partialRound: %q, want partial", got)
			}
			if refix := planParking(rp.Round, rp.Tree); len(refix.Items) != 0 || len(refix.Refix) == 0 {
				t.Errorf("with re-fix rounds left: parked %+v refix %+v, want nothing parked and a re-fix", refix.Items, refix.Refix)
			}
			plan := planParking(rp.Round, refixesSpent(rp.Tree))
			var blocked, strands []string
			for _, it := range plan.Items {
				if !it.Unclaimed {
					t.Errorf("%s parked without the unclaimed guard", it.ID)
				}
				switch it.Kind {
				case ParkTaskBlocked, ParkTaskRedesign:
					blocked = append(blocked, it.ID)
				case ParkTaskStranded:
					strands = append(strands, it.ID)
				}
			}
			slices.Sort(blocked)
			slices.Sort(strands)
			if !slices.Equal(blocked, tc.blocked) || !slices.Equal(strands, tc.strands) || len(plan.Ready) != 0 {
				t.Fatalf("plan: blocked %v stranded %v ready %v, want %v and %v", blocked, strands, plan.Ready, tc.blocked, tc.strands)
			}
			work := 0
			for _, r := range rp.Tree {
				if workTask(r) {
					work++
				}
			}
			if plan.Landed != tc.landed || work != tc.total {
				t.Errorf("landed %d of %d work tasks, want %d of %d", plan.Landed, work, tc.landed, tc.total)
			}
		})
	}
}

// From each recorded partial Code on, the run goes on: the code roast, the
// report (which says the epic is left open for the parked tasks) and the
// finish up to its menu, never a stall.
func TestReplayPartialCodeReachesRoastAndFinish(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name   string
		parked int
	}{{"terra2-seq2508", 4}, {"b3-seq7073", 7}} {
		t.Run(tc.name, func(t *testing.T) {
			rp := loadParkReplay(t, tc.name)
			plan := planParking(rp.Round, refixesSpent(rp.Tree))
			var parked []ParkedEntry
			for _, it := range plan.Items {
				parked = append(parked, ParkedEntry{ID: it.ID, Title: it.ID, Kind: it.Kind, Step: "ParkTasks", Reason: it.Reason, Parked: true, Prior: "open"})
			}
			raw, _ := json.Marshal(parked)
			r := newTopRun(t)
			repairWorld(t, r, "pass")
			wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", parkedReadScript, "parked-read", "/records/"+ParkedPath)), shell.Result{Stdout: string(raw)})
			tr := sweepRunWith(t, r, nil, []wftest.Option{wftest.WithOptions(Options{Autonomous: true})}, roastRound(Converged, 0, topReport1))
			if tr.Terminal() == "StopStalled" || slices.Contains(tr.Route(), "finish/StallStatus") {
				t.Fatalf("stalled: %v", tr.Route())
			}
			for _, s := range []string{"RoastCode", "ReportRender", "Finish", "finish/RootPendingLine", "finish/Menu"} {
				if !slices.Contains(tr.Route(), s) {
					t.Fatalf("never reached %s: %v", s, tr.Route())
				}
			}
			want := fmt.Sprintf("epic left open: %d tasks parked", tc.parked)
			found := false
			for _, rec := range tr.Journal() {
				b, _ := json.Marshal(rec)
				found = found || strings.Contains(string(b), want)
			}
			if !found {
				t.Errorf("the report does not say %q", want)
			}
		})
	}
}
