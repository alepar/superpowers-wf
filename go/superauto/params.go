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

const (
	DefaultPluginRepo = "alepar/superpowers-wf"
	DefaultTools      = "subagents"
	BeadIDParam       = "bead-id"
	EpicParam         = "epic"
	NFRParam          = "nfr"
)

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

const RunTagFormat = "20060102T150405"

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

const measurementExecutableParam = "measurementExecutable"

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

func commonParams(slugFrom string, own []wf.ParamSpec, base func(wf.RunContext) (string, error)) []wf.ParamSpec {
	ps := append([]wf.ParamSpec{}, own...)
	ps = append(ps,
		wf.ParamSpec{Name: "slug", Value: "<slug>", Source: "kebab-case of " + slugFrom + ", at most 40 chars", Derive: deriveFrom(slugFrom)},
		wf.ParamSpec{Name: "runTag", Value: "<slug>-<yyyymmddThhmmss>", Source: "slug and the UTC start time", Derive: deriveRunTag},
		wf.ParamSpec{Name: "repo", Value: ".", Source: "the workspace"},
		wf.ParamSpec{Name: "base", Value: "<branch>", Source: "the current branch of --workspace", Derive: base},
		wf.ParamSpec{Name: "tools", Value: DefaultTools, Source: "ordinary subagents"},
	)
	ps = append(ps, coordinatorParams()...)
	return append(ps, envFactParams()...)
}

func deriveSkillVersion(rc wf.RunContext) (string, error) {
	return checkoutVersion(rc.Assets)
}

func derivePluginRef(rc wf.RunContext) (string, error) { return "v" + rc.Params["skillVersion"], nil }

var (
	goalParam   = wf.ParamSpec{Name: "goal", Required: true, Value: "<text>", Source: "the idea; @<path> reads it from a file in the workspace", File: true}
	suiteParam  = wf.ParamSpec{Name: SuiteParam, Required: true, Value: "<cmd>", Source: "the project's test command; never derived"}
	buildParam  = wf.ParamSpec{Name: BuildParam, Value: "", Source: "optional command (for example `go build ./...`) that must pass on the integration branch after every merge", Derive: func(rc wf.RunContext) (string, error) { return rc.Params[BuildParam], nil }}
	beadIDParam = wf.ParamSpec{Name: BeadIDParam, Value: "", Source: "optional external bead ID to mark at run edges"}
	epicOptSpec = wf.ParamSpec{Name: EpicParam, Value: "", Source: "optional external epic ID to mark at run edges"}
	nfrParam    = wf.ParamSpec{Name: NFRParam, Value: "", Source: "optional non-functional requirements; @<path> reads it from a file in the workspace", File: true}
)

func DefaultOptions() Options { return Options{Autonomous: true} }

func Registrations() []wf.Registration {
	bc, ok := Build()
	return paramsWith(bc, ok)
}

func paramsWith(bc BuildCheckout, ok bool) []wf.Registration {
	if !ok {
		bc = BuildCheckout{}
	}
	auto := append(commonParams("goal", []wf.ParamSpec{
		goalParam, suiteParam, buildParam, beadIDParam, epicOptSpec, nfrParam, measurementExecutableSpec(),
	}, deriveBase),
		wf.ParamSpec{Name: "skillVersion", Value: "<version>", Source: "plugin.json of the effective asset root's checkout", Derive: deriveSkillVersion},
		wf.ParamSpec{Name: "pluginRepo", Value: DefaultPluginRepo, Source: "the Superpowers fork the skill version is checked against"},
		wf.ParamSpec{Name: "pluginRef", Value: "v<version>", Source: "the release tag of that version", Derive: derivePluginRef},
		judgeCapParamSpec,
		parallelParamSpec,
		depthShorthandParamSpec,
		designRoastParamSpec,
		codeRoastParamSpec,
		productCritiqueParamSpec,
		specOracleParamSpec,
		designModeParamSpec,
		baselineSuiteParamSpec,
		minSeverityParamSpec,
	)
	auto = append(auto, researchParamSpecs()...)
	code := commonParams("epic", []wf.ParamSpec{
		{Name: EpicParam, Required: true, Value: "<id>", Source: "the external epic or task ID to execute"},
		beadIDParam, suiteParam, buildParam, nfrParam, measurementExecutableSpec(),
		{Name: "goal", Value: "<text>", Source: `"Execute epic <epic>"`,
			Derive: func(rc wf.RunContext) (string, error) { return "Execute epic " + rc.Params[EpicParam], nil }},
		wf.ParamSpec{Name: "skillVersion", Value: "<version>", Source: "plugin.json of the effective asset root's checkout", Derive: deriveSkillVersion},
		judgeCapParamSpec,
		parallelParamSpec,
		depthShorthandParamSpec,
		codeRoastParamSpec,
		productCritiqueParamSpec,
		specOracleParamSpec,
		baselineSuiteParamSpec,
		minSeverityParamSpec,
	}, deriveBase)
	design := commonParams("goal", []wf.ParamSpec{
		goalParam, beadIDParam, epicOptSpec, nfrParam, measurementExecutableSpec(),
		wf.ParamSpec{Name: "skillVersion", Value: "<version>", Source: "plugin.json of the effective asset root's checkout", Derive: deriveSkillVersion},
		judgeCapParamSpec,
		depthShorthandParamSpec,
		designRoastParamSpec,
		designModeParamSpec,
		minSeverityParamSpec,
	}, deriveBase)
	design = append(design, researchParamSpecs()...)
	roast := commonParams("target", []wf.ParamSpec{
		{Name: "mode", Required: true, Value: "design|pr", Source: "what is roasted: a design doc or a change"},
		{Name: "target", Required: true, Value: "<doc>|<base>..<head>|<branch>", Source: "the doc path (design) or the range (pr)"},
		{Name: "worktree", Value: ".", Source: "optional worktree path relative to the workspace"},
		{Name: "profile", Value: "", Source: "optional environment profile for the report header and severity"},
		nfrParam,
		judgeCapParamSpec,
		depthParamSpec,
		minSeverityParamSpec,
	}, deriveRoastBase)
	opts := DefaultOptions()
	registrations := []wf.Registration{
		{Def: Definition(), Params: auto, DefaultOptions: opts, Preflight: []wf.PreflightCheck{judgeCapPreflight(), parallelPreflight(), depthPreflight(), designRoastPreflight(), codeRoastPreflight(), productCritiquePreflight(), specOraclePreflight(), designModePreflight(), baselineSuitePreflight(), researchPreflight(), minSeverityPreflight(), WorkspaceTopLevelCheck(), GitWritableCheck(), WriteRootsCheck(), GitAuthorityCheck()}},
		{Def: SuperCode(), Params: code, DefaultOptions: opts, Preflight: []wf.PreflightCheck{judgeCapPreflight(), parallelPreflight(), depthPreflight(), codeRoastPreflight(), productCritiquePreflight(), specOraclePreflight(), baselineSuitePreflight(), minSeverityPreflight(), WorkspaceTopLevelCheck(), GitWritableCheck(), WriteRootsCheck(), GitAuthorityCheck()}},
		{Def: SuperDesign(), Params: design, DefaultOptions: opts, Preflight: []wf.PreflightCheck{judgeCapPreflight(), depthPreflight(), designRoastPreflight(), designModePreflight(), researchPreflight(), minSeverityPreflight(), WorkspaceTopLevelCheck(), GitWritableCheck(), WriteRootsCheck(), GitAuthorityCheck()}},
		{Def: SuperRoast(), Params: roast, DefaultOptions: opts, Preflight: []wf.PreflightCheck{judgeCapPreflight(), depthPreflight(), minSeverityPreflight(), WorkspaceTopLevelCheck()}},
	}
	for i := range registrations {
		registrations[i].Def.Assets(bc.SkillsDir)
	}
	return registrations
}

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
