package superauto

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
)

const conflictProvenanceSpec = `## Requirement baseline
### Requirements
- B1 · Exit on time
- B2 · Restore the display
- B3 · Work offline

## Behavior
Exit on time

~~~md
## Design guarantees
- D2 · Example guarantee
~~~

## Design guarantees
- D1 · Use a synchronous display backend

## Requirement conflict conditions
- C1 · B1, D1 · Permanently blocked output
- C2 · D1, B1 · Suspended host
`

func provenanceReport(task, left, right, conditionRef string) []reportedRequirementConflict {
	return []reportedRequirementConflict{{TaskID: task, requirementConflict: requirementConflict{
		Requirements: []conflictGuarantee{{Ref: left, Guarantee: "first guarantee"}, {Ref: right, Guarantee: "second guarantee"}},
		Condition:    "A supported condition",
		ConditionRef: conditionRef,
		DirectCheck:  "A direct reproduction",
	}}}
}

func provenanceInput(rev, spec, coverage string, prior ...conflictDecision) shell.Result {
	var history []string
	for _, d := range prior {
		raw, _ := json.Marshal(map[string]any{"id": d.Amendment.ID + "-settled", "record": d})
		history = append(history, string(raw))
	}
	return shell.Result{Stdout: strings.Join([]string{rev, spec, coverage, "", strings.Join(history, "\n"), ""}, "\x00")}
}

func TestConflictProvenanceRequiresExplicitDesignGuarantee(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, coverage, ref, other, want string
	}{
		{"ordinary heading", "R7 [design: ## Behavior] Exit on time\n", "R7", "B2", "decide"},
		{"fenced example", "R7 [design: D2] Example guarantee\n", "R7", "B2", "decide"},
		{"conflicting aliases", "R7 [human: B1] Exit on time\nR7 [design: D1] Use a synchronous display backend\n", "R7", "B2", "decide"},
		{"conflicting human bindings", "R7 [human: B1] Exit on time\nR7 [human: B3] Work offline\n", "R7", "B2", "decide"},
		{"explicit direct record", "", "D1", "B2", "amend"},
		{"design record alias", "R7 [design: D1] Use a synchronous display backend\n", "R7", "B2", "amend"},
		{"human canon precedes alias claim", "R7 [design: B1] Exit on time\n", "R7", "B2", "decide"},
		{"repository canon precedes alias claim", "R8 [repository: AGENTS.md:2] Exit on time\nR7 [design: repository:AGENTS.md:2] Exit on time\n", "R7", "B2", "decide"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			d, err := resolveConflictDecision("E1", provenanceReport("t1", tc.ref, tc.other, ""), provenanceInput(headH1, conflictProvenanceSpec, tc.coverage))
			if err != nil || d.Disposition != tc.want {
				t.Fatalf("want %s, got %s: %v", tc.want, d.Disposition, err)
			}
			if strings.HasPrefix(tc.name, "conflicting") && d.Pair[1] != (conflictAuthority{ID: "R7", Source: "ambiguous"}) {
				t.Fatalf("conflicting bindings must stay ambiguous and protected: %+v", d.Pair)
			}
		})
	}
}

func TestConflictProvenanceAmbiguityCarriesDecisionAcrossSuccessor(t *testing.T) {
	t.Parallel()
	const oldCoverage = "R7 [design: ## Behavior] Exit on time\n"
	first, err := resolveConflictDecision("E1", provenanceReport("old-task", "B1", "R7", ""), provenanceInput(headH1, conflictProvenanceSpec, oldCoverage))
	if err != nil {
		t.Fatal(err)
	}
	for _, current := range []struct {
		alias, coverage string
	}{
		{"R99", "R99 [design: ## Behavior] Exit on time\n"},
		{"B3", ""},
	} {
		_, err = resolveConflictDecision("E1", provenanceReport("successor", "B1", current.alias, ""), provenanceInput(headH2, conflictProvenanceSpec, current.coverage, first))
		if err == nil {
			t.Fatalf("prior unresolved side and refreshed %s may be the same conflict", current.alias)
		}
	}
}

func TestConflictProvenanceBothUnresolvedAliasesCannotResetSameTask(t *testing.T) {
	t.Parallel()
	const oldCoverage = "R7 [design: ## Behavior] Timing\nR8 [design: ## Terminal] Restoration\n"
	first, err := resolveConflictDecision("E1", provenanceReport("same-task", "R7", "R8", ""), provenanceInput(headH1, conflictProvenanceSpec, oldCoverage))
	if err != nil {
		t.Fatal(err)
	}
	const newCoverage = "R97 [design: ## Behavior] Timing\nR98 [design: ## Terminal] Restoration\n"
	if _, err := resolveConflictDecision("E1", provenanceReport("same-task", "R97", "R98", ""), provenanceInput(headH2, conflictProvenanceSpec, newCoverage, first)); err == nil {
		t.Fatal("two unresolved aliases let the same task reset its conflict history")
	}
}

func TestConflictProvenanceFullyBoundPairsKeepIndependentBudgets(t *testing.T) {
	t.Parallel()
	first, err := resolveConflictDecision("E1", provenanceReport("same-task", "B1", "D1", ""), provenanceInput(headH1, conflictProvenanceSpec, ""))
	if err != nil {
		t.Fatal(err)
	}
	for _, spec := range []string{conflictProvenanceSpec, strings.ReplaceAll(conflictProvenanceSpec, "- D1 · Use a synchronous display backend\n", "")} {
		second, err := resolveConflictDecision("E1", provenanceReport("same-task", "B1", "B3", ""), provenanceInput(headH2, spec, "", first))
		if err != nil || second.Amendment.ID == first.Amendment.ID {
			t.Fatalf("fully bound second pair should have an independent budget: %v", err)
		}
	}
}

func TestConflictProvenanceAcceptedConditionsKeepIndependentBudgets(t *testing.T) {
	t.Parallel()
	const coverage = "R12 [design: D1] Use a synchronous display backend\n"
	first, err := resolveConflictDecision("E1", provenanceReport("t1", "B1", "R12", "C1"), provenanceInput(headH1, conflictProvenanceSpec, coverage))
	if err != nil || first.Disposition != "amend" {
		t.Fatalf("want first condition to allow a mixed-authority amendment, got %q: %v", first.Disposition, err)
	}
	refreshedCoverage := "R55 [design: D1] Use a synchronous display backend\n"
	input := provenanceInput(headH2, conflictProvenanceSpec, refreshedCoverage, first)
	for _, ref := range []string{"C1", "", "unrecognized"} {
		if _, err := resolveConflictDecision("E1", provenanceReport("successor", "R55", "B1", ref), input); err == nil {
			t.Errorf("repeat or unknown condition %q reset an existing decision", ref)
		}
	}
	second, err := resolveConflictDecision("E1", provenanceReport("t1", "D1", "B1", "C2"), input)
	if err != nil || second.Amendment.ID == first.Amendment.ID {
		t.Fatalf("distinct accepted condition should get its own budget: %v", err)
	}
	legacy, err := resolveConflictDecision("E1", provenanceReport("t1", "B1", "D1", "unknown"), provenanceInput(headH1, conflictProvenanceSpec, ""))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := resolveConflictDecision("E1", provenanceReport("successor", "D1", "B1", "C2"), provenanceInput(headH2, conflictProvenanceSpec, "", legacy)); err == nil {
		t.Fatal("known condition reset a legacy pair-wide budget")
	}
}
