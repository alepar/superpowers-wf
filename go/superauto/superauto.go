package superauto

import (
	"fmt"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	topWorktreePath      = ".worktrees/super-auto/{slug}"
	topSkillBranchPrefix = "super-auto/"
)

var stopSet = []string{"Done", "StopHard"}

const (
	describeDevelopment = "git on the run's branch and worktrees, build and test suite, optional bd edge marks; push/merge only at human finish"
	describeDesign      = "write and commit the design spec and task breakdown on the run's branch and worktree; never push"
	describeRoast       = "review the target read-only; write only assigned scratch and run records; never commit or push"
)

type preflightInfo struct {
	BaseBranch               string `json:"baseBranch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	BaseCommit               string `json:"baseCommit" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	BeadOrEpicID             string `json:"beadOrEpicId"`
	ReviewedHead             string `json:"reviewedHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	PreRecoverHead           string `json:"preRecoverHead"`
	CritiqueReplayReq        string `json:"critiqueReplayReq"`
	WorktreePath             string `json:"worktreePath" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	IntegrationBr            string `json:"integrationBr" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	SuiteCommand             string `json:"suiteCmd"`
	BuildCommand             string `json:"buildCmd"`
	JudgeCap                 int    `json:"judgeCap"`
	Parallel                 int    `json:"parallel"`
	MaxRoastRounds           int    `json:"maxRoastRounds"`
	CodeSkipJudging          bool   `json:"codeSkipJudging,omitempty"`
	CodeStepBack             bool   `json:"codeStepBack,omitempty"`
	SingleJudge              bool   `json:"singleJudge"`
	SingleScout              bool   `json:"singleScout,omitempty"`
	DesignMaxRoastRounds     int    `json:"designMaxRoastRounds,omitempty"`
	DesignSkipJudging        bool   `json:"designSkipJudging,omitempty"`
	DesignStepBack           bool   `json:"designStepBack,omitempty"`
	DesignSingleJudge        bool   `json:"designSingleJudge,omitempty"`
	DesignSingleScout        bool   `json:"designSingleScout,omitempty"`
	SkipDesignRoast          bool   `json:"skipDesignRoast,omitempty"`
	SkipCodeRoast            bool   `json:"skipCodeRoast,omitempty"`
	SkipProductCritique      bool   `json:"skipProductCritique,omitempty"`
	SkipSpecOracle           bool   `json:"skipSpecOracle,omitempty"`
	ProductCritiqueMode      string `json:"productCritiqueMode,omitempty"`
	ProductCritiqueMaxRounds int    `json:"productCritiqueMaxRounds,omitempty"`
	DesignMode               string `json:"designMode,omitempty"`
	BaselineSuite            bool   `json:"baselineSuite,omitempty"`
	MinSeverity              string `json:"minSeverity"`
	NFR                      string `json:"nfr,omitempty"`
	SkillVersion             string `json:"skillVersion"`
	PluginRepo               string `json:"pluginRepo"`
	PluginRef                string `json:"pluginRef"`
	Network                  string `json:"network"`
	ToolchainCache           string `json:"toolchainCache"`
	Tools                    string `json:"tools"`
	RunTag                   string `json:"runTag"`
	MeasurementExec          string `json:"measurementExecutable"`
	// Research (design-research arms only; all empty when off).
	ResearchMode        string `json:"researchMode,omitempty"`
	ResearchCap         int    `json:"researchCap,omitempty"`
	SpikeCap            int    `json:"spikeCap,omitempty"`
	TriageItemCap       int    `json:"triageItemCap"`
	TriageSpikeCap      int    `json:"triageSpikeCap"`
	ResearchDossierPath string `json:"researchDossierPath,omitempty"`
}

func (pf preflightInfo) maxRoastRounds() int {
	if pf.MaxRoastRounds > 0 {
		return pf.MaxRoastRounds
	}
	return 1
}

func (pf preflightInfo) designMaxRoastRounds() int {
	if pf.DesignMaxRoastRounds > 0 {
		return pf.DesignMaxRoastRounds
	}
	return 1
}

type fixDecisionOut struct {
	Route        string `json:"route"`
	Round        int    `json:"round"`
	ReviewedHead string `json:"reviewedHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	BaseSHA      string `json:"baseSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	HeadSHA      string `json:"headSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	Recurring    string `json:"recurring,omitempty"`
	FixTasksPlan string `json:"fixTasksPlan,omitempty"`
}

type verifyPrepOut struct {
	VerifyAttempt        int    `json:"verifyAttempt"`
	VerifyHead           string `json:"verifyHead" pattern:"^[A-Za-z0-9][A-Za-z0-9._-]*$"`
	PreRecoverHead       string `json:"preRecoverHead"`
	FinalOracleReqJSON   string `json:"finalOracleReqJson"`
	FinalCritiqueReqJSON string `json:"finalCritiqueReqJson"`
}

type verifyRecoverPrepOut struct {
	Attempt         string `json:"attempt"`
	MaxAttempts     string `json:"maxAttempts"`
	SpecPath        string `json:"specPath,omitempty"`
	SuiteCommand    string `json:"suiteCommand"`
	BuildCommand    string `json:"buildCommand,omitempty"`
	BaseCommit      string `json:"baseCommit" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	FailureOutput   string `json:"failureOutput"`
	BaselineSummary string `json:"baselineSummary,omitempty"`
}

type contractWavePrepOut struct {
	HasContract    bool   `json:"hasContract"`
	ContractTaskID string `json:"contractTaskId,omitempty"`
	SpecPath       string `json:"specPath"`
}

type contractWaveExitOut struct {
	Ran                   bool     `json:"ran"`
	TaskID                string   `json:"taskId,omitempty"`
	Landed                bool     `json:"landed"`
	Head                  string   `json:"head,omitempty"`
	ContractBuildVerified bool     `json:"contractBuildVerified,omitempty"`
	RemainingTaskCount    int      `json:"remainingTaskCount"`
	FailedReason          string   `json:"failedReason,omitempty"`
	DroppedTasks          []string `json:"droppedTasks,omitempty"`
}

type finalAcceptanceReplayOut struct {
	OracleRan                 bool     `json:"oracleRan,omitempty"`
	OracleEvalUnavailable     bool     `json:"oracleEvalUnavailable,omitempty"`
	OracleUnavailableReason   string   `json:"oracleUnavailableReason,omitempty"`
	OracleEvaluatedSHA        string   `json:"oracleEvaluatedSha,omitempty"`
	OracleIntegrityOK         bool     `json:"oracleIntegrityOk,omitempty"`
	OraclePassed              int      `json:"oraclePassed,omitempty"`
	OraclePassedCaseIDs       []string `json:"oraclePassedCaseIds,omitempty"`
	OracleFailedCaseIDs       []string `json:"oracleFailedCaseIds,omitempty"`
	OracleFailed              []string `json:"oracleFailed,omitempty"`
	OracleWaived              []string `json:"oracleWaived,omitempty"`
	OracleEnvBlocked          []string `json:"oracleEnvBlocked,omitempty"`
	OracleVerifiedReqs        []string `json:"oracleVerifiedReqs,omitempty"`
	OracleFinalEvalJSON       string   `json:"oracleFinalEvalJson,omitempty"`
	CritiqueReplayRan         bool     `json:"critiqueReplayRan,omitempty"`
	CritiqueReplayUnavailable bool     `json:"critiqueReplayUnavailable,omitempty"`
	CritiqueUnavailableReason string   `json:"critiqueUnavailableReason,omitempty"`
	CritiqueEvaluatedSHA      string   `json:"critiqueEvaluatedSha,omitempty"`
	CritiqueReplayPassed      int      `json:"critiqueReplayPassed,omitempty"`
	CritiqueRegressions       []string `json:"critiqueRegressions,omitempty"`
	CritiqueTimeouts          []string `json:"critiqueTimeouts,omitempty"`
	CritiqueVerifiedReqs      []string `json:"critiqueVerifiedReqs,omitempty"`
}

type FixEffortHint struct {
	TaskID string `json:"taskId" pattern:"^[A-Za-z0-9][A-Za-z0-9._-]*$" maxlen:"64" description:"Fix task ID (for example fix-r1-1)."`
	Effort string `json:"effort,omitempty" pattern:"^(low|medium|)$" maxlen:"16" description:"Optional downward reasoning effort override: low for mechanical or simple fixes; omit (default medium) for standard or complex fixes."`
}

type stepBackAdvice struct {
	Diagnosis           string               `json:"diagnosis" maxlen:"4000" description:"Root architectural or cross-cutting cause behind the recurring findings."`
	Guidance            string               `json:"guidance" maxlen:"4000" description:"Concrete guidance for the fix workers."`
	FixEfforts          []FixEffortHint      `json:"fixEfforts,omitempty" description:"Optional downward per-fix-task reasoning effort hints (low or medium; omit for default medium) keyed by planned fix task ID."`
	RequirementConflict *RequirementConflict `json:"requirementConflict,omitempty" description:"Set only if the recurring findings stem from an irreducible requirement conflict."`
}

// Definition builds the collapsed superauto workflow (13 coarse stages):
//  1. Preflight
//  2. Workspace
//  3. Design
//  4. DesignRoast (optional)
//  5. DesignRefine (conditional)
//  6. TaskGraph (wf.SpawnGraph)
//  7. RoastCode (Sub(Roast))
//  8. FixDecision
//  9. StepBack (conditional max 1/run)
//
// 10. FixTasks (wf.SpawnGraph), then a bounded delta roast after the final landed fixes
// 11. VerifySuite (Command)
// 12. Assess (single pure Go RunAssessment + atomic write)
// 13. Finish (Sub(Finish)) -> Done
func Definition() *wf.Def {
	return buildDevelopmentDef(EntrySuperAuto, describeDevelopment, false)
}

func buildDevelopmentDef(entryName, desc string, epicRequired bool) *wf.Def {
	roastChild := Roast()
	finishChild := Finish()
	taskWorkerTyped := taskWorkerChild()
	taskWorkerDef := taskWorkerTyped.Def()
	landTaskTyped := landTaskChild()
	landTaskDef := landTaskTyped.Def()
	declineJudgeDef := declineJudgeChild()

	type (
		Preflight                  struct{}
		Workspace                  struct{}
		BaselineSuite              struct{}
		BaselineSuiteRoute         struct{}
		Design                     struct{}
		DesignTrimPrep             struct{}
		DesignTrim                 struct{}
		DesignTrimPromote          struct{}
		DesignTrimRoute            struct{}
		DesignRoast                struct{}
		DesignRoastGate            struct{}
		DesignStepBack             struct{}
		DesignFeedbackPrep         struct{}
		DesignRefinePrep           struct{}
		DesignRefine               struct{}
		DesignExit                 struct{}
		DesignGate                 struct{}
		ContractWavePrep           struct{}
		ContractTask               struct{}
		ContractLand               struct{}
		ContractWaveExit           struct{}
		SpecOraclePrep             struct{}
		SpecOracle                 struct{}
		SpecOracleFreeze           struct{}
		SpecExplorePrep            struct{}
		SpecExplore                struct{}
		TaskGraph                  struct{}
		TaskGraphExit              struct{}
		SpecOracleEval             struct{}
		SpecOracleAdjudicate       struct{}
		SpecOracleAdjudicateRecord struct{}
		PostOracleRoute            struct{}
		ProductCritiquePrep        struct{}
		ProductCritique            struct{}
		ProductCritiqueVerify      struct{}
		ProductPolishPrep          struct{}
		ProductPolish              struct{}
		ProductPolishLand          struct{}
		ProductPolishRemoveWT      struct{}
		ProductCritiqueExit        struct{}
		TestDiffAuditPrep          struct{}
		TestDiffAudit              struct{}
		RoastCode                  struct{}
		FixDecision                struct{}
		StepBack                   struct{}
		FixTasks                   struct{}
		FixTasksExit               struct{}
		FixReproVerify             struct{}
		DeclineJudgePrep           struct{}
		DeclineJudge               struct{}
		FixPostRoute               struct{}
		FinalFixRoast              struct{}
		VerifyPrep                 struct{}
		VerifySuite                struct{}
		VerifyRecoverPrep          struct{}
		VerifyRecover              struct{}
		VerifyBuild                struct{}
		FinalAcceptanceReplay      struct{}
		Assess                     struct{}
		Finish                     struct{}
		Done                       struct{}
		StopHard                   struct{}
	)

	d := wf.New(entryName).Version(2).Assets(buildAssets()).Describe(desc)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	d.Param(measurementExecutableParam).Path(wf.WorkspaceRelative)

	opts := wf.Options[Options](d)
	goalP := d.Param("goal")
	suiteP := d.Param(SuiteParam)
	buildP := d.Param(BuildParam)
	beadP := d.Param(BeadIDParam)
	epicP := d.Param(EpicParam)
	slugP := d.Param("slug")
	runTagP := d.Param("runTag")
	repoP := d.Param("repo")
	baseP := d.Param("base")
	toolsP := d.Param("tools")
	judgeCapP := d.Param(JudgeCapParam)
	parallelP := d.Param(ParallelParam)
	depthP := d.Param(DepthParam)
	codeRoastP := d.Param(CodeRoastParam)
	productCritiqueP := d.Param(ProductCritiqueParam)
	specOracleP := d.Param(SpecOracleParam)
	baselineSuiteP := d.Param(BaselineSuiteParam)
	minSevP := d.Param(MinSeverityParam)
	nfrP := d.Param(NFRParam)
	skillVerP := d.Param("skillVersion")
	var pluginRepoP, pluginRefP wf.Param
	var designRoastP, designModeP wf.Param
	var designResearchP, researchCapP, spikeCapP wf.Param
	if !epicRequired {
		pluginRepoP = d.Param("pluginRepo")
		pluginRefP = d.Param("pluginRef")
		designRoastP = d.Param(DesignRoastParam)
		designModeP = d.Param(DesignModeParam)
		designResearchP = d.Param(DesignResearchParam)
		researchCapP = d.Param(ResearchCapParam)
		spikeCapP = d.Param(SpikeCapParam)
	}
	networkP := d.Param("network")
	cacheP := d.Param("toolchainCache")
	measP := d.Param(measurementExecutableParam)
	d.RunKey(slugP)

	fixRound := d.Counter("fixRound")
	roastRound := d.Counter("roastRound")
	productCritiqueRound := d.Counter("productCritiqueRound")
	productCritiquePassed := d.Counter("productCritiquePassed")
	productCritiqueCapped := d.Counter("productCritiqueCapped")
	productCritiqueFailed := d.Counter("productCritiqueFailed")
	productPolishFailed := d.Counter("productPolishFailed")
	stepBackCount := d.Counter("stepBackCount")
	stepBackDone := d.Counter("stepBackDone")
	designGateCount := d.Counter("designGateCount")
	designReviseCount := d.Counter("designReviseCount")
	designRefineDone := d.Counter("designRefineDone")
	designRoastRound := d.Counter("designRoastRound")
	designStepBackCount := d.Counter("designStepBackCount")
	designStepBackDone := d.Counter("designStepBackDone")
	designTrimVisit := d.Counter("designTrimVisit")
	designTrimApplied := d.Counter("designTrimApplied")
	verifyRan := d.Counter("verifyRan")
	verifyPassed := d.Counter("verifyPassed")
	verifyFailed := d.Counter("verifyFailed")
	verifyInvalid := d.Counter("verifyInvalid")
	verifyRecoverCount := d.Counter("verifyRecoverCount")
	verifyPreExisting := d.Counter("verifyPreExisting")
	buildFailed := d.Counter("verifyBuildFailed")

	// 1. Preflight (Compute): params + git.MergeBase, optional bd.UpdateStatus.
	baseProbe := git.MergeBase("{repo}", "{base}", "HEAD")
	preflight := wf.NewCompute[Preflight](d, func(c wf.Ctx) (preflightInfo, error) {
		mb, err := wf.Observed(c, baseProbe)
		if err != nil {
			return preflightInfo{}, err
		}
		beadOrEpic := strings.TrimSpace(c.Param(beadP))
		if beadOrEpic == "" {
			beadOrEpic = strings.TrimSpace(c.Param(epicP))
		}
		slug := c.Param(slugP)
		_ = c.Param(repoP)
		var pRepo, pRef, drRaw, dmRaw string
		if !epicRequired {
			pRepo = c.Param(pluginRepoP)
			pRef = c.Param(pluginRefP)
			drRaw = c.Param(designRoastP)
			dmRaw = c.Param(designModeP)
		}
		depthRaw := c.Param(depthP)
		designCfg := resolvePhaseRoast(DesignRoastParam, drRaw, depthRaw, DefaultDesignRoast)
		codeCfg := resolvePhaseRoast(CodeRoastParam, c.Param(codeRoastP), depthRaw, DefaultCodeRoast)
		critiqueCfg := resolveProductCritique(c.Param(productCritiqueP), depthRaw)
		oracleCfg := resolveSpecOracle(c.Param(specOracleP), depthRaw)
		baselineOn, _ := ParseBaselineSuite(c.Param(baselineSuiteP))
		pf := preflightInfo{
			BaseBranch:               c.Param(baseP),
			BaseCommit:               strings.TrimSpace(mb),
			BeadOrEpicID:             beadOrEpic,
			ReviewedHead:             "",
			WorktreePath:             path.Join(".worktrees/super-auto", slug),
			IntegrationBr:            topSkillBranchPrefix + slug,
			SuiteCommand:             c.Param(suiteP),
			BuildCommand:             strings.TrimSpace(c.Param(buildP)),
			JudgeCap:                 judgeCapValue(c.Param(judgeCapP)),
			Parallel:                 parallelValue(c.Param(parallelP)),
			MaxRoastRounds:           codeCfg.MaxRoastRounds,
			CodeSkipJudging:          codeCfg.SkipJudging,
			CodeStepBack:             codeCfg.StepBack,
			SingleJudge:              codeCfg.SingleJudge,
			SingleScout:              codeCfg.SingleScout,
			DesignMaxRoastRounds:     designCfg.MaxRoastRounds,
			DesignSkipJudging:        designCfg.SkipJudging,
			DesignStepBack:           designCfg.StepBack,
			DesignSingleJudge:        designCfg.SingleJudge,
			DesignSingleScout:        designCfg.SingleScout,
			SkipDesignRoast:          designCfg.Off,
			SkipCodeRoast:            codeCfg.Off,
			SkipProductCritique:      critiqueCfg.Off,
			SkipSpecOracle:           !oracleCfg.Enabled,
			ProductCritiqueMode:      string(critiqueCfg.Depth),
			ProductCritiqueMaxRounds: critiqueCfg.MaxRounds,
			DesignMode:               normalizeDesignMode(dmRaw),
			BaselineSuite:            baselineOn,
			MinSeverity:              minSeverityValue(c.Param(minSevP)),
			NFR:                      strings.TrimSpace(c.Param(nfrP)),
			SkillVersion:             c.Param(skillVerP),
			PluginRepo:               pRepo,
			PluginRef:                pRef,
			Network:                  c.Param(networkP),
			ToolchainCache:           c.Param(cacheP),
			Tools:                    c.Param(toolsP),
			RunTag:                   c.Param(runTagP),
			MeasurementExec:          c.Param(measP),
		}
		if !epicRequired {
			applyResearch(&pf, c.Param(designResearchP), c.Param(researchCapP), c.Param(spikeCapP), slug)
		}
		return pf, nil
	}).Observes(baseProbe)

	// 2. Workspace (Compute): preserves state name "Workspace" & Output.integrationWorktree for eval.py.
	workspace := wf.NewCompute[Workspace](d, func(c wf.Ctx) (BaseRecord, error) {
		pf := wf.ComputedOf(c, preflight)
		return BaseRecord{
			Branch:   pf.BaseBranch,
			Commit:   pf.BaseCommit,
			Worktree: pf.WorktreePath,
			Workdir:  pf.WorktreePath,
		}, nil
	})
	wf.DoneWhen(workspace, git.WorktreeList("{repo}"), "integration worktree already listed")
	baselineSuite := shell.Command[BaselineSuite](d,
		shell.Run("bash", "-c", verifySuiteScript, "baseline-suite", "{suite-command}", inRecords(BaselineSuiteReceiptFile)).
			In("{integrationWorktree}")).
		Key("baseline-suite", "{run}", "{baseCommit}").Idempotent().Detached(60 * time.Minute)

	// 3. Design (Agent, TierStrong) and DesignTrim (independent reverse-coverage pass)
	design := wf.NewAgent[Design, DesignPlan](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.Writable()).GitAuthority(GitAuthorityFor()).Labels("design")
	designRefine := wf.NewAgent[DesignRefine, DesignPlan](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.Writable()).GitAuthority(GitAuthorityFor()).Labels("design")
	designTrimPrep := wf.NewCompute[DesignTrimPrep](d, func(c wf.Ctx) (designTrimPrepOut, error) {
		return buildDesignTrimPrep(wf.OutputOf(c, design), false, c.Count(designTrimApplied), 1+c.Count(designTrimVisit)), nil
	})
	designTrim := wf.NewAgent[DesignTrim, DesignTrimResult](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Writable(), wf.NoMCP()).Labels("design")
	trimStagedSpecObs := observeDesignTrimSpec()
	designTrimPromote := wf.NewCompute[DesignTrimPromote](d, func(c wf.Ctx) (designTrimPromoteOut, error) {
		stagedRes, stagedErr := wf.Observed(c, trimStagedSpecObs)
		stagedPresent := stagedErr == nil && stagedRes.Exit == 0 && strings.TrimSpace(stagedRes.Stdout) == "present"
		return buildDesignTrimPromote(wf.ComputedOf(c, designTrimPrep), wf.OutputOf(c, designTrim), stagedPresent)
	}).Observes(trimStagedSpecObs)
	designTrimRoute := wf.NewCompute[DesignTrimRoute](d, func(c wf.Ctx) (bool, error) {
		o := wf.OptionsOf(c, opts)
		pf := wf.ComputedOf(c, preflight)
		return !o.SkipPlanRoast && !o.PlanOneShot && !pf.SkipDesignRoast, nil
	})
	activeDesignPlan := func(c wf.Ctx) DesignPlan {
		if c.Count(designRefineDone) > 0 {
			if rp := wf.OutputOf(c, designRefine); rp.Summary != "" || rp.RequirementConflict != nil {
				return rp
			}
		}
		prep := wf.ComputedOf(c, designTrimPrep)
		if prep.TargetTrimCount > 0 && c.Count(designTrimApplied) == prep.TargetTrimCount {
			return wf.OutputOf(c, designTrim).Plan
		}
		if prep.PriorPlan.Summary != "" || prep.PriorPlan.RequirementConflict != nil {
			return prep.PriorPlan
		}
		return wf.OutputOf(c, design)
	}
	activeTrimDisagreements := func(c wf.Ctx) []string {
		if c.Count(designRefineDone) > 0 {
			return nil
		}
		prep := wf.ComputedOf(c, designTrimPrep)
		if prep.TargetTrimCount > 0 && c.Count(designTrimApplied) == prep.TargetTrimCount {
			return wf.OutputOf(c, designTrim).Disagreements
		}
		return nil
	}

	// 4. DesignRoast (optional multi-round Sub(Roast)) + conditional DesignStepBack
	var designRoast *wf.Sub[DesignRoast, RoastInput, RoastResult]
	var designRoastR *wf.Sub[DesignRoastResearch, RoastInput, RoastResult]
	var dossierMerge *wf.Compute[DossierMerge, researchDossierOut]
	designRoastInput := func(c wf.Ctx) RoastInput {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		round := 1 + c.Count(designRoastRound)
		in := RoastInput{
			SinglePass:  pf.designMaxRoastRounds() <= 1,
			SkipJudging: pf.DesignSkipJudging,
			SingleJudge: pf.DesignSingleJudge,
			SingleScout: pf.DesignSingleScout,
			Mode:        ModeDesign,
			SpecPath:    plan.SpecPathString(),
			Worktree:    pf.WorktreePath,
			Base:        pf.BaseBranch,
			Iteration:   round,
			RoundCap:    pf.designMaxRoastRounds(),
			Cap:         pf.JudgeCap,
			MinSeverity: pf.MinSeverity,
			Goal:        strings.TrimSpace(c.Param(goalP)),
			NFR:         pf.NFR,
			Options:     wf.OptionsOf(c, opts),
		}
		if round >= 2 {
			prev := wf.ChildResult(c, designRoast)
			if !epicRequired && pf.ResearchMode != "" {
				prev = wf.ChildResult(c, designRoastR)
			}
			in.PrevSpecRecord = designSpecSnapshotRecord(round - 1)
			in.PriorConfirmed = filterMustFixFindings(prev.Report.Confirmed)
			in.PriorReport = prev.ReportMarkdown
			in.PriorPath = prev.ReportPath
			in.PriorLedger = prev.LedgerEntries
			in.PriorFindingLanes = prev.FindingLanes
		}
		return in
	}
	designRoast = wf.NewSub[DesignRoast](d, roastChild, designRoastInput).Labels("roast", "roast-design")
	designRoastGate := wf.NewCompute[DesignRoastGate](d, func(c wf.Ctx) (designRoastGateOut, error) {
		pf := wf.ComputedOf(c, preflight)
		round := 1 + c.Count(designRoastRound)
		r := wf.ChildResult(c, designRoast)
		var hasRefuted bool
		var refutedSummary string
		if !epicRequired && pf.ResearchMode != "" {
			r = wf.ChildResult(c, designRoastR)
			dm := wf.ComputedOf(c, dossierMerge)
			hasRefuted = dm.HasRefuted
			refutedSummary = dm.RefutedSummary
		}
		return buildDesignRoastGate(r, hasRefuted, refutedSummary, activeDesignPlan(c), round, pf.DesignStepBack, c.Count(designStepBackCount)), nil
	})
	designStepBack := newDesignStepBackAgent[DesignStepBack](d)

	// 5. DesignRefine (conditional, Agent, TierStrong) and interactive DesignGate
	feedbackObs := observeDesignFeedback()
	designFeedbackPrep := wf.NewCompute[DesignFeedbackPrep](d, func(c wf.Ctx) (designFeedbackOut, error) {
		return readDesignFeedback(c, feedbackObs)
	}).Observes(feedbackObs)
	designRefinePrep := wf.NewCompute[DesignRefinePrep](d, func(c wf.Ctx) (designRefinePrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		sbValid := c.Count(designStepBackCount) > 0 && c.Count(designStepBackDone) == c.Count(designStepBackCount)
		return buildDesignRefinePrep(
			activeDesignPlan(c),
			wf.ComputedOf(c, designRoastGate).Report,
			c.Count(designReviseCount),
			wf.ComputedOf(c, designFeedbackPrep).Feedback,
			1+c.Count(designRoastRound),
			pf.designMaxRoastRounds(),
			sbValid,
			wf.OutputOf(c, designStepBack),
		), nil
	})

	designExit := wf.NewCompute[DesignExit](d, func(c wf.Ctx) (designExitOut, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		interactive := isInteractiveDesign(pf.DesignMode, wf.OptionsOf(c, opts))
		visit := 1 + c.Count(designGateCount)
		out := designExitOut{
			Interactive: interactive,
			Visit:       visit,
			SpecPath:    plan.SpecPathString(),
		}
		if interactive {
			out.Brief = renderDesignGateBrief(plan, pf.WorktreePath, visit, activeTrimDisagreements(c)...)
		}
		return out, nil
	})
	designGateArt := wf.NewArtifact[string](designExit, "design-gate-brief", inRecords(DesignGateBriefPath))
	designGateEnum := wf.NewEnum(d, "design-gate-answer", DesignGateAnswers...)
	designGate := wf.NewGate[DesignGate, DesignGateAnswer](
		d,
		designGateQuestion,
		designGateEnum,
		wf.Reserved,
	).Presents(designGateArt)

	// 5b. Compiled Wave-0 Contract Skeleton (spw-ci98.7): ContractWavePrep -> [ContractTask -> ContractLand -> ContractWaveExit]
	contractWavePrep := wf.NewCompute[ContractWavePrep](d, func(c wf.Ctx) (contractWavePrepOut, error) {
		plan := activeDesignPlan(c)
		ct, _, _ := splitContractTask(plan, true)
		out := contractWavePrepOut{
			HasContract: ct != nil,
			SpecPath:    plan.SpecPathString(),
		}
		if ct != nil {
			out.ContractTaskID = ct.ID
		}
		return out, nil
	})
	contractTask := wf.NewSub[ContractTask](d, taskWorkerTyped, func(c wf.Ctx) TaskWorkerInput {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		ct, _, _ := splitContractTask(plan, true)
		if ct == nil {
			return TaskWorkerInput{}
		}
		paths := make([]string, len(ct.Paths))
		for i, p := range ct.Paths {
			paths[i] = p.String()
		}
		var dossier string
		if sp := plan.SpecPathString(); (epicRequired || pf.ResearchMode != "") && sp != "" {
			dossier = path.Join(path.Dir(sp), researchDossierFile)
		}
		return TaskWorkerInput{
			Mode:              WorkerModeTask,
			TaskID:            ct.ID,
			Slug:              c.Param(slugP),
			Title:             ct.Title,
			Goal:              ct.Goal,
			Paths:             paths,
			SpecPath:          plan.SpecPathString(),
			IntegrationTree:   pf.WorktreePath,
			IntegrationBranch: pf.IntegrationBr,
			BaseSHA:           pf.BaseCommit,
			SuiteCommand:      pf.SuiteCommand,
			BuildCommand:      pf.BuildCommand,
			ResearchDossier:   dossier,
			IsContractTask:    true,
		}
	}).Labels("code")
	contractLand := wf.NewSub[ContractLand](d, landTaskTyped, func(c wf.Ctx) LandTaskInput {
		res := wf.ChildResult(c, contractTask)
		return LandTaskInput{
			TaskID:            res.TaskID,
			Worktree:          res.Worktree,
			Branch:            res.Branch,
			Head:              res.Head,
			IntegrationTree:   res.IntegrationTree,
			IntegrationBranch: res.IntegrationBranch,
			SuiteCommand:      res.SuiteCommand,
			BuildCommand:      res.BuildCommand,
			IsContractTask:    true,
		}
	}).Labels("code")
	contractWaveExit := wf.NewCompute[ContractWaveExit](d, func(c wf.Ctx) (contractWaveExitOut, error) {
		plan := activeDesignPlan(c)
		twRes := wf.ChildResult(c, contractTask)
		ltRes := wf.ChildResult(c, contractLand)
		taskID := twRes.TaskID
		if taskID == "" {
			taskID = strings.TrimSpace(plan.ContractTaskID)
		}
		if ltRes.Landed {
			_, rem, _ := splitContractTask(plan, true)
			return contractWaveExitOut{
				Ran:                   true,
				TaskID:                taskID,
				Landed:                true,
				Head:                  ltRes.Head,
				ContractBuildVerified: ltRes.BuildVerified,
				RemainingTaskCount:    len(rem),
			}, nil
		}
		reason := strings.TrimSpace(ltRes.Reason)
		if reason == "" {
			reason = "contract task worker failed"
		}
		_, rem, blocked := splitContractTask(plan, false)
		dropped := make([]string, 0, len(blocked))
		for _, id := range blocked {
			dropped = append(dropped, fmt.Sprintf("%s [task-worker]: dropped (blocked by failed contract skeleton %s)", id, taskID))
		}
		return contractWaveExitOut{
			Ran:                true,
			TaskID:             taskID,
			Landed:             false,
			RemainingTaskCount: len(rem),
			FailedReason:       reason,
			DroppedTasks:       dropped,
		}, nil
	})

	// 5c. Independent Pre-Code Frozen SpecOracle (spw-ci98.5): SpecOraclePrep -> [SpecOracle -> SpecOracleFreeze]
	specOraclePorcelainObs := observeSpecOraclePorcelain()
	specOraclePrep := wf.NewCompute[SpecOraclePrep](d, func(c wf.Ctx) (specOraclePrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		o := wf.OptionsOf(c, opts)
		plan := activeDesignPlan(c)
		cw := wf.ComputedOf(c, contractWaveExit)
		enabled := !o.SkipSpecOracle && !pf.SkipSpecOracle && (!cw.Ran || cw.Landed)
		var cid string
		var buildVerified bool
		if cw.Ran && cw.Landed {
			cid = cw.TaskID
			buildVerified = cw.ContractBuildVerified
		}
		var prePorcelain []string
		if enabled {
			if pRes, pErr := wf.Observed(c, specOraclePorcelainObs); pErr == nil && pRes.Exit == 0 {
				prePorcelain = parsePorcelainLines(pRes.Stdout)
			}
		}
		return specOraclePrepOut{
			Enabled:               enabled,
			SpecPath:              plan.SpecPathString(),
			ContractTaskID:        cid,
			ContractBuildVerified: buildVerified,
			RequirementChecklist:  formatOracleRequirementChecklist(plan.RequirementChecklist),
			SuiteCommand:          pf.SuiteCommand,
			BuildCommand:          pf.BuildCommand,
			PrePorcelainLines:     prePorcelain,
		}, nil
	}).Observes(specOraclePorcelainObs)
	specOracle := wf.NewAgent[SpecOracle, SpecOracleOutput](d).
		Dispatch(wf.ModelTier(wf.TierStandard), wf.Writable(), wf.Shell(), wf.NoMCP()).
		Labels("code", "oracle")
	specOracleFreezeObs := observeSpecOracleFreeze()
	specOracleFreeze := wf.NewCompute[SpecOracleFreeze](d, func(c wf.Ctx) (specOracleFreezeOut, error) {
		pf := wf.ComputedOf(c, preflight)
		prep := wf.ComputedOf(c, specOraclePrep)
		res, err := wf.Observed(c, specOracleFreezeObs)
		return buildSpecOracleFreeze(wf.OutputOf(c, specOracle), prep.PrePorcelainLines, pf.WorktreePath, res, err), nil
	}).Observes(specOracleFreezeObs)

	// 6. SpecExplorePrep -> SpecExplore (when wave1Count >= 2) -> TaskGraph (wf.SpawnGraph)
	specExploreBundleObs := observeSpecExploreBundle()
	specExplorePrep := wf.NewCompute[SpecExplorePrep](d, func(c wf.Ctx) (specExplorePrepOut, error) {
		plan := activeDesignPlan(c)
		cw := wf.ComputedOf(c, contractWaveExit)
		_, remTasks, _ := splitContractTask(plan, !cw.Ran || cw.Landed)
		wave1Count := countWave1Tasks(remTasks)
		var res shell.Result
		var err error
		if wave1Count >= 2 {
			res, err = wf.Observed(c, specExploreBundleObs)
		}
		return decodeSpecExploreBundle(wave1Count, plan.SpecPathString(), res, err), nil
	}).Observes(specExploreBundleObs)
	specExplore := wf.NewAgent[SpecExplore, RoastExploreOut](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.NoMCP()).Labels("code", "explore")
	taskWorkerForkedDef := taskWorkerChild(withTaskWorkerFork("task-worker-forked", specExplore)).Def()

	taskGraph := wf.NewSpawnGraph[TaskGraph](d, func(c wf.Ctx) (wf.GraphSpec, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		cw := wf.ComputedOf(c, contractWaveExit)
		_, remTasks, _ := splitContractTask(plan, !cw.Ran || cw.Landed)
		remPlan := plan
		remPlan.Tasks = remTasks
		spec := buildInitialTaskGraph(remPlan, c.Param(slugP), pf.WorktreePath, pf.IntegrationBr, pf.BaseCommit, pf.SuiteCommand, pf.BuildCommand)
		attachResearchDossier(&spec, remPlan, epicRequired || pf.ResearchMode != "")
		if sof := wf.ComputedOf(c, specOracleFreeze); sof.OracleActive {
			attachOracleVisible(&spec, sof.VisibleDir, sof.VisibleManifest)
		}
		spec.Parallel = pf.Parallel
		return spec, nil
	}).
		Template("task-worker", taskWorkerDef).
		Template("task-worker-forked", taskWorkerForkedDef).
		Template("land-task", landTaskDef).
		Bounds(wf.GraphBounds{MaxNodes: 2*MaxTaskNodes + 20, MaxDepth: 2*MaxTaskDepth + 2, MaxExpandRounds: MaxTaskNodes + 4}).
		Parallel(16).
		OnSiblingFailure(wf.ContinueSiblings).
		OnNodeSettled(onTaskNodeSettled).
		Labels("code")

	taskGraphExit := wf.NewCompute[TaskGraphExit](d, func(c wf.Ctx) (taskGraphSummary, error) {
		s := summarizeTaskGraph(wf.GraphJoined(c, taskGraph))
		cw := wf.ComputedOf(c, contractWaveExit)
		if cw.Ran {
			if cw.Landed {
				s.Landed++
				s.LandedTaskIDs = append([]string{cw.TaskID}, s.LandedTaskIDs...)
			} else {
				s.Failed = append([]string{fmt.Sprintf("%s [contract-task]: %s", cw.TaskID, cw.FailedReason)}, s.Failed...)
				s.Dropped = append(slices.Clone(cw.DroppedTasks), s.Dropped...)
			}
		}
		return s, nil
	})

	// 6a. SpecOracleEval -> [SpecOracleAdjudicate -> SpecOracleAdjudicateRecord] -> PostOracleRoute
	specOracleEvalObs := observeSpecOracleEval("oracleEvalReqJson")
	specOracleEval := wf.NewCompute[SpecOracleEval](d, func(c wf.Ctx) (specOracleEvalOut, error) {
		res, err := wf.Observed(c, specOracleEvalObs)
		return decodeSpecOracleEval(res, err), nil
	}).Observes(specOracleEvalObs)
	specOracleAdjudicate := wf.NewAgent[SpecOracleAdjudicate, SpecOracleAdjudication](d).
		Dispatch(wf.ModelTier(wf.TierStrong), wf.Shell(), wf.NoMCP()).
		Labels("code", "oracle")
	specOracleAdjudicateRecord := wf.NewCompute[SpecOracleAdjudicateRecord](d, func(c wf.Ctx) (specOracleAdjudicateRecordOut, error) {
		return buildSpecOracleAdjudicateRecord(
			wf.OutputOf(c, specOracleAdjudicate),
			wf.ComputedOf(c, specOracleFreeze),
			wf.ComputedOf(c, specOracleEval),
		), nil
	})
	postOracleRoute := wf.NewCompute[PostOracleRoute](d, func(c wf.Ctx) (string, error) {
		o := wf.OptionsOf(c, opts)
		pf := wf.ComputedOf(c, preflight)
		if !o.SkipProductCritique && !pf.SkipProductCritique {
			return "critique", nil
		}
		if !o.SkipCodeRoast && !pf.SkipCodeRoast {
			return "test-audit", nil
		}
		if len(wf.ComputedOf(c, specOracleAdjudicateRecord).Findings) > 0 {
			return "fix-decision", nil
		}
		return "verify", nil
	})

	// 6b. Generic End-Product Quality Critique Loop (max 2 rounds):
	// ProductCritiquePrep -> ProductCritique (TierStrong, read-only on worktree) ->
	// ProductPolishPrep (cuts disposable polish worktree) -> ProductPolish (TierStandard, Writable, GitAuthority) ->
	// ProductPolishLand (merges verified commit into integration branch) ->
	// ProductPolishRemoveWT (removes clean polish worktree) -> ProductCritiquePrep.
	wf.NewEnum(d, "product-critique-mode", DepthQuick, DepthStandard, DepthDeep)
	var productCritique *wf.Agent[ProductCritique, ProductCritiqueOutput]
	var productPolish *wf.Agent[ProductPolish, ProductPolishOutput]
	critiqueReplayObs := observeCritiqueScenarioReplay("critiqueReplayReq")
	productCritiquePrep := wf.NewCompute[ProductCritiquePrep](d, func(c wf.Ctx) (productCritiquePrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		mode := RoastDepth(pf.ProductCritiqueMode)
		if mode != DepthQuick && mode != DepthStandard && mode != DepthDeep {
			mode = DefaultProductCritique
		}
		out := productCritiquePrepOut{
			Round:                fmt.Sprintf("%d", 1+c.Count(productCritiqueRound)),
			CritiqueMode:         mode,
			SpecPath:             plan.SpecPathString(),
			SuiteCommand:         pf.SuiteCommand,
			BuildCommand:         pf.BuildCommand,
			RequirementChecklist: formatRequirementChecklist(plan.RequirementChecklist),
		}
		if c.Count(productCritiqueRound) > 0 {
			priorCrit := wf.OutputOf(c, productCritique)
			out.PriorSummary = strings.TrimSpace(priorCrit.Summary)
			out.PriorDefects = formatProductDefects(priorCrit.Defects)
			out.PriorPolishSummary = strings.TrimSpace(wf.OutputOf(c, productPolish).Summary)
			if len(priorCrit.Scenarios) > 0 {
				rep := decodeCritiqueScenarioReplay(wf.Observed(c, critiqueReplayObs))
				out.ScenarioReplayReport = rep
				out.ScenarioReplaySummary = formatCritiqueReplaySummary(rep)
				if rep.ReplayUnavailable || !rep.Ran {
					out.ScenarioReplayFailed = len(priorCrit.Scenarios)
				} else {
					out.ScenarioReplayFailed = rep.Failed
				}
			}
		}
		return out, nil
	}).Observes(critiqueReplayObs)
	productCritique = wf.NewAgent[ProductCritique, ProductCritiqueOutput](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.Shell()).Labels("critique")
	productPolish = wf.NewAgent[ProductPolish, ProductPolishOutput](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Writable(), wf.Shell()).GitAuthority(GitAuthorityFor()).Labels("code", "polish")
	productCritiqueVerify := wf.NewAgent[ProductCritiqueVerify, ProductCritiqueOutput](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Shell()).Labels("critique")
	polishBaseObs := git.RevParse("{integrationWorktree}", "refs/heads/{integrationBr}")
	productPolishPrep := wf.NewCompute[ProductPolishPrep](d, func(c wf.Ctx) (productPolishPrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		crit := wf.OutputOf(c, productCritique)
		if v := wf.OutputOf(c, productCritiqueVerify); v.Verdict != "" {
			crit = v
		}
		baseSHA, err := wf.Observed(c, polishBaseObs)
		if err != nil {
			return productPolishPrepOut{}, err
		}
		baseSHA = strings.TrimSpace(baseSHA)
		if !isCommitID(baseSHA) {
			return productPolishPrepOut{}, fmt.Errorf("product polish base sha invalid: %q", baseSHA)
		}
		roundN := 1 + c.Count(productCritiqueRound)
		round := fmt.Sprintf("%d", roundN)
		slug := c.Param(slugP)
		polishWT := path.Join(".worktrees/super-auto", slug+"-polish-r"+round)
		polishBranch := topSkillBranchPrefix + slug + "-polish-r" + round
		namespaced := mergeCritiqueScenarios(crit.Scenarios, nil, CritiqueReplayReport{})
		scenariosJSON, hasPassing := serializeCritiqueScenarios(roundN, namespaced)
		return productPolishPrepOut{
			Round:               round,
			PolishWorktree:      polishWT,
			Workdir:             polishWT,
			PolishBranch:        polishBranch,
			BaseSHA:             baseSHA,
			SpecPath:            path.Join(polishWT, strings.TrimPrefix(plan.SpecPathString(), "./")),
			SuiteCommand:        pf.SuiteCommand,
			BuildCommand:        pf.BuildCommand,
			CritiqueSummary:     strings.TrimSpace(crit.Summary),
			DefectsSummary:      formatProductDefects(crit.Defects),
			Scenarios:           namespaced,
			ScenariosJSON:       scenariosJSON,
			CritiqueReplayReq:   buildCritiqueReplayReqJSON(pf.WorktreePath, crit.Scenarios),
			HasPassingScenarios: hasPassing,
		}, nil
	}).Observes(polishBaseObs)
	productPolishLand := wf.NewCompute[ProductPolishLand](d, func(c wf.Ctx) (productPolishLandOut, error) {
		pf := wf.ComputedOf(c, preflight)
		prep := wf.ComputedOf(c, productPolishPrep)
		out := wf.OutputOf(c, productPolish)
		return productPolishLandOut{
			Round:          prep.Round,
			Head:           out.Head,
			PolishWorktree: prep.PolishWorktree,
			Workdir:        pf.WorktreePath,
		}, nil
	})
	productPolishRemoveWT := wf.NewCompute[ProductPolishRemoveWT](d, func(wf.Ctx) (bool, error) { return true, nil })
	productCritiqueExit := wf.NewCompute[ProductCritiqueExit](d, func(c wf.Ctx) (productCritiqueExitOut, error) {
		pf := wf.ComputedOf(c, preflight)
		merged := mergeCritiqueScenarios(
			wf.OutputOf(c, productCritique).Scenarios,
			wf.OutputOf(c, productCritiqueVerify).Scenarios,
			wf.ComputedOf(c, productCritiquePrep).ScenarioReplayReport,
		)
		scenariosJSON, hasPassing := serializeCritiqueScenarios(1+c.Count(productCritiqueRound), merged)
		return productCritiqueExitOut{
			SkipCodeRoast:       wf.OptionsOf(c, opts).SkipCodeRoast || pf.SkipCodeRoast,
			HasOracleFindings:   len(wf.ComputedOf(c, specOracleAdjudicateRecord).Findings) > 0,
			Workdir:             pf.WorktreePath,
			Scenarios:           merged,
			ScenariosJSON:       scenariosJSON,
			HasPassingScenarios: hasPassing,
		}, nil
	})

	// 6c. Cheap-model (TierLight) test/CI diff integrity pre-screen before RoastCode.
	testDiffAuditObs := observeTestDiffAudit()
	testDiffAuditPrep := wf.NewCompute[TestDiffAuditPrep](d, func(c wf.Ctx) (testDiffAuditPrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		specPath := strings.TrimPrefix(plan.SpecPathString(), "./")
		if specPath != "" {
			specPath = path.Join(pf.WorktreePath, specPath)
		}
		res, err := wf.Observed(c, testDiffAuditObs)
		return decodeTestDiffAudit(specPath, res, err), nil
	}).Observes(testDiffAuditObs)
	testDiffAudit := wf.NewAgent[TestDiffAudit, TestDiffAuditOutput](d).Dispatch(wf.ModelTier(wf.TierLight), wf.NoMCP()).Labels("roast", "roast-code")

	// 7. RoastCode (Sub(Roast)) — state name "RoastCode" preserved for eval.py.
	var roastCode *wf.Sub[RoastCode, RoastInput, RoastResult]
	var fixPostRoute *wf.Compute[FixPostRoute, fixPostRouteOut]
	roastCode = wf.NewSub[RoastCode](d, roastChild, func(c wf.Ctx) RoastInput {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		round := 1 + c.Count(roastRound)
		prev := wf.ChildResult(c, roastCode)
		var prevHead string
		var priorConfirmed []ReportFinding
		if round >= 2 && isCommitID(prev.ReviewedHead) {
			prevHead = prev.ReviewedHead
			priorConfirmed = filterPriorConfirmed(prev.Report.Confirmed, wf.ComputedOf(c, fixPostRoute).UpheldLedgerIDs)
		}
		var testAuditSummary string
		if round == 1 {
			if ta := wf.OutputOf(c, testDiffAudit); !ta.Clean && len(ta.Findings) > 0 {
				testAuditSummary = formatTestAuditFindings(ta.Findings)
			}
		}
		return RoastInput{
			SkipJudging:       pf.CodeSkipJudging,
			SingleJudge:       pf.SingleJudge,
			SingleScout:       pf.SingleScout,
			Mode:              ModePR,
			SpecPath:          plan.SpecPathString(),
			Worktree:          pf.WorktreePath,
			Base:              pf.BaseBranch,
			Iteration:         round,
			PrevRoastHead:     prevHead,
			PriorConfirmed:    priorConfirmed,
			TestAuditSummary:  testAuditSummary,
			PriorReport:       prev.ReportMarkdown,
			PriorPath:         prev.ReportPath,
			PriorLedger:       prev.LedgerEntries,
			PriorFindingLanes: prev.FindingLanes,
			RoundCap:          pf.maxRoastRounds(),
			Cap:               pf.JudgeCap,
			MinSeverity:       pf.MinSeverity,
			NFR:               pf.NFR,
			Options:           wf.OptionsOf(c, opts),
		}
	}).Labels("roast", "roast-code")

	// 8. FixDecision (Compute)
	activeConfirmedFindings := func(c wf.Ctx, fixRoundIdx int) []ReportFinding {
		rr := wf.ChildResult(c, roastCode)
		if fixRoundIdx == 0 {
			return mergeConfirmedAndOracleFindings(rr.Report.Confirmed, wf.ComputedOf(c, specOracleAdjudicateRecord).Findings)
		}
		prevPost := wf.ComputedOf(c, fixPostRoute)
		return mergeRoastAndCarryOverFindings(rr.Report.Confirmed, prevPost.CarryOverFindings, prevPost.UpheldLedgerIDs)
	}
	fixHeadObs := git.RevParse("{integrationWorktree}", "HEAD")
	fixDecision := wf.NewCompute[FixDecision](d, func(c wf.Ctx) (fixDecisionOut, error) {
		pf := wf.ComputedOf(c, preflight)
		rr := wf.ChildResult(c, roastCode)
		round := 1 + c.Count(roastRound)
		fixesDone := c.Count(fixRound)
		combined := activeConfirmedFindings(c, fixesDone)
		baseSHA := rr.ReviewedBase
		if baseSHA == "" {
			baseSHA = pf.BaseCommit
		}
		reviewedHead := rr.ReviewedHead
		if reviewedHead == "" {
			if h, err := wf.Observed(c, fixHeadObs); err == nil && isCommitID(strings.TrimSpace(h)) {
				reviewedHead = strings.TrimSpace(h)
			}
		}
		headSHA := reviewedHead
		if headSHA == "" {
			headSHA = pf.BaseCommit
		}
		out := fixDecisionOut{
			Round:        round,
			ReviewedHead: headSHA,
			BaseSHA:      baseSHA,
			HeadSHA:      headSHA,
		}

		hasWork := false
		for _, f := range combined {
			if mustFixSeverity(string(f.Severity)) {
				hasWork = true
				break
			}
		}
		if !hasWork || fixesDone >= pf.maxRoastRounds() {
			out.Route = "verify"
			return out, nil
		}

		if pf.CodeStepBack && c.Count(stepBackCount) < 1+fixesDone {
			priorIDs := map[string]bool{}
			for _, e := range rr.LedgerEntries {
				if e.Round < round {
					priorIDs[e.ID] = true
				}
			}
			var recurring, remaining []string
			for _, f := range combined {
				if f.Severity != SeverityBlocking && f.Severity != SeverityShouldFix {
					continue
				}
				line := fmt.Sprintf("[%s] %s — %s", f.Severity, f.Location, f.Claim)
				if round >= 2 && f.LedgerID != "" && priorIDs[f.LedgerID] {
					recurring = append(recurring, line)
				} else {
					remaining = append(remaining, line)
				}
			}
			allFindings := append(recurring, remaining...)
			if len(allFindings) > 0 {
				out.Route = "step-back"
				out.Recurring = strings.Join(allFindings, "\n")
				groups, _ := assignFixGroups(combined, 1+fixesDone)
				out.FixTasksPlan = formatFixTasksPlan(groups)
				return out, nil
			}
		}

		out.Route = "fix"
		return out, nil
	}).Observes(fixHeadObs)

	// 9. StepBack (conditional max 2/run, Agent, TierStrong)
	stepBack := wf.NewAgent[StepBack, stepBackAdvice](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.NoMCP()).Labels("code")

	// 10. FixTasks (wf.SpawnGraph) -> FixTasksExit -> FixReproVerify -> DeclineJudge -> FixPostRoute
	fixTasks := wf.NewSpawnGraph[FixTasks](d, func(c wf.Ctx) (wf.GraphSpec, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		var sb stepBackAdvice
		if c.Count(stepBackCount) > 0 && c.Count(stepBackDone) == c.Count(stepBackCount) {
			sb = wf.OutputOf(c, stepBack)
		}
		fixesDone := c.Count(fixRound)
		var visDir, visManifest string
		if sof := wf.ComputedOf(c, specOracleFreeze); sof.OracleActive {
			visDir = sof.VisibleDir
			visManifest = sof.VisibleManifest
		}
		spec := groupFindingsIntoFixTasksWithOracle(
			activeConfirmedFindings(c, fixesDone),
			1+fixesDone,
			sb.Guidance,
			c.Param(slugP),
			plan.SpecPathString(),
			pf.WorktreePath,
			pf.IntegrationBr,
			pf.BaseCommit,
			pf.SuiteCommand,
			pf.BuildCommand,
			visDir,
			visManifest,
			sb.FixEfforts...,
		)
		spec.Parallel = pf.Parallel
		return spec, nil
	}).
		Template("task-worker", taskWorkerDef).
		Template("land-task", landTaskDef).
		Bounds(wf.GraphBounds{MaxNodes: 2 * MaxJudgeCap, MaxDepth: 2 * MaxJudgeCap, MaxExpandRounds: MaxJudgeCap + 2}).
		Parallel(16).
		OnSiblingFailure(wf.ContinueSiblings).
		OnNodeSettled(onTaskNodeSettled).
		Labels("code")

	fixTasksExit := wf.NewCompute[FixTasksExit](d, func(c wf.Ctx) (taskGraphSummary, error) {
		s := summarizeTaskGraph(wf.GraphJoined(c, fixTasks))
		pf := wf.ComputedOf(c, preflight)
		fd := wf.ComputedOf(c, fixDecision)
		s.ReproReqJSON = buildFixReproReqJSON(pf.WorktreePath, fd.ReviewedHead, activeConfirmedFindings(c, c.Count(fixRound)))
		return s, nil
	})

	fixReproVerifyObs := observeFixReproVerify()
	fixReproVerify := wf.NewCompute[FixReproVerify](d, func(c wf.Ctx) (FixReproVerifyOut, error) {
		round := 1 + c.Count(fixRound)
		reqJSON := wf.ComputedOf(c, fixTasksExit).ReproReqJSON
		if strings.TrimSpace(reqJSON) == "" {
			return decodeFixReproVerify(round, "", shell.Result{}, nil), nil
		}
		res, err := wf.Observed(c, fixReproVerifyObs)
		return decodeFixReproVerify(round, reqJSON, res, err), nil
	}).Observes(fixReproVerifyObs)

	declineJudgePrep := wf.NewCompute[DeclineJudgePrep](d, func(c wf.Ctx) (declineJudgePrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		ftSum := wf.ComputedOf(c, fixTasksExit)
		reproOut := wf.ComputedOf(c, fixReproVerify)
		fixesDone := c.Count(fixRound)
		items := buildDeclineJudgeItems(
			1+fixesDone,
			ftSum.Declined,
			activeConfirmedFindings(c, fixesDone),
			reproOut,
			pf.WorktreePath,
			plan.SpecPathString(),
			strings.TrimSpace(c.Param(goalP)),
			pf.NFR,
		)
		return declineJudgePrepOut{FixRound: 1 + fixesDone, Items: items}, nil
	})

	declineJudge := wf.NewMap[DeclineJudge, DeclineJudgeItem, string, DeclineJudgeResult](
		d,
		wf.FromCompute(declineJudgePrep, func(p declineJudgePrepOut) []DeclineJudgeItem { return p.Items }),
		declineJudgeItemKey,
		declineJudgeDef,
	).Labels("roast", "roast-code")
	declineJudge.OnSiblingFailure(wf.ContinueSiblings)

	postFixTipObs := git.RevParse("{integrationWorktree}", "HEAD")
	fixPostRoute = wf.NewCompute[FixPostRoute](d, func(c wf.Ctx) (fixPostRouteOut, error) {
		s := wf.ComputedOf(c, fixTasksExit)
		pf := wf.ComputedOf(c, preflight)
		fixesDone := c.Count(fixRound)
		out := evaluateFixRound(
			1+fixesDone,
			activeConfirmedFindings(c, fixesDone),
			s,
			wf.ComputedOf(c, fixReproVerify),
			wf.ComputedOf(c, declineJudgePrep),
			wf.Joined(c, declineJudge),
			wf.ComputedOf(c, fixPostRoute),
		)
		if 1+fixesDone >= pf.maxRoastRounds() {
			revHead := wf.ChildResult(c, roastCode).ReviewedHead
			postTip := ""
			if h, err := wf.Observed(c, postFixTipObs); err == nil {
				postTip = strings.TrimSpace(h)
			}
			if s.Landed > 0 && !pf.SkipCodeRoast && !wf.OptionsOf(c, opts).SkipCodeRoast &&
				isCommitID(revHead) && postTip != "" && postTip != revHead {
				out.Route = "final-roast"
				return out, nil
			}
			out.Route = "verify"
			return out, nil
		}
		out.Route = "re-roast"
		return out, nil
	}).Observes(postFixTipObs)

	finalFixRoast := wf.NewSub[FinalFixRoast](d, roastChild, func(c wf.Ctx) RoastInput {
		pf := wf.ComputedOf(c, preflight)
		prior := wf.ChildResult(c, roastCode)
		o := wf.OptionsOf(c, opts)
		o.Scouts = ScoutsSame // the final delta gets one regression scout
		return RoastInput{
			RegressionOnly: true,
			SkipJudging:    pf.CodeSkipJudging,
			SingleJudge:    pf.SingleJudge,
			Mode:           ModePR,
			SpecPath:       activeDesignPlan(c).SpecPathString(),
			Worktree:       pf.WorktreePath,
			Base:           prior.ReviewedHead,
			Target:         prior.ReviewedHead + ".." + pf.IntegrationBr,
			Iteration:      2 + c.Count(roastRound),
			PrevRoastHead:  prior.ReviewedHead,
			PriorConfirmed: filterPriorConfirmed(prior.Report.Confirmed, wf.ComputedOf(c, fixPostRoute).UpheldLedgerIDs),
			PriorReport:    prior.ReportMarkdown,
			PriorPath:      prior.ReportPath,
			PriorLedger:    prior.LedgerEntries,
			RoundCap:       pf.maxRoastRounds(),
			Cap:            pf.JudgeCap,
			MinSeverity:    pf.MinSeverity,
			NFR:            pf.NFR,
			Options:        o,
		}
	}).Labels("roast", "roast-code")

	expectedPassingCritiqueScenarios := func(c wf.Ctx) []CritiqueScenario {
		src := wf.ComputedOf(c, productCritiqueExit).Scenarios
		if len(src) == 0 {
			src = wf.ComputedOf(c, productPolishPrep).Scenarios
		}
		var out []CritiqueScenario
		for _, sc := range src {
			if sc.Status == "pass" {
				out = append(out, sc)
			}
		}
		return out
	}

	// 11. VerifyPrep -> VerifySuite (Detached Command) -> bounded VerifyRecover -> optional VerifyBuild at tip.
	var verifyPrep *wf.Compute[VerifyPrep, verifyPrepOut]
	verifyHeadObs := git.RevParse("{integrationWorktree}", "HEAD")
	verifyPrep = wf.NewCompute[VerifyPrep](d, func(c wf.Ctx) (verifyPrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		head := "unknown"
		if h, err := wf.Observed(c, verifyHeadObs); err == nil {
			if trimmed := strings.TrimSpace(h); isCommitID(trimmed) {
				head = trimmed
			}
		}
		preRecover := ""
		if c.Count(verifyRecoverCount) == 0 {
			if isCommitID(head) {
				preRecover = head
			}
		} else {
			preRecover = wf.ComputedOf(c, verifyPrep).PreRecoverHead
			if preRecover == "" {
				if finalHead := wf.ChildResult(c, finalFixRoast).ReviewedHead; isCommitID(finalHead) {
					preRecover = finalHead
				} else if rrHead := wf.ChildResult(c, roastCode).ReviewedHead; isCommitID(rrHead) {
					preRecover = rrHead
				}
			}
		}
		var finalOracleReq string
		if sof := wf.ComputedOf(c, specOracleFreeze); sof.OracleActive {
			waived := append(
				slices.Clone(wf.ComputedOf(c, specOracleAdjudicateRecord).WaivedCaseIDs),
				wf.ComputedOf(c, fixPostRoute).UpheldOracleCaseIDs...,
			)
			finalOracleReq = buildSpecOracleEvalReqJSON(sof, pf.WorktreePath, waived)
		}
		var finalCritiqueReq string
		if passing := expectedPassingCritiqueScenarios(c); len(passing) > 0 {
			finalCritiqueReq = buildCritiqueReplayReqJSON(pf.WorktreePath, passing)
		}
		return verifyPrepOut{
			VerifyAttempt:        1 + c.Count(verifyRecoverCount),
			VerifyHead:           head,
			PreRecoverHead:       preRecover,
			FinalOracleReqJSON:   finalOracleReq,
			FinalCritiqueReqJSON: finalCritiqueReq,
		}, nil
	}).Observes(verifyHeadObs)

	verifySuite := shell.Command[VerifySuite](d,
		shell.Run("bash", "-c", verifySuiteScript, "verify-suite", "{suite-command}", inRecords(SuiteReceiptFile)).
			In("{integrationWorktree}")).
		Key("verify-suite", "{run}", "{verifyAttempt}", "{verifyHead}").Idempotent().Detached(60 * time.Minute)

	suiteReceiptObs := ObserveSuiteReceiptFile("{integrationWorktree}", SuiteReceiptFile)
	baselineReceiptObs := ObserveSuiteReceiptFile("{integrationWorktree}", BaselineSuiteReceiptFile)

	verifyRecoverPrep := wf.NewCompute[VerifyRecoverPrep](d, func(c wf.Ctx) (verifyRecoverPrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		specPath := strings.TrimPrefix(plan.SpecPathString(), "./")
		if specPath != "" {
			specPath = path.Join(pf.WorktreePath, specPath)
		}
		sr := parseSuiteReceiptSummary(wf.Observed(c, suiteReceiptObs))
		failOut := strings.TrimSpace(sr.OutputTail)
		if failOut == "" {
			cmdOut := wf.CommandOutputOf(c, verifySuite)
			combined := strings.TrimSpace(cmdOut.Stdout)
			if se := strings.TrimSpace(cmdOut.Stderr); se != "" {
				if combined != "" {
					combined += "\n--- stderr ---\n" + se
				} else {
					combined = se
				}
			}
			failOut = truncateSuiteTail(combined, 8192)
		}
		if failOut == "" {
			failOut = "(verify suite exited non-zero with no captured output)"
		}
		var baseSummary string
		if br := parseSuiteReceiptSummary(wf.Observed(c, baselineReceiptObs)); br.Present {
			baseTip := br.Tip
			if baseTip == "" {
				baseTip = pf.BaseCommit
			}
			st := br.Status
			if st == "" {
				if br.Exit == 0 {
					st = "pass"
				} else {
					st = "fail"
				}
			}
			baseSummary = fmt.Sprintf("Baseline at %s: status=%s exit=%d", baseTip, st, br.Exit)
			if tail := truncateSuiteTail(strings.TrimSpace(br.OutputTail), 4096); tail != "" {
				baseSummary += "\n" + tail
			}
		}
		return verifyRecoverPrepOut{
			Attempt:         fmt.Sprintf("%d", 1+c.Count(verifyRecoverCount)),
			MaxAttempts:     fmt.Sprintf("%d", maxVerifyRecoverVisits),
			SpecPath:        specPath,
			SuiteCommand:    pf.SuiteCommand,
			BuildCommand:    pf.BuildCommand,
			BaseCommit:      pf.BaseCommit,
			FailureOutput:   failOut,
			BaselineSummary: baseSummary,
		}, nil
	}).Observes(suiteReceiptObs, baselineReceiptObs)

	verifyRecover := wf.NewAgent[VerifyRecover, VerifyRecoverOutput](d).
		Dispatch(wf.ModelTier(wf.TierStandard), wf.Writable(), wf.Shell(), wf.NoMCP()).
		GitAuthority(GitAuthorityFor()).
		Labels("code", "verify")

	const verifyBuildScript = `cmd=$(cat); if [ -n "$cmd" ]; then bash -c "$cmd"; fi`
	verifyBuild := shell.Command[VerifyBuild](d, shell.Run("bash", "-c", verifyBuildScript, "verify-build").WithStdin("{buildCmd}").In("{integrationWorktree}"))

	// 11b. FinalAcceptanceReplay (0-token deterministic tip replay of non-waived SpecOracle cases + passing CritiqueScenarios)
	summarizeOracleEval := func(eval specOracleEvalOut, adj SpecOracleAdjudication, upheldReasons map[string]string) (passed int, passedIDs, failedIDs, failed, waived, envBlocked, verifiedReqs []string) {
		judgmentByID := make(map[string]OracleCaseJudgment, len(adj.Judgments))
		for _, j := range adj.Judgments {
			judgmentByID[strings.TrimSpace(j.CaseID)] = j
		}
		for _, r := range eval.Results {
			j, hasJ := judgmentByID[r.ID]
			if hasJ && j.Verdict == OracleEnvBlocked {
				why := "adjudicated env-blocked"
				if strings.TrimSpace(j.Rationale) != "" {
					why = oneLine(j.Rationale)
				}
				envBlocked = append(envBlocked, fmt.Sprintf("%s (%s): %s — %s", r.ID, r.Tier, oneLine(r.Title), why))
				continue
			}
			upheldWhy, isUpheld := upheldReasons[r.ID]
			if r.SkippedWaived || isUpheld || (hasJ && j.Verdict == OracleTestWrong) {
				why := "adjudicated oracle-wrong"
				if isUpheld {
					why = "decline upheld by judge"
					if strings.TrimSpace(upheldWhy) != "" {
						why += ": " + oneLine(upheldWhy)
					}
				} else if hasJ && strings.TrimSpace(j.Rationale) != "" {
					why = oneLine(j.Rationale)
				}
				waived = append(waived, fmt.Sprintf("%s (%s): %s — %s", r.ID, r.Tier, oneLine(r.Title), why))
				continue
			}
			if r.Passed {
				passed++
				passedIDs = append(passedIDs, r.ID)
				verifiedReqs = append(verifiedReqs, r.RequirementIDs...)
			} else {
				failedIDs = append(failedIDs, r.ID)
				failed = append(failed, fmt.Sprintf("%s (%s): %s (exit %d)", r.ID, r.Tier, oneLine(r.Title), r.ExitCode))
			}
		}
		return passed, passedIDs, failedIDs, failed, waived, envBlocked, verifiedReqs
	}
	finalOracleEvalObs := observeSpecOracleEval("finalOracleReqJson")
	finalCritiqueReplayObs := observeCritiqueScenarioReplay("finalCritiqueReqJson")
	finalAcceptanceReplay := wf.NewCompute[FinalAcceptanceReplay](d, func(c wf.Ctx) (finalAcceptanceReplayOut, error) {
		var out finalAcceptanceReplayOut
		if sof := wf.ComputedOf(c, specOracleFreeze); sof.OracleActive {
			eval := decodeSpecOracleEval(wf.Observed(c, finalOracleEvalObs))
			out.OracleRan = eval.Ran
			out.OracleEvalUnavailable = eval.EvalUnavailable
			out.OracleUnavailableReason = eval.UnavailableReason
			out.OracleEvaluatedSHA = eval.EvaluatedSHA
			out.OracleIntegrityOK = eval.IntegrityOK
			out.OracleFinalEvalJSON = eval.EvalJSON
			out.OraclePassed, out.OraclePassedCaseIDs, out.OracleFailedCaseIDs, out.OracleFailed, out.OracleWaived, out.OracleEnvBlocked, out.OracleVerifiedReqs =
				summarizeOracleEval(eval, wf.OutputOf(c, specOracleAdjudicate), wf.ComputedOf(c, fixPostRoute).UpheldOracleReasons)
		}
		if len(expectedPassingCritiqueScenarios(c)) > 0 {
			rep := decodeCritiqueScenarioReplay(wf.Observed(c, finalCritiqueReplayObs))
			if rep.ReplayUnavailable || !rep.Ran {
				out.CritiqueReplayUnavailable = true
				out.CritiqueUnavailableReason = rep.UnavailableReason
			} else {
				out.CritiqueReplayRan = true
				out.CritiqueEvaluatedSHA = rep.EvaluatedSHA
				for _, r := range rep.Results {
					if r.PriorStatus != "pass" {
						continue
					}
					if r.Passed {
						out.CritiqueReplayPassed++
						out.CritiqueVerifiedReqs = append(out.CritiqueVerifiedReqs, r.RequirementIDs...)
					} else if r.TimedOut || r.ActualExit == 124 {
						out.CritiqueTimeouts = append(out.CritiqueTimeouts,
							fmt.Sprintf("%s: %s (timed out, exit 124)", r.ID, oneLine(r.Title)))
					} else {
						out.CritiqueRegressions = append(out.CritiqueRegressions,
							fmt.Sprintf("%s: %s (expected exit %d, got %d)", r.ID, oneLine(r.Title), r.ExpectedExit, r.ActualExit))
					}
				}
			}
		}
		return out, nil
	}).Observes(finalOracleEvalObs, finalCritiqueReplayObs)

	// 12. Assess (Compute — sw-tr6z.9)
	tipHeadObs := git.RevParse("{integrationWorktree}", "HEAD")
	headAncestorsObs := shell.Observe(shell.Run("git", "-C", "{integrationWorktree}", "rev-list", "--max-count=5000", "HEAD").In("."))
	recoverTestAuditObs := observeRecoverTestDiffAudit()
	statusSnapObs := fsx.ReadJSON[wf.RunStatus](inRecords(StatusSnapshotPath), "")

	var assess *wf.Compute[Assess, ReportDocument]
	var reportArt wf.Artifact[string]
	assess = wf.NewCompute[Assess](d, func(c wf.Ctx) (ReportDocument, error) {
		pf := wf.ComputedOf(c, preflight)
		o := wf.OptionsOf(c, opts)
		plan := activeDesignPlan(c)

		tipSHA := pf.BaseCommit
		if h, err := wf.Observed(c, tipHeadObs); err == nil && strings.TrimSpace(h) != "" {
			tipSHA = strings.TrimSpace(h)
		}

		suiteRan := c.Count(verifyRan) > 0
		suiteGreen := suiteRan && c.Count(verifyPassed) > 0 && c.Count(verifyFailed) == 0 && c.Count(verifyInvalid) == 0 && !wf.EdgeOutcome(c).Failed()
		buildConfigured := pf.BuildCommand != ""
		buildGreen := suiteGreen && (!buildConfigured || c.Count(buildFailed) == 0)
		var suiteErr string
		if !suiteGreen {
			switch {
			case c.Count(verifyInvalid) > 0:
				suiteErr = "verify suite measurement invalid (dirty worktree or identity drift)"
			case c.Count(verifyFailed) > 0:
				suiteErr = "verify suite exited non-zero"
			case wf.EdgeOutcome(c).Failed():
				suiteErr = "status snapshot failed"
			default:
				suiteErr = "verify suite skipped or failed"
			}
		} else if buildConfigured && c.Count(buildFailed) > 0 {
			suiteErr = "build failed at branch tip"
		}

		var verifyRecoverCommits int
		var verifyRecoverTamper []string
		if c.Count(verifyRecoverCount) > 0 {
			recAudit := decodeRecoverTestDiffAudit(wf.Observed(c, recoverTestAuditObs))
			verifyRecoverCommits = recAudit.RecoverCommits
			verifyRecoverTamper = recAudit.TamperReasons
		}

		suiteRec := parseSuiteReceiptSummary(wf.Observed(c, suiteReceiptObs))
		suiteDurationMs := suiteRec.DurationMs
		suiteSlow := suiteDurationMs > SuiteSlowThresholdMs

		baseRec := parseSuiteReceiptSummary(wf.Observed(c, baselineReceiptObs))
		var baselineStatus, baselineSHA string
		if baseRec.Present {
			baselineStatus = baseRec.Status
			if baselineStatus == "" {
				if baseRec.Exit == 0 {
					baselineStatus = "pass"
				} else {
					baselineStatus = "fail"
				}
			}
			baselineSHA = baseRec.Tip
			if baselineSHA == "" {
				baselineSHA = pf.BaseCommit
			}
		}

		ancestorsSet := map[string]bool{}
		if isCommitID(tipSHA) {
			ancestorsSet[tipSHA] = true
		}
		if ar, err := wf.Observed(c, headAncestorsObs); err == nil && ar.Exit == 0 {
			for _, sha := range strings.Fields(ar.Stdout) {
				ancestorsSet[sha] = true
			}
		}

		rr := wf.ChildResult(c, roastCode)
		final := wf.ChildResult(c, finalFixRoast)
		roastRan := rr.Verdict != ""
		roastDegraded := rr.Verdict == Degraded
		roastDegradedWhy := rr.DegradedReason
		reviewedSHA := rr.ReviewedHead
		if final.Verdict != "" && final.Verdict != Degraded {
			roastRan = true
			reviewedSHA = final.ReviewedHead
		}
		reviewedAncestor := isCommitID(reviewedSHA) && ancestorsSet[reviewedSHA]

		tgSum := wf.ComputedOf(c, taskGraphExit)
		if cw := wf.ComputedOf(c, contractWaveExit); cw.Ran && !cw.Landed && len(tgSum.Failed) == 0 && len(tgSum.Dropped) == 0 {
			tgSum.Failed = append(tgSum.Failed, fmt.Sprintf("%s [contract-task]: %s", cw.TaskID, cw.FailedReason))
			tgSum.Dropped = append(tgSum.Dropped, cw.DroppedTasks...)
		}
		ftSum := wf.ComputedOf(c, fixTasksExit)
		fpr := wf.ComputedOf(c, fixPostRoute)

		totalFixes := c.Count(fixRound)
		fixRanAfterLastRoast := totalFixes > c.Count(roastRound)
		if totalFixes > 0 && fpr.Round < totalFixes {
			// Fallback if FixPostRoute failed before computing round totalFixes.
			fpr = evaluateFixRound(
				totalFixes,
				activeConfirmedFindings(c, totalFixes-1),
				ftSum,
				wf.ComputedOf(c, fixReproVerify),
				wf.ComputedOf(c, declineJudgePrep),
				wf.Joined(c, declineJudge),
				fpr,
			)
		}

		var candidateOpen []ReportFinding
		var addressedBlocking, addressedShouldFix int
		if fixRanAfterLastRoast {
			addressedBlocking = fpr.AddressedBlocking
			addressedShouldFix = fpr.AddressedShouldFix
		}
		reproVerifiedCount := fpr.ReproVerified
		reproStillFailingCount := fpr.ReproStillFailing
		declinesUpheldCount := fpr.DeclinesUpheld
		declinesOverturnedCount := fpr.DeclinesOverturned

		switch {
		case totalFixes == 0:
			candidateOpen = mergeConfirmedAndOracleFindings(rr.Report.Confirmed, wf.ComputedOf(c, specOracleAdjudicateRecord).Findings)
		case fixRanAfterLastRoast:
			candidateOpen = slices.Concat(fpr.CarryOverFindings, final.Report.Confirmed)
		default:
			candidateOpen = slices.Concat(
				mergeRoastAndCarryOverFindings(rr.Report.Confirmed, fpr.CarryOverFindings, fpr.UpheldLedgerIDs),
				final.Report.Confirmed,
			)
		}

		far := wf.ComputedOf(c, finalAcceptanceReplay)
		sof := wf.ComputedOf(c, specOracleFreeze)
		sop := wf.ComputedOf(c, specOraclePrep)
		postEval := wf.ComputedOf(c, specOracleEval)

		var oracleRan, oracleIntegrityOK, oracleUnavailable bool
		var oracleDisableReason, oracleUnavailableWhy string
		var oraclePassed int
		var oracleFailed, oracleWaived, oracleEnvBlocked, oracleVerifiedReqs []string
		tipOraclePassedSet := map[string]bool{}

		if sof.OracleActive {
			oracleRan = true
			tampered := (postEval.Ran && !postEval.IntegrityOK) || (far.OracleRan && !far.OracleIntegrityOK)
			if tampered {
				oracleIntegrityOK = false
			} else {
				oracleIntegrityOK = true
				if far.OracleRan && !far.OracleEvalUnavailable && far.OracleEvaluatedSHA == tipSHA {
					oraclePassed = far.OraclePassed
					oracleFailed = far.OracleFailed
					oracleWaived = far.OracleWaived
					oracleEnvBlocked = far.OracleEnvBlocked
					oracleVerifiedReqs = far.OracleVerifiedReqs
					for _, id := range far.OraclePassedCaseIDs {
						tipOraclePassedSet[id] = true
					}
				} else {
					oracleUnavailable = true
					switch {
					case far.OracleUnavailableReason != "":
						oracleUnavailableWhy = far.OracleUnavailableReason
					case !suiteGreen:
						oracleUnavailableWhy = "final replay skipped because suite or build did not pass at branch tip"
					case far.OracleEvaluatedSHA != "" && far.OracleEvaluatedSHA != tipSHA:
						oracleUnavailableWhy = fmt.Sprintf("final replay evaluated %s instead of tip %s", shortSHA(far.OracleEvaluatedSHA), shortSHA(tipSHA))
					default:
						oracleUnavailableWhy = "final acceptance replay did not run at branch tip"
					}
					if postEval.Ran {
						_, _, _, _, _, oracleEnvBlocked, _ = summarizeOracleEval(postEval, wf.OutputOf(c, specOracleAdjudicate), fpr.UpheldOracleReasons)
					}
				}
			}
		} else if sop.Enabled {
			oracleDisableReason = strings.TrimSpace(sof.DisableReason)
			if oracleDisableReason == "" {
				oracleDisableReason = "spec oracle did not complete before task execution"
			}
		}

		// Reconcile open findings against tip SpecOracle replay and deduplicate by LedgerID.
		var open []ReportFinding
		openByID := make(map[string]int)
		for _, cf := range candidateOpen {
			if !mustFixSeverity(string(cf.Severity)) {
				continue
			}
			if oc := strings.TrimSpace(cf.OracleCaseID); oc != "" && tipOraclePassedSet[oc] {
				if strings.Contains(cf.Claim, "(repro still failing at tip") && reproStillFailingCount > 0 {
					reproStillFailingCount--
				}
				if cf.Severity == SeverityBlocking {
					addressedBlocking++
				} else {
					addressedShouldFix++
				}
				continue
			}
			if cf.LedgerID != "" {
				if index, exists := openByID[cf.LedgerID]; exists {
					if cf.Severity == SeverityBlocking && open[index].Severity == SeverityShouldFix {
						open[index] = cf
					}
					continue
				}
				openByID[cf.LedgerID] = len(open)
			}
			open = append(open, cf)
		}

		var openBlocking, openShouldFix []ReportFinding
		for _, cf := range open {
			if cf.Severity == SeverityBlocking {
				openBlocking = append(openBlocking, cf)
			} else {
				openShouldFix = append(openShouldFix, cf)
			}
		}

		fixFailed := ftSum.Failed
		fixDropped := ftSum.Dropped
		fixConflicts := ftSum.Conflicts
		if fpr.Round > 0 {
			fixFailed = fpr.AccumFailed
			fixDropped = fpr.AccumDropped
			fixConflicts = fpr.AccumConflicts
		}

		var conflicts []ReportedConflict
		if p := wf.OutputOf(c, design); p.RequirementConflict != nil {
			conflicts = append(conflicts, ReportedConflict{Source: "Design", Conflict: *p.RequirementConflict})
		}
		if dsb := wf.OutputOf(c, designStepBack); dsb.RequirementConflict != nil {
			conflicts = append(conflicts, ReportedConflict{Source: "DesignStepBack", Conflict: *dsb.RequirementConflict})
		}
		if p := wf.OutputOf(c, designRefine); p.RequirementConflict != nil {
			conflicts = append(conflicts, ReportedConflict{Source: "DesignRefine", Conflict: *p.RequirementConflict})
		}
		if sb := wf.OutputOf(c, stepBack); sb.RequirementConflict != nil {
			conflicts = append(conflicts, ReportedConflict{Source: "StepBack", Conflict: *sb.RequirementConflict})
		}
		if ctRes := wf.ChildResult(c, contractTask); ctRes.RequirementConflict != nil {
			src := ctRes.TaskID
			if src == "" {
				src = "ContractTask"
			}
			conflicts = append(conflicts, ReportedConflict{Source: src, Conflict: *ctRes.RequirementConflict})
		}
		conflicts = append(conflicts, tgSum.Conflicts...)
		conflicts = append(conflicts, fixConflicts...)

		statusReadable := false
		var statusErr string
		var degraded []wf.DegradedData
		if rs, err := wf.Observed(c, statusSnapObs); err != nil {
			statusErr = err.Error()
		} else {
			statusReadable = true
			degraded = rs.Degraded
		}

		if len(conflicts) > 0 && c.Count(verifyRan) == 0 {
			suiteGreen = false
			suiteErr = "skipped due to requirement conflict"
		}

		productCritiqueRan := c.Count(productCritiquePassed) > 0 || c.Count(productCritiqueCapped) > 0 || c.Count(productCritiqueFailed) > 0 || c.Count(productPolishFailed) > 0
		productCritiquePassedOK := c.Count(productCritiquePassed) > 0
		productCritiqueReason := ""
		latestCrit := wf.OutputOf(c, productCritique)
		if v := wf.OutputOf(c, productCritiqueVerify); v.Verdict != "" {
			latestCrit = v
		}
		if productCritiqueRan && !productCritiquePassedOK {
			switch {
			case c.Count(productCritiqueCapped) > 0:
				productCritiqueReason = "product critique reached round cap (2) without an independent confirming pass after polish"
			case c.Count(productPolishFailed) > 0:
				productCritiqueReason = "product polish failed or was blocked before completing revisions"
			default:
				productCritiqueReason = "product critique failed or was blocked without confirming product readiness"
			}
			critBlocking, critShouldFix := productDefectsToFindings(latestCrit.Defects)
			openBlocking = append(openBlocking, critBlocking...)
			openShouldFix = append(openShouldFix, critShouldFix...)
		}

		var critiqueReplayUnavailable bool
		var critiqueReplayUnavailableWhy string
		if len(expectedPassingCritiqueScenarios(c)) > 0 {
			if !far.CritiqueReplayRan || far.CritiqueReplayUnavailable || far.CritiqueEvaluatedSHA != tipSHA {
				critiqueReplayUnavailable = true
				switch {
				case far.CritiqueUnavailableReason != "":
					critiqueReplayUnavailableWhy = far.CritiqueUnavailableReason
				case !suiteGreen:
					critiqueReplayUnavailableWhy = "final scenario replay skipped because suite or build did not pass at branch tip"
				case far.CritiqueEvaluatedSHA != "" && far.CritiqueEvaluatedSHA != tipSHA:
					critiqueReplayUnavailableWhy = fmt.Sprintf("final scenario replay evaluated %s instead of tip %s", shortSHA(far.CritiqueEvaluatedSHA), shortSHA(tipSHA))
				default:
					critiqueReplayUnavailableWhy = "final scenario replay did not run at branch tip"
				}
			}
		}

		activeReqs := cleanRequirementChecklist(plan.RequirementChecklist)
		droppedReqs := diffRequirementChecklist(wf.OutputOf(c, design).RequirementChecklist, activeReqs)
		var unverifiedReqs []string
		if productCritiqueRan {
			unverifiedReqs = cleanRequirementChecklist(latestCrit.UnverifiedRequirements)
		}

		reportRef := wf.RefOf(c, reportArt)
		recordsDir := filepath.Dir(reportRef.Path)

		facts := ReadinessFacts{
			Slug:                         c.Param(slugP),
			Goal:                         c.Param(goalP),
			Summary:                      plan.Summary,
			Branch:                       pf.IntegrationBr,
			BaseBranch:                   pf.BaseBranch,
			Worktree:                     pf.WorktreePath,
			TipSHA:                       tipSHA,
			RecordsDir:                   recordsDir,
			BeadOrEpicID:                 pf.BeadOrEpicID,
			SuiteGreen:                   suiteGreen,
			BuildConfigured:              buildConfigured,
			BuildGreen:                   buildGreen,
			SuiteError:                   suiteErr,
			SuiteDurationMs:              suiteDurationMs,
			SuiteSlow:                    suiteSlow,
			VerifyRecoverVisits:          c.Count(verifyRecoverCount),
			VerifyRecoverCommits:         verifyRecoverCommits,
			VerifyRecoverTestTamper:      verifyRecoverTamper,
			BaselineSuiteStatus:          baselineStatus,
			BaselineSuiteSHA:             baselineSHA,
			SuitePreExistingOnly:         c.Count(verifyPreExisting) > 0,
			SkipCodeRoast:                o.SkipCodeRoast || pf.SkipCodeRoast,
			RoastRan:                     roastRan,
			ReviewedSHA:                  reviewedSHA,
			ReviewedAncestor:             reviewedAncestor,
			RoastDegraded:                roastDegraded,
			RoastDegradedWhy:             roastDegradedWhy,
			SkipProductCritique:          o.SkipProductCritique || pf.SkipProductCritique,
			ProductCritiqueRan:           productCritiqueRan,
			ProductCritiquePassed:        productCritiquePassedOK,
			ProductCritiqueReason:        productCritiqueReason,
			CritiqueReplayUnavailable:    critiqueReplayUnavailable,
			CritiqueReplayUnavailableWhy: critiqueReplayUnavailableWhy,
			CritiqueScenarioRegressions:  far.CritiqueRegressions,
			CritiqueScenarioTimeouts:     far.CritiqueTimeouts,
			ScenarioVerifiedRequirements: far.CritiqueVerifiedReqs,
			SpecOracleRan:                oracleRan,
			SpecOracleDisableReason:      oracleDisableReason,
			SpecOracleIntegrityOK:        oracleIntegrityOK,
			SpecOracleUnavailable:        oracleUnavailable,
			SpecOracleUnavailableWhy:     oracleUnavailableWhy,
			SpecOraclePassed:             oraclePassed,
			SpecOracleFailed:             oracleFailed,
			SpecOracleWaived:             oracleWaived,
			SpecOracleEnvBlocked:         oracleEnvBlocked,
			OracleVerifiedRequirements:   oracleVerifiedReqs,
			OpenBlocking:                 openBlocking,
			OpenShouldFix:                openShouldFix,
			AddressedBlockingCount:       addressedBlocking,
			AddressedShouldFixCount:      addressedShouldFix,
			ReproVerifiedCount:           reproVerifiedCount,
			ReproStillFailingCount:       reproStillFailingCount,
			DeclinesUpheldCount:          declinesUpheldCount,
			DeclinesOverturnedCount:      declinesOverturnedCount,
			NitCount:                     len(rr.Report.Nits) + len(final.Report.Nits),
			PanelGaps:                    slices.Concat(rr.PanelGaps, final.PanelGaps),
			TaskGraphFailed:              tgSum.Failed,
			TaskGraphDropped:             tgSum.Dropped,
			FixTasksFailed:               fixFailed,
			FixTasksDropped:              fixDropped,
			RequirementConflicts:         conflicts,
			RequirementChecklist:         activeReqs,
			DroppedRequirements:          droppedReqs,
			UnverifiedRequirements:       unverifiedReqs,
			StatusReadable:               statusReadable,
			StatusReadError:              statusErr,
			Degraded:                     degraded,
		}
		assessment := ComputeAssessment(facts)
		return RenderReport(facts, assessment), nil
	}).Observes(tipHeadObs, headAncestorsObs, recoverTestAuditObs, statusSnapObs, suiteReceiptObs, baselineReceiptObs)
	reportArt = wf.NewArtifact[string](assess, "report.md", inRecords(ReportPath))

	// 13. Finish (Sub(Finish)) — state name "Finish" preserved for eval.py.
	finish := wf.NewSub[Finish](d, finishChild, func(c wf.Ctx) FinishInput {
		pf := wf.ComputedOf(c, preflight)
		doc := wf.ComputedOf(c, assess)
		return FinishInput{
			Assessment:   doc.Assessment,
			ReportPath:   inRecords(ReportPath),
			HandoffMsg:   doc.HandoffMsg,
			Branch:       pf.IntegrationBr,
			BaseBranch:   pf.BaseBranch,
			BeadOrEpicID: pf.BeadOrEpicID,
			WorktreePath: pf.WorktreePath,
			Tip:          doc.Assessment.TipSHA,
			Options:      wf.OptionsOf(c, opts),
		}
	})

	done := wf.NewTerminal[Done](d, wf.Success)
	done.PartialWhen(func(c wf.Ctx) bool {
		return wf.ComputedOf(c, assess).Assessment.Outcome == wf.Partial
	})
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)

	// ---- Stage transitions & effects ----

	// Preflight -> Workspace (optional bd.UpdateStatus when bead-id or epic provided)
	pfToWtPlain := preflight.To(workspace, "no bead-id provided")
	pfToWtBD := preflight.To(workspace, "mark bead in-progress").Optional().With(
		bd.UpdateStatus(wf.KeyOf("mark-in-progress", "{beadOrEpicId}"), "{beadOrEpicId}", bd.InProgress),
	)
	preflight.Route(func(pf preflightInfo, _ wf.Ctx) wf.Edge[Preflight] {
		if pf.BeadOrEpicID != "" {
			return pfToWtBD
		}
		return pfToWtPlain
	}, pfToWtPlain, pfToWtBD)
	preflight.Retry(wf.Attempts(1, preflight.To(stopHard, "preflight failed").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, preflight.To(stopHard, "preflight unavailable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, preflight.To(stopHard, "preflight blocked").Ends(endsEnvironment)))

	// Workspace -> (optional BaselineSuite) -> Design (or ResearchTriage for the triage and hybrid arms)
	if epicRequired {
		wsToDesign := workspace.To(design, "worktree ready").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		)
		wsToBaseline := workspace.To(baselineSuite, "worktree ready: capture baseline suite").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		)
		workspace.Route(func(_ BaseRecord, c wf.Ctx) wf.Edge[Workspace] {
			pf := wf.ComputedOf(c, preflight)
			if pf.BaselineSuite && strings.TrimSpace(pf.SuiteCommand) != "" {
				return wsToBaseline
			}
			return wsToDesign
		}, wsToDesign, wsToBaseline)
		bsToDesign := baselineSuite.To(design, "baseline suite captured")
		baselineSuite.Route(func(_ wf.RunResult, _ wf.Ctx) wf.Edge[BaselineSuite] {
			return bsToDesign
		}, bsToDesign)
		baselineSuite.Retry(wf.Attempts(1, bsToDesign).OnClass(wf.Blocked, bsToDesign).OnClass(wf.Unavailable, bsToDesign))
	} else {
		research := addResearchTriage(d, preflight, goalP, nfrP, slugP, design)
		designRoastR, dossierMerge = addResearchRoast(d, roastChild, preflight, research, designRoastRound, designRoastInput, designExit, designRoastGate)
		wsToDesign := workspace.To(design, "worktree ready").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		)
		wsToTriage := workspace.To(research.triage, "worktree ready: research triage").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		)
		wsToBaseline := workspace.To(baselineSuite, "worktree ready: capture baseline suite").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		)
		workspace.Route(func(_ BaseRecord, c wf.Ctx) wf.Edge[Workspace] {
			pf := wf.ComputedOf(c, preflight)
			if pf.BaselineSuite && strings.TrimSpace(pf.SuiteCommand) != "" {
				return wsToBaseline
			}
			if ResearchMode(pf.ResearchMode).triages() {
				return wsToTriage
			}
			return wsToDesign
		}, wsToDesign, wsToTriage, wsToBaseline)
		baselineSuiteRoute := wf.NewCompute[BaselineSuiteRoute](d, func(c wf.Ctx) (bool, error) {
			return ResearchMode(wf.ComputedOf(c, preflight).ResearchMode).triages(), nil
		})
		bsToRoute := baselineSuite.To(baselineSuiteRoute, "baseline suite captured")
		baselineSuite.Route(func(_ wf.RunResult, _ wf.Ctx) wf.Edge[BaselineSuite] {
			return bsToRoute
		}, bsToRoute)
		baselineSuite.Retry(wf.Attempts(1, baselineSuite.To(baselineSuiteRoute, "baseline suite failed: proceed")).
			OnClass(wf.Blocked, baselineSuite.To(baselineSuiteRoute, "baseline suite blocked: proceed")).
			OnClass(wf.Unavailable, baselineSuite.To(baselineSuiteRoute, "baseline suite unavailable: proceed")))
		bsrToDesign := baselineSuiteRoute.To(design, "baseline suite complete")
		bsrToTriage := baselineSuiteRoute.To(research.triage, "baseline suite complete: research triage")
		baselineSuiteRoute.Route(func(triages bool, _ wf.Ctx) wf.Edge[BaselineSuiteRoute] {
			if triages {
				return bsrToTriage
			}
			return bsrToDesign
		}, bsrToDesign, bsrToTriage)
	}
	workspace.Retry(wf.Attempts(1, workspace.To(stopHard, "workspace setup failed").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, workspace.To(stopHard, "workspace unavailable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, workspace.To(stopHard, "workspace blocked").Ends(endsEnvironment)))

	statusSnapEff := func() wf.Effect {
		return wf.StatusSnapshot(wf.KeyWith("status-snapshot", wf.Template("{slug}"), wf.Template("{run}")), "{records}/"+StatusSnapshotPath, true)
	}
	writeRecordEffect := func(keyName, recPath, tmplField string) wf.Effect {
		return shell.Effect(
			wf.KeyWith(keyName, wf.Template("{slug}"), wf.Template("{run}")),
			shell.RunWith("bash", "-c", atomicWriteRecordScript, keyName, effectRecordPath(recPath)).WithStdinTemplate(wf.Template("{"+tmplField+"}")),
		)
	}

	// Design
	design.Spec(
		tieredPromptTemplate(
			stateOf(d, "Design"),
			SkillPrompt("super-design/design-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("WORKSPACE", "{integrationWorktree}"),
			wf.BoundBranch("BASE_BRANCH", "{base}"),
			wf.BoundPath("SPECS_DIR", "{integrationWorktree}/docs/superpowers/specs/{slug}"),
			researchDossierInput(preflight),
			wf.ModelClass(),
		).Section("initial"),
		wf.Attempts(3, design.To(stopHard, "design exhausted").Ends(endsStalled)).
			OnClass(wf.Blocked, design.To(stopHard, "design blocked").Ends(endsStalled)),
		designPlanCheck(),
	)
	dToConflict := design.To(assess, "requirement conflict in design").Optional().With(statusSnapEff())
	dToTrim := design.To(designTrimPrep, "design reverse-coverage check")
	design.Route(func(p DesignPlan, _ wf.Ctx) wf.Edge[Design] {
		if p.RequirementConflict != nil {
			return dToConflict
		}
		return dToTrim
	}, dToConflict, dToTrim)

	// DesignTrimPrep -> DesignTrim -> DesignTrimRoute -> (DesignRoast | DesignExit)
	designTrimPrep.Then(designTrimPrep.To(designTrim, "design trim inputs ready").With(designTrimVisit.Inc()))
	designTrim.Spec(
		tieredPromptTemplate(
			stateOf(d, "DesignTrim"),
			SkillPrompt("super-design/design-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("WORKSPACE", "{integrationWorktree}"),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.BoundPath("TRIM_SPEC_PATH", inRecords(DesignTrimSpecPath)),
			wf.BoundPath("TRIM_SPEC_TARGET", "{trimSpecPath}"),
			wf.As("PRIOR_PLAN", wf.OutField(designTrimPrep, "priorPlan")),
			researchDossierInput(preflight),
		).Section("trim"),
		wf.Attempts(1, designTrim.To(designTrimRoute, "design trim exhausted: continue with prior plan")).
			OnClass(wf.Blocked, designTrim.To(designTrimRoute, "design trim blocked: continue with prior plan")).
			OnClass(wf.Unavailable, designTrim.To(designTrimRoute, "design trim unavailable: continue with prior plan")),
		designTrimCheck(designTrimPrep),
	)
	designTrim.ThenTo(designTrimPromote, "design trim accepted: promote revised spec")
	dtpPromote := designTrimPromote.To(designTrimRoute, "design trim completed: versioned spec committed").With(
		designTrimApplied.Inc(),
		copyTrimSpecEffect(),
		commitTrimSpecEffect(),
	)
	dtpKeep := designTrimPromote.To(designTrimRoute, "design trim completed: spec unchanged").With(
		designTrimApplied.Inc(),
	)
	designTrimPromote.Route(func(p designTrimPromoteOut, _ wf.Ctx) wf.Edge[DesignTrimPromote] {
		if p.PromoteSpec {
			return dtpPromote
		}
		return dtpKeep
	}, dtpPromote, dtpKeep)
	designTrimPromote.Retry(wf.Attempts(1, designTrimPromote.To(designTrimRoute, "design trim spec promote failed: continue with prior plan").With(cleanupTrimSpecEffect())).
		OnClass(wf.Unavailable, designTrimPromote.To(designTrimRoute, "design trim spec promote unavailable: continue with prior plan").With(cleanupTrimSpecEffect())).
		OnClass(wf.Blocked, designTrimPromote.To(designTrimRoute, "design trim spec promote blocked: continue with prior plan").With(cleanupTrimSpecEffect())))

	dtToRoast := designTrimRoute.To(designRoast, "design roast")
	dtToExit := designTrimRoute.To(designExit, "skip design roast: check design gate")
	if epicRequired {
		designTrimRoute.Route(func(runRoast bool, _ wf.Ctx) wf.Edge[DesignTrimRoute] {
			if runRoast {
				return dtToRoast
			}
			return dtToExit
		}, dtToRoast, dtToExit)
	} else {
		dtToRoastR := designTrimRoute.To(designRoastR, "design roast with research")
		designTrimRoute.Route(func(runRoast bool, c wf.Ctx) wf.Edge[DesignTrimRoute] {
			switch {
			case !runRoast:
				return dtToExit
			case wf.ComputedOf(c, preflight).ResearchMode != "":
				return dtToRoastR
			default:
				return dtToRoast
			}
		}, dtToRoast, dtToRoastR, dtToExit)
	}

	// DesignRoast -> (DesignStepBack -> DesignRefinePrep -> DesignRefine | DesignRefinePrep -> DesignRefine | DesignExit)
	designRoast.Exits(
		wf.OnExit[RoastConverged](designRoast.To(designExit, "design roast converged")),
		wf.OnExit[RoastDegraded](designRoast.To(designExit, "design roast degraded: advisory")),
		wf.OnExit[RoastNotConverged](designRoast.To(designRoastGate, "check blocking findings")),
		wf.OnExit[RoastCapped](designRoast.To(designRoastGate, "check blocking findings")),
	)
	drToStepBack := designRoastGate.To(designStepBack, "design roast found actionable issues: step back").With(designStepBackCount.Inc())
	drToRefine := designRoastGate.To(designRefinePrep, "design roast found actionable issues")
	drToExit := designRoastGate.To(designExit, "design roast advisory only")
	designRoastGate.Route(func(g designRoastGateOut, _ wf.Ctx) wf.Edge[DesignRoastGate] {
		if !g.Actionable {
			return drToExit
		}
		if g.StepBack {
			return drToStepBack
		}
		return drToRefine
	}, drToStepBack, drToRefine, drToExit)

	wf.MaxVisits(wf.Const(2), designStepBack.To(designRefinePrep, "design step-back limit reached: proceed to design refine"))
	designStepBack.Spec(
		tieredPromptTemplate(
			stateOf(d, "DesignStepBack"),
			SkillPrompt("super-design/design-step-back-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.As("ROUND", wf.OutField(designRoastGate, "round")),
			wf.Untrusted("DESIGN_FINDINGS", wf.OutField(designRoastGate, "report")),
			wf.As("PRIOR_PLAN", wf.OutField(designRoastGate, "priorPlan")),
			researchDossierInput(preflight),
		),
		wf.Attempts(1, designStepBack.To(designRefinePrep, "design step-back exhausted: proceed to design refine")).
			OnClass(wf.Blocked, designStepBack.To(designRefinePrep, "design step-back blocked: proceed to design refine")).
			OnClass(wf.Unavailable, designStepBack.To(designRefinePrep, "design step-back unavailable: proceed to design refine")),
		designStepBackCheck(),
	)
	dsbToConflict := designStepBack.To(assess, "requirement conflict in design step-back").Optional().With(statusSnapEff())
	dsbToRefine := designStepBack.To(designRefinePrep, "design step-back advice ready").With(designStepBackDone.Inc())
	designStepBack.Route(func(a designStepBackAdvice, _ wf.Ctx) wf.Edge[DesignStepBack] {
		if a.RequirementConflict != nil {
			return dsbToConflict
		}
		return dsbToRefine
	}, dsbToConflict, dsbToRefine)

	// DesignFeedbackPrep -> DesignRefinePrep -> DesignRefine
	designFeedbackPrep.ThenTo(designRefinePrep, "design feedback read")
	designFeedbackPrep.Retry(wf.Attempts(1, designFeedbackPrep.To(stopHard, "design feedback read failed").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, designFeedbackPrep.To(stopHard, "design feedback read unavailable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, designFeedbackPrep.To(stopHard, "design feedback read blocked").Ends(endsEnvironment)))

	drpToRefineSnap := designRefinePrep.To(designRefine, "design refine inputs ready: snapshot prior spec").With(snapshotDesignSpecEffect())
	drpToRefinePlain := designRefinePrep.To(designRefine, "design refine inputs ready")
	designRefinePrep.Route(func(o designRefinePrepOut, _ wf.Ctx) wf.Edge[DesignRefinePrep] {
		if o.SnapshotRecord != "" {
			return drpToRefineSnap
		}
		return drpToRefinePlain
	}, drpToRefineSnap, drpToRefinePlain)
	drpFallback := designRefinePrep.To(designRefine, "design refine prep snapshot unavailable: proceed without snapshot")
	designRefinePrep.Retry(wf.Attempts(1, drpFallback).OnClass(wf.Blocked, drpFallback).OnClass(wf.Unavailable, drpFallback))

	wf.MaxVisits(wf.Const(5), designRefine.To(stopHard, "design revision limit reached").Ends(endsCap))
	designRefine.Spec(
		tieredPromptTemplate(
			stateOf(d, "DesignRefine"),
			SkillPrompt("super-design/design-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.OptionalInput(wf.Untrusted("DESIGN_FINDINGS", wf.OutField(designRefinePrep, "findings"))),
			wf.OptionalInput(wf.Untrusted("DESIGN_FEEDBACK", wf.OutField(designRefinePrep, "feedback"))),
			wf.OptionalInput(wf.Untrusted("STEP_BACK_DIAGNOSIS", wf.OutField(designRefinePrep, "stepBackDiagnosis"))),
			wf.OptionalInput(wf.Untrusted("STEP_BACK_GUIDANCE", wf.OutField(designRefinePrep, "stepBackGuidance"))),
			wf.As("PRIOR_PLAN", wf.OutField(designRefinePrep, "priorPlan")),
			researchDossierInput(preflight),
			wf.ModelClass(),
		).Section("refine"),
		wf.Attempts(3, designRefine.To(designExit, "design refine exhausted: proceed with initial plan")).
			OnClass(wf.Blocked, designRefine.To(designExit, "design refine blocked: proceed with initial plan")),
		designPlanCheck(),
	)
	drfToConflict := designRefine.To(assess, "requirement conflict in design refine").Optional().With(statusSnapEff())
	drfToRoast := designRefine.To(designRoast, "re-roast refined design").With(designRefineDone.Inc(), designRoastRound.Inc())
	drfToExit := designRefine.To(designExit, "refined design ready").With(designRefineDone.Inc())
	if epicRequired {
		designRefine.Route(func(p DesignPlan, c wf.Ctx) wf.Edge[DesignRefine] {
			if p.RequirementConflict != nil {
				return drfToConflict
			}
			if c.Count(designReviseCount) == 0 && 1+c.Count(designRoastRound) < wf.ComputedOf(c, preflight).designMaxRoastRounds() {
				return drfToRoast
			}
			return drfToExit
		}, drfToConflict, drfToRoast, drfToExit)
	} else {
		drfToRoastR := designRefine.To(designRoastR, "re-roast refined design with research").With(designRefineDone.Inc(), designRoastRound.Inc())
		designRefine.Route(func(p DesignPlan, c wf.Ctx) wf.Edge[DesignRefine] {
			if p.RequirementConflict != nil {
				return drfToConflict
			}
			pf := wf.ComputedOf(c, preflight)
			if c.Count(designReviseCount) == 0 && 1+c.Count(designRoastRound) < pf.designMaxRoastRounds() {
				if pf.ResearchMode != "" {
					return drfToRoastR
				}
				return drfToRoast
			}
			return drfToExit
		}, drfToConflict, drfToRoast, drfToRoastR, drfToExit)
	}

	// DesignExit -> (DesignGate | ContractWavePrep)
	deToGate := designExit.To(designGate, "interactive design: await approval").With(
		designGateCount.Inc(),
		writeDesignGateBriefEffect(),
	)
	deToGraph := designExit.To(contractWavePrep, "autonomous design: task graph")
	designExit.Route(func(g designExitOut, _ wf.Ctx) wf.Edge[DesignExit] {
		if g.Interactive {
			return deToGate
		}
		return deToGraph
	}, deToGate, deToGraph)
	designExit.Retry(wf.Attempts(1, designExit.To(stopHard, "design gate brief write failed").Ends(endsEnvironment)).
		OnClass(wf.Blocked, designExit.To(stopHard, "design gate brief write blocked").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, designExit.To(stopHard, "design gate brief write unavailable").Ends(endsEnvironment)))

	designGate.Answers(
		wf.On(DesignGateApprove, designGate.To(contractWavePrep, "design approved")),
		wf.On(DesignGateRevise, designGate.To(designFeedbackPrep, "revise design").With(designReviseCount.Inc())),
		wf.On(DesignGateAbort, designGate.To(stopHard, "design aborted").Ends(wf.Stopped, endsHuman)),
	)

	// ContractWavePrep -> (ContractTask -> ContractLand -> ContractWaveExit -> SpecOraclePrep | SpecOraclePrep)
	cwpToContract := contractWavePrep.To(contractTask, "wave-0 contract skeleton declared: run contract task")
	cwpToOracle := contractWavePrep.To(specOraclePrep, "no wave-0 contract skeleton: proceed to spec oracle")
	contractWavePrep.Route(func(o contractWavePrepOut, _ wf.Ctx) wf.Edge[ContractWavePrep] {
		if o.HasContract {
			return cwpToContract
		}
		return cwpToOracle
	}, cwpToContract, cwpToOracle)

	contractTask.Exits(
		wf.OnExit[TaskWorkerDone](contractTask.To(contractLand, "contract skeleton ready to land")),
		wf.OnExit[TaskWorkerConflict](contractTask.To(assess, "requirement conflict in contract skeleton").Optional().With(statusSnapEff())),
		wf.OnExit[TaskWorkerFailed](contractTask.To(contractWaveExit, "contract skeleton worker failed")),
	)
	contractLand.Exits(
		wf.OnExit[Landed](contractLand.To(contractWaveExit, "contract skeleton landed")),
		wf.OnExit[LandFailed](contractLand.To(contractWaveExit, "contract skeleton land failed")),
		wf.OnExit[LandBlocked](contractLand.To(stopHard, "contract skeleton land blocked").Ends(endsEnvironment)),
	)
	cweToOracle := contractWaveExit.To(specOraclePrep, "contract wave settled")
	cweToAssess := contractWaveExit.To(assess, "contract wave failed with no remaining unblocked tasks").Optional().With(statusSnapEff())
	contractWaveExit.Route(func(o contractWaveExitOut, _ wf.Ctx) wf.Edge[ContractWaveExit] {
		if !o.Landed && o.RemainingTaskCount == 0 {
			return cweToAssess
		}
		return cweToOracle
	}, cweToOracle, cweToAssess)

	// SpecOraclePrep -> (SpecOracle -> SpecOracleFreeze -> SpecExplorePrep | SpecExplorePrep)
	sopToOracle := specOraclePrep.To(specOracle, "author pre-code spec oracle")
	sopToExplore := specOraclePrep.To(specExplorePrep, "skip spec oracle")
	specOraclePrep.Route(func(o specOraclePrepOut, _ wf.Ctx) wf.Edge[SpecOraclePrep] {
		if o.Enabled {
			return sopToOracle
		}
		return sopToExplore
	}, sopToOracle, sopToExplore)
	sopFallback := specOraclePrep.To(specExplorePrep, "spec oracle prep unavailable: skip spec oracle")
	specOraclePrep.Retry(wf.Attempts(1, sopFallback).OnClass(wf.Blocked, sopFallback).OnClass(wf.Unavailable, sopFallback))

	soFallback := specOracle.To(specExplorePrep, "spec oracle exhausted: continue without oracle")
	specOracle.Spec(
		tieredPromptTemplate(
			stateOf(d, "SpecOracle"),
			SkillPrompt("super-code/spec-oracle-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.OptionalInput(wf.Untrusted("REQUIREMENT_CHECKLIST", wf.OutField(specOraclePrep, "requirementChecklist"))),
			wf.OptionalInput(wf.Label("CONTRACT_TASK_ID", wf.OutField(specOraclePrep, "contractTaskId"))),
			wf.As("CONTRACT_BUILD_VERIFIED", wf.OutField(specOraclePrep, "contractBuildVerified")),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.BoundPath("ORACLE_DIR", inRecords(SpecOracleDirPath)),
			wf.BoundPath("VISIBLE_DIR", inRecords(SpecOracleVisibleDirPath)),
			wf.BoundPath("HELDOUT_DIR", inRecords(SpecOracleHeldOutDirPath)),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(specOraclePrep, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(specOraclePrep, "buildCommand"))),
			researchDossierInput(preflight),
			wf.LastRefusal(),
			wf.ModelClass(),
		),
		wf.Attempts(2, soFallback).
			OnClass(wf.Blocked, specOracle.To(specExplorePrep, "spec oracle blocked: continue without oracle")).
			OnClass(wf.Unavailable, specOracle.To(specExplorePrep, "spec oracle unavailable: continue without oracle")),
		specOracleCheck(),
	)
	specOracle.ThenTo(specOracleFreeze, "freeze spec oracle cases")

	sofToActive := specOracleFreeze.To(specExplorePrep, "spec oracle frozen").With(
		writeRecordEffect("write-spec-oracle-manifest", SpecOracleManifestPath, "manifestJson"),
		writeRecordEffect("write-spec-oracle-visible-manifest", SpecOracleVisibleManifestPath, "visibleManifestJson"),
		lockSpecOracleReadOnlyEffect(),
	)
	sofToInactive := specOracleFreeze.To(specExplorePrep, "spec oracle disabled on dirty worktree or missing file")
	specOracleFreeze.Route(func(o specOracleFreezeOut, _ wf.Ctx) wf.Edge[SpecOracleFreeze] {
		if o.OracleActive {
			return sofToActive
		}
		return sofToInactive
	}, sofToActive, sofToInactive)
	sofFallback := specOracleFreeze.To(specExplorePrep, "spec oracle freeze failed: continue without oracle")
	specOracleFreeze.Retry(wf.Attempts(1, sofFallback).OnClass(wf.Blocked, sofFallback).OnClass(wf.Unavailable, sofFallback))

	// SpecExplorePrep -> (SpecExplore [wave1Count >= 2] | TaskGraph [wave1Count < 2])
	sepToExplore := specExplorePrep.To(specExplore, "wave-1 fan-out: load shared spec context")
	sepToGraph := specExplorePrep.To(taskGraph, "single wave-1 task: skip spec explore")
	specExplorePrep.Route(func(o specExplorePrepOut, _ wf.Ctx) wf.Edge[SpecExplorePrep] {
		if o.Wave1Count >= 2 {
			return sepToExplore
		}
		return sepToGraph
	}, sepToExplore, sepToGraph)
	specExploreFallback := specExplorePrep.To(taskGraph, "spec explore prep failed: continue without fork")
	specExplorePrep.Retry(wf.Attempts(1, specExploreFallback).
		OnClass(wf.Blocked, specExploreFallback).
		OnClass(wf.Unavailable, specExploreFallback))

	specExploreCheck := wf.Checkf("spec-explore", func(o RoastExploreOut, _ wf.Ctx) error {
		if !o.Loaded {
			return fmt.Errorf("loaded must be true")
		}
		return nil
	}).
		Accepts(RoastExploreOut{Loaded: true, FilesRead: []string{"spec.md"}}).
		Refuses(RoastExploreOut{Loaded: false}, "loaded must be true")
	specExplore.Spec(
		tieredPromptTemplate(
			stateOf(d, "SpecExplore"),
			SkillPrompt("super-code/spec-explore-prompt.tmpl.md"),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.OptionalInput(wf.Untrusted("SPEC_BUNDLE", wf.OutField(specExplorePrep, "bundle"))),
			wf.OptionalInput(wf.As("TRUNCATED", wf.OutField(specExplorePrep, "truncated"))),
			researchDossierInput(preflight),
		),
		wf.Attempts(1, specExplore.To(taskGraph, "spec explore exhausted: continue without fork")).
			OnClass(wf.Blocked, specExplore.To(taskGraph, "spec explore blocked: continue without fork")).
			OnClass(wf.Unavailable, specExplore.To(taskGraph, "spec explore unavailable: continue without fork")).
			GraphRecovery(),
		specExploreCheck,
	)
	specExplore.ThenTo(taskGraph, "spec context loaded")

	// TaskGraph -> TaskGraphExit -> (Assess | SpecOracleEval | ProductCritiquePrep | VerifyPrep | TestDiffAuditPrep)
	taskGraph.Join(wf.AllSettled(), taskGraph.To(taskGraphExit, "task graph settled"), taskGraph.To(taskGraphExit, "task graph partial"))
	tgToConflict := taskGraphExit.To(assess, "requirement conflict in task graph").Optional().With(statusSnapEff())
	tgToOracleEval := taskGraphExit.To(specOracleEval, "evaluate frozen spec oracle")
	tgToCritique := taskGraphExit.To(productCritiquePrep, "product critique")
	tgToVerify := taskGraphExit.To(verifyPrep, "skip product critique and code roast: verify suite")
	tgToTestAudit := taskGraphExit.To(testDiffAuditPrep, "skip product critique: audit test diff before code roast")
	taskGraphExit.Route(func(s taskGraphSummary, c wf.Ctx) wf.Edge[TaskGraphExit] {
		if len(s.Conflicts) > 0 {
			return tgToConflict
		}
		if wf.ComputedOf(c, specOracleFreeze).OracleActive {
			return tgToOracleEval
		}
		o := wf.OptionsOf(c, opts)
		pf := wf.ComputedOf(c, preflight)
		if !o.SkipProductCritique && !pf.SkipProductCritique {
			return tgToCritique
		}
		if o.SkipCodeRoast || pf.SkipCodeRoast {
			return tgToVerify
		}
		return tgToTestAudit
	}, tgToConflict, tgToOracleEval, tgToCritique, tgToVerify, tgToTestAudit)

	// SpecOracleEval -> (SpecOracleAdjudicate -> SpecOracleAdjudicateRecord -> PostOracleRoute | PostOracleRoute)
	soeToAdjudicate := specOracleEval.To(specOracleAdjudicate, "adjudicate failing spec oracle cases").With(
		writeRecordEffect("write-spec-oracle-eval", SpecOracleEvalPath, "evalJson"),
	)
	soeToPost := specOracleEval.To(postOracleRoute, "spec oracle green").With(
		writeRecordEffect("write-spec-oracle-eval", SpecOracleEvalPath, "evalJson"),
	)
	specOracleEval.Route(func(o specOracleEvalOut, _ wf.Ctx) wf.Edge[SpecOracleEval] {
		if len(o.FailingCaseIDs) > 0 {
			return soeToAdjudicate
		}
		return soeToPost
	}, soeToAdjudicate, soeToPost)
	soeFallback := specOracleEval.To(postOracleRoute, "spec oracle eval failed: proceed")
	specOracleEval.Retry(wf.Attempts(1, soeFallback).OnClass(wf.Blocked, soeFallback).OnClass(wf.Unavailable, soeFallback))

	wf.MaxVisits(wf.Const(1), specOracleAdjudicate.To(postOracleRoute, "spec oracle adjudication limit reached"))
	specOracleAdjudicate.Spec(
		tieredPromptTemplate(
			stateOf(d, "SpecOracleAdjudicate"),
			SkillPrompt("super-code/spec-oracle-adjudicate-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.BoundPath("ORACLE_DIR", inRecords(SpecOracleDirPath)),
			wf.Untrusted("FAILING_CASES_JSON", wf.OutField(specOracleEval, "failingCasesJson")),
			researchDossierInput(preflight),
			wf.LastRefusal(),
			wf.ModelClass(),
		),
		wf.Attempts(2, specOracleAdjudicate.To(postOracleRoute, "spec oracle adjudicate exhausted: proceed")).
			OnClass(wf.Blocked, specOracleAdjudicate.To(postOracleRoute, "spec oracle adjudicate blocked: proceed")).
			OnClass(wf.Unavailable, specOracleAdjudicate.To(postOracleRoute, "spec oracle adjudicate unavailable: proceed")),
		specOracleAdjudicationCheck(specOracleEval),
	)
	specOracleAdjudicate.ThenTo(specOracleAdjudicateRecord, "record spec oracle adjudication")

	specOracleAdjudicateRecord.Then(specOracleAdjudicateRecord.To(postOracleRoute, "spec oracle adjudication persisted").With(
		writeRecordEffect("write-spec-oracle-adjudication", SpecOracleAdjudicatePath, "adjudicationJson"),
	))
	soarFallback := specOracleAdjudicateRecord.To(postOracleRoute, "spec oracle adjudication write failed: proceed")
	specOracleAdjudicateRecord.Retry(wf.Attempts(1, soarFallback).OnClass(wf.Blocked, soarFallback).OnClass(wf.Unavailable, soarFallback))

	porToCritique := postOracleRoute.To(productCritiquePrep, "proceed to product critique")
	porToTestAudit := postOracleRoute.To(testDiffAuditPrep, "skip product critique: audit test diff before code roast")
	porToFixDecision := postOracleRoute.To(fixDecision, "skip critique and code roast: fix adjudicated spec oracle findings")
	porToVerify := postOracleRoute.To(verifyPrep, "skip product critique and code roast: verify suite")
	postOracleRoute.Route(func(route string, _ wf.Ctx) wf.Edge[PostOracleRoute] {
		switch route {
		case "critique":
			return porToCritique
		case "test-audit":
			return porToTestAudit
		case "fix-decision":
			return porToFixDecision
		default:
			return porToVerify
		}
	}, porToCritique, porToTestAudit, porToFixDecision, porToVerify)

	// ProductCritiquePrep -> (ProductCritique [round 1] | ProductCritiqueVerify [round 2]) -> (ProductPolish... | ProductCritiqueExit)
	pcpToCritique := productCritiquePrep.To(productCritique, "product critique inputs ready")
	pcpToVerify := productCritiquePrep.To(productCritiqueVerify, "post-polish product critique inputs ready")
	productCritiquePrep.Route(func(_ productCritiquePrepOut, c wf.Ctx) wf.Edge[ProductCritiquePrep] {
		if c.Count(productCritiqueRound) > 0 {
			return pcpToVerify
		}
		return pcpToCritique
	}, pcpToCritique, pcpToVerify)
	pcpFallback := productCritiquePrep.To(productCritiqueExit, "product critique prep unavailable: proceed").With(productCritiqueFailed.Inc())
	productCritiquePrep.Retry(wf.Attempts(1, pcpFallback).
		OnClass(wf.Blocked, pcpFallback).
		OnClass(wf.Unavailable, pcpFallback))
	wf.MaxVisits(wf.Const(1), productCritique.To(productCritiqueExit, "product critique round limit reached").With(productCritiqueCapped.Inc()))

	critiquePrompt := func(stateName string) wf.Prompt {
		return tieredPromptTemplate(
			stateOf(d, stateName),
			SkillPrompt("super-code/product-critique-prompt.tmpl.md"),
			wf.Label("ROUND", wf.OutField(productCritiquePrep, "round")),
			wf.As("CRITIQUE_MODE", wf.OutField(productCritiquePrep, "critiqueMode")),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.OptionalInput(wf.Untrusted("REQUIREMENT_CHECKLIST", wf.OutField(productCritiquePrep, "requirementChecklist"))),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundBranch("BRANCH", "{integrationBr}"),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(productCritiquePrep, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(productCritiquePrep, "buildCommand"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_SUMMARY", wf.OutField(productCritiquePrep, "priorSummary"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_DEFECTS", wf.OutField(productCritiquePrep, "priorDefects"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_POLISH_SUMMARY", wf.OutField(productCritiquePrep, "priorPolishSummary"))),
			wf.OptionalInput(wf.Untrusted("SCENARIO_REPLAY_RESULTS", wf.OutField(productCritiquePrep, "scenarioReplaySummary"))),
			wf.LastRefusal(),
			wf.ModelClass(),
		)
	}
	productCritique.Spec(
		critiquePrompt("ProductCritique"),
		wf.Attempts(2, productCritique.To(productCritiqueExit, "product critique exhausted: proceed").With(productCritiqueFailed.Inc())).
			OnClass(wf.Blocked, productCritique.To(productCritiqueExit, "product critique blocked: proceed").With(productCritiqueFailed.Inc())),
		productCritiqueCheck(),
	)
	pcToExit := productCritique.To(productCritiqueExit, "product critique passed").With(productCritiquePassed.Inc())
	pcToPolish := productCritique.To(productPolishPrep, "product critique requested revisions")
	productCritique.Route(func(o ProductCritiqueOutput, _ wf.Ctx) wf.Edge[ProductCritique] {
		if o.Verdict == "revise" {
			return pcToPolish
		}
		return pcToExit
	}, pcToExit, pcToPolish)

	wf.MaxVisits(wf.Const(1), productCritiqueVerify.To(productCritiqueExit, "product critique round limit reached").With(productCritiqueCapped.Inc()))
	productCritiqueVerify.Spec(
		critiquePrompt("ProductCritiqueVerify"),
		wf.Attempts(2, productCritiqueVerify.To(productCritiqueExit, "product critique verify exhausted: proceed").With(productCritiqueFailed.Inc())).
			OnClass(wf.Blocked, productCritiqueVerify.To(productCritiqueExit, "product critique verify blocked: proceed").With(productCritiqueFailed.Inc())),
		productCritiqueVerifyCheck(productCritiquePrep),
	)
	pcvToExit := productCritiqueVerify.To(productCritiqueExit, "product critique passed").With(productCritiquePassed.Inc())
	pcvToPolish := productCritiqueVerify.To(productPolishPrep, "product critique requested revisions")
	productCritiqueVerify.Route(func(o ProductCritiqueOutput, _ wf.Ctx) wf.Edge[ProductCritiqueVerify] {
		if o.Verdict == "revise" {
			return pcvToPolish
		}
		return pcvToExit
	}, pcvToExit, pcvToPolish)

	productPolishPrep.Retry(wf.Attempts(1, productPolishPrep.To(productCritiqueExit, "product polish prep failed").With(productPolishFailed.Inc())).
		OnClass(wf.Blocked, productPolishPrep.To(productCritiqueExit, "product polish prep blocked").With(productPolishFailed.Inc())))
	productPolishPrep.Then(productPolishPrep.To(productPolish, "cut product polish worktree").With(
		git.WorktreeAdd(wf.KeyOf("polish-wt", "{slug}", "{round}"), "{polishWorktree}", "{polishBranch}", "{baseSha}"),
		shell.Effect(
			wf.KeyWith("write-critique-scenarios-polish", wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{round}")),
			shell.RunWith("bash", "-c", atomicWriteRecordScript, "write-critique-scenarios-polish", effectRecordPath(CritiqueScenariosPath)).WithStdinTemplate(wf.Template("{scenariosJson}")),
		),
	))
	polishExampleSHA := "0123456789abcdef0123456789abcdef01234567"
	polishCommitCheck := commitSubmissionCheck("head", "{polishWorktree}",
		commitAt("refs/heads/{polishBranch}", func(o ProductPolishOutput) string { return o.Head }),
		ProductPolishOutput{Head: polishExampleSHA, TestsPassed: true, Summary: "polished"},
		ProductPolishOutput{Head: "short", TestsPassed: true, Summary: "polished"},
	)
	productPolish.Spec(
		tieredPromptTemplate(
			stateOf(d, "ProductPolish"),
			SkillPrompt("super-code/product-polish-prompt.tmpl.md"),
			wf.Label("ROUND", wf.OutField(productPolishPrep, "round")),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("WORKTREE", "{polishWorktree}"),
			wf.BoundBranch("BRANCH", "{polishBranch}"),
			wf.BoundPath("SPEC_PATH", "{specPath}"),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(productPolishPrep, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(productPolishPrep, "buildCommand"))),
			wf.Untrusted("CRITIQUE_SUMMARY", wf.OutField(productPolishPrep, "critiqueSummary")),
			wf.Untrusted("DEFECTS_SUMMARY", wf.OutField(productPolishPrep, "defectsSummary")),
			wf.LastRefusal(),
			wf.ModelClass(),
		),
		wf.Attempts(2, productPolish.To(productCritiqueExit, "product polish exhausted: proceed").With(productPolishFailed.Inc())).
			OnClass(wf.Blocked, productPolish.To(productCritiqueExit, "product polish blocked: proceed").With(productPolishFailed.Inc())),
		productPolishCheck(), polishCommitCheck,
	)
	productPolish.ThenTo(productPolishLand, "product polish committed: land")

	productPolishLand.Then(productPolishLand.To(productPolishRemoveWT, "merge product polish into integration branch").With(
		productCritiqueRound.Inc(),
		git.Merge(wf.KeyOf("polish-merge", "{slug}", "{round}"), "{integrationWorktree}", "{head}", "", true),
	))
	productPolishLand.Retry(wf.Attempts(1, productPolishLand.To(productCritiqueExit, "product polish land failed").With(productPolishFailed.Inc())).
		OnClass(wf.Blocked, productPolishLand.To(productCritiqueExit, "product polish land blocked").With(productPolishFailed.Inc())))

	pprToPrep := productPolishRemoveWT.To(productCritiquePrep, "polish worktree removed: re-critique").Optional().With(
		git.WorktreeRemove(wf.KeyOf("rm-polish-wt", "{slug}", "{round}"), "{polishWorktree}"),
	)
	pprToExit := productPolishRemoveWT.To(productCritiqueExit, "polish worktree removed: single-pass critique complete").Optional().With(
		productCritiquePassed.Inc(),
		git.WorktreeRemove(wf.KeyOf("rm-polish-wt", "{slug}", "{round}"), "{polishWorktree}"),
	)
	pprToCapped := productPolishRemoveWT.To(productCritiqueExit, "polish worktree removed: round cap reached").Optional().With(
		productCritiqueCapped.Inc(),
		git.WorktreeRemove(wf.KeyOf("rm-polish-wt", "{slug}", "{round}"), "{polishWorktree}"),
	)
	productPolishRemoveWT.Route(func(_ bool, c wf.Ctx) wf.Edge[ProductPolishRemoveWT] {
		if wf.ComputedOf(c, preflight).ProductCritiqueMaxRounds == 1 && c.Count(productCritiqueRound) >= 1 {
			return pprToExit
		}
		if c.Count(productCritiqueRound) >= 2 {
			return pprToCapped
		}
		return pprToPrep
	}, pprToPrep, pprToExit, pprToCapped)

	writeCritiqueScenariosEff := writeRecordEffect("write-critique-scenarios-exit", CritiqueScenariosPath, "scenariosJson")
	pceToVerify := productCritiqueExit.To(verifyPrep, "skip code roast: verify suite").Optional().With(writeCritiqueScenariosEff)
	pceToFixOracle := productCritiqueExit.To(fixDecision, "skip code roast: fix adjudicated spec oracle findings").Optional().With(writeCritiqueScenariosEff)
	pceToTestAudit := productCritiqueExit.To(testDiffAuditPrep, "audit test diff before code roast").Optional().With(writeCritiqueScenariosEff)
	productCritiqueExit.Route(func(out productCritiqueExitOut, _ wf.Ctx) wf.Edge[ProductCritiqueExit] {
		if out.SkipCodeRoast {
			if out.HasOracleFindings {
				return pceToFixOracle
			}
			return pceToVerify
		}
		return pceToTestAudit
	}, pceToVerify, pceToFixOracle, pceToTestAudit)

	// TestDiffAuditPrep -> (TestDiffAudit [hasTestDiff] | RoastCode [!hasTestDiff])
	tdapToAudit := testDiffAuditPrep.To(testDiffAudit, "test or harness diff detected: run TierLight audit")
	tdapToRoast := testDiffAuditPrep.To(roastCode, "no test or harness diff: skip audit")
	testDiffAuditPrep.Route(func(o testDiffAuditPrepOut, _ wf.Ctx) wf.Edge[TestDiffAuditPrep] {
		if o.HasTestDiff {
			return tdapToAudit
		}
		return tdapToRoast
	}, tdapToAudit, tdapToRoast)
	tdapFallback := testDiffAuditPrep.To(roastCode, "test diff audit prep unavailable: proceed to code roast")
	testDiffAuditPrep.Retry(wf.Attempts(1, tdapFallback).
		OnClass(wf.Blocked, tdapFallback).
		OnClass(wf.Unavailable, tdapFallback))

	tdaFallback := testDiffAudit.To(roastCode, "test diff audit degraded: proceed to code roast")
	testDiffAudit.Spec(
		tieredPromptTemplate(
			stateOf(d, "TestDiffAudit"),
			SkillPrompt("super-roast/test-diff-audit-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.OptionalInput(wf.Untrusted("SPEC_PATH", wf.OutField(testDiffAuditPrep, "specPath"))),
			wf.Untrusted("FILES_TEXT", wf.OutField(testDiffAuditPrep, "filesText")),
			wf.Untrusted("TEST_DIFF", wf.OutField(testDiffAuditPrep, "testDiff")),
			wf.As("TRUNCATED", wf.OutField(testDiffAuditPrep, "truncated")),
		),
		wf.Attempts(1, tdaFallback).
			OnClass(wf.Blocked, tdaFallback).
			OnClass(wf.Unavailable, tdaFallback),
		testDiffAuditCheck(),
	)
	testDiffAudit.ThenTo(roastCode, "test diff audit complete")

	// RoastCode -> FixDecision
	roastCode.Exits(
		wf.OnExit[RoastConverged](roastCode.To(fixDecision, "roast converged")),
		wf.OnExit[RoastNotConverged](roastCode.To(fixDecision, "roast found findings")),
		wf.OnExit[RoastCapped](roastCode.To(fixDecision, "roast capped")),
		wf.OnExit[RoastDegraded](roastCode.To(fixDecision, "roast degraded")),
	)

	// FixDecision -> (VerifyPrep | StepBack | FixTasks)
	fdToVerify := fixDecision.To(verifyPrep, "clean or capped: verify suite")
	wf.MaxVisits(wf.Const(3), fdToVerify)
	fdToStepBack := fixDecision.To(stepBack, "recurring or conflicting findings: step back").With(stepBackCount.Inc())
	fdToFix := fixDecision.To(fixTasks, "spawn fix tasks")
	fixDecision.Route(func(o fixDecisionOut, _ wf.Ctx) wf.Edge[FixDecision] {
		switch o.Route {
		case "step-back":
			return fdToStepBack
		case "fix":
			return fdToFix
		default:
			return fdToVerify
		}
	}, fdToVerify, fdToStepBack, fdToFix)
	fixDecision.Retry(wf.Attempts(1, fdToVerify).
		OnClass(wf.Blocked, fdToVerify).
		OnClass(wf.Unavailable, fdToVerify))

	// StepBack (max 2/run)
	wf.MaxVisits(wf.Const(2), stepBack.To(fixTasks, "step-back limit reached: proceed to fix tasks"))
	stepBack.Spec(
		tieredPromptTemplate(
			stateOf(d, "StepBack"),
			SkillPrompt("super-auto/step-back-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.As("ROUND", wf.OutField(fixDecision, "round")),
			wf.OptionalInput(wf.Untrusted("RECURRING_FINDINGS", wf.OutField(fixDecision, "recurring"))),
			wf.OptionalInput(wf.Untrusted("FIX_TASKS_PLAN", wf.OutField(fixDecision, "fixTasksPlan"))),
			wf.BoundCommit("BASE_SHA", "{baseSha}"),
			wf.BoundCommit("HEAD_SHA", "{headSha}"),
		),
		wf.Attempts(1, stepBack.To(fixTasks, "step-back exhausted: proceed to fix tasks")).
			OnClass(wf.Blocked, stepBack.To(fixTasks, "step-back blocked: proceed to fix tasks")).
			OnClass(wf.Unavailable, stepBack.To(fixTasks, "step-back unavailable: proceed to fix tasks")),
	)
	sbToConflict := stepBack.To(assess, "requirement conflict in step-back").Optional().With(statusSnapEff())
	sbToFix := stepBack.To(fixTasks, "step-back advice ready").With(stepBackDone.Inc())
	stepBack.Route(func(a stepBackAdvice, _ wf.Ctx) wf.Edge[StepBack] {
		if a.RequirementConflict != nil {
			return sbToConflict
		}
		return sbToFix
	}, sbToConflict, sbToFix)

	// FixTasks -> FixTasksExit -> (Assess | FixReproVerify -> DeclineJudgePrep -> [DeclineJudge] -> FixPostRoute)
	fixTasks.Join(wf.AllSettled(), fixTasks.To(fixTasksExit, "fix tasks settled"), fixTasks.To(fixTasksExit, "fix tasks partial"))
	ftToConflict := fixTasksExit.To(assess, "requirement conflict in fix tasks").Optional().With(statusSnapEff())
	ftToReproVerify := fixTasksExit.To(fixReproVerify, "verify finding reproductions")
	ftToDeclinePrep := fixTasksExit.To(declineJudgePrep, "no executable repros attached: skip verification")
	fixTasksExit.Route(func(s taskGraphSummary, _ wf.Ctx) wf.Edge[FixTasksExit] {
		if len(s.Conflicts) > 0 {
			return ftToConflict
		}
		if strings.TrimSpace(s.ReproReqJSON) != "" {
			return ftToReproVerify
		}
		return ftToDeclinePrep
	}, ftToConflict, ftToReproVerify, ftToDeclinePrep)

	frvToDeclineWithRec := fixReproVerify.To(declineJudgePrep, "repro verification recorded").With(
		shell.Effect(
			wf.KeyWith("write-fix-repro-verify", wf.Template("{slug}"), wf.Template("{run}"), wf.Template("{fixVerifyRound}")),
			shell.RunWith("bash", "-c", atomicWriteRecordScript, "write-fix-repro-verify", effectRecordPath(FixReproVerifyPath)).WithStdinTemplate(wf.Template("{reportJson}")),
		),
	)
	frvToDeclineSkipRec := fixReproVerify.To(declineJudgePrep, "no executable repros attached")
	fixReproVerify.Route(func(out FixReproVerifyOut, _ wf.Ctx) wf.Edge[FixReproVerify] {
		if len(out.Checks) > 0 {
			return frvToDeclineWithRec
		}
		return frvToDeclineSkipRec
	}, frvToDeclineWithRec, frvToDeclineSkipRec)
	frvFallback := fixReproVerify.To(declineJudgePrep, "repro verification unavailable: proceed")
	fixReproVerify.Retry(wf.Attempts(1, frvFallback).OnClass(wf.Blocked, frvFallback).OnClass(wf.Unavailable, frvFallback))

	djpToJudge := declineJudgePrep.To(declineJudge, "adjudicate declined findings")
	djpToPost := declineJudgePrep.To(fixPostRoute, "no declined findings")
	declineJudgePrep.Route(func(out declineJudgePrepOut, _ wf.Ctx) wf.Edge[DeclineJudgePrep] {
		if len(out.Items) > 0 {
			return djpToJudge
		}
		return djpToPost
	}, djpToJudge, djpToPost)

	declineJudge.Join(wf.AllSettled(), declineJudge.To(fixPostRoute, "decline judgments settled"), declineJudge.To(fixPostRoute, "decline judgments partial"))

	ftToVerify := fixPostRoute.To(verifyPrep, "final fix round settled: verify suite").With(fixRound.Inc())
	ftToRoast := fixPostRoute.To(roastCode, "re-roast after fixes").With(fixRound.Inc(), roastRound.Inc())
	ftToFinal := fixPostRoute.To(finalFixRoast, "review the landed final fix delta").With(fixRound.Inc())
	fixPostRoute.Route(func(out fixPostRouteOut, _ wf.Ctx) wf.Edge[FixPostRoute] {
		switch out.Route {
		case "final-roast":
			return ftToFinal
		case "re-roast":
			return ftToRoast
		default:
			return ftToVerify
		}
	}, ftToVerify, ftToRoast, ftToFinal)
	fprFallback := fixPostRoute.To(verifyPrep, "fix post-route observation failed: proceed to verify suite").With(fixRound.Inc())
	fixPostRoute.Retry(wf.Attempts(1, fprFallback).OnClass(wf.Blocked, fprFallback).OnClass(wf.Unavailable, fprFallback))

	finalToVerify := finalFixRoast.To(verifyPrep, "final fix delta review settled: verify suite")
	finalFixRoast.Exits(
		wf.OnExit[RoastConverged](finalToVerify),
		wf.OnExit[RoastNotConverged](finalToVerify),
		wf.OnExit[RoastCapped](finalToVerify),
		wf.OnExit[RoastDegraded](finalToVerify),
	)

	// VerifyPrep -> VerifySuite -> (VerifyBuild -> Assess | Assess | VerifyRecoverPrep -> VerifyRecover -> VerifyPrep)
	vpFallback := verifyPrep.To(assess, "verify prep failed").Optional().With(statusSnapEff(), verifyFailed.Inc())
	verifyPrep.ThenTo(verifySuite, "verify suite inputs ready")
	verifyPrep.Retry(wf.Attempts(1, vpFallback).OnClass(wf.Blocked, vpFallback).OnClass(wf.Unavailable, vpFallback))

	vsToBuildGreen := verifySuite.To(verifyBuild, "verify suite passed: run build check").With(verifyRan.Inc(), verifyPassed.Inc())
	vsToReplayGreen := verifySuite.To(finalAcceptanceReplay, "verify suite passed: final acceptance replay").With(verifyRan.Inc(), verifyPassed.Inc())
	vsToAssessInvalid := verifySuite.To(assess, "verify suite measurement invalid").Optional().With(statusSnapEff(), verifyRan.Inc(), verifyInvalid.Inc())
	vsToRecover := verifySuite.To(verifyRecoverPrep, "verify suite failed: attempt bounded recovery").With(verifyRan.Inc())
	vsToAssessRed := verifySuite.To(assess, "verify suite failed").Optional().With(statusSnapEff(), verifyRan.Inc(), verifyFailed.Inc())
	verifySuite.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[VerifySuite] {
		if r.Exit == 0 {
			if !isValidSuitePass(r, wf.ComputedOf(c, verifyPrep).VerifyHead) {
				return vsToAssessInvalid
			}
			if wf.ComputedOf(c, preflight).BuildCommand != "" {
				return vsToBuildGreen
			}
			return vsToReplayGreen
		}
		if isSuiteUnavailable(r) || c.Count(verifyRecoverCount) >= maxVerifyRecoverVisits {
			return vsToAssessRed
		}
		return vsToRecover
	}, vsToBuildGreen, vsToReplayGreen, vsToAssessInvalid, vsToRecover, vsToAssessRed)
	verifySuite.Retry(wf.Attempts(1, vsToAssessRed).OnClass(wf.Blocked, vsToAssessRed).OnClass(wf.Unavailable, vsToAssessRed))

	vrpFallback := verifyRecoverPrep.To(assess, "verify recover prep failed").Optional().With(statusSnapEff(), verifyFailed.Inc())
	verifyRecoverPrep.Then(verifyRecoverPrep.To(verifyRecover, "verify recovery context ready").With(verifyRecoverCount.Inc()))
	verifyRecoverPrep.Retry(wf.Attempts(1, vrpFallback).OnClass(wf.Blocked, vrpFallback).OnClass(wf.Unavailable, vrpFallback))

	vrMaxVisits := verifyRecover.To(assess, "verify recover visit limit reached").Optional().With(statusSnapEff(), verifyFailed.Inc())
	wf.MaxVisits(wf.Const(maxVerifyRecoverVisits), vrMaxVisits)
	recoverExampleSHA := "0123456789abcdef0123456789abcdef01234567"
	recoverCommitCheck := commitSubmissionCheck("head", "{integrationWorktree}",
		func(o VerifyRecoverOutput) (string, string) {
			if o.PreExistingOnly {
				return "", ""
			}
			return o.Head, "refs/heads/{integrationBr}"
		},
		VerifyRecoverOutput{Head: recoverExampleSHA, TestsPassed: true, Summary: "fixed"},
		VerifyRecoverOutput{Head: "short", TestsPassed: true, Summary: "fixed"},
	)
	vrToFailed := verifyRecover.To(assess, "verify recover exhausted or blocked").Optional().With(statusSnapEff(), verifyFailed.Inc())
	verifyRecover.Spec(
		tieredPromptTemplate(
			stateOf(d, "VerifyRecover"),
			SkillPrompt("super-code/verify-recover-prompt.tmpl.md"),
			wf.Label("ATTEMPT", wf.OutField(verifyRecoverPrep, "attempt")),
			wf.Label("MAX_ATTEMPTS", wf.OutField(verifyRecoverPrep, "maxAttempts")),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundBranch("BRANCH", "{integrationBr}"),
			wf.BoundCommit("BASE_SHA", "{baseCommit}"),
			wf.OptionalInput(wf.Untrusted("SPEC_PATH", wf.OutField(verifyRecoverPrep, "specPath"))),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(verifyRecoverPrep, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(verifyRecoverPrep, "buildCommand"))),
			wf.Untrusted("FAILURE_OUTPUT", wf.OutField(verifyRecoverPrep, "failureOutput")),
			wf.OptionalInput(wf.Untrusted("BASELINE_SUMMARY", wf.OutField(verifyRecoverPrep, "baselineSummary"))),
			wf.LastRefusal(),
			wf.ModelClass(),
		),
		wf.Attempts(2, vrToFailed).
			OnClass(wf.Blocked, vrToFailed).
			OnClass(wf.Unavailable, vrToFailed),
		verifyRecoverCheck(), recoverCommitCheck,
	)
	vrToReverify := verifyRecover.To(verifyPrep, "verify recover committed fix: re-run suite")
	vrToPreExisting := verifyRecover.To(assess, "verify recover confirmed pre-existing baseline failures only").Optional().With(statusSnapEff(), verifyFailed.Inc(), verifyPreExisting.Inc())
	verifyRecover.Route(func(o VerifyRecoverOutput, _ wf.Ctx) wf.Edge[VerifyRecover] {
		if o.PreExistingOnly {
			return vrToPreExisting
		}
		return vrToReverify
	}, vrToReverify, vrToPreExisting)

	vbToReplayGreen := verifyBuild.To(finalAcceptanceReplay, "verify build passed: final acceptance replay")
	vbToAssessRed := verifyBuild.To(assess, "verify build failed").Optional().With(statusSnapEff(), buildFailed.Inc())
	verifyBuild.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[VerifyBuild] {
		if r.Exit == 0 {
			return vbToReplayGreen
		}
		return vbToAssessRed
	}, vbToReplayGreen, vbToAssessRed)
	verifyBuild.Retry(wf.Attempts(1, vbToAssessRed).OnClass(wf.Blocked, vbToAssessRed).OnClass(wf.Unavailable, vbToAssessRed))

	farToAssessWithOracle := finalAcceptanceReplay.To(assess, "final acceptance replay complete").Optional().With(
		statusSnapEff(),
		writeRecordEffect("write-spec-oracle-final-eval", SpecOracleFinalEvalPath, "oracleFinalEvalJson"),
	)
	farToAssessPlain := finalAcceptanceReplay.To(assess, "final acceptance replay complete: no oracle eval").Optional().With(statusSnapEff())
	finalAcceptanceReplay.Route(func(out finalAcceptanceReplayOut, _ wf.Ctx) wf.Edge[FinalAcceptanceReplay] {
		if out.OracleFinalEvalJSON != "" {
			return farToAssessWithOracle
		}
		return farToAssessPlain
	}, farToAssessWithOracle, farToAssessPlain)
	farFallback := finalAcceptanceReplay.To(assess, "final acceptance replay failed: proceed to assess").Optional().With(statusSnapEff())
	finalAcceptanceReplay.Retry(wf.Attempts(1, farFallback).OnClass(wf.Blocked, farFallback).OnClass(wf.Unavailable, farFallback))

	// Assess -> Finish (atomic single write of report.md, assessment.json, handback.md)
	assess.Then(assess.To(finish, "report and assessment written").With(
		writeRecordEffect("write-report", ReportPath, "reportMarkdown"),
		writeRecordEffect("write-assessment", AssessmentPath, "assessmentJson"),
		writeRecordEffect("write-handback", HandbackPath, "handbackText"),
	))
	assess.Retry(wf.Attempts(1, assess.To(stopHard, "assessment failed").Ends(endsEnvironment)).
		OnClass(wf.Blocked, assess.To(stopHard, "assessment write blocked").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, assess.To(stopHard, "assessment unavailable").Ends(endsEnvironment)))

	// Finish -> Done / StopHard
	finish.Exits(
		wf.OnExit[FinishDone](finish.To(done, "finished")),
		wf.OnExit[FinishStalled](finish.To(stopHard, "finish stalled").Ends(endsStalled)),
	)

	return d
}
