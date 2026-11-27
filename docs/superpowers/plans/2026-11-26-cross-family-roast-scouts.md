# Roast scouts on both model families (sw-pp7j)

Workflow side of cross-family children (super-workflow private note
`cross-family-children.md`, sections 3 and 8 steps 4-5). The engine side shipped in v0.4.3
(OnFamily, harness.Headless, the spawn verb) and v0.4.4 (wf.HarnessOf).

## What the fork does

- **Option.** `Options.Scouts`: unset or `"same"` runs scouts on the coordinator's harness,
  and `"both"` also runs each lane on the run's other family. An unknown value is refused
  when `--options` is decoded. The option rides each roast's input options, so super-auto,
  super-code and super-design pass it to their roasts with no extra wiring.
- **Fan-out.** Each scout Map (core, extra) holds every lane once, plus a copy of the lane
  marked `Other` when the run asked for both. Its key is `<lane>@other`. The scout child routes
  each item (`RoastScoutFamily`) to one of two agent states: `RoastScoutRun` with no family
  hint, or `RoastScoutRunOther` with `OnFamily(FamilyOther)`. Both use the strong tier, the
  same prompt and the same checks.
- **No fallback.** An other-family unit whose harness is unavailable settles at
  `RoastScoutUnavailable` (class `Unavailable`). It never runs on the home family. The lane
  counts toward `otherFamilyLost`, and the round reports `[low coverage]` and
  `[other family unavailable]`.
- **Tags.** The scout Yield stamps `Family` with `wf.HarnessOf` on the state whose output it
  accepted: the harness on the hand-out record, never the scout's own claim. Each raw finding
  carries `family`. A merged finding lists `families`, and the deduper, the judge seats (on
  the blind finding) and the reporter all see them. The prompts say that agreement across
  families is worth noting but is never a severity rule.
- **Checks.** The super-roast registered check runs the `scouts-same` and `scouts-both`
  option variants. TestFuzzRoast runs one seed in three with `scouts=both`.

## Deviation from the note's section 3 (accepted by vision, 2026-11-26)

Section 3 said to use two Map states per fan-out (home and other, each with its own join).
The fork uses one Map per fan-out with a per-item route to two agent states. Two sequential
Maps would run every other-family scout only after all the home scouts, which doubles the
scout phase's wall time. One Map runs both families at once.

The ruling that matters still holds. The family is a per-state dispatch hint, with no
per-item family in the engine. Each family has its own agent state, model tier and
Unavailable route.

## Not done here

- The run-start family preflight is static, so it also runs under `scouts=same` (accepted
  as is; P3 sw-nfk6).
- Recorded-probe contexts cannot read `HarnessOf` (P3 sw-opba). The Yield that calls it is
  not a route, so no probe records it.
