module github.com/alepar/superpowers-wf/go

go 1.26

require (
	github.com/alepar/super-workflow/docs/proposals/go-api v0.0.0
	github.com/pelletier/go-toml/v2 v2.3.1
	go.yaml.in/yaml/v3 v3.0.4
)

replace github.com/alepar/super-workflow/docs/proposals/go-api => ./.engine
