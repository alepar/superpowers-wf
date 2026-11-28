package superauto

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// A local level set aside (DescendSpent) may already have children: its
// decomposition agent files them itself, and it may have blocked or spent its
// attempts midway. They are open tasks labelled for the root, so bd ready,
// which the code phase dispatches from, offers them, from a decomposition
// nobody finished or reviewed. The set-aside parks them with the run's one
// park helper (parkBeadEffect: bd status deferred, the run's marker, the
// cause in the notes, a record in parked.json), so every reader of parked
// work (report-status, readiness, the report) names them and the run ends
// not ready.
//
// Owns: which beads a set-aside level leaves, and the park of each.
// Does not: write to the level's own bead, touch a bead someone holds, or
// un-park (a person who finishes the level's design brings them back with
// `bd update <id> --status open`).

// levelLeft is what a set-aside level leaves under it.
type levelLeft struct {
	// Park lists the open, unassigned work beads under the level, at any
	// depth, and those of Unresolved: the run parks them.
	Park []string
	// Held lists the beads under the level that someone holds (in progress,
	// or open and assigned): they are never parked, only named.
	Held []string
	// Unresolved lists the open, unassigned work beads whose parent chain
	// could not be followed to the level or to a bead with no parent (a
	// parent the tracker no longer has, or a chain that does not end). They
	// are parked with the level's own: see levelChildrenLeft.
	Unresolved []string
}

// String is the levelLeft part of the set-aside's gap line.
func (l levelLeft) String() string {
	if len(l.Park) == 0 && len(l.Held) == 0 {
		return "no child was filed under it, so none of its work is scheduled"
	}
	var parts []string
	if under := slices.DeleteFunc(slices.Clone(l.Park), func(id string) bool { return slices.Contains(l.Unresolved, id) }); len(under) > 0 {
		parts = append(parts, "children filed before the level was left unfinished, deferred: "+strings.Join(under, ", "))
	}
	if len(l.Unresolved) > 0 {
		parts = append(parts, "deferred with them, because the tracker could not place them inside or outside the level (a parent is missing): "+strings.Join(l.Unresolved, ", "))
	}
	if len(l.Held) > 0 {
		parts = append(parts, "in progress, not deferred: "+strings.Join(l.Held, ", "))
	}
	return strings.Join(parts, "; ")
}

// levelAncestorsScript prints, for root $1, the beads that the root's
// labelled tree names as a parent but does not list: an intermediate epic
// that lost the root's label drops out of the label-filtered list, and the
// beads under it then have a parent nothing in that list places. Each such
// parent is read from bd itself, and its parents in turn, until every chain
// ends in a listed bead or a bead with no parent (the same walk through bd,
// parent by parent, as the kept-bead scripts' in_tree). The output is a JSON
// array of {id, parent}, or {id, missing: true} for a parent bd no longer
// has; any other failed read fails the script. 64 rounds bound the walk.
const levelAncestorsScript = `set -euo pipefail
rows=$(mktemp) anc=$(mktemp) err=$(mktemp)
trap 'rm -f "$rows" "$anc" "$err"' EXIT
bd list --label "sp:$1" --all --json --limit 0 > "$rows"
: > "$anc"
n=0
while [ "$n" -lt 64 ]; do
  n=$((n + 1))
  todo=$(jq -n -r --slurpfile rows "$rows" --slurpfile anc "$anc" '
    def parent: (.parent // ([.dependencies[]? | select(.type == "parent-child") | .depends_on_id] | first) // "");
    ([$rows[0][].id] + [$anc[].id]) as $known
    | [($rows[0][] | parent), ($anc[] | .parent // "")] | map(select(. != "")) | unique
    | map(select(. as $p | $known | index($p) | not)) | .[]')
  [ -n "$todo" ] || break
  for p in $todo; do
    if out=$(bd show "$p" --json 2>"$err"); then
      printf '%s' "$out" | jq -c --arg id "$p" '(if type == "array" then .[0] else . end) | {id: $id, parent: (.parent // "")}' >> "$anc"
    elif grep -qi 'not found' "$err"; then
      jq -n -c --arg id "$p" '{id: $id, missing: true}' >> "$anc"
    else
      cat "$err" >&2
      exit 1
    fi
  done
done
jq -c -s . "$anc"`

// levelChildrenLeft reads the work beads under level at any depth, through a
// child epic too, from the root's labelled tree (scopeRawTree's output) and
// the parents that tree does not list (levelAncestorsScript's output). An
// epic is never work and is not listed. A closed bead is history; one
// already deferred or blocked is not ready work and is left as it is.
//
// The label places no bead: only its parent chain does. A chain that reaches
// level is inside it; one that ends at a bead with no parent is outside. A
// chain that cannot be followed (a parent bd no longer has, or one neither
// read lists) is neither, and an open, unassigned work bead on such a chain
// is parked with the level's own and named apart (Unresolved): left ready it
// may be work of the unfinished level, which the code phase would build,
// while a park is undone with one command and the run already ends not ready
// for the gap. The run is not stopped for it.
func levelChildrenLeft(rawTree, rawAncestors, level string) (levelLeft, error) {
	var rows []struct {
		ID           string      `json:"id"`
		Status       string      `json:"status"`
		IssueType    string      `json:"issue_type"`
		Parent       string      `json:"parent"`
		Assignee     string      `json:"assignee"`
		Dependencies []bdDumpDep `json:"dependencies"`
	}
	if err := json.Unmarshal([]byte(rawTree), &rows); err != nil {
		return levelLeft{}, fmt.Errorf("the task tree under %s cannot be read: %w", level, err)
	}
	var ancestors []struct {
		ID      string `json:"id"`
		Parent  string `json:"parent"`
		Missing bool   `json:"missing"`
	}
	if err := json.Unmarshal([]byte(rawAncestors), &ancestors); err != nil {
		return levelLeft{}, fmt.Errorf("the parents of the task tree under %s cannot be read: %w", level, err)
	}
	// parent holds every bead either read lists; a missing bead is not in it.
	parent := map[string]string{}
	for _, a := range ancestors {
		if !a.Missing {
			parent[a.ID] = a.Parent
		}
	}
	for _, r := range rows {
		p := r.Parent
		for _, dep := range r.Dependencies {
			if p == "" && dep.Type == "parent-child" {
				p = dep.DependsOn
			}
		}
		parent[r.ID] = p
	}
	const (
		outside = iota
		inside
		unresolved
	)
	place := func(id string) int {
		for n := 0; n < 128; n++ {
			p, known := parent[id]
			switch {
			case !known:
				return unresolved
			case p == level:
				return inside
			case p == "":
				return outside
			}
			id = p
		}
		return unresolved
	}
	var left levelLeft
	for _, r := range rows {
		if r.IssueType == "epic" || r.ID == level {
			continue
		}
		at := place(r.ID)
		switch {
		case at == outside:
		case at == inside && (r.Status == "in_progress" || r.Status == "open" && r.Assignee != ""):
			left.Held = append(left.Held, r.ID)
		case r.Status == "open" && r.Assignee == "":
			left.Park = append(left.Park, r.ID)
			if at == unresolved {
				left.Unresolved = append(left.Unresolved, r.ID)
			}
		}
	}
	slices.Sort(left.Park)
	slices.Sort(left.Held)
	slices.Sort(left.Unresolved)
	return left, nil
}

// levelChildParkStep names the parking step in parked.json.
const levelChildParkStep = "DescendSpent"

// levelChildPark parks one child of the set-aside level. It is a stranded
// task (ParkTaskStranded: work left behind something that did not finish),
// the kind every reader of parked work already counts. The park is guarded:
// a bead claimed or changed since the tree was read is recorded as not
// parked and never forced.
func levelChildPark(id, level string) wf.Effect {
	return parkBeadEffect(wf.KeyOf("park", ParkTaskStranded, id), ParkSpec{ID: id, Kind: ParkTaskStranded, Step: levelChildParkStep, Unclaimed: true,
		Reason: "the local design of " + level + " was left unfinished and the level set aside; this bead was filed under it before that, from a decomposition nobody finished or reviewed. Finish the level's design, then bring it back"})
}

// A level set aside after its spec agent blocked or spent its attempts may
// leave the level's spec path in the integration worktree in any state: a
// spec never committed (the commit is on the agent's edge, which was not
// taken), a committed spec edited, deleted, or with either staged, its mode
// changed, or a symlink or a directory in its place. The spec
// sits in the run's specs directory, and the commits that follow stage that
// directory broadly (a fix round's git add -- <specs dir>, the redesign
// cycle's amendSpecPathspec), so whatever is left there would be committed
// as part of a design fix: an unfinished spec added, or a committed one
// changed or removed. The set-aside puts the path back exactly as HEAD has
// it, index and worktree both, and keeps every text that differed in the
// run's records, where nothing is lost and nothing reads it as a spec.

// unfinishedSpecPath is where a set-aside level's uncommitted spec is kept,
// under the run's records.
func unfinishedSpecPath(level string) string { return level + "-design.unfinished.md" }

// unfinishedStagedSpecPath is where a set-aside level's staged spec text is
// kept when it differs from the committed text and from the worktree's.
func unfinishedStagedSpecPath(level string) string { return level + "-design.unfinished.staged.md" }

// unfinishedSpecDirPath is where a directory left at a set-aside level's
// spec path is kept.
func unfinishedSpecDirPath(level string) string { return level + "-design.unfinished.md.dir" }

// levelSpecQuarantineScript leaves the spec path $1 of a set-aside level, in
// the worktree it runs in, as HEAD has it: the committed file, content, type
// and mode, when HEAD tracks the path, and nothing in the index or the
// worktree when it does not.
//
// It does not go case by case. It acts whenever git reports anything for the
// path (git status, untracked and ignored files included) or something sits
// at a path HEAD does not track, and it succeeds only when, afterwards, git
// reports nothing for the path and an untracked path is gone: any other
// outcome is a failure, which stops the design as the environment's, never
// a quiet success. A replay finds nothing reported and does nothing.
//
// What differed is kept in the run's records first. The worktree's: a
// regular file whose content is not HEAD's is copied to $2; a symlink is
// never followed, and its target is written to $2 as "symlink -> <target>";
// a directory is moved to $4. The index's: a staged text that is neither
// HEAD's nor the worktree's goes to $3 (a staged symlink as its target line).
// Then the index is reset to HEAD for the path, what is left at the path is
// removed (the link itself, not what it names), and a path HEAD tracks is
// checked out.
//
// Not kept: staged versions of files under a directory at the path that
// differ from the directory's own files (the directory is moved as it is).
const levelSpecQuarantineScript = `set -euo pipefail
spec=$1 dest=$2 staged=$3 dir=$4
# The spec path is a file name, never a pattern: * [ ? in it match only
# themselves (sw-tagk).
export GIT_LITERAL_PATHSPECS=1
report() { git status --porcelain=v1 --ignored --untracked-files=all -- "$spec"; }
head=$(git rev-parse -q --verify "HEAD:$spec" 2>/dev/null || true)
there() { [ -e "$spec" ] || [ -L "$spec" ]; }
if [ -z "$(report)" ] && { [ -n "$head" ] || ! there; }; then exit 0; fi

work=
if [ -L "$spec" ]; then
  mkdir -p "$(dirname "$dest")"
  printf 'symlink -> %s\n' "$(readlink -- "$spec")" > "$dest"
elif [ -d "$spec" ]; then
  mkdir -p "$(dirname "$dest")"
  mkdir -p "$(dirname "$dir")"
  to=$dir
  if [ -e "$to" ] || [ -L "$to" ]; then to=$(mktemp -d "$dir.XXXXXX")/dir; fi
  mv -- "$spec" "$to"
elif [ -f "$spec" ]; then
  work=$(git hash-object -- "$spec")
  if [ "$work" != "$head" ]; then
    mkdir -p "$(dirname "$dest")"
    cp -- "$spec" "$dest"
  fi
elif there; then
  echo "level-spec-quarantine: $spec is neither a file, a symlink nor a directory" >&2
  exit 1
fi

# The index entry of the exact path, stage 0: "<mode> <blob>". -z prints the
# name as it is (no C-quoting of a space-free but non-ASCII or quoted name).
entry=
while IFS= read -r -d '' rec; do
  meta=${rec%%$'\t'*}
  [ "${rec#*$'\t'}" = "$spec" ] || continue
  read -r m b s <<<"$meta"
  if [ "$s" = 0 ]; then entry="$m $b"; fi
done < <(git ls-files -s -z -- "$spec")
mode=${entry%% *} blob=${entry#* }
if [ -n "$entry" ] && [ "$blob" != "$head" ] && [ "$blob" != "$work" ] && [ "$(git cat-file -s "$blob")" != 0 ]; then
  mkdir -p "$(dirname "$staged")"
  if [ "$mode" = 120000 ]; then
    printf 'symlink -> %s\n' "$(git cat-file blob "$blob")" > "$staged"
  else
    git cat-file blob "$blob" > "$staged"
  fi
fi

git reset -q -- "$spec"
if [ -d "$spec" ] && [ ! -L "$spec" ]; then
  echo "level-spec-quarantine: a directory is still at $spec" >&2
  exit 1
fi
rm -f -- "$spec"
if [ -n "$head" ]; then git checkout -q HEAD -- "$spec"; fi

left=$(report)
if [ -n "$left" ] || { [ -z "$head" ] && there; }; then
  echo "level-spec-quarantine: $spec is not as HEAD has it: ${left:-still in the worktree}" >&2
  exit 1
fi`

// levelSpecQuarantine is the set-aside's restore of level's spec path
// (levelSpecQuarantineScript); spec is its path in the integration worktree.
func levelSpecQuarantine(level, spec string) wf.Effect {
	return shell.Effect(wf.KeyOf("level-spec-quarantine", level),
		shell.RunWith("bash", "-c", levelSpecQuarantineScript, "level-spec-quarantine", spec, effectRecordPath(unfinishedSpecPath(level)), effectRecordPath(unfinishedStagedSpecPath(level)), effectRecordPath(unfinishedSpecDirPath(level))).InTemplate(wf.Template("{integrationWorktree}")))
}
