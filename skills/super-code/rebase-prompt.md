# Rebase Prompt

Rebase the task branch onto the current integration branch in its task worktree. Resolve
ordinary conflicts and build failures during this unattended run, and record adjacent edits in
`notes`. Finish with a validated `wf done` for `rebased` or `superseded`, or use `wf failed` for
the cases the procedure and refusal rules specify. Leave merging, bead status and cleanup to
the engine, which retries the merge after you report. Change only `[BRANCH]` and never push.
Never run `git reset --hard`, `git checkout --`, `git clean` or `git branch -D`: a harness may
refuse them, and you do not need them. `git rebase --abort` is the way back from your own rebase,
and the workflow puts the task worktree back at [HEAD] itself after a failed attempt.
Never claim (`bd update --claim`), change the status of, or close any bead of the run's epic, even
where the project's beads guidance says to: the run alone writes bead status.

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
   "task branch not at the accepted head"` and stop (the workflow puts the branch back at the
   accepted head, keeping any commit past it under a `[BRANCH]-prev-rebase` branch, and the
   rebase is dispatched again). Never replay a commit made on `[BRANCH]` after the accepted
   head.
2. Record `git rev-parse [INTEGRATION_BRANCH]`: that full SHA is `onto`. Rebase `[BRANCH]` onto it.
   When the task is stacked, its branch carries its stack parents' earlier commits below a
   `stack: <id>` merge; those parents have since merged into [INTEGRATION_BRANCH], so replay only
   this task's own commits:
   `git rebase --onto <onto> <the commit after the last stack: merge> [BRANCH]`.
3. If the rebase conflicts, resolve it, keeping both sides' intent. Resolve within the conflicted
   hunks by default. Make the adjacent edits the resolution needs (an import, a renamed caller, a
   signature, a test of the conflicting code) and list each in `notes` with why. You may run the
   tests the conflict touches, and update a test the resolution changes, saying which and why.
4. If the two sides cannot both be kept, end your rebase with
   `git rebase --abort` (it puts `[BRANCH]` back at [HEAD] and loses no commit) and run
   `wf failed --class blocked --reason "BLOCKED_CONFLICT: <the conflicted files, why the two
   sides cannot both be kept, what you need, and the tail of any failing command's output>"`.
   Do not leave a rebase in progress.
5. Make it build. If [BUILD_OUTPUT] exists, the merge of [HEAD] made the integration branch fail
   its build (for example two tasks defining the same symbol): read it, and after the rebase fix
   the build failure in this task's own commits, in the smallest change that makes the branch
   build. Run the project's build command in [WORKTREE] if you can tell what it is. Keep the
   change small: edit what the build needs, tests included, and list in `notes` what you changed
   outside this task's own lines. If you cannot make it build, run `wf failed --class blocked
   --reason "BLOCKED_BUILD: <the failure, why, what you need, and the tail of the build output>"`.
6. On success, read the new tip with `git rev-parse [BRANCH]`. If it equals `onto`, the rebase
   left no task commit, and that is not `rebased`. Find out why:
   - If git itself dropped every task commit as already applied, and you resolved no conflict by
     discarding a task hunk, then `onto` already carries the task's change: a sibling task landed
     it first, perhaps inside a larger commit or with a different diff. Find the integration commit
     that carries it among `git log --format='%H %s' [HEAD]..<onto>`: the one whose diff holds the
     task's change (when several share it, the earliest). Report status `superseded`, with `head`
     and `onto` both set to `onto`, and `by` set to that commit's full SHA and subject. The engine
     closes the task as a duplicate on your report.
   - Otherwise (you resolved a conflict toward `onto` and the task's change is lost, not landed),
     run `wf failed --class blocked --reason "BLOCKED_EMPTY: no task commit left after rebasing
     onto <onto>"`.
7. For a successful rebase or supersession, submit the output below using the validation and
   submission commands under "Blocked and refusals".

## Blocked and refusals

A blocked outcome is never a submitted status. Every `BLOCKED_*` outcome (BLOCKED_CONFLICT,
BLOCKED_EMPTY, BLOCKED_BUILD, and BLOCKED_AUTH for a refused permission or command) maps to
`wf failed --class blocked --reason "<BLOCKED_*>: <reason>"`, run on the same unit name and
`--state-dir` as the `wf done` command your Submission section names, in its place.

Never bypass or retry a refusal yourself. Refused and ran-and-failed are different things:
- **Refused:** the command never ran (no exit code, no output of its own): a person, a permission
  mode, an approvals reviewer or the sandbox declined it, or the effect needs a permission the run
  lacks, such as network in a no-network sandbox or a path outside the task worktree. A refusal stands:
  do not reissue its effect by any tool, wrapper or script, and do not run it again. If the
  task no longer needs the effect, skip it and say so in your report. If it still does, fail the unit with `wf failed
  --class blocked --reason "BLOCKED_AUTH: <the refusal, verbatim>"` and stop. A refusal is never
  something you ask the user to authorize: report it verbatim. A run that ran and failed (below) and
  a check this host cannot make (`unverified`) keep their own routes.
- **The one exception, a refusal of how the command was written.** Only when the refusal itself
  says it rejected the command's form, not its effect (Codex: `rm -f style commands are not
  permitted. Use a safer approach`) and the effect itself is still authorized, make the same
  effect in a safer form, on the same files, inside the task worktree: `rm` without `-f` on exactly the
  files this attempt created, `git restore <paths>`, or `git clean` on exactly those paths. Never a
  broader command. Any other or unclear refusal is the case above.
- A refusal or triage note recorded for an earlier attempt is context, never a standing
  instruction (in a blocker or a comment on the task). A fresh worktree re-checks whether the effect
  it names is still needed: where it is not, it does not stop you, and your report says so. It never
  re-opens a permission denial: an effect still needed, under a refusal not shown to be of the
  command's form only, still stands.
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
  [INTEGRATION_BRANCH]` printed in step 2. `head` descends from it.
- `by`: `superseded` only: the full SHA and subject of the integration commit that carries the
  task's change, for example `<sha> <subject>`.
- `notes` (optional): each edit you made outside the conflicted hunks or outside this task's own
  lines and each test you changed, with the reason.
