package main

import (
	"io"
	"os"
	"path/filepath"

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
	cfg.SuccessorNote, cfg.EndedNote = successorNote, endedNote
	return wf.CLI(cfg, args, stdout, stderr)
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
