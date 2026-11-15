---
name: super-roast
description: Use when running an adversarial review of a design doc, or of a branch or commit range, through this repo's installed `.superpowers/bin/super` workflow binary (entry superroast). Not for prose-style review or for explaining what code does.
---

# super-roast (workflow binary)

The workflow is the binary `.superpowers/bin/super`: it holds every step, prompt
path and check. This skill only starts a run and follows `next` until the run
finishes.

## When to use
- A design doc should get an adversarial multi-lane review (`mode=design`).
- A change, a branch or `<base>..<head>`, should be roasted before merge (`mode=pr`).
- Not for prose-style review and not to explain code.

## Start
Run from the repo root, with one of:

    .superpowers/bin/super run superroast --state-dir .superpowers/state/superroast \
      --workspace . --param mode=design --param target=<doc path>

    .superpowers/bin/super run superroast --state-dir .superpowers/state/superroast \
      --workspace . --param mode=pr --param target=<base>..<head>

For `mode=pr` a bare branch as target is diffed against base (default: the
current branch).

Add `--param profile=<text>` to state the environment profile the findings are
judged against (for example "internal single-operator tool"). Unset, the
reporter infers one; the report header shows `profile (assumed): <profile>`
followed by `(supplied)` or `(inferred)`.

## Options
- `--param k=v` overrides a default. `.superpowers/bin/super run --help superroast`
  lists each param with its default and source.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both
  roasts on.
- If the binary says skillsRoot is required (it was built with `-trimpath`, or
  the checkout moved), add `--param skillsRoot=<abs path to skills/>`.
- After rebuilding the binary, re-run `super install --into .` so the repo
  holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/superroast` and
follow the bootstrap it prints, exactly.

## Claude Code notes
Where the printed bootstrap asks for a session, agent or transcript on Claude Code:
- The coordinator's session id is `$CLAUDE_CODE_SESSION_ID`, never read from hook context.
- The child's agent id and transcript come from the Agent tool's result. The `--transcript`
  value is the realpath of that result's `output_file`.
- Dispatch every child with `subagent_type: general-purpose`; this is the `agentType` an
  instruction names. On Codex there is none.

## Resume
After an interruption, a new session or a crash, run the same `next` command
again and follow the bootstrap. Never start a different run in a state dir
that already has one; an ended run's `resume` line (in its ended instruction)
starts its successor, which carries the ended run's records over.

## Status
`.superpowers/bin/super wf status --state-dir .superpowers/state/superroast`
(add `--json` for machine-readable output).

## Where state lives
- Journal and run state: `.superpowers/state/superroast/runs/<run id>/`.
- The roast runs in the workspace itself; the report is
  `<slug>-roast-<mode>-1.md` in the run's records directory.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad.
