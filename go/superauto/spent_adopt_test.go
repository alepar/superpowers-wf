package superauto

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A design run journaled before the Spent states (design_spent.go) still
// folds onto this definition and takes the new routes. The journal in
// testdata/replay/spent-fix-b26dc659.json was recorded on b26dc659, the last
// definition whose design steps stop on a spent agent: an autonomous run that
// passed the promotion review, a coverage round, a roast round, Step 1 and
// the fix proposal (every state whose retry edges changed) and waits at Fix.
// Adopted here, Fix is offered again; failing it twice takes its new edge to
// FixSpent and on to the re-roast.
func TestRunJournaledBeforeTheSpentStatesAdopts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "replay", "spent-fix-b26dc659.json"))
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
	w, _, _, _ := crossCheckWorld(t)
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootFor(t), Defs: []*wf.Def{designHarness("")}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
	for range 8 {
		st, err := e.Status(run)
		if err != nil {
			t.Fatalf("status after adoption: %v", err)
		}
		if len(st.Recoveries) > 0 {
			if err := e.Recover(run, st.Recoveries[0].Unit, wf.RecoveryGiveUp); err != nil {
				t.Fatal(err)
			}
			continue
		}
		ins, err := e.Next(run, "")
		if err != nil {
			t.Fatalf("next after adoption: %v", err)
		}
		i := slices.IndexFunc(ins, func(in wf.Instruction) bool {
			return in.Kind == wf.InstructionAgent && strings.HasSuffix(in.State, "/Fix")
		})
		if i < 0 {
			break
		}
		if _, err := e.Fail(run, ins[i].Token, "the fixer crashed"); err != nil {
			t.Fatalf("fail Fix: %v", err)
		}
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
	adopted := false
	left := map[string]string{}
	for _, r := range recs[len(old.Records):] {
		adopted = adopted || r.Kind == wf.JournalMigrated
		if r.Kind == wf.JournalTransition {
			var d wf.TransitionData
			_ = json.Unmarshal(r.Data, &d)
			left[r.State[strings.LastIndex(r.State, "/")+1:]] = d.To
		}
	}
	if !adopted || left["Fix"] != "FixSpent" || left["FixSpent"] != "DesignRoast" {
		t.Fatalf("adopted %v, transitions %v; want the adopted run's spent Fix routed through FixSpent to the re-roast", adopted, left)
	}
}

// A design run journaled on bb7fc610, before a blocked conflict step-back
// went through ConflictStepBackBlocked (its Blocked edge targeted FixImpasse
// directly), and waiting at ConflictStepBack still folds onto this
// definition (testdata/replay/conflict-step-back-bb7fc610.json: an
// autonomous run at standard depth whose fix plan would reopen a fixed
// finding). Adopted here, the step-back is offered again; its blocked report
// takes the new edge, and the agent's own report is still an impasse.
func TestRunWaitingAtTheConflictStepBackAdopts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "replay", "conflict-step-back-bb7fc610.json"))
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
	w, _, _, _ := crossCheckWorld(t)
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootFor(t), Defs: []*wf.Def{designHarness("")}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
	if _, err := e.Status(run); err != nil {
		t.Fatalf("status after adoption: %v", err)
	}
	ins, err := e.Next(run, "")
	if err != nil {
		t.Fatalf("next after adoption: %v", err)
	}
	i := slices.IndexFunc(ins, func(in wf.Instruction) bool {
		return in.Kind == wf.InstructionAgent && strings.HasSuffix(in.State, "/ConflictStepBack")
	})
	if i < 0 {
		t.Fatalf("the adopted run does not offer ConflictStepBack: %+v", ins)
	}
	if _, err := e.FailedAs(run, ins[i].Name, "the conflicts file is gone", wf.FailBlocked); err != nil {
		t.Fatalf("blocked ConflictStepBack: %v", err)
	}
	if _, err := e.Next(run, ""); err != nil {
		t.Fatalf("next after the blocked report: %v", err)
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
	adopted := false
	left := map[string]string{}
	for _, r := range recs[len(old.Records):] {
		adopted = adopted || r.Kind == wf.JournalMigrated
		if r.Kind == wf.JournalTransition {
			var d wf.TransitionData
			_ = json.Unmarshal(r.Data, &d)
			left[r.State[strings.LastIndex(r.State, "/")+1:]] = d.To
		}
	}
	if !adopted || left["ConflictStepBack"] != "ConflictStepBackBlocked" || left["ConflictStepBackBlocked"] != "FixImpasse" {
		t.Fatalf("adopted %v, transitions %v; want the adopted run's blocked step-back routed through ConflictStepBackBlocked to the impasse", adopted, left)
	}
}

// A design run journaled on 1a1e04b3, before a local agent's Blocked failure
// went through LocalAgentBlocked (it took the definition's default to
// LocalDesignStopped), and waiting at LocalBrainstorm still folds onto this
// definition (testdata/replay/local-brainstorm-1a1e04b3.json: an autonomous
// run whose cursor selected the pending epic e1.1). Adopted here, the agent
// is offered again; its blocked report takes the new edge, the level ends
// unfinished and the root sets it aside.
func TestRunWaitingAtALocalAgentAdopts(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "replay", "local-brainstorm-1a1e04b3.json"))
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
	w := setAsideWorld()
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootFor(t), Defs: []*wf.Def{designHarness("")}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
	if _, err := e.Status(run); err != nil {
		t.Fatalf("status after adoption: %v", err)
	}
	ins, err := e.Next(run, "")
	if err != nil {
		t.Fatalf("next after adoption: %v", err)
	}
	i := slices.IndexFunc(ins, func(in wf.Instruction) bool {
		return in.Kind == wf.InstructionAgent && strings.HasSuffix(in.State, "/LocalBrainstorm")
	})
	if i < 0 {
		t.Fatalf("the adopted run does not offer LocalBrainstorm: %+v", ins)
	}
	if _, err := e.FailedAs(run, ins[i].Name, "the parent's spec does not say what this level owns", wf.FailBlocked); err != nil {
		t.Fatalf("blocked LocalBrainstorm: %v", err)
	}
	if _, err := e.Next(run, ""); err != nil {
		t.Fatalf("next after the blocked report: %v", err)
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
	adopted := false
	left := map[string]string{}
	for _, r := range recs[len(old.Records):] {
		adopted = adopted || r.Kind == wf.JournalMigrated
		if r.Kind == wf.JournalTransition {
			var d wf.TransitionData
			_ = json.Unmarshal(r.Data, &d)
			left[r.State[strings.LastIndex(r.State, "/")+1:]] = d.To
		}
	}
	if !adopted || left["LocalBrainstorm"] != "LocalAgentBlocked" || left["LocalAgentBlocked"] != "LocalDesignUnfinished" || left["Descend"] != "DescendSpent" || left["DescendSpent"] != "DescendCursor" {
		t.Fatalf("adopted %v, transitions %v; want the adopted run's blocked agent routed through LocalAgentBlocked to the unfinished level, set aside by the root", adopted, left)
	}
	if entries := gateLedgerEntries(w); len(entries) != 1 || !strings.Contains(entries[0], "e1.1 has no finished local design") {
		t.Errorf("gate ledger entries %q, want one gap naming the level", entries)
	}
}

// A code run journaled on be13c28a, before RefixPlan gained its edge to
// ParkedOnlyCheck (a launch that dispatched nothing and left only parked
// work goes on to Finish), still folds onto this definition
// (testdata/replay/refix-park-gate-be13c28a.json.gz: an attended run in which
// t1 landed, t2 stayed blocked, RefixPlan sent the round to the ParkGate, and
// the run waits there). RefixPlan's recorded output and its edge to the gate
// are read back as they were recorded, and the gate is offered again. (With
// RefixPlan's output type changed instead of a state added, the engine
// refuses the adoption: "its states do not all carry over".)
func TestRunPastRefixPlanAdopts(t *testing.T) {
	f, err := os.Open(filepath.Join("testdata", "replay", "refix-park-gate-be13c28a.json.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var old struct {
		Assets  string
		Records []wf.JournalRecord
	}
	if err := json.NewDecoder(z).Decode(&old); err != nil {
		t.Fatal(err)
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
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"}, trackedBead{ID: "t2", BlockedBy: "t1"})
	reg := wf.NewAdapters()
	if err := reg.Register(withNoLedger(w)); err != nil {
		t.Fatal(err)
	}
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skillsRootDir(t), Defs: []*wf.Def{codeHarness(false)}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
	if _, err := e.Status(run); err != nil {
		t.Fatalf("status after adoption: %v", err)
	}
	ins, err := e.Next(run, "")
	if err != nil {
		t.Fatalf("next after adoption: %v", err)
	}
	if !slices.ContainsFunc(ins, func(in wf.Instruction) bool { return strings.HasSuffix(in.State, "/ParkGate") }) {
		t.Fatalf("the adopted run does not offer the ParkGate: %+v", ins)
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
	if !slices.ContainsFunc(recs[len(old.Records):], func(r wf.JournalRecord) bool { return r.Kind == wf.JournalMigrated }) {
		t.Fatalf("the run was not adopted onto this definition: %d records appended", len(recs)-len(old.Records))
	}
}
