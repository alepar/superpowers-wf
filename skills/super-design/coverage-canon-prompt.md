# Coverage canonical requirement list prompt

You derive the canonical requirement list for one coverage round of a design tree. You are the only author of this list: the two reviewers that follow are given it and do not write it. You do not review the tree and you do not ask the human anything.

## Inputs

- The run input (goal and options) and the spec.
- `[ROUND]`: the coverage round, 1 or 2.
- `[SPEC_FILE_PATH]`: the root spec. Its `## Requirement baseline` section, when present, holds the human's approved requirements as rows with ids (`B1`, `B2`, ...); its `## Goal` section states the goal.
- `[ROUND1_REQUIREMENTS_FILE]`: round 1's list, one `R<n> [<source>: <sourceRef>] <outcome>` per line (older records omit the bracketed source). Read it only in round 2 or later; in round 1 it does not exist yet.

## Procedure

1. **Round 1.** Read `[SPEC_FILE_PATH]`. Start with its `## Requirement baseline` and the run input, then read the applicable repository instructions and the rest of the spec. Give each observable outcome an id `R1` to `Rn` and record its authority:
   - `human`: an outcome the person requested or approved. Cite the `B<n>` row when one exists, or cite the specific request or approval in `sourceRef`.
   - `repository`: an applicable repository instruction. Cite the path and clause in `sourceRef`.
   - `design`: a choice or proposal supported only by the draft. Cite its section or proposal in `sourceRef`. These rows are advisory. A mechanism stays design-sourced even when the spec says to build it for a human outcome. Give the outcome its own sourced row. A required verification remains a repository or human row even when execution is unavailable.
2. **Round 2 and later.** Copy round 1's rows and their sources unchanged from `[ROUND1_REQUIREMENTS_FILE]`. Append each distinct new outcome proposed in the `R-new: [<source>: <sourceRef>] <text> → <mapping>` lines of `coverage-round-1-review-<k>.md` in the same directory. Carry each proposal's source and reference onto its new row. An existing id is never renumbered or reused. An older row without source fields remains readable and keeps its original id. Preserve the absence on replay. If round 1 never accepted a list and its file is absent, use the round 1 procedure. Reviews that stopped before writing a file supply no proposals.
3. Return the list as the `requirements` array, in id order. State outcomes the way an observer would verify them.

You write no file and need not read the task tree: the workflow renders the list to its file from your result, and keeps the ledger, the run-state record and the tally itself.

## Output contract

Return one JSON object and nothing else:

- `requirements`: array (required) of objects with an `id` (`R<n>`), a `text` (the outcome), a `source` (`human`, `repository`, or `design`), and a `sourceRef` for that authority. Omit both source fields only when copying a legacy row that has no source.
- `notes`: string (optional), free prose; nothing reads it
