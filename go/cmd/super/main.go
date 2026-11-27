// The super binary: the superauto, supercode, superdesign and superroast
// entries, one run per state dir, the driver verbs under `wf`.
// `./super next` prints the coordinator bootstrap; `./super install` packages
// the binary and its skills into a repo; `./super eval tinycalc prepare|verify`
// runs the tinycalc live eval.
package main

import (
	"fmt"
	"io"
	"os"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/fsx"
	"github.com/alepar/super-workflow/docs/proposals/go-api/gh"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/internal/contain"
	"github.com/alepar/superpowers-wf/go/superauto"
)

func main() {
	wf.TuneGCForCLI() // as wf.MainWith would: cli calls wf.CLI directly
	os.Exit(cli(config(), os.Args[1:], os.Stdout, os.Stderr))
}

// config is the binary's wiring: the entry registrations, the adapter registry
// and the detached effect runner, which re-executes this binary through the
// hidden verb.
func config() wf.MainConfig {
	exe, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "locating the running binary: %v\n", err)
		os.Exit(1)
	}
	defs := superauto.Registrations()
	return wf.MainConfig{
		Defs:         defs,
		Adapters:     registry(),
		EffectRunner: shell.DetachedRunner(exe),
		Extra: map[string]func(args []string, stdout, stderr io.Writer) int{
			shell.DetachedVerb:           shell.RunDetached,
			installVerb:                  install,
			uninstallVerb:                uninstall,
			evalVerb:                     evalCommand,
			modelsVerb:                   models,
			contain.Verb:                 contain.Main,
			superauto.BaselineSourceVerb: superauto.BaselineSourceCommand,
		},
		Binary: "super",
		// Only run selects an entry (StateDirFor). Driving verbs use the
		// first entry's default; the other drivers name their state
		// directory explicitly.
		DefaultStateDir: stateDirFor(defs[0].Def.Name()),
		StateDirFor:     stateDirFor,
		// A snapshot fork (dev rewind --out, dev restore, fanout) installs the
		// running binary here when the restored world lacks it: git leaves the
		// ignored .superpowers/bin/ out.
		InstalledBinary: installBinPath,
		// A world that ignores .superpowers/ keeps install's manifest out of
		// git, so every snapshot carries it: a fork's install can then tell
		// the skills it wrote from the project's.
		SnapshotFiles: []string{installManifest},
	}
}

// stateDirFor is an entry's state directory: one per entry.
func stateDirFor(entry string) string { return ".superpowers/state/" + entry }

// registry is the adapter registry of the binary: one runtime per tool.
func registry() *wf.Adapters {
	a := wf.NewAdapters()
	for _, rt := range []wf.AdapterRuntime{
		fsx.Runtime(fsx.Config{}),
		shell.Runtime(shell.Config{}),
		git.Runtime(git.Config{}),
		gh.Runtime(gh.Config{}),
		bd.Runtime(bd.Config{}),
	} {
		if err := a.Register(rt); err != nil {
			panic(err)
		}
	}
	return a
}
