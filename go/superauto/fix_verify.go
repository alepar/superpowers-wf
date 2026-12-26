package superauto

import (
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// ReproVerifyStatus classifies deterministic pre-fix -> post-fix verification of a FindingRepro.
type ReproVerifyStatus string

const (
	ReproVerifiedFixed ReproVerifyStatus = "verified-fixed"
	ReproStillFailing  ReproVerifyStatus = "still-failing"
	ReproInvalid       ReproVerifyStatus = "repro-invalid"
)

// FindingReproCheck records the red-to-green verification result for one finding's reproduction.
type FindingReproCheck struct {
	FindingID     string            `json:"findingId"`
	LedgerID      string            `json:"ledgerId,omitempty"`
	Command       string            `json:"command"`
	Status        ReproVerifyStatus `json:"status"`
	PreFixExit    int               `json:"preFixExit"`
	PostFixExit   int               `json:"postFixExit"`
	PostFixOutput string            `json:"postFixOutput,omitempty"`
	Note          string            `json:"note,omitempty"`
}

// FixReproVerifyOut is the computed output of FixReproVerify.
type FixReproVerifyOut struct {
	Round          int                 `json:"round"`
	FixVerifyRound string              `json:"fixVerifyRound" pattern:"^[0-9]+$"`
	PreFixSHA      string              `json:"preFixSha,omitempty"`
	PostFixSHA     string              `json:"postFixSha,omitempty"`
	Checks         []FindingReproCheck `json:"checks,omitempty"`
	VerifiedN      int                 `json:"verifiedCount"`
	StillFailN     int                 `json:"stillFailingCount"`
	InvalidN       int                 `json:"invalidCount"`
	ReportJSON     string              `json:"reportJson"`
}

type fixReproReqItem struct {
	FindingID string `json:"findingId"`
	LedgerID  string `json:"ledgerId,omitempty"`
	Command   string `json:"command"`
	TestPath  string `json:"testPath,omitempty"`
	TestCode  string `json:"testCode,omitempty"`
	IsOracle  bool   `json:"isOracle,omitempty"`
}

type fixReproReq struct {
	IntegrationWorktree string            `json:"integrationWorktree"`
	PreFixSHA           string            `json:"preFixSha"`
	Items               []fixReproReqItem `json:"items"`
}

func buildFixReproReqJSON(integrationWorktree, preFixSHA string, findings []ReportFinding) string {
	if strings.TrimSpace(integrationWorktree) == "" || !isCommitID(strings.TrimSpace(preFixSHA)) {
		return ""
	}
	var items []fixReproReqItem
	for _, f := range findings {
		if !mustFixSeverity(string(f.Severity)) || f.Repro == nil || strings.TrimSpace(f.Repro.Command) == "" {
			continue
		}
		if f.OracleTier == OracleTierHeldOut {
			continue
		}
		items = append(items, fixReproReqItem{
			FindingID: strings.TrimSpace(f.FindingID),
			LedgerID:  strings.TrimSpace(f.LedgerID),
			Command:   strings.TrimSpace(f.Repro.Command),
			TestPath:  strings.TrimSpace(f.Repro.TestPath),
			TestCode:  f.Repro.TestCode,
			IsOracle:  strings.TrimSpace(f.OracleCaseID) != "",
		})
	}
	if len(items) == 0 {
		return ""
	}
	b, err := json.Marshal(fixReproReq{
		IntegrationWorktree: integrationWorktree,
		PreFixSHA:           strings.TrimSpace(preFixSHA),
		Items:               items,
	})
	if err != nil {
		return ""
	}
	return string(b)
}

// IMPORTANT: fixReproVerifyPy is passed inline to shell.Run and must contain
// ZERO '{' or '}' characters so wf's placeholder binder and LintExec never
// treat script text as workflow placeholders.
const fixReproVerifyPy = `import json, os, shutil, signal, subprocess, sys, tempfile, time
` + pyLinkNodeModulesHelper + `
def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

oracle_vis_dir = ""
if len(sys.argv) >= 2 and sys.argv[1].strip():
    oracle_vis_dir = os.path.abspath(sys.argv[1].strip())

raw_in = sys.stdin.read().strip()
if not raw_in:
    emit(dict(checks=[]))

try:
    req = json.loads(raw_in)
except Exception:
    emit(dict(checks=[]))

wt = str(req.get("integrationWorktree") or "").strip()
pre_sha = str(req.get("preFixSha") or "").strip()
items = list(req.get("items") or [])
if not wt or not pre_sha or not items or not os.path.isdir(wt):
    emit(dict(checks=[]))

p_head = subprocess.run(["git", "-C", wt, "rev-parse", "HEAD"], capture_output=True, text=True)
if p_head.returncode != 0 or not p_head.stdout.strip():
    emit(dict(checks=[]))
post_sha = p_head.stdout.strip()

def resolve_replay_base():
    if oracle_vis_dir:
        rec_dir = os.path.dirname(oracle_vis_dir)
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
            for sub in ("pre", "post", "tree"):
                sub_p = os.path.join(full_p, sub)
                if os.path.exists(sub_p):
                    subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", sub_p], capture_output=True)
            subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", full_p], capture_output=True)
            shutil.rmtree(full_p, ignore_errors=True)
    subprocess.run(["git", "-C", wt, "worktree", "prune"], capture_output=True)

def safe_rel(p):
    p = (p or "").strip()
    while p.startswith("./"):
        p = p[2:]
    if "\x00" in p or "\\" in p:
        return ""
    p = os.path.normpath(p).replace("\\", "/")
    if p in ("", ".") or p.startswith("../") or p.startswith("/"):
        return ""
    return p

def has_no_tests_marker(output_s):
    if not output_s:
        return False
    return ("[no tests to run]" in output_s) or ("warning: no tests to run" in output_s)

replay_base = resolve_replay_base()
os.makedirs(replay_base, exist_ok=True)
prune_stale_worktrees(replay_base)

root_tmp = tempfile.mkdtemp(prefix="spw-wt-" + str(os.getpid()) + "-", dir=replay_base)
pre_wt = os.path.join(root_tmp, "pre")
post_wt = os.path.join(root_tmp, "post")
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
    for d in (pre_wt, post_wt):
        if os.path.exists(d):
            subprocess.run(["git", "-C", wt, "worktree", "remove", "--force", d], capture_output=True)
    subprocess.run(["git", "-C", wt, "worktree", "prune"], capture_output=True)
    shutil.rmtree(root_tmp, ignore_errors=True)

def on_signal(signum, _frame):
    cleanup_all()
    os._exit(128 + signum)

signal.signal(signal.SIGTERM, on_signal)
signal.signal(signal.SIGINT, on_signal)

deadline = time.monotonic() + 450.0

def run_repro(tree_dir, cmd, test_path, test_code, is_oracle, max_timeout):
    created_tp = ""
    created_dirs = []
    real_tree = os.path.realpath(tree_dir)
    if test_code or (test_path and test_path.strip()):
        rel_tp = safe_rel(test_path)
        if not rel_tp or not test_code:
            return True, 0, "repro-invalid: invalid testPath or missing testCode"
        try:
            cur_chk = tree_dir
            for seg in rel_tp.split("/"):
                cur_chk = os.path.join(cur_chk, seg)
                if os.path.islink(cur_chk):
                    return True, 0, "repro-invalid: symlink in testPath"
            full_tp = os.path.join(tree_dir, rel_tp)
            if os.path.lexists(full_tp):
                return True, 0, "repro-invalid: testPath already exists"
            parent = os.path.dirname(full_tp)
            cur = parent
            missing = []
            while cur and cur != tree_dir and not os.path.exists(cur):
                missing.append(cur)
                nxt = os.path.dirname(cur)
                if nxt == cur:
                    break
                cur = nxt
            if parent:
                os.makedirs(parent, exist_ok=True)
                real_parent = os.path.realpath(parent)
                if not (real_parent == real_tree or real_parent.startswith(real_tree + os.sep)):
                    for md in missing:
                        try:
                            os.rmdir(md)
                        except Exception:
                            pass
                    return True, 0, "repro-invalid: testPath parent escapes worktree"
            with open(full_tp, "x", encoding="utf-8") as fp:
                fp.write(test_code)
            created_tp = full_tp
            created_dirs = missing
        except Exception as ex:
            if created_tp and os.path.lexists(created_tp):
                try:
                    os.remove(created_tp)
                except Exception:
                    pass
            for md in created_dirs:
                try:
                    os.rmdir(md)
                except Exception:
                    pass
            return True, 0, "repro-invalid: testPath setup failed: " + str(ex)

    tmp_scratch = tempfile.mkdtemp(prefix="scratch-", dir=root_tmp)
    env = dict(os.environ)
    if is_oracle and oracle_vis_dir:
        env["ORACLE_DIR"] = oracle_vis_dir
    env["ORACLE_SCRATCH"] = tmp_scratch
    code = 1
    combined = ""
    proc = None
    try:
        proc = subprocess.Popen(
            ["bash", "-c", cmd],
            cwd=tree_dir,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.PIPE,
            text=True,
            errors="replace",
            start_new_session=True,
        )
        active_pgid[0] = proc.pid
        out_raw, err_raw = proc.communicate(timeout=max_timeout)
        active_pgid[0] = None
        code = proc.returncode
        o_s = (out_raw or "").strip()
        e_s = (err_raw or "").strip()
        if o_s and e_s:
            combined = o_s + "\n--- stderr ---\n" + e_s
        else:
            combined = o_s or e_s
    except subprocess.TimeoutExpired:
        code = 124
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
        combined = "repro command timed out after %ds" % int(max_timeout)
    except Exception as ex:
        active_pgid[0] = None
        code = 125
        combined = "repro execution error: " + str(ex)
    finally:
        active_pgid[0] = None
        shutil.rmtree(tmp_scratch, ignore_errors=True)
        if created_tp and os.path.lexists(created_tp):
            try:
                os.remove(created_tp)
            except Exception:
                pass
        for d in created_dirs:
            try:
                os.rmdir(d)
            except Exception:
                pass
        subprocess.run(["git", "-C", tree_dir, "checkout", "-q", "--", "."], capture_output=True)
        subprocess.run(["git", "-C", tree_dir, "clean", "-fdq"], capture_output=True)

    if len(combined) > 1500:
        combined = "... (truncated)\n" + combined[-1500:]
    return False, code, combined

checks = []
verified_n = 0
still_fail_n = 0
invalid_n = 0

try:
    r_pre = subprocess.run(["git", "-C", wt, "worktree", "add", "-q", "--detach", pre_wt, pre_sha], capture_output=True, text=True)
    r_post = subprocess.run(["git", "-C", wt, "worktree", "add", "-q", "--detach", post_wt, post_sha], capture_output=True, text=True)
    if r_pre.returncode != 0 or r_post.returncode != 0:
        for it in items:
            invalid_n += 1
            checks.append(dict(
                findingId=str(it.get("findingId") or ""),
                ledgerId=str(it.get("ledgerId") or ""),
                command=str(it.get("command") or ""),
                status="repro-invalid",
                preFixExit=0,
                postFixExit=0,
                note="detached verification worktree setup failed",
            ))
    else:
        link_node_modules(wt, pre_wt)
        link_node_modules(wt, post_wt)
        for it in items:
            fid = str(it.get("findingId") or "")
            lid = str(it.get("ledgerId") or "")
            cmd = str(it.get("command") or "")
            tp = str(it.get("testPath") or "")
            tc = str(it.get("testCode") or "")
            is_orc = bool(it.get("isOracle"))

            rem = deadline - time.monotonic()
            if rem <= 5.0:
                invalid_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=0,
                    postFixExit=0,
                    note="repro verification exceeded batch deadline",
                ))
                continue

            pre_timeout = min(120.0, max(1.0, (rem - 3.0) / 2.0))
            pre_setup_err, pre_code, pre_out = run_repro(pre_wt, cmd, tp, tc, is_orc, pre_timeout)
            if pre_setup_err:
                invalid_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=pre_code,
                    postFixExit=0,
                    note=pre_out,
                ))
                continue

            if pre_code in (124, 125, 126, 127):
                invalid_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=pre_code,
                    postFixExit=0,
                    note="repro command unavailable or timed out on pre-fix commit (exit %d)" % pre_code,
                ))
                continue

            if pre_code == 0:
                invalid_n += 1
                note_s = "repro command exited 0 on pre-fix commit; did not reproduce defect"
                if has_no_tests_marker(pre_out):
                    note_s = "repro command matched no tests on pre-fix commit"
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=0,
                    postFixExit=0,
                    note=note_s,
                ))
                continue

            rem_post = deadline - time.monotonic()
            if rem_post <= 3.0:
                invalid_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=pre_code,
                    postFixExit=0,
                    note="repro verification exceeded batch deadline before post-fix run",
                ))
                continue

            post_timeout = min(120.0, max(1.0, rem_post - 2.0))
            post_setup_err, post_code, post_out = run_repro(post_wt, cmd, tp, tc, is_orc, post_timeout)
            if post_setup_err:
                invalid_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=pre_code,
                    postFixExit=post_code,
                    note=post_out,
                ))
                continue

            if post_code in (124, 125, 126, 127):
                invalid_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=pre_code,
                    postFixExit=post_code,
                    postFixOutput=post_out,
                    note="repro command unavailable or timed out on post-fix commit (exit %d)" % post_code,
                ))
                continue

            if post_code == 0 and has_no_tests_marker(post_out):
                invalid_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="repro-invalid",
                    preFixExit=pre_code,
                    postFixExit=0,
                    postFixOutput=post_out,
                    note="repro command matched no tests on post-fix commit",
                ))
                continue

            if post_code == 0:
                verified_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="verified-fixed",
                    preFixExit=pre_code,
                    postFixExit=0,
                ))
            else:
                still_fail_n += 1
                checks.append(dict(
                    findingId=fid,
                    ledgerId=lid,
                    command=cmd,
                    status="still-failing",
                    preFixExit=pre_code,
                    postFixExit=post_code,
                    postFixOutput=post_out,
                ))
finally:
    cleanup_all()

emit(dict(
    preFixSha=pre_sha,
    postFixSha=post_sha,
    checks=checks,
    verifiedCount=verified_n,
    stillFailingCount=still_fail_n,
    invalidCount=invalid_n,
))
`

func observeFixReproVerify() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", fixReproVerifyPy, inRecords(SpecOracleVisibleRootPath)).
			WithStdin("{reproReqJson}").
			In("."),
	)
}

func decodeFixReproVerify(round int, reqJSON string, res shell.Result, err error) FixReproVerifyOut {
	out := FixReproVerifyOut{
		Round:          round,
		FixVerifyRound: fmt.Sprintf("%d", round),
	}
	if strings.TrimSpace(reqJSON) == "" {
		return out
	}
	if err == nil && res.Exit == 0 && strings.TrimSpace(res.Stdout) != "" {
		_ = json.Unmarshal([]byte(res.Stdout), &out)
		out.Round = round
		out.FixVerifyRound = fmt.Sprintf("%d", round)
	}
	if len(out.Checks) > 0 {
		raw, _ := json.MarshalIndent(out, "", "  ")
		out.ReportJSON = string(raw) + "\n"
	}
	return out
}

// ---------------------------------------------------------------- DeclineJudge

// DeclineVerdict is the independent ruling on a fix worker's declined finding.
type DeclineVerdict string

const (
	DeclineUpheld     DeclineVerdict = "UPHELD"
	DeclineOverturned DeclineVerdict = "OVERTURNED"
)

// DeclineJudgeItem is one declined confirmed finding dispatched to DeclineJudge.
type DeclineJudgeItem struct {
	FixRound      int           `json:"fixRound,omitempty"`
	FindingID     string        `json:"findingId"`
	LedgerID      string        `json:"ledgerId,omitempty"`
	OracleCaseID  string        `json:"oracleCaseId,omitempty"`
	Severity      RoastSeverity `json:"severity"`
	Location      string        `json:"location"`
	Claim         string        `json:"claim"`
	Evidence      string        `json:"evidence"`
	ReproSummary  string        `json:"reproSummary,omitempty"`
	ReproStatus   string        `json:"reproStatus,omitempty"`
	ReproOutput   string        `json:"reproOutput,omitempty"`
	WorkerTaskID  string        `json:"workerTaskId"`
	DeclineReason string        `json:"declineReason"`
	Worktree      string        `json:"worktree" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	SpecPath      string        `json:"specPath,omitempty"`
	Goal          string        `json:"goal,omitempty"`
	NFR           string        `json:"nfr,omitempty"`
}

// DeclineJudgeAnswer is the typed output of DeclineJudgeRun.
type DeclineJudgeAnswer struct {
	Verdict  DeclineVerdict `json:"verdict" pattern:"^(UPHELD|OVERTURNED)$" maxlen:"16" description:"UPHELD if the fix worker's decline is technically justified against the spec and code; OVERTURNED if the confirmed defect remains real."`
	Evidence string         `json:"evidence" maxlen:"2000" description:"Concrete code, spec, or reproduction evidence justifying the verdict."`
}

// DeclineJudgeResult is the per-finding result yielded by declineJudgeChild.
type DeclineJudgeResult struct {
	FixRound     int            `json:"fixRound,omitempty"`
	FindingID    string         `json:"findingId"`
	LedgerID     string         `json:"ledgerId,omitempty"`
	OracleCaseID string         `json:"oracleCaseId,omitempty"`
	Verdict      DeclineVerdict `json:"verdict"`
	Evidence     string         `json:"evidence"`
	Lost         bool           `json:"lost,omitempty"`
}

type declineJudgePrepOut struct {
	FixRound int                `json:"fixRound,omitempty"`
	Items    []DeclineJudgeItem `json:"items,omitempty"`
}

func reproMatchesFinding(rc FindingReproCheck, cf ReportFinding) bool {
	if strings.TrimSpace(rc.FindingID) == "" || strings.TrimSpace(rc.FindingID) != strings.TrimSpace(cf.FindingID) {
		return false
	}
	if rc.LedgerID != "" && cf.LedgerID != "" && rc.LedgerID != cf.LedgerID {
		return false
	}
	return true
}

func declineMatchesFinding(dj DeclineJudgeResult, wantRound int, cf ReportFinding) bool {
	if wantRound > 0 && dj.FixRound != wantRound {
		return false
	}
	if strings.TrimSpace(dj.FindingID) == "" || strings.TrimSpace(dj.FindingID) != strings.TrimSpace(cf.FindingID) {
		return false
	}
	if dj.LedgerID != "" && cf.LedgerID != "" && dj.LedgerID != cf.LedgerID {
		return false
	}
	return true
}

func buildDeclineJudgeItems(fixRound int, declined []DeclinedFindingRecord, confirmed []ReportFinding, reproOut FixReproVerifyOut, worktree, specPath, goal, nfr string) []DeclineJudgeItem {
	if len(declined) == 0 || len(confirmed) == 0 {
		return nil
	}
	findingByID := make(map[string]ReportFinding, len(confirmed))
	for _, f := range confirmed {
		if !mustFixSeverity(string(f.Severity)) {
			continue
		}
		if id := strings.TrimSpace(f.FindingID); id != "" {
			findingByID[id] = f
		}
	}
	reproByID := make(map[string]FindingReproCheck, len(reproOut.Checks))
	if reproOut.Round == fixRound && fixRound > 0 {
		for _, rc := range reproOut.Checks {
			if rc.FindingID != "" {
				reproByID[rc.FindingID] = rc
			}
		}
	}

	seen := make(map[string]bool, len(declined))
	var items []DeclineJudgeItem
	for _, rec := range declined {
		fid := strings.TrimSpace(rec.FindingID)
		if fid == "" || seen[fid] {
			continue
		}
		cf, ok := findingByID[fid]
		if !ok {
			continue
		}
		seen[fid] = true
		var reproSummary, reproStatus, reproOutput string
		if cf.Repro != nil && strings.TrimSpace(cf.Repro.Command) != "" {
			reproSummary = fmt.Sprintf("Command: %s (observed exit %d: %s)",
				oneLine(cf.Repro.Command), cf.Repro.ObservedExit, oneLine(cf.Repro.ObservedOutput))
		}
		if rc, has := reproByID[fid]; has && reproMatchesFinding(rc, cf) {
			reproStatus = fmt.Sprintf("%s (pre-fix exit %d, post-fix exit %d)", rc.Status, rc.PreFixExit, rc.PostFixExit)
			reproOutput = strings.TrimSpace(rc.PostFixOutput)
			if reproOutput == "" && rc.Note != "" {
				reproOutput = rc.Note
			}
		}
		fullSpec := ""
		if s := strings.TrimPrefix(strings.TrimSpace(specPath), "./"); s != "" {
			fullSpec = worktree + "/" + s
		}
		items = append(items, DeclineJudgeItem{
			FixRound:      fixRound,
			FindingID:     fid,
			LedgerID:      cf.LedgerID,
			OracleCaseID:  cf.OracleCaseID,
			Severity:      cf.Severity,
			Location:      cf.Location,
			Claim:         cf.Claim,
			Evidence:      cf.Evidence,
			ReproSummary:  reproSummary,
			ReproStatus:   reproStatus,
			ReproOutput:   reproOutput,
			WorkerTaskID:  rec.TaskID,
			DeclineReason: rec.Reason,
			Worktree:      worktree,
			SpecPath:      fullSpec,
			Goal:          goal,
			NFR:           nfr,
		})
	}
	return items
}

func declineJudgeItemKey(it DeclineJudgeItem) string {
	return it.FindingID
}

func collectDeclineJudgeResults(j wf.MapResult[string, DeclineJudgeResult], expected []DeclineJudgeItem) map[string]DeclineJudgeResult {
	if len(expected) == 0 && len(j.Items) == 0 {
		return nil
	}
	expByID := make(map[string]DeclineJudgeItem, len(expected))
	for _, exp := range expected {
		expByID[exp.FindingID] = exp
	}
	out := make(map[string]DeclineJudgeResult, len(expected)+len(j.Items))
	for _, k := range slices.Sorted(maps.Keys(j.Items)) {
		item := j.Items[k]
		exp := expByID[k]
		fixRound := item.Result.FixRound
		if fixRound == 0 {
			fixRound = exp.FixRound
		}
		ledgerID := item.Result.LedgerID
		if ledgerID == "" {
			ledgerID = exp.LedgerID
		}
		oracleID := item.Result.OracleCaseID
		if oracleID == "" {
			oracleID = exp.OracleCaseID
		}
		if item.BudgetStopped || item.Class == wf.Unavailable || item.Terminal != "DeclineJudgeDone" || item.Result.Lost {
			out[k] = DeclineJudgeResult{
				FixRound:     fixRound,
				FindingID:    k,
				LedgerID:     ledgerID,
				OracleCaseID: oracleID,
				Verdict:      DeclineOverturned,
				Evidence:     "decline judge did not complete; keeping confirmed finding open",
				Lost:         true,
			}
			continue
		}
		res := item.Result
		if res.FixRound == 0 {
			res.FixRound = fixRound
		}
		if res.LedgerID == "" {
			res.LedgerID = ledgerID
		}
		if res.OracleCaseID == "" {
			res.OracleCaseID = oracleID
		}
		out[res.FindingID] = res
	}
	for _, exp := range expected {
		if _, ok := out[exp.FindingID]; !ok {
			out[exp.FindingID] = DeclineJudgeResult{
				FixRound:     exp.FixRound,
				FindingID:    exp.FindingID,
				LedgerID:     exp.LedgerID,
				OracleCaseID: exp.OracleCaseID,
				Verdict:      DeclineOverturned,
				Evidence:     "decline judge result missing; keeping confirmed finding open",
				Lost:         true,
			}
		}
	}
	return out
}

func declineJudgeChild() wf.Child[DeclineJudgeItem, DeclineJudgeResult] {
	type (
		DeclineJudgeItemPrep struct{}
		DeclineJudgeRun      struct{}
		DeclineJudgeDone     struct{}
		DeclineJudgeLost     struct{}
	)
	d := wf.New("decline-judge")
	d.OnFailureAs(wf.Uncertain, wf.Blocked)

	wf.NewEnum(d, "decline-verdict", DeclineUpheld, DeclineOverturned)

	prep := wf.NewCompute[DeclineJudgeItemPrep](d, func(c wf.Ctx) (DeclineJudgeItem, error) {
		return wf.InputOf[DeclineJudgeItem](c), nil
	})
	run := wf.NewAgent[DeclineJudgeRun, DeclineJudgeAnswer](d).
		Dispatch(wf.ModelTier(wf.TierStrong), wf.Shell(), wf.NoMCP()).
		Labels("judge")
	done := wf.NewTerminal[DeclineJudgeDone](d, wf.Success)
	lost := wf.NewTerminal[DeclineJudgeLost](d, wf.Stopped)

	prep.ThenTo(run, "decline judge inputs ready")

	answerCheck := wf.Checkf("decline-judge-answer", func(a DeclineJudgeAnswer, _ wf.Ctx) error {
		switch a.Verdict {
		case DeclineUpheld, DeclineOverturned:
		default:
			return fmt.Errorf("verdict %q must be UPHELD or OVERTURNED", a.Verdict)
		}
		if strings.TrimSpace(a.Evidence) == "" {
			return fmt.Errorf("evidence is required")
		}
		return nil
	}).
		Accepts(DeclineJudgeAnswer{Verdict: DeclineUpheld, Evidence: "Spec section 3 explicitly permits empty slice input without error."}).
		Refuses(DeclineJudgeAnswer{Verdict: DeclineUpheld, Evidence: ""}, "evidence is required")

	run.Spec(
		tieredPromptTemplate(
			stateOf(d, "DeclineJudgeRun")+"-{findingId}",
			SkillPrompt("super-roast/decline-judge-prompt.tmpl.md"),
			wf.Label("FINDING_ID", wf.OutField(prep, "findingId")),
			wf.Label("SEVERITY", wf.OutField(prep, "severity")),
			wf.Untrusted("LOCATION", wf.OutField(prep, "location")),
			wf.Untrusted("CLAIM", wf.OutField(prep, "claim")),
			wf.Untrusted("FINDING_EVIDENCE", wf.OutField(prep, "evidence")),
			wf.OptionalInput(wf.Untrusted("REPRO_SUMMARY", wf.OutField(prep, "reproSummary"))),
			wf.OptionalInput(wf.Untrusted("REPRO_STATUS", wf.OutField(prep, "reproStatus"))),
			wf.OptionalInput(wf.Untrusted("REPRO_OUTPUT", wf.OutField(prep, "reproOutput"))),
			wf.Label("WORKER_TASK_ID", wf.OutField(prep, "workerTaskId")),
			wf.Untrusted("DECLINE_REASON", wf.OutField(prep, "declineReason")),
			wf.BoundPath("WORKTREE", "{worktree}"),
			wf.OptionalInput(wf.Untrusted("SPEC_PATH", wf.OutField(prep, "specPath"))),
			wf.OptionalInput(wf.Untrusted("GOAL", wf.OutField(prep, "goal"))),
			wf.OptionalInput(wf.Untrusted("NFR", wf.OutField(prep, "nfr"))),
		),
		wf.Attempts(1, run.To(lost, "decline judge exhausted")).
			OnClass(wf.Blocked, run.To(lost, "decline judge blocked")).
			OnClass(wf.Unavailable, run.To(lost, "decline judge unavailable")),
		answerCheck,
	)
	run.ThenTo(done, "decline ruling submitted")

	wf.Yield(done, func(c wf.Ctx) DeclineJudgeResult {
		in := wf.InputOf[DeclineJudgeItem](c)
		ans := wf.OutputOf(c, run)
		return DeclineJudgeResult{
			FixRound:     in.FixRound,
			FindingID:    in.FindingID,
			LedgerID:     in.LedgerID,
			OracleCaseID: in.OracleCaseID,
			Verdict:      ans.Verdict,
			Evidence:     strings.TrimSpace(ans.Evidence),
		}
	})
	wf.Yield(lost, func(c wf.Ctx) DeclineJudgeResult {
		in := wf.InputOf[DeclineJudgeItem](c)
		return DeclineJudgeResult{
			FixRound:     in.FixRound,
			FindingID:    in.FindingID,
			LedgerID:     in.LedgerID,
			OracleCaseID: in.OracleCaseID,
			Verdict:      DeclineOverturned,
			Evidence:     "decline judge failed; treating confirmed finding as still open",
			Lost:         true,
		}
	})

	return wf.Typed[DeclineJudgeItem, DeclineJudgeResult](d)
}

type fixPostRouteOut struct {
	Route               string             `json:"route"`
	Round               int                `json:"round"`
	CarryOverFindings   []ReportFinding    `json:"carryOverFindings,omitempty"`
	UpheldLedgerIDs     []string           `json:"upheldLedgerIds,omitempty"`
	UpheldOracleCaseIDs []string           `json:"upheldOracleCaseIds,omitempty"`
	UpheldOracleReasons map[string]string  `json:"upheldOracleReasons,omitempty"`
	AddressedBlocking   int                `json:"addressedBlocking,omitempty"`
	AddressedShouldFix  int                `json:"addressedShouldFix,omitempty"`
	ReproVerified       int                `json:"reproVerified,omitempty"`
	ReproStillFailing   int                `json:"reproStillFailing,omitempty"`
	DeclinesUpheld      int                `json:"declinesUpheld,omitempty"`
	DeclinesOverturned  int                `json:"declinesOverturned,omitempty"`
	AccumFailed         []string           `json:"accumFailed,omitempty"`
	AccumDropped        []string           `json:"accumDropped,omitempty"`
	AccumConflicts      []ReportedConflict `json:"accumConflicts,omitempty"`
}

func namespaceCarryOverFindingID(round int, f ReportFinding) string {
	fid := strings.TrimSpace(f.FindingID)
	if fid == "" {
		return ""
	}
	if strings.TrimSpace(f.OracleCaseID) != "" {
		return fid
	}
	if round > 0 && !namespacedScenarioIDRE.MatchString(fid) {
		return fmt.Sprintf("R%d-%s", round, fid)
	}
	return fid
}

func mergeRoastAndCarryOverFindings(roastConfirmed, carryOver []ReportFinding, upheldLedgerIDs []string) []ReportFinding {
	upheldSet := make(map[string]bool, len(upheldLedgerIDs))
	for _, id := range upheldLedgerIDs {
		if t := strings.TrimSpace(id); t != "" {
			upheldSet[t] = true
		}
	}
	carryByLedger := make(map[string]ReportFinding, len(carryOver))
	carryByOracle := make(map[string]ReportFinding, len(carryOver))
	for _, cf := range carryOver {
		if cf.LedgerID != "" {
			carryByLedger[cf.LedgerID] = cf
		}
		if cf.OracleCaseID != "" {
			carryByOracle[cf.OracleCaseID] = cf
		}
	}

	out := make([]ReportFinding, 0, len(roastConfirmed)+len(carryOver))
	seenLedger := make(map[string]bool, len(roastConfirmed)+len(carryOver))
	seenOracle := make(map[string]bool, len(roastConfirmed)+len(carryOver))
	seenID := make(map[string]bool, len(roastConfirmed)+len(carryOver))

	for _, rf := range roastConfirmed {
		if rf.LedgerID != "" && upheldSet[rf.LedgerID] {
			continue
		}
		cp := rf
		if prior, ok := carryByLedger[cp.LedgerID]; ok && cp.LedgerID != "" {
			if cp.Repro == nil && prior.Repro != nil {
				cp.Repro = prior.Repro
			}
			if cp.OracleCaseID == "" && prior.OracleCaseID != "" {
				cp.OracleCaseID = prior.OracleCaseID
				cp.OracleTier = prior.OracleTier
				cp.OracleRequirementIDs = slices.Clone(prior.OracleRequirementIDs)
			}
		} else if prior, ok := carryByOracle[cp.OracleCaseID]; ok && cp.OracleCaseID != "" {
			if cp.Repro == nil && prior.Repro != nil {
				cp.Repro = prior.Repro
			}
		}
		if cp.LedgerID != "" {
			seenLedger[cp.LedgerID] = true
		}
		if cp.OracleCaseID != "" {
			seenOracle[cp.OracleCaseID] = true
		}
		if cp.FindingID != "" {
			seenID[cp.FindingID] = true
		}
		out = append(out, cp)
	}

	for _, cf := range carryOver {
		if (cf.LedgerID != "" && (upheldSet[cf.LedgerID] || seenLedger[cf.LedgerID])) ||
			(cf.OracleCaseID != "" && seenOracle[cf.OracleCaseID]) {
			continue
		}
		cp := cf
		if cp.FindingID != "" && seenID[cp.FindingID] {
			cp.FindingID = fmt.Sprintf("carry-%s", cp.FindingID)
		}
		if cp.LedgerID != "" {
			seenLedger[cp.LedgerID] = true
		}
		if cp.OracleCaseID != "" {
			seenOracle[cp.OracleCaseID] = true
		}
		if cp.FindingID != "" {
			seenID[cp.FindingID] = true
		}
		out = append(out, cp)
	}
	return out
}

func evaluateFixRound(
	round int,
	roundConfirmed []ReportFinding,
	ftSum taskGraphSummary,
	frv FixReproVerifyOut,
	djp declineJudgePrepOut,
	djJoined wf.MapResult[string, DeclineJudgeResult],
	prev fixPostRouteOut,
) fixPostRouteOut {
	out := fixPostRouteOut{
		Round:               round,
		UpheldLedgerIDs:     slices.Clone(prev.UpheldLedgerIDs),
		UpheldOracleCaseIDs: slices.Clone(prev.UpheldOracleCaseIDs),
		UpheldOracleReasons: maps.Clone(prev.UpheldOracleReasons),
		ReproVerified:       prev.ReproVerified,
		DeclinesUpheld:      prev.DeclinesUpheld,
		DeclinesOverturned:  prev.DeclinesOverturned,
		AccumFailed:         append(slices.Clone(prev.AccumFailed), ftSum.Failed...),
		AccumDropped:        append(slices.Clone(prev.AccumDropped), ftSum.Dropped...),
		AccumConflicts:      append(slices.Clone(prev.AccumConflicts), ftSum.Conflicts...),
	}
	if out.UpheldOracleReasons == nil {
		out.UpheldOracleReasons = make(map[string]string)
	}

	landedSet := make(map[string]bool, len(ftSum.LandedTaskIDs))
	for _, id := range ftSum.LandedTaskIDs {
		landedSet[id] = true
	}
	_, taskByFindingIdx := assignFixGroups(roundConfirmed, round)

	reproByID := make(map[string]FindingReproCheck, len(frv.Checks))
	if round > 0 && frv.Round == round {
		for _, rc := range frv.Checks {
			if rc.FindingID != "" {
				reproByID[rc.FindingID] = rc
			}
		}
	}

	var declineByID map[string]DeclineJudgeResult
	if round > 0 && len(djp.Items) > 0 && (djp.FixRound == round || djp.Items[0].FixRound == round) {
		declineByID = collectDeclineJudgeResults(djJoined, djp.Items)
	}

	markAddressed := func(sev RoastSeverity) {
		if sev == SeverityBlocking {
			out.AddressedBlocking++
		} else {
			out.AddressedShouldFix++
		}
	}

	for i, cf := range roundConfirmed {
		if !mustFixSeverity(string(cf.Severity)) {
			continue
		}
		fid := strings.TrimSpace(cf.FindingID)
		if dj, hasDecline := declineByID[fid]; hasDecline && fid != "" && declineMatchesFinding(dj, round, cf) {
			if dj.Verdict == DeclineUpheld {
				out.DeclinesUpheld++
				if cf.LedgerID != "" && !slices.Contains(out.UpheldLedgerIDs, cf.LedgerID) {
					out.UpheldLedgerIDs = append(out.UpheldLedgerIDs, cf.LedgerID)
				} else if cf.LedgerID == "" && !slices.Contains(out.UpheldLedgerIDs, "id:"+fid) {
					out.UpheldLedgerIDs = append(out.UpheldLedgerIDs, "id:"+fid)
				}
				if oc := strings.TrimSpace(cf.OracleCaseID); oc != "" {
					if !slices.Contains(out.UpheldOracleCaseIDs, oc) {
						out.UpheldOracleCaseIDs = append(out.UpheldOracleCaseIDs, oc)
					}
					out.UpheldOracleReasons[oc] = oneLine(dj.Evidence)
				}
				continue
			}
			out.DeclinesOverturned++
			cp := cf
			cp.FindingID = namespaceCarryOverFindingID(round, cp)
			note := fmt.Sprintf("(declined by fix worker; overturned by judge: %s)", oneLine(dj.Evidence))
			if !strings.Contains(cp.Claim, "overturned by judge:") {
				cp.Claim = cp.Claim + " " + note
			}
			out.CarryOverFindings = append(out.CarryOverFindings, cp)
			continue
		}

		if rc, hasRepro := reproByID[fid]; hasRepro && fid != "" && reproMatchesFinding(rc, cf) {
			switch rc.Status {
			case ReproVerifiedFixed:
				out.ReproVerified++
				markAddressed(cf.Severity)
				continue
			case ReproStillFailing:
				out.ReproStillFailing++
				cp := cf
				cp.FindingID = namespaceCarryOverFindingID(round, cp)
				note := fmt.Sprintf("(repro still failing at tip, exit %d)", rc.PostFixExit)
				if !strings.Contains(cp.Claim, "(repro still failing at tip") {
					cp.Claim = cp.Claim + " " + note
				}
				out.CarryOverFindings = append(out.CarryOverFindings, cp)
				continue
			default:
				if landedSet[taskByFindingIdx[i]] {
					markAddressed(cf.Severity)
					continue
				}
			}
		} else if landedSet[taskByFindingIdx[i]] {
			markAddressed(cf.Severity)
			continue
		}

		cp := cf
		cp.FindingID = namespaceCarryOverFindingID(round, cp)
		out.CarryOverFindings = append(out.CarryOverFindings, cp)
	}

	if len(out.UpheldOracleReasons) == 0 {
		out.UpheldOracleReasons = nil
	}
	return out
}
