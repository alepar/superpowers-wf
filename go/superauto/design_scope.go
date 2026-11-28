package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"slices"
	"strconv"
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
	return shell.Effect(wf.KeyOf("design-scope", key), shell.RunWith("bash", "-c", scopeRecordScript, marker, effectRecordPath(path), identity).WithStdin(base64.StdEncoding.EncodeToString(b)).InTemplate(wf.Template("{workdir}")))
}

// Guard every demotion against the current tracker, including restart after a
// partially completed effect. A pending epic is turned back into a task when
// it has no open child: a closed child is history and does not keep it an
// epic, as in the scope facts. Epics with an open child retain their pending
// marker, so they stay first in the cursor's order and the cursor never
// selects a marked task behind one. Only an epic whose parent chain reaches
// the root $1 is touched: a labelled epic outside it may be another tree's.
// $2 names the marked tasks CursorRepair would correct under a freeze
// (frozenMarkerRemovals, space separated): each loses its marker here, if it
// is still an open marked task. The script judges no size itself, and what
// it did is read back afterwards (freezeOutcome), not taken from its exit.
const freezePromotionsScript = `set -euo pipefail
tree=$(bd list --label "sp:$1" --all --json --limit 0)
while IFS= read -r id; do
 children=$(bd children "$id" --json)
 if printf '%s' "$children" | jq -e 'type == "array" and ([.[] | select(.status != "closed")] | length == 0)' >/dev/null; then
  bd update "$id" -t task --remove-label sp:needs-design --add-label sp:frozen-promotion
 fi
done < <(printf '%s' "$tree" | jq -r --arg root "$1" '
  (map({key: .id, value: .}) | from_entries) as $by
  | def up: (.parent // ((.dependencies // []) | map(select(.type == "parent-child") | .depends_on_id) | first)) // "";
    def under($n): up as $p
      | if $p == $root then true elif $p == "" or $n > 64 or $by[$p] == null then false else ($by[$p] | under($n + 1)) end;
  .[] | select(.id != $root and .issue_type == "epic" and .status != "closed" and ((.labels // []) | index("sp:needs-design")) != null and under(0)) | .id')
for id in ${2:-}; do
 if printf '%s' "$tree" | jq -e --arg id "$id" 'any(.[]; .id == $id and .issue_type == "task" and .status != "closed" and ((.labels // []) | index("sp:needs-design")) != null)' >/dev/null; then
  bd update "$id" --remove-label sp:needs-design
 fi
done`

// scopeFreezeOut is what a freeze did, read back from the tree after its
// script ran (freezeOutcome). Pass numbers the freeze.
type scopeFreezeOut struct {
	Pass int `json:"pass"`
	// Converted lists the open tasks carrying sp:frozen-promotion: pending
	// epics a freeze of this run turned back into tasks.
	Converted []string `json:"converted"`
	// Failed lists what the freeze should have converted and did not: open
	// epics under the root still marked sp:needs-design with no open child.
	// The code phase builds no epic, so their work is not scheduled.
	Failed []string `json:"failed"`
}

const labelFrozenPromotion = "sp:frozen-promotion"

// freezeReadScript prints what the freeze's read-back judges: {tree, children}.
// tree is every bead labelled sp:$1; children maps each open epic still
// marked sp:needs-design to the ids of its open children, asked of
// `bd children` exactly as freezePromotionsScript asks, so a child without
// the root's label counts here as it does there.
const freezeReadScript = `set -euo pipefail
tree=$(bd list --label "sp:$1" --all --json --limit 0)
kids=$(while IFS= read -r id; do
 bd children "$id" --json | jq -c --arg id "$id" '{($id): [.[] | select(.status != "closed") | .id]}' || exit 1
done < <(printf '%s' "$tree" | jq -r '.[] | select(.issue_type == "epic" and .status != "closed" and ((.labels // []) | index("sp:needs-design")) != null) | .id'))
printf '%s' "$tree" | jq -c --slurpfile kids <(printf '%s\n' "$kids") '{tree: ., children: ($kids | add // {})}'`

// freezeOutcome reads what the freeze left, from freezeReadScript's output
// under epic: the beads it converted and the pending epics it should have
// converted and did not. An open child keeps an epic an epic, whatever its
// labels; a closed one does not. A bead whose parent chain does not reach
// the root is not this run's and is not judged. Only the fields the outcome
// needs are decoded (id, type, status, labels, parent), so a bead with
// malformed metadata is still seen. A read that does not decode, a row that
// cannot be read, and a pending epic whose children were not read are
// errors: an unreadable read-back is never a clean outcome.
func freezeOutcome(epic, raw string) (scopeFreezeOut, error) {
	o := scopeFreezeOut{Converted: []string{}, Failed: []string{}}
	var read struct {
		Tree     []json.RawMessage   `json:"tree"`
		Children map[string][]string `json:"children"`
	}
	if err := json.Unmarshal([]byte(raw), &read); err != nil {
		return o, fmt.Errorf("scope freeze read-back: %w", err)
	}
	if read.Tree == nil {
		return o, fmt.Errorf("scope freeze read-back: no tree in the read")
	}
	tree := gateTree{Root: epic}
	for i, row := range read.Tree {
		var b struct {
			ID           string      `json:"id"`
			Status       string      `json:"status"`
			IssueType    string      `json:"issue_type"`
			Parent       string      `json:"parent"`
			Labels       []string    `json:"labels"`
			Dependencies []bdDumpDep `json:"dependencies"`
		}
		if err := json.Unmarshal(row, &b); err != nil || b.ID == "" {
			return o, fmt.Errorf("scope freeze read-back: bead %d of the tree cannot be read (%v)", i+1, err)
		}
		for _, dep := range b.Dependencies {
			if b.Parent == "" && dep.Type == "parent-child" {
				b.Parent = dep.DependsOn
			}
		}
		tree.Beads = append(tree.Beads, gateBead{ID: b.ID, Status: b.Status, Type: b.IssueType, Parent: b.Parent, Labels: b.Labels})
	}
	for _, b := range tree.Beads {
		if !b.open() || b.ID == tree.Root || !reachesRoot(tree, b) {
			continue
		}
		switch {
		case !b.epic() && containsLabel(b.Labels, labelFrozenPromotion):
			o.Converted = append(o.Converted, b.ID)
		case b.epic() && containsLabel(b.Labels, "sp:needs-design"):
			kids, ok := read.Children[b.ID]
			if !ok {
				return o, fmt.Errorf("scope freeze read-back: the children of pending epic %s were not read", b.ID)
			}
			if len(kids) == 0 {
				o.Failed = append(o.Failed, b.ID)
			}
		}
	}
	slices.Sort(o.Converted)
	slices.Sort(o.Failed)
	return o, nil
}

// frozenMarkerRemovals is the ids of the marked tasks in rawTree (the scope
// tree as admission read it, under epic) whose cursor correction under a
// freeze is to drop the marker: the rule CursorRepair applies
// (correctCursorTask, frozenCursorCorrection), so a task whose size is
// missing, malformed or incomplete, or whose ancestry is unusable, keeps its
// marker. A tree that does not decode names none.
func frozenMarkerRemovals(epic, rawTree string) []string {
	root, _ := json.Marshal(epic)
	tree, err := parseGateDumpKeepingSizeErrors([]byte(`{"root":` + string(root) + `,"tree":` + rawTree + `}`))
	if err != nil {
		return nil
	}
	var ids []string
	for _, b := range tree.Beads {
		if !b.open() || b.epic() || !containsLabel(b.Labels, "sp:needs-design") {
			continue
		}
		// The leaf limits only choose between removing the marker and
		// promoting, and a freeze never promotes.
		if o := frozenCursorCorrection(correctCursorTask(tree, b.ID, leafSizeLimits{}), true); !o.Hold && !o.Promote {
			ids = append(ids, b.ID)
		}
	}
	return ids
}

type coverageScopeKind string

const (
	coverageRequestOrphan coverageScopeKind = "ORPHAN"
	coverageRequestGap    coverageScopeKind = "GAP"
)

type coverageScopeRequest struct {
	Kind coverageScopeKind `json:"kind" maxlen:"1000"`
	// Subject is the orphaned task ID or the baseline GAP row ID (Bn).
	Subject  string `json:"subject" maxlen:"1000"`
	Evidence string `json:"evidence" maxlen:"2500"`
	Proposal string `json:"proposal" maxlen:"2900"`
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

// coverageScopeDecision is CoverageDisposition's decision, read by the
// workflow: Decision is the valid answer recorded for the request, or empty.
type coverageScopeDecision struct {
	Identity string `json:"scopeIdentity" pattern:"^[A-Za-z0-9][A-Za-z0-9._:/-]*$"`
	Kind     string `json:"kind"`
	Decision string `json:"scopeDecision"`
}

// scopeDecisionReadScript is CoverageDisposition's decision read, which the
// workflow runs when the prompt is issued: $2, the request identity, on the
// first line, then the decision history $1 (nothing when it does not exist).
const scopeDecisionReadScript = `printf '%s\n' "$2"; if [ -e "$1" ]; then cat "$1"; fi`

// renderScopeDecision renders scopeDecisionReadScript's output as the
// {{SCOPE_DECISION}} the disposition prompt reads: the identity, the request's
// kind (the identity's second segment, "r<round>/<KIND>/<subject>") and the
// decision scopeDecisionFor selects from the history.
func renderScopeDecision(r shell.Result) (string, error) {
	if r.Exit != 0 {
		return "", fmt.Errorf("scope decisions unreadable (exit %d): %s", r.Exit, r.Stderr)
	}
	identity, history, _ := strings.Cut(r.Stdout, "\n")
	parts := strings.SplitN(identity, "/", 3)
	if len(parts) != 3 || parts[1] == "" {
		return "", fmt.Errorf("scope decision read: %q is not a request identity", identity)
	}
	b, err := json.Marshal(coverageScopeDecision{Identity: identity, Kind: parts[1], Decision: scopeDecisionFor(history, identity, parts[1])})
	return string(b), err
}

// scopeDecisionJQ is the read CoverageDisposition's agent used to run, kept
// as the specification scopeDecisionFor implements: over the slurped history,
// the record.scopeDecision of the last value whose id is $id, printed only
// when it is an answer for $kind.
const scopeDecisionJQ = `map(select(.id == $id)) | last | ((.record.scopeDecision? // "") | strings) as $d | if ($kind == "GAP" and ($d == "park" or $d == "stop")) or ($kind == "ORPHAN" and ($d == "apply" or $d == "retain")) then $d else "" end`

// scopeDecisionFor is `jq -rs --arg id IDENTITY --arg kind KIND
// scopeDecisionJQ` over history, exactly: history is a stream of JSON values
// (not necessarily one per line); a syntax error, or any value that is
// neither an object nor null (jq cannot index it with .id), prints nothing.
// Keys match case-sensitively and types compare as jq does: only a string id
// equal to identity selects, and only a string scopeDecision inside an object
// record is an answer. Anything else is "".
func scopeDecisionFor(history, identity, kind string) string {
	if unpairedHighSurrogate(history) {
		return "" // jq rejects the whole history; Go would decode it as U+FFFD
	}
	dec := json.NewDecoder(strings.NewReader(history))
	dec.UseNumber()
	var last map[string]any
	for {
		var v any
		if err := dec.Decode(&v); err == io.EOF {
			break
		} else if err != nil {
			return ""
		}
		switch o := v.(type) {
		case nil:
		case map[string]any:
			if id, ok := o["id"].(string); ok && id == identity {
				last = o
			}
		default:
			return ""
		}
	}
	record, ok := last["record"].(map[string]any)
	if !ok {
		return ""
	}
	d, _ := record["scopeDecision"].(string)
	switch {
	case kind == "GAP" && (d == string(scopePark) || d == string(scopeStop)),
		kind == "ORPHAN" && (d == string(scopeApply) || d == string(scopeRetain)):
		return d
	}
	return ""
}

// unpairedHighSurrogate reports whether a JSON string anywhere in s holds a
// \uD800-\uDBFF escape not immediately followed by a \uDC00-\uDFFF escape.
// jq (1.8) refuses such input outright, while encoding/json replaces it with
// U+FFFD. A lone low surrogate, and raw invalid UTF-8, jq accepts, as Go does.
func unpairedHighSurrogate(s string) bool {
	hex4 := func(i int) (uint64, bool) {
		if i+6 > len(s) || s[i] != '\\' || s[i+1] != 'u' {
			return 0, false
		}
		v, err := strconv.ParseUint(s[i+2:i+6], 16, 16)
		return v, err == nil
	}
	inString := false
	for i := 0; i < len(s); i++ {
		switch c := s[i]; {
		case !inString:
			inString = c == '"'
		case c == '"':
			inString = false
		case c == '\\':
			v, ok := hex4(i)
			if !ok {
				i++ // a one-character escape
				continue
			}
			if v >= 0xD800 && v <= 0xDBFF {
				if low, ok := hex4(i + 6); !ok || low < 0xDC00 || low > 0xDFFF {
					return true
				}
				i += 6
			}
			i += 5
		}
	}
	return false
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

// Use the same pattern as the engine's CoverageScope output validation.
var coverageScopeIdentityRE = func() *regexp.Regexp {
	field, _ := reflect.TypeFor[coverageScopeSelection]().FieldByName("Identity")
	pattern := field.Tag.Get("pattern")
	if pattern == "" {
		panic("coverageScopeSelection.Identity requires a pattern")
	}
	return regexp.MustCompile(pattern)
}()

func coverageScopeIdentity(round int, r coverageScopeRequest) string {
	return fmt.Sprintf("r%d/%s/%s", round, r.Kind, r.Subject)
}

func coverageScopeRequestsCheck(coverageRound wf.Counter) wf.Check[coverageApplied] {
	return wf.Checkf("coverage-scope-requests", func(o coverageApplied, c wf.Ctx) error {
		for i, r := range o.Requests {
			validIdentity := coverageScopeIdentityRE.MatchString(coverageScopeIdentity(c.Count(coverageRound)+1, r))
			switch r.Kind {
			case coverageRequestOrphan:
				if !validIdentity || !coverageScopeIdentityRE.MatchString(r.Subject) || strings.Contains(r.Subject, "/") {
					return fmt.Errorf("requests[%d].subject %q: use the orphaned task ID alone, without the finding slot or prose", i, r.Subject)
				}
			case coverageRequestGap:
				if !validIdentity || !baselineRowIDRE.MatchString(r.Subject) {
					return fmt.Errorf("requests[%d].subject %q: use the baseline row ID alone (for example B1)", i, r.Subject)
				}
			default:
				return fmt.Errorf("requests[%d].kind: use ORPHAN or GAP", i)
			}
			if strings.TrimSpace(r.Evidence) == "" {
				return fmt.Errorf("requests[%d].evidence: supply the verified evidence", i)
			}
			if strings.TrimSpace(r.Proposal) == "" {
				return fmt.Errorf("requests[%d].proposal: supply the proposed fix or explain why no safe task exists", i)
			}
		}
		return nil
	}).Accepts(coverageApplied{Requests: []coverageScopeRequest{
		{Kind: "ORPHAN", Subject: "spw-example.1", Evidence: "no goal", Proposal: "delete"},
		{Kind: "GAP", Subject: "B1", Evidence: "row is unmet", Proposal: "no safe task"},
	}}).Refuses(coverageApplied{Requests: []coverageScopeRequest{
		{Kind: "ORPHAN", Subject: "R30 / spw-example.1 - no goal", Evidence: "no goal", Proposal: "delete"},
	}}, `requests[0].subject "R30 / spw-example.1 - no goal": use the orphaned task ID alone, without the finding slot or prose`)
}

func selectCoverageScope(requests []coverageScopeRequest, round, index int) (coverageScopeSelection, error) {
	seen := map[string]bool{}
	unique := []coverageScopeRequest{}
	for _, r := range requests {
		if (r.Kind != coverageRequestOrphan && r.Kind != coverageRequestGap) || r.Subject == "" || (r.Kind == coverageRequestGap && strings.Contains(r.Subject, " / ")) || r.Evidence == "" || r.Proposal == "" {
			return coverageScopeSelection{}, fmt.Errorf("invalid verified coverage scope request: %+v", r)
		}
		id := string(r.Kind) + "/" + r.Subject
		if !seen[id] {
			unique = append(unique, r)
			seen[id] = true
		}
	}
	if index >= len(unique) {
		return coverageScopeSelection{Done: true, Round: round}, nil
	}
	r := unique[index]
	return coverageScopeSelection{Round: round, Identity: coverageScopeIdentity(round, r), Request: r}, nil
}
