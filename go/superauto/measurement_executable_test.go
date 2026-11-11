package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Missing CLI derivation previously sent direct external drivers to a
// nonexistent workspace installation. Inspect the actual RunStarted params.
func TestMeasurementExecutableBinding(t *testing.T) {
	ws := gitRepo(t, "main")
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range []string{EntrySuperAuto, EntrySuperCode} {
		key := "goal=measure"
		if entry == EntrySuperCode {
			key = "epic=measure"
		}
		params, code, stderr := derive(t, ws, entry, key, "suite-command=true")
		if code != 0 {
			t.Fatalf("%s: %d %s", entry, code, stderr)
		}
		if got := params["measurementExecutable"]; got != exe || !filepath.IsAbs(got) {
			t.Errorf("%s executable=%q, want current executable %q", entry, got, exe)
		}
	}
}

// Every report producer, including diagnosis revalidation after a red suite,
// must bind the same explicit embedding param in the integration worktree.
func TestMeasurementExecutableRepairBinding(t *testing.T) {
	r := newTopRun(t)
	r.params["measurementExecutable"] = "/external driver/super"
	repairWorld(t, r, "fail", "pass")
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), codeDrained())
	seen := map[string]bool{}
	for _, record := range tr.Journal() {
		if record.Kind != wf.JournalEffectIntent || (record.State != "SweepMeasurement" && record.State != "SweepRepairRevalidate") {
			continue
		}
		var intent wf.EffectIntentData
		if err := json.Unmarshal(record.Data, &intent); err != nil {
			t.Fatal(err)
		}
		argv, ok := intent.Effect.Args["argv"].([]any)
		if !ok || len(argv) != 3 || argv[0] != "/external driver/super" || argv[1] != "__suite-measurement" || argv[2] != "docs/superpowers/runs/demo" || intent.Effect.Args["dir"] != topWT {
			t.Fatalf("repair binding: %s", record.Data)
		}
		seen[record.State] = true
	}
	if !seen["SweepMeasurement"] || !seen["SweepRepairRevalidate"] {
		t.Fatalf("missing repair producers: %v route=%v", seen, tr.Route())
	}
}

// The executable is runtime data: changing its location must not alter the
// definition or turn one slug into two runs. Resume must retain the first path.
func TestMeasurementExecutableDefinitionIdentity(t *testing.T) {
	for _, makeDef := range []func() *wf.Def{Definition, SuperCode} {
		first, second := makeDef(), makeDef()
		if first.Hash() != second.Hash() {
			t.Fatal("unstable definition hash")
		}
		j := wf.MemJournal()
		e := wf.NewEngine(j, wf.NewAdapters(), wf.EngineOptions{Defs: []*wf.Def{first}})
		params := map[string]string{"slug": "measure", "measurementExecutable": "/external one/super"}
		id, err := e.Run(first, params, nil)
		if err != nil {
			t.Fatal(err)
		}
		params["measurementExecutable"] = "/external two/super"
		resumed := wf.NewEngine(j, wf.NewAdapters(), wf.EngineOptions{Defs: []*wf.Def{second}})
		got, err := resumed.Run(second, params, nil)
		if err != nil || got != id {
			t.Fatalf("resume=%s err=%v, original=%s", got, err, id)
		}
		unlock, err := j.Lock(id)
		if err != nil {
			t.Fatal(err)
		}
		records, err := j.Records(id)
		unlock()
		if err != nil {
			t.Fatal(err)
		}
		if !strings.Contains(string(records[0].Data), "/external one/super") || strings.Contains(string(records[0].Data), "/external two/super") {
			t.Fatalf("resume overwrote executable: %s", records[0].Data)
		}
		// A concrete workspace path here would bypass the persisted binding.
		if strings.Contains(first.Render(), "{workspace}/.superpowers/bin/super") {
			t.Fatal("measurement still assumes workspace installation")
		}
	}
}
