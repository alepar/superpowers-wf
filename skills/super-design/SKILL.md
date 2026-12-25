---
name: super-design
description: Use when running a goal through this repo's installed `.superpowers/bin/super` workflow binary (entry superdesign) to a spec, an adversarial design roast (with per-finding judge panels), and a structured `DesignPlan` task DAG in `run.db`, stopping before code. Not for implementing (super-code, super-auto) or reviewing an existing doc (super-roast). Live run state lives in SQLite `run.db`; `bd` is edge-only (reading an invoker's input issue and marking finish artifacts when configured). The run is unattended design in this repo and its worktree, and never pushes or touches the base branch.
---

# super-design (workflow binary)

## What this run does
An unattended design run in this repo and its own worktree. The binary `.superpowers/bin/super`
holds every step; follow its `next`, which blocks for minutes while units work (that is normal: do
not write wait loops). Every command is one plain line, exactly as printed: a cd to the run root,
then the command; no loops, no $(...) or variable expansion, no bash -c. Live design state (spec
revisions, per-finding roast judge panels via `wf.SpawnGraph`, and the resulting `DesignPlan` task
DAG) lives in SQLite `run.db`; `bd` is edge-only and never mutated by mid-run agent units. Units,
started with the harness's own sub-agent tool, run the `wf prompt`, `validate`, `done` and `failed`
lines their prompts print and git in the run's branch and worktree (status, diff, add, commit).
The run never pushes, merges into the base branch, touches files outside the repo and its worktree,
changes permissions or settings, or starts other agent CLIs except through the `spawn` command
`next` prints.

## When to use
- An idea needs a written specification, an adversarial design roast, and a structured
  `DesignPlan` task DAG, and code should wait.
- Not to build the result: use super-auto (design and code) or, once the plan/epic
  exists, super-code.
- Not to review an existing doc: use super-roast.

## Start
Run from the repo root. The goal is inline text or `@<path>` to a file:

    .superpowers/bin/super run superdesign --state-dir .superpowers/state/superdesign \
      --workspace . --param goal=@<idea file>

The slug (from the goal), run tag, base (the current branch) and tools are derived. If another seat handed you this task through herdr-threads (a handoff message carrying the task), also pass `--param coordinator=<seat> --param coordinatorSource='handoff from <seat>'` with that sender's seat, so the run records that seat as the project coordinator; an ordinary greeting or chat supplies none, so otherwise pass neither.

## Options
- `--param k=v` overrides a default. `.superpowers/bin/super run --help superdesign` lists each param with its default and source.
- `--param design-mode=autonomous|interactive` (default `autonomous`; `interactive` pauses at `DesignGate` for approve/revise/abort). `--param design-roast=off|quick|standard|deep` (default `standard`: 1 round, full lenses, 1-judge `ground` + `DesignStepBack`; `quick`: 1 round, full lenses + dedupe only, no judges or `DesignStepBack`; `deep`: max 2 rounds, 3-judge panel, `DesignStepBack` each round, round-2 delta spec diff); `--param depth=quick|standard|deep` sets unset roast depth.
- `--param min-severity=blocking|should-fix|nit` (default `should-fix`). `--param judge-cap=<1..100>` (default `100`). `--param nfr='<text or @path>'` sets NFRs for design and roast severity.
- Models the person names ("sonnet for everything", "opus for review"): `.superpowers/bin/super models superdesign` prints the run flag, its keys, the steps each tier runs and the steps that keep their own effort. Map their words to keys; before starting, state the map back quoting, for each changed tier, the steps that output lists under it, and get their confirmation when that is broader than their words or names a tier this entry does not use.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both roasts on; `"scouts": "both"` also runs every roast's scouts on the other model family, through the `spawn` command `next` prints (see super-roast).
- The binary resolves prompts and scripts; old `skillsRoot` params do not select them.
- For missing or alternate assets, pass `--assets <abs path to skills/>` on run, `resume --adopt`, and later run-driving commands. Emitted commands carry it.
- After rebuilding the binary, re-run `super install --into .` so the repo holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/superdesign` and
follow the bootstrap it prints, exactly. If you run fewer children at once than your harness allows (a cap in your instructions, a provider's concurrency limit), add `--children <k>` to every `next` of the loop, `k` the lowest such cap: `next` then offers at most `k` less your running children and blocks until one finishes. The workflow decides when a phase is over, not you: a roast that has not converged, a design that still has findings or a slow or costly round never ends the run. Keep running `next` and doing what it prints; at its own caps the workflow carries on with what is still open recorded as not ready. While `next` has units handed out to you, starting their children is the next thing to do: do not write a report or end your turn in their place.

Ask for help only when `wf next` explicitly requires a person for a gate, manual verification, or a retry-or-stop halt.
Relay the request and any choices, wait for their reply even in an unattended run, then follow the printed instructions with their response. Never answer a question meant for a person yourself.
Settle verification assigned to you. Route a finding's tradeoff, a reviewer's “needs a decision,” or a report's open question through finding handling. Keep driving and start any offered children.

## Claude Code notes
- The engine finds each child's session, agent ID and transcript from its claim token. Never pass `--session`, `--agent` or `--transcript`. A child adds `--usage` to done only as its prompt says.
- Spawn each child with the `Agent(...)` call `next` prints, unchanged. Its `subagent_type:
  general-purpose` is the `agentType` the instruction names. On Codex there is none.

## Resume
After an interruption, a new session or a crash, run the same `next` command and follow its bootstrap. Never start a different run in an occupied state dir. For an ended run, use its printed `resume` line to start a successor and carry over its records.

## Where state lives
- Status: `.superpowers/bin/super wf status --state-dir .superpowers/state/superdesign` (`--json`: JSON).
- Live run state & journal (`run.db`): `.superpowers/state/superdesign/runs/<run id>/`.
- The design: `.worktrees/super-auto/<slug>` on branch `super-auto/<slug>`.
- Spec: `docs/superpowers/specs/<slug>/` in that worktree. Roast reports, the structured
  `DesignPlan` task DAG, and run.md live in `run.db` / the run's `records/` directory beside
  its journal.
- Keep coordinator helpers and notes in `{records}/coordinator/` (the run's `records/` directory) so they survive a compaction or a new session.
