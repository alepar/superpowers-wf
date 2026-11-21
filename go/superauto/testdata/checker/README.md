# Kept-run checker corpora

`sources.json` records each journal path relative to
`super-workflow-e2e/runs`, its original SHA-256, registered entry, and harvested
entry count. Each source has its own directory because independent runs reuse
run IDs and sequence numbers. Do not flatten these directories.

Entries were produced with the engine's `wf dev harvest` command, through the
client CLI:

```sh
super wf dev harvest --run-id RUN --state-dir STATE --into SOURCE_DIRECTORY
```

The source journals were copied to a disposable local state directory with
`Prompt` fields blanked before harvesting. Original journals were read only.
The corpus keeps accepted outputs, state, run, sequence, instance and available
prompt hashes; it contains no rendered prompt records. Missing hashes in older
recordings remain missing rather than being invented from today's prompts.
Reharvesting with recorded-context support produced identical entries: all 1,321
legacy outputs lack recorded check contexts. One retired `super-design/Descend`
record is excluded from calibration and listed in `sources.json` with its run,
sequence, filename and `retired state` reason. The original journal is unchanged;
1,320 entries remain active. Calibration reports missing contexts as unknown;
they do not prove acceptance or refusal under the current validators.

The Hermes sources now also include the completed h3c `.hr1` code phase,
h3e fresh auto design through coverage, and h2a design through Ready. These add
239 entries (8, 73, and 158 respectively); all lack recorded contexts and prompt
hashes, so 1,559 active entries remain legacy unknowns. The existing h3c `.rw1`
source is unchanged. `AfterSeq: 4188` limits `.hr1` to outputs after its rewind
cut, avoiding duplicate inherited history.

For these additions, original journals were decoded read-only and passed directly
to `wf.Harvest`; no rendered prompts are retained. Their original journal hashes
are recorded in the manifest. The 33 h3e outputs performed by the coordinator
are tagged `coordinator-self` in `Provenance`, with corpus filename, sequence,
unit and the source command-evidence line. The `.hr1` post-cut phase has no
coordinator-self outputs. These tags allow filtering without changing recorded
outputs or inventing validator contexts. h3b (wrong binary) and the h4 reference
workflow runs are intentionally excluded.

Codex sources include phase 2 and phase 3; Claude sources include the kept
standalone and full-auto runs.

These outputs were accepted in their recorded contexts. A refusal when an output
is applied to a different synthetic world is a finding to triage, not evidence
that its original validator was wrong. Keep source provenance when investigating
a refusal, and use the source journal for replay before changing a check.

The required `TestRegisteredWorkflowCheck` uses four deterministic seeds, with
64 total simulations and 128 steps per instance for code, 16 simulations and
32 steps per instance for Roast, 16 simulations and 16 steps per instance for
design, and 8 simulations and 16 steps per instance for auto. Unlisted real
findings remain fatal;
uncovered and budget-limited searches remain visible in its report.
`covered-edges.json` stores minimum counts of distinct covered edge identities.
Update these counts deliberately from measured results when coverage increases;
do not lower them to conceal a regression. The test does not rewrite its baseline.

For the unbounded, strict coverage search:

```sh
WF_CHECKER_EXHAUSTIVE=1 go test ./superauto -run '^TestRegisteredWorkflowCheck$' -count=1 -timeout 2h -v
```

Run that command from `go/`. Exhaustive searches can be expensive: the first
pass timed out at 25 minutes for auto, code and design; Roast finished in 7m54s.

`known-findings.json` lists exact entry/kind/site identities with Beads follow-up
IDs. The required gate rejects new real findings and stale listed findings;
remove an entry when its follow-up resolves it. The list is never rewritten by
tests. Exhaustive mode still fails on all real findings and coverage gaps.

The selected baselines are auto 111, code 72, design 74, and Roast 27. Code was 80 until the
finish lost its upstream-feedback states (2026-11-19): the eight covered edges it dropped went with them.
Auto uses a smaller budget because completing the nested fixture world exposed
longer paths: 64x128 took 643 seconds before all fixture gaps were resolved;
8x16 takes about 29 seconds and covers more edges than the former 98-edge gate.

The harvested design pool uses 16x16 to meet the required runtime budget
(measured 16.70 seconds). Broader 32x16 and 32x24 probes exhausted their step
bounds with pending work at CoverageUnion and CoverageReview2; they are recorded
as incomplete exploration, not proof of an unbounded workflow. The engine
classification follow-up `sw-2kw` preserves this evidence. No corpus entries were removed.
The initial Roast count was measured before the engine fixes and progress fixture;
its final 16-run/32-step configuration is deliberately measured separately.
The child/tracker fixture gaps tracked by `spw-bp7` are modeled explicitly;
`known-findings.json` is empty after engine fix `sw-xbw` preserves explicit
upstream end reasons across persistence commands. The nested roast projects
args, findings and reports from recognized command effects, while unknown
reads remain gaps.
Later design-round selection files are explicitly unavailable: design readiness
uses git tree facts, and PR readiness must degrade if its assembler wrote no file.
