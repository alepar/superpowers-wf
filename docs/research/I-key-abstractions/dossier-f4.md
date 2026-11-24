# Dossier F4: What comparable agentic development systems do at the architecture step

This dossier is a derived reading artefact, not an original source. Each finding is one registered
claim with the exact passage that supports it. Labels separate empirical studies from guidance and
opinion.

## Summary

Comparable systems fall into three groups. Spec-driven tools (Spec Kit, Kiro) emit a design document plus data model and contracts before tasks; Spec Kit alone pairs this with explicit simplicity and anti-abstraction gates that require a written justification for extra structure. BMAD narrows its architecture document to decisions on which independently built units could choose incompatibly, and says most changes need no architecture step. Parallel-agent write-ups (Cursor, Anthropic's compiler build) coordinate through tasks, locks and tests, not through an interface-design stage. Reported failures are consistent: heavy spec workflows are overkill for small changes, produce a review burden, and agents both ignore and over-follow the instructions; role pipelines shift failures from design to verification.

## Facet Questions and Scope

<!-- facet: F4 -->

What do comparable agentic development systems do between specification and task decomposition, and what is reported to work and to fail?

## Source Groups and Findings

### Empirical studies

- In MetaGPT's ablation, adding Architect to Engineer+Product raised executability from 2.0 to 2.5 and cut revisions from 6.5 to 4.0, at $1.059 to $1.204 [31]. <!-- claim: 05a125c7ac4f1f3f; evidence: e95a94eb437b0b2d; source: 9d8eee023d0e4fd5 -->
  > "Engineer Product Architect Project #Agents #Lines Expense Revisions Executability  ✓ ✗ ✗ ✗ 1 83.0 $ 0.915 10 1.0  ✓ ✓ ✗ ✗ 2 112.0 $ 1.059 6.5 2.0  ✓ ✓ ✓ ✗ 3 143.0 $ 1.204 4.0 2.5  ✓ ✓ ✗ ✓ 3 205.0 $ 1.251 3.5 2.0  ✓ ✓ ✓ ✓ 4 191.0 $ 1.385 2.5 4.0" (Table 3)
- In MAST, MetaGPT had 60-68% fewer failures than ChatDev in failure categories FC1 and FC2 but 1.56x more failures in FC3 [6]. <!-- claim: 0e90de583cacdea8; evidence: b788dde393424470; source: 499f551e99ad3181 -->
  > "MetaGPT generally outperforms ChatDev by having 60-68% less failure in FC1 and FC2, it has 1.56x more FC3 failure than ChatDev." (§5.1)

### Vendor guidance and tool documentation

- Spec Kit's plan template carries a Simplicity Gate (at most 3 projects, no future-proofing) and an Anti-Abstraction Gate (use the framework directly, single model representation) [34]. <!-- claim: 67359fb160c03ab1; evidence: 3e654bf08dc86751; source: 4344399fa750f0a4 -->
  > "#### Simplicity Gate (Article VII)  - [ ] Using ≤3 projects? - [ ] No future-proofing?  #### Anti-Abstraction Gate (Article VIII)  - [ ] Using framework directly? - [ ] Single model representation?" (Constitutional Compliance Through Gates)
- In Spec Kit, if a simplicity or anti-abstraction gate fails, the LLM must document why in a Complexity Tracking section [34]. <!-- claim: 3ad13ab0bb40efda; evidence: d84872a46a198543; source: 4344399fa750f0a4 -->
  > "These gates prevent over-engineering by making the LLM explicitly justify any complexity. If a gate fails, the LLM must document why in the "Complexity Tracking" section, creating accountability for architectural decisions." (Constitutional Compliance Through Gates)
- Spec Kit also has an Integration-First Gate requiring contracts defined and contract tests written before implementation [34]. <!-- claim: ba8d7329edfb260f; evidence: d8382acde3002feb; source: 4344399fa750f0a4 -->
  > "#### Integration-First Gate (Article IX)  - [ ] Contracts defined? - [ ] Contract tests written?" (Phase -1 Gates)
- Spec Kit's task step derives tasks from plan.md, data-model.md, contracts/ and research.md and marks independent tasks [P] [34]. <!-- claim: edce844d2964a6ba; evidence: 8be01509566d6cf8; source: 4344399fa750f0a4 -->
  > "1. **Inputs**: Reads `plan.md` (required) and, if present, `data-model.md`, `contracts/`, and `research.md` 2. **Task Derivation**: Converts contracts, entities, and scenarios into specific tasks 3. **Parallelization**: Marks independent tasks `[P]` and outlines safe parallel groups" (The /speckit.tasks Command)
- The current plan template's Complexity Tracking table gives a 4th project and the Repository pattern as examples of violations to justify [35]. <!-- claim: f8c2d735f2d737a3; evidence: 835ee11b745d6d68; source: 2e17504fc9fe793f -->
  > "| [e.g., 4th project] | [current need] | [why 3 projects insufficient] | | [e.g., Repository pattern] | [specific problem] | [why direct DB access insufficient] |" (Complexity Tracking)
- Kiro's design.md contains architecture and components, sequence diagrams, data models and interfaces, stack, error handling and testing strategy; no simplicity rule is listed [37]. <!-- claim: c186c40853ee0268; evidence: e0f79c7f16ba2df1; source: 40befda3a857a3fd -->
  > "*   System architecture and components *   Sequence diagrams showing interactions *   Data models and interfaces *   Technology stack recommendations *   Error handling approach *   Testing strategy" (What's generated)
- Kiro's own docs say Feature Specs are not ideal for bug fixes or exploratory coding [36]. <!-- claim: 2de7f922ababba5a; evidence: 819cf22b880f9f88; source: 9e7d52a4bdb8244d -->
  > "*   Bug fixes (use Bugfix Specs instead) *   Exploratory coding without clear goals" (Not ideal for)
- BMAD's architecture 'spine' document admits only decisions on which independently built units could choose incompatibly [38]. <!-- claim: 7affa52cfd13d2bc; evidence: 15320fa765c7f0f9; source: 49df408b2e8262a4 -->
  > "One test decides what belongs: if two units built this independently, could they choose incompatibly? A decision goes in only when the answer is yes, the call is non-obvious, and it is a real trade-off." (bmad-architecture)
- BMAD docs state most changes need neither a UX nor an architecture step [38]. <!-- claim: 257a68742d9e5e50; evidence: 9f412521e6c75afa; source: 49df408b2e8262a4 -->
  > "Use this page to decide whether the work needs UX or architecture before stories are planned. Most changes need neither." (Design UX and Architecture)
- BMAD justifies its architecture step by collisions between independently built epics (REST vs GraphQL, naming, auth) [38]. <!-- claim: 8bea44894068cbe4; evidence: 84c46636c193e72e; source: 49df408b2e8262a4 -->
  > "When several epics or agents build against the same system, each makes its own defensible choice, and the choices collide: REST here and GraphQL there, `snake_case` meeting `camelCase`, session cookies against JWT." (bmad-architecture)

### Engineering write-ups

- Aider's architect/editor split with o1-preview architect reached 85% on its code-editing benchmark [40]. <!-- claim: 01229431d463da0d; evidence: 8d9ed408907f4470; source: ef8032e2ac681eec -->
  > "Using o1-preview as the Architect with either DeepSeek or o1-mini as the Editor produced the SOTA score of 85%." (Intro)
- In Cursor's design, planners continuously explore the codebase and create tasks, and can spawn sub-planners [9]. <!-- claim: 1a816cf8a45cf8c6; evidence: deda127f93a0579b; source: 8b8b74bdb5b3ac0f -->
  > "*   **Planners** continuously explore the codebase and create tasks. They can spawn sub-planners for specific areas, making planning itself parallel and recursive." (Planners and workers)
- Cursor reports too little structure causes conflict and drift and too much creates fragility [9]. <!-- claim: 4bfce167814e349f; evidence: 30cac75b1f634896; source: 8b8b74bdb5b3ac0f -->
  > "The right amount of structure is somewhere in the middle. Too little structure and agents conflict, duplicate work, and drift. Too much structure creates fragility." (What we've learned)
- In Anthropic's 16-agent compiler build the human specified only high-level design (an SSA IR) and left detail to the agents [41]. <!-- claim: 46d4b90c046b7346; evidence: 2ce673d2b5de128d; source: de02c29beeb748f9 -->
  > "While I specified some aspects of the design (e.g., that it should have an SSA IR to enable multiple optimization passes) I did not go into any detail on how to do so." (Opus 4.6 section)
- In Anthropic's parallel compiler build, an agent takes a lock on a task by writing a text file to a current_tasks directory [41]. <!-- claim: dd26a02a4b9d85f8; evidence: 58c743c6c4681351; source: de02c29beeb748f9 -->
  > "Claude takes a "lock" on a task by writing a text file to current_tasks/" (Parallel design)
- Anthropic's compiler write-up says the task verifier must be nearly perfect, because otherwise the agent will solve the wrong problem [41]. <!-- claim: 3050ecead5e05513; evidence: 1536c477635a4293; source: de02c29beeb748f9 -->
  > "Claude will work autonomously to solve whatever problem I give it. So it’s important that the task verifier is nearly perfect, otherwise Claude will solve the wrong problem." (Verifier)

### Practitioner opinion

- An aggregator article reports a study in which cutting the spec to a bare user story raised cost by 29.7% without a credible change in success [43]. <!-- claim: f555f9f07f2ec586; evidence: 8eccd8424f871d93; source: ed30392eadf5bbd0 -->
  > "cutting the spec to a bare user story raised the cost by 29.7% without a credible change in success." (Scenarios, not prose)

## Counterevidence and Disagreements

Passages the retrieval worker recorded as running against the facet's leading position:

- In the Thoughtworks trial, the number of steps Spec Kit took and markdown files it created for review felt like overkill for the size of the problem [25]. <!-- claim: 925dc8e8f82bacfd; evidence: 9c38d1d16700a398; source: 3fea5085ad0bc272 -->
  > "With the amount of steps spec-kit took, and the amount of markdown files it created for me to review, this again felt like overkill for the size of the problem." (Spec-kit trial)
- The Thoughtworks author reports markdown-review burden as a core cost of SDD tools [25]. <!-- claim: 4d15401e8aa18fa2; evidence: 370ef858cc3ebab3; source: 3fea5085ad0bc272 -->
  > "To be honest, I’d rather review code than all these markdown files. An effective SDD tool would have to provide a very good spec review experience." (Reviewing markdown over reviewing code?)
- Agents were seen both ignoring instructions and over-following them, including a constitution article, in spec-kit [25]. <!-- claim: fd5ea73e5619d33a; evidence: ec473a8d435a0aa8; source: 3fea5085ad0bc272 -->
  > "But I didn’t only see examples of ignoring instructions, I also saw the agent go way overboard because it was too eagerly following instructions (e.g. one of the constitution articles)." (False sense of control?)
- Agentless reached 32.00% on SWE-bench Lite at $0.70, above all open-source agents at submission [42]. <!-- claim: 14d7ce1a43d5acaf; evidence: 06c32cc72b45db9b; source: 8884956ecd54ad5e -->
  > "the simplistic Agentless is able to achieve both the highest performance (32.00%, 96 correct fixes) and low cost ($0.70) compared with all existing open-source software agents at the time of paper submission!" (Abstract)

## Methodological Limits and Open Gaps

Most of this dossier is vendor documentation describing intent, not measured outcomes. Primary documentation for OpenSpec, Tessl, Agent OS, Devin, OpenHands and the plan modes of several tools was not fetched. The figures attributed to an aggregator article are secondary and were not checked against the underlying preprints. No study isolates the effect of an architecture step on parallel decomposition.

Source notes:

- [6] empirical: MAST taxonomy from 150 annotated traces (kappa 0.88), 14 failure modes; larger LLM-judged dataset across 7 MAS frameworks.
- [9] engineering-writeup: Vendor write-up of experiments with hundreds of concurrent agents on one project; qualitative lessons on coordination structures.
- [25] engineering-writeup: Hands-on trial of three spec-driven tools on small tasks; practitioner assessment, no sample beyond her own trials.
- [31] empirical: ICLR 2024. Role ablation on the SoftwareDev benchmark (Engineer only up to Engineer+Product+Architect+Project manager); sample size of ablation not verified from the retrieved text.
- [34] vendor-guidance: Spec Kit's own methodology doc; contains the constitution articles and Phase -1 gates verbatim.
- [35] vendor-guidance: Current plan template on main: Constitution Check, Complexity Tracking, plan-step output files.
- [36] vendor-guidance: Kiro docs: workflow variants and fit guidance.
- [37] vendor-guidance: Kiro docs: what design.md contains.
- [38] vendor-guidance: BMAD docs on when to run the architecture step and what the architecture 'spine' holds.
- [40] engineering-writeup: Aider's benchmark results for architect/editor model pairs on its code-editing benchmark.
- [41] engineering-writeup: Anthropic write-up: 16 parallel agents with lock files and test suites; ~100,000-line compiler.
- [42] empirical: SWE-bench Lite comparison of a fixed three-phase pipeline to autonomous agents.
- [43] practitioner-opinion: Secondary aggregator of 2026 preprints on SDD; numbers are the aggregator's reports of other studies, not primary.

## Bibliography

[6] [Why Do Multi-Agent LLM Systems Fail?](https://arxiv.org/abs/2503.13657)
[9] [Scaling long-running autonomous coding](https://cursor.com/blog/scaling-agents)
[25] [Understanding Spec-Driven-Development: Kiro, spec-kit, and Tessl](https://martinfowler.com/articles/exploring-gen-ai/sdd-3-tools.html)
[31] [MetaGPT: Meta Programming for a Multi-Agent Collaborative Framework](https://arxiv.org/abs/2308.00352)
[34] [Specification-Driven Development (spec-driven.md)](https://raw.githubusercontent.com/github/spec-kit/main/spec-driven.md)
[35] [Spec Kit plan-template.md](https://raw.githubusercontent.com/github/spec-kit/main/templates/plan-template.md)
[36] [Kiro Feature Specs](https://kiro.dev/docs/specs/feature-specs/)
[37] [Kiro Requirements-First feature specs](https://kiro.dev/docs/specs/feature-specs/requirements-first/)
[38] [BMad Method: Design UX and Architecture](https://docs.bmad-method.org/plan/design-ux-and-architecture/)
[40] [Separating code reasoning and editing (Aider architect mode)](https://aider.chat/2024/09/26/architect.html)
[41] [Building a C compiler with a team of parallel Claudes](https://www.anthropic.com/research/building-c-compiler)
[42] [Agentless: Demystifying LLM-based Software Engineering Agents](https://arxiv.org/abs/2407.01489)
[43] [Does Spec-Driven Development Work? What the Research Says](https://specroot.io/notes/does-spec-driven-development-work/)
