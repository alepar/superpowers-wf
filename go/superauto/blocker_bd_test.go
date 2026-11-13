package superauto

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The Blocker states' effects, applied to a real bd tracker (section B): the
// blocked task leaves bd ready and so does its dependent; closing the blocker
// bead, the human's "cause cleared", makes the task ready again, and the
// blocker bead itself is never work for the run.
func TestBlockerEffectsAgainstRealBd(t *testing.T) {
	for _, tool := range []string{"bd", "git"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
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

	// What Blocker and BlockerEdge apply, bound for this task.
	blocker := apply(bd.Create(bd.IssueKey("blocker", task.ID+"/run1"), bd.Issue{Title: "blocker: " + task.ID, Type: "task", Labels: []string{"blocker"},
		Description: strings.ReplaceAll(strings.ReplaceAll(blockerDescription, "{id}", task.ID), "{reason}", "network unavailable")}))
	label := strings.NewReplacer("{id}", task.ID, "{run}", "run1").Replace(blockerKeyLabel())
	raw, err := rt.Read(dir, bd.ListByLabel(label).Desc())
	var found []bd.Issue
	if err != nil || json.Unmarshal(raw, &found) != nil || len(found) != 1 || found[0].ID != blocker.ID {
		t.Fatalf("BlockerEdge's lookup by %s found %+v (%v), want %s", label, found, err, blocker.ID)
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
