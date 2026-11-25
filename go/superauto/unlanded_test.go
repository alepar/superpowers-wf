package superauto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// landedEvidence is evidence that each key's legacy round-1 fix bead
// ("fix-code-1: <key>") closed and merged.
func landedEvidence(keys ...string) landingEvidence {
	ev := landingEvidence{BeadsOK: true, LedgerOK: true, Merged: map[string]bool{}}
	for i, k := range keys {
		id := fmt.Sprintf("F%d", i+1)
		ev.Beads = append(ev.Beads, bd.Issue{ID: id, Title: "fix-code-1: " + k, Status: bd.Closed})
		ev.Merged[id] = true
	}
	return ev
}

// codeEntry is a code ledger entry confirmed at Seq 1 with fix attempts at
// the given Seqs.
func codeEntry(id, key string, attempts ...int) LedgerEntry {
	e := LedgerEntry{ID: id, Owner: OwnerCode, Status: StatusOpen, Keys: []string{key},
		History: []LedgerEvent{{Seq: 1, Event: EventMerged, Source: "code-roast"}}}
	for _, a := range attempts {
		e.History = append(e.History, LedgerEvent{Seq: a, Event: EventAttempt, Source: "code-roast", Site: "code-roast"})
	}
	return e
}

func fixBead(id, entry string, seq int, s bd.Status) bd.Issue {
	return bd.Issue{ID: id, Title: "fix-code-1: " + id, Status: s, Description: "d\n" + entryLine(entry, seq)}
}

// A legacy item (no ledger entry) is applied only when the bead its round
// filed closed and the progress ledger records it merged; anything less is
// Unlanded (spw-dcs round 2: positive evidence only).
func TestLegacyFixLandsOnlyWithMergeEvidence(t *testing.T) {
	t.Parallel()
	k := "[Nit] b.go:2"
	fb := topFixBeads{Items: []topPunchItem{{Key: k, Title: k}}, DeferredKeys: []string{"[Nit] c.go:3"}}
	closed := bd.Issue{ID: "F1", Title: "fix-code-2: " + k, Status: bd.Closed}
	for _, c := range []struct {
		name    string
		ev      landingEvidence
		applied bool
	}{
		{"closed and merged", landingEvidence{BeadsOK: true, Beads: []bd.Issue{closed}, Merged: map[string]bool{"F1": true}}, true},
		{"closed, never merged (cancelled, left closed)", landingEvidence{BeadsOK: true, Beads: []bd.Issue{closed}, Merged: map[string]bool{}}, false},
		{"merged record, bead reopened", landingEvidence{BeadsOK: true, Beads: []bd.Issue{{ID: "F1", Title: closed.Title, Status: bd.Open}}, Merged: map[string]bool{"F1": true}}, false},
		{"no bead found", landingEvidence{BeadsOK: true, Merged: map[string]bool{"F1": true}}, false},
		{"another round's bead", landingEvidence{BeadsOK: true, Beads: []bd.Issue{{ID: "F1", Title: "fix-code-1: " + k, Status: bd.Closed}}, Merged: map[string]bool{"F1": true}}, false},
		{"tracker unreadable", landingEvidence{Beads: []bd.Issue{closed}, Merged: map[string]bool{"F1": true}}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			d := codeFixSettlement(fb, CodeDrainedOutcome, c.ev, 2)
			if got := slices.Contains(d.Applied, k); got != c.applied || slices.Contains(d.Unlanded, k) == c.applied {
				t.Errorf("record %+v, want applied %t", d, c.applied)
			}
			if !slices.Equal(d.Deferred, fb.DeferredKeys) {
				t.Errorf("deferred %v", d.Deferred)
			}
		})
	}
	if d := codeFixSettlement(fb, CodeStalledOutcome, landingEvidence{}, 2); len(d.Applied)+len(d.Unlanded) != 0 {
		t.Errorf("a launch that did not drain settled %+v", d)
	}
}

// An entry is judged by every bead of its newest attempt, in any listing
// order: one closed-and-merged bead beside an open one is not landed. A newer
// attempt that landed settles it even with an older attempt's bead parked.
// The ledger judges entries the round's items do not list (route-back and
// adopted beads, earlier rounds).
func TestEntryFixLandsOnlyWhenEveryBeadMerged(t *testing.T) {
	t.Parallel()
	k := "[Blocking] a.go:1"
	merged := map[string]bool{"B1": true, "B2": true, "B3": true}
	for _, c := range []struct {
		name    string
		entry   LedgerEntry
		beads   []bd.Issue
		applied bool
	}{
		{"split, closed first", codeEntry("e1e1e1e1e1e1", k, 4), []bd.Issue{fixBead("B1", "e1e1e1e1e1e1", 4, bd.Closed), fixBead("B4", "e1e1e1e1e1e1", 4, bd.Open)}, false},
		{"split, open first", codeEntry("e1e1e1e1e1e1", k, 4), []bd.Issue{fixBead("B4", "e1e1e1e1e1e1", 4, bd.Open), fixBead("B1", "e1e1e1e1e1e1", 4, bd.Closed)}, false},
		{"both merged", codeEntry("e1e1e1e1e1e1", k, 4), []bd.Issue{fixBead("B1", "e1e1e1e1e1e1", 4, bd.Closed), fixBead("B2", "e1e1e1e1e1e1", 4, bd.Closed)}, true},
		{"newer attempt landed, older parked", codeEntry("e1e1e1e1e1e1", k, 4, 6), []bd.Issue{fixBead("B4", "e1e1e1e1e1e1", 4, "deferred"), fixBead("B3", "e1e1e1e1e1e1", 6, bd.Closed)}, true},
		{"newer attempt parked, older landed", codeEntry("e1e1e1e1e1e1", k, 4, 6), []bd.Issue{fixBead("B1", "e1e1e1e1e1e1", 4, bd.Closed), fixBead("B4", "e1e1e1e1e1e1", 6, "deferred")}, false},
		{"closed, not merged", codeEntry("e1e1e1e1e1e1", k, 4), []bd.Issue{fixBead("B5", "e1e1e1e1e1e1", 4, bd.Closed)}, false},
	} {
		t.Run(c.name, func(t *testing.T) {
			ev := landingEvidence{Ledger: Ledger{Entries: []LedgerEntry{c.entry}}, LedgerOK: true, Beads: c.beads, BeadsOK: true, Merged: merged}
			// No round items: the entry is a route-back or an earlier round's.
			d := codeFixSettlement(topFixBeads{}, CodeDrainedOutcome, ev, 2)
			if got := slices.Contains(d.Applied, k); got != c.applied || slices.Contains(d.Unlanded, k) == c.applied {
				t.Errorf("record %+v, want applied %t", d, c.applied)
			}
		})
	}
}

// The r1-terra-confirm case, with the parked bead as bd showed it: the
// re-entry drained after parking r1x-kxp.12, and the third roast was told its
// finding was applied. Unlanded through the ledger entry and, without a
// readable ledger, through the item's own entry line.
func TestParkedTerraFixIsUnlanded(t *testing.T) {
	t.Parallel()
	key := "[Blocking] internal/terminal/dumb.go:77; internal/terminal/dumb.go:76"
	fb := topFixBeads{Items: []topPunchItem{{Key: key, Title: key, Entry: "298b1d0e2bca", Seq: 26}}}
	parked := bd.Issue{ID: "r1x-kxp.12", Title: "fix-code-2: " + key, Status: "deferred",
		Description: "Blocking, always in-scope\nCovers: " + key + "\nentry: 298b1d0e2bca seq: 26"}
	for _, ledgerOK := range []bool{true, false} {
		ev := landingEvidence{Beads: []bd.Issue{parked}, BeadsOK: true, Merged: map[string]bool{"r1x-kxp.13": true}, LedgerOK: ledgerOK}
		if ledgerOK {
			ev.Ledger = Ledger{Entries: []LedgerEntry{codeEntry("298b1d0e2bca", key, 26)}}
		}
		d := codeFixSettlement(fb, CodeDrainedOutcome, ev, 2)
		if len(d.Applied) != 0 || !slices.Equal(d.Unlanded, []string{key}) {
			t.Errorf("ledger read %t: record %+v, want the key unlanded", ledgerOK, d)
		}
	}
}

// An unlanded key is never settled, and the later record wins: a fix that
// lands since takes the key out of Unlanded, one that did not land since takes
// an earlier Applied back out.
func TestUnlandedDispositionStaysOpen(t *testing.T) {
	t.Parallel()
	f := roastFinding("Blocking", "a.go:1")
	k := roastFindingKey(f)
	parked := FindingDisposition{Confirmed: []ReportFinding{f}}.merge(FindingDisposition{Unlanded: []string{k}})
	if parked.settles(k) || len(openConfirmed(nil, parked)) != 1 {
		t.Fatalf("an unlanded finding left the open set: %+v", parked)
	}
	landed := parked.merge(FindingDisposition{Applied: []string{k}})
	if !landed.settles(k) || len(landed.Unlanded) != 0 || len(openConfirmed(nil, landed)) != 0 {
		t.Errorf("a fix that landed later did not settle it: %+v", landed)
	}
	reparked := landed.merge(FindingDisposition{Unlanded: []string{k}})
	if reparked.settles(k) || len(reparked.Applied) != 0 {
		t.Errorf("a later unlanded fix left the key applied: %+v", reparked)
	}
	if again := reparked.merge(FindingDisposition{Confirmed: []ReportFinding{f}}); again.settles(k) {
		t.Errorf("a merge without settlement dropped Unlanded: %+v", again)
	}
}

// The run: round 1's fix bead is parked (or closed unmerged) by a re-entry
// that still drains, so the second code roast starts with the finding
// Unlanded, not applied; with the bead closed and its merge in the progress
// ledger it starts applied.
func TestParkedFixBeadKeepsItsFindingOpen(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name            string
		status          bd.Status
		merged          bool
		applied, unland int
	}{{"parked", "deferred", false, 0, 1}, {"closed, never merged", bd.Closed, false, 0, 1}, {"merged", bd.Closed, true, 1, 0}} {
		t.Run(c.name, func(t *testing.T) {
			r := newTopRun(t)
			if c.merged {
				wftest.Set(r.world, shell.Observe(shell.Run("bash", "-c", receiptReadScript, "progress", "/records/sdd/E1-plan/progress.md")),
					shell.Result{Stdout: "Task 1 (F1): complete [code-state]\nMerge: F1 — complete [code-merge]\n"})
			}
			r.verdictClean(topReport2)
			r.fixRound([]ReportFinding{roastFinding("Blocking", "a.go:1")}, ScopeFilterResult{}, "",
				bd.Issue{ID: "F1", Title: "fix-code-1: [Blocking] a.go:1", Status: c.status})
			steps := append([]wftest.Step{
				designDone(), codeDrained(),
				roastRound(NotConverged, 1, topReport1),
				wftest.SubmitAt("StepBackAgent", stepBackLocal()),
				r.scopeStep(),
				wftest.SubmitAt("fakeCodeRun", drainedCodeResult()),
				roastRound(Converged, 0, topReport2),
			}, reportSteps()...)
			tr := r.run(t, Options{Autonomous: true}, steps...)
			ins := roastInputsSpawned(t, tr)
			if len(ins) != 2 {
				t.Fatalf("%d code roasts, want 2; route %v", len(ins), tr.Route())
			}
			d := ins[1].Disposition
			if len(d.Applied) != c.applied || len(d.Unlanded) != c.unland {
				t.Errorf("second roast's record %+v, want %d applied and %d unlanded", d, c.applied, c.unland)
			}
			// Round 1's ledger rebuild got the (still empty) unlanded file
			// beside the keys file.
			var wrote bool
			for _, e := range wftest.Applied(r.world) {
				wrote = wrote || strings.Contains(fmt.Sprint(e.Key), "unlanded-file")
			}
			if !wrote {
				t.Errorf("no unlanded-keys file written; ops %v", appliedOps(r.world))
			}
		})
	}
}

// The code loop's ledger call (spw-dcs round 2, finding 6): a key absent from
// round 2 is resolved@r2 with no evidence; the unlanded file keeps it open;
// an adopted run with no unlanded file yet takes its parked fix beads' keys
// from parked.json.
func TestCodeLedgerCallKeepsUnlandedOpen(t *testing.T) {
	t.Parallel()
	needBash(t)
	fixtures, err := filepath.Abs("../../tests/super-design/fixtures/findings-ledger/punch-list")
	if err != nil {
		t.Fatal(err)
	}
	script, err := filepath.Abs("../../skills/super-design/scripts/findings-ledger")
	if err != nil {
		t.Fatal(err)
	}
	row := "[Should-fix] src/s.sh:3"
	parked := `[
  {
    "id": "x-1.12",
    "title": "fix-code-1: [Should-fix] src/s.sh:3",
    "kind": "task-blocked",
    "parked": true
  }
]
`
	for _, c := range []struct {
		name, unlanded, parked, want string
	}{
		{"no evidence", "", "", "resolved@r2"},
		{"unlanded file", row + "\n", "", "open (fix not landed)"},
		{"adopted: parked record only", "", parked, "open (fix not landed)"},
		// Review round 2, finding 4: the parked state is decoded and a route-back
		// title is mapped to its entry's keys; a record no longer parked counts
		// for nothing.
		{"adopted: parked route-back bead", "", "[\n  {\n    \"id\": \"x-1.13\",\n    \"title\": \"fix-code-1: [a6] e3e3e3e3e3e3 [Should-fix] src/s.sh:3\",\n    \"kind\": \"task-blocked\",\n    \"parked\": true\n  }\n]\n", "open (fix not landed)"},
		{"adopted: record no longer parked", "", "[\n  {\n    \"id\": \"x-1.12\",\n    \"title\": \"fix-code-1: [Should-fix] src/s.sh:3\",\n    \"kind\": \"task-blocked\",\n    \"parked\": false\n  }\n]\n", "resolved@r2"},
		// Review round 2, finding 3: a key confirmed again keeps its
		// not-landed status, so readiness still sees it.
		{"reconfirmed", row + "\n", "", "open (fix not landed)"},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			unl, pk := filepath.Join(dir, "fix-unlanded-keys.txt"), filepath.Join(dir, "parked.json")
			for p, text := range map[string]string{unl: c.unlanded, pk: c.parked} {
				if text != "" {
					if err := os.WriteFile(p, []byte(text), 0o644); err != nil {
						t.Fatal(err)
					}
				}
			}
			out := filepath.Join(dir, "ledger.md")
			findings := filepath.Join(dir, "findings.json")
			if err := os.WriteFile(findings, []byte(`{"version":2,"entries":[{"id":"e3e3e3e3e3e3","source":"code-roast","owner":"code","status":"open","keys":["[Should-fix] src/s.sh:3"]}]}`), 0o644); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", ledgerCallScript("code"), "ledger", script, out, filepath.Join(dir, "overrides.md"), fixtures, unl, pk, findings)
			reports := "--report 1=r1.md --report 2=r2.md\n"
			if c.name == "reconfirmed" {
				reports = "--report 1=r1.md --report 2=r1.md\n"
			}
			cmd.Stdin = strings.NewReader(reports)
			if b, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("%v\n%s", err, b)
			}
			b, _ := os.ReadFile(out)
			if !strings.Contains(string(b), "- "+row+" · raised r1@3f9c2e1 · "+c.want+" · ") {
				t.Errorf("ledger row is not %q:\n%s", c.want, b)
			}
		})
	}
}

// Review round 2, finding 1: the attempt that counts is the ledger's latest,
// not the newest one with a bead in view. Attempts 4 and 6, a landed bead for
// 4 and none for 6, the round's item naming 6: not landed.
func TestLatestLedgerAttemptGovernsLanding(t *testing.T) {
	t.Parallel()
	k := "[Blocking] a.go:1"
	ev := landingEvidence{Ledger: Ledger{Entries: []LedgerEntry{codeEntry("e1e1e1e1e1e1", k, 4, 6)}}, LedgerOK: true,
		Beads: []bd.Issue{fixBead("B1", "e1e1e1e1e1e1", 4, bd.Closed)}, BeadsOK: true, Merged: map[string]bool{"B1": true}}
	fb := topFixBeads{Items: []topPunchItem{{Key: k, Title: k, Entry: "e1e1e1e1e1e1", Seq: 6}}}
	d := codeFixSettlement(fb, CodeDrainedOutcome, ev, 2)
	if slices.Contains(d.Applied, k) || !slices.Contains(d.Unlanded, k) {
		t.Errorf("record %+v, want the key unlanded (attempt 6 has no landed bead)", d)
	}
}

// Review round 2, finding 2: an entry whose ledger history holds an attempt
// with no bead in view, and no item this round, is Unlanded, so the merge
// takes back an Applied carried from before adoption.
func TestAttemptWithoutBeadRetractsCarriedApplied(t *testing.T) {
	t.Parallel()
	k := "[Should-fix] b.go:2"
	ev := landingEvidence{Ledger: Ledger{Entries: []LedgerEntry{codeEntry("e2e2e2e2e2e2", k, 4)}}, LedgerOK: true,
		BeadsOK: true, Merged: map[string]bool{}}
	carried := FindingDisposition{Confirmed: []ReportFinding{roastFinding("Should-fix", "b.go:2")}, Applied: []string{k}}
	rec := carried.merge(codeFixSettlement(topFixBeads{}, CodeDrainedOutcome, ev, 2))
	if rec.settles(k) {
		t.Errorf("record %+v still settles %s", rec, k)
	}
}
