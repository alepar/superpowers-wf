package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The finish build gate (spw-x5r C): with a build-command set, Code builds the
// integration tip before its Finish. A red build files a fix bead and goes
// back to the round; green then goes on to Finish, and the fact says green.
func TestFinishBuildRedGoesBackToTheRound(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w)
	wftest.ExitOnce(w, 1, "bash", "-c", "make build")
	const output = "main.go:17: unknown value {os.Interrupt}"
	wftest.Stdout(w, output+"\n", "bash", "-c", "make build")
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(buildParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(finishScript()...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "FinishBuild"); n != 2 {
		t.Errorf("FinishBuild ran %d times, want red then green (route %v)", n, tr.Route())
	}
	var filed []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" && strings.Contains(e.KeyID(), finishBuildTitle) {
			filed = append(filed, e.KeyID())
			issue, _ := e.Args["issue"].(map[string]any)
			description, _ := issue["Description"].(string)
			if !strings.Contains(description, output) {
				t.Errorf("fix bead description lost literal build output: %q", description)
			}
		}
	}
	if len(filed) != 1 || !strings.HasSuffix(filed[0], finishBuildTitle+" (1)") {
		t.Errorf("fix beads %v, want one for the red build", filed)
	}
}

// Still red after FinishBuildRedCap fix rounds, Code goes on to Finish: the
// fact records the red build, which makes the run not ready (partial), never
// a stall.
func TestFinishBuildStillRedGoesOnNotReady(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w)
	wftest.Exit(w, 1, "bash", "-c", "make build")
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(buildParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(finishScript()...)
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "FinishBuild"); n != 1+FinishBuildRedCap {
		t.Errorf("FinishBuild ran %d times, want %d (route %v)", n, 1+FinishBuildRedCap, tr.Route())
	}
}

// Without a build-command the gate is skipped (readiness unchanged).
func TestFinishBuildSkippedWithoutBuildCommand(t *testing.T) {
	t.Parallel()
	w := newGateWorld()
	newTracker(w)
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(finishScript()...)
	if tr.Terminal() != "harnessDrained" || routeVisits(tr, "FinishBuild") != 0 || !slices.Contains(tr.Route(), "super-code/FinishBuildGate") {
		t.Errorf("terminal %q route %v: want the gate skipped and Code drained", tr.Terminal(), tr.Route())
	}
}

// smokeRun runs Code to its Finish with the smoke step scripted by script.
func smokeRun(t *testing.T, params map[string]string, script func(w *wftest.World), steps ...wftest.Step) (*wftest.World, *wftest.Trace) {
	t.Helper()
	w := newGateWorld()
	newTracker(w)
	script(w)
	tr := wftest.New(codeHarness(false), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(params), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).Run(append(steps, finishScript()...)...)
	return w, tr
}

// smokeEffects are the keys of the applied finish-smoke facts and smoke fix beads.
func smokeEffects(w *wftest.World) (facts, beads []string) {
	for _, e := range wftest.Applied(w) {
		switch {
		case strings.HasPrefix(e.KeyID(), "finish-smoke/"):
			facts = append(facts, e.KeyID())
		case e.Adapter == "bd" && e.Op == "create" && strings.Contains(e.KeyID(), finishSmokeTitle):
			beads = append(beads, e.KeyID())
		}
	}
	return facts, beads
}

var smokeArgv = []string{"bash", "-c", finishSmokeScript}

// The design's smoke command (spw-m2j): with the root epic's sp_smoke set,
// Code runs it on the integration tip after the build. Red files a fix bead
// and goes back to the round like a red build; green then goes on to Finish.
func TestFinishSmokeRedGoesBackToTheRound(t *testing.T) {
	t.Parallel()
	w, tr := smokeRun(t, buildParams(t), func(w *wftest.World) {
		wftest.ExitOnce(w, 1, smokeArgv...)
	})
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "FinishSmoke"); n != 2 {
		t.Errorf("FinishSmoke ran %d times, want red then green (route %v)", n, tr.Route())
	}
	if _, beads := smokeEffects(w); len(beads) != 1 || !strings.HasSuffix(beads[0], finishSmokeTitle+" (1)") {
		t.Errorf("fix beads %v, want one for the red smoke", beads)
	}
}

// The outcome is the exit code: a red smoke whose output the engine cut
// (no leading line survives) is still red, through every fix round, and
// goes on not ready; the smoke runs without a build-command too.
func TestFinishSmokeRedWithCutOutputGoesOnNotReady(t *testing.T) {
	t.Parallel()
	long, cut := wf.CutStream("smoke: ./tc --help\n" + strings.Repeat("panic: no main\n", wf.OutputTail/8))
	if !cut || strings.HasPrefix(long, "smoke: ") {
		t.Fatalf("fixture: the cut output still starts with the smoke line")
	}
	w, tr := smokeRun(t, harnessParams(t), func(w *wftest.World) {
		wftest.Stdout(w, long, smokeArgv...)
		wftest.Exit(w, 1, smokeArgv...)
	})
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "FinishSmoke"); n != 1+FinishBuildRedCap {
		t.Errorf("FinishSmoke ran %d times, want %d (route %v)", n, 1+FinishBuildRedCap, tr.Route())
	}
	if routeVisits(tr, "FinishBuild") != 0 {
		t.Errorf("FinishBuild ran without a build-command (route %v)", tr.Route())
	}
	if _, beads := smokeEffects(w); len(beads) != FinishBuildRedCap {
		t.Errorf("fix beads %v, want %d", beads, FinishBuildRedCap)
	}
	if FinishBuildRed("smoke exit 1\n\nboom") == "" {
		t.Error("a red smoke fact reads as ready")
	}
}

// An epic without sp_smoke checks nothing: no fact, no fix bead.
func TestFinishSmokeUnsetIsNotChecked(t *testing.T) {
	t.Parallel()
	w, tr := smokeRun(t, buildParams(t), func(w *wftest.World) { wftest.Exit(w, smokeUnset, smokeArgv...) })
	if tr.Terminal() != "harnessDrained" || routeVisits(tr, "FinishSmoke") != 1 {
		t.Fatalf("terminal %q route %v: want one smoke check and Code drained", tr.Terminal(), tr.Route())
	}
	if facts, beads := smokeEffects(w); len(facts)+len(beads) != 0 {
		t.Errorf("unset smoke applied %v %v", facts, beads)
	}
}

// An epic the script cannot read, and a smoke the adapter cannot run, are
// recorded as not checked (so the run is not ready) and go on to Finish: no
// fix bead, no stall.
func TestFinishSmokeUncheckedIsRecordedNotReady(t *testing.T) {
	t.Parallel()
	w, tr := smokeRun(t, buildParams(t), func(w *wftest.World) { wftest.Exit(w, smokeUnreadable, smokeArgv...) })
	if tr.Terminal() != "harnessDrained" {
		t.Fatalf("terminal %q, want harnessDrained (route %v)", tr.Terminal(), tr.Route())
	}
	if facts, beads := smokeEffects(w); len(facts) != 1 || len(beads) != 0 {
		t.Errorf("facts %v beads %v, want one unchecked fact and no bead", facts, beads)
	}
	// A smoke the adapter cannot run (it failed or hit the adapter's own
	// deadline) takes the retry exits: each records the unchecked fact.
	for _, st := range wf.Inspect(Code().Def()).States {
		if st.Name != "FinishSmoke" {
			continue
		}
		for _, e := range st.Edges {
			if e.Label != "no smoke command: Finish" && e.To == "Finish" && !slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.HasPrefix(ef, "shell.run key=finish-smoke/") }) {
				t.Errorf("FinishSmoke edge %q goes to Finish with no fact: %v", e.Label, e.Effects)
			}
		}
	}
	if r := FinishBuildRed("smoke unchecked: the epic's sp_smoke could not be read: bd show E1 failed"); !strings.Contains(r, "not checked") {
		t.Errorf("an unchecked smoke reads as %q, want not ready", r)
	}
}

func TestFinishCheckWaitsForItsProducer(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		check, gated, independent, title string
		argv                             []string
	}{
		{"build", "FinishBuild", "FinishSmoke", finishBuildTitle, []string{"bash", "-c", "make build"}},
		{"smoke", "FinishSmoke", "FinishBuild", finishSmokeTitle, smokeArgv},
	} {
		t.Run(tc.check, func(t *testing.T) {
			d := wf.New("finish-producer")
			build := d.Param(BuildParam)
			type (
				start  struct{}
				report struct{}
				done   struct{}
				repair struct{}
			)
			begin := wf.NewCompute[start, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
			var reds wf.Counter
			redCount := -1
			next := wf.NewCompute[report, bool](d, func(c wf.Ctx) (bool, error) {
				redCount = c.Count(reds)
				return true, nil
			})
			next.Then(next.To(wf.NewTerminal[done](d, wf.Success), "report finish"))
			round := wf.NewTerminal[repair](d, wf.Partial)
			landed := false
			gate, counter := wireFinishBuild(d, build, next, round, finishProducerReadiness{
				waiting: func(_ wf.Ctx, check string) ([]string, error) {
					if !landed && check == tc.check {
						return []string{"t-cli"}, nil
					}
					return nil, nil
				},
			})
			reds = counter
			begin.Then(begin.To(gate, "check finish"))
			records := t.TempDir()
			path := filepath.Join(records, "finish-build.log")
			run := func(red bool) (*wftest.World, *wftest.Trace) {
				w := wftest.NewWorld()
				if red {
					wftest.Exit(w, 1, tc.argv...)
				}
				wftest.OnApply(w, func(e wf.ExternalEffect) {
					var argv []string
					raw, _ := json.Marshal(e.Args["argv"])
					_ = json.Unmarshal(raw, &argv)
					if len(argv) < 5 || !strings.HasSuffix(argv[4], "/finish-build.log") {
						return
					}
					argv[4] = path
					cmd := exec.Command(argv[0], argv[1:]...)
					cmd.Stdin = strings.NewReader(e.Args["stdin"].(string))
					if out, err := cmd.CombinedOutput(); err != nil {
						t.Fatalf("publish finish fact: %v: %s", err, out)
					}
				})
				params := map[string]string{BuildParam: "make build", "epic": "E1", "integrationWorktree": "/w", "recordsRoot": records, "invocationId": "i1", measurementExecutableParam: "/fixture/super"}
				return w, wftest.New(d, wftest.WithWorld(w), wftest.WithParams(params), wftest.WithTB(t)).Run(wftest.Resume())
			}
			readiness := func() FinalReview {
				raw, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				return ComputeReadiness(ReadinessSources{
					Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, FinishBuild: string(raw),
				})
			}

			w, tr := run(true)
			if tr.Terminal() != "done" || routeVisits(tr, tc.gated) != 0 || routeVisits(tr, tc.independent) != 1 {
				t.Fatalf("waiting route %v: only the independent check should run before report", tr.Route())
			}
			if redCount != 0 {
				t.Errorf("finish reds = %d, want zero while waiting", redCount)
			}
			for _, e := range wftest.Applied(w) {
				if e.Adapter == "bd" && e.Op == "create" {
					t.Errorf("finish filed a repair while waiting: %s", e.KeyID())
				}
			}
			got := readiness()
			if got.Ready || !strings.Contains(strings.Join(got.ReadyReasons, "\n"), "t-cli") {
				t.Errorf("waiting producer absent from readiness: %+v", got)
			}

			landed = true
			w, tr = run(true)
			if tr.Terminal() != "repair" || routeVisits(tr, tc.gated) != 1 {
				t.Fatalf("landed route %v: the original check failure should reach repair", tr.Route())
			}
			var repairs []string
			for _, e := range wftest.Applied(w) {
				if e.Adapter == "bd" && e.Op == "create" {
					repairs = append(repairs, e.KeyID())
				}
			}
			if len(repairs) != 1 || !strings.HasSuffix(repairs[0], tc.title+" (1)") {
				t.Errorf("repair beads %v, want first repair for %s", repairs, tc.check)
			}
			if got := readiness(); got.Ready || strings.Contains(strings.Join(got.ReadyReasons, "\n"), "t-cli") {
				t.Errorf("landed producer still appears as waiting: %+v", got)
			}
			if _, tr := run(false); tr.Terminal() != "done" || !readiness().Ready {
				t.Errorf("successful recheck should be ready (route %v)", tr.Route())
			}
		})
	}
}

// A crash between FinishSmoke's intent and its result leaves an open intent;
// on resume the coordinator settles it with the exit it saw, and the exit
// routes as it would have: red goes back with its fix bead.
func TestFinishSmokeOpenIntentSettlesByExit(t *testing.T) {
	t.Parallel()
	d := wf.New("smoke-intent")
	build := d.Param(BuildParam)
	type (
		start struct{}
		next  struct{}
		round struct{}
	)
	begin := wf.NewCompute[start, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	n := wf.NewTerminal[next](d, wf.Success)
	r := wf.NewTerminal[round](d, wf.Partial)
	gate, _ := wireFinishBuild(d, build, n, r)
	begin.Then(begin.To(gate, "to the gate"))
	for code, want := range map[int]string{1: "round", 0: "next", smokeUnset: "next"} {
		w := wftest.NewWorld()
		tr := wftest.New(d, wftest.WithWorld(w), wftest.WithParams(map[string]string{BuildParam: "", "epic": "E1", "integrationWorktree": "/w", "recordsRoot": "/r", "invocationId": "i1", measurementExecutableParam: "/fixture/super"}), wftest.WithTB(t)).
			Run(wftest.CrashAfterIntent("shell", "run"), wftest.Resume(), wftest.SettleExit(code, ""))
		if tr.Terminal() != want {
			t.Errorf("settled exit %d: terminal %q, want %s (route %v)", code, tr.Terminal(), want, tr.Route())
		}
	}
}

// The smoke script against a stand-in bd: unset and unreadable exit with
// their reserved codes; a set command runs, its exit is the script's (the
// reserved pair reported as 1), and past its deadline it is killed red.
func TestFinishSmokeScript(t *testing.T) {
	t.Parallel()
	bin := t.TempDir()
	run := func(bdBody, limit string, helper ...string) (string, int) {
		t.Helper()
		if err := os.WriteFile(bin+"/bd", []byte("#!/bin/sh\n"+bdBody+"\n"), 0o755); err != nil {
			t.Fatal(err)
		}
		// This test binary is the containment helper (TestMain).
		exe := os.Args[0]
		if len(helper) > 0 {
			exe = helper[0]
		}
		cmd := exec.Command("bash", "-c", finishSmokeScript, "finish-smoke", "E1", limit, exe)
		cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "SP_CONTAIN_HELPER=1")
		out, _ := cmd.CombinedOutput()
		return string(out), cmd.ProcessState.ExitCode()
	}
	epic := func(meta string) string {
		return `[ "$1 $2 $3" = "show E1 --json" ] || exit 9` + "\nprintf '%s' '[{\"id\":\"E1\"" + meta + "}]'"
	}
	cases := []struct {
		name, bd string
		limit    string
		code     int
		out      string
	}{
		{"unset", epic(""), "30", smokeUnset, ""},
		{"bd fails", "echo boom >&2; exit 7", "30", smokeUnreadable, "bd show E1 failed"},
		{"bd prints nothing", "exit 0", "30", smokeUnreadable, "no usable sp_smoke"},
		{"green", epic(`,"metadata":{"sp_smoke":"echo hello"}`), "30", 0, "smoke: echo hello\nhello\n"},
		{"red", epic(`,"metadata":{"sp_smoke":"exit 3"}`), "30", 3, "smoke: exit 3"},
		{"red in the reserved pair", epic(`,"metadata":{"sp_smoke":"exit 91"}`), "30", 1, "smoke: exit 91"},
		{"too slow", epic(`,"metadata":{"sp_smoke":"sleep 60"}`), "1", 124, "timed out after 1s"},
		{"null", epic(`,"metadata":{"sp_smoke":null}`), "30", smokeUnset, ""},
		{"empty", epic(`,"metadata":{"sp_smoke":""}`), "30", smokeUnset, ""},
		{"a number", epic(`,"metadata":{"sp_smoke":42}`), "30", smokeUnreadable, "sp_smoke is not a command: 42"},
		{"an object", epic(`,"metadata":{"sp_smoke":{"cmd":"x"}}`), "30", smokeUnreadable, "not a command"},
		{"blank", epic(`,"metadata":{"sp_smoke":"  "}`), "30", smokeUnreadable, "not a command"},
		{"metadata not an object", epic(`,"metadata":"x"`), "30", smokeUnreadable, "metadata is not an object"},
	}
	for _, c := range cases {
		out, code := run(c.bd, c.limit)
		if code != c.code || !strings.Contains(out, c.out) {
			t.Errorf("%s: exit %d output %q, want %d containing %q", c.name, code, out, c.code, c.out)
		}
	}
	if out, code := run(epic(`,"metadata":{"sp_smoke":"true"}`), "30", bin+"/missing"); code != smokeUnreadable || !strings.Contains(out, "containment helper") {
		t.Errorf("no helper: exit %d output %q, want %d", code, out, smokeUnreadable)
	}
}

// Readiness: a parked work task and a red finish build each make the run not
// ready with their reason; a green fact, no fact and parked kept findings do
// not.
func TestReadinessParkedWorkAndFinishBuild(t *testing.T) {
	t.Parallel()
	parked := `[{"id":"t2","title":"Scaffold","kind":"task-redesign","step":"ParkTasks","reason":"needs redesign","parked":true,"prior":"open"},
{"id":"k1","title":"kept","kind":"kept-unsized","step":"x","reason":"r","parked":true,"prior":"open"},
{"id":"t9","title":"back","kind":"task-blocked","step":"ParkTasks","reason":"r","parked":false,"prior":"open"}]`
	got := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true,
		Parked: parked, FinishBuild: "build-command exit 2\n\nboom"})
	if got.Ready {
		t.Fatal("ready with a parked work task and a red finish build")
	}
	want := []string{"work task parked: t2 (task-redesign): needs redesign", FinishBuildRed("build-command exit 2")}
	for _, w := range want {
		if !slices.Contains(got.ReadyReasons, w) {
			t.Errorf("reasons %q lack %q", got.ReadyReasons, w)
		}
	}
	for _, fact := range []string{"", "build-command exit 0\n\nok"} {
		if r := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, FinishBuild: fact}); !r.Ready {
			t.Errorf("fact %q: not ready %q", fact, r.ReadyReasons)
		}
	}
	if r := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, Parked: "unreadable"}); r.Ready {
		t.Error("an unreadable parked.json read as nothing parked")
	}
}
