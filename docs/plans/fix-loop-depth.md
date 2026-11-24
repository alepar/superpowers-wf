# Fix-loop depth, regression cross-check and forced step-back

Status: proposed (user direction, 2026-11-17). Owner: superauto fork (superpowers-wf/go/superauto
and the super-design / super-auto / super-roast skills).

## Problem

Every review-and-fix loop in super-auto has a fixed cap. Hitting the cap either stops the run or
leaves a decision to the model:

- **Promotion review:** a hard stop after 3 reviews, even when every repair was accepted. This
  ended the Opus baseline (2026-11-17, `runs/bl-opus`, seq 156).
- **Design roast:** the round cap is 3, plus 1 per redesign. The `RoastCapped` terminal is
  `Stopped`.
- **Code-roast fix loop:** `FixRoundCap` plus redesign cycles, then escalate-only.
- **Step-back:** it runs every round, but only as advice. The model picks local or redesign, so a
  redesign may never happen.
- **Regressions are caught late.** Fixers already read every earlier round's report
  (design-fix-prompt step 1), but nothing checks a proposed fix against earlier findings before it
  is applied. The roast's regression lens catches damage only in the next round, and it reads only
  the previous round's report.

## Design

### 1. Findings ledger in every loop

Each loop keeps one ledger of every confirmed finding from every round, with its status: open,
fixed, dissolved or parked. The design and code loops already have one
(`findings-ledger-design.md` / `findings-ledger.md`). Promotion review gets one too.

Every fixer and every regression reviewer reads the whole ledger, not just the previous round's
report.

### 2. Propose, cross-check, then apply

A fix round becomes three steps:

1. **Propose.** The fixer writes a fix plan covering all open findings. It changes nothing.
2. **Cross-check.** A fresh reviewer reads the plan against every finding already marked fixed or
   dissolved in the ledger. For each one, it answers: would this plan bring the finding back? It
   returns a list of conflicts, each pairing a planned fix with the earlier finding it would
   reopen and giving the reason.
3. **Apply**, if there are no conflicts. If there are conflicts, this round becomes a step-back
   round (section 3) instead.

### 3. Step-back round

The existing step-back prompt is given the conflicts, the whole ledger and the original
super-auto input (the vision). It returns a change to the design itself: which decision to
change, what replaces it, and which findings that dissolves. The change must stay true to the
original input.

A step-back round is triggered in two ways:

- **Forced:** by the depth schedule (section 4). The model may not choose local fixes instead.
- **Early:** whenever the cross-check finds a conflict. An early step-back counts as the cycle's
  forced one; it does not add rounds.

### 4. Depth schedule, chosen at launch

A **cycle** is 2 fix iterations followed by 1 forced step-back. A run is N cycles followed by 2
finishing iterations.

| Preset | N cycles | Schedule | Fix rounds |
|---|---|---|---|
| quick | — | 2 iterations, no forced step-back | 2 |
| standard (default) | 1 | (2+1) + 2 | 5 |
| deep | 2 | (2+1) + (2+1) + 2 | 8 |
| custom | 0 ≤ N ≤ 20 | N × (2+1) + 2 | 3N + 2 (max 62) |

How it is set:

- The user names the depth in the super-auto invocation ("quick", "deep", "3 rounds").
- It becomes one run parameter, recorded in run.md, and applies to every fix loop.
- custom N = 0 is the same as quick. N is capped at 20 cycles (62 fix rounds per loop); a larger
  N is refused at launch, with the cap named.
- A loop that converges early stops early; the schedule is a maximum, not a quota.
- A forced step-back that finds nothing at the design level writes a `local` record and the loop
  continues. It must justify that with the ledger's recurrence pattern.

### 5. Exhaustion never stops the run

When the schedule runs out, every finding still open is parked. The parked set is:

- written to the ledger;
- surfaced in report.md;
- carried into the next phase as known issues. The code roast sees the design's parked findings.

The run continues to the next phase.

A finding refused for the same reason in 2 rounds in a row, after a step-back has already run, is
an impasse. How it is handled depends on the run's mode (user ruling, 2026-11-17):

- **autonomous:** the impasse is set aside like any other parked finding, marked `impasse` in the
  ledger and report.md, and the run continues.
- **otherwise:** the run raises it to the person as a decision: set aside and continue, or give
  direction. It never ends the run on its own.

This replaces:

- the promotion-review hard stop;
- the `RoastCapped` Stopped terminal (for design);
- the code loop's escalate-only exit (for code).

The cause text names exactly what happened: how many rounds ran, how many findings were fixed,
how many are parked.

### 6. Regression lens

The regression lens (super-roast `scout-prompts-design.md` / PR) reads the whole ledger:

- its fixed and dissolved entries: a finding that has come back is a regression;
- its parked entries: background, not to be re-reported as new.

It no longer reads only the previous round's report.

### 7. A partly blocked code phase parks and carries on

Decision by the vision seat (2026-11-18), extending section 5 from fix loops to blocked tasks.
Evidence: flash B3 (22 of 29 tasks merged) and `bl-terra2` (6 of 9 merged, tests passing, binary
working) both went CodeBlocked, skipped the code roast, and ended StopStalled with no finish menu.

When Code can make no more progress:

1. **Repair first.** Each blocked task gets its one repair attempt where a route exists (Triage).
   Parking is the exit after that attempt, not a replacement for it.
2. **Park.** If at least one task merged, every blocked task and every task stranded behind it is
   parked: `bd` status deferred, kept under the epic, with its blocker cause recorded. Parked tasks
   leave the drain set, so Code ends drained.
3. **Mode.** As for an impasse: an autonomous run parks and carries on. Otherwise the run raises
   the parked set to the person once (give direction, or set aside) and carries on if they set it
   aside.
4. **Carry on.** The code roast runs on what landed. It receives the parked tasks as known gaps
   and does not re-report them as findings. The fix loop runs as usual.
5. **Report.** report.md states `partial: N of M tasks landed` and lists each parked task with its
   cause under "Needs your decision". Finish reaches the menu with that status. The merge remains
   the person's choice.
6. **Nothing landed.** Only then does Code end the run as stalled.

Parking uses one helper and one report section, shared with kept findings that could not be
briefed or sized (they are deferred the same way).

### 8. A finished run reaches the finish menu

Decision by the vision seat (2026-11-18). Evidence: `bl-sonnet` landed all 29 tasks and 4 fix
tasks, with tests passing and the binary working, and ended StopStalled at the report because the
final review was not ready, findings were outstanding and the sweep measurement was invalid.

- StopStalled is only for a run where nothing can move.
- A run whose work is done reaches the finish menu. report.md's status line states what is
  outstanding: unresolved Blocking findings, the count of outstanding and parked findings, and an
  invalid or failing sweep with the paths or tests that caused it.
- The person decides at the menu with that status in front of them. The run does not decide for
  them by stalling.
- A review round whose verdict is clean ends its loop as converged, whatever the round number.
  Convergence is tested before the schedule's limit.
- A finding owned by code in this run's diff is fixed through a fix task. Escalation is only for a
  finding that needs a design decision, and it names the decision.

## Acceptance

- **Replay:** the Opus baseline's promotion loop (3 reviews, each with a different issue) runs on
  to the coverage check with its open issues parked. It does not stop.
- **Cross-check test:** a fix plan that would reopen an earlier fixed finding triggers a step-back
  round. A plan with no conflicts applies directly.
- **Schedule tests:** quick, standard, deep and custom N=3 each run the expected number of rounds,
  with step-backs at the expected positions.
- **Early step-back:** it counts as its cycle's forced one and does not add rounds.
- **Exhaustion:** the run continues to the next phase. report.md lists the parked findings, and
  the next roast's regression lens receives them.
- **Impasse:** a finding refused for the same reason twice after a step-back is parked as
  `impasse` in an autonomous run, and raised to the person otherwise. Neither ends the run.
- **Partly blocked Code:** replaying `bl-terra2` from seq 2508 and flash B3 from seq 7073 reaches
  the code roast and the finish menu with a `partial` status and the parked tasks listed.
- **Finished run:** replaying `bl-sonnet` from seq 7873 ends the roast loop as converged and reaches
  the finish menu with its outstanding items in the status line.
- **Existing runs:** a run on an older definition resumes with `--adopt` where state kinds
  allow. Otherwise the change is documented as definition-breaking, and fixtures move to the new
  definition.

## Out of scope

- Changing how roast severity or verdicts are decided (super-roast owns those).
- Per-loop depth settings. One depth governs every loop until there is evidence that loops need
  different depths.
