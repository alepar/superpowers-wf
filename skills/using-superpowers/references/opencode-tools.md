# OpenCode Tool Mapping

Skills speak in actions ("dispatch a subagent", "create a todo", "read a file"). On OpenCode these resolve to the tools below.

## Tools

| Action skills request | OpenCode tool |
|---|---|
| Read a file | `read` |
| Create, edit or delete a file | `apply_patch` (or `edit` / `write` where enabled) |
| Run a shell command | `bash` |
| Search file contents | `grep` |
| Find files by name | `glob` |
| Fetch a URL | `webfetch` |
| Dispatch a subagent | `task` with `subagent_type: "general"` (or `"explore"` for read-only exploration) |
| Task tracking | `todowrite` |
| Invoke a skill | the native `skill` tool |

## Instructions file

When a skill mentions "your instructions file," on OpenCode this is **`AGENTS.md`** in the project (the first one found walking up from the working directory), or `~/.config/opencode/AGENTS.md` globally.

## Subagent dispatch

`task` runs the subagent inside the OpenCode process, as a child session of yours, and returns when its turn ends. Several `task` calls in one message run in parallel. A subagent runs on its agent's configured model (an agent file's `model:`), else on yours; `task` takes no per-call model.

**A super-* run's children.** When `super next` says to start a child agent, call `task` with `subagent_type: "general"`, a short `description`, and the text between the `-----` lines as the `prompt`: verbatim, its command first, exactly as printed. Never paraphrase it, and never put the run's rules, context or your own notes before or after it. The run finds each child's unit from the `--claim` command in its first message, and from the session the superpowers plugin exports to the child's shell (`OPENCODE_SESSION_ID`, `OPENCODE_PARENT_SESSION_ID`); without the plugin the run cannot tell a child from you.

A child that ends its turn without running the run's finishing command (a reasoning-only reply, or a tool call written as text) has not finished its unit: the run offers a recovery. Resume it with `task` and its `task_id` when the recovery says so.

## Task tracking

Use `todowrite` for task tracking within a session. Treat older `TodoWrite` references as the task-tracking action.

## OpenRouter credentials in evals

Tool shells must never see a real provider key. Use the protected host
installation of `run-openrouter-eval.py` described in
`super-workflow-e2e/scripts/openrouter-proxy/README.md`. It keeps the key in
a host-side proxy and hides the original dotenv and host processes from tools.
Set `provider.openrouter.options.baseURL` to the
loopback URL and `provider.openrouter.options.apiKey` to the per-run proxy
token in the eval’s `opencode.json`.

If a legacy launch exposes the original dotenv, stop the run and relaunch
through the proxy. Check redacted proxy errors from the host.
