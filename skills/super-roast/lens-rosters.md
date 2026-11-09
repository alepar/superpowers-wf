# Design-mode lens rosters

Both roast and `./triage-prompt.md` promise that a design triage returning **no domains** widens
the core lens set instead of shrinking the scout pool. The engine makes this explicit via two
config keys; `scripts/assemble-args.mjs` reads both lists from this file.

- **`config.coreLenses`** — lenses that always run in design mode:
  `['premortem', 'completeness', 'yagni', 'failure-mode', 'feasibility']`.
- **`config.widenLenses`** — added *only* when triage returns zero domains:
  `['security', 'maintainer']`.

Non-empty domains never trigger widening — the domain scouts themselves cover that ground.
PR mode has no equivalent: `config.coreLanes` always runs, and triage only ever adds lanes.
