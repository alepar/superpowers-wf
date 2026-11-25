package superauto

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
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
	suiteReceiptIs(w, code)
}

func TestBothSitesUseSuiteStep(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
	// ReportStatusSnapshot is the other detached command: wf status takes the
	// run's lock, which an inline command would wait on.
	if want := []string{"ReportStatusSnapshot", "ReportSweep", "finish/VerifyTests", "super-code/RoundSuite", "super-code/StandaloneSuite", "super-design/ScopeUsage"}; !slices.Equal(got, want) {
		t.Errorf("detached states %v, want exactly %v", got, want)
	}
}

func TestSuiteKeyedIdempotentDetached(t *testing.T) {
	t.Parallel()
	for _, s := range []wf.StateView{topState(t, "ReportSweep"), finishState(t, "VerifyTests")} {
		if !slices.Equal(s.CommandKey, []string{"suite", "{run}"}) || !s.Idempotent || s.Detached != 60*time.Minute {
			t.Errorf("%s: key %v idempotent %v detached %v, want suite/{run}, idempotent, 60m", s.Name, s.CommandKey, s.Idempotent, s.Detached)
		}
	}
}

// A runner that died without a result file is replaced by a fresh launch: the
// keyed, idempotent suite is re-run with no manual verification.
func TestDeadSuiteRunnerReRunsWithoutManualVerification(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	fr := wftest.NewFakeRunner()
	fr.SetStatus(0, wf.DetachedDead, wf.RunResult{})
	tr := wftest.New(finishHarness(false), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t),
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

// Three dead launches settle unavailable evidence, which stalls without repair.
func TestDeadSuiteRunnerRunsOutTakesOnRed(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "unavailable")
	fr := wftest.NewFakeRunner()
	fr.SetStatus(0, wf.DetachedDead, wf.RunResult{})
	tr := sweepRun(t, r, fr, deadPasses(5)...)
	if count(tr.Route(), "SweepFix") != 0 || count(tr.Route(), "ReportSweep") != 1 {
		t.Fatalf("unavailable measurement must not diagnose: %v", tr.Route())
	}
	reportedNotReadyThrough(t, tr, r.world, "dead suite runner", "ReportStatusSnapshot") // the fake runner kills the detached snapshot too
	if suiteLaunches(fr) != 3 || len(runnerFailedResults(tr)) != 1 {
		t.Fatalf("suite launches %d failed receipts %v", suiteLaunches(fr), runnerFailedResults(tr))
	}
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalInstructionIssued && strings.Contains(string(rec.Data), string(wf.InstructionManualVerification)) {
			t.Errorf("dead suite requested manual verification: %s", rec.Data)
		}
	}
}

// ---------------------------------------------------------------- the sites

func TestFinishSkipsAfterGreenSweepAtSameTip(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	suiteExit(w, suiteExitSkipped)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "coordinator"))
	if tr.Terminal() != "finishHKept" {
		t.Fatalf("terminal %q, want finishHKept; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/VerifyTests", "finish/Menu")
	if slices.Contains(tr.Route(), "finish/StallStatus") {
		t.Errorf("a skipped suite stalled: %v", tr.Route())
	}
}

func TestFinishRunsAfterCodeChange(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	suiteExit(w, 0)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "coordinator"))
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

// A red or timed-out suite at a standalone finish goes on to the menu,
// reported, never a stall (fix-loop-depth §8).
func TestStandaloneFinishReportsRed(t *testing.T) {
	t.Parallel()
	for _, code := range []int{1, 124} {
		assetsRoot := skillsRootDir(t)
		params := finishParams(t)
		w := finishWorld(assetsRoot)
		suiteExit(w, code)
		tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
		finishReportsUnverified(t, tr, w)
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
	opts := append([]wftest.Option{wftest.WithOptions(Options{Autonomous: true, SkipCodeRoast: true}), wftest.WithAssets(r.skills), wftest.WithParams(r.params),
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

// A red sweep gets one repair; still red, it is reported not ready and the
// run goes on to the finish menu (fix-loop-depth §8).
func TestRedSweepFixesOnceThenReportsNotReady(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "fail", "fail")
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), codeDrained(), wftest.SubmitAt("SweepFix", repairDiagnosis(false)))
	if count(tr.Route(), "ReportSweep") != 2 || count(tr.Route(), "SweepRepairCode") != 1 {
		t.Fatalf("route %v", tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "ReportSweep", "SweepFix", "SweepRepairCode", "SweepRepairCollect", "ReportSweep", "ReportRender")
	reportedNotReady(t, tr, r.world, "red after its repair")
}

// A diagnosis that proposes no reviewed repair cannot rerun or inherit green:
// the report says not ready.
func TestSweepFixNotFixedReSweepsOnce(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "fail", "pass")
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", topSweepFixOut{Fixed: false}))
	if count(tr.Route(), "ReportSweep") != 1 {
		t.Fatalf("no repair re-measured: %v", tr.Route())
	}
	reportedNotReady(t, tr, r.world, "no reviewed repair")
}

// The obsolete fixed bit cannot authorize direct edits or another measurement.
func TestSweepFixNotFixedThenRedReportsNotReady(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "fail")
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", topSweepFixOut{Fixed: true}))
	if count(tr.Route(), "ReportSweep") != 1 || slices.Contains(tr.Route(), "SweepRepairCode") {
		t.Fatalf("legacy fixed bit authorized repair: %v", tr.Route())
	}
	reportedNotReady(t, tr, r.world, "legacy fixed bit")
}

func TestTimedOutSuiteTakesOnRed(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	repairWorld(t, r, "unavailable")
	fr := wftest.NewFakeRunner()
	base := time.Date(2026, 11, 7, 12, 0, 0, 0, time.UTC)
	clock := wftest.WithClock(func() time.Time { return base.Add(2 * time.Hour * time.Duration(len(fr.Started()))) })
	tr := sweepRunWith(t, r, fr, []wftest.Option{clock}, wftest.Resume())
	if count(tr.Route(), "ReportSweep") != 1 || count(tr.Route(), "SweepFix") != 0 {
		t.Fatalf("timeout started repair: %v", tr.Route())
	}
	reportedNotReadyThrough(t, tr, r.world, "timed-out suite", "ReportStatusSnapshot") // the fake runner kills the detached snapshot too
	if suiteLaunches(fr) != 1 || len(fr.Terminated()) != 1 {
		t.Fatalf("suite launches %d terminations %d", suiteLaunches(fr), len(fr.Terminated()))
	}
}

// ---------------------------------------------------------------- the script

// scriptRepo is a git repo with one commit, and the suite helper's argv bound
// to it. The run records root is a directory outside the repo, where the suite
// receipt lives.
type scriptRepo struct {
	t       *testing.T
	dir     string
	log     string       // outside the repo, so the run log is never a code change
	records string       // outside the repo: the {records} root
	last    wf.RunResult // the latest suite run's result, as the receipt effect wrote it
}

const scriptRunDir = "docs/superpowers/runs/demo"

func newScriptRepo(t *testing.T) *scriptRepo {
	t.Helper()
	isolate(t)
	r := &scriptRepo{t: t, dir: t.TempDir(), log: filepath.Join(t.TempDir(), "ran.log"), records: t.TempDir()}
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

// receiptPath is where the engine's receipt effect puts the suite result.
func (r *scriptRepo) receiptPath() string { return filepath.Join(r.records, "suite-receipt.json") }

// suite runs the helper's argv in the repo with the suite command cmd, which
// also appends a line to the run log so a test sees whether it really ran. Like
// the site's Route, it then writes the result as the suite receipt.
func (r *scriptRepo) suite(f SuiteFlags, cmd string) (int, string) {
	r.t.Helper()
	argv := slices.Clone(helperArgv(r.t, f))
	for i, a := range argv {
		if a == wf.PathTemplate("{records}") {
			a = "{records}" // this shell-only test substitutes the typed argument directly
		}
		a = strings.ReplaceAll(a, "{suite-command}", "echo run >> "+r.log+"; "+cmd)
		a = strings.ReplaceAll(a, "{records}", r.records)
		argv[i] = strings.ReplaceAll(a, "{slug}", "demo")
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = r.dir
	c.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
	out, err := c.Output()
	code := 0
	if ee, ok := err.(*exec.ExitError); ok {
		code = ee.ExitCode()
	} else if err != nil {
		r.t.Fatal(err)
	}
	r.last = wf.RunResult{Exit: code, Stdout: string(out)}
	r.writeReceipt(r.last)
	return code, string(out)
}

func (r *scriptRepo) writeReceipt(run wf.RunResult) {
	r.t.Helper()
	b, err := json.Marshal(run)
	if err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(r.receiptPath(), b, 0o644); err != nil {
		r.t.Fatal(err)
	}
}

// measurement is what the latest suite run printed.
func (r *scriptRepo) measurement() SuiteMeasurement {
	r.t.Helper()
	m, err := ParseSuiteReceipt(r.last)
	if err != nil {
		r.t.Fatalf("latest suite run printed no measurement: %v\n%s", err, r.last.Stdout)
	}
	return m
}

// evidence is the latest receipt read against the identity observed now, as the
// standalone steps read it.
func (r *scriptRepo) evidence() SuiteEvidence {
	r.t.Helper()
	identity, err := CaptureSuiteIdentity(context.Background(), r.dir, r.records)
	if err != nil {
		r.t.Fatal(err)
	}
	receipt, err := os.ReadFile(r.receiptPath())
	if err != nil {
		r.t.Fatal(err)
	}
	b, err := json.Marshal(identity)
	if err != nil {
		r.t.Fatal(err)
	}
	return NewSuiteEvidence(shell.Result{Stdout: string(receipt)}, shell.Result{Stdout: string(b)})
}

func (r *scriptRepo) runs() int {
	b, _ := os.ReadFile(r.log)
	return strings.Count(string(b), "run\n")
}

var (
	sweepFlags  = SuiteFlags{OnRed: SuiteFixOnce}
	finishFlags = SuiteFlags{OnRed: SuiteStall, SkipIfGreen: true}
)

// The sweep prints its measurement and the receipt carries it; the finish at an
// unchanged identity skips, and after any new commit it runs and measures the
// new tip. A skip prints the reused measurement again, so its own receipt still
// carries the green measurement and a later finish skips as well.
func TestSuiteScriptSkipsAtTheGreenTipOnly(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 1 {
		t.Fatalf("first finish: exit %d, runs %d, want a real run (no receipt)", code, r.runs())
	}
	green := r.measurement()
	if green.Tip != r.git("rev-parse", "HEAD") || green.Status != "pass" {
		t.Fatalf("measurement %+v, want a pass at HEAD", green)
	}
	for i := 0; i < 2; i++ {
		if code, out := r.suite(finishFlags, "true"); code != suiteExitSkipped || r.runs() != 1 || !strings.Contains(out, "skipped: green at "+green.Tip) {
			t.Fatalf("unchanged tip, finish %d: exit %d, runs %d, out %q, want skipped (exit 10) with no run", i+2, code, r.runs(), out)
		}
		if got := r.measurement(); got != green {
			t.Fatalf("skip %d printed %+v, want the reused %+v", i+1, got, green)
		}
	}
	r.commit("b.go", "package b\n")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 2 {
		t.Errorf("code change: exit %d, runs %d, want a real run", code, r.runs())
	}
	if got := r.measurement(); got.Tip != r.git("rev-parse", "HEAD") || got.Tip == green.Tip {
		t.Errorf("tip %q after the re-run, want the new HEAD", got.Tip)
	}
}

// Any new commit re-runs: the run records live outside the tree, so a commit
// under the run directory is a change to the tree like any other.
func TestSuiteScriptEveryCommitRuns(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	r.suite(finishFlags, "true")
	r.commit(scriptRunDir+"/report.md", "report\n")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 2 {
		t.Errorf("run-dir commit: exit %d, runs %d, want a real run", code, r.runs())
	}
}

// The sweep never skips: it is the run that measures.
func TestSuiteScriptSweepNeverSkips(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	for i := 1; i <= 2; i++ {
		if code, _ := r.suite(sweepFlags, "true"); code != 0 || r.runs() != i {
			t.Fatalf("sweep %d: exit %d, runs %d, want a real run each time", i, code, r.runs())
		}
	}
}

// A red suite passes its exit code on and is never green; a suite that exits
// 10 itself is red, never mistaken for a skip. No red receipt lets a later
// finish skip.
func TestSuiteScriptRedNeverSkips(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	for _, tc := range []struct {
		cmd    string
		want   int
		status string
	}{{"exit 1", 1, "fail"}, {"exit 124", 124, "unavailable"}, {"exit 10", 1, "fail"}} {
		if code, _ := r.suite(finishFlags, tc.cmd); code != tc.want {
			t.Errorf("%q: exit %d, want %d", tc.cmd, code, tc.want)
		}
		if m := r.measurement(); m.Status != tc.status || m.Exit != tc.want {
			t.Errorf("%q measured %+v, want status %s exit %d", tc.cmd, m, tc.status, tc.want)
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

// A green suite over a tree with a change outside the commits (staged or not)
// exits 0 but measures invalid: the tip would vouch for HEAD, not for the tree
// that was tested. Invalid never skips.
func TestSuiteScriptDirtyTreeIsInvalid(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	r.write("a.go", "package a // edited\n")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 1 {
		t.Fatalf("unstaged change: exit %d, runs %d, want a green run", code, r.runs())
	}
	if m := r.measurement(); m.Status != "invalid" {
		t.Errorf("unstaged change measured %+v, want invalid", m)
	}
	r.git("add", "a.go")
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 2 {
		t.Fatalf("staged change: exit %d, runs %d, want a green run, not a skip", code, r.runs())
	}
	if m := r.measurement(); m.Status != "invalid" {
		t.Errorf("staged change measured %+v, want invalid", m)
	}
}

// A dirty tree's identity names its first suiteDirtyCap paths and counts them
// all (9 deleted tracked files stopped bl-sonnet's sweep as INVALID with no
// path named); a clean tree's identity carries neither field, so receipts
// written before the fields existed still compare equal for the skip.
func TestSuiteScriptDirtyTreeNamesPaths(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	for i := range 12 {
		r.commit(fmt.Sprintf(".beads/f%02d", i), "x\n")
	}
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.measurement().Status != "pass" {
		t.Fatalf("clean finish: exit %d, measured %+v", code, r.measurement())
	}
	if strings.Contains(r.last.Stdout, `"dirty`) {
		t.Errorf("a clean identity carries dirty fields:\n%s", r.last.Stdout)
	}
	if err := os.RemoveAll(filepath.Join(r.dir, ".beads")); err != nil {
		t.Fatal(err)
	}
	if code, _ := r.suite(finishFlags, "true"); code != 0 {
		t.Fatalf("dirty finish: exit %d", code)
	}
	m := r.measurement()
	var want []string
	for i := range suiteDirtyCap {
		want = append(want, fmt.Sprintf(".beads/f%02d", i))
	}
	for _, id := range []SuiteIdentity{m.Before, m.After} {
		if id.Client.Clean || id.Client.DirtyCount != 12 || id.Client.Dirty != strings.Join(want, "\n") || id.Engine.DirtyCount != 0 {
			t.Errorf("dirty identity %+v, want 12 paths, the first %d named", id.Client, suiteDirtyCap)
		}
	}
	if m.Status != "invalid" {
		t.Errorf("measured %s, want invalid", m.Status)
	}
}

// However long the dirty paths, an identity's list stays within 4096 bytes of
// whole quoted ASCII lines; the count is still every path.
func TestSuiteScriptDirtyListBounded(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	deep := strings.Repeat("каталог-длинное-имя/", 15)
	for i := range 10 {
		r.write(fmt.Sprintf("%sf%02d", deep, i), "x\n")
	}
	if code, _ := r.suite(finishFlags, "true"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	c := r.measurement().After.Client
	if c.DirtyCount != 10 || len(c.Dirty) > 4096 || c.Dirty == "" {
		t.Fatalf("bounded list: count %d, %d bytes", c.DirtyCount, len(c.Dirty))
	}
	for _, line := range strings.Split(c.Dirty, "\n") {
		if !regexp.MustCompile(`^"[^"]*/f0[0-9]"$`).MatchString(line) {
			t.Errorf("not a whole quoted path: %q", line)
		}
		for _, b := range []byte(line) {
			if b >= 0x80 {
				t.Fatalf("non-ASCII byte in %q", line)
			}
		}
	}
}

// A passing receipt does not skip a tree that has since gained an uncommitted
// change.
func TestSuiteScriptDirtyTreeNeverSkips(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	if code, _ := r.suite(finishFlags, "true"); code != 0 || r.runs() != 1 || r.measurement().Status != "pass" {
		t.Fatalf("clean finish: exit %d, runs %d, want a run that passes", code, r.runs())
	}
	r.write("a.go", "package a // edited\n")
	if code, out := r.suite(finishFlags, "true"); code != 0 || r.runs() != 2 {
		t.Fatalf("dirty finish: exit %d, runs %d, out %q, want a real run, not a skip", code, r.runs(), out)
	}
	if m := r.measurement(); m.Status == "pass" {
		t.Errorf("a run over a dirty tree measured %+v", m)
	}
}

// The suite writes no file: the receipt, which the site writes from the result,
// is the only carrier, and the tree stays clean.
func TestSuiteScriptWritesNoFile(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	if code, _ := r.suite(sweepFlags, "true"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	if err := os.Remove(r.receiptPath()); err != nil {
		t.Fatal(err)
	}
	if left, _ := os.ReadDir(r.records); len(left) != 0 {
		t.Errorf("the suite wrote into the records root: %v", left)
	}
	if status := r.git("status", "--porcelain", "--untracked-files=all"); status != "" {
		t.Errorf("the suite left files in the tree: %s", status)
	}
}

// The measurement carries the command's wall time and the tip it tested.
func TestSuiteMeasurementCarriesDurationAndTip(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	if code, _ := r.suite(sweepFlags, "sleep 0.3"); code != 0 {
		t.Fatalf("exit %d", code)
	}
	m := r.measurement()
	if m.Tip != r.git("rev-parse", "HEAD") || m.Before.Client.Revision != m.Tip {
		t.Errorf("tip %q, want HEAD %q", m.Tip, r.git("rev-parse", "HEAD"))
	}
	if m.DurationMs < 250 || m.DurationMs > 30_000 {
		t.Errorf("durationMs %d, want about 300 for a 0.3s command", m.DurationMs)
	}
	last := strings.Split(strings.TrimRight(r.last.Stdout, "\n"), "\n")
	if !strings.HasPrefix(last[len(last)-1], suiteMeasurementPrefix) {
		t.Errorf("the measurement is not the last stdout line: %q", last[len(last)-1])
	}
}

// The skip is driven by the receipt alone: a hand-made receipt that says pass at
// the fresh identity skips, with no measurement file anywhere; a receipt that
// says fail, or names another identity, runs. Resume reads the same file.
func TestSuiteScriptSkipIsDrivenByTheReceipt(t *testing.T) {
	t.Parallel()
	r := newScriptRepo(t)
	identity, err := CaptureSuiteIdentity(context.Background(), r.dir, r.records)
	if err != nil {
		t.Fatal(err)
	}
	receipt := func(m SuiteMeasurement) {
		line, _ := json.Marshal(m)
		r.writeReceipt(wf.RunResult{Stdout: "suite output\n" + suiteMeasurementPrefix + string(line) + "\n"})
	}
	green := SuiteMeasurement{Before: identity, After: identity, Command: "true", Status: "pass", Tip: identity.Client.Revision, DurationMs: 7}
	receipt(green)
	if code, out := r.suite(finishFlags, "true"); code != suiteExitSkipped || r.runs() != 0 || !strings.Contains(out, "skipped: green at "+identity.Client.Revision) {
		t.Fatalf("fake green receipt: exit %d, runs %d, out %q, want a skip", code, r.runs(), out)
	}
	if got := r.measurement(); got != green {
		t.Errorf("the skip printed %+v, want the receipt's %+v", got, green)
	}
	moved := green
	moved.After.Client.Revision = strings.Repeat("0", 40)
	red := green
	red.Status, red.Exit = "fail", 1
	for name, m := range map[string]SuiteMeasurement{"another identity": moved, "a fail": red} {
		receipt(m)
		before := r.runs()
		if code, _ := r.suite(finishFlags, "true"); code == suiteExitSkipped || r.runs() != before+1 {
			t.Errorf("fake receipt with %s skipped: exit %d", name, code)
		}
	}
	for name, content := range map[string]string{"garbage": "not json", "no measurement line": `{"Exit":0,"Stdout":"ok\n"}`, "bad measurement line": `{"Exit":0,"Stdout":"suite-measurement: {oops"}`} {
		if err := os.WriteFile(r.receiptPath(), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
		before := r.runs()
		if code, _ := r.suite(finishFlags, "true"); code == suiteExitSkipped || r.runs() != before+1 {
			t.Errorf("%s receipt skipped: exit %d", name, code)
		}
	}
}

// The old param names still bind the suite for one release: a run given only
// sweepCommand and test-command runs the same command at both sites.
func TestSuiteParamOldNamesStillBind(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	delete(r.params, SuiteParam)
	r.params["sweepCommand"], r.params["test-command"] = "make check", "make check"
	tr := sweepRun(t, r, nil,
		wftest.AnswerAt("finish/Menu", "coordinator"))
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

// suiteLaunches counts the fake runner's suite launches: the not-ready report
// path launches the detached status snapshot on the same runner too.
func suiteLaunches(fr *wftest.FakeRunner) int {
	n := 0
	for _, req := range fr.Started() {
		if !slices.Equal(req.Argv, []string{"true"}) { // the status snapshot step's no-op
			n++
		}
	}
	return n
}
