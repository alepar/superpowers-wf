# superpowers-wf Go module

Module `github.com/alepar/superpowers-wf/go`: the super-* workflow client (`superauto`, `cmd/super`, `evals`).
It requires the generic engine `github.com/alepar/super-workflow/docs/proposals/go-api` at a released
version, pinned in `go.mod`. An engine change reaches this module only when the pin is bumped
(`go get github.com/alepar/super-workflow/docs/proposals/go-api@vX.Y.Z && go mod tidy`); the engine
CHANGELOG's Upgrading section is the migration guide for that bump. Unreleased engine work (on engine
main or a branch) reaches it only through a new engine tag or a local `go.work`.

To develop the engine and this module together, use an uncommitted `go.work` (git-ignored) instead of
editing `go.mod`:

```sh
cd go
go work init . /path/to/super-workflow/docs/proposals/go-api
```

Keep the file in `go/` rather than exporting `GOWORK`: tests build fixture modules in temporary
directories, and an exported `GOWORK` reaches those child builds and breaks them. With `go/go.work`
present every `go` command under `go/`, including the gate, builds against that engine checkout;
`GOWORK=off` builds against the pin.

`bash go/scripts/test` is Go green: `go build`, `go vet`, `gofmt -l` empty, `go test -count=1 ./...`. Its
first line names the engine it resolved (`engine: <module> <version or (workspace)> <dir>`).

The live eval tier builds `cmd/super` and runs `super eval tinycalc prepare|verify`.

Give an agent coordinator this launch instruction, for every harness:

> Follow `wf next` and start the children it offers. Ask for help only when `wf next` explicitly requires a person, and wait for their reply. Leave finding tradeoffs and open report questions to the workflow and keep driving.
