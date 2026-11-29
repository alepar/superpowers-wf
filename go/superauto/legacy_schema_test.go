package superauto

import (
	"bytes"
	"encoding/json"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/alepar/superpowers-wf/go/superauto/legacy"
)

func TestLegacyCoordinatorSchemasAreCurrent(t *testing.T) {
	source, err := os.ReadFile("../../skills/super-code/coordinator.js")
	if err != nil {
		t.Fatal(err)
	}
	want, err := legacy.CoordinatorSource(source)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(source, want) {
		t.Error("coordinator.js has stale legacy schemas, run go generate ./superauto from go/")
	}
}

func TestLegacyAgentSchemasPreserveWorkflowShapes(t *testing.T) {
	raw, err := os.ReadFile("testdata/legacy-workflow-schemas.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]map[string]any
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	files := AgentSchemaFiles()
	for _, name := range []string{"RESULT", "MERGE", "TRIAGE", "FINAL_VERDICT"} {
		t.Run(name, func(t *testing.T) {
			var got map[string]any
			if err := json.Unmarshal(files["legacy/"+name+".json"], &got); err != nil {
				t.Fatal(err)
			}
			normalizeWorkflowSchema(got)
			normalizeWorkflowSchema(want[name])
			if !reflect.DeepEqual(got, want[name]) {
				t.Errorf("generated schema does not match the shipped Workflow contract\ngot:  %s\nwant: %s",
					schemaJSON(t, got), schemaJSON(t, want[name]))
			}
		})
	}

	var result map[string]any
	if err := json.Unmarshal(files["legacy/RESULT.json"], &result); err != nil {
		t.Fatal(err)
	}
	resultFields := result["properties"].(map[string]any)
	for _, view := range []struct {
		name   string
		fields []string
	}{
		{"REVIEW_RESULT_VIEW", []string{"completionKind", "evidence", "requiredLiveChecks", "sourceTree"}},
		{"CHECK_EVIDENCE_VIEW", []string{"evidence", "requiredLiveChecks"}},
	} {
		t.Run(view.name, func(t *testing.T) {
			var got map[string]any
			if err := json.Unmarshal(files["legacy/"+view.name+".json"], &got); err != nil {
				t.Fatal(err)
			}
			properties := got["properties"].(map[string]any)
			if _, required := got["required"]; required || len(properties) != len(view.fields) {
				t.Errorf("want exactly %v, all optional, got %s", view.fields, schemaJSON(t, got))
			}
			for _, field := range view.fields {
				if !reflect.DeepEqual(properties[field], resultFields[field]) {
					t.Errorf("view field %s differs from RESULT", field)
				}
			}
		})
	}
}

func TestLegacyResultsRetainExplicitWireValues(t *testing.T) {
	for _, test := range []struct {
		name string
		raw  string
		out  any
	}{
		{"result", `{"id":"task-1","status":"CLEAN","n":0,"alreadyMerged":false,"minors":[],"failureAttribution":[{"failure":"build","command":"make","configuration":"default","observed":0}]}`, new(legacy.Result)},
		{"merge", `{"id":"task-1","merged":false,"mergeExit":0.5,"mergeHead":false,"cleanup":{"exit":0,"lines":[]}}`, new(legacy.Merge)},
	} {
		t.Run(test.name, func(t *testing.T) {
			if err := json.Unmarshal([]byte(test.raw), test.out); err != nil {
				t.Fatal(err)
			}
			var got, want map[string]any
			if err := json.Unmarshal([]byte(schemaJSON(t, test.out)), &got); err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal([]byte(test.raw), &want); err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(got, want) {
				t.Errorf("got %s, want %s", schemaJSON(t, got), schemaJSON(t, want))
			}
		})
	}
}

func schemaJSON(t *testing.T, value any) string {
	t.Helper()
	raw, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func normalizeWorkflowSchema(schema map[string]any) {
	// Capture groups and non-capture groups admit the same sourceTree values.
	if pattern, ok := schema["pattern"].(string); ok {
		schema["pattern"] = strings.ReplaceAll(pattern, "(?:", "(")
	}
	if required, ok := schema["required"].([]any); ok {
		slices.SortFunc(required, func(a, b any) int { return strings.Compare(a.(string), b.(string)) })
	}
	if items, ok := schema["items"].(map[string]any); ok {
		normalizeWorkflowSchema(items)
	}
	if properties, ok := schema["properties"].(map[string]any); ok {
		for _, child := range properties {
			normalizeWorkflowSchema(child.(map[string]any))
		}
	}
}
