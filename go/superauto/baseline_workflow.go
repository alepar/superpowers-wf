package superauto

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

const baselineSpecReadMarker = "baseline-spec-v1"

const baselineSpecReadScript = `set -uo pipefail
path=$1
commit=$2
limit=$3
head=$(git rev-parse --verify HEAD) || exit 3
if [ "$head" != "$commit" ]; then
 printf '%s\n' 'Report the current integration HEAD after committing the root spec.' >&2
 exit 2
fi
if ! git cat-file -e "$commit:$path" 2>/dev/null; then
 printf '%s\n' 'The root spec is missing from the submitted commit.' >&2
 exit 2
fi
size=$(git cat-file -s "$commit:$path") || exit 3
if [ "$size" -gt "$limit" ]; then
 printf 'Root spec exceeds the %s-byte transport limit (%s bytes).\n' "$limit" "$size" >&2
 exit 3
fi
if [ ! -f "$path" ] || [ -L "$path" ]; then
 printf '%s\n' 'Restore the committed root spec as a regular file at the delivered path.' >&2
 exit 2
fi
file_size=$(wc -c < "$path") || exit 3
if [ "$file_size" -gt "$limit" ]; then
 printf 'Delivered spec exceeds the %s-byte transport limit (%s bytes).\n' "$limit" "$file_size" >&2
 exit 3
fi
blob=$(git rev-parse --verify "$commit:$path") || exit 3
file=$(git hash-object --no-filters -- "$path") || exit 3
if [ "$file" != "$blob" ]; then
 printf '%s\n' 'The delivered root spec differs from the committed blob. Commit the intended spec or restore it.' >&2
 exit 2
fi
git cat-file blob "$blob" | base64 || exit 3`

var baselineCommitPattern = regexp.MustCompile(`^(?:[a-f0-9]{40}|[a-f0-9]{64})$`)

func baselineSpecObservation(commit string) wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("bash", "-c", baselineSpecReadScript, baselineSpecReadMarker,
		SpecPath, commit, fmt.Sprint(baselineSpecLimit)).In("{integrationWorktree}"))
}

func baselineDigest(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func readBaselineSpec(c wf.Ctx, commit string) (shell.Result, error) {
	out, err := wf.Observed(c, baselineSpecObservation(commit))
	if err != nil || out.Exit != 0 {
		return out, err
	}
	if len(out.Stdout) > baselineSpecLimit*2 {
		return shell.Result{}, fmt.Errorf("committed spec observation exceeds its transport limit")
	}
	raw, err := base64.StdEncoding.DecodeString(out.Stdout)
	if err != nil {
		return shell.Result{}, fmt.Errorf("decode committed spec bytes: %w", err)
	}
	out.Stdout = string(raw)
	return out, nil
}

func checkBaselineDelivery(r shell.Result, digest string) error {
	switch {
	case r.Exit == 2:
		return fmt.Errorf("%s", strings.TrimSpace(r.Stderr))
	case r.Exit != 0:
		return fmt.Errorf("%w: root spec transport exited %d: %s", wf.ErrUnavailable, r.Exit, strings.TrimSpace(r.Stderr))
	case len(r.Stdout) > baselineSpecLimit || !utf8.ValidString(r.Stdout):
		return fmt.Errorf("%w: root spec must be UTF-8 and at most %d bytes", wf.ErrUnavailable, baselineSpecLimit)
	case digest != baselineDigest(r.Stdout):
		return fmt.Errorf("report the SHA-256 of the committed root spec")
	}
	return nil
}

func baselineSourceCheck() wf.Check[brainstormOut] {
	// The registered checker worlds supply this launch goal.
	const exampleSpec = `# Design

## Requirement baseline

Source: run input

### Human request

> demo goal

### Requirements

- B1 · "demo goal" · source: run input · cites: SRC-1

### Source spans without requirements

- none

### Human scope changes

- none
`
	example := brainstormOut{
		Spec: Spec{Goal: "demo goal"}, BaselineCommit: checkExampleHead,
		BaselineSpecSHA256: baselineDigest(exampleSpec), BaselineLaunchSHA256: baselineLaunchIdentity(exampleSpec),
	}
	missingCommit := example
	missingCommit.BaselineCommit = ""
	observed := wf.ExampleObserved(baselineSpecObservation(example.BaselineCommit),
		shell.Result{Stdout: base64.StdEncoding.EncodeToString([]byte(exampleSpec))})
	return wf.Checkf(baselineCheckName, func(o brainstormOut, c wf.Ctx) error {
		source := wf.InputOf[DesignInput](c).Goal
		switch {
		case len(source) > baselineGoalLimit || !utf8.ValidString(source):
			return fmt.Errorf("%w: frozen goal must be UTF-8 and at most %d bytes", wf.ErrUnavailable, baselineGoalLimit)
		case strings.TrimSpace(source) == "":
			if o.BaselineCommit != "" || o.BaselineSpecSHA256 != "" || o.BaselineLaunchSHA256 != "" {
				return fmt.Errorf("omit baseline identity for an empty launch goal")
			}
			return nil
		case !baselineCommitPattern.MatchString(o.BaselineCommit):
			return fmt.Errorf("report baselineCommit as the full integration HEAD commit")
		}
		spec, err := readBaselineSpec(c, o.BaselineCommit)
		if err != nil {
			return fmt.Errorf("%w: read committed and delivered root spec: %v", wf.ErrUnavailable, err)
		}
		if err := checkBaselineDelivery(spec, o.BaselineSpecSHA256); err != nil {
			return err
		}
		result := accountBaselineSource(source, spec.Stdout)
		if len(result.Missing)+len(result.Problems) != 0 {
			return fmt.Errorf("%s", baselineRefusal(source, o.BaselineCommit, result))
		}
		if o.BaselineLaunchSHA256 != baselineLaunchIdentity(spec.Stdout) {
			return fmt.Errorf("report baselineLaunchSHA256 from baseline-source-v1 identity for the committed spec")
		}
		return nil
	}).ObservesFrom(func(o brainstormOut) []wf.Reader {
		if !baselineCommitPattern.MatchString(o.BaselineCommit) {
			return nil
		}
		return []wf.Reader{baselineSpecObservation(o.BaselineCommit)}
	}).Accepts(example, observed).
		Refuses(missingCommit, "report baselineCommit as the full integration HEAD commit")
}

func baselineRefusal(goal, commit string, result baselineAccounting) string {
	var text strings.Builder
	fmt.Fprintf(&text, "Baseline source coverage is incomplete (%d uncovered spans, %d format problems). Cite each uncovered span on the B rows covering its outcomes, or record a specific reason under Source spans without requirements. Commit the corrected spec and validate before resubmitting.\nSource SHA-256 %s, submitted commit %s. Read the complete diagnostic with %s report.\n",
		len(result.Missing), len(result.Problems), baselineDigest(goal), commit, baselineSourceVersion)
	spans := baselineSourceSpans(goal)
	for _, id := range result.Missing {
		fmt.Fprintf(&text, "%s  %s\n", sourceSpanID(id), clipBaselineText(spans[id].text(goal), 512))
		if text.Len() >= baselinePageLimit-640 {
			break
		}
	}
	for _, problem := range result.Problems {
		if text.Len() >= baselinePageLimit-640 {
			break
		}
		fmt.Fprintln(&text, clipBaselineText(problem, 512))
	}
	return strings.TrimSuffix(text.String(), "\n")
}

func clipBaselineText(text string, limit int) string {
	if len(text) <= limit {
		return text
	}
	end := limit - len("…")
	for !utf8.RuneStart(text[end]) {
		end--
	}
	return text[:end] + "…"
}

const (
	baselineSourcePath     = "baseline-source-v1/{baselineSourceSHA256}.txt"
	frozenBaselineSpecPath = "baseline-source-v1/spec-{baselineSpecSHA256}.md"
	acceptedBaselinePath   = "baseline-source-v1/accepted.json"
	baselineStopReason     = "RootBrainstorm could not complete baseline admission or root filing. Read the failing preparation, submission, or delivery diagnostic in this run's journal. The source and checked snapshot, when published, are under records/baseline-source-v1. Resume from before the failed phase after correcting its input or file."
)

type baselineSourceInput struct {
	Options         Options `json:"options"`
	SHA256          string  `json:"baselineSourceSHA256" pattern:"^[a-f0-9]{64}$"`
	Count           int     `json:"spanCount"`
	RootDescription string  `json:"baselineRootDescription"`
	EpicID          string  `json:"handedInEpic,omitempty"`
}

func prepareBaselineSource(in DesignInput) (baselineSourceInput, error) {
	if len(in.Goal) > baselineGoalLimit || !utf8.ValidString(in.Goal) {
		return baselineSourceInput{}, fmt.Errorf("the frozen launch goal must be UTF-8 and at most %d bytes (got %d)", baselineGoalLimit, len(in.Goal))
	}
	digest := baselineDigest(in.Goal)
	description := in.Goal
	if len(description) > 2048 {
		description = clipBaselineText(description, 2048) + "\n\nFull launch source: records/baseline-source-v1/" + digest + ".txt"
	}
	return baselineSourceInput{Options: in.Options, SHA256: digest, Count: len(baselineSourceSpans(in.Goal)),
		RootDescription: description, EpicID: in.EpicID}, nil
}

func writeBaselineSource(encoded string) wf.Effect {
	return shell.Effect(wf.KeyWith("baseline-source-v1", wf.Template("{baselineSourceSHA256}")),
		shell.RunWith("bash", "-c", scopePresentScript, baselineSourceVersion, effectRecordPath(baselineSourcePath)).WithStdin(encoded))
}

// Recheck the delivered file on the filing edge and materialize the same
// immutable committed bytes for decomposition. The write is keyed by digest.
const freezeBaselineSpecScript = `set -euo pipefail
record=$1
digest=$2
manifest=$3
source=$4
launch=$5
shift 5
mkdir -p "$(dirname "$record")"
tmp=$(mktemp "$record.XXXXXX")
meta=$(mktemp "$manifest.XXXXXX") || { rm -f "$tmp"; exit 1; }
trap 'rm -f "$tmp" "$meta"' EXIT
bash -c "$1" baseline-spec-v1 "$2" "$3" "$4" | base64 -d > "$tmp"
actual=$(node -e 'process.stdout.write(require("node:crypto").createHash("sha256").update(require("node:fs").readFileSync(process.argv[1])).digest("hex"))' "$tmp")
if [ "$actual" != "$digest" ]; then
 printf '%s\n' 'Committed root spec digest changed before decomposition.' >&2
 exit 2
fi
printf '{"commit":"%s","specSHA256":"%s","sourceSHA256":"%s","launchBaselineSHA256":"%s"}\n' "$3" "$digest" "$source" "$launch" > "$meta"
chmod 444 "$tmp" "$meta"
mv -f "$tmp" "$record"
mv -f "$meta" "$manifest"`

func freezeBaselineSpec() wf.Effect {
	return shell.Effect(wf.KeyWith("baseline-spec-v1", wf.Template("{baselineSpecSHA256}")), shell.RunWith(
		"bash", "-c", freezeBaselineSpecScript, "freeze-baseline-spec-v1",
		effectRecordPath(frozenBaselineSpecPath), wf.Template("{baselineSpecSHA256}"), effectRecordPath(acceptedBaselinePath),
		wf.Template("{baselineSourceSHA256}"), wf.Template("{baselineLaunchSHA256}"),
		baselineSpecReadScript, wf.Template(SpecPath), wf.Template("{baselineCommit}"), fmt.Sprint(baselineSpecLimit),
	).InTemplate(wf.PathText("{integrationWorktree}")))
}

type baselineDelivery struct {
	Path                 string `json:"path"`
	Commit               string `json:"commit,omitempty"`
	SpecSHA256           string `json:"specSHA256,omitempty"`
	SourceSHA256         string `json:"sourceSHA256,omitempty"`
	LaunchBaselineSHA256 string `json:"launchBaselineSHA256,omitempty"`
	Snapshot             string `json:"snapshot,omitempty"`
}

const baselineDeliveryScript = `
const fs = require("node:fs")
const path = require("node:path")
const crypto = require("node:crypto")
const [manifest, maintained, max, mode] = process.argv.slice(1)
let identity
try {
  try {
    if (fs.statSync(manifest).size > 4096) throw Error("accepted identity exceeds its transport limit")
    identity = JSON.parse(fs.readFileSync(manifest, "utf8"))
  } catch (error) {
    if (error.code !== "ENOENT") throw error
    process.stdout.write(JSON.stringify({path: maintained}))
    return
  }
  for (const name of ["specSHA256", "sourceSHA256", "launchBaselineSHA256"]) {
    if (!/^[a-f0-9]{64}$/.test(identity[name])) throw Error("invalid " + name)
  }
  if (!/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(identity.commit)) throw Error("invalid commit")
  const snapshot = path.join(path.dirname(manifest), "spec-" + identity.specSHA256 + ".md")
  const stat = fs.lstatSync(snapshot)
  if (!stat.isFile() || stat.size > Number(max)) throw Error("snapshot is not a regular file within its transport limit: " + snapshot)
  const bytes = fs.readFileSync(snapshot)
  const digest = crypto.createHash("sha256").update(bytes).digest("hex")
  if (digest !== identity.specSHA256) throw Error("frozen spec digest mismatch: " + snapshot)
  identity.path = snapshot
  if (mode === "scope-snapshot") identity.snapshot = bytes.toString("utf8")
  process.stdout.write(JSON.stringify(identity))
} catch (error) {
  console.error("baseline delivery (" + manifest + "): " + error.message)
  process.exitCode = 2
}`

// The resolver runs again when Decompose is issued. Its observation supplies
// the only spec path in that instruction and participates in staleness checks.
const baselineDeliveryCommand = "(() => {" + baselineDeliveryScript + "})()"

func baselineDeliveryObservation() wf.Observation[shell.Result] {
	return shell.Observe(shell.Run("node", "-e", baselineDeliveryCommand,
		inRecords(acceptedBaselinePath), inWorktree(SpecPath), fmt.Sprint(baselineSpecLimit)))
}

func parseBaselineDelivery(result shell.Result) (baselineDelivery, error) {
	var delivered baselineDelivery
	if result.Exit != 0 {
		return delivered, fmt.Errorf("%s", strings.TrimSpace(result.Stderr))
	}
	if err := json.Unmarshal([]byte(result.Stdout), &delivered); err != nil {
		return delivered, fmt.Errorf("invalid checked spec reference: %w", err)
	}
	if delivered.Path == "" {
		return delivered, fmt.Errorf("checked spec reference has no path")
	}
	return delivered, nil
}

func checkedBaselineDelivery(c wf.Ctx, submission brainstormOut, observation wf.Observation[shell.Result]) (bool, error) {
	result, err := wf.Observed(c, observation)
	if err != nil {
		return false, err
	}
	delivered, err := parseBaselineDelivery(result)
	if err != nil {
		return false, err
	}
	if delivered.Commit != submission.BaselineCommit ||
		delivered.SpecSHA256 != submission.BaselineSpecSHA256 ||
		delivered.SourceSHA256 != baselineDigest(wf.InputOf[DesignInput](c).Goal) ||
		delivered.LaunchBaselineSHA256 != submission.BaselineLaunchSHA256 {
		return false, fmt.Errorf("records/%s and its frozen spec must match the accepted RootBrainstorm commit, source, and launch baseline", acceptedBaselinePath)
	}
	return true, nil
}
