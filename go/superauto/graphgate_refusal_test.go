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

// The graph gate is a refusal (29.1): a decomposition that leaves the filed
// tree unsound is refused with every gate line and the attempt left open, and
// the repaired tree is accepted on the same attempt. The gate reads the tree
// back from the tracker, so a promotion repair that reports only the beads it
// changed is judged against the whole tree, and a repair that files a producer
// after its consumer (item 95) is refused.
func TestGraphGateRefusesDecomposeAndRepairOnTheSameAttempt(t *testing.T) {
	d := buildDefinition(Design(), Code(), Roast(), Redesign(), Finish())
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
	// The gate reads the tree, not the typed result: the agent fixed the tree
	// and reported the old lists, and is accepted.
	tree = []map[string]any{
		dumpBead("e1.1", "store", meta(metaOwns, "store.Store", "util.Retry")),
		dumpBead("e1.2", "api", meta(metaConsumes, "store.Store", "util.Retry"), blocks("e1.1")),
	}
	if second := accepted("Decompose", broken); second.Token != first.Token {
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
	d := buildDefinition(Design(), Code(), Roast(), Redesign(), Finish())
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
// repair's output passes the gate in place: a tree that still breaks a rule is
// refused, and a sound one is accepted even when the repair changed a bead
// outside the refused beads and their neighbours. The accepted
// fix goes on to the gate's ok state and clears the refusal record.
func TestGraphGateRepairAcceptsSoundTreeOutsideScope(t *testing.T) {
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
	// A change outside the scope does not make a broken tree sound.
	tree[3] = dumpBead("e1.30", "docs, re-planned", blocks("e1.19"))
	refuseOpenAt(t, h, run, "lintRepair", gateRepairOut{Summary: "re-planned the docs"}, "graph-gate", "gate: dangling")
	// The fix, with a bead outside the scope changed and another created:
	// the tree is sound, so the repair is accepted.
	tree[2] = dumpBead("e1.19", "client", blocks("e1.20"))
	tree = append(tree, dumpBead("e1.31", "stray"))
	acceptAt(t, h, run, "lintRepair", gateRepairOut{Summary: "re-pointed the client; also re-planned e1.30 and filed e1.31"})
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
	d := buildDefinition(Design(), Code(), Roast(), Redesign(), Finish())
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
func TestTrackerRepairAcceptsSoundTreeOutsideScope(t *testing.T) {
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
	// The repair also changed a bead outside the scope: the tree is sound, so
	// it is accepted.
	tree[1] = dumpBead("l2", "store")
	tree[2] = dumpBead("x", "unrelated, re-planned")
	acceptAt(t, h, run, "tRepair", gateRepairOut{Summary: "moved l2 out of the sweep; also re-planned x"})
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

// membersRead answers the membership read of a repair: the open beads still
// under the root that do not carry its label, as the script prints them.
func membersRead(d wf.ObservationDesc, lost string) (json.RawMessage, bool) {
	argv, _ := json.Marshal(d.Args["argv"])
	if d.Adapter != "shell" || !strings.Contains(string(argv), `"graph-gate-members"`) {
		return nil, false
	}
	out, _ := json.Marshal(shell.Result{Stdout: lost})
	return out, true
}

// Review F5a-1: the gate lists the tree by label, so a repair that takes the
// label off an open bead still under the root would make that work vanish
// from the gate and the descent alike. The repair is refused, naming the
// bead; closing it, or a bead that was never in the tree, is no refusal.
func TestGraphGateRepairRefusesAnOpenBeadThatLostItsLabel(t *testing.T) {
	d := wf.New("gate-membership-probe")
	write := wf.NewCompute[lintWrite, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	to := write.To(graphGateState[lintGated, lintRepair](d, "{epicId}", done, stop), "filed")
	write.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to }, to)
	tree := []map[string]any{
		dumpBead("e1.12", "old transport", func(b map[string]any) {
			b["status"] = "closed"
			b["dependencies"] = []any{map[string]any{"depends_on_id": "e1.20", "type": "supersedes"}}
		}),
		dumpBead("e1.20", "new transport"),
		dumpBead("e1.19", "client", blocks("e1.12")),
		dumpBead("e1.30", "docs"),
	}
	lost := `{"root":"e1","lost":[]}`
	w := newGateWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if out, ok := membersRead(d, lost); ok {
			return out, true
		}
		return gateRead(d, tree...)
	})
	h := newHarness(t, d, skillsRootFor(t), w)
	run, err := h.e.Run(d, map[string]string{"epicId": "e1", "workdir": "/wt", "records": "/records", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if ins := h.next(run); len(ins) != 1 || !strings.HasSuffix(ins[0].State, "lintRepair") {
		t.Fatalf("instructions %+v, want the gate's repair", ins)
	}
	// The repair fixes the client's edge and takes sp:e1 off e1.30, which
	// stays open under e1: the labelled dump no longer has it.
	tree[2] = dumpBead("e1.19", "client", blocks("e1.20"))
	tree = tree[:3]
	lost = `{"root":"e1","lost":[{"id":"e1.30","title":"docs"}]}`
	refuseOpenAt(t, h, run, "lintRepair", gateRepairOut{Summary: "re-pointed the client"}, "graph-gate-membership",
		`e1.30 "docs"`, "bd update e1.30 --add-label sp:e1", "bd close e1.30")
	// Closed, it is deliberately dropped. An unlabelled bead that was never
	// in the gate's tree is not this repair's doing.
	lost = `{"root":"e1","lost":[{"id":"e1.99","title":"never in the tree"}]}`
	acceptAt(t, h, run, "lintRepair", gateRepairOut{Summary: "re-pointed the client; closed e1.30"})
	h.next(run)
	if st := h.status(run); st.Terminal != "lintDone" {
		t.Fatalf("run at %q (%s), want lintDone after the repair", st.Terminal, st.Cause)
	}
}

// The membership script lists an open bead whose parent chain reaches the
// root and which lacks the root's label; a closed one, a labelled one, one
// outside the root and the root itself are not listed.
func TestGateMembersScript(t *testing.T) {
	dir := t.TempDir()
	stub := `#!/usr/bin/env bash
[ "$1" = list ] || exit 2
cat <<'JSON'
[{"id":"e1","issue_type":"epic","status":"open","labels":["sp:e1"]},
 {"id":"e1.1","title":"kept","status":"open","parent":"e1","labels":["sp:e1"]},
 {"id":"e1.2","title":"lost","status":"open","parent":"e1","labels":[]},
 {"id":"e1.3","title":"sub","status":"open","parent":"e1","labels":["sp:e1"]},
 {"id":"e1.3.1","title":"lost below","status":"in_progress","labels":["other"],"dependencies":[{"depends_on_id":"e1.3","type":"parent-child"}]},
 {"id":"e1.4","title":"closed","status":"closed","parent":"e1","labels":[]},
 {"id":"x.1","title":"elsewhere","status":"open","parent":"x","labels":[]},
 {"id":"loop.a","title":"cycle","status":"open","parent":"loop.b"},
 {"id":"loop.b","title":"cycle","status":"open","parent":"loop.a"}]
JSON
`
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", gateMembersScript, "graph-gate-members", "e1")
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), `{"root":"e1","lost":[{"id":"e1.2","title":"lost"},{"id":"e1.3.1","title":"lost below"}]}`; got != want {
		t.Fatalf("members %s\nwant    %s", got, want)
	}
}
