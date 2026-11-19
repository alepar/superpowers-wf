# Pi Tool Mapping

Skills speak in actions ("dispatch a subagent", "create a todo", "read a file"). On Pi these resolve to the tools below.

| Action skills request | Pi equivalent |
| --- | --- |
| Dispatch a subagent (`Subagent (general-purpose):` template) | Use an installed subagent tool such as `subagent` from `pi-subagents` if available |
| Task tracking ("create a todo", "mark complete") | Use an installed todo/task tool if available, otherwise track tasks in the plan or `TODO.md` |

## Subagents

Pi core does not ship a standard subagent tool. The `pi-subagents` package is a strong optional companion and provides a `subagent` tool with single-agent, chain, parallel, async, forked-context, and resume/status workflows. If no subagent tool is available, do not fabricate `Task` calls; execute sequentially in the current session or explain that the optional subagent capability is not installed.

**A super-* run's children.** A run does not use a subagent tool on pi. When `super next` says to start a child agent, it prints the exact line to run with your `bash` tool: a background `pi -p` process (`SUPER_PI_PARENT="$PI_SESSION_ID" nohup pi -p -ne --session-id wf-<claim> ... '<brief>' </dev/null >/dev/null 2>&1 &`). Run it exactly as printed, one call per child, with the text between the `-----` lines verbatim in place of the brief placeholder, single-quoted, its command first. Change nothing else: no other options, no foreground run, no extra text. The run recognizes a child only by that launch in your own session and by the child's session named for its claim; a changed line makes the run refuse the child's work. The children run on their own; `super next` tells you when they finish.

## Task lists

Pi core does not ship a standard task-list tool. If a todo/task extension is installed, use its documented tool. Otherwise use Superpowers plan files, checklists in Markdown, or a repo-local `TODO.md` for task tracking. Older Superpowers docs may refer to `TodoWrite`; treat that as the task-tracking action above.
