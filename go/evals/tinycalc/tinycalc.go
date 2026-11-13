// Package tinycalc is the first eval project: a fixture repository template,
// the prescriptive idea text and the expectation a finished run is checked
// against.
//
// Owns: the fixture template files, the idea text and the Expectation value.
// Does not: check a run (evals/verify does, from the Expectation) or answer
// the run's instructions (evals/oracle does).
// Extend by: a new eval project is a sibling package with its own fixture,
// idea and Expectation; verify and oracle do not change.
package tinycalc

import (
	"embed"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The fixture files end in .txt where a real file would be a nested Go module
// (go:embed skips a directory holding go.mod).
//
//go:embed fixture idea.md
var files embed.FS

// Idea returns the prescriptive idea text the eval run starts from.
func Idea() string {
	b, err := files.ReadFile("idea.md")
	if err != nil {
		panic("tinycalc: " + err.Error())
	}
	return string(b)
}

// WriteFixture writes the fixture repository template into dir, each file
// without its .txt suffix, plus AGENTS.md and CLAUDE.md carrying the managed git-authority
// section, so a repo committed from it passes the git-authority preflight.
func WriteFixture(dir string) error {
	// bd init adds its own CLAUDE.md block, which makes CLAUDE.md a carrying file
	// too, so both carry the section from the start.
	for name, head := range map[string]string{"AGENTS.md": "", "CLAUDE.md": "# tinycalc\n\n## Beads Issue Tracker\n\nUse bd for tracking.\n"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(superauto.ApplyGitAuthority(head)), 0o644); err != nil {
			return err
		}
	}
	return fs.WalkDir(files, "fixture", func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := files.ReadFile(p)
		if err != nil {
			return err
		}
		dst := filepath.Join(dir, strings.TrimSuffix(strings.TrimPrefix(p, "fixture/"), ".txt"))
		if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
			return err
		}
		return os.WriteFile(dst, b, 0o644)
	})
}

// Expectation is what a finished tinycalc run must look like: the three
// prescribed leaves plus the Integration sweep, the Mul-blocked-by-Add edge,
// and the three signatures.
var Expectation = verify.Expectation{
	Terminal:     "Done",
	Leaves:       []string{"Add with tests", "Sub with tests", "Mul with tests"},
	SweepPrefix:  "Integration sweep:",
	CoversPrefix: "Covers:",
	Edges:        []verify.Edge{{Dependent: "Mul with tests", Blocker: "Add with tests"}},
	Funcs: map[string]string{
		"Add": "func Add(a, b int) int",
		"Sub": "func Sub(a, b int) int",
		"Mul": "func Mul(a, b int) int",
	},
}
