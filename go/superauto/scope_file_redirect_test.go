package superauto

import (
	"strings"
	"testing"
)

// An approved redirect at the amendment-filing checkpoint is applied to the
// plan before any task is created: a replaced item is filed narrowed with the
// grader's replacement and direct check, a deferred item is not filed, and
// the corrected plan is regraded as a new candidate (spw-km11, sw-cl86).
func TestAmendFilingRedirectNarrowsAndDefersBeforeFiling(t *testing.T) {
	t.Parallel()
	frozen := amendSpecFixture()
	frozen.Plan.Items = append(frozen.Plan.Items, WorkItem{Title: "Add retry", Description: "Retry the parser | files: retry.go | covers: F2"})
	in := RedesignInput{EpicID: "e1"}
	request := amendFilingRequest("Keep output.", in, frozen, AmendDraft{}, "head", frozen.Plan)
	parser, retry := request.Next[0].ID, request.Next[1].ID
	receipt := ScopeGradeReceipt{CandidateID: "c1", Route: "redirect", Partition: &ScopeGradePartition{
		Replaced: []string{parser}, Deferred: []string{retry}, Replacement: "Repair only the parse error path.", DirectCheck: "Parse the bad input."}}
	correction, err := correctAmendFiling(amendFileCorrection{}, request, receipt)
	if err != nil {
		t.Fatal(err)
	}
	plan := correctedAmendPlan(frozen.Plan, correction)
	if len(plan.Items) != 1 || plan.Items[0].Title != "Repair parser" ||
		!strings.Contains(plan.Items[0].Description, "Repair only the parse error path.") || !strings.Contains(plan.Items[0].Description, "Parse the bad input.") {
		t.Fatalf("corrected plan = %+v", plan.Items)
	}
	again := amendFilingRequest("Keep output.", in, frozen, AmendDraft{}, "head", plan)
	if again.Binding == request.Binding {
		t.Fatal("the corrected filing is not a new candidate")
	}
	if len(again.Next) != 1 || len(again.Next[0].FindingIDs) != 1 || again.Next[0].FindingIDs[0] != "F1" {
		t.Fatalf("narrowed item lost its covers field: %+v", again.Next)
	}
	if _, err := correctAmendFiling(correction, request, receipt); err == nil {
		t.Fatal("a repeated receipt was applied twice")
	}
	bad := receipt
	bad.Partition = &ScopeGradePartition{Kept: []string{parser}}
	if _, err := correctAmendFiling(amendFileCorrection{}, request, bad); err == nil {
		t.Fatal("a partition that leaves an item unaccounted for was applied")
	}
}
