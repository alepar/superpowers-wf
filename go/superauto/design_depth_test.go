package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// realStepBackRoot is the design fixture assets with the real step-back
// prompt, so a test reads the step-back instruction as issued.
func realStepBackRoot(t *testing.T) string {
	t.Helper()
	root := skillsRootFor(t)
	b, err := os.ReadFile("../../skills/super-design/step-back-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "super-design", "step-back-prompt.md"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	return root
}

// runDesignAt is runDesignWithParams over the assets at root.
func runDesignAt(t *testing.T, root string, o Options, w *wftest.World, overrides map[string]string, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt", "runTag": "demo-tag"}
	for k, v := range overrides {
		params[k] = v
	}
	return wftest.New(designHarness(""), wftest.WithOptions(o), wftest.WithAssets(root), wftest.WithParams(params),
		wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
}

// The design roast follows the depth schedule (fix-loop-depth §4, §5): a
// loop that never converges runs the depth's fix rounds, the cycle's third
// round is a forced step-back, the round after the last fix round is the
// roast's capped round, and exhaustion parks the open Blocking finding at the
// ledger exit ("fix budget spent (round N)") and goes on to ready: no
// extension round, no CappedGate, no FindingDecision.
func TestDesignRoastFollowsTheDepthSchedule(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		depth  string
		fixes  int
		forced []int // the fix rounds whose step-back is forced
	}{
		{DepthQuick, 2, nil},
		{DepthStandard, 5, []int{3}},
	} {
		t.Run(tc.depth, func(t *testing.T) {
			f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
			l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
			w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
			steps := designThroughCoverage()
			for r := 1; r <= tc.fixes; r++ {
				steps = append(steps, roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", r)),
					wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
			}
			last := tc.fixes + 1
			steps = append(steps, roastRound(Capped, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", last)),
				wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}))
			// design-rounds lifts the default two-round budget so the depth
			// schedule is the limit under test.
			tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: tc.depth, DesignRoundsParam: "100"}, steps...)
			if tr.Terminal() != "DesignReady" {
				t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
			}
			if n := visitsOf(tr, "DesignRoast"); n != last {
				t.Errorf("%d design roast rounds, want %d", n, last)
			}
			for _, s := range []string{"CappedGate", "FindingDecision"} {
				if visitsOf(tr, s) != 0 {
					t.Errorf("the spent schedule visited %s", s)
				}
			}
			// Only the round after the last fix round is capped.
			var caps []int
			var forced []int
			step1 := 0
			for _, j := range tr.Journal() {
				switch {
				case j.Kind == wf.JournalChildSpawned && j.State == "DesignRoast":
					var spawn struct {
						Input durableRoastInput `json:"input"`
					}
					_ = json.Unmarshal(j.Data, &spawn)
					caps = append(caps, spawn.Input.Cap)
				case j.Kind == wf.JournalInstructionIssued && j.State == "Step1":
					step1++
					var d struct{ Prompt string }
					_ = json.Unmarshal(j.Data, &d)
					switch {
					case strings.Contains(d.Prompt, "This round is: "+roundKindForced):
						forced = append(forced, step1)
						// The forced round's instructions are the prompt's own
						// text, outside the placeholder the binding replaces.
						for _, guidance := range []string{
							"Start with the simplest design",
							"name the obstacle that rules out every larger",
							"Give the evidence in `pattern`",
						} {
							if !strings.Contains(d.Prompt, guidance) {
								t.Errorf("forced step-back %d lacks %q", step1, guidance)
							}
						}
					case !strings.Contains(d.Prompt, "This round is: "+roundKindOrdinary):
						t.Errorf("step-back %d names no round kind", step1)
					}
				}
			}
			wantCaps := make([]int, last)
			wantCaps[last-1] = last
			if !slices.Equal(caps, wantCaps) {
				t.Errorf("roast caps %v, want %v", caps, wantCaps)
			}
			if !slices.Equal(forced, tc.forced) {
				t.Errorf("forced step-backs at %v, want %v", forced, tc.forced)
			}
			e := mustEntry(t, l, f.ID)
			if e.Status != StatusEscalated || !e.Parked || e.Reason != fmt.Sprintf("fix budget spent (round %d)", last) {
				t.Errorf("entry %+v", e)
			}
		})
	}
}

// A degraded design coverage round's note (the CoverageSettled edge effect)
// is read back by the report's records read and listed as untested scope, one
// line per level and round; a schedule-spent finding reads "parked" in Needs
// your decision, a real escalation still "escalated".
func TestDegradedCoverageAndParkedFindingsReachTheReport(t *testing.T) {
	t.Parallel()
	needBash(t)
	records := t.TempDir()
	for _, n := range []struct{ epic, round string }{{"e1", "1"}, {"e1.2", "2"}} {
		e := coverageFileEffect(wf.KeyOf("coverage-degraded", n.epic, n.round), filepath.Join(records, coverageDegradedPath(n.epic, n.round)), coverageDegradedNote(n.epic, n.round)).(wf.ExternalEffect)
		argv := argvStrings(e.Args["argv"])
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(e.Args["stdin"].(string))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", argv, err, out)
		}
	}
	out, err := exec.Command("bash", "-c", promoLedgersScript, "promo-ledgers", records+"/").CombinedOutput()
	if err != nil {
		t.Fatalf("%v %s", err, out)
	}
	untested := degradedCoverageLines(string(out))
	if len(untested) != 2 || parkedPromotionLines(string(out)) != nil {
		t.Fatalf("untested %q from %s", untested, out)
	}

	f, g := roastIn("§ Rollback", "the rollback path is undefined", "Blocking"), roastIn("§ Cache", "the cache key is unowned", "Should-fix")
	l := EscalateSpent(NewLedger().Merge(SourceDesignRoast, 1, []Finding{f}), OwnerDesign, 6)
	kept, _ := KeepEntry(mustEntry(t, l, f.ID), true)
	l = l.Update(kept).Merge(SourceDesignRoast, 2, []Finding{g})
	esc, _ := Escalate(mustEntry(t, l, g.ID), "needs a decision: who owns the cache key")
	kept, _ = KeepEntry(esc, true)
	l = l.Update(kept)
	report := composeReport(ReportInput{StatusLine: "status", Untested: untested, Ledger: &l})
	for _, want := range []string{
		"design coverage round 1 of e1: fewer than two valid coverage reviews",
		"design coverage round 2 of e1.2: fewer than two valid coverage reviews",
		"(parked: fix budget spent (round 6))",
		"(escalated: needs a decision: who owns the cache key)",
	} {
		if !strings.Contains(report, want) {
			t.Errorf("report.md lacks %q:\n%s", want, report)
		}
	}
}

// The CoverageSettled edge of a degraded round (one valid review) writes the
// round's note; a round with two valid reviews writes none.
func TestDegradedCoverageRoundWritesItsNote(t *testing.T) {
	t.Parallel()
	for _, valid := range []int{1, 2} {
		steps := designThroughCoverage()
		steps[6] = wftest.SubmitAt("CoverageUnion", CoverageUnionResult{Valid: valid, Findings: []CoverageFinding{}})
		w := designWorld(bd.Issue{ID: "l1"})
		runDesign(t, Options{Autonomous: true}, w, append(steps, roastRound(Converged, 0, "/records/demo-roast-design-1.md"))...)
		notes := 0
		for _, e := range wftest.Applied(w) {
			if strings.HasPrefix(fmt.Sprint(e.Key), "coverage-degraded/") {
				notes++
				if in, _ := e.Args["stdin"].(string); in == "" {
					t.Error("the note has no content")
				}
			}
		}
		if want := map[int]int{1: 1, 2: 0}[valid]; notes != want {
			t.Errorf("%d valid reviews: %d notes, want %d", valid, notes, want)
		}
	}
}

// adoptedRun is what driving an adopted legacy design journal on recorded:
// the step-back kinds and roast caps after adoption, whether it was adopted,
// and the designFixRound increments of the edge that journaled the backfill
// (-1 when none did).
type adoptedRun struct {
	kinds    []string
	caps     []int
	adopted  bool
	backfill int
}

// adoptLegacyDesign strips the depth schedule's counters from tr's journal,
// gives it an older definition hash, adopts it onto the current design
// definition with the real engine, and drives it (every roast round not
// converged, every step-back local, every fix applied) until the roast at
// round stopAt; each proposal plans the work items work.
func adoptLegacyDesign(t *testing.T, root string, w *wftest.World, tr *wftest.Trace, firstRound, stopAt int, work ...string) adoptedRun {
	t.Helper()
	schedule := []string{"designFixRound", "designScheduleTracked", "designStepBackCycle"}
	var old []wf.JournalRecord
	for _, r := range tr.Journal() {
		r.DefHash = "sha256:before-depth"
		if r.Kind == wf.JournalTransition {
			var td wf.TransitionData
			if err := json.Unmarshal(r.Data, &td); err == nil && len(td.Incs) > 0 {
				td.Incs = slices.DeleteFunc(td.Incs, func(n string) bool {
					return slices.ContainsFunc(schedule, func(s string) bool { return strings.HasSuffix(n, s) })
				})
				r.Data, _ = json.Marshal(td)
			}
		}
		old = append(old, r)
	}
	return adoptDesignJournal(t, root, w, old, firstRound, stopAt, work...)
}

// adoptDesignJournal adopts the journal old onto the current design
// definition with the real engine and drives it as adoptLegacyDesign does.
func adoptDesignJournal(t *testing.T, root string, w *wftest.World, old []wf.JournalRecord, firstRound, stopAt int, work ...string) adoptedRun {
	t.Helper()
	j := wf.MemJournal()
	run := old[0].Run
	unlock, err := j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range old {
		if err := j.Append(r); err != nil {
			t.Fatal(err)
		}
	}
	unlock()
	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}
	e := wf.NewEngine(j, reg, wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: root, Defs: []*wf.Def{designHarness("")}, Adopt: true, RunDir: func(wf.RunID) string { return t.TempDir() }})
	round, done := firstRound, false
	for step := 0; step < 80 && !done; step++ {
		ins, err := e.Next(run, "")
		if err != nil {
			t.Fatalf("next: %v", err)
		}
		if len(ins) == 0 {
			t.Fatal("nothing to do")
		}
		for _, in := range ins {
			var out any
			switch {
			case strings.HasSuffix(in.State, "fakeRoastRound"):
				if round == stopAt {
					done = true
					continue
				}
				out = RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: fmt.Sprintf("/records/demo-roast-design-%d.md", round)}}
				round++
			case strings.HasSuffix(in.State, "Step1"):
				out = stepBackLocal()
			case strings.HasSuffix(in.State, "FixPropose"):
				out = planOf(work...)
			case strings.HasSuffix(in.State, "FixCrossCheck"):
				out = crossCheckOut{Conflicts: []planConflict{}}
			case strings.HasSuffix(in.State, "Fix"):
				out = fixOut{Fixed: true}
			default:
				t.Fatalf("unexpected instruction %s %s", in.Kind, in.State)
			}
			b, _ := json.Marshal(out)
			if _, err := e.Submit(run, wf.Submission{Token: in.Token, Child: in.Child, Output: b}); err != nil {
				t.Fatalf("submit %s: %v", in.State, err)
			}
		}
	}
	if !done {
		t.Fatalf("the adopted run never reached round %d", stopAt)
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
	got := adoptedRun{backfill: -1}
	for _, r := range recs[len(old):] {
		switch r.Kind {
		case wf.JournalMigrated:
			got.adopted = true
		case wf.JournalInstructionIssued:
			if r.State == "Step1" {
				var d struct{ Prompt string }
				_ = json.Unmarshal(r.Data, &d)
				switch {
				case strings.Contains(d.Prompt, "This round is: "+roundKindForced):
					got.kinds = append(got.kinds, "forced")
				case strings.Contains(d.Prompt, "This round is: "+roundKindOrdinary):
					got.kinds = append(got.kinds, "ordinary")
				default:
					got.kinds = append(got.kinds, "?")
				}
			}
		case wf.JournalTransition:
			var td wf.TransitionData
			_ = json.Unmarshal(r.Data, &td)
			if slices.ContainsFunc(td.Incs, func(s string) bool { return strings.HasSuffix(s, "designScheduleTracked") }) {
				got.backfill = 0
				for _, inc := range td.Incs {
					if strings.HasSuffix(inc, "designFixRound") {
						got.backfill++
					}
				}
			}
		case wf.JournalChildSpawned:
			if r.State == "DesignRoast" {
				var spawn struct {
					Input durableRoastInput `json:"input"`
				}
				_ = json.Unmarshal(r.Data, &spawn)
				got.caps = append(got.caps, spawn.Input.Cap)
			}
		}
	}
	return got
}

// A run journaled before the depth schedule, adopted partway through its
// design roast loop, keeps the fix rounds it spent (review ruling: backfill
// at adoption). The journal is a real design run two fix rounds in, with the
// schedule's counters stripped and an older definition hash; the engine
// adopts it onto the current definition. Its round-3 step-back is the forced
// one (two fix rounds read back from roastDesignRound), its first fix edge
// journals the backfill, and the roast is capped at round 6, not 8.
func TestAdoptedDesignLoopKeepsItsSpentFixRounds(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	steps := designThroughCoverage()
	for r := 1; r <= 2; r++ {
		steps = append(steps, roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", r)),
			wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
	}
	root := realStepBackRoot(t)
	tr := runDesignAt(t, root, Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard, DesignRoundsParam: "100"}, steps...)
	if visitsOf(tr, "DesignRoast") != 3 || tr.Terminal() != "" {
		t.Fatalf("the recorded run did not stop at round 3: %v", tr.Route())
	}
	got := adoptLegacyDesign(t, root, w, tr, 3, 6, f.ID)
	if !got.adopted {
		t.Error("the run was not adopted")
	}
	if got.backfill != 3 {
		t.Errorf("the backfill edge journaled %d fix rounds, want the two earlier plus its own", got.backfill)
	}
	if !slices.Equal(got.kinds, []string{"forced", "ordinary", "ordinary"}) {
		t.Errorf("adopted step-backs %v, want round 3 forced, rounds 4 and 5 ordinary", got.kinds)
	}
	if !slices.Equal(got.caps, []int{0, 0, 6}) {
		t.Errorf("adopted roast caps %v, want rounds 4 and 5 uncapped and round 6 capped", got.caps)
	}
}

// Adopted mid-redesign (review round 2): round 1's step-back took the Amend
// edge before roastDesignRound moved, and the redesign aborted (its designer
// blocked); the run is adopted at the fix that follows. Round 1's in-flight
// step-back is counted on that completing edge, so cycle 1 offers no second
// one: rounds 2 to 5 are all ordinary, and the roast is capped at round 6.
func TestAdoptedMidRedesignCountsItsStepBack(t *testing.T) {
	t.Parallel()
	type Started struct{} // the redesign designer's marker name
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	redesign := StepBackResult{Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "one decision", Target: "the target design", Pattern: "r1 [Blocking] § Rollback", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "§ Rollback", To: "a journaled rollback", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "change the owner"}}
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", redesign), wftest.Fail[Started, AmendDraft](nil, wf.FailBlocked, "the designer cannot read the spec"))
	root := realStepBackRoot(t)
	tr := runDesignAt(t, root, Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard, DesignRoundsParam: "100"}, steps...)
	if visitsOf(tr, "Amend") != 1 || visitsOf(tr, "DesignFixItems") != 1 || tr.Terminal() != "" {
		t.Fatalf("the recorded run did not abort its redesign and wait at the fix: %v", tr.Route())
	}
	got := adoptLegacyDesign(t, root, w, tr, 2, 6, f.ID)
	if !got.adopted || got.backfill != 1 {
		t.Errorf("adopted %v, backfill %d fix rounds, want adopted and round 1's own", got.adopted, got.backfill)
	}
	if !slices.Equal(got.kinds, []string{"ordinary", "ordinary", "ordinary", "ordinary"}) {
		t.Errorf("adopted step-backs %v, want rounds 2 to 5 ordinary (cycle 1 took its step-back in flight)", got.kinds)
	}
	if !slices.Equal(got.caps, []int{0, 0, 0, 0, 6}) {
		t.Errorf("adopted roast caps %v, want rounds 2 to 5 uncapped and round 6 capped", got.caps)
	}
}

// A cycle that took no step-back banks none for the next (review round 1):
// at deep depth, cycle 1's forced round answered local takes no step-back;
// round 4's redesign is cycle 2's own, and its edge journals cycle 2 as the
// latest step-back's, so cycle 2 takes no second one (StepBackAllowed).
func TestDesignStepBackIsJournaledPerCycle(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	steps := designThroughCoverage()
	for r := 1; r <= 3; r++ {
		steps = append(steps, roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", r)),
			wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
	}
	redesign := StepBackResult{Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "one decision", Target: "the target design", Pattern: "r1 [Blocking] § Rollback", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "§ Rollback", To: "a journaled rollback", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "change the owner"}}
	steps = append(steps, roastRound(NotConverged, 1, "/records/demo-roast-design-4.md"), wftest.SubmitAt("Step1", redesign))
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthDeep}, steps...)
	var toAmend []string
	cycleIncs := 0
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalTransition {
			continue
		}
		var td wf.TransitionData
		_ = json.Unmarshal(r.Data, &td)
		for _, inc := range td.Incs {
			if strings.HasSuffix(inc, "designStepBackCycle") {
				cycleIncs++
			}
		}
		if r.State == "StepBranch" && td.To == "Amend" {
			toAmend = append(toAmend, strings.Join(td.Incs, ","))
		}
	}
	if len(toAmend) != 1 {
		t.Fatalf("round 4's redesign did not reach Amend: %v (route %v)", toAmend, tr.Route())
	}
	if cycleIncs != 2 {
		t.Errorf("the step-back cycle rose %d times, want 2 (cycle 2): %v", cycleIncs, toAmend)
	}
}

// proposeStep submits a fix plan with one fix for each of ids, the round's
// open work items; crossCheckClean finds no conflict.
func proposeStep(ids ...string) wftest.Step {
	return wftest.SubmitAt("FixPropose", planOf(ids...))
}

func planOf(ids ...string) fixPlan {
	p := fixPlan{Fixes: []plannedFix{}}
	for _, id := range ids {
		p.Fixes = append(p.Fixes, plannedFix{Entry: id, Change: "fix " + id, Files: []string{}})
	}
	return p
}

func crossCheckClean() wftest.Step {
	return wftest.SubmitAt("FixCrossCheck", crossCheckOut{Conflicts: []planConflict{}})
}

// Roast policy rule 3 (vision, 2026-11-20): by default the design roast runs
// at most 2 rounds, whatever the depth. The second is the capped round, and
// the design goes on with the open finding parked ("fix budget spent").
func TestDesignRoastRunsTwoRoundsByDefault(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(Capped, 1, "/records/demo-roast-design-2.md"), wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}))
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, steps...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := visitsOf(tr, "DesignRoast"); n != 2 {
		t.Errorf("%d design roast rounds, want 2", n)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || !e.Parked || e.Reason != SpentCause(2) {
		t.Errorf("entry %+v, want parked: %s", e, SpentCause(2))
	}
}

// 57049267 review round 1, finding 3: design-rounds=1 is one round: the
// first design roast round is the capped one, and the open finding is parked.
func TestDesignRoastRunsOneRoundWhenAsked(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	steps := append(designThroughCoverage(), roastRound(Capped, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}))
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard, DesignRoundsParam: "1"}, steps...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var caps []int
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "DesignRoast" {
			var spawn struct {
				Input durableRoastInput `json:"input"`
			}
			_ = json.Unmarshal(j.Data, &spawn)
			caps = append(caps, spawn.Input.Cap)
		}
	}
	if !slices.Equal(caps, []int{1}) {
		t.Errorf("design roast caps %v, want [1] (the only round is capped)", caps)
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusEscalated || !e.Parked || e.Reason != SpentCause(1) {
		t.Errorf("entry %+v, want parked: %s", e, SpentCause(1))
	}
}

// 57049267 review round 1: a run recorded before design-rounds existed (its
// run_started params lack it) and adopted after its second round reads the
// default budget of two: the round already under way finishes, and the next
// design roast round is the capped one.
func TestAdoptedDesignPastTwoRoundsReadsTheDefaultBudget(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, _ := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	steps := designThroughCoverage()
	for r := 1; r <= 2; r++ {
		steps = append(steps, roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-design-%d.md", r)),
			wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
	}
	root := realStepBackRoot(t)
	tr := runDesignAt(t, root, Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard, DesignRoundsParam: "100"}, steps...)
	if visitsOf(tr, "DesignRoast") != 3 || tr.Terminal() != "" {
		t.Fatalf("the recorded run did not stop at round 3: %v", tr.Route())
	}
	var old []wf.JournalRecord
	for _, r := range tr.Journal() {
		r.DefHash = "sha256:before-design-rounds"
		if r.Kind == wf.JournalRunStarted {
			var data wf.RunStartedData
			if err := json.Unmarshal(r.Data, &data); err != nil {
				t.Fatal(err)
			}
			delete(data.Params, DesignRoundsParam)
			r.Data, _ = json.Marshal(data)
		}
		old = append(old, r)
	}
	got := adoptDesignJournal(t, root, w, old, 3, 4, f.ID)
	if !got.adopted {
		t.Error("the run was not adopted")
	}
	if !slices.Equal(got.caps, []int{4}) {
		t.Errorf("adopted roast caps %v, want round 4 capped (the default two-round budget)", got.caps)
	}
}
