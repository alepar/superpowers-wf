# Fix plan: nothing fails quietly, recovery comes first, and a definition is easy to write (2026-11-14)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- the vision audit of engine d4a7ebf and client c0de0768 (2026-11-14): a failed edge effect doesn't
  stop the transition (`wf/engine_effects.go:14-19`, `wf/engine.go:1132-1139`); staleness is
  ignored without a Stale route (`wf/engine_agent.go:369-373`); the engine halts on exhaustion over
  a declared route (`wf/engine.go:1303-1310`) and reads the client's `Autonomous` option
  (`wf/failure_class.go:92-98`);
- the newcomer prototype (same day; 396 lines, kept by the vision tab): a definition that compiled
  and linted clean was wrong in four ways that only showed at run time, and the test kit couldn't
  play it;
- e2e p2r2-auto-codex: 9 dead domain scouts and a roast capped at 3 rounds, reported clean;
- wf-impl: a suite went red across two clean merges and was found later by an implementer;
- wf-quick: every agent state needs a hand-written `OnClass(wf.Blocked)` edge;
- the client's `superauto/edgecheck.go`, used 46 times to make edge effects fail closed by hand.

User rulings (2026-11-14, in the vision pane):
- network access for the Codex sandbox is fine, and `approvals_reviewer = auto_review` is fine;
- reversing "never request sandbox escalation" is approved (section D);
- on degradation: record the friction, but give the coordinator a chance to recover first;
  workflows should be robust to random failures where possible;
- an agent has a `validate` verb that never counts as a rejection, beside the submitting verb.

Repos: engine (A, B, C1-C3, D1, E); client (C4, D2, and the deletions each section allows).

Merge policy and review scope: as in AGENTS.md. The no-cap ruling stands.

## Principle

Three rules, each replacing a default that is wrong today:

1. **Unknown is never clean.** A step that failed, went stale or ran short changes what happens
   next. Today several of these pass unless the definition remembered to opt in.
2. **Recover before you report.** A random failure (a child that died, a refused call, a lost
   seat) is retried by the engine, then offered to the coordinator, before anything counts it as
   lost. What was recovered is recorded as friction. What wasn't changes the verdict.
3. **The declared graph is the whole behaviour.** The engine never picks a policy the definition
   can't see: no halts over declared routes, no reading of client options.

## A. Fail closed (engine)

A1. **Edge effects.** A failed or unavailable effect on an edge stops the transition. The state
takes its failure route for the effect's class, or the definition-level default (C2). An edge that
may proceed past a failed effect says so: `edge.With(effect).Optional()`. `UncheckedFailure` and
`ChecksEdge` are removed, and the client's `edgecheck.go` and its 46 call sites go with them.

A2. **Staleness.** A changed observation token re-issues the step by default, as vision 5.9 says.
The token is checked with or without a retry policy. `OnClass(Stale)` overrides the default; its
absence no longer means "accept".

A3. **Definition bugs are not agent failures.** An unresolved placeholder or a binding the engine
can't satisfy is a `definition` error. It ends the unit with the cause named in `status`, and never
takes the agent's Blocked route.

A4. **Lint what the prototype hit.** New lint errors:
- an artifact of one definition referenced inside a Map child of another (unresolvable at run
  time; the fix text names `wf.Ref`);
- a `{{name}}` in a prompt that matches a run parameter while an `Out` input is declared, and any
  use of the positional `Out` fallback;
- a `Route` whose output has an enum-typed field with no check (see A5).

A5. **Enums are validated on decode.** A value outside a registered enum is a refusal (29.1), in
every routing form, not only `RouteCases`.

Tests: one per rule, each written from the prototype's failing case.

## B. Recover first, then record (engine and client)

B1. **Engine retry for random failures.** A unit that died, was lost or was refused for a transient
cause is re-issued by the engine's retry policy before its Map join sees it. This is already true
where a retry policy is declared; make it the default policy for agent states (C2), so a
definition has to opt out.

B2. **Then the coordinator.** When the engine's retries are spent, the unit is offered to the
coordinator once as a recovery instruction (what failed, the cause, and the two lines: respawn or
give up), before the failure route is taken. This replaces today's hidden extra retry in autonomous
runs (`wf/engine.go:1071`). It is declared in the retry policy, so it shows in the graph and the
hash.

B3. **A join says what it needs.** A Map join declares its quorum. Below it, the join fails and
takes the failure route. At or above it but short of full, the join proceeds **and records what was
missing**. No join treats a missing seat as an absent one.

B4. **Degradation is a typed record.** The engine journals one `Degraded` record for each recovered
failure and each unrecovered loss: unit, cause, what was done. `status` lists them. They replace
free-text friction for this class.

B5. **The verdict reads them (client).**
- Recovered: listed in the report under **Friction**, verdict unchanged.
- Unrecovered (a seat lost for good, a roast at its round cap, a suite not run): the report's
  status line says **degraded** with the reasons, and the phase's own verdict can't be `clean`. A
  capped roast is `capped`, with its open findings carried by the findings contract.

B6. **The suite gates a round, not only the end.** Each merge keeps its build check. The full suite
runs at the end of every Code round that merged something, under the merge lock. A red suite files
a fix bead against the round's merges (the existing sweep-fix path) before the next round starts.

Tests:
- a scout that dies once is retried and the roast is clean, with one friction line;
- a scout that dies for good: the coordinator is offered the recovery, declines, and the roast
  reports degraded with the seat named;
- a join below quorum fails; a red suite after a round files a fix bead.

## C. Less ceremony, same types (engine, then client)

C1. **`Then`.** `state.Then(target, label)` for a state with one way out. It replaces the closure
plus edge variable (17 sites in `design.go` and `code.go`).

C2. **Definition-level defaults.** `d.OnFailure(class, target)` and `d.DefaultRetry(policy)` apply
to every state that doesn't declare its own. With a default Blocked route declared, the engine's
"held" fallback has no case left and is removed (audit item 7), and the client's blocked-route lint
becomes an engine lint: every agent state resolves a Blocked route.

C3. **The declared route always wins on exhaustion.** When retries (B1) and the recovery offer (B2)
are spent, the state takes its declared exhausted route. The engine never halts for a human on its
own; a definition that wants a human there routes to a gate. `.NoHalt()` and the engine's
`autonomous()` reader are removed. Autonomy becomes a declared policy on gates, as vision 5.10
says, so it is in the hash.

C4. **Client cleanup.** Remove `edgecheck.go`, the per-state Blocked and retry edges that equal the
default, the `.NoHalt()` calls, and the single-edge closures. Marker types stay for now: removing
them touches every state and buys less.

C5. **`validate` and `done`.** An agent can run `wf validate <unit>` on its result as often as it
likes: it runs the same schema and checks as `done`, prints the same refusals, changes nothing and
never counts. A refused `done` counts as an attempt. `ResubmitsPerAttempt` is removed. Briefs tell
the child to validate before it submits.

## D. Sandbox limits: escalate, record, carry on

D1. **The rule is reversed (engine bootstrap, `wf/bootstrap.go:77`).** When the sandbox blocks a
command the task needs, the child or coordinator requests the harness's out-of-sandbox run. Each
request is reported with the unit's result and journaled as a `Degraded` record (B4) of kind
`escalated`, so the report lists every one.

D2. **What stays (client briefs and rules).**
- A refused request is a blocked failure, as now. The reviewer can refuse, and a session with
  approvals off can't escalate.
- Design writes no environment workarounds into acceptance (F3a), and the graph-gate plan's C
  keeps acceptance to what the environment can prove.
- The preflight facts (F1) still record network and cache state, so a report can say why an
  escalation was needed.

D3. Escalation-and-recovery D's "never request sandbox escalation" and item 80(a) are superseded by
this section. Amend that plan's text when this lands.

## E. Debugging and the test kit (engine)

E1. **wftest plays real definitions.** The Sim has a run directory by default. A fake agent step
can write its declared artifacts and can fail with a class and reason. On a script mismatch the
trace prints itself with named kinds and classes.

E2. **`status` and `journal`.** `status` shows halted and failed children and the reason text.
`journal` prints kind and class names. `wf explain <unit>` prints why a unit is where it is: the
last transition, the route taken and the check or effect that decided it.

E3. **CLI.** `--help` works and names the binary. An ended run prints no `resume:` line unless it
can be resumed.

E4. **A first-definition tutorial** in the engine README, built on one tested example (the
prototype's review loop is a fair candidate), covering the dozen concepts a first definition
needs.

## Order and size

A and C2-C3 first (they change defaults, so they move together), then B, C1 and C4-C5, D, E. About
three sessions. A1 with C4 is the largest single change, and it deletes more than it adds.

Measure: re-run the newcomer prototype brief on a fresh agent after E. The bar is a first
definition that is correct when it is lint-clean, with no engine source read.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- No `ChecksEdge`, `UncheckedFailure`, `NoHalt`, `autonomous()` or `edgecheck.go` remains.
- An e2e run with a killed scout shows the recovery as friction; one with a seat lost for good
  reports degraded. A Codex run that needs an escalation completes and lists it.
- The newcomer re-run meets the bar above. Main or e2e confirms.
