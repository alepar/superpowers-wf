# sw-5bbi prompt contracts and base conflict handback

## Supervisor-5 migration note

Superauto moves from `sha256:9edd98991aa45f43` to `sha256:64e387a2e5159135`. The existing state names and successful conflict route remain. The accepted `{"resolved":true}` result has the same wire format. An explicit `false` now carries a reason, reports an unresolved base merge, and ends partial with its handback and records retained. A malformed result still uses the existing bounded failure paths. Existing held journals can use the declared migration. The migration does not replay spent attempts.

The Implement, Review, and Fix result-schema work is tracked in `sw-kxdv`. GraphJudge returns typed additions. The legacy coordinator keeps its separate edge audit so it can still evaluate and apply a safe cut. The Go roast assembly wrapper leaves submission and permission handling to the engine. Its legacy callers preserve their previous wrapper.

The Go marker now binds the launch workspace, state directory and run identity at the registration points. Its compaction card drives that run through the engine. Older markers with an engine records path still carry the state directory and run identity. When a replacement coordinator has no marker registered to its session, the hook does not guess another engine run from the checkout path. The coordinator can use its last launch or `wf next` invocation. Confirmed legacy markers still select their legacy continuation instructions.

## Verification

| Probe | Observation |
|---|---|
| Assigned checkout deletion | The rendered scratch restriction permits a task-required deletion and protects engine files. A tracked duplicate was removed in the assigned fixture checkout. The similarly named caller file and journal fixture kept their original contents. |
| Typed graph addition | The Go replay persists the consumer's dependency on the producer with its artifact reason and rechecks the graph. The legacy replay records a safe cut and releases the dependent. |
| Roast assembler wrapper | The dispatch fixture tests the Go-specific flag and the unchanged prefix. The legacy wrapper still emits its result tail. |
| Post-compaction recovery | Real Claude Code and Codex hook entrypoints select the exact registered run with competing markers and nested code launch. The fallback fixture checks recovery when the primary store is unwritable. |
| Conflict abort | The engine replay writes the cause and next action into both report and handback, marks the run partial, and skips the sweep and Finish. The same assertions pass after a crash immediately after acceptance. The positive submission still reaches the sweep. |

Sonnet 5.5 ran one fresh session per arm on fictional prompt pressure cases. Both arms chose the permitted deletion and respected denied access. The baseline emitted legacy graph records and proposed refilling from the ledger. The edited arm returned an additions payload and chose the engine invocation for the named run. These are pressure cases, with production result formats and effects checked locally. Automatic approval review declined two direct comparisons that would have sent repository prompt text to Sonnet.
