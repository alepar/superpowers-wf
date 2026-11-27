package superauto

import (
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The run brief (sw-a564): the person's request verbatim under the fixed
// ceiling in super-auto/run-brief.md, written once when super-auto starts
// Design and only when Options.RunBrief is on. No model writes it. The roles
// below read it through their prompt's RUN_BRIEF input, each with its own
// sentence; without a brief the input is empty.
const runBriefPath = "run-brief.md"

// runBriefScript writes the brief ($1) from the ceiling ($2) and the
// request on stdin.
const runBriefScript = `set -euo pipefail
mkdir -p -- "$(dirname -- "$1")"
{ cat -- "$2"; cat; printf '\n'; } > "$1.tmp"
mv -- "$1.tmp" "$1"`

func runBriefEffect() wf.Effect {
	return shell.Effect(wf.KeyOf("run-brief", "{slug}"), shell.Run("bash", "-c", runBriefScript, "run-brief",
		inRecords(runBriefPath), "{assets}/super-auto/run-brief.md").WithStdin("{goal}"))
}

// runBriefRole is a role's one sentence pointing at the brief.
type runBriefRole string

const (
	briefImplementer runBriefRole = "Build only what this task needs to serve the goal in the brief below. If the task seems to need more than the goal does, say so in your result instead of building it."
	briefReviewer    runBriefRole = "Judge the work against the goal in the brief below: raise what the person who asked for this would care about, and flag work that goes beyond the goal."
	briefFixer       runBriefRole = "Fix within the goal in the brief below: make the smallest change that resolves the finding. If a fix would need more than the goal does, say so instead."
	briefScout       runBriefRole = "Look for what the person who asked for this would care about, measured against the goal in the brief below. Work beyond the goal is itself worth a finding; it is never a reason to ask for more."
	briefJudge       runBriefRole = "Confirm a finding only if the person who asked for this would care about it, measured against the goal in the brief below."
)

func runBriefRead() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", receiptReadScript, "run-brief", inRecords(runBriefPath)))
}

// runBriefInput is a role's RUN_BRIEF prompt input: its sentence and the
// brief, or empty when the run has no brief.
func runBriefInput(role runBriefRole) wf.Input {
	return wf.ObservedAs("RUN_BRIEF", runBriefRead(), role.render)
}

func (role runBriefRole) render(r shell.Result) (string, error) {
	if r.Exit != 0 || strings.TrimSpace(r.Stdout) == "" {
		return "", nil
	}
	return string(role) + "\n\n" + strings.TrimSpace(r.Stdout), nil
}
