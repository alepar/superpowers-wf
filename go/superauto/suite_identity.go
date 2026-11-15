package superauto

import (
	"context"
	"encoding/json"
	"os/exec"
)

// SuiteRepository is an observation of committed product inputs. Clean excludes
// only the declared run directory in the client, and nothing in the engine.
type SuiteRepository struct {
	Root     string `json:"root"`
	Revision string `json:"revision"`
	Clean    bool   `json:"clean"`
}

type SuiteIdentity struct {
	Client            SuiteRepository `json:"client"`
	Engine            SuiteRepository `json:"engine"`
	EngineTarget      string          `json:"engineTarget"`
	Available         bool            `json:"available"`
	ArtifactDirectory string          `json:"artifactDirectory"`
}

// SuiteMeasurement is what the suite script prints as its last stdout line
// ("suite-measurement: <json>"): the exact measured identities, including on
// invalid and unavailable runs. Exit remains the command's exit, independently
// of Status. Tip is the client HEAD the run was started at; DurationMs is the
// command's wall time.
type SuiteMeasurement struct {
	Before     SuiteIdentity `json:"before"`
	After      SuiteIdentity `json:"after"`
	Command    string        `json:"command"`
	Exit       int           `json:"exit"`
	Status     string        `json:"status"` // pass, fail, invalid, unavailable
	DurationMs int64         `json:"durationMs"`
	Tip        string        `json:"tip" pattern:"^[A-Za-z0-9][A-Za-z0-9._/-]*$"`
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
 printf '"'
 while IFS= read -r -N 1 ch; do
  case "$ch" in
   '"') printf '\\"' ;; '\') printf '\\\\' ;;
   $'\n') printf '\\n' ;; $'\r') printf '\\r' ;; $'\t') printf '\\t' ;;
   $'\b') printf '\\b' ;; $'\f') printf '\\f' ;;
   *) printf -v code '%d' "'$ch"; if [ "$code" -lt 32 ]; then printf '\\u%04x' "$code"; else printf '%s' "$ch"; fi ;;
  esac
 done < <(printf '%s' "$1")
 printf '"'
)
capture() (
 available=true; cc=false; ec=true; cr=; cv=; target=; er=; ev=
 cr=$(git rev-parse --show-toplevel 2>/dev/null) || available=false
 cv=$(git rev-parse --verify HEAD 2>/dev/null) || available=false
 # The run dir is the checkout itself (never), a subtree of it (excluded from
 # dirt, never a blanket exclusion) or outside it (the run records root:
 # nothing to exclude).
 absdir=$(realpath -m -- "$dir") || available=false
 rel=$(realpath --relative-to="$cr" -- "$absdir") || available=false
 case "$rel" in ''|.) available=false ;; ..|../*)
  dirt=$(git -C "$cr" status --porcelain --untracked-files=all -- . 2>/dev/null)
  if [ $? -ne 0 ]; then available=false; elif [ -z "$dirt" ]; then cc=true; fi ;; *)
  dirt=$(git -C "$cr" status --porcelain --untracked-files=all -- . ":(literal,exclude)$rel" 2>/dev/null)
  if [ $? -ne 0 ]; then available=false; elif [ -z "$dirt" ]; then cc=true; fi ;;
 esac
 if [ -e "$cr/go/.engine" ] || [ -L "$cr/go/.engine" ]; then
  target=$(realpath -e -- "$cr/go/.engine" 2>/dev/null) || available=false
  ec=false
  if [ -n "$target" ]; then
   er=$(git -C "$target" rev-parse --show-toplevel 2>/dev/null) || available=false
   ev=$(git -C "$target" rev-parse --verify HEAD 2>/dev/null) || available=false
   if [ -n "$er" ]; then
    dirt=$(git -C "$er" status --porcelain --untracked-files=all 2>/dev/null)
    if [ $? -ne 0 ]; then available=false; elif [ -z "$dirt" ]; then ec=true; fi
   fi
  fi
 fi
 printf '\173"client":\173"root":'; q "$cr"; printf ',"revision":'; q "$cv"; printf ',"clean":%s\175,"engine":\173"root":' "$cc"
 q "$er"; printf ',"revision":'; q "$ev"; printf ',"clean":%s\175,"engineTarget":' "$ec"; q "$target"; printf ',"available":%s,"artifactDirectory":' "$available"; q "$absdir"; printf '\175\n'
 [ "$available" = true ] && [ "$cc" = true ] && [ "$ec" = true ]
)
`
