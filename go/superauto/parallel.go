package superauto

import (
	"fmt"
	"runtime"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// ParallelParam is the run parameter that sets the target worker concurrency
// for TaskGraph and FixTasks.
const ParallelParam = "parallel"

// MaxParallel is the upper bound on task/fix worker concurrency.
const MaxParallel = 64

// DefaultParallel returns the default worker concurrency: 2*CPUs, at least 4,
// capped at MaxParallel.
func DefaultParallel() int {
	return min(MaxParallel, max(4, runtime.NumCPU()*2))
}

var parallelParamSpec = wf.ParamSpec{
	Name:   ParallelParam,
	Value:  "<2*cpus>",
	Source: fmt.Sprintf("max concurrent task/fix workers (1..%d, default 2*CPUs, min 4)", MaxParallel),
	Derive: func(wf.RunContext) (string, error) { return strconv.Itoa(DefaultParallel()), nil },
}

// ParseParallel reads a worker concurrency value; "" is DefaultParallel().
func ParseParallel(s string) (int, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return DefaultParallel(), nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 || n > MaxParallel {
		return 0, fmt.Errorf("parallel %q: want a whole number between 1 and %d", s, MaxParallel)
	}
	return n, nil
}

// parallelValue is the run's concurrency from the parameter's value; preflight
// refuses a malformed value, so an adopted/unparsed value reads as DefaultParallel().
func parallelValue(v string) int {
	n, err := ParseParallel(v)
	if err != nil {
		return DefaultParallel()
	}
	return n
}

// parallelPreflight refuses a malformed parallel parameter before the run starts.
func parallelPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: ParallelParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseParallel(c.Params[ParallelParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: fmt.Sprintf("pass parallel=<N> (1..%d), for example parallel=16", MaxParallel)}
		}
		return nil
	}}
}
