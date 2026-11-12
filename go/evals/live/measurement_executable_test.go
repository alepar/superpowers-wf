package live_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/superauto"
)

func TestPrepareMeasurementExecutableBinding(t *testing.T) {
	bin, root := setup(t)
	p := prepare(t, bin, root)
	j := wf.FileJournal(p.stateDir)
	unlock, err := j.Lock(wf.RunID(p.run))
	if err != nil {
		t.Fatal(err)
	}
	records, err := j.Records(wf.RunID(p.run))
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	var start wf.RunStartedData
	if err := json.Unmarshal(records[0].Data, &start); err != nil {
		t.Fatal(err)
	}
	if start.Params["measurementExecutable"] != bin {
		t.Fatalf("prepare executable=%q, want %q", start.Params["measurementExecutable"], bin)
	}
	if _, err := os.Stat(filepath.Join(p.dir, ".superpowers/bin/super")); !os.IsNotExist(err) {
		t.Fatalf("unexpected install: %v", err)
	}
	table := oracle.TinyCalc(tinycalc.Expectation)
	if _, err := table.Drive(newPaged(t, p, "measurement"), wf.RunID(p.run), offlineEnv(p)); err != nil {
		t.Fatal(err)
	}
	unlock, err = j.Lock(wf.RunID(p.run))
	if err != nil {
		t.Fatal(err)
	}
	records, err = j.Records(wf.RunID(p.run))
	unlock()
	if err != nil {
		t.Fatal(err)
	}
	// The suite script is the measurer: the sweep's own result carries the
	// measurement line, and no verb of the binary produces one.
	for _, r := range records {
		if r.State != "ReportSweep" || r.Kind != wf.JournalEffectResult {
			continue
		}
		var result wf.EffectResultData
		var output wf.RunResult
		if json.Unmarshal(r.Data, &result) != nil || !result.OK || json.Unmarshal(result.Result, &output) != nil {
			t.Fatalf("suite result: %s", r.Data)
		}
		m, err := superauto.ParseSuiteReceipt(output)
		if err != nil {
			continue // the receipt write on the same edge
		}
		if output.Exit != 0 || m.Status != "pass" || m.Tip == "" {
			t.Fatalf("measurement: %+v exit %d", m, output.Exit)
		}
		return
	}
	t.Fatal("prepare run never printed a suite measurement")
}
