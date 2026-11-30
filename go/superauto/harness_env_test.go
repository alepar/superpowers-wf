package superauto

import (
	"fmt"
	"os"
	"testing"

	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/internal/contain"
)

// harnessMarkers are the variables the engine detects a harness from.
var harnessMarkers = []string{
	"CLAUDECODE",
	"CLAUDE_CODE_ENTRYPOINT",
	"CLAUDE_CODE_SESSION_ID",
	"CODEX_THREAD_ID",
	"HERMES_SESSION_ID",
	"PI_SESSION_ID",
	"ANTIGRAVITY_CONVERSATION_ID",
	"ANTIGRAVITY_APP_DATA_DIR",
	"OPENCODE",
}

// TestMain makes the process look like a Claude Code session and nothing else:
// wftest starts runs with no way to name a harness, so the engine detects one
// from the environment, and these tests expect Claude's tier models whatever
// session launched them. It also applies evalenv's isolation once for the
// whole test binary (pinned HOME, XDG dirs and git identity under one temp
// root, a gh that always fails first on PATH, bd metrics off), so tests that
// exec git, bd or gh need no per-test t.Setenv and can run in parallel.
func TestMain(m *testing.M) {
	// The finish smoke script's tests run this binary as `super __contain`.
	if os.Getenv("SP_CONTAIN_HELPER") == "1" && len(os.Args) > 1 && os.Args[1] == contain.Verb {
		os.Exit(contain.Main(os.Args[2:], os.Stdout, os.Stderr))
	}
	root, err := evalenv.IsolateProcess()
	isolatedRoot = root
	if err != nil {
		fmt.Fprintln(os.Stderr, "superauto tests: isolating the process environment:", err)
		os.Exit(1)
	}
	for _, k := range harnessMarkers {
		os.Unsetenv(k)
	}
	os.Setenv("CLAUDECODE", "1")
	// No herdr-threads seat: coordinator derivation stays out of live state.
	for _, k := range []string{"HERDR_PANE_ID", "HERDR_THREADS_SEAT_NAME", "HC_TERMINAL_ID"} {
		os.Unsetenv(k)
	}
	code := m.Run()
	evalenv.RemoveRoot(root)
	os.Exit(code)
}

// isolatedRoot is the root TestMain isolated the process under.
var isolatedRoot string

// isolate returns the root TestMain isolated the process under. The process
// already carries evalenv's scrub and pins and the Claude pin, so a test that
// execs git, bd or gh needs nothing per test and may run in parallel.
func isolate(t *testing.T) string {
	t.Helper()
	return isolatedRoot
}
