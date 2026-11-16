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
	brief := filepath.Join(records, "roast-assemble.md")
	outDir := filepath.Join(records, "assembly")
	text := fmt.Sprintf("[OUT_DIR] = %s; [WORKTREE] = %s; [REVIEW_INPUTS] = printf 'missing %%s\\n' '%s/collection.json'; exit 2; [LEDGER] = unused; [ASSEMBLED_SIZE] = false; [REVIEW_INPUTS] = unused; [THRESHOLD] = 100", outDir, workspace, records)
	if err := os.WriteFile(brief, []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
	in := wf.Instruction{Prompt: "Read " + brief + "\nJSON schema:\n\n{\"type\":\"object\"\n}\n\nThen run"}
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
