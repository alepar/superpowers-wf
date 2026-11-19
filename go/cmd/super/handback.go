package main

import (
	"bytes"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// endedExit is the engine's exit code for a next that found the run ended or
// stopped, or waiting at a reserved gate: necessary for an ended run, never
// sufficient.
var endedExit = func() int {
	for _, e := range wf.ExitCodes {
		if e.Name == "ended" {
			return e.Code
		}
	}
	return -1
}()

// isNext reports whether args are `next` or `wf next`: the calls that can
// hand out a run's ended instruction.
func isNext(args []string) bool {
	return len(args) > 0 && (args[0] == "next" || args[0] == "wf" && len(args) > 1 && args[1] == "next")
}

// nextWithHandback runs a next and passes its stdout through. When the next
// exited with endedExit (so never on a loop poll, --help or a usage error), the
// engine rendered text (its output is not a JSON document) and the run has
// ended (the engine's own status says so: phase ended, not a stop; the exit
// code alone cannot, a waiting human gate shares it), the delivered
// handback's lines follow (handbackLines).
func nextWithHandback(cfg wf.MainConfig, args []string, stdout, stderr io.Writer) int {
	var out bytes.Buffer
	code := wf.CLI(cfg, args, &out, stderr)
	if _, err := stdout.Write(out.Bytes()); err != nil {
		return code
	}
	if code != endedExit || json.Valid(bytes.TrimSpace(out.Bytes())) {
		return code
	}
	if s := handbackLines(cfg, args); s != "" {
		_, _ = io.WriteString(stdout, s)
	}
	return code
}

// driveFlags are the engine's run-identity flags of a driving verb, copied from
// args unchanged so the status call names the run the next did.
func driveFlags(args []string) (flags []string, stateDir string) {
	for i := 0; i < len(args); i++ {
		a := args[i]
		for _, name := range []string{"state-dir", "run-id", "assets", "workspace"} {
			if v, ok := strings.CutPrefix(a, "--"+name+"="); ok {
				flags = append(flags, a)
				if name == "state-dir" {
					stateDir = v
				}
			} else if a == "--"+name && i+1 < len(args) {
				flags = append(flags, a, args[i+1])
				if name == "state-dir" {
					stateDir = args[i+1]
				}
				i++
			}
		}
	}
	return flags, stateDir
}

// handbackLines is what an ended run's text next gains when the run delivered
// its handback: the absolute handback path, the handback's own records: and
// report: lines, and the instruction to hand it to the person. It is empty
// unless the engine reports the run ended (not stopped), and when the run has
// no handback.md or the one there names another run's records directory (a
// predecessor's, carried over to a successor that ended before its own
// report).
func handbackLines(cfg wf.MainConfig, args []string) string {
	flags, stateDir := driveFlags(args)
	if stateDir == "" {
		stateDir = cfg.DefaultStateDir
		flags = append(flags, "--state-dir", stateDir)
	}
	var out bytes.Buffer
	if wf.CLI(cfg, append([]string{"wf", "status", "--json"}, flags...), &out, io.Discard) != 0 {
		return ""
	}
	var st wf.RunStatus
	if json.Unmarshal(out.Bytes(), &st) != nil || st.Phase != wf.RunEnded || st.Stopped || st.Run == "" {
		return ""
	}
	records, err := filepath.Abs(filepath.Join(stateDir, "runs", string(st.Run), "records"))
	if err != nil {
		return ""
	}
	path := filepath.Join(records, superauto.HandbackPath)
	raw, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var recLine, reportLine string
	for _, line := range strings.Split(string(raw), "\n") {
		if strings.HasPrefix(line, "records: ") {
			recLine = line
		} else if strings.HasPrefix(line, "report: ") {
			reportLine = line
		}
	}
	if recLine == "" || reportLine == "" || !sameDir(strings.TrimPrefix(recLine, "records: "), records) {
		return ""
	}
	return "handback: " + path + "\n" + recLine + "\n" + reportLine + "\n" +
		"  Your final report to the person is that handback: relay it whole, ending with its records: and report: lines.\n"
}

// sameDir reports whether a and b are the same existing directory.
func sameDir(a, b string) bool {
	sa, err := os.Stat(a)
	if err != nil {
		return false
	}
	sb, err := os.Stat(b)
	return err == nil && os.SameFile(sa, sb)
}
