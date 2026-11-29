package superauto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

func TestArchivedStepBackFirstSubmit(t *testing.T) {
	type ReplayKeys struct{}
	results := os.Getenv("STEP_BACK_AB_RESULTS")
	if results == "" {
		t.Fatal("set STEP_BACK_AB_RESULTS to the trial output directory")
	}
	for _, name := range []string{"01-A", "01-B", "02-A", "02-B", "03-A", "03-B"} {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(results, name+".json"))
			if os.IsNotExist(err) {
				t.Log("first submit refused: no valid submission")
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			keyText, err := os.ReadFile(filepath.Join("testdata", "prompt-ab", "step-back", "captured", name[:2], "keys.txt"))
			if err != nil {
				t.Fatal(err)
			}
			var items []roundListItem
			for _, line := range strings.Split(strings.TrimSpace(string(keyText)), "\n") {
				id, key, ok := strings.Cut(line, " ")
				if !ok {
					t.Fatalf("bad keys line %q", line)
				}
				items = append(items, roundListItem{ID: rid(id), Key: key})
			}
			d := wf.New("step-back-replay")
			registerStepBackEnums(d)
			keys := wf.NewCompute[ReplayKeys](d, func(_ wf.Ctx) (topKeysOut, error) {
				return topKeysOut{Readable: true, Items: items}, nil
			})
			a := wf.NewAgent[resultAsk, StepBackResult](d)
			end := wf.NewTerminal[resultAccepted](d, wf.Success)
			dead := wf.NewTerminal[resultDead](d, wf.Stopped)
			keys.Then(keys.To(a, "keys recorded"))
			check := StepBackResultCheck
			if strings.HasSuffix(name, "-A") {
				check = wf.Checkf("step-back-schema", func(r StepBackResult, _ wf.Ctx) error {
					// Arm A's check is identical except for the new required field.
					r.Target = "ignored for A"
					return checkStepBack(r)
				})
			}
			a.Spec(wf.PromptText("answer"), wf.Retry[resultAsk](wf.Const(0), a.To(dead, "refused")), check, stepBackIDsCheck(keys))
			a.Then(a.To(end, "accepted"))
			h := newHarness(t, d, skillsRootDir(t), nil)
			run := h.run(d, map[string]string{"workdir": "/work"})
			ins := h.next(run)
			if len(ins) != 1 || ins[0].Kind != wf.InstructionAgent {
				t.Fatalf("expected one agent: %v", ins)
			}
			refused, err := h.e.(*wf.Engine).CheckOutput(run, ins[0].Name, data, "")
			if err != nil {
				t.Fatal(err)
			}
			if len(refused) != 0 {
				t.Logf("first submit refused: %v", refused)
				return
			}
			t.Log("first submit accepted by engine")
		})
	}
}
