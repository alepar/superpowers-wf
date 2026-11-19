owners:
- [Blocking] src/a.sh:10 → owner: docs/spec.md §Retry policy
- [Should-fix] src/b.sh:3 → owner: docs/spec.md §Retry policy
amended:
- docs/spec.md §Retry policy
work:
- Verify visible runtime and fresh playback under backpressure | owns: verification; consumes: wrapper | scripts/retry.sh | covers: [Blocking] src/a.sh:10
- Drop per-call retries | owns: callers; consumes: wrapper | scripts/b.sh | covers: [Should-fix] src/b.sh:3
supersedes:
- r1x-8gp.14 → Verify visible runtime and fresh playback under backpressure
unchanged:
- Existing CLI stays the same
