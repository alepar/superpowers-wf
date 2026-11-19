package superauto

import (
	"os"
	"os/exec"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The project coordinator (docs/plans/finish-menu.md in the engine repo): the
// seat a finished run hands its branch to for merging. It is resolved once,
// when a run is created, and recorded: the coordinatorSource param (and
// run.md's coordinator line) says how it was found, the coordinator param is
// the seat, and the handoff param is the command that delivers the hand-off
// message (stdin) to it, reading the seat as "$SUPER_COORDINATOR". Finish only
// reads these (and writes run.md's coordinator line from them); a resumed run
// may sit in another session.
//
// Only an explicit coordinator param makes a coordinator known. The plan
// derives one from the herdr-threads handoff that gave the launching session
// its task, but herdr-threads keeps no record of that handoff the binary can
// read back: a handoff's thread creation and first message look the same as
// any direct send's, and a seat's "launched" binding is replaced at its first
// check-in. The launching agent does know (its first prompt reads "Handoff:
// ..." and the task message names the sender), so the driver skills' Start
// sections have it pass --param coordinator=<seat> with coordinatorSource
// "handoff from <seat>"; with neither, nothing is derived and Finish shows
// the menu.

// The coordinator params.
const (
	CoordinatorParam       = "coordinator"
	CoordinatorSourceParam = "coordinatorSource"
	HandoffParam           = "handoff"
)

// herdrHandoffCommand is the handoff command a coordinator given inside a
// herdr-threads seat gets when no command is given.
const herdrHandoffCommand = `herdr-threads send --seat "$SUPER_COORDINATOR" --stdin`

// herdrPresent is true when this process runs in a herdr-threads seat with the
// CLI on PATH (a variable for tests).
var herdrPresent = func() bool {
	if os.Getenv("HERDR_PANE_ID") == "" && os.Getenv("HERDR_THREADS_SEAT_NAME") == "" && os.Getenv("HC_TERMINAL_ID") == "" {
		return false
	}
	_, err := exec.LookPath("herdr-threads")
	return err == nil
}

// coordinatorParams are the coordinator params, in derivation order: the
// source first (it decides the seat), then the seat, then the command.
func coordinatorParams() []wf.ParamSpec {
	return []wf.ParamSpec{
		{Name: CoordinatorSourceParam, Value: "handoff from <seat> | given: <seat> | none: <reason>",
			Source: "how the coordinator was found, once at launch", AtCreation: true, Derive: deriveCoordinatorSource},
		{Name: CoordinatorParam, Value: "<seat>",
			Source:     "the project coordinator a finished run hands its branch to; pass the seat that handed this session its task",
			AtCreation: true, Derive: func(rc wf.RunContext) (string, error) { return seatOfSource(rc.Params[CoordinatorSourceParam]), nil }},
		{Name: HandoffParam, Value: "<command reading the message on stdin and the seat as \"$SUPER_COORDINATOR\">",
			Source:     "the command that delivers the hand-off; the herdr-threads send line when the coordinator was given inside a herdr-threads seat",
			AtCreation: true, Derive: deriveHandoffCommand},
	}
}

// deriveCoordinatorSource records how the coordinator is found: given, or none
// with the reason.
func deriveCoordinatorSource(rc wf.RunContext) (string, error) {
	if seat := strings.TrimSpace(rc.Params[CoordinatorParam]); seat != "" {
		return "given: " + seat, nil
	}
	return "none: no coordinator given (herdr-threads keeps no readable record of a task handoff, so none is derived)", nil
}

// seatOfSource is the seat a coordinatorSource names, "" for none.
func seatOfSource(src string) string {
	for _, prefix := range []string{"given: ", HandoffSourcePrefix} {
		if seat, ok := strings.CutPrefix(src, prefix); ok {
			return strings.TrimSpace(seat)
		}
	}
	return ""
}

// HandoffSourcePrefix starts the coordinatorSource a launching agent passes
// when a herdr-threads handoff gave it the task.
const HandoffSourcePrefix = "handoff from "

// deriveHandoffCommand is the herdr-threads send line when the coordinator
// came from a herdr-threads handoff or was given inside a herdr-threads seat;
// otherwise none.
func deriveHandoffCommand(rc wf.RunContext) (string, error) {
	if rc.Params[CoordinatorParam] != "" && (strings.HasPrefix(rc.Params[CoordinatorSourceParam], HandoffSourcePrefix) || herdrPresent()) {
		return herdrHandoffCommand, nil
	}
	return "", nil
}

// coordinatorLine is run.md's coordinator line: the seat and how it was found,
// or none and why (the coordinatorSource param, resolved at launch). Finish's
// HandOffCheck writes it, from the plan's handoffSource, rather than the
// launch: a run created before these params has none to read, and a launch
// edge that bound it would stop that run's replay at WriteRunMD.
func coordinatorLine() wf.Effect {
	return setRunFieldText(wf.KeyOf("run-field", "{slug}", "coordinator", "{handoffSource}"), "coordinator", "{handoffSource}")
}

// legacyCoordinatorSource is the coordinator line of a run created before the
// coordinator params.
const legacyCoordinatorSource = "none: this run was created before the coordinator params"

// StatedCoordinator is the coordinator params of a run whose caller states the
// coordinator instead of `super run` deriving it (the offline evals): the
// seat, its handoff command, and the source a given coordinator records.
func StatedCoordinator(seat, handoff string) map[string]string {
	return map[string]string{CoordinatorParam: seat, HandoffParam: handoff, CoordinatorSourceParam: "given: " + seat}
}
