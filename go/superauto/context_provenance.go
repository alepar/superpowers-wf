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
	"Review",          // super-code task review (code.go)
	"FinalRev",        // super-code final review (code.go)
	"RoastScoutRun",   // super-roast scout lane (roast.go)
	"RoastSeatJudge",  // super-roast judge seat (roast.go)
	"CoverageReview",  // super-design coverage reviewer 1 (design.go)
	"CoverageReview2", // super-design coverage reviewer 2 (design.go)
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

// frictionLines reads a `wf status --json` document and renders each of its
// degraded records (loud-failures B4; escalated is the one kind yet) as one
// line of the report's Friction section, in journal order:
// "<unit>: <kind>: <cause> -> <action>". A document that cannot be read gives
// none; the review-contexts gate row already says the snapshot is unavailable.
func frictionLines(statusJSON string) []string {
	var st struct {
		Degraded []struct{ Unit, Kind, Cause, Action string }
	}
	if json.Unmarshal([]byte(statusJSON), &st) != nil {
		return nil
	}
	var out []string
	for _, d := range st.Degraded {
		out = append(out, fmt.Sprintf("%s: %s: %s -> %s", d.Unit, d.Kind, d.Cause, d.Action))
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

// statusSnapshotScript writes `wf status --json` of this run to {records}/status.json.
// Arguments: the super executable, the run id, the records directory. The
// records directory is <state dir>/runs/<run>/records, so the state dir is
// three levels up.
const statusSnapshotScript = `set -e
sd=$(cd "$3/../../.." && pwd)
t=$(mktemp "$3/status.json.XXXXXX")
trap 'rm -f "$t"' EXIT
"$1" wf status "$2" --state-dir "$sd" --json > "$t"
mv "$t" "$3/status.json"
trap - EXIT`
