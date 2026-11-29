package superauto

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// handoffApplied is the hand-off command the finish ran, with its stdin, and
// the run.md handoff lines it wrote.
func handoffApplied(w *wftest.World) (argv []string, stdin string, lines []string) {
	for _, e := range wftest.Applied(w) {
		raw, _ := json.Marshal(e.Args["argv"])
		var a []string
		_ = json.Unmarshal(raw, &a)
		if len(a) > 1 && strings.HasSuffix(a[1], "/super-auto/scripts/handoff") {
			argv, stdin = a, ""
			if s, ok := e.Args["stdin"].(string); ok {
				stdin = s
			}
		}
		if strings.Contains(e.KeyID(), "run-field/") && strings.Contains(e.KeyID(), "/handoff/") {
			s, _ := e.Args["stdin"].(string)
			lines = append(lines, s)
		}
	}
	return argv, stdin, lines
}

// noLanding fails if the finish merged or pushed.
func noLanding(t *testing.T, w *wftest.World) {
	t.Helper()
	for _, e := range wftest.Applied(w) {
		raw, _ := json.Marshal(e.Args)
		if e.Adapter == "git" && e.Op == "merge" || strings.HasPrefix(e.KeyID(), "finish-push/") || strings.HasPrefix(e.KeyID(), "finish-pr/") {
			t.Errorf("the hand-off path landed something: %s %s", e.KeyID(), raw)
		}
	}
}

// The finish-menu plan's acceptance, on the finish sub-definition.
func TestFinishHandsOffToARecordedCoordinator(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver --to {coordinator}"
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	if tr.Terminal() != "finishHHandedOff" || slices.Contains(tr.Route(), "finish/Menu") {
		t.Fatalf("terminal %q, route %v: want handed off with no menu", tr.Terminal(), tr.Route())
	}
	argv, stdin, lines := handoffApplied(w)
	if len(argv) != 6 || argv[2] != "deliver --to {coordinator}" || argv[3] != "seatC" || argv[4] != "super-auto/demo" || argv[5] != "abc123" {
		t.Errorf("hand-off argv %q", argv)
	}
	for _, want := range []string{"Branch for merging", "branch: super-auto/demo", "base: main", "head: abc123", "report: /records/report.md", "status: clean", "bd close E1"} {
		if !strings.Contains(stdin, want) {
			t.Errorf("hand-off message lacks %q:\n%s", want, stdin)
		}
	}
	if !slices.Contains(lines, "sent to seatC") {
		t.Errorf("run.md handoff lines %q", lines)
	}
	noLanding(t, w)
}

// runFieldLines is the values the finish wrote to run.md field name.
func runFieldLines(w *wftest.World, name string) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if strings.Contains(e.KeyID(), "run-field/") && strings.Contains(e.KeyID(), "/"+name+"/") {
			s, _ := e.Args["stdin"].(string)
			out = append(out, s)
		}
	}
	return out
}

// run.md's coordinator line is written at the hand-off check, from the
// coordinatorSource param resolved at launch; a run created before the
// coordinator params (no such param in its journal) gets the legacy line and
// the menu, and its launch never binds the params (the H3 replays).
func TestFinishWritesTheCoordinatorLine(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam], params[CoordinatorSourceParam] = "seatC", "deliver", "handoff from seatC"
	w := finishWorld(assetsRoot)
	if tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume()); tr.Terminal() != "finishHHandedOff" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if got := runFieldLines(w, "coordinator"); !slices.Equal(got, []string{"handoff from seatC"}) {
		t.Errorf("coordinator lines %q", got)
	}

	legacy := finishParams(t)
	delete(legacy, CoordinatorSourceParam)
	w = finishWorld(assetsRoot)
	tr := runFinish(t, w, legacy, assetsRoot, false, wftest.Resume())
	if r := tr.Route(); len(r) == 0 || r[len(r)-1] != "finish/Menu" {
		t.Fatalf("legacy run: route %v, want the menu", r)
	}
	if got := runFieldLines(w, "coordinator"); !slices.Equal(got, []string{legacyCoordinatorSource}) {
		t.Errorf("legacy coordinator lines %q", got)
	}
}

// A not-ready run is still sent, its status line carrying what is outstanding.
func TestFinishHandOffCarriesTheOutstandingStatus(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assetsRoot)
	wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", "/records/run.md", "--tip", "abc123", "--predecessor", "").In("/wt")),
		shell.Result{Stdout: "status: not ready: 1 Blocking unresolved, partial: 6 of 10 tasks landed\n"})
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	_, stdin, _ := handoffApplied(w)
	if tr.Terminal() != "finishHHandedOff" || !strings.Contains(stdin, "status: not ready: 1 Blocking unresolved, partial: 6 of 10 tasks landed") {
		t.Errorf("terminal %q, message:\n%s", tr.Terminal(), stdin)
	}
	if strings.Contains(stdin, "Ready for merging") {
		t.Errorf("a not-ready hand-off is headed ready:\n%s", stdin)
	}
}

// A report-status that fails at the hand-off (a non-zero exit, or no status
// line) sends nothing: the menu shows with the failure named, and no hand-off
// runs. "exit 2" is the review's case: a not-ready status at FinishReady, then
// exit 2 when HandOffCheck reads it again.
func TestFinishHandOffNeedsAStatusLine(t *testing.T) {
	t.Parallel()
	for name, res := range map[string]shell.Result{
		"exit 2":         {Exit: 2, Stderr: "report-status: run.md unreadable\n"},
		"no status line": {Stdout: "\n"},
		"empty status":   {Stdout: "status:\n"},
	} {
		t.Run(name, func(t *testing.T) {
			assetsRoot := skillsRootDir(t)
			params := finishParams(t)
			params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
			w := finishWorld(assetsRoot)
			first := shell.Result{Stdout: "status: not ready: 1 Blocking unresolved\n"}
			if res.Exit == 0 {
				first = res
			}
			wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", "/records/run.md", "--tip", "abc123", "--predecessor", "").In("/wt")), first)
			reads := 0
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if raw, _ := json.Marshal(d.Args); strings.Contains(string(raw), "report-status") && !strings.Contains(string(raw), "--stalled") {
						if reads++; reads > 1 {
							b, _ := json.Marshal(res)
							return b, true
						}
					}
					return next(d)
				}
			})
			tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
			if !slices.Contains(tr.Route(), "finish/HandOffCheck") || slices.Contains(tr.Route(), "finish/HandOff") || tr.Terminal() == "finishHHandedOff" {
				t.Fatalf("terminal %q, route %v: a hand-off ran without a status line", tr.Terminal(), tr.Route())
			}
			if r := tr.Route(); len(r) == 0 || r[len(r)-1] != "finish/Menu" {
				t.Fatalf("route %v: want the menu", r)
			}
			argv, _, lines := handoffApplied(w)
			if argv != nil || len(lines) != 1 || !strings.Contains(lines[0], "report-status failed (exit "+strconv.Itoa(res.Exit)+")") {
				t.Errorf("argv %q, run.md handoff lines %q", argv, lines)
			}
		})
	}
}

// A failed delivery shows the menu and names the failure; it never falls
// through to a merge or a PR on its own.
func TestFinishFailedHandOffShowsTheMenu(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assetsRoot)
	wftest.Exit(w, 7, "bash", assetsRoot+"/super-auto/scripts/handoff")
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	if r := tr.Route(); len(r) == 0 || r[len(r)-1] != "finish/Menu" || tr.Terminal() != "" {
		t.Fatalf("terminal %q, route %v: want the menu", tr.Terminal(), tr.Route())
	}
	_, _, lines := handoffApplied(w)
	if len(lines) != 1 || !strings.HasPrefix(lines[0], "failed (exit 7)") {
		t.Errorf("run.md handoff lines %q", lines)
	}
	noLanding(t, w)
}

func TestFinishRepeatedHandoffRefusalStops(t *testing.T) {
	t.Parallel()
	assets := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assets)
	wftest.Exit(w, 7, "bash", assets+"/super-auto/scripts/handoff")
	tr := runFinish(t, w, params, assets, false, wftest.AnswerAt("finish/Menu", string(MenuCoordinator)))
	if tr.Terminal() != "finishHStalled" || routeVisits(tr, "finish/Menu") != 1 {
		t.Fatalf("repeated refusal must stop after one menu offer: terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if lines := runFieldLines(w, "handoff"); len(lines) != 2 || !strings.Contains(lines[1], "failed (exit 7)") {
		t.Fatalf("missing the final delivery diagnostic: %v", lines)
	}
	noLanding(t, w)
}

// With no coordinator the menu shows its four options, coordinator first;
// option 1 then keeps the branch and says how to record a coordinator.
func TestFinishWithoutACoordinatorShowsTheMenu(t *testing.T) {
	t.Parallel()
	if !slices.Equal(MenuAnswers, []MenuAnswer{MenuCoordinator, MenuPR, MenuMerge, MenuDiscard}) {
		t.Errorf("menu answers %v", MenuAnswers)
	}
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", string(MenuCoordinator)))
	if tr.Terminal() != "finishHKept" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "finish/HandOffCheck", "finish/Menu", "finish/CoordinatorCheck", "finish/Keep")
	argv, _, lines := handoffApplied(w)
	if argv != nil {
		t.Errorf("a hand-off ran with no coordinator: %q", argv)
	}
	if len(lines) != 2 || !strings.Contains(lines[0], "no coordinator recorded") || !strings.Contains(lines[1], "--param coordinator=<seat>") {
		t.Errorf("run.md handoff lines %q", lines)
	}
}

// The handoff script passes the seat as data: the command reads it as
// "$SUPER_COORDINATOR", exact for a hostile seat, whatever the command's
// comments hold (the review's case: a possessive in a comment line). The
// legacy {coordinator} works only as a whole word in a command with no
// quoting; anywhere else it is refused, so it can never reach the command
// as anything but the seat. The message is the command's stdin, and the
// command's exit is the delivery's.
func TestHandoffScriptPassesTheSeatAsData(t *testing.T) {
	t.Parallel()
	script, err := filepath.Abs("../../skills/super-auto/scripts/handoff")
	if err != nil {
		t.Fatal(err)
	}
	seat := `seat with 'q" $x \n`
	run := func(cmd string) (string, int) {
		c := exec.Command("bash", script, cmd, seat)
		c.Stdin = strings.NewReader("msg body")
		out, err := c.CombinedOutput()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return string(out), code
	}
	for _, cmd := range []string{
		`printf '<%s>' "$SUPER_COORDINATOR"; cat`,
		"# the coordinator's seat\nprintf '<%s>' \"$SUPER_COORDINATOR\"; cat",
		herdrDefaultAsPrintf,
	} {
		if out, code := run(cmd); code != 0 || out != "<"+seat+">msg body" {
			t.Errorf("%q: delivered %q (exit %d)", cmd, out, code)
		}
	}
	if out, code := run("printf %s {coordinator};cat"); code != 0 || out != seat+"msg body" {
		t.Errorf("legacy whole word: delivered %q (exit %d)", out, code)
	}
	for _, cmd := range []string{
		`printf '<%s>' "{coordinator}"; cat`,
		`printf '<%s>' '{coordinator}'; cat`,
		"# the owner's {coordinator}\ncat",
		`printf %s x{coordinator}; cat`,
	} {
		if out, code := run(cmd); code != 2 || !strings.Contains(out, "$SUPER_COORDINATOR") {
			t.Errorf("%q: want a refusal naming $SUPER_COORDINATOR, got %q (exit %d)", cmd, out, code)
		}
	}
	if _, code := run("exit 9"); code != 9 {
		t.Errorf("a failing command delivered (exit %d)", code)
	}
}

// herdrDefaultAsPrintf is the default herdr-threads command with the CLI
// swapped for printf, so the test sees the seat it would send to.
var herdrDefaultAsPrintf = strings.Replace(strings.Replace(herdrHandoffCommand, "herdr-threads send --seat", "printf '<%s>'", 1), " --stdin", "; cat", 1)

// The coordinator is known only when given, by the param or by the launching
// agent's "handoff from <seat>" source: herdr-threads keeps no record of a task
// handoff the binary can read, so nothing is derived, even inside a
// herdr-threads seat; a given coordinator there gets the herdr-threads send
// line.
func TestCoordinatorIsGivenOrNone(t *testing.T) {
	old := herdrPresent
	t.Cleanup(func() { herdrPresent = old })
	derive := func(p map[string]string) (src, seat, cmd string) {
		if _, given := p[CoordinatorSourceParam]; !given {
			src, _ = deriveCoordinatorSource(wf.RunContext{Params: p})
			p[CoordinatorSourceParam] = src
		}
		src = p[CoordinatorSourceParam]
		if p[CoordinatorParam] == "" {
			p[CoordinatorParam] = seatOfSource(src)
		}
		cmd, _ = deriveHandoffCommand(wf.RunContext{Params: p})
		return src, p[CoordinatorParam], cmd
	}
	for _, herdr := range []bool{true, false} {
		herdrPresent = func() bool { return herdr }
		if src, seat, cmd := derive(map[string]string{}); !strings.HasPrefix(src, "none: ") || seat != "" || cmd != "" {
			t.Errorf("herdr %v, none given: %q %q %q", herdr, src, seat, cmd)
		}
		want := ""
		if herdr {
			want = herdrHandoffCommand
		}
		if src, seat, cmd := derive(map[string]string{CoordinatorParam: "boss"}); src != "given: boss" || seat != "boss" || cmd != want {
			t.Errorf("herdr %v, given: %q %q %q", herdr, src, seat, cmd)
		}
		// The launching agent's handoff record: the seat it names, and the
		// herdr-threads send line whether or not this process sees herdr.
		if src, seat, cmd := derive(map[string]string{CoordinatorSourceParam: "handoff from boss"}); src != "handoff from boss" || seat != "boss" || cmd != herdrHandoffCommand {
			t.Errorf("herdr %v, handoff source only: %q %q %q", herdr, src, seat, cmd)
		}
	}
}

func TestFinishRefusesHandoffWhenBranchOmitsReportedHead(t *testing.T) {
	t.Parallel()
	assets := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assets)
	wftest.Set(w, git.RevParse("/wt", "refs/heads/super-auto/demo"), "branch-without-report")
	tr := runFinish(t, w, params, assets, false, wftest.Resume())
	if _, msg, _ := handoffApplied(w); msg != "" {
		t.Fatalf("sent a handoff for a branch that omits its head: %s", msg)
	}
	if tr.Terminal() != "finishHStalled" {
		t.Fatalf("terminal %q, want a branch repair stall: %v", tr.Terminal(), tr.Route())
	}
	lines := runFieldLines(w, "handoff")
	if !strings.Contains(strings.Join(lines, "\n"), "git rev-parse refs/heads/super-auto/demo") {
		t.Fatalf("handoff repair must name the ancestry check: %v", lines)
	}
}

func TestFinishRefusesHumanLandingAtWrongTip(t *testing.T) {
	t.Parallel()
	for _, choice := range []string{"merge", "pr"} {
		t.Run(choice, func(t *testing.T) {
			assets := skillsRootDir(t)
			w := finishWorld(assets)
			wftest.Set(w, git.RevParse("/wt", "refs/heads/super-auto/demo"), "stale-head")
			tr := runFinish(t, w, finishParams(t), assets, false, wftest.AnswerAt("finish/Menu", choice))
			noLanding(t, w)
			if tr.Terminal() != "finishHStalled" {
				t.Fatalf("%s at mismatched tip: terminal %q, route %v", choice, tr.Terminal(), tr.Route())
			}
		})
	}
}

func TestFinishRefusesHandoffWhenBranchAdvanced(t *testing.T) {
	t.Parallel()
	assets := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assets)
	// The reported head is still an ancestor of a branch that has advanced.
	wftest.Set(w, git.RevParse("/wt", "refs/heads/super-auto/demo"), "later-descendant")
	tr := runFinish(t, w, params, assets, false, wftest.Resume())
	if _, msg, _ := handoffApplied(w); msg != "" || tr.Terminal() != "finishHStalled" {
		t.Fatalf("advanced branch: terminal %q, handoff %q, route %v", tr.Terminal(), msg, tr.Route())
	}
}

func TestHandoffChecksTheBranchAtDelivery(t *testing.T) {
	t.Parallel()
	repo := gitRepo(t, "main")
	tip := gitT(t, repo, "rev-parse", "HEAD")
	gitT(t, repo, "branch", "super-auto/demo", tip)
	script, err := filepath.Abs("../../skills/super-auto/scripts/handoff")
	if err != nil {
		t.Fatal(err)
	}
	run := func() ([]byte, error) {
		cmd := exec.Command("bash", script, "cat", "seatC", "super-auto/demo", tip)
		cmd.Dir = repo
		cmd.Stdin = strings.NewReader("head: " + tip)
		return cmd.CombinedOutput()
	}
	if out, err := run(); err != nil || string(out) != "head: "+tip {
		t.Fatalf("delivery at the reported tip: %v, %s", err, out)
	}
	gitT(t, repo, "commit", "--allow-empty", "-m", "advanced before delivery")
	gitT(t, repo, "branch", "-f", "super-auto/demo", "HEAD")
	out, err := run()
	if err == nil || strings.Contains(string(out), "head: ") || !strings.Contains(string(out), "branch tip changed before delivery") {
		t.Fatalf("delivery after the branch moves should refuse before sending: %v, %s", err, out)
	}
}
