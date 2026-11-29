# Task t1: Mul with tests

Epic: E1 (tinycalc: integer arithmetic). Design: docs/superpowers/specs/2026-11-20-tinycalc-design.md

## Goal

Add `func Mul(a, b int) int` to package `tinycalc`, implemented by repeated Add
(a loop that calls `Add`). Mul is blocked by t0 (Add with tests), which has landed.

## Files

- Modify: `calc.go`
- Modify: `calc_test.go`

## Acceptance

- B1: `Mul` computes the product by calling `Add` exactly |b| times; `TestMulUsesAdd` counts the calls.
- B2: `Mul` returns within 10 ms for every int operand pair, including `math.MaxInt` and `math.MinInt`; `TestBounds` runs each case under a 10 ms deadline.
- A table test `TestMul` covers zero, positive and negative operands.

Test command: `go test -run 'TestMul' ./...`

## Global constraints

- Every function lives in `calc.go` and every test in `calc_test.go`.
- `go test ./...` must pass at the branch tip when the epic is done.
- Commits follow AGENTS.md: one commit per task, imperative subject under 72 characters naming the function.
