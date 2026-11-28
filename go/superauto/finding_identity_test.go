package superauto

import (
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form/formtest"
)

// sw-nnj7 slice 1: finding identity. The breaking inputs of the parsing
// audit (private/docs/research/parsing-audit/02-fork-go-inventory.md, F1, F4
// and F6) as tests. Each fails on the prose-key code and passes once a finding
// is named by a minted id that no list in a line has to split.

// F4: one covers: grammar. Go's parseItemIDList and amend-check's tokenizer
// read the same checked-in vectors: each accepts exactly the accepted lines'
// IDs and refuses every refused line, so the two cannot drift. A prose key is
// refused, never split.
type itemIDListVectors struct {
	Open     []string `json:"open"`
	Accepted []struct {
		Line string   `json:"line"`
		IDs  []string `json:"ids"`
	} `json:"accepted"`
	Refused []string `json:"refused"`
}

func readItemIDListVectors(t *testing.T) itemIDListVectors {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("testdata", "item-id-lists.json"))
	if err != nil {
		t.Fatal(err)
	}
	var v itemIDListVectors
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestItemIDListVectorsGo(t *testing.T) {
	t.Parallel()
	v := readItemIDListVectors(t)
	for _, c := range v.Accepted {
		if got, err := parseItemIDList(c.Line); err != nil || !slices.Equal(got, c.IDs) {
			t.Errorf("parseItemIDList(%q) = %q, %v; want %q", c.Line, got, err, c.IDs)
		}
	}
	for _, line := range v.Refused {
		if got, err := parseItemIDList(line); err == nil {
			t.Errorf("parseItemIDList(%q) = %q, want a refusal", line, got)
		}
	}
}

func TestItemIDListVectorsAmendCheck(t *testing.T) {
	t.Parallel()
	needBash(t)
	check, err := filepath.Abs("../../skills/super-design/scripts/amend-check")
	if err != nil {
		t.Fatal(err)
	}
	v := readItemIDListVectors(t)
	repo := t.TempDir()
	for _, c := range [][]string{{"git", "init", "-q"}, {"git", "-c", "user.email=t@t", "-c", "user.name=t", "commit", "-q", "--allow-empty", "-m", "base"}} {
		cmd := exec.Command(c[0], c[1:]...)
		cmd.Dir = repo
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v %s", c, err, out)
		}
	}
	if err := os.WriteFile(filepath.Join(repo, "spec.md"), []byte("# spec\n\n## Goal\n\nG.\n\n## Unchanged behavior\n\n- U.\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	// run checks a record whose one work line covers line, against an open
	// set of open: every open item is owned local, so the record passes
	// exactly when the line covers all of them.
	run := func(line string, open []string) (int, string) {
		dir := t.TempDir()
		var set strings.Builder
		set.WriteString(amendOpenHeader)
		owners := []map[string]string{}
		for _, id := range open {
			set.WriteString(id + "\t[Should-fix] a.go:1\n")
			owners = append(owners, map[string]string{"id": id, "kind": "local"})
		}
		// The JSON record (sw-xjwn) carries covers as an array: a line the
		// shared tokenizer reads becomes its ids; one it refuses is written
		// as one entry, which amend-check must refuse too.
		covers, err := parseItemIDList(line)
		if err != nil {
			covers = []string{line}
		}
		raw, _ := json.Marshal(map[string]any{"v": 1, "owners": owners, "amended": []any{}, "unchanged": []string{"U."},
			"work": []map[string]any{{"id": "W1", "title": "Fix it", "description": "does the fix", "files": []string{"a.go"}, "blockedBy": []string{}, "covers": covers}}})
		record := string(raw)
		openPath, amendPath := filepath.Join(dir, "open.tsv"), filepath.Join(dir, "amend-design-1.json")
		for p, body := range map[string]string{openPath: set.String(), amendPath: record} {
			if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
		cmd := exec.Command("bash", check, "--loop", "design", "--amend", amendPath, "--open", openPath, "--specs", "spec.md")
		cmd.Dir = repo
		out, err := cmd.CombinedOutput()
		code := 0
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			code = exit.ExitCode()
		} else if err != nil {
			t.Fatal(err)
		}
		return code, string(out)
	}
	for _, c := range v.Accepted {
		if code, out := run(c.Line, c.IDs); code != 0 {
			t.Errorf("amend-check refused covers:%q over %q (exit %d):\n%s", c.Line, c.IDs, code, out)
		}
	}
	for _, line := range v.Refused {
		if code, out := run(line, v.Open[:1]); code != 3 || !strings.Contains(out, "covers: not an item id") {
			t.Errorf("amend-check accepted covers:%q (exit %d):\n%s", line, code, out)
		}
	}
}

// F4: the grader packet carries what a work item covers. "covers:" without
// a space is read as amend-check reads it; a covers: field that names a
// finding by its prose key leaves the item unresolved (a fault the grader
// sees), never a fragment of the key as a finding ID.
func TestFindingIdentityAmendPacketCarriesCoveredFinding(t *testing.T) {
	t.Parallel()
	request := func(description string) ScopeGradeInput {
		frozen := frozenAmendCandidateOut{Plan: BeadPlan{Items: []WorkItem{{Title: "Repair parser", Description: description}}}}
		return frozenAmendScopeRequest("Repair the parser.", RedesignInput{EpicID: "e1"}, frozen, AmendDraft{})
	}
	if req := request("repair the parser | files: a.go | covers:F1, F2"); len(req.Next) != 1 || !slices.Equal(req.Next[0].FindingIDs, []string{"F1", "F2"}) {
		t.Errorf("work items %+v, want one covering F1 and F2", req.Next)
	}
	req := request("repair the parser | files: a.go | covers: [Blocking] a.go:3 | b.go:4")
	if len(req.Next) != 1 || len(req.Next[0].FindingIDs) != 0 || !slices.Contains(req.UnresolvedIDs, req.Next[0].ID) {
		t.Errorf("a prose key in covers: gave work %+v, unresolved %v; want no finding IDs and the item unresolved", req.Next, req.UnresolvedIDs)
	}
}

// F4: the step-back record our renderStepBack writes from typed IDs passes
// step-back-check, which no longer splits dissolves:/remains: (the IDs were
// held to the round's list when the step-back returned).
func TestFindingIdentityStepBackRecordKeysRoundTrip(t *testing.T) {
	t.Parallel()
	needBash(t)
	check, err := filepath.Abs("../../skills/super-design/scripts/step-back-check")
	if err != nil {
		t.Fatal(err)
	}
	record := renderStepBack(StepBackResult{Decision: "redesign", Triggers: []StepBackTrigger{"shared-cause"},
		Redesign: &StepBackRedesign{Dissolves: []RoundItemID{rid("r1.1")}, Remains: []RoundItemID{rid("r1.2")}, Scope: "inside the root goal"}})
	path := filepath.Join(t.TempDir(), "step-back.md")
	if err := os.WriteFile(path, []byte(record), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, err := exec.Command("bash", check, "--step-back", path).CombinedOutput(); err != nil {
		t.Errorf("step-back-check refused the record our code rendered: %v\n%s", err, out)
	}
}

// F4: a cluster member that is not one of this round's findings is refused
// when the step-back returns, naming the round's IDs; a prose key or an F<n>
// is refused by the field's grammar. Nothing is dropped silently.
func TestFindingIdentityClusterMemberIsNotSilentlyDropped(t *testing.T) {
	t.Parallel()
	items := []roundListItem{{ID: rid("r2.1"), Key: "[Nit] a.go:2"}}
	sb := StepBackResult{Clusters: []StepBackCluster{{ID: "c1", Rule: "one rule", Members: []RoundItemID{rid("r1.1")}}}}
	if err := checkStepBackRefs(sb, items); err == nil || !strings.Contains(err.Error(), "r2.1") {
		t.Errorf("a member outside the round's list: %v, want a refusal naming r2.1", err)
	}
	for _, member := range []string{"[Nit] a.go:2", "r2 [Nit] a.go:2", "F1"} {
		var c StepBackCluster
		raw := `{"id":"c1","rule":"r","members":[` + strconvQuote(member) + `]}`
		if err := json.Unmarshal([]byte(raw), &c); err != nil {
			t.Fatalf("member %q: %v (a legacy reference decodes, so an old journal folds)", member, err)
		}
		err := checkStepBackRefs(StepBackResult{Clusters: []StepBackCluster{c}}, items)
		if err == nil || !strings.Contains(err.Error(), "is not a round item id") || !strings.Contains(err.Error(), "r2.1") {
			t.Errorf("member %q: %v, want a form fault naming r2.1", member, err)
		}
	}
}

func strconvQuote(s string) string { b, _ := json.Marshal(s); return string(b) }

// F1: the round's list is one line per finding, a location with a newline
// included.
func TestFindingIdentityKeysFileHoldsOneLinePerFinding(t *testing.T) {
	t.Parallel()
	r := RoastReportResult{Confirmed: []ReportFinding{{Severity: "Blocking", Location: "a.go:1\nb.go:2", Claim: "c"}}}
	text := roundListText(roundList(3, r))
	if lines := strings.Split(strings.TrimSuffix(text, "\n"), "\n"); len(lines) != 1 || !strings.HasPrefix(lines[0], "r3.1 ") {
		t.Errorf("round list %q, want one r3.1 line for one finding", text)
	}
}

// F1: report-verdict --keys cuts a location at its first " — ", so its key
// and Go's key for one finding differ.
func TestFindingIdentityReportKeysMatchGoKeys(t *testing.T) {
	t.Parallel()
	needBash(t)
	script, err := filepath.Abs("../../skills/super-code/scripts/report-verdict")
	if err != nil {
		t.Fatal(err)
	}
	f := ReportFinding{Severity: "Blocking", Location: "cmd/run.go:12 — retry path", Claim: "the retry never ends"}
	report := filepath.Join(t.TempDir(), "report.md")
	body := renderRoastReport(RoastReportResult{Verdict: "Blocking", Confirmed: []ReportFinding{f}}, RoastReportHeader{Mode: "code", Iteration: "1"})
	if err := os.WriteFile(report, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("bash", script, "--keys", report).CombinedOutput()
	if err != nil {
		t.Fatalf("report-verdict --keys: %v\n%s", err, out)
	}
	if got, want := strings.TrimSpace(string(out)), roastFindingKey(f); got != want {
		t.Errorf("report-verdict key %q, Go key %q", got, want)
	}
}

// F6 and the target: what an agent echoes for a finding is a minted id. The
// ledger mints it at the point of record, and the grader packet carries it
// rather than a prose key.
func TestFindingIdentityLedgerMintsOpaqueIDs(t *testing.T) {
	t.Parallel()
	l := NewLedger().Merge(SourceCodeRoast, 1, []Finding{
		roastIn("a.go:1", "the loop never ends", "Blocking"),
		roastIn("b.go:2; c.go:3", "the cache goes stale", "Should-fix"),
	})
	var ids []string
	for _, e := range l.Entries {
		ids = append(ids, e.ID)
	}
	if !slices.Equal(ids, []string{"F1", "F2"}) {
		t.Errorf("entry ids %q, want minted F1, F2", ids)
	}
}

func TestFindingIdentityGraderFixIDIsMinted(t *testing.T) {
	t.Parallel()
	key := "[Should-fix] internal/film/film.go:54; internal/film/scenes.go:13 (“render” path)"
	for _, c := range []struct {
		item topPunchItem
		want string
	}{
		{topPunchItem{Key: key, Entry: "F3"}, "F3"},
		{topPunchItem{Key: key, Item: "r2.4"}, "r2.4"},
	} {
		if id := topScopeFixID(c.item); id != c.want {
			t.Errorf("grader fix id %q, want %q", id, c.want)
		}
	}
	if id := topScopeFixID(topPunchItem{Key: key}); strings.Contains(id, "film.go") || strings.Contains(id, "[") {
		t.Errorf("grader fix id %q carries the prose key", id)
	}
}

// asRecorded rebinds each finding's ID to the ID the ledger recorded it under,
// the ID an agent is shown and echoes.
func asRecorded(l Ledger, fs ...*Finding) {
	for _, f := range fs {
		f.ID = l.canon(f.ID)
	}
}

// refOf is the bead name (LedgerEntry.Ref) of the entry id names in a
// rendered ledger: what a fixture bead's entry line carries.
func refOf(t *testing.T, ledger, id string) string {
	t.Helper()
	l, err := Parse(ledger)
	if err != nil {
		t.Fatal(err)
	}
	return mustEntry(t, l, id).Ref()
}

// rid is a round item ID a test writes.
func rid(s string) RoundItemID {
	var id RoundItemID
	if err := id.UnmarshalText([]byte(s)); err != nil || id.IsZero() {
		panic("not a round item id: " + s)
	}
	return id
}

// A ledger recorded before sw-nnj7 names its entries by their 12-hex content
// hash and has no fingerprints. It still parses, each entry resolves by its
// hex ID, a re-report of the same finding merges into it (its ID is the hash
// Merge matches by), and a new finding is minted F1 beside it.
func TestLegacyHexFindingIDsResolve(t *testing.T) {
	t.Parallel()
	old := roastIn("a.go:1", "the loop never ends", "Blocking")
	legacy := `{"version": 2, "seq": 1, "entries": [{"id": "` + old.ID + `", "severity": "Blocking", "anchor": "a.go:1", "text": "the loop never ends",
		"keys": ["[Blocking] a.go:1"], "source": "code-roast", "owner": "code", "status": "open",
		"history": [{"seq": 1, "round": 1, "source": "code-roast", "event": "merged", "severity": "Blocking"}]}],
		"rounds": [], "counts": {}}`
	l, err := Parse(legacy)
	if err != nil {
		t.Fatal(err)
	}
	if e, ok := l.Entry(old.ID); !ok || e.Ref() != old.ID {
		t.Fatalf("legacy entry %s does not resolve (%+v)", old.ID, e)
	}
	l = l.Merge(SourceCodeRoast, 2, []Finding{old, roastIn("b.go:2", "a new defect", "Should-fix")})
	if len(l.Entries) != 2 || l.Entries[0].ID != old.ID || l.Entries[1].ID != "F1" {
		t.Errorf("entries %q, want the legacy entry kept and F1 minted", []string{l.Entries[0].ID, l.Entries[len(l.Entries)-1].ID})
	}
	if n := len(mustEntry(t, l, old.ID).History); n != 2 {
		t.Errorf("the re-report did not merge into the legacy entry: %d events", n)
	}
}

// The finding, round item and amend item grammars against the engine's
// hostile corpus (form adoption, sw-nnj7).
func TestFindingGrammarsCorpus(t *testing.T) { formtest.CorpusTest(t) }
