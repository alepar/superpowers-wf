package superauto

import (
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/gh"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

// Phase-7 finish and cleanup (lane A §3 rows S7 and S8; invariants 3, 4, 16, 17;
// dossier D5 §B finisher and upstream-feedback tables).
//
// The path, in the order the states are declared:
//
//	FinishReady     I2: report.md exists, phase is report, status is not stalled
//	VerifyTests     the suite; a failing suite records "--stalled finish"
//	VerifyRecorded  the suite receipt written; its exit read back and routed
//	RootPendingLine run.md's root line before the menu: acceptance pending, plus any readiness failure
//	FeedbackScope   upstream-feedback runs in the outermost run only
//	FeedbackFacts   run.md's text and the records files of the analyst's sources (status.json's friction and metrics too), the absent value for a missing source
//	UpstreamFeedback, FeedbackGate   draft, then file/park/skip (parked when autonomous)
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
	FinishReady      struct{} // compute: gate I2
	VerifyTests      struct{} // command: the project's test suite
	VerifyRecorded   struct{} // compute: the suite receipt written, its exit read back
	StallStatus      struct{} // command: report-status --stalled finish
	FeedbackScope    struct{} // compute: is this the outermost run
	FeedbackFacts    struct{} // compute: the analyst prompt's run.md text and source-file values
	UpstreamFeedback struct{} // agent: draft the upstream-feedback report
	FeedbackGate     struct{} // gate (policy-answerable): file, park or skip the draft
	Menu             struct{} // gate (reserved): coordinator, pr, merge or discard
	Merge            struct{} // compute: merge chosen
	OpenPR           struct{} // compute: pr chosen
	Keep             struct{} // compute: the branch kept (menu option 1, no coordinator recorded)
	ConfirmDiscard   struct{} // gate (reserved): typed discard confirmation
	Discard          struct{} // compute: discard confirmed
	CleanupStop      struct{} // command: stop-run-processes
	CleanupRemove    struct{} // command: remove-task-worktree (merged branch)
	DiscardRemove    struct{} // command: remove-task-worktree --discard
	RecordCleanup    struct{} // compute: the CleanupFacts artifact
	Disposition      struct{} // compute: route by chosen outcome to acceptance or marker
	RootPendingLine  struct{} // compute: the root line before the menu (RootGateOf, no answer yet)
	RootAcceptance   struct{} // compute: the root gate (RootGateOf)
	ClearMarker      struct{} // command: run-marker clear
	Conclude         struct{} // compute: route the chosen outcome to its terminal
)

// FeedbackFactsOut are the values of the analyst prompt's tokens that no state
// produces: run.md's text, the text of each source file the run keeps in
// {records} (the friction log and the run metrics also carry status.json's,
// a successor's with its predecessors'), and the documented absent value for
// each missing source. The prompt's agent calls no tools, so every value is
// inline.
type FeedbackFactsOut struct {
	RunMD          string `json:"runMdText"`
	Absent         string `json:"absent"`
	MissingSources string `json:"missingSources"`
	Friction       string `json:"friction"`
	Ledger         string `json:"ledger"`
	Metrics        string `json:"metrics"`
	RoastLines     string `json:"roastLines"`
	Graph          string `json:"graph"`
}

// The {records} files the analyst's sources come from. A source is absent only
// when its file is missing; a present file that holds nothing is a recorded
// source with nothing in it. The detector lines live in the markdown ledger,
// which keeps no records file of its own, so they are always absent.
const (
	feedbackFrictionPath = "friction.md"
	feedbackMetricsPath  = "metrics.md"
	feedbackAbsentValue  = "not recorded"
	// feedbackSourceMax bounds each source's inline text: the analyst's prompt is
	// its whole window, and a graph dump or a metrics file can be arbitrarily long.
	feedbackSourceMax = 2000
)

// feedbackRoastScript prints the roast reports' verdict, delta, seat-agreement
// and independence lines, and exits 3 when no roast report exists.
const feedbackRoastScript = `set -- "$1"/*-roast-*.md
[ -e "$1" ] || exit 3
grep -h -E '^(super-roast verdict|delta vs prior|seat-agreement|independence):' "$@" || true`

// feedbackSource is one analyst source: the observation of its records file and
// the name the missing-sources line gives it.
type feedbackSource struct {
	name string
	obs  wf.Observation[shell.Result]
}

// feedbackCarried is what the report's status snapshot (status.json, written
// by statusSnapshotScript) holds for a source: ok when the snapshot was read,
// lines its lines for the source, a successor's predecessors first.
type feedbackCarried struct {
	ok    bool
	lines []string
}

// feedbackSourceValue is the source's text: its records file's, then the
// lines the status snapshot carries for it (only the friction log and the run
// metrics carry any). It is absent (and named on the missing list) only when
// the file is missing and the snapshot was not read; a read snapshot that
// carries nothing, with no file, is "none recorded".
func feedbackSourceValue(c wf.Ctx, s feedbackSource, carried feedbackCarried, missing *[]string) (string, error) {
	r, err := wf.Observed(c, s.obs)
	if err != nil {
		return "", err
	}
	if r.Exit != 0 && !carried.ok {
		*missing = append(*missing, s.name)
		return feedbackAbsentValue, nil
	}
	text := r.Stdout // the file alone, as written
	if r.Exit != 0 || len(carried.lines) > 0 {
		var parts []string
		if t := strings.TrimRight(r.Stdout, "\n"); r.Exit == 0 && t != "" {
			parts = append(parts, t)
		}
		parts = append(parts, carried.lines...)
		if len(parts) == 0 {
			return "none recorded", nil
		}
		text = strings.Join(parts, "\n")
	}
	if len(text) > feedbackSourceMax {
		return strings.ToValidUTF8(text[:feedbackSourceMax], "") + fmt.Sprintf("\n[truncated: first %d of %d bytes]", feedbackSourceMax, len(text)), nil
	}
	return text, nil
}

// feedbackSnapshotCarried reads the status snapshot's friction and metrics
// lines (frictionLines, runMetricsLines). An unreadable or unparsable
// status.json carries nothing; it never skips feedback.
func feedbackSnapshotCarried(c wf.Ctx, status wf.Observation[shell.Result]) (friction, metrics feedbackCarried) {
	r, err := wf.Observed(c, status)
	if err != nil || r.Exit != 0 {
		return
	}
	st, ok := parseRunSnapshot(r.Stdout)
	if !ok {
		return
	}
	return feedbackCarried{true, frictionLines(r.Stdout)}, feedbackCarried{true, runMetricsLines(st)}
}

// feedbackMissingLine is the analyst prompt's missing-sources value.
func feedbackMissingLine(missing []string) string {
	if len(missing) == 0 {
		return "none"
	}
	return strings.Join(missing, ", ") + " (" + feedbackAbsentValue + ")"
}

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

// FeedbackDraft is the upstream-feedback draft the agent produces.
type FeedbackDraft struct {
	Title string `json:"draft-title"` // binds {draft-title} in the filing effect
	Body  string `json:"draft-body"`  // binds {draft-body}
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

// FeedbackAnswer is the upstream-feedback gate's answer set.
type FeedbackAnswer string

// The upstream-feedback gate answers.
const (
	FeedbackFile FeedbackAnswer = "file"
	FeedbackPark FeedbackAnswer = "park"
	FeedbackSkip FeedbackAnswer = "skip"
)

// Finish is the phase-7 finish sub-definition (lane A S7, S8).
//
// Owns: gate I2, the test verification, the outermost-only upstream-feedback
// hook, the reserved finish menu with its typed discard confirmation, the
// fail-closed cleanup, the root-acceptance close and the marker clear.
// Does not: decide the base merge on the human's behalf (Menu is Reserved and
// carries no policy rule) or remove anything after an unknown fact.
// Extend by: a new disposition is a MenuAnswer value, a state and a Case.
func Finish() wf.Child[FinishInput, FinishResult] {
	d := wf.New("finish")
	opts := wf.Options[Options](d)

	// gate I2's status line is report-status's own computed line, never a file read.
	readyStatus := shell.Observe(shell.Run("bash", "{assets}/super-auto/scripts/report-status", inRecords(RunMDPath), "--tip", "{tip}").In("{workdir}"))
	readyEnum := wf.NewEnum(d, "finish-ready", true, false)
	scopeEnum := wf.NewEnum(d, "outermost", true, false)
	menuEnum := wf.NewEnum(d, "menu-answer", MenuAnswers...)
	confirmEnum := wf.NewEnum(d, "confirm-discard", ConfirmTyped, ConfirmOther)
	feedbackEnum := wf.NewEnum(d, "feedback-answer", FeedbackFile, FeedbackPark, FeedbackSkip)
	outcomeEnum := finishOutcomes(d)

	// ------------------------------------------------ states, in flow order
	ready := wf.NewCompute[FinishReady, ReadyFacts](d, func(c wf.Ctx) (ReadyFacts, error) {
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
	stall := Invoke[StallStatus](d, ReportStatusStalled, inRecords(RunMDPath), "--stalled", "finish")
	scope := wf.NewCompute[FeedbackScope, bool](d, func(c wf.Ctx) (bool, error) {
		return wf.InputOf[FinishInput](c).Outermost, nil
	})
	runMDText := shell.Observe(shell.Run("cat", inRecords(RunMDPath)))
	friction := feedbackSource{"friction log", shell.Observe(shell.Run("cat", inRecords(feedbackFrictionPath)))}
	ledger := feedbackSource{FindingsPath, shell.Observe(shell.Run("cat", inRecords(FindingsPath)))}
	metrics := feedbackSource{"run metrics", shell.Observe(shell.Run("cat", inRecords(feedbackMetricsPath)))}
	roastLines := feedbackSource{"roast lines", shell.Observe(shell.Run("bash", "-c", feedbackRoastScript, "feedback-roast", wf.PathTemplate("{records}")).In("{workdir}"))}
	graph := feedbackSource{"graph dump", shell.Observe(shell.Run("cat", inRecords(treeDumpPath)))}
	statusText := shell.Observe(shell.Run("cat", inRecords(statusFileName)))
	feedbackFacts := wf.NewCompute[FeedbackFacts, FeedbackFactsOut](d, func(c wf.Ctx) (FeedbackFactsOut, error) {
		r, err := wf.Observed(c, runMDText)
		if err != nil {
			return FeedbackFactsOut{}, err
		}
		out := FeedbackFactsOut{RunMD: r.Stdout, Absent: feedbackAbsentValue}
		missing := []string{"detector lines"}
		carriedFriction, carriedMetrics := feedbackSnapshotCarried(c, statusText)
		for _, f := range []struct {
			src     feedbackSource
			carried feedbackCarried
			dst     *string
		}{{friction, carriedFriction, &out.Friction}, {ledger, feedbackCarried{}, &out.Ledger}, {metrics, carriedMetrics, &out.Metrics},
			{roastLines, feedbackCarried{}, &out.RoastLines}, {graph, feedbackCarried{}, &out.Graph}} {
			if *f.dst, err = feedbackSourceValue(c, f.src, f.carried, &missing); err != nil {
				return FeedbackFactsOut{}, err
			}
		}
		out.MissingSources = feedbackMissingLine(missing)
		return out, nil
	}).Observes(runMDText, friction.obs, ledger.obs, metrics.obs, roastLines.obs, graph.obs, statusText)
	feedback := wf.NewAgent[UpstreamFeedback, FeedbackDraft](d).Dispatch(wf.ModelTier(wf.TierStandard))
	gate := wf.NewGate[FeedbackGate, FeedbackAnswer](d,
		"File the upstream-feedback draft, park it, or skip it?", feedbackEnum, wf.PolicyAnswerable)
	menu := wf.NewGate[Menu, MenuAnswer](d,
		"Send to the project coordinator for merging (the default), push and open a PR, merge back to the base branch locally, or discard? "+
			"run.md's handoff line says why the hand-off did not go automatically.", menuEnum, wf.Reserved)
	// A landing records the branch tip it lands when the caller requires the
	// landed tip (RequireLandedTip): Merge merges {branch} at its current tip,
	// which must still be the reported {tip} for the root to close. The
	// worktree (and the branch) may be gone by RootAcceptance, so the tip is
	// read here.
	landTip := git.RevParse("{worktree}", "refs/heads/{branch}")
	landing := func(o FinishOutcome) func(c wf.Ctx) (landOut, error) {
		return func(c wf.Ctx) (landOut, error) {
			out := landOut{Outcome: o}
			if wf.InputOf[FinishInput](c).RequireLandedTip {
				// An unreadable tip stays empty: it never matches, so the root stays open.
				if tip, err := wf.Observed(c, landTip); err == nil {
					out.Tip = strings.TrimSpace(tip)
				}
			}
			return out, nil
		}
	}
	merge := wf.NewCompute[Merge, landOut](d, landing(FinishMergedOutcome)).Observes(landTip)
	openPR := wf.NewCompute[OpenPR, landOut](d, landing(FinishPROutcome)).Observes(landTip)
	keep := wf.NewCompute[Keep, FinishOutcome](d, func(wf.Ctx) (FinishOutcome, error) { return FinishKeptOutcome, nil })
	confirm := wf.NewGate[ConfirmDiscard, ConfirmAnswer](d,
		"Type the word discard to abandon this branch and its worktree.", confirmEnum, wf.Reserved)
	discard := wf.NewCompute[Discard, FinishOutcome](d, func(wf.Ctx) (FinishOutcome, error) { return FinishDiscardedOutcome, nil })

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
		p := handoffPlanOf(wf.InputOf[FinishInput](c), c.Param(coordinatorP), c.Param(handoffP), st)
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
	handoffCheck := wf.NewCompute[HandOffCheck, handoffPlan](d, planHandoff).Observes(readyStatus)
	coordinatorCheck := wf.NewCompute[CoordinatorCheck, handoffPlan](d, planHandoff).Observes(readyStatus)
	handOff := shell.Command[HandOff](d, shell.Run("bash", HandoffScript, "{handoff}", "{coordinator}").WithStdin("{handoffMessage}").In("{workdir}"))
	handedOff := wf.NewCompute[HandedOff, FinishOutcome](d, func(wf.Ctx) (FinishOutcome, error) { return FinishHandedOffOutcome, nil })
	stop := InvokeBase[CleanupStop](d, StopRunProcesses, wf.PathTemplate("{worktree}"))
	remove := InvokeBase[CleanupRemove](d, RemoveTaskWorktree, wf.PathTemplate("{worktree}"), "{branch}", "{base}")
	discardRemove := InvokeBase[DiscardRemove](d, RemoveTaskWorktree, "--discard", wf.PathTemplate("{worktree}"), "{branch}")

	stopCheck := shell.Observe(shell.Run("bash", "{assets}/super-code/scripts/stop-run-processes", "--check", wf.PathTemplate("{worktree}")).In("."))
	facts := wf.NewCompute[RecordCleanup, CleanupFacts](d, func(c wf.Ctx) (CleanupFacts, error) {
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
	disp := wf.NewCompute[Disposition, FinishOutcome](d, func(c wf.Ctx) (FinishOutcome, error) { return chosen(c), nil })
	var suiteDone *wf.Compute[VerifyRecorded, VerifyOutcome] // declared with the suite below
	// Before the menu, close-eligible is not read (it is checked at the close),
	// so a bd outage cannot hold the run short of the human's menu.
	rootLedger := ledgerObservation()
	pending := wf.NewCompute[RootPendingLine, rootPendingOut](d, func(c wf.Ctx) (rootPendingOut, error) {
		in := wf.InputOf[FinishInput](c)
		g := RootGateOf(RootFacts{Epic: in.EpicID, Review: in.Review, SuiteGreen: true,
			OpenFindings: observedOpenFindings(c, rootLedger), CloseEligible: true})
		return rootPendingOut{Line: g.Line}, nil
	}).Observes(rootLedger)
	root := wf.NewCompute[RootAcceptance, RootGate](d, func(c wf.Ctx) (RootGate, error) {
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
			SuiteGreen: suite == 0 || suite == suiteExitSkipped, OpenFindings: observedOpenFindings(c, rootLedger),
			CloseEligible: slices.Contains(ids, in.EpicID), Outcome: chosen(c)})
		if in.RequireLandedTip {
			switch chosen(c) {
			case FinishMergedOutcome:
				g = g.landedTip(in.Tip, wf.ComputedOf(c, merge).Tip)
			case FinishPROutcome:
				g = g.landedTip(in.Tip, wf.ComputedOf(c, openPR).Tip)
			}
		}
		return g, nil
	}).Observes(bd.CloseEligible("{epic}"), rootLedger)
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
	clear := Invoke[ClearMarker](d, RunMarkerClear)
	conclude := wf.NewCompute[Conclude, FinishOutcome](d, func(c wf.Ctx) (FinishOutcome, error) { return chosen(c), nil })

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
	ready.Retry(wf.Retry[FinishReady](wf.Const(1), ready.To(handoffCheck, "FinishReady failed x1: hand off not ready").Optional().With(i2Unreadable.Inc(), setPhase(string(PhaseFinish)))).
		OnClass(wf.Unavailable, ready.To(handoffCheck, "run files unreadable: hand off not ready").Optional().With(i2Unreadable.Inc(), setPhase(string(PhaseFinish)))))
	facts.Observes(fsx.Exists("{worktree}"), git.Status("{worktree}"), stopCheck)
	facts.Retry(wf.Retry[RecordCleanup](wf.Const(1), facts.To(tStalled, "RecordCleanup failed x1")).
		OnClass(wf.Unavailable, facts.To(tStalled, "cleanup facts unreadable: stalled")))

	// ------------------------------------------------ gate I2 and the suite
	ready.RouteCases(wf.Cases[FinishReady, ReadyFacts](func(r ReadyFacts) bool { return r.Ready }, readyEnum,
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
	suiteDone = wf.NewCompute[VerifyRecorded, VerifyOutcome](d, func(c wf.Ctx) (VerifyOutcome, error) {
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
	suiteDone.Retry(wf.Retry[VerifyRecorded](wf.Const(1), suiteDone.To(handoffCheck, "suite-receipt-unreadable: hand off not ready").With(suiteUnrecorded.Inc())).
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
	finishProgress := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", inRecords(ProgressLedgerPath)))
	exit := ledgerExit(d, LedgerExitInputs{
		Owner: OwnerAll, Site: func(wf.Ctx) string { return "finish" },
		Onward: pending, Restart: stall.Cmd,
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
	verify.Retry(wf.Retry[VerifyTests](wf.Const(2), verify.To(exit.Check, "suite failed to run twice: not verified, on to the menu").With(finishSuiteLine("not verified: the suite failed to run twice"))).
		OnClass(wf.Blocked, verify.To(stall.Cmd, "suite blocked: not verified")))
	suiteDone.RouteCases(wf.CasesOpen[VerifyRecorded, VerifyOutcome](func(o VerifyOutcome) int { return o.Exit },
		wf.On(0, suiteDone.To(exit.Check, "suite-green")),
		wf.On(suiteExitSkipped, suiteDone.To(exit.Check, "suite-skipped")),
		// Exit -1 is evidence the run does not have: the receipt write failed,
		// or the receipt is missing, unreadable or not a green measurement of
		// the current tree. That is the finish gate's reason, carried to a
		// not-ready hand-off (vision A3), never a clean one.
		wf.On(-1, suiteDone.To(handoffCheck, "suite evidence missing or invalid: hand off not ready").Optional().
			With(suiteUnrecorded.Inc(), finishSuiteLine("not verified: the suite's evidence is missing or invalid"))),
	).Otherwise(suiteDone.To(exit.Check, "suite-failed: on to the menu, reported").With(finishSuiteLine("red: the suite failed when re-run at finish"))))

	pending.Retry(wf.Retry[RootPendingLine](wf.Const(1), pending.To(stall.Cmd, "RootPendingLine failed x1")).
		OnClass(wf.Unavailable, pending.To(stall.Cmd, "findings ledger unavailable: stalled, the root stays open")))
	pendingNext := pending.To(scope, "root pending").Optional().With(rootLine("{rootPendingLine}"))
	pending.Then(pendingNext)

	stalled := stall.To(tStalled, "stalled-recorded")
	stall.Route(wf.On(StatusOK, stalled), wf.On(StatusBadInput, stalled))

	// ------------------------------------------------ upstream-feedback hook
	// Outermost run only (D5 U1: only the outermost super-* invocation runs
	// feedback analysis). Outermost is an input field, not an option, so the
	// branch is a Cases table over a bool Enum, not an Edge.When guard. An
	// autonomous run parks the draft through the policy-answerable gate; no
	// gh write happens without the gate's approval (D5 U5).
	scope.RouteCases(wf.Cases[FeedbackScope, bool](func(outermost bool) bool { return outermost }, scopeEnum,
		wf.On(true, scope.To(feedbackFacts, "outermost")),
		wf.On(false, scope.To(handoffCheck, "nested: skip feedback")),
	))
	// The analyst's prompt is its whole window: run.md's text and the text of
	// each source file in {records} are bound in, the absent value for a file
	// that is missing.
	factsNext := feedbackFacts.To(feedback, "run.md read")
	feedbackFacts.Then(factsNext)
	feedbackFacts.Retry(wf.Retry[FeedbackFacts](wf.Const(1), feedbackFacts.To(handoffCheck, "feedback-skipped")))
	feedback.Spec(
		tieredPromptFile(stateOf(d, "UpstreamFeedback"), SkillPrompt("upstream-feedback/analyst-prompt.md"), wf.ChildInput(),
			wf.Bound("VERSION", "{skillVersion}"), wf.Bound("RUN_MD", "{runMdText}"),
			wf.Bound("FRICTION_LOG", "{friction}"), wf.Bound("LEDGER", "{ledger}"), wf.Bound("DETECTOR_LINES", "{absent}"),
			wf.Bound("ROAST_LINES", "{roastLines}"), wf.Bound("GRAPH_SUMMARY", "{graph}"), wf.Bound("RUN_METRICS", "{metrics}"),
			wf.Bound("MISSING_SOURCES", "{missingSources}")),
		// feedback never blocks the finish: exhausted attempts skip it.
		wf.Retry[UpstreamFeedback](wf.Const(2), feedback.To(handoffCheck, "feedback-skipped")).
			OnClass(wf.Blocked, feedback.To(handoffCheck, "feedback blocked: skipped")),
	)
	drafted := feedback.To(gate, "drafted")
	feedback.Then(drafted)

	gate.EquivalentAnswers("Parking and skipping both retain the draft without filing it and continue to the finish menu; the recorded answer preserves the choice.").Answers(
		wf.On(FeedbackFile, gate.To(handoffCheck, "file").Optional().With(
			gh.IssueCreate(wf.KeyOf("upstream-feedback", "{runTag}"), "{upstream-repo}", "{draft-title}", "{draft-body}"))),
		wf.On(FeedbackPark, gate.To(handoffCheck, "park")),
		wf.On(FeedbackSkip, gate.To(handoffCheck, "skip")),
	)
	d.SetPolicy(wf.Policy(
		wf.PolicyAnswer(gate, FeedbackPark, wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true)).Park("upstream-feedback draft parked"),
		exit.Policy,
	))

	// ------------------------------------------------ the reserved menu
	// The base merge is human-owned (invariant 4): Menu is Reserved, so lint
	// rejects any policy rule for it and autonomy parks the run here.
	menu.Answers(
		wf.On(MenuCoordinator, menu.To(coordinatorCheck, "coordinator")),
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
	handoffCheck.Retry(wf.Retry[HandOffCheck](wf.Const(1), handoffCheckUnreadable).
		OnClass(wf.Blocked, handoffCheck.To(menu, "report.md not rewritten: the menu")))
	handoffCheck.Route(func(p handoffPlan, _ wf.Ctx) wf.Edge[HandOffCheck] {
		switch {
		case p.Send && RunOutcomeOf(p.Status) == wf.Stalled:
			return checkStall
		case p.Send:
			return checkSend
		}
		if p.ReportLines != "" {
			return checkMenu.With(syncReportStatus()) // not ready at the finish gate: report.md says so
		}
		return checkMenu
	}, checkSend, checkStall, checkMenu, checkMenu.With(syncReportStatus()))
	againSend := coordinatorCheck.To(handOff, "coordinator recorded: hand off").With(syncReportStatus())
	againKeep := coordinatorCheck.To(keep, "no coordinator recorded: keep the branch").Optional().With(handoffLine(handoffResumeLine))
	coordinatorCheckUnreadable := coordinatorCheck.To(menu, "status unreadable: the menu")
	againStall := coordinatorCheck.To(stall.Cmd, "status stalled at the hand-off: stall").Ends(endsStalled)
	// report.md's rewrite failing stops the hand-off: the menu, as when it
	// cannot go.
	coordinatorCheck.Retry(wf.Retry[CoordinatorCheck](wf.Const(1), coordinatorCheckUnreadable).
		OnClass(wf.Blocked, coordinatorCheck.To(menu, "report.md not rewritten: the menu")))
	coordinatorCheck.Route(func(p handoffPlan, _ wf.Ctx) wf.Edge[CoordinatorCheck] {
		switch {
		case p.Send && RunOutcomeOf(p.Status) == wf.Stalled:
			return againStall
		case p.Send:
			return againSend
		}
		if p.ReportLines != "" {
			return againKeep.With(syncReportStatus())
		}
		return againKeep
	}, againSend, againStall, againKeep, againKeep.With(syncReportStatus()))
	// Delivered means the handoff command exited 0; anything else shows the
	// menu with the failure in run.md's handoff line. Never a merge or a push.
	sent := handOff.To(handedOff, "handed off: the coordinator lands it").Optional().With(handoffLine("sent to {coordinator}"))
	notSent := handOff.To(menu, "hand-off failed: the menu").Optional()
	handOff.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[HandOff] {
		if r.Exit == 0 {
			return sent
		}
		return notSent.With(handoffLine(handoffFailure(r)))
	}, sent, notSent)
	handOff.Retry(wf.Retry[HandOff](wf.Const(1), handOff.To(menu, "hand-off command could not run: the menu").Optional().With(handoffLine("failed: the handoff command could not run"))).
		OnClass(wf.Blocked, handOff.To(menu, "hand-off blocked: the menu")))
	handedOffEdge := handedOff.To(disp, "handed-off").Optional()
	handedOff.Then(handedOffEdge)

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
		wf.Outside(git.MergeInto(wf.KeyOf("finish-merge", "{branch}"), "{repo}", "{branch}", "{base}", true)))
	merge.Then(mergeEdge)
	// The landing computes swallow an unreadable tip (the root then stays
	// open); a compute that still fails stalls before anything lands.
	merge.Retry(wf.Retry[Merge](wf.Const(1), merge.To(tStalled, "Merge failed x1")).
		OnClass(wf.Unavailable, merge.To(tStalled, "landing tip unavailable: stalled")).
		OnClass(wf.Blocked, merge.To(tStalled, "merge failed: stalled")))
	// gh has no PR-create constructor; the command is a keyed shell effect
	// (re-running a created PR fails harmlessly). 6.8's Option 2 pushes the
	// branch first (`gh pr create` refuses an unpushed one); a failed push skips
	// the create and the finish stalls. A PR keeps worktree and branch.
	prEdge := openPR.To(disp, "pr-opened").With(
		wf.Outside(shell.Effect(wf.KeyOf("finish-push", "{branch}"),
			shell.Run("git", "push", "-u", "origin", "{branch}").In("{workdir}"))),
		wf.Outside(shell.Effect(wf.KeyOf("finish-pr", "{branch}"),
			shell.Run("gh", "pr", "create", "--head", "{branch}", "--base", "{base}", "--fill").In("{workdir}"))))
	openPR.Then(prEdge)
	openPR.Retry(wf.Retry[OpenPR](wf.Const(1), openPR.To(tStalled, "OpenPR failed x1")).
		OnClass(wf.Unavailable, openPR.To(tStalled, "landing tip unavailable: stalled")).
		OnClass(wf.Blocked, openPR.To(tStalled, "push or PR create failed: stalled")))
	keepEdge := keep.To(disp, "kept").Optional()
	keep.Then(keepEdge)

	// Discard is two decisions: the menu answer, then the typed word. Anything
	// but the exact word goes back to the menu.
	confirm.Answers(
		wf.On(ConfirmTyped, confirm.To(discard, "typed-discard")),
		wf.On(ConfirmOther, confirm.To(menu, "not-confirmed")),
	)
	discardEdge := discard.To(stop.Cmd, "discard")
	discard.Then(discardEdge)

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
	disp.RouteCases(wf.Cases[Disposition, FinishOutcome](func(o FinishOutcome) FinishOutcome { return o }, outcomeEnum,
		wf.On(FinishMergedOutcome, disp.To(root, "acceptance")),
		wf.On(FinishPROutcome, disp.To(root, "acceptance")),
		wf.On(FinishKeptOutcome, disp.To(root, "acceptance")),
		wf.On(FinishHandedOffOutcome, disp.To(root, "acceptance: the coordinator lands it")),
		wf.On(FinishDiscardedOutcome, disp.To(root, "discarded: root stays open")),
		wf.On(FinishStalledOutcome, disp.To(clear.Cmd, "stalled: no root close")),
	))

	// The root closes only when ready and accepted (RootGateOf); otherwise it
	// stays open and run.md's root line names every failing condition. An
	// unreadable close-eligible keeps it open (fail closed).
	closeRoot := root.To(clear.Cmd, "close-root").With(
		bd.Close(wf.KeyOf("close-root", "{epic}"), "{epic}", "ready and accepted"), rootLine("{rootLine}"))
	keepOpen := root.To(clear.Cmd, "keep-root-open").Optional().With(rootLine("{rootLine}"))
	root.Route(func(g RootGate, _ wf.Ctx) wf.Edge[RootAcceptance] {
		if g.Close {
			return closeRoot
		}
		return keepOpen
	}, closeRoot, keepOpen)
	root.Retry(wf.Retry[RootAcceptance](wf.Const(1), root.To(clear.Cmd, "root facts unavailable: keep-root-open").Optional().
		With(rootLine(rootUnreadableLine))).
		OnClass(wf.Blocked, root.To(tStalled, "root close failed: stalled").Ends(endsTrackerUnrepaired)))
	cleared := clear.To(conclude, "marker-cleared")
	clear.Route(wf.On(MarkerOK, cleared))

	conclude.RouteCases(wf.Cases[Conclude, FinishOutcome](func(o FinishOutcome) FinishOutcome { return o }, outcomeEnum,
		wf.On(FinishMergedOutcome, conclude.To(tMerged, "merged").Optional()),
		wf.On(FinishPROutcome, conclude.To(tPR, "pr")),
		wf.On(FinishKeptOutcome, conclude.To(tKept, "kept").Optional()),
		wf.On(FinishHandedOffOutcome, conclude.To(tHandedOff, "handed off").Optional()),
		wf.On(FinishDiscardedOutcome, conclude.To(tDiscarded, "discarded").Optional()),
		wf.On(FinishStalledOutcome, conclude.To(tStalled, "stalled").Ends(endsStalled)),
	))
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

// landOut is a landing disposition's outcome and, when the caller requires the
// landed tip, the branch tip it landed.
type landOut struct {
	Outcome FinishOutcome `json:"outcome"`
	Tip     string        `json:"tip,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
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
	Send        bool   `json:"send"`
	Coordinator string `json:"handoffCoordinator"`
	Command     string `json:"handoffCommand"`
	Message     string `json:"handoffMessage"`
	Why         string `json:"handoffWhy"`
	Failure     string `json:"handoffFailure"`
	Source      string `json:"handoffSource"` // run.md's coordinator line: the coordinatorSource param, or the legacy line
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
	return shell.Effect(wf.KeyOf("report-status-sync", "{slug}", "{run}"),
		shell.Run("bash", "-c", reportStatusSyncScript, "report-status-sync", inRecords(ReportPath)).WithStdin("{handoffReportLines}").In("{workdir}"))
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
	return setRunFieldText(wf.KeyOf("run-field", "{slug}", "handoff", value), "handoff", value)
}
