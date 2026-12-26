package superauto

import (
	"encoding/json"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type productCritiquePrepOut struct {
	Round                 string               `json:"round"`
	CritiqueMode          RoastDepth           `json:"critiqueMode"`
	Goal                  string               `json:"goal"`
	NFR                   string               `json:"nfr,omitempty"`
	Worktree              string               `json:"integrationWorktree,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Branch                string               `json:"integrationBr,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	SpecPath              string               `json:"specPath"`
	FullSpecPath          string               `json:"fullSpecPath,omitempty"`
	SuiteCommand          string               `json:"suiteCommand"`
	BuildCommand          string               `json:"buildCommand,omitempty"`
	RequirementChecklist  string               `json:"requirementChecklist,omitempty"`
	PriorSummary          string               `json:"priorSummary,omitempty"`
	PriorDefects          string               `json:"priorDefects,omitempty"`
	PriorFixSummary       string               `json:"priorFixSummary,omitempty"`
	ScenarioReplayReport  CritiqueReplayReport `json:"scenarioReplayReport,omitempty"`
	ScenarioReplaySummary string               `json:"scenarioReplaySummary,omitempty"`
	ScenarioReplayFailed  int                  `json:"scenarioReplayFailed,omitempty"`
}

var brittleTestCountRE = regexp.MustCompile(`(?i)(?:^\s*\d+\s+passed\s*$|\b\d+\s+(?:tests?|specs?|assertions?|checks?|cases?)\s+passed\b|\b\d+\s+passed,\s+\d+\s+(?:failed|skipped)\b)`)

func validateProductCritique(o ProductCritiqueOutput) error {
	return validateProductCritiqueWithSuite(o, "")
}

func validateProductCritiqueWithSuite(o ProductCritiqueOutput, suiteCommand string) error {
	switch o.Verdict {
	case "pass", "revise":
	default:
		return fmt.Errorf("verdict must be pass or revise")
	}
	summary := strings.TrimSpace(o.Summary)
	if summary == "" {
		return fmt.Errorf("summary is required")
	}
	if o.Verdict == "pass" {
		if len(summary) < 20 {
			return fmt.Errorf("pass summary must cite the concrete end-to-end checks actually executed")
		}
	}
	if o.Verdict == "revise" && len(o.Defects) == 0 {
		return fmt.Errorf("defects must be non-empty when verdict is revise")
	}
	for i, d := range o.Defects {
		normSev := strings.TrimSpace(string(d.Severity))
		if o.Verdict == "pass" && (strings.EqualFold(normSev, string(SeverityBlocking)) || strings.EqualFold(normSev, string(SeverityShouldFix))) {
			return fmt.Errorf("defect[%d]: verdict pass cannot include Blocking or Should-fix defects", i)
		}
		switch d.Severity {
		case SeverityBlocking, SeverityShouldFix, SeverityNit:
		default:
			return fmt.Errorf("defect[%d]: severity must be Blocking, Should-fix, or Nit", i)
		}
		if strings.TrimSpace(d.Area) == "" {
			return fmt.Errorf("defect[%d]: area is required", i)
		}
		if strings.TrimSpace(d.Observed) == "" {
			return fmt.Errorf("defect[%d]: observed is required", i)
		}
		if strings.TrimSpace(d.Expected) == "" {
			return fmt.Errorf("defect[%d]: expected is required", i)
		}
		if strings.TrimSpace(d.FixGuidance) == "" {
			return fmt.Errorf("defect[%d]: fixGuidance is required", i)
		}
	}
	for i, req := range o.UnverifiedRequirements {
		if strings.TrimSpace(req) == "" {
			return fmt.Errorf("unverifiedRequirements[%d] cannot be blank", i)
		}
	}
	normSuite := oneLine(suiteCommand)
	seenScenario := make(map[string]bool, len(o.Scenarios))
	for i, sc := range o.Scenarios {
		id := strings.TrimSpace(sc.ID)
		if id == "" {
			return fmt.Errorf("scenarios[%d]: id is required", i)
		}
		if seenScenario[id] {
			return fmt.Errorf("scenarios[%d]: duplicate scenario id %q", i, id)
		}
		seenScenario[id] = true
		if strings.TrimSpace(sc.Title) == "" {
			return fmt.Errorf("scenarios[%d] (%s): title is required", i, id)
		}
		if strings.TrimSpace(sc.Command) == "" {
			return fmt.Errorf("scenarios[%d] (%s): command is required", i, id)
		}
		if normSuite != "" && oneLine(sc.Command) == normSuite {
			return fmt.Errorf("scenarios[%d] (%s): do not put SUITE_COMMAND in a CritiqueScenario (VerifySuite runs the full test suite separately); author focused end-to-end user scenarios instead", i, id)
		}
		if strings.TrimSpace(sc.ExpectedOutput) != "" && brittleTestCountRE.MatchString(sc.ExpectedOutput) {
			return fmt.Errorf("scenarios[%d] (%s): expectedOutput %q asserts a brittle exact test count (adding tests in FixTasks will change counts); assert domain-specific observable output instead", i, id, sc.ExpectedOutput)
		}
		switch sc.Status {
		case "pass", "fail":
		default:
			return fmt.Errorf("scenarios[%d] (%s): status must be pass or fail", i, id)
		}
		if len(sc.Supersedes) > 0 && sc.Status != "pass" {
			return fmt.Errorf("scenarios[%d] (%s): only a passing scenario (status \"pass\") can supersede a timed-out Round-1 scenario", i, id)
		}
		for j, sup := range sc.Supersedes {
			if strings.TrimSpace(sup) == "" {
				return fmt.Errorf("scenarios[%d] (%s): supersedes[%d] cannot be blank", i, id, j)
			}
		}
		if strings.TrimSpace(sc.Observed) == "" {
			return fmt.Errorf("scenarios[%d] (%s): observed is required", i, id)
		}
		if o.Verdict == "pass" && sc.Status == "fail" {
			return fmt.Errorf("scenarios[%d] (%s): verdict pass cannot include failing scenario", i, id)
		}
	}
	return nil
}

func validateProductCritiqueVerify(o ProductCritiqueOutput, prep productCritiquePrepOut) error {
	if err := validateProductCritiqueWithSuite(o, prep.SuiteCommand); err != nil {
		return err
	}
	if o.Verdict != "pass" {
		return nil
	}
	rep := prep.ScenarioReplayReport
	if rep.ReplayUnavailable || (prep.ScenarioReplayFailed > 0 && !rep.Ran) {
		why := oneLine(rep.UnavailableReason)
		if why == "" {
			why = "replay unavailable"
		}
		return fmt.Errorf("verdict cannot be \"pass\" when deterministic scenario replay was unavailable at current HEAD (%s); report remaining defects or unavailability with verdict \"revise\"", why)
	}
	var nonTimeoutFailed []string
	var timedOutIDs []string
	for _, r := range rep.Results {
		if r.Passed {
			continue
		}
		if r.TimedOut || r.ActualExit == 124 {
			timedOutIDs = append(timedOutIDs, strings.TrimSpace(r.ID))
		} else {
			nonTimeoutFailed = append(nonTimeoutFailed, strings.TrimSpace(r.ID))
		}
	}
	if len(nonTimeoutFailed) > 0 {
		return fmt.Errorf("verdict cannot be \"pass\" when %d deterministic scenario replay check(s) failed at current HEAD (%s); report remaining defects with verdict \"revise\"", len(nonTimeoutFailed), strings.Join(nonTimeoutFailed, ", "))
	}
	if len(timedOutIDs) > 0 {
		supersededByPass := make(map[string]bool)
		for _, sc := range o.Scenarios {
			if sc.Status != "pass" {
				continue
			}
			for _, sid := range sc.Supersedes {
				addScenarioIDAliases(supersededByPass, sid)
			}
		}
		var unsuperseded []string
		for _, tid := range timedOutIDs {
			if !matchesScenarioIDAliases(supersededByPass, tid) {
				unsuperseded = append(unsuperseded, tid)
			}
		}
		if len(unsuperseded) > 0 {
			return fmt.Errorf("verdict cannot be \"pass\" when timed-out Round-1 scenario replay check(s) [%s] were not superseded; either report verdict \"revise\" or replace each timed-out scenario with focused passing scenario(s) declaring supersedes: [%q]", strings.Join(unsuperseded, ", "), namespaceScenarioID(1, unsuperseded[0]))
		}
	} else if prep.ScenarioReplayFailed > 0 {
		return fmt.Errorf("verdict cannot be \"pass\" when %d deterministic scenario replay check(s) failed at current HEAD; report remaining defects with verdict \"revise\"", prep.ScenarioReplayFailed)
	}
	return nil
}

func addScenarioIDAliases(m map[string]bool, rawID string) {
	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" {
		return
	}
	m[trimmed] = true
	m[namespaceScenarioID(1, trimmed)] = true
	if stripped, ok := strings.CutPrefix(trimmed, "R1-"); ok && stripped != "" {
		m[stripped] = true
	}
}

func matchesScenarioIDAliases(m map[string]bool, rawID string) bool {
	trimmed := strings.TrimSpace(rawID)
	if trimmed == "" {
		return false
	}
	if m[trimmed] || m[namespaceScenarioID(1, trimmed)] {
		return true
	}
	if stripped, ok := strings.CutPrefix(trimmed, "R1-"); ok && stripped != "" && m[stripped] {
		return true
	}
	return false
}

func productDefectsToFindings(defects []ProductDefect) (blocking, shouldFix []ReportFinding) {
	for _, f := range productDefectsToUnifiedFindings(defects) {
		if f.Severity == SeverityBlocking {
			blocking = append(blocking, f)
		} else if f.Severity == SeverityShouldFix {
			shouldFix = append(shouldFix, f)
		}
	}
	return blocking, shouldFix
}

func productDefectsToUnifiedFindings(defects []ProductDefect) []ReportFinding {
	var out []ReportFinding
	seq := 0
	for _, d := range defects {
		var sev RoastSeverity
		switch {
		case strings.EqualFold(strings.TrimSpace(string(d.Severity)), string(SeverityBlocking)):
			sev = SeverityBlocking
		case strings.EqualFold(strings.TrimSpace(string(d.Severity)), string(SeverityShouldFix)):
			sev = SeverityShouldFix
		default:
			continue
		}
		seq++
		area := strings.TrimSpace(d.Area)
		obs := strings.TrimSpace(d.Observed)
		exp := strings.TrimSpace(d.Expected)
		fix := strings.TrimSpace(d.FixGuidance)
		out = append(out, ReportFinding{
			FindingID: fmt.Sprintf("PC%d", seq),
			LedgerID:  RoastID("product-critique:"+area, obs),
			Severity:  sev,
			Location:  area,
			Paths:     d.Paths,
			Claim:     fmt.Sprintf("[ProductCritique] %s (expected: %s)", obs, exp),
			Evidence:  fix,
			FixShape:  fix,
		})
	}
	return out
}

func productCritiqueCheck[S any](prepState *wf.Compute[S, productCritiquePrepOut]) wf.Check[ProductCritiqueOutput] {
	validPass := ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran end-to-end checks on normal, edge, and invalid inputs; all outputs and exit codes matched GOAL.",
		Defects: []ProductDefect{},
	}
	return wf.Checkf("product-critique-output", func(o ProductCritiqueOutput, c wf.Ctx) error {
		var suiteCmd string
		if prepState != nil && c != nil {
			suiteCmd = wf.ComputedOf(c, prepState).SuiteCommand
		}
		return validateProductCritiqueWithSuite(o, suiteCmd)
	}).
		Accepts(validPass).
		Refuses(ProductCritiqueOutput{Verdict: "revise", Summary: "Needs fixes."}, "defects must be non-empty when verdict is revise")
}

func productCritiqueVerifyCheck[S any](prepState *wf.Compute[S, productCritiquePrepOut]) wf.Check[ProductCritiqueOutput] {
	validPass := ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran end-to-end checks on normal, edge, and invalid inputs; all outputs and exit codes matched GOAL.",
		Defects: []ProductDefect{},
	}
	return wf.Checkf("product-critique-verify-output", func(o ProductCritiqueOutput, c wf.Ctx) error {
		var prep productCritiquePrepOut
		if prepState != nil && c != nil {
			prep = wf.ComputedOf(c, prepState)
		}
		return validateProductCritiqueVerify(o, prep)
	}).
		Accepts(validPass).
		Refuses(ProductCritiqueOutput{Verdict: "revise", Summary: "Needs fixes."}, "defects must be non-empty when verdict is revise")
}

func formatProductDefects(defects []ProductDefect) string {
	if len(defects) == 0 {
		return "none"
	}
	var b strings.Builder
	for i, d := range defects {
		if i > 0 {
			b.WriteString("\n\n")
		}
		fmt.Fprintf(&b, "%d. [%s] %s\n   Observed: %s\n   Expected: %s\n   Fix guidance: %s",
			i+1, d.Severity, strings.TrimSpace(d.Area), strings.TrimSpace(d.Observed), strings.TrimSpace(d.Expected), strings.TrimSpace(d.FixGuidance))
		if len(d.Paths) > 0 {
			paths := make([]string, len(d.Paths))
			for j, p := range d.Paths {
				paths[j] = p.String()
			}
			fmt.Fprintf(&b, "\n   Paths: %s", strings.Join(paths, ", "))
		}
	}
	return b.String()
}

// CritiqueScenariosRecord is persisted at {records}/critique-scenarios.json.
type CritiqueScenariosRecord struct {
	Round     int                `json:"round"`
	Scenarios []CritiqueScenario `json:"scenarios"`
}

// CritiqueScenarioReplay records one deterministic replay of a CritiqueScenario.
type CritiqueScenarioReplay struct {
	ID                string   `json:"id"`
	Title             string   `json:"title"`
	RequirementIDs    []string `json:"requirementIds,omitempty"`
	Command           string   `json:"command"`
	PriorStatus       string   `json:"priorStatus"`
	ExpectedExit      int      `json:"expectedExit"`
	ExpectedOutput    string   `json:"expectedOutput,omitempty"`
	ActualExit        int      `json:"actualExit"`
	Passed            bool     `json:"passed"`
	TimedOut          bool     `json:"timedOut,omitempty"`
	OutputTail        string   `json:"outputTail,omitempty"`
	EvaluatedSHA      string   `json:"evaluatedSha,omitempty"`
	ReplayUnavailable bool     `json:"replayUnavailable,omitempty"`
	UnavailableReason string   `json:"unavailableReason,omitempty"`
}

// CritiqueReplayReport aggregates deterministic CritiqueScenario replay results.
type CritiqueReplayReport struct {
	Ran               bool                     `json:"ran"`
	ReplayUnavailable bool                     `json:"replayUnavailable,omitempty"`
	UnavailableReason string                   `json:"unavailableReason,omitempty"`
	EvaluatedSHA      string                   `json:"evaluatedSha,omitempty"`
	Total             int                      `json:"total"`
	Passed            int                      `json:"passed"`
	Failed            int                      `json:"failed"`
	TimedOutCount     int                      `json:"timedOutCount,omitempty"`
	Results           []CritiqueScenarioReplay `json:"results,omitempty"`
}

// CritiqueScenarioReplayItem is one wf.Map item replaying a single CritiqueScenario
// in its own shell.Observe budget.
type CritiqueScenarioReplayItem struct {
	Key            string   `json:"key"`
	ScenarioID     string   `json:"scenarioId"`
	Title          string   `json:"title"`
	RequirementIDs []string `json:"requirementIds,omitempty"`
	Command        string   `json:"command"`
	PriorStatus    string   `json:"priorStatus"`
	ExpectedExit   int      `json:"expectedExit"`
	ExpectedOutput string   `json:"expectedOutput,omitempty"`
	ReqJSON        string   `json:"reqJson"`
}

type critiqueSingleReplayReq struct {
	IntegrationWorktree string           `json:"integrationWorktree"`
	Scenario            CritiqueScenario `json:"scenario"`
}

func critiqueScenarioReplayItemKey(it CritiqueScenarioReplayItem) string {
	return it.Key
}

func buildCritiqueScenarioReplayItems(integrationWorktree string, scenarios []CritiqueScenario) []CritiqueScenarioReplayItem {
	wt := strings.TrimSpace(integrationWorktree)
	if wt == "" || len(scenarios) == 0 {
		return nil
	}
	items := make([]CritiqueScenarioReplayItem, 0, len(scenarios))
	seenKey := make(map[string]bool, len(scenarios))
	for i, sc := range scenarios {
		key := strings.TrimSpace(sc.ID)
		if key == "" || seenKey[key] {
			key = fmt.Sprintf("S%d", i+1)
		}
		seenKey[key] = true
		cp := sc
		if strings.TrimSpace(cp.ID) == "" {
			cp.ID = key
		}
		raw, err := json.Marshal(critiqueSingleReplayReq{
			IntegrationWorktree: wt,
			Scenario:            cp,
		})
		if err != nil {
			continue
		}
		items = append(items, CritiqueScenarioReplayItem{
			Key:            key,
			ScenarioID:     cp.ID,
			Title:          cp.Title,
			RequirementIDs: slices.Clone(cp.RequirementIDs),
			Command:        cp.Command,
			PriorStatus:    cp.Status,
			ExpectedExit:   cp.ExpectedExit,
			ExpectedOutput: cp.ExpectedOutput,
			ReqJSON:        string(raw),
		})
	}
	return items
}

var namespacedScenarioIDRE = regexp.MustCompile(`^R[1-9][0-9]*-`)

func namespaceScenarioID(round int, id string) string {
	trimmed := strings.TrimSpace(id)
	if trimmed == "" {
		return ""
	}
	if round <= 0 || namespacedScenarioIDRE.MatchString(trimmed) {
		return trimmed
	}
	return fmt.Sprintf("R%d-%s", round, trimmed)
}

func scenarioCommandSignature(sc CritiqueScenario) string {
	return fmt.Sprintf("%s\x00%d\x00%s", strings.TrimSpace(sc.Command), sc.ExpectedExit, sc.ExpectedOutput)
}

// mergeCritiqueScenarios namespaces scenario IDs by round (R1-S1, R2-S1, ...) so
// Round 2 S1 never overwrites an unrelated Round 1 S1, promotes any Round 1
// failing scenario whose deterministic Round 2 replay passed to status "pass",
// and retires any Round 1 timed-out scenario superseded by a passing Round 2 scenario.
func mergeCritiqueScenarios(r1, r2 []CritiqueScenario, r1Replay CritiqueReplayReport) []CritiqueScenario {
	if len(r1) == 0 && len(r2) == 0 {
		return nil
	}
	replayedPass := make(map[string]bool, len(r1Replay.Results)*2)
	replayedTimedOut := make(map[string]bool, len(r1Replay.Results)*2)
	for _, r := range r1Replay.Results {
		if r.Passed {
			addScenarioIDAliases(replayedPass, r.ID)
		} else if r.TimedOut || r.ActualExit == 124 {
			addScenarioIDAliases(replayedTimedOut, r.ID)
		}
	}

	supersededByPass := make(map[string]bool)
	for _, sc := range r2 {
		if sc.Status != "pass" {
			continue
		}
		for _, sid := range sc.Supersedes {
			addScenarioIDAliases(supersededByPass, sid)
		}
	}

	out := make([]CritiqueScenario, 0, len(r1)+len(r2))
	idxBySig := make(map[string]int, len(r1)+len(r2))
	seenID := make(map[string]bool, len(r1)+len(r2))

	for _, sc := range r1 {
		origID := strings.TrimSpace(sc.ID)
		if matchesScenarioIDAliases(replayedTimedOut, origID) && matchesScenarioIDAliases(supersededByPass, origID) {
			continue
		}
		cp := sc
		cp.ID = namespaceScenarioID(1, origID)
		if cp.Status == "fail" && matchesScenarioIDAliases(replayedPass, origID) {
			cp.Status = "pass"
		}
		seenID[cp.ID] = true
		idxBySig[scenarioCommandSignature(cp)] = len(out)
		out = append(out, cp)
	}

	for _, sc := range r2 {
		cp := sc
		cp.ID = namespaceScenarioID(2, sc.ID)
		sig := scenarioCommandSignature(cp)
		if idx, exists := idxBySig[sig]; exists {
			for _, reqID := range cp.RequirementIDs {
				if !slices.Contains(out[idx].RequirementIDs, reqID) {
					out[idx].RequirementIDs = append(out[idx].RequirementIDs, reqID)
				}
			}
			if cp.Status == "pass" {
				out[idx].Status = "pass"
			}
			if strings.TrimSpace(cp.Observed) != "" {
				out[idx].Observed = cp.Observed
			}
			continue
		}
		if seenID[cp.ID] {
			cp.ID = fmt.Sprintf("%s-%d", cp.ID, len(out)+1)
		}
		seenID[cp.ID] = true
		idxBySig[sig] = len(out)
		out = append(out, cp)
	}
	return out
}

func serializeCritiqueScenarios(round int, scenarios []CritiqueScenario) (jsonText string, hasPassing bool) {
	for _, sc := range scenarios {
		if sc.Status == "pass" {
			hasPassing = true
			break
		}
	}
	rec := CritiqueScenariosRecord{
		Round:     round,
		Scenarios: scenarios,
	}
	if rec.Scenarios == nil {
		rec.Scenarios = []CritiqueScenario{}
	}
	raw, _ := json.MarshalIndent(rec, "", "  ")
	return string(raw) + "\n", hasPassing
}

// critiqueSingleReplayTimeoutSec leaves 30s of clean process-group kill and
// disposable worktree teardown headroom below shell.Observe's 600s (10m) engine cap.
const critiqueSingleReplayPy = `import json, os, shutil, signal, subprocess, sys, tempfile, time
` + pyLinkNodeModulesHelper + `
def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

records_anchor = ""
if len(sys.argv) >= 2:
    records_anchor = sys.argv[1].strip()

raw_in = sys.stdin.read().strip()
if not raw_in:
    emit(dict(replayUnavailable=True, unavailableReason="empty critique scenario replay request"))

try:
    req = json.loads(raw_in)
except Exception as ex:
    emit(dict(replayUnavailable=True, unavailableReason="invalid critique replay request: " + str(ex)))

wt = str(req.get("integrationWorktree") or "").strip()
sc = req.get("scenario")
if not wt or not isinstance(sc, dict):
    emit(dict(replayUnavailable=True, unavailableReason="missing worktree or scenario in replay request"))

sid = str(sc.get("id") or "")
title = str(sc.get("title") or "")
reqs = list(sc.get("requirementIds") or [])
cmd = str(sc.get("command") or "")
prior_status = str(sc.get("status") or "")
exp_exit = int(sc.get("expectedExit") or 0)
exp_out = str(sc.get("expectedOutput") or "")

def emit_unavail(reason, sha_val=""):
    emit(dict(
        id=sid,
        title=title,
        requirementIds=reqs,
        command=cmd,
        priorStatus=prior_status,
        expectedExit=exp_exit,
        expectedOutput=exp_out,
        actualExit=125,
        passed=False,
        evaluatedSha=sha_val,
        replayUnavailable=True,
        unavailableReason=reason,
    ))

if not os.path.isdir(wt):
    emit_unavail("integration worktree missing")

p_head = subprocess.run(["git", "-C", wt, "rev-parse", "HEAD"], capture_output=True, text=True)
if p_head.returncode != 0 or not p_head.stdout.strip():
    emit_unavail("integration worktree HEAD unavailable")
head_sha = p_head.stdout.strip()

def resolve_replay_base():
    if records_anchor:
        abs_anc = os.path.abspath(records_anchor)
        rec_dir = os.path.dirname(abs_anc)
        run_dir = os.path.dirname(rec_dir)
        if run_dir and os.path.isdir(run_dir):
            return os.path.join(run_dir, "replay-wt")
    p_cg = subprocess.run(["git", "-C", wt, "rev-parse", "--git-common-dir"], capture_output=True, text=True)
    if p_cg.returncode == 0 and p_cg.stdout.strip():
        cg = p_cg.stdout.strip()
        if not os.path.isabs(cg):
            cg = os.path.abspath(os.path.join(wt, cg))
        return os.path.join(cg, "spw-replay-wt")
    return os.path.join(os.path.dirname(os.path.abspath(wt)), ".spw-replay-wt")

def pid_alive(pid_n):
    if pid_n <= 0:
        return False
    try:
        os.kill(pid_n, 0)
        return True
    except ProcessLookupError:
        return False
    except PermissionError:
        return True
    except Exception:
        return False

def prune_stale_worktrees(base_dir):
    if not os.path.isdir(base_dir):
        return
    now_t = time.time()
    try:
        entries = list(os.listdir(base_dir))
    except Exception:
        return
    pruned_any = False
    for name in entries:
        if not name.startswith("spw-wt-"):
            continue
        full_p = os.path.join(base_dir, name)
        parts = name.split("-")
        stale = False
        if len(parts) >= 4 and parts[2].isdigit():
            stale = not pid_alive(int(parts[2]))
        else:
            try:
                stale = (now_t - os.path.getmtime(full_p)) > 900
            except Exception:
                stale = True
        if stale:
            pruned_any = True
            for sub in ("tree", "pre", "post"):
                sub_p = os.path.join(full_p, sub)
                if os.path.exists(sub_p):
                    subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", sub_p], capture_output=True)
            subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", full_p], capture_output=True)
            shutil.rmtree(full_p, ignore_errors=True)
    if pruned_any:
        subprocess.run(["git", "-C", wt, "worktree", "prune"], capture_output=True)

replay_base = resolve_replay_base()
os.makedirs(replay_base, exist_ok=True)
prune_stale_worktrees(replay_base)

holder_dir = tempfile.mkdtemp(prefix="spw-wt-" + str(os.getpid()) + "-", dir=replay_base)
replay_wt = os.path.join(holder_dir, "tree")
active_pgid = [None]
cleaned = [False]

def cleanup_all():
    if cleaned[0]:
        return
    cleaned[0] = True
    pg = active_pgid[0]
    if pg is not None:
        try:
            os.killpg(pg, signal.SIGKILL)
        except Exception:
            pass
    if os.path.exists(replay_wt):
        for attempt in range(3):
            r_rm = subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", replay_wt], capture_output=True)
            if r_rm.returncode == 0 or not os.path.exists(replay_wt):
                break
            time.sleep(0.2 * (attempt + 1))
    shutil.rmtree(holder_dir, ignore_errors=True)
    subprocess.run(["git", "-C", wt, "worktree", "prune"], capture_output=True)

def on_signal(signum, _frame):
    cleanup_all()
    os._exit(128 + signum)

signal.signal(signal.SIGTERM, on_signal)
signal.signal(signal.SIGINT, on_signal)

sc_timeout = 570.0
actual_exit = 1
timed_out = False
combined = ""

try:
    added_ok = False
    for attempt in range(3):
        r_add = subprocess.run(["git", "-C", wt, "worktree", "add", "-q", "--detach", replay_wt, head_sha], capture_output=True, text=True)
        if r_add.returncode == 0:
            added_ok = True
            break
        shutil.rmtree(replay_wt, ignore_errors=True)
        subprocess.run(["git", "-C", wt, "worktree", "prune"], capture_output=True)
        time.sleep(0.25 * (attempt + 1))
    if not added_ok:
        cleanup_all()
        emit_unavail("critique replay disposable worktree setup failed", head_sha)
    link_node_modules(wt, replay_wt)

    tmp_dir = tempfile.mkdtemp(prefix="scratch-", dir=holder_dir)
    env = dict(os.environ)
    env["CRITIQUE_SCRATCH"] = tmp_dir
    proc = None
    try:
        proc = subprocess.Popen(
            ["bash", "-c", cmd],
            cwd=replay_wt,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            errors="replace",
            start_new_session=True,
        )
        active_pgid[0] = proc.pid
        o_raw, e_raw = proc.communicate(timeout=sc_timeout)
        active_pgid[0] = None
        actual_exit = proc.returncode
        o_s = o_raw or ""
        e_s = e_raw or ""
        if o_s and e_s:
            combined = o_s + "\n" + e_s
        else:
            combined = o_s or e_s
    except subprocess.TimeoutExpired:
        timed_out = True
        actual_exit = 124
        if proc is not None:
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except Exception:
                pass
            try:
                proc.communicate(timeout=2)
            except Exception:
                pass
        active_pgid[0] = None
        combined = "scenario command timed out after %ds" % int(sc_timeout)
    except Exception as ex:
        active_pgid[0] = None
        actual_exit = 125
        combined = "scenario execution error: " + str(ex)
    finally:
        active_pgid[0] = None
        shutil.rmtree(tmp_dir, ignore_errors=True)
finally:
    cleanup_all()

if actual_exit == 124:
    timed_out = True

ok = (not timed_out) and (actual_exit == exp_exit)
if ok and exp_out != "":
    ok = (exp_out in combined)

tail = combined.strip()
if len(tail) > 1200:
    tail = "... (truncated)\n" + tail[-1200:]

emit(dict(
    id=sid,
    title=title,
    requirementIds=reqs,
    command=cmd,
    priorStatus=prior_status,
    expectedExit=exp_exit,
    expectedOutput=exp_out,
    actualExit=actual_exit,
    passed=ok,
    timedOut=timed_out,
    outputTail=tail,
    evaluatedSha=head_sha,
))
`

func observeSingleCritiqueScenarioReplay() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", critiqueSingleReplayPy, inRecords(CritiqueScenariosPath)).
			WithStdin("{reqJson}").
			In("."),
	)
}

func unavailableScenarioReplay(in CritiqueScenarioReplayItem, reason string) CritiqueScenarioReplay {
	id := strings.TrimSpace(in.ScenarioID)
	if id == "" {
		id = in.Key
	}
	timedOut := strings.Contains(strings.ToLower(reason), "timeout") || strings.Contains(strings.ToLower(reason), "deadline")
	exitCode := 125
	if timedOut {
		exitCode = 124
	}
	return CritiqueScenarioReplay{
		ID:                id,
		Title:             in.Title,
		RequirementIDs:    slices.Clone(in.RequirementIDs),
		Command:           in.Command,
		PriorStatus:       in.PriorStatus,
		ExpectedExit:      in.ExpectedExit,
		ExpectedOutput:    in.ExpectedOutput,
		ActualExit:        exitCode,
		Passed:            false,
		TimedOut:          timedOut,
		ReplayUnavailable: !timedOut,
		UnavailableReason: reason,
		OutputTail:        reason,
	}
}

func decodeSingleCritiqueScenarioReplay(in CritiqueScenarioReplayItem, res shell.Result, err error) CritiqueScenarioReplay {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		reason := "critique scenario replay failed"
		if err != nil {
			reason += ": " + oneLine(err.Error())
		} else if se := strings.TrimSpace(res.Stderr); se != "" {
			reason += ": " + truncateTail(oneLine(se), 300)
		}
		return unavailableScenarioReplay(in, reason)
	}
	var out CritiqueScenarioReplay
	if jerr := json.Unmarshal([]byte(res.Stdout), &out); jerr != nil {
		return unavailableScenarioReplay(in, "critique scenario replay output malformed")
	}
	if strings.TrimSpace(out.ID) == "" {
		out.ID = strings.TrimSpace(in.ScenarioID)
		if out.ID == "" {
			out.ID = in.Key
		}
	}
	return out
}

func critiqueScenarioReplayChild() wf.Child[CritiqueScenarioReplayItem, CritiqueScenarioReplay] {
	type (
		ReplayScenario     struct{}
		ReplayScenarioDone struct{}
	)
	d := wf.New("critique-scenario-replay")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	obs := observeSingleCritiqueScenarioReplay()
	replay := wf.NewCompute[ReplayScenario](d, func(c wf.Ctx) (CritiqueScenarioReplay, error) {
		in := wf.InputOf[CritiqueScenarioReplayItem](c)
		res, err := wf.Observed(c, obs)
		return decodeSingleCritiqueScenarioReplay(in, res, err), nil
	}).Observes(obs)
	done := wf.NewTerminal[ReplayScenarioDone](d, wf.Success)

	replay.ThenTo(done, "scenario replay completed")
	fallback := replay.To(done, "scenario replay observation failed")
	replay.Retry(wf.Attempts(1, fallback).OnClass(wf.Blocked, fallback).OnClass(wf.Unavailable, fallback))

	wf.Yield(done, func(c wf.Ctx) CritiqueScenarioReplay {
		r := wf.ComputedOf(c, replay)
		if strings.TrimSpace(r.ID) != "" || r.ReplayUnavailable {
			return r
		}
		return unavailableScenarioReplay(wf.InputOf[CritiqueScenarioReplayItem](c), "critique scenario replay did not complete")
	})

	return wf.Typed[CritiqueScenarioReplayItem, CritiqueScenarioReplay](d)
}

func aggregateCritiqueScenarioReplays(expected []CritiqueScenarioReplayItem, cached []CritiqueScenarioReplay, joined wf.MapResult[string, CritiqueScenarioReplay]) CritiqueReplayReport {
	if len(expected) == 0 && len(cached) == 0 && len(joined.Items) == 0 {
		return CritiqueReplayReport{}
	}
	results := make([]CritiqueScenarioReplay, 0, len(cached)+len(expected))
	results = append(results, cached...)

	seenKey := make(map[string]bool, len(expected))
	for _, exp := range expected {
		seenKey[exp.Key] = true
		item, ok := joined.Items[exp.Key]
		if !ok || item.BudgetStopped || item.Class == wf.Unavailable || item.Terminal != "ReplayScenarioDone" {
			results = append(results, unavailableScenarioReplay(exp, "critique scenario replay map item did not complete"))
			continue
		}
		results = append(results, item.Result)
	}
	for _, k := range slices.Sorted(maps.Keys(joined.Items)) {
		if seenKey[k] {
			continue
		}
		results = append(results, joined.Items[k].Result)
	}

	var rep CritiqueReplayReport
	rep.Ran = len(results) > 0
	rep.Total = len(results)
	for _, r := range results {
		if rep.EvaluatedSHA == "" && isCommitID(strings.TrimSpace(r.EvaluatedSHA)) {
			rep.EvaluatedSHA = strings.TrimSpace(r.EvaluatedSHA)
		} else if rep.EvaluatedSHA != "" && isCommitID(strings.TrimSpace(r.EvaluatedSHA)) && strings.TrimSpace(r.EvaluatedSHA) != rep.EvaluatedSHA {
			rep.ReplayUnavailable = true
			rep.UnavailableReason = "critique scenario replays observed inconsistent HEAD commits"
		}
		if r.ReplayUnavailable {
			rep.ReplayUnavailable = true
			if rep.UnavailableReason == "" {
				rep.UnavailableReason = r.UnavailableReason
				if rep.UnavailableReason == "" {
					rep.UnavailableReason = "critique scenario replay unavailable"
				}
			}
		}
		if r.Passed {
			rep.Passed++
		} else {
			rep.Failed++
			if r.TimedOut || r.ActualExit == 124 {
				rep.TimedOutCount++
			}
		}
	}
	rep.Results = results
	return rep
}

func formatCritiqueReplaySummary(rep CritiqueReplayReport) string {
	if !rep.Ran || len(rep.Results) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Deterministic replay of %d Round 1 scenario(s) at post-fix tip: %d passed, %d failed.", rep.Total, rep.Passed, rep.Failed)
	for _, r := range rep.Results {
		verdict := "PASS"
		if !r.Passed {
			if r.TimedOut || r.ActualExit == 124 {
				verdict = "TIMEOUT"
			} else {
				verdict = "FAIL"
			}
		}
		fmt.Fprintf(&b, "\n- [%s] %s (%s): prior=%s, expectedExit=%d, actualExit=%d",
			r.ID, verdict, oneLine(r.Title), r.PriorStatus, r.ExpectedExit, r.ActualExit)
		if r.ExpectedOutput != "" {
			fmt.Fprintf(&b, ", expectedOutput=%q", r.ExpectedOutput)
		}
		if !r.Passed && strings.TrimSpace(r.OutputTail) != "" {
			fmt.Fprintf(&b, "\n  Observed output:\n  %s", strings.ReplaceAll(strings.TrimSpace(r.OutputTail), "\n", "\n  "))
		}
	}
	return b.String()
}
