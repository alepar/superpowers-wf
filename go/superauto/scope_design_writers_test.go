package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

const scopedRollbackRequest = "Exercise rollback on the existing path."
const scopedRollbackTask = "Deliverable: Exercise rollback on the existing path.\nAcceptance:\n- [ ] Run the direct rollback check."

func scopedRollbackSteps() []wftest.Step {
	steps := designThroughCoverage()
	steps[0] = wftest.SubmitAt("RootBrainstorm", checkerRootBrainstorm(scopedRollbackRequest))
	steps[len(steps)-1] = wftest.SubmitAt("CoverageApply", coverageApplied{
		Operations: []designGraphOp{{
			Kind: "create-task", ID: "e1.rollback", Parent: "e1", Behavior: scopedRollbackRequest,
			Item: &designGraphTask{Title: "Add rollback check", Description: scopedRollbackTask, Size: leafSizeForTest()},
		}},
	})
	return steps
}

func scopedRollbackWorld(t *testing.T) *wftest.World {
	t.Helper()
	w := designWorld()
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if raw, ok := checkerBaselineRead(d, scopedRollbackRequest); ok {
				return raw, true
			}
			return next(d)
		}
	})
	mockScopeBaseline(t, w, "headsha", scopedRollbackRequest, checkerBaselineSpec(scopedRollbackRequest))
	return w
}

func scopedGradeRead(d wf.ObservationDesc) []string {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	_ = json.Unmarshal(raw, &argv)
	if d.Adapter != "shell" || len(argv) != 7 || argv[3] != "scope-grade-read" {
		return nil
	}
	return argv
}

func TestAutoDesignCoverageOffersMaterialChangeBeforeRelease(t *testing.T) {
	t.Parallel()
	w := scopedRollbackWorld(t)
	wftest.Exit(w, 0, "bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace")
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if scopedGradeRead(d) != nil {
				raw, _ := json.Marshal(shell.Result{Stdout: "0\n"})
				return raw, true
			}
			return next(d)
		}
	})
	opts := Options{Autonomous: true}
	tr := runDesignInMode(t, "", opts, w, map[string]string{"goal": scopedRollbackRequest}, true, scopedRollbackSteps()...)
	if len(issued(t, tr, "ScopeGradeReview")) != 1 || slices.Contains(tr.Route(), "super-design/CoverageScope") {
		t.Fatalf("coverage failed to wait for an independent scope grade: %v", tr.Route())
	}
}

func TestAutoDesignCoverageReleasesOnlyAfterTheApprovedTaskIsReadBack(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		readBack bool
	}{
		{"tracker confirms task", true},
		{"tracker loses task", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := scopedRollbackWorld(t)
			graded, wrote := false, false
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if info := scopedGradeRead(d); info != nil {
						graded = true
						receipt, _ := json.Marshal(scopeGateOutput{BaselineIdentity: scopeBaselineFixtureIdentity(scopedRollbackRequest, checkerBaselineSpec(scopedRollbackRequest)), Receipt: ScopeGradeReceipt{
							CandidateID: info[5], Head: "headsha", Checkpoint: "CoverageApply", Route: "proceed",
						}})
						raw, _ := json.Marshal(shell.Result{Stdout: fmt.Sprintf("0\n%s", receipt)})
						return raw, true
					}
					if wrote && tc.readBack {
						if out, ok := gateRead(d, map[string]any{
							"id": "e1.rollback", "parent": "e1", "title": "Add rollback check", "description": scopedRollbackTask,
							"status": "open", "issue_type": "task", "labels": []string{"sp:e1"},
							"metadata": map[string]any{"sp_size": leafSizeForTest()},
						}); ok {
							return out, true
						}
					}
					return next(d)
				}
			})
			wftest.OnApply(w, func(e wf.ExternalEffect) {
				var args []string
				raw, _ := json.Marshal(e.Args["argv"])
				_ = json.Unmarshal(raw, &args)
				if len(args) < 4 || args[3] != "scope-graph-create" {
					return
				}
				if !graded || wrote || args[4] != "e1.rollback" || args[5] != "e1" || args[6] != "sp:e1" {
					t.Errorf("unexpected approved effect at tracker boundary: %v", args)
				}
				wrote = true
			})
			opts := Options{Autonomous: true}
			tr := runDesignInMode(t, "", opts, w, map[string]string{"goal": scopedRollbackRequest}, true, scopedRollbackSteps()...)
			if !wrote || slices.Contains(tr.Route(), "super-design/CoverageScope") != tc.readBack {
				t.Fatalf("coverage release or exact tracker write did not match read-back %v: %v", tc.readBack, tr.Route())
			}
		})
	}
}

func TestScopeGraphQuarantinesConcurrentHumanChangesWithoutWrites(t *testing.T) {
	t.Parallel()
	producer := map[string]any{"id": "e1.producer", "title": "producer", "status": "open", "issue_type": "task", "parent": "e1"}
	consumer := map[string]any{"id": "e1.consumer", "title": "consumer", "status": "open", "issue_type": "task", "parent": "e1"}
	before := scopedTrackerBaseline(mustGateTree(`{"root":"e1","tree":[
		{"id":"e1.producer","title":"producer","status":"open","issue_type":"task","parent":"e1"},
		{"id":"e1.consumer","title":"consumer","status":"open","issue_type":"task","parent":"e1"}
	]}`))
	for _, tc := range []struct {
		name string
		tree []map[string]any
	}{
		{"task", []map[string]any{producer, consumer, {"id": "e1.human", "title": "person task", "status": "open", "issue_type": "task", "parent": "e1"}}},
		{"dependency", []map[string]any{producer, {
			"id": "e1.consumer", "title": "consumer", "status": "open", "issue_type": "task", "parent": "e1",
			"dependencies": []map[string]string{{"type": "blocks", "depends_on_id": "e1.producer"}},
		}}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			type Capture struct{}
			type Change struct{}
			type Handback struct{}
			type Released struct{}
			d := wf.New("scope-graph-human-change-test")
			capture := wf.NewCompute[Capture](d, func(wf.Ctx) (trackerBaseline, error) { return before, nil })
			handback := wf.NewTerminal[Handback](d, wf.Stopped)
			released := wf.NewTerminal[Released](d, wf.Success)
			writer := buildScopeGraphWriter[Change](d, "HumanChange", "e1", designGraphScope{Worktree: "{integrationWorktree}"}, handback,
				func(c wf.Ctx) trackerBaseline { return wf.ComputedOf(c, capture) },
				func(wf.Ctx) designGraphPlan { return designGraphPlan{} }, nil, nil, nil, nil)
			capture.ThenTo(writer.Prepare, "audit tracker before applying proposed changes")
			writer.Done.ThenTo(released, "tracker released")
			w := designWorld()
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if raw, ok := gateRead(d, tc.tree...); ok {
						return raw, true
					}
					return next(d)
				}
			})
			tr := wftest.New(d, wftest.WithTB(t), wftest.WithWorld(w), wftest.WithParams(map[string]string{
				"records": t.TempDir(), "workdir": ".", "integrationWorktree": ".", "slug": "human-change",
				HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: "",
			})).Run(wftest.Resume())
			if tr.Terminal() != "Handback" {
				t.Fatalf("concurrent human %s released the tracker: %v", tc.name, tr.Route())
			}
			for _, effect := range wftest.Applied(w) {
				args := argvString(effect)
				if strings.Contains(args, "scope-graph-close") || strings.Contains(args, "scope-graph-unlink") {
					t.Errorf("writer attempted to undo a concurrent human %s: %s", tc.name, args)
				}
			}
		})
	}
}

func TestScopeGraphReadBackAllowsOnlyApprovedDependencyAndRationale(t *testing.T) {
	t.Parallel()
	before := mustGateTree(`{"root":"e1","tree":[
		{"id":"e1.producer","title":"producer","status":"open"},
		{"id":"e1.consumer","title":"consumer","status":"open","description":"Read rollback state."}
	]}`)
	after := mustGateTree(`{"root":"e1","tree":[
		{"id":"e1.producer","title":"producer","status":"open"},
		{"id":"e1.consumer","title":"consumer","status":"open",
			"description":"Read rollback state.\nblocked-by e1.producer: consumes rollback state",
			"dependencies":[{"type":"blocks","depends_on_id":"e1.producer"}]}
	]}`)
	plan := designGraphPlan{Ops: []designGraphOp{{Kind: "add-dependency", ID: "e1.consumer", Endpoint: "e1.producer", Artifact: "rollback state"}}}
	if err := verifyDesignGraphWrite(scopedTrackerBaseline(before), after, plan); err != nil {
		t.Fatalf("approved dependency and its rationale failed read-back: %v", err)
	}
	after.Beads[1].content = `{"id":"e1.consumer","title":"consumer","status":"open","description":"UNAPPROVED\nblocked-by e1.producer: consumes rollback state"}`
	if err := verifyDesignGraphWrite(scopedTrackerBaseline(before), after, plan); err == nil {
		t.Fatal("read-back accepted a concurrent rewrite of the task description")
	}
}

func TestScopeGraphRejectsSpecSummaryWithoutCommittedDiff(t *testing.T) {
	t.Parallel()
	const before = "# Design\n\n## Requirements\n\n- Write results to stdout.\n"
	edit := designScopedSpecEdit{
		Path: "docs/superpowers/specs/demo/demo-design.md", BeforeSHA256: baselineDigest(before),
		Replacement: before + "- Require a persistent database for every run.\n",
		Behavior:    "Clarify output wording.", FindingIDs: []string{"finding:wording"},
	}
	plan := designGraphPlan{SpecEdits: []designScopedSpecEdit{edit}}
	tree := mustGateTree(`{"root":"e1","tree":[]}`)
	if err := designGraphCheckPlan(plan, tree, false); err != nil {
		t.Fatalf("expected structurally valid probe: %v", err)
	}
	req := graphScopeRequest("probe", "Write results to stdout.", checkExampleHead, scopedTrackerBaseline(tree), plan)
	if _, err := packScopeGrade(req); err == nil {
		t.Fatal("sealed a spec edit whose actual persistent-database requirement never reached the grader")
	}
}

func TestScopeGraphProjectsTheTaskContract(t *testing.T) {
	t.Parallel()
	const description = "Deliverable: Persist a database for every run.\nAcceptance:\n- [ ] Restart and inspect the durable row."
	plan := designGraphPlan{Ops: []designGraphOp{{
		Kind: "create-task", ID: "e1.storage", Parent: "e1", Behavior: "Clarify output wording.",
		Item: &designGraphTask{Title: "Storage", Description: description, Size: leafSizeForTest(),
			Owns: []string{"durable run schema"}, Consumes: []string{"opened database"}},
	}}}
	tree := mustGateTree(`{"root":"e1","tree":[]}`)
	req := graphScopeRequest("probe", "Write results to stdout.", checkExampleHead, scopedTrackerBaseline(tree), plan)
	packets, err := packScopeGrade(req)
	if err != nil || len(packets) != 1 {
		t.Fatalf("explicit task contract was not projected: %v", err)
	}
	raw, err := json.Marshal(packets[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Persist a database for every run.", "durable run schema", "opened database", "Restart and inspect the durable row."} {
		if !strings.Contains(string(raw), want) {
			t.Errorf("sealed task omitted %q", want)
		}
	}
}

func TestScopeDesignSpecProjectionUsesCommittedBytesAndPreservesLaunchBaseline(t *testing.T) {
	t.Parallel()
	f := newAmendGitFixture(t)
	const name = "docs/superpowers/specs/demo/demo-design.md"
	const requirements = "\n## Requirements\n\n- Write results to stdout.\n"
	before := checkerBaselineSpec("Write results to stdout.") + requirements
	if err := os.MkdirAll(filepath.Dir(filepath.Join(f.repo, name)), 0o755); err != nil {
		t.Fatal(err)
	}
	f.write(name, before, 0o644)
	f.git("add", name)
	f.git("commit", "-m", "accept run spec")
	head := f.git("rev-parse", "HEAD")
	f.write(name, "dirty uncommitted text\n", 0o644)
	cmd := scopeDesignSpecTreeCommand(t, f.repo, "demo")
	raw, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	var source scopeDesignSpecTree
	if err := json.Unmarshal(raw, &source); err != nil {
		t.Fatal(err)
	}
	edit := designScopedSpecEdit{Path: name, BeforeSHA256: baselineDigest(before),
		Replacement: before + "- Require a persistent database for every run.\n",
		Behavior:    "Clarify output wording.", FindingIDs: []string{"finding:wording"}}
	tree := mustGateTree(`{"root":"e1","tree":[]}`)
	request := func(edit designScopedSpecEdit) ScopeGradeInput {
		plan := designGraphPlan{SpecEdits: []designScopedSpecEdit{edit}}
		return graphScopeRequest("probe", "Write results to stdout.", head, scopedTrackerBaseline(tree), plan,
			scopeGraphProjection{Tree: tree, Specs: source})
	}
	packets, err := packScopeGrade(request(edit))
	if err != nil || len(packets) != 1 || len(packets[0].Current.Diff) != 1 {
		t.Fatalf("committed spec projection was incomplete: %v, %v", packets, err)
	}
	hunk := packets[0].Current.Diff[0]
	if hunk.Excerpt != "+- Require a persistent database for every run." || hunk.Added != 1 || hunk.Deleted != 0 {
		t.Fatalf("grader did not receive the operative spec diff: %+v", hunk)
	}
	edit.Replacement = strings.Replace(edit.Replacement, "- B1 ·", "- B2 ·", 1)
	if _, err := packScopeGrade(request(edit)); err == nil {
		t.Fatal("sealed an edit that changed the accepted launch baseline")
	}
}

func TestScopeDesignSpecCommitChecksBytesAndLeavesUnrelatedIndex(t *testing.T) {
	t.Parallel()
	f := newAmendGitFixture(t)
	const path, approved = "root-design.md", "approved root\n"
	publish := func() error {
		cmd := exec.Command("bash", "-c", scopeDesignSpecCommitScript, "scope-design-spec-commit",
			f.parent, "refs/heads/run/amend", "approved design fix")
		cmd.Dir = f.repo
		cmd.Stdin = strings.NewReader(fmt.Sprintf("%s\x00%s\x00", scopeGradeDigest([]byte(approved)), path))
		out, err := cmd.CombinedOutput()
		if err != nil {
			return fmt.Errorf("%w: %s", err, out)
		}
		return nil
	}
	f.write("unrelated.txt", "staged unrelated\n", 0o644)
	f.git("add", "unrelated.txt")
	f.write(path, "different unapproved bytes\n", 0o644)
	if err := publish(); err == nil || f.git("rev-parse", "HEAD") != f.parent {
		t.Fatalf("changed spec was published: %v", err)
	}
	f.write(path, approved, 0o644)
	if err := publish(); err != nil {
		t.Fatal(err)
	}
	tip := f.git("rev-parse", "HEAD")
	if tip == f.parent || f.git("show", "HEAD:"+path) != "approved root" ||
		f.git("show", "HEAD:unrelated.txt") != "original unrelated" ||
		f.git("diff", "--cached", "--name-only") != "unrelated.txt" {
		t.Fatal("publication changed the wrong tree or index paths")
	}
	if err := publish(); err != nil || f.git("rev-parse", "HEAD") != tip {
		t.Fatalf("exact publication replay did not reuse the committed tree: %v", err)
	}
}

// An obligation is the evidence for admitting new work, so a required-obligation
// plan asks for it on created tasks and added dependencies only. An update to an
// existing task carries none (sw-2pax: CoverageApply's update-task was
// quarantined for a missing obligation the prompt and admission never ask for).
func TestScopeGraphRequiresObligationOnlyForNewWork(t *testing.T) {
	t.Parallel()
	tree := mustGateTree(`{"root":"e1","tree":[
		{"id":"e1","title":"root","status":"open","issue_type":"epic"},
		{"id":"e1.1","title":"scouts","status":"open","issue_type":"task","parent":"e1"}
	]}`)
	item := func(obligation *Obligation) *designGraphTask {
		return &designGraphTask{Title: "Scouts", Description: "Deliverable: scouts.\nAcceptance:\n- [ ] Run the suite.",
			Size: leafSizeForTest(), Owns: []string{"scout roster"}, Obligation: obligation}
	}
	update := designGraphOp{Kind: "update-task", ID: "e1.1", Parent: "e1", Behavior: "Tighten the scout contract.", Item: item(nil)}
	if err := designGraphCheckPlan(designGraphPlan{Ops: []designGraphOp{update}}, tree, true); err != nil {
		t.Fatalf("update-task without an obligation was refused: %v", err)
	}
	create := designGraphOp{Kind: "create-task", ID: "e1.2", Parent: "e1", Behavior: "Add the routing fix.", Item: item(nil)}
	if err := designGraphCheckPlan(designGraphPlan{Ops: []designGraphOp{create}}, tree, true); err == nil {
		t.Fatal("create-task without an obligation was admitted under requireObligation")
	}
	create.Item = item(&Obligation{Requirement: "R1", Failure: "keys collide", DirectCheck: "ran the consumer"})
	if err := designGraphCheckPlan(designGraphPlan{Ops: []designGraphOp{update, create}}, tree, true); err != nil {
		t.Fatalf("create-task with an obligation was refused: %v", err)
	}
}

// scopeDesignSpecTreeCommand is the definition's committed-spec read with
// {assets} bound to this checkout's skills, {slug} to slug and
// {integrationWorktree} to repo. Any other {name} left in its argv is one the
// engine would try to bind, as it did {execFileSync} in an inline script.
func scopeDesignSpecTreeCommand(t *testing.T, repo, slug string) *exec.Cmd {
	t.Helper()
	skills, err := filepath.Abs("../../skills")
	if err != nil {
		t.Fatal(err)
	}
	desc := readScopeDesignSpecTree().Desc()
	if dir := desc.Args["dir"]; dir != "{integrationWorktree}" {
		t.Fatalf("committed-spec read runs in %v", dir)
	}
	var argv []string
	for _, a := range desc.Args["argv"].([]string) {
		a = strings.NewReplacer("{assets}", skills, "{slug}", slug).Replace(a)
		if m := regexp.MustCompile(`\{[A-Za-z][A-Za-z0-9_.-]*\}`).FindString(a); m != "" {
			t.Fatalf("committed-spec read argv %q holds placeholder %s", a, m)
		}
		argv = append(argv, a)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = repo
	return cmd
}
