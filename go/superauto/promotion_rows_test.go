package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A legacy list cannot contradict a checked leaf row.
func TestPromotionRefusesContradictoryLegacyList(t *testing.T) {
	t.Parallel()
	d := wf.New("promotion-rows")
	a := wf.NewAgent[resultAsk, promoOut](d)
	end := wf.NewTerminal[resultAccepted](d, wf.Success)
	a.Spec(wf.PromptText("review"), wf.Retry[resultAsk](wf.Const(2), a.To(end, "exhausted")), promotionGateCheck("{epicId}"))
	a.Then(a.To(end, "accepted"))
	h := newHarness(t, d, skillsRootDir(t), nil)
	run := h.run(d, map[string]string{"epicId": "root", "workdir": "/work", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})
	ins := h.next(run)[0]
	output := json.RawMessage(`{"status":"complete","rows":[{"id":"example-task","verdict":"leaf","test":"none","reason":"one feature"}],"promoted":["example-task"]}`)
	refused, err := h.e.(*wf.Engine).CheckOutput(run, ins.Name, output, "graph-gate-promotion", wf.ExampleObserved(gateTreeObs("{epicId}"), shell.Result{Stdout: graphCheckGoodTree}))
	if err != nil {
		t.Fatal(err)
	}
	if len(refused) == 0 {
		t.Fatal("accepted contradictory leaf row plus legacy promoted list")
	}
}

// A field the schema does not name is ignored: the review is read from its
// rows, and only the legacy promoted list is refused.
func TestPromotionAcceptsUnknownField(t *testing.T) {
	t.Parallel()
	var out promoOut
	raw := `{"status":"complete","rows":[{"id":"a","verdict":"leaf","test":"none","reason":"one feature","confidence":"high"}],"notes":"read twice"}`
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("a review with unknown fields was refused: %v", err)
	}
	if out.Status != promoComplete || len(out.Rows) != 1 || out.Rows[0].ID != "a" || out.Rows[0].Verdict != promoLeaf {
		t.Fatalf("decoded %+v", out)
	}
	if err := json.Unmarshal([]byte(`{"status":"complete","rows":[],"promoted":[]}`), &out); err == nil || !strings.Contains(err.Error(), `unknown field "promoted"`) {
		t.Fatalf("the legacy promoted list was not refused: %v", err)
	}
}

func promotionRowsForTest(ids []string) []promoRow {
	rows := make([]promoRow, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, promoRow{ID: id, Verdict: promoPromote, Test: promoSize, Reason: "nine declared files exceed the leaf cap", Size: promotedSizeForTest()})
	}
	return rows
}

func TestPromotionRowsCoverageAndTests(t *testing.T) {
	t.Parallel()
	tree := gateTree{Root: "root", Beads: []gateBead{
		{ID: "a", Parent: "root"}, {ID: "b", Parent: "root"},
		{ID: "nested", Parent: "a"}, {ID: "closed", Parent: "root", Status: "closed"},
	}}
	leaf := promoRow{ID: "a", Verdict: promoLeaf, Test: promoNone, Reason: "single feature"}
	promote := promoRow{ID: "b", Verdict: promoPromote, Test: promoQuestions, Reason: "storage semantics unspecified"}
	for _, tc := range []struct {
		name  string
		rows  []promoRow
		valid bool
	}{
		{"exact", []promoRow{leaf, promote}, true},
		{"missing", []promoRow{leaf}, false},
		{"duplicate", []promoRow{leaf, leaf, promote}, false},
		{"nested", []promoRow{leaf, promote, {ID: "nested", Verdict: promoLeaf, Test: promoNone, Reason: "nested"}}, false},
		{"leaf size", []promoRow{{ID: "a", Verdict: promoLeaf, Test: promoSize, Reason: "conflicting"}, promote}, false},
		{"promote none", []promoRow{leaf, {ID: "b", Verdict: promoPromote, Test: promoNone, Reason: "conflicting"}}, false},
		{"split missing halves", []promoRow{leaf, {ID: "b", Verdict: promoSplit, Test: promoBottleneck, Reason: "oversized bottleneck"}}, false},
		{"split", []promoRow{leaf, {ID: "b", Verdict: promoSplit, Test: promoBottleneck, Reason: "oversized bottleneck", Artifact: "schema", Remainder: "migration"}}, true},
		{"blank reason", []promoRow{{ID: "a", Verdict: promoLeaf, Test: promoNone, Reason: " "}, promote}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := validatePromotionRows(promoOut{Status: promoComplete, Rows: tc.rows}, tree, "root")
			if (err == nil) != tc.valid {
				t.Fatalf("valid=%v, error=%v", tc.valid, err)
			}
		})
	}
	decision := promotionDecision(promoOut{Rows: []promoRow{leaf, promote, {ID: "c", Verdict: promoSplit}}})
	if len(decision.Promoted) != 1 || decision.Promoted[0] != "b" || !decision.Split {
		t.Fatalf("wrong derived decision: %+v", decision)
	}
	if err := validatePromotionRows(promoOut{Rows: []promoRow{{ID: "nested", Verdict: promoLeaf, Test: promoNone, Reason: "one feature"}}}, tree, "a"); err != nil {
		t.Fatal(err)
	}
}

func leafRowsForTest(ids ...string) []promoRow {
	rows := make([]promoRow, 0, len(ids))
	for _, id := range ids {
		rows = append(rows, promoRow{ID: id, Verdict: promoLeaf, Test: promoNone, Reason: "single feature", Size: leafSizeForTest()})
	}
	return rows
}

// Kept answers stay byte-identical. Replay/calibration must refuse their old
// independent promoted list, including the flash runs that contradicted LEAF.
func TestPromotionRefusesKeptLegacyOutputs(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob("testdata/checker/*/*.json")
	if err != nil {
		t.Fatal(err)
	}
	counts := map[string]int{}
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		var record struct {
			State  string
			Output json.RawMessage
		}
		if err := json.Unmarshal(raw, &record); err != nil {
			t.Fatal(err)
		}
		if !strings.HasSuffix(record.State, "/PromoReview") && !strings.HasSuffix(record.State, "/LocalPromoReview") {
			continue
		}
		var old map[string]json.RawMessage
		if err := json.Unmarshal(record.Output, &old); err != nil {
			t.Fatal(err)
		}
		if _, ok := old["promoted"]; !ok {
			continue
		}
		var out promoOut
		if err := json.Unmarshal(record.Output, &out); err == nil {
			t.Errorf("accepted legacy promotion: %s", file)
		}
		counts[filepath.Base(filepath.Dir(file))]++
	}
	for _, prefix := range []string{"h3e-", "h3c-"} {
		found := false
		for source, n := range counts {
			if strings.HasPrefix(source, prefix) && n > 0 {
				found = true
			}
		}
		if !found {
			t.Errorf("no retained promotion output from %s", prefix)
		}
	}
}

func TestPromotionSweepMustRemainLeaf(t *testing.T) {
	t.Parallel()
	tree := gateTree{Root: "r", Beads: []gateBead{{ID: "s", Parent: "r", Title: "Integration sweep: r", Type: "task"}}}
	err := validatePromotionRows(promoOut{Rows: []promoRow{{ID: "s", Verdict: promoSplit, Test: promoBottleneck, Reason: "split the sweep", Artifact: "setup", Remainder: "checks"}}}, tree, "r")
	if err == nil {
		t.Fatal("accepted splitting a structural sweep")
	}
}

func TestLocalPromotionObservationKeepsRootAndSelectsParent(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte("#!/bin/sh\nprintf '%s\\n' '[{\"id\":\"local.child\",\"parent\":\"local\",\"issue_type\":\"task\"},{\"id\":\"sibling\",\"parent\":\"root\",\"issue_type\":\"task\"}]'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", localPromotionTreeScript, "graph-gate-tree", "root", "linux", "amd64", "available", "", "local")
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	raw, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("observation: %v: %s", err, raw)
	}
	tree, err := parseGateDump(raw)
	if err != nil {
		t.Fatal(err)
	}
	if tree.Root != "root" || tree.ReviewParent != "local" || len(tree.Beads) != 2 {
		t.Fatalf("lost scope: %+v", tree)
	}
	if err := validatePromotionRows(promoOut{Rows: leafRowsForTest("local.child")}, tree, tree.ReviewParent); err != nil {
		t.Fatal(err)
	}
}
