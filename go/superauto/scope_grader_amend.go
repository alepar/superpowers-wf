package superauto

import (
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/bd"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// freeze records the draft tree and the old and new blob bytes before grading.
// commit rechecks the live draft, rebuilds from the recorded blobs and publishes
// the expected branch through a compare-and-swap. verify checks the published
// result before it can release coverage, claims or filing. restore only acts on
// the exact frozen draft and leaves other paths alone.
const frozenAmendGitScript = `set -euo pipefail
mode=$1; parent=$2; pattern=$3; records=$4; digest=$5; messagefile=$6
scope=":(top,glob)$pattern"
die() { echo "frozen amendment: $*" >&2; exit 1; }
checksum() { sha256sum < "$1" | cut -d ' ' -f 1; }
[ "$(git rev-parse --verify "$parent")" = "$parent" ] && [ "$(git cat-file -t "$parent")" = commit ] || die "lastGood is not an exact commit"
branch=$(git symbolic-ref -q HEAD) || die "HEAD is detached"
expected=$8
[ "$branch" = "$expected" ] || die "HEAD does not name the run branch"
head=$(git rev-parse HEAD)
mkdir -p -- "$records"
scratch=$(mktemp -d "$records/.draft.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
private_git() { GIT_INDEX_FILE="$scratch/index" git "$@"; }

# Capture raw file bytes and Git's executable bit without consulting filters
# or the main index. The private index starts at lastGood every time.
capture() {
  local directory
  directory=$(dirname -- "$pattern")
  [ "$(realpath -m -- "$directory")" = "$(realpath -ms -- "$directory")" ] || die "scope directory contains a symbolic link"
  private_git read-tree "$parent"
  private_git ls-files -z -- "$scope" > "$scratch/old-paths"
  while IFS= read -r -d '' spec; do
    private_git update-index --force-remove -- "$spec"
  done < "$scratch/old-paths"
  shopt -s nullglob
  local IFS=
  local spec perms filemode object
  for spec in $pattern; do
    [ -f "$spec" ] && [ ! -L "$spec" ] || die "unsupported draft path: $spec"
    perms=$(stat -c '%a' -- "$spec")
    filemode=100644
    if (( 8#$perms & 0100 )); then filemode=100755; fi
    object=$(git hash-object -w --no-filters -- "$spec")
    private_git update-index --add --cacheinfo "$filemode" "$object" "$spec"
  done
  private_git write-tree
}

# Check the staged scope independently. A third staged value must never
# be discarded by a commit or restore.
check_index() {
  local limit=$1 meta spec approved saved
  git ls-files --unmerged -z -- "$scope" > "$scratch/unmerged"
  [ ! -s "$scratch/unmerged" ] || die "scope has unmerged paths"
  git diff-index --cached --raw --no-abbrev --no-renames -z "$parent" -- "$scope" > "$scratch/staged"
  while IFS= read -r -d '' meta && IFS= read -r -d '' spec; do
    approved=$(git ls-tree "$limit" -- ":(literal)$spec" | cut -f 1 | sed 's/ blob / /')
    saved=$(git ls-files -s -- ":(literal)$spec" | cut -f 1 | sed 's/ 0$//')
    [ "$saved" = "$approved" ] || die "scope has an unapproved staged value: $spec"
  done < "$scratch/staged"
}

freeze_blob() {
  local object=$1 mode=$2 sum
  if [ "$mode" = 000000 ]; then printf ''; return; fi
  git cat-file blob "$object" > "$scratch/blob"
  sum=$(checksum "$scratch/blob")
  mv -f -- "$scratch/blob" "$scratch/packet/blobs/$sum"
  printf '%s' "$sum"
}

write_manifest() {
  local tree=$1 meta spec oldmode newmode oldoid newoid status oldsum newsum
  mkdir -p -- "$scratch/packet/blobs"
  git diff-tree -r --no-commit-id --no-abbrev --no-renames --raw -z "$parent" "$tree" > "$scratch/delta"
  while IFS= read -r -d '' meta && IFS= read -r -d '' spec; do
    read -r oldmode newmode oldoid newoid status <<< "$meta"
    oldmode=$(cut -c 2- <<< "$oldmode")
    oldsum=$(freeze_blob "$oldoid" "$oldmode")
    newsum=$(freeze_blob "$newoid" "$newmode")
    jq -cn --arg path "$spec" --arg status "$status" \
      --arg oldMode "$oldmode" --arg oldSHA256 "$oldsum" \
      --arg newMode "$newmode" --arg newSHA256 "$newsum" \
      '{path:$path, status:$status, oldMode:$oldMode, oldSHA256:$oldSHA256, newMode:$newMode, newSHA256:$newSHA256}'
  done < "$scratch/delta" > "$scratch/entries"
  jq -cs --arg parent "$parent" --arg branch "$branch" --arg tree "$tree" --arg scope "$pattern" \
    '{parent:$parent, branch:$branch, tree:$tree, scope:$scope, entries:sort_by(.path)}' "$scratch/entries" > "$scratch/packet/manifest.json"
}

case "$mode" in
freeze)
  [ "$head" = "$parent" ] || die "HEAD moved before validation"
  tree=$(capture)
  check_index "$tree"
  write_manifest "$tree"
  digest=$(checksum "$scratch/packet/manifest.json")
  packet="$records/$digest"
  if [ ! -d "$packet" ]; then mv -T -- "$scratch/packet" "$packet"; fi
  printf '%s\n' "$digest"
  exit 0 ;;
esac

[[ "$digest" =~ ^[0-9a-f]{64}$ ]] || die "missing manifest digest"
packet="$records/$digest"
manifest="$packet/manifest.json"
[ "$(checksum "$manifest")" = "$digest" ] || die "manifest bytes changed"
jq -e --arg parent "$parent" --arg branch "$branch" --arg scope "$pattern" \
  '.parent==$parent and .branch==$branch and .scope==$scope' "$manifest" > /dev/null || die "manifest belongs to a different parent, branch or scope"
tree=$(jq -er '.tree' "$manifest")
if [ "$mode" = materialize ]; then
  destination=$7
  private_git read-tree "$tree"
  private_git ls-files -z -- "$scope" > "$scratch/paths"
  while IFS= read -r -d '' spec; do
    mkdir -p -- "$(dirname -- "$destination/$spec")"
    git cat-file blob "$tree:$spec" > "$destination/$spec"
  done < "$scratch/paths"
  exit 0
fi
if [ "$mode" = project ]; then
  git -c core.quotePath=false diff --no-ext-diff --no-textconv --no-color --no-renames --full-index --unified=0 "$parent" "$tree" -- "$scope"
  exit 0
fi
live=$(capture)
check_index "$tree"
base_tree=$(git show -s --format=%T "$parent")

if [ "$mode" = restore ]; then
  [ "$head" = "$parent" ] || die "HEAD moved before restore"
  if [ "$live" = "$base_tree" ]; then
    git diff-index --cached --quiet "$parent" -- "$scope" || die "restored scope has staged changes"
    exit 0
  fi
  [ "$live" = "$tree" ] || die "draft changed before restore"
  while IFS= read -r -d '' spec; do
    rm -- "$spec"
    git update-index --force-remove -- "$spec"
  done < <(jq -j '.entries[] | select(.status=="A") | .path, "\u0000"' "$manifest")
  while IFS= read -r -d '' spec; do
    git restore --source="$parent" --staged --worktree -- ":(literal)$spec"
  done < <(jq -j '.entries[] | select(.status!="A") | .path, "\u0000"' "$manifest")
  [ "$(git rev-parse HEAD)" = "$parent" ] && [ "$(capture)" = "$base_tree" ] || die "restore could not be verified"
  git diff-index --cached --quiet "$parent" -- "$scope" || die "restored scope has staged changes"
  exit 0
fi

[ "$mode" = commit ] || [ "$mode" = verify ] || die "invalid operation"
[ "$live" = "$tree" ] || die "draft bytes, path set or mode changed"
[ "$tree" != "$base_tree" ] || die "validated draft has no spec change"
cp -- "$messagefile" "$scratch/message"
message=$(cat -- "$scratch/message")
publication="$packet/published-$(checksum "$scratch/message")"
verify_commit() {
  local commit=$1
  [ "$(git rev-list --parents -n 1 "$commit")" = "$commit $parent" ] &&
    [ "$(git show -s --format=%T "$commit")" = "$tree" ] &&
    [ "$(git log -1 --format=%B "$commit")" = "$message" ] ||
    die "published commit does not match its frozen draft"
}

if [ -f "$publication" ]; then
  read -r commit < "$publication"
  verify_commit "$commit"
elif [ "$mode" = commit ] && [ "$head" = "$parent" ]; then
  private_git read-tree "$parent"
  jq -j '.entries[] | .path, "\u0000", .newMode, "\u0000", .newSHA256, "\u0000"' "$manifest" > "$scratch/changes"
  while IFS= read -r -d '' spec && IFS= read -r -d '' filemode && IFS= read -r -d '' sum; do
    private_git update-index --force-remove -- "$spec"
    if [ "$filemode" = 000000 ]; then continue; fi
    [ "$(checksum "$packet/blobs/$sum")" = "$sum" ] || die "frozen bytes changed: $spec"
    object=$(git hash-object -w --no-filters -- "$packet/blobs/$sum")
    private_git update-index --add --cacheinfo "$filemode" "$object" "$spec"
  done < "$scratch/changes"
  [ "$(private_git write-tree)" = "$tree" ] || die "frozen blob tree mismatch"
  commit=$(git commit-tree "$tree" -p "$parent" -F "$scratch/message")
  verify_commit "$commit"
  printf '%s\n' "$commit" > "$scratch/publication"
  if ! ln -- "$scratch/publication" "$publication"; then
    read -r commit < "$publication"
    verify_commit "$commit"
  fi
else
  die "missing publication receipt for HEAD"
fi

if [ "$head" != "$commit" ]; then
  [ "$mode" = commit ] && [ "$head" = "$parent" ] || die "HEAD does not match the frozen publication"
  [ "$(capture)" = "$tree" ] || die "draft changed before publishing"
  check_index "$tree"
  [ "$(git symbolic-ref -q HEAD)" = "$branch" ] || die "HEAD branch changed before publishing"
  git update-ref "$branch" "$commit" "$parent"
fi

[ "$(git symbolic-ref -q HEAD)" = "$branch" ] && [ "$(git rev-parse HEAD)" = "$commit" ] || die "HEAD moved after publication"
[ "$(capture)" = "$tree" ] || die "published draft changed"
if [ "$mode" = commit ]; then
  check_index "$tree"
  git reset -q "$commit" -- "$scope"
fi
git diff-index --cached --quiet "$commit" -- "$scope" || die "published scope has staged changes"
printf '%s\n' "$commit"`

// The initial AmendChecked result admits this second check. The second
// invocation sees a private copy of both the spec files and the amend record,
// so the frozen packet can only describe files that actually passed validation.
const freezeAmendCandidateScript = `set -euo pipefail
adapter=$1; parent=$2; pattern=$3; records=$4; candidate=$5; amend=$6; root=$7; validator=$8; parser=$9
shift 9
expected=$1; shift
mkdir -p -- "$records"
scratch=$(mktemp -d "$records/.candidate.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
cp -- "$amend" "$scratch/amend.json"
record=$(sha256sum < "$scratch/amend.json" | cut -d ' ' -f 1)
digest=$(bash -c "$adapter" frozen-amend freeze "$parent" "$pattern" "$records" "" "" "" "$expected")
gitdir=$(git rev-parse --absolute-git-dir)
mkdir -- "$scratch/tree"
bash -c "$adapter" frozen-amend materialize "$parent" "$pattern" "$records" "$digest" "" "$scratch/tree" "$expected"
bash -c "$adapter" frozen-amend project "$parent" "$pattern" "$records" "$digest" "" "" "$expected" > "$scratch/diff"
# Full old and new blobs let the common source projector distinguish an
# operative Markdown hunk from a continuation of an unchanged rationale.
sed -nE 's/^index ([a-f0-9]+)\.\.([a-f0-9]+)( [0-7]+)?$/\1\n\2/p' "$scratch/diff" |
  sort -u | sed -E '/^0+$/d' |
  git cat-file --batch-check='%(objectname) %(objecttype) %(objectsize)' |
  awk '$2 == "blob" && $3 <= 1048576 { print $1 }' |
  while IFS= read -r blob; do
    git cat-file blob "$blob" | base64 -w0 > "$scratch/source"
    jq -cn --arg key "$blob" --rawfile value "$scratch/source" '{key:$key,value:$value}'
  done | jq -cs 'from_entries' > "$scratch/blobs"
: > "$scratch/base"
if git cat-file -e "$parent:$root" 2>/dev/null; then
  git show "$parent:$root" > "$scratch/base"
fi
(

  export GIT_DIR="$gitdir" GIT_WORK_TREE="$scratch/tree" GIT_INDEX_FILE="$scratch/validator-index"
  cd -- "$scratch/tree"
  git read-tree "$parent"
  shopt -s nullglob
  set -- "$@" --base "$parent" --amend "$scratch/amend.json" --specs "$root"
  for spec in $pattern; do [ "$spec" = "$root" ] || set -- "$@" "$spec"; done
  bash "$validator" "$@" >&2
)
# The frozen record always has the same path during parsing and replay.
checked="$records/$digest/$record.json"
if [ ! -f "$checked" ]; then
  ln -- "$scratch/amend.json" "$checked" || [ -f "$checked" ]
fi
[ "$(sha256sum < "$checked" | cut -d ' ' -f 1)" = "$record" ]
bash "$parser" --amend "$checked" > "$scratch/plan"
jq -c '.requirements // []' "$checked" > "$scratch/coverage"
jq -cn --arg digest "$digest" --arg record "$record" --arg parent "$parent" \
  --rawfile coverage "$scratch/coverage" --rawfile diff "$scratch/diff" --rawfile base "$scratch/base" --slurpfile plan "$scratch/plan" \
  --slurpfile blobs "$scratch/blobs" --slurpfile manifest "$records/$digest/manifest.json" \
  '{digest:$digest, record:$record, parent:$parent, coverage:($coverage|rtrimstr("\n")), diff:$diff, base:$base,
    plan:$plan[0], blobs:$blobs[0], paths:$manifest[0].entries}' > "$scratch/candidate.json"
mv -fT -- "$scratch/candidate.json" "$candidate"`

const verifyAmendPublicationScript = `set -euo pipefail
adapter=$1; parent=$2; pattern=$3; records=$4; action=$5
digest=$6; messagefile=$7; record=$8; source=$9
shift 9
expected=$1
checked="$records/$digest/$record.json"
[ "$(sha256sum < "$checked" | cut -d ' ' -f 1)" = "$record" ] || { echo "frozen amend record changed" >&2; exit 1; }
[ "$(sha256sum < "$source" | cut -d ' ' -f 1)" = "$record" ] || { echo "live amend record changed after validation" >&2; exit 1; }
bash -c "$adapter" frozen-amend "$action" "$parent" "$pattern" "$records" "$digest" "$messagefile" "" "$expected"`

const (
	frozenAmendDirectory   = "{amendRecordStem}-scope"
	frozenAmendCandidate   = frozenAmendDirectory + "/current.json"
	frozenAmendPublication = frozenAmendDirectory + "/publication.json"
	frozenAmendBranch      = "refs/heads/" + topSkillBranchPrefix + "{slug}"
)

type AmendScopeFreeze struct{}
type AmendScopeCandidate struct{}
type AmendScopeGrade struct{}
type AmendScopeSettle struct{}
type AmendScopePublished struct{}
type AmendScopeRestored struct{}

type frozenAmendCandidateOut struct {
	Digest   string            `json:"digest"`
	Record   string            `json:"record"`
	Parent   string            `json:"parent"`
	Coverage string            `json:"coverage"`
	Diff     string            `json:"diff"`
	Base     string            `json:"base"`
	Blobs    map[string][]byte `json:"blobs,omitempty"`
	Paths    []frozenAmendPath `json:"paths,omitempty"`
	Plan     BeadPlan          `json:"plan"`
}

type frozenAmendPath struct {
	Path      string `json:"path"`
	Status    string `json:"status"`
	OldMode   string `json:"oldMode"`
	NewMode   string `json:"newMode"`
	OldSHA256 string `json:"oldSHA256"`
	NewSHA256 string `json:"newSHA256"`
}

type frozenAmendPublicationOut struct {
	Digest  string `json:"digest"`
	Record  string `json:"record"`
	Message string `json:"message"`
	Head    string `json:"head"`
}

type frozenAmendDecision struct {
	Route   string `json:"route"`
	Message string `json:"message"`
	Reason  string `json:"reason"`
}

func checkFrozenAmendBaseline(draft frozenAmendCandidateOut, root string) error {
	baseline := baselineLaunchIdentity(draft.Base)
	if baseline == "" {
		return nil
	}
	for _, entry := range draft.Paths {
		if entry.Path != root {
			continue
		}
		if entry.OldSHA256 != baselineDigest(draft.Base) || entry.NewSHA256 == "" {
			return errors.New("proposed amendment removes or replaces the accepted launch baseline")
		}
		for _, blob := range draft.Blobs {
			if baselineDigest(string(blob)) == entry.NewSHA256 {
				if baselineLaunchIdentity(string(blob)) != baseline {
					return fmt.Errorf("proposed amendment changes the accepted launch baseline; the lines that differ from it: %s",
						strings.Join(baselineMovedLines(draft.Base, string(blob)), "; "))
				}
				return nil
			}
		}
		return errors.New("proposed amendment has no verified root spec bytes")
	}
	return nil
}

func frozenAmendScopeRequest(original string, in RedesignInput, frozen frozenAmendCandidateOut, draft AmendDraft) ScopeGradeInput {
	binding, _ := json.Marshal(struct {
		Manifest  string
		Record    string
		Coverage  string
		Plan      BeadPlan
		Claimed   []string
		Deferrals []fixDeferral
		Conflict  *ConflictAmendment
	}{frozen.Digest, frozen.Record, frozen.Coverage, frozen.Plan, draft.Claimed, draft.Deferrals, in.Conflict})
	req := ScopeGradeInput{
		Checkpoint: "amendment", Head: frozen.Parent, Binding: scopeGradeDigest(binding),
		PersonRequest: original,
		Baseline:      scopeGradeBaselineIndex(frozen.Base, original),
	}
	req.Current.Diff, req.UnresolvedIDs = frozenAmendHunks(frozen)
	for _, hunk := range req.Current.Diff {
		req.Mechanisms = append(req.Mechanisms, ScopeGradeMechanism{ID: hunk.ID, HunkIDs: []string{hunk.ID}})
	}
	ids := make(map[string]string, len(frozen.Plan.Items))
	for _, item := range frozen.Plan.Items {
		ids[item.Title] = amendWorkID(item.Title)
	}
	// A JSON record names its work items W<n> and gives each its files and
	// covers as fields (sw-xjwn); a plan from a line record reads as before.
	work := map[string]amendPlanWork{}
	for _, w := range frozen.Plan.Work {
		ids[w.Title] = "amend-work-" + w.ID
		work[w.Title] = w
	}
	for _, item := range frozen.Plan.Items {
		if w, ok := work[item.Title]; ok {
			id := ids[item.Title]
			grade := ScopeGradeWork{ID: id, TaskID: id, Operation: item.Title, Behavior: w.Description, Paths: w.Files,
				FindingIDs: w.Covers, Owner: workParent(item, in), CheckStatus: "unverified"}
			if frozenAmendRationale(item.Title) || frozenAmendRationale(w.Description) {
				grade.Operation, grade.Behavior = "Amendment work item", ""
				req.UnresolvedIDs = append(req.UnresolvedIDs, id)
			}
			for _, title := range item.BlockedBy {
				if blocker := ids[title]; blocker == "" {
					req.UnresolvedIDs = append(req.UnresolvedIDs, id)
				} else {
					grade.BlockedBy = append(grade.BlockedBy, blocker)
				}
			}
			req.Next = append(req.Next, grade)
			req.Mechanisms = append(req.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
			continue
		}
		id := ids[item.Title]
		fields := strings.Split(item.Description, " | ")
		work := ScopeGradeWork{ID: id, TaskID: id, Operation: "Amendment work item", Owner: workParent(item, in), CheckStatus: "unverified"}
		if len(fields) >= 3 && !frozenAmendRationale(item.Title) && !frozenAmendRationale(fields[0]) {
			work.Operation = item.Title
			work.Behavior = fields[0]
			for path := range strings.SplitSeq(strings.TrimPrefix(fields[1], "files: "), ",") {
				if path = strings.TrimSpace(strings.Trim(path, "`")); path != "" {
					work.Paths = append(work.Paths, path)
				}
			}
			for _, field := range fields[2:] {
				if covers, ok := strings.CutPrefix(strings.TrimSpace(field), "covers:"); ok {
					// covers: is a list of open item IDs (sw-nnj7); a
					// malformed one leaves the item unresolved, never a key.
					ids, err := parseItemIDList(covers)
					if err != nil {
						req.UnresolvedIDs = append(req.UnresolvedIDs, id)
					}
					work.FindingIDs = append(work.FindingIDs, ids...)
				}
			}
		} else {
			req.UnresolvedIDs = append(req.UnresolvedIDs, id)
		}
		for _, title := range item.BlockedBy {
			blocker := ids[title]
			if blocker == "" {
				req.UnresolvedIDs = append(req.UnresolvedIDs, id)
			} else {
				work.BlockedBy = append(work.BlockedBy, blocker)
			}
		}
		// Supersedes and leaf extension endpoints change the effective operation,
		// so expose them separately from the work item's behavioral description.
		req.Next = append(req.Next, work)
		req.Mechanisms = append(req.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
	}
	for _, replacement := range frozen.Plan.Supersedes {
		id := "amend-supersede-" + scopeGradeDigest([]byte(replacement.Old))[:16]
		req.Next = append(req.Next, ScopeGradeWork{ID: id, TaskID: ids[replacement.Replacement],
			Operation: "Supersede " + replacement.Old, Owner: in.EpicID, BlockedBy: []string{ids[replacement.Replacement]}})
		req.Mechanisms = append(req.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
	}
	for _, extension := range frozen.Plan.Extends {
		id := "amend-extend-" + scopeGradeDigest([]byte(extension.Work + "\x00" + extension.Leaf))[:16]
		req.Next = append(req.Next, ScopeGradeWork{ID: id, TaskID: ids[extension.Work], Operation: "Extend " + extension.Leaf,
			Owner: in.EpicID, BlockedBy: []string{ids[extension.Work]}})
		req.Mechanisms = append(req.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
	}
	return req
}

// Text edits use the common blob-aware projector. An amendment changes the
// run's design specs, so their markdown is projected as spec text, as a design
// spec edit is (r3-sol: sections under the spec's own headings were read as
// unknown prose and all eleven hunks were held as unprojected). A known mode
// change or empty file has no text hunk, so its checked manifest supplies the
// operation.
func frozenAmendHunks(frozen frozenAmendCandidateOut) ([]ScopeGradeHunk, []string) {
	hunks, incomplete := topScopeHunksWith(amendSourceLines, frozen.Diff, frozen.Blobs)
	emptyBlob := scopeGradeDigest(nil)
	for _, file := range frozen.Paths {
		if file.OldSHA256 != file.NewSHA256 && file.OldSHA256 != emptyBlob && file.NewSHA256 != emptyBlob {
			continue
		}
		gitHeader := "diff --git a/" + file.Path + " b/" + file.Path
		fileID := "file:" + topScopeDigest(gitHeader)[:20]
		if !slices.Contains(incomplete, fileID) {
			continue
		}
		// A nonempty-to-empty content edit has a normal text hunk. Only
		// pure mode changes and empty additions/deletions belong here.
		if file.OldSHA256 != file.NewSHA256 && file.OldSHA256 != "" && file.NewSHA256 != "" {
			continue
		}
		status := "mode changed"
		switch file.Status {
		case "A":
			status = "added"
		case "D":
			status = "deleted"
		}
		hunks = append(hunks, ScopeGradeHunk{
			ID:   "amend-path-" + scopeGradeDigest([]byte(frozen.Digest + "\x00" + file.Path))[:16],
			Path: file.Path, Status: status, Category: "product",
			Behavior: fmt.Sprintf("File mode %s to %s", file.OldMode, file.NewMode),
		})
		incomplete = slices.DeleteFunc(incomplete, func(id string) bool { return id == fileID })
	}
	return hunks, incomplete
}

func amendSourceLines(name string, data []byte) []scopeSourceLine {
	if strings.HasSuffix(name, ".md") && strings.HasPrefix(name, "docs/superpowers/specs/") {
		return scopeDesignSpecLines(data)
	}
	return scopeReviewSourceLines(name, data)
}

// Obvious author rationale cannot serve as an operative requirement. If a
// hunk or proposed operation mixes it with behavior, withhold the entire unit
// until a distinct behavior span can be projected without guessing.
func frozenAmendRationale(s string) bool {
	text := strings.ToLower(strings.TrimLeft(s, "#>*- "))
	for _, prefix := range []string{"rationale", "why ", "reason:", "trade-off", "tradeoff", "alternative", "author note", "design note", "pros:", "cons:"} {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	for _, phrase := range []string{" because ", " in order to ", " we chose ", " is better ", "<!--"} {
		if strings.Contains(text, phrase) {
			return true
		}
	}
	return false
}

const persistAmendPublicationScript = `set -euo pipefail
verify=$1; adapter=$2; parent=$3; pattern=$4; records=$5
digest=$6; record=$7; source=$8; publication=$9
shift 9
expected=$1
scratch=$(mktemp -d "$records/.publication.XXXXXXXX")
trap 'rm -rf -- "$scratch"' EXIT
base64 -d > "$scratch/message"
head=$(bash -c "$verify" verify-amend "$adapter" "$parent" "$pattern" "$records" commit "$digest" "$scratch/message" "$record" "$source" "$expected")
jq -cn --arg digest "$digest" --arg record "$record" --rawfile message "$scratch/message" --arg head "$head" \
  '{digest:$digest, record:$record, message:$message, head:$head}' > "$scratch/publication"
mv -fT -- "$scratch/publication" "$publication"`

const recheckAmendPublicationScript = `set -euo pipefail
verify=$1; adapter=$2; parent=$3; pattern=$4; records=$5; publication=$6; source=$7; expected=$8
digest=$(jq -er '.digest' "$publication")
record=$(jq -er '.record' "$publication")
messagefile=$(mktemp "$records/.publication-message.XXXXXXXX")
trap 'rm -f -- "$messagefile"' EXIT
jq -je '.message | strings' "$publication" > "$messagefile"
head=$(bash -c "$verify" verify-amend "$adapter" "$parent" "$pattern" "$records" verify "$digest" "$messagefile" "$record" "$source" "$expected")
[ "$head" = "$(jq -er '.head' "$publication")" ]
cat -- "$publication"`

const restoreFrozenAmendmentScript = `set -euo pipefail
verify=$1; adapter=$2; parent=$3; pattern=$4; records=$5
digest=$6; record=$7; source=$8; rejects=$9
shift 9
reason=$1; expected=$2
bash -c "$verify" verify-amend "$adapter" "$parent" "$pattern" "$records" restore "$digest" "" "$record" "$source" "$expected"
if [ -n "$reason" ]; then printf '%s\n' "$reason" > "$rejects"; fi`

type AmendScopeFiling struct{}
type AmendScopeWiring struct{}

func sameAmendPlan(a, b BeadPlan) bool {
	return slices.EqualFunc(a.Items, b.Items, func(a, b WorkItem) bool {
		return designGraphDigest(a) == designGraphDigest(b)
	}) && slices.Equal(a.Supersedes, b.Supersedes) && slices.Equal(a.Extends, b.Extends)
}

// checkFrozenAmendTasks checks the cycle's filed tasks against the checked
// plan. A filed task the plan names must be the one the plan checked; a
// filed task the plan does not name was filed by an earlier attempt of this
// cycle (a route-back re-amends the same cycle), was checked then, and stays
// accounted for as already filed. r3-sol rewind8 (seq 2671): a route-back
// attempt that filed no new work refused the first attempt's three tasks and
// the design stopped.
func checkFrozenAmendTasks(plan BeadPlan, existing []bd.Issue, in RedesignInput, required bool, revised ...map[string]bool) error {
	seen := make(map[string]bool, len(existing))
	for _, bead := range existing {
		named := slices.ContainsFunc(plan.Items, func(item WorkItem) bool {
			return item.Title == bead.Title && workParent(item, in) == bead.Parent
		})
		if !named {
			continue
		}
		i := slices.IndexFunc(plan.Items, func(item WorkItem) bool {
			return item.Title == bead.Title && workParent(item, in) == bead.Parent && item.Description == bead.Description
		})
		if (i < 0 && (len(revised) == 0 || !revised[0][bead.ID])) || seen[bead.Title] {
			return fmt.Errorf("amendment filing differs from its checked plan at task %s", bead.ID)
		}
		seen[bead.Title] = true
	}
	if required && len(seen) != len(plan.Items) {
		return errors.New("a checked amendment task is missing after filing")
	}
	return nil
}

// amendWireCorrection is the bounded correction that approved scope redirects
// at the amendment-wiring checkpoint apply to the mechanical wiring. A
// replaced item keeps its tracker operation and narrows its target task with
// the grader's replacement and direct check; a deferred item is left out.
// The wiring is derived from tasks the run already filed, so the correction
// is applied in place and regraded instead of stopping the run (sw-9mpv).
type amendWireCorrection struct {
	Receipts []string                      `json:"receipts,omitempty"`
	Narrowed map[string]amendWireNarrowing `json:"narrowed,omitempty"`
	Deferred []string                      `json:"deferred,omitempty"`
	// The filing checkpoint's return (sw-lwhe). Return is what the regrade
	// after a partition that could not be applied carries to the grader;
	// ReturnOf is the candidate it was returned for (once per cycle).
	// Unapplied is the candidate whose partition could not be applied, and
	// Why the reason; once the return is spent the run proceeds with the
	// candidate and records the grader's asks as open.
	Return    *ScopeGradeReturn `json:"return,omitempty"`
	ReturnOf  string            `json:"returnOf,omitempty"`
	Unapplied string            `json:"unapplied,omitempty"`
	Why       string            `json:"why,omitempty"`
}

type amendWireNarrowing struct {
	Replacement string `json:"replacement"`
	DirectCheck string `json:"directCheck"`
}

func (k amendWireCorrection) empty() bool { return len(k.Receipts) == 0 }

func amendWireID(kind, target, endpoint string) string {
	return "amend-wire-" + scopeGradeDigest([]byte(kind + "\x00" + target + "\x00" + endpoint))[:16]
}

// amendWireNote is the scope correction recorded on a narrowed task.
func amendWireNote(n amendWireNarrowing) string {
	return "Scope correction (amendment wiring): " + n.Replacement + "\nDirect check: " + n.DirectCheck
}

// correctAmendWiring folds an approved redirect into the prior correction. The
// partition must account for every graded wiring item exactly once, and each
// replaced item needs a bounded replacement and a direct check.
func correctAmendWiring(prior amendWireCorrection, request ScopeGradeInput, receipt ScopeGradeReceipt) (amendWireCorrection, error) {
	return correctAmendPartition("amendment wiring", prior, request, receipt)
}

// correctAmendPartition folds an approved redirect at an amendment checkpoint
// (label) into the prior correction.
func correctAmendPartition(label string, prior amendWireCorrection, request ScopeGradeInput, receipt ScopeGradeReceipt) (amendWireCorrection, error) {
	p := receipt.Partition
	if receipt.Route != "redirect" || p == nil {
		return prior, errors.New(label + " redirect carries no partition")
	}
	if slices.Contains(prior.Receipts, receipt.CandidateID) {
		return prior, errors.New(label + " redirect repeats an applied correction")
	}
	placed, err := resolveAmendPartition(label, request, *p)
	if err != nil {
		return prior, err
	}
	next := amendWireCorrection{Receipts: append(slices.Clone(prior.Receipts), receipt.CandidateID),
		Narrowed: map[string]amendWireNarrowing{}, Deferred: slices.Clone(prior.Deferred)}
	for id, n := range prior.Narrowed {
		next.Narrowed[id] = n
	}
	grouped := map[string]amendWireNarrowing{}
	for _, group := range p.Groups {
		for _, name := range group.Replaced {
			ids, _ := resolveAmendName(request, name)
			for _, id := range ids {
				grouped[id] = amendWireNarrowing{Replacement: group.Replacement, DirectCheck: group.DirectCheck}
			}
		}
	}
	pending := map[string]bool{}
	for _, work := range request.Next {
		pending[work.ID] = true
	}
	for _, work := range request.Next {
		id := work.ID
		bucket, ok := placed[id]
		if !ok {
			continue
		}
		delete(pending, id)
		switch bucket {
		case "replaced":
			n, ok := grouped[id]
			if !ok {
				n = amendWireNarrowing{Replacement: p.Replacement, DirectCheck: p.DirectCheck}
			}
			n.Replacement, n.DirectCheck = strings.TrimSpace(n.Replacement), strings.TrimSpace(n.DirectCheck)
			if n.Replacement == "" || n.DirectCheck == "" {
				return prior, fmt.Errorf("%s replacement for %s has no bounded operation or direct check", label, id)
			}
			next.Narrowed[id] = n
		case "deferred":
			delete(next.Narrowed, id)
			next.Deferred = append(next.Deferred, id)
		}
	}
	if len(pending) != 0 {
		return prior, fmt.Errorf("%s partition leaves %s unaccounted for", label, strings.Join(sortedKeys(pending), ", "))
	}
	slices.Sort(next.Deferred)
	next.Deferred = slices.Compact(next.Deferred)
	return next, nil
}

// resolveAmendPartition places each graded item of request in the bucket
// the partition names it in. The grader is asked to place every operation ID
// and finding ID (scope-grader-prompt.md), so a name resolves mechanically,
// with no judgement of its content (sw-lwhe): an item's own ID, or a finding
// ID exactly one item carries. A finding several items carry names no single
// item and places nothing.
// Naming an item again in the same bucket is the same placement; naming it
// in two buckets is a fault.
func resolveAmendPartition(label string, request ScopeGradeInput, p ScopeGradePartition) (map[string]string, error) {
	placed := map[string]string{}
	for _, bucket := range []struct {
		name  string
		names []string
	}{{"kept", p.Kept}, {"replaced", p.Replaced}, {"deferred", p.Deferred}} {
		for _, name := range bucket.names {
			ids, ok := resolveAmendName(request, name)
			if !ok {
				return nil, fmt.Errorf("%s partition names %s, which is not a graded item", label, name)
			}
			for _, id := range ids {
				if prior, seen := placed[id]; seen && prior != bucket.name {
					return nil, fmt.Errorf("%s partition places %s both %s and %s", label, id, prior, bucket.name)
				}
				placed[id] = bucket.name
			}
		}
	}
	return placed, nil
}

// resolveAmendName is the graded items a partition name stands for; ok is
// false when it stands for none it may name.
func resolveAmendName(request ScopeGradeInput, name string) ([]string, bool) {
	var owners []string
	for _, work := range request.Next {
		if work.ID == name {
			return []string{work.ID}, true
		}
		if slices.Contains(work.FindingIDs, name) {
			owners = append(owners, work.ID)
		}
	}
	switch len(owners) {
	case 0:
		return nil, false
	case 1:
		return owners, true
	}
	return nil, true
}

// amendGradedItems are the names a partition at an amendment checkpoint may
// use for its items: their IDs.
func amendGradedItems(request ScopeGradeInput) []string {
	var ids []string
	for _, work := range request.Next {
		ids = append(ids, work.ID)
	}
	slices.Sort(ids)
	return ids
}

// withoutDeferredWiring drops deferred items from the wiring the run writes.
func withoutDeferredWiring(w beadWiring, k amendWireCorrection) beadWiring {
	if len(k.Deferred) == 0 {
		return w
	}
	deferred := func(id string) bool { return slices.Contains(k.Deferred, id) }
	w.Deps = slices.DeleteFunc(slices.Clone(w.Deps), func(d beadDep) bool { return deferred(amendWireID("Add dependency", d.WorkID, d.BlockerID)) })
	w.Unblock = slices.DeleteFunc(slices.Clone(w.Unblock), func(d beadDep) bool {
		return deferred(amendWireID("Remove stale dependency", d.WorkID, d.BlockerID))
	})
	w.Supersedes = slices.DeleteFunc(slices.Clone(w.Supersedes), func(r beadReplacement) bool {
		return deferred(amendWireID("Supersede task", r.Old, r.Replacement))
	})
	w.Facts = slices.DeleteFunc(slices.Clone(w.Facts), func(f beadFacts) bool { return deferred(amendWireID("Publish task allocation", f.ID, "")) })
	return w
}

// amendWireNarrowings are the task notes the correction writes, by target task.
func amendWireNarrowings(request ScopeGradeInput, k amendWireCorrection) map[string][]string {
	out := map[string][]string{}
	for _, work := range request.Next {
		if n, ok := k.Narrowed[work.ID]; ok {
			out[work.TaskID] = append(out[work.TaskID], amendWireNote(n))
		}
	}
	return out
}

func frozenAmendWiringRequest(original string, in RedesignInput, draft frozenAmendCandidateOut, head string, wiring beadWiring, correction amendWireCorrection) ScopeGradeInput {
	binding := designGraphDigest(struct {
		Manifest string
		Record   string
		Wiring   beadWiring
	}{draft.Digest, draft.Record, wiring})
	if !correction.empty() {
		binding = designGraphDigest(struct {
			Manifest   string
			Record     string
			Wiring     beadWiring
			Correction amendWireCorrection
		}{draft.Digest, draft.Record, wiring, correction})
	}
	request := ScopeGradeInput{Checkpoint: "amendment-wiring", Head: head, PersonRequest: original, Binding: binding}
	add := func(kind, target, endpoint, behavior string) {
		id := amendWireID(kind, target, endpoint)
		if slices.Contains(correction.Deferred, id) {
			return
		}
		work := ScopeGradeWork{ID: id, TaskID: target, Operation: kind, Behavior: behavior, Owner: in.EpicID, CheckStatus: "unverified"}
		if n, ok := correction.Narrowed[id]; ok {
			work.Behavior = strings.TrimSpace(behavior + "\n" + amendWireNote(n))
			work.Expected = n.DirectCheck
		}
		if endpoint != "" {
			work.BlockedBy = []string{endpoint}
		}
		request.Next = append(request.Next, work)
		request.Mechanisms = append(request.Mechanisms, ScopeGradeMechanism{ID: id, TaskIDs: []string{id}})
	}
	for _, dep := range wiring.Deps {
		add("Add dependency", dep.WorkID, dep.BlockerID, dep.Blocker)
	}
	for _, dep := range wiring.Unblock {
		add("Remove stale dependency", dep.WorkID, dep.BlockerID, dep.Blocker)
	}
	for _, swap := range wiring.Supersedes {
		add("Supersede task", swap.Old, swap.Replacement, "")
	}
	for _, facts := range wiring.Facts {
		add("Publish task allocation", facts.ID, "", strings.Join(facts.Owns, ", "))
	}
	return request
}

// The note is appended once: a replay finds it already present.
const amendWireNoteScript = `set -euo pipefail
id=$1; note=$2
notes=$(bd show "$id" --json | jq -r 'if type == "array" then .[0] else . end | .notes // ""')
case "$notes" in *"$note"*) exit 0;; esac
bd update "$id" --append-notes "$note" >/dev/null`

func amendWireNoteEffect(key wf.Key, id, note string) wf.Effect {
	return shell.Effect(key, shell.Run("bash", "-c", amendWireNoteScript, "amend-wire-note", id, note).InTemplate(wf.Template("{workdir}")))
}

const publishFrozenAmendCoverageScript = `set -euo pipefail
recheck=$1; publish=$2; verify=$3; adapter=$4; parent=$5; pattern=$6; records=$7; publication=$8; source=$9
shift 9
expected=$1; shift
bash -c "$recheck" check-amend-publication "$verify" "$adapter" "$parent" "$pattern" "$records" "$publication" "$source" "$expected" >/dev/null
exec bash -c "$publish" review-coverage "$@"`

func frozenAmendCoverageEffect(digest string, entries []coverageDisposition, previewDigest string) wf.Effect {
	raw, _ := json.Marshal(entries)
	return shell.Effect(wf.KeyWith("review-coverage", "amend-frozen", wf.Template("{loop}"), wf.Template("{cycle}"), wf.Template("{lastGood}")),
		shell.RunWith("bash", "-c", publishFrozenAmendCoverageScript, "publish-frozen-amend-coverage",
			recheckAmendPublicationScript, amendCoverageCommitScript, verifyAmendPublicationScript, frozenAmendGitScript,
			wf.Template("{lastGood}"), wf.Template(amendSpecPathspec), effectRecordPath(frozenAmendDirectory),
			effectRecordPath(frozenAmendPublication), effectRecordPath(amendScopedPath), wf.Template(frozenAmendBranch),
			effectRecordPath(reviewCoverageDir+"/amend-{loop}-{cycle}-{lastGood}.json"), wf.Template(amendSpecCommitKey), digest,
			effectRecordPath(amendCoverageProposalPath), previewDigest).
			WithStdin(base64.StdEncoding.EncodeToString(append(raw, '\n'))).InTemplate(wf.Template("{integrationWorktree}")))
}

type AmendScopeClaimReady struct{}
type AmendScopeFileApply struct{}
type AmendScopeWireApply struct{}
type AmendScopeWireRedirect struct{}
type AmendScopeFileRedirect struct{}

// amendFileCorrection is what approved scope redirects at the amendment-filing
// checkpoint apply to the plan before any task is filed: a replaced item is
// filed narrowed with the grader's replacement and direct check, a deferred
// item or line is not filed. The corrected plan is a new candidate and is
// regraded (spw-km11, sw-cl86).
type amendFileCorrection amendWireCorrection

func (k amendFileCorrection) empty() bool { return len(k.Receipts) == 0 }

func correctAmendFiling(prior amendFileCorrection, request ScopeGradeInput, receipt ScopeGradeReceipt) (amendFileCorrection, error) {
	next, err := correctAmendPartition("amendment filing", amendWireCorrection(prior), request, receipt)
	return amendFileCorrection(next), err
}

func amendWorkID(title string) string { return "amend-work-" + scopeGradeDigest([]byte(title))[:16] }

// correctedAmendPlan applies the filing correction. A narrowed item carries
// the correction as its own description field, so the item's behavior, files
// and covers fields keep their meaning.
func correctedAmendPlan(plan BeadPlan, k amendFileCorrection) BeadPlan {
	if k.empty() {
		return plan
	}
	deferred := func(id string) bool { return slices.Contains(k.Deferred, id) }
	out := BeadPlan{}
	dropped := map[string]bool{}
	for _, item := range plan.Items {
		id := amendWorkID(item.Title)
		if deferred(id) {
			dropped[item.Title] = true
			continue
		}
		if n, ok := k.Narrowed[id]; ok {
			item.Description = strings.TrimSpace(item.Description) + " | scope correction: " + strings.Join(strings.Fields(n.Replacement), " ") +
				"; direct check: " + strings.Join(strings.Fields(n.DirectCheck), " ")
		}
		out.Items = append(out.Items, item)
	}
	for _, r := range plan.Supersedes {
		if !dropped[r.Replacement] && !deferred("amend-supersede-"+scopeGradeDigest([]byte(r.Old))[:16]) {
			out.Supersedes = append(out.Supersedes, r)
		}
	}
	for _, e := range plan.Extends {
		if !dropped[e.Work] && !deferred("amend-extend-"+scopeGradeDigest([]byte(e.Work + "\x00" + e.Leaf))[:16]) {
			out.Extends = append(out.Extends, e)
		}
	}
	for i := range out.Items {
		out.Items[i].BlockedBy = slices.DeleteFunc(slices.Clone(out.Items[i].BlockedBy), func(title string) bool { return dropped[title] })
	}
	return out
}

// amendFilingRequest is the filing checkpoint's request for a plan. The diff
// was graded at the amendment checkpoint; its gaps are recorded there, not
// again on the filed work.
func amendFilingRequest(original string, in RedesignInput, frozen frozenAmendCandidateOut, draft AmendDraft, head string, plan BeadPlan) ScopeGradeInput {
	candidate := frozen
	candidate.Plan = plan
	request := frozenAmendScopeRequest(original, in, candidate, draft)
	request.Checkpoint = "amendment-filing"
	request.Head = head
	request.Current = ScopeGradeCurrent{}
	request.Mechanisms = slices.DeleteFunc(request.Mechanisms, func(m ScopeGradeMechanism) bool { return len(m.HunkIDs) != 0 })
	_, diffGaps := frozenAmendHunks(candidate)
	request.UnresolvedIDs = slices.DeleteFunc(request.UnresolvedIDs, func(id string) bool { return slices.Contains(diffGaps, id) })
	return request
}

// amendRevision is a revision note for a task an earlier attempt filed.
type amendRevision struct {
	ID   string `json:"id"`
	Note string `json:"note"`
}

func amendRevisedIDs(notes []amendRevision) map[string]bool {
	ids := map[string]bool{}
	for _, n := range notes {
		ids[n.ID] = true
	}
	return ids
}

// reviseFiledAmendTasks reads a plan item that names a task an earlier
// attempt of this cycle filed (same title and parent) with a new description
// as a revision of that task, never a refusal (vision, sw-cl86): an open,
// unclaimed task takes the revision as a note on it; a claimed or started
// task is superseded by a revised task, filed under the item's title with
// "(revised)" and linked by a supersedes line, and the plan's other items
// consume the revised task.
func reviseFiledAmendTasks(plan BeadPlan, existing []bd.Issue, claimed func(string) bool, in RedesignInput) (BeadPlan, []amendRevision) {
	out := plan
	out.Items = slices.Clone(plan.Items)
	var notes []amendRevision
	renamed := map[string]string{}
	for i, item := range out.Items {
		at := slices.IndexFunc(existing, func(b bd.Issue) bool { return b.Title == item.Title && b.Parent == workParent(item, in) })
		if at < 0 || existing[at].Description == item.Description {
			continue
		}
		bead := existing[at]
		if (bead.Status == bd.Open || bead.Status == "") && !claimed(bead.ID) {
			notes = append(notes, amendRevision{ID: bead.ID, Note: "Revised by a later amendment attempt of this cycle; the task now reads:\n" + item.Description})
			continue
		}
		title := item.Title + " (revised)"
		renamed[item.Title] = title
		out.Items[i].Title = title
		out.Supersedes = append(slices.Clone(out.Supersedes), beadReplacement{Old: bead.ID, Replacement: title})
	}
	if len(renamed) != 0 {
		for i := range out.Items {
			blockers := slices.Clone(out.Items[i].BlockedBy)
			for j, title := range blockers {
				if to, ok := renamed[title]; ok {
					blockers[j] = to
				}
			}
			out.Items[i].BlockedBy = blockers
		}
	}
	return out, notes
}

// baselineMovedLines names the launch-baseline lines a spec edit moved: each
// accepted line it dropped or changed ("-") and each line it added ("+").
// The reason states only what moved (sw-65vl).
func baselineMovedLines(accepted, edited string) []string {
	text := func(spec string) []string {
		var out []string
		for _, row := range requirementBaselineRows(spec) {
			out = append(out, row.ID+" "+row.Text)
		}
		return out
	}
	before, after := text(accepted), text(edited)
	var moved []string
	for _, line := range before {
		if !slices.Contains(after, line) {
			moved = append(moved, "- "+line)
		}
	}
	for _, line := range after {
		if !slices.Contains(before, line) {
			moved = append(moved, "+ "+line)
		}
	}
	if len(moved) == 0 {
		moved = []string{"the baseline section's text or order"}
	}
	return moved
}
