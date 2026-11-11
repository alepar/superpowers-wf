package superauto

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
)

func TestSuiteMeasurementEvaluation(t *testing.T) {
	for _, command := range []string{"true", "exit 2"} {
		for _, change := range []string{"unchanged", "artifact", "product", "rename", "engine", "dirty", "client-staged", "client-unstaged", "engine-dirty", "engine-staged", "engine-unstaged", "nonancestor", "retarget", "broken", "removed", "mutation", "pass-nonzero", "fail-zero", "reserved", "pending", "other-run", "missing", "corrupt"} {
			t.Run(command+"/"+change, func(t *testing.T) {
				c, e := linkedSuiteRepo(t)
				c.suite(sweepFlags, command)
				original, err := ReadSuiteMeasurement(c.dir, scriptRunDir)
				if err != nil {
					t.Fatal(err)
				}
				run := scriptRunDir
				switch change {
				case "artifact":
					c.commit(scriptRunDir+"/report.md", "report")
				case "product":
					c.commit("b.go", "package b")
				case "rename":
					c.git("config", "diff.renames", "true")
					c.git("mv", "a.go", scriptRunDir+"/a.go")
					c.git("commit", "-qm", "move product")
				case "engine":
					e.commit("b.go", "package b")
				case "dirty":
					c.write("extra", "dirty")
				case "client-staged", "client-unstaged":
					c.write("a.go", "package changed")
					if change == "client-staged" {
						c.git("add", "a.go")
					}
				case "engine-staged", "engine-unstaged":
					e.write("a.go", "package changed")
					if change == "engine-staged" {
						e.git("add", "a.go")
					}
				case "engine-dirty":
					e.write("extra", "dirty")
				case "retarget", "broken", "removed":
					link := filepath.Join(c.dir, "go/.engine")
					if err := os.Remove(link); err != nil {
						t.Fatal(err)
					}
					if change != "removed" {
						target := filepath.Join(t.TempDir(), "engine")
						if change == "retarget" {
							e.git("clone", "-q", e.dir, target)
						}
						if err := os.Symlink(target, link); err != nil {
							t.Fatal(err)
						}
					}
				case "nonancestor", "mutation", "pass-nonzero", "fail-zero", "reserved", "pending":
					m := original
					switch change {
					case "nonancestor":
						m.Before.Client.Revision = strings.Repeat("0", 40)
						m.After = m.Before
					case "mutation":
						m.After.Client.Revision = "changed"
					case "pass-nonzero":
						m.Status = "pass"
						m.Exit = 2
					case "fail-zero":
						m.Status = "fail"
						m.Exit = 0
					case "reserved":
						m.Status = "fail"
						m.Exit = 124
					case "pending":
						m.Status = "unavailable"
						m.Exit = -1
					}
					b, _ := json.Marshal(m)
					c.write(scriptRunDir+"/suite-measurement.json", string(b))
				case "other-run":
					run = "docs/superpowers/runs/other"
					b, _ := json.Marshal(original)
					c.write(run+"/suite-measurement.json", string(b))
				case "missing":
					if err := os.Remove(filepath.Join(c.dir, run, "suite-measurement.json")); err != nil {
						t.Fatal(err)
					}
				case "corrupt":
					c.write(run+"/suite-measurement.json", "{")
				}
				check, err := EvaluateSuiteMeasurement(context.Background(), c.dir, run)
				if change == "missing" || change == "corrupt" {
					if check.Error == "" || check.Measurement != nil || check.Revalidation != nil {
						t.Fatalf("bad unavailable envelope: %+v", check)
					}
					return
				}
				if err != nil || check.Error != "" || check.Measurement == nil || check.Revalidation == nil {
					t.Fatalf("evaluation: %+v %v", check, err)
				}
				want := change == "unchanged" || change == "artifact"
				if check.Revalidation.Valid != want {
					t.Fatalf("proof %+v want valid=%v", check.Revalidation, want)
				}
				if check.MeasurementRef != filepath.Join(c.dir, run, "suite-measurement.json") {
					t.Fatalf("reference %q", check.MeasurementRef)
				}
				if change == "unchanged" || change == "artifact" {
					if !reflect.DeepEqual(*check.Measurement, original) {
						t.Fatal("rewrote measurement")
					}
				}
				if change == "artifact" && (!check.Revalidation.ArtifactOnly || !slices.Contains(check.Revalidation.ChangedPaths, scriptRunDir+"/report.md")) {
					t.Fatalf("missing successor paths: %+v", check.Revalidation)
				}
				if change == "rename" && (!slices.Contains(check.Revalidation.ChangedPaths, "a.go") || !slices.Contains(check.Revalidation.ChangedPaths, scriptRunDir+"/a.go")) {
					t.Fatalf("incomplete rename: %+v", check.Revalidation)
				}
				if _, err := os.Stat(filepath.Join(c.dir, run, "suite-revalidation.json")); !os.IsNotExist(err) {
					t.Fatal("evaluation wrote proof")
				}
				if want && command == "exit 2" {
					p, err := RevalidateSuiteMeasurement(context.Background(), c.dir, run)
					if err != nil || p.Valid {
						t.Fatalf("green API accepted red: %+v %v", p, err)
					}
				}
			})
		}
	}
}

func TestSuiteMeasurementRejectsEscapingRun(t *testing.T) {
	c, _ := linkedSuiteRepo(t)
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(c.dir, "escape")); err != nil {
		t.Fatal(err)
	}
	for _, run := range []string{".", outside, "escape"} {
		check, _ := EvaluateSuiteMeasurement(context.Background(), c.dir, run)
		if check.Error == "" || check.Revalidation != nil || check.Measurement != nil {
			t.Fatalf("accepted %s: %+v", run, check)
		}
	}
	entries, err := os.ReadDir(outside)
	if err != nil || len(entries) != 0 {
		t.Fatalf("outside writes: %v %v", entries, err)
	}
}

func TestSuiteMeasurementCanonicalReference(t *testing.T) {
	c, _ := linkedSuiteRepo(t)
	c.suite(sweepFlags, "true")
	alias := filepath.Join(t.TempDir(), "client")
	if err := os.Symlink(c.dir, alias); err != nil {
		t.Fatal(err)
	}
	// Bind the relative run path against the caller's actual cwd, not Git root.
	check, err := EvaluateSuiteMeasurement(context.Background(), filepath.Join(alias, "go"), "../"+scriptRunDir)
	if err != nil || check.Error != "" || check.Revalidation == nil || !check.Revalidation.Valid || check.MeasurementRef != filepath.Join(c.dir, scriptRunDir, "suite-measurement.json") {
		t.Fatalf("canonical binding: %+v %v", check, err)
	}
}
