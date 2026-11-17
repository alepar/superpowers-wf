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

// The kept h3 run died after a promotion. Its legacy answer must now be
// refused before any promotion effects, with the original journal unchanged.
func TestReplayH3RefusesLegacyPromotion(t *testing.T) {
	rep, err := wf.ReplayWith(keptJournal(t, "h3-auto-hermes"), Definition(), "", wf.ReplayOptions{Observe: noCarriedRounds, SameKey: true})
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
	for _, k := range rep.Rebound {
		// Typed directory arguments now canonicalize the trailing slash;
		// sweep-reset still removes the same records/sweep-repair.json.
		if !strings.Contains(k, "key-abstractions-apply/") && !strings.HasPrefix(k, "shell.run key=sweep-reset/") {
			t.Fatalf("unexpected rebound effect (only key-abstractions stdin migration and sweep-reset directory normalization are allowed): %s", k)
		}
	}
	if rep.Died != "Design / PromoGated" {
		t.Fatalf("the kept run died at %q, want Design / PromoGated:\n%s", rep.Died, rep)
	}
	if rep.Stop.Kind != "unit" || !strings.HasSuffix(rep.Stop.State, "PromoReview") || !strings.Contains(rep.String(), "undecodable submission: json: unknown field") {
		t.Fatalf("legacy promotion was not refused before effects:\n%s", rep)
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

// The kept h3c run promoted a sweep and later failed at SweepWire. Its old
// independent split/promoted answer is now refused at PromoReview; the recorded
// journal stays unchanged. Check the original SweepWire leaf set separately.
func TestReplayH3cRefusesLegacyPromotion(t *testing.T) {
	journal := keptJournal(t, "h3c-auto-hermes")
	bare, err := wf.Replay(journal, Definition(), "")
	if err != nil {
		t.Fatal(err)
	}
	if bare.Stop.Kind != "read" || !strings.Contains(bare.Stop.Now, "carried-rounds") || bare.Verdict != wf.VerdictInconclusive {
		t.Fatalf("a bare replay should stop, inconclusive, at the carried-rounds read:\n%s", bare)
	}

	observe, err := wf.ReplayFixture(filepath.Join("testdata", "replay", "h3c-observe.json"))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := wf.ReplayWith(journal, Definition(), "", wf.ReplayOptions{Observe: observe, SameKey: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stop.Kind != "unit" || !strings.HasSuffix(rep.Stop.State, "PromoReview") || rep.Verdict != wf.VerdictInconclusive ||
		!strings.Contains(rep.String(), "inconclusive: recorded result refused by undecodable submission: json: unknown field") {
		t.Fatalf("the recorded legacy promotion was not refused at PromoReview:\n%s", rep)
	}
	for _, k := range rep.Injected {
		if !strings.Contains(k, `"carried-rounds"`) {
			t.Fatalf("the fixture answered a read other than carried-rounds: %s", k)
		}
	}

	for _, k := range rep.Rebound {
		// PathTemplate canonicalizes the records-directory trailing slash.
		if !strings.Contains(k, "key-abstractions-apply/") && !strings.Contains(k, "local-abs-apply/") && !strings.HasPrefix(k, "shell.run key=sweep-reset/") {
			t.Fatalf("unexpected rebound effect (only key-abstractions stdin migration and sweep-reset directory normalization are allowed): %s", k)
		}
	}
	if rep.Died != "Design / SweepWire" {
		t.Fatalf("the kept run died at %q, want Design / SweepWire:\n%s", rep.Died, rep)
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
