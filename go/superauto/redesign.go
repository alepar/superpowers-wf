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
	Parent      string   `json:"parent,omitempty"` // selected subepic; empty means the run epic
	Description string   `json:"description"`
	BlockedBy   []string `json:"blockedBy"` // titles of the items it consumes from
	// The typed allocation the ownership-closure check reads (ownership.go):
	// the boundaries (files, exported symbols, config fields) the item owns
	// and consumes, and the stubs it replaces with the tests that assert them.
	Owns     []string          `json:"owns,omitempty"`
	Consumes []string          `json:"consumes,omitempty"`
	Replaces []StubReplacement `json:"replaces,omitempty"`
}

// BeadPlan is the bead list amend-file-beads parses from the amend record.
type BeadPlan struct {
	Items      []WorkItem        `json:"items"`
	Supersedes []beadReplacement `json:"supersedes,omitempty"`
}

// beadReplacement maps an obsolete bead to a replacement work title. The
// replacement is resolved to its actual tracker ID only after filing succeeds.
type beadReplacement struct {
	Old         string `json:"old"`
	Replacement string `json:"replacement"`
}

type beadFiling struct {
	Plan     BeadPlan   `json:"plan"`
	Existing []bd.Issue `json:"existing"`
}

type beadWiring struct {
	Deps       []beadDep         `json:"deps"`
	Supersedes []beadReplacement `json:"supersedes"` // replacement is now a resolved ID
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

	started := wf.NewAgent[Started, AmendDraft](d).Dispatch(wf.ModelTier(wf.TierStrong))
	chk := Invoke[AmendChecked](d, amendCheckOverSpecs,
		"--loop", "{loop}", "--amend", inRecords(AmendPath), "--ledger", inRecords(FindingsLedgerPath))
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
	amendFileBeads := shell.Observe(shell.Run(append(slices.Clone(AmendFileBeads.Argv), "--amend", inRecords(AmendPath))...).In("{workdir}"))
	filed := wf.NewCompute[BeadsFiled, beadFiling](d, func(c wf.Ctx) (beadFiling, error) {
		res, err := wf.Observed(c, amendFileBeads)
		if err != nil {
			return beadFiling{}, err
		}
		if res.Exit != 0 {
			return beadFiling{}, fmt.Errorf("amend-file-beads exited %s: %s", AmendFileBeadsExit(res.Exit), strings.TrimSpace(res.Stderr))
		}
		var plan BeadPlan
		if err := json.Unmarshal([]byte(res.Stdout), &plan); err != nil {
			return beadFiling{}, fmt.Errorf("amend-file-beads stdout is not a BeadPlan: %w", err)
		}
		existing, err := wf.Observed(c, bd.ListByLabel("sp:redesign-{loop}-{cycle}"))
		if err != nil {
			return beadFiling{}, err
		}
		if len(plan.Items) != 0 || len(plan.Supersedes) != 0 {
			in := wf.InputOf[RedesignInput](c)
			root, err := wf.Observed(c, bd.Show("{epic}"))
			if err != nil {
				return beadFiling{}, err
			}
			if root.ID != in.EpicID || root.Type != "epic" {
				return beadFiling{}, fmt.Errorf("invalid amendment root %q", in.EpicID)
			}
			tree, err := wf.Observed(c, bd.ListByLabel("sp:{epic}"))
			if err != nil {
				return beadFiling{}, err
			}
			if err := validateAmendTrackerIdentities(plan, tree, in); err != nil {
				return beadFiling{}, err
			}
		}
		return beadFiling{Plan: plan, Existing: existing}, nil
	})
	wire := wf.NewCompute[BeadsWire, beadWiring](d, func(c wf.Ctx) (beadWiring, error) {
		beads, err := wf.Observed(c, bd.ListByLabel("sp:redesign-{loop}-{cycle}"))
		if err != nil {
			return beadWiring{}, err
		}
		in := wf.InputOf[RedesignInput](c)
		var tree []bd.Issue
		if len(wf.ComputedOf(c, filed).Plan.Items) != 0 || in.Loop == LoopDesign {
			tree, err = wf.Observed(c, bd.ListByLabel("sp:{epic}"))
			if err != nil {
				return beadWiring{}, err
			}
		}
		return resolveBeadWiring(wf.ComputedOf(c, filed).Plan, beads, tree, in)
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

	amend := wf.NewArtifact[AmendRecord](started, "amend", inRecords(AmendPath))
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
	blockedAmend := started.To(aborted, "amend blocked: aborted, specs restored").With(restoreSpecs("no-amend"))
	started.Spec(tieredPromptFile(SkillPrompt("super-design/amend-prompt.md"), wf.ChildInput(), amend,
		wf.Bound("LOOP", "{loop}"), wf.Bound("K", "{cycle}"),
		// The spec files the amend may edit: the root spec, then any nested spec beside it.
		wf.Bound("SPEC_PATHS", "the root spec "+inWorktree(SpecPath)+", then every nested spec matching "+inWorktree(amendSpecPathspec)),
		wf.Bound("ROOT_SPEC_PATH", inWorktree(SpecPath)), wf.Bound("AMEND_RECORD_PATH", inRecords(AmendPath)),
		wf.Bound("LEDGER_PATH", inRecords(FindingsLedgerPath)),
		wf.Bound("STEP_BACK_PATH", "the step-back record of round {round} in "+inRecords("")+
			" ({slug}-roast-<mode>-{round}-step-back.md; mode design for the design loop, pr for the code loop)"),
		wf.Bound("TASK_TREE_DUMP_PATH", inRecords(treeDumpPath)),
		wf.Bound("REPORT_PATHS", "the roast reports in "+inRecords("")+", oldest first ({slug}-roast-<mode>-<round>.md)"),
		wf.Bound("REJECTS", "the reject: lines of the failed amend-check run in "+inRecords(amendRejectsPath)+
			" (none when that file is absent or empty: the first attempt)")),
		wf.Retry(wf.Const(1), noAmend).OnClass(wf.Blocked, blockedAmend).NoHalt(),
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
		Parent: "{work.parent}", NoInheritLabels: true, RootLabel: "sp:{epic}"}
	// A bead that failed to file or to wire is past the specs commit: stop
	// forward as unfiled. The commit itself is checked by SpecsCommitted.
	filedChk := edgeCheck[FiledChecked](d, wire, unfiled)
	wiredChk := edgeCheck[WiredChecked](d, roast, unfiled)
	wireBase := filed.To(filedChk, "beads filed")
	toWire := wireBase.With(bd.UpdateStatus(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "reopen"), "{epic}", bd.Open), bd.Create(wf.KeyOf("bd", label, "{epic}", "{work.parent}", "{work.title}"), issue))
	filedGiveUp := filed.To(unfiled, "bead filing exhausted after the specs commit: stop, record stays specs-committed")
	filed.Observes(amendFileBeads, bd.ListByLabel(label), bd.Show("{epic}"), bd.ListByLabel("sp:{epic}"))
	filed.Retry(wf.Retry[BeadsFiled](wf.Const(2), filedGiveUp))
	noWork := filed.To(roast, "no work items")
	filed.Route(func(p beadFiling, c wf.Ctx) wf.Edge[BeadsFiled] {
		if len(p.Plan.Items) == 0 {
			return noWork
		}
		in := wf.InputOf[RedesignInput](c)
		lbl := fmt.Sprintf("sp:redesign-%s-%d", in.Loop, in.Cycle)
		effs := []wf.Effect{bd.UpdateStatus(wf.KeyOf("redesign", in.EpicID, string(in.Loop), fmt.Sprint(in.Cycle), "reopen"), in.EpicID, bd.Open)}
		// Adopt existing cycle-label/title records only under the selected parent.
		// New keys include root and parent so equal titles in other trees cannot
		// satisfy the adapter replay check.
		for _, it := range p.Plan.Items {
			parent := workParent(it, in)
			if slices.ContainsFunc(p.Existing, func(b bd.Issue) bool { return b.ID != "" && b.Title == it.Title && b.Parent == parent }) {
				continue
			}
			effs = append(effs, bd.Create(wf.KeyOf("bd", lbl, in.EpicID, parent, it.Title), bd.Issue{Title: it.Title, Description: it.Description,
				Labels: []string{lbl}, Parent: parent, NoInheritLabels: true, RootLabel: "sp:" + in.EpicID}))
		}
		return wireBase.With(effs...)
	}, toWire, noWork)

	// beads-wire
	wire.Observes(bd.ListByLabel(label), bd.ListByLabel("sp:{epic}"))
	wireGiveUp := wire.To(unfiled, "bead wiring exhausted after the specs commit: stop, record stays specs-committed")
	wire.Retry(wf.Retry[BeadsWire](wf.Const(2), wireGiveUp))
	roastBase := wire.To(wiredChk, "beads blocked on the items they consume")
	wire.Route(func(w beadWiring, c wf.Ctx) wf.Edge[BeadsWire] {
		in := wf.InputOf[RedesignInput](c)
		var effs []wf.Effect
		for _, d := range w.Deps {
			effs = append(effs, bd.DepAdd(wf.KeyOf("redesign", in.EpicID, string(in.Loop), fmt.Sprint(in.Cycle), "dep", d.WorkID, d.BlockerID),
				d.WorkID, d.BlockerID, "blocked-by "+d.BlockerID+": consumes "+d.Blocker))
		}
		for _, r := range w.Supersedes {
			effs = append(effs, bd.Supersede(wf.KeyOf("redesign", in.EpicID, string(in.Loop), fmt.Sprint(in.Cycle), "supersede", r.Old, r.Replacement), r.Old, r.Replacement))
		}
		return roastBase.With(effs...)
	}, roastBase.With(bd.DepAdd(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "dep", "{work.id}", "{blocker.id}"),
		"{work.id}", "{blocker.id}", "blocked-by {blocker.id}: consumes {blocker.title}"),
		bd.Supersede(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "supersede", "{old.id}", "{replacement.id}"), "{old.id}", "{replacement.id}")))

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
	amendSpecGlob     = "*-design.md" // relative to SpecDirPath
	amendSpecPathspec = SpecDirPath + "/" + amendSpecGlob
	// amendRejectsPath holds the reject: lines of the latest amend-check run,
	// truncated on every run, so the re-dispatch's REJECTS reads the failed run.
	amendRejectsPath = "amend-{loop}-{cycle}-rejects.txt"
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
		AmendCheck.Argv[1], amendSpecPathspec, SpecPath, inRecords(amendRejectsPath)}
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

func workParent(it WorkItem, in RedesignInput) string {
	if it.Parent != "" {
		return it.Parent
	}
	return in.EpicID
}

// filedIDs rejects missing or ambiguous tracker identities before any wiring
// effect can run. A same-title bead under a different parent cannot substitute.
func filedIDs(plan BeadPlan, beads []bd.Issue, in RedesignInput) (map[string]string, error) {
	ids := map[string]string{}
	for _, it := range plan.Items {
		for _, b := range beads {
			if b.Title != it.Title || b.Parent != workParent(it, in) {
				continue
			}
			if b.ID == "" {
				continue
			}
			if ids[it.Title] != "" && ids[it.Title] != b.ID {
				return nil, fmt.Errorf("ambiguous filed bead for %q", it.Title)
			}
			ids[it.Title] = b.ID
		}
		if ids[it.Title] == "" {
			return nil, fmt.Errorf("redesign %s-%d: no bead filed for %q under %s", in.Loop, in.Cycle, it.Title, workParent(it, in))
		}
	}
	// Existing same-cycle work can be a prerequisite of an amendment item.
	for _, it := range plan.Items {
		for _, title := range it.BlockedBy {
			if ids[title] != "" {
				continue
			}
			for _, b := range beads {
				if b.Title == title && b.Parent == workParent(it, in) && b.ID != "" {
					if ids[title] != "" && ids[title] != b.ID {
						return nil, fmt.Errorf("ambiguous blocker %q", title)
					}
					ids[title] = b.ID
				}
			}
		}
	}
	return ids, nil
}

// wireDeps resolves work prerequisites against parent-qualified filed IDs.
func wireDeps(plan BeadPlan, beads []bd.Issue, in RedesignInput) ([]beadDep, error) {
	ids, err := filedIDs(plan, beads, in)
	if err != nil {
		return nil, err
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

// The all-status root-label list is only a candidate set: a copied label does
// not establish ownership. Follow actual parent relationships back to the root.
// Closed (including superseded) descendants remain members during replay.
func validateAmendTrackerIdentities(plan BeadPlan, tree []bd.Issue, in RedesignInput) error {
	byID := make(map[string]bd.Issue, len(tree))
	for _, b := range tree {
		if b.ID != "" {
			byID[b.ID] = b
		}
	}
	inTree := func(id string) bool {
		seen := map[string]bool{}
		for id != in.EpicID {
			if id == "" || seen[id] {
				return false
			}
			seen[id] = true
			b, ok := byID[id]
			if !ok {
				return false
			}
			id = b.Parent
		}
		return in.EpicID != ""
	}
	for _, it := range plan.Items {
		parent := workParent(it, in)
		if !inTree(parent) || (parent != in.EpicID && byID[parent].Type != "epic") {
			return fmt.Errorf("amendment parent %q is not an epic in %s", parent, in.EpicID)
		}
	}
	for _, r := range plan.Supersedes {
		if r.Old == in.EpicID || !inTree(r.Old) {
			return fmt.Errorf("superseded issue %q is not a descendant of %s", r.Old, in.EpicID)
		}
	}
	return nil
}

func resolveBeadWiring(plan BeadPlan, beads, tree []bd.Issue, in RedesignInput) (beadWiring, error) {
	if err := validateAmendTrackerIdentities(plan, tree, in); err != nil {
		return beadWiring{}, err
	}
	deps, err := wireDeps(plan, beads, in)
	if err != nil {
		return beadWiring{}, err
	}
	out := beadWiring{Deps: deps}
	if in.Loop != LoopDesign {
		return out, nil
	}
	ids, err := filedIDs(plan, beads, in)
	if err != nil {
		return beadWiring{}, err
	}
	for _, r := range plan.Supersedes {
		replacement := ids[r.Replacement]
		if r.Old == "" || replacement == "" || r.Old == replacement {
			return beadWiring{}, fmt.Errorf("unresolved or invalid supersedes mapping %q -> %q", r.Old, r.Replacement)
		}
		out.Supersedes = append(out.Supersedes, beadReplacement{Old: r.Old, Replacement: replacement})
	}
	var sweep string
	for _, b := range tree {
		if strings.HasPrefix(b.Title, "Integration sweep:") {
			if b.ID == "" || (sweep != "" && sweep != b.ID) {
				return beadWiring{}, errors.New("invalid or ambiguous Integration sweep identity")
			}
			sweep = b.ID
		}
	}
	if sweep != "" {
		for _, it := range plan.Items {
			if sweep == ids[it.Title] {
				return beadWiring{}, errors.New("amendment work item is the Integration sweep")
			}
			out.Deps = append(out.Deps, beadDep{Work: "Integration sweep", Blocker: "all leaves (integration sweep)", WorkID: sweep, BlockerID: ids[it.Title]})
		}
	}
	return out, nil
}
