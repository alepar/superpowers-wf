# Plan: a mid-size reference workflow, proven on a cheap model (2026-11-15)

Owner: main coordinator, prj/super-workflow. Design: vision tab. User ruling (2026-11-15, vision
pane): "ok".

Why: the ladder went from a 4-unit review workflow to super-auto's roughly 200 states. Framework
defects and super-auto defects arrive mixed, and there is no example a workflow author can read.

Repo: engine (`docs/proposals/go-api/examples/feature/`), no client code and no tracker.

## The workflow: `feature`

Input: a goal and a suite command, in a git repo. About 15 states, every engine concept a real
workflow needs, nothing else:

1. `Design` (agent): a short spec and a task list as typed JSON (id, title, files, acceptance).
2. `DesignReview` (agent, fresh context): verdict enum `ok | revise` with reasons. `revise` loops
   to `Design`, cap 2, then proceeds with the open reasons recorded as `Degraded`.
3. `Tasks` (Map over the task list, each child in its own worktree):
   `Implement` (agent) -> `Check` (command: build and the task's tests) -> `Review` (agent, fresh
   context, enum `ok | fix`) -> back to `Implement` on `fix`, cap 2 -> `Merge` (effect under a
   lock, with the build check).
4. `Suite` (command: the suite). Red -> `Fix` (agent) -> `Suite`, cap 2.
5. `Report` (compute): what was built, the verdict, the `Degraded` list.
6. A human gate at the end for the merge to base, as in super-auto.

It uses: typed results and enums, artifacts by engine-allocated path, a Map with a join, a lock,
loops with caps, definition-level failure routes and default retry, a gate, a successor run.

## What it must prove

- It is lint-clean under the soundness lints and passes the fuzz driver (converge plan A, B). It
  is the first definition those run on.
- It completes unattended on Hermes with DeepSeek flash on a small fixture (the tinycalc repo),
  three runs out of three, each under $1 and 30 minutes, with a "ready" verdict a human agrees
  with. Then once each on Claude and Codex.
- The definition is under 400 lines and reads top to bottom. It replaces the README tutorial's
  example.

## What it tells us

- A defect that shows here is the framework's. One that shows only in super-auto is super-auto's.
- If flash can't finish this, no amount of super-auto work will make it finish that. If it can,
  each super-auto feature beyond this (nested design, roast panels, the findings ledger) has to
  justify its states against it.

## Order and size

Write it and its sim tests, then the flash runs, then Claude and Codex. About one session, after
the fuzz driver exists.
