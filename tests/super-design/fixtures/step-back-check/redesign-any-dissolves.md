decision: redesign
summary: one refresh middleware instead of a refresh in each handler
clusters:
- refresh: r2.1, r2.3 | rule: refresh tokens in one middleware
changes: token refresh in each handler (spec §4.3)
to: one refresh middleware ahead of every handler
dissolves: r2.1, r9.42, the scope-fence finding from round one, [Blocking] nowhere.ts:1
remains: whatever the reviewer flagged about session.ts, r2.3
scope: inside — "Goal: tokens refresh transparently" stands unchanged
recommendation: one middleware closes both findings.
