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

const scopeCheckpointPath = "design-scope-checkpoint.json"
const designScopeHistoryPath = "design-scope-decisions.jsonl"

// Successors carry records but own a new budget. A run-specific file prevents
// inherited decisions and keyed append deduplication from changing that budget.
const scopeBudgetHistoryPath = "design-scope-{run}-decisions.jsonl"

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
	return scopeRecordEffectAt(designScopeHistoryPath, "scope-record", key, identity, value)
}

func scopeBudgetRecordEffect(key, identity string, value any) wf.Effect {
	marker := "scope-record"
	if identity == "scope-initial" {
		marker = "scope-initial-record"
	}
	return scopeRecordEffectAt(scopeBudgetHistoryPath, marker, key, identity, value)
}

func scopeRecordEffectAt(path, marker, key, identity string, value any) wf.Effect {
	b, _ := json.Marshal(struct {
		ID     string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		Record any    `json:"record"`
	}{identity, value})
	return shell.Effect(wf.KeyOf("design-scope", key), shell.Run("bash", "-c", scopeRecordScript, marker, inRecords(path), identity).WithStdin(base64.StdEncoding.EncodeToString(b)).In("{workdir}"))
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
