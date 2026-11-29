package superauto

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// amendRecording is FANOUT-2 golden run B3's redesign-cycle BeadsFiled state
// (Design#1/Amend#1), trimmed from its journal: the amend record, and the
// observations BeadsFiled read at seq 2981 (findings ledger, from AmendClaims)
// and 2987-2990, with the refusal recorded at 2991.
type amendRecording struct {
	Source         string       `json:"source"`
	SHA256         string       `json:"sha256"`
	Sequences      []int        `json:"sequences"`
	Fault          string       `json:"fault"`
	Amend          string       `json:"amend"`
	Ledger         shell.Result `json:"ledger"`
	AmendFileBeads shell.Result `json:"amendFileBeads"`
	Existing       []bd.Issue   `json:"existing"`
	Root           bd.Issue     `json:"root"`
	Tree           []bd.Issue   `json:"tree"`
	// Shape is the definition shape B3's run_started recorded (engine 312312a,
	// fork cddf4530): what next --adopt compares live and visited states to.
	Shape map[string]string `json:"shape"`
}

func loadAmendRecording(t *testing.T) amendRecording {
	t.Helper()
	f, err := os.Open("testdata/replay/fanout2-b3-amend.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var out amendRecording
	if err := json.NewDecoder(z).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// B3 stopped at StopDesign because its amendment hung work under two leaves
// (fo2b3-yb8.3 Palette and .12 Player loop) and mapped six findings-ledger IDs
// in supersedes:. The recorded state now reaches BeadsFiled, repairs both, files
// and wires the work, and the cycle continues through the amend roast instead
// of ending RedesignUnfiled.
// The real amend-file-beads parses the recorded record; full-journal replay is
// not used for the same reason as TestCursorRecordedTreeContinues.
func TestAmendRecordedLeafParentContinues(t *testing.T) {
	t.Parallel()
	rec := loadAmendRecording(t)
	if rec.Fault != `amendment parent "fo2b3-yb8.3" is not an epic in fo2b3-yb8` {
		t.Fatalf("fixture fault %q", rec.Fault)
	}
	root := skillsRootFor(t)
	records := t.TempDir()
	amendPath := filepath.Join(records, "amend-design-1.json")
	// The run recorded a line record; the same record as JSON (sw-xjwn,
	// converted once into testdata) must file the same beads.
	converted, err := os.ReadFile("testdata/replay/fanout2-b3-amend-record.json")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(amendPath, converted, 0o644); err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../skills/super-design/scripts/amend-file-beads")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", script, "--amend", amendPath).Output()
	if err != nil {
		t.Fatal(err)
	}
	var got, want BeadPlan
	if json.Unmarshal(out, &got) != nil || json.Unmarshal([]byte(rec.AmendFileBeads.Stdout), &want) != nil {
		t.Fatalf("unparseable plan:\n%s", out)
	}
	// Titles, parents and prerequisites are the filing identity; the
	// description is now the item's own text, not the line's pipe tail.
	sameFiling := len(got.Items) == len(want.Items)
	for i := 0; sameFiling && i < len(got.Items); i++ {
		g, w := got.Items[i], want.Items[i]
		sameFiling = g.Title == w.Title && g.Parent == w.Parent && slices.Equal(g.BlockedBy, w.BlockedBy) &&
			strings.HasPrefix(w.Description, g.Description)
	}
	if !sameFiling {
		t.Fatalf("amend-file-beads no longer reproduces the recorded plan:\n%s", out)
	}

	epic := rec.Root.ID
	w := redesignWorld()
	filed := map[string]bd.Issue{}
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Op == "create" {
			b, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(b, &is)
			is.ID = "new-" + string(rune('a'+len(filed)))
			filed[is.Title] = is
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:redesign-design-1" {
			rows := slices.Clone(rec.Existing)
			for _, is := range filed {
				rows = append(rows, is)
			}
			b, _ := json.Marshal(rows)
			return b, true
		}
		if d.Adapter == "shell" {
			if argv, _ := json.Marshal(d.Args["argv"]); strings.Contains(string(argv), `"findings"`) {
				b, _ := json.Marshal(rec.Ledger)
				return b, true
			}
		}
		return redesignLedgerReads(d)
	})
	wftest.Set(w, bd.Show(epic), rec.Root)
	wftest.Set(w, bd.ListByLabel("sp:"+epic), rec.Tree)
	wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), shell.Result{Stdout: string(out)})
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
	tr := wftest.New(redesignHarnessFor(epic, LoopDesign), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)).
		Run(amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	// Past the amend roast, the recorded ledger's open findings route back to
	// the designer (site 2): the cycle goes on, it does not end unfiled.
	route := tr.Route()
	if tr.Terminal() == "RedesignUnfiled" || slices.Contains(route, "redesign-cycle/RedesignUnfiled") || !slices.Contains(route, "redesign-cycle/AmendRoast") {
		t.Fatalf("terminal %q, want the cycle past AmendRoast; route %v", tr.Terminal(), route)
	}
	if n := countRoute(tr.Route(), "redesign-cycle/BeadsFiled"); n != 1 {
		t.Errorf("BeadsFiled entered %d times, want 1; route %v", n, tr.Route())
	}
	leafOf := map[string]string{
		"Replace env-var Unicode detection with tcell charset and capability probe": epic + ".3",
		"Fix timing pseudocode: add seek offset and correct frame counter variable": epic + ".12",
	}
	deps := map[string]bool{}
	for _, e := range wftest.Applied(w) {
		switch e.Op {
		case "dep_add":
			deps[e.Args["dependent"].(string)+"<"+e.Args["blocker"].(string)] = true
		case "supersede":
			t.Errorf("a findings-ledger ID superseded a bead: %v", e.Args)
		}
	}
	for title, leaf := range leafOf {
		is, ok := filed[title]
		if !ok || is.Parent != epic {
			t.Errorf("%q filed %v under %q, want under %s", title, ok, is.Parent, epic)
			continue
		}
		if !deps[is.ID+"<"+leaf] {
			t.Errorf("%q (%s) is not blocked by its leaf %s; deps %v", title, is.ID, leaf, deps)
		}
	}
}

// The registered checker worlds never reach this fault: their fake shell
// returns empty stdout, so amend-file-beads yields no parseable plan, and their
// trees name no leaf as a parent. Unfiled is a declared Stalled terminal, so a
// hostile run ending there is not a finding either. Here the all-good
// premise (a written amend, a converged roast) runs over a leaf-parent
// amendment, so liveness reports any route that ends unfiled or holds.
func TestCheckerAmendLeafParent(t *testing.T) {
	t.Parallel()
	root := skillsRootFor(t)
	factory := func() *wftest.Sim {
		w := redesignWorld()
		wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{{ID: "leaf", Type: "task", Title: "Seam contract: Palette", Parent: "e1"}})
		wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "b1", Title: "t1", Parent: "e1"}})
		filed, _ := json.Marshal(BeadPlan{Items: []WorkItem{{Title: "t1", Parent: "leaf"}}})
		wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), shell.Result{Stdout: string(filed)})
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(redesignCheckerHarness(root), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w))
	}
	progress := map[string][]json.RawMessage{
		"Started":           {marshalCheckerExample(AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}})},
		"checkerRoastRound": {marshalCheckerExample(RoastResult{Verdict: Converged, Report: wf.Ref[RoastReport]{Path: "r.md"}})},
	}
	result := wftest.Check(factory, wftest.CheckConfig{MaxRuns: 16, CalibrationConfig: wftest.CalibrationConfig{Progress: progress, Seeds: 2, MaxSteps: 64}})
	for _, p := range result.RealProblems {
		t.Errorf("leaf-parent amendment: %s", p)
	}
	if result.LivenessSeeds == 0 {
		t.Errorf("no liveness simulation ran: %v", result)
	}
}

// The amend roast numbers its round after the caller's, so it is round >= 2
// whenever the caller roasted, and assemble-args then needs a prior report
// (spw-ftp). The registered checker worlds fake every command's success, so
// the refusal never happened in simulation; and a degraded amend roast is a
// sanctioned continuation (the cycle routes back or ends applied), so liveness
// cannot see it either. Coverage can: under the all-good premise the roast's
// judging round must be issued.
func TestCheckerAmendRoastGetsPrior(t *testing.T) {
	t.Parallel()
	root := skillsRootFor(t)
	factory := func() *wftest.Sim {
		w := redesignWorld()
		filed, _ := json.Marshal(BeadPlan{})
		wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), shell.Result{Stdout: string(filed)})
		params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
		return wftest.New(redesignCheckerHarness(root), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w))
	}
	progress := map[string][]json.RawMessage{
		"Started":           {marshalCheckerExample(AmendDraft{Status: AmendWritten, LastGood: amendLastGood, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}})},
		"checkerRoastRound": {marshalCheckerExample(RoastResult{Verdict: Converged, Report: wf.Ref[RoastReport]{Path: "r.md"}})},
	}
	result := wftest.Check(factory, wftest.CheckConfig{MaxRuns: 16, CalibrationConfig: wftest.CalibrationConfig{Progress: progress, Seeds: 2, MaxSteps: 64}})
	for _, p := range result.RealProblems {
		t.Errorf("amend roast: %s", p)
	}
	if result.Coverage == nil {
		t.Fatal("amend checker did not produce coverage")
	}
	issued := 0
	for path, n := range result.Coverage.Reached {
		if strings.HasSuffix(path, "/checkerRoastRound") {
			issued += n
		}
	}
	if issued == 0 {
		t.Errorf("the amend roast never reached its judging round: %v", result.Coverage.Reached)
	}
}

type checkerRoastRound struct{}
type checkerRoastArgs struct{}
type checkerCallerContinues struct{}

// redesignCheckerHarness is redesignHarness made lint-clean for wftest.Check,
// which simulates nothing while the definition has lint problems: assets are
// declared, the fake roast has a Blocked route, and the stops the harness
// stands in for are marked. The fake roast keeps the real roast's input
// contract for full rounds and treats a missing prior as an explicit gap
// on scoped amendments. The checker worlds fake the assembly script.
func redesignCheckerHarness(root string) *wf.Def {
	rd := wf.New("super-roast")
	verdicts := roastOutcomes(rd)
	args := wf.NewCompute[checkerRoastArgs, bool](rd, func(c wf.Ctx) (bool, error) {
		in := wf.InputOf[RoastInput](c)
		if in.Iteration >= 2 && in.Prior.Path == "" && (in.Cycle == nil || in.Cycle.Gap == "") {
			return false, fmt.Errorf("assemble-args: iteration %d needs --prior-report", in.Iteration)
		}
		return true, nil
	})
	round := wf.NewAgent[checkerRoastRound, RoastResult](rd)
	conv := wf.NewTerminal[RoastConverged](rd, wf.Success)
	notConv := wf.NewTerminal[RoastNotConverged](rd, wf.Success)
	capped := wf.NewTerminal[RoastCapped](rd, wf.Stopped)
	degraded := wf.NewTerminal[RoastDegraded](rd, wf.Stopped)
	args.Retry(wf.Retry[checkerRoastArgs](wf.Const(1), args.To(degraded, "degraded: bad input to assemble-args")))
	args.Then(args.To(round, "args assembled"))
	round.Spec(wf.PromptText("fake roast round"), wf.Retry[checkerRoastRound](wf.Const(1), round.To(degraded, "dead")).
		OnClass(wf.Blocked, round.To(degraded, "blocked")))
	round.RouteCases(wf.Cases[checkerRoastRound, RoastResult](func(o RoastResult) RoastVerdict { return o.Verdict }, verdicts,
		wf.On(Converged, round.To(conv, "converged")), wf.On(NotConverged, round.To(notConv, "not converged")),
		wf.On(Capped, round.To(capped, "capped").Ends(wf.Stopped, "fake roast capped")), wf.On(Degraded, round.To(degraded, "degraded").Ends(wf.Stopped, "fake roast degraded"))))
	yield := func(c wf.Ctx) RoastResult { return wf.OutputOf(c, round) }
	wf.Yield(conv, yield)
	wf.Yield(notConv, yield)
	wf.Yield(capped, yield)
	wf.Yield(degraded, yield)
	roast := wf.Typed[RoastInput, RoastResult](rd)

	d := wf.New("redesign-harness")
	opts := wf.Options[Options](d)
	bind := wf.NewCompute[redesignBind, finishBound](d, func(wf.Ctx) (finishBound, error) { return finishBound{Workdir: "/wt"}, nil })
	sub := wf.NewSub[redesignRun](d, buildRedesign(roast), func(c wf.Ctx) RedesignInput {
		return RedesignInput{Loop: LoopDesign, Cycle: 1, Round: redesignHarnessBase + 2, RoundBase: redesignHarnessBase, EpicID: "e1", IntegrationWorktree: "/wt", Options: wf.OptionsOf(c, opts)}
	})
	applied := wf.NewTerminal[RedesignApplied](d, wf.Success)
	// super-design continues after an abort (local fix) or thrash (its exit);
	// only unfiled stops it.
	continues := wf.NewTerminal[checkerCallerContinues](d, wf.Success)
	unfiled := wf.NewTerminal[RedesignUnfiled](d, wf.Stalled)
	sub.Exits(
		wf.OnExit[RedesignApplied](sub.To(applied, "applied")),
		wf.OnExit[RedesignAborted](sub.To(continues, "aborted: the caller's local fix")),
		wf.OnExit[RedesignThrash](sub.To(continues, "thrash: the caller's exit")),
		wf.OnExit[RedesignUnfiled](sub.To(unfiled, "unfiled")),
	)
	toSub := bind.To(sub, "worktree bound")
	bind.Route(func(finishBound, wf.Ctx) wf.Edge[redesignBind] { return toSub }, toSub)
	return d.Assets(root)
}

// The B3 journal predates the scoped roast and verification seams. The
// recorded runs keep their original executable and assets. The remaining
// shape entries still carry over under the engine's stable state names.
func TestScopedRoastShapeRequiresPinnedB3Definition(t *testing.T) {
	t.Parallel()
	rec := loadAmendRecording(t)
	if len(rec.Shape) < 300 || rec.Shape["redesign-cycle/BeadsFiled"] != "compute beadFiling" {
		t.Fatalf("fixture shape: %d entries", len(rec.Shape))
	}
	var now map[string]string
	for _, r := range Registrations() {
		if r.Def.Name() != EntrySuperAuto {
			continue
		}
		tr := registeredCheckerFactory(t, r)().Run()
		for _, j := range tr.Journal() {
			if j.Kind != wf.JournalRunStarted {
				continue
			}
			var data wf.RunStartedData
			if err := json.Unmarshal(j.Data, &data); err != nil {
				t.Fatal(err)
			}
			now = data.Shape
			break
		}
	}
	if len(now) == 0 {
		t.Fatal("the engine recorded no run_started shape")
	}
	added, problems := adoptableShape(withoutRetiredFeedback(rec.Shape), now)
	var changed []string
	for _, problem := range problems {
		key, _, ok := strings.Cut(problem, ": recorded ")
		if !ok || now[key] == "" {
			t.Error(problem)
			continue
		}
		changed = append(changed, key)
	}
	wantChanged := []string{
		"redesign-cycle/:seam",
		"redesign-cycle/AmendRouteBack",
		"redesign-cycle/RedesignAborted",
		"redesign-cycle/RedesignApplied",
		"redesign-cycle/RedesignThrash",
		"redesign-cycle/RedesignUnfiled",
		"redesign-cycle/SpecsCommitted",
		"super-code/:seam",
		"super-code/CodeBlocked",
		"super-code/CodeBudget",
		"super-code/CodeDrained",
		"super-code/CodeOutage",
		"super-code/CodeStalled",
		"super-roast-core-scout/",
		"super-roast-core-scout/:seam",
		"super-roast-core-scout/RoastScoutDead",
		"super-roast-core-scout/RoastScoutDone",
		"super-roast-core-scout/RoastScoutRun", // sw-tydx: its answer is RoastScoutAnswer
		"super-roast-extra-scout/",
		"super-roast-extra-scout/:seam",
		"super-roast-extra-scout/RoastScoutDead",
		"super-roast-extra-scout/RoastScoutDone",
		"super-roast-extra-scout/RoastScoutRun", // sw-tydx: its answer is RoastScoutAnswer
		"super-roast-judge-seat/:seam",
		"super-roast-judge-seat/RoastSeatConfirmed",
		"super-roast-judge-seat/RoastSeatDead",
		"super-roast-judge-seat/RoastSeatJudge",
		"super-roast-judge-seat/RoastSeatRefuted",
		"super-roast-judge-seat/RoastSeatUnverified",
		"super-roast/:seam",
		"super-roast/RoastCapped",
		"super-roast/RoastConverged",
		"super-roast/RoastDegraded",
		"super-roast/RoastNotConverged",
		"superauto/SweepFix",
		"task/:seam",
		"task/TaskAlready",
		"task/TaskBlocked",
		"task/TaskClosedElsewhere",
		"task/TaskDone",
		"task/TaskQuarantined",
	}
	if !slices.Equal(changed, wantChanged) {
		t.Errorf("shape entries changed since B3: %v, want %v", changed, wantChanged)
	}
	slices.Sort(added)
	added = slices.DeleteFunc(added, func(key string) bool {
		name := key[strings.LastIndex(key, "/")+1:]
		return strings.HasSuffix(name, "Spent") || strings.HasPrefix(name, "gateSpentOf[")
	})
	wantAdded := []string{"design-local-s1/LocalAgentBlocked", "design-local-s1/LocalDecomposeBaseline", "design-local-s1/LocalDesignUnfinished", "design-local-s1/LocalPromoPark", "design-local-s1/LocalPromoRoundOpen", "design-local-s1/LocalStepBack", "finish/CoordinatorCheck", "finish/FinalizeDroppedNits", "finish/FinishHandedOff", "finish/HandOff", "finish/HandOffCheck", "finish/HandedOff", "fix-verification/", "fix-verification/:seam", "fix-verification/FixesReviewed", "fix-verification/FixesUnverified", "fix-verification/ReviewFixes",
		"redesign-cycle/AmendCoverageApproval", "redesign-cycle/AmendCoverageProposed", "redesign-cycle/AmendRejectedAttempt", "redesign-cycle/AmendRoastSettled", "redesign-cycle/AmendRoastSettledHold", "redesign-cycle/AmendVerificationItems", "redesign-cycle/AmendVerificationSettled", "redesign-cycle/AmendVerifyFixes", "redesign-cycle/BeadsFiledHold", "redesign-cycle/BeadsFiledRepair", "redesign-cycle/LedgerSpentKeep",
		"super-code/ExternalChange", "super-code/ExternalRecord", "super-code/ExternalReopen", "super-code/ExternalRepair", "super-code/FinishBuild", "super-code/FinishBuildGate", "super-code/FinishSmoke", "super-code/ParkGate", "super-code/ParkTasks", "super-code/ParkedOnlyCheck", "super-code/RefixPlan",
		"super-design/ConflictBranch", "super-design/ConflictStepBack", "super-design/ConflictStepBackBlocked", "super-design/ConflictStepCheck", "super-design/CoverageApplyBaseline", "super-design/CoverageDispositionBaseline", "super-design/CursorSetAside", "super-design/CursorSizeDefault", "super-design/CursorSizeFacts", "super-design/CursorSizeRepair", "super-design/CursorTrackerRefused", "super-design/CursorTrackerRepair", "super-design/DecomposeBaseline", "super-design/DesignBaselineStopped", "super-design/DesignFixBaseline", "super-design/PrepareBaselineSource", "super-design/FixConflicts", "super-design/FixCrossCheck", "super-design/FixImpasse", "super-design/FixPropose", "super-design/LedgerSpentKeep", "super-design/PromoRoundOpen", "super-design/PromoStepBack", "super-design/RoastExitRound", "super-design/ScopeBriefClose", "super-design/ScopeBriefHold", "super-design/ScopeBriefPark", "super-design/ScopeFreezeChecked", "super-design/ScopeRepairFailed", "super-design/ScopeSizeDefault", "super-design/ScopeSizeGateRepair", "super-design/ScopeSizeGated", "super-design/ScopeSizeHold", "super-design/ScopeSizeRepair", "super-design/StepTriggers", "super-design/VerifyBaselineDelivery",
		"super-roast-identity/", "super-roast-identity/:seam", "super-roast-identity/RoastIdentityJudge", "super-roast-identity/RoastIdentityLost", "super-roast-identity/RoastIdentitySettled",
		"super-roast/RoastDedupeCandidates", "super-roast/RoastIdentityJudges", "super-roast/RoastIdentityPairs", "super-roast/RoastProvenanceItems", "super-roast/RoastProvenanceJudge",
		"superauto/CodeAfterFix", "superauto/CodeConflictBranch", "superauto/CodeConflictStepBack", "superauto/CodeConflictStepCheck", "superauto/CodeDisputesSettled", "superauto/CodeFixConflicts", "superauto/CodeFixCrossCheck",
		"superauto/CodeFixImpasse", "superauto/CodeFixLandingHistory", "superauto/CodeFixPropose", "superauto/CodeFixUnavailable", "superauto/CodeFixWorkItems", "superauto/CodeKeptAdmission", "superauto/CodeKeptBrief", "superauto/CodeKeptChecked", "superauto/CodeKeptFailed", "superauto/CodeRoastCycle", "superauto/CodeRoundWork", "superauto/CodeVerifyBlockingFixes", "superauto/LedgerSpentKeep", "superauto/StepTriggers",
		"task/AdmittedTaskReview", "task/ClosedCheck", "task/ClosedReopen", "task/ClosedUnmerged", "task/RebaseCleanup", "task/RebaseReset", "task/ReviewPackage", "task/TaskLeftClosed",
		"redesign-cycle/AmendConflictSettled", "redesign-cycle/AmendConflictWired", "super-code/AmendRequirementConflict", "super-code/CodeConflictUnresolved", "super-code/CodeRequirementConflictHold", "super-code/ConflictFinishDependenciesChecked", "super-code/ConflictTasksRewired", "super-code/FinishSmokeGate", "super-code/PinRequirementConflict", "super-code/RecordRequirementConflictDirection", "super-code/RederiveConflictTasks", "super-code/RequirementConflictDecision", "super-code/RequirementConflictSnapshot", "super-code/ResolveRequirementConflict", "super-code/ResumeAfterRequirementConflict", "super-code/codeSnapshotWritten[RequirementConflictSnapshot]", "task/TaskRequirementConflict"}
	wantAdded = append(wantAdded,
		"redesign-cycle/AmendScopeCandidate",
		"redesign-cycle/AmendScopeClaimReady",
		"redesign-cycle/AmendScopeFileApply",
		"redesign-cycle/AmendScopeFileRedirect",
		"redesign-cycle/AmendScopeFiling",
		"redesign-cycle/AmendScopeFreeze",
		"redesign-cycle/AmendScopeGrade",
		"redesign-cycle/AmendScopePublished",
		"redesign-cycle/AmendScopeRestored",
		"redesign-cycle/AmendScopeSettle",
		"redesign-cycle/AmendScopeWireApply",
		"redesign-cycle/AmendScopeWireRedirect",
		"redesign-cycle/AmendScopeWiring",
		"scope-grade-unit/",
		"scope-grade-unit/:seam",
		"scope-grade-unit/ScopeGradeReview",
		"scope-grade-unit/scopeGradeUnitAllocate",
		"scope-grade-unit/scopeGradeUnitContext",
		"scope-grade-unit/scopeGradeUnitDone",
		"scope-grade-unit/scopeGradeUnitFailed",
		"scope-grade-unit/scopeGradeUnitPacket",
		"scope-grade/",
		"scope-grade/:seam",
		"scope-grade/ScopeGradeProceed",
		"scope-grade/ScopeGradeRedirect",
		"scope-grade/ScopeGradeStop",
		"scope-grade/scopeGradeCollect",
		"scope-grade/scopeGradeHistory",
		"scope-grade/scopeGradePrepare",
		"scope-grade/scopeGradeUnits",
		"scope-replacement-verification/",
		"scope-replacement-verification/:seam",
		"scope-replacement-verification/FixesReviewed",
		"scope-replacement-verification/FixesUnverified",
		"scope-replacement-verification/ReviewFixes",
		"super-code/ScopedReviewSource",
		"super-design/DesignFixScopeGrade",
		"super-design/DesignFixScopePrepare",
		"super-design/DesignFixScopeRedirect",
		"super-design/DesignFixScopeVerify",
		"super-design/DesignFixSpecCommit",
		"super-design/ScopeGraphApply[GraphPassApply]",
		"super-design/ScopeGraphGrade[GraphPassApply]",
		"super-design/ScopeGraphPrepare[GraphPassApply]",
		"super-design/ScopeGraphReadBack[GraphPassApply]",
		"super-design/ScopeGraphRedirected[GraphPassApply]",
		"super-design/ScopeGraphHeld[GraphPassApply]",
		"superauto/ScopeFixHold",
		"super-design/DesignFixScopeVerdict",
		"super-design/ScopeGraphVerdict[GraphPassApply]",
		"redesign-cycle/AmendScopeVerdict",
		"super-design/AmendUnfiledState",
		"superauto/ScopeAmendmentHandback",
		"superauto/ScopeApplyDesign",
		"superauto/ScopeApplyFix",
		"superauto/ScopeApplyRegression",
		"superauto/ScopeApplyReview",
		"superauto/ScopeApplySweep",
		"superauto/ScopeCheckDesign",
		"superauto/ScopeCorrectDesign",
		"superauto/ScopeCorrectionGate",
		"superauto/ScopeGradeDesign",
		"superauto/ScopeGradeFirstReview",
		"superauto/ScopeGradeFix",
		"superauto/ScopeGradeRegression",
		"superauto/ScopeGradeSweep",
		"superauto/ScopeRetainDesign",
		"superauto/ScopeReadReplacement",
		"superauto/ScopeSettleReplacement",
		"superauto/ScopeVerifyReplacement",
		"superauto/ScopeReviseFix",
		"superauto/ScopeReviseRegression",
		"superauto/ScopeReviseSweep",
		"super-roast-core-scout/RoastScoutFamily",
		"super-roast-core-scout/RoastScoutRunOther",
		"super-roast-core-scout/RoastScoutUnavailable",
		"super-roast-extra-scout/RoastScoutFamily",
		"super-roast-extra-scout/RoastScoutRunOther",
		"super-roast-extra-scout/RoastScoutUnavailable",
		// sw-tydx: the fix-review scout states.
		"super-roast-core-scout/RoastScoutFixReview",
		"super-roast-core-scout/RoastScoutFixReviewOther",
		"super-roast-extra-scout/RoastScoutFixReview",
		"super-roast-extra-scout/RoastScoutFixReviewOther",
		// sw-5bbi: a declined base conflict resolution returns a partial handback.
		"superauto/BaseConflictHandback",
	)
	for def, repairs := range map[string][]string{
		"design-local-s1": {"LocalPromoteGateRepair", "LocalPromoteTrackerRepair", "LocalRepair", "LocalStepBack"},
		"redesign-cycle":  {"BeadsFiledTrackerRepair", "BeadsWireTrackerRepair", "LedgerDecisionGateRepair", "LedgerFixerGateRepair", "LedgerOnwardGateRepair", "RedesignGateRepair"},
		"super-design":    {"ApplyPromoTrackerRepair", "CoverageApply", "CoverageDisposition", "CursorGateRepair", "CursorTrackerRepair", "Fix", "GraphPassGateRepair", "GraphPassTrackerRepair", "LedgerDecisionGateRepair", "LedgerFixerGateRepair", "LedgerOnwardGateRepair", "PromoGateRepair", "PromoRepair", "PromoStepBack", "ScopeSizeGateRepair", "SweepGateRepair", "SweepTrackerRepair", "SweepWireTrackerRepair"},
		"superauto":       {"FixGateRepair", "RegressionBlockedGateRepair", "RegressionGateRepair", "ScopeCorrectDesign", "SweepRepairGateRepair"},
	} {
		for _, repair := range repairs {
			for _, phase := range []string{"ScopeGraphApply", "ScopeGraphGrade", "ScopeGraphHeld", "ScopeGraphPrepare", "ScopeGraphReadBack", "ScopeGraphRedirected", "ScopeGraphVerdict"} {
				wantAdded = append(wantAdded, def+"/"+phase+"["+repair+"]")
			}
		}
	}
	// sw-tu03: each routed spent state's read-back of the operations a
	// grade kept.
	for def, spents := range map[string][]string{
		"design-local-s1": {"LocalPromoteGateSpent", "LocalPromoteTrackerSpent", "LocalRepairSpent"},
		"redesign-cycle":  {"BeadsFiledTrackerSpent", "BeadsWireTrackerSpent", "RedesignGateSpent", "gateSpentOf[LedgerDecisionGated]", "gateSpentOf[LedgerFixerGated]", "gateSpentOf[LedgerOnwardGated]"},
		"super-design": {"ApplyPromoTrackerSpent", "CursorGateSpent", "CursorTrackerSpent", "GraphPassGateSpent", "GraphPassTrackerSpent", "PromoGateSpent", "PromoRepairSpent",
			"ScopeSizeGateSpent", "SweepGateSpent", "SweepTrackerSpent", "SweepWireTrackerSpent", "gateSpentOf[LedgerDecisionGated]", "gateSpentOf[LedgerFixerGated]", "gateSpentOf[LedgerOnwardGated]"},
	} {
		for _, spent := range spents {
			wantAdded = append(wantAdded, def+"/ScopeKeptReadBack["+spent+"]")
		}
	}
	// sw-y1sf: the re-checks that decide an idempotent command's uncertain
	// outcome from the world.
	wantAdded = append(wantAdded, "scope-grade-unit/scopeGradeUnitRecheck", "super-roast/RoastWriteFindingsRecheck",
		"super-roast/RoastWriteReportRecheck", "superauto/SweepRepairIntentRecheck")
	// sw-0owe: the step-back seat is skipped when nothing is open above Nit.
	wantAdded = append(wantAdded, "super-design/StepSelect", "superauto/StepSelect")
	slices.Sort(wantAdded)
	if !slices.Equal(added, wantAdded) {
		var extra, missing []string
		for _, k := range added {
			if !slices.Contains(wantAdded, k) {
				extra = append(extra, k)
			}
		}
		for _, k := range wantAdded {
			if !slices.Contains(added, k) {
				missing = append(missing, k)
			}
		}
		t.Errorf("shape entries added since B3 differ: unexpected %v; expected but absent %v", extra, missing)
	}
}
