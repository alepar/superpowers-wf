# Rebase and integration-fix prompt

Rebase your assigned task onto the current integration head in its task worktree, resolve
the merge conflict or post-merge build/suite failure, verify, and return your result
matching the Output Contract.

{{#if present BUILD_COMMAND}}
### Build command

{{BUILD_COMMAND}}
{{/if}}

### Suite command

{{SUITE_COMMAND}}

## What done looks like

1. Work only inside your assigned task worktree on your assigned task branch. Rebase your
   task branch onto `<integration head>`.
2. Resolve conflicts keeping both sides' intent. Make only the adjacent edits required for
   the conflict or failure (imports, updated callers, affected tests) and note them in your
   result.
3. If the failure is a build or test failure, fix it on your task branch in the smallest
   sound change and re-run the build command and affected tests (or suite command) in your
   task worktree until green.
4. If the rebase leaves no task commits because `<integration head>` already carries the
   task's change, identify the superseding commit and report `superseded`. If the two sides
   cannot both be kept or you cannot resolve the failure cleanly, run `git rebase --abort`
   (leaving no rebase in progress) and fail with the printed blocked command explaining why.
5. On success, leave your task worktree clean and submit the new full `git rev-parse HEAD`
   SHA.

## Boundaries

- Hard rules (C08, machine contract, external side effects):
  - **The workflow has already reset the integration branch.** Never touch the integration
    worktree or run any destructive `git reset` on the integration branch.
  - Change only your assigned task branch inside your assigned worktree and temp files in
    your assigned scratch directory. Never push, never touch the base branch, and never run
    `bd` commands.
  - Use `git rebase --abort` to back out of your own rebase; never run `git reset --hard`,
    `git clean`, or `git branch -D`.
  - Never bypass or retry a refused permission/sandbox command; report it verbatim via the
    printed blocked failure command.
  - The printed engine submission command is your last action; leave your task worktree and
    branch unchanged after running it.

{{@contract}}

## Context

- Task ID: {{TASK_ID}}
- Task worktree: {{WORKTREE}}
- Task branch: {{BRANCH}}
- Integration head: {{INTEGRATION_HEAD}}
- Failure kind: {{FAILURE_KIND}}

### Diagnostics

{{DIAGNOSTICS}}

{{> scratch}}

{{@inputs}}

{{@submission}}
