package superauto

import (
	"cmp"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/sink"
)

// ReportRenderer: pure renderers from typed results to report text.
//
// Owns: the seven fixed sections of report.md (status and outcome lines, Verdict, What
// changed, Gates, Open issues, Needs your decision, Details) in that order,
// with a Friction section before Details when the run degraded on the way,
// the status line truncated to statusLineMax characters, the per-section caps
// (Open issues caps findings; Untested lines are never cut), the best-effort
// reportBodyMax limit on sections 1-6 (lines the overflow rule never cuts are
// exempt, so a body may exceed it), the vocabulary deny-list
// over sections 1-6 (reportDenyList, checked by tests), the handback subset
// (sections 1, 2, 5, 6), and the roast and final-review markdown renderers,
// both of which open with the review-scope line and drop findings on
// ReviewExcludes paths.
// Hides: layout and caps; callers hand it typed results, never text.
// Does not: write files (a write effect puts the text in {records}/report.md),
// read anything (ChangeFacts is filled by an observation step), compute the
// report-status line (it arrives as ReportInput.StatusLine) or decide
// readiness (Readiness fills FinalReview.Ready; the renderer only shows it).
// Rendering is total over valid typed results: no error crosses its boundary.
// Extend by: a section is a function returning its lines plus an entry in
// reportSections; a new cap is a constant below.

const (
	statusLineMax  = 200 // characters, section 1
	verdictMax     = 3   // lines, section 2
	changedMax     = 15  // lines, section 3
	openIssuesMax  = 10  // findings, section 5; Untested lines are not counted
	decisionsMax   = 10  // escalations, section 6
	reportBodyMax  = 80  // lines, sections 1-6 together; best-effort, never-cut lines exempt
	recordsDefault = "{records}"
)

// reportDenyList is the engine-internal vocabulary kept out of sections 1-6
// (lowercase; match case-insensitively). If a term needs explaining it belongs
// in Details.
var reportDenyList = []string{"projection", "occurrence group", "attribution identit", "invocation id", "invocationid"}

// ChangeFacts is what changed on the run branch. An observation step fills it
// (spw-4dv.20); the renderer reads nothing itself.
type ChangeFacts struct {
	Commits     []ChangeCommit `json:"commits"`
	Files       []string       `json:"files"`
	Areas       []string       `json:"areas"`
	ClosedBeads []ClosedBead   `json:"closedBeads"`
	Records     []RecordRef    `json:"records"` // Details pointers into {records}
}

// ChangeCommit is one commit of the run branch.
type ChangeCommit struct {
	SHA     string `json:"sha"`
	Subject string `json:"subject"`
}

// ClosedBead is one bead closed under the run's epic.
type ClosedBead struct {
	ID    string `json:"id" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$"`
	Title string `json:"title"`
}

// RecordRef points at one artifact under {records}.
type RecordRef struct {
	Label string `json:"label"`
	Path  string `json:"path"`
}

// ReportGate is one row of the Gates table (suite, build, roasts, ...).
type ReportGate struct {
	Name   string `json:"name"`
	Result string `json:"result"`
	// File is the records file that holds the row's result; empty when no
	// written file does, and then the overflow rule never cuts the row.
	File string `json:"file,omitempty"`
}

// ReportInput is everything renderReport shows. StatusLine is the computed
// report-status line, passed in. Review is the FinalReview after Readiness.
// Records is the records directory token or path used in pointers; empty means
// "{records}".
type ReportInput struct {
	StatusLine           string              `json:"statusLine"`
	Records              string              `json:"records"`
	Review               FinalReview         `json:"review"`
	Gates                []ReportGate        `json:"gates"`
	Changes              ChangeFacts         `json:"changes"`
	Roasts               []RoastReportResult `json:"roasts"`
	Escalations          []string            `json:"escalations"` // parked escalations
	UnbriefedCapBlockers []string            `json:"unbriefedCapBlockers,omitempty"`
	// Friction is what degraded on the way: the run's degraded records, such
	// as each sandbox escalation (frictionLines). Its section, after Needs
	// your decision and outside the body cap, shows only when it has lines.
	Friction []string `json:"friction,omitempty"`
	// Scope shows the person's initial/current budgets and recorded decisions.
	Scope []string `json:"scope,omitempty"`
	// ScopeFrozen is one line per scope freeze an autonomous run recorded
	// without asking (policyFreezeLines). Needs your decision lists it, so
	// report.md and the handback show the same text.
	ScopeFrozen []string `json:"scopeFrozen,omitempty"`
	// ScopeUngraded is one line per scope-grading checkpoint that left items
	// ungraded, with each item's reason. Ungraded items never block the run.
	ScopeUngraded []string `json:"scopeUngraded,omitempty"`
	// ScopeOpen is one line per scope-grading checkpoint that left work the
	// grader asked to change open (sw-cl86).
	ScopeOpen            []string `json:"scopeOpen,omitempty"`
	RequirementDecisions []string `json:"requirementDecisions,omitempty"`
	// Resume is the hand-back's resume line (heldResumeLine), shown after the
	// held items in Needs your decision and never cut; "" when nothing is held.
	Resume string `json:"resume,omitempty"`
	// NotVerified is the evidence this environment could not produce (plan
	// C3): one line per open verify-elsewhere bead of the epic. Its section,
	// after Friction and outside the body cap, shows only when it has lines.
	NotVerified []string `json:"notVerified,omitempty"`
	// Disposition is the code roast's fix-loop record: earlier rounds'
	// confirmed findings and the applied or deferred keys (FindingDisposition).
	Disposition FindingDisposition `json:"disposition"`
	// Ledger is the run's findings ledger (findings.json), nil when the run
	// has none or could not read it (Untested then says so). Its open and
	// escalated entries are Open issues, its parked escalations Needs your
	// decision, its deferred entries the Deferred findings list.
	Ledger *Ledger `json:"ledger,omitempty"`
	// Untested lists scope the run could not measure (for example "no final
	// review ran"); each renders as an Untested line of section 5.
	Untested []string `json:"untested"`
	// The three paths below are absolute (or {records}-rooted) paths of files
	// this run wrote, resolved as their writers resolve them. Empty means the
	// run wrote no such file, and nothing points at it.
	FinalReviewPath  string `json:"finalReviewPath"`
	RoastReportPath  string `json:"roastReportPath"`
	SuiteReceiptPath string `json:"suiteReceiptPath"`
	// SweepEvidencePath is the evidence file the run.md sweep line points to
	// (sweepEvidencePath); empty when no measurement was written.
	SweepEvidencePath string `json:"sweepEvidencePath"`
}

// reportSection is one rendered section: heading ("" for the status line) and
// body lines. A section whose body is a list sets items between head and tail;
// the overflow rule may cut items from the end (lowest priority last) down to
// minKeep, and a cut section ends its items with one pointer line naming full,
// the records file holding the whole list. full == "" means no records file
// holds it, so the section is never cut. A section whose items are held by
// different files sets itemFiles (one per item) instead of full: an item with
// no file is never cut, and the pointer names the files of the cut items.
type reportSection struct {
	heading string
	lines   []string

	head, items, tail []string
	full              string
	itemFiles         []string
	pointerWhat       string // what full holds; "" is the full list
	minKeep           int
	kept              int // items shown; -1 shows all
}

// listSection builds a cuttable section.
func listSection(heading string, head, items, tail []string, full string, minKeep int) reportSection {
	return reportSection{heading: heading, head: head, items: items, tail: tail, full: full, minKeep: minKeep, kept: -1}
}

func (s reportSection) body() []string {
	if s.items == nil && s.head == nil && s.tail == nil {
		return s.lines
	}
	out := slices.Clone(s.head)
	if s.kept < 0 || s.kept >= len(s.items) {
		out = append(out, s.items...)
	} else {
		out = append(out, s.items[:s.kept]...)
		what, where := cmp.Or(s.pointerWhat, "full list"), s.full
		if s.itemFiles != nil {
			var files []string
			for _, f := range s.itemFiles[s.kept:] {
				if !slices.Contains(files, f) {
					files = append(files, f)
				}
			}
			what, where = "rows", strings.Join(files, " and ")
		}
		out = append(out, mdItem(fmt.Sprintf("%d more not shown; %s in %s", len(s.items)-s.kept, what, where)))
	}
	return append(out, s.tail...)
}

func (s reportSection) text() string {
	var b strings.Builder
	if s.heading != "" {
		b.WriteString("## " + s.heading + "\n\n")
	}
	for _, l := range s.body() {
		b.WriteString(l + "\n")
	}
	return b.String()
}

// renderReport renders report.md: sections 1-7 in order.
func renderReport(in ReportInput) string {
	return joinSections(reportSections(in))
}

// renderHandback renders the handback to the coordinator: sections 1, 2, 5, 6.
func renderHandback(in ReportInput) string {
	s := reportSections(in)
	hb := []reportSection{s[0], s[1], s[4], s[5]}
	// The limitations are part of what the person is told (vision's
	// readiness ruling): the run may end success with them.
	for _, sec := range s {
		if sec.heading == "Limitations" || sec.heading == "Unbriefed Blocking findings" {
			hb = append(hb, sec)
		}
	}
	return joinSections(hb)
}

func joinSections(ss []reportSection) string {
	parts := make([]string, len(ss))
	for i, s := range ss {
		parts[i] = s.text()
	}
	return strings.Join(parts, "\n")
}

// statusLines is section 1: the status line, truncated, then the outcome the
// run ends with when the line is a status line (RunOutcomeOf).
func statusLines(status string) []string {
	lines := []string{truncateRunes(strings.Join(strings.Fields(status), " "), statusLineMax)}
	if o := outcomeLine(status); o != "" {
		lines = append(lines, o)
	}
	return lines
}

func reportSections(in ReportInput) []reportSection {
	rec := in.Records
	if rec == "" {
		rec = recordsDefault
	}
	issues := assembleOpenIssues(in, openConfirmedFindings(in.Roasts, in.Disposition))
	secs := []reportSection{
		{lines: statusLines(in.StatusLine)},
		{heading: "Verdict", lines: verdictLines(in.Review)},
		{heading: "What changed", lines: changedLines(in.Changes)},
		gateSection(in),
		issueSection(issues, in),
		decisionSection(slices.Concat(in.ScopeFrozen, in.RequirementDecisions, in.Escalations, ledgerDecisionLines(in.Ledger)), in.Resume, rec),
	}
	if len(in.UnbriefedCapBlockers) > 0 {
		secs = append(secs, reportSection{heading: "Unbriefed Blocking findings", lines: in.UnbriefedCapBlockers})
	}
	// Limitations (vision's readiness ruling): Should-fix fixes tried
	// through their schedule that never landed; listed, never outstanding.
	if lines := ledgerLimitationLines(in.Ledger); len(lines) > 0 {
		secs = append(secs, reportSection{heading: "Limitations", lines: lines})
	}
	if len(in.Friction) > 0 {
		var lines []string
		for _, f := range in.Friction {
			lines = append(lines, mdItem(f))
		}
		secs = append(secs, reportSection{heading: "Friction", lines: lines})
	}
	if lines := ledgerDeferredLines(in.Ledger); len(lines) > 0 {
		secs = append(secs, reportSection{heading: "Deferred findings", lines: lines})
	}
	if len(in.NotVerified) > 0 {
		var lines []string
		for _, n := range in.NotVerified {
			lines = append(lines, mdItem(n))
		}
		secs = append(secs, reportSection{heading: "Not verified in this environment", lines: lines})
	}
	secs = append(secs, reportSection{heading: "Details", lines: detailLines(in, rec)})
	return fitBody(secs)
}

// fitBody enforces reportBodyMax over sections 1-6. The status line, the
// verdict and every Blocking and Should-fix open issue are never cut. While
// the body is over, items are cut from the tail of the lowest-priority list
// first: gate rows, then lesser open issues, then escalations (the first one
// stays); a cut list ends with a pointer line naming the records files that
// hold what was cut. An item no written file holds is left in place.
func fitBody(secs []reportSection) []reportSection {
	const gates, issues, decisions = 3, 4, 5
	for _, i := range []int{gates, issues, decisions} {
		for bodyLineCount(secs) > reportBodyMax {
			s := &secs[i]
			shown := len(s.items)
			if s.kept >= 0 {
				shown = s.kept
			}
			if !s.cuttable(shown) {
				break
			}
			s.kept = shown - 1
		}
	}
	return secs
}

// cuttable reports whether the last of the shown items may be cut: the
// section keeps more than minKeep and a written file holds that item.
func (s *reportSection) cuttable(shown int) bool {
	if shown <= s.minKeep {
		return false
	}
	if s.itemFiles != nil {
		return s.itemFiles[shown-1] != ""
	}
	return s.full != ""
}

// bodyLineCount is the line count of sections 1-6 as rendered.
func bodyLineCount(secs []reportSection) int {
	return len(strings.Split(strings.TrimRight(joinSections(secs[:6]), "\n"), "\n"))
}

func truncateRunes(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

// oneLine folds s's whitespace to single spaces: a report line, a list item
// or a line-format field is one line by display. It does not escape: Markdown
// goes through mdText or mdItem, a line format through lineField.
func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// mdText is s as literal Markdown inline text on one line: whitespace folded
// (oneLine), then escaped (sink.Text), so it reads back as the folded text
// wherever it is placed.
func mdText(s string) string { return sink.Text(oneLine(s)).String() }

// mdItem is s as a bullet list item of literal text (mdText).
func mdItem(s string) string { return string(sink.Item(sink.Text(oneLine(s)))) }

func verdictLines(r FinalReview) []string {
	if r.Ready {
		return []string{"Ready to land. Acceptance: " + r.Acceptance.State + "."}
	}
	out := []string{"Not ready."}
	reasons := r.ReadyReasons
	room := verdictMax - 1
	if len(reasons) > room {
		for _, x := range reasons[:room-1] {
			out = append(out, mdItem(x))
		}
		return append(out, fmt.Sprintf("- and %d more reasons (see Details)", len(reasons)-(room-1)))
	}
	for _, x := range reasons {
		out = append(out, mdItem(x))
	}
	return out
}

// notReadyDecisions are the Needs-your-decision items of a not-ready run: that
// the epic stays open, then each open Blocking or Should-fix finding. A ready
// review has none.
func notReadyDecisions(r FinalReview) []string {
	if r.Ready {
		return nil
	}
	out := []string{"The epic stays open: the final review is not ready."}
	for _, f := range keptFindings(r.Findings) {
		if f.Severity == SeverityBlocking || f.Severity == SeverityShouldFix {
			out = append(out, fmt.Sprintf("%s: %s (%s): fix it, or accept it at the finish menu", f.Severity, f.Title, f.Path))
		}
	}
	return out
}

func changedLines(c ChangeFacts) []string {
	var out []string
	files := fmt.Sprintf("Files: %d changed", len(c.Files))
	if len(c.Areas) > 0 {
		files += "; areas: " + strings.Join(c.Areas, ", ")
	}
	beads := "Beads closed: none"
	if len(c.ClosedBeads) > 0 {
		ids := make([]string, len(c.ClosedBeads))
		for i, b := range c.ClosedBeads {
			ids[i] = b.ID
		}
		beads = fmt.Sprintf("Beads closed (%d): %s", len(ids), strings.Join(ids, ", "))
	}
	room := changedMax - 2
	for i, cm := range c.Commits {
		if len(c.Commits) > room && i == room-1 {
			out = append(out, fmt.Sprintf("- and %d more commits", len(c.Commits)-i))
			break
		}
		out = append(out, "- "+mdText(shortSHA(cm.SHA))+" "+mdText(cm.Subject))
	}
	if len(c.Commits) == 0 {
		out = append(out, "- no commits")
	}
	return append(out, mdText(truncateRunes(files, 200)), mdText(truncateRunes(beads, 200)))
}

func shortSHA(s string) string {
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

func gateSection(in ReportInput) reportSection {
	// Each row is held by the file its writer wrote (the suite receipt, the
	// status snapshot); a cut names those files.
	rows, files := []string{}, []string{}
	for _, g := range in.Gates {
		rows = append(rows, string(sink.Row(sink.Text(oneLine(g.Name)), sink.Text(oneLine(g.Result)))))
		files = append(files, g.File)
	}
	res := "not ready"
	if in.Review.Ready {
		res = "ready"
	}
	pass := 0
	for _, c := range in.Review.Checks {
		if c.Result == "pass" {
			pass++
		}
	}
	final := fmt.Sprintf("| final review | %s (%d of %d checks pass) |", res, pass, len(in.Review.Checks))
	s := listSection("Gates", []string{"| Gate | Result |", "|---|---|"}, rows, []string{final}, "", 0)
	s.itemFiles = files
	return s
}

// openIssue is one line of section 5.
type openIssue struct{ severity, summary, pointer string }

func severityRank(s string) int {
	for i, v := range reviewSeverities {
		if v == ReviewSeverity(s) {
			return i
		}
	}
	return len(reviewSeverities)
}

// mustKeepSeverity is the lowest severity the overflow rule never cuts.
const mustKeepSeverity = "Should-fix"

func issueSection(issues []openIssue, in ReportInput) reportSection {
	if len(issues) == 0 {
		return reportSection{heading: "Open issues", lines: []string{"none"}}
	}
	// Untested lines come from the run itself, so neither file holds them: they
	// are the never-cut tail, and the overflow cuts findings only.
	var items, untested []string
	protected := 0
	for _, is := range issues {
		text := is.severity + ": " + is.summary
		if is.pointer != "" {
			text += " [" + is.pointer + "]"
		}
		line := mdItem(text)
		if is.severity == "Untested" {
			untested = append(untested, line)
			continue
		}
		items = append(items, line)
		if severityRank(is.severity) <= severityRank(mustKeepSeverity) {
			protected++
		}
	}
	var files []string
	for _, p := range []string{in.FinalReviewPath, in.RoastReportPath} {
		if p != "" {
			files = append(files, p)
		}
	}
	s := listSection("Open issues", nil, items, untested, strings.Join(files, " and "), protected)
	s.pointerWhat = "findings"
	if len(items) > openIssuesMax && s.full != "" {
		s.kept = max(openIssuesMax, protected)
	}
	return s
}

func decisionSection(esc []string, resume, rec string) reportSection {
	var tail []string
	if resume != "" {
		tail = []string{mdText(resume)}
	}
	if len(esc) == 0 && tail == nil {
		return reportSection{heading: "Needs your decision", lines: []string{"none"}}
	}
	var items []string
	for _, e := range esc {
		items = append(items, mdItem(e))
	}
	// Parked escalations live in run.md, written by every run.
	s := listSection("Needs your decision", nil, items, tail, rec+"/"+RunMDPath, 1)
	if len(items) > decisionsMax {
		s.kept = decisionsMax
	}
	return s
}

// detailLines is section 7: pointers only. The deny-listed vocabulary may
// appear here.
func detailLines(in ReportInput, rec string) []string {
	out := []string{mdItem("run state: " + rec + "/" + RunMDPath)}
	for _, line := range in.Scope {
		out = append(out, mdItem("design scope: "+line))
	}
	for _, line := range slices.Concat(in.ScopeUngraded, in.ScopeOpen) {
		out = append(out, mdItem("scope grading: "+line))
	}
	for _, r := range []RecordRef{{"final review", in.FinalReviewPath}, {"roast report", in.RoastReportPath}, {"suite receipt", in.SuiteReceiptPath}, {"sweep evidence", in.SweepEvidencePath}} {
		if r.Path != "" {
			out = append(out, mdItem(r.Label+": "+r.Path))
		}
	}
	for _, r := range in.Changes.Records {
		out = append(out, mdItem(r.Label+": "+r.Path))
	}
	return out
}

// scopeLine opens every rendered review markdown.
func scopeLine() string {
	return "Scope: code only; excluding " + strings.Join(ReviewExcludes, ", ") + "."
}

func keptFindings(fs []ReviewFinding) []ReviewFinding {
	var out []ReviewFinding
	for _, f := range fs {
		if !findingExcluded(f.Path.String()) {
			out = append(out, f)
		}
	}
	return out
}

// keptReportFindings drops a confirmed finding whose every path is under
// ReviewExcludes; a finding with no paths is kept (sw-tagk: its location is
// prose and is not read for a path).
func keptReportFindings(fs []ReportFinding) []ReportFinding {
	var out []ReportFinding
	for _, f := range fs {
		if !pathsExcluded(f.Paths) {
			out = append(out, f)
		}
	}
	return out
}

// RoastReportHeader is the part of the roast report's header the engine knows:
// the reporter never writes these lines.
type RoastReportHeader struct {
	Mode, Iteration, Inputs, Profile string
	ProfileSource                    ProfileSource // empty: no source suffix
	Coverage                         string        // the engine-rendered coverage line
	Readiness                        string        // why review readiness is incomplete; empty when complete
}

// roastCompatSections are the roast report's "Not verified" sections: the
// panel is uncapped and a lost judge or dedupe leaves its findings under
// Escalations, so both always read `- none`.
var roastCompatSections = [2]string{"Not verified (beyond panel cap)", "Not verified (dedupe failed or judge lost)"}

// renderRoastReport renders the roast report markdown from the reporter's
// typed result and the engine's header facts. Findings on ReviewExcludes paths
// are dropped, and the verdict line counts what is kept.
func renderRoastReport(r RoastReportResult, h RoastReportHeader) string {
	md, _ := roastReportDoc(r, h)
	return md
}

// roastReportDoc is the roast report's markdown and its reader view, built
// from the same sections.
func roastReportDoc(r RoastReportResult, h RoastReportHeader) (string, ReportView) {
	fs := keptReportFindings(r.Confirmed)
	var b strings.Builder
	if h.Mode == string(ModeDesign) {
		b.WriteString("Scope: design documents: " + orNotSupplied(mdText(h.Inputs)) + "\n\n")
	} else {
		b.WriteString(scopeLine() + "\n\n")
	}
	verdict := roastHeadline(r, fs)
	for _, q := range r.Qualifiers {
		verdict += " [" + mdText(q) + "]"
	}
	b.WriteString("super-roast verdict: " + verdict + "\n")
	fmt.Fprintf(&b, "mode: %s        iteration: %s\n", orNotSupplied(h.Mode), orNotSupplied(h.Iteration))
	b.WriteString("profile (assumed): " + orNotSupplied(mdText(h.Profile)))
	if oneLine(h.Profile) != "" && h.ProfileSource != "" {
		b.WriteString(" (" + string(h.ProfileSource) + ")")
	}
	b.WriteString("\n")
	b.WriteString("inputs: " + orNotSupplied(mdText(h.Inputs)) + "\n")
	if r.Delta != "" {
		b.WriteString("delta vs prior: " + mdText(r.Delta) + "\n")
	}
	if h.Coverage != "" {
		b.WriteString(mdText(h.Coverage) + "\n")
	}
	if h.Readiness != "" {
		b.WriteString("review readiness incomplete: " + mdText(h.Readiness) + "\n")
	}
	if sa := oneLine(r.SeatAgreement); sa != "" {
		if !strings.HasPrefix(sa, "seat agreement:") {
			sa = "seat agreement: " + sa
		}
		b.WriteString(mdText(sa) + "\n")
	}
	var advisory []ReportFinding
	if r.ObligationMode {
		for _, f := range fs {
			if !f.Obligation.complete() {
				advisory = append(advisory, f)
			}
		}
		fs = admittedReportFindings(fs)
	}
	// A finding's first line: `[<severity>] <location> — <claim>`.
	first := func(f ReportFinding) (string, string) {
		return fmt.Sprintf("[%s] %s \u2014 %s", f.Severity, mdText(roastKeyLocation(f.Location)), mdText(f.Claim)),
			fmt.Sprintf("[%s] %s \u2014 %s", f.Severity, literalText(roastKeyLocation(f.Location)), literalText(f.Claim))
	}
	var confirmed, advisoryItems []ViewItem
	for _, f := range fs {
		md, lit := first(f)
		var more []string
		if v := mdText(f.Votes); v != "" {
			more = append(more, "  verdict: "+v)
		}
		more = append(more, "  evidence: "+mdText(f.Evidence))
		if h := mdText(f.FixShape); h != "" {
			more = append(more, "  fix-shape hint: "+h)
		}
		confirmed = append(confirmed, item(md, lit, more...))
	}
	for _, f := range advisory {
		md, lit := first(f)
		advisoryItems = append(advisoryItems, item(md, lit, "  evidence: "+mdText(f.Evidence)))
	}
	sections := []viewList{{"Confirmed findings", confirmed}}
	if len(advisory) > 0 {
		sections = append(sections, viewList{"Confirmed advisory findings", advisoryItems})
	}
	for _, name := range roastCompatSections {
		sections = append(sections, viewList{name, nil})
	}
	sections = append(sections, viewList{"Beyond remainder cap (count only)", nil},
		roastList("Rejected (with reason)", r.Rejected), roastList("Unverified nits (unjudged)", r.Nits),
		roastList("Escalations (need human)", r.Escalations))
	if len(r.PriorHistory) > 0 {
		sections = append(sections, roastList("Prior findings", r.PriorHistory))
	}
	for _, s := range sections {
		s.write(&b)
	}
	header := &RoastViewHeader{Inputs: literalText(h.Inputs), Qualifiers: slices.Clone(r.Qualifiers)}
	if header.Qualifiers == nil {
		header.Qualifiers = []string{}
	}
	if r.Delta != "" {
		d := literalText(r.Delta)
		header.Delta = &d
	}
	return b.String(), ReportView{V: 1, Kind: "roast", Verdict: verdict, Header: header, Sections: viewSections(sections)}
}

// roastList is a section of one literal text item per entry.
func roastList(name string, entries []string) viewList {
	var items []ViewItem
	for _, it := range entries {
		items = append(items, textItem(it))
	}
	return viewList{name, items}
}

func orNotSupplied(s string) string {
	if s == "" {
		return "not supplied"
	}
	return s
}

// roastHeadline is the verdict line without qualifiers: `<severity> (<n>
// confirmed)` for the kept findings, else `clean (<n> nits)`. The word
// `confirmed` appears only when something was confirmed.
func roastHeadline(r RoastReportResult, kept []ReportFinding) string {
	if len(kept) == 0 {
		return fmt.Sprintf("clean (%d nits)", len(r.Nits))
	}
	sev := string(r.Verdict)
	if !slices.Contains(roastSeverities, sev) {
		sev = string(kept[0].Severity)
		for _, f := range kept {
			if slices.Index(roastSeverities, string(f.Severity)) < slices.Index(roastSeverities, sev) {
				sev = string(f.Severity)
			}
		}
	}
	return fmt.Sprintf("%s (%d confirmed)", sev, len(kept))
}

// verdictText is the review markdown's Verdict line: "ready", or "not ready"
// with the reasons.
func verdictText(r FinalReview) string {
	if r.Ready {
		return "ready"
	}
	return "not ready (" + mdText(strings.Join(r.ReadyReasons, "; ")) + ")"
}

// renderFinalReview renders the final whole-epic review markdown from its typed
// result. It ends with the four headings the final-review prompt names, in
// order. Findings on ReviewExcludes paths are dropped.
func renderFinalReview(r FinalReview) string {
	md, _ := finalReviewDoc(r)
	return md
}

// finalReviewDoc is the final review's markdown and its reader view, built
// from the same sections.
func finalReviewDoc(r FinalReview) (string, ReportView) {
	var b strings.Builder
	b.WriteString(scopeLine() + "\n\n")
	b.WriteString("Whole-epic review of the integration branch.\n\n")
	b.WriteString("## Checks\n\n")
	if len(r.Checks) == 0 {
		b.WriteString("none\n")
	}
	for _, c := range r.Checks {
		fmt.Fprintf(&b, "- %s: %s\n", mdText(c.Name), mdText(c.Result))
	}
	b.WriteString("\n## Verdict\n" + verdictText(r) + "\n")
	var must, minor, advisory []ViewItem
	for _, f := range keptFindings(r.Findings) {
		it := item(fmt.Sprintf("%s: %s (%s)", f.Severity, mdText(f.Title), mdText(f.Path.String())),
			fmt.Sprintf("%s: %s (%s)", f.Severity, literalText(f.Title), literalText(f.Path.String())), "  "+mdText(f.Detail))
		if r.ObligationMode && !f.Obligation.complete() && !f.LedgerAdmitted {
			advisory = append(advisory, it)
		} else if f.Severity == SeverityBlocking || f.Severity == SeverityShouldFix {
			must = append(must, it)
		} else {
			minor = append(minor, it)
		}
	}
	var untested []ViewItem
	for _, c := range r.Checks {
		if reason, ok := strings.CutPrefix(c.Result, notCheckedPrefix); ok {
			untested = append(untested, item(mdText(c.Name)+": "+mdText(reason), literalText(c.Name)+": "+literalText(reason)))
		}
	}
	sections := []viewList{{"Must fix before landing", must}}
	if len(advisory) > 0 {
		sections = append(sections, viewList{"Advisory findings", advisory})
	}
	sections = append(sections, viewList{"Untested scope", untested}, viewList{"Deferred OK", minor})
	for _, s := range sections {
		s.write(&b)
	}
	return b.String(), ReportView{V: 1, Kind: "final-review", Verdict: verdictText(r), Sections: viewSections(sections)}
}
