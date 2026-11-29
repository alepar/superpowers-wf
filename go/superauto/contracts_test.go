package superauto

import (
	"encoding"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type stubCase struct {
	name     string
	def      *wf.Def
	terminal int // expected terminal states (one per outcome)
}

func stubCases() []stubCase {
	return []stubCase{
		{"super-design", Design().Def(), len(DesignOutcomes) + 1},
		{"super-code", Code().Def(), len(CodeOutcomes)},
	}
}

// replacedStubs names the sub-definitions whose implementing task has landed.
var replacedStubs = map[string]bool{"super-code": true, "super-design": true}

func TestStubsCompileAndLint(t *testing.T) {
	t.Parallel()
	for _, c := range stubCases() {
		// A sub-definition replaced in place by its implementing task is no
		// longer a stub and drops the "stub-" name prefix.
		if !replacedStubs[c.name] {
			if want := "stub-" + c.name; c.def.Name() != want {
				t.Errorf("%s: def name %q, want %q", c.name, c.def.Name(), want)
			}
			if !strings.HasPrefix(c.def.Name(), "stub-") {
				t.Errorf("%s: name lacks the stub- prefix", c.name)
			}
		}
		if ps := c.def.Assets(fixtureAssets(t)).Lint(); len(ps) != 0 {
			t.Errorf("%s: lint problems: %v", c.name, ps)
		}
		n := 0
		for _, s := range wf.Inspect(c.def).States {
			if s.Kind == "terminal" {
				n++
			}
		}
		if n != c.terminal {
			t.Errorf("%s: %d terminal states, want %d", c.name, n, c.terminal)
		}
	}
}

func checkOutcomes[V comparable](t *testing.T, name string, slice []V, reg func(*wf.Def) wf.Enum[V]) {
	t.Helper()
	seen := map[V]bool{}
	for _, v := range slice {
		if seen[v] {
			t.Errorf("%s: duplicate value %v", name, v)
		}
		seen[v] = true
	}
	got := reg(wf.New("probe")).Values()
	if !slices.Equal(got, slice) {
		t.Errorf("%s: Enum values %v, want %v", name, got, slice)
	}
}

func TestOutcomeEnumsDeclaredOnce(t *testing.T) {
	t.Parallel()
	checkOutcomes(t, "roast", RoastVerdicts, roastOutcomes)
	checkOutcomes(t, "redesign", RedesignOutcomes, redesignOutcomes)
	checkOutcomes(t, "design", DesignOutcomes, designOutcomes)
	checkOutcomes(t, "code", CodeOutcomes, codeOutcomes)
	checkOutcomes(t, "finish", FinishOutcomes, finishOutcomes)
	// The spec'd string values are part of the contract.
	if got := []string{string(DesignReadyOutcome), string(DesignReviewOutcome), string(DesignCappedBlockingOutcome), string(DesignStoppedOutcome)}; !slices.Equal(got, []string{"ready", "design-review", "capped-blocking", "stopped"}) {
		t.Errorf("design outcome values %v", got)
	}
	if len(Phases) != 8 || Phases[0] != PhaseDesign || Phases[7] != PhaseDone {
		t.Errorf("Phases = %v", Phases)
	}
}

type pSub struct{}
type pEnd struct{}

// unmapped lints a throwaway parent whose Sub maps the exits mk returns and
// reports the sub-exit-unmapped problems.
func unmapped[I, R any](child wf.Child[I, R], mk func(s *wf.Sub[pSub, I, R], end wf.State) []wf.ExitCase[pSub]) []wf.Problem {
	d := wf.New("parent")
	end := wf.NewTerminal[pEnd](d, wf.Success)
	s := wf.NewSub[pSub](d, child, func(wf.Ctx) I { var z I; return z })
	s.Exits(mk(s, end)...)
	var out []wf.Problem
	for _, p := range d.Lint() {
		if p.Rule == wf.RuleSubExitUnmapped {
			out = append(out, p)
		}
	}
	return out
}

func TestParentCanMapEveryExit(t *testing.T) {
	t.Parallel()
	if ps := unmapped(Roast(), func(s *wf.Sub[pSub, RoastInput, RoastResult], end wf.State) []wf.ExitCase[pSub] {
		return []wf.ExitCase[pSub]{
			wf.OnExit[RoastConverged](s.To(end, "converged")),
			wf.OnExit[RoastNotConverged](s.To(end, "not converged")),
			wf.OnExit[RoastCapped](s.To(end, "capped")),
			wf.OnExit[RoastDegraded](s.To(end, "degraded")),
		}
	}); len(ps) != 0 {
		t.Errorf("roast: %v", ps)
	}
	if ps := unmapped(Redesign(), func(s *wf.Sub[pSub, RedesignInput, RedesignResult], end wf.State) []wf.ExitCase[pSub] {
		return []wf.ExitCase[pSub]{
			wf.OnExit[RedesignApplied](s.To(end, "applied")),
			wf.OnExit[RedesignAborted](s.To(end, "aborted")),
			wf.OnExit[RedesignThrash](s.To(end, "thrash")),
			wf.OnExit[RedesignUnfiled](s.To(end, "unfiled")),
		}
	}); len(ps) != 0 {
		t.Errorf("redesign: %v", ps)
	}
	if ps := unmapped(Design(), func(s *wf.Sub[pSub, DesignInput, DesignResult], end wf.State) []wf.ExitCase[pSub] {
		return []wf.ExitCase[pSub]{
			wf.OnExit[DesignReady](s.To(end, "ready")),
			wf.OnExit[DesignReview](s.To(end, "review")),
			wf.OnExit[DesignCappedBlocking](s.To(end, "capped")),
			wf.OnExit[DesignStopped](s.To(end, "stopped")), wf.OnExit[DesignBaselineStopped](s.To(end, "stopped")),
		}
	}); len(ps) != 0 {
		t.Errorf("design: %v", ps)
	}
	if ps := unmapped(Code(), func(s *wf.Sub[pSub, CodeInput, CodeResult], end wf.State) []wf.ExitCase[pSub] {
		return []wf.ExitCase[pSub]{
			wf.OnExit[CodeDrained](s.To(end, "drained")),
			wf.OnExit[CodeBudget](s.To(end, "budget")),
			wf.OnExit[CodeOutage](s.To(end, "outage")),
			wf.OnExit[CodeBlocked](s.To(end, "blocked")),
			wf.OnExit[CodeConflictUnresolved](s.To(end, "requirement conflict unresolved")),
			wf.OnExit[CodeStalled](s.To(end, "stalled")),
		}
	}); len(ps) != 0 {
		t.Errorf("code: %v", ps)
	}
	if ps := unmapped(Finish(), func(s *wf.Sub[pSub, FinishInput, FinishResult], end wf.State) []wf.ExitCase[pSub] {
		return []wf.ExitCase[pSub]{
			wf.OnExit[FinishMerged](s.To(end, "merged")),
			wf.OnExit[FinishPR](s.To(end, "pr")),
			wf.OnExit[FinishKept](s.To(end, "kept")),
			wf.OnExit[FinishHandedOff](s.To(end, "handed-off")),
			wf.OnExit[FinishDiscarded](s.To(end, "discarded")),
			wf.OnExit[FinishStalled](s.To(end, "stalled")),
		}
	}); len(ps) != 0 {
		t.Errorf("finish: %v", ps)
	}
}

// A parent that forgets an exit is flagged: the check above can fail.
func TestParentMissingExitIsFlagged(t *testing.T) {
	t.Parallel()
	ps := unmapped(Roast(), func(s *wf.Sub[pSub, RoastInput, RoastResult], end wf.State) []wf.ExitCase[pSub] {
		return []wf.ExitCase[pSub]{wf.OnExit[RoastConverged](s.To(end, "converged"))}
	})
	if len(ps) != 3 {
		t.Errorf("got %d sub-exit-unmapped problems, want 3: %v", len(ps), ps)
	}
}

// wireTypes is the checked list of every type that crosses the wire: agent
// outputs, Sub and Map inputs and results, and the types they contain. A new
// agent output type missing here fails TestEveryWireTypeRoundTripsWithTags.
var wireTypes = []reflect.Type{
	reflect.TypeOf(uncertainRecheck{}),
	reflect.TypeFor[ScopeGradeResult](), reflect.TypeFor[RoastScoutAnswer](), reflect.TypeFor[RoastScoutReviewAnswer](), reflect.TypeFor[roastScoutPick](),
	reflect.TypeFor[buildReadiness](), reflect.TypeFor[conflictBriefs](), reflect.TypeFor[conflictDecision](), reflect.TypeFor[conflictVerificationMark](),
	reflect.TypeOf(trackerBaseline{}),
	reflect.TypeFor[handoffPlan](), reflect.TypeFor[ledgerTriggers](), reflect.TypeFor[stepSelection](),
	reflect.TypeFor[amendCoverageProposal](), reflect.TypeFor[coverageDisposition](), reflect.TypeFor[amendWireCorrection](), reflect.TypeFor[scopeCorrectionGateOut](), reflect.TypeFor[scopeHeldNote](), reflect.TypeFor[scopeAmendmentHold](), reflect.TypeFor[amendUnfiledOut](), reflect.TypeFor[amendFileCorrection](), reflect.TypeFor[amendWireNarrowing](),
	reflect.TypeFor[gateOut](), reflect.TypeFor[gateRepairOut](), reflect.TypeFor[gateSpentOut](), reflect.TypeFor[stepSpentOut](), reflect.TypeFor[scopeSizeDefaultOut](), reflect.TypeFor[identityRepairOut](), reflect.TypeFor[cursorExclusion](), reflect.TypeFor[roundSuiteRedOut](), reflect.TypeFor[promoStopOut](), reflect.TypeFor[promoRoundOut](), reflect.TypeFor[fixPlan](), reflect.TypeFor[crossCheckOut](), reflect.TypeFor[fixDisputeVerdict](), reflect.TypeFor[conflictRoute](), reflect.TypeFor[fixImpasseOut](),
	reflect.TypeFor[RootGate](), reflect.TypeFor[rootPendingOut](), reflect.TypeFor[keptBriefFailed](), reflect.TypeFor[keptBriefParkOut](), reflect.TypeFor[keptBriefCloseOut](), reflect.TypeFor[codeKeptCheck](),
	reflect.TypeFor[LocalDesignInput](), reflect.TypeFor[LocalDesignResult](), reflect.TypeFor[localDesignSelection](),
	reflect.TypeFor[cursorCorrection](), reflect.TypeFor[scopeCheckpoint](), reflect.TypeFor[scopeLimits](), reflect.TypeFor[scopeProposal](), reflect.TypeFor[scopeDecision](), reflect.TypeFor[coverageScopeRequest](), reflect.TypeFor[coverageScopeSelection](), reflect.TypeFor[coverageScopeDisposition](),
	reflect.TypeFor[Options](), reflect.TypeFor[RunMD](), reflect.TypeFor[Spec](), reflect.TypeFor[EpicRecord](),
	reflect.TypeFor[BaseRecord](), reflect.TypeFor[topResumeRecord](), reflect.TypeFor[WorktreeRecord](), reflect.TypeFor[FindingsLedger](), reflect.TypeFor[Ledger](), reflect.TypeFor[LedgerEntry](), reflect.TypeFor[LedgerEvent](), reflect.TypeFor[ledgerCheckOut](), reflect.TypeFor[amendDeltaOut](), reflect.TypeFor[amendItemsOut](), reflect.TypeFor[int](), reflect.TypeFor[ledgerDecidedOut](), reflect.TypeFor[RoundMark](),
	reflect.TypeFor[RoastReport](), reflect.TypeFor[PunchList](), reflect.TypeFor[StepBackRecord](),
	reflect.TypeFor[ScopeFilter](), reflect.TypeFor[AmendRecord](), reflect.TypeFor[CodeLedger](),
	reflect.TypeFor[FinalReview](), reflect.TypeFor[FinalReviewSubmission](), reflect.TypeFor[ReadinessFacts](), reflect.TypeFor[ScopeRound](), reflect.TypeFor[FinalReport](), reflect.TypeFor[CleanupFacts](),
	reflect.TypeFor[RoastInput](), reflect.TypeFor[RoastResult](), reflect.TypeFor[RedesignInput](),
	reflect.TypeFor[RedesignResult](), reflect.TypeFor[DesignInput](), reflect.TypeFor[DesignResult](), reflect.TypeFor[EntryResult](),
	reflect.TypeFor[CodeInput](), reflect.TypeFor[CodeResult](), reflect.TypeFor[FinishInput](),
	reflect.TypeFor[FinishResult](), reflect.TypeFor[TaskItem](), reflect.TypeFor[TaskResult](),
	reflect.TypeFor[RoastLane](), reflect.TypeFor[RoastSeat](), reflect.TypeFor[RoastFinding](),
	reflect.TypeFor[RoastScoutResult](), reflect.TypeFor[RoastScoutFinding](), reflect.TypeFor[RoastRawFinding](), reflect.TypeFor[RoastFacts](), reflect.TypeFor[RoastReporterIn](), reflect.TypeFor[RoastTriageResult](),
	reflect.TypeFor[RoastPlan](), reflect.TypeFor[roastTouched](), reflect.TypeFor[RoastHandArgs](), reflect.TypeFor[RoastDeduped](),
	reflect.TypeFor[RoastDedupeGroups](), reflect.TypeFor[RoastDedupeGroup](), reflect.TypeFor[RoastLedgerCandidate](), reflect.TypeFor[RoastBlindFinding](),
	reflect.TypeFor[RoastAssembled](), reflect.TypeFor[RoastReadinessOut](),
	reflect.TypeFor[RoastProvenanceRequest](), reflect.TypeFor[RoastProvenanceResult](), reflect.TypeFor[RoundFinding](),
	reflect.TypeFor[FixVerificationInput](), reflect.TypeFor[FixVerificationResult](), reflect.TypeFor[amendVerificationPlan](),
	reflect.TypeFor[RoastSeatVote](), reflect.TypeFor[RoastSeatAnswer](), reflect.TypeFor[RoastPanelVerdict](), reflect.TypeFor[RoastCoverage](),
	reflect.TypeFor[RoastIdentityPair](), reflect.TypeFor[RoastIdentityVote](),
	reflect.TypeFor[RoastEnforced](), reflect.TypeFor[RoastReportResult](), reflect.TypeFor[ReportFinding](),
	reflect.TypeFor[AmendDraft](), reflect.TypeFor[WorkItem](), reflect.TypeFor[BeadPlan](), reflect.TypeFor[beadFiling](), reflect.TypeFor[beadWiring](), reflect.TypeFor[beadDep](), reflect.TypeFor[beadExtension](), reflect.TypeFor[amendRoastMark](), reflect.TypeFor[scopeSizeRepairOut](), reflect.TypeFor[sizeCorrection](), reflect.TypeFor[regressionItem](),
	reflect.TypeFor[ReadyFacts](), reflect.TypeFor[landOut](), reflect.TypeFor[VerifyOutcome](), reflect.TypeFor[persisted](),
	reflect.TypeFor[topFixBeads](), reflect.TypeFor[topPunchItem](), reflect.TypeFor[topDrift](), reflect.TypeFor[absorbOutcome](), reflect.TypeFor[topReportInputs](),
	reflect.TypeFor[sizeLimitsOutput](), reflect.TypeFor[TaskSize](), reflect.TypeFor[sizeCorrection](),
	reflect.TypeFor[designPlan](), reflect.TypeFor[brainstormOut](), reflect.TypeFor[baselineSourceInput](), reflect.TypeFor[keyAbsOut](),
	reflect.TypeFor[promoOut](), reflect.TypeFor[descendOut](), reflect.TypeFor[CoverageCanonResult](), reflect.TypeFor[CoverageRequirement](), reflect.TypeFor[CoverageReviewResult](), reflect.TypeFor[CoverageMapping](), reflect.TypeFor[CoverageUnionResult](), reflect.TypeFor[CoverageFinding](),
	reflect.TypeFor[coverageApplied](), reflect.TypeFor[coverageBriefOut](), reflect.TypeFor[graphBriefOut](), reflect.TypeFor[graphProposal](), reflect.TypeFor[fixOut](),
	reflect.TypeFor[StepBackResult](), reflect.TypeFor[StepBackCluster](), reflect.TypeFor[StepBackRedesign](), reflect.TypeFor[ScopeFilterResult](), reflect.TypeFor[ScopeFilterEntry](),
	reflect.TypeFor[stepBackOut](), reflect.TypeFor[applyOut](), reflect.TypeFor[roundOut](),
	reflect.TypeFor[offerOut](), reflect.TypeFor[reportsOut](), reflect.TypeFor[sweepWireOut](),
	reflect.TypeFor[codeLaunchOut](), reflect.TypeFor[codeSweepOut](), reflect.TypeFor[codeReviewOut](),
	reflect.TypeFor[codeReviewSource](), reflect.TypeFor[codeAcceptance](),
	reflect.TypeFor[sweepPreparation](), reflect.TypeFor[sweepSuiteRead](), reflect.TypeFor[sweepRepairRecord](),
	reflect.TypeFor[codePaths](), reflect.TypeFor[codeSnapshot](), reflect.TypeFor[codeRoundOut](), reflect.TypeFor[codeRepairOut](), reflect.TypeFor[codeParkPlan](), reflect.TypeFor[codePlan](), reflect.TypeFor[codeImplOut](),
	reflect.TypeFor[codeReviewVerdict](), reflect.TypeFor[codeFixOut](), reflect.TypeFor[codeRebaseOut](), reflect.TypeFor[codeTriageOut](),
	reflect.TypeFor[codeBlockerOut](), reflect.TypeFor[codeBlockerEdgeOut](), reflect.TypeFor[codeBriefOut](), reflect.TypeFor[codePrepared](), reflect.TypeFor[codeRootState](), reflect.TypeFor[codeRound](),
	reflect.TypeFor[codeCloseKind](), reflect.TypeFor[codeRoundSelection](), reflect.TypeFor[codeRoastScope](), reflect.TypeFor[codeFixLandingBatch](), reflect.TypeFor[codeAfterFixOut](),
	reflect.TypeFor[topKeysFile](), reflect.TypeFor[topKeysOut](), reflect.TypeFor[topScopeOut](), reflect.TypeFor[topStepOut](),
	reflect.TypeFor[topConflictOut](), reflect.TypeFor[topSweepFixOut](), reflect.TypeFor[topReportHead](), reflect.TypeFor[topReportOut](),
	reflect.TypeFor[sweepFixSubmission](),
	reflect.TypeFor[topCapability](), reflect.TypeFor[topSkill](), reflect.TypeFor[topResume](),
	reflect.TypeFor[topVerdict](), reflect.TypeFor[topCap](), reflect.TypeFor[topRedesign](),
	reflect.TypeFor[promoStatus](), reflect.TypeFor[descendStatus](), reflect.TypeFor[splitAnswer](),
	reflect.TypeFor[stepBranchKind](), reflect.TypeFor[roastExitKind](), reflect.TypeFor[cappedAnswer](),
	reflect.TypeFor[roastRoundOut](), reflect.TypeFor[scopeFreezeOut](),
	reflect.TypeFor[ScopeGradeInput](), reflect.TypeFor[scopeGateInput](), reflect.TypeFor[scopeGateOutput](),
	reflect.TypeFor[scopeGateCandidate](), reflect.TypeFor[scopeGateRecord](), reflect.TypeFor[scopeGradeUnitInput](),
	reflect.TypeFor[scopeGradeUnitOut](), reflect.TypeFor[scopeGradeUnitContextOut](), reflect.TypeFor[scopeGradeAllocation](),
	reflect.TypeFor[scopeGradeBoundPacket](), reflect.TypeFor[json.RawMessage](),
	reflect.TypeFor[designGraphCapture](), reflect.TypeFor[designGraphPlan](), reflect.TypeFor[designGraphRedirect](),
	reflect.TypeFor[designFixGradeCapture](), reflect.TypeFor[localFixScopeRedirect](), reflect.TypeFor[fixScopeRevision](),
	reflect.TypeFor[frozenAmendCandidateOut](), reflect.TypeFor[frozenAmendDecision](), reflect.TypeFor[scopedReviewSource](),
	reflect.TypeFor[topScopeDecision](), reflect.TypeFor[regressionScopeRevision](), reflect.TypeFor[sweepScopeRevision](),
	reflect.TypeFor[scopeReplacementReview](), reflect.TypeFor[scopeReplacementBatch](),
	reflect.TypeFor[RoastVerdict](), reflect.TypeFor[FinishOutcome](), reflect.TypeFor[bool](), reflect.TypeFor[string](),
}

// untagged returns the exported fields of t, and of the superauto struct types
// it contains, that carry no json tag name.
func untagged(t reflect.Type, seen map[reflect.Type]bool) []string {
	for t.Kind() == reflect.Slice || t.Kind() == reflect.Pointer || t.Kind() == reflect.Array {
		t = t.Elem()
	}
	if t.Kind() != reflect.Struct || t.PkgPath() != reflect.TypeFor[Options]().PkgPath() || seen[t] {
		return nil
	}
	seen[t] = true
	var out []string
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if !f.IsExported() {
			continue
		}
		if name, _, _ := strings.Cut(f.Tag.Get("json"), ","); name == "" && !f.Anonymous {
			out = append(out, t.Name()+"."+f.Name)
		}
		out = append(out, untagged(f.Type, seen)...)
	}
	return out
}

// fill sets every field of v to a distinct non-zero value.
func fill(v reflect.Value, n *int) {
	*n++
	if v.Type() == reflect.TypeFor[ScoutFamilies]() {
		v.SetString(string(ScoutsBoth)) // a closed set: its decode refuses any other value
		return
	}
	// A form value is made only by its parser: fill it from a sample the
	// grammar accepts.
	if u, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok && (strings.HasPrefix(v.Type().PkgPath(), "github.com/alepar/super-workflow/docs/proposals/go-api/form") || v.Type() == reflect.TypeFor[RoundItemID]()) {
		for _, sample := range []string{"r1.1", "F1", "0123456789ab"} {
			if u.UnmarshalText([]byte(sample)) == nil {
				return
			}
		}
	}
	// A form value is made only by its parser: fill it from a sample the
	// grammar accepts.
	if u, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok && strings.HasPrefix(v.Type().PkgPath(), "github.com/alepar/super-workflow/docs/proposals/go-api/form") {
		for _, sample := range []string{"r1.1", "F1", "0123456789ab"} {
			if u.UnmarshalText([]byte(sample)) == nil {
				return
			}
		}
	}
	// Raw JSON (a bead's metadata) is filled with a JSON value.
	if v.Type() == reflect.TypeFor[json.RawMessage]() {
		v.SetBytes([]byte(`{"s":` + strconv.Itoa(*n) + `}`))
		return
	}
	switch v.Kind() {
	case reflect.String:
		v.SetString("s" + strconv.Itoa(*n))
	case reflect.Bool:
		v.SetBool(true)
	case reflect.Int, reflect.Int64:
		v.SetInt(int64(*n))
	case reflect.Pointer:
		v.Set(reflect.New(v.Type().Elem()))
		fill(v.Elem(), n)
	case reflect.Slice:
		v.Set(reflect.MakeSlice(v.Type(), 1, 1))
		fill(v.Index(0), n)
	case reflect.Struct:
		for i := 0; i < v.NumField(); i++ {
			if v.Type().Field(i).IsExported() {
				fill(v.Field(i), n)
			}
		}
	}
}

func TestEveryWireTypeRoundTripsWithTags(t *testing.T) {
	t.Parallel()
	byName := map[string]reflect.Type{}
	for _, ty := range wireTypes {
		byName[ty.Name()] = ty
	}
	// Completeness: every agent and compute output of the top-level
	// definition and its children is in the list, and so is every Sub and Map
	// input and result type.
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if s.Output != "" && byName[s.Output] == nil {
				t.Errorf("%s: output type %s is not in wireTypes", s.Path, s.Output)
			}
			if s.Result != "" {
				name := strings.TrimPrefix(s.Result, "superauto.")
				if byName[name] == nil {
					t.Errorf("%s: result type %s is not in wireTypes", s.Path, s.Result)
				}
			}
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(wf.Inspect(Definition()))
	for _, ty := range []reflect.Type{
		reflect.TypeFor[RoastInput](), reflect.TypeFor[RedesignInput](), reflect.TypeFor[DesignInput](),
		reflect.TypeFor[CodeInput](), reflect.TypeFor[FinishInput](), reflect.TypeFor[TaskItem](),
		reflect.TypeFor[RoastLane](), reflect.TypeFor[RoastSeat](), reflect.TypeFor[RoastFinding](),
	} {
		if byName[ty.Name()] == nil {
			t.Errorf("input type %s is not in wireTypes", ty.Name())
		}
	}
	for _, ty := range wireTypes {
		if miss := untagged(ty, map[reflect.Type]bool{}); len(miss) > 0 {
			t.Errorf("%s: fields without a json tag: %v", ty.Name(), miss)
		}
		if ty.Kind() != reflect.Struct {
			continue
		}
		in := reflect.New(ty)
		n := 0
		fill(in.Elem(), &n)
		b, err := json.Marshal(in.Interface())
		if err != nil {
			t.Errorf("%s: marshal: %v", ty.Name(), err)
			continue
		}
		out := reflect.New(ty)
		if err := json.Unmarshal(b, out.Interface()); err != nil {
			t.Errorf("%s: unmarshal %s: %v", ty.Name(), b, err)
			continue
		}
		if !reflect.DeepEqual(in.Elem().Interface(), out.Elem().Interface()) {
			t.Errorf("%s: round trip lost data: %s", ty.Name(), b)
		}
	}
}

// The data-flow fields later beads bind placeholders to keep these exact names.
func TestWireNamesOfDataFlowFields(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		v    any
		keys []string
	}{
		{DesignResult{}, []string{"epicId", "outcome"}},
		{designPlan{}, []string{"epicId"}},
		{DesignInput{}, []string{"epic"}},
		{CodeInput{}, []string{"epic", "worktree"}},
		{RoastInput{}, []string{"mode", "round", "head", "epic"}},
		{RedesignInput{}, []string{"loop", "cycle", "epic"}},
		{FinishInput{}, []string{"epic", "worktree", "branch", "base"}},
		{RoastResult{}, []string{"blocking"}},
		{TaskItem{}, []string{"id"}},
	} {
		b, _ := json.Marshal(c.v)
		var m map[string]any
		if err := json.Unmarshal(b, &m); err != nil {
			t.Fatal(err)
		}
		for _, k := range c.keys {
			if _, ok := m[k]; !ok {
				t.Errorf("%T: no %q key in %s", c.v, k, b)
			}
		}
	}
}

func TestScriptsUseEngineAssets(t *testing.T) {
	t.Parallel()
	if slices.Contains(wf.Inspect(Definition()).Params, "skillsRoot") {
		t.Errorf("asset root leaked into params %v", wf.Inspect(Definition()).Params)
	}
	for _, s := range ScriptContracts() {
		if len(s.Argv) < 2 || !strings.HasPrefix(s.Argv[1], "{assets}/") {
			t.Errorf("%s: argv %v is not assets-relative", s.Name, s.Argv)
		}
	}
	if len(ScriptContracts()) != len(allScripts()) {
		t.Errorf("ScriptContracts has %d entries, allScripts %d", len(ScriptContracts()), len(allScripts()))
	}
}

func TestRunSurfaceDeclared(t *testing.T) {
	t.Parallel()
	s := Surface()
	if !slices.Equal(s.Terminals, stopSet) {
		t.Errorf("Terminals %v, want stopSet %v", s.Terminals, stopSet)
	}
	if !slices.Contains(s.Terminals, s.Success) {
		t.Errorf("Success %q is not a terminal", s.Success)
	}
	v := wf.Inspect(Definition())
	var epic *wf.StateView
	for i := range v.States {
		if v.States[i].Name == s.EpicState {
			epic = &v.States[i]
		}
	}
	if epic == nil || epic.Kind != "sub" {
		t.Fatalf("EpicState %q is not a Sub of the top-level Def: %+v", s.EpicState, epic)
	}
	if epic.Child != Design().Def().Name() {
		t.Errorf("EpicState child %q, want the super-design Def", epic.Child)
	}
	if f, ok := reflect.TypeFor[DesignResult]().FieldByName("EpicID"); !ok || f.Tag.Get("json") != s.EpicField {
		t.Errorf("EpicField %q is not DesignResult.EpicID's tag", s.EpicField)
	}
	if f, ok := reflect.TypeFor[FinishResult]().FieldByName("Outcome"); !ok || f.Tag.Get("json") != s.KeptField {
		t.Errorf("KeptField %q is not FinishResult.Outcome's tag", s.KeptField)
	}
	if !slices.Contains(v.Params, s.BranchParam) || s.BranchPrefix != "super-auto/" {
		t.Errorf("branch = %q + param %q; params %v", s.BranchPrefix, s.BranchParam, v.Params)
	}
}

func TestReviewExcludesRenderings(t *testing.T) {
	t.Parallel()
	want := []string{"docs/superpowers/runs/**", ".superpowers/**", "evidence/**", "vendor/**", "third_party/**"}
	if !slices.Equal(ReviewExcludes, want) {
		t.Fatalf("ReviewExcludes = %v, want %v", ReviewExcludes, want)
	}
	var wantSpec, got []string
	for _, g := range want {
		wantSpec = append(wantSpec, ":(top,exclude,glob)"+g)
	}
	for _, s := range reviewPathspec() {
		got = append(got, s.String())
	}
	if !slices.Equal(got, wantSpec) {
		t.Errorf("reviewPathspec() = %v, want %v", got, wantSpec)
	}
	if got := reviewExcludeArgs(); !slices.Equal(got, want) {
		t.Errorf("reviewExcludeArgs() = %v, want %v", got, want)
	}
	args := reviewExcludeArgs()
	args[0] = "mutated"
	if ReviewExcludes[0] == "mutated" {
		t.Error("reviewExcludeArgs() aliases ReviewExcludes")
	}
}

func TestReviewExcludeFlagsAndShell(t *testing.T) {
	t.Parallel()
	want := []string{"--exclude", "docs/superpowers/runs/**", "--exclude", ".superpowers/**", "--exclude", "evidence/**", "--exclude", "vendor/**", "--exclude", "third_party/**"}
	if got := reviewExcludeFlags(); !slices.Equal(got, want) {
		t.Errorf("reviewExcludeFlags() = %v, want %v", got, want)
	}
	wantShell := `--exclude 'docs/superpowers/runs/**' --exclude '.superpowers/**' --exclude 'evidence/**' --exclude 'vendor/**' --exclude 'third_party/**'`
	if got := reviewExcludeShell(); got != wantShell {
		t.Errorf("reviewExcludeShell() = %q, want %q", got, wantShell)
	}
}

func TestReviewExcluded(t *testing.T) {
	t.Parallel()
	for p, want := range map[string]bool{
		"docs/superpowers/runs/x/run.md": true,
		".superpowers/state/a.json":      true,
		"evidence/spw-1/log.txt":         true,
		"./evidence/a":                   true,
		"go/superauto/contracts.go":      false,
		"docs/superpowers/plans/p.md":    false,
		"evidence-tools/main.go":         false,
		"src/evidence/a.go":              false,
	} {
		if got := ReviewExcluded(p); got != want {
			t.Errorf("ReviewExcluded(%q) = %v, want %v", p, got, want)
		}
	}
}

func TestReviewPathspecDropsRunArtifactsInGitDiff(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	git := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@t", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@t")
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
		return string(out)
	}
	files := []string{"docs/superpowers/runs/s/run.md", "evidence/e/log.txt", ".superpowers/state/x.json", "go/code.go"}
	git("init", "-q")
	git("commit", "-q", "--allow-empty", "-m", "base")
	for _, f := range files {
		full := filepath.Join(dir, f)
		if err := os.MkdirAll(filepath.Dir(full), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(full, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	git("add", "-f", ".")
	git("commit", "-q", "-m", "add")
	args := []string{"diff", "--name-only", "HEAD~1", "HEAD", "--", "."}
	for _, s := range reviewPathspec() {
		args = append(args, s.String())
	}
	got := strings.Fields(git(args...))
	if !slices.Equal(got, []string{"go/code.go"}) {
		t.Errorf("diff with reviewPathspec() = %v, want only go/code.go", got)
	}
}

// TestCoordinatorReviewExcludesInSync fails when the generated copy of
// ReviewExcludes in skills/super-code/coordinator.js (the Workflow VM has no
// file access) drifts from the Go list. It evaluates the marked block with
// node and compares the shell rendering the JS dispatch binds to
// [REVIEW_EXCLUDES] with reviewExcludeShell().
func TestCoordinatorReviewExcludesInSync(t *testing.T) {
	t.Parallel()
	src, err := os.ReadFile("../../skills/super-code/coordinator.js")
	if err != nil {
		t.Fatal(err)
	}
	text := string(src)
	_, rest, ok := strings.Cut(text, "// review-excludes: begin\n")
	if !ok {
		t.Fatal("coordinator.js lacks the '// review-excludes: begin' marker")
	}
	block, tail, ok := strings.Cut(rest, "// review-excludes: end\n")
	if !ok {
		t.Fatal("coordinator.js lacks the '// review-excludes: end' marker")
	}
	// The line after the end marker renders the list; evaluate both.
	render, _, _ := strings.Cut(tail, "\n")
	if !strings.HasPrefix(render, "const reviewExcludeShell = ") {
		t.Fatalf("line after the end marker = %q, want the reviewExcludeShell rendering", render)
	}
	out, err := exec.Command("node", "-e", block+render+"\nprocess.stdout.write(reviewExcludeShell)").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, out)
	}
	// The two renderings may quote differently; the shell words must agree.
	words := func(line string) string {
		w, err := exec.Command("bash", "-c", "printf '%s\\n' "+line).Output()
		if err != nil {
			t.Fatalf("bash: %v", err)
		}
		return string(w)
	}
	if got, want := string(out), reviewExcludeShell(); words(got) != words(want) {
		t.Errorf("coordinator.js binds [REVIEW_EXCLUDES] = %s, Go ReviewExcludes renders %s; mirror the Go list between the markers", got, want)
	}
	// The trees the review-input selection leaves unsliced are ScopeSummaryRoots.
	trees, err := exec.Command("node", "-e", block+"\nprocess.stdout.write(JSON.stringify(excludedTrees))").CombinedOutput()
	if err != nil {
		t.Fatalf("node: %v\n%s", err, trees)
	}
	if want, _ := json.Marshal(ScopeSummaryRoots); string(trees) != string(want) {
		t.Errorf("coordinator.js excludedTrees = %s, Go ScopeSummaryRoots = %s; mirror the Go list between the markers", trees, want)
	}
	for _, root := range ScopeSummaryRoots {
		if !slices.Contains(ReviewExcludes, root+"/**") {
			t.Errorf("summarized root %s is not a ReviewExcludes root", root)
		}
	}
}

// The spec is a committed product file at docs/superpowers/specs/{slug}/
// {slug}-design.md in the integration worktree, never under the run's records
// root (the e2e r3 design run reported it under docs/superpowers/runs/<slug>/).
func TestSpecPathIsOutsideTheRunRecords(t *testing.T) {
	t.Parallel()
	if SpecPath != "docs/superpowers/specs/{slug}/{slug}-design.md" {
		t.Fatalf("SpecPath = %q", SpecPath)
	}
	const ws, wt, records = "/ws", ".worktrees/super-auto/demo", "/state/superauto/runs/demo-1/records"
	// The static contract is a typed integration-worktree path. Its relative
	// worktree root resolves beneath the workspace at runtime.
	if got, want := inWorktree(SpecPath), wf.PathTemplate("{integrationWorktree}/"+SpecPath); got != want {
		t.Fatalf("spec template = %q, want %q", got, want)
	}
	spec := filepath.Join(ws, wt, strings.ReplaceAll(SpecPath, "{slug}", "demo"))
	if want := "/ws/.worktrees/super-auto/demo/docs/superpowers/specs/demo/demo-design.md"; spec != want {
		t.Errorf("the spec resolves to %q, want %q", spec, want)
	}
	if rel, err := filepath.Rel(records, spec); err != nil || !strings.HasPrefix(rel, "..") {
		t.Errorf("the spec %q resolves inside the run records %q (rel %q, %v)", spec, records, rel, err)
	}
	if strings.Contains(inWorktree(SpecPath), "{records}") || strings.Contains(SpecPath, "/runs/") {
		t.Errorf("SpecPath %q reaches into run records", SpecPath)
	}
}
