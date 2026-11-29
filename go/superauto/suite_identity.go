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
// the rest. suiteIdentityScript's head -n carries the same number.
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
# dirty prints a dirty tree's paths and their count as JSON members; nothing
# for a clean tree. The paths are the first ten git status lists, after its
# two-letter code, in its quoted ASCII form (core.quotePath), cut to whole
# lines within 4096 bytes: an identity stays small whatever the tree holds.
dirty() (
 [ -n "$1" ] || exit 0
 list=$(printf '%s\n' "$1" | head -n 10 | cut -c4-)
 if [ "$(printf '%s' "$list" | wc -c)" -gt 4096 ]; then
  list=$(printf '%s' "$list" | head -c 4096 | sed '$d')
 fi
 printf ',"dirty":'; q "$list"
 printf ',"dirtyCount":%s' "$(printf '%s\n' "$1" | grep -c .)"
)
capture() (
 available=true; cc=false; ec=true; cr=; cv=; target=; er=; ev=; cdirt=; edirt=
 cr=$(git rev-parse --show-toplevel 2>/dev/null) || available=false
 cv=$(git rev-parse --verify HEAD 2>/dev/null) || available=false
 # The run dir is the checkout itself (never), a subtree of it (excluded from
 # dirt, never a blanket exclusion) or outside it (the run records root:
 # nothing to exclude).
 absdir=$(realpath -m -- "$dir") || available=false
 rel=$(realpath --relative-to="$cr" -- "$absdir") || available=false
 case "$rel" in ''|.) available=false ;; ..|../*)
  dirt=$(git -c core.quotePath=true -C "$cr" status --porcelain --untracked-files=all -- . 2>/dev/null)
  if [ $? -ne 0 ]; then available=false; elif [ -z "$dirt" ]; then cc=true; else cdirt=$dirt; fi ;; *)
  dirt=$(git -c core.quotePath=true -C "$cr" status --porcelain --untracked-files=all -- . ":(literal,exclude)$rel" 2>/dev/null)
  if [ $? -ne 0 ]; then available=false; elif [ -z "$dirt" ]; then cc=true; else cdirt=$dirt; fi ;;
 esac
 if [ -e "$cr/go/.engine" ] || [ -L "$cr/go/.engine" ]; then
  target=$(realpath -e -- "$cr/go/.engine" 2>/dev/null) || available=false
  ec=false
  if [ -n "$target" ]; then
   er=$(git -C "$target" rev-parse --show-toplevel 2>/dev/null) || available=false
   ev=$(git -C "$target" rev-parse --verify HEAD 2>/dev/null) || available=false
   if [ -n "$er" ]; then
    dirt=$(git -c core.quotePath=true -C "$er" status --porcelain --untracked-files=all 2>/dev/null)
    if [ $? -ne 0 ]; then available=false; elif [ -z "$dirt" ]; then ec=true; else edirt=$dirt; fi
   fi
  fi
 fi
 printf '\173"client":\173"root":'; q "$cr"; printf ',"revision":'; q "$cv"; printf ',"clean":%s' "$cc"; dirty "$cdirt"; printf '\175,"engine":\173"root":'
 q "$er"; printf ',"revision":'; q "$ev"; printf ',"clean":%s' "$ec"; dirty "$edirt"; printf '\175,"engineTarget":'; q "$target"; printf ',"available":%s,"artifactDirectory":' "$available"; q "$absdir"; printf '\175\n'
 [ "$available" = true ] && [ "$cc" = true ] && [ "$ec" = true ]
)
`
