package superauto

import (
	"go/ast"
	"go/parser"
	"go/token"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestEveryScriptHasCodes(t *testing.T) {
	t.Parallel()
	seen := map[string]bool{}
	names := map[string]bool{}
	codesByExit := map[string][]int{}
	for _, s := range allScripts() {
		id := s.name + " " + s.mode
		if seen[id] {
			t.Errorf("duplicate contract %q", id)
		}
		seen[id] = true
		names[s.name] = true
		if !strings.HasPrefix(s.source, "superpowers@34fd607:skills/") && !strings.HasPrefix(s.source, "superpowers-wf:skills/") {
			t.Errorf("%s: source %q is neither pinned to superpowers@34fd607:skills/ nor a fork script under superpowers-wf:skills/", id, s.source)
		}
		if len(s.codes) < 1 {
			t.Errorf("%s: no exit codes", id)
		}
		if s.always != (len(s.codes) == 1 && s.codes[0] == 0) {
			t.Errorf("%s: always=%v but codes=%v", id, s.always, s.codes)
		}
		if prev, ok := codesByExit[s.exit]; ok && !slices.Equal(prev, s.codes) {
			t.Errorf("%s: exit type %s has codes %v here and %v elsewhere", id, s.exit, s.codes, prev)
		}
		codesByExit[s.exit] = s.codes
	}
	for _, n := range []string{
		"step-back-check", "amend-check", "scope-dispositions", "report-verdict", "report-status",
		"findings-ledger", "dispatch-text", "run-marker", "ledger-digest", "run-digest",
		"context-preflight", "already-merged", "stop-run-processes", "remove-task-worktree",
	} {
		if !names[n] {
			t.Errorf("required script %q has no contract", n)
		}
	}
}

// TestAlwaysScripts pins the always-0 scripts named by the spec.
func TestAlwaysScripts(t *testing.T) {
	t.Parallel()
	always := map[string]bool{}
	for _, s := range allScripts() {
		if s.always {
			always[s.name+" "+s.mode] = true
		}
	}
	for _, id := range []string{"context-preflight ", "run-marker register", "run-marker clear", "run-marker prune"} {
		if !always[id] {
			t.Errorf("%q should be an always-0 contract; got %v", id, always)
		}
	}
	if always["run-marker get"] {
		t.Error("run-marker get exits 0/1/2 and must not be always-0")
	}
}

// TestRegistryComplete fails when a Script var is declared in scripts.go but
// missing from allScripts, so the registry cannot silently drift.
func TestRegistryComplete(t *testing.T) {
	t.Parallel()
	f, err := parser.ParseFile(token.NewFileSet(), "scripts.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	declared := 0
	for _, d := range f.Decls {
		g, ok := d.(*ast.GenDecl)
		if !ok || g.Tok != token.VAR {
			continue
		}
		for _, sp := range g.Specs {
			vs := sp.(*ast.ValueSpec)
			for _, v := range vs.Values {
				if cl, ok := v.(*ast.CompositeLit); ok {
					if ix, ok := cl.Type.(*ast.IndexExpr); ok {
						if id, ok := ix.X.(*ast.Ident); ok && id.Name == "Script" {
							declared += len(vs.Names)
						}
					}
				}
			}
		}
	}
	if got := len(allScripts()); got != declared {
		t.Errorf("allScripts has %d entries, scripts.go declares %d Script vars", got, declared)
	}
}

type (
	testCmd struct{}
	endOK   struct{}
	endBad  struct{}
	endRej  struct{}
)

func TestInvokeRoutes(t *testing.T) {
	t.Parallel()
	d := wf.New("t")
	c := Invoke[testCmd](d, StepBackCheck, "<record>")
	ok := wf.NewTerminal[endOK](d, wf.Success)
	bad := wf.NewTerminal[endBad](d, wf.Success)
	rej := wf.NewTerminal[endRej](d, wf.Success)
	c.Route(
		wf.On(StepBackOK, c.To(ok, "ok")),
		wf.On(StepBackBadInput, c.To(bad, "bad input")),
		wf.On(StepBackRejected, c.To(rej, "rejected")),
	)
	for _, p := range d.Assets(fixtureAssets(t)).Lint() {
		if p.Rule == wf.RuleBuild {
			t.Errorf("build problem: %s", p.Msg)
		}
	}
}

// TestInvokeRegistersEnumOnce checks the per-Def cache: two calls of scripts
// sharing an exit type reuse one Enum; another Def gets its own.
func TestInvokeRegistersEnumOnce(t *testing.T) {
	t.Parallel()
	d := wf.New("a")
	a := Invoke[testCmd](d, RunMarkerRegister)
	b := Invoke[endOK](d, RunMarkerClear)
	if a.exits != b.exits {
		t.Error("same exit type on one Def registered two Enums")
	}
	c := Invoke[testCmd](wf.New("b"), RunMarkerRegister)
	if a.exits == c.exits {
		t.Error("distinct Defs share an Enum")
	}
	if a.exits.Name() != "MarkerExit" {
		t.Errorf("enum name = %q, want MarkerExit", a.exits.Name())
	}
}

func TestExitStrings(t *testing.T) {
	t.Parallel()
	if got := StepBackRejected.String(); got != "rejected" {
		t.Errorf("StepBackRejected = %q", got)
	}
	if got := MarkerMiss.String(); got != "miss" {
		t.Errorf("MarkerMiss = %q", got)
	}
}
