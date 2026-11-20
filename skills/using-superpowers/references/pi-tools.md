# Pi Tool Mapping

Skills speak in actions ("dispatch a subagent", "create a todo", "read a file"). On Pi these resolve to the tools below.

| Action skills request | Pi equivalent |
| --- | --- |
| Dispatch a subagent (`Subagent (general-purpose):` template) | Use an installed subagent tool such as `subagent` from `pi-subagents` if available |
| Task tracking ("create a todo", "mark complete") | Use an installed todo/task tool if available, otherwise track tasks in the plan or `TODO.md` |

## Subagents

Pi core does not ship a standard subagent tool. The `pi-subagents` package is a strong optional companion and provides a `subagent` tool with single-agent, chain, parallel, async, forked-context, and resume/status workflows. If no subagent tool is available, do not fabricate `Task` calls; execute sequentially in the current session or explain that the optional subagent capability is not installed.

**A super-* run's children.** A run does not use a subagent tool on pi. When `super next` says to start a child agent, it prints the exact command to run with your `bash` tool, three lines that start a background `pi -p` process with its brief as a quoted here-document:

```
SUPER_PI_CHILD=wf-<claim> SUPER_PI_PARENT="$PI_SESSION_ID" nohup pi -p -ne --session-id wf-<claim> [--model M] [--thinking E] <<'WF_BRIEF' >/dev/null 2><stderr file> &
<the text between the lines>
WF_BRIEF
```

Run it exactly as printed, one bash call per child, with the text between the `-----` lines pasted unchanged in place of `<the text between the lines>`, its command first. Nothing in the brief needs quoting or escaping: the quoted `WF_BRIEF` delimiter keeps the shell from expanding anything in it. Nothing goes before the command except an optional `cd <absolute dir> && ` on its first line (the child then counts only if its session starts in that directory), and nothing goes after the closing `WF_BRIEF` line (no `echo`, `sleep`, `pgrep` or another command). Change nothing else: no other options, no other stderr path, no foreground run, no extra text. The run matches a child to its launch only by that command in your own session and by the child's session named for its claim; a changed command leaves the child unmatched. The children run on their own; `super next` tells you when they finish.

**A child that never started or stopped working.** A child that fails before its first prompt (unknown model, no key) leaves no session; why it failed is in the stderr file the line names, and the "not started" message points to it. A stalled child is one whose lease ran out: `super next` asks whether it still runs. Look by its environment, since pi retitles its process `pi`: `grep -lz '^SUPER_PI_CHILD=wf-<claim>$' /proc/[0-9]*/environ` lists its processes. If one is listed, it is still working, perhaps inside one long tool call: leave it running and answer with the `heartbeat active` command `super next` printed. Answer with the `heartbeat died` command only when the check confirmed it gone: grep read every environment and listed none; its unit is then offered again. If grep reported an error (Permission denied, exit 2), or the child may run where your session cannot see its processes (another PID namespace), you cannot tell: answer neither, its claim stays pending, and `super next` asks again.

**Resuming a child.** Run a resume line `super` prints in the child's own working directory: pi finds a session id only there, and elsewhere it starts a new session without saying so. A resume the run refuses (for example a session pi cannot reload) falls back to a fresh hand-out.

## Task lists

Pi core does not ship a standard task-list tool. If a todo/task extension is installed, use its documented tool. Otherwise use Superpowers plan files, checklists in Markdown, or a repo-local `TODO.md` for task tracking. Older Superpowers docs may refer to `TodoWrite`; treat that as the task-tracking action above.

## OpenRouter credentials in evals

Tool shells must never see a real provider key. Use the protected host
installation of `run-openrouter-eval.py` described in
`super-workflow-e2e/scripts/openrouter-proxy/README.md`. It keeps the key in
a host-side proxy and hides the original dotenv and host processes from tools.
Set `providers.openrouter.baseUrl` in
the fresh `models.json`. Set `OPENROUTER_API_KEY` to the per-run proxy token.

If a legacy launch exposes the original dotenv, stop the run and relaunch
through the proxy. Check redacted proxy errors from the host.
