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
		{"roast", Roast().Def(), 4},
		{"finish", Finish().Def(), 2},
	}
}

// replacedStubs names the sub-definitions whose implementing task has landed.
var replacedStubs = map[string]bool{"roast": true, "finish": true}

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
	checkOutcomes(t, "finish", FinishOutcomes, finishOutcomes)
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
	if ps := unmapped(Finish(), func(s *wf.Sub[pSub, FinishInput, FinishResult], end wf.State) []wf.ExitCase[pSub] {
		return []wf.ExitCase[pSub]{
			wf.OnExit[FinishDone](s.To(end, "done")),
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
	reflect.TypeFor[Options](), reflect.TypeFor[Spec](), reflect.TypeFor[BaseRecord](), reflect.TypeFor[WorktreeRecord](),
	reflect.TypeFor[RequirementConflict](), reflect.TypeFor[ConflictGuarantee](), reflect.TypeFor[ReportedConflict](),
	reflect.TypeFor[FindingLines](), reflect.TypeFor[Obligation](), reflect.TypeFor[FindingRepro](),
	reflect.TypeFor[DesignPlan](), reflect.TypeFor[RequirementItem](), reflect.TypeFor[TaskSpec](), reflect.TypeFor[DesignTrimDecision](), reflect.TypeFor[DesignTrimResult](),
	reflect.TypeFor[ResearchItem](), reflect.TypeFor[ResearchTriageOut](), reflect.TypeFor[ResearchCitation](), reflect.TypeFor[ResearchFinding](),
	reflect.TypeFor[ResearchDossier](), reflect.TypeFor[researchDossierOut](), reflect.TypeFor[ResearchWorkerInput](), reflect.TypeFor[researchWorkerPrep](),
	reflect.TypeFor[TaskWorkerInput](), reflect.TypeFor[TaskPrepareOut](), reflect.TypeFor[taskRecoverPrepOut](), reflect.TypeFor[DeclinedFinding](), reflect.TypeFor[DeclinedFindingRecord](), reflect.TypeFor[TaskWorkerOutput](), reflect.TypeFor[TaskWorkerStatus](), reflect.TypeFor[TaskWorkerResult](),
	reflect.TypeFor[CritiqueScenario](), reflect.TypeFor[CritiqueScenariosRecord](), reflect.TypeFor[CritiqueScenarioReplay](), reflect.TypeFor[CritiqueReplayReport](), reflect.TypeFor[CritiqueScenarioReplayItem](),
	reflect.TypeFor[productCritiquePrepOut](), reflect.TypeFor[ProductCritiqueOutput](),
	reflect.TypeFor[PostOracleEvalInput](), reflect.TypeFor[PostOracleEvalResult](), reflect.TypeFor[PostProductCritiqueInput](), reflect.TypeFor[PostProductCritiqueResult](), reflect.TypeFor[PostTestDiffAuditInput](), reflect.TypeFor[PostTestDiffAuditResult](), reflect.TypeFor[postTaskEvalMergeOut](),
	reflect.TypeFor[tipAcceptPrepOut](), reflect.TypeFor[finalCritiqueReplayPrepOut](),
	reflect.TypeFor[OracleTier](), reflect.TypeFor[OracleCase](), reflect.TypeFor[SpecOracleOutput](), reflect.TypeFor[OracleAdjudicationVerdict](), reflect.TypeFor[OracleCaseJudgment](), reflect.TypeFor[SpecOracleAdjudication](),
	reflect.TypeFor[OracleFileHash](), reflect.TypeFor[SpecOracleManifest](), reflect.TypeFor[SpecOracleVisibleManifest](), reflect.TypeFor[OracleCaseResult](),
	reflect.TypeFor[specOraclePrepOut](), reflect.TypeFor[specOracleFreezeObsRaw](), reflect.TypeFor[specOracleFreezeOut](), reflect.TypeFor[specOracleEvalOut](), reflect.TypeFor[specOracleAdjudicateRecordOut](),
	reflect.TypeFor[ReproVerifyStatus](), reflect.TypeFor[FindingReproCheck](), reflect.TypeFor[FixReproVerifyOut](),
	reflect.TypeFor[DeclineVerdict](), reflect.TypeFor[DeclineJudgeItem](), reflect.TypeFor[DeclineJudgeAnswer](), reflect.TypeFor[DeclineJudgeResult](), reflect.TypeFor[declineJudgePrepOut](), reflect.TypeFor[fixPostRouteOut](),
	reflect.TypeFor[contractWavePrepOut](), reflect.TypeFor[contractWaveExitOut](), reflect.TypeFor[finalAcceptanceReplayOut](), reflect.TypeFor[SpecOracleConfig](),
	reflect.TypeFor[testDiffAuditPrepOut](), reflect.TypeFor[TestAuditFinding](), reflect.TypeFor[TestDiffAuditOutput](),
	reflect.TypeFor[verifyPrepOut](), reflect.TypeFor[verifyRecoverPrepOut](), reflect.TypeFor[VerifyRecoverOutput](),
	reflect.TypeFor[LandTaskInput](), reflect.TypeFor[LandTaskResult](), reflect.TypeFor[RebaseFixOutput](),
	reflect.TypeFor[landState](), reflect.TypeFor[landResetOut](),
	reflect.TypeFor[taskGraphSummary](), reflect.TypeFor[preflightInfo](), reflect.TypeFor[fixDecisionOut](), reflect.TypeFor[FixEffortHint](), reflect.TypeFor[stepBackAdvice](), reflect.TypeFor[designStepBackAdvice](), reflect.TypeFor[designRoastGateOut](), reflect.TypeFor[designExitOut](), reflect.TypeFor[designFeedbackOut](), reflect.TypeFor[designRefinePrepOut](), reflect.TypeFor[designTrimPrepOut](), reflect.TypeFor[designTrimPromoteOut](), reflect.TypeFor[roastPre](), reflect.TypeFor[specExplorePrepOut](),
	reflect.TypeFor[RoastInput](), reflect.TypeFor[RoastResult](), reflect.TypeFor[RoastReport](),
	reflect.TypeFor[roastPrebundleReq](), reflect.TypeFor[roastPrebundleRaw](), reflect.TypeFor[roastExplorePrepOut](), reflect.TypeFor[roastClusterPrepReq](), reflect.TypeFor[roastJudgeFilePrepOut](),
	reflect.TypeFor[RoastJudgeClusterInput](), reflect.TypeFor[RoastClusterFindingOutcome](), reflect.TypeFor[RoastJudgeClusterResult](),
	reflect.TypeFor[RoastScoutItem](), reflect.TypeFor[RoastScoutKind](), reflect.TypeFor[RoastScoutAnswer](), reflect.TypeFor[RoastScoutResult](), reflect.TypeFor[RoastScoutFinding](),
	reflect.TypeFor[RoastRawFinding](), reflect.TypeFor[RoastDedupeFinding](), reflect.TypeFor[RoastDedupeGroup](), reflect.TypeFor[RoastDedupeDrop](), reflect.TypeFor[RoastDedupeGroups](),
	reflect.TypeFor[RoastLedgerCandidate](), reflect.TypeFor[RoastFinding](), reflect.TypeFor[RoastBlindFinding](),
	reflect.TypeFor[RoastExploreOut](), reflect.TypeFor[RoastSeatFindingPayload](),
	reflect.TypeFor[RoastSeatVerdict](), reflect.TypeFor[RoastSeatAnswer](), reflect.TypeFor[RoastSeatVote](), reflect.TypeFor[RoastSeat](),
	reflect.TypeFor[RoastPanelVerdict](), reflect.TypeFor[RoastIdentityPair](), reflect.TypeFor[RoastIdentityAnswer](), reflect.TypeFor[RoastIdentityVote](),
	reflect.TypeFor[RoastReportResult](), reflect.TypeFor[ReportFinding](),
	reflect.TypeFor[RoastPlan](), reflect.TypeFor[PanelGraphMeta](), reflect.TypeFor[FindingsLedger](), reflect.TypeFor[FindingDisposition](), reflect.TypeFor[RoastLedgerEntry](),
	reflect.TypeFor[panelCollectOut](), reflect.TypeFor[quickReportOut](), reflect.TypeFor[dedupePrepared](), reflect.TypeFor[dedupedOut](), reflect.TypeFor[roastFinalOut](),
	reflect.TypeFor[ReadinessFacts](), reflect.TypeFor[ReadinessAssessment](), reflect.TypeFor[AssessmentGuards](), reflect.TypeFor[ReportDocument](),
	reflect.TypeFor[CleanupFacts](), reflect.TypeFor[FinishInput](), reflect.TypeFor[FinishResult](),
	reflect.TypeFor[finishHandoffPlan](), reflect.TypeFor[finishLandOut](), reflect.TypeFor[finishClosePlan](),
	reflect.TypeFor[EntryResult](), reflect.TypeFor[RoastVerdict](), reflect.TypeFor[FinishOutcome](),
	reflect.TypeFor[bool](), reflect.TypeFor[string](), reflect.TypeFor[int](),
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
	if u, ok := v.Addr().Interface().(encoding.TextUnmarshaler); ok && strings.HasPrefix(v.Type().PkgPath(), "github.com/alepar/super-workflow/docs/proposals/go-api/form") {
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
		reflect.TypeFor[RoastInput](), reflect.TypeFor[FinishInput](),
		reflect.TypeFor[TaskWorkerInput](), reflect.TypeFor[LandTaskInput](),
		reflect.TypeFor[RoastScoutItem](), reflect.TypeFor[RoastSeat](), reflect.TypeFor[RoastFinding](),
		reflect.TypeFor[CritiqueScenarioReplayItem](),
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
		{EntryResult{}, []string{"epicId"}},
		{RoastInput{}, []string{"mode", "round"}},
		{FinishInput{}, []string{"worktree", "branch", "base", "tip"}},
		{FinishResult{}, []string{"workdir", "head", "outcome"}},
		{BaseRecord{}, []string{"integrationWorktree"}},
		{RoastResult{}, []string{"blocking", "reviewedHead"}},
		{TaskSpec{}, []string{"id", "title", "goal"}},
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
	var designState *wf.StateView
	for i := range v.States {
		if v.States[i].Name == s.EpicState {
			designState = &v.States[i]
		}
	}
	if designState == nil || designState.Kind != "agent" {
		t.Fatalf("EpicState %q is not an agent of the top-level Def: %+v", s.EpicState, designState)
	}
	if f, ok := reflect.TypeFor[EntryResult]().FieldByName("EpicID"); !ok || f.Tag.Get("json") != s.EpicField {
		t.Errorf("EpicField %q is not EntryResult.EpicID's tag", s.EpicField)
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
