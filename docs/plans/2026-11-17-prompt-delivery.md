# Plan: the engine delivers a unit's prompt and inputs itself, in bounded pages (2026-11-17)

Owner: main coordinator, prj/super-workflow. Design: vision tab.

Evidence:
- four delivery failures, each from a different harness limit: prompts cut in tool output; 8 KB
  part files read together with a large file, losing the finishing rules; and, after the move to a
  one-page prompt plus a body file, Hermes `read_file` clipping long lines of compact JSON in a
  29 KB review prompt, so a reviewer judged on partial evidence while the read check passed
  (e2e-flash REPORT-newcomer.md);
- the newcomer assessment ranks prompt delivery and whole-read verification as the top friction;
- research: super-workflow `docs/research/prompt-delivery/REPORT.md` (deep mode, 41 documents, 63
  judged claims; no live trials).

User direction (2026-11-16, vision pane): the engine delivers the prompt directly, paginated, with
a limited line width ("lgtm" on the variant below).

Repos: engine (delivery, adapters, checker), client (definitions that inline large inputs).

## Principle

Every failure came from trusting a harness tool to carry the prompt whole and checking afterwards.
The engine carries it instead, in pieces small enough for every route, and gates on what it can
actually observe. It says exactly that: "all required pages were fetched", never "the agent read
everything".

## A. Delivery

A1. **One channel.** `wf prompt <token>` prints page 1 of N. The required packet (the instruction
and its ordinary inputs) comes only through these pages. No file-read tool is in the path, and
`prompt.md` goes.

A2. **A calibrated envelope, not a constant.** The harness adapter supplies the page envelope:
bytes, physical lines and line width, each enforced separately and counting the page's own header
and footer. The research found no size that is safe everywhere (a Claude Code setting allows
shell output as low as 4,000 characters), so: 6 KiB and 150 lines where the adapter knows the
route allows it, about 3 KiB as the fallback for an unknown route, 100 columns in both.

A3. **Readable rendering; originals kept.** Inputs are rendered for reading: wrapped prose, one
record per line or per short block, no compact JSON. The original bytes of every input stay as an
artifact, so nothing is altered by presentation and a tool that needs the exact value has it.

A4. **The critical contract is on page 1 and again on the last page**: who the child is, the goal
in one paragraph, the list of pages and required references, and the finishing and failure
commands.

A5. **Each page names the next.** A page ends with the exact command for the next page, including
a short code printed only there. This keeps a cooperative child in sequence and makes a cut page
self-evident. It is not proof of reading, and the plan claims no more for it. To stop the old
failure of fetching everything in one looped command, a page requested sooner after the previous
one than a model turn could take (under half a second) is refused with "fetch one page per
command" and does not count.

A6. **Large references.** An input over a declared size (default 4 pages) is not inlined. The
packet lists it as a reference with a section index, and `wf read <ref> --page N` serves it under
the same envelope. The definition marks each reference required or optional; required sections
count in the gate, and an optional one is described honestly as optional.

## B. The gate

B1. The engine records each page and section fetch against the run, unit, attempt and child, for
one immutable revision of the packet (a digest). `validate` and `done` are refused while a
required page is missing, naming the missing pages and the command to fetch the first; `failed`
is always available. A re-fetch is idempotent. Coverage never moves between children or
revisions.

B2. **What is reported.** `status`, `explain` and the report say "N of N required pages fetched".
Where an adapter can read what reached the model after the harness's own truncation, it checks
the pages there and reports that boundary; where it can't (the research found Codex rollouts keep
full payloads while live history is truncated), the report says only "fetched". The old
transcript read check (path or first-preview evidence) is removed.

## C. Keeping packets small

C1. `wf check` reports the page count of every state's rendered prompt over the harvested corpora
and the checker's fixtures, and fails a state whose required packet exceeds a declared budget
(default 8 pages) without a reason. A large compulsory packet is a reason to split the unit or to
make an input a reference, not to summarise.

C2. Client migration: the definitions that inline evidence tables, specs or findings lists move
them to references or to compact row rendering. The 29 KB review prompt is the first.

## D. Trial before the switch

The research ran no live model. Before A replaces today's delivery, e2e-flash runs a trial on the
reference workflow with delivery behind a switch, on Hermes flash, Claude Haiku and Codex terra:
- fixtures of 30 KiB and 100 KiB with one constraint that matters on the first, a middle and the
  last page, plus minified JSON and non-ASCII input;
- measured per model: fetch calls, retries, wall time, tokens, constraints missed, refusals at the
  gate and whether the child recovered, and any batched fetch;
- the same fixtures through today's body-file delivery as the baseline.
The switch is made if no model misses more constraints than the baseline and the gate's refusals
are repaired in place. The page sizes in A2 are set from what the trial shows.

## Order and size

A and B behind a switch, then D, then the default flips and C follows. About one session for A
and B; the trial is an afternoon of cheap runs.

## Done means

- A 30 KiB packet reaches a flash child in at most the calculated page count with no constraint
  missed in three of three trial runs, on each of the three harnesses.
- No definition in the fork has a state over the page budget without a reason.
- The newcomer rerun does not list prompt delivery among its frictions.
