# Today's Key abstractions stage: how it works and how much it contributes to over-building

This note is built from local files only: the workflow fork at `superpowers-wf` (commit
`ee4efd5b`), the baseline run `r1-sol-baseline` (which ran fork `68314bd3`) and its root-cause
report. Paths are relative to the fork unless they start with `runs/` (the eval repository) or
`.scratch/` (this repository). It is a local-evidence note, not a web-research dossier, so it
carries file references instead of numbered citations.

## Where it sits

The root design graph runs `RootBrainstorm → KeyAbs → Decompose → coverage rounds → design roast`
(`go/superauto/design.go:1591`, `:1632`). The brainstorm child writes and commits the spec. KeyAbs
runs next as one read-only agent on the strong tier, in a fresh context, with up to two attempts
(`design.go:910`, `:1600–1610`). The same prompt runs again for every nested ("local") spec as
`LocalKeyAbs` (`go/superauto/design_local.go:215`, `:288`). So the stage runs once per spec in the
design tree, not once per run.

It was added on 2026-10-11 to fix a specific under-structuring failure: a CLI gained a second and
third harness integration, callers branched on harness-name strings in about 15 places, and a later
adapter trait did not stop the branches growing to 18 across 11 files
(`skills/super-design/MAINTENANCE.md`, "Key abstractions step"). The prior research that led to it
had recommended "Do not add a new super-auto stage or design pass" and to measure first
(`docs/superpowers/research/2026-10-07-oop-design/report.md`, executive summary); the step was
placed inside super-design as a compromise.

## What it is given

Four bindings (`design.go:1600–1603`): the committed spec; a one-page "design distillate"
(`skills/super-design/design-distillate.md`); the repository root; and the Key abstractions sections
already committed in the tree (none at the root). The prompt is
`skills/super-design/key-abstractions-prompt.md` (133 lines).

## What it must produce

A `## Key abstractions` text section. For each new abstraction: name, kind (interface, trait,
class, enum, module), and six bullets (Owns, Hides, Must not, Relationships, Lifecycle, Errors);
one line per extended abstraction; a `Variation:` line; a `Walk-through:` line covering the main
use case and "a likely future change"; exceptions the spec forces; and a `Digest:` block with one
line per added abstraction. Method signatures are forbidden ("Name responsibilities, not parameter
lists or return types"). A change that needs nothing new answers with the one-liner
`No new abstractions; extends <types>.`

## How it is validated

One check: the answer must start with the heading `## Key abstractions` (`design.go:1605–1610`).
The engine then inserts the section into the spec, commits it and files the root epic
(`design.go:1624–1632`). Nothing checks the content. The one-liner passes the check, so "no new
abstractions" is a structurally valid output today. There is a hand-run eval
(`tests/super-design/key-abstractions-eval/`, 15 runs on a synthetic CLI) whose case (b) checks that
a one-flag change yields the one-liner; it passed 3 of 3 on an Opus designer. The eval never ran on
a real project, and the maintenance note records that the brainstorm baseline already named the
abstraction in 3 of 3 runs, so the eval "does not show the step catching an abstraction a
brainstorm missed". One of three runs on case (a) over-abstracted.

## How its output is consumed

1. **Decomposition.** The decompose prompt treats the section as a standard: "Each abstraction the
   spec's `## Key abstractions` section adds gets one owner bead", built first as a small
   seam-contract-shaped task that blocks its consumers; the owner's acceptance includes a
   responsibility comment on the type (`skills/super-design/decompose-prompt.md:136`).
2. **Every task brief.** The `Digest:` lines are copied into the root epic's `## Global
   Constraints`, which the planner and the implementer and task-reviewer briefs carry verbatim
   (`decompose-prompt.md:138–144`; `skills/super-code/planner-prompt.md:38,104`;
   `task-reviewer-prompt.md:85,94`).
3. **Promotion review.** The reviewer checks "Owned abstractions: every abstraction the spec's
   `## Key abstractions` section adds ... is created by exactly one child"
   (`skills/super-design/promotion-reviewer-prompt.md:98–100`). A missing owner bead is a finding.
4. **Coverage.** The coverage canon turns the baseline rows, the goal "and the rest of the root
   spec" into numbered requirements (`skills/super-design/coverage-canon-prompt.md:14`). The Key
   abstractions section is part of the spec by then, so each abstraction can become a requirement
   that coverage reviewers demand a task for.
5. **Design roast, design fix and amend.** The roast reviews the spec with the section in it; a fix
   that touches the section is committed first (`design-fix-prompt.md:36`); amend mode re-syncs
   the digest (`skills/super-auto/resume.md:79`).
6. **Code roast.** The fork's recommendation list records "the spec path as stated intent for PR
   roasts" as done through this step (`TODO-OOP-RECOMMENDATIONS.md`, item 2), and PR scouts judge
   changes against "the spec or the change's stated intent" (`skills/super-roast/scout-prompts-pr.md:531`).
   The binding that hands the spec to the code roast was not traced in the Go definition for this note.

## What happened in the baseline run

The stage took 81 seconds and about 348k total tokens (289k of them cached input, 2.8k output)
in `runs/r1-sol-baseline/codex-home/sessions/2026/11/22/rollout-2026-11-22T01-55-15-*.jsonl`.
It returned 27 lines (target-repo commit `7cd36d5`): one new abstraction, "Test reliability
policy — new module of plain JavaScript helpers", four extended entries, and one digest line. The
spec had proposed that policy inline in the engine document (spec line 83, per the root-cause
report §3). The designer justified the module under its own restraint rule: "Live versus fallback
report rendering already provides the two consumers that justify sharing the policy calculation."

The root-cause report (`.scratch/sol-baseline-rca/REPORT.md`) places the stage third in the causal
chain, not first. RootBrainstorm had already expanded the mechanism; "KeyAbs chose the module;
Decompose made both the module and the evidence pair deliverables"; coverage then recorded "a shared
schema-aware policy" as requirement R34; the supervisor counted +122 policy source lines and +216
focused test lines. The report's ranked cause 1 is "Authority broadened as context moved
downstream": each stage could cite the previous one. Its table notes that the obligation fork
`ee4efd5b` left KeyAbs unchanged and moved the control to decomposition admission.

## Assessment: how much does the stage contribute to over-building

It is one of three amplifiers, and the cheapest of them to remove. The module choice itself was
arguable (two real consumers existed); the cost came from what the pipeline does with any name the
stage emits. Specific features of the prompt and its consumers that invite extra structure:

| Feature | Where | Why it pushes toward more structure |
|---|---|---|
| The task is framed as finding abstractions | prompt line 25: "decide which abstractions the design needs and what each one owns" | The stage's reason to exist is to name something. Restraint is question 9 of 9. |
| A named pattern catalogue is required reading | distillate "Problem → pattern" table (Adapter, Facade, Decorator, Command, State, Composite, Observer) and "Name what you use" | Supplies a vocabulary of structures to reach for. The distillate itself warns "Heavy, specific design guidance fails the other way". |
| The future-change walk-through | question 8: "walk one likely future change. It should touch one new type and one registration ... If it touches many callers, revise" | Asks the designer to invent a future change and then revise the design until that hypothetical is cheap. This is speculative generality by instruction. |
| Variation "now or in the spec's plans" | question 4 | Admits planned, not only present, variation. |
| A detectable smell is treated as a mandate | question 1: "Callers that branch on a kind, type or name signal a missing abstraction" | Correct for the motivating case; in other repositories it converts any conditional into a candidate. |
| Rich output only when something new is added | "Extended entries appear only beside at least one new abstraction" | A designer with useful things to say about existing types can only say them in full if it also adds one. |
| No admission test tied to a requirement | whole prompt | Question 9 asks for "the variation it absorbs"; it does not ask which accepted requirement fails without the abstraction. Two consumers satisfied it in the baseline run. |
| Every added name becomes a blocking task | decompose-prompt.md:136 | A code-organisation choice becomes an owner bead, an ordering edge, an acceptance criterion and a review check. |
| The section enters the requirement list | coverage-canon-prompt.md:14 | "The rest of the spec" includes the section, so a design choice is renumbered as a requirement (R34 in the run). |
| The digest is a global constraint | decompose-prompt.md:138 | Every implementer and reviewer reads the abstraction as a standing rule. |
| The stage runs at every level | design_local.go:288 | Each nested spec gets another opportunity to add names. |

Features that do **not** push toward over-building: the validator accepts the one-liner; there is
no required count; the "Proportional" rule and question 9 exist; signatures are forbidden, so the
stage cannot over-specify parameter lists.

Two things the current stage does not do, which matter for the redesign: it produces no interface
that parallel tasks can compile against (signatures are deferred to seam-contract beads and task
briefs), and it produces no test that proves a seam. Its output is prose about ownership, which the
later stages can enforce only by reading and judging.
