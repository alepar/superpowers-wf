package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type CursorRepair struct{}
type CursorRepairHold struct{}
type CursorRepairGated struct{}
type CursorGateRepair struct{}

// The routes of a cursor selection the correction cannot settle from the
// bead's own data (guard-audit ruling 8: none of them holds for a person).
type (
	// CursorSizeFacts names the selected task as the leaf to size.
	CursorSizeFacts struct{}
	// CursorSizeRepair declares its size (the scope size repair's prompt).
	CursorSizeRepair struct{}
	// CursorSizeDefault writes the default size when two repairs did not.
	CursorSizeDefault struct{}
	// CursorTrackerRefused, CursorTrackerRepair and CursorTrackerSpent are
	// the tracker repair of a bad ancestry or a refused correction write.
	CursorTrackerRefused struct{}
	CursorTrackerRepair  struct{}
	CursorTrackerSpent   struct{}
	// CursorSetAside excludes the selected bead from this run's descent in
	// the run's own records; it writes nothing to the bead.
	CursorSetAside struct{}
)

type cursorRepairAnswer string

const (
	cursorRetry cursorRepairAnswer = "retry"
	cursorStop  cursorRepairAnswer = "stop"
)

type cursorCorrection struct {
	ID      string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Promote bool   `json:"promote"`
	Reason  string `json:"reason"`
	Hold    bool   `json:"hold"`
	// Route says which step settles a correction that holds: cursorRouteSize
	// (the size repair), cursorRouteExclude (the bead is excluded from this
	// run's descent, with no write to it) or "" (the cursor's own output is
	// unusable: nothing in the tree is at fault).
	Route string `json:"route,omitempty"`
	// Depth, when above zero, is the sp_depth to write on a selected subepic
	// whose own value the cursor cannot use.
	Depth int `json:"depth,omitempty"`
	// Unmark removes the pending marker from a bead that is not design
	// material (the root, a structural bead, a non-task).
	Unmark bool `json:"unmark,omitempty"`
}

const (
	cursorRouteSize    = "size"
	cursorRouteExclude = "exclude"
)

// A marker is not a promotion decision. Only a complete size declaration can
// justify changing the selected task's type; a task without one goes to the
// size repair. Ancestry is checked first, before any write and before the
// size route: descend-cursor selects on the sp:<root> label alone, so a bead
// whose parent chain does not reach this run's root may be another epic's
// bead carrying a stale label. Nothing is written to such a bead; it is
// excluded from this run's descent in the run's own records. Only a
// selection that names no pending bead of the tree holds: the cursor's own
// output is then at fault, not the tree.
func correctCursorTask(tree gateTree, id string, limits leafSizeLimits) cursorCorrection {
	o := cursorCorrection{ID: id, Hold: true, Reason: "cursor selection does not name a pending material task in this tree"}
	for _, b := range tree.Beads {
		if b.ID != id || !b.open() || !containsLabel(b.Labels, "sp:needs-design") {
			continue
		}
		if id == tree.Root {
			return cursorCorrection{ID: id, Unmark: true, Reason: "the root epic is designed by the run itself: remove the pending marker"}
		}
		if !reachesRoot(tree, b) {
			o.Route, o.Reason = cursorRouteExclude, "invalid task ancestry"
			if b.epic() {
				o.Reason = "invalid subepic ancestry"
			}
			return o
		}
		switch {
		case b.epic():
			if !usableDepth(b) {
				depth := 1
				for p := b; p.Parent != tree.Root; depth++ {
					p = parentOf(tree, p)
				}
				return cursorCorrection{ID: id, Depth: depth, Reason: fmt.Sprintf("sp_depth %q is not a whole number of at least 1: set it from the ancestry", b.depth)}
			}
			return o // a sound pending subepic: the cursor's failure is not this bead's
		case b.Type != "task" || structuralKind(b) != "":
			return cursorCorrection{ID: id, Unmark: true, Reason: "not a material task, so not design material: remove the pending marker"}
		}
		if b.sizeErr != "" {
			o.Route, o.Reason = cursorRouteSize, "sp_size does not decode: "+b.sizeErr
			return o
		}
		if b.Size == nil {
			o.Route, o.Reason = cursorRouteSize, "missing sp_size declaration"
			return o
		}
		if err := validateTaskSize(*b.Size); err != nil {
			o.Route, o.Reason = cursorRouteSize, err.Error()
			return o
		}
		verdict, why := classifyTaskSize(*b.Size, limits)
		o.Hold, o.Promote = false, verdict == promoPromote
		o.Reason = "size requires " + string(verdict) + " (" + string(why) + ")"
		return o
	}
	return o
}

// cursorExcludedPath lists, one id per line, the beads this run's descent
// skips (CursorSetAside): the run's own record, read by the cursor. It is
// relative to the run's records.
const cursorExcludedPath = "cursor-excluded.txt"

// cursorExcludeScript appends id $2 to the exclusion list $1 once.
const cursorExcludeScript = `set -euo pipefail
mkdir -p "$(dirname "$1")"; touch "$1"
while IFS= read -r line; do [ "$line" != "$2" ] || exit 0; done < "$1"
printf '%s\n' "$2" >> "$1"`

// cursorExcludedIDs is the ids of the exclusion list's text.
func cursorExcludedIDs(list string) map[string]bool {
	ids := map[string]bool{}
	for _, line := range strings.Split(list, "\n") {
		if line != "" {
			ids[line] = true
		}
	}
	return ids
}

// scopeTreeWithout drops the excluded ids from raw, a root-scoped tracker
// snapshot (a JSON array of beads): what the cursor skips, the scope facts do
// not count. The other rows are kept byte for byte, and a snapshot with
// nothing excluded is returned as it is.
func scopeTreeWithout(raw string, excluded map[string]bool) (string, error) {
	if len(excluded) == 0 {
		return raw, nil
	}
	var rows []json.RawMessage
	if err := json.Unmarshal([]byte(raw), &rows); err != nil {
		return "", fmt.Errorf("scope tree: %w", err)
	}
	kept := make([]json.RawMessage, 0, len(rows))
	for _, row := range rows {
		var id struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(row, &id); err != nil {
			return "", fmt.Errorf("scope tree: %w", err)
		}
		if !excluded[id.ID] {
			kept = append(kept, row)
		}
	}
	out, err := json.Marshal(kept)
	return string(out), err
}

// cursorExclusion is CursorSetAside's output: the bead the descent skips
// from here on, and why.
type cursorExclusion struct {
	ID  string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Why string `json:"why"`
}

func parentOf(tree gateTree, b gateBead) gateBead {
	for _, p := range tree.Beads {
		if p.ID == b.Parent {
			return p
		}
	}
	return gateBead{Parent: tree.Root}
}

// reachesRoot reports whether b's parent chain reaches the tree's root
// through beads of the tree, without a cycle.
func reachesRoot(tree gateTree, b gateBead) bool {
	byID := map[string]gateBead{}
	for _, row := range tree.Beads {
		byID[row.ID] = row
	}
	seen := map[string]bool{b.ID: true}
	for parent := b.Parent; parent != tree.Root; {
		p, ok := byID[parent]
		if !ok || seen[parent] {
			return false
		}
		seen[parent] = true
		parent = p.Parent
	}
	return true
}

// cursorPath is b's place in the cursor's depth-first order, as
// scripts/descend-cursor computes it: the sp_order of each ancestor below the
// root, top down, then b's own.
func cursorPath(tree gateTree, byID map[string]gateBead, b gateBead) (path []float64, chain []string) {
	seen := map[string]bool{}
	for cur, ok := b, true; ok && !seen[cur.ID]; {
		seen[cur.ID] = true
		path, chain = append([]float64{cur.order}, path...), append(chain, cur.ID)
		if cur.Parent == "" || cur.Parent == tree.Root {
			break
		}
		cur, ok = byID[cur.Parent]
	}
	return path, chain
}

// usableDepth reports whether the cursor's selection of epic b would be
// accepted on its depth: descend-cursor prints an explicit sp_depth as it is
// (and derives the depth from the ancestry when there is none), and
// readLocalSelection requires a whole number of at least 1.
func usableDepth(b gateBead) bool {
	if b.depth == "" {
		return true
	}
	n, err := strconv.Atoi(b.depth)
	return err == nil && n >= 1
}

// cursorNeverSelects is the marked non-epics the cursor will not select once
// the run no longer descends. It replays descend-cursor's choice: among the
// pending beads whose lower-sp_order siblings hold nothing pending, the first
// by path, then id. A selected non-epic is settled (CursorRepair corrects it,
// or the coverage writer was told to fix it) and the cursor moves on, as it
// does past a marked root the writer unmarks; a selected epic stays pending,
// so whatever is still pending behind it is never selected.
//
// Where this can differ from the script: a non-numeric sp_order makes the
// script fail and reads as 0 here; a parent known only from a parent-child
// dependency counts as the parent here and not in the script; ids compare by
// byte here and by codepoint in jq.
func cursorNeverSelects(tree gateTree) map[string]bool {
	byID := map[string]gateBead{}
	for _, b := range tree.Beads {
		byID[b.ID] = b
	}
	pending := map[string]bool{}
	for _, b := range tree.Beads {
		if b.open() && containsLabel(b.Labels, "sp:needs-design") {
			pending[b.ID] = true
		}
	}
	for len(pending) > 0 {
		under := map[string]bool{} // ids with something pending at or below them
		for id := range pending {
			_, chain := cursorPath(tree, byID, byID[id])
			for _, c := range chain {
				under[c] = true
			}
		}
		var first gateBead
		var firstPath []float64
		found := false
		for _, e := range tree.Beads {
			if !pending[e.ID] {
				continue
			}
			eligible := true
			for _, s := range tree.Beads {
				if s.ID != e.ID && s.Parent == e.Parent && s.order < e.order && under[s.ID] {
					eligible = false
				}
			}
			if !eligible {
				continue
			}
			path, _ := cursorPath(tree, byID, e)
			if c := slices.Compare(path, firstPath); !found || c < 0 || c == 0 && e.ID < first.ID {
				first, firstPath, found = e, path, true
			}
		}
		if !found || first.epic() && first.ID != tree.Root {
			break
		}
		delete(pending, first.ID)
	}
	for id := range pending {
		if byID[id].epic() {
			delete(pending, id)
		}
	}
	return pending
}

// A person's freeze overrides decomposition, not the declaration itself.
func frozenCursorCorrection(o cursorCorrection, frozen bool) cursorCorrection {
	if frozen && !o.Hold && !o.Unmark && o.Depth == 0 {
		o.Promote = false
		o.Reason = "scope frozen: retain task and remove pending marker"
	}
	return o
}

// wireCursorRecovery builds the recovery of a descent cursor that could not
// select: CursorRepair reads the cursor's line and the tree and corrects the
// selected bead from its own data (remove the marker, promote, set a depth),
// only once the bead is verified under this run's root. What it cannot
// settle that way is routed, never held for a person: a task with no valid
// size to CursorSizeRepair (the scope size repair's prompt and check, then
// CursorSizeDefault when two repairs fail), and a correction the tracker
// refused to the tracker repair. A bead that is not under the root, one the
// tracker repair could not fix, and one the size route left unchanged go to
// CursorSetAside, which excludes it from this run's descent in the run's
// own records and writes nothing to the bead. A cursor whose own output is
// unusable holds; a tree the correction cannot read is an environment stop.
func wireCursorRecovery[S any](d *wf.Def, cursor *wf.Compute[S, localDesignSelection], read wf.Observation[shell.Result], limitsOf func(wf.Ctx) (leafSizeLimits, error), frozen func(wf.Ctx) bool, stop wf.State, route gateRoute) wf.State {
	obs := gateTreeObs("{epicId}")
	correctionRound := d.Counter("cursorCorrectionRound")
	var repair *wf.Compute[CursorRepair, cursorCorrection]
	repair = wf.NewCompute[CursorRepair, cursorCorrection](d, func(c wf.Ctx) (cursorCorrection, error) {
		result, err := wf.Observed(c, read)
		if err != nil {
			return cursorCorrection{}, err
		}
		fields := strings.Fields(strings.SplitN(result.Stdout, "\n", 2)[0])
		if result.Exit != 0 || len(fields) < 2 || fields[0] != "next:" {
			return cursorCorrection{Hold: true, Reason: "cursor read failed or returned malformed output"}, nil
		}
		tree, err := readGateTreeWith(c, obs, parseGateDumpKeepingSizeErrors)
		if err != nil {
			return cursorCorrection{}, err
		}
		limits, err := limitsOf(c)
		if err != nil {
			return cursorCorrection{}, err
		}
		o := frozenCursorCorrection(correctCursorTask(tree, fields[1], limits), frozen(c))
		// The size route already ran for this bead and left it as it was (its
		// write skips a size that is complete in form, as one a person wrote
		// meanwhile, or a bead that moved): asking again changes nothing.
		if prev := wf.ComputedOf(c, repair); o.Hold && o.Route == cursorRouteSize && prev.Route == cursorRouteSize && prev.ID == o.ID && prev.Reason == o.Reason {
			o.Route, o.Reason = cursorRouteExclude, o.Reason+"; the size repair left it unchanged"
		}
		return o, nil
	}).Observes(read, obs)
	answers := wf.NewEnum(d, "cursor-repair-answer", cursorRetry, cursorStop)
	hold := wf.NewGate[CursorRepairHold, cursorRepairAnswer](d, "The descent cursor's own output could not be used: its read failed, was malformed, or named no pending bead of the task tree. Read the CursorRepair journal reason and repair the cursor's inputs, then retry; stop explicitly ends design. Only a person may answer.", answers, wf.Reserved)
	hold.Answers(wf.On(cursorRetry, hold.To(cursor, "tree corrected: retry descent")), wf.On(cursorStop, hold.To(stop, "person stopped cursor repair").Ends(wf.Stopped, endsHuman)))
	gated := graphGateRouted[CursorRepairGated, CursorGateRepair, CursorGateSpent](graphGate, d, "{epicId}", cursor, route)

	// The size route: the selected task, as the one leaf to size.
	facts := wf.NewCompute[CursorSizeFacts, scopeCheckpoint](d, func(c wf.Ctx) (scopeCheckpoint, error) {
		o := wf.ComputedOf(c, repair)
		if o.Reason == "missing sp_size declaration" {
			return scopeCheckpoint{scopeFacts: scopeFacts{MissingSize: []string{o.ID}}}, nil
		}
		return scopeCheckpoint{scopeFacts: scopeFacts{MalformedSize: []scopeMalformedSize{{ID: o.ID, Raw: o.Reason}}}}, nil
	})
	sizeRepair := wf.NewAgent[CursorSizeRepair, scopeSizeRepairOut](d).Dispatch(wf.ModelTier(wf.TierStrong))
	sizeDefault := wf.NewCompute[CursorSizeDefault, string](d, func(c wf.Ctx) (string, error) { return wf.ComputedOf(c, repair).ID, nil })
	facts.Then(facts.To(sizeRepair, "selected task named: declare its size"))
	sizeRepair.Spec(tieredPromptFile(stateOf(d, "CursorSizeRepair"), SkillPrompt("super-design/size-repair-prompt.md"),
		wf.As("SCOPE_FACTS", wf.Out(facts)), wf.Bound("ROOT_EPIC_ID", "{epicId}")),
		wf.Retry[CursorSizeRepair](wf.Const(2), sizeRepair.To(sizeDefault, "size repair failed twice: write the default size")).
			OnClass(wf.Blocked, sizeRepair.To(sizeDefault, "size repair blocked: write the default size")),
		scopeSizeRepairCheck(facts))
	sized := sizeRepair.To(gated, "selected task sized: check tree")
	sizeRepair.Route(func(o scopeSizeRepairOut, c wf.Ctx) wf.Edge[CursorSizeRepair] {
		var effs []wf.Effect
		id := wf.ComputedOf(c, repair).ID
		for _, sz := range o.Sizes {
			if sz.ID == id {
				raw, _ := json.Marshal(sz.Size)
				effs = append(effs, scopeSizeReplace(id, wf.Template("{epicId}"), string(raw), ""))
			}
		}
		return sized.With(effs...)
	}, sized.With(scopeSizeReplace("{id}", "{epicId}", "{size}", "")))
	wf.Measure(sizeRepair, "pending tasks without a valid sp_size: the forced write gives the selected one a valid size, and CursorRepair then removes its marker or promotes it")
	defaulted := sizeDefault.To(gated, "default size written, marked undeclared, and recorded as a gap: check tree")
	sizeDefault.Route(func(id string, c wf.Ctx) wf.Edge[CursorSizeDefault] {
		return defaulted.With(scopeSizeReplace(id, wf.Template("{epicId}"), undeclaredSize, "undeclared"),
			gateLedgerEffect(route, "CursorSizeDefault", fmt.Sprint(c.Count(route.Entries)+1), gateGap,
				gateSpentOut{Cause: "no step could declare a size for " + id + " (" + wf.ComputedOf(c, repair).Reason + "); it was given the default size and marked sp_size_undeclared"}), route.Entries.Inc())
	}, defaulted.With(scopeSizeReplace("{id}", "{epicId}", undeclaredSize, "undeclared"), gateLedgerDeclared(route, "CursorSizeDefault", gateGap), route.Entries.Inc()))
	sizeDefault.Retry(wf.Retry[CursorSizeDefault](wf.Const(1), sizeDefault.To(stop, "default size not written").Ends(endsEnvironment)).
		OnClass(wf.Blocked, sizeDefault.To(stop, "the tracker or the design ledger refused the default size: repair bd or the run's records dir, then resume").Ends(endsEnvironment)))

	// CursorSetAside excludes the selected bead from this run's descent: the
	// id goes into the run's own exclusion list, which the cursor reads, and
	// the gap into the design ledger. It writes nothing to the bead, which
	// may not be this run's.
	setAside := wf.NewCompute[CursorSetAside, cursorExclusion](d, func(c wf.Ctx) (cursorExclusion, error) {
		o := wf.ComputedOf(c, repair)
		if o.Route == cursorRouteExclude {
			return cursorExclusion{ID: o.ID, Why: o.Reason + "; nothing was written to it"}, nil
		}
		return cursorExclusion{ID: o.ID, Why: "the tracker refused the cursor's correction of it (" + o.Reason + ") and its repair could not clear that; no further write was made to it"}, nil
	})
	exclude := func(id string) wf.Effect {
		return shell.Effect(wf.KeyOf("cursor-exclude", id), shell.RunWith("bash", "-c", cursorExcludeScript, "cursor-exclude", effectRecordPath(cursorExcludedPath), id).InTemplate(wf.Template("{workdir}")))
	}
	aside := setAside.To(cursor, "selected bead excluded from this run's descent in the run's records: retry descent")
	setAside.Route(func(o cursorExclusion, c wf.Ctx) wf.Edge[CursorSetAside] {
		return aside.With(exclude(o.ID), gateLedgerEffect(route, "CursorSetAside", fmt.Sprint(c.Count(route.Entries)+1), gateGap,
			gateSpentOut{Cause: "the descent cursor selected " + o.ID + ": " + o.Why + "; it is excluded from this run's descent"}), route.Entries.Inc())
	}, aside.With(exclude("{id}"), gateLedgerDeclared(route, "CursorSetAside", gateGap), route.Entries.Inc()))
	setAside.Retry(wf.Retry[CursorSetAside](wf.Const(1), setAside.To(stop, "selected bead not excluded").Ends(endsEnvironment)).
		OnClass(wf.Blocked, setAside.To(stop, "the exclusion or the design ledger could not be written: make the run's records dir writable, then resume").Ends(endsEnvironment)))
	wf.Measure(setAside, "open beads marked sp:needs-design that the cursor still selects: each visit excludes the selected one, and the cursor skips an excluded bead")
	// The tracker route: a correction of a bead under the root that the
	// tracker refused. When its repair cannot clear that, the bead is
	// excluded too.
	tracker := trackerRepairRouted[CursorTrackerRefused, CursorTrackerRepair, CursorTrackerSpent](d, "{epicId}", cursor, setAside, route)

	retry := repair.To(gated, "cursor task corrected: check tree")
	wait := repair.To(hold, "cursor output unusable: hold for a person")
	toSize := repair.To(facts, "selected task has no valid sp_size: the size repair")
	toExclude := repair.To(setAside, "selected bead is not verifiably under this run's root, or its size route changed nothing: exclude it locally")
	effect := func(o cursorCorrection, round string) wf.Effect {
		argv := []string{"bd", "update", o.ID, "--remove-label", "sp:needs-design"}
		switch {
		case o.Depth > 0:
			argv = []string{"bd", "update", o.ID, "--set-metadata", fmt.Sprintf("sp_depth=%d", o.Depth)}
		case o.Promote:
			argv = []string{"bd", "update", o.ID, "-t", "epic", "--add-label", "sp:needs-design"}
		}
		// New epics use the cursor's existing ancestry-derived depth/order fallback.
		return shell.Effect(wf.KeyOf("cursor-correction", o.ID, round), shell.Run(argv...).InTemplate(wf.Template("{workdir}")))
	}
	repair.Route(func(o cursorCorrection, c wf.Ctx) wf.Edge[CursorRepair] {
		switch {
		case o.Hold && o.Route == cursorRouteSize:
			return toSize
		case o.Hold && o.Route == cursorRouteExclude:
			return toExclude
		case o.Hold:
			return wait
		}
		return retry.With(effect(o, fmt.Sprint(c.Count(correctionRound)+1)), correctionRound.Inc())
	}, wait, toSize, toExclude, retry.With(effect(cursorCorrection{ID: "{id}"}, "{round}"), correctionRound.Inc()), retry.With(effect(cursorCorrection{ID: "{id}", Promote: true}, "{round}"), correctionRound.Inc()),
		retry.With(effect(cursorCorrection{ID: "{id}", Depth: 1}, "{round}"), correctionRound.Inc()))
	// A tree the correction cannot read or decode after a valid selection is
	// an operational fault, not a question for a person.
	repair.Retry(wf.Retry[CursorRepair](wf.Const(1), repair.To(stop, "the task tree could not be read for the cursor correction: repair the tracker read, then resume").Ends(endsEnvironment)).
		OnClass(wf.Blocked, repair.To(tracker, "cursor correction write refused: the tracker repair")).
		OnClass(wf.Unavailable, repair.To(stop, "the task tree is unavailable for the cursor correction: repair the tracker read, then resume").Ends(endsEnvironment)))
	return repair
}

// cursorHoldCheck is the coverage writers' check for the pending markers the
// cursor's own correction cannot settle from the bead's data. The cursor
// selects every open bead marked sp:needs-design; for a sized non-epic,
// CursorRepair removes the marker or promotes the task, and those markers are
// not refused here. The rest the writer fixes first, having the tree in hand:
// a task whose size is unusable, the root itself, and an epic whose sp_depth
// is unusable. A marked bead whose parent chain does not reach the root is
// never listed: it may not be this run's, so no write to it is suggested, and
// the cursor excludes it in the run's own records (CursorSetAside).
// A marker the writer leaves is not a person's to settle: the cursor's
// recovery routes it to the size repair or the tracker repair when the
// cursor reaches it, at the cost of another agent round. noDescent reports that the run
// no longer descends (scope frozen or kept flat): then a marked epic stays
// pending and sorts ahead of every marked task behind it, the cursor never
// selects those, and they are the writer's too. Every such bead is listed,
// each with what to write.
func cursorHoldCheck[O any](noDescent func(wf.Ctx) bool, example O) wf.Check[O] {
	obs := gateTreeObs("{epicId}")
	held := `{"root":"r","tree":[{"id":"t","title":"worker","parent":"r","issue_type":"task","status":"open","labels":["sp:needs-design"]}]}`
	return wf.Checkf("cursor-hold-repairable", func(_ O, c wf.Ctx) error {
		tree, err := readGateTreeWith(c, obs, parseGateDumpKeepingSizeErrors)
		if err != nil {
			return err
		}
		return cursorHoldRefusal(tree, noDescent(c))
	}).Observes(obs).
		Accepts(example, wf.ExampleObserved(obs, shell.Result{Stdout: `{"root":"r","tree":[]}`})).
		Refuses(example, cursorHoldRefusal(mustGateTree(held), false).Error(), wf.ExampleObserved(obs, shell.Result{Stdout: held}))
}

func mustGateTree(dump string) gateTree {
	t, err := parseGateDump([]byte(dump))
	if err != nil {
		panic(err)
	}
	return t
}

const sizeDeclaration = `--set-metadata 'sp_size={"files":["<path>"],"criteria":<n>,"interfaces":[],"open_questions":[]}'`

// cursorHoldRefusal lists every open bead marked sp:needs-design that the
// cursor's own correction cannot settle from the bead's data, nil when there
// is none.
func cursorHoldRefusal(tree gateTree, noDescent bool) error {
	marked := func(b gateBead) bool { return b.open() && containsLabel(b.Labels, "sp:needs-design") }
	var never map[string]bool
	if noDescent {
		never = cursorNeverSelects(tree)
	}
	var lines []string
	for _, b := range tree.Beads {
		if !marked(b) {
			continue
		}
		remove := fmt.Sprintf("remove the marker (bd update %s --remove-label sp:needs-design)", b.ID)
		var fix string
		switch {
		case b.ID == tree.Root:
			fix = "the root epic is designed by the run itself and is never a nested design: " + remove
		case !reachesRoot(tree, b):
			// It may be another epic's bead carrying a stale label: no write
			// to it is the writer's, or anyone's in this run. The cursor
			// excludes it in the run's own records when it selects it.
			continue
		case b.sizeErr != "":
			fix = fmt.Sprintf("its sp_size does not decode (%s): write its complete size from the bead's actual work (bd update %s %s)", b.sizeErr, b.ID, sizeDeclaration)
		case b.epic():
			switch {
			case !usableDepth(b):
				depth := 1
				for p := b; p.Parent != tree.Root; depth++ {
					p = parentOf(tree, p)
				}
				fix = fmt.Sprintf("its sp_depth is %q, and a nested design needs a whole number of at least 1 (the root's direct subepics are 1): set its depth (bd update %s --set-metadata sp_depth=%d)", b.depth, b.ID, depth)
			default:
				continue // a pending subepic: the cursor designs it
			}
		default:
			// Whether the correction holds does not depend on the leaf
			// limits: they only choose between removing the marker and
			// promoting.
			o := correctCursorTask(tree, b.ID, leafSizeLimits{})
			switch {
			case !o.Hold && !never[b.ID]:
				continue // CursorRepair settles it when the cursor selects it
			case !o.Hold:
				fix = "the run no longer descends and a pending epic stays ahead of it in the cursor's order, so the cursor never selects it: " + remove + "; it stays a leaf task"
			case b.Type != "task" || structuralKind(b) != "":
				fix = "it is not a material task, so it is not design material: " + remove
			default:
				fix = fmt.Sprintf(`%s: write its complete size from the task's actual work (bd update %s %s)`, o.Reason, b.ID, sizeDeclaration)
			}
		}
		lines = append(lines, b.name()+": "+fix)
	}
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf("these beads are marked sp:needs-design and the run cannot settle them from their own data. You have the tree in hand, so fix each one before returning, whether or not your change touched it; one left as it is costs a separate repair round when the descent reaches it:\n%s", strings.Join(lines, "\n"))
}
