package superauto

import (
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

// The set-aside finds the level's children by walking each labelled bead's
// parents, and bd's label-filtered list drops a parent that lost the root's
// label: its own children then have a parent the list does not show. On a
// real tracker: the level with a child epic whose label was removed and a
// labelled task under it (the review's shape), a chain two unlabelled epics
// deep, and a labelled task under an unlabelled epic outside the level.
// Every task under the level is parked, at any depth, and after the park
// neither of the code phase's ready reads offers one; the task outside the
// level is never parked and stays ready.
func TestSetAsideAncestryAgainstRealBd(t *testing.T) {
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	t.Setenv("HOME", t.TempDir())
	runIn := func(stdin, name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		cmd.Stdin = strings.NewReader(stdin)
		out, err := cmd.Output()
		if err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
		return string(out)
	}
	run := func(name string, args ...string) string { t.Helper(); return runIn("", name, args...) }
	run("git", "init", "-q")
	run("bd", "init", "--quiet", "--prefix", "ts")
	create := func(title string, args ...string) string {
		var is struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal([]byte(run("bd", append([]string{"create", title, "--json"}, args...)...)), &is)
		if is.ID == "" {
			t.Fatalf("create %s", title)
		}
		return is.ID
	}
	root := create("E", "--type", "epic")
	run("bd", "update", root, "--add-label", "sp:"+root)
	task := func(title, parent string) string {
		return create(title, "--parent", parent, "--no-inherit-labels", "--labels", "sp:"+root)
	}
	// An epic filed with the root's label, which is then removed.
	unlabelled := func(title, parent string, then func(id string)) string {
		id := create(title, "--type", "epic", "--parent", parent, "--no-inherit-labels", "--labels", "sp:"+root)
		then(id)
		run("bd", "update", id, "--remove-label", "sp:"+root)
		return id
	}
	ordinary := task("ordinary", root)
	level := create("set-aside level", "--type", "epic", "--parent", root, "--no-inherit-labels", "--labels", "sp:"+root+",sp:needs-design")
	var grandchild, deep, outside string
	unlabelled("sub", level, func(sub string) { grandchild = task("grandchild", sub) })
	unlabelled("sub-2", level, func(sub string) {
		unlabelled("sub-3", sub, func(sub string) { deep = task("great-grandchild", sub) })
	})
	unlabelled("elsewhere", root, func(other string) { outside = task("outside the level", other) })
	// A parent deleted from the tracker: bd 1.3.1 removes the child's link
	// with it, so the child has no parent and is placed outside the level.
	gone := create("gone", "--type", "epic", "--parent", root, "--no-inherit-labels")
	orphan := task("orphan", gone)
	run("bd", "delete", gone, "--force")
	left := []string{grandchild, deep}
	slices.Sort(left)

	script, err := filepath.Abs("../../skills/super-code/scripts/ready-in-tree")
	if err != nil {
		t.Fatal(err)
	}
	rt := bd.Runtime(bd.Config{})
	offers := func(when string, want, not []string) {
		t.Helper()
		var probe struct {
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal([]byte(run("bash", script, root)), &probe); err != nil {
			t.Fatal(err)
		}
		raw, err := rt.Read(dir, bd.Ready(root).Desc())
		if err != nil {
			t.Fatal(err)
		}
		var ready []bd.Issue
		if err := json.Unmarshal(raw, &ready); err != nil {
			t.Fatal(err)
		}
		var dispatch []string
		for _, is := range ready {
			dispatch = append(dispatch, is.ID)
		}
		for name, ids := range map[string][]string{"ready-in-tree": probe.IDs, "the bd adapter's ready read": dispatch} {
			t.Logf("%s: %s lists %v", when, name, ids)
			for _, id := range want {
				if !slices.Contains(ids, id) {
					t.Errorf("%s: %s does not offer %s: %v", when, name, id, ids)
				}
			}
			for _, id := range not {
				if slices.Contains(ids, id) {
					t.Errorf("%s: %s offers %s as ready work: %v", when, name, id, ids)
				}
			}
		}
	}
	offers("before the set-aside", append([]string{ordinary, outside, orphan}, left...), nil)

	// The set-aside's plan, from the reads as DescendSpent makes them.
	ancestors := run("bash", "-c", levelAncestorsScript, "level-ancestors", root)
	t.Logf("parents the labelled tree does not list: %s", strings.TrimSpace(ancestors))
	got, err := levelChildrenLeft(run("bash", "-c", `set -euo pipefail; bd list --label "sp:$1" --all --json --limit 0 | jq -Sc 'sort_by(.id)'`, "scope-tree", root), ancestors, level)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Park, left) || len(got.Unresolved) != 0 || len(got.Held) != 0 {
		t.Errorf("the level leaves %+v, want %v to park and nothing else: the labelled tasks under its unlabelled child epics, not the task outside the level nor the orphan", got, left)
	}
	rec, mark := filepath.Join(dir, "records", ParkedPath), "sp:parked:run1"
	for _, id := range got.Park {
		if out := strings.TrimSpace(runIn("the local design of "+level+" was left unfinished", "bash", "-c", parkScript, "park", id, ParkTaskStranded, levelChildParkStep, "true", rec, mark)); out != "parked "+id+" ("+ParkTaskStranded+")" {
			t.Errorf("park %s: %s", id, out)
		}
	}
	offers("after the set-aside", []string{ordinary, outside, orphan}, left)
	for _, id := range []string{ordinary, outside, orphan} {
		if st := strings.TrimSpace(run("bash", "-c", `bd show "$1" --json | jq -r '.[0].status'`, "show", id)); st != "open" {
			t.Errorf("%s, outside the level, is %s: want it left open", id, st)
		}
	}
}

// The parent chain alone places a bead. A chain that cannot be followed (a
// parent neither read lists, a parent bd reports missing, a chain that never
// ends) places it neither inside nor outside: an open, unassigned work bead
// on one is parked with the level's own and named apart, and a held one is
// left alone.
func TestLevelChildrenLeftFailsClosedOnAnUnresolvedParent(t *testing.T) {
	const tree = `[
		{"id":"e1","issue_type":"epic","status":"open"},
		{"id":"e1.1","issue_type":"epic","status":"open","parent":"e1"},
		{"id":"in","issue_type":"task","status":"open","parent":"sub"},
		{"id":"held","issue_type":"task","status":"in_progress","assignee":"a","parent":"e1.1"},
		{"id":"out","issue_type":"task","status":"open","parent":"other"},
		{"id":"top","issue_type":"task","status":"open","parent":"e1"},
		{"id":"lost","issue_type":"task","status":"open","parent":"gone"},
		{"id":"lost-held","issue_type":"task","status":"in_progress","assignee":"a","parent":"gone"},
		{"id":"unlisted","issue_type":"task","status":"open","dependencies":[{"type":"parent-child","depends_on_id":"nowhere"}]},
		{"id":"loop-a","issue_type":"task","status":"open","parent":"loop-b"},
		{"id":"loop-b","issue_type":"epic","status":"open","parent":"loop-c"},
		{"id":"closed","issue_type":"task","status":"closed","parent":"gone"}]`
	const ancestors = `[{"id":"sub","parent":"e1.1"},{"id":"other","parent":"e1"},{"id":"gone","missing":true},{"id":"loop-c","parent":"loop-b"}]`
	got, err := levelChildrenLeft(tree, ancestors, "e1.1")
	if err != nil {
		t.Fatal(err)
	}
	if want := []string{"in", "loop-a", "lost", "unlisted"}; !slices.Equal(got.Park, want) {
		t.Errorf("park %v, want %v", got.Park, want)
	}
	if want := []string{"loop-a", "lost", "unlisted"}; !slices.Equal(got.Unresolved, want) {
		t.Errorf("unresolved %v, want %v", got.Unresolved, want)
	}
	if want := []string{"held"}; !slices.Equal(got.Held, want) {
		t.Errorf("held %v, want %v", got.Held, want)
	}
	text := got.String()
	for _, s := range []string{"deferred: in;", "could not place them inside or outside the level (a parent is missing): loop-a, lost, unlisted", "in progress, not deferred: held"} {
		if !strings.Contains(text, s) {
			t.Errorf("gap text %q lacks %q", text, s)
		}
	}
	if _, err := levelChildrenLeft(tree, "", "e1.1"); err == nil {
		t.Error("an empty read of the parents was taken as no parents")
	}
}
