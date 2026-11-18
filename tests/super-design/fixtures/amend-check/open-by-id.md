owners:
- e1 → owner: docs/spec.md §Retry policy
- e2 → local
- e3 → local
- e4 → local
- e5 → disputed: not a real issue
amended:
- docs/spec.md §Retry policy
work:
- Fix retry | owns: retry loop; consumes: spec | scripts/retry.sh | covers: e1, e2
- Fix d and review | owns: d; consumes: none | scripts/d.sh | covers: e3, e4
unchanged:
- Existing CLI stays the same
