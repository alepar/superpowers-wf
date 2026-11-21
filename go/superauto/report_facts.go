package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"slices"
	"sort"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Report-time observations and their pure parsers: the ReportRender compute
// fills ChangeFacts from git and bd output with these, hands the typed result
// to renderReport and composes the handback. Nothing here reads a file or runs
// a command itself.

// reportRange is the revision range of the report's change facts: commits of
// the run branch beyond its base branch, up to the observed tip.
const reportRange = "{base}..{tip}"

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

// parseDiffStat reads `git diff --stat` output into the changed paths and the
// areas (top-level directories, "(root)" for files at the top) they fall in.
func parseDiffStat(out string) (files, areas []string) {
	seen := map[string]bool{}
	for _, line := range strings.Split(out, "\n") {
		path, _, ok := strings.Cut(line, " | ")
		path = strings.TrimSpace(path)
		if !ok || path == "" {
			continue
		}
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
	return shell.Effect(wf.KeyOf(name, "{run}", hex.EncodeToString(sum[:8])),
		shell.Run("bash", "-c", reportWriteScript, name, inRecords(path), wf.PathTemplate("{records}")).
			WithStdin(base64.StdEncoding.EncodeToString([]byte(text))).In("{workdir}"))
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
		all = append(all, openIssue{f.Severity, f.Title + " (" + f.Path + ")", in.FinalReviewPath})
	}
	listed := map[string]bool{}
	for _, f := range keptFindings(in.Review.Findings) {
		listed[FindingKey(f.Path, f.Title)] = true
	}
	for _, f := range openConfirmed {
		all = append(all, openIssue{f.Severity, f.Claim + " (" + f.Location + ")", in.RoastReportPath})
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
		out = append(out, "- "+oneLine(line))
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
		out = append(out, "- "+oneLine(line))
	}
	return out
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
