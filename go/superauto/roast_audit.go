package superauto

import (
	"encoding/json"
	"fmt"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const (
	deterministicAuditCapBytes      = 8 * 1024
	deterministicAuditJudgeCapBytes = 2 * 1024
)

type detAuditToolResult struct {
	Tool   string `json:"tool"`
	Status string `json:"status"` // "pass", "fail", "timeout", "skipped"
	Output string `json:"output,omitempty"`
}

type detAuditDepItem struct {
	Manifest string `json:"manifest"`
	Spec     string `json:"spec"`
	Warning  string `json:"warning,omitempty"`
}

type detAuditUnwiredItem struct {
	File   string `json:"file"`
	Symbol string `json:"symbol"`
}

type deterministicAuditRaw struct {
	Checks         []detAuditToolResult  `json:"checks,omitempty"`
	Race           *detAuditToolResult   `json:"race,omitempty"`
	Races          []detAuditToolResult  `json:"races,omitempty"`
	AddedDeps      []detAuditDepItem     `json:"addedDeps,omitempty"`
	UnwiredExports []detAuditUnwiredItem `json:"unwiredExports,omitempty"`
}

// IMPORTANT: deterministicAuditPy is passed inline to shell.Run and must
// contain ZERO '{' or '}' characters so wf's placeholder binder and LintExec
// never treat script text as workflow placeholders.
const deterministicAuditPy = `import fnmatch, json, os, re, shutil, signal, subprocess, sys

try:
    import tomllib
except Exception:
    tomllib = None

TEST_SUFFIXES = (
    "_test.go", "_test.py", "_test.rs",
    ".test.ts", ".test.tsx", ".test.js", ".test.jsx",
    ".spec.ts", ".spec.tsx", ".spec.js", ".spec.jsx",
    "_spec.rb", "Test.java", "Test.kt", "Tests.cs",
)
TEST_DIRS = set(["tests", "__tests__", "spec", "test"])
ENTRY_BASENAMES = set([
    "main.go", "main.rs", "lib.rs", "__init__.py",
    "index.ts", "index.tsx", "index.js", "index.jsx",
])

PY_SYNTAX_CHECK_CODE = """import sys
bad = 0
for p in sys.argv[1:]:
    try:
        with open(p, "rb") as f:
            src = f.read()
        compile(src, p, "exec")
    except Exception as ex:
        sys.stdout.write("%s: %s\\n" % (p, ex))
        bad = 1
sys.exit(bad)
"""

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

if (req.get("mode") or "") != "pr":
    emit(dict())

workdir = (req.get("workdir") or "").strip()
cwd = workdir if workdir else "."
if not os.path.isdir(cwd):
    emit(dict())

base = (req.get("reviewBase") or "").strip()
head = (req.get("capturedHead") or "").strip()
if not base or not head:
    emit(dict())

excludes = req.get("reviewExcludes") or []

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
    for g in excludes:
        if g.endswith("/**"):
            d = g[:-3]
            if p == d or p.startswith(d + "/"):
                return True
        elif fnmatch.fnmatch(p, g):
            return True
    return False

def is_test_file(p):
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

def git_bytes(args):
    try:
        p = subprocess.run(["git", "-C", cwd] + args, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, check=False)
        if p.returncode != 0:
            return None
        return p.stdout
    except Exception:
        return None

def cap_text(s, limit):
    s = (s or "").strip()
    if len(s) <= limit:
        return s
    return s[:limit] + "\n... (truncated)"

t_base = git_bytes(["cat-file", "-t", base])
t_head = git_bytes(["cat-file", "-t", head])
if t_base is None or t_head is None or t_base.strip() != b"commit" or t_head.strip() != b"commit":
    emit(dict())

ns_raw = git_bytes(["diff", "-z", "--no-renames", "--name-status", "--diff-filter=ACMRD", base + ".." + head])
if ns_raw is None:
    emit(dict())

added_files = []
modified_files = []
all_changed = []
tokens = ns_raw.decode("utf-8", errors="replace").split("\x00")
idx = 0
while idx + 1 < len(tokens):
    st_tok = tokens[idx].strip()
    idx += 1
    if not st_tok:
        continue
    if st_tok.startswith("R") or st_tok.startswith("C"):
        if idx + 1 >= len(tokens):
            break
        old_p = clean_rel(tokens[idx])
        new_p = clean_rel(tokens[idx + 1])
        idx += 2
        if old_p and not is_excluded(old_p) and old_p not in all_changed:
            all_changed.append(old_p)
        p = new_p
    else:
        p = clean_rel(tokens[idx])
        idx += 1
    if not p or is_excluded(p):
        continue
    if p not in all_changed:
        all_changed.append(p)
    if st_tok == "D":
        continue
    if p not in modified_files:
        modified_files.append(p)
    if st_tok == "A" and p not in added_files:
        added_files.append(p)

if not all_changed:
    emit(dict())

wt_head_raw = git_bytes(["rev-parse", "HEAD"])
wt_status_raw = git_bytes(["status", "--porcelain"])
wt_clean = (wt_status_raw is not None) and (wt_status_raw.strip() == b"")
wt_at_head = (
    wt_head_raw is not None
    and wt_head_raw.decode("utf-8", errors="replace").strip() == head
    and wt_clean
)

def run_bounded(argv, run_dir, timeout_sec, out_cap):
    env = dict(os.environ)
    env["PYTHONDONTWRITEBYTECODE"] = "1"
    proc = None
    try:
        proc = subprocess.Popen(
            argv,
            cwd=run_dir,
            env=env,
            stdout=subprocess.PIPE,
            stderr=subprocess.STDOUT,
            start_new_session=True,
        )
        out_b, _ = proc.communicate(timeout=timeout_sec)
        out = (out_b or b"").decode("utf-8", errors="replace")
        st = "pass" if proc.returncode == 0 else "fail"
        return st, cap_text(out, out_cap)
    except subprocess.TimeoutExpired as e:
        if proc is not None:
            try:
                os.killpg(proc.pid, signal.SIGKILL)
            except Exception:
                pass
            try:
                rem_b, _ = proc.communicate(timeout=2)
            except Exception:
                rem_b = b""
        else:
            rem_b = b""
        raw_b = (e.stdout or b"") + (rem_b or b"")
        raw_out = raw_b.decode("utf-8", errors="replace") if raw_b else ""
        return "timeout", cap_text(raw_out, out_cap)
    except Exception as e:
        return "skipped", cap_text(str(e), 256)

checks = []
races = []

# Group changed Go packages by nearest go.mod directory.
go_mod_groups = dict()
go_files = [p for p in modified_files if p.endswith(".go")]
if wt_at_head and go_files and shutil.which("go"):
    for p in go_files:
        cur = os.path.dirname(p)
        found_mod = None
        while True:
            cand = os.path.join(cwd, cur, "go.mod") if cur else os.path.join(cwd, "go.mod")
            if os.path.isfile(cand):
                found_mod = cur
                break
            if not cur:
                break
            parent = os.path.dirname(cur)
            if parent == cur:
                break
            cur = parent
        if found_mod is not None:
            pkg_dir = os.path.dirname(p)
            if found_mod:
                rel_pkg = pkg_dir[len(found_mod):].lstrip("/")
            else:
                rel_pkg = pkg_dir
            pkg_arg = "./" + rel_pkg if rel_pkg else "."
            disk_pkg = os.path.join(cwd, pkg_dir) if pkg_dir else cwd
            if os.path.isdir(disk_pkg):
                lst = go_mod_groups.setdefault(found_mod, [])
                if pkg_arg not in lst:
                    lst.append(pkg_arg)

    for mod_dir in sorted(go_mod_groups.keys()):
        pkgs = sorted(go_mod_groups[mod_dir])[:20]
        run_dir = os.path.join(cwd, mod_dir) if mod_dir else cwd
        label = "go vet" if not mod_dir else ("go vet (%s)" % mod_dir)
        st, out = run_bounded(["go", "vet"] + pkgs, run_dir, 20, 2048)
        checks.append(dict(tool=label, status=st, output=out if st != "pass" else ""))

    # Diff-scoped Go race detector across all changed Go modules.
    for mod_dir in sorted(go_mod_groups.keys()):
        pkgs = sorted(go_mod_groups[mod_dir])[:12]
        run_dir = os.path.join(cwd, mod_dir) if mod_dir else cwd
        label = "go test -race" if not mod_dir else ("go test -race (%s)" % mod_dir)
        st, out = run_bounded(["go", "test", "-race", "-count=1", "-timeout=20s"] + pkgs, run_dir, 30, 3072)
        low = out.lower()
        has_data_race = ("warning: data race" in low)
        is_go_timeout = (not has_data_race) and (
            st == "timeout"
            or "panic: test timed out after" in low
            or "\t[test timed out]" in low
        )
        if st == "fail" and not has_data_race and (
            "requires cgo" in low
            or "cgo: c compiler" in low
            or "race detector not supported" in low
            or "-race is not supported" in low
            or ("gcc" in low and "not found" in low)
        ):
            races.append(dict(tool=label, status="skipped", output=""))
        elif is_go_timeout:
            info_out = out if out else "timed out within 20s race budget (informational)"
            races.append(dict(tool=label, status="timeout", output=info_out))
        else:
            races.append(dict(tool=label, status=st, output=out if st != "pass" else ""))

if wt_at_head:
    ts_files = [p for p in modified_files if p.endswith(".ts") or p.endswith(".tsx")]
    if ts_files and os.path.isfile(os.path.join(cwd, "tsconfig.json")):
        local_tsc = os.path.join(cwd, "node_modules", ".bin", "tsc")
        tsc_bin = local_tsc if os.access(local_tsc, os.X_OK) else shutil.which("tsc")
        if tsc_bin:
            st, out = run_bounded([tsc_bin, "--noEmit", "--pretty", "false"], cwd, 25, 2048)
            checks.append(dict(tool="tsc --noEmit", status=st, output=out if st != "pass" else ""))

    py_files = [p for p in modified_files if p.endswith(".py") and os.path.isfile(os.path.join(cwd, p))]
    if py_files:
        st, out = run_bounded([sys.executable, "-B", "-c", PY_SYNTAX_CHECK_CODE] + py_files[:60], cwd, 10, 2048)
        checks.append(dict(tool="python3 -m py_compile", status=st, output=out if st != "pass" else ""))

    rs_files = [p for p in modified_files if p.endswith(".rs")]
    if rs_files and os.path.isfile(os.path.join(cwd, "Cargo.toml")) and shutil.which("cargo"):
        st, out = run_bounded(["cargo", "check", "--message-format=short", "--quiet"], cwd, 30, 2048)
        checks.append(dict(tool="cargo check", status=st, output=out if st != "pass" else ""))

# Check 3: New-dependency manifest diff with section context.
added_deps = []
pseudo_re = re.compile(r"-(?:0\.)?\d\d\d\d\d\d\d\d\d\d\d\d\d\d-[0-9a-f]+$")
cargo_kv_re = re.compile(r"^([A-Za-z0-9_-]+)\s*=\s*(.+)$")
req_name_re = re.compile(r"^([A-Za-z0-9_.\[\]-]+)\s*(.*)$")

def is_manifest(p):
    b = os.path.basename(p)
    if b in ("go.mod", "package.json", "Cargo.toml", "pyproject.toml"):
        return True
    if b.startswith("requirements") and b.endswith(".txt"):
        return True
    return False

def git_text_at(rev, rel_p):
    b = git_bytes(["show", rev + ":" + rel_p])
    if b is None:
        return None
    return b.decode("utf-8", errors="replace")

def pkg_json_warn(v):
    if v in ("*", "latest") or v.startswith(("git+", "github:", "http://", "https://", "file:", "link:")):
        return "unpinned/floating (%s)" % v
    if v.startswith(("^", "~", ">")):
        return "range-pinned (%s)" % v
    return ""

def extract_package_json_deps(txt):
    res = dict()
    if not txt:
        return res
    try:
        obj = json.loads(txt)
    except Exception:
        return None
    if not isinstance(obj, dict):
        return res
    for sec in ("dependencies", "devDependencies", "peerDependencies", "optionalDependencies"):
        sub = obj.get(sec)
        if isinstance(sub, dict):
            for k, v in sub.items():
                if isinstance(k, str) and isinstance(v, str):
                    res[(sec, k)] = v.strip()
    return res

def extract_cargo_deps_lines(txt):
    res = dict()
    if not txt:
        return res
    cur_sec = ""
    sub_key = None
    for raw_ln in txt.splitlines():
        s = raw_ln.split("#", 1)[0].strip()
        if not s:
            continue
        if s.startswith("[") and s.endswith("]") and not s.startswith("[["):
            hdr = s[1:-1].strip()
            parts = [x.strip() for x in hdr.split(".")]
            if hdr in ("dependencies", "dev-dependencies", "build-dependencies", "workspace.dependencies") or (
                len(parts) >= 2 and parts[0] == "target" and parts[-1] in ("dependencies", "dev-dependencies", "build-dependencies")
            ):
                cur_sec = hdr
                sub_key = None
            elif len(parts) == 2 and parts[0] in ("dependencies", "dev-dependencies", "build-dependencies"):
                cur_sec = parts[0]
                sub_key = (parts[0], parts[1])
                res.setdefault(sub_key, "")
            elif len(parts) == 3 and parts[0] == "workspace" and parts[1] == "dependencies":
                cur_sec = "workspace.dependencies"
                sub_key = ("workspace.dependencies", parts[2])
                res.setdefault(sub_key, "")
            else:
                cur_sec = ""
                sub_key = None
            continue
        m = cargo_kv_re.match(s)
        if not m:
            continue
        k, v = m.group(1), m.group(2).strip()
        if sub_key is not None:
            prev = res.get(sub_key) or ""
            part_s = "%s=%s" % (k, v)
            res[sub_key] = (prev + ", " + part_s).strip(", ")
        elif cur_sec:
            res[(cur_sec, k)] = v
    return res

def extract_cargo_deps(txt):
    if not txt:
        return dict()
    if tomllib is not None:
        try:
            obj = tomllib.loads(txt)
            res = dict()
            def collect_tbl(sec_name, tbl):
                if not isinstance(tbl, dict):
                    return
                for k, v in tbl.items():
                    if isinstance(v, str):
                        res[(sec_name, k)] = '"%s"' % v
                    elif isinstance(v, dict):
                        res[(sec_name, k)] = json.dumps(v, sort_keys=True)
                    else:
                        res[(sec_name, k)] = str(v)
            for top_s in ("dependencies", "dev-dependencies", "build-dependencies"):
                collect_tbl(top_s, obj.get(top_s))
            ws_obj = obj.get("workspace")
            if isinstance(ws_obj, dict):
                collect_tbl("workspace.dependencies", ws_obj.get("dependencies"))
            tgt_obj = obj.get("target")
            if isinstance(tgt_obj, dict):
                for tname, tcfg in tgt_obj.items():
                    if isinstance(tcfg, dict):
                        for sub_s in ("dependencies", "dev-dependencies", "build-dependencies"):
                            collect_tbl("target.%s.%s" % (tname, sub_s), tcfg.get(sub_s))
            return res
        except Exception:
            pass
    return extract_cargo_deps_lines(txt)

def cargo_dep_warn(v_str):
    low_v = v_str.lower()
    if '"*"' in v_str or '"version": "*"' in low_v or "version=*" in low_v or '"git":' in low_v or "git =" in low_v or "git=" in low_v:
        return "unpinned/git spec"
    return ""

def extract_pyproject_deps(txt):
    res = []
    if not txt:
        return res
    if tomllib is not None:
        try:
            obj = tomllib.loads(txt)
            proj = obj.get("project")
            if isinstance(proj, dict):
                for item in (proj.get("dependencies") or []):
                    if isinstance(item, str) and item.strip():
                        res.append(item.strip())
                opt = proj.get("optional-dependencies")
                if isinstance(opt, dict):
                    for grp_items in opt.values():
                        if isinstance(grp_items, list):
                            for item in grp_items:
                                if isinstance(item, str) and item.strip():
                                    res.append(item.strip())
            dgroups = obj.get("dependency-groups")
            if isinstance(dgroups, dict):
                for grp_items in dgroups.values():
                    if isinstance(grp_items, list):
                        for item in grp_items:
                            if isinstance(item, str) and item.strip():
                                res.append(item.strip())
            poetry = (obj.get("tool") or dict()).get("poetry")
            if isinstance(poetry, dict):
                for sec_n in ("dependencies", "dev-dependencies"):
                    ptbl = poetry.get(sec_n)
                    if isinstance(ptbl, dict):
                        for k, v in ptbl.items():
                            if k != "python":
                                res.append("%s %s" % (k, v))
            return res
        except Exception:
            pass
    return None

for mp in all_changed:
    if not is_manifest(mp) or len(added_deps) >= 40:
        continue
    bname = os.path.basename(mp)
    if bname == "package.json":
        head_deps = extract_package_json_deps(git_text_at(head, mp))
        base_deps = extract_package_json_deps(git_text_at(base, mp))
        if head_deps is not None:
            if base_deps is None:
                base_deps = dict()
            for key_t in sorted(head_deps.keys()):
                if len(added_deps) >= 40:
                    break
                val = head_deps[key_t]
                if base_deps.get(key_t) == val:
                    continue
                pkg_k = key_t[1]
                added_deps.append(dict(manifest=mp, spec="%s@%s" % (pkg_k, val), warning=pkg_json_warn(val)))
        continue

    if bname == "Cargo.toml":
        head_c = extract_cargo_deps(git_text_at(head, mp))
        base_c = extract_cargo_deps(git_text_at(base, mp))
        for key_t in sorted(head_c.keys()):
            if len(added_deps) >= 40:
                break
            val = head_c[key_t]
            if base_c.get(key_t) == val:
                continue
            crate_k = key_t[1]
            added_deps.append(dict(manifest=mp, spec="%s = %s" % (crate_k, val[:80]), warning=cargo_dep_warn(val)))
        continue

    if bname == "pyproject.toml":
        head_p = extract_pyproject_deps(git_text_at(head, mp))
        base_p = extract_pyproject_deps(git_text_at(base, mp))
        if head_p is not None:
            base_set = set(base_p or [])
            for spec_s in head_p:
                if len(added_deps) >= 40:
                    break
                if spec_s in base_set:
                    continue
                warn = "" if "==" in spec_s else "range/unpinned"
                added_deps.append(dict(manifest=mp, spec=spec_s[:80], warning=warn))
            continue

    diff_raw = git_bytes(["diff", "--unified=0", base + ".." + head, "--", mp])
    if diff_raw is None:
        continue
    for raw_ln in diff_raw.decode("utf-8", errors="replace").splitlines():
        if len(added_deps) >= 40:
            break
        if not raw_ln.startswith("+") or raw_ln.startswith("+++"):
            continue
        body = raw_ln[1:].strip()
        if not body or body.startswith("#") or body.startswith("//"):
            continue
        if bname == "go.mod":
            clean_body = body.split("//")[0].strip()
            if not clean_body or clean_body in ("(", ")") or clean_body.startswith(("module ", "go ", "toolchain ", "retract ")):
                continue
            if clean_body.startswith("replace "):
                added_deps.append(dict(manifest=mp, spec=clean_body, warning="new replace directive"))
                continue
            if clean_body.startswith("require "):
                clean_body = clean_body[len("require "):].strip()
                if clean_body.startswith("("):
                    continue
            toks = clean_body.split()
            if len(toks) >= 2 and "/" in toks[0]:
                ver = toks[1]
                warn = "pseudo-version" if pseudo_re.search(ver) else ""
                added_deps.append(dict(manifest=mp, spec="%s %s" % (toks[0], ver), warning=warn))
        elif bname.startswith("requirements") and bname.endswith(".txt"):
            if body.startswith("-"):
                continue
            m = req_name_re.match(body.split(";")[0].strip())
            if m:
                pkg_n, ver_s = m.group(1), m.group(2).strip()
                warn = "" if ver_s.startswith("==") else "unpinned (missing ==)"
                added_deps.append(dict(manifest=mp, spec=body[:80], warning=warn))

# Check 4: Basic dead / unwired export check on newly added non-test production files.
unwired = []
go_export_re = re.compile(r'^(?:func|type)\s+([A-Z][A-Za-z0-9_]*)\b')
ts_export_re = re.compile(r'^\s*export\s+(?:async\s+)?(?:function|class|const|type|interface)\s+([A-Za-z_][A-Za-z0-9_]*)\b')
py_export_re = re.compile(r'^(?:def|class)\s+([A-Za-z][A-Za-z0-9_]*)\b')
rs_export_re = re.compile(r'^\s*pub\s+(?:async\s+)?(?:fn|struct|enum|trait)\s+([A-Za-z_][A-Za-z0-9_]*)\b')

probed_symbols = 0
for ap in added_files:
    if len(unwired) >= 20 or probed_symbols >= 30:
        break
    if is_test_file(ap):
        continue
    bname = os.path.basename(ap)
    if bname in ENTRY_BASENAMES or ap.startswith("cmd/") or "/cmd/" in ap:
        continue
    ext = os.path.splitext(bname)[1]
    if ext not in (".go", ".ts", ".tsx", ".js", ".jsx", ".py", ".rs"):
        continue
    blob = git_bytes(["show", head + ":" + ap])
    if blob is None or b"\x00" in blob[:4096]:
        continue
    syms = []
    for ln in blob.decode("utf-8", errors="replace").splitlines():
        m = None
        if ext == ".go":
            m = go_export_re.match(ln)
        elif ext in (".ts", ".tsx", ".js", ".jsx"):
            m = ts_export_re.match(ln)
        elif ext == ".py":
            m = py_export_re.match(ln)
        elif ext == ".rs":
            m = rs_export_re.match(ln)
        if m:
            sym = m.group(1)
            if len(sym) >= 4 and not sym.startswith("Test") and not sym.startswith("test_") and sym not in syms:
                syms.append(sym)
    for sym in syms:
        if len(unwired) >= 20 or probed_symbols >= 30:
            break
        probed_symbols += 1
        grep_raw = git_bytes(["grep", "-l", "-F", "-w", sym, head])
        ext_refs = 0
        if grep_raw is not None:
            for gl in grep_raw.decode("utf-8", errors="replace").splitlines():
                ref_p = gl
                prefix = head + ":"
                if ref_p.startswith(prefix):
                    ref_p = ref_p[len(prefix):]
                ref_p = clean_rel(ref_p)
                if not ref_p or ref_p == ap or is_excluded(ref_p) or is_test_file(ref_p):
                    continue
                ext_refs += 1
        if ext_refs == 0:
            unwired.append(dict(file=ap, symbol=sym))

out_payload = dict()
if checks:
    out_payload["checks"] = checks
if races:
    out_payload["races"] = races
if added_deps:
    out_payload["addedDeps"] = added_deps
if unwired:
    out_payload["unwiredExports"] = unwired
emit(out_payload)
`

func observeDeterministicAudit() wf.Observation[shell.Result] {
	return shell.Observe(
		shell.Run("python3", "-c", deterministicAuditPy, "roast-det-audit").
			WithStdin("{bundleReqJson}").
			In("."),
	)
}

func decodeDeterministicAudit(res shell.Result, err error) deterministicAuditRaw {
	if err != nil || res.Exit != 0 || strings.TrimSpace(res.Stdout) == "" {
		return deterministicAuditRaw{}
	}
	var out deterministicAuditRaw
	if json.Unmarshal([]byte(res.Stdout), &out) != nil {
		return deterministicAuditRaw{}
	}
	return out
}

// formatDeterministicAudit renders the 0-token static audit block for PREBUNDLE
// (capped at 8 KiB) and a short judge excerpt (capped at 2 KiB, non-empty only
// when a static check failed or go test -race detected a real failure; race
// timeouts remain informational in PREBUNDLE and never enter JudgeBundle).
func formatDeterministicAudit(raw deterministicAuditRaw) (fullBlock, judgeExcerpt string) {
	races := raw.Races
	if len(races) == 0 && raw.Race != nil {
		races = []detAuditToolResult{*raw.Race}
	}
	hasRace := false
	for _, r := range races {
		if r.Status != "" && r.Status != "skipped" {
			hasRace = true
			break
		}
	}
	hasContent := len(raw.Checks) > 0 ||
		hasRace ||
		len(raw.AddedDeps) > 0 ||
		len(raw.UnwiredExports) > 0
	if !hasContent {
		return "", ""
	}

	var b strings.Builder
	var jb strings.Builder
	b.WriteString("=== Deterministic Static Audit (0-token) ===\n")

	for _, ch := range raw.Checks {
		if ch.Status == "skipped" {
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", ch.Tool, strings.ToUpper(ch.Status))
		if ch.Status != "pass" && strings.TrimSpace(ch.Output) != "" {
			for _, ln := range strings.Split(strings.TrimSpace(ch.Output), "\n") {
				fmt.Fprintf(&b, "    %s\n", ln)
			}
			if jb.Len() == 0 {
				jb.WriteString("=== Deterministic Static Audit Failures ===\n")
			}
			fmt.Fprintf(&jb, "- %s: %s\n%s\n", ch.Tool, strings.ToUpper(ch.Status), strings.TrimSpace(ch.Output))
		}
	}

	for _, rc := range races {
		if rc.Status == "" || rc.Status == "skipped" {
			continue
		}
		if rc.Status == "timeout" {
			fmt.Fprintf(&b, "- %s: TIMEOUT (informational/inconclusive)\n", rc.Tool)
			if strings.TrimSpace(rc.Output) != "" {
				for _, ln := range strings.Split(strings.TrimSpace(rc.Output), "\n") {
					fmt.Fprintf(&b, "    %s\n", ln)
				}
			}
			continue
		}
		fmt.Fprintf(&b, "- %s: %s\n", rc.Tool, strings.ToUpper(rc.Status))
		if rc.Status != "pass" && strings.TrimSpace(rc.Output) != "" {
			for _, ln := range strings.Split(strings.TrimSpace(rc.Output), "\n") {
				fmt.Fprintf(&b, "    %s\n", ln)
			}
			if jb.Len() == 0 {
				jb.WriteString("=== Deterministic Static Audit Failures ===\n")
			}
			fmt.Fprintf(&jb, "- %s: %s\n%s\n", rc.Tool, strings.ToUpper(rc.Status), strings.TrimSpace(rc.Output))
		}
	}

	if len(raw.AddedDeps) > 0 {
		b.WriteString("- Added dependency entries:\n")
		for _, dep := range raw.AddedDeps {
			if dep.Warning != "" {
				fmt.Fprintf(&b, "    * %s: %s [%s]\n", dep.Manifest, dep.Spec, dep.Warning)
			} else {
				fmt.Fprintf(&b, "    * %s: %s\n", dep.Manifest, dep.Spec)
			}
		}
	}

	if len(raw.UnwiredExports) > 0 {
		b.WriteString("- Advisory: newly added exported symbols with 0 external production references (verify wiring):\n")
		for _, uw := range raw.UnwiredExports {
			fmt.Fprintf(&b, "    * %s: %s\n", uw.File, uw.Symbol)
		}
	}

	full := strings.TrimSpace(b.String())
	if full == "=== Deterministic Static Audit (0-token) ===" {
		return "", ""
	}
	if len(full) > deterministicAuditCapBytes {
		full = full[:deterministicAuditCapBytes] + "\n... (truncated)"
	}
	jText := strings.TrimSpace(jb.String())
	if len(jText) > deterministicAuditJudgeCapBytes {
		jText = jText[:deterministicAuditJudgeCapBytes] + "\n... (truncated)"
	}
	return full, jText
}
