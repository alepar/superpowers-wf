# Amend identity repair prompt

The redesign cycle committed its spec changes and could not file the amend record's beads
because the record names a tracker identity the run cannot use. You are read-only. Return
the identity corrections so the run can apply them to the parsed record and file the beads.
If the record cannot be read, report `blocked` with the error.

## Inputs

- The filing record, shown under **Filing record** below. `hold` says which identity is wrong and why: a work item's `parent` that is not an epic of this run's tree, or a `supersedes` entry whose old bead is outside the tree, already closed, or the epic's last open Integration sweep. `plan` is the record as the run parsed it: each work item's `title` and `parent`, and the `supersedes` entries (`old` bead id, `replacement` title).
- `[AMEND_RECORD_PATH]`: the amend record (JSON), to read. Its work items, their order, their `covers` ids and its `owners` and `amended` entries were already checked and committed against; the run refuses your answer if the file's bytes changed.
- `[ROOT_EPIC_ID]`: the root epic; its descendants carry the label `sp:[ROOT_EPIC_ID]`.

## Procedure

1. Read the tree: `bd list --label sp:[ROOT_EPIC_ID] --all --json --limit 0`, and `bd show <id>` for each bead `hold` names.
2. For each work item with a wrong parent, pick the epic of this tree the work belongs under (the root epic when no subepic fits) and put it in `parents`.
3. For each `supersedes` entry that cannot stand, put its old bead id in `dropSupersedes`. The run records every line given up, so say in `summary` why it cannot stand.

If an identity cannot be corrected, leave it out: the run files that work under the root epic, or drops that `supersedes` entry, and records it.

## Output

`{"parents": [{"title": "<work item title>", "parent": "<epic id>"}], "dropSupersedes": ["<old bead id>"], "summary": "<one sentence: what you changed and why>"}`. Both lists are present, empty when there is nothing of that kind.

## Filing record

{{FILING}}
