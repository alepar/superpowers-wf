package superauto

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

type reviewRoundPlan func() fixPlan

func (p reviewRoundPlan) MarshalJSON() ([]byte, error) { return json.Marshal(p()) }

// Vision's rule (2026-11-20, after r3-terra): after the first code-roast
// round that confirms no Blocking, Should-fix findings get one more fix
// round, then the loop proceeds (whatever Should-fix is still open goes the
// limitation path). A new Blocking, from a later roast or a final review,
// always gets its fix round while the schedule allows.
func TestShouldFixRoundUsed(t *testing.T) {
	t.Parallel()
	blk := func(anchor string) Finding { return roastIn(anchor, "a Blocking at "+anchor, "Blocking") }
	sf := func(anchor string) Finding { return roastIn(anchor, "a Should-fix at "+anchor, "Should-fix") }
	settle := func(l Ledger, id string) Ledger {
		e := mustEntry(t, l, id)
		e.Status = StatusApplied
		return l.Update(e)
	}
	b1, s2, s3 := blk("a.go:1"), sf("b.go:2"), sf("c.go:3")
	r1 := settle(NewLedger().Merge(SourceCodeRoast, 1, []Finding{b1}), b1.ID)
	r2 := r1.Merge(SourceCodeRoast, 2, []Finding{s2})
	r3 := r2.Merge(SourceCodeRoast, 3, []Finding{s3})
	if shouldFixRoundUsed(r1) {
		t.Error("R1 confirmed a Blocking: the loop goes on")
	}
	if shouldFixRoundUsed(r2) {
		t.Error("R2 is the first round with no Blocking: its Should-fix get their round")
	}
	if !shouldFixRoundUsed(r3) {
		t.Error("R3 follows the Should-fix round with no Blocking: the loop proceeds (terra's R3/R4 rounds)")
	}
	// A Blocking a later round raises gets its round; the loop proceeds at
	// the next round with none.
	b4 := blk("d.go:4")
	r4 := r3.Merge(SourceCodeRoast, 4, []Finding{b4})
	if shouldFixRoundUsed(r4) {
		t.Error("R4 raised a Blocking: it gets its fix round")
	}
	r5 := settle(r4, b4.ID).Merge(SourceCodeRoast, 5, nil)
	if !shouldFixRoundUsed(r5) {
		t.Error("R5 has no Blocking after the Should-fix round was spent: the loop proceeds")
	}
	// A final-review Blocking raised since the last roast round holds the
	// next round open; so does a Blocking still open.
	fb := blk("e.go:5")
	fr := r3.Merge(SourceFinalReview, 1, []Finding{fb}).Merge(SourceCodeRoast, 4, nil)
	if shouldFixRoundUsed(fr) {
		t.Error("a final-review Blocking raised before R4 gets its fix round")
	}
	if shouldFixRoundUsed(settle(fr, fb.ID).Merge(SourceCodeRoast, 5, nil).Merge(SourceCodeRoast, 6, nil)) != true {
		t.Error("once the final-review Blocking landed, the next Blocking-free round proceeds")
	}
	open := NewLedger().Merge(SourceCodeRoast, 1, []Finding{blk("f.go:6")}).Merge(SourceCodeRoast, 2, nil).Merge(SourceCodeRoast, 3, nil)
	if shouldFixRoundUsed(open) {
		t.Error("a Blocking still open is never parked by the Should-fix rule")
	}
}

// The first Blocking-free round grants unattempted Should-fixes their fix
// opportunity. Qualifying findings whose fixes land may continue within the
// depth schedule. At the schedule cap they can trigger one grace for every open
// unattempted Should-fix, including one previously punch-listed. Earlier
// findings get their one attempt without authorizing another roast.
func TestLastRoundShouldFixGetsOneExtraRound(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		depth string
		sevs  []string // per roast round, the extra round's last
		exit  int      // the round the loop would exit on without the extra round
		// unlanded: the extra fix ends but never merges. The loop exits
		// with the finding as a limitation and spends no follow-up roast.
		unlanded bool
		// finalReview: an open final-review Should-fix joins the exit round,
		// so the grace is granted through LedgerSpentKeep (a mixed exit).
		finalReview bool
		// failKept: the mixed exit's kept-bead filing fails, so no route-back
		// is taken: the grace is not consumed (rule 3 final round).
		failKept bool
		// punchRound is the round that punch-lists the Windows console
		// finding. wantAttemptRound is the round that must try its fix.
		punchRound, wantAttemptRound int
		unreadableProposalLedger     bool
	}{
		{"the capped round", DepthQuick, []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 3, false, false, false, 0, 0, false},
		{"the capped round, its extra fix not landed", DepthQuick, []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 3, true, false, false, 0, 0, false},
		{"the capped round, a mixed exit", DepthQuick, []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 3, false, true, false, 0, 0, false},
		{"the capped round, a mixed exit whose filing fails", DepthQuick, []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 3, false, true, true, 0, 0, false},
		{"an earlier finding after the Blocking-free grant", "", []string{"Blocking", "Should-fix", "Should-fix"}, 3, false, false, false, 0, 0, false},
		{"a later qualifying Blocking before the earlier finding", "", []string{"Blocking", "Should-fix", "Blocking", "Should-fix"}, 4, false, false, false, 0, 0, false},
		{"first Blocking-free round includes the punch-listed Windows finding", "", []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 4, false, false, false, 3, 3, false},
		{"first Blocking-free round includes an earlier punch-listed Windows finding", "", []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 4, false, false, false, 2, 3, false},
		{"capped grace includes an earlier punch-listed Windows finding", DepthQuick, []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 3, false, false, false, 2, 3, false},
		{"first Blocking-free round with an unreadable proposal ledger", "", []string{"Blocking", "Blocking", "Should-fix", "Should-fix"}, 4, false, false, false, 3, 3, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rfs [][]ReportFinding
			var ids []string
			windows := roastFinding("Should-fix", "console_windows_test.go:7")
			windows.Claim = "Windows console tests share the event queue"
			windowsID := roastIn(windows.Location, windows.Claim, windows.Severity).ID
			windowsKey := "[Should-fix] " + windows.Location
			for k, sev := range tc.sevs {
				rf := roastFinding(sev, fmt.Sprintf("g%d.go:%d", k+1, k+1))
				fs := []ReportFinding{rf}
				if k+1 == tc.punchRound {
					fs = append(fs, windows)
				}
				rfs = append(rfs, fs)
				ids = append(ids, roastIn(rf.Location, rf.Claim, sev).ID)
			}
			ledger := NewLedger().Render()
			r := newTopRun(t)
			if tc.depth != "" {
				r.params[DepthParam] = tc.depth
			}
			codeLedgerWorld(t, r, &ledger)
			for k := range tc.sevs {
				r.setRoast(fmt.Sprintf("/records/demo-roast-pr-%d.md", k+1), roastResult("Blocking", nil, rfs[k]...))
				// Serve the punch-list row even if scope includes it, to
				// exercise a carried projection as well as the filter.
				var punched string
				if k+1 == tc.punchRound {
					punched = windowsKey + "\n"
				}
				wftest.Set(r.world, shell.Observe(shell.Run("cat", rec(strings.NewReplacer("{mode}", "pr", "{round}", fmt.Sprint(k+1)).Replace(PunchListPath)))), shell.Result{Stdout: punched})
			}
			var workItems []string
			var windowsDisposition string
			var proposalLedgerUnreadable, windowsFixFiled, unplanned bool
			r.onApply = func(e wf.ExternalEffect) {
				if e.Adapter == "bd" && e.Op == "create" {
					raw, _ := json.Marshal(e.Args["issue"])
					var is bd.Issue
					_ = json.Unmarshal(raw, &is)
					windowsFixFiled = windowsFixFiled || filedFor(is, windowsID)
				}
				if e.Adapter != "shell" {
					return
				}
				argv, _ := json.Marshal(e.Args["argv"])
				switch {
				case proposalLedgerUnreadable && strings.Contains(string(argv), "/"+codeFixPlanPath):
					proposalLedgerUnreadable = false
				case proposalLedgerUnreadable && strings.Contains(string(argv), "/"+strings.ReplaceAll(codeFixPlanOffPath, "{round}", strconv.Itoa(tc.wantAttemptRound))):
					proposalLedgerUnreadable = false
					unplanned = true
				case strings.Contains(string(argv), "/"+codeFixWorkItemsPath):
					raw, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
					workItems = append(workItems, string(raw))
				case tc.punchRound > 0 && strings.Contains(string(argv), "/"+strings.ReplaceAll(ScopeFilterPath, "{round}", strconv.Itoa(tc.punchRound))):
					raw, _ := base64.StdEncoding.DecodeString(e.Args["stdin"].(string))
					var scope struct{ Findings []scopeRecordEntry }
					if err := json.Unmarshal(raw, &scope); err != nil {
						t.Fatal(err)
					}
					for _, row := range scope.Findings {
						if row.Key == windowsKey {
							windowsDisposition = row.Disposition
						}
					}
				}
			}
			plan := func(k int) []wftest.Step {
				if tc.punchRound == 0 {
					return codePlanned(ids[k-1])
				}
				if tc.unreadableProposalLedger && k == tc.wantAttemptRound {
					omitWindows := reviewRoundPlan(func() fixPlan {
						proposalLedgerUnreadable = true
						return planOf(ids[k-1])
					})
					return []wftest.Step{
						wftest.SubmitAt("CodeFixPropose", omitWindows),
						wftest.SubmitAt("CodeFixPropose", omitWindows),
					}
				}
				// The proposer plans every work item it actually receives,
				// so a missing item can reach the end of the loop untried.
				p := reviewRoundPlan(func() fixPlan {
					work := workItems[len(workItems)-1]
					actual := []string{ids[k-1]}
					lw, err := Parse(ledger)
					if err != nil {
						t.Fatal(err)
					}
					if shown := lw.canon(windowsID); strings.Contains(work, shown+" [Should-fix] ") {
						actual = append(actual, shown)
					}
					return planOf(actual...)
				})
				var steps []wftest.Step
				if k == tc.wantAttemptRound {
					steps = append(steps, wftest.ValidateAt("CodeFixPropose", planOf(ids[k-1])))
				}
				return append(steps, wftest.SubmitAt("CodeFixPropose", p),
					wftest.SubmitAt("CodeFixCrossCheck", crossCheckOut{Conflicts: []planConflict{}}))
			}
			grace := tc.depth == DepthQuick
			landed := func(id string) bool {
				return id != windowsID && (!tc.unlanded || id != ids[tc.exit-1])
			}
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					argv, _ := json.Marshal(d.Args["argv"])
					l, err := Parse(ledger)
					if err != nil {
						return next(d)
					}
					beads := []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}
					var progress strings.Builder
					for _, e := range l.Entries {
						for _, ev := range e.History {
							if ev.Event == EventAttempt && ev.Site == "code-roast" {
								id := fmt.Sprintf("B%d", ev.Seq)
								beads = append(beads, bd.Issue{ID: id, Title: "fix-code-" + id, Status: bd.Closed, Parent: "E1", Description: fmt.Sprintf("fix\nentry: %s seq: %d", e.Ref(), ev.Seq)})
								fmt.Fprintf(&progress, "Task 1 (%s): complete [code-state]\n", id)
								if landed(e.Ref()) {
									fmt.Fprintf(&progress, "Merge: %s — complete [code-merge]\n", id)
								}
							}
						}
					}
					switch {
					case proposalLedgerUnreadable && d.Adapter == "shell" && strings.Contains(string(argv), `"findings"`):
						raw, _ := json.Marshal(shell.Result{Stdout: "invalid ledger"})
						return raw, true
					case d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:E1":
						raw, _ := json.Marshal(beads)
						return raw, true
					case d.Adapter == "shell" && strings.Contains(string(argv), `"progress"`):
						raw, _ := json.Marshal(shell.Result{Stdout: progress.String()})
						return raw, true
					}
					return next(d)
				}
			})
			roast := func(k int) wftest.Step {
				// Like the real child, publish the mark and its findings
				// before the caller freezes the work from the result.
				written := false
				return wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
					head := fmt.Sprintf("%040x", k)
					out := RoastResult{Verdict: NotConverged, ReviewedHead: head,
						Report: wf.Ref[RoastReport]{Path: fmt.Sprintf("/records/demo-roast-pr-%d.md", k)}}
					for _, f := range rfs[k-1] {
						if f.Severity == "Blocking" {
							out.Blocking++
						}
						if k == 1 {
							continue
						}
						id := roastIn(f.Location, f.Claim, f.Severity).ID
						provenance := ProvenanceIntroduced
						if !grace && k == tc.exit || id == windowsID && k == tc.wantAttemptRound {
							provenance = ProvenanceEarlier
						}
						out.RoundFindings = append(out.RoundFindings, RoundFinding{ID: id, Severity: f.Severity, Provenance: provenance})
					}
					if !written {
						l, err := Parse(ledger)
						if err != nil {
							t.Fatal(err)
						}
						l = roastLedgerMerge(l, SourceCodeRoast, k, rfs[k-1], nil, head)
						if tc.finalReview && k == tc.exit {
							// An already-attempted final-review finding requires
							// a kept bead before the grace may route back.
							f := roastIn("fr.go:9", "the final review's Should-fix", "Should-fix")
							l = l.Merge(SourceFinalReview, 1, []Finding{f}).Attempt("final-review", []string{f.ID})
						}
						ledger = l.Render()
						written = true
					}
					return out
				}))
			}
			fix := func(k int) wftest.Step {
				return wftest.SubmitAt("fakeCodeRun", repeatCodeResult(func() CodeResult {
					l, err := Parse(ledger)
					if err != nil {
						t.Fatal(err)
					}
					out := drainedCodeResult()
					out.Landings = nil
					if e := mustEntry(t, l, ids[k-1]); landed(e.ID) {
						if seq := lastAttemptSeq(e, "code-roast"); seq != 0 {
							landing := TaskLanding{ID: fmt.Sprintf("B%d", seq),
								Base: fmt.Sprintf("%040x", k), Head: fmt.Sprintf("%040x", k+1)}
							if !grace && k == tc.exit {
								landing.Review = TaskLandingReview{Entry: e.ID, AttemptSeq: seq, Head: landing.Head, Verdict: verdictClean}
							}
							out.Landings = []TaskLanding{landing}
						}
					}
					return out
				}))
			}
			steps := []wftest.Step{designDone(), codeDrained()}
			for k := 1; k < tc.exit; k++ {
				r.filter = ScopeFilterResult{}
				if k == tc.punchRound {
					// The Windows finding is the round's second listed finding.
					r.filter.Findings = []ScopeFilterEntry{{ID: rid(fmt.Sprintf("r%d.2", k)), Disposition: "punch-list", Reason: "separate Windows test change"}}
				}
				steps = append(steps, roast(k), wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
				steps = append(steps, plan(k)...)
				steps = append(steps, fix(k))
			}
			if tc.failKept {
				failedKept := false
				wftest.FailApplyIf(r.world, func(e wf.ExternalEffect) string {
					if raw, _ := json.Marshal(e); strings.Contains(string(raw), `"ledger-kept"`) {
						failedKept = true
						return "bd create failed"
					}
					return ""
				})
				steps = append(steps, roast(tc.exit))
				tr := r.run(t, Options{Autonomous: true}, steps...)
				if !failedKept || routeVisits(tr, "LedgerSpentKeep") != 1 || tr.Terminal() == "Done" {
					t.Fatalf("want a failed kept-bead write at LedgerSpentKeep before grace; failed = %t, route %v", failedKept, tr.Route())
				}
				if n := routeVisits(tr, "LedgerFixerGated"); n != 0 {
					t.Errorf("%d route-backs past a failed filing, want 0", n)
				}
				l, err := Parse(ledger)
				if err != nil {
					t.Fatal(err)
				}
				if l.Graces["code-roast"] != 0 {
					t.Errorf("the grace was recorded with no route-back taken: graces %v", l.Graces)
				}
				return
			}
			steps = append(steps, roast(tc.exit))
			steps = append(steps, plan(tc.exit)...)
			steps = append(steps, fix(tc.exit))
			wantRoasts := tc.exit
			if grace && !tc.unlanded {
				wantRoasts++
				steps = append(steps, roast(wantRoasts))
			}
			tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
			if tr.Terminal() != "Done" {
				t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
			}
			if n := routeVisits(tr, "RoastCode"); n != wantRoasts {
				t.Errorf("%d code roast rounds, want %d", n, wantRoasts)
			}
			if tc.finalReview {
				assertRouteOrder(t, tr.Route(), "LedgerSpentKeep", "LedgerFixerGated")
			}
			l, err := Parse(ledger)
			if err != nil {
				t.Fatal(err)
			}
			e := mustEntry(t, l, ids[tc.exit-1])
			switch {
			case tc.unlanded && !isLimitation(e):
				t.Errorf("the exit round's Should-fix %+v, want a limitation: its extra fix ran and did not land", e)
			case !tc.unlanded && e.Status != StatusApplied:
				t.Errorf("the exit round's Should-fix %+v, want applied after its extra round", e)
			}
			grants := 0
			if grace {
				grants = 1
			}
			if got := l.Graces["code-roast"]; got != grants {
				t.Errorf("graces used = %d, want %d", got, grants)
			}
			if wantRoasts > tc.exit {
				if e := mustEntry(t, l, ids[tc.exit]); e.Status != StatusEscalated || !e.Parked || Attempts(e, "code-roast") != 0 {
					t.Errorf("the extra roast's own Should-fix %+v, want parked without a second grace", e)
				}
			}
			if tc.wantAttemptRound != 0 {
				wantRefusals := 1
				if tc.unreadableProposalLedger {
					wantRefusals = 2
					if !unplanned || !windowsFixFiled {
						t.Errorf("unplanned fallback = %t, Windows fix filed = %t, want both", unplanned, windowsFixFiled)
					}
				}
				got := refusals(t, tr, "CodeFixPropose")
				if len(got) != wantRefusals {
					t.Errorf("refusals of a plan omitting the Windows finding = %v, want %d refusals", got, wantRefusals)
				}
				e := mustEntry(t, l, windowsID)
				for _, refusal := range got {
					if !strings.Contains(refusal, e.ID) {
						t.Errorf("refusal %q, want it to name %s", refusal, e.ID)
					}
				}
				if n := Attempts(e, "code-roast"); n != 1 || !isLimitation(e) {
					t.Errorf("Windows finding ended %s (%s), with %d attempts; want one attempted fix and a limitation", e.Status, e.Reason, n)
				}
				wantDisposition := "punch-list"
				if tc.punchRound == tc.wantAttemptRound {
					wantDisposition = "in-scope"
				}
				if windowsDisposition != wantDisposition {
					t.Errorf("Windows finding scoped as %q, want %q", windowsDisposition, wantDisposition)
				}
				for i, work := range workItems {
					if got := strings.Contains(work, e.ID+" [Should-fix] "); got != (i+1 == tc.wantAttemptRound) {
						t.Errorf("Windows finding in round %d's work items = %t, want it only in round %d", i+1, got, tc.wantAttemptRound)
					}
				}
			}
		})
	}
}

// (a) review round 2: rounds, not marks (a narrowing row's Merge adds a
// second mark to round 1: marks [1, 1, 2]); and every live code Blocking
// holds the loop, an escalated one still landing included, while one parked
// on its own does not.
func TestShouldFixRoundUsedCountsRoundsAndLiveBlockings(t *testing.T) {
	t.Parallel()
	b1, s2 := roastIn("a.go:1", "a Blocking at a.go:1", "Blocking"), roastIn("b.go:2", "a Should-fix at b.go:2", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{b1})
	asRecorded(l, &b1)
	e := mustEntry(t, l, b1.ID)
	e.Status = StatusApplied
	l = l.Update(e).Merge(SourceCodeRoast, 1, nil).Merge(SourceCodeRoast, 2, []Finding{s2}) // marks [1, 1, 2]
	if shouldFixRoundUsed(l) {
		t.Error("marks [1, 1, 2]: round 2 is the first round with no Blocking; its Should-fix get their round")
	}
	if !shouldFixRoundUsed(l.Merge(SourceCodeRoast, 3, nil)) {
		t.Error("round 3 follows the Should-fix round with no Blocking: the loop proceeds")
	}
	// A Blocking escalated (attempted, not landed) is live: it holds the loop.
	b4 := roastIn("d.go:4", "a Blocking at d.go:4", "Blocking")
	live := NewLedger().Merge(SourceCodeRoast, 1, []Finding{b4}).Attempt("code-roast", []string{b4.ID})
	esc, err := Escalate(mustEntry(t, live, b4.ID), "contested")
	if err != nil {
		t.Fatal(err)
	}
	live = live.Update(esc).Merge(SourceCodeRoast, 2, nil).Merge(SourceCodeRoast, 3, nil)
	if shouldFixRoundUsed(live) {
		t.Error("an escalated Blocking still landing holds the loop")
	}
	parked, err := KeepEntry(mustEntry(t, live, b4.ID), true)
	if err != nil {
		t.Fatal(err)
	}
	if !shouldFixRoundUsed(live.Update(parked)) {
		t.Error("a Blocking parked on its own disposition does not hold the loop")
	}
}

// (a) review round 2: a findings ledger CapThrashTest cannot read or parse is
// its failure (retried, then the ledger exit), never a local fix round.
func TestCapThrashTestLedgerReadFailureTakesTheFailureRoute(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Should-fix", "h.go:1")
	ledger := NewLedger().Render()
	r := newTopRun(t)
	codeLedgerWorld(t, r, &ledger)
	r.setRoast("/records/demo-roast-pr-1.md", roastResult("Blocking", nil, rf))
	wftest.Set(r.world, shell.Observe(shell.Run("cat", rec(strings.NewReplacer("{mode}", "pr", "{round}", "1").Replace(PunchListPath)))), shell.Result{})
	broken := false
	// The step-back record is written on the way into CapThrashTest: from
	// then on the ledger reads malformed.
	r.onApply = func(e wf.ExternalEffect) {
		if raw, _ := json.Marshal(e); strings.Contains(string(raw), "step-back-file") {
			broken = true
		}
	}
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			argv, _ := json.Marshal(d.Args["argv"])
			if broken && d.Adapter == "shell" && strings.Contains(string(argv), `"findings-ledger"`) {
				raw, _ := json.Marshal(shell.Result{Stdout: "present\n{ not json"})
				return raw, true
			}
			if broken && d.Adapter == "shell" && strings.Contains(string(argv), `"findings"`) {
				raw, _ := json.Marshal(shell.Result{Stdout: "{ not json"})
				return raw, true
			}
			return next(d)
		}
	})
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(), roastRound(NotConverged, 1, "/records/demo-roast-pr-1.md"),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()))
	route := tr.Route()
	i := slices.Index(route, "CapThrashTest")
	if i < 0 || i+1 >= len(route) || route[i+1] == "ScopeAgent" {
		t.Errorf("route %v: an unreadable ledger at CapThrashTest went on to a local fix", route)
	}
}

// (a) final round: CapThrashTest reads the ledger with findingsReadScript
// (guard-audit's read, d914a812): a missing findings.json is no ledger, but
// one that exists and cannot be read (here a directory: cat fails) is the
// state's failure, never a new ledger and a local fix round.
func TestCapThrashTestUnreadableFindingsPathTakesTheFailureRoute(t *testing.T) {
	t.Parallel()
	rf := roastFinding("Should-fix", "h.go:1")
	ledger := NewLedger().Render()
	r := newTopRun(t)
	codeLedgerWorld(t, r, &ledger)
	r.setRoast("/records/demo-roast-pr-1.md", roastResult("Blocking", nil, rf))
	wftest.Set(r.world, shell.Observe(shell.Run("cat", rec(strings.NewReplacer("{mode}", "pr", "{round}", "1").Replace(PunchListPath)))), shell.Result{})
	broken := false
	r.onApply = func(e wf.ExternalEffect) {
		if raw, _ := json.Marshal(e); strings.Contains(string(raw), "step-back-file") {
			broken = true
		}
	}
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			var argv []string
			raw, _ := json.Marshal(d.Args["argv"])
			_ = json.Unmarshal(raw, &argv)
			if broken && d.Adapter == "shell" && len(argv) > 2 && argv[2] == findingsReadScript {
				out, _ := json.Marshal(shell.Result{Exit: 1, Stdout: "present\n", Stderr: "cat: /records/findings.json: Is a directory"})
				return out, true
			}
			return next(d)
		}
	})
	tr := r.run(t, Options{Autonomous: true}, designDone(), codeDrained(), roastRound(NotConverged, 1, "/records/demo-roast-pr-1.md"),
		wftest.SubmitAt("StepBackAgent", stepBackLocal()))
	route := tr.Route()
	i := slices.Index(route, "CapThrashTest")
	if i < 0 || i+1 >= len(route) || route[i+1] == "ScopeAgent" {
		t.Errorf("route %v: an unreadable findings.json at CapThrashTest went on to a local fix", route)
	}
}

// findingsReadScript on the real filesystem: absent, present, and a path that
// exists and cannot be read.
func TestFindingsReadScriptTellsAbsentFromUnreadable(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	read := func(p string) (shell.Result, error) {
		cmd := exec.Command("bash", "-c", findingsReadScript, "findings-ledger", p)
		var out, errb strings.Builder
		cmd.Stdout, cmd.Stderr = &out, &errb
		err := cmd.Run()
		code := 0
		if ee, ok := err.(*exec.ExitError); ok {
			code, err = ee.ExitCode(), nil
		}
		return shell.Result{Exit: code, Stdout: out.String(), Stderr: errb.String()}, err
	}
	if text, bad := findingsSource(read(filepath.Join(dir, "missing.json"))); text != "" || bad != "" {
		t.Errorf("missing: %q %q, want no ledger", text, bad)
	}
	file := filepath.Join(dir, "findings.json")
	if err := os.WriteFile(file, []byte("{\"version\":1}\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if text, bad := findingsSource(read(file)); bad != "" || !strings.Contains(text, "version") {
		t.Errorf("present: %q %q", text, bad)
	}
	sub := filepath.Join(dir, "as-dir.json")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	if _, bad := findingsSource(read(sub)); bad == "" {
		t.Error("a directory in place of findings.json read as usable")
	}
}

// Rule 3's latest round is a round, not a RoundMark: a Should-fix the round
// raised before a second mark of the same round (a narrowing re-merge) is
// still that round's.
func TestLastRoundShouldFixCountsRounds(t *testing.T) {
	t.Parallel()
	b1, s3 := roastIn("a.go:1", "a Blocking at a.go:1", "Blocking"), roastIn("c.go:3", "a Should-fix at c.go:3", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{b1}).Merge(SourceCodeRoast, 2, nil).
		Merge(SourceCodeRoast, 3, []Finding{s3}).Merge(SourceCodeRoast, 3, nil) // marks [1, 2, 3, 3]
	asRecorded(l, &s3)
	if got := lastRoundShouldFix(l); !slices.Equal(got, []string{s3.ID}) {
		t.Errorf("last round's new Should-fix %v, want [%s]", got, s3.ID)
	}
	if got := lastRoundShouldFix(l.Merge(SourceCodeRoast, 4, nil)); len(got) != 0 {
		t.Errorf("round 4 raised nothing: %v", got)
	}
}

// Rule 3 review round 2: the grace is recorded in the ledger, which a
// successor carries, so it is once per run chain; and an attempt at any site
// (a final-review fix included) is a prior attempt.
func TestLastRoundGraceIsRecordedInTheLedger(t *testing.T) {
	t.Parallel()
	s3 := roastIn("c.go:3", "a Should-fix at c.go:3", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, nil).Merge(SourceCodeRoast, 2, []Finding{s3})
	asRecorded(l, &s3)
	if got := lastRoundGrace(l, "code-roast"); !slices.Equal(got, []string{s3.ID}) {
		t.Fatalf("grace %v, want [%s]", got, s3.ID)
	}
	used, err := Parse(l.WithGrace("code-roast").Render()) // a successor's copy
	if err != nil {
		t.Fatal(err)
	}
	if got := lastRoundGrace(used, "code-roast"); len(got) != 0 {
		t.Errorf("a ledger whose grace was used grants again: %v", got)
	}
	if got := lastRoundShouldFix(l.Attempt("final-review", []string{s3.ID})); len(got) != 0 {
		t.Errorf("an entry attempted at final-review is eligible: %v", got)
	}
	if got := lastRoundGrace(l.Merge(SourceCodeRoast, 3, nil), "code-roast"); len(got) != 0 {
		t.Errorf("an older unattempted finding granted another round by itself: %v", got)
	}
}
