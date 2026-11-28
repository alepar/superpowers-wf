package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestTopScopeGatesInterceptProtectedRoutes(t *testing.T) {
	t.Parallel()
	view := topView(t)
	for _, tc := range []struct {
		from      string
		forbidden []string
		gate      string
	}{
		{"Design", []string{"Code"}, "ScopeGradeDesign"},
		{"ResumeDiscovery", []string{"Code"}, "ScopeGradeDesign"},
		{"CodeLanded", nil, "ScopeGradeFirstReview"},
		{"RegressionItems", []string{"RegressionGated", "RegressionBlockedGated"}, "ScopeGradeRegression"},
		{"SweepDiagnosis", []string{"SweepRepairBeads"}, "ScopeGradeSweep"},
		{"FileFixBeads", []string{"FixWire"}, "ScopeGradeFix"},
	} {
		t.Run(tc.from, func(t *testing.T) {
			state := findState(t, view, tc.from)
			found := false
			for _, edge := range state.Edges {
				if slices.Contains(tc.forbidden, edge.To) && edge.Label != "verify already filed repairs" {
					t.Errorf("%s bypasses grading on edge to %s", tc.from, edge.To)
				}
				if edge.Label == "verify already filed repairs" && len(edge.Effects) != 0 {
					t.Errorf("existing repair verification writes effects before a receipt: %v", edge.Effects)
				}
				if edge.To == tc.gate {
					found = true
					for _, effect := range edge.Effects {
						if strings.HasPrefix(effect, "bd.") || strings.HasPrefix(effect, "inc ") || strings.Contains(effect, "run-phase/") {
							t.Errorf("%s performs protected effect %s before grading", tc.from, effect)
						}
					}
				}
			}
			if !found {
				t.Errorf("%s does not reach %s", tc.from, tc.gate)
			}
		})
	}
}

func TestTopScopePatchDoesNotProjectUnknownBlockCommentContext(t *testing.T) {
	t.Parallel()
	diff := "diff --git a/f.go b/f.go\nindex aaaa..bbbb 100644\n--- a/f.go\n+++ b/f.go\n@@ -5 +5 @@\n-* previous canary\n+* arbitrary rationale canary\n"
	hunks, incomplete := topScopeHunks(diff)
	if len(hunks) != 1 || hunks[0].Excerpt != "" || len(incomplete) != 1 {
		t.Fatalf("unavailable lexical context escaped projection guard: %+v, %v", hunks, incomplete)
	}
}

func TestTopScopeFrozenPatchProjectsOperativeSource(t *testing.T) {
	t.Parallel()
	dir := gitRepo(t, "main")
	git := func(args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v: %s", args, err, out)
		}
	}
	write := func(name, text string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("f.go", "package app\n/* notes\nprevious canary\n*/\nfunc run() int { return 1 }\n")
	write("worker.mjs", "export const timeout = 1; // previous rationale\n")
	write("check.sh", "#!/usr/bin/env bash\nprintf '%s' one # previous rationale\n")
	write("behavior.md", "# Flow\n## Rationale\nprevious rationale\n## Acceptance\n- Exit status is 1.\n")
	git("add", ".")
	git("commit", "-m", "base source")
	git("switch", "-c", "candidate")
	write("f.go", "package app\n/* notes\nnew canary\n*/\nfunc run() int { return 2 }\n")
	write("worker.mjs", "export const timeout = 2; // new rationale\n")
	write("check.sh", "#!/usr/bin/env bash\nprintf '%s' two # new rationale\n")
	write("behavior.md", "# Flow\n## Rationale\nnew rationale\n## Acceptance\n- Exit status is 2.\n")
	git("add", ".")
	git("commit", "-m", "candidate source")
	cmd, _ := scopePatchCmd(t, "main")
	cmd.Dir = dir
	data, err := cmd.Output()
	if err != nil {
		t.Fatalf("freeze diff: %v", err)
	}
	base, head, diff, _, blobs, ok := decodeTopReviewPatch(string(data))
	if !ok || base == head {
		t.Fatalf("invalid frozen Git diff: %s %s", base, head)
	}
	hunks, unresolved := topScopeHunks(diff, blobs)
	if len(unresolved) != 0 {
		t.Fatalf("unresolved source hunks: %v", unresolved)
	}
	byPath := map[string]string{}
	for _, hunk := range hunks {
		if strings.Contains(hunk.Excerpt, "canary") || strings.Contains(hunk.Excerpt, "rationale") {
			t.Errorf("comment or narrative entered the packet: %+v", hunk)
		}
		byPath[hunk.Path] += hunk.Excerpt
	}
	for file, operative := range map[string]string{
		"f.go": "return 2", "worker.mjs": "timeout = 2", "check.sh": "'%s' two", "behavior.md": "Exit status is 2.",
	} {
		if !strings.Contains(byPath[file], operative) {
			t.Errorf("missing operative change %q in %s: %q", operative, file, byPath[file])
		}
	}
}

func TestTopScopeGateRevalidatesHeadAndBaselineBeforeTrackerWrite(t *testing.T) {
	t.Parallel()
	type (
		ProbeGrade      struct{}
		ProbeApply      struct{}
		ProbeFiled      struct{}
		ProbeHeld       struct{}
		ProbeGradeAgent struct{}
	)
	for _, tc := range []struct {
		name                     string
		moveHead, changeBaseline bool
	}{{name: "exact"}, {name: "changed HEAD", moveHead: true}, {name: "changed accepted commit", changeBaseline: true}} {
		t.Run(tc.name, func(t *testing.T) {
			const request = "Require an exact receipt."
			w := newGateWorld()
			spec := checkerBaselineSpec(request)
			delivered := scopeBaselineFixture(request, spec)
			if tc.changeBaseline {
				delivered.Commit = strings.Repeat("f", 40)
			}
			head := git.Head("tree")
			reads := 0
			gateOnRead(w, func(observation wf.ObservationDesc) (json.RawMessage, bool) {
				if observation.Adapter != head.Desc().Adapter || observation.Op != head.Desc().Op {
					return nil, false
				}
				reads++
				tip := "approved-tip"
				if tc.moveHead && reads > 1 {
					tip = "changed-tip"
				}
				data, _ := json.Marshal(tip)
				return data, true
			})
			mockScopeBaselineDelivery(w, "approved-tip", spec, delivered)
			child := wf.New("scope-test-receipt")
			agent := wf.NewAgent[ProbeGradeAgent, bool](child)
			done := wf.NewTerminal[ScopeGradeProceed](child, wf.Success)
			wf.Yield(done, func(c wf.Ctx) scopeGateOutput {
				request := wf.InputOf[scopeGateInput](c).Request
				packets, err := packScopeGrade(request)
				if err != nil {
					return scopeGateOutput{Reason: err.Error()}
				}
				return scopeGateOutput{BaselineIdentity: scopeBaselineFixtureIdentity(request.PersonRequest, spec), Receipt: ScopeGradeReceipt{
					CandidateID: packets[0].CandidateID, Checkpoint: request.Checkpoint, Head: request.Head, Route: "proceed",
				}}
			})
			wf.Yield(wf.NewTerminal[ScopeGradeRedirect](child, wf.Stopped), func(wf.Ctx) scopeGateOutput { return scopeGateOutput{} })
			halt := wf.NewTerminal[ScopeGradeStop](child, wf.Stopped)
			wf.Yield(halt, func(wf.Ctx) scopeGateOutput { return scopeGateOutput{} })
			agent.Spec(wf.PromptText("Return the scope receipt"), wf.Attempts(1, agent.To(halt, "grader unavailable")))
			agent.ThenTo(done, "scope receipt issued")
			d := wf.New("scope-test-route")
			_, apply := topScopeGate[ProbeGrade, ProbeApply](d, wf.Typed[scopeGateInput, scopeGateOutput](child), func(c wf.Ctx) ScopeGradeInput {
				return topScopeRequest(c, head, request, "probe")
			}, head)
			proceed := apply.To(wf.NewTerminal[ProbeFiled](d, wf.Success), "approved tracker write").With(
				bd.Create(bd.IssueKey("sp:E1", "one repair"), designIssueIn("E1", "one repair", "bounded action", "sp:E1")))
			stop := apply.To(wf.NewTerminal[ProbeHeld](d, wf.Stopped), "stale approval held")
			apply.Route(func(out topScopeDecision, _ wf.Ctx) wf.Edge[ProbeApply] {
				if out.Approved {
					return proceed
				}
				return stop
			}, proceed, stop)
			tr := wftest.New(d, wftest.WithWorld(w), wftest.WithTB(t), wftest.WithParams(map[string]string{"records": t.TempDir(), "slug": "scope-test", "workdir": ".", "integrationWorktree": "."})).Run(wftest.Submit(agent, true))
			terminal := "ProbeFiled"
			if tc.moveHead || tc.changeBaseline {
				terminal = "ProbeHeld"
			}
			if tr.Terminal() != terminal {
				t.Fatalf("went to %s via %v, want %s", tr.Terminal(), tr.Route(), terminal)
			}
		})
	}
}

func TestTopScopeFixRejectsSplitDispositionOfReplacementAndItsFinding(t *testing.T) {
	t.Parallel()
	batch := topFixBeads{Items: []topPunchItem{{
		Key: "replacement", ScopeWork: &ScopeGradeWork{Operation: "bounded scope correction",
			Behavior: "Narrow the retry", Paths: []string{"retry.go"}, FindingIDs: []string{"original-finding"}},
	}}}
	decision := topScopeDecision{Redirect: true, Output: scopeGateOutput{Receipt: ScopeGradeReceipt{
		CandidateID: "approved-candidate", Partition: &ScopeGradePartition{
			Replaced: []string{"replacement"}, Kept: []string{"original-finding"},
			Replacement: "Remove duplicate retry", DirectCheck: "record the resulting exit",
		},
	}}}
	if _, err := reviseTopScopeFix(decision, batch); err == nil {
		t.Fatal("a replacement and its original finding got inconsistent scope dispositions")
	}
}

func TestTopScopeIntegratedReviewProjectsEvidenceWithoutProposingRepairs(t *testing.T) {
	t.Parallel()
	type (
		Projection struct{}
		Done       struct{}
	)
	world := newGateWorld()
	read := shell.Observe(shell.Run("test-integrated-review"))
	wftest.Set(world, read, shell.Result{Stdout: "reviewed-base\nreviewed-head\n0\n\n12\n{\"trees\":[]}\n"})
	source := shell.Observe(shell.Run("test-integrated-review-source"))
	code := CodeResult{InvocationID: "code",
		Review: wf.Ref[FinalReview]{Path: "final-review.md"}, ReviewResult: &FinalReview{Findings: []ReviewFinding{
			{Path: repoPath("retry.go"), Title: "Retry fires twice", LedgerID: "012345abcdef",
				Obligation: &Obligation{Requirement: "author requirement canary", Failure: "The second retry repeats the request.", DirectCheck: "Submit one request and count attempts."}},
			{Path: repoPath("worker.go"), Title: "Another reported failure", LedgerID: "abcdef012345", Detail: "unstructured author canary"},
			// An out-of-tree path ("/tmp/private.go") is refused at the
			// submission now (a typed RepoPath); a finding without one is
			// what still reaches here.
			{Title: "Unsafe path", LedgerID: "012345123456",
				Obligation: &Obligation{Failure: "unsafe path evidence canary", DirectCheck: "Look at the path."}},
		}}}
	raw, _ := json.Marshal(scopedReviewSource{Base: "reviewed-base", Head: "reviewed-head", ReviewSHA256: topScopeDigest(*code.ReviewResult)})
	wftest.Set(world, source, shell.Result{Stdout: string(raw)})
	var projected ScopeGradeInput
	d := wf.New("test-integrated-review")
	project := wf.NewCompute[Projection](d, func(c wf.Ctx) (ScopeGradeInput, error) {
		return topScopeReview(c, read, source, code, ScopeGradeInput{
			Checkpoint: "first-integrated-review", Head: "reviewed-head", PersonRequest: "Keep request retries bounded.",
		}), nil
	}).Observes(read, source)
	end := project.To(wf.NewTerminal[Done](d, wf.Success), "evidence projected")
	project.Route(func(out ScopeGradeInput, _ wf.Ctx) wf.Edge[Projection] {
		projected = out
		return end
	}, end)
	wftest.New(d, wftest.WithTB(t), wftest.WithWorld(world)).Run(wftest.Resume())
	// The observed review work is what a redirect here partitions; the
	// checkpoint is advisory, so it proposes no repair (sw-cl86).
	if len(projected.Next) != len(projected.Current.Plan) || len(projected.UnresolvedIDs) != 0 {
		t.Fatalf("current observations created proposed or incomplete work: %+v", projected)
	}
	if len(projected.Current.Plan) != 1 {
		t.Fatalf("current evidence = %+v, want the one structured observation", projected.Current.Plan)
	}
	item := projected.Current.Plan[0]
	if item.ID != "012345abcdef" || !slices.Equal(item.Paths, []string{"retry.go"}) ||
		item.Actual != "The second retry repeats the request." || item.Expected != "Submit one request and count attempts." {
		t.Errorf("projected evidence = %+v", item)
	}
	foundEvidence, foundOutstanding, foundUnsafe := false, false, false
	for _, m := range projected.Mechanisms {
		foundEvidence = foundEvidence || slices.Contains(m.TaskIDs, item.ID) && slices.Contains(m.FailureIDs, item.ID)
		foundOutstanding = foundOutstanding || slices.Contains(m.FailureIDs, "abcdef012345")
		foundUnsafe = foundUnsafe || slices.Contains(m.FailureIDs, "012345123456")
	}
	if !foundEvidence || !foundOutstanding || !foundUnsafe {
		t.Errorf("mechanisms %v lost observed or outstanding failure IDs", projected.Mechanisms)
	}
	if packets, err := packScopeGrade(projected); err != nil {
		t.Fatalf("observation did not fit the grader packet: %v", err)
	} else if raw, _ := json.Marshal(packets); strings.Contains(string(raw), "canary") || strings.Contains(string(raw), "/tmp/private.go") {
		t.Error("unstructured rationale or an out-of-tree path entered the grader packet")
	}
}

func TestTopScopeEvidenceDeliveryIsFootprintOnly(t *testing.T) {
	t.Parallel()
	diff := `diff --git a/evidence/report.md b/evidence/report.md
new file mode 100644
index 0000000..1234567
--- /dev/null
+++ b/evidence/report.md
@@ -0,0 +1,2 @@
+# Report
+Earlier analysis is private to the author.
`
	hunks, incomplete := topScopeHunks(diff)
	if len(hunks) != 1 || len(incomplete) != 0 || hunks[0].Path != "evidence/report.md" ||
		hunks[0].Added != 2 || hunks[0].Excerpt != "" {
		t.Fatalf("evidence footprint = %+v, unresolved = %v", hunks, incomplete)
	}
}

func TestTopScopeFixRetainsDeferredPrerequisiteAndReentry(t *testing.T) {
	t.Parallel()
	kept := ScopeGradeWork{ID: "keep", Operation: "repair", Paths: []string{"other.go"}, Expected: "check other"}
	replaced := ScopeGradeWork{ID: "replace", Operation: "repair", Paths: []string{"retry.go"}, Expected: "check retry"}
	deferred := ScopeGradeWork{ID: "defer", Operation: "repair", Paths: []string{"downstream.go"},
		Expected: "check downstream", FindingIDs: []string{"downstream-finding"}, BlockedBy: []string{"replace"}}
	batch := topFixBeads{Items: []topPunchItem{{Key: "keep", Item: "keep", ScopeWork: &kept}, {Key: "replace", Item: "replace", ScopeWork: &replaced}, {Key: "defer", Item: "defer", ScopeWork: &deferred}}}
	decision := topScopeDecision{Input: ScopeGradeInput{Next: []ScopeGradeWork{kept, replaced, deferred}}, Redirect: true,
		Output: scopeGateOutput{Receipt: ScopeGradeReceipt{CandidateID: "approved-candidate", Partition: &ScopeGradePartition{
			Kept: []string{"keep"}, Replaced: []string{"replace"}, Deferred: []string{"defer", "downstream-finding"},
			Replacement: "Remove duplicate retry", DirectCheck: "record the resulting exit",
			Deferrals: []ScopeGradeDeferral{{ID: "defer", Prerequisite: "replace", Reason: "Retry first", Reentry: "Check downstream after retry"},
				{ID: "downstream-finding", Prerequisite: "replace", Reason: "Retry first", Reentry: "Check downstream after retry"}},
		}}}}
	if err := checkScopeGradePartition(decision.Input.Next, *decision.Output.Receipt.Partition, false); err != nil {
		t.Fatalf("fixture must hold a valid redirect: %v", err)
	}
	got, err := reviseTopScopeFix(decision, batch)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Items) != 2 || got.Items[0].Key != "keep" || got.Items[1].ScopeWork.Expected != "record the resulting exit" {
		t.Fatalf("wrong writer work: %+v", got.Items)
	}
	data, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	for _, retained := range []string{"downstream-finding", "Check downstream after retry", `"prerequisite":"replace"`, "downstream.go"} {
		if !strings.Contains(string(data), retained) {
			t.Errorf("rewritten batch lost %q in %s", retained, data)
		}
	}
}
