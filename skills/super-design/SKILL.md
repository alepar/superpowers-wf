---
name: super-design
description: Use when running a goal through this repo's installed `.superpowers/bin/super` workflow binary (entry superdesign) to a spec, a design roast and a filed beads (`bd`) task tree, stopping before code. Not for implementing (super-code, super-auto) or reviewing an existing doc (super-roast).
---

# super-design (workflow binary)

The workflow is the binary `.superpowers/bin/super`: it holds every step, prompt
path and check. This skill only starts a run and follows `next` until the run
finishes.

## When to use
- An idea needs a written design, an adversarial design roast and a filed
  epic with its task tree, and code should wait.
- Not to build the result: use super-auto (design and code) or, once the epic
  exists, super-code.
- Not to review an existing doc: use super-roast.

## Start
Run from the repo root. The goal is inline text or `@<path>` to a file:

    .superpowers/bin/super run superdesign --state-dir .superpowers/state/superdesign \
      --workspace . --param goal=@<idea file>

The slug (from the goal), run tag, base (the current branch) and tools are
derived.

## Options
- `--param k=v` overrides a default. `.superpowers/bin/super run --help superdesign`
  lists each param with its default and source.
- A fix-loop depth the person names: `--param depth=quick|standard|deep|<N cycles>`.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both
  roasts on.
- The binary resolves prompts and scripts; old `skillsRoot` params do not select them.
- For missing or alternate assets, pass `--assets <abs path to skills/>` on run,
  `resume --adopt`, and later run-driving commands; emitted commands carry it.
- After rebuilding the binary, re-run `super install --into .` so the repo
  holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/superdesign` and
follow the bootstrap it prints, exactly.

## Claude Code notes
- The engine finds each child's session, agent id, transcript and token usage itself, from
  its claim token. Never pass `--session`, `--agent`, `--transcript` or `--usage`.
- Spawn each child with the `Agent(...)` call `next` prints, unchanged. Its
  `subagent_type: general-purpose` is the `agentType` the instruction names. On Codex there
  is none.

## Resume
After an interruption, a new session or a crash, run the same `next` command
again and follow the bootstrap. Never start a different run in a state dir
that already has one; an ended run's `resume` line (in its ended instruction)
starts its successor, which carries the ended run's records over.

## Status
`.superpowers/bin/super wf status --state-dir .superpowers/state/superdesign`
(add `--json` for machine-readable output).

## Where state lives
- Journal and run state: `.superpowers/state/superdesign/runs/<run id>/`.
- The design: `.worktrees/super-auto/<slug>` on branch `super-auto/<slug>`.
- Spec: `docs/superpowers/specs/<slug>/` in that worktree. Roast reports and
  run.md: the run's `records/` directory beside its journal. The epic id is in run.md (`epic:`) and in the run result; hand it to super-code
  with the same slug.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad.
