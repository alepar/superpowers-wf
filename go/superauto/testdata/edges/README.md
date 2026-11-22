# Edge inventory

One file per registered definition (`superauto.json`, `supercode.json`,
`superdesign.json`, `superroast.json`) lists every state and every outgoing
edge, the canned output that drives each edge, and which edges today's checker
worlds, replay fixtures and recorded runs already take. It is the denominator
of the manufactured-state eval corpus (e2e-fanout): one world per edge, with
the target state on offer, run for one step.

The generator and guards are in `go/superauto/edge_inventory_test.go`,
`edge_inventory_regen_test.go` and `edge_reach_test.go`. Next to each
inventory, `reach-<def>.json` ranks the edges that need a stub and holds seed
scripts (see [Reachability](#reachability)).

## Identity

An edge's `id` is the checker's coverage key, `<state path>/edge[<index>]`. The
state path comes from `wf.Inspect` and nests child definitions by name, for
example `superauto/super-design/super-roast/RoastTriage/edge[2]`. The index is
the declaration index. A child definition nested under several parents appears
once per parent path. A child built twice under one parent, such as the judge
seat of both panel sides, has one path and is listed once, as in the checker.
`hash` is the definition's `wf` hash at generation time.

## Fields

Per state: `path`, `kind` (agent, compute, command, gate, sub, map, wait,
terminal), `output` type, `child` definition, `retry` (max attempts) and
`maxVisits`.

Each state also has a `default` step, with `defaultEdge` and `defaultSource`.
This is the step a manufactured run uses when the state lies on the way to
another target. It is the step of the result edge that recorded runs take
most often (`recorded`). Ties go to the edge the checker takes, then to a
hand-read edge marked `usual` (the golden-run branch of an opaque route),
then to declaration order; a default that is not recorded is that edge's
derived step (`derived`). A state still without a default borrows the
default of the same child state in another definition, i.e. the same path
below the entry definition; `defaultSource` then reads `<source> via <that
state>`. A state has no default only when every result edge has an unknown
trigger and no other definition has a default for it. A world script for edge E is every state's default,
with E's `trigger.step` overriding the step for E's own state.

An agent state also lists its unit `outcomes` other than an accepted output.
Each outcome has a step and the edge it takes; the edge is empty when the
unit is offered again:

- `refused`: `{"op":"refuse","output":...,"refusal":"..."}`, the first
  refusal one of the state's checks declares. Without one, the output is left
  open. The unit is offered again and the attempt is spent.
- `failed`: `{"op":"fail","class":"transient","times":1}`, which is offered
  again; `class` `blocked` takes the blocked edge.
- `exhausted`: `{"op":"fail","class":"transient","times":N}` with N = Retry
  Max, which takes the retry edge.
- `stalled`: `{"op":"stall"}`, where the retry policy has a no-progress limit.

Per edge: `from`, `to`, `label`, `index`, `effects`, and the following:

- `driver` says what decides the edge:
  - `unit-result`: an agent's typed output.
  - `observation`: a compute or wait, from artifacts and observed facts.
  - `command-exit`: a command's exit code and stdout.
  - `person-gate`: a gate answer, from a person or the autonomy policy.
  - `child-exit`: a Sub or Map child's terminal, or the Map join.
  - `failure-class`: a failed attempt of that outcome class.
  - `retry-exhausted`: the retry budget ran out.
  - `budget`: the state's MaxVisits are spent.
- `tier` splits the coverage denominator:
  - `model` (A): decided by an agent or a person. These are agent result
    edges, an agent's blocked, exhausted, stalled and budget edges, and gate
    answers. They are the edges run for one step under each model.
  - `engine` (B): commands, computes, observations, child exits and joins, and
    environment faults. This includes an agent's `unavailable`, `stale` and
    `uncertain` edges, which come from reads, not from the model. No model
    is involved; `wf dev manufacture` and the checker cover these.

  `summary.tiers` counts edges, known triggers and covered edges per tier.
- `guard` is the condition in words, for example `case roast-verdict = converged`
  or `attempt fails with class blocked`.
- `trigger.status` is one of:
  - `derived`: follows from the declared case table, exits, gate answers or
    class, or from the state having a single result edge. It also covers a
    hand-read route closures (`handReadRoutes`), which cite their source. A
hand-read compute or command route gives the result the world has to
produce. For a command, that is a `settle` with exit code and stdout.
  - `recorded`: an opaque route closure that a recorded run took. The step is
    that run's output, and `reason` cites `journal@seq`.
  - `unknown`: an opaque route closure or predicate that no recording reaches.
    `trigger.source` gives the `file:line` where the label is declared.
  - `unreachable`: declared unreachable by design, with a reason: by the definition (wf's
    `Unreachable`) or by hand in `deadEdges`, which keeps the definition hash unchanged.
  - `n/a`: an inherited default edge that the engine rules inapplicable.
- `world` says what a world with real effects needs for the step, since it
  cannot be injected there:
  - `needs-stub`: a command exit, compute result or observation. The world
    has to produce it, through a real effect, `do` setup, or a stub.
  - `needs-fault-stub`: an environment fault, such as an unavailable or stale
    read, or a failing command or compute. Only a stubbed adapter produces it.
- `trigger.step` is the canned transition out of the target state, in
  wftest's step vocabulary:
  - `{"op":"submit","output":{...}}`: an agent result.
  - `{"op":"answer","value":"..."}`: a gate answer.
  - `{"op":"settle","exit":N,"stdout":"..."}`: a command result.
  - `{"op":"fail","class":"blocked","times":N}`: `times` failed attempts of
    that class. For retry exhaustion, the class is `transient` and N is Retry
    Max. For a class with backoff, N is the delays plus one.
  - `{"op":"stall"}`: attempts without progress, up to the retry policy's
    limit.
  - `{"op":"refuse","output":...}`: an output the engine refuses (in
    `outcomes`).
  - `{"op":"compute","value"|"output":...}`: the compute result the world
    must produce.
  - `{"op":"child","marker":"RoastConverged"}`: the child terminal, or `join`.
  - `{"op":"visit","times":N}`: the visits that spend the budget.

  When a retry or visit budget is not a constant, `times` is its constant
  term and `timesExpr` holds the full budget, for example
  `2 + redesignCycles.design`.

  Every step carries `state`, the qualified state path it answers. Recorded
  steps also carry `path`, the instance path in their source run, as
  evidence.

  `partial: true` means only the routing field or value is given. Take the
  rest of the output from an example or a corpus seed.
- `examples` holds up to three distinct recorded steps that took the edge,
  each with `source` (a journal path relative to its root, or a replay
  fixture) and `seq`. Outputs over 2 KiB are cited, not inlined. `outputRef`
  names the checker corpus file under `testdata/checker/` when one holds the
  output; otherwise it gives `journal@seq` with size and hash.
- `coverage`:
  - `checker`: the registered checker configuration traverses the edge.
  - `replay`: the `testdata/replay` fixtures whose records take the edge.
  - `recorded`: the number of distinct recorded journals (deduplicated by
    content) that take it.

Recorded outputs name the source run's record files in the legacy layout:
the run-records directory under `docs/` and the plan workspace under the
checkout's `.superpowers/` directory, often behind the source checkout's
absolute path. The generator rewrites both to the `{records}` template the
definitions use: `{records}/<file>`, and `{records}/sdd/<epic>-plan/...` for the
plan workspace. So the steps are usable as templates, and the files pass
`TestInventoryGuardNoLiteralRecordPaths`.

`summary` counts states and edges. The denominator is the edge count minus
unreachable and n/a edges. `summary` also counts trigger statuses, drivers
over the denominator, and covered edges by source.

Recorded transitions are matched to today's edges by state path and
declaration index when the label and target still agree, otherwise by state
path, label and target. A transition from an older definition whose label
changed since is not counted. A state name recorded before the engine's stable
state names (a generic marker's `%T` tail, such as `DrainedSnapshot·19]`) is
read as today's state with that last type argument, here
`codeSnapshotWritten[DrainedSnapshot]`.

## Reachability

`reach-<def>.json` is regenerated with the inventory. For every agent state it
finds the cheapest path from the run's start. An edge costs one stub when it
is an engine edge that no recorded run of any definition took. Edges count as
the same across definitions when their path below the entry definition, label
and target match. Agent and gate answers are canned and cost nothing. MaxVisits
budget edges need loops and are not walked. A child definition is solved once,
and a Sub exit costs what reaching its marker costs inside the child.

The cost model is a proxy. An engine edge that recorded runs never took may
still come naturally from a world that the canned answers set up. Treat the
ranking as an ordering, not a proof that a stub is needed.

- `agents`: the total, how many are reachable with no stub, how many only
  with stubs, and which are unreachable.
- `ranking`: the edges needing a stub, most useful first. `unblocks` counts
  the agent states whose cheapest path needs the edge, and `agents` lists
  them. Paths that tie on cost are broken by fewer steps, so this credits one
  cheapest path per agent state.
- `seeds` (superauto and supercode only, for now): scripts for the finish,
  final-review and root agent states, with the states that have no recorded
  example listed first. `script` is the path in order. Each entry names the
  `state` it answers and the `edge` it takes, carries `stub` and `world`, and
  has a `step`: the state's recorded default when the path takes the default
  edge, else the edge's trigger step. The step is absent when the edge's
  trigger is unknown; such an edge is always an engine stub. `targetEdges`
  lists the target's model edges, which the last step varies over.

## Keeping it current

`TestEdgeInventoryCurrent` always runs. It fails when a definition declares an
edge with no inventory entry, when an entry's label or target changed, or when
an entry names an edge that no longer exists. `TestEdgeInventoryHandReadRoutes`
fails when a hand-read route no longer names a candidate.

To regenerate, run from `go/`:

```sh
WF_EDGES_REGEN=1 \
WF_EDGES_JOURNALS=/path/to/super-workflow-e2e/runs:/path/to/super-workflow-e2e/evidence \
go test ./superauto -run '^TestEdgeInventoryRegenerate$' -count=1 -v -timeout 60m
```

- Set `WF_EDGES_JOURNALS` to a colon-separated list of `journal.jsonl[.gz]`
  files or directories containing them. Each root must supply at least one
  journal whose transitions resolve to the current inventory. A directory
  symlink supplied as a root is resolved before scanning. A file root uses its
  supplied name to determine the journal format. Identical journal copies count
  once. To regenerate without journal evidence, set `WF_EDGES_JOURNALS=none`.
- `WF_EDGES_CHECKER=0` skips the checker pass (seconds instead of minutes) and
  records no checker coverage. `WF_EDGES_CHECKER=keep` reuses the committed
  files' checker coverage, matched by edge id. Use the full run whenever a
  definition changes.
- Regeneration overwrites these files. Diff them before committing.
