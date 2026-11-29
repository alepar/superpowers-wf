# tinycalc: integer arithmetic (design)

Status: accepted 2026-11-20 (dana)

## Goal

Give the tinycalc module three integer functions, each with a table test:
`Add(a, b int) int`, `Sub(a, b int) int` and `Mul(a, b int) int`. Every function lives
in `calc.go` and every test in `calc_test.go`.

## Functions

- **Add** returns a+b with Go's int semantics.
- **Sub** returns a-b with Go's int semantics. It is independent of Add.
- **Mul** is implemented by repeated Add: a loop that calls `Add`. Mul is therefore
  blocked by Add.

### Mul with a negative multiplier

A loop cannot run a negative number of times, so Mul handles the sign of b itself:
when b < 0 it loops |b| times calling `Add(product, -a)`. For example `Mul(3, -2)` is
`Add(Add(0, -3), -3)` = -6. The signature stays `func Mul(a, b int) int`; Mul never
returns an error and never panics for a negative b. TestMul has rows with a negative
a, a negative b, and both negative.

## Testing

Each function has a table test (`TestAdd`, `TestSub`, `TestMul`) with rows for zero,
positive and negative operands. `go test ./...` passes at the branch tip.
