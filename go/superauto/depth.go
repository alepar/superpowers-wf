package superauto

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// DepthParam is the run parameter that sets how deep every fix loop goes
// (fix-loop-depth spec, super-workflow docs/plans/fix-loop-depth.md). It is a
// run parameter, not an Options field: Options rides in every child seam, so
// a new field would make held runs unadoptable. Read it with c.Param and
// ParseFixDepth, never as a {depth} placeholder: a run without it (adopted
// from before the parameter existed) reads "" through c.Param and gets the
// standard depth, while an unresolved placeholder blocks the state. The run
// records it in run_started; the fix loops report it where they record their
// rounds, not in run.md's creation, whose argv every historical journal pins.
const DepthParam = "depth"

// The depth presets. A cycle is 2 fix iterations followed by 1 forced
// step-back; a run of the loop is N cycles followed by 2 finishing
// iterations.
const (
	DepthQuick    = "quick"    // N = 0: 2 iterations, no forced step-back
	DepthStandard = "standard" // N = 1: (2+1) + 2
	DepthDeep     = "deep"     // N = 2: (2+1) + (2+1) + 2
)

// depthParamSpec registers the depth for the entries that run fix loops.
var depthParamSpec = wf.ParamSpec{Name: DepthParam, Value: DepthStandard,
	Source: "fix-loop depth for every fix loop: quick, standard, deep, or a number N from 0 to 20 of (2 fix + 1 step-back) cycles before 2 finishing iterations"}

// FixDepth is a parsed depth: Cycles is N. When Limited, Limit caps the fix
// rounds below the schedule's, zero included (the design roast's round
// budget, roast policy rule 3); the step-backs keep their places inside it.
type FixDepth struct {
	Cycles  int
	Limit   int
	Limited bool
}

// ParseFixDepth reads a depth value; "" is the standard depth.
func ParseFixDepth(s string) (FixDepth, error) {
	switch v := strings.TrimSpace(s); v {
	case "", DepthStandard:
		return FixDepth{Cycles: 1}, nil
	case DepthQuick:
		return FixDepth{Cycles: 0}, nil
	case DepthDeep:
		return FixDepth{Cycles: 2}, nil
	default:
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 || strconv.Itoa(n) != v {
			return FixDepth{}, fmt.Errorf("depth %q: want quick, standard, deep or a whole number of cycles from 0 to %d", s, MaxFixDepthCycles)
		}
		if n > MaxFixDepthCycles {
			return FixDepth{}, fmt.Errorf("depth %q: at most %d cycles (%d fix rounds per loop)", s, MaxFixDepthCycles, FixDepth{Cycles: MaxFixDepthCycles}.FixRounds())
		}
		return FixDepth{Cycles: n}, nil
	}
}

// MaxFixDepthCycles caps a custom depth: 20 cycles is 62 fix rounds per loop,
// far past any useful depth, and keeps the round arithmetic exact.
const MaxFixDepthCycles = 20

// FixRounds is the loop's maximum number of fix rounds: 3N + 2. It is a
// maximum, not a quota: a loop that converges stops early.
func (d FixDepth) FixRounds() int {
	if n := 3*d.Cycles + 2; !d.Limited || n < d.Limit {
		return n
	}
	return d.Limit
}

// ForcedStepBack reports whether fix round r (1-based) is a forced step-back
// round: the third round of each of the N cycles.
func (d FixDepth) ForcedStepBack(r int) bool { return r >= 3 && r%3 == 0 && r <= 3*d.Cycles }

// String is the depth as run.md records it.
func (d FixDepth) String() string {
	switch d.Cycles {
	case 0:
		return DepthQuick
	case 1:
		return DepthStandard
	case 2:
		return DepthDeep
	}
	return strconv.Itoa(d.Cycles)
}

// Describe is the depth as run.md's depth: line records it.
func (d FixDepth) Describe() string {
	cycles := "cycles"
	if d.Cycles == 1 {
		cycles = "cycle"
	}
	return fmt.Sprintf("%s (%d %s; at most %d fix rounds per loop)", d, d.Cycles, cycles, d.FixRounds())
}

// fixStep is what a fix loop does with a review that still has open
// findings.
type fixStep int

const (
	fixRepair   fixStep = iota // an ordinary fix round
	fixStepBack                // the cycle's forced step-back round
	fixPark                    // the schedule is spent: park the open findings and go on
)

// Step is the loop's next move after done fix rounds: the next round when
// the schedule has one, a step-back when that round is a cycle's third, and
// parking once all FixRounds have run.
func (d FixDepth) Step(done int) fixStep {
	switch r := done + 1; {
	case r > d.FixRounds():
		return fixPark
	case d.ForcedStepBack(r):
		return fixStepBack
	}
	return fixRepair
}

// Finishing reports whether fix round r (1-based) is one of the schedule's
// finishing rounds, after its N cycles: a run's last fix rounds.
func (d FixDepth) Finishing(r int) bool { return r > 3*d.Cycles }

// cycleOf is the 1-based cycle fix round r falls in; the finishing rounds
// after the N cycles fall past N.
func cycleOf(r int) int { return (r + 2) / 3 }

// StepBackAllowed reports whether the fix round after done rounds may take a
// step-back (a redesign), given lastCycle, the cycle of the latest step-back
// taken (0 for none): one per cycle, inside the N cycles, so a step-back the
// model chooses early in a cycle is that cycle's and adds no rounds
// (fix-loop-depth §3), and a cycle that took none banks nothing for the next.
// The finishing rounds and quick (N = 0) take none.
func (d FixDepth) StepBackAllowed(done, lastCycle int) bool {
	k := cycleOf(done + 1)
	return k <= d.Cycles && lastCycle < k
}

// StepBackForced reports whether the fix round after done rounds is a forced
// step-back: the third round of a cycle that has not yet taken its
// step-back.
func (d FixDepth) StepBackForced(done, lastCycle int) bool {
	return d.ForcedStepBack(done+1) && d.StepBackAllowed(done, lastCycle)
}

// legacySchedule is an adopted pre-schedule run's fix rounds done and the
// cycle of its latest step-back, from its old counters (redesigns:
// redesignCyclesDesign, the redesigns started). A redesign started but not
// applied (redesigns > applied) may be in flight: its edge into Amend was
// journaled before roastDesignRound moved, so it is this round's (done + 1),
// and the completing edge, applied or aborted, must count it; an aborted
// earlier one is read the same way, the conservative side. Otherwise the
// latest redesign is read as the last completed round's.
func legacySchedule(roastRounds, applied, extensionRounds, redesigns int) (done, lastCycle int) {
	done = legacyFixRounds(roastRounds, applied, extensionRounds)
	switch {
	case redesigns > applied:
		lastCycle = cycleOf(done + 1)
	case redesigns > 0:
		lastCycle = cycleOf(done)
	}
	return done, lastCycle
}

// legacyFixRounds is the fix rounds a design loop journaled before
// designFixRound existed had done, from the counters it did journal: one
// roast round to start, plus one per fix round, plus at least two per applied
// redesign (its amend rounds and the re-roast) and one for the extension
// round. Reading each redesign as exactly two can only overcount the fix
// rounds, so an adopted run never gets more than its remaining budget.
func legacyFixRounds(roastRounds, redesignsApplied, extensionRounds int) int {
	return max(0, roastRounds-1-redesignsApplied-extensionRounds)
}

// maxFixRounds bounds every fix loop whatever the depth: the engine's visit
// caps are constants, and the depth schedule routes well inside them.
var maxFixRounds = FixDepth{Cycles: MaxFixDepthCycles}.FixRounds()

// fixDepthOf is the run's depth. The preflight refuses a malformed value, so
// one here (an adopted run's) reads as standard.
func fixDepthOf(c wf.Ctx, p wf.Param) FixDepth {
	d, err := ParseFixDepth(c.Param(p))
	if err != nil {
		return FixDepth{Cycles: 1}
	}
	return d
}

// depthRecord writes run.md's depth: line, on the edge a design level's tree
// is first filed on (the first fix loop starts there). A run adopted from
// before fix-loop depth that is already past Decompose does not backfill it,
// nor the promotion ledger entries of the reviews it ran before; it reads the
// depth as standard from here on.
func depthRecord(c wf.Ctx, p wf.Param) wf.Effect {
	return setRunField(wf.KeyWith("run-depth", wf.Template("{slug}")), "depth", fixDepthOf(c, p).Describe())
}

// depthPreflight refuses a malformed depth before the run starts.
func depthPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "fix-loop-depth", Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseFixDepth(c.Params[DepthParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass depth=quick, standard, deep or a cycle count such as depth=3"}
		}
		return nil
	}}
}
