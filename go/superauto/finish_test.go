package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func finishState(t *testing.T, name string) wf.StateView {
	t.Helper()
	for _, s := range wf.Inspect(Finish().Def()).States {
		if s.Name == name {
			return s
		}
	}
	t.Fatalf("no state %s", name)
	return wf.StateView{}
}

func edgeLabels(s wf.StateView) []string {
	var out []string
	for _, e := range s.Edges {
		out = append(out, e.Label)
	}
	return out
}

func TestFinishLintsAndRenders(t *testing.T) {
	d := Finish().Def()
	if d.Name() != "finish" {
		t.Errorf("def name %q", d.Name())
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Fatalf("lint problems: %v", ps)
	}
	out := d.Render()
	for _, want := range []string{"Menu", "reserved", "FeedbackGate", "ConfirmDiscard"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
}

func TestMergeGateReserved(t *testing.T) {
	if r := finishState(t, "Menu").Reservation; r != "reserved" {
		t.Errorf("Menu reservation %q", r)
	}
	for _, p := range wf.Inspect(Finish().Def()).Policy {
		if p.Gate == "Menu" || p.Gate == "ConfirmDiscard" {
			t.Errorf("reserved gate %s has a policy rule", p.Gate)
		}
	}
}

func TestCleanupFactsRouted(t *testing.T) {
	var all []string
	for _, n := range []string{"CleanupStop", "CleanupRemove", "DiscardRemove"} {
		all = append(all, edgeLabels(finishState(t, n))...)
	}
	for _, want := range []string{"task-retained", "resource-retained", "process-unknown", "process-survived", "verified-clear"} {
		if !slices.Contains(all, want) {
			t.Errorf("no cleanup edge labelled %s in %v", want, all)
		}
	}
	// fail closed: the only edges into a removal state come from CleanupStop's
	// verified-stopped exit.
	for _, s := range wf.Inspect(Finish().Def()).States {
		for _, e := range s.Edges {
			if (e.To == "CleanupRemove" || e.To == "DiscardRemove") && s.Name != "CleanupStop" {
				t.Errorf("%s -> %s bypasses stop verification", s.Name, e.To)
			}
		}
	}
}

func TestDiscardNeedsTypedConfirm(t *testing.T) {
	c := finishState(t, "ConfirmDiscard")
	if c.Reservation != "reserved" {
		t.Errorf("ConfirmDiscard reservation %q", c.Reservation)
	}
	if c.Cases == nil || !slices.ContainsFunc(c.Cases.Cases, func(x [2]string) bool { return x[0] == "discard" }) {
		t.Errorf("ConfirmDiscard answers lack discard: %+v", c.Cases)
	}
	for _, x := range c.Cases.Cases {
		if x[0] == "other" && x[1] != "not-confirmed" {
			t.Errorf("other answer routes %q", x[1])
		}
	}
	for _, s := range wf.Inspect(Finish().Def()).States {
		for _, e := range s.Edges {
			if e.To == "Discard" && s.Name != "ConfirmDiscard" {
				t.Errorf("%s reaches Discard without confirmation", s.Name)
			}
		}
	}
}

func TestFeedbackOutermostOnly(t *testing.T) {
	for _, s := range wf.Inspect(Finish().Def()).States {
		for _, e := range s.Edges {
			if e.To == "FeedbackFacts" && (s.Name != "FeedbackScope" || e.Label != "outermost") {
				t.Errorf("%s -%s-> FeedbackFacts", s.Name, e.Label)
			}
			if e.To == "UpstreamFeedback" && s.Name != "FeedbackFacts" {
				t.Errorf("%s -%s-> UpstreamFeedback", s.Name, e.Label)
			}
		}
	}
	sc := finishState(t, "FeedbackScope")
	if sc.Cases == nil || sc.Cases.Enum != "outermost" {
		t.Fatalf("scope cases %+v", sc.Cases)
	}
	var park *wf.PolicyView
	v := wf.Inspect(Finish().Def())
	for i, p := range v.Policy {
		if p.Gate == "FeedbackGate" {
			park = &v.Policy[i]
		}
	}
	if park == nil || park.Answer != "park" || park.Park == "" || !strings.Contains(park.When, "Autonomous=true") {
		t.Errorf("feedback policy rule %+v", park)
	}
	if r := finishState(t, "FeedbackGate").Reservation; r != "policy-answerable" {
		t.Errorf("FeedbackGate reservation %q", r)
	}
}

// ---------------------------------------------------------------- engine tests

// Finish harness terminals, one per finish outcome.
type (
	finishBind       struct{}
	finishRun        struct{}
	finishHMerged    struct{}
	finishHPR        struct{}
	finishHKept      struct{}
	finishHHandedOff struct{}
	finishHDiscarded struct{}
	finishHStalled   struct{}
)

type finishBound struct {
	Workdir string `json:"workdir"`
}

// finishHarness runs Finish() as a Sub of a one-state parent, the way the top
// level does, mapping each finish outcome to a terminal of the harness.
// finishHarness hands Finish a ready review, so the root gate rests on the
// menu answer alone.
func finishHarness(outermost bool) *wf.Def { return finishHarnessWith(outermost, readyReview) }

// finishHarnessWith runs Finish with the computed review its caller hands over.
func finishHarnessWith(outermost bool, review FinalReview) *wf.Def {
	h := wf.New("finish-harness")
	wf.Options[Options](h) // the finish child reads the run's options (autonomy)
	// The top level binds {workdir} at P5; the harness stands in for it.
	bind := wf.NewCompute[finishBind, finishBound](h, func(wf.Ctx) (finishBound, error) { return finishBound{Workdir: "/wt"}, nil })
	sub := wf.NewSub[finishRun](h, Finish(), func(wf.Ctx) FinishInput {
		return FinishInput{
			Branch: "super-auto/demo", BaseBranch: "main", EpicID: "E1", WorktreePath: "/wt",
			Phase: PhaseReport, Tip: "abc123", Outermost: outermost, Review: review,
			Report: wf.Ref[FinalReport]{Path: "/records/report.md", Hash: "h1"},
		}
	})
	sub.Exits(
		wf.OnExit[FinishMerged](sub.To(wf.NewTerminal[finishHMerged](h, wf.Success), "merged")),
		wf.OnExit[FinishPR](sub.To(wf.NewTerminal[finishHPR](h, wf.Success), "pr")),
		wf.OnExit[FinishKept](sub.To(wf.NewTerminal[finishHKept](h, wf.Success), "kept")),
		wf.OnExit[FinishHandedOff](sub.To(wf.NewTerminal[finishHHandedOff](h, wf.Success), "handed-off")),
		wf.OnExit[FinishDiscarded](sub.To(wf.NewTerminal[finishHDiscarded](h, wf.Success), "discarded")),
		wf.OnExit[FinishStalled](sub.To(wf.NewTerminal[finishHStalled](h, wf.Stalled), "stalled")),
	)
	toSub := bind.To(sub, "worktree bound")
	bind.Route(func(finishBound, wf.Ctx) wf.Edge[finishBind] { return toSub }, toSub)
	return h
}

func finishParams(t *testing.T) map[string]string {
	return map[string]string{
		"records": "/records", SuiteParam: "go test ./...", "repo": "/main",
		"runTag": "t1", "coordinatorSource": "none: test run", "upstream-repo": "o/r", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "",
	}
}

// finishWorld answers gate I2 (a report that exists) and the cleanup facts of
// a clean worktree with every process stopped.
func finishWorld(sk string) *wftest.World {
	w := newGateWorld()
	noLedgerYet(w, "/records", "/wt", "abc123")
	wftest.Set(w, bd.ListByLabel("sp:E1"), []bd.Issue{})
	wftest.Set(w, fsx.Exists(rec(ReportPath)), true)
	wftest.Set(w, fsx.Exists("/wt"), true)
	wftest.Set(w, shell.Observe(shell.Run("bash", sk+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123").In("/wt")), shell.Result{Stdout: "status: clean\n"})
	wftest.Set(w, shell.Observe(shell.Run("cat", rec(RunMDPath))), shell.Result{Stdout: "phase: finish\n"})
	feedbackSourcesAre(w, "/wt", "/records", nil)
	wftest.Set(w, git.Status("/wt"), git.StatusResult{Clean: true})
	wftest.Set(w, shell.Observe(shell.Run("bash", sk+"/super-code/scripts/stop-run-processes", "--check", "/wt").In(".")), shell.Result{})
	wftest.Set(w, bd.CloseEligible("E1"), []string{"E1"})
	suiteReceiptIs(w, 0)
	return w
}

// feedbackSourcesAre answers the observations of the analyst's source files in
// the records root: every source whose name is in missing is absent (exit
// nonzero, as cat and the roast script report a missing file), the others hold
// "<source> text". status.json's "status text" is no snapshot, so it carries
// nothing into the friction log or the run metrics.
func feedbackSourcesAre(w *wftest.World, workdir, records string, missing map[string]bool) {
	answer := func(name string, obs wf.Observation[shell.Result], absentExit int) {
		if missing[name] {
			wftest.Set(w, obs, shell.Result{Exit: absentExit})
			return
		}
		wftest.Set(w, obs, shell.Result{Stdout: name + " text"})
	}
	answer("friction", shell.Observe(shell.Run("cat", records+"/"+feedbackFrictionPath)), 1)
	answer("ledger", shell.Observe(shell.Run("cat", records+"/"+FindingsPath)), 1)
	answer("metrics", shell.Observe(shell.Run("cat", records+"/"+feedbackMetricsPath)), 1)
	answer("roast", shell.Observe(shell.Run("bash", "-c", feedbackRoastScript, "feedback-roast", records).In(workdir)), 3)
	answer("graph", shell.Observe(shell.Run("cat", records+"/"+treeDumpPath)), 1)
	answer("status", shell.Observe(shell.Run("cat", records+"/"+statusFileName)), 1)
}

// suiteReceiptIs is the suite receipt in the finish world's records root: the
// suite step's own result as the receipt effect put it there. A zero or skipped
// exit carries the green measurement over the identity the world reports now.
func suiteReceiptIs(w *wftest.World, exit int) {
	id := testIdentity("abc")
	suiteReceiptWith(w, wf.RunResult{Exit: exit, Stdout: greenMeasurement(id)}, id)
}

func greenMeasurement(id SuiteIdentity) string {
	b, _ := json.Marshal(SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Exit: 0, Status: "pass", Tip: id.Client.Revision})
	return suiteMeasurementPrefix + string(b) + "\n"
}

func suiteReceiptWith(w *wftest.World, run wf.RunResult, current SuiteIdentity) {
	b, _ := json.Marshal(run)
	wftest.Set(w, shell.Observe(shell.Run("cat", "/records/suite-receipt.json").In("/wt")), shell.Result{Stdout: string(b)})
	ib, _ := json.Marshal(current)
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", suiteIdentityScript+`dir=$1; capture; exit 0`, "suite-identity", "/records").In("/wt")), shell.Result{Stdout: string(ib)})
}

func runFinish(t *testing.T, w *wftest.World, params map[string]string, assetsRoot string, outermost bool, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	return wftest.New(finishHarness(outermost), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
}

func appliedOps(w *wftest.World) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		out = append(out, e.Adapter+"."+e.Op)
	}
	return out
}

// A kept finish leaves the root open (acceptance pending), clears the marker
// and removes nothing: neither the merge nor the cleanup runs.
func TestFinishKept(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "coordinator"))
	if tr.Terminal() != "finishHKept" {
		t.Fatalf("terminal %q, want finishHKept; route %v", tr.Terminal(), tr.Route())
	}
	var closed, cleared bool
	for _, e := range wftest.Applied(w) {
		switch {
		case e.Adapter == "bd" && e.Op == "close":
			closed = e.Args["id"] == "E1"
		case e.Adapter == "git" && e.Op == "merge":
			t.Errorf("a kept finish merged: %v", e.Args)
		case e.Adapter == "shell":
			a := argvString(e)
			cleared = cleared || strings.Contains(a, "run-marker clear")
			if strings.Contains(a, "remove-task-worktree") {
				t.Errorf("a kept finish removed the worktree: %s", a)
			}
			if strings.Contains(a, "{") {
				t.Errorf("applied command carries an unbound placeholder: %q", a)
			}
		}
	}
	if closed || !cleared {
		t.Errorf("root closed %v, marker cleared %v; applied %v", closed, cleared, appliedOps(w))
	}
	assertRouteOrder(t, tr.Route(), "finish/FinishReady", "finish/VerifyTests", "finish/Menu", "finish/Keep", "finish/RootAcceptance", "finish/ClearMarker")
}

// A merge into the base is keyed and runs after the menu answer, then the
// stopped processes and the removal and the recorded cleanup facts precede the
// root close.
func TestFinishMerged(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "merge"))
	if tr.Terminal() != "finishHMerged" {
		t.Fatalf("terminal %q, want finishHMerged; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/Menu", "finish/Merge", "finish/CleanupStop", "finish/CleanupRemove", "finish/RecordCleanup", "finish/Disposition", "finish/RootAcceptance", "finish/ClearMarker")
	ops := appliedOps(w)
	mi, ci := slices.Index(ops, "git.merge"), slices.Index(ops, "bd.close")
	if mi < 0 || ci < 0 || mi > ci {
		t.Errorf("applied %v: want git.merge before bd.close", ops)
	}
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" && (e.Args["commit"] != "super-auto/demo" || e.Args["worktree"] != "/main" && e.Args["dir"] != "/main") {
			t.Errorf("git.merge args %v, want branch super-auto/demo into /main", e.Args)
		}
	}
}

// shellDirs maps each applied shell command's script name (the argv element
// after bash, or the program) to the directory it ran in.
func shellDirs(w *wftest.World) map[string]string {
	out := map[string]string{}
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "shell" {
			continue
		}
		a := argvString(e)
		dir, _ := e.Args["dir"].(string)
		for _, name := range []string{"stop-run-processes", "remove-task-worktree", "run-field root", "run-marker clear", "go test"} {
			if strings.Contains(a, name) {
				out[name] = dir
			}
		}
	}
	return out
}

// The suite and the steps after the menu run in the integration worktree while
// it exists; stopping and removing it are base-checkout operations.
func TestFinishStepsFollowTheWorktree(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	if tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "coordinator")); tr.Terminal() != "finishHKept" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	got := shellDirs(w)
	for _, name := range []string{"go test", "run-field root", "run-marker clear"} {
		if got[name] != "/wt" {
			t.Errorf("%s ran in %q, want the kept worktree /wt (all: %v)", name, got[name], got)
		}
	}
}

// Once cleanup removed the worktree, the steps after it run in the base
// checkout, steered by the Workdir the cleanup facts carry.
func TestFinishAfterRemovalRunsInTheBase(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Set(w, fsx.Exists("/wt"), false) // removed: git.Status must not be read
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "merge"))
	if tr.Terminal() != "finishHMerged" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	got := shellDirs(w)
	for name, want := range map[string]string{
		"go test": "/wt", "stop-run-processes": ".", "remove-task-worktree": ".",
		"run-field root": ".", "run-marker clear": ".",
	} {
		if got[name] != want {
			t.Errorf("%s ran in %q, want %q (all: %v)", name, got[name], want, got)
		}
	}
	var facts CleanupFacts
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalAccepted && rec.State == "RecordCleanup" {
			var d wf.AcceptedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(d.Output, &facts); err != nil {
				t.Fatal(err)
			}
		}
	}
	if facts.Workdir != "." || !facts.WorktreeClean {
		t.Errorf("cleanup facts %+v, want Workdir \".\" and a clean (absent) worktree", facts)
	}
}

// A failing suite never reaches the menu: the stalled status is recorded and
// the finish ends stalled.
// finishReportsUnverified checks a finish whose suite did not verify the run
// (fix-loop-depth §8): it goes on toward the menu, never stalls, records why in
// run.md's finishSuite line, and never closes the root.
func finishReportsUnverified(t *testing.T, tr *wftest.Trace, w *wftest.World) {
	t.Helper()
	if tr.Terminal() == "finishHStalled" || slices.Contains(tr.Route(), "finish/StallStatus") {
		t.Fatalf("an unverified finish stalled: terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/VerifyTests", "finish/LedgerCheck")
	recorded := false
	for _, e := range wftest.Applied(w) {
		if strings.HasPrefix(e.KeyID(), "run-field/") && strings.Contains(e.KeyID(), "/finishSuite/") {
			recorded = true
		}
		if e.Adapter == "bd" && e.Op == "close" {
			t.Errorf("an unverified finish closed %v", e.Args)
		}
	}
	if !recorded {
		t.Error("no finishSuite line recorded")
	}
}

// finishHandsOffUnverified: missing or invalid suite evidence records its
// finishSuite line and goes to the hand-off check not ready, never a stall.
func finishHandsOffUnverified(t *testing.T, tr *wftest.Trace, w *wftest.World) {
	t.Helper()
	if tr.Terminal() == "finishHStalled" || slices.Contains(tr.Route(), "finish/StallStatus") {
		t.Fatalf("an unverified finish stalled: terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/VerifyRecorded", "finish/HandOffCheck")
	recorded := false
	for _, e := range wftest.Applied(w) {
		recorded = recorded || strings.HasPrefix(e.KeyID(), "run-field/") && strings.Contains(e.KeyID(), "/finishSuite/")
	}
	if !recorded {
		t.Error("no finishSuite line recorded")
	}
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalAccepted && strings.HasSuffix(r.State, "HandOffCheck") && !strings.Contains(string(r.Data), "finish suite's evidence could not be recorded or read") {
			t.Errorf("the hand-off plan lacks the gate's reason: %s", r.Data)
		}
	}
}

// A red suite at finish is reported at the menu, not a stall (fix-loop-depth §8).
func TestFinishReportsAFailingSuite(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	id := testIdentity("abc")
	red, _ := json.Marshal(SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Exit: 1, Status: "fail", Tip: "abc"})
	suiteReceiptWith(w, wf.RunResult{Exit: 1, Stdout: suiteMeasurementPrefix + string(red) + "\n"}, id)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	finishReportsUnverified(t, tr, w)
}

// Gate I2 never ends the run without a hand-off (vision A3, spw-x5r): a
// report whose computed status is stalled skips the suite and goes straight
// to the hand-off, sent not ready with the stall as its reason, so the run
// ends partial; with no coordinator recorded the menu shows it.
func TestFinishNotReadyOnStalledStatus(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	stalled := shell.Result{Stdout: "status: stalled at phase report\n"}
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123").In("/wt")), stalled)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	if tr.Terminal() == "finishHStalled" || slices.Contains(tr.Route(), "finish/VerifyTests") {
		t.Fatalf("terminal %q route %v: want the hand-off path, not a stall or the suite", tr.Terminal(), tr.Route())
	}
	if r := tr.Route(); len(r) == 0 || r[len(r)-1] != "finish/Menu" {
		t.Fatalf("no coordinator: route %v, want the menu", r)
	}

	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w = finishWorld(assetsRoot)
	wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123").In("/wt")), stalled)
	tr = runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	_, stdin, _ := handoffApplied(w)
	if tr.Terminal() != "finishHHandedOff" || !strings.Contains(stdin, "status: not ready (finish gate: report-status: stalled at phase report") || !strings.Contains(stdin, "outcome: partial") {
		t.Errorf("coordinator: terminal %q, message:\n%s", tr.Terminal(), stdin)
	}
}

// demoPath binds the {slug} of a run-state path template to the harness slug.
func demoPath(p string) string { return strings.ReplaceAll(p, "{slug}", "demo") }

// rec is the absolute path of a run record in tests, where the harnesses bind
// {records} to /records through the "records" param.
func rec(p string) string { return filepath.Join("/records", demoPath(p)) }

// inDir binds the test's {records} (/records) to dir/records in an argv about
// to run for real.
func inDir(dir string, argv []string) []string {
	out := make([]string, len(argv))
	for i, a := range argv {
		out[i] = strings.ReplaceAll(a, "/records/", dir+"/records/")
	}
	return out
}

// TestScenarioFailedPushSkipsPRAndStalls drives 6.8 Option 2's failure on the
// engine: the push exits non-zero, so the gh pr create after it on the edge is
// skipped, and the failed edge stops at OpenPR's Blocked route (FinishStalled)
// instead of reporting a pull request.
func TestScenarioFailedPushSkipsPRAndStalls(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Exit(w, 1, "git", "push")
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "pr"))
	if tr.Terminal() != "finishHStalled" {
		t.Fatalf("terminal %q, want finishHStalled (route %v)", tr.Terminal(), tr.Route())
	}
	noFailurePassed(t, tr)
	assertRouteOrder(t, tr.Route(), "finish/OpenPR", "finish/FinishStalled")
	if slices.Contains(tr.Route(), "finish/Disposition") {
		t.Errorf("route %v: a failed push reached Disposition", tr.Route())
	}
	pushed := false
	for _, e := range wftest.Applied(w) {
		switch a := fmt.Sprint(e.Args["argv"]); {
		case strings.HasPrefix(a, "[git push"):
			pushed = true
		case strings.HasPrefix(a, "[gh pr create"):
			t.Errorf("gh pr create ran after a failed push: %s", a)
		}
	}
	if !pushed {
		t.Error("the push was never applied")
	}
}

// assertRouteOrder requires the qualified states to appear in the route in the
// given order, not necessarily adjacent.
func assertRouteOrder(t *testing.T, route []string, states ...string) {
	t.Helper()
	at := 0
	for _, s := range states {
		i := slices.Index(route[at:], s)
		if i < 0 {
			t.Errorf("route lacks %s after %v: %v", s, route[:at], route)
			return
		}
		at += i + 1
	}
}

// shellArgvs lists the argv of every applied shell command, in order.
func shellArgvs(w *wftest.World) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "shell" {
			out = append(out, argvString(e))
		}
	}
	return out
}

func indexContaining(argvs []string, sub string) int {
	return slices.IndexFunc(argvs, func(a string) bool { return strings.Contains(a, sub) })
}

// A PR finish pushes the branch, then creates the PR from it (6.8 Option 2:
// `gh pr create` refuses an unpushed branch), keeps worktree and branch, and
// closes the root and clears the marker.
func TestFinishOpenPR(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "pr"))
	if tr.Terminal() != "finishHPR" {
		t.Fatalf("terminal %q, want finishHPR; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/Menu", "finish/OpenPR", "finish/Disposition", "finish/RootAcceptance", "finish/ClearMarker")
	argvs := shellArgvs(w)
	push := slices.Index(argvs, "git push -u origin super-auto/demo")
	pr := slices.Index(argvs, "gh pr create --head super-auto/demo --base main --fill")
	if push < 0 || pr < 0 || push > pr {
		t.Errorf("shell commands %q: want the exact push, then the exact gh pr create", argvs)
	}
	for _, bad := range []string{"remove-task-worktree", "stop-run-processes"} {
		if indexContaining(argvs, bad) >= 0 {
			t.Errorf("a PR finish ran %s: %q", bad, argvs)
		}
	}
	if indexContaining(argvs, "run-marker clear") < 0 {
		t.Errorf("marker not cleared: %q", argvs)
	}
	var closed bool
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" {
			t.Errorf("a PR finish merged: %v", e.Args)
		}
		if e.Adapter == "bd" && e.Op == "close" && e.Args["id"] == "E1" {
			closed = true
		}
	}
	if !closed {
		t.Errorf("root E1 not closed; applied %v", appliedOps(w))
	}
}

// Discard needs the typed word: "other" returns to the menu, "discard" removes
// the worktree after the processes are verified stopped, and nothing is closed
// or merged.
func TestFinishDiscard(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false,
		wftest.AnswerAt("finish/Menu", "discard"), wftest.AnswerAt("finish/ConfirmDiscard", "other"),
		wftest.AnswerAt("finish/Menu", "discard"), wftest.AnswerAt("finish/ConfirmDiscard", "discard"))
	if tr.Terminal() != "finishHDiscarded" {
		t.Fatalf("terminal %q, want finishHDiscarded; route %v", tr.Terminal(), tr.Route())
	}
	menus := 0
	for _, s := range tr.Route() {
		if s == "finish/Menu" {
			menus++
		}
	}
	if menus != 2 {
		t.Errorf("Menu visited %d times, want 2 (the first confirmation was not the typed word)", menus)
	}
	argvs := shellArgvs(w)
	stop := indexContaining(argvs, "stop-run-processes /wt")
	rm := indexContaining(argvs, "remove-task-worktree --discard /wt super-auto/demo")
	if stop < 0 || rm < 0 || stop > rm {
		t.Errorf("shell commands %q: want stop-run-processes /wt before remove-task-worktree --discard /wt super-auto/demo", argvs)
	}
	removals := 0
	for _, a := range argvs {
		if strings.Contains(a, "remove-task-worktree") {
			removals++
		}
	}
	if removals != 1 {
		t.Errorf("%d removals, want exactly 1", removals)
	}
	if indexContaining(argvs, "run-marker clear") < 0 {
		t.Errorf("marker not cleared: %q", argvs)
	}
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" || e.Adapter == "bd" && e.Op == "close" {
			t.Errorf("a discard applied %s.%s %v", e.Adapter, e.Op, e.Args)
		}
	}
}

// Invariant 17 on the destructive path: a process that survives the stop keeps
// the worktree, and the finish records the retained cleanup instead.
func TestFinishDiscardKeepsWorktreeWhenProcessesSurvive(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Exit(w, int(StopSurvived), "bash", assetsRoot+"/super-code/scripts/stop-run-processes")
	tr := runFinish(t, w, params, assetsRoot, false,
		wftest.AnswerAt("finish/Menu", "discard"), wftest.AnswerAt("finish/ConfirmDiscard", "discard"))
	if indexContaining(shellArgvs(w), "remove-task-worktree") >= 0 {
		t.Errorf("the worktree was removed with a surviving process: %q", shellArgvs(w))
	}
	assertRouteOrder(t, tr.Route(), "finish/ConfirmDiscard", "finish/Discard", "finish/RecordCleanup")
}

// The finish merge targets the base: the effect carries into={base}, so the git
// runtime refuses a checkout left on another branch and MergeChecked stalls.
func TestFinishMergeTargetsTheBase(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "merge"))
	var merges []wf.ExternalEffect
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "merge" {
			merges = append(merges, e)
		}
	}
	if len(merges) != 1 {
		t.Fatalf("finish merges %v, want one git.merge", merges)
	}
	if into, _ := merges[0].Args["into"].(string); into != "main" {
		t.Errorf("finish merge into %q, want the base main", into)
	}
}

// A suite that exited 0 on an invalid measurement (dirty tree, moved tree or no
// measurement line) is not green: its finishSuite line says so, and the run
// is handed off not ready with the gate's reason (vision A3, spw-x5r), never
// stalled and never clean.
func TestFinishReportsAnExitZeroInvalidReceipt(t *testing.T) {
	id := testIdentity("abc")
	dirty := id
	dirty.Client.Clean = false
	invalid := SuiteMeasurement{Before: dirty, After: dirty, Command: "go test ./...", Exit: 0, Status: "invalid", Tip: "abc"}
	ib, _ := json.Marshal(invalid)
	cases := map[string]struct {
		run     wf.RunResult
		current SuiteIdentity
	}{
		"invalid status":   {wf.RunResult{Exit: 0, Stdout: suiteMeasurementPrefix + string(ib) + "\n"}, dirty},
		"no measurement":   {wf.RunResult{Exit: 0, Stdout: "ok\n"}, id},
		"tree moved":       {wf.RunResult{Exit: 0, Stdout: greenMeasurement(id)}, testIdentity("def")},
		"skipped, invalid": {wf.RunResult{Exit: suiteExitSkipped, Stdout: suiteMeasurementPrefix + string(ib) + "\n"}, dirty},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			assetsRoot := skillsRootDir(t)
			params := finishParams(t)
			w := finishWorld(assetsRoot)
			suiteReceiptWith(w, tc.run, tc.current)
			tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
			finishHandsOffUnverified(t, tr, w)
		})
	}
}

// feedbackFactsOf is the analyst-facts compute's output of an outermost finish
// whose records root holds every source except those in missing.
func feedbackFactsOf(t *testing.T, missing map[string]bool, adjust ...func(*wftest.World)) FeedbackFactsOut {
	t.Helper()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	p := filepath.Join(assetsRoot, "upstream-feedback", "analyst-prompt.md")
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("Analyse the run.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	params["skillVersion"] = "test"
	w := finishWorld(assetsRoot)
	feedbackSourcesAre(w, "/wt", "/records", missing)
	for _, f := range adjust {
		f(w)
	}
	tr := wftest.New(finishHarnessWith(true, readyReview), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t), wftest.WithOptions(Options{Autonomous: true})).
		Run(wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}))
	var facts FeedbackFactsOut
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalAccepted && rec.State == "FeedbackFacts" {
			var d wf.AcceptedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(d.Output, &facts); err != nil {
				t.Fatal(err)
			}
		}
	}
	return facts
}

// A source is absent only when its file is missing: the present files reach
// the analyst as their text, the missing ones as the absent value and on the
// missing-sources line.
func TestFeedbackSourcesAbsentOnlyWhenFileMissing(t *testing.T) {
	facts := feedbackFactsOf(t, map[string]bool{"friction": true, "roast": true})
	for name, c := range map[string]struct{ got, want string }{
		"friction": {facts.Friction, "not recorded"}, "roast lines": {facts.RoastLines, "not recorded"},
		"ledger": {facts.Ledger, "ledger text"}, "metrics": {facts.Metrics, "metrics text"}, "graph": {facts.Graph, "graph text"},
	} {
		if c.got != c.want {
			t.Errorf("%s = %q, want %q", name, c.got, c.want)
		}
	}
	if want := "detector lines, friction log, roast lines (not recorded)"; facts.MissingSources != want {
		t.Errorf("missing sources %q, want %q", facts.MissingSources, want)
	}
	all := feedbackFactsOf(t, map[string]bool{"friction": true, "ledger": true, "metrics": true, "roast": true, "graph": true})
	if want := "detector lines, friction log, " + FindingsPath + ", run metrics, roast lines, graph dump (not recorded)"; all.MissingSources != want {
		t.Errorf("all missing: %q, want %q", all.MissingSources, want)
	}
	none := feedbackFactsOf(t, nil)
	if none.MissingSources != "detector lines (not recorded)" || none.Friction != "friction text" {
		t.Errorf("none missing: %+v", none)
	}
}

// The roast script is absent (exit 3) only when no roast report exists; reports
// without the verdict lines are a recorded source with nothing in it.
func TestFeedbackRoastScript(t *testing.T) {
	dir := t.TempDir()
	run := func() (string, int) {
		cmd := exec.Command("bash", "-c", feedbackRoastScript, "feedback-roast", dir)
		out, err := cmd.Output()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	if _, code := run(); code != 3 {
		t.Fatalf("no report: exit %d, want 3", code)
	}
	report := filepath.Join(dir, "demo-roast-code-1.md")
	if err := os.WriteFile(report, []byte("# r\nfinding text\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := run(); code != 0 || out != "" {
		t.Errorf("report without verdict lines: exit %d out %q, want 0 and empty", code, out)
	}
	if err := os.WriteFile(report, []byte("super-roast verdict: Blocking (1 confirmed)\nnoise\ndelta vs prior: 1 new\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, code := run(); code != 0 || out != "super-roast verdict: Blocking (1 confirmed)\ndelta vs prior: 1 new\n" {
		t.Errorf("verdict lines: exit %d out %q", code, out)
	}
}

// A source's inline text is bounded; the cut says how much was kept.
func TestFeedbackSourceTextIsBounded(t *testing.T) {
	long := strings.Repeat("x", feedbackSourceMax+500)
	facts := feedbackFactsOf(t, nil, func(w *wftest.World) {
		wftest.Set(w, shell.Observe(shell.Run("cat", "/records/"+treeDumpPath)), shell.Result{Stdout: long})
	})
	want := strings.Repeat("x", feedbackSourceMax) + fmt.Sprintf("\n[truncated: first %d of %d bytes]", feedbackSourceMax, len(long))
	if facts.Graph != want {
		t.Errorf("graph text %d bytes, want the first %d bytes and the truncation note", len(facts.Graph), feedbackSourceMax)
	}
	if facts.Metrics != "metrics text" {
		t.Errorf("a short source was altered: %q", facts.Metrics)
	}
}

// Vision A3 (spw-x5r): gate I2's facts unreadable is not a stall either. The
// run goes to the hand-off with the gate's reason; with no coordinator the
// menu shows it.
func TestFinishUnreadableGateHandsOff(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Unavailable(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", "/records/run.md", "--tip", "abc123").In("/wt")))
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	if tr.Terminal() == "finishHStalled" {
		t.Fatalf("an unreadable gate stalled the finish: route %v", tr.Route())
	}
	if r := tr.Route(); len(r) == 0 || r[len(r)-1] != "finish/Menu" || !slices.Contains(r, "finish/HandOffCheck") {
		t.Fatalf("route %v: want the hand-off check, then the menu", r)
	}
	if _, _, lines := handoffApplied(w); len(lines) == 0 || !strings.Contains(strings.Join(lines, ";"), "could not read the run's files") {
		t.Errorf("run.md handoff lines %q lack the gate's reason", lines)
	}
}

// A3 final review, finding 2: the Finish suite's receipt write fails, a
// coordinator is recorded and report-status rereads clean. The missing
// evidence is the gate's reason: the hand-off is sent not ready, never clean.
func TestFinishUnrecordedSuiteEvidenceHandsOffNotReady(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assetsRoot)
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		if strings.HasPrefix(e.KeyID(), "suite-receipt/") {
			return "disk full"
		}
		return ""
	})
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	_, stdin, _ := handoffApplied(w)
	if !strings.Contains(stdin, "status: not ready (finish gate: the finish suite's evidence could not be recorded or read") || strings.Contains(stdin, "outcome: success") {
		t.Errorf("terminal %q route %v; hand-off message:\n%s", tr.Terminal(), tr.Route(), stdin)
	}
}

// A3 final review, finding 1: after a not-ready finish gate every ending the
// menu offers ends the Finish child partial: kept (coordinator option with
// none recorded), merged and PR.
func TestFinishGateStallEndsEveryMenuEndingPartial(t *testing.T) {
	for answer, terminal := range map[string]string{"coordinator": "FinishKept", "merge": "FinishMerged", "pr": "FinishPR"} {
		t.Run(answer, func(t *testing.T) {
			assetsRoot := skillsRootDir(t)
			params := finishParams(t)
			w := finishWorld(assetsRoot)
			wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123").In("/wt")), shell.Result{Stdout: "status: stalled at phase report\n"})
			tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", answer))
			outcome := ""
			for _, r := range tr.Journal() {
				var d struct{ Terminal, Outcome string }
				if json.Unmarshal(r.Data, &d) == nil && d.Terminal == terminal {
					outcome = d.Outcome
				}
			}
			if outcome != string(wf.Partial) {
				t.Errorf("%s ended %q, want partial (route %v)", terminal, outcome, tr.Route())
			}
		})
	}
}
