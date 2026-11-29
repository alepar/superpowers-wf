package superauto

import (
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The suite gates a round, not only the end (loud-failures B6). After a Code
// round that merged something, the full suite runs on the integration branch
// under the run's merge lock, before the next round is handed out. A red
// suite files one fix bead under the epic, which the next round implements.
// Each measured round is judged on its own: red right after a red that filed
// (or found) a fix bead stops the run as stalled, whether that bead is still
// open or was closed; red after a green round, with a fix bead still open,
// files nothing more; any other red files a bead.

type (
	RoundSuiteGate           struct{}
	RoundSuite               struct{}
	RoundSuiteRed            struct{}
	RoundSuiteTrackerRefused struct{}
	RoundSuiteTrackerRepair  struct{}
)

// roundSuiteRedOut is RoundSuiteRed's reading of a red round suite.
type roundSuiteRedOut struct {
	Action string `json:"action"` // roundSuiteFile, roundSuiteOpen or roundSuiteEscalate
	BeadID string `json:"beadId"` // the open fix bead found, "" when this round files one
	// Measured is the measured round this red is (roundSuites when it was
	// read): the next measured round red too escalates.
	Measured int    `json:"measured"`
	Tip      string `json:"tip"`
	Summary  string `json:"summary"`
}

const (
	roundSuiteFile     = "file"
	roundSuiteOpen     = "open"
	roundSuiteEscalate = "escalate"
	roundSuiteTitle    = "Round suite red"
)

// wireRoundSuite declares the round suite between the progress snapshot and
// next (the next round's CloseReady); it returns the state the progress edge
// enters. stalled is the run's stalled stop.
func wireRoundSuite(d *wf.Def, suite wf.Param, next, stalled wf.State) wf.State {
	gate := wf.NewCompute[RoundSuiteGate](d, func(c wf.Ctx) (bool, error) {
		return strings.TrimSpace(c.Param(suite)) != "", nil
	})
	roundSuite := SuiteStep[RoundSuite](d, SuiteFlags{Round: true})
	measured := d.Counter("roundSuites")
	// Every reader of the integration tip holds the run's merge lock (the
	// task child's Merge, Rebase and BuildCheck hold the same lock).
	wf.Hold(roundSuite, d.Lock("merge", wf.LockRunKey))
	receipt, tree := ObserveSuiteReceipt(), bd.ListByLabel("sp:{epic}")
	var red *wf.Compute[RoundSuiteRed, roundSuiteRedOut]
	red = wf.NewCompute[RoundSuiteRed](d, func(c wf.Ctx) (roundSuiteRedOut, error) {
		return readRoundSuiteRed(c, receipt, tree, wf.ComputedOf(c, red), c.Count(measured))
	}).Observes(receipt, tree)

	measure, skip := gate.To(roundSuite, "suite command set").With(measured.Inc()), gate.To(next, "no suite command: round not measured")
	gate.Route(func(set bool, _ wf.Ctx) wf.Edge[RoundSuiteGate] {
		if set {
			return measure
		}
		return skip
	}, measure, skip)

	green := roundSuite.To(next, "round suite green")
	unmeasured := roundSuite.To(next, "round suite not measured")
	toRed := roundSuite.To(red, "round suite red")
	roundSuite.Retry(wf.Attempts(2, roundSuite.To(next, "round suite failed to run twice: not measured")).
		OnClass(wf.Blocked, roundSuite.To(next, "round suite blocked: not measured")).
		// sw-y1sf: the engine cannot say whether the suite ran. Its measurement
		// is its own output, so nothing can re-check it: not measured, never
		// green.
		OnClass(wf.Uncertain, roundSuite.To(next, "round suite uncertain: not measured")))
	roundSuite.Route(func(r wf.RunResult, _ wf.Ctx) wf.Edge[RoundSuite] {
		m, err := ParseSuiteReceipt(r)
		switch {
		case err != nil || m.Status == "invalid" || m.Status == "unavailable":
			return unmeasured
		case m.Status == "pass":
			return green
		}
		return toRed.With(persistSuiteReceipt(r))
	}, green, unmeasured, toRed.With(persistSuiteReceipt(wf.RunResult{})))

	red.Retry(wf.Attempts(1, red.To(next, "round suite red, fix bead not decided: going on")).
		OnClass(wf.Unavailable, red.To(next, "round suite red, tracker unavailable: going on")).
		OnClass(wf.Blocked, red.To(trackerRepair[RoundSuiteTrackerRefused, RoundSuiteTrackerRepair](d, "{epic}", red, stalled), TrackerRefusedLabel)))
	filed, open := red.To(next, "fix bead filed"), red.To(next, "fix bead already open")
	stop := red.To(stalled, "suite still red after its fix bead's round").Ends(endsStalled)
	red.Route(func(o roundSuiteRedOut, _ wf.Ctx) wf.Edge[RoundSuiteRed] {
		switch o.Action {
		case roundSuiteEscalate:
			return stop
		case roundSuiteOpen:
			return open
		}
		return filed.With(fileFixBead(o.Tip, o.Summary))
	}, stop, open, filed.With(fileFixBead("{tip}", "{summary}")))
	return gate
}

// readRoundSuiteRed decides what a red round suite does: file the fix bead
// when none is open, file nothing while one is, and escalate once it has
// stayed open through roundSuiteRedCap red rounds.
func readRoundSuiteRed(c wf.Ctx, receipt wf.Observation[shell.Result], tree wf.Observation[[]bd.Issue], prev roundSuiteRedOut, measured int) (roundSuiteRedOut, error) {
	seen, err := wf.Observed(c, receipt)
	if err != nil {
		return roundSuiteRedOut{}, err
	}
	r, err := ParseSuiteReceiptFile(seen.Stdout)
	if err != nil {
		return roundSuiteRedOut{}, err
	}
	issues, err := wf.Observed(c, tree)
	if err != nil {
		return roundSuiteRedOut{}, err
	}
	return decideRoundSuiteRed(r, issues, prev, measured), nil
}

// decideRoundSuiteRed is readRoundSuiteRed's decision over the red receipt r
// of measured round measured, the epic's beads and the previous red decision.
func decideRoundSuiteRed(r wf.RunResult, issues []bd.Issue, prev roundSuiteRedOut, measured int) roundSuiteRedOut {
	m, _ := ParseSuiteReceipt(r)
	out := roundSuiteRedOut{Action: roundSuiteFile, Measured: measured, Tip: m.Tip, Summary: suiteGateResult(m.Status, r)}
	if len(out.Tip) > 7 {
		out.Tip = out.Tip[:7]
	}
	// The round straight after a red one that has its fix bead: the fix did
	// not turn the suite green, open or closed.
	if prev.Measured == measured-1 && (prev.Action == roundSuiteFile || prev.Action == roundSuiteOpen) {
		out.Action = roundSuiteEscalate
		return out
	}
	for _, is := range issues {
		if is.Status != bd.Closed && slices.Contains(is.Labels, kindLabel(kindFix)) && strings.HasPrefix(is.Title, roundSuiteTitle) {
			out.BeadID, out.Action = is.ID, roundSuiteOpen
		}
	}
	return out
}

// fileFixBead files the round's fix bead under the epic: keyed by the round,
// so a crash re-run of the round files it once.
func fileFixBead(tip, summary string) wf.Effect {
	title := wf.TextOf(roundSuiteTitle, wf.Template(" after round {ledgerRound}"))
	description := wf.TextOf("The full suite (", wf.Template("{"+SuiteParam+"}"), ") failed at ", tip, wf.Template(" after round {ledgerRound}: "), summary,
		"\n\nFix the failures on the integration branch. If a test is the defect, change it and say why. This bead is the round's suite gate (loud-failures B6); the suite runs again after the next round.")
	return codeFixIssue(wf.KeyWith("bd", wf.Template("sp:{epic}"), title), bd.Issue{
		Title: title.Raw(), Type: "task", Labels: []string{"sp:{epic}", kindLabel(kindFix)},
		Parent: "{epic}", RootLabel: "sp:{epic}", NoInheritLabels: true,
		Description: description.Raw(),
	}).WithTemplateArg(title, "issue", "Title").WithTemplateArg(description, "issue", "Description")
}
