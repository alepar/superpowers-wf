package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

type (
	holdAsk    struct{}
	holdEnd    struct{}
	holdGaveUp struct{}
	holdOut    struct {
		OK bool `json:"ok"`
	}
)

// holdDef is a client definition whose one agent state declares no Blocked
// route: the case the A3 lint keeps out of the four entries, which waits under
// A2. It is named like the supercode entry, so `run` treats it as that entry.
func holdDef() *wf.Def {
	d := wf.New(superauto.EntrySuperCode)
	d.RunKey(d.Param("slug"))
	wf.Options[superauto.Options](d)
	ask := wf.NewAgent[holdAsk, holdOut](d)
	end := wf.NewTerminal[holdEnd](d, wf.Success)
	gaveUp := wf.NewTerminal[holdGaveUp](d, wf.Stopped)
	ask.Spec(wf.PromptText("Answer ok."), wf.Retry[holdAsk](wf.Const(2), ask.To(gaveUp, "gave up")))
	done := ask.To(end, "answered")
	ask.Route(func(holdOut, wf.Ctx) wf.Edge[holdAsk] { return done }, done)
	return d
}

// A unit that fails `--class blocked` at a state with no Blocked route is
// held, in both run modes (escalation-and-recovery A2, deferred tests 2, 3
// and 5):
//   - the run is RunBlocked, never RunEnded, and wf next answers with one
//     waiting instruction naming the held unit, its cause and its fix;
//   - wf status (RunBlocked) shows the unit held and the run waiting on a
//     human, and prints the `wf retry` line;
//   - super run with the same arguments attaches the waiting run (same id, no
//     successor notice);
//   - wf retry releases the unit: a fresh attempt is handed out and its done
//     ends the run.
func TestHeldUnitWaitsAttachesAndRetries(t *testing.T) {
	const cause = "BLOCKED_AUTH: network access to the module proxy was refused"
	for _, autonomous := range []bool{true, false} {
		name := "interactive"
		if autonomous {
			name = "autonomous"
		}
		t.Run(name, func(t *testing.T) {
			state, ws := filepath.Join(t.TempDir(), "state"), t.TempDir()
			cfg := wf.MainConfig{Defs: []wf.Registration{{Def: holdDef()}}, Binary: "super", DefaultStateDir: state}
			opts := filepath.Join(t.TempDir(), "options.json")
			raw, _ := json.Marshal(superauto.Options{Autonomous: autonomous})
			if err := os.WriteFile(opts, raw, 0o644); err != nil {
				t.Fatal(err)
			}
			call := func(want int, args ...string) (string, string) {
				t.Helper()
				var out, er bytes.Buffer
				if code := cli(cfg, args, &out, &er); code != want {
					t.Fatalf("%v exited %d, want %d: %s%s", args, code, want, out.String(), er.String())
				}
				return out.String(), er.String()
			}
			runArgs := []string{"run", superauto.EntrySuperCode, "--param", "slug=x", "--workspace", ws, "--options", opts}
			out, _ := call(0, runArgs...)
			run := strings.TrimSpace(out)
			wfv := func(want int, verb string, args ...string) (string, string) {
				t.Helper()
				return call(want, append([]string{"wf", verb, "--state-dir", state, "--run-id", run}, args...)...)
			}
			next := func() []wf.Instruction {
				t.Helper()
				out, _ := wfv(0, "next", "1")
				var ins []wf.Instruction
				if err := json.Unmarshal([]byte(out), &ins); err != nil {
					t.Fatalf("wf next: %v\n%s", err, out)
				}
				return ins
			}
			status := func() wf.RunStatus {
				t.Helper()
				out, _ := wfv(0, "status", "--json")
				var st wf.RunStatus
				if err := json.Unmarshal([]byte(out), &st); err != nil {
					t.Fatalf("wf status --json: %v\n%s", err, out)
				}
				return st
			}

			ins := next()
			if len(ins) != 1 || ins[0].Kind != wf.InstructionAgent {
				t.Fatalf("first wf next = %+v, want the agent unit", ins)
			}
			unit := ins[0].Name
			wfv(0, "prompt", unit)
			if _, er := wfv(0, "failed", unit, "--class", "blocked", "--reason", cause); !strings.Contains(er, "held: needs a human: "+cause) {
				t.Errorf("wf failed --class blocked stderr %q, want the hold", er)
			}

			// Waiting on a human, never ended.
			fix := "clear the cause, then wf retry " + run
			ins = next()
			if len(ins) != 1 || ins[0].Kind != wf.InstructionWaiting || len(ins[0].Holds) != 1 ||
				ins[0].Holds[0].Name != unit || ins[0].Holds[0].Cause != cause || ins[0].Holds[0].Fix != fix {
				t.Fatalf("wf next on the held run = %+v, want one waiting instruction naming %s, its cause and %q", ins, unit, fix)
			}
			if st := status(); st.Phase != wf.RunBlocked || len(st.Held) != 1 || st.Terminal != "" {
				t.Fatalf("status %s held %+v terminal %q, want RunBlocked on the one hold and no terminal", st.Phase, st.Held, st.Terminal)
			}
			if view, _ := wfv(0, "status"); !strings.Contains(view, unit+"  held") || !strings.Contains(view, "nothing ready: waiting on human: unit "+unit+" held: "+cause) || !strings.Contains(view, "fix: "+fix) {
				t.Errorf("wf status does not show the held unit, the wait and the retry line:\n%s", view)
			}

			// super run on the waiting run attaches it.
			again, notice := call(0, runArgs...)
			if strings.TrimSpace(again) != run || strings.Contains(notice, "previous run") {
				t.Errorf("run on the waiting run printed %q, stderr %q; want %s attached", again, notice, run)
			}

			// The cause cleared, wf retry resumes the unit with a fresh attempt.
			wfv(0, "retry")
			ins = next()
			if len(ins) != 1 || ins[0].Kind != wf.InstructionAgent || ins[0].Name == unit || ins[0].Output == "" {
				t.Fatalf("wf next after retry = %+v, want a fresh attempt of the unit", ins)
			}
			wfv(0, "prompt", ins[0].Name)
			if err := os.WriteFile(ins[0].Output, []byte(`{"ok":true}`), 0o644); err != nil {
				t.Fatal(err)
			}
			wfv(0, "done", ins[0].Name)
			wfv(7, "next", "1") // the done drove the run to its terminal: ended
			if st := status(); st.Phase != wf.RunEnded || st.Terminal != "holdEnd" {
				t.Fatalf("status after the retried unit %s terminal %q, want ended at holdEnd", st.Phase, st.Terminal)
			}
		})
	}
}
