// Command vocabgen renders superauto's script vocabulary into the skill
// tree: go generate ./superauto runs it from go/superauto.
package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/alepar/superpowers-wf/go/superauto"
)

func main() {
	for _, root := range superauto.VocabularyRoots {
		if err := run(filepath.Join("..", filepath.FromSlash(root))); err != nil {
			fmt.Fprintln(os.Stderr, "vocabgen:", err)
			os.Exit(1)
		}
	}
}

func run(skills string) error {
	v := superauto.ScriptVocabulary()
	js, err := superauto.RenderVocabularyJSON(v)
	if err != nil {
		return err
	}
	sh, err := superauto.RenderVocabularyShell(v)
	if err != nil {
		return err
	}
	for path, data := range map[string][]byte{superauto.VocabularyJSONPath: js, superauto.VocabularyShellPath: sh} {
		if err := os.WriteFile(filepath.Join(skills, path), data, 0o644); err != nil {
			return err
		}
	}
	return nil
}
