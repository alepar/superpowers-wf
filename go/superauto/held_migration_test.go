package superauto

import (
	"bufio"
	"compress/gzip"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestEntryAgentSchemaMigrations(t *testing.T) {
	skills := absoluteTestPath(t, "../../skills")
	for _, test := range []struct {
		entry func() *wf.Def
		from  string
	}{
		{SuperCode, "sha256:1032b0080440a74c"},
		{SuperDesign, "sha256:d70684b486f2f9d4"},
		{SuperRoast, "sha256:0566c90882310565"},
		{Definition, "sha256:6ab70c492cd96c0e"},
		{SuperDesign, "sha256:7741d5bb623f0d3a"},
		{SuperCode, "sha256:ceccde68c4b2f2d2"},
	} {
		def := test.entry().Assets(skills)
		t.Run(def.Name(), func(t *testing.T) {
			workspace := t.TempDir()
			started, err := json.Marshal(wf.RunStartedData{Def: def.Name(), Version: 1, Workspace: workspace})
			if err != nil {
				t.Fatal(err)
			}
			run := wf.RunID("schema-migration")
			journal := journalReplay(t, []wf.JournalRecord{{
				Run: run, Seq: 1, Kind: wf.JournalRunStarted, DefHash: test.from, Data: started,
			}})
			engine := wf.NewEngine(journal, wf.NewAdapters(), wf.EngineOptions{
				Defs: []*wf.Def{def}, Workspace: workspace,
				RunDir: func(wf.RunID) string { return workspace },
			}).(*wf.Engine)
			if err := engine.Stop(run, "pause for upgrade"); err != nil {
				t.Fatalf("ordinary run operation on %s: %v", test.from, err)
			}
			unlock, err := journal.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			defer unlock()
			records, err := journal.Records(run)
			if err != nil {
				t.Fatal(err)
			}
			if len(records) < 2 || records[1].Kind != wf.JournalMigrated {
				t.Fatalf("expected migration after run_started: %+v", records)
			}
			var migration wf.MigratedData
			if err := json.Unmarshal(records[1].Data, &migration); err != nil {
				t.Fatal(err)
			}
			if migration.FromHash != test.from || migration.ToHash != def.Hash() || migration.Adopted {
				t.Fatalf("unexpected migration: %+v", migration)
			}
		})
	}
}

// readJournalFixture reads a gzipped journal.jsonl fixture.
func readJournalFixture(t *testing.T, path string) []wf.JournalRecord {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	var recs []wf.JournalRecord
	sc := bufio.NewScanner(gz)
	sc.Buffer(make([]byte, 1<<20), 1<<26)
	for sc.Scan() {
		var r wf.JournalRecord
		if err := json.Unmarshal(sc.Bytes(), &r); err != nil {
			t.Fatal(err)
		}
		recs = append(recs, r)
	}
	if err := sc.Err(); err != nil {
		t.Fatal(err)
	}
	return recs
}

// Two held eval runs recorded on fork a3f49e36 (definition
// sha256:9b6a6ce4b300c27c), each a rewind fork of an earlier run: r21-terra
// rewind4 (forked from snapshot 2026, in Design) and
// r3-sol-reliability-retry1 rewind6 (forked from snapshot 1620, in
// Design/Amend/AmendScopeCandidate). Their journals are copied verbatim
// (sha256 d8f94a7b6c9c1c24..., 735c2bf397959d81...). Without a declared
// migration the current definition refuses them on the scope-grade and roast
// scout seams; with superautoMigrations both carry over by the declared
// migration, not an adoption, as resume --adopt does it (sw-hlkn).
func TestHeldRunsAdoptTheCurrentDefinition(t *testing.T) {
	t.Parallel()
	skills, err := filepath.Abs("../../skills")
	if err != nil {
		t.Fatal(err)
	}
	const to = "sha256:51e4ff47e26e9583"
	for _, tc := range []struct {
		name, fixture, from string
		records             int
		// byShape: the run's states all carry over, so the engine adopts it
		// without a declared migration.
		byShape bool
	}{
		{"r21-terra rewind4 from 2026", "testdata/replay/held-r21-terra-9b6a6ce4.jsonl.gz", "sha256:9b6a6ce4b300c27c", 2027, false},
		{"r3-sol-reliability-retry1 rewind6 from 1620", "testdata/replay/held-r3-sol-9b6a6ce4.jsonl.gz", "sha256:9b6a6ce4b300c27c", 1621, false},
		// rewind8 on fork 86d8932e, kept through 2663 (AmendClaims ->
		// BeadsFiled), its recovery point (sw-cl86).
		{"r3-sol-reliability-retry1 rewind8 through 2663", "testdata/replay/held-r3-sol-a41c045d.jsonl.gz", "sha256:a41c045d022de4bb", 2663, false},
		// rewind9 on fork 930840ff, kept through 2847 (Design ->
		// ScopeGradeDesign), its recovery point (sw-cl86 B).
		{"r3-sol-reliability-retry1 rewind9 through 2847", "testdata/replay/held-r3-sol-rewind9-a41c045d.jsonl.gz", "sha256:a41c045d022de4bb", 2847, false},
		// rewind10 on fork 3b07c826, kept through 3091 (ScopeGraphApply ->
		// ScopeGraphReadBack after the correction's two writes), its
		// recovery point (sw-7f5b).
		{"r3-sol-reliability-retry1 rewind10 through 3091", "testdata/replay/held-r3-sol-rewind10-d1c9f0c5.jsonl.gz", "sha256:d1c9f0c5ef8b8e0b", 3091, true},
		// r21-terra rewind5 on fork eea1b54e, kept through 5482 (FileFixBeads
		// -> ScopeGradeFix), its recovery point (sw-cl86). Held in Code, its
		// states all carry over: it adopts by shape.
		{"r21-terra rewind5 through 5482", "testdata/replay/held-r21-terra-68b83877.jsonl.gz", "sha256:68b838773f3376b2", 5482, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			recs := readJournalFixture(t, tc.fixture)
			if len(recs) != tc.records || recs[len(recs)-1].DefHash != tc.from {
				t.Fatalf("fixture: %d records on %s, want %d on %s", len(recs), recs[len(recs)-1].DefHash, tc.records, tc.from)
			}
			run := recs[0].Run
			opts := func(d *wf.Def) wf.EngineOptions {
				return wf.EngineOptions{Workspace: absoluteTestPath(t, "."), Assets: skills, Defs: []*wf.Def{d}, Adopt: true,
					RunDir: func(wf.RunID) string { return t.TempDir() }}
			}

			// The control: the same definition with no migration declared.
			redesign := buildRedesign(Roast(), true)
			bare := buildDefinition(buildDesign(Roast(), true), buildCodeWithRedesign(true, redesign, true), Roast(), redesign, Finish(), true, true)
			if _, _, err := wf.NewEngine(journalReplay(t, recs), wf.NewAdapters(), opts(bare)).(*wf.Engine).AdoptOnly(run); !tc.byShape && !errors.Is(err, wf.ErrDefChanged) {
				t.Fatalf("without the migration the held run must stay refused: %v", err)
			}

			j := journalReplay(t, recs)
			e := wf.NewEngine(j, wf.NewAdapters(), opts(Definition()))
			adopted, _, err := e.(*wf.Engine).AdoptOnly(run)
			if err != nil || !adopted {
				t.Fatalf("adopt: adopted=%v, %v", adopted, err)
			}
			unlock, err := j.Lock(run)
			if err != nil {
				t.Fatal(err)
			}
			after, err := j.Records(run)
			unlock()
			if err != nil {
				t.Fatal(err)
			}
			if len(after) != len(recs)+1 {
				t.Fatalf("adoption appended %d records, want one migrated record", len(after)-len(recs))
			}
			last := after[len(recs)]
			var m wf.MigratedData
			if err := json.Unmarshal(last.Data, &m); err != nil || last.Kind != wf.JournalMigrated {
				t.Fatalf("last record %v %s: %v", last.Kind, last.Data, err)
			}
			// A declared migration applies even to a run its shapes would carry.
			declared := slices.ContainsFunc(superautoMigrations, func(mg wf.Migration) bool { return mg.FromHash == tc.from })
			if m.FromHash != tc.from || m.ToHash != to || m.Adopted != (tc.byShape && !declared) {
				t.Fatalf("migrated %s -> %s adopted=%v, want the declared %s -> %s", m.FromHash, m.ToHash, m.Adopted, tc.from, to)
			}
			// A second adoption finds the run already on the new definition.
			if again, _, err := wf.NewEngine(j, wf.NewAdapters(), opts(Definition())).(*wf.Engine).AdoptOnly(run); err != nil || again {
				t.Fatalf("adopt after migration: adopted=%v, %v", again, err)
			}
		})
	}
}
