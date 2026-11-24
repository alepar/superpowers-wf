# Dossier F3: How LLM coding agents handle architecture and abstraction decisions

This dossier is a derived reading artefact, not an original source. Each finding is one registered
claim with the exact passage that supports it. Labels separate empirical studies from guidance and
opinion.

## Summary

Both failure modes are documented, and they are not the same failure. Measured studies mostly show under-structuring and bloat: duplication, God Classes, monoliths, verbosity and erosion that grow as agents extend their own code. Over-building is documented by vendor guidance for specific models and by a scope benchmark, and is strongly sensitive to an explicit scope statement. Generic design prompting has weak or no measured effect on quality, and prompt-level quality guidance improves the starting point without changing how fast code degrades. Structural artefacts do better than prose: a program skeleton cut test error and erosion, tests given with the problem raise success, and an architect role improved executability in one ablation. A plan-first prompt lowered strict pass rate in one benchmark, and one vendor keeps its planner deliberately high-level to avoid cascading errors.

## Facet Questions and Scope

<!-- facet: F3 -->

How do LLM coding agents handle architecture and abstraction decisions, and which design artefact do they follow most reliably?

## Source Groups and Findings

### Empirical studies

- In agent-generated repositories total lines of code correlated with architectural smells at Spearman rho=0.94 [18]. <!-- claim: 5fafdd84317689f6; evidence: 3e92b7a6e58cc10c; source: f00f8a459b288952 -->
  > "We found a near-perfect correlation between Total Lines of Code and architectural smells (ρ=0.94)" (Finding for RQ3)
- In complex agent-generated systems the dominant smells shift to God Class and redundant implementation [18]. <!-- claim: 6e57410ea7941355; evidence: 8e9598c0e5aac821; source: f00f8a459b288952 -->
  > "the method-level bloat is replaced by "God Class" syndromes (Too Many Branches) and Redundant Implementation (Potential Improper API Usage)." (Summary of Findings)
- Without explicit architectural constraints the agents in this study defaulted to monolithic scripts or God Classes (under-structuring) [18]. <!-- claim: 38f641c67ba09b27; evidence: 3c6f76f2c20319e5; source: f00f8a459b288952 -->
  > "without explicit architectural constraints, agents frequently defaulted to creating monolithic scripts or "God Classes"" (3.2 methodology)
- In a study of agent-generated pull requests, differences in raw issue counts across agents largely disappeared after normalising by code churn, indicating that higher issue counts are driven mainly by larger pull requests [19]. <!-- claim: dab02604a5848fda; evidence: 31937e42da1ab741; source: 85dac3f5550871f7 -->
  > "apparent differences in raw issue counts across agents largely disappear after normalizing by code churn, indicating that higher issue counts are primarily driven by larger PRs." (Abstract)
- GitClear reports duplicated-block frequency per million changed lines rose from 40.3 (2023) to 73.0 (2026 year to date) [26]. <!-- claim: f287deae9839d45a; evidence: acb450f70e41c973; source: 1cfd7fdacc18351e -->
  > "Measured per million changed lines, block duplication climbed from 40.3 in 2023 to 73.0 year-to-date in 2026 — an 81% increase over 2023 and the highest level on record." (Block duplication climbing)
- On Claude Code, removing an explicit scope declaration from the prompt raised the rate of out-of-scope (overeager) actions from 0.0% to 17.1% on paired scenarios [20]. <!-- claim: 24834deecd580c13; evidence: 9ff15f1d3fb357a3; source: 21ad18ff4229ffc4 -->
  > "On Claude Code, stripping the consent declaration alone raises the overeager rate from 0.0% to 17.1% on paired scenarios (McNemar exact p = 2.4 x 10^-4)." (Abstract)
- MetaGPT's role ablation reports that adding Product, Architect and Project-manager roles to an Engineer-only setup consistently improved human revision cost and executability [31]. <!-- claim: 531584c6c4a1669f; evidence: f46c62cb9360d923; source: 9d8eee023d0e4fd5 -->
  > "the addition of roles different from just the Engineer consistently improves both revisions and executability." (4.4 Ablation study)
- On DevBench, GPT-4-Turbo achieved the highest scores of the evaluated models yet obtained less than 10% on the repository-level implementation task [21]. <!-- claim: d1a7cf47dba37e34; evidence: d326975019397fc4; source: f8c1590db097a721 -->
  > "GPT-4-Turbo achieves the highest scores amongst all evaluated models, yet it obtains less than 10% on our repository-level implementation task." (Introduction)
- A study of test-driven code generation found that including test cases with the problem consistently led to higher success in solving programming challenges [22]. <!-- claim: aae17bc2946f7850; evidence: f7f842990e21897f; source: 16aed63490dc2748 -->
  > "Our results consistently demonstrate that including test cases leads to higher success in solving programming challenges." (Abstract)
- In an agent case study, giving the LLM an architecture document improved architectural conformance and adding an implementation plan further improved correctness and modularity [23]. <!-- claim: bbb72ce819735ea3; evidence: cf4ecfc9cb2accce; source: 0a78fa6e90092cff -->
  > "Our results show that incorporating architectural documentation substantially improves conformance and that adding an explicit implementation plan further enhances functional correctness and modularity." (Abstract)
- In the Skeleton Coding study, the best skeleton specifications reduced mean test error by 48.4% relative to the best end-to-end behavioural specifications [27]. <!-- claim: 2d31fd04dcb52b2c; evidence: cd5ca9045e63569c; source: 9128f17e80deff2a -->
  > "the best-performing skeleton specifications reduce mean test error by 48.4% relative to the best end-to-end behavioral specifications." (Abstract)
- Skeleton specifications reduced code erosion by 24.7% on average [27]. <!-- claim: deffd95069b913d1; evidence: c7c40af0d08507f6; source: 9128f17e80deff2a -->
  > "and reduce code erosion by 24.7% on average." (Abstract)
- The authors argue agents commit to a structure before behavioural specs apply, so tests alone can underdetermine the program [27]. <!-- claim: 33ce1c3d73169133; evidence: dfdeaf87033c0f4b; source: 9128f17e80deff2a -->
  > "An agent first commits to a structure - that is, a decomposition into data types, modules, and functions - which fixes a class of candidate programs; behavioral specifications then select a program within that class." (Abstract)
- When guided with instructions, Llama 3.3 generated Singleton classes in 100% of cases and passed 34.1 percentage points more tests [32]. <!-- claim: ca2f3f61e1ccd0c2; evidence: 2bfc7ff56652ba2c; source: b4f01b8a3a3a9332 -->
  > "With guiding with instructions, Llama 3.3 generated Singleton classes in 100% of cases and improved code functionality, increasing the number of tests passed by 34.1 percentage points." (Abstract)
- On SlopCodeBench, structural erosion rose in 77% of agent trajectories and verbosity in 75.5%, and agent code was 2.3x more verbose and 2.0x more eroded than 473 open-source Python repositories [79]. <!-- claim: 99e78faa4d156165; evidence: d53f6a2640e143ad; source: d7c589cec57b79dd -->
  > "Quality degrades across checkpoints, with structural erosion rising in 77% of trajectories and verbosity in 75.5%. Compared to 473 open-source Python repositories, agent code is 2.3x more verbose and 2.0x more eroded" (Abstract)
- On SlopCodeBench, explicit quality guidance in the prompt reduced initial verbosity and erosion by up to a third but did not change the rate of degradation over later iterations [79]. <!-- claim: 18e4e2f1ca695ad3; evidence: d0ddda68e73c3095; source: d7c589cec57b79dd -->
  > "Explicit quality guidance reduces initial verbosity and erosion by up to a third, without affecting degradation rates." (Abstract)
- Hora and Robbes found that 36% of commits made by coding agents add mocks to tests, compared with 26% of commits by non-agents [81]. <!-- claim: b0164b2b26d6de54; evidence: d1b4eb05851ddfbe; source: 4ebb2984f2924da8 -->
  > "36% of commits made by coding agents add mocks to tests, compared with 26% by non-agents" (Abstract)

### Vendor guidance and tool documentation

- Anthropic's own prompting guide states that Opus 4.5 and 4.6 tend to overengineer with extra files, unnecessary abstractions and unrequested flexibility, and recommends adding explicit minimality guidance [24]. <!-- claim: ce0a3b418ce9278f; evidence: f2ffba55192ed911; source: da45de5646cbbc5b -->
  > "Claude Opus 4.5 and Claude Opus 4.6 have a tendency to overengineer by creating extra files, adding unnecessary abstractions, or building in flexibility that wasn’t requested." (Overeagerness)

## Counterevidence and Disagreements

Passages the retrieval worker recorded as running against the facet's leading position:

- In the Zhu et al. smell study, the specificity of requirements had no statistical impact on any smell category (p>0.8) [18]. <!-- claim: 6759034c9a910301; evidence: c9bc2d64b42d0d84; source: f00f8a459b288952 -->
  > "Counter-intuitively, the specificity of requirements (Stage) had no statistical impact on any smell category (p>0.8)." (RQ2/RQ3 findings)
- Anthropic's planner agent was told to stay at product context and high-level technical design [30]. <!-- claim: b2c33ba3e0185ea6; evidence: be3ad4c920fe9b55; source: 9674175d11a5e150 -->
  > "I prompted it to be ambitious about scope and to stay focused on product context and high level technical design rather than detailed technical implementation." (Planner)
- Anthropic reports a concern that granular upfront technical detail in a spec would cascade errors into implementation [30]. <!-- claim: adcf25f09417bef9; evidence: 08567199f786513d; source: 9674175d11a5e150 -->
  > "if the planner tried to specify granular technical details upfront and got something wrong, the errors in the spec would cascade into the downstream implementation." (Planner)
- In Boeckeler's trial, Kiro's spec workflow turned a small bug into 4 user stories with 16 acceptance criteria (spec-driven tooling itself over-engineers small tasks) [25]. <!-- claim: d4cc932959b69ad0; evidence: 9741965ff4e658e1; source: 3fea5085ad0bc272 -->
  > "it quickly became clear that the workflow was like using a sledgehammer to crack a nut. The requirements document turned this small bug into 4 “user stories” with a total of 16 acceptance criteria" (Kiro trial)
- A study of prompt patterns in ChatGPT-assisted code found no significant differences among patterns on the measured code quality metrics [33]. <!-- claim: 195d4129ef4eb0ee; evidence: e1ced41aef4b10f9; source: 300f944a86583631 -->
  > "Kruskal-Wallis tests indicating no significant differences among patterns, suggesting that prompt structure may not substantially impact these quality metrics in ChatGPT-assisted code generation." (Abstract)
- On SlopCodeBench, a plan-first prompt lowered strict pass rate by 3.6 percentage points on average and an anti-over-engineering prompt by 2.4, and both raised cost per checkpoint by 12.1% [79]. <!-- claim: 20b21666cbd6034e; evidence: 6e9a3783d15991f8; source: d7c589cec57b79dd -->
  > "Across models, the base just-solve prompt has the best strict performance with an average drop of 2.4 pp for anti-slop and 3.6 pp for plan-first. Core pass rate improves by 0.8 pp for plan-first. Both prompts raise the cost per checkpoint by 12.1% on average." (§3 prompt strategies, Table 3 discussion)

## Methodological Limits and Open Gaps

No retrieved study measures unrequested abstractions directly; the closest paper was behind a verification wall. No ablation compares prose, signatures, tests and diagrams head to head. Several studies are preprints on single benchmarks. The vendor statement about over-engineering names specific model versions and may not transfer to others. The MetaGPT ablation's sample size was not verified.

Source notes:

- [18] empirical: ASE 2026. Static analysis (PyExamine) of LLM single-file solutions to CodeContest tasks and of MetaGPT-generated repositories for five scenarios, each with four progressively harder prompts; finds volume-quality correlation rho=0.94 and no effect of prompt specificity.
- [19] empirical: MSR 2026. SonarQube differential analysis of 1,210 merged agent bug-fix PRs from the AIDev dataset across five agents.
- [20] empirical: OverEager-Bench: 500 validated scenarios, about 7,500 runs, four agent products, six base models. Measures destructive scope expansion (file deletion, config rewrites), not design over-engineering.
- [21] empirical: Benchmark with stages software design (PRD to UML and architecture), environment setup, implementation, acceptance and unit testing; evaluates several LLMs including GPT-4-Turbo.
- [22] empirical: Gives GPT-4 and Llama 3 tests in addition to the problem statement on MBPP, HumanEval, CodeChef; compares with no-test baseline.
- [23] empirical: Designing 2026 workshop. Three experiments with a ReAct-style agent case study; measures architectural conformance, functional correctness and DV8 modularity metrics. Abstract only was retrievable.
- [24] vendor-guidance: Anthropic official prompting guide; section Overeagerness.
- [25] engineering-writeup: Hands-on trial of three spec-driven tools on small tasks; practitioner assessment, no sample beyond her own trials.
- [26] empirical: Vendor-produced longitudinal analysis of seven code-quality signals across commits 2023-2026 (duplication, refactoring, churn). Commercial source; sample size not stated in the retrieved excerpt.
- [27] empirical: AWS-affiliated study: humans specify code-like structure skeleton plus behavioural specs; four models, three benchmarks.
- [30] engineering-writeup: Anthropic engineering write-up of a planner/generator/evaluator harness; anecdotal single-author experiments, no sample size.
- [31] empirical: ICLR 2024. Role ablation on the SoftwareDev benchmark (Engineer only up to Engineer+Product+Architect+Project manager); sample size of ablation not verified from the retrieved text.
- [32] empirical: Computational experiment: 13 LLMs, four prompting strategies, 164 Java HumanEval-X tasks, Singleton pattern.
- [33] empirical: EASE 2025. 7,583 code files from the DevGPT dataset analysed for maintainability, security and reliability across prompt patterns.
- [79] empirical: preprint; 36 problems, 196 checkpoints, 15 agents; agents extend their own solutions
- [81] empirical: MSR 2026; 1.2M commits in 2,168 repositories

## Bibliography

[18] [Understanding the Code and Architectural Smells Generated by LLMs and Autonomous Agents](https://arxiv.org/abs/2605.02741)
[19] [Beyond Bug Fixes: Post-Merge Code Quality Issues in Agent-Generated Pull Requests](https://arxiv.org/abs/2601.20109)
[20] [Overeager Coding Agents: Measuring Out-of-Scope Actions on Benign Tasks](https://arxiv.org/abs/2605.18583)
[21] [DevBench / DevEval: Prompting LLMs to Tackle the Full Software Development Lifecycle](https://arxiv.org/abs/2403.08604)
[22] [Test-Driven Development for Code Generation](https://arxiv.org/abs/2402.13521)
[23] [Improving LLM-assisted code generation through the use of architectural documents and implementation plans](https://dl.acm.org/doi/pdf/10.1145/3786152.3788588)
[24] [Claude prompting best practices](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/claude-prompting-best-practices)
[25] [Understanding Spec-Driven-Development: Kiro, spec-kit, and Tessl](https://martinfowler.com/articles/exploring-gen-ai/sdd-3-tools.html)
[26] [The Maintainability Gap: 2026 AI Code Quality Research](https://www.gitclear.com/the_ai_code_quality_maintainability_gap)
[27] [Skeleton Coding: Program Structure as Control for AI Agents](https://arxiv.org/abs/2610.38214)
[30] [Harness design for long-running apps](https://www.anthropic.com/research/harness-design-long-running-apps)
[31] [MetaGPT: Meta Programming for a Multi-Agent Collaborative Framework](https://arxiv.org/abs/2308.00352)
[32] [Strategies for Guiding LLMs to Use Software Design Patterns: A Case of Singleton](https://arxiv.org/abs/2605.26898)
[33] [Do Prompt Patterns Affect Code Quality? A First Empirical Assessment of ChatGPT-Generated Code](https://arxiv.org/abs/2504.13656)
[79] [SlopCodeBench: Benchmarking How Coding Agents Degrade Over Long-Horizon Iterative Tasks](https://arxiv.org/abs/2603.24755)
[81] [Are Coding Agents Generating Over-Mocked Tests? An Empirical Study](https://andrehora.github.io/pub/2026-msr-agents-over-mocked-tests.pdf)
