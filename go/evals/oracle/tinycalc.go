package oracle

import (
	"encoding/json"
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

// TinyCalc returns the scripted answers of the tinycalc eval for the collapsed
// 13-stage workflow: Design builds 3 coarse tasks (T1=Add, T2=Sub, T3=Mul after T1),
// TaskWorker implements and tests them, RebaseFix resolves integration conflicts,
// Roast scouts/dedupes/judges/reports cleanly, and Finish hands off to coordinator.
func TinyCalc(exp verify.Expectation) Table {
	a := tinycalc{exp: exp}
	ans := map[string]Answer{
		"Design":                                a.design,
		"DesignTrim":                            a.designTrim,
		"DesignStepBack":                        a.stepBack,
		"DesignRefine":                          a.design,
		"SpecOracle":                            a.specOracle,
		"SpecOracleAdjudicate":                  a.specOracleAdjudicate,
		"spec-oracle-eval/SpecOracleAdjudicate": a.specOracleAdjudicate,
		"PostTaskEval/spec-oracle-eval/SpecOracleAdjudicate": a.specOracleAdjudicate,
		"SpecExplore":                                   a.fixed(map[string]any{"loaded": true, "filesRead": []string{"spec.md"}}),
		"StepBack":                                      a.stepBack,
		"ContractTask/TaskWorker":                       a.taskWorker,
		"ContractTask/TaskRecover":                      a.taskWorker,
		"ContractLand/RebaseFix":                        a.rebaseFix,
		"task-worker/TaskWorker":                        a.taskWorker,
		"TaskGraph/task-worker/TaskWorker":              a.taskWorker,
		"FixTasks/task-worker/TaskWorker":               a.taskWorker,
		"task-worker-forked/TaskWorker":                 a.taskWorker,
		"TaskGraph/task-worker-forked/TaskWorker":       a.taskWorker,
		"task-worker/TaskRecover":                       a.taskWorker,
		"TaskGraph/task-worker/TaskRecover":             a.taskWorker,
		"FixTasks/task-worker/TaskRecover":              a.taskWorker,
		"task-worker-forked/TaskRecover":                a.taskWorker,
		"TaskGraph/task-worker-forked/TaskRecover":      a.taskWorker,
		"DeclineJudge/DeclineJudgeRun":                  a.fixed(map[string]any{"verdict": "OVERTURNED", "evidence": "confirmed by offline oracle"}),
		"decline-judge/DeclineJudgeRun":                 a.fixed(map[string]any{"verdict": "OVERTURNED", "evidence": "confirmed by offline oracle"}),
		"ProductCritique":                               a.fixed(map[string]any{"verdict": "pass", "summary": "Built tinycalc binary and verified Add, Sub, and Mul end-to-end against GOAL.", "defects": []any{}}),
		"product-critique/ProductCritique":              a.fixed(map[string]any{"verdict": "pass", "summary": "Built tinycalc binary and verified Add, Sub, and Mul end-to-end against GOAL.", "defects": []any{}}),
		"PostTaskEval/product-critique/ProductCritique": a.fixed(map[string]any{"verdict": "pass", "summary": "Built tinycalc binary and verified Add, Sub, and Mul end-to-end against GOAL.", "defects": []any{}}),
		"ProductCritiqueVerify":                         a.fixed(map[string]any{"verdict": "pass", "summary": "Rebuilt tinycalc binary and verified polished defects end-to-end against GOAL.", "defects": []any{}}),
		"TestDiffAudit":                                 a.fixed(map[string]any{"clean": true, "summary": "Audited tinycalc test diff; table-driven tests cover Add, Sub, and Mul cleanly with no skips or sleep hacks.", "findings": []any{}}),
		"test-diff-audit/TestDiffAudit":                 a.fixed(map[string]any{"clean": true, "summary": "Audited tinycalc test diff; table-driven tests cover Add, Sub, and Mul cleanly with no skips or sleep hacks.", "findings": []any{}}),
		"PostTaskEval/test-diff-audit/TestDiffAudit":    a.fixed(map[string]any{"clean": true, "summary": "Audited tinycalc test diff; table-driven tests cover Add, Sub, and Mul cleanly with no skips or sleep hacks.", "findings": []any{}}),
		"VerifyRecover":                                 a.verifyRecover,
		"land-task/RebaseFix":                           a.rebaseFix,
		"TaskGraph/land-task/RebaseFix":                 a.rebaseFix,
		"FixTasks/land-task/RebaseFix":                  a.rebaseFix,
	}
	for _, prefix := range []string{
		"DesignRoast", "RoastCode", "FinalFixRoast", "RoastRun", "super-roast", "",
		"post-roast-code/RoastCode", "post-roast-code/super-roast",
		"roast-code/RoastCode", "roast-code/super-roast",
		"PostTaskEval/roast-code/RoastCode", "PostTaskEval/roast-code/super-roast",
	} {
		a.roast(ans, prefix)
	}
	return Table{Answers: ans, Gates: map[string]string{"finish/Menu": "coordinator"}}
}

func (a tinycalc) roast(ans map[string]Answer, prefix string) {
	key := func(s string) string {
		if prefix == "" {
			return s
		}
		return prefix + "/" + s
	}
	ans[key("RoastExplore")] = a.fixed(map[string]any{"loaded": true, "filesRead": []string{"calc.go"}})
	ans[key("RoastJudgeExplore")] = a.fixed(map[string]any{"loaded": true, "filesRead": []string{"spec.md"}})
	ans[key("RoastJudgeFileExplore")] = a.fixed(map[string]any{"loaded": true, "filesRead": []string{"calc.go"}})
	ans[key("super-roast-judge-cluster/RoastJudgeFileExplore")] = a.fixed(map[string]any{"loaded": true, "filesRead": []string{"calc.go"}})
	ans[key("RoastPanels/super-roast-judge-cluster/RoastJudgeFileExplore")] = a.fixed(map[string]any{"loaded": true, "filesRead": []string{"calc.go"}})
	ans[key("super-roast-scout/RoastScoutRun")] = a.scout
	ans[key("super-roast-scout/RoastScoutRunOther")] = a.scout
	ans[key("RoastScouts/super-roast-scout/RoastScoutRun")] = a.scout
	ans[key("RoastScouts/super-roast-scout/RoastScoutRunOther")] = a.scout
	ans[key("RoastDedupe")] = a.dedupe
	ans[key("super-roast-judge-seat/RoastSeatJudge")] = a.seat
	ans[key("RoastPanels/super-roast-judge-seat/RoastSeatJudge")] = a.seat
	ans[key("super-roast-judge-seat-pr/RoastSeatJudge")] = a.seat
	ans[key("RoastPanels/super-roast-judge-seat-pr/RoastSeatJudge")] = a.seat
	ans[key("super-roast-judge-seat-clustered/RoastSeatJudge")] = a.seat
	ans[key("RoastClusterPanels/super-roast-judge-seat-clustered/RoastSeatJudge")] = a.seat
	ans[key("RoastPanels/super-roast-judge-cluster/RoastClusterPanels/super-roast-judge-seat-clustered/RoastSeatJudge")] = a.seat
	ans[key("super-roast-identity/RoastIdentityJudge")] = a.fixed(map[string]any{"sameDefect": "no"})
	ans[key("RoastPanels/super-roast-identity/RoastIdentityJudge")] = a.fixed(map[string]any{"sameDefect": "no"})
	ans[key("RoastClusterPanels/super-roast-identity/RoastIdentityJudge")] = a.fixed(map[string]any{"sameDefect": "no"})
	ans[key("RoastPanels/super-roast-judge-cluster/RoastClusterPanels/super-roast-identity/RoastIdentityJudge")] = a.fixed(map[string]any{"sameDefect": "no"})
	ans[key("RoastReport")] = a.reporter
}

func (a tinycalc) designTrim(in wf.Instruction, _ Env) (json.RawMessage, error) {
	var prior struct {
		Tasks []struct {
			ID string `json:"id"`
		} `json:"tasks"`
	}
	raw := strings.TrimSpace(in.Inputs["PRIOR_PLAN"])
	if err := json.Unmarshal([]byte(raw), &prior); err != nil {
		return nil, fmt.Errorf("designTrim priorPlan: %w", err)
	}
	decs := make([]map[string]any, 0, len(prior.Tasks))
	for _, task := range prior.Tasks {
		decs = append(decs, map[string]any{
			"item":        task.ID,
			"requirement": "Goal",
			"action":      "kept",
			"reason":      "Required by tinycalc goal.",
		})
	}
	if len(decs) == 0 {
		decs = append(decs, map[string]any{
			"item":        "design",
			"requirement": "Goal",
			"action":      "kept",
			"reason":      "Required by tinycalc goal.",
		})
	}
	return json.Marshal(map[string]any{
		"plan":      json.RawMessage(raw),
		"decisions": decs,
	})
}

func (a tinycalc) scout(in wf.Instruction, _ Env) (json.RawMessage, error) {
	kind := "ISSUE"
	loc := "calc.go:1"
	if in.Inputs["SPEC_PATH"] != "" {
		kind = "GAP"
		loc = "## Acceptance"
	}
	return json.Marshal(map[string]any{"findings": []map[string]any{{
		"claim":    "the oracle's scripted finding",
		"location": loc,
		"category": strings.TrimSpace(in.Inputs["LANE_NAME"]),
		"external": false,
		"evidence": "scripted by the offline oracle",
		"kind":     kind,
	}}})
}

func (a tinycalc) dedupe(in wf.Instruction, _ Env) (json.RawMessage, error) {
	var pool []struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal([]byte(in.Inputs["FINDINGS_JSON"]), &pool); err != nil {
		return nil, fmt.Errorf("FINDINGS_JSON: %w", err)
	}
	ids := make([]int, 0, len(pool))
	for _, f := range pool {
		ids = append(ids, f.ID)
	}
	if len(ids) == 0 {
		return json.Marshal(map[string]any{"groups": []any{}})
	}
	if strings.TrimSpace(in.Inputs["SKIP_JUDGING"]) == "true" {
		drops := make([]map[string]any, 0, len(ids))
		for _, id := range ids {
			drops = append(drops, map[string]any{
				"id":     id,
				"reason": "the offline oracle drops its scripted finding in quick mode",
			})
		}
		return json.Marshal(map[string]any{"groups": []any{}, "dropped": drops})
	}
	return json.Marshal(map[string]any{"groups": []map[string]any{{"ids": ids, "suggestedSeverity": "Should-fix", "rank": 1}}})
}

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
	schemaRE   = regexp.MustCompile(`(?s)JSON schema:\s*\n\n(\{.*?\n\})\n\nThen run`)
	contractRE = regexp.MustCompile("(?s)## Output Contract\n\nWrite JSON matching this contract\\.\n\n```json\n(\\{.*?\n\\})\n```")
)

func shape(in wf.Instruction) (map[string]any, error) {
	m := schemaRE.FindStringSubmatch(in.Prompt)
	if m == nil {
		m = contractRE.FindStringSubmatch(in.Prompt)
	}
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

func commit(dir, msg string, paths ...string) (string, error) {
	if _, err := run(dir, append([]string{"git", "add", "--"}, paths...)...); err != nil {
		return "", err
	}
	if _, err := run(dir, "git", "-c", "commit.gpgsign=false", "commit", "-q", "--allow-empty", "-m", msg); err != nil {
		return "", err
	}
	return run(dir, "git", "rev-parse", "HEAD")
}

func under(dir, rel string) string {
	if filepath.IsAbs(rel) || dir == "" {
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

func (a tinycalc) fixed(over map[string]any) Answer {
	return func(in wf.Instruction, _ Env) (json.RawMessage, error) { return reply(in, over) }
}

func (a tinycalc) reporter(wf.Instruction, Env) (json.RawMessage, error) {
	return json.Marshal(map[string]any{
		"verdict": "clean", "qualifiers": []string{}, "confirmed": []any{},
		"rejected": []string{}, "nits": []string{}, "escalations": []string{},
		"seatAgreement": "not available",
	})
}

func (a tinycalc) stepBack(in wf.Instruction, _ Env) (json.RawMessage, error) {
	return reply(in, map[string]any{
		"diagnosis": "the findings are independent of any design decision",
		"guidance":  "fix locally in task worktrees",
	})
}

func (a tinycalc) specOracle(in wf.Instruction, env Env) (json.RawMessage, error) {
	visDir := under(env.Dir, strings.TrimSpace(in.Inputs["VISIBLE_DIR"]))
	heldDir := under(env.Dir, strings.TrimSpace(in.Inputs["HELDOUT_DIR"]))
	if visDir != "" {
		if err := writeFile(visDir, "o1.sh", "#!/bin/sh\ntest -f calc.go && test -f calc_test.go\n"); err != nil {
			return nil, err
		}
	}
	if heldDir != "" {
		if err := writeFile(heldDir, "o2.sh", "#!/bin/sh\ngrep -q 'package tinycalc' calc.go && grep -q 'func Add' calc.go\n"); err != nil {
			return nil, err
		}
	}
	return json.Marshal(map[string]any{
		"summary": "Authored visible contract check and held-out function surface check for tinycalc.",
		"cases": []map[string]any{
			{
				"id":             "O1",
				"tier":           "visible",
				"title":          "calc.go and calc_test.go present",
				"requirementIds": []string{"R1"},
				"command":        "sh \"$ORACLE_DIR/visible/o1.sh\"",
				"expected":       "calc.go and calc_test.go exist in worktree.",
				"files":          []string{"visible/o1.sh"},
			},
			{
				"id":             "O2",
				"tier":           "heldout",
				"title":          "tinycalc package and Add surface present in calc.go",
				"requirementIds": []string{"R1", "R2", "R3"},
				"command":        "sh \"$ORACLE_DIR/heldout/o2.sh\"",
				"expected":       "package tinycalc and Add are defined in calc.go.",
				"files":          []string{"heldout/o2.sh"},
			},
		},
	})
}

func (a tinycalc) specOracleAdjudicate(in wf.Instruction, _ Env) (json.RawMessage, error) {
	var failing []struct {
		ID string `json:"id"`
	}
	_ = json.Unmarshal([]byte(in.Inputs["FAILING_CASES_JSON"]), &failing)
	judgments := make([]map[string]any, 0, len(failing))
	for _, f := range failing {
		judgments = append(judgments, map[string]any{
			"caseId":    f.ID,
			"verdict":   "oracle-wrong",
			"severity":  "FYI",
			"rationale": "waived in offline oracle script",
		})
	}
	return json.Marshal(map[string]any{
		"summary":   "Adjudicated failing oracle cases in offline test.",
		"judgments": judgments,
	})
}

func (a tinycalc) design(in wf.Instruction, env Env) (json.RawMessage, error) {
	ws := strings.TrimSpace(in.Inputs["WORKSPACE"])
	if ws == "" {
		ws = a.wt(env)
	} else {
		ws = under(env.Dir, ws)
	}
	specRel := "docs/superpowers/specs/tinycalc/tinycalc-design.md"
	goal := in.Inputs["GOAL"]
	if goal == "" {
		goal = "Add Add, Sub, and Mul to tinycalc."
	}
	if err := writeFile(ws, specRel, specText(goal)); err != nil {
		return nil, err
	}
	if _, err := commit(ws, "tinycalc: design spec", specRel); err != nil {
		return nil, err
	}
	leaves := a.exp.Leaves
	if len(leaves) == 0 {
		leaves = []string{"Add with tests", "Sub with tests", "Mul with tests"}
	}
	idByTitle := map[string]string{}
	for i, title := range leaves {
		idByTitle[title] = fmt.Sprintf("T%d", i+1)
	}
	tasks := make([]map[string]any, 0, len(leaves))
	for _, title := range leaves {
		var after []string
		for _, edge := range a.exp.Edges {
			if edge.Dependent == title {
				if bid := idByTitle[edge.Blocker]; bid != "" {
					after = append(after, bid)
				}
			}
		}
		t := map[string]any{
			"id":    idByTitle[title],
			"title": title,
			"goal":  "Implement " + title + " cleanly with unit tests.",
			"paths": []string{"calc.go", "calc_test.go"},
		}
		if len(after) > 0 {
			t["after"] = after
		}
		tasks = append(tasks, t)
	}
	return json.Marshal(map[string]any{
		"specPath": specRel,
		"summary":  "Implement Add, Sub, and Mul with focused tests.",
		"requirementChecklist": []map[string]string{
			{"id": "R1", "text": "Add(a, b int) int returns a+b with focused tests"},
			{"id": "R2", "text": "Sub(a, b int) int returns a-b with focused tests"},
			{"id": "R3", "text": "Mul(a, b int) int returns a*b using Add with focused tests"},
		},
		"tasks": tasks,
	})
}

const (
	calcHeader = "package tinycalc\n"
	testHeader = "package tinycalc\n\nimport \"testing\"\n"
)

func withFunc(existing, header, code string) string {
	if !strings.HasPrefix(existing, "package ") {
		existing = header
	}
	if strings.Contains(existing, code) {
		return existing
	}
	return strings.TrimRight(existing, "\n") + "\n\n" + code + "\n"
}

var taskFiles = []struct{ name, header string }{{"calc.go", calcHeader}, {"calc_test.go", testHeader}}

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

func (a tinycalc) funcNameForTask(in wf.Instruction) (string, error) {
	id := strings.TrimSpace(in.Inputs["TASK_ID"])
	if title := strings.TrimSpace(in.Inputs["TASK_TITLE"]); title != "" {
		name, _, _ := strings.Cut(title, " ")
		if _, ok := funcCode[name]; ok {
			return name, nil
		}
	}
	leaves := a.exp.Leaves
	if len(leaves) == 0 {
		leaves = []string{"Add with tests", "Sub with tests", "Mul with tests"}
	}
	for i, title := range leaves {
		if id == fmt.Sprintf("T%d", i+1) {
			name, _, _ := strings.Cut(title, " ")
			if _, ok := funcCode[name]; ok {
				return name, nil
			}
		}
	}
	return "", fmt.Errorf("cannot map task %q to tinycalc function", id)
}

func (a tinycalc) taskWorker(in wf.Instruction, env Env) (json.RawMessage, error) {
	tw := strings.TrimSpace(in.Inputs["WORKTREE"])
	if tw == "" {
		return nil, fmt.Errorf("TaskWorker instruction lacks WORKTREE")
	}
	tw = under(env.Dir, tw)
	name, err := a.funcNameForTask(in)
	if err != nil {
		// Fix mode with no leaf match just checks tests and returns HEAD.
		if _, runErr := run(tw, "go", "test", "./..."); runErr != nil {
			return nil, runErr
		}
		head, herr := run(tw, "git", "rev-parse", "HEAD")
		if herr != nil {
			return nil, herr
		}
		return json.Marshal(map[string]any{"head": head, "testsPassed": true, "summary": "verified fixes"})
	}
	code := funcCode[name]
	for i, f := range taskFiles {
		b, rerr := os.ReadFile(filepath.Join(tw, f.name))
		if rerr != nil && !os.IsNotExist(rerr) {
			return nil, rerr
		}
		if werr := writeFile(tw, f.name, withFunc(string(b), f.header, code[i])); werr != nil {
			return nil, werr
		}
	}
	if _, err := run(tw, "go", "test", "./..."); err != nil {
		return nil, err
	}
	head, err := commit(tw, name+" with tests", "calc.go", "calc_test.go")
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"head":        head,
		"testsPassed": true,
		"summary":     "implemented and tested " + name,
	})
}

func (a tinycalc) rebaseFix(in wf.Instruction, env Env) (json.RawMessage, error) {
	tw := under(env.Dir, strings.TrimSpace(in.Inputs["WORKTREE"]))
	onto := strings.TrimSpace(in.Inputs["INTEGRATION_HEAD"])
	if tw == "" || onto == "" {
		return nil, fmt.Errorf("RebaseFix lacks WORKTREE or INTEGRATION_HEAD")
	}
	name, err := a.funcNameForTask(in)
	if err != nil {
		name = ""
	}
	if _, rerr := run(tw, "git", "rebase", onto); rerr != nil {
		if name == "" {
			return nil, rerr
		}
		code := funcCode[name]
		for i, f := range taskFiles {
			base, _ := run(tw, "git", "show", onto+":"+f.name)
			if werr := writeFile(tw, f.name, withFunc(base, f.header, code[i])); werr != nil {
				return nil, werr
			}
		}
		if _, err := run(tw, "git", "add", "calc.go", "calc_test.go"); err != nil {
			return nil, err
		}
		if _, err := run(tw, "env", "GIT_EDITOR=true", "git", "-c", "commit.gpgsign=false", "rebase", "--continue"); err != nil {
			return nil, err
		}
	}
	if _, err := run(tw, "go", "test", "./..."); err != nil {
		return nil, err
	}
	head, err := run(tw, "git", "rev-parse", "HEAD")
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"head":        head,
		"testsPassed": true,
		"summary":     "rebased cleanly and verified tests",
	})
}

func (a tinycalc) verifyRecover(in wf.Instruction, env Env) (json.RawMessage, error) {
	wt := under(env.Dir, strings.TrimSpace(in.Inputs["WORKTREE"]))
	if wt == "" {
		wt = a.wt(env)
	}
	if _, err := run(wt, "go", "test", "./..."); err != nil {
		return nil, err
	}
	head, err := commit(wt, "tinycalc: verify recover", ".")
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{
		"head":        head,
		"testsPassed": true,
		"summary":     "verified suite on integration branch",
	})
}

func specText(goal string) string {
	return "# tinycalc design\n\n## Goal\n\n" + goal + "\n\n## Acceptance\n\n" +
		"- Add(a, b int) int returns a+b with focused tests.\n" +
		"- Sub(a, b int) int returns a-b with focused tests.\n" +
		"- Mul(a, b int) int returns a*b using Add with focused tests.\n"
}
