package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The terminals a gap can still reach after the design that recorded it:
// the standalone super-code entry's, and the redesign cycle's.

// gapLedgers runs a design whose promotion review is blocked to its end and
// writes its entries into dir with the real ledger script: the records an
// epic's design leaves when it proceeded past a gap. It returns the real
// listing of them.
func gapLedgers(t *testing.T, dir string) string {
	t.Helper()
	w := designWorld(bd.Issue{ID: "l1"})
	steps := append(append(designThroughCoverage()[:2], failAt("PromoReview", wf.FailBlocked, "the tree dump is gone")), designThroughCoverage()[3:]...)
	tr := runDesign(t, Options{Autonomous: true, SkipPlanRoast: true}, w, append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("the design did not end ready past its gap: terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	listing := writtenLedgers(t, w, dir)
	if len(designGaps(listing)) != 1 {
		t.Fatalf("the design left %d gaps, want 1:\n%s", len(designGaps(listing)), listing)
	}
	return listing
}

// The standalone super-code entry (SuperCode, the definition cmd/super
// starts) over an epic whose design proceeded past a gap never ends a
// success: its own Code child reads the promotion ledgers into the final
// review's readiness, the real report-status reads them into the status
// line, and Drained ends partial with a report.md whose verdict is not
// ready and names the gap. The same run with no ledger ends a success.
func TestStandaloneCodeOverADesignGapEndsPartial(t *testing.T) {
	t.Parallel()
	needBash(t)
	const want = "PromoReview could not act"
	for _, tc := range []struct {
		name, answer string
		gap          bool
	}{{"gap, kept", "coordinator", true}, {"gap, merged", "merge", true}, {"gap, pull request", "pr", true}, {"clean", "coordinator", false}} {
		t.Run(tc.name, func(t *testing.T) {
			gap := tc.gap
			dir := t.TempDir()
			clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(filepath.Join(dir, RunMDPath), clean, 0o644); err != nil {
				t.Fatal(err)
			}
			listing := ""
			if gap {
				listing = gapLedgers(t, dir)
			}
			w, params, assets := standaloneWorld(t, "")
			// A merge removes the worktree before the cleanup facts.
			wftest.Set(w, fsx.Exists("/wt"), false)
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					argv := argvOfRead(d)
					switch {
					case d.Adapter == "shell" && len(argv) > 3 && argv[3] == "promo-ledgers":
						v, _ := json.Marshal(shell.Result{Stdout: listing})
						return v, true
					case d.Adapter == "shell" && len(argv) > 3 && strings.HasSuffix(argv[1], "/super-auto/scripts/report-status") && argv[3] == "--tip":
						// The real script over the real ledgers beside run.md.
						out, err := exec.Command("bash", "../../skills/super-auto/scripts/report-status", filepath.Join(dir, RunMDPath), "--tip", "3f9c2e1").Output()
						if err != nil {
							t.Errorf("report-status: %v", err)
						}
						v, _ := json.Marshal(shell.Result{Stdout: string(out)})
						return v, true
					}
					return next(d)
				}
			})
			tr := wftest.New(SuperCode(), wftest.WithAssets(assets), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(
				wftest.SubmitAt("FinalRev", cleanReview()), wftest.AnswerAt("finish/Menu", tc.answer))
			if tr.Terminal() != "Drained" {
				t.Fatalf("terminal %q, want Drained: %v", tr.Terminal(), tr.Route())
			}
			// The Code child's own acceptance read the ledgers.
			var review *FinalReview
			for _, r := range tr.Journal() {
				if r.Kind == wf.JournalAccepted && strings.HasSuffix(r.Instance+"/"+r.State, "StandaloneAcceptance") {
					var acc struct{ Output codeAcceptance }
					if json.Unmarshal(r.Data, &acc) == nil && acc.Output.Review != nil {
						review = acc.Output.Review
					}
				}
			}
			if review == nil {
				t.Fatalf("StandaloneAcceptance computed no review: %v", tr.Route())
			}
			report := deliveredText(t, wftest.Applied(w), "report", "/records/"+ReportPath)
			status := firstLine(report)
			_, rest, _ := strings.Cut(report, "## Verdict\n")
			verdict, _, _ := strings.Cut(rest, "\n## ")
			outcome := runEndedOutcome(t, tr)
			if !gap {
				if !review.Ready || outcome != wf.Success || !strings.HasPrefix(status, "status: clean") || !strings.Contains(verdict, "Ready to land") {
					t.Errorf("with no ledger: review ready %v %q, outcome %s, status %q, verdict:\n%s", review.Ready, review.ReadyReasons, outcome, status, verdict)
				}
				return
			}
			if review.Ready || !strings.Contains(strings.Join(review.ReadyReasons, ";"), want) {
				t.Errorf("the Code child's review: ready %v %q, want not ready naming %q", review.Ready, review.ReadyReasons, want)
			}
			if outcome != wf.Partial {
				t.Errorf("run_ended outcome = %s, want partial", outcome)
			}
			if !strings.HasPrefix(status, "status: not ready") || !strings.Contains(status, "task-tree gaps") {
				t.Errorf("status line %q, want not ready for the task-tree gap", status)
			}
			if !strings.Contains(verdict, "Not ready.") || !strings.Contains(verdict, want) {
				t.Errorf("Verdict is not a not-ready one naming %q:\n%s", want, verdict)
			}
			for _, s := range []string{"Ready to land", "No work was dropped"} {
				if strings.Contains(report, s) {
					t.Errorf("report.md says %q:\n%s", s, report)
				}
			}
			if !strings.Contains(report, "\noutcome: partial") || !strings.Contains(report, "the design proceeded past a gap in the task tree") {
				t.Errorf("report.md lacks the partial outcome or the gap's decision line:\n%s", report)
			}
			for _, e := range wftest.Applied(w) {
				if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
					t.Errorf("the root was closed over a gap: %+v", e)
				}
			}
		})
	}
}

// argvOfRead is the argv of a shell observation.
func argvOfRead(d wf.ObservationDesc) []string {
	b, _ := json.Marshal(d.Args["argv"])
	var argv []string
	_ = json.Unmarshal(b, &argv)
	return argv
}

// gapStatus is the real report-status line over a clean run.md beside the
// ledgers in dir.
func gapStatus(t *testing.T, dir string) string {
	t.Helper()
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, RunMDPath), clean, 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "../../skills/super-auto/scripts/report-status", filepath.Join(dir, RunMDPath), "--tip", "3f9c2e1").Output()
	if err != nil {
		t.Fatalf("report-status: %v", err)
	}
	return firstLine(string(out))
}

// stepBackToRedesign is a step-back that calls a redesign.
func stepBackToRedesign() StepBackResult {
	return StepBackResult{Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "one decision", Target: "the target design", Pattern: "r1 [Blocking] § Rollback", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "§ Rollback", To: "a journaled rollback", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "change the owner"}}
}

// A redesign cycle entered by a design that already proceeded past a gap
// neither clears nor overwrites the gap's entry, whichever terminal the cycle
// ends at, and the design it returns to (the ledger after an applied
// amend, the local fix after an aborted or thrashed one, the stop after an
// unfiled one) never ends ready: the promotion review's gap is still in the
// ledger the real script wrote, the real report-status reads not ready, and
// a super-auto run over a design that ended ready ends partial.
func TestRedesignAfterAGapKeepsItAndEndsNotReady(t *testing.T) {
	t.Parallel()
	needBash(t)
	type Started struct{} // the redesign designer's marker name
	const want = "PromoReview could not act"
	judge := wftest.SubmitAt("GraphJudge", graphProposal{})
	reRoast := roastRound(Converged, 0, "/records/demo-roast-design-3.md")
	for _, tc := range []struct {
		name            string
		plan            BeadPlan
		noHead          bool
		steps           func(f Finding) []wftest.Step
		cycle, terminal string
		gaps            int
	}{
		// The cycle records a gap of its own in the same ledger, after the
		// design's: an amendment whose parent no step can resolve.
		{"applied, the cycle adding its own gap", BeadPlan{Items: []WorkItem{{Title: "t1", Parent: "missing"}}}, false, func(Finding) []wftest.Step {
			return []wftest.Step{amendDraft(AmendWritten, amendLastGood),
				wftest.SubmitAt("BeadsFiledRepair", identityRepairOut{Parents: []identityParent{}, DropSupersedes: []string{}, Summary: "could not find the bead"}),
				roastRound(Converged, 0, "/records/demo-roast-design-2.md"), judge}
		}, "RedesignApplied", "DesignReady", 2},
		{"aborted", BeadPlan{}, false, func(f Finding) []wftest.Step {
			return []wftest.Step{wftest.Fail[Started, AmendDraft](nil, wf.FailBlocked, "the designer cannot read the spec"),
				proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}), reRoast, judge}
		}, "RedesignAborted", "DesignReady", 1},
		{"thrash", BeadPlan{}, false, func(f Finding) []wftest.Step {
			return []wftest.Step{amendDraft(LastGoodBreach, amendLastGood),
				proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}), reRoast, judge}
		}, "RedesignThrash", "DesignReady", 1},
		// Git is unreachable after the specs commit: the design stops.
		{"unfiled", BeadPlan{}, true, func(Finding) []wftest.Step {
			return []wftest.Step{amendDraft(AmendWritten, amendLastGood), wftest.Resume()}
		}, "RedesignUnfiled", "DesignStopped", 1},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := roastIn("§ Rollback", "the rollback path is undefined", "Blocking")
			l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
			// The finding is closed by the commit that acts on it: the
			// amend's specs commit or the local fix's.
			w, _ := designLedgerWorldWith(t, &l, func(*Ledger) {}, func(e wf.ExternalEffect) {
				if key := fmt.Sprint(e.Key); e.Adapter == "git" && e.Op == "commit" && (strings.HasPrefix(key, "redesign/") || strings.HasPrefix(key, "design-fix-specs/")) {
					ap, _ := Apply(mustEntry(t, l, f.ID), "b", "s")
					l = l.Update(ap)
				}
			}, bd.Issue{ID: "l1"})
			// The cycle's own reads (the amend record's checksum among them).
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if argv := argvOfRead(d); d.Adapter == "shell" && len(argv) > 3 && argv[3] == "amend-record-sum" {
						return redesignLedgerReads(d)
					}
					return next(d)
				}
			})
			root := realStepBackRoot(t)
			wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), planOut(t, tc.plan))
			wftest.Set(w, bd.Show("e1"), bd.Issue{ID: "e1", Type: "epic"})
			wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "b1", Title: "t1", Parent: "e1"}})
			wftest.Set(w, git.RevParse("/wt", amendLastGood), "head-before")
			if tc.noHead {
				wftest.Unavailable(w, git.Head("/wt"))
			} else {
				wftest.Set(w, git.Head("/wt"), "head-after")
			}
			steps := append(append(designThroughCoverage()[:2], failAt("PromoReview", wf.FailBlocked, "the tree dump is gone")), designThroughCoverage()[3:]...)
			steps = append(steps, roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"), wftest.SubmitAt("Step1", stepBackToRedesign()))
			tr := runDesignAt(t, root, Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, append(steps, tc.steps(f)...)...)
			if tr.Terminal() != tc.terminal || !routeHas(tr, "super-design/redesign-cycle/"+tc.cycle) {
				t.Fatalf("terminal %q, want %s through the cycle's %s: %v", tr.Terminal(), tc.terminal, tc.cycle, tr.Route())
			}
			if tc.cycle == "RedesignApplied" {
				assertRouteOrder(t, tr.Route(), "super-design/AmendRounds", "super-design/LedgerCheck", "super-design/GraphPass")
				if visitsOf(tr, "DesignRoast") != 1 {
					t.Errorf("applied amendment dispatched another broad design roast: %v", tr.Route())
				}
			}
			if entries := gateLedgerEntries(w); len(entries) != tc.gaps || !strings.Contains(entries[0], "- [gap] "+want) {
				t.Fatalf("gate ledger entries %q, want %d with the promotion review's gap first", entries, tc.gaps)
			}
			dir := t.TempDir()
			listing := writtenLedgers(t, w, dir)
			if gaps := designGaps(listing); len(gaps) != tc.gaps || !strings.Contains(gaps[0], want) {
				t.Fatalf("the written ledgers hold gaps %q, want %d with the promotion review's first:\n%s", gaps, tc.gaps, listing)
			}
			if status := gapStatus(t, dir); !strings.HasPrefix(status, "status: not ready") || !strings.Contains(status, "task-tree gaps") {
				t.Errorf("report-status printed %q, want not ready for the task-tree gaps", status)
			}
			if tc.terminal != "DesignReady" {
				if got := runEndedOutcome(t, tr); got == wf.Success || got == "" {
					t.Errorf("run_ended outcome = %q, want a stop", got)
				}
				return
			}
			endsNotReady(t, w, nil, want)
		})
	}
}

type (
	twoCycleBind struct{}
	twoCycleOne  struct{}
	twoCycleTwo  struct{}
	twoCycleEnd  struct{}
)

// Two redesign cycles of one run each record a gap at the same step. Every
// cycle numbers its entries from 1 and writes the root's ledger, and the
// ledger script takes an entry whose heading is already written as written:
// the heading names the cycle, so the second cycle's gap is not dropped as
// the first one's. (It was: both headings read "Graph gate at BeadsFiled
// (1)", and the ledger kept only the first cycle's line.)
func TestRedesignCyclesEachKeepTheirGap(t *testing.T) {
	t.Parallel()
	needBash(t)
	d := wf.New("two-cycle-harness")
	opts := wf.Options[Options](d)
	bind := wf.NewCompute[twoCycleBind, finishBound](d, func(wf.Ctx) (finishBound, error) { return finishBound{Workdir: "/wt"}, nil })
	in := func(cycle int) func(c wf.Ctx) RedesignInput {
		return func(c wf.Ctx) RedesignInput {
			return RedesignInput{Loop: LoopDesign, Cycle: cycle, Round: 2, EpicID: "e1", IntegrationWorktree: "/wt", Options: wf.OptionsOf(c, opts)}
		}
	}
	one := wf.NewSub[twoCycleOne](d, buildRedesign(fakeRoast()), in(1))
	two := wf.NewSub[twoCycleTwo](d, buildRedesign(fakeRoast()), in(2))
	end := wf.NewTerminal[twoCycleEnd](d, wf.Success)
	stop := wf.NewTerminal[RedesignUnfiled](d, wf.Stalled)
	one.Exits(wf.OnExit[RedesignApplied](one.To(two, "applied")), wf.OnExit[RedesignAborted](one.To(stop, "aborted")), wf.OnExit[RedesignThrash](one.To(stop, "thrash")), wf.OnExit[RedesignUnfiled](one.To(stop, "unfiled")))
	two.Exits(wf.OnExit[RedesignApplied](two.To(end, "applied")), wf.OnExit[RedesignAborted](two.To(stop, "aborted")), wf.OnExit[RedesignThrash](two.To(stop, "thrash")), wf.OnExit[RedesignUnfiled](two.To(stop, "unfiled")))
	toOne := bind.To(one, "worktree bound")
	bind.Route(func(finishBound, wf.Ctx) wf.Edge[twoCycleBind] { return toOne }, toOne)

	w := redesignWorld()
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{})
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-2"), []bd.Issue{{ID: "c1", Title: "t1", Parent: "e1"}})
	root := skillsRootFor(t)
	parents := map[int]string{1: "missing-one", 2: "missing-two"}
	var steps []wftest.Step
	for cycle := 1; cycle <= 2; cycle++ {
		wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", fmt.Sprintf("/records/amend-design-%d.json", cycle)).In("/wt")),
			planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1", Parent: parents[cycle]}}}))
		steps = append(steps, wftest.SubmitAt("Started", AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: cycle}}),
			wftest.SubmitAt("BeadsFiledRepair", identityRepairOut{Parents: []identityParent{}, DropSupersedes: []string{}, Summary: "could not find the bead"}), roastRound(Converged, 0, "r.md"))
	}
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
	tr := wftest.New(d, wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if tr.Terminal() != "twoCycleEnd" {
		t.Fatalf("terminal %q, want both cycles applied: %v", tr.Terminal(), tr.Route())
	}
	dir := t.TempDir()
	listing := writtenLedgers(t, w, dir)
	gaps := designGaps(listing)
	if len(gaps) != 2 || !strings.Contains(gaps[0], parents[1]) || !strings.Contains(gaps[1], parents[2]) {
		t.Fatalf("the written ledger holds gaps %q, want one for each cycle (%s, then %s):\n%s", gaps, parents[1], parents[2], listing)
	}
	if status := gapStatus(t, dir); !strings.HasPrefix(status, "status: not ready") || !strings.Contains(status, "2 task-tree gaps") {
		t.Errorf("report-status printed %q, want not ready counting both gaps", status)
	}
}

type cycleEndRun struct{}

// cycleEnding is a redesign cycle that ends at the terminal its agent names:
// each of the four, where fakeRedesign has two.
func cycleEnding() wf.Child[RedesignInput, RedesignResult] {
	d := wf.New("redesign-cycle")
	run := wf.NewAgent[cycleEndRun, RedesignResult](d)
	applied := wf.NewTerminal[RedesignApplied](d, wf.Success)
	aborted := wf.NewTerminal[RedesignAborted](d, wf.Stopped)
	thrash := wf.NewTerminal[RedesignThrash](d, wf.Stopped)
	unfiled := wf.NewTerminal[RedesignUnfiled](d, wf.Stalled)
	run.Spec(wf.PromptText("fake redesign"), wf.Retry[cycleEndRun](wf.Const(1), run.To(aborted, "dead")))
	run.RouteCases(wf.Cases[cycleEndRun, RedesignResult](func(o RedesignResult) RedesignOutcome { return o.Outcome }, redesignOutcomes(d),
		wf.On(Applied, run.To(applied, "applied")), wf.On(Aborted, run.To(aborted, "aborted")),
		wf.On(Thrash, run.To(thrash, "thrash")), wf.On(Unfiled, run.To(unfiled, "unfiled")), wf.On(ScopeUnfiled, run.To(unfiled, "scope unfiled"))))
	out := func(c wf.Ctx) RedesignResult { return wf.OutputOf(c, run) }
	wf.Yield(applied, out)
	wf.Yield(aborted, out)
	wf.Yield(thrash, out)
	wf.Yield(unfiled, out)
	return wf.Typed[RedesignInput, RedesignResult](d)
}

// A super-auto run whose design proceeded past a gap and whose code loop
// then takes a redesign ends partial at Done whichever terminal the cycle
// ends at: readiness and the report read the ledgers the design left, with
// the real status line over them.
func TestCodeLoopRedesignOverADesignGapEndsPartial(t *testing.T) {
	t.Parallel()
	needBash(t)
	const want = "PromoReview could not act"
	dir := t.TempDir()
	listing := gapLedgers(t, dir)
	status := gapStatus(t, dir)
	if !strings.HasPrefix(status, "status: not ready") {
		t.Fatalf("report-status printed %q over the gap", status)
	}
	finding := roastFinding("Blocking", "a.go:1")
	redesign := wftest.SubmitAt("StepBackAgent", StepBackResult{
		Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "s", Target: "the target design", Pattern: "p", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "c", To: "t", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "x"}})
	firstRound := wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: topReport1},
		Disposition: FindingDisposition{Confirmed: []ReportFinding{finding}}})
	for _, tc := range []struct {
		outcome  RedesignOutcome
		terminal string
		// again: the loop goes on to another code run and roast round.
		scope, again bool
	}{{Applied, "RedesignApplied", false, true}, {Aborted, "RedesignAborted", true, true}, {Thrash, "RedesignThrash", false, false}, {Unfiled, "RedesignUnfiled", false, false}} {
		t.Run(string(tc.outcome), func(t *testing.T) {
			r := newTopRun(t)
			r.verdictClean(topReport2)
			r.fixRound([]ReportFinding{finding}, ScopeFilterResult{}, "", bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if argv := argvOfRead(d); d.Adapter == "shell" && len(argv) > 3 && argv[3] == "promo-ledgers" {
						v, _ := json.Marshal(shell.Result{Stdout: listing})
						return v, true
					}
					return next(d)
				}
			})
			wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1", "--predecessor", "").In(topWT)),
				shell.Result{Stdout: status + "\n"})
			steps := []wftest.Step{designDone(), codeDrained(), firstRound, redesign, wftest.SubmitAt("cycleEndRun", RedesignResult{Outcome: tc.outcome})}
			if tc.scope {
				steps = append(steps, r.scopeStep())
			}
			if tc.again {
				steps = append(steps, wftest.SubmitAt("fakeCodeRun", drainedCodeResult()), roastRound(Converged, 0, topReport2))
			}
			def := buildDefinition(fakeDesign(), fakeCode(), fakeRoast(), cycleEnding(), Finish())
			tr := wftest.New(def, wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t)).
				Run(append(steps, reportSteps()...)...)
			if tr.Terminal() != "Done" || !routeHas(tr, "redesign-cycle/"+tc.terminal) {
				t.Fatalf("terminal %q, want Done through the cycle's %s: %v", tr.Terminal(), tc.terminal, tr.Route())
			}
			if got := runEndedOutcome(t, tr); got != wf.Partial {
				t.Errorf("run_ended outcome = %s, want partial", got)
			}
			report := appliedReport(t, r.world)
			for _, s := range []string{status, "\noutcome: partial", "Not ready.", want} {
				if !strings.Contains(report, s) {
					t.Errorf("report.md lacks %q:\n%s", s, report)
				}
			}
			for _, s := range []string{"Ready to land", "No work was dropped"} {
				if strings.Contains(report, s) {
					t.Errorf("report.md says %q:\n%s", s, report)
				}
			}
		})
	}
}
