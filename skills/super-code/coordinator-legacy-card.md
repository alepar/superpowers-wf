# Coordinator card (re-injected after compaction)

This card is for the coordinator. Children follow their own dispatch.

Recover the existing legacy run from the `run.md` or ledger named in `## Run state`.
If a Workflow call is still running, it owns dispatch and merging. Wait for its
notification. If you drive ordinary subagents, resume the procedure in
`coordinator-subagents.md` using the recorded state.

Find both coordinator guides above the state block's `scripts:` directory.
`coordinator-workflow.md` describes task state, gates, and Finish. For a legacy
super-auto invocation, use the phase recorded in `run.md` and the super-auto
skill's `resume.md`.
