# Resolve requirement conflicts before retrying tasks

Proposed for cross-review against fork `f0785e4e`. Tracks `sw-cska`.

## Problem

In r17-terra, coverage turned the deadline on slow terminals into a guarantee for a permanently
unwritable terminal. The accepted design also required display restoration before exit. Restoring
the display requires writing to that terminal. The coverage reviewer attributed both sides to
the person, so correct attribution by the reporter cannot be a prerequisite for recovery.

At journal seq 2649, Triage accepted the first explicit request to decide the tradeoff. The task
went through `BlockerEdge`, re-fix, and ultimately `ParkTasks` at seq 2817. The retries carried
the original reason forward without a decision. The finish smoke then filed additional work for
the missing CLI. r16 used the same task prompts and routing but accepted a design that qualified
its deadline under permanent output stall.

## Decision and routing

1. Extend the `Triage` result for `ESCALATE` with an optional requirement-conflict record.
   The reporter attests that two distinct applicable guarantees require incompatible
   outcomes under the same supported condition and cites the direct check or worked case
   establishing that incompatibility. Also name the affected tasks and any finish checks
   that require their output. If a conforming implementation could satisfy both guarantees
   under that condition, use the existing repair or blocker route for the defect, missing
   capability or refused effect. The structural validator checks the record and reference
   form. The reporter is responsible for the incompatibility judgment. A valid typed
   escalation returns `TaskRequirementConflict` with its record in `TaskResult`.
2. Let `Round` finish its active Map children and preserve accepted independent landings.
   At `RoundEnd`, resolve conflict results before `RefixPlan`, `ParkGate`, or finish checks.
   Resolve canonical identities directly from the accepted baseline B rows, accepted person
   decisions and repository requirements before resolving coverage R aliases. A coverage
   source label cannot supersede these records. An ambiguous binding within the same scope
   takes the conservative two-person route. If the underlying evidence is unavailable,
   hand back the ambiguity. A side may yield only if independent provenance establishes it
   as design-sourced. Repository requirements are protected.
3. Key the durable decision within the epic by the sorted canonical requirement pair and the
   canonical identifier of the supported condition in the accepted requirements. Use one
   pair-wide discriminator when no stable condition identifier exists or the distinction is
   ambiguous. Keep the discriminator of an outstanding decision when later reports paraphrase
   it. Bind existing R and B aliases and affected, re-derived and successor task IDs to the
   decision so refreshed IDs resolve through their canonical requirements and lineage.
   Record the attempt's starting and ending spec revisions separately for evidence. Neither
   revision is part of the amendment budget. Retain the attempt and its budget across rounds,
   launches and resume.
4. If one side is independently design-sourced, scope one amendment to narrow that side while
   preserving the protected guarantee. For two design-sourced sides, settle their interpretation
   within accepted scope. For protected or ambiguous sides, an attended run pauses at the
   reserved `RequirementConflictDecision` gate. The person can select a stated reading or
   stop for direction. In an unattended run, amend once to a reading that satisfies both
   guarantees under ordinary supported conditions. Record the exceptional case in the spec
   and handback. In r17, preserve the deadline and restoration under responsive output and
   state the limitation when the output never accepts bytes.
5. Release affected tasks only after the conflict-specific verification and tracker wiring
   described below. `ResumeAfterRequirementConflict` re-derives affected briefs and
   dependencies from the verified revision and returns to the existing ready probe. Reuse
   task IDs where their scope remains valid. Preserve independently landed work and use
   normal review for required follow-up. If the amendment fails to settle the conflict,
   proof is unavailable, the same conflict returns after amendment, or the person requests
   direction, return `CodeConflictUnresolved`. Take the report and handback path with
   acceptance open and the conflict stated. New evidence can inform the handback without
   granting a second amendment or a fresh re-fix.

Use this dispatch point in `buildCode` so the initial, re-entry, regression and sweep-repair
invocations share it. Wire all `CodeConflictUnresolved` exits in `superauto.go` and both
standalone Code calls in `entries.go` to bypass ordinary roast repair, re-entry and parking.

Before either `FinishBuild` or `FinishSmoke` dispatches a check, use the recorded per-check
producer dependencies and the task graph to verify the relevant producers have landed on
the current integration head. A waiting check records the producer without running its
command, incrementing the shared red counter or filing a repair bead. Other checks can run.
Preserve any existing dependent repair bead behind that producer. If no task is ready, route
a pending requirement conflict through its decision or handback. For an ordinary blocked
producer, report the waiting check through the existing incomplete finish path without
retrying finish or opening more work. An accepted landing reachable from the current
integration head re-enables the check on the next ready probe. A genuine failure after
landing uses the existing repair route.

## Amendment and coverage boundaries

Use the existing `redesign-cycle` effect path with explicit conflict scope in
`RedesignInput`. Its `Started → AmendChecked → SpecsCommitted → BeadsFiled → BeadsWire`
path owns writes, recovery and idempotency. The conflict decision supplies the single
canonical open ID for this amendment, in its own namespace. Feed that ID alone to amend
checking, map its `owners` to the edited spec sections and scope `covers` to that same ID.
No design-review findings are opened or settled by this cycle. Preserve their existing
eligibility. Key conflict-scoped records and effect keys by the durable decision, and record
the rationale, accepted reading, supported condition, revisions and affected tasks.

For sw-b0v8, freeze the spec base and scoped diff and send only changed sections and prior
regression evidence through the existing `AmendDelta` and verifier dispatch. Give that
dispatch the conflict's open ID and one explicit obligation to verify both protected
guarantees under the named condition. Require a positive receipt tied to the canonical
refs, accepted reading, exact base/head diff, and named supported-condition check or worked
case before settling the conflict record or releasing tasks. A missing, stale or unresolved
receipt leads to `CodeConflictUnresolved`. This is the one scoped amendment and one
verification. The ordinary redesign route-back cannot grant a second amendment.

For sw-i5xa, any newly required task or acceptance check still needs the person's protected
requirement, a shown failure under supported conditions, and the direct check tried first.
An impossible or unverified exceptional condition can be recorded without making new product
work compulsory. At `CoverageReview` and `CoverageReview2`, a claimed scope gap or conversion
of a stated limit into a requirement supplies a quote of the person's words as an attestation.
`CoverageUnion` carries the quote and source forward. For a new requirement without an
authoritative source or quoted attestation, `CoverageApply` records it as design-sourced.
The quote cannot rewrite an established source or grant authority to edit protected scope.
The scope grader in sw-42zv owns judging whether it supports the interpretation.

## Implementation surface and acceptance

- Go states and data in `code.go`, `contracts.go`, and `code_finish_build.go` carry and route the
  conflict. `redesign.go` scopes the existing amendment and verification. `superauto.go` and
  `entries.go` render and hand back unresolved conflicts. Coverage data and rendering in
  `results.go`, `coverage_render.go` and `design.go` carry the attestation.
- Update `skills/super-code/triage-prompt.md` and, under `skills/super-design/`,
  `amend-prompt.md`, `coverage-reviewer-prompt.md`, `coverage-union-prompt.md`, and
  `coverage-apply-prompt.md`. Keep the obligation and roast rules with their existing owners.
- Freeze the r17 seq 2649–2817 task, tree and accepted requirements and the downstream
  build and smoke leg from seq 4248–4582. The baseline fixture uses the recorded legacy
  `ESCALATE` verdict and detail and demonstrates the old re-fix, park and missing-CLI
  repair cascade. The regression fixture uses identical inputs with a derived structured
  attestation through real `Triage` validation. Assert one scoped amendment at most, an
  explicit permanent-stall limitation, a positive conflict receipt before re-derivation,
  unchanged re-fix and park counters, no build or smoke red increment before the producer
  lands, and no duplicate repairs. After verified landing, assert a genuine failure
  enters the normal repair route.
- Exercise mixed provenance, a protected B row mislabeled in coverage, ambiguous bindings,
  reversed sides, R and B aliases, refreshed IDs, paraphrased conflicts and changed revisions.
  Cover the attended decision, resume, missing or mismatched verification evidence, and a
  repeated conflict. As a negative control, use two valid requirements a compliant
  implementation could meet under the same condition. Triage uses the ordinary route.
- The design note does not affect run definitions. Implemented graph and prompt changes will
  change `superauto`, `supercode` and `superdesign` hashes. `superroast` should retain its
  hash if the existing scoped-roast API and assets suffice. Current hashes, in that order, are
  `0f4dd824d0df9929`, `e44a8bb430480b66`, `cd8f146e10f189e7`, and
  `c0528f42d5cf2be9` (all `sha256:`). Regenerate and verify the edge inventories and report
  the measured hashes before landing.
