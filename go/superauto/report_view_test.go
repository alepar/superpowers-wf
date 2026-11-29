package superauto

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
)

// viewCase is one rendered report: its markdown and its view.
type viewCase struct {
	name, base string // base: the report's file name
	md         string
	view       ReportView
}

func finalReviewCase(name string, r FinalReview) viewCase {
	md, v := finalReviewDoc(r)
	return viewCase{name: name, base: "final-review-inv-1.md", md: md, view: v}
}

func roastCase(name string, r RoastReportResult, h RoastReportHeader, cov *RoastCoverage, items []RoastProvenanceItem) viewCase {
	md, v := roastReportDoc(r, h)
	if cov != nil {
		if s, ok := roundProvenanceSection(*cov, items); ok {
			var b strings.Builder
			s.write(&b)
			md += b.String()
			v.Sections = append(v.Sections, viewSections([]viewList{s})...)
		}
	}
	return viewCase{name: name, base: "s-roast-code-1.md", md: md, view: v}
}

// viewCorpus is every renderer fixture: the report shapes the renderers
// produce, and each text field carrying every hostile input (one report per
// field, one finding or entry per input).
func viewCorpus() []viewCase {
	vals := hostileInputs(true)
	finding := func(sev, title, path, detail string) ReviewFinding {
		return ReviewFinding{Severity: ReviewSeverity(sev), Path: repoPath(path), Title: title, Detail: detail}
	}
	cases := []viewCase{
		finalReviewCase("final/clean", archiveReview(cleanReview())),
		finalReviewCase("final/findings", archiveReview(FinalReview{
			Checks:   []ReviewCheck{{Name: "suite", Result: "pass"}, {Name: "live smoke", Result: "not checked: no network"}, {Name: "fuzz", Result: "fail"}},
			Findings: []ReviewFinding{finding(SeverityBlocking, "broken seam", "a.go", "x"), finding(SeverityShouldFix, "leak", "b/c.go", "y"), finding(SeverityNit, "naming", "d.go", "z")},
		})),
		finalReviewCase("final/no-checks-not-ready", FinalReview{ReadyReasons: []string{"suite red", "acceptance pending"}}),
		finalReviewCase("final/advisory", FinalReview{ObligationMode: true, Ready: false, ReadyReasons: []string{"r"},
			Findings: []ReviewFinding{finding(SeverityBlocking, "unbacked", "a.go", "d"), {Severity: SeverityBlocking, Path: repoPath("e.go"), Title: "backed", Detail: "d",
				Obligation: &Obligation{Requirement: "q", Failure: "f", DirectCheck: "c"}}}}),
		finalReviewCase("final/many", func() FinalReview {
			r := FinalReview{}
			for i := range 20 {
				r.Findings = append(r.Findings, finding(SeverityBlocking, fmt.Sprintf("finding %d %s", i, strings.Repeat("long ", 40)), "a.go", "d"))
				r.Checks = append(r.Checks, ReviewCheck{Name: fmt.Sprintf("check %d", i), Result: "not checked: " + strings.Repeat("why ", 50)})
			}
			return r
		}()),
	}
	roastFinding := func(sev, loc, claim, ev string) ReportFinding {
		return ReportFinding{Severity: RoastSeverity(sev), Location: loc, Claim: claim, Evidence: ev}
	}
	pr := RoastReportHeader{Mode: "code", Iteration: "2", Inputs: "abc1234 vs def5678", Profile: "tool", Coverage: "coverage: 3 lanes"}
	delta := "1 new confirmed (1 Blocking) · 2 carried (1 Blocking) · 0 resolved · 1 regressed (1 Blocking) · 0 punch-listed (open)"
	cases = append(cases,
		roastCase("roast/clean", RoastReportResult{Verdict: "clean", Nits: []string{"[suggested Nit] a.go:1 — x (unjudged)"}}, RoastReportHeader{Mode: "code", Iteration: "1"}, nil, nil),
		roastCase("roast/confirmed", RoastReportResult{Verdict: "Blocking", Qualifiers: []string{"low coverage", "panel-capped: 2 unjudged"}, Delta: delta,
			Confirmed: []ReportFinding{{Severity: "Blocking", Location: "a.go:1", Claim: "c1", Evidence: "e1", Votes: "3/3", FixShape: "guard it"}, roastFinding("Should-fix", "b.go:2 — c.go:3", "c2", "e2"), roastFinding("Nit", "d.go", "c3", "e3")},
			Rejected:  []string{"x.go — y: z"}, Escalations: []string{"needs a human"}, PriorHistory: []string{"F1 resolved"}, SeatAgreement: "3 of 3"}, pr, nil, nil),
		roastCase("roast/inputs-at", RoastReportResult{Verdict: "Blocking", Confirmed: []ReportFinding{roastFinding("Blocking", "a.go", "c", "e")}},
			RoastReportHeader{Mode: "pr", Iteration: "1", Inputs: "feature@0123abcd vs main@4567ef01"}, nil, nil),
		roastCase("roast/advisory", RoastReportResult{ObligationMode: true, Verdict: "Blocking", Confirmed: []ReportFinding{roastFinding("Blocking", "a.go", "c", "e"),
			{Severity: "Blocking", Location: "b.go", Claim: "c", Evidence: "e", Obligation: &Obligation{Requirement: "q", Failure: "f", DirectCheck: "c"}}}}, pr, nil, nil),
		roastCase("roast/provenance", RoastReportResult{Verdict: "Blocking", Confirmed: []ReportFinding{roastFinding("Blocking", "a.go", "c", "e")}}, pr,
			&RoastCoverage{Provenance: []RoastProvenanceRow{{Group: "G1", Provenance: ProvenanceRegression, Evidence: "seen in r1"}, {Group: "G2"}}, ReviewGaps: []string{"lane x lost"}},
			[]RoastProvenanceItem{{Group: "G1", Severity: "Blocking", Finding: RoastBlindFinding{Location: "a.go", Claim: "c"}}, {Group: "G2", Severity: "Nit", Finding: RoastBlindFinding{Location: "b.go", Claim: "d"}}}),
	)
	// The hostile set, one report per field.
	var checks []ReviewCheck
	var titles, details, paths []ReviewFinding
	var reasons []string
	var locs, claims, evs, votes []ReportFinding
	var texts, quals []string
	var prov []RoastProvenanceRow
	var provItems []RoastProvenanceItem
	for i, in := range vals {
		v := in.Value
		checks = append(checks, ReviewCheck{Name: v, Result: "pass"}, ReviewCheck{Name: fmt.Sprintf("c%d", i), Result: "not checked: " + v})
		titles = append(titles, finding(SeverityBlocking, v, "a.go", "d"))
		details = append(details, finding(SeverityShouldFix, "t", "a.go", v), finding(SeverityNit, "t", "a.go", v))
		if p, err := form.Parse[form.RepoPath]("dir/" + v); err == nil {
			paths = append(paths, ReviewFinding{Severity: SeverityBlocking, Path: p, Title: "t", Detail: "d"})
		}
		reasons = append(reasons, v)
		locs = append(locs, roastFinding("Blocking", v, "c", "e"))
		claims = append(claims, roastFinding("Should-fix", "a.go", v, "e"))
		evs = append(evs, roastFinding("Blocking", "a.go", "c", v))
		votes = append(votes, ReportFinding{Severity: "Nit", Location: "a.go", Claim: "c", Evidence: "e", Votes: v, FixShape: v})
		texts = append(texts, v)
		quals = append(quals, v)
		g := fmt.Sprintf("G%d", i+1)
		prov = append(prov, RoastProvenanceRow{Group: g, Provenance: ProvenanceEarlier, Evidence: v})
		provItems = append(provItems, RoastProvenanceItem{Group: g, Severity: "Blocking", Finding: RoastBlindFinding{Location: v, Claim: v}})
	}
	cases = append(cases,
		finalReviewCase("final/hostile-checks", FinalReview{Ready: true, Checks: checks}),
		finalReviewCase("final/hostile-titles", FinalReview{Findings: titles}),
		finalReviewCase("final/hostile-details", FinalReview{Findings: details}),
		finalReviewCase("final/hostile-paths", FinalReview{Findings: paths}),
		finalReviewCase("final/hostile-ready-reasons", FinalReview{ReadyReasons: reasons}),
		roastCase("roast/hostile-locations", RoastReportResult{Verdict: "Blocking", Confirmed: locs}, pr, nil, nil),
		roastCase("roast/hostile-claims", RoastReportResult{Verdict: "Should-fix", Confirmed: claims}, pr, nil, nil),
		roastCase("roast/hostile-evidence", RoastReportResult{Verdict: "Blocking", Confirmed: evs}, pr, nil, nil),
		roastCase("roast/hostile-votes", RoastReportResult{Verdict: "Nit", Confirmed: votes}, pr, nil, nil),
		roastCase("roast/hostile-lists", RoastReportResult{Verdict: "clean", Rejected: texts, Nits: texts, Escalations: texts, PriorHistory: texts}, pr, nil, nil),
		roastCase("roast/hostile-qualifiers", RoastReportResult{Verdict: "Blocking", Qualifiers: quals, Confirmed: []ReportFinding{roastFinding("Blocking", "a.go", "c", "e")}}, pr, nil, nil),
		roastCase("roast/hostile-provenance", RoastReportResult{Verdict: "Blocking", Confirmed: []ReportFinding{roastFinding("Blocking", "a.go", "c", "e")}}, pr,
			&RoastCoverage{Provenance: prov, ReviewGaps: texts}, provItems),
	)
	for _, in := range vals {
		cases = append(cases, roastCase("roast/hostile-header/"+in.Name, RoastReportResult{Verdict: "Blocking", Delta: in.Value + " · " + delta, Confirmed: []ReportFinding{roastFinding("Blocking", "a.go", "c", "e")}},
			RoastReportHeader{Mode: "code", Iteration: "2", Inputs: in.Value + " @0123abcd"}, nil, nil))
	}
	return cases
}

// TestReportViewReadsEqualMarkdownReads is 6d's gate: for every renderer
// fixture, report-verdict's default, --keys and --complete output and
// findings-ledger's round row read from the view equal what they read from the
// markdown alone.
func TestReportViewReadsEqualMarkdownReads(t *testing.T) {
	t.Parallel()
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node is not installed; report-verdict needs it")
	}
	rv, err := filepath.Abs("../../skills/super-code/scripts/report-verdict")
	if err != nil {
		t.Fatal(err)
	}
	fl, err := filepath.Abs("../../skills/super-design/scripts/findings-ledger")
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range viewCorpus() {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			// The same file name in two directories: one with the view, one without.
			mdOnly, withView := filepath.Join(dir, "md"), filepath.Join(dir, "view")
			for _, d := range []string{mdOnly, withView} {
				if err := os.MkdirAll(d, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(filepath.Join(d, c.base), []byte(c.md), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			if err := os.WriteFile(filepath.Join(withView, strings.TrimSuffix(c.base, ".md")+".view.json"), []byte(viewJSON(c.view)+"\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			// run returns a command's stdout, exit code and stderr. Stderr is reported only with a
			// failure: a refusal both sides share (an empty item, sw-gkzb) is expected and not noise
			// to read as a cause (sw-bk47).
			run := func(d string, name string, args ...string) (string, int, string) {
				cmd := exec.Command("bash", append([]string{name}, args...)...)
				cmd.Dir = d
				var out, stderr bytes.Buffer
				cmd.Stdout, cmd.Stderr = &out, &stderr
				err := cmd.Run()
				code := 0
				if e, ok := err.(*exec.ExitError); ok {
					code = e.ExitCode()
				} else if err != nil {
					t.Fatal(err)
				}
				return out.String(), code, stderr.String()
			}
			// Beside the view, the markdown is junk: an output equal to the
			// markdown's read proves the view was read.
			if err := os.WriteFile(filepath.Join(withView, c.base), []byte("junk\n"), 0o644); err != nil {
				t.Fatal(err)
			}
			for _, mode := range [][]string{{c.base}, {"--keys", c.base}, {"--complete", "--source", "s1", c.base}} {
				want, wc, werr := run(mdOnly, rv, mode...)
				got, gc, gerr := run(withView, rv, mode...)
				// A refusal is a read too: the view refuses what the markdown does,
				// with the same exit (an entry that folds to nothing renders `- `,
				// an empty finding item; see the branch notes).
				if got != want || gc != wc {
					t.Errorf("report-verdict %v: the view reads\n%s(exit %d, stderr %q)\nthe markdown reads\n%s(exit %d, stderr %q)", mode, got, gc, gerr, want, wc, werr)
				}
			}
			if c.view.Kind != "roast" {
				return
			}
			ledger := func(d string) string {
				out, code, stderr := run(d, fl, "--loop", "design", "--out", filepath.Join(d, "ledger.md"), "--report", "1="+c.base)
				if code != 0 {
					t.Fatalf("findings-ledger in %s exited %d: %s%s", filepath.Base(d), code, out, stderr)
				}
				b, err := os.ReadFile(filepath.Join(d, "ledger.md"))
				if err != nil {
					t.Fatal(err)
				}
				return string(b)
			}
			if got, want := ledger(withView), ledger(mdOnly); got != want {
				t.Errorf("findings-ledger: the view reads\n%s\nthe markdown reads\n%s", got, want)
			}
		})
	}
}

// The view the writers put first is one JSON line.
func TestReportViewIsOneLine(t *testing.T) {
	t.Parallel()
	for _, c := range viewCorpus() {
		line := viewJSON(c.view)
		if strings.ContainsAny(line, "\r\n") {
			t.Fatalf("%s: view is not one line", c.name)
		}
		var back ReportView
		if err := json.Unmarshal([]byte(line), &back); err != nil {
			t.Fatalf("%s: %v", c.name, err)
		}
	}
}
