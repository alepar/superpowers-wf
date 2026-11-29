package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// sw-q8l8 (vision ruling 1, r1-terra-confirm): a run that hands off not ready
// ends partial, never success; one definition, report-status's line.

const terraStatus = "status: not ready: 1 Blocking unresolved, 2 escalations, final review not ready, partial: 13 of 17 tasks landed [degraded: outstanding findings: 7]"

func TestRunOutcomeOfTheStatusLine(t *testing.T) {
	t.Parallel()
	for line, want := range map[string]wf.Outcome{
		terraStatus: wf.Partial,
		"status: not ready: code findings parked": wf.Partial,
		"status: clean": wf.Success,
		"status: clean [degraded: plan roast skipped]": wf.Success,
		"status: degraded [degraded: x]":               wf.Success,
		"status: stalled at phase code":                wf.Stalled,
		"":                                             "",
	} {
		if got := RunOutcomeOf(line); got != want {
			t.Errorf("RunOutcomeOf(%q) = %s, want %s", line, got, want)
		}
	}
}

// runEndedOutcome is the outcome the trace's run_ended record carries.
func runEndedOutcome(t *testing.T, tr *wftest.Trace) wf.Outcome {
	t.Helper()
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalRunEnded && r.Instance == "" {
			var d wf.RunEndedData
			if err := json.Unmarshal(r.Data, &d); err != nil {
				t.Fatal(err)
			}
			return d.Outcome
		}
	}
	t.Fatal("no run_ended record")
	return ""
}

func TestNotReadyHandOffEndsPartial(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", rec(RunMDPath), "--tip", "tip1", "--predecessor", "").In(topWT)),
		shell.Result{Stdout: terraStatus + "\n"})
	steps := append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if got := runEndedOutcome(t, tr); got != wf.Partial {
		t.Errorf("run_ended outcome = %s, want partial: the hand-off was not ready", got)
	}
	if report := appliedReport(t, r.world); !strings.Contains(report, "\noutcome: partial") {
		t.Errorf("report.md does not show the partial outcome:\n%s", report)
	}
}

func TestReadyHandOffEndsSuccess(t *testing.T) {
	t.Parallel()
	r := newTopRun(t)
	steps := append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if got := runEndedOutcome(t, tr); got != wf.Success {
		t.Errorf("run_ended outcome = %s, want success: the status line is clean", got)
	}
	if report := appliedReport(t, r.world); !strings.Contains(report, "\noutcome: success") {
		t.Errorf("report.md does not show the success outcome:\n%s", report)
	}
}

func TestHandoffMessageShowsTheOutcome(t *testing.T) {
	t.Parallel()
	in := FinishInput{Branch: "super-auto/demo", BaseBranch: "main", Tip: "abc123", EpicID: "E1"}
	for status, want := range map[string]string{terraStatus: "outcome: partial", "status: clean": "outcome: success"} {
		p := handoffPlanOf(in, "seatC", "deliver", shell.Result{Stdout: status + "\n"})
		lines := strings.Split(p.Message, "\n")
		i := slices.Index(lines, status)
		if !p.Send || i < 0 || i+1 >= len(lines) || !strings.HasPrefix(lines[i+1], want) {
			t.Errorf("hand-off for %q: want %q on the line after the status line:\n%s", status, want, p.Message)
		}
	}
}

// reportStatusSequence makes report-status read first (ReportRender) as
// rendered, then (FinishReady, HandOffCheck) as handed: the run's state
// changed between the report and the hand-off.
func reportStatusSequence(r *topRun, rendered, handed string) {
	reportStatusReads(r, rendered, handed)
}

// reportStatusReads makes the nth report-status read (ReportRender,
// FinishReady, HandOffCheck, ...) return lines[n], the last one after that.
func reportStatusReads(r *topRun, lines ...string) {
	n := 0
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			b, _ := json.Marshal(d.Args)
			if !strings.Contains(string(b), "/super-auto/scripts/report-status") || strings.Contains(string(b), "--stalled") {
				return next(d)
			}
			line := lines[min(n, len(lines)-1)]
			n++
			v, _ := json.Marshal(shell.Result{Stdout: line + "\n"})
			return v, true
		}
	})
}

// syncedReport runs the report-status sync effect the finish applied over
// report, as its script would rewrite report.md; report unchanged when none
// was applied.
func syncedReport(t *testing.T, w *wftest.World, report string) string {
	t.Helper()
	for _, e := range wftest.Applied(w) {
		if !strings.HasPrefix(e.KeyID(), "report-status-sync/") {
			continue
		}
		raw, _ := json.Marshal(e.Args["argv"])
		var argv []string
		_ = json.Unmarshal(raw, &argv)
		stdin, _ := e.Args["stdin"].(string)
		path := filepath.Join(t.TempDir(), "report.md")
		if err := os.WriteFile(path, []byte(report), 0o644); err != nil {
			t.Fatal(err)
		}
		argv[len(argv)-1] = path
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Stdin = strings.NewReader(stdin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("report-status sync: %v\n%s", err, out)
		}
		b, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		report = string(b)
	}
	return report
}

// Round 1 (1): the outcome is the status the finish handed off, not the
// report's earlier one, and report.md is brought in line with it.
func TestTheHandedOffStatusDecidesTheOutcome(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name, rendered, handed string
		want                   wf.Outcome
	}{
		{"not ready after a clean report", "status: clean", terraStatus, wf.Partial},
		{"ready after a not-ready report", terraStatus, "status: clean", wf.Success},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := newTopRun(t)
			r.params[CoordinatorParam], r.params[HandoffParam] = "seatC", "deliver --to {coordinator}"
			reportStatusSequence(r, c.rendered, c.handed)
			// A recorded coordinator gets the hand-off: no menu answer.
			steps := []wftest.Step{designDone(), codeDrained(), wftest.Resume()}
			tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
			if tr.Terminal() != "Done" {
				t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
			}
			if got := runEndedOutcome(t, tr); got != c.want {
				t.Errorf("run_ended outcome = %s, want %s: the hand-off sent %q", got, c.want, c.handed)
			}
			_, stdin, _ := handoffApplied(r.world)
			if !strings.Contains(stdin, c.handed+"\noutcome: "+string(c.want)) {
				t.Errorf("hand-off message does not carry the sent status and outcome %s:\n%s", c.want, stdin)
			}
			report := syncedReport(t, r.world, appliedReport(t, r.world))
			lines := strings.SplitN(report, "\n", 3)
			if len(lines) < 3 || lines[0] != c.handed || !strings.HasPrefix(lines[1], "outcome: "+string(c.want)) {
				t.Errorf("report.md after the finish does not open with the handed-off status and outcome:\n%s", report)
			}
		})
	}
}

// Round 1 (2): a run adopted after ReportRender carries the render's output
// as an older definition journaled it, with no status field; the report text
// it saved still opens with the status line, and that decides.
func TestAnOutputSavedBeforeStatusStillDecides(t *testing.T) {
	t.Parallel()
	var render topReportOut
	if err := json.Unmarshal([]byte(`{"report-text":"`+terraStatus+`\nqualifier: x\n\n## Verdict\n","handback":"h"}`), &render); err != nil {
		t.Fatal(err)
	}
	var fin FinishResult
	if err := json.Unmarshal([]byte(`{"outcome":"kept","workdir":"."}`), &fin); err != nil {
		t.Fatal(err)
	}
	if !endsPartial(fin, wf.Success, render) {
		t.Error("a kept run whose saved report reads not ready ends success, want partial")
	}
	fin.Outcome = FinishHandedOffOutcome
	if endsPartial(fin, wf.Success, render) {
		t.Error("a finish that handed off clean (ended success) ends partial, want success: the sent status decides")
	}
}

// handOffRun runs a top run with a recorded coordinator whose report-status
// reads rendered at ReportRender and handed afterwards.
func handOffRun(t *testing.T, rendered, handed string, mut ...func(*topRun)) (*topRun, *wftest.Trace) {
	t.Helper()
	r := newTopRun(t)
	r.params[CoordinatorParam], r.params[HandoffParam] = "seatC", "deliver --to {coordinator}"
	reportStatusSequence(r, rendered, handed)
	if handed == lateStall {
		reportStatusReads(r, rendered, rendered, handed)
	}
	for _, m := range mut {
		m(r)
	}
	steps := []wftest.Step{designDone(), codeDrained(), wftest.Resume()}
	return r, r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, steps...)
}

// lateStall is a stall report-status finds only at the hand-off: ReportRender
// and FinishReady read clean.
const lateStall = "status: stalled at phase code"

// Post-cap (1), revised by vision A3 (spw-x5r): a stall report-status finds
// only at the hand-off is never a hand-off ending success, and never an end
// without a hand-off either: it is sent not ready, with the stall as its
// reason, and the run ends partial.
func TestALateStallAtTheHandOffEndsPartial(t *testing.T) {
	t.Parallel()
	r, tr := handOffRun(t, "status: clean", lateStall)
	if tr.Terminal() == "StopStalled" {
		t.Errorf("terminal %q: a stall ended the run without a hand-off; route %v", tr.Terminal(), tr.Route())
	}
	if got := runEndedOutcome(t, tr); got != wf.Partial {
		t.Errorf("run_ended outcome = %s, want partial", got)
	}
	_, stdin, _ := handoffApplied(r.world)
	if !strings.Contains(stdin, "status: not ready (handed off instead of stalling: stalled at phase code)") {
		t.Errorf("the hand-off does not say it was a stall:\n%s", stdin)
	}
}

// Post-cap (3): a hand-off plan an older definition saved has a message but
// no Status; the status line it sent is in the message.
func TestALegacyPlanStillNamesTheStatusItSent(t *testing.T) {
	t.Parallel()
	var p handoffPlan
	if err := json.Unmarshal([]byte(`{"send":true,"handoffMessage":"Branch for merging (...):\nbranch: b\nbase: main\nhead: h\nreport: r\n`+terraStatus+`\nepic E stays open\n"}`), &p); err != nil {
		t.Fatal(err)
	}
	if got := sentStatus(p); got != terraStatus {
		t.Errorf("sentStatus(legacy plan) = %q, want the message's status line", got)
	}
	// And a finish child settled before PartialWhen judged nothing: the
	// report decides.
	var render topReportOut
	_ = json.Unmarshal([]byte(`{"report-text":"`+terraStatus+`\n"}`), &render)
	if !endsPartial(FinishResult{Outcome: FinishHandedOffOutcome}, "", render) {
		t.Error("an unjudged hand-off over a not-ready report ends success, want partial")
	}
}

// Post-cap (4): report.md is rewritten before the hand-off is delivered, and
// a rewrite that fails stops the delivery.
func TestReportIsRewrittenBeforeDelivery(t *testing.T) {
	t.Parallel()
	r, _ := handOffRun(t, "status: clean", terraStatus)
	sync, deliver := -1, -1
	for i, e := range wftest.Applied(r.world) {
		raw, _ := json.Marshal(e.Args["argv"])
		switch {
		case strings.HasPrefix(e.KeyID(), "report-status-sync/"):
			sync = i
		case strings.Contains(string(raw), "/super-auto/scripts/handoff"):
			deliver = i
		}
	}
	if sync < 0 || deliver < 0 || sync > deliver {
		t.Errorf("report.md rewrite at %d, delivery at %d: want the rewrite first", sync, deliver)
	}

	r, _ = handOffRun(t, "status: clean", terraStatus, func(r *topRun) {
		wftest.FailApplyIf(r.world, func(e wf.ExternalEffect) string {
			if strings.HasPrefix(e.KeyID(), "report-status-sync/") {
				return "disk full"
			}
			return ""
		})
	})
	if argv, _, _ := handoffApplied(r.world); argv != nil {
		t.Errorf("the hand-off was delivered after report.md's rewrite failed: %q", argv)
	}
}

// review-wf-code A3 round 1, finding 1 (the false-success class): the report
// renders clean, gate I2 reads a stall, and the hand-off rereads clean. The
// gate's reason rides the hand-off: the message is not ready with the I2
// stall, never clean, and the run ends partial, never success.
func TestAnI2StallIsNotLostWhenTheHandOffRereadsClean(t *testing.T) {
	t.Parallel()
	r, tr := gateStallRun(t, true)
	if got := runEndedOutcome(t, tr); got != wf.Partial {
		t.Errorf("run_ended outcome = %s, want partial; route %v", got, tr.Route())
	}
	_, stdin, _ := handoffApplied(r.world)
	if !strings.Contains(stdin, "status: not ready (finish gate: report-status: stalled at phase code") || strings.Contains(stdin, "outcome: success") {
		t.Errorf("the hand-off lost the gate's reason:\n%s", stdin)
	}
}

// The same with no coordinator: the menu shows the run, report.md is
// rewritten to the not-ready status, and an ending the menu offers is partial.
func TestAnI2StallReachesTheMenuNotReady(t *testing.T) {
	t.Parallel()
	r, tr := gateStallRun(t, false)
	if tr.Terminal() == "StopStalled" || !slices.Contains(tr.Route(), "finish/Menu") {
		t.Fatalf("terminal %q route %v: want the menu", tr.Terminal(), tr.Route())
	}
	synced := false
	for _, e := range wftest.Applied(r.world) {
		if strings.HasPrefix(e.KeyID(), "report-status-sync/") {
			stdin, _ := e.Args["stdin"].(string)
			synced = strings.Contains(stdin, "status: not ready (finish gate: report-status: stalled at phase code")
		}
	}
	if !synced {
		t.Error("report.md was not rewritten to the not-ready status on the menu path")
	}
}

// gateStallRun is a run whose report renders clean, whose gate I2 reads a
// stall and whose later reads are clean again: the reviewer's probe. The
// not-ready finish skips the suite and feedback, so no agent step follows the
// code phase.
func gateStallRun(t *testing.T, coordinator bool, more ...wftest.Step) (*topRun, *wftest.Trace) {
	t.Helper()
	r := newTopRun(t)
	if coordinator {
		r.params[CoordinatorParam], r.params[HandoffParam] = "seatC", "deliver --to {coordinator}"
	}
	reportStatusReads(r, "status: clean", lateStall, "status: clean")
	return r, r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, more...)...)
}

// A3 final review, finding 1: an ending the menu offers after a not-ready
// finish gate ends the run partial, not only the hand-off: the reviewer's
// probe took the menu's coordinator option with none recorded (kept), and the
// run ended success over a report rewritten not ready.
func TestAnI2StallKeptAtTheMenuEndsPartial(t *testing.T) {
	t.Parallel()
	_, tr := gateStallRun(t, false, wftest.AnswerAt("finish/Menu", "coordinator"))
	if got := runEndedOutcome(t, tr); got != wf.Partial {
		t.Errorf("run_ended outcome = %s, want partial; terminal %q route %v", got, tr.Terminal(), tr.Route())
	}
}

// endsPartial keeps a partial Finish child whatever ending it chose.
func TestEndsPartialHonoursEveryPartialFinishEnding(t *testing.T) {
	t.Parallel()
	clean := topReportOut{Status: "status: clean"}
	for _, o := range []FinishOutcome{FinishHandedOffOutcome, FinishKeptOutcome, FinishMergedOutcome, FinishPROutcome} {
		if !endsPartial(FinishResult{Outcome: o}, wf.Partial, clean) {
			t.Errorf("%s: a partial Finish child over a clean report ends success", o)
		}
	}
	if endsPartial(FinishResult{Outcome: FinishKeptOutcome}, wf.Success, clean) {
		t.Error("a successful kept finish over a clean report ends partial")
	}
}

// A missing report.md (gate I2 not ready for it) is not synced by skipping:
// the status sent is written as the report.
func TestReportStatusSyncWritesAMissingReport(t *testing.T) {
	t.Parallel()
	f := filepath.Join(t.TempDir(), "records", "report.md")
	cmd := exec.Command("bash", "-c", reportStatusSyncScript, "report-status-sync", f)
	cmd.Stdin = strings.NewReader("status: not ready (finish gate: report.md is missing)\noutcome: partial")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("sync: %v\n%s", err, out)
	}
	if b, err := os.ReadFile(f); err != nil || !strings.HasPrefix(string(b), "status: not ready (finish gate: report.md is missing)\noutcome: partial\n") {
		t.Errorf("report.md %q (%v), want the sent status written", b, err)
	}
}
