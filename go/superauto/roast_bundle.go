package superauto

import (
	"encoding/json"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	roastPrebundleCapBytes    = 120 * 1024
	roastProdBundleCapBytes   = 80 * 1024
	roastTestReserveCapBytes  = 40 * 1024
	roastJudgeBundleCapBytes  = 45 * 1024
	clusterFileBundleCapBytes = 64 * 1024
	specExploreBundleCapBytes = 64 * 1024
)

type roastPrebundleReq struct {
	Mode                RoastMode `json:"mode"`
	Workdir             string    `json:"workdir,omitempty"`
	ReviewBase          string    `json:"reviewBase,omitempty"`
	CapturedHead        string    `json:"capturedHead,omitempty"`
	DeltaMode           bool      `json:"deltaMode,omitempty"`
	SpecPath            string    `json:"specPath,omitempty"`
	PrevSpecRecord      string    `json:"prevSpecRecord,omitempty"`
	PrevSpecPath        string    `json:"prevSpecPath,omitempty"`
	ResearchDossierPath string    `json:"researchDossierPath,omitempty"`
	PriorFindingPaths   []string  `json:"priorFindingPaths,omitempty"`
	ReviewExcludes      []string  `json:"reviewExcludes,omitempty"`
}

type roastPrebundleRaw struct {
	Bundle        string   `json:"bundle,omitempty"`
	FilesIncluded []string `json:"filesIncluded,omitempty"`
	ChangedFiles  []string `json:"changedFiles,omitempty"`
	OmittedFiles  string   `json:"omittedFiles,omitempty"`
	Truncated     bool     `json:"truncated,omitempty"`
	DeltaActive   bool     `json:"deltaActive,omitempty"`
	JudgeBundle   string   `json:"judgeBundle,omitempty"`
	JudgeFiles    []string `json:"judgeFiles,omitempty"`
}

type roastExplorePrepOut struct {
	SkipExplore   bool             `json:"skipExplore,omitempty"`
	DeltaMode     bool             `json:"deltaMode,omitempty"`
	PriorReport   string           `json:"priorReport,omitempty"`
	Bundle        string           `json:"bundle,omitempty"`
	FilesIncluded []string         `json:"filesIncluded,omitempty"`
	OmittedFiles  string           `json:"omittedFiles,omitempty"`
	Truncated     bool             `json:"truncated,omitempty"`
	JudgeBundle   string           `json:"judgeBundle,omitempty"`
	JudgeFiles    []string         `json:"judgeFiles,omitempty"`
	Lanes         []RoastScoutItem `json:"lanes"`
}

type roastClusterPrepReq struct {
	Workdir      string   `json:"workdir,omitempty"`
	CapturedHead string   `json:"capturedHead,omitempty"`
	Label        string   `json:"label"`
	Paths        []string `json:"paths"`
	ExcludePaths []string `json:"excludePaths,omitempty"`
}

type roastJudgeFilePrepOut struct {
	ClusterID     string   `json:"clusterId"`
	Label         string   `json:"label"`
	PathsText     string   `json:"pathsText"`
	InputsText    string   `json:"inputsText"`
	NFR           string   `json:"nfr,omitempty"`
	FileBundle    string   `json:"fileBundle,omitempty"`
	FilesIncluded []string `json:"filesIncluded,omitempty"`
	OmittedFiles  string   `json:"omittedFiles,omitempty"`
	Truncated     bool     `json:"truncated,omitempty"`
}

type specExplorePrepOut struct {
	Wave1Count int      `json:"wave1Count"`
	SpecPath   string   `json:"specPath"`
	Bundle     string   `json:"bundle,omitempty"`
	FilesRead  []string `json:"filesRead,omitempty"`
	Truncated  bool     `json:"truncated,omitempty"`
}

// IMPORTANT: Inline scripts passed in shell.Run argv must NOT contain brace
// tokens matching {ident}, which wf's placeholder binder and LintExec treat as
// workflow template placeholders. All Python bundlers below intentionally avoid
// brace characters altogether (using dict(), set(), list(), and % formatting).

const roastPrebundlePy = `import difflib, fnmatch, json, os, subprocess, sys

LOCKFILES = set([
    "go.sum", "package-lock.json", "pnpm-lock.yaml", "yarn.lock",
    "Cargo.lock", "poetry.lock", "uv.lock", "Gemfile.lock", "composer.lock",
])

def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

records_dir = sys.argv[2].strip() if len(sys.argv) >= 3 else ""
raw_in = sys.stdin.read().strip()
if not raw_in:
    emit(dict())
try:
    req = json.loads(raw_in)
except Exception:
    emit(dict())

mode = req.get("mode") or ""
workdir = (req.get("workdir") or "").strip()
cwd = workdir if workdir else "."
excludes = req.get("reviewExcludes") or []

def clean_rel(p):
    p = p.strip()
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
    for g in excludes:
        if g.endswith("/**"):
            d = g[:-3]
            if p == d or p.startswith(d + "/"):
                return True
        elif fnmatch.fnmatch(p, g):
            return True
    return False

def is_skip_blob(p):
    b = os.path.basename(p)
    if b in LOCKFILES:
        return True
    for suf in (".pb.go", "_gen.go", ".min.js", ".min.css", ".map"):
        if b.endswith(suf):
            return True
    return False

def is_test_file(p):
    b = os.path.basename(p)
    for suf in ("_test.go", "_test.py", "_test.rs", ".test.ts", ".test.tsx", ".test.js", ".test.jsx", ".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx"):
        if b.endswith(suf):
            return True
    if b.startswith("test_") and (b.endswith(".py") or b.endswith(".sh")):
        return True
    parts = p.split("/")
    if "tests" in parts[:-1] or "__tests__" in parts[:-1]:
        return True
    return False

def nl_ba(raw_bytes):
    if b"\x00" in raw_bytes[:8192]:
        return None
    text = raw_bytes.decode("utf-8", errors="replace")
    if not text:
        return ""
    lines = text.splitlines()
    return "".join(["%6d\t%s\n" % (i + 1, line) for i, line in enumerate(lines)])

def cut_lines(s, cap):
    if len(s.encode("utf-8")) <= cap:
        return s, False
    enc = s.encode("utf-8")[:cap]
    idx = enc.rfind(b"\n")
    if idx <= 0:
        return "", True
    return enc[:idx + 1].decode("utf-8", errors="ignore"), True

def git_bytes(args):
    try:
        p = subprocess.run(["git", "-C", cwd] + args, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False)
        if p.returncode != 0:
            return None
        return p.stdout
    except Exception:
        return None

def read_disk_file(p):
    if not p:
        return None, ""
    candidates = [p]
    if workdir and not p.startswith(workdir + "/") and not p.startswith("/"):
        candidates.insert(0, os.path.join(workdir, p))
    for cand in candidates:
        if os.path.isfile(cand) and not os.path.islink(cand):
            try:
                with open(cand, "rb") as f:
                    return f.read(256 * 1024), p
            except Exception:
                return None, ""
    return None, ""

def strip_workdir_prefix(p):
    if workdir and p.startswith(workdir + "/"):
        return p[len(workdir) + 1:]
    return p

if mode == "design":
    sections = []
    included = []
    omitted = []
    truncated = False
    total = 0
    total_cap = 120 * 1024

    def add_design_doc(path_str, item_cap):
        global total, truncated
        if not path_str:
            return
        raw, label = read_disk_file(path_str)
        if raw is None:
            return
        numbered = nl_ba(raw)
        if numbered is None:
            return
        hdr = "=== %s ===\n" % label
        avail = min(item_cap, total_cap - total - len(hdr.encode("utf-8")))
        if avail <= 256:
            truncated = True
            omitted.append("%s (%d B)" % (label, len(raw)))
            return
        body, was_cut = cut_lines(numbered, avail)
        if not body and numbered:
            truncated = True
            omitted.append("%s (%d B)" % (label, len(raw)))
            return
        block = hdr + body
        sections.append(block)
        total += len(block.encode("utf-8"))
        included.append(strip_workdir_prefix(label))
        if was_cut or len(raw) >= 256 * 1024:
            truncated = True
            omitted.append("%s (%d B, truncated)" % (label, len(raw)))

    spec_p = (req.get("specPath") or "").strip()
    dossier_p = (req.get("researchDossierPath") or "").strip()
    if req.get("deltaMode"):
        prev_direct = (req.get("prevSpecPath") or "").strip()
        prev_rec = (req.get("prevSpecRecord") or "").strip()
        prev_cand = ""
        if prev_direct:
            prev_cand = prev_direct
        elif records_dir and prev_rec and "/" not in prev_rec and "\\" not in prev_rec and prev_rec not in (".", "..") and ".." not in prev_rec:
            prev_cand = os.path.join(records_dir, prev_rec)
        prev_raw, _ = read_disk_file(prev_cand) if prev_cand else (None, "")
        curr_raw, curr_label = read_disk_file(spec_p)
        if prev_raw is not None and curr_raw is not None and b"\x00" not in prev_raw[:8192] and b"\x00" not in curr_raw[:8192]:
            label_rel = strip_workdir_prefix(curr_label or spec_p)
            if prev_raw == curr_raw:
                notice = "=== spec diff (previous -> current: %s) ===\n(spec file is byte-identical to previous round; no spec amendments detected)\n" % label_rel
                sections.append(notice)
                total += len(notice.encode("utf-8"))
                included.append(label_rel)
            else:
                prev_lines = prev_raw.decode("utf-8", errors="replace").splitlines(True)
                curr_lines = curr_raw.decode("utf-8", errors="replace").splitlines(True)
                diff_iter = difflib.unified_diff(
                    prev_lines,
                    curr_lines,
                    fromfile="round-prev:" + label_rel,
                    tofile="round-curr:" + label_rel,
                    n=5,
                )
                diff_txt = "".join(list(diff_iter))
                if not diff_txt.endswith("\n"):
                    diff_txt += "\n"
                diff_hdr = "=== spec diff (previous -> current: %s) ===\n" % label_rel
                diff_body, diff_cut = cut_lines(diff_txt, 48 * 1024)
                if diff_body:
                    diff_block = diff_hdr + diff_body
                    sections.append(diff_block)
                    total += len(diff_block.encode("utf-8"))
                    included.append(label_rel)
                if diff_cut or len(prev_raw) >= 256 * 1024 or len(curr_raw) >= 256 * 1024:
                    truncated = True
                    omitted.append("%s (spec diff truncated)" % label_rel)
            curr_text_lines = curr_raw.decode("utf-8", errors="replace").splitlines()
            heading_rows = []
            in_fence = False
            fence_bt = chr(96) * 3
            for idx, ln in enumerate(curr_text_lines):
                stripped = ln.lstrip()
                if stripped.startswith(fence_bt) or stripped.startswith("~~~"):
                    in_fence = not in_fence
                    continue
                if not in_fence and stripped.startswith("#"):
                    heading_rows.append("%6d\t%s\n" % (idx + 1, ln))
            if heading_rows:
                h_hdr = "=== current spec headings (1-based lines: %s) ===\n" % label_rel
                h_avail = min(8 * 1024, total_cap - total - len(h_hdr.encode("utf-8")))
                if h_avail > 128:
                    h_body, h_cut = cut_lines("".join(heading_rows), h_avail)
                    if h_body:
                        h_block = h_hdr + h_body
                        sections.append(h_block)
                        total += len(h_block.encode("utf-8"))
                    if h_cut:
                        truncated = True
            if dossier_p and dossier_p != spec_p:
                add_design_doc(dossier_p, 24 * 1024)
            emit(dict(
                bundle="\n".join(sections).strip(),
                filesIncluded=included,
                omittedFiles="\n".join(omitted),
                truncated=truncated,
                deltaActive=True,
            ))
    add_design_doc(spec_p, 64 * 1024)
    if dossier_p and dossier_p != spec_p:
        add_design_doc(dossier_p, 32 * 1024)
    idea_p = os.path.join(workdir, "docs/idea.md") if workdir else "docs/idea.md"
    if strip_workdir_prefix(spec_p) != "docs/idea.md":
        add_design_doc(idea_p, 16 * 1024)

    emit(dict(
        bundle="\n".join(sections).strip(),
        filesIncluded=included,
        omittedFiles="\n".join(omitted),
        truncated=truncated,
    ))

if mode != "pr":
    emit(dict())

base = (req.get("reviewBase") or "").strip()
head = (req.get("capturedHead") or "").strip()
if not base or not head:
    emit(dict())

t_base = git_bytes(["cat-file", "-t", base])
t_head = git_bytes(["cat-file", "-t", head])
if t_base is None or t_head is None or t_base.strip() != b"commit" or t_head.strip() != b"commit":
    emit(dict())

all_names_raw = git_bytes(["diff", "-z", "--no-renames", "--name-only", "--diff-filter=ACMRD", base + ".." + head])
changed_all = []
if all_names_raw is not None:
    for ln in all_names_raw.decode("utf-8", errors="replace").split("\x00"):
        cp = clean_rel(ln)
        if cp and not is_excluded(cp) and cp not in changed_all:
            changed_all.append(cp)
changed_all.sort()

names_raw = git_bytes(["diff", "-z", "--no-renames", "--name-only", "--diff-filter=ACMR", base + ".." + head])
changed = []
if names_raw is not None:
    for ln in names_raw.decode("utf-8", errors="replace").split("\x00"):
        cp = clean_rel(ln)
        if cp and not is_excluded(cp):
            changed.append(cp)

for pp in (req.get("priorFindingPaths") or []):
    cp = clean_rel(pp)
    if cp and not is_excluded(cp) and cp not in changed:
        changed.append(cp)
changed.sort()

sections = []
included = []
omitted = []
truncated = False
total = 0
total_cap = 120 * 1024

judge_sections = []
judge_files = []
judge_total = 0
judge_cap = 45 * 1024

stat_args = ["diff", "--stat", base + ".." + head]
if changed:
    stat_args += ["--"] + changed
stat_raw = git_bytes(stat_args)
if stat_raw is not None:
    stat_txt = stat_raw.decode("utf-8", errors="replace").strip()
    if not stat_txt:
        stat_txt = "(no non-excluded file changes in %s..%s)" % (base[:12], head[:12])
    stat_body, stat_cut = cut_lines(stat_txt + "\n", 8 * 1024)
    stat_block = "=== git diff --stat (%s..%s) ===\n%s" % (base, head, stat_body)
    sections.append(stat_block)
    total += len(stat_block.encode("utf-8"))
    if stat_cut:
        truncated = True
    judge_sections.append(stat_block)
    judge_total += len(stat_block.encode("utf-8"))

diff_paths = [p for p in changed if not is_skip_blob(p)]
if req.get("deltaMode") and diff_paths:
    diff_raw = git_bytes(["diff", "--unified=3", base + ".." + head, "--"] + diff_paths)
    if diff_raw is not None and diff_raw.strip():
        diff_txt = diff_raw.decode("utf-8", errors="replace")
        diff_body, diff_cut = cut_lines(diff_txt, 24 * 1024)
        if diff_body:
            diff_block = "=== git diff (%s..%s) ===\n%s" % (base, head, diff_body)
            sections.append(diff_block)
            total += len(diff_block.encode("utf-8"))
        if diff_cut:
            truncated = True

spec_p = (req.get("specPath") or "").strip()
if spec_p:
    spec_raw, spec_label = read_disk_file(spec_p)
    if spec_raw is None:
        rel_spec = clean_rel(strip_workdir_prefix(spec_p))
        if rel_spec:
            spec_raw = git_bytes(["show", head + ":" + rel_spec])
            spec_label = spec_p
    if spec_raw is not None:
        spec_num = nl_ba(spec_raw)
        if spec_num is not None:
            hdr = "=== %s ===\n" % spec_label
            spec_body, spec_cut = cut_lines(spec_num, 32 * 1024)
            if spec_body:
                spec_block = hdr + spec_body
                sections.append(spec_block)
                total += len(spec_block.encode("utf-8"))
                included.append(strip_workdir_prefix(spec_label))
                if spec_cut:
                    truncated = True
                    omitted.append("%s (%d B, truncated)" % (strip_workdir_prefix(spec_label), len(spec_raw)))
            j_avail = judge_cap - judge_total - len(hdr.encode("utf-8"))
            if j_avail > 512:
                j_body, _ = cut_lines(spec_num, j_avail)
                if j_body:
                    j_block = hdr + j_body
                    judge_sections.append(j_block)
                    judge_total += len(j_block.encode("utf-8"))
                    judge_files.append(strip_workdir_prefix(spec_label))

def show_at_head(rel_p):
    b = git_bytes(["show", head + ":" + rel_p])
    if b is not None:
        return b
    disk_p = os.path.join(cwd, rel_p)
    if os.path.isfile(disk_p) and not os.path.islink(disk_p):
        try:
            with open(disk_p, "rb") as f:
                return f.read(256 * 1024)
        except Exception:
            return None
    return None

prod_paths = []
test_set = set()
for p in diff_paths:
    if is_test_file(p):
        test_set.add(p)
    else:
        prod_paths.append(p)

checked_go_dirs = set()
for p in prod_paths:
    d = os.path.dirname(p)
    base_name = os.path.basename(p)
    stem, ext = os.path.splitext(base_name)
    sibs = []
    if ext:
        sibs.append(os.path.join(d, stem + "_test" + ext) if d else (stem + "_test" + ext))
        sibs.append(os.path.join(d, "test_" + stem + ext) if d else ("test_" + stem + ext))
        sibs.append(os.path.join(d, stem + ".test" + ext) if d else (stem + ".test" + ext))
        sibs.append(os.path.join(d, stem + ".spec" + ext) if d else (stem + ".spec" + ext))
    for sb in sibs:
        cs = clean_rel(sb)
        if cs and not is_excluded(cs) and show_at_head(cs) is not None:
            test_set.add(cs)
    if ext == ".go" and d not in checked_go_dirs:
        checked_go_dirs.add(d)
        tree_arg = head if not d else (head + ":" + d)
        ls_raw = git_bytes(["ls-tree", "--name-only", tree_arg])
        if ls_raw is not None:
            for entry in ls_raw.decode("utf-8", errors="replace").splitlines():
                entry = entry.strip()
                if entry.endswith("_test.go"):
                    fp = clean_rel(os.path.join(d, entry) if d else entry)
                    if fp and not is_excluded(fp):
                        test_set.add(fp)

test_paths = sorted(list(test_set))

def prepare_entries(paths):
    entries = []
    for p in paths:
        if p in included:
            continue
        raw = show_at_head(p)
        if raw is None:
            continue
        numbered = nl_ba(raw)
        if numbered is None:
            continue
        block = "=== %s ===\n%s" % (p, numbered)
        entries.append((p, len(raw), block, len(block.encode("utf-8"))))
    return entries

prod_entries = prepare_entries(prod_paths)
test_entries = prepare_entries(test_paths)

total_test_bytes = sum([e[3] for e in test_entries])
test_reserve = min(40 * 1024, total_test_bytes)
prod_budget = min(80 * 1024, max(0, total_cap - total - test_reserve))

prod_used = 0
for p, raw_len, block, b_len in prod_entries:
    if prod_used + b_len <= prod_budget and total + b_len <= total_cap:
        sections.append(block)
        prod_used += b_len
        total += b_len
        included.append(p)
    elif prod_used == 0 and prod_budget >= 4096:
        hdr = "=== %s ===\n" % p
        avail = min(prod_budget, total_cap - total) - len(hdr.encode("utf-8"))
        body, _ = cut_lines(block[len(hdr):], max(0, avail))
        if body:
            part = hdr + body
            sections.append(part)
            prod_used += len(part.encode("utf-8"))
            total += len(part.encode("utf-8"))
            included.append(p)
        truncated = True
        omitted.append("%s (%d B, truncated)" % (p, raw_len))
    else:
        truncated = True
        omitted.append("%s (%d B)" % (p, raw_len))

for p, raw_len, block, b_len in test_entries:
    if total + b_len <= total_cap:
        sections.append(block)
        total += b_len
        included.append(p)
    else:
        truncated = True
        omitted.append("%s (%d B)" % (p, raw_len))

emit(dict(
    bundle="\n".join([s.rstrip("\n") for s in sections if s]).strip(),
    filesIncluded=included,
    changedFiles=changed_all,
    omittedFiles="\n".join(omitted),
    truncated=truncated,
    judgeBundle="\n".join([s.rstrip("\n") for s in judge_sections if s]).strip(),
    judgeFiles=judge_files,
))
`

const clusterFileBundlePy = `import json, os, subprocess, sys

def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

raw_in = sys.stdin.read().strip()
if not raw_in:
    emit(dict())
try:
    req = json.loads(raw_in)
except Exception:
    emit(dict())

workdir = (req.get("workdir") or "").strip()
cwd = workdir if workdir else "."
head = (req.get("capturedHead") or "").strip()
req_paths = req.get("paths") or []

def clean_rel(p):
    p = (p or "").strip()
    while p.startswith("./"):
        p = p[2:]
    p = os.path.normpath(p).replace("\\", "/")
    if p in ("", ".") or p.startswith("../") or p.startswith("/"):
        return ""
    return p

def nl_ba(raw_bytes):
    if b"\x00" in raw_bytes[:8192]:
        return None
    text = raw_bytes.decode("utf-8", errors="replace")
    if not text:
        return ""
    return "".join(["%6d\t%s\n" % (i + 1, line) for i, line in enumerate(text.splitlines())])

def cut_lines(s, cap):
    if len(s.encode("utf-8")) <= cap:
        return s, False
    enc = s.encode("utf-8")[:cap]
    idx = enc.rfind(b"\n")
    if idx <= 0:
        return "", True
    return enc[:idx + 1].decode("utf-8", errors="ignore"), True

def git_bytes(args):
    try:
        p = subprocess.run(["git", "-C", cwd] + args, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False)
        if p.returncode != 0:
            return None
        return p.stdout
    except Exception:
        return None

has_head = False
if head:
    t_head = git_bytes(["cat-file", "-t", head])
    has_head = t_head is not None and t_head.strip() == b"commit"

def read_blob(rel_p):
    if has_head:
        b = git_bytes(["show", head + ":" + rel_p])
        if b is not None:
            return b
    disk_p = os.path.join(cwd, rel_p)
    if os.path.isfile(disk_p) and not os.path.islink(disk_p):
        try:
            with open(disk_p, "rb") as f:
                return f.read(256 * 1024)
        except Exception:
            return None
    return None

primary = []
seen = set()
for ep in (req.get("excludePaths") or []):
    cep = clean_rel(ep)
    if cep:
        seen.add(cep)
for p in req_paths:
    cp = clean_rel(p)
    if cp and cp not in seen:
        seen.add(cp)
        primary.append(cp)

sib_tests = []
checked_go_dirs = set()
for p in primary:
    d = os.path.dirname(p)
    base_name = os.path.basename(p)
    stem, ext = os.path.splitext(base_name)
    if ext and not base_name.endswith("_test" + ext):
        for cand in [
            os.path.join(d, stem + "_test" + ext) if d else (stem + "_test" + ext),
            os.path.join(d, "test_" + stem + ext) if d else ("test_" + stem + ext),
            os.path.join(d, stem + ".test" + ext) if d else (stem + ".test" + ext),
            os.path.join(d, stem + ".spec" + ext) if d else (stem + ".spec" + ext),
        ]:
            cs = clean_rel(cand)
            if cs and cs not in seen and read_blob(cs) is not None:
                seen.add(cs)
                sib_tests.append(cs)
    if ext == ".go" and d not in checked_go_dirs:
        checked_go_dirs.add(d)
        entries = []
        if has_head:
            tree_arg = head if not d else (head + ":" + d)
            ls_raw = git_bytes(["ls-tree", "--name-only", tree_arg])
            if ls_raw is not None:
                entries = ls_raw.decode("utf-8", errors="replace").splitlines()
        if not entries:
            disk_dir = os.path.join(cwd, d) if d else cwd
            if os.path.isdir(disk_dir):
                try:
                    entries = sorted(os.listdir(disk_dir))
                except Exception:
                    entries = []
        for entry in sorted(entries):
            entry = entry.strip()
            if entry.endswith("_test.go"):
                fp = clean_rel(os.path.join(d, entry) if d else entry)
                if fp and fp not in seen:
                    seen.add(fp)
                    sib_tests.append(fp)

ordered = primary + sorted(sib_tests)
cap = 64 * 1024
total = 0
sections = []
included = []
omitted = []
truncated = False

for p in ordered:
    raw = read_blob(p)
    if raw is None:
        continue
    numbered = nl_ba(raw)
    if numbered is None:
        continue
    hdr = "=== %s ===\n" % p
    block = hdr + numbered
    b_len = len(block.encode("utf-8"))
    if total + b_len <= cap:
        sections.append(block.rstrip("\n"))
        total += b_len
        included.append(p)
    elif p in primary and cap - total - len(hdr.encode("utf-8")) >= 2048:
        avail = cap - total - len(hdr.encode("utf-8"))
        body, _ = cut_lines(numbered, avail)
        if body:
            part = (hdr + body).rstrip("\n")
            sections.append(part)
            total += len(part.encode("utf-8"))
            included.append(p)
        truncated = True
        omitted.append("%s (%d B, truncated)" % (p, len(raw)))
    else:
        truncated = True
        omitted.append("%s (%d B)" % (p, len(raw)))

emit(dict(
    fileBundle="\n".join(sections).strip(),
    filesIncluded=included,
    omittedFiles="\n".join(omitted),
    truncated=truncated,
))
`

const specExploreBundlePy = `import fnmatch, json, os, subprocess, sys

EXCLUDES = ["docs/superpowers/runs/**", ".superpowers/**", "evidence/**", "vendor/**", "third_party/**"]

def emit(d):
    sys.stdout.write(json.dumps(d))
    sys.exit(0)

lines = sys.stdin.read().splitlines()
if len(lines) < 2:
    emit(dict())
wt = lines[0].strip()
spec_rel = lines[1].strip()
if not wt or not os.path.isdir(wt):
    emit(dict())

while spec_rel.startswith("./"):
    spec_rel = spec_rel[2:]

def is_excluded(p):
    for g in EXCLUDES:
        if g.endswith("/**"):
            d = g[:-3]
            if p == d or p.startswith(d + "/"):
                return True
        elif fnmatch.fnmatch(p, g):
            return True
    return False

def cut_lines(s, cap):
    if len(s.encode("utf-8")) <= cap:
        return s, False
    enc = s.encode("utf-8")[:cap]
    idx = enc.rfind(b"\n")
    if idx <= 0:
        return "", True
    return enc[:idx + 1].decode("utf-8", errors="ignore"), True

sections = []
files_read = []
truncated = False

spec_disk = spec_rel if spec_rel.startswith(wt + "/") else os.path.join(wt, spec_rel)
if spec_rel and os.path.isfile(spec_disk) and not os.path.islink(spec_disk):
    try:
        with open(spec_disk, "rb") as f:
            raw = f.read(128 * 1024)
        if b"\x00" not in raw[:8192]:
            txt = raw.decode("utf-8", errors="replace")
            numbered = "".join(["%6d\t%s\n" % (i + 1, ln) for i, ln in enumerate(txt.splitlines())])
            body, was_cut = cut_lines(numbered, 48 * 1024)
            if body:
                sections.append(("=== %s ===\n%s" % (spec_disk, body)).rstrip("\n"))
                files_read.append(spec_rel)
            if was_cut or len(raw) >= 128 * 1024:
                truncated = True
    except Exception:
        pass

dossier_rel = os.path.join(os.path.dirname(spec_rel), "research-dossier.md") if spec_rel else ""
dossier_disk = os.path.join(wt, dossier_rel) if dossier_rel else ""
if dossier_rel and os.path.isfile(dossier_disk) and not os.path.islink(dossier_disk):
    try:
        with open(dossier_disk, "rb") as f:
            raw = f.read(64 * 1024)
        if b"\x00" not in raw[:8192]:
            txt = raw.decode("utf-8", errors="replace")
            numbered = "".join(["%6d\t%s\n" % (i + 1, ln) for i, ln in enumerate(txt.splitlines())])
            body, was_cut = cut_lines(numbered, 16 * 1024)
            if body:
                sections.append(("=== %s ===\n%s" % (dossier_disk, body)).rstrip("\n"))
                files_read.append(dossier_rel)
            if was_cut or len(raw) >= 64 * 1024:
                truncated = True
    except Exception:
        pass

try:
    p = subprocess.run(["git", "-C", wt, "ls-files"], stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False)
    if p.returncode == 0:
        ls_lines = []
        for ln in p.stdout.decode("utf-8", errors="replace").splitlines():
            ln = ln.strip()
            if ln and not is_excluded(ln):
                ls_lines.append(ln)
        if ls_lines:
            ls_txt = "\n".join(ls_lines) + "\n"
            body, was_cut = cut_lines(ls_txt, 16 * 1024)
            if body:
                sections.append(("=== repository files (git ls-files) ===\n%s" % body).rstrip("\n"))
            if was_cut:
                truncated = True
except Exception:
    pass

if not sections:
    emit(dict())

emit(dict(
    bundle="\n".join(sections).strip(),
    filesRead=files_read,
    truncated=truncated,
))
`

func observeRoastPrebundle() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", roastPrebundlePy, "roast-prebundle", wf.PathTemplate("{records}")).
			WithStdin("{bundleReqJson}").
			In("."),
	)
}

func observeClusterFileBundle() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", clusterFileBundlePy, "bundle-judge-cluster").
			WithStdin("{prepReqJson}").
			In("."),
	)
}

func observeSpecExploreBundle() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", specExploreBundlePy, "spec-explore-bundle").
			WithStdin("{integrationWorktree}\n{specPath}").
			In("."),
	)
}

func buildRoastPrebundleReqJSON(req roastPrebundleReq) string {
	b, err := json.Marshal(req)
	if err != nil {
		return ""
	}
	return string(b)
}

func buildClusterPrepReqJSON(req roastClusterPrepReq) string {
	b, err := json.Marshal(req)
	if err != nil {
		return ""
	}
	return string(b)
}

func decodeRoastPrebundle(res shell.Result, err error) roastPrebundleRaw {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return roastPrebundleRaw{}
	}
	var out roastPrebundleRaw
	if json.Unmarshal([]byte(res.Stdout), &out) != nil {
		return roastPrebundleRaw{}
	}
	return out
}

func decodeClusterFileBundle(in RoastJudgeClusterInput, res shell.Result, err error) roastJudgeFilePrepOut {
	jb := strings.TrimSpace(in.JudgeBundle)
	out := roastJudgeFilePrepOut{
		ClusterID:  in.ClusterID,
		Label:      in.Label,
		PathsText:  strings.Join(in.Paths, "\n"),
		InputsText: in.InputsText,
		NFR:        in.NFR,
		FileBundle: jb,
	}
	seenFiles := map[string]bool{}
	for _, f := range in.JudgeFiles {
		if f != "" && !seenFiles[f] {
			seenFiles[f] = true
			out.FilesIncluded = append(out.FilesIncluded, f)
		}
	}
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return out
	}
	var parsed struct {
		FileBundle    string   `json:"fileBundle"`
		FilesIncluded []string `json:"filesIncluded"`
		OmittedFiles  string   `json:"omittedFiles"`
		Truncated     bool     `json:"truncated"`
	}
	if json.Unmarshal([]byte(res.Stdout), &parsed) != nil {
		return out
	}
	fb := strings.TrimSpace(parsed.FileBundle)
	switch {
	case jb != "" && fb != "":
		out.FileBundle = jb + "\n" + fb
	case fb != "":
		out.FileBundle = fb
	}
	for _, f := range parsed.FilesIncluded {
		if f != "" && !seenFiles[f] {
			seenFiles[f] = true
			out.FilesIncluded = append(out.FilesIncluded, f)
		}
	}
	out.OmittedFiles = parsed.OmittedFiles
	out.Truncated = parsed.Truncated
	return out
}

func decodeSpecExploreBundle(wave1Count int, specPath string, res shell.Result, err error) specExplorePrepOut {
	out := specExplorePrepOut{
		Wave1Count: wave1Count,
		SpecPath:   specPath,
	}
	if wave1Count < 2 || err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return out
	}
	var parsed struct {
		Bundle    string   `json:"bundle"`
		FilesRead []string `json:"filesRead"`
		Truncated bool     `json:"truncated"`
	}
	if json.Unmarshal([]byte(res.Stdout), &parsed) != nil {
		return out
	}
	out.Bundle = parsed.Bundle
	out.FilesRead = parsed.FilesRead
	out.Truncated = parsed.Truncated
	return out
}
