package contain

import (
	"bytes"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"
)

// TestMain re-executes this test binary as the helper when asked, so the
// subreaper never runs inside the test process (it would reap other tests'
// children).
func TestMain(m *testing.M) {
	if os.Getenv("SP_CONTAIN_HELPER") == "1" {
		os.Exit(Main(os.Args[1:], os.Stdout, os.Stderr))
	}
	os.Exit(m.Run())
}

// helper runs the helper on argv with limit seconds; it returns the exit
// code, the combined output and how long it took.
func helper(t *testing.T, limit string, argv ...string) (int, string, time.Duration) {
	t.Helper()
	cmd := exec.Command(os.Args[0], append([]string{"--limit", limit, "--"}, argv...)...)
	cmd.Env = append(os.Environ(), "SP_CONTAIN_HELPER=1")
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	start := time.Now()
	err := cmd.Run()
	var ee *exec.ExitError
	if err != nil && !errors.As(err, &ee) {
		t.Fatal(err)
	}
	return cmd.ProcessState.ExitCode(), out.String(), time.Since(start)
}

// alive reports whether the pid written to file is still a live process.
func alive(t *testing.T, file string) bool {
	t.Helper()
	raw, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("pid file: %v", err)
	}
	pid, err := strconv.Atoi(strings.TrimSpace(string(raw)))
	if err != nil {
		t.Fatal(err)
	}
	if err := syscall.Kill(pid, 0); err != nil {
		return false
	}
	// A zombie no one reaps is dead for our purpose.
	stat, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return false
	}
	_, rest, _ := strings.Cut(string(stat), ") ")
	return !strings.HasPrefix(rest, "Z")
}

func TestLeaderExitIsTheResult(t *testing.T) {
	if code, out, _ := helper(t, "30", "bash", "-c", "echo hi; exit 3"); code != 3 || out != "hi\n" {
		t.Errorf("exit %d output %q, want 3 and hi", code, out)
	}
	if code, _, _ := helper(t, "30", "true"); code != 0 {
		t.Errorf("true exited %d", code)
	}
}

// The reviewer's four leaks (spw-m2j round 3): each descendant is gone when
// the helper returns, whatever it did to escape the smoke's process group.
func TestNoDescendantOutlivesTheHelper(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("the subreaper is Linux's; elsewhere the helper kills the process group")
	}
	cases := []struct {
		name, limit, script string
		code                int
	}{
		{"a waiting child at the deadline", "1", `sleep 60 & echo $! > "$P"; wait`, 124},
		{"a child in a new session at the deadline", "1", `setsid sleep 60 & echo $! > "$P"; sleep 60`, 124},
		{"a child ignoring TERM at the deadline", "1", `bash -c 'trap "" TERM; echo $$ > "$P"; while :; do sleep 0.1; done' & sleep 60`, 124},
		{"a nohup child after a normal return", "30", `nohup sleep 60 >/dev/null 2>&1 & echo $! > "$P"; sleep 0.2; exit 0`, 0},
		{"a double-forked daemon after a normal return", "30", `( setsid bash -c 'echo $$ > "$P"; exec sleep 60' & ) ; sleep 0.2; exit 0`, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			pidFile := filepath.Join(t.TempDir(), "pid")
			t.Setenv("P", pidFile)
			code, out, took := helper(t, c.limit, "bash", "-c", c.script)
			if code != c.code {
				t.Errorf("exit %d (output %q), want %d", code, out, c.code)
			}
			if alive(t, pidFile) {
				t.Errorf("a descendant is still running after the helper returned (%s)", took)
			}
			if took > 20*time.Second {
				t.Errorf("the helper took %s", took)
			}
		})
	}
}

func TestUsage(t *testing.T) {
	if code, out, _ := helper(t, "x", "true"); code != 2 || !strings.Contains(out, "usage") {
		t.Errorf("a bad limit: exit %d output %q, want 2 and the usage", code, out)
	}
}
