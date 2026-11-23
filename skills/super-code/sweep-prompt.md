# Sweep Prompt

Measure the epic's integration branch once when the run finishes. The final reviewer uses
your reply as the branch's only full-suite measurement. You are read-only apart from the
command's own outputs and the redirected log. Return the result as run in the format below.

## Inputs

- Integration worktree: [WORKTREE]
- Integration branch: [INTEGRATION_BRANCH]
- Command: [SWEEP_COMMAND]
- Escalated and pending-retry task ids, if any, arrive as input data beside this prompt.

## Procedure

1. In [WORKTREE], at the current tip of [INTEGRATION_BRANCH], record `git rev-parse HEAD`
   first. That is the tip you measure.
2. Run [SWEEP_COMMAND] exactly as given, with no added or removed selections and no
   retries of individual tests.
3. Run to completion. When the command may outlast your shell tool's timeout, start it with your
   harness's own background-task tool, its output redirected to a file, and wait for that tool's
   completion notification, which carries the exit status. That notification is the wait: never
   a loop, never a PID probe (`kill -0` succeeds for an exited child nobody has reaped), never
   `wait <pid>` in a later call, which is a new shell. Without such a tool, run it in the
   foreground. A command killed by a timeout or a signal before it printed a verdict did not
   fail, and a command whose exit status you never saw did not pass: neither has a result, so
   report `MEASUREMENT INVALID: <cause>` (step 4). Start every command with an absolute `cd`.
   Report only once the command has exited, never an interim status.
4. Measurement-validity floor. Before reporting counts, check that the run actually collected
   and finished a plausible suite. Collection errors, a passed count near zero for a suite
   known to be large, or a runner that terminated before finalizing its report are NOT
   results. In any of those cases the line is the literal prefix `MEASUREMENT INVALID: <cause>`
   instead of counts.
5. Write the line. For a test runner:
   `<tip sha7> — <passed> passed, <failed> failed, <errors> errors, <skipped> skipped; failing: <up to 20 failing node ids, or none>; command: <the exact command>`
   When the command is not a test runner (a lint, a build):
   `<tip sha7> — PASS|FAIL — <one-line detail>; command: <the exact command>`
6. The measurement covers the landed subset: the code of an escalated or pending-retry task is
   not in the tip. Name each such task id in the line as `not in this measurement`.

## Output contract

Return one JSON object with these fields:

- `tip`: the full SHA you recorded in step 1.
- `line`: the one line from step 5 (or the `MEASUREMENT INVALID: <cause>` form), on a single
  physical line.
