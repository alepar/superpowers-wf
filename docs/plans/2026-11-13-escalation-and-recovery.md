# Fix plan: escalation and recovery: a human-needed state is a hand-back, never a dead end (items 67, 73-80, 82, 83, 68, 70) (2026-11-13)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- `/var/home/alepar/AleCode/super-workflow-e2e/evidence/phase2-codex/` (cacc20b; codex-1 phase 2, run
  superauto-158eea91b436, journal seq 1936-1937);
- `evidence/phase1-r6/`.

Repos:
- super-workflow engine (`docs/proposals/go-api/wf`): parts A, C2 and F;
- superpowers-wf client: the rest.

Bases: whatever main holds; this plan doesn't depend on the findings-contract run in flight. Where
it touches the same text as d4c58052 (items 29-31), it builds on that plan and says so.

The no-cap ruling stands. Item 64 is with wf-asm; don't touch it. Merge policy and review scope: as
in AGENTS.md.

## Principle

A state that needs a human is not an ending. It is a **hand-back** that:
- names the decision;
- keeps every finished result;
- prints the one command that resumes once the cause is cleared.

The run's durable state is the epic, its beads and the run branch. A journal belongs to one
invocation. So:
- a run still in flight resumes in place (`wf retry`);
- a run that ended is followed by a **successor run** over the same durable state;
- nothing is ever reopened, so 31.3's "terminal means terminal" stands.

## The root cause (76, 77)

r3 D added `wf failed --class blocked`. In an autonomous run it parks the hold
(`UnitHeldData.Parked`). `endBlockedRun` (`wf/failure_class.go`) then ends the run as `Stopped,
"blocked: ..."` as soon as only parked holds remain.

That pre-empts the definitions, which already have the right route:
1. task → Blocker (`code.go:1135`) → Triage → the task ends blocked;
2. once nothing else is ready, Code exits `CodeBlocked`;
3. superauto routes that to `collect`, "blocked: collect with the stalled status"
   (`superauto.go:1618`);
4. then the fix loop, report and Finish, as in 6.8.

The engine never lets the definition see the blocked failure. `failToken`'s `FailBlocked` branch
emits `UnitHeld` directly and skips `decide`/`classRoute`, where `OnClass(wf.Blocked, ...)` would
apply. The run therefore ends with no report and no terminal (77), and nothing can answer it (76).

## A. A blocked failure takes the definition's route; a hold never ends a run (engine)

A1. **Blocked uses the class table.**
- `wf failed --class blocked` goes through `decide` like every other class. If the state declares
  `OnClass(wf.Blocked, edge)`, the unit takes that edge, with the cause bound as
  `{blockedCause}`.
- Only a state with no Blocked route holds.
- This is the same table Unavailable already uses. Nothing new is needed.

A2. **Delete `endBlockedRun`.**
- A hold waits in every mode. A run whose only remaining work is holds is `RunBlocked` ("waiting
  on a human"), never `RunEnded`.
- `wf next` on such a run prints one `waiting` record (the 12.3 shape), listing each held unit:
  - its cause;
  - `fix: clear the cause, then wf retry <run> <unit>`.
- After that the coordinator ends its session. `super run` later reattaches and continues.
- Autonomy doesn't change this. An autonomous run doesn't wait mid-flight in practice, because of
  A3. A definition that opts out of A3 gets an honest wait, not a silent stop.

A3. **Client lint: every agent state has a Blocked route.**
- Add a definition test in go/superauto: every agent state routes `wf.Blocked` either to its
  phase's blocker path or to a named terminal that leads to Finish.
- For example: task Implement, Review, Fix and Rebase go to Blocker. Design and roast agents go to
  their phase's stop, collected at Finish.
- An autonomous run then always reaches the Finish hand-back. Its held work appears there, in Needs
  your decision (sw-2ku III2).
- Listed exceptions carry a reason and wait under A2.

Tests:
- an autonomous fixture where one task fails blocked: the other tasks merge; Code exits
  `CodeBlocked`; the run reaches Finish with that task in Needs your decision, and the terminal
  result is non-empty;
- an interactive fixture where one task fails blocked: status `blocked`, `wf retry` prints, and the
  retry resumes the task;
- a state with no Blocked route: `RunBlocked` with the waiting record, and never `RunEnded`.

## B. Blocker beads carry the edges that make resuming automatic (78)

The Blocker effect files `blocker: {id}` with label `blocker`, no parent and no edges. It should also:

B1. **Add the edge** `bd dep add <task> <blocker>` in the same effect group. The held task is then
blocked by the bead, and its dependents stay blocked through it. `bd ready` tells the truth.

B2. **Write the bead for a human.** The description gives:
- the cause verbatim (`{blockedCause}`);
- what the human must do (grant network, approve an action, decide scope);
- the resume command (C).

B3. **Keep it off the epic's tree** (no parent), as today, so the run doesn't execute it. The edge
from B1 is enough to hold the epic open: `close-eligible` fails while the task is open.

B4. **Closing the bead is the human's "cause cleared".** It makes the task ready again, and the
successor run (C) picks it up with no bookkeeping.

Test: a blocked task gets the edge; its dependents aren't ready; closing the blocker makes the task
ready.

## C. Recovery: in place while waiting, a successor once ended (67)

**C1. The ruling** (main asked whether Blocked should be resumable or whether a fresh run is the
contract):
- An ended run is never reopened.
- `super run` on an ended run starts a successor:
  - it has a new run id;
  - its inputs come from the predecessor's run.md facts (branch, base, spec, epic, the phase
    reached);
  - it enters at the last completed phase boundary.
- The boundaries:
  - **Code**, when the epic exists. This is super-code semantics over the epic: `bd ready` decides
    what runs, so finished tasks are skipped and cleared blockers come back in.
  - **Finish**, when Code drained.
- A stop before the epic exists (a design stop) reruns design from the start. Record this as a
  known limit; it isn't worth the machinery now.
- The successor prints `previous run <id> ended: <cause>; continuing as <new id> from <phase>`.
- Its run.md gets `predecessor: <id>`.
- A run that is waiting (A2) is attached, not succeeded.

**C2. Engine:**
- `wf next` and `wf status` on an ended run print the ended record (Part B5 of the bootstrap plan)
  plus `resume: super run ...` as written by the entry.
- Exit 7 stays for verbs that would mutate an ended run.

**C3. TaskPrepare is idempotent over leftovers.** For an open bead whose `task-<id>` worktree or
branch survives from a predecessor:
- the worktree is removed and recut from the current tip (`WorktreeAddOrRecut`);
- if the branch has commits that aren't in the tip, it is first renamed
  `task-<id>-prev-<predecessor run>`;
- the implementer prompt names that ref, so the earlier work can be reused but isn't trusted.
- A closed bead's leftovers are cleaned up, as Close does today.

**C4. The finish report** shows the resume command next to the held items:
`resume: close <blocker ids> once cleared, then super run <same args>`.

Tests:
- a fixture run ends `CodeBlocked` with one held task; a human closes the blocker; `super run`
  starts a successor that merges only that task and reaches Finish;
- leftovers from the predecessor are recut, and the prev ref is kept and named;
- `super run` on a waiting run attaches.

## D. Classify the failure correctly, on both sides (75, 73)

D1. **One rule for refusals, for children and coordinators (75).** The child-side
`authRefusalRule` already separates two cases. Put the same text in the coordinator and supervisor
wording (bootstrap, coordinator-workflow, the superauto briefs):
- **Refused:** the harness or an approvals reviewer declined the tool call, or the effect itself
  needs a permission the run lacks. Network in a no-network sandbox is one of these. Report
  `--class blocked` and never work around it.
- **Ran and failed:** the command ran and returned an error, such as EROFS on a default cache path
  or a failed test. This is ordinary work. Fix it inside the run's own space (for example a
  repo-local `GOCACHE`/`GOTMPDIR`) and continue, or fail `--class transient`.
- Pointing a cache inside the worktree is not "reaching a refused effect another way". Nothing was
  refused.
- **Never request sandbox escalation (item 80).** *Superseded by 2026-11-14 loud-failures D:
  this rule and item 80(a) are reversed. A blocked command the task needs is escalated, each
  escalation is journaled as a `Degraded` record of kind `escalated`, and a refused escalation is
  still `--class blocked`. F3a below stands.*
  - This applies to children and coordinators alike, and covers Codex `require_escalated`, an
    out-of-sandbox rerun and the like.
  - A sandbox limit has two outcomes. It can be an ordinary failure, fixed inside the run's space
    with an env var or a run-local cache (F3). Or the effect needs a permission the run lacks, and
    it ends as `--class blocked`.
  - An approvals reviewer that would approve the request doesn't change this. The sandbox is the
    human's boundary, and approving its escalation isn't the run's call to make.

D2. **A missing output file at done is a validation refusal (73).**
- "reading the output: no such file" is a fixable refusal (29.1). It exits 5, the attempt stays
  open, and the message says to write the output to `<path>` and run done again.
- This is part of the 29.1 class list. If d4c58052 hasn't landed yet, it lands with it.

D3. **Replace "run each command once" (73).**
- In the child and coordinator briefs it becomes: "a refused command tells you what to fix: fix it
  and run it again; never re-run a command that was accepted".
- Add a coordinator rule: one child's failure belongs to that child. Never hold or pause sibling
  children over it.

## E. Design allocates what the code will need (74, 79)

There is one rule, **ownership closure**, which GraphJudge (or decompose repair) checks before
Design → Code:

E1. Every file and exported symbol that a task's plan creates or changes is owned by exactly one
task. A helper that two tasks use is a third allocation, or belongs to the earlier task. It is
never left to whoever arrives first.

E2. **Consumers get edges.** If task X's plan consumes something that task Y owns, the graph must
have the edge `X blocked-by Y`. A missing edge is a refusal (fixable, per 29), not a note. This
covers 74's `.3 needs .2`, `.6 needs .4` and `.5->.6`.

E3. **Seam replacement owns its tests.** A task that replaces a stub owns the tests that assert the
stub (for example ErrNotImplemented). Its allocation says so, so the implementer may change them
and no coordinator has to amend the bead.

E4. **Types:** decompose's task result gains `owns` and `consumes` lists (typed, as in item 30). The
check reads those lists, never prose.

Test: a fixture decomposition with an unowned shared helper, a consumer without an edge and a seam
test outside its task is refused with all three reasons; the repaired graph passes.

## F. The environment is known before design chooses (68, 66, 70)

The network question itself is with the user, so this works for both answers.

F1. **Probe** (engine host preflight, be4c948 family). The preflight records:
- `network: available | unavailable`: one probe of the module proxy or registry the repo uses
  (Go: `go env GOPROXY`);
- `toolchain-cache: writable | not writable`.

These are facts, not refusals. A run never stops on them.

F2. **Bind the facts:**
- Design and decompose prompts get the network fact.
- When the network is unavailable:
  - a new external dependency is allowed only if it is already in the module cache or vendored;
  - otherwise the design records it as an `escalated` decision (the findings-contract I4 gate);
  - the autonomous answer is "use what is available (stdlib), file the dependency as a deferred
    follow-up".
- When the network is available, nothing changes.

F3. **Toolchain cache.** When the cache isn't writable, the bootstrap and child briefs export a
run-local `GOCACHE` and `GOTMPDIR` under `{records}/scratch/` (the findings contract IV), so EROFS
never reaches a child. Other toolchains get their equivalents when they are seen.

F3a. **Acceptance names behaviour, not environment (item 80).**
- Design and decompose don't write host-specific requirements into acceptance criteria or task
  descriptions, such as "reuse the standard build cache", a cache path, a sandbox mode or network
  access.
- Environment is a preflight fact (F1), bound at run time.
- GraphJudge and the spec roast's rubric flag such a line as a Should-fix. Its fix is "remove it",
  or, if it's a real need, record it as an F2 escalation.

F4. **A token names its run (70).**
- `wf done`, `failed` and `started` resolve the run from the token across the state root.
- With an explicit run that doesn't own the token, they refuse with
  `token belongs to run <id>; use the command in your instruction`.
- They never silently act on the default run.

## G. Long effects are trackable on every host, and an unapplied effect routes (82, 83; amendment)

Evidence: `evidence/phase1-r6/*code-codex*` (70686c3), effects 974-976 and journal 970-980.

The pieces already exist:
- `shell/detached.go` writes a result file atomically;
- `settle` already re-issues a keyed command with a retry attempt left.

Two things are missing: a liveness signal that works where the pid can't be seen, and a route when
the effect isn't re-issued.

G1. **Probe the host's detach mode, as a fact (with F1).**
- The preflight launches a detached sleeper and checks it from a *later* command. The result is
  one of:
  - `detach: systemd`: a user bus is present;
  - `detach: process`: the process outlives its command and can be checked from the next one;
  - `detach: none`: under bwrap's per-command PID namespace, the pid is invisible or the process
    dies with its command.
- The engine records the mode and picks the launcher from it. It never tries the launchers in turn
  at effect time.

G2. **Track liveness by file, not by pid.**
- The detached runner touches `<effect>.alive` every few seconds and writes the result file at the
  end, as today.
- `Status` reads those files:
  - a result file present: done;
  - a fresh heartbeat: running;
  - a stale heartbeat and no result: dead, which settles as not applied, with no human gate.
- The pid probe stays as a fast path where it works.
- This works in any namespace that shares the filesystem, so `Uncertain` is no longer a normal
  outcome on Codex.

G3. **Inline when detach is `none`.**
- A long effect runs inside the caller's own `wf` command. The command blocks and prints progress
  lines.
- The bootstrap tells the coordinator to give that command a long timeout, and names the effect.
- If the caller's tool timeout kills it, no result file is written. That is a not-applied run of a
  keyed command, which G4 re-issues.

G4. **Not applied is a failed step, never a dead end (83).**
- If the effect never ran, or ran with no result, and the command is keyed and idempotent, settling
  it `--not-applied` re-issues it once even when the state has no retry policy. Nothing happened,
  so nothing was spent.
- After that, or for an unkeyed, non-idempotent or edge effect, the step is Blocked and takes
  section A's route (A1). The task goes to Blocker; a phase effect goes to its phase stop, which is
  collected at Finish.
- Only a state with no Blocked route halts, and that halt is d4c58052's 31.1 halt (`retry` or
  `stop`, policy-answerable). It is never a bare `Phase=blocked` with no outcome.
- The A3 lint covers command states with keyed effects as well as agent states.

Tests:
- under a simulated PID namespace (the pid can't be probed, files are shared), a detached suite
  completes and settles with no human gate;
- with detach `none`, the suite runs inline;
- a killed inline run is re-issued once, and then takes the Blocked route;
- a not-applied standalone suite effect reaches Finish with the suite listed as not checked.

## Order and size

The order is A, B, C, D, E, F, G (G4 goes with A; G1-G3 go with F).
- A and B are the core: about half a session.
- C is about half a session; most of it is C3.
- D is text plus one engine class (D2), and is small.
- E is a GraphJudge/decompose check with types (medium).
- F is small to medium.

Total: about 1.5 sessions.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- No engine path ends a run because a unit needs a human.
- Every superauto agent state routes Blocked (lint).
- e2e reruns codex-1 phase 2 with the network left as it is today. A dependency that can't be
  fetched becomes a held task, or a design-time escalation under F2. The run reaches Finish with:
  - a non-empty terminal;
  - the held task in Needs your decision, with its blocker bead edged;
  - a printed resume command.
- e2e then closes the blocker and runs `super run`. A successor merges the held task. Main or e2e
  confirms.
