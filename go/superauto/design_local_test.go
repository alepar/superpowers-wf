package superauto

import (
	"encoding/json"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Replacing the local Sub with a dispatcher loses the independent review units.
func TestDesignDescendIsFreshS1Sub(t *testing.T) {
	d := Design().Def()
	s := designState(t, "Descend")
	if s.Kind != "sub" || s.Child != "design-local-s1" {
		t.Fatalf("Descend = %s %s, want local S1 Sub", s.Kind, s.Child)
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Fatal(ps)
	}
	_ = d.Render()
	_ = d.Hash()
	v := wf.Inspect(d)
	for _, child := range v.Children {
		if child.Name != "design-local-s1" {
			continue
		}
		agents := map[string]bool{}
		for _, s := range child.States {
			if s.Kind == "agent" {
				agents[s.Name] = true
			}
		}
		for _, name := range []string{"LocalBrainstorm", "LocalKeyAbs", "LocalDecompose", "LocalPromoReview", "LocalRepair"} {
			if !agents[name] {
				t.Errorf("missing fresh agent %s", name)
			}
		}
		return
	}
	t.Fatal("local S1 child missing")
}

func TestDesignLocalDigestSyncPreservesRootAndReplays(t *testing.T) {
	dir := t.TempDir()
	spec := filepath.Join(dir, "local.md")
	root := filepath.Join(dir, "root.txt")
	for name, body := range map[string]string{
		spec:                     "## Goal\nlocal\n## Key abstractions\n\n**Widget** — new.\n\nDigest:\n- Widget: owns selection; extend registration; callers never branch.\n## Post-Implementation Notes\nnone\n",
		root:                     "Root prose\n## Global Constraints\nKeep this\n<!-- key-abstractions digest: begin -->\n- RootType: owns root.\n<!-- key-abstractions digest: end -->\nAfter block",
		filepath.Join(dir, "bd"): "#!/usr/bin/env bash\nset -e\ncase $1 in\nshow) jq -Rs '[{description:.}]' \"$ROOT_TEXT\";;\nupdate) cat > \"$ROOT_TEXT\";;\nesac\n",
	} {
		if err := os.WriteFile(name, []byte(body), 0700); err != nil {
			t.Fatal(err)
		}
	}
	run := func() string {
		cmd := exec.Command("bash", "-c", localAbsSyncScript, "sync", spec, "root", "child")
		cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"), "ROOT_TEXT="+root)
		if b, e := cmd.CombinedOutput(); e != nil {
			t.Fatalf("sync: %v %s", e, b)
		}
		b, e := os.ReadFile(root)
		if e != nil {
			t.Fatal(e)
		}
		return string(b)
	}
	first := run()
	second := run()
	for _, want := range []string{"Root prose", "Keep this", "- RootType: owns root.", "- Widget: owns selection; extend registration; callers never branch.", "After block"} {
		if !strings.Contains(first, want) {
			t.Errorf("synced root lacks %q: %s", want, first)
		}
	}
	if second != first {
		t.Errorf("sync replay changed root\nfirst: %s\nsecond: %s", first, second)
	}
}

func localDesignHarness() *wf.Def { return localDesignHarnessAt(2) }

func localDesignHarnessAt(depth int, configure ...func(LocalDesignInput) LocalDesignInput) *wf.Def {
	d := wf.New("local-test")
	type LocalRun struct{}
	sub := wf.NewSub[LocalRun](d, localDesign(), func(wf.Ctx) LocalDesignInput {
		in := LocalDesignInput{TreeRootID: "root", LocalEpicID: "child", LocalSpecPath: "docs/child-design.md", LocalDepth: depth, IntegrationWorktree: "/wt", Options: Options{Autonomous: true}}
		if len(configure) != 0 {
			return configure[0](in)
		}
		return in
	})
	done := wf.NewTerminal[LocalDesignComplete](d, wf.Success)
	stopped := wf.NewTerminal[LocalDesignStopped](d, wf.Stopped)
	sub.Exits(wf.OnExit[LocalDesignComplete](sub.To(done, "done")), wf.OnExit[LocalDesignStopped](sub.To(stopped, "unfinished")),
		wf.OnExit[LocalDesignUnfinished](sub.To(wf.NewTerminal[LocalDesignUnfinished](d, wf.Stopped), "an agent spent its attempts")))
	return d
}

func localDesignSteps() []wftest.Step {
	return []wftest.Step{
		wftest.SubmitAt("LocalBrainstorm", brainstormOut{Spec: Spec{Goal: "child"}}),
		wftest.SubmitAt("LocalKeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions; extends Thing."}),
		wftest.SubmitAt("LocalDecompose", designPlan{EpicID: "child"}),
		wftest.SubmitAt("LocalPromoReview", promoOut{Status: promoComplete, Rows: promotionRowsForTest([]string{"grandchild"})}),
	}
}

func runLocalDesign(t *testing.T, w *wftest.World, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	return wftest.New(localDesignHarness(), wftest.WithWorld(w), wftest.WithTB(t), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(map[string]string{"records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"})).Run(steps...)
}

func localMarkerClears(w *wftest.World) int {
	n := 0
	for _, e := range wftest.Applied(w) {
		b, _ := json.Marshal(e.Args)
		if strings.Contains(string(b), `"--remove-label","sp:needs-design"`) {
			n++
		}
	}
	return n
}

func TestDesignLocalFailuresRetainMarker(t *testing.T) {
	for _, point := range []string{"commit", "sync", "promotion"} {
		t.Run(point, func(t *testing.T) {
			w := localPromotionWorld()
			steps := localDesignSteps()
			switch point {
			case "commit":
				wftest.FailApply(w, "git", "commit", "commit failed")
				steps = steps[:1]
			case "sync":
				wftest.Exit(w, 1, "bash", "-c", localAbsSyncScript)
				steps = steps[:2]
			case "promotion":
				// A refused promotion goes to the tracker repair (graph-gate
				// E2); one the tracker keeps refusing spends its two repairs.
				// The level does not stop on it: the promotion is left out,
				// recorded as a gap in the level's ledger, and the level
				// completes on the tree it has.
				wftest.Exit(w, 1, "bd", "update", "grandchild", "-t", "epic")
				repaired := wftest.SubmitAt("LocalPromoteTrackerRepair", gateRepairOut{Summary: "nothing to change"})
				steps = append(steps, repaired, repaired)
			}
			tr := runLocalDesign(t, w, steps...)
			want := "LocalDesignStopped"
			if point == "promotion" {
				want = "LocalDesignComplete"
			}
			if tr.Terminal() != want {
				t.Fatalf("terminal %q, want %s, route %v", tr.Terminal(), want, tr.Route())
			}
			repairs := 0
			for _, st := range tr.Route() {
				if st == "design-local-s1/LocalPromoteTrackerRepair" {
					repairs++
				}
			}
			if point == "promotion" {
				entries := gateLedgerEntries(w)
				if repairs != 2 || len(entries) != 1 || !strings.Contains(entries[0], "- [gap] LocalPromoteTrackerSpent could not act: edge effect") {
					t.Errorf("route %v, gate ledger %q: want two tracker repairs, then the refused promotion recorded as a gap", tr.Route(), entries)
				}
				return
			}
			if n := localMarkerClears(w); n != 0 {
				t.Errorf("cleared unfinished marker %d times", n)
			}
		})
	}
}

func TestDesignLocalResumeDoesNotDuplicateEffects(t *testing.T) {
	for i, point := range []string{"commit", "sync", "promotion"} {
		t.Run(point, func(t *testing.T) {
			w := localPromotionWorld()
			steps := localDesignSteps()
			after := []int{1, 2, 4}[i]
			adapter, op := "shell", "run"
			if point == "commit" {
				adapter, op = "git", "commit"
			}
			replay := append([]wftest.Step{}, steps[:after]...)
			replay = append(replay, wftest.CrashAfterIntent(adapter, op), wftest.Resume())
			replay = append(replay, steps[after:]...)
			tr := runLocalDesign(t, w, replay...)
			if tr.Terminal() != "LocalDesignComplete" {
				t.Fatalf("terminal %s", tr.Terminal())
			}
			if n := localMarkerClears(w); n != 1 {
				t.Errorf("clear count %d", n)
			}
			keys := map[string]bool{}
			for _, e := range wftest.Applied(w) {
				key := fmt.Sprint(e.Key)
				if keys[key] {
					t.Errorf("duplicate effect %s", key)
				}
				keys[key] = true
				if e.Adapter == "bd" && (e.Op == "create" || e.Op == "close") {
					t.Errorf("unexpected root effect %s", e.Op)
				}
			}
		})
	}
}

func TestDesignLocalIssuesUseBoundedFreshReviews(t *testing.T) {
	w := newGateWorld()
	steps := localDesignSteps()[:3]
	for i := 0; i < 3; i++ {
		steps = append(steps, wftest.SubmitAt("LocalPromoReview", promoOut{Status: promoIssues}))
		if i < 2 {
			steps = append(steps, wftest.SubmitAt("LocalRepair", designPlan{EpicID: "child"}))
		}
	}
	// The third review's ISSUES no longer stop the level: at the default
	// standard depth it takes the cycle's step-back (fix-loop-depth 2).
	tr := runLocalDesign(t, w, steps...)
	if route := tr.Route(); tr.Terminal() != "" || route[len(route)-1] != "design-local-s1/LocalStepBack" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), route)
	}
	dumps := appliedKeys(w, "local-tree-repair/")
	for _, e := range dumps {
		argv := argvOf(e)
		if len(argv) != 6 || argv[4] != "sp:root" || argv[5] != "/records/child-tree.json" || e.Args["dir"] != "/wt" {
			t.Errorf("local repair tree dump dir = %q, argv = %q", e.Args["dir"], argv)
		}
	}
	if n := len(dumps); n != 2 {
		t.Errorf("applied %d local tree dumps after repair, want 2", n)
	}
	if localMarkerClears(w) != 0 {
		t.Fatal("unfinished ISSUES cleared marker")
	}
	tokens := map[string]bool{}
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalInstructionIssued && r.State == "LocalPromoReview" {
			var x wf.InstructionIssuedData
			_ = json.Unmarshal(r.Data, &x)
			if tokens[x.Token] {
				t.Fatal("review reused instruction", x.Token)
			}
			tokens[x.Token] = true
		}
	}
	if len(tokens) != 3 {
		t.Errorf("review instructions %d", len(tokens))
	}
}

// A reused local output or root/local identity collision breaks the next
// admission, reviewer instance identities, or the exact marker write sequence.
func TestDesignNestedVisitsAreFresh(t *testing.T) {
	testDesignNestedVisits(t, false)
}

// Coverage-created pending epics need not have promotion depth metadata.
func TestDesignLocalCoverageCreatedDepth(t *testing.T) {
	testDesignNestedVisits(t, true)
}

func TestPhaseOneComposedWorkflow(t *testing.T) {
	t.Run("unanswered", func(t *testing.T) { testDesignNestedVisits(t, true, "wait") })
	t.Run("answer-resume", func(t *testing.T) { testDesignNestedVisits(t, true, "resume") })
}

func testDesignNestedVisits(t *testing.T, missingDepth bool, policy ...string) {
	tree := []cursorIssue{
		epic("e1", "", 0, 0, "sp:e1"),
		epic("e1.1", "e1", 1, 1, "sp:e1", "sp:needs-design"),
		epic("e1.2", "e1", 1, 2, "sp:e1", "sp:needs-design"),
	}
	pending := append([]cursorIssue{}, tree[1:]...)
	if missingDepth {
		pending[0].NoMarker = true
		tree = tree[:1]
	}
	bin, data := cursorStubBD(t, "e1", tree)
	w := designWorld()
	var cleared []string
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Adapter != "shell" {
			return
		}
		raw, _ := json.Marshal(e.Args["argv"])
		var argv []string
		_ = json.Unmarshal(raw, &argv)
		if len(argv) > 4 && argv[0] == "bd" && argv[1] == "update" && argv[3] == "--remove-label" {
			cleared = append(cleared, argv[2])
			for i := range tree {
				if tree[i].ID == argv[2] {
					tree[i].Labels = []string{"sp:e1"}
				}
			}
		}
		if len(argv) > 5 && argv[0] == "bd" && argv[2] == "e1.1.1" && argv[3] == "-t" {
			tree = append(tree, epic("e1.1.1", "e1.1", 2, 1, "sp:e1", "sp:needs-design"))
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if args := gateReadArgs(d); args != nil {
			if len(args) > 9 && args[9] == "e1.1" {
				return gateRead(d, map[string]any{"id": "e1.1.1", "parent": "e1.1", "issue_type": "task", "title": "t1", "metadata": map[string]any{metaSize: leafSizeForTest()}})
			}
			return gateRead(d)
		}
		if d.Adapter == "bd" && d.Op == "list" {
			rows := []bd.Issue{}
			for _, x := range tree {
				rows = append(rows, bd.Issue{ID: x.ID, Parent: x.Parent, Type: x.Type, Labels: x.Labels, Status: bd.Open})
			}
			b, _ := json.Marshal(rows)
			return b, true
		}
		argv, _ := json.Marshal(d.Args["argv"])
		if d.Adapter == "shell" && strings.Contains(string(argv), "local-cursor") {
			rows := []map[string]any{}
			for _, x := range tree {
				rows = append(rows, x.json())
			}
			b, _ := json.Marshal(rows)
			if err := os.WriteFile(filepath.Join(data, "list.json"), b, 0600); err != nil {
				t.Fatal(err)
			}
			out, errb, code := runCursor(t, bin, data, "e1", true, "e1")
			if code != 0 {
				t.Fatalf("cursor %d: %s", code, errb)
			}
			next := strings.Fields(out)[1]
			if next != "none" {
				for _, x := range tree {
					if x.ID == next {
						payload, _ := json.Marshal([]map[string]any{x.json()})
						out += string(payload)
					}
				}
			}
			result, _ := json.Marshal(shell.Result{Stdout: out})
			return result, true
		}
		// Model coverage filing pending epics without promotion metadata. The
		// changed coverage result below must send them through the real cursor.
		if missingDepth && len(tree) == 1 && strings.Contains(string(argv), "coverage-inputs") {
			tree = append(tree, pending...)
		}
		return designScriptReads(d)
	})
	steps := designThroughCoverage()[:4]
	if missingDepth {
		steps = append([]wftest.Step{}, designThroughCoverage()...)
		steps[len(steps)-1] = wftest.SubmitAt("CoverageApply", coverageApplied{TreeChanged: true})
	}
	if len(policy) > 0 {
		steps = append(steps[:4], append([]wftest.Step{wftest.AnswerAt("TopSplit", "apply")}, steps[4:]...)...)
		steps[len(steps)-1] = wftest.SubmitAt("CoverageApply", coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "R7", Evidence: "R7 quote", Proposal: "review scope"}}})
		if policy[0] == "wait" {
			tr := runDesign(t, Options{SkipPlanRoast: true}, w, steps...)
			if visitsOf(tr, "CoverageOrphan") != 1 || visitsOf(tr, "Descend") != 0 || len(cleared) != 0 || tr.Terminal() != "" {
				t.Fatalf("unanswered scope admitted children: %v %v", tr.Route(), cleared)
			}
			for _, r := range tr.Journal() {
				if r.Kind == wf.JournalChildSpawned {
					var x wf.ChildSpawnedData
					_ = json.Unmarshal(r.Data, &x)
					if x.Def == "design-local-s1" {
						t.Fatal("premature child", x.ID)
					}
				}
			}
			return
		}
		steps = append(steps, wftest.Resume(), wftest.AnswerAt("CoverageOrphan", "apply"), wftest.SubmitAt("CoverageDisposition", coverageApplied{TreeChanged: true}))
	}
	for _, id := range []string{"e1.1", "e1.1.1", "e1.2"} {
		promoted := []string{}
		if id == "e1.1" {
			promoted = []string{"e1.1.1"}
		}
		steps = append(steps, wftest.SubmitAt("LocalBrainstorm", brainstormOut{Spec: Spec{Goal: id}}),
			wftest.SubmitAt("LocalKeyAbs", keyAbsOut{Section: "## Key abstractions\n\nNo new abstractions."}),
			wftest.SubmitAt("LocalDecompose", designPlan{EpicID: id}),
			wftest.SubmitAt("LocalPromoReview", promoOut{Status: promoComplete, Rows: promotionRowsForTest(promoted)}))
	}
	steps = append(steps, designThroughCoverage()[4:]...)
	// The root has several leaves, so model adoption of its single sweep.
	steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))
	tr := runDesign(t, Options{Autonomous: len(policy) == 0, SkipPlanRoast: true}, w, steps...)
	if len(policy) > 0 && (visitsOf(tr, "CoverageOrphan") != 1 || visitsOf(tr, "CoverageDisposition") != 1 || tr.Terminal() != "DesignReady") {
		t.Fatalf("policy resume lost continuity: %v", tr.Route())
	}
	if t.Failed() {
		for _, r := range tr.Journal() {
			if r.Seq > 74 {
				t.Log(r.Kind, string(r.Data))
			}
		}
	}
	if got := strings.Join(cleared, ","); got != "e1.1,e1.1.1,e1.2" {
		t.Fatalf("completed order %q", got)
	}
	instances := map[string]bool{}
	locals := []LocalDesignInput{}
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalChildSpawned {
			var x wf.ChildSpawnedData
			_ = json.Unmarshal(r.Data, &x)
			if x.Def == "design-local-s1" {
				if instances[x.ID] {
					t.Fatal("reused child instance", x.ID)
				}
				instances[x.ID] = true
				var in LocalDesignInput
				_ = json.Unmarshal(x.Input, &in)
				locals = append(locals, in)
			}
		}
	}
	if len(locals) != 3 {
		t.Fatalf("local admissions %d", len(locals))
	}
	for i, id := range []string{"e1.1", "e1.1.1", "e1.2"} {
		in := locals[i]
		if want := []int{1, 2, 1}[i]; in.LocalDepth != want {
			t.Errorf("admission %s depth %d, want %d", id, in.LocalDepth, want)
		}
		if in.LocalEpicID != id || in.TreeRootID != "e1" || !strings.HasSuffix(in.LocalSpecPath, "/"+id+"-design.md") {
			t.Errorf("admission %d: %+v", i, in)
		}
	}
	for _, name := range []string{"CoverageRound", "RoastOffer", "GraphPass", "DesignReadyState"} {
		want := 1
		if missingDepth && name == "CoverageRound" {
			want = 2
		}
		if visitsOf(tr, name) != want {
			t.Errorf("root %s visits = %d", name, visitsOf(tr, name))
		}
	}
	// Every fresh child must issue its own two read-only reviewer instructions.
	for id := range instances {
		for _, state := range []string{"LocalKeyAbs", "LocalPromoReview"} {
			n := 0
			for _, r := range tr.Journal() {
				if r.Instance == id && r.State == state && r.Kind == wf.JournalInstructionIssued {
					n++
				}
			}
			if n != 1 {
				t.Errorf("instance %s has %d %s instructions", id, n, state)
			}
		}
	}
}

// Admission must reject forged or malformed selections before a local pass starts.
func TestDesignLocalSelectionValidation(t *testing.T) {
	const root = "e1"
	valid := []bd.Issue{
		{ID: root, Type: "epic", Status: bd.Open, Labels: []string{"sp:e1"}},
		{ID: "e1.1", Parent: root, Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}},
	}
	for _, tc := range []struct {
		name, next string
		depth      int
		change     func([]bd.Issue)
	}{
		{name: "selected ID mismatch", next: "other", depth: 1},
		{name: "zero cursor depth", next: "e1.1", depth: 0},
		{name: "negative cursor depth", next: "e1.1", depth: -1},
		{name: "cycle", next: "e1.1", depth: 1, change: func(tree []bd.Issue) { tree[1].Parent = "e1.1" }},
		{name: "foreign ancestry", next: "e1.1", depth: 1, change: func(tree []bd.Issue) { tree[1].Parent = "foreign" }},
		{name: "missing parent", next: "e1.1", depth: 1, change: func(tree []bd.Issue) { tree[1].Parent = "" }},
		{name: "closed selection", next: "e1.1", depth: 1, change: func(tree []bd.Issue) { tree[1].Status = bd.Closed }},
		{name: "leaf selection", next: "e1.1", depth: 1, change: func(tree []bd.Issue) { tree[1].Type = "task" }},
		{name: "missing root label", next: "e1.1", depth: 1, change: func(tree []bd.Issue) { tree[1].Labels = []string{"sp:needs-design"} }},
		{name: "missing pending label", next: "e1.1", depth: 1, change: func(tree []bd.Issue) { tree[1].Labels = []string{"sp:e1"} }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := append([]bd.Issue{}, valid...)
			if tc.change != nil {
				tc.change(tree)
			}
			stdout := fmt.Sprintf("next: %s · depth: %d · count: 2 · tripwire: none\n", tc.next, tc.depth) + `[{"id":"e1.1","metadata":{"sp_depth":1}}]`
			if _, err := readLocalSelection(stdout, DesignInput{}, root, wf.Ref[Spec]{Path: "docs/root-design.md"}, tree); err == nil {
				t.Fatal("invalid local selection admitted")
			}
		})
	}
}

// hermes-ds 2b: a promoted single-file task re-decomposed into one child that
// owns the same file is refused in place by the graph gate, and the repaired
// tree (the epic demoted back, its copy closed) is accepted on the same attempt.
func TestDesignLocalCopyOfItselfIsRefused(t *testing.T) {
	w := newGateWorld()
	reads := 0
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		args := gateReadArgs(d)
		if args == nil {
			return nil, false
		}
		if len(args) <= 9 {
			reads++
		}
		if reads <= 1 {
			return gateRead(d,
				dumpBead("child", "Buffer methods", func(b map[string]any) { b["issue_type"], b["parent"] = "epic", "root" }, meta(metaOwns, "buffer.go")),
				dumpBead("child.1", "Buffer methods", func(b map[string]any) { b["parent"] = "child" }, meta(metaOwns, "buffer.go")))
		}
		return gateRead(d, dumpBead("child", "Buffer methods", func(b map[string]any) { b["parent"] = "root" }, meta(metaOwns, "buffer.go")),
			dumpBead("child.1", "Buffer methods", func(b map[string]any) { b["parent"] = "child"; b["status"] = "closed" }))
	})
	steps := localDesignSteps()
	tr := runLocalDesign(t, w, append(steps[:3:3], steps[2:]...)...)
	var refusals []string
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalRefused {
			var d wf.RefusedData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			refusals = append(refusals, d.Reasons...)
		}
	}
	got := strings.Join(refusals, "\n")
	for _, want := range []string{
		`gate: no-progress epic has a single child · child "Buffer methods"; child.1 "Buffer methods"`,
		`gate: no-progress promoted task owns one file buffer.go · child "Buffer methods"`,
		"demote the epic back to a task",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("refusal lacks %q:\n%s", want, got)
		}
	}
	if reads < 2 {
		t.Errorf("gate reads = %d, want the refused submission's and the accepted one's", reads)
	}
}

// G3: parent admission owns the depth budget. An admitted local pass must
// honor a person-approved extension beyond the former fixed cap.
func TestDesignLocalPromotionHonorsExtendedDepth(t *testing.T) {
	for _, tc := range []struct {
		depth    int
		promoted bool
	}{{3, true}, {4, true}, {8, true}} {
		w := localPromotionWorld()
		tr := wftest.New(localDesignHarnessAt(tc.depth), wftest.WithWorld(w), wftest.WithTB(t), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(map[string]string{"records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"})).Run(localDesignSteps()...)
		if tr.Terminal() != "LocalDesignComplete" {
			t.Fatalf("depth %d: terminal %q, route %v", tc.depth, tr.Terminal(), tr.Route())
		}
		var promoted, recorded bool
		for _, e := range wftest.Applied(w) {
			key := fmt.Sprint(e.Key)
			promoted = promoted || strings.HasPrefix(key, "local-promote/")
			if strings.HasPrefix(key, "design-scope/depth-cap-") {
				b, _ := json.Marshal(e.Args)
				recorded = strings.Contains(string(b), "depth-cap/child")
			}
		}
		if promoted != tc.promoted || recorded == tc.promoted {
			t.Errorf("depth %d: promoted %v, cap recorded %v; want promoted %v", tc.depth, promoted, recorded, tc.promoted)
		}
	}
}

// This local decomposition files grandchild before its review. Other graph
// observations remain empty because these tests isolate the promotion effects.
func localPromotionWorld() *wftest.World {
	w := newGateWorld()
	wftest.OnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if args := gateReadArgs(d); len(args) > 9 {
			return gateRead(d, map[string]any{"id": "grandchild", "parent": "child", "issue_type": "task", "title": "t1", "metadata": map[string]any{metaSize: leafSizeForTest()}})
		}
		return soundGateRead(d)
	})
	return w
}

// The local promotion loop follows the depth as the root's does: at quick,
// the third review's ISSUES are parked in this level's ledger and its
// verdicts applied, never LocalDesignStopped.
func TestLocalPromotionLoopParksAtQuickDepth(t *testing.T) {
	w := newGateWorld()
	var ledger []string
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "promo-ledger/") {
			ledger = append(ledger, fmt.Sprint(e.Key))
		}
	})
	steps := localDesignSteps()[:3]
	for i := 0; i < 3; i++ {
		steps = append(steps, wftest.SubmitAt("LocalPromoReview", promoOut{Status: promoIssues, Issues: []string{fmt.Sprintf("finding %d", i+1)}}))
		if i < 2 {
			steps = append(steps, wftest.SubmitAt("LocalRepair", designPlan{EpicID: "child"}))
		}
	}
	tr := wftest.New(localDesignHarness(), wftest.WithWorld(w), wftest.WithTB(t), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(map[string]string{"records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt", DepthParam: "quick"})).Run(steps...)
	route := tr.Route()
	park := slices.Index(route, "design-local-s1/LocalPromoPark")
	if tr.Terminal() == "LocalDesignStopped" || park < 0 || !slices.Contains(route[park:], "design-local-s1/LocalPromote") {
		t.Fatalf("terminal %q: the third review was not parked on to LocalPromote: %v", tr.Terminal(), route)
	}
	if len(ledger) != 3 {
		t.Errorf("ledger writes %v, want two repairs and the park", ledger)
	}
}
