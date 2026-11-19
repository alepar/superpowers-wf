owners:
- [Blocking] src/a.sh:10 → owner: docs/spec.md §Retry policy
- [Should-fix] src/b.sh:3 → owner: docs/spec.md §Retry policy
amended:
- docs/spec.md §Retry policy
work:
- Round two retry wrapper | owns: retry loop; consumes: spec | scripts/retry.sh | covers: [Blocking] src/a.sh:10
- Round two callers | owns: callers; consumes: wrapper | scripts/b.sh | covers: [Should-fix] src/b.sh:3
supersedes:
- r1x-8gp.1 → Round two retry wrapper
- r1x-8gp.2 → Round two retry wrapper
- r1x-8gp.3 → Round two callers
- r1x-8gp.5 → Round two callers
unchanged:
- Existing CLI stays the same
