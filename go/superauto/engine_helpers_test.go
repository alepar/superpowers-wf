package superauto

import (
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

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
func newHarness(t *testing.T, d *wf.Def, rt wf.AdapterRuntime) *harness {
	t.Helper()
	h := &harness{t: t, j: wf.MemJournal(), reg: wf.NewAdapters(), now: time.Date(2026, 11, 5, 12, 0, 0, 0, time.UTC)}
	if rt != nil {
		if err := h.reg.Register(rt); err != nil {
			t.Fatal(err)
		}
	}
	h.e = wf.NewEngine(h.j, h.reg, wf.EngineOptions{Clock: func() time.Time { return h.now }, Defs: []*wf.Def{d}})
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
