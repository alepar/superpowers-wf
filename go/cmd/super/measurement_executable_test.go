package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Keep relocatable driver copies on disk, including structural argv with spaces.
func measurementDrivers(t *testing.T, bin string) (string, string) {
	t.Helper()
	root := measurementGit(t, ".", "rev-parse", "--show-toplevel")
	scratch := filepath.Join(root, ".superpowers", "bin")
	if err := os.MkdirAll(scratch, 0755); err != nil {
		t.Fatal(err)
	}
	dir, err := os.MkdirTemp(scratch, "measurement drivers ")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(dir) })
	dir, err = filepath.Abs(dir)
	if err != nil {
		t.Fatal(err)
	}
	first, second := filepath.Join(dir, "first super"), filepath.Join(dir, "second super")
	for _, path := range []string{first, second} {
		if err := copyBinary(bin, path); err != nil {
			t.Fatal(err)
		}
	}
	return first, second
}

// Populated driver copies must stay invisible to whole-checkout measurements.
func TestMeasurementDriversPreserveCheckoutStatus(t *testing.T) {
	before := measurementGit(t, ".", "status", "--porcelain", "--untracked-files=all")
	bin := measurementBinary(t)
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

func requireMeasurementIntent(t *testing.T, records []wf.JournalRecord, state, bin string) {
	t.Helper()
	seen := false
	for _, r := range records {
		if r.State != state || r.Kind != wf.JournalEffectIntent {
			continue
		}
		var intent wf.EffectIntentData
		if err := json.Unmarshal(r.Data, &intent); err != nil {
			t.Fatal(err)
		}
		argv, ok := intent.Effect.Args["argv"].([]any)
		if !ok || len(argv) != 3 || argv[0] != bin || argv[1] != "__suite-measurement" || argv[2] != "docs/superpowers/runs/tinycalc" || intent.Effect.Args["dir"] != ".worktrees/super-auto/tinycalc" {
			t.Fatalf("incorrect executable/workdir/runDir binding: %s", r.Data)
		}
		t.Logf("measurement intent seq=%d state=%s %s", r.Seq, r.State, r.Data)
		seen = true
	}
	if !seen {
		t.Fatalf("missing %s intent", state)
	}
}

// Exercise the production caller: no workspace install or substituted argv.
func TestSuiteMeasurementExternalCLI(t *testing.T) {
	first, second := measurementDrivers(t, setup(t))
	bin := first
	s := prepare(t, bin)
	missing := filepath.Join(s.dir, ".superpowers/bin/super")
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("unexpected workspace binary: %v", err)
	}
	// A fresh process at a different path reconstructs the same definition.
	// Its newly derived executable must not replace the original persisted path.
	s.bin = second
	out, code := s.cli("run", "--state-dir", s.stateDir, "--workspace", s.dir,
		"--param", "slug=tinycalc", "--param", "goal=measure", "--param", "suite-command=true")
	if code != 0 || strings.TrimSpace(out) != string(s.run) {
		t.Fatalf("relocated resume: %d %s", code, out)
	}
	c := newCoordinator(s, "measurement", "claude-code")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	finished := c.loop(ctx)
	c.wg.Wait()
	if !finished {
		s.dumpTail()
		t.Fatal("direct CLI did not finish")
	}
	if _, err := os.Stat(missing); !os.IsNotExist(err) {
		t.Fatalf("measurement installed a binary: %v", err)
	}
	seen := false
	records := s.journal()
	requireMeasurementIntent(t, records, "SweepMeasurement", first)
	for _, r := range records {
		if r.Kind == wf.JournalRunStarted {
			var start wf.RunStartedData
			if err := json.Unmarshal(r.Data, &start); err != nil {
				t.Fatal(err)
			}
			if start.Params["measurementExecutable"] != bin {
				t.Fatalf("wrong executable: %v", start.Params)
			}
		}
		if r.State == "SweepMeasurement" && r.Kind == wf.JournalEffectResult {
			var result wf.EffectResultData
			if err := json.Unmarshal(r.Data, &result); err != nil {
				t.Fatal(err)
			}
			var output wf.RunResult
			if !result.OK || json.Unmarshal(result.Result, &output) != nil || output.Exit != 0 {
				t.Fatalf("hidden bridge failed: %s", r.Data)
			}
			seen = true
			t.Logf("measurement result seq=%d %s", r.Seq, r.Data)
		}
	}
	if !seen {
		t.Fatal("no real SweepMeasurement result")
	}
	t.Run("installed", func(t *testing.T) { installedMeasurementCLI(t, second) })
}

func installedMeasurementCLI(t *testing.T, bin string) {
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
		"--param", "goal=measure", "--param", "suite-command=true", "--param", "skillsRoot="+skills, "--param", "skillVersion=6.8")
	if code != 0 {
		t.Fatalf("installed run: %d %s", code, out)
	}
	s.run = wf.RunID(strings.TrimSpace(out))
	c := newCoordinator(s, "installed-measurement", "claude-code")
	ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
	defer cancel()
	finished := c.loop(ctx)
	c.wg.Wait()
	if !finished {
		s.dumpTail()
		t.Fatal("installed driver did not finish")
	}
	requireMeasurementIntent(t, s.journal(), "SweepMeasurement", s.bin)
	seen := false
	for _, r := range s.journal() {
		if r.State != "SweepMeasurement" || r.Kind != wf.JournalEffectResult {
			continue
		}
		var result wf.EffectResultData
		var output wf.RunResult
		if json.Unmarshal(r.Data, &result) != nil || !result.OK || json.Unmarshal(result.Result, &output) != nil || !validMeasurementResult(output) {
			t.Fatalf("installed bridge: %s", r.Data)
		}
		seen = true
	}
	if !seen {
		t.Fatal("installed driver skipped producer")
	}
}

// This starts the actual standalone entry with a real completed epic. It stops at
// the reviewer handoff, after Code's command and read-only proof both ran.
func TestStandaloneMeasurementExternalCLI(t *testing.T) {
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
		"--param", "epic=tc-measure", "--param", "slug=tinycalc", "--param", "skillsRoot="+skills, "--param", "suite-command=true")
	if code != 0 {
		t.Fatalf("standalone run: %d %s", code, out)
	}
	s.run = wf.RunID(strings.TrimSpace(out))
	deadline := time.Now().Add(45 * time.Second)
	found := false
	for time.Now().Before(deadline) {
		out, code = s.wfCLI("next", "1")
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
		time.Sleep(100 * time.Millisecond)
	}
	if !found {
		s.dumpTail()
		t.Fatal("standalone never reached measured review")
	}
	command, observed := false, false
	records := s.journal()
	requireMeasurementIntent(t, records, "StandaloneMeasurement", first)
	for _, r := range records {
		if r.State == "StandaloneMeasurement" && r.Kind == wf.JournalEffectResult {
			var result wf.EffectResultData
			var output wf.RunResult
			if json.Unmarshal(r.Data, &result) != nil || !result.OK || json.Unmarshal(result.Result, &output) != nil || !validMeasurementResult(output) {
				t.Fatalf("standalone bridge: %s", r.Data)
			}
			command = true
			t.Logf("standalone result seq=%d %s", r.Seq, r.Data)
		}
		if r.State == "StandaloneReviewSource" && r.Kind == wf.JournalObserved {
			var data wf.ObservedData
			var result wf.RunResult
			if json.Unmarshal(r.Data, &data) == nil && json.Unmarshal(data.Value, &result) == nil && validMeasurementResult(result) {
				observed = true
				t.Logf("standalone observation seq=%d %s", r.Seq, r.Data)
			}
		}
	}
	if !command || !observed {
		t.Fatalf("missing real boundaries command=%t observed=%t", command, observed)
	}
	if _, err := os.Stat(filepath.Join(s.dir, installBinPath)); !os.IsNotExist(err) {
		t.Fatalf("unexpected install: %v", err)
	}
}
