package superauto

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strconv"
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
	LastGood string      `json:"lastGood" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"` // HEAD before the amendment, recorded in redesign-<loop>-<K>
	Amend    AmendRecord `json:"amend"`
	// The ledger (spec I2, writer 4): Claimed names the work-item entry ids the
	// amend fixes, Deferrals the ones it sets aside with a classed reason. They
	// are written after the specs commit, so a restored amend claims nothing.
	Claimed   []string      `json:"claimed,omitempty"`
	Deferrals []fixDeferral `json:"deferrals,omitempty"`
}

// amendItemsOut is AmendItems' output: the work items, and the ledger Seq at
// the cycle's first attempt (a claim before it is the local fixer's, settled
// by the site-1 rule).
type amendItemsOut struct {
	Items    string `json:"items"`
	StartSeq int    `json:"startSeq"`
}

// amendDeltaOut is the amend roast's Delta (specDelta over lastGood..HEAD with
// the amend's claimed anchors) and the claimed entries whose anchor is in the
// pre-closure changed set (site-2 settlement, spec I2 condition 1).
type amendDeltaOut struct {
	NoChange bool     `json:"noChange"`
	Delta    []string `json:"delta"`
	Changed  []string `json:"changed"`
	Landed   []string `json:"landed"`
}

// Marker types of the site-2 ledger states.
type (
	// AmendItems writes the open design entries as work items before the
	// designer: the cycle's start state.
	AmendItems struct{}
	// AmendClaims records the designer's claims and deferrals (writer 4) after
	// the specs commit.
	AmendClaims struct{}
	// AmendDelta computes the amend roast's Delta, or the no-op route.
	AmendDelta struct{}
	// AmendRouteBack is the site-2 exit's fixer target: it counts the route-back
	// and re-dispatches the designer.
	AmendRouteBack struct{}
	// AmendGiveUp ends an attempt that produced no committed amend: the first
	// aborts the cycle; a route-back's is a no-op attempt, back to the exit.
	AmendGiveUp struct{}
	// AmendRounds is the caller's state after an applied cycle: it raises
	// roastDesignRound once per amend roast the cycle ran (AmendRounds).
	AmendRounds struct{}
)

// amendRoundIncs is one roastDesignRound rise per amend roast the cycle ran,
// plus the extra effects of the caller's edge. Callers count at least one per
// applied cycle, as before the route-back: a cycle that ran no amend roast
// (a no-op first attempt) still spends its round.
func amendRoundIncs(round wf.Counter, n int, extra ...wf.Effect) []wf.Effect {
	effs := slices.Clone(extra)
	for range n {
		effs = append(effs, round.Inc())
	}
	return effs
}

// amendDiffScript prints the spec diff lastGood..HEAD for specDelta. $1
// lastGood, $2 the spec pathspec, $3 the root spec. No change prints nothing
// (a no-op amend); a change outside the root spec prints two diff headers,
// which specDelta reads as unparseable (the full section list). No braces: the
// engine reads them as placeholders.
const amendDiffScript = `set -e
files=$(git diff --name-only "$1" HEAD -- "$2")
[ -n "$files" ] || exit 0
if [ "$files" != "$3" ]; then printf 'diff --git a/x b/x\ndiff --git a/y b/y\n'; exit 0; fi
git diff "$1" HEAD -- "$3"`

// amendLanded is the site-2 landing: the claimed entries whose anchor, or the
// location of one of their keys, resolves to a section in the amend's
// pre-closure changed set. An anchor that resolves to no heading lands on any
// non-empty change.
func amendLanded(l Ledger, claimed []string, spec string, changed []string) []string {
	secs := specSections(spec)
	in := map[string]bool{}
	for _, c := range changed {
		in[specNormalize(c)] = true
	}
	var out []string
	for _, id := range claimed {
		e, ok := l.Entry(id)
		if !ok {
			continue
		}
		locs := entryLocations(e)
		resolved, landed := false, false
		for _, loc := range locs {
			for _, i := range specResolve(loc, secs) {
				resolved = true
				landed = landed || in[specNormalize(secs[i].name)]
			}
		}
		if landed || (!resolved && len(changed) > 0) {
			out = append(out, id)
		}
	}
	return out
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
	Size     *TaskSize         `json:"size,omitempty"`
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
	// Facts are the typed facts of each filed item, by its resolved ID: what
	// the graph gate reads back from the bead's metadata (graph-gate A1).
	Facts []beadFacts `json:"facts,omitempty"`
}

// beadFacts is one filed bead's typed allocation.
type beadFacts struct {
	ID       string            `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Owns     []string          `json:"owns,omitempty"`
	Consumes []string          `json:"consumes,omitempty"`
	Replaces []StubReplacement `json:"replaces,omitempty"`
	Size     *TaskSize         `json:"size,omitempty"`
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
	// amendRouteBacks counts the site-2 exit's route-backs into this cycle's
	// designer: each re-dispatch is one more amend attempt, so the attempt-bound
	// caps (amend-check visits, the roast round) count it.
	routeBacks := d.Counter("amendRouteBacks")
	opts := wf.Options[Options](d)
	ledgerRead := ledgerObservation()

	amendRoasts := d.Counter("amendRoasts") // amend roasts run this cycle (RedesignResult.AmendRounds)
	// The compute reads its own previous output (the cycle's start Seq), so
	// the variable is declared before the state it holds.
	var items *wf.Compute[AmendItems, amendItemsOut]
	items = wf.NewCompute[AmendItems, amendItemsOut](d, func(c wf.Ctx) (amendItemsOut, error) {
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return amendItemsOut{}, err
		}
		start := l.Seq
		if c.Count(routeBacks) > 0 {
			start = wf.ComputedOf(c, items).StartSeq
		}
		return amendItemsOut{Items: WorkItems(l.OpenSet(OwnerDesign)), StartSeq: start}, nil
	})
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
	wireTree := gateTreeObs("{epic}")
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
		w, err := resolveBeadWiring(wf.ComputedOf(c, filed).Plan, beads, tree, in)
		if err != nil || len(w.Supersedes) == 0 {
			return w, err
		}
		// A superseded bead's open dependents move onto its replacement (item
		// 85): the dependency rows are in the gate's tree read.
		gt, err := readGateTree(c, wireTree)
		if err != nil {
			return beadWiring{}, err
		}
		w.Deps = append(w.Deps, repointDependents(gt, w.Supersedes, w.Deps)...)
		w.Facts = inheritFacts(gt, w.Supersedes, w.Facts)
		return w, nil
	})
	specRead := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "spec", SpecPath).In("{integrationWorktree}"))
	diffRead := shell.Observe(shell.Run("bash", "-c", amendDiffScript, "amend-diff", "{lastGood}", amendSpecPathspec, SpecPath).In("{integrationWorktree}"))
	claims := wf.NewCompute[AmendClaims, Ledger](d, func(c wf.Ctx) (Ledger, error) {
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return Ledger{}, err
		}
		if !wf.ComputedOf(c, committed) {
			return l, nil // nothing committed: a no-op amend claims nothing
		}
		o := wf.OutputOf(c, started)
		return designFixLedger(l, fixOut{Claimed: o.Claimed, Deferrals: o.Deferrals}), nil
	})
	delta := wf.NewCompute[AmendDelta, amendDeltaOut](d, func(c wf.Ctx) (amendDeltaOut, error) {
		diff, err := wf.Observed(c, diffRead)
		if err != nil {
			return amendDeltaOut{}, err
		}
		if diff.Exit != 0 {
			// A failed diff is no evidence of a no-op amend: stop forward.
			return amendDeltaOut{}, fmt.Errorf("amend spec diff exited %d: %s", diff.Exit, strings.TrimSpace(diff.Stderr))
		}
		spec, err := wf.Observed(c, specRead)
		if err != nil {
			return amendDeltaOut{}, err
		}
		l, err := observedLedger(c, ledgerRead)
		if err != nil {
			return amendDeltaOut{}, err
		}
		claimed := wf.OutputOf(c, started).Claimed
		// A claimed entry's full Location (from its keys) resolves by heading
		// or by decision label; its identity anchor alone often names neither.
		var anchors []string
		for _, id := range claimed {
			if e, ok := l.Entry(id); ok {
				anchors = append(anchors, strings.Join(entryLocations(e), "; "))
			}
		}
		res := specDelta(diff.Stdout, spec.Stdout, anchors...)
		return amendDeltaOut{NoChange: res.NoChange, Delta: res.Delta, Changed: res.Changed,
			Landed: amendLanded(l, claimed, spec.Stdout, res.Changed)}, nil
	})
	roast := wf.NewSub[AmendRoast](d, roastChild, func(c wf.Ctx) RoastInput {
		in := wf.InputOf[RedesignInput](c)
		// Amend Mode's design roast spends the design cap (invariant 6). The
		// parent counts it: super-design's Amend and the top level's AmendDesign
		// raise roastDesignRound on their RedesignApplied exit, the only exit
		// reached after the amend roast ran; a child counter would start at zero
		// on every entry. The amend roast is the round after the parent's current
		// one, under the cap that includes this cycle.
		// A route-back's amend roast is one round further (spec II2: it judges
		// only the delta).
		return RoastInput{Mode: ModeDesign, Source: SourceAmendRoast, Head: "HEAD", Target: in.Spec,
			Iteration: in.Round + 1 + c.Count(routeBacks), Cap: in.RoundBase + 3 + in.Cycle,
			Delta: wf.ComputedOf(c, delta).Delta, EpicID: in.EpicID, Run: in.Run, Options: in.Options}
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
	wf.Yield(applied, func(c wf.Ctx) RedesignResult {
		return RedesignResult{Outcome: Applied, Amend: wf.RefOf(c, amend), AmendRounds: c.Count(amendRoasts)}
	})
	wf.Yield(aborted, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Aborted, Amend: wf.RefOf(c, amend)} })
	wf.Yield(thrash, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Thrash, Amend: wf.RefOf(c, amend)} })
	wf.Yield(unfiled, func(c wf.Ctx) RedesignResult { return RedesignResult{Outcome: Unfiled, Amend: wf.RefOf(c, amend)} })

	// Site 2 of the findings contract (spec I3): the AmendRoast exit, before the
	// cycle ends applied. Its fixer is the Amend Mode designer (through
	// AmendRouteBack), budget 3 + cycle; a no-op amend comes straight back.
	rb := wf.NewCompute[AmendRouteBack, bool](d, func(wf.Ctx) (bool, error) { return true, nil })
	exit := ledgerExit(d, LedgerExitInputs{
		Owner: OwnerDesign,
		Site: func(c wf.Ctx) string {
			in := wf.InputOf[RedesignInput](c)
			return fmt.Sprintf("amend-%s-%d", in.Loop, in.Cycle)
		},
		// A route-back is worth an attempt only while an amend roast round is
		// left under the cycle's cap (3 + cycle, counted after the carried
		// rounds a successor's numbering starts from: Round includes them,
		// so the cap does too, spw-666); past it the exit is escalate-only.
		Budget: func(c wf.Ctx) int {
			in := wf.InputOf[RedesignInput](c)
			if in.Round+1+c.Count(routeBacks)+1 > in.RoundBase+3+in.Cycle {
				return 0
			}
			return 3 + in.Cycle
		},
		Fixer: rb, Onward: applied, Restart: unfiled,
		// Budget's ceiling: 3 + cycle, and a redesign runs at most two cycles
		// (the redesign gates' MaxVisits(2)).
		FixerVisits: ptr(wf.Const(5)),
		EpicBeads:   bd.ListByLabel("sp:{epic}"), Head: git.RevParse("{integrationWorktree}", "HEAD"),
		Epic:       func(c wf.Ctx) string { return wf.InputOf[RedesignInput](c).EpicID },
		Autonomous: wf.Field(opts, func(o *Options) *bool { return &o.Autonomous }).Is(true),
		Parked:     func(c wf.Ctx) bool { return wf.InputOf[RedesignInput](c).Options.Autonomous },
		// Site-2 landing: this cycle's claims land on the amend's changed set; a
		// claim made before the cycle (the local spec fixer's) lands by the
		// site-1 rule, a following full-spec round being the check.
		Landed: func(c wf.Ctx, e LedgerEntry, _ []bd.Issue, head string) (string, string, bool) {
			if claimSeq(e) < wf.ComputedOf(c, items).StartSeq {
				return e.Bead, head, true
			}
			return e.Bead, head, slices.Contains(wf.ComputedOf(c, delta).Landed, e.ID)
		},
	})
	d.SetPolicy(wf.Policy(exit.Policy))
	rbNext := rb.To(items, "route-back: amend again").With(routeBacks.Inc())
	rb.Then(rbNext)

	// AmendGiveUp: the first attempt aborts the cycle; a route-back attempt that
	// committed nothing is a no-op amend, back to the exit (past the first
	// attempt's commit nothing aborts).
	giveUp := wf.NewCompute[AmendGiveUp, bool](d, func(c wf.Ctx) (bool, error) { return c.Count(routeBacks) > 0, nil })
	giveUpEnum := wf.NewEnum(d, "amend-give-up/route-back", false, true)
	giveUp.RouteCases(wf.Cases[AmendGiveUp, bool](func(b bool) bool { return b }, giveUpEnum,
		wf.On(false, giveUp.To(aborted, "first attempt: aborted, specs restored")),
		wf.On(true, giveUp.To(exit.Check, "route-back attempt: no amend, back to the exit"))))

	// AmendItems: the work items, then the designer.
	items.Observes(ledgerRead)
	items.Retry(wf.Retry[AmendItems](wf.Const(1), items.To(giveUp, "AmendItems failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, items.To(giveUp, "ledger unavailable: give up the attempt")).
		OnClass(wf.Blocked, items.To(giveUp, "work items not written: give up")))
	itemsBase := items.To(started, "work items written")
	// A route-back keeps the exit's work items (its route-back entries); only
	// the first attempt writes the open design entries.
	items.Route(func(o amendItemsOut, c wf.Ctx) wf.Edge[AmendItems] {
		if c.Count(routeBacks) > 0 {
			return itemsBase
		}
		return itemsBase.With(coverageFileEffect(wf.KeyOf("ledger-work", "amend-{loop}-{cycle}", "0"), inRecords(LedgerWorkItemsPath), o.Items))
	}, itemsBase, itemsBase.With(coverageFileEffect(wf.KeyOf("ledger-work", "amend-{loop}-{cycle}", "{attempt}"), inRecords(LedgerWorkItemsPath), "{items}")))

	// started
	toCheck := started.To(chk.Cmd, "amend written")
	startThrash := started.To(thrash, "lastGood breach")
	noAmend := started.To(giveUp, "aborted — no amend produced").Optional().With(restoreSpecs("no-amend"))
	blockedAmend := started.To(giveUp, "amend blocked: aborted, specs restored").Optional().With(restoreSpecs("no-amend"))
	started.Spec(tieredPromptFile(stateOf(d, "Started"), SkillPrompt("super-design/amend-prompt.md"), wf.ChildInput(), amend,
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
			" (none when that file is absent or empty: the first attempt)"),
		wf.Bound("LEDGER_WORK_ITEMS", inRecords(LedgerWorkItemsPath))),
		wf.Retry(wf.Const(1), noAmend).OnClass(wf.Blocked, blockedAmend),
		wf.Checkf("lastGood recorded", func(o AmendDraft, _ wf.Ctx) error {
			if o.LastGood == "" {
				return errors.New("lastGood is empty: record HEAD before the amendment")
			}
			return nil
		}).Accepts(AmendDraft{Status: AmendWritten, LastGood: "0123456789012345678901234567890123456789"}).Refuses(AmendDraft{Status: AmendWritten}, "lastGood is empty: record HEAD before the amendment"))
	started.RouteCases(wf.Cases(func(o AmendDraft) StartStatus { return o.Status }, starts,
		wf.On(AmendWritten, toCheck), wf.On(LastGoodBreach, startThrash)))

	// amend-checked
	toCommit := chk.To(committed, "ok").Optional().With(
		git.Commit(wf.KeyOf("redesign", "{loop}", "{cycle}", "specs", "{lastGood}"), "{integrationWorktree}",
			"redesign {loop}-{cycle}: amend specs", amendSpecPathspec))
	redispatch := chk.To(started, "rejected: restore specs, re-dispatch Amend Mode once").Optional().With(rejects.Inc(), restoreSpecs("reject"))
	rejectedTwice := chk.To(giveUp, "aborted — amend rejected twice").Optional().With(restoreSpecs("rejected-twice"))
	fixCall := chk.To(chk.Cmd, "bad invocation: fix the call and re-run, no restore")
	badCall := chk.To(giveUp, "aborted — amend-check bad invocation not fixed").Optional().With(restoreSpecs("bad-call"))
	// Arrivals = 1 + re-dispatches (rejects) + bad-invocation repairs, so cap =
	// 2 + rejects leaves one repair of a wrong call: arrival 1 is the check,
	// arrival 2 the repaired call, the third takes the over edge. Each site-2
	// route-back is one more attempt with its own check.
	wf.MaxVisits(wf.Const(2).Plus(wf.Count(rejects)).Plus(wf.Count(routeBacks)), badCall)
	chk.Route(
		wf.On(AmendOK, toCommit),
		wf.OnRoute(AmendRejected, func(c wf.Ctx) wf.Edge[AmendChecked] {
			// One re-dispatch per attempt: attempt k (k-1 route-backs) may
			// re-dispatch while the rejects so far stay under k.
			if c.Count(rejects) >= 1+c.Count(routeBacks) {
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
	toClaims := committed.To(claims, "specs at HEAD")
	committed.Then(toClaims)

	// amend claims (writer 4): after the commit, never before, so a restored
	// amend claims nothing.
	claims.Observes(ledgerRead)
	claims.Retry(wf.Retry[AmendClaims](wf.Const(1), claims.To(unfiled, "AmendClaims failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, claims.To(unfiled, "ledger unavailable after the specs commit: stop forward")).
		OnClass(wf.Blocked, claims.To(unfiled, "claims not recorded: unfiled")))
	claimsBase := claims.To(filed, "claims recorded")
	claims.Route(func(l Ledger, _ wf.Ctx) wf.Edge[AmendClaims] {
		return claimsBase.With(ledgerWriteEffect(ledgerWriteKey("amend-{loop}-{cycle}", "{lastGood}", strconv.Itoa(l.Seq)), l))
	}, claimsBase.With(ledgerWriteEffect(ledgerWriteKey("amend-{loop}-{cycle}", "{lastGood}", "{seq}"), NewLedger())))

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
	wiredChk := graphGateState[RedesignGated, RedesignGateRepair](d, "{epic}", delta, unfiled)
	wireBase := filed.To(wire, "beads filed")
	toWire := wireBase.With(bd.UpdateStatus(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "reopen"), "{epic}", bd.Open), bd.Create(wf.KeyOf("bd", label, "{epic}", "{work.parent}", "{work.title}"), issue))
	filedGiveUp := filed.To(unfiled, "bead filing exhausted after the specs commit: stop, record stays specs-committed")
	filed.Observes(amendFileBeads, bd.ListByLabel(label), bd.Show("{epic}"), bd.ListByLabel("sp:{epic}"))
	filed.Retry(wf.Retry[BeadsFiled](wf.Const(2), filedGiveUp).
		OnClass(wf.Blocked, filed.To(trackerRepair[BeadsFiledTrackerRefused, BeadsFiledTrackerRepair](d, "{epic}", filed, unfiled), TrackerRefusedLabel)))
	noWork := filed.To(delta, "no work items")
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
	wire.Observes(bd.ListByLabel(label), bd.ListByLabel("sp:{epic}"), wireTree)
	wireGiveUp := wire.To(unfiled, "bead wiring exhausted after the specs commit: stop, record stays specs-committed")
	wire.Retry(wf.Retry[BeadsWire](wf.Const(2), wireGiveUp).
		OnClass(wf.Blocked, wire.To(trackerRepair[BeadsWireTrackerRefused, BeadsWireTrackerRepair](d, "{epic}", wire, unfiled), TrackerRefusedLabel)))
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
		for _, f := range w.Facts {
			effs = append(effs, factsEffect(wf.KeyOf("redesign", in.EpicID, string(in.Loop), fmt.Sprint(in.Cycle), "facts", f.ID), f))
		}
		return roastBase.With(effs...)
	}, roastBase.With(bd.DepAdd(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "dep", "{work.id}", "{blocker.id}"),
		"{work.id}", "{blocker.id}", "blocked-by {blocker.id}: consumes {blocker.title}"),
		bd.Supersede(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "supersede", "{old.id}", "{replacement.id}"), "{old.id}", "{replacement.id}"),
		factsEffect(wf.KeyOf("redesign", "{epic}", "{loop}", "{cycle}", "facts", "{work.id}"), beadFacts{ID: "{work.id}"})))

	// amend design roast: nothing aborts after the specs commit (bead filing
	// ends in RedesignUnfiled, a forward stop), so every child verdict ends the
	// cycle as applied (the roast's findings are fixed
	// in the calling loop; a capped roast is the release's `skipped — design cap spent`).
	// amend delta: a no-op amend skips the roast (spec II2); its claims settle
	// nothing, since no judging round followed them.
	delta.Observes(diffRead, specRead, ledgerRead)
	delta.Retry(wf.Retry[AmendDelta](wf.Const(1), delta.To(unfiled, "AmendDelta failed x1")).
		OnClass(wf.Unavailable, delta.To(unfiled, "spec diff or ledger unavailable: stop forward")))
	deltaEnum := wf.NewEnum(d, "amend-delta/no-change", false, true)
	delta.RouteCases(wf.Cases[AmendDelta, amendDeltaOut](func(o amendDeltaOut) bool { return o.NoChange }, deltaEnum,
		wf.On(false, delta.To(roast, "delta computed: the amend roast").With(amendRoasts.Inc())),
		wf.On(true, delta.To(exit.Check, "no-op amend: no roast, the ledger exit"))))

	// The amend roast's verdicts all go through the site-2 exit (spec I3: not
	// converged no longer means applied); its onward route is applied.
	roast.Exits(
		wf.OnExit[RoastConverged](roast.To(exit.Check, "converged: the ledger exit")),
		wf.OnExit[RoastNotConverged](roast.To(exit.Check, "not converged: the ledger exit")),
		wf.OnExit[RoastCapped](roast.To(exit.Check, "design cap spent: the ledger exit")),
		wf.OnExit[RoastDegraded](roast.To(exit.Check, "degraded: the ledger exit")),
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
	ids, err := filedIDs(plan, beads, in)
	if err != nil {
		return beadWiring{}, err
	}
	out := beadWiring{Deps: deps}
	for _, it := range plan.Items {
		if len(it.Owns)+len(it.Consumes)+len(it.Replaces) > 0 || it.Size != nil {
			out.Facts = append(out.Facts, beadFacts{ID: ids[it.Title], Owns: it.Owns, Consumes: it.Consumes, Replaces: it.Replaces, Size: it.Size})
		}
	}
	if in.Loop != LoopDesign {
		return out, nil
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
