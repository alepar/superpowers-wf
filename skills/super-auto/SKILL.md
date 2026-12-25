---
name: super-auto
description: Use when running a feature from raw idea to finished, reviewed code through this repo's installed `.superpowers/bin/super` workflow binary (entry superauto). Not for an existing plan/epic ready to implement (super-code), design only (super-design) or review (super-roast). Live run state lives in the engine's SQLite `run.db` (with `wf.SpawnGraph` for runtime task DAGs and per-finding judge panels); `bd` is edge-only (reading an invoker's input issue and marking finish artifacts when configured). The run is unattended development in this repo and its worktrees, running the engine's printed super commands, git on the run branch and the project's build and tests, one plain command per line. It merges into the base branch or pushes only when the person chooses that at the finish step.
---

# super-auto (workflow binary)

## What this run does
This unattended run stays in this repo and its worktrees. `next` can block for minutes.
Run each line exactly as printed: a cd to the run root, then the command. No loops, $(...),
variable expansion or bash -c. Live run state (design plan, task DAG via `wf.SpawnGraph`,
integration progress, and per-finding judge panels) lives in SQLite `run.db`; `bd` is used
strictly at the edges (reading an invoker's input issue if supplied, and marking herdr-graph
artifacts at finish) — never for mid-run task tracking. Units use the harness's own subagent
tool, the printed `wf prompt`, `validate`, `done` and `failed` lines, git on the run branch
and worktrees, and the project's build and tests. The run may push or merge into the base
only if the person chooses Open PR or Merge at finish. Leave permissions, settings and other
agent CLIs alone, except the `spawn` command `next` prints.

## Done and stops
The run is done when `next` prints its ended line (exit 7). When a handback exists, that line is followed by `handback:`, `records:` and `report:` lines (see Follow next), which you relay. Until then, keep running `next` and doing what it prints; the printed steps are pre-approved, so act on them without asking. The workflow decides when a phase or the run is over, not you: a roast that has not converged, a design that still has findings, a slow or costly round or a long context never ends the run. Context is compacted as it fills and the run's state lives in its state dir, so after a compaction run `next` again. While the run is live, a summary, a progress report, an offer to continue or a list of open decisions is not a reason to end your turn. Never end your turn while units are ready: start them, then run `next` again.

Stop for a person only when `next` explicitly requires one (a gate, manual verification, a retry-or-stop halt, or the finish step's Merge or Open PR choice), or before an action the section above rules out.

## When to use
- A goal or idea should become designed, planned, implemented (via `wf.SpawnGraph` coarse task workers), adversarially roasted (with per-finding judge panels), and finished code.
- Not when a design plan or epic is already ready to implement: use super-code.
- Not for a design without code: use super-design. Not for review: use super-roast.

## Start
Run from the repo root. The goal is inline text or `@<path>` to a file:

    .superpowers/bin/super run superauto --state-dir .superpowers/state/superauto \
      --workspace . --param goal=@<idea file> --param suite-command='<test command>'

Each `--param` value in single quotes is one shell word: write every `'` inside the value as `'\''`, so the command `grep -q 'ok' log` is passed as `--param suite-command='grep -q '\''ok'\'' log'`. The slug, run tag, base (the current branch), tools and plugin and upstream repos are derived. If another seat handed you this task through herdr-threads (a handoff message carrying the task), also pass `--param coordinator=<seat> --param coordinatorSource='handoff from <seat>'` with that sender's seat, so the finished branch goes to that seat for merging; an ordinary greeting or chat supplies none, so otherwise pass neither.

Also set `--param build-command='<build command>'` (for example `go build ./...`). It is optional but recommended: the integration branch is then built after every merge, a red merge is reset and rebased once, and a second red goes to a blocker. Unset, the build is not checked and the report's Gates row says so.

## Options
- `--param k=v` overrides a default. `.superpowers/bin/super run --help superauto` lists each param with its default and source.
- `--param design-mode=autonomous|interactive` (default `autonomous`; `interactive` pauses at `DesignGate` for approve/revise/abort). `--param design-roast=off|quick|standard|deep` (default `standard`) and `--param code-roast=off|quick|standard|deep` (default `quick`) share unified depths (`quick`: 1 round, full scouts + dedupe only, no judges or step-back; `standard`: 1 round, full scouts, 1 judge + step-back; `deep`: max 2 rounds, 3-judge panel, step-back each round, round-2 diff-only); `--param product-critique=off|quick|standard|deep` (default `standard`: blinded first-time user, max 2 rounds; `quick`: 1 round human UX; `deep`: blinded user + captured artifacts; `off`: skip); `--param depth=quick|standard|deep` sets unset phases.
- `--param min-severity=blocking|should-fix|nit` (default `should-fix`). `--param judge-cap=<1..100>` (default `100`). `--param parallel=<1..64>` (default `2*CPUs`, min `4`). `--param nfr='<text or @path>'` sets NFRs for design and roast severity.
- For models the person names, run `.superpowers/bin/super models superauto` (`--json`), which lists tiers, `@<label>` tags with covered states, effort overrides, and per-harness model discovery (`agy models`, Codex `models_cache.json`, Claude aliases/`claude-*`, `pi --list-models`); `.superpowers/bin/super profiles` (`--json`) lists TOML run profiles from `~/.config/super-workflow/profiles.toml` and `.superpowers/profiles.toml` (selected via `--profile <name>`, `--profile-file <path>`, or `--no-profile` on `run`/`resume`; see `docs/profiles.example.toml`). `--model-map` is repeatable on `run`/`resume` and accepts tier keys plus ordered `@<label>=<model>`, `@<label>.effort=<effort>`, and `@<label>.harness=<harness>` rules (first match wins, e.g. `--model-map '@design=Gemini Neon (High),all=Gemini Carbon (High)'`); models are validated immediately at `run`/`resume` time against the target harness's supported list. Quote the steps or states each changed tier or `@<label>` covers before starting, and confirm if broader than requested or unused.
- `--options <file>` (JSON) overrides the option defaults: autonomous, both roasts on; `"scouts": "both"` also runs every roast's scouts on the other model family, through the `spawn` command `next` prints (see super-roast).
- The binary resolves prompts and scripts. For missing or alternate assets, pass `--assets <abs path to skills/>` on run, `resume --adopt`, and later run-driving commands. Emitted commands carry it.
- After rebuilding the binary, re-run `super install --into .` so the repo holds the new one.

## Follow next
Run `.superpowers/bin/super next --state-dir .superpowers/state/superauto` and follow its bootstrap exactly. If you run fewer children at once than your harness allows (a cap in your instructions, a provider's concurrency limit), add `--children <k>` to every `next` of the loop, `k` the lowest such cap: `next` then offers at most `k` less your running children and blocks until one finishes. While `next` has units handed out to you, start their children before anything else. At its own caps the workflow carries on with what is still open recorded as not ready. When the run emits a handback (`handback.md` in the run's `records/` directory), relay it whole as your final report to the person, ending with its `records:` and `report:` lines.

When `next` requires a person, relay the request and any choices and wait for their reply, even in an unattended run, then follow the printed instructions with their response. The gate exists for their decision, so do not answer it yourself.
Settle verification assigned to you. Route a finding's tradeoff, a reviewer's “needs a decision,” or a report's open question through finding handling.

## Harness notes
- The engine finds each child's session, agent ID and transcript from its claim token. Never pass `--session`, `--agent` or `--transcript`. A child adds `--usage` to done only as its prompt says.
- Spawn each child with the `Agent(...)` call `next` prints, unchanged. Its `subagent_type: general-purpose` is the `agentType` the instruction names. On Codex there is none.
- On Codex, an unattended run's coordinator runs with `approval_policy = "never"` in the `workspace-write` sandbox: children inherit both and cannot be set apart, and a child's approval prompt never reaches the coordinator, so it would hang the run, while a write outside the roots fails visibly. The roots must cover every routine write target (worktrees, state dir, git's common and worktree dirs, the bd store, the Go caches, TMPDIR); `super run`'s `write-roots` preflight refuses a layout it cannot write. See using-superpowers/references/codex-tools.md, "Approval and sandbox in unattended runs".

## Resume
After an interruption, a new session or a crash, run the same `next` command and follow its bootstrap. Never start a different run in an occupied state dir. For an ended run, use its printed `resume` line to start a successor and carry over its records.

## Where state lives
- Status & usage: `.superpowers/bin/super wf status --state-dir .superpowers/state/superauto` (`--json`), `.superpowers/bin/super wf usage --run-id <id> [--json]` (token/cost by label).
- Headless: `.superpowers/bin/super run superauto --headless ...`, monitor with `super wf tail`, or drive with `super wf drive`.
- Live run state & journal (`run.db`): `.superpowers/state/superauto/runs/<run id>/`.
- The work: `.worktrees/super-auto/<slug>` on branch `super-auto/<slug>`.
- `report.md`, `handback.md`, `assessment.json`, and `roast-*.md`: the run's `records/` directory beside its journal, outside the worktree.
- The coordinator keeps its helpers and notes in `{records}/coordinator/` (the run's `records/` directory), never in a harness scratchpad.
- The spec: `docs/superpowers/specs/<slug>/` in that worktree.
