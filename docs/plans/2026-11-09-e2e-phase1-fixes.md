# Fix plan: R6 rulings + e2e phase-1 findings (2026-11-09)

Owner: main coordinator, prj/super-workflow. Design: vision tab. Implementer: one autonomous
super-auto run (both roasts on) on the codex-2 profile.

Repos:
- **superpowers-wf** (this repo): client definitions (`go/superauto`, `go/cmd/super`, evals),
  prompts, scripts and skills. main @ 189379c6.
- **super-workflow** (`/var/home/alepar/AleCode/super-workflow`): the generic engine under
  `docs/proposals/go-api` (wf, wftest, adapters, cmd/workflow). main @ 06d46ed. `go/scripts/link-engine`
  links it into this repo.

Both repos follow the merge policy in their AGENTS.md: the coordinator lands each branch as one
rebase-squashed commit. The run doesn't merge or push. It hands back one branch per repo.

Sources:
- e2e phase-1 report: `/var/home/alepar/AleCode/super-workflow-e2e` (per-run report, verify, journal,
  super-calls files).
- wf-impl run records: `docs/superpowers/runs/2026-11-09-superpowers-wf-reimplementation/`
  (own-procedures design §"Gaps to report", procedure-change-log.md).
- 6.8 reference semantics: this repo at tag `v6.4.2-alepar6.8` (`git show 34fd607:skills/...`).

## A. R6 rulings on the landed reimplementation (vision; behaviour losses vs 6.8)

A1. **§ lint scope.** R7 bans references to SKILL.md sections, not the character. Narrow the lint to
    `SKILL.md` and `§<section ref>` outside code spans. amend-check's literal `§` goes inside a
    code span as a format spec. Keep the separator.

A2. **BeadsFiled wiring.** The parse-only script may stay. The engine's bead-filing effects must
    carry the full 6.8 wiring:
    - `--parent` subepic with the flag triple (`--no-inherit-labels -l sp:<root>`);
    - reopen the epic;
    - `bd supersede <old> --with <new>` for an amend record's `supersedes:` lines;
    - `Integration sweep:` deps (`bd dep add <sweep> <fix>`, with the `blocked-by` description line).

    6.8 reference: super-design §Amend Mode step 4 and super-auto §Redesign cycle step 4.

A3. **Tripwire and coverage ORPHAN/GAP escalations become gates.** Autonomous runs answer them
    through the existing delegation/options policy, applying the non-interactive rule.
    Interactive runs ask the human, as 6.8 does.

A4. **Nested super-design keeps fresh-context reviewers.** Descend becomes a Sub over the S1
    states (key abstractions, decomposition, reviewers). If the engine can't express the
    recursion, report that as an engine gap. Don't degrade.

A5. **SweepFix re-runs the suite.** That means one fix, then a re-run (the unified suite step), and
    at most one regression bead, as in 6.8. No silent in-place fix. This also closes the roast's
    open Should-fix at `go/superauto/superauto.go:1541` (a green suite on a dirty tree reaching
    the report).

A6. **ConflictAgent `resolved:false`** routes to retry, then stall. It must never route as `true`.
    This is a bug.

## B. e2e phase-1 findings (designs by vision, approved by the user)

B1. **Spawn/claim race (engine).** A `wf prompt` call on a handed unit claims it (handed → started).
    A later `wf started` attaches session/agent/transcript idempotently. Until a transcript is
    attached, liveness uses the spawn window. Spawn and claim no longer need a fixed order.
    Update the bootstrap text to match.

B2. **Roast judging (client, deliberate deviation from 6.8; log it in procedure-change-log.md).**
    User's design:
    - Blocking and Should-fix candidates get **two seats, ground and reproduce**.
    - **refute** runs only when ground and reproduce disagree, as the tiebreaker.
    - Nit and FYI candidates are not judged and are reported as "unjudged".
    - **No cap** on Blocking and Should-fix judging.

    Update `skills/super-roast/judge-seat-prompts.md` and the roast definition. Aggregation is now
    agreement of the two seats, else the refute verdict.

B3. **Hand-out order (engine or client).** Judge units are handed out in dedupe rank order (a rank
    field, or zero-padded names), not lexically (f1, f10, f2, ...).

B4. **Harness slots (engine).** `run` records a `slots` value with a per-harness default from one
    table. The bootstrap and `wf status` print it. Check the real Claude Code and Codex
    concurrent-subagent limits (cite the source) rather than guessing.

B5. **supercode closes its epic on success.** Under superauto, the parent's finish owns closing.

B6. **supercode writes `run.md#codeBuckets`**, so ledger-digest and FinalRev have a populated ledger.

B7. **Unit output paths (engine).** The engine allocates `<state-dir>/runs/<run>/out/<unit>.md`.
    The instruction names it and `done` reads it, so subagents no longer pick locations.

B8. **Defaults and harness flags.**
    - The engine's `MainConfig.DefaultStateDir` is set by super to `.superpowers/state/<entry>`.
      It must match the skills.
    - The bootstrap gives per-harness instructions for `--session` and `--transcript`: where Claude
      Code and Codex expose them.

## Out of scope

- Deferred: design scouts re-finding what coverage review caught. This is a design question, not a bug.
- Skipped as small/overfit: `wf wait --since` replay, `--help` needing `--state-dir`, the next-hint
  undercount, error path naming in RoastSeatVote, scout time estimates, RoastTriage reading only
  2 KB, the over-serialized seam.

## Acceptance

- Each item above has a test, or is checked by an existing test that now asserts the new behaviour.
- B1: a scripted run where `prompt` precedes `started` succeeds with no exit 4.
- B2: a roast fixture with an agreeing pair dispatches no refute; a split dispatches exactly one.
  Nit/FYI candidates dispatch no judges.
- A2: an amend fixture produces `bd` calls with parent, supersede and sweep deps.
- Both repos are green:
  - super-workflow: gofmt, vet, `go test -count=1 ./...` in `docs/proposals/go-api`;
  - superpowers-wf: `go/` vet/test/build plus `TEST_SUITE_ALLOW_SKIP=1 bash scripts/test-suite`.
- The R7 lint still passes. `inlinePromptStates` stays at RoastAssembler only.

## Constraints

- Don't touch alepar/superpowers, the installed plugin, or global profiles. Don't push or merge.
- Engine changes go on a branch in super-workflow; client changes go on the super-auto branch here.
- Hand back to main: the branch in each repo, the run report verdict verbatim first, sweep
  results, and open escalations.
