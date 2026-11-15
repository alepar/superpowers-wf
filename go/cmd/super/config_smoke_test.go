package main

import (
	"bytes"
	"encoding/json"
	"os"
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
	dir := gitRepo(t, false)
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

// A generic harness has no model row. Model tiers are hints: run starts the
// run anyway, journaling a degraded tiers record that names --model-map, and
// its children run on the session's model. A map covering every tier is
// journaled as the run's Models and leaves no tiers record.
func TestGenericHarnessRunsWithoutModelMap(t *testing.T) {
	evalenv.Isolate(t)
	full := "light=m-light,standard=m-standard,strong=m-strong,top=m-top"
	journal := func(t *testing.T, state string) []wf.JournalRecord {
		t.Helper()
		run, err := os.ReadFile(filepath.Join(state, "run-id"))
		if err != nil {
			t.Fatal(err)
		}
		recs, err := verify.ReadJournal(state, wf.RunID(strings.TrimSpace(string(run))))
		if err != nil {
			t.Fatal(err)
		}
		return recs
	}
	tiersNotes := func(t *testing.T, recs []wf.JournalRecord) []wf.DegradedData {
		t.Helper()
		var out []wf.DegradedData
		for _, rec := range recs {
			var d wf.DegradedData
			if rec.Kind == wf.JournalDegraded && json.Unmarshal(rec.Data, &d) == nil && d.Kind == wf.DegradedTiers {
				out = append(out, d)
			}
		}
		return out
	}
	for entry := range entryRunParams {
		t.Run(entry, func(t *testing.T) {
			code, stderr, state := runEntry(t, entry, "--harness", "generic")
			if code != 0 {
				t.Fatalf("generic without --model-map exited %d, want 0 (tiers are hints): %s", code, stderr)
			}
			if notes := tiersNotes(t, journal(t, state)); len(notes) != 1 || !strings.Contains(notes[0].Action, "--model-map") {
				t.Errorf("generic without --model-map journaled tiers records %+v, want one naming --model-map", notes)
			}

			code, stderr, state = runEntry(t, entry, "--harness", "generic", "--model-map", full)
			if code != 0 {
				t.Fatalf("generic with a full --model-map exited %d: %s", code, stderr)
			}
			recs := journal(t, state)
			if notes := tiersNotes(t, recs); len(notes) != 0 {
				t.Errorf("a full --model-map still journaled tiers records %+v", notes)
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
