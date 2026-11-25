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
	t.Parallel()
	w := cursorInconsistentWorld()
	tr := runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()[:3]...)
	if tr.Terminal() != "" || visitsOf(tr, "CursorRepairHold") != 1 {
		t.Fatalf("cursor fault must wait for correction, terminal=%q route=%v", tr.Terminal(), tr.Route())
	}
}

// Retain the recorded cursor/tree bytes: relabelling the fixture as an epic
// would hide precisely the writer/reader mismatch this run exposed.
func TestCursorRecordedTaskCorrection(t *testing.T) {
	t.Parallel()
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
	t.Parallel()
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
			recovery := wireCursorRecovery(d, cursor, read, func(wf.Ctx) (leafSizeLimits, error) { return defaultLeafSizeLimits(), nil }, func(wf.Ctx) bool { return tc.frozen }, stop, newGateRoute(d, "root", promoLedgerPath, "gateLedgerEntries", stop))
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
	t.Parallel()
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
	recovery := wireCursorRecovery(d, cursor, read, func(wf.Ctx) (leafSizeLimits, error) { return defaultLeafSizeLimits(), nil }, func(wf.Ctx) bool { return false }, stop, newGateRoute(d, "root", promoLedgerPath, "gateLedgerEntries", stop))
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

// cursorProbe runs the cursor recovery over a tree the test owns: the cursor
// selects the first open bead marked sp:needs-design, and the recovery's
// writes change the tree as bd would.
func cursorProbe(t *testing.T, tree []map[string]any, steps ...wftest.Step) (*wftest.Trace, *wftest.World, *[][]string) {
	t.Helper()
	d := wf.New("cursor-route-test")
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
		rows, err := wf.Observed(c, treeObs)
		if err != nil {
			return localDesignSelection{}, err
		}
		if strings.HasPrefix(out.Stdout, "next: none") {
			return localDesignSelection{}, nil
		}
		// Every selection of this probe is one the descent cannot take as it is.
		_, err = readLocalSelection(out.Stdout, DesignInput{}, "r", wf.Ref[Spec]{Path: "docs/spec.md"}, rows)
		if err == nil {
			err = fmt.Errorf("selection needs correction")
		}
		return localDesignSelection{}, err
	}).Observes(read, treeObs)
	done := wf.NewTerminal[Done](d, wf.Success)
	stop := wf.NewTerminal[Stopped](d, wf.Stopped)
	recovery := wireCursorRecovery(d, cursor, read, func(wf.Ctx) (leafSizeLimits, error) { return defaultLeafSizeLimits(), nil }, func(wf.Ctx) bool { return false }, stop, newGateRoute(d, "root", promoLedgerPath, "gateLedgerEntries", stop))
	cursor.Retry(wf.Retry[DescendCursor](wf.Const(1), cursor.To(recovery, "repair selection")))
	cursor.Then(cursor.To(done, "valid selection"))

	labelsOf := func(row map[string]any) []string { l, _ := row["labels"].([]string); return l }
	var writes [][]string
	excluded := map[string]bool{}
	w := wftest.NewWorld()
	if cursorProbeRefuse != nil {
		wftest.FailApplyIf(w, cursorProbeRefuse)
	}
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if cursorProbeRefuse != nil && cursorProbeRefuse(e) != "" {
			return // refused: the tracker did not take the write
		}
		a := argvOf(e)
		if len(a) > 5 && a[3] == "cursor-exclude" {
			excluded[a[5]] = true // the run's own record: no tracker write
			return
		}
		if len(a) > 4 && a[3] == "scope-size" {
			writes = append(writes, a[3:])
			for _, row := range tree {
				if row["id"] == a[4] && row["sizeWriteSkips"] == nil {
					var size any
					_ = json.Unmarshal([]byte(e.Args["stdin"].(string)), &size)
					row["metadata"].(map[string]any)["sp_size"] = size
				}
			}
			return
		}
		if len(a) < 4 || a[0] != "bd" || a[1] != "update" {
			return
		}
		writes = append(writes, a)
		for _, row := range tree {
			if row["id"] != a[2] {
				continue
			}
			switch a[3] {
			case "--remove-label":
				row["labels"] = slices.DeleteFunc(slices.Clone(labelsOf(row)), func(l string) bool { return l == a[4] })
			case "--set-metadata":
				k, v, _ := strings.Cut(a[4], "=")
				row["metadata"].(map[string]any)[k] = v
			}
		}
	})
	wftest.OnRead(w, func(desc wf.ObservationDesc) (json.RawMessage, bool) {
		if desc.Adapter == "bd" {
			rows := []bd.Issue{{ID: "r", Type: "epic", Status: bd.Open}}
			for _, row := range tree {
				parent, _ := row["parent"].(string)
				rows = append(rows, bd.Issue{ID: row["id"].(string), Parent: parent, Type: row["issue_type"].(string), Status: bd.Open, Labels: labelsOf(row)})
			}
			raw, _ := json.Marshal(rows)
			return raw, true
		}
		args, _ := json.Marshal(desc.Args)
		if strings.Contains(string(args), "graph-gate-tree") {
			raw, _ := json.Marshal(map[string]any{"root": "r", "tree": tree})
			out, _ := json.Marshal(shell.Result{Stdout: string(raw)})
			return out, true
		}
		if strings.Contains(string(args), "graph-gate-members") {
			out, _ := json.Marshal(shell.Result{Stdout: `{"root":"r","lost":[]}`})
			return out, true
		}
		text := "next: none · depth: 0 · count: 0 · tripwire: none\n"
		for _, row := range tree {
			if excluded[row["id"].(string)] {
				continue
			}
			if slices.Contains(labelsOf(row), "sp:needs-design") && (row["issue_type"] != "epic" || row["metadata"].(map[string]any)["sp_depth"] != "1") {
				text = fmt.Sprintf("next: %s · depth: 1 · count: 1 · tripwire: none\n[{\"id\":%q}]", row["id"], row["id"])
				break
			}
		}
		raw, _ := json.Marshal(shell.Result{Stdout: text})
		return raw, true
	})
	tr := wftest.New(d, wftest.WithTB(t), wftest.WithAssets(skillsRootFor(t)), wftest.WithWorld(w), wftest.WithParams(map[string]string{"slug": "cursor", "records": "/records", "epicId": "r", "workdir": "/wt", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})).Run(steps...)
	return tr, w, &writes
}

// cursorProbeRefuse, when set, makes the probe's tracker refuse a write.
var cursorProbeRefuse func(wf.ExternalEffect) string

// A correction the tracker refuses goes to the tracker repair; when that
// repair cannot clear it the bead is excluded from the descent in the run's
// own records, and no further write is made to it.
func TestCursorRefusedCorrectionGoesToTheTrackerRepairThenIsExcluded(t *testing.T) {
	cursorProbeRefuse = func(e wf.ExternalEffect) string {
		if a := argvOf(e); len(a) > 3 && a[0] == "bd" && a[3] == "--remove-label" {
			return "bd update r.task: exit 1: Error: r.task is pinned"
		}
		return ""
	}
	defer func() { cursorProbeRefuse = nil }()
	nothing := wftest.SubmitAt("CursorTrackerRepair", gateRepairOut{Summary: "cannot unpin"})
	row := pendingRow("r.task", "task", map[string]any{"sp_size": leafSizeForTest(), "sp_consumes": []string{"Missing"}})
	tr, w, writes := cursorProbe(t, []map[string]any{row}, append(exhaust(2, nothing), exhaust(2, nothing)...)...)
	if tr.Terminal() != "Done" || routeHas(tr, "CursorRepairHold") || !routeHas(tr, "CursorTrackerRepair") || !routeHas(tr, "CursorSetAside") {
		t.Fatalf("terminal %q route %v, want Done through the tracker repair and the local exclusion, no hold", tr.Terminal(), tr.Route())
	}
	if len(*writes) != 0 {
		t.Fatalf("tracker writes applied %v, want none", *writes)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 2 || !strings.Contains(entries[1], "- [gap] CursorSetAside could not act:") || !strings.Contains(entries[1], "no further write was made to it") {
		t.Fatalf("gate ledger %q, want the refused write, then the exclusion, recorded as gaps", entries)
	}
}

func pendingRow(id, typ string, meta map[string]any, mods ...func(map[string]any)) map[string]any {
	if meta == nil {
		meta = map[string]any{}
	}
	row := map[string]any{"id": id, "title": id, "parent": "r", "issue_type": typ, "status": "open", "labels": []string{"sp:r", "sp:needs-design"}, "metadata": meta}
	for _, m := range mods {
		m(row)
	}
	return row
}

// Guard-audit ruling 8: a selected task with no sp_size is not a person's to
// settle. It goes to CursorSizeRepair (the scope size repair's prompt); the
// declared size is written over whatever the bead holds, and the cursor's own
// correction then removes the marker.
func TestCursorMissingSizeGoesToTheSizeRepair(t *testing.T) {
	t.Parallel()
	size := TaskSize{Files: []string{"one.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	tr, _, writes := cursorProbe(t, []map[string]any{pendingRow("r.task", "task", nil)},
		wftest.SubmitAt("CursorSizeRepair", scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "r.task", Size: size}}}))
	if tr.Terminal() != "Done" || routeHas(tr, "CursorRepairHold") || !routeHas(tr, "CursorSizeFacts") || !routeHas(tr, "CursorSizeRepair") {
		t.Fatalf("terminal %q route %v, want Done through the size repair and no hold", tr.Terminal(), tr.Route())
	}
	if len(*writes) != 2 || (*writes)[0][0] != "scope-size" || (*writes)[0][1] != "r.task" || (*writes)[0][4] != "replace-incomplete" ||
		!slices.Equal((*writes)[1], []string{"bd", "update", "r.task", "--remove-label", "sp:needs-design"}) {
		t.Fatalf("writes %v, want the size write (checked again at the write), then the marker removed", *writes)
	}
	for _, in := range dispatchedPrompts(tr) {
		if strings.Contains(in, "Scope size repair prompt") && !strings.Contains(in, `"missingSize":["r.task"]`) {
			t.Errorf("the size repair was not told which task to size")
		}
	}
}

// Review round 1, finding 2: the size write checks the leaf's current size at
// the write and skips a complete one. When that leaves the selected task as
// the correction found it, the size route is not taken again: the bead is
// excluded locally with the gap recorded, and the descent goes on.
func TestCursorSizeRouteThatChangesNothingIsNotRepeated(t *testing.T) {
	t.Parallel()
	bad := map[string]any{"sp_size": map[string]any{"files": []string{"a.go", "a.go"}, "criteria": 1, "interfaces": []string{}, "open_questions": []string{}}}
	row := pendingRow("r.task", "task", bad, func(row map[string]any) { row["sizeWriteSkips"] = true })
	size := TaskSize{Files: []string{"one.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	tr, w, _ := cursorProbe(t, []map[string]any{row}, wftest.SubmitAt("CursorSizeRepair", scopeSizeRepairOut{Sizes: []sizeCorrection{{ID: "r.task", Size: size}}}))
	if tr.Terminal() != "Done" || countRoute(tr.Route(), "CursorSizeRepair") != 1 || !routeHas(tr, "CursorSetAside") || routeHas(tr, "CursorRepairHold") {
		t.Fatalf("terminal %q route %v, want one size repair, then the local exclusion", tr.Terminal(), tr.Route())
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "the size repair left it unchanged") {
		t.Fatalf("gate ledger %q, want the unchanged size recorded as a gap", entries)
	}
}

// When the size repair fails twice the task gets the default size, marked
// undeclared and recorded as a gap, and the descent goes on.
func TestCursorSizeRepairFailureWritesTheDefault(t *testing.T) {
	t.Parallel()
	bad := map[string]any{"sp_size": map[string]any{"files": []string{"one.go"}, "criteria": 0, "interfaces": []string{}, "open_questions": []string{}}}
	tr, w, writes := cursorProbe(t, []map[string]any{pendingRow("r.task", "task", bad)},
		exhaust(2, wftest.SubmitAt("CursorSizeRepair", scopeSizeRepairOut{}))...)
	if tr.Terminal() != "Done" || routeHas(tr, "CursorRepairHold") || !routeHas(tr, "CursorSizeDefault") {
		t.Fatalf("terminal %q route %v, want Done through the default size and no hold", tr.Terminal(), tr.Route())
	}
	if len(*writes) != 2 || !slices.Equal((*writes)[0], []string{"scope-size", "r.task", "r", "undeclared", "replace-incomplete"}) {
		t.Fatalf("writes %v, want the default size over the invalid one, then the marker removed", *writes)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] CursorSizeDefault could not act: no step could declare a size for r.task (task size: criteria must be at least 1)") {
		t.Fatalf("gate ledger %q, want the default recorded as a gap with the reason", entries)
	}
}

// Review round 1, findings 1 and 5: descend-cursor selects on the sp:<root>
// label alone, so a selected bead whose parent chain does not reach this
// run's root may be another epic's bead carrying a stale label. The run
// writes nothing to it: no marker removal, no size, no repair told to move
// it. It is excluded in the run's own records, the cursor skips it, and the
// gap is recorded. That holds for an unsized orphan too: ancestry is checked
// before the size route.
func TestCursorExcludesABeadOutsideTheRootWithoutWritingToIt(t *testing.T) {
	t.Parallel()
	for name, meta := range map[string]map[string]any{"sized": {"sp_size": leafSizeForTest()}, "unsized": nil} {
		t.Run(name, func(t *testing.T) {
			orphan := pendingRow("x.task", "task", meta, func(row map[string]any) { row["parent"] = "x" })
			tr, w, writes := cursorProbe(t, []map[string]any{orphan}, wftest.Resume())
			if tr.Terminal() != "Done" || routeHas(tr, "CursorRepairHold") || routeHas(tr, "CursorSizeRepair") || routeHas(tr, "CursorTrackerRepair") || !routeHas(tr, "CursorSetAside") {
				t.Fatalf("terminal %q route %v, want Done through the local exclusion, with no size or tracker repair and no hold", tr.Terminal(), tr.Route())
			}
			if len(*writes) != 0 {
				t.Fatalf("tracker writes %v, want none: the bead is not verifiably this run's", *writes)
			}
			entries := gateLedgerEntries(w)
			if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] CursorSetAside could not act:") || !strings.Contains(entries[0], "x.task") || !strings.Contains(entries[0], "nothing was written to it") {
				t.Fatalf("gate ledger %q, want the exclusion recorded as a gap", entries)
			}
		})
	}
}

// Review round 1, finding 5: a tree the correction cannot read after a valid
// cursor selection is an environment fault, not a question for a person.
func TestCursorTreeReadFailureIsAnEnvironmentStop(t *testing.T) {
	t.Parallel()
	tr, _, _ := cursorProbe(t, []map[string]any{pendingRow("r.task", "task", map[string]any{"sp_size": "not a size"}, func(row map[string]any) { row["metadata"].(map[string]any)["sp_owns"] = "not a list" })}, wftest.Resume(), wftest.Resume())
	if tr.Terminal() != "Stopped" || routeHas(tr, "CursorRepairHold") {
		t.Fatalf("terminal %q route %v, want an environment stop and no hold", tr.Terminal(), tr.Route())
	}
}

// A pending subepic whose explicit sp_depth the cursor cannot use gets its
// depth from the ancestry; a marked bead that is not design material loses
// its marker. Neither ends at the hold.
func TestCursorCorrectsDepthAndNonMaterialMarkers(t *testing.T) {
	t.Parallel()
	tr, _, writes := cursorProbe(t, []map[string]any{pendingRow("r.sub", "epic", map[string]any{"sp_depth": "deep"})}, wftest.Resume())
	if tr.Terminal() != "Done" || routeHas(tr, "CursorRepairHold") || len(*writes) != 1 ||
		!slices.Equal((*writes)[0], []string{"bd", "update", "r.sub", "--set-metadata", "sp_depth=1"}) {
		t.Fatalf("depth: terminal %q writes %v route %v", tr.Terminal(), *writes, tr.Route())
	}
	sweep := pendingRow("r.sweep", "task", nil, func(row map[string]any) { row["title"] = sweepTitlePrefix + " demo" })
	tr, _, writes = cursorProbe(t, []map[string]any{sweep}, wftest.Resume())
	if tr.Terminal() != "Done" || routeHas(tr, "CursorRepairHold") || len(*writes) != 1 ||
		!slices.Equal((*writes)[0], []string{"bd", "update", "r.sweep", "--remove-label", "sp:needs-design"}) {
		t.Fatalf("structural: terminal %q writes %v route %v", tr.Terminal(), *writes, tr.Route())
	}
}

func TestCorrectCursorTaskRoutes(t *testing.T) {
	t.Parallel()
	size := func(b *gateBead) { b.Size = leafSizeForTest() }
	marked := func(b *gateBead) { b.Labels = append(b.Labels, "sp:needs-design") }
	for _, tc := range []struct {
		name string
		bead gateBead
		want cursorCorrection
	}{
		{"missing size", gb("r.1", marked), cursorCorrection{Hold: true, Route: cursorRouteSize}},
		{"undecodable size", gb("r.1", marked, func(b *gateBead) { b.sizeErr = "task size: want a JSON object" }), cursorCorrection{Hold: true, Route: cursorRouteSize}},
		{"unsized orphan", gb("r.1", marked, func(b *gateBead) { b.Parent = "ghost" }), cursorCorrection{Hold: true, Route: cursorRouteExclude}},
		{"orphan task", gb("r.1", marked, size, func(b *gateBead) { b.Parent = "ghost" }), cursorCorrection{Hold: true, Route: cursorRouteExclude}},
		{"orphan subepic", gb("r.1", marked, func(b *gateBead) { b.Type = "epic"; b.Parent = "ghost" }), cursorCorrection{Hold: true, Route: cursorRouteExclude}},
		{"subepic with a bad depth", gb("r.1", marked, func(b *gateBead) { b.Type = "epic"; b.depth = "0" }), cursorCorrection{Depth: 1}},
		{"sound pending subepic", gb("r.1", marked, func(b *gateBead) { b.Type = "epic" }), cursorCorrection{Hold: true}},
		{"blocker bead", gb("r.1", marked, func(b *gateBead) { b.Labels = append(b.Labels, labelBlocker) }), cursorCorrection{Unmark: true}},
		{"unmarked", gb("r.1", size), cursorCorrection{Hold: true}},
	} {
		got := correctCursorTask(linuxTree(tc.bead), "r.1", defaultLeafSizeLimits())
		if got.Hold != tc.want.Hold || got.Route != tc.want.Route || got.Depth != tc.want.Depth || got.Unmark != tc.want.Unmark {
			t.Errorf("%s: %+v, want hold %v route %q depth %d unmark %v", tc.name, got, tc.want.Hold, tc.want.Route, tc.want.Depth, tc.want.Unmark)
		}
	}
	root := linuxTree(gb("r.1"))
	root.Beads[0].Labels = []string{"sp:needs-design"}
	if got := correctCursorTask(root, "r", defaultLeafSizeLimits()); got.Hold || !got.Unmark {
		t.Errorf("marked root selected: %+v, want its marker removed", got)
	}
}
