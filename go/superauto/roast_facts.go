package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The fix loop reads a roast round from the typed RoastReportResult the roast
// pipeline writes beside the rendered report (RoastReportJSONPath). Nothing
// below reads the report markdown.

// roastReportJSONPathOf is the typed result beside the rendered report at path.
func roastReportJSONPathOf(path string) string {
	if path == "" {
		return ""
	}
	return strings.TrimSuffix(path, ".md") + ".report.json"
}

// parseRoastReportJSON decodes the typed result and holds it to its check, so a
// truncated or hand-edited file is an unreadable report, never a clean one.
func parseRoastReportJSON(s string) (RoastReportResult, error) {
	var r RoastReportResult
	if err := json.Unmarshal([]byte(s), &r); err != nil {
		return RoastReportResult{}, fmt.Errorf("roast report result: %w", err)
	}
	if err := checkRoastReport(r); err != nil {
		return RoastReportResult{}, fmt.Errorf("roast report result: %w", err)
	}
	return r, nil
}

// roastFindingKey is a confirmed finding's `[SEV] <location>` key: the form the
// ledger, the step-back and the scope filter carry.
func roastFindingKey(f ReportFinding) string {
	return "[" + f.Severity + "] " + strings.TrimSpace(f.Location)
}

// roastKeys is the round's confirmed finding keys, one per line, in report order.
func roastKeys(r RoastReportResult) []string {
	keys := make([]string, 0, len(r.Confirmed))
	for _, f := range r.Confirmed {
		keys = append(keys, roastFindingKey(f))
	}
	return keys
}

// roastKeysText is the keys file: one key per line.
func roastKeysText(r RoastReportResult) string {
	if len(r.Confirmed) == 0 {
		return ""
	}
	return strings.Join(roastKeys(r), "\n") + "\n"
}

// roastDegraded reports whether the result is the reporter's fallback: it
// confirms nothing because the reporter failed, so its empty findings are
// never clean.
func roastDegraded(r RoastReportResult) bool {
	return slices.Contains(r.Qualifiers, RoastDegradedQualifier)
}

// roastVerdictOf reduces a roast report to the verdict the fix loop routes on.
// converged is the engine's `converged` qualifier; a confirmed finding whose
// claim carries [fix-regression] makes it a regression.
func roastVerdictOf(r RoastReportResult) topVerdict {
	converged := slices.Contains(r.Qualifiers, "converged")
	regression := len(regressionItemsFrom(r)) > 0
	switch {
	case converged && regression:
		return verdictRegression
	case converged:
		return verdictConverged
	}
	return verdictOpen
}

// regressionItemsFrom is the confirmed findings tagged [fix-regression]. The key
// is the finding's key, the text its claim with the evidence.
func regressionItemsFrom(r RoastReportResult) []regressionItem {
	var out []regressionItem
	for _, f := range r.Confirmed {
		if !strings.Contains(f.Claim, regressionTag) {
			continue
		}
		out = append(out, regressionItem{Key: roastFindingKey(f), Text: roastFindingKey(f) + " — " + oneLine(f.Claim) + "\nevidence: " + oneLine(f.Evidence)})
	}
	return out
}

// FindingDisposition is a fix loop's settlement record, carried from round to
// round: RoastInput.Disposition in, RoastResult.Disposition out (the input plus
// the round's confirmed findings). Confirmed is every earlier round's confirmed
// findings; Applied the keys the fixer's typed result names as applied, and
// Deferred the keys a deferral record covers. Accumulated across rounds, so a
// finding confirmed in round N stays open in round N+1 until settled, whether or
// not round N+1 finds it again.
//
// The key is roastFindingKey of the reporter's finding, `[SEV] <location>`: the
// key the round's report shows the fixer and the ledger carries.
// checkRoastReport makes it unique within a report, and the carried findings are
// the reporter's own, never rewritten by a later round, so a fixer that echoes
// the key from the report settles exactly that finding. A later round that finds
// the same problem again under a rewritten location is a new open finding: the
// strict direction.
type FindingDisposition struct {
	Confirmed []ReportFinding `json:"confirmed,omitempty"`
	Applied   []string        `json:"applied,omitempty"`
	Deferred  []string        `json:"deferred,omitempty"`
	// Unlanded is the keys whose fix bead was filed but never closed (parked,
	// or left open by a launch that carried on without it): the fix never
	// landed, so the finding is not settled, whatever a later round's panel
	// finds (spw-dcs).
	Unlanded []string `json:"unlanded,omitempty"`
	// Redesigns is the applied-redesign count (roastDesignRound) when the record was last stamped:
	// the roast input resets the record once a later redesign has applied, because
	// the redesign addressed the carried findings (see resetForRedesign).
	Redesigns int `json:"redesigns,omitempty"`
}

// resetForRedesign is the record a roast round starts from when cycles redesigns
// have applied: a redesign that applied rewrote the specs the carried
// findings were confirmed against, so they are settled and the re-roast judges
// the code afresh. The record is stamped with cycles so the next round does not
// reset again.
func (d FindingDisposition) resetForRedesign(cycles int) FindingDisposition {
	if d.Redesigns < cycles {
		return FindingDisposition{Redesigns: cycles}
	}
	return d
}

func (d FindingDisposition) settles(key string) bool {
	return !slices.Contains(d.Unlanded, key) && (slices.Contains(d.Applied, key) || slices.Contains(d.Deferred, key))
}

// merge is the union of two records: findings by key (first kept), keys by value.
func (d FindingDisposition) merge(o FindingDisposition) FindingDisposition {
	out := FindingDisposition{Confirmed: uniqueFindings(append(slices.Clone(d.Confirmed), o.Confirmed...)), Redesigns: max(d.Redesigns, o.Redesigns)}
	for _, k := range append(slices.Clone(d.Applied), o.Applied...) {
		if !slices.Contains(out.Applied, k) {
			out.Applied = append(out.Applied, k)
		}
	}
	for _, k := range append(slices.Clone(d.Deferred), o.Deferred...) {
		if !slices.Contains(out.Deferred, k) {
			out.Deferred = append(out.Deferred, k)
		}
	}
	// o is the later record: a fix that landed since takes its key out of
	// Unlanded, and one that did not land since takes it out of Applied.
	for _, k := range append(slices.Clone(d.Unlanded), o.Unlanded...) {
		if !slices.Contains(out.Unlanded, k) && !slices.Contains(o.Applied, k) {
			out.Unlanded = append(out.Unlanded, k)
		}
	}
	out.Applied = slices.DeleteFunc(out.Applied, func(k string) bool { return slices.Contains(o.Unlanded, k) })
	return out
}

func uniqueFindings(fs []ReportFinding) []ReportFinding {
	var out []ReportFinding
	seen := map[string]bool{}
	for _, f := range fs {
		if k := roastFindingKey(f); !seen[k] {
			seen[k] = true
			out = append(out, f)
		}
	}
	return out
}

// openConfirmed is the one open-confirmed set: the current round's confirmed
// findings plus the record's earlier ones (by key, once each), at any severity,
// that are not on a ReviewExcludes path. An earlier finding the record settles
// leaves the set. A current one leaves only by a deferral: the panel confirmed
// it again this round, so an applied fix that named its key did not hold, but a
// deferral records a decision not to fix it, which re-confirming does not undo.
// The roast's
// converged rule (roastConverged, design and code mode alike) and the report's
// Open issues both read it.
func openConfirmed(current []ReportFinding, d FindingDisposition) []ReportFinding {
	cur := map[string]bool{}
	for _, f := range current {
		cur[roastFindingKey(f)] = true
	}
	var out []ReportFinding
	for _, f := range keptReportFindings(uniqueFindings(append(slices.Clone(current), d.Confirmed...))) {
		if k := roastFindingKey(f); !slices.Contains(d.Deferred, k) && (cur[k] || !d.settles(k)) {
			out = append(out, f)
		}
	}
	return out
}

// judgedConfirmed is the round's findings the panel confirmed, in the report's
// finding shape, so convergence reads them before the reporter has run.
func judgedConfirmed(items []RoastFinding, j wf.MapResult[string, RoastPanelVerdict]) []ReportFinding {
	var out []ReportFinding
	for i, f := range items {
		in := j.Items[findingKey(i)]
		if in.BudgetStopped || in.Class == wf.Unavailable || !in.Result.Confirmed {
			continue
		}
		out = append(out, ReportFinding{Severity: in.Result.Severity, Location: f.Location, Claim: f.Claim, Evidence: f.Evidence})
	}
	return out
}

// openConfirmedFindings is the open-confirmed input of the report's Open issues
// (assembleOpenIssues): openConfirmed with the last round's confirmed findings as
// the current ones, and the earlier rounds' and the record's as the carried ones.
func openConfirmedFindings(rs []RoastReportResult, d FindingDisposition) []ReportFinding {
	if len(rs) == 0 {
		return openConfirmed(nil, d)
	}
	for _, r := range rs[:len(rs)-1] {
		d.Confirmed = append(slices.Clone(d.Confirmed), r.Confirmed...)
	}
	return openConfirmed(rs[len(rs)-1].Confirmed, d)
}

// deltaOf is the roast's delta: only a design roast has one.
func deltaOf(in RoastInput) []string {
	if in.Mode != ModeDesign {
		return nil
	}
	return in.Delta
}

// reviewSections is the scouts' scope sentence: the whole spec, or only the
// delta sections.
func reviewSections(delta []string) string {
	if len(delta) == 0 {
		return "The whole spec."
	}
	return "Review only these sections of the spec, and report nothing outside them:\n- " + strings.Join(delta, "\n- ")
}

// judgeFilter is the roast's one pre-judge predicate (spec I5, II2). It drops
// each deduped group whose ledger id is deferred and, with a delta, each group
// neither anchored in the delta nor new to the ledger; it returns the kept
// groups and how many it dropped. A group matching an applied entry is never
// dropped: the judges re-confirm it and the round exit's Merge reopens it. The
// id is RoastID over the judge-stage Location and Claim, as the round exit's
// Merge computes it.
func judgeFilter(groups []RoastFinding, l Ledger, spec string, delta []string) ([]RoastFinding, int) {
	kept := make([]RoastFinding, 0, len(groups))
	for _, g := range groups {
		id := RoastID(g.Location, g.Claim)
		// A Blocking re-report of a finding the drift rule deferred reaches
		// the judges, so the round's merge can reopen it.
		if e, ok := l.Entry(id); l.Known(id) && !(ok && g.SuggestedSeverity == "Blocking" && strings.HasPrefix(e.Reason, downgradedReason)) {
			continue
		}
		if e, inLedger := l.Entry(id); len(delta) > 0 && inLedger && e.Status != StatusApplied && !anchorInDelta(g.Location, spec, delta) {
			continue
		}
		kept = append(kept, g)
	}
	return kept, len(groups) - len(kept)
}

// roastLedgerMerge is the roast round exit's ledger update: the round's judged
// confirmed findings (the deduper's Location and Claim at the panel's severity)
// merged under source and round. The reporter's confirmed findings add only
// their `[SEV] <location>` key (in the reporter's own Location text) to the
// entry whose Location has the same identity anchor; their text never reaches
// an id.
func roastLedgerMerge(l Ledger, source Source, round int, judged, reported []ReportFinding, unjudged ...string) Ledger {
	fs := make([]Finding, 0, len(judged))
	for _, j := range judged {
		f := RoastFindingInput(j.Location, j.Claim, j.Severity)
		for _, r := range reported {
			if ledgerAnchor(r.Location) == f.Anchor {
				f.Keys = dedupeKeys(f.Keys, []string{"[" + r.Severity + "] " + strings.TrimSpace(r.Location)})
			}
		}
		fs = append(fs, f)
	}
	return l.Merge(source, round, fs).WithUnjudged(unjudged)
}

// nitReports are the ledger ids of a round's candidates re-reported at Nit
// or FYI (they take no judge seat): DowngradeToNit's input.
func nitReports(unjudged []RoastFinding) []string {
	var ids []string
	for _, f := range unjudged {
		if f.SuggestedSeverity == "Nit" || f.SuggestedSeverity == "FYI" {
			ids = append(ids, RoastID(f.Location, f.Claim))
		}
	}
	return ids
}

// downgradeIDs are the ledger ids the round's panel downgraded to Nit or FYI
// (the drift rule), on its own evidence only: an unjudged candidate the
// deduper itself suggested at Nit or FYI (never one synthesized for a raw
// finding it left out), and a finding the judges confirmed at Nit or FYI.
// A disputed or unjudged-for-loss finding is no downgrade.
func downgradeIDs(unjudged []RoastFinding, synthesized []string, judged []ReportFinding) []string {
	// The evidence is resolved per ledger id first: a judged Should-fix or
	// stronger for an id vetoes any weaker suggestion for the same id (two raw
	// reports of one claim can land in two groups).
	severe := map[string]bool{}
	for _, f := range judged {
		if f.Severity == "Blocking" || f.Severity == "Should-fix" {
			severe[RoastID(f.Location, f.Claim)] = true
		}
	}
	var ids []string
	add := func(id string) {
		if !severe[id] && !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	for _, id := range nitReports(unjudged) {
		if !slices.Contains(synthesized, id) {
			add(id)
		}
	}
	for _, f := range judged {
		if f.Severity == "Nit" || f.Severity == "FYI" {
			add(RoastID(f.Location, f.Claim))
		}
	}
	return ids
}

// unjudgedIDs are the judge-stage ids of the groups a round left with no
// panel verdict: no judge instance (a panel cap), a budget-stopped or lost
// judge, or an unverified panel.
func unjudgedIDs(items []RoastFinding, j wf.MapResult[string, RoastPanelVerdict]) []string {
	var out []string
	for i, f := range items {
		in, ok := j.Items[findingKey(i)]
		if !ok || in.BudgetStopped || in.Class == wf.Unavailable || in.Result.NotVerified {
			out = append(out, RoastID(f.Location, f.Claim))
		}
	}
	return out
}
