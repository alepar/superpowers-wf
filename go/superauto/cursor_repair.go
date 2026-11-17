package superauto

import (
	"fmt"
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
		byID := map[string]gateBead{}
		for _, row := range tree.Beads {
			byID[row.ID] = row
		}
		seen := map[string]bool{id: true}
		for parent := b.Parent; parent != tree.Root; {
			p, ok := byID[parent]
			if !ok || seen[parent] {
				o.Reason = "invalid task ancestry"
				return o
			}
			seen[parent] = true
			parent = p.Parent
		}
		verdict, why := classifyTaskSize(*b.Size, limits)
		o.Hold, o.Promote = false, verdict == promoPromote
		o.Reason = "size requires " + string(verdict) + " (" + string(why) + ")"
		return o
	}
	return o
}

// A person's freeze overrides decomposition, not the declaration itself.
func frozenCursorCorrection(o cursorCorrection, frozen bool) cursorCorrection {
	if frozen && !o.Hold {
		o.Promote = false
		o.Reason = "scope frozen: retain task and remove pending marker"
	}
	return o
}

func wireCursorRecovery[S any](d *wf.Def, cursor *wf.Compute[S, localDesignSelection], read wf.Observation[shell.Result], limitsOf func(wf.Ctx) (leafSizeLimits, error), frozen func(wf.Ctx) bool, stop wf.State) wf.State {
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
	gated := graphGateState[CursorRepairGated, CursorGateRepair](d, "{epicId}", cursor, hold)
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

// Coverage writers must resolve pending task markers before descent. Refusal
// leaves the agent in its write step and gives the same deterministic correction.
func cursorWriterCheck[O any](limitsOf func(wf.Ctx) (leafSizeLimits, error), frozen func(wf.Ctx) bool, example O) wf.Check[O] {
	obs := gateTreeObs("{epicId}")
	return wf.Checkf("cursor-eligibility", func(_ O, c wf.Ctx) error {
		tree, err := readGateTree(c, obs)
		if err != nil {
			return err
		}
		limits, err := limitsOf(c)
		if err != nil {
			return err
		}
		for _, b := range tree.Beads {
			if !b.open() || b.epic() || !containsLabel(b.Labels, "sp:needs-design") {
				continue
			}
			correction := frozenCursorCorrection(correctCursorTask(tree, b.ID, limits), frozen(c))
			action := "remove sp:needs-design; retain leaf task"
			if correction.Promote {
				action = "apply computed promotion to epic; retain sp:needs-design"
			}
			if correction.Hold {
				action = "repair declaration/ancestry before returning: " + correction.Reason
			}
			return fmt.Errorf("cursor eligibility: %s is a non-epic marked for design; %s", b.ID, action)
		}
		return nil
	}).Observes(obs).
		Accepts(example, wf.ExampleObserved(obs, shell.Result{Stdout: `{"root":"r","tree":[]}`})).
		Refuses(example, "cursor eligibility: t is a non-epic marked for design; repair declaration/ancestry before returning: missing sp_size declaration", wf.ExampleObserved(obs, shell.Result{Stdout: `{"root":"r","tree":[{"id":"t","parent":"r","issue_type":"task","status":"open","labels":["sp:needs-design"]}]}`}))
}
