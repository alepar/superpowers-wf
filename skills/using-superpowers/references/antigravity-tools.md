# Antigravity CLI (`agy`) Tool Mapping

Skills speak in actions ("dispatch a subagent", "create a todo", "read a file"). On the Antigravity CLI (`agy`) these resolve to the tools below.

| Action skills request | Antigravity CLI equivalent |
|----------------------|----------------------|
| Dispatch a subagent (`Subagent (general-purpose):` template) | `invoke_subagent` with a built-in `TypeName` — `self` for full-capability work, `research` for read-only |
| Task tracking ("create a todo", "mark complete") | a **task artifact** — `write_to_file` with `IsArtifact: true` and `ArtifactType: "task"` (see [Task tracking](#task-tracking)). **Not** `manage_task`, which manages background processes. |

## Task tracking

Antigravity has **no todo tool** (`manage_task` manages background
processes — `list`/`kill`/`status`/`send_input` — it is *not* a checklist). When a
skill says to create a todo list or track tasks, maintain a **task artifact**: a
markdown checklist saved with `write_to_file` (`IsArtifact: true`,
`ArtifactMetadata.ArtifactType: "task"`), edited with `replace_file_content` /
`multi_replace_file_content` as you go.

At the start of any multi-step task, create the task artifact listing every step of
your plan. As you complete each step, edit the artifact to mark it done (`- [x]`).
If the plan changes, update the checklist. Keep it current — it is your source of
truth for what remains; once the conversation gets long, re-read it before starting
each step.

## Running under an engine (super-auto)

When an engine hands you a spawn line, follow it literally.

**Spawning a child.** One `invoke_subagent` call per unit, with flat args:
`TypeName: "self"`, a `Role`, and `Prompt` = the engine's brief, verbatim (the
engine's command first). Start several units as several calls, in one response or
several. Never add `Model` unless the spawn line has it. A child that "went idle"
is not done: ask the engine.

**Waiting.** Applies to the coordinator and to every child alike. Run the engine's
blocking commands (`next`, `wait`) with `WaitMsBeforeAsync` set (required), at least
as long as the engine's blocking wait. If the command is backgrounded, end the turn
and act on the `task-<n>` completion message, which carries the output. If the output
looks cut, run the engine's read-only `status` command. Never re-run the blocking
command.

**Agent mode.** Run agy in Default agent mode (`"agentMode": ""` in
`<home>/.gemini/antigravity-cli/settings.json`) with a `permissions.allow` list
covering every command the run uses. Auto mode sandboxes commands and hides other
conversations' records, and an unlisted command under `-p` ends the run silently.
`tests/antigravity/install-eval-home.sh` lays out such a home.

agy's own sandbox is off in Default mode: isolation comes from outside agy (an
isolated `HOME`, a scratch workspace, and bwrap where the eval harness provides it).
