package superauto

import (
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Root acceptance from Go facts (findings-contract plan VI, item 36). The root
// epic closes only when the run is ready and the human accepted it at the
// finish menu. No run.md approvals record is read: every input is a fact the
// Go run already holds.

// Root acceptance states: the human's decision, read from the finish menu.
const (
	RootAccepted  = "accepted"  // merge or pr
	RootPending   = "pending"   // keep, or the menu is not answered yet
	RootDiscarded = "discarded" // discard: the root stays open
)

// RootFacts are what the root-close gate reads.
type RootFacts struct {
	Epic string
	// Review is the final review after Readiness: Ready, and ReadyReasons when not.
	Review FinalReview
	// SuiteGreen is the suite green at the tip.
	SuiteGreen bool
	// OpenFindings are the ledger's open or escalated Blocking and Should-fix
	// entries (plan I3); see openLedgerFindings.
	OpenFindings []string
	// CloseEligible is `bd epic close-eligible` listing Epic.
	CloseEligible bool
	// Outcome is the finish menu's answer as its disposition; "" before it.
	Outcome FinishOutcome
}

// RootGate is the root-close decision. Close holds only when Ready and
// Acceptance is accepted; Why lists every failing condition otherwise.
type RootGate struct {
	Ready      bool     `json:"ready"`
	Acceptance string   `json:"acceptance"`
	Close      bool     `json:"close"`
	Why        []string `json:"why"`
	// Line is the run.md `root:` value that reports the decision.
	Line string `json:"rootLine"`
}

const rootOpenChildren = "epic not close-eligible: open children"

// RootGateOf is the one root-close gate: Finish's RootAcceptance, for
// super-auto and standalone supercode alike, each with its own finish menu
// answer. Autonomy never supplies acceptance: only a human menu
// answer of merge or pr is accepted.
func RootGateOf(f RootFacts) RootGate {
	if acc := rootAcceptanceOf(f.Outcome); acc == RootDiscarded {
		// The work is abandoned: readiness is moot, and the line says so alone.
		why := []string{"discarded: the root stays open"}
		return RootGate{Acceptance: acc, Why: why, Line: "open: " + why[0]}
	}
	why := []string{}
	if !f.Review.Ready {
		r := "final review not ready"
		if len(f.Review.ReadyReasons) > 0 {
			r += ": " + oneLineJoin(f.Review.ReadyReasons)
		}
		why = append(why, r)
	}
	if !f.SuiteGreen {
		why = append(why, "suite not green at the tip")
	}
	if len(f.OpenFindings) > 0 {
		why = append(why, "open findings: "+oneLineJoin(f.OpenFindings))
	}
	if !f.CloseEligible {
		why = append(why, rootOpenChildren)
	}
	g := RootGate{Ready: len(why) == 0, Acceptance: rootAcceptanceOf(f.Outcome)}
	if g.Acceptance == RootPending {
		why = append(why, rootPendingWhy(f.Epic, f.Outcome))
	}
	g.Close = g.Ready && g.Acceptance == RootAccepted
	g.Why = why
	g.Line = "open: " + strings.Join(why, "; ")
	if g.Close {
		g.Line = "closed: ready, acceptance accepted"
	}
	return g
}

// landedTip adds the landing's own condition for a caller that requires the
// landed tip (FinishInput.RequireLandedTip): the branch tip the merge or pr
// landed must be the reported one. A failure keeps the root open and is named
// first, since the gate's own conditions held or are listed after it.
func (g RootGate) landedTip(reported, landed string) RootGate {
	var why string
	switch {
	case landed == "":
		why = "landed tip unavailable"
	case landed != reported:
		why = "tip moved: reported " + reported + ", landed " + landed
	default:
		return g
	}
	g.Ready, g.Close = false, false
	g.Why = append([]string{why}, g.Why...)
	g.Line = "open: " + strings.Join(g.Why, "; ")
	return g
}

func rootAcceptanceOf(o FinishOutcome) string {
	switch o {
	case FinishMergedOutcome, FinishPROutcome:
		return RootAccepted
	case FinishDiscardedOutcome:
		return RootDiscarded
	}
	return RootPending
}

// oneLineJoin joins items with "; ", each collapsed to one line, so the run.md
// root line stays a single line.
func oneLineJoin(items []string) string {
	out := make([]string, len(items))
	for i, s := range items {
		out[i] = strings.Join(strings.Fields(s), " ")
	}
	return strings.Join(out, "; ")
}

func rootPendingWhy(epic string, o FinishOutcome) string {
	if o == FinishHandedOffOutcome {
		return "acceptance pending: the coordinator lands the branch, then bd close " + epic
	}
	return "acceptance pending: answer the finish menu (merge or pr accepts), or bd close " + epic
}

// openLedgerFindings is the findings ledger's open or escalated Blocking and
// Should-fix entries as "<id> [SEV] <anchor>" (plan I3), so ready is false
// while any is present.
func openLedgerFindings(l Ledger) []string { return l.OpenFindings() }

// ledgerUnreadable is the open finding a root gate reports when findings.json
// cannot be read: a corrupt ledger never reads as empty, so the root stays open.
const ledgerUnreadable = "findings ledger unreadable"

// observedOpenFindings reads the ledger for a root gate: its open findings, or
// ledgerUnreadable when the file cannot be read or parsed.
func observedOpenFindings(c wf.Ctx, o wf.Observation[shell.Result], requireObligation bool) []string {
	l, err := observedLedger(c, o)
	if err != nil {
		return []string{ledgerUnreadable}
	}
	l.requireObligation = requireObligation
	return openLedgerFindings(l)
}
