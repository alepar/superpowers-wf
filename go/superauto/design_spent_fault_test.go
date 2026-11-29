package superauto

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The engine words a write of a step's own edge that did not land in three
// ways: a failed effect ("edge effect <adapter>.<op> failed: ...",
// wf/engine.go edgeFailed); an effect whose intent was journaled and whose
// outcome stayed uncertain ("effect <seq> (<adapter>.<op>): ...",
// wf/engine_effects.go checkThenApply), which OnFailureAs(Uncertain, Blocked)
// routes to the step's Blocked route (sw-478p); and an uncertain effect settled
// by hand as not applied ("effect <seq> settled as not applied", settle), at a
// state with no Uncertain route. All are the environment's: the Spent state
// stops and records nothing.

// uncertainWriteRun runs a design to the step whose edge writes (adapter, op,
// key), kills the engine after that write's intent and resumes with the
// write's outcome unknown: the effect is uncertain, and the step's Blocked
// route takes it.
func uncertainWriteRun(t *testing.T, w *wftest.World, o map[string]string, adapter, op string, key wf.Key, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	wftest.EffectUnknown(w, adapter, op, key)
	return runDesignWithParams(t, "", Options{Autonomous: true}, w, o, append(steps, wftest.CrashAfterIntent(adapter, op), wftest.Resume())...)
}

// uncertainReasons is the reasons of every Uncertain refusal tr journaled.
func uncertainReasons(t *testing.T, tr *wftest.Trace) []string {
	t.Helper()
	var reasons []string
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalRefused || r.Class != wf.Uncertain {
			continue
		}
		var d wf.RefusedData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		reasons = append(reasons, strings.Join(d.Reasons, "; "))
	}
	return reasons
}

// notAppliedReasons is the reasons of every not-applied settlement tr
// journaled.
func notAppliedReasons(t *testing.T, tr *wftest.Trace) (seqs []int64, reasons []string) {
	t.Helper()
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalEffectSettled {
			continue
		}
		var d wf.EffectSettledData
		if err := json.Unmarshal(r.Data, &d); err != nil {
			t.Fatal(err)
		}
		if !d.Applied && d.Refused != nil {
			seqs = append(seqs, d.Intent)
			reasons = append(reasons, strings.Join(d.Refused.Reasons, "; "))
		}
	}
	return seqs, reasons
}

// A write of a step's own edge whose outcome is uncertain stops the design at
// the step's Spent state as the environment's, with no manual verification
// (sw-478p): no gap is recorded for a write that may not have happened, and
// the design does not go on.
func TestUncertainWriteAtASpentStepStillStops(t *testing.T) {
	t.Parallel()
	standard := map[string]string{DepthParam: DepthStandard}
	for _, tc := range []struct {
		name, last string
		run        func(t *testing.T) (*wftest.Trace, *wftest.World)
	}{
		{"the canonical coverage render", "CoverageCanonSpent", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w := designWorld(bd.Issue{ID: "l1"})
			return uncertainWriteRun(t, w, nil, "shell", "run", wf.KeyOf("coverage-file", "canon", "1"), designThroughCoverage()[:4]...), w
		}},
		{"the fix plan file", "FixProposeSpent", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w, _, f, _ := crossCheckWorld(t)
			steps := append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID, crossCheckOther.ID))
			return uncertainWriteRun(t, w, nil, "shell", "run", wf.KeyOf("fix-plan", "demo", "1"), steps...), w
		}},
		{"the fix's specs commit", "FixSpent", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w, _, f, _ := crossCheckWorld(t)
			steps := append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal()), proposeStep(f.ID, crossCheckOther.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}))
			return uncertainWriteRun(t, w, nil, "git", "commit", wf.KeyOf("design-fix-specs", "demo", "1"), steps...), w
		}},
		{"the conflict step-back file", "ConflictStepBackBlocked", func(t *testing.T) (*wftest.Trace, *wftest.World) {
			w, _, f, h := crossCheckWorld(t)
			steps := append(append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal())), conflictSteps(f, h)...)
			return uncertainWriteRun(t, w, standard, "shell", "run", wf.KeyOf("conflict-step-back-file", "demo", "1"), append(steps, wftest.SubmitAt("ConflictStepBack", stepBackLocal()))...), w
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tr, w := tc.run(t)
			if reasons := uncertainReasons(t, tr); len(reasons) != 1 {
				t.Fatalf("%d uncertain refusals journaled, want the one of the cut write: %v", len(reasons), tr.Route())
			}
			route := tr.Route()
			stop := slices.Index(route, "super-design/DesignStopped")
			if tr.Terminal() != "DesignStopped" || stop < 1 || route[stop-1] != "super-design/"+tc.last {
				t.Errorf("terminal %q, want the write that did not land to stop the design from %s: %v", tr.Terminal(), tc.last, route[max(0, len(route)-6):])
			}
			if entries := gateLedgerEntries(w); len(entries) != 0 {
				t.Errorf("a write that did not happen was recorded as a gap: %q", entries)
			}
		})
	}
}

// The matcher that keeps a write fault a stop (effectFault) reads the
// engine's wording of the Blocked cause, there being no typed origin yet.
// Both wordings are produced here by the engine itself, on a real design
// run, and held to the exact shape the matcher depends on: an engine that
// rewords either fails this test, not silently turns write faults back into
// gaps.
func TestEngineWordingOfAWriteFaultIsPinned(t *testing.T) {
	t.Parallel()
	t.Run("a failed effect", func(t *testing.T) {
		w := designWorld(bd.Issue{ID: "l1"})
		wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
			if strings.HasPrefix(fmt.Sprint(e.Key), "coverage-file/review-1/") {
				return "write failed: read-only file system"
			}
			return ""
		})
		tr := runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()[:7]...)
		var reasons []string
		for _, r := range tr.Journal() {
			if r.Kind == wf.JournalRefused && strings.HasSuffix(r.State, "CoverageUnion") {
				var d wf.RefusedData
				if err := json.Unmarshal(r.Data, &d); err != nil {
					t.Fatal(err)
				}
				reasons = append(reasons, strings.Join(d.Reasons, "; "))
			}
		}
		const want = "edge effect shell.run failed: write failed: read-only file system"
		if len(reasons) != 1 || reasons[0] != want {
			t.Fatalf("the engine worded the failed write %q, want %q", reasons, want)
		}
		if !isEffectFault(reasons[0]) {
			t.Errorf("effectFault does not take %q as a write fault", reasons[0])
		}
	})
	t.Run("an uncertain effect", func(t *testing.T) {
		w := designWorld(bd.Issue{ID: "l1"})
		tr := uncertainWriteRun(t, w, nil, "shell", "run", wf.KeyOf("coverage-file", "canon", "1"), designThroughCoverage()[:4]...)
		reasons := uncertainReasons(t, tr)
		want := regexp.MustCompile(`^effect [0-9]+ \(shell\.run\): it has an intent with no result, and its check answered unknown$`)
		if len(reasons) != 1 || !want.MatchString(reasons[0]) {
			t.Fatalf("the engine worded the uncertain effect %q, want %s", reasons, want)
		}
		if !isEffectFault(reasons[0]) {
			t.Errorf("effectFault does not take %q as a write fault", reasons[0])
		}
	})
	t.Run("an effect settled as not applied", func(t *testing.T) {
		// Settling by hand happens only at a state with no Uncertain route: a
		// definition of its own that does not opt into OnFailureAs.
		type (
			pinWrite   struct{}
			pinBlocked struct{}
			pinDone    struct{}
		)
		d := wf.New("pin-settled")
		write := wf.NewCompute[pinWrite](d, func(wf.Ctx) (int, error) { return 0, nil })
		blocked := wf.NewTerminal[pinBlocked](d, wf.Stopped)
		done := wf.NewTerminal[pinDone](d, wf.Success)
		key := wf.KeyOf("pin-file", "1")
		write.Then(write.To(done, "written").With(shell.Effect(key, shell.RunWith("true"))))
		write.Retry(wf.Attempts(1, write.To(blocked, "gave up")).OnClass(wf.Blocked, write.To(blocked, "write blocked")))
		w := wftest.NewWorld()
		wftest.EffectUnknown(w, "shell", "run", key)
		tr := wftest.New(d, wftest.WithWorld(w), wftest.WithTB(t)).Run(wftest.CrashAfterIntent("shell", "run"), wftest.Resume(), wftest.Settle(false))
		seqs, reasons := notAppliedReasons(t, tr)
		if len(reasons) != 1 || reasons[0] != fmt.Sprintf("effect %d settled as not applied", seqs[0]) || !regexp.MustCompile(`^effect [0-9]+ settled as not applied$`).MatchString(reasons[0]) {
			t.Fatalf("the engine worded the not-applied settlement %q (intents %v), want \"effect <seq> settled as not applied\"", reasons, seqs)
		}
		if !isEffectFault(reasons[0]) {
			t.Errorf("effectFault does not take %q as a write fault", reasons[0])
		}
	})
	// An agent's own blocked report is never a write fault, also when it
	// talks about effects.
	for _, own := range []string{"the tree dump is gone", "the effect of the fix is unclear", "side effect 3 settled as not applied by the reviewer", "an edge effect failed earlier"} {
		if isEffectFault(own) {
			t.Errorf("effectFault takes the agent's report %q as a write fault", own)
		}
	}
}

func TestFixSpentBindsSpecCommitPath(t *testing.T) {
	t.Parallel()
	w, _, f, _ := crossCheckWorld(t)
	steps := append(fixLoopSteps(), wftest.SubmitAt("Step1", stepBackLocal()),
		proposeStep(f.ID, crossCheckOther.ID), crossCheckClean(), failAt("Fix", wf.FailBlocked, "could not hand back"))
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if !slices.Contains(tr.Route(), "super-design/FixSpent") {
		t.Fatalf("run did not take FixSpent: %v", tr.Route())
	}
	e := oneBindingEffect(t, w, "design-fix-specs/demo/1")
	paths, err := json.Marshal(e.Args["paths"])
	if err != nil || string(paths) != `["docs/superpowers/specs/demo"]` {
		t.Fatalf("resolved specs commit paths %s, err %v", paths, err)
	}
}
