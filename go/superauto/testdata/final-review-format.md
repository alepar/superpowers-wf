Whole-epic review of the integration branch.

## Cross-task seams

The task 3 cache and the task 5 invalidation agree on the key format; nothing composes wrong.

## Verdict
not ready (one requirement row is not delivered)

## Must fix before landing
- Requirement row R2 is reachable only from tests: no production caller of the new exporter exists
  (evidence: go/export/export.go has no importer outside export_test.go)

## Untested scope
- the full-suite sweep was deferred to the caller, so no measurement of this branch exists yet

## Deferred OK
- none
