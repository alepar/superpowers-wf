# Plan: promotion is computed from declared size, and a review returns a verdict per task (2026-11-16)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence: the task-sizing audit of the kept runs (sw-zj1, wf-reference-workflow, read-only): 14
decompose cohorts, 208 design leaves, 87 merged tasks, on two briefs across Claude Opus, Codex
astra, DeepSeek pro and DeepSeek flash.

User direction (2026-11-16, vision pane): sizing should be more uniform across models; size each
task, and what grows over a limit gets promoted; the scope limit is set per run and extended only
by a person.

Repos: client (super-design definition and prompts), engine only if a typed helper is missing.

## What the audit shows

- **The first decomposition is already uniform.** Every model produced 9 to 14 initial tasks on
  both briefs (one flash run produced 20). Leaves look alike too: a median of 1 to 3 file scopes
  and 5 to 9 acceptance criteria per leaf, and 140 to 400 changed lines per merged task.
- **The spread comes from promotion.** Claude promoted nothing in four runs. Codex proposed one
  promotion per run at most. Flash promoted 3, 10, 19, 21 and 28 tasks in its five runs.
- **Most flash promotions are not judgments at all.** Retained transcripts show the reviewer
  writing "LEAF", passing both tests, and then listing the same id under `promoted`. In one run the
  reviewer called all 13 tasks LEAF and the accepted output promoted all 13. The output asks for a
  list of promoted ids, and a weak model fills the list with every id it reviewed. The check
  accepts it because nothing ties the list to a verdict.
- Leaves per requirement is not a usable yardstick yet: each model writes its own requirement
  inventory, and the counts differ by a factor of two to five on the same brief.

So the scope blow-up on flash is first an output-shape defect, and only second a sizing question.

## A. A review returns one row per task (fixes the contradiction)

A1. `PromoReview` and `LocalPromoReview` return rows, one per child task: `id`, `verdict` (enum
`leaf | promote | split`), `test` (enum `none | size | open-questions | bottleneck`), and a
one-line `reason`. There is no `promoted` list in the output. The engine computes the promoted
set from the rows.

A2. Checks, on typed fields only: every child id appears exactly once; `promote` needs `test`
`size` or `open-questions`; `leaf` needs `test` `none`; `split` needs `bottleneck` and both halves
named. Refusals print the expected ids, as the reference workflow's reviews do. Each check carries
accepting and refusing examples, including the "says leaf, listed as promoted" shape.

## B. Size is declared in countable units, and promotion follows from it

B1. **Every task declares its size** when Decompose writes it, as typed fields: `files` (the paths
it will create or change; it has these already as `owns`), `criteria` (count of acceptance
items), `interfaces` (public symbols, commands or endpoints it adds), and `open_questions` (design
decisions the spec does not answer; a list, usually empty). No hours, points or line guesses.

B2. **The engine computes the verdict the size implies.** With run parameters `leaf-max-files`
(default 8), `leaf-max-criteria` (default 12) and `leaf-max-interfaces` (default 6):
- over any cap, or a non-empty `open_questions`: the task is a promotion candidate;
- under every cap with no open questions: it is a leaf, and it can't be promoted. Descent
  therefore ends by construction, and the special rule against single-child copies is no longer
  the only thing bounding it.
The defaults sit just above what Claude and Codex leaves look like in the audit (the largest
ordinary leaves there have 7 to 12 scopes and 9 to 13 criteria); they are parameters so a run can
change them.

B3. **The reviewer checks the declaration, not the outcome.** Its rows say whether each task's
declared size is honest (a file it will obviously touch is missing; two criteria are one) and
whether an open question is real. A reviewer may correct a declaration, with the reason; the
verdict is then recomputed. It can't promote a task that is under the caps and has no open
question.

B4. **An epic that grows over its own cap gets a design pass of its own.** An epic's size is the
sum of its children's. With `epic-max-files` (default 40): over it, the epic is designed as a
subtree (its own brainstorm and decomposition); under it, its children are designed in the
parent's pass. This replaces "promoted means nested design" with a size rule.

B5. **The scope budget uses the same unit.** The per-run scope limit (checker plan G3) counts
total declared size as well as epics and depth. The person's extension gate shows "declared size
N against a budget of M", the largest epics, and the reason paragraph.

B6. **Estimates are checked against what happened.** After Code, the report lists declared files
against files actually changed, per task, and the ratio per run. The audit's method becomes a
script the report step runs, so the defaults in B2 can be corrected from real runs.

## C. Guidance in the prompts

C1. The decompose prompt's sizing bar gains the countable form: "a leaf usually owns 1 to 3 files
and has 3 to 10 acceptance criteria; declare them", with two worked examples from real runs (one
ordinary leaf, one task that is rightly over the caps).

C2. The promotion prompt loses its `Size test` prose in favour of B2, and keeps the uncertainty
test as "list the open questions".

## Order and size

A first: it is small and removes most of the flash blow-up on its own. Then B1 to B3 and C, then
B4 to B6. About one session. `wf check` covers it: the harvested flash outputs that say "leaf" and
list the id as promoted become refusing examples.

## Done means

- Replaying the kept flash runs' promotion outputs through A is refused wherever the transcript
  verdict and the list disagree.
- A fresh flash design run on the Lanternfall brief ends with a tree whose epic count and depth
  are within the range of the Claude and Codex runs in the audit, without touching the scope gate.
- The report shows declared against actual files per task.

## Two clarifications (2026-11-16, asked by the implementer)

- **B5, the size budget.** Run parameter `scope-files`, default 80 declared files in total. The
  audit's complete trees run from about 30 to 70 (9 to 23 leaves at a median of 3 file scopes), so
  80 lets every observed tree through and stops one that has doubled. It is extended the same way
  as the other limits: the one `ScopeExtension` gate fires when any limit (epics, depth, files) is
  passed, shows all three against their limits, and `extend` takes a number for the limit that
  fired.
- **B4, an epic under the size cap with open questions.** Open questions always buy a design pass.
  So an item gets its own nested design when its summed size is over `epic-max-files` or its
  `open_questions` list is non-empty; otherwise its children are designed in the parent's pass.
  The nested pass exists to answer those questions. One it can't answer from the spec and the
  codebase becomes a question for a person through the existing hold (a blocker bead the person
  owns), and the rest of the tree carries on. There is no separate clarify step.
