# Does the prompting-guide digest need updating? Research report, 2026-11-22

Subject: `guide-digest.md` of the prompting-guide-roast skill (research dates 2026-09-29 for Claude and 2026-10-01 for OpenAI). Mode: Deep. Nothing in the prompting-guide-roast repository was edited; this report only proposes changes.

Detailed evidence is in four dossiers:

- [dossier-claude.md](dossier-claude.md): Anthropic guidance since late September
- [dossier-openai.md](dossier-openai.md): OpenAI and Codex guidance since early October
- [dossier-open-weights.md](dossier-open-weights.md): DeepSeek, GLM, Qwen, MiniMax and the other OpenRouter-ranked families
- [dossier-common-denominator.md](dossier-common-denominator.md): the cross-family rule set and its conflicts

## 1. Short answer

**Claude: yes, update.** Two model guides are new and one behaviour reversed. The three most important changes:

1. Add Claude Fable 5.2 as a reader and take in its new patterns: code-ownership framing that overrides a scope fence, approval rules and "never" rules that over-trigger, cautions that pile up in notes and memory, and a token budget shown to the model.
2. Add Claude Haiku 5.5 guidance. It joins Sonnet 5.5 on the "needs a concrete check" side of X06, over-triggers on blanket "always search" lines, and stops early at low effort.
3. Fix what the newer guides make stale: "answer directly" lines no longer reduce thinking on Fable 5.2 or Haiku 5.5, the Opus 5.5 "treat that answer as done" chat lines hurt Fable 5.2, and the host limits in X03 and C08 need per-host numbers.

**OpenAI / Codex: yes, update.** GPT-6.2 Astra and Sol shipped on 2026-11-17 and the guide the digest cites now opens on 6.2. The three most important changes:

1. Add `gpt-6.2-astra` and `gpt-6.2-sol` as readers and stop treating Sol as "inferred from Astra": GPT-6.2 Sol has first-party guidance and is the Codex default. The existing O entries stay valid for GPT-6 Astra.
2. Take in the 6.2 behaviours: concise by default (so "be concise" becomes a fossil), a closed list of wanted stops, "skip new tests unless requested", and a `medium` starting effort.
3. Add the 6.2 harness rules: do not edit earlier history (reasoning is dropped), and put reusable instructions in a first `developer` message.

**Open-weights: yes, add a section, but a narrow one.** The three most important additions:

1. A parameter-level section (tag W): thinking is set by a parameter and often cannot be turned off, sampling settings are ignored or fixed, and reasoning must be returned unmodified in tool loops. This is what the vendors actually document.
2. Zhipu's GLM prompt guide is the only substantive first-party prompting guide among the eval-used families. It agrees with the digest's cross-vendor entries almost point for point, which is the main support for a common set.
3. Mark DeepSeek and MiniMax as "no first-party prompt guidance": apply only the common-denominator rules to them and report behavioural findings at low confidence.

**Common denominator: fifteen rules pass the test** (section 5.4). Fourteen commonly written rules fail it and must stay family-specific.

## 2. Scope, method and what "since" means

The questions were: what changed on the Claude side since 2026-09-29, what changed on the OpenAI side since 2026-10-01, what first-party prompting guidance exists for the open-weights models in use and for the families popular on OpenRouter, and which rules hold across all of them without conflict. The owner widened the third question before retrieval to cover the models the evals used through OpenRouter and the top-ranked families there.

Six retrieval workers (Sonnet subagents) covered Claude, OpenAI, DeepSeek, GLM, Qwen plus MiniMax, and the OpenRouter rankings plus remaining families. The lead ran the cross-family queries and the residual probes, re-checked every verbatim quote against the saved page text, and wrote the synthesis. Official vendor documentation is the primary source throughout. Vendor blogs are labelled as blogs. Forum threads and issue reports are labelled third-party and used only as observations.

## 3. Findings by question

### 3.1 Claude side

<!-- facet: F1 -->

The prompting best practices page now lists a guide for Claude Fable 5.2 and Claude Mythos 5.2. [6] <!-- claim: 35d8f53899bd577c; evidence: 47801a0c330c9983; source: da45de5646cbbc5b --> It also lists a guide for Claude Haiku 5.5. [6] <!-- claim: 220a5becee52a5aa; evidence: f48a60cc4e2ff55b; source: da45de5646cbbc5b --> The release notes date the Haiku 5.5 launch to 2026-10-07 and the Fable 5.2 launch to 2026-11-09 [10]; both are after the digest's Claude research date.

New or changed patterns:

- Fable 5.1 usually followed a line such as "answer directly without deliberating", and on Fable 5.2 that addition does not stop the model from thinking at `medium` and above. [1] <!-- claim: 41c1362857f324a8; evidence: 8c96efed23e4f8a0; source: 38b9fa2c486c5d6e --> The same holds for Haiku 5.5: telling it to answer directly did not stop it from thinking. [3] <!-- claim: 253dfb9e0ef6d076; evidence: c8037cc47427328e; source: 8ac74a7d6b303288 -->
- Fable 5.2 pays close attention to who owns the code, and a rule that limits scope does not cancel the effect of an ownership statement. [1] <!-- claim: 41600ec24fddde5d; evidence: 237045c1a20661b7; source: 38b9fa2c486c5d6e --> [1] <!-- claim: 41600ec24fddde5d; evidence: 7ce2de389a64fbe1; source: 38b9fa2c486c5d6e -->
- An approval rule that listed "sending messages to people outside this conversation" led Fable 5.2 to hold back about half of its routine requests to colleagues and other teams. [1] <!-- claim: ca0966a229ea6901; evidence: 716ae5d594614221; source: 38b9fa2c486c5d6e -->
- Fable 5.2 treats an instruction that contains "never" as absolute. [1] <!-- claim: fd08e1901574d1be; evidence: b2c7b1dd8d3916d4; source: 38b9fa2c486c5d6e -->
- Removing a large token budget shown to the model lowered cost with equivalent performance on coding tasks. [1] <!-- claim: 5da0c248e0b66cad; evidence: d563bd7aa8e4bd22; source: 38b9fa2c486c5d6e -->
- At `xhigh` and `max` effort Fable 5.2 used subagents to review its own work, which Fable 5.1 did not do on the same tasks. [1] <!-- claim: bc67a64909d19a8a; evidence: ef7ecc11b36c949f; source: 38b9fa2c486c5d6e -->
- The Opus 5.5 chat-prompt lines that tell the model to treat an earlier answer as done reduced Fable 5.2's thinking on follow-up questions. [1] <!-- claim: 7e39d9c3111f242c; evidence: 6a02211c9697b917; source: 38b9fa2c486c5d6e -->
- Haiku 5.5 at `low` and `medium` effort sometimes reports a code change as done without running a check. [3] <!-- claim: 3634f89c78d216c7; evidence: 88931f79bddb7dda; source: 8ac74a7d6b303288 -->
- A blanket search instruction made Haiku 5.5 search on half of the prompts that needed no search. [3] <!-- claim: 6f58df098728efca; evidence: b2d6ab0778e8988a; source: 8ac74a7d6b303288 -->

Unchanged. Six digest claims were re-read and all still hold, including the 1,536-character description truncation in Claude Code and the post-compaction re-attach of the first 5,000 tokens of a skill. The skills page adds that re-attached skills share a combined budget of 25,000 tokens. [8] <!-- claim: 7f7f080747a02975; evidence: 9948a2f4ec19d314; source: 542f21c1085b8849 --> The Claude Code skill listing budget is 1% of the context window. [8] <!-- claim: d88a39cf0e84bfd6; evidence: 15d86ac05e82ec24; source: 542f21c1085b8849 --> The digest's "about 2%" figure therefore belongs to Codex alone. Nothing was found withdrawn.

Two first-party posts add harness guidance. An Anthropic article reports that a single agent with skills frequently outperformed the subagent design on quality, often at lower cost and latency. [12] <!-- claim: 1b71eecaffcbd67c; evidence: a73cf6ca55b7efb5; source: 13225fd2d3574734 --> A Claude Code team post says a check is broken if the change it judges can modify it. [14] <!-- claim: 8a007c2670f98358; evidence: 57c1793e88e88812; source: 9a0aa0e71b450c03 -->

### 3.2 OpenAI and Codex side

<!-- facet: F2 -->

The GPT-6.2 prompts in the latest-model guide address behaviours seen when working with GPT-6.2 Astra and Sol. [18] <!-- claim: 48d2239f68cbe6f1; evidence: f129aa8afc020dd8; source: 5c4b950aaeff3364 --> The GPT-6 tab keeps the prompts that address behaviour observed with GPT-6 Astra. [19] <!-- claim: 2417e34677bc15aa; evidence: ba3bd7ef5cab4a37; source: 0aa00f0c16d633a1 --> The models were released on 2026-11-17 [30].

New or changed patterns for GPT-6.2:

- Writing is more concise and direct by default, and "be concise" instructions should be revisited. [18] <!-- claim: 8ac149946892ae0e; evidence: c2ae642595db57d3; source: 5c4b950aaeff3364 -->
- The final answer should be fully self-contained because earlier commentary is collapsed when it is shown. [18] <!-- claim: 9853cd8da49b21d1; evidence: dc1340266cf51267; source: 5c4b950aaeff3364 -->
- The task-completion prompt limits stops to a significant scope change, a concrete block, a decision the user must resolve, or an irreversible or destructive action. [18] <!-- claim: 0d7b75bd3c0cea1b; evidence: 7cb10a160d21d7c4; source: 5c4b950aaeff3364 -->
- The coding prompt says to skip new tests unless requested, required by the repository, or needed to catch a specific regression. [18] <!-- claim: 74c77bbb4deb5c3a; evidence: 361a3c359b258c1b; source: 5c4b950aaeff3364 -->
- The starting effort for a new integration is `medium`. [18] <!-- claim: 8949793a16d3baf3; evidence: 96ef8574c97fc8b0; source: 5c4b950aaeff3364 -->
- From GPT-6.2 on, the Responses API drops reasoning items after mid-conversation edits to the history. [18] <!-- claim: 92991c98ced0f239; evidence: 2fe81536e03b8119; source: 5c4b950aaeff3364 -->
- Top-level `instructions` are appended after `input`, and reusable instructions should go in a first `developer` message. [18] <!-- claim: 16f933ff0af7d708; evidence: a90a0eb84b0a8b12; source: 5c4b950aaeff3364 -->

A new Codex page applies across the GPT-6.2 family and says AGENTS.md is for project requirements and conventions Codex cannot infer. [21] <!-- claim: a835589afb3ef9b4; evidence: 4b26c604bee42dfd; source: 8df66fba8141355a --> [21] <!-- claim: a835589afb3ef9b4; evidence: a12f2056ff348acc; source: 8df66fba8141355a --> Codex subagents inherit the parent's model and effort when neither is configured, and a spawn-time model choice without an effort gets that model's default effort. [22] <!-- claim: 652cc83792a43b21; evidence: dc9caea177df1ccb; source: e475dd5d4dff74df --> [22] <!-- claim: 652cc83792a43b21; evidence: aa041adbfef9ee8f; source: e475dd5d4dff74df -->

Unchanged. The last commit to the skill-creator SKILL.md is dated 2026-08-13. [26] <!-- claim: 18d2e35fe4419abf; evidence: 12167e8312f6074d; source: d5fffdef6d4f1ed8 --> The rules the digest quotes from it therefore stand. The GPT-6 tab still carries the prompts behind O01, O03, O05, O07 and O09, and the Astra skills post is unchanged. No Terra-specific or Luna-specific prompt guidance exists.

### 3.3 Open-weights models and OpenRouter-ranked families

<!-- facet: F3 -->
<!-- facet: F4 -->
<!-- facet: F7 -->
<!-- facet: F8 -->

Model names.

- DeepSeek's own API ids are `deepseek-flash` and `deepseek-v4-pro`. [50] <!-- claim: ffe19319c1f7d10b; evidence: 9420302389ca8f34; source: 0a68d03cbf40b822 --> `deepseek-v4-flash` is a legacy name now served by DeepSeek-V4.1-Flash-1017. [50] <!-- claim: 8206c0c0da0278f1; evidence: abdf83ceced479d5; source: 0a68d03cbf40b822 --> "DeepSeek V4.1 Flash" is therefore a real model, but `deepseek-v4.1-flash` appears only as an OpenRouter slug, not as an id on DeepSeek's pages.
- GLM-5.3 is confirmed on vendor pages, with a 1M-token context window. [77] <!-- claim: a2fb657d65cb2bce; evidence: a8bdc0399018b8ea; source: 7e6c3dd9add107ae -->
- Qwen3.8-Flash is confirmed in Alibaba's changelog. [100] <!-- claim: b74c52dee483bd0a; evidence: 40997b709e292780; source: 072c694c9badbcda --> It is no longer the newest Qwen model: the same changelog lists `qwen4-max`. [100] <!-- claim: f16c57c604e21cde; evidence: 521c515731ee304d; source: 072c694c9badbcda -->
- MiniMax M3.1 Flash is confirmed on MiniMax's blog. [114] <!-- claim: 7261512f041f30e5; evidence: dba4b292d1cecdaf; source: b984a5c544e63137 -->

Rankings. OpenRouter's rankings page was read on 2026-11-22 with usage data through 2026-11-21 [126]. The top weekly models by tokens start with DeepSeek V4.1 Flash 1017, DeepSeek V4.1 Flash and GLM 5.3 Flash. [126] <!-- claim: 33bcefec65c7c707; evidence: f0d1e3f447fc63cf; source: e3bfb0c3548ab358 --> The further families taken from the page are Google Gemini, Moonshot Kimi, Meta Muse Spark, Tencent Hy4, Mistral, NVIDIA Nemotron, Xiaomi MiMo and StepFun.

What exists, per family:

| Family | First-party prompt guide | Verdict |
|---|---|---|
| DeepSeek (V4.1 Flash, V4 Pro) | none found | parameter docs only; third-party observations |
| Zhipu GLM (5.3, 5.3-Flash) | yes: generic GLM guide in Chinese | **first-party guide found** |
| Alibaba Qwen (3.8-Flash) | generic, not model-specific | generic guide plus parameter docs |
| MiniMax (M3.1 Flash) | reported by a third party; official URL returns 404 | parameter docs only |
| Moonshot Kimi (K3.1 Pro) | generic prompt, tool-calling and agent pages | generic guide plus parameter docs |
| Google Gemini (4) | yes, written for Gemini 3 | **first-party guide found** (previous generation) |
| Meta Muse Spark Open | yes, dedicated | **first-party guide found** |
| Tencent Hy4 | one undated vendor-hosted article on Hy4 Preview | weak first-party guide |
| Mistral | generic | generic guide only |
| NVIDIA Nemotron 3 Ultra | none | parameter docs only |
| Xiaomi MiMo-V2.6 | none | parameter docs only |
| StepFun Step 5 Preview | generic | generic guide only |
| Baidu ERNIE, Upstage Solar, xAI Grok, Meta Llama | not searched | nothing |

What the vendors say on the points the owner asked about:

- **Thinking.** DeepSeek enables thinking by default at `high` effort. [57] <!-- claim: 3d1341ac166a6b1e; evidence: 314dd9d60b378c07; source: 510bbf16cf9c1f2a --> GLM-5.3 no longer supports disabling thinking. [76] <!-- claim: 88455d8e544f7066; evidence: ce0db693dc409667; source: 1988761466109b07 --> MiniMax M3.1 Flash cannot turn thinking off. [117] <!-- claim: 63ac00e71dead8ac; evidence: 543054de8506db15; source: e3ce505f1e151184 --> Qwen3.8-Flash-Next thinks by default. [97] <!-- claim: 0f2972c9c98a7907; evidence: b4d09656fdbb81cf; source: eb79656c925ccbff -->
- **Reasoning in tool loops.** DeepSeek returns a 400 error if `reasoning_content` is not passed back correctly. [57] <!-- claim: 77cd1ac3a670b6f3; evidence: 3db73424ce9addd0; source: 510bbf16cf9c1f2a --> Zhipu says thinking blocks should be preserved and returned with tool results. [79] <!-- claim: b184d20646374df3; evidence: 1df96be6a498dfe8; source: 98b8323e0ad6abf0 --> Qwen says omitting `reasoning_content` in tool loops degrades accuracy. [102] <!-- claim: 34c7c3b8c94a02b4; evidence: cc2646dff7e4097e; source: ba0a796e8a76b61b --> MiniMax says to return the model's full response each time. [119] <!-- claim: 953dd4c9a1617c1d; evidence: 73fb079d9ccca5d6; source: bc4fa255e5a01e90 -->
- **Sampling.** DeepSeek's thinking mode gives `temperature` no effect. [57] <!-- claim: 1a39b924bf311d67; evidence: fe234da87060c840; source: 510bbf16cf9c1f2a --> MiniMax ignores `temperature`. [118] <!-- claim: d1603f36cc1b8cc2; evidence: 8242e08b3b25b57b; source: 2401b169e370e218 -->
- **Tool calling.** GLM supports only `auto` for `tool_choice`. [81] <!-- claim: b1eb2c29e3702d6b; evidence: cb1a3fb45240016c; source: d8964ad444d941a0 --> Qwen does not support `required`. [103] <!-- claim: 32d288ee4387039f; evidence: d0c2c4108fddafd2; source: 42cf439549d71d4f --> DeepSeek's JSON output needs an explicit instruction in the prompt and can return content that looks empty. [58] <!-- claim: 6e71f1ef078bc042; evidence: 8304a63a7af5792d; source: 3c16da97a21579f9 -->
- **System prompt.** No eval-used vendor recommends a system prompt. MiniMax's chat template maps `system` and `developer` messages to a low-priority developer slot and a `root` role to a high-priority system slot. [116] <!-- claim: 7b9705a70d491db9; evidence: 697b11868abd23fa; source: d078290d6d5f896c -->
- **Long context.** No vendor in the eval-used set gives placement advice beyond caching. Zhipu says the layout of long material is an experiment variable. [84] <!-- claim: c68c429c50c8ec4a; evidence: 33d12261bc53ecf5; source: 989bacd646b6f9a4 --> One third-party report says DeepSeek 4.1 Flash degrades at around 125k tokens of input. [71] <!-- claim: 8e64fd34e5e623b3; evidence: b956fd6bc1b71ce9; source: c0083da13b78d825 -->
- **Differences from Claude or GPT practice.** Only Zhipu addresses this. Its guide says old lines such as "must always use tool X" or "check more when in doubt" may cause over-calling or over-verification. [84] <!-- claim: 85bcde8dbaa28c1e; evidence: 8e0a8ca25a26f2b3; source: 989bacd646b6f9a4 --> It says not to keep other models' thinking, effort, prefill or tool-batching settings. [84] <!-- claim: 9cc9d50b92452bc5; evidence: 6aa1c51d9469ffcb; source: 989bacd646b6f9a4 -->

### 3.4 Common denominator

<!-- facet: F6 -->

Fifteen rules pass the test that no covered family's guidance contradicts them; they are listed with their conflict notes in section 5.4. The three that are new as cross-family rules are the best illustration:

- Anthropic, OpenAI and Zhipu each say the final report should stand on its own or lead with the result. [1] <!-- claim: 12ddc67017868145; evidence: 0fd8d667fb7cdd0e; source: 38b9fa2c486c5d6e --> [18] <!-- claim: 12ddc67017868145; evidence: dc1340266cf51267; source: 5c4b950aaeff3364 --> [84] <!-- claim: 12ddc67017868145; evidence: d5084ab071491df8; source: 989bacd646b6f9a4 -->
- Anthropic says to keep history append-only, OpenAI says history edits drop reasoning, and Zhipu, Kimi and OpenRouter say reasoning or the assistant message must be returned unmodified. [1] <!-- claim: 459885e7bd63f6f9; evidence: 7dc7d96fbc093778; source: 38b9fa2c486c5d6e --> [18] <!-- claim: 459885e7bd63f6f9; evidence: 2fe81536e03b8119; source: 5c4b950aaeff3364 --> [79] <!-- claim: 459885e7bd63f6f9; evidence: 96fa2231e9c5db2e; source: 98b8323e0ad6abf0 --> [131] <!-- claim: 459885e7bd63f6f9; evidence: d4639f3b23281d60; source: c63207fa0180858d --> [147] <!-- claim: 459885e7bd63f6f9; evidence: a0ec4055733d9146; source: 211851250511835c -->
- Claude Code keeps only the first 5,000 tokens of each re-attached skill, Meta says Muse Spark Open pays more attention to the beginning of the system prompt, Google says to place essential constraints in the system instruction or at the very beginning of the prompt, and Zhipu says known important constraints should be given as early as possible. [8] <!-- claim: 35af1baa8e1ddaef; evidence: 9948a2f4ec19d314; source: 542f21c1085b8849 --> [135] <!-- claim: 35af1baa8e1ddaef; evidence: 064545e78fba0359; source: ea0b4dbdc3a655e5 --> [127] <!-- claim: 35af1baa8e1ddaef; evidence: c0fbb749c6480dcb; source: bd7d1400e105e269 --> [84] <!-- claim: 35af1baa8e1ddaef; evidence: 5bd8bcb844ac3af5; source: 989bacd646b6f9a4 -->

The clearest conflicts, which keep a rule out of the set:

- Google recommends always including few-shot examples, [127] <!-- claim: 2ddc97d19a1b23a5; evidence: d76a0c46b0d16300; source: bd7d1400e105e269 --> while an Anthropic developer post says giving examples constrains its newest models. [13] <!-- claim: 2d9c540a9b67f8bf; evidence: 7ffc757f73b90346; source: cba45323be0d5ea1 -->
- Google's prompt page says "Think very hard before answering" can improve performance, [127] <!-- claim: f7f8c48b844aa9c3; evidence: d91118c44ef28f68; source: bd7d1400e105e269 --> while Anthropic says to lower the effort level on Fable 5.2 because an instruction to answer directly did not stop it from thinking. [6] <!-- claim: 4985f010e1c21ea2; evidence: e06bb036d95d3c97; source: da45de5646cbbc5b -->
- Kimi recommends forcing a tool call on the first turn, [132] <!-- claim: 3a54e8a660c1edfe; evidence: a023259495bd7a9f; source: cba059d4887a79e8 --> which Qwen does not support. [103] <!-- claim: f327074bd838fc40; evidence: d0c2c4108fddafd2; source: 42cf439549d71d4f -->

Zhipu's guide states that it does not treat other models' experience as verified for GLM, [84] <!-- claim: 94df547249df16d0; evidence: 112f518d9d1a9f7b; source: 989bacd646b6f9a4 --> and Mistral notes that a model update can change how a consistent prompt behaves. [144] <!-- claim: 75cc032afda6a38d; evidence: 1d5a1aebe7eed280; source: 203a8eeac4d7b448 --> Every rule in the set is therefore a default to test, not a guarantee.

## 4. Per-family coverage table

| Family | Models read | Open weights | First-party prompt guide | Only third-party behaviour evidence | Nothing |
|---|---|---|---|---|---|
| Anthropic Claude | Fable 5.2, Haiku 5.5, Opus 5.5, Sonnet 5.5 | no | yes, per model | | |
| OpenAI | GPT-6.2 Astra and Sol, GPT-6 Astra | no | yes (Terra and Luna: none of their own) | | |
| Zhipu GLM | GLM-5.3, GLM-5.3-Flash | yes | yes (generic, Chinese, undated) | | |
| Google Gemini | Gemini 4 (guide written for Gemini 3) | no | yes | | |
| Meta | Muse Spark Open | yes | yes | | |
| Alibaba Qwen | Qwen3.8-Flash, Flash-Next | Flash-Next yes | generic only | yes | |
| Moonshot Kimi | K3.1 Pro, K3 | yes | generic only | | |
| Mistral | Large 4 | yes | generic only | | |
| StepFun | Step 5 Preview | not established | generic only | | |
| Tencent | Hy4 flash, Hy4 Preview | yes | one undated article | | |
| DeepSeek | V4.1-Flash-1017, V4-Pro | yes | no | yes | |
| MiniMax | M3.1 Flash | yes | not retrievable | yes | |
| NVIDIA | Nemotron 3 Ultra | yes | no | | parameters only |
| Xiaomi | MiMo-V2.6 | not established | no | | parameters only |
| Baidu, Upstage, xAI, Meta Llama | | | | | not searched |

## 5. Proposed change list for guide-digest.md

Conventions. "Wording" is written in the digest's own entry style. Confidence is the lead's: **high** means first-party text read in this run says it directly; **medium** means first-party text supports it but the wording is the lead's inference or the page is undated or generic; **low** means third-party only. Dates are publication or last-change dates where the page shows one; otherwise the page is undated and was read on 2026-11-22. A proposed new evidence grade **P** means "vendor parameter documentation (API reference, model card, chat template)", which is first-party but is not prompting guidance.

### 5.1 Updates to existing Claude and OpenAI entries

| Entry | Tag | Action | Proposed wording | Source, link and date | Confidence |
|---|---|---|---|---|---|
| Header | X | revise | Reader ids: `claude-fable` (Fable 5.2 / Mythos 5.2; 5.1 legacy), `claude-haiku` (Haiku 5.5), add `gpt-6.2-astra`, `gpt-6.2-sol`, `gpt-6.1-terra`. Replace the Astra sentence with: "OpenAI's guide has two tabs. The GPT-6.2 tab covers 6.2 Astra and 6.2 Sol together (V for both). The GPT-6 tab is based on GPT-6 Astra; for GPT-6.1 Sol, Terra and Luna treat its O entries as hypotheses (I)." Add grade **P**. | [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) (models released 2026-11-17; page undated) [18]; [GPT-6 tab](https://developers.openai.com/api/docs/guides/latest-model?model=gpt-6-astra) [19]; [Claude release notes](https://platform.claude.com/docs/en/release-notes/overview) (2026-10-07, 2026-11-09) [10] | high |
| X01 | X | revise | Add to **Look for:** "never" rules where the model should keep responsibility (Fable 5.2 treats "never" as absolute: write "ask for approval before deleting files", not "never delete files"); blanket "always search / always use tool" lines (Haiku 5.5 searched on half the prompts that needed none). Add to **Why:** Zhipu's guide says the same lines cause over-calling on GLM. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) (model 2026-11-09; page undated) [1]; [Haiku 5.5 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-haiku-5-5) (model 2026-10-07) [3]; [GLM guide](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general) (undated) [84] | high |
| X03 | X | revise | Replace the limits clause with per-host numbers: "Claude Code: `description` plus `when_to_use` truncated at 1,536 characters; the listing budget is 1% of context and least-used skills lose their descriptions first. Claude platform skills: `description` max 1,024 characters. Codex: list capped at 2% of context (8,000 characters if the window is unknown; explicit budget capped at 10,000 tokens), descriptions shortened first." | [Claude Code skills](https://code.claude.com/docs/en/skills) (undated) [8]; [Skill authoring best practices](https://platform.claude.com/docs/en/agents-and-tools/agent-skills/best-practices) (undated) [7]; [Codex build skills](https://learn.chatgpt.com/docs/build-skills) (undated) [23]; [Codex config reference](https://learn.chatgpt.com/codex/config-file/config-reference) (undated) [24] | high |
| X06 | X | revise | **Readers:** add `claude-haiku` at low or medium effort to the "require a concrete check" group; add `gpt-6.2-astra` / `gpt-6.2-sol` (V): flag "always add tests", keep "check the work satisfies the request before ending the turn". Add **Note:** "Harness-provided verification (a verify skill, running the change end to end) is not a finding; prose nagging is." Add the cross-family wording: "Run the check that exercises the change before reporting done; broaden only when a failure justifies it." | [Haiku 5.5 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-haiku-5-5) [3]; [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [Claude Code team on verification](https://claude.dev/blog/how-the-claude-code-team-thinks-about-verification/) (2026-11-16, blog) [14] | high (readers), medium (note) |
| X08 | X | revise | Add to **Look for** (mitigations that newer models reverse): "answer directly without deliberating" for Fable 5.2 and Haiku 5.5; "be concise" for GPT-6.2; the Opus 5.5 "treat that answer as done" chat lines when Fable 5.2 reads the file; a token budget or countdown shown to the model; cautions in memory, notes and instruction files whose reason no longer holds; thinking, effort or prefill settings carried over from another vendor's model. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [GLM guide](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general) [84] | high |
| X09 | X | revise | Add to **Look for:** a subagent tool description that does not say what a subagent costs, when delegation is worth it and how to brief one; subagent results returned as a vague summary without changed files and verification evidence. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [GLM guide](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general) [84]; [Codex subagents](https://learn.chatgpt.com/docs/agent-configuration/subagents) (undated) [22] | medium |
| X12 | X | revise | **Readers:** add `claude-haiku` at low effort with a long agent prompt, and `gpt-6.2-*` ("tell it what counts as finished and where to be exhaustive"). | [Haiku 5.5 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-haiku-5-5) [3]; [Prompting GPT-6.2 in Codex](https://learn.chatgpt.com/guides/prompting-gpt-6-2-astra) (undated) [21] | high |
| X13 | X | revise | **Claude notes:** Fable 5.2 defaults to `high` and thinks before almost every reply at `high` and above; Haiku 5.5 defaults to `medium`; rerun the effort sweep, do not carry a value from Fable 5.1 or Opus 5.5. **OpenAI notes:** GPT-6.2 starts at `medium` (API) or the client's selection (Codex); "starts at low" applies to GPT-6 Astra only; Luna starts at `high`; a spawn-time model choice with no effort gets that model's default, a custom agent file that sets only `model` keeps the previously resolved effort. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [Haiku 5.5 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-haiku-5-5) [3]; [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [Codex models](https://developers.openai.com/codex/models) (undated) [32]; [Codex subagents](https://learn.chatgpt.com/docs/agent-configuration/subagents) [22] | high |
| X14 | X | revise | Add a carve-out: resource-courtesy and cleanup lines for machines shared by several agents (limit simultaneous builds and tests, stop background jobs, remove temp files) are vendor-recommended AGENTS.md content, not generic advice. | [Prompting GPT-6.2 in Codex](https://learn.chatgpt.com/guides/prompting-gpt-6-2-astra) (undated) [21] | medium |
| X15 | X | revise | Add to **Look for:** a change that can modify the check that judges it; a second, more expensive reviewer stacked on the first instead of tuning the first; no cap on failed fix rounds before a human is brought in. | [Claude Code team on verification](https://claude.dev/blog/how-the-claude-code-team-thinks-about-verification/) (2026-11-16, blog) [14] | medium |
| X16 | X | revise | **Readers:** add `gpt-6.2-astra`, `gpt-6.2-sol`. **Recommend:** for GPT-6.2 use the task-completion prompt (stop only for a significant scope change, a concrete block, a decision the user must resolve, or an irreversible or destructive action; make stated, reversible assumptions). Add to **Look for:** approval rules that name a broad class of actions instead of the exact ones; stop conditions such as "stop and review at the first error". | [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1] | high |
| C01 | C | revise | **Readers:** add `claude-haiku`. **Why:** add "On Fable 5.2 and Haiku 5.5 a line telling the model to answer directly does not reduce thinking; lower the effort. The `reasoning_extraction` refusal applies to Opus 5.5, Sonnet 5.5, Fable 5.2 and Haiku 5.5." | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [Haiku 5.5 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-haiku-5-5) [3]; [best practices](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/claude-prompting-best-practices) (undated) [6] | high |
| C02 | C | revise | Add to **Look for:** "a token budget for the task, or how much of it is left, shown to the model". Add **Why:** on Fable 5.2 removing a large budget lowered cost at equal performance. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1] | high |
| C04 | C | revise | Add to **Look for:** "an ownership line ('you own / maintain this code base') in a prompt that also wants a narrow change: on Fable 5.2 the ownership line wins over the scope fence". Add to **Readers:** `claude-fable`. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1] | high |
| C05 | C | revise | Add: "Fable 5.2 at `xhigh` / `max` starts reviewer subagents on its own; review standing 'delegate' lines in system prompts, skills and agent files." Mark "a lead told to wait idle on every subagent" as Fable 5.1 guidance. Add the fold test: subagents earn their place for context bloat, parallel fresh-context work, or tool-selection and instruction conflicts. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [Fable 5.1 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-1) (undated) [2]; [When to fold subagents](https://claude.com/resources/articles/building-agents-when-to-fold-subagents-into-your-main-agent-loop) (2026-10-22, article) [12] | high (5.2), medium (fold test) |
| C06 | C | revise | Add to **Look for:** hard sentence-length or word-count style caps for Fable 5.2 writers (prose turns choppy). Mark "anti-formatting rules carried over for Fable readers" as resting on the Fable 5.1 guide only; the 5.2 guide has no formatting-in-chat section. Move "final messages that don't lead with the outcome" to the new X17. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [Fable 5.1 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-1) [2] | high (caps), medium (formatting) |
| C07 | C | revise | **Readers:** add `claude-haiku` ("Never put user text inside a `tool_result` block"). | [Haiku 5.5 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-haiku-5-5) [3] | high |
| C08 | C | revise | Add: "Re-attached skills share a combined budget of 25,000 tokens, most recent first, so an older skill can be dropped entirely." | [Claude Code skills](https://code.claude.com/docs/en/skills) (undated) [8] | high |
| C03, C09, C10 | C | keep | No change. C03's source (Sonnet 5 guide) and the research items behind C09 and C10 were not re-read. | | not re-checked |
| O01, O02, O03, O09 | O | keep | Add to **Readers:** "`gpt-6-astra` (V). For `gpt-6.2-*` these prompts are not restated in the 6.2 tab: I." For O01 add: "GPT-6.2 may propose a next step and wait for confirmation when intent is unclear (V)." | [GPT-6 tab](https://developers.openai.com/api/docs/guides/latest-model?model=gpt-6-astra) [19]; [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [Astra skills post](https://developers.openai.com/blog/rethinking-skills-and-prompts-for-gpt-6-astra) (2026-09-11, blog) [20] | high |
| O04 | O | revise | Split by reader. `gpt-6-astra`: unchanged. `gpt-6.2-astra` / `gpt-6.2-sol`: "Look for a carried-over 'be concise' line (6.2 is concise by default) and a final-message contract that is not self-contained (commentary is collapsed when the final answer is shown)." Keep the conflict note. | [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18] | high |
| O05 | O | revise | Add: "For GPT-6.2 in Codex, an instruction that gives permission to use subagents lets the model decide when parallel work helps; say when it applies." Add: "With a GPT-6.2 parent, start subagents on the same model and effort." | [Prompting GPT-6.2 in Codex](https://learn.chatgpt.com/guides/prompting-gpt-6-2-astra) [21]; [Codex subagents](https://learn.chatgpt.com/docs/agent-configuration/subagents) [22] | medium |
| O06 | O | revise | **Readers:** add `gpt-6.2-*` (V). **Recommend:** for 6.2 use the 6.2 task-completion prompt; note that higher effort helps the model persist through final checks. | [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18] | high |
| O07 | O | revise | **Readers:** add `gpt-6.2-*` (V). Add to **Look for:** "always add tests", "write tests for every change". **Recommend (6.2):** "Skip new tests unless requested, required by the repo, or needed to catch a specific regression." | [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18] | high |
| O08 | O | revise | Replace "high or max effort set by default on Astra" with per-model starts: GPT-6.2 `medium` (API) or client default (Codex), GPT-6 Astra `low`, Luna `high`; `none` is rejected by GPT-6.2 Astra, GPT-6 Astra and GPT-6.1 Sol. | [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [GPT-6.2 Astra model page](https://developers.openai.com/api/docs/models/gpt-6.2-astra) (2026-11-17) [43]; [Codex models](https://developers.openai.com/codex/models) [32] | high |
| O10 | O | keep | Still low confidence. Add: "The 6.2 guide is also silent; OpenAI's generic prompt-engineering page still recommends explaining major tool calls." | [Prompt engineering](https://developers.openai.com/api/docs/guides/prompt-engineering) (undated) [34] | high |
| K-list | X | add | **K10** Resource-courtesy and cleanup lines for shared machines. **K11** A named, bounded check before reporting done (do not flag as over-verification). | [Prompting GPT-6.2 in Codex](https://learn.chatgpt.com/guides/prompting-gpt-6-2-astra) [21]; [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18] | medium |
| Conflicts | X | revise | **Verification:** largely resolved by the bounded wording in X06; keep the split only for prose pushes. **Formatting:** the Fable half rests on Fable 5.1. Add **Delegation** (Claude Code docs suggest "use proactively"; Fable 5.2 says review delegate lines; GPT-6.2 needs permission), **Concision** ("be concise" suits Opus writers, is a fossil for GPT-6.2), **Ownership versus fence** (Fable 5.2), **Examples** (Gemini: always; newest Claude: they constrain), **Forced tool choice** (Kimi recommends, Qwen, GLM and MiniMax cannot). | sections 3 and 5.4; dossiers | high |

### 5.2 New entries

| Entry | Tag | Action | Proposed wording | Source, link and date | Confidence |
|---|---|---|---|---|---|
| NEW X17 | X | add | **Final report that does not stand alone.** **Readers:** all. **Look for:** final-message or report contracts that do not lead with the outcome; reports that assume the reader saw the tool calls, earlier commentary or working shorthand. **Recommend:** "Lead with the result. Write for a reader who has not seen the work." | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [GLM guide](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general) [84] | high |
| NEW X18 | X | add | **History rewriting and stripped reasoning.** **Readers:** orchestrators and harness authors, all families. **Look for:** text telling an agent or harness to trim, summarise, reorder or rewrite earlier assistant turns mid-run; tool loops that drop the assistant's reasoning fields; model switches mid-conversation. **Recommend:** keep history append-only apart from the host's own compaction; return assistant turns unmodified in tool loops. **Note:** scoped to tool loops; DeepSeek ignores passed-back reasoning without tools and Zhipu's model card clears thinking for chat. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) [1]; [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [DeepSeek thinking mode](https://api-docs.deepseek.com/guides/thinking_mode/) (undated) [57]; [Z.ai thinking mode](https://docs.z.ai/guides/capabilities/thinking-mode) (undated) [79]; [OpenRouter reasoning tokens](https://openrouter.ai/docs/guides/best-practices/reasoning-tokens) (undated) [147] | high |
| NEW X19 | X | add | **Load-bearing rules placed late (generalises C08).** **Readers:** all. **Look for:** stopping rules, safety gates and interface contracts far down a long system prompt or skill. **Why:** Claude Code re-attaches only the start of a skill after compaction; Muse Spark Open attends more to the start of the system prompt; Google and Zhipu say to give essential constraints first. Keep C08 for the Claude Code numbers. | [Claude Code skills](https://code.claude.com/docs/en/skills) [8]; [Muse Spark Open prompting guide](https://dev.meta.ai/docs/muse-spark-open/prompting) (2026-10-15) [135]; [Gemini prompt design strategies](https://aistudio.google.com/docs/prompting-strategies) (undated) [127]; [GLM guide](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general) [84] | medium |
| NEW C11 | C | add | **Approval rules and accumulated caution.** **Readers:** `claude-fable`. **Look for:** approval rules that name a broad category ("sending messages to people outside this conversation"); cautions copied forward in memory files, notes and instruction files, some written by the model itself; absolute rules with no scope or reason. **Recommend:** name the exact actions to double-check; delete cautions whose reason no longer holds; rewrite absolutes with scope and reason. | [Fable 5.2 guide](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2) (model 2026-11-09) [1] | high |
| NEW O11 | O | add | **Reusable instructions in the wrong slot (GPT-6.2).** **Readers:** `gpt-6.2-*` harness configs. **Look for:** reusable instructions passed only through top-level `instructions` (appended after `input` from 6.2 on, so not cache-eligible); harnesses that edit earlier turns (see X18). **Recommend:** put reusable instructions in a `developer` message as the first input item. | [Using GPT-6.2](https://developers.openai.com/api/docs/guides/latest-model) [18]; [API changelog](https://developers.openai.com/api/docs/changelog) (2026-11-17 entry) [30] | high |

### 5.3 Open-weights section (proposed tag W)

Proposed reader ids: `deepseek-v4` (V4.1 Flash, V4 Pro), `glm-5` (GLM-5.3, 5.3-Flash), `qwen-3` (Qwen3.8-Flash), `minimax-m3` (M3.1 Flash), `kimi-k3` (K3.1 Pro). For these readers apply the common-denominator rules of section 5.4 plus the W entries; apply no C or O entry. All W entries concern configuration and harness text, because that is what the vendors document.

| Entry | Tag | Action | Proposed wording | Source, link and date | Confidence |
|---|---|---|---|---|---|
| NEW W01 | W | add | **Thinking controlled through prose.** **Readers:** all W readers (P). **Look for:** "think step by step", "don't think", "/think off", or a config that tries to disable thinking. **Why:** thinking is set by `reasoning_effort` / `effort`; it cannot be disabled on GLM-5.3, MiniMax M3.1 Flash or Kimi K3.1 Pro, and is on by default on DeepSeek and Qwen. Defaults are high: DeepSeek `high`, Qwen `xhigh`, GLM, MiniMax and Kimi `max`. **Recommend:** set effort per role; lower it for narrow roles, with Qwen's caution that low effort can lengthen agent runs through retries. | [DeepSeek thinking mode](https://api-docs.deepseek.com/guides/thinking_mode/) (undated) [57]; [GLM-5.3 blog](https://z.ai/blog/glm-5.3) (2026-08-18) [76]; [MiniMax model invocation](https://platform.minimax.io/docs/guides/text-generation) (undated) [117]; [Kimi reasoning effort](https://platform.kimi.ai/docs/guide/use-reasoning-effort) (2026-11-12) [134]; [Qwen3.8-Flash-Next card](https://huggingface.co/Qwen/Qwen3.8-Flash-Next) (undated) [97] | high |
| NEW W02 | W | add | **Sampling settings that do nothing.** **Readers:** all W readers (P). **Look for:** "temperature 0 for determinism" or per-task temperature in prompts and role configs. **Why:** `temperature` has no effect in DeepSeek thinking mode, is ignored by MiniMax, and is fixed on Kimi K3. DeepSeek's old per-task temperature table conflicts with its own model card. | [DeepSeek thinking mode](https://api-docs.deepseek.com/guides/thinking_mode/) [57]; [MiniMax Anthropic API](https://platform.minimax.io/docs/api-reference/text-anthropic-api) (undated) [118]; [Kimi K3 quickstart](https://platform.kimi.ai/docs/guide/kimi-k3-quickstart) (2026-11-20) [131]; [DeepSeek temperature page](https://api-docs.deepseek.com/quick_start/parameter_settings) (undated) [63] | high |
| NEW W03 | W | add | **Tool-choice and JSON assumptions that do not port.** **Readers:** all W readers (P). **Look for:** harness or prompt text that depends on forcing a tool call; JSON mode with no instruction to produce JSON; machine-read output with no validation. **Why:** `tool_choice` is `auto` only on GLM and MiniMax; `required` is unsupported on Qwen; Kimi recommends `required` on the first turn. DeepSeek and Qwen JSON modes need the instruction in the prompt, and DeepSeek can return blank-looking content. **Conflict:** the Kimi advice cannot be followed on the other three. | [Z.ai function calling](https://docs.z.ai/guides/capabilities/function-calling) (undated) [81]; [Qwen function calling](https://docs.qwencloud.com/developer-guides/tool-calling/function-calling) (undated) [103]; [Kimi tool calling best practices](https://platform.kimi.ai/docs/guide/kimi-k3-tool-calling-best-practice) (2026-11-20) [132]; [DeepSeek chat completions](https://api-docs.deepseek.com/api/create-chat-completion) (undated) [58]; [Qwen structured output](https://docs.qwencloud.com/developer-guides/text-generation/structured-output) (undated) [104] | high |
| NEW W04 | W | add | **Output budget that ignores thinking.** **Readers:** `deepseek-v4`, `minimax-m3` (P); others (I). **Look for:** role configs with a small or unset `max_tokens` on long tool-calling roles. **Why:** thinking tokens count toward `max_tokens` on MiniMax; DeepSeek defaults to 64K in thinking mode against a 384K maximum. | [MiniMax Anthropic API](https://platform.minimax.io/docs/api-reference/text-anthropic-api) [118]; [DeepSeek chat completions](https://api-docs.deepseek.com/api/create-chat-completion) [58]; third-party: [hermes-agent issue](https://github.com/NousResearch/hermes-agent/issues/93156) (2026-08-23) [72] | medium |
| NEW W05 | W | add | **Too many tools in every request.** **Readers:** `qwen-3`, `kimi-k3` (V-gen); others (I). **Look for:** orchestrators that pass every tool definition to every role. **Why:** Qwen says to keep candidate tool sets to 20 or fewer; Kimi says extra definitions eat context and raise wrong-tool picks. Fits X04 and X05. | [Qwen function calling](https://docs.qwencloud.com/developer-guides/tool-calling/function-calling) [103]; [Kimi tool calling best practices](https://platform.kimi.ai/docs/guide/kimi-k3-tool-calling-best-practice) [132] | high |
| NEW W06 | W | add | **Mitigations imported from Claude or GPT prompts.** **Readers:** `glm-5` (V-gen); other W readers (I). **Look for:** "must always use tool X", "check more when in doubt", another model's identity line, role lines that invent a rank or permissions. **Why:** Zhipu's migration section names these as causes of over-calling and over-verification and says to rewrite identity and role. | [GLM guide](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general) (undated; vendor says smoke-tested once) [84] | medium |
| NEW W07 | W | add | **Reliability reports (third-party, report only with an observed problem).** **Readers:** `deepseek-v4`, `glm-5` (R). Instruction following and tool arguments on DeepSeek V4.1 Flash reported to degrade beyond about 125k tokens of input (one harness author; disputed in the same thread). GLM 5.3 parallel tool calls reported to lose arguments in one harness, with "one tool call per step" as the workaround. GLM-5.3-Flash reasoning reported to collapse in long sessions with preserved thinking. | [r/DeepSeek thread](https://www.reddit.com/r/DeepSeek/comments/1wo67kq/) (undated) [71]; [Cursor forum](https://forum.cursor.com/t/glm-5-3-tool-calls-terminate-chats/174225) (undated) [94]; [GLM-5 issue 168](https://github.com/zai-org/GLM-5/issues/168) (2026) [92] | low |

Not proposed as entries, because the evidence is one family's parameter detail: MiniMax's lower-priority developer slot for the system prompt [116], Muse Spark Open's built-in system block [135], and the cache-prefix rules of DeepSeek and MiniMax [62, 121]. They are recorded in the open-weights dossier.

### 5.4 The common-denominator set

Membership test: no covered family's first-party guidance contradicts the rule. "Evidence" lists the families with positive first-party support read in this run. Families not listed are silent. DeepSeek and MiniMax are silent on every behavioural rule (CD1, CD2, CD4 to CD10, CD13 to CD15); they support CD3, CD11 and CD12 through parameter documentation.

| # | Rule | Digest entry | Evidence per family | Conflict note |
|---|---|---|---|---|
| CD1 | State the goal, the scope and what done looks like. | X12 | Claude [1]; OpenAI [21]; GLM [84]; Muse Spark [135]; Mistral [144] | none |
| CD2 | Give a rule its reason; no bare absolutes or blanket "always / if in doubt" triggers. | X01 | Claude [1, 3, 6]; OpenAI [20]; GLM [84]; Gemini [127] | **Flag (weak):** one third-party practitioner tunes a forceful, dense prompt for DeepSeek V4 Flash [150]; Google's own examples use "MUST" for narrow rules [127], which K2 already allows. |
| CD3 | Set effort or thinking per role through the parameter; never carry a value across families; do not rely on prose to switch thinking off. | X13, C01 | Claude [1, 3]; OpenAI [18]; DeepSeek [57]; GLM [76]; Qwen [97]; MiniMax [117]; Kimi [134]; Muse Spark [135]; Gemini [129] | **Flag:** defaults differ (`medium` to `max`). Older open-source Qwen3 hybrids accept `/no_think` in the prompt [102]. |
| CD4 | Name the concrete check and when to stop checking; never a bare "verify thoroughly". | X06 | Claude [3, 5, 14]; OpenAI [18, 19]; GLM [84]; Hy4 [137] | **Flag:** OpenAI's generic prompt page still says "require thorough testing" [34], against its own model guides. For interactive UI iteration an OpenAI blog keeps checks out of the loop until the end [38]. |
| CD5 | Reversible local work proceeds; confirm destructive, irreversible or external actions; list the wanted stops once. | X16, K4 | Claude [1, 4]; OpenAI [18]; GLM [84] | Unattended runs only; leave out where a person answers [4]. |
| CD6 | Fence the scope of a write-capable agent. | K5, C04 | OpenAI [18]; GLM [84]; Claude via digest C04 sources (not re-read) | **Flag:** on Fable 5.2 an ownership line overrides the fence [1]. |
| CD7 | Delimit pasted or retrieved content and say it is data. | X11 | Claude [4]; GLM [84]; Gemini [127]; Mistral [144]; Kimi [133]; OpenAI via digest X11 sources (not re-read) | none |
| CD8 | Keep always-loaded instructions lean and conflict-free; route detail conditionally. | X04, X05, X07, X14 | Claude [12, 13]; OpenAI [19, 21, 36]; Mistral [144]; GLM [84]; Kimi [132, 152]; Qwen [103] | **Flag (weak):** the same third-party DeepSeek practitioner adds a long decision layer for a weaker model [150]. No vendor recommends that. |
| CD9 | Delegate only independent work; brief it with objective, output and boundaries. | X09 | Claude [9, 12]; OpenAI [22]; GLM [84] | How hard to encourage delegation is family-specific [1, 9, 21]. |
| CD10 | Lead the final report with the outcome and make it self-contained. | NEW X17 | Claude [1]; OpenAI [18]; GLM [84] | none |
| CD11 | Keep history append-only; return assistant turns and reasoning unmodified in tool loops. | NEW X18 | Claude [1]; OpenAI [18]; DeepSeek [57]; GLM [79]; Qwen [102]; MiniMax [119]; Kimi [131]; MiMo [141]; Gemini [129]; OpenRouter [147] | **Flag:** tool loops only. Zhipu's model card says to clear thinking for chat [86], and a third-party issue reports collapse with preserved thinking in long GLM-5.3-Flash sessions [92]. |
| CD12 | Validate machine-read output in code; do not rely on the prompt alone. | X10 | GLM [84]; DeepSeek [58]; OpenAI [23]; Kimi [152]; Claude via digest X10 source (not re-read) | none |
| CD13 | Re-test prompts when the model changes; remove settings and mitigations written for another model. | X08 | Claude [1]; OpenAI [20, 31]; GLM [84]; Mistral [144]; OpenRouter [148] | none |
| CD14 | If examples are used, keep them few, varied and marked as illustrative. | C06 (part) | Claude [6]; GLM [84]; Kimi [133]; Mistral [144] | **Flag:** only the conditional form passes. Google says always include examples [127]; an Anthropic post says examples constrain its newest models [13]. Do not flag presence or absence. |
| CD15 | Put the rules a run depends on early in the system or skill text. | NEW X19 | Claude Code [8]; Muse Spark [135]; Gemini [127]; GLM [84] | Google also suggests repeating key constraints at the end [128]; that does not contradict stating them early. |

Rules that must not enter the common set, because one family's guidance pulls the other way or because they fit only some readers: step-by-step or "think harder" prose; always or never using examples; unbounded verification pushes; ask-first gates on reversible work; "delegate proactively"; "be concise"; formatting bans and banned-phrase lines; forcing a tool call; preserving thinking outside tool loops; fixed placement of the question relative to long documents; preamble instructions; prescribed sampling values; "one tool call per step" or "always parallelise"; ownership framing. The table with who each helps and harms is in [dossier-common-denominator.md](dossier-common-denominator.md).

Existing X entries and the set. X01, X04 to X14 and X16 map onto CD rules. X02 (recipe choreography) and X15 (judge design) were not tested against open-weights guidance: Google's agent template and Qwen's generic guide are step-prescriptive, and no vendor addresses judge design. For W readers treat X02 and X15 as inferred. X03 concerns the host (Claude Code or Codex), not the model.

## 6. What could not be established

- Whether any page the digest cites was silently edited outside the specific claims re-read. Anthropic's guides and OpenAI's guide tabs show no last-updated line.
- The publication dates of the GPT-6.2 guide tab and the Codex 6.2 page.
- Any behavioural difference between GPT-6.2 Sol and GPT-6.2 Astra; the guide treats them together.
- Any first-party DeepSeek statement on system-prompt placement, step-by-step prose, parallel tool calls or long-document placement.
- `deepseek-v4.1-flash` as an API id on a DeepSeek page. It is an OpenRouter slug; DeepSeek's id is `deepseek-flash`.
- The content of MiniMax's "M-series Usage Tips" page. A third-party summary describes it [151]; the official URL returned 404 and three sibling paths failed.
- Whether OpenRouter's "Muse Spark 1.3 Contributor" is the model Meta documents as "Muse Spark Open".
- Whether the Tencent Hy4 Preview article applies to Hy4 flash.
- The programming and tool-call category views of the OpenRouter rankings (charts with no text).
- Guidance for Baidu ERNIE, Upstage Solar, xAI Grok and Meta Llama (not searched).
- Anthropic's suggested prompt paragraphs as verbatim text. The extractor drops code blocks, so those paragraphs were seen only through a summarising fetch and are not quoted.
- Two digest quotes attributed to OpenAI's GPT-5.6 guidance, which the extract of that page did not contain.

No measurement was run. Whether prompts that follow the common set perform acceptably on a given open-weights model is a question for the owner's evals.

## 7. Follow-ups outside this report's scope

- `models.json` in the prompting-guide-roast repository labels `claude-haiku` as Haiku 4.5 and has no 6.2 or W reader ids. It would need the same update as the digest header.
- Lane files reference digest entries by id; new entries X17 to X19, C11, O11 and W01 to W07 would need lane assignments.
- The README's source list names the Fable 5.1 guide and "the GPT-6 model guide".

## 8. Retrieval stop

Retrieval stopped as **coverage-saturated** after five rounds. Every high-priority facet had direct evidence and a recorded counterevidence check after round 2. Round 3 added two sources (a Kimi agent guide and the third-party MiniMax summary) without changing any facet. Rounds 4 and 5, in the counterevidence and citation-neighbourhood query families, returned no new relevant source and no change. No high-priority facet is unresolved. The remaining gaps are those in section 6.

## 9. Methodology

| Item | Value |
|---|---|
| Search tool | `search` CLI (multi-provider aggregator), preflight ok on the first scoped query; `gh` for GitHub history |
| Fetch tools | `search -m extract` for every quoted page; WebFetch as a fallback where the extractor returned nothing or dropped code blocks; `gh api` for repository files and commits |
| Search query attempts | 70 (including the preflight probe; 5 had one component provider time out and still returned results) |
| Result entries considered | 1116 |
| Distinct original documents retrieved | 189 |
| Failed document fetch attempts | 10 |
| Sources registered / evidence passages | 152 / 567 |
| Claims checked | 449, each judged against its cited passages by a Sonnet subagent |
| Quote check | every verbatim passage was confirmed as a substring of the saved page text |

Preflight and provider failures. The search CLI passed preflight and no fallback search tool was needed. One component provider (jina) timed out on some queries; the aggregate still returned results from the other providers.

Failed fetches. `https://api-docs.deepseek.com/guides/function_calling/` (extract returned the site's Page Not Found page; still inaccessible); `https://api-docs.deepseek.com/prompt_library` (same; still inaccessible); `https://api-docs.deepseek.com/prompt-library/` (same; still inaccessible); `https://openrouter.ai/rankings/programming` (empty output; still inaccessible); `https://platform.minimax.io/docs/token-plan/prompting-best-practices` (extract empty, WebFetch HTTP 404; still inaccessible); `https://platform.minimax.io/docs/m-plan/prompting-best-practices` (Page Not Found; still inaccessible); `https://platform.minimax.io/docs/m-plan/best-practices` (Page Not Found; still inaccessible); `https://platform.minimax.io/docs/token-plan/best-practices` (extract empty; recovered by WebFetch, the URL now serves an introduction page); `https://api-docs.deepseek.com/guides/build_a_chatbot/` (extract empty; recovered by WebFetch).

Partial access. Reddit threads were read from archive copies that do not hold the full thread. Passages from GitHub files and commit lists were read through the GitHub API, not the extractor.

Claim checking. One judge batch reported verdicts it had not written; those claims were re-judged. Twenty claims were reworded after the first pass, because they were sentence fragments or carried an attribution the quoted passage did not contain, and were then judged supported.

Counts describe effort and access. They do not measure recall.

### Retrieval health

**Status: DEGRADED.** 1 provider failure type(s) reduced search coverage; 7 document(s) still inaccessible.

- Search preflight: ok (search-cli) - search CLI present; first scoped query returned 20 results from 7 providers with no provider failures
- Search attempts: 70 (5 partial, 65 success)
- Document fetches: 204 attempts, 189 distinct documents read, 10 failed attempts, 2 recovered, 7 still inaccessible
- Partial text only: 4 document(s)
- High-priority quotes: 517 (517 verbatim from search -m extract, 0 non-verbatim fallback, 0 provenance unknown)
- Claim support check: model; 449 claim(s) judged by model (claude-sonnet-5-5), 0 unverified by model

Provider failures (search still returned results from other providers):

| Provider | Category | Queries affected |
|---|---|---|
| jina | timeout | 6 |

Documents still inaccessible:

| URL | Tools tried | Category | Error |
|---|---|---|---|
| https://api-docs.deepseek.com/guides/function_calling/ | search -m extract | not_found | extract returned DeepSeek "Page Not Found" page (wrong URL path) |
| https://api-docs.deepseek.com/prompt_library | search -m extract | not_found | extract returned DeepSeek "Page Not Found" page (wrong URL path) |
| https://openrouter.ai/rankings/programming | search -m extract | empty | empty output (0 bytes) |
| https://api-docs.deepseek.com/prompt-library/ | search -m extract | not_found | extract returned the site Page Not Found page |
| https://platform.minimax.io/docs/token-plan/prompting-best-practices | search -m extract, WebFetch | not_found | HTTP 404 |
| https://platform.minimax.io/docs/m-plan/prompting-best-practices | search -m extract | not_found | extract returned Page Not Found with empty body |
| https://platform.minimax.io/docs/m-plan/best-practices | search -m extract | not_found | extract returned Page Not Found with empty body |

Recovered after a failed attempt:

| URL | Failed with | Recovered by |
|---|---|---|
| https://platform.minimax.io/docs/token-plan/best-practices | search -m extract (empty) | WebFetch |
| https://api-docs.deepseek.com/guides/build_a_chatbot/ | search -m extract (empty) | WebFetch |

Recommended actions:

- **timeout** (provider jina): Transient timeout: rerun the affected queries or fetches.
- **not_found** (the DeepSeek and MiniMax URLs above): The URL is dead or moved: find a current or archived copy.
- **empty** (https://openrouter.ai/rankings/programming): The page returned no usable text (empty or script-only shell): try another copy of the document.

## 10. Ledgers

All in this directory: `coverage.json` (facets, rounds, stop), `queries.jsonl`, `retrievals.jsonl`, `sources.jsonl`, `evidence.jsonl`, `claims.jsonl`, `run_manifest.json`, and `claim_judge/` (judge batches and verdicts).

## Bibliography

[1] [Prompting Claude Fable 5.2](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-2)
[2] [Prompting Claude Fable 5.1](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-fable-5-1)
[3] [Prompting Claude Haiku 5.5](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-haiku-5-5)
[4] [Prompting Claude Opus 5.5](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-opus-5-5)
[5] [Prompting Claude Sonnet 5.5](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/prompting-claude-sonnet-5-5)
[6] [Prompting best practices](https://platform.claude.com/docs/en/build-with-claude/prompt-engineering/claude-prompting-best-practices)
[7] [Skill authoring best practices](https://platform.claude.com/docs/en/agents-and-tools/agent-skills/best-practices)
[8] [Extend Claude with skills (Claude Code)](https://code.claude.com/docs/en/skills)
[9] [Create custom subagents (Claude Code)](https://code.claude.com/docs/en/sub-agents)
[10] [Claude Platform release notes](https://platform.claude.com/docs/en/release-notes/overview)
[12] [Building agents: When to fold subagents into your main agent loop](https://claude.com/resources/articles/building-agents-when-to-fold-subagents-into-your-main-agent-loop)
[13] [The new rules of context engineering for Claude 5 generation models](https://claude.dev/blog/the-new-rules-of-context-engineering-for-claude-5-generation-models/)
[14] [How the Claude Code team thinks about verification](https://claude.dev/blog/how-the-claude-code-team-thinks-about-verification/)
[18] [Using GPT-6.2 (latest-model guide, default tab)](https://developers.openai.com/api/docs/guides/latest-model)
[19] [Using GPT-6 (GPT-6 & GPT-6.1 tab of the latest-model guide)](https://developers.openai.com/api/docs/guides/latest-model?model=gpt-6-astra)
[20] [Rethinking skills and prompts for GPT-6 Astra](https://developers.openai.com/blog/rethinking-skills-and-prompts-for-gpt-6-astra)
[21] [Prompting GPT-6.2 in Codex](https://learn.chatgpt.com/guides/prompting-gpt-6-2-astra)
[22] [Subagents (Codex docs)](https://learn.chatgpt.com/docs/agent-configuration/subagents)
[23] [Build skills (Codex / ChatGPT docs)](https://learn.chatgpt.com/docs/build-skills)
[24] [Configuration Reference (Codex)](https://learn.chatgpt.com/codex/config-file/config-reference)
[26] [git history of skill-creator SKILL.md](https://github.com/openai/codex/commits/main/codex-rs/skills/src/assets/samples/skill-creator/SKILL.md)
[30] [OpenAI API changelog](https://developers.openai.com/api/docs/changelog)
[31] [Model selection (OpenAI API)](https://developers.openai.com/api/docs/guides/model-selection)
[32] [Models (Codex docs)](https://developers.openai.com/codex/models)
[34] [Prompt engineering (OpenAI API, generic page)](https://developers.openai.com/api/docs/guides/prompt-engineering)
[36] [Best practices (Codex)](https://learn.chatgpt.com/guides/best-practices)
[38] [How I stay in the flow with Ultrafast](https://developers.openai.com/blog/how-i-stay-in-the-flow-with-ultrafast)
[43] [GPT-6.2 Astra model page](https://developers.openai.com/api/docs/models/gpt-6.2-astra)
[50] [Your First API Call](https://api-docs.deepseek.com/)
[57] [Thinking Mode](https://api-docs.deepseek.com/guides/thinking_mode/)
[58] [Chat Completions API reference](https://api-docs.deepseek.com/api/create-chat-completion)
[62] [Context Caching](https://api-docs.deepseek.com/guides/kv_cache/)
[63] [The Temperature Parameter](https://api-docs.deepseek.com/quick_start/parameter_settings)
[71] [Deepseek 4.1 flash has context problems (r/DeepSeek)](https://www.reddit.com/r/DeepSeek/comments/1wo67kq/)
[72] [DeepSeek V4 tool calls truncate (finish_reason="length") (hermes-agent issue #93156)](https://github.com/NousResearch/hermes-agent/issues/93156)
[76] [GLM-5.3: Frontier Coding with Emergent Cyber Capabilities](https://z.ai/blog/glm-5.3)
[77] [GLM-5.3 - Overview](https://docs.z.ai/guides/llm/glm-5.3)
[79] [Thinking Mode - Overview](https://docs.z.ai/guides/capabilities/thinking-mode)
[81] [Function Calling - Overview](https://docs.z.ai/guides/capabilities/function-calling)
[84] [GLM 提示工程指南 (GLM prompt engineering guide)](https://docs.bigmodel.cn/cn/best-practice/prompt-engineering-general)
[86] [zai-org/GLM-5.3-Flash](https://huggingface.co/zai-org/GLM-5.3-Flash)
[92] [Bug: GLM-5.3-Flash: reasoning collapses by imitating its own replayed reasoning](https://github.com/zai-org/GLM-5/issues/168)
[94] [GLM 5.3: Tool calls terminate chats](https://forum.cursor.com/t/glm-5-3-tool-calls-terminate-chats/174225)
[97] [Qwen/Qwen3.8-Flash-Next model card](https://huggingface.co/Qwen/Qwen3.8-Flash-Next)
[100] [Model releases - QwenCloud](https://docs.qwencloud.com/changelog/models)
[102] [Thinking - QwenCloud](https://docs.qwencloud.com/developer-guides/text-generation/thinking)
[103] [Function Calling - QwenCloud](https://docs.qwencloud.com/developer-guides/tool-calling/function-calling)
[104] [Structured output - QwenCloud](https://docs.qwencloud.com/developer-guides/text-generation/structured-output)
[114] [MiniMax M3.1 Flash: Redefining Agent Performance and Cost](https://www.minimax.io/blog/minimax-m31f)
[116] [chat_template.jinja MiniMax-M3.1-Flash](https://huggingface.co/MiniMaxAI/MiniMax-M3.1-Flash/blob/main/chat_template.jinja)
[117] [Model Invocation - MiniMax API Docs](https://platform.minimax.io/docs/guides/text-generation)
[118] [Anthropic SDK - MiniMax API Docs](https://platform.minimax.io/docs/api-reference/text-anthropic-api)
[119] [Tool Use & Interleaved Thinking - MiniMax API Docs](https://platform.minimax.io/docs/guides/text-m3-function-call)
[121] [Prompt Caching - MiniMax API Docs](https://platform.minimax.io/docs/api-reference/text-prompt-caching)
[126] [LLM Rankings | OpenRouter](https://openrouter.ai/rankings)
[127] [Prompt design strategies - Gemini API](https://aistudio.google.com/docs/prompting-strategies)
[128] [Overview of prompting strategies | Gemini Enterprise Agent Platform](https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/prompts/prompt-design-strategies)
[129] [Get started with Gemini 4](https://docs.cloud.google.com/gemini-enterprise-agent-platform/models/start/get-started-with-gemini-4)
[131] [Kimi K3 - Kimi API Platform](https://platform.kimi.ai/docs/guide/kimi-k3-quickstart)
[132] [Kimi K3 API Tool Calling Best Practices](https://platform.kimi.ai/docs/guide/kimi-k3-tool-calling-best-practice)
[133] [Best Practices for Prompts - Kimi API Platform](https://platform.kimi.ai/docs/guide/prompt-best-practice)
[134] [Reasoning Effort - Kimi API Platform](https://platform.kimi.ai/docs/guide/use-reasoning-effort)
[135] [Prompting guide - Meta Model API (Muse Spark Open)](https://dev.meta.ai/docs/muse-spark-open/prompting)
[137] [Prompt Design for Complex Tasks with Hy4 Preview - Tencent Cloud](https://intl.cloud.tencent.com/techpedia/148046?lang=en)
[141] [Deep Thinking - Xiaomi MiMo](https://mimo.mi.com/docs/en-US/quick-start/usage-guide/text-generation/deep-thinking)
[144] [Prompting - Mistral Docs](https://docs.mistral.ai/inference/prompting)
[147] [Reasoning Tokens (OpenRouter docs)](https://openrouter.ai/docs/guides/best-practices/reasoning-tokens)
[148] [AI Agent Regression Testing After a Prompt or Model Change](https://openrouter.ai/blog/tutorials/ai-agent-regression-testing-after-a-prompt-or-model-change/)
[150] [OpenCode agent prompts for DeepSeek V4: a "critical technical peer" approach (r/opencodeCLI)](https://www.reddit.com/r/opencodeCLI/comments/1u1d3op/)
[151] [MiniMax M3: MiniMax 官方 M 系列提示词最佳实践 (Tabbit editorial summary)](https://go.tabbit.com/model/minimax-m3/prompts/minimax%E5%AE%98%E6%96%B9-m%E7%B3%BB%E5%88%97%E6%8F%90%E7%A4%BA%E8%AF%8D%E6%9C%80%E4%BD%B3%E5%AE%9E%E8%B7%B5)
[152] [用 Kimi K3 搭建 Agent (Kimi API platform)](https://platform.kimi.com/docs/guide/use-kimi-k3-to-setup-agent)
