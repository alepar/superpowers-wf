package superauto

// The same filed task is sound when it owns its boundary and unsound when it
// consumes that boundary without a producer. These are observation examples,
// not replacements for a run's tracker state.
const graphCheckGoodTree = `{"root":"example-root","tree":[{"id":"example-root","title":"root","issue_type":"epic"},{"id":"example-task","title":"worker","issue_type":"task","parent":"example-root","metadata":{"sp_owns":["Worker"]}}]}`
const graphCheckBadTree = `{"root":"example-root","tree":[{"id":"example-root","title":"root","issue_type":"epic"},{"id":"example-task","title":"worker","issue_type":"task","parent":"example-root","metadata":{"sp_consumes":["Worker"]}}]}`

func admittedDecomposeExample() designPlan {
	return designPlan{EpicID: "example-root", Items: []WorkItem{{
		ID: "example-task", Title: "worker", Owns: []string{"Worker"},
		Obligation: &Obligation{
			Requirement: "the worker handles a supported request",
			Failure:     "the request has no handler without the worker",
			DirectCheck: "walked a supported request through the example plan",
		},
	}}}
}

// Keep the expected refusal literal: computing it with the gate being checked
// would make calibration agree with a broken diagnostic.
const graphCheckMissingProducer = `the graph gate refused the task tree: gate: no-producer Worker · example-task "worker"
Fix it with bd, keep each bead's metadata (sp_owns, sp_consumes, sp_replaces, sp_needs) in line with it, then resubmit.
- producer-after-consumer / missing-edge: the consumer is blocked by the producer, directly or through a chain, and the producer never waits on the consumer (turn the edge round, or move the boundary to an earlier bead);
- no-producer: give the boundary one owner bead, or drop it from sp_consumes when it already exists outside the tree;
- two-owners / seam-tests: one bead owns each file, symbol or replaced stub's tests (or a ` + "`Split file:`" + ` bead);
- dangling-dependency: block the dependent on the superseded bead's replacement (bd dep add) or remove the edge;
- no-progress: demote the epic back to a task (bd update <id> -t task --remove-label sp:needs-design) and close its copy-of-itself child (bd close); never promote a task that owns one file;
- dropped-part: a decomposed epic's children own all of its sp_owns between them: give the part to one child, or drop it from the epic's sp_owns when no child needs it;
- structural: a sweep, blocker, fix or verify-elsewhere bead is the workflow's own, never design material: demote it to a task (bd update <id> -t task --remove-label sp:needs-design) and close the children it was given (bd close);
- cycle / outside-tree: break the cycle; file every task under the root epic with the flag triple;
- environment: split the task. It keeps the criterion in the form this environment can prove (and sp_needs it meets); the rest becomes a bead labelled ` + "`verify-elsewhere`" + ` with no parent (-l verify-elsewhere -l verify-for:<root-epic-id>) that states the exact evidence still owed.
gate: no-producer Worker · example-task "worker"`
