package superauto

import (
	"os"
	"testing"

	"github.com/alepar/superpowers-wf/go/evals/evalenv"
)

// harnessMarkers are the variables the engine detects a harness from.
var harnessMarkers = []string{"CLAUDECODE", "CLAUDE_CODE_ENTRYPOINT", "CODEX_THREAD_ID"}

// TestMain makes the process look like a Claude Code session and nothing else:
// wftest starts runs with no way to name a harness, so the engine detects one
// from the environment, and these tests expect Claude's tier models whatever
// session launched them.
func TestMain(m *testing.M) {
	for _, k := range harnessMarkers {
		os.Unsetenv(k)
	}
	os.Setenv("CLAUDECODE", "1")
	// No herdr-threads seat: coordinator derivation stays out of live state.
	for _, k := range []string{"HERDR_PANE_ID", "HERDR_THREADS_SEAT_NAME", "HC_TERMINAL_ID"} {
		os.Unsetenv(k)
	}
	os.Exit(m.Run())
}

// isolate is evalenv.Isolate, which scrubs the harness markers, with the
// Claude pin restored for the in-process engine.
func isolate(t *testing.T) string {
	t.Helper()
	root := evalenv.Isolate(t)
	t.Setenv("CLAUDECODE", "1")
	return root
}
