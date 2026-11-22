# Evals

One contrived project, `tinycalc`, checks that the runnable `superauto` definition
carries an idea through to code, end to end. Its pieces:

- `tinycalc/`: the fixture repository template, the prescriptive idea text and the
  `Expectation` a finished run must meet (three leaf beads, the integration sweep, the
  `Mul` blocked by `Add` edge, three signatures, terminal `Done`).
- `oracle/`: a table of scripted answers keyed by qualified state, and the loop that
  drives any `wf.Executor` with it.
- `verify/`: checks one finished run against an `Expectation` and reports every failed
  check by name.
- `testdata/skills/`: a stub skills root whose scripts honour the exit-code contract of
  `superauto/scripts.go`.
- `live/`: `prepare` and `verify` of the live tier, behind `super eval tinycalc`.

## Offline tier

No model and no network (bd metrics are turned off under the pinned HOME). Needs `git`, `bd` and `go` on PATH; each test fails with a message
naming the missing tool, so a runner without one cannot report green over a skipped tier.
`SUPER_SMOKE_ALLOW_MISSING_TOOLS=1` is the one opt-out: a missing tool then skips the
test instead. Every eval tier, live and real-root included, follows this rule.

```
cd go
go test ./evals/...
```

- `evals/tinycalc`: the engine in process, real `git` and `bd` in a temp directory, the
  stub skills root, the oracle answering every instruction. The run is autonomous with
  both roasts on, and ends in `Done` with the branch handed off to the supervisor, which the
  run records as its coordinator (no menu, no merge).
- `evals/live` (`TestCLITierOfflineRun`): the same oracle table drives the run through the
  built `cmd/super` binary instead. Each paged `wf` verb
  is a separate process that re-folds the `FileJournal`; the oracle submits through each
  instruction's own `submit` line. Every agent instruction must carry a downgraded model.
- `evals/skillsroot_test.go`: the contract test of a skills root. It checks the stub by
  default and the real root when the real-root resolver finds one (see below). It also checks that
  every file of the run tree the definitions read has a state that writes it, and that every
  `[..]` parameter of a prompt is bound (the stub prompts carry the real tokens, so the
  default run catches an unfilled one).

### Real-root tier

The real-root resolver (`go/internal/testroot`) picks the skills root: its env override
(an absolute path to a skills directory, named in that file) if set, else the co-located
`skills/` of this checkout when `node` and `jq` are installed. When neither is set, a missing `node` or
`jq` fails the tests that read that root (unless `SUPER_SMOKE_ALLOW_MISSING_TOOLS=1`, which skips them),
and a missing build checkout still skips, logging the reason. The root is only read: the drive takes a path, size and
mtime snapshot before and after and fails if either differs.

```
cd go
go test ./evals/... -count=1 -v -run 'TestSkillsRootContract|TestStubParity|TestProseParams|TestStubPromptsCarry|TestOfflineSuperAutoRealRoot'
```

- `TestOfflineSuperAutoRealRoot` (`evals/tinycalc`): the same engine, git and bd and oracle
  table as the offline tier, over the real root. It must end `Done`, every agent prompt
  must be free of unfilled `[..]` parameters and `{{` placeholders, no shell effect that runs
  a script under the root may fail, and the root must be unchanged afterwards.
- `TestStubParity`, `TestStubPromptsCarryRealParameters` and `TestProseParamsExistInRealRoot`
  (`evals/skillsroot_test.go`) hold the stub to the real scripts and prompts: a missing input
  file is exit 2 on both, and each stub prompt carries the real prompt's parameters.

## Live tier

A real Claude session spawns real subagents for the run's instructions. It costs model
tokens and wall time, so it is a check run by hand (or by the orchestrator in a report
phase), never by `go test`.

1. Build the binary outside the repository, so the build leaves no untracked file in the
   module. The run is started and driven with `./super` (`cmd/super`: the coordinator
   loop `wf next`, the children's `wf prompt --claim` and `wf done`, and
   `heartbeat` for a stall), which also carries `eval tinycalc prepare` and `verify`. The
   printed commands name `super` by absolute path:

   ```
   cd go
   SUPER="${TMPDIR:-/tmp}/workflow-eval/super"
   go build -o "$SUPER" ./cmd/super
   ```

2. Prepare. This writes the fixture into a fresh repository (`git init`, one commit,
   `bd init --prefix tc`, a local bare origin so the roast pre-flight has a merge base),
   starts a `superauto` run in it and prints the run id, the paths and the coordinator
   prompt filled in:

   ```
   "$SUPER" eval tinycalc prepare --skills-root <absolute path of the real skills root> --super-bin "$SUPER"
   ```

   Flags: `--super-bin` (required), `--dir` (default: a fresh temp directory), `--state-dir`
   (default `<dir>.state`). The run is started with `autonomous` on and both roasts on, and with
   `--model-map opus=sonnet,fable=sonnet,sonnet=haiku`.

3. Drive. Hand the printed prompt to a coordinator session and let it loop; the protocol
   is `COORDINATOR.md` in the super-workflow engine repository (the printed prompt is
   `coordinator-prompt.md`). Use this launch instruction:

   > Follow `wf next` and start the children it offers. Ask for help only when `wf next` explicitly requires a person, and wait for their reply. Leave finding tradeoffs and open report questions to the workflow and keep driving.

   At `finish/Menu`, the coordinator asks the person and waits for their reply.
   It may relay only the answer the person chose; it must not choose an answer itself.
   This also applies to the throwaway evaluation repository.

   The offline CLI tier (`TestCLITierOfflineRun`, `evals/live`) drives the same binary through
   the same paged verbs with the oracle standing in for the subagents, and reads
   `wf status --json`.

   Scenario `kill-and-resume` (`live.KillAndResume`, driver spec section 12): the
   orchestrator selects it for a second live run. A coordinator drives until roast scout units
   are claimed; the orchestrator kills that session without letting it submit; a fresh
   session is told only the state dir (`live.ResumePrompt`: run `"$SUPER" next --state-dir
   <dir>`) and runs the bootstrap's loop to the end: its `next` offers the dead session's units
   again once their children show no life (degraded `orphan` records). Its offline twin is
   `TestKillAndResumeScenarioOffline`, the same steps with the oracle, which clears the dead
   session at once with the manual `wf heartbeat died --session <old>`.

4. Verify:

   ```
   "$SUPER" eval tinycalc verify --dir <dir> --run <run id>
   ```

   Prints each failure as `<check>: <detail>` and exits 1 when there is any; `verify: ok`
   and exit 0 otherwise. Besides the checks of `evals/verify` it requires that the finish
   handed the branch off (its `HandedOff` state ran) and neither merged nor opened a PR.

### Cost knobs

- `--model-map from=to[,from=to]`, applied once when the run starts and journaled. The
  eval uses `opus=sonnet,fable=sonnet,sonnet=haiku`, one step down for every hint. It is
  fixed in `evals/live`; to change it, start the run with `super run
  --model-map ...` by hand (the `run` line is `live.RunArgs`).
- The options file: `skipPlanRoast` and `skipCodeRoast` (both false in the eval) drop the
  two roasts, the most expensive phases.
- The tinycalc fixture is three tiny functions; the cost is the fixed shape of the
  workflow, not the project.

The live run itself is a check outside the Go tree's tests: nothing here calls a model,
and a leaf implementer cannot spawn subagents. Record its evidence (journal summary and
`verify` output) with the run.

Every tier runs under one environment, `evals/evalenv`: it scrubs the inherited
`CLAUDE_CODE_SESSION_ID`, `CODEX_THREAD_ID`, `GIT_DIR`, `GIT_WORK_TREE` and the other git
repository selectors, pins `HOME`, `XDG_STATE_HOME`, `XDG_CONFIG_HOME` and git's global and
system config under one root, and turns bd metrics off there. For the live tier the root
is `<dir>.state/evalenv`, and `prepare` writes the same settings to `<dir>.state/env`,
which every `workflow` call on that state dir applies to the scripts it runs (see
COORDINATOR.md, section 10). So `prepare` writes only under the directory it prints and its
`<dir>.state` and `<dir>.origin.git` siblings, and the run does not touch the host
checkout, its tracker or the user's state directory. `TestLiveRunTouchesOnlyPrintedDirs`
pins this: it drives a whole run from an environment holding a session id, a `GIT_DIR`, a
`HOME` and an `XDG_STATE_HOME` that point at canaries, and requires the canaries unchanged.
