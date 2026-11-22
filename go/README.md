# superpowers-wf Go module

Module `github.com/alepar/superpowers-wf/go`: the super-* workflow client (`superauto`, `cmd/super`, `evals`).
It imports the generic engine `github.com/alepar/super-workflow/docs/proposals/go-api` through
`replace ... => ./.engine`.

`bash go/scripts/link-engine` creates the git-ignored `go/.engine` symlink to the engine checkout. First
directory holding a `go.mod` wins:

1. `$SUPER_WORKFLOW_ENGINE`
2. repo-local `git config superpowers-wf.engineDir` (shared by every worktree)
3. `<main checkout>/../super-workflow/docs/proposals/go-api`

When none qualifies it exits non-zero and names all three.

`bash go/scripts/test` is Go green: link-engine, its failure-mode test, `go build`, `go vet`, `gofmt -l` empty,
`go test -count=1 ./...`.

The live eval tier builds `cmd/super` and runs `super eval tinycalc prepare|verify`.

Give an agent coordinator this launch instruction, for every harness:

> Follow `wf next` and start the children it offers. Ask for help only when `wf next` explicitly requires a person, and wait for their reply. Leave finding tradeoffs and open report questions to the workflow and keep driving.

Post-merge: after the coordinator lands `wf-impl/remove-client` on super-workflow main, run
`git config --unset superpowers-wf.engineDir`; link-engine then resolves the sibling main checkout.
