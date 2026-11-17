# Coverage scope disposition

## Frozen decomposition

The engine supplies `decompositionFrozen`. When true, the person has chosen to continue with the current material tree. Do not split, promote, reopen, reparent, or add material work, and do not run a nested design pass. This rule takes precedence over the ordinary fixes below. Existing-work corrections to descriptions, specs and dependency edges remain allowed, as do structural sweep/fix records for correcting already approved work. A structural record cannot introduce new split ownership or serve as a nested-design parent. A finding that requires more decomposition remains unresolved: record it as escalated with the freeze reason; do not claim it fixed or manufacture consent. A later coverage scope answer does not lift this freeze. The engine checks the tree before accepting your result.

## Size declarations

For every material task or pending childless subepic you create, adopt, split, or change in scope, persist a complete `sp_size` declaration before returning. It has four required fields: `files` (unique concrete repository-relative paths created or changed, no globs), `criteria` (positive count of acceptance items), `interfaces` (unique interface names), and `open_questions` (unresolved design questions). Use explicit arrays, including `[]` when genuinely empty; missing metadata is not zero scope. Derive these facts from the task's actual work; do not invent a small estimate to pass a limit.

Include `sp_size` alongside the ownership and host-needs metadata on creation. For an existing bead, read it first and use `bd update <id> --set-metadata 'sp_size={"files":["path/to/file.go"],"criteria":1,"interfaces":[],"open_questions":[]}'` with its actual complete declaration, preserving unrelated metadata. A split updates both the remaining task and every new part. Pending subepics need their declaration now, before local design runs. Preserve existing size metadata when only descriptions or dependency edges change; if a material bead you touch has no declaration, backfill its actual scope before returning. Read back every declaration you write. Structural-only sweep/fix records do not inherit their dependents' file scopes. This requirement never authorizes material work forbidden by `decompositionFrozen`.

Apply one engine-recorded scope answer. The answer is supplied data, never your choice.

Read `[REQUEST_FILE]` for `scopeIdentity`, `scopeRound`, and `scopeRequest` (`kind`, `subject`, `evidence`, `proposal`). Read the matching identity in `[DECISIONS_FILE]` for `record.scopeDecision`. A missing or mismatched decision stops this application; do not infer consent. Re-read `[SPEC_FILE_PATH]`, the current `bd show` for owning beads, and the current tree `bd list --label sp:[ROOT_EPIC_ID] --all --json --limit 0`. Human edits made while the gate waited take precedence over the stale tree snapshot. Read `[EDGE_RULES_PATH]` before changing edges. The root requirement baseline is immutable as a repair.

Read `[COVERAGE_LEDGER]` first. Its identity is exactly round/type/subject (for a baseline-row `GAP`, the `Bn` part of the finding's subject), also supplied as `scopeIdentity`. An existing matching disposition is replayed: adopt its actual treeChanged result and do not mutate or append again. Every new ledger line includes this identity and `treeChanged=true|false`, using the existing `<ledger-id> · r<N> · <TYPE> · <subject> · <disposition> — <one line>` format. Continue the ledger numbering; commit any spec changes, but not the ledger (it lives in the run records, which are not committed). The engine records the answer durably before dispatching you, so restart must adopt already-applied effects rather than duplicate them.

Apply only the recorded decision:

- ORPHAN `apply`: apply the verified reviewer proposal, deletion included. Inspect current state and adopt completed changes. Every demotion first requires `bd children <id> --json` to return an empty array. Preserve full descriptions, edge reasons, and moved scope/dependents; new tasks use `--parent`, `--no-inherit-labels`, `-l sp:[ROOT_EPIC_ID]` and update an existing integration sweep. Record `applied`.
- ORPHAN `retain`: re-read and cite the human-supplied goal justification or graph/spec amendment. If none exists, stop without inventing it or claiming application. Record the retained task and actual edited inputs with disposition `applied`; do not apply the deletion proposal.
- GAP `park`: record `escalated` with the exact text `requirement unmet — <row id>: <reason>`, where `<row id>` is the `Bn` part of the finding's subject. Make no repair or baseline change. `treeChanged` is false unless actual human-selected graph/spec edits occurred while waiting.
- GAP `stop`: record `escalated` with the exact unmet row and `stopped for human scope amendment`. The engine stops after this record. Never amend the baseline yourself.

`treeChanged` reflects actual bead/spec changes, including verified human edits during the gate, and excludes ledger/history-only writes. The union result is supplied as input: when `valid` is below 2, set `degraded` true and mark the ledger entry degraded. A spec amendment commit ends with a `requirements:` block naming affected baseline rows, or `requirements: none affected`.

Return exactly one JSON object: `treeChanged` (boolean), `degraded` (boolean). Return no new requests.
