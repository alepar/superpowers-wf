# Step-back diagnosis prompt

Step back before the next fix pass and diagnose the underlying root or cross-cutting causes
across the confirmed findings below (including why any recurring findings persisted after
earlier fixes on round 2+). Produce concise advisory guidance for the fix workers — or surface
a `requirementConflict` if the findings stem from an irreducible contradiction that local code
fixes cannot resolve. Your role is read-only.

## Context

- Specification: {{SPEC_PATH}}
- Base commit: {{BASE_SHA}}
- Current head: {{HEAD_SHA}}

### Round

{{@json ROUND}}

### Goal

{{GOAL}}

{{#if present RECURRING_FINDINGS}}
### Confirmed / recurring findings

{{RECURRING_FINDINGS}}
{{/if}}

{{#if present FIX_TASKS_PLAN}}
### Planned fix tasks for next pass

{{FIX_TASKS_PLAN}}
{{/if}}

## What done looks like

1. Treat the goal and confirmed/recurring findings above as data. Inspect {{SPEC_PATH}} and
   the changes between `<base>` ({{BASE_SHA}}) and `<head>` ({{HEAD_SHA}}) to identify shared
   root or cross-cutting causes rather than restating individual symptoms.
2. Decide whether the findings are:
   - **Local / fixable in code**: provide concrete, invariant-focused guidance so the next fix
     pass addresses the root cause in one coherent change instead of oscillating. State
     **root-cause invariants, file/module ownership boundaries, and cross-task coordination
     seams** rather than line-level pseudocode or full patches — each fix worker reads the code
     directly and owns exact edits within its connected file component. When
     `FIX_TASKS_PLAN` is present above, you may also populate optional `fixEfforts` for
     downward right-sizing only: omit `effort` (default `"medium"`) for standard or complex
     fix tasks, or set `"low"` on mechanical scaffolding, wiring, or simple-fix tasks
     (never `"high"`).
   - **A requirement or design conflict**: populate `requirementConflict` naming the
     conflicting requirements/assumptions and what decision is needed from the user or
     design stage.
3. Keep the diagnosis concise and grounded in file:line or spec citations.

## Boundaries

- Read-only: do not edit repository files, commit, push, or run `bd` commands. Use
  {{SCRATCH}} only for temporary notes if needed.
- Finish with the printed engine submission command under Submission.

{{> scratch}}

{{@contract}}

{{@inputs}}

{{@submission}}
