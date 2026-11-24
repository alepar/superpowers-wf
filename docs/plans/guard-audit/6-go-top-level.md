Audit of the top-level/auto Go workflow against the guidance-not-containment ruling. Read only, no files changed.

Path prefixes: `sa/` = `superpowers-wf/go/superauto/`, `cmd/` = `superpowers-wf/go/cmd/super/`.

**Coverage.**
- Read in full: `superauto.go`, `entries.go`, `finish.go`, `coordinator.go`, `kept_brief.go`, `crosscheck.go`, `cursor_repair.go`, `promotion.go`, `promo_stepback.go`, `repair.go`, `rootgate.go`, `ends.go`, `checker_examples.go`, and `cmd/` `handback.go`, `main.go`, `successor.go`, `models.go`, `eval.go`, `driver_skills.go`.
- Grep plus partial reads only: `report.go`, `report_facts.go`, `runmd.go`, `scripts.go`, `params.go`, `envfacts.go`, `preflight.go`, `skills.go`, `successor.go`, `depth.go`, `promo_ledger.go`, `spec_delta.go`, `context_provenance.go`, and `cmd/install*.go`.
- Not opened: `coverage_render.go`, `receipt_tail.go`, `preflight_tracker.go` (only grep hits seen), the skill prompt files and the shell scripts under `skills/`.
- Several validators defined here are wired in `design.go` or `scope.go` (other lanes); their refusal routes are marked "wiring elsewhere" and not verified.

## Table A: instruction text

| file:line | guard | class | reason | proposed change |
|---|---|---|---|---|
| `sa/skills.go:221` | `scratchInstruction`, bound into every agent prompt: "Use only `{records}/scratch/<state>/` and your task worktree; never delete a file you did not create; never touch the coordinator's files." | 2, with a 1a part | "Never delete a file you did not create" forbids a refactor that removes a file. "Use only ... your task worktree" contradicts ConflictAgent and SweepFix, which are bound to the integration worktree. Only the coordinator's files (run state) part is protocol. | Reword: "Your scratch dir is X. Work in the worktree you were given. Do not edit run state or journal files (1a). Delete only what the task requires, and say so in your result." |
| `sa/superauto.go:2296` | Sweep-repair bead body: "Scope fence: approved spec only; preserve Goal." | 2 | Scope fence on the implementer; a sweep fix may need a seam or helper. | "Default scope: the approved spec. Go beyond it when the fix needs it and say what and why." |
| `sa/superauto.go:2234`, `:245`, `:2274` | SweepFix is "diagnose without edits"; `topSweepFixOut.Fixed` is a "legacy wire field; never authorizes edits or routing" | 3 | The agent sits in the worktree with git authority but may not fix, and a claimed fix is ignored. | Let SweepFix fix when the cause is local; `Fixed:true` routes straight to a re-measure. See B7. |
| `sa/superauto.go:2180-2183` | Refusal text: "resolved:false: merge aborted; retry from the clean worktree, preserving the prior submitted/abort evidence in the run journal" | 3 for the refusal, 1a for the journal part | An honest "could not resolve" is treated as a bad hand-back. | Accept `resolved:false` with `blocked` and `needs` text. See B1. |
| `sa/entries.go:53` | `describeDevelopment`: "push only at the finish choice" | 1b/1c | Push and the base merge are reserved. | Keep. |
| `sa/entries.go:54` | `describeDesign`: "never push" | 1c | Outside effect. | Keep. |
| `sa/entries.go:55` | `describeRoast`: "review the target read-only; write only assigned scratch and run records; never commit, push or change the tracker" | 1c | A standalone roast runs in the person's checkout (`Worktree "."`), with no run branch. | Keep. Applies to the standalone entry only. |
| `sa/kept_brief.go:369` | `keptBriefHoldQuestion`: "... Only a person may answer." | 1b by form, 2 in effect | The "set-aside" answer is only a deferral already listed in the report. | Make it policy-answerable (set-aside) in autonomous runs. See C. |
| `sa/cursor_repair.go:101` | `CursorRepairHold` (Reserved): "repair the tree or declaration, then retry ... Only a person may answer." | 2 | The trigger is a missing `sp_size` or bad ancestry, which the writer agent can repair. | Route the reason to the decompose/repair writer first; ask a person only after that fails. |
| `sa/cursor_repair.go:142-149` | Check text: "remove sp:needs-design; retain leaf task" / "repair declaration/ancestry before returning" | 2 | Names the fix, which is good guidance, but it is delivered as a refusal. | Apply the correction in Go; `CursorRepair` already computes the same one. See B14. |
| `sa/checker_examples.go:17,19` | Graph-gate refusal literal: "never promote a task that owns one file"; "a sweep, blocker, fix or verify-elsewhere bead is the workflow's own, never design material" | 2 | Calibration copy of the graph-gate text. | Owned by the graphgate lane; update the literal when that text changes. |
| `sa/finish.go:312-314`, `:621-626` | Finish menu, Reserved | 1b | Base merge. | Keep. |
| `sa/finish.go:336-337`, `:695-698` | Typed "discard" confirmation, Reserved | 1b/1c | Destructive. | Keep. |
| `sa/finish.go:608-614` | `FeedbackGate` in front of `gh.IssueCreate` | 1c | Outside effect. | Owned by wf-code (being removed). |
| `sa/finish.go:647-648` | "Never a merge or a push" on a failed hand-off, which goes to the menu | 1b | | Keep. |
| `sa/rootgate.go:49-52` | "Autonomy never supplies acceptance: only a human menu answer of merge or pr is accepted" | 1b | | Keep. |
| `sa/superauto.go:806-808`, `:1105-1106`, `sa/entries.go:438-440` | `StaleGate`, `RedesignGate`, `FixGate` questions | 2 | Policy-answerable with a park note; they do not block. | Keep. |
| `cmd/handback.go:119` | "Your final report to the person is that handback: relay it whole, ending with its records: and report: lines." | 2 | Anti-forgetting guidance. | Keep. |
| `sa/params.go:139` | `suite-command` is required, "never derived" | 2 | Launch refusal for a repo with no test command. I did not check whether an explicit "none" is accepted. | Allow an explicit none; the report then says the suite was not measured. |
| `sa/preflight.go:137-172` | `GitAuthorityCheck` refuses the launch unless AGENTS.md at the committed base holds the current managed section | 2 | It polices the version of guidance text, and the remedy requires a commit on the base branch. | Refuse only when the section is absent; warn when stale. Overlaps wf-code (installer). |
| `sa/depth.go:714-720`, `sa/preflight.go:26-30` | Depth and git-writable preflights | form / environment | Remedy is printed. | Keep. |
| `cmd/install_skills.go:353-369` | Refuses to write through a symlink ("install writes only inside the repo") | 1c | | Owned by wf-code. Keep. |
| `cmd/install_skills.go:60`, `:285`, `cmd/install.go:130` | Manifest, conflict and marker refusals with remedies | form | | Owned by wf-code. |

## Table B: validators

| file:line | validator | checks | form or content | on refusal → where | class | proposed change |
|---|---|---|---|---|---|---|
| `sa/superauto.go:2178-2190` | 1. `merge-resolved` check on ConflictAgent | `resolved` must be true | Content: refuses a valid, honest false | 2 retries → `ReportStalled` → `StopStalled` | 3 | Accept false plus what blocked. Route to the fix loop (the standing ruling sends conflicts there) or to a not-ready report and the menu. |
| `sa/superauto.go:964`, `:1896-1905` | 2. `ReportCollect` (report-status collect) | Review evidence files preserved | Evidence policing | Exit 3 or 4 raises `collectionGaps`, which permanently blocks re-entry (`capOf` `:510`, `:1949`, `codeExitBudget` `:529`, `:2265`, `:2286`). Exit 2 gets one retry, then `StopHard` (`:1905`). | 3 | Record the gap in the report and do not block re-entry. Exit 2 goes to the report, not a hard stop. |
| `sa/superauto.go:1400`, `:2317` | 3. `SweepRepairCollect` | Same | Same | Any non-preserved exit → `StopStalled` | 3 | Record it and re-measure. |
| `sa/superauto.go:2006`, `:2100`, `:2018-2030` | 4. `StepBackResultCheck` (schema, `results.go`) then the `step-back-check` script | Record against the round's keys and ledger | Form plus cross-reference | Exit 3 → one re-dispatch, then the cap test goes local. Has a way on. | form | Keep. I did not check whether the reject reason reaches the re-dispatch. |
| `sa/superauto.go:2057-2058` | 5. `ScopeFilterResultCheck` (schema, `results.go`) | Schema | Form | 2 failures → loop exit with "degraded-scope": the fix round is skipped | form, bad route | On failure treat every key as in-scope and continue to the fix beads. |
| `sa/superauto.go:1058-1081` | 6. `ConvergedTest` | Roast readable and not degraded; a converged verdict is overridden while the ledger holds open final-review findings | Machine read | Bad → ledger exit; open → fix loop | keep | Consistent with the standing "roast convergence does not resolve unlanded fixes" ruling. |
| `sa/superauto.go:1343-1360`, `:2282-2300` | 7. `SweepDiagnosis` | Re-reads the receipt and identity; drops the agent's diagnosis if the measurement changed; masks it; ignores `Fixed` | Re-verification of an attested result | `noRepair` → report not ready; errors → `StopStalled` (`:1363-1364`) | 3 | Trust the diagnosis; honour `Fixed`. |
| `sa/superauto.go:1310-1338`, `:2240-2271` | 8. `SweepMeasurementRead` | Receipt against tree identity; exits 124-127; "INVALID unchanged post-repair identity" | The workflow's own measurement | Report not ready, no stall; read errors → `StopStalled` (`:1341-1342`) | 2 | Keep the logic. Send read errors to not-ready as well. |
| `sa/superauto.go:1541-1561`, `:1610-1613` | 9. `ReportMeasurementGate` | Re-observes the suite pair after the report is rendered | Re-verification | Changed → INVALID facts → `ReportPairInvalidChecked` → always `StopStalled` | 3 | Re-measure once (`SweepPrepare`), or report not ready and go to the menu, as fix-loop-depth §8 does for every other sweep problem. |
| `sa/superauto.go:1564-1608`, `:1648` | 10. `ReportPairInvalidChecked` | Parses run.md to verify the edge's own write | Re-verification of the workflow's own effect | Failure → `StopStalled` | 3 | Delete; the edge outcome is enough. |
| `sa/kept_brief.go:93-130`, `:78-91` | 11. `checkKeptBriefs` / `keptBriefSizeErr` | Each needed id answered once; brief non-empty; valid size naming files; `unbriefed` needs a reason | Form plus completeness, with an escape (`unbriefed`) | Wiring in `scope.go`. A failed repair declines every bead (`:51`, `:179-187`), which is never re-offered → person hold | form OK, route 2 | A failed repair should not mark everything declined for good. Admit the bead with the finding text as its brief, or allow another attempt. |
| `sa/kept_brief.go:277-307`, `:404-419` | 12. Brief-write and park guards | Bead unchanged since admission | Protects a person's concurrent edit | Skip, exit 0 | keep | None. |
| `sa/crosscheck.go:73-103`, `:184-198` | 13. `checkFixPlan`, `checkCrossCheck`, `conflictsAgainst` | Fields present, one fix per entry, references resolve | Form | Wiring in `design.go` | form | Keep. |
| `sa/crosscheck.go:151-179` | 14. `planCoverage` | A fix for every open work item, and no other entry | Completeness with no way to decline | Wiring in `design.go` | 2 | Add `declined[{entry, reason}]`, which escalates the entry. |
| `sa/crosscheck.go:208-258` | 15. `fixAgainstPlan` | The fix pass settled only the plan's entries and keys | Scope policing of a valid hand-back | Wiring in `design.go` | 3 | Accept; record off-plan settlements in the result and ledger. |
| `sa/cursor_repair.go:126-155` | 16. `cursorWriterCheck` | No open non-epic still labelled `sp:needs-design` in the tracker | World state, not the hand-back | Writer's retry → design stop | 3 | Delete. `CursorRepair` (`:78-122`) applies the same correction downstream. |
| `sa/promotion.go:66-112` | 17. `validatePromotionRows` | One row per open child, a reason, verdict/test pairing; a structural child must stay a leaf | Form; the message lists the expected ids | Wiring in `design.go` | form | Keep. Coerce the structural-leaf rule in Go, not by refusal. |
| `sa/promotion.go:15-25` | 18. `promoOut.UnmarshalJSON` | `DisallowUnknownFields` | Over-strict form: any extra field refuses the hand-back | Decode error → retry | 2 | Ignore unknown fields; reject only the legacy `promoted` key if it still matters. This will bite weaker models. |
| `sa/promo_ledger.go:92-110` | 19. `parkedPromotionDecision` | Re-runs the graph gate per promotion | Machine | Withheld and recorded in the ledger; no block | keep | None. |
| `sa/promo_stepback.go:40-74` | 20. `stepBackCloseScript` | Closes a dropped child only if unstarted | Protects started work | Keep and print why | keep | None. |
| `sa/finish.go:258-275`, `:502-505` | 21. `FinishReady` (gate I2) | Report exists, phase is report, status is not stalled | Form (right step) | → `FinishStalled` | 1a | Keep. |
| `sa/finish.go:276`, `:514-568` | 22. `VerifyTests` / `VerifyRecorded` | Re-runs the suite at finish (`SkipIfGreen`) | Duplicate verification | Red or unverified → on to the menu, recorded; errors → stall (`:536-537`, `:564`) | 2 | Keep (cheap). Send errors to the menu too. |
| `sa/rootgate.go:53-107`, `sa/finish.go:424-447`, `:742-753` | 23. `RootGateOf` and `landedTip` | Ready, green, no open findings, close-eligible, human accepted, tip unmoved | Decides the epic close | Keeps the root open and concludes | 1b | Keep. |
| `sa/finish.go:861-881` | 24. `handoffPlanOf` | A coordinator, a command and a status line exist | Form | → menu | 1b | Keep. |
| `sa/superauto.go:776-779`, `:1783-1808`; `sa/entries.go:112-154`, `:766-811` | 25. Tracker preflight | bd answers | Environment | `StopHard` with a remedy | keep | Drop it for `superroast`, a read-only roast that "never changes the tracker" (`sa/entries.go:804-811`). |
| `sa/superauto.go:1932-1933`, `:2275` | 26. `graphGateState` after regression and sweep filing | Graph gate | graphgate lane | → `StopRestart` / `StopStalled` | owned elsewhere | Send the refusal to the report as not ready. |
| `sa/superauto.go:1898`, `:1992`, `:2023`, `:2354`; `sa/entries.go:682` | 27. "bad invocation: fix the call and re-run" loops | Script exit 2 | Form | Re-runs the same fixed argv once, then `StopHard`, degrade or stall | 3 | The retry cannot change the argv, so it repairs nothing. Go straight to not-ready with stderr in the report. |

## Table C: parks, halts and dead ends

| file:line | site | trigger | proposed route |
|---|---|---|---|
| `sa/superauto.go:1899-1900` (read at `:510`, `:1949`, `:529`, `:2265`, `:2286`) | Collection gap blocks every later re-entry | Collect exit 3 or 4 | Record the gap; let the fix loop, regression pass and sweep repair run. |
| `sa/superauto.go:1905` | `StopHard` "collection call never repaired" | Collect exit 2 twice | Report with the gap. |
| `sa/superauto.go:2176-2177`, `:2189` | `StopStalled` "conflicts unresolved" | ConflictAgent false or failed twice | Fix loop, or not-ready report and menu, carrying the conflict text. |
| `sa/superauto.go:2169` | `StopStalled` "gate close failed" | bd close refused | Skip the close and note it in the report. |
| `sa/superauto.go:1612`, `:1607`, `:1648`, `:1561` | `StopStalled` "report invalidation persisted" | Tree moved after the draft | Re-measure once, else not ready and the menu. |
| `sa/superauto.go:1305-1306` | `StopStalled` | `sweep-repair.json` unreadable | Treat as an empty record and measure. |
| `sa/superauto.go:1341-1342`, `:2228` | `StopStalled` | Measurement unreadable or blocked | Report not ready (the `:2227` path already does this). |
| `sa/superauto.go:2272-2273`, `:1363-1364` | `StopStalled` "diagnosis unavailable" | SweepFix failed twice or blocked | `noRepair` → report not ready. |
| `sa/superauto.go:1380`, `:1388-1389`, `:2275` | `StopStalled` | Filed sweep bead not found, or graph gate | Report not ready. |
| `sa/superauto.go:2307-2309`, `:2317`, `:2323-2324` | `StopStalled` | Repair intent, collect or settle failed | Re-measure and report. |
| `sa/superauto.go:2335-2341`, `:2358`; `sa/entries.go:655-672`, `:684` | `StopStalled` | Report inputs, head, render or status call failed | Little can act here; keep, but print the cause and resume command. |
| `sa/superauto.go:2057-2058`, `:2064-2065`, `:2086-2087` | Loop exit, fix round skipped | Scope agent, scope compute or punch projection failed | Default every finding to in-scope and file the fix beads. |
| `sa/superauto.go:1940-1942`, `:1978`, `:1800-1802` | `StopRestart` | Regression filing, keys file or drift read failed | Mostly tracker writes; needs the repair step `ends.go:17-20` admits is missing. |
| `sa/ends.go:20` (sites `:1364`, `:1802`, `:1942`, `sa/finish.go:753`) | `endsTrackerUnrepaired`, "no repair wired yet: a known gap" | bd refused a write | Add an agent repair step that receives the bd error. |
| `sa/superauto.go:1876` | `StopCappedBlocking` | Design roast capped with Blocking findings | Carry the findings forward (the `fixPark` pattern, `sa/depth.go:100`) or ask at a person gate. Not a terminal. |
| `sa/superauto.go:1877` | `StopDesign` | Any super-design stop | Design lane; the cause should come back as "what I need". |
| `sa/repair.go:39-40` | Design stops | Repair agent failed twice or blocked | Park the level's findings and go on. |
| `sa/superauto.go:1847-1848` | `StopAsk` | Phase unparsable (including `capped-blocking`), or no epic | Human decision; acceptable. With an epic present, default to the code entry. |
| `sa/superauto.go:1787-1788` | `StopHard` "plugin.json read unavailable" | gh unreachable | Should take the `skillUnknown` "warn, continue degraded" edge (`:1818`). This assumes the engine routes Unavailable before the closure runs; not verified. |
| `sa/superauto.go:1797-1798` | `StopHard` | Branch head unreadable before the roast | Skip the roast; report not ready. |
| `sa/superauto.go:1783-1795`, `:1807`, `:1813`, `:1865`; `sa/entries.go:144-163`, `:805-815` | `StopHard` (environment) | bd, worktree or records dir unusable | Keep; remedy printed. Exception: superroast's tracker check. |
| `sa/entries.go:726-729`, `:733-736` | supercode ends on Budget, Outage, Blocked or Stalled with no report | Any non-drained Code exit | superauto relaunches up to three times and always collects and reports (`sa/superauto.go:1882-1891`). Do the same here and route to `ReportEntry`. |
| `sa/entries.go:462`, `:477` | Restart: `blocked` terminal | Ledger exit or fix-loop filing failure | Report step. |
| `sa/finish.go:674-676` | `FinishStalled` "merge failed" | Base not checked out in `{repo}`, or a conflict | Back to the menu with the reason in run.md, as a failed hand-off does (`:650-658`). |
| `sa/finish.go:687-689` | `FinishStalled` "push or PR create failed" | No remote, auth, or the PR already exists | Back to the menu with the reason. |
| `sa/finish.go:570-571`, `:552` | `FinishStalled` | Ledger unreadable before the menu | Go to the menu with "findings unreadable" in the root line (`ledgerUnreadable` already exists, `sa/rootgate.go:143`). |
| `sa/finish.go:495-499`, `:504`, `:536-537`, `:564`, `:753` | `FinishStalled` | Run files, receipt or root close | Keep `:504` (wrong step). The rest go to the menu or keep the root open. |
| `sa/kept_brief.go:369` (wiring in `scope.go`) | Person hold | A kept finding could not be briefed, or the repair failed | Autonomous: set aside and report. Otherwise re-brief with the reason. |
| `sa/cursor_repair.go:101`, `:105`, `:120` | Reserved person hold | Missing `sp_size`, bad ancestry, or a read or write error | Writer agent with the reason first. |
| `sa/finish.go:621-626`, `:336-337` | Menu and discard confirmation | By design | Keep (1b). |

## Top 10 guards most likely to block a step's own goal

1. **Collection gap** (`sa/superauto.go:1899-1900` and its readers). One missing evidence file disables the fix loop, the regression pass and sweep repair for the rest of the run.
2. **ConflictAgent `merge-resolved` check** (`sa/superauto.go:2178-2190`). An honest "could not resolve" is refused twice and ends in `StopStalled`. This is the rebase-style park the ruling names.
3. **`fixAgainstPlan`** (`sa/crosscheck.go:208-258`). A fix pass that had to touch anything outside the cross-checked plan is refused.
4. **`scratchInstruction`** (`sa/skills.go:221`). It is on every agent prompt; it forbids deleting files and contradicts the worktree binding of ConflictAgent and SweepFix.
5. **Post-draft `ReportMeasurementGate`** (`sa/superauto.go:1541-1613`, `:1648`). Any tree movement after the draft ends in `StopStalled`, with a second validator checking the workflow's own write.
6. **Sweep repair chain** (`sa/superauto.go:2234-2324`, `:1343-1389`, `:2296`). Diagnose-only, `Fixed` ignored, diagnosis dropped on re-read, a "Scope fence" in the bead, and six separate exits to `StopStalled`.
7. **`planCoverage`** (`sa/crosscheck.go:151-179`). Every work item must get a planned fix; there is no slot to decline one.
8. **Kept-brief repair** (`sa/kept_brief.go:51`, `:179-187`, `:369`). One failed repair declines every bead permanently and leaves a person-only hold.
9. **Scope filter and punch failures** (`sa/superauto.go:2057-2087`). A malformed filter result skips the whole fix round.
10. **`cursorWriterCheck` and `CursorRepairHold`** (`sa/cursor_repair.go:101`, `:126-155`). The check refuses the writer for tracker state that the next state would correct in Go, and a missing `sp_size` ends at a Reserved gate.

Close behind: the "fix the call and re-run" retries that cannot change their argv (B27); supercode ending without a report on any non-drained exit; and Merge/OpenPR failures stalling when they could return to the menu.

**Class 1 rules that remain in this scope:** the finish menu and discard confirmation; root acceptance (`RootGateOf`); push only at the finish choice; the hand-off never merging or pushing; `gh.IssueCreate` behind a gate (wf-code); the installer's symlink confinement (wf-code); gate I2 (right step); and the run-state part of `scratchInstruction`.

