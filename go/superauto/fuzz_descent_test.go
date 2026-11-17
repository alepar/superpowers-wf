package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// This is a minimized mutation witness for hermes-ds 2b, not an execution of
// its mixed-version historical pins (client275ed2ca/engine0f514f9). Journal
// 345/415/484 accepted successive one-child copies of Buffer methods. The
// historical depth-five promotion never completed; this synthetic seed does.
// Removing only no-progress must let real local S1 passes descend repeatedly.
func TestFuzzDescentNoProgressMutation(t *testing.T) {
	// Pinned before the seam was added (re-pinned for the recovery offer,
	// loud-failures B2, and for the Blocked routes folded into the
	// definition default, C4, tracker repairs, graph-gate E2, the engine
	// asset binding, and typed path templates): the seam leaves the
	// production definition as it was.
	if got := localDesign().Def().Hash(); got != "sha256:f778160dde271953" {
		t.Fatalf("local design hash %s, want the pre-seam sha256:f778160dde271953", got)
	}
	config := descentFuzzConfig(t)
	fixed := wftest.Fuzz(descentFuzzFactory(t, false, descendDepthCap), config)
	if fixed.Finding != nil {
		t.Fatalf("guarded seed: %s", fixed)
	}
	if len(fixed.Refusals) == 0 || !strings.Contains(strings.Join(fixed.Refusals[0].Reasons, "\n"), "gate: no-progress") {
		t.Fatalf("first local copy was not refused by the real gate: %s", fixed)
	}
	if got := descentAdmissions(t, fixed); !slices.Equal(got, []int{1}) {
		t.Fatalf("guard admitted depths %v, want only [1]", got)
	}
	if promotes, clears := descentEffects(t, fixed); promotes != 0 || clears != 0 {
		t.Fatalf("refused copy caused %d promotions and %d marker clears", promotes, clears)
	}
	// The descent ends by no-progress plus the depth cap (plan E3). With
	// no-progress removed the cap alone still bounds it: the descent stops
	// at the cap with the declined promotion recorded.
	capped := wftest.Fuzz(descentFuzzFactory(t, true, descendDepthCap), config)
	if capped.Finding != nil {
		t.Fatalf("the depth cap did not bound the descent: %s", capped)
	}
	if got := descentAdmissions(t, capped); !slices.Equal(got, []int{1, 2, 3, 4}) {
		t.Fatalf("capped mutant admitted depths %v, want [1 2 3 4]", got)
	}
	// With both guards lifted the driver finds the unbounded descent.
	mutated := wftest.Fuzz(descentFuzzFactory(t, true, 1<<20), config)
	if mutated.Finding == nil || mutated.Finding.Rule != "loops-unbounded" {
		t.Fatalf("removing no-progress did not expose bounded repeated descent: %s", mutated)
	}
	if len(mutated.Refusals) != 0 || mutated.Agents <= config.MaxSteps {
		t.Fatalf("mutation stopped before repeating valid local passes beyond the old global bound: %s", mutated)
	}
	depths := descentAdmissions(t, mutated)
	if len(depths) <= descendDepthCap {
		t.Fatalf("mutant did not descend beyond the production cap: %v", depths)
	}
	for i, depth := range depths {
		if depth != i+1 {
			t.Fatalf("mutant descent skipped or repeated a depth: %v", depths)
		}
	}
	if promotes, clears := descentEffects(t, mutated); promotes <= descendDepthCap || clears != promotes {
		t.Fatalf("repeated descent caused %d promotions and %d marker clears", promotes, clears)
	}
}

func descentEffects(t *testing.T, result *wftest.FuzzResult) (promotes, clears int) {
	t.Helper()
	for _, record := range result.Trace.Journal() {
		if record.Kind != wf.JournalEffectIntent {
			continue
		}
		var intent wf.EffectIntentData
		if err := json.Unmarshal(record.Data, &intent); err != nil {
			t.Fatal(err)
		}
		if intent.Effect.Adapter != "shell" {
			continue
		}
		var argv []string
		raw, _ := json.Marshal(intent.Effect.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if len(argv) < 5 || argv[0] != "bd" || argv[1] != "update" {
			continue
		}
		if argv[3] == "-t" && argv[4] == "epic" {
			promotes++
		}
		if argv[3] == "--remove-label" && argv[4] == "sp:needs-design" {
			clears++
		}
	}
	return
}

func descentFuzzConfig(t *testing.T) wftest.FuzzConfig {
	t.Helper()
	config := wftest.FuzzConfig{Seed: 2002, MaxSteps: 20}
	// Keep the hostile copy valid until the parent exhausts its own bound.
	// Each local child gets an independent budget; a fixed 20-action prefix
	// would fall through to random schema output before testing the cycle.
	// The engine allows 32 journal records per step for each instance.
	// Every descent records a parent spawn, so this many complete passes
	// covers the parent journal budget even though its children keep settling.
	for depth := 1; depth <= config.MaxSteps*32+1; depth++ {
		id := "e1" + strings.Repeat(".1", depth)
		for _, output := range []any{
			brainstormOut{Spec: Spec{Goal: "Buffer methods"}},
			keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends Buffer."},
			designPlan{EpicID: id},
			promoOut{Status: promoComplete, Promoted: []string{id + ".1"}},
		} {
			raw, err := json.Marshal(output)
			if err != nil {
				t.Fatal(err)
			}
			// Outputs follow the hostile agent's script, independent of what
			// state is offered after the guard refuses the first copy.
			config.Prefix = append(config.Prefix, wftest.FuzzAction{Kind: wftest.FuzzSubmit, Output: raw})
		}
	}
	return config
}

func descentAdmissions(t *testing.T, result *wftest.FuzzResult) []int {
	t.Helper()
	var depths []int
	for _, record := range result.Trace.Journal() {
		if record.Kind != wf.JournalChildSpawned {
			continue
		}
		var spawn wf.ChildSpawnedData
		if err := json.Unmarshal(record.Data, &spawn); err != nil {
			t.Fatal(err)
		}
		if spawn.Def != "design-local-s1" {
			continue
		}
		var input LocalDesignInput
		if err := result.Trace.DecodeValue(spawn.Input, &input); err != nil {
			t.Fatal(err)
		}
		depths = append(depths, input.LocalDepth)
	}
	return depths
}

func descentFuzzFactory(t *testing.T, removeNoProgress bool, depthCap int) func() *wftest.Sim {
	t.Helper()
	return func() *wftest.Sim {
		// Start after root promotion. Only the local-copy rule is under test;
		// symbolic ownership avoids the separate single-file promotion guard.
		tree := []cursorIssue{
			epic("e1", "", 0, 0, "sp:e1"),
			epic("e1.1", "e1", 1, 1, "sp:e1", "sp:needs-design"),
			{ID: "e1.2", Parent: "e1", Type: "task", Status: "open", Labels: []string{"sp:e1"}},
		}
		bin, data := cursorStubBD(t, "e1", tree)
		active, filed := "", false
		rows := func() []map[string]any {
			out := make([]map[string]any, 0, len(tree))
			for _, issue := range tree {
				row := issue.json()
				row["title"] = "Buffer methods"
				if issue.ID != "e1" && issue.ID != "e1.2" {
					metadata, _ := row["metadata"].(map[string]any)
					if metadata == nil {
						metadata = map[string]any{}
					}
					metadata[metaOwns] = []string{"Buffer methods"}
					row["metadata"] = metadata
				}
				out = append(out, row)
			}
			return out
		}
		world := wftest.NewWorld()
		wftest.OnRead(world, func(desc wf.ObservationDesc) (json.RawMessage, bool) {
			if gateReadArgs(desc) != nil {
				// The writer files one same-boundary child before its first
				// submission-scoped gate observation. It stays filed on retry.
				if !filed {
					tree = append(tree, cursorIssue{ID: active + ".1", Parent: active, Type: "task", Status: "open", Labels: []string{"sp:e1"}})
					filed = true
				}
				return gateRead(desc, rows()...)
			}
			if desc.Adapter == "bd" && desc.Op == "list" {
				issues := make([]bd.Issue, 0, len(tree))
				for _, issue := range tree {
					issues = append(issues, bd.Issue{ID: issue.ID, Parent: issue.Parent, Type: issue.Type, Status: bd.Open, Labels: issue.Labels})
				}
				raw, _ := json.Marshal(issues)
				return raw, true
			}
			var argv []string
			raw, _ := json.Marshal(desc.Args["argv"])
			_ = json.Unmarshal(raw, &argv)
			if desc.Adapter == "shell" && len(argv) > 3 && argv[3] == "descent-fuzz-cursor" {
				raw, _ = json.Marshal(rows())
				if err := os.WriteFile(filepath.Join(data, "list.json"), raw, 0600); err != nil {
					t.Fatal(err)
				}
				// This wrapper isolates no-progress from scope policy. Raise
				// thresholds explicitly rather than forging tripwire output.
				line, stderr, code := runCursor(t, bin, data, "e1", true, "e1", "100", "100")
				if code != 0 {
					t.Fatalf("cursor: %d %s", code, stderr)
				}
				active, filed = strings.Fields(line)[1], false
				payload, _ := json.Marshal([]map[string]any{{"id": active}})
				raw, _ = json.Marshal(shell.Result{Stdout: line + string(payload)})
				return raw, true
			}
			return designScriptReads(desc)
		})
		wftest.OnApply(world, func(effect wf.ExternalEffect) {
			if effect.Adapter != "shell" || effect.Op != "run" {
				return
			}
			var argv []string
			raw, _ := json.Marshal(effect.Args["argv"])
			_ = json.Unmarshal(raw, &argv)
			if len(argv) < 5 || argv[0] != "bd" || argv[1] != "update" {
				return
			}
			for i := range tree {
				if tree[i].ID != argv[2] {
					continue
				}
				if argv[3] == "-t" && argv[4] == "epic" {
					tree[i].Type = "epic"
					tree[i].Labels = []string{"sp:e1", "sp:needs-design"}
					for _, arg := range argv {
						if strings.HasPrefix(arg, "sp_depth=") {
							_, _ = fmt.Sscanf(arg, "sp_depth=%d", &tree[i].Depth)
						}
						if strings.HasPrefix(arg, "sp_order=") {
							_, _ = fmt.Sscanf(arg, "sp_order=%d", &tree[i].Order)
						}
					}
				}
				if argv[3] == "--remove-label" && argv[4] == "sp:needs-design" {
					tree[i].Labels = []string{"sp:e1"}
				}
			}
		})
		gate := graphGate
		if removeNoProgress {
			gate = func(tree gateTree) []gateFinding {
				return slices.DeleteFunc(graphGate(tree), func(f gateFinding) bool { return f.Kind == gateNoProgress })
			}
		}
		child := buildLocalDesign(gate, depthCap)
		return wftest.New(descentFuzzHarness(child), wftest.WithWorld(world), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(map[string]string{
			"records": "/records", "workdir": "/wt",
			NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "",
		}))
	}
}

// The wrapper repeats the production local child using the real cursor and
// admission parser. Root coverage, root promotion and human scope policy are
// outside this local-copy mutation proof.
func descentFuzzHarness(child wf.Child[LocalDesignInput, LocalDesignResult]) *wf.Def {
	d := wf.New("descent-fuzz")
	type Cursor struct{}
	type Descend struct{}
	type Stopped struct{}
	type Done struct{}
	cursorObs := shell.Observe(shell.Run("bash", "-c", localCursorScript, "descent-fuzz-cursor"))
	listObs := bd.ListByLabel("sp:e1")
	cursor := wf.NewCompute[Cursor, localDesignSelection](d, func(ctx wf.Ctx) (localDesignSelection, error) {
		result, err := wf.Observed(ctx, cursorObs)
		if err != nil {
			return localDesignSelection{}, err
		}
		tree, err := wf.Observed(ctx, listObs)
		if err != nil {
			return localDesignSelection{}, err
		}
		return readLocalSelection(result.Stdout, DesignInput{Options: Options{Autonomous: true}, IntegrationWorktree: "/wt"}, "e1", wf.Ref[Spec]{Path: "docs/root-design.md"}, tree)
	}).Observes(cursorObs, listObs)
	sub := wf.NewSub[Descend](d, child, func(ctx wf.Ctx) LocalDesignInput { return wf.ComputedOf(ctx, cursor).Local })
	stop := wf.NewTerminal[Stopped](d, wf.Stopped)
	done := wf.NewTerminal[Done](d, wf.Success)
	next := cursor.To(sub, "selected local epic")
	settled := cursor.To(done, "tree settled")
	cursor.Route(func(out localDesignSelection, _ wf.Ctx) wf.Edge[Cursor] {
		if out.Status == descendDone {
			return settled
		}
		return next
	}, next, settled)
	sub.Exits(wf.OnExit[LocalDesignComplete](sub.To(cursor, "re-query after local completion")), wf.OnExit[LocalDesignStopped](sub.To(stop, "local design refused or failed")))
	return d
}
