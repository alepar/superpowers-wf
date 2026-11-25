package superauto

import (
	"encoding/json"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// TestSuperautoStatusListsFutureSteps starts the real super-auto definition
// through brainstorm to decomposition. Status lists the next unconditional
// agent even when the state also declares a retry-exhausted edge.
func TestSuperautoStatusListsFutureSteps(t *testing.T) {
	t.Parallel()
	d := Definition()
	w := newGateWorld()
	gateOnRead(w, func(o wf.ObservationDesc) (json.RawMessage, bool) {
		if o.Adapter == "gh" {
			return json.RawMessage(`{"version":"v"}`), true
		}
		if isArgvRead(o, baselineDeliveryCommand) {
			return checkerBaselineRead(o, "")
		}
		return json.RawMessage(`[]`), true
	})
	h := newHarness(t, d, skillsRootDir(t), w)
	run := h.run(d, map[string]string{
		"slug": "s1", "goal": "", measurementExecutableParam: "/super", "runTag": "t1", "coordinatorSource": "none: test run", "tools": "workflow", "skillVersion": "v", "records": "/records",
		NetworkParam: "available", HostOSParam: "linux", HostArchParam: "amd64", DevicesParam: "",
		"repo": ".", "base": "main", "pluginRepo": "p", "pluginRef": "r", "test-command": "go test ./..."})
	if ins := h.next(run); len(ins) == 0 {
		t.Fatalf("no instruction: the run did not reach its first agent: %+v", h.status(run))
	}
	acceptAt(t, h, run, "RootBrainstorm", brainstormOut{Spec: Spec{Goal: "g"}})
	h.next(run)
	st := h.status(run)
	var future []string
	for _, u := range st.Units {
		if u.State == "future" {
			future = append(future, u.Name)
		}
	}
	if len(future) == 0 {
		t.Errorf("no future unit ahead of decomposition; units = %+v", st.Units)
	}
}
