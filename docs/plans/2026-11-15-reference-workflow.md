# Plan: a mid-size reference workflow, proven on a cheap model (2026-11-15)

Owner: main coordinator, prj/super-workflow. Design: vision tab. User ruling (2026-11-15, vision
pane): "ok".

Why: the ladder went from a 4-unit review workflow to super-auto's roughly 200 states. Framework
defects and super-auto defects arrive mixed, and there is no example a workflow author can read.

Repo: engine (`docs/proposals/go-api/examples/feature/`), no client code and no tracker.

## The workflow: `feature`

Input: a goal and a suite command, in a git repo. About 15 states, every engine concept a real
workflow needs, nothing else:

1. `Design` (agent): a short spec and a task list as typed JSON (id, title, files, acceptance).
2. `DesignReview` (agent, fresh context): verdict enum `ok | revise` with reasons. `revise` loops
   to `Design`, cap 2, then proceeds with the open reasons recorded as `Degraded`.
3. `Tasks` (Map over the task list, each child in its own worktree):
   `Implement` (agent) -> `Check` (command: build and the task's tests) -> `Review` (agent, fresh
   context, enum `ok | fix`) -> back to `Implement` on `fix`, cap 2 -> `Merge` (effect under a
   lock, with the build check).
4. `Suite` (command: the suite). Red -> `Fix` (agent) -> `Suite`, cap 2.
5. `Report` (compute): what was built, the verdict, the `Degraded` list.
6. A human gate at the end for the merge to base, as in super-auto.

It uses: typed results and enums, artifacts by engine-allocated path, a Map with a join, a lock,
loops with caps, definition-level failure routes and default retry, a gate, a successor run.

## What it must prove

- It is lint-clean under the soundness lints and passes the fuzz driver (converge plan A, B). It
  is the first definition those run on.
- It completes unattended on Hermes with DeepSeek flash on a small fixture (the tinycalc repo),
  three runs out of three, each under $1 and 30 minutes, with a "ready" verdict a human agrees
  with. Then once each on Claude and Codex.
- The definition is under 400 lines and reads top to bottom. It replaces the README tutorial's
  example.

## What it tells us

- A defect that shows here is the framework's. One that shows only in super-auto is super-auto's.
- If flash can't finish this, no amount of super-auto work will make it finish that. If it can,
  each super-auto feature beyond this (nested design, roast panels, the findings ledger) has to
  justify its states against it.

## Order and size

Write it and its sim tests, then the flash runs, then Claude and Codex. About one session, after
the fuzz driver exists.

## After rung 4 (2026-11-15, e2e evidence/hermes-ds/REPORT-4.md)

Three unattended flash runs all reached Approve in under 5 minutes and $0.14 each, with no lost or
re-offered unit. Two verdicts were right. Run 2 reported `ready` on work that missed the goal: the
design made the requested API unexported, every task built that, and both reviews passed it. The
mechanical checks worked every time; the judgment steps did not.

Definition changes (the pattern matters more than this workflow):

R1. **A review returns evidence per requirement, not one word.** `DesignReview` gets the goal
verbatim and returns one row per requirement it finds in the goal: the requirement quoted, the task
that covers it, `covered` yes or no. `Review` gets the task's acceptance list and returns one row
per criterion: `met`, and the evidence (file and line, or a command and its output). The verdict
is computed from the rows: `ok` only when every row is yes. A result with a missing row is a
refusal. One-line `ok | fix` verdicts go.

R2. **Readiness is checked against the goal from outside.** A new state after `Suite`, `Accept`
(agent, fresh context, given only the goal and the integrated checkout): it writes a black-box
check of the behaviour the goal asks for, using only what a user of the result can reach, runs it,
and returns the rows as in R1. `ready` needs every row met. A failed row enters `Fix` with the row
as its input. Run 2's unexported API fails here by construction.

R3. Known limit, kept: tasks are independent of each other, so a shared helper is duplicated. The
README says so; ordering tasks is out of scope for the reference.

Framework changes (engine):

R4. **`run` always prints the coordinator's loop.** The multi-definition binary printed only a run
id, so the coordinator was pointed at a prompt file and filled in its placeholders itself. Every
binary prints the standing instruction on `run`; `coordinator-prompt.md` and its placeholders go.

R5. **The child's page outranks its task text.** A coordinator added a wrong workspace to every
delegation. The prompt page states the unit's working directory and says that where the task text
it was started with disagrees with this page, the page wins.

R6. The Hermes adapter (protocol A3c), already queued: 24 of 24 units were `context unverified`.

Bar, unchanged: 3 of 3 on flash with the same three goals, then Claude and Codex. No Claude or
Codex run before that.

## After rung 4b: 0 of 3, and what that says about R1 and R2 (2026-11-15, REPORT-4b.md)

All three runs produced correct, exported, formatted code with a green suite, and none reached
Approve. The first version of this workflow went 2 of 3. The checks added since refused good work
more often than they caught bad work. That is the overconstraining the user asked about, and the
fault is in how R1 and R2 were specified and built, not in flash.

What failed:
- **A check that parses code.** `checkAcceptance` counts `pkg.F(...)` calls in the acceptance
  test's source, so a goal about methods or a zero value can never be accepted (9 refusals, run
  ended Stopped).
- **A check that matches prose.** Review rows had to match "a unique expected requirement" by
  text; every first DesignReview was refused, and the refusal did not show the expected text.
- **A coordinator that reads its children's prompts.** In two runs the coordinator claimed every
  unit itself, read the Accept page, took it for the human gate and idled. All 30 delegations were
  rewritten. The engine accepted the self-claims.

Rules, replacing the corresponding parts of R1 and R2:

S1. **A check refuses only on typed fields and on commands the engine runs.** No validator reads
an agent's code or prose. This goes in the converge plan's rule for fixes and in the tutorial.

S2. **Requirements have engine-given ids.** The engine numbers the goal's lines (`g1`..`gN`) and a
task's acceptance items, prints them as a table at the top of the prompt, and a row names an id.
A refusal prints the ids expected and the ids missing or unknown.

S3. **Acceptance is a command result, and the engine owns the command.** (Amended after
cross-review: an agent-returned command of `true` passed.) The acceptance agent writes its check
as a test file at an allocated path, and that file is its only input. The command comes from a
run parameter (`goal-check-command`, default `go test -count=1 -json` on the allocated file's
package), with the engine building the argv. The Command state refuses when the run executed zero
tests or failed. Nothing inspects the test's source. Whether the test is honest is the reviewer's
row, as in every other review.

S3a. **No agent output is ever executed; agent data may be passed as data.** Commands come from
the definition or from run parameters a person supplied. The lint (`Def.LintExec`) found 211
argv sites in the super-* workflows that carry values derived from agents; most are ids and
commit hashes passed as arguments, which is ordinary. The rule, with no "note" level:
- **never, an error:** an agent-derived value in the program position, or interpolated into a
  shell string or script text (`sh -c "... {x} ..."`);
- **allowed as an argument of a raw shell command** only when the value has a validated type: an
  id or hash matching a declared pattern, an enum, an integer, or a path under an engine-allocated
  root. The type is checked when the agent's result is decoded, so a bad value is a refusal there.
  Free text goes on stdin or in a file, never in argv;
- **typed adapters** (tracker, git) build their own argv and may carry free text (a title, a
  description); the adapter passes it so it can't be read as an option (`--flag=value`, or after
  `--`);
- **derivation is transitive** through Compute outputs and child inputs. A value is clean when
  its own type is one of the validated ones, whatever it was computed from; otherwise it is as
  tainted as its sources.
So `{epicId}` and `{head}` are fixed by giving them validated types (and the head is the verified
tip of the task branch, which is a correctness rule in its own right), `{keyAbstractions}` moves to
stdin, and a compute that only formats agent text stays tainted.

S4. **A claim needs a child.** Where the adapter can see children (Claude, Codex, and Hermes
through its delegation logs), `prompt --claim` is accepted only when a child started with that
token exists; a claim with none is refused: "no child was started for this unit: delegate the
line as printed". This is protocol A3b made enforceable, and it removes the route by which a
coordinator reads a child's page.

S5. **Names say who acts.** The agent state `Accept` is renamed `GoalCheck`. The offer line for an
agent unit says "start a child with this line"; a gate's says "this needs a person". A coordinator
never needs a state's name to know what to do.

S6. To check, not assumed: `run` now prints the loop on stderr. If Hermes does not show a
command's stderr to the model, the coordinator never saw the loop, which would explain rewritten
briefs on a clean home where rung 3c had 28 of 28 verbatim. The loop goes on stdout, after the run
id line.

Framework follow-ups from the same report: the Hermes adapter leaves 30 of 32 units `context
unverified` ("format is unknown"); a child session was journaled as a second `coordinator`.

Bar unchanged. One addition to "what it must prove": a goal about methods and zero values is one
of the three.

## After rung 4c (2 of 3)

GoalCheck now accepts a correct methods-and-zero-value result, reviews pass first time, and two
runs reached Approve with every unit done by a child. The third failed on a coordinator evading
the claim guard (protocol plan section J) and on one definition gap:

T1. **A goal test that does not build goes back to its author.** `RunGoalCheck` distinguishes the
test binary failing to build from tests failing (both are typed results of the engine-run
command). Build failure returns to `GoalCheck` with the compiler output; test failure enters
`Fix`. The page tells the child the test is an external package that uses only the public API.

T2. **The goal test never enters the product.** `Fix` is refused when its commit adds or changes
a file at the goal test's name; the test lives at its allocated path outside the checkout and is
copied in only for the engine's run.
