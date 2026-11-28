package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/gh"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func topView(t *testing.T) wf.DefView {
	t.Helper()
	return wf.Inspect(Definition())
}

func topState(t *testing.T, name string) wf.StateView {
	t.Helper()
	return findState(t, topView(t), name)
}

// walkDefs calls fn on v and every descendant DefView.
func walkDefs(v wf.DefView, fn func(wf.DefView)) {
	fn(v)
	for _, c := range v.Children {
		walkDefs(c, fn)
	}
}

func TestDefinitionLintsAndRenders(t *testing.T) {
	t.Parallel()
	d := Definition()
	if d.Name() != "superauto" {
		t.Fatalf("def name %q, want superauto", d.Name())
	}
	if ps := d.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
		t.Fatalf("lint problems: %v", ps)
	}
	out := d.Render()
	for id, name := range laneAStates {
		if !strings.Contains(out, name) {
			t.Errorf("render lacks %s (%s)", name, id)
		}
	}
	if d.Mermaid() == "" || d.Hash() == "" {
		t.Error("empty mermaid export or hash")
	}
}

func TestLaneAStatesMapped(t *testing.T) {
	t.Parallel()
	want := []string{"P0", "P1", "P2", "P3", "P4", "P5", "P6", "P6a", "S1", "S2", "S2a", "S3", "S4",
		"S5.0", "S5.1", "S5.2", "S5.3", "S5.4", "S5.5", "S5.D", "S5.R", "S5.G", "S6", "S6a", "S7", "S8"}
	var got []string
	for k := range laneAStates {
		got = append(got, k)
	}
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Fatalf("laneAStates keys %v, want %v", got, want)
	}
	present := map[string]bool{}
	for _, s := range topView(t).States {
		present[s.Name] = true
	}
	for id, name := range laneAStates {
		if !present[name] {
			t.Errorf("%s maps to %s, which is not a state", id, name)
		}
	}
	for _, id := range []string{"S1", "S2", "S2a"} {
		if laneAStates[id] != "Design" {
			t.Errorf("%s maps to %s, want Design", id, laneAStates[id])
		}
	}
}

func TestNoStubReachable(t *testing.T) {
	t.Parallel()
	v := topView(t)
	walkDefs(v, func(dv wf.DefView) {
		if strings.HasPrefix(dv.Name, "stub-") {
			t.Errorf("stub definition %s is reachable", dv.Name)
		}
		for _, s := range dv.States {
			if strings.HasPrefix(s.Child, "stub-") {
				t.Errorf("%s/%s has stub child %s", dv.Name, s.Name, s.Child)
			}
		}
	})
	if len(v.Children) == 0 {
		t.Fatal("no children: the walk proved nothing")
	}
}

// statePhase is the run.md phase each top-level state belongs to; pre-flight
// states and terminals have none (run.md does not exist yet, or the run ended).
var statePhase = map[string]Phase{
	"Design": PhaseDesign, "ScopeApplyDesign": PhaseDesign,
	"ScopeApplyReview": PhaseCode,
	"Code":             PhaseCode, "ReportCollect": PhaseCode, "CodeLanded": PhaseCode,
	"RoastCode": PhaseRoastCode,
	"RoundArg":  PhaseFixLoop, "ConvergedTest": PhaseFixLoop, "StepKeys": PhaseFixLoop, "StepLedger": PhaseFixLoop,
	"StepBackAgent": PhaseFixLoop, "StepBack": PhaseFixLoop, "CapThrashTest": PhaseFixLoop,
	"RedesignGate": PhaseFixLoop, "ScopeAgent": PhaseFixLoop, "ScopeFilter": PhaseFixLoop,
	"PunchProject": PhaseFixLoop, "PunchItems": PhaseFixLoop, "FileFixBeads": PhaseFixLoop, "FixWire": PhaseFixLoop, "AmendDesign": PhaseFixLoop,
	"RegressionPass": PhaseFixLoop, "FinalSHAGate": PhaseFixLoop, "ConflictAgent": PhaseFixLoop,
	"ReenterCode":  PhaseFixLoop,
	"SweepPrepare": PhaseReport, "SweepMeasurementRead": PhaseReport, "SweepDiagnosis": PhaseReport, "SweepRepairBeads": PhaseReport, "SweepRepairIntent": PhaseReport, "SweepRepairCode": PhaseReport, "SweepRepairCollect": PhaseReport, "SweepRepairSettled": PhaseReport,
	"ReportSweep": PhaseReport, "SweepFix": PhaseReport, "ReportRender": PhaseReport,
	"ReportMeasurementGate": PhaseReport, "Report": PhaseReport, "ReportStalled": PhaseReport,
	"Finish": PhaseFinish,
	"Done":   PhaseDone,
}

func TestPhaseBoundariesWriteRunMD(t *testing.T) {
	t.Parallel()
	v := topView(t)
	boundaries := 0
	for _, s := range v.States {
		from, ok := statePhase[s.Name]
		if !ok {
			continue
		}
		for _, e := range s.Edges {
			to, ok := statePhase[e.To]
			if !ok || to == from {
				continue
			}
			boundaries++
			if !slices.Contains(s.Produces, "run.md") {
				t.Errorf("%s -> %s crosses %s -> %s but does not produce run.md (produces %v)", s.Name, e.To, from, to, s.Produces)
			}
		}
	}
	if boundaries < 8 {
		t.Errorf("only %d phase boundaries found; the table is stale", boundaries)
	}
	if p := topState(t, "CreateRunMD").Produces; !slices.Contains(p, "run.md") {
		t.Errorf("CreateRunMD produces %v, want run.md", p)
	}
	// Every phase has a state in the table, so no boundary is skipped.
	for _, ph := range Phases {
		if ph == PhaseRoastDesign {
			continue // S2 runs inside the Design Sub
		}
		found := false
		for _, p := range statePhase {
			found = found || p == ph
		}
		if !found {
			t.Errorf("no state belongs to phase %s", ph)
		}
	}
	// Every run-phase state reads or writes a run-state artifact.
	for name := range statePhase {
		s := findState(t, v, name)
		if s.Kind != "terminal" && len(s.Consumes) == 0 && len(s.Produces) == 0 {
			t.Errorf("%s declares no run-state artifact", name)
		}
	}
}

func TestRunOptionsTyped(t *testing.T) {
	t.Parallel()
	v := topView(t)
	want := []string{"RequireObligation bool", "Autonomous bool", "PlanOneShot bool", "SkipPlanRoast bool", "SkipCodeRoast bool", "Scouts superauto.ScoutFamilies", "RunBrief bool"}
	if !slices.Equal(v.Options, want) {
		t.Errorf("options %v, want %v", v.Options, want)
	}
	skip := false
	for _, e := range topState(t, "RoastCode").Edges {
		if strings.Contains(e.When, "SkipCodeRoast") && e.To == "FinalSHAGate" {
			skip = true
		}
	}
	if !skip {
		t.Error("RoastCode has no SkipCodeRoast route-around edge to FinalSHAGate")
	}
	design := findState(t, v.Children[0], "RoastOffer")
	if v.Children[0].Name != "super-design" {
		t.Fatalf("first child %s, want super-design", v.Children[0].Name)
	}
	found := false
	for _, e := range design.Edges {
		found = found || strings.Contains(e.When, "SkipPlanRoast")
	}
	if !found {
		t.Error("the Design child has no SkipPlanRoast edge")
	}
	if !slices.Contains(v.Counters, "roastCodeRound") || !slices.Contains(v.Counters, "redesignCycles.code") {
		t.Errorf("counters %v lack the code-loop counters", v.Counters)
	}
}

func TestSkipCodeRoastRoutesAround(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, designDone(), codeDrained())
	route := tr.Route()
	assertRouteOrderIn(t, route, "", "CodeLanded", "RoastCode", "FinalSHAGate", "ReportSweep")
	for _, s := range route {
		if strings.HasPrefix(s, "super-roast/") || s == "RoundArg" {
			t.Errorf("skipCodeRoast entered %s; route %v", s, route)
		}
	}
	if i := slices.Index(route, "RoastCode"); i < 0 || i+1 >= len(route) || route[i+1] != "FinalSHAGate" {
		t.Errorf("RoastCode is not followed by FinalSHAGate: %v", route)
	}
	for _, rr := range tr.Journal() {
		if rr.Kind == wf.JournalChildSpawned && rr.State == "RoastCode" {
			t.Errorf("RoastCode spawned a child under skipCodeRoast: %s", rr.Data)
		}
	}
}

func TestNoSkipCodeRoastRunsTheRoast(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained())
	if !slices.Contains(tr.Route(), "super-roast/fakeRoastRound") {
		t.Errorf("without skipCodeRoast the code roast did not run: %v", tr.Route())
	}
	// superauto has no profile input: its roast child is spawned with none, so
	// the roast's header renders the inferred profile.
	spawned := 0
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalChildSpawned || j.State != "RoastCode" {
			continue
		}
		spawned++
		var d wf.ChildSpawnedData
		if err := json.Unmarshal(j.Data, &d); err != nil {
			t.Fatal(err)
		}
		var in RoastInput
		if err := tr.DecodeValue(d.Input, &in); err != nil {
			t.Fatal(err)
		}
		if in.Profile != "" || strings.Contains(string(d.Input), `"profile"`) {
			t.Errorf("superauto's code roast was spawned with a profile: %s", d.Input)
		}
	}
	if spawned == 0 {
		t.Error("no RoastCode child spawn found to check")
	}
}

func TestRoastCodeIsPRSub(t *testing.T) {
	t.Parallel()
	v := topView(t)
	rc := topState(t, "RoastCode")
	if rc.Kind != "sub" || rc.Child != "super-roast" {
		t.Errorf("RoastCode kind %q child %q, want sub over super-roast", rc.Kind, rc.Child)
	}
	// The input is built with Mode: ModePR in the Sub's input closure, which the
	// walk never runs; the Roast def itself supports the PR mode.
	roastDef := findDef(t, v, "super-roast")
	if !slices.Contains(roastDef.Enums["roast-route"], string(RoutePRRun)) {
		t.Errorf("super-roast routes %v lack pr-run", roastDef.Enums["roast-route"])
	}
	rd := topState(t, "AmendDesign")
	if rd.Kind != "sub" || rd.Child != "redesign-cycle" {
		t.Errorf("AmendDesign kind %q child %q", rd.Kind, rd.Child)
	}
	if !reaches(v.States, "ConvergedTest", "AmendDesign") {
		t.Error("no findings path from ConvergedTest to AmendDesign")
	}
	if !reaches(v.States, "RoastCode", "ConvergedTest") {
		t.Error("RoastCode does not reach ConvergedTest")
	}
	topState(t, "RegressionPass")
	topState(t, "FinalSHAGate")
	if !reaches(v.States, "ConvergedTest", "RegressionPass") || !reaches(v.States, "RegressionPass", "FinalSHAGate") {
		t.Error("[fix-regression] path ConvergedTest -> RegressionPass -> FinalSHAGate missing")
	}
	if topState(t, "ReenterCode").Child != "super-code" {
		t.Error("ReenterCode is not a Sub over super-code")
	}
	cap := topState(t, "CapThrashTest")
	if want := strconv.Itoa(maxFixRounds + 1); cap.MaxVisits != want {
		t.Errorf("CapThrashTest max visits %q, want %s (a backstop past the deepest depth schedule)", cap.MaxVisits, want)
	}
	if want := strconv.Itoa(MaxFixDepthCycles); topState(t, "AmendDesign").MaxVisits != want {
		t.Errorf("AmendDesign max visits %q, want %s (one redesign per cycle)", topState(t, "AmendDesign").MaxVisits, want)
	}
}

func findDef(t *testing.T, v wf.DefView, name string) wf.DefView {
	t.Helper()
	var out *wf.DefView
	walkDefs(v, func(dv wf.DefView) {
		if dv.Name == name && out == nil {
			c := dv
			out = &c
		}
	})
	if out == nil {
		t.Fatalf("no definition %s in the tree", name)
	}
	return *out
}

func TestPolicyAnswersNonReserved(t *testing.T) {
	t.Parallel()
	v := topView(t)
	if len(v.Policy) == 0 {
		t.Fatal("no policy rules on the top level")
	}
	gates := map[string]string{}
	walkDefs(v, func(dv wf.DefView) {
		for _, s := range dv.States {
			if s.Kind == "gate" {
				gates[dv.Name+"/"+s.Name] = s.Reservation
			}
		}
	})
	for _, r := range v.Policy {
		if got := gates["superauto/"+r.Gate]; got != "policy-answerable" {
			t.Errorf("policy rule for %s: gate is %q, want policy-answerable", r.Gate, got)
		}
		if !strings.Contains(r.When, "Autonomous=true") {
			t.Errorf("policy rule for %s is not guarded by Autonomous: %q", r.Gate, r.When)
		}
		if r.Park == "" {
			t.Errorf("policy rule for %s has no park note", r.Gate)
		}
	}
	if gates["finish/Menu"] != "reserved" {
		t.Errorf("finish merge gate reservation %q, want reserved", gates["finish/Menu"])
	}
	walkDefs(v, func(dv wf.DefView) {
		for _, r := range dv.Policy {
			if r.Gate == "Menu" || r.Gate == "ConfirmDiscard" {
				t.Errorf("%s has a policy rule for reserved gate %s", dv.Name, r.Gate)
			}
		}
	})
}

func TestStopSetClosed(t *testing.T) {
	t.Parallel()
	var terms []string
	for _, s := range topView(t).States {
		if s.Kind == "terminal" {
			terms = append(terms, s.Name)
		}
	}
	got, want := slices.Clone(terms), slices.Clone(stopSet)
	slices.Sort(got)
	slices.Sort(want)
	if !slices.Equal(got, want) {
		t.Errorf("terminals %v, want stopSet %v", got, want)
	}
}

func observesAdapter(s wf.StateView, prefix string) bool {
	for _, o := range s.Observes {
		if strings.HasPrefix(o, prefix) {
			return true
		}
	}
	return false
}

func hasEffect(s wf.StateView, prefix string) bool {
	for _, e := range s.Edges {
		for _, ef := range e.Effects {
			if strings.HasPrefix(ef, prefix) {
				return true
			}
		}
	}
	return false
}

func TestPreflightUsesAdapters(t *testing.T) {
	t.Parallel()
	for name, prefix := range map[string]string{
		"PreflightTracker": "bd.", "SkillVersion": "gh.", "ResumeDiscovery": "git.", "Workspace": "git.",
	} {
		if s := topState(t, name); !observesAdapter(s, prefix) {
			t.Errorf("%s observes %v, want a %s adapter read", name, s.Observes, prefix)
		}
	}
	if !hasEffect(topState(t, "Workspace"), "git.worktree_add key=") {
		t.Error("Workspace has no keyed git.worktree_add effect")
	}
	for _, e := range topState(t, "Workspace").Edges {
		if e.Label == "worktree cut, base observed" && gateTarget(topView(t).States, e.To) != "WriteRunMD" {
			t.Errorf("Workspace %q leads to %s, want WriteRunMD", e.Label, e.To)
		}
	}
	write := topState(t, "WriteRunMD")
	if write.Kind != "command" || !slices.Contains(write.Argv, runMDCreateFromStdinScript) {
		t.Errorf("WriteRunMD kind %q argv %v: want a command running the run.md create script", write.Kind, write.Argv)
	}
	if write.Dir != "" && write.Dir != "{workdir}" {
		t.Errorf("WriteRunMD runs in %q, want the integration worktree", write.Dir)
	}
	create := topState(t, "CreateRunMD")
	if create.Cases == nil || !strings.Contains(strings.Join(create.Argv, " "), "run-marker register") {
		t.Errorf("CreateRunMD cases %v argv %v: want the run-marker register contract with Cases", create.Cases, create.Argv)
	}
	if hasEffect(create, "git.commit") {
		t.Error("CreateRunMD commits run.md: run records live under {records}, never in git")
	}
	for _, name := range []string{"ReportCollect", "Report", "ReportStalled"} {
		s := topState(t, name)
		if s.Cases == nil || !strings.Contains(strings.Join(s.Argv, " "), "report-status") {
			t.Errorf("%s: cases %v argv %v, want a report-status script contract with Cases", name, s.Cases, s.Argv)
		}
	}
	// No raw bd/git argv at the top level apart from the declared sweep command.
	for _, s := range topView(t).States {
		if s.Kind == "command" && s.Name != "ReportSweep" && len(s.Argv) > 0 && (s.Argv[0] == "bd" || s.Argv[0] == "git") {
			t.Errorf("%s runs raw argv %v", s.Name, s.Argv)
		}
	}
}

// ResumeDiscovery has one successor entry edge per entry (design,
// roast-design, code, finish), each writing the predecessor line.
func TestResumeEdgePerSuccessorEntry(t *testing.T) {
	t.Parallel()
	r := topState(t, "ResumeDiscovery")
	n := 0
	for _, e := range r.Edges {
		if !strings.HasPrefix(e.Label, "successor at ") {
			continue
		}
		n++
		if !slices.ContainsFunc(e.Effects, func(ef string) bool { return strings.Contains(ef, "key=run-field/{slug}/predecessor/{run}") }) {
			t.Errorf("successor edge %q writes no predecessor line: %v", e.Label, e.Effects)
		}
	}
	if n != 3 {
		t.Errorf("%d successor entry edges, want 3 (design, roast-design, code)", n)
	}
	if !slices.Contains(edgeLabels(r), "run state unreadable: stop and ask") {
		t.Errorf("no StopAsk edge: %v", edgeLabels(r))
	}
}

func TestFixLoopCountersAndMarkers(t *testing.T) {
	t.Parallel()
	v := topView(t)
	into := topState(t, "CodeLanded")
	if !hasEffect(into, "inc roastCodeRound") {
		t.Error("the edge into RoastCode does not increment roastCodeRound")
	}
	// ReenterCode's drained exit collects first; the round counter rises on
	// the CodeLanded edge into RoastCode, which the collected re-entry crosses.
	if hasEffect(topState(t, "ReenterCode"), "inc roastCodeRound") {
		t.Error("ReenterCode increments roastCodeRound: the CodeLanded edge into RoastCode owns it")
	}
	if !hasEffect(topState(t, "RedesignGate"), "inc redesignCycles.code") {
		t.Error("the edge into AmendDesign does not increment redesignCycles.code")
	}
	if !hasEffect(topState(t, "ConvergedTest"), "shell.run key=run-field/{slug}/roastCodeExit/converged") {
		t.Error("the converged edge does not write roastCodeExit with a key")
	}
	if hasEffect(topState(t, "FileFixBeads"), "bd.") {
		t.Error("FileFixBeads writes tracker effects before validating the effective batch")
	}
	if !hasEffect(topState(t, "ScopeApplyFix"), "bd.create key=") || !hasEffect(topState(t, "ScopeApplyFix"), "bd.update_status key=") ||
		!hasEffect(topState(t, "FixWire"), "bd.dep_add key=") {
		t.Error("ScopeApplyFix lacks keyed bd.update_status or bd.create, or FixWire lacks bd.dep_add")
	}
	if !hasEffect(topState(t, "FinalSHAGate"), "git.merge key=") {
		t.Error("FinalSHAGate has no keyed git.merge for base drift")
	}
	_ = v
}

// sixEightModels is the model every agent state runs on under the 6.8 skills,
// keyed by qualified state (definition/State). super-roast follows its
// assemble-args config.models (triage sonnet, scout opus, dedupe fable, judge
// sonnet, reporter fable); super-code follows its role table (implementer and
// reviewer sonnet, final review and triage opus); the planning and judging
// agents of super-design and super-auto run on opus, the mechanical fixers on
// sonnet.
var sixEightModels = map[string]string{
	"super-design/ScopeReason": "haiku", "super-design/ScopeSizeRepair": "opus", "super-design/CursorSizeRepair": "opus",
	"superauto/StepBackAgent": "opus", "superauto/ScopeAgent": "opus", "superauto/CodeKeptBrief": "opus",
	"superauto/CodeFixPropose": "opus", "superauto/CodeFixCrossCheck": "opus", "superauto/CodeConflictStepBack": "opus",
	"superauto/ConflictAgent": "sonnet", "superauto/SweepFix": "sonnet",
	"super-design/RootBrainstorm": "opus", "super-design/KeyAbs": "opus", "super-design/Decompose": "opus",
	"super-design/PromoReview": "opus", "super-design/PromoRepair": "opus", "super-design/PromoStepBack": "opus", "super-design/CoverageReview": "opus",
	"design-local-s1/LocalBrainstorm": "opus", "design-local-s1/LocalKeyAbs": "opus",
	"design-local-s1/LocalDecompose": "opus", "design-local-s1/LocalPromoReview": "opus", "design-local-s1/LocalRepair": "opus", "design-local-s1/LocalStepBack": "opus",
	"super-design/CoverageCanon": "opus", "super-design/CoverageReview2": "opus", "super-design/CoverageUnion": "opus",
	"super-design/CoverageApply": "opus", "super-design/Step1": "opus", "super-design/Fix": "opus",
	"super-design/FixPropose": "opus", "super-design/FixCrossCheck": "opus", "super-design/ConflictStepBack": "opus",
	"super-design/CoverageDisposition": "opus",
	"super-design/GraphJudge":          "opus",
	"super-roast/RoastHandAssemble":    "haiku", "super-roast/RoastAssembler": "haiku", "super-roast/RoastTriage": "sonnet",
	"scope-grade-unit/ScopeGradeReview": "fable", "superauto/ScopeCorrectDesign": "opus",
	"super-roast/RoastDedupe": "fable", "super-roast/RoastReporter": "fable",
	"super-roast/RoastProvenanceJudge":     "sonnet",
	"super-roast-core-scout/RoastScoutRun": "opus", "super-roast-extra-scout/RoastScoutRun": "opus",
	"super-roast-core-scout/RoastScoutRunOther": "opus", "super-roast-extra-scout/RoastScoutRunOther": "opus",
	"super-roast-core-scout/RoastScoutFixReview": "opus", "super-roast-extra-scout/RoastScoutFixReview": "opus",
	"super-roast-core-scout/RoastScoutFixReviewOther": "opus", "super-roast-extra-scout/RoastScoutFixReviewOther": "opus",
	"super-roast-judge-seat/RoastSeatJudge":      "sonnet",
	"super-roast-identity/RoastIdentityJudge":    "sonnet",
	"redesign-cycle/Started":                     "opus",
	"redesign-cycle/BeadsFiledRepair":            "opus",
	"fix-verification/ReviewFixes":               "opus",
	"scope-replacement-verification/ReviewFixes": "opus",
	"super-code/RederiveConflictTasks":           "opus",
	"super-code/Sweep":                           "sonnet", "super-code/FinalRev": "opus",
	"task/Implement": "sonnet", "task/Review": "sonnet", "task/Fix": "sonnet", "task/Rebase": "sonnet", "task/Triage": "opus",
}

// agentStates lists every agent state reachable from the top-level Def, Subs
// and Map children included, by qualified state.
func agentStates(t *testing.T) map[string]wf.StateView {
	t.Helper()
	out := map[string]wf.StateView{}
	walkDefs(topView(t), func(dv wf.DefView) {
		for _, s := range dv.States {
			if s.Kind == "agent" {
				out[dv.Name+"/"+s.Name] = s
			}
		}
	})
	if len(out) < 20 {
		t.Fatalf("only %d agent states found: the walk reached too little", len(out))
	}
	return out
}

func TestEveryAgentStateHasModelHint(t *testing.T) {
	t.Parallel()
	agents := agentStates(t)
	for q, s := range agents {
		want, ok := sixEightModels[q]
		if strings.HasSuffix(q, "GateRepair") || strings.HasSuffix(q, "TrackerRepair") {
			want, ok = "opus", true // every graph gate's and tracker repair (graphGateState, trackerRepair) is one opus site each
		}
		if !ok {
			t.Errorf("agent state %s has no row in sixEightModels", q)
			continue
		}
		tier := map[string]string{"haiku": "light", "sonnet": "standard", "opus": "strong", "fable": "top"}[want]
		if tier == "" || !strings.Contains(" "+s.Dispatch+" ", " tier="+tier+" ") {
			t.Errorf("agent state %s dispatch %q, want tier=%s (the %s row of sixEightModels)", q, s.Dispatch, tier, want)
		}
	}
	for q := range sixEightModels {
		if _, ok := agents[q]; !ok {
			t.Errorf("sixEightModels row %s names no reachable agent state", q)
		}
	}
}

func TestInlinePromptsOnlyOnAllowList(t *testing.T) {
	t.Parallel()
	agents := agentStates(t)
	for q, s := range agents {
		// A file reference is one path (PromptFile) or "one of a | b" (PromptFor);
		// inline text is anything else.
		inline := strings.ContainsAny(s.Prompt, " \n") && !strings.HasPrefix(s.Prompt, "one of ")
		if inline {
			if _, ok := inlinePromptStates[q]; !ok {
				t.Errorf("agent state %s carries an inline prompt %q outside inlinePromptStates", q, s.Prompt)
			}
		} else if why, ok := inlinePromptStates[q]; ok {
			t.Errorf("agent state %s names a prompt file but is allow-listed as inline (%s)", q, why)
		}
	}
	for q := range inlinePromptStates {
		if _, ok := agents[q]; !ok {
			t.Errorf("inlinePromptStates row %s names no reachable agent state", q)
		}
	}
}

func TestNoStubYieldTopLevel(t *testing.T) {
	t.Parallel()
	for _, f := range []string{"superauto.go", "finish.go", "scripts.go"} {
		b, err := os.ReadFile(f)
		if err != nil {
			t.Fatal(err)
		}
		src := string(b)
		for _, bad := range []string{"stub", "var r R; return r", "return nil }", "func(wf.Ctx) error { return nil }"} {
			if strings.Contains(src, bad) {
				t.Errorf("%s contains %q: a stub yield or an always-nil check", f, bad)
			}
		}
	}
}

// ---------------------------------------------------------------- scripted top-level runs
//
// The top level runs over fakes of the heavy sub-definitions (design, code,
// roast, redesign): one agent each, whose submitted result picks the terminal
// and is the child's result. The real finish runs. The sub-definitions have
// their own engine tests.

type (
	fakeDesignRun   struct{}
	fakeCodeRun     struct{}
	fakeRedesignRun struct{}
)

func fakeDesign() wf.Child[DesignInput, DesignResult] {
	d := wf.New("super-design")
	run := wf.NewAgent[fakeDesignRun, DesignResult](d)
	ready := wf.NewTerminal[DesignReady](d, wf.Success)
	stopped := wf.NewTerminal[DesignStopped](d, wf.Stopped)
	review := wf.NewTerminal[DesignReview](d, wf.Success)
	capped := wf.NewTerminal[DesignCappedBlocking](d, wf.Stopped)
	run.Spec(wf.PromptText("fake design"), wf.Retry[fakeDesignRun](wf.Const(1), run.To(stopped, "dead")))
	run.RouteCases(wf.Cases[fakeDesignRun, DesignResult](func(o DesignResult) DesignOutcome { return o.Outcome }, designOutcomes(d),
		wf.On(DesignReadyOutcome, run.To(ready, "ready")), wf.On(DesignStoppedOutcome, run.To(stopped, "stopped")),
		wf.On(DesignReviewOutcome, run.To(review, "review")), wf.On(DesignCappedBlockingOutcome, run.To(capped, "capped"))))
	out := func(c wf.Ctx) DesignResult { return wf.OutputOf(c, run) }
	wf.Yield(ready, out)
	wf.Yield(stopped, out)
	wf.Yield(review, out)
	wf.Yield(capped, out)
	return wf.Typed[DesignInput, DesignResult](d)
}

// fakeCode mirrors the real child's result: the invocation id it ran under is
// the one in its input.
func fakeCode() wf.Child[CodeInput, CodeResult] {
	d := wf.New("super-code")
	run := wf.NewAgent[fakeCodeRun, CodeResult](d)
	drained := wf.NewTerminal[CodeDrained](d, wf.Success)
	stalled := wf.NewTerminal[CodeStalled](d, wf.Stalled)
	budget := wf.NewTerminal[CodeBudget](d, wf.Stopped)
	conflict := wf.NewTerminal[CodeConflictUnresolved](d, wf.Stopped)
	run.Spec(wf.PromptText("fake code"), wf.Retry[fakeCodeRun](wf.Const(1), run.To(stalled, "dead")))
	run.RouteCases(wf.Cases[fakeCodeRun, CodeResult](func(o CodeResult) CodeOutcome { return o.Outcome }, codeOutcomes(d),
		wf.On(CodeDrainedOutcome, run.To(drained, "drained")), wf.On(CodeStalledOutcome, run.To(stalled, "stalled")),
		wf.On(CodeBudgetOutcome, run.To(budget, "budget")), wf.On(CodeOutageOutcome, run.To(stalled, "outage")),
		wf.On(CodeBlockedOutcome, run.To(stalled, "blocked")),
		wf.On(CodeConflictUnresolvedOutcome, run.To(conflict, "unresolved conflict"))))
	out := func(c wf.Ctx) CodeResult {
		r := wf.OutputOf(c, run)
		r.InvocationID = wf.InputOf[CodeInput](c).InvocationID
		return r
	}
	wf.Yield(drained, out)
	wf.Yield(stalled, out)
	wf.Yield(budget, out)
	wf.Yield(conflict, out)
	return wf.Typed[CodeInput, CodeResult](d)
}

func fakeRedesign() wf.Child[RedesignInput, RedesignResult] {
	return fakeRedesignNamed("redesign-cycle")
}

// fakeRedesignNamed is fakeRedesign under name, for a definition that also
// runs the real redesign-cycle (inside the real Code).
func fakeRedesignNamed(name string) wf.Child[RedesignInput, RedesignResult] {
	d := wf.New(name)
	run := wf.NewAgent[fakeRedesignRun, RedesignResult](d)
	applied := wf.NewTerminal[RedesignApplied](d, wf.Success)
	aborted := wf.NewTerminal[RedesignAborted](d, wf.Stopped)
	run.Spec(wf.PromptText("fake redesign"), wf.Retry[fakeRedesignRun](wf.Const(1), run.To(aborted, "dead")))
	run.RouteCases(wf.Cases[fakeRedesignRun, RedesignResult](func(o RedesignResult) RedesignOutcome { return o.Outcome }, redesignOutcomes(d),
		wf.On(Applied, run.To(applied, "applied")), wf.On(Aborted, run.To(aborted, "aborted")),
		wf.On(Thrash, run.To(aborted, "thrash")), wf.On(Unfiled, run.To(aborted, "unfiled")), wf.On(ScopeUnfiled, run.To(aborted, "scope unfiled"))))
	out := func(c wf.Ctx) RedesignResult { return wf.OutputOf(c, run) }
	wf.Yield(applied, out)
	wf.Yield(aborted, out)
	return wf.Typed[RedesignInput, RedesignResult](d)
}

func fakedDefinition() *wf.Def {
	return buildDefinition(fakeDesign(), fakeCode(), fakeRoast(), fakeRedesign(), Finish())
}

// topSkillsRoot writes the prompt files the top level and its finish read.
func topSkillsRoot(t *testing.T) string {
	t.Helper()
	root := fixtureAssets(t)
	for _, f := range []string{"super-design/step-back-prompt.md", "super-auto/scope-filter-prompt.md",
		"super-auto/conflict-agent-prompt.md", "super-auto/sweep-fix-prompt.md", "super-design/graph-repair-prompt.md", "super-design/tracker-repair-prompt.md", "super-design/size-repair-prompt.md"} {
		p := filepath.Join(root, f)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("prompt "+f), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

// topRun is one scripted top-level run: its params, world and the paths the
// world answers for.
type topRun struct {
	requireObligation    bool
	onApply              func(wf.ExternalEffect)
	rejectFinalProof     bool
	rejectDiagnosisProof bool
	params               map[string]string
	world                *wftest.World
	skills               string
	filter               ScopeFilterResult // what the ScopeAgent step submits
}

const (
	topWT      = ".worktrees/super-auto/demo"
	topReport1 = "/records/demo-roast-pr-1.md"
	topReport2 = "/records/demo-roast-pr-2.md"
	topRun1    = "/records/run.md"
)

func newTopRun(t *testing.T) *topRun {
	t.Helper()
	return newTopRunWithAssets(t, topSkillsRoot(t))
}

func newTopRunWithAssets(t *testing.T, sk string) *topRun {
	return newTopRunWithRecords(t, sk, "/records")
}

func newTopRunWithRecords(t *testing.T, sk, root string) *topRun {
	t.Helper()
	rec := func(p string) string { return filepath.Join(root, demoPath(p)) }
	r := &topRun{skills: sk, params: map[string]string{
		measurementExecutableParam: "/fixture/super", // wftest owns the shell command result
		"slug":                     "demo", "goal": "demo goal", "runTag": "t1", "coordinatorSource": "none: test run", "tools": "subagents", "skillVersion": "6.8",
		"records": root, "repo": "/repo", "base": "main", "pluginRepo": "o/p", "pluginRef": "v6.8",
		SuiteParam: "go test ./...", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "",
	}}
	w := newGateWorld()
	wftest.Set(w, bd.Ready(""), []bd.Issue{})
	noLedgerYet(w, root, topWT, "tip1")
	// No carried code-roast rounds: a run with no predecessor.
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", root, "demo", "pr")), shell.Result{})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", carriedRoundsScript, "carried-rounds", root, "demo", "design")), shell.Result{})
	wftest.Set(w, bd.CloseEligible("E1"), []string{"E1"})
	wftest.Set(w, gh.PluginJSON("o/p", "v6.8"), gh.Plugin{Name: "superpowers", Version: "6.8"})
	wftest.Set(w, git.WorktreeList("/repo"), []git.Worktree{})
	wftest.Set(w, git.MergeBase("/repo", "main", "HEAD"), "base1")
	// The integration worktree, its head, and the base it was cut from.
	wftest.Set(w, git.Head(topWT), "tip1")
	wftest.Set(w, git.MergeBase(topWT, "main", "HEAD"), "base1")
	wftest.Set(w, git.RevParse(topWT, "main"), "base1")
	wftest.Set(w, bd.ListByLabel("sp:E1"), []bd.Issue{
		{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}})
	// The finish: the report exists and is clean; the worktree is clean.
	wftest.Set(w, fsx.Exists(rec(ReportPath)), true)
	wftest.Set(w, fsx.Exists(topWT), true)
	wftest.Set(w, shell.Observe(shell.Run("bash", sk+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1").In(topWT)), shell.Result{Stdout: "status: clean\n"})
	wftest.Set(w, shell.Observe(shell.Run("cat", rec(RunMDPath))), shell.Result{Stdout: "phase: finish\n"})
	// The report's observations: the records root, the commits and changed
	// paths of main..tip1, and the epic's beads (bd.ListByLabel above).
	setReportFacts(w, "tip1", "", "")
	wftest.Set(w, shell.Observe(shell.Run("printf", "%s", root).In(topWT)), shell.Result{Stdout: root})
	wftest.Set(w, git.Status(topWT), git.StatusResult{Clean: true})
	wftest.Set(w, git.RevParse(topWT, "refs/heads/super-auto/demo"), "tip1")
	wftest.Set(w, shell.Observe(shell.Run("bash", sk+"/super-code/scripts/stop-run-processes", "--check", topWT).In(".")), shell.Result{})
	// The readiness receipts: a complete collection, no deferrals, no scope rounds.
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "collection", rec(CollectionPath)).In(topWT)), shell.Result{Stdout: `{"complete":true,"missing":[]}`})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "deferrals", rec(DeferralsPath)).In(topWT)), shell.Result{})
	wftest.Set(w, roastResultObservation(""), shell.Result{})
	wftest.Set(w, roastResultObservation(roastReportJSONPathOf(root+"/demo-roast-pr-1.md")), shell.Result{})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", scopeRoundsScript, "scope-rounds", rec("")).In(topWT)), shell.Result{Stdout: "[]"})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", latestRoastScript, "latest-roast", rec("")).In(topWT)), shell.Result{})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", parkedReadScript, "parked-read", rec(ParkedPath))), shell.Result{})                  // nothing parked
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "finish-build", rec(FinishBuildPath)).In(topWT)), shell.Result{}) // no finish build ran
	// No task merged yet: the progress ledger the code-roast settlement reads.
	setLegacyProgress(w, root+"/sdd/E1-plan/progress.md", shell.Result{})
	r.world = w
	repairWorld(t, r, "pass")
	return r
}

func (r *topRun) run(t *testing.T, o Options, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	def := fakedDefinition()
	if r.requireObligation {
		def = buildDefinition(fakeDesign(), fakeCode(), fakeRoast(), fakeRedesign(), Finish(), true)
	}
	return wftest.New(def, wftest.WithOptions(o), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t)).Run(steps...)
}

// roastFinding is a confirmed finding of a scripted roast report.
func roastFinding(severity, location string) ReportFinding {
	return ReportFinding{Severity: severity, Location: location, Claim: "claim at " + location, Evidence: "evidence"}
}

// setRoast scripts the typed result the fix loop reads beside a report.
func (r *topRun) setRoast(report string, res RoastReportResult) {
	b, err := json.Marshal(res)
	if err != nil {
		panic(err)
	}
	wftest.Set(r.world, shell.Observe(shell.Run("cat", roastReportJSONPathOf(report))), shell.Result{Stdout: string(b)})
	// ReportRender reads the same typed result to fill the report's roasts.
	wftest.Set(r.world, roastResultObservation(roastReportJSONPathOf(report)), shell.Result{Stdout: string(b)})
}

// roastResultObservation is ReportRender's read of the roast's typed result at
// path ("" when no roast ran).
func roastResultObservation(path string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", receiptReadScript, "roast-result", path).In(topWT))
}

func roastResult(verdict string, qualifiers []string, confirmed ...ReportFinding) RoastReportResult {
	if qualifiers == nil {
		qualifiers = []string{}
	}
	if confirmed == nil {
		confirmed = []ReportFinding{}
	}
	return RoastReportResult{Verdict: verdict, Qualifiers: qualifiers, Confirmed: confirmed, Rejected: []string{}, Nits: []string{},
		Escalations: []string{}, SeatAgreement: "seat agreement: unanimous"}
}

// fixRound scripts round 1's inputs: the round-1 report's confirmed findings,
// the scope filter's answer, the punch-list file read through `cat` in the
// integration worktree, and the epic's beads once the fix bead exists.
func (r *topRun) fixRound(findings []ReportFinding, filter ScopeFilterResult, punch string, extra ...bd.Issue) {
	r.setRoast(topReport1, roastResult("Blocking", nil, findings...))
	r.filter = filter
	wftest.Set(r.world, punchFileRead(rec(strings.NewReplacer("{mode}", "pr", "{round}", "1").Replace(PunchListPath))), shell.Result{Stdout: punch})
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), append([]bd.Issue{
		{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}, extra...))
}

// stepBackLocal is a step-back result that decides local fixes.
func stepBackLocal() StepBackResult {
	return StepBackResult{Decision: "local", Triggers: []string{}, Summary: "independent findings", Pattern: "none", Clusters: []StepBackCluster{}}
}

// scopeStep submits the scope filter's typed answer.
func (r *topRun) scopeStep() wftest.Step {
	f := r.filter
	if f.Findings == nil {
		f.Findings = []ScopeFilterEntry{}
	}
	return wftest.SubmitAt("ScopeAgent", f)
}

func (r *topRun) verdictClean(report string) {
	r.setRoast(report, roastResult("clean", []string{"converged"}))
}

func designDone() wftest.Step {
	return wftest.SubmitAt("fakeDesignRun", DesignResult{Outcome: DesignReadyOutcome, EpicID: "E1"})
}

func codeDrained() wftest.Step {
	return wftest.SubmitAt("fakeCodeRun", drainedCodeResult())
}

// reportSteps scripts the report and the finish of a run that keeps its branch.
func reportSteps() []wftest.Step {
	return []wftest.Step{
		wftest.AnswerAt("finish/Menu", "coordinator"),
	}
}

// Match the engine binding grammar (wf/engine_bind.go), rather than shell/awk
// block braces or JSON punctuation carried as literal command text.
var appliedPlaceholder = regexp.MustCompile(`\{[A-Za-z][A-Za-z0-9_.-]*\}`)

func TestAppliedPlaceholderGrammar(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		text    string
		missing bool
	}{
		{`awk '/^codeBuckets:/ { bucket=1; print }'`, false},
		{`{"status":"pass"}`, false},
		{`cat {codeProgressPath}`, true},
		{`echo {work.title}`, true},
		{`echo {suite-command}`, true},
	} {
		if got := appliedPlaceholder.MatchString(c.text); got != c.missing {
			t.Errorf("placeholder check %q=%v want %v", c.text, got, c.missing)
		}
	}
}

func TestTopLevelHappyPathScripted(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport1)
	steps := append([]wftest.Step{
		designDone(), codeDrained(),
		roastRound(Converged, 0, topReport1),
	}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)

	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "PreflightTracker", "PreflightCapability", "SkillVersion", "ResumeDiscovery",
		"Flags", "Workspace", "CreateRunMD", "Design", "Code", "ReportCollect", "CodeLanded", "RoastCode", "RoundArg",
		"ConvergedTest", "FinalSHAGate", "ReportSweep", "ReportRender", "Report", "Finish", "Done")
	for _, s := range tr.Route() {
		if s == "superauto/StepBackAgent" || s == "superauto/ReenterCode" {
			t.Errorf("a converged first round entered %s", s)
		}
	}
	// No applied command or effect carries an unbound placeholder.
	for _, e := range wftest.Applied(r.world) {
		if a := argvString(e); appliedPlaceholder.MatchString(a) {
			t.Errorf("applied command carries an unbound placeholder: %q", a)
		}
	}
	// The workspace was cut from the base and the gate bead closed at the loop exit.
	ops := appliedOps(r.world)
	for _, want := range []string{"git.worktree_add", "bd.close"} {
		if !slices.Contains(ops, want) {
			t.Errorf("applied %v lack %s", ops, want)
		}
	}
	closed := map[string]bool{}
	for _, e := range wftest.Applied(r.world) {
		if e.Adapter == "bd" && e.Op == "close" {
			closed[fmt.Sprint(e.Args["id"])] = true
		}
	}
	// The finish menu answered keep: acceptance is pending, so the root stays open.
	if !closed["G1"] || closed["E1"] {
		t.Errorf("closed beads %v, want the gate G1 and the root E1 left open", closed)
	}
}

// gateCloses lists the ids of every applied close of the fix-loop gate bead.
func gateCloses(r *topRun) []string {
	ids := []string{}
	for _, e := range wftest.Applied(r.world) {
		if e.Adapter == "bd" && e.Op == "close" && fmt.Sprint(e.Args["reason"]) == topGateTitle {
			ids = append(ids, fmt.Sprintf("%q", e.Args["id"]))
		}
	}
	return ids
}

// noGateBead is the epic's bead list with the integration sweep and no gate
// bead: nothing in the run files one.
func noGateBead(r *topRun) {
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}})
}

func TestGateCloseNeedsTheGateBead(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	noGateBead(r)
	r.verdictClean(topReport1)
	steps := append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	if ids := gateCloses(r); len(ids) != 0 {
		t.Errorf("gate closes %v with no gate bead, want none", ids)
	}
	var phased bool
	for _, e := range wftest.Applied(r.world) {
		a := argvString(e)
		phased = phased || (e.Adapter == "shell" && strings.Contains(a, "phase") && strings.Contains(a, string(PhaseReport)))
	}
	if !phased {
		t.Error("the base-unmoved edge did not write the report phase")
	}
}

func TestGateCloseNeedsTheGateBeadOnMovedBase(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	noGateBead(r)
	wftest.Set(r.world, git.RevParse(topWT, "main"), "base2")
	r.verdictClean(topReport1)
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(), roastRound(Converged, 0, topReport1))
	if ids := gateCloses(r); len(ids) != 0 {
		t.Errorf("gate closes %v with no gate bead, want none", ids)
	}
	var merged bool
	for _, e := range wftest.Applied(r.world) {
		merged = merged || (e.Adapter == "git" && e.Op == "merge")
	}
	if !merged {
		t.Errorf("moved base: git.merge not applied; ops %v route %v", appliedOps(r.world), tr.Route())
	}
}

// A first code roast that is not converged files the findings as fix beads,
// re-enters super-code and roasts again; the second round converges and the run
// goes on to the report and the finish.
func TestCodeRoastNotConvergedTakesFixRound(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.verdictClean(topReport2)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "",
		bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	steps := append([]wftest.Step{
		designDone(), codeDrained(),
		roastRound(NotConverged, 1, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()),
		r.scopeStep(),
		wftest.SubmitAt("fakeCodeRun", drainedCodeResult()),
		roastRound(Converged, 0, topReport2),
	}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	t.Log(appliedOps(r.world))
	for _, rr := range tr.Journal() {
		if rr.State == "FileFixBeads" {
			t.Log(rr.Kind, string(rr.Data))
		}
	}

	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "RoastCode", "RoundArg", "ConvergedTest", "StepKeys", "StepLedger", "StepBackAgent",
		"StepBack", "CapThrashTest", "ScopeAgent", "ScopeFilter", "PunchProject", "FileFixBeads", "ReenterCode", "ReportCollect",
		"CodeLanded", "RoastCode", "RoundArg", "ConvergedTest", "FinalSHAGate", "Report", "Finish", "Done")

	// The fix bead is filed under the epic with the I3 triple and a Covers line,
	// blocks the sweep, and the epic is reopened first.
	var created *bd.Issue
	var dep map[string]any
	var reopened bool
	for _, e := range wftest.Applied(r.world) {
		switch {
		case e.Adapter == "bd" && e.Op == "create":
			b, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(b, &is)
			created = &is
		case e.Adapter == "bd" && e.Op == "dep_add":
			dep = e.Args
		case e.Adapter == "bd" && e.Op == "update_status":
			reopened = e.Args["id"] == "E1"
		}
	}
	if created == nil || created.Title != "fix-code-1: [Blocking] a.go:1" || created.Parent != "E1" || !created.NoInheritLabels ||
		created.RootLabel != "sp:E1" || !slices.Equal(must2(beadData(*created)).Covers, []string{"[Blocking] a.go:1"}) {
		t.Errorf("fix bead %+v: want fix-code-1 under E1 with the I3 triple and a Covers line", created)
	}
	if dep == nil || dep["dependent"] != "S1" || dep["blocker"] != "F1" || dep["reason"] != "blocked-by F1: consumes a.go:1" {
		t.Errorf("dep_add args %v: want the sweep S1 blocked by the fix F1 (ids, not titles) with a blocked-by reason", dep)
	}
	if !reopened {
		t.Error("the epic was not reopened before filing")
	}
	// The re-entry ran as its own invocation and was collected under that id.
	var collected bool
	for _, e := range wftest.Applied(r.world) {
		if a := argvString(e); strings.Contains(a, "--collect") && strings.Contains(a, "--invocation reenter-1") {
			collected = true
		}
	}
	if !collected {
		t.Error("the re-entry was not collected under invocation reenter-1")
	}
	// The ledger was rebuilt from the round's report as a --report flag on
	// stdin (S3a: never shell text).
	var ledgerStdin string
	for _, e := range wftest.Applied(r.world) {
		if a := argvString(e); strings.Contains(a, "--loop code") {
			ledgerStdin, _ = e.Args["stdin"].(string)
		}
	}
	if !strings.Contains(ledgerStdin, "--report 1="+filepath.Base(topReport1)) {
		t.Errorf("ledger stdin %q lacks round 1's report", ledgerStdin)
	}
}

// regressionRun scripts a first code roast that converges, whose typed result
// is res, then the given steps.
func regressionRun(t *testing.T, r *topRun, res shell.Result, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	wftest.Set(r.world, shell.Observe(shell.Run("cat", roastReportJSONPathOf(topReport1))), res)
	wftest.Set(r.world, roastResultObservation(roastReportJSONPathOf(topReport1)), res)
	return r.run(t, Options{Autonomous: true},
		append([]wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1)}, steps...)...)
}

// twoFindings is the typed result of a converged roast report with two
// confirmed findings, one tagged [fix-regression], and a tagged finding under
// Rejected, which is not confirmed.
func twoFindings() shell.Result {
	res := roastResult("Blocking", []string{"converged"},
		ReportFinding{Severity: "Blocking", Location: "a.go:1", Claim: "[fix-regression] nil deref", Evidence: "go test fails"},
		ReportFinding{Severity: "Nit", Location: "b.go:2", Claim: "style", Evidence: "read it"})
	res.Rejected = []string{"c.go:3 — [fix-regression] rejected: not reproducible"}
	b, _ := json.Marshal(res)
	return shell.Result{Stdout: string(b)}
}

// regressionEffects returns the bd.create issues applied and whether the
// roastCodeExit marker was written before the first of them.
func regressionEffects(r *topRun) (issues []bd.Issue, markerFirst bool) {
	marker := false
	for _, e := range wftest.Applied(r.world) {
		switch {
		case e.Adapter == "bd" && e.Op == "create":
			if len(issues) == 0 {
				markerFirst = marker
			}
			b, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(b, &is)
			issues = append(issues, is)
		case strings.Contains(argvString(e), "roastCodeExit"):
			marker = true
		}
	}
	return issues, markerFirst
}

// A [fix-regression] verdict files one concrete bead per tagged confirmed
// finding, the marker first, and the regression pass runs: nothing halts on an
// unbound {finding.*} placeholder.
func TestRegressionVerdictFilesConcreteBeads(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := regressionRun(t, r, twoFindings(),
		append([]wftest.Step{wftest.SubmitAt("fakeCodeRun", drainedCodeResult())}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "RoastCode", "RoundArg", "ConvergedTest", "RegressionItems", "RegressionPass", "FinalSHAGate")
	issues, markerFirst := regressionEffects(r)
	if len(issues) != 1 {
		t.Fatalf("filed %d regression beads %+v, want one (the tagged confirmed finding only)", len(issues), issues)
	}
	is := issues[0]
	if is.Title != "fix-regression-1: [Blocking] a.go:1" || is.Parent != "E1" || !is.NoInheritLabels || is.RootLabel != "sp:E1" ||
		!strings.Contains(is.Description, "[fix-regression] nil deref\nevidence: go test fails") {
		t.Errorf("regression bead %+v: want fix-regression-1 under E1 with the I3 triple and the finding text", is)
	}
	if !markerFirst {
		t.Error("the roastCodeExit marker was not written before the bead")
	}
}

// With a collection gap retained the bead is still filed, and the run goes to
// the final-SHA gate without the regression pass.
func TestRegressionBlockedByGapStillFiles(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Exit(r.world, int(CollectGaps), "bash", r.skills+"/super-auto/scripts/report-status", "--collect")
	tr := regressionRun(t, r, twoFindings(), reportSteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	for _, s := range tr.Route() {
		if s == "superauto/RegressionPass" {
			t.Errorf("a retained collection gap still launched the regression pass; route %v", tr.Route())
		}
	}
	assertRouteOrderIn(t, tr.Route(), "", "ConvergedTest", "RegressionItems", "FinalSHAGate")
	if issues, _ := regressionEffects(r); len(issues) != 1 {
		t.Errorf("filed %d beads %+v, want the one tagged finding", len(issues), issues)
	}
}

// An unreadable report result is a bad report, never a clean one: the run
// degrades to the final-SHA gate with the exit recorded, and no bead is filed
// from nothing.
func TestRegressionUnreadableReportDegrades(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	tr := regressionRun(t, r, shell.Result{Stdout: `{"verdict":"Blocking"`}, reportSteps()...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "ConvergedTest", "FinalSHAGate")
	if issues, _ := regressionEffects(r); len(issues) != 0 {
		t.Errorf("filed %+v from an unreadable report", issues)
	}
	var degraded bool
	for _, e := range wftest.Applied(r.world) {
		degraded = degraded || strings.Contains(argvString(e), "roastCodeExit") && strings.Contains(argvString(e), "degraded")
	}
	if !degraded {
		t.Errorf("roastCodeExit degraded not written; route %v", tr.Route())
	}
}

// A code roast that degraded because its review inputs could not be verified
// records roastCodeExit with the cause, not a bare degraded.
func TestRoastUnavailableReviewInputsRecordsCause(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	cause := "review-inputs cannot verify captured commit e22c0b7: EPERM: spawnSync git EPERM"
	tr := r.run(t, Options{Autonomous: true}, append([]wftest.Step{designDone(), codeDrained(),
		wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: Degraded, ReviewInputsUnavailable: cause})}, reportSteps()...)...)
	assertRouteOrderIn(t, tr.Route(), "", "ConvergedTest", "FinalSHAGate")
	var exits []string
	for _, e := range wftest.Applied(r.world) {
		if a := argvString(e); strings.Contains(a, "roastCodeExit") {
			exits = append(exits, a)
		}
	}
	if len(exits) != 1 || !strings.Contains(exits[0], "roastCodeExit unavailable ("+cause+")") {
		t.Errorf("roastCodeExit writes %q, want one unavailable (%s); route %v", exits, cause, tr.Route())
	}
}

// assertRouteOrderIn requires the states, each qualified with prefix, to appear
// in the route in order.
func assertRouteOrderIn(t *testing.T, route []string, prefix string, states ...string) {
	t.Helper()
	q := make([]string, len(states))
	for i, s := range states {
		q[i] = prefix + s
	}
	assertRouteOrder(t, route, q...)
}

// Every run.md field the definition writes is one run-state.md §Field table
// defines (I6): a field of another name is invisible to every real reader.
func TestRunMDWritesUseFieldTableNames(t *testing.T) {
	t.Parallel()
	// sweepFix is an existing run-state.md Field-table row owned by report repair.
	// root is the finish root gate's decision (findings-contract plan VI).
	// predecessor is a successor run's line (escalation-and-recovery C1).
	// finishSuite is why Finish's suite did not verify the tip (fix-loop-depth §8).
	// scopeGrade is the disposition note written on a scope redirect or hold.
	table := []string{"phase", "epic", "roastCodeExit", "roastCodeCapped", "baseAbsorbed", "sweepFix", "root", "predecessor", "finishSuite", "coordinator", "handoff", "productDone", "scopeGrade", "amendUnfiled"}
	found := map[string]bool{}
	walkDefs(topView(t), func(dv wf.DefView) {
		for _, s := range dv.States {
			for _, e := range s.Edges {
				for _, ef := range e.Effects {
					_, rest, ok := strings.Cut(ef, "key=run-field/{slug}/")
					if !ok {
						continue
					}
					field, _, _ := strings.Cut(rest, "/")
					found[field] = true
					if !slices.Contains(table, field) {
						t.Errorf("%s -> %s writes run.md field %q, which the Field table does not define", s.Name, e.To, field)
					}
				}
			}
		}
	})
	if !found["roastCodeCapped"] {
		t.Error("no edge writes roastCodeCapped: the walk is not reaching the cap edge")
	}
	if !found["scopeGrade"] {
		t.Error("no edge records scopeGrade for the report and hand-back")
	}
}

// quietTB drops the reports of a wftest script mismatch.
type quietTB struct{ testing.TB }

func (quietTB) Errorf(string, ...any) {}

// runToFirstInstruction drives the run until it needs something the test has
// not scripted (or ends) and returns the states visited. The unmatchable
// Settle step is the stop: its mismatch report is dropped.
func runToFirstInstruction(t *testing.T, r *topRun) []string {
	t.Helper()
	sim := wftest.New(fakedDefinition(), wftest.WithOptions(Options{}), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(quietTB{t}))
	return sim.Run(wftest.Settle(true)).Route()
}

// demoLineRead is the observation readRunField declares, with the demo slug
// bound.
func demoLineRead(field string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", runFieldReadScript, "run-field-read", rec(RunMDPath), field))
}

// demoStalledRead is the observation readCodeStalled declares.
func demoStalledRead() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", codeStalledReadScript, "code-stalled-read", rec(RunMDPath)))
}

// ResumeDiscovery reads the phase, the epic and codeBuckets.stalled from the
// line format of the run.md a successor carries, enters at the successor entry
// they select, and binds what the skipped states would have bound.
func TestResumeDiscoveryReadsLineFormat(t *testing.T) {
	t.Parallel()
	ours := []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}}
	stalledRead, roastRead := "", ""
	setup := func(r *topRun, wts []git.Worktree, phase, epic string, phaseExit int) {
		wftest.Set(r.world, git.WorktreeList("/repo"), wts)
		wftest.Set(r.world, demoLineRead("phase"), shell.Result{Stdout: phase, Exit: phaseExit})
		wftest.Set(r.world, demoLineRead("epic"), shell.Result{Stdout: epic})
		wftest.Set(r.world, demoStalledRead(), shell.Result{Stdout: stalledRead})
		wftest.Set(r.world, demoLineRead("roastCodeExit"), shell.Result{Stdout: roastRead})
	}
	next := func(r *topRun) string {
		route := runToFirstInstruction(t, r)
		i := slices.Index(route, "ResumeDiscovery")
		if i < 0 || i+1 >= len(route) {
			t.Fatalf("route %v has no state after ResumeDiscovery", route)
		}
		return route[i+1]
	}
	// Code with work left (stalled: true, or no bucket yet): Code over the
	// epic, whatever phase the predecessor reached.
	for _, stalled := range []string{"true\n", ""} {
		stalledRead = stalled
		for _, ph := range Phases {
			want := "Code"
			if !phaseNeedsEpic(ph) {
				want = "Design"
			}
			r := newTopRun(t)
			setup(r, ours, string(ph)+"\n", "E1\n", 0)
			if got := next(r); got != want {
				t.Errorf("phase %s, stalled %q: enters at %s, want %s", ph, stalled, got, want)
			}
		}
	}
	// Code drained (stalled: false): the report and the finish once the run
	// reached its report; before that the fix loop may have filed more, so Code.
	stalledRead = "false\n"
	drained := map[Phase]string{
		PhaseDesign: "Design", PhaseRoastDesign: "Design", PhaseCode: "Code", PhaseRoastCode: "Code",
		// A drained predecessor past Code enters at Code too: its final review
		// is this run's own (no report entry).
		PhaseFixLoop: "Code", PhaseReport: "Code", PhaseFinish: "Code", PhaseDone: "Code",
	}
	for _, ph := range Phases {
		r := newTopRun(t)
		setup(r, ours, string(ph)+"\n", "E1\n", 0)
		if got := next(r); got != drained[ph] {
			t.Errorf("phase %s, Code drained: enters at %s, want %s", ph, got, drained[ph])
		}
	}
	// Whatever the code roast's exit, a drained Code enters at Code: an
	// unresolved roast runs again, and a resolved one still gets this run's
	// own final review (no report entry).
	for exit, want := range map[string]string{"degraded\n": "Code", "degraded (report result unavailable)\n": "Code",
		"unavailable (assemble-args exit 2)\n": "Code", "collection-gap\n": "Code", "redesign-unfiled\n": "Code",
		"converged\n": "Code", "operator-skipped (budget)\n": "Code", "no-in-scope\n": "Code"} {
		roastRead = exit
		r := newTopRun(t)
		setup(r, ours, "done\n", "E1\n", 0)
		if got := next(r); got != want {
			t.Errorf("phase done, Code drained, roastCodeExit %q: enters at %s, want %s", exit, got, want)
		}
	}
	stalledRead, roastRead = "", ""
	// An empty epic read means phase 1 never got that far: a phase past the
	// design stops instead of resuming over it.
	for _, ph := range Phases {
		r := newTopRun(t)
		setup(r, ours, string(ph)+"\n", "", 0)
		want := "StopAsk"
		if ph == PhaseDesign || ph == PhaseRoastDesign {
			want = "Design"
		}
		if got := next(r); got != want {
			t.Errorf("phase %s with no epic resumes at %s, want %s", ph, got, want)
		}
	}
	for name, c := range map[string]struct {
		wts        []git.Worktree
		phase      string
		exit       int
		wantNext   string
		wantReason string
	}{
		"skipped suffix": {ours, "roast-design (skipped)\n", 0, "Design", ""},
		// Another slug's run is not ours: it neither blocks a fresh run nor is resumed.
		"another slug":       {[]git.Worktree{{Path: "/repo/.worktrees/super-auto/other", Branch: "super-auto/other"}}, "code\n", 0, "Flags", ""},
		"two runs":           {append(slices.Clone(ours), git.Worktree{Path: "/x", Branch: "super-auto/other"}), "code\n", 0, "Code", ""},
		"capped-blocking":    {ours, "capped-blocking\n", 0, "StopAsk", ""},
		"unknown token":      {ours, "bogus\n", 0, "StopAsk", ""},
		"empty phase":        {ours, "", 0, "StopAsk", ""},
		"read failed":        {ours, "", 2, "StopHard", ""},
		"no run: fresh flow": {nil, "", 2, "Flags", ""},
	} {
		r := newTopRun(t)
		setup(r, c.wts, c.phase, "E1", c.exit)
		if got := next(r); got != c.wantNext {
			t.Errorf("%s: next state %s, want %s", name, got, c.wantNext)
		}
	}
}

// A resume that skips Workspace and Design still binds {workdir} and the epic
// id: the Code Sub it enters gets the recorded epic and worktree, and its agent
// is told to work in the worktree rather than the workspace root.
func TestResumeBindsWorkdirAndEpic(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Set(r.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
	wftest.Set(r.world, demoLineRead("phase"), shell.Result{Stdout: "code\n"})
	wftest.Set(r.world, demoLineRead("epic"), shell.Result{Stdout: "E1\n"})
	wftest.Set(r.world, demoStalledRead(), shell.Result{})
	sim := wftest.New(fakedDefinition(), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(quietTB{t}))
	tr := sim.Run(wftest.Settle(true))
	var spawned, issued string
	for _, j := range tr.Journal() {
		switch j.Kind.String() {
		case "child_spawned":
			var decoded json.RawMessage
			if err := tr.DecodeValue(j.Data, &decoded); err != nil {
				t.Fatal(err)
			}
			spawned += string(decoded)
		case "instruction_issued":
			issued += string(j.Data)
		}
	}
	if !strings.Contains(spawned, `"epic":"E1"`) || !strings.Contains(spawned, `"worktree":"`+topWT+`"`) {
		t.Errorf("the Code Sub was spawned with %s, want the recorded epic E1 and worktree %s", spawned, topWT)
	}
	if !strings.Contains(issued, "Work in "+absoluteTestPath(t, topWT)+".") {
		t.Errorf("the code agent was not told to work in %s: %.200s", topWT, issued)
	}
}

// fixRoundEffects runs one not-converged round through the fix loop and returns
// the bd effects it applied, in order.
func fixRoundEffects(t *testing.T, r *topRun) []wf.ExternalEffect {
	t.Helper()
	r.verdictClean(topReport2)
	steps := append([]wftest.Step{
		designDone(), codeDrained(),
		roastRound(NotConverged, 1, topReport1),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()),
		r.scopeStep(),
		wftest.SubmitAt("fakeCodeRun", drainedCodeResult()),
		roastRound(Converged, 0, topReport2),
	}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	var out []wf.ExternalEffect
	for _, e := range wftest.Applied(r.world) {
		if e.Adapter == "bd" {
			out = append(out, e)
		}
	}
	return out
}

func TestParsePunchList(t *testing.T) {
	t.Parallel()
	want := []string{"[Nit] docs/proposals/go-api/superauto/finish.go:146", "[Should-fix] b.go:7"}
	got, err := parsePunchList(`["[Nit] docs/proposals/go-api/superauto/finish.go:146","[Should-fix] b.go:7"]` + "\n")
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("parsePunchList(JSON) = %q, %v, want %q", got, err, want)
	}
	if got, err := parsePunchList("[]\n"); err != nil || len(got) != 0 {
		t.Errorf("an empty punch list = %q, %v", got, err)
	}
	// A key that is not one is refused, the file whole: never skipped or split.
	for _, bad := range []string{`["[Nit] a.go:1","not a key"]`, `["[Nit] a.go:1\n[Blocking] forged.go:9"]`, `["[Nit] a.go:1",3]`} {
		if got, err := parsePunchList(bad); err == nil {
			t.Errorf("parsePunchList(%s) = %q, want refused", bad, got)
		}
	}
	// A file written before the JSON form: the lines that are keys.
	got, err = parsePunchList("[Nit] docs/proposals/go-api/superauto/finish.go:146\n\n[Should-fix] b.go:7\nnot a key\n{}\n")
	if err != nil || !slices.Equal(got, want) {
		t.Errorf("parsePunchList(legacy) = %q, %v, want %q", got, err, want)
	}
}

// Every in-scope line files one bead; each dependency edge names the sweep and
// the fix by id, matched on the exact title (a.go:1 is a prefix of a.go:10).
func TestFixLoopFilesBeadsAndDepsWithIds(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1"), roastFinding("Should-fix", "a.go:10")}, ScopeFilterResult{}, "",
		bd.Issue{ID: "F2", Title: "fix-code-1: [Should-fix] a.go:10"}, bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	var creates []string
	deps := map[string]string{}
	for _, e := range fixRoundEffects(t, r) {
		switch e.Op {
		case "create":
			b, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(b, &is)
			creates = append(creates, is.Title)
		case "dep_add":
			if e.Args["dependent"] != "S1" {
				t.Errorf("dep_add dependent %v, want the sweep id S1", e.Args["dependent"])
			}
			deps[fmt.Sprint(e.Args["blocker"])] = fmt.Sprint(e.Args["reason"])
		}
	}
	if want := []string{"fix-code-1: [Blocking] a.go:1", "fix-code-1: [Should-fix] a.go:10"}; !slices.Equal(creates, want) {
		t.Errorf("created %q, want %q", creates, want)
	}
	want := map[string]string{"F1": "blocked-by F1: consumes a.go:1", "F2": "blocked-by F2: consumes a.go:10"}
	if len(deps) != 2 || deps["F1"] != want["F1"] || deps["F2"] != want["F2"] {
		t.Errorf("dep_add blockers/reasons %v, want %v", deps, want)
	}
}

// A key the punch list also holds was routed deferred: it is not filed.
func TestInScopeKeyAlreadyDeferredIsNotFiled(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1"), roastFinding("Should-fix", "b.go:2")}, ScopeFilterResult{}, "[Should-fix] b.go:2\n",
		bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	for _, e := range fixRoundEffects(t, r) {
		if e.Op == "create" {
			b, _ := json.Marshal(e.Args["issue"])
			if strings.Contains(string(b), "b.go:2") {
				t.Errorf("deferred key filed as a bead: %s", b)
			}
		}
		if e.Op == "dep_add" && e.Args["blocker"] != "F1" {
			t.Errorf("dep_add blocker %v, want only F1", e.Args["blocker"])
		}
	}
}

// With no sweep bead the fix beads are still filed, and no dependency is added.
func TestNoSweepBeadFilesNoDeps(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "",
		bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
	wftest.Set(r.world, bd.ListByLabel("sp:E1"), []bd.Issue{{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"}})
	var created int
	for _, e := range fixRoundEffects(t, r) {
		switch e.Op {
		case "create":
			created++
		case "dep_add":
			t.Errorf("dep_add %v with no sweep bead, want none", e.Args)
		}
	}
	if created != 1 {
		t.Errorf("created %d beads, want 1", created)
	}
}

// The punch-list file is written by its state's own script: the file holds the
// stdout, and the script's exit survives.
func TestPunchListWrittenByAState(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("bash"); err != nil {
		t.Skip("bash is not installed")
	}
	dir := t.TempDir()
	stub := filepath.Join(dir, "scope-dispositions")
	body := "#!/usr/bin/env bash\necho \"[Nit] x.go:1\"\necho \"args: $*\"\nexit ${STUB_EXIT:-0}\n"
	if err := os.WriteFile(stub, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	// run executes a state's literal argv with the placeholders it binds.
	run := func(argv []string, exit string) (int, string) {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "STUB_EXIT="+exit)
		out, err := cmd.Output()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code = ee.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	sub := func(argv []string, kv ...string) []string {
		out := make([]string, len(argv))
		for i, a := range argv {
			out[i] = strings.NewReplacer(kv...).Replace(a)
		}
		return out
	}
	punchFile := filepath.Join(dir, "punch.txt")
	for _, exit := range []string{"0", "3"} {
		argv := sub(topPunchScript.Argv, "{assets}/super-auto/scripts/scope-dispositions", stub, inRecords(RunMDPath), "run.md", inRecords(PunchListPath), punchFile)
		code, _ := run(argv, exit)
		if want, _ := strconv.Atoi(exit); code != want {
			t.Errorf("punch script exit %d, want the script's %d", code, want)
		}
		got, err := os.ReadFile(punchFile)
		if err != nil || string(got) != "[Nit] x.go:1\nargs: --project run.md --roast-keys\n" {
			t.Errorf("punch file %q (%v), want the projection's stdout", got, err)
		}
	}
}

// A run that skips the code roast never bound {mode} or {round}; the report's
// roast pointer is computed by ReportInputs instead of refused.
func TestSkipCodeRoastReachesReport(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	steps := append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)

	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrderIn(t, tr.Route(), "", "Code", "ReportCollect", "CodeLanded", "ReportSweep", "ReportInputs", "ReportHead", "ReportRender", "Report", "Finish", "Done")
	for _, rec := range records(tr, wf.JournalInstructionIssued) {
		if strings.Contains(rec.State, "super-roast") {
			t.Errorf("a skipped code roast issued %s", rec.State)
		}
	}
	if report := appliedReport(t, r.world); strings.Contains(report, "latest code roast report") {
		t.Errorf("a run with no code roast points at a roast report:\n%s", report)
	}
}

// drainedCodeResult is a drained launch that ran its final review: the result
// carries the epic and invocation id the review's path (FinalReviewPath) binds.
func drainedCodeResult() CodeResult {
	review := cleanReview()
	return CodeResult{Outcome: CodeDrainedOutcome, ReviewVerdict: "ready", ReviewResult: &review, EpicID: "demo-1", InvocationID: "code",
		Landings:  []TaskLanding{{ID: "fixture-fix", Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)}},
		ReviewArg: "/records/" + strings.NewReplacer("{epic}", "demo-1", "{invocationId}", "code").Replace(PlanWorkspacePath+"/final-review-{invocationId}.md")}
}

func realReportStatus(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs("../../skills/super-auto/scripts/report-status")
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// The collect argv the definition emits, run by the real report-status script,
// settles the invocation complete: ReviewArg is the stamp observation's
// absolute path (not a records-relative one), so the script's reviewPath check
// matches the persisted invocation.
func TestCollectArgvCompletesAgainstRealScript(t *testing.T) {
	t.Parallel()
	isolate(t)
	const fakeRecords = "/records" // the run's {records} in the scripted world
	r := newTopRun(t)
	tr := regressionRun(t, r, twoFindings(),
		append([]wftest.Step{wftest.SubmitAt("fakeCodeRun", drainedCodeResult())}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, want Done; route %v", tr.Terminal(), tr.Route())
	}
	var collect []string
	var collectStdin string // the review's verdict line rides stdin (--verdict -)
	for _, e := range wftest.Applied(r.world) {
		raw, _ := json.Marshal(e.Args["argv"])
		var argv []string
		_ = json.Unmarshal(raw, &argv)
		if slices.Contains(argv, "--collect") && slices.Contains(argv, "--invocation") && slices.Contains(argv, "--review") {
			collect = argv
			collectStdin, _ = e.Args["stdin"].(string)
		}
	}
	if collect == nil {
		t.Fatal("no code collect was emitted")
	}
	flag := func(name string) string { return collect[slices.Index(collect, name)+1] }
	// The review argument must be what the real stamp script prints for this
	// invocation's final-review path: absolute, never records-relative.
	stampPath := strings.NewReplacer("{records}", fakeRecords, "{epic}", "demo-1", "{invocationId}", flag("--invocation")).Replace("{records}/" + FinalReviewPath)
	stamp, err := exec.Command("bash", "-c", codeReviewStampScript, "review-stamp", stampPath).Output()
	if err != nil {
		t.Fatal(err)
	}
	if got := flag("--review"); got != stampedReviewPath(string(stamp)) || !filepath.IsAbs(got) {
		t.Fatalf("collect --review %q, want the stamp's absolute path %q", got, stampedReviewPath(string(stamp)))
	}
	// Run the argv against a real records directory and the repo's real script
	// in place of the scripted ones.
	records := t.TempDir()
	collect[1] = realReportStatus(t)
	for i, a := range collect {
		collect[i] = strings.ReplaceAll(a, fakeRecords, records)
	}
	if err := os.MkdirAll(flag("--workspace"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(records, "run.md"), []byte("phase: report\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	review := "## Verdict\nready\n## Must fix before landing\n- none\n## Untested scope\n- none\n## Deferred OK\n- none\n"
	if err := os.WriteFile(flag("--review"), []byte(review), 0o644); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(collect[0], collect[1:]...)
	cmd.Stdin = strings.NewReader(collectStdin)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("real collect on %v: %v: %s", collect, err, out)
	}
	run, err := os.ReadFile(filepath.Join(records, "run.md"))
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(run), `"complete":true`) || strings.Contains(string(run), "does not match") {
		t.Fatalf("collection not complete:\n%s", run)
	}
}

// runMDWrites lists, in order, the argv of every run.md field write the run
// applied, up to and including the first write of phase.
func runMDWrites(t *testing.T, w *wftest.World, phase Phase) [][]string {
	t.Helper()
	var out [][]string
	for _, e := range wftest.Applied(w) {
		raw, err := json.Marshal(e.Args["argv"])
		if err != nil || e.Adapter != "shell" {
			continue
		}
		var argv []string
		_ = json.Unmarshal(raw, &argv)
		if len(argv) != 7 || (argv[2] != runFieldScript && argv[2] != runPhaseScript) {
			continue
		}
		out = append(out, argv)
		if argv[4] == "phase" && argv[5] == string(phase) {
			return out
		}
	}
	t.Fatalf("the run never wrote phase: %s", phase)
	return nil
}

// TestResumeAtCodeOnRealRunMD resumes at code on a run.md written by the
// definition's own writers only: the create script, then every field write a
// fresh run applied up to phase: code, run for real. ResumeDiscovery gets what
// the real read script prints. Nothing is injected: the epic line is there
// because a state wrote it, and without that write the resume stops.
func TestResumeAtCodeOnRealRunMD(t *testing.T) {
	t.Parallel()
	needBash(t)
	fresh := newTopRun(t)
	wftest.New(fakedDefinition(), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(fresh.skills), wftest.WithParams(fresh.params),
		wftest.WithWorld(fresh.world), wftest.WithTB(quietTB{t})).Run(designDone())
	writes := runMDWrites(t, fresh.world, PhaseCode)

	resumeOn := func(skip string) *wftest.Trace {
		dir := t.TempDir()
		path := filepath.Join(dir, rec(RunMDPath))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		createRunMD(t, dir, path, ctxScript(t, dir), "demo goal")
		for _, a := range writes {
			if a[4] == skip {
				continue
			}
			a = inDir(dir, a)
			cmd := exec.Command(a[0], a[1:]...)
			cmd.Dir = dir
			if out, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%s write: %v\n%s", a[4], err, out)
			}
		}
		read := func(field string) shell.Result {
			out, err := exec.Command("bash", "-c", runFieldReadScript, "run-field-read", path, field).Output()
			if err != nil {
				t.Fatalf("read %s: %v", field, err)
			}
			return shell.Result{Stdout: string(out)}
		}
		r := newTopRun(t)
		wftest.Set(r.world, git.WorktreeList("/repo"), []git.Worktree{{Path: "/repo/" + topWT, Branch: "super-auto/demo"}})
		wftest.Set(r.world, demoLineRead("phase"), read("phase"))
		wftest.Set(r.world, demoLineRead("epic"), read("epic"))
		stalled, err := exec.Command("bash", "-c", codeStalledReadScript, "code-stalled-read", path).Output()
		if err != nil {
			t.Fatalf("read codeBuckets.stalled: %v", err)
		}
		wftest.Set(r.world, demoStalledRead(), shell.Result{Stdout: string(stalled)})
		return wftest.New(fakedDefinition(), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(quietTB{t})).Run(wftest.Settle(true))
	}
	spawned := func(tr *wftest.Trace) string {
		var s string
		for _, j := range tr.Journal() {
			if j.Kind == wf.JournalChildSpawned {
				s += string(j.Data)
			}
		}
		return s
	}

	tr := resumeOn("")
	if !slices.Contains(tr.Route(), "Code") || !strings.Contains(spawned(tr), `"epic":"E1"`) {
		t.Errorf("resume at code: route %v, spawned %s; want the Code Sub with the epic E1 the design reported", tr.Route(), spawned(tr))
	}
	tr = resumeOn("epic")
	if i := slices.Index(tr.Route(), "ResumeDiscovery"); i < 0 || i+1 >= len(tr.Route()) || tr.Route()[i+1] != "StopAsk" {
		t.Errorf("resume at code with no epic line: route %v, want a stop after ResumeDiscovery", tr.Route())
	}
	if strings.Contains(spawned(tr), `"epic":""`) || slices.Contains(tr.Route(), "Code") {
		t.Errorf("resume with no epic launched code: %v", tr.Route())
	}
}

// roastInputsSpawned lists the RoastInput of every code-roast launch, in order.
func roastInputsSpawned(t *testing.T, tr *wftest.Trace) []RoastInput {
	t.Helper()
	var ins []RoastInput
	for _, j := range tr.Journal() {
		if j.Kind != wf.JournalChildSpawned || j.State != "RoastCode" {
			continue
		}
		var spawn struct {
			Input RoastInput `json:"input"`
		}
		if err := tr.DecodeValue(j.Data, &spawn); err != nil {
			t.Fatalf("RoastCode spawn record %s: %v", j.Data, err)
		}
		ins = append(ins, spawn.Input)
	}
	return ins
}

// The second code roast starts from the first roast's carried findings unless a
// redesign applied in between: an applied redesign rewrote the specs they were
// confirmed against (roastDesignRound rises), an aborted one changed nothing.
// A guard on the wrong counter (a constant, redesignCyclesCode) fails one case.
func TestRedesignResetsCarriedRoastFindings(t *testing.T) {
	t.Parallel()
	beforeRedesign, amended := strings.Repeat("c", 40), strings.Repeat("d", 40)
	finding := roastFinding("Blocking", "a.go:1")
	redesignStep := wftest.SubmitAt("StepBackAgent", StepBackResult{
		Decision: "redesign", Triggers: []string{"recurrence"}, Summary: "s", Pattern: "p", Clusters: []StepBackCluster{},
		Redesign: &StepBackRedesign{Changes: "c", To: "t", Dissolves: []RoundItemID{}, Remains: []RoundItemID{}, Scope: "inside", Recommendation: "x"}})
	firstRound := wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: topReport1},
		Disposition: FindingDisposition{Confirmed: []ReportFinding{finding}}})
	for _, c := range []struct {
		name     string
		redesign wftest.Step
		kept     int
	}{
		{"applied", wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Applied, Base: beforeRedesign, Head: amended, AmendRounds: 1}), 0},
		{"no-op", wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Applied}), 1},
		{"aborted", wftest.SubmitAt("fakeRedesignRun", RedesignResult{Outcome: Aborted}), 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newTopRun(t)
			r.verdictClean(topReport2)
			r.fixRound([]ReportFinding{finding}, ScopeFilterResult{}, "", bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1"})
			steps := []wftest.Step{designDone(), codeDrained(), firstRound, redesignStep, c.redesign}
			if c.name == "aborted" {
				steps = append(steps, r.scopeStep())
			}
			steps = append(steps, wftest.SubmitAt("fakeCodeRun", drainedCodeResult()), roastRound(Converged, 0, topReport2))
			tr := r.run(t, Options{Autonomous: true}, steps...)
			ins := roastInputsSpawned(t, tr)
			if len(ins) != 2 {
				t.Fatalf("%d code roasts launched, want 2; route %v", len(ins), tr.Route())
			}
			if c.name == "applied" && (ins[1].Cycle == nil || ins[1].Cycle.Base != beforeRedesign || !slices.Contains(ins[1].Cycle.Fixes, amended)) {
				t.Fatalf("next roast cycle %+v lost the amendment range %s..%s", ins[1].Cycle, beforeRedesign, amended)
			}
			if got := len(ins[1].Disposition.Confirmed); got != c.kept {
				t.Errorf("second roast carries %d confirmed findings, want %d: %+v", got, c.kept, ins[1].Disposition)
			}
		})
	}
}

func TestResumeDiscoveryCountsOnlyOwnSlug(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name     string
		branches []string
		want     bool
	}{
		{"no runs", []string{"main"}, false},
		{"another slug's run only", []string{"main", "super-auto/e2e-r3-blockers"}, false},
		{"own run beside another", []string{"main", "super-auto/e2e-r3-blockers", "super-auto/mine"}, true},
		{"own run alone", []string{"super-auto/mine"}, true},
		{"prefix of own slug", []string{"super-auto/mine-2"}, false},
	}
	for _, tc := range cases {
		if got := ownRunListed(tc.branches, "mine"); got != tc.want {
			t.Errorf("%s: ownRunListed(%v) = %v, want %v", tc.name, tc.branches, got, tc.want)
		}
	}
}

// A tracker read that is unavailable (a held lock, a slow bd) backs off and
// reads again instead of stopping as "bd not usable" (converge A follow-up);
// every entry's PreflightTracker backs off three times, then stops saying what
// to check.
func TestPreflightTrackerUnavailableBacksOff(t *testing.T) {
	t.Parallel()
	seen := 0
	for _, d := range []*wf.Def{Definition(), SuperCode(), SuperRoast()} {
		walkDefs(wf.Inspect(d), func(v wf.DefView) {
			for _, st := range v.States {
				if st.Name != "PreflightTracker" {
					continue
				}
				seen++
				if st.Retry == nil || len(st.Retry.Backoff["unavailable"]) != 3 || !strings.Contains(st.Retry.ByClass["unavailable"], "check that bd answers") {
					t.Errorf("%s/PreflightTracker retry %+v: want a three-step unavailable backoff, then a stop that says what to check", v.Name, st.Retry)
				}
			}
		})
	}
	if seen < 3 {
		t.Fatalf("found %d PreflightTracker states, want every entry's", seen)
	}
}
