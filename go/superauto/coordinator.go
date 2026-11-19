package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The project coordinator (docs/plans/finish-menu.md in the engine repo): the
// seat a finished run hands its branch to for merging. It is resolved once,
// when a run is created, and recorded: the coordinatorSource param (and
// run.md's coordinator line) says how it was found, the coordinator param is
// the seat, and the handoff param is the command that delivers the hand-off
// message (stdin) to it, with {coordinator} replaced by the seat. Finish only
// reads these; a resumed run may sit in another session.
//
// An explicit coordinator param wins. Otherwise, only when herdr-threads is
// present, the coordinator is derived from the herdr-threads handoff that gave
// the launching session its task: the seat that created a thread with this
// seat right after this seat was created and posted its first message there.
// More than one candidate, or none, derives nothing, and Finish shows the menu.

// The coordinator params.
const (
	CoordinatorParam       = "coordinator"
	CoordinatorSourceParam = "coordinatorSource"
	HandoffParam           = "handoff"
)

// herdrHandoffCommand is the handoff command a herdr-threads coordinator gets
// when none is given.
const herdrHandoffCommand = "herdr-threads send --seat {coordinator} --stdin"

// handoffWindowMS is how soon after this seat's creation the handing seat's
// thread must be created to count as the handoff that gave the task.
const handoffWindowMS = 60_000

// herdrRun runs herdr-threads with args (a variable for tests).
var herdrRun = func(args ...string) ([]byte, error) {
	return exec.Command("herdr-threads", args...).Output()
}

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
		{Name: CoordinatorSourceParam, Value: "given: <seat> | derived from handoff <message>: <seat> | none: <reason>",
			Source: "how the coordinator was found, once at launch", AtCreation: true, Derive: deriveCoordinatorSource},
		{Name: CoordinatorParam, Value: "<seat>",
			Source:     "the project coordinator a finished run hands its branch to; derived from the herdr-threads handoff that gave this session its task when not given",
			AtCreation: true, Derive: func(rc wf.RunContext) (string, error) { return seatOfSource(rc.Params[CoordinatorSourceParam]), nil }},
		{Name: HandoffParam, Value: "<command reading the message on stdin; {coordinator} is the seat>",
			Source:     "the command that delivers the hand-off; the herdr-threads send line when the coordinator came from herdr-threads",
			AtCreation: true, Derive: deriveHandoffCommand},
	}
}

// deriveCoordinatorSource records how the coordinator is found: given, derived
// from one herdr-threads handoff, or none with the reason.
func deriveCoordinatorSource(rc wf.RunContext) (string, error) {
	if seat := strings.TrimSpace(rc.Params[CoordinatorParam]); seat != "" {
		return "given: " + seat, nil
	}
	if !herdrPresent() {
		return "none: no coordinator given and no herdr-threads seat to derive one from", nil
	}
	seat, msg, why := herdrHandoffSeat()
	if seat == "" {
		return "none: " + why, nil
	}
	return fmt.Sprintf("derived from handoff %s: %s", msg, seat), nil
}

// seatOfSource is the seat a coordinatorSource names, "" for none.
func seatOfSource(src string) string {
	switch {
	case strings.HasPrefix(src, "given: "):
		return strings.TrimSpace(strings.TrimPrefix(src, "given: "))
	case strings.HasPrefix(src, "derived from handoff "):
		if _, seat, ok := strings.Cut(src, ": "); ok {
			return strings.TrimSpace(seat)
		}
	}
	return ""
}

// deriveHandoffCommand is the herdr-threads send line when the coordinator came
// from herdr-threads, or was given inside a herdr-threads seat; otherwise none.
func deriveHandoffCommand(rc wf.RunContext) (string, error) {
	if rc.Params[CoordinatorParam] == "" {
		return "", nil
	}
	if strings.HasPrefix(rc.Params[CoordinatorSourceParam], "derived from handoff ") || herdrPresent() {
		return herdrHandoffCommand, nil
	}
	return "", nil
}

type herdrEnvelope struct {
	Result struct {
		Data json.RawMessage `json:"data"`
	} `json:"result"`
}

// herdrJSON runs a herdr-threads --json call and decodes its result data.
func herdrJSON(out any, args ...string) error {
	raw, err := herdrRun(append([]string{"--json"}, args...)...)
	if err != nil {
		return err
	}
	var env herdrEnvelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return err
	}
	return json.Unmarshal(env.Result.Data, out)
}

// herdrHandoffSeat finds the seat whose handoff gave this seat its task: a
// thread created by another seat within handoffWindowMS of this seat's
// creation whose first ordinary message is that seat's. Exactly one such
// thread names the seat and the message; any other count names none and why.
func herdrHandoffSeat() (seat, msg, why string) {
	var self string
	if err := herdrJSON(&self, "seat", "resolve"); err != nil || self == "" {
		return "", "", "herdr-threads could not resolve this session's seat"
	}
	var inspect struct {
		Summary struct {
			CreatedAt int64 `json:"created_at"`
		} `json:"summary"`
	}
	if err := herdrJSON(&inspect, "seat", "inspect", self); err != nil || inspect.Summary.CreatedAt == 0 {
		return "", "", "herdr-threads could not inspect seat " + self
	}
	born := inspect.Summary.CreatedAt
	type thread struct {
		ID        string `json:"thread"`
		CreatedAt int64  `json:"created_at"`
	}
	var threads []thread
	args := []string{"thread", "list", "--seat", self, "--joined"}
	for page := 0; page < 50 && args != nil; page++ {
		var dir struct {
			Items    []thread `json:"items"`
			NextArgv []string `json:"next_argv"`
		}
		if err := herdrJSON(&dir, args...); err != nil {
			return "", "", "herdr-threads could not list this seat's threads"
		}
		threads = append(threads, dir.Items...)
		args = nil
		if n := dir.NextArgv; len(n) > 1 {
			args = []string{}
			for _, a := range n[1:] { // drop the program name and the --json herdrJSON adds
				if a != "--json" {
					args = append(args, a)
				}
			}
		}
	}
	type candidate struct{ seat, msg string }
	var found []candidate
	for _, t := range threads {
		if t.CreatedAt < born || t.CreatedAt > born+handoffWindowMS {
			continue
		}
		var hist struct {
			Items []struct {
				Message string `json:"message"`
				Author  string `json:"author"`
				Kind    string `json:"kind"`
				Preview string `json:"preview_data"`
			} `json:"items"`
		}
		if err := herdrJSON(&hist, "read", t.ID, "--after", "0"); err != nil {
			continue
		}
		creator := ""
		for _, it := range hist.Items {
			if it.Kind == "info" && creator == "" {
				var ev struct {
					Action string `json:"action"`
					Actor  string `json:"actor_seat"`
				}
				if json.Unmarshal([]byte(it.Preview), &ev) == nil && ev.Action == "create_thread" {
					creator = ev.Actor
				}
				continue
			}
			if it.Kind == "ordinary" {
				if creator != "" && creator != self && it.Author == creator {
					found = append(found, candidate{creator, it.Message})
				}
				break
			}
		}
	}
	switch len(found) {
	case 1:
		return found[0].seat, found[0].msg, ""
	case 0:
		return "", "", "no herdr-threads handoff gave this session its task"
	}
	var seats []string
	for _, f := range found {
		seats = append(seats, f.seat+" ("+f.msg+")")
	}
	return "", "", "more than one herdr-threads handoff could have given this session its task: " + strings.Join(seats, ", ")
}

// coordinatorLine records, at launch, run.md's coordinator line: the seat and
// how it was found, or none and why (the coordinatorSource param).
func coordinatorLine() wf.Effect {
	return shell.Effect(wf.KeyOf("run-field", "{slug}", "coordinator", "{coordinatorSource}"),
		shell.Run("bash", "-c", runFieldTextScript, "run-field", "coordinator", inRecords(RunMDPath)).WithStdin("{coordinatorSource}"))
}

// StatedCoordinator is the coordinator params of a run whose caller states the
// coordinator instead of `super run` deriving it (the offline evals): the
// seat, its handoff command, and the source a given coordinator records.
func StatedCoordinator(seat, handoff string) map[string]string {
	return map[string]string{CoordinatorParam: seat, HandoffParam: handoff, CoordinatorSourceParam: "given: " + seat}
}
