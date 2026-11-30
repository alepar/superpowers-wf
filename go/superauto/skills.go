package superauto

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"sync"
	"unicode"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// SkillPrompt names a definition-owned prompt, resolved by the engine.
func SkillPrompt(rel string) string { return "{assets}/" + rel }

// buildAssets is resolved by the binary, never inherited from run parameters.
// A binary without its source checkout requires an explicit --assets root.
func buildAssets() string {
	checkout, _ := Build()
	return checkout.SkillsDir
}

// inWorktree is the absolute path of a product or spec file inside the run's
// integration worktree, as the prompts' path parameters want it. Run records
// are never in the worktree; they use inRecords.
func inWorktree(p string) string { return wf.PathTemplate("{integrationWorktree}/" + p) }

// inRecords is the absolute path of a run record under the run's records root
// ({records}, bound by the engine). Records-relative constants only: never a
// spec or a product path, which live in the worktree and use inWorktree.
func inRecords(p string) string { return wf.PathTemplate("{records}/" + p) }

func effectRecordPath(p string) wf.Text { return wf.PathText("{records}/" + p) }

// treeDumpPath is the task-tree dump the design and fix prompts read: the output of
// `bd list --label sp:<epic> --all --json --limit 0`, written by treeDumpEffect.
const treeDumpPath = "tree-dump.json"

// RoastArgsRef is the reference of one prompt inside a round's assembled args JSON.
func RoastArgsRef(pointer string) string { return inRecords(roastArgsPath) + "#" + pointer }

// Lane and seat names of the 6.8 super-roast prompt files. They are the keys
// under prompts.scouts and prompts.seats of the assembled args JSON;
// testdata/roast-lanes.txt is the checked-in list the table is tested against.
// "domain:<name>" lenses are not rows: they share the template at
// #/prompts/scoutDomainTemplate.
var (
	// PRLanes is every "## Lane: x" of scout-prompts-pr.md, regression included.
	PRLanes = []string{
		"regression", "correctness", "security", "premortem", "simplicity-design",
		"hot-path-perf", "concurrency-async", "text-formats", "data-migrations", "deploy-safety",
		"api-contract", "observability", "testing", "test-causality-lifecycle",
		"test-isolation-environment", "test-suite-cost", "dependency", "hygiene-docs",
	}
	// DesignLenses is every "## Lens: x" of scout-prompts-design.md, regression included;
	// assemble-args splits the heading "security / maintainer" into two lenses.
	DesignLenses = []string{
		"premortem", "completeness", "yagni", "failure-mode", "feasibility",
		"security", "maintainer", "regression",
	}
	// JudgeSeats is the three judge seats of judge-seat-prompts.md.
	JudgeSeats = []string{"reproduce", "refute", "ground"}
)

// ScoutPointer is the JSON pointer of a lane's or lens's prompt in the args JSON.
func ScoutPointer(lane string) string { return "/prompts/scouts/" + lane }

// SeatPointer is the JSON pointer of a judge seat's prompt in the args JSON.
func SeatPointer(seat string) string { return "/prompts/seats/" + seat }

// tokenRE matches one [..] token, allowing one nested [..] (the triage prompt's
// plan section names [plan file name] inside its own token).
var tokenRE = regexp.MustCompile(`\[(?:[^\[\]]|\[[^\[\]]*\])*\]`)

var nameRE = regexp.MustCompile(`(?s)^([A-Z][A-Z0-9_]*)(?: — .*)?$`)

// notParameters are upper-case tokens that are format text, not parameters.
var notParameters = map[string]bool{"SEV": true}

// ProseParams are the prompt parameters written in words, each as the leading
// words of its token: they are also the names their wf.Bound inputs use.
var ProseParams = []string{"bd-id", "blocker bead id", "FULL TEXT of", "The blocked task's", "The passage of the spec",
	"spec name", "for each child task", "chain of ## Goal sections", "specs of already-designed siblings",
	"Each earlier round's step-back file"}

// BracketParams lists the parameter tokens of text by name, deduplicated, in
// order of first appearance. A name is the upper-case word of [NAME] or
// [NAME — note], or the ProseParams entry a token starts with. A token directly
// followed by "(" is a markdown link and is skipped.
func BracketParams(text string) []string {
	var out []string
	for _, loc := range tokenRE.FindAllStringIndex(text, -1) {
		if strings.HasPrefix(text[loc[1]:], "(") {
			continue
		}
		if name := paramName(text[loc[0]+1 : loc[1]-1]); name != "" && !slices.Contains(out, name) {
			out = append(out, name)
		}
	}
	return out
}

// paramName is the parameter a token's inner text names, "" when it names none.
func paramName(inner string) string {
	if m := nameRE.FindStringSubmatch(inner); m != nil {
		if notParameters[m[1]] {
			return ""
		}
		return m[1]
	}
	for _, p := range ProseParams {
		rest, ok := strings.CutPrefix(inner, p)
		if !ok {
			continue
		}
		if r, _ := utf8.DecodeRuneInString(rest); rest == "" || (!unicode.IsLetter(r) && !unicode.IsDigit(r)) {
			return p
		}
	}
	return ""
}

// BuildCheckout is the fork checkout this binary was compiled from.
//
// Owns: locating it via runtime.Caller(0) (this file's directory, then
// ../../skills), validating it (it must hold super-code/scripts and
// super-design), and its asset root and plugin metadata.
// Does not: read run params. The engine owns explicit --assets overrides.
// Extend by: a new build-checkout-derived default is added here; callers never
// call runtime.Caller or read plugin.json themselves.
// Role: resolved once per process; immutable; safe from any goroutine. An
// absent or invalid checkout is a state (ok == false), not an error.
type BuildCheckout struct {
	Dir       string // the checkout root (holds .claude-plugin/plugin.json)
	SkillsDir string // Dir/skills
}

var buildCheckout = sync.OnceValues(func() (BuildCheckout, bool) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return BuildCheckout{}, false
	}
	return locateCheckout(file)
})

// Build is the checkout this binary was compiled from; ok is false when the
// binary was built with -trimpath or the source tree has moved or lacks skills.
func Build() (BuildCheckout, bool) { return buildCheckout() }

// locateCheckout is the checkout whose go/superauto/skills.go is file: file
// must be absolute and <root>/skills must hold super-code/scripts and super-design.
func locateCheckout(file string) (BuildCheckout, bool) {
	if !filepath.IsAbs(file) {
		return BuildCheckout{}, false
	}
	dir := filepath.Clean(filepath.Join(filepath.Dir(file), "..", ".."))
	skills := filepath.Join(dir, "skills")
	for _, rel := range []string{filepath.Join("super-code", "scripts"), "super-design"} {
		if fi, err := os.Stat(filepath.Join(skills, rel)); err != nil || !fi.IsDir() {
			return BuildCheckout{}, false
		}
	}
	return BuildCheckout{Dir: dir, SkillsDir: skills}, true
}

// checkoutVersion is the version of <skillsDir>/../.claude-plugin/plugin.json.
func checkoutVersion(skillsDir string) (string, error) {
	path := filepath.Join(skillsDir, "..", ".claude-plugin", "plugin.json")
	raw, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	var pj struct {
		Version string `json:"version"`
	}
	if err := json.Unmarshal(raw, &pj); err != nil {
		return "", fmt.Errorf("%s: %w", path, err)
	}
	if pj.Version == "" {
		return "", fmt.Errorf("%s has no version", path)
	}
	return pj.Version, nil
}

// tierBindings are the run-journaled {harness} and {resolvedModels} values
// (spec 13.4) every model-naming prompt binds, so the prompt file can render
// the harness's concrete model for a tier. They are builtins of the engine's
// scope, not params.
func tierBindings() []wf.Input {
	return []wf.Input{wf.Bound("harness", "{harness}"), wf.Bound("resolvedModels", "{resolvedModels}")}
}

// tieredPromptFile is wf.PromptFile for a prompt file that names a model: it
// binds {harness} and {resolvedModels} after the given inputs.
func tieredPromptFile(state, path string, inputs ...wf.Input) wf.Prompt {
	return wf.PromptFile(path, withScratch(state, inputs)...)
}

// tieredPromptFor is tieredPromptFile for a wf.PromptFor prompt chosen per item.
func tieredPromptFor[I any](state string, sel func(item I) string, candidates []string, inputs ...wf.Input) wf.Prompt {
	return wf.PromptFor(sel, candidates, withScratch(state, inputs)...)
}

// tieredPromptTemplate is tieredPromptFile for a typed .tmpl.md prompt
// (wf.PromptTemplate): the state's scratch dir is the SCRATCH path that
// scratch.tmpl.md renders where the template includes it.
func tieredPromptTemplate(state, path string, inputs ...wf.Input) wf.Prompt {
	return wf.PromptTemplate(path, withTypedScratch(state, inputs)...)
}

// tieredPromptTemplateFor is tieredPromptFor for a typed multi-section .tmpl.md
// prompt (wf.PromptTemplateFor).
func tieredPromptTemplateFor[I any](state string, sel func(item I) string, path string, sections []string, inputs ...wf.Input) wf.Prompt {
	return wf.PromptTemplateFor(sel, path, sections, withTypedScratch(state, inputs)...)
}

// tieredPromptText is tieredPromptFile for an inline wf.PromptText prompt.
func tieredPromptText(state, template string, inputs ...wf.Input) wf.Prompt {
	return wf.PromptText(template, withScratch(state, inputs)...)
}

// stateOf is the qualified state name "<def>-<State>" the scratch dir is named by.
func stateOf(d *wf.Def, state string) string { return d.Name() + "-" + state }

// taskState is stateOf for a state of the task child, whose scratch dir is per task.
func taskState(d *wf.Def, state string) string { return stateOf(d, state) + "-{id}" }

// scratchInstruction is the SCRATCH text every agent prompt carries; %s is the
// state's own dir.
const scratchInstruction = "Use `{records}/scratch/%s/` for temporary files. " +
	"When the dispatch grants writes in the assigned worktree, you may edit or delete files there as the task requires. " +
	"Write required artifacts at their assigned paths. Protect engine state and coordinator files. Stay within your granted write scope."

// withScratch appends the {harness} and {resolvedModels} bindings and the
// SCRATCH binding of the qualified state (with its "-{id}" suffix inside the
// task child) to inputs. The rules for the run are not bound here: the
// engine writes wf.RulesForAnyAgent ahead of every agent prompt it issues,
// and the templates, also handed out raw, name no token for them.
func withScratch(state string, inputs []wf.Input) []wf.Input {
	out := append(slices.Clone(inputs), tierBindings()...)
	return append(out, wf.Bound("SCRATCH", fmt.Sprintf(scratchInstruction, state)))
}

// withTypedScratch is withScratch for a typed template: SCRATCH is the
// scratch dir alone, a path. The instruction around it is scratch.tmpl.md,
// scratchInstruction's twin.
func withTypedScratch(state string, inputs []wf.Input) []wf.Input {
	return append(slices.Clone(inputs), wf.BoundPath("SCRATCH", "{records}/scratch/"+state))
}
