# Scope repeat roasts to fixes made in the cycle

Draft for cross-review · sw-b0v8 · fork base `acdb4e7e`

## Policy

The initial design roast and code rounds R1 and R2 use their full scout rosters.
A landed ordinary R1 fix can authorize R2 when collection succeeds and the
existing continuation guards hold. Starting with the R2 result, only a confirmed
finding with provenance `regression` or `introduced-or-modified-this-cycle` can
authorize the next ordinary code roast. The existing depth schedule still bounds
the qualifying chain. An applied redesign carries that previously earned
authorization forward. An amend cycle gets one scoped roast from the outset and
one focused verification.

An `earlier` finding concerns behavior that predates the cycle's fixes. Moving,
renaming, or reformatting a mechanism preserves its provenance when its behavior is
unchanged. An earlier Should-fix enters the current fix batch if it has yet to receive
its attempt. Ordinary task review checks the fix. An earlier Blocking receives one
fix attempt and, if it lands, one verification of the named claim against the
cycle's cumulative fix diff. An earlier-only batch ends the loop after these steps. Nits follow the existing
report or deferral path. A tried, unlanded Should-fix is a limitation.

The sw-b0v8 evidence records 4, 9, and 7 new R6 amend confirmations under
full-spec review. The r10-terra snapshot records 6, 1, and 1 at journal terminals
3708, 5109, and 5944, with zero repeats or fix regressions. The R2
Windows signal call was unchanged from the first reviewed head. R3 moved the old
asynchronous signal test into a Unix file and preserved its one-frame timing assumption.
The workflow routes on the recorded judgment. Both examples belong to `earlier`
even though the R3 assertion appears as a new line. Extend the step-back prompt
to ask for the specific fix commit whenever it says a fix introduced a defect.

## Shared round contract

**Evidence.** The caller freezes the reviewed head, the cycle's settled starting SHA,
the landed fix commits since that SHA, and the previous report. A code cycle starts
at the baseline roast's captured reviewed head. Take the pre-redesign head
and the actual amendment commit from the applied redesign. Together they form
the new cycle's first accepted change range. A forced step-back
keeps the current baseline. Roast numbers stay monotone and redesign preserves
the preceding round's authorization. A successor's first code roast starts its own baseline
and retains the carried report numbering. A post-redesign code roast uses only that
authorization, counts as a later round, and keeps the standard PR scout roster.
An amend cycle starts at its first `lastGood`.
The amend roast sees the diff from that SHA to the committed amendment, the touched
sections keyed by spec path and heading, and the previous report when present.
With `skipPlanRoast`, record the missing prior as a review gap and run the same
scoped roast over the available diff. A dispatched scoped roast spends its slot
and advances the report counter even without a prior. A no-op spends no roast slot.
Extend
`AmendDelta` to retain the diff and map every changed spec separately, including
nested specs. A repo-relative file-and-line claim uses the changed lines in that
file's landed diff. The scout brief carries this scope. A no-op skips the roast, and an
unreadable or unmappable diff takes the existing degraded stop-forward route.
Code review retains its existing PR range and gets the separate cycle evidence.

**Attestation.** Only scoped `AmendRoast` and code-loop `RoastCode` from R2 onward
opt in. Standalone and baseline code and design roasts skip the judge and
its coverage accounting. Code R2 gathers provenance after the full panel.
For an opted-in round, one judge receives confirmed findings after panel and identity
checks, keyed by panel group, with their evidence and frozen Git context. For each it
records the enum and a short evidence reference.
A `regression` names the fix commit and the behavior that returned.
`introduced-or-modified-this-cycle` names the commit and describes the changed
mechanism. `earlier` cites blame, the older commit, or the before/after comparison
that establishes unchanged behavior. Validation checks enum, identity, uniqueness and
evidence presence. The workflow trusts the judgment about behavior. Keep valid rows
from a partial result. Missing rows and a lost judge leave provenance unknown with
a review gap. Unknown rows grant no ordinary roast. The frozen batch includes
never-attempted unknown Should-fixes and Blockings at their original severity,
including in a mixed round. An unknown Blocking gets the same focused verification
as an earlier Blocking if its fix lands. Severe unjudged candidates remain pending. If an opted-in child returns no
round roster or captured evidence, the code parent records the gap and closes
the ordinary route-back.

**Identity and settlement.** The round publishes its current canonical finding IDs
and provenance at `RoastLedgerMerge`, using the existing identity allocator to map
panel groups to ledger IDs. Keep this data on the round's confirmation record with
the cycle and reviewed head. The caller reads that record, because
`RoastResult.Disposition.Confirmed` accumulates claims across rounds and can contain
old applied entries. The report renders the same attestations by panel group before
the merge records their canonical IDs. A reworded earlier finding keeps its recorded
attempt history. The commit, claim, and review evidence each refer to the same
ledger ID and recorded attempt.

**Focused verification.** Share a fork-local `FixVerification` child. Each caller
passes the full cumulative diff of accepted cycle fixes, then a frozen roster of
named attempted IDs with exact pre-fix and post-fix ranges and their original claims.
Use both regression and failure-mode lenses in that one dispatch. In code, the
cumulative diff consists of exact accepted task ranges. In amendment, it is the
patch from the first pre-amendment commit to the current committed amendment.
The focused reviewer checks amendment Should-fix claims directly. Code Should-fix
claims still use ordinary task review. The verifier returns one disposition and
evidence per named ID and can cite a regression in the cumulative scope for
handback. It grants no additional work or roast.

Persist the focused-verification obligation when selecting a Blocking fix.
Bind it to the finding ID, exact claim and attempt, and the landed tip captured
for verification. Every `Ledger.Settle` path, including mid-loop and finish,
requires a positive receipt for that tuple to apply the finding. That receipt
satisfies the post-claim judgment even when there is no later round mark. A later ordinary
`RoundMark`, even for a clean roast, cannot discharge the obligation. The recorded
tip stays fixed across unrelated head advances. An ordinary approving task review must identify the earlier or unknown Should-fix,
its attempt, and the exact accepted task head. A merge following a partial fix
without that approval leaves the claim unresolved. A later ordinary round mark
cannot supply the missing approval. The amend roast's scoped `RoundMark` contains the IDs its
regression scout attests it reviewed. `judgedAfter` honors only those IDs for that
mark. This restricts the amend landing callback for older claims and new ones.
Focused verification writes entry-level receipts and leaves the round marks alone.
Missing, unverified, or negative results retain the unresolved finding and its evidence. Use the existing
code limitation evidence. For an amendment, accept a completed amend attempt receipt
with its ID and outcome as evidence for a design Should-fix limitation. An offered
attempt or failed spawn proves no work ran.

## State and edge changes

Names in **bold** are new states. A single frozen batch drives selection,
attempt counting, recovery, and reporting.

| Site | States and edges |
|---|---|
| Shared roast inputs | `RoastPreFlight` binds the cycle evidence. `RoastAssembleArgs` and `RoastHandAssemble` carry it to `RoastRunFacts` and `RoastTriage`. For amend scope, `RoastCoreScouts` receives regression and failure-mode only. `RoastExtraLanes → RoastExtraScouts` gets an empty roster. Apply the preset for the normal and hand-assembled args. The scoped regression `RoastScoutRun` attests the reviewed fix IDs from its request. Both scout paths still pool at `RoastRawFindings`. |
| Shared roast outputs | Both `RoastIdentityJudges` joins go to **RoastProvenanceItems**. Caller opt-out and empty rosters go straight to `RoastRouteCoverage`. Only an opted-in, nonempty roster goes to **RoastProvenanceJudge**. Its success and exhausted, blocked, or unavailable edges converge at coverage, carrying the gap on failure. `RoastReporterInputs` and `RoastEnforce` retain findings on lost provenance. `RoastLedgerMerge → RoastVerdictRoute` publishes the evidence. The four existing roast terminals carry the committed round record, if available. |
| Code selection | `RoastCode` passes the pinned cycle evidence. Its four existing exits still reach `RoundArg`. Replace `RoundArg → ConvergedTest` with `RoundArg →` **CodeRoundWork**. Round 1 and mixed or qualifying later rounds go to `ConvergedTest`. A round with only earlier or unattributed work goes to `LedgerCheck` for its last fix batch, with no StepBack or redesign request. An unreadable report uses the existing degraded ledger exit. A valid roster with missing attestation still supplies its compulsory batch. A missing roster takes the closed degraded exit. If a later batch has named actionable IDs, `ConvergedTest → StepKeys` uses them even if the report says converged. The `ConvergedTest → RegressionItems` shortcut remains for initial and pinned legacy runs. Later batches use the ordinary fix path because `RegressionPass` bypasses post-fix settlement. |
| Code fixing | `ScopeFilter → PunchProject → PunchItems` includes compulsory earlier and unknown IDs in mixed rounds, alongside the existing granted Should-fix set. Already-attempted earlier or unknown IDs are excluded when building the actual punch items, even when another finding qualifies. `CapThrashTest → LedgerCheck` retains any compulsory one-time fix even at the ordinary roast cap, subject to the existing no-reentry conditions. The code instance of `LedgerCheck → LedgerFixerGated → CodeRouteBack → LedgerItems` uses the frozen last batch and skips forced step-back for earlier or unknown work in that last batch. `CodeFixWorkItems → CodeFixPropose → CodeFixCrossCheck` and `FileFixBeads → FixWire → FixGated → ReenterCode` take the same batch. Their existing unavailable, dispute, and task-review routes apply. A batch with only earlier or unknown work uses `CodeFixConflicts → CodeFixImpasse` on a conflict that would otherwise take `CodeConflictStepBack`. |
| Code after fixing | `ReportCollect → CodeLanded` retains the collection and stalled paths. Initial landing goes through **CodeRoastCycle** to `RoastCode`. This compute freezes the cycle the child receives and records whether the round needs provenance. Budget and outage relaunches record accepted task ranges in **CodeFixLandingHistory** before returning to `ReenterCode`. After R1, `CodeLanded` takes the edge into R2 only with an accepted nonempty ordinary fix range and successful collection. After a provenance-governed batch, `CodeLanded →` **CodeAfterFix** settles task-reviewed IDs. It routes to **CodeVerifyBlockingFixes** for a named landed Blocking, to `CodeRoastCycle` for a later qualifying grant, or to `LedgerCheck` to finish. Both verification exits return to **CodeAfterFix** with the receipt consumed. `AmendDesign → AmendRounds` keeps the redesign path. Any remaining compulsory code fixes go through `ScopeAgent` and join the same re-entry batch. With no compulsory code fixes, `AmendRounds` goes directly to `ReenterCode`. When ending, `LedgerCheck` applies the existing limitations and onward route through `Drift` with the batch closed. |
| Amend | `AmendItems → Started` uses the frozen retry batch. `SpecsCommitted → AmendClaims` records the attempt outcomes and commit. `AmendDelta → AmendRoast` takes the first committed delta once. The four exits still reach `AmendRoastSettled → LedgerCheck`, which freezes the follow-up from that round. Its `LedgerFixerGated → AmendRouteBack → AmendItems` route allows one fix pass, combining eligible and compulsory earlier or unknown IDs. On that pass `AmendDelta →` **AmendVerifyFixes** checks the landed IDs once. Both verification exits go to `LedgerCheck`, which settles or retains them and proceeds to `RedesignApplied`. No-op and exhausted fixes reach `LedgerCheck` with the batch consumed. The existing `AmendGiveUp → LedgerCheck` route after a route-back honors that bound. Existing stop-forward and report-listing recovery routes still apply. |
| Design caller | Keep `super-design/Amend → AmendRounds` on `RedesignApplied`. Replace `AmendRounds → DesignRoast` with `AmendRounds → LedgerCheck` and a closed batch. The design ledger's spent path keeps unresolved entries visible and proceeds to the existing graph pass. This removes the extra full roast after the child already used its amendment scope. |
| Shared verifier | Each verification caller enters **ReviewFixes** with immutable inputs. A valid disposition exits through **FixesReviewed**. Exhausted, unavailable, or blocked review exits through **FixesUnverified** for the caller's ledger settlement and handback. The request identifies the site and cycle. The receipt key identifies the finding, claim, attempt, and tip. |

The amendment's first roast and one verification slot have separate replayed counters.
Both callers count the dispatched amendment roast once, including a reportless
result. A no-op spends zero rounds. Keep the last available prior report. Focused verification uses a
separate receipt and spends no ordinary roast number. An earlier-only
Should-fix uses ordinary review and emits no additional roast report. A mixed code
batch can verify its earlier Blocking fixes and still use a next round already
authorized by an independent qualifying finding. The verification receipt cannot
create that authorization. A frozen compulsory batch can use its one attempt
after the ordinary cap and before grace selection. Once consumed, the ledger exit
settles or hands back the batch instead of reopening it through grace or generic
work selection. Existing dispute adjudication can settle a named attempt and
cannot grant a roast. Preserve collection-gap, unavailable input, budget and
tracker failure handling. A blocked attempt remains visible with its existing cause.
A named Blocking retains its status until verification succeeds.

On every terminal collection outcome after code fixing, inspect landing evidence by
ID before applying the child-wide disposition. A landed Blocking obligation gets
its focused verification even when a sibling stalls or blocks. After verification,
restore the collection outcome. A stalled, blocked, or gap disposition grants no
ordinary roast.

## Review and landing

Write route regressions first. Replay the R10 R2 unchanged call and R3 moved test as
`earlier` attestations. Assert the one task and its ordinary review, zero next roasts,
and limitation on a tried, unlanded fix. Assert that a nonconverged R1 with a landed
ordinary fix reaches R2 and that R2 needs provenance to reach R3. Assert that a
positive focused receipt settles only its matching Blocking. In a mixed batch,
let focused Blocking verification fail and then run a clean roast for an independent
qualifying finding. The earlier Blocking stays unresolved at mid-loop and finish.
Also exercise a mixed partial landing where the other task stalls. Verify the
landed Blocking once and preserve the stall after verification. Replay settlement
without a post-claim round mark and assert that matching receipts apply the
finding and mismatched receipts leave it open.
Replay r7-terra PR rounds 2 through 4 to preserve qualifying fix regressions, and r10-terra's earlier-only PR reports to stop after the current batch. Cover a partial or lost provenance result alongside a qualifying ID. Assert that
unknown Should-fixes enter the same batch, and unknown Blockings keep severity and
the receipt requirement. Cover collection failure and resume at both batch
edges. In the amend replay assert the supplied diff, touched sections and
prior, the two-lens roster with zero extras, one possible verification, and that entries
outside its request cannot settle. Assert the parent reaches the ledger exit after
an applied amendment. Exercise the round-zero amend entry after `skipPlanRoast`.
It records the missing prior, spends the dispatched scoped slot, and uses the
restricted roster. Assert that standalone and baseline full roasts with confirmed
findings dispatch no provenance judge.

Implementation changes the fork's graph, typed contracts and referenced prompt and
assembly assets. Expect `superauto`, `superdesign` (which embeds redesign), `superroast`, and `supercode` definition hashes to move. Check all registrations
with the inventory guard. Regenerate inventories after the implementation and run
registered workflow, replay and eval checks. Land between counted streaks. Keep
active runs on matching pinned executables and assets through resume. New runs
start on the new definition. The design completed two cross-reviews. The
implementation has its own two review rounds.
