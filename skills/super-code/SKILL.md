---
name: super-code
description: Use when running the task DAG of a design plan or existing beads (`bd`) epic through this repo's installed `.superpowers/bin/super` workflow binary (entry supercode), implementing, integrating, and roasting each change. Not for an idea with no design/plan yet (super-auto or super-design) or for reviewing a change (super-roast). Live run state lives in SQLite `run.db` (`wf.SpawnGraph` dispatches coarse task workers that own implement + self-test + self-review/fix, plus per-finding judge panels for PR roast); `bd` is edge-only (reading an input epic and marking finish artifacts). It merges into the base branch or pushes only when the person chooses that at the finish step.
---

# super-code (workflow binary)

## What this run does
An unattended development run in this repo and its own worktrees. The binary
`.superpowers/bin/super` holds every step; follow its `next`, which blocks for minutes while units
work (that is normal: do not write wait loops). Every command is one plain line, exactly as printed:
a cd to the run root, then the command; no loops, no $(...) or variable expansion, no bash -c.
Live task-DAG execution (`wf.SpawnGraph` coarse task workers, integration merges, and per-finding
roast panels) is tracked in SQLite `run.db`; `bd` is edge-only (reading an invoker's input epic and
marking finish artifacts) — agent units never mutate `bd` mid-run. Units, started with the
harness's own sub-agent tool, run the `wf prompt`, `validate`, `done` and `failed` lines their
prompts print, git in the run's branch and worktrees (status, diff, add, commit, rebase/fix in task
worktrees), and the project's build and tests.
Unattended, the run never pushes or merges into the base branch: it does either only when the person
chooses Merge or Open PR at the finish step. It never touches files outside the repo and its
worktrees, changes permissions or settings, or starts other agent CLIs but by the `spawn` line `next` prints.

## When to use
- A beads epic with child tasks exists and should be implemented end to end.
- Not when there is only an idea: use super-auto (design and code) or super-design (design only).
- Not to review a change: use super-roast.

## Start
Run from the repo root:

    .superpowers/bin/super run supercode --state-dir .superpowers/state/supercode \
      --workspace . --param epic=<epic id> --param suite-command='<test command>'

Each `--param` value in single quotes is one shell word: write every `'` inside the value as `'\''`, so the command `grep -q 'ok' log` is passed as `--param suite-command='grep -q '\''ok'\'' log'`. The slug (from the epic id), run tag, base (the current branch) and tools are derived. If another seat handed you this task through herdr-threads (a handoff message carrying the task), also pass `--param coordinator=<seat> --param coordinatorSource='handoff from <seat>'` with that sender's seat, so the finished branch goes to that seat for merging; an ordinary greeting or chat supplies none, so otherwise pass neither.

Also set `--param build-command='<build command>'` (for example `go build ./...`). It is optional but recommended: the integration branch is then built after every merge, a red merge is reset and rebased once, and a second red goes to a blocker. Unset, the build is not checked and the report's Gates row says so.

## Options
- `--param k=v` overrides a default. To continue in the worktree a super-design run left, add `--param slug=<that slug>`. `.superpowers/bin/super run --help supercode` lists each param with its default and source.
- `--param code-roast=off|quick|standard|deep` (default `quick`: 1 round, full scouts + dedupe only, no judges or `StepBack`; `standard`: 1 round, full scouts, 1 judge + `StepBack`; `deep`: max 2 rounds, 3-judge panel, `StepBack` each round, round-2 delta diff); `--param depth=quick|standard|deep` sets unset roast phases. `--param min-severity=blocking|should-fix|nit` (default `should-fix`). `--param judge-cap=<1..100>` (default `100`). `--param parallel=<1..64>` (default `2*CPUs`, min `4`). `--param nfr='<text or @path>'` sets NFRs.
- Models the person names ("sonnet for everything", "opus for review"): `.superpowers/bin/super models supercode` prints the run flag, its keys, the steps each tier runs and the steps that keep their own effort. Map their words to keys; before starting, state the map back quoting, for each changed tier, the steps that output lists under it, and get their confirmation when that is broader than their words or names a tier this entry does not use.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both roasts on; `"scouts": "both"` also runs every roast's scouts on the other model family, through the `spawn` command `next` prints (see super-roast).
- The binary resolves prompts and scripts; old `skillsRoot` params do not select them.
- For missing or alternate assets, pass `--assets <abs path to skills/>` on run, `resume --adopt`, and later run-driving commands. Emitted commands carry it.
- After rebuilding the binary, re-run `super install --into .` so the repo holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/supercode` and
follow the bootstrap it prints, exactly. If you run fewer children at once than your harness allows (a cap in your instructions, a provider's concurrency limit), add `--children <k>` to every `next` of the loop, `k` the lowest such cap: `next` then offers at most `k` less your running children and blocks until one finishes. In the final report, the ended totals count units, not tasks: a task is integrated only if run.md's `codeBuckets` `completed` lists it; report the rest as escalated, parked, pendingRetry or never offered. When the run ends, the ended line is followed by `handback:`, `records:` and `report:` lines: the handback (`handback.md` in the run's `records/` directory) is your final report to the person; relay it whole, ending with its `records:` and `report:` lines. The workflow decides when a phase is over, not you: a roast that has not converged, a design that still has findings or a slow or costly round never ends the run. Keep running `next` and doing what it prints; at its own caps the workflow carries on with what is still open recorded as not ready. While `next` has units handed out to you, starting their children is the next thing to do: do not write a report or end your turn in their place.

Ask for help only when `wf next` explicitly requires a person for a gate, manual verification, or a retry-or-stop halt.
Relay the request and any choices, wait for their reply even in an unattended run, then follow the printed instructions with their response. Never answer a question meant for a person yourself.
Settle verification assigned to you. Route a finding's tradeoff, a reviewer's “needs a decision,” or a report's open question through finding handling. Keep driving and start any offered children.

## Harness notes
- The engine finds each child's session, agent ID and transcript from its claim token. Never pass `--session`, `--agent` or `--transcript`. A child adds `--usage` to done only as its prompt says.
- Spawn each child with the `Agent(...)` call `next` prints, unchanged. Its `subagent_type: general-purpose` is the `agentType` the instruction names. On Codex there is none.
- On Codex, an unattended run's coordinator runs with `approval_policy = "never"` in the `workspace-write` sandbox: children inherit both and cannot be set apart, and a child's approval prompt never reaches the coordinator, so it would hang the run, while a write outside the roots fails visibly. The roots must cover every routine write target (worktrees, state dir, git's common and worktree dirs, the bd store, the Go caches, TMPDIR); `super run`'s `write-roots` preflight refuses a layout it cannot write. See using-superpowers/references/codex-tools.md, "Approval and sandbox in unattended runs".

## Resume
After an interruption, a new session or a crash, run the same `next` command and follow its bootstrap. Never start a different run in an occupied state dir. For an ended run, use its printed `resume` line to start a successor and carry over its records.

## Where state lives
- Status: `.superpowers/bin/super wf status --state-dir .superpowers/state/supercode` (`--json`: JSON).
- Live run state & journal (`run.db`): `.superpowers/state/supercode/runs/<run id>/`.
- The work: `.worktrees/super-auto/<slug>` on branch `super-auto/<slug>`.
- run.md and the reports: the run's `records/` directory beside its journal, outside the worktree.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad. See [recording a task coverage decision](task-coverage.md) for unmet guarantees.
- The spec: `docs/superpowers/specs/<slug>/` in that worktree.
