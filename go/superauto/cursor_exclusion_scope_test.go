package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// foreignLabelledWorld is a design world whose sp:e1 listing also returns
// x.sub: an open pending epic of another tree (parent x) carrying a stale
// sp:e1 label. The cursor selects it until the run's exclusion list names it.
func foreignLabelledWorld() *wftest.World {
	foreign := bd.Issue{ID: "x.sub", Parent: "x", Type: "epic", Status: bd.Open, Labels: []string{"sp:e1", "sp:needs-design"}}
	row := map[string]any{"id": "x.sub", "title": "x.sub", "parent": "x", "issue_type": "epic", "status": "open", "labels": foreign.Labels, "metadata": map[string]any{}}
	w := designWorld()
	wftest.Set(w, bd.ListByLabel("sp:e1"), []bd.Issue{foreign})
	selected, excluded := false, false
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if a := argvOf(e); len(a) > 5 && a[3] == "cursor-exclude" && a[5] == "x.sub" {
			excluded = true
		}
	})
	result := func(stdout string) (json.RawMessage, bool) {
		out, _ := json.Marshal(shell.Result{Stdout: stdout})
		return out, true
	}
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		args, _ := json.Marshal(d.Args)
		switch {
		case strings.Contains(string(args), "local-cursor"):
			if excluded {
				return result("next: none · depth: 0 · count: 1 · tripwire: none\n")
			}
			selected = true
			return result("next: x.sub · depth: 1 · count: 1 · tripwire: none\n[{\"id\":\"x.sub\"}]")
		case strings.Contains(string(args), `"cursor-excluded"`):
			if excluded {
				return result("x.sub\n")
			}
			return result("")
		case strings.Contains(string(args), `"scope-tree"`):
			raw, _ := json.Marshal([]map[string]any{{"id": "e1", "issue_type": "epic", "status": "open"}, row})
			return result(string(raw))
		case gateReadArgs(d) != nil && selected && !excluded:
			// Only the cursor's correction is shown the bead: the graph gate's
			// own outside-tree rule is not this test's subject.
			return gateRead(d, row)
		}
		return designScriptReads(d)
	})
	return w
}

// Post-cap review, finding 1: the run-local exclusion reached the cursor
// only. Scope admission read the same sp:<root> listing, failed its ancestry
// walk on the excluded bead and stopped the run. The exclusion applies to the
// scope facts too: the run is admitted and goes on, with its gap recorded and
// nothing written to the bead.
func TestScopeAdmissionSkipsTheRunsExcludedBeads(t *testing.T) {
	t.Parallel()
	w := foreignLabelledWorld()
	tr := runDesign(t, Options{Autonomous: true}, w, designThroughCoverage()...)
	if !routeHas(tr, "CursorSetAside") {
		t.Fatalf("route %v, want the foreign bead excluded first", tr.Route())
	}
	if tr.Terminal() == "DesignStopped" || !routeHas(tr, "CoverageRound") {
		t.Fatalf("terminal %q, want the run admitted past ScopeAdmission into coverage; route %v", tr.Terminal(), tr.Route())
	}
	for _, e := range wftest.Applied(w) {
		if a := argvOf(e); len(a) > 2 && a[0] == "bd" && a[2] == "x.sub" {
			t.Errorf("tracker write to the foreign bead: %v", a)
		}
	}
	if entries := gateLedgerEntries(w); len(entries) != 1 || !strings.Contains(entries[0], "x.sub") {
		t.Errorf("gate ledger %q, want the one exclusion recorded as a gap", entries)
	}
}

func TestScopeTreeWithoutExcluded(t *testing.T) {
	t.Parallel()
	raw := `[{"id":"r","issue_type":"epic","status":"open"},{"id":"x.task","parent":"x","issue_type":"task","status":"open","labels":["sp:r","sp:needs-design"]}]`
	if _, err := collectScopeFacts("r", raw); err == nil {
		t.Fatal("the fixture must fail the ancestry walk unfiltered")
	}
	got, err := scopeTreeWithout(raw, cursorExcludedIDs("x.task\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if f, err := collectScopeFacts("r", got); err != nil || f.Counts.Epics != 1 {
		t.Fatalf("facts %+v err %v, want the root alone counted", f, err)
	}
	if same, _ := scopeTreeWithout(raw, cursorExcludedIDs("")); same != raw {
		t.Errorf("no exclusion must leave the snapshot byte for byte, got %s", same)
	}
	// A frozen scope is not broken by an excluded bead that appears, moves or
	// reopens after the freeze: it was never this run's work.
	before := `[{"id":"r","issue_type":"epic","status":"open"}]`
	if err := checkFrozenScope(before, raw); err == nil {
		t.Fatal("the fixture must break the frozen scope unfiltered")
	}
	if err := checkFrozenScope(before, got); err != nil {
		t.Errorf("frozen scope with the bead excluded: %v", err)
	}
}
