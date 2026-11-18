package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// B3 at offer 246 (fanout sweep, fo2-golden-b3 probe 0005): the flash
// CoverageDisposition child abandoned with "scopeDecision missing for
// r1/GAP/B12", although the decisions file held that identity with
// scopeDecision "park"; the prompt told it a missing decision stops the
// application. The prompt now names the exact lookup, and its command finds
// the recorded decision; a decision that is truly absent degrades instead of
// abandoning, which is what golden returned ({treeChanged:false, degraded:true}).
func TestCoverageDispositionDecisionLookupFromB3(t *testing.T) {
	raw, err := os.ReadFile("testdata/replay/b3-coverage-disposition.json")
	if err != nil {
		t.Fatal(err)
	}
	var rec struct {
		Decisions string `json:"decisions"`
		Request   struct {
			ScopeIdentity string `json:"scopeIdentity"`
		} `json:"request"`
		Golden coverageApplied `json:"golden"`
	}
	if err := json.Unmarshal(raw, &rec); err != nil {
		t.Fatal(err)
	}
	prompt, err := os.ReadFile("../../skills/super-design/coverage-disposition-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	text := string(prompt)
	m := regexp.MustCompile("`(jq -rs --arg id '<scopeIdentity>' --arg kind '<kind>' [^`]+)`").FindStringSubmatch(text)
	if m == nil {
		t.Fatal("the prompt names no decision lookup command")
	}
	// A path with a space: the command quotes its file argument.
	dir := filepath.Join(t.TempDir(), "run records")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(dir, "design-scope-decisions.jsonl")
	lookup := func(lines, identity, kind string) string {
		t.Helper()
		if err := os.WriteFile(file, []byte(lines), 0o644); err != nil {
			t.Fatal(err)
		}
		cmd := strings.NewReplacer("<scopeIdentity>", identity, "<kind>", kind, "[DECISIONS_FILE]", file).Replace(m[1])
		out, err := exec.Command("bash", "-c", cmd).Output()
		if err != nil {
			t.Fatalf("%s: %v", cmd, err)
		}
		return strings.TrimSpace(string(out))
	}
	line := func(id string, decision any) string {
		b, _ := json.Marshal(map[string]any{"id": id, "record": map[string]any{"scopeIdentity": id, "scopeDecision": decision}})
		return string(b) + "\n"
	}
	for _, tc := range []struct {
		name, lines, id, kind, want string
	}{
		{"B3 recorded park", rec.Decisions, rec.Request.ScopeIdentity, "GAP", "park"},
		{"absent identity", rec.Decisions, "r1/GAP/B99", "GAP", ""},
		{"the last record wins", line("r1/GAP/B1", "park") + line("r1/GAP/B1", "stop"), "r1/GAP/B1", "GAP", "stop"},
		{"ORPHAN apply", line("r1/ORPHAN/t1", "apply"), "r1/ORPHAN/t1", "ORPHAN", "apply"},
		{"a GAP answer on an ORPHAN", line("r1/ORPHAN/t1", "park"), "r1/ORPHAN/t1", "ORPHAN", ""},
		{"multiline invalid then park", line("r1/GAP/B1", "invalid\npark"), "r1/GAP/B1", "GAP", ""},
		{"multiline invalid then apply", line("r1/ORPHAN/t1", "x\napply"), "r1/ORPHAN/t1", "ORPHAN", ""},
		{"a non-string decision", line("r1/GAP/B1", map[string]any{"park": true}), "r1/GAP/B1", "GAP", ""},
	} {
		if got := lookup(tc.lines, tc.id, tc.kind); got != tc.want {
			t.Errorf("%s: lookup %q, want %q", tc.name, got, tc.want)
		}
	}
	// Absent means degrade, never abandon or stop.
	if strings.Contains(text, "stops this application") || !strings.Contains(text, "do not abandon") || !strings.Contains(text, "requirement unmet — <row id>: <reason>; scope decision missing for <scopeIdentity>; evidence:") {
		t.Error("the prompt does not say a missing decision degrades without abandoning")
	}
	// An ORPHAN retain without a justification degrades too: the task is
	// kept, nothing is invented, the run is never abandoned.
	if strings.Contains(text, "stop without inventing") || !strings.Contains(text, "retain without justification for <scopeIdentity>") {
		t.Error("ORPHAN retain without a justification does not degrade")
	}
	if rec.Golden.TreeChanged || !rec.Golden.Degraded {
		t.Errorf("fixture golden output %+v", rec.Golden)
	}
}

// F3 review: a degraded GAP's ledger line keeps the unmet row visible. The
// check accepts the line the prompt prescribes for B3's identity and refuses
// one with only the lookup diagnostic, or a missing decision without the
// request's evidence.
func TestDegradedGapLedgerLineFromB3(t *testing.T) {
	sel := coverageScopeSelection{Round: 1, Identity: "r1/GAP/B12", Request: coverageScopeRequest{Kind: "GAP", Subject: "B12",
		Evidence: "R12/B12 states background research is in docs/research/terminal-film/report.md.\nMore detail."}}
	prescribed := "L7 · r1 · GAP · B12 · degraded — requirement unmet — B12: no production task delivers it; scope decision missing for r1/GAP/B12; evidence: R12/B12 states background research is in docs/research/terminal-film/report.md."
	for _, tc := range []struct {
		name, ledger string
		ok           bool
	}{
		{"prescribed line", "L6 · r1 · ORPHAN · t2 · applied — x treeChanged=true\n" + prescribed + " treeChanged=false\n", true},
		{"diagnostic only", "L7 · r1 · GAP · B12 · degraded — scope decision missing for r1/GAP/B12\n", false},
		{"missing decision without evidence", "L7 · r1 · GAP · B12 · degraded — requirement unmet — B12: x; scope decision missing for r1/GAP/B12\n", false},
		{"park on a degraded union", "L7 · r1 · GAP · B12 · escalated — requirement unmet — B12: no production task\n", true},
		{"no line", "", false},
		// Final review: a replay that starts with d4c45110's diagnostic-only
		// row is refused until the one ledger-only correction (same ledger
		// id, the full line) is appended; the latest row is the one read.
		{"replay: the old row alone", "L7 · r1 · GAP · B12 · degraded — scope decision missing for r1/GAP/B12 treeChanged=false\n", false},
		{"replay: the old row, then its correction", "L7 · r1 · GAP · B12 · degraded — scope decision missing for r1/GAP/B12 treeChanged=false\n" + prescribed + " treeChanged=false\n", true},
		{"unmet without a reason", "L7 · r1 · GAP · B12 · degraded — requirement unmet — B12:\n", false},
		{"another row quoting B12", "L8 · r1 · GAP · B13 · escalated — requirement unmet — B13: x; see L7 · r1 · GAP · B12 · escalated — requirement unmet — B12: y\n", false},
		{"escalated stop", "L7 · r1 · GAP · B12 · escalated — requirement unmet — B12: no production task; stopped for human scope amendment treeChanged=false\n", true},
	} {
		if err := checkDegradedGapLedger(sel, tc.ledger); (err == nil) != tc.ok {
			t.Errorf("%s: %v", tc.name, err)
		}
	}
	prompt, err := os.ReadFile("../../skills/super-design/coverage-disposition-prompt.md")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(prompt), "append exactly one corrected row with the same ledger id") || !strings.Contains(string(prompt), "Never change a bead or the spec for it") {
		t.Error("the prompt does not allow the ledger-only correction of an incomplete degraded row")
	}
	if err := checkDegradedGapLedger(coverageScopeSelection{Request: coverageScopeRequest{Kind: "ORPHAN"}}, ""); err != nil {
		t.Errorf("an ORPHAN is not checked: %v", err)
	}
}
