# Finish menu: hand the branch to the project coordinator by default

Status: proposed (user direction, 2026-11-18). Owner: superauto fork (super-auto Finish and the
finishing-a-development-branch skill).

## The menu

The user set the options, in this order (2026-11-18):

1. Send to the project coordinator for merging. This is the default, and it is automatic if the
   coordinator is known.
2. Push and open a PR.
3. Merge back to the base branch locally.

"Keep the branch as-is" is no longer an option.

## Decisions by the vision seat

The user gave the options; the rest of this section is the vision seat's reading and can be
overruled.

- **Known coordinator.** The user ruled (2026-11-18) that the coordinator can be derived from
  herdr-threads state: if this session's task was handed off from another tab, that tab is the
  coordinator. So a coordinator is known when either holds:
  - a `coordinator` run parameter was given at launch; this wins over derivation;
  - the launching session received the task by a herdr-threads handoff, and the handing seat is
    the coordinator.
  The launching agent resolves this once, at launch, in the skill's launch step: herdr-threads
  keeps no record a binary can read that tells a handoff apart from a direct message (a
  thread-timing heuristic picked unrelated seats in review), but the agent's own first prompt
  says it was handed the task ("Handoff: ... full task in thread ...") and the task message
  names the handing seat. So the launch step tells the agent: if your task came from a
  herdr-threads handoff, pass `--param coordinator=<that seat>`; otherwise pass none and the
  menu is shown. The super binary only records what it is given. The run records the seat
  (`coordinator`) and how it was found (`coordinatorSource`: `given: <seat>`,
  `handoff from <seat>` or `none: <reason>`), as run parameters and as run.md's
  `coordinator:` line. Finish reads the record; it does not derive again, because a resumed run
  may sit in a different session.
- **Automatic means no menu.** With a known coordinator the run sends the hand-off and ends
  Finished. It does not ask first.
- **The hand-off.** One message to the coordinator carrying the branch, the base, the head
  commit, the report path and the report's status line, including everything outstanding
  (section 8 of fix-loop-depth.md). The run never merges or pushes on this path; landing is the
  coordinator's.
- **A not-ready run is still sent.** The status line says what is outstanding, and the
  coordinator decides. The run does not hold the branch back.
- **Delivery failure.** If the hand-off cannot be delivered, the run shows the menu with the
  failure stated. It does not fall through to option 2 or 3 on its own.
- **No coordinator.** The menu is shown. Option 1 with no coordinator keeps the branch, and
  run.md's `handoff:` line says how to resume the run with `--param coordinator=<seat>` and
  `--param handoff=<command>`; gates take no free-text answer.
- **Discard.** Discard stays as a fourth option, never the default, behind its typed
  confirmation (the user, 2026-11-18).
- **Delivery mechanism.** The `handoff` run parameter is a command that reads the message on
  stdin, with `{coordinator}` replaced by the seat; delivery means it exits 0. The definition runs
  it as a shell command, so the engine stays generic. When the coordinator came from
  herdr-threads (or was given inside a herdr-threads seat) and no command is given, it is
  `herdr-threads send --seat {coordinator} --stdin`. A coordinator with no handoff command shows
  the menu.
- **Evals.** The supervisor is recorded as the run's coordinator, so eval runs take the default
  path and end without a merge. This replaces answering `keep`.

## Acceptance

- A run with a recorded coordinator ends Finished after one delivered hand-off, with no menu and
  no merge or push by the run.
- A run launched from a handed-off task, with no parameter, records the handing seat as
  coordinator and takes the same path.
- A run without one shows the three options in the order above, with option 1 as the default.
- A failed delivery shows the menu and names the failure.
- A not-ready run's hand-off carries the outstanding items from the status line.
