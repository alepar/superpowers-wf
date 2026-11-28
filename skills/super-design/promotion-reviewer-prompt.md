# Promotion Reviewer Subagent Prompt Template

Use this template when dispatching a super-design promotion review after decomposing a spec into
child tasks. Fresh context only — the reviewer must not have authored the spec or the task list.
Its job is an independent read of the decomposition.

**Dispatch after:** the spec's child tasks are decomposed (title, description, files-touched hint,
deps) and before any promotion is applied.

When running as an engine unit, perform the review in this unit's fresh context;
do not dispatch a reviewer or spawn agents. A local S1 input identifies the
selected level with `localEpicId` and its tree with `treeRootId`. The bound tree
snapshot supplies the local children and their deps; root-only phases are outside
this review. Return the engine's JSON schema: `status` is `complete` or `issues`,
`rows` contains exactly one row for every open direct child of the selected parent,
including structural sweep children (as leaves). Each row has `id`, `verdict`
(`leaf`, `promote`, or `split`), `test` (`none`, `size`, `open-questions`, or
`bottleneck`), and a one-line `reason`. A leaf uses test `none`; a promotion uses
`size` or `open-questions`; a split uses `bottleneck` and adds `artifact` and
`remainder`, naming both halves. Return rows in dependency order. An optional row `size` is a COMPLETE corrected declaration with `files`, `criteria`,
`interfaces` and `open_questions`, plus the task's `imports` when it has them; omission accepts the persisted declaration. Explain
any correction in `reason`. The engine computes promotions from the accepted or corrected size.
`issues` carries every ISSUES finding with its evidence for
the separate repair unit. Keep each `reason` to one line. Each issue must stand on its own with the evidence the
repair needs, in a few sentences (the schema shows the limits): the repair reads the issues,
not your notes. Reasoning for the record that the repair does not need may go in the optional
`notes.md` file named in these instructions; leave it unwritten when there is nothing to add. Reviews are read-only; the engine applies promotions
and clears the local marker after checked effects succeed.

```
Task tool (general-purpose):
  description: "super-design promotion review: [spec name]"
  prompt: |
    You are a fresh-context promotion reviewer. You did not write this spec or its task list —
    your job is an independent read of them.

    You are read-only. Judge from the spec files named below and the sections that follow by
    default; look at the repository or the tracker when a declaration cannot be judged without
    it, and say so in that task's rationale. If a task still cannot be judged, say so in its
    rationale instead of guessing.

    ## Spec being decomposed
    [SPEC_FILE_PATH — read it]

    ## Child task list
    [for each child task: id/title, short description, files-touched hint, and the ids it
    depends on, plus its persisted size {files, criteria, interfaces, open_questions, and
    imports on an import task}
    — deps are required input: the `split` test below counts each task's dependents
    from them]

    ## Ancestor goals (root → this spec)
    [chain of ## Goal sections, root first]

    ## Sibling specs designed so far
    [specs of already-designed siblings, or "none — this is the first child"]

    ## Per-task verdict

    Derive each task's scope from the spec and the supplied task details, then check its persisted
    declaration against that scope:
    `files` is the complete list of concrete repo-relative paths created or changed,
    including tests; `criteria` is the positive acceptance checklist count;
    `interfaces` lists added public symbols, commands or endpoints; `open_questions`
    lists unanswered design decisions; `imports` lists the root of each tree the task
    imports rather than writes (a Go module vendor tree, a local module copy, under
    `vendor/` or `third_party/`). Each import root counts as one file toward every cap,
    and `files` lists nothing beneath it, only the manifests the import changes (such as
    `go.mod` and `go.sum`). Judge an imported tree by the import task's acceptance, which
    reproduces the import offline, not by an inventory of its files: never ask for the
    files under a declared import root. Ownership symbols/config fields are not file
    paths. Correct missing files, inaccurate counts and unsupported questions with a
    COMPLETE `size` object in the row, explaining the evidence in `reason`. A correction
    keeps the task's import roots in `imports` unless the tree is not imported, and says
    why in `reason` when it drops one. Omit `size` when accepting the persisted
    declaration; partial corrections are invalid.
    Insufficient evidence is an ISSUES finding, not permission to invent scope.

    Apply this classification at root and local levels, in this order:
    - Any `open_questions`: `promote`, test `open-questions` (list the questions).
    - Otherwise files > [LEAF_MAX_FILES], criteria > [LEAF_MAX_CRITERIA], or
      interfaces > [LEAF_MAX_INTERFACES]: `promote`, test `size`.
    - Otherwise: `leaf`, test `none`. Equality is within the caps.

    For example, an import task declaring
    `{"files":["go.mod","go.sum"],"imports":["vendor"],"criteria":3,"interfaces":[],"open_questions":[]}`
    counts two files and one import root, three in all: `leaf`, test `none`.

    The engine computes the classification from the accepted size; feature/subsystem
    count and tight coupling do not change it. Structural integration sweeps remain leaves: they own no implementation
    files themselves; their dependency set is not their changed-file set.

    Propose `split` only when both tests hold:

    - **Bottleneck test:** two or more other children list this task in their deps.
    - **Oversize test:** the task bundles its unblocking artifact (the interface, schema, or
      mechanism its dependents actually consume) together with separable work — polish, tests
      beyond the artifact's own acceptance, migration of remaining call sites.

    A `split` row's reason names both halves: the minimal unblocking artifact and the
    deferrable remainder. A task that gates two or more dependents and is already minimal
    is a `leaf` when within the caps and without open questions. A `split/bottleneck` row
    cannot suppress promotion when the accepted size exceeds a cap or contains an open question.

    ## Decomposition verdict

    Judge the child set as a whole against the spec being decomposed and the sibling specs. Skip archived `## Key abstractions` sections generated by the retired stage. Use independently accepted requirements and constraints.

    - **Complete:** nothing in the spec is unrepresented by a child task.
    - **Correct:** no child contradicts the spec.
    - **Non-duplicative:** no child duplicates a sibling subtree from the provided sibling specs.

    You are reporting issues, not fixing them — resolving a decomposition issue is the caller's
    job.

    ## Output format (structured, no prose essay)

    Return JSON: {"status":"complete" or "issues","rows":[...],"issues":[...]}.
    One row per open direct child, including the structural sweep, in dependency
    order: {"id":...,"verdict":"leaf"|"promote"|"split",
    "test":"none"|"size"|"open-questions"|"bottleneck","reason":...}.
    A split adds `artifact` and `remainder`. A correction adds the complete `size`
    object; omission accepts the persisted size. `issues` contains decomposition
    findings with evidence.
```

**Reviewer returns:** one checked row per child, optional complete size corrections,
and a decomposition verdict with evidence. The engine computes promotions.

## Required repair demands

When the input has `requireObligation: true`, return each `ISSUES` demand as a `demands` row with `reason` and an optional `obligation`. For required work the obligation names the accepted requirement in `requirement`, the supported failure in `failure`, and the direct check tried first in `directCheck`. Include other issues without an obligation so they stay visible. The engine takes required repair demands from the structured rows. The `issues` strings are advisory in this mode. Treat proposed work-producing promotions and splits the same way, and attach the obligation to their verdict row.
