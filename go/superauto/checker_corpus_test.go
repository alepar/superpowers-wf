package superauto

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type checkerCorpusSource struct {
	Name, Journal, Entry, SHA256 string
	Count                        int
	AfterSeq                     int64
	Provenance                   []struct {
		File, Actor, Unit, Evidence string
		Seq                         int64
	}
	Excluded []struct {
		File, State, Run, Reason string
		Seq                      int64
	}
}

// Separate directories preserve source identity: several kept runs deliberately
// reuse a run ID, so their (run, sequence) filenames collide in a shared corpus.
func checkerCorpora(t *testing.T) map[string][]wf.CorpusEntry {
	t.Helper()
	root := filepath.Join("testdata", "checker")
	raw, err := os.ReadFile(filepath.Join(root, "sources.json"))
	if err != nil {
		t.Fatal(err)
	}
	var sources []checkerCorpusSource
	if err := json.Unmarshal(raw, &sources); err != nil {
		t.Fatal(err)
	}
	byEntry := map[string][]wf.CorpusEntry{}
	for _, source := range sources {
		entries, err := wf.LoadCorpus(filepath.Join(root, source.Name))
		if err != nil {
			t.Fatal(err)
		}
		if len(entries) != source.Count || source.Count == 0 || len(source.SHA256) != 64 || source.Journal == "" {
			t.Fatalf("incomplete corpus %s: got %d entries, manifest %+v", source.Name, len(entries), source)
		}
		for _, excluded := range source.Excluded {
			if excluded.Reason != "retired state" || excluded.State == "" || excluded.Run == "" || excluded.Seq <= 0 || filepath.Base(excluded.File) != excluded.File {
				t.Fatalf("incomplete exclusion in %s: %+v", source.Name, excluded)
			}
			if _, err := os.Stat(filepath.Join(root, source.Name, excluded.File)); !os.IsNotExist(err) {
				t.Fatalf("excluded recording %s still present or unreadable: %v", excluded.File, err)
			}
		}
		for _, entry := range entries {
			if entry.Run == "" || entry.Seq <= source.AfterSeq {
				t.Fatalf("corpus %s lost provenance: %+v", source.Name, entry)
			}
		}
		seen := map[string]bool{}
		for _, actor := range source.Provenance {
			if actor.Actor != "coordinator-self" || actor.Unit == "" || actor.Evidence == "" || filepath.Base(actor.File) != actor.File || !strings.HasSuffix(actor.File, ".json") || seen[actor.File] {
				t.Fatalf("invalid or duplicate corpus provenance in %s: %+v", source.Name, actor)
			}
			seen[actor.File] = true
			raw, err := os.ReadFile(filepath.Join(root, source.Name, actor.File))
			if err != nil {
				t.Fatal(err)
			}
			var entry wf.CorpusEntry
			if err := json.Unmarshal(raw, &entry); err != nil {
				t.Fatal(err)
			}
			if entry.Seq != actor.Seq || entry.Seq <= source.AfterSeq {
				t.Fatalf("provenance does not identify a retained result in %s: %+v", source.Name, actor)
			}
		}
		byEntry[source.Entry] = append(byEntry[source.Entry], entries...)
	}
	return byEntry
}

func TestKeptCheckerCorpora(t *testing.T) {
	t.Parallel()
	corpora := checkerCorpora(t)
	for _, registration := range Registrations() {
		if len(corpora[registration.Def.Name()]) == 0 {
			t.Errorf("%s has no kept-run corpus", registration.Def.Name())
		}
	}
}
