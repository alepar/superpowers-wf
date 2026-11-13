package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// FixRoundCap is the number of fix rounds a run may spend (spec D5): superauto's
// round-cap edge reads wf.Const(FixRoundCap).Plus(wf.Count(redesignCyclesCode)).
//
// Owns: the value of the cap. Does not own the round counter or the edge that
// enforces it; each caller counts its own rounds and routes its own cap exit.
// New behavior (a different cap, a per-loop cap) goes in the caller's cap edge,
// not here. Role: shared constant read by the callers' cap checks.
const FixRoundCap = 2

// FixItemSource maps one finding source to the round's punch items. The
// deferred keys are the findings the source set aside; FixLoop carries them
// through (topFixBeads.Deferred and DeferredKeys) and writes no deferral file
// itself.
//
// Owns: turning a finding source into items (key, title, description, location)
// and naming what it deferred. Does not file beads, wire them, route, or decide
// whether a round runs. New finding sources go here as new FixItemSource values
// that the caller passes to FixLoop. Role: closure type (a function value, not
// an interface) the caller supplies to FixLoop; it runs inside PunchItems, so it
// may read whatever PunchItems observes.
type FixItemSource func(c wf.Ctx) (items []topPunchItem, deferred []string, err error)

// Marker types of the states FixLoop declares; the state names are the type
// names, and they stay what superauto declared before the extraction.
type (
	PunchItems   struct{}
	FileFixBeads struct{}
	FixWire      struct{}
	ReenterCode  struct{}
)

// FixLoopInputs is what the caller supplies to FixLoop.
type FixLoopInputs struct {
	// Round is the caller's round counter; FixLoop reads it and never raises it.
	Round wf.Counter
	// Epic returns the epic bead id.
	Epic func(c wf.Ctx) string
	// Code is the code child ReenterCode runs, and CodeInput builds its input
	// from the invocation id FixLoop derives from the round.
	Code      wf.Child[CodeInput, CodeResult]
	CodeInput func(invocation func(c wf.Ctx) string) func(c wf.Ctx) CodeInput
	// Restart is the stop every filing, wiring and reading failure routes to.
	Restart wf.State
	// NoWork is where a round with no items goes, with the effects on that edge.
	NoWork        wf.State
	NoWorkEffects []wf.Effect
	// Items yields the round's items; Observes are the observations PunchItems
	// declares for it; EpicBeads lists the epic's beads (the sweep bead and the
	// filed fix beads are found there).
	Items     FixItemSource
	Observes  []wf.Reader
	EpicBeads wf.Observation[[]bd.Issue]
	// TitleFormat renders a fix bead title from the round and the item title
	// (superauto: "fix-code-%d: %s"). A "{runTag}" in it is replaced by
	// TitleTag's value when the title is rendered (supercode:
	// "fix-final-{runTag}-%d: %s"); the declared template keeps the placeholder.
	TitleFormat string
	TitleTag    func(c wf.Ctx) string
}

// FixLoopStates are the handles FixLoop returns. ReenterCode's exits are left
// for the caller to route.
type FixLoopStates struct {
	PunchItems   *wf.Compute[PunchItems, topFixBeads]
	FileFixBeads *wf.Compute[FileFixBeads, bool]
	FixFiled     *wf.Compute[FixFiled, edgeChecked]
	FixWire      *wf.Compute[FixWire, topFixBeads]
	FixWired     *wf.Compute[FixWired, edgeChecked]
	ReenterCode  *wf.Sub[ReenterCode, CodeInput, CodeResult]
}

// FixLoop declares one fix round's trigger-independent core into the caller's
// definition: PunchItems -> FileFixBeads (the I3 triple, caller-supplied title
// format, epic reopen) -> FixFiled check -> FixWire (the sweep's DepAdd edges) ->
// FixWired check -> ReenterCode (Code Sub, fresh InvocationID keyed on the
// round), with the bounded retries to the caller's restart stop.
//
// Owns: how fix beads are titled, filed, found again by exact title and wired to
// the sweep, including the declared-template-plus-concrete-route edge pairs the
// effect hash and invariants read. Does not decide where findings come from or
// whether a round runs, own the round counter or the cap, or route ReenterCode's
// exits; it moves no state other than the six above. New behavior of the shared
// round goes here; new triggers, sources and exit routing go in the caller.
// Role: builder declaring shared states into the caller's definition, called by
// both buildSuperAuto and buildSuperCode, at definition-build time.
func FixLoop(d *wf.Def, in FixLoopInputs) FixLoopStates {
	title := func(c wf.Ctx, round int, it topPunchItem) string {
		format := in.TitleFormat
		if in.TitleTag != nil {
			format = strings.ReplaceAll(format, "{runTag}", strings.ReplaceAll(in.TitleTag(c), "%", "%%"))
		}
		return fmt.Sprintf(format, round, it.Title)
	}
	// A route closure sees earlier states' outputs, not its own, so PunchItems
	// reads the items and FileFixBeads routes on them.
	punchRead := wf.NewCompute[PunchItems, topFixBeads](d, func(c wf.Ctx) (topFixBeads, error) {
		items, deferred, err := in.Items(c)
		if err != nil {
			return topFixBeads{}, err
		}
		beads, err := wf.Observed(c, in.EpicBeads)
		if err != nil {
			return topFixBeads{}, err
		}
		return topFixBeads{Items: items, SweepID: beadIDByTitle(beads, topSweepPrefix), Deferred: len(deferred), DeferredKeys: deferred}, nil
	})
	// FixWire adds the dependency edges once the fix beads exist: bd.DepAdd takes
	// bead ids, and a bead has its id only after bd.Create.
	fixWire := wf.NewCompute[FixWire, topFixBeads](d, func(c wf.Ctx) (topFixBeads, error) {
		beads, err := wf.Observed(c, in.EpicBeads)
		if err != nil {
			return topFixBeads{}, err
		}
		return topFixBeads{SweepID: beadIDByTitle(beads, topSweepPrefix)}, nil
	})
	fixBeads := wf.NewCompute[FileFixBeads, bool](d, func(c wf.Ctx) (bool, error) {
		return len(wf.ComputedOf(c, punchRead).Items) > 0, nil
	})
	reenter := wf.NewSub[ReenterCode](d, in.Code, in.CodeInput(func(c wf.Ctx) string {
		return fmt.Sprintf("reenter-%d", c.Count(in.Round))
	}))

	punchRead.Observes(in.Observes...)
	punchRead.Retry(wf.Retry[PunchItems](wf.Const(1), punchRead.To(in.Restart, "PunchItems failed x1")).
		OnClass(wf.Unavailable, punchRead.To(in.Restart, "punch list unreadable: restart")))
	fixWire.Observes(in.EpicBeads)
	fixWire.Retry(wf.Retry[FixWire](wf.Const(1), fixWire.To(in.Restart, "FixWire failed x1")).
		OnClass(wf.Unavailable, fixWire.To(in.Restart, "fix beads unreadable: restart")))

	// Fix beads: reopen the epic, file each in-scope finding with the I3 triple
	// and a Covers: line, and block the sweep on it with a `blocked-by <id>:
	// consumes ...` reason. The declared candidate carries the template effects
	// (render, hash and invariant 5 read them); the route closure returns the same
	// edge with one concrete effect set per finding, which is what runs.
	// A failed filing means the fix loop re-enters over beads that do not exist:
	// the run stops for a restart.
	tmplTitle := fixTitleTemplate(in.TitleFormat)
	fixFiledChk := edgeCheck[FixFiled](d, fixWire, in.Restart)
	fixBase := fixBeads.To(fixFiledChk, "fix beads filed")
	fixDeclared := fixBase.With(
		bd.UpdateStatus(wf.KeyOf("fix", "reopen", "{epicId}", "{round}"), "{epicId}", bd.Open),
		bd.Create(bd.IssueKey("sp:{epicId}", tmplTitle),
			designIssueIn("{epicId}", tmplTitle, "{finding.description}\nCovers: {finding.key}", "sp:{epicId}")))
	fixWiredChk := edgeCheck[FixWired](d, reenter, in.Restart)
	wireBase := fixWire.To(fixWiredChk, "fix beads wired to the sweep")
	wireDeclared := wireBase.With(
		bd.DepAdd(wf.KeyOf("fix", "dep", "{round}", "{finding.key}"),
			"{sweep.id}", "{fix.id}", fmt.Sprintf(topFixDepReason, "{fix.id}", "{finding.location}")))
	noWork := fixBeads.To(in.NoWork, "no in-scope work: the loop exits").With(in.NoWorkEffects...)
	haveWork := wf.NewEnum(d, "in-scope-work", true, false)
	punchRead.RouteCases(topNext[PunchItems, topFixBeads](punchRead.To(fixBeads, "punch list and beads read")))
	fixBeads.RouteCases(wf.Cases[FileFixBeads, bool](func(b bool) bool { return b }, haveWork,
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FileFixBeads] {
			out := wf.ComputedOf(c, punchRead)
			round, epic := c.Count(in.Round), in.Epic(c)
			effs := []wf.Effect{bd.UpdateStatus(wf.KeyOf("fix", "reopen", epic, fmt.Sprint(round)), epic, bd.Open)}
			for _, it := range out.Items {
				t := title(c, round, it)
				effs = append(effs, bd.Create(bd.IssueKey("sp:"+epic, t),
					designIssueIn(epic, t, it.Description+"\nCovers: "+it.Key, "sp:"+epic)))
			}
			return fixBase.With(effs...)
		}, fixDeclared),
		wf.On(false, noWork),
	))
	// Each fix bead blocks the sweep: dependent the sweep, blocker the fix, both
	// ids read from the epic's beads now that the fixes exist. No sweep bead, or
	// a fix not found: no edge for it.
	fixWire.RouteCases(wf.CasesOpen[FixWire, topFixBeads](func(topFixBeads) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FixWire] {
			beads, err := wf.Observed(c, in.EpicBeads)
			if err != nil {
				return wireBase
			}
			round, sweepID := c.Count(in.Round), beadIDByTitle(beads, topSweepPrefix)
			var effs []wf.Effect
			for _, it := range wf.ComputedOf(c, punchRead).Items {
				fixID := beadIDByExactTitle(beads, title(c, round, it))
				if sweepID == "" || fixID == "" {
					continue
				}
				effs = append(effs, bd.DepAdd(wf.KeyOf("fix", "dep", fmt.Sprint(round), it.Key), sweepID, fixID,
					fmt.Sprintf(topFixDepReason, fixID, it.Location)))
			}
			return wireBase.With(effs...)
		}, wireDeclared)).Otherwise(wireBase))

	return FixLoopStates{PunchItems: punchRead, FileFixBeads: fixBeads, FixFiled: fixFiledChk,
		FixWire: fixWire, FixWired: fixWiredChk, ReenterCode: reenter}
}

// fixTitleTemplate renders the declared template title: the format's %d and %s
// verbs become the {round} and {finding.title} placeholders.
func fixTitleTemplate(format string) string {
	return strings.NewReplacer("%d", "{round}", "%s", "{finding.title}").Replace(format)
}
