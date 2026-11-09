package superauto

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The redesign cycle (lane A §3 row S5.D; resume.md "Redesign cycle replay";
// D2 Amend Mode). Shared by the design and code loops: the caller passes the
// LoopKind and the cycle number K in RedesignInput.
//
// The release records the cycle as `redesign-<loop>-<K>` in run.md with seven
// states: started, amend-checked, specs-committed, beads-filed, applied,
// aborted, thrash. Each is a state of this Def below; the marker type name
// stands for the token (Started = started, ...; the three outcomes are the
// RedesignApplied, RedesignAborted and RedesignThrash terminals). Two extra
// states: AmendRoast sits between beads-filed and applied (the amend design
// roast the release runs as part of the `beads-filed` replay, "applied is
// written only after these remaining steps", modelled as a Sub), and the
// RedesignUnfiled terminal ends a cycle whose specs commit landed but whose
// bead filing was exhausted. Past the specs commit nothing aborts.
//
// Idempotent replay is by state, never by inferring a state from output files
// (resume.md): redesignReplay names, per state, what the executor does when it
// resumes a record found in that state. Keys below carry {loop} and {cycle}
// placeholders that the executor fills from RedesignInput.

// redesignReplay is the replay action of each of the seven states, keyed by the
// release's state token (resume.md lines 73-83).
var redesignReplay = map[string]string{
	"started":         "with an amend file and a spec diff run amend-check; exit 0 continues at the commit, exit 3 restores the specs (git checkout HEAD -- specs) and re-runs Amend Mode, exit 2 fixes the call and re-runs without restoring; with no amend file restore and re-run Amend Mode",
	"amend-checked":   "if git diff --quiet lastGood HEAD -- specs exits 1 the commit already landed: rewrite the state to specs-committed and go on without re-running amend-check; otherwise re-run amend-check (exit 3 restores the specs and writes `aborted — amend rejected on resume`)",
	"specs-committed": "replay Amend Mode step 3's Key Abstractions sync, then file only the work items whose titles are missing from the beads labelled sp:redesign-<loop>-<K>",
	"beads-filed":     "write any missing dispute line, run the coverage-amend round unless its approvals line exists, then replay the amend design roast by its designRoast sub-state; applied is written only after these steps",
	"applied":         "nothing to replay; the loop continues from its other records",
	"aborted":         "the round runs local; first finish the abort: park the degraded-verdict unless parked already holds it, remove this round's dissolved@r<N> lines from the overrides file and rebuild the ledger",
	"thrash":          "nothing to replay (thrash — lastGood breach); the loop continues from its other records",
}

// redesignStates maps each state token to the marker type name of its state in
// the Def (wf state names derive from marker type names).
var redesignStates = map[string]string{
	"started":         "Started",
	"amend-checked":   "AmendChecked",
	"specs-committed": "SpecsCommitted",
	"beads-filed":     "BeadsFiled",
	"applied":         "RedesignApplied",
	"aborted":         "RedesignAborted",
	"thrash":          "RedesignThrash",
}

// StartStatus is what the Amend Mode designer reports after its pre-amend check.
type StartStatus string

// The StartStatus values.
const (
	AmendWritten   StartStatus = "amend-written"   // amend file and spec diff exist
	LastGoodBreach StartStatus = "lastgood-breach" // the spec already moved past lastGood: thrash
)

// StartStatuses lists every StartStatus.
var StartStatuses = []StartStatus{AmendWritten, LastGoodBreach}

// AmendDraft is the Amend Mode designer's output (output of Started).
type AmendDraft struct {
	Status   StartStatus `json:"status"`
	LastGood string      `json:"lastGood"` // HEAD before the amendment, recorded in redesign-<loop>-<K>
	Amend    AmendRecord `json:"amend"`
}

// WorkItem is one `work:` item of the amend record, filed as a bead.
type WorkItem struct {
	Title       string   `json:"title"`
	Description string   `json:"description"`
	BlockedBy   []string `json:"blockedBy"` // titles of the items it consumes from
}

// BeadPlan is the bead list amend-file-beads parses from the amend record.
type BeadPlan struct {
	Items []WorkItem `json:"items"`
}

// Started is state `started`: the cycle begins. The Amend Mode designer
// records lastGood (HEAD before the amendment), then writes amend-<loop>-<K>.md
// and the spec diff; if the spec is already past lastGood it reports
// LastGoodBreach.
//
// Replay: see redesignReplay["started"].
type Started struct{}

// AmendChecked is state `amend-checked`: amend-check validates the record
// (exit 0 ok, 3 rejected, 2 bad invocation or git failure, never a reject).
// A first rejection restores the specs and re-dispatches Amend Mode once; a
// second rejection aborts. Exit 2 re-runs the check with the call fixed.
//
// Replay: see redesignReplay["amend-checked"].
type AmendChecked struct{}

// SpecsCommitted is state `specs-committed`: the specs commit landed. The
// commit is the effect on the edge into this state (key
// redesign/{loop}/{cycle}/specs); the state itself only probes that the commit
// is at HEAD past lastGood, which is the replay check.
//
// Replay: see redesignReplay["specs-committed"].
type SpecsCommitted struct{}

// BeadsFiled is state `beads-filed`: amend-file-beads parses the record's work: items into the bead list; the
// edge out of it files each bead with bd.Create, keyed by label+title so replay
// files only missing beads; BeadsWire then adds each bead's bd.DepAdd edges.
//
// Replay: see redesignReplay["beads-filed"].
type BeadsFiled struct{}

// BeadsWire is the state between beads-filed and the amend roast: it reads the
// beads the previous edge filed and blocks each item on the items it consumes
// from. An effect's result is not in bind scope, so the ids come from this
// observation, never from bd.Create.
type BeadsWire struct{}

// AmendRoast is the extra state between beads-filed and applied: the amend
// design roast, a Sub running super-roast in ModeDesign.
type AmendRoast struct{}

// Redesign is the redesign-cycle sub-definition (lane A S5.D).
func Redesign() wf.Child[RedesignInput, RedesignResult] { return buildRedesign(Roast()) }

// buildRedesign builds the cycle over roastChild, the super-roast definition the
// amend design roast runs; Redesign passes the real one.
func buildRedesign(roastChild wf.Child[RoastInput, RoastResult]) wf.Child[RedesignInput, RedesignResult] {
	d := wf.New("redesign-cycle")
	redesignOutcomes(d)
	starts := wf.NewEnum(d, "start-status", StartStatuses...)
	rejects := d.Counter("amendRejects")

	started := wf.NewAgent[Started, AmendDraft](d).Dispatch(wf.Model("opus"))
	chk := Invoke[AmendChecked](d, amendCheckOverSpecs,
		"--loop", "{loop}", "--amend", AmendPath, "--ledger", FindingsLedgerPath)
	committed := wf.NewCompute[SpecsCommitted, bool](d, func(c wf.Ctx) (bool, error) {
		if r := wf.EdgeOutcome(c); r.Failed() {
			return false, errors.New("the specs commit on the edge into this state failed")
		}
		head, err := wf.Observed(c, git.Head("{integrationWorktree}"))
		if err != nil {
			return false, err
		}
		last, err := wf.Observed(c, git.RevParse("{integrationWorktree}", "{lastGood}"))
		return head != last, err
	})
	wf.ChecksEdge(committed)
	amendFileBeads := shell.Observe(shell.Run(append(slices.Clone(AmendFileBeads.Argv), "--amend", AmendPath)...).In("{workdir}"))
	filed := wf.NewCompute[BeadsFiled, BeadPlan](d, func(c wf.Ctx) (BeadPlan, error) {
		res, err := wf.Observed(c, amendFileBeads)
		if err != nil {
			return BeadPlan{}, err
		}
		if res.Exit != 0 {
			return BeadPlan{}, fmt.Errorf("amend-file-beads exited %s: %s", AmendFileBeadsExit(res.Exit), strings.TrimSpace(res.Stderr))
		}
		var plan BeadPlan
		if err := json.Unmarshal([]byte(res.Stdout), &plan); err != nil {
			return BeadPlan{}, fmt.Errorf("amend-file-beads stdout is not a BeadPlan: %w", err)
		}
		return plan, nil
	})
	wire := wf.NewCompute[BeadsWire, []beadDep](d, func(c wf.Ctx) ([]beadDep, error) {
		beads, err := wf.Observed(c, bd.ListByLabel("sp:redesign-{loop}-{cycle}"))
		if err != nil {
			return nil, err
		}
		return wireDeps(wf.ComputedOf(c, filed), beads, wf.InputOf[RedesignInput](c))
	})
	roast := wf.NewSub[AmendRoast](d, roastChild, func(c wf.Ctx) RoastInput {
		in := wf.InputOf[RedesignInput](c)
		// Amend Mode's design roast spends the design cap (invariant 6). The
		// parent counts it: super-design's Amend and the top level's RedesignCode
		// raise roastDesignRound on their RedesignApplied exit, the only exit
		// reached after the amend roast ran; a child counter would start at zero
		// on every entry. The amend roast is the round after the parent's current
		// one, under the cap that includes this cycle.
		return RoastInput{Mode: ModeDesign, Head: "HEAD", Target: in.Spec, Iteration: in.Round + 1, Cap: 3 + in.Cycle,
			EpicID: in.EpicID, Run: in.Run, Options: in.Options}
	})

	applied := wf.NewTerminal[RedesignApplied](d, wf.Success)
	// Aborted is written state-first (`aborted — <reason>`, invariant 11): the
	// executor records the state before the cleanup steps, so a crash anywhere
	// in them replays from the recorded state.
	aborted := wf.NewTerminal[RedesignAborted](d, wf.Stopped)
	thrash := wf.NewTerminal[RedesignThrash](d, wf.Stopped)
	// Unfiled is past the specs commit: it stops forward with the record left
	// at specs-committed (which resume replays), never as an abort.
	unfiled := wf.NewTerminal[RedesignUnfiled](d, wf.Stalled)

	amend := wf.NewArtifact[AmendRecord](started, "amend", AmendPath)
	for _, t := range []wf.State{applied, aborted, thrash, unfiled} {
		wf.Consumes(t, amend)
	}
	wf.Yield(applied, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Applied, Amend: wf.RefOf(c, amend)} })
	wf.Yield(aborted, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Aborted, Amend: wf.RefOf(c, amend)} })
	wf.Yield(thrash, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Thrash, Amend: wf.RefOf(c, amend)} })
	wf.Yield(unfiled, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Unfiled, Amend: wf.RefOf(c, amend)} })

	// started
	toCheck := started.To(chk.Cmd, "amend written")
	startThrash := started.To(thrash, "lastGood breach")
	noAmend := started.To(aborted, "aborted — no amend produced").With(restoreSpecs("no-amend"))
	started.Spec(wf.PromptFile(SkillPrompt("super-design/amend-prompt.md"), wf.ChildInput(), amend,
		wf.Bound("LOOP", "{loop}"), wf.Bound("K", "{cycle}"),
		// The spec files the amend may edit: the root spec, then any nested spec beside it.
		wf.Bound("SPEC_PATHS", "the root spec "+inWorktree(SpecPath)+", then every nested spec matching "+inWorktree(amendSpecPathspec)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("AMEND_RECORD_PATH", inWorktree(AmendPath)),
		wf.Bound("LEDGER_PATH", inWorktree(FindingsLedgerPath)),
		wf.Bound("STEP_BACK_PATH", "the step-back record of round {round} in "+inWorktree(RunDirPath)+
			" ({slug}-roast-<mode>-{round}-step-back.md; mode design for the design loop, pr for the code loop)"),
		wf.Bound("TASK_TREE_DUMP_PATH", inWorktree(treeDumpPath)),
		wf.Bound("REPORT_PATHS", "the roast reports in "+inWorktree(RunDirPath)+", oldest first ({slug}-roast-<mode>-<round>.md)"),
		wf.Bound("REJECTS", "the reject: lines of the failed amend-check run in "+inWorktree(amendRejectsPath)+
			" (none when that file is absent or empty: the first attempt)")),
		wf.Retry(wf.Const(1), noAmend),
		wf.Checkf("lastGood recorded", func(o AmendDraft, _ wf.Ctx) error {
			if o.LastGood == "" {
				return errors.New("lastGood is empty: record HEAD before the amendment")
			}
			return nil
		}))
	started.RouteCases(wf.Cases(func(o AmendDraft) StartStatus { return o.Status }, starts,
		wf.On(AmendWritten, toCheck), wf.On(LastGoodBreach, startThrash)))

	// amend-checked
	toCommit := chk.To(committed, "ok").With(
		git.Commit(wf.KeyOf("redesign", "{loop}", "{cycle}", "specs"), "{integrationWorktree}",
			"redesign {loop}-{cycle}: amend specs", amendSpecPathspec))
	redispatch := chk.To(started, "rejected: restore specs, re-dispatch Amend Mode once").With(rejects.Inc(), restoreSpecs("reject"))
	rejectedTwice := chk.To(aborted, "aborted — amend rejected twice").With(restoreSpecs("rejected-twice"))
	fixCall := chk.To(chk.Cmd, "bad invocation: fix the call and re-run, no restore")
	badCall := chk.To(aborted, "aborted — amend-check bad invocation not fixed").With(restoreSpecs("bad-call"))
	// Arrivals = 1 + re-dispatches (rejects) + bad-invocation repairs, so cap =
	// 2 + rejects leaves one repair of a wrong call: arrival 1 is the check,
	// arrival 2 the repaired call, the third takes the over edge.
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(rejects)), badCall)
	chk.Route(
		wf.On(AmendOK, toCommit),
		wf.OnRoute(AmendRejected, func(c wf.Ctx) wf.Edge[AmendChecked] {
			if c.Count(rejects) >= 1 {
				return rejectedTwice
			}
			return redispatch
		}, rejectedTwice, redispatch),
		wf.On(AmendBadInput, fixCall))

	// specs-committed
	// SpecsCommitted reads git: past the specs commit an unreachable read stops
	// forward as unfiled, never as an abort.
	committed.Observes(git.Head("{integrationWorktree}"), git.RevParse("{integrationWorktree}", "{lastGood}"))
	committed.Retry(wf.Retry[SpecsCommitted](wf.Const(1), committed.To(unfiled, "SpecsCommitted failed x1")).
		OnClass(wf.Unavailable, committed.To(unfiled, "git read unavailable after the specs commit: stop forward")))
	toFiled := committed.To(filed, "specs at HEAD")
	committed.Route(func(bool, wf.Ctx) wf.Edge[SpecsCommitted] { return toFiled }, toFiled)

	// beads-filed
	// The declared candidate keeps the template bead for render and hash; the
	// route closure returns the same edge with one concrete bd.Create per item.
	// Dependencies need the filed ids, so BeadsWire files them after reading the
	// tracker.
	label := "sp:redesign-{loop}-{cycle}"
	issue := bd.Issue{Title: "{work.title}", Description: "{work.description}", Labels: []string{label},
		Parent: "{epic}", NoInheritLabels: true, RootLabel: "sp:{epic}"}
	// A bead that failed to file or to wire is past the specs commit: stop
	// forward as unfiled. The commit itself is checked by SpecsCommitted.
	filedChk := edgeCheck[FiledChecked](d, wire, unfiled)
	wiredChk := edgeCheck[WiredChecked](d, roast, unfiled)
	wireBase := filed.To(filedChk, "beads filed")
	toWire := wireBase.With(bd.Create(bd.IssueKey(label, "{work.title}"), issue))
	filedGiveUp := filed.To(unfiled, "bead filing exhausted after the specs commit: stop, record stays specs-committed")
	filed.Observes(amendFileBeads)
	filed.Retry(wf.Retry[BeadsFiled](wf.Const(2), filedGiveUp))
	noWork := filed.To(roast, "no work items")
	filed.Route(func(p BeadPlan, c wf.Ctx) wf.Edge[BeadsFiled] {
		if len(p.Items) == 0 {
			return noWork
		}
		in := wf.InputOf[RedesignInput](c)
		lbl := fmt.Sprintf("sp:redesign-%s-%d", in.Loop, in.Cycle)
		effs := make([]wf.Effect, len(p.Items))
		// Titles are unique and trimmed: amend-check rejects empty, pipe-bearing and duplicate
		// titles and amend-file-beads exits 2 on them, so IssueKey(lbl, title) names one bead
		// per item on a fresh run and on replay.
		for i, it := range p.Items {
			effs[i] = bd.Create(bd.IssueKey(lbl, it.Title), bd.Issue{Title: it.Title, Description: it.Description,
				Labels: []string{lbl}, Parent: in.EpicID, NoInheritLabels: true, RootLabel: "sp:" + in.EpicID})
		}
		return wireBase.With(effs...)
	}, toWire, noWork)

	// beads-wire
	wire.Observes(bd.ListByLabel(label))
	wireGiveUp := wire.To(unfiled, "bead wiring exhausted after the specs commit: stop, record stays specs-committed")
	wire.Retry(wf.Retry[BeadsWire](wf.Const(2), wireGiveUp))
	roastBase := wire.To(wiredChk, "beads blocked on the items they consume")
	wire.Route(func(deps []beadDep, c wf.Ctx) wf.Edge[BeadsWire] {
		in := wf.InputOf[RedesignInput](c)
		effs := make([]wf.Effect, len(deps))
		for i, d := range deps {
			effs[i] = bd.DepAdd(wf.KeyOf("redesign", string(in.Loop), fmt.Sprint(in.Cycle), "dep", d.Work, d.Blocker),
				d.WorkID, d.BlockerID, "blocked-by "+d.BlockerID+": consumes "+d.Blocker)
		}
		return roastBase.With(effs...)
	}, roastBase.With(bd.DepAdd(wf.KeyOf("redesign", "{loop}", "{cycle}", "dep", "{work.title}", "{blocker.title}"),
		"{work.id}", "{blocker.id}", "blocked-by {blocker.id}: consumes {blocker.title}")))

	// amend design roast: nothing aborts after the specs commit (bead filing
	// ends in RedesignUnfiled, a forward stop), so every child verdict ends the
	// cycle as applied (the roast's findings are fixed
	// in the calling loop; a capped roast is the release's `skipped — design cap spent`).
	roast.Exits(
		wf.OnExit[RoastConverged](roast.To(applied, "converged")),
		wf.OnExit[RoastNotConverged](roast.To(applied, "not converged")),
		wf.OnExit[RoastCapped](roast.To(applied, "design cap spent")),
		wf.OnExit[RoastDegraded](roast.To(applied, "degraded")),
	)
	return wf.Typed[RedesignInput, RedesignResult](d)
}

// The amend cycle works on one enumerated spec set: the root spec plus every
// nested spec in the run dir ({slug}--<name>-design.md). amendSpecGlob is its
// only definition; SPEC_PATHS, amend-check --specs, the specs commit and the
// restore all derive from it.
const (
	amendSpecGlob     = "{slug}*-design.md" // relative to RunDirPath
	amendSpecPathspec = RunDirPath + "/" + amendSpecGlob
	// amendRejectsPath holds the reject: lines of the latest amend-check run,
	// truncated on every run, so the re-dispatch's REJECTS reads the failed run.
	amendRejectsPath = RunDirPath + "/amend-{loop}-{cycle}-rejects.txt"
)

// amendCheckSpecsScript runs amend-check over the spec set. $1 amend-check,
// $2 the spec glob, $3 the root spec, $4 the rejects file, the rest amend-check's
// own flags. The root is always first; no root is bad input (exit 2). The
// reject: lines of stdout are kept in $4 and stdout and the exit pass through.
// No braces: the engine reads {name} in an argv element as a placeholder.
const amendCheckSpecsScript = `check=$1; pat=$2; root=$3; rej=$4; shift 4
: > "$rej"
[ -f "$root" ] || { echo "amend specs: root spec not found: $root" >&2; exit 2; }
shopt -s nullglob
set -- "$@" --specs "$root"
for s in $pat; do [ "$s" = "$root" ] || set -- "$@" "$s"; done
out=$(bash "$check" "$@"); rc=$?
printf '%s\n' "$out"
printf '%s\n' "$out" | grep '^reject:' > "$rej"
exit $rc`

// amendCheckOverSpecs is AmendCheck run through amendCheckSpecsScript: same
// exit contract, --specs supplied by the script from amendSpecGlob.
var amendCheckOverSpecs = func() Script[AmendExit] {
	s := AmendCheck
	s.Argv = []string{"bash", "-c", amendCheckSpecsScript, "amend-check-specs",
		AmendCheck.Argv[1], RunDirPath + "/" + amendSpecGlob, SpecPath, amendRejectsPath}
	return s
}()

// restoreSpecs puts the spec set back to HEAD: tracked specs are checked out,
// untracked ones the amend created are removed. A clean set is a no-op, so
// re-running after a crash is safe; attempt tells the edges apart.
func restoreSpecs(attempt string) wf.ExternalEffect {
	return shell.Effect(wf.KeyOf("redesign", "{loop}", "{cycle}", "restore", attempt),
		shell.Run("bash", "-c", `git checkout -q HEAD -- "$1" && git clean -fq -- "$1"`, "restore-specs", amendSpecPathspec).In("{integrationWorktree}"))
}

// beadDep is one blocked-by edge between filed beads, with their real ids.
type beadDep struct {
	Work      string `json:"work"`    // title
	Blocker   string `json:"blocker"` // title
	WorkID    string `json:"workId"`
	BlockerID string `json:"blockerId"`
}

// wireDeps resolves every BlockedBy title of the plan to the id of the bead
// filed under it. A title with no bead is an error: the edge cannot be wired.
func wireDeps(plan BeadPlan, beads []bd.Issue, in RedesignInput) ([]beadDep, error) {
	ids := map[string]string{}
	for _, b := range beads {
		ids[b.Title] = b.ID
	}
	var out []beadDep
	for _, it := range plan.Items {
		for _, blocker := range it.BlockedBy {
			wid, bid := ids[it.Title], ids[blocker]
			if wid == "" || bid == "" {
				return nil, fmt.Errorf("redesign %s-%d: no bead filed for %q or %q", in.Loop, in.Cycle, it.Title, blocker)
			}
			out = append(out, beadDep{Work: it.Title, Blocker: blocker, WorkID: wid, BlockerID: bid})
		}
	}
	return out, nil
}
