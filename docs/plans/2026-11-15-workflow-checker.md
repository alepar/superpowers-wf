# Plan: the workflow checker - five layers on what we already have (2026-11-15)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence: super-workflow `docs/research/workflow-checker/REPORT.md` (deep mode, 79 sources, four
dossiers), and this week's runs. User ruling (2026-11-15, vision pane): "layers lgtm", with two
conditions: it must fit what exists today (the fuzz driver and the rest), and once built it is
applied to the current work.

Repos: engine (all layers), client (corpora, examples, CI wiring).

## Principle

One command, `wf check <definition>`, runs every layer that needs no model and is part of
`go test` for each definition. One more, `wf dev fanout`, spends model tokens. Nothing here is a
new framework: each layer extends a piece that is already landed or in review.

| Layer | Built today | This plan adds |
|---|---|---|
| 1 Soundness | `Def.Lint`: no stop without a gate, every refusal repairable, every cycle bounded; `LintExec` | dead states; the shortest path to each violation in the message |
| 2 Simulation | wftest Sim; the randomized driver with known-good corpora, fixture-gap, coverage assertion | a liveness phase; outcome-class switches per seed; per-edge reachability; corpora harvested from journals |
| 3 Check calibration | nothing | examples on every check; `Calibrate` |
| 4 Recordings | `dev replay` (passes, does not pass, inconclusive); `resume --adopt` | prompt hash on every recorded result; prompts and scripts in the definition hash (converge E5.1) |
| 5 State-fork fan-out | `dev rewind`, adopt | relocatable runs (E5.2); world snapshots; `dev fanout` |

## 1. Soundness (engine lint; small)

- A state no path reaches from the entry is an error.
- Each violation prints the shortest path from the entry to it, as state names and edge labels.

## 2. Simulation (engine wftest, client corpora)

2a. **Liveness phase.** Each seed runs in two phases. Phase one is today's: mixed known-good and
random results, failures and unavailable effects. Phase two starts at a random step: from there
every agent state returns a known-good result and every effect succeeds, and the run must reach
success or a human gate within a step bound (default: three times the longest good path). A run
that does not is a failure with the seed and the minimal script. A refusal with no repair route
and a loop with no measure both fail here.

2b. **Outcome-class switches.** Per seed, each (state, outcome class) pair is on or off with
probability one half: this agent always refuses, that effect is always unavailable. The switches
are printed with a failing seed.

2c. **Per-edge reachability.** The coverage assertion becomes one "sometimes" per edge. Across the
suite's seeds every edge is taken at least once, or it is listed as never reached. An edge marked
`unreachable-by-design` with a reason is exempt, and lint counts those.

2d. **Harvest.** `wf dev harvest <run> --into <corpus dir>` writes each accepted agent result of a
kept run as a corpus entry for its state (with the prompt hash of layer 4). Hand-built corpus
entries stop being the normal path.

## 3. Check calibration (engine wftest, client examples; new)

3a. **Every check carries examples.** A check or validator declares at least one result it must
accept and one it must refuse, with the refusal it should print (`check.Accepts(...)`,
`check.Refuses(..., "missing row g2")`). A check with no examples is a lint error. The refusing
example is the statement of what the check is for.

3b. **`Calibrate`.** For each agent state it runs the state's decode and checks over:
- every corpus entry for that state: all must be accepted. A refused known-good result is a defect
  in the check, reported with the refusal text. (Rung 4b's two validators fail here.)
- structure-preserving rewrites of each entry (key order, row order, whitespace, equivalent ids):
  all must be accepted;
- each declared refusing example, and one-field mutations of each entry (drop a required row,
  empty a required field, a value outside its enum): the declared ones must be refused; a mutation
  that is accepted is listed as "not checked", for the author to decide.
Since a check may refuse only on typed fields and engine-run commands (the rule after rung 4b),
rewrites and mutations are over typed fields and need no model.

## 4. Recordings keyed by prompt hash (engine)

- The journal's prompt-fetch record carries the hash of the rendered prompt body; a result
  inherits it. Corpus entries carry it too.
- `dev replay` and `Calibrate` mark a recorded result `stale` when the new definition renders a
  different prompt for that unit. Stale results are still fed, and the report counts them, so a
  prompt change shows exactly which recordings it invalidates.
- Converge E5.1 (prompts and scripts loaded by the binary and covered by the definition hash) is
  the other half and is already queued.
- Replay never passes or fails a run on "same path as recorded". It reports divergence.

## 5. State-fork fan-out (engine, e2e)

5a. **Prerequisites.** Relocatable runs (converge E5.2). **World snapshots:** at each transition
whose effects changed the world, the engine records a snapshot reference: the commit of each run
worktree (committing work-in-progress to a snapshot ref, never the run branch) and a copy of the
tracker's files. `dev rewind` restores from them, which also lifts today's "refused past a tracker
write" limit for runs that have snapshots.

5b. **`wf dev fanout <golden run> --out <dir> [--states distinct|all|<list>]`.** For each chosen
state instance it forks the run at the point that unit was offered, into its own directory with
the world restored, and adopts the current definition. Each fork is driven by a real coordinator
and child for that one unit, then stopped (`next --until-unit <name>`). All forks run in parallel
up to the harness's limit. Per fork it records: done, refused (with the texts), ended without
done, stalled; time; tokens; and the same for the coordinator (calls made, child verbs attempted).

5c. **Reading it.** The output is a table of states with their outcome. It is a defect detector:
a state that refuses, stalls or is misread is a finding. It is not an estimate that the workflow
passes, and the report says so at the top. A full run remains the acceptance test.

5d. **Seeds.** Default `distinct`: one fork per distinct state of the golden run, the latest
instance of each. e2e runs it on Hermes with DeepSeek flash from a clean home.

## Applying it to the current work

In this order, as each piece lands:
1. **Reference workflow** (`examples/feature`): examples on its checks, `wf check` green, harvest
   from the kept rung 4 runs, then the three-goal flash rerun. It is the first user of every layer.
2. **super-auto and its parts:** harvest corpora from the kept runs (the rewound Hermes run that
   reached Finish, the Codex phase 2 run, the Claude runs); add examples to every check; `wf check`
   in the client's `go test`. Expect a first batch of findings; triage them into the existing
   plans, do not start a new one per finding.
3. **From then on:** a definition change lands only with `wf check` green. A run defect is first
   reproduced by `dev replay`, fixed, then confirmed by replay and, for model-behaviour defects, by
   a fan-out of the affected states. A full flash run is the smoke test for a landing, and strong
   model runs come after it. The rule for fixes in the converge plan stands.
4. **New workflows:** the tutorial's loop becomes lint, simulate, calibrate, one golden run on a
   cheap model, fan out, then a strong-model run.

## Order, owners and size

### Client application triage (2026-11-15, spw-37f)

The initial four-entry assessment reports 252 `check-examples` findings across
28 distinct check names and no other structural lint kinds. This is a real
definition-contract gap. Lint stops the checker before calibration and simulation;
the assessment's passing test status is not a green checker result.

Independent calibration of the existing scenario corpora reports 39 fixture gaps
(states not reached), ten known-good refusals including parser variants, and no
check panics. These are hand-built `Valid` maps and synthetic worlds in
`fuzz_subdefs_test.go`, not outputs harvested from recorded runs. There is no
source journal for these samples. The refusals reduce to five state/context sites:

| Kind | Site | Disposition |
| --- | --- | --- |
| Corpus/context mismatch | RoastTriage: design domain in PR-mode args | Keep the validator; supply the corresponding recorded context. |
| Corpus/context mismatch | RoastDedupe: empty groups with one raw finding | Keep the validator; pair the answer with its raw pool. |
| Synthetic fault injection | LocalPromoteGateRepair: outside-tree parent `e1` | `gateVariant` injects a broken `e1` tree even into the local-design world; separate hostile world reads from calibration. |
| Synthetic fault injection | CoverageApply and PromoGateRepair: no producer for `ColorDetector` | `gateVariant` randomly injects a consumer without its producer; a correct validator refuses it. Separate hostile world reads from calibration. |
| Fixture coverage | 39 unreached-state reports | Add recorded worlds and targeted paths; do not mark these unreachable by design. |
| Checker API gap | Checks reading prior agent outputs or computed state | Resolved with scoped `ExampleOutputOf` and `ExampleComputedOf` contracts; no validator changes. |

All 28 distinct check names now carry accepting and refusing examples. The six
context-dependent checks (`review-head-is-implemented`, `fix-changes-something`,
`fix-completion-kind-matches-impl`, `graph-gate-scope`, `triage-lanes`, and
`groups-nonempty`) use the landed typed prior-output and computed-value seams.
Their examples pass at actual issued units, and registered check-example lint
passes. Validator bodies remain unchanged.

The client harvested 1,321 accepted outputs from 16 kept journals into
`go/superauto/testdata/checker`, with source-separated directories and original
journal SHA-256 values in `sources.json`. Reharvesting with recorded-context
support preserved every accepted output exactly. All 1,321 legacy entries lack
recorded contexts and prompt hashes; these remain unknown. Prompts were blanked
in disposable journal copies; kept sources were not modified. The two flash
recordings remain a follow-up when their owner reports completion.

`TestRegisteredWorkflowCheck` now invokes the full checker as a mandatory Go test
for all four registered entries, with `CalibrationConfig.Corpus` only. The engine
now propagates corpus outputs into simulation and evaluates recorded entries in
their own contexts. Legacy context-unknown reports cannot establish whether a
validator accepts or refuses the original work. One legacy design entry names
the retired `super-design/Descend` path.

The initial assessment factory had no parameters or world and reached no agents;
its coverage gaps were fixture failures. The replacement uses existing entry
fixture worlds and parameters, with fresh mutable state per simulation and
shared immutable assets. A separate regression test verifies every factory
reaches an agent. Review caught shared Roast records files; each probe now has
its own records directory. Full checker coverage findings are collected from
these configured factories, not the obsolete empty-world reports.

Runtime is also a checker finding. Even with four seeds and 128 steps, the
unbounded gate-prelude expansion can try 51,380 probes for super-auto, 6,720 for
super-code, and 9,600 for super-design before the other search phases. Seed count
alone does not bound this work. The required test must use a deterministic total
search budget, with every reported finding fatal and unexplored targets visible;
long searches belong behind an explicit opt-in. The engine budget seam has landed. The required test uses four deterministic seeds: 64 simulations/128 steps per
instance for auto/code/design, and 16 simulations/32 steps for Roast. It compares
`RealProblems` with exact entry/kind/site entries in
`testdata/checker/known-findings.json`, each linked to a Beads follow-up. New
findings and stale listed findings both fail. Minimum distinct-edge counts are
in `testdata/checker/covered-edges.json`: auto 98, code 56, design 63, Roast 27. `WF_CHECKER_EXHAUSTIVE=1` removes
the simulation budget and requires coverage too. Initial timings and edge counts:
auto 57.14s/25, code 55.32s/45, design 18.38s/21, roast 22.39s/38.
Full code review is clear after the Roast isolation correction;
contract/corpus/factory tests, existing Roast scenarios, vet and formatting pass.

The unbounded pass timed out at 25 minutes in gate-prelude search for auto, code
and design. Roast completed in 473.67s with 71 covered/38 uncovered edge rows and
344 combined findings: 257 unknown legacy contexts, three calibration reach
gaps, 34 unreached fault targets, three unreached agents, 38 uncovered edges,
and nine simulation findings. Trace diagnosis of those nine:

| Finding | Diagnosis and owner |
| --- | --- |
| Triage missing progress example | Client fixture gap. Added explicit no-extra-lanes/no-findings progress route; it reaches success in a dedicated liveness test. |
| Root, RunDir and AssembleArgs unnamed stalls (3) | Checker backward halt scan stopped at coordinator bookkeeping before the recorded named halt; fixed in engine 10e3d1f. |
| Reporter and SeatJudge loop bounds (2) | Global 128 actions exhausted across 20/23 spawned children, with 19 settled; traces continue advancing. Resolved in engine 10e3d1f: global bounds scale with spawned instances while per-instance bounds remain. |
| Refute to RoastSeatRefuted silent end | Real definition intent metadata gap: accepted REJECT routes to Stopped without Ends. Routed to client definition owner; validators unchanged. |
| RunDir and AssembleArgs manual-verification liveness (2) | Coordinator policy: uncertain-effect reconciliation is a legitimate human boundary; engine owner will accept it and retain an advisory suggesting an Uncertain route. Never automatically replay uncertain effects. |

The requested fixture gaps were repaired: explicit design/code progress answers,
carried-run reads, suite producer/receipt/current identity, known tracker trees,
local-cursor and final-review deferrals reads. The review-stamp fixture now tracks
actual final-review writes, including identical-content rewrites; a regression
checks stable reads and changed stamps after writes. One retired
`super-design/Descend` recording is excluded from calibration and documented in
the source manifest; the original journal is unchanged. There are 1,320 active
legacy corpus entries. Engine 10e3d1f treats unknown contexts as advisory and
unreached calibration states as coverage; observed refusals remain real findings.

The four exact retained findings are synthetic-world gaps, tracked by `spw-bp7`:

| Entry | Kind | Site | Missing fixture behavior |
| --- | --- | --- | --- |
| superauto | fixture-gap | finish/Menu | Nested roast arguments JSON. |
| superauto | fixture-gap | super-design/PromoReview | Tracker tree for a recorded epic. |
| supercode | fixture-gap | super-code/FinalRev | Tracker tree for E1. |
| superdesign | fixture-gap | super-design/GraphJudge | Nested child's git status. |

These are listed explicitly rather than masked by catch-all observations. The
known-findings gate fails when any listed site disappears, requiring its removal.
The pending flash corpora are tracked by `spw-coa`.

The corrected Roast progress path made 64-run searches too expensive: 347.13s
with 128 steps, and a five-minute timeout with 32 steps. The selected 16/32 gate
measured 7–10s, 27 covered edges and no real findings. Its final baseline is
measured against that explicit configuration; the earlier 38-edge exploratory
count used a different engine/progress configuration. Exhaustive mode remains
strict and opt-in. Focused final validation and whole-package validation after
rebasing onto the landed descent-fixture fix are recorded in the handoff.

1. Layer 3 (wf-sim-driver): about half a session. First, because it is new and it is the class
   that cost most recently.
2. Layer 2 additions (wf-sim-driver): half a session.
3. Layer 1 additions (wf-graph-soundness): small.
4. Layer 4 with E5.1 (wf-harness-resume): about one session with E5.
5. Layer 5 (wf-harness-resume for snapshots and fanout; e2e for the first runs): about one session
   after E5.2.
`wf check` is assembled as layers land; it starts as lint plus the driver.

## Done means

- `wf check` runs layers 1-4 on `examples/feature` and on each super-* entry in the client's
  `go test`, green, with every check carrying examples and every edge reached or marked.
- Calibrate, run against the rung 4b definition, reports both validators that refused correct
  work; the liveness phase, run with the gate repair route removed, fails.
- A fan-out of the rewound Hermes run's distinct states completes on flash in parallel, and its
  table matches what the full run showed for the states it covers. e2e reports its cost.

## After fan-out campaign 1 (2026-11-16, e2e evidence/workflow-checker/FANOUT-1.md)

The snapshot golden run of the reference workflow passed, and fan-out planned six forks, then
refused all of them in a minute: Design's output held its spec as a plain string, an absolute path
under the state root, beside the typed artifact entry for the same file. Relocation rightly won't
rewrite free text.

F1. **An agent's result never carries a run path.** At `validate` and `done` the engine refuses a
result in which any string value contains the run's state or workspace root: "leave run paths out
of your result; the engine already records your artifacts". It is a refusal fixed in place and
never counts. This holds for every definition, so a run stays relocatable by construction.

F2. **Definitions stop asking for paths.** A field that exists to carry a path the engine already
knows (the reference workflow's `Plan.Spec`) is removed or becomes content. Lint: an agent output
type with a field bound from, or documented as, an artifact path is an error; use the artifact.

F3. **The corpora say where else.** `wf check` scans every harvested output for the recorded
roots of its source run and lists state, field and count. That list is the migration work for the
super-* entries, found with no model run.

F4. Fan-out's refusal stays, for runs recorded before F1; its message already names the record.

## After fan-out campaign 1, step 2 (super-auto)

The snapshot golden run ended in design after 60 minutes, and fan-out refused it at journal record
1: the run parameter `measurementExecutable` is an absolute path under the workspace.

G1. **Relocatability is a checker property, not something a model run discovers.** `wf check` runs
fan-out's relocation preflight on the journal of every simulated run it makes, with parameters as
the client's own CLI would set them. A journal that can't be relocated is a real problem, naming
the record and field. FO1 and FO2 would both have failed here with no model.

G2. **Parameters that are paths are typed.** A parameter holding a path the run owns or a tool the
binary ships is declared as a typed path (resolved at use, relative to the workspace, the state
root or the binary), never an absolute string. `measurementExecutable` is the first; the lint from
F2 extends to parameters.

G3. **A scope tripwire freezes; it does not end an unattended run.** The same golden run stopped
at `TripwireFrozen -> DesignStopped` when the tree reached 21 beads against a threshold of 20: the
second scope fire answers "stop", and in the port that edge is terminal. In an unattended run the
stop answer freezes the remaining promotions (they stay tasks), records a `Degraded` entry with the
counts, and design carries on to coverage, roast and code with the tree it has. Ending the run is
for a person who answers the gate that way in an attended run. This is the loud-failures rule (the
engine and the definition never halt an unattended run where a declared route can continue)
applied to the tripwire.

### G3, replaced by the user's ruling (2026-11-16, vision pane)

"make it configurable per run, with ability to bump the limit up with confirmation from human
(e.g. explain the reason why so many tasks and ask for extension) and then resume the run."

The scope limit is a budget a person owns, set per run and extended only by a person:

- **Per-run limits.** `scope-epics` and `scope-depth` are run parameters (defaults 10 and 3, today's
  first thresholds). A person who expects a large idea sets them at launch and is never asked.
- **At the limit the run asks, with the reason.** When the tree would pass a limit, design does two
  things before the gate: a Compute builds the facts (epics and tasks by depth, the largest
  subtrees, how many promotions are still pending, spend and time so far), and a light agent step
  writes one paragraph on why the idea needs this many and proposes a new limit. The gate
  `ScopeExtension` is reserved for a person. Its question shows the facts, the reason and the
  proposed limit, and its choices are:
  - `extend`: accept the proposed limit (a person may give another number with the answer);
  - `freeze`: no more decomposition; pending promotions stay tasks; design goes on to coverage,
    roast and code with this tree, recorded as `Degraded` with the counts;
  - `stop`: end the run here.
- **Then the run resumes.** `extend` and `freeze` both continue the same run from where it paused.
  The limit in force and every extension are journaled and shown in the report.
- **No automatic answer.** The first-fire "continue" and second-fire "stop" policies and the
  doubling rule are removed. This is a person's decision in every mode, so an unattended run waits
  at this gate (the person-handoff instruction of protocol K3) until someone answers; a launch that
  must not wait sets its limits high enough at the start.

Tests: a run with `scope-epics=4` on a tree of 6 pauses at the gate with the facts and reason;
`extend` resumes and designs the rest; `freeze` resumes into coverage with the pending promotions
as tasks and a `Degraded` record; the limit parameters are in the definition hash's inputs and the
report.
