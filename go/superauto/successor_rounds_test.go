package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// carriedRoundsScript reads the highest carried code-roast round from the
// report names alone: numerically, ignoring other modes, slugs and the round
// files beside the reports.
func TestCarriedRoundsScript(t *testing.T) {
	dir := t.TempDir()
	for _, f := range []string{"demo-roast-pr-1.md", "demo-roast-pr-2.md", "demo-roast-pr-10.md", "demo-roast-pr-11.report.json",
		"demo-roast-pr-12-punch-list.txt", "demo-roast-design-30.md", "other-roast-pr-40.md", "run.md"} {
		if err := os.WriteFile(filepath.Join(dir, f), nil, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	run := func(d string) string {
		out, err := exec.Command("bash", "-c", carriedRoundsScript, "carried-rounds", d+"/", "demo").Output()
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
}

// Two successive re-roasts across a successor chain: a run whose records
// carry its predecessor's code-roast rounds 1 and 2 numbers its own first round
// 3 (iteration and cap move together, so the roast's cap check is unchanged),
// while its own round budget (the CapThrashTest MaxVisits over roastCodeRound)
// is spent from zero.
func TestSuccessorNumbersRoundsAfterCarriedOnes(t *testing.T) {
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", "/records/", "demo")), shell.Result{Stdout: "2 /records/demo-roast-pr-2.md\n"})
	r.verdictClean(topReport1)
	tr := r.run(t, Options{Autonomous: true}, append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	var in RoastInput
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "RoastCode" {
			var spawn struct {
				Input RoastInput `json:"input"`
			}
			_ = json.Unmarshal(j.Data, &spawn)
			in = spawn.Input
		}
	}
	// Its first round's prior is the carried round's report: a round past 1
	// always has one (assemble-args refuses one without).
	if in.Iteration != 3 || in.Cap != 2+3 || in.Prior.Path != "/records/demo-roast-pr-2.md" {
		t.Errorf("code roast input iteration %d cap %d prior %q, want 3, 5 and the carried round-2 report", in.Iteration, in.Cap, in.Prior.Path)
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
	// The per-run round cap (CapThrashTest MaxVisits over roastCodeRound) is
	// untouched by the base: TestCapDispatchCounts pins it.
}
