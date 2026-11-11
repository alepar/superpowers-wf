package main

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The configuration smoke at the CLI: each served entry's model-tiers
// preflight under claude, codex and generic, and the served-registration lint.

var entryRunParams = map[string][]string{
	"superauto":   {"goal=Test", "suite-command=true"},
	"supercode":   {"epic=test-1", "suite-command=true"},
	"superdesign": {"goal=Test"},
	"superroast":  {"mode=design", "target=idea.md"},
}

// runEntry calls `super run <entry>` in a fresh git repo with extra flags and
// returns its exit code, stderr and state dir.
func runEntry(t *testing.T, entry string, flags ...string) (code int, stderr, stateDir string) {
	t.Helper()
	build, ok := superauto.Build()
	if !ok {
		t.Fatal("no build checkout")
	}
	dir := t.TempDir()
	for _, argv := range [][]string{{"git", "init", "-q", "-b", "main"},
		{"git", "-c", "user.email=a@b", "-c", "user.name=a", "commit", "-q", "--allow-empty", "-m", "init"}} {
		cmd := exec.Command(argv[0], argv[1:]...)
		cmd.Dir = dir
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("%v: %v\n%s", argv, err, out)
		}
	}
	t.Chdir(dir)
	stateDir = filepath.Join(dir, "state")
	args := []string{"run", entry, "--workspace", dir, "--state-dir", stateDir,
		"--param", "skillsRoot=" + build.SkillsDir, "--param", "base=main"}
	for _, p := range entryRunParams[entry] {
		args = append(args, "--param", p)
	}
	args = append(args, flags...)
	oldArgs := os.Args
	os.Args = append([]string{"super"}, args...)
	defer func() { os.Args = oldArgs }()
	var out, er bytes.Buffer
	code = wf.CLI(config(), args, &out, &er)
	return code, er.String(), stateDir
}

// Every served registration, child definitions included, uses only tiers the
// claude and codex rows resolve: the model-tiers check passes and a run starts.
func TestEveryEntryModelTiersResolveUnderClaudeAndCodex(t *testing.T) {
	evalenv.Isolate(t)
	for entry := range entryRunParams {
		for harness, want := range map[string]string{"claude": "opus", "codex": "gpt-6-astra"} {
			t.Run(entry+"/"+harness, func(t *testing.T) {
				code, stderr, state := runEntry(t, entry, "--harness", harness)
				if code != 0 {
					t.Fatalf("run exited %d: %s", code, stderr)
				}
				run, err := os.ReadFile(filepath.Join(state, "run-id"))
				if err != nil {
					t.Fatal(err)
				}
				recs, err := verify.ReadJournal(state, wf.RunID(strings.TrimSpace(string(run))))
				if err != nil {
					t.Fatal(err)
				}
				for _, rec := range recs {
					if rec.Kind != wf.JournalRunStarted {
						continue
					}
					var d wf.RunStartedData
					if err := json.Unmarshal(rec.Data, &d); err != nil {
						t.Fatal(err)
					}
					if d.Harness != harness || d.Models["strong"] != want {
						t.Errorf("run_started harness %q Models %v, want %s with strong=%s", d.Harness, d.Models, harness, want)
					}
					return
				}
				t.Error("no run_started record")
			})
		}
	}
}

// A generic harness has no model row: run refuses at preflight, names
// --model-map, and leaves no journal. A map covering every tier lets it run
// and is journaled as the run's Models.
func TestGenericHarnessNeedsModelMap(t *testing.T) {
	evalenv.Isolate(t)
	full := "light=m-light,standard=m-standard,strong=m-strong,top=m-top"
	for entry := range entryRunParams {
		t.Run(entry, func(t *testing.T) {
			code, stderr, state := runEntry(t, entry, "--harness", "generic")
			if code != 2 {
				t.Errorf("generic without --model-map exited %d, want 2: %s", code, stderr)
			}
			if !strings.Contains(stderr, "refused: model-tiers:") || !strings.Contains(stderr, "\nfix: ") || !strings.Contains(stderr, "--model-map") {
				t.Errorf("refusal lacks refused: model-tiers / fix: naming --model-map:\n%s", stderr)
			}
			if _, err := os.Stat(state); !os.IsNotExist(err) {
				t.Errorf("state dir exists after a refused run (stat err %v)", err)
			}

			code, stderr, state = runEntry(t, entry, "--harness", "generic", "--model-map", full)
			if code != 0 {
				t.Fatalf("generic with a full --model-map exited %d: %s", code, stderr)
			}
			run, err := os.ReadFile(filepath.Join(state, "run-id"))
			if err != nil {
				t.Fatal(err)
			}
			recs, err := verify.ReadJournal(state, wf.RunID(strings.TrimSpace(string(run))))
			if err != nil {
				t.Fatal(err)
			}
			for _, rec := range recs {
				if rec.Kind == wf.JournalRunStarted {
					var d wf.RunStartedData
					if err := json.Unmarshal(rec.Data, &d); err != nil {
						t.Fatal(err)
					}
					if d.Models["strong"] != "m-strong" {
						t.Errorf("run_started Models = %v, want the --model-map values", d.Models)
					}
					return
				}
			}
			t.Error("no run_started record")
		})
	}
}

// The served-registration lint (LintServed: Lint plus no literal wf.Model) over
// every cmd/super registration passes.
func TestServedRegistrationsPassServedLint(t *testing.T) {
	regs := config().Defs
	if len(regs) != 4 {
		t.Fatalf("%d registrations, want 4", len(regs))
	}
	for _, r := range regs {
		if ps := r.Def.LintServed(); len(ps) != 0 {
			t.Errorf("%s: served lint problems: %v", r.Def.Name(), ps)
		}
	}
}
