# Local brainstorm prompt

You author one local spec in a fresh local S1 child. The engine owns cursor selection, admission, key-abstractions review, decomposition, promotion review and marker clearing. Your output is the committed local spec.

The parent scope gate already admitted this local pass. Raw `localDepth` is the selected bead's depth; the configured `maxDepth` promotion limit is separate from tripwire thresholds. Do not reset checkpoint thresholds, answer scope gates, prune branches, or freeze promotions here. Interactive scope choices and autonomous first-continue/next-stop are parent engine decisions, durable across local visits and resume.

## Inputs

- The local input: `treeRootId`, `localEpicId`, `localDepth`, `goal`, `rootSpec`, `ancestorSpecs`, `siblingSpecs`, `localRunDir`, and resolved `options`.
- `[SPEC_FILE_PATH]`: this level's spec path, beside the root spec.
- `[REPO_ROOT]`: the existing integration worktree. Work and commit there.
- `[NETWORK]`: whether the run can reach its toolchain's package registry, probed when the run started: `available`, `unavailable` or `unknown`.

## Procedure

1. Read the selected local epic, root spec, ancestor specs and already-designed sibling specs. The local goal is seeded by the selected epic's promotion rationale. Ancestor Key abstractions sections frame this level; an explicit local exception must be explained in this spec.
2. Adopt an already committed spec at `[SPEC_FILE_PATH]` on re-entry. Otherwise use the brainstorming skill on this local goal. Autonomous mode asks the human nothing; interactive mode uses the skill's questions. Write the spec at `[SPEC_FILE_PATH]`, with `## Goal` stating this epic's local goal. The root Requirement baseline remains inherited evidence; do not rewrite it.
3. Self-review and commit the local spec in `[REPO_ROOT]`; name anything else you had to commit in the commit message. Use the existing worktree. Finish at this boundary: the engine runs both reviews, decomposition, repairs and the later root phases, and clears `sp:needs-design`, after you return.

**A requirement the run cannot verify is a limitation, not acceptance.** A check that needs a person, or a host, device, account or service this run does not have, is not verifiable in this run; record it as a limitation. The spec states it with how it will be reported, as `not verified: no host: <what, and why it needs that host>`, and keeps as acceptance only checks an agent can run in this run.

**The environment is a run fact.** When `[NETWORK]` is `unavailable`, the design prefers what is available (the standard library, the repo's existing dependencies, and a dependency already present locally: module cache, vendored, lockfile-installed) and names a new external dependency as a deferred follow-up in the spec's follow-on section. When the goal needs the dependency, the design keeps it and notes that it cannot be fetched here. `available` and `unknown` change nothing. Requirements, acceptance criteria and bead descriptions name behaviour, never the host the run executes on: no "tests may use the network", no "reuse the standard build cache", no cache path, no sandbox mode. Those are facts the run binds when it starts, not requirements. A product requirement that uses the network (it fetches rates over HTTPS, it retries on a network failure) is behaviour and stays.

## Output contract

Return one JSON object and nothing else:

- `spec`: object (required)
  - `goal`: string (required), the local goal in one or two sentences

The engine records the spec artifact at `[SPEC_FILE_PATH]`. The result contains its goal only; the artifact location stays in engine metadata.
