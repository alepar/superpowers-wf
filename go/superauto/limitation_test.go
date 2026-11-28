package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Vision's ruling (2026-11-20, readiness policy): at a spent schedule, a
// Should-fix whose fix was tried (attempts recorded, not landed) becomes a
// documented limitation; a Blocking, or a Should-fix never tried, is parked
// as before. "Tried" is read from the ledger, never judged.
func TestSpentScheduleMakesATriedShouldFixALimitation(t *testing.T) {
	t.Parallel()
	sf := roastIn("a.go:1", "the retry loop never backs off", "Should-fix")
	bl := roastIn("b.go:2", "the parser panics on empty input", "Blocking")
	untried := roastIn("c.go:3", "the log line is misleading", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{sf, bl, untried})
	asRecorded(l, &sf, &bl, &untried)
	// Route-back attempts alone are not evidence: untried has two, and no
	// fix of it ran.
	l = l.Attempt("code-roast", []string{sf.ID, bl.ID, untried.ID})
	l = l.Attempt("code-roast", []string{sf.ID, bl.ID, untried.ID})
	ran := map[string][]string{sf.ID: {"F1", "F2"}, bl.ID: {"F3", "F4"}}
	l = Limit(EscalateSpent(l, OwnerCode, 3), func(e LedgerEntry) []string { return ran[e.ID] })
	if e := mustEntry(t, l, sf.ID); e.Status != StatusEscalated || e.Reason != LimitationCause(2, SpentCause(3)) {
		t.Errorf("tried Should-fix %+v, want %q", e, LimitationCause(2, SpentCause(3)))
	}
	if !strings.HasPrefix(LimitationCause(2, SpentCause(3)), "limitation (tried 2, not landed: ") {
		t.Errorf("limitation cause %q, want the ruling's form", LimitationCause(2, SpentCause(3)))
	}
	if e := mustEntry(t, l, bl.ID); e.Reason != SpentCause(3) {
		t.Errorf("tried Blocking %+v, want %q (never a limitation)", e, SpentCause(3))
	}
	if e := mustEntry(t, l, untried.ID); e.Reason != SpentCause(3) {
		t.Errorf("untried Should-fix %+v, want %q", e, SpentCause(3))
	}
	// A limitation is a spent finding: parked without a decision gate.
	if !spentOnly([]LedgerEntry{mustEntry(t, l, sf.ID)}) {
		t.Error("a limitation is not treated as spent (it would go to FindingDecision)")
	}
}

// The code loop's spent earlier-only batch turns a Should-fix into a limitation only on
// evidence that its fix ran: an in-epic fix bead of the entry whose task the
// progress ledger records as ended (complete or BLOCKED). Route-backs alone
// (a fake Code child that ran nothing) leave it parked as before. A limitation
// closes only its own verified fix beads: never a bead of another epic or a
// ledger-kept bead, whatever entry line it carries.
func TestCodeLoopSpentShouldFixBecomesALimitation(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		progress string
		limit    bool
	}{
		{"no fix ran", "", false},
		{"a fix ran and blocked", "Task 1 (F9): BLOCKED [code-state]\n", true},
		{"only an unverified bead ran", "Task 1 (X9): BLOCKED [code-state]\nTask 2 (Y9): BLOCKED [code-state]\n", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			baseline := codeProvenanceReplayFinding{
				ReportFinding: roastFinding(SeverityBlocking, "baseline.go:1"),
				landing:       TaskLanding{ID: "F1", Base: strings.Repeat("a", 40), Head: strings.Repeat("b", 40)},
			}
			earlier := codeProvenanceReplayFinding{
				ReportFinding: roastFinding(SeverityShouldFix, "calc.go:7"),
				provenance:    ProvenanceEarlier, attestation: "present before the first fix",
				landing: TaskLanding{ID: "F9"},
			}
			r := newCodeProvenanceReplay(t, baseline.landing.Base)
			r.params[DepthParam] = DepthQuick
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					raw, ok := next(d)
					if d.Adapter != "shell" || !slices.Contains(argvOfRead(d), "progress") {
						return raw, ok
					}
					var result shell.Result
					if err := json.Unmarshal(raw, &result); err != nil {
						t.Fatal(err)
					}
					result.Stdout += tc.progress
					raw, _ = json.Marshal(result)
					return raw, true
				}
			})
			steps := []wftest.Step{designDone(), codeDrained(), r.roast(1, baseline)}
			steps = append(steps, r.fix(baseline.landing.Head, true, []TaskLanding{baseline.landing}, baseline)...)
			steps = append(steps, r.roast(2, earlier))
			steps = append(steps, codePlanned(earlier.id())...)
			steps = append(steps, wftest.SubmitAt("fakeCodeRun", repeatCodeResult(func() CodeResult {
				bead, filed := r.filed["F9"]
				if !filed {
					t.Fatal("the earlier finding's fix bead was not filed")
				}
				bead.Status = "deferred"
				r.filed["F9"] = bead
				// Foreign and unobserved sibling beads carry the same attempt
				// marker. Only F9 may be closed based on its task evidence.
				r.filed["X9"] = bd.Issue{ID: "X9", Title: "ledger-kept: [k1] " + earlier.id(), Status: bd.Open, Parent: "OTHER", Description: bead.Description}
				r.filed["Y9"] = bd.Issue{ID: "Y9", Title: bead.Title, Status: bd.Open, Parent: "OTHER", Description: bead.Description}
				r.filed["Z9"] = bd.Issue{ID: "Z9", Title: bead.Title + " (b)", Status: bd.Open, Parent: "E1", Description: bead.Description}
				return drainedCodeResult()
			})))
			tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
			if tr.Terminal() != "Done" || routeVisits(tr, "RoastCode") != 2 {
				t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
			}
			e := mustEntry(t, r.readLedger(), earlier.id())
			if got := Attempts(e, "code-roast"); got != 1 {
				t.Errorf("earlier finding attempted %d times, want 1", got)
			}
			if got := isLimitation(e); got != tc.limit {
				t.Fatalf("entry %+v: limitation %v, want %v", e, got, tc.limit)
			}
			if tc.limit && (e.Reason != LimitationCause(1, SpentCause(2)) || !slices.Equal(e.Limited, []string{"F9"})) {
				t.Errorf("reason %q limited %v, want %q on [F9]", e.Reason, e.Limited, LimitationCause(1, SpentCause(2)))
			}
			closed := map[string]bool{}
			var kept bool
			for _, x := range wftest.Applied(r.world) {
				if x.Adapter == "bd" && x.Op == "close" {
					closed[fmt.Sprint(x.Args["id"])] = true
				}
				if is, ok := keptCreatedIssue(x); ok && strings.Contains(is.Title, earlier.id()) {
					kept = true
				}
			}
			if closed["X9"] || closed["Y9"] || closed["Z9"] {
				t.Errorf("closed a bead that is not the entry's own fix bead: %v", closed)
			}
			if closed["F9"] != tc.limit {
				t.Errorf("F9 closed %v, want %v", closed["F9"], tc.limit)
			}
			if tc.limit && kept {
				t.Error("a kept bead was filed for a limitation")
			}
		})
	}
}

// report.md lists a limitation under Limitations, with its attempts and
// cause, and not under Needs your decision; a parked Blocking stays there.
func TestReportListsLimitationsApart(t *testing.T) {
	t.Parallel()
	sf := roastIn("a.go:1", "the retry loop never backs off", "Should-fix")
	bl := roastIn("b.go:2", "the parser panics on empty input", "Blocking")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{sf, bl})
	asRecorded(l, &sf, &bl)
	l = Limit(EscalateSpent(l, OwnerCode, 3), func(LedgerEntry) []string { return []string{"F1"} })
	for _, id := range []string{sf.ID, bl.ID} {
		k, err := KeepEntry(mustEntry(t, l, id), true)
		if err != nil {
			t.Fatal(err)
		}
		l = l.Update(k)
	}
	body := renderReport(ReportInput{StatusLine: "status: clean", Ledger: &l})
	section := func(h string) string {
		i := strings.Index(body, "## "+h+"\n")
		if i < 0 {
			return ""
		}
		rest := body[i+len(h)+4:]
		if j := strings.Index(rest, "\n## "); j >= 0 {
			rest = rest[:j]
		}
		return rest
	}
	lim, dec := section("Limitations"), section("Needs your decision")
	if !strings.Contains(lim, sf.ID) || !strings.Contains(lim, "tried 1, not landed: fix budget spent (round 3)") {
		t.Errorf("Limitations section %q lacks the Should-fix with its attempts and cause", lim)
	}
	if strings.Contains(dec, sf.ID) {
		t.Errorf("Needs your decision lists the limitation: %q", dec)
	}
	if !strings.Contains(dec, bl.ID) || strings.Contains(lim, bl.ID) {
		t.Errorf("the parked Blocking is not under Needs your decision only: decision %q, limitations %q", dec, lim)
	}
}

// The hand-off carries the limitations report-status lists, under the
// status line, so the coordinator merging the branch sees them.
func TestHandoffCarriesTheLimitations(t *testing.T) {
	t.Parallel()
	line := "limitation: [Should-fix] calc.go:7 (0123456789ab): tried 2, not landed: fix budget spent (round 6)"
	p := handoffPlanOf(FinishInput{Branch: "b", BaseBranch: "main", Tip: "t", EpicID: "E1"}, "seat", "send", shell.Result{Stdout: "status: clean\n" + line + "\n"})
	if !p.Send || !strings.Contains(p.Message, "status: clean") || !strings.Contains(p.Message, line) {
		t.Errorf("hand-off message %q, want the clean status and the limitation", p.Message)
	}
}

// Vision's three cases, end to end: the real ledger spent park, the real
// report-status, and the run outcome the status line gives. A Should-fix
// tried through its schedule ends success (with its limitation listed); a
// Blocking in the same shape ends partial; a parked work task ends partial.
func TestReadinessOfLimitationsBlockingAndParkedTasks(t *testing.T) {
	t.Parallel()
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	status := func(t *testing.T, sev string, parkedTask bool) string {
		dir := t.TempDir()
		if err := os.WriteFile(filepath.Join(dir, "run.md"), clean, 0o644); err != nil {
			t.Fatal(err)
		}
		f := roastIn("calc.go:7", "Div by zero panics", sev)
		l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
		asRecorded(l, &f)
		l = Limit(EscalateSpent(l, OwnerCode, 3), func(LedgerEntry) []string { return []string{"F1", "F2"} })
		k, err := KeepEntry(mustEntry(t, l, f.ID), true)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, FindingsPath), []byte(l.Update(k).Render()), 0o644); err != nil {
			t.Fatal(err)
		}
		if parkedTask {
			if err := os.WriteFile(filepath.Join(dir, ParkedPath), []byte("[\n  {\n    \"kind\": \"task-blocked\",\n    \"id\": \"E1.3\",\n    \"parked\": true\n  }\n]\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		out, err := exec.Command("bash", realReportStatus(t), filepath.Join(dir, "run.md"), "--tip", "3f9c2e1").Output()
		if err != nil {
			t.Fatalf("report-status: %v", err)
		}
		return string(out)
	}
	t.Run("Should-fix limitation", func(t *testing.T) {
		out := status(t, "Should-fix", false)
		if got := RunOutcomeOf(firstLine(out)); got != wf.Success {
			t.Errorf("outcome %s (%q), want success", got, firstLine(out))
		}
		if !strings.Contains(out, "limitation: [Should-fix] calc.go:7") {
			t.Errorf("report-status lists no limitation:\n%s", out)
		}
	})
	t.Run("Blocking", func(t *testing.T) {
		if out := status(t, "Blocking", false); RunOutcomeOf(firstLine(out)) != wf.Partial {
			t.Errorf("Blocking %q, want partial", firstLine(out))
		}
	})
	t.Run("parked work task", func(t *testing.T) {
		if out := status(t, "Should-fix", true); RunOutcomeOf(firstLine(out)) != wf.Partial {
			t.Errorf("parked work task %q, want partial", firstLine(out))
		}
	})
}

// A design finding at the design budget is kept and filed for Code: it is
// never a limitation, however often the design fixer tried it.
func TestDesignSpentShouldFixIsNotALimitation(t *testing.T) {
	t.Parallel()
	f := roastIn("§ goal", "the goal omits rollback", "Should-fix")
	l := NewLedger().Merge(SourceDesignRoast, 1, []Finding{f})
	asRecorded(l, &f)
	l = Limit(EscalateSpent(l, OwnerDesign, 2), func(LedgerEntry) []string { return []string{"F1"} })
	if e := mustEntry(t, l, f.ID); e.Reason != SpentCause(2) {
		t.Errorf("design entry %+v, want %q", e, SpentCause(2))
	}
}

// A limitation a later round raises to Blocking is a Blocking parked at a
// spent schedule: never listed as a limitation, back under Needs your
// decision with the cause it was parked for.
func TestRaisedLimitationIsParkedBlocking(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "the retry loop never backs off", "Should-fix")
	l := Limit(EscalateSpent(NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}), OwnerCode, 3), func(LedgerEntry) []string { return []string{"F1"} })
	asRecorded(l, &f)
	k, err := KeepEntry(mustEntry(t, l, f.ID), true)
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(k)
	raised := f
	raised.Severity = "Blocking"
	l = l.Merge(SourceFinalReview, 4, []Finding{raised})
	e := mustEntry(t, l, f.ID)
	if isLimitation(e) || e.Reason != SpentCause(3) || e.Severity != "Blocking" {
		t.Errorf("raised entry %+v, want a Blocking parked as %q", e, SpentCause(3))
	}
	if lines := RenderLimitations(l); len(lines) != 0 {
		t.Errorf("Limitations lists a Blocking: %q", lines)
	}
	if lines := RenderNeedsDecision(l); len(lines) != 1 || !strings.Contains(lines[0], f.ID) {
		t.Errorf("Needs your decision %q, want the raised Blocking", lines)
	}
}

// handback.md, the report the driver relays to the person, carries the
// Limitations section too.
func TestHandbackCarriesTheLimitations(t *testing.T) {
	t.Parallel()
	f := roastIn("a.go:1", "the retry loop never backs off", "Should-fix")
	l := Limit(EscalateSpent(NewLedger().Merge(SourceCodeRoast, 1, []Finding{f}), OwnerCode, 3), func(LedgerEntry) []string { return []string{"F1"} })
	asRecorded(l, &f)
	k, err := KeepEntry(mustEntry(t, l, f.ID), true)
	if err != nil {
		t.Fatal(err)
	}
	l = l.Update(k)
	hb := renderHandback(ReportInput{StatusLine: "status: clean", Ledger: &l})
	if !strings.Contains(hb, "## Limitations") || !strings.Contains(hb, f.ID) {
		t.Errorf("handback lacks the limitation:\n%s", hb)
	}
}

// "Tried" reads every fix attempt of the entry: a later confirmation of the
// same finding does not erase the evidence that a fix ran, and a kept event
// is never an attempt.
func TestTriedEvidenceSurvivesAConfirmation(t *testing.T) {
	t.Parallel()
	f := roastIn("calc.go:7", "Div by zero panics", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	l = l.Attempt("code-roast", []string{f.ID})
	attempt := mustEntry(t, l, f.ID).History[len(mustEntry(t, l, f.ID).History)-1].Seq
	l = l.Merge(SourceCodeRoast, 2, []Finding{f}) // the next roast confirms it again
	e := mustEntry(t, l, f.ID)
	e.History = append(e.History, LedgerEvent{Seq: 90, Event: EventKept})
	beads := []bd.Issue{
		{ID: "F9", Title: "fix-code-1: [Should-fix] calc.go:7", Status: "deferred", Parent: "E1", Description: fmt.Sprintf("x\nentry: %s seq: %d", f.ID, attempt)},
		{ID: "K9", Title: "fix-code-2: [Should-fix] calc.go:7", Status: bd.Open, Parent: "E1", Description: fmt.Sprintf("x\nentry: %s seq: 90", f.ID)},
	}
	var got []string
	for _, b := range attemptedFixBeads(e, beads, "E1") {
		got = append(got, b.ID)
	}
	if !slices.Equal(got, []string{"F9"}) {
		t.Errorf("attempted fix beads %v, want [F9] (the confirmed-over attempt counts; a kept seq never does)", got)
	}
}
