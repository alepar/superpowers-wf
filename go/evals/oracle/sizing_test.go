package oracle

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/verify"
)

func sizingInstruction() wf.Instruction {
	return wf.Instruction{Prompt: "JSON schema:\n\n{\"type\":\"object\"\n}\n\nThen run"}
}

func TestDecomposeDeclaresAndPersistsConcreteSizes(t *testing.T) {
	titles := map[string]string{}
	sizes := map[string]json.RawMessage{}
	env := Env{RunBd: func(args ...string) ([]byte, error) {
		switch args[0] {
		case "list":
			return []byte(`[{"id":"root","title":"tinycalc","issue_type":"epic"}]`), nil
		case "create":
			id := fmt.Sprintf("task-%d", len(titles)+1)
			titles[id] = args[1]
			return []byte(id), nil
		case "update":
			if args[2] == "--set-metadata" {
				sizes[args[1]] = json.RawMessage(strings.TrimPrefix(args[3], "sp_size="))
			}
		}
		return nil, nil
	}}
	a := tinycalc{exp: verify.Expectation{Leaves: []string{"Add with tests", "Sub with tests", "Mul with tests"}, SweepPrefix: "Integration sweep:"}}
	raw, err := a.decompose(sizingInstruction(), env)
	if err != nil {
		t.Fatal(err)
	}
	var output struct {
		Items []struct {
			Title string
			Size  map[string]any
		}
	}
	if err := json.Unmarshal(raw, &output); err != nil {
		t.Fatal(err)
	}
	if len(output.Items) != 4 || len(sizes) != 4 {
		t.Fatalf("items=%d persisted sizes=%d; want four of each", len(output.Items), len(sizes))
	}
	for _, item := range output.Items {
		var persisted map[string]any
		for id, title := range titles {
			if title == item.Title {
				if err := json.Unmarshal(sizes[id], &persisted); err != nil {
					t.Fatal(err)
				}
			}
		}
		if !reflect.DeepEqual(item.Size, persisted) {
			t.Fatalf("size mismatch for %s: output %v persisted %v", item.Title, item.Size, persisted)
		}
		files := []any{"calc.go", "calc_test.go"}
		interfaces := []any{strings.TrimSuffix(item.Title, " with tests")}
		criteria := float64(2)
		if strings.HasPrefix(item.Title, "Integration sweep:") {
			files = []any{}
			interfaces = []any{}
			criteria = 1
		}
		want := map[string]any{"files": files, "criteria": criteria, "interfaces": interfaces, "open_questions": []any{}}
		if !reflect.DeepEqual(item.Size, want) {
			t.Fatalf("%s size=%v, want %v", item.Title, item.Size, want)
		}
	}
}

func TestPromotionReviewUsesPersistedSize(t *testing.T) {
	for _, tt := range []struct{ name, size, verdict, test string }{
		{"at cap", `{"files":[],"criteria":12,"interfaces":[],"open_questions":[]}`, "leaf", "none"},
		{"over cap", `{"files":[],"criteria":13,"interfaces":[],"open_questions":[]}`, "promote", "size"},
		{"files over cap", `{"files":["a","b","c","d","e","f","g","h","i"],"criteria":1,"interfaces":[],"open_questions":[]}`, "promote", "size"},
		{"interfaces over cap", `{"files":[],"criteria":1,"interfaces":["A","B","C","D","E","F","G"],"open_questions":[]}`, "promote", "size"},
		{"question first", `{"files":[],"criteria":13,"interfaces":[],"open_questions":["which behavior?"]}`, "promote", "open-questions"},
	} {
		t.Run(tt.name, func(t *testing.T) {
			env := Env{RunBd: func(args ...string) ([]byte, error) {
				if args[0] == "list" {
					return []byte(`[{"id":"root","title":"tinycalc","issue_type":"epic"}]`), nil
				}
				return []byte(`[{"id":"task-1","status":"open","metadata":{"sp_size":` + tt.size + `}}]`), nil
			}}
			raw, err := (tinycalc{}).promotionReview(sizingInstruction(), env)
			if err != nil {
				t.Fatal(err)
			}
			var output struct {
				Rows []struct{ Verdict, Test string }
			}
			if err := json.Unmarshal(raw, &output); err != nil {
				t.Fatal(err)
			}
			if len(output.Rows) != 1 || output.Rows[0].Verdict != tt.verdict || output.Rows[0].Test != tt.test {
				t.Fatalf("rows=%+v, want %s/%s", output.Rows, tt.verdict, tt.test)
			}
		})
	}
}
