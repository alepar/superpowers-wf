package superauto

import (
	"encoding/json"
	"errors"
	"os/exec"
	"slices"
	"strings"
	"testing"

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
		if len(a) > 2 && a[2] == handoffScript {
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
		if (e.Adapter == "git" && e.Op == "merge_into") || strings.Contains(string(raw), `"push"`) || strings.Contains(string(raw), `"pr","create"`) {
			t.Errorf("the hand-off path landed something: %s %s", e.KeyID(), raw)
		}
	}
}

// The finish-menu plan's acceptance, on the finish sub-definition.
func TestFinishHandsOffToARecordedCoordinator(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver --to {coordinator}"
	w := finishWorld(assetsRoot)
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	if tr.Terminal() != "finishHHandedOff" || slices.Contains(tr.Route(), "finish/Menu") {
		t.Fatalf("terminal %q, route %v: want handed off with no menu", tr.Terminal(), tr.Route())
	}
	argv, stdin, lines := handoffApplied(w)
	if len(argv) < 5 || argv[4] != "deliver --to {coordinator}" || argv[5] != "seatC" {
		t.Errorf("hand-off argv %q", argv)
	}
	for _, want := range []string{"branch: super-auto/demo", "base: main", "head: abc123", "report: ", "status: ", "bd close E1"} {
		if !strings.Contains(stdin, want) {
			t.Errorf("hand-off message lacks %q:\n%s", want, stdin)
		}
	}
	if !slices.Contains(lines, "sent to seatC") {
		t.Errorf("run.md handoff lines %q", lines)
	}
	noLanding(t, w)
}

// A not-ready run is still sent, its status line carrying what is outstanding.
func TestFinishHandOffCarriesTheOutstandingStatus(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assetsRoot)
	wftest.Set(w, shell.Observe(shell.Run("bash", assetsRoot+"/super-auto/scripts/report-status", "/records/run.md", "--tip", "abc123").In("/wt")),
		shell.Result{Stdout: "status: not ready: 1 Blocking unresolved, partial: 6 of 10 tasks landed\n"})
	tr := runFinish(t, w, params, assetsRoot, false, wftest.Resume())
	_, stdin, _ := handoffApplied(w)
	if tr.Terminal() != "finishHHandedOff" || !strings.Contains(stdin, "status: not ready: 1 Blocking unresolved, partial: 6 of 10 tasks landed") {
		t.Errorf("terminal %q, message:\n%s", tr.Terminal(), stdin)
	}
}

// A failed delivery shows the menu and names the failure; it never falls
// through to a merge or a PR on its own.
func TestFinishFailedHandOffShowsTheMenu(t *testing.T) {
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params[CoordinatorParam], params[HandoffParam] = "seatC", "deliver"
	w := finishWorld(assetsRoot)
	wftest.Exit(w, 7, "bash", "-c", handoffScript)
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

// With no coordinator the menu shows its four options, coordinator first;
// option 1 then keeps the branch and says how to record a coordinator.
func TestFinishWithoutACoordinatorShowsTheMenu(t *testing.T) {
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

// handoffScript replaces {coordinator} with the shell-quoted seat and passes
// the message on stdin; the command's exit is the delivery's.
func TestHandoffScriptDeliversStdin(t *testing.T) {
	out, err := exec.Command("bash", "-c", "printf 'msg body' | bash -c \"$0\" handoff 'printf \"%s|\" {coordinator}; cat' \"seat with 'quote\"", handoffScript).CombinedOutput()
	if err != nil || string(out) != "seat with 'quote|msg body" {
		t.Errorf("delivered %q (%v)", out, err)
	}
	if err := exec.Command("bash", "-c", handoffScript, "handoff", "exit 9", "s").Run(); err == nil {
		t.Error("a failing command delivered")
	}
}

// fakeHerdr answers herdr-threads calls from a table keyed by the argv words.
func fakeHerdr(t *testing.T, self string, born int64, threads map[string]string) {
	t.Helper()
	oldRun, oldPresent := herdrRun, herdrPresent
	t.Cleanup(func() { herdrRun, herdrPresent = oldRun, oldPresent })
	herdrPresent = func() bool { return true }
	wrap := func(v any) ([]byte, error) {
		b, _ := json.Marshal(map[string]any{"version": 9, "result": map[string]any{"data": v}})
		return b, nil
	}
	herdrRun = func(args ...string) ([]byte, error) {
		a := strings.Join(args, " ")
		switch {
		case strings.Contains(a, "seat resolve"):
			return wrap(self)
		case strings.Contains(a, "seat inspect"):
			return wrap(map[string]any{"summary": map[string]any{"created_at": born}})
		case strings.Contains(a, "thread list"):
			var items []map[string]any
			for id, created := range threads {
				var c int64
				_ = json.Unmarshal([]byte(strings.SplitN(created, "|", 2)[0]), &c)
				items = append(items, map[string]any{"thread": id, "created_at": c})
			}
			return wrap(map[string]any{"items": items})
		case strings.Contains(a, " read "):
			for id, spec := range threads {
				if strings.Contains(a, " read "+id+" ") {
					creator := strings.SplitN(spec, "|", 2)[1]
					ev, _ := json.Marshal(map[string]any{"action": "create_thread", "actor_seat": creator})
					return wrap(map[string]any{"items": []map[string]any{
						{"kind": "info", "preview_data": string(ev)},
						{"kind": "ordinary", "author": creator, "message": "m-" + id},
					}})
				}
			}
		}
		return nil, errors.New("unexpected herdr call: " + a)
	}
}

// The coordinator is derived once at launch from the one herdr-threads handoff
// that gave the session its task; an explicit param wins; more than one
// candidate, none, or no herdr derives nothing.
func TestCoordinatorDerivation(t *testing.T) {
	rc := func(p map[string]string) wf.RunContext { return wf.RunContext{Params: p} }
	derive := func(p map[string]string) (src, seat, cmd string) {
		src, _ = deriveCoordinatorSource(rc(p))
		p[CoordinatorSourceParam] = src
		if p[CoordinatorParam] == "" {
			p[CoordinatorParam] = seatOfSource(src)
		}
		cmd, _ = deriveHandoffCommand(rc(p))
		return src, p[CoordinatorParam], cmd
	}

	fakeHerdr(t, "me", 1000, map[string]string{"t1": "1500|boss", "old": "10|someone"})
	if src, seat, cmd := derive(map[string]string{}); src != "derived from handoff m-t1: boss" || seat != "boss" || cmd != herdrHandoffCommand {
		t.Errorf("one handoff: %q %q %q", src, seat, cmd)
	}
	if src, seat, _ := derive(map[string]string{CoordinatorParam: "given-seat"}); src != "given: given-seat" || seat != "given-seat" {
		t.Errorf("given: %q %q", src, seat)
	}

	fakeHerdr(t, "me", 1000, map[string]string{"t1": "1500|boss", "t2": "2000|other"})
	if src, seat, cmd := derive(map[string]string{}); !strings.HasPrefix(src, "none: more than one herdr-threads handoff") || seat != "" || cmd != "" {
		t.Errorf("two handoffs: %q %q %q", src, seat, cmd)
	}

	fakeHerdr(t, "me", 1000, map[string]string{"old": "10|someone", "mine": "1500|me"})
	if src, seat, _ := derive(map[string]string{}); src != "none: no herdr-threads handoff gave this session its task" || seat != "" {
		t.Errorf("no handoff: %q %q", src, seat)
	}

	herdrPresent = func() bool { return false }
	if src, seat, cmd := derive(map[string]string{}); !strings.HasPrefix(src, "none: no coordinator given and no herdr-threads seat") || seat != "" || cmd != "" {
		t.Errorf("no herdr: %q %q %q", src, seat, cmd)
	}
	if _, seat, cmd := derive(map[string]string{CoordinatorParam: "x", HandoffParam: ""}); seat != "x" || cmd != "" {
		t.Errorf("given without herdr: %q %q (no handoff command: the menu shows)", seat, cmd)
	}
}
