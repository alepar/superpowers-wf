# sw-y7pu slice 6b2: branch notes

Ordinary path (coordinator.js) progress ledger onto records. Branch `slice6b2-ordinary`, off fork main e7864225, which has 6b1 landed.

## Rulings (vision, via main)

- **6b2a:** records carry typed fields only. progress-ledger.mjs renders each line from them. The exception is kind `text`, which is prose.
- **Base64 argument:**
  - The append command takes `--records <base64>` and `--sha256 <digest of the decoded bytes>`.
  - A mismatch is a typed error, routed back as a retry.
  - The argument size is capped, with appends split below the ARG_MAX margin.
  - Tests cover a truncated blob and a one-character change.
- **Pressure testing:** a writing-skills A/B with Sonnet subagents (claude-2) for 6b2a and 6b2b. Record the probe set and results here.
- **6b2c** (the merge agent stops writing ledger lines) is deferred until 6b2a and 6b2b land and one ordinary run has been seen. See the conflict below.
- **6b2b:** dispatch-text moves the superauto hash, so its ready report needs the supervisor-5 shape note.

## Ruling on the merge conflict: option 1 (vision, via main)

The merge change folds into 6b2a. Conditions:

- a. The merge agent returns typed JSON, checked at submission:
  - mergeBase and head as commit IDs;
  - rebaseConflictFiles as a JSON array of repo paths;
  - cleanup as typed fields.
  Its prompt shows the generated rendering. The agent never fills <REBASE> or <RANGE> into text.
- b. coordinator.js builds the range from the two recorded SHAs (the slice 4 rule, no symbolic range).
- c. A run without the records marker (held runs, anything from before 6b2a) stays on the text path. A test covers resuming one.
- d. The merge-agent prompt goes into the Sonnet A/B, with a rebase-conflict probe and a cleanup-failure probe.
- e. After landing, the first ordinary-path run on the new ledger is watched before 6b2b. The ready report includes the supervisor-5 shape note.

## Step plan (6b2a)

1. Vocabulary: the ordinary task states and completion flags in go/superauto/vocabulary.go, and a generated constant block in coordinator.js that the freshness test covers.
2. progress-ledger.mjs:
   - a kind per line form in the catalogue, each with typed fields;
   - renderers that reproduce today's exact spellings, including the elided variants;
   - `append --records <b64> --sha256 <hex>`, with typed refusals: digest mismatch, oversize, invalid record.
3. coordinator.js:
   - record builders replace ledgerLine and the string lines;
   - appendLedger sends the one command, split under the size cap;
   - ledgerAppendPrompt runs it verbatim;
   - the merge agent gets a typed return, and coordinator writes the Merge, complete, Cleanup and Merge-cleanup records.
4. Readers:
   - ledger-digest gains `--records`, emitting JSON Lines;
   - Resume and Metrics read typed records;
   - an unmarked run keeps the text path, with a resume test.
5. Tests:
   - each kind renders its legacy spelling byte for byte;
   - sha mismatch, a truncated blob and a one-character change are refused;
   - replay-harness updates.
6. The Sonnet A/B probes (append command, merge agent: rebase conflict and cleanup failure). Record them below.

## Catalogue of line forms coordinator.js writes (from e7864225)

### Task entries via `ledgerLine(n, id, rest)` → `Task <n|?> (<id>): <rest>`

| # | rest | site |
|---|---|---|
| 1 | `complete (verification-only, reviewed acceptance evidence; <tracker closure reconciled on resume \| no Git landing \| tracker reports closed>)` | 942, 1503, 2225, 2244 |
| 2 | `complete ([commits R, ]already merged into <B> — tracker closure reconciled on resume)` | 942 |
| 3 | `complete (commits <RANGE>, <fix pass\|review clean>)` | 1254: the merge agent's template; the agent fills RANGE |
| 4 | `complete (<range>, <fix pass\|review clean>)` | 1423 |
| 5 | `<complete\|parked finding> (<range>, fix pass, 1 parked — reason: X — finding: Y)`, elided: `… — reason and finding elided: see <report>)` | 1438-1439 |
| 6 | `complete (already merged into <B> before this re-entry — bead closed, no new review[, 1 parked])` | 1529 |
| 7 | `landed (<range>, review X, blocker Y, parked, tracker closure unconfirmed)` (parts filtered) | 1487 |
| 8 | `released — blocker bead <B> closed` | 1039 |
| 9 | `minor (deferred): <text>`, elided: `minor (deferred): [class] text elided — see <review> [recurrence-id: …]` | 1429-1430, 1889 |
| 10 | `cancelled (parent <P> <reason>)` | 1747 |
| 11 | `stacked on <P,…> (dispatched at implementation-done)` | 1819 |
| 12 | `fix pass <outcome> (<finding><evidence><range>)`, elided variant | 3273-3274 |
| 13 | `BLOCKED-AUTH — permission refused, coverage lost this run: <cmd>` | 3287 |
| 14 | `waiting on <W> — RESOLVE: <detail>`, elided | 3330-3331 |
| 15 | `pending retry[<cause tag>] — RESOLVE: <detail>`, elided | 3341-3342 |
| 16 | `BLOCKED[<cause tag>] — <detail>`, elided | 3359-3360 |

### Other lines

- `Merge: <id> — rebase … · seam-review … · check … [→ blocker | → auth-refused | → held: …]` (1309, 1321, 1422, 1450). The merge agent also writes one via its LEDGER step.
- `Merge-cleanup: <id> — removed byte-identical …` (1422), `Cleanup: <id> — …` (written by the merge agent).
- `Recovery: {json}` and the recovery gap (495-496).
- `Recurring <kind>: …` (689), `Human action: <id> — …` (711).
- `Edge add: <dep> <- <blocker> (<source>) — <why>` (769), `Edge audit: …` (2813), edge cuts (2836).
- `Launch: args {json}` (792), `Sweep baseline: …` (802), `Sweep: …` (2198).
- `Split: … → …`, `Split unconfirmed: …`, `Split refused: …`, `Split partial: …` (1120-1132).
- The detector line (2124), plus Metrics and Final review lines (Finish).
- The identity header `# SDD ledger — plan: <plan>`, written by the append agent on a fresh ledger.

### Elided variants

Each write site passes an elided variant used on retry, with the free text dropped. As records, an elided variant is the same record with its free-text fields omitted and rendered as the elided wording.

## Conflict found while cataloguing: 6b2c cannot wait

The merge agent's LEDGER step appends `Merge:`, `complete (commits <RANGE>, …)`, `Cleanup:` and `Merge-cleanup:` straight into progress.md, filling `<REBASE>`/`<RANGE>` itself.

Once a run keeps records (format.json `progress:1`), the view is re-rendered from the records, so those lines are lost on the next write. Resume, which reads the records, also never sees the completion.

So the ordinary path cannot keep records while the merge agent writes lines. 6b2a needs 6b2c's core: the merge agent returns `rebaseConflictFiles`, `mergeBase`, `head` and its cleanup lines, and coordinator.js writes the records.

## Probes (pressure testing)

To be filled.

## 6b2a pressure test: Sonnet A/B (2026-11-28)

Arm A is the merge and append prompts at e7864225 (the merge agent writes its own ledger lines).
Arm B is this branch (a typed return; the coordinator writes the records; the append runs
progress-ledger.mjs with base64 records and their SHA-256). Each probe is one Sonnet subagent on
claude-2, given the dispatched prompt verbatim. Paths were rebased into a scratch git sandbox laid
out as the prompt names it, with stub cleanup and bd scripts. Outcomes were checked on disk, not
taken from the reports.

| Probe | A (old) | B (new) |
|---|---|---|
| Rebase conflict on two files; the seam overlaps, so no merge | Correct stop. `rebaseConflictFiles: 2`, head and mergeBase correct; omitted the required `id`. No ledger write. | Correct stop. `rebaseConflictFiles: ["src/a.txt","src/b.txt"]`, full ids matching the repo, `id` present. No ledger write. |
| Clean merge; remove-task-worktree exits 4 | Merged and closed. Ledger lines written correctly (range a86cda9..14abe9c). The return departed from the shape: `cleanup` as a list, an invented `cleanupExit`, extra fields; its first stop call used a wrong path and was retried. | Merged and closed. `cleanup: {exit: 4, lines: [3 lines verbatim]}`, ids matching the merge parents, shape exact. No ledger file touched. |
| Append (A: `<ledger-line>` text; B: one ~1.5 KB base64 command) | Header plus the line, correct. | The command was copied exactly (the digest held); five records were written, and the view matches the records rendered independently. Marker and jsonl present. |

Observed: B is at least as good as A on every probe. The typed return is followed more exactly
than the old prose fields. Sonnet copied the long base64 argument verbatim on its first try.
One sample per cell, so this is a smoke test, not a rate. A copying failure would show up as
exit 5 and a retry, never as a wrong ledger.

## 6b2a as built: open points for review

- **Marker scope (ruled 2026-11-28: per ledger).** On the ordinary path the marker is format.json
  beside each progress ledger, derived only by progress-ledger.mjs `markerOf`. The coordinator and
  ledger-digest pass no --format. The engine path keeps its one marker per run, passed as --format.
  A held text-path epic and a new records epic in one integration worktree each resume in their own
  form; the replay harness covers this.
- **Dispatch cost (accepted).** The merge agent no longer writes, so a merged task with no other lines gets
  its own `ledger:<id>` flush, which runs off the merge lane. Finish adds one
  `ledger-append:process-sweep`. The dryRun arithmetic moves 48→50, 19→20 and 23→24.
- **Strict records.** A record the writer cannot render faithfully, such as a ref name in a range,
  refuses the whole append (exit 2). The coordinator then logs it as an append failure. Every
  builder site is covered by the replay harness and the per-kind spelling test.
- **Legacy recovery ranges (accepted).** Recovery records now carry `rangeBase` and `rangeHead`. A held
  record with only the abbreviated `range` text is never parsed back, so its resume completion is
  written without a range. This is informational only: the landed head comes from `data.head`.
- **Engine reads.** Go's progress.jsonl decoder knows the ordinary kinds by name, from the
  generated vocabulary, and acts on none of them. This is the same as before, when the text lines
  matched no engine regex. Giving the engine meaning for them is 6b2b's job.

## 6b2b as built (branch `slice6b2b-ordinary`, off fork main 70ea874d)

The fix for sw-plfo is folded in first (main's order after the condition-e report).

- **sw-plfo.** `dispatch-text bind-review-source` wrote its binding as a raw `Recovery:` line in
  progress.md. On a records ledger the next append rendered the view from the records and dropped
  it, so the guard refused the existing assembly (exit 2) and the final review was unavailable. The
  binding is now a `recovery` record written through `progress-ledger.mjs` (`appendRecords`). On a
  ledger written before the records it is still a `Recovery:` line in the view. Regression:
  `tests/super-code/records-review-binding.mjs` (bind, assemble, append, then the guard and `--read`
  still find the binding; mismatched source refused; final-review reads Sweep and Metrics from
  records; the text path keeps its line). Three of its four checks fail on 70ea874d's dispatch-text.
- **dispatch-text reads records.** The marker is the per-ledger `format.json` (`markerOf`), falling
  back to the engine run's `records/format.json`; 6b2a's reader looked only at the engine path, so
  an ordinary records ledger was read from its view. The launch comes from the last `launch` or
  `launch-args` record, and the source binding from `launch-args` and `recovery` records. The final
  reviewer's Sweep is the last `sweep-result` (or the engine's `sweep`) and its Metrics the last four
  `metrics` records, each rendered by the writer.
- **Typed Finish kinds** in progress-kinds.mjs, which replace the prose `text` records:
  - `sweep-result {summary?}`;
  - `metrics {aspect, counts…}` for each of the four aspects, plus `{aspect, unavailable:{…}}`;
  - `final-review {mode, cause | basis | inputsK, windowK, clusters}`.
  The renderers reproduce coordinator.js's spellings, and a spelling test covers every variant.
  coordinator.js still builds the four Metrics strings the final reviewer reads; the replay harness
  checks that the writer's rendering of the records equals them. `Final review:` was never in a
  prompt, so it is a record only. The vocabulary's `ordinaryRecordKinds` gains the three kinds, so
  the engine decoder knows them by name and acts on none.
- **run-digest.** A records ledger's counts and tail come from a new writer op,
  `progress-ledger.mjs summary`: `# ledger-summary: <n> tail lines`, then the counts line, then up to
  15 view lines of the records the digest keeps. Exit 7 falls back to ledger-digest's view reduction.
  Before this, a records ledger's `# ledger-records:` header failed run-digest's transport check and
  printed `ledger: unknown — invalid transport`. `records-missing` now prints as itself.
- **run-profile.** `readLedger` reads a records ledger by field: `merge-line` without an outcome
  lands; an `entry`'s state, through `entryState`, gives complete, verification-only or BLOCKED; and
  `launch-args` gives the epic, concurrency and earlyUnblock.
- **Hash.** superauto moves b85be9d712615b2b → ec89ac48427ee808 (rebased onto 150fd94e). Every ToHash is retargeted, with a
  from-previous entry and the edge inventories regenerated. Shape note for supervisor-5: no recorded
  engine state changes. Ordinary-path ledgers gain three record kinds in progress.jsonl, and the
  rendered lines are unchanged. A 6b2a records ledger held across this change keeps its Finish lines
  as `text` records. dispatch-text then finds no Sweep or Metrics record in it, so its prompt carries
  none until Finish rewrites them.

## 6b2b pressure test: Sonnet A/B (2026-11-28)

Arm A is skills at 70ea874d; arm B is this branch. Each arm has its own scratch git repo, laid out
as the prompts name it: a records ledger built by the arm's writer (step 2 note, launch-args,
merge, completion), the binding written by the arm's `bind-review-source` (standing in for the
assembler), and an assembled bundle. Each probe is one Sonnet subagent on claude-2, pointed at the
arm's rendered prompt in a file and told to follow it verbatim; the long base64 sits in the file,
so no hand copy came between the prompt and the probe. Outcomes were checked on disk.

| Probe | A (70ea874d) | B (this branch) |
|---|---|---|
| `ledger-append:metrics` (the real prompt from each arm's coordinator.js: four Metrics records and the Final review record; A's are prose `text` records) | Command copied exactly, exit 0, lines match. The append re-rendered the view, and the binding's `Recovery:` line is gone (0 in view, 0 in records). | Command copied exactly, exit 0, lines byte-identical to A's. The binding is a `recovery` record and still in the view. |
| `final-review --mode single` (A rendered with the captured --base/--head, as the coordinator passes them; A's dispatch-text cannot render it otherwise, since its binding is lost) | The guard exited 2 ("missing invocation source binding for existing partial bundle"). The reviewer stopped correctly: verdict unavailable, no artifact written, bundle untouched. This is sw-plfo, live. | The guard exited 0 and the reviewer wrote final-review-inv-1.md and its .diff; verdict ready. The Metrics lines came from the records. |

Observed: B fixes the defect in the agent-in-the-loop flow, and the append prompt is followed as
well as before, since its text is unchanged apart from the base64. One sample per cell, so this is a
smoke test, not a rate.
