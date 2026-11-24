package superauto

import (
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type trackerBaseline struct {
	Tasks        map[string][]string `json:"tasks,omitempty"`
	Prints       map[string]string   `json:"prints,omitempty"`
	Facts        map[string]string   `json:"facts,omitempty"`
	Protected    map[string]string   `json:"protected,omitempty"`
	Descriptions map[string]string   `json:"descriptions,omitempty"`
	Proposal     bool                `json:"proposal,omitempty"`
}

func trackerBaselineOf[S any](d *wf.Def, root func(wf.Ctx) string, template string) *wf.Compute[S, trackerBaseline] {
	return wf.NewCompute[S](d, func(c wf.Ctx) (trackerBaseline, error) {
		id := root(c)
		if id == "" {
			return trackerBaseline{}, nil
		}
		tree, err := readGateTree(c, gateTreeObs(id))
		if err != nil {
			return trackerBaseline{}, err
		}
		return snapshotTracker(tree), nil
	}).Observes(gateTreeObs(template))
}

func snapshotTracker(tree gateTree) trackerBaseline {
	result := trackerBaseline{Tasks: make(map[string][]string, len(tree.Beads))}
	for _, b := range tree.Beads {
		result.Tasks[b.ID] = slices.Clone(b.Blocks)
	}
	return result
}

func scopedTrackerBaseline(tree gateTree) trackerBaseline {
	baseline := snapshotTracker(tree)
	baseline.Prints = tree.prints()
	baseline.Facts = make(map[string]string, len(tree.Beads))
	baseline.Protected = make(map[string]string, len(tree.Beads))
	baseline.Descriptions = make(map[string]string, len(tree.Beads))
	baseline.Proposal = true
	for _, b := range tree.Beads {
		baseline.Facts[b.ID] = graphBeadWithoutDependencies(b)
		baseline.Protected[b.ID] = graphBeadFactsForTaskUpdate(b)
		baseline.Descriptions[b.ID] = scopeGraphDescription(b)
	}
	return baseline
}

func scopedTrackerBaselineOf[S any](d *wf.Def, root func(wf.Ctx) string, epic string, scope designGraphScope) *wf.Compute[S, trackerBaseline] {
	obs := gateTreeObs(epic)
	return wf.NewCompute[S](d, func(c wf.Ctx) (trackerBaseline, error) {
		if root(c) == "" && !scope.enabled(c) {
			return trackerBaseline{}, nil
		}
		tree, err := readGateTree(c, obs)
		if err != nil {
			return trackerBaseline{}, err
		}
		if scope.enabled(c) {
			return scopedTrackerBaseline(tree), nil
		}
		return snapshotTracker(tree), nil
	}).Observes(obs)
}

func trackerAdmission[O any](plan func(O) ([]WorkItem, []graphEdge),
	active func(wf.Ctx) bool, baseline func(wf.Ctx) trackerBaseline, parent func(O, wf.Ctx) string) func(O, wf.Ctx, gateTree) error {
	return func(o O, c wf.Ctx, tree gateTree) error {
		if !active(c) {
			return nil
		}
		items, edges := plan(o)
		return checkTrackerAdmission(baseline(c), tree, parent(o, c), items, edges)
	}
}

func validSeamClass(class string) bool {
	switch class {
	case "", "P", "V", "N":
		return true
	default:
		return false
	}
}

func checkTrackerAdmission(baseline trackerBaseline, tree gateTree, parent string, items []WorkItem, edges []graphEdge) error {
	var faults []string
	for _, bead := range tree.Beads {
		if bead.ID == tree.Root || !bead.open() || !bead.task() || parent != "" && bead.Parent != parent {
			continue
		}
		prior, present := baseline.Tasks[bead.ID]
		if !present {
			at := slices.IndexFunc(items, func(item WorkItem) bool { return item.ID == bead.ID })
			if at < 0 || !items[at].Obligation.complete() {
				faults = append(faults, "unadmitted task "+bead.ID)
				if bead.Status != "open" {
					faults = append(faults, "cannot close started task "+bead.ID+" automatically")
				}
			}
			if at >= 0 {
				class := items[at].SeamClass
				if class != bead.seamClass || !validSeamClass(class) {
					faults = append(faults, fmt.Sprintf("task %s: seamClass %q and sp_seam_class %q must agree on P, V or N when a seam is declared", bead.ID, class, bead.seamClass))
				}
			}
		}
		for _, producer := range bead.Blocks {
			if slices.Contains(prior, producer) {
				continue
			}
			if !slices.ContainsFunc(edges, func(edge graphEdge) bool {
				return edge.Dependent == bead.ID && edge.Blocker == producer && edge.Obligation.complete()
			}) {
				faults = append(faults, "unadmitted dependency "+bead.ID+" waits on "+producer)
			}
		}
	}
	if len(faults) > 0 {
		return fmt.Errorf("reconcile this writer's tracker changes before handing off. Remove the listed stray dependencies and close listed unstarted tasks, preserving any started task for hand-back:\n%s", strings.Join(faults, "\n"))
	}
	return nil
}

type trackerSpentAudit struct {
	Observe  wf.Observation[shell.Result]
	Active   func(wf.Ctx) bool
	Baseline func(wf.Ctx) trackerBaseline
}

func (a trackerSpentAudit) check(c wf.Ctx) error {
	if !a.Active(c) {
		return nil
	}
	tree, err := readGateTree(c, a.Observe)
	if err != nil {
		return err
	}
	return checkTrackerAdmission(a.Baseline(c), tree, "", nil, nil)
}
