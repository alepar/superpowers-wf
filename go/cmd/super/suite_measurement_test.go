package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/superauto"
)

func TestSuiteMeasurementVerbWiring(t *testing.T) {
	for _, args := range [][]string{{"__suite-measurement"}, {"__suite-measurement", "--observe"}, {"__suite-measurement", "a", "b"}, {"__suite-measurement", "--other"}} {
		var out, er bytes.Buffer
		if code := wf.CLI(config(), args, &out, &er); code != 2 {
			t.Fatalf("%v exit=%d stderr=%s", args, code, er.String())
		}
	}
	if config().Extra["__suite-measurement"] == nil {
		t.Fatal("hidden verb not registered")
	}
}

func measurementGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	c := exec.Command("git", append([]string{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false"}, args...)...)
	c.Dir = dir
	b, err := c.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v %s", args, err, b)
	}
	return strings.TrimSpace(string(b))
}

func measurementFixture(t *testing.T, command string) (string, string, superauto.SuiteMeasurement) {
	t.Helper()
	client, engine := t.TempDir(), t.TempDir()
	for _, dir := range []string{client, engine} {
		measurementGit(t, dir, "init", "-q")
		if err := os.WriteFile(filepath.Join(dir, "a.go"), []byte("package a\n"), 0644); err != nil {
			t.Fatal(err)
		}
		measurementGit(t, dir, "add", "a.go")
		measurementGit(t, dir, "commit", "-qm", "initial")
	}
	if err := os.Mkdir(filepath.Join(client, "go"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(engine, filepath.Join(client, "go/.engine")); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(client, ".gitignore"), []byte("go/.engine\n"), 0644); err != nil {
		t.Fatal(err)
	}
	measurementGit(t, client, "add", ".gitignore")
	measurementGit(t, client, "commit", "-qm", "ignore link")
	d := wf.New("suite-cli-fixture")
	d.Param(superauto.SuiteParam)
	superauto.SuiteStep[measurementCLIState](d, superauto.SuiteFlags{})
	argv := slices.Clone(wf.Inspect(d).States[0].Argv)
	for i := range argv {
		argv[i] = strings.NewReplacer("{suite-command}", command, "{slug}", "demo").Replace(argv[i])
	}
	c := exec.Command(argv[0], argv[1:]...)
	c.Dir = client
	out, err := c.CombinedOutput()
	if err != nil && command == "true" {
		t.Fatalf("suite: %v %s", err, out)
	}
	run := "docs/superpowers/runs/demo"
	m, err := superauto.ReadSuiteMeasurement(client, run)
	if err != nil {
		t.Fatal(err)
	}
	if m.Before != m.After || m.Before.Client.Revision != measurementGit(t, client, "rev-parse", "HEAD") || m.Before.Engine.Revision != measurementGit(t, engine, "rev-parse", "HEAD") {
		t.Fatalf("bad fixture measurement %+v", m)
	}
	return client, run, m
}

type measurementCLIState struct{}

func measurementBinary(t *testing.T) string {
	t.Helper()
	// Keep the live CLI executable on disk in the existing ignored binary
	// workspace; sibling package tests observe the complete checkout status.
	root := measurementGit(t, ".", "rev-parse", "--show-toplevel")
	scratch := filepath.Join(root, ".superpowers", "bin")
	if err := os.MkdirAll(scratch, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(scratch, "suite-measurement-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	bin, err := filepath.Abs(filepath.Join(dir, "super"))
	if err != nil {
		t.Fatal(err)
	}
	if b, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("build: %v %s", err, b)
	}
	return bin
}

// The live prepare test compares the whole host status while this helper's
// binary can be alive in another package. Its build must stay invisible to Git.
func TestSuiteMeasurementBinaryLeavesHostStatusUnchanged(t *testing.T) {
	before := measurementGit(t, ".", "status", "--porcelain")
	bin := measurementBinary(t)
	if !filepath.IsAbs(bin) {
		t.Fatalf("binary path is relative: %s", bin)
	}
	if st, err := os.Stat(bin); err != nil || st.Mode()&0111 == 0 {
		t.Fatalf("binary unavailable or not executable: %v", err)
	}
	after := measurementGit(t, ".", "status", "--porcelain")
	if before != after {
		t.Fatalf("retained helper build changed host status: binary=%s\nbefore %q\nafter %q", bin, before, after)
	}
}

func runMeasurementCLI(t *testing.T, bin, client string, args ...string) (int, superauto.SuiteMeasurementCheck, []byte) {
	t.Helper()
	c := exec.Command(bin, append([]string{"__suite-measurement"}, args...)...)
	c.Dir = client
	var stdout, stderr bytes.Buffer
	c.Stdout = &stdout
	c.Stderr = &stderr
	code := 0
	if err := c.Run(); err != nil {
		if e, ok := err.(*exec.ExitError); ok {
			code = e.ExitCode()
		} else {
			t.Fatal(err)
		}
	}
	var check superauto.SuiteMeasurementCheck
	if code == 0 {
		if err := json.Unmarshal(stdout.Bytes(), &check); err != nil {
			t.Fatalf("bad JSON: %v stdout=%s stderr=%s", err, stdout.String(), stderr.String())
		}
	}
	return code, check, stdout.Bytes()
}

func snapshotMeasurementRun(t *testing.T, dir string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(dir, func(path string, d os.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if !d.IsDir() {
			b, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			out[path] = string(b)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestSuiteMeasurementCLI(t *testing.T) {
	bin := measurementBinary(t)
	evalenv.Isolate(t)
	for _, command := range []string{"true", "exit 2"} {
		t.Run(command, func(t *testing.T) {
			client, run, m := measurementFixture(t, command)
			code, check, out := runMeasurementCLI(t, bin, client, run)
			if code != 0 || check.Error != "" || check.Measurement == nil || check.Revalidation == nil || !check.Revalidation.Valid || !reflect.DeepEqual(*check.Measurement, m) {
				t.Fatalf("exit=%d check=%+v", code, check)
			}
			if check.MeasurementRef != filepath.Join(client, run, "suite-measurement.json") {
				t.Fatalf("ref=%s", check.MeasurementRef)
			}
			retained, err := os.ReadFile(filepath.Join(client, run, "sweep-check.json"))
			if err != nil || !bytes.Equal(out, retained) {
				t.Fatalf("envelope persistence: %v %s", err, retained)
			}
			proof, err := os.ReadFile(filepath.Join(client, run, "suite-revalidation.json"))
			var p superauto.SuiteRevalidation
			if err != nil || json.Unmarshal(proof, &p) != nil || !reflect.DeepEqual(p, *check.Revalidation) {
				t.Fatalf("proof persistence: %v %s", err, proof)
			}
			before := snapshotMeasurementRun(t, filepath.Join(client, run))
			if err := os.WriteFile(filepath.Join(client, "dirty"), []byte("dirty"), 0644); err != nil {
				t.Fatal(err)
			}
			code, check, _ = runMeasurementCLI(t, bin, client, "--observe", run)
			if code != 0 || check.Error != "" || check.Revalidation == nil || check.Revalidation.Valid {
				t.Fatalf("observe reused stale proof: %d %+v", code, check)
			}
			if after := snapshotMeasurementRun(t, filepath.Join(client, run)); !reflect.DeepEqual(before, after) {
				t.Fatal("observe modified run files")
			}
			if err := os.Remove(filepath.Join(client, "dirty")); err != nil {
				t.Fatal(err)
			}
			measurementGit(t, client, "mv", "a.go", run+"/a.go")
			measurementGit(t, client, "commit", "-qm", "move product")
			code, check, _ = runMeasurementCLI(t, bin, client, run)
			if code != 0 || check.Revalidation == nil || check.Revalidation.Valid || !slices.Contains(check.Revalidation.ChangedPaths, "a.go") || !slices.Contains(check.Revalidation.ChangedPaths, run+"/a.go") {
				t.Fatalf("rename proof: %d %+v", code, check)
			}
		})
	}
	for _, kind := range []string{"missing", "missing-directory", "corrupt", "persistence", "outside"} {
		t.Run(kind, func(t *testing.T) {
			client, run, _ := measurementFixture(t, "true")
			switch kind {
			case "missing-directory":
				run = "docs/superpowers/runs/absent"
			case "missing":
				if err := os.Remove(filepath.Join(client, run, "suite-measurement.json")); err != nil {
					t.Fatal(err)
				}
			case "corrupt":
				if err := os.WriteFile(filepath.Join(client, run, "suite-measurement.json"), []byte("{"), 0644); err != nil {
					t.Fatal(err)
				}
			case "persistence":
				if err := os.Mkdir(filepath.Join(client, run, "sweep-check.json"), 0755); err != nil {
					t.Fatal(err)
				}
			case "outside":
				run = t.TempDir()
			}
			code, check, _ := runMeasurementCLI(t, bin, client, run)
			if kind == "persistence" {
				if code != 1 {
					t.Fatalf("persistence exit=%d", code)
				}
				return
			}
			if code != 0 || check.Error == "" || check.Measurement != nil || check.Revalidation != nil {
				t.Fatalf("rejection %d %+v", code, check)
			}
			if kind == "outside" {
				entries, err := os.ReadDir(run)
				if err != nil || len(entries) != 0 {
					t.Fatalf("outside writes: %v %v", entries, err)
				}
			}
		})
	}
}

type measurementObserveState struct{}
type measurementAccepted struct{}
type measurementRejected struct{}

func measurementRecords(t *testing.T, j wf.Journal, id wf.RunID) []wf.JournalRecord {
	t.Helper()
	unlock, err := j.Lock(id)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	records, err := j.Records(id)
	if err != nil {
		t.Fatal(err)
	}
	return records
}

func validMeasurementResult(r wf.RunResult) bool {
	var check superauto.SuiteMeasurementCheck
	return r.Exit == 0 && json.Unmarshal([]byte(r.Stdout), &check) == nil && check.Error == "" && check.Measurement != nil && check.Revalidation != nil && check.Revalidation.Valid
}

// Real shell reads/effects carry their envelopes in the engine journal. Compute
// only decodes the declared observation; replay after acceptance needs no adapter.
func TestSuiteMeasurementJournalBoundary(t *testing.T) {
	bin := measurementBinary(t)
	evalenv.Isolate(t)
	client, run, _ := measurementFixture(t, "exit 2")
	for _, observe := range []bool{true, false} {
		t.Run(map[bool]string{true: "observe", false: "command"}[observe], func(t *testing.T) {
			for _, phase := range []string{"before", "after"} {
				if phase == "after" {
					if err := os.WriteFile(filepath.Join(client, "dirt"), []byte("dirty"), 0644); err != nil {
						t.Fatal(err)
					}
				}
				d := wf.New("measurement-journal-" + phase)
				if observe {
					observation := superauto.ObserveSuiteMeasurement(bin, client, run)
					c := wf.NewCompute[measurementObserveState, bool](d, func(ctx wf.Ctx) (bool, error) {
						r, err := wf.Observed(ctx, observation)
						if err != nil {
							return false, err
						}
						return validMeasurementResult(r), nil
					}).Observes(observation)
					yes := c.To(wf.NewTerminal[measurementAccepted](d, wf.Success), "valid")
					no := c.To(wf.NewTerminal[measurementRejected](d, wf.Stopped), "invalid")
					c.Route(func(ok bool, _ wf.Ctx) wf.Edge[measurementObserveState] {
						if ok {
							return yes
						}
						return no
					}, yes, no)
					c.Retry(wf.Retry(wf.Const(1), no))
				} else {
					c := shell.Command[measurementCLIState](d, shell.Run(bin, "__suite-measurement", run).In(client)).Key("measurement", phase, "1").Idempotent()
					yes := c.To(wf.NewTerminal[measurementAccepted](d, wf.Success), "valid")
					no := c.To(wf.NewTerminal[measurementRejected](d, wf.Stopped), "invalid")
					c.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[measurementCLIState] {
						if validMeasurementResult(r) {
							return yes
						}
						return no
					}, yes, no)
				}
				reg := wf.NewAdapters()
				if err := reg.Register(shell.Runtime(shell.Config{})); err != nil {
					t.Fatal(err)
				}
				journal := wf.MemJournal()
				opts := wf.EngineOptions{Defs: []*wf.Def{d}, Harness: "claude", Workspace: client, RunID: wf.RunID("measurement-" + phase)}
				engine := wf.NewEngine(journal, reg, opts)
				id, err := engine.Run(d, nil, nil)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = engine.Next(id, ""); err != nil {
					t.Fatal(err)
				}
				records := measurementRecords(t, journal, id)
				found := false
				accepted := -1
				for i, record := range records {
					var result wf.RunResult
					if observe && record.Kind == wf.JournalObserved {
						var data wf.ObservedData
						if json.Unmarshal(record.Data, &data) != nil {
							t.Fatal("bad observation")
						}
						if json.Unmarshal(data.Value, &result) != nil {
							t.Fatal("bad observed result")
						}
						found = true
					}
					if !observe && record.Kind == wf.JournalEffectResult {
						var data wf.EffectResultData
						if json.Unmarshal(record.Data, &data) != nil || !data.OK || json.Unmarshal(data.Result, &result) != nil {
							t.Fatal("bad effect result")
						}
						found = true
					}
					if result.Stdout != "" {
						if validMeasurementResult(result) != (phase == "before") {
							t.Fatalf("wrong %s proof: %+v", phase, result)
						}
						if !observe {
							retained, err := os.ReadFile(filepath.Join(client, run, "sweep-check.json"))
							if err != nil || string(retained) != result.Stdout {
								t.Fatalf("journal differs from retained proof: %v", err)
							}
						}
					}
					if record.Kind == wf.JournalAccepted && accepted < 0 {
						accepted = i
					}
				}
				if !found || accepted < 0 {
					t.Fatalf("missing recorded boundary: %+v", records)
				}
				// Refold from the durable decision, before the transition/run-end records.
				replay := wf.MemJournal()
				unlock, err := replay.Lock(id)
				if err != nil {
					t.Fatal(err)
				}
				for _, record := range records[:accepted+1] {
					if err := replay.Append(record); err != nil {
						t.Fatal(err)
					}
				}
				unlock()
				replayEngine := wf.NewEngine(replay, wf.NewAdapters(), opts)
				if _, err := replayEngine.Next(id, ""); err != nil {
					t.Fatalf("replay needed live I/O: %v", err)
				}
				replayed := measurementRecords(t, replay, id)
				var terminal string
				for _, r := range replayed {
					if r.Kind == wf.JournalRunEnded {
						var end wf.RunEndedData
						if json.Unmarshal(r.Data, &end) != nil {
							t.Fatal("bad terminal")
						}
						terminal = end.Terminal
					}
				}
				want := "measurementAccepted"
				if phase == "after" {
					want = "measurementRejected"
				}
				if terminal != want {
					t.Fatalf("replay terminal=%q want=%q", terminal, want)
				}
			}
			if err := os.Remove(filepath.Join(client, "dirt")); err != nil {
				t.Fatal(err)
			}
		})
	}
}
