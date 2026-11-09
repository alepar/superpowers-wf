package testroot

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// recorder is a testing.TB whose Skipf and Fatalf record the reason and unwind.
type recorder struct {
	testing.TB
	logs    []string
	skipped string
	fatal   string
}

type skipped struct{}
type fatalled struct{}

func (r *recorder) Helper() {}
func (r *recorder) Logf(f string, a ...any) {
	r.logs = append(r.logs, strings.TrimSpace(fmt.Sprintf(f, a...)))
}
func (r *recorder) Skipf(f string, a ...any) {
	r.skipped = fmt.Sprintf(f, a...)
	panic(skipped{})
}
func (r *recorder) Fatalf(f string, a ...any) {
	r.fatal = fmt.Sprintf(f, a...)
	panic(fatalled{})
}

func resolve(t *testing.T, build string) (root string, r *recorder) {
	t.Helper()
	r = &recorder{TB: t}
	defer func() {
		if p := recover(); p != nil {
			switch p.(type) {
			case skipped, fatalled:
			default:
				panic(p)
			}
		}
	}()
	root = Resolve(r, build)
	return root, r
}

// binDir is a PATH holding fake executables with the given names.
func binDir(t *testing.T, names ...string) string {
	t.Helper()
	dir := t.TempDir()
	for _, n := range names {
		if err := os.WriteFile(filepath.Join(dir, n), []byte("#!/bin/sh\n"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

func TestEnvWins(t *testing.T) {
	t.Setenv(Env, "/some/root")
	t.Setenv("PATH", binDir(t))
	root, r := resolve(t, "")
	if root != "/some/root" || r.skipped != "" {
		t.Errorf("root = %q, skipped = %q; want /some/root, no skip", root, r.skipped)
	}
	if len(r.logs) != 1 || !strings.Contains(r.logs[0], "/some/root") {
		t.Errorf("logs = %q, want one line naming the root", r.logs)
	}
}

func TestBuildCheckoutWithTools(t *testing.T) {
	t.Setenv(Env, "")
	t.Setenv("PATH", binDir(t, "node", "jq"))
	root, r := resolve(t, "/build/skills")
	if root != "/build/skills" || r.skipped != "" {
		t.Errorf("root = %q, skipped = %q; want /build/skills, no skip", root, r.skipped)
	}
}

func TestMissingToolsFailClosed(t *testing.T) {
	for _, c := range []struct {
		name  string
		have  []string
		want  string
		wantN bool // the reason may name node
	}{
		{"no jq", []string{"node"}, "jq", false},
		{"no node", []string{"jq"}, "node", true},
		{"neither", nil, "node and jq", true},
	} {
		for _, optOut := range []bool{false, true} {
			name := c.name + " fails"
			if optOut {
				name = c.name + " skips with the opt-out"
			}
			t.Run(name, func(t *testing.T) {
				t.Setenv(Env, "")
				t.Setenv(AllowMissingEnv, map[bool]string{false: "", true: "1"}[optOut])
				t.Setenv("PATH", binDir(t, c.have...))
				root, r := resolve(t, "/build/skills")
				got, other := r.fatal, r.skipped
				if optOut {
					got, other = r.skipped, r.fatal
				}
				if root != "" || !strings.Contains(got, c.want) || other != "" {
					t.Errorf("root = %q, fatal = %q, skip = %q; want only a %s naming %q", root, r.fatal, r.skipped, map[bool]string{false: "fatal", true: "skip"}[optOut], c.want)
				}
				if !strings.Contains(got, AllowMissingEnv) {
					t.Errorf("reason %q does not name the opt-out %s", got, AllowMissingEnv)
				}
				if !c.wantN && strings.Contains(got, "node") {
					t.Errorf("reason %q names node, which is present", got)
				}
			})
		}
	}
}

func TestSkipsWithoutCheckout(t *testing.T) {
	t.Setenv(Env, "")
	t.Setenv("PATH", binDir(t, "node", "jq"))
	t.Setenv(AllowMissingEnv, "")
	root, r := resolve(t, "")
	if root != "" || !strings.Contains(r.skipped, "build checkout") || r.fatal != "" {
		t.Errorf("root = %q, skip = %q, fatal = %q; want a skip naming the missing checkout, not a failure", root, r.skipped, r.fatal)
	}
}
