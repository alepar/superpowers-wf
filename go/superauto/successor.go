package superauto

import (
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
var resumeKeys = []topResume{resumeNone, resumeMany, resumeUnrecorded, resumeDesign, resumeRoastDesign, resumeCode, resumeFinish}

// successorEntry is where a successor of a superauto run enters, from the
// predecessor's run.md facts: the phase it reached, its epic and its
// codeBuckets.stalled value ("" when Code never wrote one).
//   - Before the epic exists (design, roast-design) the design reruns from the
//     start: a known limit, not worth the machinery of a mid-design entry.
//   - A phase past the design with no epic was never reached that way: stop
//     and ask (unrecorded).
//   - Code drained (stalled: false) and the run reached its report or later:
//     the report and the finish run again (resumeFinish).
//   - Otherwise the epic exists and Code had work left, or the fix loop could
//     have filed more: Code over the epic, with super-code semantics. bd ready
//     decides what runs, so finished tasks are skipped and the tasks whose
//     blockers a human closed come back in; an epic with nothing open drains
//     at once and the run continues from there.
func successorEntry(phase Phase, epic, stalled string) topResume {
	switch {
	case phase == PhaseDesign:
		return resumeDesign
	case phase == PhaseRoastDesign:
		return resumeRoastDesign
	case epic == "":
		return resumeUnrecorded
	case stalled == "false" && (phase == PhaseReport || phase == PhaseFinish || phase == PhaseDone):
		return resumeFinish
	}
	return resumeCode
}

// entryPhase names a successor entry for the `continuing as` line: design,
// code or finish; "" for the stops (the run stops and asks).
func entryPhase(k topResume) string {
	switch k {
	case resumeDesign, resumeRoastDesign:
		return string(PhaseDesign)
	case resumeCode:
		return string(PhaseCode)
	case resumeFinish:
		return string(PhaseFinish)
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
	phase, epic, stalled := runMDFacts(runMD)
	token, ok := parsePhase(phase)
	if !ok {
		return ""
	}
	return entryPhase(successorEntry(token, epic, stalled))
}

// runMDFacts reads what readRunField("phase"), readRunField("epic") and
// readCodeStalled print from run.md's text: the first `phase:` and `epic:`
// lines, and the stalled value inside the codeBuckets block.
func runMDFacts(text string) (phase, epic, stalled string) {
	var gotPhase, gotEpic, gotStalled, inBuckets bool
	for _, line := range strings.Split(text, "\n") {
		if inBuckets && line != "" && line[0] != ' ' && line[0] != '\t' {
			inBuckets = false
		}
		switch {
		case line == "codeBuckets:":
			inBuckets = true
		case inBuckets && !gotStalled && strings.HasPrefix(line, "  stalled:"):
			stalled, gotStalled = strings.TrimSpace(strings.TrimPrefix(line, "  stalled:")), true
		case !gotPhase && strings.HasPrefix(line, "phase: "):
			phase, gotPhase = fieldValue(line), true
		case !gotEpic && strings.HasPrefix(line, "epic: "):
			epic, gotEpic = fieldValue(line), true
		}
	}
	return phase, epic, stalled
}

// fieldValue is awk -F': ' '{print $2}' of a `field: value` line.
func fieldValue(line string) string {
	parts := strings.Split(line, ": ")
	if len(parts) < 2 {
		return ""
	}
	return strings.TrimSpace(parts[1])
}

// codeStalledReadScript prints the stalled value of run.md's codeBuckets block
// ($1), nothing when the block or the line is absent; it exits non-zero when
// the file cannot be read.
const codeStalledReadScript = `awk '/^codeBuckets:/ { inside = 1; next } inside && /^[^ \t]/ { inside = 0 } inside && /^  stalled:/ { sub(/^  stalled: ?/, ""); print; exit }' "$1"`

// readCodeStalled observes codeBuckets.stalled of run.md: false once a Code
// launch drained, true once one ended blocked or stalled.
func readCodeStalled() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", codeStalledReadScript, "code-stalled-read", inRecords(RunMDPath)))
}

// runPredecessorScript writes `predecessor: <id>` into run.md ($1) when this
// run ($2) is a successor: its id is the engine's chain form <base>.<n>, n >=
// 2, the predecessor is <base> (n = 2) or <base>.<n-1>, and that run's
// directory sits beside this one's (<stateDir>/runs/<id>, three levels above
// run.md). Anything else writes nothing, so an explicit --run-id that only
// looks like a chain member gets no line. Then runFieldScript replaces or
// appends the field. No brace pair appears that reads as a {placeholder}.
const runPredecessorScript = `p=$1; run=$2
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
		shell.Run("bash", "-c", runPredecessorScript, "run-predecessor", inRecords(RunMDPath), "{run}"))
}
