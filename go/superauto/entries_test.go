package superauto

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func entryDefs() []*wf.Def { return []*wf.Def{SuperCode(), SuperDesign(), SuperRoast()} }

// The entries pass the checks superauto passes: lint, render, every external
// edge effect checked, and every step after Workspace resolved in the run tree.
func TestEntriesLintAndCheckEdges(t *testing.T) {
	for _, d := range entryDefs() {
		if ps := d.Lint(); len(ps) != 0 {
			t.Errorf("%s: lint problems: %v", d.Name(), ps)
		}
		if d.Render() == "" || d.Mermaid() == "" || d.Hash() == "" {
			t.Errorf("%s: empty render, mermaid or hash", d.Name())
		}
		v := wf.Inspect(d)
		for _, s := range v.States {
			for _, e := range s.Edges {
				var target wf.StateView
				for _, c := range v.States {
					if c.Name == e.To {
						target = c
					}
				}
				if isEdgeCheck(target) || target.ChecksEdge {
					continue
				}
				for _, ef := range externals(e) {
					if !leftUnchecked(ef) {
						t.Errorf("%s: %s carries %.80q and nothing checks it", d.Name(), edgeKey(v.Name, s, e), ef)
					}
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
	w := wftest.NewWorld()
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	tr := wftest.New(buildSuperRoast(fakeRoast()), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).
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
	design := roastInputSpawned(t, with("mode", "design", "target", "docs/spec.md"))
	if design.Readiness != "" || roastRouteOf(design.Mode, design.Readiness) != RouteDesign {
		t.Errorf("superroast design input readiness %q, route %q", design.Readiness, roastRouteOf(design.Mode, design.Readiness))
	}
}

// The entries head run.md with their own skill and first phase.
func TestEntriesRunMDHeaderArgs(t *testing.T) {
	for _, c := range []struct {
		def          *wf.Def
		skill, phase string
	}{{SuperCode(), "super-code", "code"}, {SuperDesign(), "super-auto", "design"}} {
		var write wf.StateView
		for _, s := range wf.Inspect(c.def).States {
			if s.Name == "WriteRunMD" {
				write = s
			}
		}
		n := len(write.Argv)
		if n < 2 || write.Argv[n-2] != c.skill || write.Argv[n-1] != c.phase {
			t.Errorf("%s: WriteRunMD argv ends %v, want %q %q", c.def.Name(), write.Argv, c.skill, c.phase)
		}
	}
}

// designExitEffects drives the superdesign entry over a design child that
// reports the given result, and returns the shell effects the exit edge ran,
// each as its argv.
func designExitEffects(t *testing.T, res DesignResult) (route []string, argvs [][]string) {
	t.Helper()
	w := wftest.NewWorld()
	wftest.Exit(w, 0, "bash", "-c", runMDCreateScript)
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "base")
	params := harnessParams(t)
	params["repo"] = "."
	params["goal"] = "design it"
	params["tools"] = "native"
	params["planOneShot"] = "false"
	params["skipPlanRoast"] = "false"
	params["skipCodeRoast"] = "false"
	params["autonomous"] = "true"
	tr := wftest.New(buildSuperDesign(fakeDesign()), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).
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
	params := harnessParams(t)
	params["repo"] = "."
	params["goal"] = "design it"
	params["planOneShot"] = "false"
	params["tools"] = "native"
	params["skillsRoot"] = skillsRootFor(t)
	params["skipPlanRoast"] = "false"
	params["skipCodeRoast"] = "false"
	params["autonomous"] = "true"
	steps := append([]wftest.Step{wftest.Resume()}, promoIssuesSteps()...)
	steps = append(steps, wftest.SubmitAt("PromoRepair", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"t1 lacks a spec"}}),
		wftest.SubmitAt("PromoRepair", designPlan{EpicID: "e1"}),
		wftest.SubmitAt("PromoReview", promoOut{Status: promoIssues, Issues: []string{"t1 lacks a spec", "t2 has no AC"}}))
	tr := wftest.New(buildSuperDesign(Design()), wftest.WithOptions(Options{Autonomous: true}), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)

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
