package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Collect review round 2: SweepRepairIntent reads the run's collection
// history scoped to the run, so a successor's inherited settled "code" row
// (its predecessor's) does not stop the successor's intent, and the intent
// row it writes carries the successor's run.
func TestSweepCollectionIntentIgnoresAPredecessorsRows(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	runs := t.TempDir()
	pred, succ := filepath.Join(runs, "sa-1", "records"), filepath.Join(runs, "sa-1.2", "records")
	for _, d := range []string{filepath.Join(pred, "sdd", "E-plan"), filepath.Join(succ, "sdd", "E-plan")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	row, _ := json.Marshal(map[string]any{"invocationId": "code", "workspace": filepath.Join(pred, "sdd", "E-plan"),
		"reviewPath": filepath.Join(pred, "sdd", "E-plan", "final-review-code.md"), "review": "ready", "required": []string{}, "settled": true})
	// The engine's provenance: the run_started record opening the journal.
	if err := os.WriteFile(filepath.Join(filepath.Dir(succ), "journal.jsonl"), []byte(`{"Kind":1,"Run":"sa-1.2","Data":{"Predecessor":"sa-1"}}`+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runMD := filepath.Join(succ, "run.md")
	if err := os.WriteFile(runMD, []byte("# run\n\napprovals:\n- review-collection · "+string(row)+"\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	helper, err := filepath.Abs("../../skills/super-auto/scripts/collection-records.cjs")
	if err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("node", "-e", sweepCollectionIntentScript, runMD, "code", filepath.Join(succ, "sdd", "E-plan"), helper).CombinedOutput()
	if err != nil {
		t.Fatalf("intent beside an inherited settled code row: %v: %s", err, out)
	}
	text, _ := os.ReadFile(runMD)
	if !strings.Contains(string(text), `"run":"sa-1.2"`) {
		t.Errorf("the intent row carries no run:\n%s", text)
	}
}
