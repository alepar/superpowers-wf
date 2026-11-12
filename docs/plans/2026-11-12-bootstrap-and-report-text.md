# Fix plan: bootstrap loop and roast report header (2026-11-12)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence: `/var/home/alepar/AleCode/super-workflow-e2e/evidence/phase1-r4/` (the roast lane on
claude-1 succeeded) and earlier rounds. Every item below was seen in two or more lanes.

Two parts, which can land separately:
- **Part A** is client-only (superpowers-wf). It is cheap enough to fold into wf-impl's item-26 run
  (`2026-11-12-standalone-supercode-finish.md`) if main wants that.
- **Part B** is the engine bootstrap (super-workflow `wf/bootstrap.go`, `wf/main_run.go`). It starts
  after wf-quick's r3 plan lands, because that plan rewrites the same bootstrap text (B4 removes the
  slots formula, B3 adds late attach, F adds effort).

Merge policy and review scope: as in AGENTS.md.

## Principle

The bootstrap is the only manual a coordinator gets. Every command it prints must be correct when
followed literally, on every harness it names. The report header must describe the run it heads.

## Part A: roast report header (client)

A1. **The scope line follows the mode.**
- `report.go` writes "Scope: code only; excluding <ReviewExcludes>" for every roast, so a design
  roast mislabels itself.
- PR mode keeps today's line.
- Design mode prints "Scope: design documents: <paths>", the spec paths the roast was given.

A2. **Wire the risk profile; don't drop it.**
- 6.8 states the profile in the header on purpose (`super-roast-workflow.md` §1+§6 ruling: it is
  shown "so a wrong or biased inference is visible and correctable").
- The Go port has no path that supplies it. The hand-assemble prompt already says to infer it when
  "not supplied by the caller", but the header reads only the param, so it prints
  "not supplied by the caller".
- Fix:
  - superroast and the superauto roast child take an optional `profile` param;
  - the assembler's typed result carries `profile` and `profileSource: supplied | inferred`, and
    infers the profile when it isn't supplied, as its prompt already says;
  - the header renders `profile (assumed): <profile> (inferred)` or `(supplied)`.
- `run --help` and the skill docs name the param.

Tests:
- a design roast's header has the design scope line;
- a roast with no profile param renders the inferred profile;
- a supplied profile renders as supplied.

## Part B: bootstrap loop (engine, after wf-quick lands)

B1. **`wf wait` carries its cursor.**
- The bootstrap prints `wait --since <seq>` with the last seq the coordinator has seen, and says to
  carry each result's last seq forward.
- A literal follower must never be shown the same event twice. This is the third round where e2e
  spun on a repeated event.
- Test: following the printed loop literally never returns an event twice.

B2. **Correct per-harness identity recipes.**
- Today `bootstrap.go` says that on Claude Code the coordinator's session id comes from the hook
  context. Replace the recipe for each harness with what is observed in e2e:
  - Claude Code:
    - the coordinator session is `$CLAUDE_CODE_SESSION_ID`;
    - the child agent id and transcript come from the Agent tool's result;
    - the transcript is the realpath of the result's `output_file`.
  - Codex: keep the session-file lookup and add the late-attach rule (wf-quick B3).
- The item-26 plan covers only the client prompts; this item fixes the engine text.

B3. **Instructions name the agent type.**
- Every agent instruction carries `agentType`. The bootstrap maps it per harness: on Claude Code it
  is `general-purpose`, and on Codex it is omitted.
- Effort comes with wf-quick F; render both fields the same way.

B4. **Token usage is attached by the coordinator.**
- A child can't know its own token count; the coordinator sees it in the spawn result.
- Extend wf-quick B3's metadata attach: `wf started <unit> --usage tokens=N` is accepted after the
  child ends, and it is journaled as usage for that attempt.
- The bootstrap says to attach usage when a child returns. `done --usage` stays for harnesses where
  the child does know its count.
- Test: usage attached after done shows up in stats.

B5. **Command edges.**
- `wf wait --help` (and `--help` on every verb) prints help without needing a run.
- `next` on an ended run prints only the `ended` record (12.3) and its cause, not the full loop text.

## Done means

- `go test ./...` is green in the repo or repos each part touches.
- e2e's next round follows the printed bootstrap literally on claude-1 and codex-2 with no
  repeated events, no hand-built identity recipe, and with usage recorded.
- A design roast's header shows the design scope and a profile with its source.

Size: Part A is small. Part B is about half a session.
