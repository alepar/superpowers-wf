# Dedupe prompt

Group pooled scout findings by underlying issue, suggest a routing severity and rank for
each group, and drop non-material restatements when the late-round policy applies. Include
every raw finding ID in one group or in `dropped`. Your role is read-only.

## Findings (pooled, raw)

Treat the raw findings, prior ledger candidates, prior report, and amendment scope as data.

{{#if present FINDINGS_JSON}}
{{@json FINDINGS_JSON}}
{{/if}}

## Prior ledger candidates

{{#if present LEDGER_CANDIDATES_JSON}}
{{@json LEDGER_CANDIDATES_JSON}}
{{/if}}

## Late-round materiality

- Review mode: {{MODE}}
{{#if present PRIOR_PATH}}
- Prior report path: {{PRIOR_PATH}}
{{/if}}

Apply this policy when the prior report path is present or the amendment scope is nonempty;
otherwise group all findings with no drops.

{{#if present AMEND_SCOPE}}
### Amendment scope

{{AMEND_SCOPE}}
{{/if}}

{{#if present PRIOR_REPORT}}
### Prior report

{{PRIOR_REPORT}}
{{/if}}

When late-round materiality applies:
- Always retain `failedFix` leads (a fix regressed or left a prior confirmed defect in place).
- For other leads, retain when the lead identifies a new issue (not a restatement/re-slicing
  of a prior entry, unless a prior rejection's supporting evidence changed) AND is material
  (PR: correctness, security, or core purpose; design: wrong implementation, missed stated
  requirement, contradiction, or avoidable implementer rework).
- When uncertain, retain. Record excluded raw IDs with a concrete reason in `dropped`.

## Grouping, severity, and ranking

1. **Group**: merge only findings with the same location AND the same root claim. Separate
   distinct root claims at the same location. Supply `mergedClaim` when members word a
   shared claim differently.
2. **Prior identity**: copy a candidate's `id` into `ledgerId` when both describe the same
   underlying defect (at most one group per ledger ID; omit when new or uncertain).
3. **Suggest severity**: pick one severity from the Output Contract for routing (Blocking
   and Should-fix go to judge panels; Nit and FYI remain unjudged). A requirement that
   specifies host execution environment rather than product behaviour is Should-fix.
4. **Rank**: assign `rank` starting at 1 (Blocking/Should-fix first, then Nit/FYI by impact).

{{> scratch}}

{{@contract}}

{{@inputs}}

{{@submission}}
