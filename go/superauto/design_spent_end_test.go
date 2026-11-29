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
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The entries the Spent states write are followed to the end of the run:
// the design finishes, the real promotion-ledger script writes each applied
// entry, and the real report-status, Go readiness and a super-auto run over
// those ledgers must all read not ready and name the gap.

// writtenLedgers runs the real ledger script for every gate entry applied in
// w into dir, and returns the real listing the reports read.
func writtenLedgers(t *testing.T, w *wftest.World, dir string) string {
	t.Helper()
	for _, e := range appliedKeys(w, "gate-ledger/") {
		argv := argvOf(e)
		n := len(argv)
		if out, err := exec.Command("bash", "-c", promoLedgerScript, "promo-ledger", filepath.Join(dir, filepath.Base(argv[n-3])), argv[n-2], argv[n-1]).CombinedOutput(); err != nil {
			t.Fatalf("ledger script: %v %s", err, out)
		}
	}
	out, err := exec.Command("bash", "-c", promoLedgersScript, "promo-ledgers", dir+"/").Output()
	if err != nil {
		t.Fatalf("ledger listing: %v", err)
	}
	return string(out)
}

// endsNotReady asserts the records the design left read not ready everywhere:
// report-status, readiness, and a super-auto run's outcome and report.md.
// findings, when set, is the findings ledger the run left.
func endsNotReady(t *testing.T, w *wftest.World, findings *Ledger, want string) {
	t.Helper()
	needBash(t)
	dir := t.TempDir()
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string]string{RunMDPath: string(clean)}
	if findings != nil {
		files[FindingsPath] = findings.Render()
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	listing := writtenLedgers(t, w, dir)
	out, err := exec.Command("bash", "../../skills/super-auto/scripts/report-status", filepath.Join(dir, RunMDPath), "--tip", "3f9c2e1").Output()
	if err != nil {
		t.Fatalf("report-status: %v", err)
	}
	status := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if !strings.HasPrefix(status, "status: not ready") {
		t.Fatalf("report-status printed %q over ledgers:\n%s\nwant not ready", status, listing)
	}
	src := ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, Gaps: listing}
	if ready := ComputeReadiness(src); findings == nil && (ready.Ready || !slices.ContainsFunc(ready.ReadyReasons, func(r string) bool { return strings.Contains(r, want) })) {
		t.Fatalf("readiness %v %q, want not ready naming %q", ready.Ready, ready.ReadyReasons, want)
	}
	r := newTopRun(t)
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if b, _ := json.Marshal(d.Args); strings.Contains(string(b), `"promo-ledgers"`) {
				v, _ := json.Marshal(shell.Result{Stdout: listing})
				return v, true
			}
			return next(d)
		}
	})
	if findings != nil {
		wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "findings", "/records/"+FindingsPath)), shell.Result{Stdout: findings.Render()})
	}
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1", "--predecessor", "").In(topWT)),
		shell.Result{Stdout: status + "\n"})
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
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
}

// degradedReportWorld is a design world whose roast report result reads
// degraded and whose findings ledger is l.
func degradedReportWorld(t *testing.T, l *Ledger) *wftest.World {
	w, _ := designLedgerWorld(t, l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	b, _ := json.Marshal(roastResult("Should-fix", []string{RoastDegradedQualifier}))
	degraded, _ := json.Marshal(shell.Result{Stdout: string(b)})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), ".report.json") {
				return degraded, true
			}
			return next(d)
		}
	})
	return w
}

// setAsideWorld is a design world whose cursor selects e1.1 until the run
// excludes it.
func setAsideWorld() *wftest.World {
	w := designWorld(bd.Issue{ID: "e1.1", Parent: "e1", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}}, bd.Issue{ID: "l1"})
	selected := true
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"local-cursor"`) {
			out := "next: none · depth: 1 · count: 0 · tripwire: none\n"
			if selected {
				out = "next: e1.1 · depth: 1 · count: 1 · tripwire: none\n" + `[{"id":"e1.1","description":"child goal"}]`
			}
			b, _ := json.Marshal(shell.Result{Stdout: out})
			return b, true
		}
		return designScriptReads(d)
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "cursor-exclude/") {
			selected = false
		}
	})
	return w
}

// Each family of Spent route, run to the end of the design, ends not ready
// with its gap named: never ready, never "no work was dropped".
func TestSpentRoutesEndNotReady(t *testing.T) {
	t.Parallel()
	type LocalBrainstorm struct{}
	type LocalPromoReview struct{}
	judge := wftest.SubmitAt("GraphJudge", graphProposal{})
	skip := Options{Autonomous: true, SkipPlanRoast: true}
	blocked := func(state string) wftest.Step { return failAt(state, wf.FailBlocked, "its input is gone") }
	for _, tc := range []struct {
		name, want string
		run        func(t *testing.T) (*wftest.Trace, *wftest.World, string)
	}{
		{"promotion review", "PromoReview could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			w := designWorld(bd.Issue{ID: "l1"})
			steps := append(append(designThroughCoverage()[:2], blocked("PromoReview")), designThroughCoverage()[3:]...)
			return runDesign(t, skip, w, append(steps, judge)...), w, "DesignReady"
		}},
		{"coverage seat", "CoverageCanon could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			w := designWorld(bd.Issue{ID: "l1"})
			return runDesign(t, skip, w, append(designThroughCoverage()[:3], blocked("CoverageCanon"), blocked("CoverageCanon"), judge)...), w, "DesignReady"
		}},
		{"coverage script", "the coverage round's scripts could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			root := skillsRootFor(t)
			w := designWorld(bd.Issue{ID: "l1"})
			wftest.Exit(w, 2, "bash", root+"/super-design/scripts/coverage-inputs")
			return runDesignAt(t, root, skip, w, nil, append(designThroughCoverage()[:3], judge)...), w, "DesignReady"
		}},
		{"coverage disposition", "CoverageDisposition could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			w := designWorld(bd.Issue{ID: "l1"})
			steps := designThroughCoverage()
			steps[7] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "task", Evidence: "no goal", Proposal: "delete"}}})
			return runDesign(t, skip, w, append(steps, blocked("CoverageDisposition"), judge)...), w, "DesignReady"
		}},
		{"degraded roast keys", "StepKeys could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			l := NewLedger()
			w := degradedReportWorld(t, &l)
			tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage(), roastRound(Degraded, 0, "/records/demo-roast-design-1.md"), judge)...)
			// Nothing a degraded round leaves says the design converged, and
			// the round is the only one: no later round was run as if after
			// a clean one.
			for _, e := range wftest.Applied(w) {
				if b, _ := json.Marshal(e.Args); strings.Contains(string(b), "converged") {
					t.Errorf("a degraded round applied %s %v, which reads converged", e.Key, e.Args)
				}
			}
			if visitsOf(tr, "DesignRoast") != 1 || visitsOf(tr, "Step1") != 0 {
				t.Errorf("route %v, want one roast round and no Step 1", tr.Route())
			}
			return tr, w, "DesignReady"
		}},
		{"local level set aside", "Descend could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			w := setAsideWorld()
			crashed := wftest.Fail[LocalBrainstorm, brainstormOut](nil, wf.FailTransient, "crashed")
			steps := append(append(designThroughCoverage()[:3], crashed, crashed), designThroughCoverage()[3:]...)
			return runDesign(t, skip, w, append(steps, judge)...), w, "DesignReady"
		}},
		{"local promotion review", "LocalPromoReview could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			w := localPromotionWorld()
			return runLocalDesign(t, w, append(localDesignSteps()[:2], wftest.Fail[LocalPromoReview, promoOut](nil, wf.FailBlocked, "the tree dump is gone"))...), w, "LocalDesignComplete"
		}},
		{"fix spent, no round left", "FixPropose could not act", func(t *testing.T) (*wftest.Trace, *wftest.World, string) {
			w, _, _, _ := crossCheckWorld(t)
			steps := append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal()), blocked("FixPropose"), roastRound(Capped, 1, "/records/demo-roast-design-2.md"), judge)
			return runDesign(t, Options{Autonomous: true}, w, steps...), w, "DesignReady"
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, w, terminal := tc.run(t)
			if tr.Terminal() != terminal {
				t.Fatalf("terminal %q, want the design run to its end at %s: %v", tr.Terminal(), terminal, tr.Route())
			}
			endsNotReady(t, w, nil, tc.want)
		})
	}
}

// A spent step-back or fix round never ends ready, whatever the rounds after
// it do: its entry is a gap from the start, not an open entry waiting on a
// later round. (It was open while a round was left; a run whose later round
// healed nothing then ended with report.md's verdict reading ready, because
// nothing reads an open entry and the verdict does not read a parked design
// finding.)
func TestSpentStepBackAndFixRoundsNeverEndReady(t *testing.T) {
	t.Parallel()
	judge := wftest.SubmitAt("GraphJudge", graphProposal{})
	blocked := func(state string) wftest.Step { return failAt(state, wf.FailBlocked, "its input is gone") }
	statuses := func(w *wftest.World) string {
		var s []string
		for _, e := range gateLedgerEntries(w) {
			s = append(s, strings.Fields(strings.SplitN(e, "\n", 3)[1])[1])
		}
		return strings.Join(s, " ")
	}
	t.Run("step-back spent, then the fix round is spent", func(t *testing.T) {
		w, _, _, _ := crossCheckWorld(t)
		steps := append(fixLoopSteps(), blocked("Step1"), blocked("FixPropose"), roastRound(Capped, 1, "/records/demo-roast-design-2.md"), judge)
		tr := runDesign(t, Options{Autonomous: true}, w, steps...)
		if tr.Terminal() != "DesignReady" || statuses(w) != "[gap] [gap]" {
			t.Fatalf("terminal %q, entries %q, want a gap for the step-back and one for the spent fix round: %v", tr.Terminal(), statuses(w), tr.Route())
		}
		endsNotReady(t, w, nil, "FixPropose could not act")
	})
	t.Run("fix spent with a round left, then the next fix round is spent", func(t *testing.T) {
		w, _, f, _ := crossCheckWorld(t)
		round := []wftest.Step{wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID, crossCheckOther.ID), crossCheckClean(), blocked("Fix")}
		steps := append(append(fixLoopSteps(), round...), roastRound(NotConverged, 1, "/records/demo-roast-design-2.md"))
		steps = append(append(steps, round...), roastRound(Capped, 1, "/records/demo-roast-design-3.md"), judge)
		tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DesignRoundsParam: "3"}, steps...)
		if tr.Terminal() != "DesignReady" || statuses(w) != "[gap] [gap]" {
			t.Fatalf("terminal %q, entries %q, want a gap for each spent fix round: %v", tr.Terminal(), statuses(w), tr.Route())
		}
		endsNotReady(t, w, nil, "Fix could not act")
	})
	// The step-back is spent, the fix round runs and heals nothing, and the
	// roast caps: the finding is parked at the ledger exit, and the
	// step-back's gap is what the verdict reads.
	t.Run("step-back spent, then the roast caps", func(t *testing.T) {
		w, l, f, _ := crossCheckWorld(t)
		steps := append(fixLoopSteps(), blocked("Step1"), proposeStep(f.ID, crossCheckOther.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
			roastRound(Capped, 1, "/records/demo-roast-design-2.md"), judge)
		tr := runDesign(t, Options{Autonomous: true}, w, steps...)
		if e := mustEntry(t, *l, f.ID); tr.Terminal() != "DesignReady" || statuses(w) != "[gap]" || !e.Parked {
			t.Fatalf("terminal %q, entries %q, finding %+v, want the step-back's gap and the finding parked: %v", tr.Terminal(), statuses(w), e, tr.Route())
		}
		endsNotReady(t, w, nil, "Step1 could not act")
	})
}

// A genuine environment fault on the edge of a step that has a Spent state
// still stops the run: it is not recorded as a gap and passed over, also
// when it is confined to the one file or commit and the ledger could be
// written. Only an agent's refusal or exhaustion becomes a gap.
func TestEnvironmentFaultAtASpentStepStillStops(t *testing.T) {
	t.Parallel()
	// recordsGone fails every write under the records dir from the first
	// effect whose key starts with from.
	// oneWriteFails fails only the writes whose key starts with prefix: the
	// fault is confined to one file, and the design ledger stays writable.
	oneWriteFails := func(w *wftest.World, prefix string) {
		wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
			if strings.HasPrefix(fmt.Sprint(e.Key), prefix) {
				return "write failed: read-only file system"
			}
			return ""
		})
	}
	for _, tc := range []struct {
		name, last string
		run        func(t *testing.T) (*wftest.Trace, *wftest.World)
	}{
		{"one coverage render fails", "CoverageUnionSpent", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w := designWorld(bd.Issue{ID: "l1"})
			oneWriteFails(w, "coverage-file/review-1/")
			return runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()[:7]...), w
		}},
		{"the fix plan file fails", "FixProposeSpent", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w, _, f, _ := crossCheckWorld(t)
			oneWriteFails(w, "fix-plan/")
			return runDesign(t, Options{Autonomous: true}, w, append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID, crossCheckOther.ID))...), w
		}},
		{"fix specs commit, git broken", "FixSpent", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w, _, f, _ := crossCheckWorld(t)
			oneWriteFails(w, "design-fix-specs/")
			return runDesign(t, Options{Autonomous: true}, w, append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID, crossCheckOther.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))...), w
		}},
		{"the conflict step-back file fails", "ConflictStepBackBlocked", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w, _, f, h := crossCheckWorld(t)
			oneWriteFails(w, "conflict-step-back-file/")
			steps := append(append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal())), conflictSteps(f, h)...)
			return runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthStandard}, append(steps, wftest.SubmitAt("ConflictStepBack", stepBackLocal()))...), w
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, w := tc.run(t)
			route := tr.Route()
			stop := slices.Index(route, "super-design/DesignStopped")
			if tr.Terminal() != "DesignStopped" || stop < 1 || route[stop-1] != "super-design/"+tc.last {
				t.Fatalf("terminal %q, want the fault to stop the design from %s: %v", tr.Terminal(), tc.last, route)
			}
			if entries := gateLedgerEntries(w); len(entries) != 0 {
				t.Errorf("the fault was written into the writable ledger as an entry: %q", entries)
			}
			// The stop is the environment's: an edge of the state ends there
			// and says what to repair.
			ok := false
			for _, e := range designState(t, tc.last).Edges {
				ok = ok || (e.To == "DesignStopped" && strings.Contains(e.Label, "a write on its edge failed"))
			}
			if !ok {
				t.Errorf("%s has no edge to DesignStopped naming the environment: %+v", tc.last, designState(t, tc.last).Edges)
			}
		})
	}
}
