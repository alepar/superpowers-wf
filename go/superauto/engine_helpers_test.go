package superauto

import (
	"os"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// refusedSubmissions is how many refused submissions spend one agent attempt:
// one, since a refused done spends it (C5). A scripted fixture that spends an
// attempt on a refused output submits it this many times.
const refusedSubmissions = 1

// exhaust scripts what spends a budget-attempt agent state: every output is
// refused, each attempt takes refusedSubmissions submissions, and the spent
// budget takes the state's exhausted edge (C3: no delegated attempt, in any
// run mode).
func exhaust(budget int, s wftest.Step) []wftest.Step {
	var out []wftest.Step
	for range budget * refusedSubmissions {
		out = append(out, s)
	}
	return out
}

// script flattens steps and step slices into one script.
func script(parts ...any) []wftest.Step {
	var out []wftest.Step
	for _, p := range parts {
		switch v := p.(type) {
		case wftest.Step:
			out = append(out, v)
		case []wftest.Step:
			out = append(out, v...)
		default:
			panic("script: want a wftest.Step or []wftest.Step")
		}
	}
	return out
}

// harness is the status tests' engine harness (ported from the engine's
// wf/engine_helpers_test.go): NewEngine over MemJournal, a registry holding one
// runtime and a fixed clock.
type harness struct {
	t   *testing.T
	j   wf.Journal
	reg *wf.Adapters
	e   wf.Executor
	now time.Time
}

// newHarness builds NewEngine over MemJournal, a registry holding rt, and a fixed clock.
func newHarness(t *testing.T, d *wf.Def, assetsRoot string, rt wf.AdapterRuntime) *harness {
	t.Helper()
	h := &harness{t: t, j: wf.MemJournal(), reg: wf.NewAdapters(), now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
	if rt != nil {
		if err := h.reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	// A run directory, as every real run has: allocated artifacts (the
	// implementer's evidence) live under its records.
	runDir := t.TempDir()
	workspace, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}
	h.e = wf.NewEngine(h.j, h.reg, wf.EngineOptions{Workspace: workspace, Assets: assetsRoot, Clock: func() time.Time { return h.now }, Defs: []*wf.Def{d}, RunDir: func(wf.RunID) string { return runDir }})
	return h
}

func (h *harness) run(d *wf.Def, params map[string]string) wf.RunID {
	h.t.Helper()
	id, err := h.e.Run(d, params, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	return id
}

func (h *harness) next(run wf.RunID) []wf.Instruction {
	h.t.Helper()
	ins, err := h.e.Next(run, "")
	if err != nil {
		h.t.Fatal(err)
	}
	return ins
}

func (h *harness) status(run wf.RunID) wf.RunStatus {
	h.t.Helper()
	st, err := h.e.Status(run)
	if err != nil {
		h.t.Fatal(err)
	}
	return st
}
