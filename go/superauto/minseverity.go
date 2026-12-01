package superauto

import (
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// MinSeverityParam is the run parameter that selects the minimum suggested
// severity routed to judge panels.
const MinSeverityParam = "min-severity"

// DefaultMinSeverity is the minimum suggested severity when the run names none.
const DefaultMinSeverity = "should-fix"

var minSeverityParamSpec = wf.ParamSpec{
	Name:   MinSeverityParam,
	Value:  DefaultMinSeverity,
	Source: "minimum suggested severity routed to judge panels: blocking, should-fix, or nit",
}

// ParseMinSeverity reads a min-severity value; "" is the default.
func ParseMinSeverity(s string) (string, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return DefaultMinSeverity, nil
	}
	switch v {
	case "blocking", "should-fix", "nit":
		return v, nil
	default:
		return "", fmt.Errorf("min-severity %q: want blocking, should-fix, or nit", s)
	}
}

// minSeverityValue is the run's min-severity from the parameter's value;
// preflight refuses a malformed value, so one here (an adopted run's) reads as the default.
func minSeverityValue(v string) string {
	ms, err := ParseMinSeverity(v)
	if err != nil {
		return DefaultMinSeverity
	}
	return ms
}

// minSeverityPreflight refuses a malformed min-severity value before the run starts.
func minSeverityPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "min-severity", Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseMinSeverity(c.Params[MinSeverityParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass min-severity=blocking|should-fix|nit, for example min-severity=should-fix"}
		}
		return nil
	}}
}
