package superauto

import (
	"encoding/base64"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The promotion ledger is one design level's history of promotion review
// findings (fix-loop-depth §1): every review that came back ISSUES appends
// its findings with what the loop did with them (repaired, stepped back or
// parked). A finding listed under one review and absent from the next was
// fixed. Every repair and step-back reads the whole ledger, not only the
// review in front of it. The engine writes it on the edge out of the fix
// round, so the round's own review is in front of the writer as its input
// and every earlier one is in the ledger.
const (
	promoLedgerPath      = "promotion-ledger.md"
	localPromoLedgerPath = "{localEpicId}-promotion-ledger.md"
)

// promoLedgerScript appends one review's entry: $1 the ledger, $2 the entry's
// heading line, $3 the entry's body (base64). The entry ends with its own end
// marker, and the ledger is rewritten whole through a temp file and a rename,
// so a reader never sees half an entry. An entry is done only when its end
// marker is present: a heading left without one (an older writer cut short)
// is completed by appending the whole entry again.
const promoLedgerScript = `set -euo pipefail
mkdir -p "$(dirname "$1")"; touch "$1"
end="<!-- end: $2 -->"
grep -qxF -- "$end" "$1" && exit 0
t=$(mktemp "$1.XXXXXX")
{ cat "$1"; printf '%s\n' "$2"; printf '%s' "$3" | base64 -d; printf '%s\n\n' "$end"; } > "$t" && chmod 644 "$t" && mv "$t" "$1" || { rm -f "$t"; exit 1; }`

// The dispositions a ledger entry records.
const (
	ledgerRepaired   = "repaired"
	ledgerSteppedBak = "step-back"
	ledgerParked     = "parked"
)

// promoLedgerEffect appends review number review's findings to the ledger at
// path, with the loop's disposition of them.
func promoLedgerEffect(level, path string, review int, disposition string, issues []string) wf.Effect {
	status := "open"
	key := wf.KeyOf("promo-ledger", level, fmt.Sprint(review))
	switch disposition {
	case ledgerParked:
		status = ledgerParked
	case "advisory":
		status = "advisory"
		key = wf.KeyOf("promo-ledger", level, fmt.Sprint(review), "advisory")
	}
	var body strings.Builder
	for _, issue := range issues {
		fmt.Fprintf(&body, "- [%s] %s\n", status, strings.Join(strings.Fields(issue), " "))
	}
	if len(issues) == 0 {
		body.WriteString("- (the review listed no findings)\n")
	}
	heading := fmt.Sprintf("## Review %d: %s", review, disposition)
	return shell.Effect(key,
		shell.RunWith("bash", "-c", promoLedgerScript, "promo-ledger", effectRecordPath(path), heading, base64.StdEncoding.EncodeToString([]byte(body.String()))).InTemplate(wf.Template("{workdir}")))
}

// promoLedgerDeclared is the template candidate the ledger edge is rendered
// and hashed with.
func promoLedgerDeclared(level, path string) wf.Effect {
	return shell.Effect(wf.KeyOf("promo-ledger", level, "{review}"),
		shell.RunWith("bash", "-c", promoLedgerScript, "promo-ledger", effectRecordPath(path), "## Review {review}: {disposition}", "{entry}").In("{workdir}"))
}

// promoLedgerRead is the REPAIR_MODE sentence that hands a fix round the
// ledger.
func promoLedgerRead(path string) string {
	return " Read the promotion ledger at " + inRecords(path) + " first: every earlier review's findings and what became of them. A finding an earlier round fixed must stay fixed; a repair that would bring one back is not a repair."
}

// promoWithheld is one promotion a parked review proposed that the graph gate
// would refuse, with the gate lines it would add.
type promoWithheld struct {
	ID       string   `json:"id"`
	Findings []string `json:"findings"`
}

// parkedPromotionDecision is sizedPromotionDecision for the review being
// applied. A COMPLETE review's promotions passed the graph-gate-promotion
// check; a parked ISSUES review's did not (that check lets ISSUES through to
// repair, and parking applies it instead). So each of a parked review's
// promotions is revalidated in order against the ones kept before it: one
// the gate would refuse is withheld, the bead left unchanged (no promotion
// and no size correction) and its findings parked in the ledger.
func parkedPromotionDecision(o promoOut, tree gateTree, parent string, limits leafSizeLimits) (applyOut, error) {
	out, err := sizedPromotionDecision(o, tree, parent, limits)
	if err != nil || o.Status != promoIssues {
		return out, err
	}
	var kept []string
	for _, id := range out.Promoted {
		if added := promotionFindings(tree, append(slices.Clone(kept), id)); len(added) > 0 {
			out.Withheld = append(out.Withheld, promoWithheld{ID: id, Findings: added})
			continue
		}
		kept = append(kept, id)
	}
	out.Promoted = kept
	out.Corrections = slices.DeleteFunc(out.Corrections, func(s sizeCorrection) bool {
		return slices.ContainsFunc(out.Withheld, func(w promoWithheld) bool { return w.ID == s.ID })
	})
	return out, nil
}

// promoWithheldEffect parks a parked review's withheld promotions in the
// ledger, under the same review number as its parked findings.
func promoWithheldEffect(level, path string, review int, withheld []promoWithheld) wf.Effect {
	var body strings.Builder
	for _, w := range withheld {
		for _, f := range w.Findings {
			fmt.Fprintf(&body, "- [parked] promotion of %s withheld: %s\n", w.ID, strings.Join(strings.Fields(f), " "))
		}
	}
	heading := fmt.Sprintf("## Review %d: promotions withheld", review)
	return shell.Effect(wf.KeyOf("promo-ledger", level, fmt.Sprint(review), "withheld"),
		shell.RunWith("bash", "-c", promoLedgerScript, "promo-ledger", effectRecordPath(path), heading, base64.StdEncoding.EncodeToString([]byte(body.String()))).InTemplate(wf.Template("{workdir}")))
}

func promoWithheldDeclared(level, path string) wf.Effect {
	return shell.Effect(wf.KeyOf("promo-ledger", level, "{review}", "withheld"),
		shell.RunWith("bash", "-c", promoLedgerScript, "promo-ledger", effectRecordPath(path), "## Review {review}: promotions withheld", "{entry}").In("{workdir}"))
}

// parkedPromotionFindings is the binding that hands a later phase the
// promotion ledgers (fix-loop-depth §5: parked findings are carried forward).
var parkedPromotionFindings = "every promotion ledger in " + inRecords("") + " (" + promoLedgerPath +
	" for the root and <epic id>-" + promoLedgerPath + " for each designed subepic; none when the promotion reviews all settled)"

// promoLedgersScript prints every promotion ledger in the records dir $1, then
// every degraded-step note (a degraded coverage round's, an unavailable fix
// plan cross-check's: degradedNoteSuffix), each after a `== <file>` line;
// nothing when there is none.
const promoLedgersScript = `for f in "$1"/*` + promoLedgerPath + ` "$1"/*` + degradedNoteSuffix + `; do [ -f "$f" ] && { printf '== %s\n' "${f##*/}"; cat "$f" 2>/dev/null || printf -- '` + unreadableLedgerMark + `%s\n' "${f##*/}"; }; done; exit 0`

// unreadableLedgerMark starts the line promoLedgersScript prints for a file
// it could not read: what the file holds is unknown, which is not nothing.
const unreadableLedgerMark = "- [unreadable] "

// degradedNoteSuffix ends every degraded-step note the report lists as
// untested scope (degradedCoverageLines): a degraded design coverage round's
// (coverageDegradedPath) and an unavailable fix plan cross-check's.
const degradedNoteSuffix = "-degraded.md"

// coverageDegradedSuffix ends a degraded design coverage round's note.
const coverageDegradedSuffix = "-coverage" + degradedNoteSuffix

// coverageDegradedPath is the note of epic's coverage round: one per
// degraded round, named so no level or round overwrites another's.
func coverageDegradedPath(epic, round string) string {
	return epic + "-round-" + round + coverageDegradedSuffix
}

// coverageDegradedNote is the note's one line.
func coverageDegradedNote(epic, round string) string {
	return fmt.Sprintf("- [degraded] design coverage round %s of %s: fewer than two valid coverage reviews, so the round's findings were advisory\n", round, epic)
}

// promoLedgersObs is the reports' read of every promotion ledger (both the
// super-auto and the standalone super-code ReportRender).
var promoLedgersObs = shell.Observe(shell.Run("bash", "-c", promoLedgersScript, "promo-ledgers", inRecords("")))

// reportParkedPromotions adds the parked promotion findings to report.md's
// Needs your decision: known issues the run set aside.
func reportParkedPromotions(c wf.Ctx, in *ReportInput) error {
	r, err := wf.Observed(c, promoLedgersObs)
	if err == nil && r.Exit != 0 {
		err = fmt.Errorf("promotion ledgers read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	if err != nil {
		return err
	}
	in.Escalations = append(in.Escalations, parkedPromotionLines(r.Stdout)...)
	in.Untested = append(in.Untested, degradedCoverageLines(r.Stdout)...)
	return nil
}

// designGaps is one line per gap the design proceeded past: the [gap] lines
// of the promotion ledgers in out (promoLedgersScript's output), each naming
// its ledger. report-status counts the same lines (its G), so readiness, the
// status line and the report's decision list agree that such a run is not
// ready.
func designGaps(out string) []string {
	var gaps []string
	file := ""
	for _, l := range strings.Split(out, "\n") {
		if f, ok := strings.CutPrefix(l, "== "); ok {
			file = f
			continue
		}
		if text, ok := strings.CutPrefix(l, "- [gap] "); ok && strings.HasSuffix(file, promoLedgerPath) {
			gaps = append(gaps, fmt.Sprintf("%s (%s)", text, file))
		}
	}
	return gaps
}

// designGapsUnreadable is the promotion ledgers in out that could not be read
// (unreadableLedgerMark): their gaps are unknown, so the run is not ready.
func designGapsUnreadable(out string) []string {
	var files []string
	for _, l := range strings.Split(out, "\n") {
		if name, ok := strings.CutPrefix(l, unreadableLedgerMark); ok && strings.HasSuffix(name, promoLedgerPath) {
			files = append(files, name)
		}
	}
	return files
}

// gapsUnreadable is why a site's read of the promotion ledgers failed, ""
// when it did not: readiness takes it as not ready, never as no gap.
func gapsUnreadable(r shell.Result, err error) string {
	switch {
	case err != nil:
		return "the promotion ledgers read failed: " + err.Error()
	case r.Exit != 0:
		return fmt.Sprintf("the promotion ledgers read exited %d: %s", r.Exit, strings.TrimSpace(r.Stderr))
	}
	return ""
}

// degradedCoverageLines are the report's Untested lines for every degraded
// design coverage round's note.
func degradedCoverageLines(out string) []string {
	var lines []string
	for _, l := range strings.Split(out, "\n") {
		if text, ok := strings.CutPrefix(l, "- [degraded] "); ok {
			lines = append(lines, text)
		}
	}
	return lines
}

// parkedPromotionLines are the report's lines for every [parked] and [gap]
// line of the promotion ledgers, each naming its ledger.
func parkedPromotionLines(out string) []string {
	var lines []string
	file := ""
	for _, l := range strings.Split(out, "\n") {
		if f, ok := strings.CutPrefix(l, "== "); ok {
			file = f
			continue
		}
		if text, ok := strings.CutPrefix(l, "- [parked] "); ok {
			lines = append(lines, fmt.Sprintf("parked by the promotion review (%s): %s", file, text))
		}
		if name, ok := strings.CutPrefix(l, unreadableLedgerMark); ok {
			lines = append(lines, fmt.Sprintf("%s could not be read: what the design parked or proceeded past there is unknown", name))
		}
		// A gate line or a refused write the design proceeded past
		// (gateLedgerEffect): a known gap in the tree. The tasks its line
		// names were dispatched as they stood (nothing holds them back), so
		// the line says so: one may have blocked, or built on a missing part.
		if text, ok := strings.CutPrefix(l, "- [gap] "); ok {
			lines = append(lines, fmt.Sprintf("the design proceeded past a gap in the task tree; the tasks it names were not held back and may have blocked or built on a missing part (%s): %s", file, text))
		}
	}
	return lines
}
