package oracle

import (
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestTaskBeadUsesTypedInstructionInputs(t *testing.T) {
	for _, tt := range []struct {
		name      string
		inputs    map[string]string
		id, title string
	}{
		{"implement", map[string]string{"item": `{"id":"tc-1"}`, "TASK_ID": "tc-1", "TaskBrief": `{"id":"tc-1","title":"Add with tests","description":"Acceptance: Add with tests"}`}, "tc-1", "Add with tests"},
		{"explicit task binding", map[string]string{"TASK_ID": "tc-3", "TaskBrief": `{"id":"tc-3","title":"Mul with tests","description":"Acceptance: Mul with tests"}`}, "tc-3", "Mul with tests"},
		{"review and rebase", map[string]string{"item": `{"id":"tc-2"}`}, "tc-2", ""},
	} {
		t.Run(tt.name, func(t *testing.T) {
			id, title, err := taskBead(wf.Instruction{Inputs: tt.inputs})
			if err != nil {
				t.Fatal(err)
			}
			if id != tt.id || title != tt.title {
				t.Fatalf("task = (%q, %q), want (%q, %q)", id, title, tt.id, tt.title)
			}
		})
	}
}

func TestTaskBeadRejectsMissingTaskAndMalformedBrief(t *testing.T) {
	for _, inputs := range []map[string]string{
		{},
		{"item": `{"title":"Add with tests"}`},
		{"TASK_ID": "tc-1", "TaskBrief": `{`},
	} {
		if _, _, err := taskBead(wf.Instruction{Inputs: inputs}); err == nil {
			t.Fatalf("accepted invalid task inputs: %v", inputs)
		}
	}
}

// Rebase receives only the typed task ID, so its prescribed code must come
// from the bead, not fields that happened to leak from the old Map input.
func TestRebaseResolvesTypedTaskFromTracker(t *testing.T) {
	in := wf.Instruction{Inputs: map[string]string{"item": `{"id":"tc-2"}`}}
	env := Env{RunBd: func(args ...string) ([]byte, error) {
		if strings.Join(args, " ") != "show tc-2 --json" {
			t.Fatalf("bd args = %q", args)
		}
		return []byte(`[{"id":"tc-2","title":"Unknown with tests","issue_type":"task"}]`), nil
	}}
	_, err := (tinycalc{}).rebase(in, env)
	if err == nil || !strings.Contains(err.Error(), `no prescribed code for task "Unknown with tests"`) {
		t.Fatalf("err = %v", err)
	}
}
