package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

type exitTestOptions struct {
	Autonomous bool `json:"autonomous"`
}

type (
	ExitStart   struct{}
	ExitFixer   struct{}
	ExitDone    struct{}
	ExitStopped struct{}
)

// exitFixerOut is the test fixer's result: the ledger the next visit reads,
// standing in for whatever the site's fixer and its judging round wrote; ""
// leaves the file as the visit wrote it.
type exitFixerOut struct {
	Ledger string `json:"ledger"`
}

// exitRun drives a one-site definition: Start -> LedgerCheck, with a fixer that
// loops back to it, Done onward and Stopped as the restart stop.
type exitRun struct {
	t       *testing.T
	world   *wftest.World
	beads   []bd.Issue
	created []bd.Issue
	exit    LedgerExitStates
	def     *wf.Def
	auto    bool
}

func newExitRun(t *testing.T, owner Owner, site string, budget int, withFixer, auto bool, l Ledger, beads ...bd.Issue) *exitRun {
	t.Helper()
	t.Chdir(t.TempDir())
	if err := os.MkdirAll("records", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join("records", FindingsPath), []byte(l.Render()), 0o644); err != nil {
		t.Fatal(err)
	}
	r := &exitRun{t: t, world: newGateWorld(), beads: beads, auto: auto}
	d := wf.New("ledgerexit")
	opts := wf.Options[exitTestOptions](d)
	autonomous := wf.Field(opts, func(o *exitTestOptions) *bool { return &o.Autonomous }).Is(true)
	start := wf.NewCompute[ExitStart, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[ExitDone](d, wf.Success)
	stopped := wf.NewTerminal[ExitStopped](d, wf.Stopped)
	in := LedgerExitInputs{
		Owner: owner, Site: func(wf.Ctx) string { return site },
		Onward: done, Restart: stopped,
		EpicBeads: bd.ListByLabel("sp:e1"), Head: git.RevParse(".", "HEAD"),
		Epic:       func(wf.Ctx) string { return "e1" },
		Autonomous: autonomous,
		Parked:     func(c wf.Ctx) bool { return wf.OptionsOf(c, opts).Autonomous },
	}
	var fixer *wf.Agent[ExitFixer, exitFixerOut]
	if withFixer {
		fixer = wf.NewAgent[ExitFixer, exitFixerOut](d)
		in.Fixer, in.Budget = fixer, func(wf.Ctx) int { return budget }
	}
	r.exit = ledgerExit(d, in)
	start.RouteCases(topNext[ExitStart, bool](start.To(r.exit.Check, "start")))
	if withFixer {
		fixer.Spec(wf.PromptText("fix the items in "+inRecords(LedgerWorkItemsPath)),
			wf.Retry[ExitFixer](wf.Const(1), fixer.To(stopped, "fixer failed")).OnClass(wf.Blocked, fixer.To(stopped, "fixer blocked")))
		base := fixer.To(r.exit.Check, "fixed: check again")
		fixer.Route(func(o exitFixerOut, c wf.Ctx) wf.Edge[ExitFixer] {
			if o.Ledger == "" {
				return base
			}
			return base.With(coverageFileEffect(wf.KeyOf("test-ledger", fmt.Sprint(len(o.Ledger)), o.Ledger[len(o.Ledger)/2:][:8]), inRecords(FindingsPath), o.Ledger))
		}, base, base.With(coverageFileEffect(wf.KeyOf("test-ledger", "{n}"), inRecords(FindingsPath), "{ledger}")))
	}
	d.SetPolicy(wf.Policy(r.exit.Policy))
	r.def = d

	gateOnRead(r.world, func(desc wf.ObservationDesc) (json.RawMessage, bool) {
		switch desc.Adapter + "." + desc.Op {
		case "shell.run":
			argv, _ := desc.Args["argv"].([]any)
			if len(argv) == 5 && argv[2] == receiptReadScript {
				b, _ := os.ReadFile(fmt.Sprint(argv[4]))
				out, _ := json.Marshal(wf.RunResult{Stdout: string(b)})
				return out, true
			}
		case "bd.list":
			out, _ := json.Marshal(r.beads)
			return out, true
		case "git.rev_parse":
			return json.RawMessage(`"tip1"`), true
		}
		return nil, false
	})
	wftest.OnApply(r.world, func(e wf.ExternalEffect) {
		if is, ok := keptCreatedIssue(e); ok {
			is.ID = fmt.Sprintf("spw-k%d", len(r.created)+1)
			r.created = append(r.created, is)
			r.beads = append(r.beads, is)
			return
		}
		switch e.Adapter + "." + e.Op {
		case "shell.run":
			var argv []string
			raw, _ := json.Marshal(e.Args["argv"])
			_ = json.Unmarshal(raw, &argv)
			if len(argv) > 3 && argv[3] == "coverage-file" {
				cmd := exec.Command(argv[0], argv[1:]...)
				if s, ok := e.Args["stdin"].(string); ok {
					cmd.Stdin = strings.NewReader(s)
				}
				if out, err := cmd.CombinedOutput(); err != nil {
					t.Errorf("coverage-file: %v\n%s", err, out)
				}
			}
		case "bd.create":
			var is bd.Issue
			raw, _ := json.Marshal(e.Args["issue"])
			_ = json.Unmarshal(raw, &is)
			is.ID = fmt.Sprintf("spw-k%d", len(r.created)+1)
			r.created = append(r.created, is)
			r.beads = append(r.beads, is)
		}
	})
	return r
}

func (r *exitRun) run(steps ...wftest.Step) *wftest.Trace {
	return wftest.New(r.def, wftest.WithOptions(exitTestOptions{Autonomous: r.auto}),
		wftest.WithAssets(skillsRootFor(r.t)), wftest.WithParams(map[string]string{"records": "records", "workdir": ".", NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}),
		wftest.WithWorld(r.world), wftest.WithTB(r.t)).Run(steps...)
}

func (r *exitRun) ledger() Ledger {
	r.t.Helper()
	b, err := os.ReadFile(filepath.Join("records", FindingsPath))
	if err != nil {
		r.t.Fatal(err)
	}
	l, err := Parse(string(b))
	if err != nil {
		r.t.Fatal(err)
	}
	return l
}

func codeEntryLedger(f Finding) Ledger { return NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}) }

// A fixer that changes nothing on every route-back is escalated cap reached
// at the budget, never dropped; the delegation policy keeps it, parks it and
// files one bead.
func TestLedgerExitNoOpRouteBackEscalatesAtBudget(t *testing.T) {
	f := roastIn("a.go:1", "leaks the handle", "Should-fix")
	r := newExitRun(t, OwnerCode, "code-roast", 2, true, true, codeEntryLedger(f))
	tr := r.run(wftest.SubmitAt("ExitFixer", exitFixerOut{}), wftest.SubmitAt("ExitFixer", exitFixerOut{}))
	if tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	e := mustEntry(t, r.ledger(), f.ID)
	if e.Status != StatusEscalated || e.Reason != "cap reached" || !e.Parked || Attempts(e, "code-roast") != 2 || lastEvent(e) != EventKept {
		t.Errorf("entry %+v", e)
	}
	if len(r.created) != 1 || r.created[0].Title != keptBeadTitle(e) || !strings.Contains(r.created[0].Description, "entry: "+f.ID) {
		t.Errorf("kept beads %+v", r.created)
	}
	work, _ := os.ReadFile(filepath.Join("records", LedgerWorkItemsPath))
	if !strings.HasPrefix(string(work), f.ID+" [Should-fix] a.go:1\n  leaks the handle") {
		t.Errorf("work items %q", work)
	}
}

// An undecided contested entry reaches FindingDecision; a human keep-and-file
// keeps it unparked and files its bead; a re-run with that bead open files
// none.
func TestLedgerExitContestedReachesTheGate(t *testing.T) {
	hi, lo := roastIn("a.go:1", "c", "Blocking"), roastIn("a.go:1", "c", "Should-fix")
	l := codeEntryLedger(hi).Merge(SourceFinalReview, 1, []Finding{lo})
	r := newExitRun(t, OwnerCode, "final-review", 2, true, false, l)
	tr := r.run(wftest.Answer(r.exit.Decision, findingKeepAndFile))
	if tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	e := mustEntry(t, r.ledger(), hi.ID)
	if e.Status != StatusEscalated || e.Parked || !strings.HasPrefix(e.Reason, "contested by final-review") || len(r.created) != 1 {
		t.Errorf("entry %+v, beads %+v", e, r.created)
	}
	doc, _ := os.ReadFile(filepath.Join("records", FindingDecisionPath))
	if !strings.Contains(string(doc), hi.ID) {
		t.Errorf("decision file lacks the entry: %s", doc)
	}
	// A re-run: the kept entry is escalated again and needs a decision; the
	// bead its keep filed is still open, so none is filed.
	kept, _ := KeepEntry(mustEntry(t, l, hi.ID), false)
	l = l.Update(kept)
	esc, _ := Escalate(mustEntry(t, l, hi.ID), "contested by final-review: again")
	r2 := newExitRun(t, OwnerCode, "final-review", 2, true, false, l.Update(esc),
		bd.Issue{ID: "spw-1", Status: bd.Open, Description: "x\n" + entryLine(hi.ID, keptSeq(mustEntry(t, l, hi.ID)))})
	r2.run(wftest.Answer(r2.exit.Decision, findingKeepAndFile))
	if len(r2.created) != 0 {
		t.Errorf("re-run filed %+v", r2.created)
	}
}

// A claim whose bead merged settles applied after a later judging round; one
// the round confirmed again stays open and routes back.
func TestLedgerExitSettlesOnlyAnUnconfirmedClaim(t *testing.T) {
	f := roastIn("a.go:1", "c", "Should-fix")
	claimed := codeEntryLedger(f).Attempt("code-roast", []string{f.ID})
	merged := bd.Issue{ID: "spw-7", Status: bd.Closed, Description: "fix\n" + entryLine(f.ID, lastAttemptSeq(mustEntry(t, claimed, f.ID), "code-roast"))}

	r := newExitRun(t, OwnerCode, "code-roast", 3, true, true, claimed.Merge(SourceCodeRoast, 2, nil), merged)
	if tr := r.run(wftest.Resume()); tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if e := mustEntry(t, r.ledger(), f.ID); e.Status != StatusApplied || e.Bead != "spw-7" || e.FixSHA != "tip1" {
		t.Errorf("settled entry %+v", e)
	}

	r = newExitRun(t, OwnerCode, "code-roast", 3, true, true, claimed.Merge(SourceCodeRoast, 2, []Finding{f}), merged)
	tr := r.run(wftest.SubmitAt("ExitFixer", exitFixerOut{Ledger: codeEntryLedger(roastIn("z.go:1", "gone", "Nit")).Render()}))
	if !routed(tr, "ExitFixer") {
		t.Fatalf("a re-confirmed claim did not route back: %v", tr.Route())
	}
	if tr.Terminal() != "ExitDone" {
		t.Errorf("terminal %q", tr.Terminal())
	}
}

// Finish is escalate-only: no fixer, budget 0; every open entry of both owners
// is escalated cap reached and kept.
func TestLedgerExitFinishIsEscalateOnly(t *testing.T) {
	c, d := roastIn("a.go:1", "c", "Should-fix"), roastIn("§ Goal", "d", "Blocking")
	l := codeEntryLedger(c).Merge(SourceDesignRoast, 1, []Finding{d})
	r := newExitRun(t, OwnerAll, "finish", 0, false, true, l)
	if tr := r.run(wftest.Resume()); tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	out := r.ledger()
	for _, id := range []string{c.ID, d.ID} {
		if e := mustEntry(t, out, id); e.Status != StatusEscalated || e.Reason != "cap reached" || !e.Parked {
			t.Errorf("entry %+v", e)
		}
	}
	if len(r.created) != 2 {
		t.Errorf("kept beads %+v", r.created)
	}
}

// decide applies the human's lines; an entry with no line is asked again.
func TestLedgerExitDecideLines(t *testing.T) {
	a, b := roastIn("a.go:1", "a", "Should-fix"), roastIn("b.go:1", "b", "Blocking")
	l := codeEntryLedger(a).Merge(SourceCodeRoast, 1, []Finding{b})
	l = CapEscalate(l, OwnerCode)
	r := newExitRun(t, OwnerCode, "final-review", 2, true, false, l)
	if err := os.WriteFile(filepath.Join("records", FindingDecisionsPath), []byte(a.ID+" defer infeasible: needs a kernel patch\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	tr := r.run(wftest.Answer(r.exit.Decision, findingDecide), wftest.Answer(r.exit.Decision, findingKeepAndFile))
	if tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	out := r.ledger()
	if e := mustEntry(t, out, a.ID); e.Status != StatusDeferred || e.Reason != "infeasible: needs a kernel patch" {
		t.Errorf("deferred entry %+v", e)
	}
	if e := mustEntry(t, out, b.ID); e.Status != StatusEscalated || lastEvent(e) != EventKept || len(r.created) != 1 {
		t.Errorf("entry asked again %+v, beads %+v", e, r.created)
	}
}

// Spec I2 condition 1 (code), r3 finding 6: only a bead filed under an attempt
// or kept event after the latest confirmation settles an entry, and Bead
// records the one that did.
func TestLedgerExitSettlesOnlyAQualifyingBead(t *testing.T) {
	f := roastIn("a.go:1", "c", "Should-fix")
	first := codeEntryLedger(f).Attempt("code-roast", []string{f.ID})
	seq1 := lastAttemptSeq(mustEntry(t, first, f.ID), "code-roast")
	// B1 merged, the next round confirms E again, the route-back files B2.
	again := first.Merge(SourceCodeRoast, 2, []Finding{f}).Attempt("code-roast", []string{f.ID})
	seq2 := lastAttemptSeq(mustEntry(t, again, f.ID), "code-roast")
	judged := again.Merge(SourceCodeRoast, 3, nil)
	b1 := bd.Issue{ID: "spw-1", Status: bd.Closed, Description: entryLine(f.ID, seq1)}
	for name, b2 := range map[string]bd.Issue{
		"B2 open":            {ID: "spw-2", Status: bd.Open, Description: entryLine(f.ID, seq2)},
		"B2 closed unmerged": {ID: "spw-2", Status: bd.Closed, Description: "x"},
		"earlier run":        {ID: "spw-2", Status: bd.Closed, Description: entryLine(f.ID, 9999)},
	} {
		got, _, _ := defaultLanding(nil, mustEntry(t, judged, f.ID), []bd.Issue{b1, b2}, "tip")
		settled := judged.Settle(OwnerCode, func(e LedgerEntry) (string, string, bool) {
			return defaultLanding(nil, e, []bd.Issue{b1, b2}, "tip")
		})
		if e := mustEntry(t, settled, f.ID); e.Status != StatusOpen || got != "" {
			t.Errorf("%s: %+v (landing bead %q)", name, e, got)
		}
	}
	b2 := bd.Issue{ID: "spw-2", Status: bd.Closed, Description: "fix\n" + entryLine(f.ID, seq2)}
	settled := judged.Settle(OwnerCode, func(e LedgerEntry) (string, string, bool) {
		return defaultLanding(nil, e, []bd.Issue{b1, b2}, "tip")
	})
	if e := mustEntry(t, settled, f.ID); e.Status != StatusApplied || e.Bead != "spw-2" {
		t.Errorf("B2 merged: %+v", e)
	}
}

// noLedgerYet answers a harness world's findings-ledger reads with no ledger
// (a run whose roasts confirmed nothing yet) and HEAD of the worktree the
// ledger exits read.
func noLedgerYet(w *wftest.World, records, worktree, head string) {
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "findings", records+"/"+FindingsPath)), shell.Result{})
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "finding-decisions", records+"/"+FindingDecisionsPath)), shell.Result{})
	// No merge recorded in the progress ledger (codeLanding reads it).
	wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", records+"/sdd/E1-plan/progress.md")), shell.Result{})
	noPromotionLedgers(w, records)
	wftest.Set(w, git.RevParse(worktree, "HEAD"), head)
}

// withNoLedger defaults a world's findings-ledger read to no ledger, for the
// "/records" and "records" roots the harnesses use. A test's OnRead hook still
// answers first, so a test that serves its own ledger is unaffected.
func withNoLedger(w *wftest.World) *wftest.World {
	for _, root := range []string{"/records", "records"} {
		wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "findings", root+"/"+FindingsPath)), shell.Result{})
		// No merge recorded in the progress ledger (codeLanding reads it).
		wftest.Set(w, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", root+"/sdd/E1-plan/progress.md")), shell.Result{})
		noPromotionLedgers(w, root)
	}
	return w
}

// noPromotionLedgers answers the report's promotion-ledgers read: none.
func noPromotionLedgers(w *wftest.World, records string) {
	for _, dir := range []string{records, records + "/"} {
		wftest.Set(w, shell.Observe(shell.Run("bash", "-c", promoLedgersScript, "promo-ledgers", dir)), shell.Result{})
	}
}

// spw-1b4.37: a decision's edge files the kept beads before it writes the
// ledger. A failing bd create leaves findings.json without the kept event and
// stops the run at the restart stop; nothing passes the exit.
func TestLedgerExitFailedBeadLeavesNoKeptEvent(t *testing.T) {
	f := roastIn("a.go:1", "c", "Should-fix")
	r := newExitRun(t, OwnerCode, "finish", 0, false, true, codeEntryLedger(f))
	wftest.FailApplyIf(r.world, func(e wf.ExternalEffect) string {
		if _, ok := keptCreatedIssue(e); ok {
			return "bd is down"
		}
		return ""
	})
	tr := r.run(wftest.Resume())
	if tr.Terminal() != "ExitStopped" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	e := mustEntry(t, r.ledger(), f.ID)
	for _, ev := range e.History {
		if ev.Event == EventKept {
			t.Errorf("the ledger recorded a kept event for a bead never filed: %+v", e)
		}
	}
}

// Every ledger write rides an edge that an edge check routes, so a failed
// write stops at the writer's restart stop (or its degraded or blocked
// route); the write itself is a temp file renamed into place, so a partial
// write never leaves malformed JSON (spw-1b4.37).
func TestEveryLedgerWriteIsEdgeChecked(t *testing.T) {
	var defs []wf.DefView
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		defs = append(defs, v)
		for _, c := range v.Children {
			walk(c)
		}
	}
	walk(topView(t))
	walk(wf.Inspect(buildSuperCode(Code(), Finish())))
	n := 0
	for _, v := range defs {
		for _, s := range v.States {
			for _, e := range s.Edges {
				for _, ef := range e.Effects {
					if !strings.Contains(ef, "/"+FindingsPath) || !strings.Contains(ef, "coverage-file") && !strings.Contains(ef, "ledger-round") {
						continue
					}
					n++
					// A failed write stops the edge (its source routes Blocked),
					// or the edge is Optional into a state that reads it back.
					target := findState(t, v, e.To)
					if e.Optional && len(target.Observes) == 0 || !e.Optional && blockedRoute(s) == "" {
						t.Errorf("%s/%s edge %q writes the ledger and a failed write would not stop it (optional %v, blocked route %q)", v.Name, s.Name, e.Label, e.Optional, blockedRoute(s))
					}
				}
			}
		}
	}
	if n == 0 {
		t.Fatal("no ledger write found")
	}
	if !strings.Contains(scopePresentScript, "mktemp") || !strings.Contains(scopePresentScript, "mv -f") {
		t.Error("the ledger write is not a temp file renamed into place")
	}
}

// FindingDecision is asked at most ledgerDecisionRounds times: a person who
// answers decide without settling anything has the rest kept and filed, and
// those entries are parked, so the report lists them under Needs your
// decision (converge A follow-up).
func TestLedgerExitDecisionRoundsCapKeepsAndParks(t *testing.T) {
	b := roastIn("b.go:1", "b", "Blocking")
	l := CapEscalate(codeEntryLedger(b), OwnerCode)
	r := newExitRun(t, OwnerCode, "final-review", 2, true, false, l)
	var steps []wftest.Step
	for range ledgerDecisionRounds {
		steps = append(steps, wftest.Answer(r.exit.Decision, findingDecide)) // no decision lines: asked again
	}
	tr := r.run(steps...)
	if tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	out := r.ledger()
	if e := mustEntry(t, out, b.ID); e.Status != StatusEscalated || lastEvent(e) != EventKept || !e.Parked {
		t.Fatalf("entry %+v, want kept and parked at the cap", e)
	}
	if lines := RenderNeedsDecision(out); len(lines) != 1 || !strings.HasPrefix(lines[0], b.ID) {
		t.Errorf("Needs your decision %v, want the capped entry", lines)
	}
}

// Review round 3: wf binds placeholders inside an effect's key, and bd
// hashes the bound key into the key label. Through the normal keep path, an
// anchor long enough for the sha256 label and ending in a literal {workdir}
// gives a kept create whose bound argv key ID equals its bound effect key,
// and the real script stamps the label bd derives from that bound key.
func TestKeptCreateLabelFromTheBoundKey(t *testing.T) {
	f := roastIn("a.go:1", "leaks the handle", "Should-fix")
	l := codeEntryLedger(f)
	l.Entries[0].Anchor = "a.go:1 " + strings.Repeat("x", 220) + " {workdir}"
	r := newExitRun(t, OwnerCode, "finish", 0, false, true, l)
	tr := r.run(wftest.Resume())
	if tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	var e wf.ExternalEffect
	n := 0
	for _, x := range wftest.Applied(r.world) {
		if _, ok := keptCreatedIssue(x); ok {
			e, n = x, n+1
		}
	}
	if n != 1 {
		t.Fatalf("%d kept creates applied", n)
	}
	argv := argvOf(e)
	if argv[4] != e.KeyID() || strings.Contains(e.KeyID(), "{workdir}") {
		t.Fatalf("argv key ID %q, bound effect key %q", argv[4], e.KeyID())
	}
	want := keptKeyLabel(e.KeyID())
	if !strings.HasPrefix(want, "key:sha256-") {
		t.Fatalf("label %q: the case needs the sha256 form", want)
	}
	// The case discriminates: the label derived before binding is another.
	if !strings.HasSuffix(argv[5], " .") {
		t.Fatalf("bound title %q: {workdir} did not bind to .", argv[5])
	}
	unboundTitle := strings.TrimSuffix(argv[5], " .") + " {workdir}"
	unbound := keptKeyLabel(bd.Create(bd.IssueKey("sp:e1", unboundTitle), bd.Issue{}).KeyID())
	if unbound == want {
		t.Fatalf("the unbound key gives the same label %q: the case does not test binding", want)
	}
	dir := t.TempDir()
	log := filepath.Join(dir, "writes")
	stub := "#!/bin/sh\ncase \"$1\" in\nlist) echo '[]' ;;\ncreate) echo \"$*\" >> '" + log + "'; echo '{\"id\":\"e1.9\"}' ;;\nesac\n"
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
	b, _ := os.ReadFile(log)
	if !strings.Contains(string(b), "--labels sp:e1,"+want+" ") {
		t.Errorf("created with %q, want the label %q bd derives from the bound key", b, want)
	}
}

// Review round 3: a legacy kept bead (filed by an earlier run, open, carrying
// the kept-entry marker, no size) is adopted by the keep decision on the
// normal retry path from the pre-write ledger. The decision files no new bead
// and reconciles the adopted one by id.
func TestKeptAdoptedLegacyBeadIsSized(t *testing.T) {
	f := roastIn("a.go:1", "leaks the handle", "Should-fix")
	first := newExitRun(t, OwnerCode, "finish", 0, false, true, codeEntryLedger(f))
	if tr := first.run(wftest.Resume()); tr.Terminal() != "ExitDone" || len(first.created) != 1 {
		t.Fatalf("first run: terminal %q, created %+v", tr.Terminal(), first.created)
	}
	legacy := first.created[0]
	legacy.ID, legacy.Status = "e1.7", bd.Open
	r := newExitRun(t, OwnerCode, "finish", 0, false, true, codeEntryLedger(f), legacy)
	tr := r.run(wftest.Resume())
	if tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if len(r.created) != 0 {
		t.Errorf("a new kept bead was filed beside the adopted one: %+v", r.created)
	}
	reconciled := 0
	for _, x := range wftest.Applied(r.world) {
		if a := argvOf(x); x.Adapter == "shell" && len(a) == 6 && a[3] == "ledger-kept-size" && a[4] == "e1.7" && a[5] == "e1" {
			var size TaskSize
			sz, _ := x.Args["stdin"].(string)
			if err := json.Unmarshal([]byte(sz), &size); err != nil || validateTaskSize(size) != nil {
				t.Errorf("reconcile size %q: %v", sz, err)
			}
			reconciled++
		}
	}
	if reconciled != 1 {
		t.Errorf("adopted legacy bead reconciled %d times, want once; applied %v", reconciled, appliedOps(r.world))
	}
}

// Final review: the same legacy bead moved under another epic (it still
// carries the run's root label and the kept-entry marker) is not this run's.
// The decision neither sizes it nor lets it suppress filing: the in-epic
// kept bead is filed.
func TestKeptForeignLegacyBeadIsNotAdopted(t *testing.T) {
	f := roastIn("a.go:1", "leaks the handle", "Should-fix")
	first := newExitRun(t, OwnerCode, "finish", 0, false, true, codeEntryLedger(f))
	if tr := first.run(wftest.Resume()); tr.Terminal() != "ExitDone" || len(first.created) != 1 {
		t.Fatalf("first run: terminal %q, created %+v", tr.Terminal(), first.created)
	}
	foreign := first.created[0]
	foreign.ID, foreign.Status, foreign.Parent = "foreign.7", bd.Open, "foreign"
	r := newExitRun(t, OwnerCode, "finish", 0, false, true, codeEntryLedger(f), foreign)
	if tr := r.run(wftest.Resume()); tr.Terminal() != "ExitDone" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	for _, x := range wftest.Applied(r.world) {
		if a := argvOf(x); x.Adapter == "shell" && len(a) > 4 && a[3] == "ledger-kept-size" {
			t.Errorf("a size write was scheduled outside the run: %v", a[3:5])
		}
	}
	if len(r.created) != 1 || r.created[0].Parent != "e1" {
		t.Errorf("the in-epic kept bead was not filed: %+v", r.created)
	}
}

// keptReconcileScript against a stub bd: an unsized or "null"-sized bead is
// sized, a sized one is kept; every run prints the id.
func TestKeptReconcileScript(t *testing.T) {
	const size = `{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}`
	for _, tc := range []struct {
		name, shown string
		write       bool
	}{
		{"no metadata", `[{"id":"e.1","parent":"e"}]`, true},
		{"stored null", `[{"id":"e.1","parent":"e","metadata":{"sp_size":"null"}}]`, true},
		{"declared", `[{"id":"e.1","parent":"e","metadata":{"sp_size":{"files":["a.go"],"criteria":2,"interfaces":[],"open_questions":[]}}}]`, false},
		{"declared as a string", `{"id":"e.1","parent":"e","metadata":{"sp_size":"{\"files\":[],\"criteria\":1,\"interfaces\":[],\"open_questions\":[]}"}}`, false},
		{"moved to another epic", `[{"id":"e.1","parent":"foreign"}]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "writes")
			shown := filepath.Join(dir, "shown.json")
			if err := os.WriteFile(shown, []byte(tc.shown), 0o644); err != nil {
				t.Fatal(err)
			}
			expandingBdStub(t, dir, log, "", "/dev/null", shown)
			cmd := exec.Command("bash", "-c", keptReconcileScript, "ledger-kept-size", "e.1", "e")
			cmd.Stdin = strings.NewReader(size)
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if moved := strings.Contains(tc.shown, "foreign"); moved {
				if err == nil {
					t.Fatalf("sized a bead under another epic: %q", out)
				}
			} else if err != nil || string(out) != "e.1\n" {
				t.Fatalf("%v: %q", err, out)
			}
			b, _ := os.ReadFile(log)
			if wrote := strings.Contains(string(b), `update e.1 --metadata {"sp_size":`+size+`}`); wrote != tc.write {
				t.Errorf("wrote %v (%q), want %v", wrote, b, tc.write)
			}
		})
	}
}

// fix-replan review round 1, item 1: a fix bead Code closed unlanded (its
// "not landed:" line) is a qualifying closed bead with no merge. It never
// settles its entry as applied, at the ledger exit or in the roast's
// disposition, even after a later judging round left the finding out: the
// entry stays open (or becomes a limitation), never fixed.
func TestAnUnlandedFixBeadNeverSettlesItsEntry(t *testing.T) {
	f := roastIn("a.go:1", "c", "Should-fix")
	l := codeEntryLedger(f).Attempt("code-roast", []string{f.ID})
	seq := lastAttemptSeq(mustEntry(t, l, f.ID), "code-roast")
	judged := l.Merge(SourceCodeRoast, 2, nil)
	b := bd.Issue{ID: "spw-1", Status: bd.Closed, Title: "fix-code-1: " + f.ID,
		Description: "fix\n" + entryLine(f.ID, seq) + "\n\n" + unlandedLinePrefix + "task spw-1: stage Implement blocked: needs a transport"}
	if got, _, ok := defaultLanding(nil, mustEntry(t, judged, f.ID), []bd.Issue{b}, "tip"); ok || got != "" {
		t.Errorf("defaultLanding counts the unlanded bead %q as landed", got)
	}
	settled := judged.Settle(OwnerCode, func(e LedgerEntry) (string, string, bool) {
		return defaultLanding(nil, e, []bd.Issue{b}, "tip")
	})
	if e := mustEntry(t, settled, f.ID); e.Status != StatusOpen {
		t.Errorf("settled %+v, want open", e)
	}
	// The roast's disposition, even with a merge record for the bead.
	fb := topFixBeads{Items: []topPunchItem{{Key: f.Keys[0], Entry: f.ID, Seq: seq}}}
	d := codeFixSettlement(fb, CodeDrainedOutcome, landingEvidence{Beads: []bd.Issue{b}, BeadsOK: true, Ledger: l, LedgerOK: true, Merged: map[string]bool{"spw-1": true}}, 1)
	if len(d.Applied) != 0 {
		t.Errorf("disposition applied %v for an unlanded fix bead", d.Applied)
	}
}
