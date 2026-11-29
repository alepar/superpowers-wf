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
// row it writes carries the successor's run. Provenance comes from the
// engine's {predecessor} argument (reading nothing from the run dir), with a
// legacy journal.jsonl fallback when the argument is omitted.
func TestSweepCollectionIntentIgnoresAPredecessorsRows(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	for _, mode := range []string{"arg", "legacy-jsonl"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			state := t.TempDir()
			runs := filepath.Join(state, "runs")
			pred, succ := filepath.Join(runs, "sa-1", "records"), filepath.Join(runs, "sa-1.2", "records")
			for _, d := range []string{filepath.Join(pred, "sdd", "E-plan"), filepath.Join(succ, "sdd", "E-plan")} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
			}
			row, _ := json.Marshal(map[string]any{"invocationId": "code", "workspace": filepath.Join(pred, "sdd", "E-plan"),
				"reviewPath": filepath.Join(pred, "sdd", "E-plan", "final-review-code.md"), "review": "ready", "required": []string{}, "settled": true})
			if mode == "legacy-jsonl" {
				if err := os.WriteFile(filepath.Join(filepath.Dir(succ), "journal.jsonl"), []byte(`{"Kind":1,"Run":"sa-1.2","Data":{"Predecessor":"sa-1"}}`+"\n"), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			runMD := filepath.Join(succ, "run.md")
			if err := os.WriteFile(runMD, []byte("# run\n\napprovals:\n- review-collection · "+string(row)+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			helper, err := filepath.Abs("../../skills/super-auto/scripts/collection-records.cjs")
			if err != nil {
				t.Fatal(err)
			}
			args := []string{"-e", sweepCollectionIntentScript, runMD, "code", filepath.Join(succ, "sdd", "E-plan"), helper}
			if mode == "arg" {
				args = append(args, "sa-1")
			}
			out, err := exec.Command("node", args...).CombinedOutput()
			if err != nil {
				t.Fatalf("intent beside an inherited settled code row (%s): %v: %s", mode, err, out)
			}
			text, _ := os.ReadFile(runMD)
			if !strings.Contains(string(text), `"run":"sa-1.2"`) {
				t.Errorf("the intent row carries no run (%s):\n%s", mode, text)
			}
		})
	}
}

func TestReportStatusPredecessorFlag(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not on PATH")
	}
	rs, err := filepath.Abs("../../skills/super-auto/scripts/report-status")
	if err != nil {
		t.Fatal(err)
	}
	clean, err := os.ReadFile("../../tests/super-auto/fixtures/report-status/clean.md")
	if err != nil {
		t.Fatal(err)
	}
	state := t.TempDir()
	predWS := filepath.Join(state, "runs", "sa-1", "records", "sdd", "E-plan")
	succDir := filepath.Join(state, "runs", "sa-1.2", "records")
	succWS := filepath.Join(succDir, "sdd", "E-plan")
	if err := os.MkdirAll(succWS, 0o755); err != nil {
		t.Fatal(err)
	}
	review := filepath.Join(succWS, "final-review-code.md")
	if err := os.WriteFile(review, []byte("## Verdict\nready\n## Must-fix\nnone\n## Deferred OK\nnone\n## Untested scope\nnone\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// Inherited settled row from predecessor; no journal.jsonl in the successor dir.
	inherited, _ := json.Marshal(map[string]any{
		"invocationId": "code",
		"workspace":    predWS,
		"reviewPath":   filepath.Join(predWS, "final-review-code.md"),
		"review":       "ready",
		"required":     []string{},
		"settled":      true,
		"complete":     true,
		"gaps":         []string{},
		"files":        []map[string]string{{"path": "final-review-code.md", "sha256": strings.Repeat("a", 64)}},
	})
	runMD := filepath.Join(succDir, "run.md")
	if err := os.WriteFile(runMD, append(clean, []byte("\napprovals:\n- review-collection · "+string(inherited)+"\n")...), 0o644); err != nil {
		t.Fatal(err)
	}

	// Collect with --predecessor sa-1 ignores the predecessor's row and archives under reviews/code@sa-1.2.
	out, err := exec.Command("bash", rs, "--collect", runMD, "--invocation", "code", "--workspace", succWS, "--review", review, "--verdict", "ready", "--predecessor", "sa-1").CombinedOutput()
	if err != nil {
		t.Fatalf("report-status --collect --predecessor sa-1: %v: %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(succDir, "reviews", "code@sa-1.2", "final-review-code.md")); err != nil {
		t.Fatalf("successor archive missing: %v", err)
	}

	// Status with --predecessor sa-1 ignores the predecessor's unarchived row; --predecessor "" flags it.
	out, err = exec.Command("bash", rs, runMD, "--tip", "3f9c2e1", "--predecessor", "sa-1").CombinedOutput()
	if err != nil {
		t.Fatalf("report-status --predecessor sa-1: %v: %s", err, out)
	}
	if strings.Contains(string(out), "review collection gap") {
		t.Errorf("successor status flagged predecessor row:\n%s", out)
	}
	out, err = exec.Command("bash", rs, runMD, "--tip", "3f9c2e1", "--predecessor", "").CombinedOutput()
	if err != nil {
		t.Fatalf("report-status --predecessor empty: %v: %s", err, out)
	}
	if !strings.Contains(string(out), "review collection gap") {
		t.Errorf("non-successor status missed unarchived row:\n%s", out)
	}
}
