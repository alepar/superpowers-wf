package superauto

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// DesignRoundsParam is the run parameter that caps the design roast's rounds
// (roast policy rule 3, vision 2026-11-20): by default two, after which the
// design goes on with its open findings parked (not ready), whatever the
// depth. A run without it (adopted from before the parameter) reads "" and
// gets the default.
const DesignRoundsParam = "design-rounds"

// DefaultDesignRounds is the design roast's round budget when the run names
// none.
const DefaultDesignRounds = 2

var designRoundsParamSpec = wf.ParamSpec{Name: DesignRoundsParam, Value: strconv.Itoa(DefaultDesignRounds),
	Source: "the most design roast rounds a run takes; after the last the design goes on with its open findings parked"}

// ParseDesignRounds reads a design round budget; "" is the default.
func ParseDesignRounds(s string) (int, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return DefaultDesignRounds, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("design-rounds %q: want a whole number of rounds, at least 1", s)
	}
	return n, nil
}

// designRoundsValue is the run's design round budget from the parameter's
// value; the preflight refuses a malformed value, so one here (an adopted
// run's) reads as the default.
func designRoundsValue(v string) int {
	n, err := ParseDesignRounds(v)
	if err != nil {
		return DefaultDesignRounds
	}
	return n
}

// designRoundsPreflight refuses a malformed design round budget before the
// run starts.
func designRoundsPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "design-rounds", Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseDesignRounds(c.Params[DesignRoundsParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass design-rounds=<N>, for example design-rounds=2"}
		}
		return nil
	}}
}
