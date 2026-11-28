owners:
- F1 → owner: docs/spec.md §Retry policy
- F2 → owner: docs/spec.md §Retry policy
amended:
- docs/spec.md §Retry policy
work:
- New retry wrapper | owns: retry loop; consumes: spec | scripts/retry.sh | covers: F1
- Drop per-call retries | owns: callers; consumes: wrapper | scripts/b.sh | covers: F2
unchanged:
- Existing CLI stays the same
