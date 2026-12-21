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
	WorktreePath             string `json:"worktreePath" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	IntegrationBr            string `json:"integrationBr" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	SuiteCommand             string `json:"suiteCmd"`
	BuildCommand             string `json:"buildCmd"`
	JudgeCap                 int    `json:"judgeCap"`
	Parallel                 int    `json:"parallel"`
	MaxRoastRounds           int    `json:"maxRoastRounds"`
	SingleJudge              bool   `json:"singleJudge"`
	SingleScout              bool   `json:"singleScout,omitempty"`
	DesignSingleJudge        bool   `json:"designSingleJudge,omitempty"`
	DesignSingleScout        bool   `json:"designSingleScout,omitempty"`
	SkipDesignRoast          bool   `json:"skipDesignRoast,omitempty"`
	SkipCodeRoast            bool   `json:"skipCodeRoast,omitempty"`
	SkipProductCritique      bool   `json:"skipProductCritique,omitempty"`
	ProductCritiqueMode      string `json:"productCritiqueMode,omitempty"`
	ProductCritiqueMaxRounds int    `json:"productCritiqueMaxRounds,omitempty"`
	DesignMode               string `json:"designMode,omitempty"`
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

type fixDecisionOut struct {
	Route        string `json:"route"`
	Round        int    `json:"round"`
	ReviewedHead string `json:"reviewedHead" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	BaseSHA      string `json:"baseSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	HeadSHA      string `json:"headSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	Recurring    string `json:"recurring,omitempty"`
	FixTasksPlan string `json:"fixTasksPlan,omitempty"`
}

type designRoastGateOut struct {
	Blocking bool   `json:"blocking"`
	Report   string `json:"report"`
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
	taskWorkerDef := taskWorkerChild()
	landTaskDef := landTaskChild()

	type (
		Preflight             struct{}
		Workspace             struct{}
		Design                struct{}
		DesignTrimPrep        struct{}
		DesignTrim            struct{}
		DesignTrimPromote     struct{}
		DesignTrimRoute       struct{}
		DesignRoast           struct{}
		DesignRoastGate       struct{}
		DesignFeedbackPrep    struct{}
		DesignRefinePrep      struct{}
		DesignRefine          struct{}
		DesignExit            struct{}
		DesignGate            struct{}
		SpecExplorePrep       struct{}
		SpecExplore           struct{}
		TaskGraph             struct{}
		TaskGraphExit         struct{}
		ProductCritiquePrep   struct{}
		ProductCritique       struct{}
		ProductCritiqueVerify struct{}
		ProductPolishPrep     struct{}
		ProductPolish         struct{}
		ProductPolishLand     struct{}
		ProductPolishRemoveWT struct{}
		ProductCritiqueExit   struct{}
		RoastCode             struct{}
		FixDecision           struct{}
		StepBack              struct{}
		FixTasks              struct{}
		FixTasksExit          struct{}
		FinalFixRoast         struct{}
		VerifySuite           struct{}
		VerifyBuild           struct{}
		Assess                struct{}
		Finish                struct{}
		Done                  struct{}
		StopHard              struct{}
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
	designGateCount := d.Counter("designGateCount")
	designReviseCount := d.Counter("designReviseCount")
	designRefineDone := d.Counter("designRefineDone")
	designTrimVisit := d.Counter("designTrimVisit")
	designTrimApplied := d.Counter("designTrimApplied")
	verifyRan := d.Counter("verifyRan")
	verifyFailed := d.Counter("verifyFailed")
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
			SingleJudge:              codeCfg.SingleJudge,
			SingleScout:              codeCfg.SingleScout,
			DesignSingleJudge:        designCfg.SingleJudge,
			DesignSingleScout:        designCfg.SingleScout,
			SkipDesignRoast:          designCfg.Off,
			SkipCodeRoast:            codeCfg.Off,
			SkipProductCritique:      critiqueCfg.Off,
			ProductCritiqueMode:      string(critiqueCfg.Depth),
			ProductCritiqueMaxRounds: critiqueCfg.MaxRounds,
			DesignMode:               normalizeDesignMode(dmRaw),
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

	// 4. DesignRoast (optional 1 pass, Sub(Roast))
	designRoastInput := func(c wf.Ctx) RoastInput {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		return RoastInput{
			SinglePass:  true,
			SingleJudge: pf.DesignSingleJudge,
			SingleScout: pf.DesignSingleScout,
			Mode:        ModeDesign,
			SpecPath:    plan.SpecPathString(),
			Worktree:    pf.WorktreePath,
			Base:        pf.BaseBranch,
			Iteration:   1,
			RoundCap:    1,
			Cap:         pf.JudgeCap,
			MinSeverity: pf.MinSeverity,
			Goal:        strings.TrimSpace(c.Param(goalP)),
			NFR:         pf.NFR,
			Options:     wf.OptionsOf(c, opts),
		}
	}
	designRoast := wf.NewSub[DesignRoast](d, roastChild, designRoastInput).Labels("roast", "roast-design")
	var designRoastR *wf.Sub[DesignRoastResearch, RoastInput, RoastResult]
	var dossierMerge *wf.Compute[DossierMerge, researchDossierOut]
	designRoastGate := wf.NewCompute[DesignRoastGate](d, func(c wf.Ctx) (designRoastGateOut, error) {
		r := wf.ChildResult(c, designRoast)
		blocking := r.Blocking > 0
		report := r.ReportMarkdown
		if wf.ComputedOf(c, preflight).ResearchMode != "" {
			r = wf.ChildResult(c, designRoastR)
			dm := wf.ComputedOf(c, dossierMerge)
			blocking = r.Blocking > 0 || dm.HasRefuted
			report = r.ReportMarkdown
			if dm.RefutedSummary != "" {
				if strings.TrimSpace(report) != "" {
					report += "\n\n" + dm.RefutedSummary
				} else {
					report = dm.RefutedSummary
				}
			}
		}
		return designRoastGateOut{
			Blocking: blocking,
			Report:   report,
		}, nil
	})

	// 5. DesignRefine (conditional, Agent, TierStrong) and interactive DesignGate
	feedbackObs := observeDesignFeedback()
	designFeedbackPrep := wf.NewCompute[DesignFeedbackPrep](d, func(c wf.Ctx) (designFeedbackOut, error) {
		return readDesignFeedback(c, feedbackObs)
	}).Observes(feedbackObs)
	designRefinePrep := wf.NewCompute[DesignRefinePrep](d, func(c wf.Ctx) (designRefinePrepOut, error) {
		return buildDesignRefinePrep(activeDesignPlan(c), wf.ComputedOf(c, designRoastGate).Report, c.Count(designReviseCount), wf.ComputedOf(c, designFeedbackPrep).Feedback), nil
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

	// 6. SpecExplorePrep -> SpecExplore (when wave1Count >= 2) -> TaskGraph (wf.SpawnGraph)
	specExploreBundleObs := observeSpecExploreBundle()
	specExplorePrep := wf.NewCompute[SpecExplorePrep](d, func(c wf.Ctx) (specExplorePrepOut, error) {
		plan := activeDesignPlan(c)
		wave1Count := countWave1Tasks(plan.Tasks)
		var res shell.Result
		var err error
		if wave1Count >= 2 {
			res, err = wf.Observed(c, specExploreBundleObs)
		}
		return decodeSpecExploreBundle(wave1Count, plan.SpecPathString(), res, err), nil
	}).Observes(specExploreBundleObs)
	specExplore := wf.NewAgent[SpecExplore, RoastExploreOut](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.NoMCP()).Labels("code", "explore")
	taskWorkerForkedDef := taskWorkerChild(withTaskWorkerFork("task-worker-forked", specExplore))

	taskGraph := wf.NewSpawnGraph[TaskGraph](d, func(c wf.Ctx) (wf.GraphSpec, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		spec := buildInitialTaskGraph(plan, c.Param(slugP), pf.WorktreePath, pf.IntegrationBr, pf.BaseCommit, pf.SuiteCommand, pf.BuildCommand)
		attachResearchDossier(&spec, plan, epicRequired || pf.ResearchMode != "")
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
		return summarizeTaskGraph(wf.GraphJoined(c, taskGraph)), nil
	})

	// 6b. Generic End-Product Quality Critique Loop (max 2 rounds):
	// ProductCritiquePrep -> ProductCritique (TierStrong, read-only on worktree) ->
	// ProductPolishPrep (cuts disposable polish worktree) -> ProductPolish (TierStandard, Writable, GitAuthority) ->
	// ProductPolishLand (merges verified commit into integration branch) ->
	// ProductPolishRemoveWT (removes clean polish worktree) -> ProductCritiquePrep.
	wf.NewEnum(d, "product-critique-mode", DepthQuick, DepthStandard, DepthDeep)
	var productCritique *wf.Agent[ProductCritique, ProductCritiqueOutput]
	var productPolish *wf.Agent[ProductPolish, ProductPolishOutput]
	productCritiquePrep := wf.NewCompute[ProductCritiquePrep](d, func(c wf.Ctx) (productCritiquePrepOut, error) {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		mode := RoastDepth(pf.ProductCritiqueMode)
		if mode != DepthQuick && mode != DepthStandard && mode != DepthDeep {
			mode = DefaultProductCritique
		}
		out := productCritiquePrepOut{
			Round:        fmt.Sprintf("%d", 1+c.Count(productCritiqueRound)),
			CritiqueMode: mode,
			SpecPath:     plan.SpecPathString(),
			SuiteCommand: pf.SuiteCommand,
			BuildCommand: pf.BuildCommand,
		}
		if c.Count(productCritiqueRound) > 0 {
			priorCrit := wf.OutputOf(c, productCritique)
			out.PriorSummary = strings.TrimSpace(priorCrit.Summary)
			out.PriorDefects = formatProductDefects(priorCrit.Defects)
			out.PriorPolishSummary = strings.TrimSpace(wf.OutputOf(c, productPolish).Summary)
		}
		return out, nil
	})
	productCritique = wf.NewAgent[ProductCritique, ProductCritiqueOutput](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.Shell()).Labels("code", "critique")
	productPolish = wf.NewAgent[ProductPolish, ProductPolishOutput](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Writable(), wf.Shell()).GitAuthority(GitAuthorityFor()).Labels("code", "critique")
	productCritiqueVerify := wf.NewAgent[ProductCritiqueVerify, ProductCritiqueOutput](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Shell(), wf.ForkFrom(productPolish)).Labels("code", "critique")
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
		round := fmt.Sprintf("%d", 1+c.Count(productCritiqueRound))
		slug := c.Param(slugP)
		polishWT := path.Join(".worktrees/super-auto", slug+"-polish-r"+round)
		polishBranch := topSkillBranchPrefix + slug + "-polish-r" + round
		return productPolishPrepOut{
			Round:           round,
			PolishWorktree:  polishWT,
			Workdir:         polishWT,
			PolishBranch:    polishBranch,
			BaseSHA:         baseSHA,
			SpecPath:        path.Join(polishWT, strings.TrimPrefix(plan.SpecPathString(), "./")),
			SuiteCommand:    pf.SuiteCommand,
			BuildCommand:    pf.BuildCommand,
			CritiqueSummary: strings.TrimSpace(crit.Summary),
			DefectsSummary:  formatProductDefects(crit.Defects),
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
		return productCritiqueExitOut{
			SkipCodeRoast: wf.OptionsOf(c, opts).SkipCodeRoast || pf.SkipCodeRoast,
			Workdir:       pf.WorktreePath,
		}, nil
	})

	// 7. RoastCode (Sub(Roast)) — state name "RoastCode" preserved for eval.py.
	var roastCode *wf.Sub[RoastCode, RoastInput, RoastResult]
	roastCode = wf.NewSub[RoastCode](d, roastChild, func(c wf.Ctx) RoastInput {
		pf := wf.ComputedOf(c, preflight)
		plan := activeDesignPlan(c)
		round := 1 + c.Count(roastRound)
		prev := wf.ChildResult(c, roastCode)
		var prevHead string
		var priorConfirmed []ReportFinding
		if round >= 2 && isCommitID(prev.ReviewedHead) {
			prevHead = prev.ReviewedHead
			priorConfirmed = filterMustFixFindings(prev.Report.Confirmed)
		}
		return RoastInput{
			SingleJudge:       pf.SingleJudge,
			SingleScout:       pf.SingleScout,
			Mode:              ModePR,
			SpecPath:          plan.SpecPathString(),
			Worktree:          pf.WorktreePath,
			Base:              pf.BaseBranch,
			Iteration:         round,
			PrevRoastHead:     prevHead,
			PriorConfirmed:    priorConfirmed,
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
	fixDecision := wf.NewCompute[FixDecision](d, func(c wf.Ctx) (fixDecisionOut, error) {
		pf := wf.ComputedOf(c, preflight)
		rr := wf.ChildResult(c, roastCode)
		round := 1 + c.Count(roastRound)
		fixesDone := c.Count(fixRound)
		baseSHA := rr.ReviewedBase
		if baseSHA == "" {
			baseSHA = pf.BaseCommit
		}
		headSHA := rr.ReviewedHead
		if headSHA == "" {
			headSHA = pf.BaseCommit
		}
		out := fixDecisionOut{
			Round:        round,
			ReviewedHead: rr.ReviewedHead,
			BaseSHA:      baseSHA,
			HeadSHA:      headSHA,
		}

		hasWork := rr.Blocking > 0 || rr.ShouldFix > 0
		if !hasWork || fixesDone >= pf.maxRoastRounds() {
			out.Route = "verify"
			return out, nil
		}

		if c.Count(stepBackCount) == 0 {
			var recurring []string
			priorIDs := map[string]bool{}
			for _, e := range rr.LedgerEntries {
				if e.Round < round {
					priorIDs[e.ID] = true
				}
			}
			pathCount := map[string]int{}
			for _, f := range rr.Report.Confirmed {
				if f.Severity != SeverityBlocking && f.Severity != SeverityShouldFix {
					continue
				}
				if round >= 2 && f.LedgerID != "" && priorIDs[f.LedgerID] {
					recurring = append(recurring, fmt.Sprintf("[%s] %s — %s", f.Severity, f.Location, f.Claim))
				}
				for _, p := range f.Paths {
					pathCount[p.String()]++
				}
			}
			conflictingEdits := false
			for _, cnt := range pathCount {
				if cnt >= 2 {
					conflictingEdits = true
					break
				}
			}
			if (round >= 2 && len(recurring) > 0) || conflictingEdits {
				if len(recurring) == 0 {
					for _, f := range rr.Report.Confirmed {
						if f.Severity == SeverityBlocking || f.Severity == SeverityShouldFix {
							recurring = append(recurring, fmt.Sprintf("[%s] %s — %s", f.Severity, f.Location, f.Claim))
						}
					}
				}
				out.Route = "step-back"
				out.Recurring = strings.Join(recurring, "\n")
				groups, _ := assignFixGroups(rr.Report.Confirmed, 1+fixesDone)
				out.FixTasksPlan = formatFixTasksPlan(groups)
				return out, nil
			}
		}

		out.Route = "fix"
		return out, nil
	})

	// 9. StepBack (conditional max 1/run, Agent, TierStrong)
	stepBack := wf.NewAgent[StepBack, stepBackAdvice](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.NoMCP()).Labels("code")

	// 10. FixTasks (wf.SpawnGraph)
	fixTasks := wf.NewSpawnGraph[FixTasks](d, func(c wf.Ctx) (wf.GraphSpec, error) {
		pf := wf.ComputedOf(c, preflight)
		rr := wf.ChildResult(c, roastCode)
		plan := activeDesignPlan(c)
		sb := wf.OutputOf(c, stepBack)
		spec := groupFindingsIntoFixTasks(
			rr.Report.Confirmed,
			1+c.Count(fixRound),
			sb.Guidance,
			c.Param(slugP),
			plan.SpecPathString(),
			pf.WorktreePath,
			pf.IntegrationBr,
			pf.BaseCommit,
			pf.SuiteCommand,
			pf.BuildCommand,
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
		return summarizeTaskGraph(wf.GraphJoined(c, fixTasks)), nil
	})

	finalFixRoast := wf.NewSub[FinalFixRoast](d, roastChild, func(c wf.Ctx) RoastInput {
		pf := wf.ComputedOf(c, preflight)
		prior := wf.ChildResult(c, roastCode)
		o := wf.OptionsOf(c, opts)
		o.Scouts = ScoutsSame // the final delta gets one regression scout
		return RoastInput{
			RegressionOnly: true,
			SingleJudge:    pf.SingleJudge,
			Mode:           ModePR,
			SpecPath:       activeDesignPlan(c).SpecPathString(),
			Worktree:       pf.WorktreePath,
			Base:           prior.ReviewedHead,
			Target:         prior.ReviewedHead + ".." + pf.IntegrationBr,
			Iteration:      2 + c.Count(roastRound),
			PrevRoastHead:  prior.ReviewedHead,
			PriorConfirmed: filterMustFixFindings(prior.Report.Confirmed),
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

	// 11. VerifySuite (Detached Command) + optional VerifyBuild at tip.
	verifySuite := shell.Command[VerifySuite](d, shell.Run("bash", "-c", `bash -c "$1"`, "verify-suite", "{suite-command}").In("{integrationWorktree}")).
		Key("verify-suite", "{run}").Idempotent().Detached(60 * time.Minute)
	const verifyBuildScript = `cmd=$(cat); if [ -n "$cmd" ]; then bash -c "$cmd"; fi`
	verifyBuild := shell.Command[VerifyBuild](d, shell.Run("bash", "-c", verifyBuildScript, "verify-build").WithStdin("{buildCmd}").In("{integrationWorktree}"))

	// 12. Assess (Compute — sw-tr6z.9)
	tipHeadObs := git.RevParse("{integrationWorktree}", "HEAD")
	ancestorObs := shell.Observe(shell.Run("bash", "-c", `if [ -n "$1" ]; then git merge-base --is-ancestor "$1" HEAD; fi`, "ancestor-check", "{reviewedHead}").In("{integrationWorktree}"))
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
		suiteGreen := suiteRan && c.Count(verifyFailed) == 0 && !wf.EdgeOutcome(c).Failed()
		buildConfigured := pf.BuildCommand != ""
		buildGreen := suiteGreen && (!buildConfigured || c.Count(buildFailed) == 0)
		var suiteErr string
		if !suiteGreen {
			if c.Count(verifyFailed) > 0 {
				suiteErr = "verify suite exited non-zero"
			} else if wf.EdgeOutcome(c).Failed() {
				suiteErr = "status snapshot failed"
			} else {
				suiteErr = "verify suite skipped or failed"
			}
		} else if buildConfigured && c.Count(buildFailed) > 0 {
			suiteErr = "build failed at branch tip"
		}

		rr := wf.ChildResult(c, roastCode)
		roastRan := rr.Verdict != ""
		reviewedSHA := rr.ReviewedHead
		reviewedAncestor := false
		if reviewedSHA != "" {
			if ar, err := wf.Observed(c, ancestorObs); err == nil && ar.Exit == 0 {
				reviewedAncestor = true
			}
		}

		final := wf.ChildResult(c, finalFixRoast)
		if final.Verdict != "" && final.Verdict != Degraded && final.ReviewedHead == tipSHA {
			reviewedSHA = final.ReviewedHead
			reviewedAncestor = true
		}

		tgSum := wf.ComputedOf(c, taskGraphExit)
		ftSum := wf.ComputedOf(c, fixTasksExit)

		fixRanAfterLastRoast := c.Count(fixRound) > c.Count(roastRound)
		landedSet := make(map[string]bool, len(ftSum.LandedTaskIDs))
		for _, id := range ftSum.LandedTaskIDs {
			landedSet[id] = true
		}
		var taskByFindingIdx map[int]string
		if fixRanAfterLastRoast {
			_, taskByFindingIdx = assignFixGroups(rr.Report.Confirmed, c.Count(fixRound))
		}
		var open []ReportFinding
		openByID := make(map[string]int)
		var addressedBlocking, addressedShouldFix int
		for i, cf := range slices.Concat(rr.Report.Confirmed, final.Report.Confirmed) {
			if !mustFixSeverity(string(cf.Severity)) {
				continue
			}
			if i < len(rr.Report.Confirmed) && fixRanAfterLastRoast && landedSet[taskByFindingIdx[i]] {
				if cf.Severity == SeverityBlocking {
					addressedBlocking++
				} else {
					addressedShouldFix++
				}
				continue
			}

			// Keep the stronger finding with its original evidence when two reviews disagree.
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

		var conflicts []ReportedConflict
		if p := wf.OutputOf(c, design); p.RequirementConflict != nil {
			conflicts = append(conflicts, ReportedConflict{Source: "Design", Conflict: *p.RequirementConflict})
		}
		if p := wf.OutputOf(c, designRefine); p.RequirementConflict != nil {
			conflicts = append(conflicts, ReportedConflict{Source: "DesignRefine", Conflict: *p.RequirementConflict})
		}
		if sb := wf.OutputOf(c, stepBack); sb.RequirementConflict != nil {
			conflicts = append(conflicts, ReportedConflict{Source: "StepBack", Conflict: *sb.RequirementConflict})
		}
		conflicts = append(conflicts, tgSum.Conflicts...)
		conflicts = append(conflicts, ftSum.Conflicts...)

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
		if productCritiqueRan && !productCritiquePassedOK {
			switch {
			case c.Count(productCritiqueCapped) > 0:
				productCritiqueReason = "product critique reached round cap (2) without an independent confirming pass after polish"
			case c.Count(productPolishFailed) > 0:
				productCritiqueReason = "product polish failed or was blocked before completing revisions"
			default:
				productCritiqueReason = "product critique failed or was blocked without confirming product readiness"
			}
			critDefects := wf.OutputOf(c, productCritique).Defects
			if v := wf.OutputOf(c, productCritiqueVerify); v.Verdict != "" {
				critDefects = v.Defects
			}
			critBlocking, critShouldFix := productDefectsToFindings(critDefects)
			openBlocking = append(openBlocking, critBlocking...)
			openShouldFix = append(openShouldFix, critShouldFix...)
		}

		reportRef := wf.RefOf(c, reportArt)
		recordsDir := filepath.Dir(reportRef.Path)

		facts := ReadinessFacts{
			Slug:                    c.Param(slugP),
			Goal:                    c.Param(goalP),
			Summary:                 plan.Summary,
			Branch:                  pf.IntegrationBr,
			BaseBranch:              pf.BaseBranch,
			Worktree:                pf.WorktreePath,
			TipSHA:                  tipSHA,
			RecordsDir:              recordsDir,
			BeadOrEpicID:            pf.BeadOrEpicID,
			SuiteGreen:              suiteGreen,
			BuildConfigured:         buildConfigured,
			BuildGreen:              buildGreen,
			SuiteError:              suiteErr,
			SkipCodeRoast:           o.SkipCodeRoast || pf.SkipCodeRoast,
			RoastRan:                roastRan,
			ReviewedSHA:             reviewedSHA,
			ReviewedAncestor:        reviewedAncestor,
			RoastDegraded:           rr.Verdict == Degraded,
			RoastDegradedWhy:        rr.DegradedReason,
			SkipProductCritique:     o.SkipProductCritique || pf.SkipProductCritique,
			ProductCritiqueRan:      productCritiqueRan,
			ProductCritiquePassed:   productCritiquePassedOK,
			ProductCritiqueReason:   productCritiqueReason,
			OpenBlocking:            openBlocking,
			OpenShouldFix:           openShouldFix,
			AddressedBlockingCount:  addressedBlocking,
			AddressedShouldFixCount: addressedShouldFix,
			NitCount:                len(rr.Report.Nits) + len(final.Report.Nits),
			PanelGaps:               slices.Concat(rr.PanelGaps, final.PanelGaps),
			TaskGraphFailed:         tgSum.Failed,
			TaskGraphDropped:        tgSum.Dropped,
			FixTasksFailed:          ftSum.Failed,
			FixTasksDropped:         ftSum.Dropped,
			RequirementConflicts:    conflicts,
			StatusReadable:          statusReadable,
			StatusReadError:         statusErr,
			Degraded:                degraded,
		}
		assessment := ComputeAssessment(facts)
		return RenderReport(facts, assessment), nil
	}).Observes(tipHeadObs, ancestorObs, statusSnapObs)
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

	// Workspace -> Design (or ResearchTriage for the triage and hybrid arms)
	if epicRequired {
		workspace.Then(workspace.To(design, "worktree ready").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		))
	} else {
		research := addResearchTriage(d, preflight, goalP, nfrP, slugP, design)
		designRoastR, dossierMerge = addResearchRoast(d, roastChild, preflight, research, designRoastInput, designExit, designRoastGate)
		wsToDesign := workspace.To(design, "worktree ready").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		)
		wsToTriage := workspace.To(research.triage, "worktree ready: research triage").With(
			git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		)
		workspace.Route(func(_ BaseRecord, c wf.Ctx) wf.Edge[Workspace] {
			if ResearchMode(wf.ComputedOf(c, preflight).ResearchMode).triages() {
				return wsToTriage
			}
			return wsToDesign
		}, wsToDesign, wsToTriage)
	}
	workspace.Retry(wf.Attempts(1, workspace.To(stopHard, "workspace setup failed").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, workspace.To(stopHard, "workspace unavailable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, workspace.To(stopHard, "workspace blocked").Ends(endsEnvironment)))

	statusSnapEff := func() wf.Effect {
		return wf.StatusSnapshot(wf.KeyWith("status-snapshot", wf.Template("{slug}"), wf.Template("{run}")), "{records}/"+StatusSnapshotPath, true)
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

	// DesignRoast -> DesignRefine if confirmed Blocking, else DesignExit
	designRoast.Exits(
		wf.OnExit[RoastConverged](designRoast.To(designExit, "design roast converged")),
		wf.OnExit[RoastDegraded](designRoast.To(designExit, "design roast degraded: advisory")),
		wf.OnExit[RoastNotConverged](designRoast.To(designRoastGate, "check blocking findings")),
		wf.OnExit[RoastCapped](designRoast.To(designRoastGate, "check blocking findings")),
	)
	drToRefine := designRoastGate.To(designRefinePrep, "design roast found blocking issues")
	drToExit := designRoastGate.To(designExit, "design roast advisory only")
	designRoastGate.Route(func(g designRoastGateOut, _ wf.Ctx) wf.Edge[DesignRoastGate] {
		if g.Blocking {
			return drToRefine
		}
		return drToExit
	}, drToRefine, drToExit)

	// DesignFeedbackPrep -> DesignRefinePrep -> DesignRefine
	designFeedbackPrep.ThenTo(designRefinePrep, "design feedback read")
	designFeedbackPrep.Retry(wf.Attempts(1, designFeedbackPrep.To(stopHard, "design feedback read failed").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, designFeedbackPrep.To(stopHard, "design feedback read unavailable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, designFeedbackPrep.To(stopHard, "design feedback read blocked").Ends(endsEnvironment)))

	designRefinePrep.ThenTo(designRefine, "design refine inputs ready")
	wf.MaxVisits(wf.Const(3), designRefine.To(stopHard, "design revision limit reached").Ends(endsCap))
	designRefine.Spec(
		tieredPromptTemplate(
			stateOf(d, "DesignRefine"),
			SkillPrompt("super-design/design-prompt.tmpl.md"),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.OptionalInput(wf.Untrusted("DESIGN_FINDINGS", wf.OutField(designRefinePrep, "findings"))),
			wf.OptionalInput(wf.Untrusted("DESIGN_FEEDBACK", wf.OutField(designRefinePrep, "feedback"))),
			wf.As("PRIOR_PLAN", wf.OutField(designRefinePrep, "priorPlan")),
			researchDossierInput(preflight),
			wf.ModelClass(),
		).Section("refine"),
		wf.Attempts(3, designRefine.To(designExit, "design refine exhausted: proceed with initial plan")).
			OnClass(wf.Blocked, designRefine.To(designExit, "design refine blocked: proceed with initial plan")),
		designPlanCheck(),
	)
	drfToConflict := designRefine.To(assess, "requirement conflict in design refine").Optional().With(statusSnapEff())
	drfToExit := designRefine.To(designExit, "refined design ready").With(designRefineDone.Inc())
	designRefine.Route(func(p DesignPlan, _ wf.Ctx) wf.Edge[DesignRefine] {
		if p.RequirementConflict != nil {
			return drfToConflict
		}
		return drfToExit
	}, drfToConflict, drfToExit)

	// DesignExit -> (DesignGate | SpecExplorePrep)
	deToGate := designExit.To(designGate, "interactive design: await approval").With(
		designGateCount.Inc(),
		writeDesignGateBriefEffect(),
	)
	deToGraph := designExit.To(specExplorePrep, "autonomous design: task graph")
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
		wf.On(DesignGateApprove, designGate.To(specExplorePrep, "design approved")),
		wf.On(DesignGateRevise, designGate.To(designFeedbackPrep, "revise design").With(designReviseCount.Inc())),
		wf.On(DesignGateAbort, designGate.To(stopHard, "design aborted").Ends(wf.Stopped, endsHuman)),
	)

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

	// TaskGraph -> TaskGraphExit -> (Assess | ProductCritiquePrep | VerifySuite | RoastCode)
	taskGraph.Join(wf.AllSettled(), taskGraph.To(taskGraphExit, "task graph settled"), taskGraph.To(taskGraphExit, "task graph partial"))
	tgToConflict := taskGraphExit.To(assess, "requirement conflict in task graph").Optional().With(statusSnapEff())
	tgToCritique := taskGraphExit.To(productCritiquePrep, "product critique")
	tgToVerify := taskGraphExit.To(verifySuite, "skip product critique and code roast: verify suite")
	tgToRoast := taskGraphExit.To(roastCode, "skip product critique: code roast")
	taskGraphExit.Route(func(s taskGraphSummary, c wf.Ctx) wf.Edge[TaskGraphExit] {
		if len(s.Conflicts) > 0 {
			return tgToConflict
		}
		o := wf.OptionsOf(c, opts)
		pf := wf.ComputedOf(c, preflight)
		if !o.SkipProductCritique && !pf.SkipProductCritique {
			return tgToCritique
		}
		if o.SkipCodeRoast || pf.SkipCodeRoast {
			return tgToVerify
		}
		return tgToRoast
	}, tgToConflict, tgToCritique, tgToVerify, tgToRoast)

	// ProductCritiquePrep -> (ProductCritique [round 1] | ProductCritiqueVerify [round 2, ForkFrom ProductPolish]) -> (ProductPolish... | ProductCritiqueExit)
	pcpToCritique := productCritiquePrep.To(productCritique, "product critique inputs ready")
	pcpToVerify := productCritiquePrep.To(productCritiqueVerify, "post-polish product critique inputs ready")
	productCritiquePrep.Route(func(_ productCritiquePrepOut, c wf.Ctx) wf.Edge[ProductCritiquePrep] {
		if c.Count(productCritiqueRound) > 0 {
			return pcpToVerify
		}
		return pcpToCritique
	}, pcpToCritique, pcpToVerify)
	wf.MaxVisits(wf.Const(1), productCritique.To(productCritiqueExit, "product critique round limit reached").With(productCritiqueCapped.Inc()))

	critiquePrompt := func(stateName string) wf.Prompt {
		return tieredPromptTemplate(
			stateOf(d, stateName),
			SkillPrompt("super-code/product-critique-prompt.tmpl.md"),
			wf.Label("ROUND", wf.OutField(productCritiquePrep, "round")),
			wf.As("CRITIQUE_MODE", wf.OutField(productCritiquePrep, "critiqueMode")),
			wf.Untrusted("GOAL", goalP),
			wf.OptionalInput(wf.Untrusted("NFR", nfrP)),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundBranch("BRANCH", "{integrationBr}"),
			wf.BoundPath("SPEC_PATH", "{integrationWorktree}/{specPath}"),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(productCritiquePrep, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(productCritiquePrep, "buildCommand"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_SUMMARY", wf.OutField(productCritiquePrep, "priorSummary"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_DEFECTS", wf.OutField(productCritiquePrep, "priorDefects"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_POLISH_SUMMARY", wf.OutField(productCritiquePrep, "priorPolishSummary"))),
			wf.LastRefusal(),
			wf.ModelClass(),
			wf.Forked(),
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
		productCritiqueCheck(),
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

	pceToVerify := productCritiqueExit.To(verifySuite, "skip code roast: verify suite")
	pceToRoast := productCritiqueExit.To(roastCode, "code roast")
	productCritiqueExit.Route(func(out productCritiqueExitOut, _ wf.Ctx) wf.Edge[ProductCritiqueExit] {
		if out.SkipCodeRoast {
			return pceToVerify
		}
		return pceToRoast
	}, pceToVerify, pceToRoast)

	// RoastCode -> FixDecision
	roastCode.Exits(
		wf.OnExit[RoastConverged](roastCode.To(fixDecision, "roast converged")),
		wf.OnExit[RoastNotConverged](roastCode.To(fixDecision, "roast found findings")),
		wf.OnExit[RoastCapped](roastCode.To(fixDecision, "roast capped")),
		wf.OnExit[RoastDegraded](roastCode.To(fixDecision, "roast degraded")),
	)

	// FixDecision -> (VerifySuite | StepBack | FixTasks)
	fdToVerify := fixDecision.To(verifySuite, "clean or capped: verify suite")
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

	// StepBack (max 1/run)
	wf.MaxVisits(wf.Const(1), stepBack.To(fixTasks, "step-back limit reached: proceed to fix tasks"))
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
			OnClass(wf.Blocked, stepBack.To(fixTasks, "step-back blocked: proceed to fix tasks")),
	)
	sbToConflict := stepBack.To(assess, "requirement conflict in step-back").Optional().With(statusSnapEff())
	sbToFix := stepBack.To(fixTasks, "step-back advice ready")
	stepBack.Route(func(a stepBackAdvice, _ wf.Ctx) wf.Edge[StepBack] {
		if a.RequirementConflict != nil {
			return sbToConflict
		}
		return sbToFix
	}, sbToConflict, sbToFix)

	// FixTasks -> FixTasksExit -> (Assess | VerifySuite | RoastCode | FinalFixRoast)
	fixTasks.Join(wf.AllSettled(), fixTasks.To(fixTasksExit, "fix tasks settled"), fixTasks.To(fixTasksExit, "fix tasks partial"))
	ftToConflict := fixTasksExit.To(assess, "requirement conflict in fix tasks").Optional().With(statusSnapEff())
	ftToVerify := fixTasksExit.To(verifySuite, "final fix round settled: verify suite").With(fixRound.Inc())
	ftToRoast := fixTasksExit.To(roastCode, "re-roast after fixes").With(fixRound.Inc(), roastRound.Inc())
	ftToFinal := fixTasksExit.To(finalFixRoast, "review the landed final fix delta").With(fixRound.Inc())
	fixTasksExit.Route(func(s taskGraphSummary, c wf.Ctx) wf.Edge[FixTasksExit] {
		if len(s.Conflicts) > 0 {
			return ftToConflict
		}
		pf := wf.ComputedOf(c, preflight)
		if 1+c.Count(fixRound) >= pf.maxRoastRounds() {
			if s.Landed > 0 && !pf.SkipCodeRoast && !wf.OptionsOf(c, opts).SkipCodeRoast &&
				isCommitID(wf.ChildResult(c, roastCode).ReviewedHead) {
				return ftToFinal
			}
			return ftToVerify
		}
		return ftToRoast
	}, ftToConflict, ftToVerify, ftToRoast, ftToFinal)

	finalToVerify := finalFixRoast.To(verifySuite, "final fix delta review settled: verify suite")
	finalFixRoast.Exits(
		wf.OnExit[RoastConverged](finalToVerify),
		wf.OnExit[RoastNotConverged](finalToVerify),
		wf.OnExit[RoastCapped](finalToVerify),
		wf.OnExit[RoastDegraded](finalToVerify),
	)

	// VerifySuite -> (VerifyBuild -> Assess | Assess) (always proceeds to Assess with status snapshot)
	vsToBuildGreen := verifySuite.To(verifyBuild, "verify suite passed: run build check").With(verifyRan.Inc())
	vsToAssessGreen := verifySuite.To(assess, "verify suite passed").Optional().With(statusSnapEff(), verifyRan.Inc())
	vsToAssessRed := verifySuite.To(assess, "verify suite failed").Optional().With(statusSnapEff(), verifyRan.Inc(), verifyFailed.Inc())
	verifySuite.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[VerifySuite] {
		if r.Exit != 0 {
			return vsToAssessRed
		}
		if wf.ComputedOf(c, preflight).BuildCommand != "" {
			return vsToBuildGreen
		}
		return vsToAssessGreen
	}, vsToBuildGreen, vsToAssessGreen, vsToAssessRed)
	verifySuite.Retry(wf.Attempts(1, vsToAssessRed).OnClass(wf.Blocked, vsToAssessRed).OnClass(wf.Unavailable, vsToAssessRed))

	vbToAssessGreen := verifyBuild.To(assess, "verify build passed").Optional().With(statusSnapEff())
	vbToAssessRed := verifyBuild.To(assess, "verify build failed").Optional().With(statusSnapEff(), buildFailed.Inc())
	verifyBuild.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[VerifyBuild] {
		if r.Exit == 0 {
			return vbToAssessGreen
		}
		return vbToAssessRed
	}, vbToAssessGreen, vbToAssessRed)
	verifyBuild.Retry(wf.Attempts(1, vbToAssessRed).OnClass(wf.Blocked, vbToAssessRed).OnClass(wf.Unavailable, vbToAssessRed))

	// Assess -> Finish (atomic single write of report.md, assessment.json, handback.md)
	writeRecordEffect := func(keyName, recPath, tmplField string) wf.Effect {
		return shell.Effect(
			wf.KeyWith(keyName, wf.Template("{slug}"), wf.Template("{run}")),
			shell.RunWith("bash", "-c", atomicWriteRecordScript, keyName, effectRecordPath(recPath)).WithStdinTemplate(wf.Template("{"+tmplField+"}")),
		)
	}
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
