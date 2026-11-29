package superauto

import (
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

// Phase-7 finish and cleanup (lane A §3 rows S7 and S8; invariants 3, 4, 16, 17;
// dossier D5 §B finisher table). The run drafts no upstream feedback: the
// user ruled it out (2026-11-19); the upstream-feedback skill stays for an
// explicit request.
//
// The path, in the order the states are declared:
//
//	FinishReady     I2: report.md exists, phase is report, status is not stalled
//	VerifyTests     the suite; a failing suite records "--stalled finish"
//	VerifyRecorded  the suite receipt written; its exit read back and routed
//	RootPendingLine run.md's root line before the menu: acceptance pending, plus any readiness failure
//	Menu            reserved: merge, pr, keep or discard; the base merge is human-owned
//	Merge, OpenPR, Keep, ConfirmDiscard, Discard   the chosen disposition
//	CleanupStop, CleanupRemove, DiscardRemove, RecordCleanup   fail-closed cleanup
//	Disposition     every chosen outcome goes to the root gate
//	RootAcceptance  RootGateOf: ready and the menu's acceptance close the root
//	ClearMarker     run-marker clear, always exit 0
//	Conclude        the chosen outcome selects the terminal
//
// Placeholders such as {worktree}, {branch}, {base} and {epic} in argv and
// effect arguments are run-state values the executor binds from FinishInput
// and run.md; the definition never reads them.

// The finish states' marker types; each name is its state name.
type (
	FinishReady     struct{} // compute: gate I2
	VerifyTests     struct{} // command: the project's test suite
	VerifyRecorded  struct{} // compute: the suite receipt written, its exit read back
	StallStatus     struct{} // command: report-status --stalled finish
	Menu            struct{} // gate (reserved): coordinator, pr, merge or discard
	Merge           struct{} // compute: merge chosen
	OpenPR          struct{} // compute: pr chosen
	Keep            struct{} // compute: the branch kept (menu option 1, no coordinator recorded)
	ConfirmDiscard  struct{} // gate (reserved): typed discard confirmation
	Discard         struct{} // compute: discard confirmed
	CleanupStop     struct{} // command: stop-run-processes
	CleanupRemove   struct{} // command: remove-task-worktree (merged branch)
	DiscardRemove   struct{} // command: remove-task-worktree --discard
	RecordCleanup   struct{} // compute: the CleanupFacts artifact
	Disposition     struct{} // compute: route by chosen outcome to acceptance or marker
	RootPendingLine struct{} // compute: the root line before the menu (RootGateOf, no answer yet)
	RootAcceptance  struct{} // compute: the root gate (RootGateOf)
	ClearMarker     struct{} // command: run-marker clear
	Conclude        struct{} // compute: route the chosen outcome to its terminal
)

// FinalizeDroppedNits attempts to close deferred Nit drops after acceptance.
type FinalizeDroppedNits struct{}

// VerifyOutcome is the suite's exit as its receipt recorded it. Exit is -1 when
// the receipt did not apply or could not be read back, which stalls like a red
// suite.
type VerifyOutcome struct {
	Exit int `json:"exit"`
}

// ReadyFacts are the three file predicates of gate I2 (lane A §3.1 item 3).
type ReadyFacts struct {
	ReportExists bool   `json:"reportExists"`
	Phase        Phase  `json:"phase"`
	Status       string `json:"status"`
	Ready        bool   `json:"ready"`
	// ReviewReady and ReviewAcceptance are the computed review's ready and
	// acceptance state. They do not gate: the menu offers human acceptance
	// whatever they say.
	ReviewReady      bool   `json:"reviewReady"`
	ReviewAcceptance string `json:"reviewAcceptance"`
}

// MenuAnswer is the finish menu's answer set.
type MenuAnswer string

// The finish menu answers, in the user's order (finish-menu plan, 2026-11-18):
// send to the project coordinator (the default), push and open a PR, merge
// locally; discard stays last, never the default, behind its typed word.
const (
	MenuCoordinator MenuAnswer = "coordinator"
	MenuPR          MenuAnswer = "pr"
	MenuMerge       MenuAnswer = "merge"
	MenuDiscard     MenuAnswer = "discard"
)

// MenuAnswers lists every MenuAnswer.
var MenuAnswers = []MenuAnswer{MenuCoordinator, MenuPR, MenuMerge, MenuDiscard}

// ConfirmAnswer is the discard confirmation's answer set. Only the typed word
// is accepting; every other input is ConfirmOther.
type ConfirmAnswer string

// The discard confirmation answers.
const (
	ConfirmTyped ConfirmAnswer = "discard"
	ConfirmOther ConfirmAnswer = "other"
)

// Finish is the phase-7 finish sub-definition (lane A S7, S8).
//
// Owns: gate I2, the test verification, the reserved finish menu with its typed discard confirmation, the
// fail-closed cleanup, the root-acceptance close and the marker clear.
// Does not: decide the base merge on the human's behalf (Menu is Reserved and
// carries no policy rule) or remove anything after an unknown fact.
// Extend by: a new disposition is a MenuAnswer value, a state and a Case.
func Finish() wf.Child[FinishInput, FinishResult] {
	d := wf.New("finish")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	opts := wf.Options[Options](d)

	// gate I2's status line is report-status's own computed line, never a file read.
	readyStatus := shell.Observe(shell.Run("bash", "{assets}/super-auto/scripts/report-status", inRecords(RunMDPath), "--tip", "{tip}", "--predecessor", "{predecessor}").In("{workdir}"))
	readyEnum := wf.NewEnum(d, "finish-ready", true, false)
	menuEnum := wf.NewEnum(d, "menu-answer", MenuAnswers...)
	confirmEnum := wf.NewEnum(d, "confirm-discard", ConfirmTyped, ConfirmOther)
	outcomeEnum := finishOutcomes(d)

	// ------------------------------------------------ states, in flow order
	ready := wf.NewCompute[FinishReady](d, func(c wf.Ctx) (ReadyFacts, error) {
		exists, err := wf.Observed(c, fsx.Exists(inRecords(ReportPath)))
		if err != nil {
			return ReadyFacts{}, err
		}
		st, err := wf.Observed(c, readyStatus)
		if err != nil {
			return ReadyFacts{}, err
		}
		// The phase is known to the caller: each phase boundary is a state of the
		// definition, so the report phase arrives as input, not as a file read.
		phase := wf.InputOf[FinishInput](c).Phase
		status := strings.TrimSpace(strings.TrimPrefix(firstLine(st.Stdout), "status:"))
		review := wf.InputOf[FinishInput](c).Review
		return ReadyFacts{ReportExists: exists, Phase: phase, Status: status,
			ReviewReady: review.Ready, ReviewAcceptance: review.Acceptance.State,
			Ready: exists && phase == PhaseReport && st.Exit == 0 && !strings.HasPrefix(status, "stalled")}, nil
	})
	verify := SuiteStep[VerifyTests](d, SuiteFlags{OnRed: SuiteStall, SkipIfGreen: true})
	stall := Invoke[StallStatus](d, ReportStatusStalled, inRecords(RunMDPath), "--stalled", "finish", "--predecessor", "{predecessor}")
	menu := wf.NewGate[Menu, MenuAnswer](d,
		"Send to the project coordinator for merging (the default), push and open a PR, merge back to the base branch locally, or discard? "+
			"run.md's handoff line says why the hand-off did not go automatically.", menuEnum, wf.Reserved)
	// Handoff and both landing choices are for the commit the report
	// describes. Read the named ref, even if HEAD is detached or elsewhere.
	landTip := git.RevParse("{worktree}", "refs/heads/{branch}")
	checkTip := func(c wf.Ctx) (string, string) {
		in := wf.InputOf[FinishInput](c)
		tip, err := wf.Observed(c, landTip)
		tip = strings.TrimSpace(tip)
		if err == nil && tip != "" && tip == in.Tip {
			return tip, ""
		}
		if err != nil || tip == "" {
			tip = "(unavailable)"
		}
		ref := "refs/heads/" + in.Branch
		return "", fmt.Sprintf("reported head %s differs from %s at %s in %s. If the branch lost the reported commit, preserve it with git branch <rescue-name> %s and reconcile it onto %s. Verify git rev-parse %s and refresh the report for the branch tip before resuming",
			in.Tip, ref, tip, in.WorktreePath, in.Tip, in.Branch, ref)
	}
	landing := func(o FinishOutcome) func(c wf.Ctx) (landOut, error) {
		return func(c wf.Ctx) (landOut, error) {
			tip, why := checkTip(c)
			return landOut{Outcome: o, Tip: tip, Why: why}, nil
		}
	}
	merge := wf.NewCompute[Merge](d, landing(FinishMergedOutcome)).Observes(landTip)
	openPR := wf.NewCompute[OpenPR](d, landing(FinishPROutcome)).Observes(landTip)
	keep := wf.NewCompute[Keep](d, func(wf.Ctx) (FinishOutcome, error) { return FinishKeptOutcome, nil })
	confirm := wf.NewGate[ConfirmDiscard, ConfirmAnswer](d,
		"Type the word discard to abandon this branch and its worktree.", confirmEnum, wf.Reserved)
	discard := wf.NewCompute[Discard](d, func(wf.Ctx) (FinishOutcome, error) { return FinishDiscardedOutcome, nil })

	// The hand-off (finish-menu plan): with a recorded coordinator the run
	// sends one message (branch, base, head, report path, status line) through
	// the recorded handoff command and ends without a menu, merge or push; a
	// failed delivery shows the menu. Menu option 1 checks again: a recorded
	// coordinator gets the hand-off, none keeps the branch with run.md saying
	// how to record one.
	type (
		HandOffCheck     struct{} // compute: is a coordinator recorded, and the hand-off message
		HandOff          struct{} // command: deliver the hand-off through the handoff command
		HandedOff        struct{} // compute: handed-off chosen
		CoordinatorCheck struct{} // compute: menu option 1, a recorded coordinator or none
	)
	coordinatorP, handoffP := d.Param(CoordinatorParam), d.Param(HandoffParam)
	// HandOffCheck's closure reads coordinatorSource for run.md's coordinator
	// line; the literal name lets the evals' param-reach check see that read.
	sourceP := d.Param("coordinatorSource")
	// The finish gate's reason (vision A3, spw-x5r): gate I2 not ready, its
	// facts unreadable, or the suite's evidence unrecorded. Each such way
	// goes to the hand-off instead of stalling, and the reason rides every
	// later step: the plan sends it whatever report-status reads afterwards,
	// report.md is rewritten to it on the menu path too, and every success
	// terminal ends partial.
	i2Unreadable := d.Counter("i2Unreadable")
	suiteUnrecorded := d.Counter("suiteUnrecorded")
	menuHandoffAttempts := d.Counter("menuHandoffAttempts")
	gateNotReady := func(c wf.Ctx) string {
		return finishGateReason(wf.ComputedOf(c, ready), c.Count(i2Unreadable), c.Count(suiteUnrecorded))
	}
	planHandoff := func(c wf.Ctx) (handoffPlan, error) {
		st, err := wf.Observed(c, readyStatus)
		reason := gateNotReady(c)
		if err != nil && reason == "" {
			return handoffPlan{}, err
		}
		if reason != "" {
			st = shell.Result{Stdout: notReadyStatus(reason, st) + "\n"}
		}
		in := wf.InputOf[FinishInput](c)
		p := handoffPlanOf(in, c.Param(coordinatorP), c.Param(handoffP), st)
		if p.Send {
			if _, why := checkTip(c); why != "" {
				p.Send, p.BranchUnsafe = false, true
				p.Why = "not sent: " + why
			}
		}
		if reason != "" && !p.Send {
			// Not sent (no coordinator): the menu shows the run, and report.md
			// is rewritten to the not-ready status all the same.
			p.Status = notReadyStatus(reason, st)
			p.ReportLines = strings.Join(statusLines(p.Status), "\n")
			p.Why += "; not ready at the finish gate: " + reason
		}
		if p.Source = strings.TrimSpace(c.Param(sourceP)); p.Source == "" {
			p.Source = legacyCoordinatorSource
		}
		return p, nil
	}
	handoffCheck := wf.NewCompute[HandOffCheck](d, planHandoff).Observes(readyStatus, landTip)
	coordinatorCheck := wf.NewCompute[CoordinatorCheck](d, planHandoff).Observes(readyStatus, landTip)
	handOff := shell.Command[HandOff](d, shell.Run("bash", HandoffScript, "{handoff}", "{coordinator}", "{branch}", "{tip}").WithStdin("{handoffMessage}").In("{workdir}"))
	handedOff := wf.NewCompute[HandedOff](d, func(wf.Ctx) (FinishOutcome, error) { return FinishHandedOffOutcome, nil })
	stop := InvokeBase[CleanupStop](d, StopRunProcesses, wf.PathTemplate("{worktree}"))
	remove := InvokeBase[CleanupRemove](d, RemoveTaskWorktree, wf.PathTemplate("{worktree}"), "{branch}", "{base}")
	discardRemove := InvokeBase[DiscardRemove](d, RemoveTaskWorktree, "--discard", wf.PathTemplate("{worktree}"), "{branch}")

	stopCheck := shell.Observe(shell.Run("bash", "{assets}/super-code/scripts/stop-run-processes", "--check", wf.PathTemplate("{worktree}")).In("."))
	facts := wf.NewCompute[RecordCleanup](d, func(c wf.Ctx) (CleanupFacts, error) {
		// A removed worktree has no status to read and nothing left to retain;
		// the steps after it then run in the base checkout.
		present, err := wf.Observed(c, fsx.Exists("{worktree}"))
		if err != nil {
			return CleanupFacts{}, err
		}
		out := CleanupFacts{WorktreeClean: true, Workdir: "."}
		if present {
			st, err := wf.Observed(c, git.Status("{worktree}"))
			if err != nil {
				return CleanupFacts{}, err
			}
			out = CleanupFacts{WorktreeClean: st.Clean, Retained: st.Paths, Workdir: wf.InputOf[FinishInput](c).WorktreePath}
		}
		left, err := wf.Observed(c, stopCheck)
		if err != nil {
			return CleanupFacts{}, err
		}
		out.ProcessesStopped = left.Exit == 0
		return out, nil
	})
	cleanupFacts := wf.NewArtifact[CleanupFacts](facts, "cleanup-facts", inRecords(CleanupFactsPath))
	wf.Export(d, cleanupFacts)

	// chosen is the outcome of whichever disposition state ran; the others
	// have no computed value in the journal and read as "".
	chosen := func(c wf.Ctx) FinishOutcome {
		for _, o := range []FinishOutcome{
			wf.ComputedOf(c, merge).Outcome, wf.ComputedOf(c, openPR).Outcome, wf.ComputedOf(c, keep), wf.ComputedOf(c, discard), wf.ComputedOf(c, handedOff),
		} {
			if o != "" {
				return o
			}
		}
		return FinishStalledOutcome
	}
	disp := wf.NewCompute[Disposition](d, func(c wf.Ctx) (FinishOutcome, error) { return chosen(c), nil })
	var suiteDone *wf.Compute[VerifyRecorded, VerifyOutcome] // declared with the suite below
	// Before the menu, close-eligible is not read (it is checked at the close),
	// so a bd outage cannot hold the run short of the human's menu.
	rootLedger := ledgerObservation()
	finalizeNits := wf.NewCommand[FinalizeDroppedNits](d, "bash", "-c", finalizeDroppedNitsScript,
		"finalize-dropped-nits", "{epic}", inRecords(ParkedPath))
	nitFinalizations := d.Counter("nitFinalizations")
	nitFinalizationFailures := d.Counter("nitFinalizationFailures")
	nitCloseReason := inRecords("dropped-nit-close.txt")
	nitCloseRead := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "dropped-nit-close", nitCloseReason))
	pending := wf.NewCompute[RootPendingLine](d, func(c wf.Ctx) (rootPendingOut, error) {
		in := wf.InputOf[FinishInput](c)
		g := RootGateOf(RootFacts{Epic: in.EpicID, Review: in.Review, SuiteGreen: true,
			OpenFindings: observedOpenFindings(c, rootLedger, in.Options.RequireObligation), CloseEligible: true})
		return rootPendingOut{Line: g.Line}, nil
	}).Observes(rootLedger)
	root := wf.NewCompute[RootAcceptance](d, func(c wf.Ctx) (RootGate, error) {
		in := wf.InputOf[FinishInput](c)
		if chosen(c) == FinishDiscardedOutcome { // nothing to read: a discard never closes
			return RootGateOf(RootFacts{Epic: in.EpicID, Outcome: FinishDiscardedOutcome}), nil
		}
		ids, err := wf.Observed(c, bd.CloseEligible("{epic}"))
		if err != nil {
			return RootGate{}, err
		}
		// The menu is reached only past a green (or skipped-green) suite.
		suite := wf.ComputedOf(c, suiteDone).Exit
		g := RootGateOf(RootFacts{Epic: in.EpicID, Review: in.Review,
			SuiteGreen: suite == 0 || suite == suiteExitSkipped, OpenFindings: observedOpenFindings(c, rootLedger, in.Options.RequireObligation),
			CloseEligible: slices.Contains(ids, in.EpicID), Outcome: chosen(c)})
		if in.RequireLandedTip {
			switch chosen(c) {
			case FinishMergedOutcome:
				g = g.landedTip(in.Tip, wf.ComputedOf(c, merge).Tip)
			case FinishPROutcome:
				g = g.landedTip(in.Tip, wf.ComputedOf(c, openPR).Tip)
			}
		}
		if !g.Close && c.Count(nitFinalizations) > 0 {
			result, err := wf.Observed(c, nitCloseRead)
			why := strings.TrimSpace(result.Stdout)
			if err != nil || result.Exit != 0 || c.Count(nitFinalizationFailures) > 0 {
				why = "could not check or finalize dropped Nits"
			}
			if why != "" {
				g.Why = append(g.Why, why)
				g.Line = "open: " + oneLineJoin(g.Why)
			}
		}
		return g, nil
	}).Observes(bd.CloseEligible("{epic}"), rootLedger, parkedObs, nitCloseRead)
	// rootDecision is the gate's run.md root line once it ran; an unreadable
	// close-eligible leaves no gate value and the root open.
	rootDecision := func(c wf.Ctx) string {
		if g := wf.ComputedOf(c, root); g.Line != "" {
			return g.Line
		}
		if chosen(c) != FinishStalledOutcome {
			return rootUnreadableLine
		}
		return ""
	}
	clear := Invoke[ClearMarker](d, RunMarkerClear, "--worktree", wf.PathTemplate("{workspace}"))
	conclude := wf.NewCompute[Conclude](d, func(c wf.Ctx) (FinishOutcome, error) { return chosen(c), nil })

	tMerged := wf.NewTerminal[FinishMerged](d, wf.Success)
	tPR := wf.NewTerminal[FinishPR](d, wf.Success)
	tKept := wf.NewTerminal[FinishKept](d, wf.Success)
	tHandedOff := wf.NewTerminal[FinishHandedOff](d, wf.Success)
	tDiscarded := wf.NewTerminal[FinishDiscarded](d, wf.Success)
	tStalled := wf.NewTerminal[FinishStalled](d, wf.Stalled)
	result := func(o FinishOutcome) func(wf.Ctx) FinishResult {
		return func(c wf.Ctx) FinishResult {
			// Where the caller's later steps run: the base checkout once cleanup
			// removed the worktree, the worktree while it is kept (no cleanup ran).
			workdir := wf.ComputedOf(c, facts).Workdir
			if workdir == "" {
				workdir = wf.InputOf[FinishInput](c).WorktreePath
			}
			return FinishResult{Outcome: o, Cleanup: wf.RefOf(c, cleanupFacts), Workdir: workdir, RootAcceptance: rootDecision(c)}
		}
	}
	wf.Yield(tMerged, result(FinishMergedOutcome))
	wf.Yield(tPR, result(FinishPROutcome))
	wf.Yield(tKept, result(FinishKeptOutcome))
	wf.Yield(tHandedOff, result(FinishHandedOffOutcome))
	// A hand-off that sent a not-ready status ends partial (sw-q8l8): the
	// caller reads it with ChildOutcome, so FinishResult (in the adoption
	// shape) is unchanged. The plan that sent: menu option 1's check runs
	// after the first.
	tHandedOff.PartialWhen(func(c wf.Ctx) bool {
		if gateNotReady(c) != "" {
			return true
		}
		for _, p := range []handoffPlan{wf.ComputedOf(c, coordinatorCheck), wf.ComputedOf(c, handoffCheck)} {
			if p.Send {
				return RunOutcomeOf(sentStatus(p)) == wf.Partial
			}
		}
		return false
	})
	// The menu's other endings after a not-ready finish gate are partial too.
	notReadyAtGate := func(c wf.Ctx) bool { return gateNotReady(c) != "" }
	tKept.PartialWhen(notReadyAtGate)
	tMerged.PartialWhen(notReadyAtGate)
	tPR.PartialWhen(notReadyAtGate)
	wf.Yield(tDiscarded, result(FinishDiscardedOutcome))
	// A stalled finish never reports the root closed: whatever the gate
	// journaled, the root is reported open with the stage that stalled.
	wf.Yield(tStalled, func(c wf.Ctx) FinishResult {
		out := result(FinishStalledOutcome)(c)
		out.RootAcceptance = "open: finish stalled (" + stalledStage(chosen(c), wf.ComputedOf(c, root)) + ")"
		return out
	})

	// FinishReady and RecordCleanup read the run directory, git and a check
	// script: an unreadable world stops the run as stalled.
	ready.Observes(fsx.Exists(inRecords(ReportPath)), readyStatus)
	// Unreadable gate facts hand off not ready (vision A3), never stall.
	ready.Retry(wf.Attempts(1, ready.To(handoffCheck, "FinishReady failed x1: hand off not ready").Optional().With(i2Unreadable.Inc(), setPhase(string(PhaseFinish)))).
		OnClass(wf.Unavailable, ready.To(handoffCheck, "run files unreadable: hand off not ready").Optional().With(i2Unreadable.Inc(), setPhase(string(PhaseFinish)))))
	facts.Observes(fsx.Exists("{worktree}"), git.Status("{worktree}"), stopCheck)
	facts.Retry(wf.Attempts(1, facts.To(tStalled, "RecordCleanup failed x1")).
		OnClass(wf.Unavailable, facts.To(tStalled, "cleanup facts unreadable: stalled")))

	// ------------------------------------------------ gate I2 and the suite
	ready.RouteCases(wf.Cases(func(r ReadyFacts) bool { return r.Ready }, readyEnum,
		wf.On(true, ready.To(verify, "ready").Optional().With(setPhase(string(PhaseFinish)))),
		// A run never ends without a hand-off (vision A3, spw-x5r): a run that
		// is not ready at gate I2 (a stalled status, a missing whole-epic
		// review) goes straight to the hand-off, sent not ready with the
		// reason; with no coordinator recorded the menu shows it.
		wf.On(false, ready.To(handoffCheck, "not ready: hand off partial with the reason, never stall").Optional().With(setPhase(string(PhaseFinish)))),
	))

	// The site's Route hands the suite's own RunResult to the receipt effect.
	// The state after it checks that effect, reads the exit back from the
	// receipt it wrote, and routes on it as before: green and skipped go on,
	// anything else (or a receipt that did not apply) stalls. Go-on is never
	// the exit alone: SuiteEvidence.Green must hold too, so an invalid
	// measurement that exited 0 stalls.
	suiteReceipt, suiteIdentity := ObserveSuiteReceipt(), ObserveSuiteIdentity()
	suiteDone = wf.NewCompute[VerifyRecorded](d, func(c wf.Ctx) (VerifyOutcome, error) {
		if o := wf.EdgeOutcome(c); o.Failed() {
			return VerifyOutcome{Exit: -1}, nil
		}
		receipt, err := wf.Observed(c, suiteReceipt)
		if err != nil {
			return VerifyOutcome{}, err
		}
		identity, err := wf.Observed(c, suiteIdentity)
		if err != nil {
			return VerifyOutcome{}, err
		}
		run, perr := ParseSuiteReceiptFile(receipt.Stdout)
		if receipt.Exit != 0 || perr != nil {
			return VerifyOutcome{Exit: -1}, nil
		}
		if (run.Exit == 0 || run.Exit == suiteExitSkipped) && !NewSuiteEvidence(receipt, identity).Green() {
			return VerifyOutcome{Exit: -1}, nil
		}
		return VerifyOutcome{Exit: run.Exit}, nil
	})
	suiteDone.Observes(suiteReceipt, suiteIdentity)
	// Suite evidence the run cannot record or read hands off not ready
	// (vision A3), never stalls: the reason rides the counter.
	suiteDone.Retry(wf.Attempts(1, suiteDone.To(handoffCheck, "suite-receipt-unreadable: hand off not ready").With(suiteUnrecorded.Inc())).
		OnClass(wf.Blocked, suiteDone.To(handoffCheck, "finishSuite line not written: hand off not ready").With(suiteUnrecorded.Inc())))
	suiteRecorded := verify.To(suiteDone, "suite-recorded").Optional()
	verify.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[VerifyTests] {
		return suiteRecorded.With(persistSuiteReceipt(r))
	}, suiteRecorded.With(persistSuiteReceipt(wf.RunResult{})))
	// Unlike RootPendingLine, the exit reads the epic's beads (each entry's
	// bead), so a bd outage here stalls the finish before the menu: the root
	// cannot be judged without the ledger's beads.
	// Site 5 of the findings contract (spec I3): Finish's ledger exit, before
	// RootPendingLine, escalate-only (no fixer, budget 0, owner all). Every
	// open entry is escalated cap reached and, with the undecided ones, goes to
	// FindingDecision; keep-and-file files their beads. A ledger it cannot read
	// stalls the finish, so the root stays open.
	finishProgress := progressLedgerRead(ProgressLedgerPath)
	exit := ledgerExit(d, LedgerExitInputs{
		Owner: OwnerAll, Site: func(wf.Ctx) string { return "finish" },
		RequireObligation: func(c wf.Ctx) bool { return wf.InputOf[FinishInput](c).Options.RequireObligation },
		Onward:            pending, Restart: stall.Cmd,
		EpicBeads: bd.ListByLabel("sp:{epic}"), Head: git.RevParse("{worktree}", "HEAD"),
		Epic:       func(c wf.Ctx) string { return wf.InputOf[FinishInput](c).EpicID },
		Autonomous: wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true),
		Parked:     func(c wf.Ctx) bool { return wf.InputOf[FinishInput](c).Options.Autonomous },
		// Code entries land by the loop's own evidence (codeLanding).
		Progress: &finishProgress,
		Landed:   codeLanding(finishProgress),
	})
	// A suite that cannot run twice, or runs red, is not verified, and the
	// finish menu says so (finishSuite in run.md): the run's work is done, so
	// the person decides at the menu (fix-loop-depth §8). Blocked (its receipt
	// not persisted, or not applied and not re-issued) is state the run cannot
	// trust: it stalls.
	verify.Retry(wf.Attempts(2, verify.To(exit.Check, "suite failed to run twice: not verified, on to the menu").With(finishSuiteLine("not verified: the suite failed to run twice"))).
		OnClass(wf.Blocked, verify.To(stall.Cmd, "suite blocked: not verified")).
		// sw-y1sf: the engine cannot say whether the suite ran. Its measurement
		// is its own output, so nothing can re-check it: not measured, never
		// green: it stalls, as red does.
		OnClass(wf.Uncertain, verify.To(stall.Cmd, "suite uncertain: not verified")))
	suiteDone.RouteCases(wf.CasesOpen(func(o VerifyOutcome) int { return o.Exit },
		wf.On(0, suiteDone.To(exit.Check, "suite-green")),
		wf.On(suiteExitSkipped, suiteDone.To(exit.Check, "suite-skipped")),
		// Exit -1 is evidence the run does not have: the receipt write failed,
		// or the receipt is missing, unreadable or not a green measurement of
		// the current tree. That is the finish gate's reason, carried to a
		// not-ready hand-off (vision A3), never a clean one.
		wf.On(-1, suiteDone.To(handoffCheck, "suite evidence missing or invalid: hand off not ready").Optional().
			With(suiteUnrecorded.Inc(), finishSuiteLine("not verified: the suite's evidence is missing or invalid"))),
	).Otherwise(suiteDone.To(exit.Check, "suite-failed: on to the menu, reported").With(finishSuiteLine("red: the suite failed when re-run at finish"))))

	pending.Retry(wf.Attempts(1, pending.To(stall.Cmd, "RootPendingLine failed x1")).
		OnClass(wf.Unavailable, pending.To(stall.Cmd, "findings ledger unavailable: stalled, the root stays open")))
	pending.Then(pending.To(handoffCheck, "root pending").Optional().With(rootLine("{rootPendingLine}")))

	stalled := stall.To(tStalled, "stalled-recorded")
	stall.Route(wf.On(StatusOK, stalled), wf.On(StatusBadInput, stalled))

	d.SetPolicy(wf.Policy(
		exit.Policy,
	))

	// ------------------------------------------------ the reserved menu
	// The base merge is human-owned (invariant 4): Menu is Reserved, so lint
	// rejects any policy rule for it and autonomy parks the run here.
	menu.Answers(
		wf.On(MenuCoordinator, menu.To(coordinatorCheck, "coordinator").With(menuHandoffAttempts.Inc())),
		wf.On(MenuPR, menu.To(openPR, "pr")),
		wf.On(MenuMerge, menu.To(merge, "merge")),
		wf.On(MenuDiscard, menu.To(confirm, "discard")),
	)

	// ------------------------------------------------ the hand-off
	// report.md is rewritten to the status sent before the hand-off goes, so
	// a coordinator that opens it at once reads what it was sent; a rewrite
	// that fails stops the hand-off (the edge is not Optional).
	checkSend := handoffCheck.To(handOff, "coordinator recorded: hand off").With(coordinatorLine(), syncReportStatus())
	checkMenu := handoffCheck.To(menu, "no coordinator recorded: the menu").Optional().With(coordinatorLine(), handoffLine("{handoffWhy}"))
	handoffCheckUnreadable := handoffCheck.To(menu, "status unreadable: the menu")
	// A stall report-status finds only now is sent not ready (handoffStatus,
	// vision A3: a run never ends without a hand-off), so the plan never
	// carries a stalled status any more; the stall edges stay declared, as a
	// guard for a plan an older definition saved and so the inventoried edge
	// ids stay.
	checkStall := handoffCheck.To(stall.Cmd, "status stalled at the hand-off: stall").Ends(endsStalled)
	// report.md's rewrite failing stops the hand-off: the menu, as when it
	// cannot go.
	handoffCheck.Retry(wf.Attempts(1, handoffCheckUnreadable).
		OnClass(wf.Blocked, handoffCheck.To(menu, "report.md not rewritten: the menu")))
	checkUnsafe := handoffCheck.To(stall.Cmd, "branch tip differs from the reported head: stall").Optional().With(handoffLine("{handoffWhy}")).Ends(endsStalled)
	handoffCheck.Route(func(p handoffPlan, _ wf.Ctx) wf.Edge[HandOffCheck] {
		switch {
		case p.BranchUnsafe:
			return checkUnsafe
		case p.Send && RunOutcomeOf(p.Status) == wf.Stalled:
			return checkStall
		case p.Send:
			return checkSend
		}
		if p.ReportLines != "" {
			return checkMenu.With(syncReportStatus()) // not ready at the finish gate: report.md says so
		}
		return checkMenu
	}, checkSend, checkStall, checkUnsafe, checkMenu, checkMenu.With(syncReportStatus()))
	againSend := coordinatorCheck.To(handOff, "coordinator recorded: hand off").With(syncReportStatus())
	againKeep := coordinatorCheck.To(keep, "no coordinator recorded: keep the branch").Optional().With(handoffLine(handoffResumeLine))
	coordinatorCheckUnreadable := coordinatorCheck.To(stall.Cmd, "status unreadable on menu handoff: stall").
		Optional().With(handoffLine("failed: could not read report status on handoff retry")).Ends(endsStalled)
	againStall := coordinatorCheck.To(stall.Cmd, "status stalled at the hand-off: stall").Ends(endsStalled)
	coordinatorCheck.Retry(wf.Attempts(1, coordinatorCheckUnreadable).
		OnClass(wf.Blocked, coordinatorCheck.To(stall.Cmd, "report.md not rewritten on menu handoff: stall").
			Optional().With(handoffLine("failed: report.md could not be rewritten on handoff retry")).Ends(endsStalled)))
	againUnsafe := coordinatorCheck.To(stall.Cmd, "branch tip differs from the reported head: stall").Optional().With(handoffLine("{handoffWhy}")).Ends(endsStalled)
	againRefused := coordinatorCheck.To(stall.Cmd, "report status refused the menu handoff: stall").Optional().With(handoffLine("{handoffWhy}")).Ends(endsStalled)
	coordinatorCheck.Route(func(p handoffPlan, _ wf.Ctx) wf.Edge[CoordinatorCheck] {
		switch {
		case p.BranchUnsafe:
			return againUnsafe
		case p.Send && RunOutcomeOf(p.Status) == wf.Stalled:
			return againStall
		case p.Send:
			return againSend
		case p.Coordinator != "" && p.Command != "":
			return againRefused
		}
		if p.ReportLines != "" {
			return againKeep.With(syncReportStatus())
		}
		return againKeep
	}, againSend, againStall, againUnsafe, againRefused, againKeep, againKeep.With(syncReportStatus()))
	// A failed automatic delivery offers the menu once. A failed delivery
	// chosen from that menu ends with the command's diagnostic in run.md.
	sent := handOff.To(handedOff, "handed off: the coordinator lands it").Optional().With(handoffLine("sent to {coordinator}"))
	notSent := handOff.To(menu, "hand-off failed: the menu").Optional()
	retryRefused := handOff.To(stall.Cmd, "menu handoff failed: stall").Optional().Ends(endsStalled)
	handOff.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[HandOff] {
		if r.Exit == 0 {
			return sent
		}
		failure := handoffLine(handoffFailure(r))
		if c.Count(menuHandoffAttempts) > 0 {
			return retryRefused.With(failure)
		}
		return notSent.With(failure)
	}, sent, notSent, retryRefused)
	handOff.Retry(wf.Attempts(1, handOff.To(stall.Cmd, "hand-off command could not run: stall").
		Optional().With(handoffLine("failed: the handoff command could not run")).Ends(endsStalled)).
		OnClass(wf.Blocked, handOff.To(stall.Cmd, "hand-off blocked: stall").
			Optional().With(handoffLine("failed: the handoff command was blocked")).Ends(endsStalled)))
	handedOff.Then(handedOff.To(disp, "handed-off").Optional())

	// Merge into the base: history is merged, never rewritten. The effect is
	// keyed and runs when the edge is taken, after the human's answer.
	// A merge, a PR or a root close that failed must not be reported as done: the
	// failed edge stops, and the state's Blocked route stalls the finish.
	// {repo} is the human's checkout: the merge acts only when it has {base}
	// out (6.8 Option 1 checks the base out first); on any other branch it
	// fails and the finish stalls.
	// The push, the PR and the base merge act outside the run: left uncertain,
	// a person settles them, not the coordinator (wf.Outside, sw-llwv).
	mergeEdge := merge.To(stop.Cmd, "merged").With(
		wf.Outside(git.MergeInto(wf.KeyOf("finish-merge", "{branch}"), "{repo}", "{tip}", "{base}", true).WithTemplateArg(wf.Template("{tip}"), "commit")))
	mergeUnsafe := merge.To(tStalled, "branch tip differs from the reported head: refuse merge").Optional().With(handoffLine("{landingWhy}")).Ends(endsStalled)
	merge.Route(func(o landOut, _ wf.Ctx) wf.Edge[Merge] {
		if o.Why != "" {
			return mergeUnsafe
		}
		return mergeEdge
	}, mergeEdge, mergeUnsafe)
	merge.Retry(wf.Attempts(1, merge.To(tStalled, "Merge failed x1")).
		OnClass(wf.Unavailable, merge.To(tStalled, "landing tip unavailable: stalled")).
		OnClass(wf.Blocked, merge.To(tStalled, "merge failed: stalled")))
	// Push the reviewed SHA to the named branch. The PR effect verifies
	// the remote just before creation and the actual PR head afterward.
	// A failed push skips creation. A PR keeps the worktree and branch.
	prEdge := openPR.To(disp, "pr-opened").With(
		wf.Outside(shell.Effect(wf.KeyOf("finish-push", "{branch}"),
			shell.RunWith("git", "push", "origin", wf.Template("{tip}:refs/heads/{branch}")).InTemplate(wf.Template("{workdir}")))),
		wf.Outside(shell.Effect(wf.KeyOf("finish-pr", "{branch}"),
			shell.RunWith("bash", "-c", finishPRScript, "finish-pr", wf.Template("{tip}"), wf.Template("{branch}"), wf.Template("{base}")).InTemplate(wf.Template("{workdir}")))))
	prUnsafe := openPR.To(tStalled, "branch tip differs from the reported head: refuse PR").Optional().With(handoffLine("{landingWhy}")).Ends(endsStalled)
	openPR.Route(func(o landOut, _ wf.Ctx) wf.Edge[OpenPR] {
		if o.Why != "" {
			return prUnsafe
		}
		return prEdge
	}, prEdge, prUnsafe)
	openPR.Retry(wf.Attempts(1, openPR.To(tStalled, "OpenPR failed x1")).
		OnClass(wf.Unavailable, openPR.To(tStalled, "landing tip unavailable: stalled")).
		OnClass(wf.Blocked, openPR.To(tStalled, "push or PR create failed: stalled")))
	keep.Then(keep.To(disp, "kept").Optional())

	// Discard is two decisions: the menu answer, then the typed word. Anything
	// but the exact word goes back to the menu.
	confirm.Answers(
		wf.On(ConfirmTyped, confirm.To(discard, "typed-discard")),
		wf.On(ConfirmOther, confirm.To(menu, "not-confirmed")),
	)
	discard.ThenTo(stop.Cmd, "discard")

	// ------------------------------------------------ cleanup, fail closed
	// Invariant 17: every non-zero or unknown exit routes to RecordCleanup,
	// which retains; the only edges into CleanupRemove and DiscardRemove are
	// stop-run-processes exit 0 (verified stopped). No edge from an unknown
	// fact reaches a removal.
	toRemove := stop.To(remove.Cmd, "processes-stopped")
	toDiscardRemove := stop.To(discardRemove.Cmd, "processes-stopped (discard)")
	unknown := stop.To(facts, "process-unknown")
	stop.Route(
		wf.OnRoute(StopOK, func(c wf.Ctx) wf.Edge[CleanupStop] {
			if chosen(c) == FinishDiscardedOutcome {
				return toDiscardRemove
			}
			return toRemove
		}, toDiscardRemove, toRemove),
		wf.On(StopSurvived, stop.To(facts, "process-survived")),
		wf.On(StopUnknown, unknown),
		wf.On(StopBadInput, unknown),
	)
	routeRemove(remove, facts)
	routeRemove(discardRemove, facts)

	recorded := facts.To(disp, "recorded")
	facts.Then(recorded)

	// ------------------------------------------------ root acceptance, marker, terminal
	// Every chosen outcome goes through the gate: a discard never closes the
	// root (RootGateOf), and the root line says so.
	wf.RouteValue(disp, outcomeEnum,
		wf.On(FinishMergedOutcome, disp.To(root, "acceptance")),
		wf.On(FinishPROutcome, disp.To(root, "acceptance")),
		wf.On(FinishKeptOutcome, disp.To(root, "acceptance")),
		wf.On(FinishHandedOffOutcome, disp.To(root, "acceptance: the coordinator lands it")),
		wf.On(FinishDiscardedOutcome, disp.To(root, "discarded: root stays open")),
		wf.On(FinishStalledOutcome, disp.To(clear.Cmd, "stalled: no root close")),
	)

	// The root closes only when ready and accepted (RootGateOf); otherwise it
	// stays open and run.md's root line names every failing condition. An
	// unreadable close-eligible keeps it open (fail closed).
	closeRoot := root.To(clear.Cmd, "close-root").With(
		bd.Close(wf.KeyOf("close-root", "{epic}"), "{epic}", "ready and accepted"), rootLine("{rootLine}"))
	keepOpen := root.To(clear.Cmd, "keep-root-open").Optional().With(rootLine("{rootLine}"))
	withDrops := root.To(finalizeNits, "finalize deferred Nit drops")
	root.Route(func(g RootGate, c wf.Ctx) wf.Edge[RootAcceptance] {
		if g.Close {
			return closeRoot
		}
		if g.Acceptance == RootAccepted && len(g.Why) == 1 && g.Why[0] == rootOpenChildren && c.Count(nitFinalizations) == 0 {
			if p, err := wf.Observed(c, parkedObs); err == nil && p.Exit == 0 && len(droppedNits(p.Stdout)) > 0 {
				return withDrops
			}
		}
		return keepOpen
	}, closeRoot, keepOpen, withDrops)
	rootAfterDrops := finalizeNits.To(root, "recheck root eligibility").Optional().With(nitFinalizations.Inc())
	dropReason := func(why string) wf.Effect {
		return coverageFileEffect(wf.KeyWith("dropped-nit-close", wf.Template("{epic}")), nitCloseReason, why)
	}
	failedDrops := finalizeNits.To(root, "dropped Nit finalization unavailable: recheck root eligibility").
		With(nitFinalizations.Inc(), nitFinalizationFailures.Inc())
	finalizeNits.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[FinalizeDroppedNits] {
		if r.Exit != 0 {
			return failedDrops
		}
		return rootAfterDrops.With(dropReason(r.Stdout))
	}, rootAfterDrops.With(dropReason("{reason}")), failedDrops)
	finalizeNits.Retry(wf.Attempts(1, failedDrops).
		OnClass(wf.Blocked, failedDrops).
		OnClass(wf.Unavailable, failedDrops))
	wf.MaxVisits(wf.Const(1), finalizeNits.To(clear.Cmd, "dropped Nit finalization already attempted: keep root open").
		Optional().With(rootLine("{rootLine}")))
	root.Retry(wf.Attempts(1, root.To(clear.Cmd, "root facts unavailable: keep-root-open").Optional().
		With(rootLine(rootUnreadableLine))).
		OnClass(wf.Blocked, root.To(tStalled, "root close failed: stalled").Ends(endsTrackerUnrepaired)))
	cleared := clear.To(conclude, "marker-cleared")
	clear.Route(wf.On(MarkerOK, cleared))

	wf.RouteValue(conclude, outcomeEnum,
		wf.On(FinishMergedOutcome, conclude.To(tMerged, "merged").Optional()),
		wf.On(FinishPROutcome, conclude.To(tPR, "pr")),
		wf.On(FinishKeptOutcome, conclude.To(tKept, "kept").Optional()),
		wf.On(FinishHandedOffOutcome, conclude.To(tHandedOff, "handed off").Optional()),
		wf.On(FinishDiscardedOutcome, conclude.To(tDiscarded, "discarded").Optional()),
		wf.On(FinishStalledOutcome, conclude.To(tStalled, "stalled").Ends(endsStalled)),
	)
	return wf.Typed[FinishInput, FinishResult](d)
}

// stalledStage names where a finish with a chosen outcome stalled: the root
// close itself, after the gate decided, or while landing the outcome.
func stalledStage(chosen FinishOutcome, g RootGate) string {
	switch {
	case g.Close:
		return "root close failed"
	case g.Line != "":
		return "after the root decision"
	case chosen != FinishStalledOutcome:
		return string(chosen) + " did not complete"
	}
	return "before the menu answer landed"
}

// landOut records the selected disposition and the checked branch tip.
// Why explains why the disposition was refused before landing.
type landOut struct {
	Outcome FinishOutcome `json:"outcome"`
	Tip     string        `json:"tip,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Why     string        `json:"landingWhy,omitempty"`
}

// rootUnreadableLine is the root line when close-eligible could not be read.
const rootUnreadableLine = "open: close-eligible unreadable"

// routeRemove routes remove-task-worktree's exits into RecordCleanup, one
// edge label per cleanup fact. Exit 3 splits by what was kept: uncommitted
// work in the task worktree is task-retained, anything else (an unmerged
// branch, a resource another task needs) is resource-retained. Exit 4 and bad
// input are process-unknown. None of them reaches a second removal.
func routeRemove[S any](c Call[S, RemoveExit], record wf.State) {
	clean := c.To(record, "verified-clear")
	taskKept := c.To(record, "task-retained")
	resKept := c.To(record, "resource-retained")
	unknown := c.To(record, "process-unknown")
	c.Route(
		wf.On(RemoveDone, clean),
		wf.OnRoute(RemoveKept, func(x wf.Ctx) wf.Edge[S] {
			if st, err := wf.Observed(x, git.Status("{worktree}")); err == nil && st.Clean {
				return resKept
			}
			return taskKept
		}, resKept, taskKept),
		wf.On(RemoveUnverified, unknown),
		wf.On(RemoveBadInput, unknown),
	)
}

// firstLine returns s up to its first newline.
func firstLine(s string) string {
	line, _, _ := strings.Cut(s, "\n")
	return line
}

// rootLine writes run.md's `root:` line: whether the root epic closed and,
// when not, why.
// finishSuiteLine records in run.md why Finish's suite did not verify the
// run, for the finish menu and the report (fix-loop-depth §8).
func finishSuiteLine(value string) wf.Effect {
	return setRunFieldText(wf.KeyOf("run-field", "{slug}", "finishSuite", value), "finishSuite", value)
}

func rootLine(value string) wf.Effect {
	return setRunFieldText(wf.KeyOf("run-field", "{slug}", "root", value), "root", value)
}

// rootPendingOut is the root line once the suite is green: the menu, which
// autonomy never answers, is next, so acceptance is pending until the human
// answers it, and any readiness failure is named with it.
type rootPendingOut struct {
	Line string `json:"rootPendingLine"`
}

// handoffPlan is HandOffCheck's and CoordinatorCheck's output: whether a
// coordinator is recorded (seat and handoff command both set), the hand-off
// message, and why the menu shows when not. The command and the seat reach
// the HandOff argv as the run params themselves, never through this output
// (the exec rule: argv holds only definition text and supplied params).
type handoffPlan struct {
	Send         bool   `json:"send"`
	BranchUnsafe bool   `json:"branchUnsafe,omitempty"`
	Coordinator  string `json:"handoffCoordinator"`
	Command      string `json:"handoffCommand"`
	Message      string `json:"handoffMessage"`
	Why          string `json:"handoffWhy"`
	Failure      string `json:"handoffFailure"`
	Source       string `json:"handoffSource"` // run.md's coordinator line: the coordinatorSource param, or the legacy line
	// Status is the status line sent, ReportLines report.md's section-1
	// lines for it (status and outcome): the run's outcome follows the sent
	// status, and report.md is rewritten to agree (sw-q8l8).
	Status      string `json:"handoffStatus,omitempty"`
	ReportLines string `json:"handoffReportLines,omitempty"`
}

// handoffPlanOf builds the plan from the finish input, the recorded
// coordinator params and report-status's result, whose status line carries
// everything outstanding (fix-loop-depth §8): a not-ready run is sent too. A
// failed report-status (any exit but 0, or no status line) sends nothing: the
// coordinator would get a branch with no account of its state, so the menu
// shows with the failure named.
func handoffPlanOf(in FinishInput, coordinator, command string, st shell.Result) handoffPlan {
	coordinator, command = strings.TrimSpace(coordinator), strings.TrimSpace(command)
	p := handoffPlan{Coordinator: coordinator, Command: command, Failure: "failed"}
	switch {
	case coordinator == "":
		p.Why = "no coordinator recorded (run.md's coordinator line says why)"
		return p
	case command == "":
		p.Why = "coordinator " + coordinator + " recorded, but no handoff command to reach them"
		return p
	}
	status := strings.TrimSpace(firstLine(st.Stdout))
	if st.Exit != 0 || !strings.HasPrefix(status, "status:") || strings.TrimSpace(strings.TrimPrefix(status, "status:")) == "" {
		why := firstLine(strings.TrimSpace(st.Stderr))
		if why == "" {
			why = "no status line"
		}
		p.Why = fmt.Sprintf("not sent to %s: report-status failed (exit %d): %s", coordinator, st.Exit, why)
		return p
	}
	p.Send = true
	status = handoffStatus(status)
	p.Status, p.ReportLines = status, strings.Join(statusLines(status), "\n")
	lines := []string{
		"Branch for merging (this run did not merge or push; the status line says whether it is ready):",
		"branch: " + in.Branch,
		"base: " + in.BaseBranch,
		"head: " + in.Tip,
		"report: " + in.Report.Path,
		status,
		outcomeLine(status),
		"Before landing, verify git rev-parse --verify refs/heads/" + in.Branch + " prints " + in.Tip + ". Merge commit " + in.Tip + ".",
	}
	// The documented limitations report-status lists (vision's readiness
	// ruling): fixes tried through their schedule that never landed.
	for _, l := range strings.Split(st.Stdout, "\n") {
		if strings.HasPrefix(l, "limitation: ") {
			lines = append(lines, l)
		}
	}
	p.Message = strings.Join(append(lines,
		"epic "+in.EpicID+" stays open: bd close "+in.EpicID+" accepts it once the branch has landed."), "\n") + "\n"
	return p
}

// finishPRScript verifies the exact head visible at the PR boundary.
const finishPRScript = `set -euo pipefail
tip=$1 branch=$2 base=$3
ref=refs/heads/$branch
remote=$(git ls-remote --exit-code origin "$ref")
read -r actual remote_ref <<<"$remote"
if [[ $actual != "$tip" || $remote_ref != "$ref" ]]; then
  printf 'PR refused: %s on origin is %s, expected %s\n' "$ref" "$actual" "$tip" >&2
  exit 1
fi
url=$(gh pr create --head "$branch" --base "$base" --fill)
[[ -n $url ]] || { echo 'PR create returned no URL' >&2; exit 1; }
actual=$(gh pr view --json headRefOid --jq .headRefOid -- "$url") || {
  printf 'PR %s opened but its head could not be verified against %s\n' "$url" "$tip" >&2
  exit 1
}
if [[ $actual != "$tip" ]]; then
  printf 'PR %s opened with head %s, expected %s\n' "$url" "$actual" "$tip" >&2
  exit 1
fi
printf '%s\n' "$url"
`

// finishGateReason is why the finish gate did not let the run through as
// ready, "" when it did: its facts unreadable, the suite's evidence
// unrecorded, or gate I2 not ready (no report.md, the wrong phase, or a
// stalled or failed report-status).
func finishGateReason(f ReadyFacts, i2Unreadable, suiteUnrecorded int) string {
	switch {
	case i2Unreadable > 0:
		return "the finish gate could not read the run's files"
	case suiteUnrecorded > 0:
		return "the finish suite's evidence could not be recorded or read"
	case f.Ready || f.Phase == "" && f.Status == "" && !f.ReportExists:
		return "" // ready, or the gate never ran
	case !f.ReportExists:
		return "report.md is missing"
	case f.Phase != PhaseReport:
		return "the run is in phase " + string(f.Phase) + ", not report"
	case f.Status == "":
		return "report-status gave no status"
	}
	return "report-status: " + f.Status
}

// notReadyStatus is the status line a not-ready finish gate sends: the gate's
// reason first, then what report-status read now, if it read a status.
func notReadyStatus(reason string, now shell.Result) string {
	line := "status: not ready (finish gate: " + reason
	if s := strings.TrimSpace(firstLine(now.Stdout)); now.Exit == 0 && strings.HasPrefix(s, "status:") {
		line += "; report-status now reads " + strings.TrimSpace(strings.TrimPrefix(s, "status:"))
	}
	return line + ")"
}

// handoffStatus is the status line a hand-off sends: a stalled line is sent
// not ready, with the stall as its reason (vision A3: a run never ends
// without a hand-off, and a stall handed off is partial, never success).
func handoffStatus(status string) string {
	if RunOutcomeOf(status) != wf.Stalled {
		return status
	}
	return "status: not ready (handed off instead of stalling: " + strings.TrimSpace(strings.TrimPrefix(status, "status:")) + ")"
}

// reportStatusSyncScript rewrites report.md's section 1 (the status line and
// the outcome line under it) to the lines on stdin: the status the hand-off
// sent, which may differ from the one the report was drawn with.
const reportStatusSyncScript = `f=$1
new=$(cat)
[ -n "$new" ] || exit 0
if [ ! -f "$f" ]; then
  # No report.md (the finish gate found none): the status sent is all the
  # report there is, so it is written, never skipped as if it were synced.
  mkdir -p "$(dirname "$f")" && printf '%s\n\nreport.md was missing at the finish gate; this is the status the run handed off.\n' "$new" > "$f" || exit 1
  exit 0
fi
t=$(mktemp "$f.XXXXXX") || exit 1
NEW="$new" awk 'BEGIN { n = split(ENVIRON["NEW"], L, "\n") }
NR == 1 { for (i = 1; i <= n; i++) print L[i]; next }
NR == 2 && /^outcome: / { next }
{ print }' "$f" > "$t" && chmod 644 "$t" && mv "$t" "$f" || { rm -f "$t"; exit 1; }`

// syncReportStatus brings report.md's status and outcome lines in line with
// the status the hand-off sent.
func syncReportStatus() wf.Effect {
	return shell.Effect(wf.KeyWith("report-status-sync", wf.Template("{slug}"), wf.Template("{run}")),
		shell.RunWith("bash", "-c", reportStatusSyncScript, "report-status-sync", effectRecordPath(ReportPath)).WithStdinTemplate(wf.Template("{handoffReportLines}")).InTemplate(wf.Template("{workdir}")))
}

// HandoffScript delivers stdin through the handoff command (its first
// argument), with the seat (its second) as data in $SUPER_COORDINATOR: see the
// script's header.
const HandoffScript = "{assets}/super-auto/scripts/handoff"

// handoffFailure is run.md's handoff line for a delivery that exited non-zero.
func handoffFailure(r wf.RunResult) string {
	why := firstLine(strings.TrimSpace(r.Stderr))
	if why == "" {
		why = firstLine(strings.TrimSpace(r.Stdout))
	}
	return fmt.Sprintf("failed (exit %d): %s", r.Exit, why)
}

// handoffResumeLine is run.md's handoff line when menu option 1 finds no
// coordinator: the branch is kept, and the run says how to hand it off.
const handoffResumeLine = "no coordinator recorded: the branch is kept; to hand it off, run this run's resume command " +
	"(super next on its state dir prints it) adding --param coordinator=<seat> --param handoff='<command reading the message on stdin and the seat as \"$SUPER_COORDINATOR\">'"

// handoffLine writes run.md's handoff line: why the hand-off went or did not.
func handoffLine(value string) wf.Effect {
	return setRunFieldText(wf.KeyWith("run-field", wf.Template("{slug}"), "handoff", value), "handoff", value)
}

// RetiredFeedbackStates are the finish's upstream-feedback states the user's
// ruling removed (2026-11-19: runs draft no upstream feedback). A run that
// stopped inside one of them cannot be adopted onto this definition: the
// engine refuses a live state that no longer exists, and no Migration can
// cover every definition hash that recorded them.
var RetiredFeedbackStates = []string{"finish/FeedbackScope", "finish/FeedbackFacts", "finish/UpstreamFeedback", "finish/FeedbackGate"}

// RetiredFeedbackRecovery is what the person who started such a run can do,
// printed after the engine's refusal names state. bin, stateDir and run are
// the binary and the refused run's state dir and id, so the commands printed
// on their own lines run as they are once <seq> and <new dir> are chosen.
// No path closes the epic by hand: landing stays the coordinator's, behind
// its own gate (readiness, a green suite, no open findings, close
// eligibility).
func RetiredFeedbackRecovery(state, bin, stateDir, run string) string {
	return "super: this run stopped in the finish's upstream-feedback step (" + state + "), which this binary no longer has: " +
		"super-* runs draft no upstream feedback (2026-11-19), so the run cannot be adopted as it is. Recover it in one of these ways:\n" +
		"  1. Fork it at a checkpoint from before that step, with <seq> the journal seq of a world snapshot recorded before the run reached " +
		"finish/FeedbackScope (a seq that is no checkpoint is refused, naming the nearest ones), then adopt the fork:\n" +
		"     " + bin + " wf dev rewind --state-dir " + stateDir + " --run-id " + run + " --to <seq> --out <new dir>\n" +
		"     " + bin + " wf next --adopt --state-dir <new dir>/state --workspace <new dir>/workspace\n" +
		"  2. With no such snapshot, drive the run past that step with the binary that started it (answer its feedback unit, or skip its feedback gate) " +
		"until it stops at the finish menu or ends; a run at the finish menu adopts onto this binary.\n" +
		"  3. Or hand the branch to the coordinator as it stands: the coordinator lands it through its own gate.\n"
}
