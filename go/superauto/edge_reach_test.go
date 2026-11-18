package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Reachability of agent states for manufactured runs, written to
// testdata/edges/reach-<def>.json by TestEdgeInventoryRegenerate.
//
// For each agent state it finds the cheapest path from the run's start,
// where an edge costs one stub when it is an engine edge no recorded run
// took, in any definition (a command exit, compute, observation or fault the
// world has not been seen to produce). Model edges (agent and gate answers, canned) and engine
// edges seen in recorded runs cost nothing. MaxVisits budget edges need
// loops and are not walked. Child definitions are solved once and composed at
// each Sub or Map; a Sub exit costs what reaching its marker costs in the child.
// The ranking credits each stub edge with the agent states whose cheapest path
// needs it; the seed scripts list that path's steps for the priority targets.

type reachStep struct {
	State string     `json:"state"`
	Edge  string     `json:"edge"`
	Stub  bool       `json:"stub,omitempty"`
	World string     `json:"world,omitempty"`
	Step  *edgeStepV `json:"step,omitempty"`
}

type reachLabel struct {
	cost  int
	steps []reachStep
}

func (l reachLabel) then(more ...reachStep) reachLabel {
	steps := make([]reachStep, 0, len(l.steps)+len(more))
	steps = append(append(steps, l.steps...), more...)
	cost := l.cost
	for _, s := range more {
		if s.Stub {
			cost++
		}
	}
	return reachLabel{cost, steps}
}

func (l reachLabel) join(child reachLabel) reachLabel {
	out := l.then(child.steps...)
	return out
}

func (l reachLabel) better(o reachLabel, ok bool) bool {
	return !ok || l.cost < o.cost || (l.cost == o.cost && len(l.steps) < len(o.steps))
}

type reachSolution struct {
	reach map[string]reachLabel // state path -> arrival (the state is offered)
	term  map[string]reachLabel // terminal state name -> arrival
}

type reachSolver struct {
	edges  map[string]*inventoryEdge
	states map[string]*inventoryState
	memo   map[string]*reachSolution
	seen   map[string]bool // pooledKey -> some recorded run of any definition took it
}

// pooledKey identifies an edge across definitions: the path below the entry
// definition, label and target. superauto/super-design/X and
// superdesign/super-design/X are the same child state, and so are the
// entries' shared prelude states.
func pooledKey(e *inventoryEdge) string {
	_, rest, _ := strings.Cut(e.ID, "/")
	return rest + "\x00" + e.Label + "\x00" + e.To
}

// pooledRecorded is the set of edges any recorded run took, over every definition.
func pooledRecorded(invs []*edgeInventory) map[string]bool {
	out := map[string]bool{}
	for _, inv := range invs {
		for si := range inv.States {
			for ei := range inv.States[si].Edges {
				if e := &inv.States[si].Edges[ei]; e.Coverage.Recorded > 0 {
					out[pooledKey(e)] = true
				}
			}
		}
	}
	return out
}

func newReachSolver(inv *edgeInventory, seen map[string]bool) *reachSolver {
	r := &reachSolver{edges: map[string]*inventoryEdge{}, states: map[string]*inventoryState{}, memo: map[string]*reachSolution{}, seen: seen}
	for si := range inv.States {
		st := &inv.States[si]
		r.states[st.Path] = st
		for ei := range st.Edges {
			r.edges[st.Edges[ei].ID] = &st.Edges[ei]
		}
	}
	return r
}

// stepOf is the canned step for taking e out of its state: the state's
// default (a recorded full output) when e is the default edge, else e's trigger step.
func (r *reachSolver) stepOf(e *inventoryEdge) reachStep {
	st := r.states[e.From]
	step := e.Trigger.Step
	if st != nil && st.DefaultEdge == e.ID && st.Default != nil {
		step = st.Default
	}
	stub := e.Tier == "engine" && e.Driver != driverChildExit && !r.seen[pooledKey(e)]
	return reachStep{State: e.From, Edge: e.ID, Stub: stub, World: e.World, Step: step}
}

func (r *reachSolver) solve(v wf.DefView) *reachSolution {
	if len(v.States) == 0 {
		return &reachSolution{reach: map[string]reachLabel{}, term: map[string]reachLabel{}}
	}
	if sol, ok := r.memo[v.States[0].Path]; ok {
		return sol
	}
	sol := &reachSolution{reach: map[string]reachLabel{}, term: map[string]reachLabel{}}
	r.memo[v.States[0].Path] = sol
	views := map[string]wf.StateView{}
	for _, s := range v.States {
		if _, ok := views[s.Path]; !ok {
			views[s.Path] = s
		}
	}
	children := map[string]wf.DefView{}
	for _, c := range v.Children {
		if _, ok := children[c.Name]; !ok {
			children[c.Name] = c
		}
	}
	prefix := v.States[0].Path[:strings.LastIndex(v.States[0].Path, "/")]
	dist := map[string]reachLabel{v.States[0].Path: {}}
	done := map[string]bool{}
	for {
		cur, found := "", false
		for p, l := range dist {
			if !done[p] && (!found || l.better(dist[cur], true)) {
				cur, found = p, true
			}
		}
		if !found {
			break
		}
		done[cur] = true
		here := dist[cur]
		s := views[cur]
		if s.Kind == "terminal" {
			sol.term[stateName(cur)] = here
		}
		var child *reachSolution
		if s.Kind == "sub" || s.Kind == "map" {
			if cv, ok := children[s.Child]; ok {
				child = r.solve(cv)
				for p, cl := range child.reach {
					l := here.join(cl)
					if old, ok := sol.reach[p]; l.better(old, ok) {
						sol.reach[p] = l
					}
				}
			}
		}
		for i := range s.Edges {
			e := r.edges[fmt.Sprintf("%s/edge[%d]", cur, i)]
			if e == nil || e.Trigger.Status == triggerUnreachable || e.Trigger.Status == triggerNA || e.Driver == driverBudget {
				continue
			}
			next := here
			if e.Driver == driverChildExit && child != nil {
				via, ok := childExit(child, e)
				if !ok {
					continue
				}
				next = next.join(via)
			}
			next = next.then(r.stepOf(e))
			to := prefix + "/" + e.To
			if old, ok := dist[to]; !done[to] && next.better(old, ok) {
				dist[to] = next
			}
		}
	}
	for p, l := range dist {
		if old, ok := sol.reach[p]; l.better(old, ok) {
			sol.reach[p] = l
		}
	}
	return sol
}

// childExit is the cheapest arrival at the child terminal a Sub exit names,
// or at any terminal for a Map join.
func childExit(child *reachSolution, e *inventoryEdge) (reachLabel, bool) {
	var markers []string
	if e.Trigger.Step != nil && e.Trigger.Step.Marker != "" && e.Trigger.Step.Marker != "join" {
		markers = strings.Split(e.Trigger.Step.Marker, "|")
	} else {
		for m := range child.term {
			markers = append(markers, m)
		}
		sort.Strings(markers)
	}
	var best reachLabel
	found := false
	for _, m := range markers {
		if l, ok := child.term[m]; ok && l.better(best, found) {
			best, found = l, true
		}
	}
	return best, found
}

type reachReport struct {
	Definition string            `json:"definition"`
	Hash       string            `json:"hash"`
	Agents     reachAgents       `json:"agents"`
	Ranking    []stubRank        `json:"ranking"`
	Seeds      []reachSeedScript `json:"seeds,omitempty"`
}

type reachAgents struct {
	Total       int      `json:"total"`
	NoStub      int      `json:"noStub"`    // reachable with recorded engine edges and canned answers only
	WithStubs   int      `json:"withStubs"` // reachable, but the cheapest path needs a stub
	Unreachable []string `json:"unreachable,omitempty"`
}

type stubRank struct {
	Edge     string   `json:"edge"`
	From     string   `json:"from"`
	To       string   `json:"to"`
	Label    string   `json:"label"`
	Driver   string   `json:"driver"`
	World    string   `json:"world,omitempty"`
	Unblocks int      `json:"unblocks"` // agent states whose cheapest path needs this edge
	Agents   []string `json:"agents"`
}

type reachSeedScript struct {
	Target      string      `json:"target"`
	Recorded    bool        `json:"recorded"` // the target has a recorded example on some edge
	Stubs       int         `json:"stubs"`
	Script      []reachStep `json:"script"`      // in order: each step answers the state it names
	TargetEdges []string    `json:"targetEdges"` // the target's model edges: vary the last step over these
}

// reachAnalysis ranks needs-stub edges and writes seed scripts for targets.
func reachAnalysis(d *wf.Def, inv *edgeInventory, seen map[string]bool, target func(path string) bool) reachReport {
	r := newReachSolver(inv, seen)
	sol := r.solve(wf.Inspect(d))
	rep := reachReport{Definition: inv.Definition, Hash: inv.Hash}
	credit := map[string][]string{}
	for _, st := range inv.States {
		if st.Kind != "agent" {
			continue
		}
		rep.Agents.Total++
		l, ok := sol.reach[st.Path]
		switch {
		case !ok:
			rep.Agents.Unreachable = append(rep.Agents.Unreachable, st.Path)
			continue
		case l.cost == 0:
			rep.Agents.NoStub++
		default:
			rep.Agents.WithStubs++
		}
		seen := map[string]bool{}
		for _, s := range l.steps {
			if s.Stub && !seen[s.Edge] {
				seen[s.Edge] = true
				credit[s.Edge] = append(credit[s.Edge], st.Path)
			}
		}
		if target != nil && target(st.Path) {
			seed := reachSeedScript{Target: st.Path, Stubs: l.cost, Script: l.steps}
			for _, e := range st.Edges {
				if e.Coverage.Recorded > 0 {
					seed.Recorded = true
				}
				if e.Tier == "model" && e.Trigger.Status != triggerUnreachable && e.Trigger.Status != triggerNA {
					seed.TargetEdges = append(seed.TargetEdges, e.ID)
				}
			}
			rep.Seeds = append(rep.Seeds, seed)
		}
	}
	for id, agents := range credit {
		e := r.edges[id]
		sort.Strings(agents)
		rep.Ranking = append(rep.Ranking, stubRank{Edge: id, From: e.From, To: e.To, Label: e.Label, Driver: e.Driver, World: e.World, Unblocks: len(agents), Agents: agents})
	}
	sort.Slice(rep.Ranking, func(i, j int) bool {
		a, b := rep.Ranking[i], rep.Ranking[j]
		if a.Unblocks != b.Unblocks {
			return a.Unblocks > b.Unblocks
		}
		return a.Edge < b.Edge
	})
	// Priority targets first: those with no recorded example, then by path.
	sort.SliceStable(rep.Seeds, func(i, j int) bool {
		a, b := rep.Seeds[i], rep.Seeds[j]
		if a.Recorded != b.Recorded {
			return !a.Recorded
		}
		return a.Target < b.Target
	})
	return rep
}

// seedTarget picks main's first priority: the finish and final-review agent
// states and the root agents of superauto and supercode.
func seedTarget(def string) func(path string) bool {
	if def != EntrySuperAuto && def != EntrySuperCode {
		return nil
	}
	return func(path string) bool {
		rest := strings.TrimPrefix(path, def+"/")
		return !strings.Contains(rest, "/") || strings.HasPrefix(rest, "finish/") || strings.HasSuffix(rest, "/FinalRev")
	}
}

func writeReach(t *testing.T, rep reachReport) {
	t.Helper()
	raw, err := json.MarshalIndent(rep, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	raw = templateRecordPaths(raw)
	if err := os.WriteFile(filepath.Join(edgeInventoryDir, "reach-"+rep.Definition+".json"), append(raw, '\n'), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Logf("%s reach: agents=%d noStub=%d withStubs=%d unreachable=%d stubEdges=%d seeds=%d",
		rep.Definition, rep.Agents.Total, rep.Agents.NoStub, rep.Agents.WithStubs, len(rep.Agents.Unreachable), len(rep.Ranking), len(rep.Seeds))
}
