# Dossier: OpenAI and Codex prompting guidance since early October 2026

This file is a derived reading aid for the final report (`REPORT.md`, delivered by the lead as text). It is not an original source. Every factual statement cites a registered source by number; the numbers match the bibliography at the end.

## Summary

The OpenAI side of the digest needs an update. OpenAI released GPT-6.2 Astra and GPT-6.2 Sol on 2026-11-17 [30, 33], and the "latest model" guide the digest cites now opens on a GPT-6.2 tab with different prompting advice. The GPT-6 text the digest quotes survives unchanged on a second tab, so the existing O entries remain correct for GPT-6 Astra. What is stale is the framing: the digest treats Sol as "inferred from Astra", but GPT-6.2 Sol now has first-party guidance of its own (shared with 6.2 Astra) and is the Codex default.

New in the 6.2 guidance: writing is concise by default, a closed list of wanted stops, a "skip new tests unless requested" coding rule, a different effort starting point, and two harness rules about the prompt prefix. A new Codex page gives 6.2-specific advice on subagents and AGENTS.md. Nothing in the digest's OpenAI entries was found withdrawn. GPT-6.1 Terra (released 2026-10-26) and GPT-6 Luna still have no prompt guidance of their own.

The key uncertainty: neither the 6.2 guide tab nor the Codex 6.2 page shows a publication date, and the guide never separates 6.2 Sol from 6.2 Astra.

## Facet Questions and Scope

<!-- facet: F2 -->

Question: what official OpenAI and Codex prompting guidance has been published or changed since early October 2026, and which patterns are new, changed or withdrawn relative to the digest's X and O entries?

In scope: the latest-model guide (both tabs), the Astra skills post, Codex documentation on skills, AGENTS.md and subagents, the skill-creator sample and its git history, the API and Codex changelogs, and the cookbook. OpenAI's developer blog is labelled first-party blog. Third-party coverage was seen in search results and not used.

## Source Groups and Findings

### The latest-model guide now describes GPT-6.2

The guide's default tab says its prompts are a starting point across the GPT-6.2 model family and address behaviours seen when working with GPT-6.2 Astra and Sol. [18] <!-- claim: 8c1c8c8c51be1381; evidence: f129aa8afc020dd8; source: 5c4b950aaeff3364 --> The GPT-6 tab keeps the earlier framing: its prompts address behaviour observed with GPT-6 Astra, to be evaluated with the chosen model and workload. [19] <!-- claim: ec22b7defd5d1e95; evidence: ba3bd7ef5cab4a37; source: 0aa00f0c16d633a1 --> The digest's header sentence ("OpenAI's GPT-6 guidance is based on Astra") is therefore true of the GPT-6 tab only.

The 6.2 tab has four behaviour sections (writing style, task completion, coding style, frontend design). It has no separate sections on instruction following, subagent delegation, testing or personality, so the prompts behind O03, O05, O07 and O09 exist only on the GPT-6 tab. They are neither restated nor withdrawn for 6.2.

### GPT-6.2 writing style (touches O04)

GPT-6.2's writing tends to be more concise and direct by default, and the guide says to revisit instructions like "be concise" when migrating. [18] <!-- claim: 703acef6122d4206; evidence: c2ae642595db57d3; source: 5c4b950aaeff3364 --> The suggested prompt asks the model to treat its final answer as the user's first look at the work and to make it fully self-contained, because earlier commentary updates are collapsed when the final answer is shown. [18] <!-- claim: 7d80cc2e04ac55f8; evidence: dc1340266cf51267; source: 5c4b950aaeff3364 --> It also asks the model not to carry working shorthand, jargon or abbreviations from its reasoning, tool calls or instructions to subagents into the answer. [18] <!-- claim: b8bb2c3f19c6efd1; evidence: 40743ad385bc3be0; source: 5c4b950aaeff3364 -->

The digest's O04 (add a style spec and banned phrases for Astra) comes from the GPT-6 tab, where it still stands [19]. For 6.2 readers the risk moves the other way: a carried-over "be concise" line is now a candidate fossil.

### GPT-6.2 task completion (touches X16, O01, O06, X12)

When the user's intent is unclear, GPT-6.2 may propose a next step and wait for confirmation, and the guide says to give it room to make reasonable assumptions and keep working on longer tasks. [18] <!-- claim: 8965c15eb9a6fc98; evidence: 1a45da4d347cafdf; source: 5c4b950aaeff3364 --> The suggested prompt gives a closed list of wanted stops: a significant change in task scope, being concretely blocked, a decision the user needs to resolve, or an irreversible or destructive action. [18] <!-- claim: ca192344a99c55bc; evidence: 7cb10a160d21d7c4; source: 5c4b950aaeff3364 --> It asks for reasonable, reversible assumptions that are stated, and tells the model not to stop after describing what it could do, offer to do the work, or give a partial answer unless there is no way to proceed. [18] <!-- claim: c492e7d7d9f9b9ea; evidence: 08c251f63ad49a12; source: 5c4b950aaeff3364 --> It asks for a completion check before ending a turn: confirm the work fully satisfies the request and follow through on remaining steps or verification. [18] <!-- claim: 529c68b300bc144a; evidence: 2605545f63bbe843; source: 5c4b950aaeff3364 --> The guide adds that higher reasoning effort can help the model persist through final checks on complex or long-running tasks. [18] <!-- claim: 99db57d16b11b7ce; evidence: 2ae593837d7ad319; source: 5c4b950aaeff3364 -->

This matches the shape the digest already recommends in X16 (state the closed list of wanted stops once). The 6.2 list is a ready-made OpenAI counterpart to the Opus 5.5 unattended-run paragraph.

### GPT-6.2 coding style (touches O07, X06, X14)

The 6.2 coding prompt says to skip new tests unless requested, required by the repository, or needed to catch a specific regression existing tests would miss. [18] <!-- claim: ab0afb317ae27481; evidence: 361a3c359b258c1b; source: 5c4b950aaeff3364 --> It says to reuse existing logic in the user's repository. [18] <!-- claim: 26340b2066b1f2c4; evidence: 0e25da7b8fa5b43b; source: 5c4b950aaeff3364 --> It says to avoid unnecessary indirection and abstraction. [18] <!-- claim: d9ee5ddfc86c7727; evidence: a18bb7f14619c7c1; source: 5c4b950aaeff3364 --> It also says not to use fewer lines, shorter names or dense one-liners as substitutes for simplicity. [18] <!-- claim: c1d547313167aee2; evidence: 51e8d2b8a6a5b47b; source: 5c4b950aaeff3364 --> The guide says the model tends to write more efficient code than its predecessors and that project conventions should be described. [18] <!-- claim: fa60a32b9f3b3e8c; evidence: ae10cc9c5a9a9e4d; source: 5c4b950aaeff3364 -->

The GPT-6 tab's testing prompt says to run tests appropriate to the change, and to broaden or repeat testing only when new changes, failures or unresolved concerns justify it. [19] <!-- claim: 60f3a7bb4892b991; evidence: cba24764310cdd39; source: 0aa00f0c16d633a1 --> The Astra skills post still says earlier models needed encouragement to run tests while GPT-6 Astra does that on its own, so the same instructions can lead to unnecessary testing. [20] <!-- claim: ba6b6d750a3ead12; evidence: 4486250c8948baf4; source: dae8a87d79470879 -->

### Effort and model selection (touches O08, X13)

For GPT-6.2 the guide says to start with `medium` for a new integration, and to use `low` where `none` or `minimal` was used before. [18] <!-- claim: a54ede00482e1e88; evidence: 96ef8574c97fc8b0; source: 5c4b950aaeff3364 --> The model selection page says to start most API workflows with GPT-6.2 Sol at medium reasoning effort. [31] <!-- claim: b96f29843bdc3549; evidence: e03b8ecfd4c826f3; source: 5f18ade076f3f105 --> The Codex models page says to start GPT-6.2 Astra or Sol at the effort the client selects, Luna at High, and GPT-6 Astra at Light (`low` in configuration). [32] <!-- claim: 96f16284a42dd64f; evidence: 895dc8a61543e684; source: 1aa248fc8b834906 --> The GPT-6 tab still says GPT-6 Astra and GPT-6.1 Sol do not support `none`. [19] <!-- claim: 7d9d0dca2ab2321d; evidence: 45533b13cc2d0174; source: 0aa00f0c16d633a1 --> The GPT-6.2 Astra model page says the API rejects requests that set reasoning effort to `none`. [43] <!-- claim: 9b514a2beae00891; evidence: 1a04b5bd25e4fcf8; source: 31e8927ffb5e1955 --> The model selection page advises revisiting previous settings whenever a new model comes out. [31] <!-- claim: de45f44befaefe2a; evidence: 6867fa5b27ffaa18; source: 5f18ade076f3f105 -->

The digest's O08 and X13 notes say "Astra starts at low effort". That is now true of GPT-6 Astra only.

### Prompt-prefix rules new in GPT-6.2 (not in the digest)

Starting with GPT-6.2, the Responses API drops reasoning items after mid-conversation edits to the conversation history, certain model changes, or changes to the end user or organization. [18] <!-- claim: 35fc314861687252; evidence: 2fe81536e03b8119; source: 5c4b950aaeff3364 --> Models starting with GPT-6.2 append top-level `instructions` after `input`, and the guide says to put reusable instructions in a `developer` message as the first item in `input` to make them eligible for prompt caching. [18] <!-- claim: 087906fc0f74112e; evidence: a90a0eb84b0a8b12; source: 5c4b950aaeff3364 --> The API changelog entry for the 6.2 release describes the same change to reasoning preservation and to the `instructions` field. [30] <!-- claim: 79a87af55e5033ff; evidence: 0b73a0c807c389ac; source: 49e8d0577a5e1f9d -->

These are harness rules, not prompt wording. They matter to a prompt audit when a skill or orchestrator tells the agent or harness to rewrite, trim or summarise earlier turns mid-run.

### The Codex guide for GPT-6.2 (touches O05, X09, X14, X05, X12)

A Codex page is titled "Prompting GPT-6.2 in Codex". It says its techniques apply across the GPT-6.2 model family, including GPT-6.2 Astra and GPT-6.2 Sol. [21] <!-- claim: c50a2a364e311a7a; evidence: 4b26c604bee42dfd; source: 8df66fba8141355a --> It says to describe the need the way you would ask a colleague who knows the project, then tell Codex what you will look for when you review the work. [21] <!-- claim: c46d5a5412bf72ee; evidence: 5e83a3d4004a08d0; source: 8df66fba8141355a --> It says to tell Codex what counts as finished and where to be exhaustive. [21] <!-- claim: 4e0aab029a3cec23; evidence: 39f9a976a72275ec; source: 8df66fba8141355a --> On subagents, it describes an instruction that gives Codex permission to decide when parallel work will help and how to divide the task. [21] <!-- claim: 829ceb8104b18d3e; evidence: 55593658ccb01c60; source: 8df66fba8141355a --> It says AGENTS.md is for project requirements and conventions that Codex cannot infer from the code, tests or docs. [21] <!-- claim: f1986bed480ab2d2; evidence: a12f2056ff348acc; source: 8df66fba8141355a --> It says to include a workflow when the project depends on it and to leave routine decisions about how to do the work to Codex. [21] <!-- claim: a5744bbf39188f77; evidence: 5a675ccab42476e5; source: 8df66fba8141355a --> For machines shared by several agents, it says to ask each agent to consider how many builds or tests it runs at once and to leave CPU and memory available for other work. [21] <!-- claim: 0760312934c359e5; evidence: 1d660175eaa94b04; source: 8df66fba8141355a --> It says each agent should stop the background jobs it started and remove its temporary files when wrapping up. [21] <!-- claim: d7d58189cc5527e0; evidence: eb43a215238b5013; source: 8df66fba8141355a -->

The last two items are vendor-recommended AGENTS.md content. A scout applying X14 (kitchen sink) should not flag them as generic advice.

### Codex subagents, skills and AGENTS.md (touches X13, O08, X09, X03, X04)

If no subagent model or `model_reasoning_effort` is configured, the subagent inherits the parent agent's model and reasoning effort. [22] <!-- claim: 58049d2d9361c186; evidence: dc9caea177df1ccb; source: e475dd5d4dff74df --> If an explicit spawn request or an `[agents]` default selects a model without an effort, the subagent uses that model's default reasoning effort. [22] <!-- claim: d2bac0366ffe94b5; evidence: aa041adbfef9ee8f; source: e475dd5d4dff74df --> A custom agent file that sets only `model` preserves the previously resolved effort. [22] <!-- claim: d8a27c6bd955c3f7; evidence: 255dc22d61f4279f; source: e475dd5d4dff74df --> With a GPT-6.2 Astra or Sol parent, the documentation says to start subagents on the same model and reasoning effort. [22] <!-- claim: 1c133dbd1ab75a84; evidence: 98a71f9ed867d998; source: e475dd5d4dff74df --> It says to start GPT-6 Luna at `high` and GPT-6 Astra at `low`. [22] <!-- claim: 839ed61d43c2d09a; evidence: 45188372e655000a; source: e475dd5d4dff74df --> It describes `gpt-6.2-sol` as the model for everyday agents that plan, use tools and check their work. [22] <!-- claim: c6f83d65456f059c; evidence: 08d97aca68facf50; source: e475dd5d4dff74df --> A good subagent prompt explains how to divide the work, whether to wait for all agents before continuing, and what summary or output to return. [22] <!-- claim: fa138599b59132eb; evidence: c0d03178ae781a55; source: e475dd5d4dff74df --> The page warns that parallel write-heavy workflows can create conflicts and increase coordination overhead. [22] <!-- claim: db3cd82f4d5317c8; evidence: 395c25b6070b0c85; source: e475dd5d4dff74df --> It also notes that custom agent instructions can ask an agent to avoid edits but do not create a separate read-only sandbox. [22] <!-- claim: 2eb2363186344fe4; evidence: a4c19b42f64696c9; source: e475dd5d4dff74df -->

The skill list uses at most 2% of the model's context window, or 8,000 characters when the window is unknown, and Codex shortens skill descriptions first when many skills are installed. [23] <!-- claim: 963f4423a41e978d; evidence: 106f26bb52d16be9; source: a07c3ce0767d2ee6 --> The configuration reference adds that explicit values for the skills catalog budget are capped at 10,000 tokens. [24] <!-- claim: 4da04171aa1258b6; evidence: dd974cb2188a407e; source: 33badc86a452cb23 --> The skills documentation says to write concise descriptions with clear scope and boundaries and to front-load the key use case and trigger words. [23] <!-- claim: 3bf61ef0bf86af78; evidence: 9a21696e54879626; source: a07c3ce0767d2ee6 --> The Codex best-practices page says to include the kinds of trigger phrases a user would actually say. [36] <!-- claim: 3f30185d2784e45b; evidence: 74c698a800b92ffa; source: cb994b8447c181ac --> It also says a short, accurate AGENTS.md is more useful than a long file full of vague rules. [36] <!-- claim: fc50f061fcaf41ab; evidence: eaf48f3583f4abbb; source: cb994b8447c181ac --> Codex stops adding AGENTS.md files once the combined size reaches `project_doc_max_bytes`, 32 KiB by default. [37] <!-- claim: 6c4126fa3b8adef0; evidence: 3556728b31f5dc59; source: 780d4cde47dabbdc --> Files closer to the current directory override earlier guidance because they appear later in the combined prompt. [37] <!-- claim: bc92b39a348c6d40; evidence: 6f5018237520c810; source: 780d4cde47dabbdc -->

### The skill-creator sample is unchanged (X01, X03, X08, X14 stand)

The history of the skill-creator SKILL.md contains a commit dated 2026-08-13, "Refine skill creation guidance and validation". [26] <!-- claim: 2ff77df714948392; evidence: 12167e8312f6074d; source: d5fffdef6d4f1ed8 --> It was the newest commit the history query returned for that file. The skill-creator directory history contains a commit dated 2026-09-01 that formats Python scripts across the repository. [27] <!-- claim: 917997779edac47b; evidence: 672cf6333445c2a6; source: 104bae8c6f6103fe --> No later commit was returned for the directory. The rules the digest quotes are still in the file. It says to describe the actual capability and when it applies, adding exclusions only when they prevent likely misrouting. [25] <!-- claim: f9a48dc85ff13b6c; evidence: e5a2da568b6450f8; source: f70a92a707450c31 --> It says not to turn a particular example, past failure or personal preference into a universal requirement. [25] <!-- claim: 0dece8aa4ae22761; evidence: 53f145797bc35643; source: f70a92a707450c31 --> It says to reserve fixed sequences and narrow parameters for operations where deviation would cause a concrete problem. [25] <!-- claim: e44ffa0eafa4ba66; evidence: dcc01392f670c7ca; source: f70a92a707450c31 -->

OpenAI's bundled `openai-docs` skill was updated for GPT-6.2 on 2026-11-19. [28] <!-- claim: 7c09a7a568302d72; evidence: 8b0a6d0c09e7e282; source: 42b1bc0c5647b7f0 --> Its migration reference tells the agent to read the prompting reference only when prompting guidance or prompt changes are actually needed and current official guidance is unavailable. [29] <!-- claim: c20a7bc809bee10e; evidence: ae5309d9068bc219; source: fff699c26a1a408d --> This is a first-party example of the conditional routing X05 recommends.

### Unchanged GPT-6 guidance (O01, O02, O03, O05, O09 stand for GPT-6 Astra)

The GPT-6 tab still says the model is more likely to ask the user a question, which can cause it to stop when the user expects it to make reasonable assumptions and persist. [19] <!-- claim: 53935cec4316769f; evidence: 74ac308f2c1185df; source: 0aa00f0c16d633a1 --> It still includes the instruction not to introduce unsolicited warnings, disclaimers, approval flows or compliance checklists due to hypothetical risk. [19] <!-- claim: 7cd99f3a7b5c1899; evidence: e6c739b768015d2a; source: 0aa00f0c16d633a1 --> It still strongly recommends auditing skills and other files accessible to the model for instructions that could influence its behaviour. [19] <!-- claim: 9b706ad4b0752d51; evidence: e3d641659e059255; source: 0aa00f0c16d633a1 --> It still gives the precedence line: the user's instructions take precedence over guidelines provided in a skill. [19] <!-- claim: 3a1f9d3724284452; evidence: e1bf3c867079b5c1; source: 0aa00f0c16d633a1 --> It still asks that messages to other agents be legible because a human may read them. [19] <!-- claim: ee155ac102e93e1f; evidence: cb6aa293ed55756b; source: 0aa00f0c16d633a1 --> The Astra skills post still warns that Astra could take boundary language too seriously and stop where continuing was wanted. [20] <!-- claim: 3f6b281437abdee2; evidence: f0a06245c4766ce3; source: dae8a87d79470879 --> It still says a requirement to stop for review after the first implementation pulls the model toward an earlier stopping point. [20] <!-- claim: 3ac83a931ca11296; evidence: 87cde698b610c8ba; source: dae8a87d79470879 --> It still says guidance that helps Sol or Luna may overconstrain GPT-6 Astra. [20] <!-- claim: aa43ed83c74a32c1; evidence: d25d78b695bf39ae; source: dae8a87d79470879 -->

### Terra, Luna and the current model list

The GPT-6 tab positions GPT-6.1 Terra for visual reasoning and writing and GPT-6 Luna for focused, high-volume tasks. [19] <!-- claim: 40270bc173a26920; evidence: 95b46e39496cb185; source: 0aa00f0c16d633a1 --> The API changelog points Terra users to the GPT-6 guide for prompting and migration guidance. [30] <!-- claim: ac8c74a8f681a11f; evidence: 72dcfb3b77a9a805; source: 49e8d0577a5e1f9d --> No Terra-specific or Luna-specific prompt section was found. The Codex changelog records that Codex CLI 0.171.0 added GPT-6.2 Sol and Astra to model catalogs with Sol as the default selection. [33] <!-- claim: 2c004892e68ca69b; evidence: 422e27e1736a3504; source: afbd4293bcd84cee --> An earlier entry records an option to omit descriptions from skill catalogs, with no further detail. [33] <!-- claim: c057f70f494bb4f3; evidence: 0797f9bdae88ff9c; source: afbd4293bcd84cee -->

### Preambles and status updates (O10)

The 6.2 guide tab has no preamble or status-update instruction; it assumes intermediate commentary exists and asks for a self-contained final answer [18]. The generic prompt engineering page, which now names `gpt-6.2-astra`, still recommends asking the model to plan the work, explain major tool calls before making them, and track progress with a task list tool. [34] <!-- claim: cb0fc4aee3976b47; evidence: e72deed244a2f14f; source: fcee37c55ff38274 --> O10's "report only with an observed problem" stance still fits.

### Cookbook and developer blog

No cookbook entry since 2026-10-01 covers prompting the current models, skills, AGENTS.md or agent prompt design [40, 42]. The cookbook's Codex topic still lists the Codex Prompting Guide with a date of 2026-02-25. [41] <!-- claim: 5c291b445a6897d7; evidence: 64a173a910a6c15c; source: b97f8463ae138b85 --> Two first-party blog posts dated 2026-11-20 add small items. One recommends keeping verification out of the quick iteration loop for small visual edits and asking for tests and checks at the end. [38] <!-- claim: e47fc223165533f4; evidence: 853c7b614f81df0f; source: a7656926765155cf --> The other includes an agent instruction to ask for clarification when it would materially improve the result and keep making progress while a reply is pending. [39] <!-- claim: 21196d9db0f7832a; evidence: ac03b33b8502bec2; source: 5366723156519556 -->

## Counterevidence and Disagreements

The counter-position was that nothing material changed since the GPT-6 guide and the Astra post. It holds for the text the digest quotes: the GPT-6 tab, the Astra post and the skill-creator file all match. It fails for the model line-up and for 6.2-specific behaviour.

Two contradictions inside OpenAI's own documentation persist:

1. The generic prompt engineering page still says that prompting `gpt-6.2-astra` for coding works best when you "require thorough testing for correctness". [34] <!-- claim: 684619f61f8e5109; evidence: a84e1489f6a4b4f9; source: fcee37c55ff38274 --> This conflicts with both the GPT-6 testing prompt and the 6.2 "skip new tests" rule. It reads as legacy text with the model name swapped. The digest's X06 conflict note (prefer the model guide) remains right.
2. The Codex best-practices advice to include trigger phrases [36] sits in mild tension with the digest's X03 warning about growing trigger lists. The digest's own note already resolves it: flag growth, not presence.

One tension between generations: the Astra post says Sol and Luna guidance may overconstrain GPT-6 Astra [20], while the 6.2 guide gives one set of prompts for 6.2 Astra and 6.2 Sol together [18]. The digest should stop assuming that Sol-era guidance is a hazard for every Astra reader.

## Methodological Limits and Open Gaps

- The 6.2 guide tab and the Codex 6.2 page show no publication date. The release date of the models (2026-11-17) is the earliest they could describe 6.2.
- No snapshot of the GPT-6 tab from 2026-10-01 was available, so "unchanged" means "matches the digest's quotes", not a true diff.
- The guide never distinguishes 6.2 Sol from 6.2 Astra. Whether they differ in the behaviours above is not established.
- No Terra or Luna prompt guidance exists beyond positioning and migration lines.
- What the "omit descriptions from skill catalogs" option does was not documented in the pages read.
- Two digest quotes attributed to the GPT-5.6 prompt guidance ("conflicting rules can create more instability than missing detail", and the preamble advice) could not be re-verified; the extract of that page lacked them and may have been partial.
- The skill-creator and commit-history passages were read through the GitHub API, not the search extractor.

## Bibliography

[18] [Using GPT-6.2 (latest-model guide, default tab)](https://developers.openai.com/api/docs/guides/latest-model)
[19] [Using GPT-6 (GPT-6 & GPT-6.1 tab of the latest-model guide)](https://developers.openai.com/api/docs/guides/latest-model?model=gpt-6-astra)
[20] [Rethinking skills and prompts for GPT-6 Astra](https://developers.openai.com/blog/rethinking-skills-and-prompts-for-gpt-6-astra)
[21] [Prompting GPT-6.2 in Codex](https://learn.chatgpt.com/guides/prompting-gpt-6-2-astra)
[22] [Subagents (Codex docs)](https://learn.chatgpt.com/docs/agent-configuration/subagents)
[23] [Build skills (Codex / ChatGPT docs)](https://learn.chatgpt.com/docs/build-skills)
[24] [Configuration Reference (Codex)](https://learn.chatgpt.com/codex/config-file/config-reference)
[25] [skill-creator sample SKILL.md (main as of 2026-11-22)](https://github.com/openai/codex/blob/main/codex-rs/skills/src/assets/samples/skill-creator/SKILL.md)
[26] [git history of skill-creator SKILL.md](https://github.com/openai/codex/commits/main/codex-rs/skills/src/assets/samples/skill-creator/SKILL.md)
[27] [git history of skill-creator directory since 2026-09-01](https://github.com/openai/codex/commits/main/codex-rs/skills/src/assets/samples/skill-creator)
[28] [git history of openai-docs sample skill since 2026-09-01](https://github.com/openai/codex/commits/main/codex-rs/skills/src/assets/samples/openai-docs)
[29] [openai-docs skill: model-migration reference](https://github.com/openai/codex/blob/main/codex-rs/skills/src/assets/samples/openai-docs/references/model-migration.md)
[30] [OpenAI API changelog](https://developers.openai.com/api/docs/changelog)
[31] [Model selection (OpenAI API)](https://developers.openai.com/api/docs/guides/model-selection)
[32] [Models (Codex docs)](https://developers.openai.com/codex/models)
[33] [ChatGPT & Codex changelog](https://developers.openai.com/codex/changelog)
[34] [Prompt engineering (OpenAI API, generic page)](https://developers.openai.com/api/docs/guides/prompt-engineering)
[36] [Best practices (Codex)](https://learn.chatgpt.com/guides/best-practices)
[37] [Custom instructions with AGENTS.md (Codex docs)](https://learn.chatgpt.com/docs/agent-configuration/agents-md)
[38] [How I stay in the flow with Ultrafast](https://developers.openai.com/blog/how-i-stay-in-the-flow-with-ultrafast)
[39] [Time awareness and async input for personal agents](https://developers.openai.com/blog/time-awareness-and-async-input-for-personal-agents)
[40] [OpenAI Cookbook index](https://developers.openai.com/cookbook)
[41] [Cookbook: Codex topic](https://developers.openai.com/cookbook/topic/codex)
[42] [openai-cookbook commits since 2026-10-01](https://github.com/openai/openai-cookbook/commits/main)
[43] [GPT-6.2 Astra model page](https://developers.openai.com/api/docs/models/gpt-6.2-astra)
