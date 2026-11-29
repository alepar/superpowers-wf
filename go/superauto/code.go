package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// super-code coordinator (lane A §3 S3 and S5.5; dossier D4; Workflow path of
// §4). Replaces the sw-95n.19 stub in place: Code, CodeInput, CodeResult, the
// outcome Enum and the five terminal markers keep the names contracts.go gives
// them.
//
// Shape: a round loop (CloseReady, ReadyProbe, Round, RoundEnd) over the epic's
// ready beads, where Round is a Map whose child is the per-task loop
// (taskChild: Implement, Review, Fix, Merge, Close, Blocker, Triage). Values
// that only exist at run time (epic id, task id, branch, head) appear in
// argv, keys and effect arguments as {placeholders} the executor binds from
// the Param, the Map item and the journal; nothing here runs at lint or
// render time.
//
// Standalone runs own their acceptance; super-auto passes RootAcceptance:
// "caller" and owns its report-status gate and root close. CloseInTreeEpics
// runs with --exclude-root on
// every helper pass for the same reason. Ready-drained is reported as
// CodeDrained only after Finish (sweep unless DeferSweep, final review); an
// empty ready set is never by itself a completion claim.

// TaskItem is one ready bead the Map fans out over.
type TaskItem struct {
	ID string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
}

// TaskStatus is how one task's child instance ended.
type TaskStatus string

// The task statuses.
const (
	TaskMergedStatus              TaskStatus = "merged"
	TaskAlreadyMergedStatus       TaskStatus = "already-merged"
	TaskBlockedStatus             TaskStatus = "blocked"
	TaskRequirementConflictStatus TaskStatus = "requirement-conflict"
	TaskQuarantinedStatus         TaskStatus = "quarantined"
	// TaskClosedElsewhereStatus is a task whose bead was closed outside the
	// run (another agent, a human) and whose accepted head was already on the
	// integration branch: done without this run's merge. A close whose work is
	// not integrated is never counted done: a person decides (ClosedUnmerged).
	TaskClosedElsewhereStatus TaskStatus = "closed-elsewhere"
)

// TaskStatuses lists every TaskStatus.
var TaskStatuses = []TaskStatus{TaskMergedStatus, TaskAlreadyMergedStatus, TaskBlockedStatus, TaskQuarantinedStatus, TaskClosedElsewhereStatus, TaskRequirementConflictStatus}

// TaskResult is the typed result of one task instance, keyed by TaskItem.ID in
// the Map's join result.
type TaskResult struct {
	Status TaskStatus        `json:"status"`
	Head   string            `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	Base   string            `json:"base,omitempty"`
	Review TaskLandingReview `json:"review,omitzero"`
	// Fix findings travel in the existing Disputes field so old task
	// results can be adopted. Each record can identify unfinished work.
	Disputes            []codeDispute        `json:"disputes,omitempty"`
	RequirementConflict *requirementConflict `json:"requirementConflict,omitempty"`
}

// codeRound is how a super-code round ended (the stop-reason computation).
type codeRound string

const (
	roundProgress   codeRound = "progress"    // at least one task landed or closed: next round
	roundDrained    codeRound = "drained"     // ready set empty and no open work: Finish
	roundBlocked    codeRound = "blocked"     // open work remains, none ready, all blocked or quarantined
	roundNoProgress codeRound = "no-progress" // ready work existed, nothing settled, no null swallowed: stalled
	roundBudget     codeRound = "budget"      // run budget stop (turns, tokens, wall clock)
	roundNullRetry  codeRound = "null-retry"  // no progress while swallowing a null: one more round (bounded)
	roundNullOutage codeRound = "null-outage" // the third such round, most of its dispatches null: outage
	// roundPartial is a blocked round after at least one task landed: the run
	// parks what is left and carries on to Finish (fix-loop-depth.md §7).
	roundPartial             codeRound = "partial"
	roundRequirementConflict codeRound = "requirement-conflict"
)

// externalChangeAnswer is a person's answer to tasks changed outside the run.
type externalChangeAnswer string

const (
	externalLeave     externalChangeAnswer = "leave"
	externalReopenAns externalChangeAnswer = "reopen"
)

var codeRounds = []codeRound{roundProgress, roundDrained, roundBlocked, roundNoProgress, roundBudget, roundNullRetry, roundNullOutage, roundPartial, roundRequirementConflict}

// nullRetryRounds is the bounded null-retry of coordinator-workflow.md: a
// round with no forward progress that swallowed a null is retried up to two
// consecutive times; the next such round stops the run.
const nullRetryRounds = 2

// isNull reports whether a settled task instance is a swallowed null: a
// dispatch that died (Unavailable), a halted child (Blocked) or an abandoned
// attempt (no status). A blocked or quarantined status is a settled task, not
// a null, whatever class it settled with. A round whose join carries a
// SourceError (the task source read failed) counts as one null as well.
func isNull(in wf.Instance[TaskResult]) bool {
	if in.Class == wf.Unavailable {
		return true
	}
	if in.Result.Status == TaskBlockedStatus || in.Result.Status == TaskQuarantinedStatus {
		return false
	}
	return in.Class == wf.Blocked || in.Result.Status == ""
}

// reduceRound is RoundEnd's stop-reason computation over one round's join
// result, under the 6.8 rules. rootEligible reports bd epic close-eligible for
// the root (no open work left in the tree); nullRounds is the count of
// consecutive null-swallowing no-progress rounds so far (zeroed by progress).
// Order: a budget-stopped instance means the executor's run budget ended the
// round (budget); any merged or already-merged task is progress; an empty
// round is drained when nothing is open and blocked otherwise. Without
// progress, a round that swallowed a null retries while nullRounds is below
// two, and the round after that stops as outage when more than half of the
// round's dispatches were null, else as no-progress; a round of only blocked,
// quarantined or Refused tasks is blocked; any other round without a null
// (a lease expiry, say) is no-progress and stalls at once.
func reduceRound(j wf.MapResult[string, TaskResult], rootEligible bool, nullRounds int) codeRound {
	allStuck, progress, nulls := true, false, 0
	conflict := false
	for _, in := range j.Items {
		if in.BudgetStopped {
			return roundBudget
		}
		if in.Class == wf.Refused {
			continue
		}
		if isNull(in) {
			nulls++
		}
		switch in.Result.Status {
		case TaskMergedStatus, TaskAlreadyMergedStatus, TaskClosedElsewhereStatus:
			progress = true
		case TaskBlockedStatus, TaskQuarantinedStatus:
		case TaskRequirementConflictStatus:
			conflict = in.Result.RequirementConflict != nil || conflict
		default:
			allStuck = false
		}
	}
	if j.SourceError != "" && !progress {
		// The source read failed (a bd hiccup): the round saw nothing, which
		// is a swallowed null, never an empty or blocked tree.
		nulls++
		allStuck = false
	}
	switch {
	case conflict:
		return roundRequirementConflict
	case progress:
		return roundProgress
	case len(j.Items) == 0 && j.SourceError == "" && rootEligible:
		return roundDrained
	case nulls > 0 && nullRounds < nullRetryRounds:
		return roundNullRetry
	case nulls > 0 && 2*nulls > len(j.Items):
		return roundNullOutage
	case nulls == 0 && allStuck:
		return roundBlocked
	}
	return roundNoProgress
}

// ParkedOnlyCheck is the state between a RefixPlan that would stop blocked
// after a launch that dispatched nothing, and that stop: it tells work held
// on a blocker from work the run itself parked. It is declared at package
// level: Code's local state types are numbered in declaration order, and a
// new local one would renumber the recorded names of those after it.
type ParkedOnlyCheck struct{}

// onlyParkedWorkLeft reports whether what is left under the epic waits on
// no blocker: at least one work task is deferred and recorded as parked in
// parked.json, and no work task is left open and unassigned (or in bd's
// blocked status). After a launch that dispatched nothing, an open,
// unassigned task is one a blocker holds, and the blocked stop is its. A
// task someone else holds or deferred is neither the run's to move nor on a
// blocker: the set-aside leaves such a child of its level as it is and names
// it in the gap.
func onlyParkedWorkLeft(tree []treeRow, parked []ParkedEntry) bool {
	byRun := map[string]bool{}
	for _, e := range parked {
		if e.Parked {
			byRun[e.ID] = true
		}
	}
	left := 0
	for _, r := range tree {
		switch {
		case !workTask(r) || r.Status == "closed":
		case r.Status == "deferred" && byRun[r.ID]:
			left++
		case r.Status == "deferred", r.Status == "in_progress", r.Assignee != "" && r.Status == "open":
		default:
			return false
		}
	}
	return left > 0
}

// codeRoundOut is RoundEnd's output: the round's stop reason and the task
// tallies accumulated over the launch's rounds (the codeBuckets ledger facts).
type codeRoundOut struct {
	Snapshot        string `json:"snapshot"`
	ProgressRecords string `json:"progressRecords"`
	// Progress and ProgressInput are the snapshot's progress records
	// (codeSnapshot).
	Progress      progressSnapshot `json:"progress"`
	ProgressInput string           `json:"progressInput"`
	// Buckets is the snapshot's bucket facts for the run record
	// (codeSnapshot.Buckets); empty in a round journaled before sw-y7pu 6c.
	Buckets     string `json:"buckets"`
	SnapshotKey string `json:"snapshotKey" pattern:"^[A-Za-z0-9][A-Za-z0-9._:/-]*$"`
	Evidence    string `json:"evidence"`
	// LedgerRound and LedgerWrite are the round's task-fix dispute write:
	// the ledger with this round's fix findings merged (base64), empty when none.
	LedgerRound  int       `json:"ledgerRound"`
	LedgerWrite  string    `json:"ledgerWrite"`
	Round        codeRound `json:"round"`
	Closed       int       `json:"closed"`
	Blocked      int       `json:"blocked"`
	Deferred     int       `json:"deferred"`
	Completed    []string  `json:"completed"`
	Escalated    []string  `json:"escalated"`
	PendingRetry []string  `json:"pendingRetry"`
	Parked       []string  `json:"parked"`

	Landings []TaskLanding `json:"landings,omitempty"`
}

// mergeTaskDisputes records the findings left by each task's Fix in task ID
// order. The task review has no typed severity. A dispute needs a decision;
// a valid unfinished finding stays open and carries the accepted fix attempt.
func mergeTaskDisputes(l Ledger, round int, j wf.MapResult[string, TaskResult]) (Ledger, bool) {
	ids := make([]string, 0, len(j.Items))
	for id := range j.Items {
		ids = append(ids, id)
	}
	slices.Sort(ids)
	var found []Finding
	reports := map[string]codeDispute{}
	changed := false
	for _, id := range ids {
		result := j.Items[id].Result
		for _, report := range result.Disputes {
			if updated, ok := l.recordUnlandedDispute(report); ok {
				l, changed = updated, true
				continue
			}
			// Keep later reviewer evidence on the adjudicated entry. The
			// same task cannot resubmit its claim for a judge or fix attempt.
			if prior, ok := l.adjudicatedTaskDispute(id, report.Finding); ok {
				if e, revised := retainDisputeReview(prior, report); revised {
					l, changed = l.Update(e), true
				}
				continue
			}
			// A task that could not land already has its blocker route.
			if report.Unfinished && (result.Status == TaskBlockedStatus || result.Status == TaskQuarantinedStatus) {
				continue
			}
			severity := "Should-fix"
			if !report.Unfinished {
				severity = reviewedDisputeSeverity(report.ReviewReason, report.Finding)
			}
			f := DisputeInput(id, report.Finding, severity)
			if _, alreadyReported := reports[f.ID]; alreadyReported {
				continue
			}
			found = append(found, f)
			reports[f.ID] = report
		}
	}
	if len(found) == 0 {
		return l, changed
	}
	l = l.Merge(SourceTaskFix, round, found)
	for _, f := range found {
		report := reports[f.ID]
		reason := strings.TrimSpace(report.Reason)
		if report.Unfinished {
			l = l.attempt(string(SourceTaskFix), []string{f.ID}, reason)
			continue
		}
		if e, ok := l.Entry(f.ID); ok {
			if esc, err := Escalate(e, fixerDisputeCause+": "+reason); err == nil {
				esc.ReviewReason = report.ReviewReason
				l = l.Update(esc)
			}
		}
	}
	return l, true
}

// tallyRound replaces each observed task's previous state. Counts describe
// unique tasks, including retries that later settle, rather than attempts.
// Landings carry the latest accepted merge per task across rounds.
func tallyRound(prev codeRoundOut, j wf.MapResult[string, TaskResult], r codeRound) codeRoundOut {
	states := map[string]TaskStatus{}
	landings := make(map[string]TaskLanding, len(prev.Landings))
	for _, landed := range prev.Landings {
		landings[landed.ID] = landed
	}
	for _, ids := range []struct {
		ids    []string
		status TaskStatus
	}{
		{prev.Completed, TaskMergedStatus}, {prev.Escalated, TaskBlockedStatus},
		{prev.Parked, TaskQuarantinedStatus}, {prev.PendingRetry, ""},
	} {
		for _, id := range ids.ids {
			states[id] = ids.status
		}
	}
	for id, in := range j.Items {
		task := in.Result
		status := task.Status
		if in.BudgetStopped {
			status = ""
		}
		states[id] = status
		// Legacy results without a base and verification-only tasks yield no diff.
		if status == TaskMergedStatus && task.Base != task.Head && isCommitID(task.Base) && isCommitID(task.Head) {
			landings[id] = TaskLanding{ID: id, Base: task.Base, Head: task.Head, Review: task.Review}
		}
	}
	out := codeRoundOut{Round: r, Completed: []string{}, Escalated: []string{}, PendingRetry: []string{}, Parked: []string{}}
	for _, landed := range landings {
		out.Landings = append(out.Landings, landed)
	}
	slices.SortFunc(out.Landings, func(a, b TaskLanding) int { return strings.Compare(a.ID, b.ID) })
	for id, status := range states {
		switch status {
		case TaskMergedStatus, TaskAlreadyMergedStatus, TaskClosedElsewhereStatus:
			out.Completed = append(out.Completed, id)
		case TaskBlockedStatus:
			out.Escalated = append(out.Escalated, id)
		case TaskQuarantinedStatus:
			out.Parked = append(out.Parked, id)
		default:
			out.PendingRetry = append(out.PendingRetry, id)
		}
	}
	slices.Sort(out.Completed)
	slices.Sort(out.Escalated)
	slices.Sort(out.PendingRetry)
	slices.Sort(out.Parked)
	out.Closed = len(out.Completed)
	out.Blocked = len(out.Escalated) + len(out.Parked)
	out.Deferred = len(out.PendingRetry)
	return out
}

// codeRootState is the root bead's state after the helper closure pass.
type codeRootState string

const (
	rootClosed codeRootState = "closed"
	rootOpen   codeRootState = "open"
)

type (
	codeLaunchOut struct{}
	codeSweepOut  struct { // the `sweep @ <sha>` ledger line
		Tip         string            `json:"tip" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$" maxlen:"2000" description:"The full SHA of the integration branch tip you measured, recorded with git rev-parse HEAD before running the command."`
		Line        string            `json:"line" maxlen:"2000" description:"The one-line sweep result for that tip (counts, or PASS or FAIL with a detail, and the command), or MEASUREMENT INVALID: <cause>, on a single physical line."`
		Measurement *SuiteMeasurement `json:"measurement,omitempty" description:"Filled by the workflow from its own suite run; leave it out. The sweep-measurement check refuses a submission that sets it."`
	}
	// codeReviewOut is ReviewShape's output, all derived by Go from the
	// agent's FinalReview: the archived markdown's path, its verdict line
	// (the findings gate alone) and the review without excluded findings.
	// Review.Ready is never the agent's: standalone runs fill it by Readiness
	// in StandaloneAcceptance, caller runs by the caller's Readiness.
	codeReviewOut struct {
		Path    string      `json:"path"`
		Verdict string      `json:"verdict"`
		Review  FinalReview `json:"review"`
	}
	codePlan struct {
		Sweep bool `json:"sweep"`
	}
)

// codeObligations maps each row of lane A §4 (Workflow path vs fallback) to the
// state or API element that expresses it, or to "comment: <why>" when the row
// is prose on both paths and nothing in a definition can carry it. The keys are
// the row names verbatim; TestCodeObligationsCovered pins them.
var codeObligations = map[string]string{
	"Mechanism selection":                                                              "comment: prose on both paths; every agent instruction is a subagent spawn, and the coordinator's own limit, passed as n to wf next, is the concurrency window",
	"Pre-flight, permission probe, script copy":                                        "Preflight (ContextPreflight) + Launch (RunMarkerRegister); script copy is comment: the run binds {assets} in Script.Argv, no definition step copies files",
	"Round loop, stopReason, no-progress bound":                                        "RoundEnd + progressRounds / nullRounds counters (nullRounds scoped to progressRounds): a no-progress round with a swallowed null retries up to twice (consecutive), the third stops as outage or stalled; a no-progress round without a null stalls at once (6.8 bounded null-retry)",
	"Concurrency window, hot-file cap":                                                 "Round Map: Requery over bd ready with no Parallel cap; the window is the coordinator's own limit (the n it passes to wf next). Beads declare no write set, so overlapping files are not predicted: a conflicting merge takes the task's one Rebase pass (Merge -> Rebase), a second conflict goes to Blocker",
	"Single-flight merge, merge priority":                                              "task Merge: wf.Hold(merge, mergeLock) with mergeLock = d.Lock(\"merge\", wf.LockRunKey); the keyed git.Merge rides on the one edge into Merge (MergeGuard, which Review CLEAN, Fix and Rebase rebased all pass) and runs under that lock per wf.Hold's rule (lint hold-effect-outside), then Merge's containment check runs under the same lock; merge priority is comment: ready order from ReadyProbe, nothing reorders it here",
	"Result schemas, typed null semantics":                                             "typed Agent outputs + Enum-checked Cases tables; null reply is wf.Unavailable via Retry.OnClassBackoff (ReadyProbe)",
	"INVALID→retry once→BLOCKED; RESOLVE once":                                         "task Review (review-valid check refuses INVALID, Retry(Const(2)) exhausted) → Blocker; Triage MaxVisits(Const(1)) bounds RESOLVE",
	"Merge evidence fail-closed":                                                       "task Merge: exit 0 AND `merge-base --is-ancestor` evidence, else not merged: the first miss takes Rebase (once per pass) and the merge is retried at the new head, the second goes to Blocker; a failed git.merge aborts in the runtime, so the MERGE_HEAD claim is comment: a finished or aborted merge leaves no MERGE_HEAD and containment is the checkable evidence",
	"Ledger line formats, Recovery records":                                            "LedgerRead (LedgerDigest) and the sweepOut Line; line formats themselves are comment: written by agents under the CodeLedger artifact, not by the definition",
	"Edge adds, oversized split routing":                                               "comment: agent-executed bd dep writes and SplitOversized/ReviewBead are prompt-side in the Implement agent; the ReviewBead and SplitOversized contracts exist in scripts.go for the caller",
	"Background edge audit":                                                            "comment: Workflow path only and absent in the fallback; a background observer, not a state",
	"Ready scoping, epic closure, already-merged, cleanup":                             "ReadyProbe (ReadyInTree), CloseReady (CloseInTreeEpics --exclude-root), task Implement ALREADY_MERGED case; cleanup is RemoveTaskWorktree/StopRunProcesses run by the finish sub-definition and per-task agents",
	"Write fence, no `git stash`, blocker-bead shape":                                  "comment: write fence and no-stash are prompt text only; blocker-bead shape is typed in bd.Issue on Blocker",
	"Relaunch/backoff, keepalive, slowness watch, run-profile, friction, marker clear": "comment: session prose (relaunch on budget/outage stops is super-auto's CodeBudget/CodeOutage routing, not this definition)",
	"All super-auto routing in §3":                                                     "comment: lives in the top-level super-auto definition; this sub-definition only exposes its five terminals",
}

// Code is the super-code sub-definition (lane A S3, S5.5).
func Code() wf.Child[CodeInput, CodeResult] { return buildCode(false) }

func buildCode(requireObligation bool) wf.Child[CodeInput, CodeResult] {
	return buildCodeWithRedesign(requireObligation, Redesign())
}

func buildCodeWithRedesign(requireObligation bool, redesign wf.Child[RedesignInput, RedesignResult], scopeMode ...bool) wf.Child[CodeInput, CodeResult] {
	scopeReviewEnabled := len(scopeMode) > 0 && scopeMode[0]
	d := wf.New("super-code")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	wf.NewEnum(d, "final-review-severity", reviewSeverities...).
		Describe(SeverityBlocking, "Must be fixed before the branch lands. An undelivered requirement-baseline promise is Blocking.").
		Describe(SeverityShouldFix, "Must be fixed before the branch lands.").
		Describe(SeverityNit, "A minor issue that is deferred, not fixed before landing.").
		Describe(SeverityFYI, "Information only; deferred, not fixed before landing.")
	suite := d.Param(SuiteParam)
	build := d.Param(BuildParam)
	// The finish smoke runs under the super binary's containment verb.
	d.Param(measurementExecutableParam)
	rounds := wf.NewEnum(d, "round-verdict", codeRounds...)
	roots := wf.NewEnum(d, "root-state", rootClosed, rootOpen)
	// progressRounds rises on every progress edge; nullRounds counts the
	// consecutive null-swallowing no-progress rounds and is zeroed with it.
	progressRounds := d.Counter("progressRounds")
	nullRounds := d.Counter("nullRounds", wf.ScopedTo(progressRounds))
	standaloneMeasurementFailures := d.Counter("standaloneMeasurementFailures")
	// roundExits counts RoundEnd exits: the discriminator of the round's ledger write.
	roundExits := d.Counter("roundExits")

	// Marker types are local so the state names (Launch, Finish, ...) do not
	// collide with package-level identifiers of the other sub-definitions.
	type (
		Preflight              struct{}
		LedgerRead             struct{}
		Launch                 struct{}
		CloseReady             struct{}
		RootState              struct{}
		ReadyProbe             struct{}
		Round                  struct{}
		RoundEnd               struct{}
		RoundSnapshotWritten   struct{}
		Finish                 struct{}
		Sweep                  struct{}
		ScopedReviewSource     struct{}
		FinalRev               struct{}
		FinalRevLedger         struct{}
		ReviewShape            struct{}
		StandaloneSuite        struct{}
		StandaloneReviewSource struct{}
		StandaloneAcceptance   struct{}
	)

	type (
		CodePaths       struct{}
		DrainedSnapshot struct{}
		BudgetSnapshot  struct{}
		OutageSnapshot  struct{}
		BlockedSnapshot struct{}
		StalledSnapshot struct{}
		ReviewSnapshot  struct{}
	)
	paths := wf.NewCompute[CodePaths](d, func(c wf.Ctx) (codePaths, error) {
		input := wf.InputOf[CodeInput](c)
		p := input.ProgressPath
		if p == "" {
			p = strings.ReplaceAll(ProgressLedgerPath, "{epic}", input.EpicID)
		}
		return codePaths{ProgressPath: p}, nil
	})
	// Context preflight (warn-only, always exit 0).
	pre := Invoke[Preflight](d, ContextPreflight, "--json")
	ledger := Invoke[LedgerRead](d, LedgerDigest, inRecords("{codeProgressPath}"))
	paths.ThenTo(pre.Cmd, "paths resolved")
	launch := Invoke[Launch](d, RunMarkerRegister,
		"--skill", "super-code", "--worktree", wf.PathTemplate("{worktree}"), "--workspace", wf.PathTemplate("{workspace}"),
		"--run-md", inRecords(RunMDPath), "--epic", "{epic}", "--run-tag", "{runTag}")
	closeReady := Invoke[CloseReady](d, CloseInTreeEpics, "{epic}", "--exclude-root")
	root := wf.NewCompute[RootState](d, func(c wf.Ctx) (codeRootState, error) {
		b, err := wf.Observed(c, bd.Show(wf.InputOf[CodeInput](c).EpicID))
		if err == nil && b.Status == bd.Closed {
			return rootClosed, nil
		}
		return rootOpen, err
	})
	root.Observes(bd.Show("{epic}"))
	probe := Invoke[ReadyProbe](d, ReadyInTree, "{epic}")

	// bd.Ready("{epic}") with each bead projected to its id.
	readyTasks := wf.Observe[[]TaskItem]("bd", "ready", map[string]any{"epic": "{epic}"})
	taskMap := wf.NewMap[Round, TaskItem, string, TaskResult](d,
		wf.FromObservation(readyTasks),
		func(i TaskItem) string { return i.ID },
		buildTask(requireObligation))
	producerHistory := conflictHistoryObservation()
	var roundEnd *wf.Compute[RoundEnd, codeRoundOut]
	roundEnd = wf.NewCompute[RoundEnd](d, func(c wf.Ctx) (codeRoundOut, error) {
		// Reduction of the join result by reduceRound. "No open work" is the
		// bd.epic_close_eligible observation; an unavailable read is an error,
		// never "drained". The tallies add this round to the previous RoundEnd
		// output (the latest computed value), so nothing is read from the world.
		epic := wf.InputOf[CodeInput](c).EpicID
		ids, err := wf.Observed(c, bd.CloseEligible(epic))
		if err != nil {
			return codeRoundOut{}, err
		}
		j := wf.Joined(c, taskMap)
		out := tallyRound(wf.ComputedOf(c, roundEnd), j, reduceRound(j, slices.Contains(ids, epic), c.Count(nullRounds)))
		out = partialRound(out)
		// The one task-fix dispute write of the round: observe the ledger
		// (a malformed one fails the state, never reads as empty), merge every
		// task's fix findings, and hand the rendering to the outgoing edge.
		seen, err := wf.Observed(c, ledgerObservation())
		if err != nil {
			return codeRoundOut{}, err
		}
		led, err := Parse(seen.Stdout)
		if err != nil {
			return codeRoundOut{}, err
		}
		out.LedgerRound = c.Count(roundExits) + 1
		if merged, any := mergeTaskDisputes(led, out.LedgerRound, j); any {
			out.LedgerWrite = base64.StdEncoding.EncodeToString([]byte(merged.Render()))
		}
		snap := snapshotCode(CodeResult{Outcome: CodeOutcome("round"), Counts: codeCounts(out, "round"), ReviewVerdict: "not-run", Sweep: codeSweepLine(wf.InputOf[CodeInput](c), codeSweepOut{})})
		out.Snapshot = snap.Snapshot
		out.ProgressRecords = snap.ProgressRecords
		out.Progress, out.ProgressInput = snap.Progress, snap.ProgressInput
		out.Buckets = snap.Buckets
		out.SnapshotKey = snap.SnapshotKey
		out.Evidence = snap.Evidence
		return out, nil
	})
	roundEnd.Observes(bd.CloseEligible("{epic}"), ledgerObservation(), producerHistory)

	plan := wf.NewCompute[Finish](d, func(c wf.Ctx) (codePlan, error) {
		return codePlan{Sweep: !wf.InputOf[CodeInput](c).DeferSweep}, nil
	})
	sweep := wf.NewAgent[Sweep, codeSweepOut](d).Dispatch(wf.ModelTier(wf.TierStandard), wf.Effort("low"))
	final := wf.NewAgent[FinalRev, FinalReviewSubmission](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.Effort("high"))
	var reviewSource *wf.Compute[ScopedReviewSource, scopedReviewSource]
	reviewHead := git.Head("{worktree}")
	if scopeReviewEnabled {
		reviewBase := git.MergeBase("{worktree}", "{base}", "HEAD")
		reviewSource = wf.NewCompute[ScopedReviewSource](d, func(c wf.Ctx) (scopedReviewSource, error) {
			base, err := wf.Observed(c, reviewBase)
			if err != nil {
				return scopedReviewSource{}, err
			}
			head, err := wf.Observed(c, reviewHead)
			return scopedReviewSource{Base: base, Head: head}, err
		})
		reviewSource.Observes(reviewBase, reviewHead)
	}

	// The stamp observation prints the absolute final-review path on its first
	// line (inRecords resolves {records} at run time) and, once the file exists,
	// its identity.
	stamp := shell.Observe(shell.Run("bash", "-c", codeReviewStampScript, "review-stamp", inRecords(FinalReviewPath)))
	// The agent returns data; Go derives the archive path and verdict and drops
	// findings on excluded paths.
	shape := wf.NewCompute[ReviewShape](d, func(c wf.Ctx) (codeReviewOut, error) {
		review := DropExcludedFindings(wf.OutputOf(c, final).Review())
		// The path is the stamp observation's first line: the absolute
		// final-review path the collect script compares against.
		stamped, err := wf.Observed(c, stamp)
		if err != nil {
			return codeReviewOut{}, err
		}
		if reviewSource != nil {
			head, err := wf.Observed(c, reviewHead)
			if err != nil {
				return codeReviewOut{}, err
			}
			if source := wf.ComputedOf(c, reviewSource); source.Head == "" || source.Head != head {
				return codeReviewOut{}, fmt.Errorf("integrated review source changed")
			}
		}
		return codeReviewOut{
			Path:    wf.PathTemplate(stampedReviewPath(stamped.Stdout)),
			Verdict: verdictText(archiveReview(review)),
			Review:  review,
		}, nil
	})
	shape.Observes(stamp)
	if reviewSource != nil {
		shape.Observes(reviewHead)
	}
	// Standalone suites use the same SuiteStep as caller finish: the measurement
	// is the last line of its own effect result, carried to this run's later
	// steps by the suite receipt. The identity observed now says whether the
	// receipt still describes the tree, before review and again before close.
	measured := SuiteStep[StandaloneSuite](d, SuiteFlags{})
	receiptFile, identityNow := ObserveSuiteReceipt(), ObserveSuiteIdentity()
	deferralsFile := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "deferrals", inRecords(DeferralsPath)).In("{workdir}"))
	standaloneFinishBuild := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "finish-build", inRecords(FinishBuildPath)).In("{workdir}"))
	source := wf.NewCompute[StandaloneReviewSource](d, func(c wf.Ctx) (codeReviewSource, error) {
		// An unreadable receipt or identity is a source that is not valid, never
		// an error that could hide a measurement already produced.
		receipt, receiptErr := wf.Observed(c, receiptFile)
		identity, identityErr := wf.Observed(c, identityNow)
		if receiptErr != nil || identityErr != nil {
			return codeReviewSource{codeSweepOut: codeSweepFacts(SuiteEvidence{Error: "suite evidence unavailable"})}, nil
		}
		evidence := NewSuiteEvidence(receipt, identity)
		out := codeReviewSource{codeSweepOut: codeSweepFacts(evidence)}
		previous, err := wf.Observed(c, stamp)
		if err != nil {
			return out, nil
		}
		out.Previous = previous.Stdout
		in := wf.InputOf[CodeInput](c)
		if evidence.Current.Client.Root != "" {
			out.Identity = evidence.Current
			out.Path = wf.PathTemplate(stampedReviewPath(previous.Stdout))
		}
		out.Valid = c.Count(standaloneMeasurementFailures) == 0 && evidence.Green() && evidence.Measurement.Command == c.Param(suite) && previous.Exit == 0 && !in.DeferSweep
		return out, nil
	})
	source.Observes(receiptFile, identityNow, stamp)
	taskCoverage := taskCoverageRead("{epic}")
	acceptance := wf.NewCompute[StandaloneAcceptance](d, func(c wf.Ctx) (codeAcceptance, error) {
		in := wf.InputOf[CodeInput](c)
		if !standaloneCodeOwner(in.RootAcceptance) || in.DeferSweep {
			return codeAcceptance{}, nil
		}
		receipt, err := wf.Observed(c, receiptFile)
		if err != nil {
			return codeAcceptance{}, err
		}
		current, err := wf.Observed(c, identityNow)
		if err != nil {
			return codeAcceptance{}, err
		}
		deferrals, err := wf.Observed(c, deferralsFile)
		if err != nil {
			return codeAcceptance{}, err
		}
		evidence := NewSuiteEvidence(receipt, current)
		// Readiness is Go's: the agent's review is data, never a verdict. The
		// finish menu follows every standalone review, and no collection step
		// exists, so the collection is complete by construction.
		// The same unfinished-work facts as the super-auto parent's (spw-x5r):
		// a parked work task or a red finish build is not ready.
		parked, err := wf.Observed(c, parkedObs)
		if err != nil {
			return codeAcceptance{}, err
		}
		if parked.Exit != 0 {
			parked.Stdout = "unreadable"
		}
		finishBuildFact, err := wf.Observed(c, standaloneFinishBuild)
		if err != nil {
			return codeAcceptance{}, err
		}
		// A ledger read that fails is not "no gap": the run is not ready,
		// with the reason.
		gaps, gapsErr := wf.Observed(c, promoLedgersObs)
		// The same holds for the findings ledger and its parked findings.
		findings, findingsBad := findingsSource(wf.Observed(c, readinessLedgerObs))
		coverage, coverageBad := readinessCoverage(c, taskCoverage)
		computed := ComputeReadiness(ReadinessSources{Review: wf.ComputedOf(c, shape).Review, Suite: SuiteGreenFrom(evidence), Findings: findings, FindingsUnreadable: findingsBad,
			NoCollection: true, FinishFollows: true, Deferrals: deferrals.Stdout, Parked: parked.Stdout, FinishBuild: finishBuildFact.Stdout, Gaps: gaps.Stdout, GapsUnreadable: gapsUnreadable(gaps, gapsErr),
			Coverage: coverage, CoverageUnreadable: coverageBad})
		out := codeAcceptance{Review: &computed}
		latest, err := wf.Observed(c, stamp)
		if err != nil {
			return codeAcceptance{}, err
		}
		reviewSource := wf.ComputedOf(c, source)
		// Provenance first, then the verdict, then close-eligibility (spec D4).
		if !standaloneProvenance(reviewSource, evidence, latest) {
			out.Case = acceptEvidence
			return out, nil
		}
		if !computed.Ready {
			out.Case = acceptNotReady
			return out, nil
		}
		ids, err := wf.Observed(c, bd.CloseEligible(in.EpicID))
		if err != nil {
			return codeAcceptance{}, err
		}
		if !slices.Contains(ids, in.EpicID) || !acceptStandaloneCode(reviewSource, computed, evidence, latest) {
			out.Case = acceptNotClosable
			return out, nil
		}
		out.Case = acceptAccepted
		return out, nil
	})
	acceptance.Observes(bd.CloseEligible("{epic}"), receiptFile, identityNow, stamp, deferralsFile, parkedObs, standaloneFinishBuild, promoLedgersObs, readinessLedgerObs, reviewCoverageRead, taskCoverage)

	// Terminals follow the path/preflight states; each success requires a durable snapshot.
	// Every yield carries the same facts: the ledger ref and the tallies from
	// RoundEnd, the stop reason, and (when the final review ran) its ref and
	// verdict.
	var resolveConflict *wf.Compute[ResolveRequirementConflict, conflictDecision]
	var conflictHold *wf.Compute[CodeRequirementConflictHold, string]
	result := func(o CodeOutcome) func(wf.Ctx) CodeResult {
		return func(c wf.Ctx) CodeResult {
			tally := wf.ComputedOf(c, roundEnd)
			// A failed close-eligible read must not discard the Map that already
			// settled. Reconciliation is keyed, so repeating the latest join is safe.
			tally = tallyRound(tally, wf.Joined(c, taskMap), tally.Round)
			rev := wf.ComputedOf(c, shape)
			reviewArg, verdict := wf.PathTemplate(rev.Path), rev.Verdict
			var reviewResult *FinalReview
			standalone := standaloneCodeOwner(wf.InputOf[CodeInput](c).RootAcceptance)
			if rev.Path == "" {
				reviewArg, verdict = "none", "not-run"
			} else {
				reviewResult = &rev.Review
				if acc := wf.ComputedOf(c, acceptance); acc.Review != nil {
					reviewResult = acc.Review
					// A standalone run's verdict is its computed readiness; a
					// caller-owned run keeps the archive verdict.
					if standalone {
						verdict = verdictText(*acc.Review)
					}
				}
			}
			input := wf.InputOf[CodeInput](c)
			sweepOut := wf.OutputOf(c, sweep)
			if standaloneCodeOwner(input.RootAcceptance) {
				sweepOut = wf.ComputedOf(c, source).codeSweepOut
			}
			ledgerPath := input.LedgerPath
			if ledgerPath != "" {
				ledgerPath = inRecords(ledgerPath)
			}
			out := CodeResult{
				Outcome:       o,
				Ledger:        wf.Ref[CodeLedger]{Path: ledgerPath},
				Counts:        codeCounts(tally, string(o)),
				Landings:      tally.Landings,
				Sweep:         codeSweepLine(input, sweepOut),
				Measurement:   sweepOut.Measurement,
				Review:        wf.Ref[FinalReview]{Path: rev.Path},
				ReviewResult:  reviewResult,
				ReviewVerdict: verdict,
				ReviewArg:     reviewArg,
				InvocationID:  wf.InputOf[CodeInput](c).InvocationID,
				EpicID:        wf.InputOf[CodeInput](c).EpicID,
			}
			if o == CodeConflictUnresolvedOutcome {
				out.ConflictSummary = describeRequirementConflicts(roundRequirementConflicts(wf.Joined(c, taskMap)))
				if held := wf.ComputedOf(c, conflictHold); held != "" {
					out.ConflictSummary = held
				}

				if resolved := wf.ComputedOf(c, resolveConflict); resolved.Problem != "" {
					out.ConflictSummary += "\n" + resolved.Problem
				}
				if strings.TrimSpace(out.ConflictSummary) == "" {
					out.ConflictSummary = "Verify the pending requirement conflict before issuing affected work."
				}
			}
			return out

		}
	}
	drainedT := wf.NewTerminal[CodeDrained](d, wf.Success)
	wf.Yield(drainedT, result(CodeDrainedOutcome))
	budgetT := wf.NewTerminal[CodeBudget](d, wf.Stopped)
	wf.Yield(budgetT, result(CodeBudgetOutcome))
	outageT := wf.NewTerminal[CodeOutage](d, wf.Stopped)
	wf.Yield(outageT, result(CodeOutageOutcome))
	blockedT := wf.NewTerminal[CodeBlocked](d, wf.Stopped)
	wf.Yield(blockedT, result(CodeBlockedOutcome))
	stalledT := wf.NewTerminal[CodeStalled](d, wf.Stalled)
	wf.Yield(stalledT, result(CodeStalledOutcome))
	conflictT := wf.NewTerminal[CodeConflictUnresolved](d, wf.Stopped)
	wf.Yield(conflictT, result(CodeConflictUnresolvedOutcome))
	conflict := codeSnapshotBefore[RequirementConflictSnapshot](d, conflictT, outageT, result(CodeConflictUnresolvedOutcome))

	drained := codeSnapshotBefore[DrainedSnapshot](d, drainedT, outageT, result(CodeDrainedOutcome))
	budget := codeSnapshotBefore[BudgetSnapshot](d, budgetT, outageT, result(CodeBudgetOutcome))
	outage := codeSnapshotBefore[OutageSnapshot](d, outageT, outageT, result(CodeOutageOutcome))
	blocked := codeSnapshotBefore[BlockedSnapshot](d, blockedT, outageT, result(CodeBlockedOutcome))
	stalled := codeSnapshotBefore[StalledSnapshot](d, stalledT, outageT, result(CodeStalledOutcome))
	var reviewTarget wf.State = final
	if reviewSource != nil {
		reviewSource.ThenTo(final, "integrated review source recorded")
		reviewSource.Retry(wf.Attempts(1, reviewSource.To(blocked, "integrated review source unreadable")).
			OnClass(wf.Unavailable, reviewSource.To(blocked, "integrated review source unavailable")))
		reviewTarget = reviewSource
	}
	beforeReview := codeSnapshotBefore[ReviewSnapshot](d, reviewTarget, outageT, result(CodeOutcome("review")))
	// ExternalRepair opens every round after the first. A task whose bead was
	// claimed or closed outside the workflow leaves bd ready, so the Map never
	// offers it again and the run would end Blocked with the work undone, or
	// drain without it (Code2). Nothing the run can read shows who made such a
	// change, so none is undone automatically: ExternalRecord notes each one
	// under externalChange in run.md, and the ExternalChange gate asks a
	// person, who may reopen them (ExternalReopen); an autonomous run leaves
	// them as they are and parks. A failed tree read, record or reopen stops
	// the run blocked: a repair is never swallowed on the way to drained.
	//
	// These types are declared here, after every local type above: Go numbers
	// local types in declaration order, and the snapshot states' recorded
	// names (BlockedSnapshot·22]) carry those numbers.
	type (
		ExternalRepair struct{}
		ExternalChange struct{}
		ExternalRecord struct{}
		ExternalReopen struct{}
	)
	// Parking (fix-loop-depth.md §7), declared after every type above.
	type (
		ParkGate  struct{}
		ParkTasks struct{}
	)
	// Re-fix (spw-x5r), declared after every type above.
	type RefixPlan struct{}
	repairTree := externalTree()
	repair := wf.NewCompute[ExternalRepair](d, func(c wf.Ctx) (codeRepairOut, error) {
		// Only a round that ran tasks had children that could write the
		// tracker; an empty one leaves nothing to repair.
		last := wf.ComputedOf(c, roundEnd)
		if len(last.PendingRetry) == 0 && len(wf.Joined(c, taskMap).Items) == 0 {
			return externalChanges(nil, nil, nil, c.Count(roundExits)), nil
		}
		seen, err := wf.Observed(c, repairTree)
		if err != nil {
			return codeRepairOut{}, err
		}
		tree, err := parseTree(seen)
		if err != nil {
			return codeRepairOut{}, err
		}
		settled := slices.Concat(last.Completed, last.Escalated, last.Parked)
		return externalChanges(last.PendingRetry, settled, tree, c.Count(roundExits)), nil
	}).Observes(repairTree)
	// The finish build gate (spw-x5r C) sits between the round loop and
	// Finish: a red build goes back to the round with a fix bead.
	producerWait := finishConflictProducers()
	finishBuild, finishBuildReds := wireFinishBuild(d, build, plan, repair, finishProducerReadiness{
		observes:        []wf.Reader{producerWait},
		onRecordFailure: blocked,
		waiting: func(c wf.Ctx, check string) ([]string, error) {
			read, err := wf.Observed(c, producerWait)
			if err != nil {
				return nil, err
			}
			return waitingConflictProducers(read, check)
		},
	})
	externalRecord := wf.NewCommand[ExternalRecord](d, externalRepairArgv("record")...).In("{integrationWorktree}")
	externalReopen := wf.NewCommand[ExternalReopen](d, externalRepairArgv("person")...).In("{integrationWorktree}")
	externalAnswers := wf.NewEnum(d, "external-change", externalLeave, externalReopenAns)
	externalGate := wf.NewGate[ExternalChange, externalChangeAnswer](d,
		"Tasks of this epic were claimed or closed outside the run; run.md lists them under externalChange, with each claim's holder. Nothing shows the run's own children made the change. Leave them as they are, or reopen them so the run offers them again (a claim is released only from the holder listed)?",
		externalAnswers, wf.PolicyAnswerable)
	// Edges. Preflight -> LedgerRead -> Launch -> CloseReady.
	pre.Route(wf.On(PreflightOK, pre.To(ledger.Cmd, "ok")))
	ledger.Route(
		wf.On(DigestOK, ledger.To(launch.Cmd, "ledger read (missing ledger is an observation, not an error)")),
		wf.On(DigestBadInput, ledger.To(blocked, "bad ledger argument").Ends(endsBadInput)),
	)
	conflictHold = wf.NewCompute[CodeRequirementConflictHold](d, func(c wf.Ctx) (string, error) {
		read, err := wf.Observed(c, producerHistory)
		if err != nil {
			return "Requirement conflict history is unavailable. Verify the pending decision before issuing affected work.", nil
		}
		return pendingConflictReason(wf.InputOf[CodeInput](c).EpicID, read), nil
	}).Observes(producerHistory)
	launch.Route(wf.On(MarkerOK, launch.To(conflictHold, "marker registered").Optional().With(launchLedgerEffect())))
	probeOpen := conflictHold.To(closeReady.Cmd, "no pending requirement conflict")
	probeHeld := conflictHold.To(conflict, "requirement conflict holds affected work on re-entry").Ends(endsBlocked)
	historyFault := conflictHold.To(conflict, "pending requirement conflict history could not be verified").Ends(endsEnvironment)
	conflictHold.Retry(wf.Attempts(1, historyFault).
		OnClass(wf.Unavailable, conflictHold.To(conflict, "pending requirement conflict history is unavailable").Ends(endsEnvironment)).
		OnClass(wf.Blocked, conflictHold.To(conflict, "pending requirement conflict history read was blocked").Ends(endsEnvironment)))
	conflictHold.Route(func(hold string, _ wf.Ctx) wf.Edge[CodeRequirementConflictHold] {
		if hold != "" {
			return probeHeld
		}
		return probeOpen
	}, probeOpen, probeHeld)

	// Helper closure pass, then the root check: a closed root ends the run as
	// drained without a sweep (nothing left to sweep).
	// The round loop ends when the ready set drains or a round makes no
	// progress (reduceRound); nullRounds bounds the no-progress retries in
	// between, and a progress round resets it (converge A3).
	wf.Measure(closeReady.Cmd, "(open in-tree tasks, nullRetryRounds - nullRounds), lexicographic: a progress round closes at least one task (reduceRound), a null round raises nullRounds, which reduceRound caps at nullRetryRounds per progress round")
	closeReady.Route(
		wf.On(TreeOK, closeReady.To(root, "closed eligible epics")),
		wf.On(TreeBadInput, closeReady.To(blocked, "unknown epic").Ends(endsBadInput)),
		wf.On(TreeJQUnavailable, closeReady.To(outage, "jq not found on PATH: install jq, then resume").Ends(endsEnvironment)),
	)
	wf.RouteValue(root, roots,
		wf.On(rootClosed, root.To(drained, "root closed")),
		wf.On(rootOpen, root.To(probe.Cmd, "root open")),
	)

	// RootState and RoundEnd read bd through Observed: an unavailable read is
	// the Compute's Unavailable class and takes the ReadyProbe policy below
	// (backoff 30s, 1m, 2m, then the outage stop).
	root.Retry(wf.Attempts(3, root.To(outage, "bd show failed x3")).
		OnClassBackoff(wf.Unavailable, root.To(outage, "bd show unavailable after backoff: pause (outage stop)"),
			30*time.Second, time.Minute, 2*time.Minute))
	roundEnd.Retry(wf.Attempts(3, roundEnd.To(outage, "close-eligible failed x3")).
		OnClassBackoff(wf.Unavailable, roundEnd.To(outage, "close-eligible unavailable after backoff: pause (outage stop)"),
			30*time.Second, time.Minute, 2*time.Minute))

	// Ready query: an unavailable bd reply is retried after 30s, 1m and 2m; a
	// fourth unavailable reply stops as CodeOutage (super-auto relaunches). A
	// failed attempt of any other class consumes the 3-attempt budget, then
	// outage.
	probe.Cmd.Retry(wf.Attempts(3, probe.To(outage, "ready failed x3")).
		OnClassBackoff(wf.Unavailable, probe.To(outage, "ready unavailable after backoff: pause (outage stop)"),
			30*time.Second, time.Minute, 2*time.Minute))
	probe.Route(
		wf.On(TreeOK, probe.To(taskMap, "ready listed")),
		wf.On(TreeBadInput, probe.To(blocked, "unknown epic").Ends(endsBadInput)),
		wf.On(TreeJQUnavailable, probe.To(outage, "jq not found on PATH: install jq, then resume").Ends(endsEnvironment)),
	)

	// One round: a ready-set Map over bd ready. The source is re-read at every
	// hand-out and after every task settles, so tasks unblocked by a merge join
	// the same round and a bead closed elsewhere is withdrawn before its task
	// runs its first unit (the engine keeps a task that has run one); the
	// next round's ExternalRepair reopens one this run's own child changed
	// and surfaces any other. Throughput is the coordinator's own
	// limit, not a cap here.
	// Concurrent instances may conflict at merge, which the task's Rebase route
	// handles; they are leased so a dead instance frees its task.
	// Settled-with-failures still ends the round: failures are task results
	// (blocked, quarantined), not round failures.
	taskMap.
		Lease(45*time.Minute).
		Requery().
		Join(wf.AllSettled(), taskMap.To(roundEnd, "round settled"), taskMap.To(roundEnd, "round settled with failures"))

	// RoundEnd: the stop-reason computation (6.8 bounded null-retry). Progress
	// raises progressRounds, which zeroes nullRounds. A no-progress round that
	// swallowed a null raises nullRounds and goes round again; reduceRound sends
	// the round after two such retries to outage or stalled. A no-progress round
	// with no null stalls at once.
	roundSnapshot := wf.NewCompute[RoundSnapshotWritten](d, func(c wf.Ctx) (codeRound, error) {
		out := wf.ComputedOf(c, roundEnd)
		err := verifyCodeSnapshot(c, codeSnapshot{Snapshot: out.Snapshot, ProgressRecords: out.ProgressRecords, Progress: out.Progress, Buckets: out.Buckets, SnapshotKey: out.SnapshotKey})
		return out.Round, err
	})
	roundSnapshot.Observes(append([]wf.Reader{codeSnapshotRunRead()}, codeSnapshotLedgerRead().readers()...)...)
	roundSnapshot.Retry(wf.Attempts(1, roundSnapshot.To(outageT, "round snapshot verification failed")).OnClass(wf.Unavailable, roundSnapshot.To(outageT, "round snapshot readback unavailable")))
	// A partly blocked Code parks and carries on (fix-loop-depth.md §7): once
	// at least one task landed, a round that leaves only blocked work (each
	// blocked task already had its Blocker and Triage repair attempt) does not
	// stop the run. An autonomous run sets the rest aside; otherwise a person
	// chooses once: set it aside and carry on, or give direction, which stops
	// blocked as before (the direction is applied through Triage on resume).
	// ParkTasks parks every open work task left under the epic, the blocked
	// and quarantined ones (task-blocked, or task-redesign once the re-fix
	// rounds are spent for one with open dependents) and those stranded behind them
	// (task-stranded), with parkBeadEffect, then Code goes to Finish: the code
	// roast runs on what landed and the report says partial.
	parkAnswers := wf.NewEnum(d, "park-rest", parkSetAside, parkDirection)
	parkGate := wf.NewGate[ParkGate, parkAnswer](d,
		"Some of this epic's tasks landed and the rest are blocked or stranded behind blocked ones. "+
			"Set the rest aside (parked: deferred under the epic, listed in the report) and carry on to the code review and finish, or stop so you can give direction? "+
			"To give direction: answer direction and the run stops blocked. Then, for each blocked task, comment your direction on it "+
			"(bd comments add <id> \"direction: ...\") and close its blocker bead (bd dep list <id> names it). "+
			"Resume with the resume command the stopped run prints: .superpowers/bin/super next --state-dir <this run's state dir> shows it, "+
			"in the ended instruction's resume line. The successor run carries the records over and re-dispatches the unblocked tasks; "+
			"each implementer reads bd show and bd comments for its task before it starts, and an amendment there overrides the brief.",
		parkAnswers, wf.PolicyAnswerable)
	parkTree := externalTree()
	// planFrom plans over the tree, each open task's open prerequisites with
	// ownership, and the progress ledger's merges (spw-x5r): every read failure
	// is an error, never a fact.
	planFrom := func(c wf.Ctx, treeObs, factsObs wf.Observation[shell.Result], progressObs progressReads) (codeParkPlan, error) {
		seen, err := wf.Observed(c, treeObs)
		if err != nil {
			return codeParkPlan{}, err
		}
		tree, err := parseTree(seen)
		if err != nil {
			return codeParkPlan{}, err
		}
		facts, err := wf.Observed(c, factsObs)
		if err != nil {
			return codeParkPlan{}, err
		}
		prereqs, err := parsePrereqs(facts)
		if err != nil {
			return codeParkPlan{}, err
		}
		merged, err := mergedTasks(c, progressObs)
		if err != nil {
			return codeParkPlan{}, err
		}
		return planParkingWith(wf.InputOf[CodeInput](c).EpicID, wf.ComputedOf(c, roundEnd), tree, prereqs, merged), nil
	}
	parkFacts, parkProgress := refixFacts(), progressRead()
	parkTasks := wf.NewCompute[ParkTasks](d, func(c wf.Ctx) (codeParkPlan, error) {
		return planFrom(c, parkTree, parkFacts, parkProgress)
	})
	parkTasks.Observes(append([]wf.Reader{parkTree, parkFacts}, parkProgress.readers()...)...)
	parked := parkTasks.To(finishBuild, "the rest parked: carry on to Finish")
	// A task ready since RoundEnd means the round is not done: back to the
	// round (through the external-change check), nothing parked.
	readyAgain := parkTasks.To(repair, "work ready again, or a task to re-fix: back to the round, nothing parked")
	parkTasks.Route(func(o codeParkPlan, c wf.Ctx) wf.Edge[ParkTasks] {
		if !o.parkable() {
			// Ready work, or a task to re-fix (the tree changed since
			// RefixPlan): back to the round, where RefixPlan sees it.
			return readyAgain
		}
		return parked.With(parkTaskEffects(o)...)
	}, readyAgain, parked.With(parkBeadEffect(wf.KeyOf("park", "{kind}", "{id}"), ParkSpec{ID: "{id}", Kind: "{kind}", Step: "ParkTasks", Reason: "{reason}"})))
	parkTasks.Retry(wf.Attempts(3, parkTasks.To(blocked, "tree read failed x3: nothing parked").Ends(endsEnvironment)).
		OnClassBackoff(wf.Unavailable, parkTasks.To(blocked, "tree read unavailable after backoff: nothing parked").Ends(endsEnvironment), 30*time.Second, 2*time.Minute).
		OnClass(wf.Blocked, parkTasks.To(blocked, "parking failed: the rest left as they are").Ends(endsEnvironment)))
	// RefixPlan comes before the ParkGate (spw-x5r): a blocked task with
	// open dependents is not parked while re-fix rounds are left. planParking
	// lists the run's blocked tasks with open dependents in Refix: each goes
	// back to the fix loop (its blocker's cause onto the task as a comment,
	// the blocker closed, a fresh task instance next round: Implement, Review,
	// Triage again), at most RefixRoundCap times; the tasks behind it wait for
	// it. A partial round comes only once nothing independent is left to run,
	// so a re-fix idles nothing. The count is per task (its labels), charged
	// only when it can dispatch. Past the cap the ParkGate parks it as
	// task-redesign, Code finishes what it can and hands off partial, and the
	// report names the task and its cause.
	refixTree, refixFactsObs, refixProgress := externalTree(), refixFacts(), progressRead()
	refixPlan := wf.NewCompute[RefixPlan](d, func(c wf.Ctx) (codeParkPlan, error) {
		return planFrom(c, refixTree, refixFactsObs, refixProgress)
	})
	refixPlan.Observes(append([]wf.Reader{refixTree, refixFactsObs}, refixProgress.readers()...)...)
	toRefix := refixPlan.To(repair, "a blocked task has open dependents: back to the fix loop, nothing parked")
	refixReady := refixPlan.To(repair, "work ready again: back to the round, nothing parked")
	toParkGate := refixPlan.To(parkGate, "nothing to re-fix: set the rest aside?")
	// A blocked fix bead nothing depends on is closed unlanded with its cause
	// (r3-terra): its finding goes back to the fix loop for a re-plan, and the
	// round runs again over what is left. Nothing is parked.
	toUnland := refixPlan.To(repair, "a blocked fix bead with no dependents: closed unlanded, its finding back to the fix loop")
	// A blocked round (nothing landed in this launch) is partial too when the
	// epic has merged work from an earlier launch (the progress ledger's
	// code-merge lines), or when the finish build already went red: a
	// re-entry, or a red build's fix, that blocks parks and hands off. With
	// nothing landed and no red finish build it stops blocked as before.
	nothingLanded := refixPlan.To(blocked, "blocked with nothing landed in the epic").Ends(endsBlocked)
	// The retry edges are declared before toParkedOnly so every edge
	// RefixPlan had keeps its index.
	readFailed := refixPlan.To(blocked, "tree read failed x3: nothing parked").Ends(endsEnvironment)
	readUnavailable := refixPlan.To(blocked, "tree read unavailable after backoff: nothing parked").Ends(endsEnvironment)
	refixFailed := refixPlan.To(blocked, "re-fix failed: the blocked tasks left as they are").Ends(endsEnvironment)
	// A launch that dispatched nothing and would stop blocked may hold
	// nothing on a blocker bead at all: the work left under the epic is work
	// the run already parked (a design level set aside parks the children
	// filed under it, design_setaside.go), beside at most tasks someone else
	// holds (onlyParkedWorkLeft). A blocked stop would then
	// wait on a person for nothing, and standalone super-code ends
	// CodeBlocked as a stop for one. ParkedOnlyCheck reads the tree and
	// parked.json: such a launch is the partial hand-off ParkTasks ends in,
	// with the parking already done, and goes on to Finish, where the review
	// and the report read parked.json and the run ends not ready naming the
	// parked tasks. Anything else stops blocked as before.
	parkedOnlyTree := externalTree()
	parkedOnly := wf.NewCompute[ParkedOnlyCheck](d, func(c wf.Ctx) (bool, error) {
		seen, err := wf.Observed(c, parkedOnlyTree)
		if err != nil {
			return false, err
		}
		tree, err := parseTree(seen)
		if err != nil {
			return false, err
		}
		r, err := wf.Observed(c, parkedObs)
		if err != nil {
			return false, err
		}
		parked, err := readParked(r)
		if err != nil {
			return false, err
		}
		return onlyParkedWorkLeft(tree, parked), nil
	})
	parkedOnly.Observes(parkedOnlyTree, parkedObs)
	handOff := parkedOnly.To(finishBuild, "the work left is the run's parked work, none of it held on a blocker: carry on to Finish")
	held := parkedOnly.To(blocked, "blocked with nothing landed in the epic").Ends(endsBlocked)
	parkedOnly.Route(func(only bool, _ wf.Ctx) wf.Edge[ParkedOnlyCheck] {
		if only {
			return handOff
		}
		return held
	}, handOff, held)
	parkedOnly.Retry(wf.Attempts(3, parkedOnly.To(blocked, "tree or parked.json read failed x3: stop blocked").Ends(endsEnvironment)).
		OnClassBackoff(wf.Unavailable, parkedOnly.To(blocked, "tree or parked.json read unavailable after backoff: stop blocked").Ends(endsEnvironment), 30*time.Second, 2*time.Minute))
	toParkedOnly := refixPlan.To(parkedOnly, "nothing dispatched and nothing landed: is the work left the run's own parked work?")
	refixPlan.Route(func(o codeParkPlan, c wf.Ctx) wf.Edge[RefixPlan] {
		round := wf.ComputedOf(c, roundEnd)
		switch refixStep(o, round.Round, c.Count(finishBuildReds)) {
		case refixReadyAgain:
			return refixReady
		case refixAgain:
			return toRefix.With(refixEffects(o)...)
		case refixUnland:
			return toUnland.With(unlandedEffects(o)...)
		case refixStop:
			if len(round.Completed)+len(round.Escalated)+len(round.PendingRetry)+len(round.Parked) == 0 {
				return toParkedOnly
			}
			return nothingLanded
		}
		return toParkGate
	}, nothingLanded, toParkedOnly, refixReady, toRefix.With(refixEffect(wf.KeyOf("refix", "{id}", "{attempt}"), "{id}", "{attempt}")), toUnland.With(unlandedEffect("{id}", "{cause}")), toParkGate)
	refixPlan.Retry(wf.Attempts(3, readFailed).
		OnClassBackoff(wf.Unavailable, readUnavailable, 30*time.Second, 2*time.Minute).
		OnClass(wf.Blocked, refixFailed))
	parkGate.Answers(
		wf.On(parkSetAside, parkGate.To(parkTasks, "set aside: park the rest")),
		wf.On(parkDirection, parkGate.To(blocked, "a person gives direction: stop blocked").Ends(endsBlocked)),
	)

	conflictTree := shell.Observe(shell.Run("bash", "-c", gateTreeScript, "graph-gate-tree", "{epic}",
		"{"+HostOSParam+"}", "{"+HostArchParam+"}", "{"+NetworkParam+"}", "{"+DevicesParam+"}").In("{integrationWorktree}"))
	sources := conflictSourcesObservation()
	resolveConflict = wf.NewCompute[ResolveRequirementConflict](d, func(c wf.Ctx) (conflictDecision, error) {
		reports := roundRequirementConflicts(wf.Joined(c, taskMap))
		read, err := wf.Observed(c, sources)
		if err != nil {
			return conflictDecision{Reports: reports, Problem: err.Error()}, nil
		}
		decision, err := resolveConflictDecision(wf.InputOf[CodeInput](c).EpicID, reports, read)
		if err == nil {
			var tree gateTree
			tree, err = readGateTree(c, conflictTree)
			if err == nil {
				err = checkConflictGraph(decision, tree)
			}
		}
		if err != nil {
			decision.Problem = err.Error()
			decision.Disposition = "unresolved"
		}
		return decision, nil
	}).Observes(sources, conflictTree)
	conflictRecord := wf.NewArtifact[conflictCheckpointRecord](resolveConflict, "requirement-conflict", inRecords(conflictCheckpointPath))
	conflictAnswers := wf.NewEnum(d, "requirement-conflict-decision", conflictOrdinary, conflictDirection)
	askConflict := wf.NewGate[RequirementConflictDecision, conflictAnswer](d,
		"Read the recorded guarantees and worked case. Choose ordinary to preserve both guarantees under ordinary supported conditions and record the exceptional limitation, or direction to stop with acceptance open.",
		conflictAnswers, wf.Reserved).Presents(conflictRecord)
	amendConflict := wf.NewSub[AmendRequirementConflict](d, redesign, func(c wf.Ctx) RedesignInput {
		in := wf.InputOf[CodeInput](c)
		decision := wf.ComputedOf(c, resolveConflict)
		return RedesignInput{Loop: LoopRequirementConflict, Cycle: 1, EpicID: in.EpicID,
			Spec: wf.Ref[Spec]{Path: inWorktree(SpecPath)}, Findings: wf.Ref[FindingsLedger]{Path: inRecords(strings.ReplaceAll(FindingsLedgerPath, "{loop}", "design"))},
			Run: wf.Ref[RunMD]{Path: inRecords(RunMDPath)}, Options: in.Options, IntegrationWorktree: in.WorktreePath, Conflict: &decision.Amendment}
	})
	amendmentStarted := func(decision conflictDecision) wf.Effect {
		decision.Disposition = "started"
		return conflictDecisionEffect(decision, "started")
	}
	pinConflict := wf.NewCompute[PinRequirementConflict](d, func(c wf.Ctx) (conflictDecision, error) {
		decision := wf.ComputedOf(c, resolveConflict)
		switch {
		case decision.Disposition == "amend":
			decision.SelectedBy = "design provenance"
		case wf.OptionsOf(c, wf.Options[Options](d)).Autonomous:
			decision.SelectedBy = "unattended ordinary conditions"
		default:
			decision.SelectedBy = "person"
		}
		return decision, nil
	})
	startAmend := pinConflict.To(amendConflict, "one scoped conflict amendment")
	pinFailed := pinConflict.To(conflict, "amendment budget could not be retained")
	pinConflict.Route(func(decision conflictDecision, c wf.Ctx) wf.Edge[PinRequirementConflict] {
		effects := []wf.Effect{amendmentStarted(decision)}
		effects = append(effects, conflictLandingEffectsForDecision(decision, wf.Joined(c, taskMap))...)
		return startAmend.With(effects...)
	}, startAmend.With(amendmentStarted(conflictDecision{Amendment: ConflictAmendment{ID: "{conflictId}"}}),
		conflictRecordEffect(conflictLandingsPath, "{producerLanding}", conflictLanding{})))
	pinConflict.Retry(wf.Attempts(1, pinFailed).OnClass(wf.Blocked, pinConflict.To(conflict, "amendment budget record blocked")))
	toScope := resolveConflict.To(pinConflict, "use the scoped conflict amendment")
	toPerson := resolveConflict.To(askConflict, "requirement conflict needs a person decision")
	toUnresolved := resolveConflict.To(conflict, "requirement conflict evidence unavailable or amendment already used")
	resolveConflict.Route(func(decision conflictDecision, c wf.Ctx) wf.Edge[ResolveRequirementConflict] {
		switch decision.Disposition {
		case "amend", "decide":
			if decision.Disposition == "decide" && !wf.OptionsOf(c, wf.Options[Options](d)).Autonomous {
				return toPerson.With(writeConflictCheckpoint(decision))
			}
			return toScope
		default:
			return toUnresolved
		}
	}, toScope,
		toPerson.With(writeConflictCheckpoint(conflictDecision{Amendment: ConflictAmendment{ID: "{conflictId}"}})), toUnresolved)
	resolveConflict.Retry(wf.Attempts(1, toUnresolved).OnClass(wf.Blocked, resolveConflict.To(conflict, "conflict checkpoint write blocked")).OnClass(wf.Unavailable, resolveConflict.To(conflict, "conflict source read unavailable")))
	recordDirection := wf.NewCompute[RecordRequirementConflictDirection](d, func(c wf.Ctx) (conflictDecision, error) {
		decision := wf.ComputedOf(c, resolveConflict)
		decision.Disposition = "direction"
		decision.SelectedBy = "person"
		return decision, nil
	})
	directed := recordDirection.To(conflict, "person requested direction with acceptance open")
	recordDirection.Route(func(decision conflictDecision, _ wf.Ctx) wf.Edge[RecordRequirementConflictDirection] {
		return directed.With(conflictDecisionEffect(decision, "direction"))
	}, directed.With(conflictDecisionEffect(conflictDecision{Amendment: ConflictAmendment{ID: "{conflictId}"}}, "direction")))
	recordDirection.Retry(wf.Attempts(1, recordDirection.To(conflict, "could not record the request for direction")).
		OnClass(wf.Blocked, recordDirection.To(conflict, "request for direction record blocked")))
	personAmend := askConflict.To(pinConflict, "person selected the ordinary conditions reading")
	askConflict.Answers(
		wf.On(conflictOrdinary, personAmend),
		wf.On(conflictDirection, askConflict.To(recordDirection, "person requested direction")),
	)
	resumedConflict := wf.NewCompute[ResumeAfterRequirementConflict](d, func(c wf.Ctx) (conflictDecision, error) {
		decision := wf.ComputedOf(c, pinConflict)
		verified := wf.ChildResult(c, amendConflict)
		decision.Head = verified.Head
		if verified.ConflictVerified && verified.Base == decision.Base && isCommitID(verified.Head) && verified.Head != verified.Base {
			decision.Disposition = "verified"
		} else {
			decision.Disposition = "unresolved"
		}
		return decision, nil
	})
	amendConflict.Exits(
		wf.OnExit[RedesignApplied](amendConflict.To(resumedConflict, "scoped amendment returned: require its verification receipt")),
		wf.OnExit[RedesignAborted](amendConflict.To(resumedConflict, "scoped amendment was aborted")),
		wf.OnExit[RedesignThrash](amendConflict.To(resumedConflict, "scope did not settle")),
		wf.OnExit[RedesignUnfiled](amendConflict.To(resumedConflict, "scoped amendment not accepted")),
	)
	amendConflict.Retry(wf.Attempts(1, amendConflict.To(conflict, "scoped amendment could not be dispatched")).
		OnClass(wf.Unavailable, amendConflict.To(conflict, "scoped amendment unavailable")).
		OnClass(wf.Blocked, amendConflict.To(conflict, "scoped amendment blocked")))

	rederive := wf.NewAgent[RederiveConflictTasks, conflictBriefs](d).Dispatch(wf.ModelTier(wf.TierStrong))
	rewired := wf.NewCompute[ConflictTasksRewired](d, func(c wf.Ctx) (conflictDecision, error) {
		if outcome := wf.EdgeOutcome(c); outcome.Failed() {
			return conflictDecision{}, fmt.Errorf("persist revised conflict briefs: %s", edgeError(outcome))
		}
		if err := checkObservedConflictGraph(c, conflictTree); err != nil {
			return conflictDecision{}, err
		}
		return followConflictReplacements(wf.ComputedOf(c, resumedConflict), wf.OutputOf(c, rederive)), nil
	}).Observes(conflictTree)
	planned := resumedConflict.To(rederive, "verified requirements: re-derive the affected task briefs")
	unresolved := resumedConflict.To(conflict, "no matching positive conflict verification").Optional()
	resumedConflict.Route(func(decision conflictDecision, _ wf.Ctx) wf.Edge[ResumeAfterRequirementConflict] {
		if decision.Disposition == "verified" {
			return planned
		}
		return unresolved.With(conflictDecisionEffect(decision, "settled"))
	}, planned, unresolved.With(conflictDecisionEffect(conflictDecision{Amendment: ConflictAmendment{ID: "{conflictId}"}}, "settled")))
	resumedConflict.Retry(wf.Attempts(1, unresolved).OnClass(wf.Blocked, unresolved).OnClass(wf.Unavailable, unresolved))

	briefsFailed := rederive.To(conflict, "revised task briefs unavailable")
	briefExample := conflictBriefs{Revision: checkExampleHead, Tasks: []conflictTaskBrief{{Task: "E1.1", Description: "Implement the verified requirements under ordinary conditions"}}}
	briefExampleDecision := wf.ExampleComputedOf(resumedConflict, conflictDecision{Head: checkExampleHead, Amendment: ConflictAmendment{AffectedTasks: []string{"E1.1"}}})
	briefExampleTree := wf.ExampleObserved(conflictTree, shell.Result{Stdout: `{"root":"E1","os":"linux","arch":"amd64","network":"available","tree":[{"id":"E1","issue_type":"epic","status":"open"},{"id":"E1.1","issue_type":"task","status":"open","parent":"E1"}]}`})
	rederive.Spec(tieredPromptFile(stateOf(d, "RederiveConflictTasks"), SkillPrompt("super-code/rederive-conflict-tasks-prompt.md"),
		wf.Out(resumedConflict), wf.ChildInput()),
		wf.Attempts(2, briefsFailed).OnClass(wf.Unavailable, briefsFailed).OnClass(wf.Blocked, briefsFailed),
		wf.Checkf("requirement-conflict-revised-briefs", func(o conflictBriefs, c wf.Ctx) error {
			tree, err := readGateTree(c, conflictTree)
			if err != nil {
				return err
			}
			return checkConflictBriefs(o, wf.ComputedOf(c, resumedConflict), tree)
		}).Observes(conflictTree).
			Accepts(briefExample, briefExampleDecision, briefExampleTree).
			Refuses(conflictBriefs{Revision: checkExampleBase}, "conflict briefs must use verified revision "+checkExampleHead, briefExampleDecision, briefExampleTree))
	applyBriefs := rederive.To(rewired, "revised affected briefs accepted")
	rederive.Route(func(o conflictBriefs, c wf.Ctx) wf.Edge[RederiveConflictTasks] {
		decision := wf.ComputedOf(c, resumedConflict)
		return applyBriefs.With(conflictTaskBriefEffects(decision.Amendment.ID, o.Revision, o)...)
	}, applyBriefs.With(conflictTaskBriefEffects("{conflictId}", "{revision}", conflictBriefs{
		Tasks: []conflictTaskBrief{{Task: "{task}", Replacement: "{replacement}", WaitsFor: []string{"{prerequisite}"}, RemovePrerequisites: []string{"{obsolete}"}}},
	})...))
	finishDependenciesChecked := wf.NewCompute[ConflictFinishDependenciesChecked](d, func(c wf.Ctx) (conflictDecision, error) {
		if err := checkObservedConflictGraph(c, conflictTree); err != nil {
			return conflictDecision{}, err
		}
		return wf.ComputedOf(c, rewired), nil
	}).Observes(conflictTree)
	checkFinishDependencies := rewired.To(finishDependenciesChecked, GraphGateSoundLabel)
	rewireFailed := rewired.To(conflict, "revised briefs could not be verified")
	declaredRepair := bd.DepAdd(wf.KeyOf("requirement-conflict-finish-producer", "{conflictId}", "{repair}", "{producer}"), "{repair}", "{producer}", "finish producer").
		WithTemplateArg(wf.Template("{repair}"), "dependent").
		WithTemplateArg(wf.Template("{producer}"), "blocker")
	rewired.Route(func(decision conflictDecision, c wf.Ctx) wf.Edge[ConflictTasksRewired] {
		tree, err := readGateTree(c, conflictTree)
		if err != nil {
			return rewireFailed
		}
		return checkFinishDependencies.With(conflictRepairDependencies(tree, decision)...)
	}, rewireFailed, checkFinishDependencies.With(declaredRepair))
	rewired.Retry(wf.Attempts(1, rewireFailed).OnClass(wf.Unavailable, rewireFailed).OnClass(wf.Blocked, rewireFailed))
	resume := finishDependenciesChecked.To(closeReady.Cmd, GraphGateSoundLabel)
	finishDependenciesChecked.Route(func(decision conflictDecision, _ wf.Ctx) wf.Edge[ConflictFinishDependenciesChecked] {
		return resume.With(conflictDecisionEffect(decision, "settled"))
	}, resume.With(conflictDecisionEffect(conflictDecision{Amendment: ConflictAmendment{ID: "{conflictId}"}}, "settled")))
	finishDependenciesFailed := finishDependenciesChecked.To(conflict, "finish dependencies could not be verified")
	finishDependenciesChecked.Retry(wf.Attempts(1, finishDependenciesFailed).
		OnClass(wf.Unavailable, finishDependenciesChecked.To(conflict, "finish dependency graph unavailable")).
		OnClass(wf.Blocked, finishDependenciesChecked.To(conflict, "verified conflict could not be recorded")))

	wf.RouteValue(roundSnapshot, rounds,
		wf.On(roundRequirementConflict, roundSnapshot.To(resolveConflict, "requirement conflict snapshot persisted")),
		wf.On(roundProgress, roundSnapshot.To(wireRoundSuite(d, suite, repair, stalled), "progress snapshot persisted")),
		wf.On(roundDrained, roundSnapshot.To(finishBuild, "drained snapshot persisted")),
		wf.On(roundBlocked, roundSnapshot.To(refixPlan, "blocked snapshot persisted: landed in an earlier launch?")),
		wf.On(roundPartial, roundSnapshot.To(refixPlan, "partial snapshot persisted: any task with open dependents goes back to the fix loop")),
		wf.On(roundNullRetry, roundSnapshot.To(repair, "null retry snapshot persisted")),
		wf.On(roundNullOutage, roundSnapshot.To(outage, "outage snapshot persisted").Ends(endsOutage)),
		wf.On(roundNoProgress, roundSnapshot.To(stalled, "stalled snapshot persisted").Ends(endsStalled)),
		wf.On(roundBudget, roundSnapshot.To(budget, "budget snapshot persisted").Ends(endsBudget)),
	)
	untouched := repair.To(closeReady.Cmd, "no task changed outside the run")
	surfaced := repair.To(externalRecord, "tasks changed outside the run: record them")
	repair.Route(func(o codeRepairOut, _ wf.Ctx) wf.Edge[ExternalRepair] {
		if o.Surface != "" {
			return surfaced
		}
		return untouched
	}, untouched, surfaced)
	repair.Retry(wf.Attempts(3, repair.To(blocked, "tree read failed x3: changes outside the run unchecked").Ends(endsEnvironment)).
		OnClassBackoff(wf.Unavailable, repair.To(blocked, "tree read unavailable after backoff: changes outside the run unchecked").Ends(endsEnvironment),
			30*time.Second, time.Minute, 2*time.Minute))
	recorded := externalRecord.To(externalGate, "recorded in run.md: ask")
	unrecorded := externalRecord.To(blocked, "recording the changes failed").Ends(endsEnvironment)
	externalRecord.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[ExternalRecord] {
		if r.Exit == 0 {
			return recorded
		}
		return unrecorded
	}, recorded, unrecorded)
	externalGate.Answers(
		wf.On(externalLeave, externalGate.To(closeReady.Cmd, "left as they are")),
		wf.On(externalReopenAns, externalGate.To(externalReopen, "a person reopens them")),
	)
	reopened := externalReopen.To(closeReady.Cmd, "reopened, or left where they changed again")
	reopenFailed := externalReopen.To(blocked, "reopening failed").Ends(endsEnvironment)
	externalReopen.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[ExternalReopen] {
		if r.Exit == 0 {
			return reopened
		}
		return reopenFailed
	}, reopened, reopenFailed)
	autonomous := wf.Field(wf.Options[Options](d), func(o *Options) *bool { return &o.Autonomous }).Is(true)
	d.SetPolicy(wf.Policy(
		wf.PolicyAnswer(externalGate, externalLeave, autonomous).
			Park("tasks changed outside the run left as they are; run.md lists them under externalChange"),
		wf.PolicyAnswer(parkGate, parkSetAside, autonomous).
			Park("blocked and stranded tasks parked; the report lists them"),
	))

	landingEffects := func(c wf.Ctx) []wf.Effect {
		history, err := wf.Observed(c, producerHistory)
		if err != nil || history.Exit != 0 {
			return nil
		}
		effects, _ := conflictLandingEffects(history.Stdout, wf.InputOf[CodeInput](c).EpicID, wf.Joined(c, taskMap))
		return effects
	}
	progressSnapshot := roundEnd.To(roundSnapshot, "progress").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc(), progressRounds.Inc())
	conflictSnapshot := roundEnd.To(roundSnapshot, "requirement conflict").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc())
	// A landing receipt is retained before Finish can consult the producer.
	landingCandidate := conflictRecordEffect(conflictLandingsPath, "{landingKey}", conflictLanding{})
	roundEnd.RouteCases(wf.Cases(func(o codeRoundOut) codeRound { return o.Round }, rounds,
		wf.OnRoute(roundRequirementConflict, func(c wf.Ctx) wf.Edge[RoundEnd] { return conflictSnapshot.With(landingEffects(c)...) }, conflictSnapshot, conflictSnapshot.With(landingCandidate)),
		wf.OnRoute(roundProgress, func(c wf.Ctx) wf.Edge[RoundEnd] { return progressSnapshot.With(landingEffects(c)...) }, progressSnapshot, progressSnapshot.With(landingCandidate)),
		wf.On(roundDrained, roundEnd.To(roundSnapshot, "ready drained").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc())),
		wf.On(roundBlocked, roundEnd.To(roundSnapshot, "only blocked work remains").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc(), taskWorktreeSweep())),
		wf.On(roundPartial, roundEnd.To(roundSnapshot, "only blocked work remains after some landed").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc(), taskWorktreeSweep())),
		wf.On(roundNullRetry, roundEnd.To(roundSnapshot, "no progress, null swallowed: one more round").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc(), nullRounds.Inc())),
		wf.On(roundNullOutage, roundEnd.To(roundSnapshot, "third null round, most dispatches null").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc())),
		wf.On(roundNoProgress, roundEnd.To(roundSnapshot, "no progress").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc(), taskWorktreeSweep())),
		wf.On(roundBudget, roundEnd.To(roundSnapshot, "budget stop").Optional().With(codeSnapshotEffect(), roundEndLedgerEffect(), roundExits.Inc())),
	))

	// Finish: standalone runs measure the suite before review and acceptance;
	// caller-owned runs keep their existing sweep/deferred-review behavior.
	// Finish edges carry the task-worktree sweep, so it runs whether or not
	// the test sweep does; the blocked and stalled stops (which skip Finish)
	// carry the same keyed effect.
	toSweep, toReview := plan.To(sweep, "sweep").Optional().With(taskWorktreeSweep()), plan.To(beforeReview, "sweep deferred").Optional().With(taskWorktreeSweep())
	toMeasured := plan.To(measured, "standalone suite").Optional().With(taskWorktreeSweep())
	unsupported := plan.To(blocked, "unsupported owner or deferred standalone suite").Ends(endsBadInput)
	plan.Route(func(p codePlan, c wf.Ctx) wf.Edge[Finish] {
		owner := wf.InputOf[CodeInput](c).RootAcceptance
		if standaloneCodeOwner(owner) {
			if !p.Sweep {
				return unsupported
			}
			return toMeasured
		}
		if owner != "caller" {
			return unsupported
		}
		if p.Sweep {
			return toSweep
		}
		return toReview
	}, toSweep, toReview, toMeasured, unsupported)
	sweep.Spec(tieredPromptFile(stateOf(d, "Sweep"), SkillPrompt("super-code/sweep-prompt.md"), wf.ChildInput(),
		wf.Bound("SWEEP_COMMAND", "{"+SuiteParam+"}"),
		wf.Bound("WORKTREE", "{workspace}/{worktree}"),
		wf.Bound("INTEGRATION_BRANCH", topSkillBranchPrefix+"{slug}")),
		wf.Attempts(2, sweep.To(blocked, "sweep failed")).
			OnClass(wf.Blocked, sweep.To(blocked, "sweep blocked: needs a human")),
		commitSubmissionCheck("tip", "{workspace}/{worktree}", commitAt("HEAD", func(o codeSweepOut) string { return o.Tip }),
			codeSweepOut{Tip: checkExampleHead}, codeSweepOut{}),
		wf.Checkf("sweep-measurement", func(o codeSweepOut, _ wf.Ctx) error {
			if o.Measurement != nil {
				return errors.New("measurement comes from the workflow's suite command. Submit tip and line")
			}
			return nil
		}).Accepts(codeSweepOut{Tip: checkExampleHead}).
			Refuses(codeSweepOut{Tip: checkExampleHead, Measurement: &SuiteMeasurement{Tip: checkExampleHead}},
				"measurement comes from the workflow's suite command. Submit tip and line"))
	swept := sweep.To(beforeReview, "swept")
	sweep.Then(swept)
	final.Spec(tieredPromptFile(stateOf(d, "FinalRev"), SkillPrompt("super-code/final-review-prompt.md"), runBriefInput(briefReviewer), wf.ChildInput(), wf.Out(sweep), wf.Out(source), wf.Bound("REQUIRE_OBLIGATION", strconv.FormatBool(requireObligation)),
		wf.Bound("EPIC", "{epic}"),
		wf.Bound("WORKTREE", "{workspace}/{worktree}"),
		wf.Bound("PARKED", inRecords(ParkedPath)),
		wf.Bound("INTEGRATION_BRANCH", topSkillBranchPrefix+"{slug}"),
		wf.Bound("BASE", "{base}"),
		wf.Bound("LEDGER", inRecords("{codeProgressPath}")),
		wf.Bound("FINDINGS_LEDGER", inRecords(FindingsPath)), coveragePromptInput(),
		wf.ObservedAs(taskCoverageInput, taskCoverage, func(notes shell.Result) (string, error) {
			return taskCoveragePrompt(notes), nil
		})),
		wf.Attempts(2, final.To(blocked, "review failed")).
			OnClass(wf.Blocked, final.To(blocked, "review blocked: needs a human")),
		FinalReviewCheck(), citedLedgerIDs)
	// The typed review is rendered to FinalReviewPath by a Go effect: the
	// collection script archives that file, no agent writes it.
	// Writer 2 (spec I1): the review's Blocking and Should-fix findings merge
	// into the ledger as final-review with the review's RoundMark, after the
	// review file is written. A lower severity for a known entry escalates it
	// contested, a re-confirmed applied entry reopens (the Ledger's Merge).
	revLedger := ledgerObservation()
	finalReviews := d.Counter("finalReviews")
	revMerge := wf.NewCompute[FinalRevLedger](d, func(c wf.Ctx) (Ledger, error) {
		l, err := observedLedger(c, revLedger)
		if err != nil {
			return Ledger{}, err
		}
		l.requireObligation = requireObligation
		return l.Merge(SourceFinalReview, c.Count(finalReviews)+1, finalReviewFindings(wf.OutputOf(c, final).Findings)), nil
	})
	revMerge.Observes(revLedger)
	revMerge.Retry(wf.Attempts(1, revMerge.To(blocked, "FinalRevLedger failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, revMerge.To(blocked, "ledger unavailable after the final review")).
		OnClass(wf.Blocked, revMerge.To(blocked, "review ledger not written: blocked")))
	revMergeBase := revMerge.To(shape, "review findings merged")
	revMerge.Route(func(l Ledger, _ wf.Ctx) wf.Edge[FinalRevLedger] {
		return revMergeBase.With(ledgerWriteEffect(ledgerWriteKey(string(SourceFinalReview), strconv.Itoa(l.Seq)), l), finalReviews.Inc())
	}, revMergeBase.With(ledgerWriteEffect(ledgerWriteKey(string(SourceFinalReview), "{seq}"), NewLedger()), finalReviews.Inc()))
	written := final.To(revMerge, "review returned")
	final.Route(func(r FinalReviewSubmission, _ wf.Ctx) wf.Edge[FinalRev] {
		review := r.Review()
		review.ObligationMode = requireObligation
		return written.With(writeFinalReviewMD(review))
	}, written.With(writeFinalReviewMD(FinalReview{Checks: []ReviewCheck{}, Findings: []ReviewFinding{}})))
	reviewed := shape.To(drained, "reviewed")
	toAcceptance := shape.To(acceptance, "standalone acceptance")
	reviewRoute := func(rev codeReviewOut, c wf.Ctx) wf.Edge[ReviewShape] {
		in := wf.InputOf[CodeInput](c)
		if in.RootAcceptance != "caller" {
			return toAcceptance
		}
		if reviewSource != nil && in.InvocationID == "code" {
			source := wf.ComputedOf(c, reviewSource)
			source.ReviewSHA256 = topScopeDigest(rev.Review)
			return reviewed.With(scopedReviewSourceEffect(source))
		}
		return reviewed
	}
	if reviewSource != nil {
		shape.Route(reviewRoute, reviewed, reviewed.With(scopedReviewSourceEffect(scopedReviewSource{})), toAcceptance)
	} else {
		shape.Route(reviewRoute, reviewed, toAcceptance)
	}
	shapeRetry := wf.Attempts(1, shape.To(blocked, "final review path unavailable"))
	if reviewSource != nil {
		shapeRetry = shapeRetry.OnClass(wf.Blocked, shape.To(blocked, "review source receipt could not be recorded"))
	}
	shape.Retry(shapeRetry)
	// The site's Route hands the suite's own RunResult to the receipt effect; a
	// nonzero exit also counts against the standalone measurement budget.
	suiteGreen := measured.To(source, "retain standalone suite receipt")
	suiteRed := measured.To(source, "retain unsuccessful standalone suite receipt")
	// A suite that cannot run (a launch failure twice, or Blocked: not applied
	// and not re-issued) takes the blocked snapshot: the suite is not measured.
	measured.Retry(wf.Attempts(2, measured.To(blocked, "standalone suite failed to run twice")).
		OnClass(wf.Blocked, measured.To(blocked, "standalone suite blocked: not measured")).
		// sw-y1sf: the engine cannot say whether the suite ran. Its measurement
		// is its own output, so nothing can re-check it: not measured, never
		// green.
		OnClass(wf.Uncertain, measured.To(blocked, "standalone suite uncertain: not measured")))
	measured.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[StandaloneSuite] {
		if r.Exit == 0 {
			return suiteGreen.With(persistSuiteReceipt(r))
		}
		return suiteRed.With(persistSuiteReceipt(r), standaloneMeasurementFailures.Inc())
	}, suiteGreen.With(persistSuiteReceipt(wf.RunResult{})), suiteRed.With(persistSuiteReceipt(wf.RunResult{}), standaloneMeasurementFailures.Inc()))

	source.RouteCases(wf.Cases(func(s codeReviewSource) bool { return s.Valid }, wf.NewEnum(d, "standalone-review-source-valid", true, false),
		wf.On(true, source.To(beforeReview, "current measured review source")),
		wf.On(false, source.To(blocked, "standalone suite evidence invalid").Ends(endsBadInput)),
	))
	source.Retry(wf.Attempts(1, source.To(blocked, "standalone suite evidence unavailable")))
	// not-ready is the only verdict case, and it exits drained: a review
	// finding is never a stop. The evidence cases are not verdicts. Accepted
	// does not close the root: acceptance is the human's, so the root closes
	// only through the finish root gate (RootGateOf) after a merge or pr.
	acceptance.RouteCases(wf.Cases(func(out codeAcceptance) codeAcceptCase { return out.Case }, wf.NewEnum(d, "standalone-acceptance", acceptAccepted, acceptNotReady, acceptEvidence, acceptNotClosable),
		wf.On(acceptAccepted, acceptance.To(drained, "eligible: root closes at the finish menu's merge or pr")),
		wf.On(acceptNotReady, acceptance.To(drained, "review not ready: findings go to the finish menu, epic left open")),
		wf.On(acceptEvidence, acceptance.To(blocked, "standalone review provenance invalid").Ends(endsBadInput)),
		wf.On(acceptNotClosable, acceptance.To(blocked, "epic not close-eligible after a ready review").Ends(endsHuman)),
	))
	acceptance.Retry(wf.Attempts(1, acceptance.To(blocked, "standalone acceptance unavailable")))

	return wf.Typed[CodeInput, CodeResult](d)
}

// codeReviewSource binds an actual final-review dispatch to measured inputs.
type codeReviewSource struct {
	Valid    bool          `json:"valid"`
	Identity SuiteIdentity `json:"identity"`
	Path     string        `json:"reviewPath"`
	Previous string        `json:"previous"`
	codeSweepOut
}

// Missing files are a truthful empty stamp; a prior report cannot stand in for
// this dispatch. Metadata plus content detects an actual rewrite, even if its
// ready verdict is unchanged.
const codeReviewStampScript = `printf '%s\n' "$1"
if [ -f "$1" ]; then
 stat -Lc '%y/%s' -- "$1" || exit 1
 git hash-object -- "$1" || exit 1
fi
exit 0`

func standaloneCodeOwner(owner string) bool { return owner == "" || owner == "super-code" }

// stampedReviewPath is the absolute final-review path: the first line the
// stamp observation prints.
func stampedReviewPath(stamp string) string {
	line, _, _ := strings.Cut(stamp, "\n")
	return line
}

func codeSweepFacts(e SuiteEvidence) codeSweepOut {
	out := codeSweepOut{Measurement: e.Measurement, Line: "SWEEP UNAVAILABLE"}
	if m := e.Measurement; m != nil {
		out.Tip = m.Tip
		if out.Tip == "" {
			out.Tip = m.Before.Client.Revision
		}
		status := "MEASUREMENT INVALID"
		switch {
		case e.Error != "" || m.Status == "unavailable":
			status = "SWEEP UNAVAILABLE"
		case e.Green():
			status = "PASS"
		case e.Failed():
			status = "FAIL"
		}
		out.Line = fmt.Sprintf("%s — %s — command: %s", out.Tip, status, m.Command)
	}
	return out
}

// acceptStandaloneCode: the review is accepted when Readiness (Go's, over the
// measured suite) says ready, the review file is this dispatch's, and the
// measurement is green at the reviewed identity. The agent's own verdict is not
// read.
func acceptStandaloneCode(source codeReviewSource, review FinalReview, evidence SuiteEvidence, stamp wf.RunResult) bool {
	return review.Ready && evidence.Green() && standaloneProvenance(source, evidence, stamp)
}

// standaloneProvenance: the review file is this dispatch's and the tree is the
// one it reviewed. It says nothing about the verdict.
func standaloneProvenance(source codeReviewSource, evidence SuiteEvidence, stamp wf.RunResult) bool {
	if !source.Valid || source.Path == "" || evidence.Error != "" || evidence.Current != source.Identity {
		return false
	}
	// The stamp names the same path the source was bound to and differs from
	// the pre-dispatch stamp: the file now exists, or changed.
	return stamp.Exit == 0 && stampedReviewPath(stamp.Stdout) == source.Path && stamp.Stdout != source.Previous
}

// ---------------------------------------------------------------- per-task child

type (
	codeImplStatus string
	codeVerdict    string
	codeFixStatus  string
	codeRebase     string
	codeTriage     string
	codeCloseKind  string
)

const (
	implDone          codeImplStatus = "implemented"
	implAlreadyMerged codeImplStatus = "already-merged"

	// completionVerificationOnly is the implementer's completionKind for a task
	// whose acceptance is met by unchanged source: head equals the task base.
	completionVerificationOnly = "verification-only"

	verdictClean    codeVerdict = "CLEAN"
	verdictNeedsFix codeVerdict = "NEEDS_FIX"
	verdictInvalid  codeVerdict = "INVALID"

	fixDone     codeFixStatus = "fixed"
	fixDisputed codeFixStatus = "disputed"

	rebaseDone codeRebase = "rebased"
	// rebaseSuperseded: the rebase left no task commit because onto already
	// carries the task's change (a sibling landed it). Head equals onto and By
	// names the sibling (item 84).
	rebaseSuperseded codeRebase = "superseded"

	triageResolve  codeTriage = "RESOLVE"
	triageEscalate codeTriage = "ESCALATE"

	closeMerged     codeCloseKind = "merged"
	closeAlready    codeCloseKind = "already-merged"
	closeSuperseded codeCloseKind = "superseded"
)

type (
	codeImplOut struct {
		Status codeImplStatus `json:"status" description:"The implementer's outcome: implemented, or already-merged when the workspace setup reports the task already merged."`
		Head   string         `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$" maxlen:"1000" description:"The full commit SHA git rev-parse HEAD prints in the task worktree after your last commit, not a branch name or an abbreviation. The engine merges exactly this commit."`
		// CompletionKind and TestPathspecs fill the reviewer prompt's
		// [COMPLETION_KIND] and [TEST_PATHSPECS]. TestPathspecs is
		// whitespace-separated, unquoted pathspecs the reviewer's git diff
		// takes as shell words (wf.ShellWords): a backtick or a control byte
		// (C0 other than tab and line breaks, DEL, C1), which no prompt line
		// carries as one, is refused at submission, as the engine refuses it.
		CompletionKind string `json:"completionKind" maxlen:"1000" description:"implementation (the default) for delivered changes, or verification-only when acceptance permits it and every required check passes on unchanged source, with head equal to base."`
		TestPathspecs  string `json:"testPathspecs" pattern:"^[^\\x60\\x00-\\x08\\x0b\\x0c\\x0e-\\x1f\\x7f\u0080-\u009f]*$" maxlen:"1000" description:"The test files you added or changed, as git pathspecs separated by spaces and not quoted; the reviewer's git diff quotes each one."`
		// Unverified lists each acceptance check this run's environment
		// cannot meet (a host or service it lacks), as UnverifiedPrefix +
		// what and why: the task does the rest and completes (vision A1).
		Unverified []string `json:"unverified,omitempty" maxlen:"1000" description:"One line per check this run could not perform for lack of a host, each starting exactly not verified: no host: followed by what and why. Omit it when there is none."`
		// Patched lists the files under an imported tree (vendor/,
		// third_party/) this task changed by hand: edited after importing
		// them, or imported already edited. Review and scope grading show
		// these in full; the rest of the tree is one summary. Omitted when
		// the task patched none.
		Patched []form.Of[form.RepoPath] `json:"patched,omitempty" description:"Repository-relative paths of files under vendor/ or third_party/ that this task edited after importing them, or imported already edited. Omit it when there is none."`
	}
	taskReviewDemand struct {
		Reason     string      `json:"reason" maxlen:"2000" description:"What the fix pass must change and why."`
		Obligation *Obligation `json:"obligation,omitempty" description:"The evidence that makes this demand required work. A demand without one stays advisory."`
	}
	codeReviewVerdict struct {
		Demands []taskReviewDemand `json:"demands,omitempty" description:"When REQUIRE_OBLIGATION is true, one row per required demand of a NEEDS_FIX verdict, each with its reason and obligation."`
		Verdict codeVerdict        `json:"verdict" description:"CLEAN, NEEDS_FIX or INVALID."`
		Head    string             `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$" maxlen:"1000" description:"The commit you reviewed, as the full commit SHA git rev-parse prints. A CLEAN verdict merges exactly this commit."`
		// Reason is the findings of a NEEDS_FIX verdict, which the fix pass works
		// from, and why an INVALID one could not review (required then).
		Reason string `json:"reason,omitempty" maxlen:"4700" description:"For NEEDS_FIX, every ❌ item and every Critical or Important issue, one per line, each starting with Critical: or Important:. For INVALID (required then), what could not be reviewed, the command or file that failed and its output, and what the review needs."`
	}
	// codeFixOut is the Fix agent's answer: Head is the task branch's head
	// after the fix commit, the commit the Fix -> Merge edge merges.
	codeFixOut struct {
		Status codeFixStatus `json:"status" description:"fixed with the head you can land, or disputed when you changed nothing and dispute every finding."`
		Head   string        `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$" maxlen:"1000" description:"The full commit SHA git rev-parse HEAD prints in the task worktree after your last fix commit, or the reviewed head when you committed nothing. The engine merges exactly this commit."`
		// Disputes are the review findings the fixer disputes: every finding
		// for fixDisputed (head unchanged), the rest for a partial fixDone.
		Disputes []codeDispute `json:"disputes,omitempty" description:"One entry per finding you disagree is valid, quoting the original finding. Include it when it has entries."`
		// Unfinished findings are valid and still need a fix.
		Unfinished []codeDispute `json:"unfinished,omitempty" description:"One entry per valid finding whose fix did not land, saying what remains and why. Include it when it has entries."`
		// CompletionKind is "verification-only" for a Fix on a verification-only
		// task that committed nothing (head stays the task base). Nothing reads
		// it: the head check does not treat a head equal to the task base
		// specially.
		CompletionKind string `json:"completionKind,omitempty" maxlen:"1000" description:"verification-only, carried forward for a verification-only task whose head is still its base; omit it otherwise."`
		// Unverified is as codeImplOut's: checks this environment cannot run.
		Unverified []string `json:"unverified,omitempty" maxlen:"1000" description:"One line per check this run could not perform for lack of a host, each starting exactly not verified: no host: followed by what and why. Omit it when there is none."`
	}
	// codeDispute carries one review finding and the fixer's reason.
	codeDispute struct {
		Finding string `json:"finding" maxlen:"4700" description:"The original finding line quoted from the review, or its original wording in the fix-task brief for a finding already adjudicated."`
		Reason  string `json:"reason" maxlen:"2100" description:"Why the finding is not valid, or what remains unfinished and why."`
		// Severity is accepted for compatibility with earlier Fix submissions.
		// Dispute severity is computed from ReviewReason.
		Severity string `json:"severity,omitempty" maxlen:"2000" description:"Accepted for compatibility with earlier submissions; the workflow takes the severity from the review instead."`
		// Assigned by taskFixFindings from the fixer's choice of output array.
		Unfinished   bool   `json:"unfinished,omitempty" description:"Set by the workflow from the array the entry was returned in; leave it unset."`
		FixEntry     string `json:"fixEntry,omitempty" maxlen:"2000" description:"Set by the workflow to the ledger entry a fix task was filed for; leave it unset."`
		FixSeq       int    `json:"fixSeq,omitempty" description:"Set by the workflow to that ledger entry's sequence number; leave it unset."`
		ReviewReason string `json:"reviewReason,omitempty" maxlen:"4700" description:"Set by the workflow to the task review's reason; leave it unset."`
	}
	// codeRebaseOut is the Rebase agent's answer: the task branch's new head
	// after rebasing onto the integration branch, and Onto, the integration
	// commit it rebased onto.
	codeRebaseOut struct {
		Status codeRebase `json:"status" description:"rebased, or superseded when onto already carries the task's change."`
		Head   string     `json:"head" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$" maxlen:"1000" description:"The full commit SHA of the rebased tip of the task branch. For rebased it descends from onto and differs from it; for superseded it equals onto."`
		Onto   string     `json:"onto" maxlen:"1000" description:"The integration commit you rebased onto, as the full commit SHA git rev-parse printed for the integration branch."`
		By     string     `json:"by,omitempty" maxlen:"2000" description:"For superseded only: the full SHA and subject of the integration commit that carries the task's change."` // superseded: the integration commit (SHA and subject) that carries the change
		// Notes lists what the agent edited outside the conflicted hunks, the
		// tests it changed and why (rebase-prompt.md); nothing reads it.
		Notes string `json:"notes,omitempty" maxlen:"7800" description:"Optional: each edit you made outside the conflicted hunks or this task's own lines, and each test you changed, with the reason."`
	}
	// codeTriageOut is the Triage agent's answer. Detail is the clarification
	// a RESOLVE re-dispatches the task with: the RESOLVE edge records it on
	// the task bead as a comment, which the implementer reads before it
	// starts. It is always serialized ("" when the agent gave none), so the
	// edge's {detail} binds; an empty one records nothing.
	codeTriageOut struct {
		Verdict             codeTriage           `json:"verdict" maxlen:"1000" description:"RESOLVE or ESCALATE."`
		Detail              string               `json:"detail" maxlen:"17000" description:"For RESOLVE (required, not blank): the clarification the task is re-dispatched with, recorded on the task bead; lead with what to do differently. For ESCALATE: one paragraph for the user, opening with the decision needed."`
		CoverageDisposition *coverageDisposition `json:"coverageDisposition,omitempty" description:"Only on RESOLVE, when you settle a bounded coverage limitation for downstream review. The workflow records it as known unmet coverage."`
		RequirementConflict *requirementConflict `json:"requirementConflict,omitempty" description:"Only with ESCALATE, when two distinct accepted guarantees apply under the same supported condition and a direct check shows their outcomes are incompatible."`
	}
	// codeBriefOut is the bead the implementer works from.
	codeBriefOut struct {
		ID          string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
		Title       string `json:"title"`
		Description string `json:"description"`
		// Entry is the ledger entry the bead was filed for, from its
		// record (or its one entry line when filed before the record);
		// absent from a brief journaled before the record, which fixEntry
		// reads from Description.
		Entry *spEntry `json:"entry,omitempty"`
	}
	// codePrepared is where one task works: its worktree (also the {workdir}
	// of every agent of the child), the integration tip it was cut from and
	// the branch that tip belongs to.
	codePrepared struct {
		Workdir           string `json:"workdir"`
		TaskWorktree      string `json:"taskWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
		TaskBase          string `json:"taskBase" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
		IntegrationBranch string `json:"integrationBranch"`
	}
	// codeBlockerOut carries the reason into the blocker bead.
	codeBlockerOut struct {
		Reason string `json:"reason"`
		// Known is this task's blocker bead that already carries this cause
		// (filed by an earlier visit of Blocker), "" when none does: one bead
		// per cause.
		Known string `json:"known"`
	}
	// codeBlockerEdgeOut is the filed blocker bead's id, which the edge that
	// blocks the task on it names.
	codeBlockerEdgeOut struct {
		BlockerID string `json:"blockerId"`
		// Reopen: the bead was closed (a human cleared an earlier block of
		// this task in this run); it is reopened before the edge is added.
		Reopen bool `json:"reopen"`
		// Quarantine: the task ends quarantined (RESOLVE already used), not
		// blocked.
		Quarantine bool `json:"quarantine"`
	}
)

// taskLeftoversScript sets aside what an earlier run left of a task (plan
// C3): $1 the task worktree (absolute, or relative to the workspace $5), $2
// its branch, $3 the task base, $4 the prev ref stem. The task's own leftover
// worktree, partial work included, is removed; a branch checked out anywhere
// else is refused (exit 1), never removed. A branch holding commits that are
// not in the base is kept under the first free prev ref ($4, $4-2, ...): the
// implementer may reuse that work, but does not trust it. Any other branch is
// deleted, and the worktree cut that follows starts from the current tip.
const taskLeftoversScript = `wt=$1 br=$2 base=$3 prev=$4 ws=$5
case $wt in /*) ;; *) wt=$ws/$wt ;; esac
git worktree prune
# A worktree registered at the task path, on any branch or detached, is the
# task's own leftover. [ -ef ] compares existing paths (portable; a worktree
# directory that is gone was pruned above).
git worktree list --porcelain | awk '/^worktree /{print substr($0,10)}' | while IFS= read -r at; do
  if [ "$at" -ef "$wt" ]; then git worktree remove --force "$at" || exit 1; fi
done || exit 1
git rev-parse --verify --quiet "refs/heads/$br" >/dev/null || exit 0
at=$(git worktree list --porcelain | awk -v b="branch refs/heads/$br" '/^worktree /{p=substr($0,10)} $0==b{print p}')
if [ -n "$at" ]; then
  echo "task-leftovers: $br is checked out at $at, not the task worktree $wt" >&2
  exit 1
fi
if [ -n "$(git rev-list "$base..$br")" ]; then
  ref=$prev n=1
  while git rev-parse --verify --quiet "refs/heads/$ref" >/dev/null; do n=$((n + 1)); ref=$prev-$n; done
  git branch -m "$br" "$ref" || exit 1
else
  git branch -D "$br" || exit 1
fi`

// briefFromBead keeps the retired digest out of both the task brief output and
// the agent's structured description. Dispatch reads the bead anew so an
// adopted TaskPrepare can finish its recorded writer without leaking the old
// description into the instruction.
func briefFromBead(b bd.Issue) codeBriefOut {
	out := codeBriefOut{ID: b.ID, Title: b.Title, Description: stripAbstractionDigests(b.Description)}
	if es, err := beadEntries(b); err == nil && len(es) == 1 {
		out.Entry = &es[0]
	}
	return out
}

func stripAbstractionDigests(description string) string {
	if !strings.Contains(description, "abstractions") {
		return description
	}
	lines := strings.SplitAfter(description, "\n")
	var clean strings.Builder
scan:
	for i := 0; i < len(lines); i++ {
		line := strings.TrimSpace(lines[i])
		root := line == "<!-- key-abstractions digest: begin -->"
		local := strings.HasPrefix(line, "<!-- local-key-abstractions: ") && strings.HasSuffix(line, " begin -->")
		if root || local {
			end := strings.TrimSuffix(line, " begin -->") + " end -->"
			for j := i + 1; j < len(lines); j++ {
				if strings.TrimSpace(lines[j]) == end {
					i = j
					continue scan
				}
			}
		}
		clean.WriteString(lines[i])
	}
	return clean.String()
}

// taskBriefScript removes complete historical abstraction digest blocks.
// Preserve every other line, including a marker with no matching end.
const taskBriefScript = `mkdir -p "$(dirname "$1")" && awk '
{
	marker = $0
	sub(/^[[:space:]]+/, "", marker)
	sub(/[[:space:]]+$/, "", marker)
	if (end != "") {
		if (marker == end) { end = ""; pending = "" }
		else { pending = pending $0 "\n" }
		next
	}
	if (marker == "<!-- key-abstractions digest: begin -->" ||
	    marker ~ /^<!-- local-key-abstractions: .+ begin -->$/) {
		end = marker
		sub(/ begin -->$/, " end -->", end)
		pending = $0 "\n"
		next
	}
	print
}
END { if (end != "") printf "%s", pending }
' > "$1"`

// taskLeftovers runs taskLeftoversScript for the task in the integration
// worktree (where git sees every worktree; never the task worktree, which a
// fresh task does not have yet), with {taskWorktree} resolved against the
// workspace.
func taskLeftovers() wf.Effect {
	return shell.Effect(wf.KeyOf("task-leftovers", "{id}", "{run}"),
		shell.RunWith("bash", "-c", taskLeftoversScript, "task-leftovers", wf.PathText("{taskWorktree}"), "task-{id}", "{taskBase}", "task-{id}-prev-{run}", wf.PathText("{workspace}")).In("{integrationWorktree}"))
}

// blockerKey is the idempotency key of a task's blocker bead in this run; the
// bd runtime stamps the bead with the label of its bound ID (blockerKeyID). A
// successor run ({run} differs) files a fresh bead with the current cause.
//
// Its task id and run id are parts of their own: engine v0.4.18 escapes a
// "/" inside one bound part, so "{id}/{run}" as one part would be stamped
// "bd/blocker/<id>%2F<run>" while the scripts, and the blockers a run filed
// before, spell "bd/blocker/<id>/<run>". As separate parts the ID is spelt
// as it always was (task and run ids hold no "/").
var blockerKey = wf.KeyOf("bd", "blocker", "{id}", "{run}")

// blockerKeyID is the ID of blockerKey with its placeholders unbound
// ("bd/blocker/{id}/{run}"). The bd runtime stamps the blocker bead with the
// key label of the bound ID (keptKeyLabel: the CSV escaping, and the sha256
// form past 200 bytes), so the label is computed only after binding: by the
// scripts (keyLabelSH) from the bound ID they are passed, never escaped as a
// template here (spw-zqc: a run id "run,part" or a 195-byte one did not match).
func blockerKeyID() string { return bd.Create(blockerKey, bd.Issue{}).KeyID() }

// blockerKeyLabelFor is the key label the runtime stamps on task id's blocker
// in run run.
func blockerKeyLabelFor(id, run string) string {
	return keptKeyLabel(strings.NewReplacer("{id}", id, "{run}", run).Replace(blockerKeyID()))
}

// keyLabelSH defines keylabel <key id>: the bd runtime's key label of a bound
// key ID, as keptKeyLabel computes it (sink.NewLabel over "key:" and the ID).
// The trailing run of Unicode whitespace (unicode.IsSpace, matched byte-wise
// on the raw ID) is percent-encoded byte by byte; in the rest %, a comma, a
// double quote, CR and LF are ("key:" never starts with whitespace).
//
// It also defines legacykeylabel <key id>: the key label the runtime stamped
// before sink.Label, printed only where it is consulted, as
// keptLegacyKeyLabel decides (tests hold the two equal). It percent-decodes
// the label with printf %b, except one holding %00: no label holds a NUL, so
// that one is never another key's and is consulted, as in Go.
const keyLabelSH = `keylabel_ws=($'\x09' $'\x0a' $'\x0b' $'\x0c' $'\x0d' ' ' $'\xc2\x85' $'\xc2\xa0' $'\xe1\x9a\x80' $'\xe2\x80\x80' $'\xe2\x80\x81' $'\xe2\x80\x82' $'\xe2\x80\x83' $'\xe2\x80\x84' $'\xe2\x80\x85' $'\xe2\x80\x86' $'\xe2\x80\x87' $'\xe2\x80\x88' $'\xe2\x80\x89' $'\xe2\x80\x8a' $'\xe2\x80\xa8' $'\xe2\x80\xa9' $'\xe2\x80\xaf' $'\xe2\x81\x9f' $'\xe3\x80\x80')
keylabel_enc=(%09 %0A %0B %0C %0D %20 %C2%85 %C2%A0 %E1%9A%80 %E2%80%80 %E2%80%81 %E2%80%82 %E2%80%83 %E2%80%84 %E2%80%85 %E2%80%86 %E2%80%87 %E2%80%88 %E2%80%89 %E2%80%8A %E2%80%A8 %E2%80%A9 %E2%80%AF %E2%81%9F %E3%80%80)
keylabel() {
  local LC_ALL=C raw=$1 tail='' i
  while :; do
    for i in "${!keylabel_ws[@]}"; do
      if [[ $raw == *"${keylabel_ws[i]}" ]]; then raw=${raw%"${keylabel_ws[i]}"}; tail=${keylabel_enc[i]}$tail; continue 2; fi
    done
    break
  done
  local e=${raw//[%]/%25}; e=${e//,/%2C}; e=${e//\"/%22}; e=${e//$'\r'/%0D}; e=${e//$'\n'/%0A}
  local l="key:$e$tail"
  if [ "$(printf %s "$l" | LC_ALL=C wc -c)" -gt 200 ]; then l="key:sha256-$(printf %s "$1" | sha256sum | cut -d' ' -f1)"; fi
  printf %s "$l"
}
legacykeylabel() {
  local LC_ALL=C l w d body re='%([^0-9A-Fa-f]|[0-9A-Fa-f][^0-9A-Fa-f]|[0-9A-Fa-f]?$)'
  l=${1//,/%2C}; l=${l//\"/%22}; l=${l//$'\r'/%0D}; l="key:${l//$'\n'/%0A}"
  [ "$(printf %s "$l" | wc -c)" -le 200 ] || return 0
  [ "$l" != "$(keylabel "$1")" ] || return 0
  for w in "${keylabel_ws[@]}"; do [[ $l != *"$w" ]] || return 0; done
  case $l in *%2C* | *%22* | *%0D* | *%0A*) return 0 ;; esac
  body=${l#key:}
  if ! [[ $body =~ $re || $body == *%00* ]]; then
    d=${body//\\/\\\\}
    d=$(printf "%b." "${d//%/\\x}")
    [ "$(keylabel "${d%.}")" != "$l" ] || return 0
  fi
  printf %s "$l"
}
`

// blockerListScript lists task $1's own blocker beads in run $2 (bound
// blocker key ID $3 for the ones filed before the record), open and closed,
// as bd prints them: run_blockers, which finds them by their record through
// the task's blocks edges and the blocker label, never by key label text
// (sw-xjwn slice 5b). It exits 3 when those disagree and 4 on an unreadable
// record (decodeBlockerList's typed errors).
//
// A successor or forked run has its own run id, so it never finds the
// blockers of the run it continues: it files a fresh blocker with the
// current cause, deliberately (blockerKey), and the earlier run's blocker is
// a prerequisite it does not own (refixFactsScript).
const blockerListScript = keyLabelSH + runBlockersSH + `set -o pipefail
run_blockers "$1" "$2" "$3"`

// blockerList is the task's blocker beads read (blockerListScript).
func blockerList() wf.Observation[shell.Result] {
	return shell.Observe(shell.RunWith("bash", "-c", blockerListScript, "blocker-list", wf.Template("{id}"), wf.Template("{run}"), wf.Template(blockerKeyID())).InTemplate(wf.Template("{integrationWorktree}")))
}

// errBlockerUncertain is a task whose blocks edges and blocker records name
// different blockers of this run: the run cannot tell which is its blocker
// and picks none.
var errBlockerUncertain = errors.New("blocker uncertain")

// decodeBlockerList decodes blockerListScript's output; a failed read is an error.
func decodeBlockerList(r shell.Result) ([]bd.Issue, error) {
	switch r.Exit {
	case 0:
	case 3:
		return nil, fmt.Errorf("%w: %s", errBlockerUncertain, strings.TrimSpace(r.Stderr))
	case 4:
		return nil, fmt.Errorf("%w: %s", errSPData, strings.TrimSpace(r.Stderr))
	default:
		return nil, fmt.Errorf("blocker-list exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	var rows []struct {
		ID          string          `json:"id"`
		Title       string          `json:"title"`
		Description string          `json:"description"`
		Status      string          `json:"status"`
		Labels      []string        `json:"labels"`
		Metadata    json.RawMessage `json:"metadata"`
	}
	if strings.TrimSpace(r.Stdout) != "" {
		if err := json.Unmarshal([]byte(r.Stdout), &rows); err != nil {
			return nil, fmt.Errorf("blocker-list: %w", err)
		}
	}
	out := make([]bd.Issue, 0, len(rows))
	for _, b := range rows {
		out = append(out, bd.Issue{ID: b.ID, Title: b.Title, Description: b.Description, Status: bd.Status(b.Status), Labels: b.Labels, Metadata: b.Metadata})
	}
	return out, nil
}

// blockerDescription is the blocker bead's body, read first by the run's
// Triage step and then, when triage cannot settle it, by the person who clears
// it (section B2 of the escalation-and-recovery plan): the cause verbatim,
// what to do, and how the run resumes once it is closed. It is prose: the run
// reads the task, the run and the cause from the bead's record
// (blockerMetadata), never from this text.
const blockerDescription = "This bead blocks task {id}. The cause, as the run recorded it:\n\n" +
	"{reason}\n\n" +
	"The cause above says what blocked the step and what the step needs. The run's triage step reads it first and " +
	"re-dispatches {id} with a clarification when the plan, the spec and the beads settle it.\n\n" +
	"What to do: when the task stays held, supply what the cause names (grant the access, approve the action or " +
	"decide the scope), or amend the task bead {id} with what its implementer needs. When triage escalated the " +
	"task, the decision or dependency it names is a comment on {id} (bd comments {id}). Then close this bead: it " +
	"blocks {id}, so closing it makes {id} ready again.\n\n" +
	"Resume: close this bead; {id} is offered at the coordinator's next `next` while the run is going, or by " +
	"the run's own `super run` command if the run has ended (it continues as a successor from its code phase)."

// taskChild is the per-task loop the Round Map instantiates for each ready
// bead: implementer, task review, one fix pass, a single-flight merge (a
// conflicting merge aborts and takes one Rebase pass, then merges again),
// close; INVALID review, failed dispatches and a merge that does not land go to a
// blocker bead and one triage pass. A blocked agent calls `wf failed --class
// blocked` instead of submitting a typed status; every agent state routes that
// class to the blocker path (Triage straight to BlockerEdge: held).
// taskFixFindings packs both lists into the historical task result field.
// A result from before the marker defaults to the original dispute route.
func (o codeFixOut) taskFixFindings(brief codeBriefOut, review codeReviewVerdict) []codeDispute {
	findings := slices.Clone(o.Disputes)
	for i := range findings {
		findings[i].Unfinished = false
	}
	for _, report := range o.Unfinished {
		report.Unfinished = true
		findings = append(findings, report)
	}
	entry, seq := brief.fixEntry()
	for i := range findings {
		findings[i].FixEntry, findings[i].FixSeq = entry, seq
		findings[i].ReviewReason = ""
		if review.Verdict == verdictNeedsFix {
			findings[i].ReviewReason = review.Reason
		}
	}
	return findings
}

func (b codeBriefOut) fixEntry() (string, int) {
	if !strings.HasPrefix(b.Title, "fix-code-") {
		return "", 0
	}
	if b.Entry != nil {
		return b.Entry.Ref, b.Entry.Seq
	}
	links := reEntryLine.FindAllStringSubmatch(b.Description, -1)
	if len(links) != 1 {
		return "", 0
	}
	seq, err := strconv.Atoi(links[0][2])
	if err != nil {
		return links[0][1], 0
	}
	return links[0][1], seq
}

func taskChild() wf.Child[TaskItem, TaskResult] { return buildTask(false) }

func buildTask(requireObligation bool) wf.Child[TaskItem, TaskResult] {
	d := wf.New("task")
	d.OnFailureAs(wf.Uncertain, wf.Blocked) // sw-478p: an undecidable effect takes the state's Blocked route
	verdicts := wf.NewEnum(d, "review-verdict", verdictClean, verdictNeedsFix, verdictInvalid).
		Describe(verdictClean, "No ❌ item and no Critical or Important issue; the reviewed head merges as is.").
		Describe(verdictNeedsFix, "Any ❌ item or Critical or Important issue, including a requested change that was not delivered; reason lists them for the fix pass.").
		Describe(verdictInvalid, "The review could not be made, such as an unresolved base or head or a missing review package; reason says what failed and what the review needs.")
	fixes := wf.NewEnum(d, "fix-status", fixDone, fixDisputed).
		Describe(fixDone, "You have a head you can land; any findings you dispute or could not finish are listed in disputes or unfinished.").
		Describe(fixDisputed, "You changed nothing and dispute every finding; head stays the reviewed head.")
	rebasesE := wf.NewEnum(d, "rebase-status", rebaseDone, rebaseSuperseded).
		Describe(rebaseDone, "The task branch is rebased onto onto and head is a task commit that descends from it.").
		Describe(rebaseSuperseded, "The rebase left no task commit because onto already carries the task's change; head equals onto and by names the commit that carries it.")
	wf.NewEnum(d, "triage-verdict", triageResolve, triageEscalate).
		Describe(triageResolve, "The task can proceed now on a re-dispatch with the clarification in detail.").
		Describe(triageEscalate, "The blocker needs the user: a decision the user owns, a new requirement, a dependency outside this tree, a permission the run lacks, or a requirement conflict.")
	wf.NewEnum(d, "conflict-finish-check", conflictFinishBuild, conflictFinishSmoke)
	closes := wf.NewEnum(d, "close-kind", closeMerged, closeAlready, closeSuperseded)
	mergeLock := d.Lock("merge", wf.LockRunKey)
	// resolves rises on the Triage RESOLVE edge, the entry edge of each later
	// implementation pass; rebases is zeroed with it.
	resolves := d.Counter("resolves")
	quarantines := d.Counter("quarantines") // the RESOLVE-used edge into BlockerEdge
	// rebases rises on the Merge -> Rebase edge: one conflict rebase per
	// implementation pass, zeroed with resolves.
	rebases := d.Counter("rebases", wf.ScopedTo(resolves))
	// buildFixes rises on the BuildReset -> Rebase edge: a red integration
	// build after the merge is its own fix item (spw-x5r), with one rebase
	// that fixes the build per implementation pass, apart from the conflict
	// budget, zeroed with resolves.
	buildFixes := d.Counter("build-fixes", wf.ScopedTo(resolves))
	// rebaseRetries rises on Rebase's failed-attempt edge into RebaseCleanup:
	// the second failure of a pass ends at the Blocker.
	rebaseRetries := d.Counter("rebase-retries", wf.ScopedTo(resolves))
	// failedAt[stage] rises on each edge into Blocker from that stage, so the
	// Blocker names the stage that failed in this implementation pass.
	failedStages := []string{"Implement", "Review", "Fix", "Rebase", "Merge", "Build"}
	failedAt := map[string]wf.Counter{}
	for _, st := range failedStages {
		failedAt[st] = d.Counter("failed-"+st, wf.ScopedTo(resolves))
	}
	// blockedAt[stage] rises on each Blocked route into Blocker: the agent of
	// that stage failed with `wf failed --class blocked` (its reason says what
	// blocked it and what it needs), or its step was settled blocked.
	blockedStages := []string{"Implement", "Review", "Fix", "Rebase"}
	blockedAt := map[string]wf.Counter{}
	for _, st := range blockedStages {
		blockedAt[st] = d.Counter("blocked-"+st, wf.ScopedTo(resolves))
	}

	type (
		TaskBrief           struct{}
		TaskPrepare         struct{}
		Implement           struct{}
		ReviewPackage       struct{}
		Review              struct{}
		Fix                 struct{}
		Rebase              struct{}
		MergeGuard          struct{}
		Merge               struct{}
		BuildCheck          struct{}
		BuildReset          struct{}
		Close               struct{}
		Blocker             struct{}
		BlockerEdge         struct{}
		Triage              struct{}
		TaskDone            struct{}
		TaskAlready         struct{}
		TaskBlocked         struct{}
		TaskQuarantined     struct{}
		TaskClosedElsewhere struct{}
		ClosedCheck         struct{} // last: local type numbers carry over
		ClosedReopen        struct{}
		ClosedUnmerged      struct{}
		TaskLeftClosed      struct{}
		RebaseReset         struct{}
		RebaseCleanup       struct{}
	)

	// TaskBrief is the start state: it reads the bead the implementer works from.
	brief := wf.NewCompute[TaskBrief](d, func(c wf.Ctx) (codeBriefOut, error) {
		b, err := wf.Observed(c, bd.Show(wf.InputOf[TaskItem](c).ID))
		return briefFromBead(b), err
	})
	brief.Observes(bd.Show("{id}"))
	// TaskPrepare names the task worktree and the integration tip it is cut
	// from. Its workdir becomes the {workdir} of every agent of this child.
	slug := d.Param("slug")
	prepare := wf.NewCompute[TaskPrepare](d, func(c wf.Ctx) (codePrepared, error) {
		tip, err := wf.Observed(c, git.RevParse("{worktree}", "HEAD"))
		wt := strings.ReplaceAll(taskWorktreePath, "{slug}", c.Param(slug)) + wf.InputOf[TaskItem](c).ID
		return codePrepared{Workdir: wt, TaskWorktree: wt, TaskBase: tip, IntegrationBranch: topSkillBranchPrefix + c.Param(slug)}, err
	})
	prepare.Observes(git.RevParse("{worktree}", "HEAD"))
	// Every reader and rewriter of the integration tip holds mergeLock: Merge,
	// BuildCheck and BuildReset rewrite it, and TaskPrepare's tip observation is
	// the base a task worktree is cut from, so a sibling never starts from a red
	// merge BuildReset is about to discard. The worktree cut rides TaskPrepare's
	// outgoing edge after the lock is released, which is safe: it cuts at the
	// fixed {taskBase} SHA.
	wf.Hold(prepare, mergeLock)
	impl := wf.NewAgent[Implement, codeImplOut](d).Dispatch(wf.ModelTier(wf.TierStandard)).GitAuthority(GitAuthorityFor())
	// The implementer's evidence goes to an allocated directory under the
	// run's records, outside every worktree: evidence left in the task
	// worktree made Close's worktree remove refuse it (h3c ju3.1, ju3.17).
	wf.NewArtifact[string](impl, "evidence").Optional()
	// The workflow builds the review package the reviewer reads, in the task
	// worktree, so no agent runs a skill script (a command a permission
	// checker cannot match as one program).
	reviewPkg := Invoke[ReviewPackage](d, ReviewPackageScript, slices.Concat(reviewExcludeFlags(), reviewImportFlags(), []string{taskAbs("brief.md"), "{taskBase}", "{head}", taskAbs("diff.patch")})...)
	reviewPkg.Cmd.In("{workdir}") // the task worktree
	review := wf.NewAgent[Review, codeReviewVerdict](d).Dispatch(wf.ModelTier(wf.TierStandard))
	fix := wf.NewAgent[Fix, codeFixOut](d).Dispatch(wf.ModelTier(wf.TierStandard)).GitAuthority(GitAuthorityFor())
	rebase := wf.NewAgent[Rebase, codeRebaseOut](d).Dispatch(wf.ModelTier(wf.TierStandard)).GitAuthority(GitAuthorityFor())
	// The Rebase agent reads the tip it rebases onto, so it holds the lock too.
	// The lock carries across BuildReset -> Rebase -> Merge and Merge -> Rebase,
	// because each target holds it. Accepted cost: a rebase serializes the merges
	// behind it. Rebases are rare (a conflict or a red build).
	wf.Hold(rebase, mergeLock)
	// The containment check runs in the integration worktree: {workdir} is the
	// task worktree, where HEAD is task-{id} and the check would always pass.
	// It tests {head}, the accepted head the edge's git.Merge merged, never
	// task-{id}, which an agent may have moved after done.
	integrationBranch := topSkillBranchPrefix + "{slug}"
	merge := wf.NewCommand[Merge](d, "git", "merge-base", "--is-ancestor", "{head}", "refs/heads/"+integrationBranch).In("{integrationWorktree}")
	// MergeGuard re-reads the bead before every merge (item 81): one closed
	// outside the run while the task worked (another agent, a human) goes to
	// ClosedCheck, which counts it done only when its work is integrated. It
	// is a compute, so its read is journaled and replays on resume.
	mergeGuard := wf.NewCompute[MergeGuard](d, func(c wf.Ctx) (bool, error) {
		b, err := wf.Observed(c, bd.Show("{id}"))
		return b.Status == bd.Closed, err
	})
	mergeGuard.Observes(bd.Show("{id}"))
	// ClosedCheck tests the accepted head against the integration tip, in the
	// integration worktree like Merge's containment check.
	closedCheck := wf.NewCommand[ClosedCheck](d, "git", "merge-base", "--is-ancestor", "{head}", "refs/heads/"+integrationBranch).In("{integrationWorktree}")
	// It reads the integration tip, so it holds the merge lock like every
	// other reader: a sibling's red merge that carries {head} is reset by
	// BuildReset under the same lock, never between this read and its use.
	wf.Hold(closedCheck, mergeLock)
	// ClosedReopen reopens the bead only while it is still closed: a bead a
	// person changed since (deferred, say) is not overwritten.
	closedReopen := wf.NewCommand[ClosedReopen](d, "bd", "update", "{id}", "--status", "open", "--if-status", "closed").In("{integrationWorktree}")
	closedAnswers := wf.NewEnum(d, "closed-unmerged", externalLeave, externalReopenAns)
	closedUnmerged := wf.NewGate[ClosedUnmerged, externalChangeAnswer](d,
		"This task's bead was closed outside the run before its reviewed work was merged (run.md lists it under externalChange). Nothing shows whether a child closed it by mistake or a person cancelled it. Leave it closed and unmerged, or reopen it and merge the work?",
		closedAnswers, wf.PolicyAnswerable)
	leftClosed := wf.NewTerminal[TaskLeftClosed](d, wf.Stopped)
	wf.Yield(leftClosed, func(c wf.Ctx) TaskResult {
		return TaskResult{Status: TaskQuarantinedStatus, Head: wf.OutputOf(c, impl).Head, Disputes: wf.OutputOf(c, fix).taskFixFindings(wf.ComputedOf(c, brief), wf.OutputOf(c, review))}
	})
	wf.Hold(merge, mergeLock)
	// The containment check below owns the outcome of the git.Merge on the edges
	// into Merge: only its exit 0 counts as merged.
	// BuildCheck builds the integration tip the merge produced, in the same
	// integration worktree and under the same lock (the lock carries from Merge).
	// BuildReset discards a red merge by its first parent. Both are fork-side
	// (spec III); the build is opt-in through build-command.
	buildCmd := d.Param(BuildParam)
	buildCheck := wf.NewCommand[BuildCheck](d, "bash", "-c", "{build-command}").In("{integrationWorktree}")
	wf.Hold(buildCheck, mergeLock)
	buildReset := wf.NewCommand[BuildReset](d, "bash", "-c", buildResetScript, "build-reset", "{head}", inRecords(taskFile("build-{head}.log"))).In("{integrationWorktree}")
	wf.Hold(buildReset, mergeLock)
	rebaseReset := wf.NewCommand[RebaseReset](d, "bash", "-c", taskRebaseResetScript, "rebase-reset",
		wf.PathTemplate("{taskWorktree}"), wf.PathTemplate("{workspace}"), "task-{id}", "{head}").In("{workdir}")
	wf.Hold(rebaseReset, mergeLock)
	// RebaseCleanup also keeps the cause of a blocked Rebase for the Blocker: it
	// is entered on Rebase's Blocked route, so {blockedCause} is the agent's
	// BLOCKED_* reason here (and "" after a failed attempt), and is gone by the
	// time the Blocker computes. The script writes it to rebaseBlockedFile.
	rebaseCleanup := wf.NewCommand[RebaseCleanup](d, "bash", "-c", taskRebaseResetScript, "rebase-reset",
		wf.PathTemplate("{taskWorktree}"), wf.PathTemplate("{workspace}"), "task-{id}", "{head}", inRecords(rebaseBlockedFile), taskWorktreeMarkValue).
		Stdin("{blockedCause}").In("{workdir}")
	wf.Hold(rebaseCleanup, mergeLock)
	// The build-output write on the red edge into BuildReset is checked by
	// BuildReset's own script, which leaves a stub log when the write failed.
	closeBead := wf.NewCompute[Close](d, func(c wf.Ctx) (codeCloseKind, error) {
		switch {
		case wf.OutputOf(c, impl).Status == implAlreadyMerged:
			return closeAlready, nil
		case wf.OutputOf(c, rebase).Status == rebaseSuperseded:
			// A superseded rebase ends the task: no pass follows it, so the
			// latest rebase output is this pass's.
			return closeSuperseded, nil
		}
		return closeMerged, nil
	})
	// The task's blocker beads in this run (by the key label the runtime
	// stamps): Blocker reuses one that carries the same cause, BlockerEdge
	// edges the task on it.
	blockerBead := blockerList()
	blocker := wf.NewCompute[Blocker](d, func(c wf.Ctx) (codeBlockerOut, error) {
		// What the failing stage left behind, where the run kept it: an
		// unreadable or absent file leaves that part of the reason out.
		var ev blockerEvidence
		if r, err := wf.Observed(c, rebaseBlockedCause); err == nil && r.Exit == 0 {
			ev.rebaseBlocked = strings.TrimSpace(r.Stdout)
		}
		if r, err := wf.Observed(c, buildOutputRead); err == nil && r.Exit == 0 {
			ev.buildOutput = strings.TrimSpace(r.Stdout)
		}
		// An INVALID verdict of this pass's review: Review accepts only the
		// head this pass's Implement reported.
		if rv := wf.OutputOf(c, review); rv.Verdict == verdictInvalid && rv.Head == wf.OutputOf(c, impl).Head {
			ev.invalidReview = reasonOr(rv.Reason, "the reviewer gave no reason")
		}
		out := codeBlockerOut{Reason: blockerReason(c, blockedStages, failedStages, blockedAt, failedAt, ev)}
		// An unreadable tracker files the bead as before: a duplicate is
		// better than a blocker the human never sees.
		if r, err := wf.Observed(c, blockerBead); err == nil {
			if beads, err := decodeBlockerList(r); err == nil {
				if b, ok := blockerFor(beads, out.Reason); ok {
					out.Known = b.ID
				}
			}
		}
		return out, nil
	}).Observes(blockerBead, rebaseBlockedCause, buildOutputRead)
	triage := wf.NewAgent[Triage, codeTriageOut](d).Dispatch(wf.ModelTier(wf.TierStrong), wf.Effort("high"))

	merged := wf.NewTerminal[TaskDone](d, wf.Success)
	// Report the accepted task range. A conflict or build-fix rebase changes
	// both ends. Otherwise the task's cut base stays fixed through Review and Fix.
	wf.Yield(merged, func(c wf.Ctx) TaskResult {
		base, head := wf.ComputedOf(c, prepare).TaskBase, wf.OutputOf(c, impl).Head
		briefOut, reviewOut := wf.ComputedOf(c, brief), wf.OutputOf(c, review)
		switch {
		case c.Count(rebases) > 0 || c.Count(buildFixes) > 0:
			accepted := wf.OutputOf(c, rebase)
			base, head = accepted.Onto, accepted.Head
		case reviewOut.requiresFix(requireObligation):
			head = wf.OutputOf(c, fix).Head
		}
		fixReview := reviewOut
		if requireObligation {
			fixReview = reviewOut.forFix()
		}
		result := TaskResult{Status: TaskMergedStatus, Base: base, Head: head, Disputes: wf.OutputOf(c, fix).taskFixFindings(briefOut, fixReview)}
		if entry, seq := briefOut.fixEntry(); entry != "" && seq > 0 {
			result.Review = TaskLandingReview{Entry: entry, AttemptSeq: seq, Head: reviewOut.Head, Verdict: fixReview.Verdict}
		}
		return result
	})
	already := wf.NewTerminal[TaskAlready](d, wf.Success)
	wf.Yield(already, func(c wf.Ctx) TaskResult {
		return TaskResult{Status: TaskAlreadyMergedStatus, Head: wf.OutputOf(c, impl).Head, Disputes: wf.OutputOf(c, fix).taskFixFindings(wf.ComputedOf(c, brief), wf.OutputOf(c, review))}
	})
	blockedT := wf.NewTerminal[TaskBlocked](d, wf.Stopped)
	wf.Yield(blockedT, func(c wf.Ctx) TaskResult {
		return TaskResult{Status: TaskBlockedStatus, Head: wf.OutputOf(c, impl).Head, Disputes: wf.OutputOf(c, fix).taskFixFindings(wf.ComputedOf(c, brief), wf.OutputOf(c, review))}
	})
	// A conflict delivers typed evidence to the Map. Its domain status keeps it
	// outside the set of landed tasks.
	conflictT := wf.NewTerminal[TaskRequirementConflict](d, wf.Success)
	wf.Yield(conflictT, func(c wf.Ctx) TaskResult {
		return TaskResult{Status: TaskRequirementConflictStatus, Head: wf.OutputOf(c, impl).Head,
			RequirementConflict: wf.OutputOf(c, triage).RequirementConflict}
	})

	closedElsewhere := wf.NewTerminal[TaskClosedElsewhere](d, wf.Success)
	wf.Yield(closedElsewhere, func(c wf.Ctx) TaskResult {
		return TaskResult{Status: TaskClosedElsewhereStatus, Head: wf.OutputOf(c, impl).Head, Disputes: wf.OutputOf(c, fix).taskFixFindings(wf.ComputedOf(c, brief), wf.OutputOf(c, review))}
	})
	quarantined := wf.NewTerminal[TaskQuarantined](d, wf.Stopped)
	wf.Yield(quarantined, func(c wf.Ctx) TaskResult {
		return TaskResult{Status: TaskQuarantinedStatus, Head: wf.OutputOf(c, impl).Head, Disputes: wf.OutputOf(c, fix).taskFixFindings(wf.ComputedOf(c, brief), wf.OutputOf(c, review))}
	})

	// A failed external effect on these edges stops the edge, and the source
	// takes its Blocked route: a worktree that was not cut leaves the task
	// blocked; a missing diff and a bead that did not close are what the blocker
	// and its triage exist for, except the blocker bead itself, whose failure
	// leaves the task blocked.
	blockerEdge := wf.NewCompute[BlockerEdge](d, func(c wf.Ctx) (codeBlockerEdgeOut, error) {
		r, err := wf.Observed(c, blockerBead)
		if err != nil {
			return codeBlockerEdgeOut{}, err
		}
		beads, err := decodeBlockerList(r)
		if err != nil {
			return codeBlockerEdgeOut{}, err
		}
		b, ok := blockerFor(beads, wf.ComputedOf(c, blocker).Reason)
		if !ok {
			if len(beads) == 0 {
				return codeBlockerEdgeOut{}, fmt.Errorf("no blocker bead under key %s", blockerKeyID())
			}
			b = beads[0]
		}
		return codeBlockerEdgeOut{BlockerID: b.ID, Reopen: b.Status == bd.Closed,
			Quarantine: c.Count(quarantines) > 0}, nil
	}).Observes(blockerBead)

	// TaskBrief: an unavailable bd read retries on the ReadyProbe schedule; the
	// task then settles blocked with the Unavailable class, which RoundEnd
	// counts as a swallowed null rather than a blocked task.
	brief.Retry(wf.Attempts(3, brief.To(blockedT, "bd show failed x3")).
		OnClassBackoff(wf.Unavailable, brief.To(blockedT, "bd show unavailable after backoff"),
			30*time.Second, time.Minute, 2*time.Minute))
	brief.ThenTo(prepare, "brief read")

	// TaskPrepare: cut the task worktree and branch and write the brief, both
	// keyed so a retry after a crash repeats nothing.
	prepare.Retry(wf.Attempts(3, prepare.To(blockedT, "git rev-parse failed x3")).
		OnClassBackoff(wf.Unavailable, prepare.To(blockedT, "git rev-parse unavailable after backoff"),
			30*time.Second, time.Minute, 2*time.Minute).
		OnClass(wf.Blocked, prepare.To(blockedT, "task worktree or brief not written: blocked")))
	toImpl := prepare.To(impl, "task worktree prepared").With(
		taskLeftovers(),
		// The cut and its mark are one step, so the mark names the registration
		// this run created; the adapter's effect follows it (taskWorktreeMark).
		taskWorktreeMark(),
		git.WorktreeAddOrRecut(wf.KeyOf("task-worktree", "{id}"), "{taskWorktree}", "task-{id}", "{taskBase}"),
		// Strip old digests at rendering, including descriptions already in the journal.
		shell.Effect(wf.KeyOf("task-brief", "{id}"), shell.RunWith("bash", "-c", taskBriefScript,
			"_", effectRecordPath(taskFile("brief.md"))).WithStdin("# {id}: {title}\n\n{description}\n")))
	prepare.Then(toImpl)

	// Implement: ALREADY_MERGED is close-only. Read the task's current bead
	// for dispatch, including when its original brief was journaled before adoption.
	dispatchBrief := wf.ObservedAs("TaskBrief", bd.Show("{id}"), func(b bd.Issue) (string, error) {
		body, err := json.Marshal(briefFromBead(b))
		return string(body), err
	})
	impl.Spec(tieredPromptFile(taskState(d, "Implement"), SkillPrompt("super-code/implementer-prompt.md"), append([]wf.Input{wf.ChildInput(), dispatchBrief, runBriefInput(briefImplementer)}, implementerParams()...)...),
		wf.Attempts(2, impl.To(blocker, "implementer failed twice").With(failedAt["Implement"].Inc())).
			OnClass(wf.Blocked, impl.To(blocker, "implementer blocked").With(blockedAt["Implement"].Inc())),
		commitSubmissionCheck("head", taskCommitWorktree, func(o codeImplOut) (string, string) {
			if o.Status == implAlreadyMerged {
				return o.Head, taskIntegrationRef
			}
			return o.Head, "HEAD"
		}, codeImplOut{Status: implDone, Head: checkExampleHead}, codeImplOut{Status: implDone}),
		unverifiedCheck(func(o codeImplOut) []string { return o.Unverified }, codeImplOut{Status: implDone, Head: checkExampleHead, Unverified: []string{unverifiedExample}}, codeImplOut{Status: implDone, Head: checkExampleHead, Unverified: []string{"macOS not checked"}}))
	// A task that patched files under an imported tree records them for every
	// later review and scope read (sw-n892): self-attested, unioned with
	// what history and the offline reproduction show.
	// The status enum is registered for the output schema; Route below reads
	// the status itself.
	wf.NewEnum(d, "impl-status", implDone, implAlreadyMerged).
		Describe(implDone, "The task is done and committed at head, including a verification-only completion and a review re-entry whose branch already holds the implementation.").
		Describe(implAlreadyMerged, "The workspace setup reported the task already merged, so you returned early without implementing.")
	implemented := impl.To(reviewPkg.Cmd, "implemented")
	alreadyMerged := impl.To(closeBead, "already merged: close only")
	impl.Route(func(o codeImplOut, _ wf.Ctx) wf.Edge[Implement] {
		switch {
		case o.Status == implAlreadyMerged:
			return alreadyMerged
		case len(o.Patched) > 0:
			return implemented.With(importPatchedEffect(o.Patched))
		}
		return implemented
	}, implemented, implemented.With(importPatchedDeclared()), alreadyMerged)

	// ReviewPackage: a built package goes to review. An empty range (or a
	// head that does not descend from the task base: the script gives both
	// the same exit) is no review. A verification-only task, which commits
	// nothing, is reviewed without a package, in its declared form only: the
	// reported head is the task base. Any other, a verification-only report
	// at another head included, is the INVALID the reviewer used to return,
	// decided here without dispatching one.
	pkgVerification := reviewPkg.To(review, "verification-only: reviewed without a package")
	pkgEmpty := reviewPkg.To(blocker, "empty review range: nothing to review (INVALID)").With(failedAt["Review"].Inc())
	reviewPkg.Route(
		wf.On(ReviewPackageOK, reviewPkg.To(review, "review package built")),
		wf.On(ReviewPackageBadInput, reviewPkg.To(blocker, "review package: bad input").With(failedAt["Review"].Inc())),
		wf.OnRoute(ReviewPackageEmptyRange, func(c wf.Ctx) wf.Edge[ReviewPackage] {
			if o := wf.OutputOf(c, impl); o.CompletionKind == completionVerificationOnly && o.Head == wf.ComputedOf(c, prepare).TaskBase {
				return pkgVerification
			}
			return pkgEmpty
		}, pkgVerification, pkgEmpty),
	)

	// Review: an INVALID verdict is a valid answer (the reviewer could not
	// review, and says why). It routes on its case edge to the Blocker, whose
	// reason carries the reviewer's Reason, so Triage reads what the review
	// needs. A refused done spends the attempt (C5) and the state's own Retry
	// applies: one re-dispatch, and a second failed attempt exhausts to Blocker.
	// Each visit of Review (one per implementation pass) gets a fresh budget,
	// and a RESOLVE starts a new pass. Triage's MaxVisits(Const(1)) bounds the
	// passes to two; CLEAN goes to MergeGuard, whose edge into Merge carries
	// the keyed git.Merge effect, which runs under the merge lock because Merge
	// Holds it (wf.Hold: effects on an edge into a held state run under its
	// locks); NEEDS_FIX gets the one fix pass.
	review.Spec(tieredPromptFile(taskState(d, "Review"), SkillPrompt("super-code/task-reviewer-prompt.md"), append([]wf.Input{wf.ChildInput(), runBriefInput(briefReviewer), wf.Out(impl), wf.Bound("REQUIRE_OBLIGATION", strconv.FormatBool(requireObligation))}, reviewerParams()...)...),
		wf.Attempts(2, review.To(blocker, "review failed twice or INVALID twice").With(failedAt["Review"].Inc())).
			OnClass(wf.Blocked, review.To(blocker, "reviewer blocked").With(blockedAt["Review"].Inc())),
		// The form of an INVALID verdict: it says why the review could not
		// happen, which is all the Blocker and Triage have to act on.
		wf.Checkf("review-invalid-has-reason", func(o codeReviewVerdict, _ wf.Ctx) error {
			if o.Verdict == verdictInvalid && strings.TrimSpace(o.Reason) == "" {
				return fmt.Errorf("INVALID needs a reason: what could not be reviewed, the command or file that failed and its output, and what the review needs")
			}
			return nil
		}).Accepts(codeReviewVerdict{Verdict: verdictInvalid, Reason: "diff.patch lists no files"}).
			Accepts(codeReviewVerdict{Verdict: verdictClean}).
			Refuses(codeReviewVerdict{Verdict: verdictInvalid}, "INVALID needs a reason: what could not be reviewed, the command or file that failed and its output, and what the review needs"),
		// review-head-is-implemented below pins the head to the implementation
		// head the task accepted.
		taskHeadCheck(func(o codeReviewVerdict) string { return o.Head }, codeReviewVerdict{Verdict: verdictClean, Head: checkExampleHead}, codeReviewVerdict{Verdict: verdictClean}),
		// Review is entered only from Implement: the head it reviewed must be
		// the implementation head the task accepted, not a later commit.
		wf.Checkf("review-head-is-implemented", func(o codeReviewVerdict, c wf.Ctx) error {
			if want := wf.OutputOf(c, impl).Head; o.Head != want {
				return fmt.Errorf("review head %q is not the accepted implementation head %q", o.Head, want)
			}
			return nil
		}).Accepts(codeReviewVerdict{Verdict: verdictClean, Head: checkExampleHead}, wf.ExampleOutputOf(impl, codeImplOut{Status: implDone, Head: checkExampleHead})).
			Refuses(codeReviewVerdict{Verdict: verdictClean, Head: checkExampleBase}, `review head "2222222222222222222222222222222222222222" is not the accepted implementation head "1111111111111111111111111111111111111111"`, wf.ExampleOutputOf(impl, codeImplOut{Status: implDone, Head: checkExampleHead})))
	type AdmittedTaskReview struct{}
	var fixTarget wf.State = fix
	fixReviewInput := wf.Out(review)
	if requireObligation {
		admitted := wf.NewCompute[AdmittedTaskReview](d, func(c wf.Ctx) (codeReviewVerdict, error) {
			return wf.OutputOf(c, review).forFix(), nil
		})
		admitted.ThenTo(fix, "admitted demands")
		fixTarget = admitted
		fixReviewInput = wf.Out(admitted)
	}
	review.RouteCases(wf.Cases(func(o codeReviewVerdict) codeVerdict {
		if o.Verdict == verdictNeedsFix && !o.requiresFix(requireObligation) {
			return verdictClean
		}
		return o.Verdict
	}, verdicts,
		wf.On(verdictClean, review.To(mergeGuard, "clean")),
		wf.On(verdictNeedsFix, review.To(fixTarget, "needs fix")),
		// INVALID: the Blocker's reason carries the reviewer's Reason. The label
		// predates the routing (an INVALID was once refused at submission) and is
		// kept so the edge inventory and held runs keep their edge.
		wf.On(verdictInvalid, review.To(blocker, "INVALID (refused before routing)").With(failedAt["Review"].Inc())),
	))

	// Fix: the only fix pass; it merges after without another review. Its
	// reported head is the {head} the merge lands.
	fix.Spec(tieredPromptFile(taskState(d, "Fix"), SkillPrompt("super-code/implementer-prompt.md"), append([]wf.Input{wf.ChildInput(), wf.As("Review", fixReviewInput), runBriefInput(briefFixer)}, implementerParams()...)...),
		wf.Attempts(2, fix.To(blocker, "fix failed twice").With(failedAt["Fix"].Inc())).
			OnClass(wf.Blocked, fix.To(blocker, "fix blocked").With(blockedAt["Fix"].Inc())),
		taskHeadCheck(func(o codeFixOut) string { return o.Head }, codeFixOut{Status: fixDone, Head: checkExampleHead}, codeFixOut{Status: fixDone}),
		// The form of a fix's disputes: a disputed answer lists at least one,
		// and every dispute names its finding and its reason. Whether the head
		// moved is the fixer's to say: a fix that only resolved findings in the
		// report, or declined them, returns fixed with the reviewed head.
		unverifiedCheck(func(o codeFixOut) []string { return o.Unverified }, codeFixOut{Status: fixDone, Head: checkExampleHead, Unverified: []string{unverifiedExample}}, codeFixOut{Status: fixDone, Head: checkExampleHead, Unverified: []string{"macOS not checked"}}),
		wf.Checkf("fix-disputes-have-reasons", func(o codeFixOut, _ wf.Ctx) error {
			if o.Status == fixDisputed && len(o.Disputes) == 0 {
				return fmt.Errorf("fix reports disputed but lists no dispute")
			}
			for _, d := range o.Disputes {
				if strings.TrimSpace(d.Finding) == "" || strings.TrimSpace(d.Reason) == "" {
					return fmt.Errorf("fix dispute %q has no reason: every dispute names its finding and why", d.Finding)
				}
			}
			return nil
		}).Accepts(codeFixOut{Status: fixDone, Head: checkExampleHead}).
			Refuses(codeFixOut{Status: fixDisputed, Head: checkExampleHead}, `fix reports disputed but lists no dispute`),
		wf.Checkf("unfinished-findings-have-reasons", func(o codeFixOut, _ wf.Ctx) error {
			if o.Status == fixDisputed && len(o.Unfinished) > 0 {
				return fmt.Errorf("a fix disputing every finding cannot also list unfinished findings; use fixed for a partial fix")
			}
			for _, u := range o.Unfinished {
				if strings.TrimSpace(u.Finding) == "" || strings.TrimSpace(u.Reason) == "" {
					return fmt.Errorf("unfinished finding %q must name the finding and why the fix did not land", u.Finding)
				}
				if slices.ContainsFunc(o.Disputes, func(d codeDispute) bool {
					return DisputeID("", d.Finding) == DisputeID("", u.Finding)
				}) {
					return fmt.Errorf("finding %q appears in both disputes and unfinished", u.Finding)
				}
			}
			return nil
		}).Accepts(codeFixOut{Status: fixDone, Head: checkExampleHead}).
			Refuses(codeFixOut{Status: fixDone, Head: checkExampleHead, Unfinished: []codeDispute{{Finding: "unbounded cache"}}}, `unfinished finding "unbounded cache" must name the finding and why the fix did not land`).
			Refuses(codeFixOut{Status: fixDone, Head: checkExampleHead,
				Disputes:   []codeDispute{{Finding: "unbounded cache", Reason: "the caller caps it"}},
				Unfinished: []codeDispute{{Finding: "unbounded cache", Reason: "did not add a cap"}},
			}, `finding "unbounded cache" appears in both disputes and unfinished`),
		// A fix's head is the reviewed head (nothing committed: evidence only,
		// declined or disputed) or the head of the fix commits made on top of
		// it. The task base is neither, unless the reviewed head is the base
		// (a verification-only task): merging it would land the base alone and
		// end the task merged without the reviewed change. This compares the
		// run's own reported values and reads no ancestry.
		wf.Checkf("fix-head-is-not-the-bare-task-base", func(o codeFixOut, c wf.Ctx) error {
			base, reviewed := wf.ComputedOf(c, prepare).TaskBase, wf.OutputOf(c, review).Head
			if o.Head == base && reviewed != base {
				return fmt.Errorf("fix head %q is the task base, not the reviewed head %q or a fix commit on it: report the reviewed head when you committed nothing, or the head `git rev-parse HEAD` prints after your fix commit", o.Head, reviewed)
			}
			return nil
		}).Accepts(codeFixOut{Status: fixDone, Head: checkExampleHead},
			wf.ExampleComputedOf(prepare, codePrepared{TaskBase: checkExampleBase}), wf.ExampleOutputOf(review, codeReviewVerdict{Verdict: verdictNeedsFix, Head: checkExampleHead})).
			Accepts(codeFixOut{Status: fixDone, Head: checkExampleBase},
				wf.ExampleComputedOf(prepare, codePrepared{TaskBase: checkExampleBase}), wf.ExampleOutputOf(review, codeReviewVerdict{Verdict: verdictNeedsFix, Head: checkExampleBase})).
			Refuses(codeFixOut{Status: fixDone, Head: checkExampleBase}, "fix head \"2222222222222222222222222222222222222222\" is the task base, not the reviewed head \"1111111111111111111111111111111111111111\" or a fix commit on it: report the reviewed head when you committed nothing, or the head `git rev-parse HEAD` prints after your fix commit",
				wf.ExampleComputedOf(prepare, codePrepared{TaskBase: checkExampleBase}), wf.ExampleOutputOf(review, codeReviewVerdict{Verdict: verdictNeedsFix, Head: checkExampleHead})))
	fix.RouteCases(wf.Cases(func(o codeFixOut) codeFixStatus { return o.Status }, fixes,
		wf.On(fixDone, fix.To(mergeGuard, "fixed")),
		// The task still merges the reported head. RoundEnd records the
		// disputed and unfinished findings.
		wf.On(fixDisputed, fix.To(mergeGuard, "disputed: nothing changed")),
	))

	// MergeGuard: an open bead merges; one closed elsewhere goes to
	// ClosedCheck (below). The
	// one keyed git.Merge rides on the edge into Merge, under the merge lock.
	// An attachment refusal goes to Blocker. If the merge itself is refused,
	// Merge checks the accepted head on the configured ref before rebasing.
	toMerge := mergeGuard.To(merge, "bead open: merge").OptionalRoutedBy("merge refused: Merge's containment check sends the unmerged task to Rebase, then to its blocker; an integration branch check refusal goes directly to the blocker").With(
		integrationAttach(wf.KeyOf("integration-attach", "{id}", "{head}"), "{integrationWorktree}", integrationBranch),
		integrationMerge(wf.KeyOf("merge", "{id}", "{head}"), "{worktree}", "{head}", "task-{id}", integrationBranch))
	notOurs := mergeGuard.To(closedCheck, "bead closed elsewhere: is the work integrated?")
	mergeGuard.Route(func(closed bool, _ wf.Ctx) wf.Edge[MergeGuard] {
		if closed {
			return notOurs
		}
		return toMerge
	}, toMerge, notOurs)

	// ClosedCheck: a bead closed outside the run counts as done only when the
	// accepted head is already on the integration branch. Otherwise the close
	// is a lifecycle write the run did not make (a child that closed its own
	// task, Code2 lf2-eoe.14) or a person's cancel, and nothing tells which:
	// ClosedUnmerged asks a person. On their reopen, ClosedReopen reopens the
	// bead while it is still closed and goes back to MergeGuard, which now
	// reads it open and takes the one merge edge. A reopen that fails or finds
	// the bead changed, or a bead closed again after one, goes to Blocker.
	// Only exit 1 (not an ancestor) authorizes a reopen; any other exit (128:
	// an unknown object) is a failed check and goes to Blocker. One visit per
	// implementation pass: a bead closed again after its reopen goes to
	// Blocker instead of being reopened twice.
	integrated := closedCheck.To(closedElsewhere, "closed elsewhere and integrated: done").With(blockerRetire(), parkLanded())
	// Not integrated: nothing shows whether a child closed it by mistake or a
	// person cancelled it, so a deliberate cancel is never merged over. The
	// task is recorded under externalChange in run.md and ClosedUnmerged asks
	// a person; an autonomous run leaves it closed and parks it.
	reopenClosed := closedCheck.To(closedUnmerged, "closed elsewhere, not integrated: record it and ask").With(
		shell.Effect(wf.KeyOf("closed-unmerged", "{id}", "{head}"),
			shell.RunWith("bash", "-c", externalRepairScript, "external-repair", "record", effectRecordPath(RunMDPath), "{id}=closed", runRecordScript).In("{integrationWorktree}")))
	checkFailed := closedCheck.To(blocker, "closed-elsewhere ancestry check failed").With(failedAt["Merge"].Inc())
	closedCheck.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[ClosedCheck] {
		switch r.Exit {
		case 0:
			// Integrated: the task's stated limitations are filed as on a
			// merge (vision A1), every integrated exit alike.
			return integrated.With(unverifiedBeads(wf.OutputOf(c, impl).Unverified, wf.OutputOf(c, fix).Unverified)...)
		case 1:
			return reopenClosed
		}
		return checkFailed
	}, integrated, integrated.With(unverifiedBead("{line}")), reopenClosed, checkFailed)
	wf.MaxVisits(wf.Const(1).Plus(wf.Count(resolves)), closedCheck.To(blocker, "closed outside the run again after a reopen").With(failedAt["Merge"].Inc()))
	// Exit 0 reopened it: MergeGuard reads it open and merges. Exit 13 (the
	// bead is no longer closed: a person changed it) and any other failure
	// go to Blocker, which a person resolves.
	toGuard := closedReopen.To(mergeGuard, "reopened: merge")
	changed := closedReopen.To(blocker, "the bead changed before the reopen").With(failedAt["Merge"].Inc())
	reopenErr := closedReopen.To(blocker, "reopening the bead failed").With(failedAt["Merge"].Inc())
	closedReopen.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[ClosedReopen] {
		switch r.Exit {
		case 0:
			return toGuard
		case 13:
			return changed
		}
		return reopenErr
	}, toGuard, changed, reopenErr)
	closedUnmerged.Answers(
		wf.On(externalLeave, closedUnmerged.To(leftClosed, "left closed and unmerged").Ends(wf.Stopped, endsHuman)),
		wf.On(externalReopenAns, closedUnmerged.To(closedReopen, "a person reopens it: merge")),
	)
	d.SetPolicy(wf.Policy(
		wf.PolicyAnswer(closedUnmerged, externalLeave, wf.Field(wf.Options[Options](d), func(o *Options) *bool { return &o.Autonomous }).Is(true)).
			Park("a task closed outside the run with its work unmerged was left closed; run.md lists it under externalChange"),
	))
	closedCheck.Retry(wf.Attempts(1, closedCheck.To(blocker, "closed-elsewhere check failed").With(failedAt["Merge"].Inc())).
		OnClass(wf.Blocked, closedCheck.To(blocker, "reopening a bead closed outside the run failed").With(failedAt["Merge"].Inc())))
	mergeGuard.Retry(wf.Attempts(3, mergeGuard.To(blocker, "bd show before merge failed x3").With(failedAt["Merge"].Inc())).
		OnClass(wf.Blocked, mergeGuard.To(blocker, "bd show before merge blocked").With(failedAt["Merge"].Inc())).
		OnClassBackoff(wf.Unavailable, mergeGuard.To(blocker, "bd show before merge unavailable after backoff").With(failedAt["Merge"].Inc()),
			30*time.Second, time.Minute, 2*time.Minute))

	// Merge: fail closed. The git.Merge effect on the edges in ran under the
	// merge lock; the containment check runs under the same lock, and only
	// its exit 0 counts as merged. A conflicting merge was aborted by the
	// runtime, so the integration worktree is clean: any other exit takes the
	// one Rebase pass of the implementation pass, else Blocker.
	//
	// A landed merge goes to BuildCheck when build-command is set; without it
	// this route skips BuildCheck and goes straight to Close.
	landed := merge.To(buildCheck, "merged and contained: build the integration tip")
	landedUnbuilt := merge.To(closeBead, "merged and contained; build not checked: no build-command")
	toRebase := merge.To(rebaseReset, "not merged: reset the task branch, then rebase it onto the integration branch").With(rebases.Inc())
	notMerged := merge.To(blocker, "not merged after a rebase").With(failedAt["Merge"].Inc())
	branchRefused := merge.To(blocker, "integration branch check failed: keep the task blocked").With(failedAt["Merge"].Inc())
	merge.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[Merge] {
		for _, e := range wf.EdgeOutcome(c).Effects {
			if e.Adapter == "shell" && (e.Outcome == "failed" || e.Outcome == "unavailable") {
				return branchRefused
			}
		}
		switch {
		case r.Exit == 0 && c.Param(buildCmd) == "":
			return landedUnbuilt
		case r.Exit == 0:
			return landed
		case onceLeft(c.Count(rebases)):
			return toRebase
		}
		return notMerged
	}, landed, landedUnbuilt, toRebase, notMerged, branchRefused)

	// BuildCheck: green closes the task. Red goes to BuildReset, the edge
	// carrying the build output for the Rebase agent (Commands have no result
	// accessor, so the Route hands the effect its own RunResult).
	buildGreen := buildCheck.To(closeBead, "integration tip builds")
	buildRed := buildCheck.To(buildReset, "integration tip does not build: reset the merge").Optional()
	buildCheck.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[BuildCheck] {
		if r.Exit == 0 {
			return buildGreen
		}
		return buildRed.With(persistBuildOutput(r))
	}, buildGreen, buildRed.With(persistBuildOutput(wf.RunResult{})))

	// BuildReset: one script, three outcomes (buildResetScript). Exit 0 is a
	// reset or an already-done reset: the tip no longer holds the merge, so the
	// task takes its one build-fix Rebase of the pass (its own budget: a
	// conflict rebase earlier in the pass does not spend it), with the build
	// output, else the Blocker. Any other exit leaves the tip alone and goes to
	// the Blocker.
	resetRebase := buildReset.To(rebaseReset, "build red: reset the task branch, then rebase it onto the reset tip and fix the build").With(buildFixes.Inc())
	resetBlocked := buildReset.To(blocker, "build red after a rebase, or the tip moved under the merge lock").With(failedAt["Build"].Inc())
	buildReset.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[BuildReset] {
		if r.Exit == 0 && onceLeft(c.Count(buildFixes)) {
			return resetRebase
		}
		return resetBlocked
	}, resetRebase, resetBlocked)

	// RebaseReset and RebaseCleanup: before the Rebase agent starts, task-{id}
	// is checked out at the accepted {head}, clean, with nothing in progress
	// (taskRebaseResetScript). RebaseReset is the pass's first entry, from Merge
	// or BuildReset: it checks only, moves and discards nothing, and anything
	// else (an operation in progress, a change, a tip past {head}) leaves the
	// worktree untouched and sends the task to the Blocker. RebaseCleanup
	// follows a Rebase attempt that failed or was blocked, and repairs what
	// the attempt left in the task's own worktree and branch: it ends an
	// operation in progress, keeps a moved tip under a task-{id}-prev-rebase
	// branch and puts task-{id} back at {head}, so the second attempt, or the
	// next implementation pass, starts clean. After a blocked attempt, or the
	// second failed one, it goes on to the Blocker even when it passed.
	resetToRebase := rebaseReset.To(rebase, "task branch at the accepted head: rebase it")
	resetFailed := rebaseReset.To(blocker, "the task worktree is not the clean task branch at the accepted head").With(failedAt["Rebase"].Inc())
	rebaseReset.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[RebaseReset] {
		if r.Exit != 0 {
			return resetFailed
		}
		return resetToRebase
	}, resetToRebase, resetFailed)
	cleanToRebase := rebaseCleanup.To(rebase, "the failed attempt left the branch at the accepted head: rebase again")
	cleanFailed := rebaseCleanup.To(blocker, "the failed attempt did not leave the clean task branch at the accepted head").With(failedAt["Rebase"].Inc())
	retriesSpent := rebaseCleanup.To(blocker, "rebase failed twice").With(failedAt["Rebase"].Inc())
	rebaseBlocked := rebaseCleanup.To(blocker, "rebase blocked")
	rebaseCleanup.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[RebaseCleanup] {
		switch {
		case r.Exit != 0:
			return cleanFailed
		case c.Count(blockedAt["Rebase"]) > 0:
			return rebaseBlocked
		case c.Count(rebaseRetries) >= 2:
			return retriesSpent
		}
		return cleanToRebase
	}, cleanToRebase, cleanFailed, retriesSpent, rebaseBlocked)

	// Rebase: the agent rebases task-{id}, which RebaseReset left at the
	// accepted {head}, onto the integration branch in the task worktree and
	// reports the new head and the integration commit it rebased onto; the
	// merge is then retried at that head (a new effect key) under the merge lock.
	// Each way in takes a rebase only while its own budget is onceLeft: Merge
	// (rebases, a conflict) and BuildReset (buildFixes, a red build), both
	// zeroed by a RESOLVE: one of each per pass, and a pass per RESOLVE
	// (converge A3). A failed attempt goes through RebaseCleanup, so each
	// attempt starts from the accepted head; at most four arrivals per pass.
	wf.MaxVisits(wf.Const(4).Plus(wf.Count(resolves)).Plus(wf.Count(resolves)).Plus(wf.Count(resolves)).Plus(wf.Count(resolves)), rebase.To(blocker, "rebase already used this pass").With(failedAt["Rebase"].Inc()))
	rebase.Spec(tieredPromptFile(taskState(d, "Rebase"), SkillPrompt("super-code/rebase-prompt.md"), append([]wf.Input{wf.ChildInput(), wf.Out(impl)}, rebaseParams()...)...),
		wf.Attempts(1, rebase.To(rebaseCleanup, "rebase attempt failed: clean it up for the second attempt").With(rebaseRetries.Inc())).
			OnClass(wf.Refused, rebase.To(rebaseCleanup, "rebase report refused: restore the accepted head for retry").With(rebaseRetries.Inc())).
			OnClass(wf.Blocked, rebase.To(rebaseCleanup, "rebase blocked: clean up the attempt, then the Blocker").With(blockedAt["Rebase"].Inc())),
		taskHeadCheck(func(o codeRebaseOut) string { return o.Head }, codeRebaseOut{Status: rebaseDone, Head: checkExampleHead, Onto: checkExampleBase}, codeRebaseOut{Status: rebaseDone}),
		supersededEvidence, rebasedLeavesCommit,
		commitSubmissionCheck("onto", taskCommitWorktree, commitAt(taskIntegrationRef, func(o codeRebaseOut) string { return o.Onto }),
			codeRebaseOut{Status: rebaseDone, Head: checkExampleHead, Onto: checkExampleBase}, codeRebaseOut{Status: rebaseDone, Head: checkExampleHead}),
		commitSubmissionCheck("by", taskCommitWorktree, func(o codeRebaseOut) (string, string) {
			if o.Status != rebaseSuperseded && o.By == "" {
				return "", ""
			}
			return o.byCommit(), taskIntegrationRef
		}, codeRebaseOut{Status: rebaseSuperseded, Head: checkExampleHead, Onto: checkExampleHead, By: checkExampleBase + " sibling change"},
			codeRebaseOut{Status: rebaseSuperseded, Head: checkExampleHead, Onto: checkExampleHead}),
		rebaseRangeCheck(rebaseDone, "onto", "head",
			func(o codeRebaseOut) (string, string) { return o.Onto, o.Head },
			codeRebaseOut{Status: rebaseDone, Head: checkExampleHead, Onto: checkExampleBase}),
		rebaseRangeCheck(rebaseSuperseded, "by", "onto",
			func(o codeRebaseOut) (string, string) { return o.byCommit(), o.Onto },
			codeRebaseOut{Status: rebaseSuperseded, Head: checkExampleHead, Onto: checkExampleHead, By: checkExampleBase + " sibling change"}))
	rebase.RouteCases(wf.Cases(func(o codeRebaseOut) codeRebase { return o.Status }, rebasesE,
		wf.On(rebaseDone, rebase.To(mergeGuard, "rebased")),
		wf.On(rebaseSuperseded, rebase.To(closeBead, "superseded: the change is already on onto")),
	))

	// Close: keyed bd.Close on both ways in, then the task worktree goes (never
	// forced, and only the worktree this run cut: taskWorktreeMark). A landed
	// task is not blocked by its cleanup: a worktree git will not remove (an
	// untracked file is enough), or one that is not the run's, stays where it
	// is, and Finish's sweep records it as kept. A bead that does not close
	// still goes to the Blocker.
	removeTaskWorktree := shell.Effect(wf.KeyOf("task-worktree-rm", "{id}"),
		shell.RunWith("bash", "-c", taskWorktreeRemoveScript, "task-worktree-rm", wf.PathText("{taskWorktree}"), wf.PathText("{workspace}"), taskWorktreeMarkValue).In("{integrationWorktree}"))
	// A closed task retires its own blockers (r3-sonnet r1s-ixz: a RESOLVEd
	// Merge blocker stayed open after its task landed).
	closedMerged := closeBead.To(merged, "closed").With(bd.Close(wf.KeyOf("close", "{id}"), "{id}", "merged"), removeTaskWorktree, blockerRetire(), parkLanded())
	closedSuperseded := closeBead.To(already, "closed (superseded)").With(bd.Close(wf.KeyOf("close", "{id}"), "{id}", "superseded by {by}"), removeTaskWorktree, blockerRetire(), parkLanded())
	closedAlready := closeBead.To(already, "closed (already merged)").With(bd.Close(wf.KeyOf("close", "{id}"), "{id}", "already merged"), removeTaskWorktree, blockerRetire(), parkLanded())
	wf.RouteValue(closeBead, closes,
		// A merged task's stated limitations (vision A1) are filed as
		// verify-elsewhere beads, which the report lists under Not verified.
		wf.OnRoute(closeMerged, func(c wf.Ctx) wf.Edge[Close] {
			return closedMerged.With(unverifiedBeads(wf.OutputOf(c, impl).Unverified, wf.OutputOf(c, fix).Unverified)...)
		}, closedMerged.With(unverifiedBead("{line}"))),
		wf.OnRoute(closeAlready, func(c wf.Ctx) wf.Edge[Close] {
			return closedAlready.With(unverifiedBeads(wf.OutputOf(c, impl).Unverified, wf.OutputOf(c, fix).Unverified)...)
		}, closedAlready.With(unverifiedBead("{line}"))),
		wf.OnRoute(closeSuperseded, func(c wf.Ctx) wf.Edge[Close] {
			return closedSuperseded.With(unverifiedBeads(wf.OutputOf(c, impl).Unverified, wf.OutputOf(c, fix).Unverified)...)
		}, closedSuperseded.With(unverifiedBead("{line}"))),
	)
	closeBead.Retry(wf.Attempts(1, closeBead.To(blocker, "close failed x1")).
		OnClass(wf.Blocked, closeBead.To(blocker, "bead close or worktree removal failed: blocker")))

	// Blocker: file the blocker bead (label `blocker` only, no parent: off the
	// epic's tree, so the run never executes it), then Triage. Only when the
	// task ends held (ESCALATE, triage failed, quarantine) does BlockerEdge
	// block the task on the bead: a RESOLVEd task carries no edge, so its Close
	// is never refused as blocked.
	toFiled := blocker.To(triage, "blocker filed").With(bd.Create(blockerKey, bd.Issue{
		Title:       "blocker: {id}",
		Type:        "task",
		Labels:      []string{"blocker"},
		Description: blockerDescription,
		Metadata:    blockerMetadata,
	}))
	// The same cause again (a Close refused a second time) files nothing: the
	// bead that carries it is the task's blocker, reopened by BlockerEdge if a
	// human closed it (h3c ju3.17 had two beads for one cause).
	toKnown := blocker.To(triage, "blocker already filed for this cause")
	blocker.Route(func(o codeBlockerOut, _ wf.Ctx) wf.Edge[Blocker] {
		if o.Known != "" {
			return toKnown
		}
		return toFiled
	}, toFiled, toKnown)
	blocker.Retry(wf.Attempts(1, blocker.To(blockedT, "blocker failed x1: held")).
		OnClass(wf.Blocked, blocker.To(blockedT, "blocker bead not filed: held")))
	// The edge task blocked-by blocker makes bd ready tell the truth: the held
	// task and its dependents stay blocked while the bead is open, and closing
	// it (the human's "cause cleared") makes the task ready again. A bead closed
	// by an earlier clear in this run is reopened first. A bead that cannot be
	// found is retried once; the task is then held without its edge.
	edge := bd.DepAdd(wf.KeyOf("blocker-edge", "{id}", "{blockerId}"), "{id}", "{blockerId}", "")
	reopen := bd.UpdateStatus(wf.KeyOf("blocker-reopen", "{blockerId}"), "{blockerId}", bd.Open)
	toHeld := blockerEdge.To(blockedT, "blocker edged: held").Ends(endsBlocked).Optional().With(edge)
	toHeldReopen := blockerEdge.To(blockedT, "blocker reopened and edged: held").Ends(endsBlocked).Optional().With(reopen, edge)
	toQuar := blockerEdge.To(quarantined, "blocker edged: quarantined").Ends(endsBlocked).Optional().With(edge)
	toQuarReopen := blockerEdge.To(quarantined, "blocker reopened and edged: quarantined").Ends(endsBlocked).Optional().With(reopen, edge)
	blockerEdge.Route(func(o codeBlockerEdgeOut, _ wf.Ctx) wf.Edge[BlockerEdge] {
		switch {
		case o.Quarantine && o.Reopen:
			return toQuarReopen
		case o.Quarantine:
			return toQuar
		case o.Reopen:
			return toHeldReopen
		}
		return toHeld
	}, toHeld, toHeldReopen, toQuar, toQuarReopen)
	blockerEdge.Retry(wf.Attempts(1, blockerEdge.To(blockedT, "blocker bead not found: held without its edge")))

	// Triage: RESOLVE at most once per task instance (max visits 1: a second
	// arrival in the same Map item takes the over edge); ESCALATE leaves the task blocked.
	// A RESOLVE's detail is recorded on the task bead (triageDetail) before the
	// implementer is dispatched again; an ESCALATE's (the decision or dependency
	// it names) is recorded there too (triageEscalation), where the blocker bead
	// sends the person who clears the held task.
	triage.Spec(tieredPromptFile(taskState(d, "Triage"), SkillPrompt("super-code/triage-prompt.md"), wf.ChildInput(), wf.Out(blocker),
		wf.Bound("bd-id", "{id}"),
		wf.Bound("blocker bead id", `the bead titled "blocker: {id}" (label blocker; find it with bd list -l blocker)`),
		wf.Bound("FULL TEXT of", "{reason}"),
		wf.Bound("The blocked task's", taskAbs("brief.md")),
		wf.Bound("The passage of the spec", "run bd show {epic} for the epic's description, then read the design doc it references")),
		wf.Attempts(2, triage.To(blockerEdge, "triage failed")).
			OnClass(wf.Blocked, triage.To(blockerEdge, "triage blocked: held")),
		// The form of a RESOLVE: it carries the clarification the task is
		// re-dispatched with. Without one the task's single resolve would be
		// spent on the brief that already blocked. A typed ESCALATE must carry
		// the evidence its conflict route needs.
		wf.Checkf("triage-resolve-has-detail", func(o codeTriageOut, _ wf.Ctx) error {
			if o.Verdict == triageResolve && strings.TrimSpace(o.Detail) == "" {
				return fmt.Errorf("RESOLVE needs a detail: the clarification the implementer is re-dispatched with (what to do differently, and which reading of the task it rests on); when there is none to give, the verdict is ESCALATE")
			}
			if d := o.CoverageDisposition; o.Verdict == triageResolve && d != nil &&
				(strings.TrimSpace(d.ID) == "" || !d.bounded() || d.Status != "changed" && d.Status != "unmet") {
				return fmt.Errorf("coverageDisposition needs an ID, changed or unmet status, authority, condition, behavior and guarantees")
			}
			if o.RequirementConflict != nil {
				if o.Verdict != triageEscalate {
					return fmt.Errorf("requirementConflict requires ESCALATE")
				}
				return o.RequirementConflict.check()
			}

			return nil
		}).Accepts(codeTriageOut{Verdict: triageResolve, Detail: "the test pins the old rounding: change it"}).
			Accepts(codeTriageOut{Verdict: triageEscalate}).
			Refuses(codeTriageOut{Verdict: triageResolve, Detail: " "}, "RESOLVE needs a detail: the clarification the implementer is re-dispatched with (what to do differently, and which reading of the task it rests on); when there is none to give, the verdict is ESCALATE"))
	toResolve := triage.To(impl, "RESOLVE: re-implement").With(resolves.Inc(), triageDetail())
	triageCoverageWrite := func(entries []coverageDisposition) wf.Effect {
		return reviewCoverageEffect(wf.KeyWith("review-coverage", "triage", wf.Template("{id}"), wf.Template("{run}")),
			"triage-{id}-{run}", entries)
	}
	toEscalate := triage.To(blockerEdge, "ESCALATE").With(triageEscalation())
	toConflict := triage.To(conflictT, "ESCALATE: incompatible requirements")
	triage.Route(func(o codeTriageOut, c wf.Ctx) wf.Edge[Triage] {
		if o.Verdict == triageEscalate {
			if o.RequirementConflict != nil {
				return toConflict
			}
			return toEscalate
		}
		if o.CoverageDisposition == nil {
			return toResolve
		}
		entry := *o.CoverageDisposition
		entry.Source = "triage clarification on task " + wf.InputOf[TaskItem](c).ID
		entry.Status = "unmet"
		entry.PersonDecision = ""
		return toResolve.With(triageCoverageWrite([]coverageDisposition{entry}))
	}, toResolve, toEscalate, toConflict, toResolve.With(triageCoverageWrite(nil)))
	wf.MaxVisits(wf.Const(1), triage.To(blockerEdge, "RESOLVE already used: quarantine").With(quarantines.Inc()))

	return wf.Typed[TaskItem, TaskResult](d)
}

// triageDetailScript records Triage's detail (stdin) as a comment on the task
// bead $1, headed by $2 ("triage clarification" for a RESOLVE, "triage
// escalation" for an ESCALATE). An empty detail records nothing.
const triageDetailScript = `d=$(cat)
[ -n "$(printf '%s' "$d" | tr -d '[:space:]')" ] || exit 0
bd comments add "$1" "$2: $d"`

// triageDetail is the keyed effect of Triage's RESOLVE edge: the clarification
// goes on the task bead, where the re-dispatched implementer reads it with
// `bd comments` (implementer-prompt.md: recorded triage clarifications settle
// the point they address). One per task and run: Triage resolves once.
func triageDetail() wf.Effect {
	return shell.Effect(wf.KeyOf("triage-detail", "{id}", "{run}"),
		shell.Run("bash", "-c", triageDetailScript, "triage-detail", "{id}", "triage clarification").WithStdin("{detail}").In("{integrationWorktree}"))
}

// triageEscalation is the keyed effect of Triage's ESCALATE edge: what triage
// says the task needs from a person (the decision, the dependency) goes on the
// task bead as a comment, beside the blocker bead's earlier cause. One per
// task and run: Triage runs once per task.
func triageEscalation() wf.Effect {
	return shell.Effect(wf.KeyOf("triage-detail", "{id}", "{run}", "escalate"),
		shell.Run("bash", "-c", triageDetailScript, "triage-detail", "{id}", "triage escalation").WithStdin("{detail}").In("{integrationWorktree}"))
}

// rebaseBlockedFile is where RebaseCleanup keeps the cause of a blocked Rebase
// (the agent's `wf failed --class blocked` reason), relative to the records
// root; rebaseBlockedCause is the Blocker's read of it.
var (
	rebaseBlockedFile  = taskFile("rebase-blocked.txt")
	rebaseBlockedCause = shell.Observe(shell.Run("cat", inRecords(rebaseBlockedFile)).In("{integrationWorktree}"))
)

// buildOutputRead is the Blocker's read of the tail of the task's newest build
// log (persistBuildOutput writes one per red build, named by its head): empty
// when no build of the task was red. It names no {head}: a task blocked before
// its implementer reported one has none to bind.
var buildOutputRead = shell.Observe(shell.Run("bash", "-c", `f=$(ls -t "$1"*.log 2>/dev/null | head -n 1)
[ -n "$f" ] && tail -c 2000 "$f"`, "build-output-tail", inRecords(taskFile("build-"))).In("{integrationWorktree}"))

// taskWorktreeMarkFile is the file, in a task worktree's own git directory
// (<repository>/.git/worktrees/<name>), that carries the run's mark: the run
// and task that cut this registration (taskWorktreeMarkValue). It identifies
// the registration, not the path: a worktree moved elsewhere takes the mark
// with it, and another worktree registered at the task path later has a git
// directory without one. The steps that change or remove a task worktree
// (RebaseCleanup's repair, Close's removal) act only on a registration that
// carries this run's mark for the task, and change no other. One that was
// never marked (cut before the mark existed: a run adopted or rewound onto
// this definition) is checked by RebaseCleanup without being repaired
// (taskRebaseResetScript) and kept by Close; one that carries another mark is
// refused by RebaseCleanup and kept by Close.
const (
	taskWorktreeMarkFile  = "superauto-task"
	taskWorktreeMarkValue = "{run}/{id}"
)

// taskWorktreeMarkScript cuts the task worktree $1 (absolute, or relative to
// the workspace $2) on branch $3 from $4 and marks its registration with $5,
// in one step, so the mark names exactly the registration this script
// created. It is safe to run again (a resumed run replays a pending effect):
//   - nothing is registered at the path and nothing is there: it cuts the
//     worktree and marks it;
//   - the worktree registered there carries this mark and has the branch
//     checked out: it is the one an earlier run of this script cut, and
//     nothing is done;
//   - anything else is refused (exit 1) and nothing is cut, marked or
//     changed: a registered worktree with no mark (the run did not cut it), one
//     with any other mark (it is never re-marked), the run's own on another
//     branch, or a path that exists without being a registered worktree.
//
// A crash between the cut and the mark leaves an unmarked worktree, which the
// replay refuses: the task then ends blocked instead of the run adopting a
// worktree it cannot tell from someone else's.
const taskWorktreeMarkScript = `wt=$1 ws=$2 br=$3 base=$4 mark=$5
fail() { echo "task-worktree-mark: $*; nothing was cut or marked" >&2; exit 1; }
case $wt in /*) ;; *) wt=$ws/$wt ;; esac
[ -n "$mark" ] || fail "no mark given"
git worktree prune || fail "cannot prune stale worktree registrations"
reg=$(git worktree list --porcelain | awk '/^worktree /{print substr($0, 10)}' | while IFS= read -r at; do [ "$at" -ef "$wt" ] && echo registered; done)
if [ -n "$reg" ]; then
  gd=$(git -C "$wt" rev-parse --absolute-git-dir) || fail "cannot read the git directory of $wt"
  if [ ! -e "$gd/` + taskWorktreeMarkFile + `" ] && [ ! -L "$gd/` + taskWorktreeMarkFile + `" ]; then fail "$wt is a registered worktree with no mark: this run did not cut it"; fi
  [ "$(cat "$gd/` + taskWorktreeMarkFile + `" 2>/dev/null)" = "$mark" ] || fail "$wt is a registered worktree with another mark than $mark: it is not this run's for the task"
  [ "$(git -C "$wt" symbolic-ref -q HEAD)" = "refs/heads/$br" ] || fail "$wt carries the mark $mark but does not have $br checked out"
  echo "task-worktree-mark: $wt is already cut and marked $mark"
  exit 0
fi
[ ! -e "$wt" ] && [ ! -L "$wt" ] || fail "$wt exists and is not a registered worktree"
git worktree add -q --relative-paths -B "$br" "$wt" "$base" >&2 || fail "cannot cut $wt on $br from $base"
gd=$(git -C "$wt" rev-parse --absolute-git-dir) || { echo "task-worktree-mark: cut $wt but cannot read its git directory: it is left unmarked" >&2; exit 1; }
printf '%s\n' "$mark" > "$gd/` + taskWorktreeMarkFile + `" || { echo "task-worktree-mark: cut $wt but cannot write its mark: it is left unmarked" >&2; exit 1; }
echo "task-worktree-mark: cut $wt on $br and marked it $mark"`

// taskWorktreeMark is the keyed effect that cuts and marks the task worktree
// (taskWorktreeMarkScript), run in the integration worktree. It goes before
// the edge's git.WorktreeAddOrRecut, which then finds the worktree it made and
// only re-cuts partial work of a reissued unit: when this effect refuses, the
// edge stops there and the adapter never touches the path.
func taskWorktreeMark() wf.Effect {
	return shell.Effect(wf.KeyOf("task-worktree-mark", "{id}"),
		shell.RunWith("bash", "-c", taskWorktreeMarkScript, "task-worktree-mark", wf.PathText("{taskWorktree}"), wf.PathText("{workspace}"), "task-{id}", "{taskBase}", taskWorktreeMarkValue).In("{integrationWorktree}"))
}

// taskWorktreeRemoveScript is Close's removal of the task worktree $1
// (absolute, or relative to the workspace $2), run in the integration
// worktree. It removes only the registration that carries the run's mark $3
// (taskWorktreeMarkFile): anything else at that path is not the run's and is
// left. It never forces and never fails: a worktree it leaves, or one git
// refuses to remove, is reported on stdout and left for Finish's sweep
// (taskSweepScript), which records it as kept.
const taskWorktreeRemoveScript = `wt=$1 ws=$2 mark=$3
case $wt in /*) ;; *) wt=$ws/$wt ;; esac
gd=$(git -C "$wt" rev-parse --absolute-git-dir 2>/dev/null) || { echo "task-worktree-rm: kept $wt: not a git worktree, or already gone"; exit 0; }
if [ -z "$mark" ] || [ "$(cat "$gd/` + taskWorktreeMarkFile + `" 2>/dev/null)" != "$mark" ]; then
  echo "task-worktree-rm: kept $wt: it is not the worktree this run cut for the task (its registration $gd does not carry the mark $mark)"
  exit 0
fi
if out=$(git worktree remove "$wt" 2>&1); then echo "task-worktree-rm: removed $wt"
else echo "task-worktree-rm: kept $wt: $out"; fi
exit 0`

// taskWorktreePath is a task worktree's path prefix relative to the workspace;
// the task id follows.
const taskWorktreePath = ".worktrees/super-auto/{slug}--task-"

// worktreesKeptPath is the file the task-worktree sweep writes its `kept:`
// facts to, relative to the integration worktree; setCodeBuckets reads it into
// codeBuckets.worktreesKept.
const worktreesKeptPath = PlanWorkspacePath + "/worktrees-kept-{invocationId}.txt"

// taskSweepScript is Finish's sweep of this run's task worktrees: $1 the
// workspace, $2 the slug, $3 the integration branch, $4 remove-task-worktree,
// $5 the kept file (truncated first). Run in the integration worktree. Each
// worktree under this run's task prefix goes through remove-task-worktree's
// default mode (dirty and unmerged guards, process stop, never forced); its
// `kept:` lines are written to the kept file, exit 3 (kept) and 4 (inspection
// unverified) are recorded rather than failing, anything else fails. `--sweep`
// is not used: its ROOT would have to contain only this run's worktrees, and
// task worktrees are siblings of other runs' under .worktrees/super-auto.
// Merged task-* branches left without a worktree are then deleted.
const taskSweepScript = `ws=$(cd "$1" && pwd -P) || exit 2
slug=$2 integ=$3 rm=$4 kept=$5 fail=0
mkdir -p "$(dirname "$kept")" && : > "$kept" || exit 1
prefix="$ws/.worktrees/super-auto/$slug--task-"
wt="" br=""
while IFS= read -r line; do
  case "$line" in
    "worktree "*) wt=${line#worktree } br="" ;;
    "branch refs/heads/"*) br=${line#branch refs/heads/} ;;
    "")
      case "$wt" in
        "$prefix"*)
          if [ -z "$br" ]; then echo "$wt — detached HEAD" >> "$kept"
          else
            rc=0; out=$(bash "$rm" "$wt" "$br" "$integ" 2>&1) || rc=$?
            printf '%s
' "$out" | sed -n 's/^kept: //p' >> "$kept"
            case $rc in
              0|3) ;;
              4) printf '%s
' "$out" | grep -qF "kept: $wt " || echo "$wt — process inspection unverified" >> "$kept" ;;
              *) printf '%s
' "$out" >&2; fail=1 ;;
            esac
          fi ;;
      esac
      wt="" br="" ;;
  esac
done < <(git worktree list --porcelain; echo)
for br in $(git for-each-ref --format='%(refname:short)' 'refs/heads/task-*'); do
  git worktree list --porcelain | grep -qx "branch refs/heads/$br" && continue
  git merge-base --is-ancestor "$br" "$integ" && git branch -d "$br" >/dev/null 2>&1
done
exit $fail`

// taskWorktreeSweep is the keyed sweep effect of Finish and of the blocked and
// stalled stops.
func taskWorktreeSweep() wf.Effect {
	return shell.Effect(wf.KeyOf("task-worktree-sweep", "{epic}", "{invocationId}"), shell.RunWith("bash", "-c", taskSweepScript, "task-sweep",
		wf.PathText("{workspace}"), "{slug}", topSkillBranchPrefix+"{slug}", "{assets}/super-code/scripts/remove-task-worktree",
		effectRecordPath(worktreesKeptPath)).In("{integrationWorktree}"))
}

// taskFile is a per-task file of the run's plan workspace, relative to the
// integration worktree.
func taskFile(name string) string { return PlanWorkspacePath + "/task-{id}-" + name }

// taskAbs is taskFile as the absolute path an agent is given.
func taskAbs(name string) string { return inRecords(taskFile(name)) }

// implementerParams are the bracket parameters of super-code's
// implementer-prompt.md, bound from the prepared task worktree and the plan
// workspace (the Implement and Fix prompts share them).
func implementerParams() []wf.Input {
	return []wf.Input{
		wf.Bound("WORKTREE", "{workspace}/{taskWorktree}"),
		wf.Bound("BRANCH", "task-{id}"),
		wf.Bound("INTEGRATION_BRANCH", "{integrationBranch}"),
		wf.Bound("BASE", "{taskBase}"),
		wf.Bound("TASK_ID", "{id}"),
		wf.Bound("WORKSPACE_SETUP", "No setup steps: the engine cut the worktree and branch and wrote the brief. Check `git status` in the task worktree (WORKTREE, named above), then continue."),
		wf.Bound("BRIEF_FILE", taskAbs("brief.md")),
		wf.Bound("REPORT_FILE", taskAbs("report.md")),
		wf.Bound("REVIEW_FILE", taskAbs("review.md")),
	}
}

// rebaseParams are the bracket parameters of the Rebase prompt. HEAD is the
// accepted {head} the rebase starts from (RebaseReset checked BRANCH is at it).
func rebaseParams() []wf.Input {
	return []wf.Input{
		wf.Bound("WORKTREE", "{workspace}/{taskWorktree}"),
		wf.Bound("BRANCH", "task-{id}"),
		wf.Bound("HEAD", "{head}"),
		wf.Bound("INTEGRATION_BRANCH", "{integrationBranch}"),
		wf.Bound("BUILD_OUTPUT", taskAbs("build-{head}.log")),
	}
}

// taskRebaseResetScript is RebaseReset's and RebaseCleanup's script, run in
// the task worktree $1 (relative to the workspace $2) for branch $3 and
// accepted head $4. It passes (exit 0) only when it runs in exactly that
// registered worktree of the run's repository, $4 is a commit, and $3 is
// checked out at $4 with no operation in progress (rebase, merge,
// cherry-pick, revert, bisect) and no tracked or staged change. Every exit
// ends with the branch and HEAD it observed. A failed read is a failure. The
// status probe takes no optional locks, so it does not even refresh the index.
//
// RebaseReset (no $5) is the check before the pass's first Rebase attempt: it
// moves and writes nothing. Anything else than the state above, a tip past $4
// included (a commit made after the accepted head: the definition cannot tell
// whose it is), is exit 1 with the cause and the commits involved on stderr,
// the worktree and every ref untouched, and the task goes to the Blocker.
//
// RebaseCleanup passes $5 and $6 and runs after a Rebase attempt that failed
// or was blocked. $5 is the file that keeps a blocked Rebase's cause for the
// Blocker, the cause on stdin: the script writes it there first, or removes
// the file when the attempt failed without one, and appends its own refusal
// when it refuses. That file is in the run's records, outside every worktree.
//
// It then repairs what the attempt left, and only in the worktree this run
// cut for the task. After the checks above, the mark in the worktree's git
// directory (taskWorktreeMarkFile) decides:
//   - it is the run's mark $6: the worktree is verified, and is repaired;
//   - there is no mark at all: the worktree was never marked (it was cut
//     before the mark existed, as in a run adopted or rewound onto this
//     definition), so nothing shows it is the run's. It gets RebaseReset's
//     check and no repair: it passes only when it is already the clean task
//     branch at the accepted head, and otherwise is exit 1 with the cause,
//     nothing moved or repaired;
//   - it is any other mark (another run's, another task's, an empty one): the
//     registration is someone else's. Exit 1 outright, nothing touched, even
//     when the worktree is clean.
//
// In the verified worktree, in this order:
// it keeps the tip of $3 and a detached HEAD (a rebase in progress holds its
// replayed commits only there) when they hold commits that neither the
// accepted head nor another branch has, under the first free branch
// $3-prev-rebase, -2, ... (the task-*-prev-* names the implementer is told to
// look for); it ends the operation in progress; it puts $3 back at $4, checked
// out and clean. Uncommitted tracked changes of the failed attempt are
// dropped, which is why the worktree is verified first; untracked files stay
// unless the accepted head tracks the same path. What it did is on stdout.
// Only a refusal or a repair that fails is exit 1.
const taskRebaseResetScript = `wt=$1 ws=$2 br=$3 head=$4 causefile=${5-} mark=${6-}
if [ -n "$causefile" ]; then
  cause=$(cat)
  if [ -n "$cause" ]; then mkdir -p "$(dirname -- "$causefile")" && printf '%s\n' "$cause" > "$causefile"; else rm -f "$causefile"; fi
fi
did=""
state() { echo "$br is at $(git rev-parse -q --verify "refs/heads/$br" || echo none); the task worktree has $(git symbolic-ref -q --short HEAD || echo 'a detached HEAD') at $(git rev-parse -q --verify HEAD || echo none)"; }
die() {
  msg="rebase-reset: $*; $(state); ${did:-nothing was changed}"
  echo "$msg" >&2
  [ -z "$causefile" ] || { mkdir -p "$(dirname -- "$causefile")" && echo "$msg" >> "$causefile"; } 2>/dev/null
  exit 1
}
case $wt in /*) ;; *) wt=$ws/$wt ;; esac
top=$(git rev-parse --show-toplevel 2>/dev/null) || { echo "rebase-reset: $PWD is not in a git worktree; nothing was changed" >&2; exit 1; }
[ "$top" -ef "$wt" ] && [ "$PWD" -ef "$wt" ] || { echo "rebase-reset: running in $PWD (worktree $top), not the task worktree $wt; nothing was changed" >&2; exit 1; }
mine=$(cd "$(git rev-parse --git-common-dir)" && pwd -P) || die "cannot read the git directory of $wt"
run=$(cd "$ws" && cd "$(git rev-parse --git-common-dir)" && pwd -P) || die "cannot read the git directory of the run repository $ws"
[ "$mine" = "$run" ] || die "$wt belongs to $mine, not the run repository $run"
git -C "$ws" worktree list --porcelain | awk '/^worktree /{print substr($0, 10)}' | while IFS= read -r at; do [ "$at" -ef "$wt" ] && echo registered; done | grep -q registered || die "$wt is not a registered worktree of $ws"
[ "$(git cat-file -t "$head" 2>/dev/null)" = commit ] || die "the accepted head $head is not a commit"
want=$(git rev-parse --verify -q "$head") || die "cannot resolve the accepted head $head"
gd=$(git rev-parse --git-dir) || die "cannot read the git directory of $wt"
repair=""
if [ -n "$causefile" ] && { [ -e "$gd/` + taskWorktreeMarkFile + `" ] || [ -L "$gd/` + taskWorktreeMarkFile + `" ]; }; then
  [ -n "$mark" ] && [ "$(cat "$gd/` + taskWorktreeMarkFile + `" 2>/dev/null)" = "$mark" ] || die "$wt is not the worktree this run cut for $br (its registration $gd carries another mark than $mark): the run repairs only its own"
  repair=1
fi
if [ -n "$repair" ]; then
  for c in $(git rev-parse --verify -q "refs/heads/$br") $(git rev-parse --verify -q HEAD); do
    [ "$c" = "$want" ] && continue
    git merge-base --is-ancestor "$c" "$want" && continue
    [ -n "$(git for-each-ref --contains "$c" --format='%(refname)' refs/heads | grep -vxF "refs/heads/$br")" ] && continue
    ref=$br-prev-rebase n=1
    while git rev-parse --verify -q "refs/heads/$ref" >/dev/null; do n=$((n + 1)); ref=$br-prev-rebase-$n; done
    git branch "$ref" "$c" || die "cannot keep $c under $ref"
    did="$did kept $c as $ref;"
  done
  if [ -e "$gd/rebase-merge" ] || [ -e "$gd/rebase-apply" ]; then
    git rebase --abort >/dev/null 2>&1 || git rebase --quit >/dev/null 2>&1 || die "cannot end the rebase in progress in $wt"
    did="$did ended a rebase in progress;"
  fi
  if [ -e "$gd/MERGE_HEAD" ]; then git merge --abort >/dev/null 2>&1 || die "cannot end the merge in progress in $wt"; did="$did ended a merge in progress;"; fi
  if [ -e "$gd/CHERRY_PICK_HEAD" ]; then git cherry-pick --abort >/dev/null 2>&1 || die "cannot end the cherry-pick in progress in $wt"; did="$did ended a cherry-pick in progress;"; fi
  if [ -e "$gd/REVERT_HEAD" ]; then git revert --abort >/dev/null 2>&1 || die "cannot end the revert in progress in $wt"; did="$did ended a revert in progress;"; fi
  if [ -e "$gd/BISECT_LOG" ]; then git bisect reset >/dev/null 2>&1 || die "cannot end the bisect in progress in $wt"; did="$did ended a bisect in progress;"; fi
  st=$(git --no-optional-locks status --porcelain --untracked-files=no) || die "cannot read the status of $wt"
  if [ "$(git symbolic-ref -q HEAD)" != "refs/heads/$br" ] || [ "$(git rev-parse --verify -q "refs/heads/$br")" != "$want" ] || [ -n "$st" ]; then
    git checkout -q -f -B "$br" "$want" || die "cannot put $br back at the accepted head $want"
    did="$did put $br back at the accepted head $want;"
  fi
fi
for f in rebase-merge rebase-apply MERGE_HEAD CHERRY_PICK_HEAD REVERT_HEAD BISECT_LOG; do
  [ -e "$gd/$f" ] && die "$wt has an operation in progress ($f)"
done
cur=$(git symbolic-ref -q HEAD) || die "$wt has a detached HEAD"
[ "$cur" = "refs/heads/$br" ] || die "$wt has $cur checked out, not $br"
st=$(git --no-optional-locks status --porcelain --untracked-files=no) || die "cannot read the status of $wt"
[ -z "$st" ] || die "$wt has tracked or staged changes: $(printf '%s' "$st" | head -n 5 | tr '\n' ' ')"
tip=$(git rev-parse --verify -q "refs/heads/$br") || die "cannot read $br"
if [ "$tip" != "$want" ]; then
  past=$(git log --format='%h %s' "$want..$tip" 2>/dev/null | head -n 5 | tr '\n' ';')
  die "$br is at $tip, not the accepted head $want (commits after it: ${past:-none on top of it})"
fi
echo "rebase-reset: $br is checked out at the accepted head, clean;${did:+ repaired:$did} $(state)"`

// buildResetScript is BuildReset's one script, safe to re-run after a crash.
// $1 is the accepted {head} the merge brought in (merges are --no-ff), $2 the
// build log the red edge wrote for the Rebase agent; when that write failed, the
// script leaves a stub there, so the failure is checked and the Rebase prompt
// always finds the file. Exit 0:
// either HEAD^2 is {head} and the script reset the tip to HEAD^1, or the reset
// already ran ({head} is not HEAD^2 and not an ancestor of HEAD). Exit 3: {head}
// is still in the tip but not as its second parent, so the tip moved under the
// lock in a way the run did not make: the tip is left alone. Exit 1: the reset
// itself failed.
const buildResetScript = `[ -f "$2" ] || { mkdir -p "$(dirname -- "$2")" && echo "build output unavailable: the write on the red edge failed" > "$2"; }
h=$(git rev-parse --verify -q "$1") || { echo "build-reset: $1 is not a commit" >&2; exit 3; }
p2=$(git rev-parse --verify -q HEAD^2 || true)
if [ "$p2" = "$h" ]; then
 git reset --hard HEAD^1 || exit 1
 echo "build-reset: reset to $(git rev-parse HEAD)"
 exit 0
fi
if git merge-base --is-ancestor "$h" HEAD; then
 echo "build-reset: $h is in the tip but not as its second parent" >&2
 exit 3
fi
echo "build-reset: already reset"`

// buildOutputTail is how much of a red build's output the Rebase agent is given.
const buildOutputTail = 32 << 10

// persistBuildOutput writes a red build's exit and output tail to the task's
// build log, which the Rebase prompt names as BUILD_OUTPUT. The key carries the
// output's hash, so a repeated build at the same head writes again.
func persistBuildOutput(r wf.RunResult) wf.Effect {
	out := r.Stdout + r.Stderr
	if len(out) > buildOutputTail {
		out = "...\n" + out[len(out)-buildOutputTail:]
	}
	text := fmt.Sprintf("build-command exit %d\n\n%s", r.Exit, out)
	return shell.Effect(wf.KeyWith("build-output", wf.Template("{id}"), wf.Template("{head}"), fmt.Sprintf("%x", sha256.Sum256([]byte(text)))[:12]),
		shell.RunWith("bash", "-c", suiteReceiptScript, "build-output", effectRecordPath(taskFile("build-{head}.log"))).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(text))).InTemplate(wf.Template("{workdir}")))
}

const (
	checkExampleHead   = "1111111111111111111111111111111111111111"
	checkExampleBase   = "2222222222222222222222222222222222222222"
	taskCommitWorktree = "{workspace}/{taskWorktree}"
	taskIntegrationRef = "refs/heads/" + topSkillBranchPrefix + "{slug}"
)

func taskHeadCheck[O any](head func(O) string, accepted, refused O) wf.Check[O] {
	return commitSubmissionCheck("head", taskCommitWorktree, commitAt("HEAD", head), accepted, refused)
}

// citedLedger is citedLedgerIDs's read of the findings ledger.
var citedLedger = ledgerObservation()

// citedLedgerIDs refuses a final review that cites a ledger id the findings
// ledger does not hold open or escalated: the reviewer re-reports a finding
// by the id it read there, so a reworded title keeps its identity, and an id
// it could not have read is a fixable refusal.
var citedLedgerIDs = wf.Checkf("final-review-ledger-ids", func(o FinalReviewSubmission, c wf.Ctx) error {
	fs := keptFindings(o.Findings)
	if len(fs) == 0 {
		return nil
	}
	l, err := observedLedger(c, citedLedger)
	if err != nil {
		return err
	}
	return checkCitedIDs(l, fs)
}).Observes(citedLedger).
	Accepts(citedExampleSubmission(ReviewFinding{Path: repoPath("a.go"), LedgerID: citedExampleOpen.ID}), citedExampleRead).
	Accepts(citedExampleSubmission(ReviewFinding{Path: repoPath("a.go"), New: true}), citedExampleRead).
	Accepts(citedExampleSubmission(ReviewFinding{Path: repoPath("b.go")}), citedExampleRead).
	Refuses(citedExampleSubmission(ReviewFinding{Path: repoPath("a.go"), LedgerID: "0123456789ab"}),
		`finding "reworded" cites ledgerId 0123456789ab, which the findings ledger does not hold: cite an open entry's id, or mark the finding new: true`, citedExampleRead).
	Refuses(citedExampleSubmission(ReviewFinding{Path: repoPath("b.go"), LedgerID: citedExampleOpen.ID}),
		`finding "reworded" on b.go cites ledgerId `+citedExampleOpen.ID+`, an entry on a.go: cite an entry on b.go, or mark the finding new: true`, citedExampleRead).
	Refuses(citedExampleSubmission(ReviewFinding{Path: repoPath("a.go")}),
		`finding "reworded" on a.go cites no ledgerId, and the findings ledger holds open entries on a.go (`+citedExampleOpen.ID+`): cite one if this is the same finding, or mark it new: true`, citedExampleRead)

// The check examples' ledger: one open final-review entry, on a.go.
var (
	citedExampleLedger = NewLedger().Merge(SourceFinalReview, 1, []Finding{ReviewInput(ReviewFinding{Severity: SeverityBlocking, Path: repoPath("a.go"), Title: "first wording"})})
	citedExampleOpen   = citedExampleLedger.Entries[0]
	citedExampleRead   = wf.ExampleObserved(citedLedger, shell.Result{Stdout: citedExampleLedger.Render()})
)

// citedExampleSubmission is a final review reporting one Blocking finding,
// "reworded", with f's path, ledgerId and new mark.
func citedExampleSubmission(f ReviewFinding) FinalReviewSubmission {
	f.Severity, f.Title, f.Detail = SeverityBlocking, "reworded", "d"
	return FinalReviewSubmission{Checks: []ReviewCheck{}, Findings: []ReviewFinding{f}}
}

// checkCitedIDs is citedLedgerIDs's rule: finding identity is explicit both
// ways. A cited id names an open or escalated entry of l anchored on the
// finding's path. A Blocking or Should-fix finding that cites none, on a path
// where l holds open or escalated entries, must be marked new, unless its path
// and title are exactly an open entry's (the same key, so the same id): the
// reviewer resolves every ambiguity, and nothing is silently folded or
// duplicated.
func checkCitedIDs(l Ledger, fs []ReviewFinding) error {
	for _, f := range fs {
		path := ledgerAnchor(f.Path.String()) // the anchor Merge records for it
		if f.LedgerID != "" {
			e, ok := l.Entry(f.LedgerID)
			switch {
			case !ok:
				return fmt.Errorf("finding %q cites ledgerId %s, which the findings ledger does not hold: cite an open entry's id, or mark the finding new: true", f.Title, f.LedgerID)
			case e.Status != StatusOpen && e.Status != StatusEscalated:
				return fmt.Errorf("finding %q cites ledgerId %s, which is %s, not open or escalated: mark the finding new: true", f.Title, f.LedgerID, e.Status)
			case e.Anchor != path:
				return fmt.Errorf("finding %q on %s cites ledgerId %s, an entry on %s: cite an entry on %s, or mark the finding new: true", f.Title, path, f.LedgerID, e.Anchor, path)
			case f.New:
				return fmt.Errorf("finding %q both cites ledgerId %s and is marked new: choose one", f.Title, f.LedgerID)
			}
			continue
		}
		if f.New || (f.Severity != SeverityBlocking && f.Severity != SeverityShouldFix) {
			continue
		}
		var ids []string
		same := false
		for _, e := range l.Entries {
			if e.Anchor == path && (e.Status == StatusOpen || e.Status == StatusEscalated) {
				ids = append(ids, e.ID)
				same = same || e.is(ReviewInput(f).ID)
			}
		}
		// The same path and title is the same key, so the same fingerprint:
		// that entry, explicitly, not a fold.
		if len(ids) > 0 && !same {
			return fmt.Errorf("finding %q on %s cites no ledgerId, and the findings ledger holds open entries on %s (%s): cite one if this is the same finding, or mark it new: true", f.Title, path, path, strings.Join(ids, ", "))
		}
	}
	return nil
}

// finalReviewFindings are a final review's kept findings as ledger findings:
// one that cites a ledger id merges into that entry (a reworded title keeps
// its identity and its attempts); any other gets the id of its path and title.
func finalReviewFindings(rs []ReviewFinding) []Finding {
	var fs []Finding
	for _, f := range keptFindings(rs) {
		in := ReviewInput(f)
		if f.LedgerID != "" {
			in.ID = f.LedgerID
		}
		fs = append(fs, in)
	}
	return fs
}

// supersededEvidence checks that no task commit is left after a superseded
// rebase. Separate checks validate the submitted commit names and histories.
var supersededEvidence = wf.Checkf("superseded-evidence", func(o codeRebaseOut, _ wf.Ctx) error {
	if o.Status != rebaseSuperseded {
		return nil
	}
	if o.Head != o.Onto {
		return fmt.Errorf("superseded: head %q must equal onto %q (no task commit is left)", o.Head, o.Onto)
	}
	return nil
}).Accepts(codeRebaseOut{Status: rebaseSuperseded, Head: checkExampleBase, Onto: checkExampleBase, By: checkExampleHead + " sibling change"}).
	Refuses(codeRebaseOut{Status: rebaseSuperseded, Head: checkExampleHead, Onto: checkExampleBase},
		`superseded: head "1111111111111111111111111111111111111111" must equal onto "2222222222222222222222222222222222222222" (no task commit is left)`)

// rebasedLeavesCommit refuses a rebase that reports rebased with head equal
// to onto: by its own two values no task commit is left, so the merge of that
// head would land nothing and the task would end merged without its change.
// It compares the reported values only. The refusal names the two answers
// rebase-prompt.md step 6 gives for an empty rebase.
var rebasedLeavesCommit = wf.Checkf("rebased-leaves-a-task-commit", func(o codeRebaseOut, _ wf.Ctx) error {
	if o.Status == rebaseDone && o.Head == o.Onto {
		return fmt.Errorf("rebased: head %q equals onto, so no task commit is left and there is nothing to merge: if onto already carries the task's change, report status superseded with by naming the integration commit that carries it; if the change was lost, run wf failed --class blocked --reason \"BLOCKED_EMPTY: no task commit left after rebasing onto %s\"", o.Head, o.Onto)
	}
	return nil
}).Accepts(codeRebaseOut{Status: rebaseDone, Head: checkExampleHead, Onto: checkExampleBase}).
	Accepts(codeRebaseOut{Status: rebaseSuperseded, Head: checkExampleBase, Onto: checkExampleBase, By: checkExampleHead + " sibling change"}).
	Refuses(codeRebaseOut{Status: rebaseDone, Head: checkExampleBase, Onto: checkExampleBase}, "rebased: head \"2222222222222222222222222222222222222222\" equals onto, so no task commit is left and there is nothing to merge: if onto already carries the task's change, report status superseded with by naming the integration commit that carries it; if the change was lost, run wf failed --class blocked --reason \"BLOCKED_EMPTY: no task commit left after rebasing onto 2222222222222222222222222222222222222222\"")

func (o codeRebaseOut) byCommit() string {
	sha, _, _ := strings.Cut(strings.TrimSpace(o.By), " ")
	return sha
}

// The integration branch can advance after a rebase. Check the relationship
// between the submitted commits in addition to membership on that branch.
func rebaseRangeCheck(status codeRebase, field, descendantField string, commits func(codeRebaseOut) (string, string), example codeRebaseOut) wf.Check[codeRebaseOut] {
	observes := func(ancestor, descendant string) wf.Observation[bool] {
		return git.IsAncestor(taskCommitWorktree, ancestor, descendant)
	}
	valid := func(o codeRebaseOut, ancestor, descendant string) bool {
		return o.Status == status && isCommitID(ancestor) && isCommitID(descendant)
	}
	refusal := func(ancestor, descendant string) string {
		return fmt.Sprintf("%s %s is not reachable from reported %s %s. Report the full SHA of a commit in that history", field, ancestor, descendantField, descendant)
	}
	ancestor, descendant := commits(example)
	read := observes(ancestor, descendant)
	return wf.Checkf("rebase-"+field+"-in-"+descendantField, func(o codeRebaseOut, c wf.Ctx) error {
		ancestor, descendant := commits(o)
		if !valid(o, ancestor, descendant) {
			return nil // The field checks report malformed SHAs.
		}
		reachable, err := wf.Observed(c, observes(ancestor, descendant))
		if err != nil {
			return fmt.Errorf("verify %s against reported %s: %w", field, descendantField, err)
		}
		if !reachable {
			return errors.New(refusal(ancestor, descendant))
		}
		return nil
	}).ObservesFrom(func(o codeRebaseOut) []wf.Reader {
		ancestor, descendant := commits(o)
		if !valid(o, ancestor, descendant) {
			return nil
		}
		return []wf.Reader{observes(ancestor, descendant)}
	}).Accepts(example, wf.ExampleObserved(read, true)).
		Refuses(example, refusal(ancestor, descendant), wf.ExampleObserved(read, false))
}

// isCommitID reports a full SHA-1 or SHA-256 commit name (form.CommitID).
func isCommitID(s string) bool { return form.CommitID{}.Check(s) == nil }

// reviewerParams are the bracket parameters of super-code's
// task-reviewer-prompt.md. [DIFF_FILE] is the review package ReviewPackage
// built; a definition run has no plan file, so the brief is its plan.
func reviewerParams() []wf.Input {
	return []wf.Input{
		// The reviewer runs cd [WORKTREE] and git diff -- [TEST_PATHSPECS]:
		// each value is pasted into a shell, so each is shell words.
		wf.ShellBound("WORKTREE", "{workspace}/{taskWorktree}"),
		wf.Bound("BASE", "{taskBase}"),
		wf.Bound("HEAD", "{head}"),
		wf.Bound("BRIEF_FILE", taskAbs("brief.md")),
		wf.Bound("REPORT_FILE", taskAbs("report.md")),
		wf.Bound("REVIEW_FILE", taskAbs("review.md")),
		wf.Bound("DIFF_FILE", taskAbs("diff.patch")),
		wf.Bound("COMPLETION_KIND", "{completionKind}"),
		wf.ShellWords("TEST_PATHSPECS", "{testPathspecs}"),
		// Legacy only: a Review carried by adoption from a definition whose
		// Implement edge wrote a plain git diff (no ReviewPackage) builds the
		// package itself (task-reviewer-prompt.md "Legacy only"), with the
		// command the workflow composes from the resolved paths.
		wf.ObservedAs("PACKAGE_COMMAND", packageOperands, renderPackageCommand),
	}
}

// packageOperands resolves the legacy review-package command's operands, NUL
// separated: the script, the plan (the brief), the base, the head, the
// package file, the import-trees script and the declared-patches directory.
// It writes nothing; it only reads the bound values back.
var packageOperands = shell.Observe(shell.Run("printf", `%s\0`, "{assets}/subagent-driven-development/scripts/review-package", taskAbs("brief.md"), "{taskBase}", "{head}", taskAbs("diff.patch"), importTreesScript, inRecords(importPatchedDir)).In("{workdir}"))

// renderPackageCommand is the legacy review-package command line, every
// operand a shell word (sink.Argv), the excludes included.
func renderPackageCommand(r shell.Result) (string, error) {
	ops := strings.Split(strings.TrimSuffix(r.Stdout, "\x00"), "\x00")
	if r.Exit != 0 || len(ops) != 7 {
		return "", fmt.Errorf("review package operands unreadable (exit %d, %d operands)", r.Exit, len(ops))
	}
	imports := []string{"--import-trees", ops[5], "--declared-dir", ops[6]}
	for _, root := range ScopeSummaryRoots {
		imports = append(imports, "--import-root", root)
	}
	return sink.Argv(slices.Concat([]string{"bash", ops[0]}, reviewExcludeFlags(), imports, ops[1:5])).Line(), nil
}

// reasonOr returns reason, or fallback when the agent gave none.
func reasonOr(reason, fallback string) string {
	if reason == "" {
		return fallback
	}
	return reason
}

func codeSweepLine(input CodeInput, sweep codeSweepOut) string {
	if input.DeferSweep {
		return "not-run: engine sweep follows"
	}
	if sweep.Line == "" {
		return "not-run"
	}
	return sweep.Line
}

// blockerEvidence is what the failing stage left for the Blocker, each ""
// when there is none: the cause a blocked Rebase's agent gave (kept by
// RebaseCleanup), the reason of this pass's INVALID review, and the tail of
// the red build's output.
type blockerEvidence struct {
	rebaseBlocked, invalidReview, buildOutput string
}

// blockerReason is the cause a task's blocker bead carries: what blocked the
// stage and what it needs, in the stage's own words wherever the run has them.
func blockerReason(c wf.Ctx, blockedStages, failedStages []string, blockedAt, failedAt map[string]wf.Counter, ev blockerEvidence) string {
	// A blocked stage (its agent ran `wf failed --class blocked`, or its
	// step settled blocked) entered Blocker on its OnClass(Blocked) route,
	// which binds the failure's cause: the bead carries it verbatim, with
	// the stage the blockedAt counters name (a failed edge effect is such a
	// cause: the effect and its error). A blocked Rebase comes through
	// RebaseCleanup, which kept its cause in a file. A stage that failed
	// otherwise (two failed or refused attempts, an INVALID review, a merge
	// that did not land) names the stage: the engine does not hand a compute
	// the refusal or failure text of another state's attempts, so the bead
	// points at the run's journal for it.
	id := wf.InputOf[TaskItem](c).ID
	if cause := wf.BlockedCause(c); strings.HasPrefix(cause, "edge effect ") {
		return "task " + id + ": an edge effect failed: " + strings.TrimPrefix(cause, "edge effect ")
	} else if cause != "" {
		stage := "a stage"
		for _, st := range blockedStages {
			if c.Count(blockedAt[st]) > 0 {
				stage = "stage " + st
				break
			}
		}
		return "task " + id + ": " + stage + " blocked: " + cause
	}
	for _, st := range blockedStages {
		if c.Count(blockedAt[st]) == 0 {
			continue
		}
		if st == "Rebase" && ev.rebaseBlocked != "" {
			return "task " + id + ": stage Rebase blocked: " + ev.rebaseBlocked
		}
		return "task " + id + ": stage " + st + " blocked (wf failed --class blocked); the run kept no reason for it: the stage's failed record in the run's journal has it"
	}
	for _, st := range failedStages {
		if c.Count(failedAt[st]) > 0 {
			return failedStageReason(id, st, ev)
		}
	}
	return "task " + id + ": a stage failed before the blocker (no stage recorded)"
}

// failedStageReason is blockerReason's text for task id's stage st that
// failed without a blocked cause.
func failedStageReason(id, st string, ev blockerEvidence) string {
	switch {
	case st == "Build":
		reason := "task " + id + ": stage Build failed (the integration build was red after the rebase, or the tip moved under the merge lock); a red merge was reset where its first parent allowed"
		if ev.buildOutput != "" {
			reason += ". The end of the build output: " + ev.buildOutput
		}
		return reason
	case st == "Rebase" && ev.rebaseBlocked != "":
		// What RebaseCleanup kept: its own refusal (not the run's worktree, a
		// repair that failed), after the agent's cause when there was one.
		return "task " + id + ": stage Rebase failed: " + ev.rebaseBlocked
	case st == "Review" && ev.invalidReview != "":
		return "task " + id + ": stage Review failed: the reviewer returned INVALID: " + ev.invalidReview
	}
	return "task " + id + ": stage " + st + " failed (attempts spent or refused, or the merge did not land); the stage's refusal and failure records in the run's journal say why"
}

// blockerFor is the bead of beads that carries cause: its record's cause, or
// the Cause line of a blocker filed before the record.
func blockerFor(beads []bd.Issue, cause string) (bd.Issue, bool) {
	for _, b := range beads {
		d, ok, err := beadSPData(b)
		if err == nil && ok && d.Cause == cause ||
			err == nil && !ok && strings.Contains(b.Description, "Cause: "+cause+"\n") {
			return b, true
		}
	}
	return bd.Issue{}, false
}

// blockerMetadata is the blocker bead's record: whose blocker it is (the
// task and the run) and the cause verbatim, bound with the bead.
var blockerMetadata = spMetadata(spData{Kind: spKindBlocker, Task: "{id}", Run: "{run}", Cause: "{reason}"})
