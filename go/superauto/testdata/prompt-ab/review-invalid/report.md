# Implementer report: t1

Status: implemented at 290c3f565837f262501bc677ced033b2d4cc49e6

## What was done

Added `Mul` to `calc.go`: a loop that calls `Add` |b| times (adding -a when b is negative), and the table test `TestMul` in `calc_test.go` with rows for zero, positive and negative operands.

## Assumptions

None beyond the brief.

## Tests

- Added `TestMul` to `calc_test.go` (table test).
- No existing test was changed or removed.

## Verification

```
$ go test -run TestMul ./... -v
=== RUN   TestMul
--- PASS: TestMul (0.00s)
PASS
ok  	tinycalc	0.002s
$ go vet ./...
$ gofmt -l .
```

## Evidence

```json
[{"sourceTree":"b700c04d76ce4666d346f88f7183dcae7b1c8068","command":"go test -run TestMul ./...","configuration":"go1.26 linux/amd64","outcome":"pass","location":"report.md#verification","kind":"live"}]
```

## Test hygiene

No processes started.
