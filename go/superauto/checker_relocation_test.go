package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

type relocationProbeDone struct{}

// Use the client's actual os.Executable derivation with a workspace that owns
// it. An external Go test binary in an unrelated workspace cannot reproduce
// the installed-binary failure from the golden run.
func TestCheckerActualExecutableRelocation(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	workspace := filepath.Dir(executable)
	for _, typed := range []bool{false, true} {
		name := "untyped"
		if typed {
			name = "typed"
		}
		t.Run(name, func(t *testing.T) {
			factory := func() *wftest.Sim {
				d := wf.New("executable-relocation")
				parameter := d.Param(measurementExecutableParam)
				if typed {
					parameter.Path(wf.WorkspaceRelative)
				}
				wf.NewTerminal[relocationProbeDone](d, wf.Success)
				registration := wf.Registration{Def: d, Params: []wf.ParamSpec{measurementExecutableSpec()}}
				params := map[string]string{}
				if err := registration.ResolveRunParams(params, wf.RunContext{Workspace: workspace}); err != nil {
					t.Fatal(err)
				}
				if params[measurementExecutableParam] != executable {
					t.Fatalf("not actual CLI executable: %v", params)
				}
				return wftest.New(d, wftest.WithParams(params), wftest.WithWorkspace(workspace))
			}
			result := wftest.Check(factory, wftest.CheckConfig{MaxRuns: 4, CalibrationConfig: wftest.CalibrationConfig{Seeds: 1, MaxSteps: 2}})
			t.Log(result)
			if typed {
				if len(result.RealProblems) != 0 {
					t.Fatalf("typed executable unrelocatable: %v", result.RealProblems)
				}
			} else {
				problems := strings.Join(result.RealProblems, "\n")
				if !strings.Contains(problems, "Params.measurementExecutable") || !strings.Contains(problems, "journal 1") {
					t.Fatalf("missed golden-run failure: %v", result.RealProblems)
				}
			}
		})
	}
}

func TestRegisteredCheckerCLIParameters(t *testing.T) {
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, registration := range Registrations() {
		t.Run(registration.Def.Name(), func(t *testing.T) {
			result := wftest.Fuzz(registeredCheckerFactory(t, registration), wftest.FuzzConfig{MaxSteps: 1, FailPercent: -1, SchemaPercent: -1, Progress: checkerProgress(registration.Def.Name())})
			if result.Trace == nil {
				t.Fatalf("no simulated journal: %v", result.Finding)
			}
			journal := result.Trace.Journal()
			if len(journal) == 0 || journal[0].Kind != wf.JournalRunStarted {
				t.Fatal("missing run header")
			}
			var started wf.RunStartedData
			if err := json.Unmarshal(journal[0].Data, &started); err != nil {
				t.Fatal(err)
			}
			workspace, err := os.Getwd()
			if err != nil {
				t.Fatal(err)
			}
			if started.Workspace != workspace {
				t.Fatalf("workspace=%q, want %q", started.Workspace, workspace)
			}
			if registration.Def.Name() == EntrySuperAuto || registration.Def.Name() == EntrySuperCode {
				if started.Params[measurementExecutableParam] != executable {
					t.Fatalf("checker skipped CLI executable derivation: %v", started.Params)
				}
			}
			// Keep the first remaining operational refusal reviewable. This is
			// diagnostic evidence, not an allowance for failing relocation checks.
			for i, record := range journal {
				if err := wf.CheckJournalRelocation(journal[:i+1], wf.PathRoots{Workspace: workspace}); err != nil {
					t.Logf("first relocation refusal at %s/%s: %v; payload=%s", record.Instance, record.State, err, record.Data)
					break
				}
			}
		})
	}
}
