package superauto

import (
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// suiteGateResult is the suite row's Result: the measurement status, and for a
// suite that did not pass, the last line it printed (where a failure prints)
// and the full output's path when the receipt keeps only its tail
// (artifact-identity C1).
func suiteGateResult(status string, receipt wf.RunResult) string {
	if status == "" || status == "pass" {
		return status
	}
	out := status
	if line := lastOutputLine(receipt.Stdout); line != "" {
		out += ": " + line
	} else if line := lastOutputLine(receipt.Stderr); line != "" {
		out += ": " + line
	}
	if receipt.Output != "" {
		out += " (full output: " + receipt.Output + ")"
	}
	return out
}

// lastOutputLine is the last non-empty line of s that is neither the suite's
// measurement line nor the elision marker of a cut stream.
func lastOutputLine(s string) string {
	lines := strings.Split(s, "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		l := strings.TrimSpace(lines[i])
		if l == "" || strings.HasPrefix(l, "suite-measurement: ") || (strings.HasPrefix(l, "... <") && strings.HasSuffix(l, "bytes elided> ...")) {
			continue
		}
		// The line goes into a Gates table cell, which escapes it (sink.Row),
		// and into a fix bead's description; a long line (minified JSON) is
		// capped.
		return truncateRunes(l, suiteTailMax)
	}
	return ""
}

// suiteTailMax caps the failure line a suite's Gates row shows.
const suiteTailMax = 200
