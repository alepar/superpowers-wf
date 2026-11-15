package superauto

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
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
	rep, err := wf.ReplayWith(keptJournal(t, "h3-auto-hermes"), Definition(), "", wf.ReplayOptions{Observe: noCarriedRounds})
	if err != nil {
		t.Fatal(err)
	}
	// The only reads the kept run never made are the carried-rounds reads
	// spw-666 changed: h3 was a first run, so it had none to carry.
	modes := map[string]bool{}
	for _, k := range rep.Injected {
		if !strings.Contains(k, `"carried-rounds"`) {
			t.Fatalf("an injected read other than carried-rounds: %s\n%s", k, rep)
		}
		for _, m := range []string{"pr", "design"} {
			if strings.Contains(k, `,"`+m+`"]`) {
				modes[m] = true
			}
		}
	}
	if !modes["pr"] || !modes["design"] {
		t.Fatalf("injected %q, want both the pr and the design carried-rounds reads", rep.Injected)
	}
	if rep.Died != "Design / PromoGated" {
		t.Fatalf("the kept run died at %q, want Design / PromoGated:\n%s", rep.Died, rep)
	}
	if !strings.HasPrefix(rep.Passed, "PromoGated -> ") || strings.Contains(rep.Passed, "DesignStopped") {
		t.Fatalf("the current definition does not pass the point of death:\n%s", rep)
	}
	t.Log(rep)
}

// noCarriedRounds answers the carried-rounds reads (code and design, by roast
// mode) of a run that had no predecessor: no rounds carried. A kept journal
// recorded the read as its definition then made it; a later change to that
// read (spw-666's mode argument) leaves it unrecorded, and this answer is the
// one the run would have got.
func noCarriedRounds(d wf.ObservationDesc) (json.RawMessage, bool) {
	argv, _ := d.Args["argv"].([]any)
	if d.Adapter != "shell" || len(argv) < 4 || argv[0] != "bash" || argv[3] != "carried-rounds" {
		return nil, false
	}
	raw, err := json.Marshal(shell.Result{})
	return raw, err == nil
}
