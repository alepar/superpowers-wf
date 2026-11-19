package superauto

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// scopeDecisionJQRead runs the original read, `jq -rs --arg id ID --arg kind
// KIND scopeDecisionJQ FILE`, over history: what the agent saw. A jq error
// printed nothing.
func scopeDecisionJQRead(t *testing.T, history, id, kind string) string {
	t.Helper()
	if _, err := exec.LookPath("jq"); err != nil {
		t.Fatal("jq is required: the decision table is checked against the original jq read")
	}
	file := filepath.Join(t.TempDir(), "design-scope-decisions.jsonl")
	if err := os.WriteFile(file, []byte(history), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := exec.Command("jq", "-rs", "--arg", "id", id, "--arg", "kind", kind, scopeDecisionJQ, file).Output()
	if err != nil {
		return ""
	}
	return strings.TrimSpace(string(out))
}

// B3 at offer 246 (fanout sweep, fo2-golden-b3 probe 0005): the flash
// CoverageDisposition child abandoned with "scopeDecision missing for
// r1/GAP/B12", although the decisions file held that identity with
// scopeDecision "park"; the prompt told it a missing decision stops the
// application. The workflow now reads the decision (scopeDecisionFor, the
// CoverageDecisionRead compute) and hands it to the step, so no agent runs a
// read a permission checker cannot match (the jq command it replaces); a
// decision that is truly absent degrades instead of abandoning, which is what
// golden returned ({treeChanged:false, degraded:true}).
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
	if !strings.Contains(text, "{{SCOPE_DECISION}}") || strings.Contains(text, "jq ") || strings.Contains(text, "[DECISIONS_FILE]") {
		t.Fatal("the prompt does not take the decision as the workflow's input, or still prescribes a read")
	}
	line := func(id string, decision any) string {
		b, _ := json.Marshal(map[string]any{"id": id, "record": map[string]any{"scopeIdentity": id, "scopeDecision": decision}})
		return string(b) + "\n"
	}
	park := `{"id":"row","record":{"scopeDecision":"park"}}` + "\n"
	// Each case is run through the original jq read (scopeDecisionJQ, as the
	// prompt prescribed it) and through scopeDecisionFor: both must give want,
	// so the Go selector cannot drift from the filter it replaces.
	for _, tc := range []struct {
		name, lines, id, kind, want string
	}{
		{"B3 recorded park", rec.Decisions, rec.Request.ScopeIdentity, "GAP", "park"},
		{"absent identity", rec.Decisions, "r1/GAP/B99", "GAP", ""},
		{"no history", "", "row", "GAP", ""},
		{"whitespace only", " \n\n", "row", "GAP", ""},
		{"the last record wins", line("r1/GAP/B1", "park") + line("r1/GAP/B1", "stop"), "r1/GAP/B1", "GAP", "stop"},
		{"ORPHAN apply", line("r1/ORPHAN/t1", "apply"), "r1/ORPHAN/t1", "ORPHAN", "apply"},
		{"a GAP answer on an ORPHAN", line("r1/ORPHAN/t1", "park"), "r1/ORPHAN/t1", "ORPHAN", ""},
		{"multiline invalid then park", line("r1/GAP/B1", "invalid\npark"), "r1/GAP/B1", "GAP", ""},
		{"a non-string decision", line("r1/GAP/B1", map[string]any{"park": true}), "r1/GAP/B1", "GAP", ""},
		{"upper-case keys", `{"ID":"row","RECORD":{"SCOPEDECISION":"stop"}}` + "\n", "row", "GAP", ""},
		{"upper-case decision key", `{"id":"row","record":{"SCOPEDECISION":"stop"}}` + "\n", "row", "GAP", ""},
		{"upper-case record key", `{"id":"row","RECORD":{"scopeDecision":"stop"}}` + "\n", "row", "GAP", ""},
		{"malformed ORPHAN apply", `{"ID":"t1","record":{"scopeDecision":"apply"}}` + "\n", "t1", "ORPHAN", ""},
		{"an upper-case id value", park, "ROW", "GAP", ""},
		{"a numeric id before a valid record", `{"id":5}` + "\n" + park, "row", "GAP", "park"},
		{"a numeric id equal in text", `{"id":12,"record":{"scopeDecision":"park"}}` + "\n", "12", "GAP", ""},
		{"a null value before a valid record", "null\n" + park, "row", "GAP", "park"},
		{"a number value", "5\n" + park, "row", "GAP", ""},
		{"a string value", `"x"` + "\n" + park, "row", "GAP", ""},
		{"an array value", "[1]\n" + park, "row", "GAP", ""},
		{"a boolean value", "true\n" + park, "row", "GAP", ""},
		{"a string record", `{"id":"row","record":"park"}` + "\n", "row", "GAP", ""},
		{"a null record", `{"id":"row","record":null}` + "\n", "row", "GAP", ""},
		{"a missing record", `{"id":"row"}` + "\n", "row", "GAP", ""},
		{"a numeric decision", `{"id":"row","record":{"scopeDecision":5}}` + "\n", "row", "GAP", ""},
		{"a false decision", `{"id":"row","record":{"scopeDecision":false}}` + "\n", "row", "GAP", ""},
		{"a null decision", `{"id":"row","record":{"scopeDecision":null}}` + "\n", "row", "GAP", ""},
		{"a later invalid record overrides", park + `{"id":"row","record":{"scopeDecision":5}}` + "\n", "row", "GAP", ""},
		{"duplicate decision keys: the last", `{"id":"row","record":{"scopeDecision":"stop","scopeDecision":"park"}}` + "\n", "row", "GAP", "park"},
		{"duplicate id keys: the last", `{"id":"other","id":"row","record":{"scopeDecision":"park"}}` + "\n", "row", "GAP", "park"},
		{"two values on one line", `{"id":"row","record":{"scopeDecision":"park"}}{"id":"row","record":{"scopeDecision":"stop"}}` + "\n", "row", "GAP", "stop"},
		{"a pretty-printed record", "{\n  \"id\": \"row\",\n  \"record\": {\n    \"scopeDecision\": \"park\"\n  }\n}\n", "row", "GAP", "park"},
		{"an escaped decision", `{"id":"row","record":{"scopeDecision":"park"}}` + "\n", "row", "GAP", "park"},
		{"invalid syntax", park + "{not json\n", "row", "GAP", ""},
		{"trailing garbage", park + "]\n", "row", "GAP", ""},
		// jq rejects a high surrogate escape not followed by a low one,
		// anywhere in the history; Go alone would read U+FFFD and consent.
		{"a lone high surrogate", `{"id":"r1/ORPHAN/t1","record":{"scopeDecision":"apply","evidence":"\uD800"}}` + "\n", "r1/ORPHAN/t1", "ORPHAN", ""},
		{"a high surrogate before a non-surrogate", `{"id":"t1","record":{"scopeDecision":"apply","evidence":"\uD800\u0041"}}` + "\n", "t1", "ORPHAN", ""},
		{"a high surrogate before text", `{"id":"t1","record":{"scopeDecision":"apply","evidence":"\uD800x"}}` + "\n", "t1", "ORPHAN", ""},
		{"two high surrogates", `{"id":"t1","record":{"scopeDecision":"apply","evidence":"\uD800\uD800"}}` + "\n", "t1", "ORPHAN", ""},
		{"a lone high surrogate in another record", `{"id":"t1","record":{"scopeDecision":"apply"}}` + "\n" + `{"x":"\uD800"}` + "\n", "t1", "ORPHAN", ""},
		{"a lone high surrogate in a key", `{"\uD800":1,"id":"t1","record":{"scopeDecision":"apply"}}` + "\n", "t1", "ORPHAN", ""},
		{"a surrogate pair", `{"id":"t1","record":{"scopeDecision":"apply","evidence":"\uD83D\uDE00 \uDBFF\uDFFF"}}` + "\n", "t1", "ORPHAN", "apply"},
		{"a lone low surrogate", `{"id":"t1","record":{"scopeDecision":"apply","evidence":"\uDC00"}}` + "\n", "t1", "ORPHAN", "apply"},
		{"an escaped backslash before uD800", `{"id":"t1","record":{"scopeDecision":"apply","evidence":"\\uD800"}}` + "\n", "t1", "ORPHAN", "apply"},
		{"raw invalid UTF-8", "{\"id\":\"t1\",\"record\":{\"scopeDecision\":\"apply\",\"e\":\"\xff\"}}\n", "t1", "ORPHAN", "apply"},
		{"a kind mismatch", park, "row", "ORPHAN", ""},
		{"an unknown kind", park, "row", "OTHER", ""},
	} {
		if got := scopeDecisionJQRead(t, tc.lines, tc.id, tc.kind); got != tc.want {
			t.Errorf("%s: jq %q, want %q", tc.name, got, tc.want)
		}
		if got := scopeDecisionFor(tc.lines, tc.id, tc.kind); got != tc.want {
			t.Errorf("%s: scopeDecisionFor %q, want %q (jq's)", tc.name, got, tc.want)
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
