package main

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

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

// Keep relocatable driver copies on disk, including structural argv with spaces.
func measurementDrivers(t *testing.T, bin string) (string, string) {
	t.Helper()
	first, second, dir, err := makeMeasurementDrivers(bin)
	if dir != "" {
		t.Cleanup(func() { os.RemoveAll(dir) })
	}
	if err != nil {
		t.Fatal(err)
	}
	return first, second
}

// makeMeasurementDrivers copies bin to two driver paths with spaces under the
// checkout's .superpowers/bin and returns them and their directory, which the
// caller removes.
func makeMeasurementDrivers(bin string) (first, second, dir string, err error) {
	top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", "", "", fmt.Errorf("git rev-parse --show-toplevel: %w", err)
	}
	scratch := filepath.Join(strings.TrimSpace(string(top)), ".superpowers", "bin")
	if err := os.MkdirAll(scratch, 0755); err != nil {
		return "", "", "", err
	}
	if dir, err = os.MkdirTemp(scratch, "measurement drivers "); err != nil {
		return "", "", "", err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", "", dir, err
	}
	first, second = filepath.Join(dir, "first super"), filepath.Join(dir, "second super")
	for _, path := range []string{first, second} {
		if err := copyBinary(bin, path); err != nil {
			return "", "", dir, err
		}
	}
	return first, second, dir, nil
}

// Populated driver copies must stay invisible to whole-checkout measurements.
func TestMeasurementDriversPreserveCheckoutStatus(t *testing.T) {
	before := measurementGit(t, ".", "status", "--porcelain", "--untracked-files=all")
	bin := setup(t)
	var dir string
	t.Run("retained", func(t *testing.T) {
		first, second := measurementDrivers(t, bin)
		dir = filepath.Dir(first)
		if first == second {
			t.Errorf("driver paths are identical: %s", first)
		}
		for _, path := range []string{first, second} {
			if !filepath.IsAbs(path) || !strings.Contains(path, " ") {
				t.Errorf("driver must have an absolute path with spaces: %s", path)
			}
			if st, err := os.Stat(path); err != nil || st.Size() == 0 || st.Mode()&0111 == 0 {
				t.Errorf("driver unavailable, empty or not executable: %s: %v", path, err)
			}
		}
		during := measurementGit(t, ".", "status", "--porcelain", "--untracked-files=all")
		if during != before {
			t.Errorf("retained drivers changed checkout status: directory=%s\nbefore %q\nduring %q", dir, before, during)
		}
	})
	if dir == "" {
		t.Fatal("driver allocation did not complete")
	}
	if _, err := os.Stat(dir); !os.IsNotExist(err) {
		t.Errorf("driver cleanup left directory %s: %v", dir, err)
	}
	after := measurementGit(t, ".", "status", "--porcelain", "--untracked-files=all")
	if after != before {
		t.Errorf("driver cleanup changed checkout status: before %q\nafter %q", before, after)
	}
}

// suiteResults are the RunResults of every settled suite command effect of the
// state (a suffix of the record's state path), in journal order.
func suiteResults(t *testing.T, records []wf.JournalRecord, state string) []wf.RunResult {
	t.Helper()
	var out []wf.RunResult
	for _, r := range records {
		if !strings.HasSuffix(r.State, state) || r.Kind != wf.JournalEffectResult {
			continue
		}
		var result wf.EffectResultData
		var run wf.RunResult
		if json.Unmarshal(r.Data, &result) != nil || !result.OK || json.Unmarshal(result.Result, &run) != nil {
			continue
		}
		// The receipt write on the same edge settles under the same state.
		if _, err := superauto.ParseSuiteReceipt(run); err == nil {
			out = append(out, run)
		}
	}
	return out
}

// requireGreenMeasurement is the suite script's own report: its stdout ends in
// a measurement line that passed, with a tip and a duration.
func requireGreenMeasurement(t *testing.T, run wf.RunResult) superauto.SuiteMeasurement {
	t.Helper()
	m, err := superauto.ParseSuiteReceipt(run)
	if err != nil || m.Status != "pass" || m.Exit != 0 || m.Tip == "" || m.Tip != m.Before.Client.Revision || m.DurationMs < 0 || m.Before != m.After {
		t.Fatalf("suite result carries no green measurement: %+v %v\nstdout: %s", m, err, run.Stdout)
	}
	return m
}

// requireReceiptFile finds the suite receipt the engine wrote under the run's
// records root, and that no measurement file exists anywhere.
func requireReceiptFile(t *testing.T, stateDir, workspace string) superauto.SuiteMeasurement {
	t.Helper()
	var receipts []string
	for _, root := range []string{stateDir, workspace} {
		_ = filepath.WalkDir(root, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() && d.Name() == ".git" {
				return filepath.SkipDir
			}
			switch d.Name() {
			case "suite-receipt.json":
				receipts = append(receipts, path)
			case "suite-measurement.json", "suite-green-tip", "sweep-check.json":
				t.Errorf("a measurement file exists: %s", path)
			}
			return nil
		})
	}
	if len(receipts) != 1 {
		t.Fatalf("receipts %v, want exactly one", receipts)
	}
	raw, err := os.ReadFile(receipts[0])
	if err != nil {
		t.Fatal(err)
	}
	run, err := superauto.ParseSuiteReceiptFile(string(raw))
	if err != nil {
		t.Fatalf("receipt %s: %v", receipts[0], err)
	}
	return requireGreenMeasurement(t, run)
}

// Whole CLI runs compete with other packages in the fork gate. Use the test's
// remaining budget, reserving ten percent for diagnostics and cleanup. Without
// a test deadline, the coordinator loop still enforces its own run limit.
func suiteReceiptContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), deadline.Add(-time.Until(deadline)/10))
	}
	return context.WithCancel(t.Context())
}

// Exercise the production caller: no workspace install or substituted argv. The
// suite script measures, the site writes its result as the receipt, and later
// steps read the receipt; no verb of the binary produces a measurement. The
// relocated driver is the shared uninterrupted run (uninterrupted: a fresh
// process at a different path resumed it before any unit, and its newly
// derived executable did not replace the persisted one); the installed driver
// is a run of its own.
func TestSuiteReceiptExternalCLI(t *testing.T) {
	t.Parallel()
	bin := setup(t)
	t.Run("relocated", func(t *testing.T) {
		t.Parallel()
		base := uninterrupted(t, bin)
		s := base.smoke(t)
		if base.installed {
			t.Fatal("unexpected workspace binary right after the run started")
		}
		missing := filepath.Join(s.dir, ".superpowers/bin/super")
		if _, err := os.Stat(missing); !os.IsNotExist(err) {
			t.Fatalf("measurement installed a binary: %v", err)
		}
		for _, r := range base.records {
			if r.Kind == wf.JournalRunStarted {
				var start wf.RunStartedData
				if err := json.Unmarshal(r.Data, &start); err != nil {
					t.Fatal(err)
				}
				if start.Params["measurementExecutable"] != base.first {
					t.Fatalf("wrong executable: %v, want %s", start.Params, base.first)
				}
			}
		}
		requireSweepAndFinishSuites(t, s, base.records)
	})
	t.Run("installed", func(t *testing.T) {
		t.Parallel()
		_, second := measurementDrivers(t, bin)
		installedSuiteReceiptCLI(t, second)
	})
}

// requireSweepAndFinishSuites: the sweep's result is a green measurement, and
// the finish either skipped on the receipt (reprinting that measurement) or
// ran and measured again; the receipt file holds the latest of them.
func requireSweepAndFinishSuites(t *testing.T, s *smoke, records []wf.JournalRecord) {
	t.Helper()
	sweeps := suiteResults(t, records, "ReportSweep")
	if len(sweeps) == 0 {
		t.Fatal("no real ReportSweep suite result")
	}
	measured := requireGreenMeasurement(t, sweeps[len(sweeps)-1])
	finishes := suiteResults(t, records, "VerifyTests")
	if len(finishes) == 0 {
		t.Fatal("no real finish suite result")
	}
	last := finishes[len(finishes)-1]
	final := requireGreenMeasurement(t, last)
	if last.Exit == 10 && final != measured {
		t.Fatalf("a skip must reprint the receipt's measurement: %+v, want %+v", final, measured)
	}
	if got := requireReceiptFile(t, s.stateDir, s.dir); got != final {
		t.Fatalf("the receipt holds %+v, want the finish's %+v", got, final)
	}
}

func installedSuiteReceiptCLI(t *testing.T, bin string) {
	t.Helper()
	s := prepare(t, bin)
	if out, code := s.cli("install", "--into", s.dir); code != 0 {
		t.Fatalf("install: %d %s", code, out)
	}
	s.sh(s.dir, "git", "add", ".gitignore", ".claude", ".agents")
	s.sh(s.dir, "git", "commit", "-qm", "installed skills")
	previous := s.stateDir
	s.stateDir += "-installed"
	if err := os.MkdirAll(s.stateDir, 0755); err != nil {
		t.Fatal(err)
	}
	env, err := os.ReadFile(filepath.Join(previous, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.stateDir, "env"), env, 0644); err != nil {
		t.Fatal(err)
	}
	s.bin = filepath.Join(s.dir, installBinPath)
	skills, err := filepath.Abs("../../evals/testdata/skills")
	if err != nil {
		t.Fatal(err)
	}
	out, code := s.cli("run", "--state-dir", s.stateDir, "--workspace", s.dir, "--harness", "claude", "--param", "slug=tinycalc",
		"--param", "goal=measure", "--param", "suite-command=true", "--assets", skills, "--param", "skillVersion=6.8")
	if code != 0 {
		t.Fatalf("installed run: %d %s", code, out)
	}
	s.run = wf.RunID(strings.TrimSpace(out))
	c := newCoordinator(s, "installed-measurement", "claude-code")
	ctx, cancel := suiteReceiptContext(t)
	defer cancel()
	finished := c.loop(ctx)
	c.wg.Wait()
	if !finished {
		s.dumpTail()
		t.Fatal("installed driver did not finish")
	}
	requireSweepAndFinishSuites(t, s, s.journal())
}

// This starts the actual standalone entry with a real completed epic. It stops at
// the reviewer handoff, after Code's suite ran, its result was written as the
// receipt, and the review source read the receipt against the identity of the
// tree.
func TestStandaloneSuiteReceiptExternalCLI(t *testing.T) {
	t.Parallel()
	first, _ := measurementDrivers(t, setup(t))
	s := prepare(t, first)
	s.sh(s.dir, "bd", "create", "standalone", "--id", "tc-measure", "--type", "epic")
	create := exec.Command("bd", "create", "completed task", "--parent", "tc-measure", "--json")
	create.Dir = s.dir
	raw, err := create.Output()
	var child struct{ ID string }
	if err != nil || json.Unmarshal(raw, &child) != nil || child.ID == "" {
		t.Fatalf("create completed child: %v %s", err, raw)
	}
	s.sh(s.dir, "bd", "close", child.ID)
	s.stateDir = filepath.Join(filepath.Dir(s.stateDir), "standalone-state")
	if err := os.MkdirAll(s.stateDir, 0755); err != nil {
		t.Fatal(err)
	}
	// Reuse the explicit eval environment; the standalone journal is separate.
	env, err := os.ReadFile(filepath.Join(filepath.Dir(s.stateDir), "state", "env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.stateDir, "env"), env, 0644); err != nil {
		t.Fatal(err)
	}
	skills, err := filepath.Abs("../../evals/testdata/skills")
	if err != nil {
		t.Fatal(err)
	}
	out, code := s.cli("run", "supercode", "--state-dir", s.stateDir, "--workspace", s.dir, "--harness", "claude",
		"--param", "epic=tc-measure", "--param", "slug=tinycalc", "--assets", skills, "--param", "suite-command=true")
	if code != 0 {
		t.Fatalf("standalone run: %d %s", code, out)
	}
	s.run = wf.RunID(strings.TrimSpace(out))
	deadline := time.Now().Add(45 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		out, code = s.wfCLI("next", "1", "--json")
		if code != 0 {
			t.Fatalf("next: %d %s", code, out)
		}
		var instructions []wf.Instruction
		if err := json.Unmarshal([]byte(out), &instructions); err != nil {
			t.Fatal(err)
		}
		for _, instruction := range instructions {
			if instruction.Kind == wf.InstructionAgent {
				if instruction.State != "super-code/FinalRev" {
					t.Fatalf("unexpected agent: %+v", instruction)
				}
				found = true
			}
		}
		if found {
			break
		}
		if s.status().Terminal != "" {
			break
		}
		// Ask again once the run moved (its journal grew or an effect settled).
		before := s.runActivity()
		poll(time.Second, func() bool { return s.runActivity() != before })
	}
	if !found {
		s.dumpTail()
		t.Fatal("standalone never reached measured review")
	}
	records := s.journal()
	suites := suiteResults(t, records, "StandaloneSuite")
	if len(suites) != 1 {
		t.Fatalf("standalone suite results %d, want 1", len(suites))
	}
	measured := requireGreenMeasurement(t, suites[0])
	if got := requireReceiptFile(t, s.stateDir, s.dir); got != measured {
		t.Fatalf("the receipt holds %+v, want the suite's %+v", got, measured)
	}
	observed := false
	for _, r := range records {
		if strings.HasSuffix(r.State, "StandaloneReviewSource") && r.Kind == wf.JournalObserved {
			var data wf.ObservedData
			var result wf.RunResult
			if json.Unmarshal(r.Data, &data) == nil && json.Unmarshal(data.Value, &result) == nil && strings.Contains(result.Stdout, `"client"`) {
				observed = true
			}
		}
	}
	if !observed {
		t.Fatal("the review source never observed the current identity")
	}
	if _, err := os.Stat(filepath.Join(s.dir, installBinPath)); !os.IsNotExist(err) {
		t.Fatalf("unexpected install: %v", err)
	}
}
