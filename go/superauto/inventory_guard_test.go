package superauto

import (
	"bufio"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Inventory completeness guard (design roast r1: f11, f53, f54, f67).
//
// The rule: an inventory is a repo search over every text that names the thing
// (Go definitions, prompts, skills, scripts, eval oracle, testdata mirrors,
// stub-contract tests), and a guard fails on any instance the inventory missed,
// now or later. The three guards below therefore search; none lists instances.
//
//	(a) parsed agent steps   walk every definition (wf.Inspect) and derive which agent
//	                         steps feed a parser from the graph itself
//	(b) record paths         scan go/, skills/ and tests/ for the literal run-record
//	                         and SDD-workspace paths
//	(c) report-verdict       scan definitions, skills, the eval oracle and the eval
//	                         testdata for report-verdict used on a converted kind
//
// A new parsed step, record path or parser caller is covered without editing
// this file: (a) finds the new step in the definitions, (b) and (c) find the new
// text by walking the tree. The only edits this file ever needs are the ones
// that say something is allowed: an entry in literalPathAllowlist (with its
// reason) when a new text legitimately names a record path, or a kind added to
// convertedKinds when a kind stops being read from a rendered report.

// repoRoot is the repository root as seen from this package's directory.
const guardRepoRoot = "../.."

// ------------------------------------------------------------------------ (a)

// guardOutputOfReaders scans the definitions' Go source (go/superauto, tests
// excluded) for wf.OutputOf(c, x) and returns the input type name of every agent
// x that is read that way. Most results are read in route and compute closures,
// which the graph cannot see, so the source is the only place those readers
// exist. An agent's state name is its input type: `x := wf.NewAgent[In, Out](d)`
// declares the step In.
func guardOutputOfReaders(t *testing.T, root string) map[string]bool {
	t.Helper()
	decl := regexp.MustCompile(`(\w+)\s*:?=\s*wf\.NewAgent\[\s*(\w+)\s*,\s*\w+\s*\]`)
	read := regexp.MustCompile(`wf\.OutputOf\(\s*\w+\s*,\s*(\w+)\s*\)`)
	varIn := map[string]string{} // variable -> agent input type
	readVars := map[string]bool{}
	guardFiles(t, root, []string{"go/superauto"}, func(rel string, lines []string) {
		if strings.HasSuffix(rel, "_test.go") || !strings.HasSuffix(rel, ".go") || strings.Count(rel, "/") != 2 {
			return
		}
		for _, l := range lines {
			for _, m := range decl.FindAllStringSubmatch(l, -1) {
				varIn[m[1]] = m[2]
			}
			for _, m := range read.FindAllStringSubmatch(l, -1) {
				readVars[m[1]] = true
			}
		}
	})
	out := map[string]bool{}
	for v := range readVars {
		if in := varIn[v]; in != "" {
			out[in] = true
		}
	}
	return out
}

// guardParsedAgents returns the agent steps of v (and of every descendant
// definition) whose output a later step reads, as "def/Step" lines in examined,
// and in bad the ones that lack what the reader needs.
//
// A reader is found two ways. In the graph: a non-agent, non-terminal state that
// takes the agent's output as `out <Step>` input or consumes an artifact the
// agent produces; that reader parses the submitted text, so the step needs a
// declared result type and a wf.Checkf submission Check. In the source:
// outputOf names agents whose typed result a closure reads with wf.OutputOf; the
// JSON decode into the declared type is that reader's schema, so the step needs
// the declared result type. A terminal naming an artifact only reports where it
// is, and an agent reading another agent's output is a prompt input; neither
// counts. A step with no result type lets a malformed submission reach the
// reader, which is the failure III1 closes.
func guardParsedAgents(v wf.DefView, outputOf map[string]bool) (bad, examined []string) {
	var walk func(wf.DefView)
	walk = func(d wf.DefView) {
		agents := map[string]wf.StateView{}
		producer := map[string]string{}
		for _, s := range d.States {
			if s.Kind != "agent" {
				continue
			}
			agents[s.Name] = s
			for _, a := range s.Produces {
				producer[a] = s.Name
			}
		}
		parsed := map[string]string{} // agent step -> the state that reads it
		for _, s := range d.States {
			if s.Kind == "agent" || s.Kind == "terminal" {
				continue
			}
			for _, in := range slices.Concat(s.Inputs, s.Consumes) {
				f := strings.Fields(in)
				switch {
				case len(f) >= 2 && f[0] == "out" && agents[f[1]].Name != "":
					parsed[f[1]] = s.Name
				case len(f) >= 2 && f[0] == "artifact" && producer[f[1]] != "":
					parsed[producer[f[1]]] = s.Name
				case len(f) == 1 && producer[f[0]] != "":
					parsed[producer[f[0]]] = s.Name
				}
			}
		}
		for name := range agents {
			if outputOf[name] && parsed[name] == "" {
				parsed[name] = "a wf.OutputOf reader"
			}
		}
		for name, reader := range parsed {
			s := agents[name]
			examined = append(examined, d.Name+"/"+name)
			graphRead := reader != "a wf.OutputOf reader"
			if s.Output == "" || (graphRead && len(s.Checks) == 0) {
				bad = append(bad, d.Name+"/"+name+" (output "+quoteOrNone(s.Output)+", checks "+
					strings.Join(s.Checks, ",")+") is read by "+reader+" but has no declared result type with a Check")
			}
		}
		for _, c := range d.Children {
			walk(c)
		}
	}
	walk(v)
	slices.Sort(bad)
	slices.Sort(examined)
	return slices.Compact(bad), slices.Compact(examined)
}

func quoteOrNone(s string) string {
	if s == "" {
		return "none"
	}
	return s
}

func TestInventoryGuardParsedAgentsHaveResultChecks(t *testing.T) {
	t.Parallel()
	bad, examined := guardParsedAgents(topView(t), guardOutputOfReaders(t, guardRepoRoot))
	if len(bad) != 0 {
		t.Errorf("agent steps whose output a later step reads lack a result type or Check:\n%s", strings.Join(bad, "\n"))
	}
	// Non-vacuity: the guard must have examined the consumed steps it exists
	// for, including a wf.OutputOf reader in code.go.
	if len(examined) == 0 {
		t.Fatal("the guard examined no consumed agent step: it would be vacuous")
	}
	for _, want := range []string{"superauto/StepBackAgent", "superauto/ScopeAgent", "super-code/FinalRev", "task/Implement"} {
		if !slices.Contains(examined, want) {
			t.Errorf("the guard never examined %s (examined %v): it would be blind to it", want, examined)
		}
	}
}

func TestInventoryGuardOutputOfReaders(t *testing.T) {
	t.Parallel()
	root := guardPlant(t, map[string]string{
		"go/superauto/a.go":      "var ag = wf.NewAgent[InA, OutA](d)\nx := wf.OutputOf(c, ag)\nvar st *wf.Agent[InB, OutB]\nst = wf.NewAgent[InB, OutB](d)\ny := wf.OutputOf(c, st)\nz := wf.NewAgent[InC, OutC](d)\n",
		"go/superauto/a_test.go": "q := wf.NewAgent[InT, OutT](d)\nwf.OutputOf(c, q)\n",
	})
	got := guardOutputOfReaders(t, root)
	if len(got) != 2 || !got["InA"] || !got["InB"] {
		t.Errorf("readers %v, want exactly InA and InB", got)
	}
}

func TestInventoryGuardParsedAgentsFixture(t *testing.T) {
	t.Parallel()
	fixture := func(output string, checks []string, reader wf.StateView) wf.DefView {
		return wf.DefView{Name: "fx", States: []wf.StateView{
			{Name: "Agent", Kind: "agent", Output: output, Checks: checks, Produces: []string{"art"}},
			reader,
		}}
	}
	byOut := wf.StateView{Name: "Parse", Kind: "compute", Inputs: []string{"out Agent as X"}}
	byArtifact := wf.StateView{Name: "Parse", Kind: "command", Consumes: []string{"art"}}
	none := map[string]bool{}
	for name, tc := range map[string]struct {
		def      wf.DefView
		outputOf map[string]bool
		want     int
	}{
		"out consumer, no check":      {fixture("T", nil, byOut), none, 1},
		"artifact consumer, no check": {fixture("T", nil, byArtifact), none, 1},
		"no output type":              {fixture("", []string{"c"}, byOut), none, 1},
		"checked and typed":           {fixture("T", []string{"c"}, byOut), none, 0},
		"terminal only names it":      {fixture("T", nil, wf.StateView{Name: "Done", Kind: "terminal", Consumes: []string{"art"}}), none, 0},
		"agent reading agent":         {fixture("T", nil, wf.StateView{Name: "Next", Kind: "agent", Inputs: []string{"out Agent"}}), none, 0},
		"OutputOf reader, untyped":    {fixture("", nil, wf.StateView{Name: "Done", Kind: "terminal"}), map[string]bool{"Agent": true}, 1},
		"OutputOf reader, typed":      {fixture("T", nil, wf.StateView{Name: "Done", Kind: "terminal"}), map[string]bool{"Agent": true}, 0},
	} {
		if got, _ := guardParsedAgents(tc.def, tc.outputOf); len(got) != tc.want {
			t.Errorf("%s: %d violations %v, want %d", name, len(got), got, tc.want)
		}
	}
	// A violation in a child definition is found too.
	parent := wf.DefView{Name: "p", Children: []wf.DefView{fixture("T", nil, byOut)}}
	if got, _ := guardParsedAgents(parent, none); len(got) != 1 || !strings.Contains(got[0], "fx/Agent") {
		t.Errorf("child definition violation: %v", got)
	}
}

// ------------------------------------------------------------------------ (b)

// literalPaths are the run-record and SDD-workspace locations definitions must
// reach through {records} and the workspace parameters, never as literals.
var literalPaths = []string{"docs/superpowers/runs/", ".superpowers/sdd"}

// literalPathAllowance says why a text may name a literal record path. glob is
// matched against the repo-relative slash path ("/**" suffix: the whole
// subtree); contains, when set, narrows the allowance to lines holding it.
type literalPathAllowance struct{ glob, contains, why string }

// literalPathAllowlist is the explicit allowlist of (b). ReviewExcludes is
// allowed by its own definition line; everything else is named here with a
// reason. A hit outside this list fails the guard.
var literalPathAllowlist = []literalPathAllowance{
	// Definitions: product source that is not a test.
	{"go/superauto/contracts.go", "var ReviewExcludes", "the one review-exclusion set"},
	{"go/superauto/entries.go", "context-preflight", "I2 legacy check: run.md path handed to context-preflight"},
	{"go/superauto/superauto.go", "context-preflight", "I2 legacy check: run.md path handed to context-preflight"},

	// Tests asserting that these locations are excluded from review or
	// reported as they are.
	{"go/evals/tinycalc/offline_test.go", "", "asserts the offline run writes no run-record file into the diff"},
	{"go/superauto/code_acceptance_test.go", "", "legacy workspace review path in an acceptance fixture"},
	{"go/superauto/contracts_test.go", "", "renderings of ReviewExcludes"},
	{"go/superauto/inventory_guard_test.go", "", "this guard: its own patterns and planted fixtures"},
	{"go/superauto/readiness_wire_test.go", "", "a finding on an excluded run record"},
	{"go/superauto/report_test.go", "", "the review scope line and excluded findings"},
	{"go/superauto/review_scope_test.go", "", "review scope exclusion"},
	{"go/superauto/suite_identity_test.go", "", "excluded path in a suite identity fixture"},
	{"go/superauto/suite_test.go", "", "excluded path in a suite fixture"},
	{"go/superauto/sweep_repair_test.go", "", "excluded path in a sweep repair fixture"},
	{"go/superauto/testdata/checker/*/*.json", "", "harvested outputs preserve original run paths"},
	{"go/superauto/testdata/spw-tc4/**", "", "recorded report input naming excluded paths"},
	{"go/superauto/testdata/prompt-ab/**", "", "prompt A/B fixtures, captures and recorded replies keep the fixture run's record paths"},
	{"tests/**/test-*.sh", "", "shell tests of the legacy SDD and super-code scripts"},
	{"tests/**/*.mjs", "", "script tests of the legacy SDD and super-code scripts"},
	{"tests/super-code/fixtures/**", "", "recorded fixtures of the legacy scripts"},
	{"tests/super-code/replay-harness.mjs", "", "replay harness of the legacy coordinator"},
	{"tests/super-design/key-abstractions-eval/README.md", "", "eval notes on a recorded run"},
	{"tests/super-design/requirement-baseline-eval/**", "", "recorded eval runs and their renderer"},

	// Skill text and scripts that describe or implement the legacy SDD
	// workspace and the committed run directory, which are not re-rooted.
	{"skills/subagent-driven-development/**", "", "the SDD workspace itself: .superpowers/sdd is its location"},
	{"skills/super-code/coordinator.js", "", "the legacy coordinator's SDD workspace"},
	{"skills/super-code/coordinator-workflow.md", "", "the legacy coordinator's SDD workspace"},
	{"skills/super-code/MAINTENANCE.md", "", "maintenance history of the legacy coordinator"},
	{"skills/super-code/final-review-prompt.md", "", "states the review scope exclusion"},
	{"skills/super-design/MAINTENANCE.md", "", "maintenance history naming past run directories"},
	{"skills/super-auto/resume.md", "", "resume of a committed run directory"},
	{"skills/super-auto/run-state.md", "", "run.md grammar and its worked examples"},
}

func (a literalPathAllowance) allows(rel, line string) bool {
	if dir, ok := strings.CutSuffix(a.glob, "/**"); ok {
		if rel != dir && !strings.HasPrefix(rel, dir+"/") {
			return false
		}
	} else if ok, _ := guardGlob(a.glob, rel); !ok {
		return false
	}
	return a.contains == "" || strings.Contains(line, a.contains)
}

// guardGlob is path.Match where a "**" segment spans any number of directories.
func guardGlob(pattern, name string) (bool, error) {
	return globSegs(strings.Split(pattern, "/"), strings.Split(name, "/")), nil
}

func globSegs(pat, name []string) bool {
	if len(pat) == 0 {
		return len(name) == 0
	}
	if pat[0] == "**" {
		for i := 0; i <= len(name); i++ {
			if globSegs(pat[1:], name[i:]) {
				return true
			}
		}
		return false
	}
	if len(name) == 0 {
		return false
	}
	if ok, _ := path.Match(pat[0], name[0]); !ok {
		return false
	}
	return globSegs(pat[1:], name[1:])
}

// guardFiles calls fn for every text file under root's go/, skills/ and tests/
// (rel is the slash path from root). Binary files, the git-ignored engine link
// and node_modules are skipped.
func guardFiles(t *testing.T, root string, dirs []string, fn func(rel string, lines []string)) {
	t.Helper()
	for _, top := range dirs {
		err := filepath.WalkDir(filepath.Join(root, top), func(p string, d fs.DirEntry, err error) error {
			if err != nil {
				if os.IsNotExist(err) {
					return nil
				}
				return err
			}
			if d.IsDir() {
				if d.Name() == ".engine" || d.Name() == "node_modules" || d.Name() == ".git" {
					return filepath.SkipDir
				}
				return nil
			}
			if !d.Type().IsRegular() {
				return nil
			}
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if !utf8.Valid(b) || strings.IndexByte(string(b), 0) >= 0 {
				return nil
			}
			rel, _ := filepath.Rel(root, p)
			var lines []string
			sc := bufio.NewScanner(strings.NewReader(string(b)))
			sc.Buffer(make([]byte, 1<<20), 1<<26)
			for sc.Scan() {
				lines = append(lines, sc.Text())
			}
			fn(filepath.ToSlash(rel), lines)
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", top, err)
		}
	}
}

// guardLiteralPaths returns one line per text line under root that names a
// literal record path and is not allowed.
func guardLiteralPaths(t *testing.T, root string) []string {
	t.Helper()
	var bad []string
	guardFiles(t, root, []string{"go", "skills", "tests"}, func(rel string, lines []string) {
		for i, line := range lines {
			if !slices.ContainsFunc(literalPaths, func(p string) bool { return strings.Contains(line, p) }) {
				continue
			}
			if slices.ContainsFunc(literalPathAllowlist, func(a literalPathAllowance) bool { return a.allows(rel, line) }) {
				continue
			}
			bad = append(bad, rel+":"+strconv.Itoa(i+1)+": "+strings.TrimSpace(line))
		}
	})
	return bad
}

// guardPlant writes files (repo-relative path -> content) into a fresh root.
func guardPlant(t *testing.T, files map[string]string) string {
	t.Helper()
	root := t.TempDir()
	for rel, content := range files {
		p := filepath.Join(root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return root
}

func TestInventoryGuardNoLiteralRecordPaths(t *testing.T) {
	t.Parallel()
	if bad := guardLiteralPaths(t, guardRepoRoot); len(bad) != 0 {
		t.Errorf("literal record paths outside ReviewExcludes, the I2 legacy check and the allowlist:\n%s", strings.Join(bad, "\n"))
	}
}

func TestInventoryGuardLiteralRecordPathsPlanted(t *testing.T) {
	t.Parallel()
	root := guardPlant(t, map[string]string{
		"go/superauto/newdef.go":      "var p = \"{repo}/docs/superpowers/runs/{slug}/x.md\"\n",
		"skills/newskill/scripts/run": "echo .superpowers/sdd/plan\n",
		"tests/newthing/check.sh":     "cat docs/superpowers/runs/a\n",
		// Allowed: the I2 line, and an allowlisted legacy skill.
		"go/superauto/entries.go":                            "x(\"context-preflight\", \"{repo}/docs/superpowers/runs/{slug}/run.md\")\n",
		"skills/subagent-driven-development/a.md":            "see .superpowers/sdd/\n",
		"go/superauto/superauto.go":                          "// no literal here\n",
		"tests/super-code/fixtures/rv/recorded.md":           "docs/superpowers/runs/old\n",
		"go/superauto/testdata/checker/kept-run/output.json": "docs/superpowers/runs/old\n",
		"go/superauto/testdata/checker/kept-run/newdef.go":   "var p = \"docs/superpowers/runs/new\"\n",
		// Not allowed: the same file as an allowed one, on a line the allowance does not cover.
		"go/superauto/contracts.go": "var ReviewExcludes = []string{\"docs/superpowers/runs/**\"}\nvar other = \"docs/superpowers/runs/z\"\n",
	})
	got := guardLiteralPaths(t, root)
	want := []string{
		"go/superauto/contracts.go:2:",
		"go/superauto/newdef.go:1:",
		"go/superauto/testdata/checker/kept-run/newdef.go:1:",
		"skills/newskill/scripts/run:1:",
		"tests/newthing/check.sh:1:",
	}
	if len(got) != len(want) {
		t.Fatalf("violations %v, want one for each of %v", got, want)
	}
	for _, w := range want {
		if !slices.ContainsFunc(got, func(g string) bool { return strings.HasPrefix(g, w) }) {
			t.Errorf("planted hit %s not reported in %v", w, got)
		}
	}
}

// ------------------------------------------------------------------------ (c)

// convertedKinds are the report kinds whose agent now returns a typed result, so
// nothing may read them from a rendered report with report-verdict. Add a kind
// here when its last rendered-report reader is converted: the guard then lists
// every remaining caller. The roast and final-review kinds are not converted
// for the readers named in results.go (the super-code coordinator, findings-ledger
// --keys, report-status --collect), so they are not listed.
var convertedKinds = []string{"step-back", "stepback", "scope-dispositions"}

var reportVerdictIdent = regexp.MustCompile(`\bReportVerdict`)

// guardReportVerdictDirs are the places report-verdict can be invoked from:
// definitions (go/superauto, tests excluded), skill text and scripts, the eval
// oracle and the eval testdata mirrors.
var guardReportVerdictDirs = []string{"go/superauto", "go/evals/oracle", "go/evals/testdata", "skills"}

// isGuardComment reports whether a line of the file rel is commentary: a code
// comment in a .go file or a script comment in a script. Markdown has no
// comment lines: "#" is a heading and "*" a bullet there, and skill text is
// exactly where a coordinator is told to call report-verdict.
func isGuardComment(rel, line string) bool {
	if strings.HasSuffix(rel, ".md") {
		return false
	}
	l := strings.TrimSpace(line)
	if strings.HasSuffix(rel, ".go") {
		return strings.HasPrefix(l, "//") || strings.HasPrefix(l, "/*") || strings.HasPrefix(l, "*")
	}
	return strings.HasPrefix(l, "#") || strings.HasPrefix(l, "//") || strings.HasPrefix(l, "*") || strings.HasPrefix(l, "/*")
}

// guardReportVerdict returns one line per use of report-verdict for a converted
// kind under root:
//   - a non-comment line naming report-verdict and a converted kind, anywhere in
//     the searched texts;
//   - a recogniser for a converted kind inside report-verdict or its testdata
//     mirror (a non-comment line naming the kind);
//   - any non-comment mention of report-verdict (or its Go registry values) in
//     a definition other than scripts.go: definitions read typed results.
func guardReportVerdict(t *testing.T, root string) []string {
	t.Helper()
	var bad []string
	guardFiles(t, root, guardReportVerdictDirs, func(rel string, lines []string) {
		if strings.HasPrefix(rel, "go/superauto/") && strings.HasSuffix(rel, "_test.go") {
			return // tests of the definitions are not invokers; the guard itself plants fixtures
		}
		if strings.HasPrefix(rel, "go/superauto/testdata/scope-grader/") {
			return // frozen grader recordings provide fixture data, not invocations
		}
		base := path.Base(rel)
		isScript := strings.HasPrefix(base, "report-verdict")
		isDefinition := strings.HasPrefix(rel, "go/superauto/") && strings.HasSuffix(rel, ".go") &&
			!strings.HasSuffix(rel, "_test.go") && !strings.Contains(rel[len("go/superauto/"):], "/")
		for i, line := range lines {
			if isGuardComment(rel, line) {
				continue
			}
			lower := strings.ToLower(line)
			kind := ""
			for _, k := range convertedKinds {
				if strings.Contains(lower, k) {
					kind = k
					break
				}
			}
			at := rel + ":" + strconv.Itoa(i+1) + ": "
			switch {
			case isScript && kind != "":
				bad = append(bad, at+"report-verdict recognises converted kind "+kind+": "+strings.TrimSpace(line))
			case !isScript && kind != "" && strings.Contains(lower, "report-verdict"):
				bad = append(bad, at+"report-verdict invoked for converted kind "+kind+": "+strings.TrimSpace(line))
			case isDefinition && rel != "go/superauto/scripts.go" &&
				(strings.Contains(line, "report-verdict") || reportVerdictIdent.MatchString(line)):
				bad = append(bad, at+"a definition reads a rendered report with report-verdict: "+strings.TrimSpace(line))
			}
		}
	})
	return bad
}

func TestInventoryGuardNoReportVerdictForConvertedKinds(t *testing.T) {
	t.Parallel()
	if bad := guardReportVerdict(t, guardRepoRoot); len(bad) != 0 {
		t.Errorf("report-verdict used for a converted kind (read the typed result instead):\n%s", strings.Join(bad, "\n"))
	}
	// Non-vacuity: the search reads the scripts, their testdata mirror and both
	// coordinator cards, even when their text uses only typed results.
	seen := map[string]bool{}
	guardFiles(t, guardRepoRoot, guardReportVerdictDirs, func(rel string, lines []string) {
		seen[rel] = len(lines) > 0
	})
	for _, want := range []string{
		"skills/super-code/scripts/report-verdict",
		"skills/super-auto/scripts/report-status",
		"skills/super-design/scripts/findings-ledger",
		"skills/super-code/coordinator-card.md",
		"skills/super-code/coordinator-legacy-card.md",
		"go/evals/testdata/skills/super-code/scripts/report-verdict",
	} {
		if !seen[want] {
			t.Errorf("the search never read %s: the guard would be blind to it", want)
		}
	}
}

func TestInventoryGuardReportVerdictPlanted(t *testing.T) {
	t.Parallel()
	call := "bash \"$SCRIPTS/report-verdict\" --keys step-back.md\n"
	for name, files := range map[string]map[string]string{
		"skills script":        {"skills/super-auto/scripts/new-check": call},
		"report-status":        {"skills/super-auto/scripts/report-status": "const k=cp.spawnSync('bash',[rv,'--keys',stepBack])// step-back\nconst x=\"report-verdict step-back\"\n"},
		"findings-ledger":      {"skills/super-design/scripts/findings-ledger": call},
		"skill-driver text":    {"skills/super-code/coordinator-card.md": "- Read the step-back through `report-verdict <file>`.\n"},
		"markdown * bullet":    {"skills/super-code/coordinator-card.md": "* Read the step-back with report-verdict <file>.\n"},
		"markdown # heading":   {"skills/super-auto/notes.md": "# report-verdict on the step-back\n"},
		"eval oracle":          {"go/evals/oracle/tinycalc.go": "var s = \"report-verdict --keys step-back\"\n"},
		"eval testdata":        {"go/evals/testdata/skills/super-design/scripts/x": call},
		"recogniser in script": {"skills/super-code/scripts/report-verdict": "if grep -q '^step-back verdict' \"$f\"; then kind=step-back; fi\n"},
		"recogniser in mirror": {"go/evals/testdata/skills/super-code/scripts/report-verdict-runtime": "kind=step-back\n"},
		"definition":           {"go/superauto/newdef.go": "var rv = ReportVerdict\n"},
	} {
		if got := guardReportVerdict(t, guardPlant(t, files)); len(got) == 0 {
			t.Errorf("%s: planted report-verdict use for a converted kind was not reported", name)
		}
	}
	// Allowed: a roast or final-review report through report-verdict, the
	// script's own header comment, the Go registry and a test.
	clean := guardPlant(t, map[string]string{
		"skills/super-code/coordinator-card.md":        "- `report-verdict <file>`: a child or roast report's verdict.\n",
		"skills/super-code/scripts/report-verdict":     "# The step-back kind is not recognised any more.\nkind=roast\n",
		"go/superauto/scripts.go":                      "var ReportVerdict = Script{Name: \"report-verdict\"}\n",
		"go/superauto/results.go":                      "// report-verdict, step-back: comment only\n",
		"go/superauto/new_test.go":                     "const s = \"report-verdict\"\n",
		"go/evals/oracle/tinycalc.go":                  "var s = \"step-back sample\"\n",
		"go/evals/testdata/skills/x/scripts/step-back": "echo step-back\n",
	})
	if got := guardReportVerdict(t, clean); len(got) != 0 {
		t.Errorf("allowed uses reported: %v", got)
	}
}
