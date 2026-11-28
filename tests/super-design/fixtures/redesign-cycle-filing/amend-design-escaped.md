owners:
- F1 → owner: docs/spec.md §Retry policy
- F2 → owner: docs/spec.md §Retry policy
amended:
- docs/spec.md §Retry policy
work:
- Wire <loop> & "q" -> p | owns: retry loop; consumes: spec | scripts/retry.sh | covers: F1
- Drop per-call retries | owns: callers; consumes: wrapper | scripts/b.sh | covers: F2
supersedes:
- bd-7 -> Wire <loop> & "q" -> p
- bd-9 → Drop per-call retries
unchanged:
- Existing CLI stays the same
