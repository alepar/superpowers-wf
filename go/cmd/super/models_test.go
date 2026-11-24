package main

import (
	"bytes"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// super models <entry> prints the --model-map form and, per tier the entry's
// definition uses, the agent steps that run at it, read from the dispatch
// hints: a step lands under its own tier, and an unused tier is not listed.
func TestModelsVerbListsTheEntrysTiers(t *testing.T) {
	var out, errb bytes.Buffer
	if code := models([]string{superauto.EntrySuperCode}, &out, &errb); code != 0 {
		t.Fatalf("exit %d: %s", code, errb.String())
	}
	for _, want := range []string{modelMapForm, modelMapKeys, modelMapVerbs, modelMapScope, "tiers supercode uses",
		"  top       RoastDedupe, RoastReporter\n",
		"steps with their own effort, which <tier>.effort and all.effort do not change: FinalRev=high, Sweep=low, Triage=high", "'" + wf.EffortHarnessDefault + "'"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	for _, r := range superauto.Registrations() {
		if r.Def.Name() != superauto.EntrySuperCode {
			continue
		}
		steps := tierSteps(wf.Inspect(r.Def))
		if !slices.Contains(steps[wf.TierStandard], "Implement") || !slices.Contains(steps[wf.TierStrong], "FinalRev") {
			t.Errorf("tiers: %v", steps)
		}
		if want := []string{"RoastDedupe", "RoastReporter"}; !slices.Equal(steps[wf.TierTop], want) {
			t.Errorf("supercode top tier = %v, want %v", steps[wf.TierTop], want)
		}
	}
	for _, args := range [][]string{nil, {"nosuch"}, {"--help"}} {
		out.Reset()
		errb.Reset()
		if code := models(args, &out, &errb); code != 2 || errb.Len() == 0 {
			t.Errorf("%v: exit %d, stderr %q", args, code, errb.String())
		}
	}
}

func TestModelsListsScopeGradeOnlyForSuperAuto(t *testing.T) {
	for _, entry := range []string{superauto.EntrySuperAuto, superauto.EntrySuperDesign, superauto.EntrySuperCode} {
		t.Run(entry, func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := models([]string{entry}, &out, &errb); code != 0 {
				t.Fatalf("exit %d: %s", code, errb.String())
			}
			if has := strings.Contains(out.String(), "ScopeGradeReview"); has != (entry == superauto.EntrySuperAuto) {
				t.Errorf("ScopeGradeReview listed for %s: %t", entry, has)
			}
		})
	}
}
