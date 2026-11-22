package superauto

import (
	"github.com/alepar/super-workflow/docs/proposals/go-api/git"
	"github.com/alepar/super-workflow/docs/proposals/go-api/shell"
	"github.com/alepar/super-workflow/docs/proposals/go-api/wf"
)

// Recover the harmless case of a scout detaching at the configured tip.
// A different commit or another branch requires deliberate repair.
const integrationAttachScript = `set -eu
branch=$1
ref=refs/heads/$branch
if attached=$(git symbolic-ref --quiet HEAD); then
  if [ "$attached" = "$ref" ]; then exit 0; fi
  printf 'integration checkout is on %s; restore %s before resuming\n' "$attached" "$ref" >&2
  exit 1
fi
head=$(git rev-parse --verify HEAD)
tip=$(git rev-parse --verify "$ref") || {
  printf 'integration checkout is detached at %s and %s is missing; preserve this head and restore the integration branch before resuming\n' "$head" "$ref" >&2
  exit 1
}
if [ "$head" != "$tip" ]; then
  printf 'integration checkout is detached at %s but %s is at %s; preserve the detached head, reconcile it with the branch, and reattach before resuming\n' "$head" "$ref" "$tip" >&2
  exit 1
fi
worktrees=$(git worktree list --porcelain)
if printf '%s\n' "$worktrees" | grep -Fxq "branch $ref"; then
  printf 'integration branch %s is checked out elsewhere; release that checkout before reattaching\n' "$ref" >&2
  exit 1
fi
# Updating only HEAD leaves the index and worktree intact. Lock and verify
# both refs in one transaction so a concurrent detached commit stays on HEAD.
if ! printf 'start\nverify %s %s\noption no-deref\nsymref-update HEAD %s oid %s\nprepare\ncommit\n' "$ref" "$head" "$ref" "$head" |
    git update-ref -m "reattach integration checkout to $branch" --stdin >/dev/null; then
  printf 'could not reattach integration checkout to %s safely; preserve the detached head, stop other checkout writers, verify HEAD and %s match, then run git switch --no-guess -- %s\n' "$ref" "$ref" "$branch" >&2
  exit 1
fi
if [ "$(git symbolic-ref --quiet HEAD)" != "$ref" ] || [ "$(git rev-parse --verify "$ref")" != "$head" ]; then
  printf 'integration checkout changed during reattachment of %s at %s; inspect the checkout and branch before resuming\n' "$ref" "$head" >&2
  exit 1
fi
printf 'reattached integration checkout to %s at %s\n' "$ref" "$head"
`

func integrationAttach(key wf.Key, worktree, branch string) wf.Effect {
	return shell.Effect(key, shell.RunWith("bash", "-c", integrationAttachScript, "integration-attach", wf.Template(branch)).InTemplate(wf.Template(worktree)))
}

func integrationMerge(key wf.Key, worktree, commit, taskRef, branch string) wf.ExternalEffect {
	effect := git.Merge(key, worktree, commit, taskRef, true)
	// Retain task_ref for the merge adapter's task-head evidence.
	effect.Args["into"] = branch
	return effect.WithTemplateArg(wf.Template(branch), "into")
}
