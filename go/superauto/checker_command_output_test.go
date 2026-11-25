package superauto

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

type commandOutputProbe struct{}

// The retained command acceptance is outside Harvest's agent-only corpus. Keep
// it as a relocation regression with its original state root and exact output.
// Under the engine's history contract (sw-80g) a command's accepted result is
// history: the untyped absolute path assemble-args printed on stdout is not a
// fork-time refusal (binding such a value into an operational field is refused
// at bind time, inside the engine), while a typed path into the source state
// root in the same recorded output still is.
func TestCheckerRecordedCommandOutput(t *testing.T) {
	t.Parallel()
	b, err := os.ReadFile("testdata/replay/fanout2-repeat-command.json")
	if err != nil {
		t.Fatal(err)
	}
	var fixture struct {
		Roots  wf.PathRoots
		Record wf.JournalRecord
	}
	if err := json.Unmarshal(b, &fixture); err != nil {
		t.Fatal(err)
	}
	roots := wf.PathRoots{State: fixture.Roots.State}
	if !strings.Contains(string(fixture.Record.Data), `"Stdout":"args: `+fixture.Roots.State) && !strings.Contains(string(fixture.Record.Data), `"Stdout": "args: `+fixture.Roots.State) {
		t.Fatalf("fixture record no longer carries the untyped stdout path under %s: %s", fixture.Roots.State, fixture.Record.Data)
	}
	if err := wf.CheckJournalRelocation([]wf.JournalRecord{fixture.Record}, roots); err != nil {
		t.Errorf("recorded command stdout is history, not a fork-time refusal: %v", err)
	}

	var data map[string]any
	if err := json.Unmarshal(fixture.Record.Data, &data); err != nil {
		t.Fatal(err)
	}
	out, _ := data["Output"].(map[string]any)
	if out == nil {
		t.Fatalf("fixture record has no Output: %s", fixture.Record.Data)
	}
	out["Report"] = map[string]any{"$wf.path": map[string]any{"base": "external", "path": fixture.Roots.State + "/runs/superauto-158eea91b436/records/report.md"}}
	typed := fixture.Record
	if typed.Data, err = json.Marshal(data); err != nil {
		t.Fatal(err)
	}
	err = wf.CheckJournalRelocation([]wf.JournalRecord{typed}, roots)
	if err == nil || !strings.Contains(err.Error(), "journal 947") {
		t.Fatalf("a typed source-state path in the recorded output was not refused: %v", err)
	}
}

// The registered checker worlds fake command execution and default to empty
// stdout. Execute the real script contracts here before feeding their output to
// the checker: a fake success cannot detect a path printed by a shipped script.
func TestCheckerRealCommandOutputRelocation(t *testing.T) {
	t.Parallel()
	_, source, _, _ := runtime.Caller(0)
	assets := filepath.Join(filepath.Dir(source), "..", "..", "skills")
	for _, name := range []string{"assemble-args", "dispatch-text", "run-marker", "run-marker-fallback", "run-marker-failed", "coverage-no-jq", "stub-assemble-args", "stub-dispatch-text"} {
		t.Run(name, func(t *testing.T) {
			commandAssets := assets
			if strings.HasPrefix(name, "stub-") {
				commandAssets = filepath.Join(filepath.Dir(source), "..", "evals", "testdata", "skills")
			}
			root := t.TempDir()
			out := filepath.Join(root, "output.json")
			ledger := filepath.Join(root, "progress.md")
			if err := os.WriteFile(ledger, []byte("Launch: mechanism ordinary-subagents · epic e1 · branch main · integrationWorktree "+root+" · runTag t1 · mergeCheck none\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			var prefix, args []string
			wantExit := 0
			switch strings.TrimPrefix(name, "stub-") {
			case "assemble-args":
				prefix = AssembleArgs.Argv
				args = []string{"--mode", "design", "--inputs", "docs/spec.md", "--spec", "docs/spec.md", "--out", out}
			case "dispatch-text":
				prefix = DispatchTextAssemble.Argv
				args = []string{"--ledger", ledger, "--out", out, "assemble", "--consumer", "roast-code", "--instance", "r1", "--base", strings.Repeat("a", 40), "--head", strings.Repeat("b", 40)}
			case "coverage-no-jq":
				prefix, args = CoveragePrecheck.Argv, []string{"e1", ledger}
				out, wantExit = ledger, 4
			default:
				prefix = RunMarkerRegister.Argv
				args = []string{"--skill", "super-auto", "--worktree", root, "--ledger", ledger}
				out = filepath.Join(root, "state", "superpowers", "active-runs", "stdout-probe")
				if name == "run-marker-fallback" || name == "run-marker-failed" {
					if err := os.WriteFile(filepath.Join(root, "state"), nil, 0o644); err != nil {
						t.Fatal(err)
					}
					out = filepath.Join(root, ".superpowers", "run-marker-stdout-probe")
				}
				if name == "run-marker-failed" {
					if err := os.WriteFile(filepath.Join(root, ".superpowers"), nil, 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			argv := append(append([]string{}, prefix...), args...)
			for i := range argv {
				argv[i] = strings.ReplaceAll(argv[i], "{assets}", commandAssets)
			}
			cmd := exec.Command(argv[0], argv[1:]...)
			cmd.Dir = root
			cmd.Env = append(os.Environ(), "XDG_STATE_HOME="+filepath.Join(root, "state"), "CLAUDE_CODE_SESSION_ID=stdout-probe", "CODEX_THREAD_ID=")
			if name == "coverage-no-jq" {
				cmd.Env = append(cmd.Env, "PATH="+root)
			}
			var stdout, stderr bytes.Buffer
			cmd.Stdout, cmd.Stderr = &stdout, &stderr
			err := cmd.Run()
			if cmd.ProcessState == nil || cmd.ProcessState.ExitCode() != wantExit {
				t.Fatalf("real command failed: %v\n%s", err, stderr.String())
			}
			if name == "run-marker-failed" {
				if !strings.Contains(stdout.String(), "register failed") {
					t.Fatalf("failed optional registration lost its status: %s", stdout.String())
				}
			} else if b, err := os.ReadFile(out); err != nil || len(b) == 0 {
				t.Fatalf("command did not write its artifact: %v", err)
			}
			// Check both streams, including diagnostics, as a command acceptance.
			output, _ := json.Marshal(wf.RunResult{Exit: wantExit, Stdout: stdout.String(), Stderr: stderr.String()})
			data, _ := json.Marshal(wf.AcceptedData{Output: output, Computed: true})
			if err := wf.CheckJournalRelocation([]wf.JournalRecord{{Seq: 1, Kind: wf.JournalAccepted, Data: data}}, wf.PathRoots{State: root}); err != nil {
				t.Errorf("command acceptance cannot relocate: %v", err)
			}
			factory := func() *wftest.Sim {
				d := wf.New("real-command-output")
				c := wf.NewCommand[commandOutputProbe](d, "true")
				end := wf.NewTerminal[relocationProbeDone](d, wf.Success)
				c.Then(c.To(end, "done"))
				world := wftest.NewWorld()
				wftest.Stdout(world, stdout.String(), "true")
				wftest.Exit(world, wantExit, "true")
				return wftest.New(d, wftest.WithWorld(world), wftest.WithWorkspace(root))
			}
			result := wftest.Check(factory, wftest.CheckConfig{MaxRuns: 4, CalibrationConfig: wftest.CalibrationConfig{Seeds: 1, MaxSteps: 4}})
			if len(result.RealProblems) != 0 {
				t.Fatalf("real command output is not relocatable: %v\nstdout: %s", result.RealProblems, stdout.String())
			}
		})
	}
}
