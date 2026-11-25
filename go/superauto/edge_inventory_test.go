package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The edge inventory lists every state and outgoing edge of each registered
// definition, with the canned output that drives each edge. It is the
// denominator of the manufactured-state eval corpus: one world per edge, run
// for one step. See testdata/edges/README.md.
//
// TestEdgeInventoryCurrent (always on) fails when a definition's edges differ
// from the committed inventory. TestEdgeInventoryRegenerate (WF_EDGES_REGEN=1)
// rewrites it; see edge_inventory_regen_test.go.

const edgeInventoryDir = "testdata/edges"

// Edge drivers: what decides that an edge is taken.
const (
	driverUnitResult     = "unit-result"     // an agent's typed output
	driverObservation    = "observation"     // a compute or wait, from artifacts and observed facts
	driverCommandExit    = "command-exit"    // a command's exit code and stdout
	driverPersonGate     = "person-gate"     // a gate answer (a person, or the autonomy policy)
	driverChildExit      = "child-exit"      // a Sub or Map child's terminal or the Map join
	driverFailureClass   = "failure-class"   // a failed attempt of the given outcome class
	driverRetryExhausted = "retry-exhausted" // the retry budget ran out (or stalled)
	driverBudget         = "budget"          // the state's MaxVisits are spent
)

// Trigger statuses.
const (
	triggerDerived     = "derived"     // follows from the declared case table, class, exits or answers
	triggerRecorded    = "recorded"    // a recorded run took this edge; the step is its accepted output
	triggerUnknown     = "unknown"     // an opaque route closure no recording reaches
	triggerUnreachable = "unreachable" // declared unreachable by design
	triggerNA          = "n/a"         // an inherited default the engine rules inapplicable
)

type edgeInventory struct {
	Definition string           `json:"definition"`
	Hash       string           `json:"hash"`
	Sources    *inventorySource `json:"sources,omitempty"`
	Summary    inventorySummary `json:"summary"`
	States     []inventoryState `json:"states"`
}

type inventorySource struct {
	Journals     []string `json:"journals,omitempty"`     // recorded journals scanned, relative to the journal root
	JournalRoots []string `json:"journalRoots,omitempty"` // as given in WF_EDGES_JOURNALS, not resolved
	Replay       []string `json:"replay,omitempty"`       // testdata/replay fixtures scanned
	Checker      string   `json:"checker,omitempty"`      // the wftest.Check configuration whose EdgesReached is recorded
}

type inventorySummary struct {
	States      int            `json:"states"`
	Edges       int            `json:"edges"`
	Denominator int            `json:"denominator"` // edges minus unreachable and n/a
	Triggers    map[string]int `json:"triggers"`
	Drivers     map[string]int `json:"drivers"`
	Covered     map[string]int `json:"covered"` // of the denominator: checker, replay, recorded, any
	// Tiers splits the denominator: model (A) and engine (B) edges, and how
	// many of each any source covers.
	Tiers map[string]tierSummary `json:"tiers"`
}

type tierSummary struct {
	Edges   int `json:"edges"`
	Known   int `json:"known"` // derived or recorded trigger
	Covered int `json:"covered"`
}

type inventoryState struct {
	Path      string `json:"path"`
	Kind      string `json:"kind"`
	Output    string `json:"output,omitempty"`
	Child     string `json:"child,omitempty"`
	Retry     string `json:"retry,omitempty"`
	MaxVisits string `json:"maxVisits,omitempty"`
	// Default is the step for this state on the way to another state's
	// target: the step of the edge recorded runs take most (defaultSource
	// recorded), else of the first result edge (derived). A world script is
	// every state's default, with the target edge's step overriding its state.
	Default       *edgeStepV `json:"default,omitempty"`
	DefaultEdge   string     `json:"defaultEdge,omitempty"`
	DefaultSource string     `json:"defaultSource,omitempty"`
	// Outcomes are an agent state's canned unit outcomes besides an accepted
	// output, each with the edge it takes ("" when the unit is re-offered).
	Outcomes []unitOutcome   `json:"outcomes,omitempty"`
	Edges    []inventoryEdge `json:"edges,omitempty"`
}

type inventoryEdge struct {
	ID     string `json:"id"` // the checker's FuzzCoverage key: <state path>/edge[<index>]
	From   string `json:"from"`
	To     string `json:"to"`
	Label  string `json:"label"`
	Index  int    `json:"index"`
	Driver string `json:"driver"`
	// Tier splits the coverage denominator: "model" edges are decided by an
	// agent's or a person's answer (unit results, blocked, exhausted, stalled,
	// gate answers); "engine" edges by commands, computes, observations, child
	// joins and environment faults.
	Tier string `json:"tier"`
	// Usual marks a hand-read edge as the golden-run one (handReadRoutes).
	Usual bool   `json:"usual,omitempty"`
	Guard string `json:"guard"`
	// World is "needs-stub" when the step is a command exit, a compute or an
	// observation, and "needs-fault-stub" for an environment fault (an
	// unavailable, stale or uncertain read, a failing command or compute): in
	// a real-effects world neither can be injected, the world or a stubbed
	// adapter must produce it.
	World    string           `json:"world,omitempty"`
	Effects  []string         `json:"effects,omitempty"`
	Trigger  edgeTrigger      `json:"trigger"`
	Examples []edgeExample    `json:"examples,omitempty"`
	Coverage edgeCoverageMark `json:"coverage"`
}

type edgeTrigger struct {
	Status string     `json:"status"`
	Reason string     `json:"reason,omitempty"`
	Source string     `json:"source,omitempty"` // file:line of the route label, for route closures
	Step   *edgeStepV `json:"step,omitempty"`
}

// edgeStepV is one canned transition out of the target state, in wftest's step
// vocabulary: submit, answer, settle, fail, compute, child.
type edgeStepV struct {
	Op     string          `json:"op"`
	State  string          `json:"state"`          // qualified state path the step answers
	Path   string          `json:"path,omitempty"` // instance path in the source run, when recorded
	Output json.RawMessage `json:"output,omitempty"`
	// OutputRef cites the output instead of inlining it: a corpus file under
	// testdata/checker, or journal@seq with the output's size.
	OutputRef string `json:"outputRef,omitempty"`
	Value     string `json:"value,omitempty"`
	Exit      *int   `json:"exit,omitempty"`
	Stdout    string `json:"stdout,omitempty"`
	Class     string `json:"class,omitempty"`
	Refusal   string `json:"refusal,omitempty"` // why the engine refuses a refuse step's output
	// Times is how often the step repeats: attempts for fail, visits for
	// visit. TimesExpr keeps a budget that is not constant ("2 + rounds");
	// Times is then its constant term.
	Times     int    `json:"times,omitempty"`
	TimesExpr string `json:"timesExpr,omitempty"`
	Marker    string `json:"marker,omitempty"`
	Partial   bool   `json:"partial,omitempty"` // only the routing field is given; take the rest from a seed
}

type unitOutcome struct {
	Outcome string     `json:"outcome"` // refused, failed, exhausted, stalled
	Step    *edgeStepV `json:"step"`
	Edge    string     `json:"edge,omitempty"`
	Note    string     `json:"note,omitempty"`
}

type edgeExample struct {
	Source string     `json:"source"`
	Seq    int64      `json:"seq"`
	Step   *edgeStepV `json:"step"`
}

type edgeCoverageMark struct {
	Checker  bool     `json:"checker"`
	Replay   []string `json:"replay,omitempty"`
	Recorded int      `json:"recorded,omitempty"` // distinct recorded journals that took the edge
}

// inventoryStructure is the structural inventory of a definition: everything
// derivable from wf.Inspect alone.
func inventoryStructure(d *wf.Def, src map[string]string) edgeInventory {
	inv := edgeInventory{Definition: d.Name(), Hash: d.Hash()}
	// A child definition built twice under one parent (the judge seat of
	// both panel sides) has one path, so one edge identity, as in the
	// checker's coverage keys: it is listed once.
	seen := map[string]bool{}
	var walk func(wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if seen[s.Path] {
				continue
			}
			seen[s.Path] = true
			st := inventoryState{Path: s.Path, Kind: s.Kind, Output: s.Output, Child: s.Child, MaxVisits: s.MaxVisits}
			if s.Retry != nil {
				st.Retry = s.Retry.Max
			}
			for i, e := range s.Edges {
				st.Edges = append(st.Edges, structuralEdge(s, i, e, src))
			}
			if s.Kind == "agent" {
				st.Outcomes = agentOutcomes(s, st.Edges)
			}
			inv.States = append(inv.States, st)
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(d))
	return inv
}

// edgeTier is "model" for what an agent or a person decides, else "engine".
func edgeTier(kind, driver, class string) string {
	switch {
	case kind == "gate" && driver == driverPersonGate:
		return "model"
	case kind != "agent":
		return "engine"
	case driver == driverFailureClass && class != string(wf.FailBlocked):
		return "engine" // unavailable, stale, uncertain: the environment, not the model
	}
	return "model"
}

// budgetTimes is a budget's constant term, and the budget itself when it is
// not a constant.
func budgetTimes(budget string) (int, string) {
	if n, err := strconv.Atoi(strings.TrimSpace(budget)); err == nil {
		return n, ""
	}
	n := 0
	for _, term := range strings.Split(budget, "+") {
		if k, err := strconv.Atoi(strings.TrimSpace(term)); err == nil {
			n += k
		}
	}
	return n, budget
}

// agentOutcomes lists an agent state's canned unit outcomes: a refused
// output (from its checks' declared refusals), a transient failure, and the
// blocked, exhausted and stalled outcomes with the edges they take.
func agentOutcomes(s wf.StateView, edges []inventoryEdge) []unitOutcome {
	var out []unitOutcome
	checks := s.CheckExamples()
	names := make([]string, 0, len(checks))
	for name := range checks {
		names = append(names, name)
	}
	sort.Strings(names)
	refused := false
	for _, name := range names {
		for _, ex := range checks[name] {
			if ex.Refusal != "" && !refused {
				refused = true
				out = append(out, unitOutcome{Outcome: "refused",
					Step: &edgeStepV{Op: "refuse", State: s.Path, Output: ex.Output, Refusal: ex.Refusal},
					Note: "check " + name + " refuses it; the unit is re-offered and the attempt is spent"})
			}
		}
	}
	if !refused {
		out = append(out, unitOutcome{Outcome: "refused", Step: &edgeStepV{Op: "refuse", State: s.Path},
			Note: "no check declares a refused example; any output its checks or schema refuse"})
	}
	out = append(out, unitOutcome{Outcome: "failed", Step: &edgeStepV{Op: "fail", State: s.Path, Class: string(wf.FailTransient), Times: 1},
		Note: "transient: the unit is re-offered until the retry budget is spent"})
	for _, e := range edges {
		if e.Trigger.Status == triggerUnreachable || e.Trigger.Status == triggerNA || e.Trigger.Step == nil {
			continue
		}
		step := *e.Trigger.Step
		step.State = s.Path
		switch {
		case e.Driver == driverFailureClass && e.Tier == "model":
			out = append(out, unitOutcome{Outcome: "failed", Step: &step, Edge: e.ID})
		case e.Driver == driverRetryExhausted && step.Op == "stall":
			out = append(out, unitOutcome{Outcome: "stalled", Step: &step, Edge: e.ID})
		case e.Driver == driverRetryExhausted:
			out = append(out, unitOutcome{Outcome: "exhausted", Step: &step, Edge: e.ID})
		}
	}
	if s.Retry != nil && s.Retry.NoProgressAfter > 0 && s.Retry.Stalled == "" {
		for _, e := range edges {
			if e.Driver == driverRetryExhausted {
				out = append(out, unitOutcome{Outcome: "stalled", Step: &edgeStepV{Op: "stall", State: s.Path}, Edge: e.ID,
					Note: fmt.Sprintf("no progress for %d attempts takes the exhausted edge", s.Retry.NoProgressAfter)})
				break
			}
		}
	}
	return out
}

func kindDriver(kind string) string {
	switch kind {
	case "agent":
		return driverUnitResult
	case "command":
		return driverCommandExit
	case "gate":
		return driverPersonGate
	case "sub", "map":
		return driverChildExit
	}
	return driverObservation
}

func structuralEdge(s wf.StateView, i int, e wf.EdgeView, src map[string]string) inventoryEdge {
	ie := inventoryEdge{
		ID: fmt.Sprintf("%s/edge[%d]", s.Path, i), From: s.Path, To: e.To, Label: e.Label, Index: i,
		Driver: kindDriver(s.Kind), Effects: e.Effects,
	}
	derived := func(guard string, step *edgeStepV) {
		ie.Guard, ie.Trigger = guard, edgeTrigger{Status: triggerDerived, Step: step}
	}
	switch {
	case e.Over:
		ie.Driver = driverBudget
		n, expr := budgetTimes(s.MaxVisits)
		derived("MaxVisits "+s.MaxVisits+" spent", &edgeStepV{Op: "visit", Times: n, TimesExpr: expr})
	case e.Fallback == "stalled":
		ie.Driver = driverRetryExhausted
		derived("retry stalled: no progress", &edgeStepV{Op: "stall"})
	case e.Fallback != "":
		ie.Driver = driverRetryExhausted
		step := &edgeStepV{Op: "fail", Class: string(wf.FailTransient)}
		if s.Retry != nil {
			step.Times, step.TimesExpr = budgetTimes(s.Retry.Max)
		}
		derived("retry "+e.Fallback, step)
	case e.Class != "":
		ie.Driver = driverFailureClass
		times := 1
		if s.Retry != nil {
			times += len(s.Retry.Backoff[e.Class])
		}
		derived("attempt fails with class "+e.Class, &edgeStepV{Op: "fail", Class: e.Class, Times: times})
	default:
		structuralRoute(&ie, s, e, src)
	}
	ie.Tier = edgeTier(s.Kind, ie.Driver, e.Class)
	if e.Unreachable {
		ie.Trigger = edgeTrigger{Status: triggerUnreachable, Reason: e.UnreachableReason}
	} else if reason, ok := deadEdges[stateName(s.Path)+"\x00"+e.Label]; ok {
		ie.Trigger = edgeTrigger{Status: triggerUnreachable, Reason: reason}
	} else if reason := s.DefaultEdgeInapplicable(i); reason != "" {
		ie.Trigger = edgeTrigger{Status: triggerNA, Reason: reason}
	}
	return ie
}

// structuralRoute derives the trigger of a normal edge from the state's case
// table, child exits, gate answers or route candidates.
func structuralRoute(ie *inventoryEdge, s wf.StateView, e wf.EdgeView, src map[string]string) {
	unknown := func(guard, reason string) {
		ie.Guard = guard
		ie.Trigger = edgeTrigger{Status: triggerUnknown, Reason: reason, Source: src[e.Label]}
	}
	if marker := exitMarker(s, e.Label); marker != "" {
		ie.Guard = "child ends at " + marker
		ie.Trigger = edgeTrigger{Status: triggerDerived, Step: &edgeStepV{Op: "child", Marker: marker}}
		return
	}
	if c := s.Cases; c != nil {
		if value, ok := caseRow(s, ie.Index); ok {
			ie.Guard = caseGuard(c.Enum, value)
			ie.Trigger = edgeTrigger{Status: triggerDerived, Step: caseStep(s, c.Enum, value)}
			return
		}
		for value, labels := range c.Routes {
			if containsString(labels, e.Label) {
				unknown(caseGuard(c.Enum, value)+", then a route closure picks this candidate",
					"case value is derived; the closure that picks among its candidates is opaque")
				ie.Trigger.Step = caseStep(s, c.Enum, value)
				return
			}
		}
		if c.Otherwise != "" && c.Otherwise == e.Label {
			ie.Guard = "case value matches no row (otherwise)"
			step := &edgeStepV{Op: stepOp(s.Kind), Partial: true}
			if values := otherwiseValue(c); values != "" {
				step = caseStep(s, c.Enum, values)
			}
			ie.Trigger = edgeTrigger{Status: triggerDerived, Step: step}
			if c.Enum == "" {
				ie.Trigger.Reason = "open case table: any value outside " + caseValues(c)
			}
			return
		}
	}
	if e.When != "" {
		unknown("when "+e.When, "guarded by a predicate closure")
		return
	}
	if containsString(s.Route, e.Label) && normalEdges(s) == 1 {
		ie.Guard = "route closure's only candidate: any accepted result"
		ie.Trigger = edgeTrigger{Status: triggerDerived, Step: &edgeStepV{Op: stepOp(s.Kind), Partial: true}}
		return
	}
	if r, ok := handReadRoutes[stateName(s.Path)+"\x00"+e.Label]; ok && containsString(s.Route, e.Label) {
		ie.Guard = r.guard
		ie.Usual = r.usual
		step := &edgeStepV{Op: stepOp(s.Kind), Output: json.RawMessage(r.output), Partial: true}
		if s.Kind == "command" {
			// A command's hand-read output is its RunResult: settle with it.
			var rr struct {
				Exit   int    `json:"exit"`
				Stdout string `json:"stdout"`
			}
			if err := json.Unmarshal(step.Output, &rr); err == nil {
				step.Exit, step.Stdout, step.Output = &rr.Exit, rr.Stdout, nil
			}
		}
		ie.Trigger = edgeTrigger{Status: triggerDerived, Reason: "hand-read route closure", Source: r.source, Step: step}
		return
	}
	if containsString(s.Route, e.Label) {
		unknown("route closure returns this candidate", "free-form route closure; the output that selects this candidate is opaque")
		return
	}
	if s.Kind == "map" && s.Join != "" {
		ie.Guard = "map join " + s.Join
		ie.Trigger = edgeTrigger{Status: triggerDerived, Reason: "the map's join policy settles over its children's ends", Step: &edgeStepV{Op: "child", Marker: "join"}}
		return
	}
	if normalEdges(s) == 1 {
		ie.Guard = "any accepted result (the only edge besides failure, retry and budget edges)"
		ie.Trigger = edgeTrigger{Status: triggerDerived, Step: &edgeStepV{Op: stepOp(s.Kind), Partial: true}}
		return
	}
	unknown("undeclared", "no case row, exit, predicate or route candidate names this edge")
}

// caseRow is the case value of edge index: each case row declares its own
// edge in row order, so the k-th edge with a label is the k-th row with it
// (several rows may share a label, each with its own edge).
func caseRow(s wf.StateView, index int) (string, bool) {
	label := s.Edges[index].Label
	k := 0
	for i := 0; i < index; i++ {
		if e := s.Edges[i]; e.Label == label && e.Class == "" && e.Fallback == "" {
			k++
		}
	}
	for _, row := range s.Cases.Cases {
		if row[1] != label {
			continue
		}
		if k == 0 {
			return row[0], true
		}
		k--
	}
	return "", false
}

// normalEdges counts the edges a result routes over: not failure-class,
// retry-fallback or MaxVisits-over edges.
func normalEdges(s wf.StateView) int {
	n := 0
	for _, e := range s.Edges {
		if e.Class == "" && e.Fallback == "" && !e.Over {
			n++
		}
	}
	return n
}

func stateName(path string) string { return path[strings.LastIndex(path, "/")+1:] }

// deadEdges are declared edges no run can take, read by hand and not marked
// with wf's Unreachable (which would change the definition hash and send held
// runs through adoption). Keyed by state name and label, like handReadRoutes;
// the reason cites the source. They leave the coverage denominator.
var deadEdges = map[string]string{}

// handReadRoutes are route closures with several candidates, read by hand:
// state name and label to the routing field values (for a compute, the
// result the world must make it compute). Keyed by state name,
// they apply wherever the child definition is nested. Re-read the cited
// closure when its labels or fields change; TestEdgeInventoryHandReadRoutes
// fails when a key no longer names a route candidate.
var handReadRoutes = map[string]struct {
	guard, output, source string
	usual                 bool // the golden-run edge: the state's default when nothing recorded or checked it
}{
	"RootBrainstorm\x00spec committed: decompose": {
		"no frozen goal and no handed-in root with obligation checks", `{"spec":{"goal":"example goal"}}`, "go/superauto/design.go brainstorm.Route", false},
	"RootBrainstorm\x00spec committed: read the existing root": {
		"no frozen goal and a handed-in root with obligation checks", `{"spec":{"goal":"example goal"}}`, "go/superauto/design.go brainstorm.Route", false},
	"RootBrainstorm\x00checked spec committed: freeze it and file the root": {
		"a checked frozen goal", `{"spec":{"goal":"example goal"},"baselineCommit":"<commit>","baselineSpecSHA256":"<digest>","baselineLaunchSHA256":"<digest>"}`, "go/superauto/design.go brainstorm.Route", true},
	"VerifyBaselineDelivery\x00checked snapshot verified: decompose": {
		"matching checked snapshot and no handed-in root with obligation checks", `true`, "go/superauto/design.go verifyBaseline.Route", true},
	"VerifyBaselineDelivery\x00checked snapshot verified: read the existing root": {
		"matching checked snapshot and a handed-in root with obligation checks", `true`, "go/superauto/design.go verifyBaseline.Route", false},
	"LocalBrainstorm\x00local spec committed: decompose": {
		"obligation checks disabled", `{"spec":{"goal":"example goal"}}`, "go/superauto/design_local.go brainstorm.Route", false},
	"LocalBrainstorm\x00local spec committed: read the tracker baseline": {
		"obligation checks enabled", `{"spec":{"goal":"example goal"}}`, "go/superauto/design_local.go brainstorm.Route", true},
	"RoastSeatJudge\x00confirm":    {"verdict = CONFIRM", `{"verdict":"CONFIRM"}`, "go/superauto/roast.go seatChild judge.Route", false},
	"RoastSeatJudge\x00unverified": {"verdict = UNVERIFIED", `{"verdict":"UNVERIFIED"}`, "go/superauto/roast.go seatChild judge.Route", false},
	"RoastSeatJudge\x00refute":     {"verdict is neither CONFIRM nor UNVERIFIED", `{"verdict":"REFUTE"}`, "go/superauto/roast.go seatChild judge.Route", false},
	"RoastAssembler\x00assembly relayed": {"cause has the bounded prefix, or exit = 0 and no cause",
		`{"exit":0,"fits":"yes","cause":""}`, "go/superauto/roast.go assembler.Route, assemblyFailed", false},
	"RoastAssembler\x00assembly failed: readiness unavailable": {"exit != 0 or a cause without the bounded prefix",
		`{"exit":1,"fits":"no","cause":"dispatch-text failed"}`, "go/superauto/roast.go assembler.Route, assemblyFailed", false},
	"LedgerCheck\x00undecided escalations: FindingDecision": {"route = decide: the ledger has escalated entries not yet decided",
		`{"route":"decide","decide":["<entry id>"]}`, "go/superauto/ledger_exit.go check.Route", false},
	"LedgerCheck\x00route-back: the fixer": {"route = fix: open route-back entries at a site with a fixer",
		`{"route":"fix","routeBack":["<entry id>"]}`, "go/superauto/ledger_exit.go check.Route", false},
	"LedgerCheck\x00no open work: onward": {"route = onward: no undecided escalations and no open route-back entries",
		`{"route":"onward","decide":[],"routeBack":[]}`, "go/superauto/ledger_exit.go check.Route", true},
	// Ledger decisions route on the decided route, like LedgerCheck.
	"LedgerKeep\x00kept: onward": {"route is neither decide nor (fix at a site with a fixer)",
		`{"route":"onward","file":[]}`, "go/superauto/ledger_exit.go decisionRoutes", true},
	"LedgerKeep\x00kept: route-back: the fixer": {"route = fix: open route-back entries at a site with a fixer",
		`{"route":"fix","routeBack":["<entry id>"],"file":[]}`, "go/superauto/ledger_exit.go decisionRoutes", false},
	"LedgerDecide\x00decided: onward": {"route is neither decide nor (fix at a site with a fixer)",
		`{"route":"onward","file":[]}`, "go/superauto/ledger_exit.go decisionRoutes", true},
	"LedgerDecide\x00decided: route-back: the fixer": {"route = fix: open route-back entries at a site with a fixer",
		`{"route":"fix","routeBack":["<entry id>"],"file":[]}`, "go/superauto/ledger_exit.go decisionRoutes", false},
	"LedgerDecide\x00decided: undecided entries: ask again": {"route = decide: entries the decision left undecided",
		`{"route":"decide","decide":["<entry id>"],"file":[]}`, "go/superauto/ledger_exit.go decisionRoutes", false},
	// Code suites. RoundSuite parses the last "suite-measurement: " line.
	"RoundSuiteGate\x00suite command set":                    {"the suite command is set", `true`, "go/superauto/code_round_suite.go gate.Route", true},
	"RoundSuiteGate\x00no suite command: round not measured": {"no suite command", `false`, "go/superauto/code_round_suite.go gate.Route", false},
	"RoundSuite\x00round suite green": {"measurement status = pass",
		`{"exit":0,"stdout":"suite-measurement: {\"status\":\"pass\",\"exit\":0}\n"}`, "go/superauto/code_round_suite.go roundSuite.Route, ParseSuiteReceipt", true},
	"RoundSuite\x00round suite red": {"measurement status is not pass, invalid or unavailable",
		`{"exit":1,"stdout":"suite-measurement: {\"status\":\"fail\",\"exit\":1}\n"}`, "go/superauto/code_round_suite.go roundSuite.Route, ParseSuiteReceipt", false},
	"RoundSuite\x00round suite not measured": {"no parseable measurement line, or status invalid or unavailable",
		`{"exit":0,"stdout":"no measurement\n"}`, "go/superauto/code_round_suite.go roundSuite.Route, ParseSuiteReceipt", false},
	"RoundSuiteRed\x00fix bead filed":        {"action is neither escalate nor open (file)", `{"action":"file"}`, "go/superauto/code_round_suite.go red.Route", true},
	"RoundSuiteRed\x00fix bead already open": {"action = open: a fix bead is already open", `{"action":"open"}`, "go/superauto/code_round_suite.go red.Route", false},
	"RoundSuiteRed\x00suite still red after its fix bead's round": {"action = escalate: the fix bead stayed open through the red-round cap",
		`{"action":"escalate"}`, "go/superauto/code_round_suite.go red.Route", false},
	"StandaloneSuite\x00retain standalone suite receipt":              {"exit = 0", `{"exit":0,"stdout":""}`, "go/superauto/code.go measured.Route", true},
	"StandaloneSuite\x00retain unsuccessful standalone suite receipt": {"exit != 0", `{"exit":1,"stdout":""}`, "go/superauto/code.go measured.Route", false},
	// Roast panel: the initial seats agree, or a refute seat is added.
	"RoastPanelDecision\x00initial agreement": {"the initial votes agree (result settled)", `"settled"`, "go/superauto/roast.go decision.Route", true},
	"RoastPanelDecision\x00disagreement or missing decision: refute": {"the initial votes disagree or one is missing (result refute)",
		`"refute"`, "go/superauto/roast.go decision.Route", false},
	// ScopeApplyRegression requires a matching receipt before it preserves
	// the existing collection-gap decision on re-entry.
	"ScopeApplyRegression\x00scope-approved regression repairs filed": {
		"the effective batch is approved and no collection gap was retained", `{"Approved":true}`, "go/superauto/superauto.go ScopeApplyRegression.Route, reentryBlocked", true},
	"ScopeApplyRegression\x00scope-approved regression repairs filed, collection gap retained": {
		"the effective batch is approved and a collection gap was retained", `{"Approved":true}`, "go/superauto/superauto.go ScopeApplyRegression.Route, reentryBlocked", false},
	"ScopeAdmission\x00leaves without a readable sp_size or kept beads without a brief: declare them": {"some leaf has no sp_size or an unreadable one, or some kept bead needs a brief (missingSize, malformedSize or briefNeeded non-empty)",
		`{"missingSize":["<leaf id>"],"malformedSize":[{"id":"<leaf id>","raw":"<unreadable sp_size>"}],"briefNeeded":["<kept bead id>"]}`, "go/superauto/design.go admission.Route", false},
	"CursorRepair\x00cursor task corrected: check tree": {"hold is false: the correction is applied",
		`{"id":"<task id>","promote":false,"reason":"<why>","hold":false}`, "go/superauto/cursor_repair.go repair.Route", true},
	"CursorRepair\x00cursor output unusable: hold for a person": {"hold is true with no route: the cursor's own output names no pending bead of the tree",
		`{"id":"<id>","promote":false,"reason":"<why>","hold":true}`, "go/superauto/cursor_repair.go repair.Route", false},
	"CursorRepair\x00selected task has no valid sp_size: the size repair": {"hold is true, route is size",
		`{"id":"<task id>","promote":false,"reason":"missing sp_size declaration","hold":true,"route":"size"}`, "go/superauto/cursor_repair.go repair.Route", false},
	"CursorRepair\x00selected bead is not verifiably under this run's root, or its size route changed nothing: exclude it locally": {"hold is true, route is exclude",
		`{"id":"<bead id>","promote":false,"reason":"invalid task ancestry","hold":true,"route":"exclude"}`, "go/superauto/cursor_repair.go repair.Route", false},
	"BeadsFiled\x00beads filed": {"no hold and at least one work item",
		`{"plan":{"items":[{"title":"<item>","description":"<what>","blockedBy":[]}]},"existing":[]}`, "go/superauto/redesign.go filed.Route", true},
	"BeadsFiled\x00no work items": {"no hold and no work items", `{"plan":{"items":[]},"existing":[]}`, "go/superauto/redesign.go filed.Route", false},
	"BeadsFiled\x00unresolvable amendment tracker identity: hold for a person": {"hold names an identity no repair resolves",
		`{"plan":{"items":[]},"existing":[],"hold":"<invalid identity>"}`, "go/superauto/redesign.go filed.Route", false},
	"AmendRoastSettled\x00the ledger exit": {"hold is empty", `{"report":{"Path":"<report>","Hash":""},"round":1,"known":true}`, "go/superauto/redesign.go settled.Route", true},
	"AmendRoastSettled\x00report listing failed with no trustworthy mark: hold for a person": {"hold is set: no trustworthy round mark",
		`{"report":{"Path":"","Hash":""},"round":0,"hold":"<reason>"}`, "go/superauto/redesign.go settled.Route", false},
	// Changes made outside the run (wf-code): ExternalRepair routes on the
	// surfaced list; the record, reopen and closed-elsewhere commands on exit.
	"ExternalRepair\x00no task changed outside the run": {"surface is empty", `{"surface":"","repairKey":"<key>"}`, "go/superauto/code.go repair.Route", true},
	"ExternalRepair\x00tasks changed outside the run: record them": {"surface lists changed tasks",
		`{"surface":"<task id>=closed","repairKey":"<key>"}`, "go/superauto/code.go repair.Route", false},
	"ExternalRecord\x00recorded in run.md: ask":                    {"exit = 0", `{"exit":0,"stdout":""}`, "go/superauto/code.go externalRecord.Route", true},
	"ExternalRecord\x00recording the changes failed":               {"exit != 0", `{"exit":1,"stdout":""}`, "go/superauto/code.go externalRecord.Route", false},
	"ExternalReopen\x00reopened, or left where they changed again": {"exit = 0", `{"exit":0,"stdout":""}`, "go/superauto/code.go externalReopen.Route", true},
	"ExternalReopen\x00reopening failed":                           {"exit != 0", `{"exit":1,"stdout":""}`, "go/superauto/code.go externalReopen.Route", false},
	"ClosedCheck\x00closed elsewhere and integrated: done": {"exit = 0: the accepted head is an ancestor of the integration branch",
		`{"exit":0,"stdout":""}`, "go/superauto/code.go closedCheck.Route", true},
	"ClosedCheck\x00closed elsewhere, not integrated: record it and ask": {"exit = 1: not an ancestor",
		`{"exit":1,"stdout":""}`, "go/superauto/code.go closedCheck.Route", false},
	"ClosedCheck\x00closed-elsewhere ancestry check failed": {"any other exit (128: unknown object)",
		`{"exit":128,"stdout":""}`, "go/superauto/code.go closedCheck.Route", false},
	"ClosedReopen\x00reopened: merge":                    {"exit = 0", `{"exit":0,"stdout":""}`, "go/superauto/code.go closedReopen.Route", true},
	"ClosedReopen\x00the bead changed before the reopen": {"exit = 13: the bead is no longer closed", `{"exit":13,"stdout":""}`, "go/superauto/code.go closedReopen.Route", false},
	"ClosedReopen\x00reopening the bead failed":          {"any other exit", `{"exit":1,"stdout":""}`, "go/superauto/code.go closedReopen.Route", false},
}

func exitMarker(s wf.StateView, label string) string {
	var markers []string
	for marker, l := range s.Exits {
		if l == label {
			markers = append(markers, marker)
		}
	}
	sort.Strings(markers)
	return strings.Join(markers, "|")
}

func caseGuard(enum, value string) string {
	if enum == "" {
		return "case value = " + value
	}
	return "case " + enum + " = " + value
}

func caseValues(c *wf.CasesView) string {
	var vs []string
	for _, row := range c.Cases {
		vs = append(vs, row[0])
	}
	for v := range c.Routes {
		vs = append(vs, v)
	}
	sort.Strings(vs)
	return "{" + strings.Join(vs, ", ") + "}"
}

// otherwiseValue is "" unless the open table is keyed by integers, where any
// integer outside the table selects otherwise.
func otherwiseValue(c *wf.CasesView) string {
	if c.Enum != "" {
		return ""
	}
	taken := map[int]bool{}
	for _, row := range c.Cases {
		n, err := strconv.Atoi(row[0])
		if err != nil {
			return ""
		}
		taken[n] = true
	}
	for v := range c.Routes {
		n, err := strconv.Atoi(v)
		if err != nil {
			return ""
		}
		taken[n] = true
	}
	for n := 1; ; n++ {
		if !taken[n] {
			return strconv.Itoa(n)
		}
	}
}

func stepOp(kind string) string {
	switch kind {
	case "agent":
		return "submit"
	case "command":
		return "settle"
	case "gate":
		return "answer"
	case "sub", "map":
		return "child"
	}
	return "compute"
}

// caseStep is the canned step selecting value. A gate takes the answer; a
// command keyed by an integer takes it as its exit code; an agent's output is
// given by the schema field whose enum matches the table, else left partial.
func caseStep(s wf.StateView, enum, value string) *edgeStepV {
	switch s.Kind {
	case "gate":
		return &edgeStepV{Op: "answer", Value: value}
	case "command":
		if n, err := strconv.Atoi(value); err == nil && enum == "" {
			return &edgeStepV{Op: "settle", Exit: &n}
		}
		return &edgeStepV{Op: "settle", Value: value, Partial: true}
	}
	step := &edgeStepV{Op: stepOp(s.Kind), Value: value, Partial: true}
	if s.Kind == "agent" && s.Cases != nil {
		if field := enumField(s, enum); field != "" {
			raw, _ := json.Marshal(map[string]string{field: value})
			step.Output = raw
		}
	}
	return step
}

// enumField finds the top-level output property whose JSON-schema enum is the
// case table's value set.
func enumField(s wf.StateView, enum string) string {
	var schema struct {
		Properties map[string]struct {
			Enum []any `json:"enum"`
		} `json:"properties"`
	}
	if json.Unmarshal(s.OutputSchema(), &schema) != nil {
		return ""
	}
	want := map[string]bool{}
	for _, row := range s.Cases.Cases {
		want[row[0]] = true
	}
	for v := range s.Cases.Routes {
		want[v] = true
	}
	var hits []string
	for name, p := range schema.Properties {
		if len(p.Enum) == 0 {
			continue
		}
		ok := true
		for _, v := range p.Enum {
			if !want[fmt.Sprint(v)] && enum != "" {
				ok = false
			}
		}
		for v := range want {
			found := false
			for _, ev := range p.Enum {
				if fmt.Sprint(ev) == v {
					found = true
				}
			}
			if !found {
				ok = false
			}
		}
		if ok {
			hits = append(hits, name)
		}
	}
	if len(hits) == 1 {
		return hits[0]
	}
	return ""
}

func containsString(xs []string, x string) bool {
	for _, v := range xs {
		if v == x {
			return true
		}
	}
	return false
}

// routeLabelSources maps each string literal in the package's non-test sources
// to its first file:line, to cite where a route closure names a label.
func routeLabelSources(t *testing.T) map[string]string {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	sort.Strings(files)
	out := map[string]string{}
	for _, f := range files {
		if strings.HasSuffix(f, "_test.go") {
			continue
		}
		raw, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		for n, line := range bytes.Split(raw, []byte("\n")) {
			for _, lit := range goStringLiterals(string(line)) {
				if _, ok := out[lit]; !ok {
					out[lit] = fmt.Sprintf("go/superauto/%s:%d", f, n+1)
				}
			}
		}
	}
	return out
}

func goStringLiterals(line string) []string {
	var out []string
	for i := 0; i < len(line); i++ {
		if line[i] != '"' {
			continue
		}
		j := i + 1
		for j < len(line) && line[j] != '"' {
			if line[j] == '\\' {
				j++
			}
			j++
		}
		if j >= len(line) {
			break
		}
		if s, err := strconv.Unquote(line[i : j+1]); err == nil && s != "" {
			out = append(out, s)
		}
		i = j
	}
	return out
}

func (inv *edgeInventory) summarize() {
	s := inventorySummary{Triggers: map[string]int{}, Drivers: map[string]int{}, Covered: map[string]int{}, Tiers: map[string]tierSummary{}}
	for _, st := range inv.States {
		s.States++
		for _, e := range st.Edges {
			s.Edges++
			s.Triggers[e.Trigger.Status]++
			if e.Trigger.Status == triggerUnreachable || e.Trigger.Status == triggerNA {
				continue
			}
			s.Denominator++
			s.Drivers[e.Driver]++
			c := e.Coverage
			if c.Checker {
				s.Covered["checker"]++
			}
			if len(c.Replay) > 0 {
				s.Covered["replay"]++
			}
			if c.Recorded > 0 {
				s.Covered["recorded"]++
			}
			ts := s.Tiers[e.Tier]
			ts.Edges++
			if e.Trigger.Status == triggerDerived || e.Trigger.Status == triggerRecorded {
				ts.Known++
			}
			if c.Checker || len(c.Replay) > 0 || c.Recorded > 0 {
				s.Covered["any"]++
				ts.Covered++
			}
			s.Tiers[e.Tier] = ts
		}
	}
	inv.Summary = s
}

func readEdgeInventory(t *testing.T, def string) edgeInventory {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join(edgeInventoryDir, def+".json"))
	if err != nil {
		t.Fatalf("%v; regenerate with WF_EDGES_REGEN=1 (testdata/edges/README.md)", err)
	}
	// Only the identity and coverage fields are read back, so a change of the
	// step format never breaks the guard or a WF_EDGES_CHECKER=keep regeneration.
	var file struct {
		Hash    string
		Sources *inventorySource
		States  []struct {
			Path  string
			Edges []struct {
				ID, To, Label string
				Coverage      struct{ Checker bool }
			}
		}
	}
	if err := json.Unmarshal(raw, &file); err != nil {
		t.Fatal(err)
	}
	inv := edgeInventory{Definition: def, Hash: file.Hash, Sources: file.Sources}
	for _, st := range file.States {
		is := inventoryState{Path: st.Path}
		for _, e := range st.Edges {
			is.Edges = append(is.Edges, inventoryEdge{ID: e.ID, To: e.To, Label: e.Label, Coverage: edgeCoverageMark{Checker: e.Coverage.Checker}})
		}
		inv.States = append(inv.States, is)
	}
	return inv
}

// TestEdgeInventoryCurrent keeps the denominator current: every edge a
// registered definition declares has an inventory entry with the same target
// and label, and the inventory lists no edge the definition no longer has.
func TestEdgeInventoryCurrent(t *testing.T) {
	t.Parallel()
	for _, reg := range Registrations() {
		t.Run(reg.Def.Name(), func(t *testing.T) {
			got := readEdgeInventory(t, reg.Def.Name())
			want := inventoryStructure(reg.Def, nil)
			have := map[string]inventoryEdge{}
			for _, st := range got.States {
				for _, e := range st.Edges {
					have[e.ID] = e
				}
			}
			var problems []string
			// The hash covers what the edges cannot show (prompt and script
			// assets, effect args): a stale hash makes `wf dev manufacture`
			// refuse every script against this inventory.
			if got.Hash != want.Hash {
				problems = append(problems, fmt.Sprintf("definition hash: inventory has %q, the built definition has %q (its prompts, scripts or effect args changed)", got.Hash, want.Hash))
			}
			for _, st := range want.States {
				for _, e := range st.Edges {
					g, ok := have[e.ID]
					switch {
					case !ok:
						problems = append(problems, fmt.Sprintf("%s (%q -> %s): no inventory entry", e.ID, e.Label, e.To))
					case g.Label != e.Label || g.To != e.To:
						problems = append(problems, fmt.Sprintf("%s: inventory has (%q -> %s), definition has (%q -> %s)", e.ID, g.Label, g.To, e.Label, e.To))
					}
					delete(have, e.ID)
				}
			}
			for id, e := range have {
				problems = append(problems, fmt.Sprintf("%s (%q -> %s): inventory entry for an edge the definition no longer declares", id, e.Label, e.To))
			}
			sort.Strings(problems)
			if len(problems) > 0 {
				t.Fatalf("edge inventory is stale (%d problems); regenerate with WF_EDGES_REGEN=1 (testdata/edges/README.md):\n%s",
					len(problems), strings.Join(problems, "\n"))
			}
		})
	}
}

// TestEdgeInventoryHandReadRoutes keeps the hand-read route table honest:
// every entry names a route candidate some registered definition still has.
func TestEdgeInventoryHandReadRoutes(t *testing.T) {
	t.Parallel()
	found := map[string]bool{}
	for _, reg := range Registrations() {
		var walk func(wf.DefView)
		walk = func(v wf.DefView) {
			for _, s := range v.States {
				for _, label := range s.Route {
					found[stateName(s.Path)+"\x00"+label] = true
				}
			}
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(wf.Inspect(reg.Def))
	}
	for key := range handReadRoutes {
		if !found[key] {
			t.Errorf("handReadRoutes %q: no registered state routes to this label; re-read the closure", strings.ReplaceAll(key, "\x00", " -> "))
		}
	}
}

// TestEdgeInventoryDeadEdges fails when a hand-marked dead edge no longer
// names a declared edge, or when wf's own Unreachable now marks it.
func TestEdgeInventoryDeadEdges(t *testing.T) {
	t.Parallel()
	found := map[string]bool{}
	for _, reg := range Registrations() {
		var walk func(wf.DefView)
		walk = func(v wf.DefView) {
			for _, s := range v.States {
				for _, e := range s.Edges {
					key := stateName(s.Path) + "\x00" + e.Label
					if _, ok := deadEdges[key]; ok && e.Unreachable {
						t.Errorf("deadEdges %q: the definition marks it Unreachable now; drop the entry", strings.ReplaceAll(key, "\x00", " -> "))
					}
					found[key] = true
				}
			}
			for _, c := range v.Children {
				walk(c)
			}
		}
		walk(wf.Inspect(reg.Def))
	}
	for key := range deadEdges {
		if !found[key] {
			t.Errorf("deadEdges %q: no registered state declares this edge", strings.ReplaceAll(key, "\x00", " -> "))
		}
	}
}

// TestEdgeInventoryTemplatesRecordPaths pins templateRecordPaths: literal run
// record and plan workspace paths become {records} templates, and a JSON
// escape before a path survives.
func TestEdgeInventoryTemplatesRecordPaths(t *testing.T) {
	t.Parallel()
	lit := strings.NewReplacer("RUNS/", legacyRuns, "SDD", legacySDD)
	for in, want := range map[string]string{
		`"args: /a/b/.worktrees/x/RUNS/my-slug/args.json"`:   `"args: {records}/args.json"`,
		`"see\nRUNS/my-slug/run.md#epic"`:                    `"see\n{records}/run.md#epic"`,
		`":(exclude,glob)RUNS/**"`:                           `":(exclude,glob){records}/**"`,
		`"codeProgressPath": "SDD/tk3-ek0-plan/progress.md"`: `"codeProgressPath": "{records}/sdd/tk3-ek0-plan/progress.md"`,
		`"/r/idea-x/SDD/lf2-plan/assembled/roast.md"`:        `"{records}/sdd/lf2-plan/assembled/roast.md"`,
		`"unrelated/docs/superpowers/specs/x.md"`:            `"unrelated/docs/superpowers/specs/x.md"`,
	} {
		if got := string(templateRecordPaths([]byte(lit.Replace(in)))); got != want {
			t.Errorf("templateRecordPaths(%s) = %s, want %s", lit.Replace(in), got, want)
		}
	}
}
