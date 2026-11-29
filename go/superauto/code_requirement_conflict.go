package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type (
	TaskRequirementConflict            struct{}
	ResolveRequirementConflict         struct{}
	RequirementConflictSnapshot        struct{}
	CodeRequirementConflictHold        struct{}
	RequirementConflictDecision        struct{}
	AmendRequirementConflict           struct{}
	PinRequirementConflict             struct{}
	RecordRequirementConflictDirection struct{}
	ResumeAfterRequirementConflict     struct{}
)

type conflictGuarantee struct {
	Ref       string `json:"ref" maxlen:"2000" description:"The accepted baseline row, decision, repository requirement or coverage alias the guarantee comes from."`
	Guarantee string `json:"guarantee" maxlen:"2000" description:"The outcome that requirement requires."`
}

type requirementConflict struct {
	Requirements          []conflictGuarantee      `json:"requirements" description:"Exactly two entries, one per conflicting accepted guarantee, with distinct refs."`
	Condition             string                   `json:"condition" maxlen:"2000" description:"The shared trigger under which both guarantees apply."`
	ConditionRef          string                   `json:"conditionRef,omitempty" maxlen:"2000" description:"The exact ID of the pair and trigger when the accepted spec lists them under Requirement conflict conditions."`
	SupportedCondition    string                   `json:"supportedCondition" maxlen:"2000" description:"Where both guarantees can hold under the proposed reading; distinct from condition."`
	ExceptionalLimitation string                   `json:"exceptionalLimitation" maxlen:"2000" description:"What cannot be guaranteed under the original trigger."`
	DirectCheck           string                   `json:"directCheck" maxlen:"2000" description:"The direct check or worked case that establishes the incompatibility."`
	AffectedTasks         []string                 `json:"affectedTasks,omitempty" maxlen:"2000" description:"The IDs of other open task briefs the conflict affects."`
	FinishChecks          []string                 `json:"finishChecks,omitempty" maxlen:"2000" description:"Not accepted: a non-empty list is refused. Name finish producers in finishProducers instead."`
	FinishProducers       []conflictFinishProducer `json:"finishProducers,omitempty" description:"One entry per finish check that needs a producer, each with the producing task."`
}

func (r requirementConflict) check() error {
	if len(r.Requirements) != 2 {
		return fmt.Errorf("requirementConflict needs exactly two requirement refs and guarantees")
	}
	for _, req := range r.Requirements {
		if strings.TrimSpace(req.Ref) == "" || strings.TrimSpace(req.Guarantee) == "" {
			return fmt.Errorf("requirementConflict needs a ref and guarantee for each requirement")
		}
	}
	if strings.TrimSpace(r.Requirements[0].Ref) == strings.TrimSpace(r.Requirements[1].Ref) {
		return fmt.Errorf("requirementConflict needs distinct requirement refs")
	}
	if strings.TrimSpace(r.Condition) == "" || strings.TrimSpace(r.DirectCheck) == "" {
		return fmt.Errorf("requirementConflict needs the shared supported condition and a direct check or worked case")
	}
	for _, task := range r.AffectedTasks {
		if !conflictTrackerID.MatchString(task) {
			return fmt.Errorf("requirementConflict has invalid affected task %q", task)
		}
	}
	if strings.TrimSpace(r.SupportedCondition) == "" || strings.TrimSpace(r.ExceptionalLimitation) == "" ||
		strings.EqualFold(oneLine(r.SupportedCondition), oneLine(r.Condition)) {
		return fmt.Errorf("requirementConflict needs a distinct supported condition and an explicit exceptional limitation")
	}
	if len(r.FinishChecks) != 0 {
		return fmt.Errorf("requirementConflict needs explicit finishProducers with check and task, rather than finishChecks")
	}
	seen := map[conflictFinishProducer]bool{}
	for _, producer := range r.FinishProducers {
		if (producer.Check != conflictFinishBuild && producer.Check != conflictFinishSmoke) || !conflictTrackerID.MatchString(producer.Task) || seen[producer] {
			return fmt.Errorf("requirementConflict finishProducers needs unique build or smoke check and producer task pairs")
		}
		seen[producer] = true
	}
	return nil
}

type reportedRequirementConflict struct {
	TaskID string `json:"taskID"`
	requirementConflict
}

func roundRequirementConflicts(joined wf.MapResult[string, TaskResult]) []reportedRequirementConflict {
	result := []reportedRequirementConflict{}
	for id, item := range joined.Items {
		if item.Result.Status == TaskRequirementConflictStatus && item.Result.RequirementConflict != nil {
			result = append(result, reportedRequirementConflict{TaskID: id, requirementConflict: *item.Result.RequirementConflict})
		}
	}
	slices.SortFunc(result, func(a, b reportedRequirementConflict) int { return strings.Compare(a.TaskID, b.TaskID) })
	return result
}

func describeRequirementConflicts(conflicts []reportedRequirementConflict) string {
	var lines []string
	for _, conflict := range conflicts {
		refs := conflict.Requirements
		lines = append(lines, fmt.Sprintf("%s: %s (%s) and %s (%s) under %s. %s",
			conflict.TaskID, refs[0].Ref, oneLine(refs[0].Guarantee), refs[1].Ref, oneLine(refs[1].Guarantee),
			oneLine(conflict.Condition), oneLine(conflict.DirectCheck)))
	}
	return strings.Join(lines, "\n")
}

type conflictAuthority struct {
	ID     string `json:"id"`
	Source string `json:"source"`
}

type requirementAuthorities struct {
	direct     map[string]conflictAuthority
	aliases    map[string]conflictAuthority
	conditions map[string][2]conflictAuthority
}

var conflictTrackerID = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:-]*$`)

var conflictCoverageRow = regexp.MustCompile(`^(R[0-9]+) \[(human|repository|design): ([^\]]+)\] `)

var conflictDesignRow = regexp.MustCompile(`^- (D[0-9]+) · \S`)

var conflictConditionRow = regexp.MustCompile(`^- (C[0-9]+) · ([^,]+), ([^·]+) · \S`)

func conflictAuthorities(spec, coverage, decisions string) requirementAuthorities {
	out := requirementAuthorities{
		direct: map[string]conflictAuthority{}, aliases: map[string]conflictAuthority{},
		conditions: map[string][2]conflictAuthority{},
	}
	for _, id := range acceptedRequirementIDs(spec) {
		out.direct[id] = conflictAuthority{ID: id, Source: "human"}
	}
	for line := range strings.SplitSeq(decisions, "\n") {
		var entry struct {
			ID     string
			Record coverageScopeDisposition
		}
		if json.Unmarshal([]byte(line), &entry) == nil && entry.ID != "" && entry.Record.HumanChanged {
			out.direct[entry.ID] = conflictAuthority{ID: entry.ID, Source: "human"}
		}
	}
	rows := strings.Split(coverage, "\n")
	for _, line := range rows {
		row := conflictCoverageRow.FindStringSubmatch(line)
		if row != nil && row[2] == "repository" {
			ref := strings.TrimSpace(row[3])
			if _, alreadyProtected := out.direct[ref]; !alreadyProtected {
				sourceID := "repository:" + ref
				out.direct[ref] = conflictAuthority{ID: sourceID, Source: "repository"}
				out.direct[sourceID] = out.direct[ref]
			}
		}
	}
	var section, fence string
	var conditionRows [][]string
	seenDesign := map[string]bool{}
	for line := range strings.SplitSeq(spec, "\n") {
		if marker := specFenceRE.FindStringSubmatch(line); marker != nil {
			switch {
			case fence == "":
				fence = marker[1]
			case strings.HasPrefix(marker[1], fence) && strings.TrimSpace(strings.TrimPrefix(line, marker[0])) == "":
				fence = ""
			}
			continue
		}
		if fence != "" {
			continue
		}
		if heading := specHeadingRE.FindStringSubmatch(line); heading != nil {
			section = ""
			if heading[1] == "##" {
				section = strings.TrimSpace(specClosingRE.ReplaceAllString(heading[2], ""))
			}
			continue
		}
		switch section {
		case "Design guarantees":
			if row := conflictDesignRow.FindStringSubmatch(line); row != nil {
				id := row[1]
				if authority, exists := out.direct[id]; exists && authority.Source != "design" {
					continue
				}
				if seenDesign[id] {
					out.direct[id] = conflictAuthority{ID: id, Source: "ambiguous"}
				} else {
					out.direct[id] = conflictAuthority{ID: id, Source: "design"}
				}
				seenDesign[id] = true
			}
		case "Requirement conflict conditions":
			if row := conflictConditionRow.FindStringSubmatch(line); row != nil {
				conditionRows = append(conditionRows, row)
			}
		}
	}
	seenConditions := map[string]bool{}
	for _, row := range conditionRows {
		id := row[1]
		if seenConditions[id] {
			delete(out.conditions, id)
			continue
		}
		seenConditions[id] = true
		left, right := strings.TrimSpace(row[2]), strings.TrimSpace(row[3])
		if out.direct[left].ID != left || out.direct[right].ID != right {
			continue
		}
		pair, err := out.pair([]conflictGuarantee{{Ref: left}, {Ref: right}})
		if err == nil && pair[0].Source != "ambiguous" && pair[1].Source != "ambiguous" {
			out.conditions[id] = pair
		}
	}
	for _, line := range rows {
		row := conflictCoverageRow.FindStringSubmatch(line)
		if row == nil {
			continue
		}
		id, source, ref := row[1], row[2], strings.TrimSpace(row[3])
		value, ok := out.direct[ref]
		if !ok || (value.Source == "design" && source != "design") {
			value = conflictAuthority{ID: id, Source: "ambiguous"}
		}
		if prior, exists := out.aliases[id]; exists && prior != value {
			value = conflictAuthority{ID: id, Source: "ambiguous"}
		}
		out.aliases[id] = value
	}
	return out
}

func (a requirementAuthorities) pair(requirements []conflictGuarantee) ([2]conflictAuthority, error) {
	var pair [2]conflictAuthority
	if len(requirements) != len(pair) {
		return pair, fmt.Errorf("the conflict needs two canonical requirements")
	}
	for i, requirement := range requirements {
		ref := strings.TrimSpace(requirement.Ref)
		authority, ok := a.direct[ref]
		if !ok {
			authority, ok = a.aliases[ref]
		}
		if !ok {
			return pair, fmt.Errorf("requirement %q is absent from accepted requirement sources", ref)
		}
		pair[i] = authority
	}
	if pair[1].ID < pair[0].ID {
		pair[0], pair[1] = pair[1], pair[0]
	}
	if pair[0].ID == pair[1].ID {
		return pair, fmt.Errorf("the two references resolve to one canonical requirement %q", pair[0].ID)
	}
	return pair, nil
}

func conflictIdentity(epic string, pair [2]conflictAuthority, supportedConditionID string) string {
	// Empty condition identity shares one budget across the pair, independent
	// of the free-text trigger, spec revision or current task IDs.
	if pair[1].ID < pair[0].ID {
		pair[0], pair[1] = pair[1], pair[0]
	}
	identity := strings.Join([]string{epic, pair[0].ID, pair[1].ID, supportedConditionID}, "\x00")
	sum := sha256.Sum256([]byte(identity))
	return fmt.Sprintf("rc-%x", sum[:16])
}

const conflictHistoryPath = "requirement-conflicts.jsonl"

// Collect the accepted revision and the source records from workflow-owned
// products. A missing spec or unreadable record cannot authorize an amendment.
const conflictSourcesScript = `set -eu
head=$(git rev-parse --verify HEAD)
printf '%s\0' "$head"
git show "$head:$1"
printf '\0'
for path in "$2"/coverage-round-*-requirements.md; do
 [ -f "$path" ] || continue
 cat -- "$path"
 printf '\n'
done
printf '\0'
for record in "$2/design-scope-decisions.jsonl" "$2/requirement-conflicts.jsonl"; do
 if [ -f "$record" ]; then cat -- "$record"; fi
 printf '\0'
done`

func conflictSourcesObservation() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", conflictSourcesScript, "requirement-conflict-sources", SpecPath, "{records}").In("{integrationWorktree}"))
}

type conflictDecision struct {
	SelectedBy  string                        `json:"selectedBy,omitempty"`
	Problem     string                        `json:"problem,omitempty"`
	Epic        string                        `json:"epic" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Amendment   ConflictAmendment             `json:"amendment"`
	Reports     []reportedRequirementConflict `json:"reports"`
	Pair        [2]conflictAuthority          `json:"pair"`
	Base        string                        `json:"base,omitempty" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$"`
	Head        string                        `json:"head,omitempty" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$"`
	Disposition string                        `json:"disposition"`
}

func conflictDecisionEffect(decision conflictDecision, phase string) wf.Effect {
	key := decision.Amendment.ID + "-" + phase
	return conflictRecordEffect(conflictHistoryPath, key, decision)
}

func conflictHistory(raw string) (map[string]conflictDecision, error) {
	result := map[string]conflictDecision{}
	for line := range strings.SplitSeq(raw, "\n") {
		if strings.TrimSpace(line) == "" {
			continue
		}
		var record struct {
			ID     string
			Record conflictDecision
		}
		if err := json.Unmarshal([]byte(line), &record); err != nil {
			return nil, err
		}
		if record.ID == "" || record.Record.Amendment.ID == "" {
			return nil, fmt.Errorf("requirement conflict history contains an unbound record")
		}
		result[record.Record.Amendment.ID] = record.Record
	}
	return result, nil
}

func resolveConflictDecision(epic string, reports []reportedRequirementConflict, sources shell.Result) (conflictDecision, error) {
	parts := strings.Split(sources.Stdout, "\x00")
	if sources.Exit != 0 || len(parts) != 6 || !isCommitID(parts[0]) {
		return conflictDecision{}, fmt.Errorf("accepted requirements or conflict history unavailable")
	}
	authorities := conflictAuthorities(parts[1], parts[2], parts[3])
	history, err := conflictHistory(parts[4])
	if err != nil {
		return conflictDecision{}, err
	}
	d := conflictDecision{Epic: epic, Reports: reports, Base: parts[0]}
	var conditionID string
	var pairWide bool
	for i, report := range reports {
		pair, err := authorities.pair(report.Requirements)
		if err != nil {
			return d, err
		}
		if i == 0 {
			d.Pair = pair
		}
		if d.Pair != pair {
			return d, fmt.Errorf("multiple independent conflicts need separate decisions")
		}
		ref := strings.TrimSpace(report.ConditionRef)
		if accepted, ok := authorities.conditions[ref]; ok && accepted == pair {
			if conditionID != "" && conditionID != ref {
				return d, fmt.Errorf("multiple accepted conditions need separate decisions")
			}
			conditionID = ref
		} else {
			pairWide = true
		}
	}
	if len(reports) == 0 {
		return d, fmt.Errorf("no task provided a requirement conflict")
	}
	if pairWide {
		conditionID = ""
	}
	d.Amendment.ID = conflictIdentity(epic, d.Pair, conditionID)
	if prior, exists := history[d.Amendment.ID]; exists {
		if prior.Disposition == "direction" {
			return d, fmt.Errorf("the person requested direction for this requirement conflict")
		}
		return d, fmt.Errorf("the requirement conflict already spent its amendment")
	}
	for priorID, prev := range history {
		if prev.Epic != epic {
			continue
		}
		if prev.Pair[0].ID == d.Pair[0].ID && prev.Pair[1].ID == d.Pair[1].ID {
			// Recognize a prior condition only when it was part of its stored
			// identity. New rows cannot turn old pair-wide decisions into
			// condition-specific ones.
			priorConditionKnown := slices.ContainsFunc(prev.Reports, func(report reportedRequirementConflict) bool {
				ref := strings.TrimSpace(report.ConditionRef)
				return ref != "" && priorID == conflictIdentity(epic, prev.Pair, ref)
			})
			if conditionID == "" || !priorConditionKnown {
				return d, fmt.Errorf("the requirement conflict already spent its amendment for this pair")
			}
			continue
		}
		// A refreshed alias or replacement task may still describe the same
		// conflict. Carry prior decisions when either pair is unresolved and
		// one canonical side or the reporting task survives. A fully bound
		// different pair is independent. Legacy design: IDs came from headings.
		if d.Pair[0].Source == "ambiguous" || d.Pair[1].Source == "ambiguous" ||
			prev.Pair[0].Source == "ambiguous" || prev.Pair[1].Source == "ambiguous" ||
			strings.HasPrefix(prev.Pair[0].ID, "design:") || strings.HasPrefix(prev.Pair[1].ID, "design:") {
			if slices.ContainsFunc(reports, func(report reportedRequirementConflict) bool {
				return slices.Contains(prev.Amendment.AffectedTasks, report.TaskID)
			}) {
				return d, fmt.Errorf("the affected task already has a requirement conflict decision")
			}
			for _, side := range d.Pair {
				if side.Source != "ambiguous" && (prev.Pair[0].ID == side.ID || prev.Pair[1].ID == side.ID) {
					return d, fmt.Errorf("a prior conflict decision may cover this unresolved pair")
				}
			}
		}
	}
	d.Amendment.CanonicalRefs = []string{d.Pair[0].ID, d.Pair[1].ID}
	d.Amendment.Condition = reports[0].Condition
	d.Amendment.SupportedCondition = reports[0].SupportedCondition
	d.Amendment.ExceptionalLimitation = reports[0].ExceptionalLimitation
	d.Amendment.Evidence = describeRequirementConflicts(reports)
	for _, report := range reports {
		d.Amendment.AffectedTasks = append(d.Amendment.AffectedTasks, report.TaskID)
		d.Amendment.AffectedTasks = append(d.Amendment.AffectedTasks, report.AffectedTasks...)
	}
	slices.Sort(d.Amendment.AffectedTasks)
	d.Amendment.AffectedTasks = slices.Compact(d.Amendment.AffectedTasks)
	if d.Pair[0].Source == "design" || d.Pair[1].Source == "design" {
		d.Disposition = "amend"
		d.Amendment.AcceptedReading = "Preserve accepted human and repository guarantees. Narrow the independently design-sourced side so both can hold under supported conditions."
		d.Amendment.Rationale = "Design provenance permits narrowing within accepted scope."
	} else {
		d.Disposition = "decide"
		d.Amendment.AcceptedReading = "Satisfy both guarantees in ordinary supported conditions. Specify the limitation in the exceptional condition and preserve the protected requirement text."
		d.Amendment.Rationale = "Both guarantees have protected or ambiguous provenance."
	}
	return d, nil
}

const conflictCheckpointPath = "requirement-conflict-checkpoint.json"

type conflictCheckpointRecord struct{}

type conflictAnswer string

const (
	conflictOrdinary  conflictAnswer = "ordinary"
	conflictDirection conflictAnswer = "direction"
)

func writeConflictCheckpoint(d conflictDecision) wf.Effect {
	text, _ := json.MarshalIndent(d, "", "  ")
	return shell.Effect(wf.KeyOf("requirement-conflict-checkpoint", d.Amendment.ID),
		shell.RunWith("bash", "-c", scopePresentScript, "requirement-conflict-checkpoint", effectRecordPath(conflictCheckpointPath)).
			WithStdin(base64.StdEncoding.EncodeToString(append(text, '\n'))).InTemplate(wf.Template("{integrationWorktree}")))
}

const conflictLandingsPath = "requirement-conflict-landings.jsonl"

const conflictHistoryReadScript = `if [ -e "$1" ]; then cat -- "$1"; fi`

func conflictHistoryObservation() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", conflictHistoryReadScript, "requirement-conflicts", inRecords(conflictHistoryPath)).In("{integrationWorktree}"))
}

type conflictFinishCheck string

const (
	conflictFinishBuild conflictFinishCheck = "build"
	conflictFinishSmoke conflictFinishCheck = "smoke"
)

type conflictFinishProducer struct {
	Check conflictFinishCheck `json:"check" maxlen:"2000" description:"The finish check that needs the producer: build or smoke."`
	Task  string              `json:"task" maxlen:"2000" description:"The ID of the task that actually produces what the check needs."`
}

type conflictLanding struct {
	Task string `json:"task"`
	Head string `json:"head"`
}

func conflictLandingEffects(raw string, epic string, joined wf.MapResult[string, TaskResult]) ([]wf.Effect, error) {
	decisions, err := conflictHistory(raw)
	if err != nil {
		return nil, err
	}
	producers := map[string]bool{}
	for _, decision := range decisions {
		if decision.Epic == epic {
			addConflictProducerIDs(producers, decision)
		}
	}
	return conflictProducerLandingEffects(epic, producers, joined), nil
}

func conflictLandingEffectsForDecision(decision conflictDecision, joined wf.MapResult[string, TaskResult]) []wf.Effect {
	producers := map[string]bool{}
	addConflictProducerIDs(producers, decision)
	return conflictProducerLandingEffects(decision.Epic, producers, joined)
}

func addConflictProducerIDs(ids map[string]bool, decision conflictDecision) {
	for _, report := range decision.Reports {
		for _, producer := range report.FinishProducers {
			ids[producer.Task] = true
		}
	}
}

func conflictProducerLandingEffects(epic string, producers map[string]bool, joined wf.MapResult[string, TaskResult]) []wf.Effect {
	var effects []wf.Effect
	ids := make([]string, 0, len(producers))
	for id := range producers {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	for _, id := range ids {
		item, exists := joined.Items[id]
		if !exists || item.Class != wf.Accepted {
			continue
		}
		result := item.Result
		switch result.Status {
		case TaskMergedStatus, TaskAlreadyMergedStatus, TaskClosedElsewhereStatus:
			if isCommitID(result.Head) {
				key := epic + "-" + id + "-" + result.Head
				effects = append(effects, conflictRecordEffect(conflictLandingsPath, key, conflictLanding{Task: id, Head: result.Head}))
			}
		}
	}
	return effects
}

// The landing record is from the accepted task result. The ancestry check
// also requires that result's commit to remain in this integration checkout.
const finishConflictProducersScript = `set -euo pipefail
history=$1
landings=$2
[ -f "$history" ] || exit 0
for check in build smoke; do
 producers=$(jq -sr --arg epic "$3" --arg check "$check" '
  reduce (.[] | .record | select(.epic == $epic)) as $decision
    ({}; .[$decision.amendment.id] = $decision)
  | [.[] | .reports[] |
     [(.finishProducers // [])[] | select(.check == $check) | .task] as $named
     | if ($named | length) == 0 and ((.finishChecks // []) | index($check)) != null
       then "?" else $named[] end]
  | unique[]' "$history")
 while IFS= read -r producer; do
  [ -n "$producer" ] || continue
  if [ "$producer" = "?" ]; then
   printf '%s\n' "$check"
   continue
  fi
  valid=false
  if [ -f "$landings" ]; then
   proofs=$(jq -sr --arg producer "$producer" '[.[] | .record | select(.task == $producer) | .head] | unique[]' "$landings")
   for head in $proofs; do
    if [[ $head =~ ^[0-9a-f]{40}([0-9a-f]{24})?$ ]] && git merge-base --is-ancestor "$head" HEAD; then
      valid=true
      break
    fi
   done
  fi
  if [ "$valid" = false ]; then printf '%s\t%s\n' "$check" "$producer"; fi
 done <<< "$producers"
done`

func finishConflictProducers() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", finishConflictProducersScript, "finish-conflict-producers",
		inRecords(conflictHistoryPath), inRecords(conflictLandingsPath), "{epic}").In("{integrationWorktree}"))
}

func waitingConflictProducers(read shell.Result, check string) ([]string, error) {
	if read.Exit != 0 {
		return nil, fmt.Errorf("could not verify requirement-conflict producers: %s", strings.TrimSpace(read.Stderr))
	}
	var waiting []string
	for line := range strings.SplitSeq(strings.TrimSpace(read.Stdout), "\n") {
		if line == check {
			return nil, fmt.Errorf("the conflict record does not identify the %s producer", check)
		}
		if name, id, ok := strings.Cut(line, "\t"); ok && name == check {
			waiting = append(waiting, id)
		}
	}
	return waiting, nil
}

type (
	RederiveConflictTasks             struct{}
	ConflictTasksRewired              struct{}
	ConflictFinishDependenciesChecked struct{}
)

type conflictTaskBrief struct {
	Task                string   `json:"task" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"2000" description:"The affected task's existing ID."`
	Replacement         string   `json:"replacement,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"2000" description:"The ID of an open successor in this epic that replaces an obsolete task; omit it to keep the task's own ID."`
	Description         string   `json:"description" maxlen:"2000" description:"The task's revised brief and acceptance under the verified interpretation."`
	WaitsFor            []string `json:"waitsFor,omitempty" maxlen:"2000" description:"The task IDs of new prerequisites, including any retained prerequisite a successor does not already have an edge to."`
	RemovePrerequisites []string `json:"removePrerequisites,omitempty" maxlen:"2000" description:"The task IDs of existing direct prerequisites whose edges the amendment removes."`
}

func (b conflictTaskBrief) effectiveTask() string {
	if b.Replacement != "" {
		return b.Replacement
	}
	return b.Task
}

type conflictBriefs struct {
	Revision string              `json:"revision" pattern:"^[0-9a-f]{40}([0-9a-f]{24})?$" maxlen:"2000" description:"The full commit SHA of the verified spec revision in the conflict decision; any other revision is refused."`
	Tasks    []conflictTaskBrief `json:"tasks" description:"One revised brief per affected open task."`
}

func checkConflictBriefs(proposal conflictBriefs, decision conflictDecision, tree gateTree) error {
	if proposal.Revision != decision.Head {
		return fmt.Errorf("conflict briefs must use verified revision %s", decision.Head)
	}
	pending := map[string]gateBead{}
	for _, bead := range tree.Beads {
		if reachesRoot(tree, bead) && bead.task() && !bead.epic() {
			pending[bead.ID] = bead
		}
	}
	planned := make(map[string]bool, len(proposal.Tasks))
	targets := make(map[string]bool, len(proposal.Tasks))
	replacements := conflictReplacements(proposal)
	for _, brief := range proposal.Tasks {
		task, target := pending[brief.Task], pending[brief.effectiveTask()]
		if planned[brief.Task] || targets[brief.effectiveTask()] ||
			!slices.Contains(decision.Amendment.AffectedTasks, brief.Task) ||
			task.ID == "" || !task.open() || target.ID == "" || !target.open() || strings.TrimSpace(brief.Description) == "" {
			return fmt.Errorf("each affected open task needs one revised brief for its own ID or an open successor: %s", brief.Task)
		}
		if brief.Replacement != "" && slices.Contains(decision.Amendment.AffectedTasks, brief.Replacement) {
			return fmt.Errorf("replacement %s already has an affected brief", brief.Replacement)
		}
		planned[brief.Task], targets[brief.effectiveTask()] = true, true
		removals := make(map[string]bool, len(brief.RemovePrerequisites))
		for _, prerequisite := range brief.RemovePrerequisites {
			if removals[prerequisite] || !conflictTrackerID.MatchString(prerequisite) ||
				(!slices.Contains(task.Blocks, prerequisite) && !slices.Contains(target.Blocks, prerequisite)) {
				return fmt.Errorf("task %s cannot remove absent or repeated prerequisite %s", brief.Task, prerequisite)
			}
			removals[prerequisite] = true
		}
		if brief.Replacement != "" {
			for _, prerequisite := range task.Blocks {
				if !removals[prerequisite] && !slices.Contains(target.Blocks, prerequisite) &&
					!slices.Contains(brief.WaitsFor, prerequisite) && !slices.Contains(brief.WaitsFor, replacedConflictTask(replacements, prerequisite)) {
					return fmt.Errorf("replacement %s must retain prerequisite %s or explicitly remove it", target.ID, prerequisite)
				}
			}
		}
		for _, prerequisite := range brief.WaitsFor {
			if pending[prerequisite].ID == "" || replacedConflictTask(replacements, prerequisite) == target.ID ||
				removals[prerequisite] {
				return fmt.Errorf("task %s has invalid prerequisite %s", brief.Task, prerequisite)
			}
		}
	}
	for _, affected := range decision.Amendment.AffectedTasks {
		if !planned[affected] {
			return fmt.Errorf("no revised brief for affected task %s", affected)
		}
	}
	for id, task := range pending {
		if replacements[id] != "" {
			delete(pending, id)
			continue
		}
		task.Blocks = slices.Clone(task.Blocks)
		for i, dependency := range task.Blocks {
			task.Blocks[i] = replacedConflictTask(replacements, dependency)
		}
		pending[id] = task
	}
	for _, brief := range proposal.Tasks {
		id := brief.effectiveTask()
		task := pending[id]
		for _, removed := range brief.RemovePrerequisites {
			task.Blocks = slices.DeleteFunc(task.Blocks, func(id string) bool { return id == replacedConflictTask(replacements, removed) })
		}
		for _, added := range brief.WaitsFor {
			task.Blocks = append(task.Blocks, replacedConflictTask(replacements, added))
		}
		pending[id] = task
	}
	visiting, finished := map[string]bool{}, map[string]bool{}
	var cyclic func(string) bool
	cyclic = func(id string) bool {
		if visiting[id] {
			return true
		}
		if finished[id] {
			return false
		}
		visiting[id] = true
		for _, dependency := range pending[id].Blocks {
			if cyclic(dependency) {
				return true
			}
		}
		delete(visiting, id)
		finished[id] = true
		return false
	}
	for _, brief := range proposal.Tasks {
		if cyclic(brief.effectiveTask()) {
			return fmt.Errorf("revised dependencies for %s introduce a cycle", brief.Task)
		}
	}
	return nil
}

const conflictBriefUpdateScript = `set -eu
task=$1
head=$2
[ "$(git rev-parse --verify HEAD)" = "$head" ]
row=$(bd show "$task" --json)
printf '%s' "$row" | jq -e --arg id "$task" '(if type == "array" then .[0] else . end) | .id == $id and .status != "closed"' >/dev/null
brief=$(mktemp)
trap 'rm -f "$brief"' EXIT
cat > "$brief"
bd update "$task" --body-file "$brief"
bd show "$task" --json | jq -e --rawfile brief "$brief" '(if type == "array" then .[0] else . end) | .description == $brief' >/dev/null`

func conflictReplacements(proposal conflictBriefs) map[string]string {
	replacements := map[string]string{}
	for _, brief := range proposal.Tasks {
		if brief.Replacement != "" {
			replacements[brief.Task] = brief.Replacement
		}
	}
	return replacements
}

func replacedConflictTask(replacements map[string]string, task string) string {
	if replacement := replacements[task]; replacement != "" {
		return replacement
	}
	return task
}

const conflictDropPrerequisiteScript = `set -eu
task=$1
prerequisite=$2
[ "$(git rev-parse --verify HEAD)" = "$3" ]
deps() { bd show "$task" --json | jq -er --arg id "$task" '
 (if type == "array" then .[0] else . end) | select(.id == $id and .status != "closed") | .dependencies // []'; }
has_edge() { jq -e --arg dep "$prerequisite" 'any(.[]; .type == "blocks" and .depends_on_id == $dep)' >/dev/null; }
before=$(deps)
if printf '%s' "$before" | has_edge; then bd dep remove "$task" "$prerequisite"; fi
after=$(deps)
if printf '%s' "$after" | has_edge; then exit 1; fi`

func conflictTaskBriefEffects(key, revision string, proposal conflictBriefs) []wf.Effect {
	var effects []wf.Effect
	replacements := conflictReplacements(proposal)
	for _, brief := range proposal.Tasks {
		if brief.Replacement != "" {
			effects = append(effects, bd.Supersede(wf.KeyOf("requirement-conflict-replace", key, brief.Task, brief.Replacement), brief.Task, brief.Replacement))
		}
	}
	for _, brief := range proposal.Tasks {
		task := brief.effectiveTask()
		for _, removed := range brief.RemovePrerequisites {
			dep := replacedConflictTask(replacements, removed)
			effects = append(effects, shell.Effect(wf.KeyOf("requirement-conflict-drop-dependency", key, task, dep),
				shell.Run("bash", "-c", conflictDropPrerequisiteScript, "requirement-conflict-drop-dependency", task, dep, revision).
					InTemplate(wf.Template("{integrationWorktree}"))))
		}
		effects = append(effects, shell.Effect(wf.KeyOf("requirement-conflict-brief", key, task),
			shell.RunWith("bash", "-c", conflictBriefUpdateScript, "requirement-conflict-brief", task, revision).
				WithStdin(strings.TrimSpace(brief.Description)).InTemplate(wf.Template("{integrationWorktree}"))))
		for _, prerequisite := range brief.WaitsFor {
			blocker := replacedConflictTask(replacements, prerequisite)
			effects = append(effects, bd.DepAdd(wf.KeyOf("requirement-conflict-dependency", key, task, blocker),
				task, blocker, "blocked-by "+blocker+": consumes its output under the verified requirement amendment"))
		}
	}
	return effects
}

func followConflictReplacements(d conflictDecision, proposal conflictBriefs) conflictDecision {
	replacements := conflictReplacements(proposal)
	d.Amendment.AffectedTasks = slices.Clone(d.Amendment.AffectedTasks)
	for _, brief := range proposal.Tasks {
		if brief.Replacement != "" {
			d.Amendment.AffectedTasks = append(d.Amendment.AffectedTasks, brief.Replacement)
		}
	}
	slices.Sort(d.Amendment.AffectedTasks)
	d.Amendment.AffectedTasks = slices.Compact(d.Amendment.AffectedTasks)
	d.Reports = slices.Clone(d.Reports)
	for i := range d.Reports {
		producers := slices.Clone(d.Reports[i].FinishProducers)
		for j := range producers {
			producers[j].Task = replacedConflictTask(replacements, producers[j].Task)
		}
		d.Reports[i].FinishProducers = producers
	}
	return d
}

func verifiedConflictNotes(c wf.Ctx, epic string, history wf.Observation[shell.Result]) []string {
	read, err := wf.Observed(c, history)
	if err != nil || read.Exit != 0 {
		return nil
	}
	decisions, err := conflictHistory(read.Stdout)
	if err != nil {
		return nil
	}
	var notes []string
	for _, decision := range decisions {
		if decision.Epic != epic || decision.Disposition != "verified" {
			continue
		}
		notes = append(notes, fmt.Sprintf("Requirements %s were reconciled in %s. %s The exceptional condition recorded in the spec is %s.",
			strings.Join(decision.Amendment.CanonicalRefs, " and "), decision.Head, oneLine(decision.Amendment.AcceptedReading), oneLine(decision.Amendment.Condition))+
			" The verification covered "+oneLine(decision.Amendment.SupportedCondition)+". The scope retains this limitation: "+oneLine(decision.Amendment.ExceptionalLimitation)+".")
	}
	slices.Sort(notes)
	return notes
}

func conflictRecordEffect(path, key string, record any) wf.Effect {
	data, _ := json.Marshal(struct {
		ID     string `json:"id"`
		Record any    `json:"record"`
	}{key, record})
	return shell.Effect(wf.KeyOf("requirement-conflict-record", key),
		shell.RunWith("bash", "-c", scopeRecordScript, "requirement-conflict-record", effectRecordPath(path), key).
			WithStdin(base64.StdEncoding.EncodeToString(data)).InTemplate(wf.Template("{integrationWorktree}")))
}

func conflictRepairDependencies(tree gateTree, d conflictDecision) []wf.Effect {
	producers := map[string]map[string]bool{"build": {}, "smoke": {}}
	for _, report := range d.Reports {
		for _, producer := range report.FinishProducers {
			if byTask := producers[string(producer.Check)]; byTask != nil {
				byTask[producer.Task] = true
			}
		}
	}
	var effects []wf.Effect
	for _, repair := range tree.Beads {
		if repair.Parent != d.Epic || !repair.open() || !conflictTrackerID.MatchString(repair.ID) ||
			!slices.Contains(repair.Labels, keptKeyLabel(issueKeyID("sp:"+d.Epic, repair.Title))) {
			continue
		}
		check := ""
		for attempt := 1; attempt <= FinishBuildRedCap; attempt++ {
			switch repair.Title {
			case fmt.Sprintf("%s (%d)", finishBuildTitle, attempt):
				check = "build"
			case fmt.Sprintf("%s (%d)", finishSmokeTitle, attempt):
				check = "smoke"
			}
		}
		var ids []string
		for id := range producers[check] {
			if repair.ID != id && !slices.Contains(repair.Blocks, id) {
				ids = append(ids, id)
			}
		}
		slices.Sort(ids)
		for _, id := range ids {
			effects = append(effects, bd.DepAdd(wf.KeyOf("requirement-conflict-finish-producer", d.Amendment.ID, repair.ID, id),
				repair.ID, id, "blocked-by "+id+": produces the output needed by this finish check"))
		}
	}
	return effects
}

func pendingConflictReason(epic string, history shell.Result) string {
	if history.Exit != 0 {
		return "Requirement conflict history is unreadable. Resolve the pending decision before issuing affected work."
	}
	decisions, err := conflictHistory(history.Stdout)
	if err != nil {
		return "Requirement conflict history is invalid. Resolve the pending decision before issuing affected work."
	}
	var pending []string
	for _, decision := range decisions {
		if decision.Epic != epic || decision.Disposition == "verified" {
			continue
		}
		pending = append(pending, fmt.Sprintf("Requirement conflict %s is %s. Acceptance remains open for %s.",
			decision.Amendment.ID, decision.Disposition, strings.Join(decision.Amendment.AffectedTasks, ", ")))
	}
	slices.Sort(pending)
	return strings.Join(pending, "\n")
}

func checkConflictGraph(decision conflictDecision, tree gateTree) error {
	tasks := map[string]gateBead{}
	for _, bead := range tree.Beads {
		if reachesRoot(tree, bead) && bead.task() && !bead.epic() {
			tasks[bead.ID] = bead
		}
	}
	for _, id := range decision.Amendment.AffectedTasks {
		if task, ok := tasks[id]; !ok || !task.open() {
			return fmt.Errorf("affected task %s is not open work in epic %s", id, decision.Epic)
		}
	}
	for _, report := range decision.Reports {
		for _, producer := range report.FinishProducers {
			if _, ok := tasks[producer.Task]; !ok {
				return fmt.Errorf("%s producer %s is outside the affected task graph", producer.Check, producer.Task)
			}
		}
	}
	return nil
}

func checkObservedConflictGraph(c wf.Ctx, observation wf.Observation[shell.Result]) error {
	tree, err := readGateTree(c, observation)
	if err != nil {
		return err
	}
	if findings := graphGate(tree); len(findings) != 0 {
		return fmt.Errorf("%s", gateRefusalText(gateLinesOf(findings)))
	}
	return nil
}
