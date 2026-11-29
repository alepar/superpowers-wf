package superauto

import (
	"encoding/json"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

type (
	resultAsk      struct{}
	resultAccepted struct{}
	resultDead     struct{}
)

// resultAccepts submits sample (as the agent would write it) once at a one-step
// definition carrying check, and reports whether the engine accepted it. A
// refused submission spends the attempt and the retry budget (none), then
// ends in resultDead.
func resultAccepts[T any](t *testing.T, check wf.Check[T], sample any) bool {
	t.Helper()
	d := wf.New("result-check")
	a := wf.NewAgent[resultAsk, T](d)
	ok := wf.NewTerminal[resultAccepted](d, wf.Success)
	dead := wf.NewTerminal[resultDead](d, wf.Stopped)
	toOK := a.To(ok, "accepted")
	a.Spec(wf.PromptText("answer"), wf.Retry[resultAsk](wf.Const(0), a.To(dead, "refused")), check)
	a.Route(func(T, wf.Ctx) wf.Edge[resultAsk] { return toOK }, toOK)
	tr := wftest.New(d).Run(wftest.SubmitAt("resultAsk", sample))
	switch tr.Terminal() {
	case "resultAccepted":
		return true
	case "resultDead":
		return false
	}
	t.Fatalf("unexpected terminal %q, route %v", tr.Terminal(), tr.Route())
	return false
}

// resultCase is one kind: a valid sample, the same sample with a required field
// missing and with a value outside a closed enum.
type resultCase struct {
	name                 string
	accepts              func(t *testing.T, sample any) bool
	valid, missing, enum string
}

func TestTypedAgentResults(t *testing.T) {
	t.Parallel()
	cases := []resultCase{
		{"RoastReportResult", func(t *testing.T, s any) bool { return resultAccepts(t, RoastReportResultCheck, s) },
			`{"verdict":"Blocking","qualifiers":[],"confirmed":[{"severity":"Blocking","location":"a.go:1","claim":"c","evidence":"not checked: no network"}],"rejected":["b.go:2 \u2014 x: refuted"],"nits":[],"escalations":[],"seatAgreement":"3/3","notes":"free prose"}`,
			`{"verdict":"Blocking","qualifiers":[],"confirmed":[],"seatAgreement":"3/3"}`,
			`{"verdict":"Blocking","qualifiers":[],"confirmed":[{"severity":"Critical","location":"a.go:1","claim":"c","evidence":"e"}],"rejected":[],"nits":[],"escalations":[],"seatAgreement":"3/3"}`},
		{"RoastTriageResult", func(t *testing.T, s any) bool { return resultAccepts(t, RoastTriageResultCheck, s) },
			`{"lanes":["security"],"domains":[],"notes":"n"}`,
			`{"domains":[]}`,
			`{"lanes":["no-such-lane"],"domains":[]}`},
		{"RoastDedupeGroups", func(t *testing.T, s any) bool { return resultAccepts(t, RoastDedupeGroupsCheck, s) },
			`{"groups":[{"ids":[0,1],"suggestedSeverity":"Nit","rank":1}],"notes":"n"}`,
			`{}`,
			`{"groups":[{"ids":[0],"suggestedSeverity":"Huge","rank":1}]}`},
		{"StepBackResult", func(t *testing.T, s any) bool { return resultAccepts(t, StepBackResultCheck, s) },
			`{"decision":"redesign","triggers":["recurrence"],"target":"t","summary":"s","pattern":"p","clusters":[{"id":"c1","members":["r1.1"],"rule":"r"}],"redesign":{"changes":"x","to":"y","dissolves":[],"remains":[],"scope":"inside","recommendation":"z","localAlternative":"patch y"},"notes":"n"}`,
			`{"decision":"local","triggers":[],"summary":"s","pattern":"none","clusters":[]}`,
			`{"decision":"patch","triggers":[],"target":"t","summary":"s","pattern":"none","clusters":[]}`},
		{"ScopeFilterResult", func(t *testing.T, s any) bool { return resultAccepts(t, ScopeFilterResultCheck, s) },
			`{"findings":[{"id":"r1.1","disposition":"punch-list","reason":"r","clusterOverride":"o"}],"notes":"n"}`,
			`{"notes":"n"}`,
			`{"findings":[{"id":"r1.1","disposition":"later","reason":"r"}]}`},
		{"CoverageCanonResult", func(t *testing.T, s any) bool { return resultAccepts(t, CoverageCanonResultCheck, s) },
			`{"requirements":[{"id":"R1","text":"t"}],"notes":"n"}`,
			`{}`,
			`{"requirements":[{"id":"X1","text":"t"}]}`},
		{"CoverageReviewResult", func(t *testing.T, s any) bool { return resultAccepts(t, CoverageReviewResultCheck, s) },
			`{"requirements":[{"id":"R1","tasks":[]},{"id":"R-new","text":"t","tasks":["bd-1"]}],"findings":[{"type":"GAP","requirement":"R1","evidence":"not checked: spec absent","proposedFix":"f"}],"needsSpec":[],"notes":"n"}`,
			`{"requirements":[],"findings":[]}`,
			`{"requirements":[],"findings":[{"type":"NOTE","requirement":"R1","evidence":"e","proposedFix":"f"}],"needsSpec":[]}`},
		{"CoverageUnionResult", func(t *testing.T, s any) bool { return resultAccepts(t, CoverageUnionResultCheck, s) },
			`{"valid":2,"findings":[{"type":"ORPHAN","label":"bd-2","evidence":"e","proposedFix":"f"},{"type":"flag-sweep","label":"bd-3","evidence":"precheck: flag-sweep bd-3 x","proposedFix":"f"}],"notes":"n"}`,
			`{"valid":2}`,
			`{"valid":2,"findings":[{"type":"gap","label":"bd-2","evidence":"e","proposedFix":"f"}]}`},
	}
	md := "# Report\n\n## Confirmed findings\n- [Blocking] a.go:1 — c\n"
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if !c.accepts(t, json.RawMessage(c.valid)) {
				t.Errorf("valid sample refused")
			}
			if c.accepts(t, json.RawMessage(c.missing)) {
				t.Errorf("missing required field accepted")
			}
			if c.accepts(t, json.RawMessage(c.enum)) {
				t.Errorf("out-of-enum value accepted")
			}
			if c.accepts(t, md) {
				t.Errorf("markdown string accepted")
			}
		})
	}
}

func TestCheckStatedNotChecked(t *testing.T) {
	t.Parallel()
	for _, v := range []string{"", "not checked", "not checked:", "not checked: ", "not checked because"} {
		if err := checkStated("f", v); err == nil {
			t.Errorf("%q accepted", v)
		}
	}
	for _, v := range []string{"saw it", "not checked: no network"} {
		if err := checkStated("f", v); err != nil {
			t.Errorf("%q refused: %v", v, err)
		}
	}
}

func TestResultsInventoryComment(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("results.go")
	if err != nil {
		t.Fatal(err)
	}
	b := string(raw)
	for _, want := range []string{"never scrape agent", "one struct here", "findings-ledger --keys", "coordinator-subagents.md", "tinycalc.go", "testdata/skills", "skillsroot_test.go", "report-status extract",
		"RoastReportResult", "RoastTriageResult", "RoastDedupeGroups", "StepBackResult", "ScopeFilterResult", "CoverageCanonResult", "CoverageReviewResult", "CoverageUnionResult"} {
		if !strings.Contains(b, want) {
			t.Errorf("inventory comment lacks %q", want)
		}
	}
}

// Two confirmed findings with the same `[SEV] <location>` key are refused: the
// key is the identity the ledger, the scope filter and Readiness carry.
func TestRoastReportRejectsDuplicateKeys(t *testing.T) {
	t.Parallel()
	a := ReportFinding{Severity: "Blocking", Location: "a.go:1", Claim: "one", Evidence: "e"}
	b := ReportFinding{Severity: "Blocking", Location: " a.go:1 ", Claim: "two", Evidence: "e"}
	err := checkRoastReport(roastResult("Blocking", nil, a, b))
	if err == nil || !strings.Contains(err.Error(), "[Blocking] a.go:1") {
		t.Fatalf("duplicate key: err %v, want a refusal naming the key", err)
	}
	other := ReportFinding{Severity: "Should-fix", Location: "a.go:1", Claim: "three", Evidence: "e"}
	if err := checkRoastReport(roastResult("Blocking", nil, a, other)); err != nil {
		t.Errorf("same location, different severity is a different key: %v", err)
	}
}

// An entry of a roast report's string lists that folds to nothing is refused at
// submission: it would render as an empty list item, which report-verdict
// --complete refuses for the whole report (sw-gkzb).
func TestRoastReportRefusesEmptyListEntries(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		set  func(*RoastReportResult, []string)
	}{
		{"rejected", func(r *RoastReportResult, v []string) { r.Rejected = v }},
		{"nits", func(r *RoastReportResult, v []string) { r.Nits = v }},
		{"escalations", func(r *RoastReportResult, v []string) { r.Escalations = v }},
		{"priorHistory", func(r *RoastReportResult, v []string) { r.PriorHistory = v }},
	} {
		r := roastResult("clean", nil)
		c.set(&r, []string{"kept", " \n\t "})
		if err := checkRoastReport(r); err == nil || !strings.Contains(err.Error(), c.name+" 1 is empty") {
			t.Errorf("%s: err %v, want a refusal naming %s 1", c.name, err, c.name)
		}
		c.set(&r, []string{"kept", "\x00"})
		if err := checkRoastReport(r); err != nil {
			t.Errorf("%s: a NUL entry renders as U+FFFD, not empty: %v", c.name, err)
		}
	}
}

func gapReview(findings ...CoverageFinding) CoverageReviewResult {
	return CoverageReviewResult{
		Requirements: []CoverageMapping{{ID: "R2", Tasks: []string{}}},
		Findings:     findings, NeedsSpec: []string{},
	}
}

func TestCoverageFindingTypedIDs(t *testing.T) {
	t.Parallel()
	gap := func(f CoverageFinding) CoverageFinding {
		f.Type, f.Evidence, f.ProposedFix = "GAP", "e", "f"
		return f
	}
	if err := checkCoverageReview(gapReview(gap(CoverageFinding{Requirement: "R2", Label: "any words"}))); err != nil {
		t.Errorf("requirement R2 with a label refused: %v", err)
	}
	err := checkCoverageReview(gapReview(gap(CoverageFinding{Label: "R2 is not delivered"})))
	if err == nil || !strings.Contains(err.Error(), `"requirement": "R2"`) {
		t.Errorf("prose-only label with R2 unmapped: %v", err)
	}
	// A baseline row alone does not cover an unmapped requirement.
	if err := checkCoverageReview(gapReview(gap(CoverageFinding{BaselineRow: "B1"}))); err == nil {
		t.Errorf("baselineRow-only GAP accepted for unmapped R2")
	}
	for name, f := range map[string]CoverageFinding{
		"malformed requirement": {Requirement: "R-2"},
		"lowercase requirement": {Requirement: "r2"},
		"malformed baselineRow": {Requirement: "R2", BaselineRow: "row1"},
	} {
		if err := checkCoverageFindings([]CoverageFinding{gap(f)}, coverageFindingTypes); err == nil {
			t.Errorf("%s accepted", name)
		}
	}
	err = checkCoverageFindings([]CoverageFinding{gap(CoverageFinding{})}, coverageFindingTypes)
	if err == nil || !strings.Contains(err.Error(), "requirement") || !strings.Contains(err.Error(), "baselineRow") ||
		!strings.Contains(err.Error(), "label") || !strings.Contains(err.Error(), "no longer a field") {
		t.Errorf("empty finding reason: %v", err)
	}
}

func TestCoverageFindingSubjectSlot(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		f    CoverageFinding
		want string
	}{
		{CoverageFinding{Requirement: "R2", BaselineRow: "B1", Label: "cross-platform terminal"}, "R2 / B1 / cross-platform terminal"},
		{CoverageFinding{BaselineRow: "B3", Label: "login on a fresh install"}, "B3 / login on a fresh install"},
		{CoverageFinding{Label: "spw-x.2 has no edge to spw-x.1"}, "spw-x.2 has no edge to spw-x.1"},
		{CoverageFinding{BaselineRow: "B3"}, "B3"},
	} {
		if got := c.f.subject(); got != c.want {
			t.Errorf("subject() = %q, want %q", got, c.want)
		}
	}
	// Two requirement GAPs on one row (R2 / B1, R5 / B1) and two GAPs on one
	// requirement (B1, B3) are distinct identities.
	seen := map[string]bool{}
	for _, f := range []CoverageFinding{
		{Requirement: "R2", BaselineRow: "B1"}, {Requirement: "R5", BaselineRow: "B1"},
		{Requirement: "R2", BaselineRow: "B3"}, {BaselineRow: "B1"},
	} {
		f.Type, f.Evidence, f.ProposedFix = "GAP", "e", "f"
		line := renderCoverageFindingLines([]CoverageFinding{f})
		if seen[line] {
			t.Errorf("identity collapsed: %q", line)
		}
		seen[line] = true
	}
	if len(seen) != 4 {
		t.Errorf("distinct identities = %d, want 4", len(seen))
	}
	if got := renderCoverageFindingLines([]CoverageFinding{{Type: "GAP", Requirement: "R2", BaselineRow: "B1", Label: "x", Evidence: "ev", ProposedFix: "fx"}}); got != "GAP · R2 / B1 / x · ev | fix: fx\n" {
		t.Errorf("rendered line %q", got)
	}
}

// Each pattern tag equals its validator's regex, so the schema shown to the
// agent and the check cannot drift.
func TestCoveragePatternTagsMatchValidators(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		typ   reflect.Type
		field string
		re    *regexp.Regexp
	}{
		{reflect.TypeOf(CoverageFinding{}), "Requirement", requirementIDRE},
		{reflect.TypeOf(CoverageFinding{}), "BaselineRow", baselineRowIDRE},
		{reflect.TypeOf(CoverageMapping{}), "ID", mappingIDRE},
		{reflect.TypeOf(CoverageRequirement{}), "ID", requirementIDRE},
	} {
		f, _ := c.typ.FieldByName(c.field)
		if got := f.Tag.Get("pattern"); got != c.re.String() {
			t.Errorf("%s.%s pattern %q, validator %q", c.typ.Name(), c.field, got, c.re.String())
		}
	}
}
