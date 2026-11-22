package superauto

import (
	"encoding/json"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Minimized from hermes-ds rung3 (engine1ddc028/client6c59bb20), journal
// 95-117. Promoting an owner to an epic loses the consumer's producer at G1.
// This executes current production definitions, not a recorded route stub.
func promotionStopSeed(t *testing.T) (func() *wftest.Sim, wftest.FuzzConfig) {
	t.Helper()
	root, err := filepath.Abs("../../skills")
	if err != nil {
		t.Fatal(err)
	}
	factory := func() *wftest.Sim {
		r := newTopRun(t)
		r.skills = root
		// run.md as the stop reads it: still in design, with the epic Decompose filed.
		wftest.Set(r.world, demoLineRead("phase"), shell.Result{Stdout: "design\n"})
		wftest.Set(r.world, demoLineRead("epic"), shell.Result{Stdout: "e1\n"})
		tree := []map[string]any{
			dumpBead("e1.1", "detector", meta(metaOwns, "ColorDetector"), func(b map[string]any) { b["metadata"].(map[string]any)[metaSize] = promotedSizeForTest() }),
			dumpBead("e1.2", "scene", meta(metaConsumes, "ColorDetector"), blocks("e1.1")),
		}
		gateOnRead(r.world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if gateReadArgs(d) != nil {
				return gateRead(d, tree...)
			}
			// The epic's beads as bd list reports them, from the same tree.
			if d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:e1" {
				var issues []bd.Issue
				for _, row := range tree {
					labels, _ := row["labels"].([]string)
					issues = append(issues, bd.Issue{ID: row["id"].(string), Title: row["title"].(string), Type: fmt.Sprint(row["issue_type"]), Status: bd.Open, Labels: labels})
				}
				raw, _ := json.Marshal(issues)
				return raw, true
			}
			return designScriptReads(d)
		})
		wftest.OnApply(r.world, func(e wf.ExternalEffect) {
			if e.Adapter != "shell" || e.Op != "run" {
				return
			}
			argv, _ := json.Marshal(e.Args["argv"])
			text := string(argv)
			if strings.Contains(text, "e1.1") && strings.Contains(text, "sp:needs-design") {
				tree[0]["issue_type"] = "epic"
				tree[0]["labels"] = []string{"sp:e1", "sp:needs-design"}
			}
		})
		return wftest.New(Definition(), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithOptions(DefaultOptions()), wftest.WithWorld(r.world))
	}
	// This is a current-schema synthetic witness of the historical graph,
	// not a mutation of the kept outputs. Declare the scope used to promote
	// the owner and persist the identical declarations in the tracker above.
	o := &Obligation{Requirement: "color detection in the fixture", Failure: "the planned scene has no way to detect color without its detector", DirectCheck: "walked the planned scene test"}
	decomposition, err := json.Marshal(designPlan{EpicID: "e1",
		Edges: []graphEdge{{Dependent: "e1.2", Blocker: "e1.1", Artifact: "ColorDetector", Obligation: o}}, Items: []WorkItem{
			{ID: "e1.1", Obligation: o, Title: "detector", Owns: []string{"ColorDetector"}, Size: promotedSizeForTest()},
			{ID: "e1.2", Obligation: o, Title: "scene", Consumes: []string{"ColorDetector"}, BlockedBy: []string{"detector"}, Size: leafSizeForTest()},
		}})
	if err != nil {
		t.Fatal(err)
	}
	// The witness is the promotion stop at PromoGated, four actions in. The
	// walk is capped inside design: past coverage it reaches the graph pass,
	// the roasts and the code phase, whose worlds this seed does not hold.
	// It used to end early by accident, when CoverageScope stopped the run on
	// a malformed scope subject that CoverageApply now refuses and retries.
	config := wftest.FuzzConfig{Seed: 3001, MaxSteps: 20, Prefix: []wftest.FuzzAction{
		{State: "RootBrainstorm", Kind: wftest.FuzzSubmit, Output: json.RawMessage(`{"spec":{"path":"docs/superpowers/specs/demo/demo-design.md","goal":"demo goal"}}`)},
		{State: "KeyAbs", Kind: wftest.FuzzSubmit, Output: json.RawMessage(`{"keyAbstractions":"## Key abstractions\n\nNo new abstractions; extends demo."}`)},
		{State: "Decompose", Kind: wftest.FuzzSubmit, Output: decomposition},
		{State: "PromoReview", Kind: wftest.FuzzSubmit, Output: json.RawMessage(`{"status":"complete","rows":[{"id":"e1.1","verdict":"promote","test":"size","reason":"detector and probe","obligation":{"requirement":"color detection in the fixture","failure":"the single leaf cannot own both independently checked stages","directCheck":"checked the leaf size against the scenario"}},{"id":"e1.2","verdict":"leaf","test":"none","reason":"one scene feature"}],"issues":[]}`)},
	}}
	return factory, config
}

// Since graph gate D1/D2 (client e23b745d), this minimized synthetic witness
// must pass PromoGated. Its four outputs use the current size contract; the
// historical graph is retained, and the kept source outputs are untouched.
func TestFuzzRung3PromotionStop(t *testing.T) {
	factory, config := promotionStopSeed(t)
	result := wftest.Fuzz(factory, config)
	if result.Finding != nil {
		t.Fatal(result.Minimize(factory).String())
	}
	if result.Agents < 4 {
		t.Fatalf("seed did not submit all four synthetic graph witness outputs: %s", result)
	}
	passed := false
	for _, r := range result.Trace.Journal() {
		var tr wf.TransitionData
		if r.Kind != wf.JournalTransition || r.State != "PromoGated" || json.Unmarshal(r.Data, &tr) != nil {
			continue
		}
		if tr.To == "DesignStopped" {
			t.Fatalf("promotion gate still stops the run: %s", result)
		}
		passed = true
	}
	if !passed {
		t.Fatalf("seed never left PromoGated: %s", result)
	}
}

// Phase3 roast exposed ended-without-done units. Exercise that same engine
// recovery on an actual roast-entry unit, through a real Claude transcript,
// before the ordinary stall deadline; this is a minimized protocol regression.
func TestFuzzPhase3EndedRoastUnitIsReoffered(t *testing.T) {
	dir := t.TempDir()
	factory := func() *wftest.Sim {
		r := newRoastRunIn(t, dir, settledByFix(designInput(2), designRoundKey), []string{"premortem"}, readyOK, false)
		return wftest.New(roastHarness(r.in), wftest.WithAssets(r.skills), wftest.WithParams(map[string]string{"slug": roastTestSlug, "runTag": "tag1", "coordinatorSource": "none: test run", "records": "records", "workdir": ".", "integrationWorktree": ".", "base": "main"}), wftest.WithWorld(r.world))
	}
	result := wftest.Fuzz(factory, wftest.FuzzConfig{Seed: 3003, MaxSteps: 16, Prefix: []wftest.FuzzAction{
		{State: "RoastTriage", Kind: wftest.FuzzEndedWithoutDone},
		{State: "RoastTriage", Kind: wftest.FuzzRecover, Output: json.RawMessage(`"restart"`)}, // F1: the coordinator restarts it
		{State: "RoastTriage", Kind: wftest.FuzzBlocked},
	}})
	if result.Finding != nil || result.Agents < 2 || result.Status.Running != 0 || !result.ReplayEqual {
		t.Fatalf("ended roast recovery: %s", result)
	}
	ended := 0
	for _, record := range result.Trace.Journal() {
		if record.Kind != wf.JournalDegraded {
			continue
		}
		var data wf.DegradedData
		if err := json.Unmarshal(record.Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.Kind == wf.DegradedRecovery && data.Action == "restart: offered again" && data.Cause != "" {
			ended++
		}
	}
	if ended != 1 {
		t.Fatalf("want one ended recovery, got %d: %s", ended, result)
	}
}
