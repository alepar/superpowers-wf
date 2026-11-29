package superauto

import (
	"os"
	"os/exec"
	"path/filepath"

	"encoding/base64"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// gateLedgerEntries are the gate entries applied to a design ledger, each as
// "<heading>\n<body>".
func gateLedgerEntries(w *wftest.World) []string {
	var out []string
	for _, e := range appliedKeys(w, "gate-ledger/") {
		argv := argvOf(e)
		body, _ := base64.StdEncoding.DecodeString(argv[len(argv)-1])
		out = append(out, argv[len(argv)-2]+"\n"+string(body))
	}
	return out
}

// giveUpOrSubmit drives run until it ends or an agent other than state is on
// offer: a spent repair is offered to the coordinator first, which gives up,
// and every open state unit is answered with out (refused by its check).
func giveUpOrSubmit(t *testing.T, h *harness, run wf.RunID, state string, out any) {
	t.Helper()
	for range 40 {
		st := h.status(run)
		if st.Phase == wf.RunEnded {
			return
		}
		if len(st.Recoveries) > 0 {
			if err := h.e.Recover(run, st.Recoveries[0].Unit, wf.RecoveryGiveUp); err != nil {
				t.Fatal(err)
			}
			continue
		}
		open := false
		for _, in := range h.next(run) {
			open = open || in.Kind == wf.InstructionAgent && strings.HasSuffix(in.State, state)
		}
		if !open {
			return
		}
		submitAt(t, h, run, state, out)
	}
	t.Fatalf("%s still open after 40 steps", state)
}

func journalOf(t *testing.T, h *harness, run wf.RunID) []wf.JournalRecord {
	t.Helper()
	unlock, err := h.j.Lock(run)
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	recs, err := h.j.Records(run)
	if err != nil {
		t.Fatal(err)
	}
	return recs
}

// The design owner's ruling on eval run r2-sol: a gate repair that is refused
// twice does not end the design. Its gate lines go back to the step that can
// act (the level's fix round) while that step has a round left; with the
// rounds spent they are recorded as a gap in the design ledger and the gate's
// ok edge is taken.
func TestRoutedGateRepairReturnsToTheFixRoundThenProceedsWithTheGap(t *testing.T) {
	t.Parallel()
	type (
		fixRound  struct{}
		gateSpent struct{}
	)
	d := wf.New("gate-route-probe")
	rounds := d.Counter("fixRounds")
	write := wf.NewCompute[lintWrite, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	fix := wf.NewCompute[fixRound, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	route := newGateRoute(d, "root", promoLedgerPath, "gateLedgerEntries", stop).
		withBack(fix, func(c wf.Ctx) bool { return c.Count(rounds) < 1 })
	to := write.To(graphGateRouted[lintGated, lintRepair, gateSpent](graphGate, d, "{epicId}", done, route), "filed")
	write.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to }, to)
	again := fix.To(write, "fix round done").With(rounds.Inc())
	fix.Route(func(bool, wf.Ctx) wf.Edge[fixRound] { return again }, again)
	wf.MaxVisits(wf.Const(3), fix.To(done, "fix rounds capped"))

	tree := []map[string]any{dumpBead("e1.10", "colors", meta(metaConsumes, "ColorDetector"))}
	w := newGateWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) { return gateRead(d, tree...) })
	h := newHarness(t, d, skillsRootFor(t), w)
	run, err := h.e.Run(d, map[string]string{"epicId": "e1", "workdir": "/wt", "records": "/records", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	giveUpOrSubmit(t, h, run, "lintRepair", gateRepairOut{Summary: "could not find an owner"})
	st := h.status(run)
	if st.Terminal != "lintDone" {
		t.Fatalf("run at %q (%s), want lintDone: a refused gate repair never stops the design", st.Terminal, st.Cause)
	}
	line := `graph gate: no-producer ColorDetector · e1.10 "colors"`
	entries := gateLedgerEntries(w)
	if len(entries) != 2 {
		t.Fatalf("gate ledger entries %q, want the lines returned to the fix round once, then recorded as a gap", entries)
	}
	if !strings.Contains(entries[0], gateReturned) || !strings.Contains(entries[0], "- [open] "+line) {
		t.Errorf("first entry %q, want the gate line open for the fix round", entries[0])
	}
	if !strings.Contains(entries[1], gateGap) || !strings.Contains(entries[1], "- [gap] "+line) {
		t.Errorf("second entry %q, want the gate line recorded as a gap", entries[1])
	}
	var states []string
	for _, r := range journalOf(t, h, run) {
		if r.Kind == wf.JournalTransition {
			var d wf.TransitionData
			_ = json.Unmarshal(r.Data, &d)
			states = append(states, d.To)
		}
	}
	if n := countRoute(states, "fixRound"); n != 1 {
		t.Errorf("the fix round ran %d times, want once: %v", n, states)
	}
}

// A gate whose every line is one the design already proceeded past here does
// not run its repair over them again.
func TestRoutedGateSkipsTheRepairOverAGapAlreadyRecorded(t *testing.T) {
	t.Parallel()
	type (
		again     struct{}
		gateSpent struct{}
	)
	d := wf.New("gate-known-gap-probe")
	passes := d.Counter("passes")
	write := wf.NewCompute[lintWrite, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	loop := wf.NewCompute[again, bool](d, func(c wf.Ctx) (bool, error) { return c.Count(passes) < 2, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	route := newGateRoute(d, "root", promoLedgerPath, "gateLedgerEntries", stop)
	to := write.To(graphGateRouted[lintGated, lintRepair, gateSpent](graphGate, d, "{epicId}", loop, route), "filed").With(passes.Inc())
	write.Route(func(bool, wf.Ctx) wf.Edge[lintWrite] { return to }, to)
	more, end := loop.To(write, "write again"), loop.To(done, "written twice")
	loop.Route(func(more2 bool, _ wf.Ctx) wf.Edge[again] {
		if more2 {
			return more
		}
		return end
	}, more, end)
	wf.MaxVisits(wf.Const(3), loop.To(done, "capped"))

	tree := []map[string]any{dumpBead("e1.10", "colors", meta(metaConsumes, "ColorDetector"))}
	w := newGateWorld()
	gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) { return gateRead(d, tree...) })
	h := newHarness(t, d, skillsRootFor(t), w)
	run, err := h.e.Run(d, map[string]string{"epicId": "e1", "workdir": "/wt", "records": "/records", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	giveUpOrSubmit(t, h, run, "lintRepair", gateRepairOut{Summary: "could not find an owner"})
	if st := h.status(run); st.Terminal != "lintDone" {
		t.Fatalf("run at %q (%s), want lintDone", st.Terminal, st.Cause)
	}
	repairs := 0
	for _, r := range journalOf(t, h, run) {
		if r.Kind == wf.JournalTransition && strings.Contains(string(r.Data), `"lintRepair"`) {
			repairs++
		}
	}
	if repairs != 1 || len(gateLedgerEntries(w)) != 1 {
		t.Errorf("the repair ran %d times with %d ledger entries, want one each: the second pass finds only the recorded gap", repairs, len(gateLedgerEntries(w)))
	}
}

// A promotion repair that reports blocked no longer stops the design. Its
// round is spent: the cause goes into the level's ledger for the next round,
// and with the depth's rounds spent the review's findings are parked and its
// settled verdicts applied, as exhaustion always did.
func TestBlockedPromotionRepairParksItsFindingsAndCarriesOn(t *testing.T) {
	t.Parallel()
	type PromoRepair struct{} // the design state's marker name
	blocked := wftest.Fail[PromoRepair, designPlan](nil, wf.FailBlocked, "the review names a bead that does not exist")
	w := designWorld()
	tr := runDesignWithParams(t, "", Options{Autonomous: true}, w, map[string]string{DepthParam: DepthQuick},
		append(promoIssuesSteps(), blocked, blocked)...)
	route := tr.Route()
	park := slices.Index(route, "super-design/PromoStopWrite")
	if tr.Terminal() == "DesignStopped" || park < 0 || !slices.Contains(route[park:], "super-design/ApplyPromo") {
		t.Fatalf("terminal %q: a blocked repair did not park and carry on to ApplyPromo: %v", tr.Terminal(), route)
	}
	if n := visitsOf(tr, "PromoRepair"); n != 2 {
		t.Errorf("PromoRepair entered %d times, want the quick depth's two rounds: %v", n, route)
	}
	entries := gateLedgerEntries(w)
	if len(entries) != 2 || !strings.Contains(entries[0], gateReturned) || !strings.Contains(entries[1], gateGap) {
		t.Fatalf("gate ledger entries %q, want the first round's cause returned and the second's recorded as a gap", entries)
	}
	for _, e := range entries {
		if !strings.Contains(e, "PromoRepairSpent could not act: the review names a bead that does not exist") {
			t.Errorf("entry %q lacks the repair's own cause", e)
		}
	}
	var parked bool
	for _, e := range appliedKeys(w, "promo-ledger/") {
		argv := argvOf(e)
		parked = parked || strings.Contains(argv[len(argv)-2], ledgerParked)
	}
	if !parked {
		t.Error("the review's findings were not parked in the promotion ledger")
	}
}

// A tree writer's refused write goes through its repair; a repair that is
// refused twice sends the writer round once more (it may have cleared the
// write), and when the tracker still refuses, the write is skipped with the
// gap recorded and the design goes on.
func TestRoutedTrackerRepairSkipsAWriteTheTrackerKeepsRefusing(t *testing.T) {
	t.Parallel()
	type (
		tWriter  struct{}
		tRefused struct{}
		tRepair  struct{}
		tSpent   struct{}
	)
	d := wf.New("tracker-route-probe")
	w := wf.NewCompute[tWriter, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	done := wf.NewTerminal[lintDone](d, wf.Success)
	stop := wf.NewTerminal[lintStop](d, wf.Stopped)
	wire := w.To(done, "wired").With(bd.DepAdd(wf.KeyOf("design", "sweep-dep", "l2"), "s1", "l2", "r"))
	w.Route(func(bool, wf.Ctx) wf.Edge[tWriter] { return wire }, wire)
	route := newGateRoute(d, "root", promoLedgerPath, "gateLedgerEntries", stop)
	w.Retry(wf.Retry[tWriter](wf.Const(1), w.To(stop, "failed")).
		OnClass(wf.Blocked, w.To(trackerRepairRouted[tRefused, tRepair, tSpent](d, "{epicId}", w, done, route), TrackerRefusedLabel)))

	// The tree breaks a gate rule the repair cannot fix, so its hand-back is
	// refused whatever it does about the write.
	tree := []map[string]any{dumpBead("s1", "Integration sweep: demo"), dumpBead("l2", "store", meta(metaConsumes, "Missing"))}
	world := newGateWorld()
	gateOnRead(world, func(d wf.ObservationDesc) (json.RawMessage, bool) { return gateRead(d, tree...) })
	refusals := 0
	wftest.FailApplyIf(world, func(e wf.ExternalEffect) string {
		if e.Op == "dep_add" {
			refusals++
			return "bd dep add s1 l2: exit 1: Error: s1 cannot be blocked by its descendant l2"
		}
		return ""
	})
	h := newHarness(t, d, skillsRootFor(t), world)
	run, err := h.e.Run(d, map[string]string{"epicId": "e1", "workdir": "/wt", "records": "/records", "slug": "demo",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: ""}, nil)
	if err != nil {
		t.Fatal(err)
	}
	giveUpOrSubmit(t, h, run, "tRepair", gateRepairOut{Summary: "could not move l2"})
	st := h.status(run)
	if st.Terminal != "lintDone" {
		t.Fatalf("run at %q (%s), want lintDone: the write is skipped, not fatal", st.Terminal, st.Cause)
	}
	if refusals < 2 {
		t.Errorf("the writer ran %d times, want it tried again after the spent repair", refusals)
	}
	entries := gateLedgerEntries(world)
	if len(entries) != 1 || !strings.Contains(entries[0], gateGap) || !strings.Contains(entries[0], "- [gap] tSpent could not act: edge effect") ||
		!strings.Contains(entries[0], "cannot be blocked by its descendant l2") {
		t.Fatalf("gate ledger entries %q, want the refused write recorded as a gap", entries)
	}
}

// The report lists every gap the design proceeded past under the issues that
// need a decision, beside the parked promotion findings.
func TestReportListsGapsTheDesignProceededPast(t *testing.T) {
	t.Parallel()
	out := "== promotion-ledger.md\n## Graph gate at RedesignGateSpent (1): " + gateGap + "\n" +
		"- [gap] graph gate: no-producer Clock · r1x-u0a.10 \"Monotonic playback\"\n" +
		"## Graph gate at PromoRepairSpent (2): " + gateReturned + "\n- [open] graph gate: cycle\n"
	got := parkedPromotionLines(out)
	want := []string{`the design proceeded past a gap in the task tree; the tasks it names were not held back and may have blocked or built on a missing part (promotion-ledger.md): graph gate: no-producer Clock · r1x-u0a.10 "Monotonic playback"`}
	if !slices.Equal(got, want) {
		t.Fatalf("report lines %q, want %q", got, want)
	}
}

// The gate entry is written with the promotion ledger's own writer, so the
// file the later reviews, the fix rounds and the report read holds it.
func TestGateLedgerEffectWritesTheLevelsLedger(t *testing.T) {
	t.Parallel()
	r := gateRoute{Level: "{localEpicId}", Ledger: localPromoLedgerPath}
	e, ok := gateLedgerEffect(r, "LocalPromoteGateSpent", "3", gateGap, gateSpentOut{Lines: []string{"gate: cycle  a -> b"}, Cause: "no owner\nfound"}).(wf.ExternalEffect)
	if !ok {
		t.Fatal("not an external effect")
	}
	argv := argvOf(e)
	body, _ := base64.StdEncoding.DecodeString(argv[len(argv)-1])
	if want := "- [gap] graph gate: cycle a -> b\n- [gap] LocalPromoteGateSpent could not act: no owner found\n"; string(body) != want {
		t.Errorf("body %q, want %q", body, want)
	}
	if heading, want := argv[len(argv)-2], "## Graph gate at LocalPromoteGateSpent (3): "+gateGap; heading != want {
		t.Errorf("heading %q, want %q", heading, want)
	}
	if !slices.Contains(argv, effectRecordPath(localPromoLedgerPath).Raw()) || fmt.Sprint(e.Key) != "gate-ledger/{localEpicId}/LocalPromoteGateSpent/3" {
		t.Errorf("effect %v key %v, want the level's ledger and a key per entry", argv, e.Key)
	}
}

// Cross-review round 2, finding 1: a gap the design proceeded past must not
// end success. The same durable ledger lines feed readiness, report-status
// (the real script, run here over a run dir holding the ledger) and the
// report, so the status line, report.md and the run's terminal outcome agree
// that the run is not ready.
func TestRecordedGapEndsTheRunPartialEverywhere(t *testing.T) {
	t.Parallel()
	needBash(t)
	ledger := "## Graph gate at RedesignGateSpent (1): " + gateGap + "\n" +
		"- [gap] graph gate: no-producer Clock · E1.10 \"Monotonic playback\"\n" +
		"<!-- end: ## Graph gate at RedesignGateSpent (1): " + gateGap + " -->\n"

	// The real report-status over a clean run dir that holds the ledger.
	dir := t.TempDir()
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{RunMDPath: string(clean), promoLedgerPath: ledger} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	out, err := exec.Command("bash", "../../skills/super-auto/scripts/report-status", filepath.Join(dir, RunMDPath), "--tip", "3f9c2e1").Output()
	if err != nil {
		t.Fatalf("report-status: %v", err)
	}
	status := strings.TrimSpace(strings.SplitN(string(out), "\n", 2)[0])
	if status != "status: not ready: 1 task-tree gaps" {
		t.Fatalf("report-status over a ledger with a gap printed %q, want not ready", status)
	}

	// Readiness reads the same ledger text.
	if got := designGaps("== " + promoLedgerPath + "\n" + ledger); len(got) != 1 || !strings.Contains(got[0], "no-producer Clock") {
		t.Fatalf("designGaps = %q, want the one gap", got)
	}
	ready := ComputeReadiness(ReadinessSources{Suite: SuiteGreen{Pass: true, After: "a", Current: "a"}, NoCollection: true, Gaps: "== " + promoLedgerPath + "\n" + ledger})
	if ready.Ready || !slices.ContainsFunc(ready.ReadyReasons, func(r string) bool {
		return strings.Contains(r, "task-tree gap") && strings.Contains(r, "no-producer Clock")
	}) {
		t.Fatalf("readiness %v %q, want not ready for the gap", ready.Ready, ready.ReadyReasons)
	}

	// The run: the ledger is in its records, and report-status says what the
	// real script said above.
	r := newTopRun(t)
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if b, _ := json.Marshal(d.Args); strings.Contains(string(b), `"promo-ledgers"`) {
				v, _ := json.Marshal(shell.Result{Stdout: "== " + promoLedgerPath + "\n" + ledger})
				return v, true
			}
			return next(d)
		}
	})
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1", "--predecessor", "").In(topWT)),
		shell.Result{Stdout: status + "\n"})
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if got := runEndedOutcome(t, tr); got != wf.Partial {
		t.Errorf("run_ended outcome = %s, want partial: the design proceeded past a gap", got)
	}
	report := appliedReport(t, r.world)
	for _, want := range []string{status, "\noutcome: partial", "the design proceeded past a gap in the task tree", `no-producer Clock · E1.10 "Monotonic playback"`, "not held back"} {
		if !strings.Contains(report, want) {
			t.Errorf("report.md lacks %q:\n%s", want, report)
		}
	}
}

// Final review, finding 1: a ledger that cannot be read is not "no gap".
// Readiness is not ready, with the reason, when the listing itself failed and
// when the listing names a ledger it could not read; the report says so too.
func TestUnreadableGapLedgerIsNotReady(t *testing.T) {
	t.Parallel()
	green := SuiteGreen{Pass: true, After: "a", Current: "a"}
	if r := ComputeReadiness(ReadinessSources{Suite: green, NoCollection: true}); !r.Ready {
		t.Fatalf("no ledger at all: %q, want ready", r.ReadyReasons)
	}
	failed := ComputeReadiness(ReadinessSources{Suite: green, NoCollection: true, GapsUnreadable: "promotion ledgers read exited 2: permission denied"})
	if failed.Ready || !slices.ContainsFunc(failed.ReadyReasons, func(r string) bool {
		return strings.Contains(r, "task-tree gaps unreadable") && strings.Contains(r, "permission denied")
	}) {
		t.Fatalf("failed listing: ready %v %q, want not ready with the reason", failed.Ready, failed.ReadyReasons)
	}
	listing := "== promotion-ledger.md\n- [unreadable] promotion-ledger.md\n"
	marked := ComputeReadiness(ReadinessSources{Suite: green, NoCollection: true, Gaps: listing})
	if marked.Ready || !slices.ContainsFunc(marked.ReadyReasons, func(r string) bool {
		return strings.Contains(r, "task-tree gaps unreadable") && strings.Contains(r, "promotion-ledger.md")
	}) {
		t.Fatalf("unreadable ledger in the listing: ready %v %q, want not ready naming the ledger", marked.Ready, marked.ReadyReasons)
	}
	if lines := parkedPromotionLines(listing); len(lines) != 1 || !strings.Contains(lines[0], "could not be read") {
		t.Fatalf("report lines %q, want the unreadable ledger listed", lines)
	}
}

// The reports' ledger read marks a ledger it cannot read instead of passing
// over it.
func TestPromoLedgersScriptMarksAnUnreadableLedger(t *testing.T) {
	t.Parallel()
	needBash(t)
	if os.Getuid() == 0 {
		t.Skip("running as root: a ledger cannot be made unreadable")
	}
	dir := t.TempDir()
	path := filepath.Join(dir, promoLedgerPath)
	if err := os.WriteFile(path, []byte("- [gap] graph gate: cycle\n"), 0o000); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-c", promoLedgersScript, "promo-ledgers", dir+"/").Output()
	if err != nil {
		t.Fatalf("the listing failed outright: %v", err)
	}
	if got := designGapsUnreadable(string(out)); len(got) != 1 || got[0] != promoLedgerPath {
		t.Fatalf("listing %q: unreadable ledgers %q, want %s", out, got, promoLedgerPath)
	}
}
