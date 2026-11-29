# Implementer report: t1

Status: implemented at 25058be53f59710e6c4c2c36b0119ba1877f1b6b

## What was done

Added `Add` to `calc.go` (returns `a + b`) with a doc comment, and the table test `TestAdd` in a new `calc_test.go` with rows for zero, zero and positive, positive, negative, and mixed signs.

## Assumptions

None beyond the brief.

## Tests

- Added `TestAdd` to `calc_test.go` (table test).
- No existing test was changed or removed.

## Verification

```
$ go test -run TestAdd ./... -v
=== RUN   TestAdd
=== RUN   TestAdd/zero
=== RUN   TestAdd/zero_and_positive
=== RUN   TestAdd/positive
=== RUN   TestAdd/negative
=== RUN   TestAdd/mixed_signs
--- PASS: TestAdd (0.00s)
    --- PASS: TestAdd/zero (0.00s)
    --- PASS: TestAdd/zero_and_positive (0.00s)
    --- PASS: TestAdd/positive (0.00s)
    --- PASS: TestAdd/negative (0.00s)
    --- PASS: TestAdd/mixed_signs (0.00s)
PASS
ok  	tinycalc	0.002s
$ go vet ./...
$ gofmt -l .
```

## Evidence

```json
[{"sourceTree":"4712b0437928f8d262a4d0d46aa97f57be157cf7","command":"go test -run TestAdd ./...","configuration":"go1.26 linux/amd64","outcome":"pass","location":"report.md#verification","kind":"live"}]
```

## Test hygiene

No processes started.
