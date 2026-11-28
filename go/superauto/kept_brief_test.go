package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The kept-bead brief path against a real bd tracker. An unsized kept
// finding is filed with the needs-brief label and an open blocker, so it is
// not ready; admission lists it in briefNeeded. The brief write replaces its
// description and size, drops the label and closes the blocker, which makes
// it ready; a replay is a no-op. A claimed kept bead is skipped, and a bead
// whose label is already gone has its blocker closed.
func TestKeptBriefAgainstRealBd(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "kb"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	rt := bd.Runtime(bd.Config{})
	raw, err := rt.Apply(dir, bd.Create(wf.KeyOf("epic"), bd.Issue{Title: "E", Type: "epic"}))
	if err != nil {
		t.Fatal(err)
	}
	var epic bd.Issue
	_ = json.Unmarshal(raw, &epic)
	sh := func(argv ...string) string {
		t.Helper()
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v: %s%s", argv, err, out, stderr.String())
		}
		return strings.TrimSpace(string(out))
	}
	runEffect := func(e wf.Effect) string {
		t.Helper()
		x := e.(wf.ExternalEffect)
		argv := argvOf(x)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		if in, ok := x.Args["stdin"].(string); ok {
			cmd.Stdin = strings.NewReader(in)
		}
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v: %s%s", argv[3:], err, out, stderr.String())
		}
		return strings.TrimSpace(string(out))
	}
	show := func(id string) map[string]any {
		t.Helper()
		var rows []map[string]any
		_ = json.Unmarshal([]byte(sh("bd", "show", id, "--json")), &rows)
		return rows[0]
	}
	labels := func(id string) []string {
		var ls []string
		for _, l := range show(id)["labels"].([]any) {
			ls = append(ls, l.(string))
		}
		return ls
	}
	ready := func() []string {
		var rows []map[string]any
		_ = json.Unmarshal([]byte(sh("bd", "ready", "--parent", epic.ID, "--json", "--limit", "0")), &rows)
		var ids []string
		for _, r := range rows {
			ids = append(ids, r["id"].(string))
		}
		return ids
	}
	blockerOf := func(id string) (string, string) {
		var all, rows []map[string]any
		_ = json.Unmarshal([]byte(sh("bd", "dep", "list", id, "--json")), &all)
		for _, r := range all {
			if r["dependency_type"] == "blocks" {
				rows = append(rows, r)
			}
		}
		if len(rows) != 1 {
			t.Fatalf("%d dependencies of %s, want its brief gate", len(rows), id)
		}
		gate := rows[0]["id"].(string)
		var gl []string
		for _, l := range show(gate)["labels"].([]any) {
			gl = append(gl, l.(string))
		}
		if !slices.Contains(gl, labelBriefGatePrefix+epic.ID) {
			t.Fatalf("%s depends on %s, not a brief gate: %v", id, gate, gl)
		}
		return gate, rows[0]["status"].(string)
	}
	file := func(id string) string {
		eid := strings.Repeat("0", 12-len(id)) + id // a ledger entry id: 12 hex digits
		e := LedgerEntry{ID: eid, Severity: "Should-fix", Anchor: "timeline, lines 1-2", Text: "finding " + id, History: []LedgerEvent{{Event: EventKept, Seq: 3}}}
		return runEffect(keptBeadEffect(epic.ID, e))
	}
	sh("bd", "update", epic.ID, "--add-label", "sp:"+epic.ID) // as Decompose files the root
	k1, k2, k3 := file("f1"), file("f2"), file("f3")
	for _, k := range []string{k1, k2, k3} {
		if !slices.Contains(labels(k), labelNeedsBrief) {
			t.Fatalf("unsized kept bead %s has no %s label: %v", k, labelNeedsBrief, labels(k))
		}
		if _, st := blockerOf(k); st != "open" {
			t.Fatalf("kept bead %s's blocker is %s", k, st)
		}
	}
	if got := ready(); slices.Contains(got, k1) || slices.Contains(got, k2) {
		t.Fatalf("unbriefed kept beads are ready: %v", got)
	}
	tree := sh("bd", "list", "--label", "sp:"+epic.ID, "--all", "--json", "--limit", "0")
	facts, err := collectScopeFacts(epic.ID, tree)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{k1, k2, k3}
	slices.Sort(want)
	if !slices.Equal(facts.BriefNeeded, want) || len(facts.MissingSize) != 0 || len(facts.MalformedSize) != 0 {
		t.Fatalf("admission facts = %+v, want briefNeeded %v only", facts, want)
	}

	size := TaskSize{Files: []string{"worker.go"}, Criteria: 2, Interfaces: []string{}, OpenQuestions: []string{}}
	brief := "Change worker.go so the retry stops after three attempts.\nAcceptance: a test drives four failures and sees three attempts."
	admitted := briefAdmittedRows(tree)
	write := func(id, text string) string {
		e := keptBriefWrite(keptBrief{ID: id, Description: text, Size: size}, epic.ID, admitted[id])
		if strings.Contains(argvString(e.(wf.ExternalEffect)), "worker.go") {
			t.Fatal("the size rides argv")
		}
		return runEffect(e)
	}
	if out := write(k1, brief); out != k1 {
		t.Fatalf("brief write printed %q", out)
	}
	row := show(k1)
	// The brief is the description; the provenance is the bead's record,
	// which the brief's metadata merge keeps.
	md, _ := json.Marshal(row["metadata"])
	if row["description"] != brief || slices.Contains(labels(k1), labelNeedsBrief) {
		t.Fatalf("briefed bead: description %q (want the brief) labels %v", row["description"], labels(k1))
	}
	if !filedUnder(bd.Issue{ID: k1, Description: row["description"].(string), Metadata: md}, "0000000000f1", 3) {
		t.Fatalf("the briefed bead lost its ledger provenance: %s", md)
	}
	meta, _ := json.Marshal(row["metadata"].(map[string]any)[metaSize])
	if got, err := metaTaskSize(map[string]json.RawMessage{metaSize: meta}); err != nil || got == nil || !slices.Equal(got.Files, []string{"worker.go"}) {
		t.Fatalf("briefed size %s: %v", meta, err)
	}
	if _, st := blockerOf(k1); st != "closed" {
		t.Fatalf("briefed bead's blocker is %s", st)
	}
	if got := ready(); !slices.Contains(got, k1) {
		t.Fatalf("briefed bead %s not ready: %v", k1, got)
	}
	write(k1, "a different brief") // replay: no write
	if !strings.HasPrefix(show(k1)["description"].(string), brief) {
		t.Fatal("a replay rewrote the brief")
	}
	// A create replay after the brief neither relabels it nor reopens its gate.
	file("f1")
	if slices.Contains(labels(k1), labelNeedsBrief) {
		t.Fatal("a create replay put needs-brief back on a briefed bead")
	}
	if _, st := blockerOf(k1); st != "closed" {
		t.Fatalf("a create replay reopened the briefed bead's gate: %s", st)
	}

	sh("bd", "update", k2, "--assignee", "someone")
	if out := write(k2, brief); !strings.HasPrefix(out, "skip "+k2) {
		t.Fatalf("claimed bead: %q, want a skip", out)
	}
	if !slices.Contains(labels(k2), labelNeedsBrief) {
		t.Fatal("a claimed kept bead was briefed")
	}
	sh("bd", "update", k2, "--assignee", "")
	// A person's edit after admission is not overwritten.
	sh("bd", "update", k2, "--description", "a person's own brief")
	if out := write(k2, brief); out != "skip "+k2+": changed since admission" {
		t.Fatalf("edited bead: %q, want a skip", out)
	}
	if show(k2)["description"] != "a person's own brief" {
		t.Fatal("a person's edit was overwritten")
	}

	// Removing only the label is not a brief: the placeholder size stays, so
	// the close recovers the bead (label back, gate open) instead of
	// releasing it.
	sh("bd", "update", k3, "--remove-label", labelNeedsBrief)
	treeNow := func() string { return sh("bd", "list", "--label", "sp:"+epic.ID, "--all", "--json", "--limit", "0") }
	gatesNow := func() string { return sh("bash", "-c", briefGatesScript, "brief-gates", epic.ID) }
	if stale, err := staleBriefGates(treeNow(), gatesNow()); err != nil || !slices.Equal(stale, []string{k3}) {
		t.Fatalf("stale gates %v (%v), want %s", stale, err, k3)
	}
	finishEffect := func(id, tag string) wf.Effect {
		ends := keptBriefFinishOf([]string{id}, treeNow())
		return keptBriefFinish(id, epic.ID, ends[0].Finished, ends[0].Size, tag)
	}
	runEffect(finishEffect(k3, "t1"))
	if _, st := blockerOf(k3); st != "open" || !slices.Contains(labels(k3), labelNeedsBrief) {
		t.Fatalf("a label-only removal released the gate (%s) or stayed unlabelled: %v", st, labels(k3))
	}
	if stale, _ := staleBriefGates(treeNow(), gatesNow()); len(stale) != 0 {
		t.Fatalf("a recovered bead is still stale: %v", stale)
	}
	// A size the repair's own check refuses (no files) is not finished either.
	empty := filepath.Join(t.TempDir(), "empty.json")
	if err := os.WriteFile(empty, []byte(`{"sp_size":{"files":[],"criteria":1,"interfaces":[],"open_questions":[]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sh("bd", "update", k3, "--metadata", "@"+empty, "--remove-label", labelNeedsBrief)
	runEffect(finishEffect(k3, "t1b"))
	if _, st := blockerOf(k3); st != "open" || !slices.Contains(labels(k3), labelNeedsBrief) || slices.Contains(ready(), k3) {
		t.Fatalf("a files:[] size released the gate (%s) or left it unlabelled: %v", st, labels(k3))
	}
	// A person's finished brief (complete size, label removed) is released.
	full := filepath.Join(t.TempDir(), "meta.json")
	if err := os.WriteFile(full, []byte(`{"sp_size":{"files":["a.go"],"criteria":1,"interfaces":[],"open_questions":[]}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	sh("bd", "update", k3, "--metadata", "@"+full, "--remove-label", labelNeedsBrief)
	g3, _ := blockerOf(k3)
	// The close fails loudly when its read fails, and closes nothing.
	failing := t.TempDir()
	realBd, _ := exec.LookPath("bd")
	if err := os.WriteFile(filepath.Join(failing, "bd"), []byte("#!/bin/sh\n[ \"$1 $2\" = \"dep list\" ] && exit 1\nexec "+realBd+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	fe := finishEffect(k3, "t2").(wf.ExternalEffect)
	cl := argvOf(fe)
	cmd := exec.Command(cl[0], cl[1:]...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, append(os.Environ(), "PATH="+failing+":"+os.Getenv("PATH")), strings.NewReader(fe.Args["stdin"].(string))
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("the close reported success on a failed read: %s", out)
	}
	if _, st := blockerOf(k3); st != "open" {
		t.Fatal("a failed close closed the gate")
	}
	runEffect(fe)
	if _, st := blockerOf(k3); st != "closed" || g3 == "" {
		t.Fatalf("blocker of a finished person brief is %s, want closed", st)
	}

	// A deferred (parked) kept bead is not offered again.
	// The park checks, in its own script, that the bead is as admission read
	// it: k2's description changed since the first tree, so it is not parked.
	rec := filepath.Join(t.TempDir(), ParkedPath)
	parkWith := func(raw string) string {
		park := keptBriefParkEffect(k2, "unclear", briefAdmittedRows(raw)[k2]).(wf.ExternalEffect)
		pargv := bindRecords(argvOf(park), rec)
		pcmd := exec.Command(pargv[0], pargv[1:]...)
		pcmd.Dir, pcmd.Stdin = dir, strings.NewReader(park.Args["stdin"].(string))
		out, err := pcmd.CombinedOutput()
		if err != nil {
			t.Fatalf("park: %v: %s", err, out)
		}
		return strings.TrimSpace(string(out))
	}
	// A failed read fails the park (a retry), never reads as "changed".
	noShow := t.TempDir()
	if err := os.WriteFile(filepath.Join(noShow, "bd"), []byte("#!/bin/sh\n[ \"$1\" = show ] && exit 1\nexec "+realBd+" \"$@\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	{
		park := keptBriefParkEffect(k2, "unclear", briefAdmittedRows(treeNow())[k2]).(wf.ExternalEffect)
		pargv := bindRecords(argvOf(park), rec)
		pcmd := exec.Command(pargv[0], pargv[1:]...)
		pcmd.Dir, pcmd.Stdin = dir, strings.NewReader(park.Args["stdin"].(string))
		pcmd.Env = append(os.Environ(), "PATH="+noShow+":"+os.Getenv("PATH"))
		if out, err := pcmd.CombinedOutput(); err == nil {
			t.Fatalf("a park whose read failed succeeded: %s", out)
		}
		if show(k2)["status"] != "open" {
			t.Fatal("a park whose read failed deferred the bead")
		}
	}
	if out := parkWith(tree); !strings.HasPrefix(out, "not parked "+k2) || show(k2)["status"] != "open" {
		t.Fatalf("a bead changed since admission was parked: %q", out)
	}
	if _, err := os.Stat(rec); err == nil {
		t.Fatal("a refused park wrote parked.json")
	}
	if out := parkWith(treeNow()); !strings.HasPrefix(out, "parked "+k2) {
		t.Fatalf("park: %q", out)
	}
	if out := parkWith(treeNow()); !strings.Contains(out, k2) { // a replay of the park still records it
		t.Fatalf("park replay: %q", out)
	}
	if st := show(k2)["status"]; st != "deferred" || !slices.Contains(labels(k2), testParkMark) {
		t.Fatalf("parked kept bead is %v with labels %v, want deferred with the run's marker", st, labels(k2))
	}
	if b, _ := os.ReadFile(rec); !strings.Contains(string(b), `"kind": "`+ParkKeptUnbriefed+`"`) && !strings.Contains(string(b), `"kind":"`+ParkKeptUnbriefed+`"`) {
		t.Fatalf("parked.json = %s", b)
	}
	facts, _ = collectScopeFacts(epic.ID, sh("bd", "list", "--label", "sp:"+epic.ID, "--all", "--json", "--limit", "0"))
	if len(facts.BriefNeeded) != 0 {
		t.Fatalf("briefNeeded after briefing and deferring = %v", facts.BriefNeeded)
	}

	// A legacy kept bead (filed ready, unsized, ungated by an earlier run)
	// that a decision adopts is gated before it is given the placeholder size.
	legacy := sh("bash", "-c", `bd create "ledger-kept: [k9] 0000000000f9 [Should-fix] x" --json --parent "$1" --labels "sp:$1" --no-inherit-labels | jq -r .id`, "c", epic.ID)
	e9 := LedgerEntry{ID: "0000000000f9", Severity: "Should-fix", Anchor: "x", History: []LedgerEvent{{Event: EventKept, Seq: 9}}}
	if out := runEffect(keptReconcileEffect(keptReconcile{ID: legacy, Epic: epic.ID, Size: keptBeadSize(e9)})); out != legacy {
		t.Fatalf("reconcile printed %q", out)
	}
	if _, st := blockerOf(legacy); st != "open" || !slices.Contains(labels(legacy), labelNeedsBrief) || slices.Contains(ready(), legacy) {
		t.Fatalf("adopted legacy bead not gated: labels %v ready %v", labels(legacy), ready())
	}
	// Adopting a bead the create gated reuses its gate: one gate, not two.
	k4 := file("f4")
	gatesBefore := gatesNow()
	runEffect(keptReconcileEffect(keptReconcile{ID: k4, Epic: epic.ID, Size: keptBeadSize(LedgerEntry{ID: "0000000000f4", Anchor: "timeline, lines 1-2"})}))
	blockerOf(k4) // exactly one blocks dependency, a brief gate
	if after := gatesNow(); after != gatesBefore {
		t.Fatalf("adoption added a gate: before %s after %s", gatesBefore, after)
	}
}

// Only a blocks edge to an open gate makes a bead stale: close_gate
// releases nothing else, so any other edge would select ScopeBriefClose
// forever.
func TestStaleBriefGatesBlocksEdgesOnly(t *testing.T) {
	t.Parallel()
	tree := `[{"id":"k1","status":"open","dependencies":[{"depends_on_id":"g1","type":"related"}]},` +
		`{"id":"k2","status":"open","dependencies":[{"depends_on_id":"g1","type":"blocks"}]},` +
		`{"id":"k3","status":"deferred","dependencies":[{"depends_on_id":"g1","type":"blocks"}]},` +
		`{"id":"k4","status":"open","labels":["` + labelNeedsBrief + `"],"dependencies":[{"depends_on_id":"g1","type":"blocks"}]}]`
	got, err := staleBriefGates(tree, `["g1"]`)
	if err != nil || !slices.Equal(got, []string{"k2"}) {
		t.Fatalf("stale = %v (%v), want [k2]", got, err)
	}
}

func TestGuardedBriefParks(t *testing.T) {
	t.Parallel()
	row := func(id, desc, status, assignee string, labels ...string) string {
		b, _ := json.Marshal(map[string]any{"id": id, "description": desc, "status": status, "assignee": assignee, "labels": labels, "metadata": map[string]any{"sp_size": map[string]any{"files": []string{}}}})
		return string(b)
	}
	admitted := "[" + row("k1", "d", "open", "", labelNeedsBrief, "sp:e") + "," + row("k2", "d", "open", "", "sp:e", labelNeedsBrief) + "," + row("k3", "d", "open", "", labelNeedsBrief) + "," + row("k4", "d", "open", "", labelNeedsBrief) + "]"
	fresh := "[" + row("k1", "d", "open", "", "sp:e", labelNeedsBrief) + "," + row("k2", "a person's brief", "open", "", "sp:e", labelNeedsBrief) + "," + row("k3", "d", "open", "") + "," + row("k4", "d", "open", "someone", labelNeedsBrief) + "]"
	o := guardedBriefParks([]keptUnbriefed{{ID: "k1", Reason: "r"}, {ID: "k2", Reason: "r"}, {ID: "k3", Reason: "r"}, {ID: "k4", Reason: "r"}, {ID: "k5", Reason: "r"}}, admitted, fresh)
	if len(o.Parks) != 1 || o.Parks[0].ID != "k1" || !slices.Equal(o.Changed, []string{"k2", "k3", "k4", "k5"}) {
		t.Fatalf("parks %+v", o)
	}
}

func TestKeptBriefDeclineRecord(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	path := filepath.Join(dir, "records", keptBriefDeclinedPath)
	for _, e := range []wf.Effect{keptBriefDecline("k1", "the fix is a design decision"), keptBriefDecline("k2", keptRepairFailedReason), keptBriefDecline("k1", "the fix is a design decision")} {
		x := e.(wf.ExternalEffect)
		argv := argvOf(x)
		argv[len(argv)-1] = path
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(x.Args["stdin"].(string))
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %s", err, out)
		}
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f := scopeFacts{BriefNeeded: []string{"k1", "k2", "k3"}}
	if err := splitDeclinedBriefs(&f, string(raw)); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(f.BriefNeeded, []string{"k3"}) || len(f.Unbriefable) != 2 || f.Unbriefable[0] != (keptUnbriefed{ID: "k1", Reason: "the fix is a design decision"}) {
		t.Fatalf("split = %+v", f)
	}
	if err := splitDeclinedBriefs(&scopeFacts{}, "{not json"); err == nil {
		t.Fatal("an unreadable record was accepted")
	}
}

func TestCheckKeptBriefs(t *testing.T) {
	t.Parallel()
	size := TaskSize{Files: []string{"a.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	unsized := size
	unsized.OpenQuestions = []string{keptUnsizedMarker + " k1 was observed at x"}
	noFiles := size
	noFiles.Files = []string{}
	for _, tc := range []struct {
		name string
		out  scopeSizeRepairOut
		ok   bool
	}{
		{"briefed and declined", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "d", Size: size}}, Unbriefed: []keptUnbriefed{{ID: "k2", Reason: "r"}}}, true},
		{"one missing", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "d", Size: size}}}, false},
		{"answered twice", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "d", Size: size}}, Unbriefed: []keptUnbriefed{{ID: "k1", Reason: "r"}, {ID: "k2", Reason: "r"}}}, false},
		{"not asked", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "d", Size: size}, {ID: "k9", Description: "d", Size: size}}, Unbriefed: []keptUnbriefed{{ID: "k2", Reason: "r"}}}, false},
		{"empty brief", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: " ", Size: size}}, Unbriefed: []keptUnbriefed{{ID: "k2", Reason: "r"}}}, false},
		{"still unsized", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "d", Size: unsized}}, Unbriefed: []keptUnbriefed{{ID: "k2", Reason: "r"}}}, false},
		{"no files", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "d", Size: noFiles}}, Unbriefed: []keptUnbriefed{{ID: "k2", Reason: "r"}}}, false},
		{"no reason", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "d", Size: size}}, Unbriefed: []keptUnbriefed{{ID: "k2"}}}, false},
	} {
		if err := checkKeptBriefs(tc.out, []string{"k1", "k2"}); (err == nil) != tc.ok {
			t.Errorf("%s: err %v, want ok %v", tc.name, err, tc.ok)
		}
	}
}

// keptBriefWorld is flatScopeWorld with a kept bead k1 awaiting its brief. A
// brief write drops its label, and a decline is recorded where admission
// reads it, as the real effects do.
func keptBriefWorld(t *testing.T) (*wftest.World, *[]string) { return keptBriefWorldWith(t, false) }

// keptBriefWorldWith with personBrief has a person brief k1 while the run
// holds after the decline: from the second tree read after it, k1 has no
// label and its gate stays open.
func keptBriefWorldWith(t *testing.T, personBrief bool) (*wftest.World, *[]string) {
	t.Helper()
	w := flatScopeWorld(t, 1)
	briefed, deferred, gateClosed := false, false, false
	afterDecline := -1
	declined := map[string]string{}
	var applied []string
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		args, _ := e.Args["argv"].([]any)
		if len(args) < 5 {
			return
		}
		switch args[3] {
		case "kept-brief":
			briefed, gateClosed = true, true
			applied = append(applied, "brief "+args[4].(string))
		case "kept-brief-finish":
			gateClosed = true
			applied = append(applied, "close "+args[4].(string))
		case "park":
			deferred = true
			var in struct{ Reason string }
			_ = json.Unmarshal([]byte(e.Args["stdin"].(string)), &in)
			applied = append(applied, "park "+args[4].(string)+" "+args[5].(string)+": "+in.Reason)
		case "kept-brief-declined":
			declined[args[4].(string)], _ = e.Args["stdin"].(string)
			afterDecline = 0
			applied = append(applied, "declined "+args[4].(string))
		}
	})
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			args, _ := json.Marshal(d.Args["argv"])
			text := ""
			switch {
			case strings.Contains(string(args), `"scope-tree"`):
				if afterDecline >= 0 {
					afterDecline++
					if personBrief && afterDecline == 2 {
						briefed = true
					}
				}
				label := `,"labels":["` + labelNeedsBrief + `"]`
				if briefed {
					label = ""
				}
				status := "open"
				if deferred {
					status = "deferred"
				}
				text = `[{"id":"e1","issue_type":"epic","status":"open"},{"id":"t1","parent":"e1","issue_type":"task","status":"open","metadata":{"sp_size":{"files":["a.go"]}}},` +
					`{"id":"k1","parent":"e1","issue_type":"task","status":"` + status + `"` + label + `,"dependencies":[{"depends_on_id":"g1","type":"blocks"}],"metadata":{"sp_size":{"files":[],"criteria":1,"interfaces":[],"open_questions":["` + keptUnsizedMarker + ` f1 was observed at x"]}}}]`
			case strings.Contains(string(args), `"brief-gates"`):
				if briefed && !gateClosed {
					text = `["g1"]`
				}
			case strings.Contains(string(args), `"kept-brief-declined"`):
				if len(declined) > 0 {
					b, _ := json.Marshal(declined)
					text = string(b)
				}
			default:
				return next(d)
			}
			b, _ := json.Marshal(shell.Result{Stdout: text})
			return b, true
		}
	})
	return w, &applied
}

func admissionData(tr *wftest.Trace) []string {
	var out []string
	for _, r := range tr.Journal() {
		if r.State == "ScopeAdmission" && r.Kind == wf.JournalAccepted {
			out = append(out, string(r.Data))
		}
	}
	return out
}

func TestScopeKeptBriefRepairAdmits(t *testing.T) {
	t.Parallel()
	w, applied := keptBriefWorld(t)
	size := TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	steps := append(designThroughCoverage()[:3], wftest.SubmitAt("ScopeSizeRepair", scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: "Change worker.go ...", Size: size}}}))
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	adm := admissionData(tr)
	if len(adm) < 2 || !strings.Contains(adm[0], `"briefNeeded":["k1"]`) || strings.Contains(adm[1], "briefNeeded") {
		t.Fatalf("admissions = %v", adm)
	}
	if !slices.Equal(*applied, []string{"brief k1"}) || visitsOf(tr, "ScopeSizeRepair") != 1 || visitsOf(tr, "ScopeSizeHold") != 0 || visitsOf(tr, "CoverageRound") == 0 {
		t.Fatalf("applied %v: %v", *applied, tr.Route())
	}
}

func TestScopeKeptBriefPreservesBraceLiterals(t *testing.T) {
	t.Parallel()
	const admitted = "watchedSignals() = {os.Interrupt}"
	const description = "Use []int{1}, keep {os.Interrupt} and quote {run} literally."
	w, _ := keptBriefWorld(t)
	wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			raw, ok := next(d)
			var result shell.Result
			if ok && json.Unmarshal(raw, &result) == nil && strings.Contains(result.Stdout, `"id":"k1"`) {
				result.Stdout = strings.Replace(result.Stdout, `"id":"k1"`, `"id":"k1","description":"`+admitted+`"`, 1)
				raw, _ = json.Marshal(result)
			}
			return raw, ok
		}
	})
	var written struct {
		Description string
		Admitted    briefAdmitted
	}
	size := TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}
	repair := scopeSizeRepairOut{Briefs: []keptBrief{{ID: "k1", Description: description, Size: size}}}
	tr := runDesign(t, Options{Autonomous: true}, w, append(designThroughCoverage()[:3], wftest.SubmitAt("ScopeSizeRepair", repair))...)
	for _, r := range tr.Journal() {
		if r.Kind != wf.JournalEffectIntent || r.State != "ScopeSizeRepair" {
			continue
		}
		var intent wf.EffectIntentData
		if err := json.Unmarshal(r.Data, &intent); err != nil {
			t.Fatal(err)
		}
		args, _ := intent.Effect.Args["argv"].([]any)
		if len(args) >= 5 && args[3] == "kept-brief" {
			if err := json.Unmarshal([]byte(intent.Effect.Args["stdin"].(string)), &written); err != nil {
				t.Fatalf("brief stdin is not JSON: %v", err)
			}
			if dir := intent.Effect.Args["dir"]; dir == "{workdir}" {
				t.Fatalf("definition-authored directory stayed literal: %v", dir)
			}
		}
	}
	if written.Description != description || written.Admitted.Description != admitted || visitsOf(tr, "CoverageRound") == 0 {
		t.Fatalf("brief = %q, admitted = %q, route = %v", written.Description, written.Admitted.Description, tr.Route())
	}
}

// An autonomous run parks a kept finding the repair declined, with the
// repair's reason, and carries on to coverage; it is not offered to the repair
// again, and no person is asked.
func TestScopeKeptBriefDeclinedIsParkedAutonomously(t *testing.T) {
	t.Parallel()
	w, applied := keptBriefWorld(t)
	steps := append(designThroughCoverage()[:3], wftest.SubmitAt("ScopeSizeRepair", scopeSizeRepairOut{Unbriefed: []keptUnbriefed{{ID: "k1", Reason: "the fix is a design decision"}}}))
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	adm := admissionData(tr)
	if len(adm) < 3 || !strings.Contains(adm[1], `"unbriefable":[{"id":"k1","reason":"the fix is a design decision"}]`) || strings.Contains(adm[2], "briefNeeded") || strings.Contains(adm[2], "unbriefable") {
		t.Fatalf("admissions = %v", adm)
	}
	want := []string{"declined k1", "park k1 " + ParkKeptUnbriefed + ": the size repair could not brief it: the fix is a design decision"}
	if !slices.Equal(*applied, want) || visitsOf(tr, "ScopeSizeRepair") != 1 || visitsOf(tr, "ScopeBriefHold") != 0 || visitsOf(tr, "ScopeSizeHold") != 0 || visitsOf(tr, "CoverageRound") == 0 {
		t.Fatalf("applied %v: %v", *applied, tr.Route())
	}
}

// An attended run parks an unbriefable kept finding as an autonomous one
// does (guard-audit ruling 8): no person is asked, the finding is deferred
// and listed in the report, and the design carries on.
func TestScopeKeptBriefDeclinedParksInAnAttendedRunToo(t *testing.T) {
	t.Parallel()
	steps := append(append([]wftest.Step{}, designThroughCoverage()[:3]...), wftest.AnswerAt("TopSplit", "apply"),
		wftest.SubmitAt("ScopeSizeRepair", scopeSizeRepairOut{Unbriefed: []keptUnbriefed{{ID: "k1", Reason: "unclear"}}}))
	w, applied := keptBriefWorld(t)
	tr := runDesign(t, Options{}, w, steps...)
	if visitsOf(tr, "ScopeBriefHold") != 0 || visitsOf(tr, "ScopeBriefPark") != 1 || len(*applied) != 2 || !strings.HasPrefix((*applied)[1], "park k1") || visitsOf(tr, "CoverageRound") == 0 {
		t.Fatalf("applied %v: %v", *applied, tr.Route())
	}
}

// A person's brief of a kept finding (label removed, gate left open) is
// finished by the run: admission finds the open gate of a bead without the
// label, and ScopeBriefClose closes it before coverage.
func TestScopeKeptBriefPersonBriefClosesTheGate(t *testing.T) {
	t.Parallel()
	w, applied := keptBriefWorldWith(t, true)
	steps := append(append([]wftest.Step{}, designThroughCoverage()[:3]...), wftest.AnswerAt("TopSplit", "apply"),
		wftest.SubmitAt("ScopeSizeRepair", scopeSizeRepairOut{Unbriefed: []keptUnbriefed{{ID: "k1", Reason: "unclear"}}}))
	tr := runDesign(t, Options{}, w, steps...)
	if visitsOf(tr, "ScopeBriefHold") != 0 || visitsOf(tr, "ScopeBriefClose") != 1 || visitsOf(tr, "CoverageRound") == 0 || !slices.Contains(*applied, "close k1") {
		t.Fatalf("applied %v: %v", *applied, tr.Route())
	}
}

func TestScopeKeptBriefRepairFailureRecordsTheBeads(t *testing.T) {
	t.Parallel()
	type ScopeSizeRepair struct{} // the design state's marker name
	w, applied := keptBriefWorld(t)
	steps := append(designThroughCoverage()[:3], wftest.Fail[ScopeSizeRepair, scopeSizeRepairOut](nil, wf.FailBlocked, "cannot read the code"))
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	adm := admissionData(tr)
	want := []string{"declined k1", "park k1 " + ParkKeptUnbriefed + ": the size repair could not brief it: " + keptRepairFailedReason}
	if !slices.Equal(*applied, want) || visitsOf(tr, "ScopeRepairFailed") != 1 || len(adm) < 2 || !strings.Contains(adm[1], keptRepairFailedReason) || visitsOf(tr, "CoverageRound") == 0 {
		t.Fatalf("applied %v, admissions %v: %v", *applied, adm, tr.Route())
	}
}

// B3 replay (baseline-1118, seq 5240/5253): the run filed fo2b3-yb8.21 and
// fo2b3-yb8.22, kept findings with no implementation scope, as ready tasks,
// and Implement blocked on both. Their recorded kept entries now file blocked
// and labelled, so bd ready never offers them; scope admission sends both to
// the brief repair; the briefed one becomes ready and the one the repair
// declines is parked (deferred, kept under the epic) and listed for the
// report, leaving nothing open for Code to block on.
func TestKeptBriefB3Replay(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	recorded := []struct {
		entry LedgerEntry
		title string
	}{
		{LedgerEntry{ID: "48dbc823af7e", Severity: "Should-fix", Anchor: "B7", History: []LedgerEvent{{Event: EventKept, Seq: 69}},
			Text: "Requirement B7's dumb-terminal clause is unsatisfiable as designed: tcell requires absolute cursor addressing (cup) and its documented failure for a terminal lacking it — which its own docs say 'occurs most often with dumb' — is ErrTermNotFound at InitScreen, and the design's only InitScreen-failure behavior is 'print the error to stderr and exit non-zero (exit code 1)', with no alternate output mode anywhere (the renderer is CUP-positioning-based), so on TERM=dumb the program exits instead of 'working ... by degrading to monochrome' as B7 requires."},
			"ledger-kept: [k69] 48dbc823af7e [Should-fix] B7"},
		{LedgerEntry{ID: "41708d8105ed", Severity: "Should-fix", Anchor: "Scene.Render", History: []LedgerEvent{{Event: EventKept, Seq: 70}},
			Text: "The Scene abstraction forbids scenes from knowing the colour mode while the scene descriptions require branching on colour/glyph availability, and the Palette — said to own the colour-mode decision and the --ascii state — documents no query method, so scenes cannot implement the required tier branching as designed."},
			"ledger-kept: [k70] 41708d8105ed [Should-fix] Scene.Render"},
	}
	dir := t.TempDir()
	run := func(stdin string, argv ...string) string {
		t.Helper()
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		var stderr strings.Builder
		cmd.Stderr = &stderr
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%v: %v: %s%s", argv[min(3, len(argv)-1):], err, out, stderr.String())
		}
		return strings.TrimSpace(string(out))
	}
	effect := func(e wf.Effect, records string) string {
		x := e.(wf.ExternalEffect)
		argv := argvOf(x)
		if records != "" {
			argv = bindRecords(argv, records)
		}
		in, _ := x.Args["stdin"].(string)
		return run(in, argv...)
	}
	run("", "git", "init", "-q")
	run("", "bd", "init", "--quiet", "--prefix", "fo2b3")
	epic := run("", "bash", "-c", `bd create E -t epic --json | jq -r .id`)
	run("", "bd", "update", epic, "--add-label", "sp:"+epic)
	var ids []string
	for _, r := range recorded {
		if got := keptBeadTitle(r.entry); got != r.title {
			t.Fatalf("title %q, recorded %q", got, r.title)
		}
		ids = append(ids, effect(keptBeadEffect(epic, r.entry), ""))
	}
	readyIDs := func() string {
		return run("", "bash", "-c", `bd ready --parent "$1" --json --limit 0 | jq -r '[.[].id] | join(" ")'`, "ready", epic)
	}
	if got := readyIDs(); got != "" {
		t.Fatalf("B3's unbriefed kept beads are ready again: %s", got)
	}
	tree := func() string { return run("", "bd", "list", "--label", "sp:"+epic, "--all", "--json", "--limit", "0") }
	admittedTree := tree()
	facts, err := collectScopeFacts(epic, admittedTree)
	if err != nil {
		t.Fatal(err)
	}
	want := slices.Clone(ids)
	slices.Sort(want)
	if !slices.Equal(facts.BriefNeeded, want) {
		t.Fatalf("briefNeeded %v, want %v", facts.BriefNeeded, want)
	}
	// The repair briefs B7 and declines Scene.Render.
	out := scopeSizeRepairOut{
		Briefs:    []keptBrief{{ID: ids[0], Description: "On InitScreen failure with TERM=dumb, fall back to a line-mode monochrome renderer instead of exiting.", Size: TaskSize{Files: []string{"internal/render/render.go"}, Criteria: 2, Interfaces: []string{}, OpenQuestions: []string{}}}},
		Unbriefed: []keptUnbriefed{{ID: ids[1], Reason: "the Palette query interface is a design decision"}},
	}
	if err := checkKeptBriefs(out, facts.BriefNeeded); err != nil {
		t.Fatal(err)
	}
	declined := filepath.Join(t.TempDir(), keptBriefDeclinedPath)
	for _, e := range keptBriefEffects(out, epic, admittedTree) {
		effect(e, map[bool]string{true: declined}[strings.Contains(argvString(e.(wf.ExternalEffect)), "kept-brief-declined")])
	}
	raw, _ := os.ReadFile(declined)
	facts, _ = collectScopeFacts(epic, tree())
	if err := splitDeclinedBriefs(&facts, string(raw)); err != nil {
		t.Fatal(err)
	}
	if len(facts.BriefNeeded) != 0 || len(facts.Unbriefable) != 1 || facts.Unbriefable[0].ID != ids[1] {
		t.Fatalf("after the repair: %+v", facts)
	}
	parked := filepath.Join(t.TempDir(), ParkedPath)
	for _, e := range keptBriefParkEffects(facts.Unbriefable, tree()) {
		effect(e, parked)
	}
	if got := readyIDs(); got != ids[0] {
		t.Fatalf("ready = %q, want only the briefed %s", got, ids[0])
	}
	if d := run("", "bash", "-c", `bd show "$1" --json | jq -c '(if type == "array" then .[0] else . end) | .metadata.sp_data.entry'`, "show", ids[0]); strings.TrimSpace(d) != `{"ref":"48dbc823af7e","seq":69}` {
		t.Fatalf("the brief lost the ledger provenance record: %q", d)
	}
	facts, _ = collectScopeFacts(epic, tree())
	if len(facts.BriefNeeded) != 0 {
		t.Fatalf("a parked kept bead is offered again: %v", facts.BriefNeeded)
	}
	if st := run("", "bash", "-c", `bd show "$1" --json | jq -r '(if type == "array" then .[0] else . end) | "\(.status) \(.parent)"'`, "show", ids[1]); st != "deferred "+epic {
		t.Fatalf("parked bead: %s", st)
	}
	rec, _ := os.ReadFile(parked)
	es, err := readParked(shell.Result{Stdout: string(rec)})
	if err != nil {
		t.Fatal(err)
	}
	lines := parkedLines(es)
	if len(lines) != 2 || !strings.Contains(lines[1], ids[1]) || !strings.Contains(lines[1], "the Palette query interface is a design decision") {
		t.Fatalf("report lines %v", lines)
	}
}

// bindRecords binds an effect argv's templates as the engine would for a test
// run: its records path (the argument that was the effect's {records} path,
// before or after the park's marker) to records, and the park's run marker to
// testParkMark.
func bindRecords(argv []string, records string) []string {
	out := slices.Clone(argv)
	for i, a := range out {
		switch {
		case a == parkMarker:
			out[i] = testParkMark
		case strings.HasPrefix(a, effectRecordPath("").Raw()):
			out[i] = records
		}
	}
	return out
}
