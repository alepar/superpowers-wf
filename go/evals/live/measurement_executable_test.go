package live_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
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
	for _, r := range records {
		if r.State != "SweepMeasurement" || r.Kind != wf.JournalEffectResult {
			continue
		}
		var result wf.EffectResultData
		var output wf.RunResult
		if json.Unmarshal(r.Data, &result) != nil || !result.OK || json.Unmarshal(result.Result, &output) != nil || output.Exit != 0 {
			t.Fatalf("measurement: %s", r.Data)
		}
		return
	}
	t.Fatal("prepare run never executed measurement bridge")
}
