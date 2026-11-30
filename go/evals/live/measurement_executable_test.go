package live_test

import (
	"encoding/json"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestPrepareMeasurementExecutableBinding(t *testing.T) {
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	t.Parallel()
	// The shared plain run: prepare journaled its executable, installed nothing,
	// and one coordinator drove it to the end.
	r := sharedPlainRun(t)
	p, bin, start := r.p, r.bin, r.start
	if start.Params["measurementExecutable"] != bin {
		t.Fatalf("prepare executable=%q, want %q", start.Params["measurementExecutable"], bin)
	}
	if !r.prepped {
		t.Fatal("unexpected install: prepare left a workspace binary")
	}
	if r.err != nil {
		t.Fatal(r.err)
	}
	records, err := wf.ReadJournal(p.stateDir, wf.RunID(p.run))
	if err != nil {
		t.Fatal(err)
	}
	// VerifySuite ran cleanly via shell effect.
	for _, r := range records {
		if r.State != "VerifySuite" || r.Kind != wf.JournalEffectResult {
			continue
		}
		var result wf.EffectResultData
		var output wf.RunResult
		if json.Unmarshal(r.Data, &result) != nil || !result.OK || json.Unmarshal(result.Result, &output) != nil {
			t.Fatalf("suite result: %s", r.Data)
		}
		if output.Exit != 0 {
			t.Fatalf("VerifySuite exit %d (stdout=%s stderr=%s)", output.Exit, output.Stdout, output.Stderr)
		}
		return
	}
	t.Fatal("prepare run never completed VerifySuite")
}
