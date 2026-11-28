package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// carriedRoundsScript reads the highest carried code-roast round from the
// report names alone: numerically, ignoring other modes, slugs and the round
// files beside the reports.
func TestCarriedRoundsScript(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, f := range []string{"demo-roast-pr-1.md", "demo-roast-pr-2.md", "demo-roast-pr-10.md", "demo-roast-pr-11.report.json",
		"demo-roast-pr-12-punch-list.json", "demo-roast-design-30.md", "other-roast-pr-40.md", "run.md"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(d string) string {
		out, err := exec.Command("bash", "-c", carriedRoundsScript, "carried-rounds", d, "demo", "pr").Output()
		if err != nil {
			t.Fatal(err)
		}
		return strings.TrimSpace(string(out))
	}
	if n, path := parseCarriedRounds(run(dir)); n != 10 || path != dir+"/demo-roast-pr-10.md" {
		t.Errorf("carried rounds %d %q, want 10 and its report", n, path)
	}
	if got := run(filepath.Join(dir, "absent")); got != "" {
		t.Errorf("an absent records dir printed %q", got)
	}
	// spw-666: the design roast's rounds, from its own report names.
	design, err := exec.Command("bash", "-c", carriedRoundsScript, "carried-rounds", dir, "demo", "design").Output()
	if err != nil {
		t.Fatal(err)
	}
	if n, path := parseCarriedRounds(string(design)); n != 30 || path != dir+"/demo-roast-design-30.md" {
		t.Errorf("carried design rounds %d %q, want 30 and its report", n, path)
	}
}

// Two successive re-roasts across a successor chain: a run whose records
// carry its predecessor's code-roast rounds 1 and 2 numbers its own first round
// 3, while its own depth schedule (over roastCodeRound) is spent from zero: its
// first round has fix rounds left, so it is not capped.
func TestSuccessorNumbersRoundsAfterCarriedOnes(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", "/records", "demo", "pr")), shell.Result{Stdout: "2 /records/demo-roast-pr-2.md\n"})
	r.verdictClean(topReport1)
	tr := r.run(t, Options{Autonomous: true}, append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var in durableRoastInput
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "RoastCode" {
			var spawn struct {
				Input durableRoastInput `json:"input"`
			}
			_ = json.Unmarshal(j.Data, &spawn)
			in = spawn.Input
		}
	}
	// Its first round's prior is the carried round's report: a round past 1
	// always has one (assemble-args refuses one without).
	if in.Iteration != 3 || in.Cap != 0 || externalFixturePath(t, in.Prior.Path) != "/records/demo-roast-pr-2.md" {
		t.Errorf("code roast input iteration %d cap %d prior %q, want 3, no cap and the carried round-2 report", in.Iteration, in.Cap, in.Prior.Path)
	}
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalAccepted && j.State == "RoundArg" {
			var acc struct {
				Output reportsOut `json:"Output"`
			}
			_ = json.Unmarshal(j.Data, &acc)
			if acc.Output.Round != 3 || len(acc.Output.Pairs) != 1 || !strings.HasPrefix(acc.Output.Pairs[0], "3=") {
				t.Errorf("RoundArg %+v, want round 3 and the pair 3=<report>", acc.Output)
			}
		}
	}
	// The depth schedule counts this run's rounds only (codeScheduleOf over
	// roastCodeRound), untouched by the base.
}

// spw-666: a design-stalled successor re-enters design and re-roasts after
// its predecessor's design rounds. A run whose records carry design rounds 1
// and 2 hands super-design RoundBase 2 and the round-2 report; its first
// design roast is round 3 (iteration and cap move together), with the
// carried report as its prior, so no {slug}-roast-design-<N> file is reused.
func TestSuccessorNumbersDesignRoundsAfterCarriedOnes(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", "/records", "demo", "design")), shell.Result{Stdout: "2 /records/demo-roast-design-2.md\n"})
	r.verdictClean(topReport1)
	tr := r.run(t, Options{Autonomous: true}, append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}, reportSteps()...)...)
	var din struct {
		RoundBase     int             `json:"roundBase"`
		CarriedReport json.RawMessage `json:"carriedReport"`
	}
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "Design" {
			var spawn struct {
				Input struct {
					RoundBase     int             `json:"roundBase"`
					CarriedReport json.RawMessage `json:"carriedReport"`
				} `json:"input"`
			}
			_ = json.Unmarshal(j.Data, &spawn)
			din = spawn.Input
		}
	}
	if din.RoundBase != 2 || externalFixturePath(t, din.CarriedReport) != "/records/demo-roast-design-2.md" {
		t.Fatalf("design input round base %d, carried %q; want 2 and the round-2 report", din.RoundBase, din.CarriedReport)
	}

	// Inside super-design: the first design roast is round 3, with the
	// carried report as its prior.
	d := wf.New("design-base-harness")
	opts := wf.Options[Options](d)
	sub := wf.NewSub[harnessRun](d, buildDesign(fakeRoast()), func(c wf.Ctx) DesignInput {
		return DesignInput{Options: wf.OptionsOf(c, opts), IntegrationWorktree: "/wt", RoundBase: 2, CarriedReport: "/records/demo-roast-design-2.md"}
	})
	ready := wf.NewTerminal[DesignReady](d, wf.Success)
	review := wf.NewTerminal[DesignReview](d, wf.Success)
	capped := wf.NewTerminal[DesignCappedBlocking](d, wf.Stopped)
	stopped := wf.NewTerminal[DesignStopped](d, wf.Stopped)
	sub.Exits(wf.OnExit[DesignReady](sub.To(ready, "ready")), wf.OnExit[DesignReview](sub.To(review, "design review")),
		wf.OnExit[DesignCappedBlocking](sub.To(capped, "capped")), wf.OnExit[DesignStopped](sub.To(stopped, "stopped")), wf.OnExit[DesignBaselineStopped](sub.To(stopped, "stopped")))
	steps := append(designThroughCoverage(),
		roastRound(Converged, 0, "/records/demo-roast-design-3.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}),
	)
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"}
	dt := wftest.New(d, wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params),
		wftest.WithWorld(designWorld(bd.Issue{ID: "l1"})), wftest.WithTB(t)).Run(steps...)
	var rin durableRoastInput
	for _, j := range dt.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "DesignRoast" {
			var spawn struct {
				Input durableRoastInput `json:"input"`
			}
			_ = json.Unmarshal(j.Data, &spawn)
			rin = spawn.Input
		}
	}
	// The cap follows the depth schedule, not the round number: the
	// successor's first round has its fix rounds ahead (no cap).
	if rin.Iteration != 3 || rin.Cap != 0 || externalFixturePath(t, rin.Prior.Path) != "/records/demo-roast-design-2.md" {
		t.Errorf("design roast input iteration %d cap %d prior %q, want 3, no cap and the carried round-2 report (route %v)", rin.Iteration, rin.Cap, rin.Prior.Path, dt.Route())
	}
}

// These simulations pin /records outside their workspace. Journal references
// therefore retain explicit external ownership rather than a plain path string.
type durableRoastInput struct {
	Iteration int                            `json:"round"`
	Cap       int                            `json:"cap"`
	Prior     struct{ Path json.RawMessage } `json:"prior"`
}

func externalFixturePath(t *testing.T, raw json.RawMessage) string {
	t.Helper()
	var value struct {
		Path struct {
			Base string `json:"base"`
			Path string `json:"path"`
		} `json:"$wf.path"`
	}
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatal(err)
	}
	if value.Path.Base != "external" {
		t.Fatalf("expected explicitly pinned fixture path: %s", raw)
	}
	return value.Path.Path
}
