package superauto

import (
	"encoding/json"
	"fmt"
	"math/rand"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// fuzzSuite drives one definition through seeded hostile agents and asserts
// coverage. Known-good outputs come from the scenario fixtures of the same
// definition, never written to pass a check. known maps a finding site to its
// owner: a seed hitting it still counts toward coverage, any other finding
// fails with the minimized script.
type fuzzSuite struct {
	factory func() *wftest.Sim
	// factoryFor, when set, picks the world per seed (a fixture variant that
	// reaches a state the plain world cannot); replays use the same one.
	factoryFor func(seed int64) func() *wftest.Sim
	valid      map[string][]any
	// validFor, when set, adds outputs that depend on the seed's world.
	validFor    func(seed int64) map[string][]any
	unreachable map[string]string
	known       map[string]string
	seeds       int
	maxSteps    int
	workers     int
}

// writeRepairPrompt gives a stub skills root the graph gate repair's prompt,
// which every gate's repair agent reads.
func writeRepairPrompt(t *testing.T, root string) {
	t.Helper()
	p := filepath.Join(root, "super-design", "graph-repair-prompt.md")
	if _, err := os.Stat(p); err == nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte("Repair the refused task tree: [GATE_REFUSAL]\n"), 0o644); err != nil {
		t.Fatal(err)
	}
}

// ledgerRepairs are the gate repairs of the findings-ledger exit's decision
// and fixer routes. Those routes need a ledger with open work or undecided
// escalations; these suites start with no ledger (scripted instead in
// ledger_exit_test.go). Not unreachable by design: a fixture limit, to be
// lifted by the journal-fed worlds of the follow-up landing.
func ledgerRepairs(prefix string) map[string]string {
	why := "fixture limit, not by design: needs a findings ledger with open work or undecided escalations"
	return map[string]string{prefix + "LedgerDecisionGateRepair": why, prefix + "LedgerFixerGateRepair": why}
}

// trackerVariant makes the tracker refuse, with a seeded chance of one in
// four, the first apply of each design-time tree write (the sweep bead, its
// wiring, the graph pass's edges, the redesign's beads and edges), as bd
// refused the sweep's edge onto its own descendant in hermes-ds rung 3c. The
// write applies when it runs again after the repair, as a repaired tree's
// would. Each writer's tracker repair is reached on some seed.
func trackerVariant(w *wftest.World, seed int64) *wftest.World {
	draw := rand.New(rand.NewSource(seed ^ 0x7b1e))
	refused := map[string]bool{}
	wftest.FailApplyIf(w, func(e wf.ExternalEffect) string {
		key := fmt.Sprint(e.Key)
		raw, _ := json.Marshal(e.Args)
		var structural bool
		switch {
		case e.Adapter == "bd" && (e.Op == "create" || e.Op == "dep_add" || e.Op == "dep_add_batch"):
			structural = strings.HasPrefix(key, "design/sweep-dep/") || strings.HasPrefix(key, "graph-pass/dep/") ||
				strings.HasPrefix(key, "redesign/") || strings.Contains(string(raw), "sp:redesign-") ||
				strings.Contains(string(raw), `"Title":"`+sweepTitlePrefix)
		case e.Adapter == "shell" && e.Op == "run":
			// The promotion writers run bd through the shell.
			structural = strings.HasPrefix(key, "promote/") || strings.HasPrefix(key, "local-promote/") || strings.HasPrefix(key, "local-designed/")
		}
		if !structural || refused[key] {
			return ""
		}
		refused[key] = true
		// The sweep bead's own filing is refused every time it is first
		// tried: it is the bead rung 3c broke on.
		if draw.Intn(4) != 0 && !strings.Contains(string(raw), `"Title":"`+sweepTitlePrefix) {
			return ""
		}
		return "bd " + e.Op + ": exit 1: Error: refused by the fuzz tracker"
	})
	return w
}

// gateVariant makes each graph gate read, with a seeded chance of one in
// five, see the unsound tree of the gate-exhaustion scenario (a consumer with
// no producer); every other read gets the fixture's own answer, as a
// repaired tree would. Each gate's repair is reached on some seed.
func gateVariant(w *wftest.World, seed int64) *wftest.World {
	draw := rand.New(rand.NewSource(seed ^ 0x6a7e))
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if gateReadArgs(d) != nil && draw.Intn(5) == 0 {
				raw, ok := next(d)
				if !ok {
					return raw, ok
				}
				var result shell.Result
				var dump map[string]any
				if json.Unmarshal(raw, &result) != nil || json.Unmarshal([]byte(result.Stdout), &dump) != nil {
					return raw, ok
				}
				// Preserve the reviewed children and their size declarations.
				// A dangling consumer outside their direct-child set exposes
				// graph repairs without corrupting the numeric sizing input.
				rows, _ := dump["tree"].([]any)
				broken := dumpBead("fault.consumer", "colors", meta(metaConsumes, "ColorDetector"))
				broken["parent"] = "fault.parent"
				dump["tree"] = append(rows, broken)
				body, _ := json.Marshal(dump)
				result.Stdout = string(body)
				raw, _ = json.Marshal(result)
				return raw, true
			}
			return next(d)
		}
	})
	return w
}

func (s fuzzSuite) run(t *testing.T) {
	t.Helper()
	encode := func(corpora ...map[string][]any) map[string][]json.RawMessage {
		valid := map[string][]json.RawMessage{}
		for _, corpus := range corpora {
			for state, outs := range corpus {
				for _, out := range outs {
					raw, err := json.Marshal(out)
					if err != nil {
						t.Fatal(err)
					}
					valid[state] = append(valid[state], raw)
				}
			}
		}
		return valid
	}
	if s.seeds == 0 {
		s.seeds = 48
	}
	if s.maxSteps == 0 {
		s.maxSteps = 128
	}
	if s.factoryFor == nil {
		s.factoryFor = func(int64) func() *wftest.Sim { return s.factory }
	}
	coverage := wftest.NewFuzzCoverage(s.factoryFor(0), s.unreachable)
	// Every graph gate has its own repair agent; each takes the scenario's
	// repair answer (graphgate_refusal_test.go).
	repairs := map[string][]any{}
	for _, state := range coverage.States {
		if strings.HasSuffix(state, "GateRepair") || strings.HasSuffix(state, "TrackerRepair") {
			repairs[state] = []any{gateRepairOut{Summary: "re-pointed the client"}}
		}
	}
	// The full checker is required for each registered entry in
	// TestRegisteredWorkflowCheck. These scenario tests retain hostile fuzzing.

	type seedRun struct {
		factory func() *wftest.Sim
		config  wftest.FuzzConfig
		result  *wftest.FuzzResult
	}
	hits := map[string]int{}
	workers := max(1, s.workers)
	seeds, mode := fuzzSeedsFor(t.Name(), s.seeds)
	t.Logf("fuzz seeds: %s", mode)
	var results []*wftest.FuzzResult
	for first := 0; first < len(seeds); first += workers {
		batch := make([]seedRun, min(workers, len(seeds)-first))
		for i := range batch {
			seed := seeds[first+i]
			factory := s.factoryFor(seed)
			var extra map[string][]any
			if s.validFor != nil {
				extra = s.validFor(seed)
			}
			config := wftest.FuzzConfig{Seed: seed, MaxSteps: s.maxSteps, Valid: encode(repairs, s.valid, extra)}
			// Every fourth seed is gentle, so a long chain is followed to its end.
			if seed%4 == 3 {
				config.FailPercent, config.SchemaPercent = 5, 20
			}
			batch[i] = seedRun{factory: factory, config: config}
		}
		if len(batch) == 1 {
			run := &batch[0]
			run.result = wftest.Fuzz(run.factory, run.config)
		} else {
			var group sync.WaitGroup
			for i := range batch {
				run := &batch[i]
				group.Go(func() { run.result = wftest.Fuzz(run.factory, run.config) })
			}
			group.Wait()
		}
		// Judge each batch in seed order so parallel completion cannot select
		// a different first failing seed or change coverage aggregation.
		for _, run := range batch {
			if run.result == nil {
				t.Fatalf("fuzz seed %d did not return a result", run.config.Seed)
			}
			if f := run.result.Finding; f != nil {
				if _, ok := s.known[f.Site()]; !ok {
					t.Fatal(run.result.Minimize(run.factory).String())
				}
				hits[f.Site()]++
			}
			coverage.Add(run.result)
			results = append(results, run.result)
		}
	}
	if os.Getenv(fuzzCoverEnv) == "1" {
		t.Logf("fuzz cover: %q: %s,", t.Name(), fuzzSeedCover(results))
	}

	for site, n := range hits {
		t.Logf("known finding, %d seeds: %s (owner: %s)", n, site, s.known[site])
	}
	t.Log(coverage)
	for _, problem := range coverage.Problems() {
		t.Error(problem)
	}
	if t.Failed() && mode != fuzzFullMode {
		t.Logf("the pinned seed cover no longer reaches what it did: regenerate fuzzCovers in fuzz_cover_test.go with %s=1 go test -run '^%s$' ./superauto (it runs the full sweep and logs the new cover)", fuzzCoverEnv, t.Name())
	}
}

// The task's held and quarantined stops are intentional and need Ends(reason).
var blockerEdgeA1 = map[string]string{
	`ends-silent task/BlockerEdge edge "blocker edged: held" -> TaskBlocked`:            "wf-graph-soundness A1",
	`ends-silent task/BlockerEdge edge "blocker edged: quarantined" -> TaskQuarantined`: "wf-graph-soundness A1",
}

// The fake roast routes a submitted verdict straight to its stop; the real
// roast's stops are fuzzed by TestFuzzRoast.
var fakeRoastStops = map[string]string{
	`ends-silent super-roast/fakeRoastRound edge "capped" -> RoastCapped`:     "test fake",
	`ends-silent super-roast/fakeRoastRound edge "degraded" -> RoastDegraded`: "test fake",
}

func with(maps ...map[string]string) map[string]string {
	out := map[string]string{}
	for _, m := range maps {
		for k, v := range m {
			out[k] = v
		}
	}
	return out
}

func TestFuzzLocalDesign(t *testing.T) {
	t.Parallel()
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"}
	fuzzSuite{
		factoryFor: func(seed int64) func() *wftest.Sim {
			return func() *wftest.Sim {
				return wftest.New(localDesignHarness(), wftest.WithWorld(trackerVariant(gateVariant(localPromotionWorld(), seed), seed)), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params))
			}
		},
		valid: map[string][]any{
			"LocalBrainstorm":  {brainstormOut{Spec: Spec{Goal: "child"}}},
			"LocalDecompose":   {designPlan{EpicID: "child"}},
			"LocalPromoReview": {promoOut{Status: promoComplete}, promoOut{Status: promoComplete, Rows: promotionRowsForTest([]string{"grandchild"})}, promoOut{Status: promoIssues, Rows: leafRowsForTest("grandchild")}},
			"LocalRepair":      {designPlan{EpicID: "child"}},
		},
		unreachable: map[string]string{
			"design-local-s1/LocalKeyAbs":                                   legacyKeyAbsEntry,
			"design-local-s1/scope-grade/scope-grade-unit/ScopeGradeReview": "standalone local fixture does not enable caller-owned scope grading; scoped coverage exercises the shared dispatch",
		},
	}.run(t)
}

func TestFuzzCodeTasks(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	assetsRoot := skillsRootDir(t)
	params := harnessParams(t)
	writeRepairPrompt(t, assetsRoot)
	const (
		conflictFixture = "fixture limit: Code's task corpus does not attest a requirement conflict; exercised by TestR17ConflictCodeReentryThroughVerifiedCLIRepair"
		redesignFixture = "the Code task corpus does not model amendment tracker refusals; fuzzed by TestFuzzRedesign"
		ordinaryLedger  = "the conflict-scoped amendment does not enter the ordinary findings-ledger loop; see TestFuzzRedesign"
		ordinaryRoast   = "the conflict-scoped amendment uses focused verification; ordinary Roast is fuzzed by TestFuzzRoast"
	)
	fuzzSuite{
		// Odd seeds start from a base the task branch is behind, the
		// fixture of the rebase scenario, so Rebase is reachable.
		factoryFor: func(seed int64) func() *wftest.Sim {
			return func() *wftest.Sim {
				w := newGateWorld()
				newTracker(w, trackedBead{ID: "t1"})
				if seed%2 == 1 {
					wftest.ExitOnce(w, 1, "git", "merge-base", "--is-ancestor")
				}
				return wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(gateVariant(withNoLedger(w), seed)))
			}
		},
		valid: map[string][]any{
			"Implement": {codeImplOut{Status: implDone, Head: headH1}, codeImplOut{Status: implDone, Head: headH1, CompletionKind: "implementation", TestPathspecs: "calc_test.go"}},
			"Review":    {codeReviewVerdict{Verdict: verdictClean, Head: headH1}, codeReviewVerdict{Verdict: verdictNeedsFix, Head: headH1}},
			"Fix":       {codeFixOut{Status: fixDone, Head: headH2}},
			"Rebase":    {codeRebaseOut{Status: rebaseDone, Head: headH2, Onto: ontoO1}},
			"Triage":    {codeTriageOut{Verdict: triageEscalate}, codeTriageOut{Verdict: triageResolve, Detail: "the brief settles it"}},
			"Sweep":     {codeSweepOut{Tip: headH1, Line: "sweep @ h1"}},
			"FinalRev":  {cleanReview()},
		},
		known: blockerEdgeA1,
		unreachable: map[string]string{
			// The world's round suite is never measured red and its tracker never
			// refuses a create; TestRoundSuiteRefusedFixBeadIsRepaired covers it.
			"super-code/RoundSuiteTrackerRepair":                                                                  "needs a red round suite and a refused fix bead; covered by TestRoundSuiteRefusedFixBeadIsRepaired",
			"super-code/RederiveConflictTasks":                                                                    conflictFixture,
			"super-code/redesign-cycle/scope-grade/scope-grade-unit/ScopeGradeReview":                             "standalone Code does not delegate caller-owned scope grading; TestRedesignScopeReceiptControlsPublicationAndClaim exercises the amendment grade",
			"super-code/redesign-cycle/Started":                                                                   conflictFixture,
			"super-code/redesign-cycle/fix-verification/ReviewFixes":                                              conflictFixture,
			"super-code/redesign-cycle/BeadsFiledRepair":                                                          "the Code task corpus does not model amendment identity repairs; exercised by TestAmendIdentityRepairAppliesStructuredEditsOnly",
			"super-code/redesign-cycle/BeadsFiledTrackerRepair":                                                   redesignFixture,
			"super-code/redesign-cycle/BeadsWireTrackerRepair":                                                    redesignFixture,
			"super-code/redesign-cycle/RedesignGateRepair":                                                        "the conflict-scoped amendment does not enter the ordinary redesign graph gate; fuzzed by TestFuzzRedesign",
			"super-code/redesign-cycle/LedgerDecisionGateRepair":                                                  ordinaryLedger,
			"super-code/redesign-cycle/LedgerFixerGateRepair":                                                     ordinaryLedger,
			"super-code/redesign-cycle/LedgerOnwardGateRepair":                                                    ordinaryLedger,
			"super-code/redesign-cycle/super-roast/RoastAssembler":                                                ordinaryRoast,
			"super-code/redesign-cycle/super-roast/super-roast-core-scout/RoastScoutRunOther":                     "the code corpus runs the default options (scouts=same); other-family scouts are fuzzed by TestFuzzRoast",
			"super-code/redesign-cycle/super-roast/super-roast-core-scout/RoastScoutFixReview":                    "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-code/redesign-cycle/super-roast/super-roast-core-scout/RoastScoutFixReviewOther":               "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-code/redesign-cycle/super-roast/super-roast-extra-scout/RoastScoutFixReview":                   "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-code/redesign-cycle/super-roast/super-roast-extra-scout/RoastScoutFixReviewOther":              "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-code/redesign-cycle/super-roast/super-roast-extra-scout/RoastScoutRunOther":                    "the code corpus runs the default options (scouts=same); other-family scouts are fuzzed by TestFuzzRoast",
			"super-code/redesign-cycle/super-roast/RoastDedupe":                                                   ordinaryRoast,
			"super-code/redesign-cycle/super-roast/RoastHandAssemble":                                             ordinaryRoast,
			"super-code/redesign-cycle/super-roast/RoastProvenanceJudge":                                          ordinaryRoast,
			"super-code/redesign-cycle/super-roast/RoastReporter":                                                 ordinaryRoast,
			"super-code/redesign-cycle/super-roast/RoastTriage":                                                   ordinaryRoast,
			"super-code/redesign-cycle/super-roast/super-roast-core-scout/RoastScoutRun":                          ordinaryRoast,
			"super-code/redesign-cycle/super-roast/super-roast-extra-scout/RoastScoutRun":                         ordinaryRoast,
			"super-code/redesign-cycle/super-roast/super-roast-identity/RoastIdentityJudge":                       ordinaryRoast,
			"super-code/redesign-cycle/super-roast/super-roast-judge-panel/super-roast-judge-seat/RoastSeatJudge": ordinaryRoast,
		},
	}.run(t)
}

func TestFuzzFinish(t *testing.T) {
	t.Parallel()
	fuzzSuite{
		factoryFor: func(seed int64) func() *wftest.Sim {
			return func() *wftest.Sim {
				assetsRoot := skillsRootDir(t)
				params := finishParams(t)
				writeRepairPrompt(t, assetsRoot)
				params["skillVersion"] = "test"
				w := finishWorld(assetsRoot)
				// The landed branch tip is the reported tip, as in the root-gate
				// scenarios of entries_test.go.
				wftest.Set(w, git.RevParse("/wt", "refs/heads/super-auto/demo"), "abc123")
				return wftest.New(finishHarness(true), wftest.WithOptions(Options{}), wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(gateVariant(w, seed)))
			}
		},
		unreachable: map[string]string{"finish/LedgerDecisionGateRepair": ledgerRepairs("finish/")["finish/LedgerDecisionGateRepair"]},
	}.run(t)
}

func TestFuzzDesign(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"}
	fuzzSuite{
		factoryFor: func(seed int64) func() *wftest.Sim {
			return func() *wftest.Sim {
				// Odd seeds have two leaves and their sweep bead already filed
				// (TestDesignSweepBead's adopted-sweep fixture), so the sweep is
				// wired and its gate runs.
				// Seeds 2 mod 4 have two leaves and no sweep, so the Sweep
				// edge files it.
				leaves := []bd.Issue{{ID: "l1"}}
				switch {
				case seed%2 == 1:
					leaves = []bd.Issue{{ID: "l1"}, {ID: "l2"}, {ID: "s1", Title: "Integration sweep: demo"}}
				case seed%4 == 2:
					leaves = []bd.Issue{{ID: "l1"}, {ID: "l2"}}
				}
				w := designWorld(leaves...)
				wftest.Set(w, git.Head("/wt"), "design-head")
				gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
					if args := gateReadArgs(d); args != nil {
						return gateRead(d, map[string]any{"id": "c1", "parent": args[4], "issue_type": "task", "title": "t1", "metadata": map[string]any{metaSize: leafSizeForTest()}})
					}
					return designScriptReads(d)
				})
				w = sizeVariant(trackerVariant(gateVariant(w, seed), seed), seed)
				// A drawn epicId is pattern-valid (an id) but names no epic
				// the world knows: it reads as the fixture's tree, e1's.
				wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
					return func(d wf.ObservationDesc) (json.RawMessage, bool) {
						if v, ok := next(d); ok {
							return v, ok
						}
						if label, _ := d.Args["label"].(string); d.Adapter == "bd" && d.Op == "list" && strings.HasPrefix(label, "sp:") && label != "sp:e1" {
							e1 := d
							e1.Args = map[string]any{"label": "sp:e1"}
							if v, ok := next(e1); ok {
								return v, ok
							}
							return json.RawMessage(`[]`), true
						}
						return nil, false
					}
				})
				return wftest.New(designHarness(""), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params), wftest.WithWorld(w))
			}
		},
		valid: map[string][]any{
			"RootBrainstorm":  {brainstormOut{Spec: Spec{Goal: "demo goal"}}},
			"Decompose":       {designPlan{EpicID: "e1", Items: []WorkItem{{Title: "t1", Size: leafSizeForTest()}}}},
			"PromoReview":     {promoOut{Status: promoComplete}, promoOut{Status: promoComplete, Rows: promotionRowsForTest([]string{"c1"})}, promoOut{Status: promoIssues, Rows: leafRowsForTest("c1"), Issues: []string{"t1 lacks a spec"}}},
			"PromoRepair":     {designPlan{EpicID: "e1", Items: []WorkItem{{Title: "t1", Size: leafSizeForTest()}}}},
			"CoverageCanon":   {coverageCanonSample},
			"CoverageReview":  {coverageReviewSample},
			"CoverageReview2": {coverageReviewSample},
			"CoverageUnion":   {coverageUnionSample},
			"CoverageApply": {coverageApplied{}, coverageApplied{TreeChanged: true},
				coverageApplied{Requests: []coverageScopeRequest{{Kind: "ORPHAN", Subject: "R7", Evidence: "R7 quote", Proposal: "review scope"}}}},
			"CoverageDisposition": {coverageApplied{TreeChanged: true}},
			"fakeRoastRound": {RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: "/records/demo-roast-design-1.md"}},
				RoastResult{Verdict: Converged, Report: wf.Ref[RoastReport]{Path: "/records/demo-roast-design-2.md"}}},
			"Step1":      {stepBackLocal()},
			"Fix":        {fixOut{Fixed: true}},
			"GraphJudge": {graphProposal{Applied: 1, Proposed: 1}, graphProposal{}},
		},
		known:   fakeRoastStops,
		seeds:   fuzzDesignSeeds + 16,
		workers: 4,
		unreachable: map[string]string{
			// These fixtures run standalone Design. The scoped fixtures exercise these
			// dispatches through their real proposal and receipt boundaries.
			"super-design/scope-grade/scope-grade-unit/ScopeGradeReview":                 "standalone Design does not enable caller scope grading; TestAutoDesignCoverageOffersMaterialChangeBeforeRelease exercises its scope dispatch",
			"super-design/design-local-s1/scope-grade/scope-grade-unit/ScopeGradeReview": "the fixture does not descend locally or enable caller scope grading; TestFuzzLocalDesign covers standalone local design",
			"super-design/redesign-cycle/scope-grade/scope-grade-unit/ScopeGradeReview":  "standalone Design does not enable caller scope grading; TestRedesignScopeReceiptControlsPublicationAndClaim exercises the amendment grade",
			"super-design/ConflictStepBack":                                              "fixture limit: the fuzz world's ledger holds no fixed or dissolved finding, so no cross-check conflict validates (conflictsAgainst); the early step-back is exercised by TestCrossCheckConflictIsAnEarlyStepBack",
			"super-design/CursorGateRepair":                                              "fixture limit: this world has no pending task for cursor correction; graph refusal after correction is exercised by TestCursorAutomaticSizeRepair/graph_refusal",
			"super-design/CursorSizeRepair":                                              "fixture limit: this world has no pending task for cursor correction; the size route is exercised by TestCursorMissingSizeGoesToTheSizeRepair",
			"super-design/CursorTrackerRepair":                                           "fixture limit: this world has no pending task for cursor correction; the tracker route is exercised by TestCursorRefusedCorrectionGoesToTheTrackerRepairThenIsExcluded",
			"super-design/redesign-cycle/BeadsFiledRepair":                               "as redesign-cycle/Started",
			"super-design/ScopeReason":                                                   "the small fixed tree stays within scope budgets; exceeded-budget routes are exercised by TestScopeFlatTreeWaitsForPersonInEveryMode and TestReservedScopeGateDelivery",
			"super-design/design-local-s1/LocalBrainstorm":                               "the plain design world has no needs-design epic to descend into; fuzzed by TestFuzzLocalDesign",
			"super-design/KeyAbs":                                                        legacyKeyAbsEntry,
			"super-design/design-local-s1/LocalKeyAbs":                                   legacyKeyAbsEntry,
			"super-design/design-local-s1/LocalDecompose":                                "as LocalBrainstorm",
			"super-design/design-local-s1/LocalPromoReview":                              "as LocalBrainstorm",
			"super-design/design-local-s1/LocalRepair":                                   "as LocalBrainstorm",
			"super-design/design-local-s1/LocalStepBack":                                 "as LocalBrainstorm",
			"super-design/redesign-cycle/Started":                                        "entered on a step-back redesign decision; fuzzed by TestFuzzRedesign",
			"super-design/redesign-cycle/super-roast/fakeRoastRound":                     "as redesign-cycle/Started",
			"super-design/redesign-cycle/fix-verification/ReviewFixes":                   "scoped amendment follow-up fuzzed by TestFuzzRedesign",
			"super-design/design-local-s1/LocalPromoteGateRepair":                        "as LocalBrainstorm",
			"super-design/design-local-s1/LocalPromoteTrackerRepair":                     "as LocalBrainstorm",
			"super-design/design-local-s1/LocalClearTrackerRepair":                       "as LocalBrainstorm",
			"super-design/redesign-cycle/LedgerDecisionGateRepair":                       "as redesign-cycle/Started",
			"super-design/redesign-cycle/LedgerFixerGateRepair":                          "as redesign-cycle/Started",
			"super-design/redesign-cycle/LedgerOnwardGateRepair":                         "as redesign-cycle/Started",
			"super-design/redesign-cycle/RedesignGateRepair":                             "as redesign-cycle/Started",
			"super-design/redesign-cycle/BeadsFiledTrackerRepair":                        "as redesign-cycle/Started",
			"super-design/redesign-cycle/BeadsWireTrackerRepair":                         "as redesign-cycle/Started",
			"super-design/GraphPassTrackerRepair":                                        "fixture limit, not by design: the design world's gate tree has no beads, so the judge's check refuses an added edge before GraphPassApply writes it",
			"super-design/LedgerDecisionGateRepair":                                      ledgerRepairs("")["LedgerDecisionGateRepair"],
			"super-design/LedgerFixerGateRepair":                                         ledgerRepairs("")["LedgerFixerGateRepair"],
		},
	}.run(t)
}

func TestFuzzRedesign(t *testing.T) {
	t.Parallel()
	root := skillsRootFor(t)
	one := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d1", BlockedBy: []string{"t0"}}}}
	filed, err := json.Marshal(one)
	if err != nil {
		t.Fatal(err)
	}
	params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}
	draft := func(status StartStatus, lastGood string, claimed ...string) AmendDraft {
		return AmendDraft{Status: status, LastGood: lastGood, Claimed: claimed, Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}}
	}
	const baselineSeeds = 192
	finding := roastIn("§ Goal", "the amended transition breaks the deadline", "Blocking")
	withFinding := NewLedger().Merge(SourceAmendRoast, 3, []Finding{finding})
	asRecorded(withFinding, &finding)
	ids := []string{finding.ID}
	scoped := RoastResult{Verdict: NotConverged, Blocking: 1, Report: wf.Ref[RoastReport]{Path: "r.md"},
		RoundFindings: []RoundFinding{{ID: finding.ID, Severity: finding.Severity, Provenance: ProvenanceEarlier}}}
	// The second draft can claim the fix whether or not the first draft did.
	// Use both ledger histories to seed valid named review evidence.
	var reviewed []any
	for _, ledger := range []Ledger{withFinding, withFinding.Claim(ids)} {
		attempted := ledger.RequireFixVerification(ids).RouteBack("amend-design-1", ids).Claim(ids)
		for _, tip := range []string{headH2, headH3} {
			_, key, ok := attempted.BindFixVerification(finding.ID, tip)
			if !ok {
				t.Fatal("amend fuzz fixture did not produce a bound review key")
			}
			reviewed = append(reviewed, FixVerificationResult{Receipts: []FixVerificationReceipt{{
				FixVerificationKey: key, Disposition: FixVerified, Evidence: "The exact amendment restored the transition deadline.",
			}}})
		}
	}
	fuzzSuite{
		validFor: func(seed int64) map[string][]any {
			if seed < baselineSeeds {
				return nil
			}
			return map[string][]any{
				"Started":        {draft(AmendWritten, amendSecondLastGood, ids...)},
				"fakeRoastRound": {scoped},
				"ReviewFixes":    reviewed,
			}
		},
		factoryFor: func(seed int64) func() *wftest.Sim {
			return func() *wftest.Sim {
				w := redesignWorld()
				if seed >= baselineSeeds {
					l := withFinding
					diff := diffOf(strings.Replace(site2Spec, "goal text", "old goal", 1), site2Spec)
					w = site2World(t, &l, diff)
				}
				w = trackerVariant(gateVariant(w, seed), seed)
				// A lastGood the agent made up is a ref git cannot resolve.
				wftest.UnknownFails(w, "git", "rev_parse", "fatal: ambiguous argument: unknown revision")
				wftest.Set(w, shell.Observe(shell.Run("bash", root+"/super-design/scripts/amend-file-beads", "--amend", "/records/amend-design-1.json").In("/wt")), shell.Result{Stdout: string(filed) + "\n"})
				return wftest.New(redesignHarness(), wftest.WithAssets(root), wftest.WithParams(params), wftest.WithWorld(w))
			}
		},
		seeds: baselineSeeds + 48, // retain the original tracker and graph seeds
		unreachable: with(ledgerRepairs("redesign-cycle/"), map[string]string{
			"redesign-cycle/BeadsFiledRepair":                              "fixture limit, not by design: the fuzz world's amend record names only identities of the tree; the repair is exercised by TestAmendIdentityRepairAcceptsOnlyIdentityEdits",
			"redesign-cycle/scope-grade/scope-grade-unit/ScopeGradeReview": "the legacy fixture does not enable caller-owned grading; TestRedesignScopeReceiptControlsPublicationAndClaim exercises it",
		}),
		valid: map[string][]any{
			"Started": {draft(AmendWritten, amendLastGood), draft(LastGoodBreach, amendLastGood)},
			"fakeRoastRound": {RoastResult{Verdict: Converged, Report: wf.Ref[RoastReport]{Path: "r.md"}},
				RoastResult{Verdict: Capped, Blocking: 2, Report: wf.Ref[RoastReport]{Path: "r.md"}}},
		},
		known: with(fakeRoastStops, map[string]string{
			`ends-silent redesign-cycle/Started edge "lastGood breach" -> RedesignThrash`: "wf-graph-soundness A1: the intentional thrash stop needs Ends(reason)",
		}),
	}.run(t)
}

// The real super-roast, in opted-in PR mode on even seeds and full design mode
// on odd ones, in the scripted roast world of roast_test.go.
func TestFuzzRoast(t *testing.T) {
	dirs := map[int64]string{}
	dirOf := func(seed int64) string {
		if dirs[seed] == "" {
			dirs[seed] = t.TempDir()
		}
		return dirs[seed]
	}
	prior := RoastFindingInput(sfA.Location, "the earlier wording for claim a", "Should-fix")
	linked := group("Should-fix", 1, 0)
	linked.LedgerID = &prior.ID
	run := func(seed int64) *roastRun {
		in, lane := settledByFix(prInput(2), prRoundKey), "correctness"
		if seed%2 == 1 {
			in, lane = settledByFix(designInput(2), designRoundKey), "premortem"
		} else {
			in.Cycle = &RoastCycle{Base: "basesha", Fixes: []string{"headsha"}}
		}
		if seed%3 == 2 {
			in.Options.Scouts = ScoutsBoth // each lane also on the other family
		}
		r := newRoastRunIn(t, dirOf(seed), in, []string{lane}, readyOK, false)
		l := NewLedger().Merge(in.Source, 1, []Finding{prior})
		asRecorded(l, &prior)
		if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
			t.Fatal(err)
		}
		return r
	}
	fuzzSuite{
		validFor: func(seed int64) map[string][]any {
			return map[string][]any{"RoastAssembler": {run(seed).assembled}}
		},
		factoryFor: func(seed int64) func() *wftest.Sim {
			return func() *wftest.Sim {
				r := run(seed)
				return wftest.New(roastHarness(r.in), wftest.WithAssets(r.skills), wftest.WithParams(map[string]string{"slug": roastTestSlug, "runTag": "tag1", "coordinatorSource": "none: test run", "records": "records", "workdir": ".", "integrationWorktree": ".", "base": "main"}), wftest.WithWorld(r.world))
			}
		},
		valid: map[string][]any{
			"RoastTriage":              {RoastTriageResult{Lanes: []string{"security"}, Domains: []string{}}, RoastTriageResult{Lanes: []string{}, Domains: []string{"queueing"}}},
			"RoastScoutRun":            {RoastScoutResult{Findings: []RoastScoutFinding{sfA}}, RoastScoutResult{Findings: []RoastScoutFinding{sfB}}, RoastScoutResult{}},
			"RoastScoutRunOther":       {RoastScoutResult{Findings: []RoastScoutFinding{sfA}}, RoastScoutResult{Findings: []RoastScoutFinding{sfB}}, RoastScoutResult{}},
			"RoastScoutFixReview":      {RoastScoutReviewAnswer{Findings: []RoastScoutFinding{sfA}, ReviewedFixIDs: []FindingID{}}},
			"RoastScoutFixReviewOther": {RoastScoutReviewAnswer{Findings: []RoastScoutFinding{sfA}, ReviewedFixIDs: []FindingID{}}},
			"RoastDedupe":              {groupOf(group("Should-fix", 1, 0, 1)), groupOf(group("Should-fix", 1, 0), group("Nit", 2, 1)), groupOf(linked), RoastDedupeGroups{Groups: []RoastDedupeGroup{}}},
			"RoastSeatJudge": {RoastSeatVote{Verdict: "CONFIRM", Severity: "Should-fix", Evidence: "seat evidence"}, RoastSeatVote{Verdict: "REJECT", Severity: "FYI", Evidence: "seat evidence"},
				RoastSeatVote{Verdict: "UNVERIFIED", Severity: "FYI", Evidence: "e"}},
			"RoastIdentityJudge": {RoastIdentityVote{SameDefect: "yes"}, RoastIdentityVote{SameDefect: "no"}},
			"RoastProvenanceJudge": {
				RoastProvenanceResult{Rows: []RoastProvenanceRow{}},
				RoastProvenanceResult{Rows: []RoastProvenanceRow{
					{Group: "f1", Provenance: ProvenanceIntroduced, Evidence: "headsha replaced the nil guard"},
				}},
			},
			"RoastReporter": {okReport},
		},
		unreachable: map[string]string{
			"super-roast/super-roast-core-scout/RoastScoutFixReview":       "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-roast/super-roast-core-scout/RoastScoutFixReviewOther":  "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-roast/super-roast-extra-scout/RoastScoutFixReview":      "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-roast/super-roast-extra-scout/RoastScoutFixReviewOther": "a fix-review scout runs only for a lane given reviewFixes (a scoped amendment's regression lens); the fuzz corpus builds no scoped amendment: covered by TestScopedAmend* and TestOnlyTheFixReviewScoutReturnsReviewedFixes (sw-tydx)",
			"super-roast/RoastHandAssemble":                                "not by design: entered when assemble-args exits 4, and the hand agent must write the args file itself (a side effect the driver does not emulate); covered by the scripted standalone scenario in roast_test.go",
		},
		known: map[string]string{
			`ends-silent super-roast-judge-seat/RoastSeatJudge edge "unverified" -> RoastSeatUnverified`: "wf-graph-soundness A1: an ordinary UNVERIFIED vote ends the seat at a non-success terminal; mark it Ends(reason) or make it a success outcome",
		},
	}.run(t)
}

// sizeVariant: the seeds past fuzzDesignSeeds (added, so the original seeds
// keep their paths) read a scope tree with a ledger-kept leaf that
// has no sp_size until a size is written (the Codex baseline), so
// ScopeAdmission routes to ScopeSizeRepair.
func sizeVariant(w *wftest.World, seed int64) *wftest.World {
	if seed < fuzzDesignSeeds {
		return w
	}
	sized := false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		// Only the size repair's write for the injected leaf counts: design
		// writes other beads' sizes on the way.
		if id, _, ok := scopeSizeWritten(e); ok && id == "e1.k1" {
			sized = true
		}
	})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			raw, ok := next(d)
			args, _ := json.Marshal(d.Args["argv"])
			if sized || !ok || d.Adapter != "shell" || !strings.Contains(string(args), `"scope-tree"`) {
				return raw, ok
			}
			var res shell.Result
			var rows []map[string]any
			if json.Unmarshal(raw, &res) != nil || json.Unmarshal([]byte(res.Stdout), &rows) != nil {
				return raw, ok
			}
			rows = append(rows, map[string]any{"id": "e1.k1", "parent": "e1", "issue_type": "task", "status": "open", "title": "ledger-kept: [k1] 000000000001 [Nit] spec"})
			out, _ := json.Marshal(rows)
			res.Stdout = string(out)
			b, _ := json.Marshal(res)
			return b, true
		}
	})
	return w
}

// fuzzDesignSeeds are TestFuzzDesign's original seeds; sizeVariant runs on
// the 16 after them.
const fuzzDesignSeeds = 192
