package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// relocatable runs the engine's fork preflight over a journal of one
// run_started record (source roots /src/ws and /src/state) and one record of
// kind with data.
func relocatable(t *testing.T, kind wf.JournalKind, data any) error {
	t.Helper()
	raw, err := json.Marshal(data)
	if err != nil {
		t.Fatal(err)
	}
	roots := wf.PathRoots{Workspace: "/src/ws", State: "/src/state"}
	return wf.CheckJournalRelocation([]wf.JournalRecord{
		{Roots: &roots, Seq: 1, Kind: wf.JournalRunStarted, Run: "r", Data: json.RawMessage(`{}`)},
		{Seq: 2, Kind: kind, Run: "r", State: "SweepMeasurementRead", Data: raw},
	}, wf.PathRoots{})
}

// sourceIdentity is a suite identity under the source roots.
func sourceIdentity(rev string) SuiteIdentity {
	return SuiteIdentity{Available: true, Client: SuiteRepository{Root: "/src/ws/.worktrees/super-auto/demo", Revision: rev, Clean: true},
		Engine: SuiteRepository{Clean: true}, ArtifactDirectory: "/src/state/runs/r/records"}
}

// bl-terra2 stopped a fork at SweepMeasurementRead: its output carried the
// measured identities' absolute roots and the receipt's text. The read is
// portable now, and still decides as before.
func TestSweepReadRelocatable(t *testing.T) {
	t.Parallel()
	id := sourceIdentity("c1")
	m := SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Status: "fail", Exit: 1, Tip: "c1"}
	line, _ := json.Marshal(m)
	run := wf.RunResult{Exit: 1, Stdout: "--- FAIL: TestX\n    /src/ws/.worktrees/super-auto/demo/x_test.go:12: boom\n\nsuite-measurement: " + string(line) + "\n"}
	receiptFile, _ := json.Marshal(run)
	identity, _ := json.Marshal(id)
	read := decodeSweepReceipt(shell.Result{Stdout: string(receiptFile)}, shell.Result{Stdout: string(identity)})
	if !read.Usable || read.Measurement.Status != "fail" || !read.Source.Failed() {
		t.Fatalf("a valid red no longer reads as usable: %+v", read)
	}
	read.Record = portableSweepRecord(sweepRepairRecord{Receipts: []wf.RunResult{run}, Measurements: []SuiteMeasurement{m}})
	if err := relocatable(t, wf.JournalAccepted, map[string]any{"Output": read}); err != nil {
		t.Errorf("the sweep read is not relocatable: %v", err)
	}
	if !strings.Contains(read.Receipt.Stdout, "<client root>/x_test.go:12") {
		t.Errorf("the receipt text lost its test location: %q", read.Receipt.Stdout)
	}
	if read.Record.Measurements[0] != read.Measurement {
		t.Errorf("a carried record and a fresh read of one measurement differ:\n%+v\n%+v", read.Record.Measurements[0], read.Measurement)
	}
	// A different checkout is still a different identity.
	if portableIdentity(sourceIdentity("c1")) == portableIdentity(SuiteIdentity{Available: true, Client: SuiteRepository{Root: "/src/ws/other", Revision: "c1", Clean: true}, Engine: SuiteRepository{Clean: true}, ArtifactDirectory: id.ArtifactDirectory}) {
		t.Error("two roots read as one identity")
	}
	// The control: the raw measurement is what the preflight refuses.
	if relocatable(t, wf.JournalAccepted, map[string]any{"Output": map[string]any{"measurement": m}}) == nil {
		t.Error("the preflight accepts raw roots: this test proves nothing")
	}
}

// bl-sonnet/rewind1 stopped a fork at StepBack: roastCodeCapped's value
// embedded the roast report's absolute path. The path is its own argument
// now, which binding keeps typed, and the field reads as before.
func TestRoastCodeCappedFieldPathArgument(t *testing.T) {
	t.Parallel()
	e := setRunFieldPath(wf.KeyOf("k"), "roastCodeCapped", "capped-round-{round} · ", "{reportPath}")
	argv := argvOf(e.(wf.ExternalEffect))
	if len(argv) != 8 || argv[7] != "{reportPath}" || strings.Contains(argv[5], "reportPath") {
		t.Fatalf("the path is not a whole argument: %q", argv)
	}
	dir := t.TempDir()
	runmd := filepath.Join(dir, "run.md")
	if err := os.WriteFile(runmd, []byte("phase: roast-code\nroastCodeCapped: old\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(dir, "demo-roast-pr-3.md")
	if out, err := exec.Command("bash", "-c", runFieldPathScript, "run-field", "roastCodeCapped", "capped-round-3 · ", runmd, report).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	got, _ := os.ReadFile(runmd)
	if want := "phase: roast-code\nroastCodeCapped: capped-round-3 · " + report + "\n"; string(got) != want {
		t.Errorf("run.md:\n%s\nwant:\n%s", got, want)
	}
}

// A run whose SweepMeasurementRead (or SweepPrepare) was journaled before reads
// were portable resumes on the new code: the journaled read is normalised
// before any comparison, so the same raw receipt and identity read as the
// same measurement, and a carried diagnosis's evidence is masked.
func TestSweepReadNormalisesJournaledRead(t *testing.T) {
	t.Parallel()
	id := sourceIdentity("c1")
	m := SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Status: "fail", Exit: 1, Tip: "c1"}
	line, _ := json.Marshal(m)
	run := wf.RunResult{Exit: 1, Stdout: "FAIL\nsuite-measurement: " + string(line) + "\n"}
	receiptFile, _ := json.Marshal(run)
	identity, _ := json.Marshal(id)
	fresh := decodeSweepReceipt(shell.Result{Stdout: string(receiptFile)}, shell.Result{Stdout: string(identity)})
	evidence := NewSuiteEvidence(shell.Result{Stdout: string(receiptFile)}, shell.Result{Stdout: string(identity)})
	diagnosis := topSweepFixOut{
		Tests:  []sweepTest{{ID: "TestX", Status: "fail", Evidence: "/src/ws/.worktrees/super-auto/demo/x_test.go:17: boom"}},
		Groups: []sweepCause{{Key: "g1", Title: "x fails", Description: "see /src/ws/.worktrees/super-auto/demo/x.go", Evidence: []string{"/src/ws/.worktrees/super-auto/demo/x_test.go:17"}}},
	}
	// The read as an older run journaled it: raw throughout.
	raw := sweepSuiteRead{Source: evidence, Measurement: m, Receipt: run, Usable: true,
		Record: sweepRepairRecord{Receipts: []wf.RunResult{run}, Measurements: []SuiteMeasurement{m}, Diagnoses: []topSweepFixOut{diagnosis}}}
	got := portableSweepRead(nil, raw)
	if got.Measurement != fresh.Measurement || got.Record.Measurements[0] != fresh.Measurement {
		t.Errorf("a journaled raw read and a fresh read of one receipt differ:\n%+v\n%+v", got.Measurement, fresh.Measurement)
	}
	if !got.Source.Failed() {
		t.Error("the normalised read lost its valid red")
	}
	if err := relocatable(t, wf.JournalAccepted, map[string]any{"Output": got}); err != nil {
		t.Errorf("a normalised journaled read is not relocatable: %v", err)
	}
	d := got.Record.Diagnoses[0]
	if d.Tests[0].Evidence != "<client root>/x_test.go:17: boom" || d.Groups[0].Evidence[0] != "<client root>/x_test.go:17" || d.Groups[0].Title != "x fails" {
		t.Errorf("diagnosis not masked, or its title changed: %+v", d)
	}
	// The diagnosis as the compute keeps it: masked by the observation's roots.
	if out := maskSweepDiagnosis(diagnosis, rawSuiteRoots(shell.Result{Stdout: string(receiptFile)}, shell.Result{Stdout: string(identity)})...); relocatable(t, wf.JournalAccepted, map[string]any{"Output": out}) != nil {
		t.Errorf("the diagnosis compute's output is not relocatable: %+v", out)
	}
	// Normalising twice changes nothing.
	if again := portableSweepRead(nil, got); again.Measurement != got.Measurement || again.Receipt != got.Receipt {
		t.Error("portableSweepRead is not idempotent")
	}
}

// A cut stream's full-output path (RunResult.Output) on a kept receipt is a
// run-relative reference; one already relative is kept as it is.
func TestRunOutputRefKeepsRelative(t *testing.T) {
	t.Parallel()
	run := wf.RunResult{Output: "results/suite.full"}
	if got := runOutputRef(nil, run); got.Output != "results/suite.full" {
		t.Errorf("a relative reference changed: %q", got.Output)
	}
}
