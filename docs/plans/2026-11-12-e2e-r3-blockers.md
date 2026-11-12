# Fix plan: e2e r3 blockers (sw-2ku items 18-22, 16-17) (2026-11-12)

Owner: main coordinator, prj/super-workflow. Design: vision tab. Implementer: one autonomous
super-auto run, both roasts on.

Repos and bases:
- **superpowers-wf** (this repo): fork main @ 65cede52, plus the sw-2ku landing (spw-4dv + spw-3bo)
  once main lands it.
- **super-workflow** engine (`docs/proposals/go-api`): main @ be4c948, plus the sw-2ku landing.

This plan assumes the post-sw-2ku design: run records under `{records}`, typed agent results,
`context: fresh` on every instruction. If it starts before sw-2ku lands, rebase onto it before the
roast; do not re-implement any sw-2ku item here.

The merge policy (AGENTS.md) applies: one branch per repo, landed as one rebase-squashed commit.
The review scope rule (AGENTS.md §Review scope) applies to this run's roasts: code only.

Evidence: `/var/home/alepar/AleCode/super-workflow-e2e/evidence/phase1-r3/`
(`REPORT-{code,design,roast}-codex.md`, `task5-blocked-report.md`, the journals); wf-impl's
spw-4dv handback (pair thread dgjhcEQiDrv, message mnSG3oQASYzl).

## Principle

Each item below is a rule the engine or the definitions never stated, so the e2e runner had to
guess or work around it. Fix the rule once, add the lint or test that keeps it fixed, and don't
patch the one state where it showed up.

| Part | Rule                                                              | Items  |
|------|-------------------------------------------------------------------|--------|
| A    | A review loop always has a writer between two reviews             | 18     |
| B    | A unit's name lives until the unit ends; the harness owns the cap | 19, 20, 22, cap ruling |
| C    | The merged commit is the commit a gate accepted                   | 21     |
| D    | A blocked attempt halts for a human; it is never retried          | 17     |
| E    | The run's git authority is stated where the agents read it        | 16     |
| F    | Effort is part of the tier                                        | (r3 question) |

Order: A, B, C, D, E, F. A, B and C each block an e2e lane today. D comes before E because E's
failure mode is D's halt.

Size: about 1-2 implementer sessions. B and E are the bulk.

## A. Every review loop has a writer (item 18)

The root design's promotion review routes ISSUES back to itself (`superauto/design.go`, the
`promoIssues` case: `promo.To(promo, "ISSUES: fix and re-review")`). The reviewer is read-only and
its prompt says a separate unit applies each finding, but no such unit exists. The tree is the same
on every visit, so the same findings come back and `MaxVisits 3` stops the run. Any design whose
first promotion review says ISSUES can never finish. The local (subepic) design already has the
right shape: `design_local.go` routes ISSUES to `LocalRepair`, which re-runs decompose in repair
mode and then goes back to a fresh review.

A1. **Root repair state.**
- Add `PromoRepair` to the root design, mirroring `LocalRepair`:
  - the decompose prompt in `REPAIR_MODE`, bound to the review's typed findings;
  - it adopts the existing children by title and spec, and never duplicates a child;
  - a tree dump, then a fresh `PromoReview`.
- Share one helper between root and local instead of copying the state.
- `MaxVisits(3)` stays on the review. A third ISSUES stops the run with the open findings as the
  cause (12.3 shape) and in the report's Open issues.

A2. **The rule, as a lint.**
- An agent state with an edge back to itself is rejected. A retry is `wf.Retry`; a repair is its
  own state.
- Audit every existing self-loop and cycle in the definitions. Any cycle made only of
  reviewer-class states (states that never write the tree) gets a writer, the same way.

A3. **Convergence keeps confirmed findings.** wf-impl reports that a converged design roast dropped
confirmed findings.
- A design or code roast converges when no confirmed finding is open. "No new findings this round"
  is not convergence.
- A confirmed finding leaves the open set only when it is applied (the fixer's typed result names
  it) or deferred with a record. Trace where the drop happens from wf-impl's evidence and fix it
  there.

Tests:
- a scripted root design whose first review says ISSUES reaches promotion after one repair;
- three ISSUES in a row stop with the findings as the cause;
- the lint rejects an agent self-edge;
- a roast whose round 2 adds nothing new, with one confirmed finding unapplied, does not converge.

## B. Hand-out, claim and attach for slow-spawn harnesses (items 19, 20, 22)

On Codex, the coordinator spawns children one at a time and then looks up each child's session file
to get its id. Two things break:
- **Late attach.** A fast child fetches its prompt, claims the unit, works and finishes before the
  coordinator's `wf started` arrives. The engine has already retired the name, so `started` exits 4,
  and the bootstrap gives no recovery, even though it promises "compatible metadata can attach
  later".
- **Expired hand-outs.** `wf next 20` hands out 20 judges with a 2-minute window, and serial
  dispatch takes longer than that. Twelve hand-outs expired and their units were requeued under new
  names. The children spawned for the old names died at `wf prompt` with exit 4, "retired". wf-impl
  saw the same on Claude with a 40-seat batch.

Concurrency is not the problem: codex-2 sets `[agents] max_threads = 20`
(`~/.aisw/profiles/codex/codex-2/config.toml:228`). The problem is the lifecycle around a slow
spawn, and an engine-side slot count the agent was told to fill (B4 removes it).

B1. **A name retires only when its unit ends.**
- A unit ends when its done is accepted, its failure is final, or a cancel withdraws it.
- A hand-out that expires before any claim re-offers the **same unit under the same name** on the
  next `wf next`. It is not lost, and the name stays claimable.
- The first `wf prompt` on the name claims it, as B1 of the claim fix already does.
- If the re-offer led to a second spawn, the second child's `wf prompt` is refused with "claimed by
  another session". That child exits without working. The bootstrap says so.
- Remove `LostCauseHandOut` as a loss. The hand-out window now only decides when a unit is re-offered.

B2. **Lease from claim.**
- The attempt lease starts at claim (`wf prompt`), not at hand-out. `started`, `heartbeat` and
  transcript activity renew it, as today.
- Verify that this is already true. If any path starts the lease at hand-out, fix it.

B3. **Late attach is idempotent.**
- `wf started` on a unit that has already claimed or finished attaches the metadata as long as it
  doesn't conflict:
  - it journals `metadata_attached` with `late: true` for provenance;
  - it exits 0 and prints `note: unit already <state>`.
- `started` exits 4 only for an unknown name or conflicting metadata (a different session id is
  already attached), and names the conflict.
- In the bootstrap, a `started` refusal is logged and the loop goes on. It never stops the run.

B4. **The framework has no cap (user ruling, 2026-11-12, relayed by main).**

The user's words: "workflow framework should not have a cap ideally. just the harness, which knows
its cap and manages how many agents to start. if wf framework needs to know, it should be a per
fanout setting, identified each time the subagent fanout step is triggered/restarted, by having
workflow framework ask the agent whats its cap".

- **Remove slots as a framework concept, in both repos:**
  - `harnessSlots`, `resolveCapacity`'s slot half, and `run --slots`;
  - `RunStartedData.Slots`, `EngineOptions.Slots`, and the status and stats "bound by slots" reason;
  - the bootstrap's "remaining budget: stored slots - running" line and its formula;
  - wait's `Suggest` ("slots freed").
- Status and wait report counts the agent can act on: `ready`, `handed`, `running`. A resume of a
  journal that recorded slots ignores the field; there is no migration.
- **The engine hands out what's ready.** `wf next [n]`: with no n, it hands out every ready unit;
  with n, at most n. The coordinating agent picks n from its own harness cap and its own running
  count, which only it knows (its native limits, other work in the same session).
- **The engine needs no number of its own.** After B1 (hand-out expiry re-offers, never loses) and
  B2 (the lease starts at claim), neither hand-out nor lease depends on batch size, so nothing in
  this plan asks the agent for a cap.
- If a later feature genuinely needs one, the rule is this ruling: the fan-out instruction asks the
  coordinating agent for its cap each time that fan-out starts or restarts, and the answer is
  journaled for that fan-out. It is never a static table and never a run-level setting. Don't
  build that mechanism speculatively now.
- **The bootstrap rule moves from a number to guidance.** Take only what you will start before
  your next engine call, within your harness's own limit. The per-harness notes say why that's
  small on Codex: spawns are serial and each needs a session lookup. They don't prescribe a number.
  After B1 an oversized batch costs only re-offers, not lost work.
- **Keep definition-level `Parallel` limits** (a Map's own bound, such as a cost or lock limit).
  Those are workflow semantics, not harness capacity. Audit each one; any that exists only to model
  harness capacity is removed.
- **The model-tier table is unchanged.** The ruling covers caps only. Whether tiers should also come
  from the agent is a separate question for the user.

B5. **A parent's blocked state is derived (item 22).**
- When a child terminates, recompute the parent's state and reason from its current children.
- A parent never stays `blocked` with the reason of a child that has already ended. wf-impl needed a
  top-level `wf retry` to clear one.

B6. (Removed: `harnessSlots` goes away under B4.)

Tests:
- an expired hand-out, then the late child's `wf prompt` claims the same name;
- a re-offer plus a second spawn, where the second claim is refused and the first result is
  accepted;
- `started` after done is accepted and journaled as late;
- `started` with conflicting metadata exits 4 and names the conflict;
- a 20-unit batch with a slow scripted spawner loses no unit;
- `wf next` with no n hands out every ready unit; no journal, status or bootstrap output contains a
  slot count; a resumed journal that recorded slots still loads;
- wftest's scripted coordinator picks its own n and passes it (it no longer reads engine slots);
- a parent's blocked reason clears when its child ends.

## C. The merged commit is the reviewed commit (item 21)

The task review diffs `{taskBase}..{head}` by SHA, but the merge step merges the branch name:
`git.Merge(..., "{worktree}", "task-{id}", true)`, and the containment check tests
`task-{id}`. Whatever the branch points to at merge time lands. wf-impl saw an agent run `wf done`
and then rebase. One `wf done` recorded `head = base`, and the integration branch moved during a
rebase. Reviewed and merged diverged.

C1. **Merge the SHA.**
- `git.Merge` takes a commit. Every task merge passes `{head}`, the head that the gate on the
  incoming edge accepted:
  - Review CLEAN: the reviewed head;
  - Fix: the fix's reported head;
  - Rebase: the rebased head.
- The containment check tests `{head}`, not the branch.

C2. **Validate the head at done.**
- An implement, fix or rebase result is accepted only when its `head`:
  - exists;
  - descends from `{taskBase}` (for a rebase, from the integration tip it rebased onto);
  - differs from `{taskBase}`, unless the status is already-merged.
- A refusal is a done refusal (exit 5 with the cause). The attempt continues, so the agent can fix
  it and call `wf done` again.

C3. **Changes after done.**
- `wf done` is the agent's last action. The implement, fix and rebase prompts say so.
- At merge, if `task-{id}` no longer points at `{head}`, journal `post_done_mutation` for provenance
  and still merge `{head}`. Nothing after done lands unreviewed.

Invariant: every commit that lands on the integration branch was named by an accepted typed result.

Tests:
- an agent commits after done: the merged tree equals the reviewed head and the mutation is
  journaled;
- a done with `head = taskBase` is refused;
- a rebase while the integration branch moves still merges the rebased head under the merge lock.

## D. A blocked attempt halts for a human (item 17)

`wf failed --reason BLOCKED_AUTH` exited 5 with "refused: abandoned: BLOCKED_AUTH", yet status
queued attempt 2 and the run stayed running. Two outputs disagree, and an authorization denial was
retried.

D1. **Failure has a class.**
- `wf failed` takes `--class transient|blocked`. The default is transient.
- A transient failure spends a retry, as today.
- A blocked failure (auth, permission, policy refusal, missing credential) never retries:
  - the unit goes to `held` with the cause;
  - an interactive run asks the human;
  - an autonomous run parks the cause as a needs-your-decision escalation and goes on with other
    work.
  - If nothing else can move, the run ends `stopped` with `cause: blocked: <cause>` (12.3 shape).
- The implement, fix and rebase prompts map their `BLOCKED_*` statuses to `--class blocked`. They
  never bypass or retry a refusal themselves (task 5 got this right).

D2. **One outcome, one rendering.**
- The CLI message and exit code are rendered from the outcome the engine journaled, never composed
  apart from it.
- "refused" means only that the verb was rejected.
- An accepted failure exits 0 and says what happens next: `attempt 2 queued`, or
  `held: needs a human: <cause>`.

Tests:
- transient: exits 0, attempt 2 is queued, and status agrees;
- blocked: no retry, the unit is held, the escalation is parked, status agrees, and an otherwise
  idle run ends stopped with the cause.

## E. The run's git authority is stated where agents read it (item 16)

`bd init` writes a "Conservative (default): Do not run git commits ... unless explicitly asked"
block into AGENTS.md and CLAUDE.md. Codex's approvals reviewer (`approvals_reviewer =
"auto_review"` on codex-2) cited it to reject task 5's commit and rebase. Four earlier commits
passed, so the rejection is nondeterministic. The run *was* explicitly asked: the human launched
`./super run`. Nothing tells the agents, or the reviewer reading the same files, what that launch
authorizes.

This is about telling the reviewer what is true so it can judge correctly. It is not a way around
the reviewer. If the reviewer still refuses, that is D's halt, and the human decides.

E1. **The authority.** Launching `./super run <entry>` authorizes git writes on the run's own refs
only:
- the task branches (`task-*`) in the task worktrees;
- the run's integration branch and its worktree;
- commit, and rebase onto the integration branch.

It never covers the base branch, push, force-updates of any ref the run did not create, or settings.

E2. **`./super install` writes it.**
- A delimited, managed section in AGENTS.md (`<!-- superpowers:git-authority -->`) states E1 as the
  explicit request that the conservative default asks for, scoped to runs launched by `./super run`.
- If CLAUDE.md carries its own bd block instead of pointing to AGENTS.md, the section goes there
  too.
- It is idempotent: a rerun replaces the section, and install prints what it wrote.

E3. **Every instruction for a git-writing unit says it.** Implement, fix, rebase and sweep repair
instructions carry `gitAuthority` (refs, allowed operations, forbidden operations) and name the
AGENTS.md section.

E4. **Preflight `git-authority`.**
- For the entries that commit, the 12.1 preflight checks that the managed section is present and
  current.
- If it isn't, the run refuses with `fix: ./super install --into <repo>`. The binary never edits a
  repo instruction file at `run`; only `install` does.

E5. **Codex notes.** The bootstrap's Codex notes say that an approvals reviewer may still refuse,
and that the refusal is `--class blocked` (D). They never suggest changing approval settings.

Tests:
- install writes the section idempotently into a `bd init` fixture;
- the preflight refuses without the section and passes with it;
- every git-writing instruction carries `gitAuthority`.

e2e: the code lane on a bd-initialized repo, run twice, since the rejection was nondeterministic.

## F. Effort is part of the tier (r3 question)

In r3 the dispatch set no effort, so the Codex child ran at low effort against the parent's medium.

- A tier resolves to `{model, effort}`. `harnessTiers` gains effort per tier.
- For Codex, the implementer verifies the per-spawn effort parameter against the Codex docs and
  cites it, as for the model ids.
- If a harness can't set effort per spawn (the Claude Agent tool today), the effort is omitted and
  journaled as `harness default`. Nothing is substituted.
- Instructions carry `effort` next to `model` and `tier`. `--model-map` may override effort.

Test: a scripted codex run's instructions carry the tier's effort.

## Small (do them; no design needed)

- The design run's epic id goes into run.md and the terminal status JSON.
- The design spec lives at `docs/superpowers/specs/<slug>-design.md`, not under the run dir. Verify
  that the sw-2ku landing does this, and fix it here if it doesn't.

## Queued, not in this plan

- **14, multi-repo epics.** This needs its own design, which comes next from vision:
  - each task names its repo or workspace;
  - an integration branch per repo, with task review and roast per repo;
  - cross-repo order through bd edges;
  - finish lands each repo.
- **15, Codex children ignore the per-spawn model.** Closed by r3: the child session confirmed the
  dispatched model.
- **Artifact path collisions.** One rule covers all of these: the engine allocates every
  per-instance artifact path from the instance's identity, and a lint rejects a literal path shared
  across instances. Next plan.
  - item 23, the amendment roast overwrote the design-roast report;
  - sibling reporters share `packets.json`;
  - CoverageReview path collisions;
  - the Step1 step-back file is never written.
- **24, receipt stdout truncated at the head.** Keep the tail, where failures print. Small; next
  plan.
- **25, roast cost.** A judges-per-round budget. Next plan.
- **Roast reporter F and G.** These are in sw-2ku Part III; vision takes any residue after that
  landing.
- **`wf wait` replay.** Queued in sw-2ku.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- The lint rejects agent self-edges, and the definitions have none.
- A scripted root design whose first review says ISSUES finishes.
- A scripted 20-unit Codex-shaped batch with slow spawns loses no unit, and late `started` calls
  succeed.
- No slot count remains in the engine, the client or the bootstrap.
- A task merge lands exactly the accepted head; a mutation after done is journaled and not merged.
- `wf failed --class blocked` holds the unit with no retry, and CLI and status agree.
- `./super install` writes the git-authority section, and the preflight enforces it.
- e2e reruns phase 1 r4 on codex-2 for all three lanes (main or e2e confirms after the landing).
