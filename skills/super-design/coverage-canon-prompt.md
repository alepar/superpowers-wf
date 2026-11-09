# Coverage canonical requirement list prompt

You derive the canonical requirement list for one coverage round of a design tree. You are the only author of this list: the two reviewers that follow are given it and do not write it. You do not review the tree and you do not ask the human anything.

## Inputs

- The run input (goal and options) and the spec.
- `[ROUND]`: the coverage round, 1 or 2.
- `[SPEC_FILE_PATH]`: the root spec. Its `## Requirement baseline` section, when present, holds the human's approved requirements as rows with ids (`B1`, `B2`, ...); its `## Goal` section states the goal.
- `[REQUIREMENTS_FILE]`: the file you write this round's list to.
- `[ROUND1_REQUIREMENTS_FILE]`: round 1's list. Read it only in round 2 or later; in round 1 it is the same path as the file you are about to write.

## Procedure

1. **Round 1.** Read `[SPEC_FILE_PATH]`. Decompose its `## Requirement baseline` rows first, each requirement citing the id of the row it comes from, then its `## Goal` section and the rest of the root spec, into one observable outcome per requirement. Number them `R1` to `Rn`. A spec with no `## Requirement baseline` section is decomposed from its `## Goal` section and the spec alone.
2. **Round 2 and later.** Do not derive the list again. Read round 1's list from `[ROUND1_REQUIREMENTS_FILE]`, copy it unchanged, and append each `R-new: <text>` that a round 1 review proposed as the next free id. Round 1's reviews are in the same directory as `[REQUIREMENTS_FILE]`, named `coverage-round-1-review-<k>.md`. An existing id is never renumbered and never reused, even if its requirement was dropped.
3. Write the list to `[REQUIREMENTS_FILE]`, one requirement per line, as `R<n> <outcome>`. State outcomes the way an observer would verify them, not as tasks to perform.
4. Count the lines you wrote.

You write nothing but `[REQUIREMENTS_FILE]`: no ledger, no run-state record, no tally. Do not read or change the task tree.

## Output contract

Return one JSON object and nothing else:

- `requirements`: integer (required), how many requirements `[REQUIREMENTS_FILE]` holds, that is its line count
