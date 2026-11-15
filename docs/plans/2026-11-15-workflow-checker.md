# Plan: the workflow checker - five layers on what we already have (2026-11-15)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence: super-workflow `docs/research/workflow-checker/REPORT.md` (deep mode, 79 sources, four
dossiers), and this week's runs. User ruling (2026-11-15, vision pane): "layers lgtm", with two
conditions: it must fit what exists today (the fuzz driver and the rest), and once built it is
applied to the current work.

Repos: engine (all layers), client (corpora, examples, CI wiring).

## Principle

One command, `wf check <definition>`, runs every layer that needs no model and is part of
`go test` for each definition. One more, `wf dev fanout`, spends model tokens. Nothing here is a
new framework: each layer extends a piece that is already landed or in review.

| Layer | Built today | This plan adds |
|---|---|---|
| 1 Soundness | `Def.Lint`: no stop without a gate, every refusal repairable, every cycle bounded; `LintExec` | dead states; the shortest path to each violation in the message |
| 2 Simulation | wftest Sim; the randomized driver with known-good corpora, fixture-gap, coverage assertion | a liveness phase; outcome-class switches per seed; per-edge reachability; corpora harvested from journals |
| 3 Check calibration | nothing | examples on every check; `Calibrate` |
| 4 Recordings | `dev replay` (passes, does not pass, inconclusive); `resume --adopt` | prompt hash on every recorded result; prompts and scripts in the definition hash (converge E5.1) |
| 5 State-fork fan-out | `dev rewind`, adopt | relocatable runs (E5.2); world snapshots; `dev fanout` |

## 1. Soundness (engine lint; small)

- A state no path reaches from the entry is an error.
- Each violation prints the shortest path from the entry to it, as state names and edge labels.

## 2. Simulation (engine wftest, client corpora)

2a. **Liveness phase.** Each seed runs in two phases. Phase one is today's: mixed known-good and
random results, failures and unavailable effects. Phase two starts at a random step: from there
every agent state returns a known-good result and every effect succeeds, and the run must reach
success or a human gate within a step bound (default: three times the longest good path). A run
that does not is a failure with the seed and the minimal script. A refusal with no repair route
and a loop with no measure both fail here.

2b. **Outcome-class switches.** Per seed, each (state, outcome class) pair is on or off with
probability one half: this agent always refuses, that effect is always unavailable. The switches
are printed with a failing seed.

2c. **Per-edge reachability.** The coverage assertion becomes one "sometimes" per edge. Across the
suite's seeds every edge is taken at least once, or it is listed as never reached. An edge marked
`unreachable-by-design` with a reason is exempt, and lint counts those.

2d. **Harvest.** `wf dev harvest <run> --into <corpus dir>` writes each accepted agent result of a
kept run as a corpus entry for its state (with the prompt hash of layer 4). Hand-built corpus
entries stop being the normal path.

## 3. Check calibration (engine wftest, client examples; new)

3a. **Every check carries examples.** A check or validator declares at least one result it must
accept and one it must refuse, with the refusal it should print (`check.Accepts(...)`,
`check.Refuses(..., "missing row g2")`). A check with no examples is a lint error. The refusing
example is the statement of what the check is for.

3b. **`Calibrate`.** For each agent state it runs the state's decode and checks over:
- every corpus entry for that state: all must be accepted. A refused known-good result is a defect
  in the check, reported with the refusal text. (Rung 4b's two validators fail here.)
- structure-preserving rewrites of each entry (key order, row order, whitespace, equivalent ids):
  all must be accepted;
- each declared refusing example, and one-field mutations of each entry (drop a required row,
  empty a required field, a value outside its enum): the declared ones must be refused; a mutation
  that is accepted is listed as "not checked", for the author to decide.
Since a check may refuse only on typed fields and engine-run commands (the rule after rung 4b),
rewrites and mutations are over typed fields and need no model.

## 4. Recordings keyed by prompt hash (engine)

- The journal's prompt-fetch record carries the hash of the rendered prompt body; a result
  inherits it. Corpus entries carry it too.
- `dev replay` and `Calibrate` mark a recorded result `stale` when the new definition renders a
  different prompt for that unit. Stale results are still fed, and the report counts them, so a
  prompt change shows exactly which recordings it invalidates.
- Converge E5.1 (prompts and scripts loaded by the binary and covered by the definition hash) is
  the other half and is already queued.
- Replay never passes or fails a run on "same path as recorded". It reports divergence.

## 5. State-fork fan-out (engine, e2e)

5a. **Prerequisites.** Relocatable runs (converge E5.2). **World snapshots:** at each transition
whose effects changed the world, the engine records a snapshot reference: the commit of each run
worktree (committing work-in-progress to a snapshot ref, never the run branch) and a copy of the
tracker's files. `dev rewind` restores from them, which also lifts today's "refused past a tracker
write" limit for runs that have snapshots.

5b. **`wf dev fanout <golden run> --out <dir> [--states distinct|all|<list>]`.** For each chosen
state instance it forks the run at the point that unit was offered, into its own directory with
the world restored, and adopts the current definition. Each fork is driven by a real coordinator
and child for that one unit, then stopped (`next --until-unit <name>`). All forks run in parallel
up to the harness's limit. Per fork it records: done, refused (with the texts), ended without
done, stalled; time; tokens; and the same for the coordinator (calls made, child verbs attempted).

5c. **Reading it.** The output is a table of states with their outcome. It is a defect detector:
a state that refuses, stalls or is misread is a finding. It is not an estimate that the workflow
passes, and the report says so at the top. A full run remains the acceptance test.

5d. **Seeds.** Default `distinct`: one fork per distinct state of the golden run, the latest
instance of each. e2e runs it on Hermes with DeepSeek flash from a clean home.

## Applying it to the current work

In this order, as each piece lands:
1. **Reference workflow** (`examples/feature`): examples on its checks, `wf check` green, harvest
   from the kept rung 4 runs, then the three-goal flash rerun. It is the first user of every layer.
2. **super-auto and its parts:** harvest corpora from the kept runs (the rewound Hermes run that
   reached Finish, the Codex phase 2 run, the Claude runs); add examples to every check; `wf check`
   in the client's `go test`. Expect a first batch of findings; triage them into the existing
   plans, do not start a new one per finding.
3. **From then on:** a definition change lands only with `wf check` green. A run defect is first
   reproduced by `dev replay`, fixed, then confirmed by replay and, for model-behaviour defects, by
   a fan-out of the affected states. A full flash run is the smoke test for a landing, and strong
   model runs come after it. The rule for fixes in the converge plan stands.
4. **New workflows:** the tutorial's loop becomes lint, simulate, calibrate, one golden run on a
   cheap model, fan out, then a strong-model run.

## Order, owners and size

1. Layer 3 (wf-sim-driver): about half a session. First, because it is new and it is the class
   that cost most recently.
2. Layer 2 additions (wf-sim-driver): half a session.
3. Layer 1 additions (wf-graph-soundness): small.
4. Layer 4 with E5.1 (wf-harness-resume): about one session with E5.
5. Layer 5 (wf-harness-resume for snapshots and fanout; e2e for the first runs): about one session
   after E5.2.
`wf check` is assembled as layers land; it starts as lint plus the driver.

## Done means

- `wf check` runs layers 1-4 on `examples/feature` and on each super-* entry in the client's
  `go test`, green, with every check carrying examples and every edge reached or marked.
- Calibrate, run against the rung 4b definition, reports both validators that refused correct
  work; the liveness phase, run with the gate repair route removed, fails.
- A fan-out of the rewound Hermes run's distinct states completes on flash in parallel, and its
  table matches what the full run showed for the states it covers. e2e reports its cost.
