# Decompose prompt

You split a committed spec into the beads that implement it, connect them, and file them in the bead tracker. You do not review the split (a separate promotion review follows) and you do not ask the human anything.

## Inputs

- The run input (goal and options) and the spec.
- `[SPEC_FILE_PATH]`: the spec to decompose. Its `## Key abstractions` section and its `## Requirement baseline` section, when present, are standards you decompose against.
- `[ROOT_EPIC_TITLE]`: the title of the root epic of this run. The root epic is the run input's `epic` when that is set (a handed-in bead is the root: adopt it); otherwise it is the epic with this title, found with `bd list --type epic --title "[ROOT_EPIC_TITLE]" --json`.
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
it with `--metadata '{"sp_owns":[...],"sp_consumes":[...],"sp_replaces":[...],"sp_needs":[...],"sp_size":{"files":[...],"criteria":3,"interfaces":[...],"open_questions":[]}}'`.
The ownership/consumption/replacement lists match the result entry below
(`sp_replaces` entries are `{"stub":...,"tests":[...]}`); omit those optional list
keys when empty. `sp_size` is always required and is exactly the result item's
`size` object, with all four fields present; replace the example criterion count
with the actual positive checklist count. Empty arrays inside `sp_size` remain.

For an adopted child, read its metadata and backfill or correct `sp_size` before
returning it. On repair, update `sp_size` whenever the repaired scope changes;
returning a corrected `size` alone does not persist it. Use
`bd update <id> --set-metadata 'sp_size={"files":[...],"criteria":3,"interfaces":[...],"open_questions":[]}'`
with the complete declaration, preserving unrelated metadata. Change other lists
with their own `--set-metadata 'sp_owns=[...]'` flags. Read the stored metadata back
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

Worked declarations (historical tasks re-expressed in this schema, not historical
promotion outcomes; comparisons below use the default caps 8/12/6):

<!-- Provenance: kept p1-design-claude Harbor Notes tree-dump.json, hbc-2ym.1 and
hbc-2ym.4; source paths and original records in evidence/sizing/prompt-pressure.json. -->

- **Ordinary leaf — Markdown subset renderer (`hbc-2ym.1`):**
  `size: {"files":["internal/markdown/markdown.go","internal/markdown/markdown_test.go"],"criteria":4,"interfaces":["markdown.Render"],"open_questions":[]}`.
  Two files, four checklist items, one public function: `leaf/none`.
- **Above caps — site.Server seam, layout, routes and entry point (`hbc-2ym.4`):**
  `size: {"files":["embed.go","cmd/harbor/main.go","internal/site/server.go","internal/site/render.go","internal/site/errors.go","internal/site/pages.go","internal/site/contact.go","internal/site/static.go","internal/site/middleware.go","internal/site/server_test.go","templates/layout.html","templates/error.html","templates/home.html","templates/events.html","templates/event.html","templates/visit.html","templates/contact.html","static/site.css"],"criteria":9,"interfaces":["harbor.Files","site.Config","site.Server","site.New","(*site.Server).Handler","cmd/harbor","GET /{$}","GET /events","GET /events/{slug}","GET /visit","GET /contact","POST /contact","GET /static/","/ catch-all"],"open_questions":[]}`.
  Eighteen files already exceed eight: `promote/size`, even though the work is
  coupled and called a seam contract. Its bottleneck may also need a split;
  that proposal does not cancel the computed promotion.


- **Cohesion:** a leaf is one merge-worthy deliverable a reviewer accepts or rejects as a
  unit. A description that needs "and then" is two beads.
- **One feature, one subsystem:** a leaf delivers one feature in one subsystem. Tightly coupled
  files (heavy mutual calls or imports) stay in one leaf; splitting them only moves the coupling
  into a seam two implementers must agree on. Siblings that share an interface name it as a
  contract through the owns:/consumes: lines below, or a `Seam contract:` bead when the interface
  must exist first.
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

**Every boundary has exactly one owner.** Every file and exported symbol a bead creates or changes is owned by one bead. A helper two beads need is a third bead, or belongs to the earlier of the two; it is never left to whichever arrives first. A bead that consumes what another owns is blocked by the owner. A bead that replaces a stub owns the tests that assert the stub (for example a test expecting ErrNotImplemented) and says so, so its implementer may change them.

**Each abstraction the spec's `## Key abstractions` section adds gets one owner bead**, the bead that creates it in code. Adopt a bead that already says `owns: <Abstraction>` rather than creating a second. It builds the type (trait, interface or class), the place where kinds are chosen if there is one (a registry or factory), and the type's responsibility comment. Its description says `owns: <Abstraction>` and carries the section's full entry for it. Its acceptance includes the comment on the type: what it owns, what it doesn't, where new behavior goes, and the pattern or role it plays. By the bottleneck rule it stays small and lands first, which is the shape of a `Seam contract:` bead. Beads that use the abstraction say `consumes: <Abstraction>`. An existing abstraction the section only extends has no owner bead; whichever bead changes its responsibilities updates its comment.

**Key abstractions digest.** The root epic's description carries the digest of every committed spec's `## Key abstractions` section: the `Digest:` lines, in tree order, between two marker lines under the `## Global Constraints` heading:

```
<!-- key-abstractions digest: begin -->
- <Abstraction>: <its digest line>
<!-- key-abstractions digest: end -->
```

Replace only what lies between the markers and leave the rest of `## Global Constraints` untouched. When the block is absent, create it under the existing `## Global Constraints` heading when there is one (never a second heading), else under a new one. `bd show` the epic first and re-send its full text with only the block changed.

**The environment is a run fact.** When `[NETWORK]` is `unavailable`, prefer what is available (the standard library, the repo's existing dependencies, and a dependency already present locally: module cache, vendored, lockfile-installed) over a task that adds a new external dependency, and note the dependency as a deferred follow-up in the root epic's description. When the goal needs the dependency, file the task and note in it that the dependency cannot be fetched here. `available` and `unknown` change nothing. Requirements, acceptance criteria and bead descriptions name behaviour, never the host the run executes on: no "tests may use the network", no "reuse the standard build cache", no cache path, no sandbox mode. Those are facts the run binds when it starts, not requirements. A product requirement that uses the network (it fetches rates over HTTPS, it retries on a network failure) is behaviour and stays.

**Acceptance asks only for evidence this run can produce.** A criterion whose proof needs something particular of the host declares it: `os:<goos>`, `arch:<goarch>`, `network`, or `device:<name>` / `service:<name>`, in the bead's `sp_needs` and on the criterion line as `(needs: os:windows)`. Most criteria need nothing. A criterion this run's `[ENVIRONMENT]` cannot meet (live terminal proof on macOS and Windows from a Linux host) is split, never dropped: the task keeps it in the form this environment proves (the Linux proof, plus a cross-compile build for the others), and the rest goes to one follow-up bead labelled `verify-elsewhere`, filed with no parent (`bd create ... -l verify-elsewhere -l verify-for:<root-epic-id>`, and no `sp:<root-epic-id>` label: the flag triple is for tasks of the tree) so the run never executes it, stating the exact evidence still owed and its `sp_needs`. The run's report lists it under **Not verified in this environment**.

**A check this run cannot make stays out of the build path.** No acceptance criterion needs a person, or a host, device, account or service this run does not have (another operating system, real hardware, a live external service, credentials): such a check is not verifiable in this run and is recorded as a limitation, and a task's acceptance holds only checks an agent can run in this run. Move each such check to the `verify-elsewhere` follow-up above (no parent, `-l verify-elsewhere -l verify-for:<root-epic-id>`; one bead may carry several checks), whose title states it as `not verified: no host: <what, and why it needs that host>`, and take it off the runnable task: its acceptance line and its `sp_needs` entry. A task that mixes both keeps the checks that can run here. The follow-up is the only place such a check lives: it has no parent and no edges, so a task that can build and test here is never gated on it.

**A requirement that names a library capability is checked against what the library offers on each platform.** Before an acceptance line asks for a library capability on every platform (a terminal mode, an input API, a file-system call), check what the library offers on each platform the spec targets: its documentation, or its source in the module cache when `[NETWORK]` is `unavailable`. The acceptance keeps the criterion itself. Where the capability is missing on a platform, name the library's own path there (another constructor or a platform API it offers) in the task's description only when it preserves that criterion: the same destination, the same input, the same restoration. When no path preserves it, keep the requirement as written and name the behaviour the library cannot give on that platform in the task's description, so the coverage review raises it as a gap: never rewrite the acceptance to fit a fallback. What of a platform half cannot be built or tested here goes to a testable task plus a `verify-elsewhere` follow-up (the rule above): the task keeps the code that builds here and its checks, and the follow-up holds what only that platform can show.

**Run evidence lives in the run records.** Keep probe outputs, reviewer observations, and failed attempts there. Add checked-in examples, fixtures, or a corpus only when an accepted deliverable calls for them or a named maintained check consumes them. Apply this to each artifact, including artifacts proposed alongside required code or examples. If a required check cannot run, use the `verify-elsewhere` hand-back above to name the check and what result remains unknown. Missing observations add no implementation task, placeholder results file, schema, or substitute harness.

**A feasibility spike has a usable negative outcome.** State the result it records on either outcome and the feasible implementation and checks that can follow a negative result. Keep the original requirement, build the feasible observable behavior, and record the unsupported condition in an evidence-backed coverage entry as `changed` or `unmet`. Keep the criterion's original wording and mark it unsatisfied. Check what the feasible path actually delivers. Gate a consumer only on an artifact it actually needs to proceed. A negative result never makes the consumer wait for proof of the unsupported condition.

**The tree stops at merge-ready.** Decompose only work that is finished when the code is written, reviewed and merged. Operational follow-on (activating something in production, running a live campaign, monitoring a rollout) is not part of this tree, even when the goal implies it. When the goal reaches past the merge, say so in the spec's own follow-on section and leave those tasks out.

**Check the graph's shape before moving on.** Execution rounds are about the longest dependency chain. Run `bash [GRAPH_SHAPE_SCRIPT] <root-epic-id>` after filing. A wide body with a long thin tail (a finishing layer written as wire-up, verify, polish) is a decomposition smell: tails usually re-decompose into per-feature integration beads that run abreast. A tail whose beads all declare the same file serializes on the hot-file cap regardless of what the graph permits. Decide which here:

- **Split it** when 3 or more leaves meant to run in parallel declare the same file and each edits a separate concern in it (its own functions, section or sub-module). Module roots and wiring files are the usual case. Create one leaf **`Split file: <path>`** with the flag triple if the split serves admitted work. In obligation mode record the ordering failure and direct check for each required dependency. It is a move-only, behavior-preserving split along those concerns: code moves to new files, re-exports keep every caller compiling, and no logic changes. Acceptance: it compiles, the suite is green, and behavior is unchanged. Add an edge from each of those leaves onto it (`bd dep add <leaf> <split>`, with `blocked-by <split-id>: consumes file split`), and point their files-touched hints at the new files.
- **Don't split** when the leaves change the same logic in the file. That is a semantic conflict a split cannot remove: give the logic to one owner bead the others depend on, or extract a `Seam contract:` bead. Don't split an append-only registry either (a module list, a route table, a variant enum): give its lines to one owner bead, or to the seam contract, which can declare every entry up front.

**Splitting a bead.** Every split moves scope out of one bead into another, and the graph hides the damage: a dependent left pointing at the wrong fragment surfaces nowhere. A split is not done until its dependents are re-pointed:

1. Enumerate the original bead's dependents: every bead whose blocking deps list its id, read from the bulk dump (`bd list --label sp:<root-epic-id> --all --json --limit 0`), not per-bead `bd show`.
2. For each dependent, name which fragment it now depends on. The artifact it consumes decides; "unchanged" is an explicit answer you record.
3. Apply the re-points (`bd dep remove <dependent> <original>`, `bd dep add <dependent> <fragment>`) for every dependent whose answer wasn't "unchanged", updating that dependent's `blocked-by <blocker-id>: consumes <artifact>` line to name the fragment.

**Integration sweep.** This structural task owns no implementation files itself: declare `size.files: []`, `size.interfaces: []`, `size.open_questions: []` and a positive count of its own acceptance items. It remains a structural leaf; do not charge it all its dependents' files. When the tree has two or more admitted leaves, use their existing integration acceptance. File one more bead titled `Integration sweep: <root goal, short>` with the flag triple, depending on every leaf task with `bd dep add <sweep> <leaf>` and, in its description, one line `blocked-by <leaf-id>: consumes all leaves (integration sweep)` per leaf. That artifact token is fixed for every sweep edge. If a sweep bead already exists for this root, adopt it and never file a second.

## Output contract

- `advisory` (optional) lists proposals left outside the runnable tree. In obligation mode, each new item gives its tracker ID and `obligation`. The shared item shape also has optional `edgeObligations` pairs of `blocker` and `obligation` for amendment plans.
- `edges` (optional) lists new dependencies. Each row gives `dependent`, `blocker`, `artifact`, and its own `obligation`. An `obligation` object has `requirement`, `failure`, and `directCheck`.

Return one JSON object and nothing else:

- `epic`: object (required)
  - `id`: string (required), the root epic's id
- `epicId`: string (required), the root epic's id again
- `drop`: array of strings (optional), a step-back pass only: the ids of the existing children its new decomposition drops (the engine closes each only while it is unstarted); omit it otherwise
- `items`: array (required), one entry per bead you filed under the root, in filing order. Each entry:
  - `title`: string (required)
  - `description`: string (required), the bead's description as filed
  - `blockedBy`: array of strings (required), the titles of the beads it is blocked by, empty when none
  - `size`: object (required), with all four fields required:
    - `files`: array of concrete repository-relative file paths created or changed, empty for the structural sweep
    - `criteria`: positive integer, the number of acceptance checklist items
    - `interfaces`: array of named public symbols, commands or endpoints added, empty when none
    - `open_questions`: array of unanswered design decisions, empty when none
  - `owns`: array of strings, the boundaries the bead owns: every file and exported symbol its work creates or changes, and every config field, interface or format it defines. The same names as its `owns:` line, one per entry. Omit when empty.
  - `consumes`: array of strings, the boundaries it uses that another bead in this tree owns, by the owner's exact names. A boundary that already exists outside the tree (the standard library, existing code, an abstraction the spec only extends) is not consumed: leave it out. Omit when empty.
  - `replaces`: array, one entry per stub the bead replaces with a real implementation. Omit when none. Each entry:
    - `stub`: string, the stub (a file or symbol, for example a function that returns ErrNotImplemented)
    - `tests`: array of strings, the test files or test names that assert the stub's behavior

The graph gate reads the tree back from the tracker, with each bead's metadata, never the descriptions: every boundary in a consumes list has exactly one owning bead, every consumer is blocked by that owner (directly or through a chain) and the owner never waits on its consumer, the tests in a `replaces` entry belong to no other bead, no promoted epic is a copy of a single task, no edge points at a superseded bead instead of its replacement, every task is under the root, and every `sp_needs` is met by `[ENVIRONMENT]`. Each item you return must match its bead's metadata. A result that breaks any of it is refused with one `gate:` line per break and how to fix each kind. Fix the tree with `bd` (an edge, an owner bead for a helper two beads need, a moved test; a file two beads change goes to one owner bead or a `Split file:` bead), bring the metadata and the lists in line with it, and return the result again. A `no-producer` boundary that already exists outside the tree is fixed by dropping it from `consumes` and `sp_consumes`, never by a bead that claims existing code. A repair returns the lists of every bead it changed. A bead it closed or renamed is returned under its old title with empty `owns`, `consumes` and `replaces`, so the old allocation is withdrawn.

## Admit work before tracker writes

When the input has `requireObligation: true`, before creating a required task or adding a dependency try the existing direct acceptance check. For a new design use a worked scenario where the current design fails the accepted requirement. Attest the required item with `obligation: {requirement, failure, directCheck}`. Name the person's accepted requirement by ID and name or quote it. Give the supported failure and state the check attempted first. Return each admitted task's tracker `id` in `items`. In `edges`, list each new required dependency as `{dependent, blocker, artifact, obligation}` with exact tracker IDs. The dependency evidence shows why that consumer's direct check fails without the producer or that ordering. Two admitted tasks can still be independent.

Return other proposals in the optional `advisory` string array. They enter neither the runnable tree nor its blocker edges. If the read-back reports stray changes from your attempt, remove the identified new edges and close the identified new unstarted tasks. Report any started or externally owned task for hand-back. Preserve prior accepted work and return the reconciled plan.
