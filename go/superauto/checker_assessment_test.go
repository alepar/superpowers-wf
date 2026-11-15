package superauto

import (
	"os"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Assess every actual registered entry. The scenario-level calibration lives
// beside the existing fuzz suites: superauto composes Design, CodeTasks and
// Finish; superdesign uses Design/LocalDesign/Redesign; supercode uses CodeTasks
// and Finish; superroast uses Roast. Reports retain all current lint gaps.
func TestRegisteredCheckerAssessment(t *testing.T) {
	if os.Getenv("WF_CHECKER_ASSESSMENT") != "1" {
		t.Skip("set WF_CHECKER_ASSESSMENT=1 to report open checker findings")
	}
	for _, registration := range Registrations() {
		t.Run(registration.Def.Name(), func(t *testing.T) {
			factory := func() *wftest.Sim {
				return wftest.New(registration.Def, wftest.WithOptions(registration.DefaultOptions))
			}
			result := wftest.Check(factory, wftest.CheckConfig{CalibrationConfig: wftest.CalibrationConfig{Seeds: 4, MaxSteps: 128}})
			t.Logf("registered entry assessment (findings remain open):\n%s", result)
		})
	}
}
