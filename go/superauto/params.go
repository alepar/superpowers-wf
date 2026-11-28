package superauto

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// The run params of the entries and their defaults: `./super run` computes
// every param it can, so a caller passes only what the binary cannot know.
//
// Owns: the param table of each entry (required, fixed default or derived) and
// the default options; skillVersion and pluginRef come from the
// effective definition asset root, not from constants.
// Does not: read the world beyond the workspace's current branch, or derive
// the suite command (a project's test command is the caller's to state).
// Extend by: a new param is a ParamSpec in the entry's table.

// Defaults of the plugin params: the Superpowers fork the skills belong to.
// The skill version and its release ref are derived from the skills root's
// checkout (BuildCheckout).
const (
	DefaultPluginRepo = "alepar/superpowers-wf"
	DefaultTools      = "subagents"
)

// slugMax bounds a derived slug; a longer one is cut at a word boundary.
const slugMax = 40

// Slug is the kebab-case of s: lowercase ASCII letters and digits, every other
// run of characters one hyphen, at most slugMax long. An s with no letter or
// digit gives "run".
func Slug(s string) string {
	var b strings.Builder
	dash := false
	for _, r := range strings.ToLower(s) {
		if r >= 'a' && r <= 'z' || r >= '0' && r <= '9' {
			if dash && b.Len() > 0 {
				b.WriteByte('-')
			}
			b.WriteRune(r)
			dash = false
			continue
		}
		dash = true
	}
	out := b.String()
	if len(out) > slugMax {
		out = out[:slugMax]
		if i := strings.LastIndexByte(out, '-'); i > 0 {
			out = out[:i]
		}
	}
	if out == "" {
		return "run"
	}
	return out
}

// RunTagFormat is the UTC timestamp of a derived runTag.
const RunTagFormat = "20060102T150405"

// currentBranch is the branch checked out in dir.
func currentBranch(dir string) (string, error) {
	out, err := exec.Command("git", "-C", dir, "symbolic-ref", "--short", "-q", "HEAD").Output()
	b := strings.TrimSpace(string(out))
	if err != nil || b == "" {
		return "", fmt.Errorf("%s has no current branch (detached HEAD or not a git repo)", dir)
	}
	return b, nil
}

func deriveFrom(param string) func(wf.RunContext) (string, error) {
	return func(rc wf.RunContext) (string, error) { return Slug(rc.Params[param]), nil }
}

func deriveRunTag(rc wf.RunContext) (string, error) {
	return rc.Params["slug"] + "-" + rc.Now.Format(RunTagFormat), nil
}

func deriveBase(rc wf.RunContext) (string, error) { return currentBranch(rc.Workspace) }

// measurementExecutableParam is persisted at run start, outside the definition
// hash and slug run key: a typed path to the running super binary, which
// the finish smoke runs (the status snapshots are the engine's own
// wf.StatusSnapshot effect now, F4). Direct engine embeddings supply it
// explicitly. Keep that executable available for the lifetime of the run,
// including resume. Owned paths are stored relative and resolve in the current
// workspace/run; external drivers retain their pinned location.
const measurementExecutableParam = "measurementExecutable"

const measurementExecutable = "{measurementExecutable}" // "{" + measurementExecutableParam + "}"

func deriveMeasurementExecutable(wf.RunContext) (string, error) {
	executable, err := os.Executable()
	if err != nil {
		return "", fmt.Errorf("locating the running executable: %w", err)
	}
	if !filepath.IsAbs(executable) {
		return "", fmt.Errorf("running executable is not absolute: %q", executable)
	}
	return executable, nil
}

func measurementExecutableSpec() wf.ParamSpec {
	return wf.ParamSpec{Name: measurementExecutableParam, Value: "<executable path>", Source: "the running executable", Derive: deriveMeasurementExecutable}
}

// commonParams are the entry's own params (which the slug may derive from), then the derived
// rest. slugFrom names the param the slug is derived from.
func commonParams(slugFrom string, own []wf.ParamSpec, base func(wf.RunContext) (string, error)) []wf.ParamSpec {
	ps := append([]wf.ParamSpec{}, own...)
	ps = append(ps,
		wf.ParamSpec{Name: "slug", Value: "<slug>", Source: "kebab-case of " + slugFrom + ", at most 40 chars", Derive: deriveFrom(slugFrom)},
		wf.ParamSpec{Name: "runTag", Value: "<slug>-<yyyymmddThhmmss>", Source: "slug and the UTC start time", Derive: deriveRunTag},
		wf.ParamSpec{Name: "repo", Value: ".", Source: "the workspace"},
		wf.ParamSpec{Name: "base", Value: "<branch>", Source: "the current branch of --workspace", Derive: base},
		wf.ParamSpec{Name: "tools", Value: DefaultTools, Source: "ordinary subagents (the Workflow tool needs the user's opt-in)"},
	)
	ps = append(ps, coordinatorParams()...)
	return append(ps, envFactParams()...)
}

// deriveSkillVersion is the plugin.json version of the checkout holding the
// effective asset root, selected by the definition or --assets.
func deriveSkillVersion(rc wf.RunContext) (string, error) {
	return checkoutVersion(rc.Assets)
}

func derivePluginRef(rc wf.RunContext) (string, error) { return "v" + rc.Params["skillVersion"], nil }

var (
	goalParam  = wf.ParamSpec{Name: "goal", Required: true, Value: "<text>", Source: "the idea; @<path> reads it from a file in the workspace", File: true}
	suiteParam = wf.ParamSpec{Name: SuiteParam, Required: true, Value: "<cmd>", Source: "the project's test command; never derived"}
	// buildParam is optional: unset, the integration branch is not built after a
	// merge, and the report's Gates row says so.
	buildParam = wf.ParamSpec{Name: BuildParam, Value: "", Source: "recommended: a command (for example `go build ./...`) that must pass on the integration branch after every merge; a red build resets the merge and takes one rebase. Unset, the build is not checked"}
)

// DefaultOptions are the options of a run started without --options:
// unattended, both roasts on.
func DefaultOptions() Options { return Options{Autonomous: true} }

// Registrations are the entries of the ./super binary, superauto first (the
// entry `run` starts when none is named).
func Registrations() []wf.Registration {
	bc, ok := Build()
	return paramsWith(bc, ok)
}

// paramsWith is Registrations for the given build checkout.
func paramsWith(bc BuildCheckout, ok bool) []wf.Registration {
	if !ok {
		bc = BuildCheckout{}
	}
	auto := append(commonParams("goal", []wf.ParamSpec{goalParam, suiteParam, buildParam, measurementExecutableSpec()}, deriveBase),
		wf.ParamSpec{Name: "skillVersion", Value: "<version>", Source: "plugin.json of the effective asset root's checkout", Derive: deriveSkillVersion},
		wf.ParamSpec{Name: "pluginRepo", Value: DefaultPluginRepo, Source: "the Superpowers fork the skill version is checked against"},
		wf.ParamSpec{Name: "pluginRef", Value: "v<version>", Source: "the release tag of that version", Derive: derivePluginRef},
	)
	auto = append(auto, leafSizeParamSpecs()...)
	auto = append(auto, depthParamSpec, judgeCapParamSpec, designRoundsParamSpec)
	code := commonParams("epic", []wf.ParamSpec{
		{Name: "epic", Required: true, Value: "<id>", Source: "the beads epic to execute"},
		suiteParam, buildParam, measurementExecutableSpec(),
		{Name: "goal", Value: "<text>", Source: `"Execute epic <epic>", run.md's idea line`,
			Derive: func(rc wf.RunContext) (string, error) { return "Execute epic " + rc.Params["epic"], nil }},
		{Name: "skillVersion", Value: "<version>", Source: "plugin.json of the effective asset root's checkout", Derive: deriveSkillVersion},
		depthParamSpec, judgeCapParamSpec,
	}, deriveBase)
	design := commonParams("goal", []wf.ParamSpec{goalParam, measurementExecutableSpec()}, deriveBase)
	design = append(design, leafSizeParamSpecs()...)
	design = append(design, depthParamSpec, judgeCapParamSpec, designRoundsParamSpec)
	auto = append(auto, scopeParamSpecs()...)
	design = append(design, scopeParamSpecs()...)
	roast := commonParams("target", []wf.ParamSpec{
		{Name: "mode", Required: true, Value: "design|pr", Source: "what is roasted: a design doc or a change"},
		{Name: "target", Required: true, Value: "<doc>|<base>..<head>|<branch>", Source: "the doc path (design) or the range (pr; a branch is diffed against base)"},
		{Name: "profile", Value: "", Source: "optional environment profile for the report header and severity; unset, the reporter infers it"},
		judgeCapParamSpec,
	}, deriveRoastBase)
	opts := DefaultOptions()
	registrations := []wf.Registration{
		{Def: Definition(), Params: auto, DefaultOptions: opts, Preflight: []wf.PreflightCheck{leafSizePreflight(), depthPreflight(), judgeCapPreflight(), designRoundsPreflight(), WorkspaceTopLevelCheck(), GitWritableCheck(), WriteRootsCheck(), GitAuthorityCheck()}},
		{Def: SuperCode(), Params: code, DefaultOptions: opts, Preflight: []wf.PreflightCheck{depthPreflight(), judgeCapPreflight(), WorkspaceTopLevelCheck(), GitWritableCheck(), WriteRootsCheck(), GitAuthorityCheck()}},
		{Def: SuperDesign(), Params: design, DefaultOptions: opts, Preflight: []wf.PreflightCheck{leafSizePreflight(), depthPreflight(), judgeCapPreflight(), designRoundsPreflight(), WorkspaceTopLevelCheck(), GitWritableCheck(), WriteRootsCheck(), GitAuthorityCheck()}},
		{Def: SuperRoast(), Params: roast, DefaultOptions: opts, Preflight: []wf.PreflightCheck{judgeCapPreflight(), WorkspaceTopLevelCheck()}},
	}
	for i := range registrations {
		registrations[i].Def.Assets(bc.SkillsDir)
	}
	return registrations
}

// deriveRoastBase is the base of a roast: <base> of a pr target <base>..<head>
// or <base>...<head>, else the current branch.
func deriveRoastBase(rc wf.RunContext) (string, error) {
	if rc.Params["mode"] == string(ModePR) {
		if r, ranged, err := roastTarget(rc.Params["target"]); err != nil {
			return "", err
		} else if ranged {
			return r.Base.String(), nil
		}
	}
	return currentBranch(rc.Workspace)
}

// roastTarget reads a pr target: a range <base>..<head> or <base>...<head>
// (form.ParseRevRange; the roast reviews from the merge base either way), or
// one revision, the head. A target that has ".." and is not a range is
// refused, never split into a base and a malformed head (sw-tagk).
func roastTarget(t string) (r form.RevRange, ranged bool, err error) {
	if !strings.Contains(t, "..") {
		return form.RevRange{}, false, nil
	}
	r, err = form.ParseRevRange(t)
	if err != nil {
		return form.RevRange{}, true, fmt.Errorf("target %q: %w", t, err)
	}
	return r, true, nil
}

// scopeParamSpecs exposes person-owned budgets on entries that perform design.
func scopeParamSpecs() []wf.ParamSpec {
	return []wf.ParamSpec{
		{Name: "scope-epics", Value: "10", Source: "maximum epic count before asking a person for extension (an autonomous run freezes instead)"},
		{Name: "scope-depth", Value: "3", Source: "maximum nested epic depth before asking a person for extension (an autonomous run freezes instead)"},
		{Name: "scope-files", Value: "80", Source: "maximum declared file scopes before asking a person for extension (an autonomous run freezes instead)"},
	}
}
