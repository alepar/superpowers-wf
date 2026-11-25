package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
)

// scratchBd is a fresh repository with an initialised bd tracker.
type scratchBd struct {
	t   *testing.T
	dir string
}

func newScratchBd(t *testing.T) *scratchBd {
	t.Helper()
	for _, tool := range []string{"bd", "git", "jq", "bash"} {
		if _, err := exec.LookPath(tool); err != nil {
			t.Skipf("%s not on PATH", tool)
		}
	}
	s := &scratchBd{t: t, dir: t.TempDir()}
	for _, c := range [][]string{{"git", "init", "-q"}, {"bd", "init", "--quiet", "--prefix", "ts"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = s.dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v: %s", c, err, out)
		}
	}
	return s
}

func (s *scratchBd) bd(args ...string) string {
	s.t.Helper()
	cmd := exec.Command("bd", args...)
	cmd.Dir = s.dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		s.t.Fatalf("bd %v: %v: %s", args, err, out)
	}
	return string(out)
}

func (s *scratchBd) create(title string, args ...string) string {
	s.t.Helper()
	var is struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal([]byte(s.bd(append([]string{"create", title, "--json"}, args...)...)), &is); err != nil || is.ID == "" {
		s.t.Fatalf("create %q: %v", title, err)
	}
	return is.ID
}

// field is a bead's field as bd show prints it.
func (s *scratchBd) field(id, f string) string {
	s.t.Helper()
	var v any
	if err := json.Unmarshal([]byte(s.bd("show", id, "--json")), &v); err != nil {
		s.t.Fatal(err)
	}
	if a, ok := v.([]any); ok {
		v = a[0]
	}
	got, _ := v.(map[string]any)[f].(string)
	return got
}

// run runs script in the scratch repository with stdin and args.
func (s *scratchBd) run(script, stdin string, args ...string) (string, error) {
	cmd := exec.Command("bash", append([]string{"-c", script, "script"}, args...)...)
	cmd.Dir = s.dir
	cmd.Stdin = strings.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s *scratchBd) parked(rec string) []ParkedEntry {
	s.t.Helper()
	raw, _ := os.ReadFile(rec)
	es, err := readParked(shell.Result{Stdout: string(raw)})
	if err != nil {
		s.t.Fatal(err)
	}
	return es
}

// Parking defers an open bead under its epic with the cause in its notes and
// records it; a re-run is the same park. A bead that is claimed (under the
// unclaimed guard) or no longer open is left as it is and recorded as not
// parked. Un-parking brings a parked bead back to open with its notes intact.
func TestParkAndUnparkAgainstRealBd(t *testing.T) {
	t.Parallel()
	s := newScratchBd(t)
	rec := filepath.Join(t.TempDir(), "records", ParkedPath)
	epic := s.create("E", "--type", "epic")
	blocked := s.create("blocked task", "--parent", epic)
	claimed := s.create("claimed kept", "--parent", epic)
	closed := s.create("closed", "--parent", epic)
	s.bd("update", claimed, "--assignee", "someone")
	s.bd("close", closed, "--reason", "done")

	for i := range 2 { // the second run is the same park
		out, err := s.run(parkScript, "BLOCKED_CONFLICT: calc.txt", blocked, ParkTaskBlocked, "Blocker", "false", rec, testParkMark)
		if err != nil || !strings.Contains(out, "parked "+blocked) {
			t.Fatalf("park run %d: %v: %s", i, err, out)
		}
	}
	if st := s.field(blocked, "status"); st != "deferred" {
		t.Errorf("parked bead status %q, want deferred", st)
	}
	if p := s.field(blocked, "parent"); p != epic && p != "" {
		t.Errorf("parked bead left its epic: parent %q", p)
	}
	if n := s.field(blocked, "notes"); strings.Count(n, "parked (task-blocked): BLOCKED_CONFLICT: calc.txt") != 1 {
		t.Errorf("notes %q, want the cause once", n)
	}

	if out, err := s.run(parkScript, "size repair failed", claimed, ParkKeptUnbriefed, "ScopeSizeRepair", "true", rec, testParkMark); err != nil || !strings.Contains(out, "not parked") {
		t.Fatalf("claimed park: %v: %s", err, out)
	}
	if out, err := s.run(parkScript, "late", closed, ParkTaskStranded, "Blocker", "false", rec, testParkMark); err != nil || !strings.Contains(out, "not parked") {
		t.Fatalf("closed park: %v: %s", err, out)
	}
	if st := s.field(claimed, "status"); st != "open" {
		t.Errorf("a claimed bead was parked: %q", st)
	}

	es := s.parked(rec)
	byID := map[string]ParkedEntry{}
	for _, e := range es {
		byID[e.ID] = e
	}
	if len(es) != 3 || !byID[blocked].Parked || byID[blocked].Title != "blocked task" || byID[blocked].Step != "Blocker" || byID[blocked].Prior != "open" {
		t.Fatalf("parked.json: %+v", es)
	}
	if byID[claimed].Parked || !strings.Contains(byID[claimed].NotParked, "open/0/someone") || byID[closed].Parked {
		t.Errorf("guarded parks recorded as parked: %+v", es)
	}
	lines := parkedLines(es)
	if len(lines) != 3 || !strings.HasPrefix(lines[0], "Parked: 1 ") || lines[1] != "epic left open: 1 tasks parked" || lines[2] != "parked "+blocked+" blocked task (task-blocked): BLOCKED_CONFLICT: calc.txt" {
		t.Errorf("report lines %q", lines)
	}

	for i := range 2 { // the second run is the same un-park
		if out, err := s.run(unparkScript, "the person gave direction", blocked, rec, testParkMark); err != nil || !strings.Contains(out, "unparked "+blocked) {
			t.Fatalf("unpark run %d: %v: %s", i, err, out)
		}
	}
	if st := s.field(blocked, "status"); st != "open" {
		t.Errorf("unparked bead status %q, want open", st)
	}
	if n := s.field(blocked, "notes"); !strings.Contains(n, "parked (task-blocked): BLOCKED_CONFLICT") || !strings.Contains(n, "unparked: the person gave direction") {
		t.Errorf("unparked notes %q, want the parking cause kept", n)
	}
	if es := s.parked(rec); parkedLines(es) != nil {
		t.Errorf("an unparked bead is still reported: %+v", es)
	}
	if out, err := s.run(unparkScript, "again", closed, rec, testParkMark); err == nil {
		t.Errorf("un-parking a closed bead succeeded: %s", out)
	}
}

// readParked treats an absent record as no entries and a failed read as an
// error.
func TestReadParked(t *testing.T) {
	t.Parallel()
	if es, err := readParked(shell.Result{}); err != nil || es != nil {
		t.Errorf("empty: %v %v", es, err)
	}
	if _, err := readParked(shell.Result{Exit: 1, Stderr: "boom"}); err == nil {
		t.Error("a failed read is no error")
	}
	if _, err := readParked(shell.Result{Stdout: "{"}); err == nil {
		t.Error("garbled parked.json is no error")
	}
}

const testParkMark = "sp:parked:r1"

// A bead a person deferred between planning and the write is not this run's
// park: parked.json says not parked, and the run never un-parks it. A path
// that is not a regular file is a read failure, not "nothing parked".
func TestParkNeedsTheRunMarker(t *testing.T) {
	t.Parallel()
	s := newScratchBd(t)
	rec := filepath.Join(t.TempDir(), "records", ParkedPath)
	epic := s.create("E", "--type", "epic")
	human := s.create("human postponed", "--parent", epic)
	s.bd("update", human, "--status", "deferred", "--append-notes", "human postponed it")
	if out, err := s.run(parkScript, "stranded", human, ParkTaskStranded, "ParkTasks", "true", rec, testParkMark); err != nil || !strings.Contains(out, "not parked") {
		t.Fatalf("a person's deferral counted as a park: %v: %s", err, out)
	}
	if es := s.parked(rec); len(es) != 1 || es[0].Parked {
		t.Errorf("parked.json: %+v", es)
	}
	if out, err := s.run(unparkScript, "direction", human, rec, testParkMark); err == nil {
		t.Errorf("un-parked a person's deferral: %s", out)
	}
	if st := s.field(human, "status"); st != "deferred" {
		t.Errorf("status %q", st)
	}

	dir := filepath.Join(t.TempDir(), ParkedPath)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", "-c", parkedReadScript, "parked-read", dir).CombinedOutput()
	if err == nil {
		t.Errorf("a directory read as parked.json: %s", out)
	}
	out, err = exec.Command("bash", "-c", parkedReadScript, "parked-read", filepath.Join(t.TempDir(), "absent.json")).CombinedOutput()
	if err != nil || len(out) != 0 {
		t.Errorf("an absent parked.json: %v %q", err, out)
	}
}

// epicCloseCheck allows the forced close only when every child not closed is
// a kept finding this run parked and deferred now, against real bd.
func TestEpicCloseCheckAgainstRealBd(t *testing.T) {
	t.Parallel()
	s := newScratchBd(t)
	rec := filepath.Join(t.TempDir(), "records", ParkedPath)
	epic := s.create("E", "--type", "epic")
	done := s.create("done task", "--parent", epic)
	kept := s.create("kept finding", "--parent", epic)
	s.bd("close", done, "--reason", "landed")
	check := func() bool {
		t.Helper()
		out, err := s.run(epicCloseScript, "", epic)
		if err != nil {
			t.Fatalf("epic-close read: %v: %s", err, out)
		}
		ok, err := epicCloseCheck(shell.Result{Stdout: string(out)}, s.parked(rec))
		if err != nil {
			t.Fatal(err)
		}
		return ok
	}
	if check() {
		t.Error("an open unparked child allowed the close")
	}
	if out, err := s.run(parkScript, "unsized", kept, ParkKeptUnsized, "ScopeSizeRepair", "true", rec, testParkMark); err != nil || !strings.Contains(out, "parked "+kept) {
		t.Fatalf("park: %v %s", err, out)
	}
	if !check() {
		t.Error("only a parked kept finding left: the close should be allowed")
	}
	task := s.create("parked task", "--parent", epic)
	if out, err := s.run(parkScript, "stranded", task, ParkTaskStranded, "ParkTasks", "true", rec, testParkMark); err != nil || !strings.Contains(out, "parked "+task) {
		t.Fatalf("park task: %v %s", err, out)
	}
	if check() {
		t.Error("a parked work task allowed the close")
	}
	s.bd("close", task, "--reason", "done after all")
	s.bd("update", kept, "--status", "open")
	if check() {
		t.Error("a kept finding open again (live status) allowed the close")
	}
	s.bd("close", kept, "--reason", "fixed")
	if check() {
		t.Error("an epic with no open children allowed the forced close")
	}
	s.bd("close", epic, "--reason", "done")
	if check() {
		t.Error("a closed epic allowed the close")
	}
	if _, err := epicCloseCheck(shell.Result{Exit: 1, Stderr: "boom"}, nil); err == nil {
		t.Error("a failed read is not an error")
	}
}
