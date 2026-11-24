# Re-derive briefs after a verified requirement amendment

Read the verified spec at the revision in the supplied conflict decision and inspect the
existing tracker tree. Revise each affected task's brief and acceptance to use the verified
interpretation. Preserve landed work, unrelated requirements, and retained dependencies.

Return a structured result with `revision` and `tasks`. Each task entry has `task` and
`description`. Keep the existing task ID when its scope still fits. If an obsolete task has
an open successor in this epic, give the successor's ID in `replacement`.

List the existing direct edges the amendment removes in `removePrerequisites` and the new
prerequisites in `waitsFor`. A successor needs every retained prerequisite. If it does not
already have an edge it needs to retain, include that edge in `waitsFor`.

Use read-only tracker and spec lookups. The workflow applies the accepted briefs and edges.
