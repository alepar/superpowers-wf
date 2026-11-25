package superauto

import (
	"encoding/json"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
	"reflect"
	"strings"
	"testing"
)

func workflowSize(criteria int) *TaskSize {
	return &TaskSize{Files: []string{"worker.go"}, Criteria: criteria, Interfaces: []string{}, OpenQuestions: []string{}}
}
func TestSizedPromotionDecision(t *testing.T) {
	t.Parallel()
	tree := gateTree{Root: "root", Beads: []gateBead{{ID: "task", Parent: "root", Size: workflowSize(12)}}}
	row := promoRow{ID: "task", Verdict: promoPromote, Test: promoSize, Reason: "large"}
	if _, err := sizedPromotionDecision(promoOut{Rows: []promoRow{row}}, tree, "root", defaultLeafSizeLimits()); err == nil {
		t.Fatal("under-cap promotion accepted")
	}
	row.Size = workflowSize(13)
	out, err := sizedPromotionDecision(promoOut{Rows: []promoRow{row}}, tree, "root", defaultLeafSizeLimits())
	if err != nil || !reflect.DeepEqual(out.Promoted, []string{"task"}) || len(out.Corrections) != 1 {
		t.Fatalf("correction: %+v %v", out, err)
	}
	row.Verdict = promoSplit
	row.Test = promoBottleneck
	row.Artifact = "API"
	row.Remainder = "implementation"
	out, err = sizedPromotionDecision(promoOut{Rows: []promoRow{row}}, tree, "root", defaultLeafSizeLimits())
	if err != nil || !out.Split || len(out.Promoted) != 1 {
		t.Fatalf("split suppressed promotion: %+v %v", out, err)
	}
	tree.Beads[0].Size = nil
	row.Size = nil
	if _, err = sizedPromotionDecision(promoOut{Rows: []promoRow{row}}, tree, "root", defaultLeafSizeLimits()); err == nil {
		t.Fatal("unknown size accepted")
	}
}
func TestLeafLimitParameters(t *testing.T) {
	t.Parallel()
	got, err := parseLeafSizeLimits("", "", "")
	if err != nil || got != defaultLeafSizeLimits() {
		t.Fatalf("defaults: %+v %v", got, err)
	}
	got, err = parseLeafSizeLimits("2", "3", "4")
	if err != nil || got != (leafSizeLimits{2, 3, 4}) {
		t.Fatalf("custom: %+v %v", got, err)
	}
	for _, bad := range []string{"0", "-1", "nope"} {
		if _, err := parseLeafSizeLimits(bad, "", ""); err == nil {
			t.Fatalf("accepted %q", bad)
		}
	}
}

func TestDecompositionSizeScopeAndCompleteness(t *testing.T) {
	t.Parallel()
	size := workflowSize(1)
	tree := gateTree{Beads: []gateBead{{ID: "a", Title: "same", Parent: "a-root", Size: size}, {ID: "b", Title: "same", Parent: "b-root", Size: workflowSize(2)}}}
	if err := validateDecompositionSizes([]WorkItem{{Title: "same", Size: size}}, tree, "a-root"); err != nil {
		t.Fatal(err)
	}
	tree.Beads[0].Size = nil
	if err := validateDecompositionSizes(nil, tree, "a-root"); err == nil {
		t.Fatal("empty items bypassed missing direct child declaration")
	}
	tree.Beads[0].Title = sweepTitlePrefix + " root"
	if err := validateDecompositionSizes([]WorkItem{{Title: tree.Beads[0].Title}}, tree, "a-root"); err != nil {
		t.Fatalf("structural omission refused: %v", err)
	}
}

func TestSizingCorrectionPersistsBeforePromotion(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ local, custom bool }{{false, false}, {true, false}, {false, true}, {true, true}} {
		local := tc.local
		name := "root"
		if local {
			name = "local"
		}
		if tc.custom {
			name += "-custom"
		}
		t.Run(name, func(t *testing.T) {
			id, parent := "c1", "e1"
			if local {
				id, parent = "grandchild", "child"
			}
			w := designWorld()
			gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if gateReadArgs(d) != nil {
					rows := []map[string]any{{"id": id, "title": "worker", "parent": parent, "issue_type": "task", "metadata": map[string]any{metaSize: workflowSize(1)}}}
					if local {
						rows = append(rows, map[string]any{"id": "child", "parent": "root", "issue_type": "epic"}, map[string]any{"id": "sibling", "title": "sibling", "parent": "child", "issue_type": "task", "metadata": map[string]any{metaSize: workflowSize(1)}})
					}
					return gateRead(d, rows...)
				}
				return designScriptReads(d)
			})
			row := promoRow{ID: id, Verdict: promoPromote, Test: promoSize, Reason: "thirteen independent acceptance criteria", Size: workflowSize(13)}
			params := map[string]string{measurementExecutableParam: "/super", "slug": "demo", "records": "/records", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "", "workdir": "/wt"}
			wantInputs := map[string]string{"LEAF_MAX_FILES": "8", "LEAF_MAX_CRITERIA": "12", "LEAF_MAX_INTERFACES": "6"}
			if tc.custom {
				row.Verdict = promoLeaf
				row.Test = promoNone
				params[leafMaxFilesParam] = "4"
				params[leafMaxCriteriaParam] = "20"
				params[leafMaxInterfacesParam] = "3"
				wantInputs = map[string]string{"LEAF_MAX_FILES": "4", "LEAF_MAX_CRITERIA": "20", "LEAF_MAX_INTERFACES": "3"}
			}
			var tr *wftest.Trace
			if local {
				steps := localDesignSteps()
				steps[2] = wftest.SubmitAt("LocalPromoReview", promoOut{Status: promoComplete, Rows: []promoRow{row, {ID: "sibling", Verdict: promoLeaf, Test: promoNone, Reason: "small"}}})
				tr = wftest.New(localDesignHarness(), wftest.WithWorld(w), wftest.WithTB(t), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params)).Run(steps...)
			} else {
				steps := designThroughCoverage()
				steps[2] = wftest.SubmitAt("PromoReview", promoOut{Status: promoComplete, Rows: []promoRow{row}})
				steps = append(steps, wftest.SubmitAt("GraphJudge", graphProposal{}))
				tr = wftest.New(designHarness(""), wftest.WithOptions(Options{Autonomous: true, SkipPlanRoast: true}), wftest.WithWorld(w), wftest.WithTB(t), wftest.WithAssets(skillsRootFor(t)), wftest.WithParams(params)).Run(steps...)
			}
			want := "DesignReady"
			if local {
				want = "LocalDesignComplete"
			}
			if tr.Terminal() != want {
				t.Fatalf("terminal %s route %v", tr.Terminal(), tr.Route())
			}
			bound := 0
			for _, rec := range tr.Journal() {
				if rec.Kind != wf.JournalInstructionIssued {
					continue
				}
				var ins struct{ Inputs map[string]string }
				if err := json.Unmarshal(rec.Data, &ins); err != nil {
					t.Fatal(err)
				}
				if _, ok := ins.Inputs["LEAF_MAX_FILES"]; !ok {
					continue
				}
				bound++
				for key, want := range wantInputs {
					if ins.Inputs[key] != want {
						t.Fatalf("binding %s=%s want %s", key, ins.Inputs[key], want)
					}
				}
			}
			if bound < 2 {
				t.Fatalf("only %d sizing prompts bound", bound)
			}
			correction, promotion := -1, -1
			for i, e := range wftest.Applied(w) {
				raw, _ := json.Marshal(e.Args)
				if strings.Contains(string(raw), "sp_size") && strings.Contains(string(raw), "13") {
					correction = i
				}
				if strings.Contains(string(raw), `"-t","epic"`) && strings.Contains(string(raw), id) {
					promotion = i
				}
			}
			if correction < 0 || (!tc.custom && promotion <= correction) || (tc.custom && promotion >= 0) {
				t.Fatalf("correction=%d promotion=%d; effects %+v", correction, promotion, wftest.Applied(w))
			}
		})
	}
}

func TestSizingIssuesReachRepairWithoutPromotion(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{false, true} {
		name, review, repair, parent, id := "root", "PromoReview", "PromoRepair", "e1", "c1"
		if local {
			name, review, repair, parent, id = "local", "LocalPromoReview", "LocalRepair", "child", "grandchild"
		}
		t.Run(name, func(t *testing.T) {
			w := designWorld()
			gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
				if gateReadArgs(d) != nil {
					rows := []map[string]any{{"id": id, "title": "worker", "parent": parent, "issue_type": "task", "metadata": map[string]any{metaOwns: []string{"worker.go"}, metaSize: workflowSize(13)}}}
					if local {
						rows = append(rows, map[string]any{"id": "child", "parent": "root", "issue_type": "epic"}, map[string]any{"id": "sibling", "parent": "child", "issue_type": "task", "metadata": map[string]any{metaSize: workflowSize(1)}})
					}
					return gateRead(d, rows...)
				}
				return designScriptReads(d)
			})
			rows := []promoRow{{ID: id, Verdict: promoPromote, Test: promoSize, Reason: "thirteen criteria require decomposition"}}
			if local {
				rows = append(rows, promoRow{ID: "sibling", Verdict: promoLeaf, Test: promoNone, Reason: "small"})
			}
			steps := designThroughCoverage()[:2]
			if local {
				steps = localDesignSteps()[:2]
			}
			for i := 0; i < 3; i++ {
				steps = append(steps, wftest.SubmitAt(review, promoOut{Status: promoIssues, Rows: rows, Issues: []string{"repair single-file decomposition before promotion"}}))
				if i < 2 {
					steps = append(steps, wftest.SubmitAt(repair, designPlan{EpicID: parent}))
				}
			}
			var tr *wftest.Trace
			if local {
				tr = runLocalDesign(t, w, steps...)
			} else {
				tr = runDesign(t, Options{Autonomous: true}, w, steps...)
			}
			repairs := 0
			for _, state := range tr.Route() {
				if strings.HasSuffix(state, "/"+repair) {
					repairs++
				}
			}
			if repairs != 2 {
				t.Fatalf("repairs=%d route=%v", repairs, tr.Route())
			}
			for _, e := range wftest.Applied(w) {
				raw, _ := json.Marshal(e.Args)
				if strings.Contains(string(raw), `"-t","epic"`) || strings.Contains(string(raw), "sp_size") {
					t.Fatalf("issues applied promotion or correction: %s", raw)
				}
			}
		})
	}
}

func TestSizingIssuesStillValidateRowsAndCompleteGraph(t *testing.T) {
	t.Parallel()
	for _, local := range []bool{false, true} {
		name := "root"
		if local {
			name = "local"
		}
		t.Run(name, func(t *testing.T) {
			d := wf.New("sizing-review")
			a := wf.NewAgent[resultAsk, promoOut](d)
			end := wf.NewTerminal[resultAccepted](d, wf.Success)
			check := promotionGateCheck("{epicId}")
			obs := gateTreeObs("{epicId}")
			if local {
				check = promotionGateCheck("{epicId}", "{localEpicId}")
				obs = shell.Observe(shell.Run("bash", "-c", localPromotionTreeScript, "graph-gate-tree", "{epicId}", "{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}", "{localEpicId}").In("{workdir}"))
			}
			a.Spec(wf.PromptText("review"), wf.Retry[resultAsk](wf.Const(2), a.To(end, "exhausted")), check)
			a.Then(a.To(end, "accepted"))
			h := newHarness(t, d, skillsRootDir(t), nil)
			run := h.run(d, map[string]string{"epicId": "example-root", "localEpicId": "example-root", "workdir": "/work", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})
			ins := h.next(run)[0]
			for _, tc := range []struct {
				status  promoStatus
				verdict promoVerdict
				test    promoTest
				want    string
			}{{promoComplete, promoPromote, promoSize, "no-progress"}, {promoIssues, promoLeaf, promoNone, "requires verdict promote"}} {
				raw, _ := json.Marshal(promoOut{Status: tc.status, Rows: []promoRow{{ID: "example-task", Verdict: tc.verdict, Test: tc.test, Reason: "honest overcap", Size: workflowSize(13)}}})
				refused, err := h.e.(*wf.Engine).CheckOutput(run, ins.Name, raw, "graph-gate-promotion", wf.ExampleObserved(obs, shell.Result{Stdout: strings.ReplaceAll(promotionExampleTree, "Worker", "worker.go")}))
				if err != nil || len(refused) == 0 || !strings.Contains(refused["graph-gate-promotion"], tc.want) {
					t.Fatalf("status %s refusals=%v err=%v", tc.status, refused, err)
				}
			}
		})
	}
}
