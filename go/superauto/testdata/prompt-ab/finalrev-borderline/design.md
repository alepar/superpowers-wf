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

## Testing

Each function has a table test (`TestAdd`, `TestSub`, `TestMul`) with rows for zero,
positive and negative operands. `go test ./...` passes at the branch tip.
