---
name: super-code
description: Use when running the ready tasks of an existing beads (`bd`) epic through this repo's installed `.superpowers/bin/super` workflow binary (entry supercode), implementing, reviewing and integrating each. Not for an idea with no epic yet (super-auto or super-design) or for reviewing a change (super-roast). The run is unattended development in this repo and its worktrees. It runs the engine's printed super commands, bd, git on the run branch and the project's build and tests, one plain command per line. It merges into the base branch or pushes only when the person chooses that at the finish step.
---

# super-code (workflow binary)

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

## When to use
- A beads epic with child tasks exists and should be implemented end to end.
- Not when there is only an idea: use super-auto (design and code) or
  super-design (design only).
- Not to review a change: use super-roast.

## Start
Run from the repo root:

    .superpowers/bin/super run supercode --state-dir .superpowers/state/supercode \
      --workspace . --param epic=<epic id> --param suite-command='<test command>'

The slug (from the epic id), run tag, base (the current branch) and tools are derived. If another seat handed you this task through herdr-threads (a handoff message carrying the task), also pass `--param coordinator=<seat> --param coordinatorSource='handoff from <seat>'` with that sender's seat, so the finished branch goes to that seat for merging; an ordinary greeting or chat supplies none, so otherwise pass neither.

Also set `--param build-command='<build command>'` (for example `go build ./...`). It is optional
but recommended: the integration branch is then built after every merge, a red merge is reset and
rebased once, and a second red goes to a blocker. Unset, the build is not checked and the report's
Gates row says so. A root epic's `sp_smoke` command (set by super-design) runs before finish too.

## Options
- `--param k=v` overrides a default. To continue in the worktree a super-design run left, add `--param slug=<that slug>`. `.superpowers/bin/super run --help supercode` lists each param with its default and source.
- A fix-loop depth the person names: `--param depth=quick|standard|deep|<N cycles, 0-20>`.
- Models the person names ("sonnet for everything", "opus for review"): `.superpowers/bin/super models supercode` prints the run flag, its keys, the steps each tier runs and the steps that keep their own effort. Map their words to keys; before starting, state the map back quoting, for each changed tier, the steps that output lists under it, and get their confirmation when that is broader than their words or names a tier this entry does not use.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both roasts on.
- The binary resolves prompts and scripts; old `skillsRoot` params do not select them.
- For missing or alternate assets, pass `--assets <abs path to skills/>` on run,
  `resume --adopt`, and later run-driving commands; emitted commands carry it.
- After rebuilding the binary, re-run `super install --into .` so the repo holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/supercode` and
follow the bootstrap it prints, exactly. If you run fewer children at once than your harness allows (a cap in your instructions, a provider's concurrency limit), add `--children <k>` to every `next` of the loop, `k` the lowest such cap: `next` then offers at most `k` less your running children and blocks until one finishes. In the final report, the ended totals count units, not tasks: a task is integrated only if run.md's `codeBuckets` `completed` lists it; report the rest as escalated, parked, pendingRetry or never offered. When the run ends, the ended line is followed by `handback:`, `records:` and `report:` lines: the handback (`handback.md` in the run's `records/` directory) is your final report to the person; relay it whole, ending with its `records:` and `report:` lines. The workflow decides when a phase is over, not you: a roast that has not converged, a design that still has findings or a slow or costly round never ends the run. Keep running `next` and doing what it prints until it prints the ended line; at its own caps the workflow carries on with what is still open recorded as not ready. While `next` has units handed out to you, starting their children is the next thing to do: do not write a report or end your turn in their place.

## Harness notes
- The engine finds each child's session, agent id and transcript itself, from its claim token.
  Never pass `--session`, `--agent` or `--transcript`; a child adds `--usage` to its done only as its prompt says.
- Spawn each child with the `Agent(...)` call `next` prints, unchanged. Its `subagent_type: general-purpose` is the `agentType` the instruction names. On Codex there is none.
- On Codex, an unattended run's coordinator runs with `approval_policy = "never"` in the `workspace-write` sandbox: children inherit both and cannot be set apart, and a child's approval prompt never reaches the coordinator, so it would hang the run, while a write outside the roots fails visibly. The roots must cover every routine write target (worktrees, state dir, git's common and worktree dirs, the bd store, the Go caches, TMPDIR); `super run`'s `write-roots` preflight refuses a layout it cannot write. See using-superpowers/references/codex-tools.md, "Approval and sandbox in unattended runs".

## Resume
After an interruption, a new session or a crash, run the same `next` command again and follow the
bootstrap. Never start a different run in a state dir that already has one; an ended run's `resume`
line (in its ended instruction) starts its successor, which carries the ended run's records over.

## Where state lives
- Status: `.superpowers/bin/super wf status --state-dir .superpowers/state/supercode` (`--json`: JSON).
- Journal and run state: `.superpowers/state/supercode/runs/<run id>/`.
- The work: `.worktrees/super-auto/<slug>` on branch `super-auto/<slug>`.
- run.md and the reports: the run's `records/` directory beside its journal, outside the worktree.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad.
- The spec: `docs/superpowers/specs/<slug>/` in that worktree.

### Recording a task coverage decision

When a supervisor or coordinator settles how a task should proceed with a specific guarantee
still unmet, append one standalone line to the task bead's description and preserve its existing
text. Use a baseline ID or a stable decision ID, cite the decision or evidence, and state the
exact trigger, the behavior left unmet, and the guarantees that still apply.

```text
coverage-decision: {"id":"B12","authority":"supervisor decision on task .15 after the terminal probe","condition":"Windows native TTY with a blocking read","behavior":"synchronous cancellation remains unmet","guarantees":"preserve input and surface read errors"}
```

The workflow reads these notes from tasks in the epic, including closed tasks. It gives them task
provenance and records them as known unmet coverage. Exact matches go in review notes or evidence
and stay visible in readiness. Any authorized exception follows the reserved person decision in
amendment review. Use ordinary comments for implementation directions and the typed
`coverageDisposition` reply for a Triage RESOLVE decision.
