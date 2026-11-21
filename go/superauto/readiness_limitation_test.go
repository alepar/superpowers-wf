package superauto

import (
	"os"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// A documented limitation (an escalated, parked Should-fix whose reason is
// "limitation (tried N, not landed: ...)", with its verified fix bead) is
// listed and never outstanding: report-status prints clean for it, so
// Readiness names no parked finding for it and report.md's Verdict reads
// "Ready to land" when nothing else is open.
func TestVerdictIsReadyOverADocumentedLimitation(t *testing.T) {
	needBash(t)
	f := roastIn("§ Naming", "the name misleads", "Should-fix")
	l := EscalateSpent(NewLedger().Merge(SourceDesignRoast, 3, []Finding{f}), OwnerDesign, 3)
	kept, err := KeepEntry(mustEntry(t, l, f.ID), true)
	if err != nil {
		t.Fatal(err)
	}
	kept.Reason, kept.Limited = LimitationCause(2, kept.Reason), []string{"F9"}
	l = l.Update(kept)
	if e := mustEntry(t, l, f.ID); !isLimitation(e) {
		t.Fatalf("fixture is no limitation: %+v", e)
	}
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	dir := ledgerDir(t, string(clean), ledgerText(t, l.Render()))
	status := reportStatusIn(t, dir)
	if status != "status: clean" {
		t.Fatalf("report-status printed %q over a limitation, want clean", status)
	}
	if r := readinessIn(t, dir); !r.Ready || len(r.ReadyReasons) != 0 {
		t.Fatalf("readiness ready=%v %q beside %q", r.Ready, r.ReadyReasons, status)
	}

	findingsLedgerRead = "present\n" + l.Render()
	defer func() { findingsLedgerRead = "absent\n" }()
	r := newTopRun(t)
	tr := r.run(t, Options{Autonomous: true, SkipCodeRoast: true}, append([]wftest.Step{designDone(), codeDrained()}, reportSteps()...)...)
	if tr.Terminal() != "Done" {
		t.Fatalf("terminal %q, route %v", tr.Terminal(), tr.Route())
	}
	if got := runEndedOutcome(t, tr); got != wf.Success {
		t.Errorf("run_ended outcome = %s, want success", got)
	}
	report := appliedReport(t, r.world)
	verdict := report[strings.Index(report, "## Verdict"):]
	if end := strings.Index(verdict[2:], "\n## "); end >= 0 {
		verdict = verdict[:end+2]
	}
	if !strings.Contains(verdict, "Ready to land.") || strings.Contains(verdict, "finding parked") {
		t.Errorf("the Verdict over a limitation:\n%s", verdict)
	}
}
