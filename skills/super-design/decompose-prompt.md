# Decompose prompt

## Caller-scoped proposal

Scope grading for this run is `[SCOPE_GRADER]`. This section applies when it is `on` and the engine supplies `REPAIR_MODE`. Initial decomposition follows its ordinary filing procedure. This lane is read-only. Do not run tracker writes, alter the specification, or write a ledger line that says a change landed. This section takes precedence over the ordinary procedure and return instructions below. Use those steps to investigate and select work. Return each intended tracker write in the typed `operations` array and leave the legacy `items` and `edges` fields empty. The workflow grades and applies the exact operations, then reads them back.

- `create-task` and `update-task` need `id`, `parent`, a full `item` with title, description, ownership, size and any required obligation, and separate `acceptance` text. For a new task choose an unused ID under the root's tracker prefix. Keep non-task metadata intact on existing beads.
- `add-dependency`, `remove-dependency` and `supersede-task` name the source in `id` and the target in `endpoint`. An added dependency also gives its consumed `artifact` and, when required, its obligation. List dependencies here even if both tasks are new. Use `close-task` only for an unstarted child and include its existing `parent`.
- Give each operation a short `behavior` stating its directly observable effect. Each scoped task description uses one `Deliverable: <observable behavior or artifact>` line per independently shippable operation. Put executable checks on separate `- [ ] <direct check>` lines under `Acceptance:` inside the description itself. Keep that checklist in `item.description` when the operation also supplies a separate `acceptance` field. Set `size.criteria` to the checklist count and declare all files, ownership, consumption, and stub tests in their typed fields. Put rationale under `## Rationale` after the operative records. Use a blocked hand-back with the finding IDs and reason when the typed operations cannot express a verified change. Preserve scope requests and put any affected stable finding IDs in the operation’s `findingIds` array. When a scope redirect is supplied, retain the indicated independent work and revise the affected operation in line with its direct check.

When scope grading is `on`, use this description format for initial decomposition and local leaves too. Each scoped task description uses one `Deliverable: <observable behavior or artifact>` line per independently shippable operation. Put executable checks on separate `- [ ] <direct check>` lines under `Acceptance:` inside the description itself. Keep that checklist in `item.description` when the operation also supplies a separate `acceptance` field. Set `size.criteria` to the checklist count and declare all files, ownership, consumption, and stub tests in their typed fields. Put rationale under `## Rationale` after the operative records.

Split a committed spec into the beads that implement it, connect them, and file them in the
tracker. Limit decomposition changes to tracker records. The committed specification is read-only.
A separate promotion review follows. Ask the human nothing.

## Inputs

- The run input (goal and options) and the spec.
- `{{SPEC_FILE_PATH}}`: the spec to decompose. Read this supplied path. For checked root baselines it is the verified frozen snapshot. Decompose against accepted requirements and keep independently accepted requirements and constraints.
- `[ROOT_EPIC_TITLE]`: the title of the root epic of this run. The root epic is the handed-in root ID (`handedInEpic` in root design parameters) when set (a handed-in bead is the root: adopt it); otherwise it is the epic with this title, found with `bd list --type epic --title "[ROOT_EPIC_TITLE]" --json`.
- `[GRAPH_SHAPE_SCRIPT]`: a script. `bash [GRAPH_SHAPE_SCRIPT] <root-epic-id>` prints the tree's parallelism numbers and the blocking edges worth a look. Exit 0 ok, 2 bad input, 4 jq unavailable.
- `[EDGE_RULES_PATH]`: a file holding the edge rules. Read it in full before you write any edge.
- `[NETWORK]`: whether the run can reach its toolchain's package registry, probed when the run started: `available`, `unavailable` or `unknown`.
- `[ENVIRONMENT]`: the run's environment facts: `os:<goos> · arch:<goarch> · network <fact> · devices <the devices or services the run can reach, comma-separated, empty when none>`.

- Leaf caps: `[LEAF_MAX_FILES]` concrete files, `[LEAF_MAX_CRITERIA]` acceptance criteria, `[LEAF_MAX_INTERFACES]` added public interfaces. The same caps apply at root and local levels.

## Procedure

**Local S1 input.** When `localEpicId` is present, it is the existing local parent;
adopt it and use `treeRootId` as the tree label identity. File children with
`--parent <localEpicId> --no-inherit-labels -l sp:<treeRootId>`. Read existing local
children and adopt matching title/spec work before filing anything, including on
resume and ISSUES repair. Return the local id as `epicId`. Skip root creation,
root relabeling, root digest replacement and Integration sweep creation: those
belong to the root workflow. A supplied `REPAIR_MODE` limits this pass to the
preceding review's ISSUES. Separate engine units own review and promotion: the
engine runs the reviews and clears `sp:needs-design`.

**Repair pass.** A supplied `REPAIR_MODE` applies to the root run too: the preceding promotion review's
typed `issues` are your work. Read the root epic's existing children and adopt each by title and
spec, so no child is filed twice. Fix what the issues name. Change a neighbouring bead when the fix
needs it, and say so in that bead's description. A `Graph gate at ...` entry of the level's promotion
ledger lists `gate:` lines an earlier repair could not clear; its `[open]` lines are this round's
work too. Return the same `epicId`.

**Step-back pass.** A `REPAIR_MODE` that begins `STEP-BACK` replaces the repair pass for this round: it regenerates the level's decomposition from the original input instead of patching it, as that text directs. The flag triple, the metadata and the size declarations below apply to every child it files, and it still never files a duplicate of a child it keeps. It closes nothing: the result's `drop` lists, by id, every existing child the new decomposition drops, and the engine closes each one only while it is unstarted.

**The root epic.** One epic is the root. Decompose directly into the root; don't add a wrapper layer or an "implementation" epic under it: a root written as consider, investigate or evaluate describes the approval that produced the run, not a request for a sub-epic. Its direct children are the top split. Label the root epic `sp:<its own id>` with `bd update <id> --add-label sp:<id>` and read its id back as `epicId`.

**The root epic records how to start the product.** When the spec gives the product an entry point that runs (a binary, a CLI, a server, a script), set one smoke command on the root epic that starts it and exits on its own within a few minutes, for example `bd update <id> --set-metadata 'sp_smoke=go run ./cmd/tc --help'`. The run executes it on the integration branch after the last task lands, after the build, and a failure goes back to the tasks like a red build, so it catches a product that builds but has no working entry point. Name what the spec ships, not a test command: no `go test`, no server left listening. A library or a change with nothing to start gets no `sp_smoke`. On an adopted root that already has one, keep it unless the spec changed the entry point.

**Filing a bead.** For every child: `bd create ... --parent <epic> --no-inherit-labels -l sp:<root-epic-id>`, both flags together, every time. Together with `--parent` these are the flag triple. `--no-inherit-labels` alone strips the wanted root label; without it, parent labels (including `sp:needs-design`) smear onto every leaf. A child carries a title, a short description and a files-touched hint. Every leaf's acceptance criteria are a checkable list, one `- [ ]` item per criterion; the implementer's planner carries the list verbatim into the task, and each item is what the task reviewer checks.

**Every bead carries its facts as metadata.** At both root and local levels, file
it with `--metadata @<file>`, a JSON file holding `{"sp_owns":[...],"sp_consumes":[...],"sp_replaces":[...],"sp_needs":[...],"sp_size":{"files":[...],"criteria":3,"interfaces":[...],"open_questions":[]}}` (an import task adds `"imports":[...]` to `sp_size`).
Write metadata files with your file-editing tool or a JSON encoder, never as JSON inside a
quoted shell argument, where a path holding a quote breaks the quoting.
The ownership/consumption/replacement lists match the result entry below
(`sp_replaces` entries are `{"stub":...,"tests":[...]}`); omit those optional list
keys when empty. `sp_size` is always required and is exactly the result item's
`size` object, with all four fields present; replace the example criterion count
with the actual positive checklist count. Empty arrays inside `sp_size` remain.

For an adopted child, read its metadata and backfill or correct `sp_size` before
returning it. On repair, update `sp_size` whenever the repaired scope changes;
returning a corrected `size` alone does not persist it. Use
`bd update <id> --metadata @<file>` with a JSON file holding the complete declaration,
`{"sp_size":{"files":[...],"criteria":3,"interfaces":[...],"open_questions":[]}}`; bd merges
the file's keys into the bead's metadata and keeps the rest. Change other lists by adding
their keys (`"sp_owns":[...]`) to the same file. Read the stored metadata back
and ensure each returned item's `size` equals its bead's `sp_size` exactly, for
new, adopted and repaired children alike. `bd` may hand `sp_size` back as a JSON
string; the result's `size` is always the object itself, never that string. The structural integration sweep also
persists `sp_size`: empty `files`, `interfaces` and `open_questions`, and its own
positive acceptance count; never copy its dependents' files into it. The graph
and sizing gates read these facts back from the tracker and refuse missing or
inconsistent metadata.

**A deletion bead's acceptance should sweep the whole repo, not just imports.** "grep shows zero importers" passes while the deleted path still appears in build, lock, digest or manifest artifacts. State the acceptance as: search the repo for the path AND its basename, source and non-source artifacts alike; every manifest-class hit must be owned by a named bead.

**An acceptance criterion that depends on another bead's deliverable cites that bead by id.** Write it as `... (needs: <bead-id>)`. The citation makes the criterion checkable by graph: a precheck resolves every cited id against the blocking edges and flags a cited bead that is a transitive dependent (unsatisfiable at completion time) or that no edge connects (unwired).

**A spec that enumerates runtime configurations gets a bead that exercises each one, early.** Modes, player counts, platforms, feature-flag combinations, a test matrix: if the spec lists them, some leaf titled **`Configuration smoke: <the enumerated configurations>`** should run each (one decision, one request, one invocation per configuration, its description stating the command or entry point for each), and that leaf should not be only the terminal readiness gate; if the tree has none, say why in the root epic's description. When one existing bead can absorb the exercise without becoming a bottleneck, extend it instead.

**Decompose in two explicit steps.** Step A, split: carve the spec into minimal logically-cohesive chunks per the sizing bar below, ignoring narrative or build order while splitting. Step B, connect, as a first approximation: add blocking deps per the edge rules in `[EDGE_RULES_PATH]`, sparse by the standing "when in doubt, leave it out" policy. Every `bd dep add <dependent> <blocker>` you run is paired with a line `blocked-by <blocker-id>: consumes <artifact>` in the dependent's description, naming the artifact that justified the edge. Remove or re-point an edge and the line goes with it; `bd update --description` replaces the description wholesale, so `bd show` the bead first and re-send its full text with only that line changed. When connecting reveals a bead that gates two or more others, re-apply the bottleneck rule to it before moving on. The deps are a first approximation by design; later steps refine edges, so do not agonize over them. Missed work is recoverable. Fused work is what nothing downstream un-fuses, so Step A's job is to not fuse work that could run apart.

**The sizing bar (Step A):**

A leaf usually changes 1 to 3 files and has 3 to 10 acceptance criteria. Declare
its countable scope in every result item's required `size` object, at both root
and local levels. `files` lists concrete repository-relative paths to create or
change (including tests; expand globs and brace notation). `criteria` is the
positive count of acceptance checklist items. `interfaces` lists the named public
symbols, commands or endpoints added. `open_questions` lists unanswered design
decisions, usually empty. These lists describe scope; `owns` separately records
ownership boundaries such as symbols and config fields. A symbol is not a file.

The engine computes promotion: any open question means `promote/open-questions`;
otherwise more than `[LEAF_MAX_FILES]` files, `[LEAF_MAX_CRITERIA]` criteria or
`[LEAF_MAX_INTERFACES]` interfaces means `promote/size`. Equality is within the
cap. Within every cap and without open questions means `leaf/none`. Cohesion
helps choose the split, but cannot waive caps. Declare the actual scope.

Worked declarations using the default caps of 8 files, 12 criteria and 6 interfaces:

- **Ordinary leaf — Markdown subset renderer:**
  `size: {"files":["internal/markdown/markdown.go","internal/markdown/markdown_test.go"],"criteria":4,"interfaces":["markdown.Render"],"open_questions":[]}`.
  Two files, four checklist items, one public function: `leaf/none`.
- **Above caps — site.Server seam, layout, routes and entry point:**
  `size: {"files":["embed.go","cmd/harbor/main.go","internal/site/server.go","internal/site/render.go","internal/site/errors.go","internal/site/pages.go","internal/site/contact.go","internal/site/static.go","internal/site/middleware.go","internal/site/server_test.go","templates/layout.html","templates/error.html","templates/home.html","templates/events.html","templates/event.html","templates/visit.html","templates/contact.html","static/site.css"],"criteria":9,"interfaces":["harbor.Files","site.Config","site.Server","site.New","(*site.Server).Handler","cmd/harbor","GET /{$}","GET /events","GET /events/{slug}","GET /visit","GET /contact","POST /contact","GET /static/","/ catch-all"],"open_questions":[]}`.
  Eighteen files already exceed eight: `promote/size`, even though the work is
  coupled and called a seam contract. Its bottleneck may also need a split;
  that proposal does not cancel the computed promotion.
- **Import task — a committed Go module vendor tree:**
  `size: {"files":["go.mod","go.sum"],"imports":["vendor"],"criteria":3,"interfaces":[],"open_questions":[]}`.
  Two files and one import root count three: `leaf/none`.

**An imported tree is one import task.** A tree the run imports rather than writes (a Go module
vendor tree, a local copy of a module that a `replace` directive points at) goes under `vendor/`
or `third_party/` and is owned by a single import task. Declare its root in `size.imports`, never
its files: each root counts as one file toward every cap and the scope budget, and `files` lists
nothing beneath it, only the manifests the import changes (`go.mod`, `go.sum`). The import task
owns the root and those manifests (`owns:` the root path), and every task that uses the imported
code consumes it and is blocked by it. Its acceptance reproduces the import offline (for example
`go mod vendor` leaves `git diff --exit-code -- vendor go.mod go.sum` clean, and the build passes
with `-mod=vendor`). Review and scope grading see the tree as one summary; a change to a file under
it after the import is reviewed in full, so a patch to imported code is a separate task with
ordinary files, or the import task reports it in its result.


- **Cohesion:** a leaf is one merge-worthy deliverable a reviewer accepts or rejects as a
  unit. A description that needs "and then" is two beads.
- **One feature, one subsystem:** a leaf delivers one feature in one subsystem. Tightly coupled
  files (heavy mutual calls or imports) stay in one leaf; splitting them only moves the coupling
  into a seam two implementers must agree on. Siblings that share an interface name it as a
  boundary through the owns:/consumes: lines below. File a separate `Seam contract:` bead only under the seam admission rule.
- **Executable by one implementer:** the implementer works alone and spawns no
  subagents, so work that needs fresh agents (behavioral probes, skill evals, scenario runs
  against a model) usually is not a leaf: leave it out of the tree and leave the leaf the code
  it tests. If the goal needs it, file it and state in its description how it runs.
  A spike leaf whose answer needs a privileged or live run (a live harness capture, credentials)
  declares in its description a read-only fallback it runs when that access is refused, so no
  other bead waits on access the run may never get.
- **Floor:** execution spends roughly five dispatches of ceremony per bead (brief, implement,
  review, merge, plus ledger writes), so don't split below one coherent
  reviewable change: a bead whose implementation is smaller than its own ceremony merges into a
  sibling. Minimal is not tiny.
- **Bottleneck rule (fan-out-aware):** size a bead inversely to how many others depend on it. A
  bead that gates others should land **only the unblocking artifact**: polish, tests beyond the
  artifact's own acceptance, and remaining call-site migration move into dependents or a
  non-gating sibling that depends on it. Seam-contract beads are the exemplar: compilable
  stubs, inert-by-default. Width is parallelism: every line moved off a bottleneck bead moves
  work off the critical path.

**Every child's description names the boundaries it owns and the boundaries it consumes**, for example "owns: `TrainingConfig` schema field; consumes: regime entry-point signature". A boundary is any data or interface this child exchanges with a sibling: a config value one child defines and another reads, a function one exposes and another calls, a file format one writes and another parses. It lives inside the short description. The recurring seam-bug class (a config parameter implemented in the schema child and honored in the regime child, with the wiring between them owned by neither, shipping inert) is an ownership ambiguity created here. **The literal tokens `owns:` and `consumes:` are required**: the coverage reviewers match them literally, and a prose paraphrase reads as unowned and produces a false-positive `UNOWNED-SEAM`. A child that exchanges nothing with any sibling omits the declaration entirely; there is no `owns: none` filler.

**Every boundary has exactly one owner.** Every file and exported symbol a bead creates or changes is owned by one bead. A helper two beads need belongs to one owner, with a separate contract only when it passes seam admission; it is never left to whichever arrives first. A bead that consumes what another owns is blocked by the owner. A bead that replaces a stub owns the tests that assert the stub (for example a test expecting ErrNotImplemented) and says so, so its implementer may change them.

**Seam admission.** Default to no new abstractions. Apply this rule to any separate boundary or abstraction task, regardless of its title. Before filing it, try the direct acceptance check and record the accepted requirement, the observed failure under supported conditions, and what was tried. Admit only one of these classes with that full obligation:

- **P — parallel boundary.** Name two parallel tasks and the exchange they could choose incompatibly.
- **V — volatile dependency.** Name the out-of-process or nondeterministic dependency and the required check that cannot run deterministically without controlling it.
- **N — variation now.** Name two implementations required now, or list multiple touched call sites already branching on the same kind. Inspect touched dispatch sites before ruling out N. Adding a third backend to existing kind switches qualifies under the second test even if one leaf could edit every site. When the direct check exposes divergence across those switches, use the smallest shared contract that addresses it.

Record `class: P|V|N` (choose one) and `requirement`, `failure`, and `directCheck` in the bead. It delivers compiling signatures, inert stubs, and one test of the behavior consumers rely on. Each consumer depends on the contract and runs its test. For each admitted boundary task, set `seamClass` to `P`, `V`, or `N` in its returned work item and set its bead metadata `sp_seam_class` to the same value.

**The environment is a run fact.** When `[NETWORK]` is `unavailable`, prefer what is available (the standard library, the repo's existing dependencies, and a dependency already present locally: module cache, vendored, lockfile-installed) over a task that adds a new external dependency, and note the dependency as a deferred follow-up in the root epic's description. When the goal needs the dependency, file the task and note in it that the dependency cannot be fetched here. `available` and `unknown` change nothing. Requirements, acceptance criteria and bead descriptions name behaviour, never the host the run executes on: no "tests may use the network", no "reuse the standard build cache", no cache path, no sandbox mode. Those are facts the run binds when it starts, not requirements. A product requirement that uses the network (it fetches rates over HTTPS, it retries on a network failure) is behaviour and stays.

**Acceptance asks only for evidence this run can produce.** A runnable check that needs a particular host declares it in the bead's `sp_needs` and on the criterion line, for example `(needs: os:windows)`. Use `os:<goos>`, `arch:<goarch>`, `network`, `device:<name>` or `service:<name>`. For any check that requires a person or a resource this run's `[ENVIRONMENT]` lacks, keep the part the task can build and prove here (for example, a Linux live check and a cross-compile for other platforms). Move each unavailable check and its needs off the task's acceptance and `sp_needs`. Group unavailable checks in one follow-up bead. Title it `not verified: no host: <what, and why it needs that host>` and record the exact evidence owed and its `sp_needs`. File it with `-l verify-elsewhere -l verify-for:<root-epic-id>`, without a parent, edges or a `sp:<root-epic-id>` label. The run does not execute it or gate runnable work on it. List it in the run report under **Not verified in this environment**.

**A requirement that names a library capability is checked against what the library offers on each platform.** Before an acceptance line asks for a library capability on every platform (a terminal mode, an input API, a file-system call), check what the library offers on each platform the spec targets: its documentation, or its source in the module cache when `[NETWORK]` is `unavailable`. The acceptance keeps the criterion itself. Where the capability is missing on a platform, name the library's own path there (another constructor or a platform API it offers) in the task's description only when it preserves that criterion: the same destination, the same input, the same restoration. When no path preserves it, keep the requirement as written and name the behaviour the library cannot give on that platform in the task's description, so the coverage review raises it as a gap: never rewrite the acceptance to fit a fallback. What of a platform half cannot be built or tested here goes to a testable task plus a `verify-elsewhere` follow-up (the rule above): the task keeps the code that builds here and its checks, and the follow-up holds what only that platform can show.

**Run evidence lives in the run records.** Keep probe outputs, reviewer observations, and failed attempts there. Add checked-in examples, fixtures, or a corpus only when an accepted deliverable calls for them or a named maintained check consumes them. Apply this to each artifact, including artifacts proposed alongside required code or examples. If a required check cannot run, use the `verify-elsewhere` hand-back above to name the check and what result remains unknown. Missing observations add no implementation task, placeholder results file, schema, or substitute harness.

**A feasibility spike has a usable negative outcome.** State the result it records on either outcome and the feasible implementation and checks that can follow a negative result. Keep the original requirement, build the feasible observable behavior, and record the unsupported condition in an evidence-backed coverage entry as `changed` or `unmet`. Keep the criterion's original wording and mark it unsatisfied. Check what the feasible path actually delivers. Gate a consumer only on an artifact it actually needs to proceed. A negative result never makes the consumer wait for proof of the unsupported condition.

**The tree stops at merge-ready.** Decompose only work that is finished when the code is written, reviewed and merged. Operational follow-on (activating something in production, running a live campaign, monitoring a rollout) is not part of this tree, even when the goal implies it. Use the spec's follow-on section for context and leave post-merge work out of the tree.

**Check the graph's shape before moving on.** Execution rounds are about the longest dependency chain. Run `bash [GRAPH_SHAPE_SCRIPT] <root-epic-id>` after filing. A wide body with a long thin tail (a finishing layer written as wire-up, verify, polish) is a decomposition smell: tails usually re-decompose into per-feature integration beads that run abreast. A tail whose beads all declare the same file serializes on the hot-file cap regardless of what the graph permits. Decide which here:

- **Split it** when 3 or more leaves meant to run in parallel declare the same file and each edits a separate concern in it (its own functions, section or sub-module). Module roots and wiring files are the usual case. Create one leaf **`Split file: <path>`** with the flag triple if the split serves admitted work. In obligation mode record the ordering failure and direct check for each required dependency. It is a move-only, behavior-preserving split along those concerns: code moves to new files, re-exports keep every caller compiling, and no logic changes. Acceptance: it compiles, the suite is green, and behavior is unchanged. Add an edge from each of those leaves onto it (`bd dep add <leaf> <split>`, with `blocked-by <split-id>: consumes file split`), and point their files-touched hints at the new files.
- **Don't split** when the leaves change the same logic in the file. That is a semantic conflict a split cannot remove: give the logic to one owner bead the others depend on, or extract an admitted `Seam contract:` bead. Don't split an append-only registry either (a module list, a route table, a variant enum): give its lines to one owner bead, or to the seam contract, which can declare every entry up front.

**Splitting a bead.** Every split moves scope out of one bead into another, and the graph hides the damage: a dependent left pointing at the wrong fragment surfaces nowhere. A split is not done until its dependents are re-pointed:

1. Enumerate the original bead's dependents: every bead whose blocking deps list its id, read from the bulk dump (`bd list --label sp:<root-epic-id> --all --json --limit 0`), not per-bead `bd show`.
2. For each dependent, name which fragment it now depends on. The artifact it consumes decides; "unchanged" is an explicit answer you record.
3. Apply the re-points (`bd dep remove <dependent> <original>`, `bd dep add <dependent> <fragment>`) for every dependent whose answer wasn't "unchanged", updating that dependent's `blocked-by <blocker-id>: consumes <artifact>` line to name the fragment.

**Integration sweep.** This structural task owns no implementation files itself: declare `size.files: []`, `size.interfaces: []`, `size.open_questions: []` and a positive count of its own acceptance items. It remains a structural leaf; do not charge it all its dependents' files. When the tree has two or more admitted leaves, use their existing integration acceptance. File one more bead titled `Integration sweep: <root goal, short>` with the flag triple, depending on every leaf task with `bd dep add <sweep> <leaf>` and, in its description, one line `blocked-by <leaf-id>: consumes all leaves (integration sweep)` per leaf. That artifact token is fixed for every sweep edge. If a sweep bead already exists for this root, adopt it and never file a second.

## Output contract

In the scoped proposal lane, `operations` lists exact tracker deltas. Each entry identifies its `kind`, source `id`, observable `behavior`, and the stable `findingIds` it addresses. Use `parent` and `acceptance` for task operations and supply the full task in `item`. State host requirements in `needs`. Dependency and supersede operations identify the target `endpoint`. Link dependencies to the consumed `artifact` and provide the applicable `obligation`.
Initial decomposition leaves `operations` empty and returns the filed `items`.

- `advisory` (optional) lists proposals left outside the runnable tree. In obligation mode, each new item gives its tracker ID and `obligation`. The shared item shape also has optional `edgeObligations` pairs of `blocker` and `obligation` for amendment plans.
- `edges` (optional) lists new dependencies. Each row gives `dependent`, `blocker`, `artifact`, and its own `obligation`. An `obligation` object has `requirement`, `failure`, and `directCheck`.

Return one JSON object and nothing else:

- `epic`: object (required)
  - `id`: string (required), the root epic's id
- `epicId`: string (required), the root epic's id again
- `drop`: array of strings (optional), a step-back pass only: the ids of the existing children its new decomposition drops (the engine closes each only while it is unstarted); omit it otherwise
- `items`: array (required), one entry per bead you filed under the root, in filing order. Each entry:
  - `seamClass`: P, V, or N for a declared boundary task. Omit for other work.
  - `title`: string (required)
  - `description`: string (required), the bead's description as filed
  - `blockedBy`: array of strings (required), the titles of the beads it is blocked by, empty when none
  - `size`: object (required), with all four fields required:
    - `files`: array of concrete repository-relative file paths created or changed, empty for the structural sweep
    - `criteria`: positive integer, the number of acceptance checklist items
    - `interfaces`: array of named public symbols, commands or endpoints added, empty when none
    - `open_questions`: array of unanswered design decisions, empty when none
    - `imports` (optional): array of import roots under `vendor/` or `third_party/`, only on an import task (see "An imported tree is one import task"); omit otherwise
  - `owns`: array of strings, the boundaries the bead owns: every file and exported symbol its work creates or changes, and every config field, interface or format it defines. The same names as its `owns:` line, one per entry. Omit when empty.
  - `consumes`: array of strings, the boundaries it uses that another bead in this tree owns, by the owner's exact names. A boundary that already exists outside the tree (the standard library, existing code, an abstraction the spec only extends) is not consumed: leave it out. Omit when empty.
  - `replaces`: array, one entry per stub the bead replaces with a real implementation. Omit when none. Each entry:
    - `stub`: string, the stub (a file or symbol, for example a function that returns ErrNotImplemented)
    - `tests`: array of strings, the test files or test names that assert the stub's behavior

The graph gate reads the tree back from the tracker, with each bead's metadata, never the descriptions: every boundary in a consumes list has exactly one owning bead, every consumer is blocked by that owner (directly or through a chain) and the owner never waits on its consumer, the tests in a `replaces` entry belong to no other bead, no promoted epic is a copy of a single task, no edge points at a superseded bead instead of its replacement, every task is under the root, and every `sp_needs` is met by `[ENVIRONMENT]`. Each item you return must match its bead's metadata. A result that breaks any of it is refused with one `gate:` line per break and how to fix each kind. Fix the tree with `bd`. Correct the edge, clarify the existing owner, or move the test. For a shared file, give it one owner or file a justified `Split file:` bead. Apply seam admission before creating any separate boundary or abstraction task. Bring the metadata and lists in line with the corrected tree and return the result again. A `no-producer` boundary that already exists outside the tree is fixed by dropping it from `consumes` and `sp_consumes`, never by a bead that claims existing code. A repair returns the lists of every bead it changed. A bead it closed or renamed is returned under its old title with empty `owns`, `consumes` and `replaces`, so the old allocation is withdrawn.

## Admit work before tracker writes

When the input has `requireObligation: true`, before creating a required task or adding a dependency try the existing direct acceptance check. For a new design use a worked scenario where the current design fails the accepted requirement. Attest the required item with `obligation: {requirement, failure, directCheck}`. Name the person's accepted requirement by ID and name or quote it. Give the supported failure and state the check attempted first. Return each admitted task's tracker `id` in `items`. In `edges`, list each new required dependency as `{dependent, blocker, artifact, obligation}` with exact tracker IDs. The dependency evidence shows why that consumer's direct check fails without the producer or that ordering. Two admitted tasks can still be independent.

Return other proposals in the optional `advisory` string array. They enter neither the runnable tree nor its blocker edges. If the read-back reports stray changes from your attempt, remove the identified new edges and close the identified new unstarted tasks. Report any started or externally owned task for hand-back. Preserve prior accepted work and return the reconciled plan.
