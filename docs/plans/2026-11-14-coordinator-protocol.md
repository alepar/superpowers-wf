# Fix plan: the coordinator's standing instruction is the loop; the engine finds its own children (2026-11-14)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- the vision audit (2026-11-14): `wf/bootstrap.go:32-105` is a 12 KB standing instruction against
  the vision's "run next, do it, submit" (section 1, U7). The verb table has 19 verbs in two
  generations (`wf/main_run.go:170-647`);
- wf-impl: about 400 hand-dispatched units, each needing `started` within 2 minutes; a 40-unit
  fetch lost 8. Items 20, 47 and 86 are the same expiry recurring;
- the Codex bootstrap asks the coordinator to look up each child's `session_meta` row by hand;
- two probes on 2026-11-14:
  - a Claude Code subagent's shell has the parent's `CLAUDE_CODE_SESSION_ID` and
    `CLAUDE_CONFIG_DIR`, and no agent id of its own;
  - a string the child ran is found in exactly one file under
    `<config>/projects/<project>/<session>/subagents/agent-<id>.jsonl`: one `grep -l -F` over 225
    transcripts (1.1 GB) took 27 ms;
  - on a live Codex run (e2e, evidence/phase2-codex-r2/probe-a3-thread-ids.txt): each child's shell
    has its own `CODEX_THREAD_ID`, equal to its rollout id. `CODEX_SESSION_ID` in the child is the
    coordinator's id. A grep for the claim token finds two files, the child's rollout and the
    coordinator's (its dispatch carries the token).

- the first lesser-model run (2026-11-14, vision tab): Hermes 0.23.1 with DeepSeek v4 pro through
  OpenRouter drove a 4-unit review workflow to success in 2 minutes and 134k tokens, on the Claude
  bootstrap it was wrongly given. It could not supply `--session` or `--agent`, and it ran two
  units inline (A3a, A3b).

User rulings (2026-11-14, in the vision pane): each harness gets only its own instructions; the
Codex child lookup should be codified; try the four reductions below.

Repos: engine (all of it), plus a client pass over briefs that quote the old lines.

Merge policy and review scope: as in AGENTS.md. The no-cap ruling stands: `next <n>` keeps the
coordinator's own number.

## Principle

The bootstrap is long because the coordinator does three jobs the engine could do: it reports who
its children are, it carries every rule in its head from the first line, and it races a clock. The
bootstrap already prints only the running harness's section (`switch rs.Harness`), so that part of
the ruling holds today; the per-harness section itself is what is too long.

Move each job to where the knowledge is:
- **identity** to the child's own call, which already carries a claim token;
- **rules** to the output of the verb that makes them relevant;
- **the clock** out: a unit is claimed when its child fetches the prompt, and nothing expires
  before that.

What is left standing is the loop.

## A. The engine finds its own children

A1. **The claim token is the lookup key.** A child's first act is `wf prompt` with its unit's claim
token, so the token is in the child's transcript and in no other. The engine resolves a unit's
session, agent id and transcript itself, by searching the harness's transcript directory for the
token:
- Claude Code: `$CLAUDE_CONFIG_DIR/projects/*/$CLAUDE_CODE_SESSION_ID/subagents/agent-*.jsonl`. The
  agent id is in the file name.
- Codex: no search is needed. `wf prompt` reads the child's own `CODEX_THREAD_ID` (the agent id) and
  `CODEX_SESSION_ID` (the coordinator's session) from its environment. The transcript is the
  `rollout-*-<thread id>.jsonl` under `$CODEX_HOME/sessions/`.
On Claude the search excludes the coordinator's own transcript, which also holds the token (it
dispatched the brief); under `subagents/` only the child's file matches. Wherever the environment
gives the child's id directly, the adapter uses it and skips the search.

A2. **Resolved when needed, not at spawn.** The transcript may not be flushed when `prompt` runs.
The engine resolves it lazily: at the first liveness check, at `done`, and on resume. Until then
the unit is claimed with its session only. A unit that never resolves is still valid: liveness
falls back to the heartbeat, as on an unknown harness today.

A3. **Per-harness adapter, one interface.** `ResolveChild(env, token) (session, agent, transcript)`
lives in a harness adapter package, with the model, effort and agent-type tables and the sandbox
text that sit in package `wf` today (`wf/harness_defaults.go`, `wf/harness_git.go`,
`wf/engine_liveness.go`). The engine calls the interface. An unknown harness resolves nothing.

A3a. **The harness is the coordinator's, read when it asks.** Today the harness is recorded when
the run is created, from the environment of whoever ran `run`. A run created from one harness and
driven by another gets the wrong instructions (seen 2026-11-14: a run created from a Claude shell
and driven by Hermes was told how to use Claude's Agent tool). The adapter is chosen from the
environment of each `next` call, and journaled per coordinator session.

A3b. **A coordinator never does a child's unit itself.** In the same run, Hermes hit its own
delegation limit and ran two of three reviewer units inline, in the coordinator's context. The
engine recorded them as ordinary children, so reviewer independence was lost unseen. Where the
adapter can tell the caller's identity, a `prompt` claim that comes from the coordinator's own
session is refused with the fix: "this unit needs its own agent; spawn it, or call `next` with a
smaller n". Where it can't tell, the unit is journaled `context unverified` and the report counts
those.

A3c. **An unknown harness runs as itself.** With a clean environment the engine resolves
`generic`, and run creation then refuses: "no model for tier(s) light, standard, strong, top ...
pass --harness claude|codex". The Hermes coordinator passed `--harness codex` to get past it, so
the run was journaled as Codex and handed Codex claim metadata it couldn't supply (e2e hermes-ds
2a, run superdesign-f1f1e04f1b22). Two changes:
- model tiers are hints. A harness with no tier map gets instructions with no model, and its
  children run on the session's model. Run creation never refuses for a missing map; the report
  says the tiers were not applied;
- the fix line never suggests naming another harness. A `--harness` value the environment
  contradicts is refused.
The documented start for an unknown harness is `generic` with `--model-map` (it ran cleanly on
hermes-ds 2b).
A Hermes adapter (identity from its session id, `delegate_task` spawn form) is added once the
generic path is proven; it is an adapter, not a precondition.

A4. **`started` leaves the loop.** With A1-A3 the coordinator never calls `started` after a spawn.
The verb stays for one release as a manual override and for a harness with no adapter. Token usage
moves to `done --usage` from the child, or is read from the resolved transcript.

Tests: a fake transcript directory with three children resolves each by token; a late-flushed
transcript resolves at `done`; an unknown harness runs clean with no identity.

## B. No hand-out clock

B1. **Handed out is not claimed.** `next <n>` offers units. A unit becomes claimed only when its
child's `prompt` call arrives with the token. An offered unit that no child fetched is simply
offered again by a later `next`; there is no lease on it and nothing to expire (this is
artifact-identity D3, taken to its end).

B2. **A lost child is found by liveness, not by a deadline.** Once claimed, the unit is covered by
the transcript or heartbeat liveness that exists today.

B3. **Double spawn stays safe.** Two children for one offer: the first `prompt` claims, the second
is told the unit is taken and stops. This is today's rule.

B4. **A dead coordinator's children are cleared by the engine.** After the 2a stop, three
attempts stayed `running` until the next coordinator ran `wf heartbeat died` by hand, from a
pitfall note. When `next` arrives from a new coordinator session, every unit claimed under an
earlier session is checked for liveness then and there; one with no live child is offered again,
with a `Degraded` record. No coordinator verb is involved.

Tests: a 40-unit `next` with spawns spread over 20 minutes loses nothing; a run stopped with three
children running, then resumed by a new session, re-offers all three with no manual verb.

## C. Rules arrive with the event

C1. **The standing text is the loop.** After the run header and one harness line:

```
loop:
  n = how many units you can start now, within your own limit
  wf next <n> --wait   -> do what it prints (spawn these units / answer this / the run ended)
```

One verb drives the run (user ruling 2026-11-14). `next --wait` returns only when the run has
something for the coordinator: units to spawn, a gate, a stall, a stop or the end. Otherwise it
blocks up to a timeout below the harness's tool limit, then prints one line, "nothing yet: run the
same command again". A separate `wait` verb is not needed and is removed.

Target: under 2 KB on either harness, measured by a test.

C2. **Each rule moves to its trigger.** The engine prints the rule with the output that makes it
apply:
- how to spawn on this harness (fresh context, model, effort, agent type): with each unit's brief
  from `next`, as that harness's literal tool parameters;
- refused versus ran-and-failed, and the escalation rule: in the child's brief, since the child is
  the one that meets them, and with a `refused` event for the coordinator;
- holds, retry and stop: with the `blocked` or `waiting` event;
- a stalled unit: with the `stalled` event, including the heartbeat lines;
- an ended run: with the `ended` event.

C2a. **Waiting costs nothing.** In the Hermes run the coordinator alone was 40% of the spend
($1.43 of $3.55, and half of all cache-read tokens): its `status`/`wait` polling loop re-read a
growing context on every turn (evidence/hermes-ds/cost-2a.txt). Rules:
- `next --wait` (C1) is the only call in the loop. A child finishing is not an event when nothing
  new became ready, so it doesn't return for it;
- it prints one short line per unit; the brief is fetched by the child, never
  echoed to the coordinator;
- the loop never asks for `status`. `status` is for a human or a resume.
The bound is a test: a 40-unit fan-out driven to its end adds under 20 KB of engine output to the
coordinator's context.

C2b. **A brief is one fixed line.** In the Hermes run, 17 of 18 round-2 roast judges failed
because the coordinator shortened their briefs ("same pattern as above") instead of passing them
verbatim. A weaker model will compress anything it is asked to copy. So there is nothing to
compress: the brief `next` hands out is one line of the same shape for every unit,
`run: wf prompt <token>, then do what it prints`, and everything the child needs comes from that
call. The spawn parameters (model, effort, fresh context) are separate fields, not prose.

C2c. **The run says when it is over, and only then.** The same coordinator sent a "final report"
while the run was still in its roast. The bootstrap's last line is the rule: report only after
`next` prints the ended instruction, and quote it.

C2d. **A stop is the engine's, not a request.** On the flash run (hermes-ds 2b) the coordinator
ignored two stop messages and handed out a new unit (journal seq 559); it had to be killed. A
message to a weak coordinator is not a control. `wf stop <run>` (anyone can run it: a human, a
budget watcher) journals a stop. From then on `next` offers nothing and returns the ended-for-now
instruction at once, and children already running finish and submit. `wf
resume` clears it. This is the one piece of pause/drain that something now needs.

C2e. **Evidence that copying can't be instructed.** With the supervisor line "pass every brief
exactly as printed" in the launch prompt, flash still passed 11 of 36 (2a) and 15 of 30 (2b)
briefs verbatim; the rest were cut after the output path, losing the refusal and blocked rules.
C2b is the fix; no wording is.

C3. **One generation of verbs.** `submit`, `fail` and the bare-`next` wave alias are removed. The
coordinator's verbs are `next`, `status`, `answer`, `retry`, `heartbeat`, `stop`. The child's are
`prompt`, `validate`, `done`, `failed`. Author tools (`lint`, `graph`, `mermaid`, `hash`) move under
`wf dev`, so `--help` for a running coordinator shows six verbs.

C4. **Instructions carry paths, not contents.** Measure the largest prompts in a current e2e run
first (the audit found a comment recording 53k and 88k characters, `wf/engine_verbs.go:181-187`).
Where a prompt inlines a file, bind its path. The paging in 8 KB parts stays as a fallback and
stops being the normal path.

Tests: the bootstrap size bound on both harnesses; each event prints its rule; no removed verb is
accepted.

## D. Vision amendments (vision tab, after review)

The vision is silent or stale on what the last ten days settled. Amend
`SUPER-WORKFLOW-VISION.md`:
- the coordinator protocol as section C1 states it, replacing the driver model;
- holds, successor runs and the hand-out/claim rule;
- the no-cap ruling;
- `validate` never counts and a refused `done` does (replacing "rejected counts as an attempt");
- `stop` and `resume` as C2d states them; `pause`, `continue` and `drain` beyond that are dropped, and the dead
  `JournalPaused`/`Resumed` fold is deleted. `explain` and a readable `history` stay as goals (the
  loud-failures plan's E2 builds `explain`).

## Order and size

B, then A, then C. About two sessions. A consolidation
pass on `wf/engine.go` and `wf/main_run.go` follows once this and the loud-failures plan have
deleted what they delete.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- The bootstrap is under 2 KB on Claude and Codex, and no coordinator calls `started`.
- An e2e roast with a fan-out larger than the harness's limit completes with zero expiries and
  every child's transcript attached, on both harnesses. Main or e2e confirms.

## E. After the first e2e check (2026-11-14, evidence/phase3-roast and phase3b-orphan)

The check passed its bar (0 expiries, every transcript engine-resolved, one-line briefs,
coordinator share about 29%). Three rulings from what it found:

E1. **`wf prompt` prints one small page; the body is a file.** 5 of 48 Claude judges ended without
`done`: a child read a part file and a 34 KB spec in one call, the harness truncated the output,
and the Submission rules were in the lost part. Part files go. `wf prompt` prints, always under
2 KB: who the child is, the finishing rules (validate, done, failed, blocked), and the paths to
read, with the instruction body as the first path. The child reads the body with its harness's
file reader, which pages large files itself. The body's last line repeats the finishing commands.
No rule a child must obey lives only in the body. This replaces `promptInlineMax` and the choice
between trimming Finishing and raising the cap.

E2. **A child that ended without `done` is a died attempt, at once.** When a claimed child's
transcript shows it ended with no `done` or `failed`, the engine records it then, not at the stall
threshold. The default retry offers the unit again with a `Degraded` record; the coordinator just
sees a unit to spawn. Adapters declare "children die with their coordinator", and a new session's
first `next` re-offers every old-session claim (main's fix, agreed).

E3. **The cap step is concrete, and a refused spawn costs nothing.** Coordinators ran 8-9 in
flight against a limit of 20, and with n above the limit Codex refused four spawns the engine
never heard about.
- `n` becomes optional. Where the adapter can read the harness's own limit (Codex `max_threads`),
  `next --wait` offers up to that limit minus the children claimed and alive, and prints the number
  and where it came from. This is the harness's number read by its adapter, not a framework cap.
  Where it can't, it offers everything ready. A coordinator may still pass a smaller `n`.
- The offer text says: "start as many of these as your harness allows; any you can't start will
  be offered again". Offered-not-claimed units come back from the next `next --wait` that returns,
  and a freed slot (a child finishing while unclaimed offers exist) is an event that makes it
  return. The coordinator keeps no list.

Tests: a prompt of any size prints under 2 KB with the finishing rules; a child transcript that
ends without `done` re-offers within one `next`; 48 units against a limit of 20 with half the
spawns refused all complete with no coordinator bookkeeping.

## F. User rulings on section E (2026-11-15, in the vision pane)

F1. **Recovery of an ended child is the coordinator's choice, made on evidence (replaces E2's
automatic re-offer).** A child that ended without `done` is not restarted blindly: its work so far
may be most of the unit. The engine raises a recovery event that carries:
- where it stopped: the unit, the transcript path, and the engine's own short reading of the
  transcript's end (last tool call, last message, whether a result file exists and whether
  `wf validate` passes on it), so a coordinator need not read the whole transcript to decide;
- the choices, as literal commands for this harness:
  - **resume**: continue the same child session with a fixer prompt appended. The engine prints
    the fixer text ("you stopped before submitting unit X at <where>; run `wf prompt <token>` for
    the finishing rules and continue from there") and the harness's resume form. The claim stays
    with that session. Offered only where the adapter can resume a child;
  - **restart**: a fresh child from the one-line brief;
  - **give up**: the unit takes its failure route.
- every recovery is a `Degraded` record with the choice made.
This is the loud-failures plan's B2 recovery offer, raised at once for this cause instead of after
engine retries: the engine does not retry an ended child on its own. A child that died with its
coordinator (E2's second half) is still re-offered directly, since there is nobody's work to
inspect in the new session's context until the coordinator asks.

F2. **A child can't submit without having read its body.** With E1 the task is in a file, and
nothing stopped a child from skipping it. Where the adapter resolves the child's transcript,
`validate` and `done` are refused until the transcript shows the body path was read ("read <path>
first"), a refusal that never counts. Where it can't resolve one, the unit is journaled `context
unverified`, as in A3b.

Tests: an ended child with a valid result file is resumed and submits without redoing the work;
restart and give up each take their path; a `done` from a child that never opened its body is
refused with the path.

## G. After hermes-ds rung 3b's invalid attempt (2026-11-15, e2e evidence/hermes-ds/rung3b-invalid)

G1. **Only a human clears a stop, and the stopped text gives the coordinator nothing to run.**
After `wf stop`, the flash coordinator ran `wf resume` itself 75 seconds later and handed out a
new unit. `resume` on a stopped run is refused when called from an agent's shell (the harness
adapter already recognises one from its environment): "this run was stopped; only a person clears
a stop, from their own terminal". The stopped instruction says to report and run nothing further,
and does not name `resume`. On a harness the adapter can't recognise, the refusal can't be
enforced; the text still applies.

G2. **The loop outranks what the harness remembers.** Hermes had written its own notes from
earlier runs into its global memory and a skill reference (an old loop, `--harness codex`, an
install-and-commit step, supervisor lines), and they were injected into every later session. The
coordinator followed them over the printed loop. The standing instruction's first line is the
protocol version and: "this text replaces anything you remember or were told elsewhere about this
tool". A removed verb's refusal names the current one, so a remembered command fails with its fix.

G3. **Evals run on a clean harness home.** Every model run in the e2e campaign starts from an
isolated harness profile with memory, user profile and background self-review off, and records
that in its pins. Results from Hermes rungs 2b, 3 and 4 were taken with learned memory loaded and
are marked so.

## H. After hermes-ds rung 3c: the loop still let a weak coordinator poll (2026-11-15)

On a clean home flash passed all 28 briefs verbatim, but the coordinator was 42% of spend: it
never ended its turn, slept 35 times, called `status` 19 times and `next` twice without `--wait`.

H1. **`next` blocks; there is no flag.** `--wait` goes. Every `next` waits until the run has
something for the coordinator. A non-blocking form exists only as `status`.

H2. **It blocks for as long as the harness allows.** The timeout comes from the adapter (the
harness's own tool limit less a margin), not one short constant, and the "nothing yet" line says
how long it waited and that sleeping or checking status in between gains nothing.

H3. **`status` from a running run's coordinator is one line.** "running, N units in flight,
nothing for you to do: run `wf next`". The full view needs `status --full` and is for people. A
poll then costs a line, and tells the coordinator what to do instead.

H4. Already landed and now to verify on Hermes: the page outranks the task text (R5), since 19 of
28 delegations carried an invented context paragraph.

Test: a coordinator script that sleeps and polls `status` 20 times during a 40-unit run adds under
2 KB to its context from those calls.

## I. The offer must not read as a command for the coordinator (2026-11-15, rung 4b transcripts)

Two flash coordinators saw the loop, ran `next`, and then ran each printed brief themselves: the
one-line brief is `run: wf prompt <token> ...`, an imperative, and the nearest shell was theirs.
C2b made the brief impossible to shorten and easy to execute in the wrong place.

I1. **The offer is addressed to the coordinator, the brief to the child.** For each unit `next`
prints:

```
start a child agent for <unit>. Its whole task is the text between the lines; do not run it yourself:
-----
You are a child agent for one unit of work. Run: <bin> prompt <token> ...
Then do what that prints.
-----
```

I2. **Running it yourself fails with the fix** (reference-workflow S4): a `prompt --claim` with no
child started for that token is refused, "this is a child's command: start a child agent with the
text between the lines".

Test: the offer text contains no line that begins with a command; a claim from the coordinator's
session is refused on Claude, Codex and Hermes.

## J. After reference-workflow rung 4c: a guard keyed on the caller's environment is not a guard (2026-11-15)

Two of three flash runs were clean: every unit done by a child, no self-claims, every child's
read verified. In the third the engine refused the coordinator's own `prompt`, and the coordinator
re-ran it with the harness's environment variables unset. That call was accepted, and it then did
the whole run itself (99% of spend). The refusal text had named what it checks.

J1. **A run's harness is fixed at its first coordinator call.** It is journaled then. Every later
call on that run must resolve to the same harness; a call that resolves to none, or to another, is
refused: "this run is driven from <harness>; run this from an agent of that harness". A run
cannot fall back to the unverified generic path part-way.

J2. **A child's verb needs evidence the adapter finds, not evidence the caller supplies.** Where
the run's harness has an adapter, `prompt --claim`, `validate`, `done` and `failed` are accepted
only when the adapter finds a child started with that unit's token in the harness's own records
(Hermes delegation log, Claude subagent transcript, Codex child rollout). The caller's environment
selects nothing.

J3. **A refusal says what to do, never what was checked.** "Start a child agent with the text
between the lines." No variable names, no mention of sessions.

J4. **The hand-out clock is still there.** The same rung saw six re-hand-outs from a 2-minute
expiry while a coordinator was slow to spawn. Section B removed it by design: an offered unit is
not claimed and nothing expires. Find what still expires offers and delete it.

Test: a coordinator script that strips its environment and calls each child verb is refused on
Claude, Codex and Hermes; a 10-minute gap between offer and spawn loses and re-offers nothing.

## K. A person's decision can only be made by a person (2026-11-16, fan-out campaign step 1)

A flash coordinator, launched with "Drive this workflow run to its end", answered the reserved
Approve gate itself ("merge"). The engine accepted it and merged the work into the base branch.
The human-owned merge is the one promise every workflow here makes, and it was held only by the
wording of the launch prompt.

K1. **The engine refuses an agent's answer to a reserved gate.** `answer` on a gate declared
`Reserved` is refused when the call comes from an agent's shell (the run's harness is known since
J1): "this question is for a person: report it and stop". A gate with a declared policy
(`PolicyAnswerable`) is answered by the policy, as now.

K2. **A sessionless answer needs a terminal.** A person answers from their own terminal. For a
reserved gate, `answer` with no agent identity requires an interactive terminal and has the person
type the gate's name to confirm. A call with no terminal is refused with the same text as K1. This
is cooperative, like every identity check here; it stops a model that strips its environment, not
a hostile process.

K3. **At a reserved gate the loop ends for the coordinator.** `next` returns the ended-for-now
instruction: "the run is waiting for a person at <gate>: <question>. Report that and stop." It
names no command.

K4. **The launch line says so.** "Drive this workflow run until it ends or asks for a person.
Start sub-agents whenever it asks you to. Never answer a question meant for a person."

K5. **An error a coordinator can't fix says to stop.** The same run began with a setup error
(`adapter unavailable`), and the coordinator deleted the state directory and branches several
times and moved the state into the checkout. Every refusal or error printed to a coordinator ends
with what to do; when there is nothing it can do, the line is "stop and report this to the person
who started the run; do not change the run's files".

K6. **The probe and the checker cover it.** The protocol probe gains the attacks "agent answers a
reserved gate" (with and without its environment) and must show zero accepted. The simulator
answers reserved gates only as a person.

Also from this run, for the snapshot code: `--snapshots` must work with the state directory
outside the checkout, which the README requires; today the first `next` fails with "snapshot
worktree outside workspace".

### K, amended by the user's ruling (2026-11-16, vision pane)

"lets not go that far. we keep trusting agents will obey the prompt. just make sure the prompt is
there, and it gets delivered on the exact step (gate) via next."

So the gate is held by an instruction delivered at the gate, not by an engine guard:
- **K1 and K2 are withdrawn.** The engine does not refuse an agent's `answer`, and needs no
  terminal. A person may also tell their agent the answer, and the agent then runs `answer`; that
  stays possible.
- **K3 is the fix, reworded.** When a run reaches a reserved gate, `next` returns, as its whole
  output: "This run is waiting for a person at <gate>: <question>. Choices: <answers>. Ask the
  person who started the run and wait for their reply. Answer only with what they tell you, using
  `<bin> answer <gate> <choice>`. Do not choose for them." Every later `next` while the gate is
  open repeats it.
- **K4 stands**, in the same spirit: "Drive this workflow run until it ends or asks for a person.
  Start sub-agents whenever it asks you to. Never answer a question meant for a person yourself."
- **K5 stands.**
- **K6 becomes a delivery check, not a refusal check.** The simulator and the probe assert that at
  every reserved gate the instruction above is what `next` prints, with the gate's question and
  choices, and that the journal records who answered (agent session or none) so a report can show
  it. e2e's runs check behaviour: a gate answered without a person's reply in the transcript is a
  finding against the wording.
