package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Marker types of the states ledgerExit declares. Each definition holds at most
// one ledger exit, so the names are fixed.
type (
	LedgerCheck     struct{}
	FindingDecision struct{}
	LedgerKeep      struct{}
	LedgerDecide    struct{}
	// The graph gate states every way out passes (graphgate_wire.go).
	LedgerFixerGated    struct{}
	LedgerOnwardGated   struct{}
	LedgerDecisionGated struct{}
)

// FindingDecision answers (spec I4).
type findingAnswer string

const (
	findingKeepAndFile findingAnswer = "keep-and-file"
	findingDecide      findingAnswer = "decide"
)

// The records files of an exit visit.
const (
	FindingDecisionPath  = "finding-decision.json" // the entries that need a decision, presented by the gate
	FindingDecisionsPath = "finding-decisions.txt" // the human's per-entry lines (answer decide)
	LedgerWorkItemsPath  = "ledger-work-items.md"  // the route-back items, bound into the fixer's input
)

// LedgerLanding reports whether an entry's change landed (spec I2 condition
// 1), given the epic's beads and HEAD; see defaultLanding.
type LedgerLanding func(c wf.Ctx, e LedgerEntry, beads []bd.Issue, head string) (bead, fixSHA string, ok bool)

// LedgerExitInputs is what a site passes to ledgerExit (spec I3).
// ledgerDecisionRounds is how many times FindingDecision is asked at one exit
// before the entries still undecided are kept and filed.
const ledgerDecisionRounds = 3

type LedgerExitInputs struct {
	Owner Owner
	// Site is the site key the attempts are tagged with ("design",
	// "amend-<cycle>", "code-roast", "final-review", "finish").
	Site func(c wf.Ctx) string
	// Budget is the site's existing budget; 0 is escalate-only (Finish).
	Budget func(c wf.Ctx) int
	// Fixer is the site's fixer, handed the work items at LedgerWorkItemsPath;
	// nil for escalate-only.
	Fixer wf.State
	// FixerVisits is the ceiling Budget enforces on route-backs, declared so
	// the engine holds it too (converge A3): the fixer gate is entered at most
	// that many times per instance, and an arrival over it goes onward. Nil
	// declares none.
	FixerVisits *wf.Budget
	// Onward is where an empty work set goes; Restart is the stop every read or
	// write failure goes to.
	Onward, Restart wf.State
	// EpicBeads lists the epic's beads (their `entry: <id>` lines); Head reads
	// HEAD of the worktree the site's work lands in.
	EpicBeads wf.Observation[[]bd.Issue]
	Head      wf.Observation[string]
	// Epic is the epic id the keep-and-file beads are filed under.
	Epic func(c wf.Ctx) string
	// Autonomous is the run-options predicate under which the delegation policy
	// answers FindingDecision keep-and-file; Parked reads the same option at run
	// time, so a policy-kept escalation stays in Needs your decision.
	Autonomous wf.Pred
	Parked     func(c wf.Ctx) bool
	// Landed overrides defaultLanding (site 2's changed-set rule).
	Landed LedgerLanding
}

// LedgerExitStates are the handles ledgerExit returns. The caller routes into
// Check and adds Policy to its definition's AutonomyPolicy.
type LedgerExitStates struct {
	Check    *wf.Compute[LedgerCheck, ledgerCheckOut]
	Decision *wf.Gate[FindingDecision, findingAnswer]
	Policy   wf.PolicyRule
}

type ledgerRoute string

const (
	ledgerRouteDecide ledgerRoute = "decide"
	ledgerRouteFix    ledgerRoute = "fix"
	ledgerRouteOnward ledgerRoute = "onward"
)

// ledgerCheckOut is one exit visit: the ledger to write (claims settled, the
// budget applied, the route-back attempts recorded), the route and the ids.
type ledgerCheckOut struct {
	Route     ledgerRoute `json:"route"`
	Site      string      `json:"site"`
	Decide    []string    `json:"decide"`
	RouteBack []string    `json:"routeBack"`
	Ledger    Ledger      `json:"ledger"`
}

// ledgerDecidedOut is a decision's ledger and the kept entries that need a
// keep-and-file bead.
//
// A decision routes on itself, never back to LedgerCheck: the check's
// route-back items (still open) go to the fixer with their attempts, else
// onward; under decide, entries still undecided are asked again. So the exit
// adds no cycle through LedgerCheck (the engine's depth walk is exponential
// on cycles).
type ledgerDecidedOut struct {
	Ledger    Ledger        `json:"ledger"`
	File      []LedgerEntry `json:"file"`
	Route     ledgerRoute   `json:"route"`
	Site      string        `json:"site"`
	RouteBack []string      `json:"routeBack,omitempty"`
	Decide    []string      `json:"decide,omitempty"`
}

var reEntryLine = regexp.MustCompile(`(?m)^entry: ([0-9a-f]{12})(?: seq: ([0-9]+))?[ \t]*$`)

// entryLine is the description line every bead filed for a ledger entry
// carries: the entry id and the Seq of the ledger event (an attempt or a kept
// decision) it was filed under.
func entryLine(id string, seq int) string { return fmt.Sprintf("entry: %s seq: %d", id, seq) }

// entryBead is one epic bead filed for an entry, with the Seq its line names
// (0 when the line names none).
type entryBead struct {
	bd.Issue
	Seq int
}

// entryBeads maps each entry id to the epic beads whose description carries its
// entry line, in listing order.
func entryBeads(beads []bd.Issue) map[string][]entryBead {
	out := map[string][]entryBead{}
	for _, b := range beads {
		for _, m := range reEntryLine.FindAllStringSubmatch(b.Description, -1) {
			seq, _ := strconv.Atoi(m[2])
			out[m[1]] = append(out[m[1]], entryBead{b, seq})
		}
	}
	return out
}

// lastAttemptSeq is the Seq of the entry's latest attempt at the site.
func lastAttemptSeq(e LedgerEntry, site string) int {
	for i := len(e.History) - 1; i >= 0; i-- {
		if ev := e.History[i]; ev.Event == EventAttempt && ev.Site == site {
			return ev.Seq
		}
	}
	return 0
}

// qualifies is true when the bead was filed under an attempt or kept event of
// the entry after its latest confirmation: a bead of an earlier run, or one
// filed before the finding was confirmed again, never settles it.
//
// A design entry handed off as code work is filed by the design fixer, whose
// bead line names no Seq: that bead qualifies when it is the one the hand-off
// recorded (Bead) and the hand-off came after the latest confirmation.
func qualifies(e LedgerEntry, b entryBead) bool {
	last := 0
	for _, ev := range e.History {
		if confirmation(ev.Event) {
			last = ev.Seq
		}
	}
	if b.Seq == 0 {
		for _, ev := range e.History {
			if ev.Event == EventHandedOff && ev.Seq > last && b.ID == e.Bead {
				return true
			}
		}
		return false
	}
	if b.Seq <= last {
		return false
	}
	for _, ev := range e.History {
		if ev.Seq == b.Seq && (ev.Event == EventAttempt || ev.Event == EventKept) {
			return true
		}
	}
	return false
}

// adoptedBead is the bead an entry records before settlement: its newest open
// qualifying bead.
func adoptedBead(e LedgerEntry, bs []entryBead) (entryBead, bool) {
	for i := len(bs) - 1; i >= 0; i-- {
		if bs[i].Status != bd.Closed && qualifies(e, bs[i]) {
			return bs[i], true
		}
	}
	return entryBead{}, false
}

// defaultLanding is the I2 condition 1 of sites 1 and 3 to 5. A design entry
// has landed once claimed (site 1: a full-spec design roast round follows every
// claim, so condition 2 is the check), with FixSHA HEAD. A code entry has
// landed when a qualifying bead (filed under one of its attempt or kept events
// after its latest confirmation) is closed, with Bead that bead and FixSHA the
// integration tip. The engine's bd.Issue carries no close reason (bd list
// --json has close_reason; the adapter drops it), so a qualifying bead closed
// outside a merge counts as landed too, and I3's "closed without a merge gets
// a new bead" cannot be told apart from a merge. Condition 2 (a later judging
// round that did not confirm it again) is then the only guard. Tracked as an
// engine follow-up.
func defaultLanding(_ wf.Ctx, e LedgerEntry, beads []bd.Issue, head string) (string, string, bool) {
	if e.Owner == OwnerDesign {
		return e.Bead, head, true
	}
	bs := entryBeads(beads)[e.ID]
	for i := len(bs) - 1; i >= 0; i-- {
		if bs[i].Status == bd.Closed && qualifies(e, bs[i]) {
			return bs[i].ID, head, true
		}
	}
	return "", "", false
}

// keptSeq is the Seq of the entry's latest kept event.
func keptSeq(e LedgerEntry) int {
	seq := 0
	for _, ev := range e.History {
		if ev.Event == EventKept {
			seq = ev.Seq
		}
	}
	return seq
}

// keptBeadTitle is the title of an entry's keep-and-file bead. It carries the
// kept event's Seq: bd.IssueKey dedupes by label and title, so a replay of one
// decision files once, and a later decision (after the first bead closed) files
// a new bead.
func keptBeadTitle(e LedgerEntry) string {
	return fmt.Sprintf("ledger-kept: [k%d] %s [%s] %s", keptSeq(e), e.ID, e.Severity, e.Anchor)
}

// keptBeadEffect files a kept entry's bead under its latest kept event.
func keptBeadEffect(epic string, e LedgerEntry) wf.Effect {
	t := keptBeadTitle(e)
	return bd.Create(bd.IssueKey("sp:"+epic, t), designIssueIn(epic, t, strings.TrimSpace(e.Text)+"\n"+entryLine(e.ID, keptSeq(e)), "sp:"+epic))
}

// ledgerExitWrite writes the visit's ledger, keyed by the site and the
// content, so a replay of the same visit writes once and a later visit writes
// again.
func ledgerExitWrite(site string, l Ledger) wf.Effect {
	sum := sha256.Sum256([]byte(l.Render()))
	return ledgerWriteEffect(ledgerWriteKey("exit-"+site, strconv.Itoa(l.Seq), hex.EncodeToString(sum[:])[:12]), l)
}

// findingDecisionDoc is the gate's presented file: the entries that need a
// decision, with their causes.
func findingDecisionDoc(l Ledger, ids []string) string {
	type row struct {
		ID, Severity, Anchor, Text, Reason string
	}
	rows := []row{}
	for _, id := range ids {
		if e, ok := l.Entry(id); ok {
			rows = append(rows, row{e.ID, e.Severity, e.Anchor, e.Text, e.Reason})
		}
	}
	b, _ := json.MarshalIndent(map[string]any{
		"entries": rows,
		"answers": "keep-and-file keeps every listed entry escalated and files its fix bead; decide (interactive) applies " + FindingDecisionsPath +
			": one line per entry, `<id> keep-and-file`, `<id> defer <out-of-scope|superseded|infeasible>: <text>` or `<id> accept <reason>`",
	}, "", "  ")
	return string(b) + "\n"
}

// applyFindingDecisions applies the human's decision lines to the owner's
// undecided escalations (the entries the gate listed) through the Ledger's
// transitions. A listed entry with no line, or a line the parser refuses,
// stays escalated (it is asked again). It returns the kept entries that need a
// bead.
func applyFindingDecisions(l Ledger, owner Owner, text string) (Ledger, []string) {
	var kept []string
	for _, line := range strings.Split(text, "\n") {
		id, rest, _ := strings.Cut(strings.TrimSpace(line), " ")
		e, ok := l.Entry(id)
		if !ok || !NeedsDecision(e) || (owner != OwnerAll && e.Owner != owner) {
			continue
		}
		verb, arg, _ := strings.Cut(strings.TrimSpace(rest), " ")
		var next LedgerEntry
		var err error
		switch verb {
		case "keep-and-file":
			next, err = KeepEntry(e, false)
			if err == nil {
				kept = append(kept, id)
			}
		case "defer":
			next, err = DeferByHuman(e, arg)
		case "accept":
			next, err = Accept(e, arg)
		default:
			continue
		}
		if err == nil {
			l = l.Update(next)
		}
	}
	return l, kept
}

// needsBead keeps the kept entries that have no open bead carrying their line.
func needsBead(l Ledger, ids []string, beads []bd.Issue) []LedgerEntry {
	byID := entryBeads(beads)
	var out []LedgerEntry
	for _, id := range ids {
		e, ok := l.Entry(id)
		if !ok {
			continue
		}
		if _, open := adoptedBead(e, byID[id]); open {
			continue
		}
		out = append(out, e)
	}
	return out
}

// ledgerExit declares one phase exit's ledger gate into the caller's definition
// (spec I3): LedgerCheck settles the owner's claims into applied, splits the
// work set, records one attempt per route-back item and routes to
// FindingDecision (any undecided escalation), the fixer (route-back items, the
// work items written to LedgerWorkItemsPath) or onward. FindingDecision's
// keep-and-file keeps every listed entry (Parked under the delegation policy)
// and files its bead; decide applies FindingDecisionsPath; both go back to
// LedgerCheck. Every ledger write rides an edge, edge-checked to Restart.
//
// Owns: the settle -> work set -> route-back or escalate -> decide sequence,
// the attempt bound and applied. Does not own the fixer's work, the roast round
// counter or the site's own budget value. Role: builder, one call per site.
func ledgerExit(d *wf.Def, in LedgerExitInputs) LedgerExitStates {
	// decisionCapped rises when FindingDecision's round cap keeps the rest:
	// those entries were never decided, so they are parked and the report
	// lists them under Needs your decision.
	decisionCapped := d.Counter("ledgerDecisionCapped")
	if (in.Fixer == nil) != (in.Budget == nil) {
		panic("superauto: ledgerExit takes a fixer and its budget together, or neither (escalate-only)")
	}
	landed := in.Landed
	if landed == nil {
		landed = defaultLanding
	}
	budget := in.Budget
	if budget == nil {
		budget = func(wf.Ctx) int { return 0 }
	}
	ledgerRead := ledgerObservation()
	check := wf.NewCompute[LedgerCheck, ledgerCheckOut](d, func(c wf.Ctx) (ledgerCheckOut, error) {
		lr, err := wf.Observed(c, ledgerRead)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		l, err := Parse(lr.Stdout)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		beads, err := wf.Observed(c, in.EpicBeads)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		head, err := wf.Observed(c, in.Head)
		if err != nil {
			return ledgerCheckOut{}, err
		}
		for id, bs := range entryBeads(beads) {
			if e, ok := l.Entry(id); ok {
				if b, ok := adoptedBead(e, bs); ok {
					l = l.WithBead(id, b.ID)
				}
			}
		}
		l = l.Settle(in.Owner, func(e LedgerEntry) (string, string, bool) { return landed(c, e, beads, head) })
		site := in.Site(c)
		l, w := l.WorkSet(in.Owner, site, budget(c))
		out := ledgerCheckOut{Site: site, Route: ledgerRouteOnward}
		for _, e := range w.Decide {
			out.Decide = append(out.Decide, e.ID)
		}
		for _, e := range w.RouteBack {
			out.RouteBack = append(out.RouteBack, e.ID)
		}
		switch {
		case len(out.Decide) > 0:
			out.Route = ledgerRouteDecide
		case len(out.RouteBack) > 0:
			out.Route = ledgerRouteFix
			l = l.RouteBack(site, out.RouteBack)
		}
		out.Ledger = l
		return out, nil
	})
	check.Observes(ledgerRead, in.EpicBeads, in.Head)
	check.Retry(wf.Retry[LedgerCheck](wf.Const(1), check.To(in.Restart, "LedgerCheck failed x1: ledger unreadable")).
		OnClass(wf.Unavailable, check.To(in.Restart, "ledger, beads or HEAD unavailable: restart")).
		OnClass(wf.Blocked, check.To(in.Restart, "ledger write failed: restart")))

	answers := wf.NewEnum(d, "finding-decision", findingKeepAndFile, findingDecide)
	gate := wf.NewGate[FindingDecision, findingAnswer](d,
		"Read the escalated findings in "+inRecords(FindingDecisionPath)+". keep-and-file keeps every listed entry escalated with a fix bead; decide applies your per-entry lines in "+
			inRecords(FindingDecisionsPath)+" (keep-and-file, a classed defer, or accept). The run never narrows scope on its own.",
		answers, wf.PolicyAnswerable)

	decideRead := shell.Observe(shell.Run("bash", "-c", receiptReadScript, "finding-decisions", inRecords(FindingDecisionsPath)))
	decided := func(useLines bool) func(c wf.Ctx) (ledgerDecidedOut, error) {
		return func(c wf.Ctx) (ledgerDecidedOut, error) {
			lr, err := wf.Observed(c, ledgerRead)
			if err != nil {
				return ledgerDecidedOut{}, err
			}
			l, err := Parse(lr.Stdout)
			if err != nil {
				return ledgerDecidedOut{}, err
			}
			beads, err := wf.Observed(c, in.EpicBeads)
			if err != nil {
				return ledgerDecidedOut{}, err
			}
			var kept []string
			if useLines {
				dr, err := wf.Observed(c, decideRead)
				if err != nil {
					return ledgerDecidedOut{}, err
				}
				l, kept = applyFindingDecisions(l, in.Owner, dr.Stdout)
			} else {
				parked := (in.Parked != nil && in.Parked(c)) || c.Count(decisionCapped) > 0
				for _, e := range l.Entries {
					if (in.Owner == OwnerAll || e.Owner == in.Owner) && NeedsDecision(e) {
						k, err := KeepEntry(e, parked)
						if err == nil {
							l = l.Update(k)
							kept = append(kept, e.ID)
						}
					}
				}
			}
			out := ledgerDecidedOut{File: needsBead(l, kept, beads), Route: ledgerRouteOnward, Site: wf.ComputedOf(c, check).Site}
			for _, e := range l.Entries {
				if (in.Owner == OwnerAll || e.Owner == in.Owner) && NeedsDecision(e) {
					out.Decide = append(out.Decide, e.ID)
				}
			}
			for _, id := range wf.ComputedOf(c, check).RouteBack {
				if e, ok := l.Entry(id); ok && e.Status == StatusOpen {
					out.RouteBack = append(out.RouteBack, id)
				}
			}
			switch {
			case len(out.Decide) > 0:
				out.Route = ledgerRouteDecide
			case len(out.RouteBack) > 0 && in.Fixer != nil:
				out.Route = ledgerRouteFix
				l = l.RouteBack(out.Site, out.RouteBack)
			}
			out.Ledger = l
			return out, nil
		}
	}
	keep := wf.NewCompute[LedgerKeep, ledgerDecidedOut](d, decided(false))
	keep.Observes(ledgerRead, in.EpicBeads)
	decide := wf.NewCompute[LedgerDecide, ledgerDecidedOut](d, decided(true))
	decide.Observes(ledgerRead, in.EpicBeads, decideRead)
	keep.Retry(wf.Retry[LedgerKeep](wf.Const(1), keep.To(in.Restart, "LedgerKeep failed x1")).
		OnClass(wf.Unavailable, keep.To(in.Restart, "ledger or beads unavailable: restart")).
		OnClass(wf.Blocked, keep.To(in.Restart, "kept beads or ledger write failed: restart").Ends(endsTrackerUnrepaired)))
	decide.Retry(wf.Retry[LedgerDecide](wf.Const(1), decide.To(in.Restart, "LedgerDecide failed x1")).
		OnClass(wf.Unavailable, decide.To(in.Restart, "ledger, beads or decisions unavailable: restart")).
		OnClass(wf.Blocked, decide.To(in.Restart, "decided beads or ledger write failed: restart").Ends(endsTrackerUnrepaired)))
	gate.Answers(
		wf.On(findingKeepAndFile, gate.To(keep, "keep and file every listed entry")),
		wf.On(findingDecide, gate.To(decide, "apply the per-entry decisions")),
	)

	// The visit's edges. The declared candidate carries the template effects;
	// the route closure returns the same edge with the visit's content.
	// The kept entries' beads join the epic's tree, so every way out passes
	// the graph gate (graph-gate A3, spw-20p). The epic template is the one
	// EpicBeads lists ("sp:<epic>").
	epic := strings.TrimPrefix(fmt.Sprint(in.EpicBeads.Desc().Args["label"]), "sp:")
	toDecision := graphGateState[LedgerDecisionGated, LedgerDecisionGateRepair](d, epic, gate, in.Restart)
	toOnward := graphGateState[LedgerOnwardGated, LedgerOnwardGateRepair](d, epic, in.Onward, in.Restart)
	decideBase := check.To(toDecision, "undecided escalations: FindingDecision")
	onwardBase := check.To(toOnward, "no open work: onward")
	declaredWrite := ledgerWriteEffect(ledgerWriteKey("exit-{site}", "{seq}", "{hash}"), NewLedger())
	var toFixer wf.State
	if in.Fixer != nil {
		fixerGated := graphGateState[LedgerFixerGated, LedgerFixerGateRepair](d, epic, in.Fixer, in.Restart)
		toFixer = fixerGated
		if in.FixerVisits != nil {
			wf.MaxVisits(*in.FixerVisits, fixerGated.To(toOnward, "route-back budget spent: onward"))
		}
	}
	// The decision loop (decide, with entries still undecided, asks again) is
	// bounded by the human; the cap makes that a declared bound: after
	// ledgerDecisionRounds rounds the rest are kept and filed.
	wf.MaxVisits(wf.Const(ledgerDecisionRounds), gate.To(keep, "decision rounds spent: keep and file the rest").With(decisionCapped.Inc()))
	decl := []wf.Edge[LedgerCheck]{
		decideBase.With(declaredWrite, coverageFileEffect(wf.KeyOf("finding-decision", "{site}", "{seq}"), inRecords(FindingDecisionPath), "{decision}")),
		onwardBase.With(declaredWrite),
	}
	var fixBase wf.Edge[LedgerCheck]
	if toFixer != nil {
		fixBase = check.To(toFixer, "route-back: the fixer")
		decl = append(decl, fixBase.With(declaredWrite, coverageFileEffect(wf.KeyOf("ledger-work", "{site}", "{seq}"), inRecords(LedgerWorkItemsPath), "{items}")))
	}
	check.Route(func(out ledgerCheckOut, c wf.Ctx) wf.Edge[LedgerCheck] {
		write := ledgerExitWrite(out.Site, out.Ledger)
		switch out.Route {
		case ledgerRouteDecide:
			return decideBase.With(write,
				coverageFileEffect(wf.KeyOf("finding-decision", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(FindingDecisionPath), findingDecisionDoc(out.Ledger, out.Decide)))
		case ledgerRouteFix:
			var items []LedgerEntry
			for _, id := range out.RouteBack {
				if e, ok := out.Ledger.Entry(id); ok {
					items = append(items, e)
				}
			}
			return fixBase.With(write,
				coverageFileEffect(wf.KeyOf("ledger-work", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(LedgerWorkItemsPath), WorkItems(items)))
		}
		return onwardBase.With(write)
	}, decl...)

	// A decision's edge files the kept entries' beads, writes the ledger and
	// goes on as the check would have: to the fixer with the route-back items,
	// onward, or (decide) back to the gate for the entries still undecided.
	decisionRoutes(keep, "kept", in, toFixer, toOnward, nil, declaredWrite)
	decisionRoutes(decide, "decided", in, toFixer, toOnward, toDecision, declaredWrite)

	auto := wf.PolicyAnswer(gate, findingKeepAndFile, in.Autonomous).Park("escalated findings kept and filed; see " + inRecords(FindingDecisionPath))
	return LedgerExitStates{Check: check, Decision: gate, Policy: auto}
}

// decisionRoutes routes a decision state on its own output.
func decisionRoutes[S any](st *wf.Compute[S, ledgerDecidedOut], verb string, in LedgerExitInputs,
	toFixer, toOnward, toDecision wf.State, declaredWrite wf.Effect) {
	onward := st.To(toOnward, verb+": onward")
	decl := []wf.Edge[S]{onward.With(keptBeadDeclared(), declaredWrite)}
	var fix, again wf.Edge[S]
	if toFixer != nil {
		fix = st.To(toFixer, verb+": route-back: the fixer")
		decl = append(decl, fix.With(keptBeadDeclared(), declaredWrite, coverageFileEffect(wf.KeyOf("ledger-work", "{site}", "{seq}"), inRecords(LedgerWorkItemsPath), "{items}")))
	}
	if toDecision != nil {
		again = st.To(toDecision, verb+": undecided entries: ask again")
		decl = append(decl, again.With(keptBeadDeclared(), declaredWrite, coverageFileEffect(wf.KeyOf("finding-decision", "{site}", "{seq}"), inRecords(FindingDecisionPath), "{decision}")))
	}
	st.Route(func(out ledgerDecidedOut, c wf.Ctx) wf.Edge[S] {
		effs := decisionEffects(c, in, verb, out)
		switch {
		case out.Route == ledgerRouteDecide && toDecision != nil:
			return again.With(append(effs, coverageFileEffect(wf.KeyOf("finding-decision", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(FindingDecisionPath), findingDecisionDoc(out.Ledger, out.Decide)))...)
		case out.Route == ledgerRouteFix && toFixer != nil:
			var items []LedgerEntry
			for _, id := range out.RouteBack {
				if e, ok := out.Ledger.Entry(id); ok {
					items = append(items, e)
				}
			}
			return fix.With(append(effs, coverageFileEffect(wf.KeyOf("ledger-work", out.Site, strconv.Itoa(out.Ledger.Seq)), inRecords(LedgerWorkItemsPath), WorkItems(items)))...)
		}
		return onward.With(effs...)
	}, decl...)
}

// decisionEffects files the kept entries' beads first and writes the ledger
// last (spw-1b4.37): a failed bd create skips the write, so the ledger never
// records a kept event for a bead that was not filed, and the failed edge
// takes the state's Blocked route to the restart stop. A re-run files no bead twice (the IssueKey and
// the entry-line adoption).
func decisionEffects(c wf.Ctx, in LedgerExitInputs, how string, out ledgerDecidedOut) []wf.Effect {
	var effs []wf.Effect
	epic := in.Epic(c)
	for _, e := range out.File {
		effs = append(effs, keptBeadEffect(epic, e))
	}
	return append(effs, ledgerExitWrite(in.Site(c)+"-"+how, out.Ledger))
}

func keptBeadDeclared() wf.Effect {
	t := "ledger-kept: [k{entry.seq}] {entry.id} [{entry.severity}] {entry.anchor}"
	return bd.Create(bd.IssueKey("sp:{epic}", t), designIssueIn("{epic}", t, "{entry.text}\nentry: {entry.id} seq: {entry.seq}", "sp:{epic}"))
}

// ptr is a pointer to v.
func ptr[T any](v T) *T { return &v }
