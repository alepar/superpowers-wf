package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestDesignPlanChainDepthAndReservedLandSuffix(t *testing.T) {
	t.Parallel()
	spec := form.MustParse[form.RepoPath]("docs/superpowers/specs/demo/demo-design.md")
	srcPath := form.MustParse[form.RepoPath]("pkg/a.go")

	for _, badID := range []string{"foo-land", "T1-LAND"} {
		err := checkDesignPlan(DesignPlan{
			SpecPath: &spec,
			Summary:  "valid summary",
			Tasks: []TaskSpec{{
				ID:    badID,
				Title: "t",
				Goal:  "g",
				Paths: []form.Of[form.RepoPath]{srcPath},
			}},
		})
		if err == nil || !strings.Contains(err.Error(), "-land") {
			t.Errorf("checkDesignPlan(%q) = %v, want -land suffix error", badID, err)
		}
	}

	// 10-task and 20-task linear chains must pass checkDesignPlan and fit TaskGraph.MaxDepth.
	for _, n := range []int{10, MaxTaskNodes} {
		var tasks []TaskSpec
		for i := 1; i <= n; i++ {
			var after []string
			if i > 1 {
				after = []string{fmt.Sprintf("T%d", i-1)}
			}
			tasks = append(tasks, TaskSpec{
				ID:    fmt.Sprintf("T%d", i),
				Title: fmt.Sprintf("Task %d", i),
				Goal:  fmt.Sprintf("Goal %d", i),
				Paths: []form.Of[form.RepoPath]{srcPath},
				After: after,
			})
		}
		if err := checkDesignPlan(DesignPlan{SpecPath: &spec, Summary: "chain", Tasks: tasks}); err != nil {
			t.Fatalf("checkDesignPlan(%d chain): %v", n, err)
		}
	}

	for _, entry := range []*wf.Def{Definition(), SuperCode()} {
		v := wf.Inspect(entry)
		for _, s := range v.States {
			if s.Name == "TaskGraph" {
				if s.Bounds == nil {
					t.Fatalf("%s TaskGraph missing Bounds", entry.Name())
				}
				if s.Bounds.MaxDepth < 2*MaxTaskDepth {
					t.Errorf("%s TaskGraph MaxDepth = %d, want >= %d", entry.Name(), s.Bounds.MaxDepth, 2*MaxTaskDepth)
				}
				if s.Bounds.MaxNodes < 2*MaxTaskNodes {
					t.Errorf("%s TaskGraph MaxNodes = %d, want >= %d", entry.Name(), s.Bounds.MaxNodes, 2*MaxTaskNodes)
				}
			}
		}
	}
}

func TestJudgeCapBoundAndFixTasksTransitiveOverlap(t *testing.T) {
	t.Parallel()
	if _, err := ParseJudgeCap("101"); err == nil {
		t.Error("ParseJudgeCap(101) expected error, got nil")
	}
	if _, err := ParseJudgeCap("0"); err == nil {
		t.Error("ParseJudgeCap(0) expected error, got nil")
	}
	if n, err := ParseJudgeCap("100"); err != nil || n != MaxJudgeCap {
		t.Errorf("ParseJudgeCap(100) = (%d, %v), want (%d, nil)", n, err, MaxJudgeCap)
	}
	if DefaultJudgeCap != 100 || MaxJudgeCap != 100 {
		t.Errorf("DefaultJudgeCap=%d MaxJudgeCap=%d, want 100/100", DefaultJudgeCap, MaxJudgeCap)
	}

	v := wf.Inspect(Definition())
	for _, s := range v.States {
		if s.Name == "FixTasks" {
			if s.Bounds == nil || s.Bounds.MaxNodes < 2*MaxJudgeCap || s.Bounds.MaxExpandRounds < MaxJudgeCap+2 {
				t.Errorf("FixTasks bounds = %+v, want MaxNodes >= %d MaxExpandRounds >= %d", s.Bounds, 2*MaxJudgeCap, MaxJudgeCap+2)
			}
		}
	}
	rv := wf.Inspect(Roast().Def())
	for _, s := range rv.States {
		if s.Name == "RoastPanels" {
			if s.Bounds == nil || s.Bounds.MaxNodes < 4*MaxJudgeCap || s.Bounds.MaxExpandRounds < 2*MaxJudgeCap+4 {
				t.Errorf("RoastPanels bounds = %+v, want MaxNodes >= %d MaxExpandRounds >= %d", s.Bounds, 4*MaxJudgeCap, 2*MaxJudgeCap+4)
			}
		}
	}

	pA := form.MustParse[form.RepoPath]("a.go")
	pB := form.MustParse[form.RepoPath]("b.go")
	pC := form.MustParse[form.RepoPath]("c.go")
	spec := "docs/superpowers/specs/demo/demo-design.md"

	// File-overlap bundling: [a.go] + [b.go] + [a.go, b.go] form one connected component; [c.go] stays separate.
	bundled := groupFindingsIntoFixTasks([]ReportFinding{
		{Severity: SeverityBlocking, Location: "a.go:1", Paths: []form.Of[form.RepoPath]{pA}, Claim: "f1", Evidence: "e1"},
		{Severity: SeverityBlocking, Location: "b.go:1", Paths: []form.Of[form.RepoPath]{pB}, Claim: "f2", Evidence: "e2"},
		{Severity: SeverityShouldFix, Location: "a.go:2", Paths: []form.Of[form.RepoPath]{pA, pB}, Claim: "f3", Evidence: "e3"},
		{Severity: SeverityShouldFix, Location: "c.go:1", Paths: []form.Of[form.RepoPath]{pC}, Claim: "f4", Evidence: "e4"},
	}, 1, "", "demo", spec, ".worktrees/super-auto/demo", "super-auto/demo", "1111111111111111111111111111111111111111", "true", "")
	if len(bundled.Nodes) != 2 {
		t.Fatalf("file-overlap bundled groups = %d, want 2", len(bundled.Nodes))
	}
	in0 := bundled.Nodes[0].Input.(TaskWorkerInput)
	if !slices.Equal(in0.Paths, []string{"a.go", "b.go"}) {
		t.Errorf("group 0 paths = %v, want [a.go b.go]", in0.Paths)
	}
	for _, wantClaim := range []string{"f1", "f2", "f3"} {
		if !strings.Contains(in0.FindingsSummary, wantClaim) {
			t.Errorf("group 0 summary missing %q:\n%s", wantClaim, in0.FindingsSummary)
		}
	}
	in1 := bundled.Nodes[1].Input.(TaskWorkerInput)
	if !slices.Equal(in1.Paths, []string{"c.go"}) || !strings.Contains(in1.FindingsSummary, "f4") {
		t.Errorf("group 1 = (%v, %q), want ([c.go], f4)", in1.Paths, in1.FindingsSummary)
	}

	// Disjoint 35 and >MaxJudgeCap findings stay bounded cleanly within FixTasks capacity.
	var disjoint []ReportFinding
	for i := 1; i <= MaxJudgeCap+5; i++ {
		p := form.MustParse[form.RepoPath](fmt.Sprintf("pkg/f%03d.go", i))
		disjoint = append(disjoint, ReportFinding{
			Severity: SeverityBlocking,
			Location: fmt.Sprintf("pkg/f%03d.go:1", i),
			Paths:    []form.Of[form.RepoPath]{p},
			Claim:    fmt.Sprintf("disjoint %d", i),
			Evidence: "ev",
		})
	}
	gs35 := groupFindingsIntoFixTasks(disjoint[:35], 1, "", "demo", spec, ".worktrees/super-auto/demo", "super-auto/demo", "1111111111111111111111111111111111111111", "true", "")
	if len(gs35.Nodes) != 35 {
		t.Errorf("35 disjoint findings -> %d groups, want 35", len(gs35.Nodes))
	}
	gsOver := groupFindingsIntoFixTasks(disjoint, 1, "", "demo", spec, ".worktrees/super-auto/demo", "super-auto/demo", "1111111111111111111111111111111111111111", "true", "")
	if len(gsOver.Nodes) != MaxJudgeCap {
		t.Errorf("%d disjoint findings -> %d groups, want capped at MaxJudgeCap=%d", len(disjoint), len(gsOver.Nodes), MaxJudgeCap)
	}
}

func TestDesignRoastHonorsJudgeCapAndRoundCapIsolation(t *testing.T) {
	t.Parallel()
	isolate(t)
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}

	for _, tc := range []struct {
		name  string
		def   *wf.Def
		entry string
	}{
		{name: "superauto", def: Definition(), entry: EntrySuperAuto},
		{name: "superdesign", def: SuperDesign(), entry: EntrySuperDesign},
	} {
		t.Run(tc.name, func(t *testing.T) {
			subRepo := preflightReadyRepo(t, "main")
			stateDir := filepath.Join(t.TempDir(), "state")
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{tc.def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: subRepo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			params := map[string]string{
				"goal":          "Add healthcheck",
				"slug":          "hc",
				"base":          "main",
				"repo":          ".",
				JudgeCapParam:   "4",
				DepthParam:      string(DepthDeep),
				"suite-command": "true",
				"build-command": "",
			}
			if tc.entry == EntrySuperDesign {
				delete(params, "suite-command")
				delete(params, "build-command")
			}
			runID, err := x.Run(tc.def, params, Options{Autonomous: true, SkipCodeRoast: true})
			if err != nil {
				t.Fatalf("start %s: %v", tc.name, err)
			}

			var scoutSent bool
			var judgedCount int
			var designRoastInput RoastInput
			for range 120 {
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
					if in.Kind != wf.InstructionAgent {
						continue
					}
					switch {
					case in.State == "Design":
						wt := filepath.Join(subRepo, ".worktrees/super-auto/hc")
						specRel := "docs/superpowers/specs/hc/design.md"
						_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
						_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
						out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["README.md"]}]}`)
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
							t.Fatalf("submit Design: %v", err)
						}
					case in.State == "DesignTrim":
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
							t.Fatalf("submit DesignTrim: %v", err)
						}
					case strings.HasSuffix(in.State, "Explore"):
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)}); err != nil {
							t.Fatalf("submit explore: %v", err)
						}
					case strings.HasSuffix(in.State, "RoastScoutRun"):
						var out json.RawMessage
						if !scoutSent {
							scoutSent = true
							out = json.RawMessage(`{"findings":[
								{"claim":"design gap 1","location":"design.md:1","category":"correctness","external":false,"evidence":"missing interface"},
								{"claim":"design gap 2","location":"design.md:2","category":"correctness","external":false,"evidence":"missing error handling"}
							]}`)
						} else {
							out = json.RawMessage(`{"findings":[]}`)
						}
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
							t.Fatalf("submit scout: %v", err)
						}
					case strings.HasSuffix(in.State, "RoastDedupe"):
						out := json.RawMessage(`{"groups":[
							{"ids":[1],"suggestedSeverity":"Blocking","rank":1},
							{"ids":[2],"suggestedSeverity":"Blocking","rank":2}
						]}`)
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
							t.Fatalf("submit dedupe: %v", err)
						}
					case strings.HasSuffix(in.State, "RoastSeatJudge"):
						judgedCount++
						writeAllocatedVoteMD(t, in)
						out := json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"confirmed"}`)
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
							t.Fatalf("submit judge: %v", err)
						}
					case strings.HasSuffix(in.State, "RoastReport"):
						out := json.RawMessage(`{"verdict":"clean","qualifiers":[],"confirmed":[],"rejected":[],"nits":[],"escalations":[],"seatAgreement":"2/2"}`)
						if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
							t.Fatalf("submit report: %v", err)
						}
					default:
						// DesignStepBack / DesignRefine: halt early after round 1 to end cleanly for this assertion.
						if in.State == "DesignStepBack" || in.State == "DesignRefine" {
							conflict := RequirementConflict{
								Requirements: []ConflictGuarantee{
									{Ref: "R1", Guarantee: "g1"},
									{Ref: "R2", Guarantee: "g2"},
								},
								Condition:             "shared condition",
								SupportedCondition:    "separate condition",
								ExceptionalLimitation: "cannot guarantee both",
								DirectCheck:           "direct check",
							}
							var out []byte
							if in.State == "DesignStepBack" {
								out, _ = json.Marshal(designStepBackAdvice{RequirementConflict: &conflict})
							} else {
								out, _ = json.Marshal(DesignPlan{RequirementConflict: &conflict})
							}
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit %s conflict: %v", in.State, err)
							}
						}
					}
				}
			}
			recs, err := wf.ReadJournal(stateDir, runID)
			if err != nil {
				t.Fatalf("read journal: %v", err)
			}
			for _, r := range recs {
				if r.Kind == wf.JournalChildSpawned {
					var cs wf.ChildSpawnedData
					if json.Unmarshal(r.Data, &cs) == nil && (cs.State == "DesignRoast" || cs.State == "DesignRoastResearch") {
						_ = json.Unmarshal(cs.Input, &designRoastInput)
					}
				}
			}
			if designRoastInput.Cap != 4 || designRoastInput.RoundCap != 2 {
				for _, r := range recs {
					if r.Kind == wf.JournalChildSpawned || r.Kind == wf.JournalChildSettled || r.Kind == wf.JournalRefused || r.Kind == wf.JournalRunEnded || r.Kind == wf.JournalObserved {
						t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
					}
				}
				t.Errorf("%s DesignRoast input Cap=%d RoundCap=%d, want Cap=4 RoundCap=2", tc.name, designRoastInput.Cap, designRoastInput.RoundCap)
			}
			if judgedCount != 4 {
				t.Errorf("%s DesignRoast judged seats = %d, want 4 (both findings judged with 2 seats each)", tc.name, judgedCount)
			}
		})
	}
}

func writeAllocatedVoteMD(t *testing.T, in wf.Instruction) {
	t.Helper()
	if in.Output != "" {
		vp := filepath.Join(filepath.Dir(in.Output), "vote.md")
		_ = os.MkdirAll(filepath.Dir(vp), 0o755)
		_ = os.WriteFile(vp, []byte("seat evidence\n"), 0o644)
	}
	for _, f := range strings.Fields(in.Prompt) {
		f = strings.Trim(f, "`.,:;()[]\"'")
		if filepath.IsAbs(f) && strings.HasSuffix(f, "/vote.md") {
			_ = os.MkdirAll(filepath.Dir(f), 0o755)
			_ = os.WriteFile(f, []byte("seat evidence\n"), 0o644)
		}
	}
}

func TestFixDecisionVisit3UpdatesReviewedHeadAndSeparateBuildFailure(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, tc := range []struct {
		name      string
		failBuild bool
		wantReady bool
		wantBuild bool
	}{
		{name: "round3_all_green", failBuild: false, wantReady: true, wantBuild: true},
		{name: "round3_build_red_not_suite", failBuild: true, wantReady: false, wantBuild: false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := preflightReadyRepo(t, "main")
			failFlag := filepath.Join(t.TempDir(), "trip-verify-build")
			buildCmd := "true"
			if tc.failBuild {
				buildCmd = "test ! -e " + failFlag
			}
			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			def := Definition()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			runID, err := x.Run(def, map[string]string{
				"goal":          "Add feature",
				"slug":          "demo",
				"base":          "main",
				"repo":          ".",
				DepthParam:      string(DepthDeep),
				"suite-command": "true",
				"build-command": buildCmd,
			}, Options{Autonomous: true, SkipPlanRoast: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			commitSeq := 0
			scoutRounds := map[string]bool{}
			sawRound3 := false
			var latestTip string

			for range 400 {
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
						// Finish Menu has [coordinator pr merge discard]; pick coordinator to finish without local merge.
						if err := x.Answer(runID, in.State, "coordinator"); err != nil {
							t.Fatalf("answer %s: %v", in.State, err)
						}
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							wt := filepath.Join(repo, ".worktrees/super-auto/demo")
							specRel := "docs/superpowers/specs/demo/design.md"
							_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
							_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
							testGitCmd(t, wt, "add", specRel)
							testGitCmd(t, wt, "commit", "-q", "-m", "add spec")
							out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case in.State == "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						case in.State == "SpecOracle":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
								t.Fatalf("submit SpecOracle: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskWorker"):
							wt := filepath.Join(repo, in.Inputs["WORKTREE"])
							commitSeq++
							file := strings.TrimSpace(in.Inputs["TASK_ID"]) + ".txt"
							_ = os.WriteFile(filepath.Join(wt, file), []byte(fmt.Sprintf("v%d\n", commitSeq)), 0o644)
							testGitCmd(t, wt, "add", file)
							testGitCmd(t, wt, "commit", "-q", "-m", fmt.Sprintf("commit %d", commitSeq))
							sha := testGitCmd(t, wt, "rev-parse", "HEAD")
							out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit TaskWorker: %v", err)
							}
						case strings.HasSuffix(in.State, "Explore"):
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
								t.Fatalf("submit explore: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastScoutRun"):
							round := strings.TrimSpace(in.Inputs["ROUND"])
							lane := strings.TrimSpace(in.Inputs["LANE_NAME"])
							if round == "2" {
								sawRound3 = true
								if tc.failBuild {
									_ = os.WriteFile(failFlag, []byte("trip\n"), 0o644)
								}
							}
							var out json.RawMessage
							// Round 1 emits 1 finding; Round 2 is clean so final FixDecision visit updates ReviewedSHA to latestTip.
							if round == "1" && strings.HasPrefix(lane, "correctness") && !scoutRounds[round] {
								scoutRounds[round] = true
								loc := fmt.Sprintf("f%s.txt:1", round)
								out = json.RawMessage(`{"findings":[{"claim":"bug in round ` + round + `","location":"` + loc + `","category":"correctness","external":false,"evidence":"ev","kind":"ISSUE"}]}`)
							} else {
								out = json.RawMessage(`{"findings":[]}`)
							}
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit scout r%s: %v", round, err)
							}
						case in.State == "StepBack":
							out, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "fix cleanly"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit StepBack: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastDedupe"):
							out := json.RawMessage(`{"groups":[{"ids":[1],"suggestedSeverity":"Blocking","rank":1}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit dedupe: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastSeatJudge"):
							writeAllocatedVoteMD(t, in)
							out := json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"real bug"}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit seat: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastReport"):
							var pkts []struct {
								Finding      RoastFinding    `json:"finding"`
								Votes        []RoastSeatVote `json:"votes"`
								DefaultRoute string          `json:"defaultRoute"`
								Severity     string          `json:"severity"`
							}
							_ = json.Unmarshal([]byte(in.Inputs["PACKETS_JSON"]), &pkts)
							var verdicts []RoastPanelVerdict
							for _, p := range pkts {
								verdicts = append(verdicts, RoastPanelVerdict{
									Finding:     p.Finding.ID,
									Confirmed:   p.DefaultRoute == "confirmed",
									NotVerified: p.DefaultRoute == "unverified",
									Severity:    p.Severity,
									Votes:       p.Votes,
								})
							}
							var itemsMap map[string]RoastFinding
							_ = json.Unmarshal([]byte(in.Inputs["ITEMS_JSON"]), &itemsMap)
							fb := buildFallbackReport(verdicts, itemsMap, nil, nil, in.Inputs["SEAT_AGREEMENT"], false)
							out, _ := json.Marshal(fb)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit report: %v", err)
							}
						case in.State == "StepBack":
							out, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "fix cleanly"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit StepBack: %v", err)
							}
						case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
							out := json.RawMessage(`{"verdict":"pass","summary":"Verified end-to-end checks against GOAL; all outputs matched.","defects":[]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit ProductCritique: %v", err)
							}
						}
					}
				}
			}

			if _, err := os.Stat(filepath.Join(repo, ".worktrees/super-auto/demo")); err != nil {
				recs, _ := wf.ReadJournal(stateDir, runID)
				for _, r := range recs {
					if r.Kind == wf.JournalChildSettled || r.Kind == wf.JournalRefused || r.Kind == wf.JournalRunEnded || r.Kind == wf.JournalTransition {
						t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
					}
				}
				t.Fatalf("worktree missing: %v", err)
			}
			latestTip = testGitCmd(t, filepath.Join(repo, ".worktrees/super-auto/demo"), "rev-parse", "HEAD")
			rawAssess, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", AssessmentPath))
			if err != nil {
				t.Fatalf("read assessment.json: %v", err)
			}
			var decoded struct {
				Facts      ReadinessFacts      `json:"facts"`
				Assessment ReadinessAssessment `json:"assessment"`
			}
			if err := json.Unmarshal(rawAssess, &decoded); err != nil {
				t.Fatalf("decode assessment.json: %v", err)
			}
			if !sawRound3 {
				t.Fatalf("expected RoastCode to reach Round 3 (scoutRounds=%v)", scoutRounds)
			}
			if decoded.Facts.ReviewedSHA != latestTip {
				t.Errorf("ReviewedSHA = %s, want Round 3 latest tip %s (Visit 3 FixDecision skipped?)", decoded.Facts.ReviewedSHA, latestTip)
			}
			if !decoded.Facts.ReviewedAncestor {
				t.Errorf("ReviewedAncestor = false after Round 3, want true")
			}
			if !decoded.Facts.SuiteGreen {
				t.Errorf("SuiteGreen = false, want true (VerifySuite exited 0; SuiteError=%q)", decoded.Facts.SuiteError)
			}
			if decoded.Facts.BuildGreen != tc.wantBuild {
				t.Errorf("BuildGreen = %v, want %v (SuiteError=%q)", decoded.Facts.BuildGreen, tc.wantBuild, decoded.Facts.SuiteError)
			}
			if !tc.wantBuild && !strings.Contains(decoded.Facts.SuiteError, "build") {
				t.Errorf("SuiteError = %q, want build failure message when only VerifyBuild failed", decoded.Facts.SuiteError)
			}
			if decoded.Assessment.Ready != tc.wantReady {
				t.Errorf("Assessment.Ready = %v, want %v (reasons=%v)", decoded.Assessment.Ready, tc.wantReady, decoded.Assessment.Reasons)
			}
		})
	}
}

func TestRoastPreFlightFailureYieldsDegradedPartialAndRangeTargetUsesHead(t *testing.T) {
	t.Parallel()
	isolate(t)

	t.Run("preflight_failure_yields_degraded_and_partial", func(t *testing.T) {
		w := wftest.NewWorld()
		wftest.Set(w, git.RevParse(".", "HEAD"), "1111111111111111111111111111111111111111")
		// Cause git.MergeBase in RoastPreFlight to fail so Roast routes pre -> RoastDegraded.
		sim := wftest.New(SuperRoast(),
			wftest.WithAssets(skillsRootDir(t)),
			wftest.WithParams(map[string]string{
				"mode":   "pr",
				"target": "HEAD",
				"slug":   "deg",
				"base":   "main",
				"repo":   ".",
			}),
			wftest.WithWorld(w))
		// SuperRoast has no gates/agents after preflight fails (goes pre -> RoastDegraded -> Done Partial),
		// so drive directly with wf.NewEngine using the same mock world to capture RunEnded + ChildSettled.
		_ = sim
		reg := wf.NewAdapters()
		if err := reg.Register(w); err != nil {
			t.Fatal(err)
		}
		stateDir := filepath.Join(t.TempDir(), "state")
		def := SuperRoast()
		x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
			Defs:      []*wf.Def{def},
			Assets:    skillsRootDir(t),
			Harness:   "claude",
			Workspace: t.TempDir(),
			RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
		})
		runID, err := x.Run(def, map[string]string{
			"mode":   "pr",
			"target": "HEAD",
			"slug":   "deg",
			"base":   "main",
			"repo":   ".",
		}, Options{})
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		var endOutcome wf.Outcome
		for range 16 {
			ins, err := x.Next(runID, "")
			if err != nil {
				t.Fatalf("next: %v", err)
			}
			if len(ins) > 0 && ins[0].Kind == wf.InstructionEnded {
				endOutcome = ins[0].Outcome
				break
			}
		}
		if endOutcome != wf.Partial {
			t.Errorf("SuperRoast outcome = %s on RoastPreFlight failure, want Partial", endOutcome)
		}
		recs, err := wf.ReadJournal(stateDir, runID)
		if err != nil {
			t.Fatalf("read journal: %v", err)
		}
		var rr RoastResult
		for _, r := range recs {
			var cs wf.ChildSettledData
			if r.Kind == wf.JournalChildSettled && json.Unmarshal(r.Data, &cs) == nil && cs.State == "RoastRun" {
				_ = json.Unmarshal(cs.Result, &rr)
			}
		}
		if rr.Verdict != Degraded || rr.DegradedReason == "" {
			t.Errorf("RoastResult = {Verdict:%q DegradedReason:%q}, want Degraded + non-empty reason", rr.Verdict, rr.DegradedReason)
		}
	})

	t.Run("superroast_range_target_captures_range_head_not_workspace_head", func(t *testing.T) {
		repo := preflightReadyRepo(t, "main")
		mainSHA := testGitCmd(t, repo, "rev-parse", "HEAD")
		testGitCmd(t, repo, "checkout", "-q", "-b", "feat")
		if err := os.WriteFile(filepath.Join(repo, "feat.txt"), []byte("feat\n"), 0o644); err != nil {
			t.Fatal(err)
		}
		testGitCmd(t, repo, "add", "feat.txt")
		testGitCmd(t, repo, "commit", "-q", "-m", "feat commit")
		featSHA := testGitCmd(t, repo, "rev-parse", "HEAD")
		// Switch workspace HEAD back to main so workspace HEAD != feat.
		testGitCmd(t, repo, "checkout", "-q", "main")

		reg := wf.NewAdapters()
		for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
			if err := reg.Register(rt); err != nil {
				t.Fatal(err)
			}
		}
		stateDir := filepath.Join(t.TempDir(), "state")
		def := SuperRoast()
		x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
			Defs:      []*wf.Def{def},
			Assets:    skillsRootDir(t),
			Harness:   "claude",
			Workspace: repo,
			RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
		})
		runID, err := x.Run(def, map[string]string{
			"mode":   "pr",
			"target": "main..feat",
			"slug":   "range",
			"base":   "main",
			"repo":   ".",
		}, Options{})
		if err != nil {
			t.Fatalf("run: %v", err)
		}
		for range 120 {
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
				if in.Kind == wf.InstructionAgent {
					_, _ = x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"findings":[]}`)})
				}
			}
		}
		recs, err := wf.ReadJournal(stateDir, runID)
		if err != nil {
			t.Fatalf("read journal: %v", err)
		}
		var rr RoastResult
		for _, r := range recs {
			var cs wf.ChildSettledData
			if r.Kind == wf.JournalChildSettled && json.Unmarshal(r.Data, &cs) == nil && cs.State == "RoastRun" {
				_ = json.Unmarshal(cs.Result, &rr)
			}
		}
		if rr.ReviewedBase != mainSHA || rr.ReviewedHead != featSHA {
			for _, r := range recs {
				t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
			}
			t.Errorf("ReviewedBase=%s (want %s), ReviewedHead=%s (want feat=%s, not HEAD=%s)",
				rr.ReviewedBase, mainSHA, rr.ReviewedHead, featSHA, mainSHA)
		}
	})
}

func TestTaskWorkerConflictStopsDownstreamAndPreservesAssessment(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	def := Definition()
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(def, map[string]string{
		"goal":          "Implement A then B",
		"slug":          "conflict-dep",
		"base":          "main",
		"repo":          ".",
		"suite-command": "true",
		"build-command": "",
	}, Options{Autonomous: true, SkipPlanRoast: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	var offeredWorkers []string
	var offeredRebases []string
	ended := false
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
			break
		}
		for _, in := range ins {
			switch in.Kind {
			case wf.InstructionHumanGate:
				if err := x.Answer(runID, in.State, "coordinator"); err != nil {
					t.Fatalf("answer %s: %v", in.State, err)
				}
			case wf.InstructionAgent:
				switch {
				case in.State == "Design":
					wt := filepath.Join(repo, ".worktrees/super-auto/conflict-dep")
					specRel := "docs/superpowers/specs/conflict-dep/design.md"
					_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
					_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
					testGitCmd(t, wt, "add", specRel)
					testGitCmd(t, wt, "commit", "-q", "-m", "add spec")
					out := json.RawMessage(`{
						"specPath": "` + specRel + `",
						"summary": "A before B",
						"tasks": [
							{"id":"A","title":"task A","goal":"gA","paths":["a.txt"]},
							{"id":"B","title":"task B","goal":"gB","paths":["b.txt"],"after":["A"]}
						]
					}`)
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit Design: %v", err)
					}
				case in.State == "DesignTrim":
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
						t.Fatalf("submit DesignTrim: %v", err)
					}
				case in.State == "SpecOracle":
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
						t.Fatalf("submit SpecOracle: %v", err)
					}
				case strings.HasSuffix(in.State, "TaskWorker"):
					taskID := strings.TrimSpace(in.Inputs["TASK_ID"])
					offeredWorkers = append(offeredWorkers, taskID)
					out, _ := json.Marshal(TaskWorkerOutput{
						Summary: "cannot satisfy both R1 and R2",
						RequirementConflict: &RequirementConflict{
							Requirements: []ConflictGuarantee{
								{Ref: "R1", Guarantee: "always lock"},
								{Ref: "R2", Guarantee: "never lock"},
							},
							Condition:             "single mutex path",
							SupportedCondition:    "separate unshared paths",
							ExceptionalLimitation: "cannot emit lock and lock-free simultaneously",
							DirectCheck:           "two callers deadlock on single mutex path",
						},
					})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit TaskWorker %s: %v", taskID, err)
					}
				case strings.HasSuffix(in.State, "RebaseFix"):
					offeredRebases = append(offeredRebases, strings.TrimSpace(in.Inputs["TASK_ID"]))
					t.Fatalf("unexpected RebaseFix offer for %s", in.Inputs["TASK_ID"])
				default:
					t.Fatalf("unexpected agent state offer: %s", in.State)
				}
			}
		}
	}
	if !ended {
		recs, _ := wf.ReadJournal(stateDir, runID)
		for _, r := range recs {
			if r.Kind == wf.JournalChildSettled || r.Kind == wf.JournalRefused || r.Kind == wf.JournalRunEnded || r.Kind == wf.JournalTransition || r.Kind == wf.JournalDegraded {
				t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
			}
		}
		t.Fatal("run did not end")
	}

	if !slices.Equal(offeredWorkers, []string{"A"}) {
		t.Fatalf("offered TaskWorker IDs = %v, want only [A] (B must not receive a worker offer)", offeredWorkers)
	}
	if len(offeredRebases) != 0 {
		t.Fatalf("unexpected RebaseFix offers: %v", offeredRebases)
	}

	// Verify worktree created only for A, never for B, and neither A-land nor B-land landed.
	taskWtMatches, err := filepath.Glob(filepath.Join(repo, ".worktrees/super-auto/conflict-dep-task-*"))
	if err != nil {
		t.Fatal(err)
	}
	wantWtPrefix := filepath.Join(repo, ".worktrees/super-auto/conflict-dep-task-"+sanitizeTaskSlug("A"))
	if len(taskWtMatches) != 1 || taskWtMatches[0] != wantWtPrefix {
		t.Fatalf("task worktrees = %v, want only [%s]", taskWtMatches, wantWtPrefix)
	}

	// Verify TaskGraph journal transitions & TaskWorkerConflict settlement + B dropped (BlockedBy A).
	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	var runEnded wf.RunEndedData
	sawEnd := false
	var sawALand bool
	var sawBStarted bool
	var sawTaskGraphToAssess bool
	for _, r := range recs {
		switch r.Kind {
		case wf.JournalRunEnded:
			if json.Unmarshal(r.Data, &runEnded) == nil {
				sawEnd = true
			}
		case wf.JournalTransition:
			var tr wf.TransitionData
			if json.Unmarshal(r.Data, &tr) == nil && r.State == "TaskGraphExit" && tr.To == "Assess" {
				sawTaskGraphToAssess = true
			}
		}
		dataStr := string(r.Data)
		if strings.Contains(dataStr, `"A-land"`) || strings.Contains(dataStr, `"B-land"`) {
			sawALand = true
		}
		if r.Kind == wf.JournalChildSettled {
			var cs wf.ChildSettledData
			if json.Unmarshal(r.Data, &cs) == nil && strings.Contains(cs.State, "TaskGraph/B") {
				sawBStarted = true
			}
		}
	}
	if !sawEnd || runEnded.Outcome != wf.Partial {
		t.Fatalf("run end = (%v, %+v), want wf.Partial", sawEnd, runEnded)
	}
	if sawALand {
		t.Fatalf("expected zero A-land or B-land nodes in journal")
	}
	if sawBStarted {
		t.Fatalf("expected task B child never to start/settle")
	}
	if !sawTaskGraphToAssess {
		t.Fatalf("expected TaskGraphExit to route directly to Assess on conflict")
	}

	// Verify TaskGraph summary & assessment.json & report.md preserve conflict + B dropped (blocked by A).
	rawAssess, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", AssessmentPath))
	if err != nil {
		t.Fatalf("read assessment.json: %v", err)
	}
	var decoded struct {
		Facts      ReadinessFacts      `json:"facts"`
		Assessment ReadinessAssessment `json:"assessment"`
	}
	if err := json.Unmarshal(rawAssess, &decoded); err != nil {
		t.Fatalf("decode assessment.json: %v", err)
	}
	if decoded.Assessment.Ready || decoded.Assessment.Outcome != wf.Partial {
		t.Fatalf("assessment = %+v, want Ready=false Outcome=partial", decoded.Assessment)
	}
	if decoded.Assessment.ConflictCount != 1 || len(decoded.Facts.RequirementConflicts) != 1 {
		t.Fatalf("conflicts = %d / %+v, want 1", decoded.Assessment.ConflictCount, decoded.Facts.RequirementConflicts)
	}
	rc := decoded.Facts.RequirementConflicts[0]
	if rc.Source != "A" || rc.Conflict.Condition != "single mutex path" {
		t.Fatalf("unexpected conflict = %+v", rc)
	}
	if len(decoded.Facts.TaskGraphFailed) != 0 {
		t.Fatalf("TaskGraphFailed = %v, want empty (conflict A categorized cleanly as RequirementConflict)", decoded.Facts.TaskGraphFailed)
	}
	if len(decoded.Facts.TaskGraphDropped) != 1 || !strings.Contains(decoded.Facts.TaskGraphDropped[0], "B [task-worker]") || !strings.Contains(decoded.Facts.TaskGraphDropped[0], "blocked by A") {
		t.Fatalf("TaskGraphDropped = %v, want B [task-worker] blocked by A", decoded.Facts.TaskGraphDropped)
	}
	reportBytes, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", ReportPath))
	if err != nil {
		t.Fatalf("read report.md: %v", err)
	}
	reportText := string(reportBytes)
	if !strings.Contains(reportText, "[RequirementConflict] (A): R1 vs R2 under single mutex path") {
		t.Fatalf("report.md missing RequirementConflict line:\n%s", reportText)
	}
	if !strings.Contains(reportText, "TaskGraph dropped: B [task-worker]") || !strings.Contains(reportText, "blocked by A") {
		t.Fatalf("report.md missing TaskGraph dropped line for B:\n%s", reportText)
	}
}

func TestTaskWorkerAndRebaseFixUseTaskWorkdirWhileLandAndBuildUseIntegrationTree(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	if err := os.WriteFile(filepath.Join(repo, "shared.txt"), []byte("base\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", "shared.txt")
	testGitCmd(t, repo, "commit", "-q", "-m", "add shared.txt")

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	def := Definition()
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	eng := x.(*wf.Engine)

	intWtRel := ".worktrees/super-auto/workdir-fix"
	intWtAbs := filepath.Join(repo, intWtRel)
	// BuildCheck executes BuildCommand directly; assert its working directory is intWtAbs at runtime too.
	buildCmd := fmt.Sprintf(`test "$(pwd)" = %q`, intWtAbs)

	runID, err := x.Run(def, map[string]string{
		"goal":          "Concurrent shared file tasks",
		"slug":          "workdir-fix",
		"base":          "main",
		"repo":          ".",
		"suite-command": "true",
		"build-command": buildCmd,
	}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	coord := wf.Coordinator{Harness: "claude", Session: "coord"}
	assertTaskWorkdir := func(label string, in wf.Instruction, pf wf.PromptFetch, wantRel string) {
		t.Helper()
		wantAbs := filepath.Join(repo, wantRel)
		if !strings.Contains(wantRel, "-task-") {
			t.Fatalf("%s: expected task worktree path containing -task-, got %q", label, wantRel)
		}
		if in.Workspace != wantAbs {
			t.Errorf("%s: Instruction.Workspace = %q, want %q (integration tree is %q)", label, in.Workspace, wantAbs, intWtAbs)
		}
		if !strings.Contains(pf.Prompt, "Work in "+wantAbs+".") {
			t.Errorf("%s: PromptFetch.Prompt Submission line missing %q:\n%s", label, "Work in "+wantAbs+".", pf.Prompt)
		}
		if strings.Contains(pf.Prompt, "Work in "+intWtAbs+".") {
			t.Errorf("%s: PromptFetch.Prompt Submission line leaked integration worktree %q:\n%s", label, intWtAbs, pf.Prompt)
		}
	}

	var designHead string
	type heldTask struct {
		name  string
		wtRel string
	}
	var pendingT2 *heldTask
	var t2Handled bool
	var t1Handled bool
	var t1Landed bool
	taskWorkerOffers := 0
	rebaseFixOffers := 0
	ended := false
	var endOutcome wf.Outcome

	for range 250 {
		if pendingT2 != nil && t1Landed {
			t2Wt := filepath.Join(repo, pendingT2.wtRel)
			if err := os.WriteFile(filepath.Join(t2Wt, "shared.txt"), []byte("from-t2\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			testGitCmd(t, t2Wt, "add", "shared.txt")
			testGitCmd(t, t2Wt, "commit", "-q", "-m", "t2 edit")
			sha := testGitCmd(t, t2Wt, "rev-parse", "HEAD")
			out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "t2 done"})
			if _, err := eng.Done(runID, pendingT2.name, wf.Submission{Output: out}); err != nil {
				t.Fatalf("submit T2 TaskWorker: %v", err)
			}
			pendingT2 = nil
		}

		ins, err := eng.HandOutAs(runID, wf.NextAuto, coord)
		if err != nil {
			t.Fatalf("HandOutAs: %v", err)
		}
		if len(ins) == 0 {
			if designHead != "" && !t1Landed && testGitCmd(t, intWtAbs, "rev-parse", "HEAD") != designHead {
				t1Landed = true
			}
			continue
		}
		if ins[0].Kind == wf.InstructionEnded {
			ended = true
			endOutcome = ins[0].Outcome
			break
		}
		for _, in := range ins {
			switch in.Kind {
			case wf.InstructionHumanGate, wf.InstructionStopped:
				if in.Question == "" {
					t.Fatalf("stopped unexpectedly at %s: %+v", in.State, in)
				}
				if err := x.Answer(runID, in.State, "coordinator"); err != nil {
					t.Fatalf("answer %s: %v", in.State, err)
				}
			case wf.InstructionAgent:
				pf, err := eng.PromptFetch(runID, in.Name, in.Claim)
				if err != nil {
					t.Fatalf("PromptFetch(%s, %q): %v", in.State, in.Name, err)
				}
				switch {
				case in.State == "Design":
					specRel := "docs/superpowers/specs/workdir-fix/design.md"
					_ = os.MkdirAll(filepath.Dir(filepath.Join(intWtAbs, specRel)), 0o755)
					_ = os.WriteFile(filepath.Join(intWtAbs, specRel), []byte("# Spec\n"), 0o644)
					testGitCmd(t, intWtAbs, "add", specRel)
					testGitCmd(t, intWtAbs, "commit", "-q", "-m", "add spec")
					designHead = testGitCmd(t, intWtAbs, "rev-parse", "HEAD")
					out := json.RawMessage(`{
						"specPath": "` + specRel + `",
						"summary": "two tasks touching shared.txt",
						"tasks": [
							{"id":"T1","title":"task 1","goal":"g1","paths":["shared.txt"]},
							{"id":"T2","title":"task 2","goal":"g2","paths":["shared.txt"]}
						]
					}`)
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: out}); err != nil {
						t.Fatalf("submit Design: %v", err)
					}
				case in.State == "DesignTrim":
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: passThroughDesignTrimInputs(t, pf.Inputs)}); err != nil {
						t.Fatalf("submit DesignTrim: %v", err)
					}
				case in.State == "SpecOracle":
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: passThroughSpecOracleInputs(t, in.Workspace, pf.Inputs)}); err != nil {
						t.Fatalf("submit SpecOracle: %v", err)
					}
				case strings.HasSuffix(in.State, "TaskWorker"):
					taskID := strings.TrimSpace(pf.Inputs["TASK_ID"])
					wtRel := strings.TrimSpace(pf.Inputs["WORKTREE"])
					if taskID == "T2" {
						if !t2Handled {
							t2Handled = true
							taskWorkerOffers++
							assertTaskWorkdir("TaskWorker/"+taskID, in, pf, wtRel)
							pendingT2 = &heldTask{name: in.Name, wtRel: wtRel}
						}
						continue
					}
					if t1Handled {
						continue
					}
					t1Handled = true
					taskWorkerOffers++
					assertTaskWorkdir("TaskWorker/"+taskID, in, pf, wtRel)
					wtAbs := filepath.Join(repo, wtRel)
					if err := os.WriteFile(filepath.Join(wtAbs, "shared.txt"), []byte("from-t1\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					testGitCmd(t, wtAbs, "add", "shared.txt")
					testGitCmd(t, wtAbs, "commit", "-q", "-m", "t1 edit")
					sha := testGitCmd(t, wtAbs, "rev-parse", "HEAD")
					out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "t1 done"})
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: out}); err != nil {
						t.Fatalf("submit T1 TaskWorker: %v", err)
					}
				case strings.HasSuffix(in.State, "RebaseFix"):
					if rebaseFixOffers > 0 {
						continue
					}
					rebaseFixOffers++
					taskID := strings.TrimSpace(pf.Inputs["TASK_ID"])
					wtRel := strings.TrimSpace(pf.Inputs["WORKTREE"])
					assertTaskWorkdir("RebaseFix/"+taskID, in, pf, wtRel)
					wtAbs := filepath.Join(repo, wtRel)
					intHead := strings.TrimSpace(pf.Inputs["INTEGRATION_HEAD"])
					_ = testGitCmd(t, wtAbs, "status")
					// Reset onto integration head with both edits so LandMerge fast-forwards/merges cleanly.
					testGitCmd(t, wtAbs, "reset", "--hard", intHead)
					if err := os.WriteFile(filepath.Join(wtAbs, "shared.txt"), []byte("from-t1\nfrom-t2\n"), 0o644); err != nil {
						t.Fatal(err)
					}
					testGitCmd(t, wtAbs, "add", "shared.txt")
					testGitCmd(t, wtAbs, "commit", "-q", "-m", "t2 rebased")
					newHead := testGitCmd(t, wtAbs, "rev-parse", "HEAD")
					out, _ := json.Marshal(RebaseFixOutput{Head: newHead, TestsPassed: true, Summary: "rebased onto integration head"})
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: out}); err != nil {
						t.Fatalf("submit RebaseFix: %v", err)
					}
				case in.State == "SpecExplore":
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
						t.Fatalf("submit SpecExplore: %v", err)
					}
				case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
					out := json.RawMessage(`{"verdict":"pass","summary":"Verified end-to-end checks against GOAL; all outputs matched.","defects":[]}`)
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: out}); err != nil {
						t.Fatalf("submit ProductCritique: %v", err)
					}
				default:
					t.Fatalf("unexpected agent state offer: %s", in.State)
				}
			}
		}
		if designHead != "" && !t1Landed && testGitCmd(t, intWtAbs, "rev-parse", "HEAD") != designHead {
			t1Landed = true
		}
	}
	if !ended || endOutcome != wf.Success {
		recs, _ := wf.ReadJournal(stateDir, runID)
		for _, r := range recs {
			if r.Kind == wf.JournalChildSettled || r.Kind == wf.JournalRefused || r.Kind == wf.JournalRunEnded || r.Kind == wf.JournalTransition || r.Kind == wf.JournalDegraded {
				t.Logf("rec: kind=%s inst=%s state=%s data=%s", r.Kind, r.Instance, r.State, string(r.Data))
			}
		}
		t.Fatalf("run ended=%v outcome=%s, want Success", ended, endOutcome)
	}
	if taskWorkerOffers != 2 || rebaseFixOffers != 1 {
		t.Fatalf("offers: TaskWorker=%d (want 2), RebaseFix=%d (want 1)", taskWorkerOffers, rebaseFixOffers)
	}

	// Verify LandMerge, BuildCheck, and LandReset all ran in {integrationTree}, never in a task worktree.
	recs, err := wf.ReadJournal(stateDir, runID)
	if err != nil {
		t.Fatalf("read journal: %v", err)
	}
	mergeDirs := 0
	buildDirs := 0
	resetDirs := 0
	for _, r := range recs {
		if r.Kind != wf.JournalEffectIntent {
			continue
		}
		var ei wf.EffectIntentData
		if err := json.Unmarshal(r.Data, &ei); err != nil {
			continue
		}
		switch {
		case ei.Effect.Adapter == "git" && ei.Effect.Op == "merge" && strings.HasPrefix(ei.Effect.Key, "land-merge/"):
			mergeDirs++
			wt, _ := ei.Effect.Args["worktree"].(string)
			if wt != intWtRel {
				t.Errorf("LandMerge %s worktree = %q, want %q", ei.Effect.Key, wt, intWtRel)
			}
		case ei.Effect.Adapter == "shell" && strings.HasPrefix(ei.Effect.Key, "land-reset/"):
			resetDirs++
			dir, _ := ei.Effect.Args["dir"].(string)
			if dir != intWtRel {
				t.Errorf("LandReset %s dir = %q, want %q", ei.Effect.Key, dir, intWtRel)
			}
		case ei.Effect.Adapter == "shell" && r.State == "BuildCheck":
			buildDirs++
			dir, _ := ei.Effect.Args["dir"].(string)
			if dir != intWtRel {
				t.Errorf("BuildCheck dir = %q, want %q", dir, intWtRel)
			}
		}
	}
	if mergeDirs < 3 {
		t.Errorf("expected >= 3 LandMerge intents (T1, T2 conflict, T2 retry), got %d", mergeDirs)
	}
	if buildDirs < 2 {
		t.Errorf("expected >= 2 BuildCheck intents (T1, T2 retry), got %d", buildDirs)
	}
	if resetDirs != 1 {
		t.Errorf("expected 1 LandReset intent, got %d", resetDirs)
	}
}

func TestSuperRoastWorktreeParamBindsWorkdir(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, tc := range []struct {
		name         string
		passWorktree bool
		wantWorkdir  string
	}{
		{name: "with_worktree_param", passWorktree: true, wantWorkdir: ".worktrees/roast-wt"},
		{name: "omitted_worktree_param", passWorktree: false, wantWorkdir: ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := preflightReadyRepo(t, "main")
			if err := os.WriteFile(filepath.Join(repo, "f.txt"), []byte("base\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			testGitCmd(t, repo, "add", "f.txt")
			testGitCmd(t, repo, "commit", "-q", "-m", "base")

			wtRel := ".worktrees/roast-wt"
			wtAbs := filepath.Join(repo, wtRel)
			testGitCmd(t, repo, "worktree", "add", "-q", "-b", "feat", wtAbs, "main")
			if err := os.WriteFile(filepath.Join(wtAbs, "f.txt"), []byte("feat\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			testGitCmd(t, wtAbs, "add", "f.txt")
			testGitCmd(t, wtAbs, "commit", "-q", "-m", "feat")

			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			def := SuperRoast()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			eng := x.(*wf.Engine)
			params := map[string]string{
				"mode":   "pr",
				"target": "feat",
				"slug":   tc.name,
				"base":   "main",
				"repo":   ".",
			}
			if tc.passWorktree {
				params["worktree"] = wtRel
			}
			runID, err := x.Run(def, params, Options{})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			wantAbs := repo
			if tc.wantWorkdir != "" {
				wantAbs = filepath.Join(repo, tc.wantWorkdir)
			}
			coord := wf.Coordinator{Harness: "claude", Session: "coord"}
			checkedScout := false
			ended := false
			for range 120 {
				ins, err := eng.HandOutAs(runID, wf.NextAuto, coord)
				if err != nil {
					t.Fatalf("HandOutAs: %v", err)
				}
				if len(ins) == 0 {
					continue
				}
				if ins[0].Kind == wf.InstructionEnded {
					ended = true
					break
				}
				for _, in := range ins {
					if in.Kind != wf.InstructionAgent {
						continue
					}
					pf, err := eng.PromptFetch(runID, in.Name, in.Claim)
					if err != nil {
						t.Fatalf("PromptFetch(name=%q): %v", in.Name, err)
					}
					if strings.HasSuffix(in.State, "RoastScoutRun") && !checkedScout {
						checkedScout = true
						if in.Workspace != wantAbs {
							t.Errorf("scout Workspace = %q, want %q", in.Workspace, wantAbs)
						}
						if !strings.Contains(pf.Prompt, "Work in "+wantAbs+".") {
							t.Errorf("scout Prompt Submission missing %q:\n%s", "Work in "+wantAbs+".", pf.Prompt)
						}
					}
					if _, err := eng.Done(runID, in.Name, wf.Submission{Output: json.RawMessage(`{"findings":[]}`)}); err != nil {
						t.Fatalf("submit %s: %v", in.State, err)
					}
				}
			}
			if !ended || !checkedScout {
				t.Fatalf("ended=%v checkedScout=%v", ended, checkedScout)
			}
			recs, err := wf.ReadJournal(stateDir, runID)
			if err != nil {
				t.Fatalf("read journal: %v", err)
			}
			var gotWorkdir string
			var foundPlan bool
			for _, r := range recs {
				if r.Kind == wf.JournalAccepted && r.State == "RoastPreFlight" {
					var ad wf.AcceptedData
					if err := json.Unmarshal(r.Data, &ad); err == nil {
						var plan RoastPlan
						if err := json.Unmarshal(ad.Output, &plan); err == nil {
							foundPlan = true
							gotWorkdir = plan.Workdir
						}
					}
				}
			}
			if !foundPlan {
				t.Fatal("missing RoastPreFlight computed record in journal")
			}
			if gotWorkdir != tc.wantWorkdir {
				t.Errorf("RoastPlan.Workdir = %q, want %q", gotWorkdir, tc.wantWorkdir)
			}
		})
	}
}

func TestDepthMinSeverityAndNFRParams(t *testing.T) {
	t.Parallel()
	isolate(t)

	// ParseDepth & ParseMinSeverity unit checks.
	if cfg, err := ParseDepth(""); err != nil || cfg.Depth != DepthStandard || cfg.MaxRoastRounds != 1 || cfg.SkipJudging || !cfg.StepBack || !cfg.SingleJudge || cfg.SingleScout {
		t.Errorf("ParseDepth(\"\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseDepth("quick"); err != nil || cfg.MaxRoastRounds != 1 || !cfg.SkipJudging || cfg.StepBack || !cfg.SingleJudge || cfg.SingleScout {
		t.Errorf("ParseDepth(quick) = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseDepth("deep"); err != nil || cfg.MaxRoastRounds != 2 || cfg.SkipJudging || !cfg.StepBack || cfg.SingleJudge || cfg.SingleScout {
		t.Errorf("ParseDepth(deep) = (%+v, %v)", cfg, err)
	}
	if _, err := ParseDepth("turbo"); err == nil {
		t.Error("ParseDepth(turbo) expected error, got nil")
	}
	if ms, err := ParseMinSeverity(""); err != nil || ms != "should-fix" {
		t.Errorf("ParseMinSeverity(\"\") = (%q, %v)", ms, err)
	}
	for _, want := range []string{"blocking", "should-fix", "nit"} {
		if got, err := ParseMinSeverity(want); err != nil || got != want {
			t.Errorf("ParseMinSeverity(%q) = (%q, %v)", want, got, err)
		}
	}
	if _, err := ParseMinSeverity("fyi"); err == nil {
		t.Error("ParseMinSeverity(fyi) expected error, got nil")
	}

	// All 4 registered entries carry depth, min-severity, and nfr params + preflight checks.
	for _, reg := range Registrations() {
		names := map[string]wf.ParamSpec{}
		for _, p := range reg.Params {
			names[p.Name] = p
		}
		for _, req := range []string{DepthParam, MinSeverityParam, NFRParam, JudgeCapParam} {
			if _, ok := names[req]; !ok {
				t.Errorf("%s missing param %q", reg.Def.Name(), req)
			}
		}
		if !names[NFRParam].File || names[NFRParam].Required {
			t.Errorf("%s nfr param = %+v, want File=true Required=false", reg.Def.Name(), names[NFRParam])
		}
		pref := map[string]wf.PreflightCheck{}
		for _, c := range reg.Preflight {
			pref[c.Name] = c
		}
		if r := pref[DepthParam].Run(wf.PreflightContext{Params: map[string]string{DepthParam: "bad"}}); r == nil {
			t.Errorf("%s depth preflight accepted bad value", reg.Def.Name())
		}
		if r := pref[MinSeverityParam].Run(wf.PreflightContext{Params: map[string]string{MinSeverityParam: "bad"}}); r == nil {
			t.Errorf("%s min-severity preflight accepted bad value", reg.Def.Name())
		}
	}

	// Thread @path NFR through Design -> DesignRoast (scout, dedupe, judge-seat, report) -> DesignRefine.
	repo := preflightReadyRepo(t, "main")
	nfrText := "Latency p99 under 50ms; zero unbounded allocations."
	if err := os.WriteFile(filepath.Join(repo, "nfr.md"), []byte(nfrText+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	testGitCmd(t, repo, "add", "nfr.md")
	testGitCmd(t, repo, "commit", "-q", "-m", "add nfr")

	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	var designReg wf.Registration
	for _, r := range Registrations() {
		if r.Def.Name() == EntrySuperDesign {
			designReg = r
			break
		}
	}
	def := designReg.Def
	params := map[string]string{
		"goal":         "Fast service",
		"slug":         "fast-svc",
		"base":         "main",
		"repo":         ".",
		"skillVersion": "0.1.0",
		NFRParam:       "@nfr.md",
	}
	if err := designReg.ResolveRunParams(params, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("ResolveRunParams: %v", err)
	}
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	eng := x.(*wf.Engine)
	runID, err := x.Run(def, params, Options{Autonomous: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	sawNFR := map[string]bool{}
	scoutSent := false
	coord := wf.Coordinator{Harness: "claude", Session: "coord"}
	for range 200 {
		ins, err := eng.HandOutAs(runID, wf.NextAuto, coord)
		if err != nil {
			t.Fatalf("HandOutAs: %v", err)
		}
		if len(ins) == 0 {
			continue
		}
		if ins[0].Kind == wf.InstructionEnded {
			break
		}
		for _, in := range ins {
			if in.Kind != wf.InstructionAgent {
				continue
			}
			pf, err := eng.PromptFetch(runID, in.Name, in.Claim)
			if err != nil {
				t.Fatalf("PromptFetch(%s): %v", in.State, err)
			}
			checkNFR := func(tag string) {
				if strings.Contains(pf.Prompt, nfrText) && strings.Contains(pf.Inputs["NFR"], nfrText) {
					sawNFR[tag] = true
				} else {
					t.Logf("%s missing NFR: hasPrompt=%v hasInput=%v nfrInput=%q", tag, strings.Contains(pf.Prompt, nfrText), strings.Contains(pf.Inputs["NFR"], nfrText), pf.Inputs["NFR"])
				}
			}
			var out json.RawMessage
			switch {
			case in.State == "Design":
				checkNFR("Design")
				wt := filepath.Join(repo, ".worktrees/super-auto/fast-svc")
				specRel := "docs/superpowers/specs/fast-svc/design.md"
				_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
				_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
				out = json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["README.md"]}]}`)
			case in.State == "DesignTrim":
				checkNFR("DesignTrim")
				out = passThroughDesignTrimInputs(t, pf.Inputs)
			case in.State == "SpecOracle":
				checkNFR("SpecOracle")
				out = passThroughSpecOracleInputs(t, in.Workspace, pf.Inputs)
			case strings.HasSuffix(in.State, "RoastScoutRun"):
				checkNFR("Scout")
				if !scoutSent {
					scoutSent = true
					out = json.RawMessage(`{"findings":[{"claim":"unbounded alloc on hot path","location":"design.md:1","category":"premortem","external":false,"evidence":"alloc in loop"}]}`)
				} else {
					out = json.RawMessage(`{"findings":[]}`)
				}
			case strings.HasSuffix(in.State, "RoastDedupe"):
				checkNFR("Dedupe")
				out = json.RawMessage(`{"groups":[{"ids":[1],"suggestedSeverity":"Blocking","rank":1}]}`)
			case strings.HasSuffix(in.State, "RoastSeatJudge"):
				checkNFR("Judge")
				writeAllocatedVoteMD(t, wf.Instruction{Prompt: pf.Prompt, Output: in.Output})
				out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"violates NFR"}`)
			case strings.HasSuffix(in.State, "RoastReport"):
				checkNFR("Report")
				var pkts []struct {
					Finding      RoastFinding    `json:"finding"`
					Votes        []RoastSeatVote `json:"votes"`
					DefaultRoute string          `json:"defaultRoute"`
					Severity     string          `json:"severity"`
				}
				_ = json.Unmarshal([]byte(pf.Inputs["PACKETS_JSON"]), &pkts)
				var verdicts []RoastPanelVerdict
				itemsMap := map[string]RoastFinding{}
				for _, p := range pkts {
					itemsMap[p.Finding.ID] = p.Finding
					verdicts = append(verdicts, RoastPanelVerdict{Finding: p.Finding.ID, Confirmed: p.DefaultRoute == "confirmed", NotVerified: p.DefaultRoute == "unverified", Severity: p.Severity, Votes: p.Votes})
				}
				out, _ = json.Marshal(buildFallbackReport(verdicts, itemsMap, nil, nil, pf.Inputs["SEAT_AGREEMENT"], false))
			case strings.HasSuffix(in.State, "Explore"):
				out = json.RawMessage(`{"loaded":true,"filesRead":["design.md"]}`)
			case in.State == "DesignStepBack":
				checkNFR("DesignStepBack")
				out, _ = json.Marshal(designStepBackAdvice{
					Diagnosis: "Hot-path loop allocates per request, violating NFR.",
					Guidance:  "Pre-allocate buffer in spec section 2.",
				})
			case in.State == "DesignRefine":
				checkNFR("DesignRefine")
				out = json.RawMessage(`{"specPath":"docs/superpowers/specs/fast-svc/design.md","summary":"refined spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["README.md"]}]}`)
			}
			if _, err := eng.Done(runID, in.Name, wf.Submission{Token: in.Token, Output: out}); err != nil {
				t.Fatalf("Done %s: %v", in.State, err)
			}
		}
	}
	for _, stage := range []string{"Design", "DesignTrim", "Scout", "Dedupe", "Judge", "DesignStepBack", "DesignRefine"} {
		if !sawNFR[stage] {
			recs, _ := wf.ReadJournal(stateDir, runID)
			for _, r := range recs {
				if r.Kind == wf.JournalChildSettled || r.Kind == wf.JournalRefused || r.Kind == wf.JournalRunEnded || r.Kind == wf.JournalTransition || r.Kind == wf.JournalDegraded {
					t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
				}
			}
			t.Errorf("NFR text missing from %s prompt/inputs", stage)
			break
		}
	}
}

func TestFinalFixDeltaReviewAndAssessReadiness(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, tc := range []struct {
		name              string
		depth             RoastDepth
		wantRounds        int
		finalReview       string
		repeatSeverity    RoastSeverity
		skipRoast         bool
		fixConflict       bool
		failTaskPrefix    string
		wantReady         bool
		wantOutcome       wf.Outcome
		wantAddrBlocking  int
		wantAddrShouldFix int
		wantOpenBlocking  int
		wantOpenShouldFix int
	}{
		{
			name: "quick_clean_final_review", depth: DepthQuick, wantRounds: 1, finalReview: "clean",
			wantReady: true, wantOutcome: wf.Success,
			wantAddrBlocking: 1, wantAddrShouldFix: 1,
		},
		{
			name: "standard_clean_final_review", depth: DepthStandard, wantRounds: 1, finalReview: "clean",
			wantReady: true, wantOutcome: wf.Success,
			wantAddrBlocking: 1, wantAddrShouldFix: 1,
		},
		{
			name: "quick_final_regressions_open", depth: DepthQuick, wantRounds: 1, finalReview: "findings",
			wantReady: false, wantOutcome: wf.Partial,
			wantAddrBlocking: 1, wantAddrShouldFix: 1, wantOpenBlocking: 1, wantOpenShouldFix: 1,
		},
		{
			name: "final_review_cannot_downgrade_unlanded_blocking", depth: DepthStandard, wantRounds: 1, finalReview: "repeat",
			repeatSeverity: SeverityShouldFix, failTaskPrefix: "fix-r1-1", wantOutcome: wf.Partial,
			wantAddrShouldFix: 1, wantOpenBlocking: 1,
		},
		{
			name: "final_review_can_upgrade_unlanded_should_fix", depth: DepthStandard, wantRounds: 1, finalReview: "repeat",
			repeatSeverity: SeverityBlocking, failTaskPrefix: "fix-r1-2", wantOutcome: wf.Partial,
			wantAddrBlocking: 1, wantOpenBlocking: 1,
		},
		{
			name: "quick_final_review_unavailable", depth: DepthQuick, wantRounds: 1, finalReview: "unavailable",
			wantReady: true, wantOutcome: wf.Success, wantAddrBlocking: 1, wantAddrShouldFix: 1,
		},
		{
			name: "roast_disabled", depth: DepthQuick, skipRoast: true,
			wantReady: true, wantOutcome: wf.Success,
		},
		{
			name: "fix_requirement_conflict", depth: DepthQuick, wantRounds: 1, fixConflict: true,
			wantReady: false, wantOutcome: wf.Partial,
			wantOpenBlocking: 1, wantOpenShouldFix: 1,
		},
		{
			name: "quick_final_fix_failed_node_partial", depth: DepthQuick, wantRounds: 1,
			failTaskPrefix: "fix-", wantReady: false, wantOutcome: wf.Partial,
			wantOpenBlocking: 1, wantOpenShouldFix: 1,
		},
		{
			name: "quick_final_fix_mixed_landed_and_failed_partial", depth: DepthQuick, wantRounds: 1, finalReview: "clean",
			failTaskPrefix: "fix-r1-2", wantReady: false, wantOutcome: wf.Partial,
			wantAddrBlocking: 1, wantOpenShouldFix: 1,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := preflightReadyRepo(t, "main")
			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			def := Definition()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			runID, err := x.Run(def, map[string]string{
				"goal":          "Add feature",
				"slug":          "final-fix",
				"base":          "main",
				"repo":          ".",
				DepthParam:      string(tc.depth),
				"suite-command": "true",
				"build-command": "",
			}, Options{Autonomous: true, SkipPlanRoast: true, SkipCodeRoast: tc.skipRoast})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			commitSeq := 0
			roastRounds := map[string]bool{}
			scoutSentRounds := map[string]bool{}
			ended := false
			var endOutcome wf.Outcome
			var lastReviewedHead, finalHead string
			var finalScouts int
			var repeatClaim, repeatFile, strongerEvidence string
			switch tc.repeatSeverity {
			case SeverityShouldFix:
				repeatClaim, repeatFile, strongerEvidence = "blocking bug r1", "app.txt", "ordinary confirmation"
			case SeverityBlocking:
				repeatClaim, repeatFile, strongerEvidence = "should-fix issue r1", "other.txt", "final confirmation"
			}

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
					case wf.InstructionHumanGate:
						if err := x.Answer(runID, in.State, "coordinator"); err != nil {
							t.Fatalf("answer %s: %v", in.State, err)
						}
					case wf.InstructionRecovery:
						if err := x.Recover(runID, in.Name, wf.RecoveryGiveUp); err != nil {
							t.Fatalf("recover %s: %v", in.Name, err)
						}
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							wt := filepath.Join(repo, ".worktrees/super-auto/final-fix")
							specRel := "docs/superpowers/specs/final-fix/design.md"
							_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
							_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
							testGitCmd(t, wt, "add", specRel)
							testGitCmd(t, wt, "commit", "-q", "-m", "add spec")
							out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case in.State == "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						case in.State == "SpecOracle":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
								t.Fatalf("submit SpecOracle: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskWorker"):
							if finalScouts > 0 && strings.HasPrefix(in.Inputs["TASK_ID"], "fix-") {
								t.Fatalf("unexpected additional fix after final delta review: %s", in.Inputs["TASK_ID"])
							}
							if tc.fixConflict && in.Inputs["TASK_ID"] == "fix-r1-1" {
								out, _ := json.Marshal(TaskWorkerOutput{
									Summary: "cannot satisfy both requirements",
									RequirementConflict: &RequirementConflict{
										Requirements: []ConflictGuarantee{
											{Ref: "R1", Guarantee: "always lock"},
											{Ref: "R2", Guarantee: "never lock"},
										},
										Condition:             "single mutex path",
										SupportedCondition:    "separate unshared paths",
										ExceptionalLimitation: "cannot lock and avoid locking simultaneously",
										DirectCheck:           "two callers deadlock on single mutex path",
									},
								})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit fix conflict: %v", err)
								}
								continue
							}
							if tc.failTaskPrefix != "" && strings.HasPrefix(in.Inputs["TASK_ID"], tc.failTaskPrefix) {
								if _, err := x.FailedAs(runID, in.Name, "fix worker blocked", wf.FailBlocked); err != nil {
									t.Fatalf("FailedAs FixTasks: %v", err)
								}
								continue
							}
							wt := filepath.Join(repo, in.Inputs["WORKTREE"])
							commitSeq++
							file := strings.TrimSpace(in.Inputs["TASK_ID"]) + ".txt"
							_ = os.WriteFile(filepath.Join(wt, file), []byte(fmt.Sprintf("v%d\n", commitSeq)), 0o644)
							testGitCmd(t, wt, "add", file)
							testGitCmd(t, wt, "commit", "-q", "-m", fmt.Sprintf("commit %d", commitSeq))
							sha := testGitCmd(t, wt, "rev-parse", "HEAD")
							out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit TaskWorker: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskRecover"):
							if _, err := x.FailedAs(runID, in.Name, "fix recover blocked", wf.FailBlocked); err != nil {
								t.Fatalf("FailedAs TaskRecover: %v", err)
							}
						case strings.HasSuffix(in.State, "Explore"):
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
								t.Fatalf("submit explore: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastScoutRun"):
							rnd := strings.TrimSpace(in.Inputs["ROUND"])
							final := rnd == fmt.Sprint(tc.wantRounds+1)
							var out json.RawMessage
							switch {
							case final:
								finalScouts++
								finalHead = testGitCmd(t, filepath.Join(repo, ".worktrees/super-auto/final-fix"), "rev-parse", "HEAD")
								if in.Inputs["LANE_NAME"] != "regression" || in.Inputs["BASE_SHA"] != lastReviewedHead ||
									in.Inputs["HEAD_SHA"] != finalHead || in.Inputs["TARGET"] != lastReviewedHead+".."+finalHead ||
									lastReviewedHead == finalHead {
									t.Fatalf("regression scout lane and range = %q %s, want regression %s..%s",
										in.Inputs["LANE_NAME"], in.Inputs["TARGET"], lastReviewedHead, finalHead)
								}
								if tc.finalReview == "unavailable" {
									if _, err := x.FailedAs(runID, in.Name, "regression scout unavailable", wf.FailBlocked); err != nil {
										t.Fatalf("fail final scout: %v", err)
									}
									continue
								}
								out = json.RawMessage(`{"findings":[]}`)
								if tc.finalReview == "findings" {
									file := fmt.Sprintf("fix-r%d-1.txt", tc.wantRounds)
									out = json.RawMessage(fmt.Sprintf(`{"findings":[
										{"claim":"regression after final fix","location":%q,"paths":[%q],"external":false,"evidence":"e1","kind":"ISSUE"},
										{"claim":"follow-up issue after final fix","location":%q,"paths":[%q],"external":false,"evidence":"e2","kind":"ISSUE"}
									]}`, file+":1", file, file+":2", file))
								}
								if tc.repeatSeverity != "" {
									out = json.RawMessage(fmt.Sprintf(`{"findings":[
										{"claim":%q,"location":%q,"paths":[%q],"external":false,"evidence":"looked again","kind":"ISSUE"}
									]}`, repeatClaim, repeatFile+":1", repeatFile))
								}
							case !scoutSentRounds[rnd]:
								roastRounds[rnd] = true
								lastReviewedHead = in.Inputs["HEAD_SHA"]
								scoutSentRounds[rnd] = true
								out = json.RawMessage(`{"findings":[
									{"claim":"blocking bug r` + rnd + `","location":"app.txt:1","paths":["app.txt"],"category":"correctness","external":false,"evidence":"e1","kind":"ISSUE"},
									{"claim":"should-fix issue r` + rnd + `","location":"other.txt:1","paths":["other.txt"],"category":"correctness","external":false,"evidence":"e2","kind":"ISSUE"}
								]}`)
							default:
								out = json.RawMessage(`{"findings":[]}`)
							}
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit scout: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastDedupe"):
							out := json.RawMessage(`{"groups":[
								{"ids":[1],"suggestedSeverity":"Blocking","rank":1},
								{"ids":[2],"suggestedSeverity":"Should-fix","rank":2}
							]}`)
							if finalScouts > 0 && tc.repeatSeverity != "" {
								out = json.RawMessage(fmt.Sprintf(`{"groups":[{"ids":[1],"suggestedSeverity":%q,"rank":1}]}`, tc.repeatSeverity))
							}
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit dedupe: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastSeatJudge"):
							writeAllocatedVoteMD(t, in)
							var seat RoastSeat
							_ = json.Unmarshal([]byte(in.Inputs["FINDING_JSON"]), &seat)
							sev := "Blocking"
							if seat.Finding.ID == "F2" {
								sev = "Should-fix"
							}
							evidence := "ordinary confirmation"
							if seat.Round == tc.wantRounds+1 {
								evidence = "final confirmation"
								if tc.repeatSeverity != "" {
									sev = string(tc.repeatSeverity)
								}
							}
							out := json.RawMessage(fmt.Sprintf(`{"verdict":"CONFIRM","severity":%q,"evidence":%q}`, sev, evidence))
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit seat: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastReport"):
							var pkts []struct {
								Finding      RoastFinding    `json:"finding"`
								Votes        []RoastSeatVote `json:"votes"`
								DefaultRoute string          `json:"defaultRoute"`
								Severity     string          `json:"severity"`
							}
							_ = json.Unmarshal([]byte(in.Inputs["PACKETS_JSON"]), &pkts)
							var verdicts []RoastPanelVerdict
							itemsMap := map[string]RoastFinding{}
							for _, p := range pkts {
								itemsMap[p.Finding.ID] = p.Finding
								verdicts = append(verdicts, RoastPanelVerdict{Finding: p.Finding.ID, Confirmed: p.DefaultRoute == "confirmed", NotVerified: p.DefaultRoute == "unverified", Severity: p.Severity, Votes: p.Votes})
							}
							out, _ := json.Marshal(buildFallbackReport(verdicts, itemsMap, nil, nil, in.Inputs["SEAT_AGREEMENT"], false))
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit report: %v", err)
							}
						case in.State == "StepBack":
							out, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "fix cleanly"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit StepBack: %v", err)
							}
						case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
							out := json.RawMessage(`{"verdict":"pass","summary":"Verified end-to-end checks against GOAL; all outputs matched.","defects":[]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit ProductCritique: %v", err)
							}
						}
					}
				}
			}

			if !ended || endOutcome != tc.wantOutcome || (tc.finalReview != "" && finalScouts == 0) {
				records, _ := wf.ReadJournal(stateDir, runID)
				for _, r := range records {
					if strings.HasSuffix(r.State, "FixTasksExit") || strings.HasSuffix(r.State, "FinalFixRoast") ||
						(strings.Contains(r.Instance, "FinalFixRoast") && strings.HasSuffix(r.State, "RoastPreFlight")) ||
						r.Kind == wf.JournalDegraded {
						t.Logf("%s %s %s %s", r.Kind, r.Instance, r.State, r.Data)
					}
				}
			}
			if !ended || endOutcome != tc.wantOutcome {
				t.Fatalf("ended=%v outcome=%s, want %s", ended, endOutcome, tc.wantOutcome)
			}
			if len(roastRounds) != tc.wantRounds {
				t.Errorf("ordinary roastRounds = %v, want %d", roastRounds, tc.wantRounds)
			}
			wantFinalScouts := 0
			if tc.finalReview != "" {
				wantFinalScouts = 1
			}
			if finalScouts != wantFinalScouts {
				t.Errorf("final delta scouts = %d, want %d", finalScouts, wantFinalScouts)
			}
			rawAssess, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", AssessmentPath))
			if err != nil {
				t.Fatalf("read assessment.json: %v", err)
			}
			var decoded struct {
				Facts      ReadinessFacts      `json:"facts"`
				Assessment ReadinessAssessment `json:"assessment"`
			}
			if err := json.Unmarshal(rawAssess, &decoded); err != nil {
				t.Fatalf("decode assessment.json: %v", err)
			}
			wantReviewedHead := lastReviewedHead
			if finalHead != "" && tc.finalReview != "unavailable" {
				wantReviewedHead = finalHead
			}
			if decoded.Facts.ReviewedSHA != wantReviewedHead {
				t.Errorf("ReviewedSHA = %q, want %q", decoded.Facts.ReviewedSHA, wantReviewedHead)
			}
			if tc.fixConflict {
				if len(decoded.Facts.RequirementConflicts) != 1 || decoded.Facts.SuiteError != "skipped due to requirement conflict" {
					t.Errorf("conflict path did not skip verification: %+v", decoded.Facts)
				}
			} else if !decoded.Facts.SuiteGreen {
				t.Error("verification did not pass after the final review path")
			}
			if tc.finalReview == "findings" &&
				(len(decoded.Facts.OpenBlocking) != 1 || decoded.Facts.OpenBlocking[0].Claim != "regression after final fix" ||
					len(decoded.Facts.OpenShouldFix) != 1 || decoded.Facts.OpenShouldFix[0].Claim != "follow-up issue after final fix") {
				t.Errorf("final confirmed findings are not open: %+v %+v", decoded.Facts.OpenBlocking, decoded.Facts.OpenShouldFix)
			}
			if decoded.Assessment.Ready != tc.wantReady || decoded.Assessment.Outcome != tc.wantOutcome {
				t.Errorf("assessment = %+v, want Ready=%v Outcome=%s", decoded.Assessment, tc.wantReady, tc.wantOutcome)
			}
			if decoded.Facts.AddressedBlockingCount != tc.wantAddrBlocking || decoded.Facts.AddressedShouldFixCount != tc.wantAddrShouldFix {
				t.Errorf("AddressedCounts = (%d, %d), want (%d, %d)",
					decoded.Facts.AddressedBlockingCount, decoded.Facts.AddressedShouldFixCount, tc.wantAddrBlocking, tc.wantAddrShouldFix)
			}
			if decoded.Assessment.OpenBlockingCount != tc.wantOpenBlocking || decoded.Assessment.OpenShouldFixCount != tc.wantOpenShouldFix {
				t.Errorf("OpenCounts = (%d, %d), want (%d, %d)",
					decoded.Assessment.OpenBlockingCount, decoded.Assessment.OpenShouldFixCount, tc.wantOpenBlocking, tc.wantOpenShouldFix)
			}
			if tc.failTaskPrefix != "" && decoded.Assessment.SpawnGraphFailures == 0 {
				t.Errorf("expected SpawnGraphFailures > 0 when FixTasks node failed")
			}
			if tc.repeatSeverity != "" {
				open := decoded.Facts.OpenBlocking
				if len(open) != 1 || open[0].Claim != repeatClaim || open[0].Evidence != strongerEvidence ||
					open[0].LedgerID != RoastID(repeatFile+":1", repeatClaim) {
					t.Errorf("open Blocking = %+v, want the one stronger finding with %q", open, strongerEvidence)
				}
			}
			if tc.failTaskPrefix == "fix-r1-2" && tc.repeatSeverity == "" {
				if len(decoded.Facts.OpenShouldFix) != 1 || decoded.Facts.OpenShouldFix[0].Location != "other.txt:1" {
					t.Errorf("OpenShouldFix = %+v, want unlanded other.txt:1", decoded.Facts.OpenShouldFix)
				}
			}
			repBytes, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", ReportPath))
			if err != nil {
				t.Fatalf("read report.md: %v", err)
			}
			hasNote := strings.Contains(string(repBytes), "(addressed in final fix round)")
			wantNote := tc.wantAddrBlocking > 0 || tc.wantAddrShouldFix > 0
			if hasNote != wantNote {
				t.Errorf("report.md final-fix note = %v, want %v:\n%s", hasNote, wantNote, string(repBytes))
			}
		})
	}
}

func TestDepthDeepThreeRoundsEndToEnd(t *testing.T) {
	t.Parallel()
	isolate(t)

	repo := preflightReadyRepo(t, "main")
	reg := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
		if err := reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	stateDir := filepath.Join(t.TempDir(), "state")
	def := Definition()
	x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: repo,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	})
	runID, err := x.Run(def, map[string]string{
		"goal":          "Deep three-round roast and fix",
		"slug":          "deep-3r",
		"base":          "main",
		"repo":          ".",
		DepthParam:      string(DepthDeep),
		"suite-command": "true",
		"build-command": "",
	}, Options{Autonomous: true, SkipPlanRoast: true})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	commitSeq := 0
	roastRounds := map[string]bool{}
	scoutSentRounds := map[string]bool{}
	seenSeats := map[string]bool{}
	fixRoundsSeen := map[string]bool{}
	ended := false
	var endOutcome wf.Outcome
	var finalScouts int

	for range 500 {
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
				switch {
				case in.State == "Design":
					wt := filepath.Join(repo, ".worktrees/super-auto/deep-3r")
					specRel := "docs/superpowers/specs/deep-3r/design.md"
					_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
					_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
					testGitCmd(t, wt, "add", specRel)
					testGitCmd(t, wt, "commit", "-q", "-m", "add spec")
					out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit Design: %v", err)
					}
				case in.State == "DesignTrim":
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
						t.Fatalf("submit DesignTrim: %v", err)
					}
				case in.State == "SpecOracle":
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
						t.Fatalf("submit SpecOracle: %v", err)
					}
				case strings.HasSuffix(in.State, "TaskWorker"):
					taskID := in.Inputs["TASK_ID"]
					if strings.HasPrefix(taskID, "fix-r") {
						parts := strings.SplitN(taskID, "-", 3)
						if len(parts) >= 2 {
							fixRoundsSeen[parts[1]] = true
						}
					}
					wt := filepath.Join(repo, in.Inputs["WORKTREE"])
					commitSeq++
					_ = os.WriteFile(filepath.Join(wt, "app.txt"), []byte(fmt.Sprintf("v%d\n", commitSeq)), 0o644)
					testGitCmd(t, wt, "add", "app.txt")
					testGitCmd(t, wt, "commit", "-q", "-m", fmt.Sprintf("commit %d", commitSeq))
					sha := testGitCmd(t, wt, "rev-parse", "HEAD")
					out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit TaskWorker: %v", err)
					}
				case strings.HasSuffix(in.State, "Explore"):
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
						t.Fatalf("submit explore: %v", err)
					}
				case strings.HasSuffix(in.State, "RoastScoutRun"):
					rnd := strings.TrimSpace(in.Inputs["ROUND"])
					var out json.RawMessage
					if rnd == "3" {
						finalScouts++
						if in.Inputs["LANE_NAME"] != "regression" {
							t.Fatalf("final review used unexpected lane %q", in.Inputs["LANE_NAME"])
						}
						out = json.RawMessage(`{"findings":[]}`)
					} else if !scoutSentRounds[rnd] {
						roastRounds[rnd] = true
						scoutSentRounds[rnd] = true
						fPath := fmt.Sprintf("f%s.txt", rnd)
						out = json.RawMessage(`{"findings":[{"claim":"bug in round ` + rnd + `","location":"` + fPath + `:1","paths":["` + fPath + `"],"category":"correctness","external":false,"evidence":"ev","kind":"ISSUE"}]}`)
					} else {
						out = json.RawMessage(`{"findings":[]}`)
					}
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit scout r%s: %v", rnd, err)
					}
				case strings.HasSuffix(in.State, "RoastDedupe"):
					out := json.RawMessage(`{"groups":[{"ids":[1],"suggestedSeverity":"Blocking","rank":1}]}`)
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit dedupe: %v", err)
					}
				case strings.HasSuffix(in.State, "RoastSeatJudge"):
					writeAllocatedVoteMD(t, in)
					var seat RoastSeat
					_ = json.Unmarshal([]byte(in.Inputs["FINDING_JSON"]), &seat)
					seenSeats[seat.Name] = true
					var out json.RawMessage
					// Disagreement in round 1 exercises the 3-judge refute seat; agree in rounds 2 & 3.
					if seat.Round == 1 {
						switch seat.Name {
						case "ground":
							out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"ground confirmed"}`)
						case "reproduce":
							out = json.RawMessage(`{"verdict":"REJECT","severity":"FYI","evidence":"reproduce rejected"}`)
						case "refute":
							out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"refute confirmed"}`)
						}
					} else {
						out = json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"confirmed"}`)
					}
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit seat: %v", err)
					}
				case strings.HasSuffix(in.State, "RoastReport"):
					var pkts []struct {
						Finding      RoastFinding    `json:"finding"`
						Votes        []RoastSeatVote `json:"votes"`
						DefaultRoute string          `json:"defaultRoute"`
						Severity     string          `json:"severity"`
					}
					_ = json.Unmarshal([]byte(in.Inputs["PACKETS_JSON"]), &pkts)
					var verdicts []RoastPanelVerdict
					itemsMap := map[string]RoastFinding{}
					for _, p := range pkts {
						itemsMap[p.Finding.ID] = p.Finding
						verdicts = append(verdicts, RoastPanelVerdict{Finding: p.Finding.ID, Confirmed: p.DefaultRoute == "confirmed", NotVerified: p.DefaultRoute == "unverified", Severity: p.Severity, Votes: p.Votes})
					}
					out, _ := json.Marshal(buildFallbackReport(verdicts, itemsMap, nil, nil, in.Inputs["SEAT_AGREEMENT"], false))
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit report: %v", err)
					}
				case in.State == "StepBack":
					out, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "fix cleanly"})
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit StepBack: %v", err)
					}
				case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
					out := json.RawMessage(`{"verdict":"pass","summary":"Verified end-to-end checks against GOAL; all outputs matched.","defects":[]}`)
					if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
						t.Fatalf("submit ProductCritique: %v", err)
					}
				}
			}
		}
	}

	if !ended || endOutcome != wf.Success {
		t.Fatalf("ended=%v outcome=%s, want Success", ended, endOutcome)
	}
	if len(roastRounds) != 2 || !roastRounds["1"] || !roastRounds["2"] {
		t.Errorf("ordinary roastRounds = %v, want exactly rounds 1, 2", roastRounds)
	}
	if finalScouts != 1 {
		t.Errorf("final delta scouts = %d, want 1", finalScouts)
	}
	if len(fixRoundsSeen) != 2 || !fixRoundsSeen["r1"] || !fixRoundsSeen["r2"] {
		t.Errorf("fixRoundsSeen = %v, want r1, r2", fixRoundsSeen)
	}
	if !seenSeats["ground"] || !seenSeats["reproduce"] || !seenSeats["refute"] {
		t.Errorf("seenSeats = %v, want full 3-judge panel (ground, reproduce, refute)", seenSeats)
	}

	rawAssess, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", AssessmentPath))
	if err != nil {
		t.Fatalf("read assessment.json: %v", err)
	}
	var decoded struct {
		Facts      ReadinessFacts      `json:"facts"`
		Assessment ReadinessAssessment `json:"assessment"`
	}
	if err := json.Unmarshal(rawAssess, &decoded); err != nil {
		t.Fatalf("decode assessment.json: %v", err)
	}
	if !decoded.Assessment.Ready || decoded.Assessment.Outcome != wf.Success {
		t.Errorf("assessment = %+v, want Ready=true Outcome=Success", decoded.Assessment)
	}
	if decoded.Facts.AddressedBlockingCount != 1 || decoded.Assessment.OpenBlockingCount != 0 {
		t.Errorf("Blocking counts: addressed=%d open=%d, want 1/0",
			decoded.Facts.AddressedBlockingCount, decoded.Assessment.OpenBlockingCount)
	}
}

func TestPhaseRoastAndDesignModeParamsAndInheritance(t *testing.T) {
	t.Parallel()

	// Parsing & defaults.
	if cfg, err := ParseDesignRoast(""); err != nil || cfg.Depth != DepthStandard || cfg.MaxRoastRounds != 1 || cfg.SkipJudging || !cfg.StepBack || !cfg.SingleJudge || cfg.Off {
		t.Errorf("ParseDesignRoast(\"\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseDesignRoast("off"); err != nil || cfg.Depth != DepthOff || !cfg.SkipJudging || cfg.StepBack || !cfg.Off {
		t.Errorf("ParseDesignRoast(\"off\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseDesignRoast("deep"); err != nil || cfg.Depth != DepthDeep || cfg.MaxRoastRounds != 2 || cfg.SkipJudging || !cfg.StepBack || cfg.SingleJudge || cfg.Off {
		t.Errorf("ParseDesignRoast(\"deep\") = (%+v, %v)", cfg, err)
	}
	if _, err := ParseDesignRoast("turbo"); err == nil {
		t.Error("ParseDesignRoast(turbo) expected error, got nil")
	}

	if cfg, err := ParseCodeRoast(""); err != nil || cfg.Depth != DepthQuick || cfg.MaxRoastRounds != 1 || !cfg.SkipJudging || cfg.StepBack || !cfg.SingleJudge || cfg.SingleScout || cfg.Off {
		t.Errorf("ParseCodeRoast(\"\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseCodeRoast("off"); err != nil || cfg.Depth != DepthOff || !cfg.SkipJudging || cfg.StepBack || !cfg.Off {
		t.Errorf("ParseCodeRoast(\"off\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseCodeRoast("quick"); err != nil || cfg.Depth != DepthQuick || cfg.MaxRoastRounds != 1 || !cfg.SkipJudging || cfg.StepBack || !cfg.SingleJudge || cfg.SingleScout {
		t.Errorf("ParseCodeRoast(\"quick\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseCodeRoast("standard"); err != nil || cfg.Depth != DepthStandard || cfg.MaxRoastRounds != 1 || cfg.SkipJudging || !cfg.StepBack || !cfg.SingleJudge || cfg.SingleScout {
		t.Errorf("ParseCodeRoast(\"standard\") = (%+v, %v)", cfg, err)
	}
	if cfg, err := ParseCodeRoast("deep"); err != nil || cfg.Depth != DepthDeep || cfg.MaxRoastRounds != 2 || cfg.SkipJudging || !cfg.StepBack || cfg.SingleJudge || cfg.SingleScout {
		t.Errorf("ParseCodeRoast(\"deep\") = (%+v, %v)", cfg, err)
	}
	if _, err := ParseCodeRoast("turbo"); err == nil {
		t.Error("ParseCodeRoast(turbo) expected error, got nil")
	}

	if _, err := ParseDepth("off"); err == nil {
		t.Error("ParseDepth(\"off\") expected error, got nil")
	}

	if dm, err := ParseDesignMode(""); err != nil || dm != DesignModeAutonomous {
		t.Errorf("ParseDesignMode(\"\") = (%q, %v)", dm, err)
	}
	if dm, err := ParseDesignMode("interactive"); err != nil || dm != DesignModeInteractive {
		t.Errorf("ParseDesignMode(\"interactive\") = (%q, %v)", dm, err)
	}
	if _, err := ParseDesignMode("manual"); err == nil {
		t.Error("ParseDesignMode(\"manual\") expected error, got nil")
	}

	// Registrations, defaults, depth shorthand inheritance, and preflight rejections.
	repo := preflightReadyRepo(t, "main")
	regs := map[string]*wf.Registration{}
	for _, r := range Registrations() {
		reg := r
		regs[reg.Def.Name()] = &reg
	}

	// Default resolution without depth.
	pAuto := map[string]string{"goal": "demo", "suite-command": "true", "skillVersion": "0.1.0"}
	if err := regs[EntrySuperAuto].ResolveRunParams(pAuto, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("superauto ResolveRunParams: %v", err)
	}
	if pAuto[DesignRoastParam] != string(DepthStandard) || pAuto[CodeRoastParam] != string(DepthQuick) {
		t.Errorf("superauto defaults: design-roast=%q code-roast=%q, want standard/quick", pAuto[DesignRoastParam], pAuto[CodeRoastParam])
	}

	// Depth shorthand sets unset phase(s); explicit phase param always wins.
	pInherit := map[string]string{"goal": "demo", "suite-command": "true", "skillVersion": "0.1.0", DepthParam: string(DepthDeep), CodeRoastParam: string(DepthOff)}
	if err := regs[EntrySuperAuto].ResolveRunParams(pInherit, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("superauto ResolveRunParams inherit: %v", err)
	}
	if pInherit[DesignRoastParam] != string(DepthDeep) || pInherit[CodeRoastParam] != string(DepthOff) {
		t.Errorf("superauto inherit: design-roast=%q code-roast=%q, want deep/off", pInherit[DesignRoastParam], pInherit[CodeRoastParam])
	}

	pCode := map[string]string{"epic": "e1", "suite-command": "true", "skillVersion": "0.1.0", DepthParam: string(DepthStandard)}
	if err := regs[EntrySuperCode].ResolveRunParams(pCode, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("supercode ResolveRunParams: %v", err)
	}
	if pCode[CodeRoastParam] != string(DepthStandard) {
		t.Errorf("supercode inherit: code-roast=%q, want standard", pCode[CodeRoastParam])
	}

	pDesign := map[string]string{"goal": "demo", "skillVersion": "0.1.0", DepthParam: string(DepthDeep)}
	if err := regs[EntrySuperDesign].ResolveRunParams(pDesign, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
		t.Fatalf("superdesign ResolveRunParams: %v", err)
	}
	if pDesign[DesignRoastParam] != string(DepthDeep) {
		t.Errorf("superdesign inherit: design-roast=%q, want deep", pDesign[DesignRoastParam])
	}

	// Preflight checks refuse malformed values.
	checkPreflight := func(entry, checkName, key, badVal string) {
		t.Helper()
		for _, c := range regs[entry].Preflight {
			if c.Name == checkName {
				if r := c.Run(wf.PreflightContext{Params: map[string]string{key: badVal}}); r == nil {
					t.Errorf("%s %s preflight accepted %q", entry, checkName, badVal)
				}
				return
			}
		}
		t.Errorf("%s missing preflight %q", entry, checkName)
	}
	checkPreflight(EntrySuperAuto, DesignRoastParam, DesignRoastParam, "bogus")
	checkPreflight(EntrySuperAuto, CodeRoastParam, CodeRoastParam, "bogus")
	checkPreflight(EntrySuperAuto, DesignModeParam, DesignModeParam, "bogus")
	checkPreflight(EntrySuperCode, CodeRoastParam, CodeRoastParam, "bogus")
	checkPreflight(EntrySuperDesign, DesignRoastParam, DesignRoastParam, "bogus")
	checkPreflight(EntrySuperDesign, DesignModeParam, DesignModeParam, "bogus")
}

func TestSuperAutoDefaultsAndRoastOffEndToEnd(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, tc := range []struct {
		name            string
		params          map[string]string
		wantDesignRoast bool
		wantCodeRoast   bool
		wantFinalScouts int
		wantSkipCode    bool
	}{
		{
			name:            "defaults_design_standard_code_quick",
			params:          map[string]string{},
			wantDesignRoast: true,
			wantCodeRoast:   true,
			wantFinalScouts: 1,
			wantSkipCode:    false,
		},
		{
			name:            "design_and_code_roast_off",
			params:          map[string]string{DesignRoastParam: string(DepthOff), CodeRoastParam: string(DepthOff)},
			wantDesignRoast: false,
			wantCodeRoast:   false,
			wantSkipCode:    true,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			repo := preflightReadyRepo(t, "main")
			reg := wf.NewAdapters()
			for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
				if err := reg.Register(rt); err != nil {
					t.Fatal(err)
				}
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			def := Definition()
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: repo,
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			params := map[string]string{
				"goal":          "Feature with roast toggles",
				"slug":          "roast-toggles",
				"base":          "main",
				"repo":          ".",
				"suite-command": "true",
				"build-command": "",
			}
			for k, v := range tc.params {
				params[k] = v
			}
			runID, err := x.Run(def, params, Options{Autonomous: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			var sawDesignRoast, sawCodeRoast, sawTaskWorker bool
			var finalScouts int
			var codeRoastRounds = map[string]bool{}
			var designSeats = map[string]bool{}
			var codeSeats = map[string]bool{}
			scoutSent := map[string]bool{}
			commitSeq := 0
			ended := false
			var endOutcome wf.Outcome

			for range 400 {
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
						if in.State == "DesignGate" {
							t.Fatalf("unexpected DesignGate offer in autonomous mode")
						}
						if err := x.Answer(runID, in.State, "coordinator"); err != nil {
							t.Fatalf("answer %s: %v", in.State, err)
						}
					case wf.InstructionAgent:
						switch {
						case in.State == "Design":
							wt := filepath.Join(repo, ".worktrees/super-auto/roast-toggles")
							specRel := "docs/superpowers/specs/roast-toggles/design.md"
							_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
							_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
							testGitCmd(t, wt, "add", specRel)
							testGitCmd(t, wt, "commit", "-q", "-m", "add spec")
							out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case in.State == "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						case in.State == "SpecOracle":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
								t.Fatalf("submit SpecOracle: %v", err)
							}
						case strings.HasSuffix(in.State, "TaskWorker"):
							sawTaskWorker = true
							wt := filepath.Join(repo, in.Inputs["WORKTREE"])
							commitSeq++
							file := strings.TrimSpace(in.Inputs["TASK_ID"]) + ".txt"
							_ = os.WriteFile(filepath.Join(wt, file), []byte(fmt.Sprintf("v%d\n", commitSeq)), 0o644)
							testGitCmd(t, wt, "add", file)
							testGitCmd(t, wt, "commit", "-q", "-m", fmt.Sprintf("commit %d", commitSeq))
							sha := testGitCmd(t, wt, "rev-parse", "HEAD")
							out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit TaskWorker: %v", err)
							}
						case strings.HasPrefix(in.Child, "FinalFixRoast#"):
							if strings.HasSuffix(in.State, "Explore") {
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
									t.Fatalf("submit final review explore: %v", err)
								}
								continue
							}
							if !strings.HasSuffix(in.State, "RoastScoutRun") || in.Inputs["LANE_NAME"] != "regression" {
								t.Fatalf("unexpected final review handout %s (lane %q)", in.State, in.Inputs["LANE_NAME"])
							}
							finalScouts++
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"findings":[]}`)}); err != nil {
								t.Fatalf("submit clean final regression scout: %v", err)
							}
						case strings.HasSuffix(in.State, "Explore"):
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: json.RawMessage(`{"loaded":true}`)}); err != nil {
								t.Fatalf("submit explore: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastScoutRun"):
							mode := string(ModeDesign)
							if sawTaskWorker {
								mode = string(ModePR)
							}
							rnd := strings.TrimSpace(in.Inputs["ROUND"])
							if mode == string(ModeDesign) {
								sawDesignRoast = true
							} else {
								sawCodeRoast = true
								codeRoastRounds[rnd] = true
							}
							key := mode + ":" + rnd
							var out json.RawMessage
							if !scoutSent[key] {
								scoutSent[key] = true
								out = json.RawMessage(`{"findings":[{"claim":"finding ` + key + `","location":"app.txt:1","paths":["app.txt"],"category":"correctness","external":false,"evidence":"ev","kind":"ISSUE"}]}`)
							} else {
								out = json.RawMessage(`{"findings":[]}`)
							}
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit scout: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastDedupe"):
							out := json.RawMessage(`{"groups":[{"ids":[1],"suggestedSeverity":"Blocking","rank":1}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit dedupe: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastSeatJudge"):
							writeAllocatedVoteMD(t, in)
							var seat RoastSeat
							_ = json.Unmarshal([]byte(in.Inputs["FINDING_JSON"]), &seat)
							if seat.Mode == ModeDesign {
								designSeats[seat.Name] = true
							} else {
								codeSeats[seat.Name] = true
							}
							out := json.RawMessage(`{"verdict":"CONFIRM","severity":"Blocking","evidence":"confirmed"}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit seat: %v", err)
							}
						case strings.HasSuffix(in.State, "RoastReport"):
							var pkts []struct {
								Finding      RoastFinding    `json:"finding"`
								Votes        []RoastSeatVote `json:"votes"`
								DefaultRoute string          `json:"defaultRoute"`
								Severity     string          `json:"severity"`
							}
							_ = json.Unmarshal([]byte(in.Inputs["PACKETS_JSON"]), &pkts)
							var verdicts []RoastPanelVerdict
							itemsMap := map[string]RoastFinding{}
							for _, p := range pkts {
								itemsMap[p.Finding.ID] = p.Finding
								verdicts = append(verdicts, RoastPanelVerdict{Finding: p.Finding.ID, Confirmed: p.DefaultRoute == "confirmed", NotVerified: p.DefaultRoute == "unverified", Severity: p.Severity, Votes: p.Votes})
							}
							out, _ := json.Marshal(buildFallbackReport(verdicts, itemsMap, nil, nil, in.Inputs["SEAT_AGREEMENT"], false))
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit report: %v", err)
							}
						case in.State == "DesignStepBack":
							out, _ := json.Marshal(designStepBackAdvice{Diagnosis: "root cause", Guidance: "revise spec"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit DesignStepBack: %v", err)
							}
						case in.State == "DesignRefine":
							out := json.RawMessage(`{"specPath":"docs/superpowers/specs/roast-toggles/design.md","summary":"refined","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit DesignRefine: %v", err)
							}
						case in.State == "StepBack":
							out, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "fix cleanly"})
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit StepBack: %v", err)
							}
						case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
							out := json.RawMessage(`{"verdict":"pass","summary":"Verified end-to-end checks against GOAL; all outputs matched.","defects":[]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit ProductCritique: %v", err)
							}
						}
					}
				}
			}

			if !ended || endOutcome != wf.Success {
				t.Fatalf("ended=%v outcome=%s, want Success", ended, endOutcome)
			}
			if sawDesignRoast != tc.wantDesignRoast || sawCodeRoast != tc.wantCodeRoast {
				t.Errorf("roasts ran: design=%v code=%v, want %v/%v", sawDesignRoast, sawCodeRoast, tc.wantDesignRoast, tc.wantCodeRoast)
			}
			if tc.wantDesignRoast && (len(designSeats) != 1 || !designSeats["ground"]) {
				t.Errorf("default design-roast seats = %v, want single-judge ground", designSeats)
			}
			if finalScouts != tc.wantFinalScouts {
				t.Errorf("final regression scouts = %d, want %d", finalScouts, tc.wantFinalScouts)
			}
			if tc.wantCodeRoast && (len(codeRoastRounds) != 1 || !codeRoastRounds["1"] || len(codeSeats) != 0) {
				t.Errorf("default code-roast rounds=%v seats=%v, want 1 round and zero judge seats (quick mode)", codeRoastRounds, codeSeats)
			}

			rawAssess, err := os.ReadFile(filepath.Join(stateDir, "runs", string(runID), "records", AssessmentPath))
			if err != nil {
				t.Fatalf("read assessment.json: %v", err)
			}
			var decoded struct {
				Facts      ReadinessFacts      `json:"facts"`
				Assessment ReadinessAssessment `json:"assessment"`
			}
			if err := json.Unmarshal(rawAssess, &decoded); err != nil {
				t.Fatalf("decode assessment.json: %v", err)
			}
			if decoded.Facts.SkipCodeRoast != tc.wantSkipCode {
				t.Errorf("Facts.SkipCodeRoast = %v, want %v", decoded.Facts.SkipCodeRoast, tc.wantSkipCode)
			}
			if !decoded.Assessment.Ready || !decoded.Assessment.Guards.ReviewedAncestor {
				t.Errorf("assessment = %+v, want Ready=true ReviewedAncestor=true", decoded.Assessment)
			}
		})
	}
}

func TestDesignGateInteractiveAndAutonomousFlows(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, entryTC := range []struct {
		name string
		def  *wf.Def
	}{
		{name: EntrySuperAuto, def: Definition()},
		{name: EntrySuperDesign, def: SuperDesign()},
	} {
		for _, tc := range []struct {
			name            string
			params          map[string]string
			opts            Options
			gateAnswers     []DesignGateAnswer
			wantGateCount   int
			wantRefineCount int
			wantTaskGraph   bool
			wantEndOutcome  wf.Outcome
		}{
			{
				name:           "interactive_approve",
				params:         map[string]string{DesignModeParam: string(DesignModeInteractive), DesignRoastParam: string(DepthOff), CodeRoastParam: string(DepthOff)},
				opts:           Options{Autonomous: true},
				gateAnswers:    []DesignGateAnswer{DesignGateApprove},
				wantGateCount:  1,
				wantTaskGraph:  entryTC.name == EntrySuperAuto,
				wantEndOutcome: wf.Success,
			},
			{
				name:            "interactive_revise_then_approve",
				params:          map[string]string{DesignModeParam: string(DesignModeInteractive), DesignRoastParam: string(DepthOff), CodeRoastParam: string(DepthOff)},
				opts:            Options{Autonomous: true},
				gateAnswers:     []DesignGateAnswer{DesignGateRevise, DesignGateApprove},
				wantGateCount:   2,
				wantRefineCount: 1,
				wantTaskGraph:   entryTC.name == EntrySuperAuto,
				wantEndOutcome:  wf.Success,
			},
			{
				name:           "interactive_abort",
				params:         map[string]string{DesignModeParam: string(DesignModeInteractive), DesignRoastParam: string(DepthOff), CodeRoastParam: string(DepthOff)},
				opts:           Options{Autonomous: true},
				gateAnswers:    []DesignGateAnswer{DesignGateAbort},
				wantGateCount:  1,
				wantTaskGraph:  false,
				wantEndOutcome: wf.Stopped,
			},
			{
				name:           "options_non_autonomous_triggers_gate",
				params:         map[string]string{DesignRoastParam: string(DepthOff), CodeRoastParam: string(DepthOff)},
				opts:           Options{Autonomous: false},
				gateAnswers:    []DesignGateAnswer{DesignGateApprove},
				wantGateCount:  1,
				wantTaskGraph:  entryTC.name == EntrySuperAuto,
				wantEndOutcome: wf.Success,
			},
			{
				name:           "autonomous_skips_gate",
				params:         map[string]string{DesignModeParam: string(DesignModeAutonomous), DesignRoastParam: string(DepthOff), CodeRoastParam: string(DepthOff)},
				opts:           Options{Autonomous: true},
				wantGateCount:  0,
				wantTaskGraph:  entryTC.name == EntrySuperAuto,
				wantEndOutcome: wf.Success,
			},
			{
				name:           "options_non_autonomous_triggers_gate_even_with_autonomous_param",
				params:         map[string]string{DesignModeParam: string(DesignModeAutonomous), DesignRoastParam: string(DepthOff), CodeRoastParam: string(DepthOff)},
				opts:           Options{Autonomous: false},
				gateAnswers:    []DesignGateAnswer{DesignGateApprove},
				wantGateCount:  1,
				wantTaskGraph:  entryTC.name == EntrySuperAuto,
				wantEndOutcome: wf.Success,
			},
		} {
			t.Run(entryTC.name+"_"+tc.name, func(t *testing.T) {
				repo := preflightReadyRepo(t, "main")
				reg := wf.NewAdapters()
				for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
					if err := reg.Register(rt); err != nil {
						t.Fatal(err)
					}
				}
				stateDir := filepath.Join(t.TempDir(), "state")
				x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
					Defs:      []*wf.Def{entryTC.def},
					Assets:    skillsRootDir(t),
					Harness:   "claude",
					Workspace: repo,
					RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
				})
				params := map[string]string{
					"goal":          "Interactive design gate test",
					"slug":          "dgate",
					"base":          "main",
					"repo":          ".",
					"suite-command": "true",
					"build-command": "",
				}
				for k, v := range tc.params {
					if entryTC.name == EntrySuperDesign && k == CodeRoastParam {
						continue
					}
					params[k] = v
				}
				if entryTC.name == EntrySuperDesign {
					delete(params, "suite-command")
					delete(params, "build-command")
				}
				runID, err := x.Run(entryTC.def, params, tc.opts)
				if err != nil {
					t.Fatalf("run: %v", err)
				}

				gateCount := 0
				refineCount := 0
				sawTaskWorker := false
				ended := false
				var endOutcome wf.Outcome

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
						switch in.Kind {
						case wf.InstructionHumanGate:
							if in.State == "DesignGate" {
								if gateCount >= len(tc.gateAnswers) {
									t.Fatalf("unexpected DesignGate visit %d", gateCount+1)
								}
								ans := tc.gateAnswers[gateCount]
								gateCount++
								if err := x.Answer(runID, in.State, string(ans)); err != nil {
									t.Fatalf("answer DesignGate: %v", err)
								}
							} else {
								if err := x.Answer(runID, in.State, "coordinator"); err != nil {
									t.Fatalf("answer %s: %v", in.State, err)
								}
							}
						case wf.InstructionAgent:
							switch {
							case in.State == "Design":
								wt := filepath.Join(repo, ".worktrees/super-auto/dgate")
								specRel := "docs/superpowers/specs/dgate/design.md"
								_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
								_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec\n"), 0o644)
								testGitCmd(t, wt, "add", specRel)
								testGitCmd(t, wt, "commit", "-q", "-m", "add spec")
								out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"initial","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit Design: %v", err)
								}
							case in.State == "DesignTrim":
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
									t.Fatalf("submit DesignTrim: %v", err)
								}
							case in.State == "SpecOracle":
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
									t.Fatalf("submit SpecOracle: %v", err)
								}
							case in.State == "DesignStepBack":
								out, _ := json.Marshal(designStepBackAdvice{Diagnosis: "root cause", Guidance: "revise spec"})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit DesignStepBack: %v", err)
								}
							case in.State == "DesignRefine":
								refineCount++
								out := json.RawMessage(`{"specPath":"docs/superpowers/specs/dgate/design.md","summary":"revised","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit DesignRefine: %v", err)
								}
							case strings.HasSuffix(in.State, "TaskWorker"):
								sawTaskWorker = true
								wt := filepath.Join(repo, in.Inputs["WORKTREE"])
								_ = os.WriteFile(filepath.Join(wt, "app.txt"), []byte("done\n"), 0o644)
								testGitCmd(t, wt, "add", "app.txt")
								testGitCmd(t, wt, "commit", "-q", "-m", "impl")
								sha := testGitCmd(t, wt, "rev-parse", "HEAD")
								out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit TaskWorker: %v", err)
								}
							case in.State == "StepBack":
								out, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "fix cleanly"})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit StepBack: %v", err)
								}
							case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
								out, _ := json.Marshal(ProductCritiqueOutput{
									Verdict: "pass",
									Summary: "Exercised built artifact end-to-end and verified output.",
									Defects: []ProductDefect{},
								})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit ProductCritique: %v", err)
								}
							}
						}
					}
				}

				if !ended || endOutcome != tc.wantEndOutcome {
					recs, _ := wf.ReadJournal(stateDir, runID)
					for _, r := range recs {
						if r.Kind == wf.JournalRefused || r.Kind == wf.JournalRunEnded || r.Kind == wf.JournalTransition || r.Kind == wf.JournalDegraded || r.Kind == wf.JournalChildSettled {
							t.Logf("rec: kind=%s state=%s data=%s", r.Kind, r.State, string(r.Data))
						}
					}
					t.Fatalf("ended=%v outcome=%s, want %s", ended, endOutcome, tc.wantEndOutcome)
				}
				if gateCount != tc.wantGateCount {
					t.Errorf("gateCount = %d, want %d", gateCount, tc.wantGateCount)
				}
				if refineCount != tc.wantRefineCount {
					t.Errorf("refineCount = %d, want %d", refineCount, tc.wantRefineCount)
				}
				if sawTaskWorker != tc.wantTaskGraph {
					t.Errorf("sawTaskWorker = %v, want %v", sawTaskWorker, tc.wantTaskGraph)
				}
			})
		}
	}
}

func TestDesignGateTwoConsecutiveRevisionsFeedbackAndBrief(t *testing.T) {
	t.Parallel()
	isolate(t)

	regs := map[string]*wf.Registration{}
	for _, r := range Registrations() {
		reg := r
		regs[reg.Def.Name()] = &reg
	}

	const feedbackA = "Feedback A: split API and tests into T2"
	const feedbackB = "Feedback B: rename to T3 final scope"

	for _, entryName := range []string{EntrySuperAuto, EntrySuperDesign} {
		for _, tc := range []struct {
			name           string
			secondFeedback string
		}{
			{name: "distinct_feedback_each_visit", secondFeedback: feedbackB},
			{name: "second_revise_without_fresh_feedback", secondFeedback: ""},
		} {
			t.Run(entryName+"_"+tc.name, func(t *testing.T) {
				regEntry := regs[entryName]
				repo := preflightReadyRepo(t, "main")
				adapters := wf.NewAdapters()
				for _, rt := range []wf.AdapterRuntime{fsx.Runtime(fsx.Config{}), shell.Runtime(shell.Config{}), git.Runtime(git.Config{})} {
					if err := adapters.Register(rt); err != nil {
						t.Fatal(err)
					}
				}
				stateDir := filepath.Join(t.TempDir(), "state")
				params := map[string]string{
					"goal":           "Two-revision interactive design",
					"slug":           "two-rev",
					"base":           "main",
					"repo":           ".",
					"skillVersion":   "0.1.0",
					DesignRoastParam: string(DepthOff),
					"suite-command":  "true",
				}
				if entryName == EntrySuperAuto {
					params[CodeRoastParam] = string(DepthOff)
				} else {
					delete(params, "suite-command")
				}
				if err := regEntry.ResolveRunParams(params, wf.RunContext{Workspace: repo, Assets: skillsRootDir(t), Now: time.Now().UTC()}); err != nil {
					t.Fatalf("ResolveRunParams: %v", err)
				}
				// Verify CLI param resolution sets design-mode=autonomous, yet Options{Autonomous: false}
				// still activates DesignGate via the OR rule.
				if params[DesignModeParam] != string(DesignModeAutonomous) {
					t.Fatalf("resolved design-mode = %q, want %q", params[DesignModeParam], DesignModeAutonomous)
				}

				x := wf.NewEngine(wf.FileJournal(stateDir), adapters, wf.EngineOptions{
					Defs:      []*wf.Def{regEntry.Def},
					Assets:    skillsRootDir(t),
					Harness:   "claude",
					Workspace: repo,
					RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
				})
				eng := x.(*wf.Engine)
				runID, err := x.Run(regEntry.Def, params, Options{Autonomous: false})
				if err != nil {
					t.Fatalf("run: %v", err)
				}

				recordsDir := filepath.Join(stateDir, "runs", string(runID), "records")

				gateVisits := 0
				refineVisits := 0
				var seenTasks []string
				ended := false
				var endOutcome wf.Outcome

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
						switch in.Kind {
						case wf.InstructionHumanGate:
							if in.State != "DesignGate" {
								if err := x.Answer(runID, in.State, "coordinator"); err != nil {
									t.Fatalf("answer %s: %v", in.State, err)
								}
								continue
							}
							gateVisits++
							visitBrief := filepath.Join(recordsDir, fmt.Sprintf("design-gate-%d.md", gateVisits))
							visitFeedbackName := fmt.Sprintf("design-feedback-%d.md", gateVisits)
							visitFeedback := filepath.Join(recordsDir, visitFeedbackName)
							if !strings.Contains(in.Prompt, "Presents design-gate-brief: "+visitBrief) {
								t.Errorf("DesignGate visit %d prompt missing Presents path %s:\n%s", gateVisits, visitBrief, in.Prompt)
							}
							briefBytes, err := os.ReadFile(visitBrief)
							if err != nil {
								t.Fatalf("DesignGate visit %d: read %s: %v", gateVisits, visitBrief, err)
							}
							brief := string(briefBytes)
							if !strings.Contains(brief, visitFeedbackName) {
								t.Errorf("DesignGate visit %d brief missing sibling feedback filename %s:\n%s", gateVisits, visitFeedbackName, brief)
							}
							var briefSpecRel string
							for _, line := range strings.Split(brief, "\n") {
								if after, ok := strings.CutPrefix(line, "- Spec: `"); ok {
									briefSpecRel = strings.TrimSuffix(after, "`")
									break
								}
							}
							if !strings.HasPrefix(briefSpecRel, ".worktrees/super-auto/two-rev/") {
								t.Errorf("DesignGate visit %d brief Spec path %q is not workspace-relative into integration worktree", gateVisits, briefSpecRel)
							} else {
								gotSpec, err := os.ReadFile(filepath.Join(repo, briefSpecRel))
								wantSpec := fmt.Sprintf("# Spec v%d\n", gateVisits)
								if err != nil || string(gotSpec) != wantSpec {
									t.Errorf("DesignGate visit %d: ReadFile(%s) = (%q, %v), want %q", gateVisits, briefSpecRel, string(gotSpec), err, wantSpec)
								}
							}
							switch gateVisits {
							case 1:
								if !strings.Contains(brief, "plan-v1") || !strings.Contains(brief, "`T1`") {
									t.Errorf("visit 1 brief missing plan-v1 / T1:\n%s", brief)
								}
								if err := os.WriteFile(visitFeedback, []byte(feedbackA+"\n"), 0o644); err != nil {
									t.Fatal(err)
								}
								if err := x.Answer(runID, in.State, string(DesignGateRevise)); err != nil {
									t.Fatalf("answer revise 1: %v", err)
								}
							case 2:
								if !strings.Contains(brief, "plan-v2") || !strings.Contains(brief, "`T2`") {
									t.Errorf("visit 2 brief missing updated plan-v2 / T2:\n%s", brief)
								}
								if tc.secondFeedback != "" {
									if err := os.WriteFile(visitFeedback, []byte(tc.secondFeedback+"\n"), 0o644); err != nil {
										t.Fatal(err)
									}
								}
								if err := x.Answer(runID, in.State, string(DesignGateRevise)); err != nil {
									t.Fatalf("answer revise 2: %v", err)
								}
							case 3:
								if !strings.Contains(brief, "plan-v3") || !strings.Contains(brief, "`T3`") {
									t.Errorf("visit 3 brief missing updated plan-v3 / T3:\n%s", brief)
								}
								if err := x.Answer(runID, in.State, string(DesignGateApprove)); err != nil {
									t.Fatalf("answer approve: %v", err)
								}
							default:
								t.Fatalf("unexpected DesignGate visit %d", gateVisits)
							}
						case wf.InstructionAgent:
							switch {
							case in.State == "Design":
								wt := filepath.Join(repo, ".worktrees/super-auto/two-rev")
								specRel := "docs/superpowers/specs/two-rev/design.md"
								_ = os.MkdirAll(filepath.Dir(filepath.Join(wt, specRel)), 0o755)
								_ = os.WriteFile(filepath.Join(wt, specRel), []byte("# Spec v1\n"), 0o644)
								testGitCmd(t, wt, "add", specRel)
								testGitCmd(t, wt, "commit", "-q", "-m", "add spec v1")
								out := json.RawMessage(`{"specPath":"` + specRel + `","summary":"plan-v1","tasks":[{"id":"T1","title":"initial task","goal":"g1","paths":["app.txt"]}]}`)
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit Design: %v", err)
								}
							case in.State == "DesignTrim":
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
									t.Fatalf("submit DesignTrim: %v", err)
								}
							case in.State == "SpecOracle":
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughSpecOracle(t, in)}); err != nil {
									t.Fatalf("submit SpecOracle: %v", err)
								}
							case in.State == "DesignStepBack":
								out, _ := json.Marshal(designStepBackAdvice{Diagnosis: "root cause", Guidance: "revise spec"})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit DesignStepBack: %v", err)
								}
							case in.State == "DesignRefine":
								refineVisits++
								pf, err := eng.PromptFetch(runID, in.Name, in.Claim)
								if err != nil {
									t.Fatalf("PromptFetch DesignRefine #%d: %v", refineVisits, err)
								}
								switch refineVisits {
								case 1:
									if !strings.Contains(pf.Prompt, "plan-v1") || !strings.Contains(pf.Inputs["PRIOR_PLAN"], "plan-v1") {
										t.Errorf("DesignRefine #1 missing plan-v1 PRIOR_PLAN:\n%s", pf.Inputs["PRIOR_PLAN"])
									}
									if !strings.Contains(pf.Prompt, feedbackA) || strings.TrimSpace(pf.Inputs["DESIGN_FEEDBACK"]) != feedbackA {
										t.Errorf("DesignRefine #1 missing feedback A: input=%q", pf.Inputs["DESIGN_FEEDBACK"])
									}
									wt := filepath.Join(repo, ".worktrees/super-auto/two-rev")
									specV2 := "docs/superpowers/specs/two-rev/design-v2.md"
									_ = os.WriteFile(filepath.Join(wt, specV2), []byte("# Spec v2\n"), 0o644)
									testGitCmd(t, wt, "add", specV2)
									testGitCmd(t, wt, "commit", "-q", "-m", "add spec v2")
									out := json.RawMessage(`{"specPath":"` + specV2 + `","summary":"plan-v2","tasks":[{"id":"T1","title":"core","goal":"g1","paths":["app.txt"]},{"id":"T2","title":"api tests","goal":"g2","paths":["api_test.go"]}]}`)
									if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
										t.Fatalf("submit DesignRefine #1: %v", err)
									}
								case 2:
									if !strings.Contains(pf.Prompt, "plan-v2") || !strings.Contains(pf.Inputs["PRIOR_PLAN"], "plan-v2") || strings.Contains(pf.Inputs["PRIOR_PLAN"], "plan-v1") {
										t.Errorf("DesignRefine #2 should see plan-v2 (not stale plan-v1) as PRIOR_PLAN:\n%s", pf.Inputs["PRIOR_PLAN"])
									}
									if tc.secondFeedback == "" {
										if strings.TrimSpace(pf.Inputs["DESIGN_FEEDBACK"]) != "" || strings.Contains(pf.Prompt, feedbackA) {
											t.Errorf("DesignRefine #2 should have empty DESIGN_FEEDBACK without repeating feedback A: input=%q", pf.Inputs["DESIGN_FEEDBACK"])
										}
									} else if !strings.Contains(pf.Prompt, tc.secondFeedback) || strings.TrimSpace(pf.Inputs["DESIGN_FEEDBACK"]) != tc.secondFeedback {
										t.Errorf("DesignRefine #2 missing feedback B: input=%q", pf.Inputs["DESIGN_FEEDBACK"])
									}
									wt := filepath.Join(repo, ".worktrees/super-auto/two-rev")
									specV3 := "docs/superpowers/specs/two-rev/design-v3.md"
									_ = os.WriteFile(filepath.Join(wt, specV3), []byte("# Spec v3\n"), 0o644)
									testGitCmd(t, wt, "add", specV3)
									testGitCmd(t, wt, "commit", "-q", "-m", "add spec v3")
									out := json.RawMessage(`{"specPath":"` + specV3 + `","summary":"plan-v3","tasks":[{"id":"T3","title":"final scoped task","goal":"g3","paths":["app.txt"]}]}`)
									if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
										t.Fatalf("submit DesignRefine #2: %v", err)
									}
								default:
									t.Fatalf("unexpected DesignRefine visit %d", refineVisits)
								}
							case strings.HasSuffix(in.State, "TaskWorker"):
								seenTasks = append(seenTasks, strings.TrimSpace(in.Inputs["TASK_ID"]))
								wt := filepath.Join(repo, in.Inputs["WORKTREE"])
								_ = os.WriteFile(filepath.Join(wt, "app.txt"), []byte("done\n"), 0o644)
								testGitCmd(t, wt, "add", "app.txt")
								testGitCmd(t, wt, "commit", "-q", "-m", "impl")
								sha := testGitCmd(t, wt, "rev-parse", "HEAD")
								out, _ := json.Marshal(TaskWorkerOutput{Head: sha, TestsPassed: true, Summary: "done"})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit TaskWorker: %v", err)
								}
							case in.State == "StepBack":
								out, _ := json.Marshal(stepBackAdvice{Diagnosis: "root cause", Guidance: "fix cleanly"})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit StepBack: %v", err)
								}
							case strings.HasSuffix(in.State, "ProductCritique") || in.State == "ProductCritiqueVerify":
								out, _ := json.Marshal(ProductCritiqueOutput{
									Verdict: "pass",
									Summary: "Exercised built artifact end-to-end and verified output.",
									Defects: []ProductDefect{},
								})
								if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
									t.Fatalf("submit ProductCritique: %v", err)
								}
							}
						}
					}
				}

				if !ended || endOutcome != wf.Success {
					t.Fatalf("ended=%v outcome=%s, want Success", ended, endOutcome)
				}
				if gateVisits != 3 || refineVisits != 2 {
					t.Errorf("visits: gate=%d refine=%d, want 3/2", gateVisits, refineVisits)
				}
				if entryName == EntrySuperAuto && !slices.Equal(seenTasks, []string{"T3"}) {
					t.Errorf("TaskGraph executed %v, want [T3] from plan-v3", seenTasks)
				}
			})
		}
	}
}

func TestDesignGateBriefWriteFailureStopsAtStopHard(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, entryTC := range []struct {
		name string
		def  *wf.Def
	}{
		{name: EntrySuperAuto, def: Definition()},
		{name: EntrySuperDesign, def: SuperDesign()},
	} {
		t.Run(entryTC.name, func(t *testing.T) {
			w := wftest.NewWorld()
			wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "1111111111111111111111111111111111111111")
			wftest.Set(w, git.WorktreeList("."), []git.Worktree{})
			wftest.FailApply(w, "shell", "run", "read-only records dir")

			reg := wf.NewAdapters()
			if err := reg.Register(w); err != nil {
				t.Fatal(err)
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{entryTC.def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: t.TempDir(),
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			params := map[string]string{
				"goal":           "Fail brief write",
				"slug":           "brief-fail",
				"base":           "main",
				"repo":           ".",
				DesignModeParam:  string(DesignModeInteractive),
				DesignRoastParam: string(DepthOff),
				CodeRoastParam:   string(DepthOff),
				"suite-command":  "true",
			}
			if entryTC.name == EntrySuperDesign {
				delete(params, CodeRoastParam)
				delete(params, "suite-command")
			}
			runID, err := x.Run(entryTC.def, params, Options{Autonomous: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			var offeredGate bool
			var endOutcome wf.Outcome
			var endTerminal string
			var ended bool

			for range 40 {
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
					endTerminal = ins[0].State
					break
				}
				for _, in := range ins {
					switch in.Kind {
					case wf.InstructionHumanGate:
						if in.State == "DesignGate" {
							offeredGate = true
						}
					case wf.InstructionAgent:
						switch in.State {
						case "Design":
							out := json.RawMessage(`{"specPath":"docs/superpowers/specs/brief-fail/design.md","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						}
					}
				}
			}

			if offeredGate {
				t.Fatalf("DesignGate must not be offered when design-gate-brief write fails")
			}
			if !ended || endOutcome != wf.Stopped || endTerminal != "StopHard" {
				t.Fatalf("ended=%v outcome=%s terminal=%s, want Stopped at StopHard", ended, endOutcome, endTerminal)
			}
		})
	}
}

func TestDesignGateFeedbackReadFailureStopsAtStopHard(t *testing.T) {
	t.Parallel()
	isolate(t)

	for _, entryTC := range []struct {
		name string
		def  *wf.Def
	}{
		{name: EntrySuperAuto, def: Definition()},
		{name: EntrySuperDesign, def: SuperDesign()},
	} {
		t.Run(entryTC.name, func(t *testing.T) {
			w := wftest.NewWorld()
			wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "1111111111111111111111111111111111111111")
			wftest.Set(w, git.WorktreeList("."), []git.Worktree{})
			wftest.Exit(w, 1, "bash", "-c", `if [ -f "$1" ]; then cat "$1"; fi`)

			reg := wf.NewAdapters()
			if err := reg.Register(w); err != nil {
				t.Fatal(err)
			}
			stateDir := filepath.Join(t.TempDir(), "state")
			x := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
				Defs:      []*wf.Def{entryTC.def},
				Assets:    skillsRootDir(t),
				Harness:   "claude",
				Workspace: t.TempDir(),
				RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
			})
			params := map[string]string{
				"goal":           "Fail feedback read",
				"slug":           "fb-fail",
				"base":           "main",
				"repo":           ".",
				DesignModeParam:  string(DesignModeInteractive),
				DesignRoastParam: string(DepthOff),
				CodeRoastParam:   string(DepthOff),
				"suite-command":  "true",
			}
			if entryTC.name == EntrySuperDesign {
				delete(params, CodeRoastParam)
				delete(params, "suite-command")
			}
			runID, err := x.Run(entryTC.def, params, Options{Autonomous: true})
			if err != nil {
				t.Fatalf("run: %v", err)
			}

			var sawDesignRefine bool
			var endOutcome wf.Outcome
			var endTerminal string
			var ended bool

			for range 40 {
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
					endTerminal = ins[0].State
					break
				}
				for _, in := range ins {
					switch in.Kind {
					case wf.InstructionHumanGate:
						if in.State == "DesignGate" {
							if err := x.Answer(runID, in.State, string(DesignGateRevise)); err != nil {
								t.Fatalf("answer revise: %v", err)
							}
						}
					case wf.InstructionAgent:
						switch in.State {
						case "Design":
							out := json.RawMessage(`{"specPath":"docs/superpowers/specs/fb-fail/design.md","summary":"spec","tasks":[{"id":"T1","title":"impl","goal":"g","paths":["app.txt"]}]}`)
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: out}); err != nil {
								t.Fatalf("submit Design: %v", err)
							}
						case "DesignTrim":
							if _, err := x.Submit(runID, wf.Submission{Token: in.Token, Output: passThroughDesignTrim(t, in)}); err != nil {
								t.Fatalf("submit DesignTrim: %v", err)
							}
						case "DesignRefine":
							sawDesignRefine = true
						}
					}
				}
			}

			if sawDesignRefine {
				t.Fatalf("DesignRefine must not run when read-design-feedback exits nonzero")
			}
			if !ended || endOutcome != wf.Stopped || endTerminal != "StopHard" {
				t.Fatalf("ended=%v outcome=%s terminal=%s, want Stopped at StopHard", ended, endOutcome, endTerminal)
			}
		})
	}
}
