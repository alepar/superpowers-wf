package superauto

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The super-auto status tests moved here from the engine's
// wf/engine_status_test.go. Every RunStatus below comes from Engine.Status on a
// real run, never from a literal.

// checkRendered asserts the status view has one line per Units entry plus the
// totals line, each unit line starting with its name, and that the status
// survives a JSON round trip with the same Units.
func checkRendered(t *testing.T, st wf.RunStatus) string {
	t.Helper()
	out := wf.RenderStatus(st)
	lines := strings.Split(strings.TrimRight(out, "\n"), "\n")
	if len(lines) < len(st.Units)+1 {
		t.Fatalf("view has %d lines for %d units plus totals:\n%s", len(lines), len(st.Units), out)
	}
	for i, u := range st.Units {
		if !strings.HasPrefix(lines[i], u.Name) || !strings.Contains(lines[i], u.State) {
			t.Errorf("line %d = %q, want unit %s in state %s", i, lines[i], u.Name, u.State)
		}
	}
	if want := wf.StatusTotals(st); lines[len(st.Units)] != want {
		t.Errorf("line after the units = %q, want the totals line %q", lines[len(st.Units)], want)
	}
	raw, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	var back wf.RunStatus
	if err := json.Unmarshal(raw, &back); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(back.Units, st.Units) {
		t.Errorf("Units after a JSON round trip = %+v, want %+v", back.Units, st.Units)
	}
	return out
}

func TestEngineStatusSuperautoFutureAndLowerBound(t *testing.T) {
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
	// RootBrainstorm can route through the tracker baseline on a handed-in
	// root. Before that branch, future work is counted but has no certain row.
	if st := h.status(run); st.Future == 0 || !st.Progress.TotalIsLowerBound {
		t.Fatalf("before decomposition: Future = %d, Progress = %+v", st.Future, st.Progress)
	}
	acceptAt(t, h, run, "RootBrainstorm", brainstormOut{Spec: Spec{Goal: "g"}})
	h.next(run)
	st := h.status(run)
	counted, future := 0, 0
	for _, u := range st.Units {
		if u.State == "future" {
			future++
		} else {
			counted++
		}
	}
	if future == 0 || st.Future == 0 {
		t.Fatalf("future rows = %d, Future = %d, want future steps ahead of decomposition", future, st.Future)
	}
	if !st.Progress.TotalIsLowerBound {
		t.Errorf("Progress = %+v, want TotalIsLowerBound with unentered agent states", st.Progress)
	}
	if want := "subagents ≥ " + itoaTest(counted); !strings.HasPrefix(wf.StatusTotals(st), want) {
		t.Errorf("totals = %q, want prefix %q (N = the %d counted units)", wf.StatusTotals(st), want, counted)
	}
	checkRendered(t, st)
}

func itoaTest(n int) string {
	b, _ := json.Marshal(n)
	return string(b)
}
