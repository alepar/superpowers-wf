package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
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
	t.Parallel()
	d := Finish().Def()
	if d.Name() != "finish" {
		t.Errorf("def name %q", d.Name())
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Fatalf("lint problems: %v", ps)
	}
	out := d.Render()
	for _, want := range []string{"Menu", "reserved", "ConfirmDiscard"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q", want)
		}
	}
}

// The finish drafts, parks and files no upstream feedback (the user's ruling,
// 2026-11-19): no state runs the upstream-feedback analyst or files an issue,
// and the root's pending line leads straight to the hand-off check. The
// upstream-feedback skill stays for an explicit request.
func TestFinishDraftsNoUpstreamFeedback(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(Finish().Def())
	for _, s := range v.States {
		if strings.Contains(strings.ToLower(s.Name), "feedback") || strings.Contains(s.Prompt, "upstream-feedback") {
			t.Errorf("state %s: %q", s.Name, s.Prompt)
		}
		for _, e := range s.Edges {
			for _, eff := range e.Effects {
				if strings.Contains(eff, "upstream-feedback") || strings.Contains(eff, "gh.issue_create") {
					t.Errorf("%s -%s-> %s files: %s", s.Name, e.Label, e.To, eff)
				}
			}
		}
		if s.Name == "RootPendingLine" {
			for _, e := range s.Edges {
				if e.Label == "root pending" && e.To != "HandOffCheck" {
					t.Errorf("root pending leads to %s, want HandOffCheck", e.To)
				}
			}
		}
	}
	for _, p := range v.Policy {
		if strings.Contains(strings.ToLower(p.Park+p.Gate), "feedback") {
			t.Errorf("policy parks a feedback draft: %+v", p)
		}
	}
}

func TestMergeGateReserved(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	return finishHarnessWithInput(outermost, review, nil)
}

func finishHarnessWithInput(outermost bool, review FinalReview, configure func(FinishInput) FinishInput) *wf.Def {
	h := wf.New("finish-harness")
	wf.Options[Options](h) // the finish child reads the run's options (autonomy)
	// The top level binds {workdir} at P5; the harness stands in for it.
	bind := wf.NewCompute[finishBind, finishBound](h, func(wf.Ctx) (finishBound, error) { return finishBound{Workdir: "/wt"}, nil })
	sub := wf.NewSub[finishRun](h, Finish(), func(wf.Ctx) FinishInput {
		in := FinishInput{
			Branch: "super-auto/demo", BaseBranch: "main", EpicID: "E1", WorktreePath: "/wt",
			Phase: PhaseReport, Tip: "abc123", Outermost: outermost, Review: review,
			Report: wf.Ref[FinalReport]{Path: "/records/report.md", Hash: "h1"},
		}
		if configure != nil {
			return configure(in)
		}
		return in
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
	wftest.Set(w, shell.Observe(shell.Run("bash", sk+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123", "--predecessor", "").In("/wt")), shell.Result{Stdout: "status: clean\n"})
	wftest.Set(w, shell.Observe(shell.Run("cat", rec(RunMDPath))), shell.Result{Stdout: "phase: finish\n"})
	wftest.Set(w, git.Status("/wt"), git.StatusResult{Clean: true})
	wftest.Set(w, git.RevParse("/wt", "refs/heads/super-auto/demo"), "abc123")
	wftest.Set(w, shell.Observe(shell.Run("bash", sk+"/super-code/scripts/stop-run-processes", "--check", "/wt").In(".")), shell.Result{})
	wftest.Set(w, bd.CloseEligible("E1"), []string{"E1"})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", parkedReadScript, "parked-read", rec(ParkedPath))), shell.Result{})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "dropped-nit-close", rec("dropped-nit-close.txt"))), shell.Result{})
	suiteReceiptIs(w, 0)
	return w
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
	t.Parallel()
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
	t.Parallel()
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
		if e.Adapter == "git" && e.Op == "merge" && (e.Args["commit"] != "abc123" || e.Args["worktree"] != "/main" && e.Args["dir"] != "/main") {
			t.Errorf("git.merge args %v, want reported head abc123 into /main", e.Args)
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	stalled := shell.Result{Stdout: "status: stalled at phase report\n"}
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123", "--predecessor", "").In("/wt")), stalled)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	if tr.Terminal() == "finishHStalled" || slices.Contains(tr.Route(), "finish/VerifyTests") {
		t.Fatalf("terminal %q route %v: want the hand-off path, not a stall or the suite", tr.Terminal(), tr.Route())
	}
	if r := tr.Route(); len(r) == 0 || r[len(r)-1] != "finish/Menu" {
		t.Fatalf("no coordinator: route %v, want the menu", r)
	}

	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w = finishWorld(assetsRoot)
	wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123", "--predecessor", "").In("/wt")), stalled)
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
		if p, ok := typedAssetPath(a); ok {
			out[i] = p
			continue
		}
		out[i] = strings.ReplaceAll(a, "/records/", dir+"/records/")
	}
	return out
}

// typedAssetPath resolves a typed path in a journaled argv ("\x1ewf.path:"
// and the path) that names a skill file to that file in the build checkout,
// which runs for real (the run record's writer); ok is false for any other
// argument.
func typedAssetPath(a string) (string, bool) {
	rest, ok := strings.CutPrefix(a, "\x1ewf.path:")
	if !ok {
		return "", false
	}
	_, source, _, _ := runtime.Caller(0)
	skills := filepath.Join(filepath.Dir(source), "..", "..", "skills")
	if r, ok := strings.CutPrefix(rest, "{assets}/"); ok {
		return filepath.Join(skills, r), true
	}
	if i := strings.Index(rest, "/super-auto/scripts/"); i >= 0 {
		return filepath.Join(skills, rest[i+1:]), true
	}
	return rest, true
}

// TestScenarioFailedPushSkipsPRAndStalls drives 6.8 Option 2's failure on the
// engine: the push exits non-zero, so the gh pr create after it on the edge is
// skipped, and the failed edge stops at OpenPR's Blocked route (FinishStalled)
// instead of reporting a pull request.
func TestScenarioFailedPushSkipsPRAndStalls(t *testing.T) {
	t.Parallel()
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
		case strings.HasPrefix(e.KeyID(), "finish-pr/"):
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
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "pr"))
	if tr.Terminal() != "finishHPR" {
		t.Fatalf("terminal %q, want finishHPR; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/Menu", "finish/OpenPR", "finish/Disposition", "finish/RootAcceptance", "finish/ClearMarker")
	argvs := shellArgvs(w)
	push := slices.Index(argvs, "git push origin abc123:refs/heads/super-auto/demo")
	pr := slices.IndexFunc(argvs, func(argv string) bool {
		return strings.Contains(argv, "gh pr create") && strings.Contains(argv, "headRefOid") &&
			strings.Contains(argv, "git ls-remote") && strings.HasSuffix(argv, "finish-pr abc123 super-auto/demo main")
	})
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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
	t.Parallel()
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

// Vision A3 (spw-x5r): gate I2's facts unreadable is not a stall either. The
// run goes to the hand-off with the gate's reason; with no coordinator the
// menu shows it.
func TestFinishUnreadableGateHandsOff(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Unavailable(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", "/records/run.md", "--tip", "abc123", "--predecessor", "").In("/wt")))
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
	t.Parallel()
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
	t.Parallel()
	for answer, terminal := range map[string]string{"coordinator": "FinishKept", "merge": "FinishMerged", "pr": "FinishPR"} {
		t.Run(answer, func(t *testing.T) {
			assetsRoot := skillsRootDir(t)
			params := finishParams(t)
			w := finishWorld(assetsRoot)
			wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "abc123", "--predecessor", "").In("/wt")), shell.Result{Stdout: "status: stalled at phase report\n"})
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

// Check both boundaries using a real local origin and a fake gh subprocess.
func TestFinishPRVerifiesTheRemoteAndOpenedHead(t *testing.T) {
	t.Parallel()
	const branch = "super-auto/demo"
	const url = "https://example.test/repo/pull/1"
	repo := gitRepo(t, "main")
	tip := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "branch", branch, tip)
	gitT(t, repo, "remote", "add", "origin", repo)
	gitT(t, repo, "commit", "--allow-empty", "-m", "advanced")
	advanced := gitT(t, repo, "rev-parse", "HEAD")
	bin := t.TempDir()
	gh := filepath.Join(bin, "gh")
	writeFile(t, gh, `#!/bin/bash
set -eu
printf '%s\n' "$2" >> "$CALLS"
case "$2" in
create) printf '%s\n' "$PR_URL" ;;
view) printf '%s\n' "$PR_HEAD" ;;
*) exit 6 ;;
esac
`)
	if err := os.Chmod(gh, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, expect, opened, calls, output string
		success                             bool
	}{
		{"current", tip, tip, "create\nview\n", url, true},
		{"remote moved before create", advanced, tip, "", "PR refused:", false},
		{"remote moved during create", tip, advanced, "create\nview\n", "opened with head " + advanced, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			log := filepath.Join(t.TempDir(), "calls")
			cmd := exec.Command("bash", "-c", finishPRScript, "finish-pr", tc.expect, branch, "main")
			cmd.Dir = repo
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "CALLS="+log, "PR_HEAD="+tc.opened, "PR_URL="+url)
			out, err := cmd.CombinedOutput()
			if (err == nil) != tc.success || !strings.Contains(string(out), tc.output) {
				t.Fatalf("PR effect: %v, %s; expected success=%v and %q", err, out, tc.success, tc.output)
			}
			calls, err := os.ReadFile(log)
			if err != nil && !os.IsNotExist(err) {
				t.Fatal(err)
			}
			if string(calls) != tc.calls {
				t.Fatalf("gh calls %q, want %q", calls, tc.calls)
			}
		})
	}
}
