package oracle

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/verify"
)

// runWorktree is the run's integration worktree, relative to Env.Dir.
const runWorktree = ".worktrees/super-auto/tinycalc"

// TinyCalc returns the scripted answers of the tinycalc eval: the prescribed
// beads, the prescribed code and tests, and a schema-valid submission for every
// agent instruction super-auto issues, keyed by qualified state. The bead
// titles, the edge and the function names come from exp.
func TinyCalc(exp verify.Expectation) Table {
	a := tinycalc{exp: exp}
	ans := map[string]Answer{
		"super-design/RootBrainstorm":  a.rootBrainstorm,
		"super-design/KeyAbs":          a.keyAbs,
		"super-design/Decompose":       a.decompose,
		"super-design/PromoReview":     a.fixed(map[string]any{"status": "complete"}),
		"super-design/Descend":         a.fixed(map[string]any{"status": "done"}),
		"super-design/CoverageCanon":   a.coverageCanon,
		"super-design/CoverageReview":  a.coverageReview,
		"super-design/CoverageReview2": a.coverageReview,
		"super-design/CoverageUnion":   a.coverageUnion,
		"super-design/CoverageApply":   a.fixed(map[string]any{"treeChanged": false, "degraded": false}),
		"super-design/Step1":           a.stepBack,
		"super-design/Fix":             a.fixed(map[string]any{"fixed": true}),
		"super-design/GraphJudge":      a.fixed(nil),
		"super-code/task/Implement":    a.implement,
		"super-code/task/Review":       a.review,
		"super-code/task/Rebase":       a.rebase,
		"super-code/FinalRev":          a.finalReview,
		"super-code/Sweep":             a.sweep, // supercode only: superauto defers the sweep
		"StepBackAgent":                a.stepBack,
		"ScopeAgent":                   a.scope,
		"ReportDraft":                  a.reportDraft,
		"finish/UpstreamFeedback":      a.fixed(map[string]any{"draft-title": "tinycalc eval: no feedback", "draft-body": "The offline eval found nothing to report."}),
	}
	a.roast(ans, "super-design/super-roast", true)
	a.roast(ans, "super-roast", false)
	ans["super-roast/RoastAssembler"] = a.assembler // PR mode only: a design roast assembles nothing
	return Table{Answers: ans, Gates: map[string]string{"finish/Menu": "keep"}}
}

// roast adds the answers of one super-roast run mounted at prefix. Triage
// answers as triage-prompt.md prescribes: a design roast names the domain the
// live run found, a PR roast activates nothing. Every scout returns one finding,
// the deduper groups the pool into one, the panel's seats REJECT it, and the reporter writes
// a findings-free report.
func (a tinycalc) roast(ans map[string]Answer, prefix string, design bool) {
	domains := []string{}
	if design {
		domains = []string{"integer-arithmetic"}
	}
	ans[prefix+"/RoastTriage"] = a.fixed(map[string]any{"lanes": []string{}, "domains": domains})
	ans[prefix+"/super-roast-core-scout/RoastScoutRun"] = a.scout
	ans[prefix+"/super-roast-extra-scout/RoastScoutRun"] = a.scout
	ans[prefix+"/RoastDedupe"] = a.dedupe
	ans[prefix+"/super-roast-judge-panel/super-roast-judge-seat/RoastSeatJudge"] = a.seat
	ans[prefix+"/RoastReporter"] = a.reporter
}

// scout follows the scout prompts' "Required structured output", which tells
// scouts to leave severity out: one finding with a claim, location, category,
// external and evidence, and no id and no severity.
func (a tinycalc) scout(in wf.Instruction, _ Env) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"findings": []map[string]any{{
		"claim": "the oracle's scripted finding", "location": "calc.go", "category": "oracle",
		"external": false, "evidence": "scripted by the offline oracle",
	}}})
}

// dedupe follows the dedupe prompt's output contract: one group of every raw
// id (integers, as FINDINGS_JSON numbers them) with a suggested severity and a
// rank, or no groups for an empty pool.
func (a tinycalc) dedupe(in wf.Instruction, _ Env) (json.RawMessage, error) {
	var pool []struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool); err != nil {
		return nil, fmt.Errorf("FINDINGS_JSON: %w", err)
	}
	ids := []int{}
	for _, f := range pool {
		ids = append(ids, f.ID)
	}
	if len(ids) == 0 {
		return json.Marshal(map[string]any{"groups": []any{}})
	}
	return json.Marshal(map[string]any{"groups": []map[string]any{{"ids": ids, "suggestedSeverity": "Should-fix", "rank": 1}}})
}

// seat follows the judge seat prompt's output contract and refutes, so no
// finding is confirmed and no Blocking is counted. It needs the claim and the
// evidence the prompt verifies: a finding without them is an error.
func (a tinycalc) seat(in wf.Instruction, _ Env) (json.RawMessage, error) {
	var s struct {
		Finding struct{ Claim, Evidence string }
	}
	if err := json.Unmarshal([]byte(in.Inputs["FINDING_JSON"]), &s); err != nil {
		return nil, fmt.Errorf("FINDING_JSON: %w", err)
	}
	if s.Finding.Claim == "" || s.Finding.Evidence == "" {
		return nil, fmt.Errorf("FINDING_JSON carries no claim or evidence: %s", in.Inputs["FINDING_JSON"])
	}
	return json.Marshal(map[string]any{"verdict": "REJECT", "severity": "FYI", "evidence": "the oracle refutes its scripted finding"})
}

type tinycalc struct{ exp verify.Expectation }

var (
	assemblePathRE = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+-assemble\.md`)
	assembleDirRE  = regexp.MustCompile(`(?m)^dir: (\S+)$`)
	outDirRE       = regexp.MustCompile(`\[OUT_DIR\] = ([^;]+);`)
	worktreeRE     = regexp.MustCompile(`\[WORKTREE\] = ([^;]+);`)
	reviewInputsRE = regexp.MustCompile(`\[REVIEW_INPUTS\] = (.+?); \[LEDGER\]`)
	sizeScriptRE   = regexp.MustCompile(`\[ASSEMBLED_SIZE\] = (.+?); \[REVIEW_INPUTS\]`)
	thresholdRE    = regexp.MustCompile(`\[THRESHOLD\] = (\d+)`)
	fitsRE         = regexp.MustCompile(`(?m)^fits: (.+)$`)
)

// assembler is the mechanical agent: it reads the text file its instruction
// names and does what it says. A real dispatch-text names the assembler
// prompt's parameters; the agent runs the selection command and the size
// script it is given, writes the digest and relays the size script's result. The
// stub's text names only the directory its stub wrote.
func (a tinycalc) assembler(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := assemblePathRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no assembly text path in the assembler instruction")
	}
	text, err := os.ReadFile(filepath.Join(a.wt(env), path))
	if err != nil {
		return nil, err
	}
	if m := assembleDirRE.FindSubmatch(text); m != nil {
		return reply(in, map[string]any{"dir": string(m[1]), "exit": 0, "fits": "yes", "cause": ""})
	}
	param := func(re *regexp.Regexp, name string) (string, error) {
		m := re.FindSubmatch(text)
		if m == nil {
			return "", fmt.Errorf("%s names no %s", path, name)
		}
		return strings.TrimSpace(string(m[1])), nil
	}
	outDir, err := param(outDirRE, "OUT_DIR")
	if err != nil {
		return nil, err
	}
	worktree, err := param(worktreeRE, "WORKTREE")
	if err != nil {
		return nil, err
	}
	selection, err := param(reviewInputsRE, "REVIEW_INPUTS")
	if err != nil {
		return nil, err
	}
	size, err := param(sizeScriptRE, "ASSEMBLED_SIZE")
	if err != nil {
		return nil, err
	}
	threshold, err := param(thresholdRE, "THRESHOLD")
	if err != nil {
		return nil, err
	}
	// Steps 1 and 2: empty the instance directory, run the selection command once.
	if out, err := run(worktree, "bash", "-c", "rm -rf \"$1\" && mkdir -p \"$1/slices\"", "assemble", outDir); err != nil {
		return nil, fmt.Errorf("%s: %w", out, err)
	}
	if out, err := run(worktree, "bash", "-c", selection); err != nil {
		return reply(in, map[string]any{"dir": outDir, "exit": 2, "fits": "unavailable", "cause": "review input selection: " + out})
	}
	// Step 3: the digest, one heading per section; the diffstat section is the file the selection wrote.
	digest := "## diffstat\n" + readOr(filepath.Join(outDir, "diffstat.txt"), "none") + "\n"
	if err := os.WriteFile(filepath.Join(outDir, "digest.md"), []byte(digest), 0o644); err != nil {
		return nil, err
	}
	// Steps 6 and 7: the size script's last run is relayed, whatever its exit.
	cmd := exec.Command("bash", "-c", size+" \"$1\" --threshold \"$2\"", "size", outDir, threshold)
	cmd.Dir = worktree
	stdout, err := cmd.Output()
	code := 0
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		code = ee.ExitCode()
	} else if err != nil {
		return nil, err
	}
	fits := "unavailable"
	if m := fitsRE.FindSubmatch(stdout); m != nil {
		fits = strings.TrimSpace(string(m[1]))
	}
	return reply(in, map[string]any{"dir": outDir, "exit": code, "fits": fits, "cause": ""})
}

func readOr(path, fallback string) string {
	b, err := os.ReadFile(path)
	if err != nil {
		return fallback
	}
	return strings.TrimSpace(string(b))
}

// ---------------------------------------------------------------- helpers

var schemaRE = regexp.MustCompile(`(?s)JSON schema:\s*\n\n(\{.*?\n\})\n\nThen run`)

// shape returns a minimal value that satisfies the output schema shown in the
// instruction's Submission block; an answer overlays the fields that matter.
func shape(in wf.Instruction) (map[string]any, error) {
	m := schemaRE.FindStringSubmatch(in.Prompt)
	if m == nil {
		return nil, fmt.Errorf("no output schema in the instruction prompt")
	}
	var schema map[string]any
	if err := json.Unmarshal([]byte(m[1]), &schema); err != nil {
		return nil, fmt.Errorf("output schema: %w", err)
	}
	v, _ := zero(schema).(map[string]any)
	return v, nil
}

// zero is the minimal value of a JSON schema: required properties only, empty
// strings, arrays and maps, false, 0 and the first enum member.
func zero(s map[string]any) any {
	if e, ok := s["enum"].([]any); ok && len(e) > 0 {
		return e[0]
	}
	switch s["type"] {
	case "object":
		out := map[string]any{}
		props, _ := s["properties"].(map[string]any)
		req, _ := s["required"].([]any)
		for _, r := range req {
			name, _ := r.(string)
			if p, ok := props[name].(map[string]any); ok {
				out[name] = zero(p)
			}
		}
		return out
	case "array":
		return []any{}
	case "string":
		return ""
	case "boolean":
		return false
	case "integer", "number":
		return 0
	}
	return nil
}

// The coverage round's files, at the paths the instructions name: the
// canonical list, one review per reviewer and the findings union, in the
// formats requirements-tally and coverage-divergence read.
var (
	coverageCanonRE    = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+/coverage-round-\d+-requirements\.md`)
	coverageReviewRE   = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+/coverage-round-\d+-review-\d\.md`)
	coverageFindingsRE = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+/coverage-findings-round-\d+\.md`)
)

// requirementRows are the baseline requirements of the tinycalc spec, each with
// the leaf bead that implements it.
var requirementRows = []struct{ text, leaf string }{
	{"Add(a, b int) int returns the sum and has a test", "Add with tests"},
	{"Sub(a, b int) int returns the difference and has a test", "Sub with tests"},
	{"Mul(a, b int) int returns the product, built on Add, and has a test", "Mul with tests"},
}

// canonicalRequirements is the canonical list file: one `R<n> <outcome>` per line.
var canonicalRequirements = func() string {
	var b strings.Builder
	for i, r := range requirementRows {
		fmt.Fprintf(&b, "R%d %s\n", i+1, r.text)
	}
	return b.String()
}()

// leafIDs maps each leaf title to the id of the bead the decomposition filed.
func (a tinycalc) leafIDs(env Env) (map[string]string, error) {
	out, err := env.RunBd("list", "--json", "--all", "--limit", "0")
	if err != nil {
		return nil, fmt.Errorf("bd list: %w", err)
	}
	var rows []beadRow
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("bd list output: %w", err)
	}
	ids := map[string]string{}
	for _, r := range rows {
		ids[r.Title] = r.ID
	}
	for _, r := range requirementRows {
		if ids[r.leaf] == "" {
			return nil, fmt.Errorf("no bead titled %q to map a requirement to", r.leaf)
		}
	}
	return ids, nil
}

func (a tinycalc) coverageCanon(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := coverageCanonRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no canonical requirements path in the instruction")
	}
	if err := writeFile(a.wt(env), path, canonicalRequirements); err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"requirements": len(requirementRows)})
}

func (a tinycalc) coverageReview(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := coverageReviewRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no review path in the coverage reviewer instruction")
	}
	// Each requirement maps to the leaf that implements it, as a reviewer who read the tree would write.
	ids, err := a.leafIDs(env)
	if err != nil {
		return nil, err
	}
	var block strings.Builder
	block.WriteString("requirements:\n")
	for i, row := range requirementRows {
		fmt.Fprintf(&block, "R%d \u2192 %s\n", i+1, ids[row.leaf])
	}
	if err := writeFile(a.wt(env), path, block.String()+"\nNo findings.\n"); err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"path": path})
}

func (a tinycalc) coverageUnion(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := coverageFindingsRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no findings path in the coverage union instruction")
	}
	if err := writeFile(a.wt(env), path, "# no findings\n"); err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"valid": 2, "findings": 0})
}

// reply is the instruction's minimal shape with over laid on top.
func reply(in wf.Instruction, over map[string]any) (json.RawMessage, error) {
	v, err := shape(in)
	if err != nil {
		return nil, err
	}
	for k, x := range over {
		v[k] = x
	}
	return json.Marshal(v)
}

// item decodes the instruction's "item" input.
func item(in wf.Instruction) map[string]any {
	var m map[string]any
	_ = json.Unmarshal([]byte(in.Inputs["item"]), &m)
	return m
}

func (a tinycalc) wt(env Env) string { return filepath.Join(env.Dir, runWorktree) }

func run(dir string, argv ...string) (string, error) {
	cmd := exec.Command(argv[0], argv[1:]...)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		return string(out), fmt.Errorf("%s: %w: %s", strings.Join(argv, " "), err, strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// commit stages paths in dir and commits them.
func commit(dir, msg string, paths ...string) (string, error) {
	if _, err := run(dir, append([]string{"git", "add", "--"}, paths...)...); err != nil {
		return "", err
	}
	if _, err := run(dir, "git", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", msg); err != nil {
		return "", err
	}
	return run(dir, "git", "rev-parse", "HEAD")
}

func writeFile(dir, rel, text string) error {
	p := filepath.Join(dir, rel)
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	return os.WriteFile(p, []byte(text), 0o644)
}

// fixed answers with the instruction's minimal shape overlaid with over.
// sweep runs the suite at the integration worktree's tip, as a sweep agent
// does, and returns the `sweep @ <sha>` line.
func (a tinycalc) sweep(in wf.Instruction, env Env) (json.RawMessage, error) {
	tip, err := run(a.wt(env), "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	if _, err := run(a.wt(env), "go", "test", "./..."); err != nil {
		return nil, fmt.Errorf("the sweep at %s is red: %w", tip, err)
	}
	return reply(in, map[string]any{"tip": tip, "line": "sweep @ " + tip + ": green"})
}

func (a tinycalc) fixed(over map[string]any) Answer {
	return func(in wf.Instruction, _ Env) (json.RawMessage, error) { return reply(in, over) }
}

var reportPathRE = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+-roast-[a-z]+-\d+\.md`)

// reporter writes the round's report where its instruction names it, in the
// format reporter-prompt.md prescribes and report-verdict --complete reads. The
// scouts found nothing, so every finding section is `- none`. As the real
// reporter does, it appends [converged] only when the coverage JSON in its
// prompt says the round is eligible; the engine decides the verdict.
func (a tinycalc) reporter(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := reportPathRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no report path in the reporter instruction")
	}
	verdict := "clean (0 nits)"
	if coverageConvergedRE.MatchString(in.Prompt) {
		verdict += " [converged]"
	}
	text := "super-roast verdict: " + verdict + "\n" +
		"mode: tinycalc\n" +
		"profile (assumed): a tiny Go package with three arithmetic functions and their tests.\n" +
		"coverage: no findings\n" +
		"independence: unknown \u2014 orchestrator did not render the seat roster\n\n"
	for _, h := range []string{"Confirmed findings", "Not verified (beyond panel cap)", "Not verified (dedupe failed or judge lost)",
		"Beyond remainder cap (count only)", "Rejected (with reason)", "Unverified nits (spot-checked)", "Escalations (need human)"} {
		text += "## " + h + "\n- none\n\n"
	}
	// The report lives in the agent's workdir: the integration worktree under
	// superauto, the workspace itself under superroast.
	dir := in.Workspace
	if dir == "" {
		dir = a.wt(env)
	}
	if err := writeFile(dir, path, text); err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"verdict": "not-converged", "report": text})
}

var finalReviewRE = regexp.MustCompile(`(/\S*/final-review-[A-Za-z0-9_-]+\.md)`)

// finalReview writes the whole-epic review where its instruction names it
// (`<plan workspace>/final-review-<invocationId>.md`), in the format
// report-verdict --complete reads, and returns its absolute path: the file
// report-status --collect archives. The tree is clean, so no Must fix item.
func (a tinycalc) finalReview(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := finalReviewRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no final-review path in the final reviewer instruction")
	}
	text := "## Verdict\nready\n\n## Must fix\n- none\n\n## Untested scope\n- none\n"
	if err := writeFile("/", path, text); err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"path": path, "verdict": "ready"})
}

var coverageConvergedRE = regexp.MustCompile(`"converged":\s*true`)

var stepBackPathRE = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+-step-back\.md`)

// stepBack writes the step-back record where its instruction names it and
// decides a local fix: the findings were not breaches of the design.
func (a tinycalc) stepBack(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := stepBackPathRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no step-back path in the instruction")
	}
	if err := writeFile(a.wt(env), path, "decision: local\ntriggers: none\nsummary: the findings are independent of any design decision\n"); err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"decision": "local", "thrash": false})
}

var scopePathRE = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+scopeFilter-round-\d+\.json`)

// scope writes a scope filter that routes nothing (the roast found nothing). The
// punch list is written by the run's own PunchProject state, not here.
func (a tinycalc) scope(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := scopePathRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no scope filter path in the instruction")
	}
	if err := writeFile(a.wt(env), path, `{"findings":[]}`+"\n"); err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"path": path})
}

var reportMDRE = regexp.MustCompile(`docs/superpowers/runs/[\w./-]+/report\.md`)

// reportDraft writes report.md in the run directory, where the run's commands
// and observations read it, and reports the run branch tip it describes.
func (a tinycalc) reportDraft(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := reportMDRE.FindString(in.Prompt)
	if path == "" {
		return nil, fmt.Errorf("no report path in the instruction")
	}
	text := "# tinycalc report\n\nAdd, Sub and Mul are implemented and merged; the integration sweep is closed.\n"
	if err := writeFile(a.wt(env), path, text); err != nil {
		return nil, err
	}
	tip, err := run(a.wt(env), "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"path": path, "tip": tip})
}

// ---------------------------------------------------------------- design

// rootBrainstorm writes the spec at the path its Inputs name and commits it.
func (a tinycalc) rootBrainstorm(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := strings.TrimSpace(in.Inputs["spec"])
	goal, _ := item(in)["goal"].(string)
	wt := a.wt(env)
	if err := writeFile(wt, path, specText(goal)); err != nil {
		return nil, err
	}
	if _, err := commit(wt, "tinycalc: design spec", path); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"spec": map[string]any{"path": path, "goal": goal}})
}

// keyAbs answers as the prompt's Output says: the Key abstractions section as
// text. The KeyAbs edge inserts it into the spec, commits it and files the
// root epic on the way out.
func (a tinycalc) keyAbs(in wf.Instruction, env Env) (json.RawMessage, error) {
	return reply(in, map[string]any{"keyAbstractions": "## Key abstractions\n\nNo new abstractions; extends tinycalc.\n"})
}

// decompose files the tree itself through bd, as the real agent does: the
// root epic gets its sp:<id> label, each prescribed leaf is created under it
// with the flag triple, the Mul-blocked-by-Add edge and its reason line are
// added, and the Integration sweep: leaf is filed blocked by every leaf. It
// reports the epic id and no items.
func (a tinycalc) decompose(in wf.Instruction, env Env) (json.RawMessage, error) {
	epic, err := a.epicID(env, "tinycalc")
	if err != nil {
		return nil, err
	}
	label := "sp:" + epic
	if _, err := env.RunBd("update", epic, "--add-label", label); err != nil {
		return nil, fmt.Errorf("labelling the epic: %w", err)
	}
	create := func(title, desc string) (string, error) {
		out, err := env.RunBd("create", title, "--silent", "-d", desc, "-t", "task", "--parent", epic, "--no-inherit-labels", "-l", label)
		if err != nil {
			return "", fmt.Errorf("bd create %q: %w", title, err)
		}
		return strings.TrimSpace(string(out)), nil
	}
	ids := map[string]string{}
	for _, title := range a.exp.Leaves {
		desc := "Acceptance: " + title + "; see the idea."
		for _, e := range a.exp.Edges {
			if e.Dependent == title {
				desc += "\nblocked-by " + ids[e.Blocker] + ": consumes " + strings.TrimSuffix(e.Blocker, " with tests")
			}
		}
		id, err := create(title, desc)
		if err != nil {
			return nil, err
		}
		ids[title] = id
		for _, e := range a.exp.Edges {
			if e.Dependent == title {
				if _, err := env.RunBd("dep", "add", id, ids[e.Blocker]); err != nil {
					return nil, fmt.Errorf("bd dep add: %w", err)
				}
			}
		}
	}
	sweepDesc := "Run the integrated checks across all leaves."
	for _, title := range a.exp.Leaves {
		sweepDesc += "\nblocked-by " + ids[title] + ": consumes all leaves (integration sweep)"
	}
	sweep, err := create(a.exp.SweepPrefix+" tinycalc", sweepDesc)
	if err != nil {
		return nil, err
	}
	for _, title := range a.exp.Leaves {
		if _, err := env.RunBd("dep", "add", sweep, ids[title]); err != nil {
			return nil, fmt.Errorf("bd dep add: %w", err)
		}
	}
	return reply(in, map[string]any{"epicId": epic})
}

type beadRow struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Type  string `json:"issue_type"`
}

// epicID finds the root epic the engine filed, titled with the run slug.
func (a tinycalc) epicID(env Env, title string) (string, error) {
	out, err := env.RunBd("list", "--json", "--all", "--limit", "0")
	if err != nil {
		return "", fmt.Errorf("bd list: %w", err)
	}
	var rows []beadRow
	if err := json.Unmarshal(out, &rows); err != nil {
		return "", fmt.Errorf("bd list output: %w", err)
	}
	for _, r := range rows {
		if r.Type == "epic" && r.Title == title {
			return r.ID, nil
		}
	}
	return "", fmt.Errorf("no epic titled %q in the tracker", title)
}

// ---------------------------------------------------------------- code

// The leaves implement in parallel on branches cut from the same tip, and all
// three append to calc.go and calc_test.go, so their merges conflict. The run
// takes the conflicts through the task Rebase route, as a real run would.
const (
	calcHeader = "package tinycalc\n"
	testHeader = "package tinycalc\n\nimport \"testing\"\n"
)

// withFunc is a file's text with code appended: an absent file starts from its
// package clause (and the testing import for the test file).
func withFunc(existing, header, code string) string {
	if !strings.HasPrefix(existing, "package ") {
		existing = header
	}
	return strings.TrimRight(existing, "\n") + "\n\n" + code + "\n"
}

// taskFiles is the two files every leaf writes, with their headers; code picks
// the leaf's text for each (function, then test).
var taskFiles = []struct{ name, header string }{{"calc.go", calcHeader}, {"calc_test.go", testHeader}}

// funcCode is each prescribed function and its table test, keyed by name. Mul
// is repeated Add, so it is blocked by Add.
var funcCode = map[string][2]string{
	"Add": {`// Add returns a+b.
func Add(a, b int) int { return a + b }`, tableTest("Add", "a + b")},
	"Sub": {`// Sub returns a-b.
func Sub(a, b int) int { return a - b }`, tableTest("Sub", "a - b")},
	"Mul": {`// Mul returns a*b by repeated Add.
func Mul(a, b int) int {
	if b < 0 {
		a, b = -a, -b
	}
	r := 0
	for i := 0; i < b; i++ {
		r = Add(r, a)
	}
	return r
}`, tableTest("Mul", "a * b")},
}

func tableTest(name, expr string) string {
	return fmt.Sprintf(`func Test%[1]s(t *testing.T) {
	for _, c := range []struct{ a, b int }{{0, 0}, {0, 3}, {2, 3}, {-2, 3}, {2, -3}, {-2, -3}} {
		a, b := c.a, c.b
		if got, want := %[1]s(a, b), %[2]s; got != want {
			t.Errorf("%[1]s(%%d, %%d) = %%d, want %%d", a, b, got, want)
		}
	}
}`, name, expr)
}

// taskBead is the bead an instruction names: the item input is the tracker's
// own record of it.
func taskBead(in wf.Instruction) (id, title string, err error) {
	m := item(in)
	id, _ = m["ID"].(string)
	title, _ = m["Title"].(string)
	if id == "" {
		return "", "", fmt.Errorf("the instruction has no task: inputs %v", in.Inputs)
	}
	return id, title, nil
}

// implement writes the function and its test in the task worktree the engine
// cut from the run branch tip and commits them. The sweep leaf has nothing to
// write: the leaves it integrates are already on the run branch, so it is
// already merged.
func (a tinycalc) implement(in wf.Instruction, env Env) (json.RawMessage, error) {
	_, title, err := taskBead(in)
	if err != nil {
		return nil, err
	}
	wt := a.wt(env)
	if strings.HasPrefix(title, a.exp.SweepPrefix) {
		head, err := run(wt, "git", "rev-parse", "HEAD")
		if err != nil {
			return nil, err
		}
		return reply(in, map[string]any{"status": "already-merged", "head": head, "completionKind": "implementation", "testPathspecs": ""})
	}
	name, _, _ := strings.Cut(title, " ")
	code, ok := funcCode[name]
	if !ok {
		return nil, fmt.Errorf("no prescribed code for task %q", title)
	}
	// The engine cut the task worktree and branch and bound its path as WORKTREE.
	tw := in.Inputs["WORKTREE"]
	if tw == "" {
		return nil, fmt.Errorf("the implementer prompt has no WORKTREE input")
	}
	for i, f := range taskFiles {
		b, err := os.ReadFile(filepath.Join(tw, f.name))
		if err != nil && !os.IsNotExist(err) {
			return nil, err
		}
		if err := writeFile(tw, f.name, withFunc(string(b), f.header, code[i])); err != nil {
			return nil, err
		}
	}
	head, err := commit(tw, name+" with tests", "calc.go", "calc_test.go")
	if err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"status": "implemented", "head": head, "completionKind": "implementation", "testPathspecs": "calc_test.go"})
}

// rebase rebases the task branch onto the integration branch in the task
// worktree. A conflict (the sibling leaves appended to the same files) is
// resolved keeping both sides: the integration version of each file plus this
// task's function and test.
func (a tinycalc) rebase(in wf.Instruction, env Env) (json.RawMessage, error) {
	_, title, err := taskBead(in)
	if err != nil {
		return nil, err
	}
	name, _, _ := strings.Cut(title, " ")
	code, ok := funcCode[name]
	if !ok {
		return nil, fmt.Errorf("no prescribed code for task %q", title)
	}
	tw, integ := in.Inputs["WORKTREE"], in.Inputs["INTEGRATION_BRANCH"]
	if tw == "" || integ == "" {
		return nil, fmt.Errorf("the rebase prompt lacks WORKTREE or INTEGRATION_BRANCH: %v", in.Inputs)
	}
	if _, err := run(tw, "git", "rebase", integ); err != nil {
		for i, f := range taskFiles {
			base, _ := run(tw, "git", "show", integ+":"+f.name) // absent on the integration branch: start from the header
			if err := writeFile(tw, f.name, withFunc(base, f.header, code[i])); err != nil {
				return nil, err
			}
		}
		if _, err := run(tw, "git", "add", "calc.go", "calc_test.go"); err != nil {
			return nil, err
		}
		if _, err := run(tw, "env", "GIT_EDITOR=true", "git", "-c", "commit.gpgsign=false", "rebase", "--continue"); err != nil {
			return nil, err
		}
	}
	head, err := run(tw, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	return reply(in, map[string]any{"status": "rebased", "head": head})
}

// review reports the task branch clean at its tip.
func (a tinycalc) review(in wf.Instruction, env Env) (json.RawMessage, error) {
	id, _, err := taskBead(in)
	if err != nil {
		return nil, err
	}
	head, err := run(a.wt(env), "git", "rev-parse", "task-"+id)
	if err != nil {
		// The sweep leaf has no branch: it reviews the run branch tip.
		if head, err = run(a.wt(env), "git", "rev-parse", "HEAD"); err != nil {
			return nil, err
		}
	}
	return reply(in, map[string]any{"verdict": "CLEAN", "head": head})
}

// specText is the root spec with the sections the coverage scripts read: the
// goal and the requirement baseline rows R1..R3.
func specText(goal string) string {
	var b strings.Builder
	b.WriteString("# tinycalc design\n\n## Goal\n\n" + goal + "\n\n## Requirement baseline\n\n| id | requirement |\n|---|---|\n")
	for i, r := range requirementRows {
		fmt.Fprintf(&b, "| R%d | %s |\n", i+1, r.text)
	}
	return b.String()
}
