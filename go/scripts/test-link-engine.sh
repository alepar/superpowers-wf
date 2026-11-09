#!/usr/bin/env bash
# Failure-mode and resolution-order test for go/scripts/link-engine.
set -euo pipefail

src=$(cd "$(dirname "$0")" && pwd)/link-engine
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

# Run under the evalenv policy (go/evals/evalenv: Scrubbed, Pinned): no inherited
# repository or tracker selector, no user git config, a throwaway HOME. Keep the
# unset list in step with evalenv.Scrubbed.
unset GIT_DIR GIT_WORK_TREE GIT_INDEX_FILE GIT_COMMON_DIR GIT_OBJECT_DIRECTORY GIT_ALTERNATE_OBJECT_DIRECTORIES BEADS_DIR
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_NOSYSTEM=1 HOME="$tmp/home"
mkdir -p "$HOME"

fail() { echo "FAIL: $*" >&2; exit 1; }

# Fresh layout: <t>/repo (git repo holding go/scripts/link-engine) beside <t>/super-workflow when asked.
mkrepo() {
  local t=$1
  mkdir -p "$t/repo/go/scripts"
  cp "$src" "$t/repo/go/scripts/link-engine"
  git -C "$t/repo" init -q
  git -C "$t/repo" -c user.name=t -c user.email=t@t commit -q --allow-empty -m init
}
run() { # run <repo-go-dir> [env assignments...]
  local dir=$1; shift
  env -u SUPER_WORKFLOW_ENGINE GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null "$@" bash "$dir/scripts/link-engine"
}

# Case A: no source resolves -> non-zero, stderr names all three.
a="$tmp/a"; mkrepo "$a"
if err=$(run "$a/repo/go" 2>&1 >/dev/null); then fail "case A: expected non-zero exit"; fi
for want in SUPER_WORKFLOW_ENGINE superpowers-wf.engineDir "$a/super-workflow/docs/proposals/go-api"; do
  case "$err" in *"$want"*) ;; *) fail "case A: stderr does not name '$want': $err" ;; esac
done

# Case B: sibling default, from the main checkout and from a nested worktree.
b="$tmp/b"; mkrepo "$b"
mkdir -p "$b/super-workflow/docs/proposals/go-api"; : > "$b/super-workflow/docs/proposals/go-api/go.mod"
run "$b/repo/go" >/dev/null || fail "case B: main checkout"
[ "$(readlink "$b/repo/go/.engine")" = "$b/super-workflow/docs/proposals/go-api" ] || fail "case B: main symlink -> $(readlink "$b/repo/go/.engine")"
git -C "$b/repo" worktree add -q -b x "$b/repo/.worktrees/x"
mkdir -p "$b/repo/.worktrees/x/go/scripts"; cp "$src" "$b/repo/.worktrees/x/go/scripts/link-engine"
run "$b/repo/.worktrees/x/go" >/dev/null || fail "case B: nested worktree"
[ "$(readlink "$b/repo/.worktrees/x/go/.engine")" = "$b/super-workflow/docs/proposals/go-api" ] || fail "case B: nested symlink -> $(readlink "$b/repo/.worktrees/x/go/.engine")"

# Case C: env beats config; config beats sibling.
c="$tmp/c"; mkrepo "$c"
mkdir -p "$c/envdir" "$c/cfgdir" "$c/super-workflow/docs/proposals/go-api"
: > "$c/envdir/go.mod"; : > "$c/cfgdir/go.mod"; : > "$c/super-workflow/docs/proposals/go-api/go.mod"
git -C "$c/repo" config superpowers-wf.engineDir "$c/cfgdir"
run "$c/repo/go" >/dev/null || fail "case C: config"
[ "$(readlink "$c/repo/go/.engine")" = "$c/cfgdir" ] || fail "case C: config should beat sibling"
run "$c/repo/go" SUPER_WORKFLOW_ENGINE="$c/envdir" >/dev/null || fail "case C: env"
[ "$(readlink "$c/repo/go/.engine")" = "$c/envdir" ] || fail "case C: env should beat config"

echo "test-link-engine: ok"
