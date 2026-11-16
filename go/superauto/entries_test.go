package superauto

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func entryDefs() []*wf.Def { return []*wf.Def{SuperCode(), SuperDesign(), SuperRoast()} }

// The entries pass the checks superauto passes: lint, render, every external
// edge effect checked, and every step after Workspace resolved in the run tree.
func TestEntriesLintAndCheckEdges(t *testing.T) {
	for _, d := range entryDefs() {
		if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
			t.Errorf("%s: lint problems: %v", d.Name(), ps)
		}
		if d.Render() == "" || d.Mermaid() == "" || d.Hash() == "" {
			t.Errorf("%s: empty render, mermaid or hash", d.Name())
		}
		v := wf.Inspect(d)
		for _, s := range v.States {
			for _, e := range s.Edges {
				if !e.Optional && len(externals(e)) > 0 && blockedRoute(s) == "" {
					t.Errorf("%s: %s carries an external effect and %s has no Blocked route", d.Name(), edgeKey(v.Name, s, e), s.Name)
				}
			}
		}
		found, steps := treeViolations(v.Name, afterWorkspace(t, v.States), nil, map[string]bool{})
		for _, f := range found {
			t.Errorf("%s: not resolved in the run tree: %s", d.Name(), f)
		}
		if steps == 0 {
			t.Errorf("%s: no step after Workspace was checked", d.Name())
		}
	}
}

// Each wrapper maps every exit of its child to a terminal of the same outcome.
func TestEntriesPassOutcomesThrough(t *testing.T) {
	want := map[string]map[string]string{
		EntrySuperDesign: {"Ready": "success", "Review": "stopped", "CappedBlocking": "stopped", "Stopped": "stopped"},
		EntrySuperCode:   {"Drained": "success", "Budget": "stopped", "Outage": "stopped", "Blocked": "stopped", "Stalled": "stalled"},
		EntrySuperRoast:  {"Converged": "success", "NotConverged": "success", "Capped": "stopped", "Degraded": "stopped"},
	}
	for _, d := range entryDefs() {
		v := wf.Inspect(d)
		got := map[string]string{}
		for _, s := range v.States {
			if s.Kind == "terminal" && s.Name != "StopHard" {
				got[s.Name] = s.Outcome
			}
		}
		for name, outcome := range want[d.Name()] {
			if got[name] != outcome {
				t.Errorf("%s: terminal %s outcome %q, want %q", d.Name(), name, got[name], outcome)
			}
		}
		if len(got) != len(want[d.Name()]) {
			t.Errorf("%s: terminals %v, want %v", d.Name(), got, want[d.Name()])
		}
	}
}

// The roast's range is merge-base(base, head): the run's base branch, not
// origin/HEAD, so a repo with no origin can be roasted.
func TestRoastRangeFromBaseParam(t *testing.T) {
	pre := findState(t, wf.Inspect(Roast().Def()), "RoastPreFlight")
	if !slices.ContainsFunc(pre.Observes, func(o string) bool {
		return strings.HasPrefix(o, "git.merge_base") && strings.Contains(o, `a="{base}"`) && strings.Contains(o, `b="{head}"`)
	}) || slices.ContainsFunc(pre.Observes, func(o string) bool { return strings.Contains(o, "origin/HEAD") }) {
		t.Errorf("RoastPreFlight observes %v, want git.merge_base of {base} and {head}", pre.Observes)
	}
}

func TestSlug(t *testing.T) {
	for in, want := range map[string]string{
		"Add a tiny calculator":     "add-a-tiny-calculator",
		"  --Fix: crash on N/A!":    "fix-crash-on-n-a",
		"sw-9dr":                    "sw-9dr",
		"main..feature/x":           "main-feature-x",
		"":                          "run",
		"¡¿!":                       "run",
		strings.Repeat("word ", 20): "word-word-word-word-word-word-word-word",
		"Ünïcode café 42":           "n-code-caf-42",
	} {
		if got := Slug(in); got != want {
			t.Errorf("Slug(%q) = %q, want %q", in, got, want)
		}
		if len(Slug(in)) > slugMax {
			t.Errorf("Slug(%q) is longer than %d", in, slugMax)
		}
	}
}

func gitRepo(t *testing.T, branch string) string {
	t.Helper()
	return preflightReadyRepo(t, branch)
}

func registration(t *testing.T, name string) wf.Registration {
	t.Helper()
	for _, r := range Registrations() {
		if r.Def.Name() == name {
			return r
		}
	}
	t.Fatalf("no registration %s", name)
	return wf.Registration{}
}

// derive runs `run` of the entry through the named binary's CLI and returns
// the params it journaled (or the refusal).
func derive(t *testing.T, ws string, entry string, params ...string) (map[string]string, int, string) {
	t.Helper()
	state := t.TempDir()
	cfg := wf.MainConfig{Adapters: wf.NewAdapters(), Binary: "super", Defs: []wf.Registration{registration(t, entry)}}
	args := []string{"run", entry, "--state-dir", state, "--workspace", ws, "--harness", "claude"}
	for _, p := range params {
		args = append(args, "--param", p)
	}
	var out, er bytes.Buffer
	if code := wf.CLI(cfg, args, &out, &er); code != 0 {
		return nil, code, er.String()
	}
	j := wf.FileJournal(state)
	run := wf.RunID(strings.TrimSpace(out.String()))
	unlock, err := j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	recs, err := j.Records(run)
	if err != nil || len(recs) == 0 {
		t.Fatalf("records of %s: %v", run, err)
	}
	var d wf.RunStartedData
	if err := json.Unmarshal(recs[0].Data, &d); err != nil {
		t.Fatal(err)
	}
	return d.Params, 0, ""
}

// buildVersion is the plugin.json version of this checkout.
func buildVersion(t *testing.T) string {
	t.Helper()
	bc, ok := Build()
	if !ok {
		t.Fatal("no build checkout")
	}
	v, err := checkoutVersion(bc.SkillsDir)
	if err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEntryParamDerivation(t *testing.T) {
	ws := gitRepo(t, "trunk")
	gitIn(t, ws, "branch", "main") // the override cases name base=main; the git-authority preflight reads that ref
	stamp := regexp.MustCompile(`^[a-z0-9-]+-\d{8}T\d{6}$`)
	for _, c := range []struct {
		name, entry string
		params      []string
		want        map[string]string
		refuse      string // the refusal names this, with exit 2
	}{
		{name: "superauto defaults", entry: EntrySuperAuto, params: []string{"goal=Add a calculator", "suite-command=go test ./..."},
			want: map[string]string{"slug": "add-a-calculator", "repo": ".", "base": "trunk", "tools": "subagents",
				"skillVersion": buildVersion(t), "pluginRepo": DefaultPluginRepo, "pluginRef": "v" + buildVersion(t),
				"upstream-repo": DefaultUpstreamRepo, SuiteParam: "go test ./..."}},
		{name: "superauto overrides", entry: EntrySuperAuto, params: []string{"goal=g", "suite-command=c", "slug=mine", "base=main", "runTag=t1", "tools=workflow"},
			want: map[string]string{"slug": "mine", "base": "main", "runTag": "t1", "tools": "workflow"}},
		{name: "superauto alias", entry: EntrySuperAuto, params: []string{"goal=g", "sweepCommand=c"}, want: map[string]string{SuiteParam: "c"}},
		{name: "superauto without suite", entry: EntrySuperAuto, params: []string{"goal=g"}, refuse: "requires --param suite-command=<cmd>"},
		{name: "superauto without goal", entry: EntrySuperAuto, params: []string{"suite-command=c"}, refuse: "requires --param goal=<text>"},
		{name: "supercode", entry: EntrySuperCode, params: []string{"epic=sw-9dr", "suite-command=c"},
			want: map[string]string{"slug": "sw-9dr", "goal": "Execute epic sw-9dr", "base": "trunk"}},
		{name: "supercode without suite", entry: EntrySuperCode, params: []string{"epic=e"}, refuse: "requires --param suite-command=<cmd>"},
		{name: "superdesign", entry: EntrySuperDesign, params: []string{"goal=Design the thing"},
			want: map[string]string{"slug": "design-the-thing", "base": "trunk"}},
		{name: "superroast pr range", entry: EntrySuperRoast, params: []string{"mode=pr", "target=main..feat/x"},
			want: map[string]string{"slug": "main-feat-x", "base": "main"}},
		{name: "superroast pr branch", entry: EntrySuperRoast, params: []string{"mode=pr", "target=feat/x"},
			want: map[string]string{"slug": "feat-x", "base": "trunk"}},
		{name: "superroast design", entry: EntrySuperRoast, params: []string{"mode=design", "target=docs/spec.md"},
			want: map[string]string{"slug": "docs-spec-md", "base": "trunk"}},
		{name: "superroast without target", entry: EntrySuperRoast, params: []string{"mode=pr"}, refuse: "requires --param target="},
	} {
		t.Run(c.name, func(t *testing.T) {
			got, code, er := derive(t, ws, c.entry, c.params...)
			if c.refuse != "" {
				if code != 2 || !strings.Contains(er, c.refuse) {
					t.Fatalf("exit %d, stderr %q; want exit 2 naming %q", code, er, c.refuse)
				}
				return
			}
			if code != 0 {
				t.Fatalf("exit %d: %s", code, er)
			}
			for k, v := range c.want {
				if got[k] != v {
					t.Errorf("%s = %q, want %q", k, got[k], v)
				}
			}
			if _, pinned := c.want["runTag"]; !pinned && !stamp.MatchString(got["runTag"]) {
				t.Errorf("runTag %q is not <slug>-<yyyymmddThhmmss> of slug %q", got["runTag"], got["slug"])
			} else if !pinned && !strings.HasPrefix(got["runTag"], got["slug"]+"-") {
				t.Errorf("runTag %q does not start with the slug %q", got["runTag"], got["slug"])
			}
		})
	}
}

// Off a branch (detached HEAD) the base cannot be derived: run says so and
// names the param.
func TestBaseNotDerivableWhenDetached(t *testing.T) {
	ws := gitRepo(t, "main")
	if out, err := exec.Command("git", "-C", ws, "checkout", "-q", "--detach").CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	_, code, er := derive(t, ws, EntrySuperDesign, "goal=g")
	if code != 2 || !strings.Contains(er, "cannot derive base (pass --param base=<branch>)") {
		t.Errorf("exit %d, stderr %q", code, er)
	}
}

func TestRunTagFormat(t *testing.T) {
	rc := wf.RunContext{Params: map[string]string{"slug": "s"}, Now: time.Date(2026, 11, 8, 13, 4, 5, 0, time.UTC)}
	if got, _ := deriveRunTag(rc); got != "s-20261108T130405" {
		t.Errorf("runTag = %q", got)
	}
}

func TestRegistrationsOrder(t *testing.T) {
	var names []string
	for _, r := range Registrations() {
		names = append(names, r.Def.Name())
		if r.DefaultOptions != DefaultOptions() {
			t.Errorf("%s: default options %v", r.Def.Name(), r.DefaultOptions)
		}
	}
	if want := []string{EntrySuperAuto, EntrySuperCode, EntrySuperDesign, EntrySuperRoast}; !slices.Equal(names, want) {
		t.Errorf("registrations %v, want %v (superauto first: the default entry)", names, want)
	}
	if !DefaultOptions().Autonomous || DefaultOptions().SkipPlanRoast || DefaultOptions().SkipCodeRoast {
		t.Errorf("default options %+v, want autonomous with both roasts on", DefaultOptions())
	}
}

// roastInputSpawned drives the superroast entry over the fake roast child and
// returns the RoastInput the Roast Sub was spawned with.
func roastInputSpawned(t *testing.T, params map[string]string) RoastInput {
	t.Helper()
	w := newGateWorld()
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	tr := wftest.New(buildSuperRoast(fakeRoast()), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).
		Run(roastRound(Converged, 0, "docs/r.md"))
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalChildSpawned {
			continue
		}
		var d wf.ChildSpawnedData
		if err := json.Unmarshal(j.Data, &d); err != nil {
			t.Fatal(err)
		}
		var in RoastInput
		if err := json.Unmarshal(d.Input, &in); err != nil {
			t.Fatal(err)
		}
		return in
	}
	t.Fatalf("the Roast Sub never spawned; route %v", tr.Route())
	return RoastInput{}
}

// superroast mode=pr has no run behind its range: its round reads readiness
// from the range's diff, so the entry marks the input standalone and the
// round never visits RoastAssembleText (TestRoastStandalonePRSkipsAssembleText).
// Design mode and superauto's code roast leave the source empty (run-backed).
func TestSuperRoastPRSkipsAssembleText(t *testing.T) {
	base := map[string]string{"slug": "s", "base": "main", "workdir": ".", "integrationWorktree": ".", "records": "/records"}
	with := func(kv ...string) map[string]string {
		p := map[string]string{}
		for k, v := range base {
			p[k] = v
		}
		for i := 0; i+1 < len(kv); i += 2 {
			p[kv[i]] = kv[i+1]
		}
		return p
	}
	pr := roastInputSpawned(t, with("mode", "pr", "target", "main..feat/x"))
	if pr.Readiness != ReadinessStandalone || pr.Mode != ModePR {
		t.Errorf("superroast pr input = mode %q readiness %q, want pr/standalone", pr.Mode, pr.Readiness)
	}
	if roastRouteOf(pr.Mode, pr.Readiness) != RoutePRStandalone {
		t.Errorf("superroast pr routes %q", roastRouteOf(pr.Mode, pr.Readiness))
	}
	if pr.Profile != "" {
		t.Errorf("superroast without a profile param spawned profile %q", pr.Profile)
	}
	if got := roastInputSpawned(t, with("mode", "pr", "target", "main..feat/x", "profile", "internal tool")).Profile; got != "internal tool" {
		t.Errorf("superroast profile param reached the roast as %q, want %q", got, "internal tool")
	}
	design := roastInputSpawned(t, with("mode", "design", "target", "docs/spec.md"))
	if design.Readiness != "" || roastRouteOf(design.Mode, design.Readiness) != RouteDesign {
		t.Errorf("superroast design input readiness %q, route %q", design.Readiness, roastRouteOf(design.Mode, design.Readiness))
	}
}

// The entries head run.md with their own skill, first phase and, when known at
// creation, epic: the three argv of WriteRunMD after the legacy path. Only
// super-auto passes the fresh mode after them (its fresh path writes over a
// carried run.md); the entries keep the run.md a successor carries.
func TestEntriesRunMDHeaderArgs(t *testing.T) {
	for _, c := range []struct {
		def                      *wf.Def
		skill, phase, epic, mode string
	}{
		{SuperCode(), "super-code", "code", "{epic}", ""},
		{SuperDesign(), "super-design", "design", "", ""},
		{Definition(), "super-auto", "design", "", "fresh"},
	} {
		var write wf.StateView
		for _, s := range wf.Inspect(c.def).States {
			if s.Name == "WriteRunMD" {
				write = s
			}
		}
		argv := write.Argv
		if c.mode != "" {
			if len(argv) == 0 || argv[len(argv)-1] != c.mode {
				t.Errorf("%s: WriteRunMD argv ends %v, want mode %q", c.def.Name(), argv, c.mode)
				continue
			}
			argv = argv[:len(argv)-1]
		}
		n := len(argv)
		if n < 3 || argv[n-3] != c.skill || argv[n-2] != c.phase || argv[n-1] != c.epic {
			t.Errorf("%s: WriteRunMD argv ends %v, want %q %q %q", c.def.Name(), write.Argv, c.skill, c.phase, c.epic)
		}
	}
}

// designExitEffects drives the superdesign entry over a design child that
// reports the given result, and returns the shell effects the exit edge ran,
// each as its argv.
func designExitEffects(t *testing.T, res DesignResult) (route []string, argvs [][]string) {
	t.Helper()
	w := newGateWorld()
	wftest.Exit(w, 0, "bash", "-c", runMDCreateScript)
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
	assetsRoot := skillsRootDir(t)
	params := harnessParams(t)
	params["repo"] = "."
	params["goal"] = "design it"
	params["tools"] = "native"
	params["planOneShot"] = "false"
	params["skipPlanRoast"] = "false"
	params["skipCodeRoast"] = "false"
	params["autonomous"] = "true"
	tr := wftest.New(buildSuperDesign(fakeDesign()), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).
		Run(wftest.Resume(), wftest.SubmitAt("fakeDesignRun", res))
	seen := false
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalEffectIntent {
			continue
		}
		var d wf.EffectIntentData
		if err := json.Unmarshal(j.Data, &d); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(d.Effect.Key, "run-field/"+params["slug"]+"/epic/") && !strings.HasPrefix(d.Effect.Key, "design-status/") {
			continue
		}
		seen = true
		raw, _ := json.Marshal(d.Effect.Args)
		var a struct{ Argv []string }
		if err := json.Unmarshal(raw, &a); err != nil || len(a.Argv) == 0 {
			t.Fatalf("effect %s args %s carry no argv", d.Effect.Key, raw)
		}
		argvs = append(argvs, a.Argv)
	}
	if !seen {
		t.Fatalf("no epic effect journaled; route %v", tr.Route())
	}
	return tr.Route(), argvs
}

// A design run records the epic it filed in run.md and in the terminal status
// JSON, on every exit: the e2e r3 design run stopped with an epic and left
// neither record.
func TestDesignRunRecordsEpicIDOnEveryExit(t *testing.T) {
	needBash(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	for _, c := range []struct {
		outcome DesignOutcome
		want    string
	}{
		{DesignReadyOutcome, "ready"}, {DesignReviewOutcome, "review"},
		{DesignCappedBlockingOutcome, "capped-blocking"}, {DesignStoppedOutcome, "stopped"},
	} {
		t.Run(c.want, func(t *testing.T) {
			_, argvs := designExitEffects(t, DesignResult{Outcome: c.outcome, EpicID: "hb3-cc3"})
			if len(argvs) != 2 {
				t.Fatalf("%d epic effects, want run.md field and status JSON: %v", len(argvs), argvs)
			}
			records := t.TempDir()
			runMD := filepath.Join(records, "run.md")
			if err := os.WriteFile(runMD, []byte("phase: design\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			// Run the journaled commands for real, with their path arguments
			// pointed at the temp records root.
			for _, argv := range argvs {
				argv = slices.Clone(argv)
				for i, a := range argv {
					if strings.HasPrefix(a, "/records/") {
						argv[i] = filepath.Join(records, strings.TrimPrefix(a, "/records/"))
					}
				}
				if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
					t.Fatalf("%v: %v\n%s", argv, err, out)
				}
			}
			md, _ := os.ReadFile(runMD)
			if !strings.Contains(string(md), "epic: hb3-cc3\n") || !strings.Contains(string(md), "phase: design\n") {
				t.Errorf("run.md = %q, want epic: hb3-cc3 beside the phase", md)
			}
			var st struct{ Epic, Outcome string }
			b, err := os.ReadFile(filepath.Join(records, DesignStatusPath))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(b, &st); err != nil || st.Epic != "hb3-cc3" || st.Outcome != c.want {
				t.Errorf("%s = %s (%v), want epic hb3-cc3 outcome %s", DesignStatusPath, b, err, c.want)
			}
		})
	}
}

// A superdesign run whose promotion review hits its third ISSUES stops with the
// cause and the open findings in design-status.json. The entry's own exit
// effects are executed from the journal, in order: the promo-stop effect writes
// the record the design-status effect folds in.
func TestSuperDesignPromoIssuesStopFoldsIntoStatus(t *testing.T) {
	needBash(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	w := designWorld()
	wftest.Exit(w, 0, "bash", "-c", runMDCreateScript)
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
	assetsRoot := skillsRootFor(t)
	params := harnessParams(t)
	params["repo"] = "."
	params["goal"] = "design it"
	params["planOneShot"] = "false"
	params["tools"] = "native"
	params["skipPlanRoast"] = "false"
	params["skipCodeRoast"] = "false"
	params["autonomous"] = "true"
	steps := append([]wftest.Step{wftest.Resume()}, promoIssuesSteps()...)
	steps = append(steps, wftest.SubmitAt("PromoRepair", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"t1 lacks a spec"}}),
		wftest.SubmitAt("PromoRepair", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"t1 lacks a spec", "t2 has no AC"}}))
	tr := wftest.New(buildSuperDesign(Design()), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)

	records := t.TempDir()
	var ran []string
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalEffectIntent {
			continue
		}
		var d wf.EffectIntentData
		if err := json.Unmarshal(j.Data, &d); err != nil {
			t.Fatal(err)
		}
		if !strings.HasPrefix(d.Effect.Key, "promo-stop/") && !strings.HasPrefix(d.Effect.Key, "design-status/") {
			continue
		}
		raw, _ := json.Marshal(d.Effect.Args)
		var a struct {
			Argv  []string
			Stdin string
		}
		if err := json.Unmarshal(raw, &a); err != nil || len(a.Argv) == 0 {
			t.Fatalf("effect %s args %s carry no argv", d.Effect.Key, raw)
		}
		for i, s := range a.Argv {
			if strings.HasPrefix(s, "/records/") {
				a.Argv[i] = filepath.Join(records, strings.TrimPrefix(s, "/records/"))
			}
		}
		cmd := exec.Command(a.Argv[0], a.Argv[1:]...)
		cmd.Stdin = strings.NewReader(a.Stdin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", a.Argv, err, out)
		}
		ran = append(ran, strings.SplitN(d.Effect.Key, "/", 2)[0])
	}
	if !slices.Equal(ran, []string{"promo-stop", "design-status"}) {
		t.Fatalf("exit effects ran %v, want promo-stop then design-status; terminal %q route %v", ran, tr.Terminal(), tr.Route())
	}
	b, err := os.ReadFile(filepath.Join(records, DesignStatusPath))
	if err != nil {
		t.Fatal(err)
	}
	var st struct {
		Epic, Outcome, Cause string
		Issues               []string
	}
	if err := json.Unmarshal(b, &st); err != nil || st.Epic != "e1" || st.Outcome != "stopped" || st.Cause != promoIssuesStopCause ||
		!slices.Equal(st.Issues, []string{"t1 lacks a spec", "t2 has no AC"}) {
		t.Errorf("%s = %s (%v), want stopped with cause %q and both open findings", DesignStatusPath, b, err, promoIssuesStopCause)
	}
}

// Every terminal of an entry with an epic yields EntryResult.
func TestEntriesWithAnEpicYieldIt(t *testing.T) {
	for _, d := range []*wf.Def{SuperCode(), SuperDesign(), Definition()} {
		n := 0
		for _, s := range wf.Inspect(d).States {
			if s.Kind != "terminal" {
				continue
			}
			n++
			if !strings.HasSuffix(s.Result, "EntryResult") {
				t.Errorf("%s: terminal %s yields %q, want EntryResult", d.Name(), s.Name, s.Result)
			}
		}
		if n == 0 {
			t.Errorf("%s: no terminals", d.Name())
		}
	}
}

// entryParamsFor are the run params of a standalone entry run in the test world.
func entryParamsFor(t *testing.T) map[string]string {
	params := standaloneEntryParams(t)
	params["epic"] = "E1"
	return params
}

// endedResult is the EntryResult journaled at run_ended.
func endedResult(t *testing.T, tr *wftest.Trace) EntryResult {
	t.Helper()
	ended := records(tr, wf.JournalRunEnded)
	if len(ended) != 1 {
		t.Fatalf("%d run_ended records, route %v", len(ended), tr.Route())
	}
	var data wf.RunEndedData
	if err := json.Unmarshal(ended[0].Data, &data); err != nil {
		t.Fatal(err)
	}
	var res EntryResult
	if err := json.Unmarshal(data.Result, &res); err != nil {
		t.Fatalf("run_ended result %q: %v", data.Result, err)
	}
	return res
}

func TestSuperCodeResultCarriesTheEpic(t *testing.T) {
	d := wf.New("capture-code")
	// A budget stop ends supercode without the report step; its result carries the epic.
	s := wf.NewTerminal[CodeBudget](d, wf.Stopped)
	wf.Yield(s, func(c wf.Ctx) CodeResult { return CodeResult{Outcome: CodeBudgetOutcome} })
	child := wf.Typed[CodeInput, CodeResult](d)
	w := newGateWorld()
	wftest.Exit(w, 0, "bash", "-c", runMDCreateScript)
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
	tr := wftest.New(buildSuperCode(child, Finish()), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(entryParamsFor(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(wftest.Resume())
	if got := endedResult(t, tr); got.EpicID != "E1" {
		t.Errorf("supercode result %+v, want epic E1", got)
	}
}

func TestSuperDesignResultCarriesTheEpic(t *testing.T) {
	d := wf.New("capture-design")
	s := wf.NewTerminal[DesignReady](d, wf.Success)
	wf.Yield(s, func(c wf.Ctx) DesignResult { return DesignResult{Outcome: DesignReadyOutcome, EpicID: "E7"} })
	child := wf.Typed[DesignInput, DesignResult](d)
	w := newGateWorld()
	wftest.Exit(w, 0, "bash", "-c", runMDCreateScript)
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
	tr := wftest.New(buildSuperDesign(child), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(entryParamsFor(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(wftest.Resume())
	if tr.Terminal() != "Ready" {
		t.Fatalf("route %v", tr.Route())
	}
	if got := endedResult(t, tr); got.EpicID != "E7" {
		t.Errorf("superdesign result %+v, want epic E7", got)
	}
}

// superdesign writes the epic to run.md on the exits that follow decompose.
func TestSuperDesignWritesTheEpicToRunMD(t *testing.T) {
	for _, s := range wf.Inspect(SuperDesign()).States {
		if s.Name != "Design" {
			continue
		}
		withEpic := 0
		for _, e := range s.Edges {
			if slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.Contains(ef, "run-field") && strings.Contains(ef, "{epicId}") }) {
				withEpic++
			}
		}
		if withEpic != 4 {
			t.Errorf("%d Design exits write epic to run.md, want 4 (every exit, stopped included)", withEpic)
		}
		return
	}
	t.Fatal("no Design state")
}

func TestSuperAutoResultCarriesTheEpic(t *testing.T) {
	r := newTopRun(t)
	r.verdictClean(topReport1)
	tr := r.run(t, Options{Autonomous: true}, happySteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if got := endedResult(t, tr); got.EpicID != "E1" {
		t.Errorf("superauto result %+v, want epic E1", got)
	}
}

// ---------------------------------------------------------------- supercode report step

// superCodeStates is every state supercode declares at its own level: the
// prelude, Code, its terminals, spec D3's report step, and ReportEntryChecked,
// the edge check on ReportEntry's sweep-facts edge.
var superCodeStates = []string{
	"PreflightTracker", "Flags", "Workspace", "WriteRunMD", "CreateRunMD", "StopHard",
	"Code", "Drained", "Budget", "Outage", "Blocked", "Stalled",
	"FixGateCheck", "FixGated", "FixGate", "PunchItems", "LedgerItems", "ReviewRouteBack",
	"LedgerCheck", "FindingDecision", "LedgerKeep", "LedgerDecide", "LedgerFixerGated", "LedgerOnwardGated", "LedgerDecisionGated", "FileFixBeads", "FixWire", "ReenterCode",
	"FixGateRepair", "LedgerFixerGateRepair", "LedgerOnwardGateRepair", "LedgerDecisionGateRepair",
	"ReportEntry", "ReportStatusSnapshot", "ReportInputs", "ReportHead",
	"ReportRender", "Report", "Finish", "ReportStalled",
}

func superCodeEdgeTo(t *testing.T, s wf.StateView, to string) wf.EdgeView {
	t.Helper()
	for _, e := range s.Edges {
		if e.To == to {
			return e
		}
	}
	t.Fatalf("%s has no edge to %s: %+v", s.Name, to, s.Edges)
	return wf.EdgeView{}
}

// The report step declares exactly spec D3's states, none of the suite-running
// ones, and no setCodeBuckets effect; every drained route targets ReportEntry.
func TestSuperCodeReportStepGraph(t *testing.T) {
	v := wf.Inspect(SuperCode())
	var got []string
	for _, s := range v.States {
		got = append(got, s.Name)
	}
	slices.Sort(got)
	want := slices.Clone(superCodeStates)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("supercode states\n got %v\nwant %v", got, want)
	}
	for _, s := range v.States {
		if strings.HasPrefix(s.Name, "Sweep") || s.Name == "ReportSweep" || s.Name == "ReportMeasurementGate" ||
			s.Name == "ReportPairInvalidChecked" || s.Name == "ReportCollect" {
			t.Errorf("supercode declares %s, which runs or serves a second suite", s.Name)
		}
		for _, e := range s.Edges {
			for _, ef := range e.Effects {
				if strings.Contains(ef, "run-buckets") {
					t.Errorf("%s -> %s carries setCodeBuckets: %s", s.Name, e.To, ef)
				}
			}
		}
	}
	// Code's drained exit goes to the gate check; the gate check's ready, cap and
	// no-work routes, the gate's menu answer and FixLoop's no-work edge are the
	// routes into the report step.
	code := findState(t, v, "Code")
	if e := superCodeEdgeTo(t, code, "FixGateCheck"); !strings.Contains(e.Label, "drained") {
		t.Errorf("Code -> FixGateCheck label %q", e.Label)
	}
	for _, s := range v.States {
		if s.Name == "ReportEntry" {
			continue
		}
		for _, e := range s.Edges {
			// LedgerOnwardGated is the graph gate behind the site-4 ledger exit's
			// onward edge, and LedgerOnwardGateRepair its repair.
			if e.To == "ReportEntry" && !slices.Contains([]string{"FixGateCheck", "FixGate", "FileFixBeads", "LedgerOnwardGated", "LedgerOnwardGateRepair"}, s.Name) {
				t.Errorf("%s routes into ReportEntry", s.Name)
			}
		}
	}
	// ReportEntry's one edge carries the sweep line and the report phase.
	entry := findState(t, v, "ReportEntry")
	e := superCodeEdgeTo(t, entry, "ReportStatusSnapshot")
	if !slices.ContainsFunc(e.Effects, func(s string) bool { return strings.Contains(s, "key=sweep-facts/") }) ||
		!slices.ContainsFunc(e.Effects, func(s string) bool { return strings.Contains(s, "key=run-phase/{slug}/report") }) {
		t.Errorf("ReportEntry edge effects %v lack sweep-facts or the report phase", e.Effects)
	}
	if e.Optional || blockedRoute(entry) != "ReportStalled" {
		t.Errorf("ReportEntry's edge fails open (optional %v, blocked route %q), want a failure to stall", e.Optional, blockedRoute(entry))
	}
	// The chain, in order, ending at Finish; every failure stalls through ReportStalled.
	chain := []string{"ReportEntry", "ReportStatusSnapshot", "ReportInputs",
		"ReportHead", "ReportRender", "Report", "Finish"}
	for i := 0; i+1 < len(chain); i++ {
		superCodeEdgeTo(t, findState(t, v, chain[i]), chain[i+1])
	}
	for _, n := range []string{"ReportEntry", "ReportInputs", "ReportHead", "ReportRender", "Report"} {
		superCodeEdgeTo(t, findState(t, v, n), "ReportStalled")
	}
	for _, n := range []string{"ReportInputs", "ReportRender"} {
		if got := blockedRoute(findState(t, v, n)); got != "ReportStalled" {
			t.Errorf("%s blocked route %q, want ReportStalled", n, got)
		}
	}
	superCodeEdgeTo(t, findState(t, v, "ReportStalled"), "Stalled")
}

// superCodeReportWorld scripts a supercode run from a drained Code to the
// finish menu: the report observations, the finish world and the real
// report-status over a real run.md that Code's snapshot and the ReportEntry
// edge write for real.
type superCodeReportWorld struct {
	world   *wftest.World
	params  map[string]string
	runMD   string
	skills  string
	applied []wf.ExternalEffect
	// treeStub and bdListOut are the bodies of the epic-tree and bd stubs the real
	// epicTreeBeadsScript runs against; the defaults print the epic id first, then its children.
	treeStub  string
	bdListOut string
}

const (
	scReportWT  = ".worktrees/super-auto/s1"
	scReportTip = "3f9c2e1"
)

func newSuperCodeReportWorld(t *testing.T, result CodeResult) *superCodeReportWorld {
	t.Helper()
	r := &superCodeReportWorld{world: newGateWorld(), params: standaloneEntryParams(t)}
	r.params["skillVersion"], r.params["upstream-repo"] = "6.8", "o/r"
	r.skills = skillsRootDir(t)
	prompt := filepath.Join(r.skills, "upstream-feedback", "analyst-prompt.md")
	if err := os.MkdirAll(filepath.Dir(prompt), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(prompt, []byte("prompt"), 0o644); err != nil {
		t.Fatal(err)
	}
	w := r.world
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	noLedgerYet(w, "/records", scReportWT, scReportTip)
	wftest.Set(w, git.RevParse("/wt", "HEAD"), scReportTip) // the finish's worktree
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
	wftest.Set(w, git.Head(scReportWT), scReportTip)
	wftest.Set(w, shell.Observe(shell.Run("cat", "/records/"+statusFileName).In(scReportWT)), shell.Result{Stdout: "{}"})
	wftest.Set(w, bd.ListByLabel("sp:E1"), []bd.Issue{{ID: "T1", Title: "parser", Status: bd.Closed}, {ID: "T2", Title: "wiring", Status: bd.Open}})
	// The report lists the epic's tree by parent-child links, not the sp: label: T0 is
	// a hand-made child that carries no sp:E1 label, so only the tree observation sees it.
	// The real script runs (see OnRead below) against an epic-tree that prints the epic
	// id first, and a bd list holding the epic closed, as acceptance closes it.
	r.treeStub = "printf 'E1\\nT0\\nT1\\nT2\\n'"
	r.bdListOut = `[{"id":"E1","title":"the epic","status":"closed"},{"id":"T0","title":"scaffold","status":"closed"},{"id":"T1","title":"parser","status":"closed"},{"id":"T2","title":"wiring","status":"open"},{"id":"X9","title":"elsewhere","status":"closed"}]`
	wftest.Set(w, shell.Observe(shell.Run("printf", "%s", "/records").In(scReportWT)), shell.Result{Stdout: "/records"})
	wftest.Set(w, shell.Observe(shell.Run("git", "log", "--format=%H %s", "main.."+scReportTip).In(scReportWT)), shell.Result{Stdout: reportLog})
	wftest.Set(w, shell.Observe(shell.Run(append([]string{"git", "diff", "--stat=4096,4000", "main.." + scReportTip, "--", "."}, reviewPathspec()...)...).In(scReportWT)), shell.Result{Stdout: reportStat})
	// The finish: the report exists, the worktree is clean, the suite receipt is green.
	wftest.Set(w, fsx.Exists("/records/"+ReportPath), true)
	wftest.Set(w, fsx.Exists(scReportWT), true)
	wftest.Set(w, git.Status(scReportWT), git.StatusResult{Clean: true})
	wftest.Set(w, shell.Observe(shell.Run("cat", "/records/run.md")), shell.Result{Stdout: "phase: report\n"})
	feedbackSourcesAre(w, scReportWT, "/records", nil)
	wftest.Set(w, shell.Observe(shell.Run("bash", r.skills+"/super-code/scripts/stop-run-processes", "--check", scReportWT).In(".")), shell.Result{})
	id := testIdentity("abc")
	b, _ := json.Marshal(wf.RunResult{Stdout: greenMeasurement(id)})
	wftest.Set(w, shell.Observe(shell.Run("cat", "/records/suite-receipt.json").In(scReportWT)), shell.Result{Stdout: string(b)})
	ib, _ := json.Marshal(id)
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", suiteIdentityScript+`dir=$1; capture; exit 0`, "suite-identity", "/records").In(scReportWT)), shell.Result{Stdout: string(ib)})

	// The real run.md: Code's snapshot of this result, then (when the ReportEntry
	// edge applies) its sweep-facts effect; report-status reads it for real.
	dir := t.TempDir()
	r.runMD = filepath.Join(dir, "run.md")
	if err := os.WriteFile(r.runMD, []byte("flags: skipPlanRoast=false skipCodeRoast=false\nphase: report\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	applyCodeSnapshot(t, dir, filepath.Join(dir, "progress.md"), result)
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		r.applied = append(r.applied, e)
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if len(argv) == 6 && argv[3] == "sweep-facts" {
			argv[4] = r.runMD
			if out, err := exec.Command(argv[0], argv[1:]...).CombinedOutput(); err != nil {
				t.Errorf("sweep-facts effect: %v\n%s", err, out)
			}
		}
	})
	status := filepath.Join(realRoot(t), "super-auto", "scripts", "report-status")
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		var argv []string
		raw, _ := json.Marshal(d.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if d.Adapter == "shell" && len(argv) == 6 && argv[3] == "epic-tree-beads" {
			return r.runTreeScript(t, argv), true
		}
		if d.Adapter != "shell" || len(argv) < 5 || !strings.HasSuffix(argv[1], "/super-auto/scripts/report-status") || argv[3] != "--tip" {
			return nil, false
		}
		out, err := exec.Command("bash", status, r.runMD, "--tip", argv[4]).CombinedOutput()
		res := shell.Result{Stdout: string(out)}
		if err != nil {
			res.Exit = 1
		}
		b, _ := json.Marshal(res)
		return b, true
	})
	return r
}

// runTreeScript runs the real epicTreeBeadsScript with the world's epic-tree and bd stubs.
func (r *superCodeReportWorld) runTreeScript(t *testing.T, argv []string) json.RawMessage {
	t.Helper()
	dir := t.TempDir()
	tree := filepath.Join(dir, "epic-tree")
	for path, body := range map[string]string{tree: r.treeStub + "\n", filepath.Join(dir, "bd"): "cat <<'EOF'\n" + r.bdListOut + "\nEOF\n"} {
		if err := os.WriteFile(path, []byte("#!/usr/bin/env bash\n"+body), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "-c", argv[2], argv[3], tree, argv[5])

	cmd.Env = append(os.Environ(), "PATH="+dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	var stdout, stderr strings.Builder
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	res := shell.Result{}
	if err := cmd.Run(); err != nil {
		res.Exit = 1
	}
	res.Stdout, res.Stderr = stdout.String(), stderr.String()
	b, _ := json.Marshal(res)
	return b
}

func (r *superCodeReportWorld) run(t *testing.T, opts Options, result CodeResult, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	isolate(t)
	d := wf.New("capture-code")
	s := wf.NewTerminal[CodeDrained](d, wf.Success)
	wf.Yield(s, func(wf.Ctx) CodeResult { return result })
	child := wf.Typed[CodeInput, CodeResult](d)
	return wftest.New(buildSuperCode(child, Finish()), wftest.WithOptions(opts), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t)).Run(steps...)
}

func scMeasurement() *SuiteMeasurement {
	id := testIdentity(scReportTip)
	return &SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Status: "pass", Exit: 0, Tip: scReportTip, DurationMs: 10}
}

// scResult is a drained standalone result whose readiness was computed from the
// review and a suite green at suiteAt while the tree is at client1.
func scResult(review FinalReview, suiteAt string) CodeResult {
	review = ComputeReadiness(ReadinessSources{Review: review, Suite: SuiteGreen{Pass: true, After: suiteAt, Current: scReportTip}, NoCollection: true, FinishFollows: true})
	return CodeResult{Outcome: CodeDrainedOutcome, ReviewVerdict: verdictText(review), ReviewResult: &review, ReviewArg: "/records/final-review-code.md",
		Measurement: scMeasurement(), Sweep: "client1 pass", EpicID: "E1", InvocationID: "code"}
}

func scReportText(t *testing.T, r *superCodeReportWorld) string {
	t.Helper()
	for _, e := range r.applied {
		var argv []string
		raw, _ := json.Marshal(e.Args["argv"])
		_ = json.Unmarshal(raw, &argv)
		if n := len(argv); n >= 2 && argv[n-2] == "report" && argv[n-1] == "/records/"+ReportPath {
			b, err := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
			if err != nil {
				t.Fatal(err)
			}
			return string(b)
		}
	}
	t.Fatal("no effect wrote report.md")
	return ""
}

// finishInputOf is the FinishInput the Finish child was spawned with.
func finishInputOf(t *testing.T, tr *wftest.Trace) FinishInput {
	t.Helper()
	for _, rec := range records(tr, wf.JournalChildSpawned) {
		var sp wf.ChildSpawnedData
		if err := json.Unmarshal(rec.Data, &sp); err != nil {
			t.Fatal(err)
		}
		if sp.Def != "finish" {
			continue
		}
		var in FinishInput
		if err := json.Unmarshal(sp.Input, &in); err != nil {
			t.Fatal(err)
		}
		return in
	}
	t.Fatalf("Finish never spawned: %v", tr.Route())
	return FinishInput{}
}

func atMenu(tr *wftest.Trace) bool {
	r := tr.Route()
	return len(r) > 0 && strings.HasSuffix(r[len(r)-1], "finish/Menu") && tr.Terminal() == ""
}

func TestSuperCodeCleanRunEndsAtFinishMenu(t *testing.T) {
	result := scResult(cleanReview(), scReportTip)
	r := newSuperCodeReportWorld(t, result)
	tr := r.run(t, Options{Autonomous: true}, result, wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}))
	if !atMenu(tr) {
		t.Fatalf("clean autonomous run did not hand back at the finish menu: terminal %q route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "ReportEntry", "ReportStatusSnapshot", "ReportInputs",
		"ReportHead", "ReportRender", "Report", "Finish")
	for _, e := range wftest.Applied(r.world) {
		if e.Adapter == "git" && e.Op == "merge" {
			t.Errorf("an autonomous run merged: %+v", e)
		}
	}
	in := finishInputOf(t, tr)
	if in.Tip != scReportTip || in.Phase != PhaseReport || !in.Review.Ready || !reflect.DeepEqual(in.Review, *result.ReviewResult) ||
		!in.Outermost || in.EpicID != "E1" || in.WorktreePath != scReportWT || in.Branch != "super-auto/s1" || in.BaseBranch != "main" ||
		!in.Options.Autonomous || !in.RequireLandedTip {
		t.Errorf("FinishInput = %+v", in)
	}
	// Autonomy never accepts: the run waits at the menu with the root open.
	if scRootClosed(r) {
		t.Error("an autonomous run closed the root before the finish menu")
	}
	text := scReportText(t, r)
	// A clean run's status line carries no recorded-nothing qualifier.
	first := strings.SplitN(text, "\n", 2)[0]
	if first != "status: clean" {
		t.Errorf("clean report opens with %q", first)
	}
	for _, want := range []string{"Ready to land. Acceptance: pending.", "Beads closed (2): T0, T1", "| suite | pass |", "| final review | ready (1 of 1 checks pass) |",
		"- sweep evidence: /records/" + strings.ReplaceAll(PlanWorkspacePath, "{epic}", "E1") + "/" + evidenceFile} {
		if !strings.Contains(text, want) {
			t.Errorf("report lacks %q:\n%s", want, text)
		}
	}
	// The edge wrote the stamped sweep line and the report phase, and the review line is Code's.
	run, _ := os.ReadFile(r.runMD)
	if !strings.Contains(string(run), "sweep: unified suite command: 1 passed, 0 failed, 0 errors @ "+scReportTip) || !strings.Contains(string(run), "review: ready") {
		t.Errorf("run.md codeBuckets:\n%s", run)
	}
	var phase bool
	for _, e := range r.applied {
		a := argvString(e)
		phase = phase || strings.Contains(a, " run-field phase report ")
	}
	if !phase {
		t.Error("ReportEntry's edge did not set phase report")
	}
}

// scRootClosed reports whether the run applied a bd close of the root epic.
func scRootClosed(r *superCodeReportWorld) bool {
	return slices.ContainsFunc(wftest.Applied(r.world), func(e wf.ExternalEffect) bool {
		return e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1"
	})
}

// The root closes only through finish's root gate (RootGateOf): the review is
// ready, the human answers merge or pr, the root is still close-eligible, and
// (RequireLandedTip) the landed tip is the reported tip. Every other case
// leaves it open, and the run's result carries the gate's root line.
func TestSuperCodeRootClosesOnlyOnAcceptedMenuAnswer(t *testing.T) {
	const moved = "9999999"
	for _, c := range []struct {
		name, answer, suiteAt, landed string // landed "" leaves the landed tip unreadable
		eligible                      string // "yes", "no", or "" (unreadable)
		fail                          string // "adapter.op" whose apply fails
		terminal                      string
		closed                        bool
		why                           string
	}{
		{"ready merge", "merge", scReportTip, scReportTip, "yes", "", "Drained", true, "closed: ready, acceptance accepted"},
		{"ready pr", "pr", scReportTip, scReportTip, "yes", "", "Drained", true, "closed: ready, acceptance accepted"},
		{"ready keep", "keep", scReportTip, scReportTip, "yes", "", "Drained", false, "open: acceptance pending: answer the finish menu"},
		{"ready discard", "discard", scReportTip, scReportTip, "yes", "", "Drained", false, "open: discarded: the root stays open"},
		{"not ready merge", "merge", "3f9c2e0", scReportTip, "yes", "", "Drained", false, "open: final review not ready: suite green at \"3f9c2e0\""},
		{"not ready pr", "pr", "3f9c2e0", scReportTip, "yes", "", "Drained", false, "open: final review not ready: suite green at \"3f9c2e0\""},
		{"not ready keep", "keep", "3f9c2e0", scReportTip, "yes", "", "Drained", false, "open: final review not ready: suite green at \"3f9c2e0\", not at the current tree \"3f9c2e1\"; acceptance pending"},
		{"ready merge, not close-eligible", "merge", scReportTip, scReportTip, "no", "", "Drained", false, "open: epic not close-eligible: open children"},
		{"ready pr, not close-eligible", "pr", scReportTip, scReportTip, "no", "", "Drained", false, "open: epic not close-eligible: open children"},
		{"ready merge, close-eligibility unreadable", "merge", scReportTip, scReportTip, "", "", "Drained", false, "open: close-eligible unreadable"},
		{"ready merge, tip moved", "merge", scReportTip, moved, "yes", "", "Drained", false, "open: tip moved: reported " + scReportTip + ", landed " + moved},
		{"ready pr, tip moved", "pr", scReportTip, moved, "yes", "", "Drained", false, "open: tip moved: reported " + scReportTip},
		{"ready merge, tip unreadable", "merge", scReportTip, "", "yes", "", "Drained", false, "open: landed tip unavailable"},
		{"ready merge, root close fails", "merge", scReportTip, scReportTip, "yes", "bd.close", "Stalled", false, "open: finish stalled (root close failed)"},
		{"ready merge, merge fails", "merge", scReportTip, scReportTip, "yes", "git.merge", "Stalled", false, "open: finish stalled (merged did not complete)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			result := scResult(cleanReview(), c.suiteAt)
			r := newSuperCodeReportWorld(t, result)
			// Merge and discard remove the worktree ({worktree} is /wt) before the cleanup facts.
			wftest.Set(r.world, fsx.Exists("/wt"), false)
			wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-code/scripts/stop-run-processes", "--check", "/wt").In(".")), shell.Result{})
			// The branch tip the landing observes, and the live close-eligible frontier.
			if c.landed != "" {
				wftest.Set(r.world, git.RevParse("/wt", "refs/heads/super-auto/s1"), c.landed)
			}
			switch c.eligible {
			case "yes":
				wftest.Set(r.world, bd.CloseEligible("E1"), []string{"E1"})
			case "no":
				wftest.Set(r.world, bd.CloseEligible("E1"), []string{"other"})
			}
			if adapter, op, ok := strings.Cut(c.fail, "."); ok {
				wftest.FailApply(r.world, adapter, op, c.fail+" unavailable")
			}
			steps := []wftest.Step{wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}), wftest.AnswerAt("finish/Menu", c.answer)}
			if c.answer == "discard" {
				steps = append(steps, wftest.AnswerAt("finish/ConfirmDiscard", "discard"))
			}
			tr := r.run(t, Options{Autonomous: true}, result, steps...)
			if tr.Terminal() != c.terminal {
				t.Fatalf("terminal %q, want %q; route %v", tr.Terminal(), c.terminal, tr.Route())
			}
			if c.fail == "" {
				if got := scRootClosed(r); got != c.closed {
					t.Errorf("root closed %v, want %v; route %v", got, c.closed, tr.Route())
				}
				// The close-root edge stops on a failed bd close, so a closed root
				// went RootAcceptance -> ClearMarker without stalling.
				if c.closed && (!routeHas(tr, "ClearMarker") || routeHas(tr, "FinishStalled")) {
					t.Errorf("closed root did not leave RootAcceptance for ClearMarker: %v", tr.Route())
				}
			}
			if got := endedResult(t, tr); got.EpicID != "E1" || !strings.HasPrefix(got.RootAcceptance, c.why) {
				t.Errorf("result %+v, want root acceptance %q", got, c.why)
			}
		})
	}
}

func TestSuperCodeInteractiveCleanRunAlsoStopsAtMenu(t *testing.T) {
	result := scResult(cleanReview(), scReportTip)
	r := newSuperCodeReportWorld(t, result)
	tr := r.run(t, Options{}, result, wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}), wftest.AnswerAt("finish/FeedbackGate", "skip"))
	if !atMenu(tr) {
		t.Fatalf("interactive run: terminal %q route %v", tr.Terminal(), tr.Route())
	}
}

// A not-ready drained run: report-status's own qualifier on the status line, the
// "Not ready." verdict with the reasons, the findings in Open issues and Needs
// your decision, the epic left open, and no roast-report pointer.
func TestSuperCodeNotReadyReport(t *testing.T) {
	review := cleanReview()
	review.Findings = []ReviewFinding{
		{Severity: SeverityShouldFix, Path: "go/a.go", Title: "off by one", Detail: "d"},
		{Severity: SeverityBlocking, Path: "go/b.go", Title: "drops errors", Detail: "d"},
		{Severity: SeverityNit, Path: "go/c.go", Title: "naming", Detail: "d"},
	}
	result := scResult(review, scReportTip)
	if result.ReviewResult.Ready || len(result.ReviewResult.ReadyReasons) != 2 {
		t.Fatalf("fixture readiness: %+v", result.ReviewResult)
	}
	r := newSuperCodeReportWorld(t, result)
	tr := r.run(t, Options{Autonomous: true}, result, wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}))
	if !atMenu(tr) {
		t.Fatalf("not-ready run did not hand back at the finish menu: terminal %q route %v", tr.Terminal(), tr.Route())
	}
	text := scReportText(t, r)
	first := strings.SplitN(text, "\n", 2)[0]
	if !strings.HasPrefix(first, "status: ") || !strings.Contains(first, "final review: not ready (") {
		t.Errorf("status line %q lacks report-status's not-ready qualifier", first)
	}
	section := func(heading string) string {
		_, rest, _ := strings.Cut(text, "## "+heading+"\n")
		body, _, _ := strings.Cut(rest, "\n## ")
		return body
	}
	verdict := section("Verdict")
	if !strings.Contains(verdict, "Not ready.") || !strings.Contains(verdict, "Should-fix finding unresolved: off by one (go/a.go)") ||
		!strings.Contains(verdict, "Blocking finding unresolved: drops errors (go/b.go)") {
		t.Errorf("Verdict lacks the not-ready reasons:\n%s", verdict)
	}
	for _, want := range []string{"Should-fix: off by one (go/a.go)", "Blocking: drops errors (go/b.go)"} {
		if !strings.Contains(section("Open issues"), want) {
			t.Errorf("Open issues lack %q:\n%s", want, section("Open issues"))
		}
	}
	decision := section("Needs your decision")
	for _, want := range []string{"The epic stays open", "Should-fix: off by one (go/a.go)", "Blocking: drops errors (go/b.go)"} {
		if !strings.Contains(decision, want) {
			t.Errorf("Needs your decision lacks %q:\n%s", want, decision)
		}
	}
	if strings.Contains(decision, "naming") {
		t.Errorf("a Minor finding needs no decision:\n%s", decision)
	}
	if strings.Contains(text, "roast report") {
		t.Errorf("a supercode report points at a roast report:\n%s", text)
	}
	// The epic is left open and the review bucket equals the readiness verdict.
	for _, e := range wftest.Applied(r.world) {
		if e.Adapter == "bd" && e.Op == "close" {
			t.Errorf("a not-ready run closed a bead: %+v", e)
		}
	}
	run, _ := os.ReadFile(r.runMD)
	if want := "review: " + verdictText(*result.ReviewResult); !strings.Contains(string(run), want) {
		t.Errorf("run.md review bucket lacks %q:\n%s", want, run)
	}
	if in := finishInputOf(t, tr); in.Review.Ready || !reflect.DeepEqual(in.Review, *result.ReviewResult) || in.Phase != PhaseReport || in.Tip != scReportTip {
		t.Errorf("FinishInput = %+v", in)
	}
}

// A stale-suite-only not-ready run (nothing to file) reports the same way.
func TestSuperCodeStaleSuiteNotReadyStatusLine(t *testing.T) {
	result := scResult(cleanReview(), "3f9c2e0")
	r := newSuperCodeReportWorld(t, result)
	tr := r.run(t, Options{Autonomous: true}, result, wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}))
	if !atMenu(tr) {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	first := strings.SplitN(scReportText(t, r), "\n", 2)[0]
	if !strings.Contains(first, "final review: not ready (suite green at") {
		t.Errorf("status line %q", first)
	}
}

// An unreadable report input or a failed render stalls through ReportStalled.
func TestSuperCodeReportFailureStalls(t *testing.T) {
	for _, c := range []struct {
		name string
		fail func(r *superCodeReportWorld)
		at   string
	}{
		{"head", func(r *superCodeReportWorld) { wftest.Unavailable(r.world, git.Head(scReportWT)) }, "ReportHead"},
		{"tree-exit", func(r *superCodeReportWorld) { r.treeStub = "exit 4" }, "ReportRender"},
		{"tree-json", func(r *superCodeReportWorld) { r.bdListOut = "not json" }, "ReportRender"},
		{"render", func(r *superCodeReportWorld) {
			wftest.Set(r.world, shell.Observe(shell.Run("printf", "%s", "/records").In(scReportWT)), shell.Result{Exit: 2, Stderr: "no records"})
		}, "ReportRender"},
	} {
		t.Run(c.name, func(t *testing.T) {
			result := scResult(cleanReview(), scReportTip)
			r := newSuperCodeReportWorld(t, result)
			c.fail(r)
			tr := r.run(t, Options{Autonomous: true}, result, wftest.Resume())
			if tr.Terminal() != "Stalled" || !routeHas(tr, c.at) || !routeHas(tr, "ReportStalled") || routeHas(tr, "Finish") {
				t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
			}
		})
	}
}

// The standalone super-code report lists each degraded record of its status
// snapshot under Friction (loud-failures D1).
func TestSuperCodeReportCarriesFriction(t *testing.T) {
	result := scResult(cleanReview(), scReportTip)
	r := newSuperCodeReportWorld(t, result)
	wftest.Set(r.world, shell.Observe(shell.Run("cat", "/records/"+statusFileName).In(scReportWT)), shell.Result{Stdout: degradedStatusDoc()})
	r.run(t, Options{Autonomous: true}, result, wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}))
	if text := scReportText(t, r); !strings.Contains(text, "## Friction\n") || !strings.Contains(text, degradedReportLine) {
		t.Errorf("report lacks the Friction section and its line:\n%s", text)
	}
}
