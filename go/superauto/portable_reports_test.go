package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestLedgerResolvesRelativeReportsAtUse(t *testing.T) {
	t.Parallel()
	records := t.TempDir()
	script := filepath.Join(t.TempDir(), "capture")
	if err := os.WriteFile(script, []byte("#!/bin/bash\nprintf '%s\\n' \"$@\"\n"), 0700); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", ledgerCallScript("design"), "ledger", script, filepath.Join(records, "ledger"), filepath.Join(records, "overrides"), records)
	cmd.Dir = t.TempDir()
	cmd.Stdin = strings.NewReader("--report 1=demo-roast-design-1.md --report 2=demo-roast-design-2.md\n")
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("ledger: %v\n%s", err, out)
	}
	for _, pair := range []string{"1=demo-roast-design-1.md", "2=demo-roast-design-2.md"} {
		round, name, _ := strings.Cut(pair, "=")
		if !strings.Contains(string(out), round+"="+filepath.Join(records, name)+"\n") {
			t.Fatalf("report not resolved against current records: %s", out)
		}
	}
}
