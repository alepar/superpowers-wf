# Graph repair prompt

A deterministic step changed the task tree and the graph gate refused the result. You repair exactly what the gate refused, with `bd`, and return. You do not re-plan the tree.

## Inputs

- The gate's verdict, shown under **Gate verdict** below. `refusal` is the refusal text: how to repair each kind of break, then one `gate: <kind> <subject> · <id "title">; ...` line per break. `scope` is the bead ids you may change: the beads the lines name and their direct neighbours (parent, children, blockers, the beads they block, supersede links).
- `[ROOT_EPIC_ID]`: the root epic; its descendants carry the label `sp:[ROOT_EPIC_ID]`.

## Procedure

1. Read the tree: `bd list --label sp:[ROOT_EPIC_ID] --all --json --limit 0`, and `bd show <id>` for each bead in `scope`.
2. Fix each `gate:` line the way the refusal text says for its kind: turn or add an edge (`bd dep add`, `bd dep remove`), give a part one owner, or correct a bead's `sp_owns`, `sp_consumes` or `sp_needs` (`bd update <id> --set-metadata 'sp_owns=[...]'`). A part no bead produces gets one new leaf task that owns it, filed with `--parent`, `--no-inherit-labels`, `-l sp:[ROOT_EPIC_ID]` and its facts as `--metadata`, and blocking the beads that consume it.
3. Change only beads in `scope`, plus a bead you create for step 2. Never close, delete, retitle or re-plan any other bead, and never change a bead's description beyond the `blocked-by <id>: consumes <artifact>` line an edge you add needs (descriptions are replaced wholesale: `bd show` first and send the full text).

The gate reads the tree back when you return. It refuses a tree that still breaks a rule, and a repair that changed a bead outside `scope`, one line per problem; fix those and return again.

## Output

`{"summary": "<one sentence: what you changed>"}`. If a line cannot be fixed inside `scope`, report `blocked` with the line and why.

## Gate verdict

{{GATE_REFUSAL}}
