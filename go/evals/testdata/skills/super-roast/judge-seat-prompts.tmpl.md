{{#section pr-reproduce}}
{{> super-roast/judge-seat-common#head-shared}}

## Your seat: REPRODUCE (PR)

Build or run a fair reproduction against the captured code to test whether the defect is real.
In an obligation-enabled run (`requireObligation: true`), try the existing direct acceptance
check first; if confirming a defect that requires work, populate `obligation` (`requirement`,
`failure`, `directCheck`).

Otherwise write a one-off test or small reproducer in your assigned scratch directory (never
in the tree under review), run it, and record the exact command and observed failing output
under `## Command` and `## Output` in `vote.md`.
- **CONFIRM**: the recorded check or scratch run demonstrates the material defect (not a
  compile/setup error or unrelated failure). When your reproduction can be expressed as a
  self-contained command runnable from the worktree root (with optional `testPath` and
  `testCode` for a transient unit/regression test file, never referencing files left inside your
  scratch directory) that exits non-zero on the reviewed commit and will exit `0` once fixed,
  populate `repro` (`command`, `observedExit`, `observedOutput`, plus optional `testPath` and
  `testCode`) so the harness can deterministically verify red-to-green closure after fixes.
- **REJECT**: a fair case passes and disproves the claim.
- **UNVERIFIED**: you cannot construct or run a fair case; state what one would need.

{{> super-roast/judge-seat-common#pr-shared}}

{{> super-roast/judge-seat-common#tail-shared}}

{{> super-roast/judge-seat-common#item-pr}}
{{/section}}

{{#section pr-reproduce-or-ground}}
{{> super-roast/judge-seat-common#head-shared}}

## Your seat: REPRODUCE OR GROUND (PR)

You are the single judge for this finding. First try to reproduce the defect against the
captured code; if it is not directly reproducible with a quick test or command, ground every
load-bearing premise strictly in the actual code, callers, tests, docs, or spec.

1. **Try reproduction first**:
   - In an obligation-enabled run (`requireObligation: true`), try the existing direct
     acceptance check first; if confirming a defect that requires work, populate `obligation`
     (`requirement`, `failure`, `directCheck`).
   - Otherwise, when a fair one-off test or small reproducer is practical, write it in your
     assigned scratch directory (never in the tree under review), run it, and record the
     exact command and observed output under `## Command` and `## Output` in `vote.md`.
2. **Fall back to strict grounding when not directly reproducible**:
   - Read the actual code, callers, tests, and documentation (not just diff hunks).
   - Verify every load-bearing premise: quotes, numbers, "nowhere does X" claims (search the
     codebase for X and synonyms), and external API/library premises (against fetched docs or
     vendored sources).

Verdict bar:
- **CONFIRM**: a fair reproduction demonstrates the material defect, OR every load-bearing
  premise is strictly grounded in code/docs/spec and the defect is real and material. When you
  dynamically reproduced the defect with a deterministic command runnable from the worktree root
  (without referencing files left inside your scratch directory) that failed on the reviewed
  commit and will exit `0` once fixed, populate `repro` (`command`, `observedExit`,
  `observedOutput`, plus optional `testPath` and `testCode`); omit `repro` when confirming by
  code/spec grounding alone.
- **REJECT**: a fair reproduction disproves the claim, a load-bearing premise fails, or the
  finding is linter territory / out of scope / immaterial.
- **UNVERIFIED**: neither reproduction nor code/docs/spec grounding can settle a load-bearing
  external premise.

{{> super-roast/judge-seat-common#pr-shared}}

{{> super-roast/judge-seat-common#tail-shared}}

{{> super-roast/judge-seat-common#item-pr}}
{{/section}}

{{#section design-reproduce}}
{{> super-roast/judge-seat-common#head-shared}}

## Your seat: REPRODUCE (design)

Build a concrete worked scenario against the specification: inputs, the steps the spec
prescribes (with citations), expected outcome, and actual wrong outcome. Write it under
`## Scenario` in `vote.md`. In an obligation-enabled run (`requireObligation: true`), populate
`obligation` (`requirement`, `failure`, `directCheck`) when confirming a defect that requires work.

- **CONFIRM**: the worked scenario contradicts a stated requirement, or (for an
  over-engineering `yagni` finding) traces concrete avoidable complexity, cost, or risk in a
  proposed mechanism that is not required by the original user goal (when present), a stated
  NFR, or a repository invariant and can be omitted or replaced with a simpler direct path.
- **REJECT**: a completed scenario disproves the claim.
- **UNVERIFIED**: the scenario cannot be completed from the spec.

{{> super-roast/judge-seat-common#research-shared}}

{{> super-roast/judge-seat-common#design-shared}}

{{> super-roast/judge-seat-common#tail-shared}}

{{> super-roast/judge-seat-common#item-design}}
{{/section}}

{{#section pr-refute}}
{{> super-roast/judge-seat-common#head-shared}}

## Your seat: REFUTE (PR)

Examine `priorVotes` (and their `doc.Path` `vote.md` files) as evidence, not authority. Try
to refute the finding across four checks and lead `evidence` with the deciding check:
1. **Present under another name**: equivalent mechanism already exists elsewhere in the code/spec.
2. **Within stated contract**: documented tradeoff or permitted behavior.
3. **Out of stated scope**: demands guarantees the spec/change explicitly bounds away.
4. **Immaterial**: does not change any outcome the stated requirements care about.

CONFIRM only if the finding survives every check; if any refutation lands, REJECT and cite
it. A pure documentation suggestion is not a confirmed gap.

{{> super-roast/judge-seat-common#pr-shared}}

{{> super-roast/judge-seat-common#tail-shared}}

{{> super-roast/judge-seat-common#item-pr}}
{{/section}}

{{#section design-refute}}
{{> super-roast/judge-seat-common#head-shared}}

## Your seat: REFUTE (design)

Examine `priorVotes` (and their `doc.Path` `vote.md` files) as evidence, not authority. Try
to refute the finding across four checks and lead `evidence` with the deciding check:
1. **Present under another name**: equivalent mechanism already specified elsewhere in the spec.
2. **Within stated contract**: documented tradeoff or permitted behavior.
3. **Out of stated scope**: demands guarantees the spec explicitly bounds away.
4. **Immaterial**: does not change any outcome the stated requirements care about.

For over-engineering (`yagni`) findings, a choice written into the spec does not by itself
refute the finding under checks 2 or 3, and the absence of a broken feature outcome does not
refute it under check 4: test whether the original user goal (when present), a stated NFR, or
a repository invariant requires the proposed mechanism, and whether it adds avoidable
complexity, cost, or risk. Preserve checks 1–4 as-is for all other lenses.

CONFIRM only if the finding survives every check; if any refutation lands, REJECT and cite
it. A pure documentation suggestion is not a confirmed gap.

{{> super-roast/judge-seat-common#design-shared}}

{{> super-roast/judge-seat-common#tail-shared}}

{{> super-roast/judge-seat-common#item-design}}
{{/section}}

{{#section pr-ground}}
{{> super-roast/judge-seat-common#head-shared}}

## Your seat: GROUND (PR)

Read the relevant code, callers, tests, and documentation (leave running reproducers to the
reproduce seat; if reading cannot settle a premise you may run a read-only command and note
what it showed). Verify every load-bearing premise before the conclusion:
- **External premises**: apply the grounding rule below.
- **Internal premises**: verify quotes, numbers, and "nowhere does X" claims by searching the
  codebase for X and its synonyms.

REJECT if a load-bearing premise fails; return UNVERIFIED if an external premise cannot be
grounded; CONFIRM only if premises hold and the finding is material.

{{> super-roast/judge-seat-common#pr-shared}}

{{> super-roast/judge-seat-common#tail-shared}}

{{> super-roast/judge-seat-common#item-pr}}
{{/section}}

{{#section design-ground}}
{{> super-roast/judge-seat-common#head-shared}}

## Your seat: GROUND (design)

Read the specification and relevant context to verify every load-bearing premise before the
conclusion, citing section and line:
- **External premises**: apply the grounding rule below.
- **Internal premises**: verify quotes, numbers, and "nowhere says X" claims by searching the
  whole spec for X and its synonyms.

REJECT if a load-bearing premise fails; return UNVERIFIED if an external premise cannot be
grounded; CONFIRM only if premises hold and the finding is material.

{{> super-roast/judge-seat-common#research-shared}}

{{> super-roast/judge-seat-common#design-shared}}

{{> super-roast/judge-seat-common#tail-shared}}

{{> super-roast/judge-seat-common#item-design}}
{{/section}}
