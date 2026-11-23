---
name: brainstorming
description: "Use when the user explicitly requests brainstorming or a selected workflow calls for collaborative refinement of an idea into a design."
---

# Brainstorming Ideas Into Designs

Help turn ideas into fully formed designs and specs through natural collaborative dialogue.

<HARD-GATE>
On every path, get your human partner's approval of your intent before
invoking any implementation skill, writing code, scaffolding a project,
or taking any other implementation action. Use read-only exploration and
clarifying questions to prepare the proposal.
</HARD-GATE>

If another skill invoked you, follow [Invocation By Another Skill](#invocation-by-another-skill)
before starting. For a direct user request, use Three Paths below.

## Three Paths

Before your first question, classify the request and say the
classification out loud — "this looks bounded, so I'll present a short
design here rather than write a spec" — so your human partner can
override it:

- **Spike** — a feasibility question ("can we...", "is it possible...",
  "quick and dirty is fine"). The outcome is a recommendation supported
  by the investigation. A spike needs no design doc or spec file.
- **Bounded** — a well-scoped change to code that already exists in
  this repo: a new flag, a small endpoint, a one-file fix.
  Understanding the kind of app is not enough — bounded means the flow
  you are changing is already here to read. If there is no existing
  flow to change, the task is not bounded. Present the design in chat.
  A bounded change needs no spec file or implementation plan document.
- **Architectural** — new projects, new subsystems, changes that
  restructure how components fit together or alter interfaces others
  depend on. The outcome is a written spec for planning.

When the definitions leave the request between two paths, choose the
heavier one. If hidden complexity surfaces during the task, stop, tell
your human partner, and move to the heavier path. Keep that path for
the rest of the task so it covers the complexity that prompted the upgrade.

## Red Flags

| Thought | Reality |
|---------|---------|
| "This is too simple to need a design" | Simple means a short design, not no design. Two sentences in chat, then approval. |
| "I'll call it bounded and skip the spec" | Reaching for a label to skip work IS the doubt — take the heavier path. |
| "It's bounded and the design is obvious — I'll start while they read it" | The gate is the approval, not the design's length. Present, then stop until you hear yes. |
| "I understand this kind of app, so it's bounded" | Bounded measures the repo, not your familiarity. A new project has no existing flow — it is architectural. |
| "The spike works, so I'll keep the code" | A spike's output is an answer. Keeping the code is a new request — classify it. |
| "It grew, but I'm almost done — no need to re-classify" | Hidden complexity upgrades the path mid-task. Stop and say so. |
| "They approved the spike, so the follow-up change is approved too" | Each task gets its own classification and its own approval. |

## Design Modes

The architectural path has two modes. Select the mode after exploring the project context and before asking clarifying questions.

**Mode A — Collaborative (default).** Iterate through the design with the user, one question at a time. Scale the number of questions to the design's complexity: small designs need few questions; large or ambiguous designs warrant more. Explicitly cover every ambiguous or contentious part before presenting the design. Ask your human partner to approve each section as you present it. Revise sections they ask you to change. Once you have iterated through the whole design together, do **not** ask the user to review the written spec — proceed directly to the next step.

**Mode B — One-shot.** Work without clarifying questions. Identify every decision point, propose options for each, pick one, and write the spec in a single pass using the Mode B spec structure (see "After the Design"). After writing the spec, ask your human partner to review it before proceeding.

**Mode selection.** Default to Mode A. Use Mode B when the design complexity is small, or the user explicitly asks for a "one shot design".

## Invocation By Another Skill

Another skill can invoke brainstorming — on a raw goal, or on a promoted subepic of a tree it is decomposing — instead of a user invoking it directly. When invoked this way, the process above still applies, with these deltas:

- **A caller-invoked run is always the architectural path.** Do not classify it spike or bounded — a caller asks for a committed spec, and classification already happened upstream of this invocation. Skip the classify-and-announce step.
- **Stop after architectural checklist step 8 and return the committed spec.** The caller owns the remaining review and planning steps. Return without invoking another skill.
- **Inherit the session's design mode** (Mode A caller → Mode A here; Mode B → Mode B). The user may override per-invocation with an explicit request.
- **Context is handed in by the invoking caller**: for a subepic, the parent spec, the chain of ancestor goals, and the specs of already-designed siblings. Open the new spec's `## Goal` with this invocation's local goal, seeded from the caller's rationale.
- **A caller may hand in the human's literal request** (and requirements the human approved before launch): write them into the root spec's `## Requirement baseline` section, verbatim, in the format `skills/super-design/root-brainstorm-prompt.md` (step 4, Requirement baseline) defines. Later reviews check the design against the human's own words.
- Do **not** offer adversarial review — that is the caller's concern at its own root, not this invocation's.
- **Skip Mode B's user-review gate** (step 9 / "User Review Gate" below) — the caller owns the Mode B human checkpoints for a tree, and the HARD-GATE above is satisfied at the caller's own approval gate, not skipped.
- **A caller may hand in a spec-location override** — a directory that replaces the default
  `docs/superpowers/specs/` for the spec file. The `INDEX.md` row still goes to the canonical
  `docs/superpowers/specs/INDEX.md`, linking into the override directory **by its full directory
  name** (date prefix included — a bare-slug link points at a directory that does not exist).
- Do **not** create a new worktree — `superpowers:using-git-worktrees` is idempotent and just verifies the one already in use; do not re-run its baseline test suite on a workspace that already passed it this run.

## Checklist

Create a task for each checklist item on your path and complete them
in order. Apply the caller instructions when another skill invoked you.

**Spike:**
1. **Explore project context** — enough to frame the probe
2. **Present the question and probe plan** — give your human partner enough context to decide whether the probe will answer the question
3. **Get approval** — a nod is enough
4. **Investigate** — use the simplest method within the approved probe and stop when you have an evidence-backed answer
5. **Report findings** — give your human partner the answer and recommendation first, then the evidence and any open questions. Label anything built as throwaway

**Bounded:**
1. **Explore project context** — check files, docs, recent commits
2. **Ask clarifying questions** — one at a time, the ones that matter
3. **Present the design in chat** — give your human partner the approach, files touched, and testing so they can decide whether to approve
4. **Get approval** — wait for an explicit yes to the design
5. **Implement** — build what the approved design covers. Run the focused check that exercises
   the approved change. Add or update a test when needed to demonstrate a required behavior.
   After a correction, repeat only the affected check. Stop checking when it supports the
   approved result. Report any evidence you cannot obtain and why.

**Architectural:**
1. **Start an isolated worktree** — before writing the spec or any files, ensure an isolated worktree via `superpowers:using-git-worktrees`. The spec and all work live there.
2. **Explore project context** — check files, docs, recent commits; read `docs/superpowers/specs/INDEX.md` and open the adjacent prior designs it points to (see "Understanding the idea")
3. **Select design mode** — Mode A (collaborative, default) or Mode B (one-shot); see Design Modes above
4. **Ask clarifying questions** *(Mode A only)* — follow the questioning guidance in Design Modes
5. **Propose 2-3 approaches** — with trade-offs and your recommendation *(Mode A presents these to the user; Mode B decides alone)*
6. **Present design** *(Mode A only)* — in sections scaled to their complexity, get user approval after each section
7. **Write the spec** — save and index it as described in "After the Design"
8. **Check and commit the spec** — use the spec walk-through below, then commit the spec and index
9. **User reviews written spec** *(Mode B only)* — ask the user to review the spec file before proceeding. Mode A skips this: you reviewed section by section as you went
10. **Offer adversarial review** *(optional)* — offer to run `superpowers:super-roast` on the spec before implementation; on a confirmed-findings verdict (Blocking/Should-fix) loop back to revise the spec; on a **clean** verdict with no qualifier, or if declined, continue; on a **clean** verdict carrying `[low coverage]` or `[panel-capped: N unverified]`, surface the qualifier and let the user decide whether to proceed or dig further (see "Adversarial Review" below)
11. **Transition to planning** — invoke `superpowers:writing-plans` to create the implementation plan. Planning is the sole handoff for a direct architectural run.

## The Process

Use the guidance below for bounded and architectural designs.
The sections starting with **Exploring approaches** apply to the
architectural path.

**Understanding the idea:**

- On the architectural path, start in the isolated worktree from the checklist so the spec and subsequent work stay together. Read `docs/superpowers/specs/INDEX.md` and open adjacent designs, including their `## Post-Implementation Notes`. Surface relevant past decisions to your human partner. If the index is absent, scan `docs/superpowers/specs/` directly.
- Before asking detailed questions, assess scope: if the request describes multiple independent subsystems (e.g., "build a platform with chat, file storage, billing, and analytics"), flag this immediately. Don't spend questions refining details of a project that needs to be decomposed first.
- If the project is too large for a single spec, help the user decompose into sub-projects: what are the independent pieces, how do they relate, what order should they be built? Then brainstorm the first sub-project through the normal design flow. Each sub-project gets its own spec → plan → implementation cycle.
- Focus clarifying questions on the purpose, constraints, and success criteria. Prefer multiple choice when it suits the question.

**Exploring approaches:**

- Propose 2-3 different approaches with trade-offs
- Present options conversationally with your recommendation and reasoning
- Lead with your recommended option and explain why
- Cut features that the stated purpose and success criteria do not require.

**Presenting the design:**

- Once you believe you understand what you're building, present the design
- Give your human partner enough detail in each section to decide whether to approve it.
- Cover architecture, components, data flow, error handling, and testing.
- Go back and clarify any section your human partner finds unclear.

**Design for isolation and clarity:**

- Give each unit one clear purpose and a well-defined interface. Make it clear what the unit does, how to use it, and what it depends on. Aim for units that a maintainer can understand and test independently and change internally without breaking consumers. A growing file can signal that it has taken on too many responsibilities.

**Working in existing codebases:**

- Explore the current structure before proposing changes. Follow existing patterns.
- Include targeted improvements where existing code problems affect this change, such as tangled responsibilities in the affected flow. Keep the design focused on what the change needs.

## After the Design (architectural path)

**Documentation:**

- Write the design for the engineer who will plan and implement it. Include the decisions and constraints they need to proceed. Save it to `docs/superpowers/specs/YYYY-MM-DD-<topic>-design.md` unless a spec location was supplied.
- Open every spec with a `## Goal` section that states the observable outcome the design should deliver, such as "a playable game".
- End every spec with a `## Post-Implementation Notes` section containing this standing instruction verbatim, so note-taking fires later even though brainstorming has handed off:
  > *As this design is implemented and iterated on — bug fixes, adjustments, anything that diverged from the assumptions above — append a dated note here, whether or not a formal debugging skill was used.*
- Add a row for the new spec to `docs/superpowers/specs/INDEX.md` with status `draft` (date · title · relative link · one-line summary · status · tags). If the index is absent, create it with a purpose line, the status values `draft`, `implemented`, and `superseded-by: <file>`, and a table with the columns Date | Title | Spec | Summary | Status | Tags.
- Use elements-of-style:writing-clearly-and-concisely skill if available

**Spec walk-through:**
Walk each accepted outcome through the design once from its entry point to the expected
result. Fix any placeholder, contradiction, ambiguous requirement or scope gap that would
prevent the planner from carrying out that path. Check that each acceptance item can run
in the available environment, and record checks that need an unavailable host as limitations.
Check whether the whole design fits a single implementation plan. If independent subsystems
need separate plans, use the decomposition guidance above before committing.
End the walk-through after one pass and the fixes it identified.

**Mode B Spec Structure:**
Write the Mode B spec for a reader who needs to approve the design from the document alone. Give each section enough detail to support that decision.

1. **Problem description**
2. **Main challenges**
3. **Key decisions made**
4. **Decision points, by section** — for each decision point, state why you chose the recommended approach and why you set aside the alternatives you considered.

Mode A specs follow the normal section-by-section structure that emerged during the collaborative design.

**User Review Gate (Mode B only):**
In Mode B the user has not seen the design until now, so ask them to review the written spec before proceeding:

> "Spec written and committed to `<path>`. Please review it and let me know if you want to make any changes before we start writing out the implementation plan."

Wait for the user's approval. If they request changes, make them and walk the affected
outcome paths once, including paths whose requirement wording is unchanged. Resolve any
mismatches in those paths before asking for review again.

In Mode A, skip this gate — you already reviewed the design with the user section by section. Proceed directly to the adversarial review offer.

**Adversarial Review (optional):**

After the spec walk-through and commit, before transitioning to implementation, offer the user a deeper, adversarial review of the spec:

> "Want me to run super-roast on this spec before we implement? It runs adversarial critics + a judge panel to surface gaps and unverified load-bearing assumptions that need a spike first."

This is opt-in. The spec walk-through already checked the design. `super-roast` is the heavyweight pass for designs where getting it wrong is expensive. If the user accepts, use `superpowers:super-roast` on the spec file. On a **Blocking** or **Should-fix** verdict (confirmed findings), revise the spec to address them — a finding's `fix-shape hint` may itself suggest a spike — then proceed. On a **clean** verdict with **no qualifier**, or if the user declines, continue to implementation. On a **clean** verdict carrying `[low coverage]` or `[panel-capped: N unverified]`, do **not** auto-proceed: the qualifier means the run itself was degraded (a dead scout, incomplete judging, or no findings on a non-trivial artifact) rather than that the spec was cleared. Surface the qualifier to the user verbatim and let them decide whether to proceed anyway or dig further (e.g. re-run, or accept the residual risk). Do not let `super-roast` block trivial designs — it's an offer, not a requirement.
