package superauto

import (
	"encoding/base64"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func testIdentity(revision string) SuiteIdentity {
	return SuiteIdentity{Available: true, Client: SuiteRepository{Root: "/client", Revision: revision, Clean: true}, ArtifactDirectory: "/records"}
}

func receiptOf(t *testing.T, stdout string) shell.Result {
	t.Helper()
	b, err := json.Marshal(wf.RunResult{Stdout: stdout})
	if err != nil {
		t.Fatal(err)
	}
	return shell.Result{Stdout: string(b)}
}

func identityResult(t *testing.T, i SuiteIdentity) shell.Result {
	t.Helper()
	b, err := json.Marshal(i)
	if err != nil {
		t.Fatal(err)
	}
	return shell.Result{Stdout: string(b)}
}

func measurementLine(t *testing.T, m SuiteMeasurement) string {
	t.Helper()
	b, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	return suiteMeasurementPrefix + string(b) + "\n"
}

// The measurement JSON carries durationMs and tip, and ParseSuiteReceipt returns
// them from the receipt's stdout: the last measurement line wins, whatever the
// suite printed before it.
func TestParseSuiteReceiptReadsDurationAndTip(t *testing.T) {
	t.Parallel()
	id := testIdentity("abc")
	want := SuiteMeasurement{Before: id, After: id, Command: "go test ./...", Exit: 0, Status: "pass", DurationMs: 91234, Tip: "abc"}
	stale := want
	stale.Tip, stale.DurationMs = "old", 1
	out := "ok  pkg 1.2s\n" + measurementLine(t, stale) + "more output\r\n" + strings.TrimSuffix(measurementLine(t, want), "\n") + "\r\n"
	got, err := ParseSuiteReceipt(wf.RunResult{Exit: 0, Stdout: out})
	if err != nil || got != want {
		t.Fatalf("parsed %+v (%v), want %+v", got, err, want)
	}
	if got.DurationMs != 91234 || got.Tip != "abc" {
		t.Errorf("durationMs %d tip %q lost", got.DurationMs, got.Tip)
	}
	for name, stdout := range map[string]string{"no line": "ok\n", "empty": "", "malformed": suiteMeasurementPrefix + "{not json\n", "wrong type": suiteMeasurementPrefix + `{"exit":"x"}` + "\n"} {
		if m, err := ParseSuiteReceipt(wf.RunResult{Stdout: stdout}); err == nil {
			t.Errorf("%s parsed as %+v", name, m)
		}
	}
}

func TestSuiteEvidence(t *testing.T) {
	t.Parallel()
	id := testIdentity("abc")
	pass := SuiteMeasurement{Before: id, After: id, Command: "t", Status: "pass", Tip: "abc"}
	moved := pass
	moved.After = testIdentity("def")
	dirty := pass
	dirty.Before.Client.Clean, dirty.After.Client.Clean = false, false
	fail := pass
	fail.Status, fail.Exit = "fail", 1
	timeout := pass
	timeout.Status, timeout.Exit = "unavailable", 124
	timedOutFail := pass
	timedOutFail.Status, timedOutFail.Exit = "fail", 124
	failZero := pass
	failZero.Status = "fail"
	for _, tc := range []struct {
		name            string
		m               SuiteMeasurement
		current         SuiteIdentity
		green, failed   bool
		receiptExit     int
		corruptIdentity bool
	}{
		{"pass at the current identity", pass, id, true, false, 0, false},
		{"pass, tree moved on", pass, testIdentity("def"), false, false, 0, false},
		{"pass, engine moved", pass, func() SuiteIdentity { i := id; i.Engine.Revision = "e2"; return i }(), false, false, 0, false},
		{"invalid: identity moved during the run", moved, testIdentity("def"), false, false, 0, false},
		{"dirty tree", dirty, dirty.After, false, false, 0, false},
		{"fail at the current identity", fail, id, false, true, 1, false},
		{"fail, tree moved on", fail, testIdentity("def"), false, false, 1, false},
		{"unavailable", timeout, id, false, false, 124, false},
		{"fail with a timeout exit", timedOutFail, id, false, false, 124, false},
		{"fail with exit zero", failZero, id, false, false, 0, false},
		{"unreadable current identity", pass, id, false, false, 0, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			current := identityResult(t, tc.current)
			if tc.corruptIdentity {
				current = shell.Result{Stdout: "not json"}
			}
			e := NewSuiteEvidence(receiptOf(t, "out\n"+measurementLine(t, tc.m)), current)
			if e.Green() != tc.green || e.Failed() != tc.failed || e.Usable() != (tc.green || tc.failed) {
				t.Errorf("green=%v failed=%v usable=%v, want green=%v failed=%v: %+v", e.Green(), e.Failed(), e.Usable(), tc.green, tc.failed, e)
			}
		})
	}
	for name, receipt := range map[string]shell.Result{
		"missing receipt": {Exit: 1},
		"garbage":         {Stdout: "nope"},
		"no measurement":  receiptOf(t, "just output\n"),
	} {
		e := NewSuiteEvidence(receipt, identityResult(t, id))
		if e.Error == "" || e.Green() || e.Usable() {
			t.Errorf("%s: %+v, want an error and never green", name, e)
		}
	}
}

// The receipt write is atomic, creates the records root, and keeps the result
// byte for byte, braces and all.
func TestSuiteReceiptTransport(t *testing.T) {
	t.Parallel()
	isolate(t)
	path := filepath.Join(t.TempDir(), "records", "suite-receipt.json")
	literal := `{"Exit":1,"Stdout":"FAIL literal {not_a_workflow_binding}","Stderr":"diagnostic"}`
	cmd := exec.Command("bash", "-c", suiteReceiptScript, "suite-receipt", path)
	cmd.Stdin = strings.NewReader(base64.StdEncoding.EncodeToString([]byte(literal)))
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("receipt transport: %v: %s", err, out)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if string(raw) != literal {
		t.Fatalf("receipt data changed: %s", raw)
	}
	run, err := ParseSuiteReceiptFile(string(raw))
	if err != nil || run.Exit != 1 || !strings.Contains(run.Stdout, "{not_a_workflow_binding}") {
		t.Fatalf("receipt file parsed as %+v (%v)", run, err)
	}
}

// The effect a site attaches writes the result it was handed to the receipt.
func TestPersistSuiteReceiptCarriesTheResult(t *testing.T) {
	t.Parallel()
	run := wf.RunResult{Exit: 3, Stdout: "x\n" + suiteMeasurementPrefix + "{}\n"}
	e := persistSuiteReceipt(run)
	raw, _ := json.Marshal(e)
	text := string(raw)
	for _, want := range []string{"suite-receipt", "{records}/suite-receipt.json", base64.StdEncoding.EncodeToString(mustJSON(t, run))} {
		if !strings.Contains(text, want) {
			t.Errorf("effect %s lacks %q", text, want)
		}
	}
	other, _ := json.Marshal(persistSuiteReceipt(wf.RunResult{Exit: 4}))
	if string(other) == text {
		t.Error("two different results share one effect: a keyed replay would drop the later write")
	}
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}
