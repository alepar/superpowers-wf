// Package contain runs a command so that nothing it starts outlives it: the
// `super __contain` verb the finish smoke runs under (spw-m2j). The command
// gets a deadline; when it exits, or the deadline passes, every remaining
// descendant is stopped (TERM, then KILL after a grace period) and reaped
// before the helper returns. The result is the command's exit, 124 past the
// deadline (as timeout(1)), 2 on a usage error.
//
// On Linux the helper is a child subreaper, so a descendant that leaves the
// command's process group or session (setsid, nohup, a double fork) is still
// its child and is stopped too. Elsewhere it stops the command's process
// group, which a descendant in a new session escapes.
package contain

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"strconv"
	"time"
)

// Verb is the hidden super verb that runs Main.
const Verb = "__contain"

// TimedOut is the exit past the deadline.
const TimedOut = 124

// grace is how long a descendant has between TERM and KILL.
const grace = 2 * time.Second

const usage = "usage: super " + Verb + " --limit <seconds> -- <command> [args...]\n"

// Main parses `--limit <seconds> -- <command> [args...]` and runs the command
// contained.
func Main(args []string, stdout, stderr io.Writer) int {
	if len(args) < 4 || args[0] != "--limit" || args[2] != "--" {
		fmt.Fprint(stderr, usage)
		return 2
	}
	secs, err := strconv.Atoi(args[1])
	if err != nil || secs <= 0 {
		fmt.Fprint(stderr, usage)
		return 2
	}
	cmd := exec.Command(args[3], args[4:]...)
	// The streams are the helper's own files, so no copying goroutine holds
	// them; a descendant still writing keeps them open only until it is
	// stopped.
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	code, timedOut, err := run(cmd, time.Duration(secs)*time.Second)
	if err != nil {
		fmt.Fprintf(stderr, "%s: %v\n", Verb, err)
		return 127
	}
	if timedOut {
		fmt.Fprintf(stderr, "timed out after %ds\n", secs)
		return TimedOut
	}
	return code
}
