# Hand-assembly prompt (super-roast args, when the assembler script cannot run)

You assemble super-roast's engine args by hand, because `assemble-args` reported that node is
unavailable. You write one JSON file and acknowledge completion. You review nothing, dispatch nothing and
run no scout: the pipeline reads your file and runs the round from it. **Model tier: light** (harness {{harness}}; tier map {{resolvedModels}}).

## Inputs

- `[ARGS_PATH]`: the file you write. The pipeline reads the args back from exactly this path.
- `[ROAST_SKILL_DIR]`: the super-roast skill directory. The prompt files you read are in it:
  `triage-prompt.md`, `scout-prompts-pr.md`, `scout-prompts-design.md`, `dedupe-prompt.md`,
  `judge-seat-prompts.md`, `reporter-prompt.md`.
- The round's input (the Inputs block below), a JSON object: `mode` (`pr` or `design`), `target.path`
  (the spec under review, design mode), `head`, `round` (the iteration number), `prior.path` (the
  previous round's report; empty on round 1), `cap` (the caller's iteration cap), and any frozen
  `cycle` evidence.
- The pre-flight result: `mode`, `capturedBase`, `capturedHead` (verified commit ids), `inputsText`
  (the header inputs: spec path in design mode, `head vs base` in PR mode), `rosterKey` and `scopedAmend`.
- The review readiness: `readinessJson`, a JSON object `{coverage, provenance, basis}`.

Use the values exactly as given. A value that is empty stays empty; invent none.

## Procedure

The args object is plain JSON: **every prompt is a string, never a function.** Build it from the prompt
files, in this order. The script `assemble-args` would have produced the same object.

1. Round shape. The round is late when `prior.path` is non-empty: read that file's full text as the
   prior report, and use the late-round stance below. Otherwise it is round 1. A round of 2 or more
   needs a prior report; round 1 takes none. When the pre-flight says `scopedAmend: true`, use the
   late-round stance even if the previous report is unavailable. Use an empty report string when absent.
2. Config. Start from `remainderCap: 50` and `iterationCap: 3`. PR mode adds `coreLanes`: `correctness`,
   `security`, `premortem`, `simplicity-design`, `hot-path-perf`, `concurrency-async`. Design mode adds
   `coreLenses`: `premortem`, `completeness`, `yagni`, `failure-mode`, `feasibility`, and `widenLenses`:
   `security`, `maintainer` (added only when triage names no domain). Set `models` to the
   run's concrete model for each role's tier, read from the tier map `{{resolvedModels}}` (JSON, tier to model;
   harness `{{harness}}`): triage `standard`, scout `strong`, dedupe `top`, judge `standard`, reporter `top`.
   Write a model name only if it is a value in that map; a tier the map lacks (or an empty map) keeps its tier name. In a late round, add
   `regression` to the roster (`coreLanes` in PR mode, `coreLenses` in design mode); in round 1, make sure
   it is not there. For a scoped amendment set `coreLenses: ["regression","failure-mode"]`
   and `widenLenses: []`.
3. Scouts, per lane (PR mode, from `scout-prompts-pr.md`) or lens (design mode, from
   `scout-prompts-design.md`). Take the file's shared block (its first fenced block under the shared
   heading). Replace the iteration-stance marker (the word ITERATION_STANCE in square brackets) with the
   round's stance block and the recall-policy marker (RECALL_POLICY in square brackets, alone on its line)
   with the round's recall block, both from the file's iteration-stance section: round 1 uses the first
   stance block ("A rubber-stamp is a failure.") with the `## High recall` block; a late round uses the
   mirror-image stance block with the `## Materiality bar` block. Then replace the lane marker (LANE in
   square brackets) or lens marker (LENS in square brackets), alone on its line, with that lane's or lens's
   own fenced block, and set the output contract's category bullet to the lane or lens name, verbatim. The
   `regression` lane or lens exists only in late rounds.
   - PR mode: in the shared block, replace the line `- The diff (patch/hunks) under review.` with
     `- The diff under review: <inputsText> (` followed by the command `git -C <repo> diff
     <capturedBase>...<capturedHead>` in backticks and `).` (`<repo>` is the absolute path of the repository
     root). Append to each lane's prompt a blank line and `Captured source: base <capturedBase>, head
     <capturedHead>. Read source with` the command `git -C <repo> show <capturedHead>:<path>` in backticks,
     then `; all diffs use` and the diff command in backticks, then a period. Produce one prompt for every
     lane block the file holds, including the conditional lanes. Every roster lane must have a block.
   - Design mode: in the shared block, replace the spec marker (SPEC_FILE_PATH in square brackets, followed
     by the dash and "read it") with `<target.path> — read it`, and replace the requirements marker
     (REQUIREMENTS / EPIC in square brackets, alone on its line) with `none supplied`. Produce one prompt per
     lens block, and also `prompts.scoutDomainTemplate`: the same assembly from the domain lens block, with
     the category bullet set to `domain:` plus the DOMAIN token, left unreplaced.
4. Triage: `prompts.triage` is the first fenced block of `triage-prompt.md`, with its input line (the line
   that begins with the spec-path marker and holds the diff-file-list marker) replaced. Design mode:
   `Spec file: <target.path> — read it.` PR mode: `Diff <capturedBase>...<capturedHead>:` newline, the output
   of `git -C <repo> diff --name-status <capturedBase>...<capturedHead>`, newline, the output of the same
   command with `--shortstat`.
5. Dedupe: `prompts.dedupe` is the first fenced block of `dedupe-prompt.md`, unchanged.
6. Seats: `prompts.seats.reproduce`, `.refute` and `.ground`. Take the shared core (the first fenced block
   under the shared-core heading of `judge-seat-prompts.md`). Replace the spec marker (SPEC_FILE_PATH in
   square brackets, followed by the dash and "read the whole spec, not just the cited section") with
   `<target.path> — read the whole spec, not just the cited section` in design mode, or with
   `<inputsText> — read the diff (` plus the diff command in backticks plus `) and the files it touches, not
   just the cited hunk` in PR mode. Replace the seat-procedure marker (SEAT PROCEDURE in square brackets,
   alone on its line) with that seat's fenced block (the seat sections are named reproduce, refute,
   ground). In PR mode, append a blank line, the text of the file's PR-mode-adjustments section, a blank
   line and the same `Captured source: ...` sentence as the scouts.
7. Reporter: `prompts.reporter` is the first fenced block of `reporter-prompt.md`. Render its line
   `independence:` followed by the INDEPENDENCE token to
   `independence: same-family (<family>) — seat-differentiated panel · rung: manual fan-out`, where `<family>` is
   `Claude` for harness `claude`, `Codex` for harness `codex`, and the harness name otherwise, and render the
   sentence that quotes it the same way (the sentence reading "The `independence:` line is" followed by the
   token in backticks, then "exactly as the"). Leave every other occurrence of the token as it is.
   Set `independence` in the args to the same rendered string.
8. Header facts: `mode`, `inputs` (= `inputsText`), `iteration` (the round, as a number), `priorReport` (the
   prior report's full text, `""` on round 1), `punchListed` (`""`), `profile`
   (`not supplied by the caller — infer it from the repository and state it`), `reviewReadiness` (the
   `readinessJson` object, unchanged; if it is missing or malformed use
   `{"coverage":"unknown","provenance":"unknown","basis":""}`), and in PR mode
   `source: {repo, base: capturedBase, head: capturedHead}`. Include the pre-flight's `cycle` object
   when present.
9. Check before writing: no marker named above is left in any prompt (a leftover is a mistake: find the
   block you missed), and no value in the object is a function or anything that JSON cannot hold.
10. Write the object to `[ARGS_PATH]` as indented JSON followed by a newline, creating the directory if
    needed. Never write anywhere else.

### Placeholder tokens

A token is its name wrapped in two opening and two closing curly braces. The prompt files already hold the
tokens they need, and **you leave them in place**: the pipeline fills them at dispatch time in a single
pass, so an inserted value is never re-scanned for later tokens. The tokens, by prompt:

| Prompt | Token names |
|---|---|
| `prompts.scouts.<name>` | PRIOR_REPORT, REVIEW_SECTIONS (design mode) |
| `prompts.scoutDomainTemplate` | DOMAIN, PRIOR_REPORT, REVIEW_SECTIONS |
| `prompts.dedupe` | FINDINGS_JSON, LEDGER_CANDIDATES_JSON |
| `prompts.seats.<seat>` | FINDING_JSON, COVERAGE_DISPOSITIONS and TASK_COVERAGE_DISPOSITIONS (PR mode) |
| `prompts.reporter` | PACKETS_JSON, PROFILE, PRIOR_REPORT, PUNCH_LISTED, UNLANDED, COVERAGE_JSON, COVERAGE_LINE, SEAT_AGREEMENT, MODE, ITERATION, INPUTS (INDEPENDENCE is the one you render, as in step 7) |

`prompts.triage` carries the AMEND_SCOPE token. A function anywhere in the args makes the pipeline unrunnable.

### Late-round stance

A late round has a prior report or is a scoped amendment. Its scouts get the mirror-image stance and the materiality bar, so
that a scout does not re-raise what the prior round settled; round 1 scouts get high recall.

## Output contract

Return the empty JSON object `{}`, nothing else. The engine already knows `[ARGS_PATH]`.

The file at that path is the real deliverable: the pipeline reads `profile`, `priorReport`, `punchListed`,
`prompts`, `config` and `reviewReadiness` back from it.
