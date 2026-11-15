---
name: super-code
description: Use when running the ready tasks of an existing beads (`bd`) epic through this repo's installed `.superpowers/bin/super` workflow binary (entry supercode), implementing, reviewing and integrating each. Not for an idea with no epic yet (super-auto or super-design) or for reviewing a change (super-roast).
---

# super-code (workflow binary)

The workflow is the binary `.superpowers/bin/super`: it holds every step, prompt
path and check. This skill only starts a run and follows `next` until the run
finishes.

## When to use
- A beads epic with child tasks exists and should be implemented end to end.
- Not when there is only an idea: use super-auto (design and code) or
  super-design (design only).
- Not to review a change: use super-roast.

## Start
Run from the repo root:

    .superpowers/bin/super run supercode --state-dir .superpowers/state/supercode \
      --workspace . --param epic=<epic id> --param suite-command='<test command>'

The slug (from the epic id), run tag, base (the current branch) and tools are
derived.

Also set `--param build-command='<build command>'` (for example `go build ./...`).
It is optional but recommended: the integration branch is then built after every
merge, a red merge is reset and rebased once, and a second red goes to a blocker.
Unset, the build is not checked and the report's Gates row says so.

## Options
- `--param k=v` overrides a default. To continue in the worktree a super-design run left, add `--param slug=<that slug>`. `.superpowers/bin/super run --help supercode`
  lists each param with its default and source.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both
  roasts on.
- If the binary says skillsRoot is required (it was built with `-trimpath`, or
  the checkout moved), add `--param skillsRoot=<abs path to skills/>`.
- After rebuilding the binary, re-run `super install --into .` so the repo
  holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/supercode` and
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
`.superpowers/bin/super wf status --state-dir .superpowers/state/supercode`
(add `--json` for machine-readable output).

## Where state lives
- Journal and run state: `.superpowers/state/supercode/runs/<run id>/`.
- The work: `.worktrees/super-auto/<slug>` on branch `super-auto/<slug>`.
- run.md and the reports: the run's `records/` directory beside its journal, outside the worktree.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad.
- The spec: `docs/superpowers/specs/<slug>/` in that worktree.
