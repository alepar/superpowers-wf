package main

import (
	"bytes"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// cli runs the CLI over args. On `run` it names where a successor run enters:
// the engine says `previous run <id> ended: <cause>; continuing as <new id>`
// on stderr, and the line gains ` from <phase>`, the entry the successor's
// definition selects from the run.md it carried over (superauto.SuccessorPhase).
//
// On `next` or `wf next` whose text output is an ended run's instruction, the
// delivered handback's path and its records: and report: lines follow
// (nextWithHandback).
func cli(cfg wf.MainConfig, args []string, stdout, stderr io.Writer) int {
	if isNext(args) {
		return nextWithHandback(cfg, args, stdout, stderr)
	}
	if len(args) == 0 || args[0] != "run" {
		return wf.CLI(cfg, args, stdout, stderr)
	}
	entry, stateDir := runTarget(cfg, args[1:])
	w := &successorWriter{w: stderr, phase: func(id string) string {
		raw, err := os.ReadFile(filepath.Join(stateDir, "runs", id, "records", superauto.RunMDPath))
		if err != nil {
			return superauto.SuccessorPhase(entry, "")
		}
		return superauto.SuccessorPhase(entry, string(raw))
	}}
	code := wf.CLI(cfg, args, stdout, w)
	w.flush()
	return code
}

// runTarget is the entry `run` starts (its first argument when it names a
// registration, else the first registration) and the state dir it uses
// (--state-dir, else the configured default).
func runTarget(cfg wf.MainConfig, args []string) (entry, stateDir string) {
	if len(cfg.Defs) > 0 {
		entry = cfg.Defs[0].Def.Name()
	}
	if len(args) > 0 {
		for _, r := range cfg.Defs {
			if args[0] == r.Def.Name() {
				entry = r.Def.Name()
			}
		}
	}
	stateDir = cfg.DefaultStateDir
	for i, a := range args {
		if v, ok := strings.CutPrefix(a, "--state-dir="); ok {
			stateDir = v
		} else if a == "--state-dir" && i+1 < len(args) {
			stateDir = args[i+1]
		}
	}
	return entry, stateDir
}

// successorLine is the engine's successor notice on `run`.
var successorLine = regexp.MustCompile(`^previous run (\S+) ended: .*; continuing as (\S+)$`)

// successorWriter passes stderr through line by line, appending ` from
// <phase>` to the successor notice when the phase is known.
type successorWriter struct {
	w     io.Writer
	buf   []byte
	phase func(id string) string
}

func (s *successorWriter) Write(p []byte) (int, error) {
	s.buf = append(s.buf, p...)
	for {
		i := bytes.IndexByte(s.buf, '\n')
		if i < 0 {
			return len(p), nil
		}
		line := string(s.buf[:i])
		s.buf = s.buf[i+1:]
		if m := successorLine.FindStringSubmatch(line); m != nil {
			if ph := s.phase(m[2]); ph != "" {
				line += " from " + ph
			}
		}
		if _, err := io.WriteString(s.w, line+"\n"); err != nil {
			return len(p), err
		}
	}
}

// flush writes a trailing partial line.
func (s *successorWriter) flush() {
	if len(s.buf) > 0 {
		_, _ = s.w.Write(s.buf)
		s.buf = nil
	}
}
