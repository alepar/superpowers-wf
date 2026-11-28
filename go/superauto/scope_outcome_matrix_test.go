package superauto

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The scope-grade outcome matrix (sw-cl86), gate rows. Scope grading is
// guidance against over-building: it may redirect, narrow, defer and record;
// a form fault, a budget or a missing answer never ends a run. Each row runs
// the real scope-grade child with the grader's answer and asserts the exit it
// takes and what it records. The site rows, on the real definitions, follow
// each exit to the next state.
func TestScopeOutcomeMatrixGate(t *testing.T) {
	t.Parallel()
	keepRows := func(r ScopeGradeResult) ScopeGradeResult {
		for i := range r.Rows {
			r.Rows[i].Action, r.Rows[i].Replacement = "keep", nil
		}
		return r
	}
	proceed := func(p ScopeGradePacket) ScopeGradeResult {
		r := keepRows(scopeContractResult(p))
		r.Route, r.Partition = "proceed", nil
		return r
	}
	stop := func(p ScopeGradePacket) ScopeGradeResult {
		r := proceed(p)
		r.Route, r.Gaps = "stop", []string{"The task contract is absent."}
		return r
	}
	outOfScope := func(p ScopeGradePacket) ScopeGradeResult {
		r := stop(p)
		r.OutOfScope, r.Gaps = true, []string{"Nothing here is in the request."}
		return r
	}
	keepOnly := func(p ScopeGradePacket) ScopeGradeResult {
		r := keepRows(scopeContractResult(p))
		r.Partition = &ScopeGradePartition{Kept: []string{"story", "f", "stall"}}
		return r
	}
	invalid := func(p ScopeGradePacket) ScopeGradeResult {
		r := proceed(p)
		r.Rows[0].Action = "shrink"
		return r
	}
	for _, tc := range []struct {
		name      string
		answers   []func(ScopeGradePacket) ScopeGradeResult
		fail      bool // the grader never answers
		redirects int
		advisory  bool
		exit      string
		open      []string
		ungraded  bool
	}{
		{name: "proceed", answers: answer(proceed), exit: "ScopeGradeProceed"},
		{name: "redirect within the checkpoint budget", answers: answer(scopeContractResult), redirects: 1, exit: "ScopeGradeRedirect"},
		// The budget spent: proceed with the candidate as it stands; the
		// replaced work is recorded as open, never dropped.
		{name: "redirect past the checkpoint budget", answers: answer(scopeContractResult), redirects: scopeGradeRedirectCap, exit: "ScopeGradeProceed", open: []string{"stall"}},
		// A landed candidate: the redirect proceeds and is recorded as open.
		{name: "redirect at an advisory checkpoint", answers: answer(scopeContractResult), advisory: true, exit: "ScopeGradeProceed", open: []string{"stall"}},
		// The one stop scope grading causes: nothing in the work is in scope.
		{name: "out-of-scope verdict", answers: answer(outOfScope), exit: "ScopeGradeStop"},
		// A stop for missing evidence is a form fault: re-asked once, then
		// the unit is recorded as ungraded and the grade proceeds (r3-sol
		// rewind9).
		{name: "stop for missing evidence, twice", answers: answer(stop, stop), exit: "ScopeGradeProceed", ungraded: true},
		{name: "stop for missing evidence, then a grade", answers: answer(stop, proceed), exit: "ScopeGradeProceed"},
		// Keep-only is a proceed.
		{name: "keep-only partition", answers: answer(keepOnly), exit: "ScopeGradeProceed"},
		// A form fault the re-ask does not fix is recorded as ungraded.
		{name: "invalid answer twice", answers: answer(invalid, invalid), exit: "ScopeGradeProceed", ungraded: true},
		// A grader that never answers leaves the work as proposed, ungraded.
		{name: "grader blocked", fail: true, exit: "ScopeGradeProceed", ungraded: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			request := scopeContractInput()
			packets, err := packScopeGrade(request)
			if err != nil || len(packets) != 1 {
				t.Fatalf("pack: %v", err)
			}
			type Probe struct{}
			type Captured struct{}
			type Finished struct{}
			var got scopeGateOutput
			var exit string
			d := wf.New("scope-outcome-matrix")
			grade := wf.NewSub[Probe](d, scopeGradeGate(false), func(wf.Ctx) scopeGateInput {
				return scopeGateInput{Request: request, Advisory: tc.advisory}
			})
			capture := wf.NewCompute[Captured](d, func(c wf.Ctx) (bool, error) {
				got = wf.ChildResult(c, grade)
				return true, nil
			})
			capture.ThenTo(wf.NewTerminal[Finished](d, wf.Success), "captured")
			grade.Exits(
				wf.OnExit[ScopeGradeProceed](grade.To(capture, "proceed")),
				wf.OnExit[ScopeGradeRedirect](grade.To(capture, "redirect")),
				wf.OnExit[ScopeGradeStop](grade.To(capture, "stop")),
			)
			records := filepath.Join(t.TempDir(), "records")
			world := wftest.NewWorld()
			wftest.Set(world, shell.Observe(shell.Run("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, packets[0].CandidateID, request.Checkpoint).In(".")),
				shell.Result{Stdout: strconv.Itoa(tc.redirects) + "\n"})
			wftest.Exit(world, 0, "bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace")
			wftest.Exit(world, 0, "bash", "-c", scopePresentScript, "coverage-file")
			trace := wftest.New(d, wftest.WithWorld(world),
				wftest.WithParams(map[string]string{"workdir": ".", "records": records, "integrationWorktree": ".", "slug": "scope-test"}),
				wftest.WithTB(t), wftest.WithAssets("../../skills")).
				Run(func() []wftest.Step {
					if tc.fail {
						marker := wf.NewAgent[ScopeGradeReview, json.RawMessage](wf.New("scope-grade-unit"))
						return []wftest.Step{wftest.Fail(marker, wf.FailBlocked, "grader blocked")}
					}
					var steps []wftest.Step
					for _, a := range tc.answers {
						steps = append(steps, wftest.SubmitAt("ScopeGradeReview", a(packets[0])))
					}
					return steps
				}()...)
			exit = settledExit(t, trace, "Probe")
			if trace.Terminal() != "Finished" || exit != tc.exit {
				t.Fatalf("exit %q (terminal %q), want %s; route %v", exit, trace.Terminal(), tc.exit, trace.Route())
			}
			var open []string
			for _, item := range got.Receipt.Open {
				open = append(open, item.ID)
			}
			if len(open) != len(tc.open) || len(open) > 0 && open[0] != tc.open[0] {
				t.Fatalf("open work %+v, want %v", got.Receipt.Open, tc.open)
			}
			if len(tc.open) > 0 && (got.Receipt.Partition != nil || got.Reason == "") {
				t.Fatalf("an open-work proceed keeps no partition and says why: %+v", got)
			}
			if tc.ungraded != (len(got.Receipt.Ungraded) > 0) {
				t.Fatalf("ungraded %+v, want ungraded=%v", got.Receipt.Ungraded, tc.ungraded)
			}
		})
	}
}

// settledExit is the terminal the last child spawned at state settled on.
func settledExit(t *testing.T, trace *wftest.Trace, state string) string {
	t.Helper()
	exit := ""
	for _, rec := range trace.Journal() {
		if rec.Kind != wf.JournalChildSettled {
			continue
		}
		var data wf.ChildSettledData
		if err := json.Unmarshal(rec.Data, &data); err != nil {
			t.Fatal(err)
		}
		if data.State == state {
			exit = data.Terminal
		}
	}
	return exit
}

// scopeReplay answers each scope-grade read from a per-checkpoint script:
// the n-th candidate graded at a checkpoint replays the n-th route given for
// it (the last one repeats). A redirect replays the given partition.
type scopeReplay struct {
	identity  string
	head      string
	routes    map[string][]string
	partition map[string]*ScopeGradePartition
	seen      map[string][]string
}

func (s *scopeReplay) read(d wf.ObservationDesc) (json.RawMessage, bool) {
	args := scopedGradeRead(d)
	if args == nil {
		return nil, false
	}
	candidate, checkpoint := args[5], args[6]
	if s.seen == nil {
		s.seen = map[string][]string{}
	}
	at := slices.Index(s.seen[checkpoint], candidate)
	if at < 0 {
		s.seen[checkpoint] = append(s.seen[checkpoint], candidate)
		at = len(s.seen[checkpoint]) - 1
	}
	routes := s.routes[checkpoint]
	route := "proceed"
	if len(routes) > 0 {
		route = routes[min(at, len(routes)-1)]
	}
	receipt := scopeGateOutput{BaselineIdentity: s.identity, Receipt: ScopeGradeReceipt{CandidateID: candidate, Head: s.head, Checkpoint: checkpoint, Route: route}}
	count := "0"
	if route == "redirect" {
		receipt.Receipt.Partition, count = s.partition[checkpoint], "1"
	}
	return marshalCheckerExample(shell.Result{Stdout: count + "\n" + string(marshalCheckerExample(receipt))}), true
}

// Site rows on the real superauto definition: the design hand-off and the
// sweep repair, each outcome followed to the state it lands in.
func TestScopeOutcomeMatrixSuperautoSites(t *testing.T) {
	t.Parallel()
	const (
		flushWork   = "Flush the buffered reply before returning."
		timeoutWork = "Return the timeout error to the caller."
	)
	sweepCauses := func() (topSweepFixOut, topSweepFixOut) {
		initial := repairDiagnosis(false)
		initial.Groups[0].Work = "Return the parser error."
		initial.Groups[0].Paths = []string{"parser.go"}
		initial.Tests = append(initial.Tests, sweepTest{ID: "TestTimeout", Status: "pass", Evidence: "initial.log:3"})
		regression := topSweepFixOut{
			Tests: []sweepTest{{ID: "TestOther", Status: "fail", Evidence: "sweep.log:1"}, {ID: "TestTimeout", Status: "fail", Evidence: "sweep.log:2"}},
			Groups: []sweepCause{
				{Key: "flush", Title: "Fix reply flush", Description: "The reply disappears.", Work: flushWork,
					Paths: []string{"reply.go"}, Tests: []string{"TestOther"}, Evidence: []string{"sweep.log:1"}, InScope: true, Attribution: "run"},
				{Key: "timeout", Title: "Fix timeout error", Description: "The caller sees success.", Work: timeoutWork,
					Paths: []string{"timeout.go", "request.go"}, Tests: []string{"TestTimeout"}, Evidence: []string{"sweep.log:2"}, InScope: true, Attribution: "run"},
			},
		}
		return initial, regression
	}
	for _, tc := range []struct {
		name      string
		routes    map[string][]string
		partition map[string]*ScopeGradePartition
		sweep     bool
		design    bool     // the run ends at or before Code: only the design is scripted
		want      []string // states the route reaches, in order
		never     []string // states the route never reaches
	}{
		{name: "design hand-off proceed", want: []string{"ScopeApplyDesign", "fakeCodeRun"}, never: []string{"StopDesign"}},
		{name: "design hand-off redirect", routes: map[string][]string{"pre-code": {"redirect"}},
			partition: map[string]*ScopeGradePartition{"pre-code": {Replaced: []string{"x"}, Replacement: "smaller", DirectCheck: "check"}},
			design:    true, want: []string{"ScopeApplyDesign", "ScopeRetainDesign", "ScopeCorrectDesign"}, never: []string{"StopDesign"}},
		{name: "design hand-off grader stop", routes: map[string][]string{"pre-code": {"stop"}}, design: true, want: []string{"ScopeApplyDesign", "StopDesign"}},
		{name: "sweep repair proceed", sweep: true, want: []string{"ScopeApplySweep", "SweepRepairCode", "Finish"}, never: []string{"ScopeReviseSweep", "ReportStalled"}},
		// An applied and regraded redirect continues: the replacement is
		// filed, the repair runs and the run goes on to remeasure (sw-cl86).
		{name: "sweep repair redirect, regraded and approved", sweep: true,
			routes: map[string][]string{"before-report-sweep-filing": {"proceed", "redirect", "proceed"}},
			partition: map[string]*ScopeGradePartition{"before-report-sweep-filing": {Kept: []string{"TestOther", "sweep:flush"},
				Replaced: []string{"TestTimeout", "sweep:timeout"}, Replacement: "Return only the timeout error.", DirectCheck: "Run TestTimeout."}},
			want:  []string{"ScopeApplySweep", "SweepRepairCode", "ScopeApplySweep", "ScopeReviseSweep", "ScopeApplySweep", "SweepRepairCode", "Finish"},
			never: []string{"ReportStalled"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			r := newTopRun(t)
			repairWorld(t, r, "fail", "fail", "pass")
			goal := r.params["goal"]
			spec := checkerBaselineSpec(goal)
			mockScopeBaseline(t, r.world, "tip1", goal, spec)
			replay := &scopeReplay{identity: scopeBaselineFixtureIdentity(goal, spec), head: "tip1", routes: tc.routes, partition: tc.partition}
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if isArgvRead(d, topReviewPatchScript) {
						return marshalCheckerExample(shell.Result{Stdout: "base1\ntip1\n0\n\n0\n\n"}), true
					}
					if raw, ok := replay.read(d); ok {
						return raw, true
					}
					if raw, ok := checkerScopeObservation(d); ok {
						return raw, true
					}
					return next(d)
				}
			})
			steps := []wftest.Step{designDone(), codeDrained()}
			if tc.design {
				steps = steps[:1]
			}
			if tc.sweep {
				initial, regression := sweepCauses()
				stalled := drainedCodeResult()
				stalled.Outcome = CodeStalledOutcome
				steps = []wftest.Step{designDone(), wftest.SubmitAt("fakeCodeRun", stalled), wftest.SubmitAt("SweepFix", initial), codeDrained(), wftest.SubmitAt("SweepFix", regression), codeDrained()}
			}
			def := buildDefinition(fakeDesign(), fakeCode(), fakeRoast(), fakeRedesign(), Finish(), false, true)
			tr := wftest.New(def, wftest.WithOptions(Options{Autonomous: true, SkipCodeRoast: true}),
				wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t)).Run(steps...)
			route := tr.Route()
			at := 0
			for _, want := range tc.want {
				i := slices.IndexFunc(route[at:], func(s string) bool { return s == want || strings.HasSuffix(s, "/"+want) })
				if i < 0 {
					t.Fatalf("route does not reach %s after %v: %v", want, route[:at], route)
				}
				at += i + 1
			}
			for _, never := range tc.never {
				if slices.ContainsFunc(route, func(s string) bool { return s == never || strings.HasSuffix(s, "/"+never) }) {
					t.Fatalf("route reaches %s: %v", never, route)
				}
			}
		})
	}
}

// Site rows on the real super-design definition: a CoverageApply redirect
// returns the proposal to its agent. A resubmission that ignores the
// partition is refused at submission with what it needs, not quarantined; a
// revision that follows it is regraded and released (sw-cl86 items 3, 4).
func TestScopeOutcomeMatrixDesignWriterRedirect(t *testing.T) {
	t.Parallel()
	w := scopedRollbackWorld(t)
	op := designGraphOp{Kind: "create-task", ID: "e1.rollback", Parent: "e1", Behavior: scopedRollbackRequest,
		Item: &designGraphTask{Title: "Add rollback check", Description: scopedRollbackTask, Size: leafSizeForTest()}}
	revised := op
	revised.Behavior = "Exercise only the rollback path the request names."
	replay := &scopeReplay{identity: scopeBaselineFixtureIdentity(scopedRollbackRequest, checkerBaselineSpec(scopedRollbackRequest)), head: "headsha",
		routes: map[string][]string{"CoverageApply": {"redirect", "proceed"}},
		partition: map[string]*ScopeGradePartition{"CoverageApply": {Replaced: []string{graphOperationID(op)},
			Replacement: "Exercise only the named rollback path.", DirectCheck: "Run the direct rollback check."}}}
	wrote := false
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if raw, ok := replay.read(d); ok {
				return raw, true
			}
			if wrote {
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
		if len(args) > 3 && args[3] == "scope-graph-create" {
			wrote = true
		}
	})
	steps := append(scopedRollbackSteps(),
		wftest.SubmitAt("CoverageApply", coverageApplied{Operations: []designGraphOp{op}}),
		wftest.SubmitAt("CoverageApply", coverageApplied{Operations: []designGraphOp{revised}}))
	tr := runDesignInMode(t, "", Options{Autonomous: true}, w, map[string]string{"goal": scopedRollbackRequest}, true, steps...)
	route := tr.Route()
	if slices.Contains(route, "super-design/DesignStopped") || !slices.Contains(route, "super-design/CoverageScope") || !wrote {
		t.Fatalf("redirected coverage did not regrade and release (wrote %v): %v", wrote, route)
	}
	refused := false
	for _, rec := range tr.Journal() {
		if rec.Kind == wf.JournalRefused && rec.State == "CoverageApply" && strings.Contains(string(rec.Data), "scope redirect retained unauthorized operation") {
			refused = true
		}
	}
	if !refused {
		t.Fatal("the resubmission that ignored the partition was not refused at submission")
	}
}

// Wiring rows on the real superauto definition for the redirect routes the
// scenario rows above do not drive: each redirect returns to the agent that
// proposed the work, with the redirect bound in, and the agent's submission
// checks the partition (sw-cl86 items 2, 3, 4, 5, 6).
func TestScopeOutcomeMatrixRedirectWiring(t *testing.T) {
	t.Parallel()
	top := topView(t)
	design := findDef(t, top, "super-design")
	redesign := findDef(t, design, "redesign-cycle")
	redirectTo := func(def wf.DefView, from, label, to string) {
		t.Helper()
		if e := invEdge(t, findState(t, def, from), label); e.To != to {
			t.Errorf("%s %q -> %s, want %s", from, label, e.To, to)
		}
	}
	redirectTo(design, "ScopeGraphRedirected[GraphPassApply]", "propose the bounded replacement and retain approved work", "GraphJudge")
	redirectTo(top, "ScopeGraphRedirected[ScopeCorrectDesign]", "propose the bounded replacement and retain approved work", "ScopeCorrectDesign")
	redirectTo(redesign, "AmendScopeFiling", "scope narrowed the amendment filing", "AmendScopeFileRedirect")
	redirectTo(redesign, "AmendScopeFileRedirect", "apply the approved filing narrowing and regrade", "BeadsFiled")
	for _, agent := range []struct {
		def   wf.DefView
		state string
		check string
	}{
		{design, "GraphJudge", "scope-redirect-followed"},
		{design, "Fix", "scope-redirect-followed"},
		{design, "CoverageApply", "scope-redirect-followed"},
		{design, "CoverageDisposition", "scope-redirect-followed"},
		{top, "ScopeCorrectDesign", "scope-redirect-followed"},
		{top, "ScopeCorrectDesign", "scope-correction-partition"},
	} {
		s := findState(t, agent.def, agent.state)
		if !slices.ContainsFunc(s.Inputs, func(in string) bool { return strings.Contains(in, "SCOPE_REDIRECT") }) {
			t.Errorf("%s is redirected without the redirect bound in: %v", agent.state, s.Inputs)
		}
		if !slices.Contains(s.Checks, agent.check) {
			t.Errorf("%s does not check %s at submission: %v", agent.state, agent.check, s.Checks)
		}
	}
}

func answer(answers ...func(ScopeGradePacket) ScopeGradeResult) []func(ScopeGradePacket) ScopeGradeResult {
	return answers
}

// Receipt rows across units: one unit's out-of-scope verdict among units
// that proceed is not "nothing in scope"; the grade proceeds with that unit's
// work recorded as open. Only every unit out of scope stops (sw-cl86).
func TestScopeOutcomeMatrixReceiptAcrossUnits(t *testing.T) {
	t.Parallel()
	in := ScopeGradeInput{Checkpoint: "pre-code", Head: "head", PersonRequest: "Do the work."}
	for _, task := range []string{"a", "b"} {
		for i := range 7 {
			id := task + ":prose:" + strconv.Itoa(i+1)
			in.Next = append(in.Next, ScopeGradeWork{ID: id, TaskID: task, Operation: "deliver described behavior", Behavior: "step " + id})
			in.Mechanisms = append(in.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
		}
	}
	in.Current.Plan = slices.Clone(in.Next)
	packets, err := packScopeGrade(in)
	if err != nil || len(packets) != 2 {
		t.Fatalf("pack: %d packets, %v", len(packets), err)
	}
	grade := func(p ScopeGradePacket, route string) ScopeGradeResult {
		r := ScopeGradeResult{PacketID: p.PacketID, Route: route, Gaps: []string{}, OutOfScope: route == "stop"}
		if route == "stop" {
			r.Gaps = []string{"Nothing here is in the request."}
		}
		for _, m := range p.Mechanisms {
			r.Rows = append(r.Rows, ScopeGradeRow{MechanismID: m.ID, Action: "keep", Check: "Read it.", RequirementIDs: []string{},
				UnresolvedFailureIDs: []string{}, Attributions: map[string]ScopeAttribution{m.TaskIDs[0]: "direct"}})
		}
		return r
	}
	one, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{grade(packets[0], "proceed"), grade(packets[1], "stop")})
	if err != nil || one.Route != "proceed" || len(one.Open) != 7 {
		t.Fatalf("one unit out of scope: route %q, %d open, %v; want proceed with its 7 items open", one.Route, len(one.Open), err)
	}
	all, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{grade(packets[0], "stop"), grade(packets[1], "stop")})
	if err != nil || all.Route != "stop" {
		t.Fatalf("every unit out of scope: route %q, %v; want stop", all.Route, err)
	}
}

// largeReviewInput is a first integrated review of a whole implementation:
// one mechanism per hunk, over many files (r3-sol rewind11: 143 hunks in 23
// files held the review past an eight-packet cap).
func largeReviewInput(files, hunksPerFile int) ScopeGradeInput {
	in := ScopeGradeInput{Checkpoint: "first-integrated-review", Head: "head", PersonRequest: "Build the feature."}
	for f := range files {
		for h := range hunksPerFile {
			id := fmt.Sprintf("hunk:%02d%02d", f, h)
			in.Current.Diff = append(in.Current.Diff, ScopeGradeHunk{ID: id, Path: fmt.Sprintf("pkg/file%02d.go", f), Category: "product", Added: 3, Excerpt: strings.Repeat("x", 120)})
			in.Mechanisms = append(in.Mechanisms, ScopeGradeMechanism{ID: id, HunkIDs: []string{id}})
		}
	}
	return in
}

// Over-bounds rows (sw-a7zp): a candidate of any size splits into as many
// packets as it needs, by file and then by hunk; a mechanism too large even
// alone is recorded as ungraded; packing never fails the grade.
func TestScopeOutcomeMatrixOverBoundsPacking(t *testing.T) {
	t.Parallel()
	in := largeReviewInput(23, 7)
	packets, leftover, err := packScopeGradeAll(in)
	if err != nil || len(leftover) != 0 || len(packets) <= 8 {
		t.Fatalf("161 hunk mechanisms: %d packets, leftover %v, %v; want more than the old cap of 8 and nothing left out", len(packets), leftover, err)
	}
	seen := 0
	for _, p := range packets {
		seen += len(p.Mechanisms)
		if p.UnitCount != len(packets) {
			t.Fatalf("unit count %d, want %d", p.UnitCount, len(packets))
		}
	}
	if seen != len(in.Mechanisms) {
		t.Fatalf("packets hold %d of %d mechanisms", seen, len(in.Mechanisms))
	}
	huge := largeReviewInput(2, 2)
	huge.Current.Diff[1].Excerpt = strings.Repeat("y", scopeGradePacketBytes)
	packets, leftover, err = packScopeGradeAll(huge)
	if err != nil || len(packets) == 0 || !slices.Equal(leftover, []string{huge.Current.Diff[1].ID}) {
		t.Fatalf("one oversized hunk: %d packets, leftover %v, %v", len(packets), leftover, err)
	}
}

// The gate grades a whole-implementation review: every packet is dispatched
// and the grade proceeds; nothing stops at preparation (sw-a7zp).
func TestScopeOutcomeMatrixGateLargeReview(t *testing.T) {
	t.Parallel()
	request := largeReviewInput(23, 7)
	packets, err := packScopeGrade(request)
	if err != nil {
		t.Fatal(err)
	}
	type Probe struct{}
	type Captured struct{}
	type Finished struct{}
	var got scopeGateOutput
	d := wf.New("scope-large-review")
	grade := wf.NewSub[Probe](d, scopeGradeGate(false), func(wf.Ctx) scopeGateInput { return scopeGateInput{Request: request, Advisory: true} })
	capture := wf.NewCompute[Captured](d, func(c wf.Ctx) (bool, error) { got = wf.ChildResult(c, grade); return true, nil })
	capture.ThenTo(wf.NewTerminal[Finished](d, wf.Success), "captured")
	grade.Exits(wf.OnExit[ScopeGradeProceed](grade.To(capture, "proceed")), wf.OnExit[ScopeGradeRedirect](grade.To(capture, "redirect")),
		wf.OnExit[ScopeGradeStop](grade.To(capture, "stop")))
	records := filepath.Join(t.TempDir(), "records")
	world := wftest.NewWorld()
	wftest.Set(world, shell.Observe(shell.Run("bash", "-c", scopeGradeReadScript, "scope-grade-read", records, packets[0].CandidateID, request.Checkpoint).In(".")), shell.Result{Stdout: "0\n"})
	wftest.Exit(world, 0, "bash", "-c", scopeGradeWorkspaceScript, "scope-grade-workspace")
	wftest.Exit(world, 0, "bash", "-c", scopePresentScript, "coverage-file")
	var steps []wftest.Step
	for _, p := range packets {
		r := ScopeGradeResult{PacketID: p.PacketID, Route: "proceed", Gaps: []string{}}
		for _, m := range p.Mechanisms {
			r.Rows = append(r.Rows, ScopeGradeRow{MechanismID: m.ID, Action: "keep", Check: "Read the hunk.", RequirementIDs: []string{},
				UnresolvedFailureIDs: []string{}, Attributions: map[string]ScopeAttribution{m.HunkIDs[0]: "direct"}})
		}
		steps = append(steps, wftest.SubmitAt("ScopeGradeReview", r))
	}
	trace := wftest.New(d, wftest.WithWorld(world),
		wftest.WithParams(map[string]string{"workdir": ".", "records": records, "integrationWorktree": ".", "slug": "scope-test"}),
		wftest.WithTB(t), wftest.WithAssets("../../skills")).Run(steps...)
	if exit := settledExit(t, trace, "Probe"); trace.Terminal() != "Finished" || exit != "ScopeGradeProceed" || got.Receipt.CandidateID != packets[0].CandidateID {
		t.Fatalf("large review: exit %q, receipt %+v", exit, got.Receipt.Route)
	}
}

// Report rows (sw-cl86 items 14, 15): a row that narrows its mechanism under
// a proceed is kept and shown, and work an applied redirect deferred reaches
// the report with its re-entry.
func TestScopeOutcomeMatrixReportRows(t *testing.T) {
	t.Parallel()
	in := scopeContractInput()
	packets, err := packScopeGrade(in)
	if err != nil {
		t.Fatal(err)
	}
	result := scopeContractResult(packets[0])
	result.Route, result.Partition = "proceed", nil
	receipt, err := scopeGradeReceipt(in, packets, []ScopeGradeResult{result})
	if err != nil || receipt.Route != "proceed" {
		t.Fatalf("receipt %+v, %v", receipt, err)
	}
	if !slices.ContainsFunc(receipt.Open, func(u ScopeGradeUngraded) bool {
		return u.ID == "b" && strings.Contains(u.Reason, "Remove the adapter.")
	}) {
		t.Fatalf("the narrowing row was not shown: %+v", receipt.Open)
	}
	deferred := scopeGateOutput{Receipt: ScopeGradeReceipt{Checkpoint: "design-local-fix", Route: "redirect", Partition: &ScopeGradePartition{
		Deferred: []string{"f2"}, Deferrals: []ScopeGradeDeferral{{ID: "f2", Prerequisite: "f1", Reason: "needs f1", Reentry: "after f1 lands"}}}}}
	lines, err := scopeOpenLines(string(mustJSON(t, deferred)) + "\n")
	if err != nil || len(lines) != 1 || !strings.Contains(lines[0], "f2") || !strings.Contains(lines[0], "after f1 lands") {
		t.Fatalf("deferred report lines %v, %v", lines, err)
	}
}

// A graph writer stopped after its approved writes began names the tasks
// they created and the operations they attempted (sw-cl86 item 10).
func TestScopeGraphHeldNoteNamesTheWrites(t *testing.T) {
	t.Parallel()
	plan := designGraphPlan{Ops: []designGraphOp{
		{Kind: "create-task", ID: "e1.new", Parent: "e1"},
		{Kind: "add-dependency", ID: "e1.2", Endpoint: "e1.1", Artifact: "api"},
	}}
	tree := gateTree{Root: "e1", Beads: []gateBead{{ID: "e1"}, {ID: "e1.new"}}}
	note := scopeGraphHeldNote(plan, tree, nil)
	if !strings.Contains(note, "Created: e1.new.") || !strings.Contains(note, graphOperationID(plan.Ops[1])) {
		t.Fatalf("note %q", note)
	}
}

// A scoped writer's plan is checked at submission against the tree the writes
// would leave (sw-65vl): r3-sol rewind10's correction gave a task consumes no
// task produces, which the read-back found only after the writes.
func TestScopeGraphPlanRefusesWhatTheWritesWouldBreak(t *testing.T) {
	t.Parallel()
	tree, err := parseGateDump([]byte(`{"root":"r","tree":[{"id":"r","title":"root","issue_type":"epic"},` +
		`{"id":"r.1","title":"work","issue_type":"task","parent":"r","status":"open","metadata":{"sp_owns":["a.go"]}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	w := scopeGraphWriter[struct{}]{baseline: func(wf.Ctx) trackerBaseline { return trackerBaseline{} }, gate: graphGate}
	update := func(consumes ...string) designGraphPlan {
		return designGraphPlan{Ops: []designGraphOp{{Kind: "update-task", ID: "r.1", Parent: "r", Behavior: "do the work",
			Item: &designGraphTask{Title: "work", Description: "Deliverable: do the work.\nAcceptance:\n- [ ] Check it.", Size: leafSizeForTest(), Owns: []string{"a.go"}, Consumes: consumes}}}}
	}
	if err := scopeGraphPlanRefusal(w, update(), tree, nil); err != nil {
		t.Fatalf("a sound update was refused: %v", err)
	}
	err = scopeGraphPlanRefusal(w, update("dedupe provenance"), tree, nil)
	if err == nil || !strings.Contains(err.Error(), "no-producer dedupe provenance") {
		t.Fatalf("an update consuming what no task produces = %v, want the gate's no-producer line", err)
	}
}
