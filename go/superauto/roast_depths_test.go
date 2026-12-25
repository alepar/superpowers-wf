package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func newDepthTestEngine(t *testing.T, def *wf.Def, repo string, modelSpecs ...string) (*wf.Engine, string) {
	t.Helper()
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{
		fsx.Runtime(fsx.Config{}),
		shell.Runtime(shell.Config{}),
		git.Runtime(git.Config{}),
	} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	var modelMap map[string]string
	var labelRules []wf.LabelRule
	if len(modelSpecs) > 0 {
		var err error
		modelMap, labelRules, err = wf.ParseModelMapSpec(modelSpecs...)
		if err != nil {
			t.Fatalf("ParseModelMapSpec(%v): %v", modelSpecs, err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:               []*wf.Def{def},
		Assets:             skillsRootDir(t),
		Harness:            "claude",
		Workspace:          repo,
		StateRoot:          stateDir,
		ModelMap:           modelMap,
		LabelRules:         labelRules,
		SkipModelDiscovery: len(modelSpecs) > 0,
		RunDir:             func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	}).(*wf.Engine)
	return x, stateDir
}

// ---- Suite 1: Unified Depth Parsing, Defaults, and Inheritance ----

func TestUnifiedDepthParsingDefaultsAndInheritance(t *testing.T) {
	t.Parallel()

	if DefaultDesignRoast != DepthStandard {
		t.Fatalf("DefaultDesignRoast = %q, want %q", DefaultDesignRoast, DepthStandard)
	}
	if DefaultCodeRoast != DepthQuick {
		t.Fatalf("DefaultCodeRoast = %q, want %q", DefaultCodeRoast, DepthQuick)
	}

	wantTable := map[RoastDepth]DepthConfig{
		DepthOff:      {Depth: DepthOff, MaxRoastRounds: 0, SkipJudging: true, StepBack: false, SingleJudge: true, SingleScout: false, Off: true},
		DepthQuick:    {Depth: DepthQuick, MaxRoastRounds: 1, SkipJudging: true, StepBack: false, SingleJudge: true, SingleScout: false, Off: false},
		DepthStandard: {Depth: DepthStandard, MaxRoastRounds: 1, SkipJudging: false, StepBack: true, SingleJudge: true, SingleScout: false, Off: false},
		DepthDeep:     {Depth: DepthDeep, MaxRoastRounds: 2, SkipJudging: false, StepBack: true, SingleJudge: false, SingleScout: false, Off: false},
	}

	for _, raw := range []struct {
		in   string
		want RoastDepth
	}{
		{"", DepthStandard},
		{" quick ", DepthQuick},
		{"standard", DepthStandard},
		{" deep ", DepthDeep},
	} {
		cfg, err := ParseDepth(raw.in)
		if err != nil {
			t.Fatalf("ParseDepth(%q) unexpected error: %v", raw.in, err)
		}
		if cfg != wantTable[raw.want] {
			t.Errorf("ParseDepth(%q) = %+v, want %+v", raw.in, cfg, wantTable[raw.want])
		}
	}
	if _, err := ParseDepth("off"); err == nil {
		t.Error("ParseDepth(\"off\") expected error for superroast, got nil")
	}
	if _, err := ParseDepth("ultra"); err == nil {
		t.Error("ParseDepth(\"ultra\") expected error, got nil")
	}

	if cfg, err := ParseDesignRoast(""); err != nil || cfg != wantTable[DepthStandard] {
		t.Errorf("ParseDesignRoast(\"\") = (%+v, %v), want %+v", cfg, err, wantTable[DepthStandard])
	}
	if cfg, err := ParseCodeRoast(""); err != nil || cfg != wantTable[DepthQuick] {
		t.Errorf("ParseCodeRoast(\"\") = (%+v, %v), want %+v", cfg, err, wantTable[DepthQuick])
	}

	for _, d := range []RoastDepth{DepthOff, DepthQuick, DepthStandard, DepthDeep} {
		dc, derr := ParseDesignRoast(string(d))
		cc, cerr := ParseCodeRoast(string(d))
		if derr != nil || cerr != nil {
			t.Fatalf("phase parse(%q): designErr=%v codeErr=%v", d, derr, cerr)
		}
		if dc != wantTable[d] || cc != wantTable[d] {
			t.Errorf("phase parse(%q): design=%+v code=%+v, want %+v", d, dc, cc, wantTable[d])
		}
	}

	// Default resolution when both phase param and --param depth are unset.
	if got := resolvePhaseRoast(DesignRoastParam, "", "", DefaultDesignRoast); got != wantTable[DepthStandard] {
		t.Errorf("unset design-roast resolved to %+v, want standard", got)
	}
	if got := resolvePhaseRoast(CodeRoastParam, "", "", DefaultCodeRoast); got != wantTable[DepthQuick] {
		t.Errorf("unset code-roast resolved to %+v, want quick", got)
	}

	// --param depth=... sets unset phase depths.
	for _, inherited := range []RoastDepth{DepthQuick, DepthStandard, DepthDeep} {
		if got := resolvePhaseRoast(DesignRoastParam, "", string(inherited), DefaultDesignRoast); got != wantTable[inherited] {
			t.Errorf("design-roast inheriting depth=%q -> %+v, want %+v", inherited, got, wantTable[inherited])
		}
		if got := resolvePhaseRoast(CodeRoastParam, "", string(inherited), DefaultCodeRoast); got != wantTable[inherited] {
			t.Errorf("code-roast inheriting depth=%q -> %+v, want %+v", inherited, got, wantTable[inherited])
		}
	}

	// Explicit phase param overrides --param depth=...
	if got := resolvePhaseRoast(DesignRoastParam, "deep", "quick", DefaultDesignRoast); got != wantTable[DepthDeep] {
		t.Errorf("explicit design-roast=deep with depth=quick -> %+v, want deep", got)
	}
	if got := resolvePhaseRoast(CodeRoastParam, "quick", "deep", DefaultCodeRoast); got != wantTable[DepthQuick] {
		t.Errorf("explicit code-roast=quick with depth=deep -> %+v, want quick", got)
	}
	if got := resolvePhaseRoast(CodeRoastParam, "off", "deep", DefaultCodeRoast); got != wantTable[DepthOff] {
		t.Errorf("explicit code-roast=off with depth=deep -> %+v, want off", got)
	}

	if codeRoastParamSpec.Value != string(DepthQuick) {
		t.Errorf("codeRoastParamSpec.Value = %q, want %q", codeRoastParamSpec.Value, DepthQuick)
	}
	if designRoastParamSpec.Value != string(DepthStandard) {
		t.Errorf("designRoastParamSpec.Value = %q, want %q", designRoastParamSpec.Value, DepthStandard)
	}
	for _, pf := range []wf.PreflightCheck{depthPreflight(), designRoastPreflight(), codeRoastPreflight()} {
		if ref := pf.Run(wf.PreflightContext{Params: map[string]string{
			DepthParam:       "bogus",
			DesignRoastParam: "bogus",
			CodeRoastParam:   "bogus",
		}}); ref == nil {
			t.Errorf("expected preflight %q to refuse bogus depth", pf.Name)
		}
	}
}

// ---- Suite 2: Quick Mode Skip-Judging E2E (ModePR, ModeDesign, SuperAuto, Fallback) ----

func TestQuickModeSkipJudgingEndToEnd(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("standalone_superroast_pr_and_design_quick_and_min_severity", func(t *testing.T) {
		t.Parallel()
		for _, mode := range []RoastMode{ModePR, ModeDesign} {
			t.Run(string(mode), func(t *testing.T) {
				t.Parallel()
				repo := preflightReadyRepo(t, "main")
				specRel := "docs/superpowers/specs/qdemo/design.md"
				if mode == ModePR {
					testGitCmd(t, repo, "checkout", "-q", "-b", "feat/quick-pr")
					_ = commitInWorktree(t, repo, "pkg/a.go", "package pkg\nfunc A() {}\n", "add a")
					_ = commitInWorktree(t, repo, "pkg/b.go", "package pkg\nfunc B() {}\n", "add b")
					_ = commitInWorktree(t, repo, "pkg/c.go", "package pkg\nfunc C() {}\n", "add c")
				} else {
					_ = commitInWorktree(t, repo, specRel, "# Quick Spec\n\n## Section A\nDetails.\n", "add spec")
				}

				def := SuperRoast()
				x, stateDir := newDepthTestEngine(t, def, repo)
				target := "HEAD"
				if mode == ModeDesign {
					target = specRel
				}
				runID, err := x.Run(def, map[string]string{
					"mode":           string(mode),
					"target":         target,
					"slug":           "qroast-" + string(mode),
					"base":           "main",
					"repo":           ".",
					DepthParam:       string(DepthQuick),
					MinSeverityParam: string(SeverityShouldFix),
				}, Options{Scouts: ScoutsSame})
				if err != nil {
					t.Fatalf("run: %v", err)
				}

				visits := map[string]int{}
				var sawSkipJudging string
				var dedupePrompt string
				var scoutSent bool
				var ended bool
				var endOutcome wf.Outcome

				for range 80 {
					ins, err := x.Next(runID, "")
					if err != nil {
						t.Fatalf("next: %v", err)
					}
					if len(ins) == 0 {
						continue
					}
					if ins[0].Kind == wf.InstructionEnded {
						ended = true
						endOutcome = ins[0].Outcome
						break
					}
					for _, in := range ins {
						if in.Kind != wf.InstructionAgent {
							t.Fatalf("unexpected instruction kind %v state %s", in.Kind, in.State)
						}
						key := stateKey(in.State)
						visits[key]++
						switch key {
						case "RoastExplore":
							raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"pkg/a.go"}})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit RoastExplore: %v", err)
							}
						case "RoastScoutRun":
							findings := []RoastScoutFinding{}
							if !scoutSent {
								scoutSent = true
								locA, locB, locC := "pkg/a.go:1", "pkg/b.go:1", "pkg/c.go:1"
								var pA, pB, pC []form.Of[form.RepoPath]
								if mode == ModePR {
									pA = []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("pkg/a.go")}
									pB = []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("pkg/b.go")}
									pC = []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("pkg/c.go")}
								} else {
									locA, locB, locC = specRel+":1", specRel+":2", specRel+":3"
									sp := form.MustParse[form.RepoPath](specRel)
									pA, pB, pC = []form.Of[form.RepoPath]{sp}, []form.Of[form.RepoPath]{sp}, []form.Of[form.RepoPath]{sp}
								}
								findings = []RoastScoutFinding{
									{Claim: "raw blocking claim", Location: locA, Paths: pA, Category: "correctness", Evidence: "nil deref in A", Kind: "ISSUE"},
									{Claim: "raw should-fix claim", Location: locB, Paths: pB, Category: "edge-cases", Evidence: "missing check in B", Kind: "ISSUE"},
									{Claim: "minor naming nit", Location: locC, Paths: pC, Category: "clarity", Evidence: "prefer clearer name in C", Kind: "ISSUE"},
								}
							}
							raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit RoastScoutRun: %v", err)
							}
						case "RoastDedupe":
							sawSkipJudging = in.Inputs["SKIP_JUDGING"]
							dedupePrompt = in.Prompt
							var pool []struct {
								ID    int    `json:"id"`
								Claim string `json:"claim"`
							}
							if err := json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool); err != nil {
								t.Fatalf("unmarshal FINDINGS_JSON: %v", err)
							}
							if len(pool) != 3 {
								t.Fatalf("FINDINGS_JSON count = %d, want 3", len(pool))
							}
							var idBlock, idShould, idNit int
							for _, item := range pool {
								switch {
								case strings.Contains(item.Claim, "blocking"):
									idBlock = item.ID
								case strings.Contains(item.Claim, "should-fix"):
									idShould = item.ID
								default:
									idNit = item.ID
								}
							}
							bogusLedger := "r9.99"
							raw, _ := json.Marshal(RoastDedupeGroups{
								Groups: []RoastDedupeGroup{
									{IDs: []int{idBlock}, SuggestedSeverity: SeverityBlocking, Rank: 1, MergedClaim: "Merged blocking claim", LedgerID: &bogusLedger},
									{IDs: []int{idShould}, SuggestedSeverity: SeverityShouldFix, Rank: 2, MergedClaim: "Merged should-fix claim"},
									{IDs: []int{idNit}, SuggestedSeverity: SeverityNit, Rank: 3, MergedClaim: "Merged minor nit"},
								},
							})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit RoastDedupe: %v", err)
							}
						default:
							t.Fatalf("unexpected agent state in quick roast: %s", in.State)
						}
					}
				}

				if !ended || endOutcome != wf.Success {
					t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
				}
				if visits["RoastExplore"] != 1 || visits["RoastDedupe"] != 1 {
					t.Errorf("visits = %v, want RoastExplore=1 and RoastDedupe=1", visits)
				}
				if visits["RoastScoutRun"] < 2 {
					t.Errorf("RoastScoutRun visits = %d, want full parallel scout fan-out (>= 2)", visits["RoastScoutRun"])
				}
				for _, forbidden := range []string{"RoastJudgeExplore", "RoastSeatJudge", "RoastIdentityJudge", "RoastJudgeFileExplore"} {
					if visits[forbidden] != 0 {
						t.Errorf("quick mode executed forbidden judge state %s (%d times)", forbidden, visits[forbidden])
					}
				}
				if sawSkipJudging != "true" {
					t.Errorf("RoastDedupe SKIP_JUDGING = %q, want \"true\"", sawSkipJudging)
				}
				if !strings.Contains(dedupePrompt, "### Quick mode") {
					t.Errorf("RoastDedupe prompt missing Quick mode direct-promotion guidance:\n%s", dedupePrompt)
				}

				recDir := filepath.Join(stateDir, "runs", string(runID), "records")
				reportBytes, err := os.ReadFile(filepath.Join(recDir, fmt.Sprintf("roast-%s-1.md", mode)))
				if err != nil {
					t.Fatalf("read roast report: %v", err)
				}
				reportMD := string(reportBytes)
				for _, want := range []string{"Merged blocking claim", "Merged should-fix claim", "Merged minor nit"} {
					if !strings.Contains(reportMD, want) {
						t.Errorf("roast report missing %q:\n%s", want, reportMD)
					}
				}

				// Unit-verify buildQuickReport directly on the same shape to check prior-candidate LedgerID validation, PanelGaps, and Nits bucket.
				items := []RoastFinding{
					{ID: "F1", LedgerID: "r9.99", SuggestedSeverity: string(SeverityBlocking), RoastScoutFinding: RoastScoutFinding{Claim: "Merged blocking claim", Location: "pkg/a.go:1", Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("pkg/a.go")}, Evidence: "nil deref in A"}},
					{ID: "F2", LedgerID: "r1.2", SuggestedSeverity: string(SeverityShouldFix), RoastScoutFinding: RoastScoutFinding{Claim: "Merged should-fix claim", Location: "pkg/b.go:1", Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("pkg/b.go")}, Evidence: "missing check in B"}},
					{ID: "F3", SuggestedSeverity: string(SeverityNit), RoastScoutFinding: RoastScoutFinding{Claim: "Merged minor nit", Location: "pkg/c.go:1", Paths: []form.Of[form.RepoPath]{form.MustParse[form.RepoPath]("pkg/c.go")}, Evidence: "prefer clearer name in C"}},
				}
				qr, _ := buildQuickReport(items, []RoastLedgerCandidate{{ID: "r1.2", Anchor: "pkg/b.go:1", Claim: "prior"}}, string(SeverityShouldFix))
				if len(qr.Confirmed) != 2 || qr.Confirmed[0].LedgerID != "" || qr.Confirmed[1].LedgerID != "r1.2" {
					t.Errorf("buildQuickReport Confirmed = %+v, want 2 items with hallucinated r9.99 stripped and valid r1.2 preserved", qr.Confirmed)
				}
				if len(qr.Nits) != 1 || !strings.Contains(qr.Nits[0], "Merged minor nit") {
					t.Errorf("buildQuickReport Nits = %v, want 1 nit", qr.Nits)
				}
				if qr.SeatAgreement != "skipped (quick: scouts + dedupe only)" {
					t.Errorf("SeatAgreement = %q, want skipped (quick: scouts + dedupe only)", qr.SeatAgreement)
				}
			})
		}
	})

	t.Run("superauto_default_quick_code_roast_and_quick_design_roast_skip_judges_and_stepback", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newDepthTestEngine(t, def, repo)
		slug := "sa-quick-e2e"

		// Omit CodeRoastParam so DefaultCodeRoast (quick) is exercised end-to-end.
		runID, err := x.Run(def, map[string]string{
			"goal":               "Ship app.txt containing READY",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthQuick),
			DesignResearchParam:  string(ResearchModeOff),
			ProductCritiqueParam: string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			"suite-command":      `grep -qx READY app.txt`,
		}, Options{Autonomous: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		specRel := "docs/superpowers/specs/" + slug + "/design.md"
		visits := map[string]int{}
		var designScoutFired, codeScoutFired bool
		var ended bool
		var endOutcome wf.Outcome

		for range 240 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if ins[0].Kind == wf.InstructionEnded {
				ended = true
				endOutcome = ins[0].Outcome
				break
			}
			for _, in := range ins {
				switch in.Kind {
				case wf.InstructionHumanGate:
					if err := x.Answer(runID, in.State, "coordinator"); err != nil {
						t.Fatalf("answer %s: %v", in.State, err)
					}
				case wf.InstructionAgent:
					key := stateKey(in.State)
					visits[key]++
					switch {
					case in.State == "Design":
						_ = commitInWorktree(t, intWT, specRel, "# Spec v1\n", "add spec v1")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "initial spec",
							"tasks":    []map[string]any{{"id": "T1", "title": "write app", "goal": "write app.txt", "paths": []string{"app.txt"}}},
						})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit Design: %v", err)
						}
					case in.State == "DesignTrim":
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
							t.Fatalf("submit DesignTrim: %v", err)
						}
					case in.State == "DesignRefine":
						_ = commitInWorktree(t, intWT, specRel, "# Spec v2\nClarified READY output.\n", "refine spec v2")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "refined spec",
							"tasks":    []map[string]any{{"id": "T1", "title": "write app", "goal": "write app.txt", "paths": []string{"app.txt"}}},
						})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit DesignRefine: %v", err)
						}
					case key == "RoastExplore":
						raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"app.txt"}})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit RoastExplore: %v", err)
						}
					case key == "RoastScoutRun":
						findings := []RoastScoutFinding{}
						switch {
						case strings.HasPrefix(in.Child, "DesignRoast") && !designScoutFired:
							designScoutFired = true
							sp := form.MustParse[form.RepoPath](specRel)
							findings = []RoastScoutFinding{{
								Claim:    "Spec omits exact READY token requirement",
								Location: specRel + ":1",
								Paths:    []form.Of[form.RepoPath]{sp},
								Category: "completeness",
								Evidence: "No token specified in v1.",
								Kind:     "ISSUE",
							}}
						case strings.HasPrefix(in.Child, "RoastCode") && !codeScoutFired:
							codeScoutFired = true
							ap := form.MustParse[form.RepoPath]("app.txt")
							findings = []RoastScoutFinding{{
								Claim:    "app.txt writes DRAFT instead of READY",
								Location: "app.txt:1",
								Paths:    []form.Of[form.RepoPath]{ap},
								Category: "correctness",
								Evidence: "Line 1 is DRAFT.",
								Kind:     "ISSUE",
							}}
						}
						raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit RoastScoutRun (%s): %v", in.State, err)
						}
					case key == "RoastDedupe":
						var pool []struct {
							ID int `json:"id"`
						}
						_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
						groups := []RoastDedupeGroup{}
						for i, p := range pool {
							groups = append(groups, RoastDedupeGroup{
								IDs:               []int{p.ID},
								SuggestedSeverity: SeverityBlocking,
								Rank:              i + 1,
								MergedClaim:       "Direct quick finding",
							})
						}
						raw, _ := json.Marshal(RoastDedupeGroups{Groups: groups})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit RoastDedupe: %v", err)
						}
					case in.State == "TestDiffAudit":
						raw, _ := json.Marshal(TestDiffAuditOutput{Clean: true, Summary: "clean", Findings: []TestAuditFinding{}})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit TestDiffAudit: %v", err)
						}
					case key == "TaskWorker":
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						content := "DRAFT\n"
						if strings.HasPrefix(strings.TrimSpace(in.Inputs["TASK_ID"]), "fix-") {
							content = "READY\n"
						}
						head := commitInWorktree(t, tw, "app.txt", content, "update app.txt")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "wrote app.txt"})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit TaskWorker: %v", err)
						}
					default:
						t.Fatalf("unexpected agent state in quick superauto run: %s", in.State)
					}
				}
			}
		}

		if !ended || endOutcome != wf.Success {
			t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
		}
		for _, forbidden := range []string{"DesignStepBack", "StepBack", "RoastJudgeExplore", "RoastSeatJudge", "RoastIdentityJudge", "RoastJudgeFileExplore"} {
			if visits[forbidden] != 0 {
				t.Errorf("quick superauto run executed forbidden state %s (%d times)", forbidden, visits[forbidden])
			}
		}
		if visits["DesignRefine"] != 1 {
			t.Errorf("DesignRefine visits = %d, want 1", visits["DesignRefine"])
		}
		if visits["RoastExplore"] != 2 {
			// DesignRoast (1) + RoastCode (1); FinalFixRoast is RegressionOnly (SkipExplore=true).
			t.Errorf("RoastExplore visits = %d, want 2 (DesignRoast + RoastCode)", visits["RoastExplore"])
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if !assess.Ready || len(facts.PanelGaps) != 0 || facts.RoastDegraded {
			t.Errorf("unexpected assessment: Ready=%v PanelGaps=%v RoastDegraded=%v Reasons=%v", assess.Ready, facts.PanelGaps, facts.RoastDegraded, assess.Reasons)
		}
	})

	t.Run("quick_mode_dedupe_failure_fallback_promotes_raw_without_panels", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		specRel := "docs/superpowers/specs/qfb/design.md"
		_ = commitInWorktree(t, repo, specRel, "# Spec\n", "add spec")

		def := SuperRoast()
		x, stateDir := newDepthTestEngine(t, def, repo)
		runID, err := x.Run(def, map[string]string{
			"mode":     string(ModeDesign),
			"target":   specRel,
			"slug":     "qfb-roast",
			"base":     "main",
			"repo":     ".",
			DepthParam: string(DepthQuick),
		}, Options{Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		visits := map[string]int{}
		var scoutSent, ended bool
		var endOutcome wf.Outcome
		for range 80 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if ins[0].Kind == wf.InstructionEnded {
				ended = true
				endOutcome = ins[0].Outcome
				break
			}
			for _, in := range ins {
				if in.Kind == wf.InstructionRecovery {
					if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
						t.Fatalf("recover %s: %v", in.State, err)
					}
					continue
				}
				if in.Kind != wf.InstructionAgent {
					t.Fatalf("unexpected instruction %v in %s", in.Kind, in.State)
				}
				key := stateKey(in.State)
				visits[key]++
				switch key {
				case "RoastExplore":
					raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{specRel}})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case "RoastScoutRun":
					findings := []RoastScoutFinding{}
					if !scoutSent {
						scoutSent = true
						sp := form.MustParse[form.RepoPath](specRel)
						findings = []RoastScoutFinding{{
							Claim:    "Fallback raw design issue",
							Location: specRel + ":1",
							Paths:    []form.Of[form.RepoPath]{sp},
							Category: "architecture",
							Evidence: "Missing rollback contract.",
							Kind:     "ISSUE",
						}}
					}
					raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case "RoastDedupe":
					if _, err := x.FailedAs(runID, in.Name, "dedupe model timeout", wf.FailBlocked); err != nil {
						t.Fatalf("FailedAs RoastDedupe: %v", err)
					}
				default:
					t.Fatalf("unexpected state after quick dedupe fallback: %s", in.State)
				}
			}
		}

		if !ended || endOutcome != wf.Success {
			t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
		}
		for _, forbidden := range []string{"RoastJudgeExplore", "RoastSeatJudge", "RoastIdentityJudge"} {
			if visits[forbidden] != 0 {
				t.Errorf("quick fallback entered judge state %s", forbidden)
			}
		}
		reportBytes, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", "roast-design-1.md"))
		if err != nil {
			t.Fatalf("read fallback report: %v", err)
		}
		if !strings.Contains(string(reportBytes), "Fallback raw design issue") {
			t.Errorf("fallback report missing promoted raw finding:\n%s", string(reportBytes))
		}
	})
}

// ---- Suite 3: Design Multi-Round deep Loop + DesignStepBack + Delta Spec Diff E2E ----

func TestDesignMultiRoundStepBackAndDeltaSpecEndToEnd(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("standard_single_round_runs_design_step_back_without_snapshot", func(t *testing.T) {
		t.Parallel()
		r := newResearchRun(t, "off", map[string]string{DesignRoastParam: string(DepthStandard)})
		var scoutFired bool
		r.handlers["Design"] = func(in wf.Instruction) (json.RawMessage, bool) {
			_ = commitInWorktree(t, r.worktree(), researchSpecRel, "# Standard Spec\n\n## API\nv1\n", "spec v1")
			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
			return trimPlanJSON(t, researchSpecRel, "initial", []TaskSpec{t1}), true
		}
		r.handlers["RoastScoutRun"] = func(in wf.Instruction) (json.RawMessage, bool) {
			findings := []RoastScoutFinding{}
			if !scoutFired {
				scoutFired = true
				sp := form.MustParse[form.RepoPath](researchSpecRel)
				findings = []RoastScoutFinding{{
					Claim: "API section misses error code", Location: researchSpecRel + ":3",
					Paths: []form.Of[form.RepoPath]{sp}, Category: "completeness", Evidence: "v1 lacks error semantics", Kind: "ISSUE",
				}}
			}
			out, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
			return out, true
		}
		r.handlers["RoastSeatJudge"] = func(in wf.Instruction) (json.RawMessage, bool) {
			writeVoteDocs(in)
			out, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityShouldFix, Evidence: "confirmed missing error code"})
			return out, true
		}
		r.handlers["DesignStepBack"] = func(in wf.Instruction) (json.RawMessage, bool) {
			out, _ := json.Marshal(designStepBackAdvice{
				Diagnosis: "STD_STEPBACK_DIAGNOSIS",
				Guidance:  "STD_STEPBACK_GUIDANCE",
			})
			return out, true
		}
		requireSuccess(t, r.drive())

		if r.visits["DesignStepBack"] != 1 || r.visits["DesignRefine"] != 1 || r.visits["RoastExplore"] != 1 {
			t.Fatalf("visits = %v, want DesignStepBack=1 DesignRefine=1 RoastExplore=1", r.visits)
		}
		refIn := r.inputs["DesignRefine"][0]
		if refIn["STEP_BACK_DIAGNOSIS"] != "STD_STEPBACK_DIAGNOSIS" || refIn["STEP_BACK_GUIDANCE"] != "STD_STEPBACK_GUIDANCE" {
			t.Errorf("DesignRefine inputs missing step-back advice: %v", refIn)
		}
		if !strings.Contains(r.prompts["DesignRefine"][0], "STD_STEPBACK_DIAGNOSIS") || !strings.Contains(r.prompts["DesignRefine"][0], "STD_STEPBACK_GUIDANCE") {
			t.Errorf("DesignRefine prompt missing rendered step-back sections:\n%s", r.prompts["DesignRefine"][0])
		}
		if r.fileExists(filepath.Join(r.records, "design-spec-r1.md")) {
			t.Error("single-round standard design-roast should not snapshot design-spec-r1.md")
		}
	})

	t.Run("deep_two_rounds_delta_spec_diff_3_judge_panel_and_round2_stale_stepback_guard", func(t *testing.T) {
		t.Parallel()
		r := newResearchRun(t, "off", map[string]string{DesignRoastParam: string(DepthDeep)})

		var padding strings.Builder
		for i := 1; i <= 18; i++ {
			fmt.Fprintf(&padding, "Padding paragraph line %d keeping unchanged body outside 5-line diff context.\n", i)
		}
		specV1 := "# Deep Design Spec\n\n## Unchanged Architecture\nUNCHANGED_BODY_SENTINEL_LINE\n" + padding.String() + "\n## Auth Section\nToken format v1 (underspecified).\n"
		specV2 := "# Deep Design Spec\n\n## Unchanged Architecture\nUNCHANGED_BODY_SENTINEL_LINE\n" + padding.String() + "\n## Auth Section\nToken format v2 with explicit expiry and audience check.\n"

		r.handlers["Design"] = func(in wf.Instruction) (json.RawMessage, bool) {
			_ = commitInWorktree(t, r.worktree(), researchSpecRel, specV1, "spec v1")
			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
			return trimPlanJSON(t, researchSpecRel, "v1", []TaskSpec{t1}), true
		}

		var round1ScoutFired, round2ScoutFired bool
		var round2SawRegressionLens bool
		r.handlers["RoastScoutRun"] = func(in wf.Instruction) (json.RawMessage, bool) {
			isDelta := in.Inputs["DELTA_MODE"] == "true"
			if isDelta && in.Inputs["LANE_NAME"] == "regression" {
				round2SawRegressionLens = true
			}
			findings := []RoastScoutFinding{}
			sp := form.MustParse[form.RepoPath](researchSpecRel)
			if !isDelta && !round1ScoutFired {
				round1ScoutFired = true
				findings = []RoastScoutFinding{{
					Claim: "Auth token format v1 lacks expiry", Location: researchSpecRel + ":25",
					Paths: []form.Of[form.RepoPath]{sp}, Category: "security", Evidence: "v1 omits expiry", Kind: "ISSUE",
				}}
			} else if isDelta && !round2ScoutFired {
				round2ScoutFired = true
				findings = []RoastScoutFinding{{
					Claim: "Auth token format v2 lacks clock-skew tolerance", Location: researchSpecRel + ":25",
					Paths: []form.Of[form.RepoPath]{sp}, Category: "edge-cases", Evidence: "v2 expiry check has zero skew tolerance", Kind: "ISSUE",
				}}
			}
			out, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
			return out, true
		}

		r.handlers["RoastSeatJudge"] = func(in wf.Instruction) (json.RawMessage, bool) {
			writeVoteDocs(in)
			// Have reproduce dissent so deep's 3-judge panel spawns the 3rd tiebreaker (refute) seat each round.
			verdict := RoastSeatVerdict("CONFIRM")
			sev := SeverityBlocking
			if strings.HasSuffix(in.Name, "-reproduce") || strings.Contains(in.Child, "-reproduce") {
				verdict = "REJECT"
				sev = SeverityFYI
			}
			out, _ := json.Marshal(RoastSeatAnswer{Verdict: verdict, Severity: sev, Evidence: "evaluated auth spec gap"})
			return out, true
		}

		stepBackCall := 0
		r.handlers["DesignStepBack"] = func(in wf.Instruction) (json.RawMessage, bool) {
			stepBackCall++
			if stepBackCall == 1 {
				out, _ := json.Marshal(designStepBackAdvice{
					Diagnosis: "R1_ONLY_DIAGNOSIS",
					Guidance:  "R1_ONLY_GUIDANCE",
				})
				return out, true
			}
			// Round 2 DesignStepBack fails: stale Round 1 advice MUST NOT leak into Round 2 DesignRefine!
			if _, err := r.x.(*wf.Engine).FailedAs(r.run, in.Name, "round-2 step-back unavailable", wf.FailBlocked); err != nil {
				t.Fatalf("FailedAs DesignStepBack r2: %v", err)
			}
			return nil, false
		}

		refineCall := 0
		r.handlers["DesignRefine"] = func(in wf.Instruction) (json.RawMessage, bool) {
			refineCall++
			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
			if refineCall == 1 {
				_ = commitInWorktree(t, r.worktree(), researchSpecRel, specV2, "spec v2")
				return trimPlanJSON(t, researchSpecRel, "v2", []TaskSpec{t1}), true
			}
			_ = commitInWorktree(t, r.worktree(), researchSpecRel, specV2+"\nClock skew: 30s.\n", "spec v3")
			return trimPlanJSON(t, researchSpecRel, "v3", []TaskSpec{t1}), true
		}

		requireSuccess(t, r.drive())

		// 2 rounds total (capped at 2), 3-judge panel each round (6 total judge seat visits), 2 step-backs, 2 refines.
		if r.visits["RoastExplore"] != 2 || r.visits["DesignStepBack"] != 2 || r.visits["DesignRefine"] != 2 {
			t.Fatalf("visits = %v, want RoastExplore=2 DesignStepBack=2 DesignRefine=2", r.visits)
		}
		if r.visits["RoastSeatJudge"] != 6 {
			t.Errorf("RoastSeatJudge visits = %d, want 6 (3-judge panel x 2 rounds)", r.visits["RoastSeatJudge"])
		}
		if !round2SawRegressionLens {
			t.Error("expected Round 2 design delta roast to include the regression scout lens")
		}

		// Snapshot design-spec-r1.md exists with v1 content; no design-spec-r2.md written on final round.
		snap1, err := os.ReadFile(filepath.Join(r.records, "design-spec-r1.md"))
		if err != nil {
			t.Fatalf("missing design-spec-r1.md snapshot: %v", err)
		}
		if string(snap1) != specV1 {
			t.Errorf("design-spec-r1.md content mismatch:\ngot:\n%s\nwant:\n%s", string(snap1), specV1)
		}
		if r.fileExists(filepath.Join(r.records, "design-spec-r2.md")) {
			t.Error("round 2 (at maxRoastRounds=2) must not write design-spec-r2.md")
		}

		// Round 1 vs Round 2 RoastExplore inputs:
		expR1 := r.inputs["RoastExplore"][0]
		expR2 := r.inputs["RoastExplore"][1]
		if expR1["DELTA_MODE"] != "" {
			t.Errorf("Round 1 RoastExplore DELTA_MODE = %q, want empty", expR1["DELTA_MODE"])
		}
		if !strings.Contains(expR1["PREBUNDLE"], "UNCHANGED_BODY_SENTINEL_LINE") {
			t.Errorf("Round 1 PREBUNDLE should contain full spec body:\n%s", expR1["PREBUNDLE"])
		}
		if expR2["DELTA_MODE"] != "true" {
			t.Errorf("Round 2 RoastExplore DELTA_MODE = %q, want \"true\"", expR2["DELTA_MODE"])
		}
		if expR2["PRIOR_FINDINGS"] == "" {
			t.Error("Round 2 RoastExplore PRIOR_FINDINGS should be populated")
		}
		if expR2["PRIOR_REPORT"] != "" {
			t.Errorf("Round 2 RoastExplore PRIOR_REPORT should be omitted, got %q", expR2["PRIOR_REPORT"])
		}
		if !strings.Contains(expR2["PREBUNDLE"], "=== spec diff (previous -> current:") ||
			!strings.Contains(expR2["PREBUNDLE"], "=== current spec headings (1-based lines:") ||
			!strings.Contains(expR2["PREBUNDLE"], "+Token format v2") {
			t.Errorf("Round 2 PREBUNDLE missing diff or headings:\n%s", expR2["PREBUNDLE"])
		}
		if strings.Contains(expR2["PREBUNDLE"], "UNCHANGED_BODY_SENTINEL_LINE") {
			t.Errorf("Round 2 delta PREBUNDLE leaked unchanged spec body outside diff context:\n%s", expR2["PREBUNDLE"])
		}

		// Round 2 RoastDedupe retains PRIOR_REPORT and AMEND_SCOPE for ledger resolution.
		dedupeR2 := r.inputs["RoastDedupe"][1]
		if dedupeR2["PRIOR_REPORT"] == "" || dedupeR2["AMEND_SCOPE"] == "" {
			t.Errorf("Round 2 RoastDedupe missing PRIOR_REPORT or AMEND_SCOPE: PRIOR_REPORT=%q AMEND_SCOPE=%q", dedupeR2["PRIOR_REPORT"], dedupeR2["AMEND_SCOPE"])
		}

		// Round 1 DesignRefine received R1 advice; Round 2 DesignRefine received NO stale R1 advice after R2 DesignStepBack failed!
		if r.inputs["DesignRefine"][0]["STEP_BACK_DIAGNOSIS"] != "R1_ONLY_DIAGNOSIS" {
			t.Errorf("Round 1 DesignRefine missing R1_ONLY_DIAGNOSIS: %v", r.inputs["DesignRefine"][0])
		}
		if r.inputs["DesignRefine"][1]["STEP_BACK_DIAGNOSIS"] != "" || r.inputs["DesignRefine"][1]["STEP_BACK_GUIDANCE"] != "" {
			t.Errorf("Round 2 DesignRefine leaked stale Round 1 step-back advice after Round 2 failure: %v", r.inputs["DesignRefine"][1])
		}
	})

	t.Run("deep_clean_on_round2_skips_second_step_back_and_refine", func(t *testing.T) {
		t.Parallel()
		r := newResearchRun(t, "off", map[string]string{DesignRoastParam: string(DepthDeep)})
		r.handlers["Design"] = func(in wf.Instruction) (json.RawMessage, bool) {
			_ = commitInWorktree(t, r.worktree(), researchSpecRel, "# Spec v1\n", "v1")
			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
			return trimPlanJSON(t, researchSpecRel, "v1", []TaskSpec{t1}), true
		}
		var r1ScoutFired bool
		r.handlers["RoastScoutRun"] = func(in wf.Instruction) (json.RawMessage, bool) {
			findings := []RoastScoutFinding{}
			if in.Inputs["DELTA_MODE"] == "" && !r1ScoutFired {
				r1ScoutFired = true
				sp := form.MustParse[form.RepoPath](researchSpecRel)
				findings = []RoastScoutFinding{{
					Claim: "Missing detail in v1", Location: researchSpecRel + ":1",
					Paths: []form.Of[form.RepoPath]{sp}, Category: "completeness", Evidence: "v1 brief", Kind: "ISSUE",
				}}
			}
			out, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
			return out, true
		}
		r.handlers["RoastSeatJudge"] = func(in wf.Instruction) (json.RawMessage, bool) {
			writeVoteDocs(in)
			out, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityShouldFix, Evidence: "confirmed"})
			return out, true
		}
		r.handlers["DesignRefine"] = func(in wf.Instruction) (json.RawMessage, bool) {
			_ = commitInWorktree(t, r.worktree(), researchSpecRel, "# Spec v2\nComplete.\n", "v2")
			t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
			return trimPlanJSON(t, researchSpecRel, "v2", []TaskSpec{t1}), true
		}

		requireSuccess(t, r.drive())
		if r.visits["RoastExplore"] != 2 || r.visits["DesignStepBack"] != 1 || r.visits["DesignRefine"] != 1 {
			t.Fatalf("visits = %v, want RoastExplore=2 DesignStepBack=1 DesignRefine=1", r.visits)
		}
	})

	t.Run("deep_with_roast_and_hybrid_research_accumulates_dossier_and_deducts_spike_budget", func(t *testing.T) {
		t.Parallel()
		for _, mode := range []string{"roast", "hybrid"} {
			t.Run(mode, func(t *testing.T) {
				t.Parallel()
				spikeCap := "1"
				wantTotalItems := 2
				if mode == "hybrid" {
					spikeCap = "2" // 1 triage spike + 1 round-1 roast counter-spike -> 0 left for round 2!
					wantTotalItems = 3
				}
				r := newResearchRun(t, mode, map[string]string{
					DesignRoastParam: string(DepthDeep),
					SpikeCapParam:    spikeCap,
				})
				if mode == "hybrid" {
					r.handlers["ResearchTriage"] = triageWith(spikeItem("R1"))
					r.handlers["SpikeWorker"] = func(in wf.Instruction) (json.RawMessage, bool) {
						logPath := absIn(r.repo, in.Inputs["SPIKE_LOG_PATH"])
						_ = os.MkdirAll(filepath.Dir(logPath), 0o755)
						_ = os.WriteFile(logPath, []byte("triage probe ok\n"), 0o644)
						f := ResearchFinding{
							ID: "R1", Kind: ResearchSpike, Status: ResearchVerified,
							Conclusion:         "triage spike verified base flag",
							DesignImplications: []string{"keep flag parsing in main"},
							SpikeCommand:       "go run ./probe", SpikeArtifact: logPath,
							Citations: []ResearchCitation{{Source: "go run ./probe", Quote: "triage probe ok"}},
						}
						out, _ := json.Marshal(f)
						return out, true
					}
				}
				r.handlers["Design"] = func(in wf.Instruction) (json.RawMessage, bool) {
					_ = commitInWorktree(t, r.worktree(), researchSpecRel, "# Research Spec v1\n", "v1")
					t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
					return trimPlanJSON(t, researchSpecRel, "v1", []TaskSpec{t1}), true
				}
				r.handlers["DesignRefine"] = func(in wf.Instruction) (json.RawMessage, bool) {
					_ = commitInWorktree(t, r.worktree(), researchSpecRel, "# Research Spec v2\nAmended.\n", "v2")
					t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")
					return trimPlanJSON(t, researchSpecRel, "v2", []TaskSpec{t1}), true
				}

				var r1Scout, r2Scout bool
				r.handlers["RoastScoutRun"] = func(in wf.Instruction) (json.RawMessage, bool) {
					isDelta := in.Inputs["DELTA_MODE"] == "true"
					findings := []RoastScoutFinding{}
					sp := form.MustParse[form.RepoPath](researchSpecRel)
					if !isDelta && !r1Scout {
						r1Scout = true
						findings = []RoastScoutFinding{{
							Claim: "Round 1 unverified parser assumption", Location: researchSpecRel + ":1",
							Paths: []form.Of[form.RepoPath]{sp}, Category: "feasibility", External: true,
							Evidence: "Unverified in v1.", Kind: "UNVERIFIED-ASSUMPTION",
							Spike: "Question: q1 / Cheapest test: c1 / Kill criteria: k1",
						}}
					} else if isDelta && !r2Scout {
						r2Scout = true
						findings = []RoastScoutFinding{{
							Claim: "Round 2 unverified env var assumption", Location: researchSpecRel + ":2",
							Paths: []form.Of[form.RepoPath]{sp}, Category: "feasibility", External: true,
							Evidence: "Unverified in v2.", Kind: "UNVERIFIED-ASSUMPTION",
							Spike: "Question: q2 / Cheapest test: c2 / Kill criteria: k2",
						}}
					}
					out, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
					return out, true
				}

				var r1SawSpikeBudget, r2SawSpikeBudget, r2RecordedDocsVerify bool
				r.handlers["RoastSeatJudge"] = func(in wf.Instruction) (json.RawMessage, bool) {
					writeVoteDocs(in)
					isRound1 := r.visits["RoastExplore"] == 1
					hasBudget := strings.Contains(in.Prompt, "counter-spike budget")
					if isRound1 {
						ans := RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityShouldFix, Evidence: "round 1 gap"}
						if hasBudget && !r1SawSpikeBudget {
							r1SawSpikeBudget = true
							ans.Research = &ResearchFinding{
								ID: "R1", Kind: ResearchSpike, Status: ResearchVerified,
								Conclusion:         "round 1 counter-spike conclusion",
								DesignImplications: []string{"keep round 1 spike contract"},
								SpikeCommand:       "go run ./r1probe",
								Citations:          []ResearchCitation{{Source: "go run ./r1probe", Quote: "ok"}},
							}
						}
						out, _ := json.Marshal(ans)
						return out, true
					}
					if hasBudget {
						r2SawSpikeBudget = true
					}
					ans := RoastSeatAnswer{Verdict: "REJECT", Severity: SeverityFYI, Evidence: "round 2 docs verified"}
					if !r2RecordedDocsVerify {
						r2RecordedDocsVerify = true
						ans.Research = &ResearchFinding{
							ID: "R1", Kind: ResearchDocsVerify, Status: ResearchVerified,
							Conclusion:         "round 2 docs-verify conclusion",
							DesignImplications: []string{"use stdlib BoolVar"},
							Citations:          []ResearchCitation{{Source: "stdlib flag docs", Quote: "BoolVar supported"}},
						}
					}
					out, _ := json.Marshal(ans)
					return out, true
				}

				requireSuccess(t, r.drive())

				if !r1SawSpikeBudget {
					t.Fatal("expected Round 1 judge seat to receive counter-spike budget")
				}
				if r2SawSpikeBudget {
					t.Error("Round 2 judge seat received counter-spike budget despite Round 1 exhausting spike-cap")
				}

				d := r.readDossier()
				if len(d.Items) != wantTotalItems {
					t.Fatalf("final records dossier items = %d (%+v), want %d accumulated items", len(d.Items), d.Items, wantTotalItems)
				}
				for i, item := range d.Items {
					wantID := fmt.Sprintf("R%d", i+1)
					if item.ID != wantID {
						t.Errorf("dossier item[%d].ID = %q, want %q", i, item.ID, wantID)
					}
				}
				lastConclusion := d.Items[len(d.Items)-1].Conclusion
				if lastConclusion != "round 2 docs-verify conclusion" {
					t.Errorf("last dossier item conclusion = %q, want Round 2 docs-verify conclusion (checking {count} effect key update)", lastConclusion)
				}
				committedMD, err := os.ReadFile(filepath.Join(r.worktree(), researchDossierRel("research-demo")))
				if err != nil {
					t.Fatalf("read committed worktree dossier: %v", err)
				}
				if !strings.Contains(string(committedMD), "round 1 counter-spike conclusion") ||
					!strings.Contains(string(committedMD), "round 2 docs-verify conclusion") {
					t.Errorf("committed worktree dossier missing accumulated R1+R2 findings:\n%s", string(committedMD))
				}
			})
		}
	})

	t.Run("design_step_back_requirement_conflict_terminates_partial_in_superdesign_and_superauto", func(t *testing.T) {
		t.Parallel()
		conflict := &RequirementConflict{
			Requirements: []ConflictGuarantee{
				{Ref: "R1", Guarantee: "Zero network access during offline build."},
				{Ref: "R2", Guarantee: "Fetch live remote schema on every build without cache."},
			},
			Condition:             "Offline build invocation",
			SupportedCondition:    "Cached schema offline build",
			ExceptionalLimitation: "Cannot fetch uncached live remote schema with network disabled",
			DirectCheck:           "Both requirements govern the same build step simultaneously",
		}

		// 1. SuperDesign -> Done (wf.Partial)
		r := newResearchRun(t, "off", map[string]string{DesignRoastParam: string(DepthStandard)})
		r.handlers["Design"] = func(in wf.Instruction) (json.RawMessage, bool) {
			_ = commitInWorktree(t, r.worktree(), researchSpecRel, "# Conflict Spec\n", "v1")
			t1 := trimTaskSpec(t, "T1", "Build", "Offline build", "cmd/build.go")
			return trimPlanJSON(t, researchSpecRel, "v1", []TaskSpec{t1}), true
		}
		var sdScout bool
		r.handlers["RoastScoutRun"] = func(in wf.Instruction) (json.RawMessage, bool) {
			findings := []RoastScoutFinding{}
			if !sdScout {
				sdScout = true
				sp := form.MustParse[form.RepoPath](researchSpecRel)
				findings = []RoastScoutFinding{{
					Claim: "Offline vs live fetch contradiction", Location: researchSpecRel + ":1",
					Paths: []form.Of[form.RepoPath]{sp}, Category: "requirements", Evidence: "contradictory", Kind: "ISSUE",
				}}
			}
			out, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
			return out, true
		}
		r.handlers["RoastSeatJudge"] = func(in wf.Instruction) (json.RawMessage, bool) {
			writeVoteDocs(in)
			out, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking, Evidence: "contradiction"})
			return out, true
		}
		r.handlers["DesignStepBack"] = func(in wf.Instruction) (json.RawMessage, bool) {
			out, _ := json.Marshal(designStepBackAdvice{RequirementConflict: conflict})
			return out, true
		}
		endSD := r.drive()
		if endSD.Outcome != wf.Partial {
			t.Fatalf("SuperDesign outcome = %v, want wf.Partial", endSD.Outcome)
		}
		if r.visits["DesignRefine"] != 0 {
			t.Errorf("SuperDesign should not enter DesignRefine after DesignStepBack conflict, visits=%d", r.visits["DesignRefine"])
		}

		// 2. SuperAuto -> Assess (wf.Partial with Source == "DesignStepBack")
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newDepthTestEngine(t, def, repo)
		slug := "dsb-conflict"
		runID, err := x.Run(def, map[string]string{
			"goal":               "Offline build with mandatory uncached live fetch",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthStandard),
			DesignResearchParam:  string(ResearchModeOff),
			ProductCritiqueParam: string(DepthOff),
			CodeRoastParam:       string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			"suite-command":      "true",
		}, Options{Autonomous: true, SkipProductCritique: true, SkipCodeRoast: true, SkipSpecOracle: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run superauto: %v", err)
		}
		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		specRel := "docs/superpowers/specs/" + slug + "/design.md"
		var saScout, ended bool
		var endOutcome wf.Outcome
		for range 120 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if ins[0].Kind == wf.InstructionEnded {
				ended = true
				endOutcome = ins[0].Outcome
				break
			}
			for _, in := range ins {
				switch in.Kind {
				case wf.InstructionHumanGate:
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					key := stateKey(in.State)
					switch {
					case in.State == "Design":
						_ = commitInWorktree(t, intWT, specRel, "# Spec\n", "v1")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "v1",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"a.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case key == "RoastExplore":
						raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{specRel}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case key == "RoastScoutRun":
						findings := []RoastScoutFinding{}
						if !saScout {
							saScout = true
							sp := form.MustParse[form.RepoPath](specRel)
							findings = []RoastScoutFinding{{
								Claim: "contradiction", Location: specRel + ":1",
								Paths: []form.Of[form.RepoPath]{sp}, Category: "requirements", Evidence: "contradiction", Kind: "ISSUE",
							}}
						}
						raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case key == "RoastDedupe":
						raw, _ := json.Marshal(RoastDedupeGroups{Groups: []RoastDedupeGroup{{IDs: []int{1}, SuggestedSeverity: SeverityBlocking, Rank: 1}}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case key == "RoastSeatJudge":
						writeVoteDocs(in)
						raw, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking, Evidence: "confirmed"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignStepBack":
						raw, _ := json.Marshal(designStepBackAdvice{RequirementConflict: conflict})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit DesignStepBack conflict: %v", err)
						}
					default:
						t.Fatalf("unexpected state after DesignStepBack conflict: %s", in.State)
					}
				}
			}
		}
		if !ended || endOutcome != wf.Partial {
			t.Fatalf("SuperAuto ended=%v outcome=%v, want true / Partial", ended, endOutcome)
		}
		facts, assess, _ := readWave1Assessment(t, stateDir, runID)
		if assess.Ready || len(facts.RequirementConflicts) != 1 || facts.RequirementConflicts[0].Source != "DesignStepBack" {
			t.Fatalf("expected RequirementConflicts[0].Source == DesignStepBack, got facts.RequirementConflicts=%+v assess=%+v", facts.RequirementConflicts, assess)
		}
	})

	t.Run("deep_interactive_design_gate_revise_after_two_roast_refines", func(t *testing.T) {
		t.Parallel()
		repo := preflightReadyRepo(t, "main")
		def := SuperDesign()
		x, stateDir := newDepthTestEngine(t, def, repo)
		slug := "deep-interactive"
		runID, err := x.Run(def, map[string]string{
			"slug":              slug,
			"base":              "main",
			"repo":              ".",
			"goal":              "Add --quiet flag.",
			DesignModeParam:     string(DesignModeInteractive),
			DesignRoastParam:    string(DepthDeep),
			DesignResearchParam: string(ResearchModeOff),
		}, Options{Autonomous: false, Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		specRel := "docs/superpowers/specs/" + slug + "/design.md"
		recDir := filepath.Join(stateDir, "runs", string(runID), "records")
		t1 := trimTaskSpec(t, "T1", "Add quiet flag", "Implement --quiet", "cmd/flag.go")

		var (
			roastExploreVisits int
			stepBackVisits     int
			refineVisits       int
			gateVisits         int
			refine3Inputs      map[string]string
			r1Scout, r2Scout   bool
			ended              bool
			endOutcome         wf.Outcome
		)

		for range 200 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if ins[0].Kind == wf.InstructionEnded {
				ended = true
				endOutcome = ins[0].Outcome
				break
			}
			for _, in := range ins {
				if in.Kind == wf.InstructionRecovery {
					if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
						t.Fatalf("recover %s: %v", in.State, err)
					}
					continue
				}
				if in.Kind == wf.InstructionHumanGate && in.State == "DesignGate" {
					gateVisits++
					if gateVisits == 1 {
						if err := os.MkdirAll(recDir, 0o755); err != nil {
							t.Fatal(err)
						}
						if err := os.WriteFile(filepath.Join(recDir, "design-feedback-1.md"), []byte("Rename --quiet to --silent"), 0o644); err != nil {
							t.Fatal(err)
						}
						if err := x.Answer(runID, in.State, string(DesignGateRevise)); err != nil {
							t.Fatalf("answer revise: %v", err)
						}
					} else {
						if err := x.Answer(runID, in.State, string(DesignGateApprove)); err != nil {
							t.Fatalf("answer approve: %v", err)
						}
					}
					continue
				}
				if in.Kind != wf.InstructionAgent {
					t.Fatalf("unexpected instruction %v in %s", in.Kind, in.State)
				}
				key := stateKey(in.State)
				switch {
				case in.State == "Design":
					_ = commitInWorktree(t, intWT, specRel, "# Interactive Spec v1\n", "v1")
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: trimPlanJSON(t, specRel, "v1", []TaskSpec{t1})})
				case in.State == "DesignTrim":
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
				case key == "RoastExplore":
					roastExploreVisits++
					raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{specRel}})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case key == "RoastScoutRun":
					isDelta := in.Inputs["DELTA_MODE"] == "true"
					findings := []RoastScoutFinding{}
					sp := form.MustParse[form.RepoPath](specRel)
					if !isDelta && !r1Scout {
						r1Scout = true
						findings = []RoastScoutFinding{{Claim: "r1 gap", Location: specRel + ":1", Paths: []form.Of[form.RepoPath]{sp}, Category: "completeness", Evidence: "e1", Kind: "ISSUE"}}
					} else if isDelta && !r2Scout {
						r2Scout = true
						findings = []RoastScoutFinding{{Claim: "r2 gap", Location: specRel + ":1", Paths: []form.Of[form.RepoPath]{sp}, Category: "completeness", Evidence: "e2", Kind: "ISSUE"}}
					}
					raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case key == "RoastDedupe":
					var pool []struct {
						ID int `json:"id"`
					}
					_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
					var groups []RoastDedupeGroup
					for i, p := range pool {
						groups = append(groups, RoastDedupeGroup{IDs: []int{p.ID}, SuggestedSeverity: SeverityShouldFix, Rank: i + 1})
					}
					raw, _ := json.Marshal(RoastDedupeGroups{Groups: groups})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case key == "RoastSeatJudge":
					writeVoteDocs(in)
					raw, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityShouldFix, Evidence: "confirmed"})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case in.State == "DesignStepBack":
					stepBackVisits++
					raw, _ := json.Marshal(designStepBackAdvice{Diagnosis: fmt.Sprintf("diag-%d", stepBackVisits), Guidance: fmt.Sprintf("guid-%d", stepBackVisits)})
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
				case in.State == "DesignRefine":
					refineVisits++
					if refineVisits == 3 {
						refine3Inputs = in.Inputs
					}
					_ = commitInWorktree(t, intWT, specRel, fmt.Sprintf("# Interactive Spec v%d\n", refineVisits+1), fmt.Sprintf("v%d", refineVisits+1))
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: trimPlanJSON(t, specRel, fmt.Sprintf("v%d", refineVisits+1), []TaskSpec{t1})})
				default:
					t.Fatalf("unexpected state %s", in.State)
				}
			}
		}

		if !ended || endOutcome != wf.Success {
			t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
		}
		if roastExploreVisits != 2 || stepBackVisits != 2 || refineVisits != 3 || gateVisits != 2 {
			t.Fatalf("visits explore=%d stepBack=%d refine=%d gate=%d, want 2/2/3/2", roastExploreVisits, stepBackVisits, refineVisits, gateVisits)
		}
		if refine3Inputs["DESIGN_FEEDBACK"] != "Rename --quiet to --silent" {
			t.Errorf("DesignRefine visit 3 DESIGN_FEEDBACK = %q, want human feedback", refine3Inputs["DESIGN_FEEDBACK"])
		}
		if refine3Inputs["STEP_BACK_DIAGNOSIS"] != "" || refine3Inputs["STEP_BACK_GUIDANCE"] != "" {
			t.Errorf("DesignRefine visit 3 leaked stale step-back advice on human revise: %v", refine3Inputs)
		}
		if _, err := os.Stat(filepath.Join(recDir, "design-spec-r2.md")); !os.IsNotExist(err) {
			t.Error("human revise must not write design-spec-r2.md")
		}
	})
}

// ---- Suite 4: Code Roast standard & deep StepBack + 2-Round Cap E2E ----

func TestCodeRoastStandardAndDeepStepBackTwoRoundCapEndToEnd(t *testing.T) {
	t.Parallel()
	isolate(t)

	runCodeRoastCase := func(t *testing.T, depth RoastDepth, failRound2StepBack bool) (visits map[string]int, fixGuidances []string, fixEfforts []string) {
		t.Helper()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, stateDir := newDepthTestEngine(t, def, repo)
		slug := "cr-" + string(depth)
		if failRound2StepBack {
			slug += "-r2fail"
		}

		runID, err := x.Run(def, map[string]string{
			"goal":               "Write FINAL to app.txt",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			DesignResearchParam:  string(ResearchModeOff),
			ProductCritiqueParam: string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			CodeRoastParam:       string(depth),
			"suite-command":      `grep -qx FINAL app.txt`,
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipProductCritique: true, SkipSpecOracle: true, Scouts: ScoutsSame})
		if err != nil {
			t.Fatalf("run: %v", err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		specRel := "docs/superpowers/specs/" + slug + "/design.md"
		visits = map[string]int{}
		var roastCodeExploreCount int
		var scoutFiredForRound map[int]bool = map[int]bool{}
		var ended bool
		var endOutcome wf.Outcome

		for range 300 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if ins[0].Kind == wf.InstructionEnded {
				ended = true
				endOutcome = ins[0].Outcome
				break
			}
			for _, in := range ins {
				switch in.Kind {
				case wf.InstructionRecovery:
					if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
						t.Fatalf("recover %s: %v", in.State, err)
					}
				case wf.InstructionHumanGate:
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					key := stateKey(in.State)
					visits[key]++
					switch {
					case in.State == "Design":
						_ = commitInWorktree(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "write app.txt",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"app.txt"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case in.State == "TestDiffAudit":
						raw, _ := json.Marshal(TestDiffAuditOutput{Clean: true, Summary: "clean", Findings: []TestAuditFinding{}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case key == "RoastExplore":
						if strings.HasPrefix(in.Child, "RoastCode") {
							roastCodeExploreCount++
						}
						raw, _ := json.Marshal(RoastExploreOut{Loaded: true, FilesRead: []string{"app.txt"}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case key == "RoastScoutRun":
						findings := []RoastScoutFinding{}
						if strings.HasPrefix(in.Child, "RoastCode") && !scoutFiredForRound[roastCodeExploreCount] {
							scoutFiredForRound[roastCodeExploreCount] = true
							ap := form.MustParse[form.RepoPath]("app.txt")
							findings = []RoastScoutFinding{{
								Claim:    fmt.Sprintf("Round %d defect in app.txt", roastCodeExploreCount),
								Location: "app.txt:1",
								Paths:    []form.Of[form.RepoPath]{ap},
								Category: "correctness",
								Evidence: "not FINAL yet",
								Kind:     "ISSUE",
							}}
						}
						raw, _ := json.Marshal(RoastScoutAnswer{Findings: findings})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case key == "RoastDedupe":
						var pool []struct {
							ID int `json:"id"`
						}
						_ = json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool)
						groups := []RoastDedupeGroup{}
						for i, p := range pool {
							groups = append(groups, RoastDedupeGroup{IDs: []int{p.ID}, SuggestedSeverity: SeverityBlocking, Rank: i + 1})
						}
						raw, _ := json.Marshal(RoastDedupeGroups{Groups: groups})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case key == "RoastSeatJudge":
						writeAllocatedVoteMD(t, in)
						raw, _ := json.Marshal(RoastSeatAnswer{Verdict: "CONFIRM", Severity: SeverityBlocking, Evidence: "confirmed defect"})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit RoastSeatJudge: %v", err)
						}
					case in.State == "StepBack":
						if visits["StepBack"] == 1 {
							raw, _ := json.Marshal(stepBackAdvice{
								Diagnosis:  "R1_CODE_DIAG",
								Guidance:   "ROUND1_SECRET_GUIDANCE",
								FixEfforts: []FixEffortHint{{TaskID: "fix-r1-1", Effort: "low"}},
							})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit StepBack r1: %v", err)
							}
						} else if failRound2StepBack {
							if _, err := x.FailedAs(runID, in.Name, "stepback r2 timeout", wf.FailBlocked); err != nil {
								t.Fatalf("FailedAs StepBack r2: %v", err)
							}
						} else {
							raw, _ := json.Marshal(stepBackAdvice{
								Diagnosis:  "R2_CODE_DIAG",
								Guidance:   "ROUND2_FRESH_GUIDANCE",
								FixEfforts: []FixEffortHint{{TaskID: "fix-r2-1", Effort: "low"}},
							})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
								t.Fatalf("submit StepBack r2: %v", err)
							}
						}
					case key == "TaskWorker":
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						taskID := strings.TrimSpace(in.Inputs["TASK_ID"])
						val := "INIT\n"
						if strings.HasPrefix(taskID, "fix-") {
							fixGuidances = append(fixGuidances, in.Inputs["STEP_BACK_GUIDANCE"])
							fixEfforts = append(fixEfforts, in.Dispatch.Effort)
							if depth == DepthStandard || len(fixGuidances) == 2 {
								val = "FINAL\n"
							} else {
								val = "MID_R1\n"
							}
						}
						head := commitInWorktree(t, tw, "app.txt", val, "write "+taskID)
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "updated app.txt"})
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: raw}); err != nil {
							t.Fatalf("submit TaskWorker: %v", err)
						}
					default:
						t.Fatalf("unexpected state %s", in.State)
					}
				}
			}
		}

		if !ended || endOutcome != wf.Success {
			t.Fatalf("ended=%v outcome=%v, want true / Success", ended, endOutcome)
		}
		_, assess, _ := readWave1Assessment(t, stateDir, runID)
		if !assess.Ready {
			t.Fatalf("expected Ready=true, got %+v", assess)
		}
		return visits, fixGuidances, fixEfforts
	}

	t.Run("standard_runs_step_back_on_round1_before_fix_tasks_and_final_fix_roast", func(t *testing.T) {
		t.Parallel()
		visits, summaries, efforts := runCodeRoastCase(t, DepthStandard, false)
		if visits["StepBack"] != 1 || len(summaries) != 1 {
			t.Fatalf("visits=%v fixRounds=%d, want StepBack=1 and 1 fix round", visits, len(summaries))
		}
		// RoastCode R1 (1); FinalFixRoast is RegressionOnly (SkipExplore=true).
		if visits["RoastExplore"] != 1 {
			t.Errorf("RoastExplore visits = %d, want 1 (1 RoastCode round)", visits["RoastExplore"])
		}
		if !strings.Contains(summaries[0], "ROUND1_SECRET_GUIDANCE") || efforts[0] != "low" {
			t.Errorf("Round 1 FixTasks missing StepBack guidance or effort: effort=%q summary=\n%s", efforts[0], summaries[0])
		}
	})

	t.Run("deep_runs_step_back_both_rounds_and_caps_at_two_rounds", func(t *testing.T) {
		t.Parallel()
		visits, summaries, efforts := runCodeRoastCase(t, DepthDeep, false)
		if visits["StepBack"] != 2 || len(summaries) != 2 {
			t.Fatalf("visits=%v fixRounds=%d, want StepBack=2 and 2 fix rounds (capped at 2)", visits, len(summaries))
		}
		// RoastCode R1 (1) + RoastCode R2 (1) = 2 RoastExplore visits (capped at 2 rounds, NOT 3!).
		if visits["RoastExplore"] != 2 {
			t.Errorf("RoastExplore visits = %d, want 2 (2 RoastCode rounds; FinalFixRoast is RegressionOnly)", visits["RoastExplore"])
		}
		if !strings.Contains(summaries[0], "ROUND1_SECRET_GUIDANCE") || efforts[0] != "low" {
			t.Errorf("Round 1 FixTasks missing R1 StepBack guidance/effort: effort=%q", efforts[0])
		}
		if !strings.Contains(summaries[1], "ROUND2_FRESH_GUIDANCE") || strings.Contains(summaries[1], "ROUND1_SECRET_GUIDANCE") || efforts[1] != "low" {
			t.Errorf("Round 2 FixTasks expected R2 fresh guidance + low effort, got effort=%q summary=\n%s", efforts[1], summaries[1])
		}
	})

	t.Run("deep_round2_step_back_failure_does_not_leak_stale_round1_guidance_or_efforts", func(t *testing.T) {
		t.Parallel()
		visits, summaries, efforts := runCodeRoastCase(t, DepthDeep, true)
		if visits["StepBack"] != 2 || len(summaries) != 2 {
			t.Fatalf("visits=%v fixRounds=%d, want StepBack=2 and 2 fix rounds", visits, len(summaries))
		}
		if strings.Contains(summaries[1], "ROUND1_SECRET_GUIDANCE") {
			t.Errorf("Round 2 FixTasks leaked stale Round 1 StepBack guidance after Round 2 failure:\n%s", summaries[1])
		}
		if efforts[1] == "low" {
			t.Errorf("Round 2 FixTasks leaked stale Round 1 FixEfforts (low) after Round 2 failure")
		}
	})
}

// ---- Suite 5: Design Delta Prebundler Unit Test & Zero-Braces Invariant ----

func TestDesignDeltaPrebundlerPythonAndZeroBraces(t *testing.T) {
	t.Parallel()

	if strings.ContainsAny(roastPrebundlePy, "{}") {
		t.Fatalf("roastPrebundlePy contains '{' or '}' which wf template scanning treats as placeholders")
	}

	runPrebundler := func(t *testing.T, workdir, recordsDir string, req roastPrebundleReq) roastPrebundleRaw {
		t.Helper()
		reqBytes, err := json.Marshal(req)
		if err != nil {
			t.Fatal(err)
		}
		cmd := exec.Command("python3", "-c", roastPrebundlePy, "roast-prebundle", recordsDir)
		cmd.Dir = workdir
		cmd.Stdin = bytes.NewReader(reqBytes)
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("python3 roastPrebundlePy failed: %v\n%s", err, string(out))
		}
		var parsed roastPrebundleRaw
		if err := json.Unmarshal(out, &parsed); err != nil {
			t.Fatalf("unmarshal prebundler stdout: %v\n%s", err, string(out))
		}
		return parsed
	}

	var middle strings.Builder
	for i := 1; i <= 20; i++ {
		fmt.Fprintf(&middle, "Unchanged middle line %d.\n", i)
	}
	prevSpec := "# Top Heading\n\nIntro line.\nUNTOUCHED_EARLY_SENTINEL\n" + middle.String() + "\n## Target Section\n```python\n# comment inside fenced block, NOT a markdown heading\nx = 1\n```\nOld behavior v1.\n"
	currSpec := "# Top Heading\n\nIntro line.\nUNTOUCHED_EARLY_SENTINEL\n" + middle.String() + "\n## Target Section\n```python\n# comment inside fenced block, NOT a markdown heading\nx = 1\n```\nNew behavior v2.\n\n### Subheading Added\nDetails.\n"

	// Case A: Changed spec produces unified diff + 1-based headings (excluding fenced comments) + deltaActive=true.
	t.Run("changed_spec", func(t *testing.T) {
		t.Parallel()
		workdir := t.TempDir()
		recordsDir := t.TempDir()
		specRel := "docs/spec.md"
		if err := os.MkdirAll(filepath.Join(workdir, "docs"), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(workdir, specRel), []byte(currSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(recordsDir, "design-spec-r1.md"), []byte(prevSpec), 0o644); err != nil {
			t.Fatal(err)
		}
		dossierRel := "docs/research-dossier.md"
		if err := os.WriteFile(filepath.Join(workdir, dossierRel), []byte("# Dossier\n- [R1] fact\n"), 0o644); err != nil {
			t.Fatal(err)
		}

		res := runPrebundler(t, workdir, recordsDir, roastPrebundleReq{
			Mode:                ModeDesign,
			Workdir:             workdir,
			SpecPath:            filepath.Join(workdir, specRel),
			ResearchDossierPath: filepath.Join(workdir, dossierRel),
			DeltaMode:           true,
			PrevSpecRecord:      "design-spec-r1.md",
		})
		if !res.DeltaActive {
			t.Fatalf("expected DeltaActive=true, got %+v", res)
		}
		for _, want := range []string{
			"=== spec diff (previous -> current: docs/spec.md) ===",
			"--- round-prev:docs/spec.md",
			"+++ round-curr:docs/spec.md",
			"-Old behavior v1.",
			"+New behavior v2.",
			"=== current spec headings (1-based lines: docs/spec.md) ===",
			"     1\t# Top Heading",
			"## Target Section",
			"### Subheading Added",
			"research-dossier.md ===",
		} {
			if !strings.Contains(res.Bundle, want) {
				t.Errorf("delta bundle missing %q:\n%s", want, res.Bundle)
			}
		}
		if strings.Contains(res.Bundle, "UNTOUCHED_EARLY_SENTINEL") {
			t.Errorf("delta bundle leaked unchanged body outside diff context:\n%s", res.Bundle)
		}
		// Fenced '# comment' must NOT appear in the headings section.
		_, headingsPart, _ := strings.Cut(res.Bundle, "=== current spec headings")
		headingsOnly, _, _ := strings.Cut(headingsPart, "\n=== ")
		if strings.Contains(headingsOnly, "comment inside fenced block") {
			t.Errorf("headings outline included '#' comment from inside fenced code block:\n%s", headingsOnly)
		}
	})

	// Case B: Identical spec emits explicit byte-identical notice + deltaActive=true.
	t.Run("unchanged_spec", func(t *testing.T) {
		t.Parallel()
		workdir := t.TempDir()
		recordsDir := t.TempDir()
		specRel := "docs/spec.md"
		_ = os.MkdirAll(filepath.Join(workdir, "docs"), 0o755)
		_ = os.WriteFile(filepath.Join(workdir, specRel), []byte(prevSpec), 0o644)
		_ = os.WriteFile(filepath.Join(recordsDir, "design-spec-r1.md"), []byte(prevSpec), 0o644)

		res := runPrebundler(t, workdir, recordsDir, roastPrebundleReq{
			Mode:           ModeDesign,
			Workdir:        workdir,
			SpecPath:       filepath.Join(workdir, specRel),
			DeltaMode:      true,
			PrevSpecRecord: "design-spec-r1.md",
		})
		if !res.DeltaActive {
			t.Fatalf("expected DeltaActive=true on identical spec, got %+v", res)
		}
		if !strings.Contains(res.Bundle, "(spec file is byte-identical to previous round; no spec amendments detected)") {
			t.Errorf("expected byte-identical notice, got:\n%s", res.Bundle)
		}
	})

	// Case C: Missing snapshot falls back cleanly to full spec with deltaActive=false.
	t.Run("missing_snapshot_and_path_traversal_fallback", func(t *testing.T) {
		t.Parallel()
		workdir := t.TempDir()
		recordsDir := t.TempDir()
		specRel := "docs/spec.md"
		_ = os.MkdirAll(filepath.Join(workdir, "docs"), 0o755)
		_ = os.WriteFile(filepath.Join(workdir, specRel), []byte(currSpec), 0o644)

		for _, recName := range []string{"design-spec-r1.md", "../outside.md"} {
			res := runPrebundler(t, workdir, recordsDir, roastPrebundleReq{
				Mode:           ModeDesign,
				Workdir:        workdir,
				SpecPath:       filepath.Join(workdir, specRel),
				DeltaMode:      true,
				PrevSpecRecord: recName,
			})
			if res.DeltaActive {
				t.Errorf("prevSpecRecord=%q: expected DeltaActive=false on fallback, got true", recName)
			}
			if !strings.Contains(res.Bundle, "docs/spec.md ===") || !strings.Contains(res.Bundle, "UNTOUCHED_EARLY_SENTINEL") {
				t.Errorf("prevSpecRecord=%q: expected full spec fallback bundle, got:\n%s", recName, res.Bundle)
			}
		}
	})
}

// ---- Suite 6: Critique vs Polish Label Split & Ordered @label Model Routing ----

func TestCritiqueVsPolishLabelSplitAndModelRouting(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, entry := range []*wf.Def{Definition(), SuperCode()} {
		models := wf.InspectModels(entry)
		byLabel := map[string][]string{}
		for _, row := range models.Labels {
			byLabel[row.Label] = row.States
		}
		if !slices.Equal(byLabel["critique"], []string{"ProductCritique", "ProductCritiqueVerify"}) {
			t.Errorf("%s @critique = %v, want [ProductCritique ProductCritiqueVerify]", entry.Name(), byLabel["critique"])
		}
		if !slices.Equal(byLabel["polish"], []string{"ProductPolish"}) {
			t.Errorf("%s @polish = %v, want [ProductPolish]", entry.Name(), byLabel["polish"])
		}
		if !slices.Contains(byLabel["code"], "ProductPolish") {
			t.Errorf("%s @code = %v, expected to include ProductPolish", entry.Name(), byLabel["code"])
		}
		for _, excluded := range []string{"ProductCritique", "ProductCritiqueVerify"} {
			if slices.Contains(byLabel["code"], excluded) {
				t.Errorf("%s @code = %v, must NOT include %s", entry.Name(), byLabel["code"], excluded)
			}
		}
		if !slices.Contains(byLabel["roast-design"], "DesignStepBack") {
			t.Errorf("%s @roast-design = %v, expected to include DesignStepBack", entry.Name(), byLabel["roast-design"])
		}
	}

	driveCritiquePolishModels := func(t *testing.T, modelSpec string) map[string]string {
		t.Helper()
		repo := preflightReadyRepo(t, "main")
		def := Definition()
		x, _ := newDepthTestEngine(t, def, repo, modelSpec)
		slug := "lbl-route"

		runID, err := x.Run(def, map[string]string{
			"goal":               "Ship app.sh",
			"slug":               slug,
			"base":               "main",
			"repo":               ".",
			DesignRoastParam:     string(DepthOff),
			DesignResearchParam:  string(ResearchModeOff),
			ProductCritiqueParam: string(DepthStandard),
			CodeRoastParam:       string(DepthOff),
			SpecOracleParam:      string(DepthOff),
			"suite-command":      "true",
		}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true, SkipSpecOracle: true})
		if err != nil {
			t.Fatalf("run(%q): %v", modelSpec, err)
		}

		intWT := filepath.Join(repo, ".worktrees/super-auto", slug)
		specRel := "docs/superpowers/specs/" + slug + "/design.md"
		gotModels := map[string]string{}

		for range 160 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) == 0 {
				continue
			}
			if ins[0].Kind == wf.InstructionEnded {
				break
			}
			for _, in := range ins {
				switch in.Kind {
				case wf.InstructionHumanGate:
					_ = x.Answer(runID, in.State, "coordinator")
				case wf.InstructionAgent:
					key := stateKey(in.State)
					gotModels[key] = in.Dispatch.Model
					switch {
					case in.State == "Design":
						_ = commitInWorktree(t, intWT, specRel, "# Spec\n", "add spec")
						raw, _ := json.Marshal(map[string]any{
							"specPath": specRel,
							"summary":  "ship app.sh",
							"tasks":    []map[string]any{{"id": "T1", "title": "t1", "goal": "g1", "paths": []string{"app.sh"}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "DesignTrim":
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)})
					case key == "TaskWorker":
						tw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitInWorktree(t, tw, "app.sh", "#!/bin/sh\necho v1\n", "v1")
						raw, _ := json.Marshal(TaskWorkerOutput{Head: head, TestsPassed: true, Summary: "v1"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "ProductCritique":
						ap := form.MustParse[form.RepoPath]("app.sh")
						raw, _ := json.Marshal(ProductCritiqueOutput{
							Verdict: "revise",
							Summary: "needs v2",
							Defects: []ProductDefect{{Severity: SeverityBlocking, Area: "cli", Observed: "v1", Expected: "v2", FixGuidance: "echo v2", Paths: []form.Of[form.RepoPath]{ap}}},
						})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "ProductPolish":
						pw := filepath.Join(repo, strings.TrimSpace(in.Inputs["WORKTREE"]))
						head := commitInWorktree(t, pw, "app.sh", "#!/bin/sh\necho v2\n", "v2")
						raw, _ := json.Marshal(ProductPolishOutput{Head: head, TestsPassed: true, Summary: "v2"})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					case in.State == "ProductCritiqueVerify":
						raw, _ := json.Marshal(ProductCritiqueOutput{Verdict: "pass", Summary: "v2 verified", Defects: []ProductDefect{}})
						_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: raw})
					default:
						t.Fatalf("unexpected state %s", in.State)
					}
				}
			}
		}
		return gotModels
	}

	// Default @code routes ProductPolish with code workers, while @critique stays isolated on Astra.
	defaultModels := driveCritiquePolishModels(t, "@design=neon-design,@critique=astra-critique,@code=carbon-code")
	for state, want := range map[string]string{
		"Design":                "neon-design",
		"TaskWorker":            "carbon-code",
		"ProductCritique":       "astra-critique",
		"ProductPolish":         "carbon-code",
		"ProductCritiqueVerify": "astra-critique",
	} {
		if defaultModels[state] != want {
			t.Errorf("default routing %s model = %q, want %q (all=%v)", state, defaultModels[state], want, defaultModels)
		}
	}

	// Placing @polish BEFORE @code routes ProductPolish independently while TaskWorker stays on @code.
	splitModels := driveCritiquePolishModels(t, "@design=neon-design,@critique=astra-critique,@polish=astra-polish,@code=carbon-code")
	for state, want := range map[string]string{
		"Design":                "neon-design",
		"TaskWorker":            "carbon-code",
		"ProductCritique":       "astra-critique",
		"ProductPolish":         "astra-polish",
		"ProductCritiqueVerify": "astra-critique",
	} {
		if splitModels[state] != want {
			t.Errorf("split @polish-before-@code routing %s model = %q, want %q (all=%v)", state, splitModels[state], want, splitModels)
		}
	}
}
