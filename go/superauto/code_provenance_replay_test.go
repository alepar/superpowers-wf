package superauto

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// The fixtures minimize the recorded r7 and r10 reports to the findings that
// drive the loop. The parent executes its real transitions. Design, task
// execution and roast submissions supply the recorded facts at their seams.
type codeProvenanceReplayFinding struct {
	ReportFinding
	provenance  FindingProvenance
	attestation string
	landing     TaskLanding
	cleanReview bool
}

func (f codeProvenanceReplayFinding) id() string {
	return roastIn(f.Location, f.Claim, f.Severity).ID
}

type codeProvenanceReplay struct {
	*topRun
	t          *testing.T
	ledger     string
	tip        string
	landed     map[string]TaskLanding
	finds      map[string]codeProvenanceReplayFinding
	filed      map[string]bd.Issue
	blocked    string
	collectGap bool
}

func newCodeProvenanceReplay(t *testing.T, initial string) *codeProvenanceReplay {
	t.Helper()
	r := &codeProvenanceReplay{topRun: newTopRun(t), t: t, ledger: NewLedger().Render(), tip: initial,
		landed: map[string]TaskLanding{}, finds: map[string]codeProvenanceReplayFinding{}, filed: map[string]bd.Issue{}}
	r.params[DepthParam] = DepthStandard
	r.setHead(initial)
	codeLedgerWorld(t, r.topRun, &r.ledger)
	applyLedger := rInvalidFiles.get(r.world)
	rInvalidFiles.set(r.world, func(e wf.ExternalEffect) {
		applyLedger(e)
		if e.Adapter != "bd" || e.Op != "create" {
			return
		}
		raw, _ := json.Marshal(e.Args["issue"])
		var issue bd.Issue
		if err := json.Unmarshal(raw, &issue); err != nil {
			t.Fatal(err)
		}
		for _, line := range strings.Split(issue.Description, "\n") {
			parts := strings.Fields(line)
			if len(parts) != 4 || parts[0] != "entry:" || parts[2] != "seq:" {
				continue
			}
			if f, ok := r.finds[parts[1]]; ok {
				issue.ID = f.landing.ID
				issue.Status = bd.Open
				r.filed[issue.ID] = issue
			}
		}
	})
	wftest.WrapRead(r.world, func(next func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
		return func(d wf.ObservationDesc) (json.RawMessage, bool) {
			if d.Adapter == "bd" && d.Op == "list" && d.Args["label"] == "sp:E1" {
				beads := []bd.Issue{{ID: "S1", Title: "Integration sweep: demo"}, {ID: "G1", Title: "Gate: fix loop exited"}}
				for _, id := range slices.Sorted(maps.Keys(r.filed)) {
					bead := r.filed[id]
					if _, landed := r.landed[bead.ID]; landed {
						bead.Status = bd.Closed
					}
					if bead.ID == r.blocked {
						bead.Status = "deferred"
					}
					beads = append(beads, bead)
				}
				raw, _ := json.Marshal(beads)
				return raw, true
			}
			argv, _ := json.Marshal(d.Args["argv"])
			if d.Adapter == "shell" && strings.Contains(string(argv), `"progress"`) {
				var progress strings.Builder
				for _, id := range slices.Sorted(maps.Keys(r.landed)) {
					fmt.Fprintf(&progress, "Merge: %s — complete [code-merge]\n", id)
				}
				if r.blocked != "" {
					fmt.Fprintf(&progress, "Task 1 (%s): BLOCKED [code-state]\n", r.blocked)
				}
				raw, _ := json.Marshal(shell.Result{Stdout: progress.String()})
				return raw, true
			}
			return next(d)
		}
	})
	return r
}

func (r *codeProvenanceReplay) readLedger() Ledger {
	r.t.Helper()
	l, err := Parse(r.ledger)
	if err != nil {
		r.t.Fatal(err)
	}
	return l
}

func (r *codeProvenanceReplay) setHead(tip string) {
	r.tip = tip
	wftest.Set(r.world, git.Head(topWT), tip)
	wftest.Set(r.world, git.RevParse(topWT, "HEAD"), tip)
	setReportFacts(r.world, tip, "", "")
	wftest.Set(r.world, shell.Observe(shell.Run("bash", r.skills+"/super-auto/scripts/report-status", "/records/run.md", "--tip", tip).In(topWT)),
		shell.Result{Stdout: "status: clean\n"})
}

func (r *codeProvenanceReplay) roast(round int, findings ...codeProvenanceReplayFinding) wftest.Step {
	path := fmt.Sprintf("/records/demo-roast-pr-%d.md", round)
	var reports []ReportFinding
	var provenance []RoundFinding
	blocking := 0
	for _, f := range findings {
		r.finds[f.id()] = f
		reports = append(reports, f.ReportFinding)
		if f.Severity == SeverityBlocking {
			blocking++
		}
		if round > 1 {
			provenance = append(provenance, RoundFinding{ID: f.id(), Severity: f.Severity,
				Provenance: f.provenance, Evidence: f.attestation})
		}
	}
	verdict := "Should-fix"
	if blocking != 0 {
		verdict = SeverityBlocking
	}
	r.setRoast(path, roastResult(verdict, nil, reports...))
	punchFile := fmt.Sprintf("/records/demo-roast-pr-%d-punch-list.txt", round)
	wftest.Set(r.world, shell.Observe(shell.Run("cat", punchFile)), shell.Result{})
	written := false
	return wftest.SubmitAt("fakeRoastRound", repeatRoastResult(func() RoastResult {
		if !written {
			r.ledger = roastLedgerMerge(r.readLedger(), SourceCodeRoast, round, reports, nil).Render()
			written = true
		}
		return RoastResult{Verdict: NotConverged, Blocking: blocking, ReviewedHead: r.tip,
			Report: wf.Ref[RoastReport]{Path: path}, RoundFindings: provenance}
	}))
}

func (r *codeProvenanceReplay) fix(tip string, scope bool, accepted []TaskLanding, findings ...codeProvenanceReplayFinding) []wftest.Step {
	var steps []wftest.Step
	if scope {
		steps = append(steps, wftest.SubmitAt("StepBackAgent", stepBackLocal()), r.scopeStep())
	}
	ids := make([]string, 0, len(findings))
	for _, f := range findings {
		ids = append(ids, f.id())
	}
	steps = append(steps, codePlanned(ids...)...)
	return append(steps, r.land(tip, accepted))
}

func (r *codeProvenanceReplay) land(tip string, accepted []TaskLanding) wftest.Step {
	return wftest.SubmitAt("fakeCodeRun", repeatCodeResult(func() CodeResult {
		landings := slices.Clone(accepted)
		for i, landing := range landings {
			for id, f := range r.finds {
				if f.cleanReview && f.landing.ID == landing.ID {
					seq := lastAttemptSeq(mustEntry(r.t, r.readLedger(), id), "code-roast")
					landing.Review = TaskLandingReview{Entry: id, AttemptSeq: seq, Head: landing.Head, Verdict: verdictClean}
					break
				}
			}
			landings[i] = landing
			r.landed[landing.ID] = landing
		}
		r.setHead(tip)
		if r.collectGap {
			wftest.ExitOnce(r.world, int(CollectGaps), "bash", r.skills+"/super-auto/scripts/report-status", "--collect")
			r.collectGap = false
		}
		out := drainedCodeResult()
		out.Landings = landings
		return out
	}))
}

func provenanceReplayChildInputs[I any](t *testing.T, tr *wftest.Trace, state string) []I {
	t.Helper()
	var out []I
	for _, rec := range records(tr, wf.JournalChildSpawned) {
		if rec.State != state {
			continue
		}
		var spawn wf.ChildSpawnedData
		if err := json.Unmarshal(rec.Data, &spawn); err != nil {
			t.Fatal(err)
		}
		var in I
		if err := tr.DecodeValue(spawn.Input, &in); err != nil {
			t.Fatal(err)
		}
		out = append(out, in)
	}
	return out
}

func TestR7TerraCodeRegressionChainKeepsCumulativeFixEvidence(t *testing.T) {
	t.Parallel()
	// r7 journal 3529, 5347, 6308 and 7356 give the reviewed heads. Task
	// settled records 4734, 5114, 6055, 6158, 7084, 7128, 7206 and 8213
	// give the accepted task commits. Their parent SHAs come from Git.
	const baseline = "b41a2c85c48682b89e650f7ba5046362a5063528"
	const pr2 = "67b5e6531f89f8b42b1d9f40117f0b6fdc999e93"
	const pr3 = "91f9003c5b0aacda7a64861840c067d0762ab3d0"
	const pr4 = "1c1394f1f5efbeb24a913be0f8ffab9a1a5acaab"
	const reentry4 = "f39530e0300271089b78e02922401c9889c7b47d"
	r := newCodeProvenanceReplay(t, baseline)
	const verifierPrompt = "super-auto/review-fixes-prompt.md"
	prompt, err := os.ReadFile(filepath.Join("../../skills", verifierPrompt))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(r.skills, verifierPrompt), prompt, 0o644); err != nil {
		t.Fatal(err)
	}
	noColor := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityShouldFix, Location: "main.go:95",
			Claim: "An empty but present NO_COLOR environment variable leaves playback in color.", Evidence: "The code tests for a nonempty value."},
		landing: TaskLanding{ID: "r1x-2fc.15", Base: baseline, Head: "92f28233ac56ca9fcd97371ed3c5e71b5418f2a9"},
	}
	rejectDumb := TaskLanding{ID: "r1x-2fc.18", Base: "66f9e76592cad200d668c68bdc21ac3667961a34", Head: "45fa3e2253cdf6db4c8643513013ae0077ef851e"}
	dumb := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityShouldFix, Location: "internal/player/tcell.go:32",
			Claim:    "Rejecting TERM=dumb unconditionally prevents playback on ANSI-compatible terminals that previously supported the monochrome fallback. [fix-regression]",
			Evidence: "An ANSI-capable dumb TTY was previously playable in monochrome."},
		provenance: ProvenanceRegression, attestation: rejectDumb.Head + " rejects the same playable TERM=dumb invocation before initialization",
		landing: TaskLanding{ID: "r1x-2fc.21", Base: pr2, Head: "3886d924fbf9eb6daea9e358349ad032e39b3fca"},
	}
	ptyTest := TaskLanding{ID: "r1x-2fc.22", Base: "0c5f075bae5c91f0adb782aead63de1564e1549f", Head: "504034069b9d21ec4770bba40965cf930d371513"}
	tic := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityShouldFix, Location: "internal/player/pty_linux_test.go:194",
			Claim:    "The Linux test suite fails when the external tic executable is unavailable. [fix-regression]",
			Evidence: "The accepted test invokes tic unconditionally."},
		provenance: ProvenanceRegression, attestation: dumb.landing.Head + " added an unconditional external dependency to the Linux suite",
		landing: TaskLanding{ID: "r1x-2fc.23", Base: pr3, Head: "2da0ab7e5640b08d6629ac1254c50d96836bf111"},
	}
	override := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityShouldFix, Location: "internal/player/pty_linux_test.go:197; internal/player/pty_linux_test.go:196",
			Claim:    "The capable-dumb terminal test inherits LANTERNFALL_TERM, so user configuration can fail the test or bypass its intended terminfo entry.",
			Evidence: "The child inherits os.environ and the override precedes the custom entry."},
		provenance: ProvenanceIntroduced, attestation: dumb.landing.Head + " introduced the test which inherits the override",
		landing: TaskLanding{ID: "r1x-2fc.24", Base: pr3, Head: "6207351f09850c99c760eb9fb1a1b8127571a4ea"},
	}
	windowsFallback := TaskLanding{ID: "r1x-2fc.25", Base: "cef5e5e5b1691103fa5dda52a5cc6e1a820d8ab1", Head: "c82d2431390da0e09aba975876ee05785b3f6fd2"}
	scroll := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityBlocking, Location: "internal/player/dumb_screen.go:94",
			Claim:    "On Unix terminals the scrolling backend emits line feeds without carriage returns while output postprocessing is disabled, so frame rows do not start at the left margin and the film is distorted. [fix-regression]",
			Evidence: "The reproduction captured left-margin drift with OPOST disabled."},
		provenance: ProvenanceRegression, attestation: windowsFallback.Base + " introduced LF-only scrolling in raw mode, within task " + windowsFallback.ID,
		landing: TaskLanding{ID: "r1x-2fc.26", Base: pr4, Head: "2032b58d6e131ecc61532cdfd382f17aaedbf641"},
	}
	// This sibling is synthetic. It gives the actual chain a focused receipt
	// to verify while the real scroll fix independently licenses another roast.
	earlier := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityBlocking, Location: "internal/player/input.go:70",
			Claim: "A startup read can hang before cancellation is installed.", Evidence: "The read predates the current fix cycle."},
		provenance: ProvenanceEarlier, attestation: baseline + " contains the same unbounded startup read",
		landing: TaskLanding{ID: "r1x-2fc.synthetic", Base: pr4, Head: strings.Repeat("d", 40)},
	}

	steps := []wftest.Step{designDone(), codeDrained(), r.roast(1, noColor)}
	steps = append(steps, r.fix(pr2, true, []TaskLanding{noColor.landing, rejectDumb}, noColor)...)
	steps = append(steps, r.roast(2, dumb))
	steps = append(steps, r.fix(pr3, true, []TaskLanding{dumb.landing, ptyTest}, dumb)...)
	steps = append(steps, r.roast(3, tic, override))
	steps = append(steps, r.fix(pr4, true, []TaskLanding{tic.landing, override.landing, windowsFallback}, tic, override)...)
	steps = append(steps, r.roast(4, scroll, earlier))
	steps = append(steps, r.fix(reentry4, true, []TaskLanding{scroll.landing, earlier.landing}, scroll, earlier)...)
	steps = append(steps, wftest.SubmitAt("ReviewFixes", repeatVerificationResult(func() FixVerificationResult {
		e := mustEntry(t, r.readLedger(), earlier.id())
		if e.Verification == nil {
			t.Fatal("no recorded receipt key for the earlier Blocking")
		}
		return FixVerificationResult{Receipts: []FixVerificationReceipt{{FixVerificationKey: e.Verification.Key,
			Disposition: FixVerified, Evidence: "The startup read exits on cancellation."}}}
	})))
	tr := r.run(t, Options{Autonomous: true}, steps...)

	roasts := provenanceReplayChildInputs[RoastInput](t, tr, "RoastCode")
	if len(roasts) != 5 {
		t.Fatalf("ordinary roast dispatches = %d, want 5 after the named R4 fix; route %v", len(roasts), tr.Route())
	}
	cumulative := []string{noColor.landing.Head, rejectDumb.Head, dumb.landing.Head, ptyTest.Head,
		tic.landing.Head, override.landing.Head, windowsFallback.Head}
	for i, want := range [][]string{cumulative[:4], cumulative} {
		round := i + 3
		cycle := roasts[round-1].Cycle
		if cycle == nil || cycle.Base != baseline || !slices.Equal(cycle.Fixes, want) {
			t.Errorf("R%d cycle = %+v, want baseline %s and accepted fix heads %v", round, cycle, baseline, want)
		}
	}
	requests := provenanceReplayChildInputs[FixVerificationInput](t, tr, "CodeVerifyBlockingFixes")
	if len(requests) != 1 || len(requests[0].Items) != 1 || !mustEntry(t, r.readLedger(), earlier.id()).is(requests[0].Items[0].ID) {
		t.Fatalf("focused requests = %+v, want one for %s", requests, earlier.id())
	}
	req := requests[0]
	if req.CycleBase != baseline || req.CycleTip != reentry4 {
		t.Errorf("focused review range = %s..%s (%q), want cumulative %s..%s", req.CycleBase, req.CycleTip, req.CycleDiff, baseline, reentry4)
	}
	allLandings := []TaskLanding{noColor.landing, rejectDumb, dumb.landing, ptyTest, tic.landing, override.landing,
		windowsFallback, scroll.landing, earlier.landing}
	var wantRanges []string
	for _, landing := range allLandings {
		wantRanges = append(wantRanges, landing.ID+" "+landing.Base+".."+landing.Head)
	}
	if got := strings.Split(req.CycleDiff, "\n"); !slices.Equal(got, wantRanges) {
		t.Errorf("focused review changes = %q, want every accepted task range %v", req.CycleDiff, wantRanges)
	}
	if req.Items[0].Changes != wantRanges[len(wantRanges)-1] {
		t.Errorf("named claim changes = %q, want only the claim's own range", req.Items[0].Changes)
	}
	if e := mustEntry(t, r.readLedger(), earlier.id()); e.Status != StatusApplied {
		t.Errorf("verified Blocking status = %s, want applied", e.Status)
	}
	reviews := issued(t, tr, "ReviewFixes")
	if len(reviews) != 1 {
		t.Fatalf("focused review instructions = %d, want one", len(reviews))
	}
	mustContain(t, "focused review request", strings.ToLower(reviews[0].Prompt), "regression", "failure-mode", baseline, reentry4,
		strings.ToLower(mustEntry(t, r.readLedger(), earlier.id()).ID))
}

func TestR10TerraEarlierInterruptMechanismStopsTheCodeLoop(t *testing.T) {
	t.Parallel()
	// r10 snapshot journal 2785, 4643, and 5542 and the PR2/PR3 confirmed
	// findings. PR2's original call was unchanged, and the PR3 file move
	// retained the original test's single-frame assertion.
	const baseline = "2cfde4b94d199375c1bb4884ab2705a8d621b5e3"
	const pr2 = "ed8355c6e1c043612a0d25db7df30d5ab06fb6b0"
	const pr3 = "522922924ac5f2a59cb526eda3749618c0ff5634"
	playback := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityBlocking, Location: "internal/playback/playback.go:91",
			Claim: "Sustained rendering at or above one frame interval prevents subsequent frames from being presented.", Evidence: "A busy render loop starves frames."},
		landing: TaskLanding{ID: "evb3220b-qlk.7", Base: baseline, Head: "b5195d176962eadd0b8dbd8ba1ecfdbba2bc9236"},
	}
	unsupported := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityShouldFix, Location: "cmd/lanternfall/cli_test.go:120",
			Claim:    "The interrupt cleanup test fails on Windows because it sends an unsupported process interrupt.",
			Evidence: "The untagged Present method returns Process.Signal(os.Interrupt); Windows does not support it."},
		provenance: ProvenanceEarlier, attestation: baseline + " already sends the same unsupported Windows interrupt",
		landing:     TaskLanding{ID: "evb3220b-qlk.13", Base: pr2, Head: "5f32d510d93a84cd16083f51dad1bdd53c955600"},
		cleanReview: true,
	}
	moved := codeProvenanceReplayFinding{
		ReportFinding: ReportFinding{Severity: SeverityShouldFix, Location: "cmd/lanternfall/interrupt_unix_test.go:32; cmd/lanternfall/interrupt_unix_test.go:33",
			Claim:    "The interrupt cleanup test can fail despite successful cleanup if asynchronous signal cancellation is delayed long enough for playback to present another frame.",
			Evidence: "The move kept the asynchronous SIGINT and the assertion of exactly one frame."},
		provenance: ProvenanceEarlier, attestation: unsupported.landing.Head + " moved the single-frame assertion from cli_test.go without changing the timing mechanism",
		landing: TaskLanding{ID: "evb3220b-qlk.14", Base: pr3, Head: "f0851158dc2c664256106369125e4c97bc1ae59c"},
	}

	t.Run("earlier call gets ordinary review and stops at R2", func(t *testing.T) {
		r := newCodeProvenanceReplay(t, baseline)
		steps := []wftest.Step{designDone(), codeDrained(), r.roast(1, playback)}
		steps = append(steps, r.fix(pr2, true, []TaskLanding{playback.landing}, playback)...)
		steps = append(steps, r.roast(2, unsupported))
		steps = append(steps, r.fix(pr3, false, []TaskLanding{unsupported.landing}, unsupported)...)
		tr := r.run(t, Options{Autonomous: true}, steps...)
		roasts := provenanceReplayChildInputs[RoastInput](t, tr, "RoastCode")
		if len(roasts) != 2 {
			t.Fatalf("ordinary roast count = %d, want 2; route %v", len(roasts), tr.Route())
		}
		if got := mustEntry(t, r.readLedger(), unsupported.id()).Status; got != StatusApplied {
			t.Errorf("unchanged Windows claim status = %s, want applied after ordinary review and landing", got)
		}
		if got := routeVisits(tr, "CodeVerifyBlockingFixes"); got != 0 {
			t.Errorf("ordinary Should-fix sent to focused verification %d times", got)
		}
		checkReplayFullPRRoster(t, roasts[1])
	})

	t.Run("absent accepted first-round fix does not grant R2", func(t *testing.T) {
		r := newCodeProvenanceReplay(t, baseline)
		steps := []wftest.Step{designDone(), codeDrained(), r.roast(1, playback)}
		steps = append(steps, r.fix(baseline, true, nil, playback)...)
		tr := r.run(t, Options{Autonomous: true}, steps...)
		if got := routeVisits(tr, "RoastCode"); got != 1 {
			t.Errorf("ordinary roast count = %d, want 1 without a landed ordinary task", got)
		}
	})

	t.Run("collection gap blocks R2 despite an accepted first-round fix", func(t *testing.T) {
		r := newCodeProvenanceReplay(t, baseline)
		r.collectGap = true
		steps := []wftest.Step{designDone(), codeDrained(), r.roast(1, playback)}
		steps = append(steps, r.fix(pr2, true, []TaskLanding{playback.landing}, playback)...)
		tr := r.run(t, Options{Autonomous: true}, steps...)
		if got := routeVisits(tr, "RoastCode"); got != 1 {
			t.Errorf("ordinary roast count = %d, want 1 after a collection gap", got)
		}
	})

	t.Run("moved mechanism gets one attempt without granting R4", func(t *testing.T) {
		// The historical R3 only ran because the old loop kept scouting.
		// Give it a legitimate route here with a synthetic independent R2
		// regression, then replay the actual moved test as an earlier claim.
		sibling := codeProvenanceReplayFinding{
			ReportFinding: ReportFinding{Severity: SeverityBlocking, Location: "internal/playback/clock.go:50",
				Claim: "The playback starvation fix can skip a required final frame.", Evidence: "The first playback fix changed frame selection."},
			provenance: ProvenanceRegression, attestation: playback.landing.Head + " changed final frame selection",
			landing: TaskLanding{ID: "evb3220b-qlk.synthetic", Base: pr2, Head: strings.Repeat("b", 40)},
		}
		r := newCodeProvenanceReplay(t, baseline)
		steps := []wftest.Step{designDone(), codeDrained(), r.roast(1, playback)}
		steps = append(steps, r.fix(pr2, true, []TaskLanding{playback.landing}, playback)...)
		steps = append(steps, r.roast(2, unsupported, sibling))
		steps = append(steps, r.fix(pr3, true, []TaskLanding{unsupported.landing, sibling.landing}, unsupported, sibling)...)
		steps = append(steps, r.roast(3, moved))
		steps = append(steps, codePlanned(moved.id())...)
		steps = append(steps, wftest.SubmitAt("fakeCodeRun", repeatCodeResult(func() CodeResult {
			r.blocked = moved.landing.ID
			return CodeResult{Outcome: CodeBlockedOutcome}
		})))
		tr := r.run(t, Options{Autonomous: true}, steps...)
		if got := routeVisits(tr, "RoastCode"); got != 3 {
			t.Errorf("ordinary roast count = %d, want 3 after the earlier R3 claim blocks; route %v", got, tr.Route())
		}
		e := mustEntry(t, r.readLedger(), moved.id())
		if got := Attempts(e, "code-roast"); got != 1 {
			t.Errorf("moved claim attempts = %d, want one", got)
		}
		if !isLimitation(e) || !slices.Equal(e.Limited, []string{moved.landing.ID}) {
			t.Errorf("moved claim limitation = %s / %v, want only %s", e.Status, e.Limited, moved.landing.ID)
		}
	})
}

func checkReplayFullPRRoster(t *testing.T, in RoastInput) {
	t.Helper()
	if in.Iteration != 2 || in.Mode != ModePR || in.Cycle == nil || !strings.HasSuffix(in.Prior.Path, "demo-roast-pr-1.md") {
		t.Fatalf("R2 request = %+v, want a numbered full PR roast with provenance and the prior report", in)
	}
	node, err := exec.LookPath("node")
	if err != nil {
		t.Log("node unavailable for checking the assembled PR roster")
		return
	}
	prior := filepath.Join(t.TempDir(), "prior.md")
	if err := os.WriteFile(prior, []byte("Prior PR report: playback starvation"), 0o600); err != nil {
		t.Fatal(err)
	}
	readiness, err := json.Marshal(map[string]any{"cycle": in.Cycle, "coverage": "complete", "provenance": "available", "basis": "accepted task merges"})
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(node, "../../skills/super-roast/scripts/assemble-args.mjs", "--mode", string(in.Mode),
		"--inputs", in.Head, "--iteration", fmt.Sprint(in.Iteration), "--prior-report", prior,
		"--diff-stat", "internal/playback/playback.go | 8 ++", "--review-readiness", string(readiness))
	body, err := cmd.Output()
	if err != nil {
		if failure, ok := err.(*exec.ExitError); ok {
			t.Fatalf("assemble the R2 request: %v: %s", err, failure.Stderr)
		}
		t.Fatalf("assemble the R2 request: %v", err)
	}
	var args struct {
		Config struct{ CoreLanes []string }
	}
	if err := json.Unmarshal(body, &args); err != nil {
		t.Fatal(err)
	}
	want := []string{"correctness", "security", "premortem", "simplicity-design", "hot-path-perf", "concurrency-async", "text-formats", "regression"}
	if !slices.Equal(args.Config.CoreLanes, want) {
		t.Errorf("R2 PR core lanes = %v, want full roster %v", args.Config.CoreLanes, want)
	}
}
