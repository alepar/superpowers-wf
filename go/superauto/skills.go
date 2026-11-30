package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"sync"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// SkillPrompt names a definition-owned prompt, resolved by the engine.
func SkillPrompt(rel string) string { return "{assets}/" + rel }

func buildAssets() string {
	checkout, _ := Build()
	return checkout.SkillsDir
}

func inWorktree(p string) string { return wf.PathTemplate("{integrationWorktree}/" + p) }

func inRecords(p string) string { return wf.PathTemplate("{records}/" + p) }

func effectRecordPath(p string) wf.Text { return wf.PathText("{records}/" + p) }

// BuildCheckout is the fork checkout this binary was compiled from.
type BuildCheckout struct {
	Dir       string
	SkillsDir string
}

var buildCheckout = sync.OnceValues(func() (BuildCheckout, bool) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return BuildCheckout{}, false
	}
	return locateCheckout(file)
})

func Build() (BuildCheckout, bool) { return buildCheckout() }

func locateCheckout(file string) (BuildCheckout, bool) {
	if !filepath.IsAbs(file) {
		return BuildCheckout{}, false
	}
	dir := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	skills := filepath.Join(dir, "skills")
	for _, rel := range []string{filepath.Join("super-code", "scripts"), "super-design"} {
		if fi, err := os.Stat(filepath.Join(skills, rel)); err != nil || !fi.IsDir() {
			return BuildCheckout{}, false
		}
	}
	return BuildCheckout{Dir: dir, SkillsDir: skills}, true
}

func checkoutVersion(skillsDir string) (string, error) {
	path := filepath.Join(skillsDir, "..", ".claude-plugin", "plugin.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var pj struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &pj); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if pj.Version == "" {
		return "", fmt.Errorf("%s has no version", path)
	}
	return pj.Version, nil
}

func tieredPromptTemplate(state, path string, inputs ...wf.Input) wf.Prompt {
	return wf.PromptTemplate(path, withTypedScratch(state, inputs)...)
}

func tieredPromptTemplateFor[I any](state string, sel func(item I) string, path string, sections []string, inputs ...wf.Input) wf.Prompt {
	return wf.PromptTemplateFor(sel, path, sections, withTypedScratch(state, inputs)...)
}

func stateOf(d *wf.Def, state string) string { return d.Name() + "-" + state }

func taskState(d *wf.Def, state string) string { return stateOf(d, state) + "-{taskId}" }

func withTypedScratch(state string, inputs []wf.Input) []wf.Input {
	return append(slices.Clone(inputs), wf.BoundPath("SCRATCH", "{records}/scratch/"+state))
}
