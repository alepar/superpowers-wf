package superauto

import (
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
// by a gate state: its tree comes from a typed record, nothing can repair it
// in place, so a refusal stops the run with the findings recorded.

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
func gateMembershipCheck[S any](g *wf.Compute[S, gateOut], epic string) wf.Check[gateRepairOut] {
	obs := gateMembersObs(epic)
	return wf.Checkf("graph-gate-membership", func(_ gateRepairOut, c wf.Ctx) error {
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
func graphGateCheck[O any](epicOf func(O) string, typed func(O, wf.Ctx) []WorkItem, example O) wf.Check[O] {
	return graphGateCheckWith(graphGate, epicOf, typed, example)
}

// graphGateCheckWith is graphGateCheck over the given gate rules; production
// passes graphGate, and only a mutation test passes anything else.
func graphGateCheckWith[O any](gate func(gateTree) []gateFinding, epicOf func(O) string, _ func(O, wf.Ctx) []WorkItem, example O) wf.Check[O] {
	return wf.Checkf("graph-gate", func(out O, c wf.Ctx) error {
		if epicOf(out) == "" {
			return nil // no epic named: the writer's own check refuses that
		}
		tree, err := readGateTree(c, gateTreeObs(epicOf(out)))
		if fault := (gateReadFault{}); errors.As(err, &fault) {
			return gateCouldNotRun(err)
		} else if err != nil {
			return err // the tree's own data: the writer's to fix
		}
		lines := gateLinesOf(gate(tree))
		if len(lines) == 0 {
			return nil
		}
		return fmt.Errorf("%s", gateRefusalText(lines))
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
	Refused bool              `json:"refused"`
	Lines   []string          `json:"lines,omitempty"`
	Refusal string            `json:"refusal,omitempty"`
	Named   []string          `json:"named,omitempty"`
	Scope   []string          `json:"scope,omitempty"`
	Prints  map[string]string `json:"prints,omitempty"`
}

// gateRepairOut is a gate repair's answer.
type gateRepairOut struct {
	Summary string `json:"summary"`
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
// a Compute over the tree under epic that routes to ok when it is sound. No
// gate ends a run (plan D2): a refusal goes to R, a repair agent scoped to
// the refused beads and their neighbours, whose output passes the gate before
// it goes on to ok. Only the repair's exhaustion reaches stop, and the
// findings are in GraphGateStopPath, written on the refusal and removed by a
// successful repair. S names the gate state, R its repair.
func graphGateState[S, R any](d *wf.Def, epic string, ok, stop wf.State) *wf.Compute[S, gateOut] {
	return graphGateStateWith[S, R](graphGate, d, epic, ok, stop)
}

// graphGateStateWith is graphGateState over the given gate rules (see
// graphGateCheckWith).
func graphGateStateWith[S, R any](gate func(gateTree) []gateFinding, d *wf.Def, epic string, ok, stop wf.State) *wf.Compute[S, gateOut] {
	obs := gateTreeObs(epic)
	g := wf.NewCompute[S, gateOut](d, func(c wf.Ctx) (gateOut, error) {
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
		return gateOut{Refused: true, Lines: lines, Refusal: gateRefusalText(lines), Named: named,
			Scope: tree.neighbours(named), Prints: tree.prints()}, nil
	}).Observes(obs)
	name := stateNameOf[S]()

	repair := wf.NewAgent[R, gateRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	rname := stateNameOf[R]()
	repair.Spec(tieredPromptFile(stateOf(d, rname), SkillPrompt("super-design/graph-repair-prompt.md"),
		wf.As("GATE_REFUSAL", wf.Out(g)), wf.Bound("ROOT_EPIC_ID", epic)),
		wf.Retry[R](wf.Const(2), repair.To(stop, GraphGateRefusedLabel)).
			OnClass(wf.Blocked, repair.To(stop, GraphGateRefusedLabel)),
		graphGateCheckWith(gate, func(gateRepairOut) string { return epic }, nil, gateRepairOut{Summary: "repaired tree"}), gateMembershipCheck(g, epic))
	repaired := repair.To(ok, GraphGateRepairedLabel).With(gateClearEffect(name)).Optional()
	repair.Then(repaired)

	sound := g.To(ok, GraphGateSoundLabel)
	refused := g.To(repair, GraphGateRepairLabel).Optional() // the record is best effort: the repair runs either way
	// The case table validates the verdict; the free-form route, whose
	// closure sees this round's output, picks the edge and carries the
	// findings into the record (a case route reads the previous output).
	refusedEnum := wf.NewEnum(d, "graph-gate/"+name, false, true)
	g.RouteCases(wf.Cases[S, gateOut](func(o gateOut) bool { return o.Refused }, refusedEnum,
		wf.On(false, sound), wf.On(true, refused.With(gateStopEffect(name, nil)))))
	g.Route(func(o gateOut, _ wf.Ctx) wf.Edge[S] {
		if !o.Refused {
			return sound
		}
		return refused.With(gateStopEffect(name, o.Lines))
	}, sound, refused.With(gateStopEffect(name, nil)))
	g.Retry(wf.Retry[S](wf.Const(1), g.To(stop, "blocked: the graph gate could not read the task tree")).
		OnClass(wf.Unavailable, g.To(stop, "blocked: the task tree is unreadable for the graph gate")))
	return g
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
// idempotent). Two visits: a third refusal takes the over edge to stop.
func trackerRepair[S, R any](d *wf.Def, epic string, writer, stop wf.State) wf.State {
	obs := gateTreeObs(epic)
	g := wf.NewCompute[S, gateOut](d, func(c wf.Ctx) (gateOut, error) {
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
		return gateOut{Refused: true, Lines: []string{cause}, Refusal: cause, Named: named,
			Scope: tree.neighbours(named), Prints: tree.prints()}, nil
	}).Observes(obs)
	repair := wf.NewAgent[R, gateRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	repair.Spec(tieredPromptFile(stateOf(d, stateNameOf[R]()), SkillPrompt("super-design/tracker-repair-prompt.md"),
		wf.As("TRACKER_REFUSAL", wf.Out(g)), wf.Bound("ROOT_EPIC_ID", epic)),
		wf.Retry[R](wf.Const(2), repair.To(stop, TrackerRepairSpentLabel)).
			OnClass(wf.Blocked, repair.To(stop, TrackerRepairSpentLabel)),
		graphGateCheck(func(gateRepairOut) string { return epic }, nil, gateRepairOut{Summary: "repaired tree"}), gateMembershipCheck(g, epic))
	back := repair.To(writer, TrackerRepairedLabel)
	repair.Route(func(gateRepairOut, wf.Ctx) wf.Edge[R] { return back }, back)
	wf.MaxVisits(wf.Const(2), repair.To(stop, TrackerRepairSpentLabel))
	toRepair := g.To(repair, "refused write recorded: repair the tree")
	g.Route(func(gateOut, wf.Ctx) wf.Edge[S] { return toRepair }, toRepair)
	g.Retry(wf.Retry[S](wf.Const(1), g.To(stop, "blocked: the task tree is unreadable for the tracker repair")).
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

// gateClearEffect removes the refusal record once the repair made the tree
// sound, so a later stop does not report a refusal that was repaired.
func gateClearEffect(state string) wf.Effect {
	return shell.Effect(wf.KeyOf("graph-gate-clear", "{slug}", state),
		shell.Run("rm", "-f", inRecords(GraphGateStopPath)))
}

// gateStopEffect records the gate's refusal (the findings ride stdin: they
// carry bead titles, which are free text).
func gateStopEffect(state string, lines []string) wf.Effect {
	if lines == nil {
		lines = []string{}
	}
	b, _ := json.Marshal(lines)
	return shell.Effect(wf.KeyOf("graph-gate-stop", "{slug}", state),
		shell.Run("bash", "-c", promoStopScript, "graph-gate-stop", inRecords(GraphGateStopPath), GraphGateRefusedLabel).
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
	for _, r := range sup {
		for _, b := range t.Beads {
			if !b.open() || b.ID == r.Replacement || !slices.Contains(b.Blocks, r.Old) || slices.Contains(b.Blocks, r.Replacement) || held(b.ID, r.Replacement) {
				continue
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
