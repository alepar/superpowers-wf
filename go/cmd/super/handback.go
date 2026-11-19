package main

import (
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// endedExit is the engine's exit code for a next that found the run ended.
var endedExit = func() int {
	for _, e := range wf.ExitCodes {
		if e.Name == "ended" {
			return e.Code
		}
	}
	return -1
}()

// isTextNext reports whether args are `next` or `wf next` without --json: the
// calls whose ended instruction a coordinator reads as text.
func isTextNext(args []string) bool {
	if len(args) == 0 {
		return false
	}
	rest := args[1:]
	if args[0] == "wf" {
		if len(args) < 2 || args[1] != "next" {
			return false
		}
		rest = args[2:]
	} else if args[0] != "next" {
		return false
	}
	for _, a := range rest {
		if a == "--json" || a == "--json=true" {
			return false
		}
	}
	return true
}

// handbackLines is what the ended instruction gains when the run delivered its
// handback: the absolute handback path, the handback's own records: and
// report: lines, and the instruction to hand it to the person. It is empty when
// the run has no handback.md, or when the one there names another run's
// records directory (a predecessor's, carried over to a successor that ended
// before its own report).
func handbackLines(cfg wf.MainConfig, args []string) string {
	stateDir, runID := cfg.DefaultStateDir, ""
	for i, a := range args {
		next := ""
		if i+1 < len(args) {
			next = args[i+1]
		}
		if v, ok := strings.CutPrefix(a, "--state-dir="); ok {
			stateDir = v
		} else if a == "--state-dir" {
			stateDir = next
		} else if v, ok := strings.CutPrefix(a, "--run-id="); ok {
			runID = v
		} else if a == "--run-id" {
			runID = next
		}
	}
	if runID == "" {
		runID = soleRun(stateDir)
	}
	if stateDir == "" || runID == "" {
		return ""
	}
	records, err := filepath.Abs(filepath.Join(stateDir, "runs", runID, "records"))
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

// soleRun is the run a named binary drives without --run-id: the state dir's
// run-id sidecar, else its only run.
func soleRun(stateDir string) string {
	if raw, err := os.ReadFile(filepath.Join(stateDir, "run-id")); err == nil {
		if id := strings.TrimSpace(string(raw)); id != "" {
			return id
		}
	}
	entries, _ := os.ReadDir(filepath.Join(stateDir, "runs"))
	var runs []string
	for _, e := range entries {
		if e.IsDir() {
			runs = append(runs, e.Name())
		}
	}
	if len(runs) == 1 {
		return runs[0]
	}
	return ""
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

// printHandback appends handbackLines to an ended text next.
func printHandback(cfg wf.MainConfig, args []string, code int, stdout io.Writer) {
	if code != endedExit || !isTextNext(args) {
		return
	}
	if s := handbackLines(cfg, args); s != "" {
		_, _ = io.WriteString(stdout, s)
	}
}
