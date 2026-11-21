# Scope size repair prompt

The run checks the design's scope budget before it descends or runs coverage, and that check counts every leaf's declared files. Some leaves have no `sp_size` declaration, so the budget cannot be read, and some leaves are kept review findings filed without an implementation scope, so Code cannot work them. You declare each missing size, brief each kept finding, and return. You do not change any bead: the run writes your declarations, the graph gate reads the tree back, and the scope check runs again.

## Inputs

- The scope facts, shown under **Scope facts** below. `missingSize` lists the ids of the leaves with no `sp_size`; declare exactly those. `malformedSize` lists leaves whose `sp_size` is present but cannot be read, each with its raw value: declare a size for each of those too, and the run writes yours over the unreadable one. `briefNeeded` lists the kept findings to brief; answer exactly those.
- `[ROOT_EPIC_ID]`: the root epic; its descendants carry the label `sp:[ROOT_EPIC_ID]`.

## Procedure

1. For each id in `missingSize`, read the bead: `bd show <id> --json` (title, description, parent, dependencies, metadata). Read the spec sections it names and the beads it depends on or blocks when you need them to judge its scope.
2. Declare its actual scope as a complete `sp_size`, with all four fields:
   - `files`: the unique concrete repository-relative paths the work creates or changes, no globs. `[]` only when the work changes no file.
   - `criteria`: a positive count of its acceptance items.
   - `interfaces`: the unique interface names it owns or changes, `[]` when none.
   - `open_questions`: the design questions still unresolved for it, `[]` when none.
   Derive these from the bead's actual work. Missing scope is not zero scope.
3. For each id in `briefNeeded`, read the bead the same way. It is a review finding the run kept: its description says what is wrong and where it was observed, not what to change. Read the code or spec it points at and write its brief:
   - `description`: what to change and why, the files to touch, the steps, and the acceptance checks, written so an implementer with no other context can do the work and a reviewer can tell when it is done. Keep the finding's id and where it was observed.
   - `size`: the complete `sp_size` of that work, as in step 2. `files` is never empty for a brief, and `open_questions` holds only questions the implementer can settle.
   If you cannot brief it (the finding is unclear, its fix is a design decision, or the code it names is gone), put it under `unbriefed` with the reason instead: the run sets the finding aside and reports your reason to a person.
   **Acceptance holds only checks an agent can run in this run.** No acceptance criterion needs a person, or a host, device, account or service this run does not have (another operating system, real hardware, a live external service, credentials): such a check is not verifiable in this run and is recorded as a limitation. You file no bead here, so hand it off in what you return: leave the check out of the brief's acceptance checks and out of `size.criteria`, and state it in the brief's `description` on its own line, outside the acceptance checks, as `not verified: no host: <what, and why it needs that host>`, so the implementer reports it instead of blocking on it. When no check of the fix can run here, put the finding under `unbriefed` with that line as its reason; the run reports it to a person.
4. The run writes what you return; you run no `bd` write.

## Output

`{"sizes": [{"id": "<bead id>", "size": {"files": ["path/to/file.go"], "criteria": 1, "interfaces": [], "open_questions": []}}], "briefs": [{"id": "<kept bead id>", "description": "<brief>", "size": {...}}], "unbriefed": [{"id": "<kept bead id>", "reason": "<why it cannot be briefed>"}]}` with one `sizes` entry for each id in `missingSize`, one `briefs` or `unbriefed` entry for each id in `briefNeeded`, and no others. Omit a list with no entries. `size` is the object itself, never a string. If a bead cannot be read, report `blocked` with the error.

## Scope facts

{{SCOPE_FACTS}}
