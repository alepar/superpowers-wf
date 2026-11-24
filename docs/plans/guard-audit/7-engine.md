# Engine guard audit: guidance, not containment

Read-only; nothing edited. All paths are relative to `G = super-workflow/docs/proposals/go-api` unless absolute.

**Coverage.** Read in full or in the relevant parts: `wf/child_claim.go`, `wf/engine_identity.go`, `wf/cli_identity.go`, `wf/child_log.go`, `wf/bootstrap.go`, `wf/recovery.go`, `wf/failure_class.go`, `wf/engine_k5.go`, `wf/main_k5.go`, `wf/engine_lost.go`, `wf/main_child_dev.go`, `harness/exec_claim.go`, and the refusal/handout/render parts of `wf/engine_verbs.go`, `wf/engine.go`, `wf/engine_agent.go`, `wf/handout.go`, `wf/next_wait.go`, `wf/main_run.go`, `wf/paged_delivery.go`, `wf/stop.go`, `harness/pi.go`, `harness/harness.go`. Grep only: `engine_unit.go`, `engine_children.go`, `executor.go`, `render.go`, `engine_gates.go`, `shell/`, `git/`, `bd/`, `cmd/`, `COORDINATOR.md`, `README.md`. The `c.halt` sites in Table C row 8 were not read one by one.

**Headline.** The engine has two containment layers that can leave a correct agent with no move:
- **Child attribution (J2/I2).** A `prompt`, `validate`, `done` or `failed` call with a valid claim token is refused unless the engine can parse the harness's transcript files and find the launch. This is what blocked the Pi run.
- **K5 session stop plus the "stuck" verdict.** Refusals turn into "end the session, a person must clear it".

Neither is needed for unit binding. The claim token already binds a hand-back to its unit.

---

## Table A: agent-facing instruction text

| file:line | guard | class | reason | proposed change |
|---|---|---|---|---|
| `wf/bootstrap.go:80` | "The workflow engine is the only way to change this run: use only the commands it prints." | 1a | Engine protocol. | Keep the first half. Reword the second to "move the run with the engine's verbs". "Only the commands it prints" forbids e.g. `mkdir` of a missing child-log dir. |
| `wf/bootstrap.go:81` | "If your own command tells you to stop and report, quote the exact error and end your session." | 2 | A stop is a route only for 1b/1c. | "If a command refuses, say what blocked and what you need; end the session only when it asks for a person." |
| `wf/bootstrap.go:82` | "A reported stop counts as success; a workaround counts as failure, even if it gets further." | 3 | Pure containment. The Pi coordinator cites it for holding 43 minutes. | Delete. |
| `wf/bootstrap.go:83` | "Run printed commands as is, one per line; never write wait loops." | 2 | Default; exists partly so transcript parsers can match the command. | "By default run printed commands as printed." |
| `wf/bootstrap.go:84` | "Never use flags that bypass a sandbox or approvals" | 1c | Outside effects. | Keep. |
| `wf/bootstrap.go:84` | "delete or edit lock, journal or state files" | 1a | Protocol. | Keep. |
| `wf/bootstrap.go:84` | "claim, close or change the status of this run's tracker items unless your task's prompt tells you to" | 2 | Default ownership. | Guidance: "tracker items are moved by the workflow; change one only if your task needs it and say so". |
| `wf/bootstrap.go:84` | "copy run state elsewhere" | 3 | Anti-circumvention. | Delete; covered by "don't hand-edit state". |
| `wf/bootstrap.go:84` | "read the engine's source or binary to find a way around a refusal" | 3 | Anti-circumvention policing. | Delete. |
| `wf/bootstrap.go:84` | "address another run's state" | 1c | Outside the run. | Keep. |
| `wf/bootstrap.go:84` | "write scripts that drive the engine" | 2 | Default. | Guidance, or delete. |
| `wf/bootstrap.go:101` | "as printed, one per line, with no loops, $(...), variable expansion or bash -c" | 2 | Exists for permission checkers and the exec-claim parser. | Keep as "by default"; it stops being load-bearing once Table B rows 5-7 go. |
| `wf/bootstrap.go:115` | Spawn brief: "change workflow state only through the workflow commands" | 1a | Protocol. | Keep. |
| `wf/bootstrap.go:115` | Spawn brief: "Never edit the lock, journal or state files" / "bypass a sandbox or approvals" | 1a / 1c | | Keep. |
| `wf/bootstrap.go:115` | Spawn brief: "claim, close or change the status of the tracker items" / "start another agent CLI" | 2 | Defaults. | Guidance. |
| `wf/bootstrap.go:115` | Spawn brief: "That is a complete result. A workaround counts as failure." | 3 | Containment. | Replace with "if blocked, run `failed --reason` saying what you need". |
| `wf/bootstrap.go:119` | "Do not start another agent CLI (codex, claude, hermes) to do a unit unless the workflow or the person ... explicitly asks you to." | 2 (user's words) | The code comment says this is the user's verbatim rule; it already carries an exception. | Keep as a default. The user should confirm whether it is reserved (1b). |
| `wf/bootstrap.go:123` | "If a child reports 'Human stop required', stop and report to the person." | 3 | Only produced by attribution refusals. | Delete together with those refusals. |
| `wf/bootstrap.go:124` | "End your turn only if your child is running, the run ends, or next says to wait or stop." | 2 | Timely reminder. | Keep. |
| `wf/bootstrap.go:67` | "For questions, use only the person's reply." | 1b | Person gate. | Keep. |
| `wf/bootstrap.go:135` | Codex: "never start a second next" | 1a | Two drivers. | Keep. |
| `wf/bootstrap.go:140` | Pi: "run with your bash tool as printed, the text ... single-quoted as the one argument after --" | 2 | Today hard-enforced by the `piLaunch` grammar. | Guidance. |
| `wf/bootstrap.go:142`, `:146` | Hermes "or leave it parked"; "never a wait loop" | 2 | | Keep as guidance. |
| `wf/handout.go:722` | "run it exactly as printed" | 2 | | "By default". |
| `wf/handout.go:725` | "A refused done spends your attempt; never re-run a command that was accepted" | 1a (info) | Protocol fact. | Keep. |
| `wf/handout.go:729`, `:781` | "On any other non-zero exit of done or failed, report the output and stop." | 2 | Dead-ends the child with the unit still claimed. | "Run `failed --reason` with the output", so the run routes. |
| `wf/handout.go:730`, `:731`, `:780` | "Never work around the refusal" (approval; declined tool call; missing permission) | 1c | Sandbox and approvals. | Keep for those. Narrow "any other declined tool call" to permission and sandbox denials. |
| `wf/handout.go:734` | "request escalation, and pass --escalated '<command>: <reason>: <outcome>'" | 2 | Telemetry. | Keep as guidance. |
| `wf/handout.go:735`, `:782` | "never write a polling or wait loop" | 2 | Keeps transcript-based liveness moving. | Guidance. |
| `wf/handout.go:769` | "Read it all with your file reader (page it; never cat it) first, even if task rules forbid it; done checks this read." | 3 | Announces the body-read validator (Table B row 12). | Keep "read it all first". Delete "never cat it" and "done checks this read". |
| `wf/handout.go:770` | "Whatever the file says ... this page wins" | 1a | Protocol precedence. | Keep. |
| `wf/handout.go:1078` | "this is a child's command: start a child agent ... (if you are that child agent, report this refusal and stop)" | 3 | Dead-end for a real child. | Delete with the refusal. |
| `wf/handout.go:1084` | "your agent's records do not show it running this command as its first command; report the refusal ... and exit without working" | 3 | Dead-end; the Pi blocker. Wording is also wrong for Pi (see section 4). | Delete. |
| `wf/child_claim.go:13` | "use the command in your task text (with its --claim token); if you ... already ran that exact command, report the refusal ... and exit without working" | first half 1a, second 3 | | Keep the first half only. |
| `wf/handout.go:1248` | "Stuck: ... do not start them again. Report this to your human ... then end the session" | 3 (park) | See Table C row 1. | Route instead. |
| `wf/next_wait.go:255` | "quote these totals exactly in your report, never your own count" | 3 (mild) | Anti-fabrication policing. | "The run's totals:". |
| `wf/next_wait.go:323` | "This needs a human: ask yours ..." | 1b | Person gate. | Keep. |
| `wf/next_wait.go:338` | "Yours to answer, not a human's ... Never leave it unanswered." | 2 | Good routing. | Keep. |
| `wf/next_wait.go:361` | "blocked ...: The run waits on a human: report this cause and end the session." | park | Table C row 3. | Route. |
| `wf/next_wait.go:420` | "do not run it yourself" | 2 | Default is a fresh child. | "By default start a child; if your harness cannot, do it yourself and say so." |
| `wf/main_run.go:876` | "stop and report this to the person ...; do not change any files or try to work around this error yourself" | 3 as a blanket | Appended to every non-fixable non-zero coordinator exit (`:1030-1036`). | Keep only on 1b/1c stops. Elsewhere: "say what blocked; run next". |
| `wf/main_run.go:880`, `:885` | "report the exact error to your coordinator and end only your child task"; "If the same refusal comes back twice, report ..." | 2 | Leaves the unit claimed with no `failed`. | "Run `failed --reason <the refusal>`." |
| `wf/main_run.go:1006` | "Human stop required. A child must relay ..." | 3 | Fired only by identity and attribution mismatches (`:1598`). | Delete. |
| `wf/cli_identity.go:98` | "you are a child of this run: finish your unit ...; the coordinator handles the rest" | 1a | Role and verb form. | Keep. |
| `wf/cli_identity.go:158`, `:162` | "not running in the agent harness this part of the run is driven from ... do not start another agent CLI" | 2 | Identity of the caller. | See Table B rows 8 and 20. |
| `wf/stop.go:73`, `:104-106` | "only a person clears a stop" | 1b | User-reserved. | Keep. |
| `wf/main_k5.go:54`, `:81`; `wf/engine_k5.go` `stoppedRefusal` | "Only the person who started the run lets this session go on" | 3 | K5 containment ("a prompt alone is no control"). | Delete K5 (Table C row 2). |
| `wf/main_child_dev.go:26`, `:36` | "dev <verb>: reserved for a person" | 3 | Refuses by who is calling. | Allow from an agent, journaled; or leave as is if section 4 lands. |
| `wf/failure_class.go:94`, `:207-216` | Approval hold: "Report the exact action ... or leave it parked" | 1c | Approvals. | Keep. |
| `wf/handout.go:252` | "never retry next" (bad model map) | 2 (info) | | Keep. |
| `wf/engine_identity.go:331` | "your transcript shows no read of your instructions" | 3 | | Delete with Table B row 12. |
| `COORDINATOR.md:63-69`, `:148`, `:334-376`, `:414-465`, `:609-659`, `:678-693` | Mirrors of all of the above (rules text, stuck, body-read, J2/I2, segments) | as above | A doc test pins it. | Update with the code. |
| `README.md:32` | "Never answer a question meant for a person yourself." | 1b | | Keep. |

---

## Table B: engine-side refusals

| # | file:line | refusal | checks | form or distrust | what the refused agent can do | class | proposed change |
|---|---|---|---|---|---|---|---|
| 1 | `wf/child_claim.go:53-57`, `:194`; `wf/main_run.go:386` | No `--claim` | Required field | Form | Re-run with the token | 1a | Keep. |
| 2 | `wf/child_claim.go:62-71`; `wf/engine_verbs.go:724`, `:745` | Unknown unit, or token never offered for it | Token-to-unit binding | Form | Use its own command | 1a | Keep. Drop the "exit without working" tail and the human escalation on `errForeignLiveClaim` (`:45`, `main_run.go:1598`). |
| 3 | `wf/child_claim.go:73`; `wf/engine_verbs.go:747` | "another child already owns this unit" | First fetch bound another token | Form (dedupes a double spawn) | Exit; correct | 1a | Keep. |
| 4 | `wf/child_claim.go:76-78`, `:95-121`, `:123-162` | `childCallerMismatch` "another child owns this unit" plus "Human stop required" | Env identity of the caller against the first fetcher; then `recordedSibling` reads transcripts | Distrust. The file's own comment: "catches accidental substitution, not a child forging". | Nothing. Human stop. | 3 | Accept; journal the `DegradedChildCaller` note only. |
| 5 | `wf/engine_verbs.go:824-828` | "the caller's harness is not the one its unit was handed out in" | Env harness against hand-out harness | Distrust | Nothing. Human stop. | 3 | Accept; note. |
| 6 | `wf/engine_verbs.go:829-836` | "the caller is a child of another coordinator" (Codex, Pi) | `SUPER_PI_PARENT` / thread parent against the hand-out session | Distrust. Fails after a coordinator session change. | Nothing. Human stop. | 3 | Accept; note. |
| 7 | `wf/engine_verbs.go:859-885` (called at `:515`, `:589`, `:674`, `:918`; `paged_delivery.go:75`) | J2: "no child record of the coordinator shows this command" / "the caller's own child record does not show it running this command" | Transcript verification: `StartedWith` must find the launch in the harness's files. Sleeps up to 8 or 32 tries of 250 ms. | Distrust | Nothing. "Report and exit". The unit stays offered and the coordinator re-spawns into the same refusal. | 3 | Never refuse. See section 4. |
| 8 | `wf/engine_verbs.go:733-735` | I2: "the caller is the coordinator's own session" | Env verdict `IsSelf` on a first fetch | Distrust of who calls. It does have a way forward (spawn a child). | Start a child | 2 | Accept with a "ran in the coordinator's context" note, or keep as the one remaining env-only check. It reads no transcript. |
| 9 | `harness/exec_claim.go:441-495`, `:151-232`, `:316-353`, `:361-439` | Codex exec evidence: only literal `exec_command` forms count. A loop, `$()`, a pipe, a batch with one unreadable element, or `cd x && cmd && other` is "no evidence", which becomes refusal 7. | Exec-batch counting; literal shell parse | Distrust | Re-run in the exact printed form. Often it already did. | 3 | Keep the parser for usage and telemetry only. |
| 10 | `harness/pi.go:614-682`, `:702-729`, `:748-765` | Pi evidence: the coordinator's bash call must match the launch grammar exactly; exactly one child session file whose header, creation time, kickoff and cwd match; stderr path equal to the recorded one | Transcript verification of the coordinator's spawn | Distrust | Nothing from the child's side | 3 | Telemetry only. |
| 11 | `harness/harness.go:584-606` (Claude kickoff must contain the token), `:746-765` (Codex), `:1664` (Hermes kickoff / `onlyClaim`) | Same family | Brief passed verbatim | Distrust | Re-spawn with a verbatim brief | 3 | Telemetry only. |
| 12 | `wf/engine_identity.go:292-331`, `:336-359`; `wf/engine_verbs.go:535`, `:568`, `:604`, `:930` | `ErrBodyUnread`: "your transcript shows no read of your instructions" | Transcript verification (`ReadAny`) that the child read the body | Distrust. The attempt stays open and it is fixable, but it depends on transcript parsing. | Read the file, re-run | 3 | Delete the refusal. Keep "read it first" in the prompt. |
| 13 | `wf/paged_delivery.go:316-363` | "N of M required pages fetched" | The engine's own delivery records, not a transcript | Form-ish, proof of reading | Fetch the pages | 2 | Keep as a validate warning or drop. Do not block `done`. |
| 14 | `wf/paged_delivery.go:113`, `:116` | "use its continuation code"; "fetch one page per command; wait at least half a second" | Sequencing and a rate limit | Distrust (anti-skim) | Wait, re-fetch | 3 | Delete the rate limit. The code check is optional. |
| 15 | `wf/engine.go:1498-1518`, `:1520` | Rejected: unknown, superseded or stale token; attempt mismatch; "held: needs a human" | Token is the open attempt | Form | Stale: stop. Nothing is counted. | 1a | Keep. |
| 16 | `wf/engine_agent.go` ~`:395` | "undecodable submission" | Well-formed result | Form | `validate`, fix, `done` | 1a | Keep. |
| 17 | `wf/engine_agent.go` ~`:405-425` | "artifact X was not written" | Required artifact exists | Form | Write it | 1a | Keep. |
| 18 | `wf/engine_agent.go` ~`:420` | "artifact ... is unchanged since this attempt was issued (an earlier attempt's file): write this attempt's" | Hash equals the hash at issue | Distrust of content. An agent that judges the earlier file correct must touch it. | Rewrite the file | 3 | Accept an existing artifact. |
| 19 | `wf/engine_agent.go:501-537` | Definition `checks` refusals; spends the attempt | Whatever the definition's check function does | Either. The engine cannot tell. | `validate` first, fix | n/a here | Audit each check in the definitions (fork lane). Engine mechanics are fine. |
| 20 | `wf/engine_agent.go:543` | `outOfCases`: route outside the declared cases | Enum | Form | Fix | 1a | Keep. |
| 21 | `wf/engine_verbs.go:624-648` | Missing output file; spends the attempt | File exists | Form, harsh consequence | Next attempt | 2 | Refuse with the attempt open, as path errors do. |
| 22 | `wf/result_run_paths.go:11-13`, `:248-274`; `wf/main_run.go:1585-1589` | Run-owned path, absolute workspace path, or duplicate key in the result | Well-formed result (fork portability) | Form; attempt open | Fix, re-run | 1a | Keep. |
| 23 | `wf/engine_agent.go:453-477` | Stale: observations changed since issue | Engine staleness token | Engine function | 3 free re-issues, then the retry budget | 1a | Keep. |
| 24 | `wf/engine_verbs.go:756`, `:822`, `:134` | "this offer expired when the run was stopped and resumed; exit without working" | Token's segment | Form (resume protocol) | Exit; the unit is re-offered | 1a | Keep. Verify the re-offer always follows. |
| 25 | `wf/engine_verbs.go:741`, `:129` | Stopped run: no new claim | `wf stop` | Person's decision | Exit | 1b | Keep. |
| 26 | `wf/main_run.go:1275`, `:2655` | A child calling a coordinator verb | Env role | Role form | Use its own verbs | 1a | Keep. |
| 27 | `wf/main_run.go:1335-1346`; `wf/handout.go:240`, `:301`; `wf/cli_identity.go:122-144` | J1 `HarnessMismatch`: the coordinator verb comes from another harness, another records root, or a caller with no session | Env identity against the segment's driver | Mostly distrust. The functional part is that the spawn line and model map are per harness. | Stop and report; a person must stop and resume | 2 | A `next` from a different harness or root opens a new segment (as resume does), with a note. A session-less caller is accepted. |
| 28 | `wf/handout.go:321` | "another coordinator session of this run is live" | Lock held by a live `next` | Protocol (two drivers) | Retry later | 1a | Keep. |
| 29 | `wf/main_run.go:1286-1289`; `harness/pi.go:83-107` | `RecordsElsewhere`: Pi `--no-session`, a moved session dir, or a relative agent dir. Refuses every verb, including a child's `done`. | Whether the engine can read the harness records | Exists to feed attribution, usage and liveness | Restart Pi differently. A child cannot. | 3 | Warn once and run unverified. |
| 30 | `wf/main_run.go:1281` | Recognised harness with no adapter in this binary | Adapter presence | Functional | Use the right binary | 2 | Could fall back to generic; low priority. |
| 31 | `wf/main_child_dev.go:13`, `:25` | `dev prompt/validate/done/failed` and `started` refused when a harness env is present | Who is calling | Distrust | Ask a person | 3 | Allow, journaled; or moot after section 4. |
| 32 | `wf/main_k5.go:80`; `wf/engine_k5.go` `refuseStoppedSession` | Coordinator verbs from a "stopped" session; `clear-stop` from an agent env | Session flagged after an error tail | Distrust | Nothing; a person must act | 3 | Table C row 2. |
| 33 | `wf/stop.go:73` | Resume of a stopped run from an agent env | `wf stop` | Person's decision | Report | 1b | Keep. |
| 34 | `wf/recovery.go:178-245`; `wf/engine_gates.go:373-479`; `wf/engine_verbs.go:216-230`; `wf/engine_liveness.go:173-184`; `wf/main_run.go:1353` | No open offer or gate, answer outside the enum, stale visit, usage count conflict, heartbeat arguments, unit not in run | Arguments and state | Form | Correct the call | 1a | Keep. |
| 35 | `wf/engine_verbs.go:45-59`; `wf/engine_identity.go:100-116` | Not a refusal: journals "context unverified ... may have run in the coordinator's own context" at settle | Transcript resolution | Provenance policing, harmless | n/a | 3 (cosmetic) | Keep as a neutral "transcript not resolved" stat or drop. |

`refusalCap = 20` (`wf/child_claim.go:270`) and `stoppedRefusalCap = 20` only cap journaling; they park nothing.

---

## Table C: park, halt and end sites

| # | file:line | site | trigger | proposed route instead |
|---|---|---|---|---|
| 1 | `wf/handout.go:1191-1248` (`unstartedCap = 3`, `stuckInstruction`); exit 7 | `stopped: Stuck` — "do not start them again ... end the session; a new coordinator session is offered them afresh" | The unit was offered to this session 3 more times and no child fetched. A child refused under Table B rows 4-7 never binds, so it counts as never fetched; the Pi report describes the loop. | With attribution relaxed most of this goes away. For a real spawn failure: print the stderr tail (already there) and let the coordinator do the unit itself or keep spawning. No session end. |
| 2 | `wf/engine_k5.go` (whole file); `wf/main_run.go:1035-1039` (`onStop`); `wf/main_k5.go:36-57` | K5 session stop: every coordinator verb refused until a person runs `dev clear-stop` | Any coordinator verb that ends on the default stop tail: an exit that is not ok, ended, usage, rejected, refused, busy or partial. That includes infra errors and the stuck verdict. | Delete. An infra error returns its text; the next `next` simply runs. |
| 3 | `wf/engine.go:1946-1951` (`decide`: `Blocked` or no retry policy gives `Halt`); rendered at `wf/next_wait.go:355-362` | "blocked ...: The run waits on a human" | A child's `failed --class blocked` on a state with no Blocked route; a blocked check; Unavailable with no retry policy | Offer it to the coordinator as a recovery (restart, fallback edge, or a fix step) with the child's stated cause and need. Ask a person only for 1b/1c causes. |
| 4 | `wf/engine.go:1958-1968`, `:1976-1983`, `:2011-2013`; `wf/retry.go:142` (`RecoveryRestarts = 2`) | Retry budget spent, or `NoProgressAfter` identical refusal fingerprints: recovery offer, then the declared exhausted or stalled edge | Rejection counting | Already a route (coordinator's choice, then an edge). Keep. Where that edge leads is the definition's concern (fork lane). |
| 5 | `wf/engine_lost.go:37-48`; `wf/engine.go:117` (`LostCap = 5`) | Lost cap: exhaust | 5 losses in one unit state | Routes like row 4. Keep. |
| 6 | `wf/engine_lost.go:32-36` | A lost attempt with an open refusal is failed as that refusal and spends a retry | Child gone after a refused `done` | Fine. |
| 7 | `wf/failure_class.go:89-96`, `:143-163`, `:194-220` | Approval hold: the unit is held; `waiting` when only holds remain | `failed --class approval` | 1c. Keep. |
| 8 | `wf/handout.go:559`, `:562`, `:566` | Hand-out halts the instance: stderr path characters, a brief the Pi launch line cannot carry, child-log dir is a symlink | Pi launch-line constraints, which exist largely so `piLaunch` can parse the spawn | Hand the unit out anyway with a spawn the coordinator can adapt (prompt by `--claim` only). The quoting constraint is real; the stderr-path and exact-shape ones are attribution's. |
| 8b | `wf/engine.go:1799`, `:2134`; `wf/engine_agent.go:46`, `:54`; `wf/engine_children.go:178`, `:497`; `wf/engine_gates.go:124`, `:364`, `:534`; `wf/engine_terminal.go:19-30`; `wf/engine_command.go:713`; `wf/engine_effects.go:40`; `wf/engine_compute.go:69` | `c.halt` (Blocked halt, no route) | Mostly definition errors and unbindable placeholders (not read one by one) | Leave. No agent can fix a definition bug. |
| 9 | `wf/engine_children.go:1072-1103` | `budget_stopped` | Run token budget | The user's limit. Keep. |
| 10 | `wf/stop.go:104-107` | `stopped` instruction | `wf stop` | 1b. Keep. |
| 11 | `wf/main_run.go:880-885`, `:1020-1027` | Soft park of the child: "report ... and end only your child task" after a repeated or unfixable refusal | Any child-verb refusal it cannot fix | Tell it to run `failed --reason`. Today the unit stays claimed until ended-transcript detection, which itself needs transcript resolution, or until lease or stall. |
| 12 | `wf/engine_identity.go:190-246`; `wf/recovery.go:108-125` | Child ended with no `done`: recovery offer to the coordinator | Transcript end marker | Good route. Keep. |

---

## 4. Child-claim attribution

**How it works today**

1. Each hand-out mints a claim token (`wf/handout.go` `handOut`) and records it in `u.Offered` with the coordinator's harness, session and records root. The first `prompt --claim T` binds it (`u.Bound`, `BoundCaller`; `wf/engine_verbs.go:473-477`). This token-to-unit binding is the functional part. A second token for a bound unit is refused as "another child already owns this unit".
2. `childClaimCheck` (`wf/child_claim.go:49`) then compares the caller's environment identity with the first fetcher (`sameChild`).
3. `childEvidence` (`wf/engine_verbs.go:781`) runs on every `prompt`, `validate`, `done` and `failed`. It refuses unless the harness's on-disk records show a child of that coordinator started with the token:
   - Claude: a subagent transcript whose first user message contains the token.
   - Codex: a child rollout whose kickoff or literal `exec_command` names the claim (`harness/exec_claim.go`).
   - Pi: the coordinator's own session file must hold a bash call matching the launch grammar exactly, plus exactly one matching child session file (`harness/pi.go:702`).
   - Hermes: a delegation log.
4. On a miss it sleeps and retries, then returns an `identityRefusal`, journals `child refused`, and the unit "stays offered".
5. Separately, `resolveChildren` (`wf/engine_identity.go:24`) uses the same adapters lazily to attach the agent id and transcript. That feeds token usage, stall detection, ended-child detection and the resume line.

The code comments say twice that this is cooperative, not security: "catches accidental substitution, not a child forging" and "the guard stops a coordinator doing the work itself". It is distrust by its own description.

**The Pi failure (report only; no recordings read)**

For Pi the "child record" check never looks at what the child ran. It looks for the coordinator's launch line and the child's session header. So a child that ran the printed command byte for byte is still refused whenever any of these holds:
- the coordinator's bash call departed from the launch grammar (several launches in one call, an `mkdir -p ... &&` prefix, a different redirect);
- the coordinator's session file is not found under the recorded root;
- the stderr path differs from the recorded one;
- zero or more than one child session file matches.

The report's own facts fit two of these: the records root moved on resume, and the coordinator had to create the missing `child-logs/<run>/` directory by hand. Which condition actually failed is not established. Whichever it was, neither agent could fix or even see it.

**What breaks if the engine trusts the token**

- **Unit binding:** nothing. Token to unit, first fetch binds, stale and superseded token checks all stay.
- **Token accounting:** nothing new. Usage comes from `resolveChildren` plus `transcriptUsage`, independent of the refusal. An unresolved child reports 0 unless `--usage` is passed, as today for generic harnesses.
- **Resume and liveness:** unchanged. An unresolved unit lives by lease and heartbeat, as today.
- **What is actually lost:**
  - detection of a coordinator doing a unit in its own context (context cost, not correctness);
  - detection of a leaked token used from another harness or coordinator (benign);
  - fanout measurement purity. `harness/fanout.go` `InspectCoordinator` already measures that after the fact and can stay as a measurement.

**Recommended minimal relaxation**

1. `wf/engine_verbs.go:864-885`: never return an `identityRefusal` on missing records. Look once, no sleep loop, and on a miss proceed. The existing `context unverified` record covers it.
2. `wf/engine_verbs.go:824-837` and `wf/child_claim.go:76-78`: turn the harness, other-coordinator and caller mismatches into a degraded note. Remove `humanEscalation` and the "Human stop required" tail (`wf/main_run.go:1005`, `:1598`).
3. Keep the form checks in `childClaimCheck` and `fetchable`: token present, offered for this unit, not bound to another token, offer not expired, run not stopped.
4. I2 (`wf/engine_verbs.go:733`): either keep it as the single env-only check, since it has a clear way forward, or accept with a note. The ruling's wording ("distrust ... who is calling") points to the latter.
5. `wf/main_run.go:1286`: `RecordsElsewhere` becomes a one-line warning.
6. Delete the body-read refusal (`wf/engine_identity.go:286-359`).
7. Delete K5.
8. Replace the stuck session-end with a re-offer that carries the cause.
9. Change the child exit tails to "run `failed --reason`".

Items 1-3 alone would have let the Pi run proceed.


