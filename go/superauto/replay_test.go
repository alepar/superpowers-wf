package superauto

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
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

// hermes-ds rung 3c (client e23b745d) died at SweepWire after 2h13m: the
// root PromoReview had promoted the integration sweep, its one-child copy
// was demoted and closed, and SweepWire blocked the sweep on that closed
// descendant, which bd refused; the default blocked route ended the design.
// Replayed on the current definition, SweepWire wires only the open task
// beads (graph-gate E1) and the design goes past it.
//
// The current definition refuses that run earlier, on its recorded answer:
// promoting the sweep is refused at PromoReview (E1), so the replay stops
// there with no recorded answer to follow. The second replay turns only the
// structural rule off, so the run's own answers carry it to SweepWire.
func TestReplayH3cPassesSweepWire(t *testing.T) {
	journal := keptJournal(t, "h3c-auto-hermes")
	rep, err := wf.ReplayWith(journal, Definition(), "", wf.ReplayOptions{Observe: noCarriedRounds})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stop.Kind != "unit" || !strings.HasSuffix(rep.Stop.State, "PromoReview") {
		t.Fatalf("the recorded promotion of the sweep was not refused at PromoReview:\n%s", rep)
	}

	gateStructuralRule = false
	t.Cleanup(func() { gateStructuralRule = true })
	rep, err = wf.ReplayWith(journal, Definition(), "", wf.ReplayOptions{Observe: noCarriedRounds})
	if err != nil {
		t.Fatal(err)
	}
	t.Log(rep)
	if rep.Died != "Design / SweepWire" {
		t.Fatalf("the kept run died at %q, want Design / SweepWire:\n%s", rep.Died, rep)
	}
	// The recorded run applied its sweep edges up to the refused one. The
	// current definition's edges differ from there, so the replay stops at
	// the first edge the run never applied, at SweepWire, not on the refusal.
	if rep.Stop.Kind != "effect" || !strings.HasSuffix(rep.Stop.State, "SweepWire") || strings.Contains(rep.Stop.Now, "h3c-ju3.13.1") {
		t.Fatalf("the replay did not get past the refused edge:\n%s", rep)
	}

	// The tree SweepWire read in the kept run: the current leaf set leaves
	// out the sweep's closed copy (and every closed bead).
	var tree []bd.Issue
	for _, r := range journal {
		if r.Kind != wf.JournalObserved || r.State != "SweepWire" {
			continue
		}
		var d struct {
			Desc  wf.ObservationDesc
			Value json.RawMessage
		}
		if json.Unmarshal(r.Data, &d) == nil && d.Desc.Adapter == "bd" && d.Desc.Op == "list" {
			tree = nil
			if err := json.Unmarshal(d.Value, &tree); err != nil {
				t.Fatal(err)
			}
		}
	}
	if len(tree) == 0 {
		t.Fatal("no bd list read at SweepWire in the kept journal")
	}
	i := slices.IndexFunc(tree, func(is bd.Issue) bool { return is.ID == "h3c-ju3.13.1" })
	if i < 0 || tree[i].Status != bd.Closed || tree[i].Parent != "h3c-ju3.13" {
		t.Fatalf("the kept tree lacks the sweep's closed copy: %+v", tree)
	}
	for _, is := range sweepLeaves(tree) {
		if is.Status == bd.Closed || is.ID == "h3c-ju3.13" || is.Parent == "h3c-ju3.13" {
			t.Errorf("leaf %s (%s, parent %s) should not block the sweep", is.ID, is.Status, is.Parent)
		}
	}
}
