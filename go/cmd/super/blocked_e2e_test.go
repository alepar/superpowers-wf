package main

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// blockedCause is what the blocked task worker reports: a refusal only a human
// can clear.
const blockedCause = "BLOCKED_AUTH: network access to proxy.golang.org was refused"

type bdIssue struct {
	ID     string `json:"id"`
	Title  string `json:"title"`
	Status string `json:"status"`
}

func (s *smoke) bdJSON(args ...string) []bdIssue {
	s.t.Helper()
	cmd := exec.Command("bd", append(args, "--json")...)
	cmd.Dir = s.dir
	out, err := cmd.Output()
	if err != nil {
		s.t.Fatalf("bd %v: %v", args, err)
	}
	var rows []bdIssue
	if err := json.Unmarshal(out, &rows); err != nil {
		s.t.Fatalf("bd %v: %v\n%s", args, err, out)
	}
	return rows
}

// reached reports whether the current run's journal records a transition into state.
func (s *smoke) reached(state string) bool {
	for _, r := range s.journal() {
		var d struct{ To string }
		if r.Kind == wf.JournalTransition && json.Unmarshal(r.Data, &d) == nil && d.To == state {
			return true
		}
	}
	return false
}

func (s *smoke) recordsFile(rel string) string {
	s.t.Helper()
	raw, err := os.ReadFile(filepath.Join(s.stateDir, "runs", string(s.run), "records", rel))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(raw)
}

// TestSuperBlockedTaskContinuesSiblingsAndEndsPartial verifies that in the
// collapsed SpawnGraph workflow, when task T2 (Sub) fails --class blocked,
// siblings T1 (Add) and T3 (Mul) still complete and land, the run reaches
// Assess -> Finish -> Done with Partial outcome (not StopHard), and live task
// state never touches Beads.
func TestSuperBlockedTaskContinuesSiblingsAndEndsPartial(t *testing.T) {
	t.Parallel()
	bin := setup(t)
	s := prepare(t, bin)
	first := s.run

	var blocked atomic.Int32
	var recoverBlocked atomic.Int32
	c := newCoordinator(s, "s0", "claude-code")
	c.plan = func(in wf.Instruction) role {
		if strings.HasSuffix(in.State, "TaskWorker") && strings.Trim(s.inputsOf(in.Name)["TASK_ID"], `"`) == "T2" {
			blocked.Add(1)
			return role{blocked: blockedCause}
		}
		if strings.HasSuffix(in.State, "TaskRecover") && strings.Trim(s.inputsOf(in.Name)["TASK_ID"], `"`) == "T2" {
			recoverBlocked.Add(1)
			return role{blocked: blockedCause}
		}
		return role{}
	}
	ctx, cancel := context.WithCancel(context.Background())
	if !c.loop(ctx) {
		cancel()
		s.dumpTail()
		t.Fatal("the blocked run did not reach its end")
	}
	cancel()
	c.wg.Wait()
	s.checkErrs()

	if blocked.Load() != 1 {
		t.Fatalf("blocked T2 attempts = %d, want 1", blocked.Load())
	}
	if recoverBlocked.Load() != 1 {
		t.Fatalf("blocked T2 recover attempts = %d, want 1", recoverBlocked.Load())
	}
	st := s.status()
	if st.Terminal != "Done" || st.Outcome != wf.Partial {
		t.Fatalf("status = %+v, want Terminal=Done Outcome=Partial", st)
	}
	if !s.reached("Finish") || s.reached("StopHard") {
		t.Fatalf("Finish reached=%v StopHard reached=%v, want Finish without StopHard", s.reached("Finish"), s.reached("StopHard"))
	}

	var payload struct {
		Assessment superauto.ReadinessAssessment `json:"assessment"`
	}
	if err := json.Unmarshal([]byte(s.recordsFile(superauto.AssessmentPath)), &payload); err != nil {
		t.Fatalf("read %s: %v", superauto.AssessmentPath, err)
	}
	assess := payload.Assessment
	if assess.Ready || assess.Outcome != wf.Partial {
		t.Errorf("assessment = %+v, want Ready=false Outcome=Partial", assess)
	}
	report := s.recordsFile(superauto.ReportPath)
	if !strings.Contains(report, "TaskGraph failed: T2") {
		t.Errorf("report.md does not mark failed task T2:\n%s", report)
	}
	s.requireStatusSnapshot(first, "")
	if beads := s.bdJSON("list", "--all", "--limit", "0"); len(beads) != 0 {
		t.Errorf("expected live task state outside Beads, found %d beads: %+v", len(beads), beads)
	}
}

func (s *smoke) requireStatusSnapshot(run, predecessor wf.RunID) {
	s.t.Helper()
	var st struct {
		Run          wf.RunID
		Predecessors []struct{ Run wf.RunID }
	}
	raw := s.recordsFile("status.json")
	if err := json.Unmarshal([]byte(raw), &st); err != nil || st.Run != run {
		s.t.Fatalf("status.json of %s is not its snapshot (%v):\n%.400s", run, err, raw)
	}
	if predecessor == "" && len(st.Predecessors) != 0 || predecessor != "" && (len(st.Predecessors) != 1 || st.Predecessors[0].Run != predecessor) {
		s.t.Errorf("status.json of %s carries predecessors %+v, want [%s]", run, st.Predecessors, predecessor)
	}
}
