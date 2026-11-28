package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest/hostile"
)

// legacyKeyCases are the engine bd Check's legacy lookup cases
// (TestLegacyKeyLookup): the label consulted, "" for none.
var legacyKeyCases = []struct{ key, want string }{
	{`plain`, ""},                  // the legacy label is the current label
	{`100% done`, `key:100% done`}, // no other key's stamp
	{`50%`, `key:50%`},             // ends in %: never a current label
	{"x\t", ""},                    // bd stored it as key:x
	{`padded `, ""},                // bd stored it as key:padded
	{"100%\t", ""},                 // bd stored it as key:100%, the legacy of "100%"
	{`a%2Cb`, ""},                  // the current label of key "a,b"
	{`100%25`, ""},                 // the current label of key "100%"
	{`a%2cb`, `key:a%2cb`},         // decodes, but no key's current label
	{`a%2C%`, ""},                  // also the legacy stamp of "a,%"
	{"a,%", ""},
	{`say %22hi%22`, ""}, // also the legacy stamp of say "hi"
	{"x%0Ay %", ""},
	{"%%41", "key:%%41"},                 // a stray % before an escape: no valid decoding
	{"%00", "key:%00"},                   // decodes to a NUL, which no label holds
	{"a%41", "key:a%41"},                 // decodes to "aA", whose label is key:aA
	{strings.Repeat("r", 197) + "%", ""}, // hashed, as the current label is
	// 200 bytes: not hashed, while the current label (%25) is.
	{strings.Repeat("r", 195) + "%", "key:" + strings.Repeat("r", 195) + "%"},
}

func TestKeptLegacyKeyLabel(t *testing.T) {
	t.Parallel()
	for _, tc := range legacyKeyCases {
		got, ok := keptLegacyKeyLabel(tc.key)
		if ok != (tc.want != "") || got != tc.want {
			t.Errorf("key %q: legacy lookup %q, %v; want %q", tc.key, got, ok, tc.want)
		}
	}
}

// legacykeylabel (keyLabelSH) is keptLegacyKeyLabel in shell, on the cases
// above and on every hostile input a key ID can carry, bare and inside a
// kept key ID.
func TestLegacyKeyLabelSHMatchesGo(t *testing.T) {
	t.Parallel()
	var keys []string
	for _, tc := range legacyKeyCases {
		keys = append(keys, tc.key, "bd/sp:e/ledger-kept: "+tc.key)
	}
	for _, in := range hostile.Corpus() {
		// A key ID holding a NUL is refused; bash compares raw bytes, which
		// the Go label reads as valid UTF-8 (the existing keylabel parity
		// holds for valid text only).
		if strings.IndexByte(in.Value, 0) < 0 && utf8.ValidString(in.Value) {
			keys = append(keys, in.Value, "bd/sp:e/ledger-kept: "+in.Value, in.Value+"%")
		}
	}
	for _, kid := range keys {
		out, err := exec.Command("bash", "-c", keyLabelSH+`legacykeylabel "$1"`, "legacykeylabel", kid).CombinedOutput()
		if err != nil {
			t.Fatalf("%q: %v: %s", kid, err, out)
		}
		want, _ := keptLegacyKeyLabel(kid)
		if string(out) != want {
			t.Errorf("legacykeylabel %q = %q, keptLegacyKeyLabel %q", kid, out, want)
		}
	}
}

// A kept bead filed before the key label encoding changed carries the
// legacy label: keptCreateScript finds it there and reconciles it, unless
// the legacy label is ambiguous, where it files a new one.
func TestKeptCreateScriptFindsTheLegacyLabel(t *testing.T) {
	t.Parallel()
	const title, epic, size = "ledger-kept: t", "e", `{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}`
	sized := `[{"id":"e.1","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":{"files":["a.go"],"criteria":2,"interfaces":[],"open_questions":[]}}}]`
	for _, tc := range []struct {
		name, kid, stamped string
		creates            bool
	}{
		{"legacy stamp found", "bd/sp:e/ledger-kept: 100% done", "key:bd/sp:e/ledger-kept: 100% done", false},
		// key:...100%25 is also the current label of key ...100%.
		{"ambiguous stamp ignored", "bd/sp:e/ledger-kept: 100%25", "key:bd/sp:e/ledger-kept: 100%25", true},
		{"other key's legacy stamp ignored", "bd/sp:e/ledger-kept: a,%", "key:bd/sp:e/ledger-kept: a%2C%", true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			log := filepath.Join(dir, "writes")
			listed := filepath.Join(dir, "listed.json")
			if err := os.WriteFile(listed, []byte(sized), 0o644); err != nil {
				t.Fatal(err)
			}
			// list answers the sized bead only for the label it was stamped with.
			expandingBdStub(t, dir, log, tc.stamped, listed, "/dev/null")
			cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", tc.kid, title, epic, "cccccccccccc", "1")
			cmd.Stdin = strings.NewReader(keptStdin(size, "d"))
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := cmd.CombinedOutput()
			if err != nil {
				t.Fatalf("%v: %s", err, out)
			}
			b, _ := os.ReadFile(log)
			if created := strings.HasPrefix(string(b), "create "); created != tc.creates {
				t.Errorf("writes %q: created %v, want %v", b, created, tc.creates)
			}
		})
	}
}

// A bead under the current label wins over one under the legacy label, as
// the bd adapter's Check takes its first match: a run between the two
// encodings may have filed both. A failed legacy read fails the script
// rather than filing a duplicate.
func TestKeptCreateScriptPrefersTheCurrentLabel(t *testing.T) {
	t.Parallel()
	const kid, title, epic, size = "bd/sp:e/ledger-kept: 100% done", "ledger-kept: t", "e", `{"files":[],"criteria":1,"interfaces":[],"open_questions":["q"]}`
	row := func(id string) string {
		return `[{"id":"` + id + `","title":"ledger-kept: t","parent":"e","metadata":{"sp_size":{"files":["a.go"],"criteria":2,"interfaces":[],"open_questions":[]}}}]`
	}
	for _, tc := range []struct {
		name, legacyList string
		want             string // printed id, "" for a failure
	}{
		{"both: the current one", "echo '" + row("e.1") + "'", "e.2\n"},
		{"legacy read fails", "exit 3", "e.2\n"}, // never read: the current label matched
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := t.TempDir()
			stub := "#!/usr/bin/env bash\n" +
				"if [ \"$1\" = list ] && [ \"$3\" = '" + keptKeyLabel(kid) + "' ]; then echo '" + row("e.2") + "'; exit; fi\n" +
				"if [ \"$1\" = list ] && [ \"$3\" = 'key:" + kid + "' ]; then " + tc.legacyList + "; exit; fi\n" +
				"if [ \"$1\" = list ]; then echo '[]'; exit; fi\n" +
				"[ \"$1\" = show ] && echo '[]'\nexit 0\n"
			if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
				t.Fatal(err)
			}
			cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", kid, title, epic, "cccccccccccc", "1")
			cmd.Stdin = strings.NewReader(keptStdin(size, "d"))
			cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
			out, err := cmd.Output()
			if err != nil || string(out) != tc.want {
				t.Fatalf("%v: printed %q, want %q", err, out, tc.want)
			}
		})
	}
	// Nothing under the current label and the legacy read fails: refuse.
	dir := t.TempDir()
	stub := "#!/usr/bin/env bash\nif [ \"$1\" = list ] && [ \"$3\" = 'key:" + kid + "' ]; then exit 3; fi\n[ \"$1\" = list ] && echo '[]'\n[ \"$1\" = create ] && echo '{\"id\":\"e.9\"}'\nexit 0\n"
	if err := os.WriteFile(filepath.Join(dir, "bd"), []byte(stub), 0o755); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command("bash", "-c", keptCreateScript, "ledger-kept", kid, title, epic, "cccccccccccc", "1")
	cmd.Stdin = strings.NewReader(keptStdin(size, "d"))
	cmd.Env = append(os.Environ(), "PATH="+dir+":"+os.Getenv("PATH"))
	if out, err := cmd.CombinedOutput(); err == nil {
		t.Fatalf("a failed legacy read must fail the script, printed %q", out)
	}
}

// A fix bead filed before the change is still the run's fix bead: its key
// label is found in either form.
func TestRunFixKeyFindsTheLegacyLabel(t *testing.T) {
	t.Parallel()
	const title = "fix-code-1: 100% coverage"
	legacy := "key:" + issueKeyID("sp:e", title)
	r := treeRow{ID: "e.3", Title: title, Labels: []string{"sp:e", legacy}, Entry: "aaaaaaaaaaaa", Covers: []string{"[Nit] x"}}
	if got := runFixKey(r); got != legacy {
		t.Errorf("runFixKey = %q, want the legacy label %q", got, legacy)
	}
	if got := nitOnlyFixBead(treeRow{ID: "e.3", Title: title, Labels: r.Labels, Covers: r.Covers}, "e"); got != legacy {
		t.Errorf("nitOnlyFixBead = %q, want the legacy label %q", got, legacy)
	}
}
