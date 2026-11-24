# Reimplementing the Key abstractions stage: seams upfront versus YAGNI

Deep-research run, Deep mode, 2026-11-22. Lead with five Sonnet retrieval workers and eight Sonnet
claim-judge batches. Ledgers are in this directory. Nothing outside this directory was modified and
nothing was committed.

## Direct answer

Remove the stage and fold a three-class seam rule into decomposition (Design A below). The parts of
"design seams upfront" that have evidence behind them are narrow: an explicit, checkable interface
between tasks that are built in parallel, and a seam at dependencies that are out of process or
nondeterministic. Decomposition already has the vehicle for both (the `owns:` / `consumes:` lines
and `Seam contract:` beads) and already applies the obligation test. The part the current stage
adds on top (a fresh agent asked which abstractions the design needs, with a pattern catalogue and
a future-change walk-through) has no supporting evidence in what was retrieved and has a documented
cost in the baseline run. If an eval shows that under-structuring returns, the fallback is the slim
seam ledger (Design B), not today's stage.

Two cautions. First, the stage is one of three amplifiers of over-building in the baseline run and
not the first; removing it does not fix the planner's own expansion. Second, the better-measured
agent failure in the literature is under-structuring, so the eval must watch for it.

## Today's stage

Full description with file references: [today-stage.md](today-stage.md). In five lines:

1. It runs once per spec (root and every nested spec), after the spec is committed and before
 decomposition, as one read-only strong-tier agent in a fresh context.
2. It reads the spec, a one-page pattern "distillate", the repository and earlier Key abstractions
 sections, and answers nine questions about abstractions, responsibilities, variation and a
 "likely future change".
3. It returns a prose `## Key abstractions` section (name, Owns, Hides, Must not, Relationships,
 Lifecycle, Errors, a digest line each; no signatures), or the one-liner `No new abstractions;
 extends <types>.` The only validation is that the answer starts with the heading.
4. Each added abstraction becomes an owner task that lands first and blocks its consumers; the
 digest becomes a global constraint in every task brief; promotion review checks ownership; and
 because the section is now part of the spec, coverage can number it as a requirement.
5. In the baseline run it took 81 seconds and returned 27 lines that turned an inline policy into
 "one shared test reliability policy module"; decomposition, coverage and review then treated the
 module as required work (+122 source lines, +216 test lines).

**Contribution to over-building.** The validator does not punish an empty answer, and there is no
required count. The pressure comes from the framing and from the consumers: the agent's task is to
find abstractions; restraint is the ninth of nine questions; a named pattern table is required
reading; question 8 asks it to invent a future change and revise the design until that change is
cheap; rich output is only allowed beside at least one new abstraction; and nothing ties an
abstraction to an accepted requirement. Downstream, every name it emits becomes a blocking task, a
review check, a global constraint and possibly a numbered requirement. The root-cause report ranks
"authority broadened as context moved downstream" first and places this stage third in the chain,
after the planner and before decomposition.

## What the evidence says

### Upfront versus emergent (F1)

<!-- facet: F1 -->

Detail: [dossier-f1.md](dossier-f1.md). Parnas's criterion places a boundary around design
decisions that are questionable and likely to change [62]. <!-- claim: a0f4d433ec592204; evidence: 4ddbea4bac975fa1; source: 0f7130f1f3dd3518 -->
It is a rule for where a boundary goes, and it presupposes a decision that is actually expected to
change.

Evidence that upfront structure pays is about scale. In Boehm's analysis the rework penalty from
minimal architecting is 14% for a 10 KSLOC project and 91% for a 10,000 KSLOC project [64]. <!-- claim: 688bdf6454cfe83e; evidence: 202a1c7dbd074c32; source: 3b529f85325578a8 -->
The same model moves the architecting sweet spot down, from about 20% of effort to 10 to 15%, when
requirements change rapidly [64]. <!-- claim: ee4b6a486d2f42ff; evidence: 3b8c63283c641418; source: 3b529f85325578a8 -->
A workflow run that implements one feature sits at the small, volatile end of that curve.

Evidence that unneeded structure costs is direct. In a controlled maintenance experiment, patterns
had negative effects in a few tasks where the simpler alternative was less error-prone or faster
to maintain [65]. <!-- claim: 0c4d4020ff57badf; evidence: 91a8e074280f6880; source: 4208025611e8d899 -->
The unnecessary Observer was the clear case, and it hurt most for subjects with low pattern
knowledge [65]. <!-- claim: afef674179b6771e; evidence: 629eeee1fef49d0a; source: 4208025611e8d899 -->
Across 126 Java projects, directly coupled client-implementation pairs were less likely to
co-change than pairs coupled through an interface [70]. <!-- claim: c4d96d2fa7843d2f; evidence: d43fdc9c8047e228; source: 617941c2afc01b5e -->
And a study of delayed issues found that resolving them in a later phase was not consistently or
substantially more expensive [77]. <!-- claim: 9d55259b5be13b8f; evidence: 4697b436f08a546d; source: 0c1654845eec2edd -->
That last result weakens the usual argument for deciding early: that late change is always dearer.

*Report's inference:* the default for a change of this size is no new structure; a boundary is
justified by a decision that varies now, not by one that might.

### Which seams pay, and the decision tests (F2)

<!-- facet: F2 -->

Detail: [dossier-f2.md](dossier-f2.md). The clearest decision test comes from Seemann: a seam is
extra work and should be introduced only for volatile dependencies [58]. <!-- claim: cfca859e1d5c8b6e; evidence: 46e944b8f5858c7d; source: 6c7ab336cef42098 -->
Nondeterministic behaviour is one of his criteria, because tests must be deterministic [58]. <!-- claim: 8f853b0c4b50196c; evidence: 98a2f25347a5d6bf; source: 6c7ab336cef42098 -->
Out-of-process resources are another (see the dossier). The Go review guidance gives the
complementary test for everything else: do not define an interface before a realistic use
exists [50]. <!-- claim: 9836f4e83a276ed3; evidence: 09e370e87434dc98; source: 7d7209181e775e43 -->

One empirical study agrees with the list. Developers mock web services and databases most, and
there is no clear trend for domain objects [44]. <!-- claim: 47fd356cc5011453; evidence: 577266d09162db04; source: 26acc4f20e9a6448 -->
The argument for placing these seams early is retrofit cost: code not designed for test doubles
can need a major refactor to accept them [45]. <!-- claim: 29f9ebc4fa27eea1; evidence: b2a4021809051378; source: d436f617163b2337 -->

The counter-position limits how far to take it. Google reports that early mock-framework tests were
costly to maintain and rarely found bugs [45]. <!-- claim: f53dd2d0ed9987f1; evidence: d87ab2c2eba58cfa; source: d436f617163b2337 -->
And indirection added only for testability has a name, test-induced design damage, defined as
harming clarity through needless indirection and conceptual overhead [46]. <!-- claim: 960ebd1cf6741ba6; evidence: d2bef83d968aeb8f; source: cdff0b9c276516c0 -->

*Report's inference:* three classes of seam survive both sides: a volatile dependency a test must
control; a boundary two parallel tasks exchange; and a variation with two implementations required
now. Everything else waits for a second use.

### How coding agents handle these decisions (F3)

<!-- facet: F3 -->

Detail: [dossier-f3.md](dossier-f3.md). Over-building is acknowledged by a vendor for specific
models: Anthropic's prompting guide says Opus 4.5 and 4.6 tend to overengineer with extra files,
unnecessary abstractions and unrequested flexibility [24]. <!-- claim: 6c00171d41100784; evidence: f2ffba55192ed911; source: da45de5646cbbc5b -->
That is guidance, not a measurement.

The measured failure is mostly the opposite one. In agent-generated repositories, code volume
correlated with architectural smells at rho = 0.94 [18]. <!-- claim: d19f500a382e0c87; evidence: 3e92b7a6e58cc10c; source: f00f8a459b288952 -->
Without explicit architectural constraints, agents in that study defaulted to monolithic scripts
or God Classes [18]. <!-- claim: f9e1e0ee0797617f; evidence: 3c6f76f2c20319e5; source: f00f8a459b288952 -->

Prose guidance has weak leverage. A study of prompt patterns found no significant differences in
measured code quality [33]. <!-- claim: 03cc7c463e1c4582; evidence: e1ced41aef4b10f9; source: 300f944a86583631 -->
On SlopCodeBench, explicit quality guidance improved initial verbosity and erosion by up to a third
without changing how fast the code degraded over later iterations [79]. <!-- claim: 8a0226317c313078; evidence: d0ddda68e73c3095; source: d7c589cec57b79dd -->
A plan-first prompt lowered strict pass rate by 3.6 points on average and raised cost per
checkpoint by 12.1% [79]. <!-- claim: 27936e134bec554c; evidence: 6e9a3783d15991f8; source: d7c589cec57b79dd -->

Structural artefacts have more. In the Skeleton Coding study the best skeleton specifications cut
mean test error by 48.4% relative to the best behavioural specifications [27]. <!-- claim: 6fd533855608152d; evidence: cd5ca9045e63569c; source: 9128f17e80deff2a -->
Against that, one vendor keeps its planner away from granular technical detail because an error
there would cascade into the implementation [30]. <!-- claim: c9162bbadd3086e0; evidence: 08567199f786513d; source: 9674175d11a5e150 -->

*Report's inference:* a prose list of abstractions is the weakest form for the stage's output. If
anything is fixed upfront it should be small, structural and checkable (signatures and a test), and
there should be little of it.

### What comparable systems do (F4)

<!-- facet: F4 -->

Detail: [dossier-f4.md](dossier-f4.md). Spec Kit's plan step carries a Simplicity Gate ("No
future-proofing?") and an Anti-Abstraction Gate ("Using framework directly?") [34]. <!-- claim: 5728543586426c7b; evidence: 3e654bf08dc86751; source: 4344399fa750f0a4 -->
BMAD admits a decision into its architecture document only if independently built units could
choose incompatibly [38]. <!-- claim: 91b5b7294abb3dfb; evidence: 15320fa765c7f0f9; source: 49df408b2e8262a4 -->
Its documentation says most changes need neither a UX nor an architecture step [38]. <!-- claim: 4c4f1b93ba7f1563; evidence: 9f412521e6c75afa; source: 49df408b2e8262a4 -->

One ablation supports an architecture role: in MetaGPT, adding the Architect raised executability
from 2.0 to 2.5 and cut human revisions from 6.5 to 4.0, at a cost rising from $1.059 to
$1.204 [31]. <!-- claim: 5190141becf37b8d; evidence: e95a94eb437b0b2d; source: 9d8eee023d0e4fd5 -->
That is a greenfield benchmark with a weak engineer-only baseline.

Reported failures point the other way. In a trial of Spec Kit the agent both ignored instructions
and went overboard following them, including a constitution article [25]. <!-- claim: ca61483bfe458ec9; evidence: ec473a8d435a0aa8; source: 3fea5085ad0bc272 -->
Anthropic's parallel compiler build was steered by its verifier: the write-up says the task
verifier must be nearly perfect or the agent solves the wrong problem [41]. <!-- claim: 2afbb0f564bd61a4; evidence: 1536c477635a4293; source: de02c29beeb748f9 -->

*Report's inference:* the systems that keep an architecture step are converging on an admission
test (BMAD's "could two units choose incompatibly") and an explicit anti-abstraction rule, and on
skipping the step for most changes.

### Interface contracts for parallel work (F5)

<!-- facet: F5 -->

Detail: [dossier-f5.md](dossier-f5.md). The human-team finding is old and specific: incomplete
interface specifications let teams proceed on different assumptions that surfaced only at
integration [1]. <!-- claim: 540dc6798932f305; evidence: d6f2e277656dde51; source: 3b0934f189b46df0 -->

For agents it is now measured. Two agents working together succeed about 30% less often than when
performing both tasks individually [4]. <!-- claim: 445ed064878e3f02; evidence: aa0f0ccb02ae5934; source: e6955152a11a3956 -->
When specification detail is stripped down to bare signatures, two-agent integration accuracy
falls from 58% to 25% [11]. <!-- claim: bdc6eaa5fe7eddd0; evidence: 5d6dbda75d3afeea; source: 2515a5071b87ba3e -->
Restoring the full specification recovers the single-agent ceiling, and conflict reports add
nothing [11]. <!-- claim: 7be650aa4b58f855; evidence: 989abb7d82b3e56f; source: 2515a5071b87ba3e -->
A protocol in which agents communicate through structured artefacts improved test pass rate by
28.2% over free-form messaging [80]. <!-- claim: a3643e7909f59fcb; evidence: d361eaa7fe7aedda; source: 5e2306a3cada3a37 -->

The size of the problem in ordinary work is less clear. On constructed interface-change tasks
parallel patches interfered in 97% of runs [12]. <!-- claim: 8be14995b90e6efa; evidence: d575b262d36d8afe; source: 493a729891bdb057 -->
On real merged pull-request pairs interference was nearly absent, 1 of 834 runs [12]. <!-- claim: 3e232454db1264c7; evidence: 98a8bc9880203292; source: 493a729891bdb057 -->
And one large parallel-agent design has workers that do not coordinate with each other at all;
planners issue the tasks [9]. <!-- claim: b5fc15da075b1e80; evidence: 5e5b5d5e69f370b0; source: 8b8b74bdb5b3ac0f -->

*Report's inference:* a contract is worth fixing only where two parallel tasks actually exchange
something, and bare signatures are not enough: the contract needs the behaviour (a test or a
docstring-level statement). Where tasks do not exchange anything, no contract is needed.

## Designs

All three keep the adopted rule: required work names the accepted requirement it protects and
shows a failure under supported conditions; an optional mechanism needs a worked failure first.

**The admission test (shared by all three).** A candidate seam is admitted only if it is in one of
three classes and passes the obligation test:

- **P, parallel boundary.** Two tasks that the decomposition will run in parallel exchange it (a
type, a function, a file or wire format). Test: "if the two tasks were built independently,
could they choose incompatibly?"
- **V, volatile dependency.** An out-of-process or nondeterministic dependency (clock, randomness,
filesystem, network, subprocess, terminal) that an accepted requirement's check must control.
Test: the direct check cannot be made deterministic or runnable without it.
- **N, variation now.** Two implementations are required by accepted requirements in this run, or
the repository already branches on the same kind in several call sites that this change touches.
Test: name both implementations or list the call sites.

Anything else (a single-implementation interface, a layer, a pattern, a "likely future change") is
rejected or listed as advisory.

### Design A: no stage (recommended)

- **Inputs.** None of its own. Decomposition reads the spec as today, without a Key abstractions
section.
- **Artefact.** No new artefact. For each admitted seam the decomposition files the existing
`Seam contract:` bead: compilable signatures with inert stubs, plus one contract test that
states the behaviour consumers rely on. Its description carries `class: P|V|N` and the
obligation triple (`requirement`, `failure`, `directCheck`). Tasks that touch it keep their
`owns:` / `consumes:` lines.
- **Decision test.** The admission test above, applied by the decomposition author at the point
where it already applies the obligation test to tasks and edges.
- **Consumption and enforcement.** As today for seam contracts: the bead lands first and blocks
consumers; coverage reviewers match `owns:` / `consumes:`; the contract test runs in every
consumer's verification. The promotion reviewer's "Owned abstractions" check and the digest block
in Global Constraints are deleted. Coverage canon is unaffected because nothing is added to the
spec.
- **Within the rule.** Yes by construction: a seam exists only as an admitted task with an
obligation. "No new abstractions needed" is the default and needs no output at all; nothing
checks for a seam's presence.
- **Cost relative to today.** One fewer strong-tier agent call per spec in the tree (about 49k
tokens per call on the fork's fixture; 81 seconds in the baseline run), no apply-and-commit
step, and the per-abstraction owner task disappears unless it is an admitted seam. Adds roughly
150 words to the decompose prompt.
- **Failure modes.** (1) Under-structuring returns: the motivating case (branches on a kind
spreading across callers) is only caught if class N fires, and the decomposition author is the
same agent that is planning tasks, with no fresh eyes. (2) The decompose prompt is already long;
a rule added there may be under-weighted. (3) Implementers lose the standing "where new
behaviour goes" line in every brief.

### Design B: slim seam ledger (fallback)

- **Inputs.** The committed spec with its requirement baseline, the repository, and the draft task
list if decomposition is reordered to run first (preferred), otherwise the spec alone.
- **Artefact.** A fenced list, default exactly `No seams.` Otherwise at most a handful of rows:
`<name> | class P/V/N | requirement id | failure without it (one worked scenario) | interface as
type signatures in the target language | the test that proves it`. No Owns/Hides prose, no
relationships, no lifecycle, no digest, no pattern names.
- **Decision test.** The admission test above. The prompt asks "which boundaries does this change
force", not "which abstractions does the design need". The distillate's pattern table and the
future-change walk-through are removed.
- **Consumption and enforcement.** The ledger is a proposal to decomposition, not a section of the
spec: each row either becomes a `Seam contract:` bead through obligation admission or is
returned as advisory. It is not copied into Global Constraints and is not visible to the
coverage canon. Validation: the answer is `No seams.` or every row has all six fields; a row
whose requirement id is not in the baseline is refused.
- **Within the rule.** Yes: a row without a requirement and a worked failure does not validate.
`No seams.` is valid, is the stated default, and is the first accepted example in the validator.
- **Cost relative to today.** About the same single agent call, with a shorter prompt and no
distillate; run only at the root unless a nested spec is split into parallel tasks. Downstream
cost falls because rows are few and advisory by default.
- **Failure modes.** (1) A dedicated agent asked for seams tends to find some; the default line
and the three classes reduce this but do not remove it. (2) Signatures written before the task
list exists can be wrong, and a wrong early signature blocks consumers. (3) Two places (ledger
and decomposition) now judge the same admission.

### Design C: checked contract skeleton (heaviest)

- **Inputs.** The decomposition's task list with `owns:` / `consumes:` lines, the spec, the
repository.
- **Artefact.** For admitted class P and V seams only, one first bead that commits a compilable
skeleton (types, signatures, inert stubs) and one contract test per seam, plus a machine-readable
seam table (`seam`, `owner task`, `consumer tasks`, `test id`).
- **Decision test.** The admission test above, with a hard precondition: at least two tasks in the
same parallel wave consume the seam (P), or an accepted requirement's check names the dependency
(V). Class N is left to implementers.
- **Consumption and enforcement.** The engine, not the agents, enforces it: consumer tasks verify
against the contract tests; a task that edits a signature it does not own is refused and routed
to an amend of the skeleton bead that re-notifies consumers.
- **Within the rule.** Yes; the precondition is mechanical. An empty seam table is valid and skips
the bead.
- **Cost relative to today.** Higher: today's call plus a code-writing bead with build and test,
and engine work for the edit guard. It adds a serial step in front of every parallel wave that
has a seam.
- **Failure modes.** (1) A wrong skeleton is expensive: every consumer builds on it, and the amend
path is new machinery. (2) It serialises work the evidence says is often independent (real
pull-request pairs rarely interfered). (3) It needs an engine-level guard, which runs against
the direction of guiding agents and keeping content checks out of the engine.

### Recommendation

Adopt Design A. The evidence supports checkable contracts where parallel tasks exchange something
and seams at volatile dependencies; it does not support a separate abstraction-naming pass, and it
shows prose design guidance has little measured effect while planning prompts cost pass rate. The
fork's own eval recorded that the brainstorm had already named the abstraction in 3 of 3 runs, so
the stage was not shown to find what the planner misses. Design A keeps the two supported
mechanisms, in the place where the obligation test already runs, and removes the step that
manufactures names for later stages to harden.

**What is lost compared with today.** A fresh-context second look at the spec; an explicit prompt
to notice kind-branching in existing code (kept only as class N, judged by the planner); the
digest that tells every implementer where new behaviour of a kind belongs; ancestor-to-child
consistency of named abstractions across nested specs; and the written ownership statement that
structure findings in the code roast could be anchored to. If the eval shows the motivating
failure returning, Design B restores the fresh look and the written artefact at roughly today's
cost without the pattern vocabulary or the automatic promotion to required work.

**What it does not fix.** The planner's own mechanism expansion (the root-cause report's first
decision point) and the coverage canon numbering agent-chosen design as requirements. Those need
the changes that report already lists.

## What to measure in an eval

Arms: today's stage, Design A, Design B. Cases: the baseline replay; the original motivating case
(a third integration added to code that branches on a kind); a one-flag change; one task that
genuinely needs a parallel boundary. At least three repetitions per cell, on a strong Codex model
and on Sonnet, because over-building is model-dependent.

| Measure | How | Direction wanted |
|---|---|---|
| Unrequested modules | New source files and exported types in the final diff that no accepted requirement or admitted seam names (judge-labelled against the baseline rows) | Down |
| Required work without an obligation | Tasks and blocking edges whose origin is the stage's output; leaf count; critical-path length | Down |
| Refactoring churn in fix rounds | Lines moved, renamed or deleted in fix rounds divided by lines added in first implementation; fix beads tagged structural | Not up |
| Cross-task integration failures | Textual merge conflicts, and build or test failures after merging tasks that passed alone; signature mismatches between owner and consumer | Not up |
| Review findings about structure | Confirmed design-lane findings in the code roast per thousand changed lines, split into "too much" (unjustified layer, single-use wrapper) and "too little" (duplicated logic, kind-branch count in callers) | "Too much" down, "too little" not up |
| Under-structuring guard | Count of call sites branching on the same kind after the change, on the motivating case | Not up |
| Cost | Design-phase and whole-run tokens and wall time; number of fix rounds | Down |
| Outcome | Accepted requirements met at hand-back, with current-head receipts | Not down |

Design A has worked if unrequested modules and obligation-free required work fall, cost falls, and
the three "not up" rows hold on the motivating and parallel-boundary cases.

## What the evidence does not settle

- Whether coding agents add unrequested abstractions at a measurable rate. The one direct
statement is vendor guidance for named model versions; the measured studies mostly show
under-structuring. One paper on exactly this question could not be fetched.
- Which artefact form agents follow best. No retrieved ablation compares prose, type signatures,
tests and diagrams. Skeletons beat behavioural specs in one study.
- The cost of a wrong early interface inside one parallel agent build. It is measured for
published APIs only.
- How often ordinary decompositions produce tasks that interfere. Constructed tasks interfere
almost always; real pull-request pairs almost never.
- Whether the upfront-architecture findings (calibrated on large human projects) transfer to
feature-sized agent runs at all.
- Whether a fresh-context designer finds seams a planner misses. The fork's eval did not show it,
on one synthetic fixture.
- The rule of three, fitness functions and the last responsible moment have no empirical test in
what was retrieved.
- Whether removing this stage, without changing the planner prompt, reduces over-building in the
baseline case. That is a prediction from a trace, not an observed counterfactual.

## Limitations

Retrieval stopped as **budget-exhausted** after two worker rounds per facet and one lead residual
round; the residual round still found three new relevant sources, so saturation is not claimed.
No high-priority facet is left without direct evidence and a counterevidence check; three of five
are contested (F1, F3, F5). Most F2 and F4 sources are practitioner or vendor texts. Several agent
studies are 2026 preprints on single benchmarks. Claims in this report were narrowed to what each
quoted passage states; sample sizes that the passages do not state appear only in dossier source
notes. The description of today's stage and the baseline run comes from local files and is not
part of the judged claim set.

## Methodology

| Item | Value |
|---|---|
| Search tool | `search` CLI (general, academic, scholar, deep modes); preflight ok, no fallback |
| Fetch tool | `search -m extract` for every quoted document |
| Search query attempts | 72 (54 success, 18 partial from component-provider failures) |
| Result entries considered | 1,279 |
| Document fetch attempts | 105 |
| Distinct documents read | 83 (3 with partial text) |
| Failed fetch attempts | 13 (12 documents still inaccessible at the URL tried) |
| Sources registered | 81 |
| Evidence passages | 189, all verbatim |
| Claims | 148, all judged by a Sonnet subagent, all supported after 46 were narrowed to their quotes |
| Retrieval stop | budget-exhausted, round 3 |

Partial provider failures: jina timeouts on 25 queries, perplexity rate limits on 7; other
providers returned results. Three failed documents were covered by another copy or a replication
(Waterman et al. via a university tech report, the ASE 2019 paper via the ETS repository,
Raemaekers et al. via the Ochoa et al. replication).

### Retrieval health

**Status: DEGRADED.** 2 provider failure type(s) reduced search coverage; 12 document(s) still inaccessible.

- Search preflight: ok (search-cli) - search CLI present; first facet query returned 20 results; component provider jina timed out (partial), CLI retained
- Search attempts: 72 (18 partial, 54 success)
- Document fetches: 105 attempts, 83 distinct documents read, 13 failed attempts, 0 recovered, 12 still inaccessible
- Partial text only: 3 document(s)
- High-priority quotes: 189 (189 verbatim from search -m extract, 0 non-verbatim fallback, 0 provenance unknown)
- Claim support check: model; 148 claim(s) judged by model (claude-sonnet-5-5), 0 unverified by model

Provider failures (search still returned results from other providers):

| Provider | Category | Queries affected |
|---|---|---|
| jina | timeout | 25 |
| perplexity | rate_limit | 7 |

Documents still inaccessible:

| URL | Tools tried | Category | Error |
|---|---|---|---|
| https://www.semanticscholar.org/paper/Semantic-Versioning-versus-Breaking-Changes%3A-A-of-Raemaekers-Deursen/79840be0bb85ddd26b18aae8452d1ea1adf697de | search -m extract | blocked | bot-check page returned instead of content |
| https://papers.ssrn.com/sol3/papers.cfm?abstract_id=312404 | search -m extract | blocked | bot-check page returned instead of content |
| https://arxiv.org/abs/2609.20804 | search -m extract | other | extract returned no parseable JSON |
| https://papers.ssrn.com/sol3/papers.cfm?abstract_id=6991925 | search -m extract | blocked | bot verification page returned |
| https://www.computerenhance.com/p/semantic-compression | search -m extract | empty | extract returned the site index, not the article |
| https://www.uio.no/studier/emner/matnat/ifi/IN5140/h20/book-and-literature/2020-10-07-large-scale-agile-architecture/HowMuchUpfront.pdf | search -m extract | empty | page returned 'This web page is not published', no paper text |
| https://www.oreilly.com/library/view/making-software/9780596808310/ch10s03.html | search -m extract | empty | extract returned empty output |
| https://inria.hal.science/hal-02353681/document | search -m extract | blocked | Anubis proof-of-work bot challenge page returned instead of paper |
| https://www.oreilly.com/library/view/making-software/9780596808310/ch10s02.html | search -m extract | empty | extract returned empty output |
| https://openreview.net/forum?id=p2tQ3GG6QL | search -m extract | blocked | browser verification wall |
| https://arxiv.org/html/2605.30777v3 | search -m extract | parse | extract exited 101 with no JSON (retry) |
| https://arxiv.org/abs/2602.17091 | search -m extract | empty | empty result |

Recommended actions:

- **rate_limit** (provider perplexity): Provider rate limit: rerun later or with fewer concurrent searches.
- **timeout** (provider jina): Transient timeout: rerun the affected queries or fetches.
- **blocked**: The site blocks automated reading: supply the document yourself, point to an archive copy, or accept findings that rest on other sources.
- **other** (https://arxiv.org/abs/2609.20804): Inspect the recorded error text.
- **empty**: The page returned no usable text: try another copy of the document.
- **parse** (arXiv 2605.30777): Provider returned an unreadable response: rerun; report to the search CLI maintainer if persistent.

## Bibliography

[1] [Splitting the Organization and Integrating the Code: Conway's Law Revisited](https://herbsleb.org/web-pubs/pdfs/herbsleb-splitting-1999.pdf)
[4] [CooperBench: Why Coding Agents Cannot be Your Teammates Yet](https://arxiv.org/abs/2601.13295)
[9] [Scaling long-running autonomous coding](https://cursor.com/blog/scaling-agents)
[11] [The Specification Gap: Coordination Failure Under Partial Knowledge in Code Agents](https://arxiv.org/abs/2603.24284)
[12] [Passes Alone, Fails Together: Benchmarking Semantic Coordination in Parallel LLM-Agent Development](https://arxiv.org/abs/2609.25396)
[18] [Understanding the Code and Architectural Smells Generated by LLMs and Autonomous Agents](https://arxiv.org/abs/2605.02741)
[24] [Claude prompting best practices](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/claude-prompting-best-practices)
[25] [Understanding Spec-Driven-Development: Kiro, spec-kit, and Tessl](https://martinfowler.com/articles/exploring-gen-ai/sdd-3-tools.html)
[27] [Skeleton Coding: Program Structure as Control for AI Agents](https://arxiv.org/abs/2610.38214)
[30] [Harness design for long-running apps](https://www.anthropic.com/research/harness-design-long-running-apps)
[31] [MetaGPT: Meta Programming for a Multi-Agent Collaborative Framework](https://arxiv.org/abs/2308.00352)
[33] [Do Prompt Patterns Affect Code Quality? A First Empirical Assessment of ChatGPT-Generated Code](https://arxiv.org/abs/2504.13656)
[34] [Specification-Driven Development (spec-driven.md)](https://raw.githubusercontent.com/github/spec-kit/main/spec-driven.md)
[38] [BMad Method: Design UX and Architecture](https://docs.bmad-method.org/plan/design-ux-and-architecture/)
[41] [Building a C compiler with a team of parallel Claudes](https://www.anthropic.com/research/building-c-compiler)
[44] [To Mock or Not To Mock? An Empirical Study on Mocking Practices](https://sback.it/publications/msr2017b.pdf)
[45] [Software Engineering at Google, ch.13 Test Doubles](https://abseil.io/resources/swe-book/html/ch13.html)
[46] [Test-induced design damage](https://dhh.dk/2014/test-induced-design-damage.html)
[50] [Go Code Review Comments](https://go.dev/wiki/CodeReviewComments)
[58] [Dependency Injection Principles, Practices, and Patterns ch.1 (MEAP)](https://manning-content.s3.amazonaws.com/download/a/f2d01b6-2110-412b-a928-28604a346847/Seemann2_DE2E_MEAP_V13_ch1.pdf)
[62] [On the criteria to be used in decomposing systems into modules](https://wstomv.win.tue.nl/edu/2ip30/references/criteria_for_modularization.pdf)
[64] [Architected Agile Solutions for Software-Reliant Systems](https://web.mst.edu/lib-circ/files/Special%20Collections/INCOSE2010/Architected%20Agile%20Solutions%20for%20Software%20Reliant%20Systems.pdf)
[65] [A controlled experiment in maintenance comparing design patterns to simpler solutions](http://page.mi.fu-berlin.de/prechelt/Biblio/patmain_tse2001.pdf)
[70] [Empirical Study of Programming to an Interface](https://espace2.etsmtl.ca/id/eprint/19359/1/Fuhrman%202019%2019359.pdf)
[77] [Are delayed issues harder to resolve? Revisiting cost-to-fix of defects throughout the lifecycle](https://arxiv.org/abs/1609.04886)
[79] [SlopCodeBench: Benchmarking How Coding Agents Degrade Over Long-Horizon Iterative Tasks](https://arxiv.org/abs/2603.24755)
[80] [AECP: Artifact-Exclusive Communication Protocol for Multi-Agent Code Generation](https://arxiv.org/abs/2610.06481)
