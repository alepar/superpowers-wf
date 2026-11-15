package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type tripwireAnswer string

const (
	tripwireContinue tripwireAnswer = "continue"
	tripwireStop     tripwireAnswer = "stop"
)

type tripwireCheckpoint struct {
	Checkpoint     int                  `json:"checkpoint"`
	DepthThreshold int                  `json:"depthThreshold"`
	CountThreshold int                  `json:"countThreshold"`
	Selection      localDesignSelection `json:"selection"`
	Tree           []bd.Issue           `json:"tree"`
	RawTree        string               `json:"rawTree"`
}

func tripwireThresholds(continues int) (int, int) {
	depth, count := 3, 10
	for i := 0; i < continues; i++ {
		depth *= 2
		count *= 2
	}
	return depth, count
}

const tripwireQuestion = `The design scope checkpoint fired. Read the presented checkpoint and tree: unmarked epics are designed; sp:needs-design marks unexplored/wants-promotion. Continue doubles the next thresholds; stop freezes remaining empty-child promotions. To prune, make the human-selected graph edits before answering continue: inspect bd children <id> --json, and only if empty run bd update <id> -t task --remove-label sp:needs-design --add-label sp:demoted-by-session, recording the reason in its full description. Use bd delete <id> only for a branch the human selected for deletion, after inspecting its children/dependents. No agent may choose a prune on the human's behalf. The cursor and tree are read again after continue.`

const tripwireCheckpointPath = "design-scope-checkpoint.json"
const designScopeHistoryPath = "design-scope-decisions.jsonl"

// A replaceable presented checkpoint plus append-only keyed history. The engine
// journals the same snapshot and keyed effects, so replay cannot grant a new fire.
const scopePresentScript = `set -e
mkdir -p "$(dirname "$1")"
t=$(mktemp "$1.XXXXXX")
trap 'rm -f "$t"' EXIT
node -e 'process.stdout.write(Buffer.from(require("node:fs").readFileSync(0, "utf8"), "base64"))' > "$t"
mv -f "$t" "$1"`

const scopeRecordScript = `set -e
mkdir -p "$(dirname "$1")"
found=false
if [ -e "$1" ]; then found=$(jq -s --arg id "$2" 'any(.[]; .id == $id)' "$1"); fi
if [ "$found" = false ]; then
 t=$(mktemp "$1.XXXXXX")
 trap 'rm -f "$t"' EXIT
 if [ -e "$1" ]; then cat "$1" > "$t"; fi
 node -e 'process.stdout.write(Buffer.from(require("node:fs").readFileSync(0, "utf8"), "base64"))' >> "$t"
 printf '\n' >> "$t"
 mv -f "$t" "$1"
fi`

func scopeRecordEffect(key, identity string, value any) wf.Effect {
	b, _ := json.Marshal(struct {
		ID     string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		Record any    `json:"record"`
	}{identity, value})
	return shell.Effect(wf.KeyOf("design-scope", key), shell.Run("bash", "-c", scopeRecordScript, "scope-record", inRecords(designScopeHistoryPath), identity).WithStdin(base64.StdEncoding.EncodeToString(b)).In("{workdir}"))
}

// Guard every demotion against the current tracker, including restart after a
// partially completed effect. Nonempty epics retain their pending marker.
const freezePromotionsScript = `set -euo pipefail
tree=$(bd list --label "sp:$1" --all --json --limit 0)
while IFS= read -r id; do
 children=$(bd children "$id" --json)
 if printf '%s' "$children" | jq -e 'type == "array" and length == 0' >/dev/null; then
  bd update "$id" -t task --remove-label sp:needs-design --add-label sp:frozen-promotion
 fi
done < <(printf '%s' "$tree" | jq -r '.[] | select(.issue_type == "epic" and .status != "closed" and ((.labels // []) | index("sp:needs-design")) != null) | .id')`

type coverageScopeRequest struct {
	Kind string `json:"kind"`
	// Subject is one bare id: for a baseline-row GAP (any GAP whose finding has
	// baselineRow set) the row id Bn, never the composite finding slot.
	Subject  string `json:"subject"`
	Evidence string `json:"evidence"`
	Proposal string `json:"proposal"`
}
type coverageScopeSelection struct {
	Done          bool                 `json:"done"`
	Round         int                  `json:"scopeRound"`
	Identity      string               `json:"scopeIdentity" pattern:"^[A-Za-z0-9][A-Za-z0-9._:/-]*$"`
	Request       coverageScopeRequest `json:"scopeRequest"`
	InputSnapshot string               `json:"scopeInputSnapshot"`
}
type coverageScopeDisposition struct {
	coverageScopeSelection
	Decision     string `json:"scopeDecision"`
	HumanChanged bool   `json:"humanChanged"`
}

func coverageInputSnapshot(tree []bd.Issue, rawTree, spec string) string {
	byID := map[string]bd.Issue{}
	for _, i := range tree {
		byID[i.ID] = i
	}
	b, _ := json.Marshal(struct {
		Tree    map[string]bd.Issue
		RawTree string
		Spec    string
	}{byID, rawTree, spec})
	return string(b)
}

type coverageScopeAnswer string

const (
	scopeApply  coverageScopeAnswer = "apply"
	scopeRetain coverageScopeAnswer = "retain"
	scopePark   coverageScopeAnswer = "park"
	scopeStop   coverageScopeAnswer = "stop"
)

func selectCoverageScope(requests []coverageScopeRequest, round, index int) (coverageScopeSelection, error) {
	seen := map[string]bool{}
	unique := []coverageScopeRequest{}
	for _, r := range requests {
		if (r.Kind != "ORPHAN" && r.Kind != "GAP") || r.Subject == "" || (r.Kind == "GAP" && strings.Contains(r.Subject, " / ")) || r.Evidence == "" || r.Proposal == "" {
			return coverageScopeSelection{}, fmt.Errorf("invalid verified coverage scope request: %+v", r)
		}
		id := r.Kind + "/" + r.Subject
		if !seen[id] {
			unique = append(unique, r)
			seen[id] = true
		}
	}
	if index >= len(unique) {
		return coverageScopeSelection{Done: true, Round: round}, nil
	}
	r := unique[index]
	return coverageScopeSelection{Round: round, Identity: fmt.Sprintf("r%d/%s/%s", round, r.Kind, r.Subject), Request: r}, nil
}
