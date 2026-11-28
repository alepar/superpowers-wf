package superauto

import (
	"encoding/base64"
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

var readyReview = FinalReview{Ready: true, Checks: []ReviewCheck{}, Findings: []ReviewFinding{}}

func readyFacts(o FinishOutcome) RootFacts {
	return RootFacts{Epic: "E1", Review: readyReview, SuiteGreen: true, CloseEligible: true, Outcome: o}
}

func notReadyFacts() RootFacts {
	f := readyFacts(FinishMergedOutcome)
	f.Review = FinalReview{ReadyReasons: []string{"Should-fix finding unresolved: stdin from /dev/null"}}
	f.OpenFindings = []string{"F3 Should-fix open"}
	f.CloseEligible = false
	return f
}

func TestRootGateOf(t *testing.T) {
	t.Parallel()
	notReady := notReadyFacts()
	for _, tc := range []struct {
		name       string
		f          RootFacts
		close      bool
		acceptance string
		why        []string
	}{
		{"ready, merge", readyFacts(FinishMergedOutcome), true, RootAccepted, nil},
		{"ready, pr", readyFacts(FinishPROutcome), true, RootAccepted, nil},
		{"ready, keep", readyFacts(FinishKeptOutcome), false, RootPending,
			[]string{"acceptance pending: answer the finish menu (merge or pr accepts), or bd close E1"}},
		{"ready, discard", readyFacts(FinishDiscardedOutcome), false, RootDiscarded,
			[]string{"discarded: the root stays open"}},
		{"not ready, discard", func() RootFacts { f := notReadyFacts(); f.Outcome = FinishDiscardedOutcome; return f }(), false, RootDiscarded,
			[]string{"discarded: the root stays open"}},
		{"not ready, merge", notReady, false, RootAccepted, []string{
			"final review not ready: Should-fix finding unresolved: stdin from /dev/null",
			"open findings: F3 Should-fix open",
			"epic not close-eligible: open children"}},
		{"red suite, merge", func() RootFacts { f := readyFacts(FinishMergedOutcome); f.SuiteGreen = false; return f }(), false, RootAccepted,
			[]string{"suite not green at the tip"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			g := RootGateOf(tc.f)
			if g.Close != tc.close || g.Acceptance != tc.acceptance || !slices.Equal(g.Why, append([]string{}, tc.why...)) {
				t.Errorf("RootGateOf = %+v, want close %v acceptance %s why %q", g, tc.close, tc.acceptance, tc.why)
			}
			if g.Close != (g.Ready && g.Acceptance == RootAccepted) {
				t.Errorf("close %v is not ready %v and accepted (%s)", g.Close, g.Ready, g.Acceptance)
			}
		})
	}
}

// rootLines are the values of every run.md `root:` write the finish applied,
// in order.
func rootLines(w *wftest.World) []string {
	var out []string
	for _, e := range wftest.Applied(w) {
		if e.Adapter != "shell" {
			continue
		}
		argv := runFieldArgv(e)
		for i := 0; i+2 < len(argv); i++ {
			if argv[i] == "run-field" && argv[i+1] == "root" {
				out = append(out, argv[i+2])
			}
		}
	}
	return out
}

func rootCloseApplied(w *wftest.World) bool {
	return slices.ContainsFunc(wftest.Applied(w), func(e wf.ExternalEffect) bool { return e.Adapter == "bd" && e.Op == "close" })
}

func runRootFinish(t *testing.T, review FinalReview, opts any, steps ...wftest.Step) (*wftest.Trace, *wftest.World) {
	t.Helper()
	return runRootFinishAt(t, false, review, opts, steps...)
}

func runRootFinishAt(t *testing.T, outermost bool, review FinalReview, opts any, steps ...wftest.Step) (*wftest.Trace, *wftest.World) {
	t.Helper()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	params["skillVersion"] = "test"
	w := finishWorld(assetsRoot)
	if finishWorldSetup != nil {
		finishWorldSetup(w)
	}
	sim := []wftest.Option{wftest.WithAssets(assetsRoot), wftest.WithParams(params), wftest.WithWorld(w), wftest.WithTB(t)}
	if opts != nil {
		sim = append(sim, wftest.WithOptions(opts))
	}
	return wftest.New(finishHarnessWith(outermost, review), sim...).Run(steps...), w
}

// Ready and a merge answer: the root closes, and run.md says so.
func TestRootClosesWhenReadyAndAccepted(t *testing.T) {
	t.Parallel()
	tr, w := runRootFinish(t, readyReview, nil, wftest.AnswerAt("finish/Menu", "merge"))
	if tr.Terminal() != "finishHMerged" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if !rootCloseApplied(w) {
		t.Errorf("ready + merge did not close the root; applied %v", appliedOps(w))
	}
	if got := rootLines(w); len(got) == 0 || got[len(got)-1] != "closed: ready, acceptance accepted" {
		t.Errorf("run.md root lines %q, want the last to say closed", got)
	}
}

// Ready and keep: the root stays open with acceptance pending.
func TestRootStaysOpenOnKeep(t *testing.T) {
	t.Parallel()
	tr, w := runRootFinish(t, readyReview, nil, wftest.AnswerAt("finish/Menu", "coordinator"))
	if tr.Terminal() != "finishHKept" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if rootCloseApplied(w) {
		t.Errorf("keep closed the root")
	}
	if got := rootLines(w); len(got) == 0 || got[len(got)-1] != "open: acceptance pending: answer the finish menu (merge or pr accepts), or bd close E1" {
		t.Errorf("run.md root lines %q", got)
	}
}

// Not ready and merge: the root stays open and the line names what is open.
func TestRootStaysOpenWhenNotReady(t *testing.T) {
	t.Parallel()
	review := FinalReview{ReadyReasons: []string{"Should-fix finding unresolved: stdin from /dev/null"}}
	tr, w := runRootFinish(t, review, nil, wftest.AnswerAt("finish/Menu", "merge"))
	if tr.Terminal() != "finishHMerged" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if rootCloseApplied(w) {
		t.Errorf("a not-ready merge closed the root")
	}
	got := rootLines(w)
	if len(got) == 0 || !strings.Contains(got[len(got)-1], "final review not ready: Should-fix finding unresolved: stdin from /dev/null") {
		t.Errorf("run.md root lines %q, want the last to name the open review reason", got)
	}
}

// An autonomous run reaches the reserved menu and stops there: policy parks
// the feedback draft but never answers the menu, the root stays open, and
// run.md says acceptance is pending.
func TestAutonomousRunLeavesAcceptancePending(t *testing.T) {
	t.Parallel()
	tr, w := runRootFinishAt(t, true, readyReview, Options{Autonomous: true}, wftest.Resume())
	if tr.Terminal() != "" {
		t.Fatalf("an autonomous finish ended at %q without the human's menu answer; route %v", tr.Terminal(), tr.Route())
	}
	if r := tr.Route(); r[len(r)-1] != "finish/Menu" {
		t.Errorf("route %v, want it to stop at the open finish/Menu", r)
	}
	if rootCloseApplied(w) {
		t.Errorf("an autonomous run closed the root")
	}
	if got := rootLines(w); !slices.Equal(got, []string{"open: acceptance pending: answer the finish menu (merge or pr accepts), or bd close E1"}) {
		t.Errorf("run.md root lines %q, want the pending line only", got)
	}
}

// An autonomous run that is not ready says so before the menu, not only that
// acceptance is pending: a merge answer would not close the root.
func TestAutonomousNotReadyNamesTheOpenEntries(t *testing.T) {
	t.Parallel()
	review := FinalReview{ReadyReasons: []string{"Should-fix finding unresolved:\n  stdin from /dev/null"}}
	_, w := runRootFinishAt(t, true, review, Options{Autonomous: true}, wftest.Resume())
	want := "open: final review not ready: Should-fix finding unresolved: stdin from /dev/null; " +
		"acceptance pending: answer the finish menu (merge or pr accepts), or bd close E1"
	if got := rootLines(w); !slices.Equal(got, []string{want}) {
		t.Errorf("run.md root lines %q, want %q", got, want)
	}
	if rootCloseApplied(w) {
		t.Errorf("an autonomous run closed the root")
	}
}

// A discard reports itself without reading bd.
func TestDiscardRootLineNeedsNoBd(t *testing.T) {
	t.Parallel()
	assetsRoot := skillsRootDir(t)
	params := finishParams(t)
	w := finishWorld(assetsRoot)
	wftest.Unavailable(w, bd.CloseEligible("E1"))
	tr := runFinish(t, w, params, assetsRoot, false, wftest.AnswerAt("finish/Menu", "discard"), wftest.AnswerAt("finish/ConfirmDiscard", "discard"))
	if tr.Terminal() != "finishHDiscarded" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if got := rootLines(w); len(got) == 0 || got[len(got)-1] != "open: discarded: the root stays open" {
		t.Errorf("run.md root lines %q, want the last to say discarded", got)
	}
}

// The Go path never asks report-status for acceptance.
func TestFinishHasNoReportStatusAcceptance(t *testing.T) {
	t.Parallel()
	_, w := runRootFinish(t, readyReview, nil, wftest.AnswerAt("finish/Menu", "merge"))
	for _, e := range wftest.Applied(w) {
		if strings.Contains(argvString(e), "--acceptance") {
			t.Errorf("finish ran %s", argvString(e))
		}
	}
	if acc := finishState(t, "RootAcceptance"); acc.Kind == "command" {
		t.Errorf("RootAcceptance is a command %v, want the Go gate", acc.Argv)
	}
}

// A landed tip other than the reported one keeps a ready, accepted root open,
// named first; a matching tip leaves the gate as it was.
func TestRootGateLandedTip(t *testing.T) {
	t.Parallel()
	ready := RootGateOf(readyFacts(FinishMergedOutcome))
	if g := ready.landedTip("abc", "abc"); !g.Close || g.Line != ready.Line {
		t.Errorf("matching tip changed the gate: %+v", g)
	}
	for landed, want := range map[string]string{
		"def": "open: tip moved: reported abc, landed def",
		"":    "open: landed tip unavailable",
	} {
		if g := ready.landedTip("abc", landed); g.Close || g.Ready || g.Line != want {
			t.Errorf("landed %q: %+v, want open with line %q", landed, g, want)
		}
	}
	notReady := RootGateOf(notReadyFacts())
	if g := notReady.landedTip("abc", "def"); g.Close || !strings.HasPrefix(g.Line, "open: tip moved: reported abc, landed def; final review not ready") {
		t.Errorf("not-ready gate with a moved tip: line %q", g.Line)
	}
}

// finishWorldSetup, when set, adjusts runRootFinishAt's world before the run.
var finishWorldSetup func(*wftest.World)

// finishLedgerIs serves findings.json from memory, starting at text; each
// ledger write replaces it.
func finishLedgerIs(t *testing.T, text string) {
	t.Helper()
	finishWorldSetup = func(w *wftest.World) {
		gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if argv, _ := json.Marshal(d.Args["argv"]); d.Adapter == "shell" && strings.Contains(string(argv), `"findings"`) {
				out, _ := json.Marshal(shell.Result{Stdout: text})
				return out, true
			}
			return nil, false
		})
		wftest.OnApply(w, func(e wf.ExternalEffect) {
			argv, _ := json.Marshal(e.Args["argv"])
			if e.Adapter == "shell" && strings.Contains(string(argv), "/"+FindingsPath) {
				if b, err := base64.StdEncoding.DecodeString(e.Args["stdin"].(string)); err == nil {
					text = string(b)
				}
			}
		})
	}
	t.Cleanup(func() { finishWorldSetup = nil })
}

// Spec I3 site 5 and the root gate: an open Should-fix ledger entry is
// escalated at Finish and goes to FindingDecision; keep-and-file files its
// bead; the root stays open after merge, at RootPendingLine and at
// RootAcceptance, and the root line names the entry.
func TestFinishLedgerEntryKeepsTheRootOpen(t *testing.T) {
	f := roastIn("a.go:1", "stdin from /dev/null still plays", "Should-fix")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{f})
	asRecorded(l, &f)
	finishLedgerIs(t, l.Render())
	tr, w := runRootFinish(t, readyReview, nil,
		wftest.AnswerAt("finish/FindingDecision", string(findingKeepAndFile)), wftest.AnswerAt("finish/Menu", "merge"))
	if tr.Terminal() != "finishHMerged" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if rootCloseApplied(w) {
		t.Error("an open ledger entry let the root close")
	}
	lines := rootLines(w)
	if len(lines) < 2 {
		t.Fatalf("root lines %q, want the pending line and the acceptance line", lines)
	}
	for _, l := range lines {
		if !strings.Contains(l, "open findings: "+f.ID+" [Should-fix] a.go:1") {
			t.Errorf("root line %q does not name the open entry", l)
		}
	}
	var kept bool
	for _, e := range wftest.Applied(w) {
		if is, ok := keptCreatedIssue(e); ok {
			es, _ := beadEntries(is)
			kept = kept || len(es) == 1 && es[0].Ref == mustEntry(t, l, f.ID).Ref()
		}
	}
	if !kept {
		t.Errorf("no keep-and-file bead filed; applied %v", appliedOps(w))
	}
}

// A ledger Finish cannot parse stalls the finish: the root stays open.
func TestFinishUnreadableLedgerStalls(t *testing.T) {
	finishLedgerIs(t, "{not json")
	tr, w := runRootFinish(t, readyReview, nil, wftest.Resume())
	if tr.Terminal() != "finishHStalled" {
		t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
	}
	if rootCloseApplied(w) {
		t.Error("an unreadable ledger let the root close")
	}
}

func TestOpenLedgerFindings(t *testing.T) {
	t.Parallel()
	a, b := roastIn("a.go:1", "a", "Should-fix"), roastIn("b.go:1", "b", "Nit")
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{a, b})
	asRecorded(l, &a, &b)
	if got := openLedgerFindings(l); !slices.Equal(got, []string{a.ID + " [Should-fix] a.go:1"}) {
		t.Errorf("open findings %v", got)
	}
}

func TestAcceptedFinishRechecksRootAfterDeferredNitDrops(t *testing.T) {
	for _, tc := range []struct {
		name, reason string
	}{
		{name: "Nit closed"},
		{name: "Nit still blocked", reason: "dropped Nit E1.1 is still blocked by B1 ({epic})"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			finishWorldSetup = func(w *wftest.World) {
				var finalized bool
				var closeReason string
				gateOnRead(w, func(d wf.ObservationDesc) (json.RawMessage, bool) {
					switch {
					case d.Adapter == "bd" && d.Op == "epic_close_eligible":
						ids := []string{}
						if finalized && tc.reason == "" {
							ids = append(ids, "E1")
						}
						raw, _ := json.Marshal(ids)
						return raw, true
					case d.Adapter == "shell":
						a, _ := json.Marshal(d.Args["argv"])
						var result shell.Result
						switch {
						case strings.Contains(string(a), `"parked-read"`):
							result.Stdout = `[{"id":"E1.1","kind":"nit-dropped","parked":false}]`
						case strings.Contains(string(a), `"dropped-nit-close"`):
							result.Stdout = closeReason
						default:
							return nil, false
						}
						raw, _ := json.Marshal(result)
						return raw, true
					}
					return nil, false
				})
				wftest.Stdout(w, tc.reason, "bash", "-c", finalizeDroppedNitsScript, "finalize-dropped-nits")
				wftest.OnApply(w, func(e wf.ExternalEffect) {
					if e.KeyID() == "dropped-nit-close/E1" {
						finalized = true
						payload, _ := e.Args["stdin"].(string)
						raw, err := base64.StdEncoding.DecodeString(payload)
						if err != nil {
							t.Errorf("decode dropped Nit close reason: %v", err)
						}
						closeReason = string(raw)
					}
				})
			}
			t.Cleanup(func() { finishWorldSetup = nil })
			tr, w := runRootFinish(t, readyReview, nil, wftest.AnswerAt("finish/Menu", "merge"))
			if tr.Terminal() != "finishHMerged" {
				t.Fatalf("terminal %q; route %v", tr.Terminal(), tr.Route())
			}
			assertRouteOrder(t, tr.Route(), "finish/RootAcceptance", "finish/FinalizeDroppedNits", "finish/RootAcceptance", "finish/ClearMarker")
			if rootCloseApplied(w) != (tc.reason == "") {
				t.Errorf("root close = %v for reason %q", rootCloseApplied(w), tc.reason)
			}
			if lines := rootLines(w); tc.reason != "" && (len(lines) == 0 || !strings.Contains(lines[len(lines)-1], tc.reason)) {
				t.Errorf("run.md root lines %q, want %q", lines, tc.reason)
			}
		})
	}
}
