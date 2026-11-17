package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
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
	r.skills = skillsRootFor(t)
	// tree is the tracker as the writer agents leave it.
	var tree []map[string]any
	gateOnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, tree...)
		}
		return designScriptReads(d)
	})
	h := newHarness(t, d, r.skills, r.world)
	run, err := h.e.Run(d, r.params, Options{SkipPlanRoast: true})
	if err != nil {
		t.Fatal(err)
	}
	accepted := func(state string, out any) wf.Instruction { t.Helper(); return acceptAt(t, h, run, state, out) }
	refusedOpen := func(state string, out any, lines ...string) wf.Instruction {
		t.Helper()
		return refuseOpenAt(t, h, run, state, out, lines...)
	}

	accepted("RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}})
	accepted("KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"})

	tree = []map[string]any{
		dumpBead("e1.1", "store", meta(metaOwns, "store.Store")),
		dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry")),
	}
	broken := designPlan{EpicID: "e1", Items: []WorkItem{
		{Size: leafSizeForTest(), Title: "store", Owns: []string{"store.Store"}},
		{Size: leafSizeForTest(), Title: "api", Consumes: []string{"store.Store", "util.Retry"}},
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
		{Size: leafSizeForTest(), Title: "store", Owns: []string{"store.Store", "util.Retry"}},
		{Size: leafSizeForTest(), Title: "api", Consumes: []string{"store.Store", "util.Retry"}, BlockedBy: []string{"store"}},
	}}
	if second := accepted("Decompose", closed); second.Token != first.Token {
		t.Errorf("accepted on token %q, want the refused attempt's %q", second.Token, first.Token)
	}

	// Item 95: the repair files the transport owner blocked by its consumer.
	accepted("PromoReview", promoOut{Status: promoIssues, Rows: leafRowsForTest("e1.1", "e1.2"), Issues: []string{"api has no transport"}})
	tree = append(tree[:1:1], dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry", "transport"), blocks("e1.1")),
		dumpBead("e1.3", "transport", meta(metaOwns, "transport"), blocks("e1.2")))
	repair := designPlan{EpicID: "e1", Items: []WorkItem{
		{Size: leafSizeForTest(), Title: "api", Consumes: []string{"store.Store", "util.Retry", "transport"}},
		{Size: leafSizeForTest(), Title: "transport", Owns: []string{"transport"}},
	}}
	r1 := refusedOpen("PromoRepair", repair, `gate: producer-after-consumer transport · e1.2 "api"; e1.3 "transport"`)
	tree = append(tree[:1:1], dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry", "transport"), blocks("e1.1", "e1.3")),
		dumpBead("e1.3", "transport", meta(metaOwns, "transport")))
	if got := accepted("PromoRepair", repair); got.Token != r1.Token {
		t.Errorf("repair accepted on token %q, want the refused attempt's %q", got.Token, r1.Token)
	}
}

// submitAt submits out to the open agent instruction of state.
func submitAt(t *testing.T, h *harness, run wf.RunID, state string, out any) (wf.SubmitResult, wf.Instruction) {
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

func acceptAt(t *testing.T, h *harness, run wf.RunID, state string, out any) wf.Instruction {
	t.Helper()
	res, in := submitAt(t, h, run, state, out)
	if res.Class == wf.Refused {
		t.Fatalf("%s: %+v, want accepted", state, res)
	}
	return in
}

// refuseOpenAt validates out at the open state instruction and wants it
// refused with lines: validate records nothing, so the attempt stays open
// for the fixed output (C5).
func refuseOpenAt(t *testing.T, h *harness, run wf.RunID, state string, out any, lines ...string) wf.Instruction {
	t.Helper()
	raw, err := json.Marshal(out)
	if err != nil {
		t.Fatal(err)
	}
	var in wf.Instruction
	for _, i := range h.next(run) {
		if i.Kind == wf.InstructionAgent && (i.State == state || strings.HasSuffix(i.State, "/"+state)) {
			in = i
		}
	}
	if in.Name == "" {
		t.Fatalf("no open %s instruction", state)
	}
	res, err := h.e.Validate(run, in.Name, wf.Submission{Output: raw})
	if err != nil || res.Class != wf.Refused {
		t.Fatalf("%s: %+v, %v, want validate to refuse", state, res, err)
	}
	got := strings.Join(res.Refusal, "\n")
	for _, l := range lines {
		if !strings.Contains(got, l) {
			t.Errorf("%s refusal lacks %q:\n%s", state, l, got)
		}
	}
	return in
}

// dumpBead is a bd list --json row of an open task under e1.
func dumpBead(id, title string, mods ...func(map[string]any)) map[string]any {
	b := map[string]any{"id": id, "title": title, "status": "open", "issue_type": "task", "parent": "e1", "labels": []string{"sp:e1"},
		"metadata": map[string]any{metaSize: leafSizeForTest()}}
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

// D1 (hermes-ds rung 3): PromoReview promotes the bead that owns what its
// consumers need. The gate passes after ApplyPromo really retypes it, and
// the run goes on to the split; a promotion of a one-file task is refused on
// the reviewer's answer, in place.
func TestPromotingAnOwnerBeadPassesTheGate(t *testing.T) {
	d := Definition()
	r := newTopRun(t)
	r.skills = skillsRootFor(t)
	tree := []map[string]any{
		dumpBead("e1.4", "probes", meta(metaOwns, "ColorDetector", "SyncOutputProbe")),
		dumpBead("e1.5", "restore", meta(metaOwns, "restore.go")),
		dumpBead("e1.10", "colors", meta(metaConsumes, "ColorDetector"), blocks("e1.4")),
		dumpBead("e1.11", "sync", meta(metaConsumes, "SyncOutputProbe"), blocks("e1.4")),
	}
	gateOnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, tree...)
		}
		return designScriptReads(d)
	})
	var promoted []string
	wftest.OnApply(r.world, func(e wf.ExternalEffect) {
		var a struct{ Argv []string }
		raw, _ := json.Marshal(e.Args)
		_ = json.Unmarshal(raw, &a)
		argv := a.Argv
		if len(argv) > 4 && argv[0] == "bd" && argv[1] == "update" && argv[3] == "-t" && argv[4] == "epic" {
			promoted = append(promoted, argv[2])
			for _, b := range tree {
				if b["id"] == argv[2] {
					b["issue_type"] = "epic"
				}
			}
		}
	})
	h := newHarness(t, d, r.skills, r.world)
	run, err := h.e.Run(d, r.params, Options{SkipPlanRoast: true})
	if err != nil {
		t.Fatal(err)
	}
	acceptAt(t, h, run, "RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}})
	acceptAt(t, h, run, "KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"})
	acceptAt(t, h, run, "Decompose", designPlan{EpicID: "e1", Items: []WorkItem{
		{Size: leafSizeForTest(), Title: "probes", Owns: []string{"ColorDetector", "SyncOutputProbe"}},
		{Size: leafSizeForTest(), Title: "restore", Owns: []string{"restore.go"}},
		{Size: leafSizeForTest(), Title: "colors", Consumes: []string{"ColorDetector"}, BlockedBy: []string{"probes"}},
		{Size: leafSizeForTest(), Title: "sync", Consumes: []string{"SyncOutputProbe"}, BlockedBy: []string{"probes"}},
	}})
	refuseOpenAt(t, h, run, "PromoReview", promoOut{Status: promoComplete, Rows: append(promotionRowsForTest([]string{"e1.4", "e1.5"}), leafRowsForTest("e1.10", "e1.11")...)},
		`gate: no-progress promoted task owns one file restore.go · e1.5 "restore"`)
	acceptAt(t, h, run, "PromoReview", promoOut{Status: promoComplete, Rows: append(promotionRowsForTest([]string{"e1.4"}), leafRowsForTest("e1.5", "e1.10", "e1.11")...)})
	ins := h.next(run)
	if !slices.Equal(promoted, []string{"e1.4"}) {
		t.Fatalf("promoted %v, want the owner bead e1.4 retyped by ApplyPromo", promoted)
	}
	for _, in := range ins {
		if in.Kind == wf.InstructionEnded {
			t.Fatalf("the run ended after promoting an owner bead: %+v", in)
		}
	}
	if st := h.status(run); st.Phase == wf.RunEnded {
		t.Errorf("run ended at %s (%s): want it past PromoGated", st.Terminal, st.Cause)
	}
}

// D2: a refusing gate hands the tree to its repair, never to the stop. The
// repair's output passes the gate in place: a repair that also changed a bead
// outside the refused beads and their neighbours is refused, and the scoped
// fix goes on to the gate's ok state and clears the refusal record.
func TestGraphGateRepairIsScopedAndGoesOn(t *testing.T) {
	d := wf.New("gate-repair-probe")
	write := wf.NewCompute[lintWrite, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	to := write.To(graphGateState[lintGated, lintRepair](d, "{epicId}", done, stop), "filed")
	write.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to }, to)

	superseded := func(b map[string]any) {
		b["status"] = "closed"
		b["dependencies"] = []any{map[string]any{"depends_on_id": "e1.20", "type": "supersedes"}}
	}
	tree := []map[string]any{
		dumpBead("e1.12", "old transport", superseded),
		dumpBead("e1.20", "new transport"),
		dumpBead("e1.19", "client", blocks("e1.12")),
		dumpBead("e1.30", "docs"),
	}
	w := newGateWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) { return gateRead(d, tree...) })
	h := newHarness(t, d, skillsRootFor(t), w)
	run, err := h.e.Run(d, map[string]string{"epicId": "e1", "workdir": "/wt", "records": "/records", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ins := h.next(run); len(ins) != 1 || !strings.HasSuffix(ins[0].State, "lintRepair") {
		t.Fatalf("instructions %+v, want the gate's repair", ins)
	}
	tree[2] = dumpBead("e1.19", "client", blocks("e1.20"))
	tree[3] = dumpBead("e1.30", "docs, re-planned")
	// Linking the unrelated bead to a refused one does not bring it into scope.
	tree[3] = dumpBead("e1.30", "docs, re-planned", blocks("e1.19"))
	tree = append(tree, dumpBead("e1.31", "stray"))
	refuseOpenAt(t, h, run, "lintRepair", gateRepairOut{Summary: "re-pointed the client"}, "graph-gate-scope", "changed e1.30",
		"created e1.31, linked to no refused bead")
	tree = tree[:4]
	// The title and graph facts unchanged, the plan rewritten: still a change.
	tree[3] = dumpBead("e1.30", "docs", func(b map[string]any) { b["description"] = "a different plan" })
	refuseOpenAt(t, h, run, "lintRepair", gateRepairOut{Summary: "re-pointed the client"}, "changed e1.30")
	tree[3] = dumpBead("e1.30", "docs")
	acceptAt(t, h, run, "lintRepair", gateRepairOut{Summary: "re-pointed the client"})
	h.next(run)
	if st := h.status(run); st.Terminal != "lintDone" {
		t.Fatalf("run at %q (%s), want lintDone after the repair", st.Terminal, st.Cause)
	}
	var cleared bool
	for _, e := range wftest.Applied(w) {
		cleared = cleared || strings.HasPrefix(fmt.Sprint(e.Key), "graph-gate-clear/")
	}
	if !cleared {
		t.Error("the repaired tree left its refusal record in place")
	}
}

// D3 / G3 (hermes-ds rung 3): when a gate's repair runs out, the run's ended
// cause names the rule, the beads and the record the findings are in, so the
// coordinator cannot report a clean design.
func TestGraphGateRepairExhaustionNamesTheCause(t *testing.T) {
	d := wf.New("gate-exhaust-probe")
	write := wf.NewCompute[lintWrite, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	to := write.To(graphGateState[lintGated, lintRepair](d, "{epicId}", done, stop), "filed")
	write.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to }, to)
	tree := []map[string]any{dumpBead("e1.10", "colors", meta(metaConsumes, "ColorDetector"))}
	w := newGateWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) { return gateRead(d, tree...) })
	h := newHarness(t, d, skillsRootFor(t), w)
	run, err := h.e.Run(d, map[string]string{"epicId": "e1", "workdir": "/wt", "records": "/records", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	for range 10 {
		st := h.status(run)
		if st.Phase == wf.RunEnded {
			break
		}
		if len(st.Recoveries) > 0 {
			// The spent repair is offered to the coordinator first (B2): it gives up.
			if err := h.e.Recover(run, st.Recoveries[0].Unit, wf.RecoveryGiveUp); err != nil {
				t.Fatal(err)
			}
			continue
		}
		submitAt(t, h, run, "lintRepair", gateRepairOut{Summary: "could not find an owner"})
	}
	st := h.status(run)
	if st.Terminal != "lintStop" {
		t.Fatalf("run at %q, want lintStop once the repair is spent", st.Terminal)
	}
	for _, want := range []string{"lintRepair", GraphGateStopPath, `gate: no-producer ColorDetector · e1.10 "colors"`} {
		if !strings.Contains(st.Cause, want) {
			t.Errorf("ended cause %q lacks %q", st.Cause, want)
		}
	}
}

// Fuzz finding (wf-sim-driver, 21 of 96 seeds): a schema-valid Decompose
// result with an empty epicId was accepted and the next edge binding {epicId}
// halted the run on a definition error. It is refused on the attempt, and the
// answer with the id goes on.
func TestDecomposeRefusesAnEmptyEpicID(t *testing.T) {
	d := Definition()
	r := newTopRun(t)
	r.skills = skillsRootFor(t)
	tree := []map[string]any{dumpBead("e1.1", "store")}
	gateOnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, tree...)
		}
		return designScriptReads(d)
	})
	h := newHarness(t, d, r.skills, r.world)
	run, err := h.e.Run(d, r.params, Options{SkipPlanRoast: true})
	if err != nil {
		t.Fatal(err)
	}
	acceptAt(t, h, run, "RootBrainstorm", brainstormOut{Spec: Spec{Goal: "demo goal"}})
	acceptAt(t, h, run, "KeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends demo.\n"})
	first := refuseOpenAt(t, h, run, "Decompose", designPlan{Items: []WorkItem{{Size: leafSizeForTest(), Title: "store"}}}, "decompose-epic-id", "epicId is empty")
	if got := acceptAt(t, h, run, "Decompose", designPlan{EpicID: "e1", Items: []WorkItem{{Size: leafSizeForTest(), Title: "store"}}}); got.Token != first.Token {
		t.Errorf("accepted on token %q, want the refused attempt's %q", got.Token, first.Token)
	}
	if st := h.status(run); st.Phase == wf.RunEnded {
		t.Fatalf("run ended at %s (%s)", st.Terminal, st.Cause)
	}
}

// cross-review-2: a tracker repair is held to the same scope as a gate
// repair. The refused write names s1 and l2; a repair that also rewrites an
// unrelated bead is refused in place, and the scoped one goes back to the
// writer, which applies the write again.
func TestTrackerRepairIsScoped(t *testing.T) {
	type (
		tWriter  struct{}
		tRefused struct{}
		tRepair  struct{}
	)
	d := wf.New("tracker-repair-probe")
	w := wf.NewCompute[tWriter, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	wire := w.To(done, "wired").With(bd.DepAdd(wf.KeyOf("design", "sweep-dep", "l2"), "s1", "l2", "r"))
	w.Route(func(bool, wf.Ctx) wf.Edge[tWriter] { return wire }, wire)
	w.Retry(wf.Retry[tWriter](wf.Const(1), w.To(stop, "failed")).
		OnClass(wf.Blocked, w.To(trackerRepair[tRefused, tRepair](d, "{epicId}", w, stop), TrackerRefusedLabel)))

	tree := []map[string]any{
		dumpBead("s1", "Integration sweep: demo"),
		dumpBead("l2", "store", func(b map[string]any) { b["parent"] = "s1" }),
		dumpBead("x", "unrelated"),
	}
	world := newGateWorld()
	gateOnRead(world, func(d wf.ObservationDesc) (json.RawMessage, bool) { return gateRead(d, tree...) })
	refused := false
	wftest.FailApplyIf(world, func(e wf.ExternalEffect) string {
		if e.Op == "dep_add" && !refused {
			refused = true
			return "bd dep add s1 l2: exit 1: Error: s1 cannot be blocked by its descendant l2"
		}
		return ""
	})
	h := newHarness(t, d, skillsRootFor(t), world)
	run, err := h.e.Run(d, map[string]string{"epicId": "e1", "workdir": "/wt", "records": "/records", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	ins := h.next(run)
	if len(ins) != 1 || !strings.HasSuffix(ins[0].State, "tRepair") || !strings.Contains(ins[0].Prompt, "cannot be blocked by its descendant") {
		t.Fatalf("instructions %+v, want the tracker repair given the refused write", ins)
	}
	tree[1] = dumpBead("l2", "store")
	tree[2] = dumpBead("x", "unrelated, re-planned")
	refuseOpenAt(t, h, run, "tRepair", gateRepairOut{Summary: "moved l2 out of the sweep"}, "graph-gate-scope", "changed x")
	tree[2] = dumpBead("x", "unrelated")
	acceptAt(t, h, run, "tRepair", gateRepairOut{Summary: "moved l2 out of the sweep"})
	h.next(run)
	if st := h.status(run); st.Terminal != "lintDone" {
		t.Fatalf("run at %q (%s), want lintDone after the repair", st.Terminal, st.Cause)
	}
}

func TestMentionsIDIsWholeToken(t *testing.T) {
	text := "bd dep add h3c-ju3.13 h3c-ju3.13.1: Error: h3c-ju3.13 cannot be blocked by its descendant h3c-ju3.13.1."
	for id, want := range map[string]bool{"h3c-ju3.13": true, "h3c-ju3.13.1": true, "h3c-ju3.1": false, "h3c-ju3": false} {
		if got := mentionsID(text, id); got != want {
			t.Errorf("mentionsID(%q) = %v, want %v", id, got, want)
		}
	}
}
