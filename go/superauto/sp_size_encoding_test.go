package superauto

import (
	"encoding/json"
	"testing"
)

// Runner claim (baseline-1117 Opus, REPORT.md finding 2): the prescribed
// `bd update <id> --set-metadata 'sp_size={...}'` form stores a JSON string
// and the decompose size check refuses it. The tracker reader accepts both
// encodings, so the string form and the object form pass the same check; a
// real difference in the declaration is refused in both.
func TestSPSizeStringEncodingPassesTheSizeCheck(t *testing.T) {
	t.Parallel()
	size := `{"files":["worker.go"],"criteria":1,"interfaces":[],"open_questions":[]}`
	quoted, _ := json.Marshal(size)
	item := WorkItem{Title: "worker", Size: &TaskSize{Files: []string{"worker.go"}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}}
	for _, tc := range []struct {
		name, meta string
		ok         bool
	}{
		{"object form", size, true},
		{"string form (bd --set-metadata)", string(quoted), true},
		{"string form, different criteria", func() string {
			b, _ := json.Marshal(`{"files":["worker.go"],"criteria":2,"interfaces":[],"open_questions":[]}`)
			return string(b)
		}(), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dump := `{"root":"r","tree":[{"id":"r","issue_type":"epic","status":"open"},{"id":"t","title":"worker","parent":"r","issue_type":"task","status":"open","metadata":{"sp_size":` + tc.meta + `}}]}`
			tree, err := parseGateDump([]byte(dump))
			if err != nil {
				t.Fatal(err)
			}
			err = validateDecompositionSizes([]WorkItem{item}, tree, "r")
			if (err == nil) != tc.ok {
				t.Errorf("size check err %v, want ok=%v", err, tc.ok)
			}
		})
	}
}

// What the Opus repair child actually hit (transcript agent-acc7b5d3d7998ad6d):
// "undecodable submission: json: cannot unmarshal string into Go struct field
// WorkItem.items.size of type superauto.TaskSize". The tracker string form was
// never refused; the child copied the string bd stored into its result's
// `size`. The result now decodes that quoted object too.
func TestSPSizeStringInTheResultDecodes(t *testing.T) {
	t.Parallel()
	var plan designPlan
	err := json.Unmarshal([]byte(`{"epicId":"r","items":[{"title":"worker","size":"{\"files\":[\"worker.go\"],\"criteria\":1,\"interfaces\":[],\"open_questions\":[]}"}]}`), &plan)
	if err != nil || len(plan.Items) != 1 || plan.Items[0].Size == nil || plan.Items[0].Size.Criteria != 1 {
		t.Fatalf("a quoted size in the result: %+v %v", plan, err)
	}
	tree, err := parseGateDump([]byte(`{"root":"r","tree":[{"id":"r","issue_type":"epic","status":"open"},{"id":"t","title":"worker","parent":"r","issue_type":"task","status":"open","metadata":{"sp_size":"{\"files\":[\"worker.go\"],\"criteria\":1,\"interfaces\":[],\"open_questions\":[]}"}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if err := validateDecompositionSizes(plan.Items, tree, "r"); err != nil {
		t.Errorf("echoed string size refused by the size check: %v", err)
	}
}
