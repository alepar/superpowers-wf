package superauto

import (
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The ledger configuration smoke: one scripted happy-path driver run per entry
// the findings ledger must serve (super-auto, standalone super-code, standalone
// super-design), each with no findings.json and with a settled one. A ledger
// holding only an applied entry is no open finding, so no run may change its
// terminal because of it. The runs read no ambient harness env: isolate pins
// the process to the Claude marker TestMain installs, as every driver test does.

// settledLedger is a findings.json holding one applied entry and nothing open.
func settledLedger(t *testing.T) string {
	t.Helper()
	f := RoastFindingInput("a.go:1", "settled claim", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	e, err := Apply(mustEntry(t, l, f.ID), "spw-1", "abc123")
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(e)
	if open := l.OpenSet(OwnerAll); len(open) != 0 {
		t.Fatalf("the seeded ledger holds open entries: %+v", open)
	}
	return l.Render()
}

// seedLedger scripts findings.json as the ledger observation reads it in
// workdir: absent (empty output, the missing-file rule) or the settled ledger.
func seedLedger(t *testing.T, w *wftest.World, workdir string, settled bool) {
	t.Helper()
	res := shell.Result{}
	if settled {
		res.Stdout = settledLedger(t)
	}
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "findings", "/records/"+FindingsPath).In(workdir)), res)
}

func TestLedgerSmokeConfigurations(t *testing.T) {
	for _, settled := range []bool{false, true} {
		name := "ledger-absent"
		if settled {
			name = "ledger-settled"
		}
		t.Run("superauto/"+name, func(t *testing.T) {
			isolate(t)
			r := newTopRun(t)
			seedLedger(t, r.world, topWT, settled)
			r.verdictClean(topReport1)
			steps := append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}, reportSteps()...)
			tr := r.run(t, Options{Autonomous: true}, steps...)
			if tr.Terminal() != "Done" {
				t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
			}
		})
		t.Run("supercode/"+name, func(t *testing.T) {
			result := scResult(cleanReview(), scReportTip)
			r := newSuperCodeReportWorld(t, result)
			seedLedger(t, r.world, scReportWT, settled)
			tr := r.run(t, Options{Autonomous: true}, result,
				wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}), wftest.AnswerAt("finish/Menu", "coordinator"))
			if tr.Terminal() != "Drained" {
				t.Fatalf("terminal %q, want Drained; route %v", tr.Terminal(), tr.Route())
			}
		})
		t.Run("superdesign/"+name, func(t *testing.T) {
			isolate(t)
			d := wf.New("capture-design")
			s := wf.NewTerminal[DesignReady](d, wf.Success)
			wf.Yield(s, func(wf.Ctx) DesignResult { return DesignResult{Outcome: DesignReadyOutcome, EpicID: "E1"} })
			child := wf.Typed[DesignInput, DesignResult](d)
			w := newGateWorld()
			wftest.Exit(w, 0, "bash", "-c", runMDCreateScript)
			wftest.Set(w, bd.Ready(""), []bd.Issue{})
			wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
			seedLedger(t, w, ".", settled)
			tr := wftest.New(buildSuperDesign(child), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(entryParamsFor(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(wftest.Resume())
			if tr.Terminal() != "Ready" {
				t.Fatalf("terminal %q, want Ready; route %v", tr.Terminal(), tr.Route())
			}
		})
	}
}

// The settled ledger really is what a reader would parse: one applied entry.
func TestLedgerSmokeSeedParses(t *testing.T) {
	l, err := Parse(settledLedger(t))
	if err != nil || len(l.Entries) != 1 || l.Entries[0].Status != StatusApplied {
		t.Fatalf("seed = %+v, %v; want one applied entry", l, err)
	}
}
