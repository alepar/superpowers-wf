package superauto

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// servedSources are the non-test Go sources of every package the client binary
// serves definitions from: go/superauto and go/cmd/super (which registers them).
func servedSources(t *testing.T) map[string]string {
	t.Helper()
	out := map[string]string{}
	for _, dir := range []string{".", filepath.Join("..", "cmd", "super")} {
		files, err := filepath.Glob(filepath.Join(dir, "*.go"))
		if err != nil {
			t.Fatal(err)
		}
		for _, f := range files {
			if strings.HasSuffix(f, "_test.go") {
				continue
			}
			b, err := os.ReadFile(f)
			if err != nil {
				t.Fatal(err)
			}
			out[f] = string(b)
		}
	}
	return out
}

// TestModelSitesMapToTiers: the former wf.Model sites map haiku->light,
// sonnet->standard, opus->strong, fable->top (3, 10, 26, 2; the roast format-repair
// site is gone; graph gate, tracker repairs and scope reason are new), and none is left.
func TestModelSitesMapToTiers(t *testing.T) {
	counts := map[string]int{}
	tierRE := regexp.MustCompile(`wf\.ModelTier\(wf\.(Tier[A-Za-z]+)\)`)
	for f, src := range servedSources(t) {
		if strings.Contains(src, "wf.Model(") {
			t.Errorf("%s still calls wf.Model(", f)
		}
		for _, m := range tierRE.FindAllStringSubmatch(src, -1) {
			counts[m[1]]++
		}
	}
	want := map[string]int{"TierLight": 3, "TierStandard": 10, "TierStrong": 26, "TierTop": 2}
	total := 0
	for k, n := range counts {
		total += n
		if want[k] != n {
			t.Errorf("%s sites = %d, want %d", k, n, want[k])
		}
	}
	if total != 41 {
		t.Errorf("tiered sites = %d, want 41", total)
	}
	for k := range want {
		if counts[k] == 0 {
			t.Errorf("no %s site", k)
		}
	}
}

// TestModelNamingPromptsBindHarnessAndResolvedModels: every served agent state
// whose prompt file names a model binds {harness} and {resolvedModels}, and no
// served dispatch hint names a literal model.
func TestModelNamingPromptsBindHarnessAndResolvedModels(t *testing.T) {
	naming := map[string]bool{}
	for _, f := range []string{"super-code/sweep", "super-auto/scope-filter", "super-code/rebase", "super-design/step-back",
		"super-design/amend", "super-design/key-abstractions", "super-auto/report", "super-code/final-review",
		"super-design/decompose", "super-roast/format-repair", "super-roast/hand-assemble", "super-design/graph-pass",
		"super-design/coverage-reviewer", "super-code/triage", "super-code/implementer", "super-code/task-reviewer"} {
		naming[SkillPrompt(f+"-prompt.md")] = true
	}
	bound := 0
	var walk func(v wf.DefView)
	walk = func(v wf.DefView) {
		for _, s := range v.States {
			if strings.Contains(s.Dispatch, "model=") {
				t.Errorf("%s dispatches a literal model: %s", s.Path, s.Dispatch)
			}
			dynamic := len(s.PromptCandidates) > 0 || strings.HasPrefix(s.Prompt, "{roastArgs")
			named := naming[s.Prompt] || dynamic
			if !named {
				continue
			}
			joined := strings.Join(s.Inputs, "\n")
			if !strings.Contains(joined, "{harness}") || !strings.Contains(joined, "{resolvedModels}") {
				t.Errorf("%s (%s) does not bind {harness} and {resolvedModels}; inputs: %v", s.Path, s.Prompt, s.Inputs)
				continue
			}
			bound++
		}
		for _, c := range v.Children {
			walk(c)
		}
	}
	for _, r := range Registrations() {
		walk(wf.Inspect(r.Def))
	}
	t.Logf("bound states: %d", bound)
	if bound == 0 {
		t.Fatal("no model-naming prompt state found; the test matched nothing")
	}
}

// TestReachedPromptsNameNoLiteralClaudeModel: the whole-file prompts the Go path
// hands to agents name a tier and the bound {harness}/{resolvedModels}, never a
// Claude model, so a codex run's prompt names only what the run resolved.
func TestReachedPromptsNameNoLiteralClaudeModel(t *testing.T) {
	claude := regexp.MustCompile(`(?i)\b(opus|sonnet|haiku|fable)\b`)
	for _, f := range []string{"super-code/sweep", "super-auto/scope-filter", "super-code/rebase", "super-design/step-back",
		"super-design/amend", "super-design/key-abstractions", "super-code/final-review", "super-roast/format-repair",
		"super-roast/hand-assemble", "super-design/graph-pass", "super-design/coverage-reviewer", "super-code/triage",
		"super-roast/dedupe", "upstream-feedback/analyst"} {
		b, err := os.ReadFile(filepath.Join("..", "..", "skills", f+"-prompt.md"))
		if err != nil {
			t.Fatal(err)
		}
		if m := claude.FindString(string(b)); m != "" {
			t.Errorf("%s names the Claude model %q", f, m)
		}
	}
}
