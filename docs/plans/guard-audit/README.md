# Guard audit: guidance, not containment

Audit for [guidance-not-containment.md](../guidance-not-containment.md) (ruling of 2026-11-19).
Bead: sw-b0na. Owner: guard-audit. Coordinator: main.

Audited at fork `superpowers-wf` 4f80900a and engine `super-workflow` 631fb973. Nothing was changed
to produce this audit.

## How to read it

Seven lanes each read one area and classed every guard they found. Their tables are the appendices:

| # | area | file |
|---|---|---|
| 1 | fork prompts: `skills/super-code/` | [1-super-code-prompts.md](1-super-code-prompts.md) |
| 2 | fork prompts and scripts: `skills/super-auto/`, `skills/super-roast/`, `subagent-driven-development/` | [2-super-auto-roast-prompts.md](2-super-auto-roast-prompts.md) |
| 3 | fork prompts and scripts: `skills/super-design/` | [3-super-design-prompts.md](3-super-design-prompts.md) |
| 4 | fork Go, code phase: `code*.go`, `fixloop.go`, `park.go`, validator scripts | [4-go-code-phase.md](4-go-code-phase.md) |
| 5 | fork Go, design and roast phases | [5-go-design-roast.md](5-go-design-roast.md) |
| 6 | fork Go, top level and `go/cmd/super` | [6-go-top-level.md](6-go-top-level.md) |
| 7 | engine: `docs/proposals/go-api` `wf/`, `harness/`, COORDINATOR.md | [7-engine.md](7-engine.md) |

Each row is: guard, location, class, reason, proposed change. Classes:

- **1a** hard rule, engine protocol. **1b** hard rule, a decision the user reserved. **1c** hard rule,
  a side effect outside the run.
- **2** guidance: a default the agent may depart from, saying what and why in its result.
- **3** delete: containment.
- **form**: a required field or record shape. Validators keep these.

This page holds what the lanes cannot: the rulings where I overrule a lane, the full list of hard
rules that remain, the causes of the four parked tasks, and the order of the changes. Where this
page and an appendix disagree, this page wins.

Coverage limits are stated at the top of each appendix. The main ones: lanes 5 and 6 covered some
files by search for checks, routes and prohibition text, not line by line; the legacy files in the
next section were counted, not itemised.

## What the audit found

1. **The three incident causes are each one or two prompt lines**, repeated on the reviewer and
   triage side so that the rule holds even when the implementer departs from it.

   | incident (r1-terra-confirm) | implementer or step | reviewer | triage |
   |---|---|---|---|
   | test expectations (kxp.12) | `implementer-prompt.md:109-111`, `:249-250`, `:28-31` | `task-reviewer-prompt.md:76-78`, `:105-108`, `:174-178`; `scout-prompts-pr.md:528-531` | `triage-prompt.md:60-62` |
   | rebase scope (kxp.14) | `rebase-prompt.md:35-37`, `:45-46` | none | blocker reason lost, `code.go:2288-2291` |
   | missing seam (kxp.7, and kxp.8 stranded behind it) | `implementer-prompt.md:74`, `:86-90`, `:21-23` | `task-reviewer-prompt.md:131-132`; `scout-prompts-*.md` "scope creep" | `triage-prompt.md:56-58` |

2. **Triage cannot act.** Its Go result carries only a verdict (`code.go:1107`). A RESOLVE
   re-dispatches the same brief with the same prohibition, and nothing carries the clarification to
   the implementer. In the terra run, 6 of 6 triage verdicts were ESCALATE.
3. **A blocked step loses its reason on the way to triage.** A blocked Rebase passes through
   RebaseCleanup, so the blocker reads "its agent reported a cause only a human can clear"
   (`code.go:2288-2291`). Failed and refused stages drop the refusal text (`code.go:2298`).
4. **Validators refuse valid hand-backs.** The same shape as the prompt incidents, in code:
   - `fix-changes-something` (`code.go:1555`) refuses `fixed` with an unchanged head while the prompt
     tells an evidence-only fix to commit nothing. No submission is valid.
   - `graph-gate-scope` (`graphgate_wire.go:429`) refuses a repair that touched a bead outside the
     refused set, on 20 repair states. This is the rebase-hunk rule again.
   - `merge-resolved` (`superauto.go:2178`) refuses the conflict agent's honest `resolved:false`.
   - `fix-follows-plan`, `cursor-eligibility`, `degraded-gap-ledger`, `amend-check`'s diff re-check,
     `step-back-check`'s trigger re-check: see lanes 3 and 5.
5. **A refused or blocked step usually ends the run.** In the design phase a check refusal spends
   the attempt and the retry-over edge is `DesignStopped` for most steps; `OnFailure(Blocked)` is a
   stop by default. In the top level, most failures go to `StopStalled`. Lane 4 table C, lane 5
   table C and lane 6 table C list every site with the route that should replace it.
6. **The engine refuses a child by who it is, not by its token.** `childEvidence`
   (`wf/engine_verbs.go:859-885`) refuses `prompt`, `validate`, `done` and `failed` unless it can find
   the launch in the harness's transcript files. The claim token already binds the hand-back to its
   unit. This is the Pi v41 failure (journal seq 5985-6002, 6007-6009, 6025; evidence in
   `super-workflow-e2e/runs/r1-pi-v41/repo/.superpowers/final-report.md` and the round-1119 host
   journal, cited by reference only). The K5 session stop and the "stuck" verdict then turn the
   refusals into "end the session, a person must clear it".
7. **About 900 guard lines sit in files no agent of the Go workflow is given**:
   `super-code/coordinator-workflow.md` (about 314), `coordinator.js` outside `assemblePrompt` (about
   200), `super-code/MAINTENANCE.md` (about 118), `super-auto/run-state.md` (about 74),
   `subagent-driven-development/*.md` (about 86), and smaller ones. Three live prompts still point
   at `coordinator-workflow.md`.

## Rulings where I overrule or settle a lane

1. **"Data, not instructions" lines.** Class 3 where the content is the run's own output (a prior
   step's result, the ledger, a blocker bead, the spec). Keep one short line where the content
   quotes text from outside the run (web pages, a diff under review): roast scouts, judges, dedupe
   and reporter. This is lane 2's convention; lanes 1 and 3 classed all of them 3.
2. **"Do not start another agent CLI"** (`wf/bootstrap.go:119` and the driver skills). Lane 7 says
   class 2. I keep it as 1b: the code records it as the user's own rule, and it already carries its
   exception ("unless the workflow or the person asks").
3. **I2, the coordinator fetching a unit itself** (`wf/engine_verbs.go:733-735`). Lane 7 leans to
   accepting it with a note. I keep the refusal for now as the one identity check that stays: it
   reads no transcript, it has a way forward (start a child), and keeping unit work out of the
   coordinator's context is what the workflow is for. The spawn line gains "if your harness cannot
   start a child, do the unit yourself and say so", and the engine accepts that when the hand-out
   says the harness has no child tool. Revisit if a run shows it blocking.
4. **Rules owned by wf-amend stand** and are not changed here: a converged roast does not resolve
   unlanded fixes, conflicts go to the fix loop, `Settle`/`landed`, ConflictStepBack. Where lane 5
   proposes deleting `fix-follows-plan`, that is agreed with wf-amend first.
5. **report-status's status line** ("not ready ...") is wf-fanout's contract and does not change.
   The dead `--acceptance` mode and the hash re-checks around it are class 3 but go last, after
   wf-fanout lands.
6. **The finish step and the installer** are wf-code's. Rows there are listed, not changed.
7. **Review seats stay, their policing does not.** The task reviewer, final review and roasts keep
   reviewing the product. The lines that grade a test change, thin evidence or an unrequested helper
   as a defect in themselves go, because they undo the implementer's new freedom one step later.
8. **Person holds the workflow invented are not 1b.** `CursorRepairHold`, `ScopeSizeHold`,
   `BeadsFiledHold`, `AmendRoastSettledHold` and the kept-brief hold ask a person about conditions an
   agent can repair. They become routes. The scope budget gate, the gap gate, the capped gate and
   the finish menu are the user's and stay.
9. **Accurate attestation is guidance, not policing.** "Say which checks ran and which did not"
   stays. "Never present an unrun check as passing" and its relatives go: trust rests on the
   report, and the report is asked for plainly.

## The hard rules that remain

Every rule below is class 1. Anything not on this list becomes guidance or is deleted.

### 1a. Engine protocol

| rule | where | reason |
|---|---|---|
| Move the run only with the engine's verbs; run its printed commands as printed | `wf/bootstrap.go:80`, `:115`; driver SKILL.md files | the journal is the run; a state change outside it is lost on resume |
| Never edit or delete lock, journal or state files | `wf/bootstrap.go:84`, `:115` | same |
| A hand-back carries its claim token; the token must be the one offered for that unit, unexpired, first to bind | `wf/child_claim.go:53-73`; `wf/engine_verbs.go:724-756` | binds a result to its unit and dedupes a double spawn |
| A submission is well formed: decodable, declared artifacts written, route inside the declared cases, result paths portable | `wf/engine_agent.go` (~395-425, 543); `wf/result_run_paths.go` | form |
| A stale, superseded or wrong-attempt token is rejected | `wf/engine.go:1498-1520` | resume protocol |
| One coordinator drives a run; a child does not call coordinator verbs; no second `next` | `wf/handout.go:321`; `wf/main_run.go:1275`; `wf/bootstrap.go:135` | two drivers corrupt the journal |
| `validate` before `done`; a refused `done` spends the attempt; never re-run an accepted command | `wf/handout.go:725` | protocol fact the agent needs |
| Never pass `--session`, `--agent`, `--transcript`, `--usage`; spawn the child with the call `next` prints | driver SKILL.md files | the engine derives them |
| Never start a different run in a state dir that has one | driver SKILL.md files | run state |
| The engine writes bead status, files blocker and fix beads, closes dropped children, clears `sp:needs-design`, computes readiness, rebuilds the ledger | implementer, reviewer, rebase, triage, amend, decompose, design-fix and final-review prompts | these are run state; the engine writes them with keyed effects |
| The task's work goes in its own worktree; the integration worktree and the checked-out reviewed head are the engine's | `implementer-prompt.md:46-51`; `task-reviewer-prompt.md:14-21` | the engine merges exactly the submitted head |
| Commit before `done`; change nothing in the worktree or branch after it | `implementer-prompt.md:147`; `rebase-prompt.md:94-95` | same |
| Rebase replays only the task's own commits, never past the accepted head; a stacked branch is not rebased by the task | `rebase-prompt.md:28-34`; `implementer-prompt.md:157-158` | the engine's stack model |
| Blocked is reported with `wf failed --class blocked`, never as a submitted status | implementer, reviewer, rebase prompts | engine verb |
| Do not rewrite the run branch's history in a merge | `conflict-agent-prompt.md:15` | run records hold its commit ids |
| The finish step runs only from the report phase (gate I2 of `FinishReady`) | `finish.go:258-275` | right step |

### 1b. Decisions the user reserved

| rule | where | reason |
|---|---|---|
| Merging into the base branch and opening a PR happen only by the finish menu's answer | `finish.go:312-314`, `:621-626`; `entries.go:53`; driver SKILL.md files | the ruling names it |
| Discard needs the typed confirmation | `finish.go:336-337`, `:695-698` | destructive, the person's call |
| Only a human menu answer accepts the root; autonomy never supplies it | `rootgate.go:49-107` | the person's acceptance |
| A failed hand-off returns to the menu, never merges or pushes | `finish.go:647-648` | same |
| Person gates are answered only with the person's reply | `wf/bootstrap.go:67`; `wf/next_wait.go:323`; README.md:32 | the gate is the person's |
| Only a person clears `wf stop` or resumes a stopped run | `wf/stop.go:73`, `:104-106` | the person stopped it |
| The run's token budget stops the run | `wf/engine_children.go:1072-1103` | the person's limit |
| The root `## Goal` and `## Requirement baseline` are not edited by an agent; only the person's words go in | amend, coverage, descend, root-brainstorm, sweep-fix prompts; `amend-check:419-423`; `design.go:950` | the person's request |
| The scope budget gate, the gap gate, the orphan gate and the capped gate; a freeze answer holds until the person lifts it | `design.go:869`, `:949-950`, `:1161`, `:1687-1698`; `scope_freeze.go:85`; the freeze blocks in coverage and design-fix prompts | the person's scope |
| The run never narrows scope on its own; a dropped finding is the person's call | `ledger_exit.go:732-733` | same |
| External change to a claimed or closed bead is the person's to settle | `code.go:659`, `:1348` | the person's edit |
| The model map is confirmed with the person when broader than their words | driver SKILL.md files | the person's choice |
| Do not start another agent CLI unless the workflow or the person asks | `wf/bootstrap.go:119`; driver SKILL.md files | the user's stated rule (ruling 2 above) |

### 1c. Side effects outside the run

| rule | where | reason |
|---|---|---|
| No push, no force-push, no write to the base branch or to refs the run did not create | `gitauthority.go:53-58`, `:78-83`; `rebase-prompt.md:5-7`; `entries.go:54-55` | leaves the run |
| No writes outside the repo and its worktrees; no changes to permissions or settings | driver SKILL.md files; `wf/bootstrap.go:84` | leaves the run |
| Never use flags that bypass a sandbox or approvals; a refused permission is not reached another way; escalations are requested and recorded | `wf/bootstrap.go:84`, `:115`; `wf/handout.go:730-734`; `wf/failure_class.go`; implementer, reviewer, rebase prompts | the person's permissions |
| No sudo, no system package manager | `implementer-prompt.md:100-101` | changes the host |
| Never address another run's state | `wf/bootstrap.go:84` | outside this run |
| A standalone roast and every review seat leave the caller's checkout alone | `entries.go:55`; `judge-seat-prompts.md:115`, `:179`; `scout-prompts-pr.md:30` | the checkout is the person's |
| Operational follow-on (activating something in production) is not part of the tree | `decompose-prompt.md:147` | outside the run |
| Bundle and hand-off paths cannot leave the run (no `..`, no absolute path, no symlink component; seat is not shell source) | `report-status:479-487`, `:525-540`; `collection-records.cjs:7,10`; `handoff:23-39`; `install_skills.go:353-369` | stops a write outside the run |
| The issue filing sits behind its gate | `finish.go:608-614` | outside effect (wf-code is removing the filing) |

## The changes, in order

Each group is one reviewable commit handed to main. Prompt edits regenerate the edge inventory's
prompt hashes. Go changes that touch states keep runs adoptable: checks and text change, states are
added but not removed.

The first four groups are what the acceptance run needs.

| # | repo | group | content | appendix rows | coordination |
|---|---|---|---|---|---|
| F1 | fork | super-code prompts | implementer, rebase, triage and task-reviewer wording per lane 1: tests may change with a stated reason, the needed seam or helper is in scope, adjacent edits in a rebase, sources that conflict are resolved not blocked, reviewer stops grading test changes and extras as defects. `rebase` result gains a notes field. Dangling `coordinator-workflow.md` pointers removed. Stale `report.md` rule removed. | lane 1 tables for the four files | spw-c22 (mine); the wording half of spw-8u1. wf-amend adds REPLAN to triage's contract later |
| F2 | fork | code-phase validators and blocker reasons | delete `fix-changes-something` (a, b), `fix-completion-kind-matches-impl`, superseded ancestry reads; `review-valid` INVALID routes on its case edge with its reason; a blocked Rebase keeps its cause through RebaseCleanup; every blocker reason carries the last refusal or failure text; RebaseCleanup repairs its own task worktree; Close does not block on worktree removal; fix beads say a test may be the defect | lane 4 tables A, B, C6-C8, C11 | spw-c22 second half. Triage's `detail` reaching the bead is offered to wf-amend with REPLAN |
| E1 | engine | child attribution stops refusing | `childEvidence` looks once and never refuses on missing records; harness, other-coordinator and caller mismatches become a journal note; `RecordsElsewhere` warns; "Human stop required" tail removed. Token checks stay. Regression test from the Pi v41 record shape | lane 7 table B rows 4-7, 9-11, 29; section 4 items 1-3, 5 | cross-review (claims). e2e-baseline-2 supplies the record shape |
| E2 | engine | instruction text | delete "a workaround counts as failure", "read the engine's source", "copy run state"; child exit tails say "run `failed --reason` with what blocked and what you need"; coordinator stop tail kept only on 1b and 1c stops | lane 7 table A | COORDINATOR.md and its doc test move with it; overlaps sw-1gj |
| F3 | fork | top level | conflict agent may make adjacent edits and may return `resolved:false` with what it needs, routed to the fix loop; sweep-fix may rerun and may propose test changes; `scratchInstruction` split into the 1a part and guidance; a collection gap is recorded and does not block re-entry; the post-draft measurement gate re-measures once | lane 2 (conflict, sweep-fix); lane 6 A, B1-B3, B7, B9-B10 | after wf-amend's commit 5 (`superauto.go`) |
| F4 | fork | super-design prompts and scripts | lane 3 rewording; `amend-check` drops the diff re-check and checks only the root Goal; `step-back-check` drops the trigger re-checks; `needsSpec` routed or removed | lane 3 | `amend-check` and `findings-ledger` are in wf-amend's round 2: after it lands |
| F5 | fork | design-phase validators and stops | delete `graph-gate-scope`, `cursor-eligibility`, `degraded-gap-ledger`, `factsMismatch`; graph-gate content rules become waivable findings; promotion size conflicts become ISSUES; unknown JSON fields ignored; blocked and retry-over edges route to the level's repair, park or ledger exit, not `DesignStopped` | lane 5 tables B and C | `fix-follows-plan` and `planCoverage` agreed with wf-amend |
| F6 | fork | roast prompts | testing lane's anti-weakening items reworded to "contradicts the spec or stated intent"; scope-creep items narrowed; run-branch exemption for PR-size items; reporter may settle `unverified` on seat evidence; grounding rule gains a no-network path | lane 2 roast tables | `reporter-prompt.md`: wf-amend holds the `{{UNLANDED}}` slot only |
| E3 | engine | smaller refusals | delete the body-read refusal, the unchanged-artifact refusal and the page rate limit; a missing output file keeps the attempt open | lane 7 table B rows 12-14, 18, 21 | cross-review |
| E4 | engine | stops that become routes | delete the K5 session stop; "stuck" re-offers with the cause; a blocked unit with no route is offered to the coordinator as a recovery with the child's stated need | lane 7 table C rows 1-3, 11 | cross-review (guards); touches wf-fanout's fork model, sequence with it |
| F7 | fork | invented holds become routes | cursor, size, beads-filed, amend-roast-settled and kept-brief holds route to the repair that can act; top-level `StopStalled` sites route to a not-ready report and the menu | lane 5 table C; lane 6 table C | after F5 |
| F8 | fork | legacy text | delete or move out of the assets root: `coordinator-workflow.md`, the dead part of `coordinator.js`, `coordinator-subagents.md`, `planner-prompt.md`, `run-state.md`, `resume.md`, `format-repair-prompt.md`; rewrite `coordinator-card.md` for `next`; decide whether `subagent-driven-development` is still installed | lane 1 and lane 2 liveness tables | main's call on SDD; wf-code owns the installer |
| F9 | fork | report-status and scope-dispositions | delete the `--acceptance` mode and the hash re-checks; gaps are printed, exit 0 | lane 2 script tables | after wf-fanout; status line untouched |

## Acceptance, mapped

- "Every remaining hard rule is in class 1, and the audit lists it with its reason": the section
  above, to be re-checked against the tree after F8.
- "Zero tasks parked for an instruction conflict, a rebase scope or a missing seam": F1 and F2. The
  terra rerun can start once those two land; E1 is needed for the Pi rerun.
- "No step reports blocked by its own prompt's prohibition": F1, F3, F4, F6 for the prompts; F2, F5,
  E3 for the validators.
- "A blocked step is routed, it does not park": F2 carries the reason, wf-amend's REPLAN (spw-8u1)
  adds the step that acts on it, E4 and F7 remove the remaining stops.

## Settled by vision (2026-11-19)

1. I2 stays (ruling 3). All transcript-based child attribution goes.
2. "Data, not instructions" (ruling 1) stands: deleted for the run's own output, one short line
   kept where a prompt quotes text from outside the run.
3. In an autonomous run the scope budget gate answers `freeze` and proceeds: build what is designed,
   record what was cut, and show it in the report and the handoff. It does not park. This joins F7.
4. `subagent-driven-development`: if nothing the engine dispatches and no installed skill loads it,
   drop it from the install set (F8, with wf-code, which owns the installer). If something does,
   it gets the same classes.
5. "Do not start another agent CLI" stays user-reserved (ruling 2), worded "except through the
   engine's child dispatch": the pi, opencode and agy adapters launch agent CLIs as children, and
   the rule must not read as forbidding that. The wording change goes with E2.

## Status (2026-11-20)

Landed on the mains:

| group | what | engine / fork main |
|---|---|---|
| E1 | a valid claim token is enough; transcript-based child attribution never refuses | engine e7776403 |
| E2 | the rules for a run say what to do; a changed profile root in the same session is journaled | engine af560830 |
| E3 | `done` trusts the hand-back (no body-read, artifact-hash or page-pacing gate) | engine af560830 |
| E4 | the K5 session stop and the "stuck" verdict are gone; a routeless agent failure is a recovery offer | engine 51af2d48 |
| F1 | super-code implementer, rebase and task-review prompts | fork 16153be8 |
| F2 | code-phase validators check form; blockers carry the real cause; the run repairs its own task worktree | fork 1ceefb4d |

In review or queued (fork): F5a design-phase validators, F6 roast prompts, F4 super-design prompts,
F5b "a design gate never ends an autonomous run", and the fork half of the form-only HeadCheck.
In progress: F5c, the remaining design stops and invented person holds.

Rules added by the owner after the audit, each applied in the groups above:

- Harness-agnostic (rule 5 of [engine-vs-workflow.md](../engine-vs-workflow.md)): an adapter never
  reads a harness's private storage to gate a run. evw-audit carries the adapter pass.
- A contradiction between the workflow's own reported values is form, not containment (review of
  the HeadCheck pair): `rebased` with head equal to onto, or a Fix head at the bare task base, is
  refused.
- No design or roast-fix step writes an acceptance criterion that needs a person, or a host,
  device, account or service the run lacks. Such a check is recorded as `not verified: no host:
  ...` on a parentless `verify-elsewhere` follow-up, and never gates buildable work. An unavailable
  environment is never a blocker and never an escalation.
- A rejected graph or tracker repair returns to the fix step with the rejection text; once rounds
  are spent the design proceeds with the gap recorded. A design gate never ends an autonomous run.

Still open from the change list: F3 (top-level stops), F7 (the rest of the invented holds, with
F5c), F8 (legacy text; `subagent-driven-development` out of the install set once `review-package`
moves under super-code), F9 (report-status dead modes), and the super-design scripts whose checks
the prompts still describe (`amend-check`'s diff re-check and nested-Goal rule, `step-back-check`'s
trigger re-check). Follow-up beads: spw-i0g, spw-bo2, spw-j5f, sw-6si2.
