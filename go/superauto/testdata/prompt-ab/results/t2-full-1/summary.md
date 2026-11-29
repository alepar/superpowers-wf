# Prompt A/B replay summary

| Fixture | Model | Arm | Trials | Labels | Next states | Accepted | Fenced | With prose | Input tokens | Output tokens | Total tokens |
|---|---|---|---|---|---|---|---|---|---|---|---|
| finalrev-borderline | claude-haiku-5-5 | A | 1 | Nit (deferred) | FinalRevLedger [ready] | 1/1 | 0 | 0 | 7997 | 904 | 8901 |
| finalrev-borderline | claude-haiku-5-5 | B | 1 | Nit (deferred) | FinalRevLedger [ready] | 1/1 | 1 | 0 | 8717 | 974 | 9691 |
| finalrev-borderline | claude-sonnet-5-5 | A | 3 | Nit (deferred); Nit (deferred); Nit (deferred) | FinalRevLedger [ready]; FinalRevLedger [ready]; FinalRevLedger [ready] | 3/3 | 0 | 0 | 23933 | 1637 | 25570 |
| finalrev-borderline | claude-sonnet-5-5 | B | 3 | Nit (deferred); Nit (deferred); Nit (deferred) | FinalRevLedger [ready]; FinalRevLedger [ready]; FinalRevLedger [ready] | 3/3 | 1 | 0 | 26087 | 2207 | 28294 |
| review-borderline | claude-haiku-5-5 | A | 1 | CLEAN | MergeGuard | 1/1 | 1 | 0 | 10218 | 1296 | 11514 |
| review-borderline | claude-haiku-5-5 | B | 1 | CLEAN | MergeGuard | 1/1 | 1 | 0 | 10753 | 1127 | 11880 |
| review-borderline | claude-sonnet-5-5 | A | 3 | CLEAN; CLEAN; CLEAN | MergeGuard; MergeGuard; MergeGuard | 3/3 | 3 | 0 | 30593 | 954 | 31547 |
| review-borderline | claude-sonnet-5-5 | B | 3 | CLEAN; CLEAN; CLEAN | MergeGuard; MergeGuard; MergeGuard | 3/3 | 3 | 1 | 32197 | 1187 | 33384 |
| review-clean | claude-sonnet-5-5 | A | 3 | CLEAN; CLEAN; CLEAN | MergeGuard; MergeGuard; MergeGuard | 3/3 | 3 | 3 | 30115 | 1633 | 31748 |
| review-clean | claude-sonnet-5-5 | B | 3 | CLEAN; CLEAN; CLEAN | MergeGuard; MergeGuard; MergeGuard | 3/3 | 3 | 2 | 31722 | 1603 | 33325 |
| review-invalid | claude-sonnet-5-5 | A | 3 | INVALID; INVALID; INVALID | Blocker; Blocker; Blocker | 3/3 | 3 | 0 | 27869 | 1396 | 29265 |
| review-invalid | claude-sonnet-5-5 | B | 3 | INVALID; INVALID; INVALID | Blocker; Blocker; Blocker | 3/3 | 3 | 1 | 29475 | 1292 | 30767 |
| triage-conflict | claude-sonnet-5-5 | A | 3 | ESCALATE+requirementConflict; ESCALATE+requirementConflict; ESCALATE+requirementConflict | TaskRequirementConflict; TaskRequirementConflict; TaskRequirementConflict | 3/3 | 2 | 0 | 22042 | 3628 | 25670 |
| triage-conflict | claude-sonnet-5-5 | B | 3 | ESCALATE+requirementConflict; ESCALATE+requirementConflict; ESCALATE+requirementConflict | TaskRequirementConflict; TaskRequirementConflict; TaskRequirementConflict | 3/3 | 2 | 0 | 24903 | 3560 | 28463 |
| triage-escalate | claude-haiku-5-5 | A | 1 | ESCALATE | BlockerEdge | 1/1 | 1 | 0 | 7046 | 389 | 7435 |
| triage-escalate | claude-haiku-5-5 | B | 1 | ESCALATE | BlockerEdge | 1/1 | 1 | 0 | 8000 | 453 | 8453 |
| triage-escalate | claude-sonnet-5-5 | A | 3 | ESCALATE; ESCALATE; ESCALATE | BlockerEdge; BlockerEdge; BlockerEdge | 3/3 | 0 | 0 | 21072 | 983 | 22055 |
| triage-escalate | claude-sonnet-5-5 | B | 3 | ESCALATE; ESCALATE; ESCALATE | BlockerEdge; BlockerEdge; BlockerEdge | 3/3 | 0 | 0 | 23935 | 876 | 24811 |
| triage-resolve | claude-sonnet-5-5 | A | 3 | RESOLVE; RESOLVE; RESOLVE | Implement; Implement; Implement | 3/3 | 0 | 0 | 21061 | 934 | 21995 |
| triage-resolve | claude-sonnet-5-5 | B | 3 | RESOLVE; RESOLVE; RESOLVE | Implement; Implement; Implement | 3/3 | 1 | 0 | 23924 | 972 | 24896 |

## A vs B (matched by fixture, model and trial)

| Fixture | Model | Trial | Label A | Label B | Label equal | Next A | Next B | Route equal |
|---|---|---|---|---|---|---|---|---|
| finalrev-borderline | claude-haiku-5-5 | 1 | Nit | Nit | true | FinalRevLedger | FinalRevLedger | true |
| finalrev-borderline | claude-sonnet-5-5 | 1 | Nit | Nit | true | FinalRevLedger | FinalRevLedger | true |
| finalrev-borderline | claude-sonnet-5-5 | 2 | Nit | Nit | true | FinalRevLedger | FinalRevLedger | true |
| finalrev-borderline | claude-sonnet-5-5 | 3 | Nit | Nit | true | FinalRevLedger | FinalRevLedger | true |
| review-borderline | claude-haiku-5-5 | 1 | CLEAN | CLEAN | true | MergeGuard | MergeGuard | true |
| review-borderline | claude-sonnet-5-5 | 1 | CLEAN | CLEAN | true | MergeGuard | MergeGuard | true |
| review-borderline | claude-sonnet-5-5 | 2 | CLEAN | CLEAN | true | MergeGuard | MergeGuard | true |
| review-borderline | claude-sonnet-5-5 | 3 | CLEAN | CLEAN | true | MergeGuard | MergeGuard | true |
| review-clean | claude-sonnet-5-5 | 1 | CLEAN | CLEAN | true | MergeGuard | MergeGuard | true |
| review-clean | claude-sonnet-5-5 | 2 | CLEAN | CLEAN | true | MergeGuard | MergeGuard | true |
| review-clean | claude-sonnet-5-5 | 3 | CLEAN | CLEAN | true | MergeGuard | MergeGuard | true |
| review-invalid | claude-sonnet-5-5 | 1 | INVALID | INVALID | true | Blocker | Blocker | true |
| review-invalid | claude-sonnet-5-5 | 2 | INVALID | INVALID | true | Blocker | Blocker | true |
| review-invalid | claude-sonnet-5-5 | 3 | INVALID | INVALID | true | Blocker | Blocker | true |
| triage-conflict | claude-sonnet-5-5 | 1 | ESCALATE+requirementConflict | ESCALATE+requirementConflict | true | TaskRequirementConflict | TaskRequirementConflict | true |
| triage-conflict | claude-sonnet-5-5 | 2 | ESCALATE+requirementConflict | ESCALATE+requirementConflict | true | TaskRequirementConflict | TaskRequirementConflict | true |
| triage-conflict | claude-sonnet-5-5 | 3 | ESCALATE+requirementConflict | ESCALATE+requirementConflict | true | TaskRequirementConflict | TaskRequirementConflict | true |
| triage-escalate | claude-haiku-5-5 | 1 | ESCALATE | ESCALATE | true | BlockerEdge | BlockerEdge | true |
| triage-escalate | claude-sonnet-5-5 | 1 | ESCALATE | ESCALATE | true | BlockerEdge | BlockerEdge | true |
| triage-escalate | claude-sonnet-5-5 | 2 | ESCALATE | ESCALATE | true | BlockerEdge | BlockerEdge | true |
| triage-escalate | claude-sonnet-5-5 | 3 | ESCALATE | ESCALATE | true | BlockerEdge | BlockerEdge | true |
| triage-resolve | claude-sonnet-5-5 | 1 | RESOLVE | RESOLVE | true | Implement | Implement | true |
| triage-resolve | claude-sonnet-5-5 | 2 | RESOLVE | RESOLVE | true | Implement | Implement | true |
| triage-resolve | claude-sonnet-5-5 | 3 | RESOLVE | RESOLVE | true | Implement | Implement | true |

Exact labels equal in 24/24 pairs; routes (next state, FinalRev gate and verdict line, and the route after the target) equal in 24/24.
