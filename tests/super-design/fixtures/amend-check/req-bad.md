owners:
- F1 → owner: docs/spec.md §Retry policy
- F2 → local
- F3 → local
- F4 → local
- F5 → disputed: not a real issue
amended:
- docs/spec.md §Retry policy
work:
- Fix retry | owns: retry loop; consumes: spec | scripts/retry.sh | covers: F1, F2
- Fix d and review | owns: d; consumes: none | scripts/d.sh | covers: F3, F4
unchanged:
- Existing CLI stays the same
requirements:
- B9: preserved — no such row
- S1: changed
- B1 kept
- S2: changed — this ID appears outside the human scope section
