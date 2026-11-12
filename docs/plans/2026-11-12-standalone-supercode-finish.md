# Fix plan: standalone supercode finishes with a menu and a fix loop (item 26) (2026-11-12)

Owner: main coordinator, prj/super-workflow. Design: vision tab. Implementer: wf-impl, one
autonomous super-auto run, both roasts on.

Bases:
- **superpowers-wf** (this repo): fork main @ e3039ad5 (sw-2ku landed). This plan is client-only.
- **super-workflow** engine: main @ 7780797. No engine change is expected; if one turns out to be
  needed, stop and ask vision.

The quick plan `2026-11-12-e2e-r3-blockers.md` (wf-quick) runs in parallel. It touches the code
merge path (its part C) and the git-authority preflight (its part E). Stay out of those states; any
conflict resolves at landing in its favour.

Merge policy and review scope: as in AGENTS.md.

Evidence: `/var/home/alepar/AleCode/super-workflow-e2e/evidence/phase1-r4/` (code lane, claude-1:
`journal-code-claude.jsonl`, `records-code-claude/`).

## The gap

In standalone supercode, a single final-review Should-fix ends the run at terminal Blocked:
FinalRev → `StandaloneAcceptance` not accepted → `CodeBlocked` "standalone acceptance incomplete"
(`superauto/code.go`, `acceptance.RouteCases`). What doesn't happen:
- no fix runs;
- no bead is filed;
- the epic stays open;
- nothing prints a next step or a menu.

supercode succeeds only when the final reviewer finds nothing. The Claude success in r1 was luck.

The cause is an invented rule, not a missing feature. 6.8 super-code
(`skills/super-code/coordinator-workflow.md`, "Positions on proposals not adopted") says:

> The final review's must-fix items are not filed as beads by super-code. The final review is
> report-only; a caller that owns a fix loop (super-auto phase 5) consumes them. A standalone run
> hands them to the human with the finish menu.

The Go port says the opposite. A comment in `StandaloneAcceptance` reads "No finish menu follows a
standalone review". The supercode entry never reaches `Finish()`, even on success. Only superauto
wires it in (`buildDefinition(..., Finish())`). So a standalone run has no path that hands open
findings to the human, and "not ready" became a stop.

## Principle

A review finding is never a stop. "Not ready" is a fact about the branch. The human, or the
delegation policy in an autonomous run, decides what happens next. Every entry that produces a
branch ends at the finish menu: superauto already does, and supercode now does too.

## 1. supercode ends at Finish

- The supercode entry runs `Finish()` after Code, the same child superauto uses. It gets the report
  (sw-2ku III2 shape, with findings in Open issues and Needs your decision), the feedback gate and
  the merge, PR, keep or discard menu. The menu stays reserved (invariant I5): an autonomous run
  hands back at it and never merges.
- A run that isn't ready reaches the same menu. The status line and Verdict say "not ready: N open
  findings", and the findings appear in Open issues.
- Delete the comment that says no finish menu follows a standalone review, and remove the
  "standalone acceptance incomplete" route to Blocked.
- `CodeBlocked` stays only for what really cannot go on: a task blocked or quarantined with no
  ready work, an outage or a budget stop. Each of those prints its cause and the resume command
  (12.3 shape).
- Epic closure: `standaloneRootClose` runs only on the ready path, as today. A run that isn't ready
  leaves the epic open, and the report says so and why.

## 2. A bounded fix loop before the menu

6.8 left this to the human: the human would file the findings and re-invoke super-code. The Go
entry can offer it directly, reusing superauto's phase-5 machinery instead of growing a second
copy.

- **Extract the fix loop.** Today it lives inline in `superauto.go` (S5.x: punch items, scope
  filter, `FileFixBeads`, `FixWire`, re-entry, regression pass, final-SHA gate). Move it into a
  child, `FixLoop()`, that superauto and supercode both call. superauto's behaviour must not change;
  its existing tests are the proof.
- **The gate.** After the final review, if `ready` is false, a policy-answerable gate asks: "Final
  review left N open findings. Run a fix round, or go to the finish menu?"
  - Interactive runs ask the human.
  - Autonomous runs answer **fix**, up to the same round cap superauto uses. After the cap, the
    answer is **menu**.
  - Record the answer the way delegated answers are recorded today.
- **One fix round:**
  1. file the open Blocking and Should-fix findings as fix beads, with the I3 triple (`--parent`,
     `--no-inherit-labels`, `-l sp:<epic>`);
  2. re-drain the epic through Code;
  3. run the final review again.

  Minor findings are deferred with a record, as in superauto.
- Record the deviation in the change log. In 6.8 a human filed these beads; here the gate offers to
  file them, and an autonomous run takes that offer up to the cap.

## 3. The task-review rubric: an example, not a floor

r4's task reviewer graded "Wrap drops zero-width words" Minor. 6.8 deliberately declined a new
severity floor ("Deferred minors stay minors"), because the rubric already makes incorrect behavior
Important and corrupted data Critical. This was a misgrade, so the fix is a clearer example, not a
new rule.

- In `task-reviewer-prompt.md`'s severity section, add to the Important line: "output that silently
  drops, truncates or alters input the task must preserve".
- Make the matching addition to the final-review prompt.

## Small (do them; no design needed)

- The bootstrap's Claude notes:
  - the coordinator's session id is `$CLAUDE_CODE_SESSION_ID`, not "from hook context";
  - the `--transcript` recipe is the realpath of the Agent tool's `output_file`;
  - the dispatch uses `subagent_type: general-purpose`, and the instruction says so (`agentType`).
- run.md keeps only routing facts:
  - move the evidence hex blob into `{records}`, with a pointer in Details;
  - collapse the per-role context-window warnings into one line.
- The r4 task-4 reviewer got a stale base. Check whether `{taskBase}` for a re-cut worktree
  (`WorktreeAddOrRecut`) still names the old cut. If so, bind the current cut point. If it was only
  the integration tip moving after the cut, that is expected (the rebase at merge handles it), and
  no change is needed. Record which.

## Tests

- A scripted standalone supercode run whose final review returns one Should-fix:
  - autonomous: one fix round, then a ready re-review, and the run ends at the finish menu with
    `ready: true`;
  - interactive, answering "menu": the run ends at the finish menu with `ready: false` and the
    finding in Open issues. It is not `CodeBlocked`.
- The fix-round cap reached: the run ends at the finish menu with the findings listed. It is not
  Blocked.
- superauto's fix-loop tests pass unchanged after the extraction.
- A clean standalone run ends at the finish menu. Before this change it ended at drained with no
  menu.

## Done means

- `go test ./...` is green in the fork, along with the replay harness.
- No route from a final-review verdict to `CodeBlocked` remains.
- e2e reruns phase 1 code lane r5 (claude-1 or codex-2). The run ends at the finish menu; main or
  e2e confirms.

Size: about 1 session. The extraction is most of it.
