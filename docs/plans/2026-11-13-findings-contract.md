# Fix plan: one findings contract, delta redesign, a green integration branch (items 37-44) (2026-11-13)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence: `/var/home/alepar/AleCode/super-workflow-e2e/evidence/phase2/REPORT-auto-claude-b.md` and
`report-auto-claude-b.txt` (phase 2 b, claude-1, superpowers-wf e3039ad5 / engine 7780797).

Bases:
- superpowers-wf: whatever main holds after these land: the r3 blockers
  (`2026-11-12-e2e-r3-blockers.md`), item 26 (`2026-11-12-standalone-supercode-finish.md`), and
  items 29-31 (`2026-11-12-validated-retry-and-recovery.md`).
- super-workflow engine: likewise.

This plan builds on three things from those plans:
- r3 A3, a roast converges only when no confirmed finding is open;
- r3 C, the merge takes the accepted SHA and `done` validates the head;
- 29, a refusal is fixed in place.

Items 34/40 and 35/36 are with wf-asm; don't touch them. The no-cap ruling stands: nothing here
limits concurrency.

Merge policy and review scope: as in AGENTS.md.

## Principle

Phase 2 b finished "success" with review "not ready". A confirmed finding (/dev/null on stdin still
plays) had been re-confirmed five times and never became work. A Blocking finding was quietly
downgraded. Two "local" step-backs each paid for a full-spec re-roast. The integration branch didn't
build. All of it comes from one missing thing: **findings have no owner after they are confirmed.**
Each roast, final review and redesign cycle treats them as report text. Give findings one ledger and
one lifecycle, make every phase exit read it, and the symptoms close together.

## I. The findings contract (items 37, 38)

I1. **One ledger, one identity.**
- Every Blocking or Should-fix that a judge panel or a final review confirms enters one typed run
  ledger, `{records}/findings.json`. This covers design roasts, amend roasts, code roasts and every
  FinalRev.
- The finding's identity is the occurrence-group fingerprint (finding text normalized plus its
  anchor: a requirement id, file or spec section).
- A re-confirmation in a later round updates the existing entry. It never creates a new one.
- Nits and Minors are counted, not tracked.

I2. **Every confirmed finding ends in exactly one disposition:**

| Disposition | Meaning                                                                                                   | Who sets it |
|-------------|-----------------------------------------------------------------------------------------------------------|-------------|
| `applied`   | A bead or a spec change names the finding id, and the change merged (code) or committed (spec)            | the fixer's or filer's typed result |
| `deferred`  | Recorded reason in an allowed class (`out-of-scope: <spec non-goal>`, `superseded: <finding id>`, `infeasible: <evidence>`) | a fixer, triage or the policy |
| `escalated` | Needs a human: scope, baseline or acceptance                                                              | anyone; answered at a gate |

- An entry with none of these is `open`.
- The contract answer to main's question: a confirmed Should-fix **becomes a task** by default. That
  task is a fix bead with the I3 triple, filed by the phase that owns fixes:
  - in design, the spec fixer and decompose repair;
  - in code, the fix loop (`FileFixBeads`).
- It is deferred only with a reason in an allowed class, and escalated only when a human must
  choose.

I3. **Every exit reads the ledger.**
- Before leaving its phase, each of these checks that no Blocking or Should-fix it owns is `open`:
  - roast convergence (r3 A3);
  - Design → Code;
  - the redesign apply → re-entry step;
  - fix-loop exit;
  - Finish.
- If one is open, the phase files it (I2) and loops, bounded by its existing cap.
- At the cap, open entries become `escalated` with the cause "cap reached". They are never dropped.
- Finish renders the ledger in the report:
  - `open` and `escalated` entries are Open issues and Needs your decision;
  - `deferred` entries appear with their reason;
  - `ready` (sw-2ku II1) is false while any Blocking or Should-fix is open or escalated.
- `RoastNotConverged` stops meaning "carry on". In `redesign.go` it routes to `applied` and
  re-entry. It must instead go through I3: file the open findings, or reach the cap and escalate.

I4. **No silent downgrade or scope change (item 38).**
- Severity belongs to the judge panel (super-roast owns severity). A later review can't lower an
  entry's severity or turn it into a note.
- A later review that disagrees records `escalated: contested by <unit>: <reason>`.
- An agent output that would narrow a requirement-baseline row is `escalated` (e.g. "TERM=dumb
  refuses" against B12). It never becomes an FYI. This matches 6.8's coverage gap rule: never
  rewrite the baseline as a repair.
- `escalated` entries go to one policy-answerable gate, `FindingDecision`:
  - **Interactive:** asks the human.
  - **Autonomous:** the delegation policy answers **keep the requirement and file the fix** (the
    conservative default, as in the 2026-11-09 A3 ruling), and parks the escalation as Needs your
    decision.
  - The run never narrows scope on its own authority.

I5. **Re-confirmation is cheap.**
- Before judging, a roast drops each group that matches a ledger entry already `deferred` or
  `applied`-and-merged. They are counted as "known", not re-judged.
- An `applied` entry confirmed again on a tree that contains its fix is a regression: it reopens
  as `open` and keeps its history.
- This removes most of the re-litigation cost in II.

Tests:
- the phase 2 b fixture: a finding confirmed in the design roast becomes a fix bead, and the run
  can't reach Finish with it `open`;
- a FinalRev downgrade of a Blocking entry yields `escalated: contested`, and autonomous answers
  keep and file;
- the cap reached means escalated, never dropped;
- a re-confirmed deferred entry is not re-judged.

## II. Redesign costs what it changes (item 39)

II1. **Route by the step-back decision.**
- `local` goes to the code fix loop: fix beads for the findings, and no spec amendment.
- Only `design` runs the amend cycle.
- Rename the states to match (e.g. `AmendDesign` for the design branch).
- r3 A1's shared repair helper and item 26's `FixLoop()` are the pieces; nothing new is needed.

II2. **The amend roast reviews the delta.**
- It is given the spec diff (amended sections, plus each section a changed section references) and
  the ledger (I5).
- Scouts review the delta. Judges see only groups that are new against the ledger.
- A full-spec roast stays the design roast's job.
- Test: an amend that changes one section dispatches judges only for groups anchored in the delta
  or new to the ledger.

II3. **Not-converged doesn't re-enter.** Covered by I3: the amend roast's open findings are filed or
escalated before re-entry.

## III. The integration branch always builds (item 41)

- 6.8 ran a build-only `mergeCheck` after every merge. The Go port checks only containment.
- Add a `build-command` param (e.g. `go build ./... && go vet ./...`). Under the merge lock, after
  the merge, the run executes it in the integration worktree.
- **Green:** containment as today.
- **Red:**
  - reset the integration branch to its pre-merge commit. This is safe: it is the run's own branch,
    under the lock (r3 E1 authority).
  - Route the task to Rebase with the build output bound. The rebase agent rebases onto the current
    tip and makes it build, and its head is merged again (r3 C).
  - A second red goes to Blocker, as today's second conflict does.
- Without `build-command`, the report's Gates row reads "not checked: no build-command" (sw-2ku II1).
  The suite sweep still runs. superauto's `./super run --help` and the install notes recommend
  setting it.
- Test: two tasks that each compile alone but collide (a duplicate symbol) mean the second merge is
  reset and rebased, and the integration tip builds after every merge.

## IV. Children stay in their own space (item 43)

- On Claude Code, subagents share the coordinator's session scratchpad directory.
- Each unit gets an engine-allocated scratch dir, `{records}/scratch/<unit-slug>/` (the bootstrap and
  report plan's literal-path rule applies). Every agent prompt's preamble says:
  - use only your scratch dir and your task worktree;
  - never delete a file you did not create;
  - never touch the coordinator's files.
- The bootstrap tells the coordinator to keep its helpers and notes in `{records}/coordinator/`,
  not in a harness scratchpad that children can see.
- Test: every issued agent instruction carries its scratch path.

## V. Done is the last action, and a fix changes something (item 44)

- r3 C3 already merges the accepted head and journals changes made after done. Add the fix side:
  - A fix result whose head equals the reviewed head is refused (fixed in place per 29) unless its
    status is `disputed`, with a reason per finding.
  - `disputed` findings enter the ledger as `escalated: disputed by fixer`. They are not closed.
- The implement and fix prompts say: run the final test, then commit, then call `done`. Nothing
  after done lands.
- Test: a no-change fix is refused; a disputed fix escalates and the task still merges its head.

## Small (do them; no design needed)

- **42.** Coverage prompts render bound owns lines in a code span or fence, so `*canvas.Canvas`
  survives markdown.
- **The FinalRev sweep line.** The final-review prompt says "the full-suite sweep is run by the
  engine after this review (ReportSweep); not your concern". Drop "SWEEP DEFERRED (caller-owned)"
  from its output.
- **UpstreamFeedback evidence.** `finish.go` hardcodes `feedbackAbsentSources` as "not recorded".
  Since sw-2ku they live in `{records}`. Bind the friction log, the ledger (`findings.json` from I1
  included), the metrics, the roast lines and the graph dump. Mark a source absent only when its
  file is missing.
- **The FinalRev full re-run for one schema field.** Covered by item 29 (fix in place); no work
  here.

## VI. Root acceptance from Go facts (item 36, amendment 2026-11-13)

wf-asm found the cause. Go super-auto never writes the `- root-acceptance` approvals record that
`report-status --acceptance` needs (run-state.md:265). The gate always exits 3, so Finish leaves the
root epic open on every outcome. Don't port the 6.8 snapshot writer. Close the root from facts the
Go run already has.

VI1. **The gate.** The root epic closes only when both of these hold:
- **`ready` (sw-2ku II1):**
  - the final review is ready;
  - the suite is green at the tip;
  - the ledger has no `open` or `escalated` Blocking or Should-fix (I3);
  - `bd epic close-eligible` holds.
- **`acceptance: accepted`.** This is the human's decision, read from the finish menu answer:
  - `merge` or `pr`: accepted;
  - `keep`: pending, so the root stays open;
  - `discard`: the root stays open, and the report says so.

VI2. **Autonomy doesn't accept.**
- The finish menu is reserved (invariant I5), and acceptance is the human's (II1). An autonomous
  run reaches the menu and hands back with `acceptance: pending`. The root closes when the human
  answers the menu.
- The delegation policy never supplies acceptance. This is the one point where I differ from
  main's option (b): letting the policy accept would close the human's acceptance gate without the
  human.

VI3. **One gate for both entries.** supercode's `standaloneRootClose` (item 26's finish menu) uses
the same gate and the same menu answer. The `report-status --acceptance` call on the Go path is
removed.

VI4. **Not closed means the report says why.** The report gives the failing condition (not ready:
the open entries; acceptance pending: answer the menu, or `bd close <root>`).

Tests:
- ready, plus a `merge` answer, closes the root;
- ready, plus `keep`, leaves it open with acceptance pending;
- not ready, plus `merge`, leaves it open and names the open entries;
- an autonomous run ends at the menu with the root open and `acceptance: pending`;
- supercode follows the same paths.

## Order and size

The order is I, II, III, IV, V, VI. II and VI depend on I's ledger. III, IV and V are independent and small.

Size: about 1.5-2 sessions. I is the bulk.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- No confirmed Blocking or Should-fix can reach Finish `open`.
- `ready: true` is reachable only with an empty open/escalated set.
- An amend after `local` never runs; an amend roast judges only the delta.
- The integration tip builds after every merge when `build-command` is set.
- e2e reruns phase 2 (claude-1). The run reaches Finish with `ready: true`, or with every remaining
  finding listed as escalated or deferred with a reason. Main or e2e confirms after the landing.
