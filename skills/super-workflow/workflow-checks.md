# Workflow recovery and verification

Fork paths are relative to your `superpowers-wf` checkout. Engine paths are relative to
`docs/proposals/go-api` in your `super-workflow` checkout or `go/.engine` in the linked fork.

## Bind each reachable path

At a join or re-entry, trace the happy path, each early exit, a failed producer, and each retry or repair route. Use named typed inputs and explicit artifacts. When a fallback needs the original work set, freeze its IDs before asking the agent to plan and use the same IDs in the check and fallback. Add a scripted assertion for each incoming path that can reach the consumer. On an existing journal, test adoption at the changed boundary, then drive the fixture through the actual consumer and verify the bound value or the intended stop before it. The engine tests in `wf/adopt_bindings_test.go` distinguish a lost producer, a missing field, and a failure edge that supplies no output. Drive opaque callbacks with boundary inputs to establish the actual producer order.

Use an explicitly templated field for a binding and keep agent-produced values literal. For example, the engine shell effect API in `shell/shell.go` accepts `InTemplate(wf.Template("{workdir}"))` when the effect directory has a declared `workdir` binding. Exercise the resolved path in a script or test. An unexpanded directory can appear as a missing executable on a real run.

## Test failure and recovery

Use engine example `examples/resumable/def.go` for observation-backed `DoneWhen`
and an `Uncertain` route. Use `examples/unavailable/def.go` and
`examples/checkrepair/def.go` for outcomes and bounded repair.
Test exhaustion, resume after an interrupted effect, and required operator decisions.
Choose whether a bookkeeping failure stops the phase or permits a reported degraded result.

Two fork regression examples carry the work across a failure. `TestLastRoundShouldFixGetsOneExtraRound` checks that an incomplete plan is refused and the fallback still files the outstanding work. `TestUpheldFixerDisputeGetsOneFixAttempt` and `TestR7TerraUnfinishedFindingEndsAutonomousRunSuccessfully` distinguish attempted work, settled evidence, and the resulting verdict. See `go/superauto/sfround_test.go` and `go/superauto/fix_dispute_test.go` in the fork.

The superauto preflight places the tracker read, failure policy, and completed outcomes next to each other. The unavailable read has a bounded backoff. A completed check that returns false has its own stop route. This is the tracker excerpt from `go/superauto/superauto.go` in the fork.

```go
tracker.Observes(trackerProbe)
tracker.Retry(wf.Attempts(1, tracker.To(stopHard, "PreflightTracker failed x1")).
	OnClassBackoff(wf.Unavailable, tracker.To(stopHard, "tracker read unavailable after backoff: check that bd answers in the workspace, then resume"),
		30*time.Second, time.Minute, 2*time.Minute))
wf.RouteValue(tracker, trackerOK,
	wf.On(true, tracker.To(capability, "bd --version and bd list succeed")),
	wf.On(false, tracker.To(stopHard, "bd not usable in the workspace (bd --version or bd ready failed): install bd and run bd init, then resume").Ends(endsEnvironment)),
)
```

When shortening an existing edge, compare the inventory and definition hash before you adopt the change. The engine tests in `wf/authoring_test.go` show equivalent helper forms preserving both render and hash. Changing the shape of a case table can change its recorded identity even when the destination stays the same.

## Choose evidence for the claim

| Check | What to inspect |
| --- | --- |
| Lint and graph render | Run the definition's lint and render checks. Inspect named states, reachable edges, exit classes, gates and declared effects. Try `go run ./cmd/workflow graph tour` from the engine module. |
| Edge inventory and hash diff | On each fork graph edit run `go test ./superauto -run '^TestEdgeInventory' -count=1` from `go/`. Compare `super hash <entry>` using baseline and candidate builds. Investigate differences before adopting a live journal. The hash tracks definition structure and named assets. Exercise callback behavior in path tests. |
| Scripted paths and product checks | Feed representative results and adapter faults into the real graph. Assert route, terminal outcome, required evidence, and whether a requested side effect actually happened. Verify product behavior independently of the agent's report. |
| Live eval | Check whether a real harness and model produce usable results, recover within bounds, and leave the expected evidence. Attribute a failing eval to the task, workflow, engine, or setup using the journal and receipts. |

For intentional inventory changes, use the `runs/` and `evidence/` directories from the
`super-workflow-e2e` checkout that holds the recorded eval journals. The generator reads
`journal.jsonl` and `journal.jsonl.gz` under those roots. Confirm that the roots contain the
recorded journals you mean to keep. Never regenerate with missing or empty journal roots.
The generator overwrites the committed inventories and would drop their recorded coverage and examples.
Run from the fork's `go/` directory. See the inventory contract at `go/superauto/testdata/edges/README.md` in the fork.

```sh
e2e=/path/to/super-workflow-e2e
env WF_EDGES_REGEN=1 WF_EDGES_JOURNALS="$e2e/runs:$e2e/evidence" \
  go test ./superauto -run '^TestEdgeInventoryRegenerate$' -count=1 -v -timeout 60m
```

Use the full checker pass for a changed definition. For a regeneration that should preserve the
existing checker coverage, add `WF_EDGES_CHECKER=keep` to the `env` arguments. It matches
coverage by edge ID. Inspect the diff, rerun `TestEdgeInventory`, and check `gofmt -l .` before committing.

For a scripted path with explicit route and terminal assertions, run this from the engine module.
The test source is `examples/tour/sim_test.go`.

```sh
go test ./examples/tour -run '^TestTourRevisesPlanAndRepairsFailedSuite$' -count=1
```

`go run ./cmd/wfcheck check tour` exercises calibration and fault inputs. A passing checker
with `scenario runs: 0` provides no evidence for a scripted route or terminal. Use the path test
to verify those outcomes.

For a fork change, finish with the repository's `bash scripts/test-suite` gate. If the change affects a continuing run, keep the baseline pin and inspect the first changed edge, binding, or effect before choosing whether to adopt, rewind, or keep that run on its starting definition.
