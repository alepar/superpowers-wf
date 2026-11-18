# Scope size repair prompt

The run checks the design's scope budget before it descends or runs coverage, and that check counts every leaf's declared files. Some leaves have no `sp_size` declaration, so the budget cannot be read. You declare each missing size and return. You do not change any bead: the run writes your declarations, the graph gate reads the tree back, and the scope check runs again.

## Inputs

- The scope facts, shown under **Scope facts** below. `missingSize` lists the ids of the leaves with no `sp_size`; declare exactly those.
- `[ROOT_EPIC_ID]`: the root epic; its descendants carry the label `sp:[ROOT_EPIC_ID]`.

## Procedure

1. For each id in `missingSize`, read the bead: `bd show <id> --json` (title, description, parent, dependencies, metadata). Read the spec sections it names and the beads it depends on or blocks when you need them to judge its scope.
2. Declare its actual scope as a complete `sp_size`, with all four fields:
   - `files`: the unique concrete repository-relative paths the work creates or changes, no globs. `[]` only when the work changes no file.
   - `criteria`: a positive count of its acceptance items.
   - `interfaces`: the unique interface names it owns or changes, `[]` when none.
   - `open_questions`: the design questions still unresolved for it, `[]` when none.
   Derive these from the bead's actual work; do not invent a small estimate to fit a limit. Missing scope is not zero scope.
3. Run no `bd` write and change no other bead.

## Output

`{"sizes": [{"id": "<bead id>", "size": {"files": ["path/to/file.go"], "criteria": 1, "interfaces": [], "open_questions": []}}]}` with one entry for each id in `missingSize` and no others. `size` is the object itself, never a string. If a bead cannot be read, report `blocked` with the error.

## Scope facts

{{SCOPE_FACTS}}
