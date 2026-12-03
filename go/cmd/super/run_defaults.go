package main

import (
	"slices"
	"strings"
)

// The herdr-threads names: the variable a process is seated by, and the
// identities of the coordinator's own pane and terminal, which a child must
// not inherit or it would speak from the coordinator's seat.
const (
	seatNameVar = "HERDR_THREADS_SEAT_NAME"
	paneVar     = "HERDR_PANE_ID"
	terminalVar = "HC_TERMINAL_ID"
	// continuityVar carries the coordinator's seat across its own session
	// changes; presented by a child it would claim that seat.
	continuityVar = "HERDR_THREADS_CONTINUITY_KEY"
)

// runDefaults is args with this workflow's defaults for `run` placed ahead
// of the caller's own flags, which the engine parses after them:
//
//   - --subscription-only: a headless child is billed to the login the
//     person already has, never to a metered key in the environment. The
//     caller turns it off with --subscription-only=false.
//   - under herdr-threads (env names a pane, a terminal or a seat): each
//     headless child gets a seat of its own, named by the handle the engine
//     mints and shows in status, and never the coordinator's pane or
//     terminal, named seat or continuity key (the sockets it reaches
//     herdr by are kept). The caller's own --child-handle-env replaces
//     the variable; the coordinator's identities are dropped either
//     way, beside any drops of the caller's. (The engine sets the handle
//     after it scrubs, so the default handle still arrives.)
//
// The caller's words are not read: a default is always added, and a later
// value of the same flag is the one in force. Any other command is
// returned as given.
func runDefaults(args []string, env func(string) string) []string {
	if len(args) == 0 || args[0] != "run" {
		return args
	}
	add := []string{"--subscription-only"}
	if env(paneVar) != "" || env(terminalVar) != "" || env(seatNameVar) != "" {
		add = append(add, "--child-handle-env", seatNameVar, "--child-env-drop", paneVar, "--child-env-drop", terminalVar, "--child-env-drop", seatNameVar, "--child-env-drop", continuityVar)
	}
	// After the entry when one is named first (`run <entry> --flag ...`).
	at := 1
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		at = 2
	}
	return append(append(slices.Clone(args[:at]), add...), args[at:]...)
}
