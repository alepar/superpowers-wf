package tinycalc_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/oracle"
	"github.com/alepar/superpowers-wf/go/evals/tinycalc"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// The configuration smoke: every entry run to its end on the scripted tinycalc
// oracle under each harness, with the models the engine issued checked per
// entry. The generic-harness refusal is the CLI's and is tested in cmd/super.

// The harness rows the engine ships (docs/proposals/go-api/wf/harness_defaults.go).
var harnessRows = map[string]map[wf.Tier]string{
	"claude": {wf.TierLight: "haiku", wf.TierStandard: "sonnet", wf.TierStrong: "opus", wf.TierTop: "fable"},
	"codex":  {wf.TierLight: "gpt-6-luna", wf.TierStandard: "gpt-6.2-sol", wf.TierStrong: "gpt-6.2-astra", wf.TierTop: "gpt-6.2-astra"},
}

var claudeNames = regexp.MustCompile(`(?i)sonnet|opus|haiku|fable`)

// entryRuns drives each of the four entries on harness (with modelMap) and
// returns the runs by entry name. superauto is a run of its own; the other
// three chain in one fixture repo as TestOfflineEntries does.
func entryRuns(t *testing.T, harness string, modelMap map[string]string) map[string]evalRun {
	t.Helper()
	return entryRunsIn(t, t.TempDir(), harness, modelMap)
}

// entryRunsIn is entryRuns with its two fixture repos under root.
func entryRunsIn(t *testing.T, base, harness string, modelMap map[string]string) map[string]evalRun {
	t.Helper()
	root := skillsRoot(t)
	table := oracle.TinyCalc(tinycalc.Expectation)
	runs := map[string]evalRun{}

	adir := fixtureRepoIn(t, filepath.Join(base, "auto"))
	auto := driveDefOn(t, table, adir, filepath.Join(adir, ".workflow"), superauto.Definition(), root, map[string]string{
		"slug": "tinycalc", "goal": tinycalc.Idea(), "runTag": "t1", "tools": "subagents",
		"skillVersion": "6.8", "pluginRepo": "offline/none", "pluginRef": "main", "repo": ".", "base": "main",
		"sweepCommand": "go test ./...", "test-command": "go test ./...",
	}, harness, modelMap)
	if auto.err != nil {
		logTail(t, auto.stateDir, auto.run)
		t.Fatalf("driving superauto on %s: %v", harness, auto.err)
	}
	runs[superauto.EntrySuperAuto] = auto

	dir := fixtureRepoIn(t, filepath.Join(base, "entries"))
	state := func(entry string) string { return filepath.Join(dir, ".workflow", entry) }
	design := driveDefOn(t, table, dir, state(superauto.EntrySuperDesign), superauto.SuperDesign(), root,
		entryParams("goal", tinycalc.Idea()), harness, modelMap)
	ended(t, design, "Ready")
	var dr superauto.DesignResult
	settled(t, design, "Design", &dr)
	runs[superauto.EntrySuperDesign] = design

	code := driveDefOn(t, table, dir, state(superauto.EntrySuperCode), superauto.SuperCode(), root,
		entryParams("epic", dr.EpicID, "goal", "Execute epic "+dr.EpicID, superauto.SuiteParam, "go test ./..."), harness, modelMap)
	ended(t, code, "Drained")
	runs[superauto.EntrySuperCode] = code

	target := codeOnlyRange(t, dir, "super-auto/tinycalc")
	roast := driveDefOn(t, table, dir, state(superauto.EntrySuperRoast), superauto.SuperRoast(), root,
		entryParams("slug", "tinycalc-roast", "mode", "pr", "target", target), harness, modelMap)
	ended(t, roast, "Converged", "NotConverged")
	runs[superauto.EntrySuperRoast] = roast
	return runs
}

var (
	claudeOnce sync.Once
	claudeRuns map[string]evalRun
)

// claudeEntryRuns are entryRuns on claude with no model map, made once per
// test binary under the shared root: the default super-auto run (runEval's)
// and the design, code and roast entries chained in one fixture repo
// (TestOfflineEntries'). Tests only read them.
func claudeEntryRuns(t *testing.T) map[string]evalRun {
	t.Helper()
	claudeOnce.Do(func() {
		base, err := os.MkdirTemp(sharedRoot, "claude-entries-")
		if err != nil {
			t.Fatal(err)
		}
		claudeRuns = entryRunsIn(t, base, "claude", nil)
	})
	if claudeRuns == nil {
		t.Fatal("the shared claude entry runs did not complete")
	}
	return claudeRuns
}

// sharedRun is the default offline super-auto run, shared: runEval with the
// tinycalc table, the stub skills root and claude.
func sharedRun(t *testing.T) evalRun {
	t.Helper()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	return claudeEntryRuns(t)[superauto.EntrySuperAuto]
}

// checkIssuedModels requires run_started to journal models, every issued
// instruction that names a tier to carry exactly models[tier] as its
// dispatch.model, and at least one such instruction. It returns the issued
// instruction records, whole.
func checkIssuedModels(t *testing.T, entry string, r evalRun, models map[string]string) []string {
	t.Helper()
	recs, err := verify.ReadJournal(r.stateDir, r.run)
	if err != nil {
		t.Fatal(err)
	}
	var issued []string
	tiered := 0
	for _, rec := range recs {
		switch rec.Kind {
		case wf.JournalRunStarted:
			var d wf.RunStartedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			for tier, m := range d.Models {
				if models[tier] != m {
					t.Errorf("%s: run_started Models[%s] = %q, want %q", entry, tier, m, models[tier])
				}
			}
			if len(d.Models) == 0 {
				t.Errorf("%s: run_started journaled no Models", entry)
			}
		case wf.JournalInstructionIssued:
			var d wf.InstructionIssuedData
			if err := json.Unmarshal(rec.Data, &d); err != nil {
				t.Fatal(err)
			}
			issued = append(issued, string(rec.Data))
			if d.Dispatch.Tier == "" {
				continue
			}
			tiered++
			if want := models[string(d.Dispatch.Tier)]; d.Dispatch.Model != want {
				t.Errorf("%s: %s (tier %s) issued dispatch.model %q, want %q", entry, rec.State, d.Dispatch.Tier, d.Dispatch.Model, want)
			}
		}
	}
	if tiered == 0 {
		t.Errorf("%s: no issued instruction carried a tier; the check matched nothing", entry)
	}
	return issued
}

func rowModels(harness string) map[string]string {
	out := map[string]string{}
	for tier, m := range harnessRows[harness] {
		out[string(tier)] = m
	}
	return out
}

func TestHarnessConfigurationPerEntry(t *testing.T) {
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	t.Parallel()
	for _, harness := range []string{"claude", "codex"} {
		t.Run(harness, func(t *testing.T) {
			t.Parallel()
			models := rowModels(harness)
			runs := map[string]evalRun{}
			if harness == "claude" {
				runs = claudeEntryRuns(t)
			} else {
				runs = entryRuns(t, harness, nil)
			}
			for _, entry := range []string{superauto.EntrySuperAuto, superauto.EntrySuperDesign, superauto.EntrySuperCode, superauto.EntrySuperRoast} {
				issued := checkIssuedModels(t, entry, runs[entry], models)
				checkReviewUnitsFresh(t, entry, runs[entry])
				if harness != "codex" {
					continue
				}
				for i, rec := range issued {
					if m := claudeNames.FindString(rec); m != "" {
						t.Errorf("%s: codex instruction %d names %q: %s", entry, i, m, snippet(rec, m))
					}
				}
			}
			if harness != "codex" {
				return
			}
			// The superroast round renders assemble-args with the run's models
			// only: the journaled argv names GPT ids and no Claude model. (The
			// stub skills root's script ignores the flag, so the argv is the
			// rendered artifact here.)
			recs, err := verify.ReadJournal(runs[superauto.EntrySuperRoast].stateDir, runs[superauto.EntrySuperRoast].run)
			if err != nil {
				t.Fatal(err)
			}
			seen := 0
			for _, rec := range recs {
				d := string(rec.Data)
				if !strings.Contains(d, "assemble-args") || !strings.Contains(d, "--resolved-models") {
					continue
				}
				seen++
				if m := claudeNames.FindString(d); m != "" {
					t.Errorf("seq %d %s: assemble-args names %q: %s", rec.Seq, rec.Kind, m, snippet(d, m))
				}
				if !strings.Contains(d, "gpt-6") {
					t.Errorf("seq %d %s: assemble-args names no GPT model id: %s", rec.Seq, rec.Kind, d)
				}
			}
			if seen == 0 {
				t.Fatal("no journal record carries the assemble-args argv with --resolved-models")
			}
		})
	}
}

// A generic harness has no row: a --model-map naming every tier is the only way
// to run, and every dispatch.model then comes from the map.
func TestGenericHarnessWithFullModelMap(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("long scenario; the pin gate runs it without -short")
	}
	mm := map[string]string{"light": "m-light", "standard": "m-standard", "strong": "m-strong", "top": "m-top"}
	runs := entryRuns(t, "generic", mm)
	for entry, r := range runs {
		issued := checkIssuedModels(t, entry, r, mm)
		for i, rec := range issued {
			if m := claudeNames.FindString(rec); m != "" {
				t.Errorf("%s: generic instruction %d names %q: %s", entry, i, m, snippet(rec, m))
			}
		}
	}
}

func snippet(s, at string) string {
	i := strings.Index(strings.ToLower(s), strings.ToLower(at))
	return s[max(0, i-60):min(len(s), i+60)]
}

// checkReviewUnitsFresh requires the scripted run to flag no review-class unit
// in review provenance: the oracle claims every unit with context fresh, as the
// issued started template tells a coordinator to. Entries that run a review
// (super-code and the roast) must also have settled at least one, or the check
// would pass on a status that lists nothing.
func checkReviewUnitsFresh(t *testing.T, entry string, r evalRun) {
	t.Helper()
	raw, err := json.Marshal(r.status)
	if err != nil {
		t.Fatal(err)
	}
	gaps, err := superauto.ReviewContextGaps(raw)
	if err != nil {
		t.Fatalf("%s: %v", entry, err)
	}
	if len(gaps) != 0 {
		t.Errorf("%s: review-class units not confirmed fresh: %q", entry, gaps)
	}
	if entry == superauto.EntrySuperDesign {
		return
	}
	reviews := 0
	for _, u := range r.status.Units {
		if strings.HasSuffix(u.Class, "/Review") || strings.HasSuffix(u.Class, "/FinalRev") || strings.HasSuffix(u.Class, "/RoastSeatJudge") || strings.HasSuffix(u.Class, "/RoastScoutRun") {
			reviews++
			if u.Context != "fresh" {
				t.Errorf("%s: %s context %q", entry, u.Name, u.Context)
			}
		}
	}
	if reviews == 0 {
		t.Errorf("%s: no review-class unit in the final status; the freshness check measured nothing", entry)
	}
}
