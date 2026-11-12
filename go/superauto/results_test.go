package superauto

import (
	"encoding/json"
	"os"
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
// refused submission spends the retry budget (none) and ends in resultDead.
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
			`{"decision":"redesign","triggers":["recurrence"],"summary":"s","pattern":"p","clusters":[{"id":"c1","members":["r1 [Blocking] a.go"],"rule":"r"}],"redesign":{"changes":"x","to":"y","dissolves":[],"remains":[],"scope":"inside","recommendation":"z"},"notes":"n"}`,
			`{"decision":"local","triggers":[],"pattern":"none","clusters":[]}`,
			`{"decision":"patch","triggers":[],"summary":"s","pattern":"none","clusters":[]}`},
		{"ScopeFilterResult", func(t *testing.T, s any) bool { return resultAccepts(t, ScopeFilterResultCheck, s) },
			`{"findings":[{"key":"[Nit] a.go","disposition":"punch-list","reason":"r","clusterOverride":"o"}],"notes":"n"}`,
			`{"notes":"n"}`,
			`{"findings":[{"key":"[Nit] a.go","disposition":"later","reason":"r"}]}`},
		{"CoverageCanonResult", func(t *testing.T, s any) bool { return resultAccepts(t, CoverageCanonResultCheck, s) },
			`{"requirements":[{"id":"R1","text":"t"}],"notes":"n"}`,
			`{}`,
			`{"requirements":[{"id":"X1","text":"t"}]}`},
		{"CoverageReviewResult", func(t *testing.T, s any) bool { return resultAccepts(t, CoverageReviewResultCheck, s) },
			`{"requirements":[{"id":"R1","tasks":[]},{"id":"R-new","text":"t","tasks":["bd-1"]}],"findings":[{"type":"GAP","subject":"R1","evidence":"not checked: spec absent","proposedFix":"f"}],"needsSpec":[],"notes":"n"}`,
			`{"requirements":[],"findings":[]}`,
			`{"requirements":[],"findings":[{"type":"NOTE","subject":"R1","evidence":"e","proposedFix":"f"}],"needsSpec":[]}`},
		{"CoverageUnionResult", func(t *testing.T, s any) bool { return resultAccepts(t, CoverageUnionResultCheck, s) },
			`{"valid":2,"findings":[{"type":"ORPHAN","subject":"bd-2","evidence":"e","proposedFix":"f"},{"type":"flag-sweep","subject":"bd-3","evidence":"precheck: flag-sweep bd-3 x","proposedFix":"f"}],"notes":"n"}`,
			`{"valid":2}`,
			`{"valid":2,"findings":[{"type":"gap","subject":"bd-2","evidence":"e","proposedFix":"f"}]}`},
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
	raw, err := os.ReadFile("results.go")
	if err != nil {
		t.Fatal(err)
	}
	b := string(raw)
	for _, want := range []string{"never scrape agent", "one struct here", "findings-ledger --keys", "coordinator-card.md", "tinycalc.go", "testdata/skills", "skillsroot_test.go", "report-status extract",
		"RoastReportResult", "RoastTriageResult", "RoastDedupeGroups", "StepBackResult", "ScopeFilterResult", "CoverageCanonResult", "CoverageReviewResult", "CoverageUnionResult"} {
		if !strings.Contains(b, want) {
			t.Errorf("inventory comment lacks %q", want)
		}
	}
}

// Two confirmed findings with the same `[SEV] <location>` key are refused: the
// key is the identity the ledger, the scope filter and Readiness carry.
func TestRoastReportRejectsDuplicateKeys(t *testing.T) {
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
