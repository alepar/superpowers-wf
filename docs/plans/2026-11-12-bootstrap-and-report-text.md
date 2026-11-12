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

A3. **run.md says which run it is (third round; this item now owns it).**
- `runMDCreateScript` already takes the skill title and the initial phase. The supercode and
  superdesign entries never pass them, so their run.md is titled super-auto with phase design.
- Every entry passes its own title and initial phase.
- The epic id goes into run.md as an `epic:` field once it is known: decompose for design, input for
  code. It also goes into the terminal result JSON of every entry that has an epic.
- If SKILL.md promises the epic in `wf status`, correct it to say run.md and the result. The engine
  status has no client fields, and adding one isn't worth it for this.
- This replaces the matching small items in the sw-2ku plan and in `2026-11-12-e2e-r3-blockers.md`.
- Test: for each entry, the run.md header names that entry, its phase is that entry's first phase,
  and `epic:` is present once known. Assert it with a test, because two rounds of prose fixes
  missed it.

A4. **No prompt commits a record.**
- `coverage-apply-prompt.md` tells the agent to commit the coverage ledger. Since sw-2ku that ledger
  lives under gitignored `{records}`.
- Fix the class, not the one prompt:
  - audit every prompt reachable from go/superauto for an instruction to commit a path bound under
    `{records}`, and remove it;
  - specs and other design artifacts stay committed;
  - add a test that fails when a reachable prompt binds a `{records}` path and also tells the agent
    to commit it.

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

B6. **Allocated paths are literal.**
- Output paths the engine allocates are percent-encoded today (`#` becomes `%23`, `.` becomes
  `%2E`). Children write the decoded name, so `wf done` exits 2. In r4 one child fixed this itself
  and one stalled.
- Fix it at the source: the engine renders every allocated path from a filesystem-safe slug of the
  unit name, so there is nothing for a shell or an agent to decode.
  - The slug uses only `[A-Za-z0-9._-]`; every other character becomes `-`.
  - A short hash of the full name follows, for uniqueness.
- `done` keeps accepting exactly one spelling. Accepting the decoded form as well would give one
  output two names.
- Existing journals keep their recorded paths on resume.
- Test: a unit name with `#`, `.` and `/` gets a path that a shell round-trip leaves unchanged, and
  `done` at that path is accepted.

## Done means

- `go test ./...` is green in the repo or repos each part touches.
- e2e's next round follows the printed bootstrap literally on claude-1 and codex-2 with no
  repeated events, no hand-built identity recipe, and with usage recorded.
- A design roast's header shows the design scope and a profile with its source.

Size: Part A is small to medium (A3 and A4 are audits with tests). Part B is about half a session.
