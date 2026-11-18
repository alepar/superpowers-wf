# Rebase Prompt

Rebase a task branch whose merge conflicted onto the current integration branch. The merge is
retried by the engine after you report; you do not merge, close beads or clean up. The workflow
has checked that `[BRANCH]` is checked out at [HEAD] before you start, and never moves or
discards anything: never run `git reset --hard`, `git checkout --`, `git clean`, `git branch -D`
or a force push. The one operation you may end is your own rebase, with `git rebase --abort`.
Never claim (`bd update --claim`), change the status of, or close any bead of the run's epic, even
where the project's beads guidance says to: the run alone writes bead status.
**Model tier: standard** (harness {{harness}}; tier map {{resolvedModels}}).

## Inputs

- Task worktree: [WORKTREE]
- Task branch: [BRANCH] (checked out in [WORKTREE])
- Accepted head: [HEAD] (the full commit SHA the engine accepted for [BRANCH]; the rebase starts
  from it)
- Integration branch: [INTEGRATION_BRANCH]
- Build output: [BUILD_OUTPUT] (the path of the failed build's exit and output tail, when the
  rebase follows a red build of the integration branch; the file does not exist when the merge
  conflicted instead)

## Procedure

1. The workflow has checked that `[BRANCH]` is checked out at [HEAD] in [WORKTREE]. Confirm that
   `git rev-parse HEAD` prints [HEAD]; if it does not, run `wf failed --class transient --reason
   "task branch not at the accepted head"` and stop (the workflow checks again, and stops the task
   for a person if the branch moved). Never replay a commit made on `[BRANCH]` after the accepted
   head.
2. Record `git rev-parse [INTEGRATION_BRANCH]`: that full SHA is `onto`. Rebase `[BRANCH]` onto it.
   When the task is stacked, its branch carries its stack parents' earlier commits below a
   `stack: <id>` merge; those parents have since merged into [INTEGRATION_BRANCH], so replay only
   this task's own commits:
   `git rebase --onto <onto> <the commit after the last stack: merge> [BRANCH]`.
3. If the rebase conflicts, make ONE bounded attempt that resolves the conflicted hunks only,
   keeping both sides' intent. Edit nothing outside the conflicted hunks. Do not run, add,
   delete, skip or loosen any test.
4. If you cannot resolve the conflict in that one attempt, end your rebase with
   `git rebase --abort` (it puts `[BRANCH]` back at [HEAD] and loses no commit) and run
   `wf failed --class blocked --reason "BLOCKED_CONFLICT: <the conflicted files and why the two
   sides cannot both be kept>"`. A rebase left in progress stops the task for a person.
5. Make it build. If [BUILD_OUTPUT] exists, the merge of [HEAD] made the integration branch fail
   its build (for example two tasks defining the same symbol): read it, and after the rebase fix
   the build failure in this task's own commits, in the smallest change that makes the branch
   build. Run the project's build command in [WORKTREE] if you can tell what it is. Edit nothing
   beyond what the failure needs, and do not run, add, delete, skip or loosen any test. If you
   cannot make it build in one bounded attempt, run `wf failed --class blocked --reason
   "BLOCKED_BUILD: <the failure and why>"`.
6. On success, read the new tip with `git rev-parse [BRANCH]`. If it equals `onto`, the rebase
   left no task commit, and that is not `rebased`. Find out why:
   - If git itself dropped every task commit as already applied, and you resolved no conflict by
     discarding a task hunk, then `onto` already carries the task's change: a sibling task landed
     it first, perhaps inside a larger commit or with a different diff. Find the integration commit
     that carries it among `git log --format='%H %s' [HEAD]..<onto>`: the one whose diff holds the
     task's change (when several share it, the earliest). Report status `superseded`, with `head`
     and `onto` both set to `onto`, and `by` set to that commit's full SHA and subject. The engine
     checks that the commit is on `onto` and landed after the task was cut, then closes the task as
     a duplicate.
   - Otherwise (you resolved a conflict toward `onto` and the task's change is lost, not landed),
     run `wf failed --class blocked --reason "BLOCKED_EMPTY: no task commit left after rebasing
     onto <onto>"`.

## Blocked and refusals

A blocked outcome is never a submitted status. Every `BLOCKED_*` outcome (BLOCKED_CONFLICT,
BLOCKED_EMPTY, BLOCKED_BUILD, and BLOCKED_AUTH for a refused permission or command) maps to
`wf failed --class blocked --reason "<BLOCKED_*>: <reason>"`, run on the same unit name and
`--state-dir` as the `wf done` command your Submission section names, in its place.

Never bypass or retry a refusal yourself. Refused and ran-and-failed are different things:
- **Refused:** the harness or an approvals reviewer declined the tool call (the command never ran:
  no exit code, no output of its own), or the effect needs a permission the run lacks, such as
  network in a no-network sandbox. A refused permission or command stands as refused: do not reach
  the same effect by another route and do not run it again. Fail the unit with `wf failed --class
  blocked --reason "BLOCKED_AUTH: <the refused permission or command, verbatim>"` and stop.
- **Ran and failed:** the command ran and returned an error, such as EROFS on a default cache path
  or a failing test. That is ordinary work: fix it inside the task worktree (a repo-local `GOCACHE` or
  `GOTMPDIR`, say) and continue, or fail the unit with `wf failed --class transient`. Pointing a
  cache inside the task worktree is not reaching a refused effect another way: nothing was refused.
- **When the sandbox blocks a command the task needs, request escalation** (Codex
  `require_escalated` and the like); escalating is not reaching a refused effect another way. For
  each escalation, pass `--escalated '<command>: <reason>: <outcome>'` to the `wf done` or
  `wf failed` that ends the unit; the outcome is a short phrase without `: ` (`ran`, `refused by
  reviewer`). If escalation is refused, that is still a blocked failure:
  `wf failed --class blocked --reason "BLOCKED_AUTH: <the refused escalation, verbatim>"`, and
  stop.

Before `wf done`, run the same command with `wf validate` in place of `wf done`: it checks your
output exactly as `wf done` would and records nothing. Fix what it names and validate again until
it says ok. A `wf done` that exits 5 has spent your attempt: do not resubmit; report and stop.
A refused `wf` command that says your attempt is still open tells you what to do: do it and run it
again; never re-run a command that was accepted.

`wf done` (or the `wf failed --class blocked` that replaces it) is your last action: after it, run
nothing that changes [WORKTREE] or [BRANCH].

## Output contract

Return one JSON object with these fields:

- `status`: `rebased`, or `superseded` when onto already carries the task's change (step 6).
  There is no blocked status: a blocked rebase goes to `wf failed --class blocked` (see "Blocked
  and refusals").
- `head`: the full commit SHA of the rebased tip of [BRANCH]. For `rebased` it descends from
  `onto` and differs from it; for `superseded` it equals `onto`.
- `onto`: the integration commit you rebased onto, as the full commit SHA `git rev-parse
  [INTEGRATION_BRANCH]` printed in step 2. `head` must descend from it.
- `by`: `superseded` only: the full SHA and subject of the integration commit that carries the
  task's change, for example `<sha> <subject>`.
