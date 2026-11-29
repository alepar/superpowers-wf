// Command schemagen exports the registered agent result schemas.
package main

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/alepar/superpowers-wf/go/superauto"
)

func main() {
	if err := generate(filepath.Join("..", "..", "skills")); err != nil {
		fmt.Fprintln(os.Stderr, "schemagen:", err)
		os.Exit(1)
	}
}

func generate(skills string) error {
	root := filepath.Join(skills, filepath.FromSlash(superauto.AgentSchemaDirectory))
	return writeSchemas(root, superauto.AgentSchemaFiles())
}

func writeSchemas(root string, files map[string][]byte) error {
	for _, path := range slices.Sorted(maps.Keys(files)) {
		file := filepath.Join(root, filepath.FromSlash(path))
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(file, files[path], 0o644); err != nil {
			return err
		}
	}
	return fs.WalkDir(os.DirFS(root), ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || filepath.Ext(path) != ".json" {
			return err
		}
		if _, keep := files[path]; !keep {
			return os.Remove(filepath.Join(root, filepath.FromSlash(path)))
		}
		return nil
	})
}
