# Hermes Agent Tool Mapping

Skills speak in actions ("dispatch a subagent", "create a todo", "read a file"). On Hermes Agent these resolve to the tools below.

## Tools

| Action skills request | Hermes tool |
|---|---|
| Read a file | `read_file` |
| Create a new file | `write_file` |
| Edit a file (targeted patch) | `patch` |
| Run a shell command | `terminal` |
| Search file contents | `search_files` |
| Find files by name | `terminal` with `find` |
| Fetch a URL / read a webpage | `web_extract(urls=[...])` |
| Search the web | `web_search(query=...)` |
| Dispatch a subagent | `delegate_task(goal=..., context=..., toolsets=[...], role="leaf")` |
| Task tracking | `todo` tool |
| Invoke a skill | `skill_view("skill-name")` |

## Instructions file

When a skill mentions "your instructions file," on Hermes Agent this is **`AGENTS.md`** in the project directory, or **`SOUL.md`** globally at `~/.hermes/SOUL.md`.

## Invoking a skill

Hermes Agent has a `skills` toolset with `skill_view` and `skills_list` tools.
To invoke a superpowers skill, use:

```
skill_view("brainstorming")
skill_view("test-driven-development")
```

If `skill_view` cannot find a superpowers skill (it may not appear in the catalog
until the plugin fully registers it), fall back to reading the SKILL.md directly:

```
read_file(path="~/.hermes/plugins/superpowers/skills/<skill-name>/SKILL.md")
```

This fallback is the same mechanism used by other harnesses without native skill loading.

## Subagent dispatch

Use `delegate_task` to spawn isolated subagents for parallel or sequential workstreams:

```
delegate_task(goal="...", context="...", toolsets=[...], role="leaf")
```

If `delegate_task` is unavailable, do the work inline rather than inventing tool calls.

**A super-* run's children.** When `super next` says to start a child agent, its whole task is the text between the `-----` lines. Pass that text verbatim as the `goal`, with its command first, exactly as printed. Never paraphrase it, and never put the run's rules, context or your own notes before the command. Add nothing: the command prints the child's whole task. Hermes logs only about the first 500 characters of a goal, and the run finds each child's unit from the `--claim` command in that text. A rewritten brief can push the claim past the cut, and the run then refuses the child's work.

**Approval denials in delegated children.** Under smart approvals, Hermes can deny a flagged action in a child without showing the person a prompt. Use your unit's `failed` command with `--class approval` and quote the exact command or tool call in `--reason`. Report it to the coordinator and end your child task. The unit stays held without spending a retry. If you are the coordinator, review the reported action and request approval through your normal Hermes prompt. Run the printed `wf retry` command once the blocker is cleared, or leave the unit parked.

## Task tracking

Use the `todo` tool for task tracking within a session. For multi-agent task boards, use `hermes kanban` CLI if available. Treat older `TodoWrite` references as the task-tracking action.

## OpenRouter credentials in evals

Tool shells must never see a real provider key. Use the protected host
installation of `run-openrouter-eval.py` described in
`super-workflow-e2e/scripts/openrouter-proxy/README.md`. It keeps the key in
a host-side proxy and hides the original dotenv and host processes from tools.
Use a fresh `HERMES_HOME/config.yaml` with `model.provider` set
to `openrouter` and `model.base_url` set to the loopback URL. Set
`OPENROUTER_API_KEY` to the per-run proxy token.

If a legacy launch exposes the original dotenv, stop the run and relaunch
through the proxy. Check redacted proxy errors from the host.
