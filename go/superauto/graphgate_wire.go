package superauto

import (
	"sync"

	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"runtime"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// How the graph gate (graphgate.go) is placed (plan A3). A writer that is an
// agent filing beads through bd carries the gate as a submission check, so an
// unsound tree is refused in place (29.1) with every `gate:` line and the
// agent repairs it. A deterministic writer (bd effects on an edge) is followed
// by a gate state: its tree comes from a typed record, so a refusal goes to
// a repair agent. In the design phase a repair that cannot make the tree
// sound is routed (graphGateRouted), never a stop.

// The run's environment facts the gate reads beside network (plan C1): the
// host's GOOS and GOARCH, and the devices or services the run declares it can
// reach (comma-separated; none by default).
const (
	HostOSParam   = "hostOS"
	HostArchParam = "hostArch"
	DevicesParam  = "devices"
)

func hostFactParams() []wf.ParamSpec {
	return []wf.ParamSpec{
		{Name: HostOSParam, Value: "<goos>", Source: "the host the run executes on (runtime.GOOS)",
			AtCreation: true, Derive: func(wf.RunContext) (string, error) { return runtime.GOOS, nil }},
		{Name: HostArchParam, Value: "<goarch>", Source: "the host the run executes on (runtime.GOARCH)",
			AtCreation: true, Derive: func(wf.RunContext) (string, error) { return runtime.GOARCH, nil }},
		{Name: DevicesParam, Value: "<device,...>", Source: "declared: the devices or services the run can reach (tty, a database); none unless given",
			AtCreation: true, Derive: func(wf.RunContext) (string, error) { return "", nil }},
	}
}

// environmentInput binds the environment facts into the prompts of the
// writers (plan C1): what an acceptance criterion's needs are checked
// against.
var environmentInput = wf.Bound("ENVIRONMENT", "os:{"+HostOSParam+"} · arch:{"+HostArchParam+"} · network {"+NetworkParam+"} · devices {"+DevicesParam+"}")

// gateTreeScript prints the gate's dump: $1 the root epic, $2 os, $3 arch,
// $4 network, $5 devices; the tree is every bead labelled sp:<root>. The tree
// reaches jq on stdin: a document in argv dies past the kernel's 128 KiB
// per-argument limit (a 25-bead tree is about that size).
const gateTreeScript = `set -euo pipefail
bd list --label "sp:$1" --all --json --limit 0 |
  jq -c --arg root "$1" --arg os "$2" --arg arch "$3" --arg network "$4" --arg devices "$5" \
  '{root: $root, os: $os, arch: $arch, network: $network, devices: $devices, tree: sort_by(.id)}'`

// gateTreeObs is the gate's read of the tree under epic (a template).
func gateTreeObs(epic string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", gateTreeScript, "graph-gate-tree", epic,
		"{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}").In("{workdir}"))
}

// readGateTree reads and decodes the gate's observation. A dump too long for
// the result's stream is read from its full output file. A failure of the
// read itself (the adapter, the command's exit, the output file) is a
// gateReadFault; a dump that does not decode, such as a bead's malformed
// metadata, is a plain error: the tree's data, which a writer can fix.
func readGateTree(c wf.Ctx, obs wf.Observation[shell.Result]) (gateTree, error) {
	return readGateTreeWith(c, obs, parseGateDump)
}

func readGateTreeWith(c wf.Ctx, obs wf.Observation[shell.Result], parse func([]byte) (gateTree, error)) (gateTree, error) {
	r, err := wf.Observed(c, obs)
	if err != nil {
		return gateTree{}, gateReadFault{err}
	}
	if r.Exit != 0 {
		return gateTree{}, gateReadFault{fmt.Errorf("graph gate: the tree read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))}
	}
	raw := []byte(r.Stdout)
	if r.Output != "" {
		if raw, err = os.ReadFile(r.Output); err != nil {
			return gateTree{}, gateReadFault{fmt.Errorf("graph gate: the tree read's full output: %w", err)}
		}
	}
	return parse(raw)
}

// gateMembersScript prints the open beads still under the root epic $1 that
// do not carry its label: {root, lost: [{id, title}]}. The gate and the
// descent list the tree by that label, so such a bead is work both would
// silently lose. It reads the whole tracker once, because the label is the
// only index on the tree and these are the beads without it.
const gateMembersScript = `set -euo pipefail
bd list --all --json --limit 0 | jq -c --arg root "$1" '
  (map({key: .id, value: .}) | from_entries) as $by
  | def up: (.parent // ((.dependencies // []) | map(select(.type == "parent-child") | .depends_on_id) | first)) // "";
    def under($n): up as $p
      | if $p == $root then true elif $p == "" or $n > 64 or $by[$p] == null then false else ($by[$p] | under($n + 1)) end;
  {root: $root, lost: ([.[] | select(.id != $root and .status != "closed"
      and (((.labels // []) | index("sp:" + $root)) == null) and under(0)) | {id, title}] | sort_by(.id))}'`

func gateMembersObs(epic string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", gateMembersScript, "graph-gate-members", epic).In("{workdir}"))
}

// gateMembershipCheck refuses a repair after which a bead of the tree the
// gate read (g's record) is open, still under the root, and no longer carries
// the root's label. It is not a scope check: a repair may change, close,
// supersede or move out any bead. It only may not make open work under the
// root invisible to the label-keyed gate and descent.
func gateMembershipCheck[S any](g *wf.Compute[S, gateOut], epic string, scope ...designGraphScope) wf.Check[gateRepairOut] {
	obs := gateMembersObs(epic)
	return wf.Checkf("graph-gate-membership", func(_ gateRepairOut, c wf.Ctx) error {
		if len(scope) > 0 && scope[0].enabled(c) {
			return nil
		}
		r, err := wf.Observed(c, obs)
		if err != nil {
			return gateCouldNotRun(err)
		}
		if r.Exit != 0 {
			return gateCouldNotRun(fmt.Errorf("the tree membership read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr)))
		}
		return membershipRefusal(wf.ComputedOf(c, g).Prints, r.Stdout)
	}).ObservesFrom(func(gateRepairOut) []wf.Reader { return []wf.Reader{obs} }).
		Accepts(gateRepairOut{Summary: "repaired tree"},
			wf.ExampleComputedOf(g, gateOut{Prints: map[string]string{"example-task": "prior content"}}),
			wf.ExampleObserved(obs, shell.Result{Stdout: `{"root":"example-root","lost":[]}`})).
		Refuses(gateRepairOut{Summary: "repaired tree"}, membershipRefusal(map[string]string{"example-task": ""}, `{"root":"example-root","lost":[{"id":"example-task","title":"worker"}]}`).Error(),
			wf.ExampleComputedOf(g, gateOut{Prints: map[string]string{"example-task": "prior content"}}),
			wf.ExampleObserved(obs, shell.Result{Stdout: `{"root":"example-root","lost":[{"id":"example-task","title":"worker"}]}`}))
}

// membershipRefusal names each bead of members (gateMembersScript's output)
// that was in the tree before the repair (before: its fingerprints by id).
func membershipRefusal(before map[string]string, members string) error {
	var m struct {
		Root string `json:"root"`
		Lost []struct {
			ID    string `json:"id"`
			Title string `json:"title"`
		} `json:"lost"`
	}
	if err := json.Unmarshal([]byte(members), &m); err != nil {
		return gateCouldNotRun(fmt.Errorf("the tree membership read does not decode: %w", err))
	}
	var lines []string
	for _, b := range m.Lost {
		if _, was := before[b.ID]; was {
			lines = append(lines, fmt.Sprintf("%s %q: restore the label (bd update %s --add-label sp:%s), or close it if the work is dropped (bd close %s)", b.ID, b.Title, b.ID, m.Root, b.ID))
		}
	}
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf("the repair left open beads under the root epic %s without the label sp:%s. The run finds the tree by that label, so their work would be lost:\n%s", m.Root, m.Root, strings.Join(lines, "\n"))
}

// gateReadFault is a failure of the gate's tree read itself, at the transport
// boundary: the adapter, the read command's exit, or its output file. It says
// nothing about the tree's content.
type gateReadFault struct{ err error }

func (f gateReadFault) Error() string { return f.err.Error() }
func (f gateReadFault) Unwrap() error { return f.err }

// gateCouldNotRun is a submission check's error when the gate's own read
// failed (a gateReadFault): a workflow fault, not a verdict on the writer's
// result. It wraps
// wf.ErrUnavailable, so validate says done would end the attempt as
// Unavailable and done journals that failure, instead of a refusal the
// writer cannot fix.
func gateCouldNotRun(err error) error {
	return fmt.Errorf("%w: the graph gate could not run: %v; this is not your result's fault; tell your coordinator", wf.ErrUnavailable, err)
}

// gateRefusalText is the refusal a writer is shown: a first line naming the
// first finding (the run's ended cause quotes it when the refusal ends a
// repair), how to repair each kind, and every finding.
func gateRefusalText(lines []string) string {
	first := "the graph gate refused the task tree"
	if len(lines) > 0 {
		first += ": " + lines[0]
		if n := len(lines) - 1; n > 0 {
			first += fmt.Sprintf(" (and %d more)", n)
		}
	}
	return first + "\nFix it with bd, keep each bead's metadata (sp_owns, sp_consumes, sp_replaces, sp_needs) in line with it, then resubmit.\n" +
		"- producer-after-consumer / missing-edge: the consumer is blocked by the producer, directly or through a chain, and the producer never waits on the consumer (turn the edge round, or move the boundary to an earlier bead);\n" +
		"- no-producer: give the boundary one owner bead, or drop it from sp_consumes when it already exists outside the tree;\n" +
		"- two-owners / seam-tests: one bead owns each file, symbol or replaced stub's tests (or a `Split file:` bead);\n" +
		"- dangling-dependency: block the dependent on the superseded bead's replacement (bd dep add) or remove the edge;\n" +
		"- no-progress: demote the epic back to a task (bd update <id> -t task --remove-label sp:needs-design) and close its copy-of-itself child (bd close); never promote a task that owns one file;\n" +
		"- dropped-part: a decomposed epic's children own all of its sp_owns between them: give the part to one child, or drop it from the epic's sp_owns when no child needs it;\n" +
		"- structural: a sweep, blocker, fix or verify-elsewhere bead is the workflow's own, never design material: demote it to a task (bd update <id> -t task --remove-label sp:needs-design) and close the children it was given (bd close);\n" +
		"- cycle / outside-tree: break the cycle; file every task under the root epic with the flag triple;\n" +
		"- environment: split the task. It keeps the criterion in the form this environment can prove (and sp_needs it meets); the rest becomes a bead labelled `verify-elsewhere` with no parent (-l verify-elsewhere -l verify-for:<root-epic-id>) that states the exact evidence still owed.\n" +
		strings.Join(lines, "\n")
}

// gateLinesOf renders findings.
func gateLinesOf(fs []gateFinding) []string {
	lines := make([]string, len(fs))
	for i, f := range fs {
		lines[i] = f.Line()
	}
	return lines
}

// graphGateCheck is the gate as a writer agent's submission check over the
// tree under the epic epicOf names (a template such as "{epicId}", or the id
// the output itself reports). The tree is read at check time (ObservesFrom):
// the writer changed it after its unit was issued. The writer's typed
// allocation is not compared with the bead metadata: the gate checks the tree
// the writer left, and the result's items are the writer's own account of it.
// The typed parameter is unused and stays only so the callers need no change.
func graphGateCheck[O any](epicOf func(O) string, typed func(O, wf.Ctx) []WorkItem, example O, admission ...func(O, wf.Ctx, gateTree) error) wf.Check[O] {
	return graphGateCheckWith(graphGate, epicOf, typed, example, admission...)
}

// graphGateCheckWith is graphGateCheck over the given gate rules; production
// passes graphGate, and only a mutation test passes anything else.
func graphGateCheckWith[O any](gate func(gateTree) []gateFinding, epicOf func(O) string, _ func(O, wf.Ctx) []WorkItem, example O, admission ...func(O, wf.Ctx, gateTree) error) wf.Check[O] {
	return graphGateCheckWithMode(gate, epicOf, example, designGraphScope{}, admission...)
}

func graphGateCheckWithMode[O any](gate func(gateTree) []gateFinding, epicOf func(O) string, example O, scope designGraphScope, admission ...func(O, wf.Ctx, gateTree) error) wf.Check[O] {
	return wf.Checkf("graph-gate", func(out O, c wf.Ctx) error {
		if scope.enabled(c) || epicOf(out) == "" {
			return nil // no epic named: the writer's own check refuses that
		}
		tree, err := readGateTree(c, gateTreeObs(epicOf(out)))
		if fault := (gateReadFault{}); errors.As(err, &fault) {
			return gateCouldNotRun(err)
		} else if err != nil {
			return err // the tree's own data: the writer's to fix
		}
		lines := gateLinesOf(gate(tree))
		if len(lines) != 0 {
			return fmt.Errorf("%s", gateRefusalText(lines))
		}
		if len(admission) != 0 {
			return admission[0](out, c, tree)
		}
		return nil
	}).ObservesFrom(func(out O) []wf.Reader {
		if epicOf(out) == "" {
			return nil
		}
		return []wf.Reader{gateTreeObs(epicOf(out))}
	}).Accepts(example, wf.ExampleObserved(gateTreeObs(epicOf(example)), shell.Result{Stdout: graphCheckGoodTree})).
		Refuses(example, graphCheckMissingProducer, wf.ExampleObserved(gateTreeObs(epicOf(example)), shell.Result{Stdout: graphCheckBadTree}))
}

// boundEpic is the epicOf of a writer whose tree is the run's bound epic.
func boundEpic[O any](O) string { return "{epicId}" }

func jsonList(xs []string) string {
	if xs == nil {
		xs = []string{}
	}
	b, _ := json.Marshal(sorted(xs))
	return string(b)
}

// gateOut is a gate state's verdict: the `gate:` lines, empty when sound.
// A refusal also carries what its repair reads: the refusal text, the beads
// the lines name, the scope the repair works in by default (those beads and
// their neighbours) and a fingerprint per bead of the tree the gate read. A
// repair may change a bead outside the scope when the break needs it, and
// says so in its summary; the fingerprints only tell gateMembershipCheck
// which beads were in the tree before the repair.
type gateOut struct {
	Baseline trackerBaseline   `json:"baseline,omitzero"`
	Refused  bool              `json:"refused"`
	Lines    []string          `json:"lines,omitempty"`
	Refusal  string            `json:"refusal,omitempty"`
	Named    []string          `json:"named,omitempty"`
	Scope    []string          `json:"scope,omitempty"`
	Prints   map[string]string `json:"prints,omitempty"`
}

// gateRepairOut is a gate repair's answer.
type gateRepairOut struct {
	Operations []designGraphOp `json:"operations,omitempty"`
	Summary    string          `json:"summary" maxlen:"1100"`
	Items      []WorkItem      `json:"items,omitempty"`
	Edges      []graphEdge     `json:"edges,omitempty"`
}

// gateRepairPlan is a scoped gate or tracker repair's exact proposal.
func gateRepairPlan(o gateRepairOut) designGraphPlan {
	p := designGraphPlan{Ops: o.Operations}
	if len(o.Items) != 0 || len(o.Edges) != 0 {
		p.Unavailable = "repair returned legacy write fields instead of proposed operations: leave items and edges empty and propose operations"
	}
	return p
}

// gateRepairFormCheck is the scoped repair's submission form check, active
// only while its scope grading is.
func gateRepairFormCheck(scope designGraphScope, require func(wf.Ctx) bool) []wf.Check[gateRepairOut] {
	return scopeGraphFormCheck(scope.Enabled != nil, func(o gateRepairOut, c wf.Ctx) designGraphPlan {
		if !scope.enabled(c) {
			return designGraphPlan{}
		}
		return gateRepairPlan(o)
	}, require, gateRepairOut{Summary: "repaired", Operations: scopeGraphExampleGood}, gateRepairOut{Summary: "repaired", Operations: scopeGraphExampleBad}, scopeGraphExampleRefusal)
}

// GraphGateStopPath is the record a gate state's refusal leaves, relative to
// the run's records root: {"cause": <stop cause>, "issues": [<gate: lines>]}.
const GraphGateStopPath = "graph-gate-stop.json"

// GraphGateRefusedLabel labels the edge into the stop when a gate's repair
// could not make the tree sound.
const GraphGateRefusedLabel = "blocked: the graph gate refused the task tree (" + GraphGateStopPath + ")"

// GraphGateRepairLabel labels the edge a refusing gate takes to its repair.
const GraphGateRepairLabel = "graph gate refused: repair the tree"

// GraphGateRepairedLabel labels the edge a repair takes once the tree is sound.
const GraphGateRepairedLabel = "graph gate: tree repaired"

// GraphGateSoundLabel labels the edge a gate state takes when the tree is sound.
const GraphGateSoundLabel = "graph gate: tree sound"

// graphGateState builds the gate state that follows a deterministic writer:
// a Compute over the tree under epic that routes to ok when it is sound. A
// refusal goes to R, a repair agent given the refused beads and their
// neighbours, whose output passes the gate before it goes on to ok. The
// repair's exhaustion or blocked report reaches stop, with the findings in
// GraphGateStopPath, written on the refusal and removed by a successful
// repair. S names the gate state, R its repair. The design phase's gates use
// graphGateRouted instead, which never stops on a refusal.
func graphGateState[S, R any](d *wf.Def, epic string, ok, stop wf.State, active ...func(wf.Ctx) bool) *wf.Compute[S, gateOut] {
	return graphGateStateWith[S, R](graphGate, d, epic, ok, stop, active...)
}

// graphGateStateWith is graphGateState over the given gate rules (see
// graphGateCheckWith).
func graphGateStateWith[S, R any](gate func(gateTree) []gateFinding, d *wf.Def, epic string, ok, stop wf.State, active ...func(wf.Ctx) bool) *wf.Compute[S, gateOut] {
	if r, routed := gateRoutes.Load(d); routed {
		// A definition that routes its gates (routeGates): this gate's
		// repair is routed too, with stop kept for an unreadable tree.
		route := r.(gateRoute)
		route.Stop = stop
		return graphGateRoutedAs[S, R, gateSpentOf[S]](gate, d, epic, ok, route, stateNameOf[S]()+"Spent")
	}
	return graphGateBuild[S, R](gate, d, epic, ok, stop, stop, GraphGateRefusedLabel, GraphGateRefusedLabel, nil, designGraphScope{}, nil, active...)
}

func scopeGraphGateState[S, R any](d *wf.Def, epic string, ok, stop wf.State, scope designGraphScope, active ...func(wf.Ctx) bool) *wf.Compute[S, gateOut] {
	return graphGateBuild[S, R](graphGate, d, epic, ok, stop, stop, GraphGateRefusedLabel, GraphGateRefusedLabel, nil, scope, nil, active...)
}

// graphGateRouted is graphGateState for a design-phase gate (design owner's
// ruling on eval run r2-sol: a design gate never ends a run). When the repair
// is refused twice or reports blocked, G reads the tree again and routes by
// r: back to the step that can act on the remaining gate lines while it has a
// round left, else on to ok with the lines recorded as a gap in the design
// ledger. Only an unreadable tree reaches r.Stop.
func graphGateRouted[S, R, G any](gate func(gateTree) []gateFinding, d *wf.Def, epic string, ok wf.State, r gateRoute) *wf.Compute[S, gateOut] {
	return graphGateRoutedAs[S, R, G](gate, d, epic, ok, r, stateNameOf[G]())
}

// gateSpentOf marks the Spent state of a gate that graphGateState builds in
// a definition that routes its gates (routeGates): gateSpentOf[FixGated].
type gateSpentOf[S any] struct{}

// gateRoutes holds each definition's default gate route (routeGates).
var gateRoutes sync.Map // *wf.Def -> gateRoute

// routeGates makes every gate graphGateState builds in d from here on a
// routed one, under r with no step to go back to: the gates of the shared
// builders a design-phase definition calls (the ledger exit's), which would
// otherwise stop the design on the lines an earlier gate already recorded.
func routeGates(d *wf.Def, r gateRoute) { gateRoutes.Store(d, r.withBack(nil, nil)) }

// graphGateRoutedAs is graphGateRouted with the Spent state's name for its
// ledger entries and counters given (a generic marker has no plain name).
func graphGateRoutedAs[S, R, G any](gate func(gateTree) []gateFinding, d *wf.Def, epic string, ok wf.State, r gateRoute, name string) *wf.Compute[S, gateOut] {
	var check *wf.Compute[S, gateOut]
	r = r.withKeep()
	spent := gateSpentState[G](gate, d, epic, r, ok, name, func(c wf.Ctx, tree gateTree) error {
		if r.RequireObligation == nil || !r.RequireObligation(c) {
			return nil
		}
		return checkTrackerAdmission(wf.ComputedOf(c, check).Baseline, tree, "", nil, nil)
	})
	// The lines the design already proceeded past at a gate of this
	// definition: a later gate visit that finds nothing else does not run a
	// repair over them again.
	*r.past = append(*r.past, func(c wf.Ctx) []string {
		if o := wf.ComputedOf(c, spent); !o.Back {
			return o.Lines
		}
		return nil
	})
	known := func(c wf.Ctx) []string {
		var lines []string
		for _, past := range *r.past {
			lines = append(lines, past(c)...)
		}
		return lines
	}
	check = graphGateBuild[S, R](gate, d, epic, ok, r.Stop, spent, GraphGateSpentLabel, GraphGateBlockedLabel, known, r.Scope, r.Keep, r.RequireObligation)
	return check
}

// graphGateBuild wires the gate and its repair: stop takes the gate's own
// read failure, spent the repair's exhaustion (spentLabel) and its blocked
// report (blockedLabel). known, when set, is the gate lines the design
// already proceeded past here: a refusal that holds only those goes to ok.
func graphGateBuild[S, R any](gate func(gateTree) []gateFinding, d *wf.Def, epic string, ok, stop, spent wf.State, spentLabel, blockedLabel string, known func(wf.Ctx) []string, scope designGraphScope, keep *scopeKeepers, modes ...func(wf.Ctx) bool) *wf.Compute[S, gateOut] {
	obs := gateTreeObs(epic)
	active := func(c wf.Ctx) bool { return len(modes) != 0 && modes[0] != nil && modes[0](c) }
	g := wf.NewCompute[S](d, func(c wf.Ctx) (gateOut, error) {
		tree, err := readGateTree(c, obs)
		if err != nil {
			return gateOut{}, err
		}
		fs := gate(tree)
		if len(fs) == 0 {
			return gateOut{}, nil
		}
		lines := gateLinesOf(fs)
		var named []string
		for _, f := range fs {
			named = append(named, f.IDs...)
		}
		named = slices.Compact(sorted(named))
		out := gateOut{Refused: true, Lines: lines, Refusal: gateRefusalText(lines), Named: named,
			Scope: tree.neighbours(named), Prints: tree.prints()}
		if scope.enabled(c) {
			out.Baseline = scopedTrackerBaseline(tree)
		} else if active(c) {
			out.Baseline = snapshotTracker(tree)
		}
		return out, nil
	}).Observes(obs)
	name := stateNameOf[S]()

	repair := wf.NewAgent[R, gateRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	rname := stateNameOf[R]()
	var scoped scopeGraphWriter[R]
	inputs := []wf.Input{wf.As("GATE_REFUSAL", wf.Out(g)), wf.Bound("ROOT_EPIC_ID", epic)}
	if scope.Enabled != nil {
		scoped = buildScopeGraphWriter[R](d, rname, epic, scope, stop,
			func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, g).Baseline },
			func(c wf.Ctx) designGraphPlan { return gateRepairPlan(wf.OutputOf(c, repair)) },
			gate, active, repair, keptSpent(keep, spent))
		keep.add(scoped)
		inputs = append(inputs, wf.As("SCOPE_REDIRECT", wf.Out(scoped.Redirect)))
	}

	repair.Spec(tieredPromptFile(stateOf(d, rname), SkillPrompt("super-design/graph-repair-prompt.md"),
		inputs...),
		wf.Attempts(2, repair.To(spent, spentLabel)).
			OnClass(wf.Blocked, repair.To(spent, blockedLabel)),
		append([]wf.Check[gateRepairOut]{graphGateCheckWithMode(gate, func(gateRepairOut) string { return epic }, gateRepairOut{Summary: "repaired tree", Items: admittedDecomposeExample().Items}, scope,
			trackerAdmission(func(o gateRepairOut) ([]WorkItem, []graphEdge) { return o.Items, o.Edges }, active,
				func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, g).Baseline }, func(gateRepairOut, wf.Ctx) string { return "" })),
			gateMembershipCheck(g, epic, scope)}, slices.Concat(gateRepairFormCheck(scope, active),
			scopeGraphRedirectCheck(scoped, func(o gateRepairOut, _ wf.Ctx) designGraphPlan { return gateRepairPlan(o) }, gateRepairOut{Summary: "repaired tree", Operations: scopeGraphExampleGood}, scopeGraphExampleGood))...)...)
	repaired := repair.To(ok, GraphGateRepairedLabel).With(gateClearEffect(name)).Optional()
	if scope.Enabled == nil {
		repair.Then(repaired)
	} else {
		toScope := repair.To(scoped.Prepare, "scope-grade the graph repair proposal")
		repair.Route(func(_ gateRepairOut, c wf.Ctx) wf.Edge[R] {
			if scope.enabled(c) {
				return toScope
			}
			return repaired
		}, toScope, repaired)
		scoped.Done.Then(scoped.Done.To(ok, GraphGateRepairedLabel).With(gateClearEffect(name)).Optional())
	}

	sound := g.To(ok, GraphGateSoundLabel)
	refused := g.To(repair, GraphGateRepairLabel).Optional() // the record is best effort: the repair runs either way
	// The case table validates the verdict; the free-form route, whose
	// closure sees this round's output, picks the edge and carries the
	// findings into the record (a case route reads the previous output).
	refusedEnum := wf.NewEnum(d, "graph-gate/"+name, false, true)
	g.RouteCases(wf.Cases(func(o gateOut) bool { return o.Refused }, refusedEnum,
		wf.On(false, sound), wf.On(true, refused.With(gateStopEffect(name, nil)))))
	candidates := []wf.Edge[S]{sound, refused.With(gateStopEffect(name, nil))}
	var recorded wf.Edge[S]
	if known != nil {
		recorded = g.To(ok, GraphGateKnownGapLabel)
		candidates = append(candidates, recorded)
	}
	g.Route(func(o gateOut, c wf.Ctx) wf.Edge[S] {
		if !o.Refused {
			return sound
		}
		if known != nil {
			if past := known(c); !scope.enabled(c) && len(past) > 0 && !slices.ContainsFunc(o.Lines, func(l string) bool { return !slices.Contains(past, l) }) {
				return recorded
			}
		}
		return refused.With(gateStopEffect(name, o.Lines))
	}, candidates...)
	g.Retry(wf.Attempts(1, g.To(stop, "blocked: the graph gate could not read the task tree")).
		OnClass(wf.Unavailable, g.To(stop, "blocked: the task tree is unreadable for the graph gate")))
	return g
}

// The labels of a routed gate repair's exhausted and Blocked edges
// (graphGateRouted) and of the edges its Spent state takes.
const (
	GraphGateSpentLabel   = "graph gate repair refused twice: route the remaining gate lines"
	GraphGateBlockedLabel = "graph gate repair blocked: route the remaining gate lines"
	GraphGateBackLabel    = "gate lines returned to the step that can act on them"
	GraphGateGapLabel     = "rounds spent: the design proceeds with the gap recorded in its ledger"
	// GraphGateKnownGapLabel labels the edge a routed gate takes when every
	// line it finds is one the design already proceeded past at a gate of
	// this definition.
	GraphGateKnownGapLabel = "graph gate: only the gap already recorded"
)

// gateRoute says where a design-phase repair of the tree goes when it cannot
// make the tree sound: back to the step that can act, then onward with the
// gap recorded. One value serves every gate and tracker repair of a level.
type gateRoute struct {
	// Level names the design level in the ledger entry's key: "root", or a
	// template such as "{localEpicId}".
	Level string
	// Ledger is the level's design ledger, relative to the run's records: the
	// promotion ledger, which the later reviews, the fix rounds and the
	// report read.
	Ledger string
	// Entries numbers the entries these routes write; one counter per
	// definition.
	Entries wf.Counter
	// Instance, when set, names the instance in an entry's heading: a
	// template such as "amend-{loop}-{cycle}". A redesign cycle writes the
	// root's ledger and numbers its entries from 1, as every other cycle of
	// the run does, and the ledger script takes an entry whose heading is
	// already written as written: without the name a later cycle's gap at
	// the same step would be dropped. "" for a level whose ledger and
	// numbering are its own.
	Instance string
	// runtimeIdentity supplies the concrete level and instance for a ledger write.
	runtimeIdentity func(wf.Ctx) (level, instance string)
	// Stop takes an unreadable tree or an unwritable ledger: environment
	// faults nothing in the run can repair.
	Stop              wf.State
	RequireObligation func(wf.Ctx) bool
	Scope             designGraphScope
	// Back, when set, is the step that can act on the gate lines (a level's
	// fix round); it is taken while Left reports a round is left, with
	// BackEffects on the edge (the counter of a round the failure spent).
	Back        wf.State
	Left        func(wf.Ctx) bool
	BackEffects []wf.Effect
	// Keep, when set, is the scoped writers whose failures the route's spent
	// state handles: it writes what their grade kept (sw-tu03).
	Keep *scopeKeepers
	// past collects, per routed gate of the definition, the lines the design
	// proceeded past there; every value made from one newGateRoute shares it.
	past *[]func(wf.Ctx) []string
}

// newGateRoute is a definition's gate route: one per definition, declared
// before its gates. entries names the counter that numbers its ledger
// entries.
func newGateRoute(d *wf.Def, level, ledger, entries string, stop wf.State) gateRoute {
	return gateRoute{Level: level, Ledger: ledger, Entries: d.Counter(entries), Stop: stop, past: new([]func(wf.Ctx) []string)}
}

// keptSpent is the spent state a writer's spent redirect budget goes to:
// spent when it handles the writer's grades, else none (the writer's stop).
func keptSpent(keep *scopeKeepers, spent wf.State) wf.State {
	if keep == nil {
		return nil
	}
	return spent
}

// withKeep is r with its own registry of scoped writers for a spent state.
func (r gateRoute) withKeep() gateRoute {
	r.Keep = &scopeKeepers{}
	return r
}

// withBack is r with a step to return to.
func (r gateRoute) withBack(back wf.State, left func(wf.Ctx) bool, effects ...wf.Effect) gateRoute {
	r.Back, r.Left, r.BackEffects = back, left, effects
	return r
}

// at supplies the runtime identity while leaving the declaration unchanged.
func (r gateRoute) at(c wf.Ctx) gateRoute {
	if r.runtimeIdentity != nil {
		r.Level, r.Instance = r.runtimeIdentity(c)
	}
	return r
}

// gateSpentOut is what a Spent state found: the gate lines the tree still
// raises, the cause the repair reported when it was blocked, and whether the
// lines go back to a step with a round left.
type gateSpentOut struct {
	Lines []string `json:"lines,omitempty"`
	Cause string   `json:"cause,omitempty"`
	Back  bool     `json:"back"`
	// Keep is the decision on a scoped writer's unsettled grade (sw-tu03).
	Keep *scopeKeepOut `json:"keep,omitempty"`
}

// keeping is the spent state's decision on a pending scoped grade, with the
// note joined into the cause its ledger entry carries.
func (o *gateSpentOut) keeping(c wf.Ctx, k *scopeKeepers, scope designGraphScope, tree gateTree) scopeKeeper {
	if !scope.enabled(c) {
		return nil
	}
	w, i := k.pending(c)
	if w == nil {
		return nil
	}
	keep := w.keepDecide(c, tree, o.Cause)
	keep.Keeper = i
	o.Keep = &keep
	if keep.Note != "" {
		o.Cause = strings.TrimPrefix(o.Cause+"; "+keep.Note, "; ")
	}
	return w
}

// ScopeKeptReadBack[G] re-reads the tree after spent state G wrote the
// operations a grade kept, then takes G's ordinary route (sw-tu03).
type ScopeKeptReadBack[G any] struct{}

// The dispositions of a gate entry in the design ledger.
const (
	gateReturned = "returned to the fix round"
	gateGap      = "gap, the design proceeded"
)

// gateLedgerEffect appends a gate entry to r's ledger: the lines the tree
// still raises and the repair's own cause, open when they go back to a fix
// round and a gap when the design proceeds past them. n numbers the entry.
func gateLedgerEffect(r gateRoute, state, n, disposition string, o gateSpentOut) wf.Effect {
	status := "gap"
	if disposition == gateReturned {
		status = "open"
	}
	var body strings.Builder
	for _, l := range o.Lines {
		fmt.Fprintf(&body, "- [%s] graph %s\n", status, strings.Join(strings.Fields(l), " "))
	}
	if o.Cause != "" {
		fmt.Fprintf(&body, "- [%s] %s could not act: %s\n", status, state, strings.Join(strings.Fields(o.Cause), " "))
	}
	if body.Len() == 0 {
		fmt.Fprintf(&body, "- [%s] %s: the repair's hand-back was refused twice; the tree raises no gate line now\n", status, state)
	}
	heading := fmt.Sprintf("## Graph gate at %s (%s): %s", state, r.entryNumber(n), disposition)
	return shell.Effect(wf.KeyOf("gate-ledger", r.Level, state, n),
		shell.RunWith("bash", "-c", promoLedgerScript, "promo-ledger", effectRecordPath(r.Ledger), heading, base64.StdEncoding.EncodeToString([]byte(body.String()))).InTemplate(wf.Template("{workdir}")))
}

// entryNumber is entry n as its heading shows it: n, after the instance's
// name when the route has one.
func (r gateRoute) entryNumber(n string) string {
	if r.Instance == "" {
		return n
	}
	return r.Instance + ", " + n
}

// gateLedgerDeclared is the template candidate a gate entry's edge is
// rendered and hashed with.
func gateLedgerDeclared(r gateRoute, state, disposition string) wf.Effect {
	return shell.Effect(wf.KeyOf("gate-ledger", r.Level, state, "{review}"),
		shell.RunWith("bash", "-c", promoLedgerScript, "promo-ledger", effectRecordPath(r.Ledger), "## Graph gate at "+state+" ("+r.entryNumber("{review}")+"): "+disposition, "{entry}").In("{workdir}"))
}

// gateSpentState builds G, the state a repair's exhausted and Blocked edges
// enter under a gateRoute. It reads the tree again (the repair may have fixed
// part of it), and routes: back to r.Back with the remaining lines written
// into the ledger as open, while that step has a round left; else to onward
// with the lines recorded as a gap. A tree whose data does not decode is
// recorded as its own line; a read that fails is r.Stop's. name is the
// state's name in its ledger entries and counters.
func gateSpentState[G any](gate func(gateTree) []gateFinding, d *wf.Def, epic string, r gateRoute, onward wf.State, name string, admission ...func(wf.Ctx, gateTree) error) *wf.Compute[G, gateSpentOut] {
	obs := gateTreeObs(epic)
	// A backstop past any depth's schedule, as the fix rounds' visit caps are.
	returns := d.Counter(name + "Returns")
	s := wf.NewCompute[G](d, func(c wf.Ctx) (gateSpentOut, error) {
		o := gateSpentOut{Cause: wf.BlockedCause(c), Back: r.Back != nil && r.Left(c) && c.Count(returns) < maxFixRounds}
		tree, err := readGateTree(c, obs)
		if fault := (gateReadFault{}); errors.As(err, &fault) {
			return gateSpentOut{}, err
		} else if err != nil {
			if r.RequireObligation != nil && r.RequireObligation(c) {
				return gateSpentOut{}, err
			}
			o.Lines = []string{err.Error()}
			return o, nil
		}
		if len(admission) != 0 {
			if err := admission[0](c, tree); err != nil {
				return gateSpentOut{}, err
			}
		}
		o.Lines = gateLinesOf(gate(tree))
		o.keeping(c, r.Keep, r.Scope, tree)
		return o, nil
	}).Observes(obs)
	// kept re-reads the tree after the operations a grade kept were written,
	// then routes as s does, with the lines the tree now raises (sw-tu03).
	kept := wf.NewCompute[ScopeKeptReadBack[G]](d, func(c wf.Ctx) (gateSpentOut, error) {
		o := wf.ComputedOf(c, s)
		if wf.EdgeOutcome(c).Failed() {
			return gateSpentOut{}, errors.New("the tracker refused an operation the scope grade kept")
		}
		tree, err := readGateTree(c, obs)
		if err != nil {
			return gateSpentOut{}, err
		}
		if err := r.Keep.list[o.Keep.Keeper].keepVerify(c, tree, *o.Keep); err != nil {
			return gateSpentOut{}, err
		}
		o.Lines = gateLinesOf(gate(tree))
		return o, nil
	}).Observes(obs)
	gapEdge, keptGap := s.To(onward, GraphGateGapLabel), kept.To(onward, GraphGateGapLabel)
	gapDeclared := []wf.Effect{gateLedgerDeclared(r, name, gateGap), r.Entries.Inc()}
	candidates := []wf.Edge[G]{gapEdge.With(append(gapDeclared, scopeKeepRecordDeclared()...)...)}
	keptCandidates := []wf.Edge[ScopeKeptReadBack[G]]{keptGap.With(gapDeclared...)}
	var backEdge wf.Edge[G]
	var keptBack wf.Edge[ScopeKeptReadBack[G]]
	if r.Back != nil {
		backEdge, keptBack = s.To(r.Back, GraphGateBackLabel), kept.To(r.Back, GraphGateBackLabel)
		backDeclared := append([]wf.Effect{gateLedgerDeclared(r, name, gateReturned), r.Entries.Inc(), returns.Inc()}, r.BackEffects...)
		candidates = append(candidates, backEdge.With(append(backDeclared, scopeKeepRecordDeclared()...)...))
		keptCandidates = append(keptCandidates, keptBack.With(backDeclared...))
		wf.Measure(s, "maxFixRounds - "+name+"Returns: every edge back to the fix round raises the counter, and at the cap (or with the depth schedule's rounds spent) the design proceeds with the gap recorded")
	}
	// Only a grade that kept nothing stops the design (sw-cl86, sw-tu03).
	scopeStop := s.To(r.Stop, "scope quarantine: the grade kept nothing of the graph repair").Ends(scopeGraphHandback)
	// Optional: a refused write enters kept, which reads it as the failure.
	write := s.To(kept, "scope redirect revision not accepted: write the operations the grade kept").Optional()
	if r.Scope.Enabled != nil {
		candidates = append(candidates, scopeStop, write.With(scopeKeepDeclared(epic)...))
	}
	ordinary := func(o gateSpentOut, c wf.Ctx, back, gap func(effects ...wf.Effect) []wf.Effect) (bool, []wf.Effect) {
		n := fmt.Sprint(c.Count(r.Entries) + 1)
		if o.Back {
			return true, back(append([]wf.Effect{gateLedgerEffect(r.at(c), name, n, gateReturned, o), r.Entries.Inc(), returns.Inc()}, r.BackEffects...)...)
		}
		return false, gap(gateLedgerEffect(r.at(c), name, n, gateGap, o), r.Entries.Inc())
	}
	s.Route(func(o gateSpentOut, c wf.Ctx) wf.Edge[G] {
		var extra []wf.Effect
		if o.Keep != nil {
			w := r.Keep.list[o.Keep.Keeper]
			switch {
			case o.Keep.Stop:
				return scopeStop
			case o.Keep.writes():
				return write.With(w.keepEffects(c, *o.Keep)...)
			}
			extra = w.keepEffects(c, *o.Keep)
		}
		join := func(effects ...wf.Effect) []wf.Effect { return append(effects, extra...) }
		if back, effects := ordinary(o, c, join, join); back {
			return backEdge.With(effects...)
		} else {
			return gapEdge.With(effects...)
		}
	}, candidates...)
	same := func(effects ...wf.Effect) []wf.Effect { return effects }
	kept.Route(func(o gateSpentOut, c wf.Ctx) wf.Edge[ScopeKeptReadBack[G]] {
		if back, effects := ordinary(o, c, same, same); back {
			return keptBack.With(effects...)
		} else {
			return keptGap.With(effects...)
		}
	}, keptCandidates...)
	// The approved kept writes stop the design only if the tracker refused
	// them or the tree no longer reads as written, as an approved write does.
	unkept := kept.To(r.Stop, "scope quarantine: the kept operations did not read back as written").Ends(scopeGraphHandback)
	kept.Retry(wf.Attempts(1, unkept).OnClass(wf.Unavailable, unkept).OnClass(wf.Blocked, unkept))
	s.Retry(wf.Attempts(1, s.To(r.Stop, "blocked: the task tree is unreadable for the graph gate")).
		OnClass(wf.Unavailable, s.To(r.Stop, "blocked: the task tree is unreadable for the graph gate")).
		OnClass(wf.Blocked, s.To(r.Stop, "the design ledger could not be written: make the run's records dir writable, then resume").Ends(endsEnvironment)))
	return s
}

// TrackerRefusedLabel labels the Blocked route a tree writer takes when the
// tracker refuses one of its writes.
const TrackerRefusedLabel = "tracker refused a write: repair the tree"

// TrackerRepairedLabel labels the edge a tracker repair takes back to the
// writer, which runs again on the repaired tree.
const TrackerRepairedLabel = "tree repaired: write again"

// TrackerRepairSpentLabel labels the over edge of a tracker repair that was
// entered twice: the tracker keeps refusing.
const TrackerRepairSpentLabel = "blocked: the tracker refused the write after two repairs"

// trackerRepair builds the repair a deterministic tree writer's Blocked route
// enters when the tracker refuses a write (graph-gate plan E2). S, entered on
// that route, reads the tree and records where the repair starts: the
// refused write ({blockedCause}), the beads it names, those beads and their
// neighbours as the scope, and a fingerprint per bead. R is an agent given
// that record; it fixes the tree, is checked by the graph gate like a gate
// repair, and goes back to the writer, which reads the
// tree again and applies its writes again (the tracker writes are
// idempotent). Two visits: a third refusal takes the over edge to stop, as
// does a repair that is refused twice or reports blocked. A writer the design
// can go on without uses trackerRepairRouted instead.
func trackerRepair[S, R any](d *wf.Def, epic string, writer, stop wf.State) wf.State {
	return trackerRepairBuild[S, R](d, epic, writer, stop, stop, nil, designGraphScope{}, nil, nil)
}

// trackerRepairRouted is trackerRepair for a write the design can go on
// without (design owner's ruling on eval run r2-sol). A repair that is
// refused twice or reports blocked may still have cleared the refused write,
// so G sends the writer round once more; after that, and when the tracker
// refuses again after two accepted repairs, G records the refused write as a
// gap in r's ledger and goes to onward, the state after the writer. Only an
// unreadable tree reaches r.Stop.
func trackerRepairRouted[S, R, G any](d *wf.Def, epic string, writer, onward wf.State, r gateRoute) wf.State {
	name := stateNameOf[G]()
	retried, repaired := d.Counter(name+"Retried"), d.Counter(name+"Repaired")
	r = r.withKeep()
	obs := gateTreeObs(epic)
	var refusal *wf.Compute[S, gateOut]
	spent := wf.NewCompute[G](d, func(c wf.Ctx) (gateSpentOut, error) {
		cause := wf.ComputedOf(c, refusal).Refusal
		if why := wf.BlockedCause(c); why != "" {
			cause += "; its repair reported: " + why
		}
		o := gateSpentOut{Cause: cause, Back: c.Count(retried) == 0 && c.Count(repaired) < 2}
		if w, _ := r.Keep.pending(c); w != nil && r.Scope.enabled(c) {
			tree, err := readGateTree(c, obs)
			if err != nil {
				return gateSpentOut{}, err
			}
			o.keeping(c, r.Keep, r.Scope, tree)
		}
		return o, nil
	}).Observes(obs)
	// kept re-reads the tree after the operations a grade kept were written,
	// then routes as spent does (sw-tu03).
	kept := wf.NewCompute[ScopeKeptReadBack[G]](d, func(c wf.Ctx) (gateSpentOut, error) {
		o := wf.ComputedOf(c, spent)
		if wf.EdgeOutcome(c).Failed() {
			return gateSpentOut{}, errors.New("the tracker refused an operation the scope grade kept")
		}
		tree, err := readGateTree(c, obs)
		if err != nil {
			return gateSpentOut{}, err
		}
		return o, r.Keep.list[o.Keep.Keeper].keepVerify(c, tree, *o.Keep)
	}).Observes(obs)
	again := spent.To(writer, "repair spent: write once more on the tree it left").With(retried.Inc())
	skip := spent.To(onward, "tracker still refuses: the write is skipped, the gap recorded in the design ledger")
	keptAgain := kept.To(writer, "repair spent: write once more on the tree it left").With(retried.Inc())
	keptSkip := kept.To(onward, "tracker still refuses: the write is skipped, the gap recorded in the design ledger")
	// Only a grade that kept nothing stops the design (sw-cl86, sw-tu03).
	scopeStop := spent.To(r.Stop, "scope quarantine: the grade kept nothing of the tracker repair").Ends(scopeGraphHandback)
	write := spent.To(kept, "scope redirect revision not accepted: write the operations the grade kept").Optional()
	skipDeclared := []wf.Effect{gateLedgerDeclared(r, name, gateGap), r.Entries.Inc()}
	spent.Route(func(o gateSpentOut, c wf.Ctx) wf.Edge[G] {
		var extra []wf.Effect
		if o.Keep != nil {
			w := r.Keep.list[o.Keep.Keeper]
			switch {
			case o.Keep.Stop:
				return scopeStop
			case o.Keep.writes():
				return write.With(w.keepEffects(c, *o.Keep)...)
			}
			extra = w.keepEffects(c, *o.Keep)
		}
		if o.Back {
			return again.With(extra...)
		}
		return skip.With(append([]wf.Effect{gateLedgerEffect(r.at(c), name, fmt.Sprint(c.Count(r.Entries)+1), gateGap, o), r.Entries.Inc()}, extra...)...)
	}, again.With(scopeKeepRecordDeclared()...), skip.With(append(skipDeclared, scopeKeepRecordDeclared()...)...), scopeStop, write.With(scopeKeepDeclared(epic)...))
	kept.Route(func(o gateSpentOut, c wf.Ctx) wf.Edge[ScopeKeptReadBack[G]] {
		if o.Back {
			return keptAgain
		}
		return keptSkip.With(gateLedgerEffect(r.at(c), name, fmt.Sprint(c.Count(r.Entries)+1), gateGap, o), r.Entries.Inc())
	}, keptAgain, keptSkip.With(skipDeclared...))
	unkept := kept.To(r.Stop, "scope quarantine: the kept operations did not read back as written").Ends(scopeGraphHandback)
	kept.Retry(wf.Attempts(1, unkept).OnClass(wf.Unavailable, unkept).OnClass(wf.Blocked, unkept))
	wf.Measure(spent, "1 - "+name+"Retried: the edge back to the writer raises the counter, and the next arrival skips the write")
	spent.Retry(wf.Attempts(1, spent.To(r.Stop, "the refused write could not be read back")).
		OnClass(wf.Blocked, spent.To(r.Stop, "the design ledger could not be written: make the run's records dir writable, then resume").Ends(endsEnvironment)))
	refusal = trackerRepairBuild[S, R](d, epic, writer, r.Stop, spent, []wf.Effect{repaired.Inc()}, r.Scope, r.RequireObligation, r.Keep)
	return refusal
}

// trackerRepairBuild wires the refusal record and its repair: stop takes an
// unreadable tree, spent the repair's exhaustion, its blocked report and its
// third arrival; backEffects ride the accepted repair's edge to the writer.
func trackerRepairBuild[S, R any](d *wf.Def, epic string, writer, stop, spent wf.State, backEffects []wf.Effect, scope designGraphScope, require func(wf.Ctx) bool, keep *scopeKeepers) *wf.Compute[S, gateOut] {
	obs := gateTreeObs(epic)
	g := wf.NewCompute[S](d, func(c wf.Ctx) (gateOut, error) {
		tree, err := readGateTree(c, obs)
		if err != nil {
			return gateOut{}, err
		}
		cause := wf.BlockedCause(c)
		var named []string
		for _, b := range tree.Beads {
			if mentionsID(cause, b.ID) {
				named = append(named, b.ID)
			}
		}
		result := gateOut{Refused: true, Lines: []string{cause}, Refusal: cause, Named: named,
			Scope: tree.neighbours(named), Prints: tree.prints()}
		if scope.enabled(c) {
			result.Baseline = scopedTrackerBaseline(tree)
		}
		return result, nil
	}).Observes(obs)
	repair := wf.NewAgent[R, gateRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	var scoped scopeGraphWriter[R]
	inputs := []wf.Input{wf.As("TRACKER_REFUSAL", wf.Out(g)), wf.Bound("ROOT_EPIC_ID", epic)}
	if scope.Enabled != nil {
		scoped = buildScopeGraphWriter[R](d, stateNameOf[R](), epic, scope, stop,
			func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, g).Baseline },
			func(c wf.Ctx) designGraphPlan { return gateRepairPlan(wf.OutputOf(c, repair)) },
			graphGate, require, repair, keptSpent(keep, spent))
		keep.add(scoped)
		inputs = append(inputs, wf.As("SCOPE_REDIRECT", wf.Out(scoped.Redirect)))
	}

	repair.Spec(tieredPromptFile(stateOf(d, stateNameOf[R]()), SkillPrompt("super-design/tracker-repair-prompt.md"),
		inputs...),
		wf.Attempts(2, repair.To(spent, TrackerRepairSpentLabel)).
			OnClass(wf.Blocked, repair.To(spent, TrackerRepairSpentLabel)),
		append([]wf.Check[gateRepairOut]{graphGateCheckWithMode(graphGate, func(gateRepairOut) string { return epic }, gateRepairOut{Summary: "repaired tree"}, scope),
			gateMembershipCheck(g, epic, scope)}, slices.Concat(gateRepairFormCheck(scope, require),
			scopeGraphRedirectCheck(scoped, func(o gateRepairOut, _ wf.Ctx) designGraphPlan { return gateRepairPlan(o) }, gateRepairOut{Summary: "repaired tree", Operations: scopeGraphExampleGood}, scopeGraphExampleGood))...)...)
	back := repair.To(writer, TrackerRepairedLabel)
	if len(backEffects) > 0 {
		back = back.With(backEffects...)
	}
	if scope.Enabled == nil {
		repair.Then(back)
	} else {
		toScope := repair.To(scoped.Prepare, "scope-grade the tracker repair proposal")
		repair.Route(func(_ gateRepairOut, c wf.Ctx) wf.Edge[R] {
			if scope.enabled(c) {
				return toScope
			}
			return back
		}, toScope, back)
		scoped.Done.Then(scoped.Done.To(writer, TrackerRepairedLabel).With(backEffects...))
	}
	wf.MaxVisits(wf.Const(2), repair.To(spent, TrackerRepairSpentLabel))
	g.ThenTo(repair, "refused write recorded: repair the tree")
	g.Retry(wf.Attempts(1, g.To(stop, "blocked: the task tree is unreadable for the tracker repair")).
		OnClass(wf.Unavailable, g.To(stop, "blocked: the task tree is unreadable for the tracker repair")))
	return g
}

// mentionsID reports whether text names id as a whole token: an id is never
// matched inside a longer one (h3c-ju3.13 is not in h3c-ju3.13.1).
func mentionsID(text, id string) bool {
	for i := 0; ; {
		j := strings.Index(text[i:], id)
		if j < 0 {
			return false
		}
		start, end := i+j, i+j+len(id)
		idChar := func(r byte) bool {
			return r == '.' || r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z'
		}
		before := start == 0 || !idChar(text[start-1])
		after := end == len(text) || !idChar(text[end]) || (text[end] == '.' && (end+1 == len(text) || !idChar(text[end+1])))
		if before && after {
			return true
		}
		i = start + 1
	}
}

// The tracker repairs, one pair per design-time tree writer: S records the
// refused write, R repairs it.
type (
	SweepTrackerRefused        struct{}
	SweepTrackerRepair         struct{}
	SweepWireTrackerRefused    struct{}
	SweepWireTrackerRepair     struct{}
	GraphPassTrackerRefused    struct{}
	GraphPassTrackerRepair     struct{}
	BeadsFiledTrackerRefused   struct{}
	BeadsFiledTrackerRepair    struct{}
	BeadsWireTrackerRefused    struct{}
	BeadsWireTrackerRepair     struct{}
	ApplyPromoTrackerRefused   struct{}
	ApplyPromoTrackerRepair    struct{}
	LocalPromoteTrackerRefused struct{}
	LocalPromoteTrackerRepair  struct{}
	LocalClearTrackerRefused   struct{}
	LocalClearTrackerRepair    struct{}
)

// The Spent states of the design phase's routed repairs (gateSpentState,
// trackerRepairRouted): where a repair that could not make the tree sound, or
// a write the tracker keeps refusing, is routed instead of stopping.
type (
	PromoGateSpent           struct{}
	PromoRepairSpent         struct{}
	SweepGateSpent           struct{}
	GraphPassGateSpent       struct{}
	ScopeSizeGateSpent       struct{}
	CursorGateSpent          struct{}
	RedesignGateSpent        struct{}
	LocalPromoteGateSpent    struct{}
	LocalRepairSpent         struct{}
	SweepTrackerSpent        struct{}
	SweepWireTrackerSpent    struct{}
	GraphPassTrackerSpent    struct{}
	ApplyPromoTrackerSpent   struct{}
	LocalPromoteTrackerSpent struct{}
	BeadsFiledTrackerSpent   struct{}
	BeadsWireTrackerSpent    struct{}
)

// legacyHoldReason marks the one edge kept into a person hold the workflow
// once invented (guard-audit ruling 8: such a hold is a route now). The gate
// and its answers stay so a run adopted while it was held there still finds
// its state.
const legacyHoldReason = "no route of this definition enters this hold any more; the edge keeps the gate for a run adopted while it was held there"

// gateLinesRead is the REPAIR_MODE sentence that hands a fix round the gate
// lines an earlier repair could not clear.
const gateLinesRead = " A `Graph gate at ...` entry of that ledger lists gate lines an earlier repair could not clear: each `[open]` line is this round's work too."

// gateClearEffect removes the refusal record once the repair made the tree
// sound, so a later stop does not report a refusal that was repaired.
func gateClearEffect(state string) wf.Effect {
	return shell.Effect(wf.KeyOf("graph-gate-clear", "{slug}", state),
		shell.RunWith("rm", "-f", effectRecordPath(GraphGateStopPath)))
}

// gateStopEffect records the gate's refusal (the findings ride stdin: they
// carry bead titles, which are free text).
func gateStopEffect(state string, lines []string) wf.Effect {
	if lines == nil {
		lines = []string{}
	}
	b, _ := json.Marshal(lines)
	return shell.Effect(wf.KeyWith("graph-gate-stop", wf.Template("{slug}"), state),
		shell.RunWith("bash", "-c", promoStopScript, "graph-gate-stop", effectRecordPath(GraphGateStopPath), GraphGateRefusedLabel).
			WithStdin(base64.StdEncoding.EncodeToString(b)))
}

func stateNameOf[S any]() string {
	t := fmt.Sprintf("%T", *new(S))
	return t[strings.LastIndex(t, ".")+1:]
}

// promotionGateCheck is the promotion review's check. Promotion is neutral
// to the gate (D1): the tree as these promotions would leave it must raise
// nothing the tree does not already, so a refusal lands on the reviewer's
// answer, in place, not on ApplyPromo. The one promotion the gate refuses is
// of a task that owns one file: decomposing it again only copies it (no-progress,
// hermes-ds 2b).
func promotionGateCheck(epic string, parent ...string) wf.Check[promoOut] {
	return promotionGateCheckWithLimits(epic, func(wf.Ctx) (leafSizeLimits, error) { return defaultLeafSizeLimits(), nil }, parent...)
}

func promotionGateCheckWithLimits(epic string, limitsOf func(wf.Ctx) (leafSizeLimits, error), parent ...string) wf.Check[promoOut] {
	obs := gateTreeObs(epic)
	if len(parent) > 0 {
		obs = shell.Observe(shell.Run("bash", "-c", localPromotionTreeScript, "graph-gate-tree", epic,
			"{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}", parent[0]).In("{workdir}"))
	}
	good := promoOut{Status: promoComplete, Rows: []promoRow{{ID: "example-task", Verdict: promoLeaf, Test: promoNone, Reason: "one feature"}}}
	promoted := promoOut{Status: promoComplete, Rows: []promoRow{{ID: "example-task", Verdict: promoPromote, Test: promoSize, Reason: "multiple subsystems", Size: &TaskSize{Files: []string{"worker.go"}, Criteria: 13, Interfaces: []string{}, OpenQuestions: []string{}}}}}
	issues := promoted
	issues.Status = promoIssues
	issues.Issues = []string{"repair the single-file decomposition before promotion"}
	return wf.Checkf("graph-gate-promotion", func(o promoOut, c wf.Ctx) error {
		tree, err := readGateTree(c, obs)
		if err != nil {
			return err
		}
		reviewed := tree.Root
		if len(parent) > 0 {
			reviewed = tree.ReviewParent
		}
		if err := validatePromotionRows(o, tree, reviewed); err != nil {
			return err
		}
		limits, err := limitsOf(c)
		if err != nil {
			return err
		}
		decision, err := sizedPromotionDecision(o, tree, reviewed, limits)
		if err != nil {
			return err
		}
		// ISSUES goes to decomposition repair, so no promotion is applied.
		// Validate its declarations above, but do not block the repair on
		// findings caused only by a hypothetical promotion.
		if o.Status == promoIssues {
			return nil
		}
		if added := promotionFindings(tree, decision.Promoted); len(added) > 0 {
			return fmt.Errorf("the graph gate refuses the tree these promotions would make. Repair the decomposition, or correct the size declaration with evidence, and resubmit:\n%s", strings.Join(added, "\n"))
		}
		return nil
	}).ObservesFrom(func(promoOut) []wf.Reader { return []wf.Reader{obs} }).
		Accepts(good, wf.ExampleObserved(obs, shell.Result{Stdout: promotionExampleTree})).
		Accepts(promoted, wf.ExampleObserved(obs, shell.Result{Stdout: promotionExampleTree})).
		Accepts(issues, wf.ExampleObserved(obs, shell.Result{Stdout: strings.ReplaceAll(promotionExampleTree, "Worker", "worker.go")})).
		Refuses(promoOut{Status: promoIssues, Rows: []promoRow{{ID: "example-task", Verdict: promoLeaf, Test: promoNone, Reason: "contradictory leaf", Size: promoted.Rows[0].Size}}}, "promotion size: example-task requires verdict promote and test size", wf.ExampleObserved(obs, shell.Result{Stdout: promotionExampleTree})).
		Refuses(promoOut{Status: promoComplete, Rows: []promoRow{{ID: "example-task", Verdict: promoLeaf, Test: promoSize, Reason: "conflicting size claim"}}}, `promotion verdicts: leaf needs test none: example-task; expected direct child ids: ["example-task"]`, wf.ExampleObserved(obs, shell.Result{Stdout: promotionExampleTree})).
		Refuses(promoOut{Status: promoComplete}, `promotion verdicts: missing verdict rows; expected direct child ids: ["example-task"]`, wf.ExampleObserved(obs, shell.Result{Stdout: promotionExampleTree})).
		Refuses(promoted, "the graph gate refuses the tree these promotions would make. Repair the decomposition, or correct the size declaration with evidence, and resubmit:\ngate: no-progress promoted task owns one file worker.go · example-task \"worker\"", wf.ExampleObserved(obs, shell.Result{Stdout: strings.ReplaceAll(promotionExampleTree, "Worker", "worker.go")}))
}

const promotionExampleTree = `{"root":"example-root","reviewParent":"example-root","tree":[{"id":"example-root","issue_type":"epic"},{"id":"example-task","title":"worker","parent":"example-root","issue_type":"task","metadata":{"sp_owns":["Worker"],"sp_size":{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}}}]}`

// promotionFindings is the gate lines the tree would gain if the promoted
// beads became epics.
func promotionFindings(tree gateTree, promoted []string) []string {
	before := gateLinesOf(graphGate(tree))
	after := tree
	after.Beads = slices.Clone(tree.Beads)
	for i, b := range after.Beads {
		if slices.Contains(promoted, b.ID) {
			after.Beads[i].Type = "epic"
		}
	}
	var added []string
	for _, l := range gateLinesOf(graphGate(after)) {
		if !slices.Contains(before, l) {
			added = append(added, l)
		}
	}
	return added
}

// The gate states (graphGateState), one after each deterministic writer;
// the lint in graphgate_lint_test.go pins that every tree write reaches one.
type (
	// SweepGated: after SweepWire (the sweep bead and its edges).
	SweepGated struct{}
	// PromoGated: after ApplyPromo (the promotions).
	PromoGated struct{}
	// LocalPromoteGated: after a local level's promotions.
	LocalPromoteGated struct{}
	// RedesignGated: after BeadsWire (the redesign's beads, edges and supersedes).
	RedesignGated struct{}
	// FixGated: after FixWire (the fix beads and their sweep edges).
	FixGated struct{}
	// RegressionGated: after the fix-regression beads, into the regression pass.
	RegressionGated struct{}
	// RegressionBlockedGated: after the fix-regression beads, re-entry blocked.
	RegressionBlockedGated struct{}
	// SweepRepairGated: after the sweep repair beads.
	SweepRepairGated struct{}
)

// GraphPassGated: after the graph pass's added edges (GraphPassApply).
type GraphPassGated struct{}

// Each gate's repair (graphGateState's R): an agent scoped to the refused
// beads, named after its gate.
type (
	SweepGateRepair             struct{}
	PromoGateRepair             struct{}
	LocalPromoteGateRepair      struct{}
	RedesignGateRepair          struct{}
	FixGateRepair               struct{}
	RegressionGateRepair        struct{}
	RegressionBlockedGateRepair struct{}
	SweepRepairGateRepair       struct{}
	GraphPassGateRepair         struct{}
	LedgerFixerGateRepair       struct{}
	LedgerOnwardGateRepair      struct{}
	LedgerDecisionGateRepair    struct{}
)

// graphEdgesCheck is the graph judge's check (plan A5): its added edges are
// laid on the tree as read, and an add is refused when it names a bead not in
// the tree or when the tree with it breaks a gate rule it did not break
// before (a cycle, a producer after its consumer). Nothing is applied until
// every add passes.
func graphEdgesCheck(epic string) wf.Check[graphProposal] {
	obs := gateTreeObs(epic)
	return wf.Checkf("graph-gate-edges", func(o graphProposal, c wf.Ctx) error {
		if len(o.Adds) == 0 {
			return nil
		}
		tree, err := readGateTree(c, obs)
		if err != nil {
			return err
		}
		lines := edgeAddFindings(tree, o.Adds)
		if len(lines) == 0 {
			return nil
		}
		return fmt.Errorf("the graph gate refuses these added edges: drop each add the lines name (an added blocker must not form a cycle or make a producer wait on its consumer) and resubmit:\n%s", strings.Join(lines, "\n"))
	}).ObservesFrom(func(graphProposal) []wf.Reader { return []wf.Reader{obs} }).
		Accepts(graphProposal{}, wf.ExampleObserved(obs, shell.Result{Stdout: graphCheckGoodTree})).
		Refuses(graphProposal{Adds: []graphEdge{{Dependent: "example-task", Blocker: "example-task"}}},
			"the graph gate refuses these added edges: drop each add the lines name (an added blocker must not form a cycle or make a producer wait on its consumer) and resubmit:\ngate: add example-task <- example-task · not two distinct beads of the tree",
			wf.ExampleObserved(obs, shell.Result{Stdout: graphCheckGoodTree}))
}

// edgeAddFindings is the gate lines the adds would cause: an add that names
// no two distinct beads of the tree, and every finding of the tree with the
// adds laid on it that the tree without them does not have.
func edgeAddFindings(tree gateTree, adds []graphEdge) []string {
	before := map[string]bool{}
	for _, l := range gateLinesOf(graphGate(tree)) {
		before[l] = true
	}
	var lines []string
	with := gateTree{Root: tree.Root, Env: tree.Env, Beads: slices.Clone(tree.Beads)}
	for _, e := range adds {
		di := slices.IndexFunc(with.Beads, func(b gateBead) bool { return b.ID == e.Dependent })
		bi := slices.IndexFunc(with.Beads, func(b gateBead) bool { return b.ID == e.Blocker })
		if di < 0 || bi < 0 || e.Dependent == e.Blocker {
			lines = append(lines, fmt.Sprintf("gate: add %s <- %s · not two distinct beads of the tree", e.Dependent, e.Blocker))
			continue
		}
		b := with.Beads[di]
		b.Blocks = append(slices.Clone(b.Blocks), e.Blocker)
		with.Beads[di] = b
	}
	for _, l := range gateLinesOf(graphGate(with)) {
		if !before[l] {
			lines = append(lines, l)
		}
	}
	return lines
}

// factsEffect writes a bead's typed facts into its metadata (graph-gate A1),
// for a writer that files the bead through bd.Create (whose Issue has no
// metadata). Idempotent: the same values are written.
func factsEffect(key wf.Key, f beadFacts) wf.Effect {
	enc := func(v any) string {
		b, _ := json.Marshal(v)
		if string(b) == "null" {
			return "[]"
		}
		return string(b)
	}
	// The typed adapter builds the argv: the agent-written lists are only the
	// part after each key's '=' (reference workflow S3a).
	values := map[string]string{metaOwns: enc(f.Owns), metaConsumes: enc(f.Consumes), metaReplaces: enc(f.Replaces)}
	if f.Size != nil {
		values[metaSize] = enc(f.Size)
	}
	if f.SeamClass != "" {
		values[metaSeamClass] = enc(f.SeamClass)
	}
	return bd.SetMetadata(key, f.ID, values)
}

// repointDependents is a blocker edge onto each superseded bead's replacement
// for every open bead blocked by the old one, unless have already holds it.
func repointDependents(t gateTree, sup []beadReplacement, have []beadDep) []beadDep {
	var out []beadDep
	held := func(work, blocker string) bool {
		return slices.ContainsFunc(append(slices.Clone(have), out...), func(d beadDep) bool { return d.WorkID == work && d.BlockerID == blocker })
	}
	by := map[string]gateBead{}
	for _, b := range t.Beads {
		by[b.ID] = b
	}
	// Reachability includes the edges this wiring proposes and the repoints
	// already chosen, not only the pre-write tree: bd refuses an edge that
	// closes a cycle with an edge applied earlier in the same wiring.
	propose := func(work, blocker string) {
		if b, ok := by[work]; ok {
			b.Blocks = append(slices.Clone(b.Blocks), blocker)
			by[work] = b
		}
	}
	for _, d := range have {
		propose(d.WorkID, d.BlockerID)
	}
	w := newWaits(t.Root, t.Beads, by)
	replaced := map[string]string{}
	for _, r := range sup {
		replaced[r.Old] = r.Replacement
	}
	for _, r := range sup {
		for _, b := range t.Beads {
			if !b.open() || b.ID == r.Replacement || !slices.Contains(b.Blocks, r.Old) || slices.Contains(b.Blocks, r.Replacement) || held(b.ID, r.Replacement) {
				continue
			}
			if replaced[b.ID] == r.Replacement {
				continue // replaced by the same bead in this wiring: its edge is dropped (staleBlockers), not moved
			}
			if w.waitsOn(r.Replacement, b.ID) {
				continue // the replacement waits on this dependent: an edge would close a cycle
			}
			out = append(out, beadDep{Work: b.Title, Blocker: "replacement of " + r.Old, WorkID: b.ID, BlockerID: r.Replacement})
			propose(b.ID, r.Replacement)
		}
	}
	return out
}

// acyclicDeps keeps each candidate edge whose blocker does not already wait on
// its dependent through the tree plus the edges in have and those kept before
// it, and a self-edge never; it returns the kept and the dropped edges.
func acyclicDeps(t gateTree, have, candidates []beadDep) (kept, dropped []beadDep) {
	by := map[string]gateBead{}
	for _, b := range t.Beads {
		by[b.ID] = b
	}
	propose := func(work, blocker string) {
		if b, ok := by[work]; ok {
			b.Blocks = append(slices.Clone(b.Blocks), blocker)
			by[work] = b
		}
	}
	for _, d := range have {
		propose(d.WorkID, d.BlockerID)
	}
	w := newWaits(t.Root, t.Beads, by)
	for _, d := range candidates {
		if d.WorkID == d.BlockerID || w.waitsOn(d.BlockerID, d.WorkID) {
			dropped = append(dropped, d)
			continue
		}
		kept = append(kept, d)
		propose(d.WorkID, d.BlockerID)
	}
	return kept, dropped
}

// inheritFacts gives each replacement that carries no facts of its own (the
// amend record types none) the facts of the bead it supersedes, as the tree
// read holds them: the replacement takes over the old bead's allocation, so
// its consumers keep a producer.
func inheritFacts(t gateTree, sup []beadReplacement, facts []beadFacts) []beadFacts {
	out := slices.Clone(facts)
	for _, r := range sup {
		if slices.ContainsFunc(out, func(f beadFacts) bool { return f.ID == r.Replacement }) {
			continue
		}
		i := slices.IndexFunc(t.Beads, func(b gateBead) bool { return b.ID == r.Old })
		if i < 0 {
			continue
		}
		if old := t.Beads[i]; len(old.Owns)+len(old.Consumes)+len(old.Replaces) > 0 || old.Size != nil {
			out = append(out, beadFacts{ID: r.Replacement, Owns: old.Owns, Consumes: old.Consumes, Replaces: old.Replaces, Size: old.Size})
		}
	}
	return out
}
