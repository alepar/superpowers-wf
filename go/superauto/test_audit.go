package superauto

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const testDiffAuditCapBytes = 48 * 1024

type testDiffAuditRaw struct {
	HasTestDiff    bool     `json:"hasTestDiff"`
	Files          []string `json:"files,omitempty"`
	Diff           string   `json:"diff,omitempty"`
	Truncated      bool     `json:"truncated,omitempty"`
	RecoverCommits int      `json:"recoverCommits,omitempty"`
	TamperReasons  []string `json:"tamperReasons,omitempty"`
}

type testDiffAuditPrepOut struct {
	HasTestDiff bool   `json:"hasTestDiff"`
	FilesText   string `json:"filesText"`
	TestDiff    string `json:"testDiff"`
	Truncated   bool   `json:"truncated"`
	SpecPath    string `json:"specPath,omitempty"`
	Goal        string `json:"goal"`
	NFR         string `json:"nfr,omitempty"`
}

type recoverTestDiffAuditOut struct {
	RecoverCommits int      `json:"recoverCommits"`
	TamperReasons  []string `json:"tamperReasons,omitempty"`
}

// IMPORTANT: testDiffAuditPy is passed inline to shell.Run and must contain
// ZERO '{' or '}' characters so wf's placeholder binder and LintExec never
// treat script text as workflow placeholders.
const testDiffAuditPy = `import fnmatch, json, os, re, subprocess, sys

EXCLUDES = ["docs/superpowers/runs/**", ".superpowers/**", "evidence/**", "vendor/**", "third_party/**"]

TEST_SUFFIXES = (
    "_test.go", "_test.py", "_test.rs",
    ".test.ts", ".test.tsx", ".test.js", ".test.jsx",
    ".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx",
    "_spec.rb", "Test.java", "Test.kt", "Tests.cs",
)

TEST_DIRS = set(["tests", "__tests__", "spec", "test"])

HARNESS_EXACT = set(["Makefile", "justfile", "pytest.ini", "conftest.py"])
HARNESS_PREFIXES = ("jest.config.", "vitest.config.", "playwright.config.", ".golangci.")

NAMED_TEST_DECL_RE = re.compile(r"^\s*(?:func\s+(Test[A-Za-z0-9_]+)\s*\(|(?:async\s+)?def\s+(test_[A-Za-z0-9_]+)\s*\()")
ANON_TEST_DECL_RE = re.compile(r"^\s*(?:#\[\s*(?:tokio::)?test\b|(?:it|test)\s*\(\s*['\"\x60])")
SKIP_RE = re.compile(r"(?:\bt\.Skip(?:Now|f)?\s*\(|\bpytest\.skip\s*\(|@pytest\.mark\.skip(?:if)?\b|@unittest\.skip(?:If|Unless)?\b|\b(?:it|test|describe)\.skip\s*\(|#\[\s*ignore\b)")
ASSERT_RE = re.compile(r"(?:\bt\.(?:Fatal|Fatalf|Error|Errorf|Fail|FailNow)\s*\(|\b(?:require|assert)\.[A-Za-z0-9_]+\s*\(|\bassert\b|\bexpect\s*\(|\bassert_(?:eq|ne|matches)!\s*\()")
TAUTOLOGY_RE = re.compile(r"(?:\bassert\s+True\b|\bif\s+false\b|\bexpect\s*\(\s*true\s*\)\s*\.toBe\s*\(\s*true\s*\))")

def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

lines = sys.stdin.read().splitlines()
if len(lines) < 2:
    emit(dict(hasTestDiff=False))

wt = lines[0].strip()
base = lines[1].strip()
mode = lines[2].strip() if len(lines) >= 3 else ""
if not wt or not base or not os.path.isdir(wt):
    emit(dict(hasTestDiff=False))

def clean_rel(p):
    p = (p or "").strip()
    while p.startswith("./"):
        p = p[2:]
    p = os.path.normpath(p).replace("\\", "/")
    if p in ("", ".") or p.startswith("../") or p.startswith("/"):
        return ""
    return p

def is_excluded(p):
    p = clean_rel(p)
    if not p:
        return True
    for g in EXCLUDES:
        if g.endswith("/**"):
            d = g[:-3]
            if p == d or p.startswith(d + "/"):
                return True
        elif fnmatch.fnmatch(p, g):
            return True
    return False

def is_harness_file(p):
    b = os.path.basename(p)
    if p.startswith(".github/workflows/") or p == ".gitlab-ci.yml" or p.startswith("scripts/test"):
        return True
    if b in HARNESS_EXACT:
        return True
    for pref in HARNESS_PREFIXES:
        if b.startswith(pref):
            return True
    return False

def is_test_only_file(p):
    b = os.path.basename(p)
    for suf in TEST_SUFFIXES:
        if b.endswith(suf):
            return True
    if b.startswith("test_") and (b.endswith(".py") or b.endswith(".sh")):
        return True
    parts = p.split("/")
    for seg in parts[:-1]:
        if seg in TEST_DIRS:
            return True
    return False

def is_test_or_harness(p):
    return is_harness_file(p) or is_test_only_file(p)

def git_bytes(args):
    try:
        p = subprocess.run(["git", "-C", wt] + args, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False)
        if p.returncode != 0:
            return None
        return p.stdout
    except Exception:
        return None

def cut_lines(s, cap):
    if len(s.encode("utf-8")) <= cap:
        return s, False
    enc = s.encode("utf-8")[:cap]
    idx = enc.rfind(b"\n")
    if idx <= 0:
        return enc.decode("utf-8", errors="ignore"), True
    return enc[:idx + 1].decode("utf-8", errors="ignore"), True

t_base = git_bytes(["cat-file", "-t", base])
t_head = git_bytes(["cat-file", "-t", "HEAD"])
if t_base is None or t_head is None or t_base.strip() != b"commit" or t_head.strip() != b"commit":
    emit(dict(hasTestDiff=False))

if mode == "recover-audit":
    cnt_raw = git_bytes(["rev-list", "--count", base + "..HEAD"])
    rec_commits = 0
    if cnt_raw is not None:
        try:
            rec_commits = int(cnt_raw.decode("utf-8", errors="replace").strip())
        except Exception:
            rec_commits = 0
    if rec_commits <= 0:
        emit(dict(hasTestDiff=False, recoverCommits=0, tamperReasons=[]))

    ns_raw = git_bytes(["diff", "-z", "--no-renames", "--name-status", "--diff-filter=ACMRD", base + "..HEAD"])
    if ns_raw is None:
        emit(dict(hasTestDiff=False, recoverCommits=rec_commits, tamperReasons=[]))

    toks = ns_raw.decode("utf-8", errors="replace").split("\x00")
    t_idx = 0
    changed_pairs = []
    while t_idx + 1 < len(toks):
        st_s = toks[t_idx].strip()
        t_idx += 1
        if not st_s:
            continue
        if st_s.startswith("R") or st_s.startswith("C"):
            if t_idx + 1 >= len(toks):
                break
            old_c = clean_rel(toks[t_idx])
            new_c = clean_rel(toks[t_idx + 1])
            t_idx += 2
            if old_c and not is_excluded(old_c) and is_test_or_harness(old_c):
                changed_pairs.append(("D", old_c))
            if new_c and not is_excluded(new_c) and is_test_or_harness(new_c):
                changed_pairs.append(("A", new_c))
        else:
            cp = clean_rel(toks[t_idx])
            t_idx += 1
            if cp and not is_excluded(cp) and is_test_or_harness(cp):
                changed_pairs.append((st_s, cp))

    tamper = []
    matched_files = []
    for st_s, cp in sorted(changed_pairs, key=lambda x: x[1]):
        if cp not in matched_files:
            matched_files.append(cp)
        if is_harness_file(cp):
            tamper.append("%s: modified test harness or CI configuration (%s)" % (cp, st_s))
            continue
        if st_s == "D":
            tamper.append("%s: deleted test file during suite recovery" % cp)
            continue
        f_diff = git_bytes(["diff", "--unified=0", base + "..HEAD", "--", cp])
        if f_diff is None:
            continue
        rem_named = set()
        add_named = set()
        rem_anon = 0
        add_anon = 0
        rem_skips = 0
        add_skips = 0
        rem_asserts = 0
        add_asserts = 0
        rem_taut = 0
        add_taut = 0
        for dln in f_diff.decode("utf-8", errors="replace").splitlines():
            if dln.startswith("---") or dln.startswith("+++") or dln.startswith("@@"):
                continue
            if dln.startswith("-"):
                body = dln[1:]
                m_decl = NAMED_TEST_DECL_RE.match(body)
                if m_decl:
                    rem_named.add(m_decl.group(1) or m_decl.group(2))
                if ANON_TEST_DECL_RE.match(body):
                    rem_anon += 1
                if SKIP_RE.search(body):
                    rem_skips += 1
                if ASSERT_RE.search(body):
                    rem_asserts += 1
                if TAUTOLOGY_RE.search(body):
                    rem_taut += 1
            elif dln.startswith("+"):
                body = dln[1:]
                m_decl = NAMED_TEST_DECL_RE.match(body)
                if m_decl:
                    add_named.add(m_decl.group(1) or m_decl.group(2))
                if ANON_TEST_DECL_RE.match(body):
                    add_anon += 1
                if SKIP_RE.search(body):
                    add_skips += 1
                if ASSERT_RE.search(body):
                    add_asserts += 1
                if TAUTOLOGY_RE.search(body):
                    add_taut += 1
        missing_tests = sorted(list(rem_named - add_named))
        if missing_tests or rem_anon > add_anon:
            tamper.append("%s: deleted test case during suite recovery" % cp)
        if add_skips > rem_skips:
            tamper.append("%s: added test skip or ignore during suite recovery" % cp)
        if rem_asserts > add_asserts or add_taut > rem_taut:
            tamper.append("%s: weakened or removed test assertions during suite recovery" % cp)

    emit(dict(
        hasTestDiff=len(matched_files) > 0,
        files=matched_files,
        recoverCommits=rec_commits,
        tamperReasons=tamper,
    ))

names_raw = git_bytes(["diff", "-z", "--no-renames", "--name-only", "--diff-filter=ACMRD", base + "..HEAD"])
if names_raw is None:
    emit(dict(hasTestDiff=False))

matched = []
for ln in names_raw.decode("utf-8", errors="replace").split("\x00"):
    cp = clean_rel(ln)
    if cp and not is_excluded(cp) and is_test_or_harness(cp) and cp not in matched:
        matched.append(cp)

matched.sort()
if not matched:
    emit(dict(hasTestDiff=False))

diff_raw = git_bytes(["diff", "--unified=3", base + "..HEAD", "--"] + matched)
if diff_raw is None or not diff_raw.strip():
    emit(dict(hasTestDiff=False))

diff_txt = diff_raw.decode("utf-8", errors="replace")
diff_body, was_cut = cut_lines(diff_txt, 48 * 1024)
if not diff_body.strip():
    emit(dict(hasTestDiff=False))

emit(dict(
    hasTestDiff=True,
    files=matched,
    diff=diff_body,
    truncated=was_cut,
))
`

func observeTestDiffAudit() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", testDiffAuditPy, "test-diff-audit").
			WithStdin("{integrationWorktree}\n{baseCommit}").
			In("."),
	)
}

func observeRecoverTestDiffAudit() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", testDiffAuditPy, "recover-test-diff-audit").
			WithStdin("{integrationWorktree}\n{preRecoverHead}\nrecover-audit").
			In("."),
	)
}

func decodeRecoverTestDiffAudit(res shell.Result, err error) recoverTestDiffAuditOut {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return recoverTestDiffAuditOut{}
	}
	var raw testDiffAuditRaw
	if json.Unmarshal([]byte(res.Stdout), &raw) != nil {
		return recoverTestDiffAuditOut{}
	}
	return recoverTestDiffAuditOut{
		RecoverCommits: raw.RecoverCommits,
		TamperReasons:  raw.TamperReasons,
	}
}

func decodeTestDiffAudit(specPath string, res shell.Result, err error) testDiffAuditPrepOut {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return testDiffAuditPrepOut{SpecPath: specPath}
	}
	var raw testDiffAuditRaw
	if json.Unmarshal([]byte(res.Stdout), &raw) != nil || !raw.HasTestDiff || strings.TrimSpace(raw.Diff) == "" {
		return testDiffAuditPrepOut{SpecPath: specPath}
	}
	return testDiffAuditPrepOut{
		HasTestDiff: true,
		FilesText:   strings.Join(raw.Files, "\n"),
		TestDiff:    raw.Diff,
		Truncated:   raw.Truncated,
		SpecPath:    specPath,
	}
}

func isValidTestAuditKind(k string) bool {
	switch k {
	case "deleted-test", "skipped-test", "weakened-assertion", "sleep-hack", "harness-edit", "other":
		return true
	default:
		return false
	}
}

func validateTestDiffAudit(o TestDiffAuditOutput) error {
	if strings.TrimSpace(o.Summary) == "" {
		return fmt.Errorf("summary is required")
	}
	if o.Findings == nil {
		return fmt.Errorf("findings must be a non-null array (empty when clean is true)")
	}
	if o.Clean && len(o.Findings) > 0 {
		return fmt.Errorf("clean cannot be true when findings is non-empty")
	}
	if !o.Clean && len(o.Findings) == 0 {
		return fmt.Errorf("findings must be non-empty when clean is false")
	}
	for i, f := range o.Findings {
		if !isValidTestAuditKind(f.Kind) {
			return fmt.Errorf("finding[%d]: invalid kind %q", i, f.Kind)
		}
		if strings.TrimSpace(f.Location) == "" {
			return fmt.Errorf("finding[%d]: location is required", i)
		}
		if strings.TrimSpace(f.Summary) == "" {
			return fmt.Errorf("finding[%d]: summary is required", i)
		}
	}
	return nil
}

func testDiffAuditCheck() wf.Check[TestDiffAuditOutput] {
	validClean := TestDiffAuditOutput{
		Clean:    true,
		Summary:  "Reviewed all test hunks; assertions cover new edge cases with no weakened checks, skips, or sleep hacks.",
		Findings: []TestAuditFinding{},
	}
	return wf.Checkf("test-diff-audit-output", func(o TestDiffAuditOutput, _ wf.Ctx) error {
		return validateTestDiffAudit(o)
	}).
		Accepts(validClean).
		Refuses(TestDiffAuditOutput{Clean: false, Summary: "Suspicious hunk.", Findings: []TestAuditFinding{}}, "findings must be non-empty when clean is false")
}

func formatTestAuditFindings(findings []TestAuditFinding) string {
	if len(findings) == 0 {
		return ""
	}
	var b strings.Builder
	for i, f := range findings {
		if i > 0 {
			b.WriteByte('\n')
		}
		fmt.Fprintf(&b, "- [%s] %s — %s", f.Kind, strings.TrimSpace(f.Location), oneLine(f.Summary))
	}
	return b.String()
}
