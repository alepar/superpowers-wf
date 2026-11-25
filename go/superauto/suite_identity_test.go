package superauto

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func linkedSuiteRepo(t *testing.T) (*scriptRepo, *scriptRepo) {
	t.Helper()
	client, engine := newScriptRepo(t), newScriptRepo(t)
	client.commit(".gitignore", "go/.engine\n")
	if err := os.MkdirAll(filepath.Join(client.dir, "go"), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(engine.dir, filepath.Join(client.dir, "go/.engine")); err != nil {
		t.Fatal(err)
	}
	return client, engine
}

// A change to either repository after a green run is a different identity: the
// finish runs, and the measurement says pass only when the new tree is clean.
// An engine HEAD change with an unchanged client tip never skips.
func TestSuiteIdentityRejectsChangedInputs(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{"engine-commit", "client-commit", "engine-unstaged", "engine-staged", "engine-untracked", "client-unstaged", "client-staged", "client-untracked", "retarget", "missing-link"} {
		t.Run(kind, func(t *testing.T) {
			c, e := linkedSuiteRepo(t)
			if code, _ := c.suite(finishFlags, "true"); code != 0 {
				t.Fatal(code)
			}
			tip := c.git("rev-parse", "HEAD")
			switch kind {
			case "engine-commit":
				e.commit("b.go", "package b\n")
			case "client-commit":
				c.commit("b.go", "package b\n")
			case "engine-unstaged", "engine-staged":
				e.write("a.go", "package changed\n")
				if kind == "engine-staged" {
					e.git("add", "a.go")
				}
			case "engine-untracked":
				e.write("extra", "product")
			case "client-unstaged", "client-staged":
				c.write("a.go", "package changed\n")
				if kind == "client-staged" {
					c.git("add", "a.go")
				}
			case "client-untracked":
				c.write("extra", "product")
			case "retarget":
				other := &scriptRepo{t: t, dir: filepath.Join(t.TempDir(), "clone")}
				e.git("clone", "-q", e.dir, other.dir)
				if err := os.Remove(filepath.Join(c.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other.dir, filepath.Join(c.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
			case "missing-link":
				if err := os.RemoveAll(e.dir); err != nil {
					t.Fatal(err)
				}
			}
			if code, _ := c.suite(finishFlags, "true"); code == suiteExitSkipped || c.runs() != 2 {
				t.Fatalf("changed %s reused green: exit=%d runs=%d", kind, code, c.runs())
			}
			m := c.measurement()
			want := "pass"
			if strings.Contains(kind, "staged") || strings.Contains(kind, "untracked") || kind == "missing-link" {
				want = "invalid"
			}
			if m.Status != want {
				t.Fatalf("status=%v, want %s", m.Status, want)
			}
			if strings.HasPrefix(kind, "engine-") && kind != "engine-commit" || kind == "retarget" || kind == "missing-link" {
				if m.Tip != tip {
					t.Errorf("client tip moved without a client commit: %q -> %q", tip, m.Tip)
				}
			}
		})
	}
}

func TestSuiteIdentityMeasurementOutcomes(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name, cmd, status string
		exit              int
	}{
		{"green", "true", "pass", 0}, {"red", "exit 2", "fail", 2}, {"timeout", "exit 124", "unavailable", 124}, {"missing-command", "a_command_that_does_not_exist", "unavailable", 127},
		{"engine-mutation", "git -C go/.engine -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit --allow-empty -qm mutation", "invalid", 0},
		{"client-mutation", "git -c user.name=t -c user.email=t@t -c commit.gpgsign=false commit --allow-empty -qm mutation", "invalid", 0},
		{"during-dirt", "echo dirt > go/.engine/extra", "invalid", 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c, _ := linkedSuiteRepo(t)
			if code, _ := c.suite(sweepFlags, tc.cmd); code != tc.exit {
				t.Fatalf("exit %d want %d", code, tc.exit)
			}
			m := c.measurement()
			if m.Status != tc.status || m.Exit != tc.exit || m.Command == "" {
				t.Fatalf("measurement %+v, want status %s exit %d", m, tc.status, tc.exit)
			}
			if m.Before.Client.Revision == "" || m.Before.Engine.Revision == "" || m.After.Client.Revision == "" || m.After.Engine.Revision == "" {
				t.Fatalf("missing identity: %+v", m)
			}
			if tc.status == "invalid" && m.Before == m.After {
				t.Fatalf("invalid run measured one identity: %+v", m)
			}
			if tc.status != "pass" {
				if code, _ := c.suite(finishFlags, "true"); code == suiteExitSkipped {
					t.Fatalf("a %s receipt skipped", tc.status)
				}
			}
		})
	}
}

// The identity is the actual link target on every observation, before and after
// the command, and a skip needs the same pair.
func TestSuiteIdentityResolvesActualTargetBeforeAndAfter(t *testing.T) {
	t.Parallel()
	c, e := linkedSuiteRepo(t)
	target := filepath.Join(e.dir, "api")
	if err := os.MkdirAll(target, 0755); err != nil {
		t.Fatal(err)
	}
	link := filepath.Join(c.dir, "go/.engine")
	if err := os.Remove(link); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
	if code, _ := c.suite(sweepFlags, "true"); code != 0 {
		t.Fatal(code)
	}
	m := c.measurement()
	if m.Status != "pass" || m.Before.EngineTarget != target || m.Before.Engine.Root != e.dir || m.Before.Client.Root != c.dir || m.Before.Engine.Revision != e.git("rev-parse", "HEAD") || m.Before.Client.Revision != c.git("rev-parse", "HEAD") || m.Before != m.After {
		t.Fatalf("wrong actual identity: %+v", m)
	}
	if code, _ := c.suite(finishFlags, "true"); code != suiteExitSkipped {
		t.Fatalf("unchanged linked pair did not skip: %d", code)
	}
	other := filepath.Join(t.TempDir(), "clone")
	e.git("clone", "-q", e.dir, other)
	if code, _ := c.suite(sweepFlags, "ln -sfn '"+other+"' go/.engine"); code != 0 {
		t.Fatal(code)
	}
	m = c.measurement()
	if m.Status != "invalid" || m.Before.EngineTarget == m.After.EngineTarget || m.Before.Engine.Revision != m.After.Engine.Revision || m.After.Engine.Root != other {
		t.Fatalf("during-measurement retarget accepted or not observed: %+v", m)
	}
}

// The run records root is outside the checkout: nothing is excluded from the
// tree's cleanliness, and the records root never makes the tree dirty.
func TestSuiteIdentityRecordsRootIsOutsideTheTree(t *testing.T) {
	t.Parallel()
	c, _ := linkedSuiteRepo(t)
	if code, _ := c.suite(sweepFlags, "true"); code != 0 {
		t.Fatal(code)
	}
	m := c.measurement()
	if m.Status != "pass" || !m.After.Client.Clean || m.After.ArtifactDirectory != c.records {
		t.Fatalf("records outside the checkout: %+v", m)
	}
	c.write("docs/superpowers/runs/demo/run.md", "in-tree run artifact\n")
	if code, _ := c.suite(sweepFlags, "true"); code != 0 {
		t.Fatal(code)
	}
	if m := c.measurement(); m.Status != "invalid" {
		t.Errorf("an untracked file in the checkout measured %+v, want invalid: no run directory is excluded", m)
	}
}
