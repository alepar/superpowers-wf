# Dossier: Anthropic prompting guidance since late September 2026

This file is a derived reading aid for the final report (`REPORT.md`, delivered by the lead as text). It is not an original source. Every factual statement cites a registered source by number; the numbers match the bibliography at the end.

## Summary

The Claude side of the digest needs an update. Two model prompting guides were published after the digest's research date of 2026-09-29: one for Claude Haiku 5.5 (model launched 2026-10-07) and one for Claude Fable 5.2 and Mythos 5.2 (launched 2026-11-09) [10]. The Fable 5.2 guide adds patterns the digest does not have (code ownership framing, approval rules that over-trigger, caution that accumulates in notes and memory, a token budget shown to the model) and reverses one Fable 5.1 behaviour (a prompt line no longer reduces thinking). Two first-party posts add harness-level guidance on subagents and on verification.

Nothing the digest cites was found withdrawn. Six specific digest claims were re-read on the live pages and all still hold. The key uncertainty is dating: the model guides and the skills pages show no last-updated line, so only the claims that were re-read can be called unchanged.

## Facet Questions and Scope

<!-- facet: F1 -->

Question: what official Anthropic prompting guidance has been published or changed since late September 2026, and which patterns are new, changed or withdrawn relative to the digest's X and C entries?

In scope: model prompting guides, the prompting best practices page, the skill authoring and Claude Code skills and subagent pages, release notes and changelog, and first-party posts on prompting, agents and verification. Out of scope: third-party commentary, which was used only to find first-party pages.

## Source Groups and Findings

### New model guides

The platform release notes announce Claude Fable 5.2 (`claude-fable-5-2`) and Claude Mythos 5.2 (`claude-mythos-5-2`), each with a 1M token context window. [10] <!-- claim: 2c67eaa34083eff9; evidence: d5daf1e8c225fb02; source: 4182359e79e632d3 --> The release notes also announce Claude Haiku 5.5 (`claude-haiku-5-5`). [10] <!-- claim: e024976817f8d411; evidence: 66a037f67a66ac34; source: 4182359e79e632d3 --> The prompting best practices page now lists a "Prompting Claude Fable 5.2" guide whose topics include effort calibration, finishing long tasks, approvals, code ownership, progress updates, subagent delegation and caution that builds up. [6] <!-- claim: ca0817a680c69d16; evidence: 47801a0c330c9983; source: da45de5646cbbc5b --> It also lists a "Prompting Claude Haiku 5.5" guide covering effort levels, search, early stopping in long agent prompts, verification on coding tasks and mid-turn user messages. [6] <!-- claim: aca19d0aa2dc775a; evidence: f48a60cc4e2ff55b; source: da45de5646cbbc5b --> The digest covers neither guide; its Fable entries rest on the Fable 5.1 guide.

### Fable 5.2: effort and thinking (touches C01, X13)

`high` is the default effort for Claude Fable 5.2 on the Claude API, and the guide says to start there. [1] <!-- claim: 915b9cdaa0e0f50d; evidence: 82baed578b49e829; source: 38b9fa2c486c5d6e --> At `high` and above the model thinks before almost every reply, and in Anthropic's testing an instruction to answer directly without deliberating did not stop it from thinking at `medium` and above. [1] <!-- claim: 54306de7740bb5b0; evidence: e1104c916318bf88; source: 38b9fa2c486c5d6e --> The best practices page gives the same advice for Fable 5.2: lower the effort level instead of using a prompt line. [6] <!-- claim: b8c5649931f588d9; evidence: e06bb036d95d3c97; source: da45de5646cbbc5b --> The guide also says effort has little effect on the length of replies, and that prompting is the way to change length and tone. [1] <!-- claim: 1ef6c687d005dbe7; evidence: 4335a14a98160460; source: 38b9fa2c486c5d6e -->

The guide states the change from the previous model directly: Fable 5.1 usually followed a line such as "answer directly without deliberating", and on Fable 5.2 that addition does not stop the model from thinking at `medium` and above. [1] <!-- claim: 42b8bd28e018ca94; evidence: 8c96efed23e4f8a0; source: 38b9fa2c486c5d6e --> It also says to rerun the effort sweep rather than carry over a setting tuned on Fable 5.1 or Opus 5.5. [1] <!-- claim: 2617b6cf7ee00796; evidence: dc6cfa24b15c7fda; source: 38b9fa2c486c5d6e -->

This is the one reversal found between model generations. The digest's C01 already flags "don't overthink" prose, so the entry needs a sharper reason rather than a new rule.

### Fable 5.2: finishing, approvals and accumulated caution (touches X12, X16, X01, X08, K4)

On long, multistep tasks Fable 5.2 sometimes ends a turn before the work is done, by listing what is left, offering to continue, or stopping at an ordinary obstacle such as a timeout, and this happens more often at `low` and `medium` effort. [1] <!-- claim: 36b4183dba5ab67a; evidence: ef2c6cdbbe3b096e; source: 38b9fa2c486c5d6e --> Anthropic's suggested text removed most endings that ask permission or offer to continue but not endings that list what remains and then stop, and output tokens rose by about 30 percent. [1] <!-- claim: 61a0ac2480c0f7ff; evidence: 2b1a379cb22bb1d7; source: 38b9fa2c486c5d6e --> Because the model asks less often with that text, the guide says to keep your own confirmation step for risky or irreversible actions. [1] <!-- claim: 71136ba47c5671cb; evidence: 4f25f24c79e1e0c8; source: 38b9fa2c486c5d6e -->

The guide warns that approval rules must be specific: in testing with nobody present to approve, a rule that listed "sending messages to people outside this conversation" among steps needing approval led the model to hold back about half of its routine requests to colleagues and other teams. [1] <!-- claim: 65467444d7e1f9f4; evidence: 716ae5d594614221; source: 38b9fa2c486c5d6e --> It says cautious instructions can build up from past sessions through memory, notes and instruction files, which is counterproductive when the model follows them closely and asks for unnecessary approval. [1] <!-- claim: 7461752a3ae924e0; evidence: 0a824840dc6cd6e8; source: 38b9fa2c486c5d6e --> It says the model treats an instruction containing "never" as absolute, and recommends "ask for approval before deleting files" over "never delete files" when the model should keep responsibility for the action. [1] <!-- claim: 11aed9200879780a; evidence: b2c7b1dd8d3916d4; source: 38b9fa2c486c5d6e --> It adds that a condition such as "stop and review at the first error" can block autonomous work, so unneeded stopping conditions should be removed or narrowed. [1] <!-- claim: 18ff6c353ca83d33; evidence: 878f6c40001cac99; source: 38b9fa2c486c5d6e --> Before migrating, the guide says to delete cautions whose reason no longer holds and to rewrite absolute rules with their scope and reason. [1] <!-- claim: 64ec98e9c146b723; evidence: 8b508e9820c3aa1c; source: 38b9fa2c486c5d6e -->

### Fable 5.2: code ownership (touches C04, K5)

Fable 5.2 pays close attention to who owns the code: when the prompt said nothing about ownership or presented the code base as someone else's, it tended to add to the existing structure even when that duplicated code, and when the prompt said the code base was its own it often consolidated duplicates and sometimes made related fixes without being asked. [1] <!-- claim: a83b94b40875351a; evidence: 237045c1a20661b7; source: 38b9fa2c486c5d6e --> A scope-limiting rule does not cancel the effect: the model still consolidated duplicated code in more than half of runs when "No drive-by refactors, renames or cleanups" appeared earlier in the same prompt. [1] <!-- claim: cb2a07187aebe732; evidence: 7ce2de389a64fbe1; source: 38b9fa2c486c5d6e -->

This matters for the digest's K5 keep-list item (scope fence on a write-capable agent). A fence remains correct, but a prompt that also calls the model the owner or maintainer of the code base now pulls against it.

### Fable 5.2: subagents (touches C05, X09)

At `xhigh` and `max` effort Anthropic saw Fable 5.2 use subagents in an agentic coding product to review its own work, which Fable 5.1 did not do on the same tasks. [1] <!-- claim: 63110999c21de28e; evidence: ef7ecc11b36c949f; source: 38b9fa2c486c5d6e --> The guide says to review any lines in the system prompt, skills or agent files that tell the model to delegate. [1] <!-- claim: 005802a4e91c43ed; evidence: 8944784bf502c739; source: 38b9fa2c486c5d6e --> It recommends a tool description that states what a subagent adds to the cost of a session, when delegation is and is not worth it, and how to brief a subagent. [1] <!-- claim: 3bd6c8e841df3733; evidence: 2f382df8d0edd635; source: 38b9fa2c486c5d6e --> The Fable 5.1 guide had a different delegation item: do not force the lead agent to stop and wait for each subagent. [2] <!-- claim: 5b996eab8078e890; evidence: 015d038fd48dc3ec; source: 557f96ccb3270d91 --> The 5.2 guide has no counterpart to that item; it is absent, not withdrawn.

### Fable 5.2: harness review, progress and reports (touches C02, C06)

Some harnesses show the model a token budget; the guide says the size of that budget changes how much Fable 5.2 spends, and that removing a large budget lowered cost at equivalent performance on coding tasks at `high` and `xhigh` effort. [1] <!-- claim: 736bb354c46e969a; evidence: d563bd7aa8e4bd22; source: 38b9fa2c486c5d6e --> The guide reports that the two Opus 5.5 chat-prompt sentences telling the model to treat an earlier answer as done reduced Fable 5.2's thinking on follow-up questions. [1] <!-- claim: e60d7cf279f396c9; evidence: 6a02211c9697b917; source: 38b9fa2c486c5d6e --> It warns that Fable 5.2 follows style rules closely, so a hard limit such as "one instruction per sentence, in 20 words or fewer" can make its prose choppy. [1] <!-- claim: 4ccfa49a8175f42e; evidence: 80d3958723325a21; source: 38b9fa2c486c5d6e --> It says to keep conversation history append-only apart from compaction and context editing, which keeps the cache hit rate high and drops no thinking. [1] <!-- claim: 46b3d11ea89b4adb; evidence: 7dc7d96fbc093778; source: 38b9fa2c486c5d6e -->

The guide notes that Fable 5.2 sometimes writes little user-facing text during long runs of tool calls and may make its first tool call without saying what it is about to do. [1] <!-- claim: da30567296a4e29a; evidence: d2e22c60fe583670; source: 38b9fa2c486c5d6e --> It says the people who read a final report after long agentic work usually have not seen the tool calls or files behind it, so the report needs to make sense on its own. [1] <!-- claim: 8d50455749d42c7d; evidence: 0fd8d667fb7cdd0e; source: 38b9fa2c486c5d6e --> Prompts, skills or tool descriptions that ask the model to write out its reasoning in the response should be removed. [1] <!-- claim: e24d92c859b6bafe; evidence: e9934acdc93344d4; source: 38b9fa2c486c5d6e -->

The Fable 5.1 guide says to remove or replace anti-formatting language because Fable 5.1 uses bold, headers and lists less. [2] <!-- claim: d7edef3bb3150a4b; evidence: 86f311eff6e4d9a3; source: 557f96ccb3270d91 --> The Fable 5.2 guide has no formatting-in-chat section, so the digest's "drop anti-formatting rules for Fable" conflict note rests on the 5.1 guide alone.

### Haiku 5.5 (touches X06, X12, X01, C01, C07)

The Haiku 5.5 guide says existing Haiku 4.5 prompts should perform well without changes unless they ask the model to write its reasoning in the response. [3] <!-- claim: 0bc79af5428e2200; evidence: 000fdc43d77f9a01; source: 8ac74a7d6b303288 --> `medium` is the default effort and the recommended starting point, including for agentic coding. [3] <!-- claim: 4b076b42d008901a; evidence: 1aa88b1114c9773e; source: 8ac74a7d6b303288 --> Telling Haiku 5.5 in the prompt to answer directly did not stop it from thinking. [3] <!-- claim: 861667b2e2b0b3d9; evidence: c8037cc47427328e; source: 8ac74a7d6b303288 --> A blanket instruction to search for any present-day factual question made the model search on half of the prompts that needed no search and did not produce more correct answers. [3] <!-- claim: caf10b02c4263881; evidence: b2d6ab0778e8988a; source: 8ac74a7d6b303288 --> With a long coding-agent system prompt at `low` effort, Haiku 5.5 sometimes stops early and hands the task back to the user. [3] <!-- claim: 5b79920fc39b7e1a; evidence: c49517c6ded483b4; source: 8ac74a7d6b303288 --> At `low` and `medium` effort it sometimes reports a code change as done without running a check, and the guide offers a paragraph to add to the system prompt for that case. [3] <!-- claim: 79df7bc05acd3979; evidence: 88931f79bddb7dda; source: 8ac74a7d6b303288 --> The guide says never to put user text inside a `tool_result` block. [3] <!-- claim: 3e3eaa20511f5ab0; evidence: 94a9345f757a5983; source: 8ac74a7d6b303288 --> Haiku 5.5 sometimes writes reasoning-like text in the visible reply, more often with thinking off or at `low` effort. [3] <!-- claim: b6128090cca2faff; evidence: 9b24f09e10de8a61; source: 8ac74a7d6b303288 --> Prompts that ask Haiku 5.5 to write its thinking in the response might be declined with the `reasoning_extraction` category. [3] <!-- claim: 2830130ee8fbb09d; evidence: 97b63d6dd4949d11; source: 8ac74a7d6b303288 -->

The digest has a `claude-haiku` reader id (labelled Haiku 4.5 in `models.json`) but no Haiku-specific entry. Haiku 5.5 now sits with Sonnet 5.5 on the "needs a concrete check at low or medium effort" side of X06.

### Digest claims re-read on the live pages

| Digest claim | Entry | Status | Source |
|---|---|---|---|
| "If in doubt, use [tool]" causes overtriggering | X01 | The best practices page still says that instructions such as "If in doubt, use [tool]" cause overtriggering. [6] <!-- claim: d45ee1de796f6287; evidence: 33c84d7355a7a316; source: da45de5646cbbc5b --> | best practices |
| Soften "CRITICAL: You MUST" to normal wording | X01 | Still present: the page says normal prompting such as "Use this tool when..." can replace "CRITICAL: You MUST use this tool when...". [6] <!-- claim: ce3e5d532ed493da; evidence: ba5780274782a29c; source: da45de5646cbbc5b --> | best practices |
| Opus 5.5 unattended-run paragraph, text-only end of turn is not proof of done | X16 | The Opus 5.5 guide still says to treat a text-only end of turn as a report rather than as proof the task is done. [4] <!-- claim: 0ff4747b931815ba; evidence: b4528206adcf29a5; source: 72a68f793144bdd2 --> | Opus 5.5 guide |
| Leave the unattended addition out where a person answers | X16 | The Opus 5.5 guide still says to leave the addition out of human-in-the-loop applications. [4] <!-- claim: 5890cd4a91d941d4; evidence: 7847f63890ea16a0; source: 72a68f793144bdd2 --> | Opus 5.5 guide |
| `reasoning_extraction` refusal | C01 | The Opus 5.5 guide still says requests that push the model to reproduce its internal reasoning might be declined with the `reasoning_extraction` category. [4] <!-- claim: 94c3f7a40fe5418d; evidence: d97dad2511fa8551; source: 72a68f793144bdd2 --> | Opus 5.5 guide |
| Sonnet 5.5 reports done without a real check at low effort | X06 | The Sonnet 5.5 guide still says that at `low` effort the model sometimes reports a change as done without running a check that exercises it. [5] <!-- claim: bf8d8c648967aa3c; evidence: cd2387a094ff4e2e; source: bde4560d5d6a11ce --> | Sonnet 5.5 guide |
| No user text in `tool_result` | C07 | The Sonnet 5.5 guide still says never to put user text inside a `tool_result` block. [5] <!-- claim: 043621864b596968; evidence: 2490dc59d23bc87c; source: bde4560d5d6a11ce --> | Sonnet 5.5 guide |
| Description plus `when_to_use` truncated at 1,536 characters | X03 | The Claude Code skills page still says the combined `description` and `when_to_use` text is truncated at 1,536 characters in the skill listing. [8] <!-- claim: 1bfbf8d5a8213b37; evidence: 956c2f75592798f3; source: 542f21c1085b8849 --> | Claude Code skills |
| First 5,000 tokens of an invoked skill re-attached after compaction | C08 | The Claude Code skills page says it keeps the first 5,000 tokens of each re-attached skill and that re-attached skills share a combined budget of 25,000 tokens. [8] <!-- claim: a2f04c52dd417832; evidence: 9948a2f4ec19d314; source: 542f21c1085b8849 --> | Claude Code skills |

Two host limits need clearer labelling in the digest. The Claude Code skill listing budget scales at 1% of the model's context window, and when the listing overflows Claude Code drops descriptions starting with the least-invoked skills. [8] <!-- claim: a447a7210050fc1a; evidence: 15d86ac05e82ec24; source: 542f21c1085b8849 --> The platform skill authoring page caps `description` at 1,024 characters. [7] <!-- claim: 8d0af3c3fe3dedb9; evidence: 78c1547b25ca603b; source: ee885bfc4c773cf4 --> The digest's "about 2% of context" figure belongs to Codex, and its 1,536-character figure belongs to Claude Code only.

### Claude Code subagent documentation (touches X09, C05)

Each Claude Code subagent starts with a fresh, isolated context window and does not see the conversation history, the skills already invoked, or the files already read. [9] <!-- claim: 1d52a93c3a45ddf8; evidence: e01efaabb833f8a3; source: 7dc93e85c023d968 --> By default a subagent can spawn subagents of its own, up to three layers below the main conversation. [9] <!-- claim: c2cec6ae8c993f4e; evidence: 0b649a236ca92d1a; source: 7dc93e85c023d968 --> Claude Code shows a startup warning when the combined descriptions of custom subagents exceed 15,000 tokens. [9] <!-- claim: 6ec2510d313aca02; evidence: 11d44f6796ee3661; source: 7dc93e85c023d968 --> The same page still recommends phrases like "use proactively" in a subagent's description to encourage delegation. [9] <!-- claim: 48122b5353cefd44; evidence: c9ec2c5d95b8a4e4; source: 7dc93e85c023d968 -->

### First-party posts since late September

Subagents. An Anthropic article dated 2026-10-22 argues for folding subagents into one agent loop [12]. It reports that a single agent with skills frequently outperformed both the one-prompt-for-everything design and the subagent design on quality, often at lower cost and latency per task. [12] <!-- claim: 6038296e94d96eb8; evidence: a73cf6ca55b7efb5; source: 13225fd2d3574734 --> It keeps subagents for three cases: measurable degradation from context bloat, parallel tasks that need fresh context windows, and a single agent that struggles to select tools or faces conflicting instructions in the system prompt. [12] <!-- claim: 03022146fb6c77a7; evidence: 79fcba1561507992; source: 13225fd2d3574734 --> It names "the Frankenprompt", where every team adds a sentence to the system prompt, as a failure mode that produces conflicting rules. [12] <!-- claim: 6bb654da04334e6d; evidence: 1fee81e0960a5ed3; source: 13225fd2d3574734 --> It also observes that recent models increasingly narrate their progress and check their work as they go, which makes some harness elements redundant. [12] <!-- claim: b8b29cf730e27c99; evidence: df723e2afcb2d719; source: 13225fd2d3574734 -->

Verification. A Claude Code team post dated 2026-11-16 describes verification as harness design [14]. It says running the app end to end matters more than tests. [14] <!-- claim: 157df3dc4cba7554; evidence: 080089f16247eb3b; source: 9a0aa0e71b450c03 --> If a check is still failing after three rounds, Claude stops and brings in a human. [14] <!-- claim: 051a69635c3e2fa9; evidence: 7173b438255b7f8d; source: 9a0aa0e71b450c03 --> A change that can modify the check that judges it makes the check broken. [14] <!-- claim: e816a562e54855b3; evidence: 57c1793e88e88812; source: 9a0aa0e71b450c03 --> Adding a second, more expensive reviewer on top of the primary one is often worse than tuning the primary. [14] <!-- claim: adba72f956fd5905; evidence: 0a206fdb438d165c; source: 9a0aa0e71b450c03 --> Rules need cleaning up too, because test suites, verification steps and .md files only grow if allowed to. [14] <!-- claim: 2acef1d654897f38; evidence: dd61d9f2ea126932; source: 9a0aa0e71b450c03 -->

Model choice. A model-selection post is dated 2026-11-09 [15]. It says providing a means of self-verification is often more cost effective and adds less latency than changing effort levels. [15] <!-- claim: 4cfae050a31083a6; evidence: 4320b4975633b055; source: 6d32c6450e419289 --> It also advises putting subagents on smaller models. [15] <!-- claim: 45d2e81df6c026e5; evidence: c486e57f4777912c; source: 6d32c6450e419289 -->

Context engineering (undated, probably earlier than the window). An Anthropic developer post says that with the newest models, giving examples constrains them to a certain exploration space. [13] <!-- claim: bea6d82e8a4461a9; evidence: 7ffc757f73b90346; source: cba45323be0d5ea1 --> It reports removing over 80% of Claude Code's system prompt for models like Claude Opus 5 and Claude Fable 5 with no measurable loss on coding evaluations. [13] <!-- claim: 5b99eb710a5ff605; evidence: 9708700cde43aaf9; source: cba45323be0d5ea1 --> It advises against making skills overconstrained except in highly important areas. [13] <!-- claim: 7bfaf0f65142de05; evidence: e1df9eb377a3833c; source: cba45323be0d5ea1 -->

Changelog. The Claude Code changelog for October and November 2026 contains mechanics, not prompting guidance. One relevant entry: unrecognized model names containing "sonnet" or "haiku" now get the shorter system prompt. [11] <!-- claim: 285056201deef3f6; evidence: 34be665509829ee1; source: 3d68ad8e1324eb33 -->

## Counterevidence and Disagreements

The counter-position was that nothing material changed. It holds for the pages the digest already cites: every re-read claim is still present. It fails for the model line-up, because two guides are new.

Three tensions inside Anthropic's own material are worth recording:

1. Verification. The digest tells scouts to strip blanket verification language for Opus and Fable readers (X06). The verification post describes a verify skill and an end-to-end run as standard practice [14]. These do not conflict once separated: the post is about what the harness provides, and X06 is about prose nagging such as "double-check". The digest should say so.
2. Delegation. The Claude Code subagent page recommends "use proactively" in descriptions [9], while the Fable 5.2 guide says to review standing lines that tell the model to delegate [1]. The reader model decides which applies.
3. Examples. The best practices page still calls a few well-crafted examples one of the most reliable ways to steer output [6], while the undated context-engineering post says examples constrain the newest models [13]. The digest's existing wording (flag a single sample that will be over-indexed) is consistent with both.

## Methodological Limits and Open Gaps

- The Opus 5.5, Sonnet 5.5, best practices and skills pages show no last-updated line. Only the claims in the table above were re-read; other silent edits since 2026-09-29 cannot be excluded.
- The search extractor strips fenced code blocks, so Anthropic's suggested prompt texts (the Fable 5.2 "finish the whole task", ownership and report paragraphs, the Sonnet verification paragraph, the Opus unattended paragraph) were seen only through a summarising fetch. They are not quoted here and are not used as evidence.
- The Opus 5, Sonnet 5 and Fable 5 guides were not re-read. The digest's Opus 5 headings ("Task scope and over-verification", "Controlling subagent spawning") were not re-verified.
- The context-engineering post has no visible date; it is treated as background.
- The always-on agents and multi-agent posts on the Anthropic blog index were not read in full.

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
[11] [Claude Code changelog](https://code.claude.com/docs/en/changelog)
[12] [Building agents: When to fold subagents into your main agent loop](https://claude.com/resources/articles/building-agents-when-to-fold-subagents-into-your-main-agent-loop)
[13] [The new rules of context engineering for Claude 5 generation models](https://claude.dev/blog/the-new-rules-of-context-engineering-for-claude-5-generation-models/)
[14] [How the Claude Code team thinks about verification](https://claude.dev/blog/how-the-claude-code-team-thinks-about-verification/)
[15] [Which Claude model should you build with? Fable, Opus, Sonnet, or Haiku](https://claude.dev/blog/which-claude-model-should-you-build-with/)
