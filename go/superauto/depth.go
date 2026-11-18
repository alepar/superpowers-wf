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
	Source: "fix-loop depth for every fix loop: quick, standard, deep, or a number N of (2 fix + 1 step-back) cycles before 2 finishing iterations"}

// FixDepth is a parsed depth: Cycles is N.
type FixDepth struct{ Cycles int }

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
func (d FixDepth) FixRounds() int { return 3*d.Cycles + 2 }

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

// depthPreflight refuses a malformed depth before the run starts.
func depthPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "fix-loop-depth", Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseFixDepth(c.Params[DepthParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass depth=quick, standard, deep or a cycle count such as depth=3"}
		}
		return nil
	}}
}
