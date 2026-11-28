# Graph pass for [ROOT_TOPIC]

## Goal

Find missing dependencies in the settled design tree so each task can start with the artifacts
it needs. This pass is read-only. Review the current tree and return the edges to add. The
workflow checks the proposal, routes it through scope grading when enabled, and applies the
accepted edges.

## Evidence

- Graph shape from `scripts/graph-shape`: [GRAPH_SHAPE_OUTPUT]
- Tracker dump: [DUMP_PATH]. Inspect current beads with `bd show` or `bd list` when the dump
  leaves a dependency unclear.
- Edge rules: [EDGE_RULES_PATH]

Trace a named artifact from the task that produces it to the task that consumes it. Use
`sp_owns` and `sp_consumes` metadata, `owns:` and `consumes:` declarations, acceptance
checks, and dependency paths as evidence. Propose an edge when the consumer needs the artifact
before it can start and has no direct or transitive wait on its producer. Use the earliest task
that actually produces the artifact. A shared file or an earlier place in the build narrative
does not establish a dependency by itself.

The graph gate checks that the additions name distinct beads in this tree and avoid cycles or
making a producer wait on its consumer. If it refuses an addition, use the named break to
correct the proposal.

## Scope and obligations

When the input has `requireObligation: true`, include an `obligation` on each addition.
Supply the accepted `requirement`, the supported `failure` without that ordering, and the
`directCheck` already tried. Identify what the consumer cannot check without the producer.
An ordering suggestion without that evidence stays outside `adds`.

When the workflow supplies a scope redirect, keep the indicated independent edges exactly as
proposed. Revise the replaced edges in line with the replacement and direct check, and omit
the deferred edges.

## Output

Return one JSON object with `applied` set to zero, `proposed` set to the number of entries
in `adds`, and `adds` containing the proposed edges. Each edge has `dependent` (consumer
bead ID), `blocker` (producer bead ID), and `artifact` (the thing the consumer needs).
Include the `obligation` object on each edge when required. When there are no additions,
return `{"applied":0,"proposed":0,"adds":[]}`.
