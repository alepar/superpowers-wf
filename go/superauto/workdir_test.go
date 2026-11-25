package superauto

import (
	"fmt"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// treeExemptions are the steps after the integration worktree exists that
// deliberately do not resolve against it, each with its reason. A state is
// exempt as a whole; TestEveryStepResolvesInTheRunTree fails when an entry no
// longer exempts anything.
var treeExemptions = map[string]string{
	"super-design/ApplyPromo": "bd update: the tracker belongs to the base checkout",
	"finish/CleanupStop":      "stop-run-processes names the worktree it is about to remove: a base-checkout operation",
	"finish/CleanupRemove":    "remove-task-worktree removes the worktree, so it cannot run inside it",
	"finish/DiscardRemove":    "remove-task-worktree --discard removes the worktree, so it cannot run inside it",
	"finish/RecordCleanup":    "whether the worktree still exists, and which processes outlive it, are base-checkout facts",
}

// treeViolations lists the steps of states that do not resolve against the run
// tree: a shell.run effect or observation outside {workdir} (or the
// {integrationWorktree}, which a task child uses while its {workdir} is the task worktree), an fsx path or glob dir that
// is not under {workdir}/ or {records}/, a git worktree argument that is "." or empty, and a
// command pinned to the base checkout. A state in exempt is skipped and
// recorded in used.
func treeViolations(def string, states []wf.StateView, exempt map[string]string, used map[string]bool) (found []string, steps int) {
	for _, s := range states {
		key := def + "/" + s.Name
		var bad []string
		check := func(what, line string) {
			steps++
			// Inspect renders path templates with Go quoting. Strip only the
			// marker at the start of a quoted value; retain the root and suffix
			// for the same directory checks used for ordinary paths.
			marker := strings.TrimSuffix(fmt.Sprintf("%q", wf.PathTemplate("x")), `x"`)
			line = strings.ReplaceAll(line, marker, `"`)
			switch {
			case strings.HasPrefix(line, "shell.run"):
				// A record read names {records}/... absolutely and needs no directory.
				if !strings.Contains(line, ` dir="{workdir}"`) && !strings.Contains(line, ` dir="{integrationWorktree}"`) &&
					!(strings.Contains(line, `"{records}/`) && strings.Contains(line, ` dir=""`)) {
					bad = append(bad, what+" "+line)
				}
			case strings.HasPrefix(line, "fsx."):
				if !strings.Contains(line, ` path="{workdir}/`) && !strings.Contains(line, ` dir="{workdir}/`) && !strings.Contains(line, ` path="{records}/`) && !strings.Contains(line, ` dir="{records}/`) {
					bad = append(bad, what+" "+line)
				}
			case strings.HasPrefix(line, "git."):
				if strings.Contains(line, ` worktree="."`) || strings.Contains(line, ` worktree=""`) {
					bad = append(bad, what+" "+line)
				}
			}
		}
		for _, o := range s.Observes {
			check("observes", o)
		}
		for _, e := range s.Edges {
			for _, ef := range e.Effects {
				check("effect", ef)
			}
		}
		if s.Kind == "command" {
			steps++
			if s.Dir != "" && s.Dir != "{workdir}" && s.Dir != "{integrationWorktree}" {
				bad = append(bad, "command runs in "+s.Dir)
			}
		}
		if len(bad) == 0 {
			continue
		}
		if _, ok := exempt[key]; ok {
			used[key] = true
			continue
		}
		for _, b := range bad {
			found = append(found, key+": "+b)
		}
	}
	return found, steps
}

// afterWorkspace is the states of the top-level view declared after the
// Workspace state (P5): the first one that can bind {workdir}.
func afterWorkspace(t *testing.T, states []wf.StateView) []wf.StateView {
	t.Helper()
	for i, s := range states {
		if s.Name == "Workspace" {
			return states[i+1:]
		}
	}
	t.Fatal("the top-level definition has no Workspace state")
	return nil
}

func TestEveryStepResolvesInTheRunTree(t *testing.T) {
	t.Parallel()
	top := wf.Inspect(Definition())
	used := map[string]bool{}
	var found []string
	steps := 0
	add := func(def string, states []wf.StateView) {
		f, n := treeViolations(def, states, treeExemptions, used)
		found, steps = append(found, f...), steps+n
	}
	add(top.Name, afterWorkspace(t, top.States))
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, c := range v.Children {
			add(c.Name, c.States)
			walk(c)
		}
	}
	walk(top)
	for _, f := range found {
		t.Errorf("not resolved in the run tree: %s", f)
	}
	for key, why := range treeExemptions {
		if !used[key] {
			t.Errorf("exemption %q (%s) exempts nothing: remove it", key, why)
		}
	}
	if steps < 100 {
		t.Errorf("only %d steps were checked: the walk is not reaching the definitions", steps)
	}
}

// The checker itself: each kind of step that escapes the tree is reported, and
// one that stays in it is not.
func TestTreeViolationsAreDetected(t *testing.T) {
	t.Parallel()
	type S struct{}
	d := wf.New("probe")
	c := wf.NewCompute[S, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	c.Observes(fsx.Exists("a.md"), shell.Observe(shell.Run("x")), git.Head("."),
		fsx.Exists("{workdir}/ok.md"), shell.Observe(shell.Run("y").In("{workdir}")), git.Head("{integrationWorktree}"),
		fsx.Exists(wf.PathTemplate("{workdir}/typed.md")), fsx.Exists(wf.PathTemplate("{records}/typed.md")),
		shell.Observe(shell.Run("cat", wf.PathTemplate("{records}/typed.md"))),
		fsx.Exists(wf.PathTemplate("outside.md")))
	found, _ := treeViolations("probe", wf.Inspect(d).States, nil, map[string]bool{})
	if len(found) != 4 {
		t.Fatalf("violations %q, want the ordinary and typed fsx paths, the shell dir and the git worktree", found)
	}
	for i, want := range []string{"fsx.exists", "shell.run", "git.head"} {
		if !strings.Contains(found[i], want) {
			t.Errorf("violation %d = %q, want it to name %s", i, found[i], want)
		}
	}
}
