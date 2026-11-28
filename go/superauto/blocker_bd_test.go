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
)

// The Blocker states' effects, applied to a real bd tracker (section B): the
// blocked task leaves bd ready and so does its dependent; closing the blocker
// bead, the human's "cause cleared", makes the task ready again, and the
// blocker bead itself is never work for the run.
func TestBlockerEffectsAgainstRealBd(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "tb"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	rt := bd.Runtime(bd.Config{})
	apply := func(e wf.ExternalEffect) bd.Issue {
		t.Helper()
		raw, err := rt.Apply(dir, e)
		if err != nil {
			t.Fatalf("apply %s: %v", e.Op, err)
		}
		var is bd.Issue
		_ = json.Unmarshal(raw, &is)
		return is
	}
	ready := func(epic string) []string {
		t.Helper()
		raw, err := rt.Read(dir, bd.Ready(epic).Desc())
		if err != nil {
			t.Fatal(err)
		}
		var v []bd.Issue
		_ = json.Unmarshal(raw, &v)
		var ids []string
		for _, is := range v {
			ids = append(ids, is.ID)
		}
		return ids
	}
	epic := apply(bd.Create(wf.KeyOf("epic"), bd.Issue{Title: "E", Type: "epic"}))
	in := func(key string) bd.Issue {
		return apply(bd.Create(wf.KeyOf(key), bd.Issue{Title: key, Parent: epic.ID, NoInheritLabels: true, RootLabel: "sp:" + epic.ID}))
	}
	task, dependent := in("task"), in("dependent")
	apply(bd.DepAdd(wf.KeyOf("dep"), dependent.ID, task.ID, ""))

	// What Blocker and BlockerEdge apply, bound for this task. Every run id
	// finds its blocker, a comma or a hashed (past 200 bytes) key label
	// included (spw-zqc round 2): the read computes the label from the bound
	// key ID as the runtime stamps it.
	var blocker bd.Issue
	for _, run := range []string{"run,part", strings.Repeat("r", 195), "run1"} {
		blocker = apply(bd.Create(bd.IssueKey("blocker", task.ID+"/"+run), bd.Issue{Title: "blocker: " + task.ID, Type: "task", Labels: []string{"blocker"},
			Description: strings.ReplaceAll(strings.ReplaceAll(blockerDescription, "{id}", task.ID), "{reason}", "network unavailable"),
			Metadata:    spMetadata(spData{Kind: spKindBlocker, Task: task.ID, Run: run, Cause: "network unavailable"})}))
		cmd := exec.Command("bash", "-c", blockerListScript, "blocker-list", task.ID, run, strings.NewReplacer("{id}", task.ID, "{run}", run).Replace(blockerKeyID()))
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
		out, err := cmd.Output()
		found, derr := decodeBlockerList(shell.Result{Stdout: string(out)})
		if err != nil || derr != nil || len(found) != 1 || found[0].ID != blocker.ID {
			t.Fatalf("run %q: BlockerEdge's lookup found %+v (%v, %v), want %s", run, found, err, derr, blocker.ID)
		}
		if !slices.Contains(found[0].Labels, blockerKeyLabelFor(task.ID, run)) {
			t.Errorf("run %q: labels %v lack blockerKeyLabelFor's %q", run, found[0].Labels, blockerKeyLabelFor(task.ID, run))
		}
	}
	apply(bd.DepAdd(wf.KeyOf("blocker-edge", task.ID), task.ID, blocker.ID, ""))

	if got := ready(epic.ID); len(got) != 0 {
		t.Fatalf("ready = %v while the blocker is open, want none (task blocked, dependent blocked through it)", got)
	}
	if got := ready(""); slices.Contains(got, blocker.ID) {
		t.Errorf("the blocker bead %s is ready work: %v", blocker.ID, got)
	}
	apply(bd.Close(wf.KeyOf("close", blocker.ID), blocker.ID, "cause cleared"))
	if got := ready(epic.ID); !slices.Equal(got, []string{task.ID}) {
		t.Errorf("ready after closing the blocker = %v, want the task %s again (its dependent still waits on it)", got, task.ID)
	}
}

// The kept-bead create against a real bd tracker: the bead is filed with its
// sp_size object, under the identity the bd adapter's own Check recognises
// for that bd.Create; a re-run files nothing twice; and a bead the adapter
// filed earlier without a size (the old LedgerKeep) is sized, not duplicated.
func TestKeptCreateAgainstRealBd(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "tk"}} {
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
	tree := func() []map[string]any {
		t.Helper()
		cmd := exec.Command("bd", "list", "--label", "sp:"+epic.ID, "--all", "--limit", "0", "--json")
		cmd.Dir = dir
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		var rows []map[string]any
		_ = json.Unmarshal(out, &rows)
		return rows
	}
	run := func(e LedgerEntry) {
		t.Helper()
		x := keptBeadEffect(epic.ID, e).(wf.ExternalEffect)
		argv := argvOf(x)
		stdin, _ := x.Args["stdin"].(string)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(stdin)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("kept create: %v: %s", err, out)
		}
	}
	sized := func(title string) bool {
		n := 0
		ok := false
		for _, row := range tree() {
			if row["title"] != title {
				continue
			}
			n++
			meta, _ := row["metadata"].(map[string]any)
			size, err := metaTaskSize(map[string]json.RawMessage{metaSize: json.RawMessage(must(json.Marshal(meta[metaSize])))})
			ok = err == nil && size != nil && validateTaskSize(*size) == nil
		}
		if n != 1 {
			t.Fatalf("%d beads titled %q", n, title)
		}
		return ok
	}
	fresh := LedgerEntry{ID: "f1", Severity: "Should-fix", Anchor: "timeline, lines 1-2", Text: "t", History: []LedgerEvent{{Event: EventKept, Seq: 3}}}
	run(fresh)
	run(fresh) // a replay files nothing twice
	if !sized(keptBeadTitle(fresh)) {
		t.Fatalf("fresh kept bead has no valid sp_size: %v", tree())
	}
	// The adapter's own replay check sees the same identity.
	t2 := keptBeadTitle(fresh)
	status, err := rt.Check(dir, bd.Create(bd.IssueKey("sp:"+epic.ID, t2), designIssueIn(epic.ID, t2, "", "sp:"+epic.ID)))
	if err != nil || status != wf.EffectDone {
		t.Errorf("adapter Check of the kept create: %v %v", status, err)
	}
	// An unsized bead the adapter filed before is sized in place.
	old := LedgerEntry{ID: "f2", Severity: "Nit", Anchor: "a.go:3", Text: "o", History: []LedgerEvent{{Event: EventKept, Seq: 4}}}
	t3 := keptBeadTitle(old)
	if _, err := rt.Apply(dir, bd.Create(bd.IssueKey("sp:"+epic.ID, t3), designIssueIn(epic.ID, t3, "o", "sp:"+epic.ID))); err != nil {
		t.Fatal(err)
	}
	if sized(t3) {
		t.Fatal("the adapter-filed bead already had a size")
	}
	run(old)
	if !sized(t3) {
		t.Errorf("the adapter-filed bead was not sized: %v", tree())
	}
}

// Sizing fix b review: the size repair declared against an earlier
// admission's tree, so each write is conditioned on the bead as it is now.
// Against a real bd tracker, an unsized leaf in the run is sized (also under
// a subepic), while a leaf a person sized in the meantime keeps that size,
// and a leaf moved under another epic, a closed leaf and a leaf that gained a
// child are not written.
func TestScopeSizeWriteAgainstRealBd(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	bdIn := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("bd", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("bd %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "ts"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	create := func(title string, args ...string) string {
		var is struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(bdIn(append([]string{"create", title, "--json"}, args...)...)), &is)
		return is.ID
	}
	epic := create("E", "--type", "epic")
	other := create("F", "--type", "epic")
	sub := create("S", "--type", "epic", "--parent", epic)
	leaf := create("leaf", "--parent", epic)
	nested := create("nested", "--parent", sub)
	filled := create("filled", "--parent", epic)
	moved := create("moved", "--parent", epic)
	closed := create("closed", "--parent", epic)
	parent := create("parent", "--parent", epic)
	closedKids := create("closed-children", "--parent", epic)
	working := create("in-progress", "--parent", epic)
	stored := create("stored-null", "--parent", epic)
	// A present value: overwritten exactly when admission cannot count it
	// (guard-audit ruling 8), never when it can. {"Files":...} is declared in
	// Go (a case-insensitive key), false and "not json" are unreadable,
	// files:[null] is a blank path, {} has no files list.
	present := map[string]string{}
	for _, raw := range []string{`{}`, `{"files":null,"criteria":1}`, `{"Files":["a.go","b.go","c.go"]}`, `false`, `{"files":[null]}`, `"not json"`, `<absent>`, `"<absent>"`} {
		id := create("present "+raw, "--parent", epic)
		bdIn("update", id, "--set-metadata", "sp_size="+raw)
		present[id] = raw
	}
	const size = `{"files":["a.go"],"criteria":1,"interfaces":[],"open_questions":[]}`
	// Edits between the admission's observation and the write.
	bdIn("update", filled, "--set-metadata", `sp_size={"files":["a.go","b.go","c.go"],"criteria":2,"interfaces":[],"open_questions":[]}`)
	bdIn("update", moved, "--parent", other)
	bdIn("close", closed)
	create("child", "--parent", parent)
	// A leaf as admission counts it, an in_progress leaf, a stored null.
	bdIn("close", create("done-child", "--parent", closedKids))
	bdIn("update", working, "--status", "in_progress")
	bdIn("update", stored, "--set-metadata", "sp_size=null")
	write := func(id string) string {
		t.Helper()
		e := scopeSizeWrite(id, epic, size).(wf.ExternalEffect)
		argv := argvOf(e)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(e.Args["stdin"].(string))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("write %s: %v: %s", id, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	sizeOf := func(id string) *TaskSize {
		t.Helper()
		var rows []struct {
			Metadata map[string]json.RawMessage `json:"metadata"`
		}
		_ = json.Unmarshal([]byte(bdIn("show", id, "--json")), &rows)
		if len(rows) != 1 {
			t.Fatalf("show %s", id)
		}
		s, err := metaTaskSize(rows[0].Metadata)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	rawOf := func(id string) string {
		t.Helper()
		var rows []struct {
			Metadata map[string]json.RawMessage `json:"metadata"`
		}
		_ = json.Unmarshal([]byte(bdIn("show", id, "--json")), &rows)
		return string(rows[0].Metadata["sp_size"])
	}
	before := map[string]string{}
	for id := range present {
		before[id] = rawOf(id)
	}
	readable := 0
	for id, raw := range present {
		// Admission's own reading of the stored value decides.
		files, declared, err := scopeSizeFiles(json.RawMessage(before[id]))
		counted := err == nil && declared && !slices.ContainsFunc(files, func(f string) bool { return strings.TrimSpace(f) == "" })
		got := write(id)
		if counted {
			readable++
			if !strings.HasPrefix(got, "skip "+id+": holds a size admission can read") || rawOf(id) != before[id] {
				t.Errorf("sp_size %s: printed %q, now %s; want a size admission can read left alone", raw, got, rawOf(id))
			}
			continue
		}
		if got != id || sizeOf(id) == nil || sizeOf(id).Criteria != 1 {
			t.Errorf("sp_size %s (stored %s): printed %q, size %+v; want the unreadable value overwritten", raw, before[id], got, sizeOf(id))
		}
	}
	if readable != 1 {
		t.Errorf("%d present values read as sizes, want only the {\"Files\":...} one", readable)
	}
	for _, id := range []string{leaf, nested, closedKids, working, stored} {
		if got := write(id); got != id || sizeOf(id) == nil || sizeOf(id).Criteria != 1 {
			t.Errorf("%s: printed %q, size %+v", id, got, sizeOf(id))
		}
	}
	for _, tc := range []struct{ id, why string }{{filled, "holds a size admission can read"}, {moved, "not under"}, {closed, "status closed"}, {parent, "has open children"}} {
		if got := write(tc.id); !strings.HasPrefix(got, "skip "+tc.id) || !strings.Contains(got, tc.why) {
			t.Errorf("%s: printed %q, want a skip for %s", tc.id, got, tc.why)
		}
	}
	if s := sizeOf(filled); s == nil || len(s.Files) != 3 {
		t.Errorf("the person's size was overwritten: %+v", s)
	}
	// The default size marks its bead undeclared; a forced write replaces
	// even a size admission can read (the cursor's selected task).
	undeclared := create("undeclared", "--parent", epic)
	run := func(e wf.Effect) string {
		t.Helper()
		x := e.(wf.ExternalEffect)
		argv := argvOf(x)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(x.Args["stdin"].(string))
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%v: %v: %s", argv[3:], err, out)
		}
		return strings.TrimSpace(string(out))
	}
	if got := run(scopeSizeDefault(undeclared, epic, "1")); got != undeclared || sizeOf(undeclared) == nil || len(sizeOf(undeclared).Files) != 0 ||
		!strings.Contains(bdIn("show", undeclared, "--json"), `"sp_size_undeclared": true`) {
		t.Errorf("default size: printed %q, size %+v, show %s", got, sizeOf(undeclared), bdIn("show", undeclared, "--json"))
	}
	// Review round 1, finding 2: the cursor's size write runs after its
	// repair unit returns, so it checks the leaf's current size at the
	// write. A complete size (a person's, written meanwhile) is never
	// replaced; a size that reads but is not complete is.
	if got := run(scopeSizeReplace(filled, epic, size, "")); !strings.HasPrefix(got, "skip "+filled+": holds a complete size") || len(sizeOf(filled).Files) != 3 {
		t.Errorf("write over a complete size: printed %q, size %+v; want it left alone", got, sizeOf(filled))
	}
	if got := run(scopeSizeReplace(filled, epic, undeclaredSize, "undeclared")); !strings.HasPrefix(got, "skip "+filled+": holds a complete size") || len(sizeOf(filled).Files) != 3 {
		t.Errorf("default over a complete size: printed %q, size %+v; want it left alone", got, sizeOf(filled))
	}
	incomplete := create("incomplete", "--parent", epic)
	bdIn("update", incomplete, "--set-metadata", `sp_size={"files":["a.go"],"criteria":0,"interfaces":[],"open_questions":[]}`)
	if got := run(scopeSizeReplace(incomplete, epic, size, "")); got != incomplete || sizeOf(incomplete).Criteria != 1 {
		t.Errorf("write over a readable but incomplete size: printed %q, size %+v; want it replaced", got, sizeOf(incomplete))
	}
	for _, id := range []string{moved, closed, parent} {
		if s := sizeOf(id); s != nil {
			t.Errorf("%s was written: %+v", id, s)
		}
	}
}

// Review round 1, item 1: the step-back close keeps any child that is not
// unstarted (claimed, in progress, or with started, merged or claimed work
// below it) and closes the rest; a replay of the same close keeps the closed
// child and changes nothing.
func TestStepBackCloseAgainstRealBd(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	bdIn := func(args ...string) string {
		t.Helper()
		cmd := exec.Command("bd", args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("bd %v: %v: %s", args, err, out)
		}
		return string(out)
	}
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "ts"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	create := func(title string, args ...string) string {
		var is struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(bdIn(append([]string{"create", title, "--json"}, args...)...)), &is)
		return is.ID
	}
	epic := create("E", "--type", "epic")
	free := create("free", "--parent", epic)
	claimed := create("claimed", "--parent", epic)
	working := create("working", "--parent", epic)
	startedBelow := create("started below", "--type", "epic", "--parent", epic)
	mergedBelow := create("merged below", "--type", "epic", "--parent", epic)
	bdIn("update", claimed, "--assignee", "someone")
	bdIn("update", working, "--status", "in_progress")
	bdIn("update", create("started", "--parent", startedBelow), "--status", "in_progress")
	bdIn("close", create("merged", "--parent", mergedBelow), "--reason", "merged")
	closeOf := func(id string) string {
		t.Helper()
		cmd := exec.Command("bash", "-c", stepBackCloseScript, "stepback-close", id, epic)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("close %s: %v: %s", id, err, out)
		}
		return strings.TrimSpace(string(out))
	}
	status := func(id string) string {
		var rows []struct {
			Status string `json:"status"`
		}
		_ = json.Unmarshal([]byte(bdIn("show", id, "--json")), &rows)
		return rows[0].Status
	}
	if got := closeOf(free); got != "closed "+free || status(free) != "closed" {
		t.Errorf("an unstarted child: %q, status %s", got, status(free))
	}
	for id, why := range map[string]string{claimed: "claimed", working: "status in_progress", startedBelow: "is in_progress", mergedBelow: "is closed", free: "status closed"} {
		if got := closeOf(id); !strings.HasPrefix(got, "kept "+id+": ") || !strings.Contains(got, why) {
			t.Errorf("%s: %q, want kept for %s", id, got, why)
		}
	}
	for _, id := range []string{claimed, working, startedBelow, mergedBelow} {
		if s := status(id); s == "closed" {
			t.Errorf("%s was closed", id)
		}
	}
}

// Review round 2: the close keeps the bead when any descendant listing fails
// to read (at the first level or below), and when a claim lands during the
// walk (the close's --if-assignee ” guard exits 13). A stub bd plays the
// tracker: show answers an open unassigned child, children answers per id,
// and an update with --if-assignee ” after the walk's claim exits 13.
func TestStepBackCloseKeepsOnUnreadableOrClaimedDuringTheWalk(t *testing.T) {
	t.Parallel()
	needBash(t)
	if _, err := exec.LookPath("jq"); err != nil {
		t.Skip("jq not installed")
	}
	const openBead = `echo '[{"id":"t","parent":"e","status":"open"}]'`
	for _, tc := range []struct{ name, children, want, show string }{
		{"first level unreadable", `[ "$2" = t ] && exit 1; echo '[]'`, "kept t: descendants of t unreadable", ""},
		{"second level unreadable", `case $2 in t) echo '[{"id":"t.1","status":"open"}]';; t.1) exit 1;; *) echo '[]';; esac`, "kept t: descendants of t.1 unreadable", ""},
		{"unparsable listing", `echo 'not json'`, "kept t: descendants of t unparsable", ""},
		{"a child with no fields", `echo '[{}]'`, "kept t: descendants of t unparsable", ""},
		{"an empty array then a truncated one", `printf '[]\n['`, "kept t: descendants of t unparsable", ""},
		{"an empty response", `true`, "kept t: descendants of t unparsable", ""},
		{"a child without a status", `echo '[{"id":"t.1"}]'`, "kept t: descendants of t unparsable", ""},
		{"claimed during the walk", `touch "$STATE/claimed"; echo '[]'`, "kept t: status or claim changed at the close", ""},
		{"unstarted", `echo '[]'`, "closed t", ""},
		// An assignee is null or a string; anything else (false, 0, an
		// array) is no proof the bead is unclaimed (fix-loop-depth 2 review).
		{"a descendant with assignee false", `echo '[{"id":"t.1","status":"open","assignee":false}]'`, "kept t: descendants of t unparsable", ""},
		{"a descendant with assignee 0", `echo '[{"id":"t.1","status":"open","assignee":0}]'`, "kept t: descendants of t unparsable", ""},
		{"a descendant with an array assignee", `echo '[{"id":"t.1","status":"open","assignee":[]}]'`, "kept t: descendants of t unparsable", ""},
		{"a descendant with a null assignee", `case $2 in t) echo '[{"id":"t.1","status":"open","assignee":null}]';; *) echo '[]';; esac`, "closed t", ""},
		{"the bead's own assignee false", `echo '[]'`, "kept t: assignee unreadable", `echo '[{"id":"t","parent":"e","status":"open","assignee":false}]'`},
	} {
		if tc.show == "" {
			tc.show = openBead
		}
		t.Run(tc.name, func(t *testing.T) {
			bin, state := t.TempDir(), t.TempDir()
			stub := `#!/usr/bin/env bash
case $1 in
show) ` + tc.show + ` ;;
children) ` + tc.children + ` ;;
update) for a in "$@"; do [ "$a" = --if-assignee ] && [ -f "$STATE/claimed" ] && exit 13; done; touch "$STATE/closed" ;;
esac
`
			if err := os.WriteFile(filepath.Join(bin, "bd"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", stepBackCloseScript, "stepback-close", "t", "e")
			cmd.Env = append(os.Environ(), "PATH="+bin+":"+os.Getenv("PATH"), "STATE="+state)
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			if got := strings.TrimSpace(string(out)); got != tc.want {
				t.Errorf("printed %q, want %q", got, tc.want)
			}
			_, closed := os.Stat(filepath.Join(state, "closed"))
			if (closed == nil) != (tc.want == "closed t") {
				t.Errorf("closed=%v, want closed only for an unstarted child", closed == nil)
			}
		})
	}
}

// keyLabelSH's keylabel is keptKeyLabel in shell: a comma, a quote, CR, LF and
// a key ID past 200 bytes (spw-zqc round 2).
func TestKeyLabelSHMatchesKeptKeyLabel(t *testing.T) {
	t.Parallel()
	for _, kid := range []string{"bd/blocker/t1/run1", "bd/blocker/t1/run,part", "bd/blocker/t1/a\"b", "bd/blocker/t1/a\rb\nc", "bd/blocker/t1/" + strings.Repeat("r", 195)} {
		out, err := exec.Command("bash", "-c", keyLabelSH+`keylabel "$1"`, "keylabel", kid).Output()
		if err != nil {
			t.Fatal(err)
		}
		if string(out) != keptKeyLabel(kid) {
			t.Errorf("keylabel %q = %q, keptKeyLabel %q", kid, out, keptKeyLabel(kid))
		}
	}
}
