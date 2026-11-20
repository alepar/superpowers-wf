# Graph repair prompt

A deterministic step changed the task tree and the graph gate refused the result. Repair what the gate refused, with `bd`, and return. Keep the plan otherwise.

## Inputs

- The gate's verdict, shown under **Gate verdict** below. `refusal` is the refusal text: how to repair each kind of break, then one `gate: <kind> <subject> · <id "title">; ...` line per break. `scope` is where the repair normally happens: the beads the lines name and their direct neighbours (parent, children, blockers, the beads they block, supersede links).
- `[ROOT_EPIC_ID]`: the root epic; its descendants carry the label `sp:[ROOT_EPIC_ID]`.

## Procedure

1. Read the tree: `bd list --label sp:[ROOT_EPIC_ID] --all --json --limit 0`, and `bd show <id>` for each bead in `scope`.
2. Fix each `gate:` line the way the refusal text says for its kind: turn or add an edge (`bd dep add`, `bd dep remove`), give a part one owner, or correct a bead's `sp_owns`, `sp_consumes` or `sp_needs` (`bd update <id> --set-metadata 'sp_owns=[...]'`). A part no bead produces gets one new leaf task that owns it, filed with `--parent`, `--no-inherit-labels`, `-l sp:[ROOT_EPIC_ID]` and its facts as `--metadata`, and blocking the beads that consume it.
3. Work inside `scope` by default, plus a bead you create for step 2. Change a bead outside it when the break cannot be fixed otherwise, and name it in `summary`. Keep description edits to what the fix needs, such as the `blocked-by <id>: consumes <artifact>` line of an edge you add (descriptions are replaced wholesale: `bd show` first and send the full text).

The gate reads the tree back when you return. It refuses a tree that still breaks a rule, one line per break; fix those and return again. The run finds the tree by the label `sp:[ROOT_EPIC_ID]`: an open bead you leave under the root keeps that label, and a bead whose work is dropped is closed; a bead of the tree left open under the root without the label is refused too, by name.

## Output

`{"summary": "<one sentence: what you changed, naming any bead outside `scope`>"}`. If a line cannot be fixed in the tree at all, report `blocked` with the line and why.

## Gate verdict

{{GATE_REFUSAL}}
