package superauto

import (
	"encoding/json"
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
	d := Redesign().Def()
	if d.Name() != "redesign-cycle" || strings.HasPrefix(d.Name(), "stub-") {
		t.Fatalf("def name %q, want redesign-cycle", d.Name())
	}
	if ps := d.Lint(); len(ps) != 0 {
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
	if n != len(RedesignOutcomes) {
		t.Errorf("%d terminals, want %d", n, len(RedesignOutcomes))
	}
}

func TestRedesignSevenStates(t *testing.T) {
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
					if !strings.Contains(ef, "key=bd/sp:redesign-{loop}-{cycle}/") {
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
	if creates != 1 || deps != 1 {
		t.Errorf("BeadsFiled and BeadsWire edges carry %d bd.create and %d bd.dep_add effects, want 1 each", creates, deps)
	}
}

// The cycle's instance is fresh per entry, so roastDesignRound lives only in
// the parents and rises on their RedesignApplied exits, the only exit reached
// after the amend roast ran.
func TestRoastDesignRoundRaisedByParents(t *testing.T) {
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
	applied := func(def wf.DefView, state string) []string {
		s := findState(t, def, state)
		for _, e := range s.Edges {
			if e.Label == s.Exits["RedesignApplied"] {
				return e.Effects
			}
		}
		t.Fatalf("%s/%s has no RedesignApplied exit edge", def.Name, state)
		return nil
	}
	if got := count(applied(findDef(t, v, "super-design"), "Amend")); got != 2 {
		t.Errorf("super-design Amend applied exit carries %s %d times, want 2 (amend roast and re-roast)", inc, got)
	}
	if got := count(applied(v, "RedesignCode")); got != 1 {
		t.Errorf("top-level RedesignCode applied exit carries %s %d times, want 1", inc, got)
	}
}

// redesignBind and redesignRun are the states of the redesign test harness.
type (
	redesignBind struct{}
	redesignRun  struct{}
)

// redesignHarness runs the redesign cycle as a child of a one-state parent, as
// both loops do, with a fake super-roast for the amend roast.
func redesignHarness() *wf.Def {
	d := wf.New("redesign-harness")
	opts := wf.Options[Options](d)
	// The top level binds {workdir} at P5; the harness stands in for it.
	bind := wf.NewCompute[redesignBind, finishBound](d, func(wf.Ctx) (finishBound, error) { return finishBound{Workdir: "/wt"}, nil })
	sub := wf.NewSub[redesignRun](d, buildRedesign(fakeRoast()), func(c wf.Ctx) RedesignInput {
		return RedesignInput{Loop: LoopDesign, Cycle: 1, Round: 2, EpicID: "e1", IntegrationWorktree: "/wt", Options: wf.OptionsOf(c, opts)}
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

func redesignWorld() *wftest.World {
	w := wftest.NewWorld()
	wftest.Set(w, git.Head("/wt"), "head-after")
	wftest.Set(w, git.RevParse("/wt", "last-good"), "head-before")
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "b0", Title: "t0"}, {ID: "b1", Title: "t1"}})
	return w
}

func amendDraft(status StartStatus, lastGood string) wftest.Step {
	return wftest.SubmitAt("Started", AmendDraft{Status: status, LastGood: lastGood,
		Amend: AmendRecord{Path: "docs/superpowers/runs/demo/amend-design-1.md", Loop: LoopDesign, Cycle: 1}})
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
	t.Helper()
	root := skillsRootFor(t)
	wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "docs/superpowers/runs/demo/amend-design-1.md").In("/wt")), filed)
	params := map[string]string{"slug": "demo", "skillsRoot": root}
	return wftest.New(redesignHarness(), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
}

func TestRedesignExits(t *testing.T) {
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
			amendDraft(AmendWritten, "last-good"), roastRound(Converged, 0, "r.md")},
			"RedesignApplied", map[string]int{"Started": 1, "AmendChecked": 1, "SpecsCommitted": 1, "BeadsFiled": 1, "AmendRoast": 1}},
		{"applied with no work items skips filing", redesignWorld, BeadPlan{}, []wftest.Step{
			amendDraft(AmendWritten, "last-good"), roastRound(Capped, 2, "r.md")},
			"RedesignApplied", map[string]int{"BeadsFiled": 1, "AmendRoast": 1}},
		{"aborted when amend-check rejects twice", func() *wftest.World {
			w := redesignWorld()
			wftest.Exit(w, int(AmendRejected))
			return w
		}, BeadPlan{}, []wftest.Step{amendDraft(AmendWritten, "last-good"), amendDraft(AmendWritten, "last-good")},
			"RedesignAborted", map[string]int{"Started": 2, "AmendChecked": 2, "SpecsCommitted": 0}},
		{"aborted when no lastGood was recorded", redesignWorld, BeadPlan{}, []wftest.Step{amendDraft(AmendWritten, "")},
			"RedesignAborted", map[string]int{"Started": 1, "AmendChecked": 0}},
		{"thrash when the spec is past lastGood", redesignWorld, BeadPlan{}, []wftest.Step{amendDraft(LastGoodBreach, "last-good")},
			"RedesignThrash", map[string]int{"Started": 1, "AmendChecked": 0}},
		{"unfiled when git is unreachable after the specs commit", func() *wftest.World {
			w := redesignWorld()
			wftest.Unavailable(w, git.Head("/wt"))
			return w
		}, BeadPlan{}, []wftest.Step{amendDraft(AmendWritten, "last-good"), wftest.Resume()},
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
	w := redesignWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1"}}}), amendDraft(AmendWritten, "last-good"),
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
	w := redesignWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{
		{Title: "t0", Description: "d0"}, {Title: "t1", Description: "d1", BlockedBy: []string{"t0"}}}}),
		amendDraft(AmendWritten, "last-good"), roastRound(Converged, 0, "r.md"))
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
	w := redesignWorld()
	tr := runRedesign(t, w, planOut(t, BeadPlan{Items: []WorkItem{{Title: "t1", BlockedBy: []string{"ghost"}}}}),
		amendDraft(AmendWritten, "last-good"), wftest.Resume(), wftest.Resume())
	if got := tr.Terminal(); got != "RedesignUnfiled" {
		t.Fatalf("terminal %q, want RedesignUnfiled; route %v", got, tr.Route())
	}
}

// amend-file-beads failing (bad input, no jq) is retried, then the cycle stops
// forward as unfiled: past the specs commit nothing aborts.
func TestRedesignFilingFailureStopsUnfiled(t *testing.T) {
	for _, exit := range []int{int(AmendFileBeadsBadInput), int(AmendFileBeadsNoJQ)} {
		w := redesignWorld()
		tr := runRedesign(t, w, shell.Result{Exit: exit, Stderr: "amend-file-beads: boom\n"},
			amendDraft(AmendWritten, "last-good"), wftest.Resume(), wftest.Resume(), wftest.Resume())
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
func appliedShell(w *wftest.World) (argvs [][]string, keys []string) {
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "shell" || e.Op != "run" {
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
	demoPathspec = "docs/superpowers/runs/demo/demo*-design.md"
	demoRejects  = "docs/superpowers/runs/demo/amend-design-1-rejects.txt"
)

// amend-check is not given the root spec alone: the call carries the run dir's
// spec glob, which the wrapper expands to the root and every nested spec.
func TestRedesignAmendCheckCoversNestedSpecs(t *testing.T) {
	w := redesignWorld()
	runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, "last-good"), roastRound(Converged, 0, "r.md"))
	argvs, _ := appliedShell(w)
	if len(argvs) == 0 || argvs[0][2] != amendCheckSpecsScript {
		t.Fatalf("first shell effect %v, want the amend-check spec wrapper", argvs)
	}
	got := argvs[0][4:]
	for _, want := range []string{demoPathspec, "docs/superpowers/runs/demo/demo-design.md", demoRejects} {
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
	w := redesignWorld()
	runRedesign(t, w, planOut(t, BeadPlan{}), amendDraft(AmendWritten, "last-good"), roastRound(Converged, 0, "r.md"))
	n := 0
	for _, e := range wftest.Applied(w) {
		if e.Op != "commit" {
			continue
		}
		n++
		if b, _ := json.Marshal(e.Args["paths"]); string(b) != `["`+demoPathspec+`"]` {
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
	w2 := redesignWorld() // reject once, then ok
	wftest.ExitOnce(w2, int(AmendRejected), "bash", "-c", amendCheckSpecsScript)
	tr := runRedesign(t, w2, planOut(t, BeadPlan{}), amendDraft(AmendWritten, "last-good"), amendDraft(AmendWritten, "last-good"),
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
	tests := []struct {
		name  string
		code  int
		steps []wftest.Step
		key   string
	}{
		{"rejected twice", int(AmendRejected), []wftest.Step{amendDraft(AmendWritten, "last-good"), amendDraft(AmendWritten, "last-good")},
			"redesign/design/1/restore/rejected-twice"},
		{"bad call twice", int(AmendBadInput), []wftest.Step{amendDraft(AmendWritten, "last-good")}, "redesign/design/1/restore/bad-call"},
		{"no amend", int(AmendOK), []wftest.Step{amendDraft(AmendWritten, "")}, "redesign/design/1/restore/no-amend"},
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
	dir := t.TempDir()
	run := "docs/superpowers/runs/demo/"
	for _, f := range []string{"demo-design.md", "demo--a-design.md", "demo--b-design.md", "demo-roast-design-1.md", "demo-roast-pr-1-step-back.md", "findings-ledger-design.md"} {
		writeFile(t, filepath.Join(dir, run, f), "x\n")
	}
	check := filepath.Join(dir, "fake-check")
	writeFile(t, check, "#!/usr/bin/env bash\nprintf '%s\\n' \"$@\" > args.txt\ncat verdict.txt\nexit \"$(cat code.txt)\"\n")
	call := func() (string, int) {
		return shellIn(t, dir, "bash", "-c", amendCheckSpecsScript, "w", check, run+"demo*-design.md", run+"demo-design.md", run+"rejects.txt", "--loop", "design")
	}

	writeFile(t, filepath.Join(dir, "verdict.txt"), "reject: owners: a\nreject: work: b\n")
	writeFile(t, filepath.Join(dir, "code.txt"), "3")
	out, code := call()
	if code != 3 || out != "reject: owners: a\nreject: work: b\n" {
		t.Errorf("rejected run: exit %d stdout %q, want 3 and the check's own output", code, out)
	}
	args, _ := os.ReadFile(filepath.Join(dir, "args.txt"))
	want := "--loop\ndesign\n--specs\n" + run + "demo-design.md\n" + run + "demo--a-design.md\n" + run + "demo--b-design.md\n"
	if string(args) != want {
		t.Errorf("amend-check argv %q, want %q", args, want)
	}
	if rej, _ := os.ReadFile(filepath.Join(dir, run, "rejects.txt")); string(rej) != "reject: owners: a\nreject: work: b\n" {
		t.Errorf("rejects file %q, want the two reject: lines", rej)
	}

	writeFile(t, filepath.Join(dir, "verdict.txt"), "ok\n")
	writeFile(t, filepath.Join(dir, "code.txt"), "0")
	if _, code := call(); code != 0 {
		t.Errorf("ok run exits %d, want 0", code)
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
	dir := t.TempDir()
	run := filepath.Join(dir, "docs/superpowers/runs/demo")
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
