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
)

// A local level set aside after its LocalDecompose blocked keeps the children
// the agent had already filed. On a real tracker: the root epic, one ordinary
// task, the set-aside level (a pending epic, sp:needs-design) with two open
// children, a child someone holds and a grandchild under a child epic, and a
// second pending epic with an open child that was not set aside (as a scope
// freeze leaves one). The code phase's two ready reads are run as it runs
// them: ReadyProbe's script (bash {assets}/super-code/scripts/ready-in-tree
// {epic}) and the Round map's source, the bd adapter's ready read
// (bd.Ready("{epic}")).
//
// Before the set-aside parks them both reads offer the level's children.
// After it they offer neither the children nor the grandchild, and keep the
// ordinary task and the other pending epic's child; the held child is never
// touched; nothing wakes the parked beads; the level and the root are not
// close-eligible; and parked.json makes report-status and readiness read not
// ready, naming them.
func TestSetAsideLevelChildrenAgainstRealBd(t *testing.T) {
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
	pending := func(title, parent string) string {
		return create(title, "--type", "epic", "--parent", parent, "--no-inherit-labels", "--labels", "sp:"+root+",sp:needs-design")
	}
	ordinary := task("ordinary", root)
	level := pending("set-aside level", root)
	left := []string{task("left-1", level), task("left-2", level)}
	held := task("held", level)
	run("bd", "update", held, "--status", "in_progress", "--assignee", "someone")
	sub := create("sub", "--type", "epic", "--parent", level, "--no-inherit-labels", "--labels", "sp:"+root)
	left = append(left, task("grandchild", sub))
	slices.Sort(left)
	other := pending("other pending epic", root)
	otherChild := task("other-child", other)

	script, err := filepath.Abs("../../skills/super-code/scripts/ready-in-tree")
	if err != nil {
		t.Fatal(err)
	}
	probe := func() []string {
		t.Helper()
		var o struct {
			IDs []string `json:"ids"`
		}
		if err := json.Unmarshal([]byte(run("bash", script, root)), &o); err != nil {
			t.Fatal(err)
		}
		return o.IDs
	}
	rt := bd.Runtime(bd.Config{})
	dispatch := func() []string {
		t.Helper()
		raw, err := rt.Read(dir, bd.Ready(root).Desc())
		if err != nil {
			t.Fatal(err)
		}
		var ready []bd.Issue
		if err := json.Unmarshal(raw, &ready); err != nil {
			t.Fatal(err)
		}
		var ids []string
		for _, is := range ready {
			ids = append(ids, is.ID)
		}
		return ids
	}
	offers := func(when string, want, not []string) {
		t.Helper()
		for name, ids := range map[string][]string{"ready-in-tree": probe(), "the bd adapter's ready read": dispatch()} {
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
	// The hazard: unparked, the level's children are ready work.
	offers("before the set-aside", append([]string{ordinary, otherChild}, left...), []string{held})

	// The set-aside's plan, from the tree as DescendSpent reads it.
	got, err := levelChildrenLeft(run("bash", "-c", `set -euo pipefail; bd list --label "sp:$1" --all --json --limit 0 | jq -Sc 'sort_by(.id)'`, "scope-tree", root), run("bash", "-c", levelAncestorsScript, "level-ancestors", root), level)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(got.Park, left) || !slices.Equal(got.Held, []string{held}) {
		t.Fatalf("the level leaves %+v, want %v to park and %s held", got, left, held)
	}
	if text := got.String(); !strings.Contains(text, "deferred: "+strings.Join(left, ", ")) || !strings.Contains(text, "in progress, not deferred: "+held) {
		t.Errorf("gap text %q does not name the deferred and the held children", text)
	}
	// The park of each, by the run's park script; and the held child, were it
	// asked for, is refused by the script's own guard.
	rec, mark := filepath.Join(dir, "records", ParkedPath), "sp:parked:run1"
	park := func(id string) string {
		return strings.TrimSpace(runIn("the local design of "+level+" was left unfinished", "bash", "-c", parkScript, "park", id, ParkTaskStranded, levelChildParkStep, "true", rec, mark))
	}
	for _, id := range left {
		if out := park(id); out != "parked "+id+" ("+ParkTaskStranded+")" {
			t.Errorf("park %s: %s", id, out)
		}
	}
	if out := park(held); !strings.HasPrefix(out, "not parked (changed meanwhile: in_progress/") {
		t.Errorf("park of the held child: %q, want it refused", out)
	}
	state := func(id string) string {
		return strings.TrimSpace(run("bash", "-c", `bd show "$1" --json | jq -c '.[0] | {status, assignee, defer_until, issue_type, labels}'`, "show", id))
	}
	for _, id := range append(slices.Clone(left), held) {
		t.Logf("%s: %s", id, state(id))
	}
	if s := state(held); !strings.Contains(s, `"status":"in_progress"`) || strings.Contains(s, mark) {
		t.Errorf("the held child was touched: %s", s)
	}
	for _, id := range left {
		if s := state(id); !strings.Contains(s, `"status":"deferred"`) || !strings.Contains(s, `"defer_until":null`) {
			t.Errorf("%s is not deferred with no wake date: %s", id, s)
		}
	}
	offers("after the set-aside", []string{ordinary, otherChild}, append(slices.Clone(left), held))

	// The scope freeze leaves both pending epics as they are (each has a
	// child not closed), and the other epic's child stays ready.
	run("bash", "-c", freezePromotionsScript, "freeze", root, "")
	for _, id := range []string{level, other} {
		if s := state(id); !strings.Contains(s, `"issue_type":"epic"`) || !strings.Contains(s, "sp:needs-design") {
			t.Errorf("the freeze changed pending epic %s: %s", id, s)
		}
	}
	offers("after the scope freeze", []string{ordinary, otherChild}, left)

	// Nothing closes over the parked children.
	raw, err := rt.Read(dir, bd.CloseEligible(root).Desc())
	if err != nil {
		t.Fatal(err)
	}
	t.Logf("close-eligible under %s: %s", root, raw)
	var eligible []string
	_ = json.Unmarshal(raw, &eligible)
	if slices.Contains(eligible, root) || slices.Contains(eligible, level) {
		t.Errorf("close-eligible %v lists the root or the set-aside level", eligible)
	}

	// The run's end reads not ready and names them: report-status counts the
	// parked tasks from parked.json, and Go readiness lists each.
	parked, err := os.ReadFile(rec)
	if err != nil {
		t.Fatal(err)
	}
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "records", RunMDPath), clean, 0o644); err != nil {
		t.Fatal(err)
	}
	status := firstLine(run("bash", mustAbs(t, "../../skills/super-auto/scripts/report-status"), filepath.Join(dir, "records", RunMDPath), "--tip", "3f9c2e1"))
	t.Logf("report-status: %s", status)
	// clean.md lists two landed tasks; the three parked ones are counted
	// with them as not landed.
	if status != "status: not ready: partial: 2 of 5 tasks landed" {
		t.Errorf("report-status printed %q, want not ready with the three parked tasks not landed", status)
	}
	ready := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, Parked: string(parked)})
	t.Logf("readiness: ready %v, reasons %q", ready.Ready, ready.ReadyReasons)
	for _, id := range left {
		if ready.Ready || !slices.ContainsFunc(ready.ReadyReasons, func(r string) bool { return strings.Contains(r, id) }) {
			t.Errorf("readiness %v %q does not name parked %s", ready.Ready, ready.ReadyReasons, id)
		}
	}
}
