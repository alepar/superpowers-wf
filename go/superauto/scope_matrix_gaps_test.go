package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// scopedTopRun is a top run on the real scoped superauto definition whose
// scope-grade reads replay replay, the scope patch an empty committed diff;
// the report sweep measures statuses in turn.
func scopedTopRun(t *testing.T, replay *scopeReplay, statuses ...string) (*topRun, *wf.Def) {
	t.Helper()
	r := newTopRun(t)
	repairWorld(t, r, statuses...)
	goal := r.params["goal"]
	spec := checkerBaselineSpec(goal)
	mockScopeBaseline(t, r.world, "tip1", goal, spec)
	replay.identity, replay.head = scopeBaselineFixtureIdentity(goal, spec), "tip1"
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if isArgvRead(d, topReviewPatchScript) {
				return marshalCheckerExample(shell.Result{Stdout: emptyScopePatch}), true
			}
			if raw, ok := replay.read(d); ok {
				return raw, true
			}
			if raw, ok := reviewedSourceRead(d); ok {
				return raw, true
			}
			if raw, ok := checkerScopeObservation(d); ok {
				return raw, true
			}
			return next(d)
		}
	})
	return r, buildDefinition(fakeDesign(), fakeCode(), fakeRoast(), fakeRedesign(), Finish(), false, true)
}

// reviewedCodeResult is a drained code launch whose final review is recorded,
// so the first integrated review can be graded and the code roast starts.
func reviewedCodeResult() CodeResult {
	res := drainedCodeResult()
	res.Review = wf.Ref[FinalReview]{Path: "final-review-code.md"}
	return res
}

// reviewedSourceRead answers the first integrated review's source receipt for
// reviewedCodeResult at base1..tip1.
func reviewedSourceRead(d wf.ObservationDesc) (json.RawMessage, bool) {
	var argv []string
	raw, _ := json.Marshal(d.Args["argv"])
	if d.Adapter != "shell" || json.Unmarshal(raw, &argv) != nil || len(argv) < 4 || argv[3] != "scope-final-review-source" {
		return nil, false
	}
	body, _ := json.Marshal(scopedReviewSource{Base: "base1", Head: "tip1", ReviewSHA256: topScopeDigest(*reviewedCodeResult().ReviewResult)})
	return marshalCheckerExample(shell.Result{Stdout: string(body)}), true
}

// routeReaches fails t unless route passes through want in order and never
// reaches any of never.
func routeReaches(t *testing.T, route, want, never []string) {
	t.Helper()
	at := 0
	for _, w := range want {
		i := slices.IndexFunc(route[at:], func(s string) bool { return s == w || strings.HasSuffix(s, "/"+w) })
		if i < 0 {
			t.Fatalf("route does not reach %s after %v: %v", w, route[:at], route)
		}
		at += i + 1
	}
	for _, n := range never {
		if slices.ContainsFunc(route, func(s string) bool { return s == n || strings.HasSuffix(s, "/"+n) }) {
			t.Fatalf("route reaches %s: %v", n, route)
		}
	}
}

// createdTitles is the titles of the bd.create effects applied, in order.
func createdTitles(w *wftest.World) []string {
	var titles []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "bd" || e.Op != "create" {
			continue
		}
		b, _ := json.Marshal(e.Args["issue"])
		var is bd.Issue
		_ = json.Unmarshal(b, &is)
		titles = append(titles, is.Title)
	}
	return titles
}

// trackCreatedBeads makes the epic's bead list base plus every bd.create the
// run applies, as the tracker would, so a filing's read-back finds it.
func trackCreatedBeads(w *wftest.World, base ...bd.Issue) {
	var created []bd.Issue
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Adapter != "bd" || e.Op != "create" {
			return
		}
		b, _ := json.Marshal(e.Args["issue"])
		var is bd.Issue
		_ = json.Unmarshal(b, &is)
		is.ID = fmt.Sprintf("N%d", len(created)+1)
		is.Status = bd.Open
		created = append(created, is)
	})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if d.Adapter != "bd" || d.Op != "list" || d.Args["label"] != "sp:E1" {
				return next(d)
			}
			out, _ := json.Marshal(slices.Concat(base, created))
			return out, true
		}
	})
}

// Regression site row: the converged roast's [fix-regression] batch is
// redirected, ScopeReviseRegression replaces the redirected regression with the
// bounded repair, the regrade approves it, and the run files the replacement
// and runs the regression pass (sw-e1ad, the sw-cl86 matrix).
func TestScopeOutcomeMatrixRegressionRedirect(t *testing.T) {
	t.Parallel()
	finding := ReportFinding{Severity: "Blocking", Location: "a.go:1", Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("a.go")}, Claim: "[fix-regression] nil deref", Evidence: "go test fails",
		Obligation: &Obligation{Requirement: "B1", Failure: "Parse dereferences a nil config.", DirectCheck: "Run TestParseNil."}}
	work := topScopeRegressionWork(regressionItem{Key: roastFindingKey(finding), Work: topScopeObservedFix(finding.Obligation, finding.Paths)}, "E1")
	replay := &scopeReplay{routes: map[string][]string{"before-regression-filing": {"redirect", "proceed"}},
		partition: map[string]*ScopeGradePartition{"before-regression-filing": {Replaced: []string{work.ID},
			Replacement: "Return the nil-config error from Parse only.", DirectCheck: "Run TestParseNil."}}}
	r, def := scopedTopRun(t, replay, "pass")
	res, _ := json.Marshal(roastResult("Blocking", []string{"converged"}, finding))
	wftest.Set(r.world, shell.Observe(shell.Run("cat", roastReportJSONPathOf(topReport1))), shell.Result{Stdout: string(res)})
	wftest.Set(r.world, roastResultObservation(roastReportJSONPathOf(topReport1)), shell.Result{Stdout: string(res)})
	steps := append([]wftest.Step{designDone(), wftest.SubmitAt("fakeCodeRun", reviewedCodeResult()), roastRound(Converged, 0, topReport1),
		wftest.SubmitAt("fakeCodeRun", reviewedCodeResult())}, reportSteps()...)
	tr := wftest.New(def, wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(r.skills), wftest.WithParams(r.params),
		wftest.WithWorld(r.world), wftest.WithTB(t)).Run(steps...)
	routeReaches(t, tr.Route(),
		[]string{"RegressionItems", "ScopeApplyRegression", "ScopeReviseRegression", "ScopeApplyRegression", "RegressionPass", "FinalSHAGate"},
		[]string{"ReportStalled"})
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done", tr.Terminal())
	}
	// The replacement is filed in place of the redirected regression, never
	// beside it.
	titles := createdTitles(r.world)
	if len(titles) != 1 || !strings.HasPrefix(titles[0], "fix-regression-1: scope-correction:") {
		t.Fatalf("filed %v, want only the scope replacement of the regression", titles)
	}
}

// Fix site row: the first code roast's fix batch is redirected,
// ScopeReviseFix replaces the redirected fix with the bounded repair, the
// regrade approves it, the replacement is filed and super-code runs it, and
// the second roast converges (sw-e1ad, the sw-cl86 matrix).
func TestScopeOutcomeMatrixFixRedirect(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Blocking", "a.go:1")
	f := roastIn(rf.Location, rf.Claim, string(rf.Severity))
	f.Obligation = &Obligation{Requirement: "B1", Failure: "Parse dereferences a nil config.", DirectCheck: "Run TestParseNil."}
	ledger := ""
	replay := &scopeReplay{routes: map[string][]string{"before-code-fix-filing": {"redirect", "proceed"}},
		// The grader is shown the fix by its entry's ID: F1, the run's first
		// recorded finding.
		partition: map[string]*ScopeGradePartition{"before-code-fix-filing": {Replaced: []string{"F1"},
			Replacement: "Return the nil-config error from Parse only.", DirectCheck: "Run TestParseNil."}}}
	r, def := scopedTopRun(t, replay, "pass")
	codeLedgerWorld(t, r, &ledger)
	codeRoundsNeverConverge(r, 1, rf)
	trackCreatedBeads(r.world, bd.Issue{ID: "S1", Title: "Integration sweep: demo"}, bd.Issue{ID: "G1", Title: "Gate: fix loop exited"})
	r.verdictClean(topReport2)
	plan := fixPlan{Fixes: []plannedFix{{Entry: f.ID, Change: "Return the parse error when the config is nil.", Files: []string{"a.go"}}}}
	steps := append([]wftest.Step{designDone(), wftest.SubmitAt("fakeCodeRun", reviewedCodeResult()),
		codePlanRoast(t, &ledger, 1, f),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep(),
		wftest.SubmitAt("CodeFixPropose", plan), wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{}}),
		wftest.SubmitAt("fakeCodeRun", reviewedCodeResult()),
		roastRound(Converged, 0, topReport2),
	}, reportSteps()...)
	tr := wftest.New(def, wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(r.skills), wftest.WithParams(r.params),
		wftest.WithWorld(r.world), wftest.WithTB(t)).Run(steps...)
	routeReaches(t, tr.Route(),
		[]string{"FileFixBeads", "ScopeApplyFix", "ScopeReviseFix", "ScopeApplyFix", "FixWire", "ReenterCode", "RoastCode", "FinalSHAGate"},
		[]string{"ScopeFixHold", "ReportStalled"})
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done", tr.Terminal())
	}
	// The replacement is filed in place of the redirected fix, never beside it.
	titles := createdTitles(r.world)
	if len(titles) != 1 || !strings.HasPrefix(titles[0], "fix-code-1: scope-fix:") {
		t.Fatalf("filed %v, want only the scope replacement of the fix", titles)
	}
}

// correctionTree is the epic's tree: E1.t1 as the design left it or, once a
// correction is applied, as that correction wrote it, and E1.t2, which no
// correction touches. The design left a need this linux host cannot meet on
// the task named by stray, a graph finding the corrector's submission check
// lets through because the correction does not add it.
func correctionTree(applied *designGraphOp, stray string) []map[string]any {
	task := func(id string) map[string]any {
		metadata := map[string]any{"sp_size": leafSizeForTest()}
		if id == stray {
			metadata["sp_needs"] = []string{"os:darwin"}
		}
		return map[string]any{"id": id, "parent": "E1", "title": "Task " + id, "description": scopedRollbackTask, "status": "open",
			"issue_type": "task", "labels": []string{"sp:E1"}, "metadata": metadata}
	}
	t1, t2 := task("E1.t1"), task("E1.t2")
	if applied != nil {
		var metadata map[string]any
		_ = json.Unmarshal([]byte(designGraphMetadata(*applied)), &metadata)
		t1["title"], t1["description"], t1["metadata"] = applied.Item.Title, applied.Item.Description, metadata
	}
	return []map[string]any{{"id": "E1", "title": "demo", "status": "open", "issue_type": "epic", "labels": []string{"sp:E1"}}, t1, t2}
}

const correctedRollbackTask = "Deliverable: Exercise only the named rollback path.\nAcceptance:\n- [ ] Run the direct rollback check."

// Repair-round rows (sw-7f5b) on the real scoped superauto definition: the
// design hand-off redirects, the corrector rewrites the redirected task, and
// the tree the applied correction leaves still carries a graph finding the
// design left. ScopeCorrectionGate sends the findings back to the corrector
// once. A repair that clears them is regraded and goes on to Code; findings
// that survive the round are recorded open in the root's promotion ledger,
// and the design is still regraded and goes on to Code (sw-e1ad, the sw-cl86
// matrix).
func TestScopeOutcomeMatrixCorrectionRepairRound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		stray string // the task the design left the unmeetable need on
		exit  string // the second gate's route
		want  []string
		never []string
	}{
		// The corrector keeps the redirected task's need, then drops it in the
		// repair round.
		{name: "sound repair", stray: "E1.t1", exit: "corrected tree sound: regrade the design",
			want:  []string{"ScopeCorrectDesign", "ScopeCorrectionGate", "ScopeRetainDesign", "ScopeCorrectDesign", "ScopeCorrectionGate", "ScopeGradeDesign", "ScopeApplyDesign", "fakeCodeRun"},
			never: []string{"StopDesign"}},
		// The finding is on a task outside the correction's partition.
		{name: "findings survive the repair round", stray: "E1.t2", exit: "graph findings survive the repair round: record them open and regrade",
			want:  []string{"ScopeCorrectDesign", "ScopeCorrectionGate", "ScopeRetainDesign", "ScopeCorrectDesign", "ScopeCorrectionGate", "ScopeGradeDesign", "ScopeApplyDesign", "fakeCodeRun"},
			never: []string{"StopDesign"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dump, _ := json.Marshal(map[string]any{"root": "E1", "reviewParent": "E1", "os": "linux", "arch": "amd64", "network": "available", "devices": "", "tree": correctionTree(nil, tc.stray)})
			before, err := parseGateDump(dump)
			if err != nil {
				t.Fatal(err)
			}
			var projected ScopeGradeInput
			for _, b := range before.Beads {
				if b.ID == "E1.t1" || b.ID == "E1.t2" {
					projectTopDesignTask(&projected, b)
				}
			}
			if len(projected.Current.Plan) == 0 {
				t.Fatalf("the fixture task projects no work: %+v", projected)
			}
			var replaced, kept []string
			for _, w := range projected.Current.Plan {
				if w.TaskID == "E1.t1" {
					replaced = append(replaced, w.ID)
				} else {
					kept = append(kept, w.ID)
				}
			}
			replay := &scopeReplay{routes: map[string][]string{"pre-code": {"redirect", "proceed"}},
				partition: map[string]*ScopeGradePartition{"pre-code": {Replaced: replaced, Kept: kept,
					Replacement: "Exercise only the named rollback path.", DirectCheck: "Run the direct rollback check."}}}
			r, def := scopedTopRun(t, replay, "pass")
			first := designGraphOp{Kind: "update-task", ID: "E1.t1", Parent: "E1", Behavior: "Exercise only the named rollback path.",
				Item: &designGraphTask{Title: "Task E1.t1", Description: correctedRollbackTask, Size: leafSizeForTest()}}
			if tc.stray == "E1.t1" {
				first.Needs = []string{"os:darwin"}
			}
			repair := first
			repair.Needs = nil
			plans := []designGraphOp{first, repair}
			writes := 0
			wftest.OnApply(r.world, func(e wf.ExternalEffect) {
				var argv []string
				raw, _ := json.Marshal(e.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				if len(argv) > 2 && argv[0] == "bd" && argv[1] == "update" && argv[2] == "E1.t1" {
					writes++
				}
			})
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					var applied *designGraphOp
					if writes > 0 {
						applied = &plans[min(writes, 2)-1]
					}
					if out, ok := gateRead(d, correctionTree(applied, tc.stray)...); ok {
						return out, true
					}
					return next(d)
				}
			})
			tr := wftest.New(def, wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(r.skills), wftest.WithParams(r.params),
				wftest.WithWorld(r.world), wftest.WithTB(t)).Run(designDone(),
				wftest.SubmitAt("ScopeCorrectDesign", designGraphPlan{Ops: []designGraphOp{first}}),
				wftest.SubmitAt("ScopeCorrectDesign", designGraphPlan{Ops: []designGraphOp{repair}}))
			routeReaches(t, tr.Route(), tc.want, tc.never)
			var exits []string
			for _, rec := range tr.Journal() {
				if rec.Kind != wf.JournalAccepted || rec.State != "ScopeCorrectionGate" {
					continue
				}
				var data struct {
					Plan struct{ Steps []struct{ Label string } }
				}
				if err := json.Unmarshal(rec.Data, &data); err != nil || len(data.Plan.Steps) == 0 {
					t.Fatalf("unreadable gate record: %v %s", err, rec.Data)
				}
				exits = append(exits, data.Plan.Steps[0].Label)
			}
			if want := []string{"graph findings on the applied correction: one repair round", tc.exit}; !slices.Equal(exits, want) {
				t.Fatalf("ScopeCorrectionGate routes %q, want %q", exits, want)
			}
			// Surviving findings are recorded open in the root's promotion ledger.
			recorded := false
			for _, e := range wftest.Applied(r.world) {
				var argv []string
				raw, _ := json.Marshal(e.Args["argv"])
				_ = json.Unmarshal(raw, &argv)
				if len(argv) != 7 || argv[3] != "promo-ledger" || !strings.HasPrefix(argv[5], "## Graph gate at ScopeCorrectionGate") {
					continue
				}
				body, _ := base64.StdEncoding.DecodeString(argv[6])
				recorded = strings.Contains(string(body), "os:darwin") && strings.Contains(string(body), "the scope correction's repair round left these graph findings")
			}
			if recorded != (tc.stray == "E1.t2") {
				t.Fatalf("surviving findings recorded = %v, want %v", recorded, tc.stray == "E1.t2")
			}
		})
	}
}

// Route-back row (8069aa5a) on the real scoped redesign cycle: an earlier
// attempt of the cycle filed two of the plan's tasks, and the plan now revises
// both. The open, unclaimed task takes the revision as a note; the claimed one
// is superseded by "<title> (revised)". The filing is never refused, and the
// cycle applies (sw-e1ad, the sw-cl86 matrix).
func TestScopeOutcomeMatrixRouteBackRevisesFiledTasks(t *testing.T) {
	t.Parallel()
	prior := func(id, title, assignee string) map[string]any {
		return map[string]any{"id": id, "parent": "e1", "title": title, "description": "Deliver an earlier version | files: x.go",
			"status": "open", "issue_type": "task", "labels": []string{"sp:redesign-design-1"}, "assignee": assignee,
			"metadata": map[string]any{"sp_size": leafSizeForTest()}}
	}
	open, claimed := r8FilingItems[1].title, r8FilingItems[2].title
	tr, _, applied, w := filingRunWith(t, 0, r8FilingPartition, []map[string]any{prior("e1.old1", open, ""), prior("e1.old2", claimed, "agent-1")})
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("terminal %q, want RedesignApplied; route %v", tr.Terminal(), tr.Route())
	}
	if got := returnsFrom(tr, "BeadsFiled"); len(got) != 0 {
		t.Fatalf("the revised filing was refused back to the amender: %+v", got)
	}
	log := strings.Join(applied, "\n")
	var noted, revised, linked bool
	for _, e := range wftest.Applied(w) {
		raw, _ := json.Marshal(e.Args)
		text := string(raw)
		noted = noted || strings.Contains(text, "e1.old1") && strings.Contains(text, "Revised by a later amendment attempt of this cycle")
		revised = revised || e.Adapter == "bd" && e.Op == "create" && strings.Contains(text, claimed+" (revised)")
		linked = linked || e.Adapter == "bd" && e.Op == "supersede" && e.Args["old"] == "e1.old2"
	}
	if !noted {
		t.Errorf("the open task took no revision note: %s", log)
	}
	if !revised || !linked {
		t.Errorf("the claimed task was not superseded by a revised task (filed %v, linked %v): %s", revised, linked, log)
	}
	for _, line := range applied {
		if strings.HasPrefix(line, "create Deliver "+open) {
			t.Errorf("the open task was filed again beside its note: %s", line)
		}
	}
}
