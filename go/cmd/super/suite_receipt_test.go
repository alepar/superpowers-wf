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

func makeMeasurementDrivers(bin string) (first, second, dir string, err error) {
	top, err := exec.Command("git", "rev-parse", "--show-toplevel").Output()
	if err != nil {
		return "", "", "", fmt.Errorf("git rev-parse --show-toplevel: %w", err)
	}
	scratch := filepath.Join(strings.TrimSpace(string(top)), ".superpowers", "bin")
	if err := os.MkdirAll(scratch, 0o755); err != nil {
		return "", "", "", err
	}
	if dir, err = os.MkdirTemp(scratch, "measurement drivers "); err != nil {
		return "", "", "", err
	}
	if dir, err = filepath.Abs(dir); err != nil {
		return "", "", dir, err
	}
	first, second = filepath.Join(dir, "first super"), filepath.Join(dir, "second super")
	for _, p := range []string{first, second} {
		if err := copyBinary(bin, p); err != nil {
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
		for _, p := range []string{first, second} {
			if !filepath.IsAbs(p) || !strings.Contains(p, " ") {
				t.Errorf("driver must have an absolute path with spaces: %s", p)
			}
			if st, err := os.Stat(p); err != nil || st.Size() == 0 || st.Mode()&0o111 == 0 {
				t.Errorf("driver unavailable, empty or not executable: %s: %v", p, err)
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
		out = append(out, run)
	}
	return out
}

func suiteReceiptContext(t *testing.T) (context.Context, context.CancelFunc) {
	t.Helper()
	if deadline, ok := t.Deadline(); ok {
		return context.WithDeadline(t.Context(), deadline.Add(-time.Until(deadline)/10))
	}
	return context.WithCancel(t.Context())
}

// TestSuiteReceiptExternalCLI exercises both the relocated binary (without a
// workspace install) and an installed `.superpowers/bin/super` binary driving
// VerifySuite to completion.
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
		requireVerifiedSuite(t, base.records)
	})
	t.Run("installed", func(t *testing.T) {
		t.Parallel()
		_, second := measurementDrivers(t, bin)
		installedSuiteReceiptCLI(t, second)
	})
}

func requireVerifiedSuite(t *testing.T, records []wf.JournalRecord) {
	t.Helper()
	results := suiteResults(t, records, "VerifySuite")
	if len(results) == 0 {
		t.Fatal("no VerifySuite result in journal")
	}
	last := results[len(results)-1]
	if last.Exit != 0 {
		t.Fatalf("VerifySuite exited %d, want 0 (stdout=%s stderr=%s)", last.Exit, last.Stdout, last.Stderr)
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
	if err := os.MkdirAll(s.stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	env, err := os.ReadFile(filepath.Join(previous, "env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.stateDir, "env"), env, 0o644); err != nil {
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
	requireVerifiedSuite(t, s.journal())
}

// TestStandaloneSuiteReceiptExternalCLI checks the standalone supercode entry
// reaches Design using the relocated driver without installing into workspace.
func TestStandaloneSuiteReceiptExternalCLI(t *testing.T) {
	t.Parallel()
	first, _ := measurementDrivers(t, setup(t))
	s := prepare(t, first)
	s.stateDir = filepath.Join(filepath.Dir(s.stateDir), "standalone-state")
	if err := os.MkdirAll(s.stateDir, 0o755); err != nil {
		t.Fatal(err)
	}
	env, err := os.ReadFile(filepath.Join(filepath.Dir(s.stateDir), "state", "env"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(s.stateDir, "env"), env, 0o644); err != nil {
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
				if instruction.State != "Design" {
					t.Fatalf("unexpected agent: %+v", instruction)
				}
				found = true
			}
		}
		if found || s.status().Terminal != "" {
			break
		}
		before := s.runActivity()
		poll(time.Second, func() bool { return s.runActivity() != before })
	}
	if !found {
		s.dumpTail()
		t.Fatal("standalone supercode never reached Design")
	}
	if _, err := os.Stat(filepath.Join(s.dir, installBinPath)); !os.IsNotExist(err) {
		t.Fatalf("unexpected install: %v", err)
	}
}
