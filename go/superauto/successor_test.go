package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The successor entry is the last completed phase boundary the predecessor's
// run.md facts show (escalation-and-recovery C1). A drained Code enters at the
// report only when the code roast ended resolved; any other roastCodeExit
// re-enters Code, which drains into the final review (FinalRev) and runs the
// roast again. The label names the state the entry starts at: the finish
// entry starts at the report sweep, so it is "report".
func TestSuccessorEntry(t *testing.T) {
	for _, c := range []struct {
		phase                    Phase
		epic, stalled, roastExit string
		want                     topResume
		wantPhaseLabel           string
	}{
		{PhaseDesign, "", "", "", resumeDesign, "design"},
		{PhaseRoastDesign, "", "", "", resumeRoastDesign, "design"},
		{PhaseRoastDesign, "E1", "", "", resumeRoastDesign, "design"},
		{PhaseCode, "", "", "", resumeUnrecorded, ""},
		{PhaseCode, "E1", "", "", resumeCode, "code"},
		{PhaseCode, "E1", "false", "", resumeCode, "code"},
		{PhaseRoastCode, "E1", "false", "", resumeCode, "code"},
		{PhaseFixLoop, "E1", "false", "", resumeCode, "code"},
		{PhaseReport, "E1", "true", "", resumeCode, "code"},
		{PhaseDone, "E1", "true", "", resumeCode, "code"},
		{PhaseDone, "E1", "", "", resumeCode, "code"},
		{PhaseReport, "E1", "false", "", resumeFinish, "report"},
		{PhaseFinish, "E1", "false", "", resumeFinish, "report"},
		{PhaseDone, "E1", "false", "", resumeFinish, "report"},
		{PhaseDone, "E1", "false", "converged", resumeFinish, "report"},
		{PhaseDone, "E1", "false", "capped", resumeFinish, "report"},
		{PhaseDone, "E1", "false", "thrash", resumeFinish, "report"},
		{PhaseDone, "E1", "false", "operator-skipped (out of budget", resumeFinish, "report"},
		{PhaseDone, "E1", "false", "no-in-scope", resumeFinish, "report"},
		{PhaseDone, "E1", "false", "degraded", resumeCode, "code"},
		{PhaseDone, "E1", "false", "degraded-keys", resumeCode, "code"},
		{PhaseReport, "E1", "false", "degraded (report result unavailable)", resumeCode, "code"},
		{PhaseFinish, "E1", "false", "unavailable (assemble-args exit 2", resumeCode, "code"},
		{PhaseDone, "E1", "false", "collection-gap", resumeCode, "code"},
		{PhaseDone, "E1", "false", "redesign-unfiled", resumeCode, "code"},
	} {
		got := successorEntry(c.phase, c.epic, c.stalled, c.roastExit)
		if got != c.want || entryPhase(got) != c.wantPhaseLabel {
			t.Errorf("successorEntry(%s, %q, %q, %q) = %s (%q), want %s (%q)", c.phase, c.epic, c.stalled, c.roastExit, got, entryPhase(got), c.want, c.wantPhaseLabel)
		}
	}
}

// predecessorRunMD is a run.md as a run that ended at done with one held task
// leaves it: Code ended blocked, the report and the finish ran.
const predecessorRunMD = `# super-auto run — demo

flags: planOneShot=f skipPlanRoast=f skipCodeRoast=f autonomous=t
phase: done
epic: E1
codeMechanism: ordinary-subagents
runTag: demo-20261113T000000

idea: demo
branch: super-auto/demo
base: main
codeBuckets:
  completed: E1.1, E1.2
  escalated: E1.3
  pendingRetry:
  parked:
  stalled: true
  review: ready
  sweep: green
roastCodeExit: converged
`

// SuccessorPhase names the entry for the `continuing as` line from the run.md
// the successor carries, by entry.
func TestSuccessorPhase(t *testing.T) {
	drained := strings.Replace(predecessorRunMD, "  stalled: true", "  stalled: false", 1)
	degraded := strings.Replace(drained, "roastCodeExit: converged", "roastCodeExit: degraded", 1)
	design := strings.Replace(strings.Replace(predecessorRunMD, "phase: done", "phase: roast-design", 1), "epic: E1\n", "", 1)
	for _, c := range []struct {
		entry, runMD, want string
	}{
		{EntrySuperAuto, predecessorRunMD, "code"},
		{EntrySuperAuto, drained, "report"},
		{EntrySuperAuto, degraded, "code"},
		{EntrySuperAuto, design, "design"},
		{EntrySuperAuto, "", ""},
		{EntrySuperAuto, strings.Replace(predecessorRunMD, "epic: E1\n", "", 1), ""},
		{EntrySuperCode, "", "code"},
		{EntrySuperDesign, "", "design"},
		{EntrySuperRoast, predecessorRunMD, ""},
	} {
		if got := SuccessorPhase(c.entry, c.runMD); got != c.want {
			t.Errorf("SuccessorPhase(%s) = %q, want %q", c.entry, got, c.want)
		}
	}
}

// runMDFacts reads what ResumeDiscovery's three line reads print.
func TestRunMDFactsMatchTheLineReads(t *testing.T) {
	needBash(t)
	path := filepath.Join(t.TempDir(), "run.md")
	for _, text := range []string{predecessorRunMD, strings.Replace(predecessorRunMD, "  stalled: true\n", "", 1), "phase: code\n",
		strings.Replace(predecessorRunMD, "roastCodeExit: converged", "roastCodeExit: unavailable (assemble-args: exit 2)", 1)} {
		if err := os.WriteFile(path, []byte(text), 0o644); err != nil {
			t.Fatal(err)
		}
		run := func(script string, args ...string) string {
			out, err := exec.Command("bash", append([]string{"-c", script, "read"}, append([]string{path}, args...)...)...).Output()
			if err != nil {
				t.Fatalf("%s: %v", script, err)
			}
			return strings.TrimSpace(string(out))
		}
		phase, epic, stalled, roastExit := runMDFacts(text)
		if want := run(runFieldReadScript, "phase"); phase != want {
			t.Errorf("phase %q, the line read prints %q", phase, want)
		}
		if want := run(runFieldReadScript, "epic"); epic != want {
			t.Errorf("epic %q, the line read prints %q", epic, want)
		}
		if want := run(codeStalledReadScript); stalled != want {
			t.Errorf("stalled %q, the line read prints %q", stalled, want)
		}
		if want := run(runFieldReadScript, "roastCodeExit"); roastExit != want {
			t.Errorf("roastCodeExit %q, the line read prints %q", roastExit, want)
		}
	}
}

// A successor's run.md gets `predecessor: <id>`, the run before it on the
// engine's chain, only when that run's directory is there.
func TestRunPredecessorLine(t *testing.T) {
	needBash(t)
	write := func(t *testing.T, runs []string, run string) (string, string) {
		t.Helper()
		state := t.TempDir()
		for _, r := range runs {
			if err := os.MkdirAll(filepath.Join(state, "runs", r, "records"), 0o755); err != nil {
				t.Fatal(err)
			}
		}
		path := filepath.Join(state, "runs", run, "records", RunMDPath)
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(predecessorRunMD), 0o644); err != nil {
			t.Fatal(err)
		}
		if out, err := exec.Command("bash", "-c", runPredecessorScript, "run-predecessor", path, run).CombinedOutput(); err != nil {
			t.Fatalf("predecessor script: %v\n%s", err, out)
		}
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(raw), readField(string(raw), "predecessor")
	}
	for _, c := range []struct {
		name string
		runs []string
		run  string
		want string
	}{
		{"first successor", []string{"superauto-abc"}, "superauto-abc.2", "superauto-abc"},
		{"third in the chain", []string{"superauto-abc", "superauto-abc.2"}, "superauto-abc.3", "superauto-abc.2"},
		{"a fresh run", nil, "superauto-abc", ""},
		{"an explicit id shaped like a chain member", nil, "mine.2", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			text, got := write(t, c.runs, c.run)
			if got != c.want {
				t.Errorf("predecessor %q, want %q\n%s", got, c.want, text)
			}
			if c.want != "" && !strings.Contains(text, "phase: done\n") {
				t.Errorf("the predecessor write lost run.md's other lines:\n%s", text)
			}
		})
	}
}

// readField is the value of the first `field: ` line of text.
func readField(text, field string) string {
	for _, line := range strings.Split(text, "\n") {
		if v, ok := strings.CutPrefix(line, field+": "); ok {
			return v
		}
	}
	return ""
}

// The converged test's exhausted edge (the report result unavailable) writes a
// qualified degraded, which report-status shows with its cause, and which a
// successor reads as an unresolved roast.
func TestUnavailableReportResultWritesQualifiedDegraded(t *testing.T) {
	needBash(t)
	const exit = "degraded (report result unavailable)"
	var effects string
	for _, e := range topState(t, "ConvergedTest").Edges {
		if e.Fallback == "exhausted" {
			effects = strings.Join(e.Effects, " ")
		}
	}
	if !strings.Contains(effects, exit) {
		t.Fatalf("ConvergedTest's exhausted edge writes %q, want roastCodeExit %q", effects, exit)
	}
	path := filepath.Join(t.TempDir(), "run.md")
	if err := os.WriteFile(path, []byte("flags: planOneShot=f skipPlanRoast=f skipCodeRoast=f autonomous=t\nphase: report\nroastCodeExit: "+exit+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _ := exec.Command("bash", filepath.Join(realRoot(t), "super-auto", "scripts", "report-status"), path).CombinedOutput()
	if !strings.Contains(string(out), "qualifier: code roast: "+exit+"\n") {
		t.Errorf("report-status does not qualify %q:\n%s", exit, out)
	}
	if roastResolved(exit) {
		t.Errorf("%q reads as a resolved roast", exit)
	}
}
