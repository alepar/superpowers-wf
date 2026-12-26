package superauto

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/form"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	MaxSpecOracleCases       = 16
	SpecOracleAdjudicatePath = "spec-oracle/adjudication.json"
)

// OracleTier partitions frozen pre-code acceptance cases into a public contract
// tier shared read-only with TaskWorkers and a held-out composed tier run only
// after implementation settles.
type OracleTier string

const (
	OracleTierVisible OracleTier = "visible"
	OracleTierHeldOut OracleTier = "heldout"
)

// OracleCase is one black-box acceptance check authored by SpecOracle.
type OracleCase struct {
	ID             string     `json:"id" pattern:"^O[1-9][0-9]*$" maxlen:"16" description:"Stable unique oracle case ID (O1, O2, ...)."`
	Tier           OracleTier `json:"tier" pattern:"^(visible|heldout)$" maxlen:"16" description:"'visible' for public contract checks shared read-only with TaskWorkers, or 'heldout' for cross-feature composed/edge-case tests held back until after implementation."`
	Title          string     `json:"title" maxlen:"200" description:"Short human-readable description of the contract or composed scenario tested."`
	RequirementIDs []string   `json:"requirementIds,omitempty" pattern:"^[A-Za-z0-9][A-Za-z0-9._:-]*$" maxlen:"64" description:"Optional requirement IDs (R1, R2, ...) from REQUIREMENT_CHECKLIST covered by this case."`
	Command        string     `json:"command" maxlen:"1000" description:"Self-contained shell command run with cwd=<worktree> and ORACLE_DIR=<tier frozen oracle root>; exit 0 means pass, non-zero means fail."`
	Expected       string     `json:"expected" maxlen:"1000" description:"Observable public contract or invariant asserted by this case."`
	Files          []string   `json:"files,omitempty" maxlen:"260" description:"Relative paths created under the tier's ORACLE_DIR (must start with visible/ or heldout/ matching tier)."`
}

// SpecOracleOutput is the typed output of SpecOracle.
type SpecOracleOutput struct {
	Summary string       `json:"summary" maxlen:"2000" description:"Concise summary of visible contract checks and held-out composed scenarios authored."`
	Cases   []OracleCase `json:"cases" description:"1 to 16 black-box acceptance cases split across visible and heldout tiers."`
}

// OracleAdjudicationVerdict classifies a failing SpecOracle case against the spec and code.
type OracleAdjudicationVerdict string

const (
	OracleCodeWrong  OracleAdjudicationVerdict = "code-wrong"
	OracleTestWrong  OracleAdjudicationVerdict = "oracle-wrong"
	OracleEnvBlocked OracleAdjudicationVerdict = "env-blocked"
)

// OracleCaseJudgment is the independent ruling on one failing SpecOracle case.
type OracleCaseJudgment struct {
	CaseID      string                    `json:"caseId" pattern:"^O[1-9][0-9]*$" maxlen:"16" description:"Failing oracle case ID being adjudicated."`
	Verdict     OracleAdjudicationVerdict `json:"verdict" pattern:"^(code-wrong|oracle-wrong|env-blocked)$" maxlen:"16" description:"'code-wrong' if the implementation violates the spec, 'oracle-wrong' if the oracle test is buggy or over-specifies an unpromised detail, or 'env-blocked' if environment/tooling prevented a fair run."`
	Severity    RoastSeverity             `json:"severity" pattern:"^(Blocking|Should-fix|FYI)$" maxlen:"16" description:"Blocking or Should-fix when code-wrong; FYI when oracle-wrong or env-blocked."`
	Location    string                    `json:"location,omitempty" maxlen:"500" description:"Primary file or component implicated (required when code-wrong)."`
	Paths       []form.Of[form.RepoPath]  `json:"paths,omitempty" description:"Repo-relative paths likely involved in the fix (when code-wrong)."`
	Rationale   string                    `json:"rationale" maxlen:"2000" description:"Concrete reasoning citing spec text, code behavior, and the observed counterexample."`
	FixGuidance string                    `json:"fixGuidance,omitempty" maxlen:"1500" description:"Actionable fix guidance when verdict is code-wrong."`
}

// SpecOracleAdjudication is the typed output of SpecOracleAdjudicate.
type SpecOracleAdjudication struct {
	Summary   string               `json:"summary" maxlen:"2000" description:"Concise adjudication summary across all failing oracle cases."`
	Judgments []OracleCaseJudgment `json:"judgments" description:"Exactly one judgment per failing oracle case ID supplied in FAILING_CASES_JSON."`
}

// OracleFileHash records the frozen SHA-256 digest of one file under {records}/spec-oracle-visible/ or {records}/spec-oracle/.
type OracleFileHash struct {
	RelPath string `json:"relPath"`
	SHA256  string `json:"sha256"`
}

// SpecOracleManifest is the frozen full manifest persisted at {records}/spec-oracle/manifest.json.
type SpecOracleManifest struct {
	Summary string           `json:"summary"`
	Cases   []OracleCase     `json:"cases"`
	Files   []OracleFileHash `json:"files,omitempty"`
}

// SpecOracleVisibleManifest is the visible-only manifest shared read-only with TaskWorkers.
type SpecOracleVisibleManifest struct {
	Cases []OracleCase     `json:"cases"`
	Files []OracleFileHash `json:"files,omitempty"`
}

// OracleCaseResult records one deterministic execution of an OracleCase.
type OracleCaseResult struct {
	ID             string     `json:"id"`
	Tier           OracleTier `json:"tier"`
	Title          string     `json:"title"`
	RequirementIDs []string   `json:"requirementIds,omitempty"`
	Command        string     `json:"command"`
	Expected       string     `json:"expected,omitempty"`
	Passed         bool       `json:"passed"`
	SkippedWaived  bool       `json:"skippedWaived,omitempty"`
	ExitCode       int        `json:"exitCode"`
	TimedOut       bool       `json:"timedOut,omitempty"`
	OutputTail     string     `json:"outputTail,omitempty"`
	FileSnippets   string     `json:"fileSnippets,omitempty"`
}

type specOraclePrepOut struct {
	Enabled               bool     `json:"enabled"`
	SpecPath              string   `json:"specPath"`
	ContractTaskID        string   `json:"contractTaskId,omitempty"`
	ContractBuildVerified bool     `json:"contractBuildVerified"`
	RequirementChecklist  string   `json:"requirementChecklist,omitempty"`
	SuiteCommand          string   `json:"suiteCommand"`
	BuildCommand          string   `json:"buildCommand,omitempty"`
	PrePorcelainLines     []string `json:"prePorcelainLines,omitempty"`
	OracleEvalReqJSON     string   `json:"oracleEvalReqJson"`
}

type specOracleFreezeObsRaw struct {
	GitStatusOK    bool             `json:"gitStatusOk"`
	DirtyError     string           `json:"dirtyError,omitempty"`
	PorcelainLines []string         `json:"porcelainLines,omitempty"`
	HasSymlink     bool             `json:"hasSymlink,omitempty"`
	ExtraEntries   []string         `json:"extraEntries,omitempty"`
	AbsVisibleRoot string           `json:"absVisibleRoot"`
	AbsOracleDir   string           `json:"absOracleDir"`
	Files          []OracleFileHash `json:"files,omitempty"`
}

type specOracleFreezeOut struct {
	OracleActive          bool             `json:"oracleActive"`
	WorktreeClean         bool             `json:"worktreeClean"`
	DisableReason         string           `json:"disableReason,omitempty"`
	OracleDir             string           `json:"oracleDir,omitempty"`
	VisibleRootDir        string           `json:"visibleRootDir,omitempty"`
	VisibleDir            string           `json:"visibleDir,omitempty"`
	VisibleManifest       string           `json:"visibleManifest,omitempty"`
	ManifestJSON          string           `json:"manifestJson"`
	ManifestSHA256        string           `json:"manifestSha256,omitempty"`
	VisibleManifestJSON   string           `json:"visibleManifestJson"`
	VisibleManifestSHA256 string           `json:"visibleManifestSha256,omitempty"`
	Cases                 []OracleCase     `json:"cases,omitempty"`
	Files                 []OracleFileHash `json:"files,omitempty"`
	OracleEvalReqJSON     string           `json:"oracleEvalReqJson"`
}

type specOracleEvalReq struct {
	IntegrationWorktree   string           `json:"integrationWorktree"`
	VisibleRootDir        string           `json:"visibleRootDir"`
	OracleDir             string           `json:"oracleDir"`
	ManifestSHA256        string           `json:"manifestSha256"`
	VisibleManifestSHA256 string           `json:"visibleManifestSha256"`
	Cases                 []OracleCase     `json:"cases"`
	Files                 []OracleFileHash `json:"files,omitempty"`
	WaivedCaseIDs         []string         `json:"waivedCaseIds,omitempty"`
}

type specOracleEvalOut struct {
	Ran                 bool               `json:"ran"`
	EvalUnavailable     bool               `json:"evalUnavailable,omitempty"`
	UnavailableReason   string             `json:"unavailableReason,omitempty"`
	EvaluatedSHA        string             `json:"evaluatedSha,omitempty"`
	IntegrityOK         bool               `json:"integrityOk"`
	TamperedFiles       []string           `json:"tamperedFiles,omitempty"`
	VisiblePassed       int                `json:"visiblePassed"`
	VisibleFailed       int                `json:"visibleFailed"`
	HeldOutPassed       int                `json:"heldOutPassed"`
	HeldOutFailed       int                `json:"heldOutFailed"`
	Results             []OracleCaseResult `json:"results,omitempty"`
	FailingCaseIDs      []string           `json:"failingCaseIds,omitempty"`
	FailingCasesJSON    string             `json:"failingCasesJson,omitempty"`
	EvalJSON            string             `json:"evalJson"`
	Slug                string             `json:"slug,omitempty"`
	Goal                string             `json:"goal"`
	NFR                 string             `json:"nfr,omitempty"`
	IntegrationWorktree string             `json:"integrationWorktree,omitempty" pattern:"^[^-\\x00\\n][^\\x00\\n]*$"`
	FullSpecPath        string             `json:"fullSpecPath,omitempty"`
	ResearchDossierPath string             `json:"researchDossierPath,omitempty"`
}

type specOracleAdjudicateRecordOut struct {
	Slug              string          `json:"slug,omitempty"`
	AdjudicationJSON  string          `json:"adjudicationJson"`
	CodeWrongCount    int             `json:"codeWrongCount"`
	WaivedCaseIDs     []string        `json:"waivedCaseIds,omitempty"`
	EnvBlockedCaseIDs []string        `json:"envBlockedCaseIds,omitempty"`
	Findings          []ReportFinding `json:"findings,omitempty"`
}

var leadingReqIDRE = regexp.MustCompile(`^(?i)r([1-9][0-9]*)\s*[:.-]\s*(.+)$`)

func observeSpecOraclePorcelain() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("git", "-C", "{integrationWorktree}", "status", "--porcelain").In("."),
	)
}

func parsePorcelainLines(stdout string) []string {
	var out []string
	for _, ln := range strings.Split(stdout, "\n") {
		ln = strings.TrimRight(ln, "\r")
		if strings.TrimSpace(ln) != "" {
			out = append(out, ln)
		}
	}
	slices.Sort(out)
	return out
}

func diffPorcelainStatus(pre, post []string) (clean bool, diff string) {
	p1 := slices.Clone(pre)
	p2 := slices.Clone(post)
	slices.Sort(p1)
	slices.Sort(p2)
	if slices.Equal(p1, p2) {
		return true, ""
	}
	preCounts := make(map[string]int, len(p1))
	for _, s := range p1 {
		preCounts[s]++
	}
	postCounts := make(map[string]int, len(p2))
	for _, s := range p2 {
		postCounts[s]++
	}
	var delta []string
	for _, s := range p2 {
		if preCounts[s] > 0 {
			preCounts[s]--
			continue
		}
		delta = append(delta, s)
	}
	for _, s := range p1 {
		if postCounts[s] > 0 {
			postCounts[s]--
			continue
		}
		delta = append(delta, "removed/changed: "+s)
	}
	return false, strings.Join(delta, "; ")
}

func sha256HexString(s string) string {
	sum := sha256.Sum256([]byte(s))
	return hex.EncodeToString(sum[:])
}

func cleanOracleRelFile(raw string, tier OracleTier) (string, error) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", fmt.Errorf("file path cannot be empty")
	}
	if strings.HasPrefix(trimmed, "/") || strings.Contains(trimmed, "\\") {
		return "", fmt.Errorf("file path %q must be relative to ORACLE_DIR with forward slashes", raw)
	}
	cleaned := path.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") {
		return "", fmt.Errorf("file path %q escapes ORACLE_DIR", raw)
	}
	wantPrefix := string(tier) + "/"
	if !strings.HasPrefix(cleaned, wantPrefix) {
		return "", fmt.Errorf("file path %q for tier %q must live under %q", raw, tier, wantPrefix)
	}
	return cleaned, nil
}

func validateSpecOracleOutput(o SpecOracleOutput) error {
	if strings.TrimSpace(o.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if len(o.Cases) == 0 || len(o.Cases) > MaxSpecOracleCases {
		return fmt.Errorf("cases must contain 1 to %d items, got %d", MaxSpecOracleCases, len(o.Cases))
	}
	seenID := make(map[string]bool, len(o.Cases))
	for i, c := range o.Cases {
		id := strings.TrimSpace(c.ID)
		if id == "" {
			return fmt.Errorf("cases[%d]: id is required", i)
		}
		if seenID[id] {
			return fmt.Errorf("cases[%d]: duplicate case id %q", i, id)
		}
		seenID[id] = true
		switch c.Tier {
		case OracleTierVisible, OracleTierHeldOut:
		default:
			return fmt.Errorf("cases[%d] (%s): tier %q must be visible or heldout", i, id, c.Tier)
		}
		if strings.TrimSpace(c.Title) == "" {
			return fmt.Errorf("cases[%d] (%s): title is required", i, id)
		}
		cmd := strings.TrimSpace(c.Command)
		if cmd == "" {
			return fmt.Errorf("cases[%d] (%s): command is required", i, id)
		}
		if c.Tier == OracleTierVisible && strings.Contains(cmd, "heldout") {
			return fmt.Errorf("cases[%d] (%s): visible tier command must not reference heldout", i, id)
		}
		if c.Tier == OracleTierHeldOut && strings.Contains(cmd, "visible/") {
			return fmt.Errorf("cases[%d] (%s): heldout tier command must reference heldout/ rather than visible/ (tiers use separate roots)", i, id)
		}
		if strings.TrimSpace(c.Expected) == "" {
			return fmt.Errorf("cases[%d] (%s): expected is required", i, id)
		}
		for j, f := range c.Files {
			if _, err := cleanOracleRelFile(f, c.Tier); err != nil {
				return fmt.Errorf("cases[%d] (%s) files[%d]: %w", i, id, j, err)
			}
		}
	}
	return nil
}

func specOracleCheck() wf.Check[SpecOracleOutput] {
	valid := SpecOracleOutput{
		Summary: "Authored 1 visible public contract check and 1 held-out composed scenario.",
		Cases: []OracleCase{
			{
				ID:       "O1",
				Tier:     OracleTierVisible,
				Title:    "Public CLI contract",
				Command:  "sh \"$ORACLE_DIR/visible/o1.sh\"",
				Expected: "Exits 0 and prints expected output.",
				Files:    []string{"visible/o1.sh"},
			},
		},
	}
	return wf.Checkf("spec-oracle-output", func(o SpecOracleOutput, _ wf.Ctx) error {
		return validateSpecOracleOutput(o)
	}).
		Accepts(valid).
		Refuses(SpecOracleOutput{Summary: "missing cases"}, "cases must contain 1 to 16 items, got 0")
}

func validateSpecOracleAdjudication(adj SpecOracleAdjudication, failingIDs []string) error {
	if strings.TrimSpace(adj.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if len(adj.Judgments) == 0 {
		return fmt.Errorf("judgments must not be empty")
	}
	wantSet := make(map[string]bool, len(failingIDs))
	for _, id := range failingIDs {
		if t := strings.TrimSpace(id); t != "" {
			wantSet[t] = true
		}
	}
	seen := make(map[string]bool, len(adj.Judgments))
	for i, j := range adj.Judgments {
		cid := strings.TrimSpace(j.CaseID)
		if cid == "" {
			return fmt.Errorf("judgments[%d]: caseId is required", i)
		}
		if seen[cid] {
			return fmt.Errorf("judgments[%d]: duplicate caseId %q", i, cid)
		}
		seen[cid] = true
		if len(wantSet) > 0 && !wantSet[cid] {
			return fmt.Errorf("judgments[%d]: caseId %q is not in FAILING_CASES_JSON", i, cid)
		}
		if strings.TrimSpace(j.Rationale) == "" {
			return fmt.Errorf("judgments[%d] (%s): rationale is required", i, cid)
		}
		switch j.Verdict {
		case OracleCodeWrong:
			if j.Severity != SeverityBlocking && j.Severity != SeverityShouldFix {
				return fmt.Errorf("judgments[%d] (%s): code-wrong severity must be Blocking or Should-fix, got %q", i, cid, j.Severity)
			}
			if strings.TrimSpace(j.Location) == "" {
				return fmt.Errorf("judgments[%d] (%s): location is required when verdict is code-wrong", i, cid)
			}
			if strings.TrimSpace(j.FixGuidance) == "" {
				return fmt.Errorf("judgments[%d] (%s): fixGuidance is required when verdict is code-wrong", i, cid)
			}
		case OracleTestWrong, OracleEnvBlocked:
			if j.Severity != SeverityFYI {
				return fmt.Errorf("judgments[%d] (%s): %s severity must be FYI, got %q", i, cid, j.Verdict, j.Severity)
			}
		default:
			return fmt.Errorf("judgments[%d] (%s): invalid verdict %q", i, cid, j.Verdict)
		}
	}
	for id := range wantSet {
		if !seen[id] {
			return fmt.Errorf("missing judgment for failing oracle case %q", id)
		}
	}
	return nil
}

func specOracleAdjudicationCheck[S any](evalState *wf.Compute[S, specOracleEvalOut]) wf.Check[SpecOracleAdjudication] {
	valid := SpecOracleAdjudication{
		Summary: "Adjudicated O1 as a real implementation defect against the spec.",
		Judgments: []OracleCaseJudgment{{
			CaseID:      "O1",
			Verdict:     OracleCodeWrong,
			Severity:    SeverityBlocking,
			Location:    "pkg/calc.go:12",
			Rationale:   "Spec requires division by zero to return an error rather than panic.",
			FixGuidance: "Guard divisor == 0 in Div and return ErrDivideByZero.",
		}},
	}
	return wf.Checkf("spec-oracle-adjudication", func(adj SpecOracleAdjudication, c wf.Ctx) error {
		var failing []string
		if evalState != nil && c != nil {
			failing = wf.ComputedOf(c, evalState).FailingCaseIDs
		}
		return validateSpecOracleAdjudication(adj, failing)
	}).
		Accepts(valid).
		Refuses(SpecOracleAdjudication{Summary: "empty"}, "judgments must not be empty")
}

// IMPORTANT: specOracleFreezePy is passed inline to shell.Run and must contain
// ZERO '{' or '}' characters so wf's placeholder binder and LintExec never
// treat script text as workflow placeholders.
const specOracleFreezePy = `import hashlib, json, os, subprocess, sys

def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

if len(sys.argv) < 4:
    emit(dict(gitStatusOk=False, dirtyError="missing arguments", absVisibleRoot="", absOracleDir=""))

vis_root = sys.argv[1]
oracle_dir = sys.argv[2]
wt = sys.argv[3]
abs_vis = os.path.abspath(vis_root)
abs_oracle = os.path.abspath(oracle_dir)

git_ok = True
dirty_err = ""
porcelain = []
if os.path.isdir(wt):
    p = subprocess.run(["git", "-C", wt, "status", "--porcelain"], capture_output=True, text=True)
    if p.returncode != 0:
        git_ok = False
        dirty_err = (p.stderr or p.stdout or "git status failed").strip()
    else:
        for ln in p.stdout.splitlines():
            ln = ln.rstrip("\r")
            if ln.strip():
                porcelain.append(ln)
else:
    git_ok = False
    dirty_err = "integration worktree missing"

files = []
has_symlink = False
extra_entries = []

def scan_tier_root(root_abs, allowed_sub):
    global has_symlink
    if not os.path.exists(root_abs):
        return
    if os.path.islink(root_abs):
        has_symlink = True
        return
    real_root = os.path.realpath(root_abs)
    try:
        top_names = sorted(os.listdir(root_abs))
    except Exception:
        has_symlink = True
        return
    for name in top_names:
        full_top = os.path.join(root_abs, name)
        if os.path.islink(full_top):
            has_symlink = True
        elif name != allowed_sub:
            extra_entries.append(allowed_sub + "-root:" + name)
    sub_dir = os.path.join(root_abs, allowed_sub)
    if not os.path.exists(sub_dir):
        return
    if os.path.islink(sub_dir):
        has_symlink = True
        return
    for cur_root, dirs, fnames in os.walk(sub_dir, followlinks=False):
        dirs.sort()
        fnames.sort()
        for dname in list(dirs):
            full_d = os.path.join(cur_root, dname)
            if os.path.islink(full_d):
                has_symlink = True
                dirs.remove(dname)
        for fname in fnames:
            full_f = os.path.join(cur_root, fname)
            if os.path.islink(full_f) or not os.path.isfile(full_f):
                has_symlink = True
                continue
            real_f = os.path.realpath(full_f)
            if not (real_f == real_root or real_f.startswith(real_root + os.sep)):
                has_symlink = True
                continue
            rel = os.path.relpath(full_f, root_abs).replace("\\", "/")
            h = hashlib.sha256()
            with open(full_f, "rb") as fp:
                while True:
                    chunk = fp.read(65536)
                    if not chunk:
                        break
                    h.update(chunk)
            files.append(dict(relPath=rel, sha256=h.hexdigest()))

scan_tier_root(abs_vis, "visible")
scan_tier_root(abs_oracle, "heldout")

files.sort(key=lambda x: x["relPath"])
emit(dict(
    gitStatusOk=git_ok,
    dirtyError=dirty_err,
    porcelainLines=porcelain,
    hasSymlink=has_symlink,
    extraEntries=extra_entries,
    absVisibleRoot=abs_vis,
    absOracleDir=abs_oracle,
    files=files,
))
`

func observeSpecOracleFreeze() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", specOracleFreezePy,
			inRecords(SpecOracleVisibleRootPath),
			inRecords(SpecOracleDirPath),
			"{integrationWorktree}").In("."),
	)
}

func buildSpecOracleEvalReqJSON(freeze specOracleFreezeOut, integrationWorktree string, waivedIDs []string) string {
	if !freeze.OracleActive || len(freeze.Cases) == 0 || strings.TrimSpace(integrationWorktree) == "" {
		return ""
	}
	waived := slices.Clone(waivedIDs)
	slices.Sort(waived)
	waived = slices.Compact(waived)
	req := specOracleEvalReq{
		IntegrationWorktree:   integrationWorktree,
		VisibleRootDir:        freeze.VisibleRootDir,
		OracleDir:             freeze.OracleDir,
		ManifestSHA256:        freeze.ManifestSHA256,
		VisibleManifestSHA256: freeze.VisibleManifestSHA256,
		Cases:                 freeze.Cases,
		Files:                 freeze.Files,
		WaivedCaseIDs:         waived,
	}
	b, err := json.Marshal(req)
	if err != nil {
		return ""
	}
	return string(b)
}

func buildSpecOracleFreeze(oracleOut SpecOracleOutput, prePorcelain []string, integrationWorktree string, res shell.Result, err error) specOracleFreezeOut {
	if len(oracleOut.Cases) == 0 {
		return specOracleFreezeOut{DisableReason: "spec oracle did not produce cases"}
	}
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return specOracleFreezeOut{DisableReason: "spec oracle freeze observation unavailable"}
	}
	var raw specOracleFreezeObsRaw
	if jerr := json.Unmarshal([]byte(res.Stdout), &raw); jerr != nil {
		return specOracleFreezeOut{DisableReason: "spec oracle freeze observation malformed"}
	}
	if !raw.GitStatusOK {
		reason := "spec oracle worktree status check failed"
		if raw.DirtyError != "" {
			reason += ": " + oneLine(raw.DirtyError)
		}
		return specOracleFreezeOut{WorktreeClean: false, DisableReason: reason}
	}
	wtClean, dirtyDiff := diffPorcelainStatus(prePorcelain, raw.PorcelainLines)
	if !wtClean {
		reason := "spec oracle modified integration worktree"
		if dirtyDiff != "" {
			reason += ": " + truncateTail(oneLine(dirtyDiff), 800)
		}
		return specOracleFreezeOut{WorktreeClean: false, DisableReason: reason}
	}
	if raw.HasSymlink {
		return specOracleFreezeOut{WorktreeClean: true, DisableReason: "symlink detected in spec oracle directory"}
	}
	if len(raw.ExtraEntries) > 0 {
		return specOracleFreezeOut{
			WorktreeClean: true,
			DisableReason: "unexpected entries in spec oracle directory: " + strings.Join(raw.ExtraEntries, ", "),
		}
	}
	hashByRel := make(map[string]string, len(raw.Files))
	for _, f := range raw.Files {
		hashByRel[f.RelPath] = f.SHA256
	}
	visibleCases := make([]OracleCase, 0, len(oracleOut.Cases))
	for _, c := range oracleOut.Cases {
		for _, f := range c.Files {
			cleaned, cerr := cleanOracleRelFile(f, c.Tier)
			if cerr != nil {
				return specOracleFreezeOut{WorktreeClean: true, DisableReason: cerr.Error()}
			}
			if _, ok := hashByRel[cleaned]; !ok {
				return specOracleFreezeOut{
					WorktreeClean: true,
					DisableReason: fmt.Sprintf("oracle case %s declared missing file %s", c.ID, cleaned),
				}
			}
		}
		if c.Tier == OracleTierVisible {
			visibleCases = append(visibleCases, c)
		}
	}
	var visibleFiles []OracleFileHash
	for _, f := range raw.Files {
		if strings.HasPrefix(f.RelPath, "visible/") {
			visibleFiles = append(visibleFiles, f)
		}
	}
	fullManifest := SpecOracleManifest{
		Summary: oracleOut.Summary,
		Cases:   oracleOut.Cases,
		Files:   raw.Files,
	}
	visManifest := SpecOracleVisibleManifest{
		Cases: visibleCases,
		Files: visibleFiles,
	}
	fullBytes, _ := json.MarshalIndent(fullManifest, "", "  ")
	visBytes, _ := json.MarshalIndent(visManifest, "", "  ")
	fullJSON := string(fullBytes) + "\n"
	visJSON := string(visBytes) + "\n"

	var visDir, visManifestPath string
	if len(visibleCases) > 0 && raw.AbsVisibleRoot != "" {
		visDir = raw.AbsVisibleRoot
		visManifestPath = filepath.Join(raw.AbsVisibleRoot, "visible-manifest.json")
	}
	out := specOracleFreezeOut{
		OracleActive:          true,
		WorktreeClean:         true,
		OracleDir:             raw.AbsOracleDir,
		VisibleRootDir:        raw.AbsVisibleRoot,
		VisibleDir:            visDir,
		VisibleManifest:       visManifestPath,
		ManifestJSON:          fullJSON,
		ManifestSHA256:        sha256HexString(fullJSON),
		VisibleManifestJSON:   visJSON,
		VisibleManifestSHA256: sha256HexString(visJSON),
		Cases:                 oracleOut.Cases,
		Files:                 raw.Files,
	}
	out.OracleEvalReqJSON = buildSpecOracleEvalReqJSON(out, integrationWorktree, nil)
	return out
}

const chmodOracleReadOnlyScript = `set -euo pipefail
for dir in "$@"; do
  if [ -d "$dir" ]; then
    while IFS= read -r -d '' f; do
      chmod a-w "$f" 2>/dev/null || true
    done < <(find "$dir" -type f -print0 2>/dev/null)
  fi
done`

func lockSpecOracleReadOnlyEffect() wf.Effect {
	return shell.Effect(
		wf.KeyWith("spec-oracle-chmod", wf.Template("{slug}"), wf.Template("{run}")),
		shell.RunWith("bash", "-c", chmodOracleReadOnlyScript, "spec-oracle-chmod",
			effectRecordPath(SpecOracleVisibleRootPath),
			effectRecordPath(SpecOracleDirPath)),
	)
}

// IMPORTANT: specOracleEvalPy is passed inline to shell.Run and must contain
// ZERO '{' or '}' characters so wf's placeholder binder and LintExec never
// treat script text as workflow placeholders.
const specOracleEvalPy = `import hashlib, json, os, shutil, signal, subprocess, sys, tempfile, time
` + pyLinkNodeModulesHelper + `
def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

records_anchor = ""
if len(sys.argv) >= 2:
    records_anchor = sys.argv[1].strip()

raw_in = sys.stdin.read().strip()
if not raw_in:
    emit(dict(ran=False, integrityOk=True))

try:
    req = json.loads(raw_in)
except Exception as ex:
    emit(dict(ran=False, evalUnavailable=True, integrityOk=True, unavailableReason="invalid eval request json: " + str(ex)))

wt = str(req.get("integrationWorktree") or "").strip()
vis_root = str(req.get("visibleRootDir") or "").strip()
held_root = str(req.get("oracleDir") or "").strip()
want_manifest_sha = str(req.get("manifestSha256") or "").strip()
want_vis_manifest_sha = str(req.get("visibleManifestSha256") or "").strip()
cases = list(req.get("cases") or [])
waived = set([str(x) for x in (req.get("waivedCaseIds") or []) if x])

if not cases or not wt:
    emit(dict(ran=False, integrityOk=True))

if not os.path.isdir(wt):
    emit(dict(ran=False, evalUnavailable=True, integrityOk=True, unavailableReason="integration worktree missing"))

p_head = subprocess.run(["git", "-C", wt, "rev-parse", "HEAD"], capture_output=True, text=True)
if p_head.returncode != 0 or not p_head.stdout.strip():
    emit(dict(ran=False, evalUnavailable=True, integrityOk=True, unavailableReason="integration worktree HEAD unavailable"))
head_sha = p_head.stdout.strip()

def file_sha256(path_s):
    h = hashlib.sha256()
    with open(path_s, "rb") as fp:
        while True:
            chunk = fp.read(65536)
            if not chunk:
                break
            h.update(chunk)
    return h.hexdigest()

expected_files = dict()
for item in (req.get("files") or []):
    rp = str(item.get("relPath") or "").strip()
    sh = str(item.get("sha256") or "").strip()
    if rp:
        expected_files[rp] = sh

actual_files = dict()
tampered = []

def check_manifest_file(root_p, fname, want_sha):
    if not want_sha:
        return
    mp = os.path.join(root_p, fname)
    if os.path.islink(mp):
        tampered.append(fname + " (symlink)")
        return
    if not os.path.isfile(mp):
        tampered.append(fname + " (missing)")
        return
    real_root = os.path.realpath(root_p)
    real_mp = os.path.realpath(mp)
    if not real_mp.startswith(real_root + os.sep):
        tampered.append(fname + " (escaped root)")
        return
    try:
        got_sha = file_sha256(mp)
    except Exception as ex:
        tampered.append(fname + " (" + str(ex) + ")")
        return
    if got_sha != want_sha:
        tampered.append(fname + " (sha256 mismatch)")

def verify_root_tree(root_p, allowed_sub, ignored_top_files):
    if not root_p:
        tampered.append(allowed_sub + " (missing root path)")
        return
    abs_r = os.path.abspath(root_p)
    if os.path.islink(abs_r):
        tampered.append(allowed_sub + " (symlink root)")
        return
    if not os.path.isdir(abs_r):
        tampered.append(allowed_sub + " (missing root directory)")
        return
    real_r = os.path.realpath(abs_r)
    for cur_root, dirs, fnames in os.walk(abs_r, followlinks=False):
        dirs.sort()
        fnames.sort()
        for dname in list(dirs):
            full_d = os.path.join(cur_root, dname)
            rel_d = os.path.relpath(full_d, abs_r).replace("\\", "/")
            if os.path.islink(full_d):
                tampered.append(rel_d + " (symlink)")
                dirs.remove(dname)
                continue
            if cur_root == abs_r and dname != allowed_sub:
                tampered.append(rel_d + " (unexpected directory)")
                dirs.remove(dname)
        for fname in fnames:
            full_f = os.path.join(cur_root, fname)
            rel_f = os.path.relpath(full_f, abs_r).replace("\\", "/")
            if os.path.islink(full_f):
                tampered.append(rel_f + " (symlink)")
                continue
            if cur_root == abs_r and fname in ignored_top_files:
                continue
            if not rel_f.startswith(allowed_sub + "/"):
                tampered.append(rel_f + " (unexpected file)")
                continue
            if not os.path.isfile(full_f):
                tampered.append(rel_f + " (not regular file)")
                continue
            real_f = os.path.realpath(full_f)
            if not real_f.startswith(real_r + os.sep):
                tampered.append(rel_f + " (escaped root)")
                continue
            try:
                actual_files[rel_f] = file_sha256(full_f)
            except Exception as ex:
                tampered.append(rel_f + " (" + str(ex) + ")")

abs_vis = os.path.abspath(vis_root) if vis_root else ""
abs_held = os.path.abspath(held_root) if held_root else ""

verify_root_tree(abs_vis, "visible", set(["visible-manifest.json"]))
verify_root_tree(abs_held, "heldout", set(["manifest.json", "adjudication.json", "eval-post-tasks.json", "eval-final.json"]))
if abs_vis:
    check_manifest_file(abs_vis, "visible-manifest.json", want_vis_manifest_sha)
if abs_held:
    check_manifest_file(abs_held, "manifest.json", want_manifest_sha)

for rp, want_sha in sorted(expected_files.items()):
    got_sha = actual_files.get(rp)
    if got_sha is None:
        tampered.append(rp + " (missing)")
    elif got_sha != want_sha:
        tampered.append(rp + " (sha256 mismatch)")

for rp in sorted(actual_files.keys()):
    if rp not in expected_files:
        tampered.append(rp + " (unexpected file)")

# STRICT INTEGRITY GATE: Never execute any command when oracle files or manifests were tampered!
if len(tampered) > 0:
    emit(dict(
        ran=True,
        evaluatedSha=head_sha,
        integrityOk=False,
        tamperedFiles=tampered,
        visiblePassed=0,
        visibleFailed=0,
        heldOutPassed=0,
        heldOutFailed=0,
        results=[],
    ))

non_waived = [c for c in cases if str(c.get("id") or "") not in waived]
if not non_waived:
    waived_results = []
    for c in cases:
        waived_results.append(dict(
            id=str(c.get("id") or ""),
            tier=str(c.get("tier") or "visible"),
            title=str(c.get("title") or ""),
            requirementIds=list(c.get("requirementIds") or []),
            command=str(c.get("command") or ""),
            expected=str(c.get("expected") or ""),
            passed=True,
            skippedWaived=True,
            exitCode=0,
        ))
    emit(dict(
        ran=True,
        evaluatedSha=head_sha,
        integrityOk=True,
        tamperedFiles=[],
        visiblePassed=0,
        visibleFailed=0,
        heldOutPassed=0,
        heldOutFailed=0,
        results=waived_results,
    ))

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
vis_pass = 0
vis_fail = 0
held_pass = 0
held_fail = 0

try:
    r_add = subprocess.run(["git", "-C", wt, "worktree", "add", "-q", "--detach", replay_wt, head_sha], capture_output=True, text=True)
    if r_add.returncode != 0:
        cleanup_all()
        emit(dict(
            ran=False,
            evalUnavailable=True,
            evaluatedSha=head_sha,
            integrityOk=True,
            unavailableReason="spec oracle disposable worktree setup failed",
        ))
    link_node_modules(wt, replay_wt)

    for c in cases:
        cid = str(c.get("id") or "")
        tier = str(c.get("tier") or "visible")
        title = str(c.get("title") or "")
        reqs = list(c.get("requirementIds") or [])
        cmd = str(c.get("command") or "")
        expected = str(c.get("expected") or "")
        cfiles = list(c.get("files") or [])

        if cid in waived:
            results.append(dict(
                id=cid, tier=tier, title=title, requirementIds=reqs,
                command=cmd, expected=expected, passed=True, skippedWaived=True, exitCode=0
            ))
            continue

        rem = deadline - time.monotonic()
        if rem <= 5.0:
            cleanup_all()
            emit(dict(
                ran=False,
                evalUnavailable=True,
                evaluatedSha=head_sha,
                integrityOk=True,
                unavailableReason="spec oracle evaluation exceeded batch deadline",
                results=results,
            ))

        case_timeout = min(120.0, max(1.0, rem - 2.0))
        tmp_dir = tempfile.mkdtemp(prefix="scratch-", dir=holder_dir)
        env = dict(os.environ)
        env["ORACLE_DIR"] = abs_vis if tier == "visible" else abs_held
        env["ORACLE_SCRATCH"] = tmp_dir
        exit_code = 1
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
            out_raw, err_raw = proc.communicate(timeout=case_timeout)
            active_pgid[0] = None
            exit_code = proc.returncode
            out_s = (out_raw or "").strip()
            err_s = (err_raw or "").strip()
            if out_s and err_s:
                combined = out_s + "\n--- stderr ---\n" + err_s
            else:
                combined = out_s or err_s
        except subprocess.TimeoutExpired:
            timed_out = True
            exit_code = 124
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
            combined = "timed out after %ds" % int(case_timeout)
        except Exception as ex:
            active_pgid[0] = None
            exit_code = 125
            combined = "execution error: " + str(ex)
        finally:
            active_pgid[0] = None
            shutil.rmtree(tmp_dir, ignore_errors=True)
            subprocess.run(["git", "-C", replay_wt, "checkout", "-q", "--", "."], capture_output=True)
            subprocess.run(["git", "-C", replay_wt, "clean", "-fdq"], capture_output=True)

        if len(combined) > 2048:
            combined = "... (truncated)\n" + combined[-2048:]

        passed = (exit_code == 0 and not timed_out)
        if tier == "heldout":
            if passed:
                held_pass += 1
            else:
                held_fail += 1
        else:
            if passed:
                vis_pass += 1
            else:
                vis_fail += 1

        snippets = ""
        if not passed and cfiles:
            parts = []
            total_b = 0
            tier_root = abs_vis if tier == "visible" else abs_held
            for rf in cfiles:
                clean_rf = os.path.normpath(rf).replace("\\", "/")
                if clean_rf.startswith("../") or clean_rf.startswith("/"):
                    continue
                fp_path = os.path.join(tier_root, clean_rf)
                if os.path.isfile(fp_path) and not os.path.islink(fp_path):
                    try:
                        with open(fp_path, "r", encoding="utf-8", errors="replace") as fobj:
                            body = fobj.read(8192)
                        parts.append("=== " + clean_rf + " ===\n" + body)
                        total_b += len(body)
                        if total_b >= 16384:
                            break
                    except Exception:
                        pass
            snippets = "\n\n".join(parts)

        results.append(dict(
            id=cid,
            tier=tier,
            title=title,
            requirementIds=reqs,
            command=cmd,
            expected=expected,
            passed=passed,
            exitCode=exit_code,
            timedOut=timed_out,
            outputTail=combined,
            fileSnippets=snippets,
        ))
finally:
    cleanup_all()

emit(dict(
    ran=True,
    evaluatedSha=head_sha,
    integrityOk=True,
    tamperedFiles=[],
    visiblePassed=vis_pass,
    visibleFailed=vis_fail,
    heldOutPassed=held_pass,
    heldOutFailed=held_fail,
    results=results,
))
`

func observeSpecOracleEval(stdinField string) wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", specOracleEvalPy, inRecords(SpecOracleDirPath)).
			WithStdin("{" + stdinField + "}").
			In("."),
	)
}

func decodeSpecOracleEval(res shell.Result, err error) specOracleEvalOut {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		reason := "spec oracle evaluation failed"
		if err != nil {
			reason += ": " + oneLine(err.Error())
		} else if se := strings.TrimSpace(res.Stderr); se != "" {
			reason += ": " + truncateTail(oneLine(se), 300)
		}
		return specOracleEvalOut{
			Ran:               false,
			EvalUnavailable:   true,
			UnavailableReason: reason,
			IntegrityOK:       true,
			EvalJSON:          "{\"ran\":false,\"evalUnavailable\":true,\"integrityOk\":true}\n",
		}
	}
	var out specOracleEvalOut
	if jerr := json.Unmarshal([]byte(res.Stdout), &out); jerr != nil {
		return specOracleEvalOut{
			Ran:               false,
			EvalUnavailable:   true,
			UnavailableReason: "spec oracle evaluation output malformed",
			IntegrityOK:       true,
			EvalJSON:          "{\"ran\":false,\"evalUnavailable\":true,\"integrityOk\":true}\n",
		}
	}
	var failing []OracleCaseResult
	for _, r := range out.Results {
		if !r.Passed && !r.SkippedWaived {
			out.FailingCaseIDs = append(out.FailingCaseIDs, r.ID)
			failing = append(failing, r)
		}
	}
	if len(failing) > 0 {
		fb, _ := json.MarshalIndent(failing, "", "  ")
		out.FailingCasesJSON = string(fb)
	}
	eb, _ := json.MarshalIndent(out, "", "  ")
	out.EvalJSON = string(eb) + "\n"
	return out
}

var heldoutPathLeakRE = regexp.MustCompile(`[^\s"']*heldout/[^\s"']*`)

func sanitizeHeldOutText(s, oracleDir string) string {
	if oracleDir != "" {
		s = strings.ReplaceAll(s, oracleDir, "<heldout-oracle>")
	}
	return heldoutPathLeakRE.ReplaceAllString(s, "<heldout-check>")
}

func buildSpecOracleAdjudicateRecord(adj SpecOracleAdjudication, freeze specOracleFreezeOut, eval specOracleEvalOut) specOracleAdjudicateRecordOut {
	caseByID := make(map[string]OracleCase, len(freeze.Cases))
	for _, c := range freeze.Cases {
		caseByID[c.ID] = c
	}
	resByID := make(map[string]OracleCaseResult, len(eval.Results))
	for _, r := range eval.Results {
		resByID[r.ID] = r
	}

	var out specOracleAdjudicateRecordOut
	for _, j := range adj.Judgments {
		cid := strings.TrimSpace(j.CaseID)
		switch j.Verdict {
		case OracleTestWrong:
			out.WaivedCaseIDs = append(out.WaivedCaseIDs, cid)
		case OracleEnvBlocked:
			out.WaivedCaseIDs = append(out.WaivedCaseIDs, cid)
			out.EnvBlockedCaseIDs = append(out.EnvBlockedCaseIDs, cid)
		case OracleCodeWrong:
			out.CodeWrongCount++
			oc := caseByID[cid]
			er := resByID[cid]
			tier := oc.Tier
			if tier == "" {
				tier = OracleTierVisible
			}
			title := strings.TrimSpace(oc.Title)
			if title == "" {
				title = cid
			}
			ev := strings.TrimSpace(j.Rationale)
			obsTail := strings.TrimSpace(er.OutputTail)
			var repro *FindingRepro
			var claim string
			if tier == OracleTierHeldOut {
				// Held-out cases keep their scripts/commands opaque to fix workers;
				// FinalAcceptanceReplay verifies held-out closure deterministically.
				ev = sanitizeHeldOutText(ev, freeze.OracleDir)
				if obsTail != "" {
					ev += "\nObserved failing symptom (exit " + fmt.Sprintf("%d", er.ExitCode) + "):\n" + sanitizeHeldOutText(obsTail, freeze.OracleDir)
				}
				reqNote := ""
				if len(oc.RequirementIDs) > 0 {
					reqNote = " [" + strings.Join(oc.RequirementIDs, ", ") + "]"
				}
				claim = fmt.Sprintf("[SpecOracle %s%s] %s", cid, reqNote, sanitizeHeldOutText(oneLine(j.Rationale), freeze.OracleDir))
			} else {
				if obsTail != "" {
					ev += "\nObserved failing oracle output:\n" + obsTail
				}
				if strings.TrimSpace(oc.Command) != "" {
					obsExit := er.ExitCode
					if obsExit == 0 {
						obsExit = 1
					}
					obsOut := truncateTail(obsTail, 1400)
					if obsOut == "" {
						obsOut = "oracle command exited non-zero"
					}
					repro = &FindingRepro{
						Command:        oc.Command,
						ObservedExit:   obsExit,
						ObservedOutput: obsOut,
					}
				}
				claim = fmt.Sprintf("[SpecOracle %s] %s — %s", cid, title, oneLine(j.Rationale))
			}
			loc := strings.TrimSpace(j.Location)
			if loc == "" {
				loc = "spec-oracle:" + cid
			}
			out.Findings = append(out.Findings, ReportFinding{
				FindingID:            cid,
				OracleCaseID:         cid,
				OracleTier:           tier,
				OracleRequirementIDs: slices.Clone(oc.RequirementIDs),
				Severity:             j.Severity,
				Location:             loc,
				Paths:                j.Paths,
				Claim:                claim,
				Evidence:             ev,
				FixShape:             sanitizeHeldOutText(strings.TrimSpace(j.FixGuidance), freeze.OracleDir),
				LedgerID:             RoastID("spec-oracle:"+cid, cid),
				Repro:                repro,
			})
		}
	}
	slices.Sort(out.WaivedCaseIDs)
	out.WaivedCaseIDs = slices.Compact(out.WaivedCaseIDs)
	slices.Sort(out.EnvBlockedCaseIDs)
	out.EnvBlockedCaseIDs = slices.Compact(out.EnvBlockedCaseIDs)
	raw, _ := json.MarshalIndent(adj, "", "  ")
	out.AdjudicationJSON = string(raw) + "\n"
	return out
}

func mergeConfirmedAndOracleFindings(roastConfirmed, oracleFindings []ReportFinding) []ReportFinding {
	if len(oracleFindings) == 0 {
		return roastConfirmed
	}
	out := make([]ReportFinding, 0, len(roastConfirmed)+len(oracleFindings))
	seen := make(map[string]bool, len(roastConfirmed)+len(oracleFindings))
	for _, f := range roastConfirmed {
		out = append(out, f)
		if f.LedgerID != "" {
			seen[f.LedgerID] = true
		}
		if f.FindingID != "" {
			seen["id:"+f.FindingID] = true
		}
		if f.OracleCaseID != "" {
			seen["oracle:"+f.OracleCaseID] = true
		}
	}
	for _, f := range oracleFindings {
		if (f.LedgerID != "" && seen[f.LedgerID]) ||
			(f.FindingID != "" && seen["id:"+f.FindingID]) ||
			(f.OracleCaseID != "" && seen["oracle:"+f.OracleCaseID]) {
			continue
		}
		if f.LedgerID != "" {
			seen[f.LedgerID] = true
		}
		if f.FindingID != "" {
			seen["id:"+f.FindingID] = true
		}
		if f.OracleCaseID != "" {
			seen["oracle:"+f.OracleCaseID] = true
		}
		out = append(out, f)
	}
	return out
}
