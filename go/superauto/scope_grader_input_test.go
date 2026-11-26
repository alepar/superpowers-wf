package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

func coverageApplyScopeGrader(t *testing.T, tr *wftest.Trace) string {
	t.Helper()
	for _, r := range tr.Journal() {
		if r.Kind == wf.JournalInstructionIssued && r.State == "CoverageApply" {
			var x wf.InstructionIssuedData
			if err := json.Unmarshal(r.Data, &x); err != nil {
				t.Fatal(err)
			}
			return fmt.Sprint(x.Inputs["SCOPE_GRADER"])
		}
	}
	t.Fatalf("CoverageApply was not issued: %v", tr.Route())
	return ""
}

// spw-r4o: scope mode is fixed when the definition is built, so the coverage
// prompt must learn it from a binding, and a scoped lane that wrote the
// tracker itself is refused at submission instead of quarantining the round.
func TestScopedCoverageApplyIsToldAndRefusesALegacyWrite(t *testing.T) {
	t.Parallel()
	steps := scopedRollbackSteps()
	steps = append(steps[:len(steps)-1], wftest.ValidateAt("CoverageApply", coverageApplied{TreeChanged: true}))
	tr := runDesignInMode(t, "", Options{Autonomous: true}, scopedRollbackWorld(t), map[string]string{"goal": scopedRollbackRequest}, true, steps...)
	if got := coverageApplyScopeGrader(t, tr); got != "on" {
		t.Errorf("scoped CoverageApply binds SCOPE_GRADER=%q, want on", got)
	}
	v := tr.Validations()
	if len(v) != 1 || !strings.Contains(fmt.Sprint(v[0]), "scope grading is on: this lane proposes and does not write") {
		t.Fatalf("legacy coverage write was not refused at submission: %+v", v)
	}
}

func TestUnscopedCoverageApplyIsToldScopeGradingIsOff(t *testing.T) {
	t.Parallel()
	tr := runDesign(t, Options{Autonomous: true}, designWorld(), designThroughCoverage()[:7]...)
	if got := coverageApplyScopeGrader(t, tr); got != "off" {
		t.Errorf("unscoped CoverageApply binds SCOPE_GRADER=%q, want off", got)
	}
}

// The caller-scoped sections key on the bound SCOPE_GRADER, never on a run
// input field no caller supplies.
func TestScopedPromptsKeyOnTheBoundScopeGrader(t *testing.T) {
	t.Parallel()
	for _, f := range []string{"coverage-apply", "coverage-disposition", "decompose", "design-fix"} {
		raw, err := os.ReadFile(filepath.Join("../../skills/super-design", f+"-prompt.md"))
		if err != nil {
			t.Fatal(err)
		}
		if text := string(raw); !strings.Contains(text, "Scope grading for this run is `[SCOPE_GRADER]`.") || strings.Contains(text, "scopeGrader") {
			t.Errorf("%s-prompt.md does not key its scoped section on [SCOPE_GRADER]", f)
		}
	}
}
