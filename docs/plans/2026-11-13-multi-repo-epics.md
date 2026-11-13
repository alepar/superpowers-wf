# Fix plan: multi-repo epics: a task names its repo, a run integrates every repo it touches (item 14; also 87, 88, 89) (2026-11-13)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- item 14 (wf-impl, 2026-11-11): tasks spanning the engine and the client escalate at triage because
  base..head is diffed in the wrong repo;
- the workaround in spw-eja: engine beads were driven out of band;
- item 87: out-of-band engine beads look ready to super-code;
- item 88: the task-worktree cut has no hook for the engine link;
- item 89: the design roast thrashed for three rounds on the engine-link step;
- sw-2ku notes: wf-impl task worktrees link the engine through the shared super-workflow checkout.

Repos:
- superpowers-wf client: most of it;
- super-workflow engine: the multi-root preflight only, if one is needed (see A3).

Bases: fork 9ffbb76e and engine 932a60e, or whatever main holds. It builds on:
- the escalation-and-recovery plan (E ownership closure, C successor runs, F preflight facts);
- the findings contract (III build gate).

Merge policy and review scope: as in AGENTS.md. The no-cap ruling stands.

## Principle

A task changes one repo. An epic may span several. Today the repo is an implicit run constant:
`{integrationWorktree}`, `{taskBase}`, the review diff and the merge all assume one. So a
cross-repo epic either fails at triage or gets driven by hand outside the run, and those out-of-band
beads then confuse the run (87).

Make the repo a **typed attribute of every task**, give the run **one integration branch per repo**,
and make **cross-repo consumption a framework-owned link** that always points at this run's
integration tip. A single-repo run is the one-entry case and behaves exactly as today.

## A. The run knows its repos

A1. **Declared, not inferred.**
- The home repo (the one holding the tracker and the epic) commits `.superpowers/repos.toml`:
  - `name`, `path` and `base` for each repo;
  - `links` for each cross-repo consumption: `{consumer, at, producer, subpath}`. For example, the
    client's `go/.engine` → the engine's `docs/proposals/go-api`.
- If the file is absent, the run has one repo, the home repo, and nothing changes.
- The file is the human's: design reads it and never writes it.

A2. **Recorded per run.** run.md gets a `repos:` block (name, path, base, branch, integration
worktree). Successor runs (escalation C1) inherit it.

A3. **Preflight per repo.** The existing checks run in every declared repo:
- the git-authority section (r3 E);
- that `base` exists;
- `build-command` (findings III), set per repo;
- the F1 facts.

In addition:
- each link's producer subpath exists;
- the consumer's link path is either absent or already a link, never a real directory.

If the engine preflight takes a single root today, it takes the list.

## B. Tasks carry their repo

B1. **Decompose types it.**
- Every task result has `repo: <name>`, required when more than one repo is declared and validated
  against the map.
- Ownership closure (escalation E) qualifies paths as `<repo>:<path>`. A consumer in one repo of a
  symbol owned in another gets the edge, as within one repo.
- A task that would change two repos is split. That's a refusal with a reason (29.1), not a
  convention.

B2. **The bead records it** with the label `repo:<name>`. Every bead stays in the home tracker,
under the one epic. No bead is out of band any more, which removes item 87's case.

B3. **Ready means in the tree and in the declared repos.**
- `bd ready` stays scoped to the epic tree.
- A tree bead whose repo isn't declared is refused at the Design → Code exit with its id. It is
  never run in the home repo by default.

## C. Every repo-dependent binding resolves from the task's repo

C1. **One integration branch and worktree per repo.**
- At pre-flight the run creates `super-auto/<slug>` in every declared repo, not only the home one.
- `{integrationWorktree}`, `{taskBase}`, `{taskWorktree}`, the merge lock key, the review diff
  (`base..head`) and the containment check all resolve from the task's `repo`. This fixes item 14's
  wrong-repo diff at its source.
- The records dir and run state stay in the home repo.

C2. **Links point at this run.**
- Every worktree of a consumer repo, integration and task alike, gets each declared link pointing
  at the **producer's integration worktree of this run**: `<producer integration
  worktree>/<subpath>`.
- That link is the per-worktree hook item 88 asked for, and it replaces the fallback through the
  shared checkout. A run never builds against another run's or the human's working copy.
- The link is created in TaskPrepare and in the integration cut. It's an engine-allocated effect,
  not prompt text.

C3. **The integration builds across repos.**
- After a merge in a producer repo, the findings-III build gate runs `build-command` in the
  producer *and* in every consumer that links it, under the same lock.
- A red consumer build resets the producer merge and routes the task to Rebase, with the consumer's
  output bound. That's the same path as a red in its own repo.

C4. **The design never authors framework plumbing (89).**
- Links, worktrees and integration branches are run facts (A1 and C2), bound into the design and
  coverage prompts as given.
- A spec or task that tries to create or repair a link falls under F3a (environment isn't
  acceptance). GraphJudge and the spec roast flag it, and the coverage review counts it as covered
  by the framework, not as a GAP.
- This is the same rule as item 90: coordinator-handled orchestration is not a coverage gap.

## D. Review, roast and Finish see every repo

D1. **Reviews:**
- A task review gets its own repo's diff.
- The final review and the code roast get one diff per repo, labelled, plus the links. That way a
  cross-repo contract (engine API ↔ client use) is reviewed whole.

D2. **The report** has one Gates row and one Changes section per repo. Open issues, the ledger and
Needs your decision stay run-wide.

D3. **The finish menu:**
- One answer covers the run, applied per repo in link order (producers first).
- `merge` merges each repo's integration branch into its base, in that order, and stops at the
  first failure with the remaining repos named.
- `pr` opens one PR per repo, each naming the others.
- `keep` and `discard` apply to all repos.
- The merge stays the human's (I5), and root acceptance (VI) is unchanged.
- A mixed choice (merge one repo, keep another) is `keep` plus doing it by hand. That isn't worth
  menu machinery.

D4. **Cleanup** removes each repo's task worktrees and links. Each consumer's committed link path
(for example `go/.engine` in the base) is left as the repo declares it.

## Tests

- **A single-repo fixture:** behaviour is byte-identical to today, and the existing suites pass
  unchanged.
- **A two-repo fixture** (a producer engine and a consumer client with a link):
  - a producer task and a consumer task with an edge between them;
  - each task's diff is in its own repo;
  - the consumer task worktree's link resolves to the producer integration worktree, never to the
    path in `repos.toml`'s producer checkout;
  - a producer merge that breaks the consumer build is reset and rebased;
  - Finish merges the producer, then the consumer.
- **Refusals:** a task touching two repos, a tree bead with an undeclared repo, and a spec step
  that creates a link.

## Order and size

The order is A, B, C1, C2, then C3, C4 and D.
- C1 and C2 are the bulk: every repo-dependent binding moves from a run constant to a per-task
  lookup.
- About 1.5 sessions.

The dogfood is the payoff: once this lands, an engine and client epic like the escalation plan's
spw-e75 + spw-9m1 pair runs as one epic.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- No repo-dependent binding reads a run constant (grep plus a test over the definition's bindings).
- A two-repo dogfood: wf-impl runs the next engine and client fix plan as one super-auto epic
  across super-workflow and superpowers-wf. There are no out-of-band beads, every review diff is in
  the right repo, the client builds against the run's engine tip, and Finish offers the
  producer-first merge. Main confirms.
