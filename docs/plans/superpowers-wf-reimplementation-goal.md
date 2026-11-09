# Goal: make superpowers-wf own the super-* workflow client

Source: handoff from the `main` coordinator of prj/super-workflow (herdr-threads messages
mnSGbx0JFGMp and mnSGYNIwNoXk). The plan was written by the vision tab (mnSGsSUI9QeG) and
approved by main with notes (mnSGGPZzlSsA). This file is the idea for one autonomous
super-auto run (design roast and code roast both on).

## The human's request (verbatim, stated in the main tab)

> handoff impl to another tab, /super-auto it, fully autonomous both roasts are on
> once the tab is done, ask it to come back to us. we squash-merge and tell e2e to restart e2e runs as planned

Earlier decisions by the human, verbatim:

- "we can maybe fork alepar/superpowers to alepar/superpowers-wf for now, reimplementing everything super-auto depends on"
- "the idea is the fork will be a drop in replacement for the original superpowers eventually, lives separately for now"
- On making the prompts and scripts our own: "yes, in the above fork".

## Repositories

- **superpowers-wf** (this repo): /var/home/alepar/AleCode/superpowers-wf, github
  alepar/superpowers-wf (private). `origin` = superpowers-wf, `upstream` = alepar/superpowers.
  Seeded at 34fd607, byte-identical to the installed 6.4.2-alepar6.8 plugin cache.
- **super-workflow**: /var/home/alepar/AleCode/super-workflow. The Go module currently lives
  at `docs/proposals/go-api/` (module path `superworkflow.example/goapi`). Base for the client
  move: super-workflow `main` @ **b19287b** ("./super packaging: derived run params, entry
  points, install verb (sw-9dr)"), which carries e2e-packaging's parts B/C/D. Local only, not pushed.

## Constraints

- Work only in the fork. Never release to, push to or modify alepar/superpowers, the installed
  Superpowers plugin, or the global profiles.
- In super-workflow, do not edit `main`. The client move's deletion side (removing the client
  from super-workflow) is a separate branch there, `wf-impl/remove-client`, cut from b19287b.
  Both repos stay green: super-workflow builds and tests without the client, and
  superpowers-wf builds and tests with it, importing the engine through a local `replace`.
- No pushes and no merges to `main` in either repo. The main coordinator lands both branches,
  one rebase-squashed commit per landing.
- Engine module: renamed off `superworkflow.example/goapi`, consumed from superpowers-wf
  through a local `replace` pointing at the super-workflow checkout (decision (b)). Revisit
  only when superpowers-wf must build without that checkout.

## Split

- super-workflow keeps the generic engine (wf, wftest, the adapters, cmd/workflow), the vision,
  and the engine specs (WORKFLOW_SUBAGENT_DRIVER, the API proposal), plus engine-only examples
  and tests.
- superpowers-wf owns the client definitions (superauto package, cmd/super, the tinycalc evals)
  plus the skills tree.

Why: definitions and prompts/scripts are co-versioned. A definition names prompt files, prompt
sections and script argv/exit codes. Across two repos every prompt change is a coordinated
two-repo commit, and skew shows up as e2e failures. Once they share a repo, skillsRoot defaults
to the binary's own source checkout (recorded at build time) and stays overridable: "the binary
is the version", with no mirror.

## Steps (all inside this one run)

1. **Fork hygiene (small).**
   - Rewrite AGENTS.md, the release/fork rules, the README and the plugin manifests for
     alepar/superpowers-wf. Nothing may reference releasing to alepar/superpowers or the
     installed plugin.
   - Add the merge policy to AGENTS.md: every feature or integration branch lands on `main` as
     a single rebase-squashed commit (same policy as super-workflow's AGENTS.md §Merge policy).
   - AGENTS.md carries the `super-workflow-dev` herdr-threads membership rule (as in
     super-workflow's AGENTS.md §Herdr coordination), since tabs in prj/super-workflow work here.
   - Beads tracker: `bd init` has been run (prefix `spw`); its tracked integration files are
     committed on the run branch. Decide whether `.beads/` config files are tracked (bd's fork
     protection currently excludes `.beads/` via the local `.git/info/exclude`).
2. **Move the client (mechanical, ~0.5-1 session).**
   - superauto/, cmd/super, evals/ → `superpowers-wf/go/`, importing the engine.
   - super-workflow keeps cmd/workflow plus engine-only examples/tests (on `wf-impl/remove-client`).
   - skillsRoot defaults to the binary's own source checkout (recorded at build), overridable.
   - Gap D: `./super install` must add `.worktrees/` to the target repo's `.gitignore`.
   - Green in both repos.
3. **Own the procedures (the real work, ~1.5-2 sessions).** Today 16 agent states run inline
   PromptText because their procedure lives only in SKILL.md prose (superauto.go
   `inlinePromptStates`): Decompose, Descend, CoverageCanon/Union/Apply, Fix, BeadsFiled,
   SweepFix, ConflictAgent, task Rebase; super-code Sweep/FinalRev; three roast fallbacks;
   RootBrainstorm, which delegates to the brainstorming skill. Each becomes an owned prompt file,
   extracted from the SKILL.md procedure and stripped of coordinator duties the engine now owns.
   Also inline the 21 prompt→SKILL.md/§ cross-references across 7 prompt files. brainstorming
   stays a skill dependency, owned as-is, for RootBrainstorm.
   - Gap A: standalone superroast `mode=pr` has no super-code ledger, so its dispatch-text input
     is bad and readiness reads `unavailable` every round. Fix it here.
4. **Driver-thin SKILL.md (~0.5 session).**
   - The four SKILL.md files (super-auto, super-code, super-design, super-roast; 2628 lines of
     coordinator prose) become ~60-line driver skills: when to use, the `./super run` line per
     entry, follow `next`, resume.
   - e2e-packaging's interim templates (super-workflow `docs/proposals/go-api/cmd/super/skills/`)
     become these files, and `./super install` copies them from the fork's `skills/` instead of
     embedding them.
   - Gap C: the project super-* skill descriptions nearly duplicate the plugin's
     `superpowers:super-*` descriptions. Make them distinct.
   - Skills the definitions now subsume (finishing-a-development-branch's verify/menu inside
     Finish, upstream-feedback's analyst prompt) stay as plain skills for drop-in parity. Their
     prompts are owned, untouched unless step 3 needs them.
   - Other Superpowers skills (tdd, debugging, ...) are left as-is.
5. **Phase-2 gate (after landing, not in this run):** e2e phase 2 (autonomous super-auto, both
   roasts) runs against the fork tip with skillsRoot defaulted.

## Step-3 extraction rules (decided by the vision tab; part of the spec, not re-litigated)

- R1. A prompt file owns everything one step's agent must know and do: its inputs (by path or
  bound value), its procedure and its output contract. It never refers to a SKILL.md or a §
  section; copy in the text it needs.
- R2. Engine-owned, so removed from prompts: sequencing and choosing the next step; counters,
  caps and retries; gates and asking the human; run.md phase and counter writes; creating
  worktrees; merges the engine performs; dispatching other agents; routing on verdicts. A prompt
  states its output; the engine routes.
- R3. The output contract is the step's declared Go result type. The prompt names its fields and
  its exact enum vocabulary, nothing more.
- R4. Judgment stays in prompts. Deterministic checks the prose asks an agent to perform become
  scripts or Go computes, not instructions.
- R5. RootBrainstorm keeps invoking the brainstorming skill (owned copy in the fork),
  non-interactive (Mode B) when autonomous.
- R6. Preserve 6.8 semantics. Every deviation goes in a change log with its reason. Where 6.8
  prose is ambiguous or contradicts the Go definition, the definition wins, and the gap is
  reported to the main coordinator (who relays to vision); never invent behaviour silently.
- R7. Done means `inlinePromptStates` is empty, or names only engine-mechanical steps, each with
  a reason. A lint test fails on any SKILL.md or § reference inside a prompt file.

## Main's notes that still apply

- Phase-1 e2e findings target the engine plus the unmodified 6.8 prompts; main triages them and
  restarts e2e after this landing.
- Landing: main lands both repos, one rebase-squashed commit per landing.

## Done when

- superpowers-wf branch: fork hygiene, bd tracker, the Go client under `go/` building and
  testing green against the engine via local replace, owned prompt files for every formerly
  inline state (R7 lint passing), gaps A/C/D fixed, driver-thin SKILL.md files installed by
  `./super install` from `skills/`.
- super-workflow branch `wf-impl/remove-client` (from b19287b): the client removed, engine
  module renamed, engine builds and tests green.
- A run report with its verdict, sweep results and open escalations, reported back to the main
  coordinator.
