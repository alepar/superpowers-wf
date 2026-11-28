owners:
- F1 → owner: docs/spec.md §Retry policy
- F2 → local
- F3 → local
- F4 → local
- F5 → disputed: not a real issue
amended:
- docs/spec.md §Retry policy
- docs/other.md §Retry policy
- docs/spec.md §No such section
work:
- Fix retry | owns: retry loop; consumes: spec | scripts/retry.sh | covers: F1, F2
- Fix d and review | owns: d; consumes: none | scripts/d.sh | covers: F3, F4
unchanged:
- Existing CLI stays the same
