# Coordinator card (re-injected after compaction)

This card is for the coordinator. Children follow their own dispatch.

Resume the same run using the workspace, state dir, and run ID in the `## Run state`
block. From that workspace, run `.superpowers/bin/super wf next --state-dir "<state dir>" --run-id "<run>"`.
Reuse the last command for that run when available, including its child cap and
assets path. Recover any missing part of the run identity from the launch or last
`wf next` command before driving.

Follow the engine's printed instructions and start any children it offers. The
engine owns dispatch, waiting, state transitions, and recovery.

When `wf next` requires a person for a gate, manual verification, or a retry-or-stop
choice, relay the request and choices and wait for the person's reply. Submit
their answer with the printed command. Complete any verification assigned to
you. Route review tradeoffs through the workflow's finding handling.

When `wf next` reports the run has ended, relay the hand-back and its report and
records paths.
