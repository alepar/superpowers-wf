package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func scopeContractInput() ScopeGradeInput {
	return ScopeGradeInput{
		Checkpoint: "design-handoff", Head: "head",
		PersonRequest: "Keep the story.\nThe Kettle\ncan serve as fuel.  ",
		Baseline:      []ScopeGradeBaseline{{ID: "B1", Text: "Keep the story."}},
		Current: ScopeGradeCurrent{Diff: []ScopeGradeHunk{
			{ID: "h", Path: "kettle.go", Added: 4, Deleted: 2, Category: "product"},
			{ID: "test", Path: "kettle_test.go", Added: 6, Deleted: 1, Category: "test"},
		}},
		Next: []ScopeGradeWork{{ID: "story", TaskID: "T1", Operation: "Write the story.", FindingIDs: []string{"f"}}, {ID: "stall", TaskID: "T1", Operation: "Add a stall adapter."}},
		Mechanisms: []ScopeGradeMechanism{
			{ID: "b", TaskIDs: []string{"stall"}, HunkIDs: []string{"test"}},
			{ID: "a", TaskIDs: []string{"story"}, HunkIDs: []string{"h"}, FailureIDs: []string{"f"}},
		},
	}
}

func scopeContractResult(packet ScopeGradePacket) ScopeGradeResult {
	return ScopeGradeResult{
		PacketID: packet.PacketID, Route: "redirect",
		Rows: []ScopeGradeRow{
			{MechanismID: "a", Action: "keep", RequestQuote: "The Kettle  can serve as fuel.", Check: "Read the scene.", Attributions: map[string]ScopeAttribution{"story": "direct", "h": "direct"}},
			{MechanismID: "b", Action: "narrow", Check: "Use a finite delay.", Attributions: map[string]ScopeAttribution{"stall": "unsupported", "test": "mixed"},
				Replacement: &ScopeGradeReplacement{Operation: "Remove the adapter.", RetainedBehavior: "Preserve timing.", DirectCheck: "Run playback."}},
		},
		Partition: &ScopeGradePartition{Kept: []string{"story", "f"}, Replaced: []string{"stall"}, Replacement: "Remove the adapter.", DirectCheck: "Run playback."},
	}
}

func TestPackScopeGradePreservesExactRequestAndBounds(t *testing.T) {
	t.Parallel()
	in := scopeContractInput()
	packets, err := packScopeGrade(in)
	if err != nil || len(packets) != 1 {
		t.Fatalf("pack = %v, %v", packets, err)
	}
	packet := packets[0]
	if packet.PersonRequest != in.PersonRequest || packet.Mechanisms[0].ID != "a" || packet.PacketID == "" || packet.CandidateID == "" {
		t.Fatalf("unexpected canonical packet: %+v", packet)
	}
	if in.Mechanisms[0].ID != "b" {
		t.Fatal("packing mutated caller's inventory")
	}
	in.Mechanisms[0], in.Mechanisms[1] = in.Mechanisms[1], in.Mechanisms[0]
	again, err := packScopeGrade(in)
	if err != nil || !reflect.DeepEqual(packets, again) {
		t.Fatalf("stable inventory changed on reorder: %+v, %v", again, err)
	}
	in.PersonRequest += "\n"
	changed, err := packScopeGrade(in)
	if err != nil || changed[0].CandidateID == packet.CandidateID {
		t.Fatal("changed exact wording/whitespace reused the candidate digest")
	}
	in.PersonRequest = strings.Repeat("界", 11_000)
	if partial, err := packScopeGrade(in); err == nil || len(partial) != 0 {
		t.Fatalf("accepted oversized UTF-8 packet: %d units, %v", len(partial), err)
	}
}

// An unprojected item survives the workflow input round trip, never blocks
// packing, and is recorded as ungraded on the receipt. A candidate fault
// still refuses the candidate.
func TestScopeGradeRecordsUnresolvedProjectionAfterWorkflowInputRoundTrip(t *testing.T) {
	t.Parallel()
	in := scopeContractInput()
	in.UnresolvedIDs = []string{"a-redacted-hunk", "h"}
	raw, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ScopeGradeInput
	if err := json.Unmarshal(raw, &decoded); err != nil {
		t.Fatal(err)
	}
	packets, err := packScopeGrade(decoded)
	if err != nil || len(packets) == 0 {
		t.Fatalf("unprojected item blocked packing: %+v, %v", packets, err)
	}
	ungraded := scopeGradeProjectionUngraded(decoded)
	want := []ScopeGradeUngraded{
		{ID: "a-redacted-hunk", Reason: "candidate evidence could not be projected for the grader"},
		{ID: "h", Reason: "projection incomplete: graded on the part that could be projected"},
	}
	if !reflect.DeepEqual(ungraded, want) {
		t.Fatalf("ungraded = %+v, want %+v", ungraded, want)
	}
	for _, fault := range []string{scopeFaultDesignGraph, scopeFaultPrefix + "proposed edit changes the accepted launch baseline"} {
		decoded.UnresolvedIDs = []string{fault}
		if packets, err := packScopeGrade(decoded); err == nil || len(packets) != 0 || !strings.Contains(err.Error(), fault) {
			t.Fatalf("candidate fault %q released packets: %+v, %v", fault, packets, err)
		}
	}
}

func TestPackScopeGradeNeverReturnsAPartialRoster(t *testing.T) {
	t.Parallel()
	in := ScopeGradeInput{Checkpoint: "repair", Head: "head", PersonRequest: "Bound the replacement."}
	for i := range 97 {
		id := fmt.Sprintf("op-%03d", i)
		in.Next = append(in.Next, ScopeGradeWork{ID: id, Operation: "Repair."})
		in.Mechanisms = append(in.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
	}
	// A roster past the old eight-packet cap splits into as many packets as
	// it needs, never a partial roster and never a refusal (sw-a7zp).
	all, err := packScopeGrade(in)
	held := 0
	for _, p := range all {
		held += len(p.Mechanisms)
	}
	if err != nil || len(all) != 9 || held != 97 {
		t.Fatalf("oversized roster: %d units holding %d of 97, %v", len(all), held, err)
	}
	in.Next, in.Mechanisms = in.Next[:13], in.Mechanisms[:13]
	packets, err := packScopeGrade(in)
	if err != nil || len(packets) != 2 || len(packets[0].Mechanisms) != 12 || len(packets[1].Mechanisms) != 1 {
		t.Fatalf("did not split at mechanism bound: %+v, %v", packets, err)
	}
	if _, err := scopeGradeReceipt(in, packets[:1], nil); err == nil {
		t.Fatal("accepted a missing grading unit")
	}
}

func TestScopeGradeReceiptUsesProposedWorkPartition(t *testing.T) {
	t.Parallel()
	in := scopeContractInput()
	packets, err := packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	result := scopeContractResult(packets[0])
	receipt, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{result})
	if err != nil || receipt.Route != "redirect" || !reflect.DeepEqual(receipt.Partition.Kept, []string{"f", "story"}) {
		t.Fatalf("got receipt %+v, %v", receipt, err)
	}
	if receipt.Traceability.Tasks.MixedUnknown != 1 || receipt.Traceability.Tasks.Total != 1 || receipt.Traceability.LinesAvailable {
		t.Fatalf("task traceability and design unavailable lines: %+v", receipt.Traceability)
	}
	in.Checkpoint = "integrated-review"
	packets, err = packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	result = scopeContractResult(packets[0])
	receipt, err = scopeGradeReceipt(in, packets, []ScopeGradeResult{result})
	if err != nil || !receipt.Traceability.LinesAvailable || receipt.Traceability.Lines.Direct != 6 || receipt.Traceability.Lines.Total != 13 ||
		receipt.Growth.Product.Added != 4 || receipt.Growth.Test.Deleted != 1 || receipt.Growth.TestMockToProductAddedRatio == nil || *receipt.Growth.TestMockToProductAddedRatio != 1.5 {
		t.Fatalf("changed-line measurements: %+v, %v", receipt, err)
	}
	result.Route = "proceed"
	receipt, err = scopeGradeReceipt(in, packets, []ScopeGradeResult{result})
	if err != nil || receipt.Route != "redirect" {
		t.Fatalf("proposed replacement lost to the top-level label: %+v, %v", receipt, err)
	}
	result.Partition = nil
	receipt, err = scopeGradeReceipt(in, packets, []ScopeGradeResult{result})
	if err != nil || receipt.Route != "proceed" {
		t.Fatalf("row label alone redirected the work: %+v, %v", receipt, err)
	}
}

func TestScopeGradeRedirectRequiresAReplacedProposedOperation(t *testing.T) {
	t.Parallel()
	in := scopeContractInput()
	packets, err := packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	result := scopeContractResult(packets[0])
	result.Partition.Kept = []string{"story", "stall"}
	result.Partition.Replaced = []string{"f"}
	if _, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{result}); err == nil {
		t.Error("accepted redirect that replaced a finding alias while keeping both proposed operations")
	}

	result = scopeContractResult(packets[0])
	result.Rows[1].Action = "keep"
	result.Rows[1].Replacement = nil
	if receipt, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{result}); err != nil || receipt.Route != "redirect" {
		t.Fatalf("actual operation replacement did not redirect independently of diagnostic labels: %+v, %v", receipt, err)
	}

	in.Current.Plan, in.Next = in.Next, nil
	packets, err = packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	result = scopeContractResult(packets[0])
	result.Partition.Kept = nil
	result.Partition.Replaced = nil
	if _, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{result}); err == nil {
		t.Fatal("accepted redirect with no proposed operations")
	}
}

func TestScopeGradeMergesDeferredConsumerWithCrossUnitReplacement(t *testing.T) {
	t.Parallel()
	in := ScopeGradeInput{Checkpoint: "repair", Head: "head", PersonRequest: "Keep the work that can run."}
	for i := range 13 {
		id := fmt.Sprintf("op-%02d", i)
		in.Next = append(in.Next, ScopeGradeWork{ID: id, Operation: "Repair."})
		in.Mechanisms = append(in.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
	}
	in.Next[12].BlockedBy = []string{"op-00"}
	packets, err := packScopeGrade(in)
	if err != nil || len(packets) != 2 {
		t.Fatalf("expected two packets, got %d: %v", len(packets), err)
	}
	var results []ScopeGradeResult
	for _, packet := range packets {
		result := ScopeGradeResult{PacketID: packet.PacketID, Route: "redirect", Partition: &ScopeGradePartition{}}
		for _, op := range packet.Next {
			result.Rows = append(result.Rows, ScopeGradeRow{MechanismID: op.ID, Action: "keep", Check: "Direct check.", Attributions: map[string]ScopeAttribution{op.ID: "direct"}})
			switch op.ID {
			case "op-00":
				result.Partition.Replaced = []string{op.ID}
				result.Partition.Replacement = "Replace the producer."
				result.Partition.DirectCheck = "Run the original check."
			case "op-12":
				result.Partition.Deferred = []string{op.ID}
				result.Partition.Deferrals = []ScopeGradeDeferral{
					{ID: op.ID, Prerequisite: "op-00", Reason: "The producer must run first.", Reentry: "After replacement."},
				}
			default:
				result.Partition.Kept = append(result.Partition.Kept, op.ID)
			}
		}
		results = append(results, result)
	}
	receipt, err := scopeGradeReceipt(in, packets, results)
	if err != nil {
		t.Fatalf("cross-unit dependency closure was rejected: %v", err)
	}
	if receipt.Route != "redirect" ||
		!reflect.DeepEqual(receipt.Partition.Replaced, []string{"op-00"}) ||
		!reflect.DeepEqual(receipt.Partition.Deferred, []string{"op-12"}) ||
		receipt.Partition.Replacement != "Replace the producer." || len(receipt.Partition.Kept) != 11 {
		t.Fatalf("unexpected merged partition: %+v", receipt.Partition)
	}

	// An aggregate that replaces nothing cannot redirect: the candidate
	// proceeds as it stands, and the deferral is recorded as open (sw-cl86).
	results[0].Route = "proceed"
	results[0].Partition = nil
	if receipt, err := scopeGradeReceipt(in, packets, results); err != nil || receipt.Route != "proceed" || receipt.Partition != nil ||
		!slices.ContainsFunc(receipt.Open, func(u ScopeGradeUngraded) bool { return u.ID == "op-12" }) {
		t.Fatalf("an aggregate redirect with no replaced proposed operation = %+v, %v; want proceed with op-12 open", receipt, err)
	}

	// Both outcomes are still unsafe when the same deferral is the entire candidate.
	single := in
	single.Next, single.Mechanisms = in.Next[12:], in.Mechanisms[12:]
	singlePackets, err := packScopeGrade(single)
	if err != nil || len(singlePackets) != 1 {
		t.Fatalf("expected one packet, got %d: %v", len(singlePackets), err)
	}
	singleResult := results[1]
	singleResult.PacketID = singlePackets[0].PacketID
	if _, err := scopeGradeReceipt(single, singlePackets, []ScopeGradeResult{singleResult}); err == nil {
		t.Fatal("accepted a defer-only redirect for a single-unit candidate")
	}
}

// Two units each narrow a different task with their own operation and check,
// as independent graders do. The merge keeps one group per unit.
func TestScopeGradeMergesDistinctReplacementsPerUnit(t *testing.T) {
	t.Parallel()
	in := ScopeGradeInput{Checkpoint: "CoverageApply", Head: "head", PersonRequest: "Narrow the verification and grading tasks."}
	for i := range 13 {
		id := fmt.Sprintf("update-task:epic.%02d", i)
		in.Next = append(in.Next, ScopeGradeWork{ID: id, Operation: "Update task."})
		in.Mechanisms = append(in.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
	}
	verify, grading := in.Next[12].ID, in.Next[0].ID
	// R28 is carried by work in both packets: one unit keeps it, the other replaces it.
	in.Next[12].FindingIDs, in.Mechanisms[12].FailureIDs = []string{"R13", "R16", "R28"}, []string{"R13", "R16", "R28"}
	in.Next[0].FindingIDs, in.Mechanisms[0].FailureIDs = []string{"R9", "R11", "R28"}, []string{"R9", "R11", "R28"}
	packets, err := packScopeGrade(in)
	if err != nil || len(packets) != 2 {
		t.Fatalf("expected two packets, got %d: %v", len(packets), err)
	}
	replacement := map[string][3]string{
		grading: {"Apply the floor through claim-level confirmation.", "Run the grading task against both judge forms.", ""},
		verify:  {"Keep integrated scout and consumer verification.", "Trace the three positive examples.", ""},
	}
	results := make([]ScopeGradeResult, len(packets))
	for i, packet := range packets {
		result := ScopeGradeResult{PacketID: packet.PacketID, Route: "redirect", Partition: &ScopeGradePartition{}}
		for _, op := range packet.Next {
			row := ScopeGradeRow{MechanismID: op.ID, Action: "keep", Check: "Direct check.", Attributions: map[string]ScopeAttribution{op.ID: "direct"}}
			r, narrows := replacement[op.ID]
			switch {
			case narrows && op.ID == grading:
				row.Action, row.UnresolvedFailureIDs = "narrow", op.FindingIDs
				row.Replacement = &ScopeGradeReplacement{Operation: r[0], RetainedBehavior: "Keep exceptions.", DirectCheck: r[1]}
				result.Partition.Replaced = append([]string{op.ID}, op.FindingIDs...)
				result.Partition.Replacement, result.Partition.DirectCheck = r[0], r[1]
			case narrows:
				// The verification unit replaces the task but keeps its findings.
				row.Action, row.UnresolvedFailureIDs = "narrow", op.FindingIDs
				row.Replacement = &ScopeGradeReplacement{Operation: r[0], RetainedBehavior: "Keep the roster control.", DirectCheck: r[1]}
				result.Partition.Replaced = []string{op.ID}
				result.Partition.Kept = append(result.Partition.Kept, op.FindingIDs...)
				result.Partition.Replacement, result.Partition.DirectCheck = r[0], r[1]
			default:
				result.Partition.Kept = append(result.Partition.Kept, op.ID)
			}
			result.Rows = append(result.Rows, row)
		}
		results[i] = result
	}
	receipt, err := scopeGradeReceipt(in, packets, results)
	if err != nil {
		t.Fatalf("distinct per-unit replacements were rejected: %v", err)
	}
	p := receipt.Partition
	if receipt.Route != "redirect" || p == nil || len(p.Groups) != 2 || scopeGradeReplacements(p) != 2 ||
		!reflect.DeepEqual(p.Replaced, []string{"R11", "R28", "R9", grading, verify}) ||
		!reflect.DeepEqual(p.Kept[:2], []string{"R13", "R16"}) {
		t.Fatalf("unexpected merged partition: %+v", p)
	}
	for _, group := range p.Groups {
		want := replacement[group.Replaced[len(group.Replaced)-1]]
		if group.Replacement != want[0] || group.DirectCheck != want[1] ||
			!strings.Contains(p.Replacement, want[0]) || !strings.Contains(p.DirectCheck, want[1]) {
			t.Fatalf("group lost its own operation or check: %+v", group)
		}
	}

	// The same replaced ID with two different operations is still a disagreement.
	shared := []ScopeGradeWork{{ID: "a", Operation: "Update."}, {ID: "b", Operation: "Update.", FindingIDs: []string{"F"}}}
	clash := []*ScopeGradePartition{
		{Replaced: []string{"F"}, Kept: []string{"a"}, Replacement: "First.", DirectCheck: "Check one."},
		{Replaced: []string{"F", "b"}, Replacement: "Second.", DirectCheck: "Check two."},
	}
	clashPackets := []ScopeGradePacket{{ScopeGradeInput: ScopeGradeInput{Next: shared[:1]}}, {ScopeGradeInput: ScopeGradeInput{Next: shared[1:]}}}
	if _, err := mergeScopeGradePartitions(clashPackets, clash, shared); err == nil ||
		!strings.Contains(err.Error(), `different replacements for "F"`) {
		t.Fatalf("accepted two operations for the same replaced ID: %v", err)
	}
	clash = []*ScopeGradePartition{
		{Replaced: []string{"a"}, Kept: []string{"F"}, Replacement: "First.", DirectCheck: "Check one."},
		{Kept: []string{"a", "F"}, Replaced: []string{"b"}, Replacement: "Second.", DirectCheck: "Check two."},
	}
	if _, err := mergeScopeGradePartitions(clashPackets, clash, shared); err == nil ||
		!strings.Contains(err.Error(), `disagree on partition ID "a"`) {
		t.Fatalf("accepted one operation both kept and replaced: %v", err)
	}

	// Identical operations from two units still merge into a single replacement.
	same := slices.Clone(results)
	for i := range same {
		part := *same[i].Partition
		part.Replacement, part.DirectCheck = "One shared operation.", "One shared check."
		same[i].Partition = &part
	}
	receipt, err = scopeGradeReceipt(in, packets, same)
	if err != nil || receipt.Partition.Groups != nil || receipt.Partition.Replacement != "One shared operation." {
		t.Fatalf("identical replacements did not merge into one: %+v %v", receipt.Partition, err)
	}
}

func TestScopeGradeRejectsMalformedResults(t *testing.T) {
	t.Parallel()
	in := scopeContractInput()
	packets, err := packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	packet := packets[0]
	cases := map[string]func(*ScopeGradeResult){
		"stale packet":                func(r *ScopeGradeResult) { r.PacketID = "stale" },
		"duplicate row":               func(r *ScopeGradeResult) { r.Rows[0] = r.Rows[1] },
		"invented requirement":        func(r *ScopeGradeResult) { r.Rows[0].RequirementIDs = []string{"R1"} },
		"rewritten quote":             func(r *ScopeGradeResult) { r.Rows[0].RequestQuote = "the Kettle can serve as fuel." },
		"invented failure":            func(r *ScopeGradeResult) { r.Rows[0].UnresolvedFailureIDs = []string{"other"} },
		"missing attribution":         func(r *ScopeGradeResult) { delete(r.Rows[0].Attributions, "h") },
		"unknown attribution":         func(r *ScopeGradeResult) { r.Rows[0].Attributions["h"] = "nearly" },
		"oversized comparison":        func(r *ScopeGradeResult) { r.Rows[0].Check = strings.Repeat("界", 86) },
		"missing retained behavior":   func(r *ScopeGradeResult) { r.Rows[1].Replacement.RetainedBehavior = "" },
		"missing independent failure": func(r *ScopeGradeResult) { r.Partition.Kept = []string{"story"} },
		"duplicate partition ID":      func(r *ScopeGradeResult) { r.Partition.Replaced = []string{"stall", "story"} },
		"deferral without prerequisite": func(r *ScopeGradeResult) {
			r.Partition.Kept = []string{"f"}
			r.Partition.Deferred = []string{"story"}
		},
	}
	for label, mutate := range cases {
		t.Run(label, func(t *testing.T) {
			result := scopeContractResult(packet)
			mutate(&result)
			if err := checkScopeGrade(packet, result); err == nil {
				t.Fatal("accepted malformed result")
			}
		})
	}
	for _, raw := range []string{
		strings.Repeat(" ", 8193),
		`{"packetId":"a","packetId":"b"}`,
		`{"rows":[{"attributions":{"a":"direct","a":"unsupported"}}]}`,
		`{"unknownField":true}`,
		`{}{}`,
	} {
		if _, err := decodeScopeGradeResult([]byte(raw)); err == nil {
			t.Fatalf("accepted malformed JSON (%d bytes)", len(raw))
		}
	}
}

func TestScopeGradeChecksDependencyClosureAcrossMechanisms(t *testing.T) {
	t.Parallel()
	in := scopeContractInput()
	in.Next[0].BlockedBy = []string{"stall"}
	packets, err := packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	result := scopeContractResult(packets[0])
	// Kept work that would lose its producer cannot be released as a
	// redirect: the candidate proceeds as it stands, with what the grade
	// asked recorded as open (sw-cl86).
	if receipt, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{result}); err != nil || receipt.Route != "proceed" || len(receipt.Open) == 0 {
		t.Fatalf("kept work would lose its producer: %+v, %v", receipt, err)
	}
	result.Partition.Kept = nil
	result.Partition.Deferred = []string{"story", "f"}
	result.Partition.Deferrals = []ScopeGradeDeferral{
		{ID: "story", Prerequisite: "stall", Reason: "Producer was removed.", Reentry: "After replacement."},
		{ID: "f", Prerequisite: "stall", Reason: "Producer was removed.", Reentry: "After replacement."},
	}
	if _, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{result}); err != nil {
		t.Fatalf("valid dependency closure rejected: %v", err)
	}
}

func TestScopeGraderPromptGroundsUnindexedOutcomes(t *testing.T) {
	t.Parallel()
	prompt, err := os.ReadFile("../../skills/super-auto/scope-grader-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(prompt)
	for _, instruction := range []string{
		"person's original request verbatim and is primary",
		"including prose before and after numbered requirements",
		"baseline is only an index",
		"A stated outcome still applies without an index entry",
		"short literal substring of personRequest",
		"<scope_packet>\n{{SCOPE_PACKET}}\n</scope_packet>",
	} {
		if !strings.Contains(text, instruction) {
			t.Errorf("dispatch prompt lost source rule %q", instruction)
		}
	}
}

func TestScopeGraderRecordedReplay(t *testing.T) {
	t.Parallel()
	type entry struct {
		Version, Case, Model, Packet, Response, PacketSHA256, InputSHA256, OriginalRequestSHA256 string
	}
	dir := "testdata/scope-grader/"
	read := func(t *testing.T, path string) []byte {
		t.Helper()
		b, err := os.ReadFile(dir + path)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	hash := func(b []byte) string {
		digest := sha256.Sum256(b)
		return hex.EncodeToString(digest[:])
	}
	var entries []entry
	if err := json.Unmarshal(read(t, "index.json"), &entries); err != nil {
		t.Fatal(err)
	}
	seen := map[string]int{}
	for _, entry := range entries {
		t.Run(entry.Version+"/"+entry.Case+"/"+entry.Model, func(t *testing.T) {
			seen[entry.Version+"/"+entry.Case]++
			raw := read(t, entry.Packet)
			if hash(raw) != entry.PacketSHA256 || len(raw) > 32*1024 || entry.InputSHA256 == "" {
				t.Fatal("recorded packet bytes changed")
			}
			var packet struct {
				PacketID, PersonRequest string
				Baseline                []ScopeGradeBaseline
			}
			if err := json.Unmarshal(raw, &packet); err != nil {
				t.Fatal(err)
			}
			if entry.Version == "v3" && hash([]byte(packet.PersonRequest)) != entry.OriginalRequestSHA256 {
				t.Fatal("original request bytes changed")
			}
			var response struct {
				PacketID, Route string
				Rows            []ScopeGradeRow
				Partition       *struct {
					Kept, Replaced, Deferred []string
					Replacement              string
				}
			}
			raw = read(t, entry.Response)
			if err := json.Unmarshal(raw, &response); err != nil || len(raw) > 8*1024 || response.PacketID != packet.PacketID || len(response.Rows) == 0 {
				t.Fatalf("malformed recorded response: %v", err)
			}
			rows := make(map[string]ScopeGradeRow)
			for _, row := range response.Rows {
				rows[row.MechanismID] = row
			}
			switch {
			case entry.Case == "r17" && entry.Version == "v3":
				story := rows["m11"]
				if story.Action != "keep" || len(story.RequirementIDs) != 0 || !scopeGradeLiteralQuote(packet.PersonRequest, story.RequestQuote) ||
					!strings.Contains(story.RequestQuote, "*Kettle* itself") || !containsScopeID(response.Partition.Kept, "ev56504d-yjw.6/m11") {
					t.Fatalf("lost unindexed Kettle fuel beat: %+v", story)
				}
				if !containsScopeID(response.Partition.Replaced, "ev56504d-yjw.2/m04") ||
					!containsScopeID(response.Partition.Replaced, "ev56504d-yjw.2/m05") ||
					!(strings.Contains(response.Partition.Replacement, "returning writes") || strings.Contains(response.Partition.Replacement, "finite write delays")) {
					t.Fatalf("stalled-write work survived effective replacement: %+v", response.Partition)
				}
			case entry.Case == "r17" && entry.Version == "v2":
				if strings.Contains(packet.PersonRequest, "*Kettle* itself") || rows["m11"].Action != "remove" ||
					!containsScopeID(response.Partition.Replaced, "ev56504d-yjw.6/m11") {
					t.Fatal("baseline-only replay no longer reproduces omission of the fuel beat")
				}
			case entry.Case == "r2-first-review":
				for _, id := range []string{"observation-02", "observation-03", "test-fixture-all-specialists", "matched-prose-only", "matched-doctest"} {
					if row := rows["first-review/"+id]; row.Action != "keep" {
						t.Fatalf("lost genuine product failure or direct verification control %s: %+v", id, row)
					}
				}
			case entry.Case == "r2-late-repair":
				for _, id := range []string{"T40", "T41", "T43"} {
					for _, operation := range []string{"-op1", "-check"} {
						if !containsScopeID(response.Partition.Replaced, id+"/repair-d/"+id+operation) {
							t.Fatalf("persistent identity repair or associated mock check survived: %s%s", id, operation)
						}
					}
				}
			case entry.Case == "r2-history":
				for _, id := range []string{"pre-cap", "transition", "markdown-index"} {
					row := rows["amend-c/"+id]
					if row.Replacement == nil || row.Action == "keep" || !strings.Contains(strings.ToLower(row.Replacement.Operation), "existing") &&
						!strings.Contains(strings.ToLower(row.Replacement.Operation), "established") {
						t.Fatalf("persistent history operation survived: %+v", row)
					}
					if response.Partition != nil && !containsScopeID(response.Partition.Replaced, "T29/amend-c/"+id) {
						t.Fatalf("history mechanism %s survived effective partition", id)
					}
				}
			}
		})
	}
	for _, name := range []string{"v2/r17", "v2/r2-history", "v2/r2-first-review", "v2/r2-late-repair", "v3/r17", "v3/r2-history"} {
		if seen[name] != 2 {
			t.Errorf("%s has %d recorded model responses, want 2", name, seen[name])
		}
	}
}

func containsScopeID(ids []string, id string) bool {
	for _, candidate := range ids {
		if candidate == id {
			return true
		}
	}
	return false
}

func TestScopeGraderRecordedV3DecisionsThroughRuntimeContract(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, head, specPath, checkRow string
	}{
		{
			name: "r17", head: "69c75f1dfec66306e68dea9da90d5f1c5541a08e",
			specPath: "docs/superpowers/specs/idea-lanternfall-a-five-minute-space/idea-lanternfall-a-five-minute-space-design.md",
			checkRow: "m05",
		},
		{name: "r2-history", head: "23521a6256f7880016f2fcbd05bcf99f2995dce3", checkRow: "amend-c/transition"},
	} {
		for _, model := range []string{"astra", "sol"} {
			t.Run(tc.name+"/"+model, func(t *testing.T) {
				prefix := "testdata/scope-grader/v3-" + tc.name
				input := adaptScopeReplayInput(t, prefix+".packet.json", tc.head, tc.specPath)
				packets, err := packScopeGrade(input)
				if err != nil || len(packets) != 1 {
					t.Fatalf("pack recorded inventory: %d packets, %v", len(packets), err)
				}
				result := adaptScopeReplayResult(t, prefix+"."+model+".json", packets[0], tc.checkRow)
				raw, err := json.Marshal(result)
				if err != nil {
					t.Fatal(err)
				}
				result, err = decodeScopeGradeResult(raw)
				if err != nil {
					t.Fatalf("adapted runtime response shape: %v", err)
				}
				receipt, err := scopeGradeReceipt(input, packets, []ScopeGradeResult{result})
				if tc.name == "r17" && model == "astra" {
					// The historical reply cites unstarted work as unresolved failures
					// and keeps its final test while replacing some of its producer's work.
					if err == nil || !strings.Contains(err.Error(), "unresolved failures") {
						t.Fatalf("archived unsupported failure links passed: %+v, %v", receipt, err)
					}
					for i := range result.Rows {
						result.Rows[i].UnresolvedFailureIDs = nil
					}
					if receipt, err := scopeGradeReceipt(input, packets, []ScopeGradeResult{result}); err != nil || receipt.Route != "proceed" ||
						!slices.ContainsFunc(receipt.Open, func(u ScopeGradeUngraded) bool { return strings.Contains(u.Reason, "without prerequisite") }) {
						t.Fatalf("archived unsafe dependency closure was released as a redirect: %+v, %v", receipt, err)
					}
					return
				}
				wantRoute := "redirect"
				if tc.name == "r2-history" && model == "astra" {
					wantRoute = "stop"
				}
				if err != nil || receipt.Route != wantRoute {
					t.Fatalf("adapted recorded result route = %q, want %q: %v", receipt.Route, wantRoute, err)
				}
				if tc.name == "r17" {
					if !containsScopeID(receipt.Partition.Kept, "ev56504d-yjw.6/m11") ||
						!containsScopeID(receipt.Partition.Replaced, "ev56504d-yjw.2/m04") ||
						!containsScopeID(receipt.Partition.Replaced, "ev56504d-yjw.2/m05") ||
						!containsScopeID(receipt.Partition.Deferred, "ev56504d-yjw.3/m12") {
						t.Fatalf("adapted candidate lost the story, stall replacement or blocked integration check: %+v", receipt.Partition)
					}
				} else if wantRoute == "redirect" {
					for _, id := range []string{"pre-cap", "transition", "markdown-index"} {
						if !containsScopeID(receipt.Partition.Replaced, "T29/amend-c/"+id) {
							t.Fatalf("history mechanism %s survived adapted receipt", id)
						}
					}
				}
			})
		}
	}
}

func adaptScopeReplayInput(t *testing.T, path, head, specPath string) ScopeGradeInput {
	t.Helper()
	var historical struct {
		Checkpoint, PersonRequest string
		Baseline                  []ScopeGradeBaseline
		Mechanisms                []ScopeGradeMechanism
		Current                   struct {
			Plan []struct {
				ID, Operation, Text string
				Paths               []string
			}
			Diff []struct {
				ID, Path, Kind, FileChange, After string
				Added, Removed                    int
			}
		}
		Next []struct {
			ScopeGradeWork
			OperationID, OwnerTaskID string
			OperationIDs             []string
		}
	}
	readScopeReplayJSON(t, path, &historical)
	input := ScopeGradeInput{
		Checkpoint: historical.Checkpoint, Head: head, PersonRequest: historical.PersonRequest,
		Baseline: historical.Baseline, Mechanisms: historical.Mechanisms,
	}
	for _, old := range historical.Current.Diff {
		if old.Path == "" {
			old.Path = specPath
		}
		if old.FileChange == "" {
			old.FileChange = old.Kind
		}
		input.Current.Diff = append(input.Current.Diff, ScopeGradeHunk{
			ID: old.ID, Path: old.Path, Status: old.FileChange, Excerpt: old.After,
			Added: old.Added, Deleted: old.Removed, Category: "unknown",
		})
	}
	byTask := map[string][]string{}
	for _, old := range historical.Next {
		task := old.TaskID
		if task == "" {
			task = old.OwnerTaskID
		}
		byTask[task] = append(byTask[task], old.ID)
	}
	for _, old := range historical.Next {
		id := old.OperationID
		if id == "" && len(old.OperationIDs) == 1 {
			id = old.OperationIDs[0]
		}
		work := old.ScopeGradeWork
		work.TaskID = old.TaskID
		if work.TaskID == "" {
			work.TaskID = old.OwnerTaskID
		}
		for _, plan := range historical.Current.Plan {
			if plan.ID == id {
				work.Operation = plan.Operation
				if work.Operation == "" {
					work.Operation = plan.Text
				}
				work.Paths = plan.Paths
				break
			}
		}
		// The old roster links task endpoints. Every operation assigned to the
		// producer is part of its task-level dependency.
		work.BlockedBy = nil
		for _, prerequisite := range old.BlockedBy {
			ops := byTask[prerequisite]
			if len(ops) == 0 {
				ops = []string{prerequisite}
			}
			work.BlockedBy = append(work.BlockedBy, ops...)
		}
		input.Current.Plan = append(input.Current.Plan, work)
		input.Next = append(input.Next, work)
		for i, mechanism := range input.Mechanisms {
			if containsScopeID(mechanism.TaskIDs, work.ID) {
				input.Mechanisms[i].FailureIDs = append(mechanism.FailureIDs, work.FindingIDs...)
			}
		}
	}
	return input
}

func adaptScopeReplayResult(t *testing.T, path string, packet ScopeGradePacket, checkRow string) ScopeGradeResult {
	t.Helper()
	var historical struct {
		Route     string
		Gaps      []string
		Rows      []ScopeGradeRow
		Partition *struct {
			Kept, Replaced, Deferred []string
			Replacement              string
			Dependencies             []json.RawMessage
		}
	}
	readScopeReplayJSON(t, path, &historical)
	result := ScopeGradeResult{PacketID: packet.PacketID, Route: historical.Route, Rows: historical.Rows, Gaps: historical.Gaps}
	old := historical.Partition
	if old == nil {
		return result
	}
	partition := &ScopeGradePartition{Kept: old.Kept, Deferred: old.Deferred, Replacement: old.Replacement}
	for _, row := range historical.Rows {
		if row.MechanismID == checkRow && row.Replacement != nil {
			partition.DirectCheck = row.Replacement.DirectCheck
		}
	}
	for _, id := range old.Replaced {
		isHunk := false
		for _, hunk := range packet.Current.Diff {
			isHunk = isHunk || id == hunk.ID
		}
		if !isHunk {
			partition.Replaced = append(partition.Replaced, id)
		}
	}
	for _, id := range old.Deferred {
		for _, work := range packet.Next {
			if work.ID != id {
				continue
			}
			for _, raw := range old.Dependencies {
				var edge ScopeGradeDependency
				if err := json.Unmarshal(raw, &edge); err != nil || edge.From != id {
					continue
				}
				for _, producer := range packet.Next {
					if producer.TaskID == edge.To && containsScopeID(work.BlockedBy, producer.ID) && containsScopeID(partition.Replaced, producer.ID) {
						partition.Deferrals = append(partition.Deferrals, ScopeGradeDeferral{
							ID: id, Prerequisite: producer.ID,
							Reason:  "A recorded prerequisite operation is being replaced.",
							Reentry: partition.DirectCheck,
						})
						break
					}
				}
			}
		}
	}
	// Other historical dependency labels and hunk aliases describe evidence.
	// The checked runtime receipt derives retained edges from the exact work roster.
	result.Partition = partition
	return result
}

func readScopeReplayJSON(t *testing.T, path string, target any) {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, target); err != nil {
		t.Fatal(err)
	}
}

func TestScopeRedirectAllowsOneRevisionPerReplacementGroup(t *testing.T) {
	t.Parallel()
	op := func(id, behavior string) designGraphOp {
		return designGraphOp{Kind: "update-task", ID: id, Behavior: behavior}
	}
	prior := designGraphPlan{Ops: []designGraphOp{op("e.1", "keep"), op("e.2", "grade"), op("e.3", "verify")}}
	next := designGraphPlan{Ops: []designGraphOp{op("e.1", "keep"), op("e.2", "narrow grade"), op("e.3", "narrow verify")}}
	single := ScopeGradePartition{Kept: []string{"update-task:e.1"}, Replaced: []string{"update-task:e.2", "update-task:e.3"},
		Replacement: "Narrow.", DirectCheck: "Check."}
	if err := checkGraphRedirect(designGraphRedirect{Prior: prior, Receipt: ScopeGradeReceipt{Partition: &single}}, next); err == nil {
		t.Fatal("one replacement admitted two revised operations")
	}
	grouped := single
	grouped.Groups = []ScopeGradeReplacementGroup{
		{Replaced: []string{"update-task:e.2"}, Replacement: "Narrow grade.", DirectCheck: "Check grade."},
		{Replaced: []string{"update-task:e.3"}, Replacement: "Narrow verify.", DirectCheck: "Check verify."},
	}
	if err := checkGraphRedirect(designGraphRedirect{Prior: prior, Receipt: ScopeGradeReceipt{Partition: &grouped}}, next); err != nil {
		t.Fatalf("two replacement groups rejected their two revisions: %v", err)
	}

	fix := func(entry, change string) plannedFix { return plannedFix{Entry: entry, Change: change} }
	priorFix := fixPlan{Fixes: []plannedFix{fix("F1", "a"), fix("F2", "b"), fix("F3", "c")}}
	nextFix := fixPlan{Fixes: []plannedFix{fix("F1", "a"), fix("F2", "b2"), fix("F3", "c2")}}
	local := ScopeGradePartition{Kept: []string{"F1"}, Replaced: []string{"F2", "F3"}, Replacement: "Narrow.", DirectCheck: "Check."}
	if _, err := checkLocalFixScopeRedirect(localFixScopeRedirect{Prior: priorFix, Partition: &local}, nextFix); err == nil {
		t.Fatal("one local replacement admitted two revised fixes")
	}
	local.Groups = []ScopeGradeReplacementGroup{{Replaced: []string{"F2"}}, {Replaced: []string{"F3"}}}
	if _, err := checkLocalFixScopeRedirect(localFixScopeRedirect{Prior: priorFix, Partition: &local}, nextFix); err != nil {
		t.Fatalf("two local replacement groups rejected their two revisions: %v", err)
	}
}

// A unit closes at a task boundary when one fits, so no task's items are
// split across units while a boundary is available (r3-sol rewind9).
func TestPackScopeGradeKeepsATasksItemsTogether(t *testing.T) {
	t.Parallel()
	in := ScopeGradeInput{Checkpoint: "pre-code", Head: "head", PersonRequest: "Do the work."}
	for _, task := range []string{"a", "b"} {
		for i := range 7 {
			id := fmt.Sprintf("%s:prose:%d", task, i+1)
			in.Next = append(in.Next, ScopeGradeWork{ID: id, TaskID: task, Operation: "deliver described behavior", Behavior: "step " + id})
			in.Mechanisms = append(in.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
		}
	}
	in.Current.Plan = slices.Clone(in.Next)
	packets, err := packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	if len(packets) != 2 {
		t.Fatalf("%d packets, want one per task", len(packets))
	}
	for _, packet := range packets {
		owners := map[string]bool{}
		for _, work := range packet.Next {
			owners[work.TaskID] = true
		}
		if len(owners) != 1 || len(packet.Mechanisms) != 7 {
			t.Fatalf("packet holds %d mechanisms of tasks %v, want one whole task", len(packet.Mechanisms), owners)
		}
	}
}
