package superauto

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// spTracker is a fresh git repo with a bd tracker, for the record tests.
type spTracker struct {
	t   *testing.T
	dir string
	rt  wf.AdapterRuntime
}

func newSPTracker(t *testing.T, prefix string) spTracker {
	t.Helper()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", prefix}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	return spTracker{t: t, dir: dir, rt: bd.Runtime(bd.Config{})}
}

func (w spTracker) apply(e wf.ExternalEffect) bd.Issue {
	w.t.Helper()
	raw, err := w.rt.Apply(w.dir, e)
	if err != nil {
		w.t.Fatalf("apply %s: %v", e.Op, err)
	}
	var is bd.Issue
	_ = json.Unmarshal(raw, &is)
	return is
}

// sh runs script with args in the tracker, stdin given; it returns stdout and
// the exit code.
func (w spTracker) sh(stdin, script string, args ...string) (string, string, int) {
	w.t.Helper()
	cmd := exec.Command("bash", append([]string{"-c", script}, args...)...)
	cmd.Dir = w.dir
	cmd.Env = append(os.Environ(), "BEADS_ACTOR=")
	cmd.Stdin = strings.NewReader(stdin)
	var out, errb strings.Builder
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	code := 0
	if x, ok := err.(*exec.ExitError); ok {
		code = x.ExitCode()
	} else if err != nil {
		w.t.Fatal(err)
	}
	return out.String(), errb.String(), code
}

func (w spTracker) show(id string) bd.Issue {
	w.t.Helper()
	raw, err := w.rt.Read(w.dir, bd.Show(id).Desc())
	if err != nil {
		w.t.Fatal(err)
	}
	var is bd.Issue
	_ = json.Unmarshal(raw, &is)
	return is
}

// blockerCreate is the Blocker state's create, bound for task id in run.
func blockerCreate(id, run, cause string) wf.ExternalEffect {
	return bd.Create(wf.KeyOf("bd", "blocker", id, run), bd.Issue{Title: "blocker: " + id, Type: "task", Labels: []string{"blocker"},
		Description: strings.NewReplacer("{id}", id, "{reason}", cause).Replace(blockerDescription),
		Metadata:    spMetadata(spData{Kind: spKindBlocker, Task: id, Run: run, Cause: cause})})
}

// lookup is BlockerEdge's read (blockerListScript) of task id's blockers in
// run, decoded.
func (w spTracker) lookup(id, run string) ([]bd.Issue, error) {
	w.t.Helper()
	out, stderr, code := w.sh("", blockerListScript, "blocker-list", id, run, strings.NewReplacer("{id}", id, "{run}", run).Replace(blockerKeyID()))
	return decodeBlockerList(shell.Result{Exit: code, Stdout: out, Stderr: stderr})
}

func blockerIDs(bs []bd.Issue) []string {
	var out []string
	for _, b := range bs {
		out = append(out, b.ID)
	}
	return out
}

// sw-xjwn slice 5b, vision's conditions a-e: the run finds its blocker by the
// record bd.Create writes with it, through the task's blocks edge and the
// blocker label, never by key label text.
func TestBlockerRecordLookupAgainstRealBd(t *testing.T) {
	t.Parallel()
	w := newSPTracker(t, "tr")
	epic := w.apply(bd.Create(wf.KeyOf("epic"), bd.Issue{Title: "E", Type: "epic"}))
	task := w.apply(bd.Create(wf.KeyOf("task"), bd.Issue{Title: "task", Parent: epic.ID, NoInheritLabels: true, RootLabel: "sp:" + epic.ID}))

	// (c) The window between the create and BlockerEdge's dep_add: the run is
	// killed after the create. The resumed run's create is done by the
	// adapter's Check (no second bead), and its lookup finds the blocker by
	// the label path, before any edge exists.
	create := blockerCreate(task.ID, "run1", "network unavailable")
	b := w.apply(create)
	if st, err := w.rt.Check(w.dir, create); err != nil || st != wf.EffectDone {
		t.Fatalf("resumed create: %v %v, want done (no second blocker)", st, err)
	}
	found, err := w.lookup(task.ID, "run1")
	if err != nil || !slices.Equal(blockerIDs(found), []string{b.ID}) {
		t.Fatalf("lookup before the edge = %v (%v), want %s by the label path", blockerIDs(found), err, b.ID)
	}
	if got, ok := blockerFor(found, "network unavailable"); !ok || got.ID != b.ID {
		t.Errorf("blockerFor by the record's cause = %v %v", got.ID, ok)
	}
	w.apply(bd.DepAdd(wf.KeyOf("blocker-edge", task.ID), task.ID, b.ID, ""))
	found, err = w.lookup(task.ID, "run1")
	if err != nil || !slices.Equal(blockerIDs(found), []string{b.ID}) {
		t.Fatalf("lookup after the edge = %v (%v), want %s once (both paths agree)", blockerIDs(found), err, b.ID)
	}
	n := 0
	out, _, _ := w.sh("", `bd list --label blocker --all --limit 0 --json`)
	var all []bd.Issue
	_ = json.Unmarshal([]byte(out), &all)
	for _, x := range all {
		if x.Title == "blocker: "+task.ID {
			n++
		}
	}
	if n != 1 {
		t.Errorf("%d blockers filed for the task, want 1", n)
	}

	// (d) A successor or forked run has its own run id: it finds no blocker
	// of the run it continues (it files a fresh one, deliberately), and
	// refix-facts does not count the earlier run's blocker as its own.
	if found, err := w.lookup(task.ID, "run2"); err != nil || len(found) != 0 {
		t.Errorf("run2's lookup = %v (%v), want none: a fork re-files", blockerIDs(found), err)
	}
	before, after, _ := strings.Cut(blockerKeyID(), "{id}")
	facts := func(run string) string {
		t.Helper()
		out, stderr, code := w.sh("", refixFactsScript, "refix-facts", epic.ID, before, after, run)
		if code != 0 {
			t.Fatalf("refix-facts %s: exit %d: %s", run, code, stderr)
		}
		return out
	}
	if f := facts("run1"); !strings.Contains(f, `"owned":true`) || !strings.Contains(f, `"cause":"network unavailable"`) {
		t.Errorf("run1's refix facts = %s, want its own blocker with the record's cause", f)
	}
	if f := facts("run2"); !strings.Contains(f, `"owned":false`) {
		t.Errorf("run2's refix facts = %s, want run1's blocker not owned", f)
	}

	// (b) A second blocker record for the task and run that is not on the
	// task's edge: the edge and the label reads disagree, which is
	// uncertain, never first-wins.
	stray := w.apply(bd.Create(wf.KeyOf("stray"), bd.Issue{Title: "blocker: " + task.ID, Type: "task", Labels: []string{"blocker"},
		Metadata: spMetadata(spData{Kind: spKindBlocker, Task: task.ID, Run: "run1", Cause: "other"})}))
	if _, err := w.lookup(task.ID, "run1"); !errors.Is(err, errBlockerUncertain) {
		t.Errorf("lookup with a stray record = %v, want errBlockerUncertain", err)
	}
	// Retired, it is no longer the run's blocker: the lookups agree again.
	if _, stderr, code := w.sh("", `bd update "$1" --metadata "$2" >/dev/null`, "retire", stray.ID,
		string(spMetadata(spData{Kind: spKindBlocker, Task: task.ID, Run: "run1", Cause: "other", Retired: true}))); code != 0 {
		t.Fatal(stderr)
	}
	if found, err := w.lookup(task.ID, "run1"); err != nil || !slices.Equal(blockerIDs(found), []string{b.ID}) {
		t.Errorf("lookup with the stray retired = %v (%v), want %s", blockerIDs(found), err, b.ID)
	}

	// (a) A record that does not decode is a typed error, not a non-match.
	if _, stderr, code := w.sh("", `bd update "$1" --metadata '{"sp_data":{"v":2,"kind":"blocker"}}' >/dev/null`, "bad", stray.ID); code != 0 {
		t.Fatal(stderr)
	}
	if _, err := w.lookup(task.ID, "run1"); !errors.Is(err, errSPData) {
		t.Errorf("lookup with a version-2 record = %v, want errSPData", err)
	}
}

// (e) A blocker filed before the record is still the run's, matched
// read-only by its key label, title and first line.
func TestLegacyBlockerIsFoundByItsKeyLabel(t *testing.T) {
	t.Parallel()
	w := newSPTracker(t, "tl")
	task := w.apply(bd.Create(wf.KeyOf("task"), bd.Issue{Title: "task"}))
	legacy := w.apply(bd.Create(wf.KeyOf("bd", "blocker", task.ID, "run1"), bd.Issue{Title: "blocker: " + task.ID, Type: "task", Labels: []string{"blocker"},
		Description: "Blocked task: " + task.ID + "\nCause: network unavailable\n\nWhat to do: ..."}))
	found, err := w.lookup(task.ID, "run1")
	if err != nil || !slices.Equal(blockerIDs(found), []string{legacy.ID}) {
		t.Fatalf("legacy lookup = %v (%v), want %s", blockerIDs(found), err, legacy.ID)
	}
	if got, ok := blockerFor(found, "network unavailable"); !ok || got.ID != legacy.ID {
		t.Errorf("blockerFor by the legacy Cause line = %v %v", got.ID, ok)
	}
	lookalike := w.apply(bd.Create(wf.KeyOf("lookalike"), bd.Issue{Title: "blocker: " + task.ID, Labels: []string{"blocker"},
		Description: "Blocked task: " + task.ID + "\nCause: x"}))
	if found, err := w.lookup(task.ID, "run1"); err != nil || slices.Contains(blockerIDs(found), lookalike.ID) {
		t.Errorf("a lookalike without the key label or a record was matched: %v (%v)", blockerIDs(found), err)
	}
}

// A re-fix retires the run's blocker through its record: the bead stays
// closed and keeps its key label, and the next lookup finds none.
func TestRefixRetiresTheBlockerRecord(t *testing.T) {
	t.Parallel()
	w := newSPTracker(t, "tf")
	task := w.apply(bd.Create(wf.KeyOf("task"), bd.Issue{Title: "task"}))
	b := w.apply(blockerCreate(task.ID, "run1", "build red"))
	w.apply(bd.DepAdd(wf.KeyOf("edge"), task.ID, b.ID, ""))
	kid := strings.NewReplacer("{id}", task.ID, "{run}", "run1").Replace(blockerKeyID())
	if out, stderr, code := w.sh("", refixScript, "refix", task.ID, "1", "run1", kid); code != 0 || !strings.Contains(out, "refix "+task.ID) {
		t.Fatalf("refix: exit %d: %s %s", code, out, stderr)
	}
	got := w.show(b.ID)
	d, ok, err := beadSPData(got)
	if err != nil || !ok || !d.Retired || d.Task != task.ID || got.Status != bd.Closed {
		t.Errorf("retired blocker = %+v status %s (%v %v), want its record retired and the bead closed", d, got.Status, ok, err)
	}
	if found, err := w.lookup(task.ID, "run1"); err != nil || len(found) != 0 {
		t.Errorf("lookup after the retirement = %v (%v), want none", blockerIDs(found), err)
	}
	// The next block files a fresh bead: the retired one keeps the key label,
	// so the adapter's Check finds it done; the run's Blocker state reads the
	// lookup (none) and files a create the key reconciles.
	if out, _, code := w.sh("", refixScript, "refix", task.ID, "1", "run1", kid); code != 0 || !strings.Contains(out, "no blocker of this run") {
		t.Errorf("a repeated refix = %q exit %d, want nothing left to retire", out, code)
	}
}

// unlandedScript records the cause in the fix bead's record. A fix bead
// filed before the record is given one from its prefix lines; its
// description is never edited.
func TestUnlandedRecordsTheCauseInTheRecord(t *testing.T) {
	t.Parallel()
	w := newSPTracker(t, "tu")
	desc := "the fix\nCovers: [Should-fix] a.go:1\nentry: aaaaaaaaaaaa seq: 2"
	legacy := w.apply(bd.Create(wf.KeyOf("legacy"), bd.Issue{Title: "fix-code-1: legacy", Description: desc}))
	fresh := w.apply(bd.Create(wf.KeyOf("fresh"), withRecord(bd.Issue{Title: "fix-code-1: fresh", Description: "the fix"},
		spData{Kind: spKindFix, Covers: []string{"[Should-fix] b.go:2"}, Entry: &spEntry{Ref: "bbbbbbbbbbbb", Seq: 3}})))
	for _, b := range []bd.Issue{legacy, fresh} {
		kid := strings.NewReplacer("{id}", b.ID, "{run}", "run1").Replace(blockerKeyID())
		if out, stderr, code := w.sh("merge conflict", unlandedScript, "unlanded", b.ID, "run1", kid); code != 0 {
			t.Fatalf("unlanded %s: exit %d: %s %s", b.ID, code, out, stderr)
		}
	}
	got := w.show(legacy.ID)
	d, ok, err := beadSPData(got)
	want := spData{V: 1, Kind: spKindFix, Covers: []string{"[Should-fix] a.go:1"}, Entry: &spEntry{Ref: "aaaaaaaaaaaa", Seq: 2}, NotLanded: "merge conflict"}
	if err != nil || !ok || d.Kind != want.Kind || !slices.Equal(d.Covers, want.Covers) || d.Entry == nil || *d.Entry != *want.Entry || d.NotLanded != "merge conflict" {
		t.Errorf("legacy bead's record = %+v (%v %v), want %+v", d, ok, err, want)
	}
	if got.Description != desc || got.Status != bd.Closed {
		t.Errorf("legacy bead: description %q status %s, want it unedited and closed", got.Description, got.Status)
	}
	got = w.show(fresh.ID)
	if d, _, err := beadSPData(got); err != nil || d.NotLanded != "merge conflict" || d.Entry == nil || d.Entry.Ref != "bbbbbbbbbbbb" || got.Description != "the fix" {
		t.Errorf("fresh bead = %+v %q (%v), want notLanded added to its record", d, got.Description, err)
	}
	if !unlandedBead(got) {
		t.Error("unlandedBead does not read the record's notLanded")
	}
	if c := notLandedCauses([]bd.Issue{got}); c["bbbbbbbbbbbb"].Cause != "merge conflict" {
		t.Errorf("notLandedCauses = %v", c)
	}
}

// Vision's condition 3 on keptCreate: an unsized kept bead filed through the
// script carries its record and is never ready before its brief gate
// closes.
func TestUnsizedKeptBeadWithRecordIsNeverReadyBeforeItsGate(t *testing.T) {
	t.Parallel()
	w := newSPTracker(t, "tg")
	epic := w.apply(bd.Create(wf.KeyOf("epic"), bd.Issue{Title: "E", Type: "epic"}))
	e := LedgerEntry{ID: "c1", Severity: "Should-fix", Anchor: "timeline, lines 1-2", Text: "colour-mode glyphs", History: []LedgerEvent{{Event: EventKept, Seq: 3}}}
	if size := keptBeadSize(e); !slices.ContainsFunc(size.OpenQuestions, func(q string) bool { return strings.HasPrefix(q, keptUnsizedMarker) }) {
		t.Fatalf("fixture is sized: %+v", size)
	}
	x := keptBeadEffect(epic.ID, e).(wf.ExternalEffect)
	argv := argvOf(x)
	stdin, _ := x.Args["stdin"].(string)
	out, stderr, code := w.sh(stdin, argv[2], argv[3:]...)
	if code != 0 {
		t.Fatalf("kept create: exit %d: %s", code, stderr)
	}
	id := strings.TrimSpace(out)
	got := w.show(id)
	d, ok, err := beadSPData(got)
	if err != nil || !ok || d.Kind != spKindKept || d.Entry == nil || *d.Entry != (spEntry{Ref: e.Ref(), Seq: 3}) {
		t.Fatalf("kept bead's record = %+v (%v %v)", d, ok, err)
	}
	if strings.Contains(got.Description, "entry: ") {
		t.Errorf("kept bead's description carries an entry line: %q", got.Description)
	}
	raw, err := w.rt.Read(w.dir, bd.Ready(epic.ID).Desc())
	if err != nil {
		t.Fatal(err)
	}
	var ready []bd.Issue
	_ = json.Unmarshal(raw, &ready)
	if slices.ContainsFunc(ready, func(b bd.Issue) bool { return b.ID == id }) {
		t.Errorf("the unsized kept bead %s is ready before its gate closed: %v", id, blockerIDs(ready))
	}
	// A replay reconciles by record: nothing filed twice. A bead under the
	// key and title whose record names another entry is refused.
	if out, stderr, code := w.sh(stdin, argv[2], argv[3:]...); code != 0 || strings.TrimSpace(out) != id {
		t.Errorf("replay: %q exit %d %s, want %s", out, code, stderr, id)
	}
	other := slices.Clone(argv[3:])
	other[len(other)-2] = "dddddddddddd"
	if _, stderr, code := w.sh(stdin, argv[2], other...); code == 0 || !strings.Contains(stderr, "a record of another entry") {
		t.Errorf("a bead with another entry's record was reconciled: exit %d %s", code, stderr)
	}
}
