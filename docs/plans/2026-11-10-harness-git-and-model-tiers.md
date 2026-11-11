# Fix plan: writable .git preflight and per-harness model tiers (2026-11-10)

Owner: main coordinator, prj/super-workflow. Design: vision tab. Implementer: wf-impl, started
right away. This is sw-2ku items 12 and 13, split out because they block every Codex e2e lane. The
rest of sw-2ku follows in its own plan.

Repos and bases:
- **superpowers-wf** (this repo): main @ f5508d9d.
- **super-workflow** engine (`docs/proposals/go-api`): main @ b9c8b25.

The merge policy (AGENTS.md) applies: hand back one branch per repo, and the coordinator lands each
as one rebase-squashed commit.

Evidence: `/var/home/alepar/AleCode/super-workflow-e2e/evidence/phase1-r2/REPORT-codex-r2.md`.

## Principle

A run that cannot work on this host must refuse at `run` with the cause, before any journal exists.
A run that stops later must say why in `next` and `status`. Today both failures are silent:
- `wf next` returns `[]` with exit 0, and the cause is missing from `status`;
- a Claude model name goes out to Codex.

Two definition-wide mechanisms fix this, not per-state patches:
- a **host preflight** that runs at `run`;
- a **model tier table** keyed by harness.

## 12. Writable .git

12.1 **Host preflight (engine + client).**
- Add `Registration.Preflight []Check`. A `Check` is a named function of the workspace and the
  resolved harness that returns ok, or a refusal with cause and remedy.
- `run` executes the checks before it creates the run. A refusal exits 2 with
  `refused: <check>: <cause>` and a `fix:` line, and writes no journal.
- super registers one check, `git-writable`, for every entry that cuts a worktree or commits
  (superauto, supercode, superdesign).
  - The probe creates and deletes a scratch ref in the common git dir:
    `git update-ref refs/superpowers/probe-<pid> HEAD`, then `git update-ref -d`. It also creates
    and removes a file under `$(git rev-parse --git-common-dir)/worktrees/`.
  - This is the exact operation that failed: `worktree add -b` taking a ref lock.
- superroast in the workspace needs only read access and does not register it.

12.2 **Codex remedy text.**
- The `git-writable` refusal and the bootstrap's Codex notes both state the requirement: under
  `workspace-write` the agent's sandbox keeps `.git` read-only.
- The remedy is the concrete Codex setting that makes the repo's git dir writable. The implementer
  verifies the setting name against the Codex config reference and the codex-2 profile and cites
  the source, as B4 did for slots. Don't guess.
- Never change a profile or sandbox setting from the binary. Report only.

12.3 **Stops carry their cause (engine).** A stop with no cause is the bigger gap: any later
failure has the same silent shape. When the run has ended (any terminal), `next`:
- returns a one-element array with `{kind: "ended", terminal, outcome, cause}`;
- exits with the ended code, not 0 with `[]`.

`cause` is the last failed observation or effect error on the path into the terminal, falling back
to the edge label. `status` prints the same `cause:` line. The bootstrap's loop handles `ended` as
it handles `run ended` from `wait`.

Tests:
- the preflight refuses with no journal, using a read-only `.git` fixture via chmod;
- the preflight passes on a normal repo;
- `next` on an ended run returns `ended` with the cause, for the `WorktreeChecked` StopHard path;
- `status` shows the cause.

## 13. Per-harness model tiers

13.1 **Tiers, not model names, in definitions.**
- `wf.Model(name)` becomes `wf.Tier(t)`, with four tiers matching today's use:

  | Tier       | Today  | Used by                                        |
  |------------|--------|------------------------------------------------|
  | `light`    | haiku  | assembler, hand-assemble, format repair        |
  | `standard` | sonnet | triage, judges, implementers' default, fixers  |
  | `strong`   | opus   | scouts, reviewers, design and planning         |
  | `top`      | fable  | dedupe, reporter                               |

- Every `Model("…")` in go/superauto (40 sites) moves to its tier, with no semantic change.
- Lint fails on any literal model name in a definition.

13.2 **One table, next to `harnessSlots`.**
- `wf/harness_defaults.go` gains `harnessTiers map[harness]map[Tier]string`.
  - claude: `light=haiku, standard=sonnet, strong=opus, top=fable`.
  - codex: the GPT models of the verified Codex CLI and profile. The implementer reads the codex-2
    profile's available models and the Codex docs, and cites them in the same comment block as
    slots. Don't guess model ids. If Codex has fewer distinct tiers, map adjacent tiers to the
    same model and say so.
  - generic: none. A generic run with tiered states refuses at `run` and asks for `--model-map`.
- Resolution: tier → harness table → `--model-map` override (it now maps tier or model, `from=to`).
- The resolved concrete model is journaled in `run_started`, so a resume never changes models.
- The `model` field of every instruction is the concrete harness model. The tier goes in a separate
  `tier` field.

13.3 **Refuse rather than substitute.** It is a host-preflight check (12.1 mechanism): every tier
the definition uses must resolve for the run's harness, or `run` refuses with the missing tiers.
There is no fallback to a default model.

13.4 **Prompts and scripts the definitions reach.**
- Model names that the Go-driven path passes on or prints must become tiers or the resolved model,
  bound by the engine:
  - `skills/super-roast/scripts/assemble-args.mjs` `config.models`;
  - the `independence` family label, which must come from the resolved harness models, not a
    `/opus|sonnet/` regex;
  - `hand-assemble-prompt.md`, `dedupe-prompt.md`;
  - the super-design and super-code prompt files that name a model.
- Files only the 6.8 Workflow-tool path reads (`coordinator-workflow.md`, `coordinator.js`,
  `super-roast-workflow.md`, `context-pass.mjs`) are out of scope. List them in the change log as
  not reached.
- Find the reachable set by following the prompt and script references from go/superauto, not by
  grep.

Tests:
- table coverage: every tier used resolves for claude and codex;
- generic refuses without a map;
- `--model-map` override precedence;
- instructions carry the concrete model for codex (no `sonnet`/`opus`/`haiku`/`fable` in a codex
  run's issued instructions; scripted tinycalc with `--harness codex`);
- assemble-args emits tiers or resolved models and the right family label;
- lint rejects literal model names.

## Small, recorded only (folded into the full sw-2ku plan)

- The run marker fell back from a read-only `~/.local/state/superpowers/active-runs`. The fallback
  worked, so it should log at info level, not as a warning.
- supercode's run.md labels itself `super-auto`, `phase: design`. The run.md header and initial
  phase must come from the entry.

## Done means

- Both repos' `go test ./...` are green.
- A scripted codex-harness tinycalc run per entry issues only Codex models.
- On a read-only-`.git` fixture, `run` refuses with the cause and the Codex remedy.
- e2e code lane b reruns past `Implement .1/.2` on codex-2. Main or e2e confirms this after the
  landing.
