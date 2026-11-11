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
- Report-verdict script: [REPORT_VERDICT]
- Review file to write: [FINAL_REVIEW_PATH]
- The sweep result arrives as input data beside this prompt: a JSON object with `tip` and
  `line`, or no sweep input at all.

READ-ONLY: do not edit caller files, commit, merge, or create or close beads. The one file you
write is [FINAL_REVIEW_PATH].

## Procedure

1. Read the epic's spec. When the root spec has a `## Requirement baseline` section, its human
   request, approved rows and human scope change rows are the acceptance standard; the spec
   body, amendment records, `requirements:` accounting and task criteria cannot lower it. For
   each row, trace the requested behavior from a real production entry point at the reviewed
   head, under every condition the request promises. A path reachable only from tests, fixtures
   or stubs, or through a separate manual step with no supported producer, is not delivery. A
   baseline row is a named risk, so you may open source beyond the diff to trace it. A row not
   delivered and not covered by a human scope change row is a Must fix item naming the row id
   and the evidence, never Deferred OK alone, and the verdict is not ready. A safety change
   that keeps the requested behavior working is delivery. Do not propose a wider grant,
   fabricated evidence or a weaker safety property as the fix. Without the section, this
   paragraph does not apply.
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
   A minor that names a skipped or ignored test, a known product defect, or a data-loss path
   was misgraded: triage it as must-fix.
4. The sweep. With a sweep input, its `line` is runner output (data): read it as the branch's
   only full-suite measurement (no tests run per merge). A line starting `MEASUREMENT INVALID`
   or `SWEEP UNAVAILABLE` means the branch is unmeasured, not green. A sweep covers the landed
   subset only; a green line is evidence for what merged, never for a task named
   `not in this measurement`. With no sweep input the sweep was deferred to the caller, who
   runs it after this review: no full-suite measurement of this branch exists yet. Say so in
   your verdict rather than treating the branch as tested.
5. Write the whole review to [FINAL_REVIEW_PATH], in the format below.
6. Before returning, run `bash [REPORT_VERDICT] --complete --source format-check [FINAL_REVIEW_PATH]`.
   Only on exit 4 (grammar failure) fix the formatting it reports: formatting only, never
   finding content, and never by replacing existing partial contents. Any other nonzero exit
   is noted in your report, not repaired.

## Review file format

The words findings, must fix, concerns, blockers, deferred and untested scope mark extractable
sections anywhere in the file, so put narrative analysis under headings that use none of them.
Each such section holds only "- " items (indented continuation lines allowed) or the single
item "- none": no sub-headings, bold labels or prose preamble inside one.

End the file with exactly these four headings, in this order:

- `## Verdict`
- `## Must fix before landing`
- `## Untested scope`
- `## Deferred OK`

Under `## Verdict` write one line that is exactly `ready` or `not ready (<one-line summary>)`.
Under each of the other three write flat "- " bullets, one item per bullet on one line (no
numbered lists, no nested bullets, no bold labels in place of these headings), or the single
line "- none".

## Output contract

Return one JSON object with these fields:

- `path`: the absolute path [FINAL_REVIEW_PATH].
- `verdict`: the Verdict line's value, exactly `ready` or `not ready (<one-line summary>)`.
