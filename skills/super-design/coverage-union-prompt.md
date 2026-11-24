# Coverage union prompt

You merge the findings of one coverage round: the two reviewers' reviews and the mechanical precheck findings become one deduped findings list. You do not judge whether a finding is true; a later step verifies each one against the tree. You do not ask the human anything.

## Inputs

- The run input (goal and options) and the spec.
- `[ROUND]`: the coverage round, 1 or 2.
- The canonical step's result: this round's canonical requirement list, `requirements`, each with an id, text, and its source and source reference when available.
- The two reviewer steps' results (CoverageReview and CoverageReview2). Each holds `requirements` (per canonical id, the task ids that deliver it; `R-new` entries propose a requirement), `findings` (each with a type `GAP`, `ORPHAN` or `UNOWNED-SEAM`, a `requirement`, a `baselineRow` and a `label` (each optional, at least one set), evidence, a proposed fix, and any `claim` and `humanQuote`) and `needsSpec`.
- `[PRECHECK]`: the precheck output for this round. Each line is `flag-sweep: <id> <flag>`, `unstated: <dependent> <- <blocker>`, `citation: <id> needs <cited-id> blocker|dependent|unwired|unknown`, or a `summary:` line.

## Procedure

Archived requirements remain in the canonical result for history. A row marked `archived: true`
or sourced solely to the retired generated `## Key abstractions` section is outside active
coverage. Exclude it from review validity and carry forward no finding or proposal based on it.
An independently accepted requirement keeps its own finding.

1. **Validity.** A review is valid when it maps the canonical list: its `requirements` holds an entry for each active canonical id. A review missing an active id is invalid. When the canon contains only archived rows, an empty mapping is valid. `valid` is the number of valid reviews, 0 to 2.
2. **Union, not majority.** Take every finding from both reviews, valid or not: a missed finding costs more than a false one, and the next step removes false ones. A finding raised by one reviewer is kept. Two findings with the same type and the same slot (the set parts of `requirement`, `baselineRow` and `label`, in that order, joined with ` / `) are one finding; keep the clearer wording.
   Preserve `claim` and the exact `humanQuote` from the review even when choosing clearer
   evidence or fix wording. Keep the label on an attested finding so its quote stays tied
   to the original slot. The workflow looks up provenance from the canonical row and
   carries reviewed `R-new` proposals with their source and quote to Apply separately.
3. **Precheck findings.** Every `[PRECHECK]` line other than a `citation:` line ending in `blocker` and the `summary:` line is a finding, already verified. Its type is the line's kind: `flag-sweep`, `unstated`, or `citation`. Its `label` is the task id, or `<dependent><-<blocker>` for an edge, with `requirement` and `baselineRow` empty. Its evidence is the precheck line.
4. **Subject.** The finding's identity is its type plus its slot. `requirement` and `baselineRow` carry over unchanged; `label` is normalized so the same thing gets the same label. For a finding with neither id, `label` alone is the identity: the task id; `<dependent><-<blocker>` for an edge; the boundary name for a seam; the goal element in a few words. A later step compares rounds by type and slot, so choose the same label for the same thing. Choosing it is the judgment here. Keep the canonical R-id attached even for an advisory finding. The workflow records findings attached to design rows as advisory. Preserve a separately reported finding against an accepted row as a separate identity.
5. **Return the findings**, deduped, as the `findings` array. Each is `{"type", "requirement", "baselineRow", "label", "evidence", "proposedFix", "claim", "humanQuote"}`: `type` is `GAP`, `ORPHAN`, `UNOWNED-SEAM`, `flag-sweep`, `unstated` or `citation`; `evidence` is the evidence in brief, with a `ledger: <entry id>` tag when a reviewer carried one, or `not checked: <reason>`; `proposedFix` is the fix in brief. Include `claim` and `humanQuote` when carried from a review. Findings are not ranked. The workflow renders them to the round's findings file; you write no file.
6. `needsSpec` entries need no action here: no review is re-dispatched, and a reviewer reads a spec itself when it needs one.

A round with fewer than two valid reviews is degraded; the next step reads that from your `valid`.

## Output contract

Return one JSON object and nothing else:

- `valid`: integer (required), how many of the two reviews are valid, 0 to 2
- `findings`: array (required), the deduped findings, each with `type`, `requirement`, `baselineRow`, `label`, `evidence`, `proposedFix`, and any `claim` and `humanQuote` as in step 5; `[]` for none
- `notes`: string (optional), free prose; nothing reads it
