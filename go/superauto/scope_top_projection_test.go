package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func testTopDesignProjection(t *testing.T, root string, input ScopeGradeInput, rows ...map[string]any) ScopeGradeInput {
	t.Helper()
	type Project struct{}
	type Done struct{}
	w := wftest.NewWorld()
	read := shell.Observe(shell.Run("scope-top-projection-test-tree"))
	members := shell.Observe(shell.Run("scope-top-projection-test-members"))
	tree := map[string]any{"root": root, "tree": rows}
	raw, err := json.Marshal(tree)
	if err != nil {
		t.Fatal(err)
	}
	wftest.Set(w, read, shell.Result{Stdout: string(raw)})
	wftest.Set(w, members, shell.Result{Stdout: fmt.Sprintf("{\"root\":%q,\"lost\":[]}", root)})
	d := wf.New("test-pre-code-projection")
	project := wf.NewCompute[Project](d, func(c wf.Ctx) (ScopeGradeInput, error) {
		return topScopeDesign(c, read, members, root, input), nil
	}).Observes(read, members)
	end := project.To(wf.NewTerminal[Done](d, wf.Success), "read the design roster")
	var projected ScopeGradeInput
	project.Route(func(out ScopeGradeInput, _ wf.Ctx) wf.Edge[Project] {
		projected = out
		return end
	}, end)
	wftest.New(d, wftest.WithTB(t), wftest.WithWorld(w)).Run(wftest.Resume())
	return projected
}

func testTopDesignTask(root, id, title, description string, size TaskSize) map[string]any {
	return map[string]any{"id": id, "parent": root, "title": title, "description": description,
		"status": "open", "issue_type": "task", "labels": []string{"sp:" + root}, "metadata": map[string]any{metaSize: size}}
}

// Prose outside the typed records is projected as described behavior, so the
// grader sees bundled work instead of the run stopping on it (r21-terra).
func TestTopScopeDesignGradesUnclassifiedTaskProse(t *testing.T) {
	t.Parallel()
	const task = "r.1"
	const bundled = "Also check in a persistent terminal session archive."
	row := testTopDesignTask("r", task, "Build player", bundled+"\n\nAcceptance:\n- [ ] Playback ends on schedule.",
		TaskSize{Files: []string{"player.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}})
	projected := testTopDesignProjection(t, "r", ScopeGradeInput{
		Checkpoint: "pre-code", Head: "head", PersonRequest: "Play and exit on schedule.",
	}, row)
	if len(projected.UnresolvedIDs) != 0 {
		t.Fatalf("task prose left unprojected: %v", projected.UnresolvedIDs)
	}
	if !slices.ContainsFunc(projected.Next, func(w ScopeGradeWork) bool { return w.ID == task+":prose:1" && w.Behavior == bundled }) {
		t.Fatalf("typed counts hid bundled work: next=%+v", projected.Next)
	}
	packets, err := packScopeGrade(projected)
	if err != nil || len(packets) == 0 {
		t.Fatalf("projected roster did not pack: %d packets, err=%v", len(packets), err)
	}
	raw, _ := json.Marshal(packets)
	if !strings.Contains(string(raw), bundled) {
		t.Fatal("sealed packets omit the bundled prose")
	}
}

func TestTopScopeDesignProjectsAtomicDeliverablesAndKeepsRationaleOut(t *testing.T) {
	t.Parallel()
	row := testTopDesignTask("r", "r.1", "title canary", "Deliverable: Play with elapsed-time frame selection.\nDeliverable: Check in a persistent terminal session archive.\n\nAcceptance:\n- [ ] Playback ends on schedule.\n\n## Rationale\nrationale canary\n### Alternatives\nDeliverable: nested rationale canary",
		TaskSize{Files: []string{"player.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}})
	projected := testTopDesignProjection(t, "r", ScopeGradeInput{
		Checkpoint: "pre-code", Head: "head", PersonRequest: "Play and exit on schedule.",
	}, row)
	want := []string{"Play with elapsed-time frame selection.", "Check in a persistent terminal session archive."}
	for _, behavior := range want {
		if !slices.ContainsFunc(projected.Next, func(work ScopeGradeWork) bool { return work.Behavior == behavior }) {
			t.Errorf("missing atomic deliverable %q in %+v", behavior, projected.Next)
		}
	}
	packets, err := packScopeGrade(projected)
	if err != nil {
		t.Fatal(err)
	}
	if raw, _ := json.Marshal(packets); strings.Contains(string(raw), "canary") {
		t.Fatalf("author narrative or task title exposed in packet: %s", raw)
	}
}

// The archived candidate has operation spans and task IDs, but no tracker
// dump. File those spans in the current tracker shape and replay the observed
// decision through the production pre-Code roster and correction boundaries.
func TestTopScopeDesignReplaysKettleThroughCorrectedRoster(t *testing.T) {
	t.Parallel()
	const root = "ev56504d-yjw"
	const playbackID, storyID = root + ".2", root + ".6"
	var archive struct {
		PersonRequest string
		Baseline      []ScopeGradeBaseline
		Current       struct {
			Plan []struct {
				ID, Operation string
			}
		}
	}
	readScopeReplayJSON(t, "testdata/scope-grader/v3-r17.packet.json", &archive)
	var recorded ScopeGradeResult
	readScopeReplayJSON(t, "testdata/scope-grader/v3-r17.sol.json", &recorded)
	spans := map[string]string{}
	for _, item := range archive.Current.Plan {
		spans[item.ID] = item.Operation
	}
	recordedRows := map[string]ScopeGradeRow{}
	for _, row := range recorded.Rows {
		recordedRows[row.MechanismID] = row
	}
	const playbackCheck = "Observe frame skipping and scheduled exit on the current terminal."
	const storyCheck = "The playable scene shows that the Kettle is the only fuel."
	compose := func(deliveries, checks []string) string {
		return "Deliverable: " + strings.Join(deliveries, "\nDeliverable: ") +
			"\nAcceptance:\n- [ ] " + strings.Join(checks, "\n- [ ] ")
	}
	playbackSize := TaskSize{Files: []string{"internal/playback/loop.go", "internal/playback/loop_test.go"},
		Criteria: 2, Interfaces: []string{}, OpenQuestions: []string{}}
	storySize := TaskSize{Files: []string{"internal/film/lanternfall.go"},
		Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	playback := testTopDesignTask(root, playbackID, "Playback", compose(
		[]string{spans["m02-op"], spans["m04-op"]}, []string{playbackCheck, spans["m05-op"]}), playbackSize)
	story := testTopDesignTask(root, storyID, "Lanternfall scene", compose(
		[]string{spans["m11-op"]}, []string{storyCheck}), storySize)
	capture := ScopeGradeInput{Checkpoint: "pre-code", Head: "r17-fixture-head", PersonRequest: archive.PersonRequest, Baseline: archive.Baseline}
	initial := testTopDesignProjection(t, root, capture, playback, story)
	packets, err := packScopeGrade(initial)
	if err != nil || len(packets) != 1 {
		t.Fatalf("pack initial roster: %d packets, %v", len(packets), err)
	}
	partition := &ScopeGradePartition{Replacement: recorded.Partition.Replacement, DirectCheck: recordedRows["m05"].Replacement.DirectCheck}
	result := ScopeGradeResult{PacketID: packets[0].PacketID, Route: "redirect", Partition: partition}
	sawStory := false
	for _, work := range packets[0].Next {
		row := ScopeGradeRow{MechanismID: work.ID, Action: "keep", Check: "Keep the visible behavior.", Attributions: map[string]ScopeAttribution{work.ID: "direct"}}
		switch {
		case work.Behavior == spans["m04-op"]:
			row = recordedRows["m04"]
		case work.Expected == spans["m05-op"]:
			row = recordedRows["m05"]
		case work.Behavior == spans["m11-op"]:
			row = recordedRows["m11"]
			sawStory = true
		}
		row.MechanismID = work.ID
		if row.Action == "remove" {
			row.Attributions = map[string]ScopeAttribution{work.ID: "unsupported"}
			partition.Replaced = append(partition.Replaced, work.ID)
		} else {
			row.Attributions = map[string]ScopeAttribution{work.ID: "direct"}
			partition.Kept = append(partition.Kept, work.ID)
		}
		result.Rows = append(result.Rows, row)
	}
	if !sawStory || !slices.Equal(partition.Replaced, []string{playbackID + ":check:2", playbackID + ":deliverable:2"}) {
		t.Fatalf("initial typed roster lost recorded work: %+v", partition)
	}
	redirect, err := scopeGradeReceipt(initial, packets, []ScopeGradeResult{result})
	if err != nil || redirect.Route != "redirect" {
		t.Fatalf("recorded decision rejected at pre-Code: %+v, %v", redirect, err)
	}

	revised := compose([]string{spans["m02-op"], partition.Replacement}, []string{playbackCheck, partition.DirectCheck})
	plan := designGraphPlan{Ops: []designGraphOp{{Kind: "update-task", ID: playbackID,
		Parent: root, Behavior: partition.Replacement, Item: &designGraphTask{
			Title: "Playback", Description: revised, Size: &playbackSize,
		}}}}
	decision := topScopeDecision{Input: initial, Redirect: true, Output: scopeGateOutput{Receipt: redirect}}
	if err := validateTopDesignCorrection(decision, plan); err != nil {
		t.Fatalf("production redirect rejected the finite-write correction: %v", err)
	}
	tree := func(beads ...map[string]any) gateTree {
		raw, err := json.Marshal(map[string]any{"root": root, "tree": beads})
		if err != nil {
			t.Fatal(err)
		}
		return mustGateTree(string(raw))
	}
	start := tree(playback, story)
	if err := designGraphCheckPlan(plan, start, false); err != nil {
		t.Fatal(err)
	}
	before := scopedTrackerBaseline(start)
	repair := graphScopeRequest("pre-code-correction", initial.PersonRequest, initial.Head, before, plan, scopeGraphProjection{Tree: start})
	if receipt := passScopeProjection(t, repair); !scopeGateMatches(repair, receipt) {
		t.Fatalf("correction did not receive its own approval: %+v", receipt)
	}
	updated := testTopDesignTask(root, playbackID, "Playback", revised, playbackSize)
	if err := verifyDesignGraphWrite(before, tree(updated, story), plan); err != nil {
		t.Fatalf("exact correction did not survive readback: %v", err)
	}
	final := testTopDesignProjection(t, root, capture, updated, story)
	for _, want := range []string{spans["m11-op"], storyCheck, partition.Replacement, partition.DirectCheck} {
		if !slices.ContainsFunc(final.Next, func(work ScopeGradeWork) bool { return work.Behavior == want || work.Expected == want }) {
			t.Errorf("corrected final roster lost %q", want)
		}
	}
	for _, removed := range []string{spans["m04-op"], spans["m05-op"]} {
		if slices.ContainsFunc(final.Next, func(work ScopeGradeWork) bool { return work.Behavior == removed || work.Expected == removed }) {
			t.Errorf("corrected final roster retained %q", removed)
		}
	}
	finalReceipt := passScopeProjection(t, final)
	if !scopeGateMatches(final, finalReceipt) || scopeGateMatches(final, redirect) {
		t.Fatalf("pre-Code release used a stale decision: %+v", finalReceipt)
	}
}

func passScopeProjection(t *testing.T, in ScopeGradeInput) ScopeGradeReceipt {
	t.Helper()
	packets, err := packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	var results []ScopeGradeResult
	for _, packet := range packets {
		result := ScopeGradeResult{PacketID: packet.PacketID, Route: "proceed"}
		for _, mechanism := range packet.Mechanisms {
			row := ScopeGradeRow{MechanismID: mechanism.ID, Action: "keep", Check: "Verify that the selected behavior is present.", Attributions: map[string]ScopeAttribution{}}
			for _, id := range mechanism.TaskIDs {
				row.Attributions[id] = "direct"
			}
			for _, id := range mechanism.HunkIDs {
				row.Attributions[id] = "direct"
			}
			result.Rows = append(result.Rows, row)
		}
		results = append(results, result)
	}
	receipt, err := scopeGradeReceipt(in, packets, results)
	if err != nil || receipt.Route != "proceed" {
		t.Fatalf("proceed receipt for complete roster: %+v, %v", receipt, err)
	}
	return receipt
}

func TestTopScopeDesignCorrectionRefusesLostKeptDelivery(t *testing.T) {
	t.Parallel()
	const task = "r.1"
	size := TaskSize{Files: []string{"player.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	const check = "- [ ] Playback exits cleanly."
	const kept = "Deliverable: Keep the Kettle as the only fuel."
	const removed = "Deliverable: Persist terminal stall history."
	const replacement = "Deliverable: Check finite write delays."
	original := testTopDesignProjection(t, "r", ScopeGradeInput{
		Checkpoint: "pre-code", Head: "head", PersonRequest: "Play the story and exit cleanly.",
	}, testTopDesignTask("r", task, "Player", kept+"\n"+removed+"\n"+check, size))
	partition := &ScopeGradePartition{Replacement: "Check finite write delays.", DirectCheck: "Playback exits cleanly.",
		Kept: []string{task + ":check:1", task + ":deliverable:1", task + ":path:1"}, Replaced: []string{task + ":deliverable:2"}}
	decision := topScopeDecision{Input: original, Redirect: true,
		Output: scopeGateOutput{Receipt: ScopeGradeReceipt{Partition: partition}}}
	for _, tc := range []struct {
		name, description string
		ok                bool
	}{
		{"retained delivery at a different position", replacement + "\n" + kept + "\n" + check, true},
		{"omitted", replacement + "\n" + check, false},
		{"relegated to rationale", replacement + "\n" + check + "\n## Rationale\n" + kept, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			plan := designGraphPlan{Ops: []designGraphOp{{Kind: "update-task", ID: task,
				Parent: "r", Behavior: partition.Replacement, Item: &designGraphTask{
					Title: "Player", Description: tc.description, Size: &size,
				}}}}
			if err := validateTopDesignCorrection(decision, plan); (err == nil) != tc.ok {
				t.Fatalf("kept delivery validation = %v, want success %v", err, tc.ok)
			}
		})
	}
}

// A fix bead's bookkeeping lines are provenance, not work: the ledger entry
// trailer, the not-landed line and the covered finding key. r3-sol rewind9
// (seq 2986): "entry: 76722a2a50ee seq: 60" was graded alone as a work item
// with no contract, and its unit's stop held the design.
func TestTopScopeDesignSkipsFixBeadBookkeeping(t *testing.T) {
	t.Parallel()
	row := testTopDesignTask("r", "r.1", "Fix player", "Return the timeout error.\n"+entryLine("76722a2a50ee", 60)+"\nnot landed: rejected at review\nCovers: 76722a2a50ee\n\nAcceptance:\n- [ ] Run the timeout test.",
		TaskSize{Files: []string{"player.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}})
	in := testTopDesignProjection(t, "r", ScopeGradeInput{Checkpoint: "pre-code", Head: "head", PersonRequest: "Return timeouts."}, row)
	var behaviors []string
	for _, work := range in.Next {
		if work.Operation == "deliver described behavior" {
			behaviors = append(behaviors, work.Behavior)
		}
	}
	if !slices.Equal(behaviors, []string{"Return the timeout error."}) {
		t.Fatalf("described behavior = %q, want only the work line", behaviors)
	}
}
