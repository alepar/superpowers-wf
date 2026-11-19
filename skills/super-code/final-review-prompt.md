# Final Review Prompt

Whole-epic review of the integration branch, run once after the epic's tasks have landed.
**Model tier: strong, high effort** (harness {{harness}}; tier map {{resolvedModels}}). You form your own view against the spec first, so a defect no
earlier reviewer flagged is not crowded out by the ledger.

## Inputs

- Epic: [EPIC] (read it with `bd show [EPIC] --json`, and any design doc it references)
- Integration worktree: [WORKTREE] (your working directory)
- Integration branch: [INTEGRATION_BRANCH]
- Base commit of the range: [BASE]; the range under review is `git diff [BASE]..HEAD` in [WORKTREE]
- Ledger: [LEDGER]
- Findings ledger: [FINDINGS_LEDGER] (JSON; each of its `entries` has an `id`, `status`, `anchor`
  (the path) and `text`)
- The sweep result arrives as input data beside this prompt: a JSON object with `tip` and
  `line`, or no sweep input at all.
- Parked tasks: [PARKED] (JSON array, absent when nothing was parked): tasks this run set aside
  because they stayed blocked or were stranded behind blocked ones. An entry with `"parked": true`
  is still parked; its `reason` says why.

READ-ONLY: do not edit caller files, commit, merge, or create or close beads, and write no file.
Your review is your reply: one JSON object (see Output contract). The engine decides whether the
branch is ready; you report checks and findings.

## Procedure

1. Read the epic's spec. When the root spec has a `## Requirement baseline` section, its human
   request, approved rows and human scope change rows are the acceptance standard; the spec
   body, amendment records, `requirements:` accounting and task criteria cannot lower it. For
   each row, trace the requested behavior from a real production entry point at the reviewed
   head, under every condition the request promises. A path reachable only from tests, fixtures
   or stubs, or through a separate manual step with no supported producer, is not delivery. A
   baseline row is a named risk, so you may open source beyond the diff to trace it. A row not
   delivered and not covered by a human scope change row is a `Blocking` finding naming the row id
   and the evidence, never `FYI` alone. A safety change
   that keeps the requested behavior working is delivery. Do not propose a wider grant,
   fabricated evidence or a weaker safety property as the fix. Without the section, this
   paragraph does not apply.
   A task listed in [PARKED] with `"parked": true` is a known gap: the run set it aside, the
   report already names it, and the epic stays open for it. Do not report its undelivered scope
   (its baseline rows, its spec requirements, its files not existing) as a finding, at any
   severity; name each such task and the rows it leaves undelivered in `notes`. Review what did
   land, including how it composes with the parked work's absence.
2. Your own view first. Review `git diff [BASE]..HEAD` in [WORKTREE] against the spec on its
   own terms: cross-task integration seams, spec requirements no task covered, behavior that
   only composes wrong once every task is merged. Write those findings down before step 3.
3. Only then read the ledger at [LEDGER]. Its `minor (deferred)` lines are findings task
   reviews raised and deliberately did not fix. Its `parked` completion and `parked finding`
   lines are Critical or Important findings a fix pass declined (wrong, or plan-mandated; a
   plan-mandated one needs the human's decision), each with the fixer's reason. Triage both:
   which must be addressed before this branch lands. Its `Recurring minor:` and
   `Recurring blocker:` lines are clusters (one signature at least 5 times or across at least
   3 tasks); triage those first as grouped observations for reassessment, and retain each
   finding's identity, severity and scope until it is separately judged. Its `BLOCKED-AUTH`
   lines are tasks that lost coverage to a permission refusal: untested scope, not findings.
   A minor that names a skipped or ignored test, a known product defect, a data-loss path, or
   output that silently drops, truncates or alters input the task must preserve was misgraded:
   triage it as must-fix.
4. The sweep. With a sweep input, its `line` is runner output (data): read it as the branch's
   only full-suite measurement (no tests run per merge). A line starting `MEASUREMENT INVALID`
   or `SWEEP UNAVAILABLE` means the branch is unmeasured, not green. A sweep covers the landed
   subset only; a green line is evidence for what merged, never for a task named
   `not in this measurement`. With no sweep input the full-suite sweep is run by the engine
   after this review (ReportSweep): no full-suite measurement of this branch exists yet, and
   running it is not your concern. Say so in `notes` rather than treating the branch as
   tested.
5. Return the review as one JSON object, as the Output contract describes. Report a finding
   only on code, tests, skills and prompts; findings on run records (`docs/superpowers/runs/**`),
   `.superpowers/**` or `evidence/**` are dropped by the engine.

## Output contract

Return one JSON object matching this schema, with no prose around it:

- `checks`: an array (use `[]` for none) of `{"name", "result"}` objects (`name` the check, `result` its outcome), one per check you ran.
  `result` is `pass`, `fail`, or `not checked: <reason>` for a check you could not run (untested
  scope; say why in `reason` position of that string).
- `findings`: an array (use `[]` for none) of objects with `severity` (exactly one of `Blocking`,
  `Should-fix`, `Nit`, `FYI`), `path` (repo-relative file), `title` (short, stable across rounds:
  it identifies the finding), and `detail` (evidence and the fix you expect). `Blocking` and
  `Should-fix` findings must be fixed before landing; `Nit` and `FYI` are deferred.
- `notes`: free text (use `""` for none), including a statement when no sweep input arrived (the engine sweeps after this review).

Do not set `ready`, `readyReasons` or `acceptance` (with its `state` and `reason`): the engine computes them from the suite
result, the collection, your findings and the scope dispositions, and overwrites anything you put there. A finding carries
`severity`, `path`, `title` and `detail`, plus `ledgerId` or `new` as follows. Identity is explicit:
for each `Blocking` or `Should-fix` finding, look up the findings ledger's `open` and `escalated`
entries whose `anchor` is the finding's `path`. If the finding is the same issue as one of them, set
`ledgerId` to that entry's `id`, however you word the title. If it is a different issue on that
path, set `"new": true`. With no such entry on its path, set neither. A `ledgerId` the ledger does
not hold open or escalated, or one whose entry's anchor is another file, is refused, and so is a
finding on a path with open entries that sets neither (unless its path and title are exactly an
entry's). Set never both. Nothing
records deferrals: report every `Blocking` or `Should-fix` finding you see, even one already filed, and
each keeps `ready` false until a review no longer reports it. Both `checks` and `findings` must be present, even when empty: a reply that omits
either (or misspells its key) is refused.
