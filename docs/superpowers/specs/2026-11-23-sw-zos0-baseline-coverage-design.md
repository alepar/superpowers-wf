# Attest source coverage in the root requirement baseline

## Problem and scope

The r17-terra brainstorm projected six baseline rows from Lanternfall’s numbered Requirements section. The plot also requires that only the Kettle can relight the lantern. That sentence had no row, so the sw-42zv replay treated removing the beat as an acceptable scope change. Coverage and obligation checks rely on those rows. The shared `super-design` workflow checks the projection for standalone `superdesign` and `superauto`.

## Frozen source and transport

Freeze the exact UTF-8 bytes of `DesignInput.Goal`, including any separately approved text already carried into launch. Prepare the source once, before issuing `RootBrainstorm`. Publish the raw bytes to a run record named by their SHA-256 and record that digest, its run-relative path, and the span count. Repeating preparation verifies or restores the same content. The brainstorm prompt passes this locator and the design options in place of the full child input. The source remains available by bounded reads, including when a single span is long.

One fork helper, `baseline-source-v1`, lists the source as numbered byte ranges and renders the selected ranges in bounded pages. Page reads preserve order, carry a range cursor when a span continues, and verify the source digest. The submit check independently derives the same ranges directly from the frozen goal. Diagnostics carry counts, bounded examples, and a locator for the complete list. The same read-only helper can reproduce the complete list from the source record and the submitted Git commit and spec path. It uses the same checker and pages the result. `validate` neither writes a report nor changes the run.

Allow up to 256 KiB for the goal and 512 KiB for the committed spec. Keep pages and the diagnostic preview at or below 4 KiB of rendered text each. The design entry points stream the launch text into run.md. For a goal over 2 KiB, root filing uses a bounded preview and the full-source record locator. Oversize or invalid UTF-8, incomplete reads, digest mismatch, and unavailable transport get an explicit handback identifying the input or spec path and limit or error. The workflow never parses a prefix or spends another brainstorm attempt on a transport failure. A missing spec commit or a dirty delivered spec is a submission correction. A commit read that cannot complete is a transport failure.

## Source spans

Treat every non-layout source byte as part of one ordered span. ID `SRC-<n>` is one-based. The byte offsets refer to the original bytes. For splitting, treat CRLF and lone CR as line endings and use Go’s Unicode White_Space table for whitespace. Attached wrap lines, prefixes, and internal line endings retain their original bytes.

1. A blank line, Markdown heading, new list item, or change in blockquote depth starts a block. A heading occupies its own block. After optional indentation and repeated `>` quote prefixes, recognize headings with one to six `#` followed by whitespace, and list markers `-`, `+`, `*`, or ASCII digits followed by `.` or `)` and whitespace. Quote and list markers inform splitting without discarding content. Keep ordinary wrap lines in their block.
2. At the start of a logical line after indentation and quote prefixes, at least three matching backticks or tildes open a fence. Only the same marker repeated at least as many times at the same quote depth, followed by whitespace or end of line, closes it. A same-line closing run is inline prose, and a backtick fence’s info string contains no backticks. A nested shorter or different fence is literal content. Keep each nonblank fenced content line as a span. An unclosed fence preserves its contents through end of input.
3. In prose, split after a maximal run drawn from `.`, `?`, `!`, `…`, `。`, `？`, `！`, `．`, `؟`, `۔`, `।`, `॥`, `։` and `።`, followed by closing punctuation or emphasis if present. Closers are Unicode Pe and Pf characters, ASCII straight quotes, backticks, `*` and `_`. ASCII terminators and `…` need following whitespace or block end. The other listed terminators can end a span without intervening space. Skip list-marker punctuation and punctuation inside inline code delimited by equal-length backtick runs in the same block. An unmatched inline delimiter stays literal and does not suppress splitting. Preserve any nonempty remainder, including unpunctuated text, and trim outer whitespace from each span. Abbreviations can create extra fragments. Each fragment still gets coverage or an attestation.

The first span in this r17 paragraph runs through “her way out.” It contains both the depleted fuel and the exclusive replenishment source. The second span begins “She gives it up.”

> Reaching Pell is not enough: the lantern has nothing left to burn, and the only thing that can
> light it is the *Kettle* itself, her way out. She gives it up.

## Baseline and authority

Emit exactly one root `## Requirement baseline` with its existing source and human-request quote, a single `### Requirements`, a single `### Source spans without requirements`, and a single `### Human scope changes`, in that order. A B row begins at column zero and ends on the same physical line. The quoted clause must occur within its cited range after collapsing Unicode whitespace. The admission check and v1 index read the same fence-aware sections. Each positive B ID is unique. Keep blank separators and the section headings as physical lines. Requirement and disposition rows permit no continuation or embedded headings. Human-request lines retain their quote prefix. The initial human scope section contains `- none`. Existing recorded approvals can add S rows later.

```markdown
### Requirements

- B7 · "<the person's words>" · source: run input, The film · cites: SRC-18, SRC-19

### Source spans without requirements

- SRC-2 · The heading names the idea.
```

Use comma-separated span IDs after the final ` · cites: ` delimiter. Each uncited span gets one specific, nonblank reason, or use `- none` when no such spans remain. A span cannot have both a citation and a disposition. The producer attests that **every separately stated outcome** in each cited span has a row. Give separable outcomes their own rows, citing the same span as needed. A row for depleted fuel alone leaves the requirement for the Kettle as exclusive fuel unrepresented. The check verifies citation accounting and cannot detect that semantic omission. Reviewers use the verbatim source to evaluate the projection.

Use section-aware extraction for requirement IDs and preserve the legacy indented-row reader. A `B<n>` in Requirements and a human-approved `S<n>` in Human scope changes retain their existing indexing roles. The grader gets the existing ID/text index with citation metadata removed and keeps the verbatim source as authority. Span IDs and dispositions carry no scope authority. Keep existing section-based legacy consumers interoperable, and test the amendment check with a real `S1` next to `SRC-1`.

An attended brainstorm can ask clarifying questions. An answer may clarify a row grounded in the frozen launch text. Newly approved scope outside that text uses the existing person decision and S-row record, which names the actual approval source. It stays outside the v1 launch citation check. The same rule applies to later human changes. A narrowing cannot be represented as a non-requirement disposition for a requirement in the frozen text.

## Submission, delivery and handback

At `validate` and `done`, the named `baseline-source-coverage-v1` check uses submission-time observations of the reported commit’s root spec and the file at the delivered path. Verify the commit is the integration worktree HEAD and the delivered file matches its spec blob. Check that the v1 baseline sections and rows satisfy the grammar above. Report malformed or duplicate IDs, unknown span IDs, missing reasons and all uncovered IDs. An empty goal needs no citation contract.

The accepted brainstorm carries the verified commit, whole-spec digest, and launch-baseline digest. The delivery edge writes those identities plus the frozen source digest to `records/baseline-source-v1/accepted.json` for later readers. This keeps the existing DesignResult shape compatible with pre-v1 journals. Before creating or decomposing the root epic, verify the delivered file still matches the checked blob. Verify the manifest against the accepted brainstorm and the frozen source before entering Decompose. At issue, verify the snapshot digest again and bind its path as the sole spec input. Use the maintained worktree path for pre-v1 baselines. Later scope grading compares the unchanged launch baseline against the checked identity and builds its packet from the same bytes it reads for that comparison. The comparison excludes separately approved S rows and permits changes to the spec body. A legacy baseline already accepted before adoption keeps its recorded status and has no v1 coverage claim.

A submission with uncovered spans or a dirty spec uses the normal refusal path. The first refused `done` reissues `RootBrainstorm` with the bounded diagnostic. The producer repairs the same spec, commits it and uses `validate`, which spends no attempts. The second refused `done` stops before root creation or decomposition. A transport or delivery failure takes a distinct immediate stop and names what could not be read or matched. The design child propagates a baseline-specific stop class and locator to both entry points. Parent terminal output names `super-design/RootBrainstorm`, the source record, and where to find the submission diagnostic. To recover, read the full diagnostic, restore the expected file or repair the citations, then resume from the checkpoint before brainstorm acceptance. Preparation failures name the preparation phase, size limit or source path. Delivery failures name the checked identity and snapshot location.

```text
Baseline source coverage is incomplete. Cite each uncovered span on the B rows
covering its outcomes, or record a specific reason under Source spans without
requirements. Read the complete diagnostic using the source record and submitted
commit below. Commit the corrected spec and validate before resubmitting.
```

Use the `v1` suffix for both the parser and named check. Bump the check identity for an incompatible rule change so the definition fingerprint changes even when the change is in a function body. On adoption while brainstorm is still pending, derive spans from the original Goal even when the old child input lacks a source record. If adoption resumes a brainstorm whose source record predates v1, rewind to the start of root design so preparation republishes the original Goal before the next v1 issue. Previously accepted submissions are carried without replaying the check. Verify all four entry definition hashes and coordinate regeneration of the affected inventories with sw-42zv.

## Regression coverage

Keep the byte-identical r17 goal and untouched B1–B6 from commit `6adff2fb2aa9f348b238c28dc49cbd3e0121493a` as source fixtures. A test candidate built from those rows accounts for the other spans and leaves the real wrapped Kettle span absent. Submit through `RootBrainstorm` and assert the actual Kettle text is locatable, both refused attempts precede any tracker write or decomposition, and exhaustion is visible through both parent entries. Assert that `validate` leaves attempts and state unchanged, the dirty delivered file is refused, and the corrected committed B row is visible to the accepted-requirements reader. Use a separate partial-citation fixture to demonstrate what the accounting check cannot detect when the same span is cited only for depletion.

Table-test the same splitter through issue and check with CRLF, wrapped list items and quotes, CJK terminations, abbreviations, nested and unclosed fences and inline spans, and long punctuation-free text. Exercise complete paging, the byte limits and corresponding early handbacks. Reuse the scope-grader index interface and check its B/S view on the mixed-namespace fixture.
