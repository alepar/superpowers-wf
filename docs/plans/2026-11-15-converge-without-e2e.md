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

## B. Simulated runs with hostile agents (wftest)

B1. **A fuzz driver.** For each agent state, the Sim draws results from the state's output schema:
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

## Rule for fixes from here

A fix for a run defect lands with the lint or the seed that would have found it. A fix that adds a
check also adds its repair route (A2 enforces it). If neither a lint nor a seed can express the
defect, say so in the commit: that is a defect about model behaviour, and the fix belongs in the
protocol or the prompt, not in another gate.

## Order and size

A (small, mostly graph walks the lint already does), then B, then C and D. About one session.

## Done means

- The three lints run on superauto and its current violations are fixed or marked.
- The fuzz driver reproduces rung 3's stop and 2b's loop from seeds on the commits that had them.
- A flash smoke run is part of main's landing checklist.
