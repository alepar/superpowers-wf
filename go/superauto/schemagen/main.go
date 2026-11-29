// Command schemagen exports the registered and legacy agent result schemas.
package main

import (
	"bytes"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"slices"

	"github.com/alepar/superpowers-wf/go/superauto"
	"github.com/alepar/superpowers-wf/go/superauto/legacy"
)

func main() {
	if err := generate(filepath.Join("..", "..", "skills")); err != nil {
		fmt.Fprintln(os.Stderr, "schemagen:", err)
		os.Exit(1)
	}
}

func generate(skills string) error {
	coordinator := filepath.Join(skills, "super-code", "coordinator.js")
	source, err := os.ReadFile(coordinator)
	if err != nil {
		return err
	}
	rendered, err := legacy.CoordinatorSource(source)
	if err != nil {
		return err
	}
	root := filepath.Join(skills, filepath.FromSlash(superauto.AgentSchemaDirectory))
	if err := writeSchemas(root, superauto.AgentSchemaFiles()); err != nil {
		return err
	}
	if bytes.Equal(source, rendered) {
		return nil
	}
	return os.WriteFile(coordinator, rendered, 0o644)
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
