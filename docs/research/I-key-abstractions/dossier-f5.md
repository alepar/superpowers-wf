# Dossier F5: Interface contracts as the coordination mechanism for parallel work

This dossier is a derived reading artefact, not an original source. Each finding is one registered
claim with the exact passage that supports it. Labels separate empirical studies from guidance and
opinion.

## Summary

For human teams the classic finding is double-edged: interfaces let people work in isolation, and incomplete interface specifications let teams build on different assumptions that surface only at integration. For agents the same pattern is now measured: two agents integrate far worse than one as specification detail is removed, restoring the full specification recovers the single-agent ceiling, and a harness that records and checks interface commitments outperforms free-form messaging. The counter-position is also measured or reported: on real merged pull-request pairs semantic interference was almost absent, and several teams prefer frequent merging, single-threaded writes or planner-issued tasks to agreed contracts. The cost of a wrong early interface is known for published APIs (breaking releases are common and break affected clients) but not for a contract fixed inside one parallel build.

## Facet Questions and Scope

<!-- facet: F5 -->

What does the evidence say about interface contracts as the coordination mechanism for parallel implementation, and about the cost of getting them wrong early?

## Source Groups and Findings

### Empirical studies

- In a multi-site product, incomplete interface specifications let teams proceed on different assumptions that surfaced only at integration [1]. <!-- claim: b5d1f6505a0e0baf; evidence: d6f2e277656dde51; source: 3b0934f189b46df0 -->
  > "In many cases, the incomplete specifications allowed the developers to proceed with different assumptions about what the other components were doing, and it was not until the initial attempts to make the pieces work together that these alternate assumptions were exposed." (4.1.2 Interface Specifications)
- APIs act as contracts that let developers work independently in isolation [2]. <!-- claim: aacc9b180bea592f; evidence: af6413e3df3a819e; source: 8434923f45730e4e -->
  > "APIs serve as contracts among stakeholders, reifications of organizational boundaries, and as a common language among software developers. In these ways, APIs support developers collaborating on a common project yet allow them to work independently in isolation." (Introduction)
- Where coordination requirements match communication paths, tasks resolve faster (shorter resolution time) [3]. <!-- claim: 31671edb92307012; evidence: 4b6944b600eb57ad; source: 288ade8083b2c392 -->
  > "Structural congruence is associated with shorter devel-opment times suggesting that when coordination requirements are contained within a formal team and appropriate communication paths exists, task performance increases." (Results, Model II)
- Two coding agents on independently implementable features achieve about 30% lower success than one agent doing both [4]. <!-- claim: 05b952aa3fe6627a; evidence: aa0f0ccb02ae5934; source: e6955152a11a3956 -->
  > "agents achieve on average 30% lower success rates when working together compared to performing both tasks individually" (Abstract)
- CooperBench success falls monotonically as the number of cooperating agents rises from 2 to 4 [4]. <!-- claim: 1110ab95d4c301c2; evidence: 91287ad01b229390; source: e6955152a11a3956 -->
  > "performance drops from 68.6% with 2 agents to 46.5% with 3 agents and further to 30.0% with 4 agents on the tasks" (Scaling section)
- In MAST, proceeding on wrong assumptions rather than asking is a 6.8% failure mode within inter-agent misalignment [6]. <!-- claim: a280e04a58bd5593; evidence: d2220b1ceddde209; source: 499f551e99ad3181 -->
  > "proceeding with wrong assumptions instead of seeking clarification (FM-2.2, 6.80%)" (Insight 2 (FC2))
- As specification detail is stripped from docstrings to bare signatures, two-agent class integration accuracy falls from 58% to 25% versus 89% to 56% for one agent [11]. <!-- claim: d06ca0f09ad7ff01; evidence: 5d6dbda75d3afeea; source: 2515a5071b87ba3e -->
  > "two-agent integration accuracy drops from 58% to 25% as detail is removed, while a single-agent baseline degrades more gracefully (89% to 56%)" (Abstract)
- Restoring the full specification recovered single-agent accuracy; conflict reports did not help [11]. <!-- claim: ef1a26546c65b7a0; evidence: 989abb7d82b3e56f; source: 2515a5071b87ba3e -->
  > "restoring the full specification alone recovers the single-agent ceiling (89%), while providing conflict reports adds no measurable benefit." (Abstract)
- On constructed interface-change tasks parallel patches interfered in 97% of runs, and a message describing the other change recovered 82% [12]. <!-- claim: fe0499e23aec5940; evidence: d575b262d36d8afe; source: 493a729891bdb057 -->
  > "On constructed tasks using 12 Django helpers, interference occurred in 97% of runs. A message describing the completed concurrent change recovered 82% of runs." (Abstract)
- Brun et al. found that conflicts in open-source systems are frequent and persistent and appear as build and test failures as well as overlapping textual edits [13]. <!-- claim: ade04cd697a10246; evidence: 9ce5415e80b5a1b3; source: a56392870169b7a4 -->
  > "First, a study of open-source systems establishes that conflicts are frequent, persistent, and appear not only as overlapping textual edits but also as subsequent build and test failures." (Abstract)
- In three projects 76% of merges were clean, 16% textual conflicts, 1% build failures, 6% test failures [13]. <!-- claim: 30684019ddfd611b; evidence: 56219260d2d65464; source: a56392870169b7a4 -->
  > "76% of merges completed cleanly, 16% of merges re-sulted in a textual conflict (T EXTUAL 8), 1% of merges resulted in a build failure (B UILD 8), and 6% of merges resulted in a test failure (T EST 8)." (Section 3 (Git, Perl5, Voldemort))
- Ochoa et al. found that 20.1% of non-major releases are breaking [16]. <!-- claim: 2e51031c69c689c3; evidence: b1fc8ae7b6eb1c1b; source: 8c0ed7394cf6be49 -->
  > "20.1% of non-major releases are breaking, being a potential threat to their clients." (Results)
- The AECP authors state that when interface agreements between coding agents are shared only as context, deviations from them may go undetected [80]. <!-- claim: 9b4dff3330b45401; evidence: 63c13e7e3f903b47; source: 5e2306a3cada3a37 -->
  > "exchanged information often serves only as context, leaving individual agents to interpret it and incorporate it into subsequent work. Consequently, shared findings may go unused and deviations from interface agreements may go undetected" (Abstract)
- AECP improved average test pass rate by 28.2% and reduced average wall time by 16.5% relative to an agent team using free-form inter-agent messages [80]. <!-- claim: 0bebb13e642296f5; evidence: d361eaa7fe7aedda; source: 5e2306a3cada3a37 -->
  > "AECP improves average test pass rate by 28.2% and reduces average wall time by 16.5% relative to an agent team using free-form inter-agent messages." (Abstract)

### Engineering write-ups

- The CooperBench authors report that the improvement from giving agents shared git access was not statistically significant and did not come close to closing the coordination gap [5]. <!-- claim: 1dfb6fea5a12ff64; evidence: ab95b9332d5f8532; source: f23ce3744eebc564 -->
  > "However, this improvement is not statistically significant on our benchmark, or anywhere close to closing the coordination gap." (Marginal Improvement)

### Practitioner opinion

- With a provider-defined contract and naive consumer coupling, a contract change forces all consumers to change at once [15]. <!-- claim: 67fb0b9d37e969db; evidence: 25914755435916cc; source: 7e40aa0f354a6ade -->
  > "The ProductSearch service in this respect cannot evolve independently of its consumers: provider and consumers must all jump at the same time." (Provider contracts)

## Counterevidence and Disagreements

Passages the retrieval worker recorded as running against the facet's leading position:

- Stable specifications help but cannot replace spontaneous communication for unpredictable aspects of a project [1]. <!-- claim: 92f45eb7a33ba77e; evidence: 7210093b537c6726; source: 3b0934f189b46df0 -->
  > "The results imply that multi-site development can benefit to some extent ti-om stable plans, processes, and specifications. The inherently unpredictable aspects of projects, however, require communication channelsthat can be invoked spontaneously, by developers, as needed." (Abstract)
- The same API-enabled isolation hindered some collaboration across teams [2]. <!-- claim: 13ca9edca4ca15f6; evidence: b526d2ce2bc99a28; source: 8434923f45730e4e -->
  > "there is a surprising side effect we observed, that the isolation hinders some forms of collaboration, particularly among members of different teams." (Introduction)
- Cognition's 2026 position: multi-agent works best with single-threaded writes [8]. <!-- claim: 188edbff1217fd6b; evidence: 89a8021963ec75c3; source: 93870f1cf619337d -->
  > "multi-agent systems work best today when writes stay single-threaded and the additional agents contribute intelligence rather than actions." (What We Know Today)
- Cursor's working design had workers not coordinate with each other, with planners creating the tasks [9]. <!-- claim: 62d6087a322d6a30; evidence: 5e5b5d5e69f370b0; source: 8b8b74bdb5b3ac0f -->
  > "pick up tasks and focus entirely on completing them. They don't coordinate with other workers or worry about the big picture." (Planners and workers)
- Cursor dropped a dedicated integrator role because workers could resolve conflicts themselves [9]. <!-- claim: 6117769cf91193ec; evidence: cfea3d68bb8d1b07; source: 8b8b74bdb5b3ac0f -->
  > "We initially built an integrator role for quality control and conflict resolution, but found it created more bottlenecks than it solved. Workers were already capable of handling conflicts themselves." (Lessons)
- On real merged Django PR pairs, semantic interference was nearly absent (1 of 834 runs) [12]. <!-- claim: 1b40b815839c0837; evidence: 98a8bc9880203292; source: 493a729891bdb057 -->
  > "Among 834 runs on 417 mined Django pairs, only one showed interference after correcting the grading procedure." (Abstract)
- DORA survey research associates daily merging and few branches with higher delivery performance [17]. <!-- claim: d7d85fb8026ebdc5; evidence: dc037d4b37d0e978; source: 4a35c7b8ffe85b2b -->
  > "teams achieve higher levels of software delivery and operational performance (delivery speed, stability, and availability) if they follow these practices: * Have three or fewer active branches in the application’s code repository. * Merge branches to trunk at least once a day. * Don’t have code freezes and don’t have integration phases." (Trunk-based development)

## Methodological Limits and Open Gaps

The agent studies use constructed tasks (class-level integration, synthetic interface changes); the one test on real pull-request pairs found almost no interference, so the size of the problem in ordinary decompositions is unknown. No study prices a wrong early interface in a parallel agent build. Baldwin and Clark's design-rules text was blocked. The merge-conflict studies are human-only and predate agents.

Source notes:

- [1] empirical: Qualitative case study of a multi-site (UK/Germany/US) Lucent telecom product integration; interviews and observation.
- [2] empirical: Grounded-theory field study (observation, interviews) of one industrial project using APIs between teams.
- [3] empirical: Regression on 2375 multi-team modification requests from the first four releases of a commercial product; congruence measures vs resolution time.
- [4] empirical: 600+ paired-feature tasks over 12 libraries, 4 languages; two agents each implement a feature independently, compared with solo baseline.
- [5] engineering-writeup: Follow-up experiment giving CooperBench agents a shared git repo.
- [6] empirical: MAST taxonomy from 150 annotated traces (kappa 0.88), 14 failure modes; larger LLM-judged dataset across 7 MAS frameworks.
- [8] engineering-writeup: Cognition follow-up reporting patterns that work: parallel contributors of intelligence, single-threaded writes.
- [9] engineering-writeup: Vendor write-up of experiments with hundreds of concurrent agents on one project; qualitative lessons on coordination structures.
- [11] empirical: 51 class-generation tasks, two Claude models, three runs; spec detail progressively stripped, two-agent vs single-agent accuracy.
- [12] empirical: 'stale' benchmark: 834 runs on 417 mined Django PR pairs plus constructed tasks on 12 Django helpers.
- [13] empirical: Study of nine open-source systems, 3.4 MLOC, 550,000 development versions; classifies textual, build and test conflicts.
- [15] practitioner-opinion: martinfowler.com article; pattern description, no empirical data.
- [16] empirical: External replication of Raemaekers et al. on a larger Maven Central corpus with a static analysis tool (Maracas).
- [17] vendor-guidance: Capability page summarizing DORA State of DevOps survey findings (2016, 2017).
- [80] empirical: preprint; leader-worker agent team with contract artifacts screened by the harness; three repo-level benchmarks

## Bibliography

[1] [Splitting the Organization and Integrating the Code: Conway's Law Revisited](https://herbsleb.org/web-pubs/pdfs/herbsleb-splitting-1999.pdf)
[2] [How a Good Software Practice Thwarts Collaboration: The Multiple Roles of APIs in Software Development](https://www.ics.uci.edu/~redmiles/publications/C054-deSRC+04.pdf)
[3] [Socio-Technical Congruence: A Framework for Assessing the Impact of Technical and Work Dependencies on Software Development Productivity](https://herbsleb.org/web-pubs/pdfs/cataldo-socio-2008.pdf)
[4] [CooperBench: Why Coding Agents Cannot be Your Teammates Yet](https://arxiv.org/abs/2601.13295)
[5] [The Curious Case of Miscoordination (CooperBench blog, git update)](https://cooperbench.com/blog/the-curious-case-of-miscoordination)
[6] [Why Do Multi-Agent LLM Systems Fail?](https://arxiv.org/abs/2503.13657)
[8] [Multi-Agents: What's Actually Working](https://cognition.com/blog/multi-agents-working)
[9] [Scaling long-running autonomous coding](https://cursor.com/blog/scaling-agents)
[11] [The Specification Gap: Coordination Failure Under Partial Knowledge in Code Agents](https://arxiv.org/abs/2603.24284)
[12] [Passes Alone, Fails Together: Benchmarking Semantic Coordination in Parallel LLM-Agent Development](https://arxiv.org/abs/2609.25396)
[13] [Proactive Detection of Collaboration Conflicts](https://people.cs.umass.edu/~brun/pubs/pubs/Brun11fse.pdf)
[15] [Consumer-Driven Contracts: A Service Evolution Pattern](https://martinfowler.com/articles/consumerDrivenContracts.html)
[16] [Breaking bad? Semantic versioning and impact of breaking changes in Maven Central](https://pure.tue.nl/ws/files/199634997/Ochoa2022_Article_BreakingBadSemanticVersioningA.pdf)
[17] [DORA capability: Trunk-based development](https://dora.dev/capabilities/trunk-based-development/)
[80] [AECP: Artifact-Exclusive Communication Protocol for Multi-Agent Code Generation](https://arxiv.org/abs/2610.06481)
