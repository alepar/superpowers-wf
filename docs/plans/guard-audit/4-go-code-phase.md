# Code-phase guard audit (superpowers-wf, Go workflow), read-only

Nothing was edited. Paths are relative to `superpowers-wf` unless absolute. `code.go` means `go/superauto/code.go`.

## Headline findings

Five structural defects explain the parking more than any single prohibition line:

1. **Triage cannot act.** `codeTriageOut` (code.go:1107) carries only `Verdict`. No effect writes a clarification to the bead, the Implement prompt does not receive `wf.Out(triage)` (code.go:1469), and `triage-prompt.md:66` forbids triage from writing beads. A RESOLVE is therefore a blind re-dispatch of the same brief with the same prohibition. The terra journal shows 6 of 6 triage verdicts were ESCALATE.
2. **A blocked Rebase loses its cause.** Rebase routes blocked through `RebaseCleanup` (code.go:1759, then 1735), so `wf.BlockedCause` is empty when Blocker computes. `blockerReason` falls back to "its agent reported a cause only a human can clear" (code.go:2288-2291). That is the exact text on r1x-kxp.14's blocker, and why triage said the report omitted the underlying failure.
3. **Failed and refused stages carry no reason.** "stage X failed (attempts spent or refused, or the merge did not land)" (code.go:2298) drops the validator refusal text, the INVALID reason and the merge error.
4. **Parking is terminal and automatic.** In an autonomous run `parkGate` auto-answers set-aside (code.go:831) and `ParkTasks` defers every blocked task plus everything stranded behind it. There is no replan or amend step between Triage ESCALATE and park.
5. **Validator and prompt contradict each other.** `fix-changes-something` (code.go:1558) refuses `fixed` with an unchanged head, while `implementer-prompt.md:254-267` tells the fixer an evidence-only fix has "nothing to commit".

## 1. Table A: instruction and refusal text in Go strings

| file:line | guard | class | reason | proposed change |
|---|---|---|---|---|
| gitauthority.go:53-58, 78-83 | Never allowed: the base branch, push, force-updates of refs the run did not create, settings | 1b / 1c | Base branch is user-reserved; the rest are outside effects | Keep |
| gitauthority.go:42-50, 72-77 | "authorizes git writes on the run's own refs and nothing else", plus an enumerated operation list | refs 1c; operation list 2 | Ref scope is the real boundary. The operation list polices git verbs inside the run's own branches (cherry-pick, revert, amend are unlisted) | Keep ref scope hard. Reword operations as "any git operation on these refs, for example…" |
| code.go:1717-1719 (design comment enforced by `rebase-prompt.md:6`) | "Destructive git steps are never the model's" (no reset --hard, checkout --, clean, branch -D) | 2 | Destructive only inside the run's own task worktree, which is not class 1c | Guidance: prefer `git rebase --abort`; a reset of the own task branch to the accepted head is allowed. Keep the force-push ban |
| code.go:1944-1983 (stderr at 1972, 1977, 1981) | "the run leaves it, and the task, to a person"; "the run does not drop or move them" | 3 | The workflow refuses to repair its own task worktree, although gitauthority.go:49 and :75 allow resetting a task branch to its accepted head | Have RebaseCleanup do the repair (see C8) |
| code.go:2290 | "its agent reported a cause only a human can clear" | 3 | Asserts human-only and discards the agent's stated need | Carry the real cause (see C7); drop "only a human" |
| code.go:2295, 2298, 2301 | "stage X failed (attempts spent or refused…)" | 2 | No "what blocked me / what I need" | Append the last refusal or failure reason of the stage |
| code.go:1202-1208 | Blocker bead body: "clear the cause… or amend the task bead… then close this bead" | 2 | Human-facing and fine, but the only stated way forward is a person | Add a "needs:" line; let triage or replan clear it |
| code.go:1516, 1519 | Refusal "verdict INVALID: …" | 3 | See B2 | Delete with the check |
| code.go:1559, 1561 | "fix reports fixed but head … is the reviewed head: commit a change, or dispute"; "a dispute leaves the head unchanged" | 3 | Policing; contradicts the evidence-only path | Delete (see B6) |
| code.go:1563, 1567 | "disputed but lists no dispute"; "dispute has no reason" | form | Required fields | Keep |
| code.go:1575 | "fix reports completionKind … but the implementation did not" | 3 | Cross-check of an attested field | Delete with B7 |
| code.go:2117-2139 | Final-review ledger-id refusals: unknown id, wrong path, cites and new together, "cites no ledgerId … cite one or mark it new" | first three form; last 2 | The last is forced disambiguation | Keep the first three. Default an uncited finding to new (B11) |
| code.go:2165, 2176, 2183, 2202 | Superseded: head must equal onto; by must be a full SHA, on onto, not on the task base | 2165 and 2202 form; 2176 and 2183 are 3 | Comment at 2054-2060 says the purpose is to rule out an agent closing a lost change | Keep form; delete the ancestry re-verification |
| code.go:1925 | WORKSPACE_SETUP: "No setup steps: the engine cut the worktree… Check git status, then continue." | 2 | Guidance | Keep |
| code.go:1829-1834 | Triage bindings: reason, brief, spec pointer | 2 | Inputs only | Also bind the stage's own result or refusal and the review file |
| code.go:659, 1348 | ExternalChange and ClosedUnmerged gate questions | 1b | Person gates | Keep |
| code.go:747-755 | ParkGate question | 1b | Person gate; the autonomous auto-answer is the problem (C3) | Keep the text |
| code_round_suite.go:500-501 | Fix bead: "Fix the failures on the integration branch." | 2 | Does not say tests may change, so it meets `implementer-prompt.md:109` like incident 1 | Add: "If a test is the defect, change it and say why." |
| fixloop.go:292-296, 276 | Fix bead description is the finding plus `Covers:` | 2 | Same gap: a fix bead does not "name the test as the defect", so the implementer rule forbids the edit | Add the same sentence to every fix bead, or relax the rule at source |
| sweep_repair.go:103 | "Repair only newly failing previously-green tests within the approved spec." | 3 / 2 | Scope containment written into a bead | Guidance wording: "start with…; fix what the suite needs" |
| skills.go:221 (bound into every code-phase prompt; outside the listed files) | "Use only {records}/scratch/… and your task worktree; never delete a file you did not create; never touch the coordinator's files." | "coordinator's files" 1a; the rest 2 | Run state is protocol; "use only" is a default | Split the sentence accordingly |
| park.go:172-176 | Report lines "Parked: … epic left open" | n/a | Informational | Keep |

## 2. Table B: hand-back validators and checks

Engine behaviour common to all `wf.Checkf` rows: `wf validate` is free; a refused `wf done` spends the attempt; exhaustion follows the state's `Retry`.

| file:line | validator | checks | form or content | on refusal → where | class | proposed change |
|---|---|---|---|---|---|---|
| code.go:1472 and 2035; `super-workflow/docs/proposals/go-api/git/headcheck.go:46-140` | `head` on Implement | Full SHA, resolves to itself, descends from the task base, differs from base unless already-merged or verification-only | SHA and resolve are form (Merge lands that exact commit); descent and "equals base" are content | Retry(2) → Blocker "implementer failed twice" → Triage; refusal text lost | form 1a; "equals base" 2 | Keep SHA, resolve, descent. Accept head equal to base as verification-only. Pass the refusal text to the blocker |
| code.go:1514 | `review-valid` | Refuses verdict INVALID, a declared enum value | Content: form-valid hand-back refused | Retry(2) → Blocker "review failed twice or INVALID twice" → Triage; `Reason` dropped | 3 | Delete. Route INVALID on the existing case edge (1538), carrying `Reason`, to Implement (see C6) |
| code.go:1523 | `head` on Review | SHA resolves | form | as above | keep | Or drop `head` from the reviewer output; Go already holds the implementation head |
| code.go:1526 | `review-head-is-implemented` | Review head equals implementation head | Right-step consistency | Retry(2) → Blocker | form | Keep, or remove the field as above |
| code.go:1549 | `head` on Fix | As Implement | form | Retry(2) → Blocker "fix failed twice" → Triage | keep | — |
| code.go:1555 | `fix-changes-something` | (a) fixed must move head; (b) disputed must not move head; (c) disputed needs disputes; (d) each dispute has finding and reason | (a) and (b) content policing; (c) and (d) form | Retry(2) → Blocker. An evidence-only fix cannot pass: not `fixed` (head unchanged), not `disputed` | (a),(b) 3; (c),(d) keep | Delete (a) and (b) |
| code.go:1573 | `fix-completion-kind-matches-impl` | Fix verification-only only if Implement was | Content cross-check | Retry(2) → Blocker | 3 | Delete |
| code.go:1760 | `head` on Rebase | Head descends from onto; onto on the integration branch; differs unless superseded | form (the merge needs it) | Retry(1) → RebaseCleanup → second attempt → Blocker "rebase failed twice" | keep | Pass refusal text on |
| code.go:2160 | `superseded-evidence` | head equals onto; by starts with a full SHA; by on onto; by not on the task base | First two form; ancestry reads re-verify the attestation | Same route as Rebase | reads 3 | Keep form; delete the reads |
| code.go:887; readiness.go:102-140 | `final-review-schema` | Required lists, enums, check-result grammar | form | Retry(2) → `blocked`: the whole Code run stops | keep | Do not stop the run on exhaustion (C12) |
| code.go:2068-2143 | `final-review-ledger-ids` | A cited id exists, is open or escalated, is on the same path; an uncited Blocking or Should-fix finding on a path with open entries must be marked new | Bookkeeping form; last rule forced | Retry(2) → `blocked` (run stop) | first three keep; last 2 | Treat uncited as new instead of refusing |
| code.go:1312, 1486-1497 | ReviewPackage exit codes | OK, BadInput, EmptyRange | Script exit | BadInput or non-verification EmptyRange → Blocker "(INVALID)" | 2 | Route EmptyRange to Implement with "nothing committed in base..head" |
| code.go:1326, 1675-1685 | Merge containment (`merge-base --is-ancestor {head} HEAD`) | The engine's own merge landed | Engine effect check | Miss → RebaseReset → Rebase (once per pass) → second miss → Blocker | 1a | Keep; capture the merge stderr into the blocker reason |
| code.go:1362, 1690-1710 | BuildCheck and BuildReset | build-command green on the tip | Product check | Red → reset → Rebase (shares the single rebase); red again or exit 3 → Blocker | keep | Give the build fix its own pass (C9) |
| code.go:1366-1371, 1944-1983 | RebaseReset and RebaseCleanup script | Task branch checked out at the accepted head, clean, no operation in progress, tip equals head | Distrust of what the agent left behind | Any deviation → Blocker for a person | 3 | Workflow resets its own task branch (C8) |
| code.go:1331, 1338, 1614-1657 | MergeGuard and ClosedCheck | Bead still open; if closed, is the head integrated | External-state check | Gate ClosedUnmerged; autonomous → left closed, quarantined | 1b | Keep |
| code.go:469-492, 493-541, 1012-1025 | StandaloneReviewSource and StandaloneAcceptance (`standaloneProvenance`, stamp differs from previous) | Suite receipt green at the current identity, command matches, review file rewritten by this dispatch, epic close-eligible | Re-verification of the engine's own write and measurement; "the agent's own verdict is not read" | Invalid → `blocked` (bad input); not closable → `blocked` (human) | stamp check 3; suite identity keep | Drop the stamp-rewrite check (Go writes the file itself). On stale evidence route back to the suite step |
| code.go:729-735; code_snapshot.go:219-320 | `verifyCodeSnapshot` | Readback of Go's own run.md and ledger write | Engine self-check | Retry(1) → `outageT` (run stops) | 1a | Keep; not an agent guard |
| code_round_suite.go:422-446, 471-490 | Round suite gate | Suite status per merged round | Product measurement | Red → fix bead; red in the next measured round → `stalled` | keep | See C10 |
| sweep_repair.go:57-112, 292-301 (wired outside the listed files) | `repairGroups` and `validSweepTests` | Drops diagnosis groups unless inScope, attribution is "run", evidence non-empty, every test in the failing set, and on round two previously green; all dropped if any test lacks evidence or repeats | Content distrust of an attested diagnosis; silent drop | No groups → no repair bead → the red suite stalls | 3 | File a bead for every group with a key, title and description. Record attribution and scope as data |
| skills/super-code/scripts/split-oversized:49-72 | Split proposal refusal (exit 3) | A child names a file outside the original's lists; a checklist item not carried verbatim | Content policing | Exit 3, no writes. Not wired as a Go state (code.go:314 calls it prompt-side) | 2 | Warn on stderr and proceed |
| scripts/remove-task-worktree:9-13, 79-114 | Dirty or unmerged guard, never forced | Uncommitted or untracked files; branch not merged | Safety on the run's own worktree | Exit 3 "kept"; the Finish sweep records it and does not fail (code.go:1882-1885) | 2 | Keep for the sweep |
| scripts/review-bead, ready-in-tree, close-in-tree-epics, ledger-digest | Usage and unknown-id exits (2), jq missing (4) | Arguments and environment | form | Exit 2 → `blocked` bad input; exit 4 → `outage` (code.go:665, 677-678, 704-705) | keep | — |
| scripts/already-merged, task-surface, context-preflight, run-marker, report-verdict | None: pure queries, warn-only or always exit 0; report-verdict is not run by the definitions | — | — | — | — | No change |
| results.go:171-504 | Roast, step-back, scope and coverage schema checks | Presence and enums | form | Other phases | keep | Out of this lane |

## 3. Table C: park, halt and dead-end sites

| file:line | site | trigger | proposed route instead |
|---|---|---|---|
| code.go:1470-1471, 1544-1545 | Implement or Fix → Blocker | Two failed or refused attempts, or `wf failed --class blocked` | Keep the hop, but make Triage able to act (C4) |
| code.go:1785-1802 | Blocker → Triage; Blocker failure → TaskBlocked | Always; the bead filing failing | Keep; carry "needs" |
| code.go:1835-1841 | Triage → BlockerEdge (held or quarantined) | ESCALATE; triage failed or blocked; second arrival ("RESOLVE already used: quarantine") | C4: give triage a `detail` field written to the bead by an effect, and a third verdict AMEND or REPLAN (widen scope, authorize a test change, add a seam, file a prerequisite bead with `waitFor`). Reserve ESCALATE for class 1b and 1c causes. Raise MaxVisits to 2 |
| code.go:1810-1825 | BlockerEdge → TaskBlocked or TaskQuarantined | After ESCALATE | Reached only for user-reserved causes once C4 lands |
| code.go:789 | roundBlocked → CodeBlocked stop | Only blocked work remains and nothing landed | Route to a replan step over the blocker causes (amend beads, reopen) before stopping |
| code.go:790, 828-833, 757-781 | roundPartial → ParkGate → ParkTasks; autonomous auto set-aside | Blocked work remains after something landed | C3: insert the same replan step before the gate. Park only what replan returns as needing a user decision. Stranded tasks become ready when their blocker is amended |
| code.go:793 | roundNoProgress → CodeStalled | Ready work, nothing settled, no null | Keep; environmental |
| code.go:792, 688-701 | Outage stops | bd or jq unavailable; null rounds | Keep |
| code.go:1487, 1490 | ReviewPackage → Blocker | Empty range or bad input | C6: empty range → Implement with the reason |
| code.go:1512, 1538 | Review → Blocker | INVALID twice or failed twice | C6: INVALID with reason → Implement (the reviewer needs something from the implementer). Reviewer failure → one re-dispatch, then Blocker with the reason |
| code.go:1759 → 1735; 2288-2291 | Rebase blocked → RebaseCleanup → Blocker, cause lost | `wf failed --class blocked` (BLOCKED_CONFLICT, BLOCKED_BUILD, BLOCKED_EMPTY) | C7: persist the cause on the edge into RebaseCleanup (a records file like `build-{head}.log`, or a counter-keyed bind) and have `blockerReason` read it. Better: BLOCKED_CONFLICT → Fix or Implement on the rebased base with the conflict text |
| code.go:1725, 1733-1734 | RebaseReset or RebaseCleanup → Blocker | Worktree not the clean task branch at the accepted head; second failed attempt | C8: the workflow runs `git rebase --abort`, keeps a stray tip under `task-{id}-prev-*` as `taskLeftovers` does (code.go:1154-1175), resets to `{head}`, then goes to Rebase |
| code.go:1674, 1704, 1756 | Merge or Build → Blocker | Not merged after the single rebase; build red after it; rebase visit cap | C9: separate budgets for conflict and red build (`rebases` is shared, code.go:1230-1233); allow two per pass; then Blocker with the merge or build output |
| code.go:1622, 1632, 1637-1638, 1656-1661 | ClosedCheck, ClosedReopen, MergeGuard → Blocker | Ancestry check error; bead changed; bd unavailable | Keep; environmental or a person's change |
| code.go:1649, 1653-1654 | ClosedUnmerged → TaskLeftClosed (quarantined); autonomous leaves it | Bead closed outside the run, unmerged | 1b; keep |
| code.go:1773-1778 | Close → Blocker | bd.Close or `git.WorktreeRemove` failed (never forced; a dirty tree fails) | C11: make the worktree removal optional on the close edge. The Finish sweep (code.go:1865-1898) already records kept worktrees. Today a landed task whose bead is already closed can end "blocked" over an untracked file |
| code.go:1447-1458 | TaskBrief or TaskPrepare → TaskBlocked | bd or git read failed three times; worktree not cut | Keep; counted as a null and retried |
| code.go:873-874, 885-886, 904-906, 923 | Sweep, FinalRev, FinalRevLedger, ReviewShape → `blocked` stop | Agent failed twice or blocked; ledger unreadable | C12: a final-review submission that fails bookkeeping twice should not stop the run. Accept with uncited findings treated as new, or re-dispatch once more |
| code.go:930-931, 941, 943, 951-954 | Standalone suite, source, acceptance → `blocked` | Suite cannot run; evidence invalid; epic not closable | Stale evidence → re-measure; the rest keep |
| code.go:852 | Finish → `blocked` | Unsupported owner or deferred standalone suite | Keep; bad input |
| code.go:804-808, 820 | ExternalRepair, record, reopen → `blocked` | Tree read or record write failed | Keep |
| code.go:829-830 | ExternalChange gate, autonomous "leave" park | Tasks claimed or closed outside the run | 1b; keep |
| code_round_suite.go:437 | Round suite → `stalled` | Red in the measured round straight after a red that had a fix bead | C10: allow FixRoundCap-style 2 rounds, or hand to final review as a finding. The fix bead needs the test-change sentence (Table A) |
| code_round_suite.go:435 | → trackerRepair → stalled | bd refused the fix bead | Keep |
| fixloop.go:253-262, 306-307 | PunchItems, LedgerItems, FixWire, FileFixBeads → Restart | Ledger or beads unreadable; filing failed | Keep; environmental |
| code_park.go:121-128; park.go:61-87 | Park effect | task-blocked, task-stranded | Mechanism is fine. Record the task's actual cause in `reason`; today it is the generic "blocked after its Triage repair attempt" |

## 4. The three incidents

Evidence: `super-workflow-e2e/runs/r1-terra-confirm/final-report.md:20,23`, `.../repo/.superpowers/state/superauto/runs/superauto-158eea91b436/records/parked.json`, and the blocker reasons in that run's `journal.jsonl`.

**Incident 1: r1x-kxp.12, test expectations (stage Implement of a fix-code bead).**
- Path: FixLoop files the bead from the roast finding only (fixloop.go:292-296). The Implement agent (code.go:1469) reads `skills/super-code/implementer-prompt.md:109-111`: "Don't … change its expected values, unless the brief says to (a fix bead that names the test as the defect does)". It also reads `:31`: "When current sources conflict … fail the unit as blocked". It blocked (code.go:1471). Triage ESCALATEd under `triage-prompt.md:56-62` ("Do NOT invent scope", "When uncertain, ESCALATE") and could not have helped anyway (headline 1). BlockerEdge held it (code.go:1839) and ParkTasks parked it (code.go:831).
- Minimal change:
  - `implementer-prompt.md:109-111` → "Change an existing test's expectations when the task requires it; name the test and the reason in the report."
  - `implementer-prompt.md:31` → "implement the reading the task's goal supports and record it", not "fail as blocked".
  - Optionally add the "a test may be the defect" sentence to fix beads at fixloop.go:292 and code_round_suite.go:500.

**Incident 2: r1x-kxp.14, rebase scope (stage Rebase).**
- Path: Merge conflict → RebaseReset → Rebase (code.go:1673, 1757). `skills/super-code/rebase-prompt.md:35-37` says "resolves the conflicted hunks only… Edit nothing outside the conflicted hunks. Do not run, add, delete, skip or loosen any test"; `:38-41` says one attempt, then `wf failed --class blocked BLOCKED_CONFLICT`. Blocked → RebaseCleanup (code.go:1759) → `rebaseBlocked` (code.go:1735) → Blocker with the generic reason (code.go:2288-2291) → Triage with no cause → ESCALATE → parked.
- Minimal change:
  - `rebase-prompt.md:35-37` → "Resolve within the conflicted hunks by default; make the adjacent edits the resolution needs (including the tests of the conflicting code) and list them in your result. Run the affected tests."
  - Same softening at `rebase-prompt.md:45-46`.
  - Fix the lost cause (C7) so the blocker carries the BLOCKED_CONFLICT text.
  - Optional: add an `adjacentEdits` or `notes` string to `codeRebaseOut` (code.go:1101).

**Incident 3: r1x-kxp.7, missing simulation seam (stage Implement); r1x-kxp.8 stranded behind it.**
- Path: `implementer-prompt.md:84-90` ("Change only what the task needs. Don't add … files … the task didn't ask for") and `:21-23` (block when "something it needs is missing (… an interface an earlier task was meant to provide)") → `wf failed --class blocked` asking to "provide a … seam or expand the task scope" → Triage ESCALATE, under `triage-prompt.md:57-58` ("work discovered outside the beads graph" → ESCALATE) → held. Then `planParking` (code_park.go:126-128) parked .8 as stranded.
- Minimal change:
  - `implementer-prompt.md:84-90` → "Add the seam or helper the task needs, in the smallest form, and list it under Assumptions."
  - Narrow `implementer-prompt.md:21-23` to causes the agent cannot supply itself.
  - `triage-prompt.md:56-62` → an in-repo seam or helper is RESOLVE with an explicit scope amendment; ESCALATE only for user-reserved decisions.
  - Make that amendment reach the implementer: add `Detail string` to `codeTriageOut` (code.go:1107) and a `bd comments add {id} "triage: {detail}"` effect on the RESOLVE edge (code.go:1838). `implementer-prompt.md:27-29` already tells the implementer to read comments, where "recorded triage clarifications settle the point".

Shared routing change so that none of the three parks: the triage `Detail` effect above, the Rebase cause fix (C7), and a replan pass before `parkGate` (C3).

## Not verified

- I did not confirm how the engine renders the Triage output schema against the prompt's `decision` / `detail` / `cause` / `waitFor` fields. The Go type has only `verdict`, so those fields have no typed carrier.
- Prompt files other than `rebase-prompt.md`, `triage-prompt.md` and the cited parts of `implementer-prompt.md` were grepped only, not audited line by line.
- `repairGroups` wiring lives in `superauto.go`, outside the listed files; I classified the helper only.


