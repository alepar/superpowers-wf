package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
)

func TestRedesignLintsAndRenders(t *testing.T) {
	t.Parallel()
	d := Redesign().Def()
	if d.Name() != "redesign-cycle" || strings.HasPrefix(d.Name(), "stub-") {
		t.Fatalf("def name %q, want redesign-cycle", d.Name())
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Fatalf("lint problems: %v", ps)
	}
	if out := d.Render(); !strings.Contains(out, "RedesignApplied") {
		t.Errorf("render lacks the applied terminal:\n%s", out)
	}
	n := 0
	for _, s := range wf.Inspect(d).States {
		if s.Kind == "terminal" {
			n++
		}
	}
	// Ordinary and scoped unfiled cycles share the same terminal.
	if n != 4 {
		t.Errorf("%d terminals, want 4", n)
	}
}

func TestRedesignSevenStates(t *testing.T) {
	t.Parallel()
	have := map[string]bool{}
	for _, s := range wf.Inspect(Redesign().Def()).States {
		have[s.Name] = true
	}
	tokens := []string{"started", "amend-checked", "specs-committed", "beads-filed", "applied", "aborted", "thrash"}
	for _, tok := range tokens {
		if redesignReplay[tok] == "" {
			t.Errorf("state %q has no replay action", tok)
		}
		if name := redesignStates[tok]; !have[name] {
			t.Errorf("state %q (marker %q) is not in the definition", tok, name)
		}
	}
	if len(redesignReplay) != len(tokens) || len(redesignStates) != len(tokens) {
		t.Errorf("replay map has %d entries and state map %d, want %d", len(redesignReplay), len(redesignStates), len(tokens))
	}
	if !have["AmendRoast"] {
		t.Errorf("the amend roast Sub state is missing")
	}
}

func TestRedesignBeadsKeyed(t *testing.T) {
	t.Parallel()
	var creates, deps int
	for _, s := range wf.Inspect(Redesign().Def()).States {
		if s.Name != "BeadsFiled" && s.Name != "BeadsWire" {
			continue
		}
		for _, e := range s.Edges {
			for _, ef := range e.Effects {
				switch {
				case strings.HasPrefix(ef, "bd.create"):
					creates++
					if !strings.Contains(ef, "key=bd/sp:redesign-{loop}-{cycle}/") &&
						!strings.Contains(ef, "key=bd/{amendBeadLabel}/") {
						t.Errorf("bd.create effect lacks its label+title key: %q", ef)
					}
				case strings.HasPrefix(ef, "bd.dep_add"):
					deps++
					if !strings.Contains(ef, "key=") {
						t.Errorf("bd.dep_add effect lacks a key: %q", ef)
					}
				}
			}
		}
	}
	if creates != 2 || deps != 2 {
		t.Errorf("BeadsFiled and BeadsWire edges carry %d bd.create and %d bd.dep_add effects, want 2 each for ordinary and conflict amendments", creates, deps)
	}
}

// The cycle's instance is fresh per entry, so roastDesignRound lives only in
// the parents and rises on their RedesignApplied exits, the only exit reached
// after the amend roast ran.
func TestRoastDesignRoundRaisedByParents(t *testing.T) {
	t.Parallel()
	const inc = "inc roastDesignRound"
	count := func(effs []string) int {
		n := 0
		for _, ef := range effs {
			if ef == inc {
				n++
			}
		}
		return n
	}
	v := topView(t)
	cycle := findDef(t, v, "redesign-cycle")
	for _, c := range cycle.Counters {
		if strings.HasPrefix(c, "roastDesignRound") {
			t.Errorf("redesign-cycle declares %s: a child counter resets on every entry", c)
		}
	}
	for _, s := range cycle.States {
		for _, e := range s.Edges {
			if count(e.Effects) != 0 {
				t.Errorf("redesign-cycle/%s edge %q carries %s", s.Name, e.Label, inc)
			}
		}
	}
	// The applied exit leads to AmendRounds, whose declared edge carries the
	// rise (one per dispatched amend roast at run time).
	applied := func(def wf.DefView, state string) []string {
		s := findState(t, def, state)
		for _, e := range s.Edges {
			if e.Label == s.Exits["RedesignApplied"] {
				if e.To != "AmendRounds" {
					t.Fatalf("%s/%s applied exit goes to %s, want AmendRounds", def.Name, state, e.To)
				}
				return findState(t, def, "AmendRounds").Edges[0].Effects
			}
		}
		t.Fatalf("%s/%s has no RedesignApplied exit edge", def.Name, state)
		return nil
	}
	if got := count(applied(findDef(t, v, "super-design"), "Amend")); got != 1 {
		t.Errorf("super-design Amend applied exit carries %s %d times, want 1 for the scoped roast", inc, got)
	}
	if got := count(applied(v, "AmendDesign")); got != 1 {
		t.Errorf("top-level AmendDesign applied exit carries %s %d times, want 1", inc, got)
	}
}

// The design roast's disposition reset keys on redesignsApplied, which rises
// only on the Amend applied exit: roastDesignRound also rises on fix and
// extension edges and would reset the carried findings without a redesign.
func TestRedesignsAppliedRaisedOnlyByAmendApplied(t *testing.T) {
	t.Parallel()
	const inc = "inc redesignsApplied"
	design := findDef(t, topView(t), "super-design")
	for _, s := range design.States {
		for _, e := range s.Edges {
			has := false
			for _, ef := range e.Effects {
				has = has || ef == inc
			}
			// the applied exit's round accounting, after Amend; its failure routes apply nothing
			want := s.Name == "AmendRounds" && e.Class == ""
			if has != want {
				t.Errorf("super-design/%s edge %q carries %s = %v, want %v", s.Name, e.Label, inc, has, want)
			}
		}
	}
}

// redesignBind and redesignRun are the states of the redesign test harness.
type (
	redesignBind struct{}
	redesignRun  struct{}
)

// redesignHarness runs the redesign cycle as a child of a one-state parent, as
// both loops do, with a fake super-roast for the amend roast.
// redesignHarnessBase is the carried design rounds the harness's caller
// numbers after (spw-666): its Round is that base plus the harness's own 2.
var redesignHarnessBase int

// redesignHarnessRounds is the caller's design roast rounds after the base:
// the harness cycle runs at Round = base + rounds.
var redesignHarnessRounds = 2

func redesignHarness(loops ...LoopKind) *wf.Def {
	loop := LoopDesign
	if len(loops) > 0 {
		loop = loops[0]
	}
	return redesignHarnessFor("e1", loop)
}

// redesignHarnessFor is redesignHarness over a recorded run's epic.
func redesignHarnessFor(epic string, loop LoopKind) *wf.Def {
	return redesignHarnessIn(epic, loop, "/wt")
}

func redesignHarnessIn(epic string, loop LoopKind, worktree string, scoped ...bool) *wf.Def {
	d := wf.New("redesign-harness")
	opts := wf.Options[Options](d)
	// The top level binds {workdir} at P5; the harness stands in for it.
	bind := wf.NewCompute[redesignBind, finishBound](d, func(wf.Ctx) (finishBound, error) { return finishBound{Workdir: worktree}, nil })
	sub := wf.NewSub[redesignRun](d, buildRedesign(fakeRoast(), scoped...), func(c wf.Ctx) RedesignInput {
		return RedesignInput{Loop: loop, Cycle: 1, Round: redesignHarnessBase + redesignHarnessRounds, RoundBase: redesignHarnessBase, EpicID: epic, IntegrationWorktree: worktree, Options: wf.OptionsOf(c, opts)}
	})
	applied := wf.NewTerminal[RedesignApplied](d, wf.Success)
	aborted := wf.NewTerminal[RedesignAborted](d, wf.Stopped)
	thrash := wf.NewTerminal[RedesignThrash](d, wf.Stopped)
	unfiled := wf.NewTerminal[RedesignUnfiled](d, wf.Stalled)
	sub.Exits(
		wf.OnExit[RedesignApplied](sub.To(applied, "applied")),
		wf.OnExit[RedesignAborted](sub.To(aborted, "aborted")),
		wf.OnExit[RedesignThrash](sub.To(thrash, "thrash")),
		wf.OnExit[RedesignUnfiled](sub.To(unfiled, "unfiled")),
	)
	toSub := bind.To(sub, "worktree bound")
	bind.Route(func(finishBound, wf.Ctx) wf.Edge[redesignBind] { return toSub }, toSub)
	return d
}

const (
	amendLastGood       = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	amendSecondLastGood = "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
)

func TestAmendRejectsTruncatedLastGoodAndAcceptsCorrection(t *testing.T) {
	t.Parallel()
	for _, format := range []string{"sha1", "sha256"} {
		t.Run(format, func(t *testing.T) {
			isolate(t)
			repo := t.TempDir()
			gitIn(t, repo, "init", "-q", "--object-format="+format)
			gitIn(t, repo, "commit", "-q", "--allow-empty", "-m", "baseline")
			head := gitIn(t, repo, "rev-parse", "HEAD")
			d := redesignHarnessIn("e1", LoopDesign, repo)
			h := newHarness(t, d, skillsRootFor(t), realGitWorld{w: redesignWorld(), git: git.Runtime(git.Config{})})
			run := h.run(d, map[string]string{
				measurementExecutableParam: "/super", "slug": "demo", "records": "/records",
				NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "",
			})
			draft := AmendDraft{Status: AmendWritten, LastGood: head[:39], Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}}
			first := refuseOpenAt(t, h, run, "Started", draft, "lastGood", "full commit SHA")
			draft.LastGood = strings.Repeat("0", len(head))
			refuseOpenAt(t, h, run, "Started", draft, "lastGood", "does not resolve to a commit", "HEAD")
			draft.LastGood = gitIn(t, repo, "commit-tree", "HEAD^{tree}", "-m", "unrelated")
			refuseOpenAt(t, h, run, "Started", draft, "lastGood", "not reachable", "HEAD")
			if format == "sha256" {
				draft.LastGood = head[:40]
				refuseOpenAt(t, h, run, "Started", draft, "lastGood", "full commit SHA")
			}
			done := func(in wf.Instruction, want wf.OutcomeClass) wf.SubmitResult {
				t.Helper()
				raw, err := json.Marshal(draft)
				if err != nil {
					t.Fatal(err)
				}
				result, err := h.e.Done(run, in.Name, wf.Submission{Output: raw})
				if err != nil || result.Class != want {
					t.Fatalf("Done %s: %+v, %v, want %s", in.Name, result, err, want)
				}
				return result
			}
			draft.LastGood = head[:39]
			bad := done(first, wf.Refused)
			if !strings.Contains(strings.Join(bad.Refusal, "\n"), "full commit SHA") {
				t.Fatalf("Done refusal lacks the SHA diagnostic: %+v", bad)
			}
			open := h.next(run)
			i := slices.IndexFunc(open, func(in wf.Instruction) bool {
				return in.Kind == wf.InstructionAgent && pathMatches(in.State, "Started")
			})
			if i < 0 || open[i].Name == first.Name {
				t.Fatalf("after refused Done, want a fresh Started attempt, got %+v", open)
			}
			draft.LastGood = head
			done(open[i], wf.Accepted)
		})
	}
}

func redesignWorld() *wftest.World {
	w := newGateWorld()
	created := false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Op == "create" {
			created = true
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if d.Adapter == "bd" && d.Op == "list" && strings.HasPrefix(fmt.Sprint(d.Args["label"]), "sp:redesign-") && !created {
			return json.RawMessage(`[]`), true
		}
		return redesignLedgerReads(d)
	})
	wftest.Set(w, bd.Show("e1"), bd.Issue{ID: "e1", Type: "epic"})
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "e1.3", Type: "epic", Parent: "e1"}, {ID: "old", Parent: "e1.2"}})
	wftest.Set(w, git.Head("/wt"), "head-after")
	wftest.Set(w, git.RevParse("/wt", amendLastGood), "head-before")
	wftest.Set(w, git.RevParse("/wt", amendSecondLastGood), "head-before-2")
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "b0", Title: "t0", Parent: "e1"}, {ID: "b1", Title: "t1", Parent: "e1"}})
	return w
}

// redesignLedgerReads answers the site-2 reads: no ledger yet, a spec, an
// committed spec diff and HEAD.
func redesignLedgerReads(d wf.ObservationDesc) (json.RawMessage, bool) {
	switch d.Adapter + "." + d.Op {
	case "git.rev_parse":
		if d.Args["ref"] == "HEAD" {
			return json.RawMessage(`"head-after"`), true
		}
	case "shell.run":
		argv, _ := json.Marshal(d.Args["argv"])
		switch {
		case strings.Contains(string(argv), `"findings"`), strings.Contains(string(argv), `"finding-decisions"`):
			out, _ := json.Marshal(shell.Result{})
			return out, true
		case strings.Contains(string(argv), `"amend-record-sum"`):
			out, _ := json.Marshal(shell.Result{Stdout: "0123abcd\n"}) // the record's checksum, unchanged
			return out, true
		case strings.Contains(string(argv), `"design-reports"`):
			out, _ := json.Marshal(shell.Result{Stdout: "1.md\n2.md\n3.md\n4.md\n"})
			return out, true
		case strings.Contains(string(argv), `"amend-diff"`):
			const before = "# Spec\n\n## Goal\n\nold goal\n"
			const after = "# Spec\n\n## Goal\n\ngoal\n"
			out, _ := json.Marshal(shell.Result{Stdout: amendDiffFixture(headH1, headH2, diffOf(before, after), after)})
			return out, true
		case strings.Contains(string(argv), `"spec"`):
			out, _ := json.Marshal(shell.Result{Stdout: "# Spec\n\n## Goal\n\ngoal\n"})
			return out, true
		}
	}
	return nil, false
}

func amendDraft(status StartStatus, lastGood string) wftest.Step {
	return wftest.SubmitAt("Started", AmendDraft{Status: status, LastGood: lastGood,
		Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}})
}

// planOut is amend-file-beads's successful output for plan.
func planOut(t *testing.T, plan BeadPlan) shell.Result {
	t.Helper()
	b, err := json.Marshal(plan)
	if err != nil {
		t.Fatal(err)
	}
	return shell.Result{Stdout: string(b) + "\n"}
}

// runRedesign runs the cycle; filed is what amend-file-beads returns at beads-filed.
func runRedesign(t *testing.T, w *wftest.World, filed shell.Result, steps ...wftest.Step) *wftest.Trace {
	return runRedesignWithOptions(t, w, filed, Options{}, steps...)
}

func runRedesignWithOptions(t *testing.T, w *wftest.World, filed shell.Result, options Options, steps ...wftest.Step) *wftest.Trace {
	return redesignSim(t, w, filed, options).Run(steps...)
}

func redesignSim(t *testing.T, w *wftest.World, filed shell.Result, options Options) *wftest.Sim {
	t.Helper()
	return redesignSimAt(t, w, filed, options, skillsRootFor(t))
}

func redesignSimAt(t *testing.T, w *wftest.World, filed shell.Result, options Options, root string, original ...string) *wftest.Sim {
	t.Helper()
	wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), filed)
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
	scoped := len(original) != 0
	if scoped {
		params["goal"] = original[0]
	}
	return wftest.New(redesignHarnessIn("e1", LoopDesign, "/wt", scoped), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithOptions(options), wftest.WithWorld(w), wftest.WithTB(t))
}

func TestRedesignExits(t *testing.T) {
	t.Parallel()
	one := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d1", BlockedBy: []string{"t0"}}}}
	tests := []struct {
		name     string
		world    func() *wftest.World
		filed    BeadPlan
		steps    []wftest.Step
		terminal string
		visits   map[string]int
	}{
		{"applied after the roast converges", redesignWorld, one, []wftest.Step{
			amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md")},
			"RedesignApplied", map[string]int{"Started": 1, "AmendChecked": 1, "SpecsCommitted": 1, "BeadsFiled": 1, "AmendRoast": 1}},
		{"applied with no work items skips filing", redesignWorld, BeadPlan{}, []wftest.Step{
			amendDraft(AmendWritten, amendLastGood), roastRound(Capped, 2, "r.md")},
			"RedesignApplied", map[string]int{"BeadsFiled": 1, "AmendRoast": 1}},
		{"aborted when amend-check rejects twice", func() *wftest.World {
			w := redesignWorld()
			wftest.Exit(w, int(AmendRejected), "bash", "-c", amendCheckSpecsScript)
			return w
		}, BeadPlan{}, []wftest.Step{amendDraft(AmendWritten, amendLastGood), amendDraft(AmendWritten, amendLastGood)},
			"RedesignAborted", map[string]int{"Started": 2, "AmendChecked": 2, "SpecsCommitted": 0}},
		{"aborted when no lastGood was recorded", redesignWorld, BeadPlan{}, exhaust(2, amendDraft(AmendWritten, "")),
			"RedesignAborted", map[string]int{"Started": 1, "AmendChecked": 0}},
		{"thrash when the spec is past lastGood", redesignWorld, BeadPlan{}, []wftest.Step{amendDraft(LastGoodBreach, amendLastGood)},
			"RedesignThrash", map[string]int{"Started": 1, "AmendChecked": 0}},
		{"unfiled when git is unreachable after the specs commit", func() *wftest.World {
			w := redesignWorld()
			wftest.Unavailable(w, git.Head("/wt"))
			return w
		}, BeadPlan{}, []wftest.Step{amendDraft(AmendWritten, amendLastGood), wftest.Resume()},
			"RedesignUnfiled", map[string]int{"SpecsCommitted": 1, "BeadsFiled": 0}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := tc.world()
			tr := runRedesign(t, w, planOut(t, tc.filed), tc.steps...)
			if got := tr.Terminal(); got != tc.terminal {
				t.Fatalf("terminal %q, want %s; route %v", got, tc.terminal, tr.Route())
			}
			for state, want := range tc.visits {
				n := 0
				for _, s := range tr.Route() {
					if s == "redesign-cycle/"+state {
						n++
					}
				}
				if n != want {
					t.Errorf("%s entered %d times, want %d; route %v", state, n, want, tr.Route())
				}
			}
		})
	}
}

func TestRedesignFilesBeadsAndCommitsSpecs(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1"}}}), amendDraft(AmendWritten, amendLastGood),
		roastRound(Converged, 0, "r.md"))
	if got := tr.Terminal(); got != "RedesignApplied" {
		t.Fatalf("terminal %q; route %v", got, tr.Route())
	}
	var ops []string
	for _, e := range wftest.Applied(w) {
		ops = append(ops, e.Adapter+"."+e.Op)
		if e.Op == "create" {
			b, _ := json.Marshal(e.Args["issue"])
			for _, want := range []string{`"Parent":"e1"`, `"RootLabel":"sp:e1"`, `sp:redesign-design-1`} {
				if !strings.Contains(string(b), want) {
					t.Errorf("filed bead %s lacks %s", b, want)
				}
			}
		}
	}
	if !slices.Equal(ops[:1], []string{"shell.run"}) || !slices.Contains(ops, "git.commit") || !slices.Contains(ops, "bd.create") {
		t.Errorf("effects %v, want amend-check, then the specs commit, then the bead", ops)
	}
	if slices.Index(ops, "git.commit") > slices.Index(ops, "bd.create") {
		t.Errorf("effects %v: the beads are filed before the specs commit", ops)
	}
}

var unboundPlaceholder = regexp.MustCompile(`\{[A-Za-z][A-Za-z.]*\}`)

// Two items, one blocked by the other: each is filed concretely, then the
// dependency is added between the real ids with the reason line.
func TestRedesignFilesConcreteBeadsAndDeps(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{
		{Title: "t0", Description: "d0"}, {Title: "t1", Description: "d1", BlockedBy: []string{"t0"}}}}),
		amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	if got := tr.Terminal(); got != "RedesignApplied" {
		t.Fatalf("terminal %q, want RedesignApplied; route %v", got, tr.Route())
	}
	var titles []string
	var dep map[string]any
	deps := 0
	for _, e := range wftest.Applied(w) {
		switch e.Op {
		case "create":
			b, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(b, &is)
			titles = append(titles, is.Title+"|"+is.Description+"|"+is.Parent+"|"+strings.Join(is.Labels, ","))
		case "dep_add":
			dep = e.Args
			deps++
		}
	}
	want := []string{"t0|d0|e1|sp:redesign-design-1", "t1|d1|e1|sp:redesign-design-1"}
	if !slices.Equal(titles, want) {
		t.Errorf("filed beads %v, want %v", titles, want)
	}
	if deps != 1 || dep["dependent"] != "b1" || dep["blocker"] != "b0" || dep["reason"] != "blocked-by b0: consumes t0" {
		t.Errorf("dep_add (%d) %v, want b1 blocked by b0 with the reason line", deps, dep)
	}
	for _, e := range wftest.Applied(w) {
		if b, _ := json.Marshal(e.Args); unboundPlaceholder.MatchString(string(b)) {
			t.Errorf("applied %s.%s carries an unbound placeholder: %s", e.Adapter, e.Op, b)
		}
	}
}

// A blocked-by title with no filed bead cannot be wired: the cycle stops
// forward as unfiled.
func TestRedesignUnknownBlockerStopsUnfiled(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1", BlockedBy: []string{"ghost"}}}}),
		amendDraft(AmendWritten, amendLastGood), wftest.Resume(), wftest.Resume())
	if got := tr.Terminal(); got != "RedesignUnfiled" {
		t.Fatalf("terminal %q, want RedesignUnfiled; route %v", got, tr.Route())
	}
}

// amend-file-beads failing (bad input, no jq) is retried, then the cycle stops
// forward as unfiled: past the specs commit nothing aborts.
func TestRedesignFilingFailureStopsUnfiled(t *testing.T) {
	t.Parallel()
	for _, exit := range []int{int(AmendFileBeadsBadInput), int(AmendFileBeadsNoJQ)} {
		w := redesignWorld()
		tr := runRedesign(t, w, shell.Result{Exit: exit, Stderr: "amend-file-beads: boom\n"},
			amendDraft(AmendWritten, amendLastGood), wftest.Resume(), wftest.Resume(), wftest.Resume())
		if got := tr.Terminal(); got != "RedesignUnfiled" {
			t.Errorf("exit %d: terminal %q, want RedesignUnfiled; route %v", exit, got, tr.Route())
		}
		for _, e := range wftest.Applied(w) {
			if e.Op == "create" {
				t.Errorf("exit %d: bead filed despite a failed parse", exit)
			}
		}
	}
}

func TestNoStubYieldInRedesign(t *testing.T) {
	t.Parallel()
	if stubs := stubScan(t, "redesign.go"); len(stubs) != 0 {
		t.Errorf("stub yields or always-nil checks in redesign.go: %v", stubs)
	}
}

// amendCheckRule scopes a scripted exit to the amend-check wrapper alone, so the
// restore effects on the same edges exit 0 as they do for real.
func amendCheckRule(w *wftest.World, code int) {
	wftest.Exit(w, code, "bash", "-c", amendCheckSpecsScript)
}

// appliedShell is the argv of every applied shell.run effect, with its key.
// The site-2 ledger files (the work items, the ledger) are left out: these
// tests follow the amend's own commands.
func appliedShell(w *wftest.World) (argvs [][]string, keys []string) {
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "shell" || e.Op != "run" {
			continue
		}
		if a := argvOf(e); len(a) > 3 && a[3] == "coverage-file" {
			continue
		}
		argvs = append(argvs, argvOf(e))
		keys = append(keys, e.KeyID())
	}
	return argvs, keys
}

// argvOf is the argv of a shell effect, whichever slice type the harness kept.
func argvOf(e wf.ExternalEffect) []string {
	b, _ := json.Marshal(e.Args["argv"])
	var argv []string
	_ = json.Unmarshal(b, &argv)
	return argv
}

// dispatchedPrompts are the prompts handed to the Started agent, in order.
func dispatchedPrompts(tr *wftest.Trace) []string {
	var out []string
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalInstructionIssued || j.State != "Started" {
			continue
		}
		var d struct{ Prompt string }
		if json.Unmarshal(j.Data, &d) == nil {
			out = append(out, d.Prompt)
		}
	}
	return out
}

const (
	demoPathspec = "docs/superpowers/specs/demo/*-design.md"
	demoRejects  = "/records/amend-design-1-rejects.txt"
)

// amend-check is not given the root spec alone: the call carries the run dir's
// spec glob, which the wrapper expands to the root and every nested spec.
func TestRedesignAmendCheckCoversNestedSpecs(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	argvs, _ := appliedShell(w)
	if len(argvs) == 0 || argvs[0][2] != amendCheckSpecsScript {
		t.Fatalf("first shell effect %v, want the amend-check spec wrapper", argvs)
	}
	got := argvs[0][4:]
	for _, want := range []string{demoPathspec, "docs/superpowers/specs/demo/demo-design.md", demoRejects} {
		if !slices.Contains(got, want) {
			t.Errorf("amend-check call %v lacks %q", got, want)
		}
	}
	if slices.Contains(got, "--specs") {
		t.Errorf("amend-check call %v names --specs itself: the wrapper owns the spec list", got)
	}
}

// The specs commit stages the same set, root and nested alike.
func TestRedesignCommitsNestedSpecs(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	n := 0
	for _, e := range wftest.Applied(w) {
		if e.Op != "commit" {
			continue
		}
		n++
		if b, _ := json.Marshal(e.Args["globs"]); string(b) != `["`+demoPathspec+`"]` {
			t.Errorf("specs commit paths %s, want [%q]", b, demoPathspec)
		}
	}
	if n != 1 {
		t.Errorf("%d commit effects, want 1", n)
	}
}

// A first rejection restores the spec set before the re-dispatch, and the
// re-dispatch's REJECTS names the file holding the failed run's reject: lines.
func TestRedesignRejectRestoresAndPassesRejects(t *testing.T) {
	t.Parallel()
	w2 := redesignWorld() // reject once, then ok
	wftest.ExitOnce(w2, int(AmendRejected), "bash", "-c", amendCheckSpecsScript)
	tr := runRedesign(t, w2, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood), amendDraft(AmendWritten, amendLastGood),
		roastRound(Converged, 0, "r.md"))
	if got := tr.Terminal(); got != "RedesignApplied" {
		t.Fatalf("terminal %q; route %v", got, tr.Route())
	}
	argvs, keys := appliedShell(w2)
	if len(argvs) < 3 || argvs[0][2] != amendCheckSpecsScript || argvs[2][2] != amendCheckSpecsScript {
		t.Fatalf("shell effects %v, want check, restore, check", argvs)
	}
	if keys[1] != "redesign/design/1/restore/reject" || !slices.Contains(argvs[1], demoPathspec) || !strings.Contains(argvs[1][2], "git checkout") {
		t.Errorf("effect after the rejection is %v (key %q), want the spec-set restore", argvs[1], keys[1])
	}
	prompts := dispatchedPrompts(tr)
	if len(prompts) != 2 {
		t.Fatalf("%d Started dispatches, want 2", len(prompts))
	}
	for i, p := range prompts {
		_, rest, ok := strings.Cut(p, "### REJECTS\n\n")
		if !ok || !strings.Contains(rest, demoRejects) || !strings.Contains(rest, "none when that file is absent or empty") {
			t.Errorf("dispatch %d REJECTS section does not point at %s with the none-when-absent rule:\n%s", i+1, demoRejects, p)
		}
	}
}

// Every abort edge restores the spec set: a second rejection, a bad call that
// stays bad, and an amend that was never produced.
func TestRedesignAbortsRestore(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		code  int
		steps []wftest.Step
		key   string
	}{
		{"rejected twice", int(AmendRejected), []wftest.Step{amendDraft(AmendWritten, amendLastGood), amendDraft(AmendWritten, amendLastGood)},
			"redesign/design/1/restore/rejected-twice"},
		{"bad call twice", int(AmendBadInput), []wftest.Step{amendDraft(AmendWritten, amendLastGood)}, "redesign/design/1/restore/bad-call"},
		{"no amend", int(AmendOK), exhaust(2, amendDraft(AmendWritten, "")), "redesign/design/1/restore/no-amend"},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			w := redesignWorld()
			amendCheckRule(w, tc.code)
			tr := runRedesign(t, w, planOut(t, BeadPlan{}), tc.steps...)
			if got := tr.Terminal(); got != "RedesignAborted" {
				t.Fatalf("terminal %q, want RedesignAborted; route %v", got, tr.Route())
			}
			_, keys := appliedShell(w)
			if !slices.Contains(keys, tc.key) {
				t.Errorf("shell effect keys %v lack the restore %q", keys, tc.key)
			}
		})
	}
}

// cleanEnv is the environment of the shell tests: no inherited git or beads
// location, a throwaway HOME, pinned git config and identity (evalenv.Build).
func cleanEnv(t *testing.T) []string {
	t.Helper()
	return evalenv.Build(os.Environ(), t.TempDir())
}

func shellIn(t *testing.T, dir string, argv ...string) (string, int) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir, cmd.Env = dir, cleanEnv(t)
	out, err := cmd.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return string(out), ee.ExitCode()
	}
	if err != nil {
		t.Fatalf("%v: %v", argv, err)
	}
	return string(out), 0
}

func writeFile(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

// The wrapper expands the glob against a real directory: root first, then each
// nested spec, never a roast report or other file; the reject: lines of the
// latest run are kept and an ok run empties them; no root is bad input.
func TestAmendCheckSpecsScript(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := "docs/superpowers/specs/demo/"
	for _, f := range []string{"demo-design.md", "demo--a-design.md", "demo--b-design.md", "demo-roast-design-1.md", "demo-roast-pr-1-step-back.md"} {
		writeFile(t, filepath.Join(dir, run, f), "x\n")
	}
	check := filepath.Join(dir, "fake-check")
	writeFile(t, check, "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > args.txt\nif [ -f mutate ]; then printf '{\"requirements\":[]}\\n' > amend.md; fi\ncat verdict.txt\nexit \"$(cat code.txt)\"\n")
	writeFile(t, filepath.Join(dir, "amend.md"), `{"v":1,"unchanged":["`+strings.Repeat("a", wf.OutputTail)+`"],"requirements":[{"id":"B1","status":"unmet","reason":"validated coverage"}]}`)
	call := func() (string, int) {
		return shellIn(t, dir, "bash", "-c", amendCheckSpecsScript, "w", check, run+"*-design.md", run+"demo-design.md", run+"rejects.txt", "amend.md", "--loop", "design")
	}

	writeFile(t, filepath.Join(dir, "verdict.txt"), "reject: owners: a\nreject: work: b\n")
	writeFile(t, filepath.Join(dir, "code.txt"), "3")
	out, code := call()
	if code != 3 || out != "reject: owners: a\nreject: work: b\n" {
		t.Errorf("rejected run: exit %d stdout %q, want 3 and the check's own output", code, out)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args.txt"))
	want := "--loop\ndesign\n--specs\n" + run + "demo-design.md\n" + run + "demo--a-design.md\n" + run + "demo--b-design.md\n"
	flags := strings.SplitN(string(args), "\n", 3)
	if len(flags) != 3 || flags[0] != "--amend" || flags[1] == "amend.md" || flags[2] != want {
		t.Errorf("amend-check argv %q, want %q", args, want)
	}
	if rej, _ := os.ReadFile(filepath.Join(dir, run, "rejects.txt")); string(rej) != "reject: owners: a\nreject: work: b\n" {
		t.Errorf("rejects file %q, want the two reject: lines", rej)
	}

	writeFile(t, filepath.Join(dir, "verdict.txt"), "ok\n")
	writeFile(t, filepath.Join(dir, "code.txt"), "0")
	writeFile(t, filepath.Join(dir, "mutate"), "")
	if out, code := call(); code != 0 || out != "ok\nvalidated-amend:\n"+`[{"id":"B1","status":"unmet","reason":"validated coverage"}]`+"\n" {
		t.Errorf("ok run exit %d output %q, want the exact validated snapshot", code, out)
	}
	if rej, _ := os.ReadFile(filepath.Join(dir, run, "rejects.txt")); len(rej) != 0 {
		t.Errorf("rejects file %q after an ok run, want empty", rej)
	}

	if err := os.Remove(filepath.Join(dir, run, "demo-design.md")); err != nil {
		t.Fatal(err)
	}
	if _, code := call(); code != 2 {
		t.Errorf("run with no root spec exits %d, want 2 (bad input)", code)
	}
}

// The restore effect, run for real: edited root and nested specs return to
// HEAD, a nested spec the amend created is removed, and files outside the spec
// set (the rejects file, a roast report) are left alone.
func TestRestoreSpecsRestoresTheWholeSet(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	run := filepath.Join(dir, "docs/superpowers/specs/demo")
	writeFile(t, filepath.Join(run, "demo-design.md"), "root\n")
	writeFile(t, filepath.Join(run, "demo--a-design.md"), "nested\n")
	writeFile(t, filepath.Join(run, "demo-roast-design-1.md"), "report\n")
	for _, argv := range [][]string{{"git", "init", "-q"}, {"git", "add", "."}, {"git", "commit", "-q", "-m", "init"}} {
		shellIn(t, dir, argv...)
	}
	writeFile(t, filepath.Join(run, "demo-design.md"), "root edited\n")
	writeFile(t, filepath.Join(run, "demo--a-design.md"), "nested edited\n")
	writeFile(t, filepath.Join(run, "demo--new-design.md"), "created by the amend\n")
	writeFile(t, filepath.Join(run, "amend-design-1-rejects.txt"), "reject: x\n")
	writeFile(t, filepath.Join(run, "demo-roast-design-1.md"), "report edited\n")

	argv := argvOf(restoreSpecs("reject"))
	for i := range argv {
		argv[i] = strings.ReplaceAll(argv[i], "{slug}", "demo")
	}
	if _, code := shellIn(t, dir, argv...); code != 0 {
		t.Fatalf("restore exited %d", code)
	}
	for f, want := range map[string]string{"demo-design.md": "root\n", "demo--a-design.md": "nested\n",
		"demo-roast-design-1.md": "report edited\n", "amend-design-1-rejects.txt": "reject: x\n"} {
		if b, _ := os.ReadFile(filepath.Join(run, f)); string(b) != want {
			t.Errorf("%s = %q after the restore, want %q", f, b, want)
		}
	}
	if _, err := os.Stat(filepath.Join(run, "demo--new-design.md")); err == nil {
		t.Errorf("the nested spec the amend created survived the restore")
	}
}

// These assertions fail if filing drops the subepic, reopens too late, resolves
// supersedes by a title from another subtree, or adds design edges in code mode.
func TestRedesignAmendEffects(t *testing.T) {
	t.Parallel()
	for _, loop := range []LoopKind{LoopDesign, LoopCode} {
		t.Run(string(loop), func(t *testing.T) {
			w := redesignWorld()
			label := "sp:redesign-" + string(loop) + "-1"
			wftest.Set(w, bd.ListByLabel(label), []bd.Issue{{ID: "wrong", Title: "Replace", Parent: "other"}, {ID: "new", Title: "Replace", Parent: "e1.2"}})
			wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "sweep", Title: "Integration sweep: goal", Parent: "e1"}, {ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "old", Parent: "e1.2"}})
			root := skillsRootFor(t)
			raw := `{"items":[{"title":"Replace","description":"owns cache","parent":"e1.2"}],"supersedes":[{"old":"old","replacement":"Replace"}]}`
			wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-"+string(loop)+"-1.json").In("/wt")), shell.Result{Stdout: raw})
			tr := wftest.New(redesignHarness(loop), wftest.WithAssets(root), wftest.WithParams(map[string]string{"slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}), wftest.WithWorld(w), wftest.WithTB(t)).Run(amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
			if tr.Terminal() != "RedesignApplied" {
				t.Fatalf("terminal %s: %v", tr.Terminal(), tr.Route())
			}
			var created bool
			var reopen, supersedes, sweep int
			for _, e := range wftest.Applied(w) {
				switch e.Op {
				case "update_status":
					if e.Args["id"] == "e1" && e.Args["status"] == string(bd.Open) {
						reopen++
					}
				case "create":
					if reopen != 1 {
						t.Errorf("create before epic reopen")
					}
					b, _ := json.Marshal(e.Args["issue"])
					var is bd.Issue
					_ = json.Unmarshal(b, &is)
					if is.Parent != "e1.2" || is.RootLabel != "sp:e1" || !is.NoInheritLabels {
						t.Errorf("wrong create ownership: %+v", is)
					}
					if !strings.Contains(e.KeyID(), "e1.2") {
						t.Errorf("create key lacks selected parent: %s", e.KeyID())
					}
					created = true
				case "supersede":
					supersedes++
					if e.Args["old"] != "old" || e.Args["new"] != "new" {
						t.Errorf("wrong supersede: %v", e.Args)
					}
				case "dep_add":
					if e.Args["dependent"] == "sweep" {
						sweep++
						if e.Args["blocker"] != "new" || e.Args["reason"] != "blocked-by new: consumes all leaves (integration sweep)" {
							t.Errorf("wrong sweep edge: %v", e.Args)
						}
					}
				}
			}
			if !created || reopen != 1 {
				t.Errorf("missing filing/reopen: created=%v reopen=%d", created, reopen)
			}
			want := 0
			if loop == LoopDesign {
				want = 1
			}
			if supersedes != want || sweep != want {
				t.Errorf("%s: supersedes=%d sweep=%d want %d each", loop, supersedes, sweep, want)
			}
		})
	}
}

func TestWireDepsRejectsMissingWorkItem(t *testing.T) {
	t.Parallel()
	if _, err := wireDeps(BeadPlan{Items: []WorkItem{{Title: "missing"}}}, nil, RedesignInput{EpicID: "e1", Loop: LoopDesign, Cycle: 1}); err == nil {
		t.Fatal("accepted unresolved work item with no dependencies")
	}
}

// Render the actual producer's work template, then cross both mandatory script
// boundaries before the state machine files anything. Losing a metadata slot in
// the prompt must lose the corresponding observable create/dependency effect.
func producerAmendPlan(t *testing.T) BeadPlan {
	t.Helper()
	b, ok := Build()
	if !ok {
		t.Fatal("producer regression needs the build checkout")
	}
	root := b.SkillsDir
	prompt, err := os.ReadFile(filepath.Join(root, "super-design/amend-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	// The prompt's output example is the record's shape (sw-xjwn): it must
	// parse as JSON, and its work item names every field the run reads.
	_, after, ok := strings.Cut(string(prompt), "## Output (write exactly this JSON to [AMEND_RECORD_PATH])")
	start, end := strings.Index(after, "\n    {\n"), strings.Index(after, "\n    }\n")
	if !ok || start < 0 || end < start {
		t.Fatal("producer has no JSON record example")
	}
	var example struct {
		Work []map[string]any `json:"work"`
	}
	if err := json.Unmarshal([]byte(after[start:end+6]), &example); err != nil || len(example.Work) == 0 {
		t.Fatalf("the prompt's record example is not JSON with a work item: %v", err)
	}
	for _, field := range []string{"id", "title", "description", "files", "parent", "blockedBy", "covers"} {
		if _, ok := example.Work[0][field]; !ok {
			t.Fatalf("the prompt's work example has no %q", field)
		}
	}
	work := func(id, title, parent string, blockers []string, key string) map[string]any {
		return map[string]any{"id": id, "title": title, "description": "Own cache; consume API", "files": []string{"cache.go"},
			"parent": parent, "blockedBy": blockers, "covers": []string{key}}
	}
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.md")
	open := filepath.Join(dir, "open.tsv")
	writeFile(t, spec, "# Spec\n\n## Goal\n\nPreserve user lookup.\n\n## Unchanged behavior\n\n- Lookup results stay the same.\n")
	writeFile(t, open, amendOpenHeader+"F1\t[HIGH] cache.go:10\nF2\t[HIGH] api.go:20\n")
	for _, argv := range [][]string{{"git", "init", "-q"}, {"git", "add", "."}, {"git", "commit", "-q", "-m", "baseline"}} {
		if out, code := shellIn(t, dir, argv...); code != 0 {
			t.Fatalf("%v: exit %d: %s", argv, code, out)
		}
	}
	raw, _ := json.Marshal(map[string]any{"v": 1,
		"owners":     []map[string]string{{"id": "F1", "kind": "local"}, {"id": "F2", "kind": "local"}},
		"amended":    []any{},
		"work":       []map[string]any{work("W1", "Replace", "e1.2", []string{"W2"}, "F1"), work("W2", "Prepare API", "e1.3", []string{}, "F2")},
		"supersedes": []map[string]string{{"old": "old", "by": "W1"}}, "unchanged": []string{"Lookup results stay the same."}})
	record := string(raw)
	amend := filepath.Join(dir, "amend-design-1.json")
	writeFile(t, amend, record)
	if out, code := shellIn(t, dir, "bash", filepath.Join(root, "super-design/scripts/amend-check"), "--loop", "design", "--amend", amend, "--open", open, "--specs", spec); code != 0 || strings.TrimSpace(out) != "ok" {
		t.Fatalf("producer record rejected: exit %d: %s\n%s", code, out, record)
	}
	out, code := shellIn(t, dir, "bash", filepath.Join(root, "super-design/scripts/amend-file-beads"), "--amend", amend)
	if code != 0 {
		t.Fatalf("parse producer record: exit %d: %s", code, out)
	}
	var plan BeadPlan
	if err := json.Unmarshal([]byte(out), &plan); err != nil {
		t.Fatal(err)
	}
	return plan
}

// Exercise the client-produced effects through the actual bd runtime. The CLI
// fixture records argv and persists just the tracker evidence Check consumes.
func TestRedesignAmendEffectsAdapterCallsAndReplay(t *testing.T) {
	t.Parallel()
	needJQ(t)
	dir := t.TempDir()
	bin := filepath.Join(dir, "bd")
	script := `#!/usr/bin/env bash
set -eu
cd "$(dirname "$0")"
jq -nc --args '$ARGS.positional' -- "$@" >> calls.jsonl
case $1 in
 create)
 shift
 title=''
 case ${1:-} in --title=*) title=${1#--title=}; shift ;; *) title=$1; shift ;; esac
 id=new; [ "$title" != "Prepare API" ] || id=api
 parent=''; labels=''; description=''
 while [ $# -gt 0 ]; do
 case $1 in
 --parent) parent=$2; shift ;;
 --labels) labels=$2; shift ;;
 --description) description=$2; shift ;;
 esac
 shift
 done
 jq -nc --arg id "$id" --arg title "$title" --arg parent "$parent" --arg labels "$labels" --arg description "$description" '{id:$id,title:$title,parent:$parent,description:$description,labels:($labels|split(",")),status:"open"}' > "$id.json"
 cat "$id.json" ;;
 list) jq -s '.' new.json api.json ;;
 show)
 # The id is the last operand (after --, or the second word).
 case ${!#} in
 new|api) jq -s '.' "${!#}.json" ;;
 e1) printf '[{"id":"e1","status":"closed"}]' ;;
 sweep) printf '[{"id":"sweep","description":"Keep this body","dependencies":[]}]' ;;
 old)
 if [ -f superseded ]; then printf '[{"id":"old","status":"closed","dependencies":[{"id":"new","dependency_type":"supersedes"}]}]'
 else printf '[{"id":"old","status":"open","dependencies":[]}]'
 fi ;;
 esac ;;
 supersede) [ "${!#}" = old ] && [[ " $* " == *" --with new "* ]]; touch superseded ;;
 dep) if [ "$2" = list ]; then printf '[]'; else printf '{}'; fi ;;
 update) printf '{}' ;;
 *) exit 7 ;;
esac
`
	if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
		t.Fatal(err)
	}
	w := redesignWorld()
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "new", Title: "Replace", Parent: "e1.2"}, {ID: "api", Title: "Prepare API", Parent: "e1.3"}})
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "sweep", Title: "Integration sweep: goal", Parent: "e1"}, {ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "e1.3", Type: "epic", Parent: "e1"}, {ID: "old", Parent: "e1.2"}})
	plan := producerAmendPlan(t)
	if len(plan.Items) != 2 || plan.Items[0].Parent != "e1.2" || plan.Items[1].Parent != "e1.3" || !slices.Equal(plan.Items[0].BlockedBy, []string{"Prepare API"}) || len(plan.Items[1].BlockedBy) != 0 {
		t.Fatalf("producer contract lost ownership or prerequisites: %+v", plan.Items)
	}
	tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("route %v", tr.Route())
	}
	rt := bd.Runtime(bd.Config{Bin: bin})
	var create wf.ExternalEffect
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "bd" {
			continue
		}
		if _, err := rt.Apply(dir, e); err != nil {
			t.Fatalf("%s: %v", e.Op, err)
		}
		if e.Op == "create" {
			create = e
		}
	}
	// A replay checks the keyed create and exact supersede target against tracker
	// evidence, so it must not call either mutating CLI operation a second time.
	for _, e := range []wf.ExternalEffect{create, bd.Supersede(wf.KeyOf("replay"), "old", "new")} {
		done, err := rt.Check(dir, e)
		if err != nil || done != wf.EffectDone {
			t.Fatalf("%s replay: done=%v err=%v", e.Op, done, err)
		}
	}
	raw, err := os.ReadFile(filepath.Join(dir, "calls.jsonl"))
	if err != nil {
		t.Fatal(err)
	}
	var creates, supersedes int
	var reopened, wired, described, prerequisite bool
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var args []string
		if err := json.Unmarshal([]byte(line), &args); err != nil {
			t.Fatal(err)
		}
		switch args[0] {
		case "create":
			creates++
			joined := strings.Join(args, " ")
			parent := "e1.2"
			if slices.Contains(args, "--title=Prepare API") {
				parent = "e1.3"
			}
			if !strings.Contains(joined, "--parent "+parent) || !slices.Contains(args, "--no-inherit-labels") || !strings.Contains(joined, "sp:e1") {
				t.Errorf("create missing flag triple: %v", args)
			}
		case "supersede":
			supersedes++
			if !slices.Equal(args, []string{"supersede", "--with", "new", "--", "old"}) {
				t.Errorf("supersede argv: %v", args)
			}
		case "update":
			if slices.Equal(args, []string{"update", "--status", "open", "--json", "--", "e1"}) {
				reopened = true
			}
			if slices.Contains(args, "--description") && strings.Contains(strings.Join(args, " "), "Keep this body\nblocked-by new: consumes all leaves (integration sweep)") {
				described = true
			}
		case "dep":
			if slices.Equal(args, []string{"dep", "add", "--", "new", "api"}) {
				prerequisite = true
			}
			if slices.Equal(args, []string{"dep", "add", "--", "sweep", "new"}) {
				wired = true
			}
		}
	}
	if creates != 2 || supersedes != 1 || !reopened || !wired || !described || !prerequisite {
		t.Errorf("create=%d supersede=%d reopen=%v wire=%v description=%v prerequisite=%v\n%s", creates, supersedes, reopened, wired, described, prerequisite, raw)
	}
}

func TestRedesignRejectsUnresolvedSupersedes(t *testing.T) {
	t.Parallel()
	for _, raw := range []string{
		`{"items":[{"title":"Replace"}],"supersedes":[{"old":"old","replacement":"missing"}]}`,
		`{"items":[{"title":"Replace"}],"supersedes":[{"old":"new","replacement":"Replace"}]}`,
	} {
		var plan BeadPlan
		if err := json.Unmarshal([]byte(raw), &plan); err != nil {
			t.Fatal(err)
		}
		_, err := resolveBeadWiring(plan, []bd.Issue{{ID: "new", Title: "Replace", Parent: "e1"}}, []bd.Issue{{ID: "old", Parent: "e1"}, {ID: "new", Parent: "e1"}}, RedesignInput{Loop: LoopDesign, EpicID: "e1"})
		if err == nil {
			t.Errorf("accepted invalid mapping: %s", raw)
		}
	}
}

func TestRedesignReplayAdoptsParentQualifiedCycleTitle(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	gateOnRead(w, redesignLedgerReads)
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "already-filed", Title: "Replace", Parent: "e1.2"}, {ID: "other", Title: "Replace", Parent: "other"}})
	var plan BeadPlan
	if err := json.Unmarshal([]byte(`{"items":[{"title":"Replace","parent":"e1.2"}],"supersedes":[{"old":"old","replacement":"Replace"}]}`), &plan); err != nil {
		t.Fatal(err)
	}
	tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("route %v", tr.Route())
	}
	supersedes := 0
	for _, e := range wftest.Applied(w) {
		if e.Op == "create" {
			t.Errorf("replay duplicated already-filed title under selected parent: %v", e.Args)
		}
		if e.Op == "supersede" {
			supersedes++
			if e.Args["new"] != "already-filed" {
				t.Errorf("replay superseded wrong ID: %v", e.Args)
			}
		}
	}
	if supersedes != 1 {
		t.Errorf("supersede count %d", supersedes)
	}
}

// Trusting an amendment ID or its root label must not authorize tracker writes.
// An unresolvable identity is a deterministic data fault: it holds for a
// person after one BeadsFiled attempt instead of being retried identically
// into RedesignUnfiled (spw-8qw); the person's stop still ends it unfiled.
func TestAmendRejectsForeignTrackerIdentities(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, parent, old string
		tree              []bd.Issue
		unavailable       bool
	}{
		{name: "foreign parent", parent: "foreign", tree: []bd.Issue{{ID: "foreign", Type: "epic", Parent: "other"}}},
		{name: "leaf parent outside the tree", parent: "leaf", tree: []bd.Issue{{ID: "leaf", Type: "task", Parent: "other"}}},
		{name: "missing parent", parent: "missing"},
		{name: "foreign old", old: "foreign", tree: []bd.Issue{{ID: "foreign", Type: "task", Parent: "other"}}},
		{name: "missing old", old: "missing"},
		{name: "misleading root label", parent: "foreign", tree: []bd.Issue{{ID: "foreign", Type: "epic", Parent: "other", Labels: []string{"sp:e1"}}}},
		{name: "cyclic parents", parent: "a", tree: []bd.Issue{{ID: "a", Type: "epic", Parent: "b"}, {ID: "b", Type: "epic", Parent: "a"}}},
		{name: "unreadable tree", unavailable: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := redesignWorld()
			wftest.Set(w, bd.Show("e1"), bd.Issue{ID: "e1", Type: "epic"})
			wftest.Set(w, bd.ListByLabel("sp:e1"), tc.tree)
			if tc.unavailable {
				wftest.Unavailable(w, bd.ListByLabel("sp:e1"))
			}
			plan := BeadPlan{Items: []WorkItem{{Title: "t1", Parent: tc.parent}}}
			if tc.old != "" {
				plan.Supersedes = []beadReplacement{{Old: tc.old, Replacement: "t1"}}
			}
			steps := []wftest.Step{amendDraft(AmendWritten, amendLastGood), wftest.Resume(), wftest.Resume(), wftest.Resume()}
			if !tc.unavailable {
				// The designer's one repair changes nothing here: the identity
				// stays unresolvable and is given up, not held for a person.
				steps = []wftest.Step{amendDraft(AmendWritten, amendLastGood),
					wftest.SubmitAt("BeadsFiledRepair", identityRepairOut{Parents: []identityParent{}, DropSupersedes: []string{}, Summary: "could not find the bead"}), roastRound(Converged, 0, "r.md")}
			}
			tr := runRedesign(t, w, planOut(t, plan), steps...)
			for _, e := range wftest.Applied(w) {
				b, _ := json.Marshal(e.Args)
				if e.Adapter == "bd" && (tc.unavailable || e.Op == "supersede" || strings.Contains(string(b), tc.name) ||
					tc.parent != "" && strings.Contains(string(b), `"Parent":"`+tc.parent+`"`)) {
					t.Errorf("invalid identity escaped as %s: %v", e.Op, e.Args)
				}
			}
			if tc.unavailable {
				return
			}
			if tr.Terminal() != "RedesignApplied" || countRoute(tr.Route(), "redesign-cycle/BeadsFiledHold") != 0 {
				t.Errorf("terminal %q, want RedesignApplied with no hold; route %v", tr.Terminal(), tr.Route())
			}
			if n := countRoute(tr.Route(), "redesign-cycle/BeadsFiled"); n != 2 {
				t.Errorf("BeadsFiled entered %d times, want 2 (before and after the one repair): the fault is deterministic; route %v", n, tr.Route())
			}
			entries := gateLedgerEntries(w)
			want := "filed under e1"
			if tc.old != "" {
				want = "supersedes " + tc.old + ": not a descendant of e1; line dropped"
			}
			if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] BeadsFiled could not act:") || !strings.Contains(entries[0], want) {
				t.Errorf("gate ledger %q, want one gap entry saying %q", entries, want)
			}
		})
	}
}

func countRoute(route []string, state string) int {
	n := 0
	for _, s := range route {
		if s == state {
			n++
		}
	}
	return n
}

// A leaf named as an amendment parent (FANOUT-2 B3, seq 2991) is repaired, not
// refused: the item is filed under the leaf's nearest epic and blocked by the
// leaf; the leaf keeps its type. Under a nested epic the item stays there, and
// the Integration sweep never gets a reverse edge.
func TestAmendLeafParentFilesUnderItsEpic(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, leaf, epic, blocker string
		tree                      []bd.Issue
	}{
		{name: "root leaf", leaf: "leaf", epic: "e1", blocker: "leaf",
			tree: []bd.Issue{{ID: "leaf", Type: "task", Title: "Seam contract: Palette", Parent: "e1"}}},
		{name: "nested leaf", leaf: "e1.2.1", epic: "e1.2", blocker: "e1.2.1",
			tree: []bd.Issue{{ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "e1.2.1", Type: "task", Parent: "e1.2"}}},
		{name: "leaf under a leaf", leaf: "e1.4.1", epic: "e1", blocker: "e1.4.1",
			tree: []bd.Issue{{ID: "e1.4", Type: "task", Parent: "e1"}, {ID: "e1.4.1", Type: "task", Parent: "e1.4"}}},
		{name: "integration sweep", leaf: "sweep", epic: "e1",
			tree: []bd.Issue{{ID: "sweep", Type: "task", Title: "Integration sweep: demo", Parent: "e1"}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := redesignWorld()
			wftest.Set(w, bd.ListByLabel("sp:e1"), tc.tree)
			wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "b1", Title: "t1", Parent: tc.epic}})
			tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1", Parent: tc.leaf}}}),
				amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
			if tr.Terminal() != "RedesignApplied" {
				t.Fatalf("terminal %q, want RedesignApplied; route %v", tr.Terminal(), tr.Route())
			}
			var parents, blockers []string
			for _, e := range wftest.Applied(w) {
				switch e.Op {
				case "create":
					b, _ := json.Marshal(e.Args["issue"])
					var is bd.Issue
					_ = json.Unmarshal(b, &is)
					parents = append(parents, is.Parent)
				case "dep_add":
					if e.Args["dependent"] == "b1" {
						blockers = append(blockers, fmt.Sprint(e.Args["blocker"]))
					}
				case "update_type", "update":
					if fmt.Sprint(e.Args["id"]) == tc.leaf {
						t.Errorf("leaf %s rewritten: %v", tc.leaf, e.Args)
					}
				}
			}
			if !slices.Equal(parents, []string{tc.epic}) {
				t.Errorf("filed under %v, want [%s]", parents, tc.epic)
			}
			want := []string{}
			if tc.blocker != "" {
				want = []string{tc.blocker}
			}
			if !slices.Equal(append([]string{}, blockers...), want) {
				t.Errorf("t1 blocked by %v, want %v", blockers, want)
			}
		})
	}
}

func TestAmendSupersededReplayPreservesTreeMembership(t *testing.T) {
	t.Parallel()
	for _, parent := range []string{"", "e1", "e1.2"} {
		t.Run("parent="+parent, func(t *testing.T) {
			w := redesignWorld()
			selected := parent
			if selected == "" {
				selected = "e1"
			}
			// The replay this models: the cycle's own supersede already ran, so
			// the tracker links old to its replacement. Without that link the
			// closed bead is someone else's closure and the mapping is dropped
			// (TestRedesignSupersedeReplayNeedsTheTrackerLink).
			gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if gateReadArgs(d) != nil {
					return gateRead(d,
						map[string]any{"id": "e1.2", "title": "sub", "status": "open", "issue_type": "epic", "parent": "e1"},
						map[string]any{"id": "old", "title": "old", "status": "closed", "issue_type": "task", "parent": "e1.2",
							"dependencies": []map[string]any{{"depends_on_id": "new", "type": "supersedes"}}},
						map[string]any{"id": "new", "title": "Replace", "status": "open", "issue_type": "task", "parent": selected},
						// a second child, so the subepic is not a single-child epic to the gate
						map[string]any{"id": "kept", "title": "kept", "status": "open", "issue_type": "task", "parent": "e1.2"},
						map[string]any{"id": "kept2", "title": "kept2", "status": "open", "issue_type": "task", "parent": "e1.2"})
				}
				return redesignLedgerReads(d)
			})
			wftest.Set(w, bd.Show("e1"), bd.Issue{ID: "e1", Type: "epic"})
			wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "old", Type: "task", Parent: "e1.2", Status: bd.Closed}})
			wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "new", Title: "Replace", Parent: selected}})
			plan := BeadPlan{Items: []WorkItem{{Title: "Replace", Parent: parent}}, Supersedes: []beadReplacement{{Old: "old", Replacement: "Replace"}}}
			tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
			if tr.Terminal() != "RedesignApplied" {
				t.Fatalf("route %v", tr.Route())
			}
			supersedes := 0
			for _, e := range wftest.Applied(w) {
				if e.Op == "create" {
					t.Errorf("replay duplicated existing work: %v", e.Args)
				}
				if e.Op == "supersede" {
					supersedes++
					if e.Args["old"] != "old" || e.Args["new"] != "new" {
						t.Errorf("wrong replay target: %v", e.Args)
					}
				}
			}
			if supersedes != 1 {
				t.Errorf("supersede count %d, want 1", supersedes)
			}
		})
	}
}

// The amend cycle's spec set is the whole specs directory of the run: the root
// spec, the local specs descent writes beside it and the nested specs the
// amend creates match amendSpecPathspec; a run record never does.
func TestAmendSpecPathspecMatchesTheSpecDir(t *testing.T) {
	t.Parallel()
	slug := func(p string) string { return strings.ReplaceAll(p, "{slug}", "demo") }
	pathspec := slug(amendSpecPathspec)
	root := slug(SpecPath)
	local := filepath.Join(filepath.Dir(root), "tc-9-design.md") // descent: specFor(id) beside the root spec
	for name, p := range map[string]string{"root": root, "local": local, "amended nested": filepath.Join(filepath.Dir(root), "demo--new-design.md")} {
		if ok, err := filepath.Match(pathspec, p); err != nil || !ok {
			t.Errorf("%s spec %q is outside the amend pathspec %q (%v)", name, p, pathspec, err)
		}
		if !strings.HasPrefix(p, "docs/superpowers/specs/demo/") {
			t.Errorf("%s spec %q is not under docs/superpowers/specs/demo/", name, p)
		}
	}
	for _, record := range []string{RunMDPath, RoastReportPath, ReportPath, AmendPath} {
		if ok, _ := filepath.Match(pathspec, slug(record)); ok {
			t.Errorf("run record %q matches the amend pathspec %q", record, pathspec)
		}
	}
	if got := inRecords(RunMDPath); got != wf.PathTemplate("{records}/run.md") {
		t.Errorf("inRecords(RunMDPath) = %q, want typed {records}/run.md", got)
	}
}

// designRoastInputs lists the RoastInput of every design-roast launch, in order.
func designRoastInputs(t *testing.T, tr *wftest.Trace) []RoastInput {
	t.Helper()
	var ins []RoastInput
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalChildSpawned || j.State != "DesignRoast" {
			continue
		}
		var spawn struct {
			Input RoastInput `json:"input"`
		}
		if err := tr.DecodeValue(j.Data, &spawn); err != nil {
			t.Fatalf("DesignRoast spawn record %s: %v", j.Data, err)
		}
		ins = append(ins, spawn.Input)
	}
	return ins
}

// An applied amendment settles the design ledger before the graph pass.
// An aborted attempt still takes the local fix path and carries its prior
// findings to the next full roast.
func TestDesignRoastAfterRedesignAttempt(t *testing.T) {
	t.Parallel()
	finding := roastFinding("Blocking", "spec.md:1")
	redesignStep := wftest.SubmitAt("Step1", StepBackResult{
		Decision: "redesign", Triggers: []StepBackTrigger{"recurrence"}, Summary: "s", Target: "the target design", Pattern: "p", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "c", To: "t", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "x"}})
	firstRound := wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: "/records/demo-roast-design-1.md"},
		Disposition: FindingDisposition{Confirmed: []ReportFinding{finding}}})
	for _, c := range []struct {
		name     string
		steps    []wftest.Step
		wantFull int
	}{
		{"applied", []wftest.Step{amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "/records/demo-roast-design-2.md")}, 1},
		{"aborted", append(exhaust(2, amendDraft(AmendWritten, "")), proposeStep(), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
			roastRound(Converged, 0, "/records/demo-roast-design-2.md")), 2},
	} {
		t.Run(c.name, func(t *testing.T) {
			root := skillsRootFor(t)
			w := designWorld(bd.Issue{ID: "l1"})
			wftest.Set(w, bd.Show("e1"), bd.Issue{ID: "e1", Type: "epic"})
			wftest.Set(w, git.Head("/wt"), "head-after")
			wftest.Set(w, git.RevParse("/wt", amendLastGood), "head-before")
			wftest.Set(w, git.RevParse("/wt", amendSecondLastGood), "head-before-2")
			wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), planOut(t, BeadPlan{}))
			wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{})
			steps := append(designThroughCoverage(), firstRound, redesignStep)
			steps = append(steps, c.steps...)
			steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}))
			params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"}
			tr := wftest.New(designHarness(""), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(root), wftest.WithParams(params),
				wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
			ins := designRoastInputs(t, tr)
			if len(ins) != c.wantFull {
				t.Fatalf("%d full design roasts launched, want %d; route %v", len(ins), c.wantFull, tr.Route())
			}
			if c.name == "applied" {
				assertRouteOrder(t, tr.Route(), "super-design/redesign-cycle/AmendRoast", "super-design/AmendRounds",
					"super-design/LedgerCheck", "super-design/GraphJudge")
			} else if got := ins[1].Disposition.Confirmed; len(got) != 1 || got[0].Claim != finding.Claim || got[0].Location != finding.Location {
				t.Errorf("roast after the aborted amendment carries %+v, want %+v", got, finding)
			}
		})
	}
}

// Item 85 through a deterministic writer: the redesign supersedes a bead and
// leaves a dependent blocked by it, not by its replacement. The gate after
// BeadsWire refuses the tree and hands it to its repair (D2); a repair that
// leaves it dangling is refused until its budget runs out. The cycle does not
// stop as unfiled (design owner's ruling on eval run r2-sol): the gate line
// is recorded as a gap in the design ledger and the cycle goes on to its
// roast and ends applied.
func TestRedesignDanglingDependencyIsRecordedAsAGapAfterTheGateRepair(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	created := false
	wftest.OnApply(w, func(e wf.ExternalEffect) { created = created || e.Op == "create" })
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) == nil {
			if d.Adapter == "bd" && d.Op == "list" && strings.HasPrefix(fmt.Sprint(d.Args["label"]), "sp:redesign-") && !created {
				return json.RawMessage(`[]`), true
			}
			return redesignLedgerReads(d)
		}
		return gateRead(d,
			dumpBead("e1.12", "old transport", func(b map[string]any) {
				b["status"] = "closed"
				b["dependencies"] = []any{map[string]any{"depends_on_id": "e1.20", "type": "supersedes"}}
			}),
			dumpBead("e1.20", "new transport"),
			dumpBead("e1.19", "client", blocks("e1.12")))
	})
	one := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d1", BlockedBy: []string{"t0"}}}}
	steps := append([]wftest.Step{amendDraft(AmendWritten, amendLastGood)},
		exhaust(2, wftest.SubmitAt("RedesignGateRepair", gateRepairOut{Summary: "nothing changed"}))...)
	steps = append(steps, roastRound(Converged, 0, "r.md"))
	tr := runRedesign(t, w, planOut(t, one), steps...)
	if got := tr.Terminal(); got != "RedesignApplied" {
		t.Fatalf("terminal %q, want RedesignApplied; route %v", got, tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "redesign-cycle/RedesignGated", "redesign-cycle/RedesignGateRepair", "redesign-cycle/RedesignGateSpent", "redesign-cycle/AmendDelta")
	var record string
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(fmt.Sprint(e.Key), "graph-gate-stop/") {
			b, _ := json.Marshal(e.Args)
			record = string(b)
		}
	}
	line := `gate: dangling-dependency superseded by e1.20 · e1.19 "client"; e1.12 "old transport"; e1.20 "new transport"`
	want, _ := json.Marshal([]string{line})
	enc := base64.StdEncoding.EncodeToString(want)
	if !strings.Contains(record, enc) || !strings.Contains(record, GraphGateStopPath) {
		t.Fatalf("graph-gate-stop effect %s, want the dangling line recorded in %s", record, GraphGateStopPath)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], gateGap) || !strings.Contains(entries[0], "- [gap] graph "+line) {
		t.Fatalf("gate ledger entries %q, want the dangling line recorded as a gap in the design ledger", entries)
	}
}

// Eval run r2-sol, the wiring: one replacement (.24) supersedes two beads
// (.11 and .20), and .11 waits on .20. bd moves .20's dependents onto .24
// when .20 is superseded and refused .11's ("dependency .11 -> .24 already
// exists with type supersedes"). The fact that move wanted already holds, so
// the wiring drops .11's edge onto .20 first and never asks for it.
func TestWiringDropsABlockerOntoABeadReplacedByTheSameBead(t *testing.T) {
	t.Parallel()
	gt := linuxTree(gb("r.11", func(b *gateBead) { b.Blocks = []string{"r.20"} }), gb("r.20"), gb("r.24"),
		gb("r.30", func(b *gateBead) { b.Blocks = []string{"r.20"} }),
		gb("r.9", func(b *gateBead) { b.Status = "closed"; b.SupersededBy = "r.24"; b.Blocks = []string{"r.20"} }))
	sup := []beadReplacement{{Old: "r.11", Replacement: "r.24"}, {Old: "r.20", Replacement: "r.24"}}
	w := completeWiring(gt, beadWiring{Supersedes: sup}, nil)
	var unblock, deps []string
	for _, u := range w.Unblock {
		unblock = append(unblock, u.WorkID+">"+u.BlockerID)
	}
	for _, d := range w.Deps {
		deps = append(deps, d.WorkID+">"+d.BlockerID)
	}
	// r.11 (replaced by r.24 in this wiring) and r.9 (already replaced by it
	// in the tree) lose their edge onto r.20; r.30 is moved onto r.24.
	if !slices.Equal(unblock, []string{"r.11>r.20", "r.9>r.20"}) {
		t.Errorf("unblock %v, want the two beads r.24 itself replaces", unblock)
	}
	if !slices.Equal(deps, []string{"r.30>r.24"}) {
		t.Errorf("deps %v, want only the unrelated dependent moved onto the replacement", deps)
	}
}

// r2SolWorld is the r2-sol tree in small: .11 waits on .20, the plan
// supersedes both with one new bead, and the tree carries a gate line no
// repair of the wiring can clear (.10 consumes a Clock nothing produces).
func r2SolWorld(t *testing.T) (*wftest.World, BeadPlan) {
	t.Helper()
	w := redesignWorld()
	created := false
	wftest.OnApply(w, func(e wf.ExternalEffect) { created = created || e.Op == "create" })
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "e1.10", Parent: "e1"}, {ID: "e1.11", Parent: "e1"}, {ID: "e1.20", Parent: "e1"}})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) == nil {
			if d.Adapter == "bd" && d.Op == "list" && strings.HasPrefix(fmt.Sprint(d.Args["label"]), "sp:redesign-") {
				if !created {
					return json.RawMessage(`[]`), true
				}
				return json.RawMessage(`[{"id":"e1.24","title":"t24","parent":"e1"}]`), true
			}
			return redesignLedgerReads(d)
		}
		return gateRead(d,
			dumpBead("e1.10", "playback", meta(metaConsumes, "Clock")),
			dumpBead("e1.11", "timeline", blocks("e1.20")),
			dumpBead("e1.20", "sink"),
			dumpBead("e1.24", "t24"))
	})
	return w, BeadPlan{Items: []WorkItem{{Title: "t24", Description: "d"}},
		Supersedes: []beadReplacement{{Old: "e1.11", Replacement: "t24"}, {Old: "e1.20", Replacement: "t24"}}}
}

// Eval run r2-sol ended StopDesign: BeadsWire's supersede was refused
// ("dependency already exists"), the tracker repair cleared the write but its
// hand-back was refused twice by the graph gate over lines it did not cause,
// and the cycle stopped unfiled. Now the stale edge is dropped before the
// blocker's supersede, once its dependent is superseded; and when a write is
// refused all the same, a twice-refused
// tracker repair sends the writer round once more, the gate's own repair is
// routed the same way, and the cycle ends applied with the gate lines in the
// design ledger.
func TestRedesignR2SolShapeCompletesWithTheGapInTheLedger(t *testing.T) {
	t.Parallel()
	w, plan := r2SolWorld(t)
	refused := false
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if e.Op == "supersede" && !refused {
			refused = true
			return `bd dep add e1.11 e1.24: exit 1: Error: dependency e1.11 -> e1.24 already exists with type "supersedes" (requested "blocks"); remove it first with 'bd dep remove' then re-add`
		}
		return ""
	})
	steps := append([]wftest.Step{amendDraft(AmendWritten, amendLastGood)},
		exhaust(2, wftest.SubmitAt("BeadsWireTrackerRepair", gateRepairOut{Summary: "removed the stale e1.11 -> e1.20 edge"}))...)
	steps = append(steps, exhaust(2, wftest.SubmitAt("RedesignGateRepair", gateRepairOut{Summary: "the Clock owner is outside this change"}))...)
	steps = append(steps, roastRound(Converged, 0, "r.md"))
	tr := runRedesign(t, w, planOut(t, plan), steps...)
	if got := tr.Terminal(); got != "RedesignApplied" {
		t.Fatalf("terminal %q, want RedesignApplied (r2-sol ended StopDesign here); route %v", got, tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "redesign-cycle/BeadsWire", "redesign-cycle/BeadsWireTrackerRefused", "redesign-cycle/BeadsWireTrackerRepair",
		"redesign-cycle/BeadsWireTrackerSpent", "redesign-cycle/BeadsWire", "redesign-cycle/RedesignGated", "redesign-cycle/RedesignGateRepair",
		"redesign-cycle/RedesignGateSpent", "redesign-cycle/AmendDelta", "redesign-cycle/AmendRoast")
	// The stale edge is dropped after its dependent's supersede and before
	// its blocker's.
	var order []string
	for _, e := range wftest.Applied(w) {
		switch {
		case strings.Contains(fmt.Sprint(e.Key), "/unblock/"):
			order = append(order, "unblock "+strings.Join(argvOf(e)[4:], " "))
		case e.Op == "supersede":
			order = append(order, fmt.Sprintf("supersede %v %v", e.Args["old"], e.Args["new"]))
		}
	}
	dependent, unblock, blocker := slices.Index(order, "supersede e1.11 e1.24"), slices.Index(order, "unblock e1.11 e1.20"), slices.Index(order, "supersede e1.20 e1.24")
	if dependent < 0 || unblock < dependent || blocker < unblock {
		t.Errorf("wiring effects %v, want e1.11 superseded, then its edge onto e1.20 dropped, then e1.20 superseded", order)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "## Graph gate at RedesignGateSpent (amend-design-1, 1): "+gateGap) ||
		!strings.Contains(entries[0], `- [gap] graph gate: no-producer Clock · e1.10 "playback"`) {
		t.Fatalf("gate ledger entries %q, want the Clock line recorded as a gap in the design ledger", entries)
	}
}

// A write the tracker refuses after its repair too is left out, recorded as a
// gap, and the cycle goes on: a tracker refusal never stalls it.
func TestRedesignTrackerRefusalPastItsRepairIsEscalatedNotStalled(t *testing.T) {
	t.Parallel()
	w, plan := r2SolWorld(t)
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if e.Op == "supersede" {
			return "bd supersede e1.20: exit 1: Error: e1.20 is pinned"
		}
		return ""
	})
	steps := append([]wftest.Step{amendDraft(AmendWritten, amendLastGood)},
		exhaust(2, wftest.SubmitAt("BeadsWireTrackerRepair", gateRepairOut{Summary: "cannot unpin"}))...)
	steps = append(steps, exhaust(2, wftest.SubmitAt("BeadsWireTrackerRepair", gateRepairOut{Summary: "cannot unpin"}))...)
	steps = append(steps, exhaust(2, wftest.SubmitAt("RedesignGateRepair", gateRepairOut{Summary: "nothing"}))...)
	steps = append(steps, roastRound(Converged, 0, "r.md"))
	tr := runRedesign(t, w, planOut(t, plan), steps...)
	if got := tr.Terminal(); got != "RedesignApplied" {
		t.Fatalf("terminal %q, want RedesignApplied; route %v", got, tr.Route())
	}
	var skipped bool
	for _, e := range gateLedgerEntries(w) {
		skipped = skipped || strings.Contains(e, "BeadsWireTrackerSpent") && strings.Contains(e, "- [gap] BeadsWireTrackerSpent could not act: edge effect") && strings.Contains(e, "e1.20 is pinned")
	}
	if !skipped {
		t.Fatalf("gate ledger entries %q, want the refused supersede escalated as a gap", gateLedgerEntries(w))
	}
}

// Cross-review round 2, finding 2: a planned supersede is not an applied one.
// In the r2-sol shape .11 waits on .20; if the tracker refuses the supersedes
// persistently the writes are skipped, both tasks stay open, and Code takes
// tasks from `bd ready`. So .11's blocked-by edge onto .20 is retired only
// after .11 itself is confirmed superseded: with every supersede refused, no
// unblock is ever issued and the original ordering stands.
func TestRefusedSupersedesKeepTheOriginalOrdering(t *testing.T) {
	t.Parallel()
	w, plan := r2SolWorld(t)
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if e.Op == "supersede" {
			return "bd supersede: exit 1: Error: the tracker refuses supersedes today"
		}
		return ""
	})
	steps := append([]wftest.Step{amendDraft(AmendWritten, amendLastGood)},
		exhaust(2, wftest.SubmitAt("BeadsWireTrackerRepair", gateRepairOut{Summary: "cannot"}))...)
	steps = append(steps, exhaust(2, wftest.SubmitAt("BeadsWireTrackerRepair", gateRepairOut{Summary: "cannot"}))...)
	steps = append(steps, exhaust(2, wftest.SubmitAt("RedesignGateRepair", gateRepairOut{Summary: "nothing"}))...)
	steps = append(steps, roastRound(Converged, 0, "r.md"))
	tr := runRedesign(t, w, planOut(t, plan), steps...)
	if got := tr.Terminal(); got != "RedesignApplied" {
		t.Fatalf("terminal %q, want RedesignApplied; route %v", got, tr.Route())
	}
	for _, e := range wftest.Applied(w) {
		if strings.Contains(fmt.Sprint(e.Key), "/unblock/") {
			t.Errorf("e1.11's blocked-by edge onto e1.20 was retired (%v) though no supersede was applied: e1.11 is still open and would now be ready before e1.20", argvOf(e)[4:])
		}
	}
}

// The wiring's order: a stale edge is retired after the supersede that makes
// it stale (its dependent's) and before the supersede it would otherwise make
// the tracker refuse (its blocker's).
func TestWiringOrderRetiresAnEdgeOnlyAfterItsDependentIsSuperseded(t *testing.T) {
	t.Parallel()
	w := beadWiring{
		Supersedes: []beadReplacement{{Old: "r.20", Replacement: "r.24"}, {Old: "r.11", Replacement: "r.24"}},
		Unblock:    []beadDep{{WorkID: "r.11", BlockerID: "r.20"}, {WorkID: "r.9", BlockerID: "r.20"}},
	}
	var got []string
	for _, s := range wiringOrder(w) {
		if s.unblock != nil {
			got = append(got, "unblock "+s.unblock.WorkID+">"+s.unblock.BlockerID)
		} else {
			got = append(got, "supersede "+s.supersede.Old)
		}
	}
	want := []string{"supersede r.11", "unblock r.11>r.20", "unblock r.9>r.20", "supersede r.20"}
	if !slices.Equal(got, want) {
		t.Fatalf("wiring order %v, want %v", got, want)
	}
}

// An environment outage still stops the cycle forward as unfiled: the tree
// the gate must read is unreachable.
func TestRedesignUnreadableTreeStillStopsUnfiled(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	wftest.Unavailable(w, shell.Observe(shell.Run("bash", "-c", gateTreeScript, "graph-gate-tree", "e1", "linux", "amd64", "available", "").In("/wt")))
	one := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d1", BlockedBy: []string{"t0"}}}}
	tr := runRedesign(t, w, planOut(t, one), amendDraft(AmendWritten, amendLastGood), wftest.Resume(), wftest.Resume(), wftest.Resume(), wftest.Resume())
	if got := tr.Terminal(); got != "RedesignUnfiled" {
		t.Fatalf("terminal %q, want RedesignUnfiled; route %v", got, tr.Route())
	}
	if len(gateLedgerEntries(w)) != 0 {
		t.Errorf("gate ledger entries %q, want none: an outage is not a gap", gateLedgerEntries(w))
	}
}

// r1-sol Amend#1: the record superseded the Integration sweep (r1x-8gp.14)
// with an ordinary task, leaving the run with no bead consuming every leaf.
// amend-check warns (--sweeps) and passes the record; BeadsFiled drops the
// sweep's supersedes line, so the sweep stays open and the replacement is
// filed as ordinary work. The tracker identity check still refuses a plan
// that reaches it with the line, as a backstop.
func TestRedesignDropsSupersedingTheSweep(t *testing.T) {
	t.Parallel()
	sweep := bd.Issue{ID: "r1x-8gp.14", Title: sweepTitlePrefix + " demo", Parent: "r1x-8gp"}
	tree := []bd.Issue{{ID: "r1x-8gp", Type: "epic"}, sweep, {ID: "r1x-8gp.2", Title: "Leaf", Parent: "r1x-8gp"}}
	if got := openSweeps(tree, "r1x-8gp"); !slices.Equal(got, []string{sweep.ID}) {
		t.Fatalf("openSweeps = %v, want [%s]", got, sweep.ID)
	}
	closed := sweep
	closed.Status = bd.Closed
	if got := openSweeps([]bd.Issue{{ID: "r1x-8gp", Type: "epic"}, closed}, "r1x-8gp"); len(got) != 0 {
		t.Errorf("openSweeps over a closed sweep = %v, want none", got)
	}
	// A sweep reparented to another epic still carries the sp:<epic> label,
	// so the label list returns it; it is not this epic's sweep.
	foreign := bd.Issue{ID: "x-9.3", Title: sweepTitlePrefix + " other", Parent: "x-9"}
	tree = append(tree, bd.Issue{ID: "x-9", Type: "epic"}, foreign)
	if got := openSweeps(tree, "r1x-8gp"); !slices.Equal(got, []string{sweep.ID}) {
		t.Fatalf("openSweeps with a reparented, labelled sweep = %v, want [%s]", got, sweep.ID)
	}
	in := RedesignInput{Loop: LoopDesign, EpicID: "r1x-8gp"}
	plan := BeadPlan{Items: []WorkItem{{Title: "Verify visible runtime and fresh playback under backpressure"}},
		Supersedes: []beadReplacement{{Old: sweep.ID, Replacement: "Verify visible runtime and fresh playback under backpressure"}}}
	err := validateAmendTrackerIdentities(plan, tree, in)
	if err == nil || !strings.Contains(err.Error(), "no open Integration sweep") ||
		!strings.Contains(err.Error(), "remove the supersedes line for at least one in-epic sweep") {
		t.Fatalf("err = %v, want the sweep refused with the next step, despite the foreign sweep", err)
	}
	// The filing absorbs it: the sweep's line is dropped, the work item stays.
	kept, repairs := dropAbsorbedSupersedes(plan, tree, nil, nil, in)
	if len(kept.Supersedes) != 0 || len(kept.Items) != 1 || len(repairs) != 1 || !strings.Contains(repairs[0], "no open Integration sweep; dropped") {
		t.Fatalf("dropAbsorbedSupersedes = %+v, repairs %v, want the sweep line dropped and journaled", kept, repairs)
	}
	if err := validateAmendTrackerIdentities(kept, tree, in); err != nil {
		t.Errorf("the plan without the sweep line: %v", err)
	}
	// Another open sweep remains: the epic keeps one, and the line stays.
	other := bd.Issue{ID: "r1x-8gp.30", Title: sweepTitlePrefix + " demo", Parent: "r1x-8gp"}
	if err := validateAmendTrackerIdentities(plan, append(slices.Clone(tree), other), in); err != nil {
		t.Errorf("a second open sweep remains: %v", err)
	}
	if kept, repairs := dropAbsorbedSupersedes(plan, append(slices.Clone(tree), other), nil, nil, in); len(kept.Supersedes) != 1 || len(repairs) != 0 {
		t.Errorf("a second open sweep remains: %+v, repairs %v, want the line kept", kept, repairs)
	}
	plan.Supersedes[0].Old = "r1x-8gp.2"
	if err := validateAmendTrackerIdentities(plan, tree, in); err != nil {
		t.Errorf("superseding a leaf: %v", err)
	}
}

// The design loop hands amend-check the run's open Integration sweep, read
// from the tracker at AmendItems: --sweeps binds the id in the issued argv,
// and a labelled sweep whose parent chain leaves the epic is not among them.
func TestRedesignPassesTheSweepToAmendCheck(t *testing.T) {
	t.Parallel()
	w := redesignWorld()
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "e1.2", Type: "epic", Parent: "e1"}, {ID: "e1.3", Type: "epic", Parent: "e1"},
		{ID: "old", Parent: "e1.2"}, {ID: "e1.9", Title: sweepTitlePrefix + " demo", Parent: "e1"},
		// Reparented to another epic but still labelled sp:e1: not passed.
		{ID: "x9.3", Title: sweepTitlePrefix + " other", Parent: "x9"}})
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("route %v", tr.Route())
	}
	found := false
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalEffectIntent && strings.Contains(string(r.Data), `"--sweeps","e1.9"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no amend-check intent with --sweeps e1.9:\n%s", tr)
	}
}

// r1-sol rewind2: round 1 superseded .1 -> .17 (and others); the route-back
// round listed .1 again. AmendItems hands amend-check every closed bead with
// its replacement (--closed), which warns; BeadsFiled drops the line.
func TestRedesignDropsSupersedingAClosedBead(t *testing.T) {
	t.Parallel()
	gt := linuxTree(gb("r.1", func(b *gateBead) { b.Status = "closed"; b.SupersededBy = "r.17" }),
		gb("r.4", func(b *gateBead) { b.Status = "closed" }), gb("r.2"), gb("r.17"))
	if got, want := amendClosedList(gt), "r.1>r.17,r.4"; got != want {
		t.Fatalf("amendClosedList = %q, want %q", got, want)
	}
	tree := []bd.Issue{{ID: "r", Type: "epic"}, {ID: "r.1", Parent: "r", Status: bd.Closed}, {ID: "r.2", Parent: "r", Status: bd.Open}}
	plan := BeadPlan{Items: []WorkItem{{Title: "Round two"}}, Supersedes: []beadReplacement{{Old: "r.1", Replacement: "Round two"}}}
	in := RedesignInput{Loop: LoopDesign, EpicID: "r"}
	if kept, repairs := dropAbsorbedSupersedes(plan, tree, nil, nil, in); len(kept.Supersedes) != 0 || len(kept.Items) != 1 ||
		len(repairs) != 1 || !strings.Contains(repairs[0], "supersedes r.1: already closed; dropped") {
		t.Fatalf("dropAbsorbedSupersedes = %+v, repairs %v, want r.1's line dropped and journaled", kept, repairs)
	}
	// A replay of this cycle's own filing: its replacement is filed and the
	// tracker links the old bead to it, so the closure is this plan's own
	// supersede and the line stays.
	filedReplacement := []bd.Issue{{ID: "r.28", Title: "Round two", Parent: "r"}}
	if kept, repairs := dropAbsorbedSupersedes(plan, tree, filedReplacement, map[string]string{"r.1": "r.28"}, in); len(kept.Supersedes) != 1 || len(repairs) != 0 {
		t.Errorf("replay of the plan's own supersede: %+v, repairs %v, want the line kept", kept, repairs)
	}
	// The replacement is filed but the old bead was closed by something else:
	// no link, or a link to another bead (an earlier round's replacement).
	for _, links := range []map[string]string{nil, {"r.1": "r.17"}} {
		if kept, repairs := dropAbsorbedSupersedes(plan, tree, filedReplacement, links, in); len(kept.Supersedes) != 0 || len(repairs) != 1 {
			t.Errorf("links %v: %+v, repairs %v, want r.1's line dropped: a filed replacement does not prove who closed it", links, kept, repairs)
		}
	}
	if !closedWithFiledReplacement(plan, tree, filedReplacement, in) || closedWithFiledReplacement(plan, tree, nil, in) {
		t.Errorf("closedWithFiledReplacement: want true only with the replacement filed")
	}
	if got := supersedeLinks(gt); len(got) != 1 || got["r.1"] != "r.17" {
		t.Errorf("supersedeLinks = %v, want r.1 -> r.17", got)
	}
	plan.Supersedes[0].Old = "r.2"
	if kept, repairs := dropAbsorbedSupersedes(plan, tree, nil, nil, in); len(kept.Supersedes) != 1 || len(repairs) != 0 {
		t.Errorf("an open bead: %+v, repairs %v, want the line kept", kept, repairs)
	}

	w := redesignWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d,
				map[string]any{"id": "e1.1", "title": "Old", "status": "closed", "issue_type": "task", "parent": "e1",
					"dependencies": []map[string]any{{"depends_on_id": "e1.17", "type": "supersedes"}}},
				map[string]any{"id": "e1.17", "title": "New", "status": "open", "issue_type": "task", "parent": "e1"})
		}
		if d.Adapter == "bd" && d.Op == "list" && strings.HasPrefix(fmt.Sprint(d.Args["label"]), "sp:redesign-") {
			return json.RawMessage(`[]`), true
		}
		return redesignLedgerReads(d)
	})
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("route %v", tr.Route())
	}
	found := false
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalEffectIntent && strings.Contains(string(r.Data), `"--closed","e1.1\u003ee1.17"`) {
			found = true
		}
	}
	if !found {
		t.Fatalf("no amend-check intent with --closed e1.1>e1.17:\n%s", tr)
	}
}

// Finding 2 against real bd: while the dependent is open work its blocked-by
// edge is kept and `bd ready` is unchanged; once it is superseded the edge is
// retired, and a replay changes nothing.
func TestUnblockScriptAgainstRealBd(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	in := func(argv ...string) string {
		t.Helper()
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", argv, err, out)
		}
		return string(out)
	}
	in("git", "init", "-q")
	in("bd", "init", "--quiet", "--prefix", "ub")
	create := func(title string) string {
		var is struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(in("bd", "create", title, "--json")), &is)
		return is.ID
	}
	dependent, blocker, replacement := create("timeline"), create("sink"), create("merged")
	in("bd", "dep", "add", dependent, blocker)
	ready := func() []string {
		var rows []struct {
			Title string `json:"title"`
		}
		_ = json.Unmarshal([]byte(in("bd", "ready", "--json")), &rows)
		var out []string
		for _, r := range rows {
			out = append(out, r.Title)
		}
		slices.Sort(out)
		return out
	}
	unblock := func() string {
		return in(argvOf(unblockEffect(wf.KeyOf("t"), dependent, blocker).(wf.ExternalEffect))...)
	}
	before := ready()
	if got := unblock(); !strings.Contains(got, "is still open work") || !slices.Equal(ready(), before) || slices.Contains(ready(), "timeline") {
		t.Fatalf("open dependent: printed %q, ready %v (before %v); want the edge kept and bd ready unchanged", got, ready(), before)
	}
	// Final review: bd reopen keeps the supersedes link. A dependent that was
	// superseded and reopened is open work again, so its historical link
	// does not retire the edge: only its current status does.
	in("bd", "supersede", dependent, "--with", replacement)
	in("bd", "reopen", dependent)
	reopened := ready()
	if got := unblock(); !strings.Contains(got, "is still open work") || !slices.Equal(ready(), reopened) || slices.Contains(ready(), "timeline") ||
		!strings.Contains(in("bd", "show", dependent, "--json"), `"dependency_type": "blocks"`) {
		t.Fatalf("superseded then reopened dependent: printed %q, ready %v (before %v); want the edge kept and bd ready unchanged", got, ready(), reopened)
	}
	in("bd", "close", dependent, "--force")
	unblock()
	if show := in("bd", "show", dependent, "--json"); strings.Contains(show, `"dependency_type": "blocks"`) {
		t.Fatalf("superseded dependent still holds its blocks edge: %s", show)
	}
	if got := unblock(); strings.TrimSpace(got) != "" {
		t.Errorf("replay printed %q, want nothing", got)
	}
}

func TestRedesignScopeReceiptControlsPublicationAndClaim(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, route, terminal string
		stale, wrongBaseline  bool
		wantClaims            bool
		wantRestores          int
		priorFiled            bool
		outcome               RedesignOutcome
	}{
		{name: "exact recorded approval", route: "proceed", terminal: "RedesignApplied", wantClaims: true},
		// A route-back attempt files no new work, and the tasks an earlier
		// attempt of the cycle filed stay accounted for (r3-sol rewind8 seq
		// 2671: they failed the filing check and the design stopped).
		{name: "earlier attempt's filed tasks are kept", route: "proceed", terminal: "RedesignApplied", wantClaims: true, priorFiled: true},
		// A publication that cannot be verified after an approved grade is not
		// a scope hold: the cycle is an ordinary unfiled one (sw-cl86).
		{name: "publication changed after approval", route: "proceed", terminal: "RedesignUnfiled", stale: true, outcome: Unfiled},
		{name: "cached approval cannot release a different launch baseline", route: "proceed", terminal: "RedesignUnfiled", wrongBaseline: true, wantRestores: 1, outcome: ScopeUnfiled},
		{name: "stop restores the checked draft", route: "stop", terminal: "RedesignUnfiled", wantRestores: 1, outcome: ScopeUnfiled},
		{name: "identical redirected draft stops", route: "redirect", terminal: "RedesignUnfiled", wantRestores: 2, outcome: ScopeUnfiled},
	} {
		t.Run(tc.name, func(t *testing.T) {
			const original = "Update the parsing contract."
			baseline := checkerBaselineSpec(original)
			candidate := frozenAmendCandidateOut{Digest: strings.Repeat("a", 64), Record: strings.Repeat("b", 64), Parent: amendLastGood, Base: baseline,
				Diff:  "diff --git a/root-design.md b/root-design.md\nindex 1111111..2222222 100644\n@@ -2 +2 @@\n-Parse one input.\n+Parse two inputs.\n",
				Blobs: map[string][]byte{"1111111": []byte("## Behavior\nParse one input.\n"), "2222222": []byte("## Behavior\nParse two inputs.\n")}}
			draft := AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}}
			request := frozenAmendScopeRequest(original, RedesignInput{EpicID: "e1"}, candidate, draft)
			packets, err := packScopeGrade(request)
			if err != nil {
				t.Fatal(err)
			}
			out := scopeGateOutput{BaselineIdentity: scopeBaselineFixtureIdentity(original, baseline), Receipt: ScopeGradeReceipt{CandidateID: packets[0].CandidateID,
				Head: request.Head, Checkpoint: request.Checkpoint, Route: tc.route}}
			if tc.route == "redirect" {
				out.Receipt.Partition = &ScopeGradePartition{}
			}
			rawCandidate, _ := json.Marshal(candidate)
			rawReceipt, _ := json.Marshal(out)
			receipt := frozenAmendPublicationOut{Digest: candidate.Digest, Record: candidate.Record,
				Message: "redesign design-1: amend specs\n\nEffect-Key: redesign/design/1/specs/" + amendLastGood, Head: "approved-head"}
			rawPublication, _ := json.Marshal(receipt)
			receipt.Digest = strings.Repeat("c", 64)
			stalePublication, _ := json.Marshal(receipt)
			publicationReads := 0
			restores, publishes := 0, 0
			w := redesignWorld()
			priorLabel := bd.ListByLabel("sp:redesign-design-1").Desc()
			prior, _ := json.Marshal([]bd.Issue{{ID: "e1.7", Title: "Earlier attempt work", Parent: "e1",
				Description: "Check direct result | files: parser.go | covers: F1", Status: bd.Open}})
			if tc.wrongBaseline {
				const anotherRequest = "Persist a parsing history."
				mockScopeBaseline(t, w, amendLastGood, anotherRequest, checkerBaselineSpec(anotherRequest))
			} else {
				mockScopeBaseline(t, w, amendLastGood, original, baseline)
			}
			fallback := func(d wf.ObservationDesc) (json.RawMessage, bool) {
				raw, _ := json.Marshal(d.Args["argv"])
				var argv []string
				if d.Adapter != "shell" || json.Unmarshal(raw, &argv) != nil || len(argv) == 0 {
					return nil, false
				}
				var stdout string
				switch {
				case fmt.Sprint(argv[0]) == "cat" && strings.HasSuffix(fmt.Sprint(argv[len(argv)-1]), "/amend-design-1-scope/current.json"):
					stdout = string(rawCandidate)
				case len(argv) > 3 && argv[3] == "scope-grade-read":
					count := "0"
					if tc.route == "redirect" {
						count = "1"
					}
					stdout = count + "\n" + string(rawReceipt)
				case publishes > 0 && isArgvRead(d, topScopeSpecScript):
					stdout = "approved-head\n" + baseline
				case len(argv) > 3 && argv[3] == "check-amend-publication":
					publicationReads++
					stdout = string(rawPublication)
					if tc.stale && publicationReads > 1 {
						stdout = string(stalePublication)
					}
				default:
					return nil, false
				}
				raw, _ = json.Marshal(shell.Result{Stdout: stdout})
				return raw, true
			}
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if result, ok := fallback(d); ok {
						return result, true
					}
					if tc.priorFiled && d.Adapter == priorLabel.Adapter && d.Op == priorLabel.Op && fmt.Sprint(d.Args["label"]) == "sp:redesign-design-1" {
						return prior, true
					}
					return next(d)
				}
			})
			wftest.OnApply(w, func(e wf.ExternalEffect) {
				raw, _ := json.Marshal(e.Args["argv"])
				var argv []string
				if json.Unmarshal(raw, &argv) == nil && len(argv) > 3 {
					switch argv[3] {
					case "restore-frozen-amend":
						restores++
					case "publish-frozen-amend":
						publishes++
					}
				}
				if e.Adapter == "git" && e.Op == "commit" {
					t.Errorf("graded amendment fell back to the live Git commit adapter")
				}
			})
			steps := []wftest.Step{wftest.SubmitAt("Started", draft)}
			switch tc.route {
			case "redirect":
				steps = append(steps, wftest.SubmitAt("Started", draft))
			case "proceed":
				if !tc.stale && !tc.wrongBaseline {
					steps = append(steps, roastRound(Converged, 0, "r.md"))
				}
			}
			tr := redesignSimAt(t, w, planOut(t, BeadPlan{}), Options{}, skillsRootFor(t), original).Run(steps...)
			if tr.Terminal() != tc.terminal || slices.Contains(tr.Route(), "redesign-cycle/AmendClaims") != tc.wantClaims {
				t.Fatalf("terminal and claim route = %s, %v", tr.Terminal(), tr.Route())
			}
			if tc.outcome != "" {
				for _, rec := range tr.Journal() {
					var data wf.ChildSettledData
					if rec.Kind != wf.JournalChildSettled || json.Unmarshal(rec.Data, &data) != nil || data.State != "redesignRun" {
						continue
					}
					var result struct {
						Outcome RedesignOutcome `json:"outcome"`
					}
					if err := json.Unmarshal(data.Result, &result); err != nil || result.Outcome != tc.outcome {
						t.Fatalf("redesign outcome = %q (%v), want %q", result.Outcome, err, tc.outcome)
					}
				}
			}
			if restores != tc.wantRestores || (publishes == 1) != (tc.route == "proceed" && !tc.wrongBaseline) {
				t.Fatalf("restores=%d, publications=%d", restores, publishes)
			}
		})
	}
}
