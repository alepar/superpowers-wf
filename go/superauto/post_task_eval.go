package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	postEvalNodeOracle    = "spec-oracle-eval"
	postEvalNodeCritique  = "product-critique"
	postEvalNodeTestAudit = "test-diff-audit"
	postEvalNodeRoastCode = "roast-code"
)

// PostOracleEvalInput is the input to the read-only spec-oracle-eval SpawnGraph node.
type PostOracleEvalInput struct {
	Slug                string              `json:"slug"`
	OracleEvalReqJSON   string              `json:"oracleEvalReqJson"`
	Freeze              specOracleFreezeOut `json:"freeze"`
	Goal                string              `json:"goal"`
	NFR                 string              `json:"nfr,omitempty"`
	IntegrationWorktree string              `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	FullSpecPath        string              `json:"fullSpecPath"`
	ResearchDossierPath string              `json:"researchDossierPath,omitempty"`
}

// PostOracleEvalResult is yielded by postOracleEvalChild.
type PostOracleEvalResult struct {
	Ran          bool                           `json:"ran"`
	Eval         specOracleEvalOut              `json:"eval"`
	Adjudication *SpecOracleAdjudication        `json:"adjudication,omitempty"`
	Record       *specOracleAdjudicateRecordOut `json:"record,omitempty"`
}

// PostProductCritiqueInput is the input to the read-only product-critique SpawnGraph node.
type PostProductCritiqueInput struct {
	CritiqueMode         RoastDepth `json:"critiqueMode"`
	Goal                 string     `json:"goal"`
	NFR                  string     `json:"nfr,omitempty"`
	RequirementChecklist string     `json:"requirementChecklist,omitempty"`
	IntegrationWorktree  string     `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	IntegrationBranch    string     `json:"integrationBr" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	SpecPath             string     `json:"specPath"`
	FullSpecPath         string     `json:"fullSpecPath"`
	SuiteCommand         string     `json:"suiteCommand"`
	BuildCommand         string     `json:"buildCommand,omitempty"`
}

// PostProductCritiqueResult is yielded by postProductCritiqueChild.
type PostProductCritiqueResult struct {
	Ran    bool                   `json:"ran"`
	Failed bool                   `json:"failed,omitempty"`
	Output *ProductCritiqueOutput `json:"output,omitempty"`
}

// PostTestDiffAuditInput is the input to the read-only test-diff-audit SpawnGraph node.
type PostTestDiffAuditInput struct {
	IntegrationWorktree string `json:"integrationWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	BaseCommit          string `json:"baseCommit" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	FullSpecPath        string `json:"fullSpecPath,omitempty"`
	Goal                string `json:"goal"`
	NFR                 string `json:"nfr,omitempty"`
}

// PostTestDiffAuditResult is yielded by postTestDiffAuditChild.
type PostTestDiffAuditResult struct {
	Ran    bool                `json:"ran"`
	Output TestDiffAuditOutput `json:"output"`
}

type postTaskEvalMergeOut struct {
	PostTaskTipSHA       string                         `json:"postTaskTipSha,omitempty"`
	OracleEval           *specOracleEvalOut             `json:"oracleEval,omitempty"`
	OracleAdjudication   *SpecOracleAdjudication        `json:"oracleAdjudication,omitempty"`
	OracleRecord         *specOracleAdjudicateRecordOut `json:"oracleRecord,omitempty"`
	CritiqueRan          bool                           `json:"critiqueRan,omitempty"`
	CritiqueFailed       bool                           `json:"critiqueFailed,omitempty"`
	CritiqueOut          *ProductCritiqueOutput         `json:"critiqueOut,omitempty"`
	TestAuditRan         bool                           `json:"testAuditRan,omitempty"`
	TestAuditOut         *TestDiffAuditOutput           `json:"testAuditOut,omitempty"`
	RoastRan             bool                           `json:"roastRan,omitempty"`
	RoastRes             *RoastResult                   `json:"roastRes,omitempty"`
	MergedFindings       []ReportFinding                `json:"mergedFindings,omitempty"`
	InitialScenariosJSON string                         `json:"initialScenariosJson,omitempty"`
}

func writeRecordEffect(keyName, recPath, tmplField string) wf.Effect {
	return shell.Effect(
		wf.KeyWith(keyName, wf.Template("{slug}"), wf.Template("{run}")),
		shell.RunWith("bash", "-c", atomicWriteRecordScript, keyName, effectRecordPath(recPath)).WithStdinTemplate(wf.Template("{"+tmplField+"}")),
	)
}

func postOracleEvalChild() *wf.Def {
	type (
		SpecOracleEval             struct{}
		SpecOracleAdjudicate       struct{}
		SpecOracleAdjudicateRecord struct{}
		PostOracleEvalDone         struct{}
	)
	d := wf.New(postEvalNodeOracle)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	evalObs := observeSpecOracleEval("oracleEvalReqJson")
	specOracleEval := wf.NewCompute[SpecOracleEval](d, func(c wf.Ctx) (specOracleEvalOut, error) {
		in := wf.InputOf[PostOracleEvalInput](c)
		res, err := wf.Observed(c, evalObs)
		out := decodeSpecOracleEval(res, err)
		out.Slug = in.Slug
		out.Goal = in.Goal
		out.NFR = in.NFR
		out.IntegrationWorktree = in.IntegrationWorktree
		out.FullSpecPath = in.FullSpecPath
		out.ResearchDossierPath = in.ResearchDossierPath
		return out, nil
	}).Observes(evalObs)

	specOracleAdjudicate := wf.NewAgent[SpecOracleAdjudicate, SpecOracleAdjudication](d).
		Dispatch(wf.ModelTier(wf.TierStrong), wf.Shell(), wf.NoMCP()).
		Labels("code", "oracle")

	specOracleAdjudicateRecord := wf.NewCompute[SpecOracleAdjudicateRecord](d, func(c wf.Ctx) (specOracleAdjudicateRecordOut, error) {
		in := wf.InputOf[PostOracleEvalInput](c)
		rec := buildSpecOracleAdjudicateRecord(
			wf.OutputOf(c, specOracleAdjudicate),
			in.Freeze,
			wf.ComputedOf(c, specOracleEval),
		)
		rec.Slug = in.Slug
		return rec, nil
	})
	done := wf.NewTerminal[PostOracleEvalDone](d, wf.Success)

	soeToAdjudicate := specOracleEval.To(specOracleAdjudicate, "adjudicate failing spec oracle cases").With(
		writeRecordEffect("write-spec-oracle-eval", SpecOracleEvalPath, "evalJson"),
	)
	soeToDone := specOracleEval.To(done, "spec oracle green").With(
		writeRecordEffect("write-spec-oracle-eval", SpecOracleEvalPath, "evalJson"),
	)
	specOracleEval.Route(func(o specOracleEvalOut, _ wf.Ctx) wf.Edge[SpecOracleEval] {
		if len(o.FailingCaseIDs) > 0 {
			return soeToAdjudicate
		}
		return soeToDone
	}, soeToAdjudicate, soeToDone)
	soeFallback := specOracleEval.To(done, "spec oracle eval failed: proceed")
	specOracleEval.Retry(wf.Attempts(1, soeFallback).OnClass(wf.Blocked, soeFallback).OnClass(wf.Unavailable, soeFallback))

	wf.MaxVisits(wf.Const(1), specOracleAdjudicate.To(done, "spec oracle adjudication limit reached"))
	specOracleAdjudicate.Spec(
		tieredPromptTemplate(
			stateOf(d, "SpecOracleAdjudicate"),
			SkillPrompt("super-code/spec-oracle-adjudicate-prompt.tmpl.md"),
			wf.Untrusted("GOAL", wf.OutField(specOracleEval, "goal")),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(specOracleEval, "nfr"))),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundPath("SPEC_PATH", "{fullSpecPath}"),
			wf.BoundPath("ORACLE_DIR", inRecords(SpecOracleDirPath)),
			wf.Untrusted("FAILING_CASES_JSON", wf.OutField(specOracleEval, "failingCasesJson")),
			wf.OptionalInput(wf.Untrusted("RESEARCH_DOSSIER_PATH", wf.OutField(specOracleEval, "researchDossierPath"))),
			wf.LastRefusal(),
			wf.ModelClass(),
		),
		wf.Attempts(2, specOracleAdjudicate.To(done, "spec oracle adjudicate exhausted: proceed")).
			OnClass(wf.Blocked, specOracleAdjudicate.To(done, "spec oracle adjudicate blocked: proceed")).
			OnClass(wf.Unavailable, specOracleAdjudicate.To(done, "spec oracle adjudicate unavailable: proceed")),
		specOracleAdjudicationCheck(specOracleEval),
	)
	specOracleAdjudicate.ThenTo(specOracleAdjudicateRecord, "record spec oracle adjudication")

	specOracleAdjudicateRecord.Then(specOracleAdjudicateRecord.To(done, "spec oracle adjudication persisted").With(
		writeRecordEffect("write-spec-oracle-adjudication", SpecOracleAdjudicatePath, "adjudicationJson"),
	))
	soarFallback := specOracleAdjudicateRecord.To(done, "spec oracle adjudication write failed: proceed")
	specOracleAdjudicateRecord.Retry(wf.Attempts(1, soarFallback).OnClass(wf.Blocked, soarFallback).OnClass(wf.Unavailable, soarFallback))

	wf.Yield(done, func(c wf.Ctx) PostOracleEvalResult {
		eval := wf.ComputedOf(c, specOracleEval)
		if eval.EvalJSON == "" && !eval.Ran && !eval.EvalUnavailable {
			eval = specOracleEvalOut{
				Ran:               false,
				EvalUnavailable:   true,
				UnavailableReason: "spec oracle evaluation did not complete",
				IntegrityOK:       true,
			}
		}
		adj := wf.OutputOf(c, specOracleAdjudicate)
		rec := wf.ComputedOf(c, specOracleAdjudicateRecord)
		var adjPtr *SpecOracleAdjudication
		if len(adj.Judgments) > 0 || strings.TrimSpace(adj.Summary) != "" {
			adjPtr = &adj
		}
		var recPtr *specOracleAdjudicateRecordOut
		if rec.AdjudicationJSON != "" || len(rec.Findings) > 0 || len(rec.WaivedCaseIDs) > 0 {
			recPtr = &rec
		}
		return PostOracleEvalResult{
			Ran:          eval.Ran,
			Eval:         eval,
			Adjudication: adjPtr,
			Record:       recPtr,
		}
	})

	return wf.Typed[PostOracleEvalInput, PostOracleEvalResult](d).Def()
}

func postProductCritiqueChild() *wf.Def {
	type (
		ProductCritiquePrep     struct{}
		ProductCritique         struct{}
		PostProductCritiqueDone struct{}
	)
	d := wf.New(postEvalNodeCritique)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)
	wf.NewEnum(d, "product-critique-mode", DepthQuick, DepthStandard, DepthDeep)

	critiqueFailed := d.Counter("critiqueFailed")

	prep := wf.NewCompute[ProductCritiquePrep](d, func(c wf.Ctx) (productCritiquePrepOut, error) {
		in := wf.InputOf[PostProductCritiqueInput](c)
		mode := in.CritiqueMode
		if mode != DepthQuick && mode != DepthStandard && mode != DepthDeep {
			mode = DefaultProductCritique
		}
		fullSpec := in.FullSpecPath
		if strings.TrimSpace(fullSpec) == "" {
			fullSpec = in.IntegrationWorktree
		}
		return productCritiquePrepOut{
			Round:                "1",
			CritiqueMode:         mode,
			Goal:                 in.Goal,
			NFR:                  in.NFR,
			Worktree:             in.IntegrationWorktree,
			Branch:               in.IntegrationBranch,
			SpecPath:             in.SpecPath,
			FullSpecPath:         fullSpec,
			SuiteCommand:         in.SuiteCommand,
			BuildCommand:         in.BuildCommand,
			RequirementChecklist: in.RequirementChecklist,
		}, nil
	})
	productCritique := wf.NewAgent[ProductCritique, ProductCritiqueOutput](d).
		Dispatch(wf.ModelTier(wf.TierStrong), wf.Shell()).
		Labels("critique")
	done := wf.NewTerminal[PostProductCritiqueDone](d, wf.Success)

	prep.ThenTo(productCritique, "product critique inputs ready")
	pcpFallback := prep.To(done, "product critique prep unavailable: proceed").With(critiqueFailed.Inc())
	prep.Retry(wf.Attempts(1, pcpFallback).OnClass(wf.Blocked, pcpFallback).OnClass(wf.Unavailable, pcpFallback))

	wf.MaxVisits(wf.Const(1), productCritique.To(done, "product critique round limit reached"))
	productCritique.Spec(
		tieredPromptTemplate(
			stateOf(d, "ProductCritique"),
			SkillPrompt("super-code/product-critique-prompt.tmpl.md"),
			wf.Label("ROUND", wf.OutField(prep, "round")),
			wf.As("CRITIQUE_MODE", wf.OutField(prep, "critiqueMode")),
			wf.Untrusted("GOAL", wf.OutField(prep, "goal")),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(prep, "nfr"))),
			wf.OptionalInput(wf.Untrusted("REQUIREMENT_CHECKLIST", wf.OutField(prep, "requirementChecklist"))),
			wf.BoundPath("WORKTREE", "{integrationWorktree}"),
			wf.BoundBranch("BRANCH", "{integrationBr}"),
			wf.BoundPath("SPEC_PATH", "{fullSpecPath}"),
			wf.Untrusted("SUITE_COMMAND", wf.OutField(prep, "suiteCommand")),
			wf.OptionalInput(wf.Untrusted("BUILD_COMMAND", wf.OutField(prep, "buildCommand"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_SUMMARY", wf.OutField(prep, "priorSummary"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_DEFECTS", wf.OutField(prep, "priorDefects"))),
			wf.OptionalInput(wf.Untrusted("PRIOR_FIX_SUMMARY", wf.OutField(prep, "priorFixSummary"))),
			wf.OptionalInput(wf.Untrusted("SCENARIO_REPLAY_RESULTS", wf.OutField(prep, "scenarioReplaySummary"))),
			wf.LastRefusal(),
			wf.ModelClass(),
		),
		wf.Attempts(2, productCritique.To(done, "product critique exhausted: proceed").With(critiqueFailed.Inc())).
			OnClass(wf.Blocked, productCritique.To(done, "product critique blocked: proceed").With(critiqueFailed.Inc())).
			OnClass(wf.Unavailable, productCritique.To(done, "product critique unavailable: proceed").With(critiqueFailed.Inc())),
		productCritiqueCheck(prep),
	)
	productCritique.ThenTo(done, "product critique completed")

	wf.Yield(done, func(c wf.Ctx) PostProductCritiqueResult {
		out := wf.OutputOf(c, productCritique)
		failed := c.Count(critiqueFailed) > 0 || strings.TrimSpace(out.Verdict) == ""
		var outPtr *ProductCritiqueOutput
		if strings.TrimSpace(out.Verdict) == "pass" || strings.TrimSpace(out.Verdict) == "revise" {
			outPtr = &out
		}
		return PostProductCritiqueResult{
			Ran:    true,
			Failed: failed,
			Output: outPtr,
		}
	})

	return wf.Typed[PostProductCritiqueInput, PostProductCritiqueResult](d).Def()
}

func postTestDiffAuditChild() *wf.Def {
	type (
		TestDiffAuditPrep     struct{}
		TestDiffAudit         struct{}
		PostTestDiffAuditDone struct{}
	)
	d := wf.New(postEvalNodeTestAudit)
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	auditSubmitted := d.Counter("auditSubmitted")
	testDiffAuditObs := observeTestDiffAudit()
	prep := wf.NewCompute[TestDiffAuditPrep](d, func(c wf.Ctx) (testDiffAuditPrepOut, error) {
		in := wf.InputOf[PostTestDiffAuditInput](c)
		res, err := wf.Observed(c, testDiffAuditObs)
		out := decodeTestDiffAudit(in.FullSpecPath, res, err)
		out.Goal = in.Goal
		out.NFR = in.NFR
		return out, nil
	}).Observes(testDiffAuditObs)

	audit := wf.NewAgent[TestDiffAudit, TestDiffAuditOutput](d).
		Dispatch(wf.ModelTier(wf.TierLight), wf.NoMCP()).
		Labels("roast", "roast-code")
	done := wf.NewTerminal[PostTestDiffAuditDone](d, wf.Success)

	tdapToAudit := prep.To(audit, "test or harness diff detected: run TierLight audit")
	tdapToDone := prep.To(done, "no test or harness diff: skip audit")
	prep.Route(func(o testDiffAuditPrepOut, _ wf.Ctx) wf.Edge[TestDiffAuditPrep] {
		if o.HasTestDiff {
			return tdapToAudit
		}
		return tdapToDone
	}, tdapToAudit, tdapToDone)
	tdapFallback := prep.To(done, "test diff audit prep unavailable: proceed")
	prep.Retry(wf.Attempts(1, tdapFallback).OnClass(wf.Blocked, tdapFallback).OnClass(wf.Unavailable, tdapFallback))

	tdaFallback := audit.To(done, "test diff audit degraded: proceed")
	audit.Spec(
		tieredPromptTemplate(
			stateOf(d, "TestDiffAudit"),
			SkillPrompt("super-roast/test-diff-audit-prompt.tmpl.md"),
			wf.Untrusted("GOAL", wf.OutField(prep, "goal")),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(prep, "nfr"))),
			wf.OptionalInput(wf.Untrusted("SPEC_PATH", wf.OutField(prep, "specPath"))),
			wf.Untrusted("FILES_TEXT", wf.OutField(prep, "filesText")),
			wf.Untrusted("TEST_DIFF", wf.OutField(prep, "testDiff")),
			wf.As("TRUNCATED", wf.OutField(prep, "truncated")),
		),
		wf.Attempts(1, tdaFallback).OnClass(wf.Blocked, tdaFallback).OnClass(wf.Unavailable, tdaFallback),
		testDiffAuditCheck(),
	)
	audit.Then(audit.To(done, "test diff audit complete").With(auditSubmitted.Inc()))

	wf.Yield(done, func(c wf.Ctx) PostTestDiffAuditResult {
		if c.Count(auditSubmitted) > 0 {
			return PostTestDiffAuditResult{
				Ran:    true,
				Output: wf.OutputOf(c, audit),
			}
		}
		return PostTestDiffAuditResult{
			Ran:    false,
			Output: TestDiffAuditOutput{Clean: true, Findings: []TestAuditFinding{}},
		}
	})

	return wf.Typed[PostTestDiffAuditInput, PostTestDiffAuditResult](d).Def()
}

func postRoastCodeChild(roastChild wf.Child[RoastInput, RoastResult]) *wf.Def {
	type (
		RoastCode         struct{}
		PostRoastCodeDone struct{}
	)
	d := wf.New("post-roast-code")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	sub := wf.NewSub[RoastCode](d, roastChild, func(c wf.Ctx) RoastInput {
		return wf.InputOf[RoastInput](c)
	}).Labels("roast", "roast-code")
	done := wf.NewTerminal[PostRoastCodeDone](d, wf.Success)

	sub.Exits(
		wf.OnExit[RoastConverged](sub.To(done, "roast converged")),
		wf.OnExit[RoastNotConverged](sub.To(done, "roast found findings")),
		wf.OnExit[RoastCapped](sub.To(done, "roast capped")),
		wf.OnExit[RoastDegraded](sub.To(done, "roast degraded")),
	)
	wf.Yield(done, func(c wf.Ctx) RoastResult {
		return wf.ChildResult(c, sub)
	})

	return wf.Typed[RoastInput, RoastResult](d).Def()
}

func testAuditFindingsToFindings(findings []TestAuditFinding) []ReportFinding {
	if len(findings) == 0 {
		return nil
	}
	out := make([]ReportFinding, 0, len(findings))
	for i, f := range findings {
		sev := SeverityShouldFix
		switch f.Kind {
		case "deleted-test", "skipped-test", "harness-edit":
			sev = SeverityBlocking
		}
		loc := strings.TrimSpace(f.Location)
		sum := strings.TrimSpace(f.Summary)
		out = append(out, ReportFinding{
			FindingID: fmt.Sprintf("TA%d", i+1),
			LedgerID:  RoastID("test-diff-audit:"+f.Kind+":"+loc, sum),
			Severity:  sev,
			Location:  loc,
			Paths:     f.Paths,
			Claim:     fmt.Sprintf("[TestDiffAudit %s] %s", f.Kind, oneLine(sum)),
			Evidence:  sum,
		})
	}
	return out
}

func mergePostTaskFindings(roastConfirmed, oracleFindings []ReportFinding, critiqueDefects []ProductDefect, testAudit TestDiffAuditOutput) []ReportFinding {
	critFindings := productDefectsToUnifiedFindings(critiqueDefects)
	var auditFindings []ReportFinding
	if !testAudit.Clean && len(testAudit.Findings) > 0 {
		auditFindings = testAuditFindingsToFindings(testAudit.Findings)
	}
	totalCap := len(roastConfirmed) + len(oracleFindings) + len(critFindings) + len(auditFindings)
	if totalCap == 0 {
		return nil
	}
	out := make([]ReportFinding, 0, totalCap)
	seen := make(map[string]bool, totalCap*2)
	appendUnique := func(list []ReportFinding) {
		for _, f := range list {
			if (f.LedgerID != "" && seen[f.LedgerID]) ||
				(f.FindingID != "" && seen["id:"+f.FindingID]) ||
				(f.OracleCaseID != "" && seen["oracle:"+f.OracleCaseID]) {
				continue
			}
			if f.LedgerID != "" {
				seen[f.LedgerID] = true
			}
			if f.FindingID != "" {
				seen["id:"+f.FindingID] = true
			}
			if f.OracleCaseID != "" {
				seen["oracle:"+f.OracleCaseID] = true
			}
			out = append(out, f)
		}
	}
	appendUnique(roastConfirmed)
	appendUnique(oracleFindings)
	appendUnique(critFindings)
	appendUnique(auditFindings)
	return out
}
