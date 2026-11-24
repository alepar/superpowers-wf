# Dossier: first-party prompting guidance for open-weights and other OpenRouter-ranked models

This file is a derived reading aid for the final report (`REPORT.md`, delivered by the lead as text). It is not an original source. Every factual statement cites a registered source by number; the numbers match the bibliography at the end.

## Summary

Only one of the model families used in the owner's evals has a real first-party prompting guide: Zhipu publishes a Chinese-language "GLM prompt engineering guide" that covers agents, tools, verification and migration from other models. DeepSeek and MiniMax publish API and model-card documentation only. Alibaba publishes a generic prompt guide for Qwen that is not specific to the current models. Among the other families that rank high on OpenRouter, Meta (Muse Spark Open) and Google (Gemini) have substantive first-party prompting guides; Moonshot (Kimi), Mistral and StepFun have generic ones; NVIDIA and Xiaomi publish parameters only.

What the vendors do document consistently is the harness contract: thinking is controlled by a parameter and often cannot be turned off, sampling parameters are ignored or fixed, and the assistant's reasoning must be returned unmodified in tool loops. Those rules are the solid part of this dossier. Behavioural claims about instruction following come almost entirely from third-party reports and are marked as such.

Model names: "GLM 5.3" is confirmed on vendor pages. "DeepSeek V4.1 Flash" is a real model, but `deepseek-v4.1-flash` is not an API id on DeepSeek's own pages. "Qwen3.8-Flash" and "MiniMax M3.1 Flash" are confirmed on vendor pages.

## Facet Questions and Scope

<!-- facet: F3 -->
<!-- facet: F4 -->
<!-- facet: F7 -->
<!-- facet: F8 -->
<!-- facet: F5 -->

Questions: what first-party prompting guidance exists for (F3) the current DeepSeek line, (F4) the current Zhipu GLM line, (F7) Alibaba Qwen and MiniMax, (F8) the other non-Anthropic, non-OpenAI families that rank highest on OpenRouter, and (F5) other open-weights coding models; and can the model names in use be confirmed?

Scope note: F7 and F8 were added before retrieval on the owner's instruction to cover the models the evals used through OpenRouter and the families popular there.

## Coverage table

"Prompt guide" means vendor text about how to write prompts. "Parameter docs" means API reference, model card or chat template.

| Family (current model read) | Open weights | First-party prompt guide | First-party parameter docs | Third-party observations used | Verdict |
|---|---|---|---|---|---|
| DeepSeek (V4.1-Flash-1017, V4-Pro) | yes (MIT) | none found | yes, detailed | yes | parameter docs only |
| Zhipu GLM (GLM-5.3, 5.3-Flash) | yes | yes, generic across GLM, Chinese | yes | yes | first-party guide found |
| Alibaba Qwen (Qwen3.8-Flash) | Flash-Next yes | generic guide, not model-specific | yes, detailed | yes | generic guide plus parameter docs |
| MiniMax (M3.1 Flash) | yes | not retrievable (reported page returns 404) | yes, detailed | yes | parameter docs only |
| Moonshot Kimi (K3.1 Pro) | yes | generic guide, tool-calling guide, agent guide | yes | no | generic guide plus parameter docs |
| Google Gemini (Gemini 4) | no | yes, written for Gemini 3 | yes | no | first-party guide found (previous generation) |
| Meta Muse Spark Open | yes | yes, dedicated | yes | no | first-party guide found |
| Tencent Hy4 (Hy4 flash) | yes | one vendor-hosted article on Hy4 Preview, undated | model card | no | weak first-party guide |
| Mistral (Large 4) | yes | generic guide | model list | no | generic guide only |
| NVIDIA Nemotron 3 Ultra | yes | none | model card | no | parameter docs only |
| Xiaomi MiMo-V2.6 | not established | none | yes | no | parameter docs only |
| StepFun Step 5 Preview | not established | generic guide | reasoning page | no | generic guide only |
| Baidu ERNIE, Upstage Solar, xAI Grok, Meta Llama | n/a | not searched | not searched | no | nothing (not searched) |

## Source Groups and Findings

### OpenRouter rankings as read on 2026-11-22

The rankings page was read on 2026-11-22; its header says usage data runs through 2026-11-21 [126]. The top weekly models by tokens begin with DeepSeek V4.1 Flash 1017, DeepSeek V4.1 Flash and GLM 5.3 Flash, followed by GPT-6 Luna and Claude Opus 5.5. [126] <!-- claim: 20b6039381b94540; evidence: f0d1e3f447fc63cf; source: e3bfb0c3548ab358 --> In the "Implementation" task view Kimi K3.1 Pro holds a 10.0% share. [126] <!-- claim: 12d70c620dcf2069; evidence: 985a0cc7c368c56b; source: e3bfb0c3548ab358 --> Market share by author for the week lists DeepSeek first at 31.8%, then OpenAI, Google, Z.ai, Anthropic, Qwen, Mistral, Tencent and Nvidia. [126] <!-- claim: e8ba6c58a4a08176; evidence: dbde3235c70d488a; source: e3bfb0c3548ab358 --> The page itself cautions that a higher token total shows how much a model is used, not which model is best for a task. [126] <!-- claim: 97a1f05e677ec153; evidence: 81ad4de0f62ef155; source: e3bfb0c3548ab358 -->

From these views the families taken for this dossier, beyond the four used in the evals, are Google Gemini, Moonshot Kimi, Meta Muse Spark, Tencent Hy4, Mistral, NVIDIA Nemotron, Xiaomi MiMo and StepFun. The programming-language and tool-call category charts could not be read as text.

### DeepSeek (F3)

Names and ids. DeepSeek's quick-start page lists the API model ids `deepseek-flash` and `deepseek-v4-pro`. [50] <!-- claim: a5b03227fa802f54; evidence: 9420302389ca8f34; source: 0a68d03cbf40b822 --> The legacy names `deepseek-v4-flash` and `deepseek-v4-flash-vision-exp` are still accepted, but those models are retired and their requests are served by DeepSeek-V4.1-Flash-1017. [50] <!-- claim: 2dd461525828c0f7; evidence: abdf83ceced479d5; source: 0a68d03cbf40b822 --> The pricing page gives the model versions as DeepSeek-V4.1-Flash-1017 and DeepSeek-V4-Pro-0813. [51] <!-- claim: faed1c7a94d267fd; evidence: 5bea31134abcc5d6; source: 8eb12065b9344787 --> The V4.1 Flash release note tells users to set the model to `deepseek-flash`. [54] <!-- claim: c4e6c323391fb2cc; evidence: 499e05a8087a3915; source: 93e9efba216a968a --> The change log records that DeepSeek V4.1 Flash was upgraded to DeepSeek-V4.1-Flash-1017. [55] <!-- claim: bcf017d205251caa; evidence: ee2859f91bba9a0a; source: 8f8555b73e1b4292 --> OpenRouter lists a model page for DeepSeek V4.1 Flash 1017 with a 1.0M context and a release date of Oct 17, 2026. [68] <!-- claim: 7fb456ac955c78db; evidence: a18a397514a2aa4b; source: bb7567bf1088595f --> So the string `deepseek-v4.1-flash` identifies a real model version and an OpenRouter slug, but DeepSeek's own API id is `deepseek-flash`.

The context length is 1M and the maximum output is 384K. [51] <!-- claim: cbc8546451c76fa8; evidence: f0150cdcc983e3ac; source: 8eb12065b9344787 --> The weights of V4.1-Flash-1017 are published under the MIT License. [64] <!-- claim: 6e3f2906e4722097; evidence: e59a85017bce1158; source: cac24968e5aa0d5b -->

Thinking. Thinking mode is enabled by default with a default effort of `high`. [57] <!-- claim: efc00bac8cd49d12; evidence: 314dd9d60b378c07; source: 510bbf16cf9c1f2a --> `reasoning_effort` controls the toggle and the effort: `none` disables thinking and `low`, `high` and `max` enable it. [58] <!-- claim: 5a155ea6b9114460; evidence: faea55c8dc3a8528; source: 3c16da97a21579f9 --> In thinking mode the `temperature`, `presence_penalty` and `frequency_penalty` parameters have no effect and raise no error. [57] <!-- claim: f0560697b65ef3e6; evidence: fe234da87060c840; source: 510bbf16cf9c1f2a --> When a request carries no `tools` parameter, `reasoning_content` does not need to be passed back and is ignored if sent. [57] <!-- claim: 48cd5e9a58286b4a; evidence: 423742a4d922ac81; source: 510bbf16cf9c1f2a --> When a request carries `tools`, the `reasoning_content` of all previous turns should be passed back. [57] <!-- claim: 8ea4b9d8a2147322; evidence: 0135f98732d41d4a; source: 510bbf16cf9c1f2a --> If the code does not pass back `reasoning_content` correctly, the API returns a 400 error. [57] <!-- claim: 0df63e05026e56d7; evidence: 3db73424ce9addd0; source: 510bbf16cf9c1f2a -->

System prompt. On DeepSeek's Anthropic-compatible endpoint the `system` field is fully supported. [60] <!-- claim: 7a85203df7e69ddc; evidence: 51c7f30810e21474; source: 90f60f93701dc7da --> Chat Completions supports inserting `system` messages mid-conversation. [59] <!-- claim: cbd619cf1bdee5f4; evidence: 8471d7ce9b5bdcb1; source: de1bf74dbc33052b --> The models endpoint distinguishes `leading-only` handling, where only the system prompt at the start of the conversation takes effect, from in-history handling. [61] <!-- claim: 23eb9ec261fda5b0; evidence: c1c4fc81268fedd8; source: c4791ba233285d61 --> No DeepSeek page recommends a default system prompt or says where instructions should go.

Tools and JSON. Strict mode for tool calls is supported in both thinking and non-thinking mode. [59] <!-- claim: eff3a952ab39cf2f; evidence: f9347fae5b885f25; source: de1bf74dbc33052b --> On the Anthropic-compatible endpoint `disable_parallel_tool_use` is ignored. [60] <!-- claim: 67bffb8f590f1ab7; evidence: b29aa71177993b1e; source: 90f60f93701dc7da --> JSON output requires an instruction to produce JSON in a system or user message, and non-JSON output is replaced with spaces, so the content can appear empty. [58] <!-- claim: f5a42e8b6c7510ee; evidence: 8304a63a7af5792d; source: 3c16da97a21579f9 --> When `max_tokens` is not set the default is 8K in non-thinking mode and 64K in thinking mode. [58] <!-- claim: 3b36f3445ecf7148; evidence: 0d746b613d23b693; source: 3c16da97a21579f9 -->

Caching. Context caching is enabled by default for all users. [62] <!-- claim: b71fc9b1945f4f04; evidence: 673bbfc9a18e7dea; source: 9efb8c1daaa88b07 --> A later request hits the cache only if it fully matches a cache prefix unit. [62] <!-- claim: 337bf065351301d7; evidence: 08c6f64847552b3c; source: 9efb8c1daaa88b07 -->

Sampling advice is inconsistent. An undated parameter page recommends temperature 0.0 for coding and math and higher values for conversation and creative writing. [63] <!-- claim: f7e6a66c5b90a280; evidence: 152ea9c434f1930a; source: c069e663d6fbefbb --> The V4.1-Flash-1017 model card recommends temperature 1.0 and top_p 1.0. [64] <!-- claim: a0d6d64d9fea8711; evidence: 3b19ec40775ddebe; source: cac24968e5aa0d5b --> Since thinking is on by default and temperature has no effect there, the temperature table should be treated as stale for this line.

Agent integrations. DeepSeek's Anthropic-compatible endpoint maps `claude-opus*` model names to `deepseek-v4-pro` and other `claude*` names to `deepseek-flash`. [60] <!-- claim: 3603acc604bad85e; evidence: 80585627d5e0392a; source: 90f60f93701dc7da --> These are setup pages; they contain no prompt guidance.

No first-party prompting guide was found. Two URL forms of a "prompt library" page return DeepSeek's Page Not Found page, and searches in English and Chinese returned only third-party guides.

Third-party observations (low confidence, single reports). One agent-harness author reports that DeepSeek 4.1 Flash degrades at around 125k tokens of input context. [71] <!-- claim: 47803d20585a87e2; evidence: b956fd6bc1b71ce9; source: c0083da13b78d825 --> The same author reports being able to make it ignore explicit system prompt instructions at larger context sizes. [71] <!-- claim: 8c172153fd23d501; evidence: a3b9420645568a4d; source: c0083da13b78d825 --> A harness issue reports that tool calls truncate unless an explicit `max_tokens` is sent, and that `reasoning_effort: low` does not reliably avoid it. [72] <!-- claim: aa93b0cfb7addff3; evidence: d8a7f651275a5612; source: e9ac0811f4cac660 --> A proxy-library issue describes the same `reasoning_content` error. It says the request fails if and only if the message list ends with a tool result and thinking was never explicitly enabled. [73] <!-- claim: a37b97bff6257e37; evidence: 46e71215d3537e75; source: 5819975ef343c8aa --> A discussion on the model page of an earlier Flash build reports weak tool-instruction following. It says the model ignored the tool-calling instruction twice and produced plain text. [75] <!-- claim: 41e4ad7902855047; evidence: c3c4a5c35ef45e49; source: aaec3b325030cdb8 --> One practitioner publishes an agent prompt written to tone down what they describe as DeepSeek's flattery, hastiness and inaccuracy, especially with Flash. [150] <!-- claim: 81d44a8525fd2673; evidence: 638bd78684881da6; source: f21048ed56a060ed --> The post names DeepSeek V4 as the family it was tested on. The author says the reasoning-effort directives and dense conditional chains are calibrated for that family and that other models may need adjustment. [150] <!-- claim: 3c9bfd02a6a82fd4; evidence: a72dcade0e5647c2; source: f21048ed56a060ed -->

### Zhipu GLM (F4)

Names. Z.ai announced GLM-5.3 as using the same base model as GLM-5.2, with every gain coming from post-training. [76] <!-- claim: 87eb740c23bd8387; evidence: 9eea7454fb98d37d; source: 1988761466109b07 --> GLM-5.3 is text-only with a 1M-token context window and a maximum output of 128K tokens. [77] <!-- claim: b4c0c6d871fdcd99; evidence: a8bdc0399018b8ea; source: 7e6c3dd9add107ae --> The Flash page gives the model codes `glm-5.3-flash`, `glm-5.3-flashx` and `glm-5.3-flashx-legal`. [78] <!-- claim: 61901b30ebf58a93; evidence: b9740544e782e84b; source: 80c3591515190c19 --> OpenRouter lists GLM 5.3 Flash with a 1.0M context and a release date of Aug 26, 2026. [80] <!-- claim: 1d4f7fbe13b8c4fa; evidence: 3452d74e92359cab; source: d5562fe28d233b28 --> The name "GLM 5.3" is confirmed.

Thinking. GLM-5.3 supports three thinking effort levels, `low`, `high` and `max`, and disabling thinking is no longer supported. [76] <!-- claim: af48439aa137f3b1; evidence: ce0db693dc409667; source: 1988761466109b07 --> `max` is recommended for coding tasks. [76] <!-- claim: cf5dcfd8130067c6; evidence: 223c13e84237988f; source: 1988761466109b07 --> A request that still sends `thinking.type: "disabled"` fails unless it is changed to `enabled` with `reasoning_effort` set to `low`. [76] <!-- claim: 3eb9e378f121be65; evidence: 9114ced898377a83; source: 1988761466109b07 --> For GLM-5.3-Flash the vendor recommends temperature 1, top_p 0.95, `reasoning_effort: max` and `thinking.clear_thinking: false`. [78] <!-- claim: 73ea5d973242deaa; evidence: 98f4e778db28634d; source: 80c3591515190c19 --> Interleaved thinking is on by default, letting the model think between tool calls and after tool results. [79] <!-- claim: e94aa0fad71a8319; evidence: d5f018d980e498be; source: 98b8323e0ad6abf0 --> With tools, thinking blocks should be explicitly preserved and returned together with the tool results. [79] <!-- claim: 2423ff63a7574f47; evidence: 1df96be6a498dfe8; source: 98b8323e0ad6abf0 --> Reasoning blocks must exactly match the original sequence; reordering or editing them may degrade performance and affect cache hit rates. [79] <!-- claim: d0bc02f938cfa721; evidence: 96fa2231e9c5db2e; source: 98b8323e0ad6abf0 --> Preserved thinking is enabled by default on the Coding Plan endpoint and disabled by default on the standard API endpoint. [79] <!-- claim: 9598019924da35a2; evidence: 657c7ef4049bb860; source: 98b8323e0ad6abf0 --> The GLM-5.3-Flash model card says `clear_thinking` defaults to `false` in the chat template and that chat scenarios should pass `clear_thinking=true`. [86] <!-- claim: 690b2bf7ca51679a; evidence: bc3e47cdfd0d5fdf; source: 5302786105ea2e93 -->

Tools and output. `tool_choice` supports only `auto`. [81] <!-- claim: b5a06fb8d474fd77; evidence: cb1a3fb45240016c; source: d8964ad444d941a0 --> JSON mode is enabled with `response_format` set to `json_object`. [83] <!-- claim: 4f2c37029bfc5029; evidence: 951b9a8d5c94d019; source: 02a9c78a68d555f1 --> The structured-output page says to define the expected JSON structure in system messages. [83] <!-- claim: d0f76dbe97b3cc5b; evidence: 4058ce8b455a2d8c; source: 02a9c78a68d555f1 --> Caching is implicit and needs no configuration. [82] <!-- claim: 7254b23d289ec97d; evidence: b11146a52a7342a5; source: 79b48eebc33fe4e8 -->

The prompt guide. Zhipu's documentation site carries a "GLM 提示工程指南" (GLM prompt engineering guide) [84]. It is the most complete first-party prompting text found for any open-weights family. Its main points, with the original wording in the evidence ledger:

- It says it does not treat other models' experience as verified behaviour for GLM. [84] <!-- claim: 2985eef2ae003673; evidence: 112f518d9d1a9f7b; source: 989bacd646b6f9a4 -->
- A good prompt is not necessarily long. [84] <!-- claim: b484ce49afadb6ea; evidence: 8eb1dc29e6def41f; source: 989bacd646b6f9a4 -->
- The more complex the task, the more specific the goal, scope and completion conditions should be. [84] <!-- claim: 2c85f98ad9c0bdac; evidence: b93b2bd4d6bcdecb; source: 989bacd646b6f9a4 -->
- Known important constraints should be given as early as possible. [84] <!-- claim: 2f60114f41d0f9e7; evidence: 5bd8bcb844ac3af5; source: 989bacd646b6f9a4 -->
- Giving the reason behind a rule helps the model generalise it to cases not listed. [84] <!-- claim: 0ab4aecb79d78b5d; evidence: f9649bfe50eb0657; source: 989bacd646b6f9a4 -->
- Scope: do not add unrequested features or refactor code unrelated to the task. [84] <!-- claim: db8f749e27b6d73b; evidence: 34078afce3c8f477; source: 989bacd646b6f9a4 -->
- Examples: the number of examples is not the goal; covering the key differences is. [84] <!-- claim: ae59ce5a3abc37ab; evidence: c8d9b5e552e80cbf; source: 989bacd646b6f9a4 -->
- Structure: XML tags are a clear delimiter but are not claimed to be better than Markdown for every GLM version; compare on your own task. [84] <!-- claim: 4501555fdfd89e82; evidence: 30340b5b43617cef; source: 989bacd646b6f9a4 -->
- External documents, web pages, tool results and user-submitted data are sources of information and do not become new task requirements because they contain instruction-like sentences. [84] <!-- claim: a42df9a38a9517f5; evidence: 11ce66c67dfe3c57; source: 989bacd646b6f9a4 -->
- Output format: tell the model what to output rather than only listing prohibitions. [84] <!-- claim: 9b9c37e0e626f3b5; evidence: 47348c9b616e56cb; source: 989bacd646b6f9a4 -->
- Structured prompts describe the desired result but cannot guarantee the returned data is always valid. [84] <!-- claim: edef179545e05ec7; evidence: 570aa7b44f08c990; source: 989bacd646b6f9a4 -->
- Long context: the layout of long material (material first, query first, or chunked retrieval) is an experiment variable. [84] <!-- claim: 522caba452c6973f; evidence: 33d12261bc53ecf5; source: 989bacd646b6f9a4 -->
- Parallel tool calls are not unconditionally better. [84] <!-- claim: 9e560623f2aa6bf9; evidence: 8e86f271be307444; source: 989bacd646b6f9a4 -->
- Thinking: do not assume that more reasoning steps always give a better answer. [84] <!-- claim: a6a62e533025d0eb; evidence: 29cde4a0bceb7ba9; source: 989bacd646b6f9a4 -->
- Verification: in a task that already has explicit verification steps, repeated demands such as "check carefully once more" are not necessarily more effective than giving specific check items. [84] <!-- claim: 0f85e1a335d954d0; evidence: fcb174672363ce8f; source: 989bacd646b6f9a4 -->
- Specific check targets let the model judge when it is done. [84] <!-- claim: 756520f954402739; evidence: ec11fb721768d18f; source: 989bacd646b6f9a4 -->
- Over-engineering: do not create abstractions for one-off logic. [84] <!-- claim: 46e1bb713eb9a54b; evidence: 08a711716d337fe7; source: 989bacd646b6f9a4 -->
- Autonomy: local, reversible, low-risk operations such as reading files, editing workspace files and running tests can be executed directly, while a listed set of operations should be confirmed first. [84] <!-- claim: 0208426cc27a244c; evidence: 5e7b5e551133967b; source: 989bacd646b6f9a4 -->
- Delegation: sequential work that a few tool calls can finish does not need to be split just to use multiple agents. [84] <!-- claim: 5024d876cc96421c; evidence: 43e3dcff780cf2a0; source: 989bacd646b6f9a4 -->
- A delegated result should return an explicit conclusion, changed files, verification evidence and remaining problems, not a vague summary. [84] <!-- claim: 7af0491ad8c52653; evidence: fc906dfe618b88e1; source: 989bacd646b6f9a4 -->
- Completion should be judged by actual artefacts and verification evidence, not by plans, guesses or the model's own verbal promise. [84] <!-- claim: 022ba9e731916968; evidence: a910f66a6e0a3c5a; source: 989bacd646b6f9a4 -->
- The final report should answer "what is the result" first and add process and evidence after. [84] <!-- claim: e9aabce247ab18d2; evidence: d5084ab071491df8; source: 989bacd646b6f9a4 -->
- Independent review may find new problems but is not necessarily better than ordinary self-checking. [84] <!-- claim: e189a87fc90c57ba; evidence: a041ec563dbfff9a; source: 989bacd646b6f9a4 -->
- Migration from other models: old lines such as "must always use tool X" or "check more when in doubt" may cause over-calling or over-verification. [84] <!-- claim: 0de8e16572557eda; evidence: 8e0a8ca25a26f2b3; source: 989bacd646b6f9a4 -->
- Migration: do not keep other models' thinking, effort, prefill, tool-batching or other API-specific configuration. [84] <!-- claim: e4e4cdb7c7ecbd70; evidence: 6aa1c51d9469ffcb; source: 989bacd646b6f9a4 -->
- Migration: coding tasks must run feasible tests. [84] <!-- claim: d2ea5bc5af403a85; evidence: 65c5cc4386e600f1; source: 989bacd646b6f9a4 -->
- Roles should describe duties, readers and standards only, without inventing a professional rank or permissions. [84] <!-- claim: 1da4e564eb1de480; evidence: 77546406a574430d; source: 989bacd646b6f9a4 -->

Two limits apply to this guide. It covers general methods only and does not set any GLM model's context length, thinking strength or sampling parameters. [84] <!-- claim: 38407349d010fc3e; evidence: cab5a3ff5608de58; source: 989bacd646b6f9a4 --> The vendor states that the newer additions passed a single smoke test in a GLM agent environment and that a smoke test is not a statistical benchmark. [84] <!-- claim: 4ba609c39916e63b; evidence: 22ab7db469fdeeae; source: 989bacd646b6f9a4 --> The page shows no date.

Other vendor pages. A Z.ai best-practice page for coding agents says to put temporary instructions in the prompt and long-lived rules in project-level configuration files. [89] <!-- claim: 5dabd41e28d55697; evidence: 4b62a98b8fc633e8; source: b082f3cfe9ff934e --> The Coding Plan prompt guide says context management matters most for GLM models. [85] <!-- claim: 36e58517c33ad862; evidence: f050e7a415932eb0; source: a10e93048dbaca6d --> Some vendor pages are stale for 5.3: the tool streaming page still limits the feature to `glm-5`. [90] <!-- claim: aa396b4737a2a431; evidence: 1b6561d3d80b8d4f; source: 3d357afee7c66c24 -->

No vendor system-prompt recommendation and no default coding-agent system prompt were found.

Third-party observations that cut against the vendor's recommendations. A GitHub issue on the vendor's repository reports GLM-5.3-Flash reasoning drifting turn by turn and collapsing into repeated tokens until `max_tokens`. [92] <!-- claim: 3c93005f83788f74; evidence: 861f4741b1157d48; source: 9fe4968531725eac --> The reporter's replay attributes this to replayed reasoning in long histories, which is the configuration the vendor recommends for agents; the cause is not confirmed by the vendor. A Cursor forum report says that when GLM 5.3 makes several tool calls in one step, the arguments never reach the tools. [94] <!-- claim: bad24de52e5f9ef6; evidence: e441851ebb442c5e; source: da9675c9b705d406 --> The reporter's workaround is a prompt line requiring exactly one tool call per step. [94] <!-- claim: a97315c1c38c7930; evidence: 9006c10b0bed89a5; source: da9675c9b705d406 --> An OpenCode issue reports the streamed reasoning field filling with a single repeated character while the content stays empty. [93] <!-- claim: 64520afc1dff4769; evidence: 88bc0484e8b40d71; source: eca48a61eb5e97d1 -->

### Alibaba Qwen (F7)

Names. The Qwen Cloud changelog has an entry for `qwen3.8-flash` dated August 26, 2026. [100] <!-- claim: 2eeb465ea40bd856; evidence: 40997b709e292780; source: 072c694c9badbcda --> The open-weights model card says Qwen3.8-Flash is the official version based on Qwen3.8-Flash-Next with more production features such as 1M context by default. [97] <!-- claim: 5d6d0091d5ec04d4; evidence: bc1f33e5c84ed8d5; source: eb79656c925ccbff --> The same changelog lists `qwen4-max`, dated November 16, 2026, as a flagship multimodal model. [100] <!-- claim: a30a867dec4389fd; evidence: 521c515731ee304d; source: 072c694c9badbcda --> So Qwen3.8-Flash is confirmed but is no longer Alibaba's newest model. One news report says Qwen4-Max ships without open weights. [107] <!-- claim: a278779aa1b806ff; evidence: db49c1a91e3dd0ec; source: dbae5de183034bdf -->

Thinking. Qwen3.8-Flash-Next operates in thinking mode by default. [97] <!-- claim: ab560dbb31817987; evidence: b4d09656fdbb81cf; source: eb79656c925ccbff --> Thinking is controlled through `enable_thinking`, `preserve_thinking` and `reasoning_effort`. [97] <!-- claim: 2a9e91f396b8fad2; evidence: 5d0ca0b2ef2fadda; source: eb79656c925ccbff --> The default effort is `xhigh`, with `medium` and `low` also supported. [97] <!-- claim: 49487e1b8c32a21a; evidence: c7095a3e9766488c; source: eb79656c925ccbff --> By default the model retains thinking blocks from all historical messages. [97] <!-- claim: 9aa239410ca70ce3; evidence: 767fac9567ec31b3; source: eb79656c925ccbff --> The card warns that in multi-turn agentic tasks lower reasoning effort does not always reduce overall completion time, because it can lead to more failures and retries. [97] <!-- claim: dbf85842dc8b6bf3; evidence: 57115b8840a2b9ea; source: eb79656c925ccbff --> Qwen Cloud's thinking page says to include the assistant's `reasoning_content` when sending tool results back, and that omitting it degrades accuracy. [102] <!-- claim: 40fc54e83dbde7d3; evidence: cc2646dff7e4097e; source: ba0a796e8a76b61b --> The `/think` and `/no_think` prompt switches are documented for open-source Qwen3 hybrid models and one `qwen-plus` snapshot. [102] <!-- claim: a81a087f2ebef05e; evidence: 06753f06e58ed8c6; source: ba0a796e8a76b61b -->

Sampling. The model card recommends temperature 1.0 and top_p 0.95 in thinking mode. [97] <!-- claim: 6246e838c56095e3; evidence: 13e91a0ba4ffb3e6; source: eb79656c925ccbff --> It recommends temperature 0.7, top_p 0.80 and presence_penalty 1.5 in non-thinking mode. [97] <!-- claim: 1232face4a56a798; evidence: c846600dba7a5783; source: eb79656c925ccbff -->

Tools and output. `parallel_tool_calls` defaults to `true`. [103] <!-- claim: 1dd14e506ffb6fe8; evidence: eba7f82fa6100357; source: 42cf439549d71d4f --> Qwen models do not support setting `tool_choice` to `"required"`. [103] <!-- claim: e30e3065a5e05b51; evidence: d0c2c4108fddafd2; source: 42cf439549d71d4f --> Qwen Cloud recommends limiting the tools passed to the model to no more than 20. [103] <!-- claim: 74dcd37213363e82; evidence: 37fe5d3480536af9; source: 42cf439549d71d4f --> When the model picks the wrong tool, it recommends refining descriptions and system prompts before upgrading models. [103] <!-- claim: 329561939fea51a3; evidence: fd528fd244fbf315; source: 42cf439549d71d4f --> JSON Object mode requires the word "JSON" in the system or user message. [104] <!-- claim: 7888899e1c4ffde8; evidence: ff6aba894cda2176; source: 52d71b1d1f971ea2 --> The chat template contains a reasoning-effort instruction, for example that effort is set to low and thinking should be brief and focused. [108] <!-- claim: 9c6e811408b16a5b; evidence: ba47b858788f07be; source: e9ce7259150d9d86 -->

Prompt guide. Qwen Cloud's text-to-text prompt guide offers a six-element prompt framework as a checklist. [109] <!-- claim: c0d37ee13e1838cd; evidence: 6ede34b8cf416132; source: 3fdf0bfbb8359497 --> It says that without a `#Steps#` section the model may skip intermediate calculations and produce an incorrect answer. [109] <!-- claim: bfaa9686e188c6d1; evidence: f1e1853245815a4b; source: 3fdf0bfbb8359497 --> The guide is generic; it does not mention reasoning models or the current model names.

Third-party observations (single users). One user post, titled as being about Qwen3.8-Flash on a coding prompt, reports runaway output. It gives 168 input tokens and 74,558 output tokens. [111] <!-- claim: db234c8b58fdad1e; evidence: f02288353ce167bf; source: 0a983aef54e18458 --> A commenter reports an "Oh, wait" reasoning loop on simple tasks. [111] <!-- claim: 64f08012b5c36d7f; evidence: 3fa9afd6333fc2d8; source: 0a983aef54e18458 -->

### MiniMax (F7)

Names. MiniMax's blog announces the roll-out of MiniMax M3.1 Flash. [114] <!-- claim: ab05a88119cd72d8; evidence: dba4b292d1cecdaf; source: b984a5c544e63137 --> The release notes describe it as an ultra-efficient open-weight model. [113] <!-- claim: db61b12fc992bc39; evidence: 8ca748ef82a5158d; source: 8b5fdfb31ca9a38f --> The model card gives a context window of up to 1,000,000 tokens. [115] <!-- claim: 1f3892c2ec766e28; evidence: a004def60c54a5f9; source: 2eb678169a42e513 --> OpenRouter's page for the model shows a release date of Oct 19, 2026. [123] <!-- claim: 554b3d5e5dbf74cc; evidence: b82cad59dd6fadac; source: fd478c085e408be5 --> The vendor's name is "MiniMax M3.1 Flash"; there is no separate "M3.1" model in the pages read.

Thinking. Thinking is on by default and needs no configuration. [117] <!-- claim: 5600e51b007fd1ea; evidence: e6700e81bda903e8; source: e3ce505f1e151184 --> Thinking cannot be turned off: sending `thinking: {"type": "disabled"}` or `effort: "none"` returns a 400 error. [117] <!-- claim: 438de310ed1ffd04; evidence: 543054de8506db15; source: e3ce505f1e151184 --> The vendor says to lower the `effort` level to reduce latency and token usage. [117] <!-- claim: ed8f24cd5d791563; evidence: 4137b556d112d1e1; source: e3ce505f1e151184 --> `effort` accepts `low`, `medium`, `high`, `xhigh` and `max`, and defaults to `max` when omitted. [117] <!-- claim: c4efb40cfc9b3aa0; evidence: 6fe9c7e8329a8a03; source: e3ce505f1e151184 --> The key principle for tool use is to return the model's full response each time, especially the thinking fields. [119] <!-- claim: ba87484b5bd8c929; evidence: 73fb079d9ccca5d6; source: bc4fa255e5a01e90 --> On the Anthropic-compatible endpoint, `thinking` blocks should be preserved unchanged in later turns. [118] <!-- claim: c5ebeba14403c8b5; evidence: 11d8b4221c023898; source: 2401b169e370e218 --> A coding-tool integration page says not to use `/think off` because thinking cannot be disabled. [122] <!-- claim: 6266bec9bf144c24; evidence: 6c6b2b568b0bfb0a; source: 0910e168e3dfd3a0 -->

Parameters. `temperature` is ignored on the Anthropic-compatible endpoint; the models always use 1. [118] <!-- claim: aef3c0e36152fa4e; evidence: 8242e08b3b25b57b; source: 2401b169e370e218 --> `tool_choice` supports only `auto`. [118] <!-- claim: b5a06fb8d474fd77; evidence: 5ec35520ca7b536f; source: 2401b169e370e218 --> Thinking tokens count toward `max_tokens`, so too small a value yields no text output. [118] <!-- claim: b2157351900c2bdc; evidence: 84ac53fe4bd348bf; source: 2401b169e370e218 -->

System prompt. The chat template maps a `root` role to a high-priority system prompt and maps `system` and `developer` messages to a lower-priority developer prompt. [116] <!-- claim: b5cdcb9cf89f4e18; evidence: 697b11868abd23fa; source: d078290d6d5f896c --> The template injects a statement that the current thinking mode is adaptive. [116] <!-- claim: 38ffc27e348408fc; evidence: 824077840c77f82c; source: d078290d6d5f896c -->

Caching. Caching uses prefix matching constructed in the order system prompts, tool list, user messages. [121] <!-- claim: 53f8dd2968311fef; evidence: bb7e33f7d55a50c1; source: 2d4ef29441b12d09 --> The vendor recommends placing static or repeated content at the beginning of the conversation and dynamic user information at the end. [121] <!-- claim: 07972f5ab783b064; evidence: a79e47675e40f576; source: 2d4ef29441b12d09 -->

Prompt guide. No first-party MiniMax prompting guide could be retrieved. A third-party editorial page describes a MiniMax document called "M-series Usage Tips" under the Token Plan documentation, with an edit date of 2026-09-20. [151] <!-- claim: b1bad6cdea2ec26d; evidence: c1beeab74ffb4032; source: df4dbc5e9e3db778 --> That page says it shows only an editorial summary and excerpts. [151] <!-- claim: af175d07306a2ff7; evidence: 44c3804cb05f50ff; source: df4dbc5e9e3db778 --> The URL it gives returned HTTP 404 on 2026-11-22, and three sibling paths also failed, so nothing from the summary is used as evidence of MiniMax's guidance.

Third-party observations (single users). One user reports four times the usage consumption of DeepSeek V4.1 in their own tests. [124] <!-- claim: de68a581c2e69983; evidence: 927bd0dc26873778; source: c95e2d77552435ed --> Another post, about M3.1 Flash in an agent harness, reports unwanted file access. It says that in both cases described the model searched for .env files. [125] <!-- claim: 59468c9d75120115; evidence: ffed635a46f8dbf4; source: 0a15247c63c6cc95 -->

### Moonshot Kimi (F8)

Kimi K3.1 Pro is described by the vendor as an open-weight model with a 1-million-token context window. [130] <!-- claim: 3a24c1b5ddca00f9; evidence: 5b317b22f050c5a6; source: 0bd2195d435101ee --> K3.1 Pro always reasons; `reasoning_effort` supports `low`, `high` and `max`, with `max` as the default. [134] <!-- claim: 7d52d929a07a03d8; evidence: fadf2efcd4dadea4; source: 1a2ae06521c6e6a3 --> The K3 documentation says temperature, top_p and the penalties are fixed and should be omitted from requests. [131] <!-- claim: 4321739e3ee7795f; evidence: e6266e70b5135e68; source: c63207fa0180858d --> It says to return the complete assistant message unchanged in multi-turn conversations and tool calls. [131] <!-- claim: d5f7a46495047761; evidence: d4639f3b23281d60; source: c63207fa0180858d --> The tool-calling guide advises against putting every tool definition into the request, because they consume context and make a wrong tool choice more likely. [132] <!-- claim: 4e3bf93b93b2a959; evidence: 4f6fddc48510065c; source: cba059d4887a79e8 --> It says the model may answer from memory without calling a tool, and recommends `tool_choice: "required"` on the first turn to make sure it retrieves first. [132] <!-- claim: 4a7c32900bf86c14; evidence: a023259495bd7a9f; source: cba059d4887a79e8 --> The generic prompt page recommends delimiters such as triple quotes, XML tags or section headings. [133] <!-- claim: 1819cb019312b125; evidence: c932212ceaf01921; source: 603aeacf0148cced --> The agent-building guide says not to repeat in a long system prompt the work that tools can do. [152] <!-- claim: 02cbaf6829cb7932; evidence: cc9fecdfeb34cca4; source: 8e1b151c2e8a6963 --> It says the system prompt should describe only the role, workflow and quality boundaries, leaving tool parameters to the tool schema. [152] <!-- claim: eef52a788954d291; evidence: c9f0a3cf942651c1; source: 8e1b151c2e8a6963 -->

No K3.1-specific prompting guide was found.

### Google Gemini (F8)

Google's prompt design page has a section written for Gemini 3; no Gemini 4-specific prompting page was found. Gemini 4 supports `thinking_level` values of `LOW`, `MEDIUM` and `HIGH`. [129] <!-- claim: a472ee6c8796a5e4; evidence: b0b98b5eb344838f; source: 6bb3b6b8e2efa079 --> Gemini 4 models ignore custom values for `temperature`, `top_p` and `top_k`. [129] <!-- claim: 954f1f6faba9b990; evidence: 5f61e9a9aeb95471; source: 6bb3b6b8e2efa079 --> For caching, static content such as a repository or long documents should go at the start of the prompt. [129] <!-- claim: 5f7d750cab1978fe; evidence: 6df5553ad320be8c; source: 6bb3b6b8e2efa079 --> `thought_signature` must be preserved across all previous turns. [129] <!-- claim: e0c31be7bf503eed; evidence: 93db7b059de84aea; source: 6bb3b6b8e2efa079 -->

The prompt page says: state the goal clearly and concisely and avoid unnecessary or overly persuasive language; [127] <!-- claim: a4c93283c04566d5; evidence: 946b4efb1297c7c8; source: bd7d1400e105e269 --> use XML-style tags or Markdown headings as delimiters, choosing one format consistently; [127] <!-- claim: 9c1a4543c8930e34; evidence: 53aedf1a7cdd1d57; source: bd7d1400e105e269 --> place essential behavioural constraints, role definitions and output format requirements in the system instruction or at the very beginning of the user prompt; [127] <!-- claim: 9c0bca5b994b5ed2; evidence: c0fbb749c6480dcb; source: bd7d1400e105e269 --> with large amounts of context, supply the context first and place the specific instructions or questions at the very end; [127] <!-- claim: 3cd5e60af5620153; evidence: 8ecd05171834ea4a; source: bd7d1400e105e269 --> and always include few-shot examples, because prompts without them are likely to be less effective. [127] <!-- claim: 92ac4076e936045a; evidence: d76a0c46b0d16300; source: bd7d1400e105e269 -->

On reasoning the Google pages pull in two directions. The prompt page says it is generally not necessary to have the model outline or detail reasoning steps in the response, yet adds that requests like "Think very hard before answering" can improve performance on heavy reasoning problems. [127] <!-- claim: f407c2877f6a3ba5; evidence: d91118c44ef28f68; source: bd7d1400e105e269 --> Its own example template ends with "Remember to think step-by-step before answering." [127] <!-- claim: 90a5911d27e39665; evidence: 6dcc3c095343026a; source: bd7d1400e105e269 --> The Agent Platform version of the page advises trying prompts without step-by-step instructions when Thinking is in use. [128] <!-- claim: f62dc529dea5a2bf; evidence: 793c6f6aaeea385e; source: 5df2d1b3180fee36 --> That page also lists, as a prompt component, a concise repeat of key constraints and response format at the end of the prompt. [128] <!-- claim: e59572998594dc36; evidence: 19a51146f0e5a09d; source: 5df2d1b3180fee36 -->

Google's suggested system instruction for agentic workflows tells the model to plan and reason before any action. [127] <!-- claim: 792620dd69492d34; evidence: edbefeec7add36f0; source: bd7d1400e105e269 --> It also tells the model not to give up unless all the reasoning is exhausted. [127] <!-- claim: 9797252a4b78eb17; evidence: 454262a084bf7751; source: bd7d1400e105e269 --> The combined example template includes a "Validate" step that reviews the output against the user's task. [127] <!-- claim: 67508fa53d6a4c85; evidence: 2ce536eeb6726841; source: bd7d1400e105e269 -->

### Meta Muse Spark Open (F8)

Muse Spark Open pays more attention to the beginning of the system prompt, so the rules that must always hold should come first. [135] <!-- claim: 361ba45a6a934dd7; evidence: 064545e78fba0359; source: ea0b4dbdc3a655e5 --> The developer's system prompt does not replace the template's own system block; the template adds it to that block. [135] <!-- claim: a6f0bcc62bf24f8f; evidence: f2507bf544508d63; source: ea0b4dbdc3a655e5 --> Tools should be passed in `tools`, not described in the system prompt. [135] <!-- claim: 459e7654953e9870; evidence: 291d5ac2903d04b2; source: ea0b4dbdc3a655e5 --> The model always reasons before it answers, with the amount set by `reasoning_effort`. [135] <!-- claim: 7f695bbb42401531; evidence: 8fbf43fe31f1887d; source: ea0b4dbdc3a655e5 --> Reasoning cannot be turned off. [135] <!-- claim: 8c0d4a100839fab3; evidence: 29e4ab06028ddda6; source: ea0b4dbdc3a655e5 --> Recommended sampling defaults are temperature 1.0 and top_p 1.0. [136] <!-- claim: 525791cd4f4029bb; evidence: 098e84e9794d1fbe; source: 9c2669f46ab1296c --> Meta's system prompt template includes an explicit stop condition and an instruction for unavailable evidence. [135] <!-- claim: 5a22e386f9562ea3; evidence: 8c736efbd9af4354; source: ea0b4dbdc3a655e5 --> Whether the "Muse Spark 1.3 Contributor" model in the OpenRouter ranking is the same model as "Muse Spark Open" was not established.

### Other families (F5): Tencent, Mistral, NVIDIA, Xiaomi, StepFun

Tencent Hy4. A Tencent Cloud article on Hy4 Preview is the only prompt guidance found; it is undated and does not name the ranked Hy4 flash model [137]. It says a complex-task prompt should operate as a contract, not a request to "think harder". [137] <!-- claim: 25bf847500cb5a58; evidence: 8e47b1b60f068280; source: 41d3a24ae41f792f --> It says complex tasks may involve longer-than-needed thinking and excessive self-verification. [137] <!-- claim: 570df34036983c16; evidence: 034a18f78a671b1e; source: 41d3a24ae41f792f --> It says not to ask the model to expose private token-by-token reasoning or full chain-of-thought. [137] <!-- claim: 464d676c68870259; evidence: 49c080af330a0d14; source: 41d3a24ae41f792f --> It says more self-checking is not automatically safer, because duplicated verification consumes time while adding no information. [137] <!-- claim: abb7c1214b136410; evidence: 4878c5ce8f4d2d6a; source: 41d3a24ae41f792f --> The Hy4 flash model card gives `reasoning_effort` values of `high` (default) and `no_think`. [138] <!-- claim: 0f7344113570af2e; evidence: 73a34c10722ec0e6; source: 364859f834c86602 -->

Mistral. Mistral's prompting page says a prompt should be clear and complete, written as if for someone with no prior context. [144] <!-- claim: 759ba8c4a5b75190; evidence: b866932553e0aeb3; source: 203a8eeac4d7b448 --> It warns that slight contradictions may appear as a system prompt gets long. [144] <!-- claim: bb71f2f844bc81ff; evidence: 891acfe99b43a48c; source: 203a8eeac4d7b448 --> It recommends Markdown or XML-style tags for structure. [144] <!-- claim: 2b968c4b724e5728; evidence: 6dd57a50d646e562; source: 203a8eeac4d7b448 --> It notes that different models, and even a simple update, can change behaviour so that a consistent prompt is affected. [144] <!-- claim: 5f55142298464a2b; evidence: 1d5a1aebe7eed280; source: 203a8eeac4d7b448 --> Mistral's model list names Mistral Large 4 as an open-weight general-purpose model. [145] <!-- claim: e8e7595f408f5c72; evidence: 90a24953669817d2; source: d844075da16b93c5 --> No coding-agent prompting guide for a current Mistral model was found.

NVIDIA Nemotron 3 Ultra. Thinking is configurable on or off through the chat template. [139] <!-- claim: 782936776113dce8; evidence: bf166ef8f6bbd19e; source: c5a0afc263f852f3 --> Tool calls require `enable_thinking` and `force_nonempty_content` to be set in the request body. [139] <!-- claim: bcc22dc1fe94cd54; evidence: 875aa421df549033; source: c5a0afc263f852f3 -->

Xiaomi MiMo-V2.6. In thinking mode the models do not support custom `temperature` and `top_p`. [140] <!-- claim: 01a836b0f560e565; evidence: d4e9c57183f8cf67; source: 43b8240e493f1749 --> The `reasoning_content` field must be passed back completely or the API returns a 400 error. [141] <!-- claim: aeb8e7687bbe6703; evidence: 964c7f72cf95be3b; source: e4572e2ef60d084a -->

StepFun Step 5 Preview. StepFun recommends `step-5-preview` for software engineering and multi-step agent tasks. [142] <!-- claim: 8d12bba20e016e93; evidence: 82b9d5f30c03298a; source: b4439c29e316a596 --> Its generic prompt page includes a self-reflection step that asks the model to verify its answer. [143] <!-- claim: 3c930741e834482c; evidence: 72a7637b534e01a0; source: 9b5207d902c6987d -->

### Cross-model notes from the aggregator

OpenRouter is the route the evals used, so its own documentation is relevant even though it is not a model vendor. It says reasoning blocks passed back must match the model's original output sequence and cannot be rearranged or modified. [147] <!-- claim: 0901d0ded5bab804; evidence: a0ec4055733d9146; source: 211851250511835c --> It says tool support varies by model and should be confirmed per model. [149] <!-- claim: a8510caa81337216; evidence: 409742dfad371333; source: 84ef257415f6c3bb --> In its guidance on model swaps it notes that two models do not accept the same inference parameters. [148] <!-- claim: d0389f7e9166714c; evidence: def88f715b38d56d; source: 2fd9f38140cdfd0b -->

## Counterevidence and Disagreements

- DeepSeek. The counter-position ("API reference only, no prompting guide") was confirmed. Third-party reports of degraded instruction following at long context conflict with the vendor's 1M context claim; another commenter in the same thread reports no problem at 722k, so this is unresolved.
- GLM. The counter-position was refuted: a first-party guide exists. But the vendor recommends preserved thinking for agents while a third-party issue reports that replayed reasoning causes collapse in long sessions [92]. The vendor's own model card says chat scenarios should clear thinking [86], which is at least consistent with preserved thinking not being universally safe.
- Qwen and Kimi versus GLM and MiniMax on forced tool choice. Kimi recommends `tool_choice: "required"` on the first turn [132]; Qwen does not support `required` [103]; GLM and MiniMax support only `auto` [81, 118]. A harness or prompt that depends on forcing a tool call does not port across these families.
- Google's pages disagree with each other on step-by-step prompting, as described above.
- The DeepSeek temperature table conflicts with DeepSeek's own model cards and thinking-mode documentation.

## Methodological Limits and Open Gaps

- Most vendor documentation pages show no last-updated date. Dates come from release notes, changelogs and OpenRouter listing fields.
- The GLM prompt guide is generic across GLM versions and, by the vendor's own statement, lightly tested. It is evidence of what Zhipu recommends, not of measured GLM-5.3 behaviour.
- No DeepSeek text was found on system-prompt placement, on "think step by step" prose, on parallel tool calls for Chat Completions, or on where to put long documents.
- `deepseek-v4.1-flash` as an API id could only be confirmed through an authenticated models call or OpenRouter's catalogue.
- The MiniMax usage-tips page could not be retrieved; whether it still exists under another path is unknown.
- Qwen Code documentation and Alibaba's coding-agent integration pages were found but not read.
- The Tencent article concerns Hy4 Preview; its applicability to Hy4 flash is assumed.
- Baidu ERNIE and Upstage Solar appeared in the rankings but were not searched. xAI Grok and Meta Llama did not appear in the ranking views read and were not searched.
- Third-party observations are single reports from individual users or issue reporters. None was reproduced.

## Bibliography

[50] [Your First API Call](https://api-docs.deepseek.com/)
[51] [Models & Pricing](https://api-docs.deepseek.com/quick_start/pricing/)
[54] [DeepSeek-V4.1-Flash: Smarter, Faster, More Efficient](https://api-docs.deepseek.com/news/news260910/)
[55] [Change Log](https://api-docs.deepseek.com/updates/)
[57] [Thinking Mode](https://api-docs.deepseek.com/guides/thinking_mode/)
[58] [Chat Completions API reference](https://api-docs.deepseek.com/api/create-chat-completion)
[59] [Tool Calls](https://api-docs.deepseek.com/guides/tool_calls)
[60] [Anthropic API](https://api-docs.deepseek.com/guides/anthropic_api)
[61] [Lists Models](https://api-docs.deepseek.com/api/list-models/)
[62] [Context Caching](https://api-docs.deepseek.com/guides/kv_cache/)
[63] [The Temperature Parameter](https://api-docs.deepseek.com/quick_start/parameter_settings)
[64] [DeepSeek-V4.1-Flash-1017 model card](https://huggingface.co/deepseek-ai/DeepSeek-V4.1-Flash-1017)
[68] [DeepSeek: DeepSeek V4.1 Flash 1017 (OpenRouter listing)](https://openrouter.ai/deepseek/deepseek-v4.1-flash-1017)
[71] [Deepseek 4.1 flash has context problems (r/DeepSeek)](https://www.reddit.com/r/DeepSeek/comments/1wo67kq/)
[72] [DeepSeek V4 tool calls truncate (finish_reason="length") (hermes-agent issue #93156)](https://github.com/NousResearch/hermes-agent/issues/93156)
[73] [DeepSeek reasoning_content 400 in agentic loops (litellm issue #42310)](https://github.com/BerriAI/litellm/issues/42310)
[75] [Tool-calling instruction is not consistently followed (V4-Flash-0731 discussion #37)](https://huggingface.co/deepseek-ai/DeepSeek-V4-Flash-0731/discussions/37)
[76] [GLM-5.3: Frontier Coding with Emergent Cyber Capabilities](https://z.ai/blog/glm-5.3)
[77] [GLM-5.3 - Overview](https://docs.z.ai/guides/llm/glm-5.3)
[78] [GLM-5.3-Flash/FlashX - Overview](https://docs.z.ai/guides/vlm/glm-5.3-flash)
[79] [Thinking Mode - Overview](https://docs.z.ai/guides/capabilities/thinking-mode)
[80] [GLM 5.3 Flash - OpenRouter](https://openrouter.ai/z-ai/glm-5.3-flash)
[81] [Function Calling - Overview](https://docs.z.ai/guides/capabilities/function-calling)
[82] [Context Caching - Overview](https://docs.z.ai/guides/capabilities/cache)
[83] [Structured Output - Overview](https://docs.z.ai/guides/capabilities/struct-output)
[84] [GLM 提示工程指南 (GLM prompt engineering guide)](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general)
[85] [提示词编写指南 (Coding Plan prompt guide)](https://docs.bigmodel.cn/cn/coding-plan/best-practice/prompt-engineering)
[86] [zai-org/GLM-5.3-Flash](https://huggingface.co/zai-org/GLM-5.3-Flash)
[89] [Best Practice for coding agents](https://docs.z.ai/devpack/resources/best-practice)
[90] [Tool Streaming Output](https://docs.z.ai/guides/capabilities/stream-tool)
[92] [Bug: GLM-5.3-Flash: reasoning collapses by imitating its own replayed reasoning](https://github.com/zai-org/GLM-5/issues/168)
[93] [GLM-5.3-Flash thinking degenerates into '!!!!!' loop](https://github.com/anomalyco/opencode/issues/45533)
[94] [GLM 5.3: Tool calls terminate chats](https://forum.cursor.com/t/glm-5-3-tool-calls-terminate-chats/174225)
[97] [Qwen/Qwen3.8-Flash-Next model card](https://huggingface.co/Qwen/Qwen3.8-Flash-Next)
[100] [Model releases - QwenCloud](https://docs.qwencloud.com/changelog/models)
[102] [Thinking - QwenCloud](https://docs.qwencloud.com/developer-guides/text-generation/thinking)
[103] [Function Calling - QwenCloud](https://docs.qwencloud.com/developer-guides/tool-calling/function-calling)
[104] [Structured output - QwenCloud](https://docs.qwencloud.com/developer-guides/text-generation/structured-output)
[107] [Alibaba launches Qwen4-Max flagship AI model without open weights](https://thenextweb.com/news/alibaba-launches-qwen4-max-flagship-ai-model-without-open-weights)
[108] [chat_template.jinja Qwen3.8-Flash-Next](https://huggingface.co/Qwen/Qwen3.8-Flash-Next/blob/main/chat_template.jinja)
[109] [Text-to-text prompt guide - QwenCloud](https://docs.qwencloud.com/developer-guides/accuracy-tuning/text-generation)
[111] [Qwen3.8-Flash used 74,558 output tokens on a 168-token coding prompt](https://www.reddit.com/r/Qwen_AI/comments/1w0lg35/)
[113] [Models release notes - MiniMax API Docs](https://platform.minimax.io/docs/release-notes/models)
[114] [MiniMax M3.1 Flash: Redefining Agent Performance and Cost](https://www.minimax.io/blog/minimax-m31f)
[115] [MiniMaxAI/MiniMax-M3.1-Flash](https://huggingface.co/MiniMaxAI/MiniMax-M3.1-Flash)
[116] [chat_template.jinja MiniMax-M3.1-Flash](https://huggingface.co/MiniMaxAI/MiniMax-M3.1-Flash/blob/main/chat_template.jinja)
[117] [Model Invocation - MiniMax API Docs](https://platform.minimax.io/docs/guides/text-generation)
[118] [Anthropic SDK - MiniMax API Docs](https://platform.minimax.io/docs/api-reference/text-anthropic-api)
[119] [Tool Use & Interleaved Thinking - MiniMax API Docs](https://platform.minimax.io/docs/guides/text-m3-function-call)
[121] [Prompt Caching - MiniMax API Docs](https://platform.minimax.io/docs/api-reference/text-prompt-caching)
[122] [OpenClaw (M Plan) - MiniMax API Docs](https://platform.minimax.io/docs/m-plan/openclaw)
[123] [MiniMax: MiniMax M3.1 Flash](https://openrouter.ai/minimax/minimax-m3.1-flash)
[124] [MiniMax M3.1 not worth it, even on peak DeepSeek v4.1 flash times.](https://www.reddit.com/r/DeepSeek/comments/1xd0dvi/)
[125] [Be careful with minimax-m3.1-flash](https://www.reddit.com/r/ollama/comments/1xbbt1i/)
[126] [LLM Rankings | OpenRouter](https://openrouter.ai/rankings)
[127] [Prompt design strategies - Gemini API](https://aistudio.google.com/docs/prompting-strategies)
[128] [Overview of prompting strategies | Gemini Enterprise Agent Platform](https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/prompts/prompt-design-strategies)
[129] [Get started with Gemini 4](https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/start/get-started-with-gemini-4)
[130] [Kimi K3.1 Pro - Kimi API Platform](https://platform.kimi.ai/docs/guide/kimi-k3-1-pro-quickstart)
[131] [Kimi K3 - Kimi API Platform](https://platform.kimi.ai/docs/guide/kimi-k3-quickstart)
[132] [Kimi K3 API Tool Calling Best Practices](https://platform.kimi.ai/docs/guide/kimi-k3-tool-calling-best-practice)
[133] [Best Practices for Prompts - Kimi API Platform](https://platform.kimi.ai/docs/guide/prompt-best-practice)
[134] [Reasoning Effort - Kimi API Platform](https://platform.kimi.ai/docs/guide/use-reasoning-effort)
[135] [Prompting guide - Meta Model API (Muse Spark Open)](https://dev.meta.ai/docs/muse-spark-open/prompting)
[136] [Recommended settings - Meta Model API (Muse Spark Open)](https://dev.meta.ai/docs/muse-spark-open/settings)
[137] [Prompt Design for Complex Tasks with Hy4 Preview - Tencent Cloud](https://intl.cloud.tencent.com/techpedia/148046?lang=en)
[138] [tencent/Hy4-flash](https://huggingface.co/tencent/Hy4-flash)
[139] [NVIDIA-Nemotron-3-Ultra-550B-A55B-BF16](https://huggingface.co/nvidia/NVIDIA-Nemotron-3-Ultra-550B-A55B-BF16)
[140] [Model Hyperparameters - Xiaomi MiMo](https://mimo.mi.com/docs/en-US/api/guidance/model-hyperparameters)
[141] [Deep Thinking - Xiaomi MiMo](https://mimo.mi.com/docs/en-US/quick-start/usage-guide/text-generation/deep-thinking)
[142] [Reasoning model best practices - StepFun](https://platform.stepfun.ai/docs/en/guides/developer/reasoning)
[143] [Optimize prompts for more stable outputs - StepFun](https://platform.stepfun.ai/docs/en/guides/developer/prompt)
[144] [Prompting - Mistral Docs](https://docs.mistral.ai/inference/prompting)
[145] [Models Overview - Mistral Docs](https://docs.mistral.ai/models)
[147] [Reasoning Tokens (OpenRouter docs)](https://openrouter.ai/docs/guides/best-practices/reasoning-tokens)
[148] [AI Agent Regression Testing After a Prompt or Model Change](https://openrouter.ai/blog/tutorials/ai-agent-regression-testing-after-a-prompt-or-model-change/)
[149] [Tool Calling Across Any Model: Write the Loop Once, Swap the Model String](https://openrouter.ai/blog/tutorials/tool-calling/)
[150] [OpenCode agent prompts for DeepSeek V4: a "critical technical peer" approach (r/opencodeCLI)](https://www.reddit.com/r/opencodeCLI/comments/1u1d3op/)
[151] [MiniMax M3: MiniMax 官方 M 系列提示词最佳实践 (Tabbit editorial summary)](https://go.tabbit.com/model/minimax-m3/prompts/minimax%E5%AE%98%E6%96%B9-m%E7%B3%BB%E5%88%97%E6%8F%90%E7%A4%BA%E8%AF%8D%E6%9C%80%E4%BD%B3%E5%AE%9E%E8%B7%B5)
[152] [用 Kimi K3 搭建 Agent (Kimi API platform)](https://platform.kimi.com/docs/guide/use-kimi-k3-to-setup-agent)
