# Plan: find workflow defects without a model run (2026-11-15)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- about 100 run defects (sw-2ku) were each found by a full end-to-end run, one blocker per path
  per run, at hours and tens of dollars each;
- hermes-ds rung 3: a gate added by the previous fix had a refusal edge straight to a stop state.
  It ended the first run that reached it. Nothing but a live run could have shown it;
- hermes-ds 2b: a decomposition loop with no progress measure ran five levels;
- the client is about 17k lines of Go and some 200 states for one workflow. The newcomer
  prototype graded writing a definition C and debugging it D+.

User question (2026-11-15, vision pane): why so much iteration, are we overfitting, what would make
it converge faster.

Repos: engine (A, B), client (C, D).

## Principle

The engine is deterministic and a definition is a typed graph, so most of what e2e has been
finding is decidable from the graph or from a simulated run. A model run should only be needed to
learn what models do, never to learn what the graph does.

## A. Soundness checks on the graph (engine lint)

A1. **Every stop has a reason a human would accept.** A terminal state that is not success is
reachable only through a human gate, an exhausted declared budget, or an edge marked
`.Terminal(reason)`. Any other path to it is a lint error naming the path. (Rung 3's
PromoGated -> DesignStopped fails this.)

A2. **Every refusal can be repaired.** For each check or gate that can refuse, the state it sends
the work back to can change what the check reads. A check with no writer upstream of its inputs on
the refusal path is a lint error.

A3. **Every loop has a measure.** A cycle in the graph declares what bounds it: a counter with a
cap expression, or a progress check that must strictly improve. A cycle with neither is a lint
error. (2b's descend had a threshold that doubled, which bounds nothing.)

## B. Simulated runs with randomized agent results (wftest)

B1. **A randomized driver.** For each agent state, the Sim draws results from the state's output schema:
valid values, each enum value, boundary sizes, and each failure class. A run is driven to its end
from a seed.

B2. **Properties checked on every seed.**
- the run ends, within a step bound;
- it ends at success, at a human gate, or with a `Degraded`/failure record that names its cause;
- no unit is left running, no artifact path has two writers, replay of the journal gives the same
  state;
- every refusal printed carries a fix line.

B3. **A failing seed is a test case.** The driver prints the seed and the shortest script that
reproduces it; that script goes in the client's tests.

## C. The client runs both in CI

`go test` for superauto runs A on each definition and B for a fixed number of seeds per definition
(a few minutes). A change to a definition does not land with a failing seed.

## D. A cheap model is the smoke test

After C is green, one super-auto run on Hermes with DeepSeek flash (about $0.20 to $2, under an
hour) on a small fixture is the first model run for every landing that changes the protocol or a
definition. Claude and Codex e2e runs follow only when that passes. A weak model reaches a
definition's failures sooner and cheaper than a strong one papers over them.

## E. Carry on from where a run died, on a fixed binary (engine)

User question (2026-11-15): can a run be resumed where it died after the binary is fixed, or
rolled back a step and resumed. Today it can't: a fixed definition has a new hash, and resume
refuses with `ErrDefChanged` unless someone hand-writes a `Migration`; an ended run can only start
a successor at fixed entry points; nothing rewinds. So every fix is checked by a new run from the
start. Rung 3's design (15 minutes) and p2r2's 17 built tasks would both have been kept.

E1. **Resume adopts a compatible definition by itself.** `wf resume --adopt` (also accepted by
`next`) compares the run's live instances with the new definition. If every live state still
exists under the same qualified name with the same result type, the engine journals `migrated`
with both hashes and carries on. If not, it refuses and lists the states that vanished or changed,
which is when a hand-written `Migration` is needed. Adoption is always explicit and always
journaled, so the report shows a run that changed binaries.

E2. **Rewind is a fork, never a truncation.** The journal is the state, so
`wf dev rewind <run> --to <seq | state-instance>` creates a successor run whose journal is the
prefix up to that point, plus a `rewound` record naming the source run and seq. The old run is
left as it was. Units after the point are simply not done yet in the fork. Common forms:
- `--to died`: the state that failed, ended the run or was running when it stopped. Its effects
  were journaled as intents and are reconciled as after a crash, so this is always allowed. It is
  the "fix the binary, carry on" case, including out of a terminal state reached by a bug;
- `--to <earlier state>`: allowed when every effect between that point and the end is keyed
  idempotent or declares an `Undo`. Otherwise the rewind is refused and names the first effect in
  the way. Git effects on the run's own branch get an engine-provided undo (the head is recorded
  at each transition; rewind resets the run branch to it). Tracker writes do not, so a rewind past
  one needs the definition to say how.

E3. **Replay a recorded run against a new definition, with no model.**
`wf dev replay <run> --def <new binary>` feeds the recorded agent results and effect results to
the new definition in the Sim until the two diverge, and prints the first difference (state,
route taken then and now). A fix is shown to pass the point of death before any model runs, and a
kept journal becomes a regression case (it joins section B's failing seeds).

E4. **The loop for a run defect** becomes: fix, `replay` the dead run to see the fix take the
other route, `rewind --to died` with `--adopt`, and let the same coordinator or a new one carry
on. A fresh run from the start is for the smoke test, not for checking a fix.

Tests: rung 3's journal replayed on the D1 fix passes PromoGated; a rewind to died out of
DesignStopped continues into the descend; a rewind past a tracker write is refused with the effect
named; an incompatible definition refuses adoption and lists the states.

E5. **Findings from the first real rewind (hermes-ds rung 3c, 2026-11-15).** Rewind to died and
adopt worked on a real run with no hand edits: the fork re-ran SweepWire on the fixed binary and
went on into the design roast. Four gaps:
- **A definition's prompts and scripts are part of the definition.** The fork carried the old
  run's `skillsRoot` parameter, so the new engine ran with the old prompts and scripts. Prompt and
  script files are loaded from the binary (embedded) or from a root the binary resolves for itself,
  they are covered by the definition hash, and no run parameter points at them. Adopt then moves a
  run to the new prompts by construction. Until then `resume --adopt` refuses a run whose asset
  root differs from the binary's unless `--assets <root>` says which to use, and journals it.
- **A run can be moved.** The journal held 109 absolute paths and the worktree links were
  absolute, so a copy of a run drives the original repo. Paths are journaled relative to the run's
  workspace and state roots, and both roots are given at each call. A copied run is then a usable
  regression case.
- **Replay says what it could not feed.** Replay stopped at a read the old journal never recorded
  and reported that the definition "does not pass" the point of death, when the live fork did. A
  read with no recorded value ends the replay as `inconclusive: new read <name>`, never as a
  failed pass; a fixture file can supply values for such reads.
- **Adopt prints what it did**: both hashes and the instances it carried, instead of exiting
  silently.

## Rule for fixes from here

A check refuses only on typed fields and on the results of commands the engine runs. No
validator reads an agent's code or prose (reference-workflow rung 4b: two such validators took a
workflow from 2 of 3 to 0 of 3 on correct code). Every refusal prints what was expected.

A fix for a run defect lands with the lint or the seed that would have found it. A fix that adds a
check also adds its repair route (A2 enforces it). If neither a lint nor a seed can express the
defect, say so in the commit: that is a defect about model behaviour, and the fix belongs in the
protocol or the prompt, not in another gate.

## Order and size

A (small, mostly graph walks the lint already does), then B, then C and D, about one session.
E1 and E2's `--to died` next (small: the fold and migration exist), then E3, then earlier-state
rewind. About one more session.

## Done means

- The three lints run on superauto and its current violations are fixed or marked.
- The driver finds rung 3's stop as a failing seed on main while that defect is still there. For
  2b's loop, a mutation test turns the no-progress rule off, the driver must find the descent, and
  with the rule back on it passes. No runs on old pins.
- A flash smoke run is part of main's landing checklist.
