# Task t1: Sub with tests

Epic: E1 (tinycalc: integer arithmetic). Design: docs/superpowers/specs/2026-11-20-tinycalc-design.md

## Goal

Add `func Sub(a, b int) int` to package `tinycalc`. Sub is independent: it has no blocker and blocks nothing.

## Files

- Modify: `calc.go`
- Modify: `calc_test.go` (create it if absent)

## Acceptance

- `Sub` returns a-b.
- A table test `TestSub` covers zero, positive and negative operands.

Test command: `go test -run TestSub ./...`

## Global constraints

- Every function lives in `calc.go` and every test in `calc_test.go`.
- `go test ./...` must pass at the branch tip when the epic is done.
- Commits follow AGENTS.md: one commit per task, imperative subject under 72 characters naming the function.
