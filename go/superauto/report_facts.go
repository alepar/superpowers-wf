package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Report-time observations and their pure parsers: the ReportRender compute
// fills ChangeFacts from git and bd output with these, hands the typed result
// to renderReport and composes the handback. Nothing here reads a file or runs
// a command itself.

// newReportHead builds ReportHead, which binds {tip} and {reportBase}: the
// run branch HEAD at report time and its merge base with the base branch,
// both full commit names. The report reads only this pair (sw-tagk).
func newReportHead[S any](d *wf.Def) *wf.Compute[S, topReportHead] {
	headObs, baseObs := git.Head("{integrationWorktree}"), git.MergeBase("{integrationWorktree}", "{base}", "HEAD")
	head := wf.NewCompute[S](d, func(c wf.Ctx) (topReportHead, error) {
		tip, err := wf.Observed(c, headObs)
		if err != nil {
			return topReportHead{}, err
		}
		base, err := wf.Observed(c, baseObs)
		if err != nil {
			return topReportHead{}, err
		}
		return topReportHead{Tip: strings.TrimSpace(tip), ReportBase: strings.TrimSpace(base)}, nil
	})
	head.Observes(headObs, baseObs)
	return head
}

// reportCommitsObs is the commits of the review pair, oldest last.
func reportCommitsObs() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("git", "log", "--format=%H %s", "--end-of-options", "{reportBase}..{tip}").In("{integrationWorktree}"))
}

// reportDiffObs is the files the review pair changes, run records and
// evidence excluded, as git names them.
func reportDiffObs() wf.Observation[[]form.Of[form.RepoPath]] {
	return git.DiffNames("{integrationWorktree}", "{reportBase}", "{tip}", reviewPathspec()...)
}

// parseChangeCommits reads `git log --format=%H %s` output.
func parseChangeCommits(out string) []ChangeCommit {
	var cs []ChangeCommit
	for _, line := range strings.Split(out, "\n") {
		sha, subject, _ := strings.Cut(strings.TrimSpace(line), " ")
		if sha != "" {
			cs = append(cs, ChangeCommit{SHA: sha, Subject: subject})
		}
	}
	return cs
}

// parseDiffNames sorts the changed paths into the areas (top-level
// directories, "(root)" for files at the top) they fall in.
func parseDiffNames(names []form.Of[form.RepoPath]) (files, areas []string) {
	seen := map[string]bool{}
	for _, name := range names {
		path := name.String()
		files = append(files, path)
		area := "(root)"
		if dir, _, nested := strings.Cut(path, "/"); nested {
			area = dir + "/"
		}
		if !seen[area] {
			seen[area] = true
			areas = append(areas, area)
		}
	}
	sort.Strings(areas)
	return files, areas
}

// closedBeads keeps the closed beads of the epic's tree, minus the review
// bookkeeping beads (title "review: ..." or label sp:review).
func closedBeads(all []bd.Issue) []ClosedBead {
	var out []ClosedBead
	for _, b := range all {
		if b.Status != bd.Closed || strings.HasPrefix(b.Title, "review:") || slices.Contains(b.Labels, "sp:review") {
			continue
		}
		out = append(out, ClosedBead{ID: b.ID, Title: b.Title})
	}
	return out
}

// reportPointers are the {records} files section 7 points at beyond the
// run state, final review, roast report and suite receipt (which ReportInput
// carries as paths): the findings ledger, present only when the run wrote it.
func reportPointers(records string, ledgerWritten bool) []RecordRef {
	if !ledgerWritten {
		return nil
	}
	return []RecordRef{{Label: "findings ledger", Path: records + "/" + topLedgerPath}}
}

// resolveRecords binds the records token of a {records}-rooted path template.
func resolveRecords(records, path string) string {
	return strings.Replace(path, "{records}", records, 1)
}

// composeHandback is the message to the coordinator: sections 1, 2, 5 and 6
// of the report, then the records root and the report file.
func composeHandback(in ReportInput) string {
	return renderHandback(in) + "\n" + reportLocations(in.Records)
}

// composeReport is report.md: the seven sections, then the same two lines.
func composeReport(in ReportInput) string {
	return renderReport(in) + "\n" + reportLocations(in.Records)
}

func reportLocations(records string) string {
	return "records: " + records + "\nreport: " + records + "/" + ReportPath + "\n"
}

// The report and handback text ReportRender outputs names no absolute path,
// so a fork relocates it: the records directory is written as
// reportSentinel followed by 'r', and a literal reportSentinel in the
// rendered text as reportSentinel followed by 's'. The encoding is lossless
// (resolveReportText reverses it exactly) and injective, so text the
// renderer wrote, a "<records>" in a finding included, is never mistaken for
// a path reference. reportWriteScript resolves it when the text is written.
const reportSentinel = "\x1f"

// HandbackPath is the handback, resolved, beside report.md.
const HandbackPath = "handback.md"

// portableReportText encodes text for a computed output: every literal
// reportSentinel escaped, then the absolute records directory written as a
// reference.
func portableReportText(text, records string) string {
	text = strings.ReplaceAll(text, reportSentinel, reportSentinel+"s")
	if records == "" || !strings.HasPrefix(records, "/") {
		return text
	}
	var b strings.Builder
	for {
		i := strings.Index(text, records)
		if i < 0 {
			b.WriteString(text)
			return b.String()
		}
		end := i + len(records)
		// Only the directory itself, at a path boundary: not inside a longer
		// path (/mnt/source/run/records) nor a longer name (records-old).
		before := i == 0 || !pathNameByte(text[i-1]) && text[i-1] != '/'
		after := end == len(text) || text[end] == '/' || !pathNameByte(text[end])
		b.WriteString(text[:i])
		if before && after {
			b.WriteString(reportSentinel + "r")
		} else {
			b.WriteString(records)
		}
		text = text[end:]
	}
}

// pathNameByte is whether c can continue a file name.
func pathNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || strings.IndexByte("._-+~@%=,", c) >= 0 || c >= 0x80
}

// resolveReportText decodes portableReportText with the records directory
// the reader has.
func resolveReportText(text, records string) string {
	var b strings.Builder
	for {
		i := strings.Index(text, reportSentinel)
		if i < 0 || i+1 >= len(text) {
			b.WriteString(text)
			return b.String()
		}
		b.WriteString(text[:i])
		switch text[i+1] {
		case 's':
			b.WriteString(reportSentinel)
		case 'r':
			b.WriteString(records)
		default:
			b.WriteString(text[i : i+2])
		}
		text = text[i+2:]
	}
}

// reportWriteScript writes $1 from base64 on stdin, resolving the text
// (resolveReportText) with the records directory $2.
const reportWriteScript = `mkdir -p "$(dirname -- "$1")" || exit 1
t=$(mktemp "$1.XXXXXX") || exit 1
node -e 'const records = process.argv[1]; const text = Buffer.from(require("node:fs").readFileSync(0, "utf8"), "base64").toString("utf8"); process.stdout.write(text.replace(/\x1f([sr])/g, (m, c) => c === "s" ? "\x1f" : records))' "$2" > "$t" && mv "$t" "$1" || exit 1`

// writeResolvedText writes text, resolved, at path under the records
// directory, keyed on name and the computed text's hash.
func writeResolvedText(name, path, text string) wf.Effect {
	sum := sha256.Sum256([]byte(text))
	return shell.Effect(wf.KeyWith(name, wf.Template("{run}"), hex.EncodeToString(sum[:8])),
		shell.RunWith("bash", "-c", reportWriteScript, name, effectRecordPath(path), wf.PathText("{records}")).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(text))).InTemplate(wf.Template("{workdir}")))
}

// writeReport writes report.md at ReportPath from the renderer's computed
// text; no agent writes it.
func writeReport(text string) wf.Effect { return writeResolvedText("report", ReportPath, text) }

// writeHandback delivers the handback, resolved, at HandbackPath: the
// message to the coordinator with its absolute records and report lines.
func writeHandback(text string) wf.Effect { return writeResolvedText("handback", HandbackPath, text) }

// assembleOpenIssues is the one assembly of section 5. Its inputs are separate:
// the roast's open-confirmed findings (openConfirmedFindings), which default
// to empty. Final-review findings and the untested items come from in. Findings on ReviewExcludes
// paths are dropped, Blocking first, then the untested items. A finding points
// at the file its source wrote; with none written it has no pointer.
func assembleOpenIssues(in ReportInput, openConfirmed []ReportFinding) []openIssue {
	var all []openIssue
	for _, f := range keptFindings(in.Review.Findings) {
		all = append(all, openIssue{string(f.Severity), f.Title + " (" + f.Path.String() + ")", in.FinalReviewPath})
	}
	listed := map[string]bool{}
	for _, f := range keptFindings(in.Review.Findings) {
		listed[FindingKey(f.Path, f.Title)] = true
	}
	for _, f := range openConfirmed {
		all = append(all, openIssue{string(f.Severity), f.Claim + " (" + f.Location + ")", in.RoastReportPath})
		listed[roastFindingKey(f)] = true
	}
	all = append(all, ledgerOpenIssues(in.Ledger, listed, in.Records)...)
	sort.SliceStable(all, func(i, j int) bool { return severityRank(all[i].severity) < severityRank(all[j].severity) })
	for _, u := range in.Untested {
		all = append(all, openIssue{"Untested", u, ""})
	}
	return all
}

// ledgerOpenIssues are the ledger's open and escalated entries the review and
// roast lists do not already show (by a key the entry holds), each with its
// escalation cause and its bead.
func ledgerOpenIssues(l *Ledger, listed map[string]bool, records string) []openIssue {
	if l == nil {
		return nil
	}
	var out []openIssue
	for _, e := range l.OpenSet(OwnerAll) {
		// A limitation is listed under Limitations, never as an open issue.
		if isLimitation(e) || slices.ContainsFunc(e.Keys, func(k string) bool { return listed[k] }) {
			continue
		}
		summary := e.Text + " (" + e.Anchor + "; ledger " + e.ID + ")"
		if e.Status == StatusEscalated {
			summary += " escalated: " + e.Reason
		}
		if e.Bead != "" {
			summary += " [bead " + e.Bead + "]"
		}
		out = append(out, openIssue{e.Severity, summary, resolveRecords(records, FindingsPath)})
	}
	return out
}

// ledgerDecisionLines are the ledger's parked escalations (Needs your
// decision). When the design roast reached its cap they open with one line
// saying so: the run went on past the cap, and the lines after it are what
// the roast left open.
func ledgerDecisionLines(l *Ledger) []string {
	if l == nil {
		return nil
	}
	lines := RenderNeedsDecision(*l)
	if capped := designCapLine(*l); capped != "" {
		lines = append([]string{capped}, lines...)
	}
	return lines
}

// designCapLine says that the design roast ended at its cap with findings
// still open, and how many: the design entries parked because the fix
// schedule was spent. "" when there are none.
func designCapLine(l Ledger) string {
	n, blocking, cause := 0, 0, ""
	for _, e := range l.Entries {
		if e.Owner != OwnerDesign || e.Status != StatusEscalated || !e.Parked || !spentOnly([]LedgerEntry{e}) {
			continue
		}
		n++
		if e.Severity == "Blocking" {
			blocking++
		}
		cause = e.Reason
	}
	if n == 0 {
		return ""
	}
	return "the design roast reached its cap (" + cause + ") with findings still open: " + strconv.Itoa(n) + ", Blocking among them: " + strconv.Itoa(blocking) +
		". The run went on with the design as it stood; the findings follow"
}

// ledgerLimitationLines are the ledger's documented limitations.
func ledgerLimitationLines(l *Ledger) []string {
	if l == nil {
		return nil
	}
	var out []string
	for _, line := range RenderLimitations(*l) {
		out = append(out, mdItem(line))
	}
	return out
}

// ledgerDeferredLines are the ledger's deferred entries with their reasons.
func ledgerDeferredLines(l *Ledger) []string {
	if l == nil {
		return nil
	}
	var out []string
	for _, line := range RenderDeferred(*l) {
		out = append(out, mdItem(line))
	}
	return out
}

// scanFindingsLedger reads the findings ledger's text as report-status reads
// it (readparked), so the two cannot disagree: line by line, in the layout
// Ledger.Render writes (an entry is an object at four spaces, its fields at
// six), not as JSON. It returns one line per parked finding (status
// escalated, parked, severity Blocking or Should-fix: its anchor and text,
// then why it was parked) and one per live open finding (status open, the
// same severities: its anchor and text), whatever the entry's owner. A
// documented limitation (a parked Should-fix whose reason starts
// "limitation (") is neither. seen is
// false when the text has no entries line at two spaces: report-status then
// prints "findings.json unreadable", for a compact or truncated ledger too.
// What the script ignores is ignored here: the version, an unknown status or
// severity, text around the layout.
func scanFindingsLedger(text string) (parked, open []string, seen bool) {
	var inEntry, inKeys, isParked bool
	var status, severity, anchor, body, reason string
	value := func(line, field string) string {
		raw := strings.TrimSuffix(strings.TrimPrefix(line, `      "`+field+`": `), ",")
		var s string
		if json.Unmarshal([]byte(raw), &s) != nil {
			return strings.Trim(raw, `"`)
		}
		return s
	}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSuffix(line, "\r")
		switch {
		case strings.HasPrefix(line, `  "entries": `):
			seen = true
			continue
		case strings.HasPrefix(line, "    {"):
			inEntry, inKeys, isParked = true, false, false
			status, severity, anchor, body, reason = "", "", "", "", ""
			continue
		case !inEntry:
			continue
		case inKeys:
			inKeys = !strings.HasPrefix(line, "      ]")
			continue
		case strings.HasPrefix(line, `      "keys": [`):
			inKeys = !strings.HasSuffix(strings.TrimSuffix(line, ","), "]")
			continue
		}
		switch {
		case strings.HasPrefix(line, `      "status": "escalated"`):
			status = "escalated"
		case strings.HasPrefix(line, `      "status": "open"`):
			status = "open"
		case strings.HasPrefix(line, `      "parked": true`):
			isParked = true
		case strings.HasPrefix(line, `      "severity": "Blocking"`):
			severity = "Blocking"
		case strings.HasPrefix(line, `      "severity": "Should-fix"`):
			severity = "Should-fix"
		case strings.HasPrefix(line, `      "anchor": "`):
			anchor = value(line, "anchor")
		case strings.HasPrefix(line, `      "text": "`):
			body = value(line, "text")
		case strings.HasPrefix(line, `      "reason": "`):
			reason = value(line, "reason")
		}
		if !strings.HasPrefix(line, "    }") {
			continue
		}
		inEntry = false
		switch {
		case severity == "":
		case status == "open":
			open = append(open, fmt.Sprintf("%s: %s", anchor, oneLineText(body)))
		case status == "escalated" && isParked && severity == "Should-fix" && strings.HasPrefix(reason, "limitation ("):
			// A documented limitation (isLimitation): listed, never
			// outstanding, and report-status does not count it either.
		case status == "escalated" && isParked:
			parked = append(parked, fmt.Sprintf("%s: %s (%s)", anchor, oneLineText(body), reason))
		}
	}
	return parked, open, seen
}

// findingsReadScript is readiness's read of the findings ledger $1. Unlike
// receiptReadScript it tells no ledger from an unusable one: it prints
// "absent" for a file that does not exist, and "present" then the file's
// text for one that does; a file that exists and cannot be read fails the
// read.
const findingsReadScript = `[ -e "$1" ] || { echo absent; exit 0; }
echo present
cat -- "$1"`

// readinessLedgerObs is the readiness sites' read of the findings ledger.
var readinessLedgerObs = shell.Observe(shell.Run("bash", "-c", findingsReadScript, "findings-ledger", inRecords(FindingsPath)))

// findingsSource is the ledger text of a findingsReadScript read, and why it
// is unusable ("" when it is not). No file is no ledger: "", "". A file that
// is blank, and a read that failed, are unusable, as report-status prints
// "findings.json unreadable" for a ledger with no entries array: an
// unreadable ledger is not a clean one.
func findingsSource(r shell.Result, err error) (text, unreadable string) {
	if err != nil {
		return "", "the findings ledger read failed: " + err.Error()
	}
	if r.Exit != 0 {
		return "", fmt.Sprintf("the findings ledger read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	marker, text, _ := strings.Cut(r.Stdout, "\n")
	switch {
	case marker == "absent":
		return "", ""
	case marker != "present":
		return "", fmt.Sprintf("the findings ledger read printed no presence line (%q)", marker)
	case strings.TrimSpace(text) == "":
		return "", "the findings ledger file is blank"
	}
	return text, ""
}

// reportLedger reads the ledger for a report: nil and an Untested line when it
// is unreadable, nil alone when the run has none.
func reportLedger(c wf.Ctx, in *ReportInput) {
	lr, err := wf.Observed(c, reportLedgerObs)
	if err != nil {
		in.Untested = append(in.Untested, "findings ledger unreadable; its open findings are not listed")
		return
	}
	l, err := Parse(lr.Stdout)
	if err != nil {
		in.Untested = append(in.Untested, "findings ledger unreadable; its open findings are not listed")
		return
	}
	if len(l.Entries) > 0 {
		in.Ledger = &l
	}
}

// Cap blockers are only listed here while their actual kept bead still needs
// a brief. Match the kept event, including its sequence, to exclude fix beads.
func capUnbriefedBlockers(l *Ledger, beads []bd.Issue, epic string) []string {
	if l == nil {
		return nil
	}
	byEntry := entryBeads(beads)
	var lines []string
	for _, e := range l.Entries {
		kept := lastKeptEvent(e)
		if !live(e) || e.Severity != SeverityBlocking || kept.Seq == 0 ||
			(!kept.KeptAtCap && !(e.Parked && capKeepReason(e.Reason))) {
			continue
		}
		for _, b := range byEntry[e.Ref()] {
			if b.Seq == kept.Seq && b.Parent == epic && b.Status != bd.Closed &&
				strings.HasPrefix(b.Title, "ledger-kept:") && slices.Contains(b.Labels, labelNeedsBrief) {
				title := oneLineText(firstLine(strings.TrimSpace(e.Text)))
				lines = append(lines, mdItem(title+" ("+b.ID+")"))
				break
			}
		}
	}
	return lines
}

// reportLedgerObs is the report's ledger read (the ledger I/O pair's).
var reportLedgerObs = ledgerObservation()

// heldResumeLine is the hand-back's resume command beside the held tasks
// (section C4 of the escalation-and-recovery plan): the open blocker beads
// (title "blocker: <task id>", label blocker) that hold the held tasks, then
// the run's own command again, which continues as a successor. "" when no
// task is held. When no open blocker bead is found for them (bd unreadable, or
// filed without its edge), the line names how to find them instead.
func heldResumeLine(entry string, held []string, blockers []bd.Issue) string {
	if len(held) == 0 {
		return ""
	}
	var ids []string
	for _, task := range held {
		for _, b := range blockers {
			if b.Title == "blocker: "+task && b.Status != bd.Closed && !slices.Contains(ids, b.ID) {
				ids = append(ids, b.ID)
			}
		}
	}
	what := strings.Join(ids, ", ")
	if what == "" {
		what = "the blocker bead of each held task (" + strings.Join(held, ", ") + "; bd list -l blocker)"
	}
	return "resume: close " + what + " once cleared, then super run " + entry + " with the same arguments"
}

// heldTasks are the tasks the code results left held on a blocker bead
// (blocked, then quarantined), each once, in order.
func heldTasks(results ...CodeResult) []string {
	var out []string
	for _, r := range results {
		for _, id := range append(slices.Clone(r.Counts.Escalated), r.Counts.Parked...) {
			if !slices.Contains(out, id) {
				out = append(out, id)
			}
		}
	}
	return out
}

// verifyElsewhere observes the verify-elsewhere beads of the epic (plan C3).
func verifyElsewhere(epic string) wf.Observation[[]bd.Issue] {
	return bd.ListByLabel("verify-for:" + epic)
}

// notVerifiedLines is one line per open verify-elsewhere bead: its id and its
// title, which states the evidence still owed. An unreadable list is none.
func notVerifiedLines(beads []bd.Issue) []string {
	var out []string
	for _, b := range beads {
		if b.Status != bd.Closed {
			out = append(out, b.ID+" "+b.Title+" (bd show "+b.ID+")")
		}
	}
	return out
}

// blockerBeads observes the blocker beads, open and closed, for
// heldResumeLine.
var blockerBeads = bd.ListByLabel("blocker")
