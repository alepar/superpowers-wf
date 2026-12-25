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

// DesignRoastParam, CodeRoastParam, and ProductCritiqueParam select per-phase depth (off|quick|standard|deep).
const (
	DesignRoastParam     = "design-roast"
	CodeRoastParam       = "code-roast"
	ProductCritiqueParam = "product-critique"
	SpecOracleParam      = "spec-oracle"
	DesignModeParam      = "design-mode"
	BaselineSuiteParam   = "baseline-suite"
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

// Default phase roast/critique depths for superauto, supercode, and superdesign.
const (
	DefaultDesignRoast     = DepthStandard
	DefaultCodeRoast       = DepthQuick
	DefaultProductCritique = DepthStandard
	DefaultSpecOracle      = DepthStandard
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
	SkipJudging    bool       `json:"skipJudging,omitempty"`
	StepBack       bool       `json:"stepBack,omitempty"`
	SingleJudge    bool       `json:"singleJudge"`
	SingleScout    bool       `json:"singleScout,omitempty"`
	Off            bool       `json:"off,omitempty"`
}

var depthParamSpec = wf.ParamSpec{
	Name:   DepthParam,
	Value:  string(DefaultDepth),
	Source: "roast depth and judge panel size: quick (1 round, full lane scouts + dedupe only, skip judging), standard (1 round, full lane scouts, 1 judge), deep (max 2 rounds, 3-judge panel)",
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
	Source: "design roast depth: off, quick (1 round, full lenses + dedupe only, skip judging and DesignStepBack), standard (default: 1 round, full lenses, 1-judge ground + DesignStepBack), or deep (max 2 rounds, 3-judge panel, DesignStepBack each round, round-2 delta spec diff); inherits --param depth when unset",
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
	Source: "code roast depth: off, quick (default: 1 round, full lane scouts + dedupe only, skip judging and StepBack), standard (1 round, full lane scouts, 1 judge + StepBack), or deep (max 2 rounds, 3-judge panel, StepBack each round, round-2 delta diff); inherits --param depth when unset",
	Derive: func(rc wf.RunContext) (string, error) {
		if v := strings.TrimSpace(rc.Params[DepthParam]); v != "" {
			return v, nil
		}
		return string(DefaultCodeRoast), nil
	},
}

// ProductCritiqueConfig is the resolved configuration for ProductCritique.
type ProductCritiqueConfig struct {
	Depth     RoastDepth `json:"depth"`
	MaxRounds int        `json:"maxRounds"`
	Off       bool       `json:"off,omitempty"`
}

var productCritiqueParamSpec = wf.ParamSpec{
	Name:   ProductCritiqueParam,
	Value:  string(DefaultProductCritique),
	Source: "product critique depth: off, quick (1 round, human UX), standard (max 2 rounds, blinded first-time user), or deep (max 2 rounds, blinded user + captured artifacts); inherits --param depth when unset",
	Derive: func(rc wf.RunContext) (string, error) {
		if v := strings.TrimSpace(rc.Params[DepthParam]); v != "" {
			return v, nil
		}
		return string(DefaultProductCritique), nil
	},
}

var designModeParamSpec = wf.ParamSpec{
	Name:   DesignModeParam,
	Value:  string(DefaultDesignMode),
	Source: "design gate mode: autonomous or interactive (pause at DesignGate for approve/revise/abort; non-autonomous options also pause)",
}

var baselineSuiteParamSpec = wf.ParamSpec{
	Name:   BaselineSuiteParam,
	Value:  "off",
	Source: "optional pre-work baseline test-suite capture on the integration branch: off (default) or on",
}

// SpecOracleConfig is the resolved configuration for SpecOracle.
type SpecOracleConfig struct {
	Depth   RoastDepth `json:"depth"`
	Enabled bool       `json:"enabled"`
}

var specOracleParamSpec = wf.ParamSpec{
	Name:   SpecOracleParam,
	Value:  string(DefaultSpecOracle),
	Source: "pre-code independent SpecOracle acceptance suite: off, quick (off), standard (on), deep (on), or on; inherits --param depth when unset",
	Derive: func(rc wf.RunContext) (string, error) {
		if v := strings.TrimSpace(rc.Params[DepthParam]); v != "" {
			return v, nil
		}
		return string(DefaultSpecOracle), nil
	},
}

// ParseDepth reads a depth value; "" is the default.
func ParseDepth(s string) (DepthConfig, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		v = string(DefaultDepth)
	}
	switch RoastDepth(v) {
	case DepthQuick:
		return DepthConfig{Depth: DepthQuick, MaxRoastRounds: 1, SkipJudging: true, StepBack: false, SingleJudge: true, SingleScout: false}, nil
	case DepthStandard:
		return DepthConfig{Depth: DepthStandard, MaxRoastRounds: 1, SkipJudging: false, StepBack: true, SingleJudge: true, SingleScout: false}, nil
	case DepthDeep:
		return DepthConfig{Depth: DepthDeep, MaxRoastRounds: 2, SkipJudging: false, StepBack: true, SingleJudge: false, SingleScout: false}, nil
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
		return DepthConfig{Depth: DepthOff, MaxRoastRounds: 0, SkipJudging: true, SingleJudge: true, Off: true}, nil
	case DepthQuick:
		return DepthConfig{Depth: DepthQuick, MaxRoastRounds: 1, SkipJudging: true, StepBack: false, SingleJudge: true, SingleScout: false}, nil
	case DepthStandard:
		return DepthConfig{Depth: DepthStandard, MaxRoastRounds: 1, SkipJudging: false, StepBack: true, SingleJudge: true, SingleScout: false}, nil
	case DepthDeep:
		return DepthConfig{Depth: DepthDeep, MaxRoastRounds: 2, SkipJudging: false, StepBack: true, SingleJudge: false, SingleScout: false}, nil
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

// ParseProductCritique reads a product-critique value; "" is DefaultProductCritique (standard).
func ParseProductCritique(s string) (ProductCritiqueConfig, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		v = string(DefaultProductCritique)
	}
	switch RoastDepth(v) {
	case DepthOff:
		return ProductCritiqueConfig{Depth: DepthOff, MaxRounds: 0, Off: true}, nil
	case DepthQuick:
		return ProductCritiqueConfig{Depth: DepthQuick, MaxRounds: 1}, nil
	case DepthStandard:
		return ProductCritiqueConfig{Depth: DepthStandard, MaxRounds: 2}, nil
	case DepthDeep:
		return ProductCritiqueConfig{Depth: DepthDeep, MaxRounds: 2}, nil
	default:
		return ProductCritiqueConfig{}, fmt.Errorf("%s %q: want off, quick, standard, or deep", ProductCritiqueParam, s)
	}
}

func resolveProductCritique(phaseVal, depthVal string) ProductCritiqueConfig {
	v := strings.TrimSpace(phaseVal)
	if v == "" {
		v = strings.TrimSpace(depthVal)
	}
	cfg, err := ParseProductCritique(v)
	if err != nil {
		cfg, _ = ParseProductCritique("")
	}
	return cfg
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

func productCritiquePreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: ProductCritiqueParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseProductCritique(c.Params[ProductCritiqueParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass product-critique=off|quick|standard|deep, for example product-critique=standard"}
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

// ParseBaselineSuite parses baseline-suite ("" or "off" -> false; "on" -> true).
func ParseBaselineSuite(s string) (bool, error) {
	switch strings.TrimSpace(s) {
	case "", "off":
		return false, nil
	case "on":
		return true, nil
	default:
		return false, fmt.Errorf("%s %q: want off or on", BaselineSuiteParam, s)
	}
}

func baselineSuitePreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: BaselineSuiteParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseBaselineSuite(c.Params[BaselineSuiteParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass baseline-suite=off|on, for example baseline-suite=on"}
		}
		return nil
	}}
}

// ParseSpecOracle reads a spec-oracle value; "" is DefaultSpecOracle (standard -> Enabled: true).
func ParseSpecOracle(s string) (SpecOracleConfig, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		v = string(DefaultSpecOracle)
	}
	switch v {
	case string(DepthOff):
		return SpecOracleConfig{Depth: DepthOff, Enabled: false}, nil
	case string(DepthQuick):
		return SpecOracleConfig{Depth: DepthQuick, Enabled: false}, nil
	case string(DepthStandard), "on":
		return SpecOracleConfig{Depth: DepthStandard, Enabled: true}, nil
	case string(DepthDeep):
		return SpecOracleConfig{Depth: DepthDeep, Enabled: true}, nil
	default:
		return SpecOracleConfig{}, fmt.Errorf("%s %q: want off, on, quick, standard, or deep", SpecOracleParam, s)
	}
}

func resolveSpecOracle(phaseVal, depthVal string) SpecOracleConfig {
	v := strings.TrimSpace(phaseVal)
	if v == "" {
		v = strings.TrimSpace(depthVal)
	}
	cfg, err := ParseSpecOracle(v)
	if err != nil {
		cfg, _ = ParseSpecOracle("")
	}
	return cfg
}

func specOraclePreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: SpecOracleParam, Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseSpecOracle(c.Params[SpecOracleParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass spec-oracle=off|on|quick|standard|deep, for example spec-oracle=standard"}
		}
		return nil
	}}
}
