package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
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
	// Both entries run the binary for status snapshots; suite measurement itself
	// is produced by the suite script.
	for _, entry := range []string{EntrySuperAuto, EntrySuperCode} {
		key := "goal=measure"
		if entry == EntrySuperCode {
			key = "epic=e1"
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

// The one producer that runs the super binary, the status snapshot, binds the
// explicit embedding param in the integration worktree. (The suite measurement
// is printed by the suite script itself: no verb of the binary produces it.)
func TestMeasurementExecutableRepairBinding(t *testing.T) {
	r := newTopRun(t)
	r.params["measurementExecutable"] = "/external driver/super"
	repairWorld(t, r, "fail", "pass")
	tr := sweepRun(t, r, nil, wftest.SubmitAt("SweepFix", repairDiagnosis(false)), codeDrained())
	seen := false
	for _, record := range tr.Journal() {
		if record.Kind != wf.JournalEffectIntent || record.State != "ReportStatusSnapshot" {
			continue
		}
		var intent wf.EffectIntentData
		if err := json.Unmarshal(record.Data, &intent); err != nil {
			t.Fatal(err)
		}
		argv, ok := intent.Effect.Args["argv"].([]any)
		if !ok || len(argv) < 5 || !reflect.DeepEqual(argv[4], map[string]any{"$wf.pathParam": measurementExecutableParam}) || intent.Effect.Args["dir"] != topWT {
			t.Fatalf("snapshot binding: %s", record.Data)
		}
		seen = true
	}
	if !seen {
		t.Fatalf("status snapshot never ran: %v", tr.Route())
	}
	applied := false
	for _, effect := range wftest.Applied(r.world) {
		argv, ok := effect.Args["argv"].([]any)
		if !ok || len(argv) < 5 || argv[3] != "status-snapshot" {
			continue
		}
		if argv[4] != "/external driver/super" {
			t.Fatalf("applied executable = %v", argv[4])
		}
		applied = true
	}
	if !applied {
		t.Fatal("status snapshot never reached adapter")
	}
}

// The executable is runtime data: changing its location must not alter the
// definition or turn one slug into two runs. Resume must retain the first path.
func TestMeasurementExecutableDefinitionIdentity(t *testing.T) {
	for _, makeDef := range []func() *wf.Def{Definition} {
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

// A shipped executable inside the workspace must be durable-relative so a
// snapshot fork can resolve it against its own workspace.
func TestOwnedMeasurementExecutableStoredRelative(t *testing.T) {
	for _, entry := range []string{EntrySuperAuto, EntrySuperCode} {
		t.Run(entry, func(t *testing.T) {
			ws := gitRepo(t, "main")
			name := "goal=measure"
			if entry == EntrySuperCode {
				name = "epic=e1"
			}
			exe := filepath.Join(ws, ".superpowers", "bin", "super")
			params, code, stderr := derive(t, ws, entry, name, "suite-command=true", "measurementExecutable="+exe)
			if code != 0 {
				t.Fatalf("derive: %d %s", code, stderr)
			}
			if got := params[measurementExecutableParam]; got != ".superpowers/bin/super" {
				t.Fatalf("owned executable persisted as %q, want workspace-relative path", got)
			}
		})
	}
}
