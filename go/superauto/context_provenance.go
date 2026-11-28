package superauto

import (
	"encoding/json"
	"fmt"
	"strings"
)

// reviewClassStates is the one list of review-class agent states: the task
// review, the final review, the roast scouts and judge seats, and the two
// coverage reviews. A review is worth its independence only when the reviewer
// did not inherit the coordinator's conversation, so these are the units whose
// journaled context mode (spw-4dv.2) the report checks. Each name is the leaf
// of the state's qualified Class in `wf status --json`; the state types are
// local to their builders, so TestReviewClassStatesAreServedStates keeps the
// names honest against the served definitions.
// Extend by: a new review-class agent state is one name here.
var reviewClassStates = []string{
	"Review",              // super-code task review (code.go)
	"FinalRev",            // super-code final review (code.go)
	"RoastScoutRun",       // super-roast scout lane (roast.go)
	"RoastScoutFixReview", // super-roast scoped regression lens with fixes to review (roast.go)
	"RoastSeatJudge",      // super-roast judge seat (roast.go)
	"CoverageReview",      // super-design coverage reviewer 1 (design.go)
	"CoverageReview2",     // super-design coverage reviewer 2 (design.go)
}

// statusFileName is the run record the snapshot Command writes: the engine's
// `wf status --json` under {records}.
const statusFileName = "status.json"

// contextFresh is the one confirmed mode; the engine's journaled modes are
// fresh, inherited, or unrecorded (empty).
const contextFresh = "fresh"

// ReviewContextGaps reads a `wf status --json` document and lists every
// review-class unit that has been claimed or settled with a context mode that
// is not fresh, as "<unit> (<mode>)" with the mode inherited or unrecorded, in
// status order. The empty list means every review-class unit was confirmed
// fresh. Units not yet claimed (pending, handed, waiting, withdrawn, future)
// are not listed: they have no mode to confirm. An error means the document is
// not a status document, so the caller cannot claim provenance either way.
//
// Owns: the review-class decision and the not-fresh rule over the document.
// Does not: read the journal (the client never does) or choose a unit's mode.
func ReviewContextGaps(statusJSON []byte) ([]string, error) {
	var st struct {
		Units []struct {
			Name    string
			State   string
			Class   string
			Context string
		}
	}
	if err := json.Unmarshal(statusJSON, &st); err != nil {
		return nil, fmt.Errorf("status document: %w", err)
	}
	if st.Units == nil && !strings.Contains(string(statusJSON), `"Run"`) {
		return nil, fmt.Errorf("status document: no Run field")
	}
	gaps := []string{}
	for _, u := range st.Units {
		if !reviewClassState(u.Class) || !claimedOrSettled(u.State) {
			continue
		}
		mode := u.Context
		if mode == "" {
			mode = "unrecorded"
		}
		if mode != contextFresh {
			gaps = append(gaps, fmt.Sprintf("%s (%s)", u.Name, mode))
		}
	}
	return gaps, nil
}

// reviewClassState reports whether the qualified class ends in a review-class
// state name.
func reviewClassState(class string) bool {
	leaf := class[strings.LastIndex(class, "/")+1:]
	for _, s := range reviewClassStates {
		if leaf == s {
			return true
		}
	}
	return false
}

// claimedOrSettled reports whether a unit state is one that carries a context
// mode: the engine records it on the claim, so a unit that was never claimed
// has none to confirm.
func claimedOrSettled(state string) bool {
	switch state {
	case "started", "running", "stalled", "done", "failed", "lost":
		return true
	}
	return false
}

// runSnapshot is what the report and the upstream-feedback packet read from a
// `wf status --json` document: the degraded records (the friction) and the
// run's metrics. Predecessors are the documents of the runs this one succeeds,
// newest first, which wf.StatusSnapshot adds so a successor's records carry
// its predecessors' friction and metrics; Unreadable marks one whose status
// could not be read.
type runSnapshot struct {
	PromptDelivery                         []struct{ Unit, Coverage string }
	Run, Outcome, Terminal, Cause, Started string
	Tokens                                 int
	Progress                               struct{ Done, Total int }
	Degraded                               []struct{ Unit, Kind, Cause, Action string }
	Unreadable                             bool
	Predecessors                           []runSnapshot
}

// parseRunSnapshot reads a status.json document; ok is false when it is not one.
func parseRunSnapshot(statusJSON string) (st runSnapshot, ok bool) {
	return st, json.Unmarshal([]byte(statusJSON), &st) == nil
}

// chain is the run's predecessors, oldest first, then the run itself.
func (s runSnapshot) chain() []runSnapshot {
	out := make([]runSnapshot, 0, len(s.Predecessors)+1)
	for i := len(s.Predecessors) - 1; i >= 0; i-- {
		out = append(out, s.Predecessors[i])
	}
	return append(out, s)
}

// frictionLines reads a `wf status --json` document and renders each of its
// degraded records (loud-failures B4: escalated, lost, recovery, join short,
// optional effect failed and the engine's other kinds) as one
// line of the report's Friction section, in journal order:
// "<unit>: <kind>: <cause> -> <action>". A successor's carried predecessors
// come first, oldest first, each line prefixed with that run's id, and a
// predecessor whose status was unreadable says so. A document that cannot be
// read gives none; the review-contexts gate row already says the snapshot is
// unavailable.
func frictionLines(statusJSON string) []string {
	st, ok := parseRunSnapshot(statusJSON)
	if !ok {
		return nil
	}
	var out []string
	for _, r := range st.chain() {
		prefix := ""
		if r.Run != st.Run {
			prefix = r.Run + ": "
		}
		if r.Unreadable {
			out = append(out, prefix+"status unreadable: its friction and metrics were not carried")
		}
		for _, d := range r.PromptDelivery {
			out = append(out, prefix+d.Unit+": "+d.Coverage)
		}
		for _, d := range r.Degraded {
			out = append(out, fmt.Sprintf("%s%s: %s: %s -> %s", prefix, d.Unit, d.Kind, d.Cause, d.Action))
		}
	}
	return out
}

// runMetricsLines renders one metrics line per run of the chain, oldest
// first: outcome, terminal and cause (running while the run has not ended),
// the agent units done of the total, the tokens spent and the start time.
func runMetricsLines(st runSnapshot) []string {
	var out []string
	for _, r := range st.chain() {
		if r.Unreadable {
			out = append(out, r.Run+": status unreadable")
			continue
		}
		outcome := "running"
		if r.Terminal != "" {
			outcome = r.Outcome + " at " + r.Terminal
			if r.Cause != "" {
				outcome += " (" + r.Cause + ")"
			}
		}
		tokens := "not recorded"
		if r.Tokens > 0 {
			tokens = fmt.Sprint(r.Tokens)
		}
		out = append(out, fmt.Sprintf("%s: %s; units %d/%d; tokens %s; started %s", r.Run, outcome, r.Progress.Done, r.Progress.Total, tokens, r.Started))
	}
	return out
}

// contextGapsText is the line the report shows under Gates: the gaps,
// "none" when every review-class unit was confirmed fresh, and an explicit
// unavailable note when the snapshot could not be read (never an empty list
// that would read as clean).
func contextGapsText(statusJSON string, readErr error) string {
	if readErr != nil || strings.TrimSpace(statusJSON) == "" {
		return "unavailable: wf status --json snapshot not readable; review context modes unverified"
	}
	gaps, err := ReviewContextGaps([]byte(statusJSON))
	if err != nil {
		return "unavailable: " + err.Error() + "; review context modes unverified"
	}
	if len(gaps) == 0 {
		return "none: every review-class unit was confirmed fresh"
	}
	return strings.Join(gaps, "; ")
}
