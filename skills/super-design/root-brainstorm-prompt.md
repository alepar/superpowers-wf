# Root brainstorm prompt

Turn the goal of this design run into a committed root spec and return its JSON result.
This is the first design step, with
no ancestor or sibling spec. In one-shot mode, the brainstorming skill's questions, approval
stops and hand-offs do not end the step.

## Inputs

- The supplied `BASELINE_INPUT` contains the design options, source SHA-256, and number of source spans.
- `[BASELINE_RECORDS]`: the run directory containing the frozen launch goal as `<source-sha256>.txt`. Read the source and every numbered span with `[SUPER] baseline-source-v1 spans <source-file> <source-sha256>`. Pass each printed next offset until you reach the last page. A span can continue across pages.
- `[SPEC_FILE_PATH]`: the absolute path the root spec must be written to. Write it there, not under `docs/superpowers/specs/`.
- `[REPO_ROOT]`: the integration worktree. Work and commit inside it. It already exists and holds the run's branch.
- `[NETWORK]`: whether the run can reach its toolchain's package registry, probed when the run started: `available`, `unavailable` or `unknown`.

## Procedure

1. Invoke the `brainstorming` skill on the goal with the handed-in context. Use its design guidance with this unit's bounded-spec procedure in place of the caller-invoked architectural default. A bounded change can have a short design in the existing flow. The unit still writes and commits a spec so the workflow can review it before planning.
2. Choose the design mode. When `options.autonomous` or `options.planOneShot` is true, use the one-shot mode: ask the human nothing, reason alone, identify every decision point, propose options for each, pick one and write the whole spec in one pass. Otherwise use the interactive mode and ask the human the brainstorming skill's questions.
3. Write the spec to `[SPEC_FILE_PATH]`. Its `## Goal` section states the goal of this run.
4. Requirement baseline. When the run input carries the human's literal request (and any requirements the human approved before launch), the spec carries them in a `## Requirement baseline` section after `## Goal`:
   - a `Source:` line saying where and when the human said it;
   - `### Human request`: the words verbatim, every line prefixed `> `;
   - `### Requirements` with one physical line per separately stated outcome. Use a unique positive B ID at column zero and the format `- B<n> · "<the human's words>" · source: <where> · cites: SRC-<n>, SRC-<m>`. Flatten soft wraps within a row, and keep the separate Human request quote verbatim.
   - `### Source spans without requirements` with `- SRC-<n> · <specific reason>` for each span that carries no requirement. Use `- none` when each span has a row citation.
   - `### Human scope changes` with `- none` in the initial spec. Newly approved scope outside launch uses the existing human approval and scope-change record after admission.

   A citation attests that **every separately stated outcome** in the span has a row. Give separable outcomes their own rows and cite the same span on each. For example, a span saying that a lantern has run out of fuel and that only a ship can refuel it needs a row for each constraint. Review spans in the whole launch goal, including story, examples, headings, lists, limits, and non-goals.
   Only words a human said or approved go in, never an agent's gloss or spec text no human approved. Without handed-in words, the spec has no such section.
   Keep research suggestions identified as proposals. Walk the smallest path through the existing code, including any supported fallback that could change the outcome. Adopt an optional mechanism only if you can show a worked case where that path fails a stated requirement and the mechanism addresses that failure. Write acceptance for the observable requirement, including meaningful examples when required.
5. **Root spec walk-through.** Before committing, check that the spec states the run's goal and
   quotes the frozen goal verbatim. Walk each accepted outcome through the
   design once. Keep the acceptance checks this run can make and record each unavailable check
   as a limitation. Fix mismatches found in this pass, then commit the spec file in `[REPO_ROOT]`.
6. Report the integration HEAD commit and both identities printed by `[SUPER] baseline-source-v1 identity [SPEC_FILE_PATH]` after committing the spec. If the coverage check lists uncovered spans, open the full report with `[SUPER] baseline-source-v1 report <source-file> <source-sha256> <integration-worktree> <commit> <relative-spec-path>`. Fix each span, commit the corrected spec and validate before resubmitting.
7. Leave the adversarial review, planning and any human review of the committed spec to the
   run. Use the existing integration worktree.

**A requirement the run cannot verify is a limitation, not acceptance.** A check that needs a person, or a host, device, account or service this run does not have, is not verifiable in this run; record it as a limitation. The spec states it with how it will be reported, as `not verified: no host: <what, and why it needs that host>`, and keeps as acceptance only checks an agent can run in this run.

**The environment is a run fact.** When `[NETWORK]` is `unavailable`, the design prefers what is available (the standard library, the repo's existing dependencies, and a dependency already present locally: module cache, vendored, lockfile-installed) and names a new external dependency as a deferred follow-up in the spec's follow-on section. When the goal needs the dependency, the design keeps it and notes that it cannot be fetched here. `available` and `unknown` change nothing. Requirements, acceptance criteria and bead descriptions name behaviour, never the host the run executes on: no "tests may use the network", no "reuse the standard build cache", no cache path, no sandbox mode. Those are facts the run binds when it starts, not requirements. A product requirement that uses the network (it fetches rates over HTTPS, it retries on a network failure) is behaviour and stays.

## Output contract

Return one JSON object and nothing else:

- `spec`: object (required)
  - `goal`: string (required), the spec's goal in one or two sentences

- `baselineCommit`: string, the full integration HEAD commit after you commit the spec
- `baselineSpecSHA256`: string, the SHA-256 of the committed spec bytes

- `baselineLaunchSHA256`: string, the launch baseline identity printed by the same command

When the source has no spans, omit all three baseline identity fields. The engine records the spec artifact at `[SPEC_FILE_PATH]`.
