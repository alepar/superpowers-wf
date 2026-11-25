package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// suiteOutput is a suite script's stdout: the runner's last line, then the
// measurement line with status (pass or fail).
func suiteOutput(status, last string) string {
	exit := 0
	if status != "pass" {
		exit = 1
	}
	m, _ := json.Marshal(SuiteMeasurement{Command: "go test ./...", Exit: exit, Status: status, DurationMs: 1500, Tip: "abcdef0123456789"})
	return last + "\n" + suiteMeasurementPrefix + string(m) + "\n"
}

// roundSuiteRun runs one round that merges t1, with the round suite printing
// stdout and the epic's beads as tree; params overrides harnessParams.
func roundSuiteRun(t *testing.T, stdout string, tree []bd.Issue, params map[string]string) (*wftest.Trace, *wftest.World) {
	t.Helper()
	return roundSuiteRunWith(t, stdout, tree, params, nil, nil)
}

// roundSuiteRunWith is roundSuiteRun with setup applied to the world and
// between run after the task's steps, before Finish.
func roundSuiteRunWith(t *testing.T, stdout string, tree []bd.Issue, params map[string]string, setup func(*wftest.World), between []wftest.Step) (*wftest.Trace, *wftest.World) {
	t.Helper()
	w := newGateWorld()
	if setup != nil {
		setup(w)
	}
	newTracker(w, trackedBead{ID: "t1"})
	wftest.Stdout(w, stdout, "bash", "-c", suiteScript, "suite")
	receipt, _ := json.Marshal(wf.RunResult{Exit: 1, Stdout: stdout})
	// The receipt the red edge wrote, as RoundSuiteRed reads it (bound: the
	// records dir and the integration worktree).
	wftest.Set(w, shell.Observe(shell.Run("cat", "/records/suite-receipt.json").In("/wt")), shell.Result{Stdout: string(receipt)})
	wftest.Set(w, bd.ListByLabel("sp:E1"), tree)
	assetsRoot := skillsRootDir(t)
	p := harnessParams(t)
	p["workdir"] = "/wt" // what super-auto's P5 or the standalone entry binds: the integration worktree
	// The tracker repair's prompt, which the code harness's skills root lacks.
	repair := filepath.Join(assetsRoot, "super-design", "tracker-repair-prompt.md")
	if err := os.MkdirAll(filepath.Dir(repair), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(repair, []byte("Repair the tree the tracker refused: [TRACKER_REFUSAL]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	for k, v := range params {
		p[k] = v
	}
	steps := append(append(taskScript(headH1), between...), finishScript()...)
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(assetsRoot), wftest.WithParams(p), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(steps...)
	return tr, w
}

// decided fails t unless RoundSuiteRed ran and decided: no degraded record
// (a fallback that went on without reading the receipt or the tree).
func decided(t *testing.T, tr *wftest.Trace) {
	t.Helper()
	ran := false
	for _, r := range tr.Journal() {
		if r.State != "RoundSuiteRed" {
			continue
		}
		ran = true
		if r.Kind == wf.JournalDegraded {
			t.Fatalf("RoundSuiteRed fell back: %s", r.Data)
		}
	}
	if !ran {
		t.Fatal("RoundSuiteRed did not run")
	}
}

// fixBeads are the fix beads the run created.
func fixBeads(w *wftest.World) []bd.Issue {
	var out []bd.Issue
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "bd" || e.Op != "create" {
			continue
		}
		raw, _ := json.Marshal(e.Args["issue"])
		var is bd.Issue
		if json.Unmarshal(raw, &is) == nil && slices.Contains(is.Labels, kindLabel(kindFix)) {
			out = append(out, is)
		}
	}
	return out
}

// B6: a round that merged is measured, keyed by its round; green goes on.
func TestRoundSuiteGreenGoesOn(t *testing.T) {
	t.Parallel()
	tr, w := roundSuiteRun(t, suiteOutput("pass", "ok all"), nil, nil)
	if tr.Terminal() != "harnessDrained" || !routed(tr, "super-code/RoundSuite") {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if beads := fixBeads(w); len(beads) != 0 {
		t.Fatalf("a green suite filed %v", beads)
	}
	keyed := false
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalEffectIntent && r.State == "RoundSuite" && strings.Contains(string(r.Data), "suite/") && strings.Contains(string(r.Data), "/round/1") {
			keyed = true
		}
	}
	if !keyed {
		t.Fatal("the round suite's effect is not keyed by its round")
	}
}

// A red round suite files one sp-kind:fix bead under the epic, keyed by the
// round, and the run goes on; braces in the output never bind.
func TestRoundSuiteRedFilesAFixBead(t *testing.T) {
	t.Parallel()
	tr, w := roundSuiteRun(t, suiteOutput("fail", "FAIL TestParser {not_a_binding}"), nil, nil)
	decided(t, tr)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	beads := fixBeads(w)
	if len(beads) != 1 {
		t.Fatalf("fix beads %v, want one", beads)
	}
	b := beads[0]
	if b.Title != "Round suite red after round 1" || b.Parent != "E1" || !slices.Contains(b.Labels, "sp:E1") ||
		!strings.Contains(b.Description, "abcdef0") || !strings.Contains(b.Description, "FAIL TestParser {not_a_binding}") {
		t.Fatalf("fix bead %+v", b)
	}
}

// While a fix bead is open a red suite files nothing more.
func TestRoundSuiteRedWithAnOpenFixBeadFilesNothing(t *testing.T) {
	t.Parallel()
	open := bd.Issue{ID: "E1.9", Title: "Round suite red after round 0", Labels: []string{"sp:E1", kindLabel(kindFix)}, Status: bd.Open}
	tr, w := roundSuiteRun(t, suiteOutput("fail", "FAIL TestParser"), []bd.Issue{open}, nil)
	decided(t, tr)
	if beads := fixBeads(w); len(beads) != 0 || tr.Terminal() != "harnessDrained" {
		t.Fatalf("fix beads %v, terminal %q", beads, tr.Terminal())
	}
}

// A fix bead the tracker refuses goes through the tracker repair (graph-gate
// E2) and RoundSuiteRed files it again on the repaired tree.
func TestRoundSuiteRefusedFixBeadIsRepaired(t *testing.T) {
	t.Parallel()
	refused := false
	setup := func(w *wftest.World) {
		wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
			if e.Adapter == "bd" && e.Op == "create" && strings.Contains(fmt.Sprint(e.Args), roundSuiteTitle) && !refused {
				refused = true
				return "bd create: exit 1: Error: parent E1 is closed"
			}
			return ""
		})
	}
	tr, w := roundSuiteRunWith(t, suiteOutput("fail", "FAIL TestParser"), nil, nil, setup,
		[]wftest.Step{wftest.SubmitAt("RoundSuiteTrackerRepair", gateRepairOut{Summary: "reopened the epic"})})
	if !refused || tr.Terminal() != "harnessDrained" {
		t.Fatalf("refused %v, terminal %q, route %v", refused, tr.Terminal(), tr.Route())
	}
	at := 0
	for _, want := range []string{"RoundSuiteRed", "RoundSuiteTrackerRepair", "RoundSuiteRed"} {
		i := slices.Index(tr.Route()[at:], "super-code/"+want)
		if i < 0 {
			t.Fatalf("route lacks %s in order: %v", want, tr.Route())
		}
		at += i + 1
	}
	// The world lists the refused write and the repaired one: the same keyed
	// create, written again.
	if beads := fixBeads(w); len(beads) != 2 || beads[0].Title != beads[1].Title {
		t.Fatalf("fix beads %v, want the refused create and the same one after the repair", beads)
	}
}

// With no suite command the round is not measured.
func TestRoundSuiteSkippedWithoutACommand(t *testing.T) {
	t.Parallel()
	tr, _ := roundSuiteRun(t, "", nil, map[string]string{SuiteParam: ""})
	if routed(tr, "super-code/RoundSuite") || !routed(tr, "super-code/RoundSuiteGate") {
		t.Fatalf("route %v, want the gate and no suite", tr.Route())
	}
}

// The decision judges each measured round on its own: red right after the
// red that filed the fix escalates whether the bead is open or was closed
// (the reviewer's repro); a green round in between resets it, and with the
// bead still open files nothing more.
func TestRoundSuiteRedDecision(t *testing.T) {
	t.Parallel()
	r := wf.RunResult{Exit: 1, Stdout: suiteOutput("fail", "FAIL TestParser")}
	fix := bd.Issue{ID: "E1.9", Title: "Round suite red after round 1", Labels: []string{kindLabel(kindFix)}, Status: bd.Open}
	first := decideRoundSuiteRed(r, nil, roundSuiteRedOut{}, 1)
	if first.Action != roundSuiteFile || first.Tip != "abcdef0" || first.Measured != 1 {
		t.Fatalf("first red = %+v", first)
	}
	for _, status := range []bd.Status{bd.Open, bd.Closed} {
		fix.Status = status
		if next := decideRoundSuiteRed(r, []bd.Issue{fix}, first, 2); next.Action != roundSuiteEscalate {
			t.Fatalf("red right after the filing red, bead %s = %+v, want escalate", status, next)
		}
	}
	// Measured round 2 was green: round 3's red is judged on its own.
	fix.Status = bd.Open
	if after := decideRoundSuiteRed(r, []bd.Issue{fix}, first, 3); after.Action != roundSuiteOpen || after.BeadID != "E1.9" {
		t.Fatalf("red after a green round with the bead open = %+v, want open", after)
	}
	fix.Status = bd.Closed
	if after := decideRoundSuiteRed(r, []bd.Issue{fix}, first, 3); after.Action != roundSuiteFile {
		t.Fatalf("red after a green round with the bead closed = %+v, want file", after)
	}
	// An open bead noted on round 3 and red again on round 4 escalates.
	open := decideRoundSuiteRed(r, []bd.Issue{{ID: "E1.9", Title: "Round suite red after round 1", Labels: []string{kindLabel(kindFix)}, Status: bd.Open}}, first, 3)
	if again := decideRoundSuiteRed(r, nil, open, 4); again.Action != roundSuiteEscalate {
		t.Fatalf("red right after an open-bead red = %+v, want escalate", again)
	}
}
