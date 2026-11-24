# Prompt roast: approved application (user via vision, 2026-11-22)

Source: .scratch/pgr-superauto/report.md (holistic fixes per skill from line 61; conflicts at 3863; high-severity at 3876) and findings.json.

## A. High-severity edits (user: "this lgtm")
- Data-not-instructions markers for roast scouts' diff, PR and web inputs (F1245-F1258).
- The roast scout lane-filter contradiction (F1169, F1187), resolved by decision C1.
- Triage `domains: []` instead of the literal `none` (F998); check that lens-rosters and the Go side agree.
- The brainstorming caller-invoked stop point (F12) and its repeated approval gate (F9, F49).
- The decompose duplicate verify-elsewhere rule (F667).

## B. Scope filter (user: "sounds important to fix"; F160, conflict note F153-F286)
First confirm in Go what the workflow enforces. Ruling, given sw-i5xa: on obligation-enabled runs the eligible list decides; a Blocking finding is in scope when eligible, not always; an advisory finding can't enter through a cluster. State that once, inside the fenced prompt, and delete the superseded "Blocking always in scope" and cluster-propagation prose IF the workflow enforces eligibility. If the filter never receives the trailing section, say so before editing.

## C. The bulk (user: "ok lgtm")
The remaining holistic-fix edits, applied by pattern: one copy of each rule per file; incident history and legacy branches out of runtime text; model tier and effort out of prose and into dispatch config; done, wanted stops, write scope and read-only status stated early; deterministic counting and routing left to code where code already does it. Where an edit would change BEHAVIOUR, not just wording, or the roast marked a residual conflict: HOLD it and list it. Re-anchor against current fork main (sw-g8mv, sw-kors and sw-azmn landed after the roast ran); drop any edit whose target text is gone, and list it.

## Conflict decisions (user's words)
- C1, roast scouts: "Maybe something more neutral, more scout like, identify suspicious parts to investigate more. ... scouts are inherently built to overflag. its judges role to filter out things we don't care. and then graders." Scout prompts drop both the "assume it is flawed and prove it" stance and the finder-stage lane filters: a scout flags what looks suspicious, with the fact that made it so and what to check. Filtering for relevance and severity stays with the judges.
- C2, refusals: "each subagent task / step has a goal. the goal can not be worked around. step needs to finish in one of the sanctioned states. how it is achieved is up for grabs though." Prompts state the step's goal and its allowed end states. An agent may take another route to the goal; it may not skip the goal, report partial coverage as done, or invent an end state. vision's reading: an effect the harness or a person refused stays refused; if the goal can't be met without it, the step ends in its blocked or escalate state. Reject the roast's degrade-and-continue edits that conflict with this.

## D. Self-review and testing (F79-F816) (user: "ok", on vision's recommendation)
Replace blanket self-review steps with one bounded, named check per prompt that exercises the change and says when checking ends. Keep a self-check wherever it's the only gate before a commit (F233 notes one). Tests are for behaviour a requirement names, not for everything: soften blanket "TDD applies" and "with tests" to that, and add no testing mandate where none exists. This is BEHAVIOUR-CHANGING: its own commit with its own review. List each prompt where a self-review was removed and what downstream check covers it.

## E. The other six themes (vision's defaults; the user didn't object)
- Brainstorming approval gate: keep it, state it once.
- Where a rule's single copy lives: at its first point of use in the file.
- Model tier and effort lines: out of prompt prose, into dispatch config (say if any prompt's tier line is the only place the tier is set).
- Length caps on deliverables: replace with a named reader and purpose; keep a cap only where a parser or a context budget needs it.
- Inline vs load on demand: inline what a subagent can't load itself; move rarely used branches to referenced files only where the reader can load them.
- Refute seat: keeps seeing the earlier seats' verdicts it exists to challenge; an unsettled refutation may return UNVERIFIED instead of a forced verdict.
Edits under E that only move or dedupe text join commit C; any that change routing or outputs are listed for vision first.

## Driver cap
The super-auto driver cap returns to 70 if the edits bring it back under.

## Follow-up candidate (not now)
A separate grader step for over-building, if the wording fixes don't hold.
