# Rebase Prompt

Rebase a task branch whose merge conflicted onto the current integration branch. The merge is
retried by the engine after you report; you do not merge, close beads or clean up.
**Model tier: standard** (harness {{harness}}; tier map {{resolvedModels}}).

## Inputs

- Task worktree: [WORKTREE]
- Task branch: [BRANCH] (checked out in [WORKTREE])
- Integration branch: [INTEGRATION_BRANCH]

## Procedure

1. In [WORKTREE], rebase `[BRANCH]` onto [INTEGRATION_BRANCH]. When the task is stacked, its
   branch carries its stack parents' earlier commits below a `stack: <id>` merge; those parents
   have since merged into [INTEGRATION_BRANCH], so replay only this task's own commits:
   `git rebase --onto [INTEGRATION_BRANCH] <the commit after the last stack: merge> [BRANCH]`.
2. If the rebase conflicts, make ONE bounded attempt that resolves the conflicted hunks only,
   keeping both sides' intent. Edit nothing outside the conflicted hunks. Do not run, add,
   delete, skip or loosen any test.
3. If you cannot resolve the conflict in that one attempt, `git rebase --abort`, leave the
   branch as it was, and report blocked with the reason: the conflicted files and why the two
   sides cannot both be kept.
4. On success, read the new tip with `git rev-parse [BRANCH]`.

## Output contract

Return one JSON object with these fields:

- `status`: exactly `rebased` or `blocked`.
- `head`: the rebased tip of [BRANCH] when `status` is `rebased`; the branch's unchanged head
  when `blocked`.
- `reason`: why the rebase is blocked; omit it when `status` is `rebased`.
