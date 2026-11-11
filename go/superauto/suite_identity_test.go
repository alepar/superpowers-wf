package superauto

import (
	"context"
	"encoding/json"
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

func measurementJSON(t *testing.T, r *scriptRepo) map[string]any {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(r.dir, scriptRunDir, "suite-measurement.json"))
	if err != nil {
		t.Fatal(err)
	}
	var m map[string]any
	if err = json.Unmarshal(data, &m); err != nil {
		t.Fatalf("measurement JSON: %v: %s", err, data)
	}
	return m
}

func TestSuiteIdentityRejectsChangedInputs(t *testing.T) {
	for _, kind := range []string{"engine-commit", "client-commit", "engine-unstaged", "engine-staged", "engine-untracked", "client-unstaged", "client-staged", "client-untracked", "retarget", "missing-link"} {
		t.Run(kind, func(t *testing.T) {
			c, e := linkedSuiteRepo(t)
			if code, _ := c.suite(finishFlags, "true"); code != 0 {
				t.Fatal(code)
			}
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
			m := measurementJSON(t, c)
			want := "pass"
			if strings.Contains(kind, "staged") || strings.Contains(kind, "untracked") || kind == "missing-link" {
				want = "invalid"
			}
			if m["status"] != want {
				t.Fatalf("status=%v, want %s", m["status"], want)
			}
		})
	}
}

func TestSuiteIdentityMeasurementOutcomes(t *testing.T) {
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
			m := measurementJSON(t, c)
			if m["status"] != tc.status {
				t.Fatalf("status %v want %s", m["status"], tc.status)
			}
			for _, phase := range []string{"before", "after"} {
				s, ok := m[phase].(map[string]any)
				if !ok || s["client"] == nil || s["engine"] == nil {
					t.Fatalf("missing %s identity: %v", phase, m)
				}
			}
			if tc.status != "pass" && c.tip() != "" {
				t.Fatalf("invalid green tip %q", c.tip())
			}
		})
	}
}

// Replacing the measurement with absent/corrupt proof must never inherit green.
func TestSuiteIdentityMissingProofNeverSkips(t *testing.T) {
	for _, file := range []string{"suite-measurement.json", "suite-green-identity", "suite-green-tip"} {
		t.Run(file, func(t *testing.T) {
			c, _ := linkedSuiteRepo(t)
			c.suite(sweepFlags, "true")
			if err := os.Remove(filepath.Join(c.dir, scriptRunDir, file)); err != nil {
				t.Fatal(err)
			}
			if code, _ := c.suite(finishFlags, "true"); code == suiteExitSkipped {
				t.Fatal("missing proof skipped")
			}
		})
	}
	t.Run("invalid-measurement", func(t *testing.T) {
		c, _ := linkedSuiteRepo(t)
		c.suite(sweepFlags, "true")
		c.write(scriptRunDir+"/suite-measurement.json", `{"status":"invalid"}`)
		if code, _ := c.suite(finishFlags, "true"); code == suiteExitSkipped {
			t.Fatal("invalid proof skipped")
		}
	})
}

func TestSuiteIdentityRevalidation(t *testing.T) {
	for _, kind := range []string{"unchanged", "unlinked", "artifact-only", "artifact-plus-product", "engine-commit", "engine-dirty", "client-dirty", "retarget", "nonancestor", "inconsistent-exit", "invalid-measurement"} {
		t.Run(kind, func(t *testing.T) {
			c, e := linkedSuiteRepo(t)
			if kind == "unlinked" {
				if err := os.Remove(filepath.Join(c.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
			}
			c.suite(sweepFlags, "true")
			measured := c.git("rev-parse", "HEAD")
			switch kind {
			case "artifact-only":
				c.commit(scriptRunDir+"/report.md", "report")
			case "artifact-plus-product":
				c.commit(scriptRunDir+"/report.md", "report")
				c.commit("b.go", "package b")
			case "engine-commit":
				e.commit("b.go", "package b")
			case "engine-dirty":
				e.write("extra", "product")
			case "client-dirty":
				c.write("extra", "product")
			case "retarget":
				other := filepath.Join(t.TempDir(), "clone")
				e.git("clone", "-q", e.dir, other)
				if err := os.Remove(filepath.Join(c.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(other, filepath.Join(c.dir, "go/.engine")); err != nil {
					t.Fatal(err)
				}
			case "nonancestor", "inconsistent-exit", "invalid-measurement":
				m, err := ReadSuiteMeasurement(c.dir, scriptRunDir)
				if err != nil {
					t.Fatal(err)
				}
				if kind == "nonancestor" {
					m.Before.Client.Revision = strings.Repeat("0", 40)
					m.After = m.Before
				}
				if kind == "inconsistent-exit" {
					m.Exit = 2
				}
				if kind == "invalid-measurement" {
					m.Status = "invalid"
				}
				b, err := json.Marshal(m)
				if err != nil {
					t.Fatal(err)
				}
				c.write(scriptRunDir+"/suite-measurement.json", string(b))
			}
			p, err := RevalidateSuiteMeasurement(context.Background(), c.dir, scriptRunDir)
			if err != nil {
				t.Fatal(err)
			}
			want := kind == "unchanged" || kind == "unlinked" || kind == "artifact-only"
			if p.Valid != want {
				t.Fatalf("valid=%v want %v: %+v", p.Valid, want, p)
			}
			if want && p.MeasuredClient != measured {
				t.Fatalf("measured client rewritten: %q want %q", p.MeasuredClient, measured)
			}
			if kind == "artifact-only" {
				if !p.ArtifactOnly || len(p.ChangedPaths) == 0 {
					t.Fatalf("missing successor proof: %+v", p)
				}
				m, err := ReadSuiteMeasurement(c.dir, scriptRunDir)
				if err != nil || m.Before.Client.Revision != measured {
					t.Fatalf("measurement was rewritten: %+v %v", m, err)
				}
			}
			proof, err := os.ReadFile(filepath.Join(c.dir, scriptRunDir, "suite-revalidation.json"))
			if err != nil {
				t.Fatal(err)
			}
			var retained SuiteRevalidation
			if err = json.Unmarshal(proof, &retained); err != nil || retained.Valid != want {
				t.Fatalf("retained proof %s: %v", proof, err)
			}
		})
	}
}

// If the detached runner dies before the command returns, its durable artifact
// must describe this attempt as unavailable, never the preceding green attempt.
func TestSuiteIdentityPendingAttemptIsUnavailable(t *testing.T) {
	c, _ := linkedSuiteRepo(t)
	c.suite(sweepFlags, "true")
	code, _ := c.suite(sweepFlags, `grep -q '"status":"unavailable"' "$dir/suite-measurement.json"`)
	if code != 0 {
		t.Fatalf("running attempt retained old green measurement: exit %d", code)
	}
}

func TestSuiteIdentityRejectsDifferentArtifactDirectory(t *testing.T) {
	c, _ := linkedSuiteRepo(t)
	c.commit(".gitignore", "go/.engine\ndocs/superpowers/runs/\n")
	c.suite(sweepFlags, "true")
	b, err := os.ReadFile(filepath.Join(c.dir, scriptRunDir, "suite-measurement.json"))
	if err != nil {
		t.Fatal(err)
	}
	other := "docs/superpowers/runs/other"
	c.write(other+"/suite-measurement.json", string(b))
	p, err := RevalidateSuiteMeasurement(context.Background(), c.dir, other)
	if err != nil {
		t.Fatal(err)
	}
	if p.Valid {
		t.Fatal("measurement borrowed another run's artifact exclusion")
	}
}

func TestSuiteIdentityResolvesActualTargetBeforeAndAfter(t *testing.T) {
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
	m, err := ReadSuiteMeasurement(c.dir, scriptRunDir)
	if err != nil {
		t.Fatal(err)
	}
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
	m, err = ReadSuiteMeasurement(c.dir, scriptRunDir)
	if err != nil {
		t.Fatal(err)
	}
	if m.Status != "invalid" || m.Before.EngineTarget == m.After.EngineTarget || m.Before.Engine.Revision != m.After.Engine.Revision || m.After.Engine.Root != other {
		t.Fatalf("during-measurement retarget accepted or not observed: %+v", m)
	}
}

// Rename detection must not hide a removed product path behind its artifact destination.
func TestSuiteIdentityProductMovedIntoArtifacts(t *testing.T) {
	for _, consumer := range []string{"revalidation", "green-skip"} {
		t.Run(consumer, func(t *testing.T) {
			c, _ := linkedSuiteRepo(t)
			c.git("config", "diff.renames", "true")
			if code, _ := c.suite(sweepFlags, "true"); code != 0 {
				t.Fatalf("initial suite exit %d", code)
			}
			measured := c.git("rev-parse", "HEAD")
			destination := scriptRunDir + "/a.go"
			c.git("mv", "a.go", destination)
			c.git("commit", "-q", "-m", "move product into artifacts")
			if got := c.git("diff", "--name-only", measured, "HEAD", "--"); got != destination {
				t.Fatalf("fixture did not hide rename source: %q", got)
			}

			if consumer == "green-skip" {
				if code, _ := c.suite(finishFlags, "true"); code != 0 || c.runs() != 2 {
					t.Fatalf("product move reused green: exit=%d runs=%d, want real rerun", code, c.runs())
				}
				return
			}
			p, err := RevalidateSuiteMeasurement(context.Background(), c.dir, scriptRunDir)
			if err != nil {
				t.Fatal(err)
			}
			if p.Valid || p.ArtifactOnly || p.Reason != "client product diff" {
				t.Errorf("product move accepted as artifact-only: %+v", p)
			}
			paths := map[string]bool{}
			for _, path := range p.ChangedPaths {
				paths[path] = true
			}
			if !paths["a.go"] || !paths[destination] {
				t.Errorf("incomplete old/new path proof: %v", p.ChangedPaths)
			}
		})
	}
}
