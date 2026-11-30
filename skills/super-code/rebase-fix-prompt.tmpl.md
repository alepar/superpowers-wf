# Rebase and integration-fix prompt

Rebase task {{TASK_ID}} onto the current integration head {{INTEGRATION_HEAD}} in its task
worktree {{WORKTREE}}, resolve the merge conflict or post-merge build/suite failure, verify,
and return your result matching the Output Contract.

## Context

- Task ID: {{TASK_ID}}
- Task worktree: {{WORKTREE}}
- Task branch: {{BRANCH}}
- Integration head: {{INTEGRATION_HEAD}}
- Failure kind: {{FAILURE_KIND}}

### Diagnostics

{{DIAGNOSTICS}}

{{#if present BUILD_COMMAND}}
### Build command

{{BUILD_COMMAND}}
{{/if}}

### Suite command

{{SUITE_COMMAND}}

## What done looks like

1. Work only inside {{WORKTREE}} on {{BRANCH}}. Rebase {{BRANCH}} onto `<integration head>`
   ({{INTEGRATION_HEAD}}).
2. Resolve conflicts keeping both sides' intent. Make only the adjacent edits required for
   the conflict or failure (imports, updated callers, affected tests) and note them in your
   result.
3. If the failure is a build or test failure, fix it on {{BRANCH}} in the smallest sound
   change and re-run the build command and affected tests (or suite command) in {{WORKTREE}}
   until green.
4. If the rebase leaves no task commits because {{INTEGRATION_HEAD}} already carries the
   task's change, identify the superseding commit and report `superseded`. If the two sides
   cannot both be kept or you cannot resolve the failure cleanly, run `git rebase --abort`
   (leaving no rebase in progress) and fail with the printed blocked command explaining why.
5. On success, leave {{WORKTREE}} clean and submit the new full `git rev-parse HEAD` SHA.

## Boundaries

- Hard rules (C08, machine contract, external side effects):
  - **The workflow has already reset the integration branch.** Never touch the integration
    worktree or run any destructive `git reset` on the integration branch.
  - Change only {{BRANCH}} inside {{WORKTREE}} and temp files in {{SCRATCH}}. Never push,
    never touch the base branch, and never run `bd` commands.
  - Use `git rebase --abort` to back out of your own rebase; never run `git reset --hard`,
    `git clean`, or `git branch -D`.
  - Never bypass or retry a refused permission/sandbox command; report it verbatim via the
    printed blocked failure command.
  - The printed engine submission command is your last action; leave {{WORKTREE}} and
    {{BRANCH}} unchanged after running it.

{{> scratch}}

{{@contract}}

{{@inputs}}

{{@submission}}
