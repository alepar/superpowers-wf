package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const HandoffScript = "{assets}/super-auto/scripts/handoff"

type MenuAnswer string

const (
	MenuCoordinator MenuAnswer = "coordinator"
	MenuPR          MenuAnswer = "pr"
	MenuMerge       MenuAnswer = "merge"
	MenuDiscard     MenuAnswer = "discard"
)

var MenuAnswers = []MenuAnswer{MenuCoordinator, MenuPR, MenuMerge, MenuDiscard}

type ConfirmAnswer string

const (
	ConfirmTyped ConfirmAnswer = "discard"
	ConfirmOther ConfirmAnswer = "other"
)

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

type (
	finishHandoffPlan struct {
		Send        bool   `json:"send"`
		Coordinator string `json:"handoffCoordinator"`
		Command     string `json:"handoffCommand"`
		Message     string `json:"handoffMessage"`
		Why         string `json:"handoffWhy"`
		Workdir     string `json:"workdir"`
	}
	finishLandOut struct {
		Outcome FinishOutcome `json:"outcome"`
		Why     string        `json:"landingWhy,omitempty"`
	}
	finishClosePlan struct {
		CloseBead bool          `json:"closeBead"`
		Outcome   FinishOutcome `json:"outcome"`
		Accept    string        `json:"accept"`
	}
)

// Finish builds the phase-7 finish sub-definition (sw-tr6z.9).
// Preserves:
//   - HandOff state name invoking skills/super-auto/scripts/handoff with immutable ReportDocument.HandoffMsg
//   - Menu & ConfirmDiscard as wf.Reserved gates
//   - finish-push and finish-pr as wf.Outside(shell.Effect(wf.NonIdempotent(...), ...))
//   - optional bd.Close ONLY when BeadOrEpicID != "" && Assessment.Ready && humanAccepted
//   - Done terminal with PartialWhen(!in.Assessment.Ready)
func Finish() wf.Child[FinishInput, FinishResult] {
	type (
		HandOffCheck     struct{}
		HandOff          struct{}
		HandedOff        struct{}
		CoordinatorCheck struct{}
		Menu             struct{}
		ConfirmDiscard   struct{}
		Merge            struct{}
		OpenPR           struct{}
		Keep             struct{}
		Discard          struct{}
		CleanupStop      struct{}
		CleanupRemove    struct{}
		RecordCleanup    struct{}
		CloseDecision    struct{}
	)

	d := wf.New("finish")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	coordinatorP := d.Param(CoordinatorParam)
	sourceP := d.Param(CoordinatorSourceParam)
	handoffP := d.Param(HandoffParam)
	_ = sourceP

	menuEnum := wf.NewEnum(d, "menu-answer", MenuAnswers...)
	confirmEnum := wf.NewEnum(d, "confirm-discard", ConfirmTyped, ConfirmOther)
	menuHandoffAttempts := d.Counter("menuHandoffAttempts")

	landTip := git.RevParse("{worktree}", "refs/heads/{branch}")
	checkTip := func(c wf.Ctx) string {
		in := wf.InputOf[FinishInput](c)
		tip, err := wf.Observed(c, landTip)
		tip = strings.TrimSpace(tip)
		if err == nil && tip != "" && tip == in.Tip {
			return ""
		}
		if err != nil || tip == "" {
			tip = "(unavailable)"
		}
		return fmt.Sprintf("reported head %s differs from refs/heads/%s at %s", in.Tip, in.Branch, tip)
	}

	planHandoff := func(c wf.Ctx) (finishHandoffPlan, error) {
		in := wf.InputOf[FinishInput](c)
		coord := strings.TrimSpace(c.Param(coordinatorP))
		_ = c.Param(sourceP)
		cmd := strings.TrimSpace(c.Param(handoffP))
		p := finishHandoffPlan{
			Coordinator: coord,
			Command:     cmd,
			Message:     in.HandoffMsg,
			Workdir:     in.WorktreePath,
		}
		switch {
		case coord == "":
			p.Why = "no coordinator recorded"
			return p, nil
		case cmd == "":
			p.Why = "coordinator recorded without handoff command"
			return p, nil
		}
		if why := checkTip(c); why != "" {
			p.Why = "branch tip mismatch: " + why
			return p, nil
		}
		p.Send = true
		return p, nil
	}

	handoffCheck := wf.NewCompute[HandOffCheck](d, planHandoff).Observes(landTip)
	coordinatorCheck := wf.NewCompute[CoordinatorCheck](d, planHandoff).Observes(landTip)
	handOff := shell.Command[HandOff](d, shell.Run("bash", HandoffScript, "{handoff}", "{coordinator}", "{branch}", "{tip}").WithStdin("{handoffMessage}").In("{workdir}"))
	handedOff := wf.NewCompute[HandedOff](d, func(wf.Ctx) (FinishOutcome, error) { return FinishHandedOffOutcome, nil })

	menu := wf.NewGate[Menu, MenuAnswer](d,
		"Hand off to the project coordinator, push and open a PR, merge locally into base, or discard?",
		menuEnum, wf.Reserved)
	confirm := wf.NewGate[ConfirmDiscard, ConfirmAnswer](d,
		"Type discard to abandon this branch and its worktree.",
		confirmEnum, wf.Reserved)

	merge := wf.NewCompute[Merge](d, func(c wf.Ctx) (finishLandOut, error) {
		return finishLandOut{Outcome: FinishMergedOutcome, Why: checkTip(c)}, nil
	}).Observes(landTip)
	openPR := wf.NewCompute[OpenPR](d, func(c wf.Ctx) (finishLandOut, error) {
		return finishLandOut{Outcome: FinishPROutcome, Why: checkTip(c)}, nil
	}).Observes(landTip)
	keep := wf.NewCompute[Keep](d, func(wf.Ctx) (FinishOutcome, error) { return FinishKeptOutcome, nil })
	discard := wf.NewCompute[Discard](d, func(wf.Ctx) (FinishOutcome, error) { return FinishDiscardedOutcome, nil })

	stop := InvokeBase[CleanupStop](d, StopRunProcesses, wf.PathTemplate("{worktree}"))
	removeWorktree := wf.NewCompute[CleanupRemove](d, func(wf.Ctx) (bool, error) { return true, nil })
	stopCheck := shell.Observe(shell.Run("bash", "{assets}/super-code/scripts/stop-run-processes", "--check", wf.PathTemplate("{worktree}")).In("."))
	facts := wf.NewCompute[RecordCleanup](d, func(c wf.Ctx) (CleanupFacts, error) {
		in := wf.InputOf[FinishInput](c)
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
			out = CleanupFacts{WorktreeClean: st.Clean, Retained: st.Paths, Workdir: in.WorktreePath}
		}
		left, err := wf.Observed(c, stopCheck)
		if err == nil {
			out.ProcessesStopped = left.Exit == 0
		}
		return out, nil
	}).Observes(fsx.Exists("{worktree}"), git.Status("{worktree}"), stopCheck)

	chosen := func(c wf.Ctx) (FinishOutcome, bool) {
		if o := wf.ComputedOf(c, merge).Outcome; o != "" && wf.ComputedOf(c, merge).Why == "" {
			return o, true
		}
		if o := wf.ComputedOf(c, openPR).Outcome; o != "" && wf.ComputedOf(c, openPR).Why == "" {
			return o, true
		}
		if o := wf.ComputedOf(c, keep); o != "" {
			return o, false
		}
		if o := wf.ComputedOf(c, discard); o != "" {
			return o, false
		}
		if o := wf.ComputedOf(c, handedOff); o != "" {
			// A human answering MenuCoordinator counts as human acceptance; automatic handoff does not.
			return o, c.Count(menuHandoffAttempts) > 0
		}
		return FinishStalledOutcome, false
	}

	closeDecision := wf.NewCompute[CloseDecision](d, func(c wf.Ctx) (finishClosePlan, error) {
		in := wf.InputOf[FinishInput](c)
		outcome, humanAccepted := chosen(c)
		closeBead := in.BeadOrEpicID != "" && in.Assessment.Ready && humanAccepted
		accept := "open: not ready or not human-accepted"
		switch {
		case closeBead:
			accept = "closed: ready and human-accepted"
		case outcome == FinishHandedOffOutcome && in.Assessment.Ready:
			accept = "open: handed off to coordinator"
		case outcome == FinishDiscardedOutcome:
			accept = "open: discarded"
		case !in.Assessment.Ready:
			accept = "open: " + in.Assessment.StatusLine
		}
		return finishClosePlan{CloseBead: closeBead, Outcome: outcome, Accept: accept}, nil
	})

	done := wf.NewTerminal[FinishDone](d, wf.Success)
	stalled := wf.NewTerminal[FinishStalled](d, wf.Stalled)
	done.PartialWhen(func(c wf.Ctx) bool {
		return !wf.InputOf[FinishInput](c).Assessment.Ready
	})

	// Handoff routing
	toSend := handoffCheck.To(handOff, "coordinator recorded: send handoff")
	toMenu := handoffCheck.To(menu, "no coordinator or tip mismatch: show menu")
	handoffCheck.Route(func(p finishHandoffPlan, _ wf.Ctx) wf.Edge[HandOffCheck] {
		if p.Send {
			return toSend
		}
		return toMenu
	}, toSend, toMenu)
	handoffCheck.Retry(wf.Attempts(1, toMenu).OnClass(wf.Unavailable, toMenu).OnClass(wf.Blocked, toMenu))

	sentOK := handOff.To(handedOff, "handed off")
	sentRetryFail := handOff.To(menu, "auto handoff failed: show menu")
	sentMenuFail := handOff.To(stalled, "menu handoff failed: stall").Ends(endsStalled)
	handOff.Route(func(r wf.RunResult, c wf.Ctx) wf.Edge[HandOff] {
		if r.Exit == 0 {
			return sentOK
		}
		if c.Count(menuHandoffAttempts) > 0 {
			return sentMenuFail
		}
		return sentRetryFail
	}, sentOK, sentRetryFail, sentMenuFail)
	handOff.Retry(wf.Attempts(1, sentMenuFail).OnClass(wf.Blocked, sentMenuFail))
	handedOff.ThenTo(facts, "record cleanup state")

	// Reserved Menu
	menu.Answers(
		wf.On(MenuCoordinator, menu.To(coordinatorCheck, "coordinator").With(menuHandoffAttempts.Inc())),
		wf.On(MenuPR, menu.To(openPR, "pr")),
		wf.On(MenuMerge, menu.To(merge, "merge")),
		wf.On(MenuDiscard, menu.To(confirm, "discard")),
	)
	confirm.Answers(
		wf.On(ConfirmTyped, confirm.To(discard, "typed-discard")),
		wf.On(ConfirmOther, confirm.To(menu, "not-confirmed")),
	)

	coordSend := coordinatorCheck.To(handOff, "menu coordinator: send handoff")
	coordKeep := coordinatorCheck.To(keep, "menu coordinator without target: keep branch")
	coordinatorCheck.Route(func(p finishHandoffPlan, _ wf.Ctx) wf.Edge[CoordinatorCheck] {
		if p.Send {
			return coordSend
		}
		return coordKeep
	}, coordSend, coordKeep)
	coordinatorCheck.Retry(wf.Attempts(1, coordKeep).OnClass(wf.Unavailable, coordKeep).OnClass(wf.Blocked, coordKeep))

	keep.ThenTo(facts, "kept branch")
	discard.ThenTo(stop.Cmd, "stop processes before discard")

	// Merge into base (Outside keyed)
	mergeOK := merge.To(stop.Cmd, "merged into base").With(
		wf.Outside(git.MergeInto(wf.KeyOf("finish-merge", "{branch}"), ".", "{tip}", "{base}", true).
			WithTemplateArg(wf.Template("{tip}"), "commit")),
	)
	mergeFail := merge.To(stalled, "branch tip mismatch: refuse merge").Ends(endsStalled)
	merge.Route(func(o finishLandOut, _ wf.Ctx) wf.Edge[Merge] {
		if o.Why != "" {
			return mergeFail
		}
		return mergeOK
	}, mergeOK, mergeFail)
	merge.Retry(wf.Attempts(1, mergeFail).OnClass(wf.Unavailable, mergeFail).OnClass(wf.Blocked, mergeFail))

	// Push & PR (BOTH marked wf.Outside + wf.NonIdempotent!)
	prOK := openPR.To(facts, "pr opened").With(
		wf.Outside(shell.Effect(wf.NonIdempotent("finish-push: git push mutates remote branch"),
			shell.RunWith("git", "push", "origin", wf.Template("{tip}:refs/heads/{branch}")).InTemplate(wf.Template("{worktree}")))),
		wf.Outside(shell.Effect(wf.NonIdempotent("finish-pr: gh pr create is non-idempotent"),
			shell.RunWith("bash", "-c", finishPRScript, "finish-pr", wf.Template("{tip}"), wf.Template("{branch}"), wf.Template("{base}")).InTemplate(wf.Template("{worktree}")))),
	)
	prFail := openPR.To(stalled, "branch tip mismatch: refuse PR").Ends(endsStalled)
	openPR.Route(func(o finishLandOut, _ wf.Ctx) wf.Edge[OpenPR] {
		if o.Why != "" {
			return prFail
		}
		return prOK
	}, prOK, prFail)
	openPR.Retry(wf.Attempts(1, prFail).OnClass(wf.Unavailable, prFail).OnClass(wf.Blocked, prFail))

	// Stop & RemoveWorktree
	stop.Route(
		wf.On(StopOK, stop.To(removeWorktree, "processes stopped")),
		wf.On(StopSurvived, stop.To(facts, "processes survived")),
		wf.On(StopUnknown, stop.To(facts, "process state unknown")),
		wf.On(StopBadInput, stop.To(facts, "process stop bad input")),
	)
	removeWorktree.Then(removeWorktree.To(facts, "worktree removed").Optional().With(
		git.WorktreeRemove(wf.KeyOf("finish-rm-wt", "{branch}"), "{worktree}"),
	))

	facts.ThenTo(closeDecision, "cleanup recorded")
	factsToClose := facts.To(closeDecision, "cleanup unreadable: proceed to close decision")
	facts.Retry(wf.Attempts(1, factsToClose).OnClass(wf.Unavailable, factsToClose).OnClass(wf.Blocked, factsToClose))

	// Optional bd.Close ONLY if bead-id/epic provided AND assessment.Ready && humanAccepted
	toDoneWithClose := closeDecision.To(done, "close bead and finish").Optional().With(
		bd.Close(wf.KeyOf("close-bead", "{beadOrEpicId}"), "{beadOrEpicId}", "ready and accepted"),
	)
	toDoneNoClose := closeDecision.To(done, "finish without closing bead")
	closeDecision.Route(func(p finishClosePlan, _ wf.Ctx) wf.Edge[CloseDecision] {
		if p.CloseBead {
			return toDoneWithClose
		}
		return toDoneNoClose
	}, toDoneWithClose, toDoneNoClose)

	yieldResult := func(c wf.Ctx) FinishResult {
		in := wf.InputOf[FinishInput](c)
		cf := wf.ComputedOf(c, facts)
		cp := wf.ComputedOf(c, closeDecision)
		workdir := cf.Workdir
		if workdir == "" {
			workdir = in.WorktreePath
		}
		if workdir == "" {
			workdir = "."
		}
		return FinishResult{
			Outcome:        cp.Outcome,
			Cleanup:        cf,
			Workdir:        workdir,
			Head:           in.Tip,
			RootAcceptance: cp.Accept,
		}
	}
	wf.Yield(done, yieldResult)
	wf.Yield(stalled, func(c wf.Ctx) FinishResult {
		r := yieldResult(c)
		r.Outcome = FinishStalledOutcome
		r.RootAcceptance = "open: finish stalled"
		return r
	})

	return wf.Typed[FinishInput, FinishResult](d)
}

var RetiredFeedbackStates = []string{"finish/FeedbackScope", "finish/FeedbackFacts", "finish/UpstreamFeedback", "finish/FeedbackGate"}

func RetiredFeedbackRecovery(state, bin, stateDir, run string) string {
	return "super: this run stopped in a retired finish state (" + state + "). Rewind or hand the branch off manually (" + bin + ", " + stateDir + ", " + run + ").\n"
}
