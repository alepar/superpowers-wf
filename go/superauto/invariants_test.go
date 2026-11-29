package superauto

import (
	"fmt"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// One structural test per lane A §3.1 invariant. Each walks wf.Inspect of the
// definition (recursing into Children where the enforcing element lives in a
// sub-definition) and names the enforcing element in its failure message. No
// test runs an executor or a simulation; invariantEnforcement records which
// invariants the structure alone settles and which still need the executor.

// invariantEnforcement has one row per §3.1 invariant (N 1-20) and one row per
// §4 runtime obligation the invariants do not number (21, 22). Structure is
// true when the shape of the definition settles the invariant, false when the
// executor must also behave (journal, lock, lease, sandbox, timing).
var invariantEnforcement = []struct {
	N         int
	Element   string
	Structure bool
}{
	{1, "terminal markers == stopSet; no non-terminal state without an outgoing edge", true},
	{2, "every Sub's Exits map covers each child terminal with a declared parent edge", true},
	{3, "finish/FinishReady (ReadyFacts: report exists, phase, status) is the Finish child's start state; not-ready routes to the hand-off (HandOffCheck), never a stall (vision A3)", true},
	{4, "finish/Menu and finish/ConfirmDiscard are Reserved gates with no Policy rule; finish/Merge is entered only from Menu", true},
	{5, "FileFixBeads edge effects: bd.update_status, bd.create (bd.IssueKey), bd.dep_add (topFixDepReason); designIssue I3 triple", true},
	{6, "counters roastCodeRound, redesignCycles.code, roastDesignRound, redesignCycles.design appear only as inc effects; CapThrashTest and AmendDesign Budgets", true},
	{7, "ConvergedTest converged edge writes run-field roastCodeExit; FinalSHAGate cannot reach RoastCode", true},
	{8, "script Cases on ConvergedTest, StepBack, ScopeFilter, Report and redesign-cycle/AmendChecked; agent states carry no case rows", true},
	{9, "ScopeFilter Cases over ScopeDispositions exits; FileFixBeads is entered only from PunchProject, which follows ScopeFilter", true},
	{10, "ResumeDiscovery successor entry per phase boundary; an ended run is never replayed, a successor enters over the durable state", false},
	{11, "every external effect carries a non-? Key (bd.IssueKey, git.Merge key, run-field/run-phase keys); crash recovery needs the executor", false},
	{12, "no write effect inside the Code Sub window beyond bd and the keyed git.merge; Round Map instances may conflict and the task Rebase route resolves it (no declared write set); agent file writes need the sandbox", false},
	{13, "task/Merge holds the run-key lock merge; every git.merge effect lands on an edge into the lock-holding Merge state; wf.Hold runs incoming-edge effects under the lock; lint hold-effect-outside", false},
	{14, "ConvergedTest bad-report edge writes roastCodeExit degraded; ReadyProbe unavailable edges reach CodeOutage; ReportCollect gap edges retain (collectionGap marker plus the collectionGaps counter that CapThrashTest and ConvergedTest read to block re-entry)", false},
	{15, "ReportSweep uses paired measurement proof and persisted reviewed-repair bounds, entered only after FinalSHAGate; no repair for invalid evidence; quiet-host timing is prose", false},
	{16, "finish/RootAcceptance (RootGateOf: ready and menu-accepted) and super-code/StandaloneAcceptance: only the closing gate edges carry root bd.close; CloseReady --exclude-root", true},
	{17, "finish/CleanupStop and CleanupRemove route survived, unknown, unverified and bad-input to RecordCleanup; removal states entered only from CleanupStop", true},
	{18, "Report and ReportStalled run report-status; ReportRender reaches Finish only through Report", true},
	{19, "no Sub or Map in the tree has child superauto; no edge re-enters PreflightTracker; StaleGate follow edge keeps the recorded skillSource", true},
	{20, "ReportCollect Cases include the gaps exit, which continues to CodeLanded and retains the gap (collectionGaps, read by the CapThrashTest and ConvergedTest guards); ReportCollect consumes the producer's codeBuckets", true},
	{21, "task/Review routes an INVALID verdict on its case edge to Blocker, whose reason carries the reviewer's; a failed or refused attempt is re-dispatched once per visit by Review's own Retry(Const(2)) (one visit per implementation pass), then exhausts to Blocker (runtime: INVALID -> BLOCKED with its reason)", false},
	{22, "super-code/RoundEnd: a no-progress round with no swallowed null routes to CodeStalled at once; one with a null retries up to twice (nullRounds scoped to progressRounds), the third stops as CodeOutage or CodeStalled (6.8 bounded null-retry); top-level Code stalled exit collects with the stalled status (runtime: stall)", false},
}

func TestInvariantTableComplete(t *testing.T) {
	t.Parallel()
	seen := map[int]int{}
	for _, r := range invariantEnforcement {
		seen[r.N]++
		if strings.TrimSpace(r.Element) == "" {
			t.Errorf("invariant %d has an empty Element", r.N)
		}
	}
	for n := 1; n <= 22; n++ {
		if seen[n] != 1 {
			t.Errorf("invariant %d has %d rows, want exactly 1", n, seen[n])
		}
	}
	if len(seen) != 22 {
		t.Errorf("table has rows for %d distinct numbers, want 22 (1-20 plus the two §4 runtime rows)", len(seen))
	}
	for _, n := range []int{11, 13, 21, 22} {
		for _, r := range invariantEnforcement {
			if r.N == n && r.Structure {
				t.Errorf("invariant %d is a runtime obligation: Structure must be false", n)
			}
		}
	}
}

// ---------------------------------------------------------------- helpers

// invEffects lists every effect string on every edge of s.
func invEffects(s wf.StateView) []string {
	var out []string
	for _, e := range s.Edges {
		out = append(out, e.Effects...)
	}
	return out
}

// invEdge returns s's edge with the given label.
func invEdge(t *testing.T, s wf.StateView, label string) wf.EdgeView {
	t.Helper()
	for _, e := range s.Edges {
		if e.Label == label {
			return e
		}
	}
	t.Fatalf("%s has no edge %q (edges %v)", s.Name, label, edgeLabels(s))
	return wf.EdgeView{}
}

// invCaseEdge returns the edge a Cases row of s routes value to. A row routed by
// a Route closure has no single edge and fails the test.
func invCaseEdge(t *testing.T, s wf.StateView, value string) wf.EdgeView {
	t.Helper()
	if s.Cases == nil {
		t.Fatalf("%s has no Cases table", s.Name)
	}
	for _, c := range s.Cases.Cases {
		if c[0] == value {
			if c[1] == "(route)" {
				t.Fatalf("%s case %q is routed by a closure", s.Name, value)
			}
			return invEdge(t, s, c[1])
		}
	}
	t.Fatalf("%s has no case %q (cases %v)", s.Name, value, s.Cases.Cases)
	return wf.EdgeView{}
}

// invRouteEdges returns the candidate edges of the OnRoute row of s for value,
// in declaration order. A row that is not a route case fails the test.
func invRouteEdges(t *testing.T, s wf.StateView, value string) []wf.EdgeView {
	t.Helper()
	if s.Cases == nil {
		t.Fatalf("%s has no Cases table", s.Name)
	}
	labels, ok := s.Cases.Routes[value]
	if !ok {
		t.Fatalf("%s case %q is not a route case (routes %v)", s.Name, value, s.Cases.Routes)
	}
	var out []wf.EdgeView
	for _, l := range labels {
		out = append(out, invEdge(t, s, l))
	}
	return out
}

// invIncoming lists, sorted, the states of states that have an edge to dst.
func invIncoming(states []wf.StateView, dst string) []string {
	set := map[string]bool{}
	for _, s := range states {
		for _, e := range s.Edges {
			if e.To == dst {
				set[s.Name] = true
			}
		}
	}
	var out []string
	for n := range set {
		out = append(out, n)
	}
	sort.Strings(out)
	return out
}

// invOnlyFrom fails unless every edge into dst comes from one of allowed.
func invOnlyFrom(t *testing.T, enforcing string, states []wf.StateView, dst string, allowed ...string) {
	t.Helper()
	got := invIncoming(states, dst)
	if len(got) == 0 {
		t.Errorf("%s: nothing enters %s, the test would be vacuous", enforcing, dst)
	}
	for _, src := range got {
		if !slices.Contains(allowed, src) {
			t.Errorf("%s: %s -> %s is not an allowed entry (allowed %v)", enforcing, src, dst, allowed)
		}
	}
}

// invStates returns the states of the named definition of the tree.
func invStates(t *testing.T, name string) []wf.StateView { return findDef(t, topView(t), name).States }

// invTerminals lists the names of the terminal states of states.
func invTerminals(states []wf.StateView) []string {
	var out []string
	for _, s := range states {
		if s.Kind == "terminal" {
			out = append(out, s.Name)
		}
	}
	return out
}

// invAllEffects calls fn for every edge effect of every state of every
// definition in the tree.
func invAllEffects(v wf.DefView, fn func(def string, s wf.StateView, effect string)) {
	walkDefs(v, func(dv wf.DefView) {
		for _, s := range dv.States {
			for _, ef := range invEffects(s) {
				fn(dv.Name, s, ef)
			}
		}
	})
}

// invReachesAvoiding reports whether dst is reachable from src without passing
// through avoid.
func invReachesAvoiding(states []wf.StateView, src, dst, avoid string) bool {
	next := map[string][]string{}
	for _, s := range states {
		for _, e := range s.Edges {
			next[s.Name] = append(next[s.Name], e.To)
		}
	}
	seen := map[string]bool{src: true, avoid: true}
	q := []string{src}
	for len(q) > 0 {
		n := q[0]
		q = q[1:]
		if n == dst {
			return true
		}
		for _, m := range next[n] {
			if !seen[m] {
				seen[m] = true
				q = append(q, m)
			}
		}
	}
	return false
}

// ---------------------------------------------------------------- 1-5

func TestInvariant01ClosedStopSet(t *testing.T) {
	t.Parallel()
	v := topView(t)
	got, want := invTerminals(v.States), slices.Clone(stopSet)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("terminal markers %v differ from stopSet %v: a run may end only in the closed stop set", got, want)
	}
	// A state without an outgoing edge would be an implicit stop outside the set.
	walkDefs(v, func(dv wf.DefView) {
		for _, s := range dv.States {
			if s.Kind != "terminal" && len(s.Edges) == 0 {
				t.Errorf("%s/%s has no outgoing edge: an implicit stop outside the stop set", dv.Name, s.Name)
			}
		}
	})
}

func TestInvariant02ExplicitTransitions(t *testing.T) {
	t.Parallel()
	subs := 0
	walkDefs(topView(t), func(dv wf.DefView) {
		for _, s := range dv.States {
			if s.Kind != "sub" {
				continue
			}
			subs++
			var child *wf.DefView
			for i := range dv.Children {
				if dv.Children[i].Name == s.Child {
					child = &dv.Children[i]
				}
			}
			if child == nil {
				t.Errorf("%s/%s: child %s is not in the walk", dv.Name, s.Name, s.Child)
				continue
			}
			terms := invTerminals(child.States)
			for _, term := range terms {
				label, ok := s.Exits[term]
				if !ok {
					t.Errorf("%s/%s: Exits has no entry for %s's terminal %s: a return would be an implicit stop", dv.Name, s.Name, child.Name, term)
					continue
				}
				if !slices.Contains(edgeLabels(s), label) {
					t.Errorf("%s/%s: exit %s maps to %q, which is not a declared edge (edges %v)", dv.Name, s.Name, term, label, edgeLabels(s))
				}
			}
			for term := range s.Exits {
				if !slices.Contains(terms, term) {
					t.Errorf("%s/%s: Exits names %s, which is not a terminal of %s", dv.Name, s.Name, term, child.Name)
				}
			}
		}
	})
	if subs < 8 {
		t.Errorf("found %d Sub states in the tree, want at least 8; the walk lost the Subs", subs)
	}
}

func TestInvariant03FinishGateI2(t *testing.T) {
	t.Parallel()
	v := topView(t)
	fin := findDef(t, v, "finish")
	ready := fin.States[0]
	if ready.Name != "FinishReady" || ready.Kind != "compute" || !strings.HasSuffix(ready.Output, "ReadyFacts") {
		t.Fatalf("finish start state is %s (%s, output %q), want the FinishReady compute over ReadyFacts: gate I2 must be the first thing the Finish Sub does",
			ready.Name, ready.Kind, ready.Output)
	}
	// The three file predicates (report.md exists, run.md phase, report status)
	// are the gate's facts; Ready is their conjunction.
	var fields []string
	for i, rt := 0, reflect.TypeFor[ReadyFacts](); i < rt.NumField(); i++ {
		fields = append(fields, rt.Field(i).Name)
	}
	if want := []string{"ReportExists", "Phase", "Status", "Ready", "ReviewReady", "ReviewAcceptance"}; !slices.Equal(fields, want) {
		t.Errorf("ReadyFacts fields %v, want %v: the three file predicates and their conjunction", fields, want)
	}
	if e := invCaseEdge(t, ready, "true"); e.To != "VerifyTests" {
		t.Errorf("FinishReady true routes to %s, want VerifyTests", e.To)
	}
	notReady := invCaseEdge(t, ready, "false")
	if notReady.To != "HandOffCheck" {
		t.Errorf("FinishReady false routes to %s, want HandOffCheck: a run never ends without a hand-off (vision A3)", notReady.To)
	}
	if term := findState(t, fin, "FinishStalled"); term.Kind != "terminal" || term.Outcome != "stalled" {
		t.Errorf("FinishStalled is %s/%s, want a stalled terminal", term.Kind, term.Outcome)
	}
	if got := topState(t, "Finish").Exits["FinishStalled"]; got == "" {
		t.Error("Finish Sub does not map FinishStalled: a failed gate would be an implicit stop")
	}
	// Every way into the Finish Sub starts at FinishReady, and no edge writes
	// phase: finish before the gate has read the phase (the gate requires
	// phase == report).
	invOnlyFrom(t, "Finish", v.States, "Finish", "Report", "ResumeDiscovery")
	for _, s := range v.States {
		for _, e := range s.Edges {
			if e.To != "Finish" {
				continue
			}
			for _, ef := range e.Effects {
				if strings.Contains(ef, "run-phase/{slug}/"+string(PhaseFinish)) {
					t.Errorf("%s -> Finish writes phase: finish (%s) before FinishReady evaluates it; I2 requires the predicates first", s.Name, ef)
				}
			}
		}
	}
}

func TestInvariant04ReservedMerge(t *testing.T) {
	t.Parallel()
	v := topView(t)
	reserved := map[string]bool{}
	walkDefs(v, func(dv wf.DefView) {
		for _, s := range dv.States {
			if s.Kind == "gate" && s.Reservation == "reserved" {
				reserved[s.Name] = true
			}
		}
	})
	for _, name := range []string{"Menu", "ConfirmDiscard"} {
		if !reserved[name] {
			t.Errorf("gate finish/%s is not reserved: the merge decision must be human-only", name)
		}
	}
	walkDefs(v, func(dv wf.DefView) {
		for _, r := range dv.Policy {
			if reserved[r.Gate] {
				t.Errorf("%s: Policy rule answers %s, a reserved gate", dv.Name, r.Gate)
			}
		}
	})
	// Merging into base is entered only through the reserved menu.
	fin := invStates(t, "finish")
	invOnlyFrom(t, "finish/Merge", fin, "Merge", "Menu")
	if got := invCaseEdge(t, findState(t, findDef(t, v, "finish"), "Menu"), "merge"); got.To != "Merge" {
		t.Errorf("Menu merge answer routes to %s, want Merge", got.To)
	}
	// ... and the merge gate's escape hatches never lead past it.
	if invReachesAvoiding(fin, "FinishReady", "Merge", "Menu") {
		t.Error("finish/Merge is reachable from FinishReady without passing the reserved Menu gate")
	}
}

func TestInvariant05TrackerWriteShape(t *testing.T) {
	t.Parallel()
	fix := topState(t, "ScopeApplyFix")
	var create, dep, upd string
	for _, ef := range append(invEffects(fix), invEffects(topState(t, "FixWire"))...) {
		switch {
		case strings.HasPrefix(ef, "bd.create key="):
			create = ef
		case strings.HasPrefix(ef, "bd.dep_add key="):
			dep = ef
		case strings.HasPrefix(ef, "bd.update_status key="):
			upd = ef
		}
	}
	if !strings.HasPrefix(create, "bd.create key=bd/sp:{epicId}/fix-code-") {
		t.Errorf("ScopeApplyFix bd.create effect %q: want a bd.IssueKey (bd/<label>/<title>) under the sp:{epicId} label", create)
	}
	if !strings.HasPrefix(dep, "bd.dep_add key=fix/dep/") {
		t.Errorf("FixWire bd.dep_add effect %q: want a keyed dependency edge", dep)
	}
	if upd == "" {
		t.Error("ScopeApplyFix has no keyed bd.update_status (reopen the epic)")
	}
	// The dependency reason is an effect argument, which the walk does not show;
	// the definition takes it from topFixDepReason, so check that.
	if !regexp.MustCompile(`^blocked-by \{[^}]+\}: consumes \S`).MatchString(fmt.Sprintf(topFixDepReason, "{fix.id}", "src/x.go:1")) {
		t.Errorf("topFixDepReason %q: want a `blocked-by <id>: consumes ...` line", topFixDepReason)
	}
	// The I3 flag triple is typed in designIssue, which FileFixBeads and the
	// regression bead file through.
	is := designIssue("t", "d")
	if is.Parent == "" || !is.NoInheritLabels || is.RootLabel == "" {
		t.Errorf("designIssue %+v: want the I3 triple (Parent, NoInheritLabels, RootLabel)", is)
	}
	// Regression filing follows the verified scope receipt. The two approved
	// candidates preserve the collection-gap re-entry decision.
	reg := topState(t, "ScopeApplyRegression")
	var cands []wf.EdgeView
	for _, e := range reg.Edges {
		if e.Fallback == "" && (gateTarget(topView(t).States, e.To) == "RegressionPass" || gateTarget(topView(t).States, e.To) == "LedgerCheck") {
			cands = append(cands, e)
		}
	}
	if len(cands) != 2 {
		t.Fatalf("ScopeApplyRegression has %d regression candidates, want the re-entry and the blocked edge", len(cands))
	}
	for _, e := range cands {
		if len(e.Effects) != 1 {
			t.Fatalf("regression candidate %q has effects %v, want the bead", e.Label, e.Effects)
		}
		if !strings.HasPrefix(e.Effects[0], "bd.create key=") || !strings.Contains(e.Effects[0], "fix-regression-{round}") {
			t.Errorf("regression candidate %q effects[0] = %q, want the keyed fix-regression bd.create", e.Label, e.Effects[0])
		}
	}
}

// ---------------------------------------------------------------- 6-10

func TestInvariant06MonotoneCounters(t *testing.T) {
	t.Parallel()
	v := topView(t)
	top, design := findDef(t, v, "superauto"), findDef(t, v, "super-design")
	// roastDesignRound is declared by both parents of the redesign cycle:
	// super-design counts the design phase, the top level the code loop's
	// amend design roasts (the cycle's own instance is fresh per entry).
	counters := map[string][]wf.DefView{
		"roastCodeRound": {top}, "redesignCycles.code": {top},
		"roastDesignRound": {design, top}, "redesignCycles.design": {design},
	}
	for name, owners := range counters {
		for _, owner := range owners {
			if !slices.Contains(owner.Counters, name) {
				t.Errorf("%s does not declare counter %s", owner.Name, name)
			}
		}
	}
	incs := map[string]int{}
	invAllEffects(v, func(def string, s wf.StateView, ef string) {
		for name := range counters {
			if !strings.Contains(ef, name) {
				continue
			}
			// "inc x/name" raises the counter x scoped to name, not name itself.
			if strings.HasPrefix(ef, "inc ") && strings.HasSuffix(ef, "/"+name) {
				continue
			}
			if ef != "inc "+name {
				t.Errorf("%s/%s: effect %q touches counter %s other than by inc: counters are monotone, never reset", def, s.Name, ef, name)
				continue
			}
			incs[name]++
		}
	})
	for name := range counters {
		if incs[name] == 0 {
			t.Errorf("counter %s is never incremented anywhere in the tree", name)
		}
	}
	if got, want := topState(t, "CapThrashTest").MaxVisits, strconv.Itoa(maxFixRounds+1); got != want {
		t.Errorf("CapThrashTest Budget %q, want %s (a backstop past the deepest depth schedule)", got, want)
	}
	if got, want := topState(t, "AmendDesign").MaxVisits, strconv.Itoa(MaxFixDepthCycles); got != want {
		t.Errorf("AmendDesign Budget %q, want %s (one redesign per cycle)", got, want)
	}
	// The design loop follows the depth schedule (StepBackAllowed bounds the
	// redesigns, designRoastCap the rounds); its caps are backstops.
	if got, want := findState(t, design, "DesignRoast").MaxVisits, strconv.Itoa(maxFixRounds+1); got != want {
		t.Errorf("super-design/DesignRoast Budget %q, want the backstop %s", got, want)
	}
	if got, want := findState(t, design, "Amend").MaxVisits, strconv.Itoa(MaxFixDepthCycles); got != want {
		t.Errorf("super-design/Amend Budget %q, want the backstop %s", got, want)
	}
}

// isEffect reports whether the rendered effect string e is the effect head
// (adapter.op key=...), ignoring the trailing sorted args Inspect appends.
func isEffect(e, head string) bool { return e == head || strings.HasPrefix(e, head+" ") }

// hasEffectHead reports whether any effect in es is the effect head.
func hasEffectHead(es []string, head string) bool {
	return slices.ContainsFunc(es, func(e string) bool { return isEffect(e, head) })
}

func TestInvariant07LoopExitMarker(t *testing.T) {
	t.Parallel()
	v := topView(t)
	conv := topState(t, "ConvergedTest")
	const marker = "shell.run key=run-field/{slug}/roastCodeExit/"
	converged := invCaseEdge(t, conv, "converged")
	if !loopExitsAt(converged.To) || !hasEffectHead(converged.Effects, marker+"converged") {
		t.Errorf("ConvergedTest converged edge -> %s %v: want FinalSHAGate with the roastCodeExit marker written on the edge", converged.To, converged.Effects)
	}
	// The marker is written on the edge that exits ConvergedTest, before any
	// bead is filed; ScopeApplyRegression owns two approved filing candidates
	// and preserves the existing block on re-entry with a collection gap.
	toItems := invCaseEdge(t, conv, "converged-with-regression")
	if toItems.To != "RegressionItems" || len(toItems.Effects) == 0 || !hasEffectHead(toItems.Effects[:1], marker+"converged") {
		t.Errorf("ConvergedTest regression edge -> %s %v: want RegressionItems with the roastCodeExit marker written first", toItems.To, toItems.Effects)
	}
	wantTo := map[string]string{
		"scope-approved regression repairs filed":                          "RegressionPass",
		"scope-approved regression repairs filed, collection gap retained": "LedgerCheck", // the code-roast exit, escalate-only on a gap
	}
	for label, to := range wantTo {
		if e := invEdge(t, topState(t, "ScopeApplyRegression"), label); gateTarget(topView(t).States, e.To) != to {
			t.Errorf("ScopeApplyRegression candidate %q -> %s, want %q", label, e.To, to)
		}
	}
	for _, name := range []string{"CapThrashTest", "ScopeFilter", "FileFixBeads"} {
		found := false
		for _, ef := range invEffects(topState(t, name)) {
			found = found || strings.HasPrefix(ef, marker)
		}
		if !found {
			t.Errorf("%s has no exit edge that writes the roastCodeExit marker", name)
		}
	}
	// Once the loop leaves for FinalSHAGate no further round starts.
	for _, round := range []string{"RoastCode", "ReenterCode", "AmendDesign", "StepBackAgent", "ScopeAgent"} {
		if reaches(v.States, "FinalSHAGate", round) {
			t.Errorf("FinalSHAGate reaches %s: a round could start after the loop-exit marker", round)
		}
	}
}

func TestInvariant08ValidatedRouting(t *testing.T) {
	t.Parallel()
	v := topView(t)
	validators := map[string]string{
		"StepBack": "step-back-check", "Report": "report-status",
	}
	for name, script := range validators {
		s := topState(t, name)
		if s.Kind != "command" || s.Cases == nil || !strings.Contains(strings.Join(s.Argv, " "), script) {
			t.Errorf("%s: kind %q cases %v argv %v, want a %s command routed by Cases", name, s.Kind, s.Cases, s.Argv, script)
		}
	}
	// ConvergedTest reads the roast's typed results and routes on the five
	// verdicts of a closed enum; no script and no markdown is read.
	if s := topState(t, "ConvergedTest"); s.Kind != "compute" || s.Cases == nil || len(s.Cases.Cases) != 5 {
		t.Errorf("ConvergedTest: kind %q cases %v, want a compute routed by the five converged-verdict cases", s.Kind, s.Cases)
	}
	amend := findState(t, findDef(t, v, "redesign-cycle"), "AmendChecked")
	if amend.Kind != "command" || !strings.Contains(strings.Join(amend.Argv, " "), "amend-check") {
		t.Errorf("redesign-cycle/AmendChecked: kind %q argv %v, want the amend-check validator command", amend.Kind, amend.Argv)
	}
	// AmendChecked needs its typed command result so the successful route can
	// bind the exact validated coverage bytes to the commit. Cases would pass
	// only the exit case and context. TestAmendPublishesOnlyValidatedCoverage
	// verifies that a non-success exit cannot commit or publish even if it
	// prints a coverage receipt.
	wantAmendRoutes := map[string]string{
		"ok": "SpecsCommitted",
		"validated amendment: grade frozen candidate":              "AmendScopeFreeze",
		"spec committed: present coverage proposal":                "AmendCoverageProposed",
		"rejected: restore specs, re-dispatch Amend Mode once":     "Started",
		"aborted — amend rejected twice":                           "AmendGiveUp",
		"rejected follow-up: restore specs and record the outcome": "AmendRejectedAttempt",
		"bad invocation: fix the call and re-run, no restore":      "AmendChecked",
		"conflict amendment failed its one scoped check":           "AmendGiveUp",
	}
	if routes := slices.Compact(slices.Sorted(slices.Values(amend.Route))); len(routes) != len(wantAmendRoutes) {
		t.Errorf("AmendChecked routes = %v, want only the validator outcomes", routes)
	}
	for label, target := range wantAmendRoutes {
		if edge := invEdge(t, amend, label); edge.To != target {
			t.Errorf("AmendChecked %q -> %s, want %s", label, edge.To, target)
		}
	}
	// These dispatch and settlement states route on typed round facts,
	// captured task ranges, receipt obligations and workflow counters.
	// Pin their candidate labels and targets where Cases cannot express
	// the typed effect payload.
	roundRoutes := map[string]map[string]string{
		"CodeRoastCycle": {"dispatch the frozen code roast": "RoastCode"},
		"RoundArg":       {"round named, select its current work": "CodeRoundWork"},
		"CodeRoundWork": {
			"earlier and unknown findings: the current fix batch only": "LedgerCheck",
			"inspect the current report":                               "ConvergedTest",
		},
		"CodeAfterFix": {
			"verify only the landed Blocking fixes":                      "CodeVerifyBlockingFixes",
			"collection call never repaired after checking landed fixes": "StopHard",
			"re-entry did not drain: finish the current fix batch":       "LedgerCheck",
			"collection gap retained after fix verification":             "LedgerCheck",
			"qualifying fix landed: roast round":                         "CodeRoastCycle",
			"finish the current fix batch":                               "LedgerCheck",
		},
		"CodeFixLandingHistory": {"accepted task ranges retained: relaunch code": "ReenterCode"},
		"CodeKeptAdmission": {
			"no kept findings need a brief":                     "FinalSHAGate",
			"open kept findings need briefs":                    "CodeKeptBrief",
			"previously briefed findings still have open gates": "CodeKeptChecked",
		},
		"CodeKeptChecked": {
			"kept findings briefed or recorded as limitations":                                                 "FinalSHAGate",
			"brief gate changes written: re-admit":                                                             "CodeKeptAdmission",
			"kept findings still need briefs: inspect CodeKeptChecked and resume after briefing them":          "StopRestart",
			"kept brief gates did not settle after rechecking: inspect CodeKeptChecked and repair the tracker": "StopRestart",
		},
		"AmendRounds": {
			"amend applied: re-enter code":                            "ReenterCode",
			"amend applied: plan the remaining compulsory code fixes": "ScopeAgent",
		},
	}
	for _, s := range v.States {
		switch s.Kind {
		case "terminal", "sub", "map":
			continue
		}
		// ReportSweep only transports its typed RunResult to one keyed artifact;
		// all receipt/proof policy remains in downstream Cases.
		// RegressionItems routes on a list its own script already validated
		// (report-verdict --complete exits 4 on a bad grammar, which is the retry
		// edge), and its closure reads that list and a counter, never free text.
		// This is a one-success-edge verifier, not a text-routing decision.
		// Its only failures stop directly; no route can report success on a gap.
		if s.Name == "ReportPairInvalidChecked" {
			if s.Retry == nil || s.Retry.MaxConst != 1 || len(s.Route) != 1 || s.Route[0] != "report invalidation persisted" || len(s.Edges) != 3 || invEdge(t, s, "report invalidation persisted").To != "ReportStalled" ||
				invEdge(t, s, "report invalidation verification failed").To != "StopStalled" || invEdge(t, s, "report invalidation readback unavailable").To != "StopStalled" {
				t.Errorf("invalidation verifier gained a policy route or lost its stop: %+v", s)
			}
			continue
		}
		// StepKeys, StepBackAgent and ScopeFilter transport a typed result to one
		// keyed file (the round's keys, the step-back record, the dispositions)
		// and branch on nothing but whether the typed result was readable; the
		// files they write are checked by the edge check that follows each.
		// LedgerCheck, LedgerKeep, LedgerSpentKeep and LedgerDecide (the code-roast ledger exit)
		// route on ledgerCheckOut.Route, a closed enum computed from the parsed
		// typed ledger, and write that ledger on the chosen edge: no text.
		// A graph gate's repair (*GateRepair) has one edge: its output passes
		// the graph gate or is refused in place, and routes on nothing.
		// The code fix round's plan states (fix-loop-depth §2) transport a
		// typed result to one keyed file (the work items, the plan, the
		// impasse's plan, the conflict step-back record) or hand it on
		// (CodeFixCrossCheck to CodeFixConflicts, which branches on a closed
		// enum): none routes on text.
		// StepTriggers reads the ledger's `triggers:` line into two typed
		// booleans and has one result edge: it routes on nothing.
		codePlan := map[string]bool{"CodeFixWorkItems": true, "CodeFixPropose": true, "CodeFixCrossCheck": true, "CodeFixImpasse": true, "CodeConflictStepBack": true, "CodeDisputesSettled": true, "CodeFixUnavailable": true,
			"CodeKeptBrief": true, "CodeKeptFailed": true} // both transport typed briefs or limitations to verification
		if want, ok := roundRoutes[s.Name]; ok {
			if s.Kind != "compute" || len(s.Route) != len(want) {
				t.Errorf("%s: kind %q and routes %v, want a compute with routes %v", s.Name, s.Kind, s.Route, want)
			}
			for label, target := range want {
				if edge := invEdge(t, s, label); edge.To != target {
					t.Errorf("%s route %q -> %s, want %s", s.Name, label, edge.To, target)
				}
			}
			continue
		}
		scopeState := slices.Contains([]string{
			"ScopeApplyDesign", "ScopeApplyReview", "ScopeApplyFix", "ScopeApplyRegression", "ScopeApplySweep",
			"ScopeRetainDesign", "ScopeCorrectDesign", "ScopeCheckDesign",
			"ScopeReviseFix", "ScopeReviseRegression", "ScopeReviseSweep",
			"ScopeReadReplacement", "ScopeSettleReplacement", "ScopeCorrectionGate", "ScopeFixHold",
		}, s.Name)
		for _, marker := range []string{"ScopeGraphPrepare[", "ScopeGraphApply[", "ScopeGraphReadBack[", "ScopeGraphRedirected[", "ScopeGraphHeld[", "ScopeGraphVerdict["} {
			scopeState = scopeState || strings.HasPrefix(s.Name, marker)
		}
		if s.Cases == nil && !scopeState && !strings.HasSuffix(s.Name, "GateRepair") && s.Name != "RegressionItems" && s.Name != "ReportSweep" &&
			s.Name != "StepKeys" && s.Name != "StepTriggers" && s.Name != "StepBackAgent" && s.Name != "ScopeFilter" &&
			s.Name != "LedgerCheck" && s.Name != "LedgerKeep" && s.Name != "LedgerSpentKeep" && s.Name != "LedgerDecide" && !codePlan[s.Name] {
			t.Errorf("%s (%s) has no Cases table: a Route closure would route on text the walk cannot see", s.Name, s.Kind)
		}
		// ConflictAgent and SweepFix route on the one boolean their output
		// contract declares (resolved, fixed): the engine's output schema types it,
		// so the table branches on a validated bool, never on free text.
		if s.Kind == "agent" && s.Cases != nil && len(s.Cases.Cases) > 0 && s.Name != "ConflictAgent" && s.Name != "SweepFix" {
			t.Errorf("agent %s routes on its own output (%d case rows); only scripts, computes and gates may branch", s.Name, len(s.Cases.Cases))
		}
	}
	// An agent's output reaches a branch only through the validating script.
	// (StepBackAgent's edge writes its rendered record and hands it to StepBack;
	// the edge is not Optional, so a record not written stops it.)
	for agent, next := range map[string]string{"StepBackAgent": "StepBack", "ScopeAgent": "ScopeFilter"} {
		found := false
		for _, e := range topState(t, agent).Edges {
			if e.Fallback == "" && e.Class == "" && e.To == next && !(agent == "StepBackAgent" && e.Optional) {
				found = true
			}
		}
		if !found {
			t.Errorf("agent %s does not hand its output to validator %s", agent, next)
		}
	}
}

func TestInvariant09BlockingInScope(t *testing.T) {
	t.Parallel()
	v := topView(t)
	// Dispositions, hence the Blocking-always-in-scope rule, are computed from
	// the filter agent's typed result by ComputeScope (TestComputeScope pins the
	// rule): the agent's answer reaches the fix beads only through ScopeFilter.
	if s := topState(t, "ScopeFilter"); s.Kind != "compute" {
		t.Errorf("ScopeFilter is a %s, want the compute that applies the scope rules", s.Kind)
	}
	// PunchItems only reads the projected list for FileFixBeads, which a route
	// closure can only see as an earlier state's output.
	// LedgerItems is the code-roast exit's route-back: its items are ledger
	// entries, not the agent's answer.
	// The code fix round's plan states (fix-loop-depth §2) carry the same
	// items on: Planned only drops an impassed entry's item and adds its
	// planned change to the rest, it never adds an item.
	invOnlyFrom(t, "FileFixBeads", v.States, "FileFixBeads", "PunchItems", "LedgerItems",
		"CodeFixWorkItems", "CodeFixPropose", "CodeFixCrossCheck", "CodeFixConflicts", "CodeFixImpasse", "CodeFixUnavailable")
	invOnlyFrom(t, "PunchItems", v.States, "PunchItems", "PunchProject")
	invOnlyFrom(t, "PunchProject", v.States, "PunchProject", "ScopeFilter")
	// The dispositions edge writes the scope record; it is not Optional, so a
	// record not written stops it before PunchProject.
	for _, e := range topState(t, "ScopeFilter").Edges {
		if e.To == "PunchProject" && e.Optional {
			t.Errorf("ScopeFilter -> PunchProject (%s) is Optional: an unwritten scope record would reach the fix beads", e.Label)
		}
	}
	if invReachesAvoiding(withoutState(v.States, "CodeRouteBack"), "ScopeAgent", "FileFixBeads", "ScopeFilter") {
		t.Error("ScopeAgent reaches FileFixBeads without passing ScopeFilter")
	}
}

func TestInvariant10ReplayNotRedo(t *testing.T) {
	t.Parallel()
	// A successor never replays a predecessor's journal: it enters at a phase
	// boundary (successorEntry) and the durable state (epic, beads, branch,
	// records) carries the rest.
	r := topState(t, "ResumeDiscovery")
	// A successor with an epic must rebind the pre-Code scope receipt. Only
	// the approved edge empties the stale sweep record and launches Code.
	for key, want := range map[topResume]string{resumeDesign: "Design", resumeRoastDesign: "Design", resumeCode: "ScopeGradeDesign"} {
		if e := invCaseEdge(t, r, string(key)); e.To != want {
			t.Errorf("ResumeDiscovery %s -> %s, want %s", key, e.To, want)
		}
	}
	hasKey := func(e wf.EdgeView, key string) bool {
		return slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.Contains(ef, " key="+key) })
	}
	if e := invCaseEdge(t, r, string(resumeCode)); hasKey(e, "sweep-record/") || hasKey(e, "run-phase/") {
		t.Errorf("ResumeDiscovery released effects before the scope recheck: %v", e.Effects)
	}
	if e := invEdge(t, topState(t, "ScopeApplyDesign"), "scope-approved successor at code"); e.To != "Code" ||
		!hasKey(e, "sweep-record/") || !hasKey(e, "run-phase/") {
		t.Errorf("approved successor does not reset stale sweep evidence and set phase before Code: %+v", e)
	}
	// The fresh path's edge removes a carried sweep record (a successor that
	// finds no worktree carries one), then goes on to Flags either way.
	if e := invCaseEdge(t, r, "none"); e.To != "Flags" || !e.Optional || !hasKey(e, "sweep-reset/") {
		t.Errorf("ResumeDiscovery none -> %s (optional %v, effects %v), want Flags either way after the sweep reset", e.To, e.Optional, e.Effects)
	}
	if e := invCaseEdge(t, r, "many"); e.To != "StopAsk" {
		t.Errorf("ResumeDiscovery many -> %s, want StopAsk", e.To)
	}
	if e := invCaseEdge(t, r, "unrecorded"); e.To != "StopAsk" {
		t.Errorf("ResumeDiscovery unrecorded -> %s, want StopAsk (no epic: phase 1 never got that far)", e.To)
	}
	if n := len(r.Cases.Cases); n != len(resumeKeys) {
		t.Errorf("ResumeDiscovery has %d cases, want one per successor entry plus none, many and unrecorded (%d)", n, len(resumeKeys))
	}
}

// ---------------------------------------------------------------- 11-15

func TestInvariant11IdempotentEffects(t *testing.T) {
	t.Parallel()
	var nonIdem []string
	external := 0
	invAllEffects(topView(t), func(def string, s wf.StateView, ef string) {
		if strings.HasPrefix(ef, "inc ") {
			return
		}
		external++
		where := def + "/" + s.Name + ": " + ef
		switch {
		case !strings.Contains(ef, " key="):
			t.Errorf("%s has no key", where)
		case strings.HasSuffix(ef, "key=?"):
			t.Errorf("%s has a missing Key (key=?): an effect with no key cannot be checked after a crash", where)
		case strings.HasSuffix(ef, "key=non-idempotent"):
			nonIdem = append(nonIdem, where)
		}
		if strings.HasPrefix(ef, "bd.create key=") && !strings.HasPrefix(ef, "bd.create key=bd/") {
			t.Errorf("%s: bead filing must dedupe by label + title (bd.IssueKey)", where)
		}
		if strings.Contains(ef, "rebase") {
			t.Errorf("%s: base merges never rebase", where)
		}
	})
	if external < 20 {
		t.Errorf("only %d external effects found in the tree; the walk lost them", external)
	}
	if len(nonIdem) > 0 {
		t.Errorf("non-idempotent effects %v: the NonIdempotent reason is not part of the walk; none are expected in super-auto", nonIdem)
	}
}

// snapshotWriteAllowed admits the exact snapshot operation and its bounded
// destinations, including the script's temporary siblings of run.md/progress.
// A matching key alone cannot authorize another command or destination.
func snapshotWriteAllowed(effect string) bool {
	const prefix = "shell.run key=code-snapshot/{invocationId}/{snapshotKey} argv="
	const suffix = ` dir="" stdin="{snapshot}\x00{progressInput}\x00{buckets}\x00{evidence}"`
	if !strings.HasPrefix(effect, prefix) || !strings.HasSuffix(effect, suffix) {
		return false
	}
	// Inspector strings use Go quoting (%q), not JSON: typed paths contain
	// a control-byte marker rendered as \x1e. Compare the complete argv so
	// recognizing that marker cannot authorize a different script or path.
	argv := []string{"bash", "-c", codeSnapshotScript, "code-snapshot",
		inRecords(RunMDPath), "{snapshotKey}", inRecords("{codeProgressPath}"), inRecords(worktreesKeptPath), inRecords(PlanWorkspacePath + "/{epic}-plan.md"), progressLedgerScript, inRecords(FormatPath), runRecordAsset}
	quoted := make([]string, len(argv))
	for i, arg := range argv {
		quoted[i] = fmt.Sprintf("%q", arg)
	}
	return effect == prefix+"["+strings.Join(quoted, ", ")+"]"+suffix
}

func TestSnapshotWriteFenceRejectsOtherDestinations(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(Code().Def())
	s := findState(t, v, "DrainedSnapshot")
	effect := invEffects(s)[0]
	if !snapshotWriteAllowed(effect) {
		t.Fatalf("bounded snapshot rejected: %s", effect)
	}
	for _, changed := range []string{
		strings.Replace(effect, fmt.Sprintf("%q", inRecords(RunMDPath)), fmt.Sprintf("%q", inRecords("../arbitrary/run.md")), 1),
		strings.Replace(effect, "{codeProgressPath}", "arbitrary/progress.md", 1),
		strings.Replace(effect, `dir=""`, `dir="/another/tree"`, 1),
		strings.Replace(effect, "code-snapshot/{invocationId}", "another-operation/{invocationId}", 1),
		strings.Replace(effect, `"{snapshotKey}",`, `"{snapshot}",`, 1),
		strings.Replace(effect, `stdin="{snapshot}\x00{progressInput}\x00{buckets}\x00{evidence}"`, `stdin="{snapshot}"`, 1),
		strings.TrimSuffix(effect, ` stdin="{snapshot}\x00{progressInput}\x00{buckets}\x00{evidence}"`),
		strings.Replace(effect, fmt.Sprintf("%q", runRecordAsset), fmt.Sprintf("%q", "/tmp/other-writer.mjs"), 1),
	} {
		if changed == effect || snapshotWriteAllowed(changed) {
			t.Errorf("snapshot fence accepted changed operation/destination: %s", changed)
		}
	}
}

// requireCheckedSnapshot pins the write and its success consumer before a
// terminal/review. A direct terminal edge or an unchecked write fails here.
func requireCheckedSnapshot(t *testing.T, v wf.DefView, name, target string) {
	t.Helper()
	s := findState(t, v, name)
	if len(s.Edges) != 1 || len(s.Edges[0].Effects) != 1 || !snapshotWriteAllowed(s.Edges[0].Effects[0]) {
		t.Fatalf("%s lacks one bounded snapshot write: %+v", name, s)
	}
	check := findState(t, v, s.Edges[0].To)
	if len(check.Edges) != 3 || invEdge(t, check, "snapshot persisted").To != target {
		t.Fatalf("%s snapshot success is not checked before %s: %+v", name, target, check)
	}
	requireSnapshotStopEdges(t, check, "snapshot verification failed", "snapshot readback unavailable")
}

func requireSnapshotStopEdges(t *testing.T, check wf.StateView, failed, unavailable string) {
	t.Helper()
	read := func(name, file string) string {
		return fmt.Sprintf(`shell.run argv=["bash", "-c", %q, %q, %q] dir=""`, progressFileReadScript, name, inRecords(file))
	}
	wantReads := []string{fmt.Sprintf(`shell.run argv=["node", %q, "read", "--run", %q] dir=""`, runRecordAsset, inRecords(RunMDPath)),
		read("format", FormatPath), read("progress-records", PlanWorkspacePath+"/"+progressSidecarName), read("progress", ProgressLedgerPath)}
	if !slices.Equal(check.Observes, wantReads) || check.Retry == nil || check.Retry.MaxConst != 1 {
		t.Fatalf("%s lacks bounded checked file readback: %+v", check.Name, check)
	}
	bad, down := invEdge(t, check, failed), invEdge(t, check, unavailable)
	if bad.To != "CodeOutage" || bad.Fallback != "exhausted" || down.To != "CodeOutage" || down.Class != "unavailable" {
		t.Fatalf("%s retries or accepts a failed snapshot: failed=%+v unavailable=%+v", check.Name, bad, down)
	}
}

// requireRoundSnapshotRoute preserves the original destination behind the
// shared consumer. Counter and cleanup effects still belong to the producing edge.
func requireRoundSnapshotRoute(t *testing.T, v wf.DefView, label, persisted, target string) wf.EdgeView {
	t.Helper()
	edge := invEdge(t, findState(t, v, "RoundEnd"), label)
	if edge.To != "RoundSnapshotWritten" {
		t.Fatalf("RoundEnd %q bypasses snapshot check: %+v", label, edge)
	}
	check := findState(t, v, edge.To)
	requireSnapshotStopEdges(t, check, "round snapshot verification failed", "round snapshot readback unavailable")
	if next := invEdge(t, check, persisted); next.To != target {
		t.Fatalf("checked round %q -> %s, want %s", label, next.To, target)
	}
	return edge
}

func TestInvariant12WriteFences(t *testing.T) {
	t.Parallel()
	v := topView(t)
	code := topState(t, "Code")
	if code.Kind != "sub" || code.Child != "super-code" {
		t.Fatalf("Code is %s over %q, want a Sub over super-code", code.Kind, code.Child)
	}
	shellWrite := func(effect, key, script, dir string, args ...string) bool {
		argv := []string{`"bash"`, `"-c"`, strconv.Quote(script)}
		for _, arg := range args {
			argv = append(argv, strconv.Quote(arg))
		}
		want := fmt.Sprintf("shell.run key=%s argv=[%s] dir=%q", key, strings.Join(argv, ", "), dir)
		return effect == want || strings.HasPrefix(effect, want+" ")
	}
	// These exits write the code buckets, and the unresolved conflict exit
	// also records the report phase, after the coordinator has returned.
	for _, edge := range code.Edges {
		for _, ef := range edge.Effects {
			reportPhase := edge.To == "ReportStatusSnapshot" && edge.Label == "requirement conflict: report with acceptance open" &&
				shellWrite(ef, "run-phase/{slug}/report", runPhaseScript, "{workdir}", "run-field", "phase", "report", "{records}/run.md", runRecordAsset)
			if !reportPhase && !strings.HasPrefix(ef, "shell.run key=run-buckets/") {
				t.Errorf("Code Sub edge carries effect %q: the parent writes nothing while the coordinator runs", ef)
			}
		}
	}
	conflictRecord := func(effect, key, path string) bool {
		return shellWrite(effect, "requirement-conflict-record/"+key, scopeRecordScript, "{integrationWorktree}",
			"requirement-conflict-record", path, key)
	}
	codeRecordOrTrackerWrite := func(state, effect string) bool {
		const history = "{records}/requirement-conflicts.jsonl"
		const landings = "{records}/requirement-conflict-landings.jsonl"
		switch state {
		case "ReviewShape":
			return shellWrite(effect, "scope-final-review-source/", scopePresentScript, "{workdir}",
				"coverage-file", "{records}/"+scopedReviewSourcePath)
		case "RoundEnd":
			return conflictRecord(effect, "{landingKey}", landings)
		case "ResolveRequirementConflict":
			return shellWrite(effect, "requirement-conflict-checkpoint/{conflictId}", scopePresentScript, "{integrationWorktree}",
				"requirement-conflict-checkpoint", "{records}/requirement-conflict-checkpoint.json")
		case "PinRequirementConflict":
			return conflictRecord(effect, "{conflictId}-started", history) || conflictRecord(effect, "{producerLanding}", landings)
		case "RecordRequirementConflictDirection":
			return conflictRecord(effect, "{conflictId}-direction", history)
		case "ResumeAfterRequirementConflict", "ConflictFinishDependenciesChecked":
			return conflictRecord(effect, "{conflictId}-settled", history)
		case "RederiveConflictTasks":
			dropDependency := strings.Contains(conflictDropPrerequisiteScript, `bd dep remove "$task" "$prerequisite"`) &&
				shellWrite(effect, "requirement-conflict-drop-dependency/{conflictId}/{replacement}/{obsolete}", conflictDropPrerequisiteScript,
					"{integrationWorktree}", "requirement-conflict-drop-dependency", "{replacement}", "{obsolete}", "{revision}")
			updateBrief := strings.Contains(conflictBriefUpdateScript, `bd update "$task" --body-file "$brief"`) &&
				shellWrite(effect, "requirement-conflict-brief/{conflictId}/{replacement}", conflictBriefUpdateScript,
					"{integrationWorktree}", "requirement-conflict-brief", "{replacement}", "{revision}")
			return dropDependency || updateBrief
		case "FinishSmoke":
			return shellWrite(effect, "finish-smoke-unset/{epic}/{invocationId}/e3b0c44298fc", finishFactScript, "{integrationWorktree}",
				"finish-smoke-unset", "{records}/finish-build.log", "smoke")
		default:
			return false
		}
	}
	sc := findDef(t, v, "super-code")
	var window []wf.DefView
	walkDefs(sc, func(dv wf.DefView) {
		if dv.Name == "super-code" || dv.Name == "task" {
			window = append(window, dv)
		}
	})
	if len(window) < 2 {
		t.Fatalf("the Code window has %d definitions, want super-code and task", len(window))
	}
	for _, dv := range window {
		for _, s := range dv.States {
			for _, ef := range invEffects(s) {
				// A task's private scratch (its worktree, brief and diff file) is not the
				// integration branch: only the keyed merge writes that.
				triageCoverage := dv.Name == "task" && s.Name == "Triage" &&
					strings.HasPrefix(ef, "shell.run key=review-coverage/triage/{id}/{run} ") &&
					strings.Contains(ef, "{records}/review-coverage/triage-{id}-{run}.json")
				integrationAttach := dv.Name == "task" && s.Name == "MergeGuard" &&
					strings.HasPrefix(ef, "shell.run key=integration-attach/{id}/{head} ")
				ok := strings.HasPrefix(ef, "bd.") || strings.HasPrefix(ef, "inc ") || strings.HasPrefix(ef, "git.merge key=") ||
					dv.Name == "super-code" && codeRecordOrTrackerWrite(s.Name, ef) ||
					integrationAttach || // the locked merge edge can reattach HEAD at its unchanged configured tip
					strings.HasPrefix(ef, "git.worktree_add key=task-worktree/") || strings.HasPrefix(ef, "shell.run key=task-worktree-rm/") || strings.HasPrefix(ef, "shell.run key=task-worktree-mark/") ||
					strings.HasPrefix(ef, "shell.run key=task-brief/") || strings.HasPrefix(ef, "shell.run key=task-diff/") ||
					dv.Name == "task" && s.Name == "Implement" && strings.HasPrefix(ef, "shell.run key=import-patched/{id}/") &&
						strings.Contains(ef, "{records}/import-patched/task-{id}.json") || // the task's declared patches under an imported tree, for review and scope reads (sw-n892)
					strings.HasPrefix(ef, "shell.run key=task-leftovers/") || // a task's own leftover worktree and branch, set aside before its cut
					strings.HasPrefix(ef, "shell.run key=final-review/") || // the typed final review rendered to the plan workspace archive
					strings.HasPrefix(ef, "shell.run key=build-output/") || // a red build's output tail, written to the task's plan-workspace log for the Rebase agent
					strings.HasPrefix(ef, "shell.run key=suite-receipt/") || // the standalone suite's result, written to the run records root
					snapshotWriteAllowed(ef) || // keyed run.md/progress replacement, not arbitrary integration writes
					strings.HasPrefix(ef, "shell.run key=ledger/round-end/") || // RoundEnd's task-fix dispute write to the run records (spec I1: no task child writes the ledger)
					strings.HasPrefix(ef, "shell.run key=ledger/final-review/") || // FinalRev's merge of its findings into the run records' ledger (writer 2)
					strings.HasPrefix(ef, "shell.run key=progress-launch/") || // the code ledger's Launch line, written before any task runs
					strings.HasPrefix(ef, "shell.run key=park/") || // parking: a bd deferral and the run records' parked.json (fix-loop-depth §7)
					strings.HasPrefix(ef, "shell.run key=triage-detail/") || // Triage's RESOLVE clarification, a bd comment on the task bead
					triageCoverage || // one known-unmet coverage record for this task and run
					strings.HasPrefix(ef, "shell.run key=finish-build/") || // the finish build gate's fact in the run records (spw-x5r C)
					strings.HasPrefix(ef, "shell.run key=finish-smoke/") || // the design's smoke command's fact in the run records (spw-m2j)
					strings.HasPrefix(ef, "shell.run key=refix/") || // RefixPlan's re-fix: a bd comment with the blocker's cause and the blocker's bd close (spw-x5r)
					strings.HasPrefix(ef, "shell.run key=unlanded/") || // RefixPlan's unlanded close: a fix bead's not-landed line, its blocker's and its own bd close (r3-terra)
					strings.HasPrefix(ef, "shell.run key=blocker-retire/") || // a closed task's bd close of its own run blockers (r3-sonnet)
					strings.HasPrefix(ef, "shell.run key=park-landed/") ||
					strings.HasPrefix(ef, "shell.run key=verify-elsewhere/") || // a merged task's verify-elsewhere follow-up, found again or filed (vision A1, r4-terra) // a landed task's parked.json record cleared in the run records (r3-sonnet .2)
					strings.HasPrefix(ef, "shell.run key=closed-unmerged/") || // ClosedCheck's externalChange note in run.md for a task closed outside the run with its work unmerged
					strings.HasPrefix(ef, "shell.run key=task-worktree-sweep/") // Finish's removal of task worktrees and its kept file in the plan workspace
				if !ok {
					t.Errorf("%s/%s: unexpected Code-window write %q", dv.Name, s.Name, ef)
				}
			}
		}
	}
	round := findState(t, sc, "Round")
	if round.Kind != "map" || round.ItemWrites {
		t.Errorf("super-code/Round kind %q ItemWrites %v, want a Map with no per-item write fence (beads declare no write set; a conflict takes the Rebase route)", round.Kind, round.ItemWrites)
	}
}

func TestInvariant13SingleFlightMerge(t *testing.T) {
	t.Parallel()
	v := topView(t)
	task := findDef(t, v, "task")
	if !slices.Contains(task.Locks, "merge (run-key)") {
		t.Errorf("task Def declares locks %v, want merge (run-key)", task.Locks)
	}
	merge := findState(t, task, "Merge")
	if !slices.Contains(merge.Locks, "merge") {
		t.Errorf("task/Merge holds %v, want the merge lock", merge.Locks)
	}
	merges := 0
	for _, s := range task.States {
		for _, e := range s.Edges {
			for _, ef := range e.Effects {
				if strings.HasPrefix(ef, "git.merge ") {
					merges++
					if e.To != "Merge" {
						t.Errorf("task/%s edge %q carries %s but targets %s, not the lock-holding Merge state", s.Name, e.Label, ef, e.To)
					}
					// Look the target up by name: the effect runs under whatever
					// locks that state holds (wf.Hold's incoming-edge rule).
					idx := slices.IndexFunc(task.States, func(x wf.StateView) bool { return x.Name == e.To })
					if idx < 0 {
						t.Errorf("task/%s edge %q targets %s, which is not a task state", s.Name, e.Label, e.To)
					} else if !slices.Contains(task.States[idx].Locks, "merge") {
						t.Errorf("task/%s edge %q carries %s into %s, which holds %v, not the merge lock", s.Name, e.Label, ef, e.To, task.States[idx].Locks)
					}
				}
			}
		}
	}
	if merges != 1 {
		t.Errorf("task has %d git.merge effects, want 1: review, fix and rebase all reach Merge through MergeGuard, whose one edge in carries it", merges)
	}
	// The same effect never also rides an edge outside the lock.
	for _, p := range Code().Def().Assets(fixtureAssets(t)).Lint() {
		if p.Rule == wf.RuleHoldEffectOutside {
			t.Errorf("lint reports %s: %s", p.Rule, p.Msg)
		}
	}
	// Only the readers and rewriters of the integration tip hold the lock
	// (spec III): nothing else can interleave a merge.
	tipStates := []string{"Merge", "BuildCheck", "BuildReset", "TaskPrepare", "Rebase", "ClosedCheck", "RebaseReset", "RebaseCleanup"}
	for _, s := range task.States {
		if holds := len(s.Locks) > 0; holds != slices.Contains(tipStates, s.Name) {
			t.Errorf("task/%s holds %v; exactly %v hold the lock", s.Name, s.Locks, tipStates)
		}
	}
}

func TestInvariant14EvidenceMonotonicity(t *testing.T) {
	t.Parallel()
	v := topView(t)
	conv := topState(t, "ConvergedTest")
	bad := invCaseEdge(t, conv, "bad-report")
	if len(bad.Effects) != 1 || !isEffect(bad.Effects[0], "shell.run key=run-field/{slug}/roastCodeExit/degraded") {
		t.Errorf("ConvergedTest bad-report edge effects %v: an unreadable report must exit degraded, never converged", bad.Effects)
	}
	if slices.Contains(bad.Effects, "shell.run key=run-field/{slug}/roastCodeExit/converged") {
		t.Error("ConvergedTest bad-report edge records converged")
	}
	// A null or unavailable ready query is an outage, not a drained epic.
	probe := findState(t, findDef(t, v, "super-code"), "ReadyProbe")
	for _, e := range probe.Edges {
		if e.Fallback == "exhausted" || e.Label == "ready unavailable" {
			if e.To != "OutageSnapshot" {
				t.Errorf("super-code/ReadyProbe edge %q -> %s, want OutageSnapshot", e.Label, e.To)
			}
		}
	}
	if probe.Retry == nil || probe.Retry.ByClass["unavailable"] == "" {
		t.Errorf("super-code/ReadyProbe retry %+v: the unavailable class needs its own route", probe.Retry)
	}
	requireCheckedSnapshot(t, findDef(t, v, "super-code"), "OutageSnapshot", "CodeOutage")
	// Evidence gaps are retained in run.md, never dropped.
	collect := topState(t, "ReportCollect")
	for _, gap := range []string{"gaps", "node-unavailable"} {
		e := invCaseEdge(t, collect, gap)
		// collectionGap is not a run-state.md field (I6): the counter carries the fact.
		if slices.ContainsFunc(e.Effects, func(s string) bool { return strings.Contains(s, "collectionGap/") }) {
			t.Errorf("ReportCollect %s edge effects %v: writes a collectionGap line, which run-state.md does not define", gap, e.Effects)
		}
		if !slices.Contains(e.Effects, "inc collectionGaps") {
			t.Errorf("ReportCollect %s edge effects %v: want inc collectionGaps, the counter the re-entry guards read", gap, e.Effects)
		}
	}
}

func TestInvariant15SweepValidity(t *testing.T) {
	t.Parallel()
	v := topView(t)
	sweep := topState(t, "ReportSweep")
	if sweep.Kind != "command" || sweep.MaxVisits != "" {
		t.Errorf("suite must be a measured command: %+v", sweep)
	}
	invOnlyFrom(t, "ReportSweep", v.States, "ReportSweep", "SweepPrepare")
	// The suite's result is written to the receipt on the edge out of the suite,
	// and only then read: the measurement is never read from a file the suite
	// wrote. The edge is not Optional, so a receipt not written stops it at
	// ReportSweep's Blocked route before anything reads it.
	if e := invEdge(t, sweep, "validate measured pair"); gateTarget(v.States, e.To) != "SweepMeasurementRead" || e.Optional || !slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "shell.run key=suite-receipt/") }) {
		t.Errorf("suite bypassed its receipt: %+v", e)
	}
	if got := blockedRoute(sweep); got != "ReportStalled" {
		t.Errorf("ReportSweep blocked route %q, want ReportStalled: an unwritten receipt must stall", got)
	}
	for _, gone := range []string{"SweepMeasurement", "SweepRepairRevalidate"} {
		if slices.ContainsFunc(v.States, func(s wf.StateView) bool { return s.Name == gone }) {
			t.Errorf("%s still exists: the measurer is the suite script, not a second producer", gone)
		}
	}
	fix := topState(t, "SweepFix")
	if e := invEdge(t, fix, "diagnosis only; re-read the receipt before filing"); e.To != "SweepDiagnosis" {
		t.Errorf("diagnosis bypassed the receipt re-read: %+v", e)
	}
	for _, e := range fix.Edges {
		if e.To == "ReportSweep" || e.To == "SweepPrepare" {
			t.Errorf("diagnosis directly remeasures: %+v", e)
		}
	}
	for _, exit := range []string{"reviewed sweep repair settled", "repair budget stop: collect", "repair outage: collect", "repair blocked: collect", "repair stalled: collect"} {
		if e := invEdge(t, topState(t, "SweepRepairCode"), exit); e.To != "SweepRepairCollect" {
			t.Errorf("repair bypassed collection: %+v", e)
		}
	}
	if !slices.Contains(edgeLabels(findState(t, findDef(t, v, "super-code"), "Finish")), "sweep deferred") {
		t.Error("Code must defer its suite to the caller")
	}
	t.Run("repair bounds and truthful final measurement", TestReportSweepRegressionBound)
	t.Run("invalid evidence", TestReportSweepInvalidMeasurement)
	t.Run("pending collection replay", TestReportSweepRepairReplay)
}

func TestInvariant16RootAcceptanceGate(t *testing.T) {
	t.Parallel()
	v := topView(t)
	fin := findDef(t, v, "finish")
	acc := findState(t, fin, "RootAcceptance")
	if acc.Kind != "compute" {
		t.Errorf("finish/RootAcceptance kind %q, want the Go gate (RootGateOf), never report-status --acceptance", acc.Kind)
	}
	closeRoot := "bd.close key=close-root/{epic}"
	var closing int
	for _, e := range acc.Edges {
		has := hasEffectHead(e.Effects, closeRoot)
		if has {
			closing++
		}
		// The failure route of a failed close (Class blocked, and its Uncertain
		// copy from OnFailureAs) carries no effects and stalls the finish; it
		// is not a closing edge.
		if e.Class == "blocked" || e.Class == "uncertain" {
			if has || len(e.Effects) != 0 || e.To != "FinishStalled" {
				t.Errorf("RootAcceptance failure route -%s-> %s %v: want an effect-free stall at FinishStalled", e.Label, e.To, e.Effects)
			}
			continue
		}
		if has != (e.Label == "close-root") || (!has && e.To != "ClearMarker" && e.To != "FinalizeDroppedNits") {
			t.Errorf("RootAcceptance -%s-> %s %v: only the close-root edge may close the root", e.Label, e.To, e.Effects)
		}
		if has && e.Optional {
			t.Errorf("RootAcceptance close-root edge is Optional: a failed close would reach ClearMarker as closed")
		}
	}
	if got := blockedRoute(acc); got != "FinishStalled" {
		t.Errorf("RootAcceptance blocked route %q, want FinishStalled", got)
	}
	if closing != 1 {
		t.Errorf("RootAcceptance has %d closing edges, want 1", closing)
	}
	// Only finish's root gate (RootGateOf) may close the root, for super-auto
	// and standalone super-code alike. Standalone acceptance never closes it
	// before the menu, and Disposition only routes to the gate.
	standalone := findState(t, findDef(t, v, "super-code"), "StandaloneAcceptance")
	for _, e := range standalone.Edges {
		if slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "bd.close ") }) {
			t.Errorf("standalone acceptance edge closes before the menu: %+v", e)
		}
	}
	disp := findState(t, fin, "Disposition")
	for _, e := range disp.Edges {
		if slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "bd.close ") }) {
			t.Errorf("finish/Disposition edge %q -> %s effects %v: only RootAcceptance closes the root", e.Label, e.To, e.Effects)
		}
	}
	for _, v := range []string{"merged", "pr", "kept"} {
		if e := invCaseEdge(t, disp, v); e.To != "RootAcceptance" {
			t.Errorf("finish/Disposition %s -> %s, want RootAcceptance", v, e.To)
		}
	}
	invAllEffects(v, func(def string, s wf.StateView, ef string) {
		if strings.HasPrefix(ef, "bd.close ") && (strings.HasPrefix(ef, "bd.close key=close-root/") || strings.Contains(ef, `id="{epic}"`)) && !(def == "finish" && s.Name == "RootAcceptance") {
			t.Errorf("%s/%s carries %s: the root closes only through the root gate", def, s.Name, ef)
		}
	})
	// A discard goes through the gate, which never closes on it; a stall skips it.
	if e := invCaseEdge(t, disp, "discarded"); e.To != "RootAcceptance" {
		t.Errorf("finish/Disposition discarded -> %s, want RootAcceptance", e.To)
	}
	if e := invCaseEdge(t, disp, "stalled"); e.To != "ClearMarker" {
		t.Errorf("finish/Disposition stalled -> %s, want ClearMarker (no root close)", e.To)
	}
	// Helper closures never take the root.
	ready := findState(t, findDef(t, v, "super-code"), "CloseReady")
	if !slices.Contains(ready.Argv, "--exclude-root") {
		t.Errorf("super-code/CloseReady argv %v lacks --exclude-root", ready.Argv)
	}
}

func TestInvariant17CleanupFailsClosed(t *testing.T) {
	t.Parallel()
	fin := findDef(t, topView(t), "finish")
	stop := findState(t, fin, "CleanupStop")
	for _, val := range []string{"survived", "unknown", "bad-input"} {
		if e := invCaseEdge(t, stop, val); e.To != "RecordCleanup" {
			t.Errorf("finish/CleanupStop %s -> %s, want RecordCleanup (retain)", val, e.To)
		}
	}
	for _, name := range []string{"CleanupRemove", "DiscardRemove"} {
		rm := findState(t, fin, name)
		for _, val := range []string{"unverified", "bad-input", "done"} {
			if e := invCaseEdge(t, rm, val); e.To != "RecordCleanup" {
				t.Errorf("finish/%s %s -> %s, want RecordCleanup", name, val, e.To)
			}
		}
		for _, e := range rm.Edges {
			if e.To != "RecordCleanup" {
				t.Errorf("finish/%s edge %q -> %s: every removal outcome must be recorded", name, e.Label, e.To)
			}
		}
		if e := invCaseEdge(t, rm, "unverified"); e.Label != "process-unknown" {
			t.Errorf("finish/%s unverified edge %q, want process-unknown", name, e.Label)
		}
	}
	// Removal is reached only after the process check came back clear.
	invOnlyFrom(t, "finish/CleanupRemove", fin.States, "CleanupRemove", "CleanupStop")
	invOnlyFrom(t, "finish/DiscardRemove", fin.States, "DiscardRemove", "CleanupStop")
	if rc := findState(t, fin, "RecordCleanup"); !slices.Contains(rc.Produces, "cleanup-facts") {
		t.Errorf("finish/RecordCleanup produces %v, want cleanup-facts", rc.Produces)
	}
	if !slices.Contains(topState(t, "Done").Consumes, "cleanup-facts") {
		t.Error("Done does not consume cleanup-facts: retained resources would go unreported")
	}
}

func TestInvariant18StatusComputed(t *testing.T) {
	t.Parallel()
	v := topView(t)
	for _, name := range []string{"Report", "ReportStalled"} {
		s := topState(t, name)
		if s.Kind != "command" || s.Cases == nil || !strings.Contains(strings.Join(s.Argv, " "), "report-status") {
			t.Errorf("%s: kind %q argv %v, want the report-status script routed by Cases", name, s.Kind, s.Argv)
		}
	}
	// The rendered report can reach Finish only through the computation.
	invOnlyFrom(t, "Finish", v.States, "Finish", "Report", "ResumeDiscovery")
	if invReachesAvoiding(v.States, "ReportRender", "Finish", "Report") {
		t.Error("ReportRender reaches Finish without passing Report (report-status)")
	}
	for _, s := range v.States {
		if s.Kind != "agent" {
			continue
		}
		for _, e := range s.Edges {
			if e.To == "Finish" || e.To == "Done" {
				t.Errorf("agent %s has an edge to %s: status would be composed, not computed", s.Name, e.To)
			}
		}
	}
}

func TestInvariant19SourcePinning(t *testing.T) {
	t.Parallel()
	v := topView(t)
	n := 0
	walkDefs(v, func(dv wf.DefView) {
		for _, c := range dv.Children {
			if c.Name == v.Name {
				t.Errorf("%s has %s as a child: super-auto must not re-invoke itself", dv.Name, c.Name)
			}
		}
		for _, s := range dv.States {
			if s.Child != "" {
				n++
				if s.Child == v.Name {
					t.Errorf("%s/%s runs child %s: super-auto must not re-invoke itself mid-run", dv.Name, s.Name, s.Child)
				}
			}
		}
	})
	if n < 8 {
		t.Errorf("only %d Sub/Map states found; the walk lost them", n)
	}
	// Nothing loops back to the start state: a run continues, it never restarts.
	start := v.States[0].Name
	walkDefs(v, func(dv wf.DefView) {
		for _, s := range dv.States {
			for _, e := range s.Edges {
				if dv.Name == v.Name && e.To == start {
					t.Errorf("%s -> %s re-enters the start state", s.Name, start)
				}
			}
		}
	})
	follow := invCaseEdge(t, topState(t, "StaleGate"), "follow-cache")
	if follow.To != "ResumeDiscovery" || !strings.Contains(follow.Label, "skillSource") {
		t.Errorf("StaleGate follow-cache edge -> %s %q, want ResumeDiscovery recording skillSource", follow.To, follow.Label)
	}
}

func TestInvariant20CompletenessReadsProducerDecisions(t *testing.T) {
	t.Parallel()
	collect := topState(t, "ReportCollect")
	argv := strings.Join(collect.Argv, " ")
	for _, a := range []string{"--collect", "--invocation", "--review", "--verdict"} {
		if !strings.Contains(argv, a) {
			t.Errorf("ReportCollect argv %q lacks %s", argv, a)
		}
	}
	// The collector reads what the producer recorded, not what it expects.
	for _, a := range []string{"codeBuckets", "final-review", "run.md"} {
		if !slices.Contains(collect.Consumes, a) {
			t.Errorf("ReportCollect consumes %v, want the producer's %s", collect.Consumes, a)
		}
	}
	// The gaps exit is the deliberately-not-dispatched code: it continues to
	// CodeLanded and retains the gap, instead of demanding the absent report.
	gaps := invCaseEdge(t, collect, "gaps")
	if gaps.To != "CodeLanded" || !slices.Contains(gaps.Effects, "inc collectionGaps") {
		t.Errorf("ReportCollect gaps edge -> %s %v, want CodeLanded retaining the gap", gaps.To, gaps.Effects)
	}
	var got, want []string
	for _, c := range collect.Cases.Cases {
		got = append(got, c[0])
	}
	for _, code := range ReportStatusCollect.Codes {
		want = append(want, code.String())
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("ReportCollect cases %v, want every collect exit %v", got, want)
	}
}

// TestInvariantRuntimeElements checks that the elements the two §4 runtime rows
// (21, 22) name exist; their behaviour needs the executor.
func TestInvariantRuntimeElements(t *testing.T) {
	t.Parallel()
	v := topView(t)
	task := findDef(t, v, "task")
	review := findState(t, task, "Review")
	if review.MaxVisits != "" {
		t.Errorf("task/Review Budget %q, want none (the Retry attempt budget is the bound)", review.MaxVisits)
	}
	if review.Retry == nil || review.Retry.MaxConst != 2 || review.Retry.Exhausted != "review failed twice or INVALID twice" {
		t.Errorf("task/Review retry %+v, want Const(2) exhausting to Blocker", review.Retry)
	}
	if slices.Contains(review.Checks, "review-valid") {
		t.Errorf("task/Review checks %v still hold review-valid: an INVALID verdict is a valid answer that routes to the Blocker", review.Checks)
	}
	if !slices.ContainsFunc(review.Edges, func(e wf.EdgeView) bool { return e.Label == "INVALID (refused before routing)" && e.To == "Blocker" }) {
		t.Errorf("task/Review edges %+v lack the INVALID case edge to Blocker", review.Edges)
	}
	code := findDef(t, v, "super-code")
	if slices.ContainsFunc(code.States, func(st wf.StateView) bool { return st.Name == "NoProgress" }) {
		t.Error("super-code still has the NoProgress state: the 6.8 rule has no MaxVisits-bounded retry")
	}
	re := findState(t, code, "RoundEnd")
	requireCheckedSnapshot(t, code, "StalledSnapshot", "CodeStalled")
	requireCheckedSnapshot(t, code, "OutageSnapshot", "CodeOutage")
	for _, route := range []struct{ label, persisted, target string }{
		{"no progress", "stalled snapshot persisted", "StalledSnapshot"},
		{"third null round, most dispatches null", "outage snapshot persisted", "OutageSnapshot"},
		{"no progress, null swallowed: one more round", "null retry snapshot persisted", "ExternalRepair"},
	} {
		requireRoundSnapshotRoute(t, code, route.label, route.persisted, route.target)
	}
	if !slices.Contains(invEdge(t, re, "no progress, null swallowed: one more round").Effects, "inc nullRounds/progressRounds") {
		t.Error("the null-retry edge does not raise nullRounds")
	}
	if !slices.Contains(invEdge(t, re, "progress").Effects, "inc progressRounds") {
		t.Error("the progress edge does not raise progressRounds (which zeroes the scoped nullRounds)")
	}
	if !slices.Contains(code.Counters, "nullRounds/progressRounds") {
		t.Errorf("super-code counters %v lack nullRounds scoped to progressRounds", code.Counters)
	}
	if got := topState(t, "Code").Exits["CodeStalled"]; got == "" {
		t.Error("Code Sub does not map CodeStalled")
	}
}

// TestPhaseFinishWrittenAfterGate: phase: finish is written on the edge that
// leaves FinishReady (after gate I2 read phase == report), so the
// ResumeDiscovery resume:finish edge has a phase to resume from.
func TestPhaseFinishWrittenAfterGate(t *testing.T) {
	t.Parallel()
	ready := findState(t, findDef(t, topView(t), "finish"), "FinishReady")
	want := "run-phase/{slug}/" + string(PhaseFinish)
	for _, e := range ready.Edges {
		if e.To != "VerifyTests" {
			continue
		}
		for _, ef := range e.Effects {
			if strings.Contains(ef, want) {
				return
			}
		}
	}
	t.Errorf("no FinishReady -> VerifyTests edge writes %s; phase: finish is never written", want)
}

// ---------------------------------------------------------------- guarded exits

// TestReentryCrossesGuards: every path from the code roast to a further
// super-code launch crosses CapThrashTest (the cycle's bound, thrash test and
// collection-gap guard), and a collected re-entry crosses ReportCollect.
func TestReentryCrossesGuards(t *testing.T) {
	t.Parallel()
	v := topView(t)
	for _, c := range []struct{ src, dst, avoid string }{
		{"RoastCode", "ReenterCode", "CapThrashTest"},
		{"RoastCode", "AmendDesign", "CapThrashTest"},
		{"ReenterCode", "RoastCode", "ReportCollect"},
	} {
		// The code-roast ledger exit's route-back (CodeRouteBack) is the one other
		// way back to code; its bound is the depth schedule (codeExitBudget and
		// the exit's Spent), not CapThrashTest.
		if invReachesAvoiding(withoutState(v.States, "CodeRouteBack"), c.src, c.dst, c.avoid) {
			t.Errorf("%s reaches %s without crossing %s", c.src, c.dst, c.avoid)
		}
	}
	// StepBackAgent exhausted goes to the cap test, not around it.
	if e := invEdge(t, topState(t, "StepBackAgent"), "step-back failed twice: cap and thrash test (no record: local)"); e.To != "CapThrashTest" {
		t.Errorf("StepBackAgent exhausted -> %s, want CapThrashTest", e.To)
	}
	// The gap case ends the loop through the final-SHA gate with the exit recorded.
	gap := invCaseEdge(t, topState(t, "CapThrashTest"), "collection-gap")
	if !loopExitsAt(gap.To) || !hasEffectHead(gap.Effects, "shell.run key=run-field/{slug}/roastCodeExit/collection-gap") {
		t.Errorf("CapThrashTest collection-gap edge -> %s %v, want FinalSHAGate writing roastCodeExit/collection-gap", gap.To, gap.Effects)
	}
	// Both ReportCollect gap edges raise the counter the guards read.
	for _, code := range []string{"gaps", "node-unavailable"} {
		if e := invCaseEdge(t, topState(t, "ReportCollect"), code); !slices.Contains(e.Effects, "inc collectionGaps") {
			t.Errorf("ReportCollect %s edge effects %v, want inc collectionGaps", code, e.Effects)
		}
	}
	// Every regression batch crosses its receipt check, then the prior
	// collection-gap guard controls whether filed work can re-enter Code.
	if e := invEdge(t, topState(t, "RegressionItems"), "grade the exact regression batch"); e.To != "ScopeGradeRegression" {
		t.Errorf("RegressionItems grading edge -> %s, want ScopeGradeRegression", e.To)
	}
	blocked := invEdge(t, topState(t, "ScopeApplyRegression"), "scope-approved regression repairs filed, collection gap retained")
	if gateTarget(v.States, blocked.To) != "LedgerCheck" {
		t.Errorf("ScopeApplyRegression blocked regression edge -> %s, want the code-roast ledger exit", blocked.To)
	}
	approved := invEdge(t, topState(t, "ScopeApplyRegression"), "scope-approved regression repairs filed")
	if gateTarget(v.States, approved.To) != "RegressionPass" {
		t.Errorf("ScopeApplyRegression approved edge -> %s, want the regression pass through the graph gate", approved.To)
	}
	// CodeDrained from ReenterCode collects, then CodeLanded starts the next round.
	if e := topState(t, "ReenterCode").Exits["CodeDrained"]; e == "" {
		t.Error("ReenterCode does not map CodeDrained")
	}
	if e := invEdge(t, topState(t, "ReenterCode"), "drained: collect the review, then the next roast round"); e.To != "ReportCollect" || len(e.Effects) != 1 || !strings.HasPrefix(e.Effects[0], "shell.run key=run-buckets/") {
		t.Errorf("ReenterCode drained edge -> %s %v, want ReportCollect with only the codeBuckets write", e.To, e.Effects)
	}
	if e := invEdge(t, topState(t, "CodeLanded"), "code landed: roast round"); e.To != "CodeRoastCycle" || !slices.Contains(e.Effects, "inc roastCodeRound") {
		t.Errorf("CodeLanded roast edge -> %s %v, want CodeRoastCycle with inc roastCodeRound", e.To, e.Effects)
	}
}

// TestCapOfBlocksReentryOnGap pins CapThrashTest's branch order.
func TestCapOfBlocksReentryOnGap(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name    string
		out     topStepOut
		gaps    int
		allowed bool
		want    topCap
	}{
		{"zero output is local", topStepOut{}, 0, true, capLocal},
		{"redesign recommended, step-back left", topStepOut{Decision: "redesign"}, 0, true, capRedesign},
		{"mechanical trigger with a local decision is local", topStepOut{Decision: "local", Trigger: true}, 0, true, capLocal},
		{"mechanical trigger alone is local", topStepOut{Trigger: true}, 0, true, capLocal},
		{"redesign with the cycle's step-back spent is local", topStepOut{Decision: "redesign"}, 0, false, capLocal},
		{"gap blocks a local round", topStepOut{Decision: "local"}, 1, true, capGapBlocked},
		{"gap beats a redesign recommendation", topStepOut{Decision: "redesign", Trigger: true}, 2, true, capGapBlocked},
		{"thrash beats the gap", topStepOut{Thrash: true, Decision: "redesign"}, 1, true, capThrash},
		{"thrash alone", topStepOut{Thrash: true}, 0, true, capThrash},
	} {
		if got := capOf(c.out, c.gaps, c.allowed); got != c.want {
			t.Errorf("%s: capOf(%+v, gaps %d, allowed %v) = %q, want %q", c.name, c.out, c.gaps, c.allowed, got, c.want)
		}
	}
	if reentryBlocked(0) || !reentryBlocked(1) {
		t.Errorf("reentryBlocked(0) = %v, reentryBlocked(1) = %v, want false, true", reentryBlocked(0), reentryBlocked(1))
	}
}

// TestRedesignNeverAbortsAfterCommit: past SpecsCommitted the redesign cycle
// cannot reach RedesignAborted; bead-filing exhaustion stops forward with
// RedesignUnfiled, which both parents map without proceeding as applied. The
// one way back to the designer past the commit is the site-2 route-back
// (AmendRouteBack), which raises amendRouteBacks, so AmendGiveUp sends any
// later failed attempt back to the exit, never to RedesignAborted
// (TestAmendRouteBackNoAmendReturnsToTheExit).
func TestRedesignNeverAbortsAfterCommit(t *testing.T) {
	t.Parallel()
	states := invStates(t, "redesign-cycle")
	if invReachesAvoiding(states, "SpecsCommitted", "RedesignAborted", "AmendRouteBack") {
		t.Error("redesign-cycle: SpecsCommitted reaches RedesignAborted, an abort the parent treats as untouched")
	}
	filed := findState(t, findDef(t, topView(t), "redesign-cycle"), "BeadsFiled")
	if e := invEdge(t, filed, "bead filing exhausted after the specs commit: stop, record stays specs-committed"); e.To != "RedesignUnfiled" || e.Fallback != "exhausted" {
		t.Errorf("BeadsFiled exhausted edge -> %s (%s), want RedesignUnfiled", e.To, e.Fallback)
	}
	parent := topState(t, "AmendDesign")
	if got := parent.Exits["RedesignUnfiled"]; got != "classify unfiled amendment or scope hold" {
		t.Errorf("AmendDesign maps RedesignUnfiled to %q, want the hand-back classifier", got)
	}
	if e := invEdge(t, parent, "classify unfiled amendment or scope hold"); e.To != "ScopeAmendmentHandback" {
		t.Errorf("AmendDesign unfiled edge -> %s, want ScopeAmendmentHandback", e.To)
	}
	classify := topState(t, "ScopeAmendmentHandback")
	ordinary := invCaseEdge(t, classify, "false")
	if !loopExitsAt(ordinary.To) || !hasEffectHead(ordinary.Effects, "shell.run key=run-field/{slug}/roastCodeExit/redesign-unfiled") {
		t.Errorf("ordinary unfiled amendment -> %s %v, want the ledger exit writing roastCodeExit/redesign-unfiled", ordinary.To, ordinary.Effects)
	}
	held := invRouteEdges(t, classify, "true")[0]
	recorded := slices.ContainsFunc(held.Effects, func(effect string) bool {
		return strings.HasPrefix(effect, "shell.run key=run-field/{slug}/scopeGrade/")
	})
	if held.To != "ReportStatusSnapshot" || !slices.Contains(held.Effects, "inc scopeGradeStopped") ||
		!hasEffectHead(held.Effects, "shell.run key=run-phase/{slug}/report") || !recorded {
		t.Errorf("scope stop -> %s (decision recorded: %v), want non-ready reporting with the scope decision recorded", held.To, recorded)
	}
	for _, repairs := range []string{"CodeRouteBack", "SweepDiagnosis"} {
		if reaches(topView(t).States, held.To, repairs) {
			t.Errorf("scope amendment stop can reach automatic repair state %s", repairs)
		}
	}
	amend := findState(t, findDef(t, topView(t), "super-design"), "Amend")
	if amend.Exits["RedesignUnfiled"] == "" {
		t.Error("super-design Amend does not map RedesignUnfiled")
	}
	if e := invEdge(t, amend, "amendment ended unfiled: say what it left"); e.To != "AmendUnfiledState" {
		t.Errorf("super-design Amend unfiled edge -> %s, want AmendUnfiledState", e.To)
	}
	// The hand-back says what the amendment left (sw-cl86).
	unfiled := findState(t, findDef(t, topView(t), "super-design"), "AmendUnfiledState")
	for _, label := range []string{"specs committed, beads not filed: stop (resume replays specs-committed)",
		"scope grading stopped the amendment before its specs commit: draft restored, nothing committed or filed",
		"scope grading stopped the amendment and its draft could not be restored: nothing committed or filed, draft quarantined"} {
		if e := invEdge(t, unfiled, label); e.To != "DesignStopped" {
			t.Errorf("AmendUnfiledState %q -> %s, want DesignStopped", label, e.To)
		}
	}
}

// TestExhaustedEdgesAudited pins the target of every retry-exhausted, over and
// exit edge the audit covered: the two the audit changed and the ones it found
// already passing their normal path's guard and collection states.
func TestExhaustedEdgesAudited(t *testing.T) {
	t.Parallel()
	v := topView(t)
	requireCheckedSnapshot(t, findDef(t, v, "super-code"), "OutageSnapshot", "CodeOutage")
	for _, r := range []struct{ def, state, label, wantTo string }{
		// Changed by the audit.
		{"superauto", "ConflictAgent", "conflicts unresolved: nothing can move", "ReportStalled"},
		{"super-design", "StepCheck", "step-back call never repaired: branch decides (local without a record)", "StepBranch"},
		{"super-design", "StepCheck", "rejected twice: branch decides (local without a record)", "StepBranch"},
		{"superauto", "StepBackAgent", "step-back failed twice: cap and thrash test (no record: local)", "CapThrashTest"},
		{"superauto", "ReenterCode", "drained: collect the review, then the next roast round", "ReportCollect"},
		// superauto, unchanged.
		{"superauto", "Code", "drained", "ReportCollect"},
		{"superauto", "Code", "blocked: collect with the stalled status", "ReportCollect"},
		{"superauto", "Code", "stalled: collect with the stalled status", "ReportCollect"},
		{"superauto", "Code", "budget stop: relaunch", "Code"},
		{"superauto", "Code", "outage stop: relaunch", "Code"},
		{"superauto", "Code", "relaunch bound spent: collect with the stalled status", "ReportCollect"},
		{"superauto", "ReenterCode", "blocked: collect with the stalled status", "ReportCollect"},
		{"superauto", "ReenterCode", "stalled: collect with the stalled status", "ReportCollect"},
		{"superauto", "ReenterCode", "relaunch bound spent: collect with the stalled status", "ReportCollect"},
		{"superauto", "ReenterCode", "budget stop: retain task ranges", "CodeFixLandingHistory"},
		{"superauto", "ReenterCode", "outage stop: retain task ranges", "CodeFixLandingHistory"},
		{"superauto", "CodeFixLandingHistory", "accepted task ranges retained: relaunch code", "ReenterCode"},
		// A filed scope replacement no longer diverts the regressions to the
		// report: they settle in the ledger (sw-cl86).
		{"superauto", "RegressionPass", "regression pass done", "LedgerCheck"},          // the code-roast ledger exit, then FinalSHAGate
		{"superauto", "RegressionPass", "blocked: reported at the gate", "LedgerCheck"}, // the code-roast ledger exit, then FinalSHAGate
		{"superauto", "RegressionPass", "stalled: reported at the gate", "LedgerCheck"}, // the code-roast ledger exit, then FinalSHAGate
		{"superauto", "RegressionPass", "relaunch bound spent", "LedgerCheck"},          // the code-roast ledger exit, then FinalSHAGate
		{"superauto", "StepLedger", "ledger degraded: step-back without it", "StepBackAgent"},
		{"superauto", "StepBack", "rejected twice: forced redesign only on a trigger, else local", "CapThrashTest"},
		{"superauto", "StepBack", "step-back call never repaired: cap and thrash test", "CapThrashTest"},
		{"superauto", "CapThrashTest", "round cap reached: past the deepest depth schedule", "LedgerCheck"}, // the code-roast ledger exit, then FinalSHAGate
		{"superauto", "ScopeAgent", "scope filter failed twice: no routes, a gap", "LedgerCheck"},           // the code-roast ledger exit, then FinalSHAGate
		{"superauto", "AmendDesign", "aborted: local fix", "ScopeAgent"},
		{"superauto", "AmendDesign", "redesign budget spent: park, local fix", "ScopeAgent"},
		{"superauto", "SweepFix", "diagnosis unavailable", "ReportStalled"},
		{"superauto", "ReportHead", "run branch head unreadable", "ReportStalled"},
		{"superauto", "ReportRender", "report inputs unreadable", "ReportStalled"},
		{"superauto", "Report", "status call never repaired: nothing can move", "ReportStalled"},
		{"superauto", "ReportCollect", "collection call never repaired: recover landed fixes", "CodeLanded"},
		{"superauto", "CodeLanded", "collection call never repaired", "StopHard"},
		{"superauto", "CodeAfterFix", "collection call never repaired after checking landed fixes", "StopHard"},
		// super-code.
		{"super-code", "ReadyProbe", "ready failed x3", "OutageSnapshot"},
		{"super-code", "ReadyProbe", "ready unavailable after backoff: pause (outage stop)", "OutageSnapshot"},
		{"super-code", "RoundSnapshotWritten", "round snapshot verification failed", "CodeOutage"},
		{"super-code", "RoundSnapshotWritten", "round snapshot readback unavailable", "CodeOutage"},
		{"superauto", "ReportPairInvalidChecked", "report invalidation verification failed", "StopStalled"},
		{"superauto", "ReportPairInvalidChecked", "report invalidation readback unavailable", "StopStalled"},
		// task.
		{"task", "Review", "review failed twice or INVALID twice", "Blocker"},
		// redesign-cycle, both before the commit.
		// AmendGiveUp aborts a first attempt and returns a route-back to the
		// site-2 exit.
		{"redesign-cycle", "Started", "aborted — no amend produced", "AmendGiveUp"},
		{"redesign-cycle", "AmendChecked", "aborted — amend-check bad invocation not fixed", "AmendGiveUp"},
		// super-design.
		{"super-design", "DesignRoast", "cap reached", "RoastExitRound"},
		{"super-design", "Amend", "redesign budget spent: park, local fix", "DesignFixItems"},
	} {
		edges := findState(t, findDef(t, v, r.def), r.state).Edges
		i := slices.IndexFunc(edges, func(e wf.EdgeView) bool { return e.Label == r.label })
		if i < 0 {
			t.Errorf("%s/%s: no edge %q", r.def, r.state, r.label)
			continue
		}
		if edges[i].To != r.wantTo {
			t.Errorf("%s/%s edge %q -> %s, want %s", r.def, r.state, r.label, edges[i].To, r.wantTo)
		}
	}
}

// TestCapOfFreshRecord pins that CapThrashTest decides only on a step-back
// record fresh in the current round: capOf over freshStepOut.
func TestCapOfFreshRecord(t *testing.T) {
	t.Parallel()
	stale := topStepOut{Decision: "redesign", Trigger: true, Thrash: true}
	for _, c := range []struct {
		name         string
		out          topStepOut
		written, ok  int
		gaps, cycles int
		want         topCap
	}{
		{"validated redesign", topStepOut{Decision: "redesign"}, 1, 1, 0, 0, capRedesign},
		{"rejected twice: Decision ignored", topStepOut{Decision: "redesign"}, 1, 0, 0, 0, capLocal},
		{"rejected with a trigger is local, not redesign", topStepOut{Trigger: true}, 2, 0, 0, 0, capLocal},
		{"rejected with thrash", topStepOut{Thrash: true}, 1, 0, 0, 0, capThrash},
		{"stale record from an earlier round", stale, 0, 0, 0, 0, capLocal},
		{"stale record with a collection gap", stale, 0, 0, 1, 0, capGapBlocked},
	} {
		if got := capOf(freshStepOut(c.out, c.written, c.ok), c.gaps, c.cycles < 2); got != c.want {
			t.Errorf("%s: capOf(freshStepOut(%+v, %d, %d), %d, %d) = %q, want %q", c.name, c.out, c.written, c.ok, c.gaps, c.cycles, got, c.want)
		}
	}
	if got := freshStepBack(stepBackOut{Decision: "redesign", Thrash: true}, 0); got != (stepBackOut{Thrash: true}) {
		t.Errorf("freshStepBack of an unvalidated record = %+v, want only Thrash kept", got)
	}
	if got := freshStepBack(stepBackOut{Decision: "redesign"}, 1); got.Decision != "redesign" {
		t.Errorf("freshStepBack of a validated record = %+v, want it unchanged", got)
	}
}

// TestPerRoundCapsAreScoped is the structural round-2 bound check: each
// once-per-scope counter is ScopedTo its scope counter, the scope counter's Inc
// lies on the round-entry edge, and the guard's again candidate raises exactly
// the scoped counter (the closure reads that counter and nothing else).
func TestPerRoundCapsAreScoped(t *testing.T) {
	t.Parallel()
	v := topView(t)
	for _, r := range []struct {
		def, state, value, again, spent, counter, scope, entry string
	}{
		{"superauto", "StepBack", "rejected", "rejected: one re-dispatch", "rejected twice: forced redesign only on a trigger, else local", "stepBackRedispatches/roastCodeRound", "roastCodeRound", "CodeRoastCycle"},
		{"super-design", "StepCheck", "rejected", "rejected: one re-dispatch", "rejected twice: branch decides (local without a record)", "stepBackRedispatches/roastDesignRound", "roastDesignRound", "DesignRoast"},
	} {
		d := findDef(t, v, r.def)
		if !slices.Contains(d.Counters, r.counter) {
			t.Errorf("%s: counters %v lack %s", r.def, d.Counters, r.counter)
		}
		s := findState(t, d, r.state)
		cands := invRouteEdges(t, s, r.value)
		if len(cands) != 2 {
			t.Errorf("%s/%s %s: %d candidates, want 2", r.def, r.state, r.value, len(cands))
			continue
		}
		for _, e := range cands {
			has := slices.Contains(e.Effects, "inc "+r.counter)
			switch e.Label {
			case r.again:
				if !has {
					t.Errorf("%s/%s again edge %q effects %v lack inc %s", r.def, r.state, e.Label, e.Effects, r.counter)
				}
			case r.spent:
				if has {
					t.Errorf("%s/%s spent edge %q raises %s", r.def, r.state, e.Label, r.counter)
				}
			default:
				t.Errorf("%s/%s unexpected candidate %q", r.def, r.state, e.Label)
			}
		}
		found := 0
		for _, st := range d.States {
			for _, e := range st.Edges {
				if slices.Contains(e.Effects, "inc "+r.scope) {
					found++
					target := gateTarget(d.States, e.To)
					if d.Name == "super-design" && st.Name == "AmendRounds" && e.Label == "amend applied: settle the design ledger" {
						// This records the child round already dispatched by AmendRoast.
						if target != "LedgerCheck" {
							t.Errorf("super-design/AmendRounds counted the child round but routed to %s, want LedgerCheck", target)
						}
					} else if target != r.entry {
						t.Errorf("%s: edge %q of %s raises %s but targets %s, want round-entry state %s", r.def, e.Label, st.Name, r.scope, e.To, r.entry)
					}
				}
			}
		}
		if found == 0 {
			t.Errorf("%s: no edge raises %s", r.def, r.scope)
		}
	}
	amend := findDef(t, v, "redesign-cycle")
	if e := invEdge(t, findState(t, amend, "AmendDelta"), "delta computed: the amend roast"); e.To != "AmendRoast" || !slices.Contains(e.Effects, "inc amendRoasts") {
		t.Errorf("AmendDelta edge -> %s %v, want AmendRoast spending one scoped round", e.To, e.Effects)
	}
	top := findDef(t, v, "superauto")
	if e := invEdge(t, findState(t, top, "StepBackAgent"), "step-back written"); !slices.Contains(e.Effects, "inc stepBackWritten/roastCodeRound") {
		t.Errorf("StepBackAgent written edge effects %v lack inc stepBackWritten/roastCodeRound", e.Effects)
	}
	for _, r := range []struct{ def, state, counter string }{
		{"superauto", "StepBack", "stepBackValid/roastCodeRound"},
		{"super-design", "StepCheck", "stepBackValid/roastDesignRound"},
	} {
		e := invEdge(t, findState(t, findDef(t, v, r.def), r.state), "record valid")
		if !slices.Contains(e.Effects, "inc "+r.counter) {
			t.Errorf("%s/%s record valid effects %v lack inc %s", r.def, r.state, e.Effects, r.counter)
		}
	}
}

// dottedPlaceholder is a per-item placeholder such as {work.title}: a value
// that exists only for one item of a list, never in the run's binding scope.
var dottedPlaceholder = regexp.MustCompile(`\{[a-z]+\.[a-z]+\}`)

// inputDocPlaceholders resolve from an input document of the state, so any
// edge may carry them.
var inputDocPlaceholders = map[string]bool{"{target.path}": true, "{prior.path}": true}

// TestNoPlaceholderOutsideBindingScope walks every state of the top-level
// definition and its children: an edge whose effects hold a per-item
// placeholder must be a declared candidate of a Route or an OnRoute row, whose
// closure builds the running edge from concrete values. Any other edge would
// run with the placeholder unbound and halt the run.
func TestNoPlaceholderOutsideBindingScope(t *testing.T) {
	t.Parallel()
	walkDefs(topView(t), func(def wf.DefView) {
		for _, s := range def.States {
			candidates := map[string]bool{}
			for _, l := range s.Route {
				candidates[l] = true
			}
			if s.Cases != nil {
				for _, labels := range s.Cases.Routes {
					for _, l := range labels {
						candidates[l] = true
					}
				}
			}
			for _, e := range s.Edges {
				for _, ef := range e.Effects {
					for _, ph := range dottedPlaceholder.FindAllString(ef, -1) {
						if !inputDocPlaceholders[ph] && !candidates[e.Label] {
							t.Errorf("%s/%s edge %q: effect %q carries %s outside the binding scope on an edge no Route closure builds",
								def.Name, s.Name, e.Label, ef, ph)
						}
					}
				}
			}
		}
	})
}

func TestConflictInvariant(t *testing.T) {
	t.Parallel()
	s := topState(t, "ConflictAgent")
	if !slices.Contains(s.Checks, "base-merge-result") {
		t.Errorf("checks=%v: want explicit merge result form check", s.Checks)
	}
	if s.Retry == nil || s.Retry.Max != "2" || s.Retry.MaxConst != 2 {
		t.Fatalf("retry=%+v: want existing Retry(Const(2)) bound", s.Retry)
	}
	success := invCaseEdge(t, s, "true")
	if success.To != "SweepPrepare" || success.Label != "base absorbed" {
		t.Errorf("accepted resolved:true edge=%+v: want base absorbed into SweepPrepare", success)
	}
	if len(success.Effects) != 2 ||
		!hasEffectHead(success.Effects, "shell.run key=run-field/{slug}/baseAbsorbed/{baseTip}") ||
		!hasEffectHead(success.Effects, "shell.run key=run-phase/{slug}/report") {
		t.Errorf("accepted resolved:true effects=%v: want baseAbsorbed and report phase", success.Effects)
	}
	aborted := invCaseEdge(t, s, "false")
	if aborted.To != "ReportStatusSnapshot" || !hasEffectHead(aborted.Effects, "shell.run key=run-phase/{slug}/report") || !hasEffectHead(aborted.Effects, "shell.run key=sweep-facts/UNAVAILABLE measurement") {
		t.Errorf("resolved:false edge=%+v: want a report without stale sweep evidence", aborted)
	}
	exhausted := invEdge(t, s, s.Retry.Exhausted)
	if exhausted.Fallback != "exhausted" || exhausted.To != "ReportStalled" || len(exhausted.Effects) != 0 {
		t.Errorf("retry exhausted edge=%+v: want effect-free stall", exhausted)
	}
	for _, e := range s.Edges {
		if e.Label != success.Label && e.Label != aborted.Label && (e.To != "ReportStalled" || len(e.Effects) != 0) {
			t.Errorf("unsuccessful edge=%+v: want effect-free stall", e)
		}
	}
}

// TestNoAgentSelfEdge walks every entry definition (superauto, supercode,
// superdesign, superroast) and fails on an agent state with an edge back to
// itself. A retry is wf.Retry; a repair is its own state. Command and sub
// self-routes (bad-invocation re-runs, relaunch stops) are not agent
// self-edges and are out of scope.
func TestNoAgentSelfEdge(t *testing.T) {
	t.Parallel()
	for _, e := range []struct {
		name string
		def  *wf.Def
	}{{"superauto", Definition()}, {"supercode", SuperCode()}, {"superdesign", SuperDesign()}, {"superroast", SuperRoast()}} {
		walkDefs(wf.Inspect(e.def), func(v wf.DefView) {
			for _, s := range v.States {
				if s.Kind != "agent" {
					continue
				}
				for _, ed := range s.Edges {
					if ed.To == s.Name {
						t.Errorf("%s: agent %s/%s has an edge %q to itself; use wf.Retry or a repair state", e.name, v.Name, s.Name, ed.Label)
					}
				}
			}
		})
	}
}

// TestLocalDecisionWithTriggerSkipsAmendDesign: a local step-back decision
// with a mechanical trigger routes to ScopeAgent and never enters AmendDesign.
func TestLocalDecisionWithTriggerSkipsAmendDesign(t *testing.T) {
	t.Parallel()
	got := capOf(freshStepOut(topStepOut{Decision: "local", Trigger: true}, 1, 1), 0, true)
	if got != capLocal {
		t.Fatalf("capOf(local decision, mechanical trigger) = %q, want %q", got, capLocal)
	}
	if e := invCaseEdge(t, topState(t, "CapThrashTest"), string(got)); e.To != "ScopeAgent" {
		t.Errorf("CapThrashTest %s edge -> %s, want ScopeAgent", got, e.To)
	}
}

// loopExitsAt is true when an edge leaves the code-roast loop: into the
// code-roast ledger exit (LedgerCheck), then the kept-brief check and FinalSHAGate.
func loopExitsAt(to string) bool { return to == "LedgerCheck" }

// withoutState drops a state (and so every edge into it) from a walk.
func withoutState(states []wf.StateView, name string) []wf.StateView {
	var out []wf.StateView
	for _, s := range states {
		if s.Name == name {
			continue
		}
		out = append(out, s)
	}
	return out
}

// Every way out of the code-roast loop passes the code-roast ledger exit: the
// only edges into FinalSHAGate are the exit's kept-brief checks and the
// skipCodeRoast route-around when no loop ran.
func TestNothingBypassesTheCodeRoastLedgerExit(t *testing.T) {
	t.Parallel()
	states := topView(t).States
	for _, s := range states {
		for _, e := range s.Edges {
			if e.To != "FinalSHAGate" {
				continue
			}
			switch {
			case s.Name == "CodeKeptAdmission" && e.Label == "no kept findings need a brief":
			case s.Name == "CodeKeptChecked" && e.Label == "kept findings briefed or recorded as limitations":
			case s.Name == "RoastCode" && strings.HasPrefix(e.Label, "skipCodeRoast"):
			default:
				t.Errorf("%s edge %q enters FinalSHAGate past the code-roast ledger exit", s.Name, e.Label)
			}
		}
	}
}

// The site-3 route-back budget: escalate-only after a collection gap or a
// thrash, so the exit never re-enters code where S3 forbids it (this is what
// TestReentryCrossesGuards leaves to CodeRouteBack).
func TestCodeExitBudget(t *testing.T) {
	t.Parallel()
	if codeExitBudget(1, false, false) != 0 || codeExitBudget(0, true, false) != 0 {
		t.Error("a gap or a thrash leaves the code-roast exit a route-back budget")
	}
	// The depth schedule spent: no route-back (the exit parks instead).
	if codeExitBudget(0, false, true) != 0 {
		t.Error("a spent schedule leaves the code-roast exit a route-back budget")
	}
	if got := codeExitBudget(0, false, false); got != maxFixRounds {
		t.Errorf("budget %d, want maxFixRounds (the schedule bounds the route-backs)", got)
	}
}

// The code-roast ledger exit stands in front of FinalSHAGate.
func TestCodeRoastLedgerExitLeadsToTheGate(t *testing.T) {
	t.Parallel()
	s := topState(t, "LedgerCheck")
	if e := invEdge(t, s, "no open work: onward"); gateTarget(topView(t).States, e.To) != "CodeKeptAdmission" {
		t.Errorf("code-roast ledger exit onward -> %s, want CodeKeptAdmission", e.To)
	}
	admission := topState(t, "CodeKeptAdmission")
	if e := invEdge(t, admission, "no kept findings need a brief"); e.To != "FinalSHAGate" {
		t.Errorf("settled code-kept admission -> %s, want FinalSHAGate", e.To)
	}
}
