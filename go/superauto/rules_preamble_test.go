package superauto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wftest"
)

// Every prompt a code run issues, rendered from the production prompt files
// of the real skills root (not the placeholder fixture assets or the stub
// prompts skillsRootDir writes), opens with the engine's rules for any agent,
// exactly once, then the production template from its title on: the engine
// writes wf.RulesForAnyAgent ahead of the definition's text, and the fork
// binds no second copy.
func TestIssuedProductionPromptsCarryTheEngineRules(t *testing.T) {
	t.Parallel()
	root := realRoot(t)
	w := newGateWorld()
	newTracker(w, trackedBead{ID: "t1"})
	tr := wftest.New(codeHarness(false), wftest.WithAssets(root), wftest.WithParams(harnessParams(t)), wftest.WithWorld(withNoLedger(w)), wftest.WithTB(t)).
		Run(append(taskScript(headH1), finishScript()...)...)
	issued := firstIssued(t, tr)
	for state, file := range map[string]string{"Implement": "implementer-prompt.md", "Review": "task-reviewer-prompt.md", "Sweep": "sweep-prompt.md", "FinalRev": "final-review-prompt.md"} {
		in, ok := issued[state]
		if !ok {
			t.Errorf("no %s prompt was issued", state)
			continue
		}
		raw, err := os.ReadFile(filepath.Join(root, "super-code", file))
		if err != nil {
			t.Fatal(err)
		}
		title, _, _ := strings.Cut(string(raw), "\n")
		if !strings.HasPrefix(in.Prompt, wf.RulesForAnyAgent+"\n\n"+title+"\n") {
			t.Errorf("%s: the issued prompt does not open with the rules, then %s:\n%.300s", state, file, in.Prompt)
		}
		if n := strings.Count(in.Prompt, wf.RulesForAnyAgent); n != 1 {
			t.Errorf("%s: the rules appear %d times, want once", state, n)
		}
	}
}

// The templates stay usable without the engine: they are handed out raw by
// dispatch-text and by the standalone upstream-feedback skill, so none names
// the engine-only RULES binding (tests/super-code/test-dispatch-text.sh
// checks the raw dispatch's full binding set).
func TestTemplatesNameNoEngineOnlyRulesToken(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "skills")
	err := filepath.WalkDir(root, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		raw, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		if strings.Contains(string(raw), "[RULES]") {
			t.Errorf("%s names the engine-only [RULES] token", p)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
