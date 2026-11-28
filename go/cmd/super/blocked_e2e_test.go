package main

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// blockedCause is what the blocked implementer reports: a refusal only a
// human can clear.
const blockedCause = "BLOCKED_AUTH: network access to proxy.golang.org was refused"

// bdIssue is the part of a `bd ... --json` row the blocked-run checks read.
type bdIssue struct {
	ID           string    `json:"id"`
	Title        string    `json:"title"`
	Description  string    `json:"description"`
	Status       string    `json:"status"`
	Labels       []string  `json:"labels"`
	Dependencies []bdIssue `json:"dependencies"`
	// Metadata is raw: bd prints a dependency's metadata as a JSON string.
	Metadata json.RawMessage `json:"metadata"`
}

// spRecord is the bead's sp_data record, from metadata bd printed as an
// object or as a JSON string.
func (b bdIssue) spRecord() (r struct{ Kind, Task, Cause string }) {
	raw := b.Metadata
	var s string
	if json.Unmarshal(raw, &s) == nil {
		raw = json.RawMessage(s)
	}
	var md struct {
		SPData json.RawMessage `json:"sp_data"`
	}
	_ = json.Unmarshal(raw, &md)
	_ = json.Unmarshal(md.SPData, &r)
	return r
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

// beadByTitle is the tracker's row titled title.
func (s *smoke) beadByTitle(title string) bdIssue {
	s.t.Helper()
	for _, r := range s.bdJSON("list", "--all", "--limit", "0") {
		if r.Title == title {
			return s.bdJSON("show", r.ID)[0]
		}
	}
	s.t.Fatalf("no bead titled %q", title)
	return bdIssue{}
}

// taskTitle reads the explicit brief output carried by an Implement unit.
func (s *smoke) taskTitle(in wf.Instruction) string {
	s.t.Helper()
	var brief struct{ Title string }
	if err := json.Unmarshal([]byte(s.inputsOf(in.Name)["TaskBrief"]), &brief); err != nil {
		s.t.Fatalf("task brief for %s: %v", in.Name, err)
	}
	return brief.Title
}

// implemented is the titles of the tasks whose Implement unit was handed out
// in the current run, in hand-out order.
func (s *smoke) implemented() []string {
	var out []string
	for _, r := range s.journal() {
		var d wf.HandedOutData
		if r.Kind == wf.JournalHandedOut && json.Unmarshal(r.Data, &d) == nil && strings.HasSuffix(r.State, "Implement") {
			out = append(out, s.taskTitle(wf.Instruction{Name: d.Name}))
		}
	}
	return out
}

// reached reports whether the current run's journal records a transition into
// state.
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

// section is the body of a report.md section, up to the next heading.
func section(report, heading string) string {
	_, rest, ok := strings.Cut(report, "## "+heading+"\n")
	if !ok {
		return ""
	}
	if i := strings.Index(rest, "\n## "); i >= 0 {
		rest = rest[:i]
	}
	return rest
}

// The end-to-end hand-back (escalation-and-recovery A, B, C; deferred tests 1
// and 4), on the production binary over the tinycalc fixture:
//
//  1. An autonomous run in which the Sub task's implementer fails `--class
//     blocked` on every attempt: Add and Mul merge, Sub is held (its blocker
//     bead filed by the Blocker state, edged, carrying the cause verbatim).
//     The integration sweep depends on it, so Sub is not parked at once: it
//     goes back to the fix loop for its re-fix rounds (spw-x5r), each with
//     the cause as a comment, and blocks again; then it parks as
//     task-redesign with the sweep stranded behind it, and the run still
//     reaches Finish with a terminal and Sub in Needs your decision beside
//     the resume line.
//  2. A human closes the blocker; `super run` with the same arguments starts a
//     successor from code. It implements only Sub and the sweep that waited on
//     it (never Add or Mul again), merges Sub and reaches Finish, and its
//     run.md names the predecessor.
func TestSuperBlockedTaskHandsBackThenSuccessorMergesIt(t *testing.T) {
	t.Parallel()
	bin := setup(t)
	s := prepare(t, bin)
	first := s.run

	var blocked atomic.Int32
	c := newCoordinator(s, "s0", "claude-code")
	c.table.Answers["super-code/task/Triage"] = func(wf.Instruction, oracle.Env) (json.RawMessage, error) {
		return json.RawMessage(`{"verdict":"ESCALATE"}`), nil
	}
	c.plan = func(in wf.Instruction) role {
		if in.State == "super-code/task/Implement" && s.taskTitle(in) == "Sub with tests" {
			blocked.Add(1)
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
	if n := blocked.Load(); n != 1+superauto.RefixRoundCap {
		t.Fatalf("the Sub implementer was handed out %d times, want once and once per re-fix round (%d)", n, 1+superauto.RefixRoundCap)
	}

	// 1. The hand-back.
	st := s.status()
	if st.Terminal == "" {
		t.Errorf("the blocked run ended with no terminal: %+v", st)
	}
	// Add and Mul landed, so the round that leaves Sub blocked is partial: the
	// run parks Sub (and the sweep stranded behind it) and carries on to
	// Finish instead of exiting Code blocked (fix-loop-depth §7).
	if !s.reached("ParkTasks") || s.reached("CodeBlocked") || !s.reached("Finish") {
		t.Errorf("ParkTasks reached %v, CodeBlocked %v, Finish %v: want the rest parked, Code drained and the run at Finish", s.reached("ParkTasks"), s.reached("CodeBlocked"), s.reached("Finish"))
	}
	t.Logf("first run %s: terminal %s", first, st.Terminal)
	add, sub, mul := s.beadByTitle("Add with tests"), s.beadByTitle("Sub with tests"), s.beadByTitle("Mul with tests")
	commentsCmd := exec.Command("bd", "comments", sub.ID, "--json")
	commentsCmd.Dir = s.dir
	if out, err := commentsCmd.CombinedOutput(); err != nil {
		t.Errorf("bd comments %s: %v\n%s", sub.ID, err, out)
	} else if comments := string(out); !strings.Contains(comments, "refix 1") || !strings.Contains(comments, blockedCause) {
		t.Errorf("Sub's comments do not carry its re-fix with the blocker's cause:\n%s", comments)
	}
	if add.Status != "closed" || mul.Status != "closed" || sub.Status != "deferred" {
		t.Errorf("statuses Add %s, Sub %s, Mul %s: want the siblings merged and Sub parked (deferred)", add.Status, sub.Status, mul.Status)
	}
	var blocker bdIssue
	for _, d := range sub.Dependencies {
		if d.Title == "blocker: "+sub.ID && d.Status != "closed" {
			blocker = d
		}
	}
	if blocker.ID == "" || !slices.Contains(blocker.Labels, "blocker") || blocker.Status == "closed" {
		t.Fatalf("Sub's dependencies %+v: want an open blocker bead edged to it", sub.Dependencies)
	}
	cause := "task " + sub.ID + ": stage Implement blocked: " + blockedCause
	if !strings.Contains(blocker.Description, cause) {
		t.Errorf("blocker description does not carry the cause verbatim:\n%s", blocker.Description)
	}
	// The bound record: whose blocker it is and the cause, as the run reads it.
	if shown := s.bdJSON("show", blocker.ID); len(shown) != 1 || shown[0].spRecord().Kind != "blocker" ||
		shown[0].spRecord().Task != sub.ID || !strings.HasPrefix(shown[0].spRecord().Cause, cause) {
		t.Errorf("blocker record %+v: want kind blocker, task %s and the cause bound", shown, sub.ID)
	}
	filed := 0
	for _, r := range s.bdJSON("list", "--all", "--limit", "0", "-l", "blocker") {
		if strings.Contains(r.Title, sub.ID) {
			filed++
		}
	}
	// Each re-fix retires the blocker it closed, so each block files its own
	// bead with its own cause: one per attempt, the last one open.
	if filed != 1+superauto.RefixRoundCap {
		t.Errorf("%d blocker beads name %s, want one per attempt (%d): the Blocker state owns them", filed, sub.ID, 1+superauto.RefixRoundCap)
	}
	s.requireStatusSnapshot(first, "")
	decision := section(s.recordsFile(superauto.ReportPath), "Needs your decision")
	if !strings.Contains(decision, "parked "+sub.ID) {
		t.Errorf("Needs your decision does not list the parked task:\n%s", decision)
	}

	// 2. The human clears the cause and brings the parked work back; the
	// successor takes it.
	s.sh(s.dir, "bd", "close", blocker.ID, "--reason", "network granted")
	var parked []superauto.ParkedEntry
	if err := json.Unmarshal([]byte(s.recordsFile(superauto.ParkedPath)), &parked); err != nil {
		t.Fatalf("parked.json: %v", err)
	}
	for _, p := range parked {
		if p.Parked {
			s.sh(s.dir, "bd", "update", p.ID, "--status", "open")
		}
	}
	var stdout, stderr bytes.Buffer
	cmd := exec.Command(s.bin, s.runArgs...)
	cmd.Dir, cmd.Stdout, cmd.Stderr = s.dir, &stdout, &stderr
	if err := cmd.Run(); err != nil {
		t.Fatalf("super run (successor): %v\n%s%s", err, stdout.String(), stderr.String())
	}
	second := wf.RunID(strings.TrimSpace(stdout.String()))
	if second == first || second == "" {
		t.Fatalf("super run on the ended run printed %q, want a successor id", second)
	}
	if want := "; continuing as " + string(second) + " from code\n"; !strings.Contains(stderr.String(), "previous run "+string(first)+" ended: ") || !strings.Contains(stderr.String(), want) {
		t.Errorf("successor notice %q, want one naming %s and ending %q", stderr.String(), first, want)
	}
	s.run = second
	s.finish("s1", "claude-code")
	if st := s.status(); st.Terminal == "" || !s.reached("Finish") {
		t.Errorf("the successor ended at %q (Finish reached %v), want Finish and a terminal", st.Terminal, s.reached("Finish"))
	}
	if got := s.implemented(); slices.Contains(got, "Add with tests") || slices.Contains(got, "Mul with tests") || !slices.Contains(got, "Sub with tests") {
		t.Errorf("the successor implemented %q: want Sub (and the sweep it unblocked), never Add or Mul", got)
	}
	if st := s.beadByTitle("Sub with tests").Status; st != "closed" {
		t.Errorf("Sub is %s after the successor, want closed (merged)", st)
	}
	if runMD := s.recordsFile(superauto.RunMDPath); !strings.Contains(runMD, "predecessor: "+string(first)) {
		t.Errorf("the successor's run.md does not name its predecessor %s:\n%s", first, runMD)
	}
	s.requireStatusSnapshot(second, first)
}

// requireStatusSnapshot checks the report's status snapshot of run (the
// current s.run) through the binary: status.json is this run's own `wf status
// --json`, its predecessor's document rides under Predecessors (none for a
// first run), and the report's review-contexts gate is not unavailable
// (sw-2ku items 101, 102: the snapshot passed the run id positionally and
// every report's snapshot failed).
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
	if gates := section(s.recordsFile(superauto.ReportPath), "Gates"); strings.Contains(gates, "snapshot not readable") {
		s.t.Errorf("the report of %s says its status snapshot is unavailable:\n%s", run, gates)
	}
}
