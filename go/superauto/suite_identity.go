package superauto

import (
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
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

// SuiteMeasurement retains exact measured commits, including on invalid and
// unavailable runs. Exit remains the command's exit, independently of Status.
type SuiteMeasurement struct {
	Before  SuiteIdentity `json:"before"`
	After   SuiteIdentity `json:"after"`
	Command string        `json:"command"`
	Exit    int           `json:"exit"`
	Status  string        `json:"status"` // pass, fail, invalid, unavailable
}

type SuiteRevalidation struct {
	Valid          bool          `json:"valid"`
	MeasuredClient string        `json:"measuredClient"`
	Current        SuiteIdentity `json:"current"`
	ArtifactOnly   bool          `json:"artifactOnly"`
	ChangedPaths   []string      `json:"changedPaths"`
	Reason         string        `json:"reason,omitempty"`
}

func ReadSuiteMeasurement(worktree, runDir string) (SuiteMeasurement, error) {
	var m SuiteMeasurement
	b, err := os.ReadFile(filepath.Join(worktree, runDir, "suite-measurement.json"))
	if err == nil {
		err = json.Unmarshal(b, &m)
	}
	return m, err
}

// CaptureSuiteIdentity resolves the actual link on every observation; missing or
// broken links cannot silently downgrade an already linked measurement.
func CaptureSuiteIdentity(ctx context.Context, worktree, runDir string) (SuiteIdentity, error) {
	var identity SuiteIdentity
	c := exec.CommandContext(ctx, "bash", "-c", suiteIdentityScript+`dir=$1; capture ""; exit 0`, "suite-identity", runDir)
	c.Dir = worktree
	out, err := c.Output()
	if err != nil {
		return identity, err
	}
	err = json.Unmarshal(out, &identity)
	return identity, err
}

// RevalidateSuiteMeasurement checks reuse eligibility only. It does not decide
// acceptance or route repairs. The returned proof is retained beside measurement.
func RevalidateSuiteMeasurement(ctx context.Context, worktree, runDir string) (SuiteRevalidation, error) {
	check, err := evaluateSuiteMeasurement(ctx, worktree, runDir, false)
	if check.Revalidation == nil {
		return SuiteRevalidation{ChangedPaths: []string{}}, err
	}
	p := *check.Revalidation
	b, err := json.Marshal(p)
	if err == nil {
		err = os.WriteFile(filepath.Join(filepath.Dir(check.MeasurementRef), "suite-revalidation.json"), append(b, '\n'), 0644)
	}
	return p, err
}

// proveSuiteMeasurement is the shared read-only policy for both boundaries.
func proveSuiteMeasurement(ctx context.Context, m SuiteMeasurement, current SuiteIdentity, allowFailure bool) SuiteRevalidation {
	p := SuiteRevalidation{MeasuredClient: m.Before.Client.Revision, Current: current, ChangedPaths: []string{}}
	eligible := m.Status == "pass" && m.Exit == 0
	if allowFailure && m.Status == "fail" && m.Exit > 0 && m.Exit < 256 && (m.Exit < 124 || m.Exit > 127) {
		eligible = true
	}
	switch {
	case !eligible || !validSuiteIdentity(m.Before) || m.Before != m.After:
		p.Reason = "measurement is not a valid green pair"
		if allowFailure {
			p.Reason = "measurement is not a valid pass or fail pair"
		}
	case !validSuiteIdentity(p.Current):
		p.Reason = "current identity unavailable or dirty"
	case m.Before.ArtifactDirectory != p.Current.ArtifactDirectory || m.Before.Client.Root != p.Current.Client.Root || m.Before.Engine != p.Current.Engine || m.Before.EngineTarget != p.Current.EngineTarget:
		p.Reason = "product root or engine input changed"
	case m.Before.Client.Revision == p.Current.Client.Revision:
		p.Valid = true
	default:
		git := func(args ...string) ([]byte, error) {
			c := exec.CommandContext(ctx, "git", args...)
			c.Dir = p.Current.Client.Root
			return c.Output()
		}
		if _, e := git("merge-base", "--is-ancestor", m.Before.Client.Revision, p.Current.Client.Revision); e != nil {
			p.Reason = "measured client ancestry unavailable"
			break
		}
		diff, e := git("diff", "--no-renames", "--name-only", "-z", m.Before.Client.Revision, p.Current.Client.Revision, "--")
		if e != nil {
			p.Reason = "complete client diff unavailable"
			break
		}
		relative, e := filepath.Rel(p.Current.Client.Root, p.Current.ArtifactDirectory)
		if e != nil || relative == "." || strings.HasPrefix(relative, "..") {
			p.Reason = "invalid generated artifact directory"
			break
		}
		p.Valid = true
		for _, path := range strings.Split(string(diff), "\x00") {
			if path != "" {
				p.ChangedPaths = append(p.ChangedPaths, path)
				if !strings.HasPrefix(path, filepath.ToSlash(relative)+"/") {
					p.Valid = false
					p.Reason = "client product diff"
				}
			}
		}
		p.ArtifactOnly = p.Valid
	}
	return p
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
 # Run paths must be a proper subtree of this checkout, never a blanket exclusion.
 absdir=$(realpath -m -- "$dir") || available=false
 rel=$(realpath --relative-to="$cr" -- "$absdir") || available=false
 case "$rel" in ''|.|..|../*) available=false ;; *)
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
 if [ -n "$1" ]; then printf '%s\0' "$cr" "$cv" "$target" "$er" "$ev" "$available" "$cc" "$ec" "$absdir" > "$1"; fi
 printf '\173"client":\173"root":'; q "$cr"; printf ',"revision":'; q "$cv"; printf ',"clean":%s\175,"engine":\173"root":' "$cc"
 q "$er"; printf ',"revision":'; q "$ev"; printf ',"clean":%s\175,"engineTarget":' "$ec"; q "$target"; printf ',"available":%s,"artifactDirectory":' "$available"; q "$absdir"; printf '\175\n'
 [ "$available" = true ] && [ "$cc" = true ] && [ "$ec" = true ]
)
reuse() (
 [ -f "$dir/suite-measurement.json" ] && [ -f "$dir/suite-green-identity" ] && [ -f "$dir/suite-green-tip" ] || exit 1
 exec 3< "$dir/suite-green-identity"
 IFS= read -r -d '' oldroot <&3; IFS= read -r -d '' oldrev <&3; IFS= read -r -d '' oldtarget <&3; IFS= read -r -d '' oldengine <&3; IFS= read -r -d '' oldev <&3
 IFS= read -r -d '' available <&3; IFS= read -r -d '' cc <&3; IFS= read -r -d '' ec <&3
 IFS= read -r -d '' oldartifacts <&3
 IFS= read -r -d '' digest <&3 || exit 1
 exec 3<&-
 [ "$digest" = "$(git hash-object -- "$dir/suite-measurement.json")" ] || exit 1
 [ "$oldrev" = "$(cat "$dir/suite-green-tip")" ] || exit 1
 exec 3< "$dir/suite-current-identity"
 IFS= read -r -d '' root <&3; IFS= read -r -d '' rev <&3; IFS= read -r -d '' target <&3; IFS= read -r -d '' engine <&3; IFS= read -r -d '' ev <&3
 IFS= read -r -d '' available <&3; IFS= read -r -d '' cc <&3; IFS= read -r -d '' ec <&3; IFS= read -r -d '' artifacts <&3 || exit 1
 exec 3<&-
 [ "$oldartifacts" = "$artifacts" ] && [ "$oldroot" = "$root" ] && [ "$oldtarget" = "$target" ] && [ "$oldengine" = "$engine" ] && [ "$oldev" = "$ev" ] || exit 1
 git merge-base --is-ancestor "$oldrev" "$rev" || exit 1
 git diff --no-renames --name-only -z "$oldrev" "$rev" -- > "$dir/suite-client-diff" || exit 1
 rel=$(realpath --relative-to="$root" -- "$dir") || exit 1
 paths=
 while IFS= read -r -d '' path; do
  case "$path" in "$rel"/*) ;; *) exit 1 ;; esac
  [ -z "$paths" ] || paths="$paths,"
  paths="$paths$(q "$path")"
 done < "$dir/suite-client-diff"
 artifact=false; [ "$oldrev" = "$rev" ] || artifact=true
 printf '\173"valid":true,"measuredClient":'; q "$oldrev"; printf ',"current":%s,"artifactOnly":%s,"changedPaths":[%s]\175\n' "$before" "$artifact" "$paths" > "$dir/suite-revalidation.json"
)
`
