package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func loadReportFixture(t *testing.T) ReportInput {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", "spw-tc4", "report-input.json"))
	if err != nil {
		t.Fatal(err)
	}
	var in ReportInput
	if err := json.Unmarshal(b, &in); err != nil {
		t.Fatal(err)
	}
	in.FinalReviewPath, in.RoastReportPath, in.SuiteReceiptPath = fixtureReviewPath, fixtureRoastPath, fixtureReceiptPath
	return in
}

func TestCapUnbriefedBlockingTitlesInReportAndHandback(t *testing.T) {
	t.Parallel()
	var findings []Finding
	for _, title := range []string{"Windows cancellation", "Feasibility gate", "Dumb terminal frames", "Opening scroll", "Already briefed", "An ordinary kept finding", "A should-fix finding", "Closed kept bead", "Foreign kept bead"} {
		severity := SeverityBlocking
		if title == "A should-fix finding" {
			severity = SeverityShouldFix
		}
		findings = append(findings, roastIn(title+".go", title, severity))
	}
	l := NewLedger().Merge(SourceCodeRoast, 1, findings)
	var beads []bd.Issue
	for i, f := range findings {
		e := mustEntry(t, l, f.ID)
		reason := SpentCause(6)
		if i == 5 {
			reason = "disputed"
		}
		e, _ = Escalate(e, reason)
		e, _ = KeepEntry(e, true)
		l = l.Update(e)
		e = mustEntry(t, l, f.ID)
		b := bd.Issue{ID: fmt.Sprintf("spw-%d", i), Parent: "E1", Status: bd.Open, Title: keptBeadTitle(e), Description: entryLine(e.Ref(), keptSeq(e))}
		if i != 4 {
			b.Labels = []string{labelNeedsBrief}
		}
		if i == 7 {
			b.Status = bd.Closed
		}
		if i == 8 {
			b.Parent = "other-epic"
		}
		beads = append(beads, b)
	}
	contested := findings[0]
	contested.Severity = SeverityShouldFix
	l = l.Merge(SourceCodeRoast, 2, []Finding{contested})
	in := ReportInput{Ledger: &l, UnbriefedCapBlockers: capUnbriefedBlockers(&l, beads, "E1")}
	for name, out := range map[string]string{"report": renderReport(in), "handback": renderHandback(in)} {
		_, section, ok := strings.Cut(out, "## Unbriefed Blocking findings")
		if !ok {
			t.Errorf("%s lacks the unbriefed section", name)
			continue
		}
		section, _, _ = strings.Cut(section, "\n## ")
		for i, f := range findings {
			if strings.Contains(section, f.Text) != (i < 4) {
				t.Errorf("%s lists wrong cap blockers, checking %q: %s", name, f.Text, section)
			}
		}
	}
}

// The files the fixture's run wrote, resolved from the contract constants the
// way their writers resolve them (the fixture's records root is /rec).
var (
	fixtureReviewPath  = strings.NewReplacer("{records}", "/rec", "{epic}", "spw-tc4", "{invocationId}", "inv1").Replace("{records}/" + FinalReviewPath)
	fixtureRoastPath   = strings.NewReplacer("{records}", "/rec", "{slug}", "spw-tc4", "{mode}", "pr", "{round}", "2").Replace("{records}/" + RoastReportPath)
	fixtureReceiptPath = resolveRecords("/rec", SuiteReceiptPath)
)

var reportHeadingRE = regexp.MustCompile(`(?m)^## (.+)$`)

// bodyLines counts the lines of sections 1-6 (everything before "## Details").
func bodyLines(report string) []string {
	body, _, _ := strings.Cut(report, "## Details")
	return strings.Split(strings.TrimRight(body, "\n"), "\n")
}

func TestReportFixtureCaps(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	if n := utf8.RuneCountInString(in.StatusLine); n <= statusLineMax {
		t.Fatalf("fixture status line is %d chars; it must exceed %d to exercise truncation", n, statusLineMax)
	}
	out := renderReport(in)
	first, _, _ := strings.Cut(out, "\n")
	if n := utf8.RuneCountInString(first); n > statusLineMax || n < statusLineMax-1 {
		t.Errorf("status line is %d chars, want truncated to %d", n, statusLineMax)
	}
	lines := bodyLines(out)
	if len(lines) > reportBodyMax {
		t.Errorf("sections 1-6 are %d lines, want <= %d", len(lines), reportBodyMax)
	}
	low := strings.ToLower(strings.Join(lines, "\n"))
	for _, term := range reportDenyList {
		if strings.Contains(low, term) {
			t.Errorf("sections 1-6 contain deny-listed term %q", term)
		}
	}
}

func TestReportSectionsInOrder(t *testing.T) {
	t.Parallel()
	out := renderReport(loadReportFixture(t))
	var got []string
	for _, m := range reportHeadingRE.FindAllStringSubmatch(out, -1) {
		got = append(got, m[1])
	}
	want := []string{"Verdict", "What changed", "Gates", "Open issues", "Needs your decision", "Details"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("headings = %q, want %q", got, want)
	}
	if strings.HasPrefix(out, "## ") || !strings.HasPrefix(out, "status:") {
		t.Errorf("report must open with the status line, got %q", out[:20])
	}
	_, details, _ := strings.Cut(out, "## Details")
	for _, p := range []string{fixtureReviewPath, fixtureRoastPath, fixtureReceiptPath, "/rec/" + RunMDPath, "{records}/metrics.md"} {
		if !strings.Contains(details, p) {
			t.Errorf("Details lacks pointer %s:\n%s", p, details)
		}
	}
}

func TestReportVerdictAndGatesFromReadiness(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	out := renderReport(in)
	verdict := section(out, "Verdict")
	if !strings.HasPrefix(verdict, "Not ready.") {
		t.Errorf("verdict = %q", verdict)
	}
	if n := len(strings.Split(verdict, "\n")); n > verdictMax {
		t.Errorf("verdict is %d lines, want <= %d", n, verdictMax)
	}
	if !strings.Contains(verdict, "and 2 more reasons") {
		t.Errorf("3 reasons must collapse into one reason plus a count: %q", verdict)
	}
	if g := section(out, "Gates"); !strings.Contains(g, "| final review | not ready (2 of 4 checks pass) |") || !strings.Contains(g, "| suite | pass @ 65cede52 |") {
		t.Errorf("gates = %q", g)
	}

	in.Review.Ready, in.Review.ReadyReasons = true, []string{}
	out = renderReport(in)
	if v := section(out, "Verdict"); !strings.HasPrefix(v, "Ready to land.") || !strings.Contains(v, "pending") {
		t.Errorf("ready verdict = %q", v)
	}
	if g := section(out, "Gates"); !strings.Contains(g, "| final review | ready ") {
		t.Errorf("gates = %q", g)
	}
}

func TestReportWhatChangedFromChangeFacts(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	w := section(renderReport(in), "What changed")
	lines := strings.Split(w, "\n")
	if len(lines) > changedMax {
		t.Errorf("What changed is %d lines, want <= %d", len(lines), changedMax)
	}
	for _, want := range []string{"65cede52", "Files: 43 changed; areas: go/superauto, go/cache, skills/super-auto", "Beads closed (4): spw-4dv.4, spw-4dv.5, spw-4dv.8, spw-4dv.9", "more commits"} {
		if !strings.Contains(w, want) {
			t.Errorf("What changed lacks %q:\n%s", want, w)
		}
	}
	if strings.Contains(w, "step-back typed result") {
		t.Error("the 16th commit must be folded into the overflow count")
	}
}

func TestReportOpenIssuesCappedAndScoped(t *testing.T) {
	t.Parallel()
	out := renderReport(loadReportFixture(t))
	o := section(out, "Open issues")
	lines := strings.Split(o, "\n")
	if len(lines) != openIssuesMax+1 {
		t.Fatalf("open issues has %d lines, want %d issues plus a count line:\n%s", len(lines), openIssuesMax, o)
	}
	if !strings.HasPrefix(lines[0], "- Blocking:") {
		t.Errorf("Blocking must lead: %q", lines[0])
	}
	if last := lines[len(lines)-1]; !strings.Contains(last, "more not shown") || !strings.Contains(last, fixtureReviewPath) || !strings.Contains(last, fixtureRoastPath) {
		t.Errorf("last line must count the rest and point at records: %q", lines[len(lines)-1])
	}
	if strings.Contains(lines[len(lines)-1], "full list") {
		t.Errorf("a cut Open issues must not claim the files hold the full list (Untested items are not in them): %q", lines[len(lines)-1])
	}
	for _, bad := range []string{"docs/superpowers/runs/", "evidence/"} {
		if strings.Contains(out, bad) && strings.Contains(strings.Join(bodyLines(out), "\n"), bad) {
			t.Errorf("excluded path %q leaked into sections 1-6", bad)
		}
	}
}

func TestReportDecisionsAndNone(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	d := section(renderReport(in), "Needs your decision")
	if d != "- Keep the cache TTL at 60s or make it configurable?\n- Defer the exporter caller to a follow-up epic?" {
		t.Errorf("decisions = %q", d)
	}
	in.Escalations, in.Review.Findings, in.Roasts = nil, []ReviewFinding{}, nil
	out := renderReport(in)
	if section(out, "Needs your decision") != "none" || section(out, "Open issues") != "none" {
		t.Errorf("empty sections must read none:\n%s", out)
	}
}

func TestReportHandbackIsSections1256(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	out := renderHandback(in)
	var got []string
	for _, m := range reportHeadingRE.FindAllStringSubmatch(out, -1) {
		got = append(got, m[1])
	}
	if strings.Join(got, "|") != "Verdict|Open issues|Needs your decision" {
		t.Errorf("handback headings = %q", got)
	}
	if !strings.HasPrefix(out, "status:") {
		t.Errorf("handback must open with the status line")
	}
	for _, s := range []string{"Gates", "What changed", "Details"} {
		if strings.Contains(out, "## "+s) {
			t.Errorf("handback contains section %s", s)
		}
	}
}

func TestRenderReviewMarkdownScopeLineAndExclusions(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	fr := renderFinalReview(in.Review)
	rr := renderRoastReport(in.Roasts[0], RoastReportHeader{Mode: "pr", Iteration: "2 of 3", Inputs: "main@abc", Profile: "internal tool", Coverage: "coverage: 1 confirmed"})
	for name, md := range map[string]string{"final review": fr, "roast": rr} {
		first, _, _ := strings.Cut(md, "\n")
		want := "Scope: code only; excluding docs/superpowers/runs/**, .superpowers/**, evidence/**, vendor/**, third_party/**."
		if first != want {
			t.Errorf("%s opens with %q, want %q", name, first, want)
		}
		_, body, _ := strings.Cut(md, "\n")
		for _, bad := range []string{"docs/superpowers/runs/spw-tc4", "evidence/spw-tc4"} {
			if strings.Contains(body, bad) {
				t.Errorf("%s keeps excluded finding path %q", name, bad)
			}
		}
	}
	for _, want := range []string{"exporter has no production caller", "- live smoke: no network in the sandbox"} {
		if !strings.Contains(fr, want) {
			t.Errorf("final review lacks %q:\n%s", want, fr)
		}
	}
	if !strings.Contains(rr, "read-through cache serves stale data") || !strings.Contains(rr, "super-roast verdict: Should-fix (1 confirmed) [converged]") {
		t.Errorf("roast report = %q", rr)
	}
	// The final-review prompt's four end headings close the document, in order.
	var heads []string
	for _, m := range reportHeadingRE.FindAllStringSubmatch(fr, -1) {
		heads = append(heads, m[1])
	}
	if got := strings.Join(heads[len(heads)-4:], "|"); got != "Verdict|Must fix before landing|Untested scope|Deferred OK" {
		t.Errorf("final review end headings = %s", got)
	}
}

// section returns the body of one "## name" section of a report, trimmed.
func section(report, name string) string {
	_, rest, ok := strings.Cut(report, "## "+name+"\n\n")
	if !ok {
		return ""
	}
	body, _, _ := strings.Cut(rest, "\n## ")
	return strings.TrimSpace(body)
}

// A finding's seat tally and fix-shape hint render as the `verdict:` and
// `fix-shape hint:` lines around its evidence; an empty one renders no line.
func TestRoastReportRendersVotesAndFixShape(t *testing.T) {
	t.Parallel()
	rep := RoastReportResult{Verdict: "Should-fix", Rejected: []string{}, Nits: []string{}, Escalations: []string{},
		Confirmed: []ReportFinding{
			{Severity: "Should-fix", Location: "go/a.go:1", Claim: "claim a", Evidence: "ev a", Votes: "confirmed (reproduce \u2713 / ground \u2713)", FixShape: "guard the nil map"},
			{Severity: "Nit", Location: "go/b.go:2", Claim: "claim b", Evidence: "ev b"}}}
	md := renderRoastReport(rep, RoastReportHeader{})
	want := "- [Should-fix] go/a.go:1 \u2014 claim a\n  verdict: confirmed (reproduce \u2713 / ground \u2713)\n  evidence: ev a\n  fix-shape hint: guard the nil map\n- [Nit] go/b.go:2 \u2014 claim b\n  evidence: ev b\n"
	if !strings.Contains(md, want) {
		t.Errorf("confirmed findings render = %q, want it to contain %q", section(md, "Confirmed findings"), want)
	}
}

// The rendered roast report is still read by the legacy recogniser until it is
// retired (findings-ledger, super-design): it must satisfy --complete and
// yield the confirmed findings' keys.
func TestRenderedRoastReportSatisfiesTheRecogniser(t *testing.T) {
	t.Parallel()
	for _, bin := range []string{"bash", "node"} {
		if _, err := exec.LookPath(bin); err != nil {
			t.Skipf("%s not on PATH", bin)
		}
	}
	rep := RoastReportResult{Verdict: "Should-fix", Qualifiers: []string{"converged"},
		Confirmed: []ReportFinding{{Severity: "Should-fix", Location: "go/a.go:1", Paths: repoPaths("go/a.go"), Claim: "claim a", Evidence: "e"},
			{Severity: "Nit", Location: "docs/superpowers/runs/x/run.md:2", Paths: repoPaths("docs/superpowers/runs/x/run.md"), Claim: "excluded", Evidence: "e"}},
		Rejected: []string{"b.go:2 — claim b: refuted"}, Nits: []string{}, Escalations: []string{}, SeatAgreement: "seat agreement: f1 2/3", Delta: "1 new confirmed (0 Blocking)"}
	file := filepath.Join(t.TempDir(), "report.md")
	md := renderRoastReport(rep, RoastReportHeader{Mode: "pr", Iteration: "2 of 3", Inputs: "head vs base", Profile: "tool", Coverage: "coverage: 1 confirmed"})
	if err := os.WriteFile(file, []byte(md), 0o644); err != nil {
		t.Fatal(err)
	}
	script := filepath.Join("..", "..", "skills", "super-code", "scripts", "report-verdict")
	if out, err := exec.Command("bash", script, "--complete", "--source", "test-source", file).CombinedOutput(); err != nil {
		t.Fatalf("--complete refused the rendered report: %v\n%s\n%s", err, out, md)
	}
	out, err := exec.Command("bash", script, "--keys", file).CombinedOutput()
	if err != nil || strings.TrimSpace(string(out)) != "[Should-fix] go/a.go:1" {
		t.Errorf("--keys = %q (%v), want the one kept finding\n%s", out, err, md)
	}
	out, _ = exec.Command("bash", script, file).CombinedOutput()
	if !strings.Contains(string(out), "verdict: Should-fix (1 confirmed) [converged]") || !strings.Contains(string(out), "kind: roast") {
		t.Errorf("verdict summary = %q", out)
	}
}

// overflowInput is the fixture with far more gate rows and escalations than
// sections 1-6 can hold in reportBodyMax lines, and a status line of
// multi-byte runes longer than statusLineMax.
func overflowInput(t *testing.T) ReportInput {
	t.Helper()
	in := loadReportFixture(t)
	in.StatusLine = "status: " + strings.Repeat("é世", statusLineMax)
	for i := 0; i < 90; i++ {
		in.Gates = append(in.Gates, ReportGate{Name: fmt.Sprintf("gate %d", i), Result: "pass", File: fixtureReceiptPath})
	}
	for i := 0; i < 8; i++ {
		in.Escalations = append(in.Escalations, fmt.Sprintf("decision %d", i))
	}
	return in
}

func TestReportOverflowKeepsPriorityAndPointsAtRecords(t *testing.T) {
	t.Parallel()
	in := overflowInput(t)
	out := renderReport(in)
	if n := len(bodyLines(out)); n > reportBodyMax {
		t.Fatalf("sections 1-6 are %d lines, want <= %d", n, reportBodyMax)
	}
	first, _, _ := strings.Cut(out, "\n")
	if !utf8.ValidString(first) || utf8.RuneCountInString(first) != statusLineMax {
		t.Errorf("status line is %d runes (valid utf8 %v), want exactly %d cut on a rune boundary", utf8.RuneCountInString(first), utf8.ValidString(first), statusLineMax)
	}
	if !strings.HasPrefix(section(out, "Open issues"), "- Blocking:") {
		t.Errorf("the Blocking issue must stay first and kept:\n%s", section(out, "Open issues"))
	}
	if !strings.Contains(section(out, "Open issues"), "- Should-fix:") {
		t.Errorf("Should-fix issues must be kept:\n%s", section(out, "Open issues"))
	}
	g := strings.Split(section(out, "Gates"), "\n")
	if len(g) < 4 {
		t.Fatalf("gates:\n%v", g)
	}
	// A truncated list ends with the pointer line; the final review row stays after it.
	ptr := g[len(g)-2]
	if !strings.Contains(ptr, "more not shown") || !strings.Contains(ptr, fixtureReceiptPath) {
		t.Errorf("gates must end its rows with a pointer at the file holding the cut rows %q, got %q", fixtureReceiptPath, ptr)
	}
	if !strings.HasPrefix(g[len(g)-1], "| final review |") {
		t.Errorf("the final-review gate row must survive: %q", g[len(g)-1])
	}
	d := strings.Split(section(out, "Needs your decision"), "\n")
	if !strings.Contains(d[0], "Keep the cache TTL") {
		t.Errorf("the first escalation must survive: %q", d[0])
	}
}

// A list no written file holds is left whole: the rule never invents a pointer.
func TestReportOverflowWithoutARecordsFileCutsNothing(t *testing.T) {
	t.Parallel()
	in := overflowInput(t)
	for i := range in.Gates {
		in.Gates[i].File = ""
	}
	out := renderReport(in)
	g := section(out, "Gates")
	if strings.Contains(g, "more not shown") || !strings.Contains(g, "| gate 89 | pass |") {
		t.Errorf("gates were cut with no records file to point at:\n%s", g)
	}
}

// Pointers name only files the run wrote.
func TestReportDetailsListOnlyWrittenFiles(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	in.FinalReviewPath, in.RoastReportPath, in.SuiteReceiptPath = "", "", ""
	in.Changes.Records = nil
	out := renderReport(in)
	_, details, _ := strings.Cut(out, "## Details")
	if strings.Contains(details, "final-review") || strings.Contains(details, "roast") || strings.Contains(details, "suite-receipt") {
		t.Errorf("Details points at files the run did not write:\n%s", details)
	}
	if !strings.Contains(details, "/rec/"+RunMDPath) {
		t.Errorf("Details lacks the run state: %s", details)
	}
}

// Untested lines come from the run itself, so no records file holds them: an
// Open issues overflow cuts findings only and every Untested line survives,
// both under the section cap and under fitBody's body budget.
func TestReportOverflowKeepsUntestedLines(t *testing.T) {
	t.Parallel()
	untested := []string{"untested one", "untested two"}
	assertKept := func(t *testing.T, out string) {
		t.Helper()
		o := section(out, "Open issues")
		if !strings.Contains(o, "more not shown") {
			t.Fatalf("the findings were not cut:\n%s", o)
		}
		for _, u := range untested {
			if !strings.Contains(o, "- Untested: "+u) {
				t.Errorf("Open issues cut %q, which no records file holds:\n%s", u, o)
			}
		}
	}
	t.Run("section cap", func(t *testing.T) {
		in := loadReportFixture(t)
		for i := 0; i < 2*openIssuesMax; i++ {
			in.Review.Findings = append(in.Review.Findings, ReviewFinding{Severity: "Nit", Path: repoPath(fmt.Sprintf("go/n%d.go", i)), Title: fmt.Sprintf("nit %d", i)})
		}
		in.Untested = untested
		assertKept(t, renderReport(in))
	})
	// Fewer findings than the cap, so only fitBody cuts: the gate rows no file
	// holds are never cut, leaving Open issues the section to cut.
	t.Run("body budget", func(t *testing.T) {
		in := overflowInput(t)
		for i := range in.Gates {
			in.Gates[i].File = ""
		}
		in.Roasts = nil
		in.Review.Findings = []ReviewFinding{{Severity: "Blocking", Path: repoPath("go/b.go"), Title: "blocker"}}
		for i := 0; i < openIssuesMax-4; i++ {
			in.Review.Findings = append(in.Review.Findings, ReviewFinding{Severity: "Nit", Path: repoPath(fmt.Sprintf("go/n%d.go", i)), Title: fmt.Sprintf("nit %d", i)})
		}
		in.Untested = untested
		if s := issueSection(assembleOpenIssues(in, openConfirmedFindings(in.Roasts, in.Disposition)), in); s.kept >= 0 {
			t.Fatalf("the section cap cut Open issues (kept %d); this case is for fitBody", s.kept)
		}
		out := renderReport(in)
		assertKept(t, out)
		if !strings.Contains(section(out, "Open issues"), "- Blocking: blocker") {
			t.Errorf("fitBody cut the Blocking finding:\n%s", section(out, "Open issues"))
		}
	})
}

// A cut gate row is named by the file that holds it, not by the final review
// (whose checks are the reviewer's, not the gate rows). The review-contexts
// row is held by the status snapshot; a row no file holds is never cut.
func TestReportGatePointerNamesTheCutRowsFiles(t *testing.T) {
	t.Parallel()
	const statusFile = "/rec/" + statusFileName
	in := overflowInput(t)
	in.Gates = append(in.Gates, ReportGate{Name: "review contexts", Result: "none", File: statusFile})
	g := strings.Split(section(renderReport(in), "Gates"), "\n")
	ptr := g[len(g)-2]
	if !strings.Contains(ptr, "more not shown") || !strings.Contains(ptr, statusFile) || !strings.Contains(ptr, fixtureReceiptPath) {
		t.Errorf("the pointer must name %s and %s, which hold the cut rows: %q", statusFile, fixtureReceiptPath, ptr)
	}
	if strings.Contains(ptr, fixtureReviewPath) {
		t.Errorf("the pointer names the final review, which holds no gate row: %q", ptr)
	}

	in = overflowInput(t)
	in.Gates = append(in.Gates, ReportGate{Name: "review contexts", Result: "unavailable"})
	if g := section(renderReport(in), "Gates"); strings.Contains(g, "more not shown") || !strings.Contains(g, "| review contexts | unavailable |") {
		t.Errorf("a gate row no file holds was cut:\n%s", g)
	}
}

func TestAssembleOpenIssuesListsRoastFindings(t *testing.T) {
	t.Parallel()
	roast := []ReportFinding{{Severity: "Should-fix", Claim: "claim", Location: "go/a.go:1"}}
	got := assembleOpenIssues(ReportInput{RoastReportPath: "/r/roast.md"}, roast)
	if len(got) != 1 || got[0].summary != "claim (go/a.go:1)" {
		t.Fatalf("roast finding must list: %+v", got)
	}
	if got := assembleOpenIssues(ReportInput{}, nil); len(got) != 0 {
		t.Fatalf("empty inputs must list nothing: %+v", got)
	}
}

func TestRenderRoastReportScopeLineFollowsMode(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	pr := RoastReportHeader{Mode: "pr", Iteration: "1", Inputs: "head vs base", Profile: "tool"}
	design := RoastReportHeader{Mode: "design", Iteration: "1", Inputs: "docs/a.md, docs/b.md", Profile: "tool"}
	if first, _, _ := strings.Cut(renderRoastReport(in.Roasts[0], pr), "\n"); first != scopeLine() {
		t.Errorf("PR scope line %q, want today's %q", first, scopeLine())
	}
	if first, _, _ := strings.Cut(renderRoastReport(in.Roasts[0], design), "\n"); first != "Scope: design documents: docs/a.md, docs/b.md" {
		t.Errorf("design scope line %q", first)
	}
	if first, _, _ := strings.Cut(renderFinalReview(in.Review), "\n"); first != scopeLine() {
		t.Errorf("final review scope line %q, want %q", first, scopeLine())
	}
}

func TestRenderRoastReportProfileSource(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	for src, want := range map[ProfileSource]string{
		ProfileSupplied: "profile (assumed): tool (supplied)\n",
		ProfileInferred: "profile (assumed): tool (inferred)\n",
		"":              "profile (assumed): tool\n",
	} {
		md := renderRoastReport(in.Roasts[0], RoastReportHeader{Mode: "pr", Profile: "tool", ProfileSource: src})
		if !strings.Contains(md, want) {
			t.Errorf("source %q: header lacks %q:\n%s", src, want, md)
		}
	}
	md := renderRoastReport(in.Roasts[0], RoastReportHeader{Mode: "pr", ProfileSource: ProfileInferred})
	if strings.Contains(md, "(inferred)") {
		t.Errorf("an empty profile carries a source suffix:\n%s", md)
	}
}

// The hand-back prints the resume command beside the held items: the open
// blocker beads of the held tasks, then the run's own command again (section
// C4 of the escalation-and-recovery plan). It is never cut with the items.
func TestReportResumeLineBesideHeldItems(t *testing.T) {
	t.Parallel()
	blockers := []bd.Issue{
		{ID: "bd-9", Title: "blocker: E1.3", Status: bd.Open},
		{ID: "bd-4", Title: "blocker: E1.3", Status: bd.Closed}, // cleared in an earlier run
		{ID: "bd-11", Title: "blocker: E1.5", Status: bd.Open},
		{ID: "bd-12", Title: "blocker: E2.1", Status: bd.Open}, // not held by this run
	}
	held := heldTasks(CodeResult{Counts: CodeLedger{Escalated: []string{"E1.3"}}}, CodeResult{Counts: CodeLedger{Escalated: []string{"E1.3"}, Parked: []string{"E1.5"}}})
	if want := []string{"E1.3", "E1.5"}; !slices.Equal(held, want) {
		t.Fatalf("heldTasks = %v, want %v", held, want)
	}
	line := heldResumeLine(EntrySuperAuto, held, blockers)
	if want := "resume: close bd-9, bd-11 once cleared, then super run superauto with the same arguments"; line != want {
		t.Errorf("resume line %q, want %q", line, want)
	}
	if got := heldResumeLine(EntrySuperCode, held, nil); !strings.HasPrefix(got, "resume: close the blocker bead of each held task (E1.3, E1.5; bd list -l blocker) once cleared, then super run supercode") {
		t.Errorf("resume line without blocker beads %q", got)
	}
	if got := heldResumeLine(EntrySuperAuto, nil, blockers); got != "" {
		t.Errorf("resume line with nothing held %q, want none", got)
	}

	in := loadReportFixture(t)
	in.Escalations = nil
	for i := range decisionsMax + 3 {
		in.Escalations = append(in.Escalations, fmt.Sprintf("E1.%d", i))
	}
	in.Resume = line
	d := strings.Split(section(renderReport(in), "Needs your decision"), "\n")
	if d[len(d)-1] != line {
		t.Errorf("Needs your decision does not end with the resume line:\n%s", strings.Join(d, "\n"))
	}
	in.Escalations = nil
	if d := section(renderReport(in), "Needs your decision"); d != line {
		t.Errorf("held only through quarantine: Needs your decision %q, want the resume line", d)
	}
}

// Each degraded record of the run's status snapshot (loud-failures B4, D1: a
// sandbox escalation) is one line of the report's Friction section, which
// sits before Details and stays out of the handback.
func TestReportFrictionListsDegradedRecords(t *testing.T) {
	t.Parallel()
	snap, err := json.Marshal(wf.RunStatus{Run: "r1", Degraded: []wf.DegradedData{
		{Unit: "Implement#3", Kind: wf.DegradedEscalated, Cause: "go test ./...: no network in the sandbox", Action: "approved, ran"},
		{Unit: "Review#3", Kind: wf.DegradedEscalated, Cause: "git fetch origin: .git is read-only", Action: "refused"},
	}})
	if err != nil {
		t.Fatal(err)
	}
	in := loadReportFixture(t)
	in.Friction = frictionLines(string(snap))
	out := renderReport(in)
	var got []string
	for _, m := range reportHeadingRE.FindAllStringSubmatch(out, -1) {
		got = append(got, m[1])
	}
	if want := "Verdict|What changed|Gates|Open issues|Needs your decision|Friction|Details"; strings.Join(got, "|") != want {
		t.Fatalf("headings = %q, want %s", got, want)
	}
	_, friction, _ := strings.Cut(out, "## Friction")
	friction, _, _ = strings.Cut(friction, "## Details")
	for _, line := range []string{
		mdItem("Implement#3: escalated: go test ./...: no network in the sandbox -> approved, ran"),
		mdItem("Review#3: escalated: git fetch origin: .git is read-only -> refused"),
	} {
		if !strings.Contains(friction, line) {
			t.Errorf("Friction lacks %q:\n%s", line, friction)
		}
	}
	if strings.Contains(renderHandback(in), "## Friction") {
		t.Error("the handback carries the Friction section")
	}
	if frictionLines("not json") != nil || frictionLines(`{"Run":"r1"}`) != nil {
		t.Error("a snapshot without degraded records gave Friction lines")
	}
}

// B5: the run's unrecovered degraded records (status.json beside run.md)
// qualify the status line and keep it from clean; recovered ones (offered
// again, a restart) are Friction lines only and leave it clean.
func TestReportStatusDegradedOnUnrecoveredLoss(t *testing.T) {
	t.Parallel()
	needBash(t)
	if _, err := exec.LookPath("node"); err != nil {
		t.Skip("node not installed")
	}
	runMD := "flags: planOneShot=f skipPlanRoast=f skipCodeRoast=f autonomous=t\nphase: report\ncodeBuckets:\n  escalated: none\n  pendingRetry: none\n  parked: none\n  stalled: false\n  review: CLEAN\n  sweep: 3 passed, 0 failed, 0 errors\n"
	for _, c := range []struct {
		name, status, want string
		qualifiers         []string
	}{
		{"recovered only", `{"Degraded":[{"Unit":"t#1","Kind":"lost","Cause":"died","Action":"offered again"},{"Unit":"t#3","Kind":"lost","Cause":"died","Action":"failed: lost cap"},{"Unit":"r#2","Kind":"recovery","Cause":"x","Action":"restart: one more attempt (1 restarts left)"}]}`,
			"status: clean", nil},
		{"unrecovered", `{"Degraded":[{"Unit":"w","Kind":"exhausted","Cause":"x","Action":"took gave up"},{"Unit":"r#2","Kind":"recovery","Cause":"x","Action":"give up: gave up"},{"Unit":"Judges","Kind":"join short","Cause":"2 of 3 seats","Action":"joined: met"},{"Unit":"s","Kind":"optional effect failed","Cause":"x","Action":"went on"}]}`,
			"status: degraded", []string{"exhausted: w", "recovery: r#2", "join short: Judges", "optional effect failed: s"}},
		{"another shape", `null`, "status: clean", nil},
		{"snapshot missing", "", "status: clean", nil},
		{"degraded not a list", `{"Degraded":{}}`, "status: clean", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			path := filepath.Join(dir, "run.md")
			if err := os.WriteFile(path, []byte(runMD), 0o644); err != nil {
				t.Fatal(err)
			}
			if c.status != "" {
				if err := os.WriteFile(filepath.Join(dir, "status.json"), []byte(c.status), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			out, _ := exec.Command("bash", filepath.Join(realRoot(t), "super-auto", "scripts", "report-status"), path).CombinedOutput()
			if !strings.HasPrefix(string(out), c.want) {
				t.Fatalf("report-status = %q, want %q", out, c.want)
			}
			for _, q := range c.qualifiers {
				if !strings.Contains(string(out), "qualifier: "+q+"\n") {
					t.Errorf("report-status lacks qualifier %q:\n%s", q, out)
				}
			}
		})
	}
}

func TestReportPromptFetchCoverage(t *testing.T) {
	t.Parallel()
	in := loadReportFixture(t)
	in.Friction = frictionLines(`{"Run":"r1","PromptDelivery":[{"Unit":"Review#1","Coverage":"2 of 3 required pages fetched"}]}`)
	out := renderReport(in)
	if !strings.Contains(out, "Review#1: 2 of 3 required pages fetched") {
		t.Fatal("report omitted fetch coverage")
	}
	if strings.Contains(out, "pages read") {
		t.Fatal("report overclaims reading")
	}
}
