package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

const exampleObligation = `{"requirement":"B1: accepts a valid input","failure":"valid input produces an error","directCheck":"ran the input acceptance test first"}`

func TestObligationFinalReviewReadiness(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		obligation string
		wantReady  bool
	}{
		{"advisory", "", true},
		{"admitted", `,"obligation":` + exampleObligation, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var review FinalReview
			err := json.Unmarshal([]byte(`{"findings":[{"severity":"Blocking","path":"input.go","title":"valid input fails","detail":"reproduced"`+tc.obligation+`}],"checks":[]}`), &review)
			if err != nil {
				t.Fatal(err)
			}
			facts := ReadinessFacts{SuiteGreen: greenSuite(), Collection: Collection{Complete: true}}
			if err := json.Unmarshal([]byte(`{"requireObligation":true}`), &facts); err != nil {
				t.Fatal(err)
			}
			got := Readiness(review, facts)
			if got.Ready != tc.wantReady || len(got.Findings) != 1 || got.Findings[0].Severity != SeverityBlocking {
				t.Fatalf("readiness = %+v, want ready %v with one visible Blocking", got, tc.wantReady)
			}
		})
	}
}

func TestObligationFinishRootClose(t *testing.T) {
	for _, tc := range []struct {
		name     string
		admitted bool
	}{
		{"advisory", false},
		{"admitted", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			finding := roastIn("input.go:1", "valid input fails", SeverityBlocking)
			l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{finding})
			asRecorded(l, &finding)
			raw := l.Render()
			if tc.admitted {
				raw = strings.Replace(raw, `"severity": "Blocking"`, `"obligation": `+exampleObligation+`, "severity": "Blocking"`, 1)
			}
			finishLedgerIs(t, raw)
			sk := skillsRootDir(t)
			world := finishWorld(sk)
			finishWorldSetup(world)
			params := finishParams(t)
			params["skillVersion"] = "test"
			harness := finishHarnessWithInput(false, readyReview, func(in FinishInput) FinishInput {
				if err := json.Unmarshal([]byte(`{"requireObligation":true}`), &in.Options); err != nil {
					panic(err)
				}
				return in
			})
			steps := []wftest.Step{wftest.Resume()}
			if tc.admitted {
				steps = append(steps, wftest.AnswerAt("finish/FindingDecision", string(findingKeepAndFile)))
			}
			steps = append(steps, wftest.AnswerAt("finish/Menu", "merge"))
			tr := wftest.New(harness, wftest.WithAssets(sk), wftest.WithParams(params), wftest.WithWorld(world), wftest.WithTB(t)).Run(steps...)
			if tr.Terminal() != "finishHMerged" || rootCloseApplied(world) == tc.admitted {
				t.Fatalf("terminal %s, root closed %v, route %v", tr.Terminal(), rootCloseApplied(world), tr.Route())
			}
			lines := rootLines(world)
			if len(lines) < 2 {
				t.Fatalf("pending and acceptance lines required, got %q", lines)
			}
			for _, line := range lines {
				if strings.Contains(line, finding.ID) != tc.admitted {
					t.Errorf("root line %q, want finding visible as a close reason: %v", line, tc.admitted)
				}
			}
		})
	}
}

func TestObligationTaskReview(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name    string
		mode    bool
		mixed   bool
		wantFix bool
	}{
		{"advisory", true, false, false},
		{"mixed", true, true, true},
		{"standalone policy", false, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			verdict := codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1, Reason: "advisory demand should never reach the fixer"}
			if tc.mixed {
				raw := `{"demands":[{"reason":"advisory demand should never reach the fixer"},{"reason":"required input check fails", "obligation":` + exampleObligation + `}]}`
				if err := json.Unmarshal([]byte(raw), &verdict); err != nil {
					t.Fatal(err)
				}
			}
			world := newGateWorld()
			newTracker(world, trackedBead{ID: "t1"})
			steps := []wftest.Step{
				wftest.SubmitAt("Implement", codeImplOut{Status: implDone, Head: headH1}),
				wftest.SubmitAt("Review", verdict),
			}
			if tc.wantFix {
				steps = append(steps, wftest.SubmitAt("Fix", codeFixOut{Status: fixDone, Head: headH2}))
			}
			tr := wftest.New(codeHarnessOwner(false, "caller", tc.mode), wftest.WithOptions(Options{Autonomous: true}),
				wftest.WithAssets(taskPromptsRoot(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(world)), wftest.WithTB(t)).
				Run(append(steps, finishScript()...)...)
			issued, fixed := firstIssued(t, tr)["Fix"]
			if fixed != tc.wantFix {
				t.Fatalf("Fix issued = %v, want %v", fixed, tc.wantFix)
			}
			if tc.mixed && (strings.Contains(issued.Prompt, "advisory demand") || !strings.Contains(issued.Prompt, "required input check fails")) {
				t.Fatalf("mixed review did not deliver only the admitted demand to Fix")
			}
		})
	}
}

func TestObligationRegressionTagDoesNotFileAdvisory(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	r.requireObligation = true
	tr := regressionRun(t, r, twoFindings(), reportSteps()...)
	if issues, _ := regressionEffects(r); len(issues) != 0 {
		t.Errorf("advisory regression filed %d beads", len(issues))
	}
	if obligationVisits(tr, "RegressionItems") != 0 || tr.Terminal() != "Done" {
		t.Errorf("advisory regression entered repair or failed to finish: %v", tr.Route())
	}
}

func TestObligationCappedPanelKeepsOnlyCoverage(t *testing.T) {
	in := prInput(2)
	if err := json.Unmarshal([]byte(`{"requireObligation":true}`), &in.Options); err != nil {
		t.Fatal(err)
	}
	r := newRoastRun(t, in, []string{"correctness"}, readyOK, false)
	steps := scoutedRound(13, func(i int) string { return "claim " + itoa(i) })
	for range 12 {
		steps = append(steps, panelSteps(false, false, false)[:2]...)
	}
	tr := r.run(append(steps, wftest.SubmitAt("RoastReporter", okReport))...)
	rep := issued(t, tr, "RoastReporter")
	if len(rep) != 1 || !strings.Contains(rep[0].Prompt, `"overflowedFindings":1`) {
		t.Fatal("overflow must remain visible as coverage")
	}
	if routed(tr, "super-roast/RoastConverged") {
		t.Error("panel did not cover all candidates")
	}
	for _, rec := range tr.Journal() {
		if rec.Kind != wf.JournalAccepted || rec.State != "RoastLedgerMerge" {
			continue
		}
		var acc struct{ Output Ledger }
		if err := json.Unmarshal(rec.Data, &acc); err != nil {
			t.Fatal(err)
		}
		if len(acc.Output.Entries) != 0 {
			t.Fatalf("unjudged overflow created %d findings", len(acc.Output.Entries))
		}
		return
	}
	t.Fatal("ledger merge did not run")
}

func TestObligationPromotionAdvisoryDoesNotSpendRepair(t *testing.T) {
	t.Parallel()
	for _, level := range []string{"root", "local"} {
		t.Run(level, func(t *testing.T) {
			params := map[string]string{
				measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available",
				HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt", "runTag": "demo-tag",
			}
			var def *wf.Def
			var world *wftest.World
			var steps []wftest.Step
			review := promoOut{Status: promoIssues, Issues: []string{"invent a cache"}, Rows: []promoRow{}}
			switch level {
			case "root":
				def = designHarness("", func(in DesignInput) DesignInput {
					if err := json.Unmarshal([]byte(`{"requireObligation":true}`), &in.Options); err != nil {
						panic(err)
					}
					return in
				})
				world = designWorld(bd.Issue{ID: "l1"})
				steps = promoIssuesSteps()[:2]
				steps = append(steps, wftest.SubmitAt("PromoReview", review))
			case "local":
				def = localDesignHarnessAt(2, func(in LocalDesignInput) LocalDesignInput {
					if err := json.Unmarshal([]byte(`{"requireObligation":true}`), &in.Options); err != nil {
						panic(err)
					}
					return in
				})
				world = localPromotionWorld()
				steps = localDesignSteps()[:2]
				review.Rows = leafRowsForTest("grandchild")
				steps = append(steps, wftest.SubmitAt("LocalPromoReview", review))
			}
			tr := wftest.New(def, wftest.WithParams(params), wftest.WithAssets(skillsRootFor(t)), wftest.WithWorld(world),
				wftest.WithOptions(Options{Autonomous: true}), wftest.WithTB(t)).Run(steps...)
			if obligationVisits(tr, "PromoRoundOpen")+obligationVisits(tr, "LocalPromoRoundOpen") != 0 {
				t.Fatalf("advisory-only review spent a promotion round: %v", tr.Route())
			}
			if obligationVisits(tr, "ApplyPromo")+obligationVisits(tr, "LocalPromote") != 1 {
				t.Fatalf("advisory-only review did not go onward: %v", tr.Route())
			}
		})
	}
}

func TestObligationDecomposeRefusesStrayTrackerWrites(t *testing.T) {
	t.Parallel()
	for _, issue := range []string{"task", "dependency"} {
		t.Run(issue, func(t *testing.T) {
			def := designHarness("", func(in DesignInput) DesignInput {
				if err := json.Unmarshal([]byte(`{"requireObligation":true}`), &in.Options); err != nil {
					panic(err)
				}
				return in
			})
			world := designWorld(bd.Issue{ID: "l1"})
			gateOnRead(world, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if gateReadArgs(d) == nil {
					return designScriptReads(d)
				}
				first := map[string]any{"id": "e1.1", "parent": "e1", "issue_type": "task", "title": "input", "status": "open", "metadata": map[string]any{metaSize: leafSizeForTest()}}
				second := map[string]any{"id": "e1.2", "parent": "e1", "issue_type": "task", "title": "output", "status": "open", "metadata": map[string]any{metaSize: leafSizeForTest()}}
				if issue == "dependency" {
					second["dependencies"] = []map[string]string{{"depends_on_id": "e1.1", "type": "blocks"}}
				}
				return gateRead(d, first, second)
			})
			mk := func(id, title string) string {
				return `{"id":"` + id + `","title":"` + title + `","obligation":` + exampleObligation + `}`
			}
			items := mk("e1.1", "input")
			if issue == "dependency" {
				items += "," + mk("e1.2", "output")
			}
			var draft designPlan
			if err := json.Unmarshal([]byte(`{"epicId":"e1","items":[`+items+`]}`), &draft); err != nil {
				t.Fatal(err)
			}
			for i := range draft.Items {
				draft.Items[i].Size = leafSizeForTest()
			}
			steps := append(promoIssuesSteps()[:1], wftest.SubmitAt("Decompose", draft))
			params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available",
				HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt", "runTag": "demo-tag"}
			tr := wftest.New(def, wftest.WithParams(params), wftest.WithAssets(skillsRootFor(t)), wftest.WithWorld(world),
				wftest.WithOptions(Options{Autonomous: true}), wftest.WithTB(t)).Run(steps...)
			why := refusals(t, tr, "Decompose")
			if len(why) != 1 || !strings.Contains(why[0], "unadmitted "+issue) || !strings.Contains(why[0], "e1.2") ||
				obligationVisits(tr, "PromoReview") != 0 {
				t.Fatalf("unadmitted %s was not isolated before promotion: %v, %v", issue, why, tr.Route())
			}
		})
	}
}

func obligationVisits(tr *wftest.Trace, state string) int {
	count := 0
	for _, visited := range tr.Route() {
		if visited == state || strings.HasSuffix(visited, "/"+state) {
			count++
		}
	}
	return count
}

func TestObligationProductDoneRequiresReceipt(t *testing.T) {
	t.Parallel()
	result := StepBackResult{Decision: "product-done", Triggers: []StepBackTrigger{}, Summary: "Input acceptance passes", Target: "the target design", Pattern: "none", Clusters: []StepBackCluster{}}
	if err := checkStepBack(result); err == nil || !strings.Contains(err.Error(), "receipt") {
		t.Fatalf("missing receipt = %v", err)
	}
	if err := json.Unmarshal([]byte(`{"receipts":[{"requirement":"B1","evidence":"accepted task receipt at tip","identity":"tip"}]}`), &result); err != nil {
		t.Fatal(err)
	}
	if err := checkStepBack(result); err != nil {
		t.Fatalf("valid Product Done rejected: %v", err)
	}
	if record := renderStepBack(result); !strings.Contains(record, "B1") || !strings.Contains(record, "accepted task receipt at tip") {
		t.Fatalf("rendered record lost accepted evidence: %s", record)
	}
}

func TestObligationProductDoneDesignRoute(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, receiptTip           string
		mode, admitted, incomplete bool
		wantExit                   bool
	}{
		{"current with only advisory work", "design-head", true, false, false, true},
		{"only one accepted requirement covered", "design-head", true, false, true, false},
		{"stale", "old-head", true, false, false, false},
		{"admitted finding open", "design-head", true, true, false, false},
		{"legacy mode", "design-head", false, false, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := roastIn("§ Input", "valid input is not handled", SeverityBlocking)
			if tc.admitted {
				f.Obligation = &Obligation{Requirement: "B1", Failure: "valid input fails", DirectCheck: "walked the valid input scenario"}
			}
			ledger := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
			asRecorded(ledger, &f)
			world, _ := designLedgerWorld(t, &ledger, func(*Ledger) {}, bd.Issue{ID: "l1"})
			wftest.Set(world, git.Head("/wt"), "design-head")
			wftest.WrapRead(world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if args, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && string(args) == `["cat","docs/superpowers/specs/demo/demo-design.md"]` {
						result, _ := json.Marshal(shell.Result{Stdout: "## Requirement baseline\n\n### Requirements\n\n- B1 · Accept valid input\n- B2 · Reject invalid input\n\n## Design\n"})
						return result, true
					}
					return next(d)
				}
			})
			step := stepBackLocal()
			step.Decision = "product-done"
			step.Receipts = []StepBackReceipt{{Requirement: "B1", Evidence: "the valid input design scenario passes", Identity: tc.receiptTip}}
			if !tc.incomplete {
				step.Receipts = append(step.Receipts, StepBackReceipt{Requirement: "B2", Evidence: "the invalid input scenario is rejected", Identity: tc.receiptTip})
			}
			steps := append(designThroughCoverage(),
				roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
				wftest.SubmitAt("Step1", step))
			tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true, RequireObligation: tc.mode}, world, nil, steps...)
			if visitsOf(tr, "StepBranch") != 1 || (visitsOf(tr, "RoastExit") == 1) != tc.wantExit || (visitsOf(tr, "DesignFixItems") == 1) == tc.wantExit {
				t.Fatalf("want Product Done exit %v, got route %v", tc.wantExit, tr.Route())
			}
		})
	}
}

func TestObligationWorkEligibilityPrecedesProvenance(t *testing.T) {
	t.Parallel()
	advisory := roastIn("cache.go:1", "fallback cache fails in an unsupported environment", SeverityBlocking)
	required := roastIn("input.go:1", regressionTag+" accepted input fails", SeverityBlocking)
	required.Obligation = &Obligation{Requirement: "B1", Failure: "valid input fails", DirectCheck: "ran acceptance"}
	l := NewLedger()
	l.requireObligation = true
	l = l.Merge(SourceCodeRoast, 2, []Finding{advisory, required})
	findings := []RoundFinding{
		{ID: advisory.ID, Severity: SeverityBlocking, Provenance: ProvenanceRegression},
		{ID: required.ID, Severity: SeverityBlocking, Provenance: ProvenanceEarlier},
	}
	compulsory, qualifying, _ := selectCodeRoundWork(l, findings)
	if len(compulsory) != 1 || compulsory[0] != l.canon(required.ID) || len(qualifying) != 0 {
		t.Fatalf("compulsory %v, qualifying %v", compulsory, qualifying)
	}
	report := roastResult(SeverityBlocking, []string{"converged"},
		ReportFinding{FindingID: advisory.ID, Severity: SeverityBlocking, Claim: regressionTag + " cache fails", Location: "cache.go:1"},
		ReportFinding{FindingID: required.ID, Severity: SeverityBlocking, Claim: regressionTag + " accepted input fails", Location: "input.go:1", Obligation: required.Obligation},
	)
	items := regressionItemsFrom(admittedRoastReport(report, l))
	if len(items) != 1 || !strings.Contains(items[0].Key, "input.go") || obligationRoastVerdict(report, l) != verdictRegression {
		t.Fatalf("admitted regression selection = %+v", items)
	}
	_, work := l.WorkSet(OwnerCode, "finish", 0)
	if len(work.Decide) != 1 || !work.Decide[0].is(required.ID) {
		t.Fatalf("advisory finding reached a decision: %+v", work)
	}
}

func TestObligationAmendmentRequiresTaskAndEdgeEvidence(t *testing.T) {
	t.Parallel()
	o := &Obligation{Requirement: "B1", Failure: "bad export", DirectCheck: "ran export check"}
	plan := BeadPlan{Items: []WorkItem{
		{Title: "writer", Obligation: o},
		{Title: "docs", Obligation: o, BlockedBy: []string{"writer", "cache"}},
		{Title: "report", Obligation: o, BlockedBy: []string{"writer"}, EdgeObligations: []WorkDependency{{Blocker: "writer", Obligation: o}}},
		{Title: "cache"},
	}}
	got := admittedAmendPlan(plan)
	if len(got.Items) != 3 || len(got.Items[1].BlockedBy) != 0 || len(got.Items[2].BlockedBy) != 1 {
		t.Fatalf("amendment admission = %+v", got)
	}
}

func TestObligationReporterCannotBorrowPanelClaim(t *testing.T) {
	t.Parallel()
	o := &Obligation{Requirement: "B1", Failure: "valid input fails", DirectCheck: "ran input acceptance"}
	panel := ReportFinding{Severity: SeverityBlocking, Location: "input.go:1", Claim: "valid input fails", Obligation: o}
	panel.ledgerID = RoastID(panel.Location, panel.Claim)
	current := []ReportFinding{{Severity: SeverityBlocking, Location: panel.Location, Claim: regressionTag + " an unrelated cache was dropped"}}
	l := roastLedgerMerge(NewLedger(), SourceCodeRoast, 1, []ReportFinding{panel}, nil)
	t.Run("unrelated reporter claim", func(t *testing.T) {
		attachReportObligations(current, []ReportFinding{panel})
		if current[0].FindingID != "" || current[0].Obligation != nil {
			t.Fatalf("unrelated claim inherited the panel's attestation: %+v", current[0])
		}
	})
	t.Run("unattested current row", func(t *testing.T) {
		row := panel
		row.Obligation = nil
		row.FindingID = panel.ledgerID
		rep := roastResult(SeverityBlocking, []string{"converged"}, row)
		if got := admittedRoastReport(rep, l); len(got.Confirmed) != 0 {
			t.Fatalf("unattested current row was admitted: %+v", got.Confirmed)
		}
	})
	t.Run("reporter cannot tag a non-regression panel claim", func(t *testing.T) {
		rows := []ReportFinding{{Severity: SeverityBlocking, Location: panel.Location, Claim: regressionTag + " " + panel.Claim}}
		attachReportObligations(rows, []ReportFinding{panel})
		if got := obligationRoastVerdict(roastResult(SeverityBlocking, []string{"converged"}, rows...), l); got != verdictOpen {
			t.Fatalf("verdict %v for an admitted non-regression claim", got)
		}
	})
	t.Run("legitimate regression preserves the panel claim", func(t *testing.T) {
		taggedPanel := panel
		taggedPanel.Claim = regressionTag + " " + panel.Claim
		l := roastLedgerMerge(l, SourceCodeRoast, 2, []ReportFinding{taggedPanel}, nil)
		rows := []ReportFinding{{Severity: SeverityBlocking, Location: panel.Location, Claim: panel.Claim}}
		attachReportObligations(rows, []ReportFinding{taggedPanel})
		report := roastResult(SeverityBlocking, []string{"converged"}, rows...)
		if got := obligationRoastVerdict(report, l); got != verdictRegression {
			t.Fatalf("verdict %v for admitted regression", got)
		}
		rows[0].Claim = regressionTag + " unrelated claim"
		if got := obligationRoastVerdict(report, l); got == verdictRegression {
			t.Fatal("changed claim reused an admitted identity")
		}
	})
	if _, ok := l.Entry(panel.ledgerID); !ok {
		t.Fatal("the original panel finding disappeared")
	}
}

func TestObligationFinalReviewRendersAdvisoryLedgerReference(t *testing.T) {
	t.Parallel()
	f := ReviewFinding{Severity: SeverityBlocking, Path: repoPath("input.go"), Title: "advisory claim", Detail: "observed", LedgerID: ReviewID("input.go", "advisory claim")}
	r := Readiness(FinalReview{Findings: []ReviewFinding{f}}, ReadinessFacts{
		SuiteGreen: greenSuite(), Collection: Collection{Complete: true}, RequireObligation: true,
	})
	if text := renderFinalReview(r); !strings.Contains(text, "## Advisory findings\n- Blocking: advisory claim") {
		t.Fatalf("advisory ledger reference omitted from advisory findings:\n%s", text)
	}
}

func TestObligationDesignStepKeysExcludeAdvisory(t *testing.T) {
	t.Parallel()
	required := roastIn("spec.md:2", "accepted input has no handler", SeverityBlocking)
	required.Obligation = &Obligation{Requirement: "B1", Failure: required.Text, DirectCheck: "walked the scenario"}
	advisory := roastIn("spec.md:3", "a fallback cache was omitted", SeverityBlocking)
	ledger := NewLedger().Merge(SourceDesignRoast, 1, []Finding{required, advisory})
	asRecorded(ledger, &required, &advisory)
	world, _ := designLedgerWorld(t, &ledger, func(*Ledger) {}, bd.Issue{ID: "l1"})
	rep := roastResult(SeverityBlocking, nil,
		ReportFinding{FindingID: required.ID, Severity: RoastSeverity(required.Severity), Location: "spec.md:2", Claim: required.Text, Evidence: "walked scenario", Obligation: required.Obligation},
		ReportFinding{FindingID: advisory.ID, Severity: RoastSeverity(advisory.Severity), Location: "spec.md:3", Claim: advisory.Text, Evidence: "observed"})
	raw, err := json.Marshal(rep)
	if err != nil {
		t.Fatal(err)
	}
	wftest.WrapRead(world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if args, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(args), "/records/demo-roast-design-1.report.json") {
				out, _ := json.Marshal(shell.Result{Stdout: string(raw)})
				return out, true
			}
			return next(d)
		}
	})
	steps := append(designThroughCoverage(), roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"))
	tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true, RequireObligation: true}, world, nil, steps...)
	for _, effect := range wftest.Applied(world) {
		if !strings.HasPrefix(fmt.Sprint(effect.Key), "keys-file/") {
			continue
		}
		stdin, _ := effect.Args["stdin"].(string)
		keys, _ := base64.StdEncoding.DecodeString(stdin)
		if !strings.Contains(string(keys), "spec.md:2") || strings.Contains(string(keys), "spec.md:3") {
			t.Errorf("step-back keys = %q, want only the admitted key", keys)
		}
		return
	}
	t.Fatalf("no step-back keys written: %v", tr.Route())
}

type obligationGraphRepairResult func() gateRepairOut

func (r obligationGraphRepairResult) MarshalJSON() ([]byte, error) { return json.Marshal(r()) }

func TestObligationGraphRepairAdmission(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		task, edge bool
	}{
		{"both unattested", false, false},
		{"task alone", true, false},
		{"task and edge", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var swept, repaired bool
			w := designWorld(bd.Issue{ID: "l1"}, bd.Issue{ID: "l2"}, bd.Issue{ID: "s1", Title: "Integration sweep: demo"})
			wftest.OnApply(w, func(e wf.ExternalEffect) {
				if strings.HasPrefix(fmt.Sprint(e.Key), "design/sweep-dep/") {
					swept = true
				}
			})
			wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if swept && gateReadArgs(d) != nil {
						if repaired {
							return gateRead(d, dumpBead("l1", "client", meta(metaConsumes, "input"), blocks("l3")), dumpBead("l3", "producer", meta(metaOwns, "input")))
						}
						return gateRead(d, dumpBead("l1", "client", meta(metaConsumes, "input")))
					}
					return next(d)
				}
			})
			steps := append(designThroughCoverage(), wftest.SubmitAt("SweepGateRepair", obligationGraphRepairResult(func() gateRepairOut {
				repaired = true
				out := gateRepairOut{Summary: "filed l3 and made it a prerequisite"}
				if tc.task {
					out.Items = []WorkItem{{ID: "l3", Title: "producer", Obligation: &Obligation{
						Requirement: "B1", Failure: "client has no input", DirectCheck: "walked the client scenario",
					}}}
				}
				if tc.edge {
					out.Edges = []graphEdge{{Dependent: "l1", Blocker: "l3", Artifact: "input", Obligation: &Obligation{
						Requirement: "B1", Failure: "client runs before it has input", DirectCheck: "walked the client before the producer",
					}}}
				}
				return out
			})))
			tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true, RequireObligation: true}, w, nil, steps...)
			if !repaired || visitsOf(tr, "SweepGateRepair") == 0 {
				t.Fatalf("fixture never exercised the writer: %v", tr.Route())
			}
			if got := visitsOf(tr, "RoastOffer") == 1; got != tc.edge {
				t.Fatalf("want release %v, got route %v", tc.edge, tr.Route())
			}
		})
	}
}

func TestObligationDesignProposalCoversAdmittedWork(t *testing.T) {
	t.Parallel()
	required := roastIn("§ Input", "valid input fails", SeverityBlocking)
	required.Obligation = &Obligation{Requirement: "B1", Failure: required.Text, DirectCheck: "walked valid input"}
	advisory := roastIn("§ Cache", "optional cache missing", SeverityBlocking)
	ledger := NewLedger()
	ledger.requireObligation = true
	ledger = ledger.Merge(SourceDesignRoast, 1, []Finding{required, advisory})
	for _, tc := range []struct {
		name           string
		plan           fixPlan
		wantCrossCheck bool
	}{
		{"only admitted work", planOf(required.ID), true},
		{"advisory work added", planOf(required.ID, advisory.ID), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			world, _ := designLedgerWorld(t, &ledger, func(*Ledger) {}, bd.Issue{ID: "l1"})
			steps := append(designThroughCoverage(),
				roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
				wftest.SubmitAt("Step1", stepBackLocal()),
				wftest.SubmitAt("FixPropose", tc.plan))
			tr := runDesignAt(t, realStepBackRoot(t), Options{Autonomous: true, RequireObligation: true}, world, nil, steps...)
			if visitsOf(tr, "FixPropose") == 0 || (visitsOf(tr, "FixCrossCheck") == 1) != tc.wantCrossCheck {
				t.Fatalf("want cross-check %v, got route %v", tc.wantCrossCheck, tr.Route())
			}
		})
	}
}

func TestObligationAmendLeafParentNeedsEdgeEvidence(t *testing.T) {
	t.Parallel()
	o := &Obligation{Requirement: "B1", Failure: "valid input fails", DirectCheck: "ran input acceptance"}
	tree := []bd.Issue{{ID: "L", Title: "leaf", Type: "task", Parent: "root"}}
	for _, tc := range []struct {
		name, blocker    string
		active, wantEdge bool
	}{
		{"unattested", "", true, false},
		{"wrong blocker", "other-leaf", true, false},
		{"exact blocker", "L", true, true},
		{"legacy", "", false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := RedesignInput{Loop: LoopDesign, Cycle: 1, EpicID: "root",
				Options: Options{RequireObligation: tc.active}}
			item := WorkItem{Title: "w", Parent: "L", Obligation: o}
			if tc.blocker != "" {
				item.EdgeObligations = []WorkDependency{{Blocker: tc.blocker, Obligation: o}}
			}
			plan := BeadPlan{Items: []WorkItem{item}}
			if tc.active {
				plan = admittedAmendPlan(plan)
			}
			plan, _ = repairAmendTrackerIdentities(plan, tree, func(string) bool { return false }, in)
			if plan.Items[0].Parent != "root" {
				t.Fatalf("parent repair was lost: %+v", plan)
			}
			filed := []bd.Issue{{ID: "W", Title: "w", Parent: "root"}}
			if edges, _, err := extensionDeps(plan, filed, tree, in); err != nil || (len(edges) == 1) != tc.wantEdge {
				t.Fatalf("want W waits on L = %v, got %+v (%v)", tc.wantEdge, edges, err)
			}
		})
	}
}

func TestObligationPromotionPersistsOnlyAdmittedCorrections(t *testing.T) {
	t.Parallel()
	o := &Obligation{Requirement: "B1", Failure: "valid input fails", DirectCheck: "ran input acceptance"}
	tree := gateTree{Root: "root", Beads: []gateBead{
		{ID: "advisory", Parent: "root", Type: "task", Size: workflowSize(12)},
		{ID: "required", Parent: "root", Type: "task", Size: workflowSize(12)},
	}}
	r := promoOut{Status: promoComplete, Rows: []promoRow{
		{ID: "advisory", Verdict: promoPromote, Test: promoSize, Reason: "large", Size: workflowSize(13)},
		{ID: "required", Verdict: promoPromote, Test: promoSize, Reason: "large", Size: workflowSize(13), Obligation: o},
	}}
	got, err := admittedPromotionDecision(r, tree, "root", defaultLeafSizeLimits(), true)
	if err != nil || len(got.Corrections) != 1 || got.Corrections[0].ID != "required" || len(sizeCorrectionEffects(got)) != 1 {
		t.Fatalf("want only the admitted size correction, got %+v (%v)", got, err)
	}
}
