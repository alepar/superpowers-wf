package superauto

import (
	"strings"
	"testing"
)

// The tree an applied design correction leaves is gated, and graph findings
// on it never quarantine the design (r3-sol rewind10, seq 3093: the read-back
// refused seven findings and the design stopped). A sound tree is regraded;
// findings go back to the corrector once from a fresh baseline; findings that
// survive are recorded as gaps and the design is regraded; only a tree with
// no ready task hands back (sw-7f5b).
func TestScopeCorrectionGateRoutes(t *testing.T) {
	t.Parallel()
	top := topView(t)
	gate := findState(t, top, "ScopeCorrectionGate")
	for label, to := range map[string]string{
		"corrected tree sound: regrade the design":                              "ScopeGradeDesign",
		"graph findings on the applied correction: one repair round":            "ScopeRetainDesign",
		"graph findings survive the repair round: record them open and regrade": "ScopeGradeDesign",
		"the corrected tree has no ready task: hand back":                       "StopDesign",
	} {
		if e := invEdge(t, gate, label); e.To != to {
			t.Errorf("%q -> %s, want %s", label, e.To, to)
		}
	}
	readBack := findState(t, top, "ScopeGraphReadBack[ScopeCorrectDesign]")
	if e := invEdge(t, readBack, "gate the tree the applied correction left"); e.To != "ScopeCorrectionGate" {
		t.Errorf("the correction's read-back -> %s, want ScopeCorrectionGate", e.To)
	}
	propose := findState(t, top, "ScopeCorrectDesign")
	found := false
	for _, in := range propose.Inputs {
		found = found || strings.HasSuffix(in, "as CORRECTION_GATE_FINDINGS")
	}
	if !found {
		t.Errorf("the corrector is not given the gate findings: %v", propose.Inputs)
	}
}
