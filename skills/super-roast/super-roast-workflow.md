# super-roast Workflow (find → dedupe → verify → report)

Engine reference for `super-roast`'s dual-mode (design / PR) adversarial review. Full stage
rationale, the PR lane roster, the severity-floor list, and the report template live in
the design spec (`docs/superpowers/specs/2026-07-29-super-roast-design.md`) — this doc is
the **engine contract**: the capability ladder, the `args` contract and the report header
rules. Don't duplicate the spec's reasoning here; link it.

## Pipeline (compressed reference)

| # | Stage | Model | Count | Role |
|---|---|---|---|---|
| 1 | Pre-flight | (inline, main session) | — | mode / inputs / environment profile — see spec §1 |
| 2 | Triage | sonnet | 1 | design: domains; PR: conditional-lane activation — spec §2. Runs alongside the core scouts; it only adds scouts |
| 3 | Scouts | opus | 5–8 design / 6–13 PR | high-recall finding — spec §3 |
| 4 | Dedupe | fable | 0–1 | group raw finding ids, suggest severity, rank (the engine assembles merged findings and applies the caps; skipped when there are no raw findings) — spec §4 |
| 5 | Judges | sonnet | 3×severe + 1×nit (+2 per promotion) | seat-differentiated verification — spec §5 |
| 6 | Reporter | fable | 1 | overrules of the engine's default routes (cited seat evidence only), env-aware severity, report file — spec §6 |
| 7 | Handoff | — | — | report → super-design fix loop — spec §7 |

Severity vocabulary throughout (the only one): **Blocking | Should-fix | Nit | FYI**.
`blocker/major/minor` and `BLOCK/REVISE/PASS` do not appear anywhere in this pipeline.

## Capability ladder (never asked — selects the execution mechanism automatically)

The rung actually used ends the
report's `independence:` line (` · rung: manual fan-out | inline`) and, when a caller
with a friction log invoked the roast, is appended to that log.

- **Subagents available → fan-out.** Build `args` with `bash <this skill's dir>/scripts/assemble-args`
  (mode, inputs, iteration, the prior report on rounds ≥ 2, the spec or diff range; `--help` for
  the rest): it assembles every prompt from this skill's files by round and fills the
  orchestrator-rendered markers; `--report-dir`/`--topic` print the report path. The super-auto
  engine runs the stages itself; a manual run follows the steps below.
- **Manual fan-out**, same stage order, same prompts (dispatch the
  strings `assemble-args` puts in `args.prompts`), **same bounds** as the engine:
  1. Dispatch the triage subagent (sonnet) and the core scouts (opus) together; when triage
     returns, dispatch the scouts it adds (activated lanes, or domain/widened lenses). Drop a
     lane name with no prompt and record it as an unknown lane (not a dead scout). Count scout
     non-responses as coverage loss (never silently dropped).
  2. If there are raw findings, number them (`id` = position) and dispatch one dedupe subagent
     (fable). It returns groups of ids; assemble the merged findings and split them into severe
     (Blocking/Should-fix) and the remainder by the engine's `mergeGroup` and cap rules
     (`go/superauto/roast.go`). A raw finding no group claims is kept as a Nit, ranked last.
     `config.remainderCap` (default 50) keeps the first N of the ranked Nit/FYI list and records
     the overflow as `beyondCap`. If dedupe fails twice, pass every raw finding to the reporter
     as a `not-verified:dedupe-failed` packet.
  3. Every severe finding gets the 3-seat panel (reproduce/refute/ground, sonnet) in parallel,
     with `suggestedSeverity` and `previouslyRejected` removed from the finding JSON each seat
     sees — uncapped by default in both modes. Only when `config.panelCap` is set does it apply
     exactly as in the engine: the top `panelCap` severe findings get panels and the rest go to
     the report's "Not verified (beyond panel cap)" section unjudged, never dropped. Re-dispatch
     any seat that returns nothing, once. **Moderation-safe retry:** a seat whose provider
     rejects the dispatch on content-policy grounds (a refusal message, not a null) is
     re-dispatched once with the static-review wording: present the artifact as text to be
     analysed for correctness, drop the adversarial verbs ("break", "attack", "exploit") from
     the seat framing, keep the seat's method and output contract unchanged; a second rejection
     is a dead seat (coverage loss, reported). The engine does the same through the optional
     `prompts.seatsSafe.<seat>` strings. For each remaining finding, dispatch a single
     refute-seat spot check; a spot check that CONFIRMs at Blocking/Should-fix is promoted —
     dispatch the reproduce and ground seats for it and reuse the spot check's verdict as its
     refute vote.
  4. Compute what the engine computes before the reporter — the coverage object (every field
     `{{COVERAGE_JSON}}` carries, including `lowCoverage`, `panelCappedTag`,
     `convergenceEligible`, `reviewReadiness`), the coverage line, the seat-agreement line, and each packet's
     `defaultRoute` — by the engine's rules (`go/superauto/roast.go`) over the
     collected results. Persist the coverage object next to the report. A manual run without it writes
     `coverage: unavailable — manual run, no coverage object` and `[low coverage]` on the
     verdict, never an omitted line: the caller reads a missing line as a clean run.
  5. Dispatch one reporter subagent (fable) with the packets, the profile, the coverage values,
     the prior report and the punch-listed keys (if any); re-dispatch once on failure, then render
     the report from the packets' default routes. Write the header lines yourself, keep every
     escalation, and demote `preExisting` findings to FYI except test-lane findings.

  When the scouts ran as subagents but the seats could not be dispatched and verification ran
  inline, the independence label is `partial (subagent scouts, inline verification)`.
- **No subagents → inline degraded (last resort).** Walk the same steps in one context. This
  is self-review — the independence label is `none (inline)` so the caller knows the verdict
  is weak.

On the manual fan-out and inline rungs the orchestrator writes every header line itself (see
"Report header lines" below), rendering each from the run's facts. A line it cannot compute
gets an explicit degraded literal, such as `coverage: unavailable — manual run, no coverage
object`; it is never omitted or left as a raw `{{TOKEN}}`.

**The independence label is derived from the seats as actually invoked — never a fixed
string.** The orchestrator renders `{{INDEPENDENCE}}` in the reporter prompt from the roster it
dispatched (see "Prompt contract"): `same-family (<family>) — seat-differentiated panel` when
every seat ran on one model family, `cross-family (<families>) — seat-differentiated panel`
when the three seats span families, `partial (subagent scouts, inline verification)` for the
hybrid rung, `none (inline)` for the degraded path — each followed by ` · rung: <rung>`.
`assemble-args` derives the same-family form and the rung (`manual fan-out`); pass `--independence` for any other case. A caller reads
this line to weigh the verdict; a wrong family is a false claim about how independent the
verification was.

**Honest limit:** the three seats differ by *method* (reproduce / refute / ground), which
reduces correlated error but does not deliver family-level independence — a same-family panel
carries fewer effective votes than it has members. Use a seat from a second model family for
one of the three where a harness offers one, and label it so.

**Report header lines, in order:** `verdict:`, `mode:`/`iteration:`, `profile (assumed):`,
`inputs:`, `delta vs prior:` (iterations ≥ 2 only), `coverage:`, `independence:`, and
`seat-agreement:` — a panel-agreement summary (pairwise seat agreement, unanimity,
leave-one-out ground vs. the reproduce/refute pair, and per-seat C/R/U counts) over the
full panel/promoted-tier packets, printed immediately after `independence:` and omitted
entirely when there are none. Every rung writes every applicable line; `delta vs prior:` is
`<X> new confirmed (<xB> Blocking) · <Y> carried (<yB> Blocking) · <Z> resolved · <W> regressed
(<wB> Blocking) · <P> punch-listed (open)`, where `punch-listed (open)` counts prior confirmed
findings on the caller's punch-listed list (`args.punchListed`) that this round did not
re-surface: they are not resolved. The engine renders the `coverage:` and `seat-agreement:` lines
and re-applies the coverage-derived verdict qualifiers. The reporter copies the lines verbatim,
and after it returns the engine overwrites the `super-roast verdict:`, `coverage:`,
`independence:` and `seat-agreement:` lines with its own values anyway (inserting any that are
missing), so a miscopied header line cannot reach the caller.

## Key constraints

- **The script does no I/O.** It calls only its hooks (`agent()`, `parallel()`, `log()`,
  `phase()`) — no shell, no filesystem, no web, no repo reads. All I/O (reading the spec or
  diff, web search, repo greps, writing the report file) happens **inside dispatched agents**
  or in the orchestrator around the script, never in the script body.
- **Prompts are rendered by the orchestrator, not the script.** The script receives
  `args.prompts` fully assembled (prompt files + interpolated context); it never reads a
  prompt file itself. This keeps the script harness-neutral — the prompt `.md` files it
  points at carry no Workflow-specific syntax.
- **Agents can't nest `deep-research`.** Scouts and judges ground external claims with
  **`WebSearch`/`WebFetch`** directly, not the `deep-research` skill — a dispatched agent
  generally cannot spawn the sub-agents `deep-research` needs. PR-mode scouts/judges also get
  direct repo read access (to check pre-existing-vs-introduced, hot-path claims, etc.) — that
  read access is a tool grant on the dispatched agent, not something the script performs.

## Prompt contract: `args` is pure JSON

`scripts/assemble-args` produces this shape; the contract below is what it implements. The
Workflow tool's `args` must be plain JSON — **every prompt is a STRING, never a
function.** Prompts that need runtime data (the raw findings, a single finding, the judged
packets, the profile, the prior report) carry placeholder tokens instead, which the script
substitutes with a small `fill(template, vars)` helper (a single pass over all tokens, so an
inserted value is never re-scanned for later tokens):

| Prompt | Token(s) |
|---|---|
| `prompts.scouts.<name>` | `{{PRIOR_REPORT}}`; design-mode scouts also `{{REVIEW_SECTIONS}}` (the whole spec, or the delta sections of a delta amend roast) |
| `prompts.scoutDomainTemplate` | `{{DOMAIN}}`, `{{PRIOR_REPORT}}`, `{{REVIEW_SECTIONS}}` |
| `prompts.dedupe` | `{{FINDINGS_JSON}}` (the raw findings, each with an `id` — its position — which the deduper's groups refer to) |
| `prompts.seats.reproduce` / `.refute` / `.ground` | `{{FINDING_JSON}}` (without `suggestedSeverity` / `previouslyRejected` — judges rate blind) |
| `prompts.seatsSafe.<seat>` (optional) | `{{FINDING_JSON}}` — the seat's static-review wording (artifact presented as text to analyse, no adversarial verbs, same method and output contract), used for the one re-dispatch of a seat that returned nothing; absent, the re-dispatch repeats `prompts.seats.<seat>` |
| `prompts.reporter` | `{{PACKETS_JSON}}`, `{{PROFILE}}`, `{{PRIOR_REPORT}}`, `{{PUNCH_LISTED}}` (`args.punchListed`: the prior round's punch-listed keys, one `[SEV] <location>` per line, or empty), `{{COVERAGE_JSON}}`, `{{COVERAGE_LINE}}`, `{{SEAT_AGREEMENT}}`, `{{MODE}}`, `{{ITERATION}}`, `{{INPUTS}}` — plus `{{INDEPENDENCE}}`, which the **orchestrator** renders before the script runs (the script never sees model families; the orchestrator chose them), from the seat roster as actually configured: `same-family (<family>) — seat-differentiated panel`, `cross-family (<families>) — seat-differentiated panel`, `partial (subagent scouts, inline verification)`, or `none (inline)`, followed by ` · rung: <rung>`. Left unrendered, the literal token reaches the report — visibly wrong, which is the intended failure over a silently wrong family. The orchestrator also passes the same rendered string as `args.independence`, which the engine's fallback report uses if the reporter fails (it falls back to reading the rendered prompt only when the arg is absent) |

**`prompts.scoutDomainTemplate` is why design-mode domain scouts work at all.** Domain names are
open-ended free text produced by triage **at runtime**, but `args.prompts` is assembled by the
orchestrator **before** the script runs — so `prompts.scouts['domain:queueing']` can never be
pre-populated for a domain nobody knew about yet. The orchestrator therefore supplies **one**
`scoutDomainTemplate` string (the `Lens: domain:<name>` assembly from
`./scout-prompts-design.md`, carrying a literal `{{DOMAIN}}` token), and the script `fill()`s it
per triaged domain exactly as it fills seat and dedupe prompts. Without this, naming domains
would both suppress `config.widenLenses` **and** yield undispatchable scouts — making a triage
that found domains strictly weaker than one that found none.

**`{{MODE}}` / `{{ITERATION}}` / `{{INPUTS}}`** carry the three report-header facts the reporter
cannot derive from packets: `args.mode`, `args.iteration` rendered as `N of <cap>` for a number
and passed through verbatim otherwise (a caller running a whole-branch roast after its fix
loop's cap tripped passes `post-cap audit`), and `args.inputs` (the spec paths, or
`branch@sha vs base@sha [+dirty]`, or `PR#` string the pre-flight step recorded).

`{{COVERAGE_JSON}}` carries the coverage object the script computes **before** the reporter
call — scout dispatch/dead counts, `unknownLanes`, `domainsDropped`, the raw→deduped funnel,
`dedupeOrphans`, `beyondCap`, `beyondPanelCap`, `dedupeDead`, panel/spot/promoted counts,
`judgeLost`, `spotLost`, and the qualifier inputs `lowCoverage`, `panelCappedTag`,
`emptyLateRound`, `convergenceEligible`, and `reviewReadiness`. `emptyLateRound` describes a
late round with every scout alive and zero raw findings; it does not establish source readiness.
`convergenceEligible` additionally requires affirmative `reviewReadiness` and no panel cap.
A late round has a nonempty prior report and an iteration number ≥ 2 or the exact label
`post-cap audit`; iteration 1 stays ineligible even if reconstructed args carry a prior report.
The engine preserves a reporter-added `[low coverage]` on every round. Only panel-tier seat losses, a lost judge dispatch, a dead triage, scout
or dedupe set `lowCoverage`; a lost Nit spot check is counted (`spotLost`) and does not. `{{COVERAGE_LINE}}` and `{{SEAT_AGREEMENT}}` are the
engine-rendered header lines (the latter empty when no full panel exists). Each packet in
`{{PACKETS_JSON}}` is `{finding, votes, tier, valid, preExisting, defaultRoute}` (`preExisting`
only on judged packets). `tier` is `panel`, `spot`, `promoted`, `beyond-cap`, `dedupe-failed` or
`judge-lost`. A merged finding also carries `lanes` (every member's `category`), which the
engine strips before the seats see it. `defaultRoute` is one of `confirmed`, `rejected`, `unverified-nit`,
`not-verified` (beyond the panel cap), `not-verified:dedupe-failed` (dedupe died; the raw finding
passes through unjudged), `not-verified:judge-lost` (its judge dispatch threw),
`not-verified:dead-spot` (its spot check returned nothing twice), `escalate:dead-seat`,
`escalate:external-unverified`, `escalate:unsettled-panel`. Escalate and not-verified routes are
final.

`prompts.triage` carries no tokens — it needs no runtime substitution and is used as a plain
string. Its `lanes` schema is an enum built at runtime from the conditional lane keys in
`prompts.scouts`, so an invented lane is retried by schema validation; a lane that still has no
prompt is logged and recorded in `coverage.unknownLanes`, not counted as a dead scout. A function
anywhere in `args` makes the script unrunnable.

**`args.reviewReadiness`** is source evidence supplied by the caller, separate from execution-stage
`lowCoverage`. Pass it through `assemble-args --review-readiness <json|@file>`; the assembler
validates and preserves the same object. Its required fields are `coverage` (`complete`,
`bounded`, `unknown`), `provenance` (`available`, `unavailable`, `unknown`), and string `basis`.
Affirmative readiness requires `complete`, `available`, and a nonempty evidence basis tied to
the captured source and inspected scope. Omission or malformed engine input becomes
`{coverage:"unknown", provenance:"unknown", basis:""}`. The assembler rejects malformed explicit
input. Successful scout dispatch, selected paths, zero candidates, and absence of parser gaps do
not supply this evidence. Manual/reconstructed args use the same gate.

The engine returns this object as `coverage.reviewReadiness`, includes it in `{{COVERAGE_JSON}}`,
and writes its status and basis on the `coverage:` line. Nonready or unknown readiness adds
`[review readiness incomplete]` and the existing `[low coverage]` compatibility qualifier to
the verdict and prevents `[converged]`, without changing stage counts or `coverage.lowCoverage`.
The low-coverage verdict qualifier keeps existing degradation consumers from resolving absent
findings or computing absence-based signals from source-incomplete rounds. A reporter's `[low coverage]` or `[review readiness incomplete]`
on either verdict path is preserved and vetoes convergence, including with affirmative caller
readiness. Any readiness-incomplete verdict, including a reporter-only veto, also carries the
`[low coverage]` compatibility qualifier. A differing reporter `coverage:` header is retained as `reporter coverage:` alongside
the authoritative stage metrics. Bounded-source prose and historical/native holds remain in the report; no
inspection counts or clearance are inferred from this object.

**`config.effort`** (optional, `{role: effort}`) sets the reasoning effort per stage, for the
roles `triage`, `scout`, `dedupe`, `judge` (panel seats), `spot` (spot checks) and `reporter`.
Defaults: triage `low`, spot `medium`, reporter `high`; the rest inherit the session effort.
`dryRun` forces `low` everywhere.

**`args` may arrive as an object or as a JSON string.** Some harness paths stringify `args`
before invoking the script; the engine tolerates both — `JSON.parse`s it if it's a string —
and validates that `{prompts, config}` are present before destructuring, throwing a loud,
specific error instead of letting a bare property-access-on-undefined surface mid-run (this
was discovered by an actual failed run, not by inspection — see the engine script's first
lines).

## Accepted / deferred findings from this branch's own live runs

Recorded so the gaps below read as deliberate choices rather than oversights. super-roast's own
design was reviewed by super-roast (`docs/superpowers/reviews/2026-07-30-depth-cap-spec-roast-1.md`,
findings tagged `[super-roast spec]`). Most of its confirmed findings were fixed on this branch —
the dedupe-liveness Blocking, the `{{COVERAGE_JSON}}` Blocking, unbounded judge fan-out
(`config.panelCap`), the beyond-remainder-cap reporting gap, the dead-triage signal, and the
super-design integration direction. These confirmed findings are **knowingly not fixed**:

| Confirmed finding (design run) | Status | Why |
|---|---|---|
| §6 — floor 3 ("violation of the artifact's own stated core purpose") can't be applied: the reporter never receives the artifact or its stated purpose | **Deferred** | Fixing it means handing the full artifact to the reporter, changing what the gate stage reads and its cost profile. Needs its own design pass, not a patch in a consistency wave. |
| §3 — design-mode `spike` recommendations survive dedupe and the schema, then have no report section | **Deferred** | The data path exists end-to-end (`FINDINGS` carries `spike` and the engine's group merge keeps it); only the report template lacks a slot. Adding a section is cheap but changes the byte-identical template shared with SKILL.md, so it is queued as its own change. |
| §5 — an under-graded severe finding is spot-checked only by the refute seat, whose job is to kill findings | **Accepted** | The promotion rule (a spot check returning CONFIRM at Blocking/Should-fix escalates to a full panel) is the deliberate mitigation. It is one-sided by construction, and that residual is the price of the tiering. |
| §7 — the iteration cap (`config.iterationCap`, default 3) depends on the caller handing back the prior report; nothing discovers existing `-roast-N.md` files | **Accepted** | `super-design` owns the loop and its iteration state (see `skills/super-design/SKILL.md` §Adversarial Review Loop). super-roast stays report-only; `args.iteration` is caller-supplied by contract. |
| §1 — in PR mode the report is written into the working tree, which PR-mode inputs include, so a re-roast can review its own prior report | **Deferred** | Real, but only bites from iteration 2 onward and is avoided in practice by committing the report before re-roasting. A proper fix (excluding `docs/superpowers/reviews/` from PR inputs) belongs with the pre-flight input spec. |
| §1 + §6 — profile inference runs inline in the main session, which on the brainstorming path authored the spec | **Accepted** | Deliberate: the profile is stated in the report header (`profile (assumed):`) precisely so a wrong or biased inference is visible and correctable by re-running, rather than silently applied. |

Any future confirmed finding this branch chooses not to fix belongs in this table, with a reason.

## Step 2 trigger micro-test (frontmatter description, SKILL.md)

Recorded here (rather than only in the implementation report) so a maintainer who edits
`SKILL.md`'s frontmatter `description` knows what to re-check and against which cases. Given
**only** the verbatim frontmatter description string, three fresh haiku probes were asked
"would you invoke this skill? yes/no":

| Scenario | Expected | Result |
|---|---|---|
| "I finished writing a design doc for a new sync service, look it over before I build it" | yes | **yes** |
| "review my branch before I open the PR" | yes | **yes** |
| "can you explain what this function does?" | no | **no** |

**3/3 on the current wording.** If the description is reworded, re-run these same three probes
(or equivalents covering: design-mode trigger, PR-mode trigger, a negative "explain code" case)
before trusting the new wording to trigger correctly.

**Wording history.** The original description appended a workflow summary — "surfaces gaps,
unverified assumptions, and defects, **verifies them with a judge panel**, and reports severity
calibrated to the project's blast radius". That scored 3/3 twice (once during implementation,
once on a fresh coordinator re-run), but `skills/writing-skills/SKILL.md` is explicit that a
description must state **triggering conditions only**, with a documented eval showing agents
follow a description that summarizes workflow *instead of* reading the skill body. The
description was trimmed to triggers alone on 2026-07-30 and the three probes were re-run on
three fresh haiku subagents given only the new string plus one scenario each: **3/3 again**
(yes / yes / no), so the trim cost no discoverability in either mode.
