package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Review round 1, B2: scope facts count open children, and the freeze used
// `bd children` of every status, so a pending epic whose only child is closed
// history stayed an epic the code phase never builds. Against a real tracker
// the freeze turns it back into a task, leaves an epic with an open child and
// an epic outside the root alone, and the read-back names what was converted.
func TestScopeFreezeAgainstRealBd(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	run := func(name string, args ...string) string {
		t.Helper()
		cmd := exec.Command(name, args...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		if err != nil {
			t.Fatalf("%s %v: %v: %s", name, args, err, out)
		}
		return string(out)
	}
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
	other := create("F", "--type", "epic")
	pending := func(title, parent string) string {
		return create(title, "--type", "epic", "--parent", parent, "--no-inherit-labels", "--labels", "sp:"+root+",sp:needs-design")
	}
	closedChild := pending("closed-child", root)
	run("bd", "close", create("history", "--parent", closedChild, "--no-inherit-labels", "--labels", "sp:"+root))
	openChild := pending("open-child", root)
	create("work", "--parent", openChild, "--no-inherit-labels", "--labels", "sp:"+root)
	childless := pending("childless", root)
	// An open child that does not carry the root's label still keeps its
	// parent an epic: the script asks bd for the epic's children, and the
	// read-back must count the same children.
	unlabelled := pending("unlabelled-child", root)
	create("loose", "--parent", unlabelled, "--no-inherit-labels")
	foreign := pending("foreign", other)

	readBack := func() scopeFreezeOut {
		t.Helper()
		o, err := freezeOutcome(root, run("bash", "-c", freezeReadScript, "freeze-read", root))
		if err != nil {
			t.Fatal(err)
		}
		return o
	}
	before := readBack()
	want := []string{closedChild, childless}
	slices.Sort(want)
	if !slices.Equal(before.Failed, want) || len(before.Converted) != 0 {
		t.Fatalf("before the freeze: %+v, want %v still to convert", before, want)
	}
	run("bash", "-c", freezePromotionsScript, "freeze", root, "")
	after := readBack()
	if !slices.Equal(after.Converted, want) || len(after.Failed) != 0 {
		t.Fatalf("after the freeze: %+v, want %v converted and none left", after, want)
	}
	typeOf := func(id string) (string, []string) {
		var rows []struct {
			Type   string   `json:"issue_type"`
			Labels []string `json:"labels"`
		}
		_ = json.Unmarshal([]byte(run("bd", "show", id, "--json")), &rows)
		return rows[0].Type, rows[0].Labels
	}
	for _, id := range want {
		if typ, labels := typeOf(id); typ != "task" || slices.Contains(labels, "sp:needs-design") || !slices.Contains(labels, "sp:frozen-promotion") {
			t.Errorf("%s is %s %v, want a task marked sp:frozen-promotion", id, typ, labels)
		}
	}
	for _, id := range []string{openChild, unlabelled, foreign} {
		if typ, labels := typeOf(id); typ != "epic" || !slices.Contains(labels, "sp:needs-design") || slices.Contains(labels, "sp:frozen-promotion") {
			t.Errorf("%s is %s %v, want it left a pending epic (an open child, or not under the root)", id, typ, labels)
		}
	}
}

// pendingEpicWorld is an autonomous run over its files budget whose tree
// holds p1, a pending epic with one closed child. converts says whether the
// tracker takes the freeze's conversion.
func pendingEpicWorld(t *testing.T, converts bool, mods ...func(p1 map[string]any)) *wftest.World {
	t.Helper()
	w := designWorld()
	frozen := false
	history := ""
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if strings.HasPrefix(e.KeyID(), "scope-freeze/") {
			frozen = converts
		}
		if strings.Contains(argvString(e), "scope-record") {
			v, err := base64.StdEncoding.DecodeString(fmt.Sprint(e.Args["stdin"]))
			if err != nil {
				t.Fatal(err)
			}
			history += string(v) + "\n"
		}
	})
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		argv, _ := json.Marshal(d.Args["argv"])
		text := ""
		switch {
		case strings.Contains(string(argv), `"scope-tree"`), strings.Contains(string(argv), `"freeze-read"`):
			names := make([]string, 81)
			for i := range names {
				names[i] = fmt.Sprintf("file%d.go", i)
			}
			p1 := map[string]any{"id": "p1", "parent": "e1", "issue_type": "epic", "status": "open", "labels": []string{"sp:e1", "sp:needs-design"}, "metadata": map[string]any{"sp_size": map[string]any{"files": []string{"p.go"}}}}
			if frozen {
				p1["issue_type"], p1["labels"] = "task", []string{"sp:e1", "sp:frozen-promotion"}
			}
			for _, m := range mods {
				m(p1)
			}
			rows, _ := json.Marshal([]map[string]any{
				{"id": "c1", "parent": "p1", "issue_type": "task", "status": "closed", "labels": []string{"sp:e1"}},
				{"id": "e1", "issue_type": "epic", "status": "open"},
				p1,
				{"id": "t1", "parent": "e1", "issue_type": "task", "status": "open", "metadata": map[string]any{"sp_size": map[string]any{"files": names}}},
			})
			text = string(rows)
			if strings.Contains(string(argv), `"freeze-read"`) {
				text = `{"tree":` + text + `,"children":{"p1":[]}}`
			}
		case strings.Contains(string(argv), `"scope-history"`):
			text = history
		default:
			return designScriptReads(d)
		}
		out, _ := json.Marshal(shell.Result{Stdout: text})
		return out, true
	})
	return w
}

// The report line is derived from what the freeze did, read back from the
// tree: the ids it converted, and the ids it could not. A pending epic that
// is still an epic with its marker is a gap the run records (so the run is
// not ready), never silence and never "kept as a task".
func TestScopeFreezeIsReadBackAndReported(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		converts bool
		note     string
		gap      bool
	}{
		{"converted", true, "kept as single larger tasks: p1", false},
		{"not converted", false, "could not be turned back into tasks and are still undesigned epics the code phase does not build: p1", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := pendingEpicWorld(t, tc.converts)
			tr := runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()[:3]...)
			if visitsOf(tr, "ScopeFreezeChecked") != 1 || visitsOf(tr, "CoverageRound") != 1 || tr.Terminal() != "" {
				t.Fatalf("terminal %q route %v, want the freeze read back and coverage begun", tr.Terminal(), tr.Route())
			}
			entries := gateLedgerEntries(w)
			if got := len(entries) == 1 && strings.Contains(entries[0], "- [gap] ScopeFreezeChecked could not act:") && strings.Contains(entries[0], "p1"); got != tc.gap || !tc.gap && len(entries) != 0 {
				t.Fatalf("gate ledger %q, want a gap naming p1: %v", entries, tc.gap)
			}
			lines, err := policyFreezeLines(scopeHistoryOf(t, w))
			if err != nil || len(lines) != 1 || !strings.Contains(lines[0], tc.note) {
				t.Fatalf("freeze note %q (%v), want it to say %q", lines, err, tc.note)
			}
			if regexp.MustCompile(`\d+ pending promotions`).MatchString(lines[0]) {
				t.Errorf("the note still counts promotions from before the freeze: %s", lines[0])
			}
			if tc.gap == strings.Contains(lines[0], "No work was dropped") {
				t.Errorf("the note's claim does not match the outcome: %s", lines[0])
			}
		})
	}
}

// Final review, gap 1: a read-back that cannot decode one bead's metadata
// used to return an empty outcome, so a pending epic with a malformed
// sp_owns vanished from it and the freeze read as clean ("No work was
// dropped") with the epic still unbuilt. The outcome reads only what it
// needs of each bead, so the epic is still seen: a gap, and no clean claim.
func TestScopeFreezeReadBackSeesAPendingEpicWithMalformedMetadata(t *testing.T) {
	t.Parallel()
	w := pendingEpicWorld(t, false, func(p1 map[string]any) { p1["metadata"].(map[string]any)["sp_owns"] = "not a list" })
	tr := runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()[:3]...)
	if visitsOf(tr, "ScopeFreezeChecked") != 1 {
		t.Fatalf("terminal %q route %v, want the freeze read back", tr.Terminal(), tr.Route())
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "- [gap] ScopeFreezeChecked could not act:") || !strings.Contains(entries[0], "p1") {
		t.Fatalf("gate ledger %q, want a gap naming p1: the epic is still pending", entries)
	}
	lines, err := policyFreezeLines(scopeHistoryOf(t, w))
	if err != nil || len(lines) != 1 || strings.Contains(lines[0], "No work was dropped") || !strings.Contains(lines[0], "p1") {
		t.Fatalf("freeze note %q (%v), want p1 named and no clean claim", lines, err)
	}
}

// A read-back that cannot be read is an error, never an empty outcome; a
// bead with malformed metadata is still judged.
func TestFreezeOutcomeNeverReadsAnUnreadableTreeAsClean(t *testing.T) {
	t.Parallel()
	for name, raw := range map[string]string{
		"not json":           "{broken",
		"no tree":            `{"children":{}}`,
		"a row unreadable":   `{"tree":[{"id":"r","issue_type":"epic","status":"open"},"oops"],"children":{}}`,
		"a row without id":   `{"tree":[{"issue_type":"epic","status":"open"}],"children":{}}`,
		"children not read":  `{"tree":[{"id":"r","issue_type":"epic","status":"open"},{"id":"p","parent":"r","issue_type":"epic","status":"open","labels":["sp:needs-design"]}],"children":{}}`,
		"tree not an array":  `{"tree":{"id":"r"},"children":{}}`,
		"children malformed": `{"tree":[],"children":[1]}`,
	} {
		if o, err := freezeOutcome("r", raw); err == nil {
			t.Errorf("%s: outcome %+v with no error", name, o)
		}
	}
	raw := `{"tree":[{"id":"r","issue_type":"epic","status":"open"},
		{"id":"p","parent":"r","issue_type":"epic","status":"open","labels":["sp:needs-design"],"metadata":{"sp_owns":"not a list","sp_size":7}},
		{"id":"q","parent":"r","issue_type":"epic","status":"open","labels":["sp:needs-design"]},
		{"id":"x","parent":"elsewhere","issue_type":"epic","status":"open","labels":["sp:needs-design"]}],
		"children":{"p":[],"q":["loose"],"x":[]}}`
	o, err := freezeOutcome("r", raw)
	if err != nil || !slices.Equal(o.Failed, []string{"p"}) || len(o.Converted) != 0 {
		t.Fatalf("outcome %+v, %v: want p failed (malformed metadata does not hide it), q kept by its unlabelled open child, x not judged", o, err)
	}
}
