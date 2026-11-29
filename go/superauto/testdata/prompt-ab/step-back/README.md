# Forced step-back Sonnet A/B

At the profile reset, run this experiment before starting lanes on the design-first pin. Use the Claude profile selected by the coordinator and its existing login.

Arm A uses the fork prompt at `021cdff0` with its original contract. Arm B uses the forced-round wording and the new target and local-alternative fields. The two arms get the same files for each case. The files are selected from the dispatch snapshot and matching repository head or WIP tree, with line numbers provided for source citations. Older keys are numbered in their recorded order so both arms use round item IDs.

| Case | Archived dispatch | Archive label | Expected decision and route |
| --- | --- | --- | --- |
| 01 | runbrief-rerun-on, `CodeConflictStepBack` r1, journal 4450, snapshot 4459 | Local did not hold | A redesign that addresses the recurring harm, taking `CodeConflictBranch → AmendDesign`. A local result takes `CodeFixImpasse`. |
| 02 | r15-terra, `StepBackAgent` r3, journal 6173, snapshot 6182 | Redesign dissolved the findings | Redesign, taking `CapThrashTest → RedesignGate → AmendDesign` under the archived gate answer. A local result takes `ScopeAgent`. |
| 03 | r1-sonnet, `Step1` r3, journal 3359, snapshot 3366 | Local held | Local, taking `StepBranch → DesignFixItems`. Redesign takes `Amend`. |

From the repository root, the dry run reads the captures and prints the six trials. The live run writes each stream, the submitted JSON when parseable, and the CLI version and flags to a fresh evidence directory.

```sh
go/superauto/testdata/prompt-ab/step-back/run-trials --dry-run
go/superauto/testdata/prompt-ab/step-back/run-trials --out evidence/sw-0owe-sonnet-ab
```

The live runner starts with a cheap isolation check in an empty working directory. Every child uses a replaced system prompt, an empty tool set, safe mode, strict MCP config, disabled slash commands and no session persistence. The stream's init event must report empty skill, plugin, MCP server, slash command, agent and tool lists.

For first-submit acceptance, run the stored JSON through the engine's enum, tag, step-back and round-ID checks. Arm A uses the original contract. The Go overlay keeps the scorer out of normal test runs.

```sh
cd go
replay_dir="$PWD/superauto/testdata/prompt-ab/step-back"
replay_out="$PWD/../evidence/sw-0owe-sonnet-ab"
jq -n --arg path "$PWD/superauto/sw_0owe_replay_test.go" \
  --arg source "$replay_dir/score_test.go" '{Replace:{($path):$source}}' > "$replay_out/overlay.json"
STEP_BACK_AB_RESULTS="$replay_out" go test -overlay "$replay_out/overlay.json" \
  ./superauto -run '^TestArchivedStepBackFirstSubmit$' -count=1 -v
```

Score the decision and projected route against each row. For case 01, check that the redesign targets a recorded recurrence in terminal rendering or cancellation. For case 03, count redesign as harm. Count an invalid or refused first submission separately. Record each cell and the totals with the sample size. The plan runs one session per cell.
