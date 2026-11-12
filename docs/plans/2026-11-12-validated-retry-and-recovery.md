# Fix plan: refusals feed the retry, ids are typed, exhaustion halts (items 29-31) (2026-11-12)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence: `/var/home/alepar/AleCode/super-workflow-e2e/evidence/phase2/REPORT-auto-claude-1.md`.
Phase 2 attempt 1 on claude-1 stopped in design: `CoverageReview` "failed twice", then
`StopDesign`. That came after a good spec and a 14-task epic, at a cost of about 400k tokens.

Repos:
- super-workflow engine (`docs/proposals/go-api`): items 29 and 31.
- superpowers-wf client: items 30 and 31's wiring.

Both rebase onto whatever main holds once wf-quick's r3 plan lands. That plan's B touches the same
attempt lifecycle; its C2 assumed "the attempt continues after a done refusal", and this plan makes
that true. Merge policy and review scope: as in AGENTS.md.

## Principle

A deterministic, fixable error must never cost a run. The engine knows exactly what was wrong, so
the unit that can fix it is told, and the run stops only after a human, or the delegation policy in
an autonomous run, has had one chance to say "try again".

## 29. A refusal is fed back, not retried blind (engine, every validated unit)

Today a validator refusal at `wf done` ends the attempt and spends the retry budget (`wf/engine.go`:
"The agent can fix its own output, so the caller classes it Refused and spends the retry budget").
The next attempt's prompt carries nothing from the refusal, so a fresh child repeats the same
mistake. In this case it was "requirement R2 is unmapped and has no GAP finding".

29.1 **The same child fixes it first.**
- A done refusal from validation (schema, contract, enum or allocated-file checks) leaves the attempt
  open.
- `done` exits 5 and prints:
  - each reason;
  - `your attempt is still open: fix the output and run done again (N of M left)`.
- M is 2 re-submits per attempt, set in the engine.
- After M refusals, or when the lease expires, the attempt fails as `Refused` and spends a retry, as
  today.
- Verbs other than done (a retired name, an unknown token) are unchanged: those are rejections, not
  validation.

29.2 **The retry carries the reasons.**
- Every retry instruction of a unit whose previous attempt was refused includes them:
  - a `previousRefusal` field, holding the reasons from the last refused submission;
  - one line rendered into the prompt: "Your predecessor's output was refused: <reasons>. Avoid
    this."
- This lives in the engine, so every agent state gets it with no definition change.

29.3 **Bootstrap.**
- A refused done is the child's to fix (29.1), and a failed attempt is the engine's to retry.
- Children never ask the coordinator to rerun done, and coordinators never rerun it for them.
- Put this in the child section of the bootstrap and of the prompt preamble.

Tests:
- a scripted child refused once fixes its output and the second done is accepted on the same
  attempt;
- M+1 refusals fail the attempt, and attempt 2's instruction carries the reasons;
- a coverage-shaped fixture with the R2 refusal recovers without spending a retry.

## 30. Ids the validator matches are typed fields (client, a class audit)

The coverage prompt allows a subject of "the R-id, baseline row id or goal outcome". The schema has
a free string, and the validator expects the bare R-id. Two opus children wrote
"R2 / B1 (cross-platform)". The general defect is that a validator matches an id inside free text.

- The coverage finding gets `requirement` (pattern `^R[0-9]+$`, required when the finding is about a
  requirement), `baselineRow` (optional) and a free `label`. The validator reads `requirement` only.
- Rewrite the prompt to match: one sentence and one example.
- **Audit:** every validator in go/superauto that matches an id (R-ids, bead ids, finding ids,
  cluster ids) takes it from a typed field with a schema pattern, never from a prefix of free text.
  Fix each one the same way.
- Coverage prompt text: "two reviewers" becomes what is dispatched (one per round).
- Test: a finding with `requirement: "R2"` and any label validates; a prose-only subject is refused
  with a reason that names the `requirement` field. With 29 in place, that refusal is fixable.

## 31. Exhaustion halts before it stops (engine + client)

When a unit's retry budget runs out, the definitions' `wf.Retry(..., x.To(stopped, "..."))` edges end
the run. A good design upstream is then lost, and a rerun redoes it. 6.8 had a human gate at that
point.

31.1 **Halt, then decide.**
- A retry-exhausted unit whose inputs are intact halts the run instead of taking its terminal edge.
  The engine already has halted instances and `Engine.Retry` (`wf retry`). Use them; don't invent a
  second mechanism.
- The halt is a policy-answerable decision with two answers:
  - `retry`: one more attempt, carrying 29.2's reasons;
  - `stop`: take the definition's exhausted edge.
- Interactive runs ask the human. `wf status` prints the cause and `fix: wf retry <run> <unit>`.
- Autonomous runs answer `retry` once per unit, record it as a delegated answer, and then answer
  `stop`.

31.2 **Where it applies.**
- On the engine side, the exhausted edge of every agent state's `Retry` gets this behaviour by
  default.
- A definition can opt a state out (`.NoHalt()`) where a halt makes no sense, for example a probe
  whose failure is itself the answer.
- Audit the definitions' exhausted edges and list each opt-out with its reason.

31.3 **Terminal means terminal.** A run that took a stop edge is not reopened. The recovery point
is the halt, before the terminal.

Tests:
- a unit that exhausts its budget in an autonomous run gets one delegated retry, and the run finishes
  when that succeeds;
- a second exhaustion stops with the cause;
- in an interactive run, the halt shows `wf retry` in status, and `wf retry` resumes from the halted
  unit without redoing earlier states;
- a `.NoHalt()` state takes its exhausted edge directly.

## Done means

- `go test ./...` is green in both repos.
- e2e reruns phase 2 on claude-1 without the supervisor's bare-R-id note, and a coverage refusal (if
  one occurs) is fixed by the same child or a reasoned retry.
- No definition's retry-exhausted edge ends a run without a halt, except the listed opt-outs.

Size: about 1 session. 29 and 31 are engine work and are the bulk; 30 is a client audit.
