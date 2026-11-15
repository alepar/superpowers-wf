# Fix plan: one graph gate for every writer; ready work is re-derived on demand; acceptance fits the environment (items 95, 96, 97; also 85) (2026-11-14)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- item 95 (e2e p2r2-auto-codex, fork c0de0768): the design roast's spec repair (commit b9cbbb5 in
  runs/p2r2-auto-codex) added task lf2-648.15. It owns a transport that the earlier task .11 needs,
  and it depends on .11. There is no bd cycle, but the two deadlock (blocker lf2-wgr, human ruling
  in evidence/phase2-codex-r2/hand-edits.txt). The graph judge and coverage both missed it;
- item 85 and wf-impl's spw-7pt: a redesign superseded .12-.14 and left .19 depending on the closed
  beads;
- wf-impl: the graph judge is read-only. It found 8 missing edges, added by hand with `bd dep add`;
- item 96: closing a blocker bead mid-round doesn't re-dispatch the unblocked task. It waits for
  the round's requery, `super run` alone returns nothing, and the resume text doesn't say so;
- item 97: lf2-648.15's acceptance required live terminal proof on Linux, macOS and Windows on a
  Linux-only host (blocker lf2-5ed, human scope ruling).

Repos: superpowers-wf client (all of it). Engine: only if B needs a requery hook (see B2).

Bases: whatever main holds. It builds on the escalation-and-recovery plan (E ownership closure with
typed owns/consumes, B blocker beads, F1 environment facts, F3a no environment in acceptance).

Merge policy and review scope: as in AGENTS.md.

## Principle

Ownership closure (escalation E) proves the task graph is sound **once, at Decompose and
PromoRepair**. Every later writer changes the graph without it: the roast's spec repair, redesign
and amend, supersede, fix beads, the graph pass. Items 85 and 95 are the same defect met twice: **a
graph invariant checked at one writer, not at the graph.**

So the check moves from the writers to the graph. One gate reads the whole tree from the tracker and
runs after every write. A writer that leaves the tree unsound is refused in place (29.1), with the
offending beads named. No writer carries its own copy of the rules.

## A. The graph gate

A1. **The facts live on the beads.** The gate can only re-check what it can re-read. Each task
bead records its typed `owns` and `consumes` (escalation E's closure inputs) in a machine block
that `bd show --json` returns. Today they exist only in the Decompose result, so a later writer
can't see the earlier tasks' ownership. Every writer that files or changes a task writes the block.

A2. **One function, the whole tree.** `graphGate(tree)` reads every open and closed bead under the
epic and refuses on any of these, naming the beads:
- **producer after consumer** (95): a task consumes something whose producer is not among its
  transitive blockers, or whose producer is transitively blocked by the consumer;
- **no producer**: a consumed capability that no task in the tree owns and the base doesn't hold;
- **two owners** of one path or capability (the existing closure rule);
- **dangling dependency** (85): an open task blocked by a closed-as-superseded bead whose
  replacement it doesn't depend on;
- **no-progress decomposition** (hermes-ds 2b): an epic with a single child, or a child whose
  `owns` equals its parent's. On DeepSeek flash one single-file task ("implement the Buffer
  methods") was promoted and re-decomposed into a copy of itself five levels deep, 8 minutes a
  level, before the scope tripwire would have stopped it. The refusal's fix is fixed: the epic is
  demoted back to a task and its copy removed. Promotion itself is refused for a task that owns one
  file;
- **cycle**, and a task outside the epic tree or with an undeclared repo (multi-repo B3).

A3. **Every writer goes through it.** The gate is a Compute state (or check) placed after each of:
- Decompose and PromoRepair (replacing the closure calls there);
- the design-roast fix and spec repair, and redesign's amend-file-beads and supersede;
- the fix loop's bead filing (phase 5, regression pass, sweep fix);
- the graph pass.

A refusal goes back to the writer that caused it, with the gate's findings bound, as a fixable
refusal. It is never a coverage GAP and never a human gate: the writer made the tree unsound and
the writer repairs it.

A4. **A lint keeps it that way.** A definition test walks the graph and fails if a state with a
tracker-write effect on tasks (create, dep, supersede, close-as-superseded) can reach Code without
passing the gate.

A5. **The graph judge writes edges through the gate.** The judge's proposed missing edges are
applied by the graph pass, not left for a human: adding a blocker edge can only make the order
stricter, and the gate rejects one that would form a cycle. Edge *cuts* keep today's rule (safe
cuts applied, the rest parked).

Tests:
- the item 95 shape: a repair adds a producer that depends on its consumer → refused, both named,
  and the repaired tree passes;
- the item 85 shape: supersede leaves a dependent on the old bead → refused;
- a judge-proposed edge lands without a human; one that would cycle is refused;
- a promoted task decomposed into one child owning the same things → refused, demoted;
- the lint fails on a new tracker-writing state that bypasses the gate.

## B. Ready work is re-derived when asked (item 96)

B1. **The rule.** What is ready is a fact of the tracker now, not of the round that started. When a
blocker bead closes, the task it blocked is ready, and the next engine call that hands out work
must offer it.

B2. **The change.** The Code round's source is requeried whenever the coordinator asks for work
(`next`) and when a run is resumed or succeeded, not only when the round's in-flight tasks settle.
Item 64's rule stands: a requery never withdraws a child that has run a unit. If the engine's
requery fires only at a round boundary today, add the trigger there; otherwise this is client
wiring.

B3. **The text.** The blocker bead's description and the report's resume line (escalation C4, B)
say what happens: "close this bead; the task is offered at the coordinator's next `next`, or by
`super run` if the run has ended". No text mentions rounds.

Test: a task held on a blocker, a sibling still in flight; close the blocker; the next `next`
offers the task while the sibling runs. The same after the run ended, through `super run`.

## C. Acceptance asks only for evidence this run can produce (item 97)

C1. **The environment is a typed fact.** The preflight facts (escalation F1: network, toolchain
caches) gain `os`, `arch` and the declared devices or services the run can reach. They are bound
into Decompose, as F1's are.

C2. **Each acceptance criterion declares what its evidence needs.** A criterion carries `needs:`
(for example `os:windows`, `network`, `device:tty`), empty for most. Decompose and every later
writer set it; the graph gate (A2) refuses a task with a criterion whose `needs` the environment
facts don't satisfy.

C3. **The fix is a split, made up front, and the requirement is kept.**
- The task keeps the criterion in the form this environment can prove (the Linux proof, plus a
  cross-compile build for the others).
- The rest becomes a follow-up bead under the epic, labelled `verify-elsewhere`, with the exact
  evidence still owed. It is outside the set Code drains, so it can't block or deadlock the run.
- The report lists these under **Not verified in this environment**, one line each.

This is a rule applied by the gate, not a judgment park: nothing about the requirement is dropped
or downgraded, and no reviewer decides it. It is separate from the auto-park defect (B8, p2b B2),
which the findings contract owns.

Test: a criterion needing three OSes on a Linux host → the task is refused at the gate, the writer
splits it, the follow-up bead exists with the label, and the report lists it.

## Not in this plan

- B8 auto-parked with humanChanged=false, and the stale roast ledger that caused a no-op Fix round
  (both p2r2). They are the findings contract's I4 and ledger lifecycle. Add both as regression
  cases there; landing that branch is the fix.

## Order and size

A, then C (it rides the gate), then B. About one session. A1 and A3 are the bulk.

## Done means

- `go test ./...` is green in the client, along with the replay harness.
- Every tracker-writing state passes the gate (lint).
- An e2e phase 2 run on Codex with a roast repair reaches Code with no producer/consumer blocker,
  and a blocker closed mid-round is picked up at the next `next`. Main or e2e confirms.

## D. After hermes-ds rung 3 (2026-11-15, e2e evidence/hermes-ds/REPORT-3.md)

A full super-auto on DeepSeek flash ended at DesignStopped after 15 minutes: PromoReview promoted
three owner beads to epics, the gate then found "no producer" for what they own, and PromoGated had
no way back.

D1. **Promotion never changes who produces what.** An epic produces everything in its `owns` until
it has children; once it has them, its children must own all of it between them (a missing part is
a refusal against the decomposer, naming the part). The gate reads producers through that rule, so
turning a task into an epic is neutral to every consumer.

D2. **No gate placement can end a run.** A3 already says a refusal goes back to the writer. The
lint (A4) now also fails any gate whose refusal edge reaches a stop or terminal state without
passing a repair state. PromoGated gets the PromoRepair route.

D3. **An ended run says why.** "ended at DesignStopped (stopped)" named no cause, and the
coordinator reported a clean design. Every end that is not a success prints the deciding check or
effect, its message and the path of its record (here `graph-gate-stop.json`), in the ended
instruction the coordinator is told to quote (engine; loud-failures E2's `explain` text reused).

Tests: promote an owner bead with consumers → the gate passes before and after its decomposition;
a decomposition that drops an owned part is refused; the lint fails a gate wired to a stop.

## E. After hermes-ds rung 3c (2026-11-15, e2e evidence/hermes-ds/REPORT-3b.md)

On a clean Hermes home, flash passed the promotion gate (three refusals, all repaired by
children), finished the descend (both single-child copies refused and demoted) and both coverage
rounds, then the design ended at SweepWire after 2h13m.

E1. **Beads the workflow makes for itself are not design material.** PromoReview promoted the
integration sweep bead; its copy was demoted and closed, and SweepWire then tried to block the
sweep on its own closed descendant, which the tracker refuses. Beads the definition creates for
its own structure (the sweep, blocker beads, fix beads, `verify-elsewhere` follow-ups) carry a
kind, and the gate refuses promoting or decomposing one. SweepWire's leaf set is the open task
beads, never the sweep, its descendants or a closed bead.

E2. **A refused tracker write is repaired, not fatal.** `bd dep add` refusing an edge took the
blocked route to the end of design. A tracker write on an edge is covered by the same rule as a
gate refusal (D2): it goes back to a state that can change the input. The soundness lint A1
should already fail this path; if it does not, that is a gap in A1 to close.

E3. **Children may own more than their parent listed; the gate widens the parent.** (Ruling on
converge A, asked by main.) A child of an epic that owns something outside the epic's listed
parts is not refused. The gate sets the epic's `owns` to the union of its children's, a mechanical
repair, and then applies the two-owners rule at that wider scope. A new test file under a task is
normal work, and refusing it would add refusals with no defect behind them. The descend's
termination measure is not containment. It is the existing no-progress rule (one child, or a child
owning what its parent owns) plus a declared depth cap: at the cap a task is not promoted, and
that is recorded as `Degraded`. A cap is one of the two measures lint A3 accepts.

Tests: promoting the sweep is refused; SweepWire after a demote-and-close wires only open tasks;
a child adding a file widens its parent and passes; a promotion at the depth cap is declined with
a record.
