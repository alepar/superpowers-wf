package superauto

import (
	"compress/gzip"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// codexScopeRecording is the Codex baseline (2026-11-17) trimmed from its
// journal: the entries LedgerKeep kept (seq 1834, 1954, 2299, filed as
// blc-v3i.18-.21 with no sp_size), the tree ScopeAdmission read (2351), its
// history read (2352) and the refusal it stopped design on (2353).
type codexScopeRecording struct {
	Source    string        `json:"source"`
	SHA256    string        `json:"sha256"`
	Sequences []int         `json:"sequences"`
	Kept      []LedgerEntry `json:"kept"`
	Epic      string        `json:"epic"`
	Tree      string        `json:"tree"`
	History   string        `json:"history"`
	Fault     string        `json:"fault"`
}

func loadCodexScopeRecording(t *testing.T) codexScopeRecording {
	t.Helper()
	f, err := os.Open("testdata/replay/codex-scope-admission.json.gz")
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	z, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer z.Close()
	var out codexScopeRecording
	if err := json.NewDecoder(z).Decode(&out); err != nil {
		t.Fatal(err)
	}
	return out
}

// withKeptSizes is the recorded tree after keptSizeScript ran for each kept
// entry: the bead titled as LedgerKeep filed it carries the declaration as
// bd stores --set-metadata values, a JSON string.
func withKeptSizes(t *testing.T, tree string, kept []LedgerEntry) string {
	t.Helper()
	var rows []map[string]any
	if err := json.Unmarshal([]byte(tree), &rows); err != nil {
		t.Fatal(err)
	}
	for _, e := range kept {
		n := 0
		for _, row := range rows {
			if row["title"] != keptBeadTitle(e) {
				continue
			}
			n++
			raw, _ := json.Marshal(keptBeadSize(e))
			meta, _ := row["metadata"].(map[string]any)
			if meta == nil {
				meta = map[string]any{}
			}
			meta["sp_size"] = string(raw)
			row["metadata"] = meta
		}
		if n != 1 {
			t.Fatalf("kept entry %s: %d recorded beads titled %q", e.ID, n, keptBeadTitle(e))
		}
	}
	b, _ := json.Marshal(rows)
	return string(b)
}

// keptCreatedIssue is the bead a kept-create effect files, as a test world
// records it; false for any other effect.
func keptCreatedIssue(e wf.ExternalEffect) (bd.Issue, bool) {
	argv := argvOf(e)
	if e.Adapter != "shell" || len(argv) != 9 || argv[3] != "ledger-kept" {
		return bd.Issue{}, false
	}
	return bd.Issue{Title: argv[5], Description: argv[6], Parent: argv[7], Labels: []string{"sp:" + argv[7]}}, true
}

// Codex baseline: LedgerKeep filed four ledger-kept beads with no sp_size and
// ScopeAdmission stopped design on them. Each kept bead is now created with
// its size in one keyed step, under the bd adapter's identity, so the
// recorded tree admits.
func TestLedgerKeptBeadsCarryTheirSize(t *testing.T) {
	rec := loadCodexScopeRecording(t)
	if !strings.Contains(rec.Fault, "missing sp_size for blc-v3i.18, blc-v3i.19, blc-v3i.20, blc-v3i.21") {
		t.Fatalf("fixture fault %q", rec.Fault)
	}
	before, err := collectScopeFacts(rec.Epic, rec.Tree)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(before.MissingSize, []string{"blc-v3i.18", "blc-v3i.19", "blc-v3i.20", "blc-v3i.21"}) {
		t.Fatalf("recorded tree missing sizes %v", before.MissingSize)
	}
	var rows []map[string]any
	if err := json.Unmarshal([]byte(rec.Tree), &rows); err != nil {
		t.Fatal(err)
	}
	for _, e := range rec.Kept {
		x, ok := keptBeadEffect(rec.Epic, e).(wf.ExternalEffect)
		argv := argvOf(x)
		if !ok || len(argv) != 9 || argv[3] != "ledger-kept" || argv[5] != keptBeadTitle(e) || argv[7] != rec.Epic {
			t.Fatalf("%s: kept create %v", e.ID, argv)
		}
		// The key label derived from the key ID is the one the adapter
		// stamped on the recorded bead.
		recorded := false
		for _, row := range rows {
			if row["title"] == argv[5] && slices.Contains(toStrings(row["labels"]), keptKeyLabel(argv[4])) {
				recorded = true
			}
		}
		if !recorded {
			t.Errorf("%s: key label %q is not the recorded bead's", e.ID, keptKeyLabel(argv[4]))
		}
		var size TaskSize
		if err := json.Unmarshal([]byte(argv[8]), &size); err != nil || validateTaskSize(size) != nil || len(size.OpenQuestions) != 1 {
			t.Errorf("%s: size %s (%v)", e.ID, argv[8], err)
		}
	}
	after, err := collectScopeFacts(rec.Epic, withKeptSizes(t, rec.Tree, rec.Kept))
	if err != nil {
		t.Fatal(err)
	}
	if len(after.MissingSize) != 0 {
		t.Errorf("still missing sp_size: %v", after.MissingSize)
	}
}

func toStrings(v any) []string {
	var out []string
	for _, x := range v.([]any) {
		out = append(out, x.(string))
	}
	return out
}

// A kept entry's size carries its unresolved scope as an open sizing
// question; its files are the repository paths its locations name.
func TestKeptBeadSizeFiles(t *testing.T) {
	for _, tc := range []struct {
		loc  string
		want []string
	}{
		{"timeline and playback clock, lines 100–102", []string{}},
		{"internal/term/sim.go: Simulate", []string{"internal/term/sim.go"}},
		{"worker.go:12 nil reaches dereference", []string{"worker.go"}},
		{"app/[id]/page.tsx renders twice", []string{"app/[id]/page.tsx"}},
		{"film.Frame and player.Run", []string{}},
		{"../escape.go:3 and /abs/x.go:1", []string{}},
	} {
		size := keptBeadSize(LedgerEntry{ID: "f1", Anchor: tc.loc})
		if !slices.Equal(size.Files, tc.want) || len(size.OpenQuestions) != 1 || !strings.Contains(size.OpenQuestions[0], "f1") || validateTaskSize(size) != nil {
			t.Errorf("%q: %+v, want files %v and one open sizing question", tc.loc, size, tc.want)
		}
	}
}

// keptCreateScript against a stub bd: it creates with the size when no bead
// carries the key label, title and parent; sizes an unsized one (an earlier
// create whose size was never written); keeps a sized one; refuses two; and
// never touches a lookalike without the key label.
func TestKeptCreateScript(t *testing.T) {
	const kid, key, title, epic, size = "bd/sp:e/ledger-kept: t", "key:bd/sp:e/ledger-kept: t", "ledger-kept: t", "e", `{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}`
	for _, tc := range []struct {
		name, listed string
		want         string // the write it makes, "" for none
		fails        bool
	}{
		{"none: create with the size", `[]`, `create ledger-kept: t --json --description d --labels sp:e,key:bd/sp:e/ledger-kept: t --parent e --no-inherit-labels --metadata {"sp_size":{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}}`, false},
		{"created but unsized: size it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e"}]`, `update e.1 --set-metadata sp_size=` + size, false},
		{"sized: keep it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":{"files":["a.go"],"criteria":2,"interfaces":[],"open_questions":[]}}}]`, "", false},
		{"stored \"null\": size it", `[{"id":"e.1","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":"null"}}]`, `update e.1 --set-metadata sp_size=` + size, false},
		{"other parent: create", `[{"id":"x.1","title":"ledger-kept: t","parent":"x"}]`, "create ledger-kept: t", false},
		{"two: refuse", `[{"id":"e.1","title":"ledger-kept: t","parent":"e"},{"id":"e.2","title":"ledger-kept: t","parent":"e"}]`, "", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "writes")
			listed := filepath.Join(dir, "listed.json")
			if err := os.WriteFile(listed, []byte(tc.listed), 0o644); err != nil {
				t.Fatal(err)
			}
			// list answers only for the key label, as bd list --label does.
			stub := "#!/bin/sh\ncase \"$1\" in\nlist) [ \"$3\" = '" + key + "' ] && cat '" + listed + "' || echo '[]' ;;\ncreate) echo \"$*\" >> '" + log + "'; echo '{\"id\":\"e.9\"}' ;;\n*) echo \"$*\" >> '" + log + "' ;;\nesac\n"
			if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", kid, title, "d", epic, size)
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if (err != nil) != tc.fails {
				t.Fatalf("err %v: %s", err, out)
			}
			b, _ := os.ReadFile(log)
			got := strings.TrimSpace(string(b))
			if tc.want == "" && got != "" || tc.want != "" && !strings.HasPrefix(got, tc.want) {
				t.Errorf("writes %q, want %q", got, tc.want)
			}
			// Every success prints the bead's id (the create's receipt).
			if !tc.fails && !regexp.MustCompile(`^e\.[0-9]+\n$`).Match(out) {
				t.Errorf("printed %q, want the bead id", out)
			}
		})
	}
}

func must(b []byte, err error) []byte {
	if err != nil {
		panic(err)
	}
	return b
}
