package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The person holds the workflow once invented are routes now, and no route
// of today's definitions enters ScopeSizeHold, ScopeBriefHold, BeadsFiledHold
// or AmendRoastSettledHold. Already offered holds remain answerable on
// compatible definitions. The changed redesign result and amendment-roast
// contracts require a pin. Synthetic journals exercise the two affected
// answers. Each journal in
// testdata/replay/hold-*-d683a972.json was recorded on d683a972 (the last
// definition whose routes reach all five holds) and ends with its gate open.
// The three design journals reach their hold after a coverage round: the
// engine's adoption check refuses a design run that has journaled no round
// yet onto any changed definition, the unchanged base's included, so a hold
// before the first round is not adoptable whatever this change does. Here
// adoption finds the state, offers the gate, takes the person's answer and
// leaves the hold on that answer's edge.
func TestRunsWaitingAtALegacyHoldAreStillAnswerable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		fixture, hold, answer, to string
		def                       func() *wf.Def
		world                     func(root string) *wftest.World
	}{
		{"scope-size", "ScopeSizeHold", string(scopeSizeRetry), "ScopeSizeGated", func() *wf.Def { return designHarness("") },
			func(string) *wftest.World { return missingSizeWorld(t) }},
		{"scope-brief", "ScopeBriefHold", string(keptBriefSetAside), "ScopeBriefPark", func() *wf.Def { return designHarness("") },
			func(string) *wftest.World { w, _ := keptBriefWorld(t); return w }},
		{"cursor-repair", "CursorRepairHold", string(cursorRetry), "DescendCursor", func() *wf.Def { return designHarness("") },
			func(string) *wftest.World { return cursorInconsistentWorld() }},
		{"beads-filed", "BeadsFiledHold", string(beadsFiledRetry), "BeadsFiled", func() *wf.Def { return redesignHarness() },
			func(root string) *wftest.World {
				w := redesignWorld()
				wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{})
				wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")),
					planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1", Parent: "missing"}}}))
				return w
			}},
		{"amend-roast-settled", "AmendRoastSettledHold", string(amendSettledRetry), "AmendRoastSettled", func() *wf.Def { return redesignHarness() },
			func(root string) *wftest.World {
				w := redesignWorld()
				withDesignReportsResult(w, func() shell.Result { return shell.Result{Exit: 1} })
				wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), planOut(t, BeadPlan{}))
				return w
			}},
	} {
		t.Run(tc.hold, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "replay", "hold-"+tc.fixture+"-d683a972.json"))
			if err != nil {
				t.Fatal(err)
			}
			var old struct {
				Assets  string
				Records []wf.JournalRecord
			}
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			run := old.Records[0].Run
			// The recorded asset root: the run keeps reading its own assets.
			root := old.Assets
			reg := wf.NewAdapters()
			if err := reg.Register(tc.world(root)); err != nil {
				t.Fatal(err)
			}
			pinReason := map[string]string{
				"BeadsFiledHold":        "redesignRun (child redesign-cycle",
				"AmendRoastSettledHold": "redesign-cycle/AmendRoastSettledHold (child super-roast",
			}[tc.hold]
			j, e := openReplayBehavior(t, old.Records, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootFor(t), Defs: []*wf.Def{tc.def()}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }}, pinReason)
			ins, err := e.Next(run, "")
			if err != nil {
				t.Fatalf("next after adoption: %v", err)
			}
			var gate wf.Instruction
			for _, in := range ins {
				if in.Kind == wf.InstructionHumanGate && strings.HasSuffix(in.State, tc.hold) {
					gate = in
				}
			}
			if gate.State == "" {
				t.Fatalf("adopted run does not offer %s: %+v", tc.hold, ins)
			}
			if err := e.Answer(run, gate.State, tc.answer); err != nil {
				t.Fatalf("answer %s at %s: %v", tc.answer, tc.hold, err)
			}
			if _, err := e.Next(run, ""); err != nil {
				t.Fatalf("next after the answer: %v", err)
			}
			unlock, err := j.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			recs, err := j.Records(run)
			unlock()
			if err != nil {
				t.Fatal(err)
			}
			adopted, left := false, ""
			for _, r := range recs[len(old.Records):] {
				adopted = adopted || r.Kind == wf.JournalMigrated
				if r.Kind == wf.JournalTransition && r.State == tc.hold {
					var d wf.TransitionData
					_ = json.Unmarshal(r.Data, &d)
					left = d.To
				}
			}
			if !adopted || left != tc.to {
				t.Fatalf("adopted %v, left %s for %q; want the answer %q to take the hold's edge to %s", adopted, tc.hold, left, tc.answer, tc.to)
			}
		})
	}
}

// Review round 1, B1: autonomous runs parked at ScopeExtension on an older
// definition are the runs the policy freeze is for. The journals in
// testdata/replay/hold-*-d81d84a3.json were recorded on d81d84a3 (the
// definition before the policy freeze): autonomous runs waiting at a gate
// before any coverage or roast round, one at its first ScopeExtension gate
// and one at CursorRepairHold. The engine's adoption check used to refuse
// both: ConflictStepCheck and FixCrossCheck bind {round}, and a path reached
// them through no state that stores one (spw-v3z). RoastExitRound stores it
// now.
// Adopted onto this definition the gate is offered and answerable, and the
// run goes on from the answer: a frozen scope goes to ScopeFrozen, then
// coverage.
func TestRunsWaitingBeforeTheirFirstRoundAreAdoptable(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		fixture, hold, answer string
		visits                []string
		world                 func() *wftest.World
	}{
		{"scope-extension", "ScopeExtension", string(freezeScope), []string{"ScopeFrozen", "CoverageRound"}, func() *wftest.World { return flatScopeWorld(t, 81) }},
		{"cursor-repair-early", "CursorRepairHold", string(cursorRetry), []string{"DescendCursor"}, cursorInconsistentWorld},
	} {
		t.Run(tc.hold, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("testdata", "replay", "hold-"+tc.fixture+"-d81d84a3.json"))
			if err != nil {
				t.Fatal(err)
			}
			var old struct {
				Assets  string
				Records []wf.JournalRecord
			}
			if err := json.Unmarshal(raw, &old); err != nil {
				t.Fatal(err)
			}
			for _, r := range old.Records {
				if strings.HasSuffix(r.State, "CoverageRound") || strings.HasSuffix(r.State, "ReportsArg") {
					t.Fatalf("the fixture journaled a round at %s: it must wait before its first", r.State)
				}
			}
			j := wf.MemJournal()
			run := old.Records[0].Run
			unlock, err := j.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range old.Records {
				if err := j.Append(r); err != nil {
					t.Fatal(err)
				}
			}
			unlock()
			reg := wf.NewAdapters()
			if err := reg.Register(tc.world()); err != nil {
				t.Fatal(err)
			}
			e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootFor(t), Defs: []*wf.Def{designHarness("")}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
			ins, err := e.Next(run, "")
			if err != nil {
				t.Fatalf("next after adoption: %v", err)
			}
			var gate wf.Instruction
			for _, in := range ins {
				if in.Kind == wf.InstructionHumanGate && strings.HasSuffix(in.State, tc.hold) {
					gate = in
				}
			}
			if gate.State == "" {
				t.Fatalf("adopted run does not offer %s: %+v", tc.hold, ins)
			}
			if err := e.Answer(run, gate.State, tc.answer); err != nil {
				t.Fatalf("answer %s: %v", tc.answer, err)
			}
			if _, err := e.Next(run, ""); err != nil {
				t.Fatalf("next after the answer: %v", err)
			}
			unlock, err = j.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			recs, err := j.Records(run)
			unlock()
			if err != nil {
				t.Fatal(err)
			}
			adopted, visited := false, map[string]bool{}
			for _, r := range recs[len(old.Records):] {
				adopted = adopted || r.Kind == wf.JournalMigrated
				visited[r.State] = true
			}
			for _, want := range tc.visits {
				if !adopted || !visited[want] {
					t.Fatalf("adopted %v, visited %v; want %v after the answer %q", adopted, visited, tc.visits, tc.answer)
				}
			}
		})
	}
}
