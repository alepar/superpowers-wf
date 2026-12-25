package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// RoastID mints a deterministic 12-hex content identity for a new finding.
func RoastID(location, claim string) string {
	sum := sha256.Sum256([]byte(oneLine(location) + "\n" + oneLine(claim)))
	return hex.EncodeToString(sum[:6])
}

func pooledFindings(out []RoastRawFinding, j wf.MapResult[string, RoastScoutResult]) []RoastRawFinding {
	for _, k := range slices.Sorted(maps.Keys(j.Items)) {
		in := j.Items[k]
		if in.BudgetStopped || in.Class == wf.Unavailable || in.Terminal != "RoastScoutDone" {
			continue
		}
		for _, f := range in.Result.Findings {
			if in.Result.Lane != "all-lanes" || strings.TrimSpace(f.Category) == "" {
				f.Category = in.Result.Lane
			}
			raw := RoastRawFinding{
				ID:                len(out) + 1,
				RoastScoutFinding: f,
				Family:            in.Result.Family,
			}
			out = append(out, raw)
		}
	}
	return out
}

func mergeDedupeGroups(pool []RoastRawFinding, groups []RoastDedupeGroup) []RoastFinding {
	byID := make(map[int]RoastRawFinding, len(pool))
	for _, f := range pool {
		byID[f.ID] = f
	}
	sorted := slices.Clone(groups)
	slices.SortStableFunc(sorted, func(a, b RoastDedupeGroup) int {
		if a.Rank != b.Rank {
			return a.Rank - b.Rank
		}
		return a.IDs[0] - b.IDs[0]
	})
	out := make([]RoastFinding, 0, len(sorted))
	for i, g := range sorted {
		var members []RoastRawFinding
		for _, id := range g.IDs {
			if m, ok := byID[id]; ok {
				members = append(members, m)
			}
		}
		if len(members) == 0 {
			continue
		}
		first := members[0]
		claim := first.Claim
		if strings.TrimSpace(g.MergedClaim) != "" {
			claim = strings.TrimSpace(g.MergedClaim)
		}
		var lanes, families []string
		var evidences, locs []string
		ext := false
		for _, m := range members {
			if !slices.Contains(lanes, m.Category) && m.Category != "" {
				lanes = append(lanes, m.Category)
			}
			if m.Family != "" && !slices.Contains(families, m.Family) {
				families = append(families, m.Family)
			}
			if m.External {
				ext = true
			}
			if m.Location != "" && !slices.Contains(locs, m.Location) {
				locs = append(locs, m.Location)
			}
			if m.Evidence != "" && !slices.Contains(evidences, m.Evidence) {
				evidences = append(evidences, m.Evidence)
			}
		}
		var ledgerID string
		if g.LedgerID != nil {
			ledgerID = *g.LedgerID
		}
		out = append(out, RoastFinding{
			ID:       fmt.Sprintf("F%d", i+1),
			LedgerID: ledgerID,
			RoastScoutFinding: RoastScoutFinding{
				Claim:              claim,
				Location:           strings.Join(locs, "; "),
				Paths:              unionPaths(members),
				Lines:              unionLines(members),
				Category:           first.Category,
				External:           ext,
				Evidence:           strings.Join(evidences, " | "),
				Kind:               first.Kind,
				Spike:              first.Spike,
				PreviouslyRejected: first.PreviouslyRejected,
			},
			Lanes:             lanes,
			SuggestedSeverity: string(g.SuggestedSeverity),
			Families:          families,
		})
	}
	return out
}

func fallbackDedupeFindings(pool []RoastRawFinding) []RoastFinding {
	out := make([]RoastFinding, 0, len(pool))
	for i, m := range pool {
		var families []string
		if m.Family != "" {
			families = []string{m.Family}
		}
		out = append(out, RoastFinding{
			ID:                fmt.Sprintf("F%d", i+1),
			RoastScoutFinding: m.RoastScoutFinding,
			Lanes:             []string{m.Category},
			SuggestedSeverity: string(SeverityShouldFix),
			Families:          families,
		})
	}
	return out
}

func roastDedupeCandidates(raw []RoastRawFinding, prior []RoastLedgerEntry) []RoastLedgerCandidate {
	files := map[string]bool{}
	for _, f := range raw {
		for _, p := range f.Paths {
			files[p.String()] = true
		}
	}
	var out []RoastLedgerCandidate
	for _, e := range prior {
		if e.Status == "resolved" {
			continue
		}
		if len(files) == 0 || slices.ContainsFunc(e.Keys, func(k string) bool { return files[k] }) {
			out = append(out, RoastLedgerCandidate{ID: e.ID, Anchor: e.Anchor, Claim: e.Claim})
		}
	}
	return out
}

func judgeSelect(fs []RoastFinding, cap int, minSeverity string) (judged, unjudged, overflowed []RoastFinding) {
	if cap <= 0 {
		cap = DefaultJudgeCap
	}
	ms := strings.ToLower(strings.TrimSpace(minSeverity))
	if ms == "" {
		ms = DefaultMinSeverity
	}
	eligible := map[string]bool{
		string(SeverityBlocking): true,
		"":                       true,
	}
	if ms == "should-fix" || ms == "nit" {
		eligible[string(SeverityShouldFix)] = true
	}
	if ms == "nit" {
		eligible[string(SeverityNit)] = true
	}
	rank := map[string]int{
		string(SeverityBlocking):  0,
		string(SeverityShouldFix): 1,
		string(SeverityNit):       2,
		"":                        3,
	}
	var candidates []RoastFinding
	for _, f := range fs {
		if eligible[f.SuggestedSeverity] {
			candidates = append(candidates, f)
		} else {
			unjudged = append(unjudged, f)
		}
	}
	slices.SortStableFunc(candidates, func(a, b RoastFinding) int { return rank[a.SuggestedSeverity] - rank[b.SuggestedSeverity] })
	if len(candidates) > cap {
		overflowed = append(overflowed, candidates[cap:]...)
		candidates = candidates[:cap]
	}
	return append([]RoastFinding{}, candidates...), unjudged, overflowed
}

func mustFixSeverity(severity string) bool {
	return severity == string(SeverityBlocking) || severity == string(SeverityShouldFix)
}

func roastVotesAgree(votes []RoastSeatVote) bool {
	return len(votes) == 2 && (votes[0].Verdict == "CONFIRM" || votes[0].Verdict == "REJECT") &&
		votes[0].Verdict == votes[1].Verdict && mustFixSeverity(string(votes[0].Severity)) == mustFixSeverity(string(votes[1].Severity))
}

func countVerdict(votes []RoastSeatVote, v string) int {
	n := 0
	for _, vote := range votes {
		if string(vote.Verdict) == v {
			n++
		}
	}
	return n
}

var roastSeverities = []string{string(SeverityBlocking), string(SeverityShouldFix), string(SeverityNit), string(SeverityFYI)}
var roastKinds = []string{"GAP", "UNVERIFIED-ASSUMPTION", "ISSUE"}
var roastVerdicts = []string{"CONFIRM", "REJECT", "UNVERIFIED"}

func confirmedSeverity(votes []RoastSeatVote) string {
	best := len(roastSeverities)
	for _, v := range votes {
		if i := slices.Index(roastSeverities, string(v.Severity)); v.Verdict == "CONFIRM" && i >= 0 && i < best {
			best = i
		}
	}
	if best == len(roastSeverities) {
		return ""
	}
	return roastSeverities[best]
}

func roastPanelVerdict(id string, votes []RoastSeatVote, quorum int) RoastPanelVerdict {
	if quorum < 1 {
		quorum = 1
	}
	out := RoastPanelVerdict{Finding: id, Votes: votes, NotVerified: true}
	if countVerdict(votes, "CONFIRM") >= quorum {
		out.Confirmed, out.NotVerified = true, false
		confirming := []RoastSeatVote{}
		severe := 0
		for _, v := range votes {
			if v.Verdict == "CONFIRM" {
				confirming = append(confirming, v)
				if mustFixSeverity(string(v.Severity)) {
					severe++
				}
			}
		}
		if severe < quorum {
			confirming = slices.DeleteFunc(confirming, func(v RoastSeatVote) bool { return mustFixSeverity(string(v.Severity)) })
		}
		out.Severity = confirmedSeverity(confirming)
	} else if countVerdict(votes, "REJECT") >= quorum {
		out.NotVerified = false
	}
	return out
}

func identityEligibleVerdict(v RoastPanelVerdict) bool {
	return v.Confirmed && !v.NotVerified && mustFixSeverity(v.Severity)
}

func panelPacket(f RoastFinding, v RoastPanelVerdict, priorLedgerID string) map[string]any {
	route := "unverified"
	switch {
	case v.Confirmed:
		route = "confirmed"
	case !v.NotVerified:
		route = "rejected"
	}
	p := map[string]any{
		"finding":      f,
		"votes":        v.Votes,
		"tier":         "panel",
		"valid":        len(v.Votes),
		"defaultRoute": route,
	}
	if v.Confirmed {
		p["severity"] = v.Severity
	}
	if priorLedgerID != "" {
		p["ledgerId"] = priorLedgerID
	}
	return p
}

func findingExcluded(p string) bool {
	return ReviewExcluded(p)
}

func bestConfirmingRepro(votes []RoastSeatVote) *FindingRepro {
	var fallback *FindingRepro
	for _, sv := range votes {
		if sv.Verdict != "CONFIRM" || sv.Repro == nil || strings.TrimSpace(sv.Repro.Command) == "" {
			continue
		}
		cp := *sv.Repro
		switch sv.Seat {
		case "reproduce", "reproduce-or-ground":
			return &cp
		default:
			if fallback == nil {
				fallback = &cp
			}
		}
	}
	return fallback
}

// buildFallbackReport builds a deterministic RoastReportResult directly from
// panel verdicts when the RoastReport agent fails or is skipped on empty findings.
func buildFallbackReport(verdicts []RoastPanelVerdict, itemsByID map[string]RoastFinding, unjudged, overflowed []RoastFinding, seatAgreement string, degraded bool) RoastReportResult {
	res := RoastReportResult{
		Verdict:       "clean",
		Qualifiers:    []string{},
		Confirmed:     []ReportFinding{},
		Rejected:      []string{},
		Nits:          []string{},
		Escalations:   []string{},
		SeatAgreement: seatAgreement,
	}
	if res.SeatAgreement == "" {
		res.SeatAgreement = "not available"
	}
	if degraded {
		res.Qualifiers = append(res.Qualifiers, RoastDegradedQualifier)
	}
	highestRank := len(roastSeverities)
	for _, v := range verdicts {
		f := itemsByID[v.Finding]
		switch {
		case v.Confirmed:
			ev := f.Evidence
			for _, sv := range v.Votes {
				if sv.Verdict == "CONFIRM" && sv.Evidence != "" {
					ev = sv.Evidence
					break
				}
			}
			sev := RoastSeverity(v.Severity)
			if sev == "" {
				sev = SeverityShouldFix
			}
			if idx := slices.Index(roastSeverities, string(sev)); idx >= 0 && idx < highestRank {
				highestRank = idx
			}
			res.Confirmed = append(res.Confirmed, ReportFinding{
				FindingID: f.ID,
				Severity:  sev,
				Location:  f.Location,
				Paths:     f.Paths,
				Lines:     f.Lines,
				Claim:     f.Claim,
				Evidence:  ev,
				LedgerID:  v.ApprovedLedgerID,
				Repro:     bestConfirmingRepro(v.Votes),
			})
		case !v.NotVerified:
			reason := "rejected by panel"
			for _, sv := range v.Votes {
				if sv.Verdict == "REJECT" && sv.Evidence != "" {
					reason = sv.Evidence
					break
				}
			}
			res.Rejected = append(res.Rejected, fmt.Sprintf("%s — %s: %s", f.Location, f.Claim, reason))
		default:
			reason := "unverified"
			if v.LostSeat {
				reason = "lost seat / incomplete panel"
			}
			res.Escalations = append(res.Escalations, fmt.Sprintf("%s — %s (%s)", f.Location, f.Claim, reason))
		}
	}
	for _, f := range unjudged {
		res.Nits = append(res.Nits, fmt.Sprintf("[suggested %s] %s — %s (unjudged)", f.SuggestedSeverity, f.Location, f.Claim))
	}
	for _, f := range overflowed {
		res.Escalations = append(res.Escalations, fmt.Sprintf("[suggested %s] %s — %s (unjudged: judge cap)", f.SuggestedSeverity, f.Location, f.Claim))
	}
	if highestRank < len(roastSeverities) {
		res.Verdict = RoastHeadlineVerdict(roastSeverities[highestRank])
	}
	return res
}

// buildQuickReport promotes deduped (or fallback) roast findings directly into
// a RoastReportResult when SkipJudging (quick mode) is active, filtering by
// minSeverity without spawning judge panels or recording judge-cap overflow.
func buildQuickReport(items []RoastFinding, candidates []RoastLedgerCandidate, minSeverity string) (RoastReportResult, map[string]RoastFinding) {
	res := RoastReportResult{
		Verdict:       "clean",
		Qualifiers:    []string{},
		Confirmed:     []ReportFinding{},
		Rejected:      []string{},
		Nits:          []string{},
		Escalations:   []string{},
		SeatAgreement: "skipped (quick: scouts + dedupe only)",
	}
	validCand := make(map[string]bool, len(candidates))
	for _, c := range candidates {
		if id := strings.TrimSpace(c.ID); id != "" {
			validCand[id] = true
		}
	}
	ms := strings.ToLower(strings.TrimSpace(minSeverity))
	if ms == "" {
		ms = DefaultMinSeverity
	}
	eligible := map[string]bool{
		string(SeverityBlocking): true,
		"":                       true,
	}
	if ms == "should-fix" || ms == "nit" {
		eligible[string(SeverityShouldFix)] = true
	}
	if ms == "nit" {
		eligible[string(SeverityNit)] = true
	}
	itemsByID := make(map[string]RoastFinding)
	highestRank := len(roastSeverities)
	for _, f := range items {
		if !eligible[f.SuggestedSeverity] {
			sevLabel := f.SuggestedSeverity
			if sevLabel == "" {
				sevLabel = string(SeverityFYI)
			}
			res.Nits = append(res.Nits, fmt.Sprintf("[%s] %s — %s (quick: below min-severity)", sevLabel, f.Location, f.Claim))
			continue
		}
		sev := RoastSeverity(f.SuggestedSeverity)
		if sev == "" {
			if ms == "blocking" {
				sev = SeverityBlocking
			} else {
				sev = SeverityShouldFix
			}
		}
		if idx := slices.Index(roastSeverities, string(sev)); idx >= 0 && idx < highestRank {
			highestRank = idx
		}
		var ledgerID string
		if lid := strings.TrimSpace(f.LedgerID); lid != "" && validCand[lid] {
			ledgerID = lid
		}
		itemsByID[f.ID] = f
		res.Confirmed = append(res.Confirmed, ReportFinding{
			FindingID: f.ID,
			Severity:  sev,
			Location:  f.Location,
			Paths:     f.Paths,
			Lines:     f.Lines,
			Claim:     f.Claim,
			Evidence:  f.Evidence,
			LedgerID:  ledgerID,
		})
	}
	if highestRank < len(roastSeverities) {
		res.Verdict = RoastHeadlineVerdict(roastSeverities[highestRank])
	}
	return res, itemsByID
}

func renderRoastMarkdown(mode RoastMode, round int, target, head string, r RoastReportResult) string {
	var b strings.Builder
	fmt.Fprintf(&b, "# Super-Roast Report (%s, round %d)\n\n", mode, round)
	fmt.Fprintf(&b, "verdict: %s (%d confirmed)\n", r.Verdict, len(r.Confirmed))
	if target != "" {
		fmt.Fprintf(&b, "target: %s\n", target)
	}
	if head != "" {
		fmt.Fprintf(&b, "head: %s\n", head)
	}
	if len(r.Qualifiers) > 0 {
		fmt.Fprintf(&b, "qualifiers: %s\n", strings.Join(r.Qualifiers, ", "))
	}
	b.WriteString("\n## Confirmed findings\n\n")
	if len(r.Confirmed) == 0 {
		b.WriteString("- none\n")
	} else {
		for _, f := range r.Confirmed {
			fmt.Fprintf(&b, "- [%s] %s — %s\n  Evidence: %s\n", f.Severity, f.Location, f.Claim, f.Evidence)
		}
	}
	if len(r.Escalations) > 0 {
		b.WriteString("\n## Escalations\n\n")
		for _, e := range r.Escalations {
			fmt.Fprintf(&b, "- %s\n", e)
		}
	}
	if len(r.Rejected) > 0 {
		b.WriteString("\n## Rejected\n\n")
		for _, rj := range r.Rejected {
			fmt.Fprintf(&b, "- %s\n", rj)
		}
	}
	if len(r.Nits) > 0 {
		b.WriteString("\n## Unjudged nits\n\n")
		for _, n := range r.Nits {
			fmt.Fprintf(&b, "- %s\n", n)
		}
	}
	return b.String()
}

func checkDedupeGroups(pool []RoastRawFinding, g RoastDedupeGroups) error {
	if g.Groups == nil {
		return fmt.Errorf("groups is required (use [] for none)")
	}
	poolIDs := make(map[int]bool, len(pool))
	for _, f := range pool {
		poolIDs[f.ID] = true
	}
	seen := map[int]bool{}
	for i, gr := range g.Groups {
		if len(gr.IDs) == 0 {
			return fmt.Errorf("group %d has no ids", i)
		}
		if !slices.Contains(roastSeverities, string(gr.SuggestedSeverity)) {
			return fmt.Errorf("group %d: invalid suggestedSeverity %q", i, gr.SuggestedSeverity)
		}
		if gr.Rank < 1 {
			return fmt.Errorf("group %d: rank must be >= 1", i)
		}
		for _, id := range gr.IDs {
			if len(pool) > 0 && !poolIDs[id] {
				return fmt.Errorf("group %d references unknown raw id %d", i, id)
			}
			if seen[id] {
				return fmt.Errorf("raw id %d appears in multiple groups", id)
			}
			seen[id] = true
		}
	}
	for i, dr := range g.Dropped {
		if dr.ID == nil {
			return fmt.Errorf("dropped %d missing id", i)
		}
		if strings.TrimSpace(dr.Reason) == "" {
			return fmt.Errorf("dropped %d missing reason", i)
		}
		if len(pool) > 0 && !poolIDs[*dr.ID] {
			return fmt.Errorf("dropped %d references unknown raw id %d", i, *dr.ID)
		}
		if seen[*dr.ID] {
			return fmt.Errorf("raw id %d both grouped and dropped", *dr.ID)
		}
		seen[*dr.ID] = true
	}
	return nil
}

func parseJSONField(raw []byte, dst any) error {
	return json.Unmarshal(raw, dst)
}

func formatJSONPretty(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		return "[]"
	}
	return string(b)
}

func itoa(n int) string { return strconv.Itoa(n) }

func filterMustFixFindings(confirmed []ReportFinding) []ReportFinding {
	var out []ReportFinding
	for _, f := range confirmed {
		if f.Severity == SeverityBlocking || f.Severity == SeverityShouldFix {
			out = append(out, f)
		}
	}
	return out
}

func filterPriorConfirmed(confirmed []ReportFinding, upheldLedgerIDs []string) []ReportFinding {
	mustFix := filterMustFixFindings(confirmed)
	if len(upheldLedgerIDs) == 0 || len(mustFix) == 0 {
		return mustFix
	}
	upheldSet := make(map[string]bool, len(upheldLedgerIDs))
	for _, id := range upheldLedgerIDs {
		if trimmed := strings.TrimSpace(id); trimmed != "" {
			upheldSet[trimmed] = true
		}
	}
	var out []ReportFinding
	for _, f := range mustFix {
		if lid := strings.TrimSpace(f.LedgerID); lid != "" && upheldSet[lid] {
			continue
		}
		if fid := strings.TrimSpace(f.FindingID); fid != "" && upheldSet["id:"+fid] {
			continue
		}
		out = append(out, f)
	}
	return out
}

func formatPriorConfirmedManifest(confirmed []ReportFinding) string {
	mustFix := filterMustFixFindings(confirmed)
	if len(mustFix) == 0 {
		return ""
	}
	var b strings.Builder
	for i, f := range mustFix {
		if i > 0 {
			b.WriteByte('\n')
		}
		id := strings.TrimSpace(f.FindingID)
		if id == "" {
			id = fmt.Sprintf("F%d", i+1)
		}
		loc := oneLine(f.Location)
		if loc == "" && len(f.Paths) > 0 {
			loc = strings.Join(pathStrings(f.Paths), ", ")
		}
		fmt.Fprintf(&b, "- [%s] [%s] %s — %s", id, f.Severity, loc, oneLine(f.Claim))
		if lid := strings.TrimSpace(f.LedgerID); lid != "" {
			fmt.Fprintf(&b, " (ledger: %s)", lid)
		}
	}
	return b.String()
}

func collectPriorConfirmedPaths(confirmed []ReportFinding) []string {
	seen := map[string]bool{}
	var out []string
	for _, f := range filterMustFixFindings(confirmed) {
		for _, p := range f.Paths {
			np := normalizeFixPath(p.String())
			if np != "" && !ReviewExcluded(np) && !seen[np] {
				seen[np] = true
				out = append(out, np)
			}
		}
	}
	slices.Sort(out)
	return out
}
