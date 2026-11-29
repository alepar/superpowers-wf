package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A run that ended is never reopened: `super run` with the same run key
// starts a successor run (the engine names it <id>.2, <id>.3, ...) and carries
// the predecessor's records, run.md among them, into it. The successor's
// inputs are the predecessor's run.md facts; where it enters is the last
// completed phase boundary those facts show (section C1 of the
// escalation-and-recovery plan).

// resumeKeys is ResumeDiscovery's closed outcome set.
var resumeKeys = []topResume{resumeNone, resumeMany, resumeUnrecorded, resumeDesign, resumeRoastDesign, resumeCode}

// successorEntry is where a successor of a superauto run enters, from the
// predecessor's run.md facts: the phase it reached and its epic.
//   - Before the epic exists (design, roast-design) the design reruns from the
//     start: a known limit, not worth the machinery of a mid-design entry.
//   - A phase past the design with no epic was never reached that way: stop
//     and ask (unrecorded).
//   - Otherwise the epic exists: Code over the epic, with super-code
//     semantics. bd ready decides what runs, so finished tasks are skipped and
//     the tasks whose blockers a human closed come back in; an epic with
//     nothing open (a predecessor that drained and reached its report or
//     finish) drains at once, and its final review is this run's own, at this
//     run's tip: a review lives in its run's journal, never in the records a
//     successor carries, so a report entry would have none.
func successorEntry(phase Phase, epic string) topResume {
	switch {
	case phase == PhaseDesign:
		return resumeDesign
	case phase == PhaseRoastDesign:
		return resumeRoastDesign
	case epic == "":
		return resumeUnrecorded
	}
	return resumeCode
}

// entryPhase names a successor entry for the `continuing as` line: design,
// code or report (the finish entry's first state is the report sweep); ""
// for the stops (the run stops and asks).
func entryPhase(k topResume) string {
	switch k {
	case resumeDesign, resumeRoastDesign:
		return string(PhaseDesign)
	case resumeCode:
		return string(PhaseCode)
	}
	return ""
}

// SuccessorPhase is the phase a successor run of entry enters at, read from
// its run.md (the predecessor's, carried into the successor's records): for
// superauto the successorEntry of its facts, for supercode always code, for
// superdesign always design. "" when it cannot be told (no run.md, a stop, or
// an entry without phases).
func SuccessorPhase(entry, runMD string) string {
	switch entry {
	case EntrySuperCode:
		return string(PhaseCode)
	case EntrySuperDesign:
		return string(PhaseDesign)
	case EntrySuperAuto:
	default:
		return ""
	}
	phase, epic := runMDFacts(runMD)
	return successorPhaseOf(phase, epic)
}

// SuccessorPhaseIn is SuccessorPhase over the run state in records: the run
// record when format.json marks it (sw-y7pu 6c), else run.md's text. A marker
// without its record tells nothing ("").
func SuccessorPhaseIn(entry, records string) string {
	if entry != EntrySuperAuto {
		return SuccessorPhase(entry, "")
	}
	var format struct {
		Run int `json:"run"`
	}
	if raw, err := os.ReadFile(filepath.Join(records, FormatPath)); err == nil && json.Unmarshal(raw, &format) == nil && format.Run == 1 {
		raw, err := os.ReadFile(filepath.Join(records, runRecordSidecar))
		var r runRecord
		// Phase and epic are the same in versions 1 and 2.
		if err != nil || json.Unmarshal(raw, &r) != nil || (r.V != 1 && r.V != runRecordVersion) {
			return ""
		}
		var phase struct {
			Token   string `json:"token"`
			Skipped bool   `json:"skipped"`
		}
		for _, f := range r.Fields {
			if f.Name == "phase" {
				_ = json.Unmarshal(f.Value, &phase)
			}
		}
		epic, _ := r.field("epic")
		return successorPhaseOf(phase.Token, epic)
	}
	raw, err := os.ReadFile(filepath.Join(records, RunMDPath))
	if err != nil {
		return ""
	}
	return SuccessorPhase(entry, string(raw))
}

// successorPhaseOf is the successor's entry phase for a run at phase with
// epic.
func successorPhaseOf(phase, epic string) string {
	token, ok := parsePhase(phase)
	if !ok {
		return ""
	}
	return entryPhase(successorEntry(token, epic))
}

// runMDFacts is the legacy reader's phase and epic of a run.md written
// without the run record: the first `phase:` and `epic:` lines' whole values
// (legacyField), trimmed, as readRunField reads them.
func runMDFacts(text string) (phase, epic string) {
	phase, _ = legacyField(text, "phase")
	epic, _ = legacyField(text, "epic")
	return strings.TrimSpace(phase), strings.TrimSpace(epic)
}

// runPredecessorScript writes `predecessor: <id>` into run.md ($1) when this
// run ($2) is a successor: its id is the engine's chain form <base>.<n>, n >=
// 2, the predecessor is <base> (n = 2) or <base>.<n-1>, and that run's
// directory sits beside this one's (<stateDir>/runs/<id>, three levels above
// run.md). Anything else writes nothing, so an explicit --run-id that only
// looks like a chain member gets no line. Then runFieldScript replaces or
// appends the field. No brace pair appears that reads as a {placeholder}.
const runPredecessorScript = runRecordArg + `p=$1; run=$2
n=$(printf %s "$run" | sed -n 's/^.*\.\([0-9][0-9]*\)$/\1/p')
[ -n "$n" ] && [ "$n" -ge 2 ] || exit 0
b=$(printf %s "$run" | sed 's/\.[0-9][0-9]*$//')
if [ "$n" -eq 2 ]; then pred=$b; else pred=$b.$((n - 1)); fi
runs=$(dirname "$(dirname "$(dirname "$p")")")
[ -d "$runs/$pred" ] || exit 0
set -- predecessor "$pred" "$p"
` + runFieldScript

// setPredecessor is the keyed run.md write of the predecessor line, on the
// edges a successor takes into its entry (ResumeDiscovery's resume edges, the
// entry prelude's run.md edge).
func setPredecessor() wf.Effect {
	return shell.Effect(wf.KeyOf("run-field", "{slug}", "predecessor", "{run}"),
		shell.RunWith("bash", "-c", runPredecessorScript, "run-predecessor", effectRecordPath(RunMDPath), "{run}", runRecordScript))
}

// carriedRoundsScript prints the highest roast round of mode $3 (pr for the
// code roast, design for the design roast) whose report the records
// directory $1 already holds for slug $2 ($2-roast-$3-<N>.md, a
// predecessor's) and that report's path, or nothing. No braces: the engine
// reads them as placeholders.
const carriedRoundsScript = `n=$(ls -1 "$1" 2>/dev/null | sed -n "s/^$2-roast-$3-\([0-9][0-9]*\)\.md$/\1/p" | sort -n | tail -1)
[ -z "$n" ] || printf '%s %s/%s-roast-%s-%s.md\n' "$n" "$1" "$2" "$3" "$n"`

// parseCarriedRounds reads carriedRoundsScript's output: the round and the
// carried report's path.
func parseCarriedRounds(out string) (int, string) {
	n, path, _ := strings.Cut(strings.TrimSpace(out), " ")
	round, err := strconv.Atoi(n)
	if err != nil {
		return 0, ""
	}
	return round, path
}
