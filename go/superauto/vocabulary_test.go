package superauto

import (
	"bytes"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// The rendered vocabulary files are what go generate makes from the Go
// definitions now: a change to a token set that is not regenerated fails here.
func TestVocabularyFilesAreCurrent(t *testing.T) {
	v := ScriptVocabulary()
	js, err := RenderVocabularyJSON(v)
	if err != nil {
		t.Fatal(err)
	}
	sh, err := RenderVocabularyShell(v)
	if err != nil {
		t.Fatal(err)
	}
	for _, root := range VocabularyRoots {
		for path, want := range map[string][]byte{VocabularyJSONPath: js, VocabularyShellPath: sh} {
			file := filepath.Join("..", filepath.FromSlash(root), path)
			got, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(got, want) {
				t.Errorf("%s is stale: run go generate ./superauto from go/", file)
			}
		}
	}
}

// The vocabulary refuses what a reader would misread.
func TestVocabularyRefusesAmbiguousSets(t *testing.T) {
	for name, v := range map[string]Vocabulary{
		"prefix first": {Version: 1, RunPhases: []string{"a"}, LivePhases: []string{"a"}, TaskReportStatuses: []string{"DONE", "DONE_X"}, PassStatuses: []string{"DONE"}},
		"repeated":     {Version: 1, RunPhases: []string{"a", "a"}, LivePhases: []string{"a"}, TaskReportStatuses: []string{"DONE"}, PassStatuses: []string{"DONE"}},
		"line break":   {Version: 1, RunPhases: []string{"a\nb"}, LivePhases: []string{"a"}, TaskReportStatuses: []string{"DONE"}, PassStatuses: []string{"DONE"}},
		"empty set":    {Version: 1, RunPhases: []string{"a"}, LivePhases: nil, TaskReportStatuses: []string{"DONE"}, PassStatuses: []string{"DONE"}},
		"stray pass":   {Version: 1, RunPhases: []string{"a"}, LivePhases: []string{"a"}, TaskReportStatuses: []string{"DONE"}, PassStatuses: []string{"CLEAN"}},
	} {
		if _, err := RenderVocabularyJSON(v); err == nil {
			t.Errorf("%s: rendered", name)
		}
	}
	if err := ScriptVocabulary().check(); err != nil {
		t.Fatal(err)
	}
	// Every Phase is a run phase, and only done is not live.
	v := ScriptVocabulary()
	for _, p := range Phases {
		if !slices.Contains(v.RunPhases, string(p)) || (p == PhaseDone) == slices.Contains(v.LivePhases, string(p)) {
			t.Errorf("phase %s missing", p)
		}
	}
}
