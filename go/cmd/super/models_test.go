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
		"  light     TestDiffAudit\n",
		"  standard  DesignTrim, ProductCritiqueVerify, ProductPolish, RebaseFix, RoastDedupe, RoastIdentityJudge, RoastJudgeExplore, RoastJudgeFileExplore, RoastSeatJudge, SpecExplore, SpecOracle, TaskWorker, VerifyRecover\n",
		"  strong    DeclineJudgeRun, Design, DesignRefine, ProductCritique, RoastExplore, RoastScoutRun, RoastScoutRunOther, SpecOracleAdjudicate, StepBack, TaskRecover\n"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("output lacks %q:\n%s", want, out.String())
		}
	}
	for _, r := range superauto.Registrations() {
		if r.Def.Name() != superauto.EntrySuperCode {
			continue
		}
		steps := tierSteps(wf.Inspect(r.Def))
		if !slices.Contains(steps[wf.TierStandard], "TaskWorker") || !slices.Contains(steps[wf.TierStandard], "RoastDedupe") || !slices.Contains(steps[wf.TierStrong], "Design") {
			t.Errorf("tiers: %v", steps)
		}
		if len(steps[wf.TierTop]) != 0 {
			t.Errorf("supercode top tier = %v, want empty (RoastReport is deterministic compute, RoastDedupe is standard)", steps[wf.TierTop])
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

func TestModelsListsEntrySpecificSteps(t *testing.T) {
	cases := []struct {
		entry      string
		wantDesign bool
		wantWorker bool
	}{
		{superauto.EntrySuperAuto, true, true},
		{superauto.EntrySuperCode, true, true},
		{superauto.EntrySuperDesign, true, false},
		{superauto.EntrySuperRoast, false, false},
	}
	for _, tc := range cases {
		t.Run(tc.entry, func(t *testing.T) {
			var out, errb bytes.Buffer
			if code := models([]string{tc.entry}, &out, &errb); code != 0 {
				t.Fatalf("exit %d: %s", code, errb.String())
			}
			if has := strings.Contains(out.String(), "Design"); has != tc.wantDesign {
				t.Errorf("Design listed for %s: %t, want %t\n%s", tc.entry, has, tc.wantDesign, out.String())
			}
			if has := strings.Contains(out.String(), "TaskWorker"); has != tc.wantWorker {
				t.Errorf("TaskWorker listed for %s: %t, want %t\n%s", tc.entry, has, tc.wantWorker, out.String())
			}
		})
	}
}
