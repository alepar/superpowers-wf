# sw-2ku framework fix round — design

## Goal

Implement the fix plan `docs/plans/2026-11-10-sw-2ku-fix-round.md` (sw-2ku items 1-11 plus its
small items) exactly, in its order I, II, III, IV, V, so that every bullet of its "Done means"
section holds: run records live outside the tree, readiness is decidable by the run, machine
contracts are structured, dispatch context and suite measurement are explicit, and the replay
harness is hermetic. Client changes land on `super-auto/sw-2ku-fix-round`; engine changes land on
`wf-impl/sw-2ku` in `/var/home/alepar/AleCode/super-workflow/.worktrees/sw-2ku`.

## Requirement baseline

Source: super-auto run input (goal text handed in by the coordinator at launch, recorded as
`idea:` in run.md, run tag `sw-2ku-fix-round-20261111T121726`, 2026-11-11).

### Human request

> Implement the fix plan docs/plans/2026-11-10-sw-2ku-fix-round.md (sw-2ku items 1-11 plus its small items). The plan is the spec: follow it exactly, including the order (I, II, III, IV, V) and its "Done means" section. Item list and evidence: `bd show sw-2ku` in /var/home/alepar/AleCode/super-workflow; /var/home/alepar/AleCode/super-workflow-e2e/evidence/phase1-r2/. Keep it tight: fix each of the four defects once, no gold-plating.
>
> Two repos:
> - Client changes: this repo (superpowers-wf), on the run's super-auto branch (base wf-impl/run-base = fork main 65cede52 plus a strip-at-landing commit that un-ignores docs/superpowers/runs/).
> - Engine changes (docs/proposals/go-api of super-workflow): commit them on branch wf-impl/sw-2ku in the existing worktree /var/home/alepar/AleCode/super-workflow/.worktrees/sw-2ku (base super-workflow main be4c948). Never edit or commit on super-workflow main. In every new superpowers-wf worktree, link the engine with `SUPER_WORKFLOW_ENGINE=/var/home/alepar/AleCode/super-workflow/.worktrees/sw-2ku/docs/proposals/go-api bash go/scripts/link-engine`. Never set `git config superpowers-wf.engineDir`.
>
> Constraints:
> - Do not push and do not merge to either main; the coordinator lands each branch as one squashed commit.
> - Never touch alepar/superpowers, obra/superpowers, any installed plugin cache, or any Codex/Claude profile or sandbox setting. Read the Codex CLI docs only to cite the verified no-fork spawn parameter (IV1).
> - Reviews, the final review and roasts cover code only: never review docs/superpowers/runs/**, evidence/** or .superpowers/** (AGENTS.md Review scope).
> - Tests must not depend on the ambient harness env (CLAUDECODE, CLAUDE_CODE_ENTRYPOINT, CODEX_THREAD_ID).
> - Gates: `bash go/scripts/test` in superpowers-wf, `go test ./...` in the engine module, and `bash scripts/test-suite` (it includes the replay harness that item 11 fixes).

### Requirements

- B1 · "Implement the fix plan docs/plans/2026-11-10-sw-2ku-fix-round.md (sw-2ku items 1-11 plus its small items)." · source: run input
- B2 · "The plan is the spec: follow it exactly, including the order (I, II, III, IV, V) and its \"Done means\" section." · source: run input
- B3 · "Keep it tight: fix each of the four defects once, no gold-plating." · source: run input
- B4 · "Client changes: this repo (superpowers-wf), on the run's super-auto branch" · source: run input
- B5 · "Engine changes (docs/proposals/go-api of super-workflow): commit them on branch wf-impl/sw-2ku in the existing worktree /var/home/alepar/AleCode/super-workflow/.worktrees/sw-2ku (base super-workflow main be4c948). Never edit or commit on super-workflow main." · source: run input
- B6 · "In every new superpowers-wf worktree, link the engine with `SUPER_WORKFLOW_ENGINE=/var/home/alepar/AleCode/super-workflow/.worktrees/sw-2ku/docs/proposals/go-api bash go/scripts/link-engine`. Never set `git config superpowers-wf.engineDir`." · source: run input
- B7 · "Do not push and do not merge to either main; the coordinator lands each branch as one squashed commit." · source: run input
- B8 · "Never touch alepar/superpowers, obra/superpowers, any installed plugin cache, or any Codex/Claude profile or sandbox setting. Read the Codex CLI docs only to cite the verified no-fork spawn parameter (IV1)." · source: run input
- B9 · "Reviews, the final review and roasts cover code only: never review docs/superpowers/runs/**, evidence/** or .superpowers/** (AGENTS.md Review scope)." · source: run input
- B10 · "Tests must not depend on the ambient harness env (CLAUDECODE, CLAUDE_CODE_ENTRYPOINT, CODEX_THREAD_ID)." · source: run input
- B11 · "Gates: `bash go/scripts/test` in superpowers-wf, `go test ./...` in the engine module, and `bash scripts/test-suite` (it includes the replay harness that item 11 fixes)." · source: run input

### Human scope changes

- B6 amended by the coordinator (main), 2026-11-11, after the run started: the run-input form (`SUPER_WORKFLOW_ENGINE` in each shell, never set `superpowers-wf.engineDir`) does not reach subagent shells or the detached suite runner. Replacement: `extensions.worktreeConfig` is enabled on the fork repo, and the coordinator sets `git config --worktree superpowers-wf.engineDir <engine worktree>` on the integration worktree and on each task worktree it creates or that super-code creates; the main checkout stays unset. `link-engine` already reads that key, so every gate and the detached suite runner resolve the sw-2ku engine without code changes. This is run operation, not product scope: no task changes `link-engine`.
- IV2 engine timing dropped by the coordinator (main), 2026-11-11, design fix round 2 (f14): no `RunResult` `Start`/`End`/`DurationMs` engine change. The suite measurement JSON carries the duration and the tested tip, which satisfies plan IV2. spw-4dv.3 is closed as superseded.

## Problem description

The e2e phase-1 runs and the spw-tc4 handback produced eleven sw-2ku symptoms. The fix plan traces
them to four defects in the run model: (I) the integration branch carries run bookkeeping,
(II) readiness mixes checkable facts with caller-owned decisions so an autonomous run never
returns `ready`, (III) machine-to-machine contracts are markdown that gets scraped back, and
(IV) dispatch context and suite measurement are left to the coordinator's guess; plus a
host-dependent replay-harness case (V). The plan is the authority for *what*; this spec fixes the
*where* and *how* against the current code so each defect is fixed once, in one place.

## Main challenges

The path constants (`RunDirPath`, `RunMDPath`, `PlanWorkspacePath`, `SpecPath`, `treeDumpPath`,
the design-scope and amend paths in `go/superauto/contracts.go`, `skills.go`, `design_scope.go`,
`redesign.go`) are referenced by every phase, every script argv and many prompts, and record paths
are also spelled literally in definitions, prompts and scripts (`roast.go` assembled and ledger
paths, `code.go` `taskFile()`, `sdd-workspace`, `review-package`, `task-brief`), so I must be a
mechanical, complete re-rooting rather than a scatter of edits, with a guard that fails on a missed
literal. Specs currently live *inside*
`RunDirPath`, yet the plan keeps specs on the branch while forbidding any file under
`docs/superpowers/runs/` there. The engine has no binding for the state dir and does not record a unit's context
mode, so I1 and IV1 each need a small engine change on a different repo and branch. super-code is single-repo (sw-2ku note, item 14): a task whose diff lives in the engine
would be reviewed against the wrong repo, so this run does not drive the engine tasks (§Two repos). III1 touches every parsed agent output, so it must be bounded by
an explicit inventory, not open-ended.

## Key decisions made

Records root is a new engine builtin binding `{records}`; every run-record path template becomes
records-relative and `inWorktree` becomes `inRecords`. Specs move out of the run dir to
`docs/superpowers/specs/{slug}/` and stay committed. Only the two run.md `git.Commit` effects go;
the four spec commits stay. `ReviewExcludes` is one exported Go list plus one generated shell
pathspec array consumed by every diff site. The final review result becomes a structured JSON
type with `ready` and `acceptance`; `report-verdict` is retired as a parser of agent markdown.
The report is rendered in Go by a `wf.Compute` + write effect, replacing the report-drafter agent.
The suite script stays the measurer and reports its measurement (with its duration and the tip it
tested) through the effect result, carried forward as the
suite receipt. `__suite-measurement` is removed. Engine work and
client work are separate tasks, each single-repo.

## Decision points, by section

### I1 — where `{records}` comes from

**Recommended:** add an engine builtin placeholder `records` to `scope.lookup`
(`wf/engine_bind.go`), resolving to the absolute `<RunDir(run)>/records`, created on first use.
`RunDir` is the engine option the CLI sets to `<state-dir>/runs/<run>` (`wf/main_run.go`), next to
the journal. When `RunDir` is nil or returns "" (a directly built engine), resolving `{records}` is a
bind error naming the missing `RunDir`; the tinycalc offline test and the superauto engine test
helpers set `RunDir` to a temp dir. Client path templates become
records-relative constants (e.g. `RunMDPath = "run.md"`, `RoastReportPath =
"{slug}-roast-{mode}-{round}.md"`, `PlanWorkspacePath = "sdd/{epic}-plan"`, `treeDumpPath =
"tree-dump.json"`), and one helper `inRecords(p) = "{records}/" + p` replaces `inWorktree` for every
record path; scripts receive `{records}/...` absolute paths, and commands that read records stop
running `.In("{integrationWorktree}")` for those reads. `inWorktree` survives only for product and
spec paths. The inventory is a search, not a list of constants: every literal
`docs/superpowers/runs/` and `.superpowers/sdd` in Go definitions, prompts, skills, scripts and
eval testdata is re-rooted, and the guard test in §III1 fails on any hit outside `ReviewExcludes`
and the I2 legacy check. A records-relative path is only ever a template suffix for `inRecords`;
Go never hands one to anything that resolves it against a working directory (a script argv, a
persisted binding, a later stamp). Where Go needs a record's concrete path as a value, it takes the
absolute path an engine-bound observation printed: the final-review stamp observation
(`codeReviewStampScript` over `inRecords(FinalReviewPath)`) prints the resolved absolute path on its
first line, and that absolute path is what `CodeResult.ReviewArg` (and so `report-status --collect
--review {reviewArg}` at both collect sites), the standalone binding's `Source.Path` and the
standalone close's re-stamp carry; the close re-stamps that absolute path, independent of its
`Dir`. The standalone acceptance comparison of the review path against itself goes; the stamp
(non-empty, changed from `Previous`) is the evidence that this dispatch wrote the file. Tests use the
paths production binds: a test runs the real `report-status --collect` on the argv the definition
emits and gets `complete: true`, and the standalone close test binds the path the acceptance step
produced, not a hand-written absolute path. **Considered:** a client-side param `--param records=...` computed by the driver
(discarded: the driver would duplicate the engine's state-dir knowledge and could drift on resume);
keeping records in the worktree but gitignored (discarded: lost on worktree removal, contradicts I2).

### I1 — where specs live

**Recommended:** `SpecPath = "docs/superpowers/specs/{slug}/{slug}-design.md"`; local and amended
specs live under the same `docs/superpowers/specs/{slug}/` directory, and `amendSpecPathspec`
follows. The spec commits (`design.go` key abstractions, `design_local.go` local spec and local
key abstractions, `redesign.go` amend specs) stay, committing only spec paths. The two `run-md`
commits (`entries.go:114`, `superauto.go:1390`) are removed. The plan's "six `git.Commit` effects"
counts every site; read together with its next paragraph ("A spec written by super-design is still
committed"), only run-record commits go, and this spec records that reading. Local tree dumps
(`{localRunDir}/{localEpicId}-tree.json`) are records and move to `{records}`. **Considered:**
keeping specs under `docs/superpowers/runs/` and carving them out of `ReviewExcludes` (discarded:
breaks the Done-means check "no file under `docs/superpowers/runs/`" and makes specs unreviewable);
moving specs to `{records}` (discarded: the plan keeps specs on the branch).

### I2 — durability and resume

**Recommended:** resume reads only `{records}`. On start/resume, if `{records}/run.md` is absent
and `<integrationWorktree>/docs/superpowers/runs/{slug}/run.md` exists, the entry stops with
`run predates the records root (sw-2ku I1): finish it on the previous binary or start a new run`
and does not migrate. The handback and the report (client) print `records: <abs>` and
`report: <abs>`; `wf status` (engine) is not changed for this. The change log (`RELEASE-NOTES.md`, under the unreleased entry) records "deviation from 6.8: run dir is
not committed; durability comes from the journal and `{records}` living outside the worktree".
**Considered:** auto-migrating legacy run dirs (discarded: plan says don't).

### I3 — one review-scope pathspec

**Recommended:** `ReviewExcludes = []string{"docs/superpowers/runs/**", ".superpowers/**",
"evidence/**"}` exported from `go/superauto/contracts.go`, with a helper `reviewPathspec()`
returning `":(exclude,glob)<p>"` entries. Go call sites (PR roast range, task-review and
final-review diff assembly, coverage reads, `standaloneReadiness` in `roast.go`) append it; shell
scripts that compute diffs (`review-package`, `sdd-workspace`, `task-surface`, `assemble-args.mjs`,
coverage helpers) receive the pathspecs as argv from the definition rather than hard-coding their
own copy, so there is one list. Every dispatcher of a prompt template that carries a
`[REVIEW_EXCLUDES]` placeholder binds it from that list: the Go definitions do, and the JS
coordinator (`skills/super-code/coordinator.js`, `taskReviewPrompt`) binds it to the same
`--exclude <glob>` argv, so no dispatch path leaves the literal unfilled. The empty-`{epic}` `.superpowers/sdd/-plan` read on the standalone
route disappears because `.superpowers/**` is excluded and the read is skipped when `{epic}` is
empty. Test: one fixture branch with a run record, an evidence file and a code file; every consumer
reports only the code file, and `standaloneReadiness` reads it as available. **Considered:** a
`.gitattributes`/`export-ignore` approach (discarded: not honoured by `git diff`); per-script lists
(discarded: the drift the plan names).

### II1 — split the final-review verdict

**Recommended:** `FinalReview` becomes `{ready bool, readyReasons []string, acceptance
{state: "pending"|"n/a", reason string}, checks []{name, result: "pass"|"fail"|"not checked: <reason>"},
findings []{severity: "Blocking"|"Should-fix"|"Nit"|"FYI", path string, title string, detail string},
notes string}`. A finding's key is derived in Go from `path` and `title`; the agent sets no
`resolution`, `deferral` or key field. The agent-facing result type is separate from the
engine-enriched one: the final-review step declares `FinalReviewSubmission{checks, findings, notes}`
(findings `{severity, path, title, detail}` only), so the derived schema advertises exactly what
the agent returns; Go builds `FinalReview` from it and fills `ready`, `readyReasons` and
`acceptance`. No agent-facing type carries `ready`, `readyReasons`, `acceptance`, `resolution`,
`deferralRecord` or `key`, and the Check stops refusing them because they cannot be decoded into
the submission. The final-review agent returns `checks`, `findings` and `notes`
as JSON (III1), accepted by its submission Check. `ready` is computed in Go from, with these sources: suite green at the tip, from the
suite receipt (IV2; the suite command builds, so build green is the same fact and there is no
separate build gate); the findings gate, from the latest (post-fix) `FinalReview` and the
final-review deferral record; the collection complete (II2), from the collection receipt; and the scope gate.

Key spaces. Each gate judges findings only in the key space of the agent that produced them; no
key is converted from one space to the other. The final review's key is `FindingKey(path, title)`;
the roast's key is `[SEV] <location>` (`roastFindingKey`), the form the ledger, step-back and scope
filter already carry, and it is unique within one roast report: the reporter result's Check
(`checkRoastReport`) rejects two confirmed findings with the same key, so the reporter merges them
or names distinct locations.

Findings gate (final-review key space): a Blocking/Should-fix finding counts as resolved when the
post-fix final review no longer reports it (no finding with its key), and as deferred only when a
bd issue id is recorded for its `FindingKey(path, title)` in `{records}/final-review-deferrals.json`
(`[]{key, issue}`), written only by a Go effect that files a bd issue for that final-review finding,
never by an agent and never by the roast fix loop. The roast fix loop's in-scope fix beads are fixes,
not deferrals: the next roast round judges them, so the fix loop records no deferral (its
`recordDeferral` calls go). When no step has filed an issue for a final-review finding the record is
absent and means no deferrals; any other Blocking/Should-fix finding in the latest review is a
reason. Collection receipt: a Command effect runs
`report-status --collect` and writes its outcome to `{records}/collection.json`
(`{complete bool, missing []string}`), the same receipt pattern as the suite; Readiness parses the
file. Scope gate (roast key space): one gate, read from the latest disposition round's typed
`scope-dispositions` result, whose rows carry roast keys only (`ScopeRecord` drops the
`FindingKey(location, claim)` conversion), and from the confirmed keys (`roastKeys`) of the latest
code-roast round's typed `RoastReportResult`. An in-scope roast key is unresolved while that latest
roast round still confirms it; punch-listed keys never block; the gate never reads the final review
or the final-review deferral record. With no disposition round the gate is met. The agent's opinion
does not set it. Tests: a real fix-loop round (in-scope findings filed as fix beads) feeds Readiness
and adds no final-review deferral; a `FindingKey`-keyed deferral defers a final-review finding; an
in-scope roast key still confirmed by the latest roast round makes the scope gate unmet, and one the
latest round no longer confirms meets it; a roast report with a duplicate `[SEV] <location>` is
refused by its Check. `acceptance` is set by Go:
`pending` when the finish menu follows the review (every run through finish, autonomous included),
`n/a` with a reason when no finish menu follows (the standalone super-code review route). It never
feeds `ready`; human acceptance stays in the finish menu. A `not checked` check is reported and does not block. Test:
the scripted autonomous tinycalc run with all gates green returns `ready: true,
acceptance: pending`. **Considered:** keeping a single verdict string with a new `ready-pending`
token (discarded: still mixes the two facts).

### II2 — manifest cluster state

**Recommended:** each cluster entry of the manifest `assembled/clusters.json` gains
`state: "dispatched" | "skipped"` with `skipReason`. The assembler agent keeps writing the file
(`{name, files, slices}`, no state). A stamping step, `stampClusterState`, runs after finish's
dispatch decision and before the bundle is archived and its hashes saved: it rewrites
`assembled/clusters.json` with each entry's `state`, `skipped` for a cluster finish deliberately
does not dispatch, `dispatched` for the rest. Nothing edits an archived
manifest afterwards, so saved hashes stay valid. Three checkers read it: the collector
(`collection-records.cjs`), `report-status --collect`, and `dispatch-text.mjs` (whose split-bundle
check requires a cluster report only for a `dispatched` cluster). All three require a result for
every `dispatched` cluster, accept `skipped` as complete, and keep a cluster with no `state`
blocking as a defect. Legacy rule: a manifest assembled before this change has no `state` on any
cluster; the checkers treat a manifest in which no cluster carries `state` as pre-change and judge
it by the old rule (a result for every cluster), while a manifest in which some cluster carries
`state` must carry it on every cluster. Each of the three checkers has a test for a pre-change
manifest. **Considered:** inferring skip from absence (discarded: indistinguishable from loss).

### II3 — duties in a seat that always runs

**Recommended:** move the mandatory base-provenance (`preExisting`) check from the refute seat to
the ground seat in `skills/super-roast/judge-seat-prompts.md`; add the rule "a check every finding
needs never lives in a conditional seat" to the shared core; audit reproduce/refute/ground for any
other mandatory duty in refute and move it to ground likewise. Carefully-tuned prompt content is
otherwise untouched (CLAUDE.md Skill Changes). **Considered:** making refute always run (discarded:
reverses B2's cost decision).

### III1 — structured contracts

**Recommended:** inventory first, from the definitions and from a repo search: every agent step
whose output is parsed today (roast reporter, triage, dedupe, final review, coverage, and any step
whose output goes through `report-verdict`, `scope-dispositions` or a markdown scrape), plus every
non-definition caller of those parsers: script-to-script (`report-status`'s `extract`, which
requires `kind == final-review`; `findings-ledger --keys`), skill-driver text
(`skills/super-code/coordinator-card.md`), the eval oracle (`go/evals/oracle/tinycalc.go`, which
emits report-verdict markdown), the `go/evals/testdata/skills` script mirrors and the stub-contract
tests (`go/evals/skillsroot_test.go`). Each caller reads the typed JSON result after the change.
Each step gets a declared Go result type, returned as the agent's JSON output, with a `wf.Checkf`
submission Check that enforces required fields, closed enums and the `not checked: <reason>`
pattern (the engine decodes but does not validate submissions, `wf/schema.go`); each type carries
an optional `notes` string no parser reads. The engine — here, the client
definitions in Go — renders any markdown report (roast report, final-review report) from the
typed result. `report-verdict`'s markdown recognisers are removed for these kinds; the script is
deleted if nothing else uses it, else reduced to the remaining kinds with a note. The prompts'
output contracts change to "return one JSON object matching this schema". A changed contract
moves every consumer of it: for each prompt whose output contract changes, every shipped consumer
of that prompt is brought to the new shape or retired. The roast reporter's other consumer, the
`--script` engine block in `skills/super-roast/super-roast-workflow.md` that `assemble-args.mjs`
emits, is retired with its pointer, since the Go definition is the reporter's only driver.
A rendered markdown report keeps the reader-facing fields its previous template guaranteed: the
roast reporter's typed `ReportFinding` carries `votes` (the seat-agreement verdict line) and
`fixShape` (the fix-shape hint), and `renderRoastReport` writes the `verdict:` and `fix-shape hint:`
lines from them; the `[lanes: ...]` tags and `lane-yield:` line are retired, and no skill text
promises them. A guard test walks
every definition and fails when a consumed agent step lacks a declared result type with a Check,
when `report-verdict` is invoked anywhere (definitions, scripts, skills, oracle, testdata) for a
converted kind, or when a literal run-record path from §I1 survives outside its allowlist.
**Considered:** hardening the markdown parsers against `---` and trailing prose (discarded: the bug
class remains).

### III2 — the report a human can act on

**Recommended:** replace the `report-prompt.md` drafter agent with a Go renderer
`renderReport(results) string` in `go/superauto/report.go`, invoked through `wf.Compute` over the
typed results and written to `{records}/report.md` by an effect. `{tip}` is bound at report time
by a HEAD observation (`git rev-parse HEAD` in the integration worktree), which replaces the
drafter's output as its binder; `ChangeFacts`, `report-status --tip {tip}` and `FinishInput.Tip`
read it. Section 3's facts come from a
`ChangeFacts` typed result: a `wf.Compute` that observes `git log` and `git diff --stat`
(`{base}..{tip}`, with `reviewPathspec()`) and `bd list` of the epic's closed beads, and lists the
records pointers; the renderer reads nothing itself. Fixed sections 1–7 per the plan;
section 1 is the existing computed `report-status` line truncated to 200 characters
(invariant 18 still holds: it is computed). A vocabulary deny-list (`projection`, `occurrence
group`, `attribution identit`, `invocation id`/`invocationId`) is enforced by test over sections
1–6. The handback is sections 1, 2, 5, 6. Every `ReportInput` field is filled at the render site
(`superauto.go` render Compute) from the run's typed results: `Roasts` from the code-roast child
results' `RoastReportResult`s, alongside the readiness, suite, change and escalation inputs. Records
pointers are built from the path constants the writers use (`FinalReviewPath` with its
`{epic}`/`{invocationId}`, `RoastReportPath`, `suite-receipt.json`), resolved under `{records}`
exactly as the writer resolves them, and a pointer is listed only for a file the run wrote
(the receipt or step result that produced it is present); no pointer names a file no step writes.
The Remaining items the deleted shell lints guarded each get a typed `ReportInput` field filled from
the step that produces them: disputed ledger rows (from the findings ledger), capped roast findings
(from the roast results), redesign degraded-verdict items and `cluster dropped:` clusters (from the
scope and step-back results), and the null-review `untested: whole-epic review` item (from an absent
final review). Kept worktrees and process-sweep survivors get a typed input only if a Go step
already produces that fact before the render; otherwise they are retired from the report and the
change log says so. No new step is added to produce a report item. A wire test drives the render Compute from real step results, not a hand-filled
`ReportInput`, and asserts on the roast rows, each Remaining item and each pointer. Test fixture: the spw-tc4 results, reduced to the typed
results and checked in under `go/superauto/testdata/`; assertions: status line ≤ 200 chars,
sections 1–6 ≤ 80 lines, no deny-listed term. **Considered:** keeping the agent with a stricter
prompt (discarded: the plan says engine-rendered; an agent cannot guarantee caps).

### IV1 — fresh context by default

**Recommended:** the engine's issued agent instruction gains `context: fresh` (all units; the
instruction renderer and the `wf/bootstrap.go` notes live in the engine); the bootstrap's per-harness notes map it: on Codex, to the no-fork spawn parameter, verified against
the Codex CLI docs and cited with URL/version in the bootstrap note and change log; on Claude Code,
"dispatch with any non-fork subagent type; a fork inherits the parent conversation". The carrier
of `--context fresh` is the bootstrap's "after each spawn" `wf started` template
(`wf/bootstrap.go`), which becomes `started <name> --context fresh --harness ...`, so the
coordinator passes it by filling that template. `wf started` accepts `--context fresh|inherited`
and stores the mode on the unit's claim: empty when the flag is omitted (shown as `unrecorded`,
not a confirmed `fresh`); an empty mode may be upgraded to `fresh` by a later `started`; a
conflicting non-empty value is rejected like any other claim conflict. `wf status` (text and
`--json`) shows each unit's context mode. These are all one engine change (spw-4dv.2).
Review-class units are classified by the client: task review, final review, roast seats and
judges, and coverage reviews. A Command effect writes `wf status --json` to
`{records}/status.json` before the report Compute (the receipt pattern of IV2); the report's
Gates section and the handback list every review-class unit whose mode there is not `fresh`.
The rendered roast and final-review markdown carry no provenance flag.
No profile or sandbox setting is touched (B8). **Considered:** a per-unit context choice
(discarded: YAGNI; every unit is fresh).

### IV2 — suite measurement from the effect result

**Recommended:** no engine change. The suite measurement JSON carries the duration and the tested
tip, which satisfies the plan's IV2 (design fix round 2, f14: a `RunResult` timing change had no
reader).

Client: the suite script stays the measurer and reports through the effect result. It keeps the
before/after identity capture it has today (client HEAD and clean tree, linked engine target,
engine HEAD and engine clean tree) and its status rule (`invalid` when the identity changed or a
tree was dirty, `unavailable` on 124-127, else `pass`/`fail`), so the guard against a moved HEAD,
an uncommitted change or a moved engine branch stays. It prints one last stdout line
`suite-measurement: <json>` (before, after, command, exit, status, `durationMs`, and `tip` = the
client HEAD it tested) and writes no measurement file. Each SuiteStep site (report sweep, finish, standalone
super-code) routes its `RunResult` through a write effect to the suite receipt
`{records}/suite-receipt.json`, generalising the existing `sweepReceipt` effect; the receipt is the
carrier. A command's `Route` sees its own result, and later steps observe the receipt file, so no
engine accessor is added and the engine changes stay two. The SuiteStep key stays
`("suite", "{run}")`; it never needed `{tip}`.

Skip: the script takes the receipt path as an argument; with the skip flag it skips (exit 10) only
when the receipt's measurement is `pass` and the freshly captured identity equals its `after`
identity (client revision, engine target, engine revision, both trees clean). A skip prints the
reused measurement line again, so the skip's own receipt still carries the green measurement and
its tip. The artifact-only-successor rule goes: records live outside the tree (I1), so `capture`
no longer excludes a run dir, and any new commit re-runs the suite.

Removed, with each reader's replacement: `__suite-measurement` (`go/cmd/super/suite_measurement.go`
and its tests); `suite_measurement.go` (`EvaluateSuiteMeasurement`, `ObserveSuiteMeasurement`) and
`ReadSuiteMeasurement`/`RevalidateSuiteMeasurement`/`reuse()` in `suite_identity.go`, replaced by
`ParseSuiteReceipt(wf.RunResult) (SuiteMeasurement, error)`; in `superauto.go`, `sweepMeasure`,
`repairRevalidate`, `measurementFile` (`sweep-check.json`), `suiteMeasurementArt` and
`proofArt`/`repairProofArt`, whose consumers (`sweepRead`, `sweepFix`, `diagnosis`, the report
inputs) read `receiptArt` instead; in `code.go`, the standalone `check`/`fresh` pair and
`codeMeasurementCheck`, replaced by the standalone SuiteStep's receipt plus a pre-close
`CaptureSuiteIdentity` observation compared with the receipt's `after` (`code_close.go` likewise);
`sweep_repair.go` and `contracts.go` keep their `SuiteMeasurement` fields, filled from receipts.
`CaptureSuiteIdentity` stays as the read-only identity observation.

Readiness's suite fact is green when the latest receipt's measurement is `pass` and its `after`
identity equals a current `CaptureSuiteIdentity` observation. Every reader that routes on a suite
receipt decides green by that one rule, `NewSuiteEvidence(...).Green()`, never by the receipt's raw
exit code: finish's `VerifyRecorded` routes `suite-green` only when the measurement status is `pass`
(or the skip carries a reused `pass`), so an `invalid` measurement that exited 0 stalls as not green.
Test: the skip decision and the
Readiness suite fact are driven by a fake receipt with no measurement file present.
**Considered:** keying SuiteStep on `{tip}` (discarded: `{tip}` is unbound at the report sweep,
and the issued tip is not the tested tree); having the runner capture `git rev-parse HEAD` itself
(discarded: puts git into the generic runner); keeping a producer CLI (discarded by the plan); an
engine accessor for a prior command's result (discarded: a third engine change the receipt
avoids); `RunResult` `Start`/`End`/`DurationMs` (discarded in design fix round 2: no reader; the
measurement JSON carries duration).

### V — hermetic replay test

**Recommended:** in `tests/super-code/replay-harness.mjs`, the discovery-denied case injects the
denial through the fake (`remove-task-worktree` / lsof fake returns the denial) instead of relying
on host state; the assertion at the `facts.find(... 'unknown: ')` site checks presence first and
fails with `discovery-denied: no "unknown:" fact in <facts>` rather than calling `.slice` on
undefined.

### Small items

The run-marker fallback from a read-only `~/.local/state` logs at info level. run.md's header and
initial phase are taken from the entry (super-code writes `super-code` and its own first phase),
written to `{records}/run.md`.

### Two repos and task shape

**Recommended:** engine work is exactly two changes on `wf-impl/sw-2ku`: the `{records}`
builtin (I1), and the context mode (IV1: `context: fresh` in issued instructions, the bootstrap
"after each spawn" `started` template and notes, the mode on the `wf started` claim, and the mode
in `wf status`). Each is its own bead (spw-4dv.1, .2); spw-4dv.3 (`RunResult` timing) is closed as
superseded. Because super-code is single-repo (sw-2ku item 14), this run's super-code does not
drive them: the coordinator drives them out of band on `wf-impl/sw-2ku` in the engine worktree,
each with a fresh-context review, and closes spw-4dv.1 and .2 before the code phase dispatches, so
they are never in super-code's ready queue. Client beads that depend on them stay blocked until
they are closed; there is no code mechanism for this. Client tasks never mix in engine files. Client tasks that
depend on an engine change run after it; client worktrees get `go/.engine` linked to the engine
worktree through a worktree-scoped git config the coordinator sets. Order follows
the plan: I, II, III, IV, V. The only result type II and III share is `FinalReview`: II1 defines
it as the structured JSON type above, and III1 reuses it unchanged while converting the remaining
parsed outputs, so the plan's order holds without II reading a type III has not yet built.

### Testing and gates

Each section adds the tests the plan names, plus the §III1 guard test. Tests set any harness env they need explicitly and
clear `CLAUDECODE`, `CLAUDE_CODE_ENTRYPOINT`, `CODEX_THREAD_ID` (B10). Gates: `bash go/scripts/test`,
`go test ./...` in the engine module, `bash scripts/test-suite`. Done means is checked against the
scripted tinycalc superauto run: no file under `docs/superpowers/runs/` or `.superpowers/` on the
integration branch, records complete under `{records}`, `ready: true` with `acceptance: pending`,
spw-tc4 report fixture passes, no issued Codex instruction lacks `context: fresh`. The e2e
phase 1/2 rerun on codex-2 is confirmed by main or e2e after landing, outside this run.

## Key abstractions

**ReviewExcludes** — new module (an exported list plus `reviewPathspec()` in `go/superauto/contracts.go`), the single review-scope exclusion set.
- Owns: the three excluded globs and their rendering as `:(exclude,glob)` pathspecs.
- Hides: which paths are run artifacts rather than code under review.
- Must not: be restated anywhere. Shell diff sites (`review-package`, `sdd-workspace`, `task-surface`, `assemble-args.mjs`, coverage helpers) receive it as argv from the definition. Go diff sites append `reviewPathspec()`. No script keeps its own copy.
- Relationships: the definitions depend on it; scripts depend only on their argv.
- Lifecycle: package constant, no state.

**Records root** — new engine builtin binding `{records}` in `scope.lookup` (`wf/engine_bind.go`), plus the client helper `inRecords`.
- Owns: the absolute `<RunDir>/records` path (`RunDir(run)` is `<state-dir>/runs/<run>` under the CLI), created on first use. Client side, it owns the rule that every run-record path template is records-relative.
- Hides: where the engine keeps its state dir. The client never computes it, and resume cannot drift from it.
- Must not: hold specs or product paths. Those stay worktree-relative through `inWorktree`/`treePath`, which survive only for them. The engine must not learn any client record names.
- Relationships: the client path constants (`RunMDPath`, `RoastReportPath`, `PlanWorkspacePath`, `treeDumpPath`, design-scope, amend and tree-dump paths) compose with `inRecords`. The dependency points from client to engine binding.
- Lifecycle: one per run. It lives as long as the journal and outlives the integration worktree.
- Errors: a legacy in-tree `run.md` with no `{records}/run.md` is a distinct entry stop (I2), not a migration path. With no `RunDir` (a directly built engine), resolving `{records}` is a bind error naming the missing `RunDir`, never a relative path; test harnesses that build an engine set `RunDir`.

**Readiness** — new pure function (Go), the single decision of `ready` and its `readyReasons`.
- Owns: combining checkable facts into `ready`: suite green at the tip (the suite command builds, so this is also build green), the findings gate, in the final-review key space `FindingKey(path, title)` (a Blocking/Should-fix finding is resolved when the post-fix final review no longer reports it, deferred only with a bd issue id for that key in `{records}/final-review-deferrals.json`, which the roast fix loop never writes), a complete collection (II2) and the one scope gate, in the roast key space `[SEV] <location>` (an in-scope key of the latest disposition round is unresolved while the latest code-roast round still confirms it; punch-listed keys do not block). No key is converted between the two spaces. Sources are named in §II1.
- Hides: the gate list, so a new gate is one clause here.
- Must not: read the agent's opinion, or let `acceptance` or a `not checked` check affect `ready`. Human acceptance stays in the finish menu.
- Relationships: reads the latest typed `FinalReview`, the final-review deferral record, the collection receipt `{records}/collection.json`, the latest typed `scope-dispositions` result, the latest code-roast round's confirmed keys and the suite receipt. No agent writes any of them. It is run by a `wf.Compute`, which also sets `acceptance` (§II1); the finish and the report consume its output.
- Errors: none cross its boundary. Every unmet gate is a reason string.

**Typed agent results** — new Go structs, one per parsed agent output from the III1 inventory (roast reporter, triage, dedupe, final review, coverage, and the `report-verdict`/`scope-dispositions` kinds). This is not an interface.
- Owns: each step's machine contract: the struct, its declared output schema (`wf/schema.go`, which describes but does not validate), and a `wf.Checkf` submission Check per struct that enforces required fields, closed enums and the `not checked: <reason>` pattern. Each struct carries an optional `notes` string that no parser reads.
- Hides: the agent's prose. Callers read fields, never markdown.
- Must not: be re-parsed from markdown. `report-verdict` recognisers for these kinds are deleted. A shared result interface is not added: each consumer reads its own type, and the engine's generic schema validation already absorbs the variation.
- Errors: a submission that fails its Check is refused by the engine's existing Check refusal, and the unit resubmits. A JSON decode error is the engine's existing decode refusal. Callers do not tell kinds apart.

**ReportRenderer** — new module `go/superauto/report.go`, a pure renderer from typed results to `report.md` text.
- Owns: fixed sections 1–7, the status line computed and truncated to 200 characters, the 80-line cap on sections 1–6, the vocabulary deny-list, and the handback subset (sections 1, 2, 5, 6). It also renders the roast and final-review markdown from their typed results.
- Hides: layout and caps. The phases hand it results, not text.
- Must not: write files (a write effect does, into `{records}/report.md`) or decide readiness (Readiness does).
- Relationships: invoked through `wf.Compute`. It depends on the typed results, the Readiness output and `ChangeFacts` (commits, files and areas, closed beads, records pointers), a typed result of an observation step that reads git and bd; the renderer itself reads nothing.
- Errors: none. Rendering is total over valid typed results.

**ClusterState** — new closed enum `dispatched | skipped` (+ `skipReason`) on manifest cluster records (`collection-records.cjs`, `report-status --collect`).
- Owns: the distinction between a cluster that was skipped on purpose and one that is lost.
- Must not: be inferred from absence. A missing `state` stays a blocking defect.
- Relationships: stamped into `assembled/clusters.json` by `stampClusterState`, which runs after finish's dispatch decision and before the bundle is archived and hashed (the assembler still writes the file, without state); nothing edits an archived manifest later. Checked by `collection-records.cjs`, `report-status --collect` and `dispatch-text.mjs`.

**ContextMode** — new closed enum `fresh | inherited` in the engine, journaled from `wf started --context`.
- Owns: the issued instruction's `context: fresh`, `--context fresh` in the bootstrap "after each spawn" `started` template, the mode on each unit's claim (empty when omitted, shown as `unrecorded`; empty may be upgraded to `fresh`; a conflicting non-empty value is rejected), and the mode column in `wf status` (text and `--json`).
- Must not: be chosen per unit (spec §IV1: every unit is fresh), or classify units. The client classifies review-class units and lists in the report Gates section and the handback every one whose mode in `wf status --json` (`{records}/status.json`) is not `fresh` (§IV1).

**SuiteStep** — extended: the suite script stays the measurer and reports through the effect result. It captures the before/after identity (client HEAD and clean tree, linked engine target, engine HEAD and clean tree) and prints one `suite-measurement: <json>` line (before, after, exit, status, durationMs, tip); it writes no measurement file. Each site's route writes its `RunResult` as the suite receipt `{records}/suite-receipt.json`, which carries the last result to later steps and to the next skip decision. The key stays `("suite", "{run}")`. It stops producing `suite-measurement.json`, `suite-green-tip`, `suite-green-identity` and `suite-revalidation.json`, and `__suite-measurement`, `sweepMeasure` and `repairRevalidate` are removed.

**FinalReview** — extended: defined in II1 as the structured JSON type (`ready`, `readyReasons`, `acceptance`, `checks`, `findings`, `notes`; each finding is `{severity, path, title, detail}`, keyed in Go by `path` and `title`). The agent returns `checks`, `findings` and `notes`, with no resolution or deferral fields; Go fills `ready`, `readyReasons` and `acceptance`. III1 reuses it unchanged.

**Bootstrap per-harness notes** — extended: each existing `claude`/`codex` case in `wf/bootstrap.go` maps `context: fresh` to that harness's spawn form (Claude Code: any non-fork subagent type; Codex: the cited no-fork parameter), and the "after each spawn" `started` template carries `--context fresh`.

Variation: a new parsed agent output → one typed struct + its schema on that step; a new review exclusion → one entry in `ReviewExcludes`; a new readiness gate → one clause in Readiness; a new harness → one case in the existing bootstrap switch; a new run record → one records-relative constant used through `inRecords`.
Walk-through: autonomous tinycalc run. Records land under `{records}`, and specs are committed under `docs/superpowers/specs/{slug}/`. Diffs pass `reviewPathspec()`. The final-review agent returns `FinalReview` JSON and its Check accepts it. Readiness computes `ready: true` from a suite receipt whose measurement is `pass` with an `after` identity equal to the current one, and from a collection where every cluster is `dispatched`-with-result or `skipped`. ReportRenderer renders `{records}/report.md` from the typed results and `ChangeFacts`, with `acceptance: pending`.
Future change: adding a typed triage field or a new parsed step touches one struct and its step's output declaration, with no parser and no other caller. Excluding a new artifact dir touches one list entry.
Per spec §III2: the report-drafter agent is replaced by a Go renderer. Report text is deliberately no longer agent-authored.
Per spec §I1: the four spec `git.Commit` effects stay and commit only spec paths. Only the run.md commits go.
Per spec §Two repos: engine changes ({records}, ContextMode) are separate single-repo tasks. Client code depends on them; they never depend on the client.

Digest:
- ReviewExcludes: owns the one review-scope exclusion list and its pathspec form; new exclusions are added to the list;
  scripts and Go diff sites never keep their own copy.
- Records root: owns the absolute `{records}` path (engine builtin) and records-relative path templates via `inRecords`;
  new run records are records-relative constants; callers never compute the state dir or put records in the worktree.
- Readiness: owns deciding `ready`/`readyReasons` from checkable facts; new gates are clauses there;
  callers never read the agent's verdict or `acceptance` into `ready`.
- Typed agent results: own each parsed agent output's contract via a struct, its schema and its Check; new parsed steps get a struct;
  callers never scrape agent markdown, and a guard test fails on a consumed step without one.
- ReportRenderer: owns report.md sections, caps and deny-list as a pure render over typed results; new sections go there;
  phases never compose report text or have an agent draft it.
- ClusterState: owns dispatched|skipped per manifest cluster; `stampClusterState` sets it after finish's dispatch decision;
  collectors never infer skip from absence.
- ContextMode: owns fresh|inherited in issued instructions and the journal; harness mapping lives in bootstrap cases;
  units never choose their own context.

## Unchanged behavior

- The `## Goal`, non-goals and the plan's order I, II, III, IV, V stand; no new feature is added.
- `{records}` stays an engine builtin resolving to `<RunDir>/records`; the client still never computes the state dir, and records-relative constants composed through `inRecords` stay the template form.
- `FinalReview` keeps its fields and `FindingKey(path, title)` keying; Go alone fills `ready`, `readyReasons` and `acceptance`; `acceptance` never feeds `ready`; a `not checked` check never blocks.
- A Blocking/Should-fix final-review finding the post-fix review no longer reports is resolved; an unresolved one with no recorded deferral is a ready reason.
- The roast key `[SEV] <location>` stays the ledger, step-back and scope-filter identity; punch-listed findings never block readiness.
- The collection receipt, the suite receipt and their status rules (`invalid` on a moved identity or dirty tree, `unavailable` on 124-127) are unchanged; a skip still reuses only a `pass` measurement at an equal identity.
- `ReviewExcludes` stays the single exclusion list; run records, `.superpowers/**` and `evidence/**` stay out of every review diff.
- A manifest cluster with `state` is judged as before: `dispatched` needs a result, `skipped` is complete, and in a manifest that carries `state`, a cluster without it blocks.
- report.md keeps fixed sections 1-7, the 200-character status line, the 80-line cap on sections 1-6, the deny-list and the handback subset.
- The standalone close still refuses when the suite identity moved or the review file changed since acceptance.

## Post-Implementation Notes

> *As this design is implemented and iterated on — bug fixes, adjustments, anything that diverged from the assumptions above — append a dated note here, whether or not a formal debugging skill was used.*
