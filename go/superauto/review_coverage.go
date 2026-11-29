package superauto

import (
	"cmp"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const reviewCoverageDir = "review-coverage"
const taskCoverageInput = "TASK_COVERAGE_DISPOSITIONS"

// The epic label finds candidates, including closed tasks. The live parent
// chain proves membership even through intermediate beads without that label.
const taskCoverageTreeScript = `set -euo pipefail
` + beadInTreeSH + `
rows=$(bd list --label "sp:$1" --all --limit 0 --json | jq -c '
  .[] | select((.description // "") | split("\n") | any(startswith("coverage-decision:")))
  | {id, description, labels, type: .issue_type}')
while IFS= read -r row; do
  [ -n "$row" ] || continue
  id=$(jq -er .id <<< "$row")
  if in_tree "$id" "$1"; then
    printf '%s\n' "$row"
  elif [ "$?" != 1 ]; then
    echo "could not verify the parent chain for task $id" >&2
    exit 2
  fi
done <<< "$rows" | jq -sc .
`

func taskCoverageRead(epic string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", taskCoverageTreeScript, "task-coverage-tree", epic).In("{integrationWorktree}"))
}

// Task notes project into the same coverage rows as amend and triage. The
// tracker's ID supplies provenance, even after the task has closed.
func taskCoverageJSON(tasks []bd.Issue) (string, error) {
	rows := []coverageDisposition{}
	var problems []error
	for _, task := range tasks {
		if task.Type == "epic" || task.Type == "gate" || slices.Contains(task.Labels, labelBlocker) {
			continue
		}
		for _, line := range strings.Split(task.Description, "\n") {
			value, marked := strings.CutPrefix(line, "coverage-decision:")
			if !marked {
				continue
			}
			var row coverageDisposition
			if err := json.Unmarshal([]byte(value), &row); err != nil {
				problems = append(problems, fmt.Errorf("task %s coverage-decision note: %w", task.ID, err))
				continue
			}
			if strings.TrimSpace(row.ID) == "" || !row.bounded() {
				problems = append(problems, fmt.Errorf("task %s coverage-decision note needs id, authority, condition, behavior and guarantees", task.ID))
				continue
			}
			row.Status, row.PersonDecision = "unmet", ""
			row.Source = "task " + task.ID + " coverage-decision note"
			if !slices.Contains(rows, row) {
				rows = append(rows, row)
			}
		}
	}
	raw, _ := json.Marshal(rows)
	return string(raw), errors.Join(problems...)
}

func taskCoverageResult(result shell.Result) (string, error) {
	if result.Exit != 0 {
		return "", fmt.Errorf("epic task read exited %d: %s", result.Exit, strings.TrimSpace(result.Stderr))
	}
	var tasks []bd.Issue
	if err := json.Unmarshal([]byte(result.Stdout), &tasks); err != nil {
		return "", err
	}
	return taskCoverageJSON(tasks)
}

func taskCoveragePrompt(result shell.Result) string {
	raw, err := taskCoverageResult(result)
	if err != nil {
		return raw + "\nSome task coverage notes were unreadable: " + err.Error()
	}
	return raw
}

func readinessCoverage(c wf.Ctx, taskRead wf.Observation[shell.Result]) (string, string) {
	r, readErr := wf.Observed(c, reviewCoverageRead)
	notes, err := wf.Observed(c, taskRead)
	raw := ""
	if err == nil {
		raw, err = taskCoverageResult(notes)
	}
	bad := coverageReadError(r, readErr)
	if err != nil {
		bad = strings.TrimSpace(bad + "\nreading task coverage decisions: " + err.Error())
	}
	return r.Stdout + "\n" + raw, bad
}

func coveragePromptInput() wf.Input {
	return wf.Bound("COVERAGE_DISPOSITIONS", inRecords(reviewCoverageDir))
}

func amendCoverageSource(c wf.Ctx) string {
	path, err := wf.ResolvePath(c, inRecords(AmendPath))
	if err != nil {
		return AmendPath
	}
	return filepath.Base(path)
}

// coverageDisposition records the decision boundary and its provenance. The
// workflow sets Source from the actual amendment or triage that published it.
type coverageDisposition struct {
	ID             string `json:"id" maxlen:"2000" description:"The governing baseline row, or a stable decision ID when there is none."`
	Status         string `json:"status" enum:"changed,unmet" maxlen:"2000" description:"changed for a coverage change approved through a design amendment, or unmet for behavior that remains unmet."`
	Source         string `json:"source,omitempty" maxlen:"2000" description:"Set by the workflow from the amendment or triage that published the disposition; leave it unset."`
	Authority      string `json:"authority" maxlen:"2000" description:"The governing decision, spec clause or feasibility evidence."`
	Condition      string `json:"condition" maxlen:"2000" description:"The exact platform or trigger the disposition covers."`
	Behavior       string `json:"behavior" maxlen:"2000" description:"What is allowed, or what remains unmet, under that condition."`
	Guarantees     string `json:"guarantees" maxlen:"2000" description:"What must still hold under that condition."`
	PersonDecision string `json:"personDecision,omitempty" maxlen:"2000" description:"Set by the workflow to the person's approval of a changed disposition; leave it unset."`
}

func (d coverageDisposition) bounded() bool {
	return strings.TrimSpace(d.Authority) != "" && strings.TrimSpace(d.Condition) != "" &&
		strings.TrimSpace(d.Behavior) != "" && strings.TrimSpace(d.Guarantees) != ""
}

var amendedCoverageRow = regexp.MustCompile(`^[ \t]*- ([BS][0-9]+): (changed|unmet) (?:—|--|-) (.+)$`)
var amendField = regexp.MustCompile(`^[A-Za-z][A-Za-z_-]*:`)

func amendedCoverage(record, source string) []coverageDisposition {
	// A JSON record's requirements (sw-xjwn): typed rows, nothing split. A
	// proposal committed before carries the record's requirements: lines and
	// is read as it was.
	if trimmed := strings.TrimSpace(record); strings.HasPrefix(trimmed, "[") {
		var rows []amendRequirement
		if json.Unmarshal([]byte(trimmed), &rows) != nil {
			return nil
		}
		var result []coverageDisposition
		for _, r := range rows {
			if r.Status != "changed" && r.Status != "unmet" {
				continue
			}
			d := coverageDisposition{ID: r.ID, Status: r.Status, Source: source,
				Authority: r.Authority, Condition: r.Condition, Behavior: r.Behavior, Guarantees: r.Guarantees}
			if !d.bounded() {
				d = coverageDisposition{ID: r.ID, Status: r.Status, Source: source, Behavior: strings.TrimSpace(cmp.Or(r.Reason, r.Behavior))}
			}
			result = append(result, d)
		}
		return result
	}
	var result []coverageDisposition
	inRequirements := false
	for _, line := range strings.Split(record, "\n") {
		if amendField.MatchString(line) {
			inRequirements = strings.TrimSpace(line) == "requirements:"
			continue
		}
		if !inRequirements {
			continue
		}
		row := amendedCoverageRow.FindStringSubmatch(strings.TrimRight(line, "\r"))
		if row == nil {
			continue
		}
		d := coverageDisposition{ID: row[1], Status: row[2], Source: source}
		parts := strings.Split(row[3], " | ")
		if len(parts) == 4 {
			d.Authority, d.Condition, d.Behavior, d.Guarantees = parts[0], parts[1], parts[2], parts[3]
		}
		if !d.bounded() {
			// Keep legacy prose visible. An incomplete boundary cannot settle a
			// finding, and an unmet row still belongs in readiness.
			d = coverageDisposition{ID: d.ID, Status: d.Status, Source: source, Behavior: strings.TrimSpace(row[3])}
		}
		result = append(result, d)
	}
	return result
}

// amendRequirement is one requirements row of a JSON amend record: a
// changed or unmet row names its boundary in typed fields.
type amendRequirement struct {
	ID         string `json:"id"`
	Status     string `json:"status"`
	Reason     string `json:"reason,omitempty"`
	Authority  string `json:"authority,omitempty"`
	Condition  string `json:"condition,omitempty"`
	Behavior   string `json:"behavior,omitempty"`
	Guarantees string `json:"guarantees,omitempty"`
}

// The parser's statuses are proposals. An accepted reserved answer is the
// only route that calls this with a person decision.
func publishAmendedCoverage(proposals []coverageDisposition, personDecision string) []coverageDisposition {
	entries := make([]coverageDisposition, 0, len(proposals))
	for _, d := range proposals {
		d.PersonDecision = ""
		if d.Status == "changed" && d.bounded() && personDecision != "" {
			d.PersonDecision = personDecision
		} else {
			d.Status = "unmet"
		}
		entries = append(entries, d)
	}
	return entries
}

const amendCoverageProposalPath = "amend-{loop}-{cycle}-{lastGood}-coverage-proposal.json"

type amendCoverageProposal struct {
	Digest  string                `json:"digest"`
	Entries []coverageDisposition `json:"entries"`
}

func (p amendCoverageProposal) preview() string {
	raw, _ := json.MarshalIndent(p, "", "  ")
	return string(raw) + "\n"
}

const amendCoverageCommitRead = `set -e
commit=$(git log --format=%B -n 1 --fixed-strings --grep="Effect-Key: $1")
if grep -Fqx -- "Effect-Key: $1" <<< "$commit"; then
  printf '%s\n' "$commit"
fi`

func readAmendCoverageProposal(message, source string) (amendCoverageProposal, error) {
	if strings.TrimSpace(message) == "" {
		return amendCoverageProposal{}, nil // no-op commit
	}
	var digest, encoded string
	for _, line := range strings.Split(message, "\n") {
		if value, ok := strings.CutPrefix(line, "Coverage-SHA256: "); ok {
			digest = value
		}
		if value, ok := strings.CutPrefix(line, "Coverage-Proposal: "); ok {
			encoded = value
		}
	}
	checked, err := base64.StdEncoding.DecodeString(encoded)
	if encoded == "" || err != nil || digest != amendCoverageDigest(string(checked)) {
		return amendCoverageProposal{}, fmt.Errorf("the spec commit has an invalid coverage proposal")
	}
	return amendCoverageProposal{Digest: digest, Entries: amendedCoverage(string(checked), source)}, nil
}

func reviewCoverageEffect(key wf.Key, name string, entries []coverageDisposition) wf.Effect {
	raw, _ := json.Marshal(entries) // only strings
	return coverageFileEffect(key, inRecords(reviewCoverageDir+"/"+name+".json"), string(raw)+"\n")
}

// The effect follows git.Commit, which can also succeed without making a
// commit. Use the same keyed Git trailer its adapter checks on replay.
func amendReviewCoverageEffect(digest string, entries []coverageDisposition, previewDigest string) wf.Effect {
	raw, _ := json.Marshal(entries)
	return shell.Effect(wf.KeyWith("review-coverage", "amend", wf.Template("{loop}"), wf.Template("{cycle}"), wf.Template("{lastGood}")),
		shell.RunWith("bash", "-c", amendCoverageCommitScript, "review-coverage",
			effectRecordPath(reviewCoverageDir+"/amend-{loop}-{cycle}-{lastGood}.json"), wf.Template(amendSpecCommitKey), digest,
			effectRecordPath(amendCoverageProposalPath), previewDigest).
			WithStdin(base64.StdEncoding.EncodeToString(append(raw, '\n'))).InTemplate(wf.Template("{integrationWorktree}")))
}

const amendCoverageCommitScript = `set -e
commit=$(git log --format=%B -n 1 --fixed-strings --grep="Effect-Key: $2")
if ! grep -Fqx -- "Effect-Key: $2" <<< "$commit"; then
  [ -z "$5" ] && exit 0
  echo "the spec commit for this coverage proposal is missing" >&2
  exit 1
fi
grep -Fqx -- "Coverage-SHA256: $3" <<< "$commit" || {
  echo "the spec commit has a different validated coverage digest" >&2
  exit 1
}
if [ -n "$5" ]; then
  sum=$(sha256sum -- "$4")
  [ "${sum%% *}" = "$5" ] || { echo "the presented coverage proposal changed" >&2; exit 1; }
fi
` + scopePresentScript

func amendCoverageDigest(checked string) string {
	return fmt.Sprintf("%x", sha256.Sum256([]byte(checked)))
}

const reviewCoverageReadScript = `set -e
if [ ! -e "$1" ]; then exit 0; fi
[ -d "$1" ] && [ -r "$1" ] && [ -x "$1" ] || exit 1
shopt -s nullglob
for file in "$1"/*.json; do
  cat -- "$file"
done`

var reviewCoverageRead = shell.Observe(shell.Run("bash", "-c", reviewCoverageReadScript, "review-coverage", inRecords(reviewCoverageDir)))

func coverageReadError(r shell.Result, err error) string {
	if err != nil {
		return err.Error()
	}
	if r.Exit != 0 {
		return fmt.Sprintf("coverage record read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	return ""
}

func unmetCoverage(text string) []string {
	var reasons []string
	for _, line := range strings.Split(strings.TrimSpace(text), "\n") {
		if line == "" {
			continue
		}
		var entries []coverageDisposition
		if err := json.Unmarshal([]byte(line), &entries); err != nil {
			reasons = append(reasons, "coverage dispositions unreadable: "+err.Error())
			continue
		}
		for _, d := range entries {
			if d.Status != "unmet" && (d.Status != "changed" || d.PersonDecision != "") {
				continue
			}
			where := d.Source
			if d.Condition != "" {
				where += ", " + d.Condition
			}
			reasons = append(reasons, fmt.Sprintf("coverage %s unmet (%s): %s", d.ID, where, d.Behavior))
		}
	}
	return reasons
}
