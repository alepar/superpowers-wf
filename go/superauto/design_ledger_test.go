package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestDesignFixLedger(t *testing.T) {
	t.Parallel()
	a, b, c, d := roastIn("§ Goal", "a", "Should-fix"), roastIn("§ Data", "b", "Blocking"), roastIn("§ API", "c", "Should-fix"), roastIn("§ Ops", "d", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{a, b, c, d})
	out := designFixLedger(l, fixOut{
		Claimed:   []string{a.ID, "unknown"},
		HandOff:   []fixHandOff{{Entry: b.ID, Bead: "spw-9"}},
		Deferrals: []fixDeferral{{Entry: c.ID, Reason: "infeasible: needs a vendor change"}, {Entry: d.ID, Reason: "later"}},
	})
	if e := mustEntry(t, out, a.ID); e.Status != StatusOpen || lastEvent(e) != EventClaimed {
		t.Errorf("claimed %+v", e)
	}
	if e := mustEntry(t, out, b.ID); e.Owner != OwnerCode || e.Bead != "spw-9" || lastEvent(e) != EventHandedOff {
		t.Errorf("handed off %+v", e)
	}
	if e := mustEntry(t, out, c.ID); e.Status != StatusDeferred {
		t.Errorf("deferred %+v", e)
	}
	if e := mustEntry(t, out, d.ID); e.Status != StatusOpen || len(e.History) != 1 {
		t.Errorf("an unclassed deferral changed %+v", e)
	}
	// The hand-off bead (the fixer's, no Seq on its line) is the one that lands.
	merged := []bd.Issue{{ID: "spw-9", Status: bd.Closed, Description: "fix\nentry: " + b.ID}}
	settled := out.Merge(SourceCodeRoast, 1, nil).Settle(OwnerAll, func(e LedgerEntry) (string, string, bool) {
		return defaultLanding(nil, e, merged, "tip")
	})
	if e := mustEntry(t, settled, b.ID); e.Status != StatusApplied || e.Bead != "spw-9" {
		t.Errorf("hand-off settlement %+v", e)
	}
}

// designLedgerWorld serves findings.json from memory and keeps every ledger
// write. onRead runs before each ledger read (to stand in for a roast round's
// own write).
func designLedgerWorld(t *testing.T, l *Ledger, onRead func(*Ledger), leaves ...bd.Issue) (*wftest.World, *[]bd.Issue) {
	return designLedgerWorldWith(t, l, onRead, nil, leaves...)
}

// designLedgerWorldWith is designLedgerWorld with also, when set, called on
// every applied effect first (wftest keeps one apply hook per world).
func designLedgerWorldWith(t *testing.T, l *Ledger, onRead func(*Ledger), also func(wf.ExternalEffect), leaves ...bd.Issue) (*wftest.World, *[]bd.Issue) {
	w := designWorld(leaves...)
	var created []bd.Issue
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if d.Adapter == "shell" && d.Op == "run" {
			if argv, _ := json.Marshal(d.Args["argv"]); strings.Contains(string(argv), `"findings"`) {
				onRead(l)
				out, _ := json.Marshal(shell.Result{Stdout: l.Render()})
				return out, true
			}
		}
		return designScriptReads(d)
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if also != nil {
			also(e)
		}
		if is, ok := keptCreatedIssue(e); ok {
			created = append(created, is)
			return
		}
		switch e.Adapter + "." + e.Op {
		case "shell.run":
			if !strings.Contains(argvString(e), "/"+FindingsPath) {
				return
			}
			s, _ := e.Args["stdin"].(string)
			b, err := base64.StdEncoding.DecodeString(s)
			if err != nil {
				return
			}
			got, err := Parse(string(b))
			if err != nil {
				t.Errorf("ledger write unreadable: %v", err)
				return
			}
			*l = got
		case "bd.create":
			raw, _ := json.Marshal(e.Args["issue"])
			var is bd.Issue
			_ = json.Unmarshal(raw, &is)
			created = append(created, is)
		}
	})
	return w, &created
}

// Site 1: a claim settles to applied only after the next design roast round
// leaves it unconfirmed; the run goes on to the graph pass and ready.
func TestDesignSiteOneSettlesAClaim(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	marked := false
	w, created := designLedgerWorld(t, &l, func(l *Ledger) {
		// The round after the claim judged the spec and did not confirm it again.
		if e, _ := l.Entry(f.ID); !marked && lastEvent(e) == EventClaimed {
			*l, marked = l.Merge(SourceDesignRoast, 2, nil), true
		}
	}, bd.Issue{ID: "l1"})
	steps := append(designThroughCoverage(),
		roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", stepBackLocal()),
		proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true, Claimed: []string{f.ID}}),
		roastRound(Converged, 0, "/records/demo-roast-design-2.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}),
	)
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusApplied || e.FixSHA != "headsha" {
		t.Errorf("entry %+v", e)
	}
	for _, b := range *created {
		if strings.HasPrefix(b.Title, "ledger-kept") {
			t.Errorf("kept bead filed %+v", b)
		}
	}
	// The fix's inline spec amendments are committed on its way out (h3c: they
	// never were, and a later merge lost them).
	committed := false
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "git" && e.Op == "commit" && strings.HasPrefix(fmt.Sprint(e.Key), "design-fix-specs/") &&
			fmt.Sprint(e.Args["paths"]) == "[docs/superpowers/specs/demo]" {
			committed = true
		}
	}
	if !committed {
		t.Error("the design fix's spec edits were not committed")
	}
}

// Site 1 with an entry no fix pass claims (spw-1b4.32): it routes back to the
// spec fixer only while the depth schedule has a fix round left, every
// dispatch followed by a judging round; with the schedule spent it is
// escalated "fix budget spent (round N)", kept Parked with one bead filed and
// no one asked, in an attended run too (fix-loop-depth §5, user ruling
// 2026-11-18), and the design still reaches ready.
func TestDesignSiteOneKeepsAndFilesAtTheBudget(t *testing.T) {
	t.Parallel()
	for _, o := range []Options{{Autonomous: true}, {}} {
		siteOneAtTheBudget(t, o)
	}
}

func siteOneAtTheBudget(t *testing.T, o Options) {
	t.Helper()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	w, created := designLedgerWorld(t, &l, func(*Ledger) {}, bd.Issue{ID: "l1"})
	// At quick depth (2 fix rounds): round 1 confirms it, the own-round fix
	// leaves it unclaimed, round 2 converges; the route-back's fix is the
	// second and last fix round, so round 3's exit finds the schedule spent.
	pre := designThroughCoverage()
	if !o.Autonomous {
		pre = append(append(append([]wftest.Step{}, pre[:3]...), wftest.AnswerAt("TopSplit", "apply")), pre[3:]...)
	}
	steps := append(pre,
		roastRound(NotConverged, 1, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", stepBackLocal()),
		proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(Converged, 0, "/records/demo-roast-design-2.md"),
		proposeStep(f.ID), crossCheckClean(), wftest.SubmitAt("Fix", fixOut{Fixed: true}),
		roastRound(Converged, 0, "/records/demo-roast-design-3.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}))
	tr := runDesignWithParams(t, "", o, w, map[string]string{DepthParam: DepthQuick, DesignRoundsParam: "100"}, steps...)
	if visitsOf(tr, "FindingDecision") != 0 {
		t.Errorf("autonomous %v: the spent schedule asked FindingDecision", o.Autonomous)
	}
	if tr.Terminal() != "DesignReady" && tr.Terminal() != "DesignReview" {
		for _, r := range tr.Journal()[max(0, len(tr.Journal())-6):] {
			t.Logf("%s %s %s", r.Kind, r.State, r.Data)
		}
		t.Fatalf("autonomous %v: terminal %q; route %v", o.Autonomous, tr.Terminal(), tr.Route())
	}
	e := mustEntry(t, l, f.ID)
	// Every spec-fixer dispatch was followed by a design roast round.
	if fixes, rounds := routeVisits(tr, "super-design/Fix"), routeVisits(tr, "super-design/DesignRoast"); fixes != 2 || rounds != 3 {
		t.Errorf("Fix dispatched %d times, DesignRoast %d, want 2 and 3", fixes, rounds)
	}
	// Every fix round, the ledger exit's route-back included, is proposed and
	// cross-checked first (fix-loop-depth §2).
	if p, x := routeVisits(tr, "super-design/FixPropose"), routeVisits(tr, "super-design/FixCrossCheck"); p != 2 || x != 2 {
		t.Errorf("FixPropose %d, FixCrossCheck %d, want 2 each", p, x)
	}
	if e.Status != StatusEscalated || e.Reason != "fix budget spent (round 3)" || !e.Parked || Attempts(e, "design") != 1 {
		t.Errorf("entry %+v", e)
	}
	var kept []bd.Issue
	for _, b := range *created {
		if strings.HasPrefix(b.Title, "ledger-kept") {
			kept = append(kept, b)
		}
	}
	if len(kept) != 1 || !strings.Contains(kept[0].Description, "entry: "+f.ID) {
		t.Errorf("kept beads %+v", kept)
	}
	// The kept bead is created with its complete sp_size in the one keyed
	// step that files it (Codex baseline: kept beads without one stopped
	// design).
	sized := 0
	for _, e := range wftest.Applied(w) {
		if is, ok := keptCreatedIssue(e); ok && is.Title == kept[0].Title {
			var size TaskSize
			sz, _ := keptStdinParts(e)
			if err := json.Unmarshal([]byte(sz), &size); err != nil || validateTaskSize(size) != nil || len(size.OpenQuestions) != 1 {
				t.Errorf("kept size %q: %v", sz, err)
			}
			sized++
		}
	}
	if sized != 1 {
		t.Errorf("kept bead created with its size %d times, want once", sized)
	}
}

// r1-terra seq 1354-1373: the Fix unit was told to run a nested design pass
// over a decision-changing finding, but the Fix state's only exit is the
// re-roast and the unit can dispatch nothing, so both attempts abandoned and
// the design stopped. A decision-changing fix is made inline in the unit: the
// prompt says so and names no nested pass outside the frozen-scope ban, and a
// Fix that amends the decision and claims both findings is accepted and
// re-roasted.
func TestDesignFixDecisionChangeIsCompletable(t *testing.T) {
	t.Parallel()
	skills, _ := promptLintFiles(t)
	raw, err := os.ReadFile(filepath.Join(skills, "super-design", "design-fix-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	_, procedure, _ := strings.Cut(string(raw), "\n## Procedure")
	if strings.Contains(procedure, "nested design pass over") || strings.Contains(procedure, "it may itself promote or nest") {
		t.Error("the Fix procedure still directs a nested design pass the Fix unit cannot run")
	}
	if !strings.Contains(procedure, "changes a decision") || !strings.Contains(procedure, "rewrite the spec's decision") {
		t.Error("the Fix procedure does not tell the unit how to make a decision-changing fix itself")
	}
	if !strings.Contains(procedure, "Assess coverage against the tasks' approved scope before editing them") ||
		!strings.Contains(procedure, "including when that work could be written into an existing bead") {
		t.Error("the Fix procedure does not judge coverage before the rewrite, so a frozen fix can pass new work off as a correction")
	}
	if _, frozen, _ := strings.Cut(string(raw), "## Frozen decomposition"); !strings.Contains(frozen, "do not run a nested design pass") {
		t.Error("the frozen-decomposition rule lost its nested-pass ban")
	}

	fallback := roastIn("§ Playback", "a dumb terminal has no playback fallback", "Should-fix")
	clock := roastIn("§ Playback", "the playback clock starts before the first frame", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{fallback, clock})
	marked := false
	w, _ := designLedgerWorld(t, &l, func(l *Ledger) {
		// The re-roast judges the amended decisions and confirms neither again.
		if e, _ := l.Entry(fallback.ID); !marked && lastEvent(e) == EventClaimed {
			*l, marked = l.Merge(SourceDesignRoast, 2, nil), true
		}
	}, bd.Issue{ID: "l1"})
	steps := append(designThroughCoverage(),
		roastRound(NotConverged, 0, "/records/demo-roast-design-1.md"),
		wftest.SubmitAt("Step1", stepBackLocal()),
		// Under the cross-check (fix-loop-depth 4) a decision-changing fix is
		// a planned change to the spec's decision, applied inline by Fix.
		wftest.SubmitAt("FixPropose", fixPlan{Fixes: []plannedFix{
			{Entry: fallback.ID, Change: "rewrite the playback decision: a dumb terminal falls back to plain output", Files: []string{"docs/superpowers/specs/demo/demo-design.md"}},
			{Entry: clock.ID, Change: "rewrite the playback decision: the clock starts at the first frame", Files: []string{"docs/superpowers/specs/demo/demo-design.md"}}}}),
		crossCheckClean(),
		wftest.SubmitAt("Fix", fixOut{Fixed: true, Claimed: []string{fallback.ID, clock.ID}}),
		roastRound(Converged, 0, "/records/demo-roast-design-2.md"),
		wftest.SubmitAt("GraphJudge", graphProposal{Applied: 1, Proposed: 1}),
	)
	tr := runDesign(t, Options{Autonomous: true}, w, steps...)
	if tr.Terminal() != "DesignReady" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := visitsOf(tr, "Fix"); n != 1 {
		t.Errorf("Fix visited %d times, want one accepted attempt", n)
	}
	for _, id := range []string{fallback.ID, clock.ID} {
		if e := mustEntry(t, l, id); e.Status != StatusApplied {
			t.Errorf("decision-changing finding not settled: %+v", e)
		}
	}
}
