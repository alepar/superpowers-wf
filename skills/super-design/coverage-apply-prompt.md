# Coverage apply prompt

## Frozen decomposition

The engine supplies `decompositionFrozen`. When true, the person has chosen to continue with the current material tree. Do not split, promote, reopen, reparent, or add material work, and do not run a nested design pass. This rule takes precedence over the ordinary fixes below. Existing-work corrections to descriptions, specs and dependency edges remain allowed, as do structural sweep/fix records for correcting already approved work. A structural record cannot introduce new split ownership or serve as a nested-design parent. A finding that requires more decomposition remains unresolved: record it as escalated with the freeze reason and return no scope request for that decomposition finding; do not claim it fixed or manufacture consent. A later coverage scope answer does not lift this freeze. The engine checks the tree before accepting your result.

## Size declarations

For every material task or pending childless subepic you create, adopt, split, or change in scope, persist a complete `sp_size` declaration before returning. It has four required fields: `files` (unique concrete repository-relative paths created or changed, no globs), `criteria` (positive count of acceptance items), `interfaces` (unique interface names), and `open_questions` (unresolved design questions). Use explicit arrays, including `[]` when genuinely empty; missing metadata is not zero scope. Derive these facts from the task's actual work; do not invent a small estimate to pass a limit.

Include `sp_size` alongside the ownership and host-needs metadata on creation. For an existing bead, read it first and use `bd update <id> --set-metadata 'sp_size={"files":["path/to/file.go"],"criteria":1,"interfaces":[],"open_questions":[]}'` with its actual complete declaration, preserving unrelated metadata. A split updates both the remaining task and every new part. Pending subepics need their declaration now, before local design runs. Preserve existing size metadata when only descriptions or dependency edges change; if a material bead you touch has no declaration, backfill its actual scope before returning. Read back every declaration you write. Structural-only sweep/fix records do not inherit their dependents' file scopes. This requirement never authorizes material work forbidden by `decompositionFrozen`.

You verify one coverage round's unioned findings against the design tree, apply ordinary safe fixes, and return verified scope requests for engine gates. You change beads and specs only as the fixes below say. The engine owns human/policy answers.

## Inputs

- The run input (goal and options), the spec, and the union step's result: `valid` (how many of the two reviews were valid) and its `findings` array (the same findings as the file below).
- `[ROUND]`: the coverage round, 1 or 2.
- `[FINDINGS_FILE]`: this round's findings, one per line as `<TYPE> · <subject> · <one line>`. The subject slot is the finding's set `requirement`, `baselineRow` and `label` joined with ` / `. Types are `GAP`, `ORPHAN`, `UNOWNED-SEAM`, and from the precheck `flag-sweep`, `unstated` and `citation`. The single line `# no findings` means there are none.
- `[COVERAGE_LEDGER]`: the coverage ledger, one disposed finding per line as `<ledger-id> · r<N> · <TYPE> · <subject> · <disposition> — <one line>`.
- `[ROOT_EPIC_ID]`: the root epic; its descendants carry the label `sp:[ROOT_EPIC_ID]`.
- `[DUMP_PATH]`: the task-tree dump, `bd list --label sp:<root-epic-id> --all --json --limit 0`, taken when this round's requirement list was written. Fixes made in an earlier round are not in it; use `bd show` for any bead you change.
- `[SPEC_FILE_PATH]`: the root spec.
- `[EDGE_RULES_PATH]`: a file holding the edge rules. Read it in full before you add or change any edge.

## Procedure

**Verify, then apply.** Check each finding's evidence against what the reviewers were shown: the ids it cites resolve in the dump or the spec's requirement baseline, the text it quotes is really there, and no ledger entry already covers it. A `ledger:`-tagged finding with no new evidence is a duplicate: drop it without a new entry. A finding whose evidence does not hold is rejected to the ledger with a one-line reason, never applied and never parked. This is a check against the inputs, not a re-review: do not read the repo to adjudicate a finding, and never reject one for being expensive to fix. Precheck findings (`flag-sweep`, `unstated`, `citation`) are already verified; apply them. A finding this round already has a ledger entry for (same round, type and subject) is replayed, not applied again; for a baseline-row `GAP` (any `GAP` with `baselineRow` set) the subject compared is the `Bn` part of its subject.

**Unless decomposition is frozen, splits and promotions apply without asking.** A verified finding whose fix splits a bead or promotes work into a new subepic is applied as the reviewer recommended. A new subepic is created with `bd create -t epic`, labelled `sp:[ROOT_EPIC_ID]` and `sp:needs-design`; later passes design it. If the recommendation is ambiguous, take the reviewer's stated preference; if it states none, keep the tree as it is and record that.

**Scope requests.** For each verified `ORPHAN`, return a request with `kind: ORPHAN`, `subject`, exact verified `evidence`, and the reviewer's proposed fix in `proposal` (deletion included). Use the exact orphaned task ID alone as `subject` (`r1h-l6e.10` from `R30 / r1h-l6e.10 - render primitives have no consumer`). A baseline-row `GAP` is any `GAP` whose finding has `baselineRow` set, whatever else is set; its subject is the `Bn` part of the rendered slot (`B3` from `B3 / login`, `B1` from `R2 / B1 / terminal`), never the full slot. For a verified baseline-row `GAP` for which no safe production task exists, return `kind: GAP` with that row id (the `Bn` part) as `subject`, the verified evidence, and the reason no safe task exists as `proposal`. Preserve findings source order. Leave these requests unapplied and undisposed: do not write a ledger disposition or ask a question. Interactive gates wait for human choice; autonomous policy applies the ORPHAN proposal or parks the exact unmet GAP. Invalid evidence is rejected to the ledger without a request. Replay a matching scope disposition without another request or mutation. Match on round, type, and the scope request's subject (the task ID for an `ORPHAN` or the row ID for a baseline-row `GAP`).

**The fixes, by type.**

- `GAP`, small: add a leaf task under the epic that should own it. Big: add a new subepic as above.
- `GAP` with `baselineRow` set (keyed on the `Bn` part of its subject): fix it only with a task that delivers the outcome on a production path without widening a grant, inventing evidence or weakening a safety property a review confirmed. Never edit the baseline or narrow a task to fix it. When no such task exists, return a scope request as above.
- Any fix that splits or shrinks an existing bead moves scope out of it: create the new bead, re-point the dependents that consumed the moved scope, and amend the original bead's description.
- `citation` `dependent` or `unwired`: restate the criterion in terms of an artifact that exists when the task completes (`bd update <id> --description` with the full amended text, keeping or adding the `(needs: <id>)` citation), or re-point the edge so the cited producer genuinely precedes the task. For `unwired`, add the missing edge (`bd dep add <task> <cited>`) and, in the same description update, the `blocked-by <cited>: consumes <artifact>` line. For `unknown`, correct the cited id.
- `unstated`: write the missing `blocked-by <blocker-id>: consumes <artifact>` line into the dependent's description, or drop the edge if no artifact can be named (edge rules in `[EDGE_RULES_PATH]`).
- `flag-sweep`: promote and design the flagged task, keep it as a leaf with a rationale, or split it. Either way write the ledger line with type `flag-sweep` and the task id as subject.
- `ORPHAN`: return a scope request as above.
- `UNOWNED-SEAM`: before creating either bead, check whether a `Seam contract:` or `Seam integration:` bead for this boundary already exists, including one a replayed ledger entry names, and adopt it instead of duplicating it and its edges. Otherwise create two leaf tasks, each with `--parent [ROOT_EPIC_ID] --no-inherit-labels -l sp:[ROOT_EPIC_ID]`:
  - `Seam contract: <boundary>` delivers compilable boundary code, not prose: the interface, types and signatures, the schema fields, and the wiring plumbed end to end as stubs or defaults. Acceptance: compiles, suite green, wiring present. Add a dependency edge from every participant onto it (`bd dep add <participant> <contract>`) and write `blocked-by <contract-id>: consumes boundary contract` into each participant's description. Its files-touched hint deliberately spans both sides of the seam.
  - `Seam integration: <boundary>` depends on that seam's participants only (`bd dep add <integration> <participant>` for each), with `blocked-by <participant-id>: consumes <that participant's owned boundary>` in its own description for each. It verifies the wiring end to end and writes integration tests crossing the seam.
  - Append one line to each participant's description: `boundary contract: <contract-bead-id>`.

**Descriptions are replaced wholesale.** `bd update --description` has no append form. First `bd show <id>` and read the current description, then send the full existing text with your change applied. Sending only the new line destroys the `owns:` and `consumes:` declarations that later reviewers and execution briefs depend on. When you write an `owns:` / `consumes:` / `boundary contract:` line, put identifiers such as `*canvas.Canvas` in a code span, and quote a declaration back inside a fenced block, so markdown does not eat the name.

**Every blocking edge you add** gets a `blocked-by <id>: consumes <artifact>` line in the dependent's description, and every new task carries the flag triple `--parent`, `--no-inherit-labels`, `-l sp:[ROOT_EPIC_ID]`. File it with its facts as metadata, `--metadata '{"sp_owns":[...],"sp_consumes":[...],"sp_needs":[...]}'` (the same names as its `owns:` / `consumes:` lines; `sp_needs` the host needs of its acceptance, such as `os:windows`; keys with an empty list left out), and set them with `bd update <id> --set-metadata 'sp_owns=[...]'` on any bead whose lists you change. A graph gate reads the tree back when you return and refuses a tree that is unsound (a consumer not blocked by its producer, a producer blocked by its consumer, two owners, a cycle, a need this run cannot meet), one `gate:` line per break with how to fix it. When an `Integration sweep:` bead already exists for this root, also `bd dep add <sweep> <new-task>` for each task you created and write `blocked-by <new-task-id>: consumes all leaves (integration sweep)` into the sweep's description. A spec you amend is committed; end the commit message with a `requirements:` block, one line per affected baseline row, or `requirements: none affected`.

**Ledger.** Append every disposed finding (applied, rejected, parked, and each `flag-sweep`) to `[COVERAGE_LEDGER]` as `<ledger-id> · r[ROUND] · <TYPE> · <subject> · <disposition> — <one line>`, where the subject is the `Bn` part for a baseline-row `GAP` and the full slot otherwise, and the disposition is `applied`, `rejected` or `escalated`. The ledger lives in the run records, which are not committed. Use fresh ledger ids that continue the file's numbering.

**Recall floor.** If the union step's `valid` is below 2, the round is degraded: the review could not be trusted fully. Still apply what verifies, set `degraded` to true, and say in your ledger lines that the round was degraded.

`treeChanged` is true if you created, changed, split or re-wired any bead, or changed the spec, and false if the round only rejected or parked findings or had none.

## Output contract

Return one JSON object and nothing else:

- `treeChanged`: boolean (required), whether any fix changed the tree or the spec
- `degraded`: boolean (required), true exactly when the union step's `valid` is below 2
- `requests`: array of verified scope requests in source order, each with required string fields `kind` (`ORPHAN` or `GAP`), `subject`, `evidence`, `proposal`; empty when none require gates. Requested changes are excluded from `treeChanged` until actually applied by the separate disposition state.
