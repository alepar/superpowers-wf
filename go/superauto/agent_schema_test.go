package superauto

import (
	"bytes"
	"encoding/json"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestAgentSchemaFilesAreCurrent(t *testing.T) {
	want := AgentSchemaFiles()
	if len(want) < 2 {
		t.Fatal("no agent schemas generated from the registered workflows")
	}
	dir := os.DirFS(filepath.Join("..", "..", "skills", AgentSchemaDirectory))
	const regen = "run go generate ./superauto from go/"
	if err := fs.WalkDir(dir, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		schema, ok := want[path]
		if !ok {
			t.Errorf("%s is obsolete, %s", path, regen)
			return nil
		}
		delete(want, path)
		got, err := fs.ReadFile(dir, path)
		if err != nil {
			return err
		}
		if !bytes.Equal(got, schema) {
			t.Errorf("%s is stale, %s", path, regen)
		}
		return nil
	}); err != nil {
		t.Fatalf("reading checked-in agent schemas: %v, %s", err, regen)
	}
	for path := range want {
		t.Errorf("%s is missing, %s", path, regen)
	}
}

func TestAgentSchemasShowClosedEnums(t *testing.T) {
	files := AgentSchemaFiles()
	var index map[string]string
	if err := json.Unmarshal(files[agentSchemaIndex], &index); err != nil {
		t.Fatal(err)
	}
	type property struct {
		Properties map[string]property
		Items      *property
		Enum       []string
	}
	for _, test := range []struct {
		state  string
		fields []string
		values []string
	}{
		{"superauto/super-code/task/Triage", []string{"verdict"}, []string{"RESOLVE", "ESCALATE"}},
		{"superauto/super-code/task/Triage", []string{"requirementConflict", "finishProducers", "check"}, []string{"build", "smoke"}},
		{"superauto/fix-verification/ReviewFixes", []string{"receipts", "disposition"}, []string{"verified", "unverified", "regressed"}},
		{"superauto/CodeConflictStepBack", []string{"decision"}, []string{"local", "redesign", "product-done"}},
		{"superauto/CodeConflictStepBack", []string{"triggers"}, []string{"no-progress", "recurrence", "shared-cause", "defect-type"}},
		{"superauto/CodeConflictStepBack", []string{"redesign", "scope"}, []string{"inside", "outside"}},
		{"superauto/ScopeAgent", []string{"findings", "disposition"}, []string{"in-scope", "punch-list"}},
		{"superauto/super-design/CoverageCanon", []string{"requirements", "source"}, []string{"human", "repository", "design", ""}},
		{"superauto/super-design/CoverageApply", []string{"requests", "kind"}, []string{"ORPHAN", "GAP"}},
		{"superauto/super-design/CoverageReview", []string{"requirements", "source"}, []string{"human", "repository", "design", ""}},
		{"superauto/super-design/CoverageReview", []string{"requirements", "claim"}, []string{"scope-gap", "converts-limit", ""}},
		{"superauto/super-design/CoverageReview", []string{"findings", "claim"}, []string{"scope-gap", "converts-limit", ""}},
		{"superauto/super-code/FinalRev", []string{"findings", "severity"}, []string{"Blocking", "Should-fix", "Nit", "FYI"}},
		{"superauto/super-roast/RoastDedupe", []string{"groups", "suggestedSeverity"}, []string{"Blocking", "Should-fix", "Nit", "FYI"}},
		{"superauto/super-roast/RoastReporter", []string{"verdict"}, []string{"Blocking", "Should-fix", "Nit", "FYI", "clean"}},
		{"superauto/super-roast/RoastReporter", []string{"confirmed", "severity"}, []string{"Blocking", "Should-fix", "Nit", "FYI"}},
		{"superauto/super-roast/super-roast-identity/RoastIdentityJudge", []string{"sameDefect"}, []string{"yes", "no", "uncertain"}},
		{"superauto/super-roast/super-roast-core-scout/RoastScoutRun", []string{"findings", "kind"}, []string{"GAP", "UNVERIFIED-ASSUMPTION", "ISSUE", ""}},
		{"superauto/super-roast/super-roast-judge-panel/super-roast-judge-seat/RoastSeatJudge", []string{"verdict"}, []string{"CONFIRM", "REJECT", "UNVERIFIED"}},
		{"superauto/super-roast/super-roast-judge-panel/super-roast-judge-seat/RoastSeatJudge", []string{"severity"}, []string{"Blocking", "Should-fix", "Nit", "FYI"}},
	} {
		t.Run(test.state, func(t *testing.T) {
			var field property
			if err := json.Unmarshal(files[index[test.state]], &field); err != nil {
				t.Fatal(err)
			}
			for _, name := range test.fields {
				if field.Items != nil {
					field = *field.Items
				}
				field = field.Properties[name]
			}
			if field.Items != nil {
				field = *field.Items
			}
			if !slices.Equal(field.Enum, test.values) {
				t.Errorf("enum %v = %v, want %v", test.fields, field.Enum, test.values)
			}
		})
	}
}
