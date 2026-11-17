package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// TestCoverageRefusalRecoversOnSameAttempt drives the real super-auto
// definition on the linked engine to the first coverage reviewer. The reviewer
// leaves R2 unmapped and names the GAP only in prose: validate refuses it and
// records nothing (C5), and the corrected submission, with requirement "R2",
// is accepted on the same attempt, spending no retry.
func TestCoverageRefusalRecoversOnSameAttempt(t *testing.T) {
	d := Definition()
	r := newTopRun(t)
	r.skills = skillsRootFor(t)
	gateOnRead(r.world, designScriptReads)
	wftest.Set(r.world, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "e1", Type: "epic", Status: bd.Open}})
	h := newHarness(t, d, r.skills, r.world)
	run, err := h.e.Run(d, r.params, Options{SkipPlanRoast: true})
	if err != nil {
		t.Fatal(err)
	}

	// submit answers the open agent instruction whose state ends in state.
	submit := func(state string, out any) (wf.SubmitResult, wf.Instruction) {
		t.Helper()
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		ins := h.next(run)
		for _, in := range ins {
			if in.Kind != wf.InstructionAgent || !(in.State == state || strings.HasSuffix(in.State, "/"+state)) {
				continue
			}
			res, err := h.e.Submit(run, wf.Submission{Token: in.Token, Child: in.Child, Output: raw})
			if err != nil {
				t.Fatalf("submit %s: %v", state, err)
			}
			return res, in
		}
		var open []string
		for _, in := range ins {
			open = append(open, string(in.Kind)+":"+in.State)
		}
		unlock, err := h.j.Lock(run)
		if err == nil {
			recs, _ := h.j.Records(run)
			unlock()
			for _, rec := range recs {
				if rec.Kind == wf.JournalRefused {
					t.Log(string(rec.Data))
				}
			}
		}
		t.Fatalf("no open %s instruction; open: %v", state, open)
		return wf.SubmitResult{}, wf.Instruction{}
	}
	accepted := func(state string, out any) {
		t.Helper()
		if res, _ := submit(state, out); res.Class == wf.Refused {
			t.Fatalf("%s refused: %v", state, res.Refusal)
		}
	}

	accepted("RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}})
	accepted("KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"})
	accepted("Decompose", designPlan{EpicID: "e1"})
	accepted("PromoReview", promoOut{Status: promoComplete})
	for _, in := range h.next(run) {
		if in.Kind == wf.InstructionHumanGate && strings.HasSuffix(in.State, "TopSplit") {
			if err := h.e.Answer(run, in.State, "decline"); err != nil {
				t.Fatal(err)
			}
		}
	}
	accepted("CoverageCanon", CoverageCanonResult{Requirements: []CoverageRequirement{
		{ID: "R1", Text: "the outcome"}, {ID: "R2", Text: "the second outcome"}}})

	review := func(f CoverageFinding) CoverageReviewResult {
		return CoverageReviewResult{
			Requirements: []CoverageMapping{{ID: "R1", Tasks: []string{"t1"}}, {ID: "R2", Tasks: []string{}}},
			Findings:     []CoverageFinding{f}, NeedsSpec: []string{},
		}
	}
	gap := CoverageFinding{Type: "GAP", Evidence: "no task delivers it", ProposedFix: "add a task"}

	prose := gap
	prose.Label = "R2 is not delivered"
	var first wf.Instruction
	for _, in := range h.next(run) {
		if in.Kind == wf.InstructionAgent && strings.HasSuffix(in.State, "CoverageReview") {
			first = in
		}
	}
	raw, err := json.Marshal(review(prose))
	if err != nil {
		t.Fatal(err)
	}
	res, err := h.e.Validate(run, first.Name, wf.Submission{Output: raw})
	if err != nil || res.Class != wf.Refused {
		t.Fatalf("validate prose-only label: %+v, %v, want Refused", res, err)
	}
	if got := strings.Join(res.Refusal, "; "); !strings.Contains(got, `"requirement": "R2"`) {
		t.Errorf("refusal %q does not tell the reviewer to set requirement R2", got)
	}

	typed := gap
	typed.Requirement = "R2"
	res, second := submit("CoverageReview", review(typed))
	if res.Class == wf.Refused {
		t.Fatalf("typed requirement R2: %+v, want accepted", res)
	}
	if second.Token != first.Token || second.Attempt != 1 {
		t.Errorf("accepted on token %q attempt %d, want the first attempt's token %q", second.Token, second.Attempt, first.Token)
	}
}
