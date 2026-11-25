package tinycalc_test

import (
	"encoding/base64"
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

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/gh"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/internal/testroot"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The offline eval: the full super-auto definition on the engine against real
// git and bd, answered by the tinycalc oracle table. No model is called.

// skipWithout fails without git, bd or go (a runner missing them would otherwise
// report green with the whole tier skipped) unless SUPER_SMOKE_ALLOW_MISSING_TOOLS=1
// opts out, as cmd/super/main_test.go does.
func TestMain(m *testing.M) {
	// A run names its harness explicitly; the session that launched the tests must not pick one.
	for _, k := range []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_THREAD_ID"} {
		os.Unsetenv(k)
	}
	// git, bd and gh run under one isolated root for the whole binary, so the
	// whole-run tests need no per-test t.Setenv and run in parallel.
	root, err := evalenv.IsolateProcess()
	if err != nil {
		fmt.Fprintln(os.Stderr, "tinycalc tests: isolating the process environment:", err)
		os.Exit(1)
	}
	sharedRoot = root
	code := m.Run()
	testroot.CleanupSuperBinary()
	evalenv.RemoveRoot(root)
	os.Exit(code)
}

// sharedRoot is the process root of TestMain's isolation; shared runs live
// under it, outside any one test's TempDir, so every test reading them may
// outlive the test that started them.
var sharedRoot string

func skipWithout(t *testing.T) {
	t.Helper()
	for _, tool := range []string{"git", "bd", "go"} {
		if _, err := exec.LookPath(tool); err != nil {
			if os.Getenv("SUPER_SMOKE_ALLOW_MISSING_TOOLS") == "1" {
				t.Skipf("%s is not on PATH; skipping the offline super-auto eval (SUPER_SMOKE_ALLOW_MISSING_TOOLS=1)", tool)
			}
			t.Fatalf("%s is not on PATH: the offline super-auto eval needs git, bd and go (set SUPER_SMOKE_ALLOW_MISSING_TOOLS=1 to skip it)", tool)
		}
	}
}

// skillsRoot is the absolute path of the checked-in stub skills root.
func skillsRoot(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "testdata", "skills"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func sh(t *testing.T, dir string, argv ...string) {
	t.Helper()
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %v\n%s", argv, err, out)
	}
}

// evalRun is one finished (or failed) offline run.
type evalRun struct {
	dir, stateDir string
	run           wf.RunID
	status        wf.RunStatus
	err           error
}

// runEval builds the fixture repo, drives super-auto with table and returns the
// outcome. The env of git and bd is pinned under a temp HOME.
func runEval(t *testing.T, table oracle.Table) evalRun { return runEvalAt(t, table, skillsRoot(t)) }

// runEvalAt is runEval over the skills root at root: the checked-in stub, or
// the real 6.8 root the real-root tier names.
func runEvalAt(t *testing.T, table oracle.Table, root string) evalRun {
	t.Helper()
	dir := fixtureRepo(t)
	return driveDef(t, table, dir, filepath.Join(dir, ".workflow"), superauto.Definition(), root, map[string]string{
		"slug": "tinycalc", "goal": tinycalc.Idea(), "runTag": "t1", "tools": "subagents",
		"skillVersion": "6.8", "pluginRepo": "offline/none", "pluginRef": "main", "repo": ".", "base": "main",
		"sweepCommand": "go test ./...", "test-command": "go test ./...",
	})
}

// fixtureRepo builds the tinycalc fixture repo (git, bd tracker, local
// origin) under a temp dir; TestMain pinned the env of git and bd.
func fixtureRepo(t *testing.T) string {
	t.Helper()
	return fixtureRepoIn(t, t.TempDir())
}

// fixtureRepoIn is fixtureRepo under root.
func fixtureRepoIn(t *testing.T, root string) string {
	t.Helper()
	skipWithout(t)
	dir := filepath.Join(root, "repo")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := tinycalc.WriteFixture(dir); err != nil {
		t.Fatal(err)
	}
	sh(t, dir, "git", "init", "-q", "-b", "main")
	sh(t, dir, "bd", "init", "--quiet", "--prefix", "tc")
	sh(t, dir, "git", "add", "-A")
	sh(t, dir, "git", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "fixture")
	// A local bare origin, as a real project has.
	origin := filepath.Join(root, "origin.git")
	sh(t, dir, "git", "init", "-q", "--bare", "-b", "main", origin)
	sh(t, dir, "git", "remote", "add", "origin", origin)
	sh(t, dir, "git", "push", "-q", "origin", "main")
	sh(t, dir, "git", "remote", "set-head", "origin", "main")
	return dir
}

// driveDef starts d in dir with params over a FileJournal in stateDir and
// drives it with table to its end.
func driveDef(t *testing.T, table oracle.Table, dir, stateDir string, d *wf.Def, root string, params map[string]string) evalRun {
	t.Helper()
	return driveDefOn(t, table, dir, stateDir, d, root, params, "claude", nil)
}

// driveDefOn is driveDef on the named harness with an optional --model-map.
func driveDefOn(t *testing.T, table oracle.Table, dir, stateDir string, d *wf.Def, root string, params map[string]string, harness string, modelMap map[string]string) evalRun {
	t.Helper()
	if slices.Contains(wf.Inspect(d).Params, "measurementExecutable") {
		params["measurementExecutable"] = testroot.SuperBinary(t, "../..")
	}
	// ./super run derives the environment facts by probing; the offline eval
	// states them, so no run depends on the host's network.
	for f, v := range superauto.StatedEnvFacts() {
		if _, ok := params[f]; !ok {
			params[f] = v
		}
	}
	// An eval run records its supervisor as the coordinator (finish-menu plan):
	// the finish hands the branch off, discarding the message, and merges nothing.
	for f, v := range superauto.StatedCoordinator("eval-supervisor", "cat >/dev/null") {
		if _, ok := params[f]; !ok {
			params[f] = v
		}
	}
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{
		fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{}),
		// gh names a binary that does not exist: the plugin.json read classifies as
		// unavailable (the skill state is "unknown", the run continues degraded),
		// so the run never reaches the network and any gh effect would fail loudly.
		gh.Runtime(gh.Config{Bin: "gh-absent-offline-eval"}), bd.Runtime(bd.Config{}),
	} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	n := 0
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{d},
		Assets:    root,
		Harness:   harness,
		ModelMap:  modelMap,
		Workspace: dir,
		// {records} binds under the run's directory, as the CLI sets it.
		RunDir: func(run wf.RunID) string { return filepath.Join(stateDir, "runs", string(run)) },
		Clock:  func() time.Time { now = now.Add(time.Second); return now },
		Nonce:  func() string { n++; return fmt.Sprintf("n%04d", n) },
	})
	run, err := x.Run(d, params, superauto.Options{Autonomous: true})
	if err != nil {
		t.Fatalf("starting the run: %v", err)
	}
	env := oracle.Env{
		Dir: dir,
		RunBd: func(args ...string) ([]byte, error) {
			cmd := exec.Command("bd", args...)
			cmd.Dir = dir
			return cmd.Output()
		},
		Advance: func() { now = now.Add(time.Hour) },
	}
	st, err := table.Drive(freshClaims{x}, run, env)
	if err != nil {
		logTail(t, stateDir, run)
	}
	return evalRun{dir: dir, stateDir: stateDir, run: run, status: st, err: err}
}

// freshClaims is the executor the oracle drives: after each Next it reports the
// context mode the issued started template names (always fresh) for every
// agent unit, as a coordinator filling that template does. Next has already
// claimed the unit as the wave; started only adds the mode.
type freshClaims struct{ wf.Executor }

func (f freshClaims) Next(run wf.RunID, child string) ([]wf.Instruction, error) {
	ins, err := f.Executor.Next(run, child)
	for _, in := range ins {
		if err == nil && in.Kind == wf.InstructionAgent {
			err = f.Executor.Started(run, in.Name, wf.Claim{Harness: "wave", Session: "wave", Agent: "wave", Context: wf.ContextFresh})
		}
	}
	return ins, err
}

// logTail logs the last records of a run that failed to finish, to find where it stopped.
func logTail(t *testing.T, stateDir string, run wf.RunID) {
	recs, err := verify.ReadJournal(stateDir, run)
	if err != nil {
		return
	}
	for _, rec := range recs[max(0, len(recs)-12):] {
		d := string(rec.Data)
		if len(d) > 300 {
			d = d[:300] + "..."
		}
		t.Logf("journal seq %d %s inst=%q state=%q %s", rec.Seq, rec.Kind, rec.Instance, rec.State, d)
	}
}

func kinds(t *testing.T, r evalRun) []wf.JournalKind {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	var ks []wf.JournalKind
	for _, rec := range recs {
		ks = append(ks, rec.Kind)
	}
	return ks
}

// assertDomainScout checks the design roast's triage activated its domain
// lane: no triage refusal, and an extra-scout prompt carrying the domain
// category the template was filled with.
func assertDomainScout(t *testing.T, r evalRun) {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	var found bool
	for _, rec := range recs {
		if rec.State == "RoastTriage" && rec.Kind == wf.JournalRefused {
			t.Errorf("triage was refused at seq %d: %s", rec.Seq, rec.Data)
		}
		if rec.Kind != wf.JournalInstructionIssued || rec.State != "RoastScoutRun" || !strings.Contains(rec.Instance, "/RoastExtraScouts[") {
			continue
		}
		var d wf.InstructionIssuedData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(d.Prompt, "domain:integer-arithmetic") {
			found = true
		}
	}
	if !found {
		t.Error("no extra-scout prompt carries domain:integer-arithmetic: the design roast's domain lane did not run")
	}
}

// roastRefusals lists every refused submission of a scout, dedupe or seat
// state, with its seq and reasons. A scripted answer that follows the real
// prompt is never refused, so any entry is a schema/prompt disagreement.
func roastRefusals(t *testing.T, r evalRun) []string {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	var out []string
	for _, rec := range recs {
		if rec.Kind != wf.JournalRefused {
			continue
		}
		name := rec.State[strings.LastIndex(rec.State, "/")+1:]
		if name != "RoastScoutRun" && name != "RoastDedupe" && name != "RoastSeatJudge" {
			continue
		}
		var d wf.RefusedData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		out = append(out, fmt.Sprintf("seq %d %s refused: %v", rec.Seq, rec.State, d.Reasons))
	}
	return out
}

// checkRoastReachedDedupe fails on any roast refusal and requires that a
// deduper was shown the scouts' findings (their claims).
func checkRoastReachedDedupe(t *testing.T, r evalRun) {
	t.Helper()
	for _, f := range roastRefusals(t, r) {
		t.Error(f)
	}
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if rec.Kind != wf.JournalInstructionIssued || !strings.HasSuffix(rec.State, "RoastDedupe") {
			continue
		}
		var d wf.InstructionIssuedData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(d.Prompt, `"claim":`) {
			return
		}
	}
	t.Error("no RoastDedupe instruction carried a scout finding (\"claim\"): the scouts' findings never reached the deduper")
}

// checkRoastJudgesSawClaims requires that a judge seat was shown a finding's
// claim and evidence, the fields its prompt asks it to verify.
func checkRoastJudgesSawClaims(t *testing.T, r evalRun) {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	for _, rec := range recs {
		if rec.Kind != wf.JournalInstructionIssued || !strings.HasSuffix(rec.State, "RoastSeatJudge") {
			continue
		}
		var d wf.InstructionIssuedData
		if err := json.Unmarshal(rec.Data, &d); err != nil {
			t.Fatal(err)
		}
		if strings.Contains(d.Prompt, `"claim":`) && strings.Contains(d.Prompt, `"evidence":`) {
			return
		}
	}
	t.Error("no RoastSeatJudge instruction carried a finding's claim and evidence")
}

func TestOfflineSuperAuto(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	r := sharedRun(t)
	if r.err != nil {
		t.Fatalf("driving the run: %v", r.err)
	}
	// verify reads the FileJournal the engine wrote.
	res, err := verify.Verify(r.stateDir, r.run, r.dir, tinycalc.Expectation, superauto.Surface())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Failed {
		t.Errorf("verify %s: %s", f.Check, f.Detail)
	}
	if len(res.Failed) > 0 {
		logTail(t, r.stateDir, r.run)
	}
	assertDomainScout(t, r)

	checkRoastReachedDedupe(t, r)
	checkRoastJudgesSawClaims(t, r)
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	var auto, designRoast, codeRoast, readinessRecords int
	scopeGrades := map[string]int{}
	var computed superauto.FinalReview
	var answers []string
	for _, rec := range recs {
		switch rec.Kind {
		case wf.JournalAutoAnswered:
			auto++
			var d wf.AutoAnsweredData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			answers = append(answers, d.Answer)
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			if d.Effect.Adapter == "gh" {
				t.Errorf("gh effect %s was issued at seq %d; finish must keep the branch", d.Effect.Op, rec.Seq)
			}
			if d.Effect.Adapter == "shell" && strings.Contains(fmt.Sprint(d.Effect.Args["argv"]), "final-readiness") {
				stdin, _ := d.Effect.Args["stdin"].(string)
				raw, err := base64.StdEncoding.DecodeString(stdin)
				if err != nil {
					t.Fatal(err)
				}
				if err := json.Unmarshal(raw, &computed); err != nil {
					t.Fatal(err)
				}
				readinessRecords++
			}
		case wf.JournalChildSettled:
			var d wf.ChildSettledData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			switch d.State {
			case "DesignRoast":
				designRoast++
			case "RoastCode":
				codeRoast++
			case "ScopeGradeDesign", "ScopeGradeFirstReview":
				if d.Terminal != "ScopeGradeProceed" {
					t.Errorf("%s settled at %s, want ScopeGradeProceed: %s", d.State, d.Terminal, d.Result)
				}
				scopeGrades[d.State]++
			}
		}
	}
	for _, state := range []string{"ScopeGradeDesign", "ScopeGradeFirstReview"} {
		if scopeGrades[state] != 1 {
			t.Errorf("%s settled %d times, want exactly one scope grade", state, scopeGrades[state])
		}
	}
	// Every gate is green in the scripted run: Go computes ready, and the finish menu
	// (human acceptance) is still to come.
	if readinessRecords != 1 || !computed.Ready || computed.Acceptance.State != superauto.AcceptancePending {
		t.Errorf("computed readiness (%d records): ready=%v acceptance=%q reasons=%q, want one record, ready with acceptance pending",
			readinessRecords, computed.Ready, computed.Acceptance.State, computed.ReadyReasons)
	}
	// The finish drafts no upstream feedback (the user's ruling, 2026-11-19):
	// no state of the run is a feedback step, and no gate parks or files a draft.
	for _, rec := range recs {
		if strings.Contains(rec.State, "Feedback") {
			t.Errorf("journal seq %d is at %s: the finish drafts no upstream feedback", rec.Seq, rec.State)
		}
	}
	if slices.Contains(answers, "park") || slices.Contains(answers, "file") {
		t.Errorf("auto-answered gates %v: no upstream-feedback draft is parked or filed", answers)
	}
	if auto == 0 {
		t.Error("the journal has no auto_answered record; the run is autonomous")
	}
	if designRoast == 0 || codeRoast == 0 {
		t.Errorf("want both roasts run: design-roast sub-runs %d, code-roast sub-runs %d", designRoast, codeRoast)
	}
}

func TestOfflineDeterministic(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	a := kinds(t, sharedRun(t))
	b := kinds(t, runEval(t, oracle.TinyCalc(tinycalc.Expectation)))
	if !slices.Equal(a, b) {
		t.Errorf("two runs differ: %d vs %d records", len(a), len(b))
	}
}

func TestUnansweredInstructionFailsNamingState(t *testing.T) {
	full := oracle.TinyCalc(tinycalc.Expectation)
	const state = "super-design/RootBrainstorm"
	if _, ok := full.Answers[state]; !ok {
		t.Fatalf("the table has no answer for %q to delete", state)
	}
	delete(full.Answers, state)
	r := runEval(t, full)
	if r.err == nil || !strings.Contains(r.err.Error(), state) {
		t.Fatalf("want an error naming %q, got %v", state, r.err)
	}
}

// TestSweepMeasuresTheRunBranch: the integration sweep and the finish test gate
// run in the integration worktree (the run branch), not the workspace root, and
// no agent after the Workspace state is told to work in the root.
func TestSweepMeasuresTheRunBranch(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	r := sharedRun(t)
	if r.err != nil {
		t.Fatalf("driving the run: %v", r.err)
	}
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	const worktree = ".worktrees/super-auto/tinycalc"
	var workspaceSeq int64
	dirs := map[string][]string{}
	agents := 0
	gradeDirs := map[string]bool{}
	for _, rec := range recs {
		switch rec.Kind {
		case wf.JournalAccepted:
			if rec.State == "Workspace" {
				workspaceSeq = rec.Seq
			}
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			dir, _ := d.Effect.Args["dir"].(string)
			dirs[rec.State] = append(dirs[rec.State], dir)
		case wf.JournalInstructionIssued:
			var d wf.InstructionIssuedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			agents++
			if workspaceSeq == 0 || rec.Seq < workspaceSeq {
				t.Errorf("%s was issued at seq %d, before the Workspace state (seq %d)", rec.State, rec.Seq, workspaceSeq)
			}
			// Task agents use their task worktrees. Graders receive isolated
			// unit directories in run state. The other agents work in the
			// integration worktree.
			want := filepath.Join(r.dir, worktree)
			switch rec.State {
			case "ScopeGradeReview":
				parent := filepath.Join(r.stateDir, "runs", string(r.run), "scope-grader-units")
				if filepath.Dir(d.Workspace) != parent || gradeDirs[d.Workspace] {
					t.Errorf("%s is told to work in %q, want a fresh unit directory under %q", rec.State, d.Workspace, parent)
				}
				gradeDirs[d.Workspace] = true
			case "Implement", "Review", "Rebase":
				want += "--task-"
				if !strings.HasPrefix(d.Workspace, want) {
					t.Errorf("%s is told to work in %q, want a task worktree %s<id>", rec.State, d.Workspace, want)
				}
			default:
				if d.Workspace != want {
					t.Errorf("%s is told to work in %q, want the integration worktree %q", rec.State, d.Workspace, want)
				}
			}
		}
	}
	if len(gradeDirs) < 2 {
		t.Errorf("scope grades used %d isolated unit workspaces, want at least one for each checkpoint", len(gradeDirs))
	}
	if agents == 0 {
		t.Fatal("no agent instruction was issued")
	}
	for _, state := range []string{"ReportSweep", "VerifyTests"} {
		got := dirs[state]
		if len(got) == 0 {
			t.Errorf("%s ran no command", state)
		}
		for _, dir := range got {
			if dir != worktree {
				t.Errorf("%s ran in %q, want the integration worktree %q", state, dir, worktree)
			}
		}
	}
}

// TestOfflinePrescribedTreeLandsWithoutScaffold: the leaves all append to
// calc.go and calc_test.go from the same tip, so their merges conflict. No
// anchored scaffold is committed to the run branch: the first failed merge is
// aborted by the git runtime and the task takes its Rebase route, and the
// finished tree still verifies clean with all three functions merged.
func TestOfflinePrescribedTreeLandsWithoutScaffold(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	r := sharedRun(t)
	if r.err != nil {
		t.Fatalf("driving the run: %v", r.err)
	}
	const worktree = ".worktrees/super-auto/tinycalc"
	logCmd := exec.Command("git", "log", "--format=%s", "super-auto/tinycalc")
	logCmd.Dir = filepath.Join(r.dir, worktree)
	subjects, err := logCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(strings.ToLower(string(subjects)), "scaffold") {
		t.Errorf("the run branch carries a scaffold commit:\n%s", subjects)
	}

	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	ops := map[int64]string{}
	failedMerges, rebases := 0, 0
	// The two report-status modes that read the final review must exit cleanly,
	// not by the gap path: --collect (0, bundle archived) and --acceptance (0, eligible).
	gated := map[string]int{}
	for _, rec := range recs {
		if rec.Kind == wf.JournalAccepted {
			for _, st := range []string{"ReportCollect", "RootAcceptance"} {
				if strings.HasSuffix(rec.State, st) {
					var d struct{ Output struct{ Exit int } }
					if err := json.Unmarshal(rec.Data, &d); err != nil {
						t.Fatal(err)
					}
					gated[st]++
					if d.Output.Exit != 0 {
						t.Errorf("%s exited %d on the real root, want 0", rec.State, d.Output.Exit)
					}
				}
			}
		}
	}
	for _, st := range []string{"ReportCollect", "RootAcceptance"} {
		if gated[st] == 0 {
			t.Errorf("the drive never ran %s", st)
		}
	}
	for _, rec := range recs {
		switch rec.Kind {
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			ops[rec.Seq] = d.Effect.Adapter + "." + d.Effect.Op
		case wf.JournalEffectResult:
			var d wf.EffectResultData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			if ops[d.Intent] == "git.merge" && d.Outcome == "failed" {
				failedMerges++
			}
		case wf.JournalInstructionIssued:
			if strings.HasSuffix(rec.State, "/Rebase") || rec.State == "Rebase" {
				rebases++
			}
		}
	}
	if failedMerges == 0 {
		t.Error("no git.merge failed: the parallel leaves were expected to conflict")
	}
	if rebases == 0 {
		t.Error("no Rebase instruction was issued: a failed merge must take the rebase route")
	}
	res, err := verify.Verify(r.stateDir, r.run, r.dir, tinycalc.Expectation, superauto.Surface())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Failed {
		t.Errorf("verify %s: %s", f.Check, f.Detail)
	}
	for _, fn := range []string{"Add", "Sub", "Mul"} {
		b, err := os.ReadFile(filepath.Join(r.dir, worktree, "calc.go"))
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(b), "func "+fn+"(") {
			t.Errorf("calc.go on the run branch lacks %s", fn)
		}
	}
}

// TestOfflineSpecSkipsKeyAbstractions checks the spec committed on the run branch.
func TestOfflineSpecSkipsKeyAbstractions(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	r := sharedRun(t)
	if r.err != nil {
		t.Fatalf("driving the run: %v", r.err)
	}
	wt := filepath.Join(r.dir, ".worktrees/super-auto/tinycalc")
	cmd := exec.Command("git", "show", "super-auto/tinycalc:docs/superpowers/specs/tinycalc/tinycalc-design.md")
	cmd.Dir = wt
	b, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(b), "\n## Key abstractions\n") {
		t.Errorf("fresh run committed a retired Key abstractions section:\n%s", b)
	}
}

// TestOfflineRunMDLivesInRecords: the run produces run.md itself, in the 6.8
// line format, under {records} beside the journal, never in the integration
// branch, and no run.md write fails (the phase and field writes and the
// create).
func TestOfflineRunMDLivesInRecords(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	r := sharedRun(t)
	if r.err != nil {
		t.Fatalf("driving the run: %v", r.err)
	}
	const worktree = ".worktrees/super-auto/tinycalc"
	wt := filepath.Join(r.dir, worktree)
	b, err := os.ReadFile(filepath.Join(r.stateDir, "runs", string(r.run), "records", "run.md"))
	if err != nil {
		t.Fatalf("the run left no run.md under {records}: %v", err)
	}
	for _, line := range []string{"# super-auto run — tinycalc", "codeMechanism: ordinary-subagents", "runTag: t1",
		"branch: super-auto/tinycalc", "base: main"} {
		if !strings.Contains(string(b), "\n"+line+"\n") && !strings.HasPrefix(string(b), line+"\n") {
			t.Errorf("run.md lacks the line %q:\n%s", line, b)
		}
	}
	if !strings.Contains(string(b), "\nphase: done\n") {
		t.Errorf("run.md ends the run at a phase other than done:\n%s", b)
	}
	logCmd := exec.Command("git", "log", "--format=%s", "super-auto/tinycalc")
	logCmd.Dir = wt
	subjects, err := logCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(subjects), "tinycalc: run.md") {
		t.Errorf("a run.md commit is on the run branch:\n%s", subjects)
	}
	// The run leaves no run record in the integration branch's tree.
	tree := exec.Command("git", "ls-tree", "-r", "--name-only", "super-auto/tinycalc")
	tree.Dir = wt
	files, err := tree.Output()
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range strings.Split(string(files), "\n") {
		if strings.HasPrefix(f, "docs/superpowers/runs/") || strings.HasPrefix(f, ".superpowers/") {
			t.Errorf("the integration branch holds a run record: %s", f)
		}
	}

	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	keys := map[int64]string{}
	checked := 0
	for _, rec := range recs {
		switch rec.Kind {
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			keys[rec.Seq] = d.Effect.Key
		case wf.JournalEffectResult:
			var d wf.EffectResultData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			key := keys[d.Intent]
			for _, p := range []string{"run-md/", "run-phase/", "run-field/"} {
				if !strings.HasPrefix(key, p) {
					continue
				}
				checked++
				if !d.OK {
					t.Errorf("effect %s failed: %s %s", key, d.Outcome, d.Error)
				}
			}
		}
	}
	if checked < 3 {
		t.Errorf("only %d run.md effects were checked: the walk is not reaching the phase writes", checked)
	}
}

// ---------------------------------------------------------------- real root

// buildSkillsDir is the build checkout's skills dir, "" when there is none.
func buildSkillsDir() string {
	bc, ok := superauto.Build()
	if !ok {
		return ""
	}
	return bc.SkillsDir
}

// snapshotTree lists every file under root with its size and mtime, to show
// the drive left the real skills root as it found it.
func snapshotTree(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		out = append(out, fmt.Sprintf("%s %d %d", p, info.Size(), info.ModTime().UnixNano()))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// TestOfflineSuperAutoRealRoot drives the whole of super-auto over the real
// real-root tier's skills root (go/internal/testroot): real scripts, real prompt files,
// the oracle answering in the formats a real agent writes. It must end Done,
// not merely at some terminal: a missing producer or an unfilled parameter
// stops the run at a Stopped terminal, and that is what this test exists to find.
func TestOfflineSuperAutoRealRoot(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	root := testroot.Resolve(t, buildSkillsDir())
	for _, tool := range []string{"node", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s is not on PATH; the real skills scripts need it", tool)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "_stub", "lib.sh")); err == nil {
		t.Fatalf("%s is the stub root, not the real one", root)
	}
	before := snapshotTree(t, root)

	table := oracle.TinyCalc(tinycalc.Expectation)
	placeholder := regexp.MustCompile(`\{\{[A-Za-z][A-Za-z0-9_]*\}\}`)
	var bad []string
	for state, ans := range table.Answers {
		table.Answers[state] = func(in wf.Instruction, env oracle.Env) (json.RawMessage, error) {
			if ps := superauto.BracketParams(in.Prompt); len(ps) > 0 {
				bad = append(bad, fmt.Sprintf("%s: unfilled bracket parameter(s) %v", in.State, ps))
			}
			// The reporter prompt documents the unrendered form of its independence line
			// in prose (the literal text `{{INDEPENDENCE}}`); that mention is guidance, not a hole.
			if token := placeholder.FindString(strings.ReplaceAll(in.Prompt, "`{{INDEPENDENCE}}`", "")); token != "" {
				bad = append(bad, fmt.Sprintf("%s: unfilled placeholder %q", in.State, token))
			}
			return ans(in, env)
		}
	}
	r := runEvalAt(t, table, root)
	for _, b := range slices.Compact(slices.Sorted(slices.Values(bad))) {
		t.Error(b)
	}
	if r.err != nil {
		t.Fatalf("driving the run: %v", r.err)
	}
	res, err := verify.Verify(r.stateDir, r.run, r.dir, tinycalc.Expectation, superauto.Surface())
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range res.Failed {
		t.Errorf("verify %s: %s", f.Check, f.Detail)
	}
	assertDomainScout(t, r)
	checkRoastReachedDedupe(t, r)
	checkRoastJudgesSawClaims(t, r)

	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	intents := map[int64]wf.EffectData{}
	for _, rec := range recs {
		switch rec.Kind {
		case wf.JournalEffectIntent:
			var d wf.EffectIntentData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			intents[rec.Seq] = d.Effect
		case wf.JournalEffectResult:
			var d wf.EffectResultData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			e := intents[d.Intent]
			argv, _ := json.Marshal(e.Args["argv"])
			if e.Adapter == "shell" && !d.OK && strings.Contains(string(argv), root) {
				t.Errorf("shell effect %s on a script under the real root failed: %s %s", argv, d.Outcome, d.Error)
			}
		}
	}
	if after := snapshotTree(t, root); !slices.Equal(before, after) {
		t.Error("the drive changed the real skills root")
	}
}
