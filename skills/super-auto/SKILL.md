---
name: super-auto
description: Use when running a feature from raw idea to finished, reviewed code through this repo's installed `.superpowers/bin/super` workflow binary (entry superauto), in a repo with a beads (`bd`) tracker. Not for an epic that already has tasks (super-code), design only (super-design) or review (super-roast). The run is unattended development in this repo and its worktrees. It runs the engine's printed super commands, bd, git on the run branch and the project's build and tests, one plain command per line. It merges into the base branch or pushes only when the person chooses that at the finish step.
---

# super-auto (workflow binary)

## What this run does
An unattended development run in this repo and its own worktrees. The binary
`.superpowers/bin/super` holds every step; follow its `next`, which blocks for minutes while units
work (that is normal: do not write wait loops). Every command is one plain line, exactly as printed:
a cd to the run root, then the command; no loops, no $(...) or variable expansion, no bash -c.
Units, started with the harness's own sub-agent tool, run the `wf prompt`, `validate`, `done` and
`failed` lines their prompts print, the repo's `bd` tracker, git in the run's branch and worktrees
(status, diff, add, commit, worktree, merge into the run branch) and the project's build and tests.
Unattended, the run never pushes or merges into the base branch: it does either only when the person
chooses Merge or Open PR at the finish step. It never touches files outside the repo and its
worktrees, changes permissions or settings, or starts other agent CLIs.

## Done and stops
The run is done when `next` prints its ended line (exit 7). When a handback exists, that line is followed by `handback:`, `records:` and `report:` lines (see Follow next), which you relay. Until then, keep running `next` and doing what it prints; the printed steps are pre-approved, so act on them without asking. The workflow decides when a phase or the run is over, not you: a roast that has not converged, a design that still has findings, a slow or costly round or a long context never ends the run. Context is compacted as it fills and the run's state lives in its state dir, so after a compaction run `next` again. While the run is live, a summary, a progress report, an offer to continue or a list of open decisions is not a reason to end your turn.

Stop for a person only when `next` explicitly requires one (a gate, manual verification, a retry-or-stop halt, or the finish step's Merge or Open PR choice), or before an action the section above rules out.

## When to use
- A goal or idea should become designed, planned, implemented, reviewed and
  finished code, with a beads (`bd`) tracker initialised in the repo.
- Not when an epic with tasks already exists: use super-code.
- Not for a design without code: use super-design. Not for review: use super-roast.

## Start
Run from the repo root. The goal is inline text or `@<path>` to a file:

    .superpowers/bin/super run superauto --state-dir .superpowers/state/superauto \
      --workspace . --param goal=@<idea file> --param suite-command='<test command>'

The slug, run tag, base (the current branch), tools and plugin and upstream repos are derived. If another seat handed you this task through herdr-threads (a handoff message carrying the task), also pass `--param coordinator=<seat> --param coordinatorSource='handoff from <seat>'` with that sender's seat, so the finished branch goes to that seat for merging; an ordinary greeting or chat supplies none, so otherwise pass neither.

Also set `--param build-command='<build command>'` (for example `go build ./...`). It is optional
but recommended: the integration branch is then built after every merge, a red merge is reset and
rebased once, and a second red goes to a blocker. Unset, the build is not checked and the report's
Gates row says so. A root epic's `sp_smoke` command (set by super-design) runs before finish too.

## Options
- `--param k=v` overrides a default. `.superpowers/bin/super run --help superauto` lists each param with its default and source.
- A fix-loop depth the person names: `--param depth=quick|standard|deep|<N cycles, 0-20>`.
- Models the person names ("sonnet for everything", "opus for review"): `.superpowers/bin/super models superauto` prints the run flag, its keys, the steps each tier runs and the steps that keep their own effort. Map their words to keys; before starting, state the map back quoting, for each changed tier, the steps that output lists under it, and get their confirmation when that is broader than their words or names a tier this entry does not use.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both roasts on.
- The binary resolves prompts and scripts; old `skillsRoot` params do not select them.
- For missing or alternate assets, pass `--assets <abs path to skills/>` on run, `resume --adopt`, and later run-driving commands. Emitted commands carry it.
- After rebuilding the binary, re-run `super install --into .` so the repo holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/superauto` and
follow the bootstrap it prints, exactly. If you run fewer children at once than your harness allows (a cap in your instructions, a provider's concurrency limit), add `--children <k>` to every `next` of the loop, `k` the lowest such cap: `next` then offers at most `k` less your running children and blocks until one finishes. While `next` has units handed out to you, start their children before anything else. At its own caps the workflow carries on with what is still open recorded as not ready. When the run ends, the handback (`handback.md` in the run's `records/` directory) is your final report to the person; relay it whole, ending with its `records:` and `report:` lines.

When `next` requires a person, relay the request and any choices and wait for their reply, even in an unattended run, then follow the printed instructions with their response. The gate exists for their decision, so do not answer it yourself.
Settle verification assigned to you. Route a finding's tradeoff, a reviewer's “needs a decision,” or a report's open question through finding handling.

## Harness notes
- The engine finds each child's session, agent ID and transcript from its claim token. Never pass `--session`, `--agent` or `--transcript`. A child adds `--usage` to done only as its prompt says.
- Spawn each child with the `Agent(...)` call `next` prints, unchanged. Its `subagent_type: general-purpose` is the `agentType` the instruction names. On Codex there is none.
- On Codex, an unattended run's coordinator runs with `approval_policy = "never"` in the `workspace-write` sandbox: children inherit both and cannot be set apart, and a child's approval prompt never reaches the coordinator, so it would hang the run, while a write outside the roots fails visibly. The roots must cover every routine write target (worktrees, state dir, git's common and worktree dirs, the bd store, the Go caches, TMPDIR); `super run`'s `write-roots` preflight refuses a layout it cannot write. See using-superpowers/references/codex-tools.md, "Approval and sandbox in unattended runs".

## Resume
After an interruption, a new session or a crash, run the same `next` command and follow its bootstrap. Never start a different run in an occupied state dir. For an ended run, use its printed `resume` line to start a successor and carry over its records.

## Where state lives
- Status: `.superpowers/bin/super wf status --state-dir .superpowers/state/superauto` (`--json`: JSON).
- Journal and run state: `.superpowers/state/superauto/runs/<run id>/`.
- The work: `.worktrees/super-auto/<slug>` on branch `super-auto/<slug>`.
- run.md and the reports: the run's `records/` directory beside its journal, outside the worktree.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad.
- The spec: `docs/superpowers/specs/<slug>/` in that worktree.
