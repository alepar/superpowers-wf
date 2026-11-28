package superauto

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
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

// The kept h3 run died after a promotion. Full replay now refuses its unsized
// decomposition; its original promotion answer is independently refused by the
// production promotion contract, with the original journal unchanged.
func TestReplayH3RefusesLegacyPromotion(t *testing.T) {
	t.Parallel()
	journal := keptJournal(t, "h3-auto-hermes")
	requireKeptLegacyPromotionRefused(t, journal)
	rep, err := wf.ReplayWith(journal, Definition(), "", wf.ReplayOptions{Observe: observeFirst(recordedGateTreeReads(journal), recordedRunFieldReads(journal), noCarriedRounds), SameKey: true})
	if err != nil {
		t.Fatal(err)
	}
	// The only reads the kept run never made are the carried-rounds reads
	// spw-666 changed: h3 was a first run, so it had none to carry.
	modes := map[string]bool{}
	for _, k := range rep.Injected {
		if strings.Contains(k, `"graph-gate-tree"`) {
			continue // answered from the recorded read of the earlier script
		}
		if strings.Contains(k, `"run-field-read"`) {
			continue // answered from the recorded read of the earlier script (recordedRunFieldReads)
		}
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
	// Replaying from launch reaches the new source transport before the
	// archived decomposition. The original promotion output is checked
	// separately against the current contract.
	if rep.Stop.Kind != "effect" || rep.Stop.State != "WriteRunMD" || rep.Verdict != wf.VerdictInconclusive {
		t.Fatalf("pre-v1 history did not stop at the new source transport:\n%s", rep)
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

// recordedGateTreeReads answers the graph gate's tree read, in today's
// script, with what a kept journal recorded for the same read in the earlier
// script: spw-ccl moved the tree from jq's argv to its stdin, which changed
// the script text but not the read's arguments or its result. A read is
// matched by its arguments after the script (graph-gate-tree, the root, the
// environment facts, and a local promotion's review parent) and its directory.
// Recorded values are handed out in recorded order, so a read whose tree
// changed between visits gets each visit's own tree; past the last, the last.
func recordedGateTreeReads(journal []wf.JournalRecord) func(wf.ObservationDesc) (json.RawMessage, bool) {
	key := func(d wf.ObservationDesc) (string, bool) {
		argv, _ := d.Args["argv"].([]any)
		if d.Adapter != "shell" || len(argv) < 4 || argv[0] != "bash" || argv[3] != "graph-gate-tree" {
			return "", false
		}
		b, err := json.Marshal([]any{argv[3:], d.Args["dir"]})
		return string(b), err == nil
	}
	recorded := map[string][]json.RawMessage{}
	for _, r := range journal {
		var d wf.ObservedData
		if r.Kind != wf.JournalObserved || json.Unmarshal(r.Data, &d) != nil || d.Error != "" || d.Unavailable {
			continue
		}
		if k, ok := key(d.Desc); ok {
			recorded[k] = append(recorded[k], d.Value)
		}
	}
	next := map[string]int{}
	return func(d wf.ObservationDesc) (json.RawMessage, bool) {
		k, ok := key(d)
		if !ok || len(recorded[k]) == 0 {
			return nil, false
		}
		i := min(next[k], len(recorded[k])-1)
		next[k]++
		return recorded[k][i], true
	}
}

// observeFirst answers a read with the first function that answers it.
func observeFirst(fs ...func(wf.ObservationDesc) (json.RawMessage, bool)) func(wf.ObservationDesc) (json.RawMessage, bool) {
	return func(d wf.ObservationDesc) (json.RawMessage, bool) {
		for _, f := range fs {
			if v, ok := f(d); ok {
				return v, true
			}
		}
		return nil, false
	}
}

// The kept h3c run promoted a sweep and later failed at SweepWire. Its old
// independent split/promoted answer is refused by the production promotion
// contract, while full replay stops at the new launch source transport. The journal
// stays unchanged. Check the original SweepWire leaf set separately.
func TestReplayH3cRefusesLegacyPromotion(t *testing.T) {
	t.Parallel()
	journal := keptJournal(t, "h3c-auto-hermes")
	requireKeptLegacyPromotionRefused(t, journal)
	bare, err := wf.Replay(journal, Definition(), "")
	if err != nil {
		t.Fatal(err)
	}
	// The first read the kept run never made is ResumeDiscovery's phase
	// read, which goes through the run record's reader since sw-y7pu 6c
	// (before it, the carried-rounds read).
	if bare.Stop.Kind != "read" || !strings.Contains(bare.Stop.Now, "run-field-read") || bare.Verdict != wf.VerdictInconclusive {
		t.Fatalf("a bare replay should stop, inconclusive, at the run field read:\n%s", bare)
	}

	observe, err := wf.ReplayFixture(filepath.Join("testdata", "replay", "h3c-observe.json"))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := wf.ReplayWith(journal, Definition(), "", wf.ReplayOptions{Observe: observeFirst(recordedGateTreeReads(journal), recordedRunFieldReads(journal), observe), SameKey: true})
	if err != nil {
		t.Fatal(err)
	}
	if rep.Stop.Kind != "effect" || rep.Stop.State != "WriteRunMD" || rep.Verdict != wf.VerdictInconclusive {
		t.Fatalf("pre-v1 history did not stop at the new source transport:\n%s", rep)
	}
	for _, k := range rep.Injected {
		if !strings.Contains(k, `"carried-rounds"`) && !strings.Contains(k, `"graph-gate-tree"`) && !strings.Contains(k, `"run-field-read"`) {
			t.Fatalf("the fixture answered a read other than carried-rounds or the recorded gate tree: %s", k)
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

// The historical decomposition cannot satisfy today's declaration contract.
// Feed the exact accepted PromoReview bytes to the production promotion schema
// and check directly, without rewriting or synthesizing historical answers.
func requireKeptLegacyPromotionRefused(t *testing.T, journal []wf.JournalRecord) {
	t.Helper()
	var original json.RawMessage
	for _, record := range journal {
		if record.Kind != wf.JournalAccepted || record.State != "PromoReview" {
			continue
		}
		var accepted wf.AcceptedData
		if err := json.Unmarshal(record.Data, &accepted); err != nil {
			t.Fatal(err)
		}
		var shape map[string]json.RawMessage
		if err := json.Unmarshal(accepted.Output, &shape); err != nil {
			t.Fatal(err)
		}
		if _, legacy := shape["promoted"]; legacy {
			original = accepted.Output
			break
		}
	}
	if len(original) == 0 {
		t.Fatal("kept journal has no accepted PromoReview output with the legacy promoted field")
	}
	d := wf.New("kept-promotion-output")
	type KeptPromoReview struct{}
	type PromotionApplied struct{}
	a := wf.NewAgent[KeptPromoReview, promoOut](d)
	end := wf.NewTerminal[PromotionApplied](d, wf.Success)
	a.Spec(wf.PromptText("review"), wf.Retry[KeptPromoReview](wf.Const(2), a.To(end, "exhausted")), promotionGateCheck("{epicId}"))
	a.Then(a.To(end, "accepted").With(shell.Effect(wf.KeyOf("legacy-promotion"), shell.Run("bd", "update", "legacy-task", "-t", "epic"))))
	world := newGateWorld()
	h := newHarness(t, d, skillsRootDir(t), world)
	run := h.run(d, map[string]string{"epicId": "root", "workdir": "/work", HostOSParam: "linux", HostArchParam: "amd64", NetworkParam: "available", DevicesParam: ""})
	ins := h.next(run)[0]
	result, err := h.e.Validate(run, ins.Name, wf.Submission{Output: original})
	if err != nil {
		t.Fatal(err)
	}
	if result.Class != wf.Refused || !strings.Contains(strings.Join(result.Refusal, "; "), "undecodable submission: json: unknown field") {
		t.Fatalf("original accepted PromoReview bytes were not refused by current promotion schema: %+v", result)
	}
	next := h.next(run)
	if len(next) != 1 || next[0].Token != ins.Token || next[0].State != ins.State {
		t.Fatalf("legacy promotion changed the offered unit: before %+v, after %+v", ins, next)
	}
	// Also exercise the committing submission API: a schema refusal must
	// not reach the acceptance edge's promotion effect.
	submitted, err := h.e.Submit(run, wf.Submission{Token: ins.Token, Output: original})
	if err != nil {
		t.Fatal(err)
	}
	if submitted.Class != wf.Refused || !strings.Contains(strings.Join(submitted.Refusal, "; "), "undecodable submission: json: unknown field") {
		t.Fatalf("committing original PromoReview bytes did not refuse them: %+v", submitted)
	}
	next = h.next(run)
	if len(next) != 1 || next[0].State != ins.State {
		t.Fatalf("legacy promotion escaped the review state: %+v", next)
	}
	if effects := wftest.Applied(world); len(effects) != 0 {
		t.Fatalf("legacy promotion caused effects: %+v", effects)
	}
}

// recordedRunFieldReads answers a run.md field read (readRunField) the
// current definition makes, which carries the run record's reader (sw-y7pu
// 6c), with the recorded read of the same field by the earlier script: a
// recorded run predates the record, and the legacy reader prints the same
// first line.
func recordedRunFieldReads(journal []wf.JournalRecord) func(wf.ObservationDesc) (json.RawMessage, bool) {
	key := func(d wf.ObservationDesc) (string, bool) {
		argv, _ := d.Args["argv"].([]any)
		if d.Adapter != "shell" || len(argv) < 6 || argv[0] != "bash" || argv[3] != "run-field-read" {
			return "", false
		}
		return fmt.Sprint(argv[5]), true
	}
	recorded := map[string]json.RawMessage{}
	for _, r := range journal {
		var d wf.ObservedData
		if r.Kind != wf.JournalObserved || json.Unmarshal(r.Data, &d) != nil || d.Error != "" || d.Unavailable {
			continue
		}
		if k, ok := key(d.Desc); ok {
			if _, seen := recorded[k]; !seen {
				recorded[k] = d.Value
			}
		}
	}
	return func(d wf.ObservationDesc) (json.RawMessage, bool) {
		k, ok := key(d)
		if !ok {
			return nil, false
		}
		v, ok := recorded[k]
		return v, ok
	}
}
