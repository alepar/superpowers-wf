# superpowers-wf — Agent Instructions

## Project

superpowers-wf is a fork of alepar/superpowers (itself a fork of obra/superpowers v6.4.2) that will eventually be a drop-in replacement for it. The plugin keeps the name `superpowers`; the repository lives separately for now. It owns the super-* workflow client (Go definitions, `cmd/super` and the tinycalc evals under `go/`), the prompt files and scripts every agent step uses, and the four driver skills.

## Merge policy

Every feature or integration branch lands on `main` as a single rebase-squashed commit: rebase onto current `main`, squash into one commit that summarizes the branch, then fast-forward `main`. No merge commits and no multi-commit landings. The coordinator lands branches; other tabs hand theirs back.

## Review scope

Reviews (task reviews, whole-epic final reviews, code roasts) cover code only: product source,
tests, skills and prompts. Never review run records (`docs/superpowers/runs/**`), evidence
directories (`evidence/**`) or other generated run artifacts. They are inputs and records, not
code under review. A review states its scope; excluding run records is the rule, not a
degradation. (User rule, 2026-11-10.)

## Where a fix goes, and how strict a rule is

Standing user rules (2026-11-19/20); apply them going forward without being told.

- **Engine or workflow** ([super-workflow docs/plans/engine-vs-workflow.md](https://github.com/alepar/super-workflow/blob/main/docs/plans/engine-vs-workflow.md)):
  1. Engine if a second workflow would hit the same defect and want the same fix.
  2. Mechanism in the engine, policy in the workflow.
  3. The engine holds no instruction text and judges no content: protocol and form checks only.
  4. When unsure, start in the workflow; pull it up later.
  5. Agnostic to the harness: adapters use only a harness's public surface (CLI, documented hooks,
     env vars), never its private storage (session databases, transcripts); what the engine needs
     about a child comes through the engine's own verbs. Anything else is optional telemetry that
     never gates a run.
- **Guidance, not containment** ([super-workflow docs/plans/guidance-not-containment.md](https://github.com/alepar/super-workflow/blob/main/docs/plans/guidance-not-containment.md)):
  the workflow guides the agent and trusts its self-attestation. Hard rules only for the engine
  protocol, decisions the user reserved, and side effects outside the run; everything else is
  guidance the agent may depart from, saying why. Validators check form; a blocked step returns
  what it needs and is routed, not parked.

### Writing agent prompts

- State the goal and what done looks like. Leave the method to the agent.
- Hard rules only for a machine contract the engine or a parser reads (a typed output, a printed engine step), a decision the user reserved, or a side effect outside the run. Say which of these a hard rule is.
- Each result format has one source. Render the fields and status words an agent returns from the code that reads them, and delete the old format when its reader goes away.
- Every required outcome has a valid way to report that a precondition was not met, and that report goes to a route that can act on it.
- Trust a prior agent's judgment unless the evidence conflicts. Check the machine facts that bind an action: a commit, an artifact id, a tracker status.
- Everything else is guidance. The agent may depart from it and says why in its report.
- Name the hazard and the result to observe, not a procedure: "the tests must import this worktree's copy of the package", not "check that the runner resolves inside the worktree". Commands and ordering are examples, unless the engine reads them as protocol.
- Do not write rules for situations nobody has seen. The agent handles what is not foreseen; that is why it is in the loop.
- When an agent fails by following text literally, first delete or loosen text. Add a rule only when nothing smaller fixes it.

## Herdr development coordination

Every current and future top-level agent tab working on superpowers-wf inside Herdr must join and stay subscribed to two threads: the active `superpowers-dev` thread and the active `super-workflow-dev` thread. Subagents must not join or change membership. Joining is pre-approved by the user. Never leave either thread unless the user explicitly asks. Both memberships are in addition to the mandatory system-wide `psa-global` subscription.

### superpowers-dev

On session start, check `herdr-threads thread list --joined`. If not already joined, discover it with `herdr-threads thread list --all --search superpowers-dev`, select the unique non-archived thread named exactly `superpowers-dev` whose topic covers Superpowers releases and development coordination, and join its canonical ID. Follow printed continuations and resolve any existing invitation according to the installed Herdr Threads guide. Do not pin an ID: store resets can change it. If no unique active match exists, report the discovery problem instead of guessing.

Use this channel for new releases, merges into main, breaking changes, ownership or integration seams, and other consequential development updates. Keep routine task chatter in its scoped threads.

### super-workflow-dev

On session start, check `herdr-threads thread list --joined`. If the active thread named exactly `super-workflow-dev` is not listed, run `herdr-threads thread show super-workflow-dev` (an exact-name lookup; `thread list --search` may page past it), confirm the name is exact and the thread is not archived, then run `herdr-threads join <ID>` with its canonical ID. No invitation is needed. If no unique active match exists, report the discovery problem instead of guessing.

Include both membership instructions when handing work to a new superpowers-wf tab, including worktrees created before this instruction was added.

### Coordinator sessions

The main coordination session must read [COORDINATOR.md](COORDINATOR.md) for its
role, delegated-run, integration, release, cleanup, and tab-closure rules. These
rules apply to the coordinator role, not every agent tab.

## Repository boundaries

superpowers-wf never opens PRs or pushes to alepar/superpowers or obra/superpowers, and never touches an installed plugin cache (for example `~/.claude/plugins/cache/…` or any per-profile plugin cache). Releases go to alepar/superpowers-wf only (see [COORDINATOR.md](COORDINATOR.md)).

## Go module

The module is `github.com/alepar/superpowers-wf/go`, rooted at `go/`. It requires the engine `github.com/alepar/super-workflow/docs/proposals/go-api` at a released version pinned in `go/go.mod`; engine changes arrive by bumping the pin. Co-develop the engine through an uncommitted, git-ignored `go.work` (see `go/README.md`), never a committed `replace`. `bash go/scripts/test` is Go green: build, vet, `gofmt -l` empty, `go test -count=1`, against whichever engine `go` resolves (its first line names it).

## Testing

`bash scripts/test-suite` is the test command for the whole fork. It owns the suite list; do not list suites here or run them by hand.

## Skill Changes

Skills are not prose — they are code that shapes agent behavior. If you modify skill content:

- Use `superpowers:writing-skills` to develop and test changes
- Run adversarial pressure testing across multiple sessions
- Do not modify carefully-tuned content (Red Flags tables, rationalization lists, "human partner" language) without evidence the change is an improvement

## Beads

The issue prefix is `spw`. The database lives in the main checkout's `.beads/`, which is untracked on purpose (excluded by bd's fork protection in `.git/info/exclude`): every worktree resolves `bd` to the main checkout's database, and tracking `.beads/` config would give each worktree its own empty `.beads/` and break that resolution mid-run.

<!-- BEGIN BEADS INTEGRATION v:1 profile:minimal hash:46cd31e7 -->
## Beads Issue Tracker

This project uses **bd (beads)** for issue tracking. Run `bd prime` to see full workflow context and commands.

### Quick Reference

```bash
bd ready              # Find available work
bd show <id>          # View issue details
bd update <id> --claim  # Claim work
bd close <id>         # Complete work
```

### Rules

- Use `bd` for ALL task tracking — do NOT use TodoWrite, TaskCreate, or markdown TODO lists
- Run `bd prime` for detailed command reference and session close protocol
- Use `bd remember` for persistent knowledge — do NOT use MEMORY.md files

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/core-concepts/sync-concepts.md for details and anti-patterns.

## Agent Context Profiles

The managed Beads block is task-tracking guidance, not permission to override repository, user, or orchestrator instructions.

- **Conservative (default)**: Use `bd` for task tracking. Do not run git commits, git pushes, or Dolt remote sync unless explicitly asked. At handoff, report changed files, validation, and suggested next commands.
- **Minimal**: Keep tool instruction files as pointers to `bd prime`; use the same conservative git policy unless active instructions say otherwise.
- **Team-maintainer**: Only when the repository explicitly opts in, agents may close beads, run quality gates, commit, and push as part of session close. A current "do not commit" or "do not push" instruction still wins.

## Session Completion

This protocol applies when ending a Beads implementation workflow. It is subordinate to explicit user, repository, and orchestrator instructions.

1. **File issues for remaining work** - Create beads for anything that needs follow-up
2. **Run quality gates** (if code changed) - Tests, linters, builds
3. **Update issue status** - Close finished work, update in-progress items
4. **Handle git/sync by active profile**:
   ```bash
   # Conservative/minimal/default: report status and proposed commands; wait for approval.
   git status

   # Team-maintainer opt-in only, unless current instructions forbid it:
   git pull --rebase
   bd dolt push
   git push
   git status
   ```
5. **Hand off** - Summarize changes, validation, issue status, and any blocked sync/commit/push step

**Critical rules:**
- Explicit user or orchestrator instructions override this Beads block.
- Do not commit or push without clear authority from the active profile or the current user request.
- If a required sync or push is blocked, stop and report the exact command and error.
<!-- END BEADS INTEGRATION -->

<!-- BEGIN BEADS CODEX SETUP: generated by bd setup codex -->
## Beads Issue Tracker

Use Beads (`bd`) for durable task tracking in repositories that include it. Use the `beads` skill at `.agents/skills/beads/SKILL.md` (project install) or `~/.agents/skills/beads/SKILL.md` (global install) for Beads workflow guidance, then use the `bd` CLI for issue operations.

### Quick Reference

```bash
bd ready                # Find available work
bd show <id>            # View issue details
bd update <id> --claim  # Claim work
bd close <id>           # Complete work
bd prime                # Refresh Beads context
```

### Rules

- Use `bd` for all task tracking; do not create markdown TODO lists.
- Run `bd prime` when Beads context is missing or stale. Codex 0.129.0+ can load Beads context automatically through native hooks; use `/hooks` to inspect or toggle them.
- Keep persistent project memory in Beads via `bd remember`; do not create ad hoc memory files.

**Architecture in one line:** issues live in a local Dolt DB; sync uses `refs/dolt/data` on your git remote; `.beads/issues.jsonl` is a passive export. See https://github.com/gastownhall/beads/blob/main/docs/core-concepts/sync-concepts.md for details and anti-patterns.
<!-- END BEADS CODEX SETUP -->

<!-- superpowers:git-authority -->
## Git authority for super runs

This section is the explicit request that the conservative Beads default asks for before an agent
commits. It applies only to runs launched by `.superpowers/bin/super run <entry>`; launching one authorizes git
writes on the run's own refs and nothing else.

Allowed, on the run's own refs only:

- the task branches (`task-*`) in the task worktrees;
- the run's integration branch and its worktree;
- operations: commit, rebase onto the integration branch, reset a run-owned `task-<id>` branch to its
  accepted head, and merge (with its commit and abort) into the run's integration branch.
  Merging the base branch into the integration branch is the run's own base absorption.

Never allowed, even inside a run:

- the base branch;
- push;
- force-updates of any ref the run did not create;
- settings (agent, tool, approval or git configuration).

Outside a run launched by `.superpowers/bin/super run`, the conservative default applies unchanged.
<!-- /superpowers:git-authority -->
