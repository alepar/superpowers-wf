package tinycalc_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
)

func TestIdeaNamesThreeBeads(t *testing.T) {
	idea := tinycalc.Idea()
	for _, want := range []struct{ title, sig, test string }{
		{"Add with tests", "func Add(a, b int) int", "go test -run TestAdd ./..."},
		{"Sub with tests", "func Sub(a, b int) int", "go test -run TestSub ./..."},
		{"Mul with tests", "func Mul(a, b int) int", "go test -run TestMul ./..."},
	} {
		for _, s := range []string{want.title, want.sig, want.test} {
			if !strings.Contains(idea, s) {
				t.Errorf("idea lacks %q", s)
			}
		}
	}
	if n := strings.Count(idea, "with tests"); n != 3 {
		t.Errorf("idea names %d '... with tests' beads, want exactly 3", n)
	}
}

func TestIdeaPrescribesMulEdge(t *testing.T) {
	idea := tinycalc.Idea()
	if !strings.Contains(idea, "blocked-by <Add id>: consumes Add") {
		t.Error("idea lacks the Mul blocked-by line")
	}
	if !strings.Contains(idea, "repeated Add") {
		t.Error("idea does not say Mul is built by repeated Add")
	}
	e := tinycalc.Expectation
	if len(e.Edges) != 1 || e.Edges[0].Dependent != "Mul with tests" || e.Edges[0].Blocker != "Add with tests" {
		t.Errorf("expectation edges = %+v, want Mul blocked by Add only", e.Edges)
	}
	if len(e.Leaves) != 3 || e.Terminal != "Done" || e.SweepPrefix != "Integration sweep:" || e.CoversPrefix != "Covers:" {
		t.Errorf("expectation = %+v", e)
	}
	for _, name := range []string{"Add", "Sub", "Mul"} {
		if e.Funcs[name] != "func "+name+"(a, b int) int" {
			t.Errorf("signature of %s = %q", name, e.Funcs[name])
		}
	}
}

func TestWriteFixtureBuilds(t *testing.T) {
	if _, err := exec.LookPath("go"); err != nil {
		t.Skip("go not on PATH; skipping fixture build")
	}
	dir := t.TempDir()
	if err := tinycalc.WriteFixture(dir); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"go.mod", "README.md", "calc.go"} {
		if _, err := os.Stat(filepath.Join(dir, f)); err != nil {
			t.Errorf("fixture lacks %s: %v", f, err)
		}
	}
	if _, err := os.Stat(filepath.Join(dir, "go.mod.txt")); err == nil {
		t.Error("the .txt suffix was not stripped")
	}
	cmd := exec.Command("go", "build", "./...")
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
}
