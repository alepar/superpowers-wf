package superauto

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// keptJournal loads a kept e2e run's journal from testdata/replay: gzipped
// JSON lines, prompts blanked, the run's skills root written as @SKILLS@ and
// read back as this checkout's own skills.
func keptJournal(t *testing.T, name string) []wf.JournalRecord {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "replay", name+".jsonl.gz"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	skills, err := filepath.Abs("../../skills")
	if err != nil {
		t.Fatal(err)
	}
	var recs []wf.JournalRecord
	lines := bufio.NewScanner(z)
	lines.Buffer(nil, 1<<24)
	for lines.Scan() {
		var r wf.JournalRecord
		if err := json.Unmarshal([]byte(strings.ReplaceAll(lines.Text(), "@SKILLS@", skills)), &r); err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	if err := lines.Err(); err != nil {
		t.Fatal(err)
	}
	return recs
}

// hermes-ds h3 (client 6c59bb20) died when the promotion gate refused the
// tree: PromoGated -> DesignStopped. Replayed on the current definition, the
// same recorded outputs and reads pass the gate (graph gate D1/D2). This is
// the run's own journal, not a reconstruction.
func TestReplayH3PassesThePromotionGate(t *testing.T) {
	rep, err := wf.Replay(keptJournal(t, "h3-auto-hermes"), Definition(), "")
	if err != nil {
		t.Fatal(err)
	}
	if rep.Died != "Design / PromoGated" {
		t.Fatalf("the kept run died at %q, want Design / PromoGated:\n%s", rep.Died, rep)
	}
	if !strings.HasPrefix(rep.Passed, "PromoGated -> ") || strings.Contains(rep.Passed, "DesignStopped") {
		t.Fatalf("the current definition does not pass the point of death:\n%s", rep)
	}
	t.Log(rep)
}
