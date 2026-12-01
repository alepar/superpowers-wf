package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// DepthParam is the run parameter that selects roast loop depth and judge panel size.
// A run without it (adopted from before the parameter) reads "" and gets the default.
const DepthParam = "depth"

// RoastDepth selects how many roast rounds and judges per finding a run uses.
type RoastDepth string

const (
	DepthQuick    RoastDepth = "quick"
	DepthStandard RoastDepth = "standard"
	DepthDeep     RoastDepth = "deep"
)

// DefaultDepth is the roast depth when the run names none.
const DefaultDepth = DepthStandard

// DepthConfig is the resolved roast loop and panel configuration for a RoastDepth.
type DepthConfig struct {
	Depth          RoastDepth `json:"depth"`
	MaxRoastRounds int        `json:"maxRoastRounds"`
	SingleJudge    bool       `json:"singleJudge"`
}

var depthParamSpec = wf.ParamSpec{
	Name:   DepthParam,
	Value:  string(DefaultDepth),
	Source: "roast depth and judge panel size: quick (1 round, 1 judge), standard (2 rounds, 1 judge), deep (3 rounds, 3-judge panel)",
}

// ParseDepth reads a depth value; "" is the default.
func ParseDepth(s string) (DepthConfig, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		v = string(DefaultDepth)
	}
	switch RoastDepth(v) {
	case DepthQuick:
		return DepthConfig{Depth: DepthQuick, MaxRoastRounds: 1, SingleJudge: true}, nil
	case DepthStandard:
		return DepthConfig{Depth: DepthStandard, MaxRoastRounds: 2, SingleJudge: true}, nil
	case DepthDeep:
		return DepthConfig{Depth: DepthDeep, MaxRoastRounds: 3, SingleJudge: false}, nil
	default:
		return DepthConfig{}, fmt.Errorf("depth %q: want quick, standard, or deep", s)
	}
}

// depthValue is the run's depth config from the parameter's value; preflight
// refuses a malformed value, so one here (an adopted run's) reads as the default.
func depthValue(v string) DepthConfig {
	cfg, err := ParseDepth(v)
	if err != nil {
		cfg, _ = ParseDepth("")
	}
	return cfg
}

// depthPreflight refuses a malformed depth value before the run starts.
func depthPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "depth", Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseDepth(c.Params[DepthParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass depth=quick|standard|deep, for example depth=standard"}
		}
		return nil
	}}
}
