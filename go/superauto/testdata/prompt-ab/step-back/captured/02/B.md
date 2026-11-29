# Step-Back Prompt Template

Use this template for the step-back pass of a roast fix loop: after a roast round's report is read
and before any fix work for that round starts. It asks one question: would a higher-level
correction of the design or approach dissolve findings that local fixes keep failing to close?
Use a fresh context with an agent independent of the fixes.

Two loops dispatch it, with different artifacts; everything else is identical:

| Caller | `code` | `.worktrees/super-auto/idea-lanternfall-a-five-minute-space/docs/superpowers/specs/idea-lanternfall-a-five-minute-space/idea-lanternfall-a-five-minute-space-design.md, branch super-auto/idea-lanternfall-a-five-minute-space against base main (review with git diff main...) and epic ev7d0d07-m9q` |
|---|---|---|
| `super-design` design roast loop | `design` | the root spec path, every subepic spec path, and the task-tree dump (`bd list --label sp:<root-epic-id> --json --status all`, or the no-beads task tables) |
| `super-auto` phase-5 fix loop | `code` | the root spec path, the integration branch and base (`<branch>@<sha>` vs `<base>@<sha>`, reviewed with `git diff <base>...<branch>`), and the epic id |

Both modes also fill `records/findings-ledger-code.md` (the absolute path of the loop's findings ledger as rebuilt in
this round's Step 1: code `<run-dir>/findings-ledger.md`, design `<artifact-dir>/findings-ledger-design.md`)
and `records/keys-3.txt` (the absolute path of the round's finding list: one `<id> <key>` line per
confirmed finding of this round, the id `r<round>.<n>`).

When attributing a defect to a fix, name the landed commit and the behavior it
changed. An untouched call or a move with the same behavior predates the fix.

The caller renders the step-back record from the returned JSON and saves it beside the round's roast
report, named after it with `-step-back` appended (`…-roast-design-2.md` →
`…-roast-design-2-step-back.md`), and records one
line per round in its run-state file, keyed by loop (`stepBackDesign` in `design` mode, `stepBackCode`
in `code` mode, since the two loops number their rounds independently). It writes the line when it
has chosen the round's branch (its Step 1 branch item), in the same write as that branch's own
records (on a taken redesign: the `redesignCycles-<loop>` counter and the `redesign-<loop>-<K>`
record), never when the output is saved or checked:

```
stepBack<Design|Code>-round-<N>: local — <why no higher-level correction fits>
stepBack<Design|Code>-round-<N>: redesign — <applied | parked | declined>: <decision changed> → <replacement> (dissolves <K>)
```

`<N>` is the roast round number. The caller also writes the `local — gate not computable: <reason>`,
`redesign — forced: step-back record rejected: <reject lines>` and `local — redesign declined by human`
forms itself (the `local` forms where it decides them and the forced form from its branch item).
The code fix loop reads the result's `clusters` when grouping in-scope work into tasks carrying
their `rule:`. `applied` = the redesign cycle was started,
written with its record (an aborted cycle's line stays `applied`; its record says `aborted — …`);
`parked` = the redesign is not carried out this round and is surfaced at the loop exit: outside the
root goal/non-goals in an autonomous run, redesign budget spent, or the budget-spent thrash exit
(the park text or the exit summary says which); `declined` = the human chose local.

```
Task tool (general-purpose):
  description: "step-back review: idea-lanternfall-a-five-minute-space-design round 3"
  prompt: |
    You are reviewing a code fix loop from one level up. An adversarial roast has reviewed this
    artifact 3 time(s); after each round, the confirmed findings get fixed one by one. Local
    fixes can keep a flawed decision alive: the same weakness resurfaces in a new place each
    round, or several findings are really one decision's consequences. Your question: would a
    higher-level correction of the design or approach dissolve the need to keep fixing locally?
    You did not write this artifact or any of its fixes.

    You are read-only. Read the files named below and use read-only commands (`git diff`,
    `git log`, `git show`, `bd show`, `bd list`) as needed. Edit nothing, create no beads or
    tasks, run no tests. Your output is a recommendation the caller acts on.

    ## This round
    This round is: forced step-back round

    On an ordinary round your decision is a recommendation, and `local` is a normal answer.

    ### Forced step-back method

    Use this method when the round is marked forced. Start with the simplest design in which
    the finding or cluster behind the step-back, and earlier findings of its kind, could not
    occur. Record that design in `target` and say what it gives up. Use the ledger or the
    cross-check conflict to identify the finding or cluster. Consider feasibility after
    describing the target.

    Trace the finding through the components that cause it, one cause per step with its
    location. List the design rules that stand between the current design and the target.
    For each rule, cite where it is stated, who relies on it, and what would break if it
    changed. The burden of proof is on keeping the current design. Check how sibling paths
    handle the same situation and look for earlier fixes that made exceptions to the rule.
    A restatement of a rule proves only that the rule exists. Cite a source for any claim
    that a failure cannot occur.

    Answer `redesign` with the largest step toward the target that removes the reported harm
    now, in the component the repository's design principles assign it to. Test the step
    against the open findings, including effects on existing users and records. Say what risk
    remains. Answer `local` only when you can name the obstacle that rules out every larger
    step. If the current design already meets the target, explain why a larger change would
    address no design defect. Give the evidence in `pattern` and the conclusion in `summary`.
    If the recommendation changes the root goal or a non-goal, use `scope: outside` and name
    the decision the owner needs to make in `recommendation`.

    Cross-check conflicts: none

    When a path is given, a fresh reviewer found that this round's fix plan would reopen
    findings already fixed or dissolved: each line pairs a planned fix with the entry it would
    bring back. Use the forced method to look for the decision behind both fixes. If the
    evidence supports `local`, the run sets the conflicting fixes aside for a person to decide.

    ## Root goal and non-goals
    .worktrees/super-auto/idea-lanternfall-a-five-minute-space/docs/superpowers/specs/idea-lanternfall-a-five-minute-space/idea-lanternfall-a-five-minute-space-design.md

    ## Artifact
    .worktrees/super-auto/idea-lanternfall-a-five-minute-space/docs/superpowers/specs/idea-lanternfall-a-five-minute-space/idea-lanternfall-a-five-minute-space-design.md, branch super-auto/idea-lanternfall-a-five-minute-space against base main (review with git diff main...) and epic ev7d0d07-m9q

    ## Findings ledger (primary input)
    records/findings-ledger-code.md

    ## Roast reports, every round so far, oldest first (text sources, read by key)
    <report round="1" path="records/idea-lanternfall-a-five-minute-space-roast-pr-1.md"/>
    <report round="2" path="records/idea-lanternfall-a-five-minute-space-roast-pr-2.md"/>
    <report round="3" path="records/idea-lanternfall-a-five-minute-space-roast-pr-3.md"/>
    [A finding's key is its `[SEV] <location>` prefix, the way the ledger and the reports show it.]

    ## This round's findings
    records/keys-3.txt lists this round's confirmed findings, one per line: its id (`r<round>.<n>`), then
    its key. Name a finding of this round by its id, exactly as listed, and only by its id: the run
    refuses a key, a ledger id or an id the list does not hold.

    ## Prior step-back records
    [Each earlier round's step-back file, oldest first, as `<stepback round="N" path="…"/>`,
    or "none — first round". Where one chose a redesign, check whether this round's findings
    show it held.]

    ## Triggers
    - `no-progress` and `recurrence` are mechanical: findings-ledger computes them, and the
      ledger's `triggers:` line names the ones that fired, with their evidence. The run reads
      them from the ledger itself, so you do not need to copy them into your `triggers` field.
    - `shared-cause`: at least two open findings stem from one design decision.
    - `defect-type`: a finding touches an interface, a contract, shared data or externally
      observable behaviour, rather than an algorithm or internal structure.

    On an ordinary round, when the ledger names a mechanical trigger, check for an owning
    decision. If none owns the findings, answer `local` and say why in `pattern` and `summary`.
    A `redesign` must name the owning decision in `changes`: ask which design decision owns
    these findings and whether it should change. Keep the redesign to the decision that
    generates the findings.

    On an ordinary round, answer `local` when the findings are independent or when a redesign
    would cost more than the local fixes it saves. A `local` decision can still name clusters:
    findings that are one rule applied inconsistently get swept together, so the rule's other
    instances do not come back as new findings next round. Say so plainly. Recommending no
    redesign is a normal result.

    ## Product Done

    In an obligation-enabled run, read the accepted requirement baseline and the current acceptance evidence already in the run records. Only admitted findings can drive recurrence, required local fixes, or redesign. If the requested outcome for this stage has been demonstrated at the current artifact and there are no admitted open findings, return `decision: "product-done"` with `receipts`, one current row per accepted requirement ID in the root spec’s baseline. Each row has `requirement` (copy the exact ID, such as `B1`), `identity` (the exact current reviewed commit), and `evidence` (reference to the existing passing check or recorded worked design scenario at that commit). Keep normal stage requirements and human acceptance. In a design pass this means the design can proceed to implementation. Use the ordinary local or redesign decision when evidence is missing or stale, or when the reviewed artifact has no commit that identifies it.

    ## Output contract (exact — return one JSON object matching this shape, no prose outside it)

    - `decision`: `"local"` | `"redesign"` | `"product-done"` (required)
    - `triggers`: array of strings from `no-progress`, `recurrence`, `shared-cause`, `defect-type`: the triggers you judge to apply (the run takes the mechanical ones from the ledger, not from this list); `[]` for none (required)
    - `target`: the target design and what it gives up (required). Use the current design when it already meets the target or when the requested product outcome is demonstrated.
    - `summary`: one line — becomes the caller's `stepBack<Design|Code>-round-<N>` record (required)
    - `pattern`: the recurrence or cluster you found, citing findings by their ids; `"none"` if none (required)
    - `clusters`: array, `[]` for none (required). One entry per cluster of findings that share one cause and one fix:
      - `id`: the cluster id
      - `members`: array of this round's findings in the cluster, by their ids from records/keys-3.txt
      - `rule`: the one fix that applies to every instance, including instances the roast did not cite
    - `redesign`: object, present only when `decision` is `"redesign"`:
      - `changes`: the owning decision or approach that changes, and where it is stated (spec section, file, bead)
      - `to`: what replaces it, concretely enough to write into the spec
      - `dissolves`: array of ids from records/keys-3.txt, the findings this makes moot (`[]` for none)
      - `remains`: array of ids from records/keys-3.txt, the findings that still need local fixes (`[]` for none)
      - `scope`: `"inside"` | `"outside"` — `"inside"` means the root goal and non-goals stand unchanged
      - `recommendation`: one or two sentences: why this redesign over continued local fixes
      - `localAlternative`: the smallest local fix that would remove the reported harm now, when one exists
    - `receipts`: required with `product-done`. Each row has `requirement`, `identity` and `evidence`.
    - `notes`: optional free prose; no parser reads it

    Your `members`, `dissolves` and `remains` may name only ids listed in records/keys-3.txt. The caller renders the
    step-back record from this object; you write no file.

    FINAL ANSWER: your structured result is the whole answer. Return every field your schema or output template defines, in full, and add no prose summary beside it.
```
