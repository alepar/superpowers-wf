---
name: super-workflow
description: Use when writing or changing a Go super-workflow definition, adding a phase, diagnosing a workflow route or binding, or reviewing the tests for a definition.
---

# Author a super-workflow

Start with one executable path. Name the input, one work step, how to verify its result,
and the success and stop terminals.

1. In your `superpowers-wf` checkout, run `bash go/scripts/link-engine`. Open the linked
   engine's tour at `go/.engine/examples/tour/def.go` and its scripted paths at
   `go/.engine/examples/tour/sim_test.go`. Use that engine as the API reference.
2. Use an agent for judgment, a command for execution, a compute step for decisions from typed values
   and declared observations, and a reserved gate for a person's decision. Put engine-controlled
   writes in declared effects or commands. Agents can create their declared artifacts.
3. Script your successful and rejected results. Assert the route and terminal. Corroborate
   an agent's test claim with a receipt from execution at the relevant revision. To see a runnable
   example, use this command from the engine module.

   ```sh
   go test ./examples/tour -run '^TestTourRevisesPlanAndRepairsFailedSuite$' -count=1
   ```

4. In your `superpowers-wf` checkout, open `go/evals/tinycalc/offline_test.go`.
   `TestOfflineSuperAuto` drives the real engine with scripted responses and checks the journal and product.

## Extend one phase at a time

Keep each phase's reads, types, work, failure policy, and destinations together. Extract a child
with a clear input and outcome contract. Show all child exits at the parent call site.
For parallel work, choose join and sibling-failure policies and test a mixed result.
Open `go/superauto/finish.go` in your `superpowers-wf` checkout for a production example.

**Trace every input to a producer on every reachable path.** Include retries, re-entry, and
failed producers. If a fallback needs the original work set, freeze its IDs and have
the prompt, check, and fallback use the same set.

| Need | Current API |
| --- | --- |
| Plain unconditional edge | `step.ThenTo(next, "receipt verified")` |
| Unconditional edge with a write | `step.Then(step.To(next, "receipt recorded").With(effect))` |
| Exhaustive enum verdict | `wf.RouteValue` for the whole output. Use `RouteCases(wf.Cases(...))` with a selector for a field. |
| Bounded recovery | `wf.Attempts(n, exhaustedEdge)` includes the initial ordinary attempt. Use `wf.Retry` for a computed budget and `wf.MaxVisits` for re-entry. Give unavailable input a separate failure route from a completed false result. |

Read [Workflow recovery and verification](workflow-checks.md) when changing existing paths,
effects, or journals. It gives examples and commands for adoption, edge inventory regeneration,
hash comparison, and the separate evidence needed for graph validity and task quality.
