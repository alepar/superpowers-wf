package superauto

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"reflect"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"
)

const (
	scopeGradePacketBytes  = 32 * 1024
	scopeGradeResultBytes  = 8 * 1024
	scopeGradeMechanisms   = 12
	scopeGradeAttributions = 48
	scopeGradeGaps         = 8
	scopeGradeTextBytes    = 256
	// scopeGradeUnitCountBound bounds the packet count a candidate may need
	// (a three-digit unit count in the envelope).
	scopeGradeUnitCountBound = 999
)

type ScopeGradeInput struct {
	Checkpoint    string                `json:"checkpoint"`
	Head          string                `json:"head"`
	Binding       string                `json:"binding,omitempty"`
	PersonRequest string                `json:"personRequest"`
	Baseline      []ScopeGradeBaseline  `json:"baseline"`
	Current       ScopeGradeCurrent     `json:"current"`
	Next          []ScopeGradeWork      `json:"next"`
	Mechanisms    []ScopeGradeMechanism `json:"mechanisms"`
	UnresolvedIDs []string              `json:"unresolvedIds,omitempty"`
	// Returned is set on a regrade after the run could not apply this
	// checkpoint's earlier partition (sw-lwhe).
	Returned *ScopeGradeReturn `json:"returned,omitempty"`
}

// ScopeGradeReturn is a redirect returned to the grader: why the run could
// not apply its partition, and the item IDs a partition may name.
type ScopeGradeReturn struct {
	Reason string   `json:"reason"`
	Items  []string `json:"items"`
}

type ScopeGradeBaseline struct {
	ID     string `json:"id"`
	Text   string `json:"text"`
	Source string `json:"source,omitempty"`
	Order  int    `json:"order,omitempty"`
}

type ScopeGradeCurrent struct {
	Plan []ScopeGradeWork `json:"plan"`
	Diff []ScopeGradeHunk `json:"diff"`
}

type ScopeGradeWork struct {
	ID           string                  `json:"id"`
	TaskID       string                  `json:"taskId,omitempty"`
	Operation    string                  `json:"operation"`
	Behavior     string                  `json:"behavior,omitempty"`
	Owner        string                  `json:"owner,omitempty"`
	FindingIDs   []string                `json:"findingIds,omitempty"`
	Paths        []string                `json:"paths,omitempty"`
	BlockedBy    []string                `json:"blockedBy,omitempty"`
	Actual       string                  `json:"actual,omitempty"`
	Expected     string                  `json:"expected,omitempty"`
	CheckStatus  string                  `json:"checkStatus,omitempty"`
	TaskContract *ScopeGradeTaskContract `json:"taskContract,omitempty"`
}

type ScopeGradeTaskContract struct {
	PreviousOwner string                 `json:"previousOwner,omitempty"`
	Before        []ScopeGradeTaskDetail `json:"before,omitempty"`
	Proposed      []ScopeGradeTaskDetail `json:"proposed"`
}

type ScopeGradeTaskDetail struct {
	Operation string   `json:"operation"`
	Behavior  string   `json:"behavior,omitempty"`
	Check     string   `json:"check,omitempty"`
	Paths     []string `json:"paths,omitempty"`
}

type ScopeGradeHunk struct {
	ID       string `json:"id"`
	Path     string `json:"path"`
	Status   string `json:"status,omitempty"`
	Excerpt  string `json:"excerpt,omitempty"`
	Behavior string `json:"behavior,omitempty"`
	Category string `json:"category"`
	Added    int    `json:"added"`
	Deleted  int    `json:"deleted"`
}

type ScopeGradeMechanism struct {
	ID         string   `json:"id"`
	TaskIDs    []string `json:"taskIds"`
	HunkIDs    []string `json:"hunkIds"`
	FailureIDs []string `json:"failureIds,omitempty"`
}

type ScopeGradePacket struct {
	PacketID    string `json:"packetId"`
	CandidateID string `json:"candidateId"`
	UnitCount   int    `json:"unitCount"`
	ScopeGradeInput
}

type ScopeGradeResult struct {
	PacketID  string               `json:"packetId" maxlen:"8192"`
	Rows      []ScopeGradeRow      `json:"rows"`
	Route     string               `json:"route" maxlen:"8192"`
	Gaps      []string             `json:"gaps" maxlen:"8192"`
	Partition *ScopeGradePartition `json:"partition,omitempty"`
	// OutOfScope marks a stop whose verdict is that nothing in the unit's
	// work is within the person's request. A stop without it reports
	// missing evidence, a form fault that is re-asked and then recorded as
	// ungraded (sw-cl86).
	OutOfScope bool `json:"outOfScope,omitempty"`
}

type ScopeGradeRow struct {
	MechanismID          string                      `json:"mechanismId" maxlen:"8192"`
	Action               string                      `json:"action" maxlen:"8192"`
	RequirementIDs       []string                    `json:"requirementIds" maxlen:"8192"`
	RequestQuote         string                      `json:"requestQuote,omitempty" maxlen:"8192"`
	Check                string                      `json:"check" maxlen:"8192"`
	UnresolvedFailureIDs []string                    `json:"unresolvedFailureIds" maxlen:"8192"`
	Attributions         map[string]ScopeAttribution `json:"attributions"`
	Replacement          *ScopeGradeReplacement      `json:"replacement,omitempty"`
}

type ScopeGradeReplacement struct {
	Operation        string `json:"operation" maxlen:"8192"`
	RetainedBehavior string `json:"retainedBehavior" maxlen:"8192"`
	DirectCheck      string `json:"directCheck" maxlen:"8192"`
}

type ScopeGradePartition struct {
	Kept         []string               `json:"kept" maxlen:"8192"`
	Replaced     []string               `json:"replaced" maxlen:"8192"`
	Deferred     []string               `json:"deferred" maxlen:"8192"`
	Replacement  string                 `json:"replacement" maxlen:"8192"`
	DirectCheck  string                 `json:"directCheck" maxlen:"8192"`
	Dependencies []ScopeGradeDependency `json:"dependencies"`
	Deferrals    []ScopeGradeDeferral   `json:"deferrals,omitempty"`
	// Groups is set only on a merged partition whose units replaced disjoint
	// work with different bounded operations. Each group keeps its own
	// operation and check; Replacement and DirectCheck then join them.
	Groups []ScopeGradeReplacementGroup `json:"replacementGroups,omitempty"`
}

// ScopeGradeReplacementGroup is one unit's bounded replacement for the work it replaced.
type ScopeGradeReplacementGroup struct {
	Replaced    []string `json:"replaced" maxlen:"8192"`
	Replacement string   `json:"replacement" maxlen:"8192"`
	DirectCheck string   `json:"directCheck" maxlen:"8192"`
}

// scopeGradeReplacements is the number of bounded operations a redirect allows.
func scopeGradeReplacements(partition *ScopeGradePartition) int {
	if partition == nil {
		return 0
	}
	return max(1, len(partition.Groups))
}

type ScopeGradeDependency struct {
	From string `json:"from" maxlen:"8192"`
	To   string `json:"to" maxlen:"8192"`
}

type ScopeGradeDeferral struct {
	ID           string `json:"id" maxlen:"8192"`
	Prerequisite string `json:"prerequisite" maxlen:"8192"`
	Reason       string `json:"reason" maxlen:"8192"`
	Reentry      string `json:"reentry" maxlen:"8192"`
}

type ScopeGradeReceipt struct {
	CandidateID  string                 `json:"candidateId"`
	Checkpoint   string                 `json:"checkpoint"`
	Head         string                 `json:"head"`
	Route        string                 `json:"route"`
	Partition    *ScopeGradePartition   `json:"partition,omitempty"`
	Traceability ScopeGradeTraceability `json:"traceability"`
	Growth       ScopeGradeGrowth       `json:"growth"`
	Results      []ScopeGradeResult     `json:"results"`
	// Ungraded lists the candidate items the grade does not cover, each with
	// its reason. They are reported and never block the route.
	Ungraded []ScopeGradeUngraded `json:"ungraded,omitempty"`
	// Open lists work the grade asked to change that proceeds unchanged,
	// each with what the grader asked; the report shows it as open.
	Open []ScopeGradeUngraded `json:"open,omitempty"`
}

// ScopeGradeUngraded is one candidate item outside the grade, and why.
type ScopeGradeUngraded struct {
	ID     string `json:"id"`
	Reason string `json:"reason"`
}

// Candidate-level faults: the candidate itself could not be read, so there is
// nothing to grade. Every other unresolved ID names an item, which is recorded
// as ungraded and never stops the gate.
const (
	scopeFaultIntegrationHead = "integration-head"
	scopeFaultDesignGraph     = "design-graph"
	scopeFaultMembership      = "design-membership"
	scopeFaultPatch           = "integrated-patch"
	scopeFaultReviewReceipt   = "integrated-review-receipt"
	scopeFaultRepairDiff      = "repair-baseline-diff"
	scopeFaultFixPlan         = "effective design fix plan unavailable"
	scopeFaultSweepCandidate  = "sweep-repair-candidate"
)

// scopeFaultPrefix marks a per-item candidate fault; the rest of the ID is
// its reason (a spec edit that changes the accepted launch baseline).
const scopeFaultPrefix = "fault:"

func scopeGradeCandidateFault(id string) bool {
	if strings.HasPrefix(id, scopeFaultPrefix) {
		return true
	}
	switch id {
	case scopeFaultIntegrationHead, scopeFaultDesignGraph, scopeFaultMembership, scopeFaultPatch,
		scopeFaultReviewReceipt, scopeFaultRepairDiff, scopeFaultFixPlan, scopeFaultSweepCandidate:
		return true
	}
	return false
}

// scopeGradeProjectionUngraded records the item-level unresolved IDs. An ID
// that is still in the graded inventory was graded on the part that could be
// projected; any other ID had no projection at all.
func scopeGradeProjectionUngraded(input ScopeGradeInput) []ScopeGradeUngraded {
	known := map[string]bool{}
	for _, work := range append(slices.Clone(input.Current.Plan), input.Next...) {
		known[work.ID] = true
	}
	for _, hunk := range input.Current.Diff {
		known[hunk.ID] = true
	}
	var out []ScopeGradeUngraded
	seen := map[string]bool{}
	for _, id := range input.UnresolvedIDs {
		if scopeGradeCandidateFault(id) || seen[id] {
			continue
		}
		seen[id] = true
		reason := "candidate evidence could not be projected for the grader"
		if known[id] {
			reason = "projection incomplete: graded on the part that could be projected"
		}
		out = append(out, ScopeGradeUngraded{ID: id, Reason: reason})
	}
	return out
}

type ScopeGradeTraceability struct {
	Tasks          ScopeGradeCounts `json:"tasks"`
	Lines          ScopeGradeCounts `json:"lines"`
	LinesAvailable bool             `json:"linesAvailable"`
}

type ScopeGradeCounts struct {
	Direct       int `json:"direct"`
	Indirect     int `json:"indirect"`
	Unsupported  int `json:"unsupported"`
	MixedUnknown int `json:"mixedUnknown"`
	Total        int `json:"total"`
}

type ScopeGradeGrowth struct {
	Product                     ScopeGradeLines `json:"product"`
	Test                        ScopeGradeLines `json:"test"`
	Mock                        ScopeGradeLines `json:"mock"`
	Mixed                       ScopeGradeLines `json:"mixed"`
	Unknown                     ScopeGradeLines `json:"unknown"`
	TestMockToProductAddedRatio *float64        `json:"testMockToProductAddedRatio,omitempty"`
}

type ScopeGradeLines struct {
	Added   int `json:"added"`
	Deleted int `json:"deleted"`
}

type scopeGradeInventoryError struct {
	Problem       string
	Inventory     []string
	UnresolvedIDs []string
}

func (e *scopeGradeInventoryError) Error() string {
	return fmt.Sprintf("%s (unresolved IDs: %v; inventory: %v)", e.Problem, e.UnresolvedIDs, e.Inventory)
}

func scopeGradeDigest(body []byte) string {
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

// packScopeGrade checks the complete inventory before emitting any grading unit.
func packScopeGrade(input ScopeGradeInput) ([]ScopeGradePacket, error) {
	packets, _, err := packScopeGradeAll(input)
	return packets, err
}

// packScopeGradeAll splits the candidate into as many packets as it needs,
// closing a packet at a task or file boundary when one fits. A mechanism
// that does not fit even alone is left out and returned, to be recorded as
// ungraded: preparing packets never ends a run (sw-a7zp; r3-sol rewind11
// held its first code review on a 146-mechanism diff past an eight-packet
// cap).
func packScopeGradeAll(input ScopeGradeInput) ([]ScopeGradePacket, []string, error) {
	if _, err := inspectScopeGradeInput(input); err != nil {
		return nil, nil, err
	}

	input.Mechanisms = slices.Clone(input.Mechanisms)
	sort.Slice(input.Mechanisms, func(i, j int) bool { return input.Mechanisms[i].ID < input.Mechanisms[j].ID })
	body, err := json.Marshal(input)
	if err != nil {
		return nil, nil, err
	}
	candidateID := scopeGradeDigest(body)
	if len(input.Mechanisms) == 0 {
		input.Mechanisms = []ScopeGradeMechanism{}
	}
	// A unit closes at a task boundary when one fits, so the grader sees a
	// task's items together (r3-sol rewind9: one bookkeeping line of a task
	// was graded alone, without its task's other items).
	task := map[string]string{}
	for _, work := range slices.Concat(input.Current.Plan, input.Next) {
		if work.TaskID != "" {
			task[work.ID] = work.TaskID
		}
	}
	file := map[string]string{}
	for _, hunk := range input.Current.Diff {
		file[hunk.ID] = hunk.Path
	}
	groupOf := func(m ScopeGradeMechanism) string {
		for _, id := range m.TaskIDs {
			if owner := task[id]; owner != "" {
				return owner
			}
		}
		for _, id := range m.HunkIDs {
			if path := file[id]; path != "" {
				return "file:" + path
			}
		}
		return m.ID
	}
	var leftover []string
	remaining := input.Mechanisms
	var packets []ScopeGradePacket
	for {
		var fitted, boundary ScopeGradePacket
		count, boundaryCount := 0, 0
		units := 0
		for end := 0; end <= min(len(remaining), scopeGradeMechanisms); end++ {
			if end > 0 {
				m := remaining[end-1]
				units += len(m.TaskIDs) + len(m.HunkIDs)
			}
			if units > scopeGradeAttributions {
				break
			}
			projected := projectScopeGradeUnit(input, remaining[:end])
			// Bound the final envelope with the fixed ID width and a
			// three-digit unit count.
			packet := ScopeGradePacket{PacketID: candidateID, CandidateID: candidateID, UnitCount: scopeGradeUnitCountBound, ScopeGradeInput: projected}
			bound, err := json.Marshal(packet)
			if err != nil {
				return nil, nil, err
			}
			if len(bound) > scopeGradePacketBytes {
				break
			}
			fitted, count = packet, end
			if end > 0 && (end == len(remaining) || groupOf(remaining[end-1]) != groupOf(remaining[end])) {
				boundary, boundaryCount = packet, end
			}
		}
		if boundaryCount > 0 {
			fitted, count = boundary, boundaryCount
		}
		if count == 0 && len(remaining) > 0 {
			// Even alone this mechanism exceeds a packet's bounds.
			leftover = append(leftover, remaining[0].ID)
			remaining = remaining[1:]
			if len(remaining) == 0 && len(packets) > 0 {
				break
			}
			continue
		}
		if fitted.PacketID == "" {
			return nil, nil, errors.New("scope grader packet envelope exceeds its bound with no mechanism")
		}
		packets = append(packets, fitted)
		remaining = remaining[count:]
		if len(remaining) == 0 {
			break
		}
	}
	if len(packets) > scopeGradeUnitCountBound {
		return nil, nil, fmt.Errorf("scope candidate needs %d grader packets, more than %d", len(packets), scopeGradeUnitCountBound)
	}
	for i := range packets {
		packets[i].UnitCount = len(packets)
		body, err := json.Marshal(packets[i])
		if err != nil {
			return nil, nil, err
		}
		packets[i].PacketID = scopeGradeDigest(body)
	}
	return packets, leftover, nil
}

type scopeGradeInventory struct {
	works      map[string]ScopeGradeWork
	hunks      map[string]ScopeGradeHunk
	findings   map[string]bool
	mechanisms map[string]bool
}

func (i scopeGradeInventory) ids() []string {
	var ids []string
	for id := range i.works {
		ids = append(ids, id)
	}
	for id := range i.hunks {
		ids = append(ids, id)
	}
	for id := range i.findings {
		ids = append(ids, id)
	}
	for id := range i.mechanisms {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	return slices.Compact(ids)
}

func inspectScopeGradeInput(input ScopeGradeInput) (scopeGradeInventory, error) {
	inventory := scopeGradeInventory{map[string]ScopeGradeWork{}, map[string]ScopeGradeHunk{}, map[string]bool{}, map[string]bool{}}
	var problems []string
	var unresolved []string
	inputProblem := func(problem, id string) {
		problems = append(problems, problem)
		if id != "" {
			unresolved = append(unresolved, id)
		}
	}
	if strings.TrimSpace(input.PersonRequest) == "" || !utf8.ValidString(input.PersonRequest) {
		inputProblem("original person request is missing or invalid UTF-8", "personRequest")
	}
	if input.Head == "" || input.Checkpoint == "" {
		inputProblem("scope grader requires a reviewed head and checkpoint", "")
	}
	baseline := map[string]bool{}
	for _, row := range input.Baseline {
		if row.ID == "" || strings.TrimSpace(row.Text) == "" || baseline[row.ID] {
			inputProblem("invalid baseline row", row.ID)
		}
		baseline[row.ID] = true
	}
	for _, roster := range [][]ScopeGradeWork{input.Current.Plan, input.Next} {
		seen := map[string]bool{}
		for _, work := range roster {
			if work.ID == "" || seen[work.ID] || strings.TrimSpace(work.Operation) == "" {
				inputProblem("invalid projected work", work.ID)
			}
			seen[work.ID] = true
			inventory.works[work.ID] = work
			for _, failure := range work.FindingIDs {
				if failure == "" {
					inputProblem("empty work finding ID", work.ID)
				}
				inventory.findings[failure] = true
			}
		}
	}
	for _, hunk := range input.Current.Diff {
		_, duplicate := inventory.hunks[hunk.ID]
		if hunk.ID == "" || duplicate || hunk.Path == "" || hunk.Added < 0 || hunk.Deleted < 0 {
			inputProblem("invalid projected hunk", hunk.ID)
		}
		if _, collision := inventory.works[hunk.ID]; collision {
			inputProblem("work and hunk IDs collide", hunk.ID)
		}
		switch hunk.Category {
		case "product", "test", "mock", "mixed", "unknown", "":
		default:
			inputProblem("unknown hunk category", hunk.ID)
		}
		inventory.hunks[hunk.ID] = hunk
	}
	assigned := map[string]bool{}
	for _, mechanism := range input.Mechanisms {
		if mechanism.ID == "" || inventory.mechanisms[mechanism.ID] {
			inputProblem("invalid mechanism ID", mechanism.ID)
		}
		inventory.mechanisms[mechanism.ID] = true
		for _, task := range mechanism.TaskIDs {
			if _, known := inventory.works[task]; !known || assigned[task] {
				inputProblem("unknown or repeatedly assigned work", task)
			}
			assigned[task] = true
		}
		for _, hunk := range mechanism.HunkIDs {
			if _, known := inventory.hunks[hunk]; !known || assigned[hunk] {
				inputProblem("unknown or repeatedly assigned hunk", hunk)
			}
			assigned[hunk] = true
		}
		for _, failure := range mechanism.FailureIDs {
			// A mechanism can carry an observed product failure with no proposed work yet.
			if failure == "" {
				inputProblem("empty mechanism failure ID", mechanism.ID)
			}
			inventory.findings[failure] = true
		}
	}
	for id := range inventory.works {
		if !assigned[id] {
			inputProblem("unassigned work", id)
		}
	}
	for id := range inventory.hunks {
		if !assigned[id] {
			inputProblem("unassigned hunk", id)
		}
	}
	for _, id := range input.UnresolvedIDs {
		if scopeGradeCandidateFault(id) {
			inputProblem("scope candidate unavailable", id)
		}
	}
	if len(problems) != 0 {
		slices.Sort(problems)
		slices.Sort(unresolved)
		return inventory, &scopeGradeInventoryError{strings.Join(slices.Compact(problems), ", "), inventory.ids(), slices.Compact(unresolved)}
	}
	return inventory, nil
}

func projectScopeGradeUnit(input ScopeGradeInput, roster []ScopeGradeMechanism) ScopeGradeInput {
	local := input
	local.UnresolvedIDs = nil
	local.Mechanisms = slices.Clone(roster)
	local.Next, local.Current = []ScopeGradeWork{}, ScopeGradeCurrent{Plan: []ScopeGradeWork{}, Diff: []ScopeGradeHunk{}}
	tasks, hunks := map[string]bool{}, map[string]bool{}
	for _, mechanism := range roster {
		for _, id := range mechanism.TaskIDs {
			tasks[id] = true
		}
		for _, id := range mechanism.HunkIDs {
			hunks[id] = true
		}
	}
	for _, work := range input.Current.Plan {
		if tasks[work.ID] {
			local.Current.Plan = append(local.Current.Plan, work)
		}
	}
	for _, hunk := range input.Current.Diff {
		if hunks[hunk.ID] {
			local.Current.Diff = append(local.Current.Diff, hunk)
		}
	}
	for _, work := range input.Next {
		if tasks[work.ID] {
			local.Next = append(local.Next, work)
		}
	}
	return local
}

// decodeScopeGradeResult validates the actual response bytes before typed use.
func decodeScopeGradeResult(raw []byte) (ScopeGradeResult, error) {
	// The wire form has ScopeGradeResult's fields without its UnmarshalJSON,
	// which calls this decoder.
	type wire ScopeGradeResult
	var result wire
	if len(raw) > scopeGradeResultBytes || !utf8.Valid(raw) {
		return ScopeGradeResult{}, errors.New("scope grader result exceeds byte limit or is not UTF-8")
	}
	keys := json.NewDecoder(bytes.NewReader(raw))
	if err := checkScopeGradeJSONKeys(keys); err != nil {
		return ScopeGradeResult{}, err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return ScopeGradeResult{}, err
	}
	if err := decoder.Decode(new(json.RawMessage)); err != io.EOF {
		return ScopeGradeResult{}, errors.New("expected one scope grader result")
	}
	return ScopeGradeResult(result), nil
}

func checkScopeGradeJSONKeys(decoder *json.Decoder) error {
	token, err := decoder.Token()
	if err != nil {
		return err
	}
	switch token {
	case json.Delim('{'):
		seen := map[string]bool{}
		for decoder.More() {
			key, err := decoder.Token()
			if err != nil {
				return err
			}
			// The typed decoder accepts case-insensitive aliases.
			name := strings.ToLower(key.(string))
			if seen[name] {
				return fmt.Errorf("duplicate JSON key %q", key)
			}
			seen[name] = true
			if err := checkScopeGradeJSONKeys(decoder); err != nil {
				return err
			}
		}
	case json.Delim('['):
		for decoder.More() {
			if err := checkScopeGradeJSONKeys(decoder); err != nil {
				return err
			}
		}
	default:
		return nil
	}
	_, err = decoder.Token()
	return err
}

func scopeGradeLiteralQuote(request, quote string) bool {
	quote = strings.Join(strings.Fields(quote), " ")
	return quote != "" && strings.Contains(strings.Join(strings.Fields(request), " "), quote)
}

func scopeGradeBoundedText(text string) bool {
	return len(text) <= scopeGradeTextBytes && utf8.ValidString(text) && strings.TrimSpace(text) != ""
}

func checkScopeGrade(packet ScopeGradePacket, result ScopeGradeResult) error {
	body, err := json.Marshal(result)
	if err != nil || len(body) > scopeGradeResultBytes {
		return errors.New("scope grader result exceeds byte limit")
	}
	if result.PacketID == "" || result.PacketID != packet.PacketID {
		return errors.New("scope grader result has stale packet ID")
	}
	switch result.Route {
	case "proceed", "redirect", "stop":
	default:
		return fmt.Errorf("invalid scope grader route %q", result.Route)
	}
	if len(result.Gaps) > scopeGradeGaps {
		return errors.New("scope grader result has too many gaps")
	}
	for _, gap := range result.Gaps {
		if !scopeGradeBoundedText(gap) {
			return errors.New("invalid scope grader gap")
		}
	}
	indexed := map[string]bool{}
	for _, baseline := range packet.Baseline {
		indexed[baseline.ID] = true
	}
	mechanisms := map[string]ScopeGradeMechanism{}
	var valid []string
	for _, mechanism := range packet.Mechanisms {
		mechanisms[mechanism.ID] = mechanism
		valid = append(valid, mechanism.ID)
	}
	if missing, extra := scopeGradeRowGaps(packet, result); len(missing)+len(extra) != 0 {
		return fmt.Errorf("scope grader rows must name each mechanism exactly once: no row for %v; unknown or repeated rows %v; valid mechanism IDs %v",
			missing, extra, valid)
	}
	count := 0
	for _, row := range result.Rows {
		mechanism := mechanisms[row.MechanismID]
		if err := checkScopeGradeRow(packet, row, mechanism, indexed); err != nil {
			return fmt.Errorf("scope grader mechanism %s: %w", mechanism.ID, err)
		}
		count += len(row.Attributions)
	}
	if count > scopeGradeAttributions {
		return errors.New("scope grader result has too many attributions")
	}
	if result.Partition == nil {
		if result.Route == "redirect" {
			return errors.New("scope grader redirect lacks work partition")
		}
		return nil
	}
	return checkScopeGradePartition(packet.Next, *result.Partition, packet.UnitCount > 1)
}

func checkScopeGradeRow(packet ScopeGradePacket, row ScopeGradeRow, mechanism ScopeGradeMechanism, indexed map[string]bool) error {
	switch row.Action {
	case "keep":
		if row.Replacement != nil {
			return errors.New("keep cites a replacement")
		}
	case "narrow", "remove":
		replacement := row.Replacement
		if replacement == nil || !scopeGradeBoundedText(replacement.Operation) ||
			!scopeGradeBoundedText(replacement.RetainedBehavior) || !scopeGradeBoundedText(replacement.DirectCheck) {
			return errors.New("replacement requires bounded operation, retained behavior and direct check")
		}
	default:
		return fmt.Errorf("invalid action %q", row.Action)
	}
	if !scopeGradeBoundedText(row.Check) {
		return errors.New("invalid comparison")
	}
	if row.RequestQuote != "" && (!scopeGradeBoundedText(row.RequestQuote) || !scopeGradeLiteralQuote(packet.PersonRequest, row.RequestQuote)) {
		return errors.New("request quote is not a literal citation")
	}
	if err := checkScopeGradeRefs(row.RequirementIDs, func(id string) bool { return indexed[id] }); err != nil {
		return fmt.Errorf("requirements: %w; valid requirement IDs %v", err, slices.Sorted(maps.Keys(indexed)))
	}
	if err := checkScopeGradeRefs(row.UnresolvedFailureIDs, func(id string) bool { return slices.Contains(mechanism.FailureIDs, id) }); err != nil {
		return fmt.Errorf("unresolved failures: %w; valid failure IDs %v", err, mechanism.FailureIDs)
	}
	items := slices.Concat(mechanism.TaskIDs, mechanism.HunkIDs)
	var missing, unexpected []string
	for _, id := range items {
		if _, ok := row.Attributions[id]; !ok {
			missing = append(missing, id)
		}
	}
	for id := range row.Attributions {
		if !slices.Contains(items, id) {
			unexpected = append(unexpected, id)
		}
	}
	if len(missing)+len(unexpected) != 0 {
		slices.Sort(unexpected)
		return fmt.Errorf("attributions must name exactly the mechanism's items %v: missing %v; unexpected %v", items, missing, unexpected)
	}
	for _, class := range row.Attributions {
		switch class {
		case "direct", "indirect", "unsupported", "mixed", "unknown":
		default:
			return fmt.Errorf("invalid attribution %q", class)
		}
	}
	return nil
}

func checkScopeGradeRefs(ids []string, known func(string) bool) error {
	seen := map[string]bool{}
	for _, id := range ids {
		if !known(id) || seen[id] {
			return fmt.Errorf("unknown or duplicate ID %q", id)
		}
		seen[id] = true
	}
	return nil
}

func scopeGradePartitionMembers(work []ScopeGradeWork) map[string][]ScopeGradeWork {
	members := map[string][]ScopeGradeWork{}
	for _, op := range work {
		members[op.ID] = append(members[op.ID], op)
		for _, finding := range op.FindingIDs {
			if finding != op.ID {
				members[finding] = append(members[finding], op)
			}
		}
	}
	return members
}

func scopeGradePartitionAllocation(partition ScopeGradePartition) (map[string]string, error) {
	allocation := map[string]string{}
	for kind, ids := range map[string][]string{"kept": partition.Kept, "replaced": partition.Replaced, "deferred": partition.Deferred} {
		for _, id := range ids {
			if _, seen := allocation[id]; seen {
				return nil, fmt.Errorf("duplicate scope grader partition ID %q", id)
			}
			allocation[id] = kind
		}
	}
	return allocation, nil
}

func checkScopeGradePartition(work []ScopeGradeWork, partition ScopeGradePartition, allowDeferOnly bool) error {
	members := scopeGradePartitionMembers(work)
	allocation, err := scopeGradePartitionAllocation(partition)
	if err != nil {
		return err
	}
	var missing, unknown []string
	for id := range members {
		if _, ok := allocation[id]; !ok {
			missing = append(missing, id)
		}
	}
	for id := range allocation {
		if len(members[id]) == 0 {
			unknown = append(unknown, id)
		}
	}
	if len(missing)+len(unknown) != 0 {
		slices.Sort(missing)
		slices.Sort(unknown)
		return fmt.Errorf("scope grader partition must place each proposed work and finding ID exactly once: missing %v; unknown %v; valid IDs %v",
			missing, unknown, slices.Sorted(maps.Keys(members)))
	}
	replacesWork := slices.ContainsFunc(work, func(op ScopeGradeWork) bool { return allocation[op.ID] == "replaced" })
	if replacesWork {
		if err := checkScopeGradeReplacementText(partition); err != nil {
			return err
		}
	} else {
		defersWork := slices.ContainsFunc(work, func(op ScopeGradeWork) bool { return allocation[op.ID] == "deferred" })
		if !allowDeferOnly || !defersWork || len(partition.Replaced) != 0 || partition.Replacement != "" || partition.DirectCheck != "" {
			return errors.New("scope grader redirect replaces no proposed operation")
		}
	}
	deferrals := map[string]bool{}
	for _, deferred := range partition.Deferrals {
		if !scopeGradeBoundedText(deferred.Reason) || !scopeGradeBoundedText(deferred.Reentry) ||
			allocation[deferred.ID] != "deferred" || deferrals[deferred.ID] {
			return fmt.Errorf("invalid scope grader deferral for %q", deferred.ID)
		}
		blocked := false
		for _, op := range members[deferred.ID] {
			blocked = blocked || slices.Contains(op.BlockedBy, deferred.Prerequisite)
		}
		if !blocked || allocation[deferred.Prerequisite] == "kept" {
			return fmt.Errorf("scope grader deferral for %q lacks a blocked prerequisite", deferred.ID)
		}
		deferrals[deferred.ID] = true
	}
	if len(deferrals) != len(partition.Deferred) {
		return errors.New("scope grader deferral lacks prerequisite, reason or reentry")
	}
	dependencies := map[ScopeGradeDependency]bool{}
	for _, dependency := range partition.Dependencies {
		ops := members[dependency.From]
		if len(ops) != 1 || !slices.Contains(ops[0].BlockedBy, dependency.To) || dependencies[dependency] {
			return fmt.Errorf("scope grader partition invented or repeated dependency %q to %q", dependency.From, dependency.To)
		}
		dependencies[dependency] = true
	}
	return nil
}

// checkScopeGradeReplacementText checks the bounded operation and check, or
// each group's when the partition merges several, and that the groups
// replace exactly the partition's replaced IDs.
func checkScopeGradeReplacementText(partition ScopeGradePartition) error {
	if len(partition.Groups) == 0 {
		if !scopeGradeBoundedText(partition.Replacement) || !scopeGradeBoundedText(partition.DirectCheck) {
			return errors.New("scope grader redirect lacks a bounded replacement and direct check")
		}
		return nil
	}
	var replaced []string
	for _, group := range partition.Groups {
		if len(group.Replaced) == 0 || !scopeGradeBoundedText(group.Replacement) || !scopeGradeBoundedText(group.DirectCheck) {
			return errors.New("scope grader redirect group lacks replaced work, a bounded replacement or a direct check")
		}
		replaced = append(replaced, group.Replaced...)
	}
	slices.Sort(replaced)
	if want := slices.Sorted(slices.Values(partition.Replaced)); !slices.Equal(replaced, want) ||
		partition.Replacement == "" || partition.DirectCheck == "" {
		return errors.New("scope grader redirect groups do not account for the replaced work")
	}
	return nil
}

// scopeGradeReceipt checks the complete aggregate roster against the candidate.
func scopeGradeReceipt(input ScopeGradeInput, packets []ScopeGradePacket, results []ScopeGradeResult) (ScopeGradeReceipt, error) {
	var receipt ScopeGradeReceipt
	expected, err := packScopeGrade(input)
	if err != nil {
		return receipt, err
	}
	if !reflect.DeepEqual(expected, packets) || len(results) != len(expected) {
		return receipt, errors.New("scope grader receipt does not match the complete candidate")
	}
	byPacket := map[string]ScopeGradeResult{}
	for _, result := range results {
		if _, duplicate := byPacket[result.PacketID]; duplicate {
			return receipt, fmt.Errorf("duplicate scope grader unit %q", result.PacketID)
		}
		byPacket[result.PacketID] = result
	}
	receipt = ScopeGradeReceipt{CandidateID: expected[0].CandidateID, Checkpoint: input.Checkpoint, Head: input.Head, Route: "proceed"}
	var parts []*ScopeGradePartition
	outOfScope := 0
	for i, packet := range expected {
		result := byPacket[packet.PacketID]
		if err := checkScopeGrade(packet, result); err != nil {
			return ScopeGradeReceipt{}, err
		}
		receipt.Results = append(receipt.Results, result)
		if result.Route == "stop" {
			// Only an out-of-scope verdict reaches the receipt as a stop
			// (unit settlement turns any other stop into ungraded work).
			// The unit's work is recorded as open and kept as proposed.
			outOfScope++
			for _, m := range expected[i].Mechanisms {
				receipt.Open = append(receipt.Open, ScopeGradeUngraded{ID: m.ID,
					Reason: "the grader found this work outside the request: " + strings.Join(result.Gaps, " / ")})
			}
			parts = append(parts, nil)
			continue
		}
		parts = append(parts, result.Partition)
	}
	measureScopeGrade(input, &receipt)
	receipt.Ungraded = scopeGradeProjectionUngraded(input)
	if _, leftover, err := packScopeGradeAll(input); err == nil {
		for _, id := range leftover {
			receipt.Ungraded = append(receipt.Ungraded, ScopeGradeUngraded{ID: id, Reason: "too large for one grader packet even alone; kept as proposed, ungraded"})
		}
	}
	// The one stop scope grading causes: nothing in the work is in scope.
	if outOfScope == len(expected) {
		receipt.Route, receipt.Open = "stop", nil
		return receipt, nil
	}
	partition, err := mergeScopeGradePartitions(expected, parts, input.Next)
	if err != nil {
		// Units whose partitions cannot be merged leave the candidate as it
		// stands: what each asked is recorded as open, and the grade
		// proceeds (sw-cl86).
		for _, part := range parts {
			receipt.Open = append(receipt.Open, scopeGradeBudgetOpen(part, "the units' partitions could not be merged ("+err.Error()+")")...)
		}
		return receipt, nil
	}
	if partition != nil {
		receipt.Route, receipt.Partition = "redirect", partition
		return receipt, nil
	}
	// A row that narrows or removes its mechanism under a proceed is kept
	// as proposed and shown: the partition decides, the row is advice
	// (sw-cl86).
	for _, result := range receipt.Results {
		for _, row := range result.Rows {
			if (row.Action == "narrow" || row.Action == "remove") && row.Replacement != nil {
				receipt.Open = append(receipt.Open, ScopeGradeUngraded{ID: row.MechanismID, Reason: "kept as proposed; the grader suggested to " +
					row.Action + " it: " + row.Replacement.Operation + " (keeps: " + row.Replacement.RetainedBehavior + "; check: " + row.Replacement.DirectCheck + ")"})
			}
		}
	}
	return receipt, nil
}

func mergeScopeGradePartitions(packets []ScopeGradePacket, parts []*ScopeGradePartition, work []ScopeGradeWork) (*ScopeGradePartition, error) {
	// Each unit grades its own packet, so units that replace different work
	// bring their own operation and check. Merge them per unit; only the same
	// replaced ID with a different operation is a disagreement.
	var merged *ScopeGradePartition
	var groups []ScopeGradeReplacementGroup
	replacedBy := map[string]int{}
	hasRedirect := false
	for _, partition := range parts {
		if partition == nil {
			continue
		}
		hasRedirect = true
		if partition.Replacement == "" {
			continue
		}
		index := slices.IndexFunc(groups, func(g ScopeGradeReplacementGroup) bool {
			return g.Replacement == partition.Replacement && g.DirectCheck == partition.DirectCheck
		})
		if index < 0 {
			index = len(groups)
			groups = append(groups, ScopeGradeReplacementGroup{Replacement: partition.Replacement, DirectCheck: partition.DirectCheck})
		}
		for _, id := range partition.Replaced {
			if prior, seen := replacedBy[id]; seen && prior != index {
				return nil, fmt.Errorf("scope grader units propose different replacements for %q", id)
			}
			if _, seen := replacedBy[id]; !seen {
				replacedBy[id] = index
				groups[index].Replaced = append(groups[index].Replaced, id)
			}
		}
	}
	switch {
	case len(groups) == 1:
		merged = &ScopeGradePartition{Replacement: groups[0].Replacement, DirectCheck: groups[0].DirectCheck}
	case len(groups) > 1:
		merged = &ScopeGradePartition{Groups: groups}
		var replacements, checks []string
		for i := range groups {
			slices.Sort(groups[i].Replaced)
			ids := strings.Join(groups[i].Replaced, ", ")
			replacements = append(replacements, "Replace "+ids+": "+groups[i].Replacement)
			checks = append(checks, "For "+ids+": "+groups[i].DirectCheck)
		}
		merged.Replacement, merged.DirectCheck = strings.Join(replacements, "\n"), strings.Join(checks, "\n")
	}
	if merged == nil {
		if hasRedirect {
			return nil, errors.New("scope grader redirect replaces no proposed operation across the candidate")
		}
		return nil, nil
	}
	allocation := map[string]string{}
	deferrals := map[string]ScopeGradeDeferral{}
	operations := map[string]bool{}
	for _, op := range work {
		operations[op.ID] = true
	}
	for i, partition := range parts {
		if partition == nil {
			partition = &ScopeGradePartition{}
			for id := range scopeGradePartitionMembers(packets[i].Next) {
				partition.Kept = append(partition.Kept, id)
			}
		}
		members, err := scopeGradePartitionAllocation(*partition)
		if err != nil {
			return nil, err
		}
		for id, class := range members {
			if prior, seen := allocation[id]; seen && prior != class {
				// A finding carried by work in several packets stays covered
				// whether a unit keeps it or takes it into its replacement;
				// the replacement owns it. Any other split is a disagreement.
				pair := []string{prior, class}
				if operations[id] || !slices.Contains(pair, "kept") || !slices.Contains(pair, "replaced") {
					return nil, fmt.Errorf("scope grader units disagree on partition ID %q", id)
				}
				class = "replaced"
			}
			allocation[id] = class
		}
		for _, deferral := range partition.Deferrals {
			if prior, seen := deferrals[deferral.ID]; seen && prior != deferral {
				return nil, fmt.Errorf("scope grader units disagree on deferral %q", deferral.ID)
			}
			deferrals[deferral.ID] = deferral
		}
	}
	for id, class := range allocation {
		switch class {
		case "kept":
			merged.Kept = append(merged.Kept, id)
		case "replaced":
			merged.Replaced = append(merged.Replaced, id)
		case "deferred":
			merged.Deferred = append(merged.Deferred, id)
			merged.Deferrals = append(merged.Deferrals, deferrals[id])
		}
	}
	for _, op := range work {
		if allocation[op.ID] != "kept" {
			continue
		}
		for _, prerequisite := range op.BlockedBy {
			if class := allocation[prerequisite]; class == "replaced" || class == "deferred" {
				return nil, fmt.Errorf("scope grader partition leaves %q without prerequisite %q", op.ID, prerequisite)
			}
			merged.Dependencies = append(merged.Dependencies, ScopeGradeDependency{From: op.ID, To: prerequisite})
		}
	}
	slices.Sort(merged.Kept)
	slices.Sort(merged.Replaced)
	slices.Sort(merged.Deferred)
	sort.Slice(merged.Deferrals, func(i, j int) bool { return merged.Deferrals[i].ID < merged.Deferrals[j].ID })
	if err := checkScopeGradePartition(work, *merged, false); err != nil {
		return nil, err
	}
	return merged, nil
}

func measureScopeGrade(input ScopeGradeInput, receipt *ScopeGradeReceipt) {
	classes := map[string]string{}
	for _, result := range receipt.Results {
		for _, row := range result.Rows {
			for id, class := range row.Attributions {
				classes[id] = string(class)
			}
		}
	}
	tasks := map[string]string{}
	for _, work := range append(slices.Clone(input.Current.Plan), input.Next...) {
		id := work.TaskID
		if id == "" {
			id = work.ID
		}
		class := classes[work.ID]
		if prior, seen := tasks[id]; seen && prior != class {
			class = "mixed"
		}
		tasks[id] = class
	}
	for _, class := range tasks {
		receipt.Traceability.Tasks.add(class, 1)
	}
	receipt.Traceability.LinesAvailable = !strings.HasPrefix(input.Checkpoint, "design") && len(input.Current.Diff) > 0
	if !receipt.Traceability.LinesAvailable {
		return
	}
	for _, hunk := range input.Current.Diff {
		receipt.Traceability.Lines.add(classes[hunk.ID], hunk.Added+hunk.Deleted)
		lines := &receipt.Growth.Unknown
		switch hunk.Category {
		case "product":
			lines = &receipt.Growth.Product
		case "test":
			lines = &receipt.Growth.Test
		case "mock":
			lines = &receipt.Growth.Mock
		case "mixed":
			lines = &receipt.Growth.Mixed
		}
		lines.Added += hunk.Added
		lines.Deleted += hunk.Deleted
	}
	if product := receipt.Growth.Product.Added; product > 0 {
		ratio := float64(receipt.Growth.Test.Added+receipt.Growth.Mock.Added) / float64(product)
		receipt.Growth.TestMockToProductAddedRatio = &ratio
	}
}

func (counts *ScopeGradeCounts) add(class string, count int) {
	counts.Total += count
	switch class {
	case "direct":
		counts.Direct += count
	case "indirect":
		counts.Indirect += count
	case "unsupported":
		counts.Unsupported += count
	default:
		counts.MixedUnknown += count
	}
}

// scopeGradeRowGaps is the mechanisms with no row and the rows that name no
// mechanism of the packet or repeat one.
func scopeGradeRowGaps(packet ScopeGradePacket, result ScopeGradeResult) (missing, extra []string) {
	seen := map[string]bool{}
	known := map[string]bool{}
	for _, mechanism := range packet.Mechanisms {
		known[mechanism.ID] = true
	}
	for _, row := range result.Rows {
		if !known[row.MechanismID] || seen[row.MechanismID] {
			extra = append(extra, row.MechanismID)
		}
		seen[row.MechanismID] = true
	}
	for _, mechanism := range packet.Mechanisms {
		if !seen[mechanism.ID] {
			missing = append(missing, mechanism.ID)
		}
	}
	return missing, extra
}

// salvageScopeGrade completes a grader answer that still leaves items
// unmapped after its one re-ask. Valid rows stand. A mechanism with no row is
// kept with its items unknown; an attribution outside the mechanism or with an
// invalid class is dropped and a missing one is unknown; requirement and
// failure IDs the packet does not offer are dropped; partition IDs outside the
// proposed work are dropped and missing ones are kept. Each completed item is
// returned as ungraded with its reason. Form faults other than mapping (route,
// action, replacement text) are left for the checker to refuse.
func salvageScopeGrade(packet ScopeGradePacket, result ScopeGradeResult) (ScopeGradeResult, []ScopeGradeUngraded) {
	var ungraded []ScopeGradeUngraded
	note := func(id, reason string) { ungraded = append(ungraded, ScopeGradeUngraded{ID: id, Reason: reason}) }
	indexed := map[string]bool{}
	for _, baseline := range packet.Baseline {
		indexed[baseline.ID] = true
	}
	byID := map[string]ScopeGradeRow{}
	for _, row := range result.Rows {
		if _, seen := byID[row.MechanismID]; !seen {
			byID[row.MechanismID] = row
		}
	}
	out := result
	out.Rows = make([]ScopeGradeRow, 0, len(packet.Mechanisms))
	for _, mechanism := range packet.Mechanisms {
		items := slices.Concat(mechanism.TaskIDs, mechanism.HunkIDs)
		row, found := byID[mechanism.ID]
		if !found {
			row = ScopeGradeRow{MechanismID: mechanism.ID, Action: "keep",
				Check: "ungraded: the grader returned no row for this mechanism", RequirementIDs: []string{}, UnresolvedFailureIDs: []string{}}
			note(mechanism.ID, "the grader returned no row for this mechanism after one re-ask; kept")
		}
		keep := func(ids []string, ok func(string) bool, what string) []string {
			kept := []string{}
			for _, id := range ids {
				if ok(id) && !slices.Contains(kept, id) {
					kept = append(kept, id)
				} else {
					note(mechanism.ID, fmt.Sprintf("the grader cited %s %q, which the packet does not offer; dropped", what, id))
				}
			}
			return kept
		}
		row.RequirementIDs = keep(row.RequirementIDs, func(id string) bool { return indexed[id] }, "requirement")
		row.UnresolvedFailureIDs = keep(row.UnresolvedFailureIDs, func(id string) bool { return slices.Contains(mechanism.FailureIDs, id) }, "failure")
		attributions := make(map[string]ScopeAttribution, len(items))
		for _, id := range items {
			class, ok := row.Attributions[id]
			switch class {
			case "direct", "indirect", "unsupported", "mixed", "unknown":
			default:
				if found {
					reason := "the grader did not attribute this item after one re-ask; recorded as unknown"
					if ok {
						reason = fmt.Sprintf("the grader gave invalid attribution %q after one re-ask; recorded as unknown", class)
					}
					note(id, reason)
				}
				class = "unknown"
			}
			attributions[id] = class
		}
		row.Attributions = attributions
		out.Rows = append(out.Rows, row)
	}
	if result.Partition != nil {
		partition := *result.Partition
		members := scopeGradePartitionMembers(packet.Next)
		placed := map[string]bool{}
		filter := func(ids []string) []string {
			var kept []string
			for _, id := range ids {
				if len(members[id]) != 0 && !placed[id] {
					placed[id] = true
					kept = append(kept, id)
				} else if len(members[id]) == 0 {
					note(id, "the grader placed an ID the proposal does not hold in its partition; dropped")
				}
			}
			return kept
		}
		partition.Kept, partition.Replaced, partition.Deferred = filter(partition.Kept), filter(partition.Replaced), filter(partition.Deferred)
		partition.Deferrals = slices.DeleteFunc(slices.Clone(partition.Deferrals), func(d ScopeGradeDeferral) bool { return len(members[d.ID]) == 0 })
		partition.Dependencies = slices.DeleteFunc(slices.Clone(partition.Dependencies), func(d ScopeGradeDependency) bool { return len(members[d.From]) == 0 })
		for _, id := range slices.Sorted(maps.Keys(members)) {
			if !placed[id] {
				partition.Kept = append(partition.Kept, id)
				note(id, "the grader's partition omitted this ID after one re-ask; kept")
			}
		}
		out.Partition = &partition
	}
	return out, ungraded
}

// normalizeScopeGrade reads a partition that changes nothing as what it
// means: keep-only is a proceed, and defer-only (in a single unit) proceeds
// with the deferrals recorded as open (sw-cl86).
func normalizeScopeGrade(packet ScopeGradePacket, result ScopeGradeResult) (ScopeGradeResult, []ScopeGradeUngraded) {
	p := result.Partition
	if result.Route != "redirect" || p == nil || len(p.Replaced) != 0 {
		return result, nil
	}
	if len(p.Deferred) != 0 && packet.UnitCount > 1 {
		return result, nil // a unit's deferrals merge with the others' replacements
	}
	open := scopeGradeBudgetOpen(p, "the grade only deferred work")
	result.Route, result.Partition = "proceed", nil
	return result, open
}

// settleScopeGrade turns what the one re-ask still left unusable into a
// usable unit result: unmapped IDs as salvage records them, a stop that
// reports missing evidence as ungraded work, and any other form fault as a
// keep of every mechanism, each with its reason. A run never stops on a
// unit's form (sw-cl86).
func settleScopeGrade(packet ScopeGradePacket, result ScopeGradeResult) (ScopeGradeResult, []ScopeGradeUngraded, []ScopeGradeUngraded) {
	result, open := normalizeScopeGrade(packet, result)
	if checkScopeGrade(packet, result) == nil && (result.Route != "stop" || result.OutOfScope) {
		return result, nil, open
	}
	salvaged, ungraded := salvageScopeGrade(packet, result)
	salvaged, more := normalizeScopeGrade(packet, salvaged)
	open = append(open, more...)
	if salvaged.Route == "stop" && !salvaged.OutOfScope {
		for _, m := range packet.Mechanisms {
			ungraded = append(ungraded, ScopeGradeUngraded{ID: m.ID, Reason: "the grader could not judge it after one re-ask: " + strings.Join(salvaged.Gaps, " / ")})
		}
		salvaged.Route, salvaged.Partition = "proceed", nil
	}
	if err := checkScopeGrade(packet, salvaged); err != nil {
		fallback, why := unitScopeGradeFallback(packet, "the grader's answer stayed invalid after one re-ask: "+err.Error())
		return fallback, append(ungraded, why...), open
	}
	return salvaged, ungraded, open
}

// unitScopeGradeFallback keeps every mechanism of a unit the grader did not
// grade, recording each as ungraded with the reason.
func unitScopeGradeFallback(packet ScopeGradePacket, reason string) (ScopeGradeResult, []ScopeGradeUngraded) {
	out := ScopeGradeResult{PacketID: packet.PacketID, Route: "proceed", Gaps: []string{}, Rows: []ScopeGradeRow{}}
	var ungraded []ScopeGradeUngraded
	for _, m := range packet.Mechanisms {
		attributions := map[string]ScopeAttribution{}
		for _, id := range slices.Concat(m.TaskIDs, m.HunkIDs) {
			attributions[id] = "unknown"
		}
		out.Rows = append(out.Rows, ScopeGradeRow{MechanismID: m.ID, Action: "keep", Check: "ungraded: kept as proposed",
			RequirementIDs: []string{}, UnresolvedFailureIDs: []string{}, Attributions: attributions})
		ungraded = append(ungraded, ScopeGradeUngraded{ID: m.ID, Reason: reason})
	}
	return out, ungraded
}
