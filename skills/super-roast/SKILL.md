---
name: super-roast
description: Use when running an adversarial review of a design doc, or of a branch or commit range, through this repo's installed `.superpowers/bin/super` workflow binary (entry superroast). Not for prose-style review or for explaining what code does. The run is an unattended review in this repo. It runs the engine's printed super commands and read-only git, one plain command per line, and never commits or pushes.
---

# super-roast (workflow binary)

## What this run does
An unattended review run in this repo's workspace. The binary `.superpowers/bin/super` holds every
step; follow its `next`, which blocks for minutes while units work (that is normal: do not write
wait loops). Every command is one plain line, exactly as printed: a cd to the run root, then the
command; no loops, no $(...) or variable expansion, no bash -c. Live review state — parallel
parameterized scouts, dedupe, per-finding `wf.SpawnGraph` judge panels (`ground`, `reproduce`, and
`refute` tiebreak), and the reporter — lives in SQLite `run.db`; `bd` is never touched. Units,
started with the harness's own sub-agent tool, run the `wf prompt`, `validate`, `done` and `failed`
lines their prompts print, and read the target read-only (git status, diff, log, show) to return
findings. The run never commits, pushes, changes the tracker, touches files outside the repo,
changes permissions or settings, or starts other agent CLIs other than by the `spawn` command
`next` prints (`scouts` under Options).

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

For `mode=pr` a bare branch as target is diffed against base (default: the current branch).

Add `--param profile=<text>` to state the environment profile the findings are judged against (for example "internal single-operator tool"). Unset, the reporter infers one; the report header shows `profile (assumed): <profile>` followed by `(supplied)` or `(inferred)`.

## Options
- `--param k=v` overrides a default. `.superpowers/bin/super run --help superroast` lists each param with its default and source.
- `--param depth=quick|standard|deep` (default `standard`; `quick`: full lane scouts + dedupe only, skip judging; `standard`: full lane scouts + 1-judge panel; `deep`: full lane scouts + 3-judge panel). `--param min-severity=blocking|should-fix|nit` (default `should-fix`). `--param judge-cap=<1..100>` (default `100`). `--param nfr='<text or @path>'` sets NFRs for materiality and severity.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both roasts on.
- `"scouts": "both"` in it also runs each scout lane on the other model family (Claude or Codex), started by the `spawn` command `next` prints, run as printed; findings carry the families that raised them. The default `"same"` runs scouts on your harness only. A family that cannot run shows as `[other family unavailable]`; `wf status` names the fix.
- The binary resolves prompts and scripts; old `skillsRoot` params do not select them.
- For missing or alternate assets, pass `--assets <abs path to skills/>` on run, `resume --adopt`, and later run-driving commands. Emitted commands carry it.
- After rebuilding the binary, re-run `super install --into .` so the repo holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/superroast` and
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
- Status: `.superpowers/bin/super wf status --state-dir .superpowers/state/superroast` (`--json`: JSON).
- Live run state & journal (`run.db`): `.superpowers/state/superroast/runs/<run id>/`.
- The roast runs in the workspace itself; the report is `roast-<mode>-1.md` in the run's records directory.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad.
