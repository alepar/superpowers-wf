package testroot

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sync"
	"testing"
)

// Preserve the build environment before a fixture moves HOME to a temporary
// repo. In particular, all callers reuse the original on-disk Go build cache.
var superBuildEnv = os.Environ()
var superBinary struct {
	once      sync.Once
	dir, path string
	err       error
}

// SuperBinary builds the real command once per test process. In-process engine
// evals need its hidden command handler; their test executable cannot supply it.
// The caller's TestMain removes this private ignored directory after m.Run.
func SuperBinary(t testing.TB, moduleDir string) string {
	t.Helper()
	superBinary.once.Do(func() {
		module, err := filepath.Abs(moduleDir)
		if err != nil {
			superBinary.err = err
			return
		}
		bins := filepath.Join(filepath.Dir(module), ".superpowers", "bin")
		if err := os.MkdirAll(bins, 0755); err != nil {
			superBinary.err = err
			return
		}
		superBinary.dir, superBinary.err = os.MkdirTemp(bins, "eval-super-")
		if superBinary.err != nil {
			return
		}
		superBinary.path = filepath.Join(superBinary.dir, "super")
		cmd := exec.Command("go", "build", "-o", superBinary.path, "./cmd/super")
		cmd.Dir, cmd.Env = module, superBuildEnv
		if out, err := cmd.CombinedOutput(); err != nil {
			superBinary.err = fmt.Errorf("build real super command: %w\n%s", err, out)
		}
	})
	if superBinary.err != nil {
		t.Fatal(superBinary.err)
	}
	return superBinary.path
}

func CleanupSuperBinary() {
	if superBinary.dir != "" {
		os.RemoveAll(superBinary.dir)
	}
}
