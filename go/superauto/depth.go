package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// DepthParam is the run parameter that selects roast loop depth and judge panel size.
// On superauto, supercode, and superdesign it acts as an optional shorthand setting
// any unset design-roast / code-roast phase; on superroast it defaults to standard.
const DepthParam = "depth"

// DesignRoastParam and CodeRoastParam select per-phase roast depth (off|quick|standard|deep).
const (
	DesignRoastParam = "design-roast"
	CodeRoastParam   = "code-roast"
	DesignModeParam  = "design-mode"
)

// RoastDepth selects how many roast rounds and judges per finding a run uses.
type RoastDepth string

const (
	DepthOff      RoastDepth = "off"
	DepthQuick    RoastDepth = "quick"
	DepthStandard RoastDepth = "standard"
	DepthDeep     RoastDepth = "deep"
)

// DefaultDepth is the roast depth when superroast names none.
const DefaultDepth = DepthStandard

// Default phase roast depths for superauto, supercode, and superdesign.
const (
	DefaultDesignRoast = DepthStandard
	DefaultCodeRoast   = DepthQuick
)

// DesignMode selects whether the design phase runs autonomously or pauses at DesignGate.
type DesignMode string

const (
	DesignModeAutonomous  DesignMode = "autonomous"
	DesignModeInteractive DesignMode = "interactive"
)

// DefaultDesignMode is the design-mode default when neither param nor Options overrides it.
const DefaultDesignMode = DesignModeAutonomous

// DepthConfig is the resolved roast loop and panel configuration for a RoastDepth.
type DepthConfig struct {
	Depth          RoastDepth `json:"depth"`
	MaxRoastRounds int        `json:"maxRoastRounds"`
	SingleJudge    bool       `json:"singleJudge"`
	Off            bool       `json:"off,omitempty"`
}

var depthParamSpec = wf.ParamSpec{
	Name:   DepthParam,
	Value:  string(DefaultDepth),
	Source: "roast depth and judge panel size: quick (1 round, 1 judge), standard (2 rounds, 1 judge), deep (3 rounds, 3-judge panel)",
}

var depthShorthandParamSpec = wf.ParamSpec{
	Name:   DepthParam,
	Value:  "",
	Source: "optional shorthand setting unset design-roast/code-roast phases: quick, standard, or deep",
	Derive: func(wf.RunContext) (string, error) { return "", nil },
}

var designRoastParamSpec = wf.ParamSpec{
	Name:   DesignRoastParam,
	Value:  string(DefaultDesignRoast),
	Source: "design roast depth: off, quick (1 judge), standard (1-judge ground, single pass), or deep (3-judge panel); inherits --param depth when unset",
	Derive: func(rc wf.RunContext) (string, error) {
		if v := strings.TrimSpace(rc.Params[DepthParam]); v != "" {
			return v, nil
		}
		return string(DefaultDesignRoast), nil
	},
}

var codeRoastParamSpec = wf.ParamSpec{
	Name:   CodeRoastParam,
	Value:  string(DefaultCodeRoast),
	Source: "code roast depth: off, quick (max 1 round, 1 judge), standard (max 2 rounds, 1 judge), or deep (max 3 rounds, 3-judge panel); inherits --param depth when unset",
	Derive: func(rc wf.RunContext) (string, error) {
		if v := strings.TrimSpace(rc.Params[DepthParam]); v != "" {
			return v, nil
		}
		return string(DefaultCodeRoast), nil
	},
}

var designModeParamSpec = wf.ParamSpec{
	Name:   DesignModeParam,
	Value:  string(DefaultDesignMode),
	Source: "design gate mode: autonomous or interactive (pause at DesignGate for approve/revise/abort; non-autonomous options also pause)",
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

func parsePhaseRoast(name, s string, def RoastDepth) (DepthConfig, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		v = string(def)
	}
	switch RoastDepth(v) {
	case DepthOff:
		return DepthConfig{Depth: DepthOff, MaxRoastRounds: 0, SingleJudge: true, Off: true}, nil
	case DepthQuick:
		return DepthConfig{Depth: DepthQuick, MaxRoastRounds: 1, SingleJudge: true}, nil
	case DepthStandard:
		return DepthConfig{Depth: DepthStandard, MaxRoastRounds: 2, SingleJudge: true}, nil
	case DepthDeep:
		return DepthConfig{Depth: DepthDeep, MaxRoastRounds: 3, SingleJudge: false}, nil
	default:
		return DepthConfig{}, fmt.Errorf("%s %q: want off, quick, standard, or deep", name, s)
	}
}

// ParseDesignRoast reads a design-roast value; "" is DefaultDesignRoast (standard).
func ParseDesignRoast(s string) (DepthConfig, error) {
	return parsePhaseRoast(DesignRoastParam, s, DefaultDesignRoast)
}

// ParseCodeRoast reads a code-roast value; "" is DefaultCodeRoast (quick).
func ParseCodeRoast(s string) (DepthConfig, error) {
	return parsePhaseRoast(CodeRoastParam, s, DefaultCodeRoast)
}

// resolvePhaseRoast resolves a phase roast config from the phase param, falling back to
// depth when the phase param is empty, and finally to def.
func resolvePhaseRoast(name, phaseVal, depthVal string, def RoastDepth) DepthConfig {
	v := strings.TrimSpace(phaseVal)
	if v == "" {
		v = strings.TrimSpace(depthVal)
	}
	cfg, err := parsePhaseRoast(name, v, def)
	if err != nil {
		cfg, _ = parsePhaseRoast(name, "", def)
	}
	return cfg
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

// ParseDesignMode reads a design-mode value; "" is DefaultDesignMode (autonomous).
func ParseDesignMode(s string) (DesignMode, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return DefaultDesignMode, nil
	}
	switch DesignMode(v) {
	case DesignModeAutonomous, DesignModeInteractive:
		return DesignMode(v), nil
	default:
		return "", fmt.Errorf("%s %q: want autonomous or interactive", DesignModeParam, s)
	}
}

func normalizeDesignMode(s string) string {
	v := strings.TrimSpace(s)
	switch DesignMode(v) {
	case DesignModeAutonomous, DesignModeInteractive:
		return v
	default:
		return ""
	}
}

func isInteractiveDesign(designModeParam string, o Options) bool {
	return DesignMode(strings.TrimSpace(designModeParam)) == DesignModeInteractive || !o.Autonomous
}

// depthPreflight refuses a malformed depth value before the run starts.
func depthPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: DepthParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseDepth(c.Params[DepthParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass depth=quick|standard|deep, for example depth=standard"}
		}
		return nil
	}}
}

func designRoastPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: DesignRoastParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseDesignRoast(c.Params[DesignRoastParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass design-roast=off|quick|standard|deep, for example design-roast=standard"}
		}
		return nil
	}}
}

func codeRoastPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: CodeRoastParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseCodeRoast(c.Params[CodeRoastParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass code-roast=off|quick|standard|deep, for example code-roast=quick"}
		}
		return nil
	}}
}

func designModePreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: DesignModeParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseDesignMode(c.Params[DesignModeParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass design-mode=autonomous|interactive, for example design-mode=interactive"}
		}
		return nil
	}}
}
