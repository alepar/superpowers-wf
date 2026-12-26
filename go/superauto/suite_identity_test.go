package superauto

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func linkedSuiteRepo(t *testing.T) (*scriptRepo, *scriptRepo) {
	t.Helper()
	client, engine := newScriptRepo(t), newScriptRepo(t)
	client.commit(".gitignore", "go/.engine\n")
	if err := os.MkdirAll(filepath.Join(client.dir, "go"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(engine.dir, filepath.Join(client.dir, "go/.engine")); err != nil {
		t.Fatal(err)
	}
	return client, engine
}

// A change to either repository after a green run is a different identity: the
// finish runs, and the measurement says pass only when the new tree is clean.
// An engine HEAD change with an unchanged client tip never skips.
func TestSuiteIdentityRejectsChangedInputs(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"engine-commit", "client-commit", "engine-unstaged", "engine-staged", "engine-untracked", "client-unstaged", "client-staged", "client-untracked", "retarget", "missing-link"} {
		t.Run(kind, func(t *testing.T) {
			c, e := linkedSuiteRepo(t)
			if code, _ := c.suite(finishFlags, "true"); code != 0 {
				t.Fatal(code)
			}
			tip := c.git("rev-parse", "HEAD")
			switch kind {
			case "engine-commit":
				e.commit("b.go", "package b\n")
			case "client-commit":
				c.commit("b.go", "package b\n")
			case "engine-unstaged", "engine-staged":
				e.write("a.go", "package changed\n")
				if kind == "engine-staged" {
					e.git("add", "a.go")
				}
			case "engine-untracked":
				e.write("extra", "product")
			case "client-unstaged", "client-staged":
				c.write("a.go", "package changed\n")
				if kind == "client-staged" {
					c.git("add", "a.go")
				}
			case "client-untracked":
				c.write("extra", "product")
			case "retarget":
				other := &scriptRepo{t: t, dir: filepath.Join(t.TempDir(), "clone")}
				e.git("clone", "-q", e.dir, other.dir)
				if err := os.Remove(filepath.Join(c.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other.dir, filepath.Join(c.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
			case "missing-link":
				if err := os.RemoveAll(e.dir); err != nil {
					t.Fatal(err)
				}
			}
			if code, _ := c.suite(finishFlags, "true"); code == suiteExitSkipped || c.runs() != 2 {
				t.Fatalf("changed %s reused green: exit=%d runs=%d", kind, code, c.runs())
			}
			m := c.measurement()
			want := "pass"
			if strings.Contains(kind, "staged") || strings.Contains(kind, "untracked") || kind == "missing-link" {
				want = "invalid"
			}
			if m.Status != want {
				t.Fatalf("status=%v, want %s", m.Status, want)
			}
			if strings.HasPrefix(kind, "engine-") && kind != "engine-commit" || kind == "retarget" || kind == "missing-link" {
				if m.Tip != tip {
					t.Errorf("client tip moved without a client commit: %q -> %q", tip, m.Tip)
				}
			}
		})
	}
}

func TestSuiteIdentityMeasurementOutcomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, cmd, status string
		exit              int
	}{
		{"green", "true", "pass", 0}, {"red", "exit 2", "fail", 2}, {"timeout", "exit 124", "unavailable", 124}, {"missing-command", "a_command_that_does_not_exist", "unavailable", 127},
		{"engine-mutation", "git -C go/.engine -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit --allow-empty -qm mutation", "invalid", 0},
		{"client-mutation", "git -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit --allow-empty -qm mutation", "invalid", 0},
		{"during-dirt", "echo dirt > go/.engine/extra", "invalid", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := linkedSuiteRepo(t)
			if code, _ := c.suite(sweepFlags, tc.cmd); code != tc.exit {
				t.Fatalf("exit %d want %d", code, tc.exit)
			}
			m := c.measurement()
			if m.Status != tc.status || m.Exit != tc.exit || m.Command == "" {
				t.Fatalf("measurement %+v, want status %s exit %d", m, tc.status, tc.exit)
			}
			if m.Before.Client.Revision == "" || m.Before.Engine.Revision == "" || m.After.Client.Revision == "" || m.After.Engine.Revision == "" {
				t.Fatalf("missing identity: %+v", m)
			}
			if tc.status == "invalid" && m.Before == m.After {
				t.Fatalf("invalid run measured one identity: %+v", m)
			}
			if tc.status != "pass" {
				if code, _ := c.suite(finishFlags, "true"); code == suiteExitSkipped {
					t.Fatalf("a %s receipt skipped", tc.status)
				}
			}
		})
	}
}

// The identity is the actual link target on every observation, before and after
// the command, and a skip needs the same pair.
func TestSuiteIdentityResolvesActualTargetBeforeAndAfter(t *testing.T) {
	t.Parallel()
	c, e := linkedSuiteRepo(t)
	target := filepath.Join(e.dir, "api")
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(c.dir, "go/.engine")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.suite(sweepFlags, "true"); code != 0 {
		t.Fatal(code)
	}
	m := c.measurement()
	if m.Status != "pass" || m.Before.EngineTarget != target || m.Before.Engine.Root != e.dir || m.Before.Client.Root != c.dir || m.Before.Engine.Revision != e.git("rev-parse", "HEAD") || m.Before.Client.Revision != c.git("rev-parse", "HEAD") || m.Before != m.After {
		t.Fatalf("wrong actual identity: %+v", m)
	}
	if code, _ := c.suite(finishFlags, "true"); code != suiteExitSkipped {
		t.Fatalf("unchanged linked pair did not skip: %d", code)
	}
	other := filepath.Join(t.TempDir(), "clone")
	e.git("clone", "-q", e.dir, other)
	if code, _ := c.suite(sweepFlags, "ln -sfn '"+other+"' go/.engine"); code != 0 {
		t.Fatal(code)
	}
	m = c.measurement()
	if m.Status != "invalid" || m.Before.EngineTarget == m.After.EngineTarget || m.Before.Engine.Revision != m.After.Engine.Revision || m.After.Engine.Root != other {
		t.Fatalf("during-measurement retarget accepted or not observed: %+v", m)
	}
}

// The run records root is outside the checkout: nothing is excluded from the
// tree's cleanliness, and the records root never makes the tree dirty.
func TestSuiteIdentityRecordsRootIsOutsideTheTree(t *testing.T) {
	t.Parallel()
	c, _ := linkedSuiteRepo(t)
	if code, _ := c.suite(sweepFlags, "true"); code != 0 {
		t.Fatal(code)
	}
	m := c.measurement()
	if m.Status != "pass" || !m.After.Client.Clean || m.After.ArtifactDirectory != c.records {
		t.Fatalf("records outside the checkout: %+v", m)
	}
	c.write("docs/superpowers/runs/demo/run.md", "in-tree run artifact\n")
	if code, _ := c.suite(sweepFlags, "true"); code != 0 {
		t.Fatal(code)
	}
	if m := c.measurement(); m.Status != "invalid" {
		t.Errorf("an untracked file in the checkout measured %+v, want invalid: no run directory is excluded", m)
	}
}

func TestSuiteIdentityPortableWithoutGNURealpathOrBash41(t *testing.T) {
	t.Parallel()
	if strings.ContainsAny(suiteIdentityScript, "{}") {
		t.Fatalf("suiteIdentityScript contains literal braces")
	}
	for _, banned := range []string{"realpath -m", "realpath --relative-to", "realpath -e", "read -r -N"} {
		if strings.Contains(suiteIdentityScript, banned) {
			t.Fatalf("suiteIdentityScript contains non-portable token %q", banned)
		}
	}

	// Quote helper round-trips quotes, backslashes, tabs, newlines, UTF-8, and control chars.
	wantStr := "quote:\" slash:\\ tab:\t nl:\n cr:\r ctrl:\x01\x1f utf8:café"
	qCmd := exec.Command("bash", "-c", suiteIdentityScript+`q "$1"`, "test-q", wantStr)
	qOut, err := qCmd.Output()
	if err != nil {
		t.Fatalf("q helper failed: %v", err)
	}
	var gotStr string
	if err := json.Unmarshal(qOut, &gotStr); err != nil || gotStr != wantStr {
		t.Fatalf("q round-trip = %q (err=%v), want %q (raw=%s)", gotStr, err, wantStr, string(qOut))
	}

	// Stub out realpath with a BSD-like binary that rejects GNU flags (-m, --relative-to, -e).
	stubBin := t.TempDir()
	stubRealpath := filepath.Join(stubBin, "realpath")
	if err := os.WriteFile(stubRealpath, []byte("#!/bin/sh\nexit 1\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	origPath := os.Getenv("PATH")
	envWithStub := append(os.Environ(), "PATH="+stubBin+string(os.PathListSeparator)+origPath)

	c, e := linkedSuiteRepo(t)
	nonExistentRunDir := filepath.Join(t.TempDir(), "nested", "run-records")

	capCmd := exec.CommandContext(context.Background(), "bash", "-c", suiteIdentityScript+`dir=$1; capture`, "suite-identity", nonExistentRunDir)
	capCmd.Dir = c.dir
	capCmd.Env = envWithStub
	capOut, err := capCmd.Output()
	if err != nil {
		t.Fatalf("capture with stubbed realpath exited non-zero: %v (out=%s)", err, string(capOut))
	}
	var id SuiteIdentity
	if err := json.Unmarshal(capOut, &id); err != nil {
		t.Fatalf("unmarshal identity: %v (%s)", err, string(capOut))
	}
	if !validSuiteIdentity(id) || id.Client.Root != c.dir || id.Engine.Root != e.dir || id.ArtifactDirectory != nonExistentRunDir {
		t.Fatalf("unexpected identity under stubbed realpath: %+v", id)
	}

	// VerifySuite script also records status="pass" when GNU realpath is unavailable.
	receiptPath := filepath.Join(t.TempDir(), "records", "suite-receipt.json")
	vsCmd := exec.Command("bash", "-c", verifySuiteScript, "verify-suite", "true", receiptPath)
	vsCmd.Dir = c.dir
	vsCmd.Env = envWithStub
	vsOut, err := vsCmd.CombinedOutput()
	if err != nil {
		t.Fatalf("verifySuiteScript with stubbed realpath failed: %v\n%s", err, string(vsOut))
	}
	rawReceipt, err := os.ReadFile(receiptPath)
	if err != nil {
		t.Fatalf("read verifySuite receipt: %v", err)
	}
	rr, err := ParseSuiteReceiptFile(string(rawReceipt))
	if err != nil {
		t.Fatalf("parse receipt file: %v", err)
	}
	m, err := ParseSuiteReceipt(rr)
	if err != nil || m.Status != "pass" || m.Exit != 0 {
		t.Fatalf("verifySuite measurement = %+v (err=%v), want status=pass exit=0", m, err)
	}

	// Dirty tree with >10 files caps Dirty to 10 lines while DirtyCount tracks total,
	// and oversized paths cap cleanly to whole lines <= 4096 bytes.
	for i := range 14 {
		c.write(fmt.Sprintf("dirty-%02d.txt", i), "x\n")
	}
	dirtyID, err := CaptureSuiteIdentity(context.Background(), c.dir, nonExistentRunDir)
	if err != nil {
		t.Fatalf("CaptureSuiteIdentity on dirty tree: %v", err)
	}
	if dirtyID.Client.Clean || dirtyID.Client.DirtyCount != 14 {
		t.Fatalf("dirty count/clean = (%v, %d), want (false, 14)", dirtyID.Client.Clean, dirtyID.Client.DirtyCount)
	}
	if lines := strings.Split(dirtyID.Client.Dirty, "\n"); len(lines) != suiteDirtyCap {
		t.Fatalf("dirty lines = %d, want %d (%q)", len(lines), suiteDirtyCap, dirtyID.Client.Dirty)
	}

	// Oversized dirty paths fit whole lines within 4096 UTF-8 bytes.
	longSeg := strings.Repeat("a", 200)
	for i := range 10 {
		rel := filepath.Join(longSeg, longSeg, longSeg, fmt.Sprintf("long-%02d-%s.txt", i, longSeg))
		c.write(rel, "x\n")
	}
	bigDirtyID, err := CaptureSuiteIdentity(context.Background(), c.dir, nonExistentRunDir)
	if err != nil {
		t.Fatalf("CaptureSuiteIdentity on long dirty paths: %v", err)
	}
	if len(bigDirtyID.Client.Dirty) > 4096 {
		t.Fatalf("dirty bytes = %d, exceeds 4096 cap", len(bigDirtyID.Client.Dirty))
	}
	for _, ln := range strings.Split(bigDirtyID.Client.Dirty, "\n") {
		if ln != "" && !strings.HasSuffix(ln, ".txt") {
			t.Fatalf("dirty list truncated mid-line: %q", ln)
		}
	}
}
