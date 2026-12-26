package superauto

import (
	"context"
	"encoding/json"
	"os/exec"
)

// SuiteRepository is an observation of committed product inputs. Clean excludes
// only the declared run directory in the client, and nothing in the engine.
// A dirty tree also names what made it dirty: Dirty holds the first
// suiteDirtyCap paths git status lists, one per line, quoted ASCII, within
// 4096 bytes, and DirtyCount all of them. Both are empty on a clean tree, so a clean identity reads as before.
type SuiteRepository struct {
	Root       string `json:"root" maxlen:"2000" description:"The repository's top-level directory."`
	Revision   string `json:"revision" maxlen:"2000" description:"The full SHA of the repository's HEAD."`
	Clean      bool   `json:"clean" description:"Whether git status lists no changed or untracked files, not counting the run directory."`
	Dirty      string `json:"dirty,omitempty" maxlen:"2000" description:"For a dirty tree, the first paths git status lists, one per line; empty when clean."`
	DirtyCount int    `json:"dirtyCount,omitempty" description:"For a dirty tree, how many paths git status lists; zero when clean."`
}

// suiteDirtyCap is how many dirty paths an identity names; DirtyCount counts
// the rest. suiteIdentityScript's Python helper carries the same number.
const suiteDirtyCap = 10

type SuiteIdentity struct {
	Client            SuiteRepository `json:"client" description:"The client checkout the suite runs in."`
	Engine            SuiteRepository `json:"engine" description:"The engine checkout the client's go/.engine link points into, when there is one."`
	EngineTarget      string          `json:"engineTarget" maxlen:"2000" description:"The resolved path of the client's go/.engine link; empty when there is none."`
	Available         bool            `json:"available" description:"Whether every part of the identity could be observed."`
	ArtifactDirectory string          `json:"artifactDirectory" maxlen:"2000" description:"The absolute path of the run directory."`
}

// SuiteMeasurement is what the suite script prints as its last stdout line
// ("suite-measurement: <json>"): the exact measured identities, including on
// invalid and unavailable runs. Exit remains the command's exit, independently
// of Status. Tip is the client HEAD the run was started at; DurationMs is the
// command's wall time.
type SuiteMeasurement struct {
	Before     SuiteIdentity `json:"before" description:"The repository identity observed before the suite command ran."`
	After      SuiteIdentity `json:"after" description:"The repository identity observed after the suite command ran."`
	Command    string        `json:"command" maxlen:"2000" description:"The exact suite command that was run."`
	Exit       int           `json:"exit" description:"The suite command's exit code, independent of status."`
	Status     string        `json:"status" maxlen:"2000" description:"The outcome of the measurement: pass, fail, invalid or unavailable."` // pass, fail, invalid, unavailable
	DurationMs int64         `json:"durationMs" description:"The suite command's wall time in milliseconds."`
	Tip        string        `json:"tip" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$" maxlen:"2000" description:"The client HEAD commit the suite run was started at."`
}

// CaptureSuiteIdentity resolves the actual link on every observation; missing or
// broken links cannot silently downgrade an already linked measurement.
func CaptureSuiteIdentity(ctx context.Context, worktree, runDir string) (SuiteIdentity, error) {
	var identity SuiteIdentity
	c := exec.CommandContext(ctx, "bash", "-c", suiteIdentityScript+`dir=$1; capture; exit 0`, "suite-identity", runDir)
	c.Dir = worktree
	out, err := c.Output()
	if err != nil {
		return identity, err
	}
	err = json.Unmarshal(out, &identity)
	return identity, err
}

func validSuiteIdentity(s SuiteIdentity) bool {
	return s.Available && s.Client.Root != "" && s.Client.Revision != "" && s.Client.Clean && s.ArtifactDirectory != "" && (s.EngineTarget == "" || (s.Engine.Root != "" && s.Engine.Revision != "" && s.Engine.Clean))
}

// The command boundary stays bash so existing detached runners and callers need
// no new executable. Avoid literal braces: the workflow binds argv placeholders.
const suiteIdentityScript = `q() (
 python3 -c 'import json, sys; s = sys.argv[1] if len(sys.argv) > 1 else ""; sys.stdout.write(json.dumps(s, ensure_ascii=False))' "$1"
)
capture() (
 python3 -c '
import json, os, subprocess, sys

dir_arg = sys.argv[1] if len(sys.argv) > 1 else ""
available = True
cc = False
ec = True
cr = ""
cv = ""
target = ""
er = ""
ev = ""
cdirt = ""
edirt = ""

def git_out(args):
    try:
        p = subprocess.run(["git"] + args, stdout=subprocess.PIPE, stderr=subprocess.DEVNULL)
        return p.returncode, p.stdout.decode("utf-8", errors="replace")
    except Exception:
        return 1, ""

rc, cr_raw = git_out(["rev-parse", "--show-toplevel"])
if rc == 0:
    cr = cr_raw.strip()
else:
    available = False

rc, cv_raw = git_out(["rev-parse", "--verify", "HEAD"])
if rc == 0:
    cv = cv_raw.strip()
else:
    available = False

if not dir_arg:
    available = False
    absdir = ""
else:
    absdir = os.path.realpath(dir_arg)

if cr and absdir:
    real_cr = os.path.realpath(cr)
    rel = os.path.relpath(absdir, real_cr).replace("\\", "/")
    if rel in ("", "."):
        available = False
    elif rel == ".." or rel.startswith("../"):
        rc, out = git_out(["-c", "core.quotePath=true", "-C", cr, "status", "--porcelain", "--untracked-files=all", "--", "."])
        if rc != 0:
            available = False
        else:
            d = out.rstrip("\r\n")
            if not d:
                cc = True
            else:
                cdirt = d
    else:
        rc, out = git_out(["-c", "core.quotePath=true", "-C", cr, "status", "--porcelain", "--untracked-files=all", "--", ".", ":(literal,exclude)" + rel])
        if rc != 0:
            available = False
        else:
            d = out.rstrip("\r\n")
            if not d:
                cc = True
            else:
                cdirt = d
else:
    available = False

if cr and os.path.lexists(os.path.join(cr, "go", ".engine")):
    ec = False
    eng_link = os.path.join(cr, "go", ".engine")
    if os.path.exists(eng_link):
        target = os.path.realpath(eng_link)
    else:
        available = False
    if target:
        rc, er_raw = git_out(["-C", target, "rev-parse", "--show-toplevel"])
        if rc == 0:
            er = er_raw.strip()
        else:
            available = False
        rc, ev_raw = git_out(["-C", target, "rev-parse", "--verify", "HEAD"])
        if rc == 0:
            ev = ev_raw.strip()
        else:
            available = False
        if er:
            rc, out = git_out(["-c", "core.quotePath=true", "-C", er, "status", "--porcelain", "--untracked-files=all"])
            if rc != 0:
                available = False
            else:
                d = out.rstrip("\r\n")
                if not d:
                    ec = True
                else:
                    edirt = d

def build_repo(root, rev, clean, raw_dirt):
    obj = dict(root=root, revision=rev, clean=clean)
    if raw_dirt:
        lines = [ln for ln in raw_dirt.splitlines() if ln]
        if lines:
            paths = [ln[3:] for ln in lines[:10]]
            while paths and len("\n".join(paths).encode("utf-8")) > 4096:
                paths.pop()
            joined = "\n".join(paths)
            if joined:
                obj["dirty"] = joined
            obj["dirtyCount"] = len(lines)
    return obj

payload = dict(
    client=build_repo(cr, cv, cc, cdirt),
    engine=build_repo(er, ev, ec, edirt),
    engineTarget=target,
    available=available,
    artifactDirectory=absdir,
)
sys.stdout.write(json.dumps(payload, separators=(",", ":"), ensure_ascii=False) + "\n")
sys.exit(0 if (available and cc and ec) else 1)
' "$dir"
)
`
