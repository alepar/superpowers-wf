package evalenv

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func lookup(env []string, k string) (string, int) {
	v, n := "", 0
	for _, kv := range env {
		if kk, vv, _ := strings.Cut(kv, "="); kk == k {
			v, n = vv, n+1
		}
	}
	return v, n
}

func TestBuildScrubsAndPins(t *testing.T) {
	root := t.TempDir()
	base := []string{"PATH=/bin", "HOME=/real/home", "XDG_STATE_HOME=/real/state", "GIT_CONFIG_GLOBAL=/real/gitconfig", "KEEP=1"}
	for _, k := range Scrubbed {
		base = append(base, k+"=inherited")
	}
	env := Build(base, root)
	for _, k := range Scrubbed {
		if v, n := lookup(env, k); n != 0 {
			t.Errorf("%s survived the scrub as %q", k, v)
		}
	}
	want := map[string]string{
		"HOME": filepath.Join(root, "home"), "XDG_STATE_HOME": filepath.Join(root, "state"),
		"XDG_CONFIG_HOME": filepath.Join(root, "home", ".config"), "GIT_CONFIG_NOSYSTEM": "1",
		"GIT_CONFIG_GLOBAL": os.DevNull, "GIT_AUTHOR_NAME": "eval", "GIT_COMMITTER_DATE": "2026-01-01T00:00:00Z",
	}
	for k, w := range want {
		if v, n := lookup(env, k); n != 1 || v != w {
			t.Errorf("%s = %q (%d times), want %q once", k, v, n, w)
		}
	}
	for _, k := range []string{"PATH", "KEEP"} {
		if _, n := lookup(env, k); n != 1 {
			t.Errorf("%s was not carried over (%d times)", k, n)
		}
	}
}

func TestStateFileNamesEverySetting(t *testing.T) {
	root := t.TempDir()
	repo := t.TempDir()
	lines := strings.Split(strings.TrimSpace(StateFile(root, repo)), "\n")
	if got, want := len(lines), len(Pinned(root))+len(Scrubbed)+1; got != want {
		t.Fatalf("%d lines, want %d", got, want)
	}
	if got, want := lines[len(lines)-1], "BEADS_DIR="+filepath.Join(repo, ".beads"); got != want {
		t.Errorf("last line %q, want %q", got, want)
	}
	scrub, pin := -1, -1
	for i, l := range lines {
		if l == "-BEADS_DIR" {
			scrub = i
		}
		if strings.HasPrefix(l, "BEADS_DIR=") {
			pin = i
		}
	}
	if scrub < 0 || pin < scrub {
		t.Errorf("BEADS_DIR pin at %d must come after its scrub at %d", pin, scrub)
	}
	for _, k := range Scrubbed {
		found := false
		for _, l := range lines {
			found = found || l == "-"+k
		}
		if !found {
			t.Errorf("no -%s line", k)
		}
	}
}

func TestApplyScrubsTheProcess(t *testing.T) {
	t.Setenv("CLAUDE_CODE_SESSION_ID", "fake")
	t.Setenv("GIT_DIR", "/nonexistent")
	root := t.TempDir()
	Apply(t, root)
	if v, ok := os.LookupEnv("CLAUDE_CODE_SESSION_ID"); ok {
		t.Errorf("session id still set to %q", v)
	}
	if _, ok := os.LookupEnv("GIT_DIR"); ok {
		t.Error("GIT_DIR still set")
	}
	if got := os.Getenv("HOME"); got != filepath.Join(root, "home") {
		t.Errorf("HOME = %q", got)
	}
}

func TestSetupTurnsBdMetricsOff(t *testing.T) {
	if _, err := exec.LookPath("bd"); err != nil {
		t.Skip("bd is not on PATH; skipping the metrics check")
	}
	root := t.TempDir()
	if err := Setup(root); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bd", "metrics")
	cmd.Env = Build(os.Environ(), root)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("bd metrics: %v\n%s", err, out)
	}
	if !strings.Contains(string(out), "metrics: OFF") {
		t.Errorf("bd metrics under the env says:\n%s", out)
	}
}

// isolationProbe points GIT_DIR and BEADS_DIR at a decoy repo, calls isolate,
// then commits in a fresh dir with the process env: the call isolation must
// protect. It returns the decoy's commit count before and after. isolate
// returns the isolation root, or "" when it isolates nothing; the env, HOME
// and gh assertions run only for a real root. The decoy is built and counted
// under Build, so an inherited GIT_DIR cannot reach the caller's repo.
func isolationProbe(t *testing.T, isolate func(t *testing.T) string) (before, after string) {
	t.Helper()
	decoy := t.TempDir()
	fixtureEnv := Build(os.Environ(), t.TempDir())
	git := func(args ...string) string {
		cmd := exec.Command("git", append([]string{"-C", decoy}, args...)...)
		cmd.Env = fixtureEnv
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	count := func() string { return git("rev-list", "--count", "--all") }
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "seed")
	before = count()
	t.Run("probe", func(t *testing.T) {
		t.Setenv("GIT_DIR", filepath.Join(decoy, ".git"))
		t.Setenv("BEADS_DIR", filepath.Join(decoy, ".beads"))
		for k, v := range map[string]string{"GIT_AUTHOR_NAME": "p", "GIT_AUTHOR_EMAIL": "p@p",
			"GIT_COMMITTER_NAME": "p", "GIT_COMMITTER_EMAIL": "p@p"} {
			t.Setenv(k, v)
		}
		root := isolate(t)
		if root != "" {
			for _, k := range []string{"GIT_DIR", "BEADS_DIR"} {
				if v, ok := os.LookupEnv(k); ok {
					t.Errorf("%s survived Isolate as %q", k, v)
				}
			}
			if v := os.Getenv("GIT_CONFIG_GLOBAL"); v != os.DevNull {
				t.Errorf("GIT_CONFIG_GLOBAL = %q, want %q", v, os.DevNull)
			}
			if v := os.Getenv("HOME"); !strings.HasPrefix(v, root) {
				t.Errorf("HOME = %q, not under %q", v, root)
			}
			gh, err := exec.LookPath("gh")
			if err != nil || gh != filepath.Join(root, "shim", "gh") {
				t.Errorf("gh resolves to %q (%v), want the shim under %s", gh, err, root)
			}
			if err := exec.Command("gh", "auth", "status").Run(); err == nil {
				t.Error("the gh shim exited 0")
			}
		}
		work := t.TempDir()
		for _, argv := range [][]string{{"init", "-q"}, {"commit", "-q", "--allow-empty", "-m", "inside"}} {
			cmd := exec.Command("git", argv...)
			cmd.Dir = work
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", argv, err, out)
			}
		}
	})
	return before, count()
}

func TestIsolateScrubsAndShimsGh(t *testing.T) {
	before, after := isolationProbe(t, func(t *testing.T) string { return Isolate(t) })
	if after != before {
		t.Errorf("decoy has %s commits after, %s before", after, before)
	}
}

// The probe's assertion must fail without isolation: otherwise it is vacuous.
func TestIsolationProbeDetectsNoIsolation(t *testing.T) {
	before, after := isolationProbe(t, func(*testing.T) string { return "" })
	if after == before {
		t.Errorf("decoy still has %s commits with no isolation; the probe cannot detect a leak", after)
	}
}
