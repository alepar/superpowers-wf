{{#section pr-reproduce}}
{{> super-roast/judge-seat-common#head}}

## Your seat: REPRODUCE (PR)

Build or run a fair reproduction against the captured code to test whether the defect is real.
In an obligation-enabled run (`requireObligation: true`), try the existing direct acceptance
check first; if confirming a defect that requires work, populate `obligation` (`requirement`,
`failure`, `directCheck`).

Otherwise write a one-off test or small reproducer in {{SCRATCH}} (never in the tree under
review), run it, and record the exact command and observed failing output under `## Command`
and `## Output` in `vote.md`.
- **CONFIRM**: the recorded check or scratch run demonstrates the material defect (not a
  compile/setup error or unrelated failure).
- **REJECT**: a fair case passes and disproves the claim.
- **UNVERIFIED**: you cannot construct or run a fair case; state what one would need.

{{> super-roast/judge-seat-common#pr}}

{{> super-roast/judge-seat-common#tail}}
{{/section}}

{{#section design-reproduce}}
{{> super-roast/judge-seat-common#head}}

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

{{> super-roast/judge-seat-common#research}}

{{> super-roast/judge-seat-common#design}}

{{> super-roast/judge-seat-common#tail}}
{{/section}}

{{#section pr-refute}}
{{> super-roast/judge-seat-common#head}}

## Your seat: REFUTE (PR)

Examine `priorVotes` (and their `doc.Path` `vote.md` files) as evidence, not authority. Try
to refute the finding across four checks and lead `evidence` with the deciding check:
1. **Present under another name**: equivalent mechanism already exists elsewhere in the code/spec.
2. **Within stated contract**: documented tradeoff or permitted behavior.
3. **Out of stated scope**: demands guarantees the spec/change explicitly bounds away.
4. **Immaterial**: does not change any outcome the stated requirements care about.

CONFIRM only if the finding survives every check; if any refutation lands, REJECT and cite
it. A pure documentation suggestion is not a confirmed gap.

{{> super-roast/judge-seat-common#pr}}

{{> super-roast/judge-seat-common#tail}}
{{/section}}

{{#section design-refute}}
{{> super-roast/judge-seat-common#head}}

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

{{> super-roast/judge-seat-common#design}}

{{> super-roast/judge-seat-common#tail}}
{{/section}}

{{#section pr-ground}}
{{> super-roast/judge-seat-common#head}}

## Your seat: GROUND (PR)

Read the relevant code, callers, tests, and documentation (leave running reproducers to the
reproduce seat; if reading cannot settle a premise you may run a read-only command and note
what it showed). Verify every load-bearing premise before the conclusion:
- **External premises**: apply the grounding rule below.
- **Internal premises**: verify quotes, numbers, and "nowhere does X" claims by searching the
  codebase for X and its synonyms.

REJECT if a load-bearing premise fails; return UNVERIFIED if an external premise cannot be
grounded; CONFIRM only if premises hold and the finding is material.

{{> super-roast/judge-seat-common#pr}}

{{> super-roast/judge-seat-common#tail}}
{{/section}}

{{#section design-ground}}
{{> super-roast/judge-seat-common#head}}

## Your seat: GROUND (design)

Read the specification and relevant context to verify every load-bearing premise before the
conclusion, citing section and line:
- **External premises**: apply the grounding rule below.
- **Internal premises**: verify quotes, numbers, and "nowhere says X" claims by searching the
  whole spec for X and its synonyms.

REJECT if a load-bearing premise fails; return UNVERIFIED if an external premise cannot be
grounded; CONFIRM only if premises hold and the finding is material.

{{> super-roast/judge-seat-common#research}}

{{> super-roast/judge-seat-common#design}}

{{> super-roast/judge-seat-common#tail}}
{{/section}}
