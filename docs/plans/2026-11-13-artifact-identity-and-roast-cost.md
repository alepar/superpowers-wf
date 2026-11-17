# Fix plan: an artifact's path is its identity; roast cost scales with what is new (items 23, 24, 25, 86) (2026-11-13)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- wf-impl's sw-2ku run defects (2026-11-11). Item 23: the amendment roast overwrote the
  design-roast report at the same path. Also:
  - sibling roast reporters shared one scratchpad `packets.json`;
  - CoverageReview path collisions;
  - the Step1 step-back file was never written;
- item 24: the ReportSweep receipt was truncated at its head;
- item 25: an amend roast ran about 90 judge seats for 41 findings, and code roast 2 ran 15 scouts
  and 18 judges;
- item 86 (wf-quick vrr): 88 judge seats against a 20-agent harness cap, where batching seats made
  queued units expire.

Repos:
- engine: A, C2 and D;
- client: B, C1 and the audit.

Bases: whatever main holds. It builds on:
- the bootstrap and report plan's B6 (literal allocated paths: a slug plus a hash);
- the findings contract (I5 known findings, II2 delta amend roast, IV per-unit scratch).

Merge policy and review scope: as in AGENTS.md. The no-cap ruling stands, and D applies it.

## Principle

Today a definition writes each artifact's path by hand (`wf.NewArtifact(producer, name,
"{slug}-roast-{mode}-{round}.md")`). It keys the path by whatever params its author thought of.
The amend roast and the design roast share `mode=design, round=1`, so one overwrites the other. Two
reporters share a scratch name. A coverage reviewer's `%d` collides across rounds of different
loops.

These are one defect: **a path that is not derived from the producing instance's identity.** The
engine knows that identity (the qualified instance id plus the attempt), so it should allocate the
path. A definition names the artifact and never composes its path.

## A. The engine allocates artifact paths (engine)

A1. **The path is the identity.**
- `wf.NewArtifact(producer, name)` takes no path template. The engine renders
  `{records}/artifacts/<qualified-instance-slug>/<name>`, using B6's filesystem-safe slug plus a
  hash of the full qualified id.
- `Code#1/Round[x.5]/Review` and `Redesign#2/AmendRoast/...` can't meet, by construction.
- Attempts overwrite their own instance's artifact. That's correct: the last accepted attempt is
  the artifact.
- `ArtifactPath(a)` gives consumers the rendered path. Consumers bind it, never re-derive it.

A2. **The producer is handed its paths, and done checks them.**
- Every agent instruction lists the allocated output path of each artifact its state declares.
- `done` refuses (29.1, so the fix happens in place) when a declared artifact is missing.
- An artifact that is "never written" (the Step1 file) can then no longer go unnoticed. The
  producer is told where to write it, and the engine checks.

A3. **One writer per path.**
- The engine journals each rendered artifact path with its owning instance.
- A write or allocation that would give a second instance the same path is an engine error. It's
  caught by the replay harness, and at runtime it's refused, never silently overwritten.
- A definition lint rejects any remaining literal or hand-templated artifact path.

A4. **Human-facing names are published, not allocated.**
- Reports a human opens by name (`<slug>-roast-design-r1.md` in the run dir, the coverage rounds)
  are a **published copy**. Finish's report step, or the phase that owns the copy, writes it from
  the allocated artifact.
- run.md indexes each copy by its full identity. Two roasts of one mode get two names: the amend
  roast's is `-amend-<cycle>-r<round>`.
- A published name that would collide is a refusal with both owners named.

Tests:
- an amend roast and a design roast in one run leave two reports, both indexed;
- a definition with a hand-templated artifact path fails lint;
- a missing declared artifact at done is refused and fixed in place;
- two instances can't be allocated the same path.

## B. Client migration and audit

- Move every `wf.NewArtifact` in go/superauto to the template-free form:
  - roast reports and findings (`contracts.go` `RoastReportPath`/`RoastReportJSONPath`,
    `roast.go:1495-1496`);
  - coverage review, canon and findings (`design.go:95-97`);
  - step-back (`design.go:759`);
  - the snapshot and fix-loop records.
- Script effects that write an artifact (`roast-write-report`, `roast-write-findings`) take the
  bound allocated path as their argument, not a template.
- **Scratch.** Sibling reporters' `packets.json` is a scratch file, not an artifact. It moves under
  the per-unit scratch dir (findings contract IV). The audit lists every fixed scratch name in
  prompts and scripts, and each one moves.
- Keep resume compatibility: existing journals keep their recorded paths (as B6 does).

## C. Receipts keep what matters (item 24)

C1. **Client.** Every captured command output (receipts, sweep, merge check, effect results) keeps
the **tail**, where failures print, and it marks the cut: `... <N bytes elided> ...`.
`shell/detached.go` already keeps the tail. Make the ReportSweep receipt and every other capture
site do the same.

C2. **Engine.** The full output goes to an allocated artifact (A1), and the receipt carries its
path. A truncated receipt is a view, never the evidence.

Test: a failing suite whose failure prints at the end is visible in the receipt and in the report.

## D. Roast cost scales with what is new, and the harness owns the cap (items 25, 86)

D1. **Most of 25 is fixed upstream; measure first.**
- Findings contract I5 drops groups already known to the ledger before judging.
- II2 makes the amend roast review the delta.
- Once both land, e2e reports the judge seats per round on the same fixture (from metrics), before
  anything else changes.

D2. **The panel matches the claimed severity.** This is a roast-owned change, and super-roast keeps
severity:
- Blocking or Should-fix groups get the full judge panel.
- Minor or Nit groups get one judge seat. The findings contract I1 already says these are counted,
  not tracked, so a full panel buys nothing.
- A Minor judge that sees Blocking-level evidence escalates the group to a full panel.
- There is no fixed judges-per-round number. A budget that drops groups would drop findings, and
  the findings contract forbids that.

D3. **The harness's cap is the harness's (86, the no-cap ruling).**
- The fan-out hands out only what the coordinator will spawn now. `wf next <n>` with the
  coordinator's own cap for this fan-out, asked each time the fan-out starts or restarts, as the
  ruling says.
- Units not handed out wait unhanded and never expire. Only handed-out, unclaimed units are subject
  to the hand-out window.
- The bootstrap tells the coordinator, for any fan-out larger than its cap, to pass its cap as `n`
  and call `next` again as children finish. Never batch several seats into one agent: a batched
  seat breaks judge independence, and its queued siblings expire.
- No engine-side number is added.

Tests:
- a 40-seat fan-out driven with `n=20` loses no unit to expiry;
- a Minor group gets one seat;
- a Minor seat that reports Blocking evidence widens to the full panel.

## Order and size

The order is A, B, C, D.
- A and B are one change, and the bulk of it: engine allocation plus the client migration. About
  one session.
- C is small.
- D1 is measurement. D2 is a small roast change, and D3 is bootstrap text plus a test.

Total: about 1.5 sessions.

## Done means

- `go test ./...` is green in both repos, along with the replay harness.
- No definition composes an artifact path (lint).
- An e2e phase 2 run with a redesign keeps every roast report, and run.md indexes each one.
- A failing sweep shows its failure in the report.
- e2e reports the judge seats per round before and after D2, and a fan-out larger than the cap
  completes with no expiries. Main or e2e confirms.

## E. Two judges first, the third only as a tiebreaker (user ruling, 2026-11-16, vision pane)

"three judge panels run two judges first: ground and reproduce. if they agree, the third judge
doesnt run. only if they disagree, refute is used as a tiebreaker. and reproduce focuses on
building a one off test / main method that exposes the issue; while ground focuses on
reading/looking up relevant code/documentation and reasoning through that."

E1. **Two seats, then maybe one.** For a group that gets a full panel (D2: Blocking or
Should-fix), `ground` and `reproduce` run first, in parallel and in fresh contexts. A Compute
compares their rows. If they agree, the group is settled and `refute` never runs. If they
disagree, `refute` runs as the tiebreaker and the majority of three decides, as today.

E2. **What agreement means.** Both return the same verdict from the closed set (confirmed or
rejected) and their severities fall on the same side of the must-fix line. Anything else is a
disagreement, including a seat that returns `inconclusive` (for example a reproduce seat that
could not build its case). A seat that dies or is given up on counts as a disagreement too, so a
lost seat never settles a group by default.

E3. **The two seats do different work.**
- `ground` reads: the code and documentation the finding touches, callers and tests, the spec.
  It reasons from what is written and cites file and line for each step. It runs nothing.
- `reproduce` builds: a one-off test or a small main that exposes the issue, in the seat's scratch
  directory, never in the tree under review. Its evidence is the command it ran and the output.
  It returns `confirmed` only with a failing run it can show, `rejected` when a fair attempt
  passes, and `inconclusive` when it could not construct a case.
- In design mode there is no code to run: `reproduce` builds a concrete worked scenario against
  the spec text (inputs, the steps the design prescribes, the wrong outcome) and the same rules
  apply. (This line is the vision tab's addition; the ruling spoke of code.)
- `refute` is unchanged: it argues the finding is wrong, given both earlier rows.

E4. **Below Should-fix nothing changes.** Nit groups stay unjudged and counted, as today (the roast schema has no Minor). An earlier draft of this line gave them a `ground` seat; that would have nearly doubled the judge seats on the measured PR range and is withdrawn.

E5. **Measure before and after.** From the harvested judge outputs of the kept runs, with no
model run: how often `ground` and `reproduce` agreed, by mode and severity, and so how many
`refute` seats the rule would have saved. After it lands, e2e-flash repeats the standalone PR
roast on the same range and reports seats, cost and whether any verdict changed.

Tests: agreement skips refute; a split runs it and the majority holds; an inconclusive or dead
seat forces it; a reproduce row marked confirmed with no command and output is refused. The panel
states carry accepting and refusing examples and pass `wf check`.
