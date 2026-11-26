package superauto

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// scopeGraphBdRepo is a throwaway git+bd repository with one epic and three
// open tasks under it: e.1 blocked by e.2, and e.3 free.
func scopeGraphBdRepo(t *testing.T) (dir, root string, rt wf.AdapterRuntime) {
	t.Helper()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir = t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "tg"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	rt = bd.Runtime(bd.Config{})
	create := func(issue bd.Issue) string {
		t.Helper()
		raw, err := rt.Apply(dir, bd.Create(wf.KeyOf(issue.Title), issue))
		if err != nil {
			t.Fatalf("seed %s: %v", issue.Title, err)
		}
		var is bd.Issue
		_ = json.Unmarshal(raw, &is)
		return is.ID
	}
	root = create(bd.Issue{Title: "root", Type: "epic"})
	for _, title := range []string{"one", "two", "three"} {
		create(bd.Issue{Title: title, Type: "task", Parent: root, NoInheritLabels: true, RootLabel: "sp:" + root})
	}
	if _, err := rt.Apply(dir, bd.DepAdd(wf.KeyOf("seed-dep"), root+".1", root+".2", "")); err != nil {
		t.Fatal(err)
	}
	return dir, root, rt
}

// scopeGraphBdTree reads the tracker through the definition's own gate-tree
// script, as ScopeGraphPrepare and ScopeGraphReadBack do.
func scopeGraphBdTree(t *testing.T, dir, root string) gateTree {
	t.Helper()
	var argv []string
	for _, a := range gateTreeObs(root).Desc().Args["argv"].([]string) {
		argv = append(argv, strings.NewReplacer("{"+HostOSParam+"}", "linux", "{"+HostArchParam+"}", "amd64",
			"{"+NetworkParam+"}", "available", "{"+DevicesParam+"}", "").Replace(a))
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("gate tree read: %v", err)
	}
	tree, err := parseGateDump(out)
	if err != nil {
		t.Fatalf("gate tree parse: %v", err)
	}
	return tree
}

// scopeGraphBdApply runs one design-apply effect against the real tracker:
// shell effects through the shell runtime with {workdir} bound to dir, bd
// effects through the engine's bd adapter.
func scopeGraphBdApply(t *testing.T, dir string, rt wf.AdapterRuntime, effect wf.Effect) {
	t.Helper()
	e, ok := effect.(wf.ExternalEffect)
	if !ok {
		t.Fatalf("design apply emitted a non-external effect %T", effect)
	}
	switch e.Adapter {
	case "bd":
		if _, err := rt.Apply(dir, e); err != nil {
			t.Fatalf("bd %s refused: %v", e.Op, err)
		}
	case "shell":
		args := map[string]any{}
		for k, v := range e.Args {
			args[k] = v
		}
		args["dir"] = dir
		e.Args = args
		raw, err := shell.Runtime(shell.Config{}).Apply(dir, e)
		if err != nil {
			t.Fatalf("shell effect: %v", err)
		}
		var result shell.Result
		if err := json.Unmarshal(raw, &result); err != nil || result.Exit != 0 {
			argv, _ := e.Args["argv"].([]string)
			t.Fatalf("tracker refused %v: exit %d: %s", argv[3:min(len(argv), 5)], result.Exit, result.Stderr)
		}
	default:
		t.Fatalf("unexpected adapter %s", e.Adapter)
	}
}

// Every tracker call shape a scoped design apply can emit (create, update,
// add and remove dependency, supersede, close by drop) runs against the real
// bd binary and reads back as the approved delta. An argument combination bd
// rejects fails here, not at ScopeGraphApply in a run (r3-sol-reliability:
// bd 1.3.1 refuses create --id with --parent).
func TestScopeGraphEffectsAgainstRealBd(t *testing.T) {
	t.Parallel()
	dir, root, rt := scopeGraphBdRepo(t)
	one, two, three, added := root+".1", root+".2", root+".3", root+".4"
	before := scopedTrackerBaseline(scopeGraphBdTree(t, dir, root))
	description := "Deliverable: Route findings.\nAcceptance:\n- [ ] Run the routing check."
	plan := designGraphPlan{Ops: []designGraphOp{
		{Kind: "create-task", ID: added, Parent: root, Behavior: "Route findings.", Acceptance: "routing check passes",
			Needs: []string{"routing table"},
			Item: &designGraphTask{Title: "Route findings", Description: description, Size: leafSizeForTest(),
				Owns: []string{"routing table"}, SeamClass: "P"}},
		{Kind: "update-task", ID: three, Parent: root, Behavior: "Tighten three.", Acceptance: "three check passes",
			Item: &designGraphTask{Title: "three, tightened", Description: description, Size: leafSizeForTest(),
				Consumes: []string{"routing table"}}},
		{Kind: "add-dependency", ID: three, Endpoint: added, Artifact: "routing table", Behavior: "Three waits for routing."},
		{Kind: "remove-dependency", ID: one, Endpoint: two, Behavior: "One no longer waits for two."},
		{Kind: "supersede-task", ID: two, Endpoint: added, Behavior: "Routing replaces two."},
	}}
	if err := designGraphCheckPlan(plan, scopeGraphBdTree(t, dir, root), false); err != nil {
		t.Fatalf("contract plan is not a valid proposal: %v", err)
	}
	effects := designGraphEffects(root, "receipt", plan)
	for _, effect := range effects {
		scopeGraphBdApply(t, dir, rt, effect)
	}
	if err := verifyDesignGraphWrite(before, scopeGraphBdTree(t, dir, root), plan); err != nil {
		t.Fatalf("approved delta did not read back: %v", err)
	}
	// An apply resumed after a crash replays every effect; each is idempotent.
	for _, effect := range effects {
		scopeGraphBdApply(t, dir, rt, effect)
	}
	if err := verifyDesignGraphWrite(before, scopeGraphBdTree(t, dir, root), plan); err != nil {
		t.Fatalf("replayed delta did not read back: %v", err)
	}
}

// A step-back drop closes an unstarted child of the named parent.
func TestScopeGraphDropAgainstRealBd(t *testing.T) {
	t.Parallel()
	dir, root, rt := scopeGraphBdRepo(t)
	before := scopedTrackerBaseline(scopeGraphBdTree(t, dir, root))
	plan := designGraphPlan{Drop: []string{root + ".3"}, Parent: root}
	if err := designGraphCheckPlan(plan, scopeGraphBdTree(t, dir, root), false); err != nil {
		t.Fatalf("drop plan is not a valid proposal: %v", err)
	}
	for _, effect := range designGraphEffects(root, "receipt", plan) {
		scopeGraphBdApply(t, dir, rt, effect)
	}
	if err := verifyDesignGraphWrite(before, scopeGraphBdTree(t, dir, root), plan); err != nil {
		t.Fatalf("approved drop did not read back: %v", err)
	}
}
