# Design-mode lens rosters

`scripts/assemble-args.mjs` reads both config lists below. The Go workflow runs
the core lenses and adds the lanes or domains named by triage. A design triage
with `domains: []` adds no domain scouts.

- **`config.coreLenses`** — default core roster for design review:
  `['premortem', 'completeness', 'yagni', 'failure-mode', 'feasibility']`.
- **`config.widenLenses`** — compatibility field, available to manual runners:
  `['security', 'maintainer']`.

In PR mode, `config.coreLanes` defines the core roster and triage adds conditional
lanes.
