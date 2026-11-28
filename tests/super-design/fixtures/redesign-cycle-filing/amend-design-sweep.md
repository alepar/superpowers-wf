owners:
- F1 → owner: docs/spec.md §Retry policy
- F2 → owner: docs/spec.md §Retry policy
amended:
- docs/spec.md §Retry policy
work:
- Verify visible runtime and fresh playback under backpressure | owns: verification; consumes: wrapper | scripts/retry.sh | covers: F1
- Drop per-call retries | owns: callers; consumes: wrapper | scripts/b.sh | covers: F2
supersedes:
- r1x-8gp.14 → Verify visible runtime and fresh playback under backpressure
unchanged:
- Existing CLI stays the same
