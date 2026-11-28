package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The vendor-terra-rerun redirect (sw-tu03): the grade kept the .4 update
// and replaced the anchor task, its edges and the .1 update with one
// mechanism. Its realisation reverses .2/.3 -> .1, so the revision updates
// three tasks and changes four edges. The partition's form allows it: the
// revision is graded again, not counted.
func TestScopeRedirectAdmitsTheVendorRevision(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("testdata/sw-tu03-vendor-redirect.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Prior     designGraphPlan     `json:"prior"`
		Partition ScopeGradePartition `json:"partition"`
		Revision  designGraphPlan     `json:"revision"`
	}
	if err := json.Unmarshal(raw, &fixture); err != nil {
		t.Fatal(err)
	}
	redirect := designGraphRedirect{Prior: fixture.Prior, Receipt: ScopeGradeReceipt{Route: "redirect", Partition: &fixture.Partition}}
	if err := checkGraphRedirect(redirect, fixture.Revision); err != nil {
		t.Fatalf("the run's revision was refused: %v", err)
	}
	// The partition's form still holds.
	changed := fixture.Revision
	changed.Ops = slices.Clone(changed.Ops)
	for i, op := range changed.Ops {
		if graphOperationID(op) == "update-task:ev1c308b-8yi.4" {
			op.Behavior += " (changed)"
			changed.Ops[i] = op
		}
	}
	if err := checkGraphRedirect(redirect, changed); err == nil || !strings.Contains(err.Error(), "changed kept operation") {
		t.Fatalf("a changed kept operation = %v, want refused", err)
	}
	if err := checkGraphRedirect(redirect, fixture.Prior); err == nil {
		t.Fatal("the unrevised proposal was admitted")
	}
	// Two replaced operations under one replacement are two revisions of
	// one mechanism, with or without groups.
	op := func(id, behavior string) designGraphOp {
		return designGraphOp{Kind: "update-task", ID: id, Behavior: behavior}
	}
	prior := designGraphPlan{Ops: []designGraphOp{op("e.1", "keep"), op("e.2", "grade"), op("e.3", "verify")}}
	next := designGraphPlan{Ops: []designGraphOp{op("e.1", "keep"), op("e.2", "narrow grade"), op("e.3", "narrow verify")}}
	single := ScopeGradePartition{Kept: []string{"update-task:e.1"}, Replaced: []string{"update-task:e.2", "update-task:e.3"}, Replacement: "Narrow.", DirectCheck: "Check."}
	if err := checkGraphRedirect(designGraphRedirect{Prior: prior, Receipt: ScopeGradeReceipt{Partition: &single}}, next); err != nil {
		t.Fatalf("one replacement refused its two revised operations: %v", err)
	}
	fix := func(entry, change string) plannedFix { return plannedFix{Entry: entry, Change: change} }
	priorFix := fixPlan{Fixes: []plannedFix{fix("F1", "a"), fix("F2", "b"), fix("F3", "c")}}
	nextFix := fixPlan{Fixes: []plannedFix{fix("F1", "a"), fix("F2", "b2"), fix("F3", "c2")}}
	local := ScopeGradePartition{Kept: []string{"F1"}, Replaced: []string{"F2", "F3"}, Replacement: "Narrow.", DirectCheck: "Check."}
	if _, err := checkLocalFixScopeRedirect(localFixScopeRedirect{Prior: priorFix, Partition: &local}, nextFix); err != nil {
		t.Fatalf("one local replacement refused its two revised fixes: %v", err)
	}
}

// keepScenario is a repair under scope grading whose spent state has no step
// back: a refused revision ends at Gap (the recorded gap) or, when nothing
// was kept, at Stopped.
type keepScenario struct {
	tree      []map[string]any
	prior     []designGraphOp
	partition *ScopeGradePartition
	// after is the tree once the kept writes applied.
	after []map[string]any
}

type keepResult struct {
	terminal string
	writes   []string
	record   scopeGateOutput
	ledger   string
	route    []string
}

func runKeepScenario(t *testing.T, s keepScenario) keepResult {
	t.Helper()
	type KeepOpen struct{}
	type KeepFix struct{}
	type KeepSpent struct{}
	type Reviewed struct{}
	type Gap struct{}
	type Stopped struct{}
	d := wf.New("scope-keep-test")
	obs := gateTreeObs("e1")
	open := wf.NewCompute[KeepOpen](d, func(c wf.Ctx) (trackerBaseline, error) {
		tree, err := readGateTree(c, obs)
		if err != nil {
			return trackerBaseline{}, err
		}
		return scopedTrackerBaseline(tree), nil
	}).Observes(obs)
	stop := wf.NewTerminal[Stopped](d, wf.Stopped)
	reviewed := wf.NewTerminal[Reviewed](d, wf.Success)
	gap := wf.NewTerminal[Gap](d, wf.Success)
	scope := designGraphScope{Enabled: func(wf.Ctx) bool { return true }, Worktree: "{integrationWorktree}",
		PersonRequest: func(wf.Ctx) string { return "Order the tasks by what they consume." }}
	route := newGateRoute(d, "root", "ledger.md", "keepEntries", stop)
	route.Scope = scope
	route = route.withKeep()
	spent := gateSpentState[KeepSpent](graphGate, d, "e1", route, gap, "KeepSpent")
	plan := designPlanScope{Epic: "e1", Graph: scope, Stop: stop, Keep: route.Keep, Gate: graphGate,
		Baseline: func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, open) },
		Parent:   func(wf.Ctx) string { return "e1" }}
	repair := repairState[KeepFix](d, "KeepFix", reviewed, spent, d.Counter("keepRound"), nil, plan, "Repair the tree.",
		"repair failed twice", "repaired: fresh review", func(designPlan, wf.Ctx) []wf.Effect { return nil }, nil)
	open.ThenTo(repair, "repair the tree")

	w := designWorld()
	replay := &scopeReplay{head: "headsha", routes: map[string][]string{"KeepFix": {"redirect"}},
		partition: map[string]*ScopeGradePartition{"KeepFix": s.partition}}
	written := false
	var res keepResult
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(desc wf.ObservationDesc) (json.RawMessage, bool) {
			if raw, ok := replay.read(desc); ok {
				return raw, true
			}
			tree := s.tree
			if written {
				tree = s.after
			}
			if raw, ok := gateRead(desc, tree...); ok {
				return raw, true
			}
			return next(desc)
		}
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		key := fmt.Sprint(e.Key)
		if strings.Contains(key, "scope-graph") {
			written = true
			res.writes = append(res.writes, key)
		}
		all, _ := json.Marshal(e.Args)
		if strings.Contains(string(all), ".unapplied.json") {
			stdin, _ := e.Args["stdin"].(string)
			raw, _ := base64.StdEncoding.DecodeString(stdin)
			_ = json.Unmarshal(raw, &res.record)
		}
		if argv := argvStrings(e.Args["argv"]); len(argv) > 3 && argv[3] == "promo-ledger" {
			body, _ := base64.StdEncoding.DecodeString(argv[len(argv)-1])
			res.ledger += string(body)
		}
	})
	revision := slices.Clone(s.prior) // unrevised: the redirect check refuses it twice
	tr := wftest.New(d, wftest.WithTB(t), wftest.WithWorld(w), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(map[string]string{
		"records": t.TempDir(), "workdir": ".", "integrationWorktree": ".", "slug": "keep",
		HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: "",
	})).Run(wftest.SubmitAt("KeepFix", designPlan{EpicID: "e1", Operations: s.prior}),
		wftest.SubmitAt("KeepFix", designPlan{EpicID: "e1", Operations: revision}),
		wftest.SubmitAt("KeepFix", designPlan{EpicID: "e1", Operations: revision}))
	res.terminal, res.route = tr.Terminal(), tr.Route()
	return res
}

func keepTask(id string, extra map[string]any) map[string]any {
	row := map[string]any{"id": id, "title": id, "status": "open", "issue_type": "task", "parent": "e1", "labels": []string{"sp:e1"},
		"metadata": map[string]any{"sp_size": leafSizeForTest()}}
	for k, v := range extra {
		row[k] = v
	}
	return row
}

func keepDep(from, to, artifact string) designGraphOp {
	return designGraphOp{Kind: "add-dependency", ID: from, Endpoint: to, Artifact: artifact, Behavior: "orders " + from + " after " + to,
		Obligation: &Obligation{Requirement: "R1", Failure: from + " runs first", DirectCheck: "run " + from + " after " + to}}
}

// A refused revision proceeds with what the grade kept: the kept operations
// are written, the replaced ones are not, the record holds them open, and
// the spent state takes its ordinary route.
func TestScopeKeepWritesTheKeptOperations(t *testing.T) {
	t.Parallel()
	producer := keepTask("e1.1", map[string]any{"metadata": map[string]any{"sp_size": leafSizeForTest(), "sp_owns": []string{"api"}}})
	kept, replaced := keepDep("e1.2", "e1.1", "api"), keepDep("e1.3", "e1.1", "api")
	res := runKeepScenario(t, keepScenario{
		tree:  []map[string]any{producer, keepTask("e1.2", nil), keepTask("e1.3", nil)},
		prior: []designGraphOp{kept, replaced},
		partition: &ScopeGradePartition{Kept: []string{graphOperationID(kept)}, Replaced: []string{graphOperationID(replaced)},
			Replacement: "Order e1.3 by its own producer.", DirectCheck: "Run e1.3 after its producer."},
		after: []map[string]any{producer, keepTask("e1.2", map[string]any{
			"description":  "blocked-by e1.1: consumes api",
			"dependencies": []map[string]string{{"type": "blocks", "depends_on_id": "e1.1"}}}), keepTask("e1.3", nil)},
	})
	if res.terminal != "Gap" {
		t.Fatalf("terminal = %s, want Gap: %v", res.terminal, res.route)
	}
	if len(res.writes) != 1 || !strings.Contains(res.writes[0], graphOperationID(kept)) {
		t.Fatalf("writes = %v, want only the kept %s", res.writes, graphOperationID(kept))
	}
	if !slices.Contains(res.route, "ScopeKeptReadBack[KeepSpent]") {
		t.Errorf("the kept writes were not read back: %v", res.route)
	}
	if res.record.Reason != scopeGraphKeptReason || len(res.record.Receipt.Open) != 1 || res.record.Receipt.Open[0].ID != graphOperationID(replaced) {
		t.Errorf("open record = %+v, want the replaced operation open", res.record)
	}
	if !strings.Contains(res.ledger, "wrote the kept operations "+graphOperationID(kept)) {
		t.Errorf("the ledger entry does not say what was written: %s", res.ledger)
	}
}

// Kept operations that are not a valid graph on their own (here an edge to
// the task only the replaced work creates) are not written: the whole
// proposal is recorded open and the design goes on.
func TestScopeKeepRecordsAnInvalidKeptSubsetOpen(t *testing.T) {
	t.Parallel()
	create := designGraphOp{Kind: "create-task", ID: "e1.9", Parent: "e1", Behavior: "adds the producer",
		Item: &designGraphTask{Title: "producer", Description: "Deliverable: provide api.\nAcceptance:\n- [ ] api exists.", Size: leafSizeForTest(), Owns: []string{"api"}}}
	kept := keepDep("e1.2", "e1.9", "api")
	res := runKeepScenario(t, keepScenario{
		tree:  []map[string]any{keepTask("e1.2", nil)},
		prior: []designGraphOp{create, kept},
		partition: &ScopeGradePartition{Kept: []string{graphOperationID(kept)}, Replaced: []string{graphOperationID(create)},
			Replacement: "Use the existing producer.", DirectCheck: "Run e1.2 after the producer."},
	})
	if res.terminal != "Gap" {
		t.Fatalf("terminal = %s, want Gap: %v", res.terminal, res.route)
	}
	if len(res.writes) != 0 {
		t.Fatalf("an invalid kept subset was written: %v", res.writes)
	}
	ids := []string{}
	for _, open := range res.record.Receipt.Open {
		ids = append(ids, open.ID)
	}
	slices.Sort(ids)
	if res.record.Reason != scopeGraphUnwrittenReason || !slices.Equal(ids, []string{graphOperationID(kept), graphOperationID(create)}) {
		t.Errorf("open record = %+v, want the whole proposal open", res.record)
	}
}

// A grade that kept nothing still stops the design: nothing is in scope.
func TestScopeKeepStopsWhenNothingIsKept(t *testing.T) {
	t.Parallel()
	producer := keepTask("e1.1", map[string]any{"metadata": map[string]any{"sp_size": leafSizeForTest(), "sp_owns": []string{"api"}}})
	a, b := keepDep("e1.2", "e1.1", "api"), keepDep("e1.3", "e1.1", "api")
	res := runKeepScenario(t, keepScenario{
		tree:  []map[string]any{producer, keepTask("e1.2", nil), keepTask("e1.3", nil)},
		prior: []designGraphOp{a, b},
		partition: &ScopeGradePartition{Replaced: []string{graphOperationID(a), graphOperationID(b)},
			Replacement: "Order by the real producers.", DirectCheck: "Run each after its producer."},
	})
	if res.terminal != "Stopped" || len(res.writes) != 0 || !slices.Contains(res.route, "KeepSpent") {
		t.Fatalf("terminal = %s, writes %v; want Stopped with nothing written: %v", res.terminal, res.writes, res.route)
	}
}
