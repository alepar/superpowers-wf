package superauto

// The reasons an edge is an intentional non-success end (wf Edge.Ends, the
// soundness lint's A1). Each flagged stop takes the one that says why no
// state of the run can carry on from it.
const (
	endsEnvironment = "a tool or record the run needs failed; nothing in the run can repair it"
	endsBadInput    = "the run was handed input it cannot use; whoever started it must correct it"
	endsHuman       = "a human must decide before the run can go on"
	endsCap         = "a bounded loop spent its cap without settling"
	endsStalled     = "no route can make progress; the run reports stalled with its cause"
	endsDegraded    = "the review could not be completed; its result is degraded"
	endsBlocked     = "work is held on a blocker bead; a human closes it and the run is resumed"
	// endsScopeHold: scope grading handed the work back. No blocker bead is
	// filed; the hand-back names the work, and a resume grades again
	// (sw-cl86).
	endsScopeHold = "scope grading handed the work back (nothing in it is within the request, or the accepted request changed); the hand-back names the work, and a resume after the request or the work changes grades it again"
	endsBudget    = "the run's budget is spent"
	endsOutage    = "the harness or the provider is unavailable"
	endsRestart   = "the plugin changed under the run; it restarts on the new one"
	// endsTrackerUnrepaired is a known gap, not intent (graph-gate plan E2):
	// the tracker refused a write and no repair is wired yet. The sites are
	// pinned in knownUnrepaired.
	endsTrackerUnrepaired = "tracker refused a write; restart after fixing the tracker (no repair wired yet: a known gap)"
)
