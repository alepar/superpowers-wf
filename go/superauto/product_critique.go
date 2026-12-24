package superauto

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

type productCritiquePrepOut struct {
	Round                 string               `json:"round"`
	CritiqueMode          RoastDepth           `json:"critiqueMode"`
	SpecPath              string               `json:"specPath"`
	SuiteCommand          string               `json:"suiteCommand"`
	BuildCommand          string               `json:"buildCommand,omitempty"`
	RequirementChecklist  string               `json:"requirementChecklist,omitempty"`
	PriorSummary          string               `json:"priorSummary,omitempty"`
	PriorDefects          string               `json:"priorDefects,omitempty"`
	PriorPolishSummary    string               `json:"priorPolishSummary,omitempty"`
	ScenarioReplayReport  CritiqueReplayReport `json:"scenarioReplayReport,omitempty"`
	ScenarioReplaySummary string               `json:"scenarioReplaySummary,omitempty"`
	ScenarioReplayFailed  int                  `json:"scenarioReplayFailed,omitempty"`
}

func formatRequirementChecklist(items []string) string {
	cleaned := cleanRequirementChecklist(items)
	if len(cleaned) == 0 {
		return ""
	}
	var b strings.Builder
	for i, item := range cleaned {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "%d. %s", i+1, item)
	}
	return b.String()
}

type productPolishPrepOut struct {
	Round               string             `json:"round"`
	PolishWorktree      string             `json:"polishWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir             string             `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	PolishBranch        string             `json:"polishBranch" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
	BaseSHA             string             `json:"baseSha" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	SpecPath            string             `json:"specPath"`
	SuiteCommand        string             `json:"suiteCommand"`
	BuildCommand        string             `json:"buildCommand,omitempty"`
	CritiqueSummary     string             `json:"critiqueSummary"`
	DefectsSummary      string             `json:"defectsSummary"`
	Scenarios           []CritiqueScenario `json:"scenarios,omitempty"`
	ScenariosJSON       string             `json:"scenariosJson"`
	CritiqueReplayReq   string             `json:"critiqueReplayReq"`
	HasPassingScenarios bool               `json:"hasPassingScenarios,omitempty"`
}

type productPolishLandOut struct {
	Round          string `json:"round"`
	Head           string `json:"head" pattern:"^[a-f0-9]{40}([a-f0-9]{24})?$"`
	PolishWorktree string `json:"polishWorktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Workdir        string `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
}

type productCritiqueExitOut struct {
	SkipCodeRoast       bool               `json:"skipCodeRoast"`
	HasOracleFindings   bool               `json:"hasOracleFindings,omitempty"`
	Workdir             string             `json:"workdir" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	Scenarios           []CritiqueScenario `json:"scenarios,omitempty"`
	ScenariosJSON       string             `json:"scenariosJson"`
	HasPassingScenarios bool               `json:"hasPassingScenarios,omitempty"`
}

func validateProductCritique(o ProductCritiqueOutput) error {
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
		switch sc.Status {
		case "pass", "fail":
		default:
			return fmt.Errorf("scenarios[%d] (%s): status must be pass or fail", i, id)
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

func productDefectsToFindings(defects []ProductDefect) (blocking, shouldFix []ReportFinding) {
	for _, d := range defects {
		f := ReportFinding{
			Severity: d.Severity,
			Location: strings.TrimSpace(d.Area),
			Claim:    fmt.Sprintf("[ProductCritique] %s (expected: %s)", strings.TrimSpace(d.Observed), strings.TrimSpace(d.Expected)),
			Evidence: strings.TrimSpace(d.FixGuidance),
			Paths:    d.Paths,
		}
		switch {
		case strings.EqualFold(strings.TrimSpace(string(d.Severity)), string(SeverityBlocking)):
			f.Severity = SeverityBlocking
			blocking = append(blocking, f)
		case strings.EqualFold(strings.TrimSpace(string(d.Severity)), string(SeverityShouldFix)):
			f.Severity = SeverityShouldFix
			shouldFix = append(shouldFix, f)
		}
	}
	return blocking, shouldFix
}

func productCritiqueCheck() wf.Check[ProductCritiqueOutput] {
	validPass := ProductCritiqueOutput{
		Verdict: "pass",
		Summary: "Built binary and ran end-to-end checks on normal, edge, and invalid inputs; all outputs and exit codes matched GOAL.",
		Defects: []ProductDefect{},
	}
	return wf.Checkf("product-critique-output", func(o ProductCritiqueOutput, _ wf.Ctx) error {
		return validateProductCritique(o)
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
		if err := validateProductCritique(o); err != nil {
			return err
		}
		if o.Verdict == "pass" && prepState != nil && c != nil {
			prep := wf.ComputedOf(c, prepState)
			if prep.ScenarioReplayFailed > 0 {
				return fmt.Errorf("verdict cannot be \"pass\" when %d deterministic scenario replay check(s) failed at current HEAD; report remaining defects with verdict \"revise\"", prep.ScenarioReplayFailed)
			}
		}
		return nil
	}).
		Accepts(validPass).
		Refuses(ProductCritiqueOutput{Verdict: "revise", Summary: "Needs fixes."}, "defects must be non-empty when verdict is revise")
}

func validateProductPolish(o ProductPolishOutput) error {
	if !o.TestsPassed {
		return fmt.Errorf("testsPassed must be true")
	}
	if strings.TrimSpace(o.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	return nil
}

func productPolishCheck() wf.Check[ProductPolishOutput] {
	exampleSHA := "0123456789abcdef0123456789abcdef01234567"
	return wf.Checkf("product-polish-output", func(o ProductPolishOutput, _ wf.Ctx) error {
		return validateProductPolish(o)
	}).
		Accepts(ProductPolishOutput{Head: exampleSHA, TestsPassed: true, Summary: "Fixed defects and verified end-to-end."}).
		Refuses(ProductPolishOutput{Head: exampleSHA, TestsPassed: false, Summary: "Fixed defects."}, "testsPassed must be true")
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
	ID             string   `json:"id"`
	Title          string   `json:"title"`
	RequirementIDs []string `json:"requirementIds,omitempty"`
	Command        string   `json:"command"`
	PriorStatus    string   `json:"priorStatus"`
	ExpectedExit   int      `json:"expectedExit"`
	ExpectedOutput string   `json:"expectedOutput,omitempty"`
	ActualExit     int      `json:"actualExit"`
	Passed         bool     `json:"passed"`
	TimedOut       bool     `json:"timedOut,omitempty"`
	OutputTail     string   `json:"outputTail,omitempty"`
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

type critiqueReplayReq struct {
	IntegrationWorktree string             `json:"integrationWorktree"`
	Scenarios           []CritiqueScenario `json:"scenarios"`
}

func buildCritiqueReplayReqJSON(integrationWorktree string, scenarios []CritiqueScenario) string {
	if strings.TrimSpace(integrationWorktree) == "" || len(scenarios) == 0 {
		return ""
	}
	b, err := json.Marshal(critiqueReplayReq{
		IntegrationWorktree: integrationWorktree,
		Scenarios:           scenarios,
	})
	if err != nil {
		return ""
	}
	return string(b)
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
// Round 2 S1 never overwrites an unrelated Round 1 S1, and promotes any Round 1
// failing scenario whose deterministic Round 2 replay passed to status "pass" so
// FinalAcceptanceReplay guards it against late regressions.
func mergeCritiqueScenarios(r1, r2 []CritiqueScenario, r1Replay CritiqueReplayReport) []CritiqueScenario {
	if len(r1) == 0 && len(r2) == 0 {
		return nil
	}
	replayedPass := make(map[string]bool, len(r1Replay.Results))
	for _, r := range r1Replay.Results {
		if r.Passed {
			replayedPass[strings.TrimSpace(r.ID)] = true
			replayedPass[namespaceScenarioID(1, r.ID)] = true
		}
	}

	out := make([]CritiqueScenario, 0, len(r1)+len(r2))
	idxBySig := make(map[string]int, len(r1)+len(r2))
	seenID := make(map[string]bool, len(r1)+len(r2))

	for _, sc := range r1 {
		cp := sc
		origID := strings.TrimSpace(sc.ID)
		cp.ID = namespaceScenarioID(1, origID)
		if cp.Status == "fail" && (replayedPass[origID] || replayedPass[cp.ID]) {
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
			// Same deterministic command + expectation: merge requirement coverage and latest status.
			for _, reqID := range cp.RequirementIDs {
				if !slices.Contains(out[idx].RequirementIDs, reqID) {
					out[idx].RequirementIDs = append(out[idx].RequirementIDs, reqID)
				}
			}
			if cp.Status == "pass" || cp.Status == "fail" {
				out[idx].Status = cp.Status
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

// IMPORTANT: critiqueReplayPy is passed inline to shell.Run and must contain
// ZERO '{' or '}' characters so wf's placeholder binder and LintExec never
// treat script text as workflow placeholders.
const critiqueReplayPy = `import json, os, shutil, signal, subprocess, sys, tempfile, time

def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

records_anchor = ""
if len(sys.argv) >= 2:
    records_anchor = sys.argv[1].strip()

raw_in = sys.stdin.read().strip()
if not raw_in:
    emit(dict(ran=False, total=0, passed=0, failed=0, results=[]))

try:
    req = json.loads(raw_in)
except Exception as ex:
    emit(dict(ran=False, replayUnavailable=True, unavailableReason="invalid critique replay request: " + str(ex), total=0, passed=0, failed=0, results=[]))

wt = str(req.get("integrationWorktree") or "").strip()
scenarios = list(req.get("scenarios") or [])
if not scenarios or not wt:
    emit(dict(ran=False, total=0, passed=0, failed=0, results=[]))

if not os.path.isdir(wt):
    emit(dict(ran=False, replayUnavailable=True, unavailableReason="integration worktree missing", total=0, passed=0, failed=0, results=[]))

p_head = subprocess.run(["git", "-C", wt, "rev-parse", "HEAD"], capture_output=True, text=True)
if p_head.returncode != 0 or not p_head.stdout.strip():
    emit(dict(ran=False, replayUnavailable=True, unavailableReason="integration worktree HEAD unavailable", total=0, passed=0, failed=0, results=[]))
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
    subprocess.run(["git", "-C", wt, "worktree", "prune"], capture_output=True)
    if not os.path.isdir(base_dir):
        return
    now_t = time.time()
    try:
        entries = list(os.listdir(base_dir))
    except Exception:
        return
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
            for sub in ("tree", "pre", "post"):
                sub_p = os.path.join(full_p, sub)
                if os.path.exists(sub_p):
                    subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", sub_p], capture_output=True)
            subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", full_p], capture_output=True)
            shutil.rmtree(full_p, ignore_errors=True)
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
        subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", replay_wt], capture_output=True)
    subprocess.run(["git", "-C", wt, "worktree", "prune"], capture_output=True)
    shutil.rmtree(holder_dir, ignore_errors=True)

def on_signal(signum, _frame):
    cleanup_all()
    os._exit(128 + signum)

signal.signal(signal.SIGTERM, on_signal)
signal.signal(signal.SIGINT, on_signal)

deadline = time.monotonic() + 450.0
results = []
passed_n = 0
failed_n = 0
timed_out_n = 0

try:
    r_add = subprocess.run(["git", "-C", wt, "worktree", "add", "-q", "--detach", replay_wt, head_sha], capture_output=True, text=True)
    if r_add.returncode != 0:
        cleanup_all()
        emit(dict(
            ran=False,
            replayUnavailable=True,
            unavailableReason="critique replay disposable worktree setup failed",
            evaluatedSha=head_sha,
            total=0,
            passed=0,
            failed=0,
            results=[],
        ))

    for sc in scenarios:
        rem = deadline - time.monotonic()
        if rem <= 5.0:
            cleanup_all()
            emit(dict(
                ran=False,
                replayUnavailable=True,
                unavailableReason="critique scenario replay exceeded batch deadline",
                evaluatedSha=head_sha,
                total=len(results),
                passed=passed_n,
                failed=failed_n,
                timedOutCount=timed_out_n,
                results=results,
            ))

        sid = str(sc.get("id") or "")
        title = str(sc.get("title") or "")
        reqs = list(sc.get("requirementIds") or [])
        cmd = str(sc.get("command") or "")
        prior_status = str(sc.get("status") or "")
        exp_exit = int(sc.get("expectedExit") or 0)
        exp_out = str(sc.get("expectedOutput") or "")

        sc_timeout = min(60.0, max(1.0, rem - 2.0))
        tmp_dir = tempfile.mkdtemp(prefix="scratch-", dir=holder_dir)
        env = dict(os.environ)
        env["CRITIQUE_SCRATCH"] = tmp_dir
        actual_exit = 1
        timed_out = False
        combined = ""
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
            subprocess.run(["git", "-C", replay_wt, "checkout", "-q", "--", "."], capture_output=True)
            subprocess.run(["git", "-C", replay_wt, "clean", "-fdq"], capture_output=True)

        if actual_exit == 124:
            timed_out = True

        ok = (not timed_out) and (actual_exit == exp_exit)
        if ok and exp_out != "":
            ok = (exp_out in combined)

        if ok:
            passed_n += 1
        else:
            failed_n += 1
            if timed_out:
                timed_out_n += 1

        tail = combined.strip()
        if len(tail) > 1200:
            tail = "... (truncated)\n" + tail[-1200:]

        results.append(dict(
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
        ))
finally:
    cleanup_all()

emit(dict(
    ran=True,
    evaluatedSha=head_sha,
    total=len(results),
    passed=passed_n,
    failed=failed_n,
    timedOutCount=timed_out_n,
    results=results,
))
`

func observeCritiqueScenarioReplay(stdinField string) wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", critiqueReplayPy, inRecords(CritiqueScenariosPath)).
			WithStdin("{" + stdinField + "}").
			In("."),
	)
}

func decodeCritiqueScenarioReplay(res shell.Result, err error) CritiqueReplayReport {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		reason := "critique scenario replay failed"
		if err != nil {
			reason += ": " + oneLine(err.Error())
		} else if se := strings.TrimSpace(res.Stderr); se != "" {
			reason += ": " + truncateTail(oneLine(se), 300)
		}
		return CritiqueReplayReport{
			ReplayUnavailable: true,
			UnavailableReason: reason,
		}
	}
	var rep CritiqueReplayReport
	if jerr := json.Unmarshal([]byte(res.Stdout), &rep); jerr != nil {
		return CritiqueReplayReport{
			ReplayUnavailable: true,
			UnavailableReason: "critique scenario replay output malformed",
		}
	}
	return rep
}

func formatCritiqueReplaySummary(rep CritiqueReplayReport) string {
	if !rep.Ran || len(rep.Results) == 0 {
		return ""
	}
	var b strings.Builder
	fmt.Fprintf(&b, "Deterministic replay of %d Round 1 scenario(s) at post-polish tip: %d passed, %d failed.", rep.Total, rep.Passed, rep.Failed)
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
