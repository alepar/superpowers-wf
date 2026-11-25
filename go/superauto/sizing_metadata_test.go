package superauto

import (
	"encoding/json"
	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"reflect"
	"strings"
	"testing"
)

func TestSizeMetadataMalformed(t *testing.T) {
	t.Parallel()
	for _, value := range []string{`[]`, `true`, `12`, `"bad json"`, `{"criteria":"two"}`, `{"files":true}`} {
		t.Run(value, func(t *testing.T) {
			_, err := parseGateDump([]byte(`{"root":"r","tree":[{"id":"task-1","metadata":{"sp_size":` + value + `}}]}`))
			if err == nil || !strings.Contains(err.Error(), "task-1") || !strings.Contains(err.Error(), "sp_size") {
				t.Fatalf("malformed size should identify bead and key, got %v", err)
			}
		})
	}
}

func TestSizeMetadataRoundTrip(t *testing.T) {
	t.Parallel()
	const sizeJSON = `{"files":["api.go"],"criteria":2,"interfaces":["API"],"open_questions":[]}`
	var item WorkItem
	if err := json.Unmarshal([]byte(`{"title":"Add API","size":`+sizeJSON+`}`), &item); err != nil {
		t.Fatal(err)
	}
	want := &TaskSize{Files: []string{"api.go"}, Criteria: 2, Interfaces: []string{"API"}, OpenQuestions: []string{}}
	if !reflect.DeepEqual(item.Size, want) {
		t.Fatalf("work item size = %#v, want %#v", item.Size, want)
	}
	encoded, err := json.Marshal(item)
	if err != nil {
		t.Fatal(err)
	}
	var roundTrip WorkItem
	if err := json.Unmarshal(encoded, &roundTrip); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(roundTrip.Size, want) {
		t.Fatalf("work item round trip lost size: %#v", roundTrip.Size)
	}
	quoted, err := json.Marshal(sizeJSON)
	if err != nil {
		t.Fatal(err)
	}
	for _, value := range []string{sizeJSON, string(quoted)} {
		tree, err := parseGateDump([]byte(`{"root":"r","tree":[{"id":"task-1","metadata":{"sp_size":` + value + `}}]}`))
		if err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(tree.Beads[0].Size, want) {
			t.Fatalf("metadata size = %#v, want %#v", tree.Beads[0].Size, want)
		}
	}
}

func TestSizeMetadataUnknownAndUnvalidated(t *testing.T) {
	t.Parallel()
	for _, metadata := range []string{`{}`, `{"sp_size":null}`, `{"sp_size":"null"}`} {
		tree, err := parseGateDump([]byte(`{"root":"r","tree":[{"id":"task-1","metadata":` + metadata + `}]}`))
		if err != nil {
			t.Fatal(err)
		}
		if tree.Beads[0].Size != nil {
			t.Fatalf("unknown size became known: %#v", tree.Beads[0].Size)
		}
	}
	// Semantic checks belong at the decision boundary, not dump parsing.
	tree, err := parseGateDump([]byte(`{"root":"r","tree":[{"id":"task-1","metadata":{"sp_size":{"criteria":-1}}}]}`))
	if err != nil {
		t.Fatal(err)
	}
	if tree.Beads[0].Size == nil || tree.Beads[0].Size.Criteria != -1 {
		t.Fatalf("declared invalid size was lost: %#v", tree.Beads[0].Size)
	}
}

func TestSizeMetadataWiring(t *testing.T) {
	t.Parallel()
	size := &TaskSize{Files: []string{"api.go"}, Criteria: 2, Interfaces: []string{}, OpenQuestions: []string{}}
	for _, owns := range [][]string{nil, {"api.go"}} {
		plan := BeadPlan{Items: []WorkItem{{Title: "Add API", Owns: owns, Size: size}}}
		out, err := resolveBeadWiring(plan, []bd.Issue{{ID: "task-1", Title: "Add API", Parent: "root"}}, nil, RedesignInput{EpicID: "root"})
		if err != nil {
			t.Fatal(err)
		}
		if len(out.Facts) != 1 || out.Facts[0].ID != "task-1" || !reflect.DeepEqual(out.Facts[0].Size, size) {
			t.Fatalf("wiring lost size: %#v", out.Facts)
		}
		encoded, err := json.Marshal(out)
		if err != nil {
			t.Fatal(err)
		}
		var restored beadWiring
		if err := json.Unmarshal(encoded, &restored); err != nil {
			t.Fatal(err)
		}
		if !reflect.DeepEqual(restored.Facts[0].Size, size) {
			t.Fatalf("wiring round trip lost size: %#v", restored.Facts[0].Size)
		}
	}
}
