owners:
- F1 → owner: docs/spec.md §Retry policy
- F2 → owner: docs/spec.md §Retry policy
amended:
- docs/spec.md §Retry policy
work:
- Round two retry wrapper | owns: retry loop; consumes: spec | scripts/retry.sh | covers: F1
- Round two callers | owns: callers; consumes: wrapper | scripts/b.sh | covers: F2
supersedes:
- r1x-8gp.1 → Round two retry wrapper
- r1x-8gp.2 → Round two retry wrapper
- r1x-8gp.3 → Round two callers
- r1x-8gp.5 → Round two callers
unchanged:
- Existing CLI stays the same
