package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// One scenario per Reject family (sw-vm74): each scripts the output that makes
// the definition's own check reject it, then asserts the automatic return to
// the producer and, once the return is spent, the state's fallback.

// returnsFrom lists the automatic returns a state planned, in order.
func returnsFrom(tr *wftest.Trace, from string) []wftest.Return {
	var out []wftest.Return
	for _, r := range tr.Returns() {
		if r.Auto && strings.HasSuffix(r.From, from) {
			out = append(out, r)
		}
	}
	return out
}

func assertOneReturn(t *testing.T, tr *wftest.Trace, from, to, reason string) {
	t.Helper()
	got := returnsFrom(tr, from)
	if len(got) != 1 || !strings.HasSuffix(got[0].To, to) || got[0].Round != 1 || got[0].Of != 1 ||
		!strings.Contains(strings.Join(got[0].Reasons, "; "), reason) {
		t.Fatalf("%s returns %+v; want one automatic return to %s (round 1 of 1) naming %q; route %v", from, got, to, reason, tr.Route())
	}
}

// AmendScopeCandidate: Started's spec edit moves the accepted launch
// baseline. The candidate returns it to Started once; the same edit again
// spends the return and the cycle ends unfiled without a grade.
func TestRejectFamilyAmendBaselineReturnsThenUnfiles(t *testing.T) {
	t.Parallel()
	const original = "Update the parsing contract."
	baseline, moved := checkerBaselineSpec(original), checkerBaselineSpec("Update the parsing contract and the CLI.")
	candidate := frozenAmendCandidateOut{Digest: strings.Repeat("a", 64), Record: strings.Repeat("b", 64), Parent: amendLastGood, Base: baseline,
		Blobs: map[string][]byte{"2222222": []byte(moved)},
		Paths: []frozenAmendPath{{Path: "docs/superpowers/specs/demo/demo-design.md", Status: "M",
			OldSHA256: baselineDigest(baseline), NewSHA256: baselineDigest(moved)}}}
	rawCandidate, _ := json.Marshal(candidate)
	w := redesignWorld()
	mockScopeBaseline(t, w, amendLastGood, original, baseline)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			raw, _ := json.Marshal(d.Args["argv"])
			var argv []string
			if d.Adapter == "shell" && json.Unmarshal(raw, &argv) == nil && len(argv) > 0 && argv[0] == "cat" &&
				strings.HasSuffix(argv[len(argv)-1], "/amend-design-1-scope/current.json") {
				out, _ := json.Marshal(shell.Result{Stdout: string(rawCandidate)})
				return out, true
			}
			return next(d)
		}
	})
	draft := AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}}
	tr := redesignSimAt(t, w, planOut(t, BeadPlan{}), Options{}, skillsRootFor(t), original).
		Run(wftest.SubmitAt("Started", draft), wftest.SubmitAt("Started", draft))
	assertOneReturn(t, tr, "AmendScopeCandidate", "Started", "changes the accepted launch baseline")
	if tr.Terminal() != "RedesignUnfiled" || countRoute(tr.Route(), "redesign-cycle/AmendScopeCandidate") != 2 ||
		slices.ContainsFunc(tr.Route(), func(s string) bool { return strings.HasSuffix(s, "/AmendScopeGrade") }) {
		t.Fatalf("terminal %q; want RedesignUnfiled after two candidates and no grade; route %v", tr.Terminal(), tr.Route())
	}
}

// designRedirectRun is TestScopeOutcomeMatrixSuperautoSites's design
// hand-off redirect: the pre-code grade redirects, and the run reaches
// ScopeCorrectDesign.
func designRedirectRun(t *testing.T) (*topRun, *wf.Def) {
	t.Helper()
	r := newTopRun(t)
	repairWorld(t, r, "fail", "fail", "pass")
	goal := r.params["goal"]
	spec := checkerBaselineSpec(goal)
	mockScopeBaseline(t, r.world, "tip1", goal, spec)
	replay := &scopeReplay{identity: scopeBaselineFixtureIdentity(goal, spec), head: "tip1",
		routes:    map[string][]string{"pre-code": {"redirect"}},
		partition: map[string]*ScopeGradePartition{"pre-code": {Replaced: []string{"x"}, Replacement: "smaller", DirectCheck: "check"}}}
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if isArgvRead(d, topReviewPatchScript) {
				return marshalCheckerExample(shell.Result{Stdout: "base1\ntip1\n0\n\n0\n\n"}), true
			}
			if raw, ok := replay.read(d); ok {
				return raw, true
			}
			if raw, ok := checkerScopeObservation(d); ok {
				return raw, true
			}
			return next(d)
		}
	})
	return r, buildDefinition(fakeDesign(), fakeCode(), fakeRoast(), fakeRedesign(), Finish(), false, true)
}

var designRedirectOptions = Options{Autonomous: true, SkipCodeRoast: true}

func designRedirectSim(t *testing.T) *wftest.Sim {
	t.Helper()
	r, def := designRedirectRun(t)
	return wftest.New(def, wftest.WithOptions(designRedirectOptions),
		wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t))
}

// submissionBlindWorld is the world, except that the tracker tree cannot be
// read at one agent's own state: its submission check cannot judge a plan
// against the tree, and the writer's Prepare, which reads it, judges it.
type submissionBlindWorld struct {
	w     *wftest.World
	agent string
}

func (b submissionBlindWorld) Ops() []string { return b.w.Ops() }
func (b submissionBlindWorld) Read(ws string, d wf.ObservationDesc) (json.RawMessage, error) {
	return b.w.Read(ws, d)
}
func (b submissionBlindWorld) ReadAt(ws string, at wf.EffectContext, d wf.ObservationDesc) (json.RawMessage, error) {
	if (at.State == b.agent || strings.HasSuffix(at.State, "/"+b.agent)) && at.Purpose == "check" && gateReadArgs(d) != nil {
		return json.Marshal(shell.Result{Exit: 1, Stderr: "tree unavailable"})
	}
	return b.w.ReadAt(ws, at, d)
}
func (b submissionBlindWorld) Apply(ws string, e wf.ExternalEffect) (json.RawMessage, error) {
	return b.w.Apply(ws, e)
}
func (b submissionBlindWorld) Check(ws string, e wf.ExternalEffect) (wf.EffectStatus, error) {
	return b.w.Check(ws, e)
}

// ScopeGraphPrepare[S]: the tree-dependent checks of a writer's plan are its
// agent's submission check too, which passes a plan it cannot judge when the
// tree is unreadable at submission. Prepare reads the tree and returns the
// plan to the agent once; the same plan again spends the return and Prepare
// takes its fallback.
func TestRejectFamilyGraphPrepareReturnsThenStops(t *testing.T) {
	t.Parallel()
	r, def := designRedirectRun(t)
	h := newHarness(t, def, r.skills, submissionBlindWorld{w: r.world, agent: "ScopeCorrectDesign"})
	run, err := h.e.Run(def, r.params, designRedirectOptions)
	if err != nil {
		t.Fatal(err)
	}
	acceptAt(t, h, run, "fakeDesignRun", DesignResult{Outcome: DesignReadyOutcome, EpicID: "E1"})
	orphan := designGraphPlan{Ops: []designGraphOp{{Kind: "create-task", ID: "E1.new", Parent: "E9", Behavior: "replaces the redirected work",
		Item: &designGraphTask{Title: "Smaller work", Description: "The smaller replacement.", Size: leafSizeForTest()}}}}
	acceptAt(t, h, run, "ScopeCorrectDesign", orphan)
	again := acceptAt(t, h, run, "ScopeCorrectDesign", orphan)
	if !strings.Contains(again.Prompt, "returned by ScopeGraphPrepare[ScopeCorrectDesign] (round 1 of 1)") || !strings.Contains(again.Prompt, "is not an open epic in this tree") {
		t.Fatalf("the second correction does not carry the return:\n%s", again.Prompt)
	}
	st := h.status(run)
	if st.Phase != wf.RunEnded || st.Terminal != "StopDesign" {
		t.Fatalf("status %s %q; want ended at StopDesign after the spent return", st.Phase, st.Terminal)
	}
	for _, i := range h.next(run) {
		if i.Kind == wf.InstructionAgent {
			t.Fatalf("an agent is still open after the fallback: %s", i.State)
		}
	}
}

// ScopeCheckDesign: its validator is the corrector's submission check, run on
// the same data, so a faulty correction is refused at submission and never
// reaches the Reject; only the corrector's own hand-back passes the check.
// That hand-back is not a fault to return: it takes the fallback at once.
func TestRejectFamilyDesignCorrectionHandBackStops(t *testing.T) {
	t.Parallel()
	tr := designRedirectSim(t).Run(designDone(),
		wftest.SubmitAt("ScopeCorrectDesign", designGraphPlan{Unavailable: "the task roles cannot be preserved in a bounded delta"}))
	if got := returnsFrom(tr, "ScopeCheckDesign"); len(got) != 0 {
		t.Fatalf("the hand-back was returned to the corrector: %+v", got)
	}
	route := tr.Route()
	i := slices.IndexFunc(route, func(s string) bool { return strings.HasSuffix(s, "ScopeCheckDesign") })
	if i < 0 || countRoute(route, "ScopeCorrectDesign") != 1 || tr.Terminal() != "StopDesign" {
		t.Fatalf("terminal %q; want one correction, ScopeCheckDesign, then StopDesign; route %v", tr.Terminal(), route)
	}
}

// BeadsFiled: the filed plan names a task title that two tasks an earlier
// attempt of the cycle filed both carry, so the filing differs from its
// checked plan. BeadsFiled returns the amendment to Started once; the same
// amendment again spends the return and the cycle takes BeadsFiled's fallback.
func TestRejectFamilyFilingReturnsThenFallsBack(t *testing.T) {
	t.Parallel()
	const original = "Update the parsing contract."
	baseline := checkerBaselineSpec(original)
	candidate := frozenAmendCandidateOut{Digest: strings.Repeat("a", 64), Record: strings.Repeat("b", 64), Parent: amendLastGood, Base: baseline,
		Diff:  "diff --git a/root-design.md b/root-design.md\nindex 1111111..2222222 100644\n@@ -2 +2 @@\n-Parse one input.\n+Parse two inputs.\n",
		Blobs: map[string][]byte{"1111111": []byte("## Behavior\nParse one input.\n"), "2222222": []byte("## Behavior\nParse two inputs.\n")}}
	draft := AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}}
	// The revision after the return builds on the head the first attempt
	// published.
	revised, redraft := candidate, draft
	revised.Parent, redraft.LastGood = amendSecondLastGood, amendSecondLastGood
	// Each attempt publishes on top of its own last good head.
	heads := []string{amendLastGood, amendSecondLastGood, strings.Repeat("c", 40)}
	publishes := 0
	const title, desc = "Earlier attempt work", "Check direct result | files: parser.go | covers: F1"
	prior, _ := json.Marshal([]bd.Issue{{ID: "e1.7", Title: title, Parent: "e1", Description: desc, Status: bd.Open},
		{ID: "e1.8", Title: title, Parent: "e1", Description: desc, Status: bd.Open}})
	priorLabel := bd.ListByLabel("sp:redesign-design-1").Desc()
	w := redesignWorld()
	mockScopeBaseline(t, w, amendLastGood, original, baseline)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if d.Adapter == priorLabel.Adapter && d.Op == priorLabel.Op && fmt.Sprint(d.Args["label"]) == "sp:redesign-design-1" {
				return prior, true
			}
			raw, _ := json.Marshal(d.Args["argv"])
			var argv []string
			if d.Adapter != "shell" || json.Unmarshal(raw, &argv) != nil || len(argv) == 0 {
				return next(d)
			}
			var stdout string
			switch {
			case argv[0] == "cat" && strings.HasSuffix(argv[len(argv)-1], "/amend-design-1-scope/current.json"):
				c := candidate
				if publishes > 0 {
					c = revised
				}
				raw, _ := json.Marshal(c)
				stdout = string(raw)
			case len(argv) > 5 && argv[3] == "scope-grade-read":
				head := heads[min(publishes, 1)]
				r, _ := json.Marshal(scopeGateOutput{BaselineIdentity: scopeBaselineFixtureIdentity(original, baseline),
					Receipt: ScopeGradeReceipt{CandidateID: argv[5], Head: head, Checkpoint: "amendment", Route: "proceed"}})
				stdout = "0\n" + string(r)
			case publishes > 0 && isArgvRead(d, topScopeSpecScript):
				stdout = heads[publishes] + "\n" + baseline
			case publishes > 0 && len(argv) > 3 && argv[3] == "check-amend-publication":
				raw, _ := json.Marshal(frozenAmendPublicationOut{Digest: candidate.Digest, Record: candidate.Record, Head: heads[publishes],
					Message: "redesign design-1: amend specs\n\nEffect-Key: redesign/design/1/specs/" + heads[publishes-1]})
				stdout = string(raw)
			default:
				return next(d)
			}
			out, _ := json.Marshal(shell.Result{Stdout: stdout})
			return out, true
		}
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		raw, _ := json.Marshal(e.Args["argv"])
		var argv []string
		if json.Unmarshal(raw, &argv) == nil && len(argv) > 3 && argv[3] == "publish-frozen-amend" {
			publishes++
		}
	})
	filed := planOut(t, BeadPlan{Items: []WorkItem{{Title: title, Parent: "e1", Description: desc}}})
	tr := redesignSimAt(t, w, filed, Options{}, skillsRootFor(t), original).
		Run(wftest.SubmitAt("Started", draft), wftest.SubmitAt("Started", redraft))
	assertOneReturn(t, tr, "BeadsFiled", "Started", "amendment filing differs from its checked plan at task e1.8")
	route := tr.Route()
	if countRoute(route, "redesign-cycle/BeadsFiled") != 2 || tr.Terminal() != "RedesignUnfiled" ||
		!slices.Equal(route[len(route)-3:len(route)-1], []string{"redesign-cycle/BeadsFiled", "redesign-cycle/RedesignUnfiled"}) {
		t.Fatalf("terminal %q; want the second filing to give up to RedesignUnfiled; route %v", tr.Terminal(), route)
	}
}
