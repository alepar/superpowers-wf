package superauto

import (
	"encoding/json"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// An unmapped item in scope grading never stops a run (sw-ubmj). The grader
// is re-asked once with the unmapped IDs and the valid targets; whatever is
// still unmapped is recorded as ungraded with its reason.

func ungradedIDs(list []ScopeGradeUngraded) []string {
	var ids []string
	for _, u := range list {
		ids = append(ids, u.ID)
	}
	return ids
}

// unmappedAnswer grades only the first mechanism, leaves one of its items
// unattributed and cites a requirement the packet does not offer.
func unmappedAnswer(packet ScopeGradePacket) ScopeGradeResult {
	first := packet.Mechanisms[0]
	attributions := map[string]ScopeAttribution{}
	if len(first.TaskIDs) != 0 {
		attributions[first.TaskIDs[0]] = "direct"
	}
	return ScopeGradeResult{PacketID: packet.PacketID, Route: "proceed", Gaps: []string{},
		Rows: []ScopeGradeRow{{MechanismID: first.ID, Action: "keep", Check: "Read the change.",
			RequirementIDs: []string{"B9"}, UnresolvedFailureIDs: []string{}, Attributions: attributions}}}
}

func TestScopeGradeRefusalNamesUnmappedIDsAndValidTargets(t *testing.T) {
	t.Parallel()
	packets, err := packScopeGrade(scopeContractInput())
	if err != nil {
		t.Fatal(err)
	}
	answer := unmappedAnswer(packets[0])
	err = checkScopeGrade(packets[0], answer)
	if err == nil || !strings.Contains(err.Error(), "no row for [b]") || !strings.Contains(err.Error(), "valid mechanism IDs [a b]") {
		t.Fatalf("refusal does not name the unmapped mechanism and the valid targets: %v", err)
	}
	answer.Rows = append(answer.Rows, ScopeGradeRow{MechanismID: "b", Action: "keep", Check: "Read it.", Attributions: map[string]ScopeAttribution{"stall": "direct", "test": "direct"}})
	answer.Rows[0].RequirementIDs = nil
	err = checkScopeGrade(packets[0], answer)
	if err == nil || !strings.Contains(err.Error(), "items [story h]: missing [h]") {
		t.Fatalf("refusal does not name the unattributed item: %v", err)
	}
	answer.Rows[0].Attributions["h"] = "direct"
	answer.Rows[0].RequirementIDs = []string{"B9"}
	err = checkScopeGrade(packets[0], answer)
	if err == nil || !strings.Contains(err.Error(), "valid requirement IDs [B1]") {
		t.Fatalf("refusal does not name the valid requirements: %v", err)
	}
}

func TestScopeGradeSalvageRecordsWhatTheReaskLeftUnmapped(t *testing.T) {
	t.Parallel()
	packets, err := packScopeGrade(scopeContractInput())
	if err != nil {
		t.Fatal(err)
	}
	salvaged, ungraded := salvageScopeGrade(packets[0], unmappedAnswer(packets[0]))
	if err := checkScopeGrade(packets[0], salvaged); err != nil {
		t.Fatalf("salvaged answer still fails the checker: %v", err)
	}
	if salvaged.Route != "proceed" {
		t.Fatalf("salvage changed the route to %q", salvaged.Route)
	}
	for _, want := range []string{"a", "b", "h"} {
		if !slices.Contains(ungradedIDs(ungraded), want) {
			t.Errorf("ungraded %v omits %q", ungraded, want)
		}
	}
	row := salvaged.Rows[0]
	if row.Attributions["story"] != "direct" || row.Attributions["h"] != "unknown" || len(row.RequirementIDs) != 0 {
		t.Fatalf("salvage lost the grader's valid mapping or kept an invalid one: %+v", row)
	}
	// A redirect whose partition misses or invents IDs is completed the same way.
	redirect := scopeContractResult(packets[0])
	redirect.Partition = &ScopeGradePartition{Kept: []string{"story", "ghost"}, Replaced: []string{"stall"},
		Replacement: "Remove the adapter.", DirectCheck: "Run playback."}
	if err := checkScopeGrade(packets[0], redirect); err == nil || !strings.Contains(err.Error(), "missing [f]; unknown [ghost]") {
		t.Fatalf("partition refusal does not name the gaps: %v", err)
	}
	salvaged, ungraded = salvageScopeGrade(packets[0], redirect)
	if err := checkScopeGrade(packets[0], salvaged); err != nil {
		t.Fatalf("salvaged partition still fails the checker: %v", err)
	}
	if !slices.Contains(salvaged.Partition.Kept, "f") || slices.Contains(salvaged.Partition.Kept, "ghost") ||
		!slices.Contains(ungradedIDs(ungraded), "f") || !slices.Contains(ungradedIDs(ungraded), "ghost") {
		t.Fatalf("partition salvage = %+v, ungraded %v", salvaged.Partition, ungraded)
	}
}

// The gate re-asks the grader once and then proceeds: the run never stops on
// an unmapped item, and the receipt names every ungraded item with its reason.
func TestScopeGradeGateReasksOnceThenProceedsWithUngraded(t *testing.T) {
	t.Parallel()
	request := scopeContractInput()
	request.Checkpoint = "design-local-fix"
	request.UnresolvedIDs = []string{"unprojected-item"}
	packets, err := packScopeGrade(request)
	if err != nil || len(packets) != 1 {
		t.Fatalf("pack: %v", err)
	}
	type GateProbe struct{}
	type Proceeded struct{}
	type Stopped struct{}
	var got scopeGateOutput
	d := wf.New("scope-grade-unmapped-test")
	grade := wf.NewSub[GateProbe](d, scopeGradeGate(false), func(wf.Ctx) scopeGateInput {
		return scopeGateInput{Request: request}
	})
	capture := wf.NewCompute[Proceeded](d, func(c wf.Ctx) (bool, error) {
		got = wf.ChildResult(c, grade)
		return true, nil
	})
	type Finished struct{}
	finished := wf.NewTerminal[Finished](d, wf.Success)
	capture.ThenTo(finished, "captured")
	stopped := wf.NewTerminal[Stopped](d, wf.Stopped)
	grade.Exits(
		wf.OnExit[ScopeGradeProceed](grade.To(capture, "scope approved")),
		wf.OnExit[ScopeGradeRedirect](grade.To(stopped, "unexpected redirect")),
		wf.OnExit[ScopeGradeStop](grade.To(stopped, "scope held")),
	)
	records := filepath.Join(t.TempDir(), "records")
	world := wftest.NewWorld()
	wftest.Set(world, shell.Observe(shell.Run("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, packets[0].CandidateID, request.Checkpoint).In(".")), shell.Result{Stdout: "0\n"})
	wftest.Exit(world, 0, "bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace")
	wftest.Exit(world, 0, "bash", "-c", scopePresentScript, "coverage-file")
	answer := unmappedAnswer(packets[0])
	trace := wftest.New(d, wftest.WithWorld(world),
		wftest.WithParams(map[string]string{"workdir": ".", "records": records, "integrationWorktree": ".", "slug": "scope-test"}),
		wftest.WithTB(t), wftest.WithAssets("../../skills")).
		Run(wftest.SubmitAt("ScopeGradeReview", answer), wftest.SubmitAt("ScopeGradeReview", answer))
	if trace.Terminal() != "Finished" {
		t.Fatalf("unmapped items stopped the run: terminal %q, route %v", trace.Terminal(), trace.Route())
	}
	refused := false
	for _, r := range trace.Journal() {
		if strings.Contains(string(r.Data), "no row for [b]") && strings.Contains(string(r.Data), "valid mechanism IDs [a b]") {
			refused = true
		}
	}
	if !refused {
		t.Error("the first answer was not refused with the unmapped IDs and the valid targets")
	}
	if got.Receipt.Route != "proceed" {
		t.Fatalf("receipt route %q, want proceed", got.Receipt.Route)
	}
	ids := ungradedIDs(got.Receipt.Ungraded)
	for _, want := range []string{"unprojected-item", "a", "b", "h"} {
		if !slices.Contains(ids, want) {
			t.Errorf("receipt ungraded %v omits %q", got.Receipt.Ungraded, want)
		}
	}
	for _, u := range got.Receipt.Ungraded {
		if strings.TrimSpace(u.Reason) == "" {
			t.Errorf("ungraded %q has no reason", u.ID)
		}
	}
}

// Every Design-phase scope-grading site feeds the gate an unmappable item:
// the candidate still packs, and the item is recorded as ungraded.
func TestDesignScopeSitesRecordUnmappableItemsAsUngraded(t *testing.T) {
	t.Parallel()
	const specPath = "docs/superpowers/specs/demo/demo-design.md"
	sites := []struct {
		name  string
		build func(t *testing.T) ScopeGradeInput
		want  string
	}{
		{"design hand-off (ScopeGradeDesign)", func(t *testing.T) ScopeGradeInput {
			// Two declared criteria, one checklist line: the acceptance roster cannot be mapped.
			row := testTopDesignTask("r", "r.1", "Build player", "Deliverable: Play the film.\n\nAcceptance:\n- [ ] Playback ends on schedule.",
				TaskSize{Files: []string{"player.go"}, Criteria: 2, Interfaces: []string{}, OpenQuestions: []string{}})
			return testTopDesignProjection(t, "r", ScopeGradeInput{Checkpoint: "pre-code", Head: "head", PersonRequest: "Play and exit on schedule."}, row)
		}, "r.1:acceptance"},
		{"design graph writer (ScopeGraphGrade)", func(t *testing.T) ScopeGradeInput {
			const before = "# Design\n\n## Requirements\n\n- Write results to stdout.\n"
			edit := designScopedSpecEdit{Path: specPath, BeforeSHA256: baselineDigest(before),
				Replacement: before + "- Write a summary line because readers skim.\n", FindingIDs: []string{"finding:summary"}}
			plan := designGraphPlan{SpecEdits: []designScopedSpecEdit{edit},
				Ops: []designGraphOp{{Kind: "create-task", ID: "e1.out", Parent: "e1", Behavior: "Write output.",
					Item: &designGraphTask{Title: "Output", Description: "Deliverable: Write results to stdout.\nAcceptance:\n- [ ] Run and read stdout.", Size: leafSizeForTest()}}}}
			tree := mustGateTree(`{"root":"e1","tree":[]}`)
			source := scopeDesignSpecTree{Head: checkExampleHead, Specs: map[string][]byte{specPath: []byte(before)}}
			return graphScopeRequest("probe", "Write results to stdout.", checkExampleHead, scopedTrackerBaseline(tree), plan,
				scopeGraphProjection{Tree: tree, Specs: source})
		}, "edit-spec:" + specPath},
		{"amendment (AmendScopeGrade)", func(t *testing.T) ScopeGradeInput {
			return frozenAmendScopeRequest("Keep output.", RedesignInput{EpicID: "e1"}, amendSpecFixture(), AmendDraft{})
		}, ""},
		{"amendment filing (AmendScopeFiling)", func(t *testing.T) ScopeGradeInput {
			frozen := amendSpecFixture()
			frozen.Plan.Items = append(frozen.Plan.Items, WorkItem{Title: "Untyped work", Description: "no fields"})
			request := frozenAmendScopeRequest("Keep output.", RedesignInput{EpicID: "e1"}, frozen, AmendDraft{})
			request.Checkpoint, request.Current = "amendment-filing", ScopeGradeCurrent{}
			request.Mechanisms = slices.DeleteFunc(request.Mechanisms, func(m ScopeGradeMechanism) bool { return len(m.HunkIDs) != 0 })
			_, gaps := frozenAmendHunks(frozen)
			request.UnresolvedIDs = slices.DeleteFunc(request.UnresolvedIDs, func(id string) bool { return slices.Contains(gaps, id) })
			return request
		}, "amend-work-" + scopeGradeDigest([]byte("Untyped work"))[:16]},
	}
	for _, site := range sites {
		t.Run(site.name, func(t *testing.T) {
			in := site.build(t)
			want := site.want
			if want == "" {
				_, gaps := frozenAmendHunks(amendSpecFixture())
				if len(gaps) != 1 {
					t.Fatalf("amendment fixture gaps = %v, want the one rationale-mixed hunk", gaps)
				}
				want = gaps[0]
			}
			if !slices.Contains(in.UnresolvedIDs, want) {
				t.Fatalf("site did not report %q as unmapped: %v", want, in.UnresolvedIDs)
			}
			packets, err := packScopeGrade(in)
			if err != nil || len(packets) == 0 {
				t.Fatalf("unmappable item stopped packing: %v", err)
			}
			if !slices.Contains(ungradedIDs(scopeGradeProjectionUngraded(in)), want) {
				t.Fatalf("unmappable item %q not recorded as ungraded", want)
			}
		})
	}
}

// amendSpecFixture is a frozen amendment to a run spec. The first hunk sits
// under a heading outside the generic markdown vocabulary; the second mixes a
// justification into contract text.
func amendSpecFixture() frozenAmendCandidateOut {
	const path = "docs/superpowers/specs/demo/demo-design.md"
	old := "# Demo\n\n## Design decisions\n\nOld decision.\n\n## Behavior\n\nKeep output.\n"
	next := "# Demo\n\n## Design decisions\n\nNew decision.\n\n## Behavior\n\nKeep output because readers rely on it.\n"
	diff := "diff --git a/" + path + " b/" + path + "\nindex 1111111..2222222 100644\n--- a/" + path + "\n+++ b/" + path +
		"\n@@ -5 +5 @@\n-Old decision.\n+New decision.\n@@ -9 +9 @@\n-Keep output.\n+Keep output because readers rely on it."
	return frozenAmendCandidateOut{Digest: "d", Parent: "head", Diff: diff,
		Blobs: map[string][]byte{"1111111": []byte(old), "2222222": []byte(next)},
		Plan:  BeadPlan{Items: []WorkItem{{Title: "Repair parser", Description: "Check direct result | files: parser.go | covers: F1"}}}}
}

// The amendment projects its spec hunks as spec text (r3-sol): a section
// under the spec's own heading maps, where the generic projector held it.
func TestAmendSpecHunksUseTheSpecProjector(t *testing.T) {
	t.Parallel()
	frozen := amendSpecFixture()
	hunks, gaps := frozenAmendHunks(frozen)
	if len(hunks) != 2 || len(gaps) != 1 || gaps[0] != hunks[1].ID {
		t.Fatalf("hunks %+v, gaps %v: want only the rationale-mixed hunk unmapped", hunks, gaps)
	}
	if hunks[0].Excerpt != "-Old decision.\n+New decision." {
		t.Fatalf("design decision hunk excerpt = %q", hunks[0].Excerpt)
	}
	if _, generic := topScopeHunks(frozen.Diff, frozen.Blobs); !slices.Contains(generic, hunks[0].ID) {
		t.Fatal("fixture no longer exercises the generic projector's gap")
	}
}

func TestScopeUngradedReportLines(t *testing.T) {
	t.Parallel()
	receipt := func(checkpoint string, ids ...string) string {
		out := scopeGateOutput{Receipt: ScopeGradeReceipt{Checkpoint: checkpoint, Route: "proceed"}}
		for _, id := range ids {
			out.Receipt.Ungraded = append(out.Receipt.Ungraded, ScopeGradeUngraded{ID: id, Reason: "why " + id})
		}
		raw, _ := json.Marshal(out)
		return string(raw)
	}
	var many []string
	for i := range scopeUngradedShown + 2 {
		many = append(many, string(rune('a'+i)))
	}
	lines, err := scopeUngradedLines(strings.Join([]string{receipt("amendment", "h1"), receipt("amendment", "h1"), receipt("design-graph", many...), receipt("clean")}, "\n"))
	if err != nil {
		t.Fatal(err)
	}
	if len(lines) != 2 || !strings.HasPrefix(lines[0], "amendment: 1 item(s) not fully graded, not blocking: h1 (why h1)") ||
		!strings.HasSuffix(lines[1], "; 2 more in the scope-grade receipts") {
		t.Fatalf("report lines = %q", lines)
	}
}
