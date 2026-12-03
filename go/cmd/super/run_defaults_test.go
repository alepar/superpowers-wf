package main

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// stateDirVar is one of the variables a child reaches herdr-threads by.
const stateDirVar = "HERDR_THREADS_STATE_DIR"

// rdStart starts a run of a definition with one codex-family agent through
// the binary's own entry point, with a stand-in codex on PATH that answers
// every command with success and, as a child, leaves the herdr variables it
// was started with in the file rdStart names last.
func rdStart(t *testing.T, env map[string]string, more ...string) (cfg wf.MainConfig, state string, run wf.RunID, childEnv string) {
	t.Helper()
	type (
		Ask struct{}
		End struct{}
		Out struct{ OK bool }
	)
	d := wf.New("rd")
	ask := wf.NewAgent[Ask, Out](d).Dispatch(wf.OnFamily("codex"))
	end := wf.NewTerminal[End](d, wf.Success)
	d.OnFailure(wf.Blocked, end)
	ask.Spec(wf.PromptText("Say ok."), wf.Retry[Ask](wf.Const(1), ask.To(end, "gave up")))
	done := ask.To(end, "asked")
	ask.Route(func(Out, wf.Ctx) wf.Edge[Ask] { return done }, done)

	bin := t.TempDir()
	childEnv = filepath.Join(bin, "child-env")
	// The stand-in finds the file beside itself and writes only the herdr
	// variables that are set, never the rest of what it inherited.
	var script strings.Builder
	script.WriteString("#!/bin/sh\n[ \"$1\" = exec ] || exit 0\nout=$(dirname \"$0\")/child-env\n{\n")
	for _, name := range []string{paneVar, terminalVar, seatNameVar, continuityVar, stateDirVar} {
		fmt.Fprintf(&script, "[ \"${%[1]s+x}\" ] && echo \"%[1]s=$%[1]s\"\n", name)
	}
	script.WriteString(":\n} > \"$out.part\" && mv -f \"$out.part\" \"$out\"\n")
	if err := os.WriteFile(filepath.Join(bin, "codex"), []byte(script.String()), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	// A coordinator session of the harness the run names: the engine checks
	// the child's harness when that session first asks for work.
	t.Setenv("CLAUDECODE", "1")
	t.Setenv("CLAUDE_CODE_SESSION_ID", "rd-coordinator")
	for _, k := range []string{paneVar, terminalVar, seatNameVar, continuityVar} {
		t.Setenv(k, env[k])
	}
	state, ws := filepath.Join(t.TempDir(), "state"), t.TempDir()
	cfg = wf.MainConfig{Defs: []wf.Registration{{Def: d}}, Binary: "super", DefaultStateDir: state}
	var out, er bytes.Buffer
	args := append([]string{"run", "rd", "--run-id", "r1", "--workspace", ws, "--harness", "claude"}, more...)
	if code := cli(cfg, args, &out, &er); code != 0 {
		t.Fatalf("%v exited %d: %s", args, code, er.String())
	}
	return cfg, state, wf.RunID(strings.TrimSpace(out.String())), childEnv
}

// rdRun starts such a run and returns what it recorded once its coordinator
// asked for work: its headless configuration and its journal as text.
func rdRun(t *testing.T, env map[string]string, more ...string) (*wf.HeadlessConfig, string) {
	t.Helper()
	cfg, state, run, _ := rdStart(t, env, more...)
	// The first next checks the child's harness before offering the unit.
	var next, nextErr bytes.Buffer
	if code := cli(cfg, []string{"wf", "next", "--run-id", string(run), "--timeout", "2s"}, &next, &nextErr); code != 0 {
		t.Fatalf("wf next exited %d: %s%s", code, next.String(), nextErr.String())
	}
	recs, err := wf.ReadJournal(state, run)
	if err != nil || len(recs) == 0 {
		t.Fatalf("reading the journal of %s: %v", run, err)
	}
	var started wf.RunStartedData
	if err := json.Unmarshal(recs[0].Data, &started); err != nil {
		t.Fatal(err)
	}
	var text bytes.Buffer
	for _, r := range recs {
		text.Write(r.Data)
		text.WriteByte('\n')
	}
	return started.Headless, text.String()
}

// super run keeps headless children on a subscription login unless told
// otherwise, and the refusal a run then meets names the way out that works
// under this binary: --subscription-only=false, which is honoured. A value
// of another flag that merely looks like the flag turns nothing off.
func TestRunIsSubscriptionOnlyUntilToldOtherwise(t *testing.T) {
	cfg, journal := rdRun(t, nil)
	if cfg == nil || !cfg.SubscriptionOnly {
		t.Fatalf("the run is not subscription-only by default: %+v", cfg)
	}
	// The stand-in codex proves no kind of login, so the child is refused.
	if !strings.Contains(journal, `"Available":false`) || !strings.Contains(journal, "--subscription-only=false") || strings.Contains(journal, "without --subscription-only") {
		t.Errorf("the refusal does not name --subscription-only=false as the way out:\n%s", journal)
	}
	if cfg, journal := rdRun(t, nil, "--subscription-only=false"); (cfg != nil && cfg.SubscriptionOnly) || strings.Contains(journal, `"Available":false`) {
		t.Errorf("--subscription-only=false was not honoured: %+v\n%s", cfg, journal)
	}
	// An assets directory whose name is the flag's spelling is a directory.
	t.Chdir(t.TempDir())
	if err := os.Mkdir("--subscription-only=false", 0o755); err != nil {
		t.Fatal(err)
	}
	if cfg, _ := rdRun(t, nil, "--assets", "--subscription-only=false"); cfg == nil || !cfg.SubscriptionOnly {
		t.Errorf("the value of another flag turned the default off: %+v", cfg)
	}
}

// Under herdr-threads every headless child gets a seat variable and loses
// the coordinator's pane and terminal identity: by default, when the caller
// names the same variable itself, and when it names another, with the
// caller's own drops kept. Outside herdr nothing of the kind is added.
func TestRunSeatsChildrenUnderHerdr(t *testing.T) {
	herdr := map[string]string{paneVar: "p1"}
	for name, c := range map[string]struct {
		env    map[string]string
		more   []string
		handle string
		drops  []string
	}{
		"default":                         {herdr, nil, seatNameVar, []string{paneVar, terminalVar, seatNameVar, continuityVar}},
		"a terminal alone":                {map[string]string{terminalVar: "t1"}, nil, seatNameVar, []string{paneVar, terminalVar, seatNameVar, continuityVar}},
		"same variable":                   {herdr, []string{"--child-handle-env=" + seatNameVar}, seatNameVar, []string{paneVar, terminalVar, seatNameVar, continuityVar}},
		"another variable":                {herdr, []string{"--child-handle-env", "MY_SEAT", "--child-env-drop", "EXTRA"}, "MY_SEAT", []string{paneVar, terminalVar, seatNameVar, continuityVar, "EXTRA"}},
		"a named coordinator, own handle": {map[string]string{seatNameVar: "coordinator"}, []string{"--child-handle-env", "MY_SEAT"}, "MY_SEAT", []string{paneVar, terminalVar, seatNameVar, continuityVar}},
		"outside herdr":                   {nil, nil, "", nil},
		"outside, own drops":              {nil, []string{"--child-env-drop", "EXTRA"}, "", []string{"EXTRA"}},
	} {
		cfg, _ := rdRun(t, c.env, append([]string{"--subscription-only=false"}, c.more...)...)
		if cfg == nil {
			cfg = &wf.HeadlessConfig{}
		}
		if cfg.HandleEnv != c.handle || !slices.Equal(cfg.EnvDrop, c.drops) {
			t.Errorf("%s: handle variable %q and drops %q, want %q and %q", name, cfg.HandleEnv, cfg.EnvDrop, c.handle, c.drops)
		}
	}
}

// The environment a child is actually started with, under a coordinator
// that herdr-threads knows by pane, terminal, name and continuity key: a
// seat name of the child's own, the one the journal records for it, and
// none of the coordinator's four identities. What a child needs to reach
// herdr-threads is left alone.
func TestHerdrChildEnvironment(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the stand-in codex is a shell script and the supervisor reads /proc")
	}
	t.Setenv(stateDirVar, "/rd/state")
	cfg, state, run, envFile := rdStart(t, map[string]string{paneVar: "p1", terminalVar: "t1", seatNameVar: "coordinator", continuityVar: "k1"}, "--subscription-only=false")
	var next, er bytes.Buffer
	if code := cli(cfg, []string{"wf", "next", "1", "--json", "--run-id", string(run)}, &next, &er); code != 0 {
		t.Fatalf("wf next exited %d: %s%s", code, next.String(), er.String())
	}
	var ins []wf.Instruction
	if err := json.Unmarshal(next.Bytes(), &ins); err != nil || len(ins) != 1 || ins[0].Claim == "" {
		t.Fatalf("wf next offered no claimed unit: %v\n%s", err, next.String())
	}
	var out bytes.Buffer
	if code := cli(cfg, []string{"wf", "spawn", "--run-id", string(run), "--claim", ins[0].Claim}, &out, &er); code != 0 {
		t.Fatalf("wf spawn exited %d: %s%s", code, out.String(), er.String())
	}
	var raw []byte
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(50 * time.Millisecond) {
		var err error
		if raw, err = os.ReadFile(envFile); err == nil {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the child never started: %v", err)
		}
	}
	got := map[string]string{}
	for _, line := range strings.Split(string(raw), "\n") {
		if k, v, ok := strings.Cut(line, "="); ok {
			got[k] = v
		}
	}
	recs, err := wf.ReadJournal(state, run)
	if err != nil {
		t.Fatal(err)
	}
	var handle string
	for _, r := range recs {
		var started wf.HeadlessStartedData
		if json.Unmarshal(r.Data, &started) == nil && started.Handle != "" {
			handle = started.Handle
		}
	}
	if handle == "" || handle == "coordinator" || got[seatNameVar] != handle {
		t.Errorf("the child's seat name is %q, the journal's handle %q", got[seatNameVar], handle)
	}
	for _, gone := range []string{paneVar, terminalVar, continuityVar} {
		if v, ok := got[gone]; ok {
			t.Errorf("the child kept the coordinator's %s=%s", gone, v)
		}
	}
	if got[stateDirVar] != "/rd/state" {
		t.Errorf("the child lost %s: %q", stateDirVar, got[stateDirVar])
	}
}

// Only run is given defaults, after its entry.
func TestRunDefaultsPlacement(t *testing.T) {
	none := func(string) string { return "" }
	for name, c := range map[string]struct{ args, want []string }{
		"entry":           {[]string{"run", "superauto", "--param", "goal=x"}, []string{"run", "superauto", "--subscription-only", "--param", "goal=x"}},
		"no entry":        {[]string{"run", "--param", "goal=x"}, []string{"run", "--subscription-only", "--param", "goal=x"}},
		"another command": {[]string{"wf", "next"}, []string{"wf", "next"}},
		"nothing":         {nil, nil},
	} {
		if got := runDefaults(c.args, none); !slices.Equal(got, c.want) {
			t.Errorf("%s: %q, want %q", name, got, c.want)
		}
	}
}
