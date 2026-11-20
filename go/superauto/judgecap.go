package superauto

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// JudgeCapParam is the run parameter that caps how many candidates one roast
// round judges (roast policy rule 2, vision 2026-11-20): the top N by
// severity take a panel, the rest are reported unjudged. A run without it
// (adopted from before the parameter) reads "" and gets the default.
const JudgeCapParam = "judge-cap"

// DefaultJudgeCap is the judged-candidate cap when the run names none.
const DefaultJudgeCap = 12

var judgeCapParamSpec = wf.ParamSpec{Name: JudgeCapParam, Value: strconv.Itoa(DefaultJudgeCap),
	Source: "how many candidates one roast round judges: the top N by severity (Blocking, then Should-fix); the rest are reported unjudged"}

// ParseJudgeCap reads a judge cap; "" is the default.
func ParseJudgeCap(s string) (int, error) {
	v := strings.TrimSpace(s)
	if v == "" {
		return DefaultJudgeCap, nil
	}
	n, err := strconv.Atoi(v)
	if err != nil || n < 1 {
		return 0, fmt.Errorf("judge-cap %q: want a whole number of candidates, at least 1", s)
	}
	return n, nil
}

// judgeCapValue is the run's judge cap from the parameter's value; the
// preflight refuses a malformed value, so one here (an adopted run's) reads as
// the default.
func judgeCapValue(v string) int {
	n, err := ParseJudgeCap(v)
	if err != nil {
		return DefaultJudgeCap
	}
	return n
}

// judgeCapPreflight refuses a malformed judge cap before the run starts.
func judgeCapPreflight() wf.PreflightCheck {
	return wf.PreflightCheck{Name: "judge-cap", Run: func(c wf.PreflightContext) *wf.Refusal {
		if _, err := ParseJudgeCap(c.Params[JudgeCapParam]); err != nil {
			return &wf.Refusal{Cause: err.Error(), Remedy: "pass judge-cap=<N>, for example judge-cap=12"}
		}
		return nil
	}}
}
