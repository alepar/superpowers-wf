package superauto

import (
	"strconv"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// runFieldScript replaces the first `field:` line of run.md with `field:
// value`, or appends one when the file has none (roastCodeExit, for one, is
// absent at creation, and a plain sed substitution on an absent field is a
// silent no-op). It takes field, value and path as $1, $2 and $3; the field and
// value reach awk through the environment, so neither is interpreted as a
// program or an escape sequence. The result goes through a temp file and a
// rename. The script has no brace pair that reads as a {placeholder}.
const runFieldScript = `t=$(mktemp "$3.XXXXXX") || exit 1
F="$1" V="$2" awk 'BEGIN { f = ENVIRON["F"]; v = ENVIRON["V"]; done = 0 }
index($0, f ":") == 1 && !done { print f ": " v; done = 1; next }
{ print }
END { if (!done) print f ": " v }' "$3" > "$t" && chmod 644 "$t" && mv "$t" "$3" || { rm -f "$t"; exit 1; }`

// runMDCreateScript writes run.md in the shape of skills/super-auto/SKILL.md
// §Pre-flight step 4. Its arguments, all data: path, slug, the four flag
// values (true or false), the capability (workflow or subagents), the runTag,
// the path of the context-preflight script, the idea, the base branch, the legacy
// in-tree run.md path (empty to skip), and optionally the skill name for the
// title (default super-auto), the initial phase (default design): a
// super-code entry passes its own, the epic, and the mode. A legacy file with
// no run.md at the records path stops the script with the sw-2ku I1 message
// and writes nothing. An existing file is left alone (an entry's successor
// keeps the run.md it carried), unless the mode is "fresh": super-auto's fresh
// path writes a new run.md over one carried from a predecessor, whose phase,
// epic and roastCodeExit describe a run this one does not continue. Only the
// predecessor line survives, and it is written after (setPredecessor).
const runMDCreatePrefix = `p=$1; slug=$2; plan=$3; skipplan=$4; skipcode=$5; auto=$6; tools=$7; tag=$8; ctxscript=$9
shift 9
idea=$1; base=$2; legacy=$3; skill=${4:-super-auto}; phase=${5:-design}; epic=$6; mode=$7`

const runMDCreateBody = `
if [ -e "$p" ]; then [ "$mode" = fresh ] || exit 0
elif [ -n "$legacy" ] && [ -e "$legacy" ]; then echo "run predates the records root (sw-2ku I1): finish it on the previous binary or start a new run" >&2; exit 1; fi
tf() { case "$1" in true) printf t ;; *) printf f ;; esac; }
mech=ordinary-subagents
[ "$tools" = workflow ] && mech=Workflow
ctx=$(bash "$ctxscript" 2>/dev/null | head -n 1)
# One routing line: the per-role warnings (each "· warn: <issue> → <fix>") collapse into a single count.
case "$ctx" in *" · warn: "*)
 n=$(printf '%s\n' "$ctx" | awk '{ print gsub(/ · warn: /, "&") }')
 ctx="${ctx%% · warn: *} · warn: $n context-window warning(s) → run super-code/scripts/context-preflight for detail" ;;
esac
idea=$(printf %s "$idea" | tr '\n' ' ')
mkdir -p "$(dirname "$p")" || exit 1
t=$(mktemp "$p.XXXXXX") || exit 1
{
printf '# %s run — %s\n\n' "$skill" "$slug"
printf 'flags: planOneShot=%s skipPlanRoast=%s skipCodeRoast=%s autonomous=%s\n' "$(tf "$plan")" "$(tf "$skipplan")" "$(tf "$skipcode")" "$(tf "$auto")"
printf 'phase: %s\n' "$phase"
[ -z "$epic" ] || printf 'epic: %s\n' "$epic"
printf 'codeMechanism: %s\n' "$mech"
printf 'runTag: %s\n' "$tag"
printf 'context: %s\n\n' "$ctx"
printf 'idea: %s\n' "$idea"
printf 'branch: super-auto/%s\n' "$slug"
printf 'base: %s\n' "$base"
} > "$t" && chmod 644 "$t" && mv "$t" "$p" || { rm -f "$t"; exit 1; }`

const runMDCreateScript = runMDCreatePrefix + runMDCreateBody

// The design entries have person-supplied goals larger than one argv element.
const runMDCreateFromStdinScript = runMDCreatePrefix + `
idea=$(tr '\n' ' ') || exit 1` + runMDCreateBody

// runBucketsScript is the legacy outer-collection fallback. A child-produced
// complete block is authoritative. Legacy updates retain unknown cleanup and
// slowness facts; an absent/empty kept file is not proof of cleanup.
const runBucketsScript = `if awk '/^codeBuckets:/ {inside=1;next} inside && /^  completed:/ {found=1} inside && /^[^ \t]/ {inside=0} END {exit !found}' "$1"; then exit 0; fi
t=$(mktemp "$1.XXXXXX") || exit 1
rv=none
if [ -f "$3" ]; then rv=$(awk '/^## Verdict[ \t]*$/ { getline; print; exit }' "$3" 2>/dev/null); [ -n "$rv" ] || rv=none; fi
wk=; [ -f "$4" ] && wk=$(awk 'NF { printf "%s%s", (n++ ? ", " : ""), $0 }' "$4")
old=$(awk '/^codeBuckets:/ {inside=1;next} inside && /^  worktreesKept:/ {sub(/^  worktreesKept: ?/,"");print} inside && /^[^ \t]/ {inside=0}' "$1")
case "$old" in *"$wk"*) wk=$old ;; *) [ -z "$old" ] || wk="$old, $wk" ;; esac
awk '/^codeBuckets:/ { skip = 1; next } skip && /^[ \t]/ { next } { skip = 0; print }' "$1" > "$t" &&
printf 'codeBuckets:\n  stalled: %s\n  review: %s\n' "$2" "$rv" >> "$t" &&
awk '/^codeBuckets:/ {inside=1;next} inside && /^[ \t]/ {if ($0 !~ /^  (stalled|review|worktreesKept):/) print;next} {inside=0}' "$1" >> "$t" &&
printf '  worktreesKept: %s\n' "$wk" >> "$t" && chmod 644 "$t" && mv "$t" "$1" || { rm -f "$t"; exit 1; }`

// setCodeBuckets is the keyed write of the codeBuckets block after a launch of
// super-code only when no authoritative child snapshot exists, keyed by its invocation id. stalled is true on the
// blocked and stalled exits.
func setCodeBuckets(stalled bool) wf.Effect {
	v := strconv.FormatBool(stalled)
	return shell.Effect(wf.KeyOf("run-buckets", "{invocationId}", v), shell.RunWith("bash", "-c", runBucketsScript, "run-buckets",
		effectRecordPath(RunMDPath), v, effectRecordPath(FinalReviewPath), effectRecordPath(worktreesKeptPath)).In("{workdir}"))
}

// treeDumpScript writes the task-tree dump ($2) of the tracker's sp:<epic>
// label ($1): the file the design and fix prompts name. Temp file then mv.
const treeDumpScript = `t=$(mktemp "$2.XXXXXX") || exit 1
bd list --label "$1" --all --json --limit 0 > "$t" && chmod 644 "$t" && mv "$t" "$2" || { rm -f "$t"; exit 1; }`

// treeDumpEffect is the keyed dump of the epic's tree, on the edges into the
// states whose prompts name it; bd finds the shared tracker from the worktree.
func treeDumpEffect(key wf.Key, epic string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", treeDumpScript, "tree-dump", "sp:"+epic, effectRecordPath(treeDumpPath)).InTemplate(wf.Template("{workdir}")))
}

// progressLaunchScript appends the `Launch:` line of the code ledger
// (<records>/sdd/<epic>-plan/progress.md, $1) that dispatch-text reads its
// epic, branch and integration worktree from: $2 epic, $3 branch, $4 the
// integration worktree, $5 run tag, $6 invocation id.
const progressLaunchScript = `mkdir -p "$(dirname "$1")" && printf 'Launch: mechanism ordinary-subagents · epic %s · branch %s · integrationWorktree %s · runTag %s · invocationId %s · mergeCheck none\n' "$2" "$3" "$4" "$5" "$6" >> "$1"`

// launchLedgerEffect appends the Launch line when a launch of super-code starts.
func launchLedgerEffect() wf.Effect {
	return shell.Effect(wf.KeyOf("progress-launch", "{epic}", "{invocationId}"), shell.RunWith("bash", "-c", progressLaunchScript, "progress-launch",
		effectRecordPath("{codeProgressPath}"), "{epic}", topSkillBranchPrefix+"{slug}", wf.PathText("{worktree}"), "{runTag}", "{invocationId}"))
}

// runFieldReadScript prints the value of the first `field:` line of run.md:
// $1 the path, $2 the field. It exits non-zero when the file cannot be read.
const runFieldReadScript = `awk -F': ' -v f="$2" '$1 == f { print $2; exit }' "$1"`

// readRunField observes one run.md field of the integration worktree by its
// path from the workspace root: P3 reads it before {workdir} is bound. The
// result is empty when the file has no such line.
func readRunField(field string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", runFieldReadScript, "run-field-read", inRecords(RunMDPath), field))
}

// runPhaseScript sets run.md's ($3) $1 line (phase) to $2, replaced or appended
// (runFieldScript's argv),
// and, given the run's resolved tier models as JSON on stdin, its models line:
// "models: <tier>=<model> ... (as of phase <token>; wf status shows the current
// map)", lightest tier first ("harness defaults" when none resolved), replaced
// in place or added after the phase line. It is a snapshot at the phase write:
// a stop and resume with a new map inside a phase shows only at the next one,
// and wf status always has the current segment's map. Empty stdin leaves the
// models line alone.
const runPhaseScript = `f=$1 p=$3
raw=$(cat)
models=
if [ -n "$raw" ]; then
 models=$(printf '%s' "$raw" | jq -r '. as $m | ["light", "standard", "strong", "top"] | map(select($m[.] != null) | "\(.)=\($m[.])") | join(" ")' 2>/dev/null) || models=$(printf '%s' "$raw" | tr '\n' ' ')
 [ -n "$models" ] || models="harness defaults"
fi
t=$(mktemp "$p.XXXXXX") || exit 1
F="$f" P="$2" M="$models" awk 'BEGIN { f = ENVIRON["F"] ":"; ph = f " " ENVIRON["P"]; m = ENVIRON["M"]; ml = "models: " m " (as of phase " ENVIRON["P"] "; wf status shows the current map)" }
index($0, f) == 1 && !pd { print ph; pd = 1; if (m != "" && !hasm) { print ml; md = 1 }; next }
/^models:/ && m != "" { if (!md) print ml; md = 1; next }
{ print }
END { if (!pd) print ph; if (m != "" && !md) print ml }' hasm=$(grep -c '^models:' "$p") "$p" > "$t" && chmod 644 "$t" && mv "$t" "$p" || { rm -f "$t"; exit 1; }`

// setRunField is the keyed write of one single-valued run.md field in the
// integration worktree: replaced when present, appended when absent. The field
// and value are argv, never part of the script text.
// runFieldTextScript is runFieldScript with the value on stdin: for a value
// that is text (reference workflow S3a: free text never rides argv).
const runFieldTextScript = `v=$(cat) || exit 1
t=$(mktemp "$2.XXXXXX") || exit 1
F="$1" V="$v" awk 'BEGIN { f = ENVIRON["F"]; v = ENVIRON["V"]; done = 0 }
index($0, f ":") == 1 && !done { print f ": " v; done = 1; next }
{ print }
END { if (!done) print f ": " v }' "$2" > "$t" && chmod 644 "$t" && mv "$t" "$2" || { rm -f "$t"; exit 1; }`

// setRunFieldText is setRunField for a text value, which rides stdin.
func setRunFieldText(key wf.Key, field, value string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", runFieldTextScript, "run-field", field, effectRecordPath(RunMDPath)).WithStdin(value).InTemplate(wf.Template("{workdir}")))
}

// runFieldPathScript is runFieldScript for a value that ends in a path: the
// text before it is $2, the path its own argument ($4), so the journaled
// effect keeps the path typed and a fork relocates it.
const runFieldPathScript = `t=$(mktemp "$3.XXXXXX") || exit 1
F="$1" V="$2$4" awk 'BEGIN { f = ENVIRON["F"]; v = ENVIRON["V"]; done = 0 }
index($0, f ":") == 1 && !done { print f ": " v; done = 1; next }
{ print }
END { if (!done) print f ": " v }' "$3" > "$t" && chmod 644 "$t" && mv "$t" "$3" || { rm -f "$t"; exit 1; }`

// setRunFieldPath writes field as prefix followed by path, where path is a
// whole placeholder bound to a typed path (a PathTemplate output field).
func setRunFieldPath(key wf.Key, field, prefix, path string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", runFieldPathScript, "run-field", field, prefix, effectRecordPath(RunMDPath), path).InTemplate(wf.Template("{workdir}")))
}

func setRunField(key wf.Key, field, value string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", runFieldScript, "run-field", field, value, effectRecordPath(RunMDPath)).InTemplate(wf.Template("{workdir}")))
}

// parsePhase reads the value of a `phase:` line: the token, with a trailing
// " (skipped)" removed. ok is false when the token is not one of Phases
// (capped-blocking among them: it is a stop, not a place to resume).
func parsePhase(stdout string) (Phase, bool) {
	tok := strings.TrimSuffix(strings.TrimSpace(stdout), " (skipped)")
	for _, p := range Phases {
		if string(p) == tok {
			return p, true
		}
	}
	return "", false
}
