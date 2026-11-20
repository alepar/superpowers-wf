package superauto

import (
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
}

// A marker is not a promotion decision. Only a complete size declaration can
// justify changing the selected task's type; unknown scope needs a person.
func correctCursorTask(tree gateTree, id string, limits leafSizeLimits) cursorCorrection {
	o := cursorCorrection{ID: id, Hold: true, Reason: "cursor selection does not name a pending material task in this tree"}
	for _, b := range tree.Beads {
		if b.ID != id || id == tree.Root || !b.open() || b.Type != "task" || !containsLabel(b.Labels, "sp:needs-design") || structuralKind(b) != "" {
			continue
		}
		if b.Size == nil {
			o.Reason = "missing sp_size declaration"
			return o
		}
		if err := validateTaskSize(*b.Size); err != nil {
			o.Reason = err.Error()
			return o
		}
		// Never automatically promote an orphan or cyclic task.
		if !reachesRoot(tree, b) {
			o.Reason = "invalid task ancestry"
			return o
		}
		verdict, why := classifyTaskSize(*b.Size, limits)
		o.Hold, o.Promote = false, verdict == promoPromote
		o.Reason = "size requires " + string(verdict) + " (" + string(why) + ")"
		return o
	}
	return o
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
	if frozen && !o.Hold {
		o.Promote = false
		o.Reason = "scope frozen: retain task and remove pending marker"
	}
	return o
}

func wireCursorRecovery[S any](d *wf.Def, cursor *wf.Compute[S, localDesignSelection], read wf.Observation[shell.Result], limitsOf func(wf.Ctx) (leafSizeLimits, error), frozen func(wf.Ctx) bool, stop wf.State, route gateRoute) wf.State {
	obs := gateTreeObs("{epicId}")
	correctionRound := d.Counter("cursorCorrectionRound")
	repair := wf.NewCompute[CursorRepair, cursorCorrection](d, func(c wf.Ctx) (cursorCorrection, error) {
		result, err := wf.Observed(c, read)
		if err != nil {
			return cursorCorrection{}, err
		}
		fields := strings.Fields(strings.SplitN(result.Stdout, "\n", 2)[0])
		if result.Exit != 0 || len(fields) < 2 || fields[0] != "next:" {
			return cursorCorrection{Hold: true, Reason: "cursor read failed or returned malformed output"}, nil
		}
		tree, err := readGateTree(c, obs)
		if err != nil {
			return cursorCorrection{}, err
		}
		limits, err := limitsOf(c)
		if err != nil {
			return cursorCorrection{}, err
		}
		return frozenCursorCorrection(correctCursorTask(tree, fields[1], limits), frozen(c)), nil
	}).Observes(read, obs)
	answers := wf.NewEnum(d, "cursor-repair-answer", cursorRetry, cursorStop)
	hold := wf.NewGate[CursorRepairHold, cursorRepairAnswer](d, "Descent could not reconcile the selected task with its size declaration. Read the CursorRepair journal reason and repair the tree or declaration, then retry; stop explicitly ends design. Only a person may answer.", answers, wf.Reserved)
	hold.Answers(wf.On(cursorRetry, hold.To(cursor, "tree corrected: retry descent")), wf.On(cursorStop, hold.To(stop, "person stopped cursor repair").Ends(wf.Stopped, endsHuman)))
	gated := graphGateRouted[CursorRepairGated, CursorGateRepair, CursorGateSpent](graphGate, d, "{epicId}", cursor, route)
	retry := repair.To(gated, "cursor task corrected: check tree")
	wait := repair.To(hold, "cursor correction requires a person")
	effect := func(o cursorCorrection, round string) wf.Effect {
		argv := []string{"bd", "update", o.ID, "--remove-label", "sp:needs-design"}
		if o.Promote {
			argv = []string{"bd", "update", o.ID, "-t", "epic", "--add-label", "sp:needs-design"}
		}
		// New epics use the cursor's existing ancestry-derived depth/order fallback.
		return shell.Effect(wf.KeyOf("cursor-correction", o.ID, round), shell.Run(argv...).In("{workdir}"))
	}
	repair.Route(func(o cursorCorrection, c wf.Ctx) wf.Edge[CursorRepair] {
		if o.Hold {
			return wait
		}
		return retry.With(effect(o, fmt.Sprint(c.Count(correctionRound)+1)), correctionRound.Inc())
	}, wait, retry.With(effect(cursorCorrection{ID: "{id}"}, "{round}"), correctionRound.Inc()), retry.With(effect(cursorCorrection{ID: "{id}", Promote: true}, "{round}"), correctionRound.Inc()))
	repair.Retry(wf.Retry[CursorRepair](wf.Const(1), repair.To(hold, "cursor correction failed: inspect tree")).OnClass(wf.Blocked, repair.To(hold, "cursor correction write refused")).OnClass(wf.Unavailable, repair.To(hold, "cursor correction data unavailable")))
	return repair
}

// cursorHoldCheck is the coverage writers' check for the pending markers the
// run cannot correct itself. The cursor selects every open bead marked
// sp:needs-design; for a sized non-epic, CursorRepair removes the marker or
// promotes the task, and those markers are not refused here. What CursorRepair
// can only hold for a person is the writer's to fix, the writer being the
// last agent with the tree in hand: a task whose size or ancestry is
// unusable, a bead that is not design material, the root itself, and an epic
// whose parent chain does not reach the root. noDescent reports that the run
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
// cursor's route cannot settle without a person, nil when there is none.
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
		reparent := fmt.Sprintf("its parent chain does not reach the root epic %s: move it under a bead of this tree (bd update %s --parent <id>)", tree.Root, b.ID)
		var fix string
		switch {
		case b.ID == tree.Root:
			fix = "the root epic is designed by the run itself and is never a nested design: " + remove
		case b.sizeErr != "":
			fix = fmt.Sprintf("its sp_size does not decode (%s): write its complete size from the bead's actual work (bd update %s %s)", b.sizeErr, b.ID, sizeDeclaration)
		case b.epic():
			switch {
			case !reachesRoot(tree, b):
				fix = reparent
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
			case o.Reason == "invalid task ancestry":
				fix = reparent
			default:
				fix = fmt.Sprintf(`%s: write its complete size from the task's actual work (bd update %s %s)`, o.Reason, b.ID, sizeDeclaration)
			}
		}
		lines = append(lines, b.name()+": "+fix)
	}
	if len(lines) == 0 {
		return nil
	}
	return fmt.Errorf("these beads are marked sp:needs-design and the run cannot settle them from their own data. Nothing else in the run can repair them without a person, so fix each one before returning, whether or not your change touched it:\n%s", strings.Join(lines, "\n"))
}
