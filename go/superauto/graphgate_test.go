package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// gb is a test bead under the root r: id, title = id, an open task.
func gb(id string, mods ...func(*gateBead)) gateBead {
	b := gateBead{ID: id, Title: id, Status: "open", Type: "task", Parent: "r", Labels: []string{"sp:r"}}
	for _, m := range mods {
		m(&b)
	}
	return b
}

func owns(xs ...string) func(*gateBead)     { return func(b *gateBead) { b.Owns = xs } }
func consumes(xs ...string) func(*gateBead) { return func(b *gateBead) { b.Consumes = xs } }
func needs(xs ...string) func(*gateBead)    { return func(b *gateBead) { b.Needs = xs } }
func blockedOn(ids ...string) func(*gateBead) {
	return func(b *gateBead) { b.Blocks = append(b.Blocks, ids...) }
}
func under(p string) func(*gateBead) { return func(b *gateBead) { b.Parent = p } }
func asEpic() func(*gateBead)        { return func(b *gateBead) { b.Type = "epic" } }
func closedAs(by string) func(*gateBead) {
	return func(b *gateBead) { b.Status, b.SupersededBy = "closed", by }
}

func linuxTree(beads ...gateBead) gateTree {
	root := gateBead{ID: "r", Title: "r", Status: "open", Type: "epic"}
	return gateTree{Root: "r", Env: gateEnv{OS: "linux", Arch: "amd64", Network: "available"}, Beads: append([]gateBead{root}, beads...)}
}

func gateLines(t gateTree) []string {
	var out []string
	for _, f := range graphGate(t) {
		out = append(out, f.Line())
	}
	return out
}

func wantGate(t *testing.T, tree gateTree, want ...string) {
	t.Helper()
	got := gateLines(tree)
	if !slices.Equal(got, want) {
		t.Fatalf("gate lines:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestGraphGateSoundTreePasses(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("a", owns("Codec", "codec.go")),
		gb("b", consumes("Codec"), blockedOn("a")),
		gb("c", consumes("Codec"), blockedOn("b")), // transitively after a
	))
}

// Item 95: a spec repair adds a producer that depends on its consumer. No bd
// cycle, but the two deadlock.
func TestGraphGateProducerAfterConsumer(t *testing.T) {
	t.Parallel()
	tree := linuxTree(
		gb("t11", consumes("transport")),
		gb("t15", owns("transport"), blockedOn("t11")),
	)
	wantGate(t, tree, `gate: producer-after-consumer transport · t11 "t11"; t15 "t15"`)
	// The repaired tree: the edge turned round.
	wantGate(t, linuxTree(
		gb("t11", consumes("transport"), blockedOn("t15")),
		gb("t15", owns("transport")),
	))
}

func TestGraphGateMissingEdgeNoProducerTwoOwners(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("a", owns("x.go")),
		gb("b", owns("x.go")),
		gb("c", consumes("Thing")),
		gb("d", owns("Api")),
		gb("e", consumes("Api")),
	),
		`gate: no-producer Thing · c "c"`,
		`gate: two-owners x.go · a "a"; b "b"`,
		`gate: missing-edge Api · e "e"; d "d"`,
	)
}

// A closed producer has delivered: no edge is owed. A closed task still owns
// what it built, so a consumer of it has a producer.
func TestGraphGateClosedProducerNeedsNoEdge(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("a", owns("Api"), func(b *gateBead) { b.Status = "closed" }),
		gb("e", consumes("Api")),
	))
}

// Item 85: a redesign superseded .12 and left .19 blocked by it, not by its
// replacement.
func TestGraphGateDanglingDependency(t *testing.T) {
	t.Parallel()
	tree := linuxTree(
		gb("t12", closedAs("t20")),
		gb("t20"),
		gb("t19", blockedOn("t12")),
	)
	wantGate(t, tree, `gate: dangling-dependency superseded by t20 · t19 "t19"; t12 "t12"; t20 "t20"`)
	wantGate(t, linuxTree(gb("t12", closedAs("t20")), gb("t20"), gb("t19", blockedOn("t12", "t20"))))
}

// A superseded bead's allocation is withdrawn: its replacement owns alone.
func TestGraphGateSupersededOwnerWithdrawn(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("old", owns("Api"), closedAs("new")),
		gb("new", owns("Api")),
		gb("use", consumes("Api"), blockedOn("new")),
	))
}

// hermes-ds 2b: a single-file task promoted and re-decomposed into a copy of
// itself.
func TestGraphGateNoProgressDecomposition(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("e", asEpic(), owns("buffer.go")),
		gb("e.1", under("e"), owns("buffer.go")),
	),
		`gate: no-progress child owns what its parent owns · e "e"; e.1 "e.1"`,
		`gate: no-progress epic has a single child · e "e"; e.1 "e.1"`,
		`gate: no-progress promoted task owns one file buffer.go · e "e"`,
	)
	// The root may have one child; a real split passes.
	wantGate(t, linuxTree(gb("only")))
	wantGate(t, linuxTree(
		gb("e", asEpic(), owns("a.go", "b.go")),
		gb("e.1", under("e"), owns("a.go")),
		gb("e.2", under("e"), owns("b.go")),
	))
}

func TestGraphGateCycleAndOutsideTree(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("a", blockedOn("b")),
		gb("b", blockedOn("a")),
		gb("stray", under("")),
		gb("blk", under(""), func(b *gateBead) { b.Labels = []string{labelBlocker} }), // blocker beads live off the tree
	),
		`gate: cycle a -> b -> a · a "a"; b "b"`,
		`gate: outside-tree parent none · stray "stray"`,
	)
}

// The consumer under an epic waits on the epic's blockers; a bead blocked by
// an epic waits on everything under it.
func TestGraphGateEpicWaits(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("p", owns("Api")),
		gb("e", asEpic(), blockedOn("p"), owns("a.go", "b.go")),
		gb("e.1", under("e"), consumes("Api"), owns("a.go")),
		gb("e.2", under("e"), owns("b.go", "Late")),
		gb("z", consumes("Late"), blockedOn("e")),
	))
}

// Item 97: a criterion needing three OSes on a Linux host is refused; the
// split keeps the Linux proof and moves the rest to a verify-elsewhere bead.
func TestGraphGateEnvironmentNeeds(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(gb("t15", needs("os:linux", "os:darwin", "os:windows", "network", "device:tty", "windows"))),
		`gate: environment device:tty (not among the run's devices) · t15 "t15"`,
		`gate: environment os:darwin (this run is on linux) · t15 "t15"`,
		`gate: environment os:windows (this run is on linux) · t15 "t15"`,
		`gate: environment windows (unknown need: use os:, arch:, network, device: or service:) · t15 "t15"`,
	)
	split := linuxTree(
		gb("t15", needs("os:linux")),
		gb("t15-elsewhere", under(""), needs("os:darwin", "os:windows"), func(b *gateBead) { b.Labels = []string{labelVerifyElsewhere} }),
	)
	wantGate(t, split)
	offline := linuxTree(gb("t", needs("network")))
	offline.Env.Network = networkUnavailable
	wantGate(t, offline, `gate: environment network (the network is unavailable) · t "t"`)
}

func TestParseGateDumpReadsBothMetadataForms(t *testing.T) {
	t.Parallel()
	dump := map[string]any{
		"root": "r", "os": "linux", "arch": "amd64", "network": "unknown", "devices": "tty, gpu",
		"tree": []any{
			map[string]any{"id": "r.1", "title": "one", "status": "open", "issue_type": "task", "parent": "r", "labels": []string{"sp:r"},
				"metadata": map[string]any{"sp_owns": []string{"a.go"}, "sp_depth": 1}},
			map[string]any{"id": "r.2", "title": "two", "status": "closed", "issue_type": "task", "labels": []string{"sp:r"},
				"dependencies": []any{
					map[string]any{"depends_on_id": "r", "type": "parent-child"},
					map[string]any{"depends_on_id": "r.1", "type": "blocks"},
					map[string]any{"depends_on_id": "r.3", "type": "supersedes"}},
				"metadata": map[string]any{"sp_consumes": `["a.go"]`, "sp_replaces": `[{"stub":"S","tests":["T"]}]`}},
		},
	}
	raw, _ := json.Marshal(dump)
	tree, err := parseGateDump(raw)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(tree.Env.Devices, []string{"tty", "gpu"}) || tree.Env.Network != "unknown" {
		t.Fatalf("env = %+v", tree.Env)
	}
	one, two := tree.Beads[0], tree.Beads[1]
	if !slices.Equal(one.Owns, []string{"a.go"}) || two.Parent != "r" || !slices.Equal(two.Blocks, []string{"r.1"}) ||
		two.SupersededBy != "r.3" || !slices.Equal(two.Consumes, []string{"a.go"}) || len(two.Replaces) != 1 || two.Replaces[0].Tests[0] != "T" {
		t.Fatalf("beads = %+v", tree.Beads)
	}
	if _, err := parseGateDump([]byte(`{"root":"r","tree":[{"id":"x","metadata":{"sp_owns":"not json"}}]}`)); err == nil {
		t.Fatal("a malformed sp_owns decoded")
	}
}

// gateReadArgs is the argv of a graph gate tree read, nil for any other read:
// bash -c <script> graph-gate-tree <root> <os> <arch> <network> <devices>.
func gateReadArgs(d wf.ObservationDesc) []string {
	if d.Adapter != "shell" || d.Op != "run" {
		return nil
	}
	raw, _ := json.Marshal(d.Args["argv"])
	var argv []string
	if json.Unmarshal(raw, &argv) != nil || len(argv) < 9 || argv[3] != "graph-gate-tree" {
		return nil
	}
	return argv
}

// gateRead answers a graph gate tree read with the tree beads.
func gateRead(d wf.ObservationDesc, tree ...map[string]any) (json.RawMessage, bool) {
	argv := gateReadArgs(d)
	if argv == nil {
		return nil, false
	}
	if tree == nil {
		tree = []map[string]any{}
	}
	parent := argv[4]
	if len(argv) > 9 {
		parent = argv[9]
	}
	dump, _ := json.Marshal(map[string]any{"root": argv[4], "reviewParent": parent, "os": "linux", "arch": "amd64", "network": "available", "devices": "", "tree": tree})
	out, _ := json.Marshal(shell.Result{Stdout: string(dump)})
	return out, true
}

// soundGateRead answers a graph gate tree read with an empty, sound tree, and
// a repair's membership read with no bead lost.
func soundGateRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	if isArgvRead(d, baselineDeliveryCommand) {
		return checkerBaselineRead(d, "")
	}

	if out, ok := soundMembersRead(d); ok {
		return out, true
	}
	return gateRead(d)
}

func soundMembersRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter != "shell" || !strings.Contains(string(argv), `"graph-gate-members"`) {
		return nil, false
	}
	out, _ := json.Marshal(shell.Result{Stdout: `{"root":"","lost":[]}`})
	return out, true
}

func replaces(stub string, tests ...string) func(*gateBead) {
	return func(b *gateBead) { b.Replaces = append(b.Replaces, StubReplacement{Stub: stub, Tests: tests}) }
}

// The escalation plan's E fixture, now over the tree: an unowned shared
// helper, a consumer without an edge and a seam test outside its task give
// all three lines; the repaired tree is sound.
func TestGraphGateOwnershipFixture(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("seam", owns("store.Store", "store/stub.go")),
		gb("pg", owns("store/pg.go"), consumes("store.Store", "util.Retry"), replaces("store/stub.go", "store/stub_test.go"), blockedOn("seam")),
		gb("api", owns("api/handler.go"), consumes("store.Store", "util.Retry")),
		gb("tests", owns("store/stub_test.go"), blockedOn("seam")),
	),
		`gate: no-producer util.Retry · api "api"; pg "pg"`,
		`gate: seam-tests store/stub_test.go · pg "pg"; tests "tests"`,
		`gate: missing-edge store.Store · api "api"; seam "seam"`,
	)
	wantGate(t, linuxTree(
		gb("seam", owns("store.Store", "store/stub.go", "util.Retry")),
		gb("pg", owns("store/pg.go"), consumes("store.Store", "util.Retry"), replaces("store/stub.go", "store/stub_test.go"), blockedOn("seam")),
		gb("api", owns("api/handler.go"), consumes("store.Store", "util.Retry"), blockedOn("pg")), // transitively after seam
	))
}

// A repeated consume is one line; a consumer of a seam test owned only
// through replaces is held to the edge rule; self-use needs no edge.
func TestGraphGateOwnershipEdgeCases(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(gb("a", owns("x")), gb("b", consumes("x", "x"))), `gate: missing-edge x · b "b"; a "a"`)
	wantGate(t, linuxTree(gb("a", replaces("s", "s_test.go")), gb("b", consumes("s_test.go"))), `gate: missing-edge s_test.go · b "b"; a "a"`)
	wantGate(t, linuxTree(gb("a", owns("x"), consumes("x"))))
}

// newGateWorld is a world whose graph gate reads see a sound, empty tree, and
// whose epic E1 lists no bead claimed or closed outside the run (the tree
// ExternalRepair reads after a round that ran tasks; a test's own Set wins).
func newGateWorld() *wftest.World {
	w := wftest.NewWorld()
	wftest.OnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if out, ok := fakeCommitRead(d); ok {
			return out, true
		}
		if out, ok := noRunBriefRead(d); ok {
			return out, true
		}
		if isTreeRead(d) {
			return emptyTree()
		}
		if out, ok := refixDefaultRead(d); ok {
			return out, true
		}
		if out, ok := packageOperandsRead(d); ok {
			return out, true
		}
		// No promotion ledger exists unless a test writes one: the listing
		// the standalone design entry reads is empty.
		if b, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(b), `"promo-ledgers"`) {
			out, _ := json.Marshal(shell.Result{})
			return out, true
		}
		return soundGateRead(d)
	})
	wftest.Set(w, bd.ListByLabel("sp:E1"), []bd.Issue{})
	return w
}

// refixDefaultRead answers spw-x5r's reads in a world that does not script
// them: RefixPlan's and ParkTasks's (no open prerequisites, no merges) and
// the finish build fact (no finish build ran). It also answers the fix loops'
// read of the ledger's `triggers:` line.
func refixDefaultRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	// StepTriggers's read of the rebuilt ledger's `triggers:` line: a world
	// that does not script it has a ledger with no mechanical trigger.
	if out, ok := ledgerTriggersAnswer(d, shell.Result{Stdout: "triggers: none\n"}); ok {
		return out, true
	}
	switch {
	case d.Adapter != "shell" || len(argv) < 4:
		return nil, false
	case argv[3] == "late-kept-excluded":
		out, _ := json.Marshal(shell.Result{})
		return out, true
	case argv[3] == "late-kept-gates":
		return emptyTree()
	case argv[3] == "late-kept-tree" && len(argv) == 5:
		out, _ := json.Marshal(shell.Result{Stdout: fmt.Sprintf(`[{"id":%q,"issue_type":"epic","status":"open"}]`, argv[4])})
		return out, true
	case argv[3] == "task-coverage-tree":
		out, _ := json.Marshal(shell.Result{Stdout: "[]"})
		return out, true
	case argv[2] == refixFactsScript:
		out, _ := json.Marshal(shell.Result{Stdout: "{}"})
		return out, true
	case argv[2] == findingsReadScript: // readiness's ledger read: no ledger
		out, _ := json.Marshal(shell.Result{Stdout: findingsLedgerRead})
		return out, true
	case argv[2] == receiptReadScript && argv[3] == "finish-build",
		// Code's progress read runs in the integration worktree; the
		// top level's (no dir) is the test's to script.
		argv[2] == receiptReadScript && argv[3] == "progress" && d.Args["dir"] != nil && d.Args["dir"] != "":
		out, _ := json.Marshal(shell.Result{})
		return out, true
	}
	return nil, false
}

// findingsLedgerRead is what readiness's ledger read prints in a world that
// does not script it: no ledger. A test that needs one sets it and restores it.
var findingsLedgerRead = "absent\n"

// emptyTree answers ExternalRepair's tree read: no bead claimed or closed
// outside the run.
func emptyTree() (json.RawMessage, bool) {
	raw, _ := json.Marshal(shell.Result{Stdout: "[]"})
	return raw, true
}

// gateOnRead installs a test's read hook; a graph gate read it does not
// answer with a tree dump sees a sound, empty tree.
// noRunBriefRead answers the run brief read with no brief unless a test
// writes one (sw-a564).
func noRunBriefRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	if b, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(b), `"run-brief"`) {
		out, _ := json.Marshal(shell.Result{})
		return out, true
	}
	return nil, false
}

func gateOnRead(w *wftest.World, f func(d wf.ObservationDesc) (json.RawMessage, bool)) {
	wftest.OnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		out, ok := f(d)
		if !ok {
			if out, ok := noRunBriefRead(d); ok {
				return out, true
			}
		}
		if !ok {
			if out, ok := fakeCommitRead(d); ok {
				return out, true
			}
		}
		if !ok {
			if out, ok := soundMembersRead(d); ok {
				return out, true
			}
		}
		if !ok && isTreeRead(d) {
			return emptyTree()
		}
		if !ok {
			if out, ok := refixDefaultRead(d); ok {
				return out, true
			}
		}
		if ok && (gateReadArgs(d) == nil || strings.Contains(string(out), `\"tree\"`)) {
			return out, true // a catch-all that hands the gate no dump is not an answer to it
		}
		if gateReadArgs(d) != nil {
			return soundGateRead(d)
		}
		if !ok {
			return packageOperandsRead(d)
		}
		return out, ok
	})
}

// packageOperandsRead answers the Review prompt's packageOperands read as
// printf would: each bound operand, NUL terminated. It also answers the
// Blocker's reads of what a blocked Rebase and a red build left in the
// records: nothing (the files are absent).
func packageOperandsRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	if d.Adapter != "shell" || json.Unmarshal(raw, &argv) != nil {
		return nil, false
	}
	if len(argv) > 3 && argv[2] == conflictHistoryReadScript {
		out, _ := json.Marshal(shell.Result{})
		return out, true
	}
	if (len(argv) == 2 && argv[0] == "cat" && strings.HasSuffix(argv[1], "-rebase-blocked.txt")) || (len(argv) == 5 && argv[3] == "build-output-tail") {
		out, _ := json.Marshal(shell.Result{Exit: 1})
		return out, true
	}
	if len(argv) < 3 || argv[0] != "printf" || !strings.HasSuffix(argv[2], "/review-package") {
		return nil, false
	}
	out, _ := json.Marshal(shell.Result{Stdout: strings.Join(argv[2:], "\x00") + "\x00"})
	return out, true
}

// A5: a judge-proposed missing edge passes and closes the gap; one that would
// form a cycle, or make a producer wait on its consumer, is refused.
func TestGraphGateJudgeEdges(t *testing.T) {
	t.Parallel()
	tree := linuxTree(
		gb("a", owns("Api")),
		gb("b", consumes("Api")),
		gb("c", blockedOn("b")),
	)
	if got := edgeAddFindings(tree, []graphEdge{{Dependent: "b", Blocker: "a", Artifact: "Api"}}); len(got) != 0 {
		t.Fatalf("the missing edge was refused: %v", got)
	}
	got := edgeAddFindings(tree, []graphEdge{{Dependent: "b", Blocker: "c", Artifact: "x"}, {Dependent: "a", Blocker: "b", Artifact: "y"}, {Dependent: "z", Blocker: "a"}})
	want := []string{
		`gate: add z <- a · not two distinct beads of the tree`,
		`gate: cycle b -> c -> b · b "b"; c "c"`,
		`gate: producer-after-consumer Api · b "b"; a "a"`,
	}
	if !slices.Equal(got, want) {
		t.Fatalf("findings:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

// C3: the report lists each open verify-elsewhere bead under Not verified in
// this environment; a closed one (the evidence arrived) is not listed.
func TestReportListsNotVerifiedInThisEnvironment(t *testing.T) {
	t.Parallel()
	lines := notVerifiedLines([]bd.Issue{
		{ID: "e1.20", Title: "verify elsewhere: live terminal proof on macOS and Windows (os:darwin, os:windows)", Status: bd.Open},
		{ID: "e1.21", Title: "verify elsewhere: done", Status: bd.Closed},
	})
	report := composeReport(ReportInput{StatusLine: "status", NotVerified: lines})
	want := "## Not verified in this environment\n\n- e1.20 verify elsewhere: live terminal proof on macOS and Windows (os:darwin, os:windows) (bd show e1.20)"
	if !strings.Contains(report, want) || strings.Contains(report, "e1.21") {
		t.Fatalf("report:\n%s\nwant it to hold:\n%s", report, want)
	}
	if strings.Contains(composeReport(ReportInput{StatusLine: "status"}), "Not verified in this environment") {
		t.Fatal("the section shows with nothing to list")
	}
}

// The wait relation is bd ready's: a closed bead holds nothing, so a chain
// through it does not order a consumer after its producer.
func TestGraphGateWaitsFollowOpenBlockersOnly(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("p", owns("Api")),
		gb("x", blockedOn("p"), func(b *gateBead) { b.Status = "closed" }),
		gb("c", consumes("Api"), blockedOn("x")),
	), `gate: missing-edge Api · c "c"; p "p"`)
	// A dependent left on a superseded bead whose replacement already closed
	// owes nothing.
	wantGate(t, linuxTree(gb("old", closedAs("new")), gb("new", func(b *gateBead) { b.Status = "closed" }), gb("dep", blockedOn("old"))))
}

// Item 85's root fix: a redesign that supersedes a bead moves its open
// dependents onto the replacement, so the gate finds nothing dangling.
func TestRepointDependentsOfASupersededBead(t *testing.T) {
	t.Parallel()
	tree := linuxTree(gb("t12"), gb("t20"), gb("t19", blockedOn("t12")), gb("t18", blockedOn("t12", "t20")),
		gb("done", blockedOn("t12"), func(b *gateBead) { b.Status = "closed" }))
	got := repointDependents(tree, []beadReplacement{{Old: "t12", Replacement: "t20"}}, nil)
	if len(got) != 1 || got[0].WorkID != "t19" || got[0].BlockerID != "t20" {
		t.Fatalf("repointed %+v, want only t19 onto t20", got)
	}
	tree.Beads[1].Status, tree.Beads[1].SupersededBy = "closed", "t20" // t12 superseded
	tree.Beads[3].Blocks = append(tree.Beads[3].Blocks, "t20")
	wantGate(t, tree)
}

// A bead filed through bd.Create gets its facts by a metadata write.
func TestFactsEffectWritesEveryKey(t *testing.T) {
	t.Parallel()
	// Through the typed bd adapter, which builds its own argv (S3a): the
	// agent-written lists are never shell argv.
	e := factsEffect(wf.KeyOf("k"), beadFacts{ID: "b1", Owns: []string{"a.go"}})
	x, ok := e.(wf.ExternalEffect)
	if !ok || x.Adapter != "bd" || x.Op != "set_metadata" || x.Args["id"] != "b1" {
		t.Fatalf("facts effect %+v, want bd.set_metadata on b1", e)
	}
	fields, _ := x.Args["fields"].(map[string]any)
	for k, want := range map[string]string{metaOwns: `["a.go"]`, metaConsumes: `[]`, metaReplaces: `[]`} {
		if fields[k] != want {
			t.Errorf("field %s = %v, want %s", k, fields[k], want)
		}
	}
}

// The amend record types no facts: a replacement inherits the superseded
// bead's, so the consumers of what it owned keep a producer; and a repoint
// that would close a cycle is skipped.
func TestRedesignReplacementInheritsFacts(t *testing.T) {
	t.Parallel()
	tree := linuxTree(gb("t12", owns("transport")), gb("t20"), gb("t19", consumes("transport"), blockedOn("t12")))
	sup := []beadReplacement{{Old: "t12", Replacement: "t20"}}
	facts := inheritFacts(tree, sup, nil)
	if len(facts) != 1 || facts[0].ID != "t20" || !slices.Equal(facts[0].Owns, []string{"transport"}) {
		t.Fatalf("facts %+v, want t20 owning transport", facts)
	}
	if got := inheritFacts(tree, sup, []beadFacts{{ID: "t20", Owns: []string{"other"}}}); len(got) != 1 || got[0].Owns[0] != "other" {
		t.Fatalf("a replacement's own facts were overwritten: %+v", got)
	}
	cyc := linuxTree(gb("t12"), gb("t20", blockedOn("t19")), gb("t19", blockedOn("t12")))
	if got := repointDependents(cyc, sup, nil); len(got) != 0 {
		t.Fatalf("repointed %+v into a cycle", got)
	}
}

// D1: promotion never changes who produces what. A promoted owner keeps
// producing what it owns until it has children; then its children must own
// all of it between them.
func TestGraphGatePromotionIsProducerNeutral(t *testing.T) {
	t.Parallel()
	before := linuxTree(
		gb("o", owns("ColorDetector", "SyncOutputProbe")),
		gb("c1", consumes("ColorDetector"), blockedOn("o")),
		gb("c2", consumes("SyncOutputProbe"), blockedOn("o")),
	)
	wantGate(t, before)
	promoted := linuxTree(
		gb("o", asEpic(), owns("ColorDetector", "SyncOutputProbe")),
		gb("c1", consumes("ColorDetector"), blockedOn("o")),
		gb("c2", consumes("SyncOutputProbe"), blockedOn("o")),
	)
	wantGate(t, promoted)
	decomposed := linuxTree(
		gb("o", asEpic(), owns("ColorDetector", "SyncOutputProbe")),
		gb("o.1", under("o"), owns("ColorDetector")),
		gb("o.2", under("o"), owns("SyncOutputProbe")),
		gb("c1", consumes("ColorDetector"), blockedOn("o")),
		gb("c2", consumes("SyncOutputProbe"), blockedOn("o")),
	)
	wantGate(t, decomposed)
	// A childless epic and another open task owning the same part are two owners.
	wantGate(t, linuxTree(gb("o", asEpic(), owns("X")), gb("p", owns("X"))),
		`gate: two-owners X · o "o"; p "p"`)
	// A childless epic consumes like a task.
	wantGate(t, linuxTree(gb("o", asEpic(), consumes("X"))), `gate: no-producer X · o "o"`)
}

// D1: a decomposition that drops an owned part is refused against the
// decomposed epic, naming the part.
func TestGraphGateDecompositionThatDropsAPartIsRefused(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("o", asEpic(), owns("ColorDetector", "SyncOutputProbe")),
		gb("o.1", under("o"), owns("ColorDetector")),
		gb("o.2", under("o"), owns("probe_test.go")),
		gb("c2", consumes("SyncOutputProbe"), blockedOn("o")),
	),
		`gate: dropped-part SyncOutputProbe · o "o"`,
		`gate: no-producer SyncOutputProbe · c2 "c2"`,
	)
	// A nested epic's children may cover the part.
	wantGate(t, linuxTree(
		gb("o", asEpic(), owns("A", "B", "c.go")),
		gb("o.1", under("o"), asEpic(), owns("A", "B")),
		gb("o.1.1", under("o.1"), owns("A")),
		gb("o.1.2", under("o.1"), owns("B")),
		gb("o.2", under("o"), owns("c.go")),
	))
}

// E3: a child may own more than its parent lists; the parent is widened to
// its children's parts and the tree passes (the cross-review repros, now
// tests of the widening). A part a grandchild owns covers the grandparent
// through an epic that does not list it.
func TestGraphGateWidensAParentToItsChildren(t *testing.T) {
	t.Parallel()
	wantGate(t, linuxTree(
		gb("e", asEpic(), owns("A", "B")),
		gb("e.1", under("e"), owns("A", "B", "C")),
		gb("e.2", under("e"), owns("D")),
	))
	wantGate(t, linuxTree(
		gb("e", asEpic(), owns("a.go", "b.go")),
		gb("e.1", under("e"), owns("a.go", "c.go")),
		gb("e.2", under("e"), owns("b.go", "d.go")),
	))
	wantGate(t, linuxTree(
		gb("o", asEpic(), owns("A", "B")),
		gb("o.1", under("o"), asEpic()),
		gb("o.1.1", under("o.1"), owns("A")),
		gb("o.1.2", under("o.1"), owns("B")),
		gb("o.2", under("o"), owns("c.go")),
	))
	// Widening never hides a part two beads own.
	wantGate(t, linuxTree(
		gb("e", asEpic(), owns("A")),
		gb("e.1", under("e"), owns("A", "C")),
		gb("e.2", under("e"), owns("C")),
	), `gate: two-owners C · e.1 "e.1"; e.2 "e.2"`)
}

// E1 (hermes-ds rung 3c): beads the workflow makes for its own structure
// are not design material. A promoted or decomposed sweep, blocker, fix or
// verify-elsewhere bead is refused.
func TestGraphGateStructuralBeadsAreNotDesignMaterial(t *testing.T) {
	t.Parallel()
	titled := func(t string) func(*gateBead) { return func(b *gateBead) { b.Title = t } }
	wantGate(t, linuxTree(
		gb("a", owns("A")), gb("b", owns("B")),
		gb("s", asEpic(), titled(sweepTitlePrefix+" demo")),
		gb("s.1", under("s"), titled("Integration sweep copy")),
		gb("s.2", under("s"), titled("Integration sweep copy 2")),
		gb("f", asEpic(), titled("fix-design-1: tighten")),
		gb("f.1", under("f"), owns("F1")), gb("f.2", under("f"), owns("F2")),
	),
		`gate: structural fix bead is promoted or decomposed · f "fix-design-1: tighten"`,
		`gate: structural sweep bead is promoted or decomposed · s "Integration sweep: demo"`,
	)
	// The repair it prescribes passes (hermes-ds rung 3c's end state): the
	// sweep demoted, the copy it was given closed.
	wantGate(t, linuxTree(
		gb("a", owns("A")), gb("b", owns("B")),
		gb("s", titled(sweepTitlePrefix+" demo"), blockedOn("a", "b")),
		gb("s.1", under("s"), titled("Integration sweep copy"), closedAs("")),
	))
	// A sweep labelled with its kind is caught whatever its title.
	wantGate(t, linuxTree(gb("a"), gb("s", asEpic(), func(b *gateBead) { b.Labels = append(b.Labels, kindLabel(kindSweep)) }),
		gb("s.1", under("s")), gb("s.2", under("s"))),
		`gate: structural sweep bead is promoted or decomposed · s "s"`)
}

// E1: PromoReview's check refuses promoting the sweep bead, on the review's
// answer, before ApplyPromo can retype it.
func TestPromotionOfTheSweepIsRefused(t *testing.T) {
	t.Parallel()
	tree := linuxTree(gb("a", owns("A")), gb("b", owns("B")),
		gb("s", func(b *gateBead) { b.Title = sweepTitlePrefix + " demo"; b.Blocks = []string{"a", "b"} }))
	got := promotionFindings(tree, []string{"s"})
	if len(got) != 1 || !strings.HasPrefix(got[0], "gate: structural sweep bead is promoted or decomposed · s ") {
		t.Fatalf("promotion findings %q, want the structural sweep line", got)
	}
	if got := promotionFindings(tree, []string{"a"}); len(got) != 0 {
		t.Fatalf("promoting a task: %q, want none", got)
	}
}
