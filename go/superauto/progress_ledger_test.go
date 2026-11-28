package superauto

import (
	"errors"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// progressLedgerTool is the absolute path of the real writer and reader.
func progressLedgerTool(t *testing.T) string {
	t.Helper()
	p, err := filepath.Abs(filepath.Join("..", "..", "skills", "super-code", "scripts", "progress-ledger.mjs"))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// readProgressLedger reads ledger as the engine's three reads do.
func readProgressLedger(t *testing.T, ledger, format string) progressLedger {
	t.Helper()
	p, err := progressLedgerOf(readFileAsObserved(t, format), readFileAsObserved(t, filepath.Join(filepath.Dir(ledger), progressSidecarName)), readFileAsObserved(t, ledger))
	if err != nil {
		t.Fatal(err)
	}
	return p
}

// readFileAsObserved runs the engine's file read on file.
func readFileAsObserved(t *testing.T, file string) shell.Result {
	t.Helper()
	cmd := exec.Command("bash", "-c", progressFileReadScript, "read", file)
	out, err := cmd.Output()
	r := shell.Result{Stdout: string(out)}
	if ee, ok := err.(*exec.ExitError); ok {
		r.Exit, r.Stderr = ee.ExitCode(), string(ee.Stderr)
	} else if err != nil {
		t.Fatal(err)
	}
	return r
}

// setLegacyProgress answers a world's three progress reads of the bound
// ledger path as a run written before progress records: no marker, no
// records, and view as the view read's result. A dir binds the reads' dir.
func setLegacyProgress(w *wftest.World, ledger string, view shell.Result, dir ...string) {
	root := path.Dir(path.Dir(path.Dir(ledger))) // <records>/sdd/<epic>-plan/progress.md
	read := func(name, file string) wf.Observation[shell.Result] {
		run := shell.Run("bash", "-c", progressFileReadScript, name, file)
		if len(dir) > 0 {
			run = run.In(dir[0])
		}
		return shell.Observe(run)
	}
	missing := shell.Result{Exit: 3}
	wftest.Set(w, read("format", root+"/"+FormatPath), missing)
	wftest.Set(w, read("progress-records", path.Dir(ledger)+"/"+progressSidecarName), missing)
	if view.Stdout == "" && view.Exit == 0 {
		view = missing
	}
	wftest.Set(w, read("progress", ledger), view)
}

// A reader takes the records when the marker says the run keeps them, the
// view when there is no marker, and refuses a marker without records, an
// unknown format, or a record that does not decode: never "no ledger".
func TestProgressLedgerReadDecides(t *testing.T) {
	missing := shell.Result{Exit: 3}
	marked := shell.Result{Stdout: `{"run":1,"progress":1}` + "\n"}
	records := shell.Result{Stdout: `{"v":1,"kind":"task","task":"t1","ordinal":1,"state":"complete"}` + "\n" + `{"v":1,"kind":"merge","task":"t1"}` + "\n"}
	view := shell.Result{Stdout: "Merge: t9 — complete [code-merge]\nTask 2 (t2): BLOCKED [code-state]\n"}

	got, err := progressLedgerOf(marked, records, view)
	if err != nil || !got.Marker || !got.merged()["t1"] || got.merged()["t9"] || !got.ended()["t1"] {
		t.Fatalf("records: %+v %v", got, err)
	}
	got, err = progressLedgerOf(missing, missing, view)
	if err != nil || got.Marker || !got.merged()["t9"] || !got.ended()["t2"] {
		t.Fatalf("legacy view: %+v %v", got, err)
	}
	if got, err = progressLedgerOf(missing, missing, missing); err != nil || len(got.merged()) != 0 {
		t.Fatalf("no ledger yet: %+v %v", got, err)
	}
	if _, err := progressLedgerOf(marked, missing, view); !errors.Is(err, ErrProgressSidecarMissing) {
		t.Fatalf("marker without records: %v, want ErrProgressSidecarMissing", err)
	}
	for name, bad := range map[string][2]shell.Result{
		"unknown format": {{Stdout: `{"progress":2}`}, records},
		"not an object":  {{Stdout: `[]`}, records},
		"bad record":     {marked, {Stdout: `{"v":1,"kind":"task","extra":1}` + "\n"}},
		"bad version":    {marked, {Stdout: `{"v":2,"kind":"merge","task":"t1"}` + "\n"}},
		"failed read":    {marked, {Exit: 1}},
	} {
		if _, err := progressLedgerOf(bad[0], bad[1], view); err == nil || errors.Is(err, ErrProgressSidecarMissing) && name != "missing" {
			t.Errorf("%s: %v, want a refusal", name, err)
		}
	}
}

// The evals' stub skill tree runs the real writer (the binary tests apply
// the snapshot and launch effects): its copy is the real file.
func TestStubProgressLedgerIsTheReal(t *testing.T) {
	dir := filepath.Dir(progressLedgerTool(t))
	for _, name := range []string{"progress-ledger.mjs", "progress-kinds.mjs", "format-marker.mjs"} {
		real, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		stub, err := os.ReadFile(filepath.Join("..", "evals", "testdata", "skills", "super-code", "scripts", name))
		if err != nil {
			t.Fatal(err)
		}
		if string(real) != string(stub) {
			t.Fatalf("go/evals/testdata/skills/super-code/scripts/%s differs from the real writer: copy it", name)
		}
	}
}
