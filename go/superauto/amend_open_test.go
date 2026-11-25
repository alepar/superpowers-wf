package superauto

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// B3 (2026-11-18, fanout2 b3-rewind, seq 2954 and 3840): amend-check read
// findings-ledger-design.md while the designer was handed findings.json's
// open items, and the two had drifted apart: the second attempt owned the
// exact keys of the ten open findings.json items and was refused for all
// ten, the check demanding seven stale Markdown rows instead; the first was
// refused over quote variants of the same keys. Each attempt's recorded
// record, findings.json and Markdown ledger are replayed through the real
// amend-check.
//
// Attempt 2 owned findings.json's open items: against the canonical open
// set (amendOpenFile of findings.json's open design items, the file the run
// now writes and both sides read) the owners rule passes; against the
// Markdown ledger alone it still refuses all 17 as recorded.
//
// Attempt 1 ran under the old contract (the Markdown ledger decided what
// was open), so it tests the key comparison: the old script refused 11
// owners keys over quote variants; normalised, only the one key the
// designer really truncated ("...") is named.
//
// Since the guard audit an owners key that is not open is a warning and the
// line is ignored, so the lines counted here are the owners rejects (an open
// item the record leaves out) and the owners warnings together.
func TestAmendCheckReadsTheCanonicalOpenSetFromB3(t *testing.T) {
	t.Parallel()
	needBash(t)
	check, err := filepath.Abs("../../skills/super-design/scripts/amend-check")
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		attempt  string
		markdown []string // the owners lines now, against the Markdown ledger (substrings)
		openSet  bool     // the attempt owned findings.json's open items
	}{
		{"a1", []string{"not an open ledger key: [Should-fix] §Sub-cell rendering, Unicode detection (line 131): ..."}, false},
		{"a2", nil, true},
	} {
		t.Run(tc.attempt, func(t *testing.T) {
			dir := filepath.Join("testdata", "replay", "b3-amend-"+tc.attempt)
			raw, err := os.ReadFile(filepath.Join(dir, "findings.json"))
			if err != nil {
				t.Fatal(err)
			}
			l, err := Parse(string(raw))
			if err != nil {
				t.Fatal(err)
			}
			open := filepath.Join(t.TempDir(), "open.tsv")
			if err := os.WriteFile(open, []byte(amendOpenFile(l.OpenSet(OwnerDesign))), 0o644); err != nil {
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
			owners := func(extra ...string) []string {
				args := append([]string{check, "--loop", "design", "--amend", mustAbs(t, filepath.Join(dir, "amend-design-1.md")),
					"--ledger", mustAbs(t, filepath.Join(dir, "findings-ledger-design.md"))}, extra...)
				cmd := exec.Command("bash", append(args, "--specs", "spec.md")...)
				cmd.Dir = repo
				out, _ := cmd.CombinedOutput()
				var rejects []string
				for _, line := range strings.Split(string(out), "\n") {
					if strings.HasPrefix(line, "reject: owners:") || strings.HasPrefix(line, "warning: owners:") {
						rejects = append(rejects, line)
					}
				}
				return rejects
			}
			got := owners()
			if tc.openSet {
				if len(got) != 17 {
					t.Errorf("against the Markdown ledger: %d owners lines, want the 17 recorded (7 rejects, 10 warnings):\n%s", len(got), strings.Join(got, "\n"))
				}
				if got := owners("--open", open); len(got) != 0 {
					t.Errorf("against the canonical open set: owners rejects\n%s", strings.Join(got, "\n"))
				}
				return
			}
			if len(got) != len(tc.markdown) {
				t.Fatalf("normalised against the Markdown ledger: %d owners rejects, want %d:\n%s", len(got), len(tc.markdown), strings.Join(got, "\n"))
			}
			for i, want := range tc.markdown {
				if !strings.Contains(got[i], want) {
					t.Errorf("reject %q, want one containing %q", got[i], want)
				}
			}
		})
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
