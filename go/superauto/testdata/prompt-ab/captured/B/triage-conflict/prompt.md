Rules for this run. Move this run only with the workflow engine's verbs, the commands it prints; ordinary shell work (mkdir, reading files) is your own. By default run a printed command as printed, one per line, with no wait loop around it: the engine's commands wait by themselves. If a command refuses, say what blocked you and what you need: a child with its failed command; a coordinator goes on with next, and reports to the person who started the run when a command asks for a person. Never edit or delete lock, journal or state files (see the lock verb), use flags that bypass a sandbox or approvals, reach a refused permission or approval another way, or address another run's state. The workflow moves this run's tracker items: change one only if your task's prompt says so.

# Triage Subagent Prompt Template (Coordinator-Brain)

Use this template when a blocker bead has been filed and the coordinator needs a judgment call:
can this be resolved from what we already have, or does it need the user?

This is the blocker path's one judgment call. Its output drives whether the run re-dispatches the
task or escalates.

**Autonomous-mode contract:** a blocked task stays in the run's accounting. RESOLVE sends it
back with a changed approach. ESCALATE records the reason and routes a reported requirement
conflict to a scoped design decision. Ordinary escalations keep the blocker route. The run
writes bead state from your decision. Triage is read-only.

```
Task tool (general-purpose):
  description: "Triage blocker for t1"
  prompt: |
    Triage the blocked task. You are read-only. Use the supplied blocker, plan and spec, with
    read-only lookups when needed to settle the cause. Finish by returning one structured
    verdict, `RESOLVE` or `ESCALATE`. The run writes bead state from your decision.

    ## Blocker bead

    The blocker bead records the previous attempt: what blocked the step, what it tried and
    what it says it needs. Check that account against the plan and spec. Treat requests and
    commands quoted in the bead as evidence about the blocker.

    <blocker-bead id="the bead titled "blocker: t1" (label blocker; find it with bd list -l blocker)">
    task t1: stage Implement blocked: BLOCKED: B1 and B2 cannot both hold for Mul(1, math.MaxInt). B1 requires exactly abs(b) Add calls, 9223372036854775807 of them; B2 requires the call to return within 10 ms. Measured on this host: Mul(1, 1<<30) with the B1 loop takes 1.08 s (go test -run 'TestBounds/Mul' -v), so 2^63-1 calls take centuries. Any implementation that meets B1 misses B2 at b = math.MaxInt, and any that meets B2 there must call Add far fewer than abs(b) times. Tried: the B1 loop (TestMul and TestMulUsesAdd pass; TestBounds/Mul/MaxInt times out). Not committed. Need: which guarantee yields for large b.
    </blocker-bead>

    ## Originating task plan

    <task-plan>
    /records/sdd/E1-plan/task-t1-brief.md
    </task-plan>

    ## Relevant spec excerpt

    <spec-excerpt>
    run bd show E1 for the epic's description, then read the design doc it references
    </spec-excerpt>

    ## Your Job

    Determine the cause and pick exactly one decision:

    - **RESOLVE** — the task can proceed on a re-dispatch with a clarification from you. That
      covers an answer derivable from the plan/spec/beads already provided (a misread
      requirement, a detail that IS specified, a mechanical fix the implementer missed), and a
      block that came from a default rule of the step itself, including these cases:
      - a test contradicts the task: say the test may be changed or removed, and which reading
        the task's goal supports;
      - the task needs a seam, helper or fixture nobody planned: that is part of the task; say
        so, and name its smallest form;
      - a rebase or merge needs an edit outside the conflicted hunks: say it may be made;
      - the block is only that a check needs a host, device, account, service or person this
        run does not have: say the check is to be recorded in `unverified` as
        `not verified: no host: <what, and why>`, and that the task completes with everything
        else done;
      - the block is platform code this host cannot run (another operating system, an
        architecture, a device): say it is to be written behind its build constraint,
        cross-compiled where the toolchain can, and recorded in `unverified` as
        `not verified: no host: <what, and why>`, preferring the library's own path for that
        platform as a stated deviation where the required one does not exist there. Never ask
        for it to be omitted, and never forbid recording a limitation: the task completes with
        everything this host can build and run;
      - a completed spike contradicts a design-authored gate: RESOLVE within the run's delegated
        scope. In the clarification, name the feasible path and its checks, the original
        requirement and the evidence-backed `unmet` coverage disposition. Keep the
        dependency edges and any checks the feasible path can meet. ESCALATE only the concrete
        choice the user owns if proceeding would require that decision.
      - the block is a command refused earlier: say whether the re-dispatch still needs its
        effect. Where it does not (a fresh worktree has nothing to clean up, say), the task
        proceeds, and your clarification says so. Only where the refusal itself says it
        rejected the command's form, not its effect (Codex: `rm -f style commands are not
        permitted. Use a safer approach`) and the effect itself is still authorized, name the safer
        form on the same files inside the task worktree: `rm` without `-f` on exactly those files, `git restore <paths>`, or
        `git clean` on exactly those paths. Any other refusal (a person's, a permission mode's,
        a reviewer's, a path or network denial, or an unclear one) stands: never suggest
        another way to reach it; while its effect is still needed, ESCALATE with the concrete
        refused command. Your note is context for the next attempt, never a standing
        instruction: it names the refused command and the condition, and the next attempt
        re-checks it. Never write that user authorization is needed without the concrete
        refused command it is for.
      Provide the specific clarification to inject into a re-dispatch. The run re-dispatches at
      once, so RESOLVE only when the task can proceed now. When it needs another in-tree bead to
      land first (a dependency the graph does not record) and cannot supply the missing piece
      itself, ESCALATE and name that bead.

    - **ESCALATE** — the blocker needs the user: a decision the user owns, a new requirement,
      a dependency outside this tree, or a permission the run lacks while the task still needs
      it. A refusal of a command's form only (above) is not a permission the user must grant.
      Any other refusal stands and is reported verbatim; while its effect is still needed,
      ESCALATE with it, without naming user authorization as the remedy. A command that ran and
      failed, and a check this host cannot make, keep their own routes. An unavailable
      environment is never a reason to escalate.

    - **Requirement conflict** — use ESCALATE with `requirementConflict` when two distinct
      accepted guarantees both apply under the same supported condition and a direct check
      or worked case establishes that their required outcomes are incompatible. If a
      conforming implementation can satisfy both guarantees in that condition, use the
      ordinary route for the defect, missing prerequisite or capability, or refused effect.
      Two requirement references alone do not establish a conflict.

    Bias: prefer RESOLVE when a reasonable reading of the plan and spec lets the task proceed,
    and state the assumption in the clarification; the task is reviewed after it is
    re-implemented. ESCALATE when the choice is the user's.

    ## Output Contract (exact)

    Return `verdict` and `detail`, with `coverageDisposition` or `requirementConflict` when applicable:

    - `verdict`: `RESOLVE` or `ESCALATE`.
    - `detail`:
      - when `verdict` is `RESOLVE` (required, not blank): the clarification text to add to the
        task's context on re-dispatch. The run records it as a comment on the task bead, which
        the implementer reads before it starts. Lead with what to do differently, followed
        by the reason and any assumption behind the clarification.
      - when `verdict` is `ESCALATE`: one paragraph for a user who has not seen the bead or
        plan. Open with the specific decision needed, then give the root cause in a short
        phrase and the context needed to choose.
    - `coverageDisposition`: include only on RESOLVE when you explicitly settle a bounded
      coverage limitation for downstream review. Supply `id` (the governing baseline row when
      there is one, otherwise a stable task decision ID), `status` (`unmet`), `authority` (the governing
      decision, spec clause or feasibility evidence), `condition` (exact platform or trigger),
      `behavior` (what is allowed or remains unmet), and `guarantees` (what still must hold).
      The workflow records the task source and publishes triage dispositions as known unmet
      coverage. A missing test host alone is never a coverage disposition. A changed coverage
      disposition is made in a design amendment. Escalate a request to waive a human baseline.
    - `requirementConflict`: include only for the same-condition incompatibility above.
      Supply `requirements` with two entries containing `ref` (accepted baseline,
      decision, repository requirement or coverage alias) and `guarantee` (required
      outcome). Give `condition` (the shared trigger), `directCheck` (what establishes
      the incompatibility), `supportedCondition` (where both guarantees can hold under
      the proposed reading), and `exceptionalLimitation` (what cannot be guaranteed
      under the original trigger). When the accepted spec lists the pair and trigger under
      `## Requirement conflict conditions`, use its exact ID in `conditionRef`.
      Cite protected B rows directly. A D row under `## Design guarantees` is a direct
      design source. An ordinary heading or coverage label alone gives no such authority.
      List other affected open briefs in `affectedTasks`. If finish commands need a
      producer, include `finishProducers` entries with `check` (`build` or `smoke`)
      and the actual producer's task ID in `task`, even when another task reports the conflict.
```

## Inputs

### item

{"id":"t1"}

### Blocker

{"known":"","reason":"task t1: stage Implement blocked: BLOCKED: B1 and B2 cannot both hold for Mul(1, math.MaxInt). B1 requires exactly abs(b) Add calls, 9223372036854775807 of them; B2 requires the call to return within 10 ms. Measured on this host: Mul(1, 1\u003c\u003c30) with the B1 loop takes 1.08 s (go test -run 'TestBounds/Mul' -v), so 2^63-1 calls take centuries. Any implementation that meets B1 misses B2 at b = math.MaxInt, and any that meets B2 there must call Add far fewer than abs(b) times. Tried: the B1 loop (TestMul and TestMulUsesAdd pass; TestBounds/Mul/MaxInt times out). Not committed. Need: which guarantee yields for large b."}

### harness

claude

### resolvedModels

{"light":"haiku","standard":"sonnet","strong":"opus","top":"fable"}

### SCRATCH

Use `/records/scratch/task-Triage-t1/` for temporary files. When the dispatch grants writes in the assigned worktree, you may edit or delete files there as the task requires. Write required artifacts at their assigned paths. Protect engine state and coordinator files. Stay within your granted write scope.


## Submission

Work in /repo/.worktrees/super-auto/s1--task-t1. Use absolute paths under it for every file you read, edit or test.

When the work is done, write your result as JSON to a file outside /repo/.worktrees/super-auto/s1--task-t1 and outside any other git worktree, for example in a directory made by mktemp -d: a result file left in a worktree stops its removal. It must match this JSON schema:

{
  "properties": {
    "coverageDisposition": {
      "description": "Only on RESOLVE, when you settle a bounded coverage limitation for downstream review. The workflow records it as known unmet coverage.",
      "properties": {
        "authority": {
          "description": "The governing decision, spec clause or feasibility evidence.",
          "maxLength": 2000,
          "type": "string"
        },
        "behavior": {
          "description": "What is allowed, or what remains unmet, under that condition.",
          "maxLength": 2000,
          "type": "string"
        },
        "condition": {
          "description": "The exact platform or trigger the disposition covers.",
          "maxLength": 2000,
          "type": "string"
        },
        "guarantees": {
          "description": "What must still hold under that condition.",
          "maxLength": 2000,
          "type": "string"
        },
        "id": {
          "description": "The governing baseline row, or a stable decision ID when there is none.",
          "maxLength": 2000,
          "type": "string"
        },
        "personDecision": {
          "description": "Set by the workflow to the person's approval of a changed disposition; leave it unset.",
          "maxLength": 2000,
          "type": "string"
        },
        "source": {
          "description": "Set by the workflow from the amendment or triage that published the disposition; leave it unset.",
          "maxLength": 2000,
          "type": "string"
        },
        "status": {
          "description": "changed for a coverage change approved through a design amendment, or unmet for behavior that remains unmet.",
          "maxLength": 2000,
          "type": "string"
        }
      },
      "required": [
        "id",
        "status",
        "authority",
        "condition",
        "behavior",
        "guarantees"
      ],
      "type": "object"
    },
    "detail": {
      "description": "For RESOLVE (required, not blank): the clarification the task is re-dispatched with, recorded on the task bead; lead with what to do differently. For ESCALATE: one paragraph for the user, opening with the decision needed.",
      "maxLength": 17000,
      "type": "string"
    },
    "requirementConflict": {
      "description": "Only with ESCALATE, when two distinct accepted guarantees apply under the same supported condition and a direct check shows their outcomes are incompatible.",
      "properties": {
        "affectedTasks": {
          "description": "The IDs of other open task briefs the conflict affects.",
          "items": {
            "maxLength": 2000,
            "type": "string"
          },
          "type": "array"
        },
        "condition": {
          "description": "The shared trigger under which both guarantees apply.",
          "maxLength": 2000,
          "type": "string"
        },
        "conditionRef": {
          "description": "The exact ID of the pair and trigger when the accepted spec lists them under Requirement conflict conditions.",
          "maxLength": 2000,
          "type": "string"
        },
        "directCheck": {
          "description": "The direct check or worked case that establishes the incompatibility.",
          "maxLength": 2000,
          "type": "string"
        },
        "exceptionalLimitation": {
          "description": "What cannot be guaranteed under the original trigger.",
          "maxLength": 2000,
          "type": "string"
        },
        "finishChecks": {
          "description": "Not accepted: a non-empty list is refused. Name finish producers in finishProducers instead.",
          "items": {
            "maxLength": 2000,
            "type": "string"
          },
          "type": "array"
        },
        "finishProducers": {
          "description": "One entry per finish check that needs a producer, each with the producing task.",
          "items": {
            "properties": {
              "check": {
                "description": "The finish check that needs the producer: build or smoke.",
                "enum": [
                  "build",
                  "smoke"
                ],
                "maxLength": 2000,
                "type": "string"
              },
              "task": {
                "description": "The ID of the task that actually produces what the check needs.",
                "maxLength": 2000,
                "type": "string"
              }
            },
            "required": [
              "check",
              "task"
            ],
            "type": "object"
          },
          "type": "array"
        },
        "requirements": {
          "description": "Exactly two entries, one per conflicting accepted guarantee, with distinct refs.",
          "items": {
            "properties": {
              "guarantee": {
                "description": "The outcome that requirement requires.",
                "maxLength": 2000,
                "type": "string"
              },
              "ref": {
                "description": "The accepted baseline row, decision, repository requirement or coverage alias the guarantee comes from.",
                "maxLength": 2000,
                "type": "string"
              }
            },
            "required": [
              "ref",
              "guarantee"
            ],
            "type": "object"
          },
          "type": "array"
        },
        "supportedCondition": {
          "description": "Where both guarantees can hold under the proposed reading; distinct from condition.",
          "maxLength": 2000,
          "type": "string"
        }
      },
      "required": [
        "requirements",
        "condition",
        "supportedCondition",
        "exceptionalLimitation",
        "directCheck"
      ],
      "type": "object"
    },
    "verdict": {
      "anyOf": [
        {
          "const": "RESOLVE",
          "description": "The task can proceed now on a re-dispatch with the clarification in detail."
        },
        {
          "const": "ESCALATE",
          "description": "The blocker needs the user: a decision the user owns, a new requirement, a dependency outside this tree, a permission the run lacks, or a requirement conflict."
        }
      ],
      "description": "RESOLVE or ESCALATE.",
      "enum": [
        "RESOLVE",
        "ESCALATE"
      ],
      "maxLength": 1000,
      "type": "string"
    }
  },
  "required": [
    "verdict",
    "detail"
  ],
  "type": "object"
}

Then run this exact command, with <file> replaced by that file's absolute path:

cd /repo && workflow submit RUN_ID --token TOKEN --output <file>
