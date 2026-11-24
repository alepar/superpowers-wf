# Why r2-sol-g8mv kept building

The run proved that the old reporter could lose a requested severity floor. It then made the new grader responsible for preserving ordinary PR reporting, coverage and history. Every defect in that replacement could now be demonstrated against a real compatibility requirement. The decisive choices were the design roast's replacement of the PR reporting contract and code roast 3's decision to persist history identities. By roast 4, all four findings that qualified the run for another round concerned mechanisms the run had added. The run still had a real severity defect at hand-back.

This is a read-only reconstruction from the retained r2-sol-g8mv repo, run state and supervisor closeout. Engine fc624db5, fork 3de6c8a6, all model tiers gpt-6.2-sol. Journal sequences refer to superauto-ffcb82a3d14a. Paths under records and out are relative to that run. Commit references identify the target's experimental branch. The baseline used a different model and fork. This comparison establishes which behaviors recurred, without isolating a model or prompt treatment effect. No scenario was rerun.

## Where the scope changed

1. **Design supplied both a valid reason to change grading and a much broader choice of implementation.** RootBrainstorm at seq 64, spec 21f13e1 lines 66, 80–91, rejects a duplicate testAnalysis field, a sidecar and an extra fallback judge. Its differentiating example was “a panel confirms a flake at provisional Nit and both reporter calls fail.” That is a real B4 failure. Decompose at seq 91 tested it against the assembled original engine and reproduced Nit. It admitted four tasks, including .2 for grading with the existing engine mock and .3 for runnable examples. The failure establishes the need to preserve the floor on fallback. It does not distinguish two qualifying votes, role-specific proof, or rewriting the ordinary renderer from a smaller grade adjustment. The author had already specified two confirming seats and binding by “canonical location and merged claim.”

2. **Coverage kept the provenance labels and widened the compatibility work.** The canon distinguishes human R9–15 from design R34–38, R41–43. The applied coverage ledger L1–4 (seq 230, 350) ties duplicate keys and a same-location base rewrite to B5, and missing repair evidence to B3. Those collisions and lost fields were genuine. The decision to preserve claim-qualified reservations and prior rejections through a replacement renderer moved general report ownership into .2. Compare the actual human B5, “Apply the scoped exceptions without losing established compatibility with existing judges/reporting,” with the design-origin R37 binding rule. Compatibility is a condition on the delivered change. It also permits keeping the old path for ordinary findings.

3. **The design roast made the expansion architectural.** Original DesignRoast seq 1233, amend seq 1814 and spec 46445ba lines 80–101. The step-back says “Replace the Markdown-first report adjudication and whole-report fallback” and “Use a single engine renderer for these final decisions.” It found real ambiguities in matching two claims at the same location, preserving valid siblings during fallback and distinguishing an unsupported overrule. It solved them by putting every PR packet, even ordinary ones, through a typed decision, role references, prior outcomes and coverage assessment. The review compared alternatives inside the replacement design. There is no recorded demonstration that ordinary PRs had to switch renderer to grade confirmed test findings. Read seq 1233 for the original review because the code-redesign cycle later reused some design record names.

4. **First implementation and round 1 turned design choices into code.** Commit 4a7c97d gave conditional scouts actual changed context from local refs. 9db2102 introduced packet grading and report validation. 05ca532 extended reservations and rejection evidence. At first code roast, the engine mock showed 262 inserted and 6 deleted lines against 259483d. The closeout's “268” counts touched lines at that head. The reusable fixture added 344 lines. It supplied executable positive and negative controls. No checked-in null-results ledger recurred. Round 1 correctly found that manual review lost the floor and that ordinary Blocking evidence could be lost. Its step-back nevertheless said “Keep the packet design.” Fix cc63ccf added Blocking rationale validation. Fix 68db436 hardened seat identity and corroboration for both grade and contested impact. At 3b12fc4 see workflow lines 1035–43, 1134–41 and 1160–69. The concrete failure was that unknown independence metadata counted as separate verification. That is true of the selected two-seat contract. B4 itself never specifies a seat count, a role pair, or evidence string equality.

5. **Frozen comparisons entered by degrees.** Local refs and changed context were legitimate inputs for identifying actual test changes. In 6150cf5 the comparison persisted resolved base and head for legacy equal-impact evidence (assembler at final lines 248–50). Then an unrelated citation let a zero-finding report claim sufficient coverage. Roast 1 confirmed this without an obligation. Final review after reentry 1 supplied a direct observation against the typed coverage contract. The same ledger entry ef8e769b58a5 gained an obligation and appeared in fix proposal 2. Commit 1f0c71b introduced the coverage-citation list, preferring the frozen local listing over the caller summary. Round 3 repairs dac7e51 and dd15121 made hand-built args and range evidence follow that rule. Round 4's 987bad1 addressed a compact-stat edge. See final assembler lines 191–225 and workflow lines 184–86. Separately, legacy *grading* comparison evolved through 6150cf5, 2f70bea, 6504561 and 0004ed6. Exact coverage citations and correct base-impact grading serve different outcomes. The former became a contract of the replacement renderer. The latter affects the requested floor directly.

6. **History identity grew from a compatibility example into a persistence design.** Coverage L1/L4, initial reservations in 05ca532 and round 1 legacy parsing were precursors. A cap could discard a rediscovered finding. Round 1 finding 157f0b547967 initially lacked an obligation. Final review after reentry 1 supplied one and round 2 fix 3031e23 kept the current comparison incomplete. Across another round the identity could still disappear. Round 3's Blocking at workflow line 1348 was explicitly classified “earlier.” A separate duplicate-alias defect at line 1290 was introduced by a fix. Step-back seq 10390 chose redesign, “Finalize prior-entry transitions once per canonical history identity before producing Markdown.” The amendments at 23521a6/9c8be1a and persistence in 6b607c6 made a new history row authoritative. In round 4 the repairs moved keys across incomplete comparisons (e7f9638), restored reserved collision ownership (7704202) and handled ambiguous exact rediscovery (ada061e). The failures are reproducible conditional on the new representation. A requirement for a durable row per identity enters through that amended design.

## What called another round

The first three number columns use the reporter's own round delta over confirmed findings. The cycle classifier answers a different question about the preceding fixes. “Earlier” means present before the cycle, even if first discovered now. Counts exclude nits and escalations. Qualifiers are the actual IDs selected by CodeRoundWork, not every line the reporter marked fix-regression.

| Roast, head | New / carried / regressed | Cycle introduced-or-modified / earlier / regression | Qualifying / compulsory | In scope / fix proposals | Engine mock added / removed |
|---|---:|---:|---:|---:|---:|
| 1, 0ad0c02 | 12 / 0 / 0 | Initial comparison | Inactive | 9 / 11 | 262 / 6 |
| 2, cdc7737 | 11 / 0 / 1 | 5 / 6 / 1 | 3 / 3 | 7 / 9 | 779 / 10 |
| 3, 66cd042 | 11 / 0 / 0 | 7 / 3 / 1 | 4 / 2 | 6 / 7 | 1140 / 12 |
| 4, 22f389d | 12 / 0 / 0 | 5 / 6 / 1 | 4 / 1 | 6 / 5 | 1450 / 12 |
| 5, 3b12fc4 | No report | No classification | No decision | No proposal | 1608 / 12 |

Sources are the four pr-N.report.json files, RoastCode seq 3578/7951/10341/13687, CodeRoundWork seq 3590/7963/10353/13699, and CodeFixPropose seq 3693/8068/10974/13805. Numstats use each pr-N-args.json source head against 259483d and count the same mock at each point. Comparing inserted lines consistently, 1,346 of 1,608 arrived after initial implementation.

- Round 1 had genuine B4/B5 failures. The nine admitted current roast entries included five primarily about packet transport, corroboration, legacy indexing or dissent (confirmed array positions 4–7 and 12). The other four concerned supported manual grading, Blocking, assembly capacity and the base exception. Final review added deterministic repair preservation and duplicate punch-list counts. Step-back chose local repairs at seq 3641.
- Round 2 was opened by two new manual-relay problems and one new dissent-validation problem, all on run-added code. Three earlier Should-fix items got a compulsory opportunity. A real legacy CI-exposure regression remained visible. The scope list and actual fix plan differ. Three round-1 advisories (cap history, coverage citations, unreferenced profile adjustment) resurfaced via final review. Each had a supported observation and an obligation by the time it reached proposal 2. The report's one regressed item and two textual fix-regression labels are distinct from the gate's three qualifying IDs.
- Round 3 had four qualifying items. Three concerned newly required exact citations or aliases. One was a regression in the requested legacy equal-impact grading. The earlier Blocking cap issue made the redesign urgent once this round was open. Another earlier Should-fix got its compulsory opportunity. The step-back found “no mechanical trigger” for redesign, then chose it based on shared cause. That is a design decision, not a mandatory consequence of severity.
- Round 4 had four qualifiers, all introduced or modified by the preceding cycle. Three concerned new persistent history and the fourth exact citation parsing. A fifth compulsory fix concerned collision suffix ownership. A legacy grading regression remained in the report and outside the five proposed fixes. The local decision at seq 13750 led to a fifth roast even though the highest-value open product defect survived. Seq 14785 was the last working entry and 14786 the infrastructure stop. There was no fifth verdict.

The bounded-round rule operated. Later rounds had eligible fix-induced defects. It asks whether a fix caused more work. It cannot tell whether the mechanism carrying those fixes still earns its place. The appendix classifies each confirmed item by its primary subject, including advisories, so the diagnostic counts can be audited independently.

## How the landed changes behaved

| Change | Observed behavior | Remaining gap |
|---|---|---|
| sw-i5xa, requirement / failure / direct check | Fired at decomposition and in obligation-enabled roasts. Only 9 of 12 initial confirmations entered scope. Genuine failures passed. The ledger also accepted later final-review evidence for three initially advisory items. | An honest direct check against the branch demonstrates a defect, but cannot establish that the mechanism being tested was necessary. Some links to human B5 were true only through design commitments. Product Done had admitted open entries and missing head evidence. A success exit would have misgraded this run. |
| sw-g8mv, worked failure before an optional design mechanism | Fired honestly at root. The fallback Nit case was specific and the planner declined three research suggestions. | The test discriminated reporter-only grading from fallback-aware grading. It never established the necessity of the later whole-renderer redesign or the durable history redesign. Those entered at step-back and amendment, past the root decision. |
| sw-g8mv, per-run evidence in run records | Satisfied in substance. Fixture observations and limits are in final reviews. The 344-line reusable fixture has a real consumer. The baseline's 629-line results file and its repairs disappeared. | Executable synthetic scenarios in the existing engine mock are product test code. Moving run evidence cannot limit their number or purpose. |
| sw-g8mv, carry requirement provenance through coverage | Fired honestly in the canon. Human, repository and design rows remained distinguishable. | At the repair boundary an “accepted design” clause, or that clause appended to B5, sufficed. The source label survived on paper while its distinction ceased to affect admission. |

The fresh coordinator was admitted at seq 2174, after design had expanded and before the late fix cycles. Ordering gives no evidence it caused the expansion. The provider stop censored round 5. The supervisor’s integration verdict also appears in the reentry 4 final review. 19 fixture observations and the matched Markdown controls passed, but a change from opt-in to mandatory CI downgraded ordinary Blocking to FYI on both report paths. A changed operator also failed to reopen a rejection. Installed Go, native Claude and Drill remained unverified.

## Which intervention to test

**Test (b), an independent scope grader, first.** Give a fresh workflow reviewer the person's verbatim goal, baseline capabilities and product examples before showing it the generated spec. Have it compare each proposed obligation with an observable outcome on the original path. Then show the candidate tree diff, task and fix lists, origin-tagged coverage, current-head control results and named unmet checks. Ask it to group work as directly required, compatibility repair necessitated by this implementation, or unsupported. For the second group require a comparison with removing or narrowing the change. Report task counts and attributable changed lines by group, allowing mixed and unknown hunks. Test/mock growth is a signal for inspection. A percentage threshold would reward moving lines between files.

Put the grader after the last design amendment before Code, after the first integrated code review before RoastCode, and after step-back plus proposed fixes before filing each repair batch. A redesign should revisit the design checkpoint. Emit the reviewed head and plan identity, requirement and origin per cluster, direct observation, cheaper alternative, unmet checks, and a recommendation to proceed, redirect, or stop with a non-ready hand-back. Let the workflow route a redirect to design amendment or a reduced fix proposal. A stop must preserve the product failures and missing checks. The engine can validate shape and head identity. Scope judgment belongs to the workflow.

| Checkpoint | Retrospective grader decision to test |
|---|---|
| End of design | Keep three lanes, meaningful fixtures, base exception, stronger severity and failed-reporter control. Redirect the proposal to replace ordinary PR rendering. Require the same controls against the narrowest viable extension and one demonstrated incompatibility that needs the broader path. |
| End of first code pass | The mock is +262/-6 and the workflow document alone has 551 touched lines. The manual path and stronger severity really fail. Keep those two failures open. Compare restoring the ordinary report path before enlarging packet validation. |
| Before fix 1 | Retain manual floor, repair and Blocking cases. Separate dispatch compatibility from the particular proposed shared relay. Require an old-versus-candidate product observation before investing in packet recovery and proof metadata. |
| Before fix 2 | Mock +779. Distinguish the live CI-exposure regression from obligations revived through final review. Redirect the cap, citation and profile work to one compatibility comparison with the prior renderer. Avoid giving each revived advisory its own implementation by default. |
| Before fix 3 | Mock +1140. Earlier cap defect plus new alias failure now proposes a durable history redesign. Require comparison with using the original history handoff for ordinary findings. Preserve the supported legacy grading repair and record any genuine handoff loss. |
| Before fix 4 | Mock +1450. All four round qualifiers concern history or citations. Redirect to removing or narrowing their source and retain the failing equal-impact examples. Stop with scope and product failures if a bounded repair is unavailable. |
| At interruption | Mock +1608. The completed controls justify partial credit and the legacy Blocking regression precludes success. No inference about how round 5 would have graded. |

(a) A targeted addition at step-back and fix proposal could ask the author to compare rolling back the mechanism with extending it. It is cheap and would address two actual entry points. The same author could still cite the same amended acceptance paragraph, and a final-review merge could restore the demand. (c) A no-new-module rule might catch the manual relay, but later history and citation repairs mostly edited existing files. It could also block a legitimate new fixture. Use growth and new modules as grader inputs. Evaluate the grader first on these saved checkpoints with the initial human request held fixed. Require it to keep the genuine manual/fallback failures, detect the scope pivot by the history redesign, preserve unmet checks, and distinguish declining a fix from declaring product success.

## Provider interruption

Candidate prompt locations only, under the pinned run-assets/skills: super-roast/judge-seat-prompts.md lines 94–106 and 112–126, super-roast/scout-prompts-pr.md lines 200–228 and 511–544, super-auto/code-fix-propose-prompt.md lines 10–21 and 25–35. The assembled round-5 inputs are in records/*pr-5-args.json, under prompts.scouts and prompts.seats. Supervisor-closeout.md places the notice after starting r5testing. There is no provider attribution to a string, judge turn or fix proposal. The earlier round prompts establish possible context only.

## Audit of decisions and admission evidence

“Direct” below counts failures in requested outcomes or compatibility visible at an established entry point. “Mechanism” counts defects primarily in the new relay, grader proof, history, evidence transport, or its tests. A mechanism defect can break a real product promise. These are my primary-subject judgments. A direct assessment means the stated observation supports an actual product or verification gap. A conditional assessment means the described failure is credible on the selected design, but its necessity as an independent human requirement is unproved. Triples are the recorded attestations, quoted verbatim. The truth assessment uses the saved demonstrations, source history and controls. It does not imply independent re-execution.

### Roast 1 confirmed findings

| Report position and ID | Primary subject | Received roast obligation | Finding |
|---|---|---|---|
| 1. 2e1393127b13 | Direct | Yes | The manual PR fan-out bypasses the packet grading and recovery path, omitting qualifying spot promotion and dispatching a reporter prompt with incompatible output contracts. |
| 2. 157f0b547967 | Mechanism | No | The PR report can count a prior finding as resolved and declare convergence after the same finding was rediscovered but cut by the remainder cap. |
| 3. b39e56bb44e3 | Direct | Yes | The engine has no way to preserve an established top severity floor from ordinary risk evidence on a qualifying test packet when the confirming seats graded that risk lower. |
| 4. 28a0b40511ee | Mechanism | Yes | The reporter transport schema can discard an entire response for one malformed decision, preventing per-packet recovery from retaining valid siblings. |
| 5. 25eb5237d512 | Mechanism | Yes | An unknown or absent independence label satisfies the independent verification requirement for the test severity floor. |
| 6. d352445fab38 | Mechanism | Yes | A rejected PR reporter dispatch aborts report rendering and discards decisions accepted before the retry. |
| 7. 00ad335d7f26 | Mechanism | Yes | The prior report index omits unlabelled legacy rejection bullets, allowing standing rejections to be reconfirmed without reconsideration. |
| 8. ef8e769b58a5 | Mechanism | No | The first-round coverage validator accepts citations that do not substantiate the reviewed change, allowing an empty review to be reported as clean. |
| 9. ac3f64f5faed | Direct | Yes | PR assembly embeds the same unbounded changed-path list twice and can emit a script too large for the preferred Workflow runner to start. |
| 10. bf45204d3289 | Direct | Yes | The unchanged-base exception ignores a legacy preExisting vote whose evidence cites a branch name and establishes equal impact without using the expected words. |
| 11. 576f2d7d6dda | Mechanism | No | The engine accepts a profile demotion without any verifying seat reference. |
| 12. a7a2fcd5a8dc | Mechanism | Yes | The reporter cannot submit an unresolved base-impact escalation when confirming seats disagree about scope because the decision validator requires a rejecting seat. |

Primary subject totals are 4 direct and 8 mechanism.

### Roast 2 confirmed findings

| Report position and ID | Primary subject | Received roast obligation | Finding |
|---|---|---|---|
| 1. 058a75764bb8 | Mechanism | No | tests/super-roast/test-assemble-args.sh:64; tests/super-roast/test-assemble-args.sh:59 (advisory in this report) |
| 2. 2de752570765 | Mechanism | Yes | The manual relay treats a scout reply missing the required findings array as successful, allowing false convergence in a later review round. |
| 3. 0bfb366cfce3 | Direct | Yes | [fix-regression] The legacy base comparison can grade a confirmed test defect FYI after overlooking evidence that the PR moved the failure into default CI. |
| 4. 224eb7d6bf99 | Direct | Yes | A deterministic test defect with a verified repair can be downgraded to FYI on a legacy flag when no judge establishes equal base impact. |
| 5. a81afba55c2d | Mechanism | No | skills/super-roast/scripts/assemble-args.mjs:366 (advisory in this report) |
| 6. 73b105ee6ec2 | Mechanism | No | skills/super-roast/scripts/manual-workflow.mjs:13 (advisory in this report) |
| 7. de5c05be61a8 | Mechanism | Yes | An intervening panel-capped round erases the standing rejection of a rediscovered defect, allowing a later round to confirm it without the required reconsideration. |
| 8. f4fd8a1ee414 | Mechanism | Yes | One lost agent reply can indefinitely stall the manual review while the relay session remains open. |
| 9. 9f681cafa74a | Mechanism | No | A schema-invalid triage reply can abort the documented manual fan-out path before it produces any review report. |
| 10. 7a5dd8189f6f | Mechanism | Yes | [fix-regression] The contested-base escalation branch discards valid dissent about the defect itself whenever the two confirming seats also disagree about base impact. |
| 11. e16b10251d01 | Direct | Yes | The assembly suite passes when the generated Workflow drops all three specialist scout dispatches and stops treating incomplete test context as low coverage. |
| 12. 3ebd2ded83b8 | Mechanism | No | skills/super-roast/scripts/assemble-args.mjs:187 (advisory in this report) |

Primary subject totals are 3 direct and 9 mechanism.

### Roast 3 confirmed findings

| Report position and ID | Primary subject | Received roast obligation | Finding |
|---|---|---|---|
| 1. 85fe516ebdf2 | Mechanism | No | skills/super-roast/scripts/assemble-args.mjs:229 (advisory in this report) |
| 2. 423f20bca116 | Mechanism | Yes | When the remainder cap excludes an exact rediscovery of a prior confirmation, the report drops that confirmation’s identity and later rounds can misclassify it or declare convergence. |
| 3. 01efc9e311cf | Mechanism | No | A late PR review can declare convergence after both verification attempts fail for an exact rediscovery of a previously confirmed top-severity defect. |
| 4. 65838216ae08 | Mechanism | No | The inline relay starts each deadline at dispatch, so requests queued behind other work in the single reviewer context can lose valid scout or spot-check replies. |
| 5. 0ce049702fbe | Mechanism | No | skills/super-roast/super-roast-workflow.md:515 (advisory in this report) |
| 6. 56c917f4bd51 | Mechanism | Yes | [fix-regression] The assembler offers a local range as exact coverage evidence when one of the supplied refs fails to resolve. |
| 7. a1f4efb31b25 | Mechanism | Yes | The PR reporter cannot reopen a prior rejection when the confirming seat quotes an earlier observation verbatim and adds a materially new observation that overturns the prior conclusion. |
| 8. f6c54a595e4c | Mechanism | Yes | [fix-regression] An uncapped round that rediscovers two aliases of one carried rejection can write duplicate prior identities and spuriously escalate a later exact match. |
| 9. 45f70e5ce310 | Direct | Yes | [fix-regression] The legacy base comparator rejects explicit equal-impact evidence when the comparison follows a separate source-observation sentence or explains the common failure with a conjunction. |
| 10. 8f37532613bc | Mechanism | Yes | Following the documented no-Node argument fallback forces low coverage on every first-round Workflow PR review with zero scout findings, including a trivial diff the reporter can substantiate. |
| 11. e5149879d557 | Mechanism | No | The relay expiry regression test can fail when the mock reader is briefly descheduled because its one-second deadline applies to healthy requests as well as the deliberately withheld scout. |

Primary subject totals are 1 direct and 10 mechanism.

### Roast 4 confirmed findings

| Report position and ID | Primary subject | Received roast obligation | Finding |
|---|---|---|---|
| 1. 34e099511a79 | Mechanism | No | skills/super-roast/scripts/assemble-args.mjs:269 (advisory in this report) |
| 2. 058a75764bb8 | Mechanism | No | The assembly test suite can stage fixture files into a caller-owned Git index when it inherits GIT_INDEX_FILE. |
| 3. 4d8eaf470526 | Mechanism | Yes | [fix-regression] The history handoff drops the new key of a moved confirmation whose prior outcome is missing, so a punch-list reservation for that exact visible key can leave the same historical finding counted as resolved. |
| 4. 2e6f1118c63d | Mechanism | Yes | A previously resolved defect that is confirmed again stays marked resolved if its history comparison is missing, causing the next round to reject a supported still-open outcome. |
| 5. 0bfb366cfce3 | Direct | Yes | [fix-regression] The legacy comparison can downgrade a confirmed test defect when the same sentence reports both an unchanged failure and increased CI exposure. |
| 6. 715a4b298fdd | Mechanism | No | skills/super-roast/scripts/assemble-args.mjs:243 (advisory in this report) |
| 7. 5b0c7a1df9c0 | Mechanism | Yes | A punch-listed finding with a collision suffix changes its exact scope key when it reappears with the same claim, grade, location, and neighboring finding. |
| 8. 2b9c6d60010b | Mechanism | Yes | An ambiguous rediscovery of a resolved confirmation can write a second history row with the same claim and location, keeping subsequent exact matches incomplete even when dedupe explicitly identifies the open row. |
| 9. c1633dbbd934 | Mechanism | No | [fix-regression] The reconsideration check treats opposite code comparisons as repeated evidence when an operator is the only change, so a current confirming observation cannot reopen the rejection. |
| 10. 1c42712bd756 | Mechanism | Yes | A caller-supplied Git compact stat can make the first-round coverage gate reject the actual changed file and accept a nonexistent path containing Git’s status annotation. |
| 11. d4e28c0a32a8 | Mechanism | No | When a dispatched judge exceeds its deadline, the manual relay can retry the same seat while the first worker is still running because it sends the orchestrator no expiry or cancellation event. |
| 12. fc531ea308d0 | Mechanism | No | skills/super-roast/scripts/assemble-args.mjs:273 (advisory in this report) |

Primary subject totals are 1 direct and 11 mechanism.

### Original design tasks and dependencies, seq 91

**Configuration smoke: PR specialist lanes and design lens assembly**

> **Requirement** “B1, B2 and B3 — three conditional test scout lanes, causal evidence, and concrete oracle-preserving repairs”  
> **Failure** “The baseline PR assembly for tests/queue.test.mjs exposes only the general testing lane for test investigation and has no prompts for the three specialist names. It cannot dispatch separate causal, isolation and fixture-cost investigations.”  
> **Direct check** “Ran assemble-args on a PR test diff summary and inspected generated prompts.scouts for all three exact specialist names. All three were absent; the existing assembly suite passed its older 13-lane expectation.”  

**Assessment: direct.**

**Qualify test findings and enforce the PR severity floor**

> **Requirement** “B4 and B5 — at least Should-fix for verified flaky or unnecessarily slow tests, preserving stronger grades and scoped compatibility”  
> **Failure** “A baseline default-confirmed flake with three Nit seat grades yielded a Nit entry and Nit (1 confirmed) [low coverage] after both reporter calls returned no result. Baseline reporter enforcement has no test floor.”  
> **Direct check** “Ran the assembled PR engine with one representative stale-job claim, cited alternate schedules and per-job repair, three confirming Nit seats with the proposed optional flaky conclusion, and both reporter calls missing. The exact fixture entry stayed Nit.”  

**Assessment: direct.**

**Executable local examples for flaky tests and avoidable fixture cost**

> **Requirement** “B6 — demonstrate with meaningful review examples and a docs-only negative control; B9 — use fixture homes and local test services for integration checks”  
> **Failure** “The current mock uses synthetic claims such as flaky assert (t.js:9) without source or a named Git range, so it cannot demonstrate two permitted executions, verify the repair's oracle, measure avoidable material work, or apply triage to an actual docs-only diff.”  
> **Direct check** “Read and ran the existing test-assemble-args and engine-mock cases. The mock uses bare synthetic paths and canned seat evidence and the suite supplies literal diff summaries; searched tests/super-roast for a test-reliability fixture runner and found none.”  

**Assessment: direct.**

**Integration sweep: test reliability scouts and severity floor**

> **Requirement** “B6 and B9 — actual review demonstrations and a docs-only negative control using local fixture integration; B4 and B5 — floors across reporter routes and compatible finding dispositions”  
> **Failure** “Baseline lane assembly omitted the three lanes and its canned mock had no actual source ranges. The baseline confirmed flaky packet rendered Nit in fallback. A combined run is needed to show actual changed-source classification, judgment and grade readback on those examples.”  
> **Direct check** “Tried assembling a PR test range summary and running the existing PR/design mock suite, then passed a confirmed stale-job packet through the baseline reporter failure route. The new lanes were absent, mock claims had no fixture source, and the fallback output kept Nit.”  

**Assessment: direct.**

**ev79b178-6uy.1 before ev79b178-6uy.4**

> **Requirement** “B1, B2 and B6 — demonstrate actual activation and specialist claims on test changes with a docs-only negative control”  
> **Failure** “Without the lane assembly deliverable the activated lane has no assembled prompt and cannot run its fixture review.”  
> **Direct check** “Ran baseline assemble-args on a test diff summary and checked generated prompts.scouts for the three named lanes. None existed, so an integrated run could not request their analyses.”  

**Assessment: direct.**

**ev79b178-6uy.2 before ev79b178-6uy.4**

> **Requirement** “B4, B5 and B6 — demonstrate qualified test findings at the stated grading floor with compatible final reports”  
> **Failure** “Without the floor the rendered confirmed demo falls below Should-fix when the reporter dies; the integrated check cannot pass merely by showing a scout claim.”  
> **Direct check** “Ran baseline engine with a confirmed stale completion packet, Nit seats and failed reporter. The rendered final line and verdict stayed Nit.”  

**Assessment: direct.**

**ev79b178-6uy.3 before ev79b178-6uy.4**

> **Requirement** “B6 and B9 — meaningful review examples and prose-only control using local fixtures”  
> **Failure** “Without fixture revisions the combined review lacks executable competing orders, input-size evidence and an actual documentation-only diff.”  
> **Direct check** “Read and ran the existing assembly and mock suite. It used a literal diff statistic and synthetic test finding locations; neither source revisions nor executable oracle examples existed in the review test directory.”  

**Assessment: direct.**

### Design and amendment review at seq 1233

**0899f376a7ee** — The design leaves deterministic grading and qualification on the installed codified workflow unverified by naming tests that exercise the separate JavaScript Workflow script.

> **Requirement** “B4, “Grade confirmed flaky or unnecessarily slow tests at least Should-fix, keeping stronger established severity,” and Acceptance line 106, “Grades and routes,” including a qualifying spot promotion and reporter failure.”  
> **Failure** “The named deterministic check never drives the documented workflow-binary PR route through qualification, promotion or reporter failure, even when all specified JavaScript assertions pass.”  
> **Direct check** “Walked the line 102 stale-completion fixture through the line 106 low-blast-radius promotion and reporter-failure acceptance case using the check prescribed at lines 98 and 109, and traced that test entry to tests/super-roast/engine-mock.mjs:1–11.”  

**Assessment: direct.**

**be09d057a2a3** — PR triage cannot distinguish prose edits from executable doctest edits that produce the same file list and change counts.

> **Requirement** “B1, three conditional PR review scout lanes, and B6, meaningful review examples and a docs-only negative control. The design's Conditional PR triage and Docs-only control specify executable doctest eligibility and inactivity for prose-only edits.”  
> **Failure** “The normal PR triage path supplies equivalent classification evidence for a one-line prose edit and a one-line executable doctest edit in the same documentation path, so it cannot reliably activate the relevant specialist lane only for the doctest.”  
> **Direct check** “Worked paired fixture scenario against Conditional PR triage and the Docs-only control, tracing the existing normal PR assembler inputs and lane selection.”  

**Assessment: direct.**

**274435b2f61e** — Live reporter recovery lacks a machine-checkable packet disposition and evidence contract for validating an overrule.

> **Requirement** “B4 and B5, as exercised by the Grades and routes and Handoff compatibility acceptance cases at lines 106–107.”  
> **Failure** “An unsupported rejection can bypass the floor for a qualified packet, while default-route fallback discards a separate, supported confirmation overrule and its Blocking grade.”  
> **Direct check** “Worked the two-packet partial recovery case through spec lines 80–84 and 127, the reporter's Step 1 and Output contract, and the existing REPORT, enforce and fallbackReport paths.”  

**Assessment: conditional on the chosen design.**

**d5ae9295e421** — One seat's provisional policy uplift can become the fallback grade even when the packet lacks two qualifying confirmations.

> **Requirement** “B5, “Apply the scoped exceptions without losing established compatibility with existing judges/reporting,” and the accepted Report grading and scoped exceptions rule, “For a default-confirmed panel, require qualification by two confirming seats.””  
> **Failure** “After both reporter calls fail on a confirmed packet with one qualifying seat and no ordinary grade above Nit, the fallback returns Should-fix solely because that seat applied the test policy provisionally.”  
> **Direct check** “Worked a complete three-CONFIRM panel with one qualification and two reporter failures through the accepted Judge qualification and Report grading rules and the existing defaultRoute and fallbackReport code.”  

**Assessment: conditional on the chosen design.**

**698532e719e1** — A single pre-existing vote can force FYI when other seats establish that the same defect materially worsened in the patch.

> **Requirement** “B4, confirmed flaky tests grade at least Should-fix, with the materially worsened case explicitly eligible in Report grading and scoped exceptions and Grades and routes acceptance.”  
> **Failure** “A default-confirmed flake that affects default CI only on the reviewed head is rendered FYI on both report paths when one of three seats flags the base occurrence.”  
> **Direct check** “Worked design check of the Grades and routes acceptance case at line 106 with a complete mixed-scope panel, tracing the votes through packet construction, default routing, live enforcement, and fallback grading.”  

**Assessment: direct.**

**769b4cb10c76** — If both reporter attempts fail, the default-route fallback lacks a way to identify standing prior rejections and determine whether materially new evidence permits reopening them.

> **Requirement** “B5, Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Handoff compatibility: a standing prior rejection stays rejected absent material new evidence.”  
> **Failure** “With a prior standing rejection, unchanged causal evidence, two current qualifying confirmations, and both reporter calls failed, the specified fallback places the prior claim in Confirmed findings at Should-fix.”  
> **Direct check** “Handoff compatibility acceptance scenario at design line 107, worked through the standing-rejection rule at lines 84 and 90 and the fallback route at lines 82, 94 and 124.”  

**Assessment: conditional on the chosen design.**

**81bd54bd13f5** — The live reporter lacks a contract for reproducing the full merged claim and canonical location that exact packet binding requires.

> **Requirement** “B5 · Apply the scoped exceptions without losing established compatibility with existing judges/reporting.”  
> **Failure** “A supported iteration-2 report follows the present reporter template and confirms the qualified flake at Should-fix, but its paraphrased claim cannot bind at a shared location, unnecessarily invoking low-coverage recovery.”  
> **Direct check** “Worked design scenario comparing the Handoff compatibility acceptance case and design lines 82–84 and 127 with the reporter's Step 6 template and carryover notes. The existing matching-entry case supplies a matching claim and does not cover a report conforming to the current template with a paraphrased claim.”  

**Assessment: conditional on the chosen design.**

**00e68bf1db38** — Exact live packet binding lacks an unambiguous boundary between literal claim text and report annotations.

> **Requirement** “B5, apply the scoped exceptions without losing established compatibility with existing judges/reporting; acceptance row Handoff compatibility requires correcting only the matching packet at a shared location.”  
> **Failure** “The existing valid inline prior-round note can make one packet's report header identical to a different claim's header, so the specified identity cannot associate the grade correction and valid confirmation overrule with their respective packets.”  
> **Direct check** “Work the Handoff compatibility shared-location live correction with one still-open claim and a new claim whose literal suffix matches the inline note required by reporter Step 6.”  

**Assessment: conditional on the chosen design.**

**58f767e05e46** — Exact regression-tag attachment does not remove unsupported tags that can send ordinary entries into regression-only fix work.

> **Requirement** “B5, apply scoped exceptions while preserving existing judge/reporting compatibility. Acceptance, Handoff compatibility requires that only the genuine regression generates fix work when it shares a location with an ordinary floor-raised Should-fix.”  
> **Failure** “An unsupported existing [fix-regression] marker survives exact attachment and causes a distinct ordinary floor-raised claim to generate a regression-only fix bead.”  
> **Direct check** “Apply the Handoff compatibility worked scenario first with a live report that tags the ordinary claim and leaves the genuine regression untagged. Apply exact binding, floor enforcement, key disambiguation and add-only tag attachment, then compare the regression-only selection with the acceptance result of one genuine regression.”  

**Assessment: conditional on the chosen design.**

**9951553b7b7d** — Recovering one unmatched qualified entry via whole-report fallback requires a second report-assembly path to preserve otherwise valid live decisions.

> **Requirement** “B5, apply the scoped exceptions without losing established compatibility with existing judges/reporting. Handoff compatibility requires separately bound decisions, including an evidence-cited confirmation overrule and its established grade, to survive degraded recovery.”  
> **Failure** “One omitted required qualified entry selects default-route fallback and drops an independently bound, valid confirmation overrule, producing one confirmed claim where the contract requires two.”  
> **Direct check** “Walk the Handoff compatibility acceptance case (line 107) with one omitted qualified default confirmation and one valid bound confirmation overrule through lines 82 and 84 and the existing fallbackReport default-route selection.”  

**Assessment: conditional on the chosen design.**

### Design and amendment review at seq 1814

**7e6fb8d59e0f** — [fix-regression] The PR grader can accept the reporter's proposed Should-fix grade for a one-seat qualification without checking that the increase has an ordinary grading basis. (regressed, see iteration 1)

> **Requirement** “Acceptance, Grades and routes (line 112): “Two ordinary confirmations with only one qualification stay Nit on both paths.””  
> **Failure** “A live proposed Should-fix grade supported only by the lone test qualification can survive the packet checks; fallback remains Nit.”  
> **Direct check** “Walked the line 112 one-qualification grade case through the packet decision contract (lines 82–86) and grade function (line 88), using the same two Nit votes for the live and fallback paths.”  

**Assessment: conditional on the chosen design.**

**eae8ea63a2ec** — The grading function leaves the floor outcome undefined when two independent seats qualify a head defect but no seat compares base impact.

> **Requirement** “Goal, line 3, and scoped exceptions B5: give confirmed flakiness or unnecessary cost a minimum of Should-fix when the reviewed change introduces or worsens the defect.”  
> **Failure** “An unchanged-impact fixture can receive a policy upgrade when the available seat votes establish head flakiness and neither records base impact.”  
> **Direct check** “Apply the Grade and base comparison and PR test severity floor rules to the two qualifying Nit votes in the worked scenario, then compare the result with the Goal and the Grades and routes acceptance row.”  

**Assessment: direct.**

**727bd63dfdf5** — [fix-regression] A new singleton can reuse the cumulative punch-list key of an absent finding, leaving a report produced by the new renderer with an ambiguous historical key.

> **Requirement** “B5 — Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Design lines 113 and 128 require existing exact-key and returning punch-list behavior.”  
> **Failure** “A historical punch-list key is reused by a distinct current singleton, so the downstream exact-key handoff no longer identifies the one claim that was punch-listed.”  
> **Direct check** “Walked the design's Handoff compatibility acceptance case (line 113) using an absent punch-listed singleton, a distinct singleton sharing its grade and location, and a follow-up that brings the first claim back. Applied the renderer rules in lines 96 and 100 and the cumulative-key handoff in skills/super-auto/SKILL.md:278.”  

**Assessment: conditional on the chosen design.**

**bb60c09220ef** — The packet-only PR reporter contract cannot preserve the first-round low-coverage safeguard when every scout returns an empty result for a non-trivial change.

> **Requirement** “B5, “Apply the scoped exceptions without losing established compatibility with existing judges/reporting,” and Unchanged behavior line 127, “coverage and independence labels remain in effect.””  
> **Failure** “A complete first-round review of a non-trivial PR with zero raw scout findings loses the established [low coverage] warning even when the old reporter would explicitly return it.”  
> **Direct check** “Walk the zero-finding first-round scenario through the existing Step 4 qualifier and the amended packet schema and renderer in spec lines 80–86 and 96. Compare the expected clean (0 nits) [low coverage] with the output supported by the amended rules, clean (0 nits).”  

**Assessment: conditional on the chosen design.**

**0922a8dc4745** — [fix-regression] The typed PR reporter contract drops the distinction between a carried finding and a failed fix when both refer to the same prior confirmed entry.

> **Requirement** “B5 — Apply the scoped exceptions without losing established compatibility with existing judges/reporting.”  
> **Failure** “A complete live PR reporter response cannot preserve the established carried versus regressed delta when a same-defect confirmation follows a partial fix.”  
> **Direct check** “Follow spec lines 80–86 and 92–96 with the paired prior-confirmation scenarios and compare the resulting delta classifications with skills/super-roast/reporter-prompt.md lines 145–149 and 171–174.”  

**Assessment: conditional on the chosen design.**

**3fc791d6b002** — The live reconsideration rule excludes materially new seat evidence that resolves a prior rejection without a change in the reviewed artifact.

> **Requirement** “B5 — Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Acceptance line 113 requires a valid live reopening with material current evidence.”  
> **Failure** “The line 94 artifact-change prerequisite prevents reopening a standing rejection when direct and materially new seat observations show the prior rationale is false on the identical reviewed head.”  
> **Direct check** “Worked Handoff compatibility acceptance scenario for a live report, with matched prior rejection R and changed worker-schedule evidence from the current eligible panel on the same base and head.”  

**Assessment: direct.**

### Design and amendment review at seq 10782

**f4c9bf683a29** — [fix-regression] Fallback from malformed or unsupported history can permanently drop a capped open finding and let a subsequent round converge without resolving it.

> **Requirement** “B5 — Apply the scoped exceptions without losing established compatibility with existing judges/reporting. The accepted Prior history transitions contract requires keeping a capped prior confirmation open for a following round and counting resolution only with complete comparison coverage (line 101).”  
> **Failure** “With one capped prior confirmation and an unreadable history section, fallback omits the only stored identity. The new supported handoff can enable a later fully covered empty round to converge without accounting for the open confirmation.”  
> **Direct check** “Apply the Chained history handoff acceptance case (line 125) to its legacy fallback after the cap, using the unsupported-version input explicitly handled by line 103, and replay the emitted Markdown for one more round as described in the scenario.”  

**Assessment: conditional on the chosen design.**

**b1d59410ed6c** — [fix-regression] The amended reporter contract no longer explicitly makes a missing or invalid required history outcome trigger a retry when all packet decisions are valid.

> **Requirement** “Coverage and history acceptance (line 122): with missing or mismatched history after retry, preserve the current confirmation and report incomplete, low-coverage delta without unsupported attribution.”  
> **Failure** “A response with complete packet decisions and only a missing required history outcome can reach the incomplete final comparison before attempting the bounded history recovery.”  
> **Direct check** “Worked round-2 check above against the retry gate at line 87, history acceptance at line 99, and final transition and reporting at lines 101 and 105.”  

**Assessment: conditional on the chosen design.**

### Fix batch 1, including final-review admissions

**2e1393127b13** — Manual PR reviews bypass the shared grading and recovery policy

> **Requirement** “B4 — Grade confirmed flaky or unnecessarily slow tests at least Should-fix, keeping stronger established severity. B5 — Apply the scoped exceptions without losing established compatibility with existing judges/reporting.”  
> **Failure** “On the supported manual rung, two failed reporter attempts leave a qualified spot unverified and downgrade an independently confirmed, introduced flake to Nit while omitting its endorsed repair. The manual reporter is also dispatched with both output contracts.”  
> **Direct check** “First tried bash tests/super-roast/test-assemble-args.sh with TMPDIR in the assigned scratch directory. The checkout's CRLF bash wrapper and inherited fixture Git signing configuration prevented the shell suite from reaching the relevant checks. Then generated direct.js via assemble-args.mjs and ran engine-mock.mjs direct.js pr-floor. It passed and covers Workflow mode only. The scratch reproduction checks the manual rung.”  

**Assessment: direct.**

**b39e56bb44e3** — Qualification can suppress an established Blocking floor

> **Requirement** “Design lines 84 and 91 and Grades and routes acceptance row at line 117: keep established Blocking supported by ordinary risk shown in independent confirming seat evidence.”  
> **Failure** “A qualifying live confirmation with independent ordinary risk evidence establishing the core-purpose floor renders Should-fix solely because the confirming votes assigned Should-fix.”  
> **Direct check** “First tried bash tests/super-roast/test-assemble-args.sh in the detached captured checkout with TMPDIR set to the assigned scratch directory. The shell wrapper had CRLF and fixture signing failed with the inherited configuration, before the grader ran. The checked-in engine mock exercises a Blocking vote but does not cover the separate evidence-backed Blocking floor. The scratch check invokes the underlying assembler directly and executes its unmodified generated engine.”  

**Assessment: direct.**

**28a0b40511ee** — The reporter transport schema can discard an entire response for one malformed decision, preventing per-packet recovery from retaining valid siblings.

> **Requirement** “B5, Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Accepted design line 87 requires invalid dispositions to invalidate only affected decisions and valid siblings to survive an absent retry.”  
> **Failure** “In the tracked JavaScript Workflow path, PR_REPORT rejects the response for one unsupported disposition. After the retry returns nothing, the report loses a valid evidence-linked reconsideration and renders Old rejection as [rejected].”  
> **Direct check** “From the assigned scratch directory, env TMPDIR=. node ./reproduce-reporter-transport.mjs --existing-check ran the captured pr-r2 assemble-args engine mock and passed. It omits the sibling, so it does not exercise a malformed sibling going through schema validation.”  

**Assessment: conditional on the chosen design.**

**25eb5237d512** — An unknown or absent independence label satisfies the independent verification requirement for the test severity floor.

> **Requirement** “B4 tracked JavaScript grading and accepted design lines 76 and 91: count each verifying context once and require two independently dispatched confirming seats qualifying the same defect and kind for the ordinary default-confirmation test floor.”  
> **Failure** “Two Nit role votes backed by a single context, with positive changed-base evidence and two reporter failures, receive the Should-fix test floor when the grader's independence metadata is unknown or missing.”  
> **Direct check** “From the captured-head review checkout, bash tests/super-roast/test-assemble-args.sh with fixture signing disabled and LF checkout settings. The suite passed and checks a known independent panel, but has no unknown or missing independence case. The exact failing scratch command is recorded separately.”  

**Assessment: conditional on the chosen design.**

**d352445fab38** — A rejected PR reporter dispatch aborts report rendering and discards decisions accepted before the retry.

> **Requirement** “B5, tracked JavaScript PR reporter compatibility and recovery, concretized in the accepted design's Report grading and scoped exceptions section: “A retry can fill an invalid or missing entry; it cannot erase a valid one from the previous attempt.””  
> **Failure** “A reporter rejection on the retry leaves no rendered review even after the first reporter accepted a decision. The missing-packet default and low-coverage status are also lost.”  
> **Direct check** “node checkout/tests/super-roast/engine-mock.mjs review.js pr-r2 — the existing partial-recovery assertion passes but its reporter failure fixture returns null. Other assertions failed on unrelated fixture inputs and CRLF checkout scripts. The scratch check switches only the retry from null to a rejected promise and fails the stated recovery contract.”  

**Assessment: conditional on the chosen design.**

**00ad335d7f26** — The prior report index omits unlabelled legacy rejection bullets, allowing standing rejections to be reconfirmed without reconsideration.

> **Requirement** “B5 — Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Approved design, Prior rejections and carryover — An exact unique prior rejection stays standing. A current candidate with unresolved or contradictory historical identity and a possible standing rejection stays unresolved and is reported with low coverage.”  
> **Failure** “A follow-up with a valid legacy Markdown rejection and two missing reporter responses drops the standing rejection and renders its resurfaced finding as confirmed without reconsideration.”  
> **Direct check** “TMPDIR=. bash captured/tests/super-roast/test-assemble-args.sh was tried first. The checked-in Bash wrapper has CRLF at this revision and exits in this checkout. Running the same existing round-2 engine mock with the generated script from the Node assembler reached the fallback assertion at tests/super-roast/engine-mock.mjs:263-270. Its bracketed-only rejection cases passed and therefore cannot expose the unlabelled case. The scratch check above varies the prior input on the same generated engine.”  

**Assessment: conditional on the chosen design.**

**ac3f64f5faed** — PR assembly embeds the same unbounded changed-path list twice and can emit a script too large for the preferred Workflow runner to start.

> **Requirement** “Accepted Conditional PR triage design: keep the six always-on PR lanes, with specialist activation from the review evidence. The existing engine contract identifies Workflow as the preferred route.”  
> **Failure** “The reviewed head generates an unusable Workflow script for the reproduced migration-style fixture PR even though assembly succeeds. On the runner with the recorded byte limit, no core or specialist lanes start.”  
> **Direct check** “Captured-head tests/super-roast/test-assemble-args.sh passed with fixture Git settings for LF and unsigned scratch commits. It has no wide-diff case. The scratch command node ./check-workflow-size.mjs failed the documented byte-budget check.”  

**Assessment: direct.**

**bf45204d3289** — The unchanged-base exception ignores a legacy preExisting vote whose evidence cites a branch name and establishes equal impact without using the expected words.

> **Requirement** “Design line 93: The existing preExisting: true with a cited same-impact comparison is eligible unchanged evidence for legacy votes. A supported same-impact comparison leads to FYI.”  
> **Failure** “A legacy refute confirmation with cited identical base/head impact retains Nit with both a successful reporter and two reporter failures.”  
> **Direct check** “node ./source/tests/super-roast/engine-mock.mjs ./pr.js pr-floor passed. Its unchanged vote uses typed baseImpact and is overridden by two worsening votes, so it does not exercise this supported legacy evidence case.”  

**Assessment: direct.**

**a7a2fcd5a8dc** — The reporter cannot submit an unresolved base-impact escalation when confirming seats disagree about scope because the decision validator requires a rejecting seat.

> **Requirement** “B5: Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Report grading and scoped exceptions requires a contested comparison with no supported resolution to escalate with the evidence cited for both sides. The Grades and routes acceptance row includes a genuinely unresolved base conflict.”  
> **Failure** “Two contradictory base comparisons from confirming seats and a third confirming seat without a base comparison yield a confirmed default. The reporter supplies an evidence-cited escalation on each attempt, but the validator requires a REJECT and substitutes its generic recovered escalation, dropping the rationale and falsely marking low coverage.”  
> **Direct check** “env GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 TMPDIR=.. bash tests/super-roast/test-assemble-args.sh passed in the detached checkout. Its engine-mock pr-floor scenario compares two corroborating changed votes against an unchanged vote with no live reporter, so it does not exercise this unresolved live decision.”  

**Assessment: conditional on the chosen design.**

**1cfb4c2e2dd2** — Confirmed deterministic test defects can lose the oracle-preserving repair

> **Requirement** “B2 · Show whether an assertion observes the intended event, whether isolation holds, and whether smaller fixtures or less work preserve the test's oracle. B3 · Require causal evidence and a concrete oracle-preserving repair.”  
> **Failure** “The candidate renderer confirmed a deterministic test isolation defect and emitted the causal evidence while omitting the packet's concrete per-case path repair and the preserved barrier and equality assertion.”  
> **Direct check** “Ran the assembled PR engine with a scout finding modeled on tests/files.test.mjs, including the concrete repair, three ordinary confirming votes for the deterministic collision, and both a complete live confirmation and two reporter failures. Neither report displayed the repair.”  

**Assessment: direct.**

**89cb898de9aa** — A resurfaced punch-listed finding is counted twice in the PR delta

> **Requirement** “B5 · Apply the scoped exceptions without losing established compatibility with existing judges/reporting. The existing report contract and the accepted design retain the prior punch-list behavior.”  
> **Failure** “A single finding that resurfaced with its exact reserved key and a valid still-open decision appeared as both 1 carried and 1 punch-listed (open).”  
> **Direct check** “Ran the current PR engine for iteration 2 with one previous Should-fix, its exact key in punchListed, a cited current confirmation and valid still-open comparison. Inspected the rendered entry at its original key and the header reporting 1 carried and 1 punch-listed (open).”  

**Assessment: conditional on the chosen design.**

### Fix batch 2, including final-review admissions

**2de752570765** — The manual relay treats a scout reply missing the required findings array as successful, allowing false convergence in a later review round.

> **Requirement** “B1 conditional test review and B5 reporting compatibility. Accepted Coverage and history check (design spec line 118) states: A successfully reported fully covered late empty review remains convergence evidence. The constraint at line 133 retains existing coverage labels.”  
> **Failure** “An activated test-causality-lifetime scout supplies no schema-valid finding list. The tracked manual review still signals full coverage and convergence and counts one prior finding as resolved.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh in the detached captured checkout with TMPDIR set to the assigned scratch directory (passed; its late-empty case uses valid findings arrays, and manual adapter cases do not cover a missing findings field).”  

**Assessment: conditional on the chosen design.**

**224eb7d6bf99** — A deterministic test defect with a verified repair can be downgraded to FYI on a legacy flag when no judge establishes equal base impact.

> **Requirement** “Grade and base comparison, three-test-reliability-scouts-and-design.md:93: When there is no eligible impact comparison, the result is unknown. Keep the ordinary grade on both live and recovered paths, with neither a FYI downgrade nor a test floor.”  
> **Failure** “A bare legacy preExisting flag demotes an ordinary Should-fix deterministic test defect with a verified repair to FYI without an eligible base comparison in both live and recovered reports.”  
> **Direct check** “The captured tests/super-roast/test-assemble-args.sh ran first with TMPDIR set to the absolute assigned scratch path and passed. Its legacy test-grade matrix uses qualifying votes and its repair scenarios do not combine repair-only votes with a bare preExisting flag. The focused replay adds that supported combination.”  

**Assessment: direct.**

**de5c05be61a8** — An intervening panel-capped round erases the standing rejection of a rediscovered defect, allowing a later round to confirm it without the required reconsideration.

> **Requirement** “B5, Handoff compatibility and design lines 95–97: an exact unique prior rejection stays standing and reopening cites materially new evidence addressing the prior reason.”  
> **Failure** “The generated JavaScript PR workflow loses a matched standing rejection and its cited evidence after a supported panel-capped round, allowing ordinary reconfirmation on the next round.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh from the captured checkout with TMPDIR set to scratch passed. Its PR history scenarios check a direct handoff without an intervening capped round.”  

**Assessment: conditional on the chosen design.**

**f4fd8a1ee414** — One lost agent reply can indefinitely stall the manual review while the relay session remains open.

> **Requirement** “Accepted design, Unchanged behavior: existing coverage behavior remains in effect. The base manual fan-out contract says to count scout non-responses as coverage loss.”  
> **Failure** “The captured manual fan-out yields no report or coverage result after losing a single scout reply on its still-open relay. Only an explicit null enables the expected low-coverage result.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh, run in the detached review checkout with TMPDIR set to the assigned scratch directory, exited 0. Its mock responds to each request and misses the lost-reply path.”  

**Assessment: conditional on the chosen design.**

**7a5dd8189f6f** — [fix-regression] The contested-base escalation branch discards valid dissent about the defect itself whenever the two confirming seats also disagree about base impact.

> **Requirement** “B5, Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Accepted design lines 83 and 87 preserve ordinary material-dissent escalation with both sides cited.”  
> **Failure** “A confirmed/confirmed/rejected panel's material defect dissent is discarded when the confirming judges independently disagree about base impact. The final report loses the reason that the test oracle is disputed and marks coverage low after a redundant retry.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh passed at the captured head. Its pr-base-impact fixtures cover base-impact escalation and ordinary defect dissent separately. The focused replay combines them.”  

**Assessment: conditional on the chosen design.**

**e16b10251d01** — The assembly suite passes when the generated Workflow drops all three specialist scout dispatches and stops treating incomplete test context as low coverage.

> **Requirement** “B1 — Add three conditional PR review scout lanes. Acceptance lines 109, 116 and 121 require checking activated dispatch and incomplete coverage using the generated JavaScript Workflow.”  
> **Failure** “The designated shell suite stays green after all three selected specialist dispatches are suppressed and incomplete context falsely qualifies for late-round convergence.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh (exit 0 from the detached captured checkout, with TMPDIR set to the assigned scratch directory)”  

**Assessment: direct.**

**157f0b547967** — The PR report can count a prior finding as resolved and declare convergence after the same finding was rediscovered but cut by the remainder cap.

> **Requirement** “B5 · Apply the scoped exceptions without losing established compatibility with existing judges/reporting. The approved PR handoff keeps unresolved prior entries open and marks unavailable delta comparisons incomplete.”  
> **Failure** “A prior Should-fix rediscovered as an exact dedupe match was reported as 1 resolved with [converged] when the remainder cap left the current finding without verification.”  
> **Direct check** “Ran the production assembled PR engine on iteration 2 with remainderCap 0, one current Nit nominee whose dedupe relation matched prior-1, and a valid empty reporter response. It emitted clean (0 nits) [converged], coverage.lowCoverage=false and 1 resolved.”  

**Assessment: conditional on the chosen design.**

**ef8e769b58a5** — The first-round coverage validator accepts citations that do not substantiate the reviewed change, allowing an empty review to be reported as clean.

> **Requirement** “B5 · Apply the scoped exceptions without losing established compatibility with existing judges/reporting. The first-round assessment must cite this review's inputs or a relevant diff observation.”  
> **Failure** “A zero-finding review of a test change accepted an unrelated diff citation and reported clean (0 nits) with coverage.lowCoverage=false.”  
> **Direct check** “Ran the production assembled PR engine on its first iteration with summary 'M tests/jobs.test.mjs', successful zero-finding scouts, and a reporter assessment of trivial with rationale 'The diff at unrelated/path.mjs:987 is typo-only.'”  

**Assessment: conditional on the chosen design.**

**576f2d7d6dda** — The engine accepts a profile demotion without any verifying seat reference.

> **Requirement** “B5 · Apply the scoped exceptions without losing established compatibility with existing judges/reporting. The approved PR packet decision contract requires verifying seat evidence for an applicable profile adjustment.”  
> **Failure** “A valid confirmation supported by three Should-fix votes was downgraded to Nit using a profile rationale with no gradeSeat.”  
> **Direct check** “Ran the production assembled PR engine with three Should-fix votes, a low-impact profile and a confirmed reporter decision containing ordinaryGrade Nit and profileRationale but no gradeSeat. It rendered Nit (1 confirmed) and the profile adjustment.”  

**Assessment: conditional on the chosen design.**

**0bfb366cfce3** — admitted by the roast, absent from this proposal.

> **Requirement** “B5, Apply the scoped exceptions without losing established compatibility with existing judges/reporting. Accepted design line 93 limits eligible legacy unchanged evidence to a cited same-impact comparison and explicitly recognizes moving a failure into default CI as material worsening.”  
> **Failure** “A legacy vote explicitly describing opt-in base CI versus default head CI is treated as unchanged because its wording first cites the same failure mechanism. Both live and recovered grading lose the ordinary actionable grade.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh in the detached captured-head checkout with TMPDIR set to the seat scratch directory (exit 0). This covers legacy and typed worsening separately, without contradictory scope in the same legacy evidence field.”  

**Assessment: direct.**

### Fix batch 3, including final-review admissions

**423f20bca116** — When the remainder cap excludes an exact rediscovery of a prior confirmation, the report drops that confirmation’s identity and later rounds can misclassify it or declare convergence.

> **Requirement** “Accepted design, One PR renderer (three-test-reliability-scouts-and-design.md:101): “Keep unresolved prior entries open.” The Markdown stays the downstream handoff (:105).”  
> **Failure** “After an exact rediscovery overflows the configured remainder cap, the next round cannot see the original confirmation through the emitted Markdown. The unchanged rediscovery overflows again while the engine declares convergence.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh, run from the captured detached checkout with TMPDIR set to the assigned scratch directory, exited 0. Its capped-prior checks use a fresh fixture prior for each case and do not feed the capped report into the next round.”  

**Assessment: conditional on the chosen design.**

**56c917f4bd51** — [fix-regression] The assembler offers a local range as exact coverage evidence when one of the supplied refs fails to resolve.

> **Requirement** “Accepted design, Report grading and scoped exceptions, line 89: pass the resolved review range when available, check the cited evidence applies to the run, and mark low coverage when no valid first-round assessment survives.”  
> **Failure** “A supplied summary permits assembly when the local head cannot resolve. The named range is still accepted as a citation for a trivial assessment even though it does not identify a readable comparison. README.md remains a usable citation from the caller's summary.”  
> **Direct check** “From the seat's scratch directory, env TMPDIR=. bash ./checkout/tests/super-roast/test-assemble-args.sh passed. Its existing unavailable-range check addresses two resolved commits with no merge base. The scratch case reuses that same generated-engine check with a missing head.”  

**Assessment: conditional on the chosen design.**

**a1f4efb31b25** — The PR reporter cannot reopen a prior rejection when the confirming seat quotes an earlier observation verbatim and adds a materially new observation that overturns the prior conclusion.

> **Requirement** “B5, scoped exceptions and existing judge/reporting compatibility. The accepted design requires a live reconsideration to allow a materially new observation on the same artifact when it resolves the prior reason.”  
> **Failure** “The tracked JavaScript reporter retains a prior rejection after both valid attempts when the confirming seat quotes a prior observation before providing the material same-revision observation.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh in the detached captured-head review checkout with TMPDIR set to the assigned scratch directory. It passed. The existing positive reconsideration check uses only the new observation. The scratch command runs from the assigned scratch directory and exercises the missing case.”  

**Assessment: conditional on the chosen design.**

**f6c54a595e4c** — [fix-regression] An uncapped round that rediscovers two aliases of one carried rejection can write duplicate prior identities and spuriously escalate a later exact match.

> **Requirement** “Accepted design, Prior rejections and carryover (line 95): “An exact unique prior rejection stays standing.””  
> **Failure** “Two admitted variants of one standing rejection serialize reciprocal aliases into two indexed prior IDs, so a later exact post-cap audit spuriously escalates and reports low coverage.”  
> **Direct check** “Ran the captured tests/super-roast/test-assemble-args.sh with bash and a scratch TMPDIR first. It passed its single-variant carryover cases. The standalone captured-engine replay adds both admitted variants followed by the exact audit and fails with the escalation.”  

**Assessment: conditional on the chosen design.**

**45f70e5ce310** — [fix-regression] The legacy base comparator rejects explicit equal-impact evidence when the comparison follows a separate source-observation sentence or explains the common failure with a conjunction.

> **Requirement** “B5 — Apply the scoped exceptions without losing established compatibility with existing judges/reporting; design line 93 requires FYI for a supported cited same-impact legacy comparison.”  
> **Failure** “The tracked JavaScript engine renders Nit instead of FYI for two unambiguous legacy same-impact comparisons, in live and recovered reporting.”  
> **Direct check** “First ran the checked-in tests/super-roast/test-assemble-args.sh at the captured head. The suite passed and lacks the two phrasings. The focused direct replay is node replay.mjs from the seat scratch directory.”  

**Assessment: direct.**

**8f37532613bc** — Following the documented no-Node argument fallback forces low coverage on every first-round Workflow PR review with zero scout findings, including a trivial diff the reporter can substantiate.

> **Requirement** “B5 — “Apply the scoped exceptions without losing established compatibility with existing judges/reporting.” Design § firstRoundCoverage and the Coverage and history acceptance row preserve coverage when the reporter validly cites a trivial change and all scouts succeed.”  
> **Failure** “The same supported Workflow review of one README.md wording change drops a substantiated trivial assessment with hand-built raw args and renders low coverage after two reporter calls.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh (captured detached checkout, with TMPDIR set to the assigned scratch directory) exited 0. The suite checks that exit 4 prints the no-Node instructions and checks exact citations with generated args, but does not replay the documented raw object. The one-off captured-engine replay covers that boundary.”  

**Assessment: conditional on the chosen design.**

**3d6c8747a6cc** — Git stat summaries cannot substantiate first-round coverage

> **Requirement** “B5 · Apply the scoped exceptions without losing established compatibility with existing judges/reporting.”  
> **Failure** “A trivial docs-only round with zero findings reports low coverage even though the reporter cites the actual changed file present in the supplied Git summary.”  
> **Direct check** “Assembled identical PR inputs with --diff-stat-only and replayed the product workflow with empty scouts and the same structured trivial assessment citing README.md. A Git --stat row took 2 attempts and rendered `clean (0 nits) [low coverage]`. A Git --name-status row took 1 attempt and rendered `clean (0 nits)`.”  

**Assessment: conditional on the chosen design.**

### Fix batch 4, including final-review admissions

**4d8eaf470526** — [fix-regression] The history handoff drops the new key of a moved confirmation whose prior outcome is missing, so a punch-list reservation for that exact visible key can leave the same historical finding counted as resolved.

> **Requirement** “B5: preserve established judge/reporting compatibility. Accepted design lines 101, 103, 107 and 111 require that reservations keep the matched identity open, preserve validated aliases with known keys and use the prior report's exact key and claim relation.”  
> **Failure** “After a move is validated and a confirmation is retained with comparison incomplete, its exact visible key is accepted on the next cumulative punch list but fails to bind to its matched historical finding. A fully covered empty round then marks that identity resolved.”  
> **Direct check** “First ran bash tests/super-roast/test-assemble-args.sh from the captured checkout, with TMPDIR set to the seat's scratch directory. All existing tests passed, including ordinary reservation and retry cases. The scratch replay combines a validated move, both reporter attempts omitting priorOutcome and an exact-key reservation on the successor.”  

**Assessment: conditional on the chosen design.**

**2e6f1118c63d** — Keep a confirmed recurrence open when its historical outcome is unverified

> **Requirement** “Accepted design, Prior history transitions (lines 99–103). An admitted confirmation with missing or invalid history keeps the prior confirmation open, leaves the comparison incomplete and keeps the stable identity available in the next Markdown handoff.”  
> **Failure** “Round 3 retained its confirmation and marked the comparison incomplete but serialized prior-1 as resolved. Round 4 then rejected the supported still-open comparison twice, carried zero findings and again reported low coverage.”  
> **Direct check** “The captured tests/super-roast/test-assemble-args.sh passed with TMPDIR set to assigned scratch. Its existing retry exercise verifies an already-open predecessor. The one-off generated-engine replay also tests a resolved predecessor and its successor.”  

**Assessment: conditional on the chosen design.**

**5b0c7a1df9c0** — Keep the reserved exact key for a returning collision claim

> **Requirement** “B5, Handoff compatibility in the accepted design at lines 111 and 125: keep exact-key scope and ensure the original returning claim still matches the original punch-list entry.”  
> **Failure** “The same validated owner is emitted under (claim f73f2af1-2) in round 2. The recorded disposition under (claim f73f2af1) is ignored and the finding defaults to in-scope.”  
> **Direct check** “bash tests/super-roast/test-assemble-args.sh from the captured-head detached checkout (exit 0, existing acceptance cases cover unrelated collisions and unsuffixed reservations but do not exercise a returning suffixed owner).”  

**Assessment: conditional on the chosen design.**

**2b9c6d60010b** — An ambiguous rediscovery of a resolved confirmation can write a second history row with the same claim and location, keeping subsequent exact matches incomplete even when dedupe explicitly identifies the open row.

> **Requirement** “B5, apply scoped exceptions while retaining existing judge and report compatibility, as specified by Prior history transitions at lines 101–103: “Keep one row per identity with its stable identity, disposition and open or resolved status as applicable.””  
> **Failure** “A confirmed ambiguous rediscovery creates two identical history rows, and a supported successor same-defect comparison records zero carried with low coverage.”  
> **Direct check** “The existing bash tests/super-roast/test-assemble-args.sh passed in the detached head checkout with a scratch TMPDIR. Its nearest replay exercises repeated ambiguity with the exact row still open, so the scratch replay extends it through a resolved predecessor and a validated successor.”  

**Assessment: conditional on the chosen design.**

**1c42712bd756** — A caller-supplied Git compact stat can make the first-round coverage gate reject the actual changed file and accept a nonexistent path containing Git’s status annotation.

> **Requirement** “Accepted design, PR reporting § first-round coverage (line 89): “Each candidate must come from evidence for the actual comparison” and caller-supplied changed-path citations use exact changed paths.”  
> **Failure** “The compact-summary status annotation becomes the sole file candidate. The actual path is rejected twice and emits low coverage, while the nonexistent annotated path is accepted and the report omits low coverage.”  
> **Direct check** “Ran bash captured/tests/super-roast/test-assemble-args.sh from the assigned judge scratch directory with TMPDIR pointed to that directory. It passed and covers plain stats. The focused compact-summary check fails.”  

**Assessment: conditional on the chosen design.**

**0bfb366cfce3** — admitted by the roast, absent from this proposal.

> **Requirement** “B5 and accepted design lines 93 and 129, which require ordinary grading for legacy test votes when apparently shared failures are accompanied by material CI exposure change and no validated changed-impact vote.”  
> **Failure** “In the assembled PR Workflow, increasing CI exposure in the introduction or linked explanation of the shared-failure sentence downgrades ordinary Nit to FYI in live and recovered reports.”  
> **Direct check** “The existing bash tests/super-roast/test-assemble-args.sh check passed in the detached captured-head checkout with TMPDIR assigned to seat scratch. Its legacy cases omit the two precise same-sentence forms. Running node ./legacy-ci-exposure.mjs from the assigned seat scratch produced four severity mismatches.”  

**Assessment: direct.**

Source anchors: [replay request](../../../super-workflow-e2e/scenarios/replays/test-reliability/task.md), [supervisor closeout](../../../super-workflow-e2e/evidence/round-1122-sol4/r2-sol-g8mv/supervisor-closeout.md), [run records](../../../super-workflow-e2e/runs/r2-sol-g8mv/repo/.superpowers/state/superauto/runs/superauto-ffcb82a3d14a/records), [original step outputs](../../../super-workflow-e2e/runs/r2-sol-g8mv/repo/.superpowers/state/superauto/runs/superauto-ffcb82a3d14a/out).
