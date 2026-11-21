package superauto

import (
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

// Vision's rule (2026-11-20, after r3-terra): after the first code-roast
// round that confirms no Blocking, Should-fix findings get one more fix
// round, then the loop proceeds (whatever Should-fix is still open goes the
// limitation path). A new Blocking, from a later roast or a final review,
// always gets its fix round while the schedule allows.
func TestShouldFixRoundUsed(t *testing.T) {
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

// The rule in the real code loop (r3-terra's shape). Each round's report
// confirms one new finding; the roast exit's merge (roastLedgerMerge) records
// it at the round's report read; every fix lands (closed, merged). R1 raises a
// Blocking, R2 only a Should-fix (its round: fix round 2), R3 another
// Should-fix: the loop proceeds after R3 instead of running the schedule out.
// A Blocking R3 raises instead gets its fix round; the loop proceeds after R4.
func TestCodeLoopProceedsAfterTheShouldFixRound(t *testing.T) {
	for _, tc := range []struct {
		name   string
		sevs   []string
		rounds int
	}{
		{"Should-fix after the first Blocking-free round", []string{"Blocking", "Should-fix", "Should-fix"}, 3},
		{"a later Blocking gets its round", []string{"Blocking", "Should-fix", "Blocking", "Should-fix"}, 4},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var rfs []ReportFinding
			var ids []string
			for k, sev := range tc.sevs {
				rf := roastFinding(sev, fmt.Sprintf("f%d.go:%d", k+1, k+1))
				rfs = append(rfs, rf)
				ids = append(ids, roastIn(rf.Location, rf.Claim, sev).ID)
			}
			ledger := NewLedger().Render()
			r := newTopRun(t)
			codeLedgerWorld(t, r, &ledger)
			for k := range tc.sevs {
				r.setRoast(fmt.Sprintf("/records/demo-roast-pr-%d.md", k+1), roastResult("Blocking", nil, rfs[k]))
				wftest.Set(r.world, shell.Observe(shell.Run("cat", rec(strings.NewReplacer("{mode}", "pr", "{round}", fmt.Sprint(k+1)).Replace(PunchListPath)))), shell.Result{})
			}
			merged := map[string]bool{}
			beadsOf := func(l Ledger) ([]bd.Issue, string) {
				out := []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}
				var progress strings.Builder
				for _, e := range l.Entries {
					for _, ev := range e.History {
						if ev.Event == EventAttempt {
							id := fmt.Sprintf("B%d", ev.Seq)
							out = append(out, bd.Issue{ID: id, Title: "fix-code-" + id, Status: bd.Closed, Parent: "E1", Description: fmt.Sprintf("fix\nentry: %s seq: %d", e.ID, ev.Seq)})
							fmt.Fprintf(&progress, "Merge: %s — complete [code-merge]\n", id)
						}
					}
				}
				return out, progress.String()
			}
			wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
				return func(d wf.ObservationDesc) (json.RawMessage, bool) {
					argv, _ := json.Marshal(d.Args["argv"])
					if m := reRoundReport.FindStringSubmatch(string(argv)); d.Adapter == "shell" && m != nil && !merged[m[1]] {
						merged[m[1]] = true
						if l, err := Parse(ledger); err == nil {
							n, _ := strconv.Atoi(m[1])
							ledger = roastLedgerMerge(l, SourceCodeRoast, n, []ReportFinding{rfs[n-1]}, nil).Render()
						}
					}
					l, err := Parse(ledger)
					if err != nil {
						return next(d)
					}
					beads, progress := beadsOf(l)
					switch {
					case d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:E1":
						raw, _ := json.Marshal(beads)
						return raw, true
					case d.Adapter == "shell" && strings.Contains(string(argv), `"progress"`):
						raw, _ := json.Marshal(shell.Result{Stdout: progress})
						return raw, true
					}
					return next(d)
				}
			})
			steps := []wftest.Step{designDone(), codeDrained()}
			for k := 1; k <= tc.rounds; k++ {
				steps = append(steps, roastRound(NotConverged, 1, fmt.Sprintf("/records/demo-roast-pr-%d.md", k)), wftest.SubmitAt("StepBackAgent", stepBackLocal()))
				if k < tc.rounds {
					steps = append(append(append(steps, r.scopeStep()), codePlanned(ids[k-1])...), codeDrained())
				}
			}
			tr := r.run(t, Options{Autonomous: true}, append(steps, reportSteps()...)...)
			if tr.Terminal() != "Done" {
				t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
			}
			if n := routeVisits(tr, "RoastCode"); n != tc.rounds {
				t.Errorf("%d code roast rounds, want %d", n, tc.rounds)
			}
			l, err := Parse(ledger)
			if err != nil {
				t.Fatal(err)
			}
			last := mustEntry(t, l, ids[tc.rounds-1])
			if last.Status != StatusEscalated || !last.Parked || last.Reason != SpentCause(tc.rounds) {
				t.Errorf("the last round's untried Should-fix %+v, want parked %q", last, SpentCause(tc.rounds))
			}
		})
	}
}

// (a) review round 2: rounds, not marks (a narrowing row's Merge adds a
// second mark to round 1: marks [1, 1, 2]); and every live code Blocking
// holds the loop, an escalated one still landing included, while one parked
// on its own does not.
func TestShouldFixRoundUsedCountsRoundsAndLiveBlockings(t *testing.T) {
	b1, s2 := roastIn("a.go:1", "a Blocking at a.go:1", "Blocking"), roastIn("b.go:2", "a Should-fix at b.go:2", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{b1})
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
