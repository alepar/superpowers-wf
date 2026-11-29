# Implementer report: t1

Status: implemented at a32a5b9cde12a2ec5a7b2415fb8749889fe47c59

## What was done

Added `Sub` to `calc.go` (returns `a - b`) with a doc comment, and the table test `TestSub` in `calc_test.go` with rows for zero, positive, a positive result going negative, and a negative minuend.

## Assumptions

None beyond the brief.

## Tests

- Added `TestSub` to `calc_test.go` (table test).
- No existing test was changed or removed.

## Verification

```
$ go test -run TestSub ./... -v
=== RUN   TestSub
=== RUN   TestSub/zero
=== RUN   TestSub/positive
=== RUN   TestSub/positive_to_negative
=== RUN   TestSub/negative_minuend
--- PASS: TestSub (0.00s)
    --- PASS: TestSub/zero (0.00s)
    --- PASS: TestSub/positive (0.00s)
    --- PASS: TestSub/positive_to_negative (0.00s)
    --- PASS: TestSub/negative_minuend (0.00s)
PASS
ok  	tinycalc	0.002s
$ go vet ./...
$ gofmt -l .
```

## Evidence

```json
[{"sourceTree":"78a2a6f077edd0e81ee0e8c235f42f1cd5a297ae","command":"go test -run TestSub ./...","configuration":"go1.26 linux/amd64","outcome":"pass","location":"report.md#verification","kind":"live"}]
```

## Test hygiene

No processes started.
