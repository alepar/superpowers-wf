package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Ownership closure is a refusal (E2: "a missing edge is a refusal, fixable,
// per 29"): a decomposition that breaks it is refused with every closure line
// and the attempt left open, and the repaired plan is accepted on the same
// attempt. A promotion repair is checked over the decomposition's allocation
// with its own items laid over it, so a repair that reports only the beads it
// changed is judged against the whole tree.
func TestClosureRefusesDecomposeAndRepairOnTheSameAttempt(t *testing.T) {
	d := Definition()
	r := newTopRun(t)
	r.params[SkillsRootParam] = skillsRootFor(t)
	wftest.OnRead(r.world, designScriptReads)
	h := newHarness(t, d, r.world)
	run, err := h.e.Run(d, r.params, Options{SkipPlanRoast: true})
	if err != nil {
		t.Fatal(err)
	}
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
		t.Fatalf("no open %s instruction; open: %v", state, open)
		return wf.SubmitResult{}, wf.Instruction{}
	}
	accepted := func(state string, out any) wf.Instruction {
		t.Helper()
		res, in := submit(state, out)
		if res.Class == wf.Refused || res.Open {
			t.Fatalf("%s: %+v, want accepted", state, res)
		}
		return in
	}
	refusedOpen := func(state string, out any, lines ...string) wf.Instruction {
		t.Helper()
		res, in := submit(state, out)
		if res.Class != wf.Refused || !res.Open {
			t.Fatalf("%s: %+v, want Refused with the attempt open", state, res)
		}
		got := strings.Join(res.Refusal, "\n")
		for _, l := range lines {
			if !strings.Contains(got, l) {
				t.Errorf("%s refusal lacks %q:\n%s", state, l, got)
			}
		}
		return in
	}

	accepted("RootBrainstorm", brainstormOut{Spec: Spec{Path: "docs/superpowers/specs/demo/demo-design.md", Goal: "demo goal"}})
	accepted("KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"})

	broken := designPlan{EpicID: "e1", Items: []WorkItem{
		{Title: "store", Owns: []string{"store.Store"}},
		{Title: "api", Consumes: []string{"store.Store", "util.Retry"}},
	}}
	first := refusedOpen("Decompose", broken,
		"closure: unowned util.Retry · consumed by api",
		"closure: missing-edge api <- store · consumes store.Store")
	closed := designPlan{EpicID: "e1", Items: []WorkItem{
		{Title: "store", Owns: []string{"store.Store", "util.Retry"}},
		{Title: "api", Consumes: []string{"store.Store", "util.Retry"}, BlockedBy: []string{"store"}},
	}}
	if second := accepted("Decompose", closed); second.Token != first.Token {
		t.Errorf("accepted on token %q, want the refused attempt's %q", second.Token, first.Token)
	}

	accepted("PromoReview", promoOut{Status: promoIssues, Issues: []string{"cli has no spec"}})
	// The repair reports only its new bead; store and api come from Decompose.
	r1 := refusedOpen("PromoRepair", designPlan{EpicID: "e1", Items: []WorkItem{{Title: "cli", Owns: []string{"cli.Main"}, Consumes: []string{"store.Store"}}}},
		"closure: missing-edge cli <- store · consumes store.Store")
	if got := accepted("PromoRepair", designPlan{EpicID: "e1", Items: []WorkItem{
		{Title: "cli", Owns: []string{"cli.Main"}, Consumes: []string{"store.Store"}, BlockedBy: []string{"store"}}}}); got.Token != r1.Token {
		t.Errorf("repair accepted on token %q, want the refused attempt's %q", got.Token, r1.Token)
	}

	// The second repair is judged with the first repair's bead in view: web
	// consumes what only repair 1 filed.
	accepted("PromoReview", promoOut{Status: promoIssues, Issues: []string{"web has no spec"}})
	refusedOpen("PromoRepair", designPlan{EpicID: "e1", Items: []WorkItem{{Title: "web", Consumes: []string{"cli.Main"}}}},
		"closure: missing-edge web <- cli · consumes cli.Main")
	accepted("PromoRepair", designPlan{EpicID: "e1", Items: []WorkItem{{Title: "web", Consumes: []string{"cli.Main"}, BlockedBy: []string{"cli"}}}})
}

// A repair withdraws a bead it closed or renamed by returning the old title
// with empty lists; otherwise the old allocation survives the merge and the
// boundary reads as owned twice.
func TestClosureRepairWithdrawsRenamedBead(t *testing.T) {
	decomposed := []WorkItem{{Title: "store", Owns: []string{"store.Store"}}}
	kept := mergeTypedPlans(decomposed, []WorkItem{{Title: "storage", Owns: []string{"store.Store"}}})
	if err := closureRefusal(kept); err == nil || !strings.Contains(err.Error(), "closure: owned-twice store.Store · owners storage; store") {
		t.Errorf("rename without withdrawal: %v, want owned-twice", err)
	}
	withdrawn := mergeTypedPlans(decomposed, []WorkItem{{Title: "store"}, {Title: "storage", Owns: []string{"store.Store"}}})
	if err := closureRefusal(withdrawn); err != nil {
		t.Errorf("rename with withdrawal refused: %v", err)
	}
	if err := closureRefusal(nil); err != nil {
		t.Errorf("empty plan refused: %v", err)
	}
}

// An untyped plan is not refused: the check reads the typed lists only, and a
// tree whose beads exchange nothing declares none.
func TestClosureRefusalPassesUntypedPlans(t *testing.T) {
	if err := closureRefusal([]WorkItem{{Title: "a"}, {Title: "b", BlockedBy: []string{"a"}}}); err != nil {
		t.Fatalf("untyped plan refused: %v", err)
	}
}
