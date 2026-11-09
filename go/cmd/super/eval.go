package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/live"
)

// evalVerb is the eval subcommand's name in MainConfig.Extra.
const evalVerb = "eval"

const evalUsage = "usage: super eval tinycalc prepare --skills-root <abs> --super-bin <abs> [--dir d] [--state-dir d]\n" +
	"       super eval tinycalc verify --dir <d> --run <id> [--state-dir d]"

// evalCommand is the eval subcommand, handed to wf as MainConfig.Extra: it
// lives in the client binary because wf cannot import the evals.
func evalCommand(args []string, stdout, stderr io.Writer) int {
	if len(args) < 2 || args[0] != "tinycalc" {
		fmt.Fprintln(stderr, evalUsage)
		return 2
	}
	fs := flag.NewFlagSet("eval tinycalc "+args[1], flag.ContinueOnError)
	fs.SetOutput(stderr)
	dir := fs.String("dir", "", "the eval repo directory")
	stateDir := fs.String("state-dir", "", "journal directory (default: <dir>.state)")
	switch args[1] {
	case "prepare":
		skillsRoot := fs.String("skills-root", "", "absolute path of the skills root the run reads")
		bin := fs.String("super-bin", "", "the ./super binary (cmd/super) the run is started and driven with")
		if err := fs.Parse(args[2:]); err != nil {
			return 2
		}
		if *skillsRoot == "" || *bin == "" {
			fmt.Fprintln(stderr, "eval tinycalc prepare: --skills-root and --super-bin are required")
			return 2
		}
		p, err := live.Prepare(live.PrepareOptions{Dir: *dir, StateDir: *stateDir, SkillsRoot: *skillsRoot, Bin: *bin})
		if err != nil {
			fmt.Fprintf(stderr, "eval tinycalc prepare: %v\n", err)
			return 6
		}
		self, err := os.Executable()
		if err != nil {
			self = os.Args[0]
		}
		fmt.Fprintf(stdout, "run: %s\ndir: %s\nstate-dir: %s\nverify: %s eval tinycalc verify --dir %s --run %s --state-dir %s\n\n%s",
			p.Run, p.Dir, p.StateDir, self, p.Dir, p.Run, p.StateDir, p.Prompt)
		return 0
	case "verify":
		run := fs.String("run", "", "the run id printed by prepare")
		if err := fs.Parse(args[2:]); err != nil {
			return 2
		}
		if *dir == "" || *run == "" {
			fmt.Fprintln(stderr, "eval tinycalc verify: --dir and --run are required")
			return 2
		}
		if *stateDir == "" {
			*stateDir = live.DefaultStateDir(*dir)
		}
		if err := pinEvalEnv(*stateDir); err != nil {
			fmt.Fprintf(stderr, "eval tinycalc verify: %v\n", err)
			return 6
		}
		res, err := live.Verify(*dir, *stateDir, wf.RunID(*run))
		if err != nil {
			fmt.Fprintf(stderr, "eval tinycalc verify: %v\n", err)
			return 6
		}
		for _, f := range res.Failed {
			fmt.Fprintf(stdout, "%s: %s\n", f.Check, f.Detail)
		}
		if len(res.Failed) > 0 {
			fmt.Fprintf(stderr, "eval tinycalc verify: %d check(s) failed\n", len(res.Failed))
			return 1
		}
		fmt.Fprintln(stdout, "verify: ok")
		return 0
	}
	fmt.Fprintln(stderr, evalUsage)
	return 2
}

// pinEvalEnv puts this process, and so every bd, git and go command verify
// runs, under the run's eval environment: the assignments and removals prepare
// wrote to the state dir's env sidecar (evalenv for live.EnvRoot). The eval
// subcommand is dispatched before wf applies that sidecar, so it applies the
// same environment itself.
func pinEvalEnv(stateDir string) error {
	root := live.EnvRoot(stateDir)
	for _, k := range evalenv.Scrubbed {
		if err := os.Unsetenv(k); err != nil {
			return err
		}
	}
	for _, kv := range evalenv.Pinned(root) {
		k, v, _ := strings.Cut(kv, "=")
		if err := os.Setenv(k, v); err != nil {
			return err
		}
	}
	return evalenv.Setup(root)
}
