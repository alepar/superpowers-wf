package superauto

import (
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Item 24 / artifact-identity C1: a failing suite's Gates row names the
// failure where it printed (the end of the output), past the measurement
// line, and points at the full output when the receipt was cut.
func TestSuiteGateShowsTheFailureTail(t *testing.T) {
	t.Parallel()
	rr := wf.RunResult{Exit: 1,
		Stdout: wf.ElisionLine(900000) + "ok   pkg/a\n--- FAIL: TestLast (0.01s)\nFAIL\tpkg/b\n\nsuite-measurement: {\"status\":\"fail\"}\n",
		Output: "/runs/r/effects/7.json.out"}
	got := suiteGateResult("fail", rr)
	for _, want := range []string{"fail", "FAIL\tpkg/b", "full output: /runs/r/effects/7.json.out"} {
		if !strings.Contains(got, want) {
			t.Errorf("gate result %q lacks %q", got, want)
		}
	}
	if strings.Contains(got, "suite-measurement") || strings.Contains(got, "elided") {
		t.Errorf("gate result %q shows the measurement or the elision line", got)
	}
	if got := suiteGateResult("pass", rr); got != "pass" {
		t.Errorf("a passing suite's row %q, want just pass", got)
	}
	if got := suiteGateResult("fail", wf.RunResult{}); got != "fail" {
		t.Errorf("a failing suite with no receipt output %q, want just fail", got)
	}
	if got := suiteGateResult("fail", wf.RunResult{Stderr: "boom\n"}); got != "fail: boom" {
		t.Errorf("failure printed on stderr only: %q", got)
	}
	// The Gates row escapes the cell (sink.Row); the result is the raw line.
	if got := suiteGateResult("fail", wf.RunResult{Stdout: "a | b\n"}); got != "fail: a | b" {
		t.Errorf("pipe in the failure line: %q, want it as printed", got)
	}
	if got := suiteGateResult("fail", wf.RunResult{Stdout: strings.Repeat("x", 5000) + "\n"}); len([]rune(got)) > suiteTailMax+20 {
		t.Errorf("a 5000-char line gave a %d-char row, want it capped", len(got))
	}
}
