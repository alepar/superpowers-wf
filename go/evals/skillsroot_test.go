// Package evals holds the contract test of the skills root the eval runs use.
//
// Owns: TestSkillsRootContract and the checkRoot walk that decides whether a
// skills root (the checked-in stub under testdata/skills, or the real 6.8
// co-located skills/ or its env override, see go/internal/testroot) honours what the superauto
// definitions rely on: one script per declared Script with its exit codes, and
// every prompt file and args-JSON pointer the definitions reference.
// Does not: fix a real root that does not conform (it lists the findings), or
// run the superauto definitions (evals/oracle does).
// Extend by: a new check is one function returning problem lines, called from
// checkRoot.
package evals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/evalenv"
	"github.com/alepar/superpowers-wf/go/internal/testroot"
	"github.com/alepar/superpowers-wf/go/superauto"
)

// buildSkillsDir is the build checkout's skills dir, "" when there is none.
func buildSkillsDir() string {
	bc, ok := superauto.Build()
	if !ok {
		return ""
	}
	return bc.SkillsDir
}

var (
	stubRoot       = absPath(filepath.Join("testdata", "skills"))
	rootToken      = "{assets}"
	skillPathRE    = regexp.MustCompile(regexp.QuoteMeta(rootToken) + `/[A-Za-z0-9_./-]+`)
	jsonPromptRE   = regexp.MustCompile(`^[^\s{}]*(\{[A-Za-z][A-Za-z0-9_-]*\}[^\s{}]*)*\.json#/\S*$`)
	placeholderRE  = regexp.MustCompile(`\{\{\s*([A-Za-z][A-Za-z0-9_.-]*)\s*\}\}`)
	exitLineRE     = regexp.MustCompile(`(?i)exit`)
	scriptRunLimit = 30 * time.Second
)

// absPath makes p absolute: scripts run with a different working directory.
func absPath(p string) string {
	a, err := filepath.Abs(p)
	if err != nil {
		panic(err)
	}
	return a
}

// scriptPath is the file a contract's argv names under root.
func scriptPath(root string, c superauto.ScriptContract) string {
	return strings.ReplaceAll(c.Argv[1], rootToken, root)
}

func label(c superauto.ScriptContract) string {
	if c.Mode == "" {
		return c.Name
	}
	return c.Name + " " + c.Mode
}

// cleanEnv is the environment of a script run: evalenv's scrubbed and pinned
// environment rooted at dir, no inherited STUB_EXIT_*, TMPDIR under dir.
func cleanEnv(dir string, extra ...string) []string {
	_ = os.MkdirAll(filepath.Join(dir, "home"), 0o755)
	var env []string
	for _, kv := range evalenv.Build(os.Environ(), dir) {
		if strings.HasPrefix(kv, "STUB_EXIT_") || strings.HasPrefix(kv, "TMPDIR=") {
			continue
		}
		env = append(env, kv)
	}
	return append(env, append([]string{"TMPDIR=" + dir}, extra...)...)
}

// runScript runs bash path args in dir and returns stdout, stderr and the exit
// code (-1 when it did not run to an exit).
func runScript(dir string, env []string, path string, args ...string) (stdout, stderr string, code int) {
	ctx, cancel := context.WithTimeout(context.Background(), scriptRunLimit)
	defer cancel()
	cmd := exec.CommandContext(ctx, "bash", append([]string{path}, args...)...)
	cmd.Dir = dir
	cmd.Env = env
	var o, e strings.Builder
	cmd.Stdout, cmd.Stderr = &o, &e
	err := cmd.Run()
	var ee *exec.ExitError
	switch {
	case err == nil:
		return o.String(), e.String(), 0
	case errors.As(err, &ee):
		return o.String(), e.String(), ee.ExitCode()
	default:
		return o.String(), e.String() + err.Error(), -1
	}
}

// scriptFileProblems checks that every contract's script exists and parses.
func scriptFileProblems(t *testing.T, root string) []string {
	var out []string
	seen := map[string]bool{}
	for _, c := range superauto.ScriptContracts() {
		p := scriptPath(root, c)
		if seen[p] {
			continue
		}
		seen[p] = true
		if _, err := os.Stat(p); err != nil {
			out = append(out, fmt.Sprintf("script %s: missing (%s)", label(c), p))
			continue
		}
		cmd := exec.Command("bash", "-n", p)
		if b, err := cmd.CombinedOutput(); err != nil {
			out = append(out, fmt.Sprintf("script %s: bash -n fails: %s", label(c), strings.TrimSpace(string(b))))
		}
	}
	return out
}

// successCase is what a script needs for its success path: the arguments it
// rejects an empty command line without, and the files they name (created in the
// run directory with this content). The scripts read their inputs, so a missing
// file is exit 2 on the stub as on the real root.
type successCase struct {
	args  []string
	files map[string]string
}

const (
	roastReportFixture = "super-roast verdict: clean (0 nits)\nmode: design\n\n## Confirmed findings\n- none\n"
	// stepBackFixture and ledgerFixture satisfy both the stub and the real step-back-check.
	stepBackFixture = "decision: local\ntriggers: none\nsummary: independent findings\n"
)

// successCases is keyed by the script's label (name and mode).
var successCases = map[string]successCase{
	"assemble-args":       {args: []string{"--mode", "pr", "--inputs", "x"}},
	"report-status":       {args: []string{"run.md"}, files: map[string]string{"run.md": ""}},
	"step-back-check":     {args: []string{"--step-back", "sb.md"}, files: map[string]string{"sb.md": stepBackFixture}},
	"amend-check":         {args: []string{"--loop", "design", "--amend", "amend.md", "--open", "open.tsv", "--specs", "spec.md"}, files: map[string]string{"amend.md": "", "open.tsv": "#\tamend open set\n", "spec.md": ""}},
	"amend-file-beads":    {args: []string{"--amend", "amend.md"}, files: map[string]string{"amend.md": ""}},
	"requirements-tally":  {args: []string{"canon.md", "review.md"}, files: map[string]string{"canon.md": "R1 an outcome\n", "review.md": "requirements:\nR1 \u2192 a1\n"}},
	"coverage-divergence": {args: []string{"prev.md", "this.md"}, files: map[string]string{"prev.md": "# no findings\n", "this.md": "# no findings\n"}},
	"report-verdict":      {args: []string{"report.md"}, files: map[string]string{"report.md": roastReportFixture}},
}

// materialize is the success path of c: the arguments after its mode flags, and
// the files they name created in dir.
func materialize(t testing.TB, dir string, c superauto.ScriptContract) []string {
	t.Helper()
	sc, ok := successCases[label(c)]
	if !ok {
		sc = successCases[c.Name]
		switch label(c) {
		case "scope-dispositions --project", "scope-dispositions --keys", "report-status --collect", "report-status --stalled":
			sc = successCases["report-status"]
			if c.Name == "scope-dispositions" {
				sc = successCase{args: []string{"run.md"}, files: map[string]string{"run.md": ""}}
			}
		case "report-verdict --keys":
			sc = successCases["report-verdict"]
		case "report-verdict --complete":
			sc = successCase{args: []string{"--source", "report.md", "report.md"}, files: successCases["report-verdict"].files}
		case "report-verdict --repair-check":
			sc = successCase{args: []string{"report.md", "repair.md"}, files: map[string]string{"report.md": roastReportFixture, "repair.md": roastReportFixture}}
		}
	}
	for name, content := range sc.files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return sc.args
}

// probeExits runs every contract of the stub root once per documented code with
// STUB_EXIT_<NAME> set and asserts the exit, then once with no env and asserts a
// clean exit 0. It returns the problems and the number of forced-exit probes.
func probeExits(t *testing.T, root string) (problems []string, probes int) {
	for _, c := range superauto.ScriptContracts() {
		p := scriptPath(root, c)
		if _, err := os.Stat(p); err != nil {
			continue // reported by scriptFileProblems
		}
		envName := "STUB_EXIT_" + strings.ToUpper(strings.ReplaceAll(c.Name, "-", "_"))
		for _, code := range c.Codes {
			probes++
			dir := t.TempDir()
			_, stderr, got := runScript(dir, cleanEnv(dir, envName+"="+strconv.Itoa(code)), p, c.Argv[2:]...)
			switch {
			case got != code:
				problems = append(problems, fmt.Sprintf("script %s: %s=%d exits %d, want %d", label(c), envName, code, got, code))
			case code != 0 && strings.TrimSpace(stderr) == "":
				problems = append(problems, fmt.Sprintf("script %s: forced exit %d printed nothing to stderr", label(c), code))
			}
		}
		dir := t.TempDir()
		if _, stderr, got := runScript(dir, cleanEnv(dir), p, append(slices.Clone(c.Argv[2:]), materialize(t, dir, c)...)...); got != 0 {
			problems = append(problems, fmt.Sprintf("script %s: success path exits %d, want 0 (stderr: %s)", label(c), got, strings.TrimSpace(stderr)))
		}
	}
	return problems, probes
}

// realExitProblems is the read-only check of a real root: its scripts have side
// effects, so it reads the script (and sibling implementation files such as
// name.mjs) instead of running it. Every documented code must appear on a line
// that mentions an exit, and every mode flag must appear.
func realExitProblems(root string) []string {
	var out []string
	for _, c := range superauto.ScriptContracts() {
		p := scriptPath(root, c)
		hay := readAll(p)
		if hay == "" {
			continue // reported by scriptFileProblems
		}
		sibs, _ := filepath.Glob(p + ".*")
		for _, s := range sibs {
			hay += "\n" + readAll(s)
		}
		if c.Mode != "" && !strings.Contains(hay, c.Mode) {
			out = append(out, fmt.Sprintf("script %s: mode %q does not appear in the script", label(c), c.Mode))
		}
		for _, code := range c.Codes {
			if !mentionsExit(hay, code) {
				out = append(out, fmt.Sprintf("script %s: documented exit %d appears nowhere (no line mentions exit with %d)", label(c), code, code))
			}
		}
	}
	return out
}

func readAll(p string) string {
	b, err := os.ReadFile(p)
	if err != nil {
		return ""
	}
	return string(b)
}

func mentionsExit(hay string, code int) bool {
	num := regexp.MustCompile(`\b` + strconv.Itoa(code) + `\b`)
	for _, line := range strings.Split(hay, "\n") {
		if exitLineRE.MatchString(line) && num.MatchString(line) {
			return true
		}
	}
	return false
}

// argsSet is the assembled args JSON of one mode and round.
type argsSet struct {
	mode string
	doc  any
}

// assembleArgs runs assemble-args (pure, so it also runs against a real root)
// in a temp dir for design and pr mode, rounds 1 and 2. It returns nil sets and
// no problems, with a log line, when the real script's node is missing.
func assembleArgs(t *testing.T, root string) (sets []argsSet, problems []string) {
	var asm superauto.ScriptContract
	for _, c := range superauto.ScriptContracts() {
		if c.Name == "assemble-args" {
			asm = c
		}
	}
	if asm.Name == "" {
		return nil, []string{"no assemble-args contract"}
	}
	p := scriptPath(root, asm)
	if _, err := os.Stat(p); err != nil {
		return nil, nil // reported by scriptFileProblems
	}
	if _, err := exec.LookPath("node"); err != nil && root != "" && !strings.HasPrefix(root, stubRoot) && !isStubCopy(root) {
		t.Log("skipped: node is not installed, so assemble-args cannot run; args-JSON pointers are not checked")
		return nil, nil
	}
	dir := t.TempDir()
	spec := filepath.Join(dir, "spec.md")
	prior := filepath.Join(dir, "prior-report.md")
	for _, f := range []string{spec, prior} {
		if err := os.WriteFile(f, []byte("x\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	cases := []struct {
		mode  string
		round string
		args  []string
	}{
		{"design", "1", []string{"--mode", "design", "--inputs", "x", "--spec", spec}},
		{"design", "2", []string{"--mode", "design", "--inputs", "x", "--spec", spec, "--iteration", "2", "--prior-report", prior}},
		{"pr", "1", []string{"--mode", "pr", "--inputs", "x", "--diff-stat", "s", "--artifact", "a"}},
		{"pr", "2", []string{"--mode", "pr", "--inputs", "x", "--diff-stat", "s", "--artifact", "a", "--iteration", "2", "--prior-report", prior}},
	}
	for _, k := range cases {
		out := filepath.Join(dir, k.mode+k.round+".json")
		_, stderr, code := runScript(dir, cleanEnv(dir), p, append(k.args, "--out", out)...)
		if code != 0 {
			problems = append(problems, fmt.Sprintf("assemble-args --mode %s round %s: exits %d (stderr: %s)", k.mode, k.round, code, strings.TrimSpace(stderr)))
			continue
		}
		b, err := os.ReadFile(out)
		if err != nil {
			problems = append(problems, fmt.Sprintf("assemble-args --mode %s round %s: wrote no --out file", k.mode, k.round))
			continue
		}
		var doc any
		if err := json.Unmarshal(b, &doc); err != nil {
			problems = append(problems, fmt.Sprintf("assemble-args --mode %s round %s: --out is not JSON: %v", k.mode, k.round, err))
			continue
		}
		sets = append(sets, argsSet{k.mode, doc})
	}
	return sets, problems
}

// isStubCopy reports whether root carries the stub marker lib (a test-made copy
// of the stub root).
func isStubCopy(root string) bool {
	_, err := os.Stat(filepath.Join(root, "_stub", "lib.sh"))
	return err == nil
}

// pointerString resolves an RFC 6901 pointer in doc to a string.
func pointerString(doc any, ptr string) (string, bool) {
	cur := doc
	if ptr == "" {
		return "", false
	}
	for _, part := range strings.Split(ptr[1:], "/") {
		part = strings.ReplaceAll(strings.ReplaceAll(part, "~1", "/"), "~0", "~")
		m, ok := cur.(map[string]any)
		if !ok {
			return "", false
		}
		if cur, ok = m[part]; !ok {
			return "", false
		}
	}
	s, ok := cur.(string)
	return s, ok
}

// modesFor is the args modes a pointer must resolve in: a scout pointer in the
// modes that have that lane or lens, the domain template in design mode only
// (assemble-args omits it in PR mode), anything else in both.
func modesFor(ptr string) []string {
	if ptr == "/prompts/scoutDomainTemplate" {
		return []string{"design"}
	}
	if name, ok := strings.CutPrefix(ptr, "/prompts/scouts/"); ok {
		var modes []string
		if slices.Contains(superauto.PRLanes, name) {
			modes = append(modes, "pr")
		}
		if slices.Contains(superauto.DesignLenses, name) {
			modes = append(modes, "design")
		}
		return modes
	}
	return []string{"pr", "design"}
}

// scopeDocs names, per state, the documents the engine's scope lookup serves to
// its prompt: bindPrompt tries a declared input, then a field of the run
// params, the instance input or an accepted output of the instance or an
// ancestor (scope.lookup), then the next unused Out input. These are the
// computed outputs of the roast definition the triage, scout and reporter prompts read
// by field name (their JSON names are the {{NAME}} tokens).
var scopeDocs = map[string][]any{
	"RoastTriage":              {superauto.RoastFacts{}},
	"RoastScoutRun":            {superauto.RoastFacts{}, superauto.RoastLane{}}, // RoastLane: the instance input, for {{DOMAIN}}
	"RoastScoutRunOther":       {superauto.RoastFacts{}, superauto.RoastLane{}},
	"RoastScoutFixReview":      {superauto.RoastFacts{}, superauto.RoastLane{}},
	"RoastScoutFixReviewOther": {superauto.RoastFacts{}, superauto.RoastLane{}},
	"RoastReporter":            {superauto.RoastFacts{}, superauto.RoastReporterIn{}, superauto.RoastPlan{}},
}

// jsonFields lists the JSON field names of the structs in docs.
func jsonFields(docs []any) []string {
	var out []string
	for _, d := range docs {
		t := reflect.TypeOf(d)
		for i := range t.NumField() {
			if name, _, _ := strings.Cut(t.Field(i).Tag.Get("json"), ","); name != "" && name != "-" {
				out = append(out, name)
			}
		}
	}
	return out
}

// unbound lists the {{NAME}} placeholders of text that a state with the given
// input strings, run params and scope fields cannot bind, in the order the
// engine's bindPrompt tries: a declared input by name or alias (case-folded), a
// param or scope field, then the next unused Out input.
func unbound(text string, inputs, params, scope []string) []string {
	type in struct {
		name string
		out  bool
	}
	var ins []in
	for _, s := range inputs {
		f := strings.Fields(s) // "kind name [as alias]"
		if len(f) < 2 {
			continue
		}
		if f[0] == "bound" { // "bound NAME = template": a name may hold spaces
			f = []string{"bound", boundName(s)}
		}
		name := f[1]
		if len(f) >= 4 && f[2] == "as" {
			name = f[3]
		}
		ins = append(ins, in{name, f[0] == "out"})
	}
	used := make([]bool, len(ins))
	var out []string
	seen := map[string]bool{}
	for _, m := range placeholderRE.FindAllStringSubmatch(text, -1) {
		name := m[1]
		if seen[name] {
			continue
		}
		seen[name] = true
		bound := false
		for i, x := range ins {
			if strings.EqualFold(x.name, name) {
				used[i], bound = true, true
				break
			}
		}
		if !bound {
			bound = slices.ContainsFunc(params, func(p string) bool { return strings.EqualFold(p, name) }) ||
				slices.ContainsFunc(scope, func(p string) bool { return strings.EqualFold(p, name) })
		}
		for i, x := range ins {
			if !bound && x.out && !used[i] {
				used[i], bound = true, true
			}
		}
		if !bound {
			out = append(out, "{{"+name+"}}")
		}
	}
	return out
}

// boundName is the name of a view input line "bound NAME = template", or
// "bound NAME (shell word) = template" for wf.ShellBound and ShellWords.
func boundName(line string) string {
	name, _, _ := strings.Cut(strings.TrimPrefix(line, "bound "), " = ")
	name = strings.TrimSuffix(name, " (shell word)")
	return strings.TrimSuffix(name, " (shell words)")
}

// bracketProblems lists the [..] parameter tokens of text that no bound input
// of the state names.
func bracketProblems(text string, inputs []string) []string {
	var bound []string
	for _, in := range inputs {
		if strings.HasPrefix(in, "bound ") {
			bound = append(bound, boundName(in))
		}
	}
	var out []string
	for _, p := range superauto.BracketParams(text) {
		if !slices.Contains(bound, p) {
			out = append(out, "["+p+"]")
		}
	}
	return out
}

// eachState calls visit on every state of v and its descendants. It walks structure
// (a state with the definition that owns it); the files a state binds come from
// superauto.BoundSkillFiles.
func eachState(v wf.DefView, visit func(def wf.DefView, s wf.StateView)) {
	for _, s := range v.States {
		visit(v, s)
	}
	for _, c := range v.Children {
		eachState(c, visit)
	}
}

// refCount counts what the walk found (bound: skills files checked; files: prompt
// files checked for placeholders; pointers: args pointers checked), so a test can tell a walk that
// checked something from one that found nothing.
type refCount struct{ bound, files, pointers int }

// omitRE matches a prompt sentence that tells the agent to leave a field out,
// as the 6.8 scout prompts' "You do not assign severity at all; leave it out
// entirely." The group is the field name.
var omitRE = regexp.MustCompile("(?i)\\bdo not (?:assign|include|set|return) (?:an? |the )?`?([A-Za-z][A-Za-z0-9_]*)`?\\b[^.]{0,80}?\\b(?:leave it out|omit it)\\b")

// omittedFields lists, once each in order, the fields text tells the agent to leave out.
func omittedFields(text string) []string {
	var out []string
	for _, m := range omitRE.FindAllStringSubmatch(text, -1) {
		if !slices.Contains(out, m[1]) {
			out = append(out, m[1])
		}
	}
	return out
}

// requiredFields lists the JSON names a reflected output schema requires at
// any depth: a struct field without omitempty or omitzero (an untagged
// embedded struct flattens, as in wf/schema.go), then the fields of its type,
// through pointers, slices, arrays and map values.
func requiredFields(t reflect.Type) []string { return fieldsOf(t, true) }

// typeFields lists every JSON name of a type at any depth, required or not.
func typeFields(t reflect.Type) []string { return fieldsOf(t, false) }

// fieldsOf is the walk behind requiredFields and jsonFields.
func fieldsOf(t reflect.Type, onlyRequired bool) []string {
	var out []string
	var walk func(t reflect.Type, seen map[reflect.Type]bool)
	walk = func(t reflect.Type, seen map[reflect.Type]bool) {
		for t.Kind() == reflect.Pointer || t.Kind() == reflect.Slice || t.Kind() == reflect.Array || t.Kind() == reflect.Map {
			t = t.Elem()
		}
		if t.Kind() != reflect.Struct || seen[t] {
			return
		}
		seen[t] = true
		for i := 0; i < t.NumField(); i++ {
			f := t.Field(i)
			tag := f.Tag.Get("json")
			if tag == "-" {
				continue
			}
			name, opts, _ := strings.Cut(tag, ",")
			if f.Anonymous && name == "" {
				et := f.Type
				if et.Kind() == reflect.Pointer {
					et = et.Elem()
				}
				if et.Kind() == reflect.Struct {
					walk(et, seen)
					continue
				}
			}
			if !f.IsExported() {
				continue
			}
			if name == "" {
				name = f.Name
			}
			o := strings.Split(opts, ",")
			optional := slices.Contains(o, "omitempty") || slices.Contains(o, "omitzero")
			if (!onlyRequired || !optional) && !slices.Contains(out, name) {
				out = append(out, name)
			}
			walk(f.Type, seen)
		}
	}
	walk(t, map[reflect.Type]bool{})
	return out
}

// agentOutputs are the output types of the agent states whose bound prompt
// tells the agent to leave a field out, by StateView.Output. A prompt that
// omits a field for a state whose type is not here is itself a problem, so a
// new omission is never skipped silently.
var agentOutputs = map[string]reflect.Type{
	"RoastScoutResult":       reflect.TypeFor[superauto.RoastScoutResult](),
	"RoastScoutAnswer":       reflect.TypeFor[superauto.RoastScoutAnswer](),
	"RoastScoutReviewAnswer": reflect.TypeFor[superauto.RoastScoutReviewAnswer](),
}

// contractOutputs are the roast agent states whose 6.8 prompt file carries an
// "## Output contract" section, with the Go output type that must follow it.
// The judge seats' contract is the shared core's.
var contractOutputs = []struct {
	file string // relative to the skills root
	ty   reflect.Type
}{
	{"super-roast/dedupe-prompt.md", reflect.TypeFor[superauto.RoastDedupeGroups]()},
	{"super-roast/judge-seat-prompts.md", reflect.TypeFor[superauto.RoastSeatAnswer]()},
}

// contractRE matches a field an output contract names: `name`:, "name": or **name:**.
var contractRE = regexp.MustCompile("`([A-Za-z][A-Za-z0-9]*)`\\s*:|\"([A-Za-z][A-Za-z0-9]*)\"\\s*:|\\*\\*([A-Za-z][A-Za-z0-9]*):\\*\\*")

// contractSection is the first "## Output contract" section of a prompt: from
// that heading to the next "#" heading of level 1 or 2, or the end.
func contractSection(text string) string {
	lines := strings.Split(text, "\n")
	for i, l := range lines {
		if !strings.HasPrefix(l, "## Output contract") {
			continue
		}
		j := i + 1
		for j < len(lines) && !strings.HasPrefix(lines[j], "# ") && !strings.HasPrefix(lines[j], "## ") {
			j++
		}
		return strings.Join(lines[i+1:j], "\n")
	}
	return ""
}

// contractFields lists, once each in order, the fields a contract section names.
func contractFields(section string) []string {
	var out []string
	for _, m := range contractRE.FindAllStringSubmatch(section, -1) {
		if n := m[1] + m[2] + m[3]; !slices.Contains(out, n) {
			out = append(out, n)
		}
	}
	return out
}

// contractProblems compares a Go output type with an output contract section:
// every field the type requires is named there, and every field named there
// is a field of the type.
func contractProblems(section string, ty reflect.Type) []string {
	names, all := contractFields(section), typeFields(ty)
	var out []string
	for _, f := range requiredFields(ty) {
		if !slices.Contains(names, f) {
			out = append(out, fmt.Sprintf("output type %s requires %q, which the prompt's output contract does not name", ty.Name(), f))
		}
	}
	for _, n := range names {
		if !slices.Contains(all, n) {
			out = append(out, fmt.Sprintf("the prompt's output contract names %q, which output type %s lacks", n, ty.Name()))
		}
	}
	return out
}

func TestRealRootOutputContracts(t *testing.T) {
	root := realRootOrSkip(t)
	for _, c := range contractOutputs {
		text, err := os.ReadFile(filepath.Join(root, c.file))
		if err != nil {
			t.Fatal(err)
		}
		sec := contractSection(string(text))
		if sec == "" {
			t.Errorf("%s: no \"## Output contract\" section", c.file)
			continue
		}
		for _, p := range contractProblems(sec, c.ty) {
			t.Errorf("%s: %s", c.file, p)
		}
	}
}

func TestContractProblemsFlagTheOldShapes(t *testing.T) {
	seat := "`{\"verdict\": \"CONFIRM\" | \"REJECT\", \"severity\": \"Nit\", \"evidence\": \"<string>\"}`\n- `verdict: \"CONFIRM\"` — real."
	if got := contractFields(seat); !slices.Equal(got, []string{"verdict", "severity", "evidence"}) {
		t.Errorf("contractFields(seat) = %v", got)
	}
	dedupe := "- **groups:** one entry.\n  - `ids`: array (required)\n  - `suggestedSeverity`: `\"Blocking\"` (required)\n  - `rank`: integer (required)\n  - `mergedClaim`: string (optional)" +
		"\n- `dropped`: array (optional)\n  - `id`: integer (required)\n  - `reason`: string (required)"
	if got := contractFields(dedupe); !slices.Equal(got, []string{"groups", "ids", "suggestedSeverity", "rank", "mergedClaim", "dropped", "id", "reason"}) {
		t.Errorf("contractFields(dedupe) = %v", got)
	}
	type oldVote struct {
		Seat    string `json:"seat"`
		Confirm bool   `json:"confirm"`
	}
	if p := contractProblems(seat, reflect.TypeFor[oldVote]()); len(p) == 0 {
		t.Error("the pre-fix {seat, confirm} vote passed the seat contract")
	}
	currentSeat := seat + "\n- `obligation`: evidence\n- `requirement`: name\n- `failure`: observed\n- `directCheck`: existing check"
	if p := contractProblems(currentSeat, reflect.TypeFor[superauto.RoastSeatAnswer]()); len(p) != 0 {
		t.Errorf("RoastSeatAnswer: %v", p)
	}
	if p := contractProblems(dedupe, reflect.TypeFor[superauto.RoastDedupeGroups]()); len(p) != 0 {
		t.Errorf("RoastDedupeGroups: %v", p)
	}
}

// referenceProblems walks the definitions: every skills path in a state's argv,
// every skills-relative prompt file, and every args-JSON pointer must resolve,
// and the placeholders of each resolved prompt must be bound by its state.
func referenceProblems(root string, sets []argsSet) (problems []string, n refCount) {
	reported := map[string]bool{}
	add := func(key, msg string) {
		if !reported[key] {
			reported[key] = true
			problems = append(problems, msg)
		}
	}
	for _, rel := range superauto.BoundSkillFiles() {
		if !stubCarries(rel) {
			continue
		}
		n.bound++
		if _, err := os.Stat(filepath.Join(root, rel)); err != nil {
			add("bound "+rel, fmt.Sprintf("bound skill file %s: missing", rel))
		}
	}
	eachState(wf.Inspect(superauto.Definition()), func(def wf.DefView, s wf.StateView) {
		// The state's prompt references, paired with the state for the placeholder
		// checks: its PromptFor candidates, or its one prompt when that is a
		// skills-relative file or an args-JSON pointer. (Which files exist is
		// BoundSkillFiles' business, checked above.)
		refs := s.PromptCandidates
		if len(refs) == 0 && s.Kind == "agent" && (strings.HasPrefix(s.Prompt, rootToken+"/") || jsonPromptRE.MatchString(s.Prompt)) {
			refs = []string{s.Prompt}
		}
		for _, ref := range refs {
			file, ptr, _ := strings.Cut(ref, "#")
			var texts []string
			if ptr == "" {
				n.files++
				b, err := os.ReadFile(strings.ReplaceAll(file, rootToken, root))
				if err != nil {
					add("file "+ref, fmt.Sprintf("prompt file %s (state %s): missing", ref, s.Path))
					return
				}
				texts = append(texts, string(b))
			} else {
				n.pointers++
				if sets == nil {
					return
				}
				for _, mode := range modesFor(ptr) {
					found := false
					for _, set := range sets {
						if set.mode != mode {
							continue
						}
						if text, ok := pointerString(set.doc, ptr); ok {
							found = true
							texts = append(texts, text)
						}
					}
					if !found {
						add("ptr "+mode+ptr, fmt.Sprintf("args pointer %s (state %s): not a string in any assembled %s args", ptr, s.Path, mode))
					}
				}
			}
			for _, text := range texts {
				if u := unbound(text, s.Inputs, def.Params, jsonFields(scopeDocs[s.Name])); len(u) > 0 {
					add("ph "+ref+strings.Join(u, ",")+strings.Join(s.Inputs, ","),
						fmt.Sprintf("prompt %s (state %s): placeholder(s) %s not bound by the state's inputs %q", ref, s.Path, strings.Join(u, " "), s.Inputs))
				}
				for _, f := range omittedFields(text) {
					ty, known := agentOutputs[s.Output]
					switch {
					case !known:
						add("om "+ref+f+s.Path, fmt.Sprintf("prompt %s (state %s): tells the agent to leave out %s, but output type %s is not in agentOutputs", ref, s.Path, f, s.Output))
					case slices.Contains(requiredFields(ty), f):
						add("om "+ref+f+s.Path, fmt.Sprintf("prompt %s (state %s): output type %s requires %q, which the prompt tells the agent to leave out", ref, s.Path, s.Output, f))
					}
				}
				if u := bracketProblems(text, s.Inputs); len(u) > 0 {
					add("br "+ref+strings.Join(u, ",")+s.Path,
						fmt.Sprintf("prompt %s (state %s): bracket parameter(s) %s not bound", ref, s.Path, strings.Join(u, " ")))
				}
			}
		}
	})
	return problems, n
}

// checkRoot returns every item of root that does not conform. With exec the
// scripts are run (a stub root only); without it they are read.
func checkRoot(t *testing.T, root string, exec bool) []string {
	t.Helper()
	out := scriptFileProblems(t, root)
	if exec {
		p, _ := probeExits(t, root)
		out = append(out, p...)
	} else {
		out = append(out, realExitProblems(root)...)
	}
	sets, p := assembleArgs(t, root)
	out = append(out, p...)
	refs, _ := referenceProblems(root, sets)
	out = append(out, refs...)
	out = append(out, fileProducerProblems(wf.Inspect(superauto.Definition()), runFiles)...)
	sort.Strings(out)
	return out
}

func report(problems []string) string {
	return fmt.Sprintf("%d non-conforming item(s):\n  %s", len(problems), strings.Join(problems, "\n  "))
}

// The inline intent command requires this pure module directly. Keep the fixture
// byte-identical so stub runs exercise producer validation rather than a fork.
func TestCollectionRecordsFixtureMatchesProducer(t *testing.T) {
	rel := filepath.Join("super-auto", "scripts", "collection-records.cjs")
	real := readAll(filepath.Join(realRootOrSkip(t), rel))
	stub := readAll(filepath.Join(stubRoot, rel))
	if real != stub {
		t.Fatal("collection-records fixture differs from the actual producer")
	}
}

func TestCompleteVerdictFixtureMatchesProducer(t *testing.T) {
	real := readAll(filepath.Join(realRootOrSkip(t), "super-code/scripts/report-verdict"))
	fixture := readAll(filepath.Join(stubRoot, "super-code/scripts/report-verdict-runtime"))
	if real != fixture {
		t.Fatal("complete-review fixture helper differs from its actual producer")
	}
}

// Complete review data is command-owned. The stub must neither omit the
// verdict the acceptance gate consumes nor hide actual Must-fix occurrences.
func TestCompleteVerdictStubContract(t *testing.T) {
	for _, c := range []struct {
		name, text, verdict string
		code, findings      int
	}{
		{"ready", "## Verdict\nready\n\n## Must fix\n- none\n\n## Untested scope\n- none\n", "ready", 0, 0},
		{"must-fix", "## Verdict\nnot ready\n\n## Must fix\n- Correct the missing result\n\n## Untested scope\n- none\n", "not ready", 0, 1},
		{"malformed", "## Must fix\n- none\n", "", 4, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			dir := t.TempDir()
			file := filepath.Join(dir, "review.md")
			if err := os.WriteFile(file, []byte(c.text), 0644); err != nil {
				t.Fatal(err)
			}
			for _, root := range []string{stubRoot, realRootOrSkip(t)} {
				out, stderr, code := runScript(dir, cleanEnv(dir), filepath.Join(root, "super-code/scripts/report-verdict"), []string{"--complete", "--source", "fixture-review", file}...)
				if code != c.code {
					t.Errorf("%s exit=%d want=%d stderr=%s", root, code, c.code, stderr)
					continue
				}
				if code != 0 {
					continue
				}
				var doc struct {
					Kind        string `json:"kind"`
					Verdict     string `json:"verdict"`
					Source      string `json:"source"`
					Occurrences []struct {
						Section string `json:"section"`
					} `json:"occurrences"`
				}
				if err := json.Unmarshal([]byte(out), &doc); err != nil {
					t.Fatal(err)
				}
				if doc.Kind != "final-review" || doc.Verdict != c.verdict || doc.Source != "fixture-review" || len(doc.Occurrences) != c.findings {
					t.Errorf("%s complete contract: %s", root, out)
				}
				if c.findings > 0 && (len(doc.Occurrences) == 0 || doc.Occurrences[0].Section != "Must fix") {
					t.Errorf("%s lost Must-fix evidence: %s", root, out)
				}
			}
		})
	}
}

func TestSkillsRootContract(t *testing.T) {
	t.Run("stub", func(t *testing.T) {
		if p := checkRoot(t, stubRoot, true); len(p) > 0 {
			t.Error(report(p))
		}
	})
	t.Run("real", func(t *testing.T) {
		root := testroot.Resolve(t, buildSkillsDir())
		if p := checkRoot(t, root, false); len(p) > 0 {
			t.Error(report(p))
		}
	})
}

// TestStubExitCodesReachable: every documented code of every contract is
// reached by the stub, and none was skipped.
func TestStubExitCodesReachable(t *testing.T) {
	want := 0
	for _, c := range superauto.ScriptContracts() {
		want += len(c.Codes)
	}
	problems, probes := probeExits(t, stubRoot)
	if probes != want {
		t.Errorf("probed %d forced exits, contracts declare %d", probes, want)
	}
	if len(problems) > 0 {
		t.Error(report(problems))
	}
}

// TestDefinitionWalkFindsReferences guards the walk against going vacuous: the
// definitions reference script paths, prompt files and all 25 scout and 3 seat
// pointers, and the walk reaches them.
func TestDefinitionWalkFindsReferences(t *testing.T) {
	sets, p := assembleArgs(t, stubRoot)
	if len(sets) != 4 || len(p) > 0 {
		t.Fatalf("stub assemble-args gave %d args sets (want 4), problems %v", len(sets), p)
	}
	problems, n := referenceProblems(stubRoot, sets)
	if len(problems) > 0 {
		t.Error(report(problems))
	}
	if n.bound < 30 || n.files < 10 || n.pointers < 25 {
		t.Errorf("walk found %d bound skill files, %d prompt files, %d pointers; want at least 30, 10, 25", n.bound, n.files, n.pointers)
	}
}

// TestStubSuccessOutputs pins what callers read from a few stubs' success path.
func TestStubSuccessOutputs(t *testing.T) {
	dir := t.TempDir()
	env := cleanEnv(dir)
	script := func(skill, name string) string { return filepath.Join(stubRoot, skill, "scripts", name) }

	out, _, code := runScript(dir, env, script("super-code", "ready-in-tree"), "sw-1")
	var ready struct {
		IDs     []string `json:"ids"`
		Reviews []string `json:"reviews"`
	}
	if code != 0 || json.Unmarshal([]byte(out), &ready) != nil || ready.IDs == nil || ready.Reviews == nil {
		t.Errorf("ready-in-tree: exit %d, stdout %q; want {\"ids\":[],\"reviews\":[]}", code, out)
	}

	report := filepath.Join(dir, "review.md")
	if err := os.WriteFile(report, []byte("super-roast verdict: clean (0 nits) [converged]\n\n## Confirmed findings\n- none\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, code = runScript(dir, env, script("super-code", "report-verdict"), report)
	if code != 0 || !strings.HasPrefix(out, "verdict: clean (0 nits) [converged]\n") {
		t.Errorf("report-verdict on a roast report: exit %d, stdout %q; want the verdict line the real script prints", code, out)
	}
	// An unrecognised format is `verdict: unknown`, as the real script prints, not an echo of a bare verdict line.
	if err := os.WriteFile(report, []byte("verdict: converged\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if out, _, _ = runScript(dir, env, script("super-code", "report-verdict"), report); !strings.HasPrefix(out, "verdict: unknown\n") {
		t.Errorf("report-verdict on an unrecognised file: stdout %q, want verdict: unknown", out)
	}
	if _, stderr, code := runScript(dir, env, script("super-code", "report-verdict"), filepath.Join(dir, "absent.md")); code != 2 || stderr == "" {
		t.Errorf("report-verdict on a missing file: exit %d, stderr %q; want exit 2 as the real script does", code, stderr)
	}

	if err := os.WriteFile(filepath.Join(dir, "run.md"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	out, _, code = runScript(dir, env, script("super-auto", "report-status"), "run.md", "--stalled", "code")
	if _, stderr, code := runScript(dir, env, script("super-auto", "report-status"), "absent.md"); code != 2 || !strings.Contains(stderr, "run.md not found") {
		t.Errorf("report-status on a missing run.md: exit %d, stderr %q; want exit 2 as the real script does", code, stderr)
	}
	if code != 0 || !strings.Contains(out, "stalled") || !strings.Contains(out, "code") {
		t.Errorf("report-status --stalled code: exit %d, stdout %q", code, out)
	}

	args := filepath.Join(dir, "args.json")
	_, _, code = runScript(dir, env, script("super-roast", "assemble-args"), "--mode", "pr", "--inputs", "x", "--out", args)
	var doc struct {
		Config struct{ Models map[string]string }
	}
	b, _ := os.ReadFile(args)
	if code != 0 || json.Unmarshal(b, &doc) != nil || doc.Config.Models["scout"] != "strong" || doc.Config.Models["reporter"] != "top" {
		t.Errorf("assemble-args: exit %d, config.models %v; want the tiered model choice", code, doc.Config.Models)
	}
}

// copyTree copies src to a fresh temp dir, keeping file modes.
func copyTree(t *testing.T, src string) string {
	t.Helper()
	dst := t.TempDir()
	err := filepath.WalkDir(src, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(src, p)
		target := filepath.Join(dst, rel)
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, b, info.Mode().Perm())
	})
	if err != nil {
		t.Fatal(err)
	}
	return dst
}

// TestReportsEveryNonConformance breaks a copy of the stub root four ways and
// requires checkRoot to list each break, not just the first.
func TestReportsEveryNonConformance(t *testing.T) {
	root := copyTree(t, stubRoot)
	must := func(err error) {
		t.Helper()
		if err != nil {
			t.Fatal(err)
		}
	}
	must(os.Remove(filepath.Join(root, "super-code", "scripts", "ledger-digest")))
	must(os.Remove(filepath.Join(root, "super-code", "triage-prompt.md")))
	// An already-merged that ignores STUB_EXIT_ALREADY_MERGED: its documented exit 2 is unreachable.
	must(os.WriteFile(filepath.Join(root, "super-code", "scripts", "already-merged"), []byte("#!/usr/bin/env bash\nexit 0\n"), 0o755))
	// A scope-filter prompt with a placeholder its state does not declare.
	must(os.WriteFile(filepath.Join(root, "super-auto", "scope-filter-prompt.md"), []byte("{{GOAL_AND_SCOPE}} {{NOT_AN_INPUT}}\n"), 0o644))

	got := strings.Join(checkRoot(t, root, true), "\n")
	for _, want := range []string{
		"script ledger-digest: missing",
		"prompt file {assets}/super-code/triage-prompt.md",
		"script already-merged: STUB_EXIT_ALREADY_MERGED=2 exits 0, want 2",
		"{{NOT_AN_INPUT}}",
	} {
		if !strings.Contains(got, want) {
			t.Errorf("checkRoot did not list %q; got:\n%s", want, got)
		}
	}
}

// TestReportsMissingPointers: an assemble-args that writes no prompts leaves every
// args pointer unresolved, and each distinct pointer is listed.
func TestReportsMissingPointers(t *testing.T) {
	root := copyTree(t, stubRoot)
	asm := filepath.Join(root, "super-roast", "scripts", "assemble-args")
	body := "#!/usr/bin/env bash\nwhile [ $# -gt 0 ]; do [ \"$1\" = --out ] && out=\"$2\"; shift; done\necho '{\"prompts\":{\"triage\":\"t\"}}' > \"$out\"\n"
	if err := os.WriteFile(asm, []byte(body), 0o755); err != nil {
		t.Fatal(err)
	}
	got := strings.Join(checkRoot(t, root, true), "\n")
	for _, ptr := range []string{"/prompts/dedupe", "/prompts/reporter", "/prompts/seats/refute", "/prompts/scouts/correctness", "/prompts/scouts/maintainer"} {
		if !strings.Contains(got, "args pointer "+ptr) {
			t.Errorf("checkRoot did not list the unresolved pointer %s", ptr)
		}
	}
	if strings.Contains(got, "args pointer /prompts/triage") {
		t.Error("checkRoot listed /prompts/triage, which the broken assemble-args does provide")
	}
}

// TestContractFailsOnUnfilledBracket appends a [NEW_PARAM] token to one stub
// prompt, which no state binds: the contract lists it with its state.
func TestContractFailsOnUnfilledBracket(t *testing.T) {
	root := copyTree(t, stubRoot)
	p := filepath.Join(root, "super-design", "graph-pass-prompt.md")
	b, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, append(b, "Also fill [NEW_PARAM].\n"...), 0o644); err != nil {
		t.Fatal(err)
	}
	var hits []string
	for _, line := range checkRoot(t, root, true) {
		if strings.Contains(line, "[NEW_PARAM]") {
			hits = append(hits, line)
		}
	}
	if len(hits) != 1 || !strings.Contains(hits[0], "super-design/GraphJudge") || !strings.Contains(hits[0], "bracket parameter(s) [NEW_PARAM] not bound") {
		t.Errorf("want one problem line naming [NEW_PARAM] and super-design/GraphJudge, got %q", hits)
	}
}

// stubCarries reports whether the stub root holds rel: the prompt files and
// scripts the states run, plus files and directories bound as asset references.
func stubCarries(rel string) bool {
	return strings.HasSuffix(rel, "-prompt.md") || strings.Contains(rel, "/scripts/") ||
		rel == "super-design/design-distillate.md" || rel == "subagent-driven-development/scripts"
}

// referencedPromptFiles lists the prompt files of the skills root the definitions
// bind, relative to the root.
func referencedPromptFiles() []string {
	var out []string
	for _, rel := range superauto.BoundSkillFiles() {
		if strings.HasSuffix(rel, ".md") && stubCarries(rel) {
			out = append(out, rel)
		}
	}
	return out
}

func realRootOrSkip(t *testing.T) string {
	t.Helper()
	return testroot.Resolve(t, buildSkillsDir())
}

// TestStubPromptsCarryRealParameters: each stub prompt holds every bracket
// parameter its real counterpart holds, so the default run (no env) catches a
// parameter no state fills.
func TestStubPromptsCarryRealParameters(t *testing.T) {
	root := realRootOrSkip(t)
	files := referencedPromptFiles()
	if len(files) < 12 {
		t.Fatalf("found %d referenced prompt files, want at least 12", len(files))
	}
	for _, rel := range files {
		real := superauto.BracketParams(readAll(filepath.Join(root, rel)))
		stub := superauto.BracketParams(readAll(filepath.Join(stubRoot, rel)))
		for _, p := range real {
			if !slices.Contains(stub, p) {
				t.Errorf("%s: the real prompt holds [%s], the stub prompt does not", rel, p)
			}
		}
	}
}

// TestProseParamsExistInRealRoot: each ProseParams entry is the leading words
// of a token in some real prompt, so a renamed parameter fails here.
func TestProseParamsExistInRealRoot(t *testing.T) {
	root := realRootOrSkip(t)
	var all []string
	for _, rel := range referencedPromptFiles() {
		all = append(all, superauto.BracketParams(readAll(filepath.Join(root, rel)))...)
	}
	for _, p := range superauto.ProseParams {
		if !slices.Contains(all, p) {
			t.Errorf("prose parameter %q is in no real prompt", p)
		}
	}
}

// ---------------------------------------------------------------- file producers

// runFile is one file under the run tree: the state that writes it.
type runFile struct {
	path     string // template, as the views print it
	producer string // state path; "" with optional true for a file a script accepts absent
	via      string // "agent" (the state's prompt or a Bound input names it), "argv" (--out or a redirect in the state's argv), "effect" (an edge effect of the state)
	optional bool
	// evidence is the text the producer must carry when it names the file by
	// another template than path (a {loop} or {mode} family); path when empty.
	evidence string
	// artifact is the name of the wf.NewArtifact the producer declares for path.
	// via "artifact" covers data-dependent edge writers whose payload is absent
	// from the static view; runtime receipt/repair tests check the actual writes.
	// The view lists artifacts by name only, so a row built from the contract's
	// own path constant, with the artifact name, ties the two together.
	artifact string
}

var pathRE = regexp.MustCompile(`(?:\{records\}|docs/superpowers/specs/\{slug\})/[A-Za-z0-9_./{}%#:*-]*[A-Za-z0-9_}*]`)

// neededPaths lists every run-tree path a state's observations, argv and edge
// effects name, with the state that names it.
func neededPaths(v wf.DefView) map[string][]string {
	out := map[string][]string{}
	eachState(v, func(_ wf.DefView, s wf.StateView) {
		texts := append(append(slices.Clone(s.Observes), s.Argv...), s.Inputs...)
		for _, e := range s.Edges {
			texts = append(texts, e.Effects...)
		}
		for _, t := range texts {
			for _, p := range pathRE.FindAllString(t, -1) {
				// A state's SCRATCH dir is its own to create, not a file another state produces.
				if strings.HasPrefix(p, "{records}/scratch/") {
					continue
				}
				if !slices.Contains(out[p], s.Path) {
					out[p] = append(out[p], s.Path)
				}
			}
		}
	})
	return out
}

// fileProducerProblems reports every run-tree path a state needs that has no
// row in table, and every row whose producer does not write its file.
func fileProducerProblems(v wf.DefView, table []runFile) []string {
	byPath := map[string]runFile{}
	for _, r := range table {
		byPath[r.path] = r
	}
	states := map[string]wf.StateView{}
	eachState(v, func(_ wf.DefView, s wf.StateView) { states[s.Path] = s })
	var out []string
	needed := neededPaths(v)
	for _, p := range sortedKeys(needed) {
		if _, ok := byPath[p]; !ok {
			out = append(out, fmt.Sprintf("file %s (state %s): no producer", p, needed[p][0]))
		}
	}
	for _, r := range table {
		if r.optional {
			continue
		}
		s, ok := states[r.producer]
		if !ok {
			out = append(out, fmt.Sprintf("file %s: producer %s does not write it (no such state)", r.path, r.producer))
			continue
		}
		if !writes(s, r) {
			out = append(out, fmt.Sprintf("file %s: producer %s does not write it", r.path, r.producer))
		}
	}
	return out
}

func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// writes is the evidence that s writes r.path by the row's means.
func writes(s wf.StateView, r runFile) bool {
	want := r.path
	if r.evidence != "" {
		want = r.evidence
	}
	has := func(texts ...string) bool {
		for _, t := range texts {
			if strings.Contains(t, want) {
				return true
			}
		}
		return false
	}
	switch r.via {
	case "argv":
		return s.Kind == "command" && has(s.Argv...)
	case "effect":
		for _, e := range s.Edges {
			if has(e.Effects...) {
				return true
			}
		}
		return false
	case "artifact":
		return r.artifact != "" && slices.Contains(s.Produces, r.artifact)
	case "agent":
		if r.artifact != "" {
			return slices.Contains(s.Produces, r.artifact)
		}
		return s.Kind == "agent" && has(append(append(slices.Clone(s.Inputs), s.Produces...), s.Prompt)...)
	}
	return false
}

const (
	runDir          = "{records}/"
	sddDir          = "{records}/sdd/{epic}-plan/"
	top             = "superauto/"
	design          = top + "super-design/"
	localScopeGrade = design + "design-local-s1/scope-grade/"
	roast           = design + "super-roast/"
	code            = top + "super-code/"
)

// runFiles is every file of the run tree the definitions read, with the state
// that writes it. A row is a claim that the file gets written: wire the writer,
// or mark the row optional only with the script's own header as the reason.
var runFiles = []runFile{
	{path: runDir + "run.md", producer: top + "WriteRunMD", via: "argv"},
	// A task's declared patches under an imported tree (sw-n892); the
	// import-trees script reads the directory absent as no declaration.
	{path: runDir + "import-patched/task-{id}.json", producer: code + "task/Implement", via: "effect"},
	{path: runDir + "import-patched", optional: true},
	{path: runDir + "run-brief.md", producer: top + "CreateRunMD", via: "effect"}, // only with Options.RunBrief; the roles read it absent as no brief (sw-a564)
	{path: superauto.SpecPath, producer: design + "RootBrainstorm", via: "agent", artifact: "spec"},
	{path: runDir + "baseline-source-v1", producer: design + "PrepareBaselineSource", via: "effect", evidence: "baseline-source-v1/{baselineSourceSHA256}.txt"},
	{path: runDir + "baseline-source-v1/{baselineSourceSHA256}.txt", producer: design + "PrepareBaselineSource", via: "effect"},
	{path: runDir + "baseline-source-v1/spec-{baselineSpecSHA256}.md", producer: design + "RootBrainstorm", via: "effect"},
	{path: runDir + "baseline-source-v1/accepted.json", producer: design + "RootBrainstorm", via: "effect"},
	{path: runDir + "{slug}-roast-{mode}-{round}-args.json", producer: roast + "RoastAssembleArgs", via: "argv"},
	{path: runDir + "epic-task-coverage-{run}-{mode}-{round}.txt", producer: roast + "RoastRunFacts", via: "effect"},
	{path: runDir + "{slug}-roast-{mode}-{round}/findings", producer: roast + "RoastWriteFindings", via: "argv"},
	{path: runDir + "{slug}-roast-{mode}-{round}/findings/{name}", producer: roast + "RoastWriteFindings", via: "argv", evidence: "{slug}-roast-{mode}-{round}/findings"},
	{path: sddDir + "assembled/roast-code-{runTag}-r{round}", producer: roast + "RoastAssembler", via: "agent", evidence: "assembler-prompt.md"},
	{path: sddDir + "assembled/roast-code-{runTag}-r{round}/review-inputs.json", producer: roast + "RoastAssembler", via: "agent", evidence: "assembler-prompt.md"},
	{path: runDir + superauto.RoastReportPath, producer: roast + "RoastWriteReport", via: "argv", artifact: "roast-report"},
	{path: runDir + superauto.RoastReportJSONPath, producer: roast + "RoastWriteReport", via: "argv"},
	// Each rendered report's reader view, written before the markdown (sw-y7pu 6d).
	{path: runDir + superauto.RoastReportViewPath, producer: roast + "RoastWriteReport", via: "argv"},
	{path: runDir + "{slug}-roast-design-{round}.report.json", producer: roast + "RoastWriteReport", via: "argv", evidence: "report.json"},
	{path: runDir + "keys-{round}.txt", producer: top + "StepKeys", via: "effect"},
	{path: runDir + "fix-unlanded-keys.json", producer: top + "StepKeys", via: "effect"},
	{path: runDir + superauto.ParkedPath, producer: code + "ParkTasks", via: "effect"},        // parkBeadEffect; the reports read it absent as nothing parked
	{path: runDir + superauto.FinishBuildPath, producer: code + "FinishBuild", via: "effect"}, // finishBuildFact (spw-x5r); readiness reads it absent as no finish build ran
	{path: runDir + "findings-ledger-code.md", producer: top + "StepLedger", via: "argv"},
	{path: runDir + "findings-ledger-design.md", producer: design + "StepLedger", via: "argv"},
	{path: runDir + "findings-ledger-{loop}.md", producer: design + "StepLedger", via: "argv", evidence: "findings-ledger-design.md"},
	{path: runDir + "findings-ledger-design.md.overrides", producer: design + "StepLedger", via: "argv", evidence: "findings-ledger-design.md"},
	{path: runDir + "findings-overrides.md", producer: top + "StepLedger", via: "argv"},
	{path: runDir + "{slug}-roast-design-{round}-step-back.md", producer: design + "Step1File", via: "effect"},
	{path: runDir + superauto.StepBackPath, producer: top + "StepBackAgent", via: "effect"},
	// The graph gate's refusal record, written on the edge into the stop by
	// whichever gate refused; FixGated is the first of them in the top def.
	{path: runDir + superauto.GraphGateStopPath, producer: top + "FixGated", via: "effect"},
	{path: runDir + superauto.ScopeFilterPath, producer: top + "ScopeFilter", via: "effect"},
	{path: runDir + "scopeFilter-round-{round}.txt", producer: top + "ScopeFilter", via: "effect"},
	{path: runDir + "{slug}-roast-{mode}-{round}-punch-list.json", producer: top + "PunchProject", via: "argv"},
	// The punch list a run wrote before it was JSON: PunchItems reads it once, when the JSON one
	// is absent (a held run's journaled write); nothing writes it now.
	{path: runDir + "{slug}-roast-{mode}-{round}-punch-list.txt", optional: true},
	{path: runDir + "{amendRecordStem}.json", producer: design + "redesign-cycle/Started", via: "agent"},
	{path: runDir + "{amendRecordStem}-scope", producer: design + "redesign-cycle/AmendScopeFreeze", via: "argv"},
	{path: runDir + "{amendRecordStem}-scope/current.json", producer: design + "redesign-cycle/AmendScopeFreeze", via: "argv", evidence: "{amendRecordStem}-scope"},
	{path: runDir + "{amendRecordStem}-scope/publication.json", producer: design + "redesign-cycle/AmendScopeSettle", via: "effect"},
	{path: runDir + "scope-first-final-review.json", producer: code + "ReviewShape", via: "effect"},
	{path: runDir + "scope-grade/{scopeCandidate}.incomplete.json", producer: localScopeGrade + "scopeGradeCollect", via: "effect"},
	{path: runDir + "scope-grade/{scopeCandidate}.proceed.json", producer: localScopeGrade + "scopeGradeCollect", via: "effect"},
	{path: runDir + "scope-grade/{scopeCandidate}.redirect.json", producer: localScopeGrade + "scopeGradeCollect", via: "effect"},
	{path: runDir + "scope-grade/{scopeCandidate}.stop.json", producer: localScopeGrade + "scopeGradeCollect", via: "effect"},
	{path: runDir + "scope-grade/{scopeCandidate}.unapplied.json", producer: design + "redesign-cycle/AmendScopeFileRedirect", via: "effect"}, // a filing partition unusable after its return: the asks recorded open (sw-lwhe)
	{path: runDir + "review-coverage", optional: true},
	{path: runDir + "review-coverage/amend-{loop}-{cycle}-{lastGood}.json", producer: design + "redesign-cycle/AmendChecked", via: "effect"},
	{path: runDir + "review-coverage/amend-{loop}-{cycle}-{lastGood}.json", producer: design + "redesign-cycle/AmendCoverageApproval", via: "effect"},
	{path: runDir + "amend-{loop}-{cycle}-{lastGood}-coverage-proposal.json", producer: design + "redesign-cycle/AmendCoverageProposed", via: "effect"},
	{path: runDir + "review-coverage/triage-{id}-{run}.json", producer: code + "task/Triage", via: "effect"},
	// The amend-check wrapper writes the reject: lines the re-dispatch reads, and expands the spec glob (the path
	// prefix before its `*`) into the root and nested specs it checks.
	{path: runDir + "{amendRecordStem}-rejects.txt", producer: design + "redesign-cycle/AmendChecked", via: "argv"},
	// The canonical open set the amend designer and amend-check both read (B3, 2026-11-18).
	{path: runDir + "{amendRecordStem}-open.tsv", producer: design + "redesign-cycle/AmendItems", via: "effect"},
	{path: runDir + "{amendRecordStem}-decision.json", producer: design + "redesign-cycle/AmendItems", via: "effect"},
	{path: runDir + "{amendRecordStem}-verification.json", producer: design + "redesign-cycle/AmendConflictSettled", via: "effect"},
	{path: runDir + "requirement-conflict-checkpoint.json", producer: code + "ResolveRequirementConflict", via: "effect"},
	{path: runDir + "requirement-conflicts.jsonl", producer: code + "PinRequirementConflict", via: "effect"},
	{path: runDir + "requirement-conflict-landings.jsonl", producer: code + "RoundEnd", via: "effect"},
	{path: "docs/superpowers/specs/{slug}/*-design.md", producer: design + "redesign-cycle/AmendChecked", via: "argv", evidence: "*-design.md"},
	{path: runDir + superauto.ReportPath, producer: top + "ReportRender", via: "effect", artifact: "report"},
	{path: runDir + superauto.HandbackPath, producer: top + "ReportRender", via: "effect"},
	{path: runDir + superauto.FinalReviewPath, producer: code + "FinalRev", via: "effect", artifact: "final-review"},
	{path: runDir + superauto.FinalReviewViewPath, producer: code + "FinalRev", via: "effect"},
	// The readiness receipts: the collection script writes its own outcome, the
	// ReportInputs edge writes the computed review. final-review-deferrals.json has no
	// writer yet: Readiness reads it and accepts it absent.
	{path: runDir + "final-review-deferrals.json", optional: true},
	// The findings ledger: the roast judge filter reads it and accepts it absent (a missing ledger drops
	// nothing); its writers are the round exits and the ledger edges.
	{path: runDir + superauto.FindingsPath, optional: true},
	{path: runDir + superauto.FindingDecisionPath, producer: design + "LedgerCheck", via: "effect"},
	{path: runDir + superauto.FindingDecisionsPath, optional: true}, // the human's decision lines (FindingDecision: decide)
	{path: runDir + superauto.LedgerWorkItemsPath, producer: design + "LedgerCheck", via: "effect"},
	// promo-stop.json: a promotion stop record from before fix-loop depth (no state writes it now; promotion
	// ISSUES park instead). DesignStatus folds it in when a run adopted from then left one.
	{path: runDir + superauto.PromoStopPath, optional: true},
	// The promotion ledgers: every fix round's review is appended on the way into the round (fix-loop depth §1).
	// The run's own list of beads its descent skips (a bead carrying the root's label that is not under the
	// root): CursorSetAside appends to it, and the cursor reads it, absent until the first exclusion.
	{path: runDir + "cursor-excluded.txt", producer: design + "CursorSetAside", via: "effect"},
	// The spec a set-aside level's agent left uncommitted: DescendSpent moves it here, out of the specs
	// directory a fix round's commit stages whole. Nothing reads it; it is kept for the person.
	{path: runDir + "{id}-design.unfinished.md", producer: design + "DescendSpent", via: "effect"},
	// The same level's staged spec text, when it differs from the committed text and from the worktree's.
	{path: runDir + "{id}-design.unfinished.staged.md", producer: design + "DescendSpent", via: "effect"},
	// A directory its agent left at the spec path, moved whole.
	{path: runDir + "{id}-design.unfinished.md.dir", producer: design + "DescendSpent", via: "effect"},
	{path: runDir + "promotion-ledger.md", producer: design + "PromoRoundOpen", via: "effect"},
	{path: runDir + "{localEpicId}-promotion-ledger.md", producer: design + "design-local-s1/LocalPromoRoundOpen", via: "effect"},
	// A step-back round's plan record, written before any of its guarded closes.
	{path: runDir + "promo-stepback-root-r{round}.json", producer: design + "PromoStepBack", via: "effect"},
	{path: runDir + "promo-stepback-{localEpicId}-r{round}.json", producer: design + "design-local-s1/LocalStepBack", via: "effect"},
	// The design fix round's plan, the cross-check's conflicts and an unavailable cross-check's note
	// (fix-loop-depth §2): the proposal edge writes the plan, the impasse edge rewrites it.
	{path: runDir + "design-fix-plan.json", producer: design + "FixPropose", via: "effect"},
	{path: runDir + "design-fix-conflicts.md", producer: design + "FixConflicts", via: "effect"},
	{path: runDir + "design-fix-refusals.md", producer: design + "FixImpasse", via: "effect"},
	{path: runDir + "design-fix-cross-check-round-{round}-degraded.md", producer: design + "FixCrossCheck", via: "effect"},
	// The code fix round's work items, plan, conflicts and degraded notes (fix-loop-depth §2, commit 5b):
	// the proposal edge writes the plan, the impasse edge rewrites it.
	{path: runDir + "code-fix-work-items.md", producer: top + "CodeFixWorkItems", via: "effect"},
	{path: runDir + "code-fix-plan.json", producer: top + "CodeFixPropose", via: "effect"},
	{path: runDir + "code-fix-conflicts.md", producer: top + "CodeFixConflicts", via: "effect"},
	{path: runDir + "code-fix-refusals.md", producer: top + "CodeFixImpasse", via: "effect"},
	{path: runDir + "code-fix-plan-round-{round}-degraded.md", producer: top + "CodeFixUnavailable", via: "effect"},
	{path: runDir + "code-fix-cross-check-round-{round}-degraded.md", producer: top + "CodeFixUnavailable", via: "effect"},
	// A degraded design coverage round's note: the report's records read lists it as untested scope.
	{path: runDir + "{epicId}-round-{round}-coverage-degraded.md", producer: design + "CoverageSettled", via: "effect"},
	{path: runDir + "collection.json", producer: top + "ReportCollect", via: "argv", evidence: "--receipt"},
	{path: runDir + "final-readiness.json", producer: top + "ReportInputs", via: "effect"},
	{path: runDir + "status.json", producer: top + "ReportStatusSnapshot", via: "effect", evidence: "status.json"},
	{path: runDir + "coverage-round-{round}-requirements.md", producer: design + "CoverageCanon", via: "effect"},
	{path: runDir + "coverage-round-1-requirements.md", producer: design + "CoverageCanon", via: "effect", evidence: "coverage-round-{round}-requirements.md"},
	{path: runDir + "coverage-round-{round}-review-1.md", producer: design + "CoverageUnion", via: "effect"},
	{path: runDir + "coverage-round-{round}-review-2.md", producer: design + "CoverageUnion", via: "effect"},
	{path: runDir + "coverage-findings-round-{round}.md", producer: design + "CoverageUnion", via: "effect"},
	{path: runDir + "coverage-findings-round-{prevRound}.md", producer: design + "CoverageUnion", via: "effect", evidence: "coverage-findings-round-{round}.md"},
	// coverage-precheck documents an absent ledger in round 1 (its header: "an absent file is no history").
	{path: runDir + "coverage-ledger.md", optional: true},
	{path: runDir + "design-scope-usage-{run}-{checkpoint}.json", producer: design + "ScopeUsage", via: "effect"},
	{path: runDir + "design-scope-proposal.json", producer: design + "ScopeReason", via: "effect"},
	{path: runDir + "kept-brief-declined.json", producer: design + "ScopeSizeRepair", via: "effect"},
	{path: runDir + "parked.json", producer: design + "ScopeBriefPark", via: "effect"},
	{path: runDir + "design-scope-{run}-decisions.jsonl", producer: design + "ScopeStart", via: "effect"},
	{path: runDir + "design-scope-checkpoint.json", producer: design + "ScopeMeasured", via: "effect"},
	{path: runDir + "coverage-scope-request.json", producer: design + "CoverageScope", via: "effect"},
	{path: runDir + "design-scope-decisions.jsonl", producer: design + "CoverageApplyDecision", via: "effect"},
	{path: runDir + "tree-dump.json", producer: design + "Decompose", via: "effect"},
	// The upstream-feedback sources FeedbackFacts observes: each is read when present and
	// its absence is the documented "not recorded" value, so none needs a producer here.
	{path: runDir + "friction.md", optional: true},
	{path: runDir + "metrics.md", optional: true},
	{path: runDir + "findings.json", optional: true},
	// Definition Code has no generated plan; the snapshot reads existing plan
	// ordinals only when present (codeSnapshotScript's [ -f "$plan" ] guard).
	// A legacy coordinator's plan is an external input, never a snapshot output.
	{path: sddDir + "{epic}-plan.md", optional: true},
	{path: runDir + "suite-receipt.json", producer: top + "ReportSweep", via: "artifact", artifact: "suite-receipt"},
	{path: runDir + "dropped-nit-close.txt", producer: top + "finish/FinalizeDroppedNits", via: "effect"},
	{path: runDir + "sweep-repair.json", producer: top + "SweepMeasurementRead", via: "artifact", artifact: "sweep-repair"},
	{path: runDir + "scope-repair.json", producer: top + "ScopeSettleReplacement", via: "artifact", artifact: "scope-repair.json"},
	{path: sddDir + "progress.md", producer: code + "DrainedSnapshot", via: "effect", evidence: "{codeProgressPath}"},
	// The same ledger as superauto spells it (the code-roast settlement reads its merge records).
	{path: "{records}/sdd/{epicId}-plan/progress.md", producer: code + "DrainedSnapshot", via: "effect", evidence: "{codeProgressPath}"},
	// The code ledger as the definitions name it: the records-relative {codeProgressPath} param under {records}.
	{path: runDir + "{codeProgressPath}", producer: code + "DrainedSnapshot", via: "effect", evidence: "{codeProgressPath}"},
	// The code ledger's records beside it and the run's format marker, written by the same
	// snapshot effect through the progress ledger's writer (sw-y7pu 6b1).
	{path: sddDir + "progress.jsonl", producer: code + "DrainedSnapshot", via: "effect", evidence: "progress-ledger.mjs"},
	{path: "{records}/sdd/{epicId}-plan/progress.jsonl", producer: code + "DrainedSnapshot", via: "effect", evidence: "progress-ledger.mjs"},
	{path: runDir + "format.json", producer: code + "DrainedSnapshot", via: "effect"},
	// The plan workspace directory itself (report-status --collect --workspace): the snapshot writers create it.
	{path: strings.TrimSuffix(sddDir, "/"), optional: true},
	// The local design's tree dump, written by the local decompose edge.
	{path: runDir + "{localEpicId}-tree.json", producer: design + "design-local-s1/LocalDecompose", via: "effect"},
	// The Finish sweep writes the kept facts that setCodeBuckets folds into codeBuckets.worktreesKept.
	{path: sddDir + "worktrees-kept-{invocationId}.txt", producer: code + "Finish", via: "effect"},
	{path: sddDir + "task-{id}-brief.md", producer: code + "task/TaskPrepare", via: "effect"},
	{path: sddDir + "task-{id}-diff.patch", producer: code + "task/ReviewPackage", via: "argv"},
	// A red build's output tail for the Rebase agent, written on the BuildCheck red edge.
	{path: sddDir + "task-{id}-build-{head}.log", producer: code + "task/BuildCheck", via: "effect"},
	// The Blocker reads the tail of the task's newest build log by the logs' common prefix (it has no
	// {head} to name one: a task can block before its implementer reports a head). The files are the
	// BuildCheck red edge's, one per head.
	{path: sddDir + "task-{id}-build", producer: code + "task/BuildCheck", via: "effect", evidence: "task-{id}-build-{head}.log"},
	// A blocked Rebase's cause, kept for the Blocker: RebaseCleanup's script writes it to the path in its argv.
	{path: sddDir + "task-{id}-rebase-blocked.txt", producer: code + "task/RebaseCleanup", via: "argv"},
	// The implementer writes its report and the reviewer its review; both prompts bind the path, so the prompt is the evidence.
	// The findings ledger: super-code's RoundEnd writes the round's task-fix disputes on its outgoing edges.
	{path: runDir + superauto.FindingsPath, producer: code + "RoundEnd", via: "effect"},
	{path: sddDir + "task-{id}-report.md", producer: code + "task/Implement", via: "agent"},
	{path: sddDir + "task-{id}-review.md", producer: code + "task/Review", via: "agent"},
}

func TestRunFilesHaveProducers(t *testing.T) {
	if p := fileProducerProblems(wf.Inspect(superauto.Definition()), runFiles); len(p) > 0 {
		t.Error(report(p))
	}
}

// TestContractFailsOnUnproducedFile: the check lists a file whose row is gone,
// a row whose producer does not write its file, and a path a synthetic state
// reads that no row covers; it does not go vacuous.
func TestContractFailsOnUnproducedFile(t *testing.T) {
	view := wf.Inspect(superauto.Definition())
	if n := len(neededPaths(view)); n < 25 {
		t.Fatalf("the walk found %d needed paths, want at least 25", n)
	}
	var without []runFile
	for _, r := range runFiles {
		if r.path != superauto.SpecPath {
			without = append(without, r)
		}
	}
	got := strings.Join(fileProducerProblems(view, without), "\n")
	if !strings.Contains(got, "file "+superauto.SpecPath+" (state ") || !strings.Contains(got, "): no producer") {
		t.Errorf("a removed row was not reported:\n%s", got)
	}

	wrong := slices.Clone(runFiles)
	for i := range wrong {
		if wrong[i].path == runDir+superauto.ReportPath {
			wrong[i].producer = top + "StepKeys"
		}
	}
	if got := strings.Join(fileProducerProblems(view, wrong), "\n"); !strings.Contains(got, "file "+runDir+superauto.ReportPath+": producer "+top+"StepKeys does not write it") {
		t.Errorf("a row naming a producer that does not write its file was not reported:\n%s", got)
	}

	// Dynamic receipt effects must still declare the exact retained artifact.
	wrongArtifact := slices.Clone(runFiles)
	for i := range wrongArtifact {
		if wrongArtifact[i].path == runDir+"suite-receipt.json" {
			wrongArtifact[i].artifact = "unrelated-receipt"
		}
	}
	if got := strings.Join(fileProducerProblems(view, wrongArtifact), "\n"); !strings.Contains(got, "suite-receipt.json: producer "+top+"ReportSweep does not write it") {
		t.Errorf("undeclared receipt artifact accepted: %s", got)
	}

	extra := wf.DefView{Name: "probe", States: []wf.StateView{{Path: "probe/Reader", Kind: "command",
		Observes: []string{"fsx.exists path=\"{records}/never-written.md\""}}}}
	if got := fileProducerProblems(extra, runFiles); len(got) == 0 || !strings.Contains(got[0], "never-written.md (state probe/Reader): no producer") {
		t.Errorf("a synthetic read of an unproduced file was not reported: %q", got)
	}

	// A prompt binding that names a task file by a name its writer does not use
	// (the brief without its .md) is reported.
	bound := wf.DefView{Name: "probe", States: []wf.StateView{{Path: "probe/Triage", Kind: "agent",
		Inputs: []string{"The blocked task's = {workspace}/{integrationWorktree}/" + sddDir + "task-{id}-brief"}}}}
	if got := fileProducerProblems(bound, runFiles); len(got) == 0 || !strings.Contains(got[0], "task-{id}-brief (state probe/Triage): no producer") {
		t.Errorf("a bound task file without a producer was not reported: %q", got)
	}
}

// ---------------------------------------------------------------- stub parity

// parityCase is one invocation whose exit and stdout the stub must give as the
// real script does. {dir} in args is the case's temp directory; files are
// created there first. real marks a script whose header says it writes nothing
// but stdout (or, for the missing-file rows, exits before it writes): those also
// run against the real root when the env is set.
type parityCase struct {
	name     string
	script   string // skill/script
	args     []string
	files    map[string]string
	wantExit int
	stdout   string // regexp the stdout must match, "" for none
	real     bool
}

var parityCases = []parityCase{
	{"coverage-divergence: missing file", "super-design/coverage-divergence", []string{"{dir}/nope.md", "{dir}/nope2.md"}, nil, 2, "", true},
	{"coverage-divergence: well-formed", "super-design/coverage-divergence", []string{"{dir}/a.md", "{dir}/b.md"},
		map[string]string{"a.md": "# no findings\n", "b.md": "# no findings\n"}, 0, `(?m)^findings: 0 → 0\n.*\n^widening: no$`, true},
	{"requirements-tally: missing file", "super-design/requirements-tally", []string{"{dir}/nope.md", "{dir}/nope2.md"}, nil, 2, "", true},
	{"requirements-tally: well-formed", "super-design/requirements-tally", []string{"{dir}/canon.md", "{dir}/review.md"},
		map[string]string{"canon.md": "R1 an outcome\n", "review.md": "requirements:\nR1 → a1\n"}, 0, `(?m)^requirements: 1 · mapped: 1 · unmapped: 0`, true},
	{"step-back-check: missing file", "super-design/step-back-check", []string{"--step-back", "{dir}/nope.md"}, nil, 2, "", true},
	{"step-back-check: well-formed", "super-design/step-back-check", []string{"--step-back", "{dir}/sb.md"},
		map[string]string{"sb.md": stepBackFixture}, 0, `(?m)^ok$`, true},
	{"amend-file-beads: missing file", "super-design/amend-file-beads", []string{"--amend", "{dir}/nope.md"}, nil, 2, "", false},
	{"amend-check: missing file", "super-design/amend-check", []string{"--loop", "design", "--amend", "{dir}/nope.md", "--open", "{dir}/nope2.tsv", "--specs", "{dir}/spec.md"}, nil, 2, "", false},
	{"findings-ledger: missing report", "super-design/findings-ledger", []string{"--loop", "design", "--out", "{dir}/l.md", "--report", "1={dir}/nope.md"}, nil, 2, "", false},
	{"scope-dispositions --project: missing file", "super-auto/scope-dispositions", []string{"--project", "{dir}/nope.md"}, nil, 2, "", true},
	{"report-status: missing run.md", "super-auto/report-status", []string{"{dir}/nope.md"}, nil, 2, "", true},
	{"report-status --collect: missing run.md", "super-auto/report-status", []string{"--collect", "{dir}/nope.md"}, nil, 2, "", true},
	{"report-status --acceptance: missing run.md", "super-auto/report-status", []string{"--acceptance", "{dir}/nope.md"}, nil, 2, "", true},
	{"report-verdict: missing file", "super-code/report-verdict", []string{"{dir}/nope.md"}, nil, 2, "", true},
	{"report-verdict --keys: missing file", "super-code/report-verdict", []string{"--keys", "{dir}/nope.md"}, nil, 2, "", true},
	{"report-verdict: a roast report", "super-code/report-verdict", []string{"{dir}/r.md"},
		map[string]string{"r.md": roastReportFixture}, 0, `(?m)^verdict: clean \(0 nits\)`, true},
	{"report-verdict: an unrecognised file", "super-code/report-verdict", []string{"{dir}/r.md"},
		map[string]string{"r.md": "verdict: not-converged\n"}, 0, `(?m)^verdict: unknown$`, true},
	{"report-verdict --complete: no finding sections", "super-code/report-verdict", []string{"--complete", "--source", "r.md", "{dir}/r.md"},
		map[string]string{"r.md": "super-roast verdict: clean (0 nits)\n"}, 4, "", true},
}

func runParity(t *testing.T, root string, pc parityCase) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range pc.files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	skill, name, _ := strings.Cut(pc.script, "/")
	args := make([]string, len(pc.args))
	for i, a := range pc.args {
		args[i] = strings.ReplaceAll(a, "{dir}", dir)
	}
	stdout, stderr, code := runScript(dir, cleanEnv(dir), filepath.Join(root, skill, "scripts", name), args...)
	if code != pc.wantExit {
		t.Errorf("exit %d, want %d (stdout %q, stderr %q)", code, pc.wantExit, stdout, strings.TrimSpace(stderr))
	}
	if pc.stdout != "" && !regexp.MustCompile(pc.stdout).MatchString(stdout) {
		t.Errorf("stdout %q does not match %s", stdout, pc.stdout)
	}
}

// TestStubParity: the stub rejects what the real scripts reject. A missing input
// file is exit 2 on both; a well-formed one prints the shape the real script
// prints. The same table runs on the real root, for the scripts that write
// nothing but stdout, when the env names it.
func TestStubParity(t *testing.T) {
	t.Run("stub/bound-files", func(t *testing.T) {
		n := 0
		for _, rel := range superauto.BoundSkillFiles() {
			if !stubCarries(rel) {
				continue
			}
			n++
			if _, err := os.Stat(filepath.Join(stubRoot, rel)); err != nil {
				t.Errorf("the definitions bind %s; the stub root lacks it", rel)
			}
		}
		if n < 30 {
			t.Errorf("checked %d bound files, want at least 30", n)
		}
	})
	for _, pc := range parityCases {
		t.Run("stub/"+pc.name, func(t *testing.T) { runParity(t, stubRoot, pc) })
	}
	for _, pc := range parityCases {
		if !pc.real {
			continue
		}
		t.Run("real/"+pc.name, func(t *testing.T) {
			root := testroot.Resolve(t, buildSkillsDir())
			if strings.HasPrefix(pc.script, "super-auto/scope-dispositions") || strings.Contains(pc.script, "report-status") {
				testroot.RequireTools(t, "the real-root parity case", "node")
			}
			runParity(t, root, pc)
		})
	}
}

func TestOmittedFieldsReadsTheScoutSentence(t *testing.T) {
	if got := omittedFields("Be careful. You do not assign severity at all; leave it out entirely."); !slices.Equal(got, []string{"severity"}) {
		t.Errorf("omittedFields on the scout sentence = %v, want [severity]", got)
	}
	if got := omittedFields("do not filter by severity or confidence; downstream stages do that."); len(got) != 0 {
		t.Errorf("omittedFields on a filter sentence = %v, want none", got)
	}
}

func TestRequiredFieldsWalksNesting(t *testing.T) {
	type inner struct {
		A string `json:"a"`
		B string `json:"b,omitempty"`
	}
	type emb struct {
		E string `json:"e"`
	}
	type outer struct {
		emb
		X     string  `json:"x"`
		Y     string  `json:"y,omitzero"`
		Items []inner `json:"items"`
		Skip  string  `json:"-"`
	}
	got := requiredFields(reflect.TypeFor[outer]())
	slices.Sort(got)
	if want := []string{"a", "e", "items", "x"}; !slices.Equal(got, want) {
		t.Errorf("requiredFields = %v, want %v", got, want)
	}
}

// TestStubTemplatesAreTheRealOnes: a typed template is checked when its state
// issues, so the stub root carries the real .tmpl.md bytes; this fails when a
// real template changes without its stub copy.
func TestStubTemplatesAreTheRealOnes(t *testing.T) {
	root := realRootOrSkip(t)
	stubs, err := filepath.Glob(filepath.Join(stubRoot, "*", "*.tmpl.md"))
	if err != nil {
		t.Fatal(err)
	}
	more, _ := filepath.Glob(filepath.Join(stubRoot, "*.tmpl.md"))
	stubs = append(stubs, more...)
	if len(stubs) == 0 {
		t.Fatal("the stub root holds no typed template")
	}
	for _, stub := range stubs {
		rel, _ := filepath.Rel(stubRoot, stub)
		if readAll(stub) != readAll(filepath.Join(root, rel)) {
			t.Errorf("%s differs from the real template: copy skills/%s into testdata/skills", rel, rel)
		}
	}
}
