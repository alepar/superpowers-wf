package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
)

type suiteProbe struct{}

// helperArgv is the argv SuiteStep builds for f, read back through Inspect.
func helperArgv(t *testing.T, f SuiteFlags) []string {
	t.Helper()
	d := wf.New("suite-probe")
	d.Param(SuiteParam)
	SuiteStep[suiteProbe](d, f)
	return wf.Inspect(d).States[0].Argv
}

// suiteExit scripts the exit code of the suite step alone: no other
// `bash -c` command is touched.
func suiteExit(w *wftest.World, code int) {
	wftest.Exit(w, code, "bash", "-c", suiteScript, "suite")
}

func TestBothSitesUseSuiteStep(t *testing.T) {
	sweep, verify := topState(t, "ReportSweep"), finishState(t, "VerifyTests")
	if got, want := sweep.Argv, helperArgv(t, reportSuite); !slices.Equal(got, want) {
		t.Errorf("ReportSweep argv %q, want the helper's %q", got, want)
	}
	if got, want := verify.Argv, helperArgv(t, SuiteFlags{OnRed: SuiteStall, SkipIfGreen: true}); !slices.Equal(got, want) {
		t.Errorf("VerifyTests argv %q, want the helper's %q", got, want)
	}
	// Only the skip flag differs between the sites.
	n := len(sweep.Argv)
	if !slices.Equal(sweep.Argv[:n-1], verify.Argv[:n-1]) || sweep.Argv[n-1] != "" || verify.Argv[n-1] != "skip" {
		t.Errorf("sweep %q and finish %q differ beyond the skip flag", sweep.Argv, verify.Argv)
	}
	if !slices.Contains(sweep.Argv, "{suite-command}") {
		t.Errorf("argv %q does not read the one suite param", sweep.Argv)
	}
}

func TestSuiteIsOnlyDetachedEffect(t *testing.T) {
	var got []string
	var walk func(v wf.DefView, path string)
	walk = func(v wf.DefView, path string) {
		for _, s := range v.States {
			if s.Detached != 0 {
				got = append(got, path+s.Name)
			}
		}
		for _, c := range v.Children {
			walk(c, path+c.Name+"/")
		}
	}
	walk(wf.Inspect(Definition()), "")
	slices.Sort(got)
	if want := []string{"ReportSweep", "finish/VerifyTests"}; !slices.Equal(got, want) {
		t.Errorf("detached states %v, want exactly %v", got, want)
	}
}

func TestSuiteKeyedIdempotentDetached(t *testing.T) {
	for _, s := range []wf.StateView{topState(t, "ReportSweep"), finishState(t, "VerifyTests")} {
		if !slices.Equal(s.CommandKey, []string{"suite", "{run}"}) || !s.Idempotent || s.Detached != 60*time.Minute {
			t.Errorf("%s: key %v idempotent %v detached %v, want suite/{run}, idempotent, 60m", s.Name, s.CommandKey, s.Idempotent, s.Detached)
		}
	}
}

// A runner that died without a result file is replaced by a fresh launch: the
// keyed, idempotent suite is re-run with no manual verification.
func TestDeadSuiteRunnerReRunsWithoutManualVerification(t *testing.T) {
	params := finishParams(t)
	w := finishWorld(params[SkillsRootParam])
	fr := wftest.NewFakeRunner()
	fr.SetStatus(0, wf.DetachedDead, wf.RunResult{})
	tr := wftest.New(finishHarness(false), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t),
		wftest.WithEffectRunner(fr)).Run(deadPasses(5)...)
	if got := len(fr.Started()); got != 3 {
		t.Errorf("launches = %d, want 3: the dead suite launched again twice, then settled", got)
	}
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalInstructionIssued && strings.Contains(string(r.Data), string(wf.InstructionManualVerification)) {
			t.Errorf("a dead suite runner asked for manual verification: %s", r.Data)
		}
	}
	if res := runnerFailedResults(tr); len(res) != 1 {
		t.Errorf("runner-failed results = %v, want exactly one: the third dead launch settles it", res)
	}
}

// deadPasses is n engine passes, one Resume each.
func deadPasses(n int) []wftest.Step {
	steps := make([]wftest.Step, n)
	for i := range steps {
		steps[i] = wftest.Resume()
	}
	return steps
}

// runnerFailedResults are the effect_result payloads of the trace that settled
// as a runner failure (exit 125).
func runnerFailedResults(tr *wftest.Trace) []string {
	var out []string
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalEffectResult {
			continue
		}
		var d wf.EffectResultData
		if json.Unmarshal(r.Data, &d) == nil && d.Outcome == "runner failed" && strings.Contains(string(d.Result), `"Exit":125`) {
			out = append(out, string(r.Data))
		}
	}
	return out
}

// Three dead launches in a step attempt settle a runner-failed red result, which
// takes the sweep's on-red route like any non-zero exit: one SweepFix, one more
// sweep, then the stall, with no manual verification.
func TestDeadSuiteRunnerRunsOutTakesOnRed(t *testing.T) {
	r := newTopRun(t)
	fr := wftest.NewFakeRunner()
	fr.SetStatus(0, wf.DetachedDead, wf.RunResult{})
	steps := append(deadPasses(4), wftest.SubmitAt("SweepFix", topSweepFixOut{Fixed: true}))
	tr := sweepRun(t, r, fr, append(steps, deadPasses(5)...)...)
	route := tr.Route()
	if tr.Terminal() != "StopStalled" || count(route, "SweepFix") != 1 || count(route, "ReportSweep") != 2 {
		t.Fatalf("terminal %q, route %v: want the failed sweep, one SweepFix, a second failed sweep, then the stall", tr.Terminal(), route)
	}
	if got := len(fr.Started()); got != 6 {
		t.Errorf("launches = %d, want 6: three dead launches per sweep", got)
	}
	if res := runnerFailedResults(tr); len(res) != 2 {
		t.Errorf("runner-failed results = %v, want one per sweep", res)
	}
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalInstructionIssued && strings.Contains(string(rec.Data), string(wf.InstructionManualVerification)) {
			t.Errorf("a dead suite runner asked for manual verification: %s", rec.Data)
		}
	}
}

// ---------------------------------------------------------------- the sites

func TestFinishSkipsAfterGreenSweepAtSameTip(t *testing.T) {
	params := finishParams(t)
	w := finishWorld(params[SkillsRootParam])
	suiteExit(w, suiteExitSkipped)
	tr := runFinish(t, w, params, false, wftest.AnswerAt("finish/Menu", "keep"))
	if tr.Terminal() != "finishHKept" {
		t.Fatalf("terminal %q, want finishHKept; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/VerifyTests", "finish/Menu")
	if slices.Contains(tr.Route(), "finish/StallStatus") {
		t.Errorf("a skipped suite stalled: %v", tr.Route())
	}
}

func TestFinishRunsAfterCodeChange(t *testing.T) {
	params := finishParams(t)
	w := finishWorld(params[SkillsRootParam])
	suiteExit(w, 0)
	tr := runFinish(t, w, params, false, wftest.AnswerAt("finish/Menu", "keep"))
	if tr.Terminal() != "finishHKept" {
		t.Fatalf("terminal %q, want finishHKept; route %v", tr.Terminal(), tr.Route())
	}
	var ran []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "shell" && strings.Contains(argvString(e), suiteScript) {
			ran = append(ran, argvString(e))
		}
	}
	if len(ran) != 1 || !strings.Contains(ran[0], "go test ./...") {
		t.Errorf("suite commands applied %q, want one running the project's suite", ran)
	}
}

func TestStandaloneFinishStallsOnRed(t *testing.T) {
	for _, code := range []int{1, 124} {
		params := finishParams(t)
		w := finishWorld(params[SkillsRootParam])
		suiteExit(w, code)
		tr := runFinish(t, w, params, false, wftest.Resume())
		if tr.Terminal() != "finishHStalled" {
			t.Fatalf("exit %d: terminal %q, want finishHStalled; route %v", code, tr.Terminal(), tr.Route())
		}
		assertRouteOrder(t, tr.Route(), "finish/VerifyTests", "finish/StallStatus")
		if slices.Contains(tr.Route(), "finish/Menu") {
			t.Errorf("exit %d reached the menu: %v", code, tr.Route())
		}
	}
}

// sweepRun drives a report with the given suite behaviour to the end of the
// sweep phase and returns the route.
func sweepRun(t *testing.T, r *topRun, runner wf.EffectRunner, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	return sweepRunWith(t, r, runner, nil, steps...)
}

// sweepRunWith is sweepRun with more Sim options (a clock).
func sweepRunWith(t *testing.T, r *topRun, runner wf.EffectRunner, extra []wftest.Option, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	opts := append([]wftest.Option{wftest.WithOptions(Options{Autonomous: true, SkipCodeRoast: true}), wftest.WithParams(r.params),
		wftest.WithWorld(r.world), wftest.WithTB(t)}, extra...)
	if runner != nil {
		opts = append(opts, wftest.WithEffectRunner(runner))
	}
	return wftest.New(fakedDefinition(), opts...).Run(append([]wftest.Step{designDone(), codeDrained()}, steps...)...)
}

func count(route []string, state string) int {
	n := 0
	for _, s := range route {
		if s == state {
			n++
		}
	}
	return n
}

func TestRedSweepFixesOnceThenStalls(t *testing.T) {
	r := newTopRun(t)
	suiteExit(r.world, 1)
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", topSweepFixOut{Fixed: true}))
	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled; route %v", tr.Terminal(), tr.Route())
	}
	route := tr.Route()
	if count(route, "ReportSweep") != 2 || count(route, "SweepFix") != 1 {
		t.Errorf("route %v: want two sweeps around exactly one SweepFix", route)
	}
	assertRouteOrderIn(t, route, "", "ReportSweep", "SweepFix", "ReportSweep", "ReportStalled")
	if slices.Contains(route, "ReportDraft") {
		t.Errorf("a red sweep drafted a report: %v", route)
	}
}

// fixed:false is the sweep-fix prompt's answer for "could not fix" and for an
// invalid, timed-out or unreproduced measurement with nothing changed. The
// red may have been the measurement, so it is re-measured once under the same
// one-fix budget; a green re-sweep drafts the report.
func TestSweepFixNotFixedReSweepsOnce(t *testing.T) {
	r := newTopRun(t)
	suiteExit(r.world, 0)
	wftest.ExitOnce(r.world, 1, "bash", "-c", suiteScript, "suite")
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", topSweepFixOut{Fixed: false}))
	route := tr.Route()
	if slices.Contains(route, "ReportStalled") {
		t.Fatalf("a green re-measurement stalled: %v", route)
	}
	if count(route, "ReportSweep") != 2 || count(route, "SweepFix") != 1 {
		t.Errorf("route %v: want two sweeps around exactly one SweepFix", route)
	}
	assertRouteOrderIn(t, route, "", "ReportSweep", "SweepFix", "ReportSweep", "ReportDraft")
}

// A second red after the sweep-fix's fixed:false stalls without a second fix.
func TestSweepFixNotFixedThenRedStalls(t *testing.T) {
	r := newTopRun(t)
	suiteExit(r.world, 1)
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", topSweepFixOut{Fixed: false}))
	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled; route %v", tr.Terminal(), tr.Route())
	}
	route := tr.Route()
	if count(route, "ReportSweep") != 2 || count(route, "SweepFix") != 1 {
		t.Errorf("route %v: want two sweeps and exactly one SweepFix", route)
	}
	assertRouteOrderIn(t, route, "", "ReportSweep", "SweepFix", "ReportSweep", "ReportStalled")
}

// A timed-out sweep, fixed:false from the sweep-fix (the prompt's answer for a
// timed-out measurement), one re-measurement, then the stall. A timed-out suite
// settles as exit 124 and is red like any other; the runner is never left waiting.
func TestTimedOutSuiteTakesOnRed(t *testing.T) {
	r := newTopRun(t)
	fr := wftest.NewFakeRunner()
	// Each launch's intent is stamped before its Start, so by the next poll the
	// clock is 2h past it: beyond the suite's 60m maximum.
	base := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	clock := wftest.WithClock(func() time.Time { return base.Add(2 * time.Hour * time.Duration(len(fr.Started()))) })
	tr := sweepRunWith(t, r, fr, []wftest.Option{clock}, wftest.Resume(), wftest.SubmitAt("SweepFix", topSweepFixOut{Fixed: false}), wftest.Resume())
	if tr.Terminal() != "StopStalled" {
		t.Fatalf("terminal %q, want StopStalled; route %v", tr.Terminal(), tr.Route())
	}
	route := tr.Route()
	if count(route, "SweepFix") != 1 || count(route, "ReportSweep") != 2 {
		t.Errorf("route %v: want a timed-out sweep, one SweepFix, a second timed-out sweep, then the stall", route)
	}
	if got := len(fr.Terminated()); got != 2 {
		t.Errorf("terminations = %d, want one per timed-out run (2)", got)
	}
	if got := len(fr.Started()); got != 2 {
		t.Errorf("launches = %d, want 2: a timed-out suite is never re-run endlessly", got)
	}
}

// ---------------------------------------------------------------- the script

// scriptRepo is a git repo with one commit and a run dir, and the suite
// helper's argv bound to it.
type scriptRepo struct {
	t   *testing.T
	dir string
	log string // outside the repo, so the run log is never a code change
}

const scriptRunDir = "docs/superpowers/runs/demo"

func newScriptRepo(t *testing.T) *scriptRepo {
	t.Helper()
	evalenv.Isolate(t)
	r := &scriptRepo{t: t, dir: t.TempDir(), log: filepath.Join(t.TempDir(), "ran.log")}
	r.git("init", "-q", ".")
	r.commit("a.go", "package a\n")
	return r
}

func (r *scriptRepo) git(args ...string) string {
	r.t.Helper()
	cmd := exec.Command("git", append([]string{"-c", "user.email=t@t", "-c", "user.name=t", "-c", "commit.gpgsign=false"}, args...)...)
	cmd.Dir = r.dir
	cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := cmd.CombinedOutput()
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func (r *scriptRepo) commit(path, text string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
	r.git("add", "-A")
	r.git("commit", "-q", "-m", "c "+path)
}

// suite runs the helper's argv in the repo with the suite command cmd, which
// also appends a line to the run log so a test sees whether it really ran.
func (r *scriptRepo) suite(f SuiteFlags, cmd string) (int, string) {
	r.t.Helper()
	argv := slices.Clone(helperArgv(r.t, f))
	for i, a := range argv {
		a = strings.ReplaceAll(a, "{suite-command}", "echo run >> "+r.log+"; "+cmd)
		argv[i] = strings.ReplaceAll(a, "{slug}", "demo")
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = r.dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.Output()
	if ee, ok := err.(*exec.ExitError); ok {
		return ee.ExitCode(), string(out)
	} else if err != nil {
		r.t.Fatal(err)
	}
	return 0, string(out)
}

func (r *scriptRepo) runs() int {
	b, _ := os.ReadFile(r.log)
	return strings.Count(string(b), "run\n")
}

func (r *scriptRepo) tip() string {
	b, _ := os.ReadFile(filepath.Join(r.dir, scriptRunDir, "suite-green-tip"))
	return strings.TrimSpace(string(b))
}

var (
	sweepFlags  = SuiteFlags{OnRed: SuiteFixOnce}
	finishFlags = SuiteFlags{OnRed: SuiteStall, SkipIfGreen: true}
)

// The sweep records its green tip; the finish at that tip skips, and after a
// code change it runs and records the new tip. A change under the run dir (the
// report, run.md) is not a code change.
func TestSuiteScriptSkipsAtTheGreenTipOnly(t *testing.T) {
	r := newScriptRepo(t)
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 1 {
		t.Fatalf("first finish: exit %d, runs %d, want a real run (no recorded tip)", code, r.runs())
	}
	if r.tip() != r.git("rev-parse", "HEAD") {
		t.Fatalf("green tip %q, want HEAD", r.tip())
	}
	if code, out := r.suite(finishFlags, "true"); code != suiteExitSkipped || r.runs() != 1 || !strings.Contains(out, "skipped: green at "+r.tip()) {
		t.Errorf("unchanged tip: exit %d, runs %d, out %q, want skipped (exit 10) with no run", code, r.runs(), out)
	}
	r.commit(scriptRunDir+"/report.md", "report\n")
	if code, _ := r.suite(finishFlags, "true"); code != suiteExitSkipped || r.runs() != 1 {
		t.Errorf("run-dir-only change: exit %d, runs %d, want skipped", code, r.runs())
	}
	r.commit("b.go", "package b\n")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 2 {
		t.Errorf("code change: exit %d, runs %d, want a real run", code, r.runs())
	}
	if r.tip() != r.git("rev-parse", "HEAD") {
		t.Errorf("green tip %q after the re-run, want the new HEAD", r.tip())
	}
}

// The sweep never skips: it is the run that records the tip.
func TestSuiteScriptSweepNeverSkips(t *testing.T) {
	r := newScriptRepo(t)
	for i := 1; i <= 2; i++ {
		if code, _ := r.suite(sweepFlags, "true"); code != 0 || r.runs() != i {
			t.Fatalf("sweep %d: exit %d, runs %d, want a real run each time", i, code, r.runs())
		}
	}
}

// A red suite records no tip, passes its exit code on, and a suite that exits
// 10 itself is red, never mistaken for a skip.
func TestSuiteScriptRedRecordsNothing(t *testing.T) {
	r := newScriptRepo(t)
	for _, tc := range []struct {
		cmd  string
		want int
	}{{"exit 1", 1}, {"exit 124", 124}, {"exit 10", 1}} {
		if code, _ := r.suite(finishFlags, tc.cmd); code != tc.want {
			t.Errorf("%q: exit %d, want %d", tc.cmd, code, tc.want)
		}
		if r.tip() != "" {
			t.Errorf("%q recorded green tip %q", tc.cmd, r.tip())
		}
	}
	if r.runs() != 3 {
		t.Errorf("runs = %d, want each red finish to really run (3)", r.runs())
	}
}

// write puts text in path (relative to the repo) without committing it.
func (r *scriptRepo) write(path, text string) {
	r.t.Helper()
	full := filepath.Join(r.dir, path)
	if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(full, []byte(text), 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// A green suite over a tree with a tracked change outside the run dir (staged
// or not) exits 0 but records no tip: the tip would vouch for HEAD, not for
// the tree that was tested.
func TestSuiteScriptDirtyTreeRecordsNoTip(t *testing.T) {
	r := newScriptRepo(t)
	r.write("a.go", "package a // edited\n")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 1 {
		t.Fatalf("unstaged change: exit %d, runs %d, want a green run", code, r.runs())
	}
	if r.tip() != "" {
		t.Errorf("unstaged change recorded green tip %q", r.tip())
	}
	r.git("add", "a.go")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 2 {
		t.Fatalf("staged change: exit %d, runs %d, want a green run", code, r.runs())
	}
	if r.tip() != "" {
		t.Errorf("staged change recorded green tip %q", r.tip())
	}
}

// A recorded tip does not skip a tree that has since gained an uncommitted
// change, and that run drops the stale tip.
func TestSuiteScriptDirtyTreeNeverSkips(t *testing.T) {
	r := newScriptRepo(t)
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 1 || r.tip() == "" {
		t.Fatalf("clean finish: exit %d, runs %d, tip %q, want a run that records a tip", code, r.runs(), r.tip())
	}
	r.write("a.go", "package a // edited\n")
	if code, out := r.suite(finishFlags, "true"); code != 0 || r.runs() != 2 {
		t.Fatalf("dirty finish: exit %d, runs %d, out %q, want a real run, not a skip", code, r.runs(), out)
	}
	if r.tip() != "" {
		t.Errorf("stale green tip %q survived a run over a dirty tree", r.tip())
	}
}

// Only tracked changes outside the run dir block: a tracked file edited under
// the run dir and an untracked file anywhere leave the tree clean.
func TestSuiteScriptRunDirChangesStayClean(t *testing.T) {
	r := newScriptRepo(t)
	r.commit(scriptRunDir+"/run.md", "run\n")
	r.write(scriptRunDir+"/run.md", "run, edited\n")
	r.write("scratch.txt", "untracked\n")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 1 {
		t.Fatalf("first finish: exit %d, runs %d, want a real run", code, r.runs())
	}
	if r.tip() != r.git("rev-parse", "HEAD") {
		t.Fatalf("green tip %q, want HEAD: run-dir and untracked changes are not dirt", r.tip())
	}
	if code, _ := r.suite(finishFlags, "true"); code != suiteExitSkipped || r.runs() != 1 {
		t.Errorf("second finish: exit %d, runs %d, want skipped", code, r.runs())
	}
}

// The old param names still bind the suite for one release: a run given only
// sweepCommand and test-command runs the same command at both sites.
func TestSuiteParamOldNamesStillBind(t *testing.T) {
	r := newTopRun(t)
	delete(r.params, SuiteParam)
	r.params["sweepCommand"], r.params["test-command"] = "make check", "make check"
	tr := sweepRun(t, r, nil, wftest.SubmitAt("ReportDraft", topDraftOut{Path: demoPath(ReportPath), Tip: "tip1"}),
		wftest.SubmitAt("UpstreamFeedback", FeedbackDraft{Title: "t", Body: "b"}), wftest.AnswerAt("finish/Menu", "keep"))
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	var ran int
	for _, e := range wftest.Applied(r.world) {
		if e.Adapter == "shell" && strings.Contains(argvString(e), suiteScript) {
			ran++
			if !strings.Contains(argvString(e), "make check") {
				t.Errorf("suite ran %q, want the aliased command", argvString(e))
			}
		}
	}
	if ran != 2 {
		t.Errorf("suite ran %d times, want the sweep and the finish (2)", ran)
	}
}
