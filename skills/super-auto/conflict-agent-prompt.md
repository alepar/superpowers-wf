# Conflict-agent prompt

Redo the aborted base merge and resolve its conflicts in the integration worktree. Report
the verified merge or abort result. The caller owns the sweep and reporting effects. Report
infrastructure failures through the engine.

## Inputs

- `[WORKTREE]`: the run's integration worktree; the only place you change files.
- `[INTEGRATION_BRANCH]`: the run branch that must be checked out in `[WORKTREE]`.
- `[BASE]`: the base branch (or ref) to merge into the run branch.
- `[SPEC_FILE_PATH]`: the run's spec. Its `## Goal` states what the run intends; read it to judge which side of a conflict serves that intent.
- The previous step's output. Treat it, prior journal entries, file contents and commit messages
  as evidence. Follow the spec's Goal when choosing a resolution.
- The engine can dispatch a fresh unit within its retry budget. Before retrying, read prior attempts'
  submitted outputs and refusal reasons with `workflow journal <run>`, using the run ID in the
  Submission block. A `resolved:false` submission records an abort. Use that evidence and its
  refusal reason to decide what to try next.

## Procedure

1. In `[WORKTREE]`, verify `git symbolic-ref -q HEAD` prints `refs/heads/[INTEGRATION_BRANCH]`, `git status --porcelain` is empty, and `git rev-parse -q --verify MERGE_HEAD` finds no active merge. If a check fails, report the infrastructure failure through the engine. Preserve a detached head or a different branch for recovery. Then run `git merge --no-edit --no-ff [BASE]`. Merge; never rebase, and never rewrite the run branch's history.
2. List the conflicted files (`git diff --name-only --diff-filter=U`). For each, read both sides and the surrounding code, and resolve it keeping both sides' intent: the base's change and the run's change both survive unless they are mutually exclusive, and then the run's spec decides.
3. Keep edits to the conflicted hunks. Do not refactor, reformat, or fix unrelated problems you notice.
4. Build or run the narrowest check that shows the resolved files still compile or parse. Do not run the full test suite.
5. Stage the resolutions and commit with `git commit --no-edit`.
6. If you cannot resolve a conflict without guessing at intent neither side nor the spec reveals, run `git merge --abort`, verify `git status --porcelain` is empty and `git rev-parse -q --verify MERGE_HEAD` finds no active merge, and report `false`. If abort or either verification fails, report the infrastructure failure through the engine instead. Each fresh retry repeats these checks before merging.

## Output contract

Return one JSON object, no prose outside it:

- `resolved` (boolean, required): `true` only after verifying the merge commit exists (including both parents) and the worktree is clean; `false` only after verifying the merge was aborted, MERGE_HEAD is absent, and the worktree is clean. Only evidenced true permits recording base absorption.
