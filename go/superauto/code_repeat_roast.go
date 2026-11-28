package superauto

import (
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
)

type codeRoundSelection struct {
	Active     bool     `json:"active"`
	Round      int      `json:"round"`
	Redesigns  int      `json:"redesigns"`
	Head       string   `json:"codeReviewedHead"`
	Compulsory []string `json:"compulsory"`
	Qualifying []string `json:"qualifying"`
	Excluded   []string `json:"excluded"`
}

type codeRoastScope struct {
	Cycle    *RoastCycle   `json:"codeRoastCycle"`
	Landings []TaskLanding `json:"codeRoastRanges"`
}

func extendCodeRoastScope(scope codeRoastScope, previousHead string, redesign RedesignResult, landings []TaskLanding) codeRoastScope {
	base := previousHead
	if scope.Cycle != nil {
		base = scope.Cycle.Base
	}
	ranges := slices.Clone(scope.Landings)
	if redesign.Outcome == Applied && redesign.Head != "" {
		base, ranges = redesign.Base, nil
		landings = append([]TaskLanding{{ID: "amendment", Base: redesign.Base, Head: redesign.Head}}, landings...)
	}
	cycle := RoastCycle{Base: base}
	if base == "" {
		cycle.Gap = "previous review or pre-redesign head unavailable"
	}
	for _, landing := range landings {
		if validCodeLanding(landing) && !slices.ContainsFunc(ranges, func(prior TaskLanding) bool {
			return prior.ID == landing.ID && prior.Base == landing.Base && prior.Head == landing.Head
		}) {
			ranges = append(ranges, landing)
		}
	}
	for _, landing := range ranges {
		if !slices.Contains(cycle.Fixes, landing.Head) {
			cycle.Fixes = append(cycle.Fixes, landing.Head)
		}
	}
	return codeRoastScope{Cycle: &cycle, Landings: ranges}
}

func validCodeLanding(landing TaskLanding) bool {
	return landing.ID != "" && landing.Base != landing.Head &&
		fullCommitSHA.MatchString(landing.Base) && fullCommitSHA.MatchString(landing.Head)
}

func codeFixRange(landing TaskLanding) string {
	return fmt.Sprintf("%s %s..%s", landing.ID, landing.Base, landing.Head)
}

func (scope codeRoastScope) verification(items []FixVerificationItem, tip string) FixVerificationInput {
	return FixVerificationInput{Items: items, CycleBase: scope.Cycle.Base, CycleTip: tip, CycleDiff: formatCodeFixRanges(scope.Landings)}
}

func selectCodeRoundWork(l Ledger, findings []RoundFinding) (compulsory, qualifying, excluded []string) {
	for _, f := range findings {
		e, ok := l.Entry(f.ID)
		if !ok || !l.admits(e) || e.Owner != OwnerCode || e.Status != StatusOpen || !mustFixSeverity(e.Severity) {
			continue
		}
		switch f.Provenance {
		case ProvenanceRegression, ProvenanceIntroduced:
			qualifying = append(qualifying, e.ID)
		default:
			if !slices.ContainsFunc(e.History, func(ev LedgerEvent) bool { return ev.Event == EventAttempt }) {
				compulsory = append(compulsory, e.ID)
			} else {
				excluded = append(excluded, e.ID)
			}
		}
	}
	return compulsory, qualifying, excluded
}

func (s *codeRoundSelection) includeRequiredShouldFixes(l Ledger, parked bool) {
	var ids []string
	for _, e := range shouldFixScope(l, s.Round) {
		ids = append(ids, e.ID)
	}
	if parked && slices.ContainsFunc(lastRoundShouldFix(l), func(id string) bool { return slices.Contains(s.Qualifying, id) }) {
		ids = append(ids, lastRoundGrace(l, "code-roast")...)
	}
	for _, id := range ids {
		if !slices.Contains(s.Qualifying, id) && !slices.Contains(s.Compulsory, id) {
			s.Compulsory = append(s.Compulsory, id)
		}
	}
}

func (s codeRoundSelection) required(l Ledger, round int) []LedgerEntry {
	required := shouldFixScope(l, round)
	for _, id := range s.Compulsory {
		e, ok := l.Entry(id)
		if ok && e.Status == StatusOpen && !slices.ContainsFunc(required, func(cur LedgerEntry) bool { return cur.ID == id }) {
			required = append(required, e)
		}
	}
	return required
}

// Keep accepted ranges when a code child yields before the batch collects.
type codeFixLandingBatch struct {
	Round    int           `json:"round"`
	Landings []TaskLanding `json:"landings"`
}

func (b codeFixLandingBatch) collect(round int, newest []TaskLanding) codeFixLandingBatch {
	out := codeFixLandingBatch{Round: round}
	if b.Round == round {
		out.Landings = slices.Clone(b.Landings)
	}
	for _, landing := range newest {
		i := slices.IndexFunc(out.Landings, func(prior TaskLanding) bool { return prior.ID == landing.ID })
		if i < 0 {
			out.Landings = append(out.Landings, landing)
		} else {
			out.Landings[i] = landing
		}
	}
	return out
}

type codeAfterFixOut struct {
	Ledger             Ledger               `json:"ledger"`
	Verification       FixVerificationInput `json:"codeFixVerification"`
	Round              int                  `json:"round"`
	VerificationCount  int                  `json:"verificationCount"`
	VerificationClosed bool                 `json:"verificationClosed"`
	Continue           bool                 `json:"continue"`
}

func reviewCodeRoundFixes(l Ledger, work codeRoundSelection, beads []bd.Issue, merged map[string]bool, landings []TaskLanding, tip, cycle string, verify bool) (Ledger, []FixVerificationItem) {
	byEntry := entryBeads(beads)
	var items []FixVerificationItem
	for _, id := range work.Compulsory {
		e, ok := l.Entry(id)
		if !ok || !live(e) || (e.Severity == SeverityBlocking && !verify) {
			continue
		}
		fixes, filed := latestFix(e, byEntry[e.Ref()])
		if !filed || !fixBeadsLanded(fixes, merged) {
			continue
		}
		accepted := codeTaskFixRanges(fixes, landings)
		if len(accepted) == 0 {
			continue
		}
		changes := formatCodeFixRanges(accepted)
		bound, key, ok := l.BindFixVerification(id, tip)
		if !ok {
			continue
		}
		l = bound
		if e.Severity == SeverityShouldFix {
			receipt := FixVerificationReceipt{FixVerificationKey: key, Disposition: FixUnverified,
				Evidence: "No approving task review matches this finding, attempt, and accepted head."}
			if !slices.ContainsFunc(accepted, func(landing TaskLanding) bool {
				r := landing.Review
				return !e.is(r.Entry) || r.AttemptSeq != key.AttemptSeq || r.Head != landing.Head || r.Verdict != verdictClean
			}) {
				receipt.Disposition, receipt.Evidence = FixVerified, "ordinary task review and recorded merge: "+changes
			}
			l = l.RecordFixVerification([]FixVerificationReceipt{receipt})
			continue
		}
		items = append(items, FixVerificationItem{FixVerificationKey: key, Site: "code-roast",
			Cycle: cycle, Base: work.Head, Changes: changes, Claim: e.Text})
	}
	return l, items
}

func codeTaskFixRanges(fixes []bd.Issue, landings []TaskLanding) []TaskLanding {
	var accepted []TaskLanding
	for _, fix := range fixes {
		i := slices.IndexFunc(landings, func(l TaskLanding) bool { return l.ID == fix.ID })
		if i < 0 || !validCodeLanding(landings[i]) {
			return nil
		}
		accepted = append(accepted, landings[i])
	}
	return accepted
}

func formatCodeFixRanges(landings []TaskLanding) string {
	lines := make([]string, 0, len(landings))
	for _, landing := range landings {
		lines = append(lines, codeFixRange(landing))
	}
	return strings.Join(lines, "\n")
}
