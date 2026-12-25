package superauto

import (
	"encoding/json"
	"testing"
)

// Artifact locations belong to the engine's references, not agent results.
func TestAgentResultsDoNotEchoArtifactLocations(t *testing.T) {
	t.Parallel()
	for name, value := range map[string]any{
		"design plan":             DesignPlan{},
		"design step back advice": designStepBackAdvice{},
		"step back advice":        stepBackAdvice{},
		"task worker":             TaskWorkerOutput{},
		"rebase fix":              RebaseFixOutput{},
		"scout answer":            RoastScoutAnswer{},
		"dedupe groups":           RoastDedupeGroups{},
		"seat answer":             RoastSeatAnswer{},
		"identity vote":           RoastIdentityVote{},
		"roast report":            RoastReportResult{},
		"spec oracle":             SpecOracleOutput{},
		"oracle adjudication":     SpecOracleAdjudication{},
		"decline judge":           DeclineJudgeAnswer{},
	} {
		t.Run(name, func(t *testing.T) {
			b, err := json.Marshal(value)
			if err != nil {
				t.Fatal(err)
			}
			var obj any
			if err := json.Unmarshal(b, &obj); err != nil {
				t.Fatal(err)
			}
			var visit func(any)
			visit = func(v any) {
				if m, ok := v.(map[string]any); ok {
					for key, child := range m {
						if key == "path" || key == "dir" || key == "argsPath" {
							t.Errorf("agent result exposes engine-owned %s: %s", key, b)
						}
						visit(child)
					}
				}
			}
			visit(obj)
		})
	}
}
