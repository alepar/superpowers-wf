package superauto

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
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

// roastFindingKey is a confirmed finding's `[SEV] <location>` key: display
// text the ledger keeps and the report shows (agents name findings by ID,
// sw-nnj7). Its location is roastKeyLocation's, the one form the report line
// renders, so a script reading that line reads the same key.
func roastFindingKey(f ReportFinding) string {
	return "[" + string(f.Severity) + "] " + roastKeyLocation(f.Location)
}

// roastKeyLocation is a location as a key and a report line carry it: on one
// line (whitespace folded), with no " — ", the report line's separator.
func roastKeyLocation(location string) string {
	return strings.ReplaceAll(oneLine(location), " \u2014 ", " - ")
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
	NoAdmittedWork bool            `json:"noAdmittedWork,omitempty"`
	Confirmed      []ReportFinding `json:"confirmed,omitempty"`
	Applied        []string        `json:"applied,omitempty"`
	Deferred       []string        `json:"deferred,omitempty"`
	// DeferredIDs is the design fixer's disposition of specific ledger
	// entries, independent of their grade, location spelling or alias.
	DeferredIDs []string `json:"deferredIds,omitempty"`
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
	out := FindingDisposition{
		Confirmed:   uniqueFindings(append(slices.Clone(d.Confirmed), o.Confirmed...)),
		DeferredIDs: dedupeKeys(d.DeferredIDs, o.DeferredIDs),
		Redesigns:   max(d.Redesigns, o.Redesigns),
	}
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
	reported := append(slices.Clone(current), d.Confirmed...)
	// Remove the exact design entries before report-key deduplication. The
	// next round can confirm a different claim at the same location.
	reported = slices.DeleteFunc(reported, func(f ReportFinding) bool {
		return slices.Contains(d.DeferredIDs, roastLedgerID(f.ledgerID, f.Location, f.Claim))
	})
	var out []ReportFinding
	for _, f := range keptReportFindings(uniqueFindings(reported)) {
		if k := roastFindingKey(f); !slices.Contains(d.Deferred, k) && (cur[k] || !d.settles(k)) {
			out = append(out, f)
		}
	}
	return out
}

// roastLedgerID uses the ledger entry selected by dedupe, or derives an ID
// from the current anchor and claim for an unmatched finding.
func roastLedgerID(existing, location, claim string) string {
	if existing != "" {
		return existing
	}
	return RoastID(location, claim)
}

// freshLedgerID keeps an uncorroborated proposal separate even when the usual
// hash of the current wording equals the cited ID.
func (f RoastFinding) freshLedgerID() string {
	id := RoastID(f.Location, f.Claim)
	if id == f.LedgerID {
		return separateRoastID(id)
	}
	return id
}

func (f RoastFinding) resolvedLedgerID() string {
	if f.allocatedLedgerID != "" {
		return f.allocatedLedgerID
	}
	return f.freshLedgerID()
}

func identityEligible(panel wf.Instance[RoastPanelVerdict]) bool {
	v := panel.Result
	return !panel.BudgetStopped && panel.Class != wf.Unavailable && v.Confirmed && !v.NotVerified && mustFixSeverity(v.Severity)
}

// allocateRoastLedgerIDs reserves approved links before assigning any fallback.
// An implicit re-report can keep its usual ID if another group has yet to
// claim it this round. An unapproved proposal gets its own ID.
func allocateRoastLedgerIDs(l Ledger, items RoastDeduped, panels wf.MapResult[string, RoastPanelVerdict], votes wf.MapResult[string, RoastIdentityVote]) RoastDeduped {
	items.Findings = slices.Clone(items.Findings)
	items.Unjudged = slices.Clone(items.Unjudged)
	items.Overflowed = slices.Clone(items.Overflowed)
	groups := [][]RoastFinding{items.Findings, items.Unjudged, items.Overflowed}

	occupied := make(map[string]bool, len(l.Entries))
	for _, e := range l.Entries {
		occupied[e.ID] = true
		if e.Fingerprint != "" {
			occupied[e.Fingerprint] = true
		}
	}
	assigned := map[string]bool{}
	for i := range items.Findings {
		f := &items.Findings[i]
		key := findingKey(i)
		vote := votes.Items[key]
		if f.LedgerID != "" && identityEligible(panels.Items[key]) &&
			!vote.BudgetStopped && vote.Class != wf.Unavailable && vote.Result.SameDefect == sameDefectYes {
			f.allocatedLedgerID = f.LedgerID
			assigned[f.LedgerID], occupied[f.LedgerID] = true, true
		}
	}
	for _, fs := range groups {
		for i := range fs {
			f := &fs[i]
			if f.LedgerID == "" {
				id := f.freshLedgerID()
				if !assigned[id] {
					f.allocatedLedgerID = id
					assigned[id], occupied[id] = true, true
				}
			}
		}
	}
	for _, fs := range groups {
		for i := range fs {
			f := &fs[i]
			if f.allocatedLedgerID != "" {
				continue
			}
			base := RoastID(f.Location, f.Claim)
			id := base
			for attempt := 0; id == f.LedgerID || occupied[id]; attempt++ {
				id = separateRoastID(base, f.ID, strconv.Itoa(attempt))
			}
			f.allocatedLedgerID = id
			occupied[id] = true
		}
	}
	return items
}

func roastDedupeCandidates(raw []RoastRawFinding, l Ledger) []RoastLedgerCandidate {
	files := map[string]bool{}
	for _, f := range raw {
		for _, location := range reFileLocation.FindAllString(f.Location, -1) {
			file, _, _ := strings.Cut(location, ":")
			files[file] = true
		}
	}
	hasFile := func(location string) bool {
		for _, match := range reFileLocation.FindAllString(location, -1) {
			file, _, _ := strings.Cut(match, ":")
			if files[file] {
				return true
			}
		}
		return false
	}
	out := []RoastLedgerCandidate{}
	for _, e := range l.Entries {
		if live(e) && (hasFile(e.Anchor) || slices.ContainsFunc(e.Keys, hasFile)) {
			out = append(out, RoastLedgerCandidate{ID: e.ID, Anchor: e.Anchor, Claim: e.Text})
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
		var obligation *Obligation
		for _, vote := range in.Result.Votes {
			if vote.Seat == "reproduce" && vote.Verdict == "CONFIRM" && vote.Obligation.complete() {
				obligation = vote.Obligation
				break
			}
		}
		claim := f.Claim
		if f.RequireObligation && slices.Contains(f.Lanes, "regression") && !strings.Contains(claim, regressionTag) {
			claim = regressionTag + " " + claim
		}
		out = append(out, ReportFinding{Severity: RoastSeverity(in.Result.Severity), Location: f.Location, Paths: f.Paths, Lines: f.Lines, Claim: claim,
			Evidence: f.Evidence, ledgerID: f.allocatedLedgerID, Obligation: obligation})
	}
	return out
}

func roastCycleEnabled(in RoastInput) bool {
	return in.Cycle != nil && !in.SinglePass && in.Readiness.orRunBacked() != ReadinessStandalone &&
		(in.Source == SourceAmendRoast || in.Source == SourceCodeRoast && in.Iteration >= 2)
}

func roastAssembleContext(plan RoastPlan, readiness RoastReadiness) (RoastReadinessOut, error) {
	b, err := json.Marshal(struct {
		RoastReadiness
		Cycle       *RoastCycle `json:"cycle,omitempty"`
		ScopedAmend bool        `json:"scopedAmend,omitempty"`
	}{readiness, plan.Cycle, plan.ScopedAmend})
	return RoastReadinessOut{ReadinessJSON: string(b)}, err
}

func amendScope(plan RoastPlan) string {
	cycle := plan.Cycle
	var b strings.Builder
	fmt.Fprintf(&b, "Scoped amendment at %s (cycle start %s). Review the touched sections below and use other text for context.\n", plan.Head, cycle.Base)
	for _, path := range slices.Sorted(maps.Keys(cycle.Sections)) {
		for _, heading := range cycle.Sections[path] {
			fmt.Fprintf(&b, "- %s — %s\n", path, heading)
		}
	}
	if len(cycle.Fixes) > 0 {
		fmt.Fprintf(&b, "\nLanded fixes: %s.\n", strings.Join(cycle.Fixes, ", "))
	}
	if cycle.Gap != "" {
		fmt.Fprintf(&b, "\nReview gap: %s.\n", cycle.Gap)
	}
	b.WriteString("\n<amend_diff>\n")
	b.WriteString(cycle.Diff)
	b.WriteString("\n</amend_diff>")
	return b.String()
}

func checkScoutReview(result RoastScoutResult, request *RoastScoutReview) error {
	requested := func(id string) bool {
		return request != nil && slices.ContainsFunc(request.Items, func(f RoastScoutFix) bool { return f.ID == id })
	}
	seen := map[string]bool{}
	for _, id := range result.Reviewed {
		if !requested(id) {
			return fmt.Errorf("reviewed fix %q was not requested", id)
		}
		if seen[id] {
			return fmt.Errorf("reviewed fix %q was supplied more than once", id)
		}
		seen[id] = true
	}
	for _, f := range result.Findings {
		if f.FailedFix == nil {
			continue
		}
		id := f.FailedFix.ID
		if request != nil && !requested(id) {
			return fmt.Errorf("failed fix %q was not requested", id)
		}
		if request == nil && id != "" {
			return fmt.Errorf("failed fix id %q requires a scoped review request", id)
		}
	}
	return nil
}

func scopedReviewed(core wf.MapResult[string, RoastScoutResult], unjudged []string, l Ledger) []string {
	r := core.Items["regression"]
	if r.BudgetStopped || r.Terminal != "RoastScoutDone" {
		return nil
	}
	return slices.DeleteFunc(slices.Clone(r.Result.Reviewed), func(id string) bool {
		return slices.ContainsFunc(unjudged, func(u string) bool { return l.canon(u) == l.canon(id) })
	})
}

func roundProvenanceItems(items []RoastFinding, panels wf.MapResult[string, RoastPanelVerdict]) []RoastProvenanceItem {
	out := []RoastProvenanceItem{}
	for i, f := range items {
		p := panels.Items[findingKey(i)]
		if p.BudgetStopped || p.Class == wf.Unavailable || !p.Result.Confirmed {
			continue
		}
		out = append(out, RoastProvenanceItem{Group: f.ID, Finding: f.blind(), Severity: p.Result.Severity, Votes: p.Result.Votes})
	}
	return out
}

// checkedProvenance retains valid rows from a partial response. Duplicated
// groups are ambiguous, so every row for a duplicated group is discarded.
func checkedProvenance(items []RoastProvenanceItem, rows []RoastProvenanceRow) ([]RoastProvenanceRow, []string) {
	byGroup := make(map[string]RoastProvenanceRow, len(rows))
	count := make(map[string]int, len(rows))
	for _, row := range rows {
		count[row.Group]++
		switch row.Provenance {
		case ProvenanceEarlier, ProvenanceRegression, ProvenanceIntroduced:
			if row.Evidence = strings.TrimSpace(row.Evidence); row.Evidence != "" {
				byGroup[row.Group] = row
			}
		}
	}
	var unknown []string
	checked := make([]RoastProvenanceRow, 0, len(items))
	for _, item := range items {
		row, ok := byGroup[item.Group]
		if !ok || count[item.Group] != 1 {
			unknown = append(unknown, item.Group)
			row = RoastProvenanceRow{Group: item.Group}
		}
		checked = append(checked, row)
	}
	if len(unknown) > 0 {
		return checked, []string{"unknown finding provenance for " + strings.Join(unknown, ", ")}
	}
	return checked, nil
}

func canonicalRoundProvenance(items []RoastFinding, confirmed []RoastProvenanceItem, rows []RoastProvenanceRow) []RoundFinding {
	ids := make(map[string]string, len(items))
	for _, f := range items {
		ids[f.ID] = f.resolvedLedgerID()
	}
	byGroup := make(map[string]RoastProvenanceRow, len(rows))
	for _, row := range rows {
		byGroup[row.Group] = row
	}
	out := make([]RoundFinding, 0, len(confirmed))
	for _, item := range confirmed {
		row := byGroup[item.Group]
		out = append(out, RoundFinding{ID: ids[item.Group], Severity: item.Severity, Provenance: row.Provenance, Evidence: row.Evidence})
	}
	return out
}

func renderRoundProvenance(cov RoastCoverage, items []RoastProvenanceItem) string {
	s, ok := roundProvenanceSection(cov, items)
	if !ok {
		return ""
	}
	var b strings.Builder
	s.write(&b)
	return b.String()
}

// roundProvenanceSection is the report's Finding provenance section, absent
// when the round has no provenance and no review gap. Its text is literal
// (mdText), as every other report section's is, so a reader that unescapes the
// section reads back the folded value.
func roundProvenanceSection(cov RoastCoverage, items []RoastProvenanceItem) (viewList, bool) {
	if len(cov.Provenance) == 0 && len(cov.ReviewGaps) == 0 {
		return viewList{}, false
	}
	var out []ViewItem
	for i, row := range cov.Provenance {
		md := fmt.Sprintf("%s [%s] %s — %s: %s", row.Group, items[i].Severity,
			mdText(items[i].Finding.Location), mdText(items[i].Finding.Claim), orUnknownProvenance(row.Provenance))
		lit := fmt.Sprintf("%s [%s] %s — %s: %s", row.Group, items[i].Severity,
			literalText(items[i].Finding.Location), literalText(items[i].Finding.Claim), orUnknownProvenance(row.Provenance))
		var more []string
		if row.Evidence != "" {
			more = append(more, "  Evidence: "+mdText(row.Evidence))
		}
		out = append(out, item(md, lit, more...))
	}
	for _, gap := range cov.ReviewGaps {
		out = append(out, item("Review gap: "+mdText(gap), "Review gap: "+literalText(gap)))
	}
	return viewList{"Finding provenance", out}, true
}

func orUnknownProvenance(p FindingProvenance) string {
	if p == "" {
		return "unknown"
	}
	return string(p)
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
// dropped: the judges re-confirm it and the round exit's Merge reopens it.
// A proposal remains independent until its identity check.
func judgeFilter(groups []RoastFinding, l Ledger, spec string, delta []string) ([]RoastFinding, int) {
	kept := make([]RoastFinding, 0, len(groups))
	for _, g := range groups {
		if g.LedgerID != "" || len(g.FailedFixIDs) > 0 {
			kept = append(kept, g)
			continue
		}
		id := g.freshLedgerID()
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
		f := roastFindingInput(j.ledgerID, j.Location, j.Claim, string(j.Severity))
		f.Obligation, f.Paths, f.Lines = j.Obligation, j.Paths, j.Lines
		if j.Obligation.complete() {
			f.CurrentRoastClaim = currentRoastClaim(j.Location, j.Claim)
		}
		for _, r := range reported {
			if ledgerAnchor(r.Location) == f.Anchor {
				f.Keys = dedupeKeys(f.Keys, []string{"[" + string(r.Severity) + "] " + roastKeyLocation(r.Location)})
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
		if len(f.FailedFixIDs) == 0 && (f.SuggestedSeverity == "Nit" || f.SuggestedSeverity == "FYI") {
			ids = append(ids, f.resolvedLedgerID())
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
			severe[roastLedgerID(f.ledgerID, f.Location, f.Claim)] = true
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
			add(roastLedgerID(f.ledgerID, f.Location, f.Claim))
		}
	}
	return ids
}

// settledRoastPanel returns a completed panel with a verifiable verdict.
func settledRoastPanel(j wf.MapResult[string, RoastPanelVerdict], i int) (RoastPanelVerdict, bool) {
	in, ok := j.Items[findingKey(i)]
	v := in.Result
	return v, ok && !in.BudgetStopped && in.Class != wf.Unavailable && v.Finding != "" && !v.NotVerified
}

func droppedRoastIDs(raw []RoastRawFinding, drops []RoastDedupeDrop) []string {
	var ids []string
	for _, drop := range drops {
		f := raw[*drop.ID]
		ids = append(ids, RoastID(f.Location, f.Claim))
		if drop.LedgerID != nil {
			ids = append(ids, *drop.LedgerID)
		}
	}
	return ids
}

// unjudgedRoastIDs includes the original fix ID of any unverified failed-fix
// lead. Its wording or location can give the new group a different ID.
func unjudgedRoastIDs(items RoastDeduped, j wf.MapResult[string, RoastPanelVerdict]) []string {
	out := slices.Clone(items.DroppedIDs)
	add := func(f RoastFinding) {
		out = append(out, f.resolvedLedgerID())
		out = append(out, f.FailedFixIDs...)
	}
	for i, f := range items.Findings {
		if _, ok := settledRoastPanel(j, i); !ok {
			add(f)
		}
	}
	for _, f := range items.Unjudged {
		add(f)
	}
	for _, f := range items.Overflowed {
		add(f)
	}
	return out
}

// retainSettledReportFindings binds current rows to panel packets when dedupe
// withheld leads. The reporter can still interpret evidence from settled panels.
func retainSettledReportFindings(r RoastReportResult, items []RoastFinding, j wf.MapResult[string, RoastPanelVerdict]) RoastReportResult {
	settled := make(map[string]bool, len(items))
	for i, f := range items {
		if _, ok := settledRoastPanel(j, i); ok {
			settled[RoastID(f.Location, f.Claim)] = true
		}
	}
	confirmed := slices.DeleteFunc(slices.Clone(r.Confirmed), func(f ReportFinding) bool {
		return !settled[RoastID(f.Location, f.Claim)]
	})
	if len(confirmed) == len(r.Confirmed) {
		return r
	}
	r.Confirmed, r.Verdict = confirmed, "clean"
	for _, severity := range roastSeverities {
		if slices.ContainsFunc(confirmed, func(f ReportFinding) bool { return string(f.Severity) == severity }) {
			r.Verdict = RoastHeadlineVerdict(severity)
			break
		}
	}
	return r
}
