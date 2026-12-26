package superauto

import (
	"path"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	EntrySuperAuto   = "superauto"
	EntrySuperCode   = "supercode"
	EntrySuperDesign = "superdesign"
	EntrySuperRoast  = "superroast"
)

const RoastDefaultCap = 3

type (
	EntryInput  struct{}
	EntryResult struct {
		EpicID         string `json:"epicId" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		RootAcceptance string `json:"rootAcceptance,omitempty"`
	}
	roastPre struct {
		Mode        RoastMode `json:"mode"`
		Target      string    `json:"target"`
		SpecPath    string    `json:"specPath,omitempty"`
		Worktree    string    `json:"worktree,omitempty"`
		Base        string    `json:"base"`
		Profile     string    `json:"profile,omitempty"`
		Cap         int       `json:"cap"`
		SkipJudging bool      `json:"skipJudging,omitempty"`
		SingleJudge bool      `json:"singleJudge,omitempty"`
		SingleScout bool      `json:"singleScout,omitempty"`
		MinSeverity string    `json:"minSeverity,omitempty"`
		NFR         string    `json:"nfr,omitempty"`
	}
)

// SuperCode is the supercode entry sharing the collapsed development workflow.
func SuperCode() *wf.Def {
	return buildDevelopmentDef(EntrySuperCode, describeDevelopment, true)
}

// SuperDesign is the superdesign entry: Preflight -> Workspace -> Design ->
// optional DesignRoast -> conditional DesignRefine -> Done.
func SuperDesign() *wf.Def {
	type (
		Preflight          struct{}
		Workspace          struct{}
		Design             struct{}
		DesignTrimPrep     struct{}
		DesignTrim         struct{}
		DesignTrimPromote  struct{}
		DesignTrimRoute    struct{}
		DesignRoast        struct{}
		DesignRoastGate    struct{}
		DesignStepBack     struct{}
		DesignFeedbackPrep struct{}
		DesignRefinePrep   struct{}
		DesignRefine       struct{}
		DesignExit         struct{}
		DesignGate         struct{}
		Done               struct{}
		StopHard           struct{}
	)

	d := wf.New(EntrySuperDesign).Version(2).Assets(buildAssets()).Describe(describeDesign)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	d.Param(measurementExecutableParam).Path(wf.WorkspaceRelative)

	opts := wf.Options[Options](d)
	goalP := d.Param("goal")
	beadP := d.Param(BeadIDParam)
	epicP := d.Param(EpicParam)
	slugP := d.Param("slug")
	runTagP := d.Param("runTag")
	repoP := d.Param("repo")
	baseP := d.Param("base")
	toolsP := d.Param("tools")
	judgeCapP := d.Param(JudgeCapParam)
	depthP := d.Param(DepthParam)
	designRoastP := d.Param(DesignRoastParam)
	designModeP := d.Param(DesignModeParam)
	minSevP := d.Param(MinSeverityParam)
	nfrP := d.Param(NFRParam)
	skillVerP := d.Param("skillVersion")
	networkP := d.Param("network")
	cacheP := d.Param("toolchainCache")
	measP := d.Param(measurementExecutableParam)
	designResearchP := d.Param(DesignResearchParam)
	researchCapP := d.Param(ResearchCapParam)
	spikeCapP := d.Param(SpikeCapParam)
	d.RunKey(slugP)

	designGateCount := d.Counter("designGateCount")
	designReviseCount := d.Counter("designReviseCount")
	designRefineDone := d.Counter("designRefineDone")
	designRoastRound := d.Counter("designRoastRound")
	designStepBackCount := d.Counter("designStepBackCount")
	designStepBackDone := d.Counter("designStepBackDone")
	designTrimVisit := d.Counter("designTrimVisit")
	designTrimApplied := d.Counter("designTrimApplied")

	roastChild := Roast()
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
		designCfg := resolvePhaseRoast(DesignRoastParam, c.Param(designRoastP), c.Param(depthP), DefaultDesignRoast)
		pf := preflightInfo{
			BaseBranch:           c.Param(baseP),
			BaseCommit:           strings.TrimSpace(mb),
			BeadOrEpicID:         beadOrEpic,
			WorktreePath:         path.Join(".worktrees/super-auto", slug),
			IntegrationBr:        topSkillBranchPrefix + slug,
			JudgeCap:             judgeCapValue(c.Param(judgeCapP)),
			MaxRoastRounds:       designCfg.MaxRoastRounds,
			SingleJudge:          designCfg.SingleJudge,
			SingleScout:          designCfg.SingleScout,
			DesignMaxRoastRounds: designCfg.MaxRoastRounds,
			DesignSkipJudging:    designCfg.SkipJudging,
			DesignStepBack:       designCfg.StepBack,
			DesignSingleJudge:    designCfg.SingleJudge,
			DesignSingleScout:    designCfg.SingleScout,
			SkipDesignRoast:      designCfg.Off,
			DesignMode:           normalizeDesignMode(c.Param(designModeP)),
			MinSeverity:          minSeverityValue(c.Param(minSevP)),
			NFR:                  strings.TrimSpace(c.Param(nfrP)),
			SkillVersion:         c.Param(skillVerP),
			Network:              c.Param(networkP),
			ToolchainCache:       c.Param(cacheP),
			Tools:                c.Param(toolsP),
			RunTag:               c.Param(runTagP),
			MeasurementExec:      c.Param(measP),
		}
		applyResearch(&pf, c.Param(designResearchP), c.Param(researchCapP), c.Param(spikeCapP), slug)
		return pf, nil
	}).Observes(baseProbe)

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
			if pf.ResearchMode != "" {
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
		if pf.ResearchMode != "" {
			r = wf.ChildResult(c, designRoastR)
			dm := wf.ComputedOf(c, dossierMerge)
			hasRefuted = dm.HasRefuted
			refutedSummary = dm.RefutedSummary
		}
		return buildDesignRoastGate(r, hasRefuted, refutedSummary, activeDesignPlan(c), round, pf.DesignStepBack, c.Count(designStepBackCount)), nil
	})
	designStepBack := newDesignStepBackAgent[DesignStepBack](d)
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

	done := wf.NewTerminal[Done](d, wf.Success)
	done.PartialWhen(func(c wf.Ctx) bool {
		if rp := wf.OutputOf(c, designRefine); rp.RequirementConflict != nil {
			return true
		}
		if dsb := wf.OutputOf(c, designStepBack); dsb.RequirementConflict != nil {
			return true
		}
		return wf.OutputOf(c, design).RequirementConflict != nil
	})
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)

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

	research := addResearchTriage(d, preflight, goalP, nfrP, slugP, design)
	designRoastR, dossierMerge = addResearchRoast(d, roastChild, preflight, research, designRoastRound, designRoastInput, designExit, designRoastGate)
	wsToDesign := workspace.To(design, "worktree ready").With(
		git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		linkWorktreeNodeModulesEffect(wf.KeyWith("wt-node-modules", wf.Template("{slug}")), topWorktreePath),
	)
	wsToTriage := workspace.To(research.triage, "worktree ready: research triage").With(
		git.WorktreeAdd(wf.KeyOf("worktree", "{slug}"), topWorktreePath, topSkillBranchPrefix+"{slug}", "{base}"),
		linkWorktreeNodeModulesEffect(wf.KeyWith("wt-node-modules", wf.Template("{slug}")), topWorktreePath),
	)
	workspace.Route(func(_ BaseRecord, c wf.Ctx) wf.Edge[Workspace] {
		if ResearchMode(wf.ComputedOf(c, preflight).ResearchMode).triages() {
			return wsToTriage
		}
		return wsToDesign
	}, wsToDesign, wsToTriage)
	workspace.Retry(wf.Attempts(1, workspace.To(stopHard, "workspace failed").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, workspace.To(stopHard, "workspace unavailable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, workspace.To(stopHard, "workspace blocked").Ends(endsEnvironment)))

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
	dToConflict := design.To(done, "requirement conflict in design")
	dToTrim := design.To(designTrimPrep, "design reverse-coverage check")
	design.Route(func(p DesignPlan, _ wf.Ctx) wf.Edge[Design] {
		if p.RequirementConflict != nil {
			return dToConflict
		}
		return dToTrim
	}, dToConflict, dToTrim)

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
	dtToRoastR := designTrimRoute.To(designRoastR, "design roast with research")
	dtToExit := designTrimRoute.To(designExit, "skip design roast: check design gate")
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
	dsbToConflict := designStepBack.To(done, "requirement conflict in design step-back")
	dsbToRefine := designStepBack.To(designRefinePrep, "design step-back advice ready").With(designStepBackDone.Inc())
	designStepBack.Route(func(a designStepBackAdvice, _ wf.Ctx) wf.Edge[DesignStepBack] {
		if a.RequirementConflict != nil {
			return dsbToConflict
		}
		return dsbToRefine
	}, dsbToConflict, dsbToRefine)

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
		wf.Attempts(3, designRefine.To(designExit, "design refine exhausted: keep initial plan")).
			OnClass(wf.Blocked, designRefine.To(designExit, "design refine blocked: keep initial plan")),
		designPlanCheck(),
	)
	drfToConflict := designRefine.To(done, "requirement conflict in design refine")
	drfToRoast := designRefine.To(designRoast, "re-roast refined design").With(designRefineDone.Inc(), designRoastRound.Inc())
	drfToRoastR := designRefine.To(designRoastR, "re-roast refined design with research").With(designRefineDone.Inc(), designRoastRound.Inc())
	drfToExit := designRefine.To(designExit, "refined design ready").With(designRefineDone.Inc())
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

	deToGate := designExit.To(designGate, "interactive design: await approval").With(
		designGateCount.Inc(),
		writeDesignGateBriefEffect(),
	)
	deToDone := designExit.To(done, "autonomous design: complete")
	designExit.Route(func(g designExitOut, _ wf.Ctx) wf.Edge[DesignExit] {
		if g.Interactive {
			return deToGate
		}
		return deToDone
	}, deToGate, deToDone)
	designExit.Retry(wf.Attempts(1, designExit.To(stopHard, "design gate brief write failed").Ends(endsEnvironment)).
		OnClass(wf.Blocked, designExit.To(stopHard, "design gate brief write blocked").Ends(endsEnvironment)).
		OnClass(wf.Unavailable, designExit.To(stopHard, "design gate brief write unavailable").Ends(endsEnvironment)))

	designGate.Answers(
		wf.On(DesignGateApprove, designGate.To(done, "design approved").Ends(wf.Success, "human approved the design")),
		wf.On(DesignGateRevise, designGate.To(designFeedbackPrep, "revise design").With(designReviseCount.Inc())),
		wf.On(DesignGateAbort, designGate.To(stopHard, "design aborted").Ends(wf.Stopped, endsHuman)),
	)

	return d
}

// SuperRoast is the standalone superroast entry.
func SuperRoast() *wf.Def {
	type (
		Preflight struct{}
		RoastRun  struct{}
		Done      struct{}
		StopHard  struct{}
	)

	d := wf.New(EntrySuperRoast).Version(2).Assets(buildAssets()).Describe(describeRoast)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	opts := wf.Options[Options](d)
	modeP := d.Param("mode")
	targetP := d.Param("target")
	worktreeP := d.Param("worktree")
	profileP := d.Param("profile")
	judgeCapP := d.Param(JudgeCapParam)
	depthP := d.Param(DepthParam)
	minSevP := d.Param(MinSeverityParam)
	nfrP := d.Param(NFRParam)
	slugP := d.Param("slug")
	runTagP := d.Param("runTag")
	repoP := d.Param("repo")
	baseP := d.Param("base")
	toolsP := d.Param("tools")
	networkP := d.Param("network")
	cacheP := d.Param("toolchainCache")
	coordP := d.Param(CoordinatorParam)
	coordSrcP := d.Param(CoordinatorSourceParam)
	handoffP := d.Param(HandoffParam)
	d.RunKey(slugP)

	roastChild := Roast()

	pre := wf.NewCompute[Preflight](d, func(c wf.Ctx) (roastPre, error) {
		_ = c.Param(runTagP)
		_ = c.Param(repoP)
		_ = c.Param(toolsP)
		_ = c.Param(networkP)
		_ = c.Param(cacheP)
		_ = c.Param(coordP)
		_ = c.Param(coordSrcP)
		_ = c.Param(handoffP)
		m := RoastMode(c.Param(modeP))
		t := c.Param(targetP)
		var specPath string
		if m == ModeDesign {
			specPath = strings.TrimPrefix(t, "./")
		}
		wt := strings.TrimSpace(c.Param(worktreeP))
		if wt == "" {
			wt = "."
		}
		dCfg := depthValue(c.Param(depthP))
		return roastPre{
			Mode:        m,
			Target:      t,
			SpecPath:    specPath,
			Worktree:    wt,
			Base:        c.Param(baseP),
			Profile:     strings.TrimSpace(c.Param(profileP)),
			Cap:         judgeCapValue(c.Param(judgeCapP)),
			SkipJudging: dCfg.SkipJudging,
			SingleJudge: dCfg.SingleJudge,
			SingleScout: dCfg.SingleScout,
			MinSeverity: minSeverityValue(c.Param(minSevP)),
			NFR:         strings.TrimSpace(c.Param(nfrP)),
		}, nil
	})

	roastRun := wf.NewSub[RoastRun](d, roastChild, func(c wf.Ctx) RoastInput {
		p := wf.ComputedOf(c, pre)
		return RoastInput{
			SinglePass:  true,
			SkipJudging: p.SkipJudging,
			SingleJudge: p.SingleJudge,
			SingleScout: p.SingleScout,
			Mode:        p.Mode,
			SpecPath:    p.SpecPath,
			Worktree:    p.Worktree,
			Base:        p.Base,
			Target:      p.Target,
			Iteration:   1,
			RoundCap:    1,
			Cap:         p.Cap,
			MinSeverity: p.MinSeverity,
			Profile:     p.Profile,
			NFR:         p.NFR,
			Options:     wf.OptionsOf(c, opts),
		}
	}).Labels("roast")

	done := wf.NewTerminal[Done](d, wf.Success)
	done.PartialWhen(func(c wf.Ctx) bool {
		return wf.ChildResult(c, roastRun).Verdict == Degraded
	})
	stopHard := wf.NewTerminal[StopHard](d, wf.Stopped)

	pre.ThenTo(roastRun, "start standalone roast")
	pre.Retry(wf.Attempts(1, pre.To(stopHard, "preflight failed").Ends(endsBadInput)))
	roastRun.Exits(
		wf.OnExit[RoastConverged](roastRun.To(done, "roast converged")),
		wf.OnExit[RoastNotConverged](roastRun.To(done, "roast not converged")),
		wf.OnExit[RoastCapped](roastRun.To(done, "roast capped")),
		wf.OnExit[RoastDegraded](roastRun.To(done, "roast degraded")),
	)

	return d
}
