package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func TestAbortedBaseMergeReportsPartial(t *testing.T) {
	t.Parallel()
	const reason = "a.go: the base and run disagree about the default authentication mode"
	for _, name := range []string{"direct", "resume after acceptance"} {
		t.Run(name, func(t *testing.T) {
			r := newTopRun(t)
			r.verdictClean(topReport1)
			movedBase(r)
			wftest.FailApply(r.world, "git", "merge", "git merge: CONFLICT (content) in a.go")

			steps := []wftest.Step{designDone(), codeDrained(), roastRound(Converged, 0, topReport1),
				wftest.SubmitAt("ConflictAgent", map[string]any{"resolved": false, "reason": reason})}
			if name == "resume after acceptance" {
				steps = append(steps, wftest.CrashAt(wf.JournalAccepted), wftest.Resume())
			}
			tr := r.run(t, Options{Autonomous: true}, steps...)

			if tr.Terminal() != "BaseConflictHandback" {
				t.Fatalf("terminal %q, want BaseConflictHandback (route %v)", tr.Terminal(), tr.Route())
			}
			assertRouteOrderIn(t, tr.Route(), "", "AbsorbChecked", "ConflictAgent", "ReportRender", "BaseConflictHandback")
			for _, state := range []string{"ReportSweep", "ReportStalled", "Finish"} {
				if routeHas(tr, state) {
					t.Errorf("an unresolved base merge reached %s", state)
				}
			}
			if appliedWrites(r.world, "baseAbsorbed") || tr.RetriesSpent() != 0 {
				t.Errorf("unresolved conflict recorded absorption or spent a retry: retries = %d", tr.RetriesSpent())
			}
			issued := 0
			for _, rec := range tr.Journal() {
				if rec.State == "ConflictAgent" && rec.Kind == wf.JournalInstructionIssued {
					issued++
				}
				if rec.Kind == wf.JournalRunEnded {
					var end wf.RunEndedData
					if err := json.Unmarshal(rec.Data, &end); err != nil {
						t.Fatal(err)
					}
					if end.Outcome != wf.Partial {
						t.Errorf("ended outcome %q, want Partial", end.Outcome)
					}
				}
			}
			if issued != 1 {
				t.Errorf("issued %d conflict instructions, want one", issued)
			}
			for _, report := range []string{appliedReport(t, r.world), deliveredHandback(t, r.world)} {
				if !strings.HasPrefix(report, "status: not ready") || !strings.Contains(report, reason) {
					t.Errorf("report lacks not-ready status or the conflict reason:\n%s", report)
				}
				_, decisions, ok := strings.Cut(report, "## Needs your decision")
				if !ok || !strings.Contains(decisions, "Resolve the base merge before continuing ("+reason+")") {
					t.Errorf("report lacks the actionable conflict in Needs your decision:\n%s", report)
				}
			}
			if name == "resume after acceptance" && len(tr.Crashes()) != 1 {
				t.Errorf("crashes = %v, want one after accepted conflict result", tr.Crashes())
			}
			noFailurePassed(t, tr)
		})
	}
}
