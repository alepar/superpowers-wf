package superauto

import (
	"encoding/json"
	"fmt"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A forced step-back regenerates a level's decomposition (fix-loop-depth §3,
// vision Q1), which can drop children of the level. The step-back agent
// never closes one: it names them in designPlan.Drop, and the edge out of the
// round applies the plan in two keyed steps, so a retry replays the same
// plan and an interrupted application resumes it:
//
//  1. stepBackPlanEffect records the round's plan (the dropped ids and the
//     kept and new items) before any close;
//  2. one stepBackCloseEffect per dropped id closes it only while it is
//     unstarted: a child of the level, open, unclaimed, and with no
//     descendant that is anything but open and unclaimed (started, merged or
//     claimed work below it). Anything else is kept, and the close prints
//     why. The close is guarded by --if-status open, so a status change
//     between the read and the write is a keep too.

// stepBackPlan is the record stepBackPlanEffect writes.
type stepBackPlan struct {
	Level string   `json:"level"`
	Round int      `json:"round"`
	Drop  []string `json:"drop"`
	Items []string `json:"items"`
}

func stepBackPlanPath(level string, round string) string {
	return "promo-stepback-" + level + "-r" + round + ".json"
}

// stepBackCloseScript closes child $1 of level epic $2 only while it is
// unstarted; it prints `closed <id>` or `kept <id>: <why>`.
const stepBackCloseScript = `set -euo pipefail
id=$1 epic=$2
one() { jq -c 'if type == "array" then .[0] else . end'; }
keep() { printf 'kept %s: %s\n' "$id" "$1"; exit 0; }
row=$(bd show "$id" --json 2>/dev/null | one) || keep "not found"
[ "$(printf '%s' "$row" | jq -r '.parent // ""')" = "$epic" ] || keep "not a child of $epic"
st=$(printf '%s' "$row" | jq -r '.status // ""')
[ "$st" = open ] || keep "status $st"
# An assignee is null (unclaimed) or a string; any other value is no proof.
as=$(printf '%s' "$row" | jq -er 'if .assignee == null then "" elif (.assignee | type) == "string" then .assignee else error("assignee") end' 2>/dev/null) || keep "assignee unreadable"
[ -z "$as" ] || keep "claimed"
queue=$id n=0
while [ -n "$queue" ]; do
  set -- $queue; at=$1; shift; queue="$*"; n=$((n + 1)); [ "$n" -le 500 ] || keep "descendants unreadable"
  # The whole listing, read and parsed before any of it is used: a failed
  # read or parse at any level keeps the bead (its unread work may be
  # started, merged or claimed).
  raw=$(bd children "$at" --json) || keep "descendants of $at unreadable"
  # Exactly one JSON array, every element a child with a non-empty string id
  # and status, and an assignee that is null or a string (false, 0 or an
  # array is no proof of unclaimed); jq -s fails on any parse
  # error, and only a verified empty array means no children.
  rows=$(printf '%s' "$raw" | jq -sr 'if length == 1 and (.[0] | type) == "array" and all(.[0][]; type == "object" and (.id | type) == "string" and .id != "" and (.status | type) == "string" and .status != "" and (.assignee == null or (.assignee | type) == "string"))
    then .[0][] | [.id, .status, (.assignee // "")] | @tsv else error("not one array of children") end' 2>/dev/null) || keep "descendants of $at unparsable"
  while IFS=$'\t' read -r kid kst kas; do
    [ -n "$kid" ] || continue
    { [ "$kst" = open ] && [ -z "$kas" ]; } || keep "descendant $kid is $kst${kas:+, claimed}"
    queue="$queue $kid"
  done <<< "$rows"
done
rc=0
bd update "$id" --status closed --if-status open --if-assignee '' --append-notes "superseded by a step-back" >/dev/null || rc=$?
[ "$rc" != 13 ] || keep "status or claim changed at the close"
[ "$rc" = 0 ] || exit "$rc"
printf 'closed %s\n' "$id"`

// stepBackEffects is a step-back round's plan record, then its guarded
// closes, in that order.
func stepBackEffects(level, epic string, round int, o designPlan) []wf.Effect {
	plan := stepBackPlan{Level: level, Round: round, Drop: o.Drop, Items: []string{}}
	if plan.Drop == nil {
		plan.Drop = []string{}
	}
	for _, it := range o.Items {
		plan.Items = append(plan.Items, it.Title)
	}
	b, _ := json.Marshal(plan)
	r := fmt.Sprint(round)
	effs := []wf.Effect{coverageFileEffect(wf.KeyOf("stepback-plan", level, r), inRecords(stepBackPlanPath(level, r)), string(b))}
	for _, id := range o.Drop {
		effs = append(effs, stepBackCloseEffect(level, epic, r, id))
	}
	return effs
}

func stepBackCloseEffect(level, epic, round, id string) wf.Effect {
	return shell.Effect(wf.KeyOf("stepback-close", level, round, id), shell.Run("bash", "-c", stepBackCloseScript, "stepback-close", id, epic).InTemplate(wf.Template("{workdir}")))
}

// stepBackDeclared is the template candidates of a step-back round's plan
// and close (none for a repair round).
func stepBackDeclared(disposition, level, epic string) []wf.Effect {
	if disposition != ledgerSteppedBak {
		return nil
	}
	return []wf.Effect{coverageFileEffect(wf.KeyOf("stepback-plan", level, "{round}"), inRecords(stepBackPlanPath(level, "{round}")), "{plan}"),
		stepBackCloseEffect(level, epic, "{round}", "{id}")}
}
