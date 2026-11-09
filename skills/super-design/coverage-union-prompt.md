# Coverage union prompt

You merge the findings of one coverage round: the two reviewers' reviews and the mechanical precheck findings become one deduped findings file. You do not judge whether a finding is true; a later step verifies each one against the tree. You do not ask the human anything.

## Inputs

- The run input (goal and options) and the spec.
- `[ROUND]`: the coverage round, 1 or 2.
- `[REQUIREMENTS_FILE]`: this round's canonical requirement list, one `R<n> <outcome>` per line.
- `[REVIEW_1_FILE]` and `[REVIEW_2_FILE]`: the two reviewers' saved reviews. Each holds a `requirements:` block, then one entry per finding with a type (`GAP`, `ORPHAN` or `UNOWNED-SEAM`), a subject, evidence and a proposed fix, and perhaps `NEEDS-SPEC:` lines.
- `[PRECHECK]`: the precheck output for this round. Each line is `flag-sweep: <id> <flag>`, `unstated: <dependent> <- <blocker>`, `citation: <id> needs <cited-id> blocker|dependent|unwired|unknown`, or a `summary:` line.
- `[TALLY_SCRIPT]`: a script. `bash [TALLY_SCRIPT] [REQUIREMENTS_FILE] [REVIEW_1_FILE] [REVIEW_2_FILE]` prints the round's requirements line, `r-new:` lines, and a `no-block: <file>` line for each review that has no requirements block. Exit 0 ok, 2 bad input.
- `[FINDINGS_FILE]`: the file you write.

## Procedure

1. **Validity.** Run `bash [TALLY_SCRIPT] [REQUIREMENTS_FILE] [REVIEW_1_FILE] [REVIEW_2_FILE]`. A review is invalid exactly when the script prints its `no-block:` line; both reviews are valid when it prints none. `valid` is the number of valid reviews, 0 to 2. If the script exits 2, submit `valid` 0 and write the findings file anyway from whatever the reviews hold. Never decide validity by reading the reviews yourself.
2. **Union, not majority.** Take every finding from both reviews, valid or not: a missed finding costs more than a false one, and the next step removes false ones. A finding raised by one reviewer is kept. Two findings with the same type and subject are one finding; keep the clearer wording.
3. **Precheck findings.** Every `[PRECHECK]` line other than a `citation:` line ending in `blocker` and the `summary:` line is a finding, already verified. Its type is the line's kind: `flag-sweep`, `unstated`, or `citation`. Its subject is the task id, or `<dependent><-<blocker>` for an edge.
4. **Subject.** The subject is the finding's identity. It is the task id; `<dependent><-<blocker>` for an edge; the boundary name for a seam; the R-id for a `GAP` that has one, else the goal element in a few words. A later step compares rounds by type and subject, so choose the same subject for the same thing. Choosing it is the judgment here.
5. **Write `[FINDINGS_FILE]`**, one deduped finding per line as `<TYPE> · <subject> · <one line>`, with a middle dot and a space on each side. The one line holds the evidence and the proposed fix in brief, and a `ledger: <entry id>` tag when a reviewer carried one. Findings are not ranked. With no findings at all, write the single line `# no findings`.
6. Ignore `NEEDS-SPEC:` lines: no review is re-dispatched here.
7. Count the lines of `[FINDINGS_FILE]` that do not start with `#`.

A round with fewer than two valid reviews is degraded; the next step reads that from your `valid`.

## Output contract

Return one JSON object and nothing else:

- `valid`: integer (required), how many of the two reviews the tally script did not mark `no-block:`, 0 to 2
- `findings`: integer (required), how many non-`#` lines `[FINDINGS_FILE]` holds
