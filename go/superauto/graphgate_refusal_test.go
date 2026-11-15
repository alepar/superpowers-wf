package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The graph gate is a refusal (29.1): a decomposition that leaves the filed
// tree unsound is refused with every gate line and the attempt left open, and
// the repaired tree is accepted on the same attempt. The gate reads the tree
// back from the tracker, so a promotion repair that reports only the beads it
// changed is judged against the whole tree, and a repair that files a producer
// after its consumer (item 95) is refused.
func TestGraphGateRefusesDecomposeAndRepairOnTheSameAttempt(t *testing.T) {
	d := Definition()
	r := newTopRun(t)
	r.params[SkillsRootParam] = skillsRootFor(t)
	// tree is the tracker as the writer agents leave it.
	var tree []map[string]any
	gateOnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, tree...)
		}
		return designScriptReads(d)
	})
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

	tree = []map[string]any{
		dumpBead("e1.1", "store", meta(metaOwns, "store.Store")),
		dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry")),
	}
	broken := designPlan{EpicID: "e1", Items: []WorkItem{
		{Title: "store", Owns: []string{"store.Store"}},
		{Title: "api", Consumes: []string{"store.Store", "util.Retry"}},
	}}
	first := refusedOpen("Decompose", broken,
		`gate: no-producer util.Retry · e1.2 "api"`,
		`gate: missing-edge store.Store · e1.2 "api"; e1.1 "store"`)
	// The typed result must match the beads: the agent fixed the tree but
	// reported the old lists.
	tree = []map[string]any{
		dumpBead("e1.1", "store", meta(metaOwns, "store.Store", "util.Retry")),
		dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry"), blocks("e1.1")),
	}
	refusedOpen("Decompose", broken, `gate: facts sp_owns e1.1 "store" · result ["store.Store"], bead ["store.Store","util.Retry"]`)
	closed := designPlan{EpicID: "e1", Items: []WorkItem{
		{Title: "store", Owns: []string{"store.Store", "util.Retry"}},
		{Title: "api", Consumes: []string{"store.Store", "util.Retry"}, BlockedBy: []string{"store"}},
	}}
	if second := accepted("Decompose", closed); second.Token != first.Token {
		t.Errorf("accepted on token %q, want the refused attempt's %q", second.Token, first.Token)
	}

	// Item 95: the repair files the transport owner blocked by its consumer.
	accepted("PromoReview", promoOut{Status: promoIssues, Issues: []string{"api has no transport"}})
	tree = append(tree[:1:1], dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry", "transport"), blocks("e1.1")),
		dumpBead("e1.3", "transport", meta(metaOwns, "transport"), blocks("e1.2")))
	repair := designPlan{EpicID: "e1", Items: []WorkItem{
		{Title: "api", Consumes: []string{"store.Store", "util.Retry", "transport"}},
		{Title: "transport", Owns: []string{"transport"}},
	}}
	r1 := refusedOpen("PromoRepair", repair, `gate: producer-after-consumer transport · e1.2 "api"; e1.3 "transport"`)
	tree = append(tree[:1:1], dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry", "transport"), blocks("e1.1", "e1.3")),
		dumpBead("e1.3", "transport", meta(metaOwns, "transport")))
	if got := accepted("PromoRepair", repair); got.Token != r1.Token {
		t.Errorf("repair accepted on token %q, want the refused attempt's %q", got.Token, r1.Token)
	}
}

// dumpBead is a bd list --json row of an open task under e1.
func dumpBead(id, title string, mods ...func(map[string]any)) map[string]any {
	b := map[string]any{"id": id, "title": title, "status": "open", "issue_type": "task", "parent": "e1", "labels": []string{"sp:e1"},
		"metadata": map[string]any{}}
	for _, m := range mods {
		m(b)
	}
	return b
}

func meta(key string, vals ...string) func(map[string]any) {
	return func(b map[string]any) { b["metadata"].(map[string]any)[key] = vals }
}

func blocks(ids ...string) func(map[string]any) {
	return func(b map[string]any) {
		deps, _ := b["dependencies"].([]any)
		for _, id := range ids {
			deps = append(deps, map[string]any{"depends_on_id": id, "type": "blocks"})
		}
		b["dependencies"] = deps
	}
}
