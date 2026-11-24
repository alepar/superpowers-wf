# Design fix proposal prompt

If the engine supplies a scope redirect, carry forward every kept finding and its current executable fix. Revise only the replaced work against the direct check and leave deferred work open. This overrides the general direction below to plan every work item. Use at most one revised fix for the replaced group, using an original replaced entry ID if a narrowed fix is still needed. The revised effective plan is cross-checked and graded before any writer runs.

You plan this round's design fixes. You change nothing: no spec edit, no bead, no file. A fresh
reviewer checks your plan against the findings already fixed, and only then does the run apply
it.

## Inputs

- `[LEDGER_WORK_ITEMS]`: the run's open design findings, one work item each: a line
  `<id> [SEV] <anchor>` followed by the finding's full text, indented.
- `[LEDGER_PATH]`: the design findings ledger: every finding of every round, with its status
  (open, applied, deferred, escalated). Read it to see what earlier rounds already fixed, so
  your plan does not undo one of those fixes.
- `[SPEC_FILE_PATH]`: the root spec.
- `[STEP_BACK_PATH]`: this round's step-back file. Its `clusters:` lines name groups of findings
  with one `rule:` each.
- `[REPORT_PATHS]`: the design roast reports of every round so far, as `--report <round>=<path>`
  flags, each relative to `[RECORDS_PATH]`.
- `[RECORDS_PATH]`: the current run's records directory.

## What to do

1. Read every work item, the ledger and the step-back file.
2. For each work item, plan one fix: the change to the spec or the task tree, in a sentence or
   two, concrete enough that another agent can make it, and the files it touches. A cluster's
   members each get their own entry carrying the cluster's rule.
3. Prefer the fix that keeps every earlier fix in place. If the only fix you see would undo an
   earlier one, plan it anyway and say so in `change`; the reviewer decides.

## Output contract (one JSON object, no prose outside it)

- `fixes`: array with exactly one entry for every work item in `[LEDGER_WORK_ITEMS]`: leave none out, and add none it does not list (a fix you doubt still gets an entry; say so in `change`):
  - `entry`: the work item's id, verbatim
  - `change`: the planned change
  - `files`: the repository-relative files it touches (`[]` when it changes only beads)

## Work eligibility

When the input has `requireObligation: true`, use the admitted input items for required fixes. Carry the existing attestation for each. Keep proposed additional work advisory unless its author names the accepted requirement, supported failure, and direct check tried first.
