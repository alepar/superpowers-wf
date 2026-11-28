package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// B3 (2026-11-18, fanout2 b3-rewind, seq 2954 and 3840): the designer named
// open items by their prose keys, and amend-check compared keys two ways (the
// Markdown ledger's and findings.json's) that had drifted apart, so a record
// that owned the exact keys was refused. Since sw-nnj7 an item is named by its
// ID alone and the canonical open set is the only open set: B3's attempt 2,
// replayed through the real amend-check, names no open item (each owners line
// is ignored and each open item is reported missing), and the same record with
// each key replaced by its item's ID passes the owners rule.
func TestAmendCheckNamesItemsByIDFromB3(t *testing.T) {
	t.Parallel()
	needBash(t)
	check, err := filepath.Abs("../../skills/super-design/scripts/amend-check")
	if err != nil {
		t.Fatal(err)
	}
	dir := filepath.Join("testdata", "replay", "b3-amend-a2")
	raw, err := os.ReadFile(filepath.Join(dir, "findings.json"))
	if err != nil {
		t.Fatal(err)
	}
	l, err := Parse(string(raw))
	if err != nil {
		t.Fatal(err)
	}
	openItems := l.OpenSet(OwnerDesign)
	tmp := t.TempDir()
	open := filepath.Join(tmp, "open.tsv")
	if err := os.WriteFile(open, []byte(amendOpenFile(openItems)), 0o644); err != nil {
		t.Fatal(err)
	}
	repo := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"git", "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "base"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", c, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "spec.md"), []byte("# spec\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	owners := func(record string) []string {
		cmd := exec.Command("bash", check, "--loop", "design", "--amend", record, "--open", open, "--specs", "spec.md")
		cmd.Dir = repo
		out, _ := cmd.CombinedOutput()
		var lines []string
		for _, line := range strings.Split(string(out), "\n") {
			if strings.HasPrefix(line, "reject: owners:") || strings.HasPrefix(line, "warning: owners:") {
				lines = append(lines, line)
			}
		}
		return lines
	}
	recorded, err := os.ReadFile(filepath.Join(dir, "amend-design-1.json"))
	if err != nil {
		t.Fatal(err)
	}
	byKey := owners(mustAbs(t, filepath.Join(dir, "amend-design-1.json")))
	missing := 0
	for _, line := range byKey {
		if strings.Contains(line, "open item missing from owners") {
			missing++
		}
	}
	if missing != len(openItems) {
		t.Errorf("the record naming items by key: %d open items missing, want all %d:\n%s", missing, len(openItems), strings.Join(byKey, "\n"))
	}
	var record map[string]any
	if err := json.Unmarshal(recorded, &record); err != nil {
		t.Fatal(err)
	}
	for _, o := range record["owners"].([]any) {
		owner := o.(map[string]any)
		for _, e := range openItems {
			if slices.Contains(e.Keys, owner["id"].(string)) {
				owner["id"] = e.ID
			}
		}
	}
	byID, _ := json.Marshal(record)
	rewritten := filepath.Join(tmp, "amend-design-1.json")
	if err := os.WriteFile(rewritten, byID, 0o644); err != nil {
		t.Fatal(err)
	}
	if got := owners(rewritten); len(got) != 0 {
		t.Errorf("the record naming items by ID: owners lines\n%s", strings.Join(got, "\n"))
	}
}

func mustAbs(t *testing.T, p string) string {
	t.Helper()
	a, err := filepath.Abs(p)
	if err != nil {
		t.Fatal(err)
	}
	return a
}

// Review round 1: the design loop publishes its open set even when it is
// empty, and the new snapshot replaces the attempt before's. That an empty
// set is authoritative (the Markdown ledger's rows stay closed) is
// test-amend-check.sh's open-none and open-empty cases.
func TestAmendOpenSetEmptyReplacesAndIsAuthoritative(t *testing.T) {
	t.Parallel()
	needBash(t)
	if got := amendOpenFile(nil); got != amendOpenHeader {
		t.Fatalf("empty set %q, want the header alone", got)
	}
	records := t.TempDir()
	path := filepath.Join(records, "amend-design-1-open.tsv")
	full := amendOpenFile([]LedgerEntry{{ID: "e1", Keys: []string{"[Blocking] src/a.sh:10"}}, {ID: "e9"}})
	for _, content := range []string{full, amendOpenFile(nil)} {
		e := coverageFileEffect(wf.KeyOf("k"), path, content).(wf.ExternalEffect)
		argv := argvOf(e)
		stdin, _ := e.Args["stdin"].(string)
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = records
		cmd.Stdin = strings.NewReader(stdin)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", argv, err, out)
		}
	}
	if b, _ := os.ReadFile(path); string(b) != amendOpenHeader {
		t.Fatalf("after the empty snapshot the file holds %q", b)
	}
	if !strings.Contains(full, "\ne9\n") {
		t.Errorf("an entry with no keys is not its id alone: %q", full)
	}
}
