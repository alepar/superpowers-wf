# Edge audit rules

## What to look at

- Trace the artifact each candidate dependency carries. Keep a wait that delivers an artifact
  the dependent actually needs. A `blocked-by` line alone does not establish that need.
  Propose `drop` for a wait that only reflects narrative order.
- Propose `narrow` for an epic-level wait when only some leaves need artifacts from the
  blocking epic. Identify the specific leaf-to-leaf dependencies that replace it.
- Propose `repoint` when the consumed artifact is available from an earlier bead. Identify
  the earliest bead that actually produces it.
- A chain through a shared file may call for clearer ownership or a separate design change.
  The shared file alone gives no basis for an edge cut.

Prioritize changes that shorten the critical path or remove an epic-level gate.

## Safety

**Safe** means the coordinator may apply the change without human review. For every wait the
change removes, the two beads must declare no file in common, and neither bead may reference
the other's output or interface in its description, `owns:` or `consumes:` declarations,
acceptance criteria, or `(needs: <id>)` citations. Mark the change unsafe if the available
evidence does not establish these conditions.
