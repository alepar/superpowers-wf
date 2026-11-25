package superauto

import (
	"encoding/base64"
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
	t.Parallel()
	d := Definition()
	r := newTopRun(t)
	r.params["goal"] = ""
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
	validate := func(state string, out any) (wf.SubmitResult, wf.Instruction) {
		t.Helper()
		raw, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		for _, in := range h.next(run) {
			if in.Kind == wf.InstructionAgent && strings.HasSuffix(in.State, state) {
				res, err := h.e.Validate(run, in.Name, wf.Submission{Output: raw})
				if err != nil {
					t.Fatalf("validate %s: %v", state, err)
				}
				return res, in
			}
		}
		t.Fatalf("no open %s instruction to validate", state)
		return wf.SubmitResult{}, wf.Instruction{}
	}
	accepted := func(state string, out any) {
		t.Helper()
		if res, _ := submit(state, out); res.Class == wf.Refused {
			t.Fatalf("%s refused: %v", state, res.Refusal)
		}
	}

	accepted("RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}})
	accepted("Decompose", designPlan{EpicID: "e1"})
	accepted("PromoReview", promoOut{Status: promoComplete})
	for _, in := range h.next(run) {
		if in.Kind == wf.InstructionHumanGate && strings.HasSuffix(in.State, "TopSplit") {
			if err := h.e.Answer(run, in.State, "decline"); err != nil {
				t.Fatal(err)
			}
		}
	}
	canon := CoverageCanonResult{Requirements: []CoverageRequirement{
		{ID: "R1", Text: "the outcome", Source: "human", SourceRef: "goal"},
		{ID: "R2", Text: "the second outcome"},
	}}
	if res, _ := validate("CoverageCanon", canon); res.Class != wf.Refused ||
		!strings.Contains(strings.Join(res.Refusal, " "), "requirement R2 needs source and sourceRef") {
		t.Fatalf("canonical row without a source: %+v, want source refusal", res)
	}
	canon.Requirements[1].Source = "human"
	canon.Requirements[1].SourceRef = "goal"
	accepted("CoverageCanon", canon)

	review := func(f CoverageFinding) CoverageReviewResult {
		return CoverageReviewResult{
			Requirements: []CoverageMapping{{ID: "R1", Tasks: []string{"t1"}}, {ID: "R2", Tasks: []string{}}},
			Findings:     []CoverageFinding{f}, NeedsSpec: []string{},
		}
	}
	gap := CoverageFinding{Type: "GAP", Evidence: "no task delivers it", ProposedFix: "add a task"}

	prose := gap
	prose.Label = "R2 is not delivered"
	res, first := validate("CoverageReview", review(prose))
	if res.Class != wf.Refused {
		t.Fatalf("validate prose-only label: %+v, want Refused", res)
	}
	if got := strings.Join(res.Refusal, "; "); !strings.Contains(got, `"requirement": "R2"`) {
		t.Errorf("refusal %q does not tell the reviewer to set requirement R2", got)
	}

	typed := gap
	typed.Requirement = "R2"
	proposal := review(typed)
	proposal.Requirements = append(proposal.Requirements, CoverageMapping{ID: "R-new", Text: "classifier", Tasks: []string{}})
	if res, _ := validate("CoverageReview", proposal); res.Class == wf.Refused {
		t.Errorf("new proposal without a source: %+v, want accepted for design attribution", res)
	}
	typed.BaselineRow = "B1"
	if res, _ := validate("CoverageReview", review(typed)); res.Class != wf.Refused ||
		!strings.Contains(strings.Join(res.Refusal, " "), "humanQuote") {
		t.Errorf("unquoted baseline gap: %+v, want humanQuote refusal", res)
	}
	res, second := submit("CoverageReview", proposal)
	if res.Class == wf.Refused {
		t.Fatalf("typed requirement R2: %+v, want accepted", res)
	}
	// The second seat uses the same form check. Evidence prose cannot substitute
	// for an explicit attestation, and its wording is for Apply to evaluate.
	raw := func(quote string) json.RawMessage {
		t.Helper()
		out, err := json.Marshal(map[string]any{
			"requirements": proposal.Requirements[:2], "needsSpec": []string{},
			"findings": []map[string]string{{"type": "GAP", "requirement": "R2",
				"evidence": "no task waits", "proposedFix": "require an indefinite wait",
				"claim": "converts-limit", "humanQuote": quote}},
		})
		if err != nil {
			t.Fatal(err)
		}
		return out
	}
	if res, _ := validate("CoverageReview2", raw(" ")); res.Class != wf.Refused ||
		!strings.Contains(strings.Join(res.Refusal, " "), "humanQuote") {
		t.Errorf("unquoted conversion: %+v, want humanQuote refusal", res)
	}
	if res, _ := validate("CoverageReview2", raw("Wait for at most one second.")); res.Class == wf.Refused {
		t.Errorf("quoted conversion: %+v, want accepted for later evidence review", res)
	}
	if second.Token != first.Token || second.Attempt != 1 {
		t.Errorf("accepted on token %q attempt %d, want the first attempt's token %q", second.Token, second.Attempt, first.Token)
	}
	accepted("CoverageReview2", raw("Wait for at most one second."))
	accepted("CoverageUnion", CoverageUnionResult{Valid: 2, Findings: []CoverageFinding{{
		Type: "GAP", Requirement: "R2", Evidence: "no task waits", ProposedFix: "require an indefinite wait",
	}}})
	var findings string
	for _, e := range wftest.Applied(r.world) {
		if a := argvOf(e); e.Adapter == "shell" && len(a) == 5 &&
			a[3] == "coverage-file" && strings.HasSuffix(a[4], "/coverage-findings-round-1.md") {
			encoded, _ := e.Args["stdin"].(string)
			b, err := base64.StdEncoding.DecodeString(encoded)
			if err != nil {
				t.Fatal(err)
			}
			findings = string(b)
		}
	}
	for _, want := range []string{
		`claim: converts-limit | source: [human: goal] | human quote: "Wait for at most one second."`,
		`# proposal · [design: coverage proposal] classifier`,
	} {
		if !strings.Contains(findings, want) {
			t.Errorf("Apply input missing %q:\n%s", want, findings)
		}
	}
}
