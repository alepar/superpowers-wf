package superauto

import (
	"encoding/base64"
	"encoding/json"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

const amendFixturePath = "docs/superpowers/specs/demo/demo-design.md"

func amendDiffFixture(base, head, diff, text string) string {
	if diff == "" {
		return base + "\n" + head + "\n\x00"
	}
	return base + "\n" + head + "\n" + head + "\n\x00" + amendFixturePath + "\x00" +
		strings.ReplaceAll(diff, "s.md", amendFixturePath) + "\x00" + text + "\x00"
}

const site2Spec = "# Spec\n\n## Goal\n\ngoal text\n\n## Data\n\ndata text\n"

// site2World is redesignWorld with an in-memory findings.json and a given spec
// diff (the amend's lastGood..HEAD).
func site2World(t *testing.T, l *Ledger, diff string) *wftest.World {
	return site2WorldDiff(t, l, func() string { return diff })
}

// site2WorldDiff is site2World whose spec diff is read from diff on each read.
func site2WorldDiff(t *testing.T, l *Ledger, diff func() string) *wftest.World {
	w := redesignWorld()
	created := false
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
		if d.Adapter == "bd" && d.Op == "list" && strings.HasPrefix(d.Args["label"].(string), "sp:redesign-") && !created {
			return json.RawMessage(`[]`), true
		}
		if d.Adapter == "shell" && d.Op == "run" {
			argv, _ := json.Marshal(d.Args["argv"])
			switch {
			case strings.Contains(string(argv), `"findings"`):
				out, _ := json.Marshal(shell.Result{Stdout: l.Render()})
				return out, true
			case strings.Contains(string(argv), `"amend-cycle-diff"`):
				out, _ := json.Marshal(shell.Result{Stdout: diff()})
				return out, true
			case strings.Contains(string(argv), `"amend-diff"`):
				base, head := headH1, headH2
				if strings.Contains(string(argv), `amendSecondLastGood`) {
					base, head = headH2, headH3
				}
				out, _ := json.Marshal(shell.Result{Stdout: amendDiffFixture(base, head, diff(), site2Spec)})
				return out, true
			}
		}
		return redesignLedgerReads(d)
	})
	wftest.OnApply(w, func(e wf.ExternalEffect) {
		if e.Op == "create" {
			created = true
		}
		if a := argvOf(e); e.Adapter == "shell" && len(a) > 4 && a[3] == "coverage-file" && strings.HasSuffix(a[4], "/"+FindingsPath) {
			b, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
			got, err := Parse(string(b))
			if err != nil {
				t.Errorf("ledger write: %v", err)
				return
			}
			*l = got
		}
	})
	return w
}

func claimedDraft(lastGood string, claimed ...string) wftest.Step {
	return wftest.SubmitAt("Started", AmendDraft{Status: AmendWritten, LastGood: lastGood, Claimed: claimed,
		Amend: AmendRecord{Loop: LoopDesign, Cycle: 1}})
}

func TestSiteTwoNoOpAmendDoesNotSpendAScopedSlot(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	asRecorded(l, &f)
	w := site2World(t, &l, "")
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), claimedDraft(amendLastGood))
	if tr.Terminal() != "RedesignApplied" || routeVisits(tr, "redesign-cycle/Started") != 1 {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if n := routeVisits(tr, "redesign-cycle/AmendRoast"); n != 0 {
		t.Errorf("a no-op amend ran %d amend roasts", n)
	}
	result := amendResult(t, tr)
	if result.AmendRounds != 0 || result.Base != headH1 || result.Head != "" {
		t.Errorf("no-op amendment should expose its base without a landed revision or spent roast: %+v", result)
	}
	e := mustEntry(t, l, f.ID)
	if e.Status == StatusApplied || Attempts(e, "amend-design-1") != 0 {
		t.Errorf("no-op settled or dispatched unrelated finding: %+v", e)
	}
}

// A claimed entry whose section the amend did not touch is in the amend
// roast's Delta; a claim that a judging round then leaves unconfirmed settles
// applied.
func TestSiteTwoClaimedUntouchedSectionIsJudged(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	asRecorded(l, &f)
	diff := diffOf(strings.Replace(site2Spec, "data text", "old data", 1), site2Spec) // only Data changed
	w := site2World(t, &l, diff)
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), claimedDraft(amendLastGood, f.ID), roastRound(Converged, 0, "r.md"))
	var in RoastInput
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "AmendRoast" {
			var spawn struct {
				Input RoastInput `json:"input"`
			}
			if err := tr.DecodeValue(j.Data, &spawn); err != nil {
				t.Fatal(err)
			}
			in = spawn.Input
		}
	}
	if in.Cycle == nil || !slices.Equal(in.Cycle.Sections[amendFixturePath], []string{"Goal", "Data"}) {
		t.Errorf("amend scope %+v, want the changed Data and the claimed Goal", in.Cycle)
	}
	if in.Cycle != nil && slices.Contains(in.Cycle.Reviewed, f.ID) {
		t.Errorf("unlanded claim was sent as a reviewed fix: %v", in.Cycle.Reviewed)
	}
	// The fake roast wrote no mark or current findings. The existing claim
	// remains unresolved and cannot itself open a follow-up batch.
	if e := mustEntry(t, l, f.ID); e.Status == StatusApplied || Attempts(e, "amend-design-1") != 0 {
		t.Errorf("entry %+v", e)
	}
	if routeVisits(tr, "redesign-cycle/Started") != 1 {
		t.Errorf("unexpected route-back to the designer: %v", tr.Route())
	}
}

// A rejected amend whose specs are restored claims nothing: the claims are
// written only after the specs commit.
func TestSiteTwoRestoredAmendLeavesEntriesOpen(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	asRecorded(l, &f)
	w := site2World(t, &l, "")
	wftest.Exit(w, int(AmendRejected), "bash", "-c", amendCheckSpecsScript)
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), claimedDraft(amendLastGood, f.ID), claimedDraft(amendLastGood, f.ID))
	if tr.Terminal() != "RedesignAborted" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if e := mustEntry(t, l, f.ID); e.Status != StatusOpen || slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventClaimed }) {
		t.Errorf("entry %+v", e)
	}
}

func TestAmendRouteBackNoAmendReturnsToTheExit(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceAmendRoast, 3, []Finding{f})
	asRecorded(l, &f)
	diff := diffOf(strings.Replace(site2Spec, "goal text", "old goal", 1), site2Spec)
	w := site2World(t, &l, diff)
	// The fixer was offered the bounded batch, but did not submit a valid
	// draft. The offer supplies no completed-attempt evidence.
	steps := []wftest.Step{claimedDraft(amendLastGood), scopedRoastResult(RoundFinding{ID: f.ID})}
	steps = append(steps, exhaust(2, claimedDraft(""))...)
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), steps...)
	if tr.Terminal() != "RedesignApplied" || routeVisits(tr, "redesign-cycle/AmendGiveUp") != 1 {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if e := mustEntry(t, l, f.ID); Attempts(e, "amend-design-1") != 1 || isLimitation(e) || len(e.AmendAttempts) != 0 {
		t.Errorf("failed dispatch created a completion receipt: %+v", e)
	}
}

func TestAmendLanded(t *testing.T) {
	t.Parallel()
	goal := roastIn("§ Goal", "g", "Should-fix")
	data := roastIn("§ Data", "d", "Should-fix")
	loose := roastIn("R7", "r", "Should-fix")
	other := roastIn("§ Goal", "o", "Should-fix")
	ids := []string{goal.ID, data.ID, loose.ID}
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{goal, data, loose, other}).Claim(ids)
	diff := diffOf(strings.Replace(site2Spec, "data text", "old data", 1), site2Spec)
	scoped, err := amendSpecChanges(amendDiffFixture("base", "tip", diff, site2Spec), l, ids)
	if err != nil {
		t.Fatal(err)
	}
	if len(scoped.Landed) != 2 || !slices.Contains(scoped.Landed, l.canon(data.ID)) || !slices.Contains(scoped.Landed, l.canon(loose.ID)) {
		t.Errorf("landed %v, want Data's and the unresolvable claim", scoped.Landed)
	}
	if want := []string{"Goal", "Data"}; !slices.Equal(scoped.Sections[amendFixturePath], want) {
		t.Errorf("scope %v, want %v", scoped.Sections, want)
	}
}

func scopedRoastResult(rows ...RoundFinding) wftest.Step {
	return wftest.SubmitAt("fakeRoastRound", RoastResult{Verdict: NotConverged,
		Report: wf.Ref[RoastReport]{Path: "/records/demo-roast-design-3.md"}, RoundFindings: rows})
}

func amendResult(t *testing.T, tr *wftest.Trace) RedesignResult {
	t.Helper()
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSettled && j.State == "redesignRun" {
			var settled struct {
				Result RedesignResult `json:"Result"`
			}
			if err := tr.DecodeValue(j.Data, &settled); err != nil {
				t.Fatal(err)
			}
			return settled.Result
		}
	}
	t.Fatalf("amendment did not settle: %v", tr.Route())
	return RedesignResult{}
}

func TestSiteTwoVerifiesOneFrozenBatchWithoutAnotherRoast(t *testing.T) {
	t.Parallel()
	blocker := roastIn(amendFixturePath+":5", "the transition violates the deadline", "Blocking")
	should := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	unlanded := roastIn(amendFixturePath+":4", "the source is ambiguous", "Should-fix")
	foreign := roastIn("docs/superpowers/specs/other/demo-design.md:5", "similar spec needs cleanup", "Should-fix")
	other := roastIn("§ Data", "legacy claim outside verification", "Should-fix")
	site := "amend-design-1"
	before, first, tip, wGit := verificationAmendCommits(t)
	l := NewLedger().Merge(SourceAmendRoast, 3, []Finding{blocker, should, unlanded, foreign, other})
	asRecorded(l, &blocker, &should, &unlanded, &foreign, &other)
	ids := []string{blocker.ID, should.ID, unlanded.ID, foreign.ID}
	claimed := append(slices.Clone(ids), other.ID)
	initial := l.RequireFixVerification(ids).RouteBack(site, ids).Claim(ids)
	var receipts []FixVerificationReceipt
	for _, id := range ids[:2] {
		_, key, ok := initial.BindFixVerification(id, tip)
		if !ok {
			t.Fatalf("test could not build verification key for %s", id)
		}
		receipt := FixVerificationReceipt{FixVerificationKey: key, Disposition: FixVerified, Evidence: "The exact changed section addresses the claim."}
		if id == blocker.ID {
			receipt.Disposition, receipt.Evidence = FixRegressed, "The revised deadline still regresses the original behavior."
		}
		receipts = append(receipts, receipt)
	}
	w := site2World(t, &l, "")
	wGit(w)
	tr := redesignSimAt(t, w, planOut(t, BeadPlan{}), Options{}, buildAssets()).Run(
		claimedDraft(before), scopedRoastResult(RoundFinding{ID: blocker.ID, Provenance: ProvenanceEarlier},
			RoundFinding{ID: should.ID}, RoundFinding{ID: unlanded.ID, Provenance: ProvenanceIntroduced},
			RoundFinding{ID: foreign.ID}),
		claimedDraft(first, claimed...), wftest.SubmitAt("ReviewFixes", FixVerificationResult{Receipts: receipts}),
		wftest.CrashAt(wf.JournalChildSettled), wftest.Resume())
	if tr.Terminal() != "RedesignApplied" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "redesign-cycle/AmendRoast", "redesign-cycle/LedgerCheck", "redesign-cycle/AmendRouteBack",
		"redesign-cycle/AmendVerifyFixes", "redesign-cycle/AmendVerificationSettled", "redesign-cycle/RedesignApplied")
	result := amendResult(t, tr)
	if result.AmendRounds != 1 || result.Base != before || result.Head != tip {
		t.Errorf("applied result lost its cycle range or single roast: %+v", result)
	}
	if got := routeVisits(tr, "redesign-cycle/AmendVerifyFixes"); got != 1 {
		t.Errorf("verification dispatched %d times", got)
	}
	if got := routeVisits(tr, "redesign-cycle/AmendRoast"); got != 1 {
		t.Errorf("amend roast dispatched %d times", got)
	}
	var input FixVerificationInput
	for _, j := range tr.Journal() {
		if j.Kind == wf.JournalChildSpawned && j.State == "AmendVerifyFixes" {
			var spawn struct {
				Input FixVerificationInput
			}
			if err := json.Unmarshal(j.Data, &spawn); err != nil {
				t.Fatal(err)
			}
			input = spawn.Input
		}
	}
	if input.CycleBase != before || input.CycleTip != tip || !strings.Contains(input.CycleDiff, "+data text") ||
		!strings.Contains(input.CycleDiff, "+goal text") || strings.Contains(input.CycleDiff, "unrelated later text") {
		t.Errorf("verification did not receive both commits in its cumulative diff: %+v", input)
	}
	instructions := issued(t, tr, "ReviewFixes")
	if len(instructions) != 1 {
		t.Fatalf("expected one verification instruction, got %d", len(instructions))
	}
	prompt := strings.ToLower(instructions[0].Prompt)
	if !strings.Contains(prompt, "regression") || !strings.Contains(prompt, "failure-mode") {
		t.Error("verification did not issue both regression and failure-mode lenses")
	}
	if len(input.Items) != 2 || input.Items[0].ID != blocker.ID || input.Items[1].ID != should.ID {
		t.Errorf("verification did not use the named landed batch: %+v", input.Items)
	}
	for _, item := range input.Items {
		if item.Base != first || item.Tip != tip || !strings.Contains(item.Changes, "+goal text") || strings.Contains(item.Changes, "+data text") {
			t.Errorf("named item did not preserve its exact landed fix evidence: %+v", item)
		}
	}
	if e := mustEntry(t, l, should.ID); e.Status != StatusApplied || e.FixSHA != tip {
		t.Errorf("positive receipt did not settle its landed fix: %+v", e)
	}
	if e := mustEntry(t, l, blocker.ID); e.Status == StatusApplied || e.Severity != "Blocking" ||
		!strings.Contains(verificationNote(e), "regresses") {
		t.Errorf("negative receipt lost an unresolved Blocking finding: %+v", e)
	}
	for _, id := range []string{unlanded.ID, foreign.ID} {
		if e := mustEntry(t, l, id); !isLimitation(e) || len(e.AmendAttempts) != 1 || Attempts(e, site) != 1 {
			t.Errorf("completed unlanded Should-fix was not recorded as a limitation: %+v", e)
		}
	}
	if e := mustEntry(t, l, other.ID); e.Status == StatusApplied || claimSeq(e) > 0 || Attempts(e, site) != 0 {
		t.Errorf("out-of-batch claim or settlement was accepted: %+v", e)
	}
}

// Use real Git patches at both tips while the journal harness supplies the
// rest of the amendment protocol.
func verificationAmendCommits(t *testing.T) (base, first, tip string, configure func(*wftest.World)) {
	t.Helper()
	dir := t.TempDir()
	file := filepath.Join(dir, amendFixturePath)
	gitIn(t, dir, "init", "-q")
	middle := strings.Replace(site2Spec, "goal text", "old goal", 1)
	writeFile(t, file, strings.Replace(middle, "data text", "old data", 1))
	gitIn(t, dir, "add", ".")
	gitIn(t, dir, "commit", "-qm", "baseline")
	base = gitIn(t, dir, "rev-parse", "HEAD")
	writeFile(t, file, middle)
	gitIn(t, dir, "commit", "-qam", "first amendment changes Data")
	first = gitIn(t, dir, "rev-parse", "HEAD")
	// An earlier insertion shifts Goal's lines. The report still names the
	// line in the pre-fix version.
	fixed := strings.Replace(site2Spec, "## Goal", "A short overview.\n\n## Goal", 1)
	writeFile(t, file, fixed)
	gitIn(t, dir, "commit", "-qam", "follow-up fixes Goal")
	tip = gitIn(t, dir, "rev-parse", "HEAD")
	writeFile(t, file, strings.Replace(fixed, "data text", "unrelated later text", 1))
	gitIn(t, dir, "commit", "-qam", "later worktree advance")
	return base, first, tip, func(w *wftest.World) {
		wftest.Set(w, git.Head("/wt"), tip)
		wftest.Set(w, git.RevParse("/wt", base), base)
		wftest.Set(w, git.RevParse("/wt", first), first)
		wftest.WrapRead(w, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
			return func(d wf.ObservationDesc) (json.RawMessage, bool) {
				args := argvOfRead(d)
				if d.Adapter != "shell" || len(args) < 7 || (args[3] != "amend-diff" && args[3] != "amend-cycle-diff") {
					return next(d)
				}
				if args[3] == "amend-diff" {
					args = slices.Clone(args)
					args[5] = tip
					if args[4] == base {
						args[5] = first
					}
				}
				cmd := exec.Command(args[0], args[1:]...)
				cmd.Dir = dir
				out, err := cmd.CombinedOutput()
				if err != nil {
					t.Fatalf("amend Git range %v: %v: %s", args[3:], err, out)
				}
				result, _ := json.Marshal(shell.Result{Stdout: string(out)})
				return result, true
			}
		})
	}
}

func TestAmendWithUnmappedDiffStopsForward(t *testing.T) {
	t.Parallel()
	l := NewLedger()
	w := site2World(t, &l, "unmappable patch")
	tr := runRedesign(t, w, planOut(t, BeadPlan{}), claimedDraft(amendLastGood))
	if tr.Terminal() != "RedesignUnfiled" || routeVisits(tr, "redesign-cycle/AmendRoast") != 0 {
		t.Fatalf("unmapped diff failed to stop forward: %v", tr.Route())
	}
}

func TestDesignAppliedAmendmentSettlesBeforeGraphPass(t *testing.T) {
	t.Parallel()
	state := designState(t, "AmendRounds")
	settles := false
	for _, e := range state.Edges {
		if e.To == "DesignRoast" {
			t.Errorf("applied amendment opened a new broad roast: %+v", e)
		}
		settles = settles || e.To == "LedgerCheck"
	}
	if !settles {
		t.Fatal("applied amendment did not go to the design ledger")
	}
}

func TestAmendRouteBackNoOpRecordsCompletedAttempt(t *testing.T) {
	t.Parallel()
	f := roastIn("§ Goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceAmendRoast, 3, []Finding{f})
	asRecorded(l, &f)
	reads := 0
	w := site2WorldDiff(t, &l, func() string {
		reads++
		if reads == 1 {
			return diffOf(strings.Replace(site2Spec, "goal text", "old goal", 1), site2Spec)
		}
		return ""
	})
	wftest.Set(w, git.RevParse("/wt", amendSecondLastGood), "head-after")
	tr := runRedesign(t, w, planOut(t, BeadPlan{}),
		claimedDraft(amendLastGood), scopedRoastResult(RoundFinding{ID: f.ID, Provenance: ProvenanceEarlier}),
		claimedDraft(amendSecondLastGood))
	if tr.Terminal() != "RedesignApplied" || routeVisits(tr, "redesign-cycle/AmendVerifyFixes") != 0 {
		t.Fatalf("no-op follow-up did not close without a review: %v", tr.Route())
	}
	result := amendResult(t, tr)
	if result.Base != headH1 || result.Head != headH2 {
		t.Errorf("no-op follow-up replaced the first landed revision: %+v", result)
	}
	e := mustEntry(t, l, f.ID)
	if !isLimitation(e) || len(e.AmendAttempts) != 1 || !strings.Contains(e.Reason, "no spec changes committed") {
		t.Errorf("completed no-op attempt lost its limitation evidence: %+v", e)
	}
}
