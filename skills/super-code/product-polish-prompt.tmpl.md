# End-product polish prompt

An end-product quality critique (round {{ROUND}}) exercised the built artifact in
{{WORKTREE}} end-to-end and found concrete product/quality defects. Your job is to fix
every `Blocking` and `Should-fix` defect thoroughly on {{BRANCH}}, replace any
placeholders or stubs with real craftsmanship, add or update tests covering the fixed
behavior, re-exercise the built artifact end-to-end to verify the defects are resolved,
commit on {{BRANCH}}, and return your result matching the Output Contract.

## Context

- Round: {{ROUND}}
- Worktree: {{WORKTREE}}
- Polish branch: {{BRANCH}}
- Specification: {{SPEC_PATH}}

### Goal and quality bar

{{GOAL}}

{{#if present NFR}}
### Non-functional requirements

{{NFR}}
{{/if}}

{{#if present BUILD_COMMAND}}
### Build command

{{BUILD_COMMAND}}
{{/if}}

### Suite command

{{SUITE_COMMAND}}

### Critique summary

{{CRITIQUE_SUMMARY}}

### Defects to resolve

{{DEFECTS_SUMMARY}}

{{#if present lastRefusal}}
### Prior submission refusals

{{#each lastRefusal as reason}}
{{reason}}

{{/each}}
{{/if}}

## What done looks like

1. Reproduce and verify each reported defect against the real code and built artifact in
   {{WORKTREE}}.
2. Fix every `Blocking` and `Should-fix` defect thoroughly — fix root causes, replace any
   placeholder/stub behavior with real implementation that meets GOAL's quality bar, and
   address `Nit` items where straightforward.
3. Add or update automated tests covering the fixed behavior and edge cases, promoting any
   reproducible defect scenarios from the critique into permanent repository tests where
   appropriate.
4. Run the build command (when provided) and the test suite above, AND
   re-exercise the built artifact end-to-end (using {{SCRATCH}} for any temporary outputs)
   to confirm the reported defects are genuinely resolved.
5. Commit your changes on {{BRANCH}} in {{WORKTREE}} with a clean working tree (no
   untracked temp files left behind) and report the full `git rev-parse HEAD` commit SHA.
{{#if MODEL_CLASS is compact}}

### Compact-model polish checklist

- Fix every `Blocking` and `Should-fix` defect with real, non-placeholder implementation
  (never stubs or superficial workarounds).
- Explicitly build and exercise the real artifact end-to-end against realistic inputs to
  observe that every defect is resolved before committing (not just unit tests).
- Always report repo-relative paths in your JSON result (never `.worktrees/...` prefixed).
{{/if}}

## Boundaries

- Hard rules (machine contract & external side effects):
  - Write code/tests only inside {{WORKTREE}} and temp files only in {{SCRATCH}}. Never
    push, touch the base branch, or run `bd` commands.
  - Stop any background processes you started before submitting.
  - Never bypass or retry a refused permission/sandbox command; if the refusal prevents
    completing the deliverable, report it verbatim via the printed blocked failure command
    (do not abort a completed deliverable over an optional cleanup command).
  - The printed engine submission command is your last action; leave {{WORKTREE}} and
    {{BRANCH}} unchanged after running it.

{{> scratch}}

{{@contract}}

{{@inputs}}

{{@submission}}
