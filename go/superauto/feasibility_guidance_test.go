package superauto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestNegativeFeasibilityGuidance(t *testing.T) {
	t.Parallel()
	for _, name := range []string{"amend-prompt.md", "decompose-prompt.md"} {
		t.Run(name, func(t *testing.T) {
			raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-design", name))
			if err != nil {
				t.Fatal(err)
			}
			prompt := strings.Join(strings.Fields(string(raw)), " ")
			for _, want := range []string{
				"a usable negative outcome",
				"Keep the original requirement",
				"build the feasible observable behavior",
				"evidence-backed coverage entry",
				"`changed` or `unmet`",
				"Keep the criterion's original wording and mark it unsatisfied.",
				"Gate a consumer only on an artifact it actually needs to proceed",
				"A negative result never makes the consumer wait for proof of the unsupported condition",
			} {
				if !strings.Contains(prompt, want) {
					t.Errorf("missing guidance: %q", want)
				}
			}
			for _, unwanted := range []string{
				"consume proven backend contract",
				"stop if no backend meets the contract",
				"wait for the spike to prove the guarantee",
			} {
				if strings.Contains(strings.ToLower(prompt), unwanted) {
					t.Errorf("contains a proof-only gate: %q", unwanted)
				}
			}
		})
	}
}

func TestTriageResolvesContradictedFeasibilityGate(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile(filepath.Join("..", "..", "skills", "super-code", "triage-prompt.md"))
	if err != nil {
		t.Fatal(err)
	}
	prompt := strings.Join(strings.Fields(string(raw)), " ")
	for _, want := range []string{
		"a completed spike contradicts a design-authored gate",
		"RESOLVE within the run's delegated scope",
		"name the feasible path and its checks",
		"the original requirement and the evidence-backed `unmet` coverage disposition",
		"Keep the dependency edges",
		"ESCALATE only the concrete choice the user owns",
	} {
		if !strings.Contains(prompt, want) {
			t.Errorf("triage-prompt.md lacks %q", want)
		}
	}
}
