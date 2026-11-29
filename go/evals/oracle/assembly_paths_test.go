package oracle

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestAssemblerFailureReturnsPortableEvidence(t *testing.T) {
	workspace := t.TempDir()
	records := filepath.Join(t.TempDir(), "state", "runs", "r1", "records")
	if err := os.MkdirAll(records, 0o755); err != nil {
		t.Fatal(err)
	}
	outDir := filepath.Join(records, "assembly")
	in := wf.Instruction{
		Prompt: "Assemble\nJSON schema:\n\n{\"type\":\"object\"\n}\n\nThen run",
		Inputs: map[string]string{
			"OUT_DIR":        outDir,
			"WORKTREE":       workspace,
			"REVIEW_INPUTS":  fmt.Sprintf("printf 'missing %%s\\n' '%s/collection.json'; exit 2", records),
			"ASSEMBLED_SIZE": "false",
			"THRESHOLD":      "100",
		},
	}
	raw, err := (tinycalc{}).assembler(in, Env{Dir: workspace})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), records) || strings.Contains(string(raw), workspace) {
		t.Fatalf("result leaks runtime root: %s", raw)
	}
	var result map[string]any
	if err := json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if _, ok := result["dir"]; ok {
		t.Fatalf("result echoes owned directory: %s", raw)
	}
	if result["exit"] != float64(2) || !strings.Contains(result["cause"].(string), "collection.json") {
		t.Fatalf("lost failure evidence: %s", raw)
	}
}
