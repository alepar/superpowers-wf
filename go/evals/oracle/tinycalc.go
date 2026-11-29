package oracle

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
	"github.com/alepar/superpowers-wf/go/evals/verify"
	"github.com/alepar/superpowers-wf/go/superauto"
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
		"super-design/PromoReview":     a.promotionReview,
		"super-design/Descend":         a.fixed(map[string]any{"status": "done"}),
		"super-design/CoverageCanon":   a.coverageCanon,
		"super-design/CoverageReview":  a.coverageReview,
		"super-design/CoverageReview2": a.coverageReview,
		"super-design/CoverageUnion":   a.coverageUnion,
		"super-design/CoverageApply":   a.fixed(map[string]any{"treeChanged": false, "degraded": false}),
		"super-design/Step1":           a.stepBack,
		"super-design/FixPropose":      a.fixed(map[string]any{"fixes": []any{}}),
		"super-design/FixCrossCheck":   a.fixed(map[string]any{"conflicts": []any{}}),
		"super-design/Fix":             a.fixed(map[string]any{"fixed": true}),
		"super-design/GraphJudge":      a.fixed(nil),
		"super-code/task/Implement":    a.implement,
		"super-code/task/Review":       a.review,
		"super-code/task/Rebase":       a.rebase,
		"super-code/FinalRev":          a.finalReview,
		"super-code/Sweep":             a.sweep, // supercode only: superauto defers the sweep
		"StepBackAgent":                a.stepBack,
		"ScopeAgent":                   a.scope,
		"CodeFixPropose":               a.fixed(map[string]any{"fixes": []any{}}),
		"CodeFixCrossCheck":            a.fixed(map[string]any{"conflicts": []any{}}),
	}
	ans["scope-grade/scope-grade-unit/ScopeGradeReview"] = a.gradeScope
	a.roast(ans, "super-design/super-roast", true)
	a.roast(ans, "super-roast", false)
	ans["super-roast/RoastAssembler"] = a.assembler // PR mode only: a design roast assembles nothing
	return Table{Answers: ans, Gates: map[string]string{"finish/Menu": "coordinator"}}
}

// gradeScope answers the actual sealed packet. Tinycalc's prescribed work
// implements the request and carries its focused tests, so every proposed
// operation can proceed through the production scope gate.
func (a tinycalc) gradeScope(in wf.Instruction, _ Env) (json.RawMessage, error) {
	var packet superauto.ScopeGradePacket
	raw := in.Inputs["SCOPE_PACKET"]
	if err := json.Unmarshal([]byte(raw), &packet); err != nil {
		return nil, fmt.Errorf("scope packet: %w", err)
	}
	out := superauto.ScopeGradeResult{PacketID: packet.PacketID, Route: "proceed",
		Rows: []superauto.ScopeGradeRow{}, Gaps: []string{}}
	for _, mechanism := range packet.Mechanisms {
		row := superauto.ScopeGradeRow{MechanismID: mechanism.ID, Action: "keep",
			RequirementIDs: []string{}, UnresolvedFailureIDs: slices.Clone(mechanism.FailureIDs),
			Check:        "The bounded tinycalc implementation and focused tests cover the requested arithmetic behavior.",
			Attributions: map[string]superauto.ScopeAttribution{}}
		for _, id := range append(slices.Clone(mechanism.TaskIDs), mechanism.HunkIDs...) {
			row.Attributions[id] = "direct"
		}
		out.Rows = append(out.Rows, row)
	}
	return json.Marshal(out)
}

// roast adds the answers of one super-roast run mounted at prefix. Triage
// answers as triage-prompt.md prescribes: a design roast names the domain the
// live run found, a PR roast activates nothing. Every scout returns one finding,
// the deduper groups the pool into one, the panel's seats REJECT it, and the reporter returns
// a findings-free result.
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
	if err := writeAllocated(in, "vote.md", "## Evidence\n\nThe oracle refutes its scripted finding.\n"); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"verdict": "REJECT", "severity": "FYI", "evidence": "the oracle refutes its scripted finding"})
}

// writeAllocated writes the instruction's allocated artifact name at the path
// the engine's own Artifacts section of the prompt names (the last one: the
// user-authored prompt above it may quote an example).
func writeAllocated(in wf.Instruction, name, text string) error {
	const marker = "\n## Artifacts\n"
	i := strings.LastIndex(in.Prompt, marker)
	if i < 0 {
		return fmt.Errorf("%s has no allocated artifacts", in.State)
	}
	block, _, _ := strings.Cut(in.Prompt[i+len(marker):], "\n## ")
	for _, line := range strings.Split(block, "\n") {
		if p, ok := strings.CutPrefix(line, "- "+name+": "); ok {
			p, _, _ = strings.Cut(p, " (optional")
			return writeFile("", p, text)
		}
	}
	return fmt.Errorf("%s does not allocate %s", in.State, name)
}

type tinycalc struct{ exp verify.Expectation }

var (
	assemblePathRE = regexp.MustCompile(`[\w./-]*/records/[\w./-]*-assemble\.md`)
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
	text, err := os.ReadFile(under(a.wt(env), path))
	if err != nil {
		return nil, err
	}
	if m := assembleDirRE.FindSubmatch(text); m != nil {
		return reply(in, map[string]any{"exit": 0, "fits": "yes", "cause": ""})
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
		// Report the evidence gap using artifact/worktree-relative names, as
		// the assembler prompt requires. Runtime roots stay out of results.
		out = strings.ReplaceAll(out, filepath.Dir(path)+string(filepath.Separator), "records/")
		out = strings.ReplaceAll(out, worktree+string(filepath.Separator), "")
		if env.Dir != "" {
			out = strings.ReplaceAll(out, env.Dir+string(filepath.Separator), "")
		}
		return reply(in, map[string]any{"exit": 2, "fits": "unavailable", "cause": "review input selection: " + out})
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
	return reply(in, map[string]any{"exit": code, "fits": fits, "cause": ""})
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

// requirementRows are the baseline requirements of the tinycalc spec, each with
// the leaf bead that implements it.
var requirementRows = []struct{ text, leaf string }{
	{"Add(a, b int) int returns the sum and has a test", "Add with tests"},
	{"Sub(a, b int) int returns the difference and has a test", "Sub with tests"},
	{"Mul(a, b int) int returns the product, built on Add, and has a test", "Mul with tests"},
}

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

// The coverage steps return typed JSON; the definition renders the round's
// files from it.
func (a tinycalc) coverageCanon(in wf.Instruction, _ Env) (json.RawMessage, error) {
	reqs := make([]map[string]any, 0, len(requirementRows))
	for i, r := range requirementRows {
		id := fmt.Sprintf("R%d", i+1)
		reqs = append(reqs, map[string]any{
			"id": id, "text": r.text,
			"source": "human", "sourceRef": "tinycalc requirement baseline row " + id,
		})
	}
	return reply(in, map[string]any{"requirements": reqs})
}

func (a tinycalc) coverageReview(in wf.Instruction, env Env) (json.RawMessage, error) {
	// Each requirement maps to the leaf that implements it, as a reviewer who read the tree would write.
	ids, err := a.leafIDs(env)
	if err != nil {
		return nil, err
	}
	maps := make([]map[string]any, 0, len(requirementRows))
	for i, row := range requirementRows {
		maps = append(maps, map[string]any{"id": fmt.Sprintf("R%d", i+1), "tasks": []string{ids[row.leaf]}})
	}
	return reply(in, map[string]any{"requirements": maps, "findings": []any{}, "needsSpec": []string{}})
}

func (a tinycalc) coverageUnion(in wf.Instruction, _ Env) (json.RawMessage, error) {
	return reply(in, map[string]any{"valid": 2, "findings": []any{}})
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

// under is rel under dir; a record path is absolute ({records}) and used as is.
func under(dir, rel string) string {
	if filepath.IsAbs(rel) {
		return rel
	}
	return filepath.Join(dir, rel)
}

func writeFile(dir, rel, text string) error {
	p := under(dir, rel)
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

// reporter answers as reporter-prompt.md's output contract prescribes: one
// typed result, nothing confirmed. The engine renders and writes the report and
// sets the qualifiers, so the answer carries none and writes no file.
func (a tinycalc) reporter(in wf.Instruction, _ Env) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"verdict": "clean", "qualifiers": []string{}, "confirmed": []any{}, "rejected": []string{},
		"nits": []string{}, "escalations": []string{}, "seatAgreement": "not available"})
}

// finalReview returns the whole-epic review as the FinalReview JSON its
// instruction asks for: every check passed, no findings (the tree is clean).
// It writes no file and returns no verdict: the engine computes ready.
func (a tinycalc) finalReview(in wf.Instruction, env Env) (json.RawMessage, error) {
	return reply(in, map[string]any{
		"checks":   []map[string]string{{"name": "suite", "result": "pass"}, {"name": "spec traced", "result": "pass"}},
		"findings": []any{},
		"notes":    "scripted tinycalc review: clean tree",
	})
}

// stepBack decides a local fix as one typed result: the findings were not
// breaches of the design. The run renders the record file from it.
func (a tinycalc) stepBack(in wf.Instruction, _ Env) (json.RawMessage, error) {
	return reply(in, map[string]any{"decision": "local", "triggers": []string{}, "pattern": "none", "clusters": []any{},
		"target": "the current design", "summary": "the findings are independent of any design decision"})
}

// scope returns a scope filter that routes nothing (the roast found nothing) as
// one typed result. The run computes the dispositions and writes its files; the
// punch list is written by the run's own PunchProject state.
func (a tinycalc) scope(in wf.Instruction, _ Env) (json.RawMessage, error) {
	return reply(in, map[string]any{"findings": []any{}})
}

// ---------------------------------------------------------------- design

// rootBrainstorm writes the spec at the path its Inputs name and commits it.
var tinycalcSourceRanges = regexp.MustCompile(`(?m)^(SRC-[0-9]+) bytes ([0-9]+)\.\.([0-9]+)$`)

func (a tinycalc) rootBrainstorm(in wf.Instruction, env Env) (json.RawMessage, error) {
	path := strings.TrimSpace(in.Inputs["spec"])
	var input struct {
		SourceSHA256 string `json:"baselineSourceSHA256"`
		SpanCount    int    `json:"spanCount"`
	}
	if err := json.Unmarshal([]byte(in.Inputs["BASELINE_INPUT"]), &input); err != nil {
		return nil, fmt.Errorf("root brainstorm source input: %w", err)
	}
	sourcePath := filepath.Join(in.Inputs["BASELINE_RECORDS"], input.SourceSHA256+".txt")
	source, err := os.ReadFile(sourcePath)
	if err != nil {
		return nil, err
	}
	goal := string(source)
	var listing, diagnostic strings.Builder
	if superauto.BaselineSourceCommand([]string{"spans", sourcePath, input.SourceSHA256}, &listing, &diagnostic) != 0 {
		return nil, errors.New(diagnostic.String())
	}
	var baseline strings.Builder
	baseline.WriteString("## Requirement baseline\n\nSource: scripted launch idea\n\n### Human request\n\n")
	for line := range strings.SplitSeq(strings.TrimSuffix(goal, "\n"), "\n") {
		fmt.Fprintln(&baseline, "> "+line)
	}
	baseline.WriteString("\n### Requirements\n\n")
	count := 0
	for _, match := range tinycalcSourceRanges.FindAllStringSubmatch(listing.String(), -1) {
		start, _ := strconv.Atoi(match[2])
		end, _ := strconv.Atoi(match[3])
		count++
		fmt.Fprintf(&baseline, "- B%d · \"%s\" · source: scripted launch idea · cites: %s\n", count,
			strings.Join(strings.Fields(goal[start:end]), " "), match[1])
	}
	if count != input.SpanCount {
		return nil, fmt.Errorf("tinycalc oracle expected %d source spans on one page, got %d", input.SpanCount, count)
	}
	baseline.WriteString("\n### Source spans without requirements\n\n- none\n\n### Human scope changes\n\n- none\n")
	wt := a.wt(env)
	if err := writeFile(wt, path, specText(goal, baseline.String())); err != nil {
		return nil, err
	}
	head, err := commit(wt, "tinycalc: design spec", path)
	if err != nil {
		return nil, err
	}
	var identity, identityError strings.Builder
	if superauto.BaselineSourceCommand([]string{"identity", filepath.Join(wt, path)}, &identity, &identityError) != 0 {
		return nil, errors.New(identityError.String())
	}
	out := map[string]any{}
	if err := json.Unmarshal([]byte(identity.String()), &out); err != nil {
		return nil, err
	}
	out["baselineCommit"] = head
	out["spec"] = map[string]any{"goal": "Add the requested tinycalc arithmetic."}
	return json.Marshal(out)
}

// keyAbs answers as the prompt's Output says: the Key abstractions section as
// text. The KeyAbs edge inserts it into the spec, commits it and files the
// root epic on the way out.
func (a tinycalc) keyAbs(in wf.Instruction, env Env) (json.RawMessage, error) {
	return reply(in, map[string]any{"keyAbstractions": "## Key abstractions\n\nNo new abstractions; extends tinycalc.\n"})
}

type taskSize struct {
	Files         []string `json:"files"`
	Criteria      int      `json:"criteria"`
	Interfaces    []string `json:"interfaces"`
	OpenQuestions []string `json:"open_questions"`
}

// promotionReview judges every filed direct child from its persisted scope.
func (a tinycalc) promotionReview(in wf.Instruction, env Env) (json.RawMessage, error) {
	epic, err := a.epicID(env, "tinycalc")
	if err != nil {
		return nil, err
	}
	raw, err := env.RunBd("children", epic, "--json")
	if err != nil {
		return nil, fmt.Errorf("bd children: %w", err)
	}
	var children []struct {
		ID       string                     `json:"id"`
		Status   string                     `json:"status"`
		Metadata map[string]json.RawMessage `json:"metadata"`
	}
	if err := json.Unmarshal(raw, &children); err != nil {
		return nil, fmt.Errorf("bd children output: %w", err)
	}
	limits := []int{8, 12, 6}
	for i, key := range []string{"LEAF_MAX_FILES", "LEAF_MAX_CRITERIA", "LEAF_MAX_INTERFACES"} {
		if raw := in.Inputs[key]; raw != "" {
			n, err := strconv.Atoi(raw)
			if err != nil || n < 1 {
				return nil, fmt.Errorf("invalid %s: %q", key, raw)
			}
			limits[i] = n
		}
	}
	rows := make([]map[string]string, 0, len(children))
	for _, child := range children {
		if child.Status == "closed" {
			continue
		}
		raw := child.Metadata["sp_size"]
		// bd may return metadata JSON as an object or as the stored JSON string.
		var encoded string
		if json.Unmarshal(raw, &encoded) == nil {
			raw = []byte(encoded)
		}
		var size taskSize
		if err := json.Unmarshal(raw, &size); err != nil {
			return nil, fmt.Errorf("%s sp_size: %w", child.ID, err)
		}
		if size.Files == nil || size.Criteria < 1 || size.Interfaces == nil || size.OpenQuestions == nil {
			return nil, fmt.Errorf("%s has incomplete sp_size", child.ID)
		}
		verdict, test := "leaf", "none"
		if len(size.OpenQuestions) > 0 {
			verdict, test = "promote", "open-questions"
		} else if len(size.Files) > limits[0] || size.Criteria > limits[1] || len(size.Interfaces) > limits[2] {
			verdict, test = "promote", "size"
		}
		rows = append(rows, map[string]string{"id": child.ID, "verdict": verdict, "test": test, "reason": "declared files, acceptance criteria, interfaces and open questions checked against leaf limits"})
	}
	return reply(in, map[string]any{"status": "complete", "rows": rows})
}

// decompose files the tree itself through bd, as the real agent does: the
// root epic gets its sp:<id> label, each prescribed leaf is created under it
// with the flag triple, the Mul-blocked-by-Add edge and its reason line are
// added, and the Integration sweep: leaf is filed blocked by every leaf. It
// reports each item with the same concrete size declaration persisted on its bead.
func (a tinycalc) decompose(in wf.Instruction, env Env) (json.RawMessage, error) {
	epic, err := a.epicID(env, "tinycalc")
	if err != nil {
		return nil, err
	}
	label := "sp:" + epic
	if _, err := env.RunBd("update", epic, "--add-label", label); err != nil {
		return nil, fmt.Errorf("labelling the epic: %w", err)
	}
	items := []map[string]any{}
	edges := []map[string]any{}
	attest := func(requirement, failure, check string) map[string]string {
		return map[string]string{"requirement": requirement, "failure": failure, "directCheck": check}
	}
	create := func(title, desc string, size taskSize, blockedBy []string) (string, error) {
		out, err := env.RunBd("create", title, "--silent", "-d", desc, "-t", "task", "--parent", epic, "--no-inherit-labels", "-l", label)
		if err != nil {
			return "", fmt.Errorf("bd create %q: %w", title, err)
		}
		id := strings.TrimSpace(string(out))
		raw, err := json.Marshal(size)
		if err != nil {
			return "", err
		}
		if _, err := env.RunBd("update", id, "--set-metadata", "sp_size="+string(raw)); err != nil {
			return "", fmt.Errorf("sizing %s: %w", id, err)
		}
		items = append(items, map[string]any{"id": id, "title": title, "description": desc, "blockedBy": blockedBy, "size": size,
			"obligation": attest(title, "the seed design does not provide "+title, "walked the fixture acceptance against the seed tree")})
		return id, nil
	}
	ids := map[string]string{}
	for _, title := range a.exp.Leaves {
		operation := strings.TrimSuffix(title, " with tests")
		desc := "Acceptance:\n- [ ] " + operation + " returns the requested result.\n- [ ] Focused tests exercise " + operation + "."
		blockedBy := []string{}
		for _, e := range a.exp.Edges {
			if e.Dependent == title {
				blockedBy = append(blockedBy, e.Blocker)
				desc += "\nblocked-by " + ids[e.Blocker] + ": consumes " + strings.TrimSuffix(e.Blocker, " with tests")
			}
		}
		size := taskSize{Files: []string{"calc.go", "calc_test.go"}, Criteria: 2, Interfaces: []string{strings.TrimSuffix(title, " with tests")}, OpenQuestions: []string{}}
		id, err := create(title, desc, size, blockedBy)
		if err != nil {
			return nil, err
		}
		ids[title] = id
		for _, e := range a.exp.Edges {
			if e.Dependent == title {
				if _, err := env.RunBd("dep", "add", id, ids[e.Blocker]); err != nil {
					return nil, fmt.Errorf("bd dep add: %w", err)
				}
				edges = append(edges, map[string]any{"dependent": id, "blocker": ids[e.Blocker], "artifact": e.Blocker,
					"obligation": attest(e.Dependent, "without "+e.Blocker+" the proposed implementation lacks a called function", "walked the call path in the fixture plan")})
			}
		}
	}
	sweepDesc := "Run the integrated checks across all leaves."
	for _, title := range a.exp.Leaves {
		sweepDesc += "\nblocked-by " + ids[title] + ": consumes all leaves (integration sweep)"
	}
	sweep, err := create(a.exp.SweepPrefix+" tinycalc", sweepDesc, taskSize{Files: []string{}, Criteria: 1, Interfaces: []string{}, OpenQuestions: []string{}}, a.exp.Leaves)
	if err != nil {
		return nil, err
	}
	for _, title := range a.exp.Leaves {
		if _, err := env.RunBd("dep", "add", sweep, ids[title]); err != nil {
			return nil, fmt.Errorf("bd dep add: %w", err)
		}
		edges = append(edges, map[string]any{"dependent": sweep, "blocker": ids[title], "artifact": title,
			"obligation": attest("integrated acceptance with every prescribed operation", "the sweep would measure an incomplete tree before "+title, "walked the suite checklist against the proposed merge order")})
	}
	return reply(in, map[string]any{"epicId": epic, "items": items, "edges": edges})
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

// taskBead reads the explicit task ID and, for Implement, the TaskBrief
// output. Review and Rebase carry only the typed child item, not a bd record.
func taskBead(in wf.Instruction) (id, title string, err error) {
	id = in.Inputs["TASK_ID"]
	if id == "" {
		id, _ = item(in)["id"].(string)
	}
	if raw := in.Inputs["TaskBrief"]; raw != "" {
		var brief beadRow
		if err := json.Unmarshal([]byte(raw), &brief); err != nil {
			return "", "", fmt.Errorf("TaskBrief: %w", err)
		}
		title = brief.Title
	}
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
	id, _, err := taskBead(in)
	if err != nil {
		return nil, err
	}
	// Rebase has no TaskBrief output: resolve the typed task ID through bd.
	out, err := env.RunBd("show", id, "--json")
	if err != nil {
		return nil, fmt.Errorf("bd show %s: %w", id, err)
	}
	var rows []beadRow
	if err := json.Unmarshal(out, &rows); err != nil {
		return nil, fmt.Errorf("bd show %s output: %w", id, err)
	}
	if len(rows) != 1 || rows[0].ID != id {
		return nil, fmt.Errorf("bd show %s returned no matching task", id)
	}
	title := rows[0].Title
	name, _, _ := strings.Cut(title, " ")
	code, ok := funcCode[name]
	if !ok {
		return nil, fmt.Errorf("no prescribed code for task %q", title)
	}
	tw, integ := in.Inputs["WORKTREE"], in.Inputs["INTEGRATION_BRANCH"]
	if tw == "" || integ == "" {
		return nil, fmt.Errorf("the rebase prompt lacks WORKTREE or INTEGRATION_BRANCH: %v", in.Inputs)
	}
	onto, err := run(tw, "git", "rev-parse", integ)
	if err != nil {
		return nil, err
	}
	if _, err := run(tw, "git", "rebase", onto); err != nil {
		for i, f := range taskFiles {
			base, _ := run(tw, "git", "show", onto+":"+f.name) // absent on the integration branch: start from the header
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
	return reply(in, map[string]any{"status": "rebased", "head": head, "onto": onto})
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

// specText keeps the launch baseline separate from the fixture's acceptance
// scenarios, which the coverage oracle addresses as R1 through R3.
func specText(goal, baseline string) string {
	var b strings.Builder
	b.WriteString("# tinycalc design\n\n## Goal\n\n" + goal + "\n\n" + baseline + "\n## Acceptance\n\n| id | requirement |\n|---|---|\n")
	for i, r := range requirementRows {
		fmt.Fprintf(&b, "| R%d | %s |\n", i+1, r.text)
	}
	return b.String()
}
