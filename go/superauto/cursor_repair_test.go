package superauto

import (
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// A deterministic cursor mismatch must not exhaust into DesignStopped.
func cursorInconsistentWorld() *wftest.World {
	w := designWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		args, _ := json.Marshal(d.Args)
		if strings.Contains(string(args), "local-cursor") {
			raw, _ := json.Marshal(shell.Result{Stdout: "next: missing · depth: 1 · count: 2 · tripwire: none\n[{\"id\":\"missing\"}]"})
			return raw, true
		}
		return designScriptReads(d)
	})
	return w
}

func TestCursorInconsistencyHoldsInsteadOfStopping(t *testing.T) {
	w := cursorInconsistentWorld()
	tr := runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()[:4]...)
	if tr.Terminal() != "" || visitsOf(tr, "CursorRepairHold") != 1 {
		t.Fatalf("cursor fault must wait for correction, terminal=%q route=%v", tr.Terminal(), tr.Route())
	}
}

// Retain the recorded cursor/tree bytes: relabelling the fixture as an epic
// would hide precisely the writer/reader mismatch this run exposed.
func TestCursorRecordedTaskCorrection(t *testing.T) {
	fixture := loadCursorRecording(t)
	taskTree, err := parseGateDump(fixture.Gate)
	if err != nil {
		t.Fatal(err)
	}
	var selected gateBead
	for _, b := range taskTree.Beads {
		if b.ID == "fo2b-2ie.19" {
			selected = b
		}
	}
	taskTree.Beads = []gateBead{selected}
	if len(taskTree.Beads) != 1 {
		t.Fatal("recorded task missing")
	}
	correction := correctCursorTask(taskTree, "fo2b-2ie.19", defaultLeafSizeLimits())
	if correction.Hold || correction.Promote || correction.ID != "fo2b-2ie.19" {
		t.Fatalf("under-cap recorded task must lose marker: %+v", correction)
	}
	for _, tc := range []struct {
		name          string
		size          *TaskSize
		promote, hold bool
	}{
		{"oversize", workflowSize(13), true, false},
		{"unknown", nil, false, true},
		{"invalid", &TaskSize{}, false, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tree := taskTree
			tree.Beads = append([]gateBead(nil), taskTree.Beads...)
			tree.Beads[0].Size = tc.size
			got := correctCursorTask(tree, "fo2b-2ie.19", defaultLeafSizeLimits())
			if got.Promote != tc.promote || got.Hold != tc.hold {
				t.Fatalf("%+v", got)
			}
		})
	}
}

func TestCursorAutomaticSizeRepair(t *testing.T) {
	for _, tc := range []struct {
		name    string
		size    *TaskSize
		promote bool
		frozen  bool
		refusal bool
	}{
		{"leaf", workflowSize(1), false, false, false}, {"oversized", workflowSize(13), true, false, false},
		{"graph refusal", workflowSize(13), true, false, true},
		{"frozen oversize", workflowSize(13), false, true, false},
		{"questions", &TaskSize{Files: []string{"one.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{"which wire format?"}}, true, false, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d := wf.New("cursor-test")
			type DescendCursor struct{}
			type Done struct{}
			type Stopped struct{}
			read := shell.Observe(shell.Run("cursor-read"))
			treeObs := bd.ListByLabel("sp:r")
			cursor := wf.NewCompute[DescendCursor, localDesignSelection](d, func(c wf.Ctx) (localDesignSelection, error) {
				out, err := wf.Observed(c, read)
				if err != nil {
					return localDesignSelection{}, err
				}
				tree, err := wf.Observed(c, treeObs)
				if err != nil {
					return localDesignSelection{}, err
				}
				return readLocalSelection(out.Stdout, DesignInput{}, "r", wf.Ref[Spec]{Path: "docs/spec.md"}, tree)
			}).Observes(read, treeObs)
			done := wf.NewTerminal[Done](d, wf.Success)
			stop := wf.NewTerminal[Stopped](d, wf.Stopped)
			recovery := wireCursorRecovery(d, cursor, read, func(wf.Ctx) (leafSizeLimits, error) { return defaultLeafSizeLimits(), nil }, func(wf.Ctx) bool { return tc.frozen }, stop)
			cursor.Retry(wf.Retry[DescendCursor](wf.Const(1), cursor.To(recovery, "repair selection")))
			cursor.Then(cursor.To(done, "valid selection"))
			w := wftest.NewWorld()
			changed := false
			wftest.OnApply(w, func(e wf.ExternalEffect) {
				args, _ := json.Marshal(e.Args["argv"])
				if strings.Contains(string(args), `"bd","update","r.task"`) {
					changed = true
				}
			})
			wftest.OnRead(w, func(desc wf.ObservationDesc) (json.RawMessage, bool) {
				typ := "task"
				labels := []string{"sp:r", "sp:needs-design"}
				if changed {
					if tc.promote {
						typ = "epic"
					} else {
						labels = []string{"sp:r"}
					}
				}
				if desc.Adapter == "bd" {
					raw, _ := json.Marshal([]bd.Issue{{ID: "r", Type: "epic", Status: bd.Open}, {ID: "r.task", Parent: "r", Type: typ, Status: bd.Open, Labels: labels}})
					return raw, true
				}
				args, _ := json.Marshal(desc.Args)
				if strings.Contains(string(args), "graph-gate-tree") {
					owns := []string{"Worker"}
					if tc.refusal {
						owns = []string{"worker.go"}
					}
					raw, _ := json.Marshal(map[string]any{"root": "r", "tree": []any{map[string]any{"id": "r.task", "parent": "r", "issue_type": typ, "status": "open", "labels": labels, "metadata": map[string]any{"sp_size": tc.size, "sp_owns": owns}}}})
					out, _ := json.Marshal(shell.Result{Stdout: string(raw)})
					return out, true
				}
				text := "next: r.task · depth: 1 · count: 1 · tripwire: none\n[{\"id\":\"r.task\"}]"
				if changed && !tc.promote {
					text = "next: none · depth: 0 · count: 1 · tripwire: none\n"
				}
				raw, _ := json.Marshal(shell.Result{Stdout: text})
				return raw, true
			})
			tr := wftest.New(d, wftest.WithTB(t), wftest.WithAssets(skillsRootFor(t)), wftest.WithWorld(w), wftest.WithParams(map[string]string{"slug": "cursor", "records": "/records", "epicId": "r", "workdir": "/wt", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})).Run(wftest.Resume())
			if tc.refusal {
				if tr.Terminal() != "" || !routeHas(tr, "CursorGateRepair") {
					t.Fatalf("graph refusal bypassed repair: %q %v", tr.Terminal(), tr.Route())
				}
				return
			}
			if tr.Terminal() != "Done" {
				t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
			}
			effects := wftest.Applied(w)
			if len(effects) != 1 {
				t.Fatalf("want one correction, got %v", effects)
			}
			got, _ := json.Marshal(effects[0].Args["argv"])
			want := `["bd","update","r.task","--remove-label","sp:needs-design"]`
			if tc.promote {
				want = `["bd","update","r.task","-t","epic","--add-label","sp:needs-design"]`
			}
			if string(got) != want {
				t.Fatalf("correction %s want %s", got, want)
			}
		})
	}
}

func TestCoverageWriterRefusesPendingTask(t *testing.T) {
	d := wf.New("cursor-writer-test")
	a := wf.NewAgent[resultAsk, coverageApplied](d)
	end := wf.NewTerminal[resultAccepted](d, wf.Success)
	limits := func(wf.Ctx) (leafSizeLimits, error) { return defaultLeafSizeLimits(), nil }
	isFrozen := false
	a.Spec(wf.PromptText("write coverage"), wf.Retry[resultAsk](wf.Const(2), a.To(end, "exhausted")), cursorWriterCheck(limits, func(wf.Ctx) bool { return isFrozen }, coverageApplied{}))
	a.Then(a.To(end, "accepted"))
	h := newHarness(t, d, skillsRootDir(t), nil)
	run := h.run(d, map[string]string{"epicId": "r", "workdir": "/wt", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})
	ins := h.next(run)[0]
	for _, tc := range []struct {
		name string
		size *TaskSize
		want string
	}{
		{"leaf", workflowSize(1), "remove sp:needs-design; retain leaf task"},
		{"oversize", workflowSize(13), "apply computed promotion to epic"},
		{"unknown", nil, "missing sp_size"},
		{"frozen oversize", workflowSize(13), "remove sp:needs-design; retain leaf task"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			isFrozen = tc.name == "frozen oversize"
			raw, _ := json.Marshal(map[string]any{"root": "r", "tree": []any{map[string]any{"id": "t", "parent": "r", "issue_type": "task", "status": "open", "labels": []string{"sp:r", "sp:needs-design"}, "metadata": map[string]any{"sp_size": tc.size}}}})
			refused, err := h.e.(*wf.Engine).CheckOutput(run, ins.Name, json.RawMessage(`{"treeChanged":true,"degraded":false,"requests":[]}`), "cursor-eligibility", wf.ExampleObserved(gateTreeObs("{epicId}"), shell.Result{Stdout: string(raw)}))
			if err != nil || !strings.Contains(refused["cursor-eligibility"], tc.want) {
				t.Fatalf("refused=%v err=%v", refused, err)
			}
		})
	}
}

type cursorRecording struct {
	Gate   json.RawMessage `json:"gate"`
	Cursor string          `json:"cursor"`
	Tree   []bd.Issue      `json:"tree"`
}

func loadCursorRecording(t *testing.T) cursorRecording {
	t.Helper()
	f, err := os.Open("testdata/replay/fanout2-b-cursor.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var out cursorRecording
	if err := json.NewDecoder(z).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// The actual recorded siblings contain four under-cap seam tasks with pending
// markers. Drive the client repair and the real cursor until all are reconciled.
// Full-journal replay against the current definition diverges at WriteRunMD
// before reaching the cursor; this regression uses the recorded tree directly.
func TestCursorRecordedTreeContinues(t *testing.T) {
	fixture := loadCursorRecording(t)
	var dump struct {
		Root string           `json:"root"`
		Tree []map[string]any `json:"tree"`
	}
	if err := json.Unmarshal(fixture.Gate, &dump); err != nil {
		t.Fatal(err)
	}
	d := wf.New("recorded-cursor")
	type RecordedCursor struct{}
	type Ready struct{}
	type Stopped struct{}
	read := shell.Observe(shell.Run("recorded-cursor"))
	treeRead := bd.ListByLabel("sp:" + dump.Root)
	cursor := wf.NewCompute[RecordedCursor, localDesignSelection](d, func(c wf.Ctx) (localDesignSelection, error) {
		result, err := wf.Observed(c, read)
		if err != nil {
			return localDesignSelection{}, err
		}
		tree, err := wf.Observed(c, treeRead)
		if err != nil {
			return localDesignSelection{}, err
		}
		return readLocalSelection(result.Stdout, DesignInput{}, dump.Root, wf.Ref[Spec]{Path: "docs/spec.md"}, tree)
	}).Observes(read, treeRead)
	done := wf.NewTerminal[Ready](d, wf.Success)
	stop := wf.NewTerminal[Stopped](d, wf.Stopped)
	recovery := wireCursorRecovery(d, cursor, read, func(wf.Ctx) (leafSizeLimits, error) { return defaultLeafSizeLimits(), nil }, func(wf.Ctx) bool { return false }, stop)
	cursor.Retry(wf.Retry[RecordedCursor](wf.Const(1), cursor.To(recovery, "repair recorded selection")))
	cursor.Then(cursor.To(done, "selection reconciled"))
	w := wftest.NewWorld()
	var changed []string
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		b, _ := json.Marshal(e.Args["argv"])
		var argv []string
		_ = json.Unmarshal(b, &argv)
		if len(argv) < 3 || argv[0] != "bd" || argv[1] != "update" {
			return
		}
		if len(argv) != 5 || argv[3] != "--remove-label" || argv[4] != "sp:needs-design" {
			t.Fatalf("unexpected correction %v", argv)
		}
		changed = append(changed, argv[2])
		for _, row := range dump.Tree {
			if row["id"] == argv[2] {
				labels := []any{}
				for _, v := range row["labels"].([]any) {
					if v != "sp:needs-design" {
						labels = append(labels, v)
					}
				}
				row["labels"] = labels
			}
		}
	})
	wftest.OnRead(w, func(desc wf.ObservationDesc) (json.RawMessage, bool) {
		raw, _ := json.Marshal(dump)
		tree, err := parseGateDump(raw)
		if err != nil {
			t.Fatal(err)
		}
		if desc.Adapter == "bd" {
			rows := []bd.Issue{}
			for _, b := range tree.Beads {
				rows = append(rows, bd.Issue{ID: b.ID, Type: b.Type, Parent: b.Parent, Status: bd.Status(b.Status), Labels: b.Labels})
			}
			out, _ := json.Marshal(rows)
			return out, true
		}
		args, _ := json.Marshal(desc.Args)
		if strings.Contains(string(args), "graph-gate-tree") {
			out, _ := json.Marshal(shell.Result{Stdout: string(raw)})
			return out, true
		}
		if !strings.Contains(string(args), "recorded-cursor") {
			return nil, false
		}
		rows := []cursorIssue{}
		for _, b := range tree.Beads {
			row := cursorIssue{ID: b.ID, Parent: b.Parent, Type: b.Type, Status: b.Status, Labels: b.Labels}
			var src struct {
				Metadata map[string]any `json:"metadata"`
			}
			_ = json.Unmarshal([]byte(b.content), &src)
			if v, ok := src.Metadata["sp_depth"]; ok {
				row.Depth, _ = strconv.Atoi(fmt.Sprint(v))
			}
			if v, ok := src.Metadata["sp_order"]; ok {
				row.Order, _ = strconv.Atoi(fmt.Sprint(v))
			}
			rows = append(rows, row)
		}
		bin, data := cursorStubBD(t, dump.Root, rows)
		line, stderr, code := runCursor(t, bin, data, dump.Root, true, dump.Root)
		if code != 0 {
			t.Fatalf("recorded cursor: %d %s", code, stderr)
		}
		id := strings.Fields(line)[1]
		payload := []map[string]string{{"id": id, "description": "recorded seam task"}}
		body, _ := json.Marshal(payload)
		out, _ := json.Marshal(shell.Result{Stdout: line + string(body)})
		return out, true
	})
	tr := wftest.New(d, wftest.WithTB(t), wftest.WithAssets(skillsRootDir(t)), wftest.WithWorld(w), wftest.WithParams(map[string]string{"epicId": dump.Root, "workdir": "/wt", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})).Run(wftest.Resume())
	if tr.Terminal() != "Ready" {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	if !slices.Equal(changed, []string{"fo2b-2ie.19", "fo2b-2ie.20", "fo2b-2ie.21", "fo2b-2ie.22"}) {
		t.Fatalf("corrected %v", changed)
	}
}
