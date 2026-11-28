package main

import (
	"bytes"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// cli runs the engine CLI over args with the binary's notes: on `run`, the
// engine's `previous run <id> ended: <cause>; continuing as <new id>` line
// gains ` from <phase>`, the entry the successor's definition selects from the
// run.md it carried over (successorNote); a text next on an ended run is
// followed by the delivered handback's path and its records: and report:
// lines (endedNote).
func cli(cfg wf.MainConfig, args []string, stdout, stderr io.Writer) int {
	watch := &retiredWatch{w: stderr}
	cfg.SuccessorNote, cfg.EndedNote = successorNote, endedNote
	code := wf.CLI(cfg, topLevelWorkspace(args, "."), stdout, watch)
	if watch.state != "" {
		stateDir, run := flagValue(args, "state-dir"), flagValue(args, "run-id")
		if stateDir == "" {
			stateDir = cfg.DefaultStateDir
		}
		if run == "" {
			run = "<run id>"
		}
		_, _ = io.WriteString(stderr, superauto.RetiredFeedbackRecovery(watch.state, cfg.Binary, stateDir, run))
	}
	return code
}

// retiredWatch passes stderr through and notes an adoption refusal that names
// a retired upstream-feedback state as "(no such state)", so cli can print the
// person's recovery after it.
type retiredWatch struct {
	w     io.Writer
	tail  []byte
	state string
}

func (r *retiredWatch) Write(p []byte) (int, error) {
	if r.state == "" {
		r.tail = append(r.tail, p...)
		if len(r.tail) > 8192 {
			r.tail = r.tail[len(r.tail)-8192:]
		}
		for _, s := range superauto.RetiredFeedbackStates {
			if bytes.Contains(r.tail, []byte(s+" (no such state)")) {
				r.state, r.tail = s, nil
				break
			}
		}
	}
	return r.w.Write(p)
}

// flagValue is the value of --name in args (--name v or --name=v), or "".
func flagValue(args []string, name string) string {
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
			return v
		}
		if a == "--"+name && i+1 < len(args) {
			return args[i+1]
		}
	}
	return ""
}

// successorNote is the engine's SuccessorNote: "from <phase>" for the phase a
// successor of def enters at (superauto.SuccessorPhase over the run.md in its
// records), "" when it cannot be told.
func successorNote(def, records string) string {
	raw, err := os.ReadFile(filepath.Join(records, superauto.RunMDPath))
	if err != nil {
		raw = nil
	}
	if ph := superauto.SuccessorPhase(def, string(raw)); ph != "" {
		return "from " + ph
	}
	return ""
}

// topLevelWorkspace is args with run's workspace defaulted to the top level
// of the git worktree holding dir (sw-tagk): a run started from a
// subdirectory then runs on its whole worktree, which is what git names its
// paths from. An explicit --workspace is kept as given (the
// workspace-top-level preflight refuses one that is not a top level), and
// so is a dir outside any git worktree.
func topLevelWorkspace(args []string, dir string) []string {
	if len(args) == 0 || args[0] != "run" || slices.ContainsFunc(args, func(a string) bool {
		return a == "--workspace" || strings.HasPrefix(a, "--workspace=")
	}) {
		return args
	}
	cmd := exec.Command("git", "-C", dir, "rev-parse", "--show-toplevel")
	out, err := cmd.Output()
	top := strings.TrimSpace(string(out))
	if err != nil || top == "" {
		return args
	}
	// After the entry when one is named first (`run <entry> --flag ...`).
	at := 1
	if len(args) > 1 && !strings.HasPrefix(args[1], "-") {
		at = 2
	}
	return append(append(slices.Clone(args[:at]), "--workspace", top), args[at:]...)
}
