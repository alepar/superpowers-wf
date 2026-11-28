package superauto

import (
	"fmt"
	"reflect"
	"slices"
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
	LedgerItems  struct{}
	FileFixBeads struct{}
	FixWire      struct{}
	ReenterCode  struct{}
)

// FixLoopInputs is what the caller supplies to FixLoop.
type FixLoopInputs struct {
	Scope             *fixScopeGate
	RequireObligation func(wf.Ctx) bool
	// Round is the caller's round counter; FixLoop reads it and never raises it.
	// RoundBase, when set, is added to it wherever the round names something
	// that outlives the run (bead titles, the re-entry's invocation id): a
	// successor numbers its rounds after its predecessor's.
	Round     wf.Counter
	RoundBase func(c wf.Ctx) int
	// Epic returns the epic bead id; EpicTemplate is the same id as the
	// template the caller's def binds ("{epicId}", "{epic}"), for the graph
	// gate's tree read.
	Epic         func(c wf.Ctx) string
	EpicTemplate string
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
	// LedgerSite turns on the ledger hooks (spec I3, sites 3 and 4): the site key
	// ("code-roast", "final-review"). Each own-round item with an Entry gets one
	// attempt event at the site on the filing edge, and its bead carries
	// `entry: <id> seq: <seq>`. LedgerItems is then the route-back target of the
	// site's ledgerExit: RouteBack names the entries of its latest route-back.
	LedgerSite string
	RouteBack  func(c wf.Ctx) []string
	// Plan, when set, is where a round whose items name ledger entries goes
	// before its beads are filed (fix-loop-depth §2: propose, cross-check,
	// then apply); the caller routes it on to FileFixBeads. A round with no
	// such item files directly.
	Plan wf.State
	// Preplanned bypasses planning for a route-back already cross-checked.
	Preplanned func(wf.Ctx) bool
	// Planned is the round's effective plan, when one was made this round:
	// FileFixBeads then files only the entry items the plan holds (an impasse
	// dropped the others) and writes each one's planned change into its bead.
	// A non-nil ledger replaces the round's ledger write (it carries the
	// round's attempts and the impasse's escalations). Items with no entry
	// are filed as always.
	// checked says whether a fresh reviewer cross-checked the plan; the bead
	// says which.
	Planned func(c wf.Ctx) (plan fixPlan, ledger *Ledger, checked, ok bool)
}

// FixLoopStates are the handles FixLoop returns. ReenterCode's exits are left
// for the caller to route.
type FixLoopStates struct {
	PunchItems   *wf.Compute[PunchItems, topFixBeads]
	LedgerItems  *wf.Compute[LedgerItems, topFixBeads] // nil without LedgerSite
	FileFixBeads *wf.Compute[FileFixBeads, bool]
	FixWire      *wf.Compute[FixWire, topFixBeads]
	ReenterCode  *wf.Sub[ReenterCode, CodeInput, CodeResult]
	// Latest is the round's items: the later of PunchItems and LedgerItems.
	Latest func(wf.Ctx) topFixBeads
}

// FixLoop declares one fix round's trigger-independent core into the caller's
// definition: PunchItems -> FileFixBeads (the I3 triple, caller-supplied title
// format, epic reopen) -> FixWire (the sweep's DepAdd edges) -> the graph gate
// -> ReenterCode (Code Sub, fresh InvocationID keyed on the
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
	roundOf := func(c wf.Ctx) int {
		if in.RoundBase != nil {
			return in.RoundBase(c) + c.Count(in.Round)
		}
		return c.Count(in.Round)
	}
	ledgerOn := in.LedgerSite != ""
	var haveEntries wf.Enum[bool]
	if in.Plan != nil {
		haveEntries = wf.NewEnum(d, "fix-items-planned", true, false)
	}
	ledgerRead := ledgerObservation()
	readLedger := func(c wf.Ctx) (Ledger, error) {
		lr, err := wf.Observed(c, ledgerRead)
		if err != nil {
			return Ledger{}, err
		}
		return Parse(lr.Stdout)
	}
	// A route closure sees earlier states' outputs, not its own, so PunchItems
	// reads the items and FileFixBeads routes on them.
	punchRead := wf.NewCompute[PunchItems](d, func(c wf.Ctx) (topFixBeads, error) {
		items, deferred, err := in.Items(c)
		if err != nil {
			return topFixBeads{}, err
		}
		beads, err := wf.Observed(c, in.EpicBeads)
		if err != nil {
			return topFixBeads{}, err
		}
		out := topFixBeads{Items: items, SweepID: beadIDByTitle(beads, topSweepPrefix), Deferred: len(deferred), DeferredKeys: deferred}
		if !ledgerOn {
			return out, nil
		}
		l, err := readLedger(c)
		if err != nil {
			return topFixBeads{}, err
		}
		out.At = l.Seq
		var entries []string
		for _, it := range items {
			if it.Entry != "" {
				entries = append(entries, it.Entry)
			}
		}
		if len(entries) > 0 {
			before := l.Seq
			l = l.Attempt(in.LedgerSite, entries)
			for i := range out.Items {
				out.Items[i].Seq = 0
				if e, ok := l.Entry(out.Items[i].Entry); ok {
					// Every item names its entry by both names: its ID for the
					// agents, its Ref for the bead.
					out.Items[i].Entry, out.Items[i].Ref = e.ID, e.Ref()
					if s := lastAttemptSeq(e, in.LedgerSite); s > before {
						out.Items[i].Seq = s
					}
				}
				if out.Items[i].Seq == 0 {
					out.Items[i].Entry = "" // no attempt this round (the entry is not open): no entry line
				}
			}
			out.Ledger = &l
		}
		return out, nil
	})
	// LedgerItems is the ledger item source: the entries of the site's latest
	// route-back (their attempts already recorded by ledgerExit), one bead each.
	// An entry whose bead is still open is not filed again but is work; one whose
	// beads all closed gets a new bead, its title carrying the attempt Seq so it
	// differs from every earlier filing.
	var ledgerItems *wf.Compute[LedgerItems, topFixBeads]
	if ledgerOn && in.RouteBack != nil {
		ledgerItems = wf.NewCompute[LedgerItems](d, func(c wf.Ctx) (topFixBeads, error) {
			l, err := readLedger(c)
			if err != nil {
				return topFixBeads{}, err
			}
			beads, err := wf.Observed(c, in.EpicBeads)
			if err != nil {
				return topFixBeads{}, err
			}
			out := topFixBeads{SweepID: beadIDByTitle(beads, topSweepPrefix), At: l.Seq}
			byID := entryBeads(beads)
			for _, id := range in.RouteBack(c) {
				e, ok := l.Entry(id)
				if !ok {
					continue
				}
				seq := lastAttemptSeq(e, in.LedgerSite)
				out.RouteSeq = max(out.RouteSeq, seq)
				if _, open := adoptedBead(e, byID[e.Ref()]); open {
					out.OpenWork++
					continue
				}
				out.Items = append(out.Items, topPunchItem{Key: e.Ref(), Title: fmt.Sprintf("[a%d] %s [%s] %s", seq, e.Ref(), e.Severity, e.Anchor),
					Description: WorkItems([]LedgerEntry{e}), Location: e.Anchor, Paths: e.Paths, Entry: e.ID, Ref: e.Ref(), Seq: seq,
					ScopeWork: topScopeObservedFix(e.Obligation, e.Paths)})
			}
			return out, nil
		})
	}
	// latest is the round's punch list: the later of the two item sources (the
	// ledger Seq each observed only grows between them).
	latest := func(c wf.Ctx) topFixBeads {
		p := wf.ComputedOf(c, punchRead)
		if ledgerItems != nil {
			if l := wf.ComputedOf(c, ledgerItems); l.At > p.At {
				return l
			}
		}
		return p
	}
	// FixWire adds the dependency edges once the fix beads exist: bd.DepAdd takes
	// bead ids, and a bead has its id only after bd.Create.
	// planned is the round's items as FileFixBeads files them: with a plan,
	// only the entry items it holds, each carrying its planned change, and
	// the ledger the plan's impasse wrote, if any.
	planned := func(c wf.Ctx) topFixBeads {
		out := latest(c)
		if in.Planned == nil {
			return out
		}
		p, l, checked, ok := in.Planned(c)
		if !ok {
			return out
		}
		change := map[string]plannedFix{}
		for _, f := range p.Fixes {
			id := f.Entry
			if l != nil {
				id = l.canon(id)
			}
			change[id] = f
		}
		items := []topPunchItem{}
		for _, it := range out.Items {
			if it.Entry == "" {
				items = append(items, it)
				continue
			}
			f, ok := change[it.Entry]
			if !ok && it.Ref != "" {
				f, ok = change[it.Ref]
			}
			if !ok {
				continue
			}
			label := "Planned fix (cross-checked against the findings already fixed): "
			if !checked {
				label = "Planned fix (not cross-checked: the cross-check was unavailable): "
			}
			it.Description += "\n" + label + strings.Join(strings.Fields(f.Change), " ")
			if len(f.Files) > 0 {
				it.Description += "\nFiles: " + strings.Join(f.Files, ", ")
			}
			if in.Scope != nil {
				if it.ScopeWork != nil {
					op := *it.ScopeWork
					op.Behavior = f.Change
					op.Paths = f.Files
					it.ScopeWork = &op
				}
			}
			items = append(items, it)
		}
		out.Items = items
		if l != nil {
			out.Ledger = l
		}
		return out
	}
	var revisedFix *wf.Compute[ScopeReviseFix, fixScopeRevision]
	effective := func(c wf.Ctx) topFixBeads {
		initial := planned(c)
		if revisedFix != nil {
			revision := wf.ComputedOf(c, revisedFix)
			if revision.Original == topScopeDigest(initial) {
				return revision.Batch
			}
		}
		return initial
	}
	var approvedFix *wf.Compute[ScopeApplyFix, topScopeDecision]
	// A fix bead's description is the work item's prose; what it covers and
	// the ledger entry it was filed under are its record (fixRecord).
	description := func(it topPunchItem) string { return it.Description }
	fixWire := wf.NewCompute[FixWire](d, func(c wf.Ctx) (topFixBeads, error) {
		beads, err := wf.Observed(c, in.EpicBeads)
		if err != nil {
			return topFixBeads{}, err
		}
		sweep := beadIDByTitle(beads, topSweepPrefix)
		if in.Scope != nil {
			batch := effective(c)
			if len(batch.Items) != 0 {
				decision := wf.ComputedOf(c, approvedFix)
				head, err := wf.Observed(c, in.Scope.Head)
				if err != nil || !decision.Approved || head != decision.Input.Head || batch.SweepID != sweep {
					return topFixBeads{}, fmt.Errorf("scope fix receipt no longer matches head or sweep endpoint")
				}
				for _, item := range batch.Items {
					expected := title(c, roundOf(c), item)
					at := slices.IndexFunc(beads, func(bead bd.Issue) bool { return bead.Title == expected })
					if at < 0 || beads[at].Parent != in.Epic(c) || beads[at].Description != description(item) || !sameFixRecord(beads[at], item) {
						return topFixBeads{}, fmt.Errorf("scope fix read-back does not match filed repair %s", expected)
					}
				}
			}
		}
		return topFixBeads{SweepID: sweep}, nil
	})
	fixBeads := wf.NewCompute[FileFixBeads](d, func(c wf.Ctx) (bool, error) {
		out := planned(c)
		return len(out.Items) > 0 || out.OpenWork > 0, nil
	})
	reenter := wf.NewSub[ReenterCode](d, in.Code, in.CodeInput(func(c wf.Ctx) string {
		// A route-back re-enters under its attempt Seq, so it never reuses the
		// own round's invocation id.
		if ledgerItems != nil {
			if l := wf.ComputedOf(c, ledgerItems); l.At > wf.ComputedOf(c, punchRead).At && l.RouteSeq > 0 {
				return fmt.Sprintf("reenter-%d-a%d", roundOf(c), l.RouteSeq)
			}
		}
		return fmt.Sprintf("reenter-%d", roundOf(c))
	}))

	punchRead.Observes(in.Observes...)
	if ledgerOn {
		punchRead.Observes(ledgerRead)
	}
	if ledgerItems != nil {
		ledgerItems.Observes(ledgerRead, in.EpicBeads)
		ledgerItems.Retry(wf.Attempts(1, ledgerItems.To(in.Restart, "LedgerItems failed x1")).
			OnClass(wf.Unavailable, ledgerItems.To(in.Restart, "ledger or beads unreadable: restart")))
		if in.Plan != nil {
			toPlan := ledgerItems.To(in.Plan, "route-back items read: plan their fixes")
			toFile := ledgerItems.To(fixBeads, "route-back items read")
			ledgerItems.RouteCases(wf.Cases(func(o topFixBeads) bool { return hasEntryItems(o.Items) }, haveEntries,
				wf.OnRoute(true, func(c wf.Ctx) wf.Edge[LedgerItems] {
					if in.Preplanned != nil && in.Preplanned(c) {
						return toFile
					}
					return toPlan
				}, toPlan, toFile),
				wf.On(false, toFile)))
		} else {
			ledgerItems.RouteCases(topNext[LedgerItems, topFixBeads](ledgerItems.To(fixBeads, "route-back items read")))
		}
	}
	punchRead.Retry(wf.Attempts(1, punchRead.To(in.Restart, "PunchItems failed x1")).
		OnClass(wf.Unavailable, punchRead.To(in.Restart, "punch list unreadable: restart")))
	fixWire.Observes(in.EpicBeads)
	if in.Scope == nil {
		fixWire.Retry(wf.Attempts(1, fixWire.To(in.Restart, "FixWire failed x1")).
			OnClass(wf.Unavailable, fixWire.To(in.Restart, "fix beads unreadable: restart")).
			OnClass(wf.Blocked, fixWire.To(in.Restart, "fix bead wiring failed: restart").Ends(endsTrackerUnrepaired)))
	} else {
		fixWire.Observes(in.Scope.Head)
		// The hold names what the approved filing already wrote: the fix
		// beads this round filed and the reopened epic (sw-cl86).
		type ScopeFixHold struct{}
		holdNote := wf.NewCompute[ScopeFixHold](d, func(c wf.Ctx) (scopeHeldNote, error) {
			note := "Scope-approved fix filing could not be verified against its current head and tracker endpoints."
			beads, err := wf.Observed(c, in.EpicBeads)
			if err != nil {
				return scopeHeldNote{Note: note + " Filed fix beads could not be read; the epic " + in.Epic(c) + " was reopened for them."}, nil
			}
			var filed []string
			for _, it := range effective(c).Items {
				if id := beadIDByExactTitle(beads, title(c, roundOf(c), it)); id != "" {
					filed = append(filed, id)
				}
			}
			if len(filed) == 0 {
				return scopeHeldNote{Note: note + " No fix bead of this round was filed."}, nil
			}
			return scopeHeldNote{Note: note + " Filed and left unwired: " + strings.Join(filed, ", ") + "; epic " + in.Epic(c) + " reopened."}, nil
		}).Observes(in.EpicBeads)
		held := holdNote.To(in.Scope.Stop, "scope fix filing held: name what was filed")
		holdNote.Route(func(o scopeHeldNote, _ wf.Ctx) wf.Edge[ScopeFixHold] {
			return held.With(in.Scope.Stopped.Inc(), setPhase(string(PhaseReport)), topSetField("scopeGrade", o.Note))
		}, held.With(in.Scope.Stopped.Inc(), setPhase(string(PhaseReport)), topSetField("scopeGrade", "{scopeGrade}")))
		unnoted := holdNote.To(in.Scope.Stop, "scope fix filing held: the note could not be written").With(in.Scope.Stopped.Inc())
		holdNote.Retry(wf.Attempts(1, unnoted).OnClass(wf.Unavailable, unnoted).
			OnClass(wf.Blocked, holdNote.To(in.Scope.Stop, "scope fix filing held: the note write was blocked").With(in.Scope.Stopped.Inc())))
		hold := fixWire.To(holdNote, "scope fix read-back rejected release")
		fixWire.Retry(wf.Attempts(1, hold).OnClass(wf.Unavailable, hold).OnClass(wf.Blocked, hold))
	}

	// Fix beads: reopen the epic, file each in-scope finding with the I3 triple
	// and its record (what it covers), and block the sweep on it with a `blocked-by <id>:
	// consumes ...` reason. The declared candidate carries the template effects
	// (render, hash and invariant 5 read them); the route closure returns the same
	// edge with one concrete effect set per finding, which is what runs.
	// A failed filing means the fix loop re-enters over beads that do not exist:
	// the run stops for a restart.
	tmplTitle := fixTitleTemplate(in.TitleFormat)
	var fixWiredChk *wf.Compute[FixGated, gateOut]
	if in.Scope != nil {
		fixWiredChk = scopeGraphGateState[FixGated, FixGateRepair](d, in.EpicTemplate, reenter, in.Restart, in.Scope.Graph, in.RequireObligation)
	} else {
		fixWiredChk = graphGateState[FixGated, FixGateRepair](d, in.EpicTemplate, reenter, in.Restart, in.RequireObligation)
	}
	wireBase := fixWire.To(fixWiredChk, "fix beads wired to the sweep")
	wireDeclared := wireBase.With(
		bd.DepAdd(wf.KeyOf("fix", "dep", "{round}", "{finding.key}"),
			"{sweep.id}", "{fix.id}", fmt.Sprintf(topFixDepReason, "{fix.id}", "{finding.location}")))
	noWork := fixBeads.To(in.NoWork, "no in-scope work: the loop exits").Optional().With(in.NoWorkEffects...)
	haveWork := wf.NewEnum(d, "in-scope-work", true, false)
	if in.Plan != nil {
		punchRead.RouteCases(wf.Cases(func(o topFixBeads) bool { return hasEntryItems(o.Items) }, haveEntries,
			wf.On(true, punchRead.To(in.Plan, "punch list and beads read: plan the fixes")),
			wf.On(false, punchRead.To(fixBeads, "punch list and beads read"))))
	} else {
		punchRead.RouteCases(topNext[PunchItems, topFixBeads](punchRead.To(fixBeads, "punch list and beads read")))
	}
	fixEffects := func(c wf.Ctx, out topFixBeads) []wf.Effect {
		round, epic := roundOf(c), in.Epic(c)
		effs := []wf.Effect{bd.UpdateStatus(wf.KeyOf("fix", "reopen", epic, fmt.Sprint(round)), epic, bd.Open)}
		for _, it := range out.Items {
			t := title(c, round, it)
			effs = append(effs, bd.Create(bd.IssueKey("sp:"+epic, t), withRecord(designIssueIn(epic, t, description(it), "sp:"+epic), fixRecord(it))))
		}
		if out.Ledger != nil {
			effs = append(effs, ledgerWriteEffect(ledgerWriteKey("fixloop-"+in.LedgerSite, fmt.Sprint(round), fmt.Sprint(out.Ledger.Seq)), *out.Ledger))
		}
		return effs
	}
	noWorkResult := func(c wf.Ctx) wf.Edge[FileFixBeads] {
		if out := planned(c); out.Ledger != nil && in.Plan != nil {
			return noWork.With(ledgerWriteEffect(ledgerWriteKey("fixloop-"+in.LedgerSite, fmt.Sprint(roundOf(c)), fmt.Sprint(out.Ledger.Seq)), *out.Ledger))
		}
		return noWork
	}
	noWorkRoute := wf.OnRoute(false, noWorkResult, noWork)
	if in.Scope == nil {
		fixBase := fixBeads.To(fixWire, "fix beads filed")
		fixDeclared := fixBase.With(
			bd.UpdateStatus(wf.KeyOf("fix", "reopen", "{epicId}", "{round}"), "{epicId}", bd.Open),
			bd.Create(bd.IssueKey("sp:{epicId}", tmplTitle),
				withRecord(designIssueIn("{epicId}", tmplTitle, "{finding.description}", "sp:{epicId}"), spData{Kind: spKindFix, Covers: []string{"{finding.key}"}})))
		wf.RouteValue(fixBeads, haveWork,
			wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FileFixBeads] {
				return fixBase.With(fixEffects(c, planned(c))...)
			}, fixDeclared),
			noWorkRoute,
		)
	} else {
		scope := in.Scope
		gate, apply := topScopeGate[ScopeGradeFix, ScopeApplyFix](d, scope.Child, func(c wf.Ctx) ScopeGradeInput {
			out := topScopeSpecIndex(c, scope.Spec, topScopeRequest(c, scope.Head, scope.Graph.PersonRequest(c), "before-code-fix-filing"))
			out = topScopeFixWork(out, in.Epic(c), roundOf(c), effective(c))
			return topScopeRepairDiff(c, scope.Patch, out)
		}, scope.Head, scope.Spec, scope.Patch, scope.Record)
		approvedFix = apply
		toGrade := fixBeads.To(gate, "grade exact effective fix batch")
		alreadyFiled := fixBeads.To(fixWire, "verify already filed repairs")
		wf.RouteValue(fixBeads, haveWork,
			wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FileFixBeads] {
				if out := planned(c); len(out.Items) == 0 && out.OpenWork > 0 && out.Ledger == nil {
					return alreadyFiled
				}
				return toGrade
			}, toGrade, alreadyFiled),
			noWorkRoute,
		)
		stop := apply.To(scope.Stop, "scope decision holds the fix batch for hand-back").
			With(scope.Stopped.Inc(), setPhase(string(PhaseReport)))
		revisedFix = wf.NewCompute[ScopeReviseFix](d, func(c wf.Ctx) (fixScopeRevision, error) {
			original := topScopeDigest(planned(c))
			current := effective(c)
			revised, err := reviseTopScopeFix(wf.ComputedOf(c, apply), current)
			if err == nil && topScopeDigest(current) == topScopeDigest(revised) {
				err = fmt.Errorf("scope correction did not change the proposed work")
			}
			return fixScopeRevision{Original: original, Batch: revised}, err
		})
		revisedFix.ThenTo(gate, "grade the bounded replacement and retained product fixes")
		wf.Measure(revisedFix, "Each scope correction consumes a distinct committed receipt under the shared redirect budget.")
		badCorrection := revisedFix.To(scope.Stop, "no safe scope partition for the fix batch").
			With(scope.Stopped.Inc(), setPhase(string(PhaseReport)))
		revisedFix.Retry(wf.Attempts(1, badCorrection).OnClass(wf.Unavailable, badCorrection).
			OnClass(wf.Blocked, revisedFix.To(in.Restart, "scope fix hold could not be recorded")))
		correct := apply.To(revisedFix, "replace only the scope-disapproved proposed fixes")
		// An out-of-scope verdict returns the batch to its planner once with
		// the grader's gaps, then hands back (sw-65vl).
		var verdict wf.Edge[ScopeApplyFix]
		var verdicts []wf.Edge[ScopeApplyFix]
		if scope.Producer != nil {
			verdict = apply.SendBack(scope.Producer, "nothing in the fix batch is in scope: revise the plan",
				func(o topScopeDecision) []string { return scopeVerdictReasons(o.Output) }, wf.Const(1),
				stop.With(topSetField("scopeGrade", "Scope grading found nothing in the fix batch within the request, after the batch was revised once. See the scope receipts.")))
			verdicts = append(verdicts, verdict.With(topSetField("scopeGrade", "{scopeGrade}")))
		}
		file := apply.To(fixWire, "scope-approved fix beads filed")
		apply.Route(func(o topScopeDecision, c wf.Ctx) wf.Edge[ScopeApplyFix] {
			batch := effective(c)
			var filed []scopeFiledReplacement
			for _, item := range batch.Items {
				filed = append(filed, scopeFiledRepair(title(c, roundOf(c), item), description(item), item.ScopeRepair)...)
			}
			if o.Redirect {
				return correct.With(scopeRepairHold(o, filed))
			}
			if !o.Approved {
				if scope.Producer != nil && scopeVerdictStop(o.Output) {
					return verdict.With(scopeRepairHold(o, filed))
				}
				return stop.With(scopeRepairHold(o, filed))
			}
			effects := scopeRepairFiling(o, filed, scope.Pending, scopeRepairRecorded(c, scope.Record))
			return file.With(append(effects, fixEffects(c, batch)...)...)
		}, append([]wf.Edge[ScopeApplyFix]{file.With(
			bd.UpdateStatus(wf.KeyOf("fix", "reopen", "{epicId}", "{round}"), "{epicId}", bd.Open),
			bd.Create(bd.IssueKey("sp:{epicId}", tmplTitle),
				withRecord(designIssueIn("{epicId}", tmplTitle, "{finding.description}", "sp:{epicId}"), spData{Kind: spKindFix, Covers: []string{"{finding.key}"}}))),
			correct.With(topSetField("scopeGrade", "{scopeGrade}")), stop.With(topSetField("scopeGrade", "{scopeGrade}"))}, verdicts...)...)
		apply.Retry(wf.Attempts(1, stop).OnClass(wf.Unavailable, stop).OnClass(wf.Blocked, stop))
	}
	fixBeads.Retry(wf.Attempts(1, fixBeads.To(in.Restart, "FileFixBeads failed x1")).
		OnClass(wf.Blocked, fixBeads.To(in.Restart, "fix bead filing failed: restart").Ends(endsTrackerUnrepaired)))
	// Each fix bead blocks the sweep: dependent the sweep, blocker the fix, both
	// ids read from the epic's beads now that the fixes exist. No sweep bead, or
	// a fix not found: no edge for it.
	fixWire.RouteCases(wf.CasesOpen(func(topFixBeads) bool { return true },
		wf.OnRoute(true, func(c wf.Ctx) wf.Edge[FixWire] {
			beads, err := wf.Observed(c, in.EpicBeads)
			if err != nil {
				return wireBase
			}
			round, sweepID := roundOf(c), beadIDByTitle(beads, topSweepPrefix)
			var effs []wf.Effect
			for _, it := range effective(c).Items {
				fixID := beadIDByExactTitle(beads, title(c, round, it))
				if sweepID == "" || fixID == "" {
					continue
				}
				effs = append(effs, bd.DepAdd(wf.KeyOf("fix", "dep", fmt.Sprint(round), it.Key, fmt.Sprint(it.Seq)), sweepID, fixID,
					fmt.Sprintf(topFixDepReason, fixID, it.Location)))
			}
			return wireBase.With(effs...)
		}, wireDeclared)).Otherwise(wireBase))

	return FixLoopStates{PunchItems: punchRead, LedgerItems: ledgerItems, FileFixBeads: fixBeads,
		FixWire: fixWire, ReenterCode: reenter, Latest: latest}
}

// hasEntryItems reports whether any of a round's items names a ledger entry:
// only such a round is planned and cross-checked.
func hasEntryItems(items []topPunchItem) bool {
	for _, it := range items {
		if it.Entry != "" {
			return true
		}
	}
	return false
}

// fixTitleTemplate renders the declared template title: the format's %d and %s
// verbs become the {round} and {finding.title} placeholders.
func fixTitleTemplate(format string) string {
	return strings.NewReplacer("%d", "{round}", "%s", "{finding.title}").Replace(format)
}

// fixRecord is the record of the fix bead filed for it: the key it covers
// and, for an item of a ledger entry, that entry and the Seq of the event it
// was filed under.
func fixRecord(it topPunchItem) spData {
	d := spData{Kind: spKindFix, Covers: []string{it.Key}}
	if it.Entry != "" {
		d.Entry = &spEntry{Ref: it.entryRef(), Seq: it.Seq}
	}
	return d
}

// sameFixRecord reports whether bead b carries the record fixRecord(it)
// files it with.
func sameFixRecord(b bd.Issue, it topPunchItem) bool {
	d, ok, err := beadSPData(b)
	want := fixRecord(it)
	want.V = spDataVersion
	return err == nil && ok && reflect.DeepEqual(d, want)
}

// withRecord is is with d as its record.
func withRecord(is bd.Issue, d spData) bd.Issue {
	is.Metadata = spMetadata(d)
	return is
}
