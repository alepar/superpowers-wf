# Fix plan: sw-2ku framework fix round (2026-11-10)

Owner: main coordinator, prj/super-workflow. Design: vision tab. Implementer: wf-impl, one
autonomous super-auto run with both roasts on.

Items 12 and 13 are not part of this run. They ship first, in
`docs/plans/2026-11-10-harness-git-and-model-tiers.md`. This run is based on whatever main holds
after that landing.

Repos:
- **superpowers-wf** (this repo): client definitions, prompts, scripts and skills.
- **super-workflow** engine (`docs/proposals/go-api`).

The merge policy (AGENTS.md) applies. Hand back one branch per repo; the coordinator lands each as
one rebase-squashed commit. The review scope rule (AGENTS.md §Review scope) applies to this run's
own roasts: they review code only.

Item list: `bd show sw-2ku` in super-workflow. Evidence:
- `/var/home/alepar/AleCode/super-workflow-e2e`, especially `evidence/phase1-r2/`;
- the spw-tc4 handback (wf-fix, codex-2).

## Principle

Eleven symptoms come from four defects in the run's model. Fix each defect once. Don't patch
symptoms one by one.

- **I. The integration branch carries run bookkeeping** (items 3, 2, 7). The branch should hold
  the product only.
- **II. Readiness mixes facts the run can check with decisions it can't make** (items 8, 1, 10).
  A run can never come back `ready`.
- **III. Machine-to-machine contracts are prose** (items 4, 9). Markdown gets parsed back. The
  report is the internal ledger, not a document a human can act on.
- **IV. Dispatch semantics are left to the coordinator's guess** (items 6, 5). Context
  inheritance and suite measurement are unspecified.

Item 11 is a hermetic-test fix.

## I. Run records live in the state dir, never in the tree

I1. **One records root (item 3).**
- Every run artifact lives under `{records}` = `<state-dir>/runs/<run>/records/`:
  - run.md and the code ledger (`run.md#codeBuckets`);
  - roast reports, findings, assembled args and the tree dump;
  - the `.superpowers/sdd/{epic}-plan/*` ledgers;
  - the final report, the friction log and the coverage ledgers.
- The state dir is in the base checkout and gitignored by install. It is outside every worktree,
  so records survive worktree removal and nothing reaches the integration branch.
- `RunDirPath`, `RunMDPath` and the `.superpowers/sdd` paths become `{records}`-relative.
- Prompts get absolute bound paths: the existing `inWorktree` binding becomes `inRecords`.
- The six `git.Commit` effects that commit run records are removed. Commits on the integration
  branch are product commits only.

  Specs and plans are design artifacts, not run records. A spec written by super-design is still
  committed on the branch, because the human reviews and keeps it. Only bookkeeping moves.

I2. **Durability without git.**
- 6.8 committed the run dir so that it would survive. Here the journal plus `{records}` survive by
  living outside the worktree. Record this in the change log as a deliberate deviation from 6.8.
- Resume reads `{records}`. A run started before this change and resumed on the new binary
  refuses with a clear message; don't migrate it.
- The handback and status print the records path and the report path.

I3. **One review-scope pathspec (items 2 and 7).**
- A single exported list, `ReviewExcludes` = `docs/superpowers/runs/**`, `.superpowers/**`,
  `evidence/**`, is applied as `:(exclude)` pathspecs everywhere a diff or touched-path set is
  computed:
  - the PR roast range;
  - the task reviewer and final review diffs;
  - the coverage reads;
  - `standaloneReadiness`.
- After I1 the integration branch has no run records. The list still matters for repos with
  legacy records and for evidence trees.
- Item 7 (A') is the readiness case of the same list: the touched-path check runs on the scoped
  set. Under `ReviewExcludes` a super-* branch reads as available.
- The same filter drops the standalone route's spurious `.superpowers/sdd/-plan` read (the empty
  `{epic}`).
- Test: a branch containing a run record, an evidence file and code is scoped to code by every
  consumer.

## II. Readiness from what the run can check

II1. **Split the verdict (item 8).**
- The final review result has two fields:
  - `ready`, which is computed only from checks the run can perform: build and suite green at the
    tip, every Blocking and Should-fix finding resolved or deferred with a record, the collection
    complete (II2), and the scope gates.
  - `acceptance`, the caller-owned part: the human's acceptance and any prompt control the harness
    can't provide. Its values are `pending` and `n/a`, with a reason.
- `acceptance` never makes `ready` false. Human acceptance belongs to the finish menu (invariant
  I5).
- A check the harness can't run reads `not checked: <reason>`, and it doesn't block.
- Test: an autonomous scripted run with every gate green returns `ready: true` and
  `acceptance: pending`.

II2. **The manifest is the collection's truth (item 1).**
- Each manifest cluster carries `state: dispatched | skipped(reason)`.
- Finish writes `skipped` when it deliberately does not dispatch a cluster.
- The collector and `report-status` demand a result for every dispatched cluster and accept a
  skipped record as complete, per vision invariant 20.
- A cluster with no state at all is a defect and stays blocking.

II3. **Duties belong to a seat that always runs (item 10).**
- Move the mandatory base-provenance check from the refute seat into the ground seat.
- Rule for the judge prompts: a check every finding needs never lives in a conditional seat.
  Under B2, refute exists only as a tiebreaker.
- Audit the three seat prompts for any other such duty and move it the same way.

## III. Structured contracts, readable reports

III1. **No prose parsing between machines (item 4).**
- The roast reporter returns its declared Go result type (R3), as JSON: verdict, escalations,
  findings with severity and pointer, seat agreement, and so on. The engine renders the markdown
  report from that result.
- The same rule applies to every other agent output that is parsed today: triage, dedupe, final
  review and coverage. The implementer lists them from the definitions; any `report-verdict`-style
  scrape of agent markdown is in scope.
- Agents may add free prose in a `notes` field. Parsers never read it.
- This retires the class of bug where a decorative `---` or trailing prose breaks extraction.

III2. **The report a human can act on (item 9).** It is rendered by the engine from structured
results, in this fixed order:
1. One status line of 200 characters or fewer: outcome, and branch and tip.
2. **Verdict**: ready or not, and why, in at most three lines.
3. **What changed**: commits, files and areas, and the beads closed, at most 15 lines.
4. **Gates**: a table of suite, build, roasts and final review, each with its result.
5. **Open issues**: at most 10. Each is one line with severity, a summary and a records pointer.
   Anything more is counted, with a pointer.
6. **Needs your decision**: the parked escalations, one line each.
7. **Details**: pointers only, into `{records}` (ledgers, full findings, profiles, metrics).

Rules:
- Engine-internal vocabulary stays out of sections 1–6: projection, occurrence groups,
  attribution identities, invocation ids. If a term needs explaining, it belongs in Details.
- A test caps the status line at 200 characters and sections 1–6 at about 80 lines, using the
  spw-tc4 run's results as the fixture.
- The handback message to the coordinator is sections 1, 2, 5 and 6.

## IV. Dispatch semantics in the instruction, not the coordinator's guess

IV1. **Fresh context by default (item 6).**
- Every agent instruction carries `context: fresh`. All units are fresh: a subagent self-fetches
  its prompt and inherits nothing.
- The bootstrap's per-harness notes map that field to the spawn option. On Codex that is the
  no-fork setting; the implementer verifies the parameter against the Codex CLI and cites it, as
  B4 did. On Claude Code, subagents are fresh by default.
- `wf started` records the context mode the coordinator says it used.
- Review-class units whose fresh context isn't confirmed are flagged in the review provenance.

IV2. **Suite measurement comes from the effect result (item 5).**
- No `__suite_measure` CLI. The detached runner's result file already records exit code, start
  and end. Add duration and the tip SHA to it if missing.
- SuiteStep reads them from the effect result, and the "green at a recorded tip" skip uses that
  tip.
- Remove the plan's assumption of a producer CLI, and test that the skip reads the effect result.

## V. Hermetic replay test (item 11)

- `tests/super-code/replay-harness.mjs`, discovery-denied case: inject the denial through the fake,
  not through host state, so `remove-task-worktree` can't succeed on a permissive host.
- The assertion handles a missing `unknown:` line by failing the test with a message, not by
  throwing on `.slice` of undefined.

## Small items (do them; no design needed)

- The run-marker fallback from a read-only `~/.local/state` logs at info level, not as a warning.
- run.md's header and initial phase come from the entry. Today supercode labels itself
  super-auto, phase design. With I1, run.md moves to `{records}`.

## Order and size

The order is I, II, III, IV, V. I touches the path constants every later item uses. III1 changes
result types that II reads.

Size: about 2–3 implementer sessions. I and III are the bulk. II and IV are small to medium. V is
small.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- A scripted tinycalc superauto run leaves no file under `docs/superpowers/runs/` or `.superpowers/`
  on the integration branch, and its records are complete under `{records}`.
- The autonomous scripted run returns `ready: true` with `acceptance: pending`.
- The rendered report for the spw-tc4 fixture passes the size and vocabulary test.
- No issued Codex instruction lacks `context: fresh`.
- e2e reruns phase 1 and phase 2 on codex-2 (main or e2e confirms after the landing).
