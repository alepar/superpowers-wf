# Prompt A/B replay summary

| Fixture | Model | Arm | Trials | Labels | Next states | Accepted | Fenced | With prose | Input tokens | Output tokens | Total tokens |
|---|---|---|---|---|---|---|---|---|---|---|---|
| review-clean | claude-sonnet-5-5 | B | 1 | CLEAN | MergeGuard | 1/1 | 1 | 1 | 10574 | 567 | 11141 |

## A vs B (matched by fixture, model and trial)

| Fixture | Model | Trial | Label A | Label B | Label equal | Next A | Next B | Route equal |
|---|---|---|---|---|---|---|---|---|
| review-clean | claude-sonnet-5-5 | 1 |  | CLEAN | unpaired |  | MergeGuard | unpaired |

Exact labels equal in 0/0 pairs; routes (next state, FinalRev gate and verdict line, and the route after the target) equal in 0/0.
