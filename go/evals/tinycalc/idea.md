Add integer arithmetic to the tinycalc Go module in this repository. The module
is `tinycalc` (package `tinycalc`, file `calc.go`, tests in `calc_test.go`).

Break the work into exactly three leaf beads, with these titles, and no others
besides the integration sweep and any fix bead the review loop files:

1. Title: `Add with tests`
   - Signature: `func Add(a, b int) int`
   - Acceptance: Add returns a+b; a table test `TestAdd` covers zero, positive
     and negative operands.
   - Test command: `go test -run TestAdd ./...`

2. Title: `Sub with tests`
   - Signature: `func Sub(a, b int) int`
   - Acceptance: Sub returns a-b; a table test `TestSub` covers zero, positive
     and negative operands.
   - Test command: `go test -run TestSub ./...`
   - Independent: Sub has no blocker and blocks nothing.

3. Title: `Mul with tests`
   - Signature: `func Mul(a, b int) int`
   - Acceptance: Mul returns a*b; a table test `TestMul` covers zero, positive
     and negative operands.
   - Test command: `go test -run TestMul ./...`
   - Mul is implemented by repeated Add (a loop that calls Add), so Mul is
     blocked by Add. Add exactly one dependency edge, Mul blocked by Add, and
     record this line in Mul's description:
     `blocked-by <Add id>: consumes Add`

Add must be implemented and closed before Mul is started. Every function lives
in `calc.go` and every test in `calc_test.go`, and `go test ./...` must pass at
the branch tip when the work is done.
