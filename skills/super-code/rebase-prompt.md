# Rebase Prompt

Rebase a task branch whose merge conflicted onto the current integration branch. The merge is
retried by the engine after you report; you do not merge, close beads or clean up.
**Model tier: standard** (harness {{harness}}; tier map {{resolvedModels}}).

## Inputs

- Task worktree: [WORKTREE]
- Task branch: [BRANCH] (checked out in [WORKTREE])
- Accepted head: [HEAD] (the full commit SHA the engine accepted for [BRANCH]; the rebase starts
  from it)
- Integration branch: [INTEGRATION_BRANCH]

## Procedure

1. First, reset `[BRANCH]` to [HEAD]: in [WORKTREE], with `[BRANCH]` checked out, run
   `git reset --hard [HEAD]`. This discards any commit made on `[BRANCH]` after the accepted head;
   never replay one.
2. Record `git rev-parse [INTEGRATION_BRANCH]`: that full SHA is `onto`. Rebase `[BRANCH]` onto it.
   When the task is stacked, its branch carries its stack parents' earlier commits below a
   `stack: <id>` merge; those parents have since merged into [INTEGRATION_BRANCH], so replay only
   this task's own commits:
   `git rebase --onto <onto> <the commit after the last stack: merge> [BRANCH]`.
3. If the rebase conflicts, make ONE bounded attempt that resolves the conflicted hunks only,
   keeping both sides' intent. Edit nothing outside the conflicted hunks. Do not run, add,
   delete, skip or loosen any test.
4. If you cannot resolve the conflict in that one attempt, `git rebase --abort`, leave the
   branch at [HEAD], and run `wf failed --class blocked --reason "BLOCKED_CONFLICT: <the
   conflicted files and why the two sides cannot both be kept>"`.
5. On success, read the new tip with `git rev-parse [BRANCH]`. If it equals `onto`, the rebase
   left no task commit: that is not `rebased`. Run `wf failed --class blocked --reason
   "BLOCKED_EMPTY: no task commit left after rebasing onto <onto>"`.

## Blocked and refusals

A blocked outcome is never a submitted status. Every `BLOCKED_*` outcome (BLOCKED_CONFLICT,
BLOCKED_EMPTY, and BLOCKED_AUTH for a refused permission or command) maps to
`wf failed --class blocked --reason "<BLOCKED_*>: <reason>"`, run on the same unit name and
`--state-dir` as the `wf done` command your Submission section names, in its place.

Never bypass or retry a refusal yourself. A refused permission, a refused command or a refused
`wf done` stands as refused: do not reach the same effect by another route, do not run it again,
and do not resubmit.

One carve-out: a `wf done` that exits 5 and says your attempt is still open is not a refused
command. Fix your output and run the same `wf done` again. A `wf done` that exits 5 without the
still-open line stands as final: report and stop.

`wf done` (or the `wf failed --class blocked` that replaces it) is your last action: after it, run
nothing that changes [WORKTREE] or [BRANCH].

## Output contract

Return one JSON object with these fields:

- `status`: exactly `rebased`. There is no blocked status: a blocked rebase goes to
  `wf failed --class blocked` (see "Blocked and refusals").
- `head`: the full commit SHA of the rebased tip of [BRANCH]. It descends from `onto` and differs
  from it.
- `onto`: the integration commit you rebased onto, as the full commit SHA `git rev-parse
  [INTEGRATION_BRANCH]` printed in step 2. `head` must descend from it.
