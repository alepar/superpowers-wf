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

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func canonicalTestLabels(labels ...string) []string {
	if len(labels) == 0 {
		return nil
	}
	out := slices.Clone(labels)
	slices.Sort(out)
	return slices.Clip(slices.Compact(out))
}

func collectAgentEffectiveLabels(v wf.DefView) map[string][]string {
	out := map[string][]string{}
	var walk func(def wf.DefView, prefix string, inherited []string)
	walk = func(def wf.DefView, prefix string, inherited []string) {
		defLabels := append(slices.Clone(inherited), def.Labels...)
		childrenByName := make(map[string]wf.DefView, len(def.Children))
		for _, ch := range def.Children {
			childrenByName[ch.Name] = ch
		}
		for _, sv := range def.States {
			statePath := prefix + "/" + sv.Name
			stateLabels := append(slices.Clone(defLabels), sv.Labels...)
			switch sv.Kind {
			case "agent":
				out[statePath] = canonicalTestLabels(stateLabels...)
			case "sub", "map":
				if ch, ok := childrenByName[sv.Child]; ok {
					walk(ch, statePath, stateLabels)
				}
			case "spawn_graph":
				for tmpl, childName := range sv.Templates {
					if ch, ok := childrenByName[childName]; ok {
						walk(ch, statePath+"/"+tmpl, stateLabels)
					}
				}
			}
		}
	}
	walk(v, v.Name, nil)
	return out
}

func TestUsageLabelsLintAndEffectiveIntersections(t *testing.T) {
	t.Parallel()

	entries := []struct {
		name string
		def  *wf.Def
		want map[string][]string
	}{
		{
			name: EntrySuperAuto,
			def:  Definition(),
			want: map[string][]string{
				"superauto/ResearchTriage":                                                                    {"design", "research"},
				"superauto/ResearchGraph/research-doc/ResearchDocWorker":                                      {"design", "research"},
				"superauto/ResearchGraph/research-spike/SpikeWorker":                                          {"design", "research"},
				"superauto/Design":                                                                            {"design"},
				"superauto/DesignTrim":                                                                        {"design"},
				"superauto/DesignStepBack":                                                                    {"roast", "roast-design"},
				"superauto/DesignRefine":                                                                      {"design"},
				"superauto/DesignRoast/RoastExplore":                                                          {"explore", "roast", "roast-design"},
				"superauto/DesignRoast/RoastScouts/RoastScoutRun":                                             {"roast", "roast-design", "scout"},
				"superauto/DesignRoast/RoastScouts/RoastScoutRunOther":                                        {"roast", "roast-design", "scout"},
				"superauto/DesignRoast/RoastDedupe":                                                           {"dedupe", "roast", "roast-design"},
				"superauto/DesignRoast/RoastJudgeExplore":                                                     {"explore", "roast", "roast-design"},
				"superauto/DesignRoast/RoastPanels/judge-seat/RoastSeatJudge":                                 {"judge", "roast", "roast-design"},
				"superauto/DesignRoast/RoastPanels/identity-judge/RoastIdentityJudge":                         {"judge", "roast", "roast-design"},
				"superauto/DesignRoastResearch/RoastExplore":                                                  {"explore", "roast", "roast-design"},
				"superauto/DesignRoastResearch/RoastScouts/RoastScoutRun":                                     {"roast", "roast-design", "scout"},
				"superauto/DesignRoastResearch/RoastScouts/RoastScoutRunOther":                                {"roast", "roast-design", "scout"},
				"superauto/DesignRoastResearch/RoastDedupe":                                                   {"dedupe", "roast", "roast-design"},
				"superauto/DesignRoastResearch/RoastJudgeExplore":                                             {"explore", "roast", "roast-design"},
				"superauto/DesignRoastResearch/RoastPanels/judge-seat/RoastSeatJudge":                         {"judge", "roast", "roast-design"},
				"superauto/DesignRoastResearch/RoastPanels/identity-judge/RoastIdentityJudge":                 {"judge", "roast", "roast-design"},
				"superauto/ContractTask/TaskWorker":                                                           {"code"},
				"superauto/ContractTask/TaskRecover":                                                          {"code"},
				"superauto/ContractLand/RebaseFix":                                                            {"code"},
				"superauto/SpecOracle":                                                                        {"code", "oracle"},
				"superauto/SpecExplore":                                                                       {"code", "explore"},
				"superauto/TaskGraph/task-worker/TaskWorker":                                                  {"code"},
				"superauto/TaskGraph/task-worker/TaskRecover":                                                 {"code"},
				"superauto/TaskGraph/task-worker-forked/TaskWorker":                                           {"code"},
				"superauto/TaskGraph/task-worker-forked/TaskRecover":                                          {"code"},
				"superauto/TaskGraph/land-task/RebaseFix":                                                     {"code"},
				"superauto/PostTaskEval/spec-oracle-eval/SpecOracleAdjudicate":                                {"code", "oracle"},
				"superauto/PostTaskEval/product-critique/ProductCritique":                                     {"critique"},
				"superauto/PostTaskEval/test-diff-audit/TestDiffAudit":                                        {"roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastExplore":                                    {"explore", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastScouts/RoastScoutRun":                       {"roast", "roast-code", "scout"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastScouts/RoastScoutRunOther":                  {"roast", "roast-code", "scout"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastDedupe":                                     {"dedupe", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastJudgeExplore":                               {"explore", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastPanels/judge-seat/RoastSeatJudge":           {"judge", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastPanels/judge-seat-pr/RoastSeatJudge":        {"judge", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastPanels/judge-cluster/RoastJudgeFileExplore": {"explore", "judge", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastPanels/judge-cluster/RoastClusterPanels/judge-seat-clustered/RoastSeatJudge": {"judge", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastPanels/judge-cluster/RoastClusterPanels/identity-judge/RoastIdentityJudge":   {"judge", "roast", "roast-code"},
				"superauto/PostTaskEval/roast-code/RoastCode/RoastPanels/identity-judge/RoastIdentityJudge":                                    {"judge", "roast", "roast-code"},
				"superauto/ProductCritiqueVerify":                                                                      {"critique"},
				"superauto/RoastCode/RoastExplore":                                                                     {"explore", "roast", "roast-code"},
				"superauto/RoastCode/RoastScouts/RoastScoutRun":                                                        {"roast", "roast-code", "scout"},
				"superauto/RoastCode/RoastScouts/RoastScoutRunOther":                                                   {"roast", "roast-code", "scout"},
				"superauto/RoastCode/RoastDedupe":                                                                      {"dedupe", "roast", "roast-code"},
				"superauto/RoastCode/RoastJudgeExplore":                                                                {"explore", "roast", "roast-code"},
				"superauto/RoastCode/RoastPanels/judge-seat/RoastSeatJudge":                                            {"judge", "roast", "roast-code"},
				"superauto/RoastCode/RoastPanels/judge-seat-pr/RoastSeatJudge":                                         {"judge", "roast", "roast-code"},
				"superauto/RoastCode/RoastPanels/judge-cluster/RoastJudgeFileExplore":                                  {"explore", "judge", "roast", "roast-code"},
				"superauto/RoastCode/RoastPanels/judge-cluster/RoastClusterPanels/judge-seat-clustered/RoastSeatJudge": {"judge", "roast", "roast-code"},
				"superauto/RoastCode/RoastPanels/judge-cluster/RoastClusterPanels/identity-judge/RoastIdentityJudge":   {"judge", "roast", "roast-code"},
				"superauto/RoastCode/RoastPanels/identity-judge/RoastIdentityJudge":                                    {"judge", "roast", "roast-code"},
				"superauto/StepBack":                                                    {"code"},
				"superauto/FixTasks/task-worker/TaskWorker":                             {"code"},
				"superauto/FixTasks/task-worker/TaskRecover":                            {"code"},
				"superauto/FixTasks/land-task/RebaseFix":                                {"code"},
				"superauto/DeclineJudge/DeclineJudgeRun":                                {"judge", "roast", "roast-code"},
				"superauto/FinalFixRoast/RoastExplore":                                  {"explore", "roast", "roast-code"},
				"superauto/FinalFixRoast/RoastScouts/RoastScoutRun":                     {"roast", "roast-code", "scout"},
				"superauto/FinalFixRoast/RoastScouts/RoastScoutRunOther":                {"roast", "roast-code", "scout"},
				"superauto/FinalFixRoast/RoastDedupe":                                   {"dedupe", "roast", "roast-code"},
				"superauto/FinalFixRoast/RoastJudgeExplore":                             {"explore", "roast", "roast-code"},
				"superauto/FinalFixRoast/RoastPanels/judge-seat/RoastSeatJudge":         {"judge", "roast", "roast-code"},
				"superauto/FinalFixRoast/RoastPanels/judge-seat-pr/RoastSeatJudge":      {"judge", "roast", "roast-code"},
				"superauto/FinalFixRoast/RoastPanels/identity-judge/RoastIdentityJudge": {"judge", "roast", "roast-code"},
				"superauto/VerifyRecover":                                               {"code", "verify"},
			},
		},
		{
			name: EntrySuperDesign,
			def:  SuperDesign(),
			want: map[string][]string{
				"superdesign/ResearchTriage":                                                    {"design", "research"},
				"superdesign/ResearchGraph/research-doc/ResearchDocWorker":                      {"design", "research"},
				"superdesign/ResearchGraph/research-spike/SpikeWorker":                          {"design", "research"},
				"superdesign/Design":                                                            {"design"},
				"superdesign/DesignTrim":                                                        {"design"},
				"superdesign/DesignStepBack":                                                    {"roast", "roast-design"},
				"superdesign/DesignRefine":                                                      {"design"},
				"superdesign/DesignRoast/RoastScouts/RoastScoutRun":                             {"roast", "roast-design", "scout"},
				"superdesign/DesignRoast/RoastPanels/judge-seat/RoastSeatJudge":                 {"judge", "roast", "roast-design"},
				"superdesign/DesignRoastResearch/RoastScouts/RoastScoutRun":                     {"roast", "roast-design", "scout"},
				"superdesign/DesignRoastResearch/RoastPanels/judge-seat/RoastSeatJudge":         {"judge", "roast", "roast-design"},
				"superdesign/DesignRoastResearch/RoastPanels/identity-judge/RoastIdentityJudge": {"judge", "roast", "roast-design"},
				"superdesign/DesignRoastResearch/RoastDedupe":                                   {"dedupe", "roast", "roast-design"},
				"superdesign/DesignRoastResearch/RoastJudgeExplore":                             {"explore", "roast", "roast-design"},
			},
		},
		{
			name: EntrySuperCode,
			def:  SuperCode(),
			want: map[string][]string{
				"supercode/DesignStepBack":                                                             {"roast", "roast-design"},
				"supercode/ContractTask/TaskWorker":                                                    {"code"},
				"supercode/ContractTask/TaskRecover":                                                   {"code"},
				"supercode/ContractLand/RebaseFix":                                                     {"code"},
				"supercode/SpecOracle":                                                                 {"code", "oracle"},
				"supercode/SpecExplore":                                                                {"code", "explore"},
				"supercode/TaskGraph/task-worker/TaskWorker":                                           {"code"},
				"supercode/TaskGraph/task-worker/TaskRecover":                                          {"code"},
				"supercode/TaskGraph/task-worker-forked/TaskWorker":                                    {"code"},
				"supercode/TaskGraph/task-worker-forked/TaskRecover":                                   {"code"},
				"supercode/TaskGraph/land-task/RebaseFix":                                              {"code"},
				"supercode/PostTaskEval/spec-oracle-eval/SpecOracleAdjudicate":                         {"code", "oracle"},
				"supercode/PostTaskEval/product-critique/ProductCritique":                              {"critique"},
				"supercode/PostTaskEval/test-diff-audit/TestDiffAudit":                                 {"roast", "roast-code"},
				"supercode/PostTaskEval/roast-code/RoastCode/RoastScouts/RoastScoutRun":                {"roast", "roast-code", "scout"},
				"supercode/PostTaskEval/roast-code/RoastCode/RoastPanels/judge-seat-pr/RoastSeatJudge": {"judge", "roast", "roast-code"},
				"supercode/ProductCritiqueVerify":                                                      {"critique"},
				"supercode/RoastCode/RoastScouts/RoastScoutRun":                                        {"roast", "roast-code", "scout"},
				"supercode/RoastCode/RoastJudgeExplore":                                                {"explore", "roast", "roast-code"},
				"supercode/RoastCode/RoastPanels/judge-seat/RoastSeatJudge":                            {"judge", "roast", "roast-code"},
				"supercode/RoastCode/RoastPanels/judge-seat-pr/RoastSeatJudge":                         {"judge", "roast", "roast-code"},
				"supercode/StepBack":                                                                   {"code"},
				"supercode/FixTasks/task-worker/TaskWorker":                                            {"code"},
				"supercode/DeclineJudge/DeclineJudgeRun":                                               {"judge", "roast", "roast-code"},
				"supercode/FinalFixRoast/RoastPanels/judge-seat/RoastSeatJudge":                        {"judge", "roast", "roast-code"},
				"supercode/FinalFixRoast/RoastPanels/judge-seat-pr/RoastSeatJudge":                     {"judge", "roast", "roast-code"},
				"supercode/VerifyRecover":                                                              {"code", "verify"},
			},
		},
		{
			name: EntrySuperRoast,
			def:  SuperRoast(),
			want: map[string][]string{
				"superroast/RoastRun/RoastExplore":                                                                     {"explore", "roast"},
				"superroast/RoastRun/RoastScouts/RoastScoutRun":                                                        {"roast", "scout"},
				"superroast/RoastRun/RoastScouts/RoastScoutRunOther":                                                   {"roast", "scout"},
				"superroast/RoastRun/RoastDedupe":                                                                      {"dedupe", "roast"},
				"superroast/RoastRun/RoastJudgeExplore":                                                                {"explore", "roast"},
				"superroast/RoastRun/RoastPanels/judge-seat/RoastSeatJudge":                                            {"judge", "roast"},
				"superroast/RoastRun/RoastPanels/judge-seat-pr/RoastSeatJudge":                                         {"judge", "roast"},
				"superroast/RoastRun/RoastPanels/judge-cluster/RoastJudgeFileExplore":                                  {"explore", "judge", "roast"},
				"superroast/RoastRun/RoastPanels/judge-cluster/RoastClusterPanels/judge-seat-clustered/RoastSeatJudge": {"judge", "roast"},
				"superroast/RoastRun/RoastPanels/judge-cluster/RoastClusterPanels/identity-judge/RoastIdentityJudge":   {"judge", "roast"},
				"superroast/RoastRun/RoastPanels/identity-judge/RoastIdentityJudge":                                    {"judge", "roast"},
			},
		},
	}

	for _, tc := range entries {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			if errs := tc.def.Lint(); len(errs) > 0 {
				t.Fatalf("%s Def.Lint() errors: %v", tc.name, errs)
			}
			got := collectAgentEffectiveLabels(wf.Inspect(tc.def))
			if len(got) == 0 {
				t.Fatalf("%s inspected zero agent states", tc.name)
			}
			for path, labels := range got {
				if len(labels) == 0 {
					t.Errorf("%s agent state %s has empty effective labels", tc.name, path)
				}
			}
			for path, wantLabels := range tc.want {
				actual, ok := got[path]
				if !ok {
					t.Errorf("%s missing expected agent path %s", tc.name, path)
					continue
				}
				if !slices.Equal(actual, wantLabels) {
					t.Errorf("%s %s effective labels = %v, want %v", tc.name, path, actual, wantLabels)
				}
			}
		})
	}
}

func writeTestPiTranscript(t *testing.T, path string, inTok, outTok, crTok, cwTok, reasonTok int, cost float64) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	entry := map[string]any{
		"type": "message",
		"message": map[string]any{
			"role":          "assistant",
			"responseModel": "claude-opus-4-6",
			"usage": map[string]any{
				"input":      inTok,
				"output":     outTok,
				"cacheRead":  crTok,
				"cacheWrite": cwTok,
				"reasoning":  reasonTok,
				"cost":       map[string]any{"total": cost},
			},
		},
	}
	raw, err := json.Marshal(entry)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, append(raw, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestUsageLabelsOfflineSummaryAndRender(t *testing.T) {
	t.Parallel()
	isolate(t)

	w := wftest.NewWorld()
	wftest.Set(w, git.RevParse(".", "HEAD"), "1111111111111111111111111111111111111111")
	wftest.Set(w, git.MergeBase(".", "main", "HEAD"), "0000000000000000000000000000000000000000")

	reg := wf.NewAdapters()
	if err := reg.Register(w); err != nil {
		t.Fatal(err)
	}

	stateDir := filepath.Join(t.TempDir(), "state")
	transcriptDir := t.TempDir()
	def := SuperRoast()
	e := wf.NewEngine(wf.FileJournal(stateDir), reg, wf.EngineOptions{
		Defs:      []*wf.Def{def},
		Assets:    skillsRootDir(t),
		Harness:   "claude",
		Workspace: t.TempDir(),
		StateRoot: stateDir,
		RunDir:    func(r wf.RunID) string { return filepath.Join(stateDir, "runs", string(r)) },
	}).(*wf.Engine)

	runID, err := e.Run(def, map[string]string{
		"mode":   "pr",
		"target": "HEAD",
		"slug":   "usage-roast",
		"base":   "main",
		"repo":   ".",
		"depth":  "standard",
	}, Options{Scouts: ScoutsSame})
	if err != nil {
		t.Fatalf("run: %v", err)
	}

	var (
		endRes wf.NextResult
		ended  bool
	)
	seenStates := map[string]int{}
	for step := range 24 {
		nr, err := e.NextWait(runID, 4, wf.Coordinator{}, time.Second)
		if err != nil {
			t.Fatalf("NextWait step %d: %v", step, err)
		}
		if len(nr.Instructions) == 1 && nr.Instructions[0].Kind == wf.InstructionEnded {
			endRes = nr
			ended = true
			break
		}
		if len(nr.Instructions) == 0 {
			t.Fatalf("NextWait step %d returned no instructions and did not end: %+v", step, nr)
		}
		for _, ins := range nr.Instructions {
			if ins.Kind != wf.InstructionAgent {
				t.Fatalf("unexpected instruction kind %q for state %q: %+v", ins.Kind, ins.State, ins)
			}
			baseState := ins.State[strings.LastIndex(ins.State, "/")+1:]
			seenStates[baseState]++
			var (
				txPath string
				out    any
			)
			switch baseState {
			case "RoastExplore":
				txPath = writeTestPiTranscript(t, filepath.Join(transcriptDir, ins.Name+".jsonl"), 500, 100, 1000, 100, 0, 0.03)
				out = RoastExploreOut{Loaded: true, FilesRead: []string{"pkg/cfg.go"}}
			case "RoastScoutRun":
				txPath = writeTestPiTranscript(t, filepath.Join(transcriptDir, ins.Name+".jsonl"), 1000, 200, 5000, 300, 100, 0.10)
				out = RoastScoutAnswer{
					Findings: []RoastScoutFinding{
						{
							Claim:    "nil pointer dereference on empty config",
							Location: "pkg/cfg.go:42",
							Category: "bugs",
							Evidence: "cfg is dereferenced before nil check",
							Kind:     RoastScoutKind("ISSUE"),
						},
					},
				}
			case "RoastDedupe":
				txPath = writeTestPiTranscript(t, filepath.Join(transcriptDir, ins.Name+".jsonl"), 800, 150, 2000, 100, 50, 0.05)
				out = RoastDedupeGroups{
					Groups: []RoastDedupeGroup{
						{
							IDs:               []int{1},
							SuggestedSeverity: SeverityBlocking,
							Rank:              1,
							MergedClaim:       "nil pointer dereference on empty config",
						},
					},
				}
			case "RoastSeatJudge":
				txPath = writeTestPiTranscript(t, filepath.Join(transcriptDir, ins.Name+".jsonl"), 2000, 400, 8000, 500, 200, 0.25)
				full, err := e.Next(runID, ins.Child)
				if err != nil {
					t.Fatalf("Next(%s): %v", ins.Child, err)
				}
				for _, fi := range full {
					writeAllocatedVoteMD(t, fi)
				}
				out = RoastSeatAnswer{
					Verdict:  RoastSeatVerdict("CONFIRM"),
					Severity: SeverityBlocking,
					Evidence: "confirmed nil deref at pkg/cfg.go:42",
				}
			case "RoastReport":
				txPath = writeTestPiTranscript(t, filepath.Join(transcriptDir, ins.Name+".jsonl"), 600, 100, 1000, 100, 0, 0.04)
				out = RoastReportResult{
					Verdict:       RoastHeadlineVerdict(SeverityBlocking),
					Qualifiers:    []string{},
					Confirmed:     []ReportFinding{{FindingID: "F1", Severity: SeverityBlocking, Claim: "nil pointer dereference on empty config", Location: "pkg/cfg.go:42", Evidence: "confirmed nil deref at pkg/cfg.go:42"}},
					Rejected:      []string{},
					Nits:          []string{},
					Escalations:   []string{},
					SeatAgreement: "1/1 confirmed",
				}
			default:
				t.Fatalf("unexpected agent state %q", ins.State)
			}
			if _, err := e.StartedNote(runID, ins.Name, wf.Claim{
				Harness:    "pi",
				Agent:      "agent-" + ins.Name,
				Transcript: txPath,
			}); err != nil {
				t.Fatalf("StartedNote(%s): %v", ins.Name, err)
			}
			raw, err := json.Marshal(out)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := e.Done(runID, ins.Name, wf.Submission{Output: raw}); err != nil {
				t.Fatalf("Done(%s): %v", ins.Name, err)
			}
		}
	}
	if !ended {
		t.Fatalf("run did not end; seen states = %v", seenStates)
	}
	for _, st := range []string{"RoastExplore", "RoastScoutRun", "RoastDedupe", "RoastSeatJudge"} {
		if seenStates[st] == 0 {
			t.Fatalf("expected state %s to execute, seen = %v", st, seenStates)
		}
	}

	scouts := seenStates["RoastScoutRun"]
	wantScoutIn := int64(scouts) * 1000
	wantTotalUnits := scouts + 3 // explore + scouts + dedupe + judge (RoastReportBuild is deterministic compute)
	wantTotalIn := wantScoutIn + 500 + 800 + 2000
	wantTotalCost := fmt.Sprintf("$%.2f", float64(scouts)*0.10+0.03+0.05+0.25)

	renderedEnd := wf.RenderNext(endRes, "claude", func(v string, a ...string) string { return v })
	for _, want := range []string{
		"  Usage by label:\n",
		"    LABEL",
		"    judge",
		"    roast ",
		"    scout",
		"    TOTAL",
		wantTotalCost,
	} {
		if !strings.Contains(renderedEnd, want) {
			t.Errorf("RenderNext missing %q:\n%s", want, renderedEnd)
		}
	}

	rep, err := e.Usage(runID)
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	byLabel := map[string]wf.LabelUsage{}
	for _, row := range rep.ByLabel {
		byLabel[row.Label] = row
	}
	for _, lbl := range []string{"judge", "roast", "scout"} {
		if _, ok := byLabel[lbl]; !ok {
			t.Fatalf("UsageReport.ByLabel missing %q: %+v", lbl, rep.ByLabel)
		}
	}
	if byLabel["scout"].InputTokens != wantScoutIn || byLabel["scout"].UnitCount != scouts {
		t.Errorf("scout usage = %+v, want %d input tokens / %d units", byLabel["scout"], wantScoutIn, scouts)
	}
	if byLabel["judge"].InputTokens != 2000 || byLabel["judge"].UnitCount != 1 {
		t.Errorf("judge usage = %+v, want 2000 input tokens / 1 unit", byLabel["judge"])
	}
	if byLabel["roast"].InputTokens != wantTotalIn || byLabel["roast"].UnitCount != wantTotalUnits {
		t.Errorf("roast usage = %+v, want %d input tokens / %d units", byLabel["roast"], wantTotalIn, wantTotalUnits)
	}
	if rep.Total.InputTokens != wantTotalIn || rep.Total.UnitCount != wantTotalUnits {
		t.Errorf("total usage = %+v, want %d input tokens / %d units", rep.Total, wantTotalIn, wantTotalUnits)
	}

	renderedUsage := wf.RenderUsage(rep)
	for _, want := range []string{"LABEL", "judge", "roast", "scout", "TOTAL", wantTotalCost} {
		if !strings.Contains(renderedUsage, want) {
			t.Errorf("RenderUsage missing %q:\n%s", want, renderedUsage)
		}
	}
}
