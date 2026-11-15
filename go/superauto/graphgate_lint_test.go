package superauto

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The graph gate's lint (plan A4): no tree write reaches the rest of the run
// without passing the gate. A tree write is an edge effect that files a task,
// adds an edge, supersedes a bead or promotes one; an agent writes the tree
// when its prompt tells it to run those bd commands.

// treeWriteEffect reports whether the effect (as the def view renders it)
// writes the task tree. bd.close is not one: closing a task is Code finishing
// it, and close-as-superseded is bd.supersede. Not tree writes either: the root epic itself (KeyAbs files it
// before the tree exists), and Code's blocker bead and the edge that holds a
// task on it, which are off the tree (no parent, label `blocker`) and are how
// a held task waits, not a change to the plan.
func treeWriteEffect(e string) bool {
	for _, p := range []string{"bd.create key=bd/design-root/", "bd.create key=bd/blocker/", "bd.dep_add key=blocker-edge/"} {
		if strings.HasPrefix(e, p) {
			return false
		}
	}
	for _, p := range []string{"bd.create ", "bd.dep_add ", "bd.supersede ", "shell.run key=promote/", "shell.run key=local-promote/"} {
		if strings.HasPrefix(e, p) {
			return true
		}
	}
	// A write of a bead's facts changes what the gate checks.
	return strings.HasPrefix(e, "shell.run ") && strings.Contains(e, `"--set-metadata", "`+metaOwns+`=`)
}

func treeWrites(e wf.EdgeView) bool { return slices.ContainsFunc(e.Effects, treeWriteEffect) }

// reachesGate reports whether entering state to passes a graph gate before
// anything but an edge check or a further tree writer runs.
func reachesGate(states []wf.StateView, to string, seen map[string]bool) bool {
	if seen[to] {
		return false
	}
	seen[to] = true
	i := slices.IndexFunc(states, func(s wf.StateView) bool { return s.Name == to })
	if i < 0 {
		return false
	}
	s := states[i]
	switch {
	case isGraphGate(s):
		return true
	}
	// A further writer (the wiring after a filing) passes the gate for both
	// when every way on writes the tree and reaches it. Fallback edges (a
	// retry exhausted) go to stops.
	any := false
	for _, e := range s.Edges {
		if e.Fallback != "" || e.Class != "" {
			continue
		}
		if !treeWrites(e) || !reachesGate(states, e.To, seen) {
			return false
		}
		any = true
	}
	return any
}

// gatedEdgeRule is the lint over one def's states: every edge with a tree
// write, out of a state that does not gate its own submission, reaches a
// graph gate. It returns the offending edges.
func gatedEdgeRule(v wf.DefView) []string {
	var bad []string
	for _, s := range v.States {
		if slices.Contains(s.Checks, "graph-gate") || declaredOnlyWriters[v.Name+"/"+s.Name] {
			continue // an agent writer refused in place
		}
		for _, e := range s.Edges {
			if treeWrites(e) && !reachesGate(v.States, e.To, map[string]bool{}) {
				bad = append(bad, edgeKey(v.Name, s, e)+" -> "+e.To)
			}
		}
	}
	return bad
}

// gateEndsRunRule is the lint of plan D2: no gate placement can end a run.
// Every way out of a graph gate other than its sound edge and its read
// failures (fallback and class edges) is a refusal, and a refusal enters a
// repair: an agent whose output passes the graph gate itself, so only that
// repair's exhaustion can reach a stop.
func gateEndsRunRule(v wf.DefView) []string {
	var bad []string
	for _, s := range v.States {
		if !isGraphGate(s) {
			continue
		}
		for _, e := range s.Edges {
			if e.Fallback != "" || e.Class != "" || e.Label == GraphGateSoundLabel {
				continue
			}
			i := slices.IndexFunc(v.States, func(t wf.StateView) bool { return t.Name == e.To })
			if i < 0 || v.States[i].Kind != "agent" || !slices.Contains(v.States[i].Checks, "graph-gate") {
				bad = append(bad, fmt.Sprintf("lint: gate-ends-run %s/%s edge %q -> %s · a refusal must enter a repair agent carrying the graph-gate check",
					v.Name, s.Name, e.Label, e.To))
			}
		}
	}
	return bad
}

// declaredOnlyWriters carry a tree write on a declared candidate only (for
// render and hash); the edge their route returns writes no bead, and the
// agent that filed the beads is gated in place.
var declaredOnlyWriters = map[string]bool{
	"super-design/DesignFixClaims": true, // the Fix agent files the fix tasks (graph-gate check)
}

// treeWriterPrompt matches a prompt that tells its agent to change the tree.
var treeWriterPrompt = regexp.MustCompile(`bd (create|dep add|dep remove|dep rm|supersede)\b|-t epic\b|--set-metadata '?sp_(owns|consumes|replaces|needs)`)

// notTreeWriters are prompts the pattern matches that do not change the plan
// tree, each with why.
var notTreeWriters = map[string]string{
	"super-code/implementer-prompt.md": "it forbids filing a bead (the run files the blocker)",
	"super-code/planner-prompt.md":     "it names bd create only as an identity rule",
	// The promotion reviewer names `-t epic` as what promotion does; ApplyPromo
	// runs it, and its own check refuses a one-file promotion.
	"super-design/promotion-reviewer-prompt.md": "ApplyPromo promotes, behind PromoGated",
}

func TestGraphGateLint(t *testing.T) {
	root := "../../skills"
	walkDefs(topView(t), func(v wf.DefView) {
		for _, b := range gatedEdgeRule(v) {
			t.Errorf("tree write bypasses the graph gate: %s", b)
		}
		for _, b := range gateEndsRunRule(v) {
			t.Error(b)
		}
		for _, s := range v.States {
			if s.Kind != "agent" || !strings.HasPrefix(s.Prompt, "{skillsRoot}/") {
				continue
			}
			rel := strings.TrimPrefix(s.Prompt, "{skillsRoot}/")
			if _, ok := notTreeWriters[rel]; ok {
				continue
			}
			b, err := os.ReadFile(filepath.Join(root, rel))
			if err != nil {
				t.Fatal(err)
			}
			if treeWriterPrompt.Match(b) && !slices.Contains(s.Checks, "graph-gate") {
				t.Errorf("%s/%s: its prompt %s writes the tree, and it carries no graph-gate check", v.Name, s.Name, rel)
			}
		}
	})
}

// The lint fails on a tree-writing state that bypasses the gate.
func TestGraphGateLintCatchesABypass(t *testing.T) {
	d := wf.New("lint-probe")
	write := wf.NewCompute[lintWrite, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	to := write.To(done, "filed").With(designEffect())
	write.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to }, to)
	bad := gatedEdgeRule(wf.Inspect(d))
	if len(bad) != 1 || !strings.Contains(bad[0], "lint-probe/lintWrite: filed") {
		t.Fatalf("lint = %v, want the bypassing edge", bad)
	}
	d2 := wf.New("lint-probe-gated")
	write2 := wf.NewCompute[lintWrite, bool](d2, func(wf.Ctx) (bool, error) { return true, nil })
	done2 := wf.NewTerminal[lintDone](d2, wf.Success)
	stop2 := wf.NewTerminal[lintStop](d2, wf.Stopped)
	to2 := write2.To(graphGateState[lintGated, lintRepair](d2, "{epicId}", done2, stop2), "filed").With(designEffect())
	write2.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to2 }, to2)
	if bad := gatedEdgeRule(wf.Inspect(d2)); len(bad) != 0 {
		t.Fatalf("lint = %v, want none for a gated writer", bad)
	}
	if bad := gateEndsRunRule(wf.Inspect(d2)); len(bad) != 0 {
		t.Fatalf("stop lint = %v, want none: graphGateState's refusal enters its repair", bad)
	}
}

// D2: the lint fails a gate whose refusal goes straight to a stop.
func TestGraphGateLintCatchesAGateWiredToAStop(t *testing.T) {
	d := wf.New("lint-probe-stop")
	g := wf.NewCompute[lintGated, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	sound, refused := g.To(done, GraphGateSoundLabel), g.To(stop, GraphGateRefusedLabel)
	g.Route(func(ok bool, _ wf.Ctx) wf.Edge[lintGated] {
		if ok {
			return sound
		}
		return refused
	}, sound, refused)
	bad := gateEndsRunRule(wf.Inspect(d))
	want := `lint: gate-ends-run lint-probe-stop/lintGated edge "` + GraphGateRefusedLabel + `" -> lintStop · a refusal must enter a repair agent carrying the graph-gate check`
	if len(bad) != 1 || bad[0] != want {
		t.Fatalf("stop lint = %v, want the gate's refusal into lintStop", bad)
	}
}

type (
	lintWrite  struct{}
	lintGated  struct{}
	lintRepair struct{}
	lintDone   struct{}
	lintStop   struct{}
)

func designEffect() wf.Effect {
	return bd.Create(bd.IssueKey("sp:{epicId}", "t"), designIssueIn("{epicId}", "t", "d", "sp:{epicId}"))
}
