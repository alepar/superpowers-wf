package superauto

import (
	"encoding/json"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// absorbWorld is a redesign world whose cycle has already filed b1 "t1" (a
// replay of the filing, or a partial one), over the given run tree and gate
// dump rows.
func absorbWorld(tree []bd.Issue, dump ...map[string]any) *wftest.World {
	w := newGateWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if gateReadArgs(d) != nil {
			return gateRead(d, dump...)
		}
		return redesignLedgerReads(d)
	})
	wftest.Set(w, bd.Show("e1"), bd.Issue{ID: "e1", Type: "epic"})
	wftest.Set(w, bd.ListByLabel("sp:e1"), tree)
	wftest.Set(w, git.Head("/wt"), "head-after")
	wftest.Set(w, git.RevParse("/wt", amendLastGood), "head-before")
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{{ID: "b1", Title: "t1", Parent: "e1"}})
	return w
}

// absorbOps lists the applied effects of op as "<op> <args>".
func absorbOps(w *wftest.World, op string) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if e.Op == op {
			b, _ := json.Marshal(e.Args)
			out = append(out, op+" "+string(b))
		}
	}
	return out
}

func journalText(tr *wftest.Trace) string {
	var b strings.Builder
	for _, r := range tr.Journal() {
		b.Write(r.Data)
		b.WriteByte('\n')
	}
	return b.String()
}

// Cross-review finding 1: the cycle has filed the replacement (same title,
// right parent) and the old bead is closed, but not by this amendment: no
// supersedes link runs from it to the replacement. A same-titled replacement
// proves creation, not who closed the old bead, so the mapping is dropped and
// journaled and no supersede is written. With the actual link in the tracker
// (a replay of this cycle's own supersede) the mapping stays.
func TestRedesignSupersedeReplayNeedsTheTrackerLink(t *testing.T) {
	t.Parallel()
	tree := []bd.Issue{{ID: "old", Parent: "e1", Status: bd.Closed}}
	plan := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d1"}}, Supersedes: []beadReplacement{{Old: "old", Replacement: "t1"}}}
	row := func(id, status, parent string, deps ...map[string]any) map[string]any {
		return map[string]any{"id": id, "title": id, "status": status, "issue_type": "task", "parent": parent, "dependencies": deps}
	}
	t.Run("closed by something else", func(t *testing.T) {
		w := absorbWorld(tree, row("old", "closed", "e1"), row("b1", "open", "e1"))
		tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
		if tr.Terminal() != "RedesignApplied" {
			t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
		}
		if got := absorbOps(w, "supersede"); len(got) != 0 {
			t.Errorf("supersede written on a bead this amendment did not close: %v", got)
		}
		if !strings.Contains(journalText(tr), "supersedes old: already closed") {
			t.Errorf("the dropped mapping is not journaled as a repair")
		}
	})
	t.Run("closed by this cycle's own supersede", func(t *testing.T) {
		w := absorbWorld(tree, row("old", "closed", "e1", map[string]any{"depends_on_id": "b1", "type": "supersedes"}), row("b1", "open", "e1"))
		tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
		if tr.Terminal() != "RedesignApplied" {
			t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
		}
		if got := absorbOps(w, "supersede"); len(got) != 1 || !strings.Contains(got[0], `"old":"old"`) || !strings.Contains(got[0], `"new":"b1"`) {
			t.Errorf("replay of the cycle's own supersede: %v, want old -> b1 kept", got)
		}
	})
}

// Cross-review finding 3. Two open Integration sweeps under the epic are an
// invalid tree before the amendment touches anything: the cycle refuses it
// at AmendItems, before the designer runs and before the specs commit, naming
// both. One open sweep named in supersedes: is an absorption: the line is
// dropped, the work is filed and the sweep is wired to wait on it.
func TestRedesignRefusesTwoOpenSweepsBeforeTheSpecsCommit(t *testing.T) {
	t.Parallel()
	sweep := func(id string) bd.Issue { return bd.Issue{ID: id, Title: sweepTitlePrefix + " demo", Parent: "e1"} }
	plan := func(olds ...string) BeadPlan {
		p := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d1"}}}
		for _, o := range olds {
			p.Supersedes = append(p.Supersedes, beadReplacement{Old: o, Replacement: "t1"})
		}
		return p
	}
	t.Run("two open sweeps, both named", func(t *testing.T) {
		w := absorbWorld([]bd.Issue{sweep("e1.8"), sweep("e1.9")})
		tr := runRedesign(t, w, planOut(t, plan("e1.8", "e1.9")), wftest.Resume()) // no designer step: the cycle ends first
		if tr.Terminal() != "RedesignAborted" {
			t.Fatalf("terminal %q, want RedesignAborted before anything commits; route %v", tr.Terminal(), tr.Route())
		}
		for _, s := range tr.Route() {
			if strings.HasSuffix(s, "/Started") || strings.HasSuffix(s, "/SpecsCommitted") || strings.HasSuffix(s, "/BeadsFiled") {
				t.Errorf("the cycle reached %s; route %v", s, tr.Route())
			}
		}
		if got := append(absorbOps(w, "commit"), absorbOps(w, "create")...); len(got) != 0 {
			t.Errorf("effects applied before the refusal: %v", got)
		}
		if j := journalText(tr); !strings.Contains(j, "2 open Integration sweeps (e1.8, e1.9)") {
			t.Errorf("the refusal does not name the two sweeps")
		}
	})
	t.Run("one open sweep, named", func(t *testing.T) {
		w := absorbWorld([]bd.Issue{sweep("e1.9")})
		tr := runRedesign(t, w, planOut(t, plan("e1.9")), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
		if tr.Terminal() != "RedesignApplied" {
			t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
		}
		if got := absorbOps(w, "supersede"); len(got) != 0 {
			t.Errorf("the sweep was superseded: %v", got)
		}
		if !strings.Contains(journalText(tr), "no open Integration sweep; dropped") {
			t.Errorf("the dropped sweep line is not journaled")
		}
		deps := absorbOps(w, "dep_add")
		if !slices.ContainsFunc(deps, func(d string) bool { return strings.Contains(d, `"e1.9"`) && strings.Contains(d, `"b1"`) }) {
			t.Errorf("the sweep does not wait on the new work: %v", deps)
		}
	})
}

// Finding 1 against a real bd tracker (bd 1.3.1 accepts a supersede on a bead
// that is already closed and writes the link, so the engine must not send
// one). The old bead is closed by hand and the cycle's replacement is filed
// under the right parent: the tracker holds no supersedes link, and the
// mapping is dropped. After a real supersede of another bead, the same reads
// show the link and that mapping stays.
func TestSupersedeAbsorptionAgainstRealBd(t *testing.T) {
	t.Parallel()
	for _, tool := range []string{"bd", "git", "jq"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	dir := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "ta"}} {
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
	list := func(label string) []bd.Issue {
		t.Helper()
		raw, err := rt.Read(dir, bd.ListByLabel(label).Desc())
		if err != nil {
			t.Fatal(err)
		}
		var v []bd.Issue
		if err := json.Unmarshal(raw, &v); err != nil {
			t.Fatal(err)
		}
		return v
	}
	epic := apply(bd.Create(wf.KeyOf("epic"), bd.Issue{Title: "E", Type: "epic"}))
	root := "sp:" + epic.ID
	in := func(title string, labels ...string) bd.Issue {
		return apply(bd.Create(wf.KeyOf(title), bd.Issue{Title: title, Parent: epic.ID, NoInheritLabels: true, RootLabel: root, Labels: labels}))
	}
	closedByHand, superseded := in("closed by hand"), in("superseded by the cycle")
	cycle := "sp:redesign-design-1"
	newA, newB := in("Replacement A", cycle), in("Replacement B", cycle)
	apply(bd.Close(wf.KeyOf("close"), closedByHand.ID, "done elsewhere"))
	apply(bd.Supersede(wf.KeyOf("supersede"), superseded.ID, newB.ID))

	cmd := exec.Command("bash", "-c", gateTreeScript, "graph-gate-tree", epic.ID, "linux", "amd64", "available", "")
	cmd.Dir = dir
	dump, err := cmd.Output()
	if err != nil {
		t.Fatalf("gate tree read: %v", err)
	}
	gt, err := parseGateDump(dump)
	if err != nil {
		t.Fatal(err)
	}
	links := supersedeLinks(gt)
	if links[superseded.ID] != newB.ID || links[closedByHand.ID] != "" {
		t.Fatalf("supersedeLinks = %v, want only %s -> %s", links, superseded.ID, newB.ID)
	}
	tree, existing := list(root), list(cycle)
	plan := BeadPlan{Items: []WorkItem{{Title: "Replacement A"}, {Title: "Replacement B"}}, Supersedes: []beadReplacement{
		{Old: closedByHand.ID, Replacement: "Replacement A"}, {Old: superseded.ID, Replacement: "Replacement B"}}}
	input := RedesignInput{Loop: LoopDesign, Cycle: 1, EpicID: epic.ID}
	if !closedWithFiledReplacement(plan, tree, existing, input) {
		t.Fatalf("the tracker reads do not show a closed old bead beside a filed replacement: tree %+v, cycle %+v", tree, existing)
	}
	kept, repairs := dropAbsorbedSupersedes(plan, tree, existing, links, input)
	if len(kept.Supersedes) != 1 || kept.Supersedes[0].Old != superseded.ID {
		t.Errorf("kept %+v, want only the mapping the tracker links (%s)", kept.Supersedes, superseded.ID)
	}
	if len(repairs) != 1 || !strings.Contains(repairs[0], "supersedes "+closedByHand.ID+": already closed; dropped") {
		t.Errorf("repairs %v, want the hand-closed bead's mapping dropped", repairs)
	}
	_ = newA
}

func TestRedesignSupersedeReplayUsesTheParentQualifiedReplacement(t *testing.T) {
	t.Parallel()
	tree := []bd.Issue{
		{ID: "e1.2", Type: "epic", Parent: "e1"},
		{ID: "old", Parent: "e1", Status: bd.Closed},
	}
	w := absorbWorld(tree, map[string]any{
		"id": "old", "title": "Old", "status": "closed", "issue_type": "task", "parent": "e1",
		"dependencies": []map[string]any{{"depends_on_id": "foreign", "type": "supersedes"}},
	})
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{
		{ID: "foreign", Title: "t1", Parent: "e1.2"},
		{ID: "actual", Title: "t1", Parent: "e1"},
	})
	plan := BeadPlan{
		Items:      []WorkItem{{Title: "t1", Description: "d1"}},
		Supersedes: []beadReplacement{{Old: "old", Replacement: "t1"}},
	}
	tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	if got := absorbOps(w, "supersede"); len(got) != 0 {
		t.Errorf("superseded a bead already linked to a different replacement: %v", got)
	}
	if tr.Terminal() != "RedesignApplied" || !strings.Contains(journalText(tr), "supersedes old: already closed; dropped") {
		t.Errorf("want the amendment applied with the dropped mapping journaled; terminal %q, route %v", tr.Terminal(), tr.Route())
	}
}

func TestRedesignWiresOnlyTheOpenInEpicSweep(t *testing.T) {
	t.Parallel()
	w := absorbWorld([]bd.Issue{
		{ID: "e1.8", Title: sweepTitlePrefix + " old", Parent: "e1", Status: bd.Closed},
		{ID: "e1.9", Title: sweepTitlePrefix + " current", Parent: "e1", Status: bd.Open},
		{ID: "e2.9", Title: sweepTitlePrefix + " other", Parent: "e2", Status: bd.Open},
	})
	plan := BeadPlan{Items: []WorkItem{{Title: "t1", Description: "d1"}}}
	tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood), roastRound(Converged, 0, "r.md"))
	if tr.Terminal() != "RedesignApplied" {
		t.Errorf("terminal %q, want RedesignApplied; route %v", tr.Terminal(), tr.Route())
	}
	if deps := absorbOps(w, "dep_add"); len(deps) != 1 || !strings.Contains(deps[0], `"e1.9"`) || !strings.Contains(deps[0], `"b1"`) {
		t.Errorf("want only the current in-epic sweep to wait on b1, got %v", deps)
	}
}

func TestRedesignRecordsIdentityRepairDropOfLinkedSupersede(t *testing.T) {
	t.Parallel()
	w := absorbWorld([]bd.Issue{{ID: "old", Parent: "e1", Status: bd.Closed}},
		map[string]any{
			"id": "old", "title": "Old", "status": "closed", "issue_type": "task", "parent": "e1",
			"dependencies": []map[string]any{{"depends_on_id": "b1", "type": "supersedes"}},
		})
	wftest.Set(w, bd.ListByLabel("sp:redesign-design-1"), []bd.Issue{
		{ID: "b1", Title: "t1", Parent: "e1"},
		{ID: "b2", Title: "t2", Parent: "e1"},
	})
	plan := BeadPlan{
		Items:      []WorkItem{{Title: "t1", Description: "d1"}, {Title: "t2", Description: "d2", Parent: "missing"}},
		Supersedes: []beadReplacement{{Old: "old", Replacement: "t1"}},
	}
	repair := identityRepairOut{
		Parents: []identityParent{{Title: "t2", Parent: "e1"}}, DropSupersedes: []string{"old"},
	}
	tr := runRedesign(t, w, planOut(t, plan), amendDraft(AmendWritten, amendLastGood),
		wftest.SubmitAt("BeadsFiledRepair", repair), roastRound(Converged, 0, "r.md"))
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("terminal %q, want RedesignApplied; route %v", tr.Terminal(), tr.Route())
	}
	if got := absorbOps(w, "supersede"); len(got) != 0 {
		t.Errorf("repair dropped the mapping but wiring applied it: %v", got)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 1 || !strings.Contains(entries[0], "supersedes old: line dropped by the identity repair") {
		t.Fatalf("want a gap recording the repair's explicit drop, got %q", entries)
	}
	if strings.Contains(entries[0], "old is not superseded") {
		t.Errorf("the gap contradicts the existing tracker link: %q", entries[0])
	}
}
