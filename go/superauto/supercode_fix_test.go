package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// supercode's fix-or-menu gate (spec D4, D5): graph assertions, then scripted
// runs of the gate, the fix round, the cap, the no-work route and the filing
// failures. Every run goes through newSuperCodeReportWorld, whose isolate call
// sets the harness env explicitly.

const (
	scFixQuestion = "The final review left open Blocking or Should-fix findings; they are listed in the presented final review. Run a fix round, or go to the finish menu?"
	scFixPark     = "final review not ready: fix round taken without asking"
)

func scShouldFix() FinalReview {
	r := cleanReview()
	r.Findings = []ReviewFinding{{Severity: SeverityShouldFix, Path: repoPath("go/a.go"), Title: "off by one", Detail: "the loop skips the last row"}}
	return r
}

// scByInvocation runs supercode with a Code child whose result depends on the
// invocation id it was launched under ("code", "reenter-1", ...).
func (r *superCodeReportWorld) runBy(t *testing.T, opts Options, results func(invocation string) CodeResult, steps ...wftest.Step) *wftest.Trace {
	t.Helper()
	isolate(t)
	d := wf.New("capture-code")
	s := wf.NewTerminal[CodeDrained](d, wf.Success)
	wf.Yield(s, func(c wf.Ctx) CodeResult { return results(wf.InputOf[CodeInput](c).InvocationID) })
	child := wf.Typed[CodeInput, CodeResult](d)
	return wftest.New(buildSuperCode(child, Finish()), wftest.WithOptions(opts), wftest.WithAssets(r.skills), wftest.WithParams(r.params), wftest.WithWorld(r.world), wftest.WithTB(t)).Run(steps...)
}

func scSpawned(t *testing.T, tr *wftest.Trace) []string {
	t.Helper()
	var out []string
	for _, rec := range records(tr, wf.JournalChildSpawned) {
		var sp wf.ChildSpawnedData
		if err := json.Unmarshal(rec.Data, &sp); err != nil {
			t.Fatal(err)
		}
		if sp.Def != "capture-code" {
			continue
		}
		var in CodeInput
		if err := tr.DecodeValue(sp.Input, &in); err != nil {
			t.Fatal(err)
		}
		out = append(out, in.InvocationID)
	}
	return out
}

func scAutoAnswers(t *testing.T, tr *wftest.Trace) []wf.AutoAnsweredData {
	t.Helper()
	var out []wf.AutoAnsweredData
	for _, rec := range records(tr, wf.JournalAutoAnswered) {
		var a wf.AutoAnsweredData
		if err := json.Unmarshal(rec.Data, &a); err != nil {
			t.Fatal(err)
		}
		if a.Park == scFixPark { // only the fix gate's parks
			out = append(out, a)
		}
	}
	return out
}

func scCreatedTitles(w *wftest.World) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter == "bd" && e.Op == "create" {
			issue, _ := e.Args["issue"].(map[string]any)
			out = append(out, fmt.Sprint(issue["Title"]))
		}
	}
	return out
}

func scCount(route []string, name string) int {
	n := 0
	for _, s := range route {
		if s == name || strings.HasSuffix(s, "/"+name) {
			n++
		}
	}
	return n
}

func scSection(text, heading string) string {
	_, rest, _ := strings.Cut(text, "## "+heading+"\n")
	body, _, _ := strings.Cut(rest, "\n## ")
	return body
}

func scMenuSteps(Options) []wftest.Step {
	// The finish reaches its menu with no answer of its own (it drafts no
	// upstream feedback); Resume drives a run that has no other step.
	return []wftest.Step{wftest.Resume()}
}

// ---------------------------------------------------------------- graph

func TestSuperCodeFixGateGraph(t *testing.T) {
	t.Parallel()
	v := wf.Inspect(SuperCode())

	gate := findState(t, v, "FixGate")
	if gate.Kind != "gate" || gate.Reservation != "policy-answerable" || gate.Question != scFixQuestion {
		t.Errorf("FixGate = kind %q reservation %q question %q", gate.Kind, gate.Reservation, gate.Question)
	}
	if got := strings.Join(v.Enums["fix-gate-answer"], ","); got != "fix,menu" {
		t.Errorf("gate answers %q, want fix,menu", got)
	}
	if len(gate.Presents) != 1 || gate.Presents[0] != "final-review" {
		t.Errorf("FixGate presents %v, want the final review", gate.Presents)
	}
	fix := superCodeEdgeTo(t, gate, "PunchItems")
	if !slices.Contains(fix.Effects, "inc fixRound") {
		t.Errorf("the fix edge effects %v lack inc fixRound", fix.Effects)
	}
	if !slices.Contains(v.Counters, "fixRound") {
		t.Errorf("counters %v lack fixRound", v.Counters)
	}
	// fixRound moves on the fix edge only.
	for _, s := range v.States {
		for _, e := range s.Edges {
			if slices.Contains(e.Effects, "inc fixRound") && !(s.Name == "FixGate" && e.To == "PunchItems") {
				t.Errorf("%s -> %s increments fixRound", s.Name, e.To)
			}
		}
	}

	// The policy row: autonomous runs answer fix, with the park reason; an
	// interactive run has no rule.
	// The site-4 ledger exit adds FindingDecision's keep-and-file rule.
	if len(v.Policy) != 2 || v.Policy[0].Gate != "FixGate" || v.Policy[0].Answer != "fix" ||
		!strings.Contains(v.Policy[0].When, "Autonomous=true") || v.Policy[0].Park != scFixPark ||
		v.Policy[1].Gate != "FindingDecision" || v.Policy[1].Answer != string(findingKeepAndFile) {
		t.Errorf("policy = %+v", v.Policy)
	}

	// Every route out of the final review's verdict ends at the report step or the
	// gate, never at a stop (spec D4's criterion, Test 6).
	check := findState(t, v, "FixGateCheck")
	toReport := 0
	for _, e := range check.Edges {
		switch e.To {
		case "LedgerCheck": // the site-4 ledger exit, then ReportEntry
			toReport++
		case "FixGate":
		default:
			t.Errorf("FixGateCheck edge %q targets %s", e.Label, e.To)
		}
	}
	if toReport != 3 || len(check.Edges) != 4 {
		t.Errorf("FixGateCheck edges %+v, want ready, cap and no-work to the ledger exit and one to FixGate", check.Edges)
	}
	if e := superCodeEdgeTo(t, findState(t, v, "LedgerCheck"), "LedgerOnwardGated"); e.Label != "no open work: onward" {
		t.Errorf("ledger exit onward edge %q", e.Label)
	}
	superCodeEdgeTo(t, gate, "ReportEntry")
	for _, e := range gate.Edges {
		if e.To == "Blocked" || e.To == "CodeBlocked" {
			t.Errorf("FixGate edge %q targets %s", e.Label, e.To)
		}
	}
	superCodeEdgeTo(t, findState(t, v, "FileFixBeads"), "LedgerCheck") // FixLoop's no-work target: the ledger exit

	// A drained re-entry checks the review again. An unresolved requirement
	// conflict reports with acceptance open. Other exits keep the Code stops.
	re := findState(t, v, "ReenterCode")
	want := map[string]string{
		"CodeDrained": "FixGateCheck", "CodeConflictUnresolved": "ReportEntry",
		"CodeBudget": "Budget", "CodeOutage": "Outage", "CodeBlocked": "Blocked", "CodeStalled": "Stalled",
	}
	if len(re.Exits) != len(want) || len(re.Edges) != len(want) {
		t.Errorf("ReenterCode exits %v, edges %v", re.Exits, re.Edges)
	}
	byLabel := make(map[string]string, len(re.Edges))
	for _, e := range re.Edges {
		byLabel[e.Label] = e.To
	}
	for exit, to := range want {
		if got := byLabel[re.Exits[exit]]; got != to {
			t.Errorf("ReenterCode exit %s targets %q, want %s", exit, got, to)
		}
	}
	// Filing and wiring failures stop at Blocked (FixLoop's restart stop): the
	// edges that file and wire are not Optional, and their sources' Blocked
	// routes go to Blocked.
	for from, to := range map[string]string{"FileFixBeads": "FixWire", "FixWire": "FixGated"} {
		s := findState(t, v, from)
		if e := superCodeEdgeTo(t, s, to); e.Optional {
			t.Errorf("%s -> %s is Optional: a failed effect would proceed", from, to)
		}
		if got := blockedRoute(s); got != "Blocked" {
			t.Errorf("%s blocked route %q, want Blocked", from, got)
		}
	}
}

func TestFinalReviewItemsSelectBlockingAndShouldFixOnly(t *testing.T) {
	t.Parallel()
	r := CodeResult{ReviewResult: &FinalReview{Findings: []ReviewFinding{
		{Severity: SeverityBlocking, Path: repoPath("go/b.go"), Title: "drops errors", Detail: "d1"},
		{Severity: SeverityShouldFix, Path: repoPath("go/a.go"), Title: "off by one", Detail: "d2"},
		{Severity: SeverityNit, Path: repoPath("go/c.go"), Title: "naming", Detail: "d3"},
		{Severity: SeverityFYI, Path: repoPath("go/d.go"), Title: "note", Detail: "d4"},
		{Severity: SeverityBlocking, Path: repoPath("evidence/x.md"), Title: "excluded path", Detail: "d5"},
	}}}
	items, deferred := finalReviewItems(r)
	if len(items) != 2 || items[0].Key != FindingKey(repoPath("go/b.go"), "drops errors") || items[0].Title != "drops errors (go/b.go)" ||
		items[0].Description != "d1" || items[0].Location != "go/b.go" || items[1].Location != "go/a.go" {
		t.Errorf("items = %+v", items)
	}
	if want := []string{FindingKey(repoPath("go/c.go"), "naming"), FindingKey(repoPath("go/d.go"), "note")}; !slices.Equal(deferred, want) {
		t.Errorf("deferred = %v, want the Nit and the FYI %v", deferred, want)
	}
	if items, deferred := finalReviewItems(CodeResult{}); items != nil || deferred != nil {
		t.Errorf("no review: items %v deferred %v", items, deferred)
	}
}

// ---------------------------------------------------------------- scripted runs

// Test 1: autonomous, one Should-fix, one fix round, a ready re-review: the
// finish menu with ready true. The answer is the engine's auto_answered record.
func TestSuperCodeAutonomousFixRoundThenReady(t *testing.T) {
	t.Parallel()
	first := scResult(scShouldFix(), scReportTip)
	ready := scResult(cleanReview(), scReportTip)
	r := newSuperCodeReportWorld(t, ready)
	tr := r.runBy(t, Options{Autonomous: true}, func(inv string) CodeResult {
		if inv == "code" {
			return first
		}
		return ready
	}, scMenuSteps(Options{Autonomous: true})...)
	if !atMenu(tr) {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	if got := scSpawned(t, tr); !slices.Equal(got, []string{"code", "reenter-1"}) {
		t.Errorf("Code launches %v, want code then reenter-1", got)
	}
	assertRouteOrder(t, tr.Route(), "FixGateCheck", "FixGate", "PunchItems", "FileFixBeads", "FixWire", "ReenterCode",
		"FixGateCheck", "ReportEntry", "Finish")
	if got := scCount(tr.Route(), "FixGate"); got != 1 {
		t.Errorf("the gate fired %d times, want 1", got)
	}
	answers := scAutoAnswers(t, tr)
	if len(answers) != 1 || answers[0].Answer != "fix" || answers[0].Park != scFixPark {
		t.Errorf("auto answers %+v, want one fix with the park reason", answers)
	}
	if got := scCreatedTitles(r.world); !slices.Equal(got, []string{"fix-final-tag1-1: off by one (go/a.go)"}) {
		t.Errorf("fix beads filed %v", got)
	}
	if in := finishInputOf(t, tr); !in.Review.Ready {
		t.Errorf("FinishInput.Review = %+v, want ready", in.Review)
	}
	if text := scReportText(t, r); !strings.Contains(text, "Ready to land.") {
		t.Errorf("report:\n%s", text)
	}
}

// Test 2: interactive, no rule, so the run waits at the gate with the static
// question; answered menu it goes to the finish menu with ready false and the
// finding in Open issues.
func TestSuperCodeInteractiveGateMenu(t *testing.T) {
	t.Parallel()
	first := scResult(scShouldFix(), scReportTip)
	newRun := func() (*superCodeReportWorld, func(...wftest.Step) *wftest.Trace) {
		r := newSuperCodeReportWorld(t, first)
		return r, func(steps ...wftest.Step) *wftest.Trace {
			return r.runBy(t, Options{}, func(string) CodeResult { return first }, steps...)
		}
	}

	_, run := newRun()
	waiting := run(wftest.Resume())
	if got := waiting.Route(); len(got) == 0 || !strings.HasSuffix(got[len(got)-1], "FixGate") || waiting.Terminal() != "" {
		t.Fatalf("an interactive run did not wait at the gate: terminal %q route %v", waiting.Terminal(), got)
	}
	if n := len(scAutoAnswers(t, waiting)); n != 0 {
		t.Errorf("an interactive run was auto-answered %d times", n)
	}

	r, run := newRun()
	tr := run(append([]wftest.Step{wftest.AnswerAt("FixGate", "menu")}, scMenuSteps(Options{})...)...)
	if !atMenu(tr) {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	if routeHas(tr, "PunchItems") || routeHas(tr, "ReenterCode") || routeHas(tr, "Blocked") || len(scCreatedTitles(r.world)) != 0 {
		t.Errorf("menu answer filed or re-entered: route %v", tr.Route())
	}
	if got := scSpawned(t, tr); !slices.Equal(got, []string{"code"}) {
		t.Errorf("Code launches %v", got)
	}
	if in := finishInputOf(t, tr); in.Review.Ready {
		t.Errorf("FinishInput.Review = %+v, want not ready", in.Review)
	}
	text := scReportText(t, r)
	if !strings.Contains(scSection(text, "Open issues"), "Should-fix: off by one (go/a.go)") {
		t.Errorf("Open issues lack the finding:\n%s", text)
	}
}

// Test 3 and the cap: every re-review returns the same Should-fix. The run asks
// FixRoundCap times, runs FixRoundCap fix rounds and 3 final reviews, asks no
// third question and ends at the finish menu with the finding listed.
func TestSuperCodeFixRoundCap(t *testing.T) {
	t.Parallel()
	same := scResult(scShouldFix(), scReportTip)
	r := newSuperCodeReportWorld(t, same)
	tr := r.runBy(t, Options{Autonomous: true}, func(string) CodeResult { return same }, scMenuSteps(Options{Autonomous: true})...)
	if !atMenu(tr) {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	if FixRoundCap != 2 {
		t.Fatalf("FixRoundCap = %d; this test pins 2 fix rounds and 3 reviews", FixRoundCap)
	}
	if got := scSpawned(t, tr); !slices.Equal(got, []string{"code", "reenter-1", "reenter-2"}) {
		t.Errorf("Code launches %v, want 3 final reviews", got)
	}
	if got := scCount(tr.Route(), "FixGate"); got != FixRoundCap {
		t.Errorf("the gate fired %d times, want %d", got, FixRoundCap)
	}
	if got := scCount(tr.Route(), "FixGateCheck"); got != FixRoundCap+1 {
		t.Errorf("the gate check ran %d times, want %d", got, FixRoundCap+1)
	}
	if n := len(scAutoAnswers(t, tr)); n != FixRoundCap {
		t.Errorf("%d auto answers, want %d", n, FixRoundCap)
	}
	want := []string{"fix-final-tag1-1: off by one (go/a.go)", "fix-final-tag1-2: off by one (go/a.go)"}
	if got := scCreatedTitles(r.world); !slices.Equal(got, want) {
		t.Errorf("fix beads %v, want %v", got, want)
	}
	if routeHas(tr, "Blocked") || routeHas(tr, "CodeBlocked") {
		t.Errorf("the cap stopped the run: %v", tr.Route())
	}
	if text := scReportText(t, r); !strings.Contains(scSection(text, "Open issues"), "Should-fix: off by one (go/a.go)") {
		t.Errorf("Open issues lack the finding:\n%s", text)
	}
}

// At the cap the gate is skipped: no question is emitted, whoever is running.
func TestSuperCodeCappedRunAsksNoThirdQuestion(t *testing.T) {
	t.Parallel()
	same := scResult(scShouldFix(), scReportTip)
	r := newSuperCodeReportWorld(t, same)
	// Interactive: two menu-less "fix" answers, then straight to the menu.
	steps := []wftest.Step{wftest.AnswerAt("FixGate", "fix"), wftest.AnswerAt("FixGate", "fix")}
	steps = append(steps, scMenuSteps(Options{})...)
	tr := r.runBy(t, Options{}, func(string) CodeResult { return same }, steps...)
	if !atMenu(tr) {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	if got := scCount(tr.Route(), "FixGate"); got != FixRoundCap {
		t.Errorf("the gate fired %d times, want %d", got, FixRoundCap)
	}
}

// A not-ready review with nothing to file (stale-suite reasons and a Nit) skips
// the gate, leaves fixRound alone and ends at the menu with the reasons in the
// Verdict.
func TestSuperCodeNothingToFileSkipsTheGate(t *testing.T) {
	t.Parallel()
	review := cleanReview()
	review.Findings = []ReviewFinding{{Severity: SeverityNit, Path: repoPath("go/c.go"), Title: "naming", Detail: "d"}}
	result := scResult(review, "3f9c2e0")
	if result.ReviewResult.Ready {
		t.Fatalf("fixture is ready: %+v", result.ReviewResult)
	}
	r := newSuperCodeReportWorld(t, result)
	tr := r.runBy(t, Options{}, func(string) CodeResult { return result }, scMenuSteps(Options{})...)
	if !atMenu(tr) {
		t.Fatalf("terminal %q route %v", tr.Terminal(), tr.Route())
	}
	if routeHas(tr, "FixGate") || routeHas(tr, "PunchItems") || len(scCreatedTitles(r.world)) != 0 {
		t.Errorf("a run with nothing to file reached the gate: %v", tr.Route())
	}
	assertRouteOrder(t, tr.Route(), "FixGateCheck", "ReportEntry", "Finish")
	if v := scSection(scReportText(t, r), "Verdict"); !strings.Contains(v, "Not ready.") || !strings.Contains(v, "suite green at") {
		t.Errorf("Verdict lacks the readiness reasons:\n%s", v)
	}
}

// A filing or wiring failure in a fix round reaches the Blocked terminal with
// the cause, and re-enters Code over nothing.
func TestSuperCodeFixLoopFailuresReachBlocked(t *testing.T) {
	t.Parallel()
	first := scResult(scShouldFix(), scReportTip)
	cases := []struct {
		name   string
		break_ func(w *wftest.World)
		at     string // the failed edge's source: the run stops there
		never  string // the failed edge's target, never reached
	}{
		{"filing", func(w *wftest.World) { wftest.FailApply(w, "bd", "create", "bd create: database is locked") }, "FileFixBeads", "FixWire"},
		{"wiring", func(w *wftest.World) {
			wftest.Set(w, bd.ListByLabel("sp:E1"), []bd.Issue{{ID: "S1", Title: topSweepPrefix + " sweep", Status: bd.Open},
				{ID: "F1", Title: "fix-final-tag1-1: off by one (go/a.go)", Status: bd.Open}})
			wftest.FailApply(w, "bd", "dep_add", "bd dep: database is locked")
		}, "FixWire", "FixGated"},
		{"unreadable", func(w *wftest.World) { wftest.Unavailable(w, bd.ListByLabel("sp:E1")) }, "PunchItems", "FileFixBeads"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			r := newSuperCodeReportWorld(t, first)
			c.break_(r.world)
			tr := r.runBy(t, Options{Autonomous: true}, func(string) CodeResult { return first }, wftest.Resume())
			if tr.Terminal() != "Blocked" {
				t.Fatalf("terminal %q, want Blocked (route %v)", tr.Terminal(), tr.Route())
			}
			noFailurePassed(t, tr)
			if route := tr.Route(); len(route) < 2 || route[len(route)-2] != c.at || routeHas(tr, c.never) || routeHas(tr, "ReenterCode") || routeHas(tr, "Finish") || routeHas(tr, "ReportEntry") {
				t.Errorf("route %v: want a stop at %s -> Blocked, no %s and no ReenterCode", route, c.at, c.never)
			}
			if got := scSpawned(t, tr); !slices.Equal(got, []string{"code"}) {
				t.Errorf("Code launches %v", got)
			}
		})
	}
}

// Writer 2 (spec I4 and I5): FinalRev's findings merge into the ledger as
// final-review with its RoundMark. A Blocking entry the review reports at
// Should-fix keeps its severity and is escalated contested; an applied entry
// the review confirms again reopens.
func TestFinalRevMergesIntoTheLedger(t *testing.T) {
	t.Parallel()
	blocking := ReviewFinding{Severity: "Blocking", Path: repoPath("a.go"), Title: "stdin from /dev/null still plays", Detail: "d"}
	fixed := ReviewFinding{Severity: "Should-fix", Path: repoPath("b.go"), Title: "leaks the handle", Detail: "d"}
	l := NewLedger().Merge(SourceFinalReview, 1, []Finding{ReviewInput(blocking), ReviewInput(fixed)})
	ap, _ := Apply(mustEntry(t, l, ReviewInput(fixed).ID), "spw-1", "tip")
	l = l.Update(ap)

	w := newGateWorld()
	trk := newTracker(w, trackedBead{ID: "t1"})
	ledgerPath := snapshotFixturePath("", "/records/"+FindingsPath)
	trk.files[ledgerPath] = []byte(l.Render())
	review := cleanReview()
	review.Findings = []ReviewFinding{{Severity: "Should-fix", Path: blocking.Path, Title: blocking.Title, Detail: "d"}, fixed}
	steps := append(taskScript(headH1),
		wftest.SubmitAt("Sweep", codeSweepOut{Tip: headH1, Line: "sweep @ h1"}),
		wftest.SubmitAt("FinalRev", review))
	tr := wftest.New(codeHarness(false), wftest.WithOptions(Options{Autonomous: true}), wftest.WithAssets(skillsRootDir(t)), wftest.WithParams(harnessParams(t)), wftest.WithWorld(w), wftest.WithTB(t)).Run(steps...)
	if !routed(tr, "super-code/FinalRevLedger") {
		t.Fatalf("FinalRevLedger never ran: %v", tr.Route())
	}
	written, err := Parse(string(trk.files[ledgerPath]))
	if err != nil {
		t.Fatal(err)
	}
	if e := mustEntry(t, written, ReviewInput(blocking).ID); e.Status != StatusEscalated || e.Severity != "Blocking" || !strings.HasPrefix(e.Reason, "contested by final-review") {
		t.Errorf("downgraded entry %+v", e)
	}
	if e := mustEntry(t, written, ReviewInput(fixed).ID); e.Status != StatusOpen || lastEvent(e) != EventReopened {
		t.Errorf("re-confirmed applied entry %+v", e)
	}
	if len(written.Rounds) != 2 || written.Rounds[1].Source != SourceFinalReview {
		t.Errorf("rounds %+v, want the review's mark", written.Rounds)
	}
}
