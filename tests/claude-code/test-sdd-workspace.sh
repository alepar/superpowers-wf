#!/usr/bin/env bash
# Tests for the SDD workspace: scripts/sdd-workspace resolves a self-ignoring,
# PER-PLAN working-tree directory for SDD artifacts, and the SDD scripts write
# into their plan's directory.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
SDD_SCRIPTS="$REPO_ROOT/skills/subagent-driven-development/scripts"

FAILURES=0
TEST_ROOT=""

pass() { echo "  [PASS] $1"; }
fail() {
    echo "  [FAIL] $1"
    FAILURES=$((FAILURES + 1))
}

cleanup() {
    if [[ -n "$TEST_ROOT" && -d "$TEST_ROOT" ]]; then
        rm -rf "$TEST_ROOT"
    fi
}

main() {
    echo "=== Test: sdd-workspace ==="

    TEST_ROOT="$(mktemp -d)"
    trap cleanup EXIT

    # Resolve repo to its physical path so string comparisons match the
    # helper's output (git rev-parse --show-toplevel resolves symlinks; on
    # macOS mktemp lives under /var -> /private/var).
    git init -q -b main "$TEST_ROOT/repo"
    local repo
    repo="$(cd "$TEST_ROOT/repo" && git rev-parse --show-toplevel)"

    cat > "$repo/plan-a.md" <<'PLAN'
# Plan A

## Task 1: First thing

Do the first thing.
PLAN
    cat > "$repo/plan-b.md" <<'PLAN'
# Plan B

## Task 1: Other thing

Do the other thing.
PLAN

    # --- argument validation ---
    local rc=0
    (cd "$repo" && "$SDD_SCRIPTS/sdd-workspace" >/dev/null 2>&1) || rc=$?
    if [[ "$rc" -eq 2 ]]; then
        pass "sdd-workspace without a plan errors with exit 2"
    else
        fail "sdd-workspace without a plan errors with exit 2"
        echo "    exit: $rc"
    fi

    rc=0
    (cd "$repo" && "$SDD_SCRIPTS/sdd-workspace" no-such-plan.md >/dev/null 2>&1) || rc=$?
    if [[ "$rc" -eq 2 ]]; then
        pass "sdd-workspace with a missing plan file errors with exit 2"
    else
        fail "sdd-workspace with a missing plan file errors with exit 2"
        echo "    exit: $rc"
    fi

    # --- per-plan resolution ---
    local dir_a dir_b
    dir_a="$(cd "$repo" && "$SDD_SCRIPTS/sdd-workspace" plan-a.md)"
    dir_b="$(cd "$repo" && "$SDD_SCRIPTS/sdd-workspace" plan-b.md)"

    if [[ "$dir_a" == "$repo/.superpowers/sdd/plan-a" ]]; then
        pass "prints <repo-root>/.superpowers/sdd/<plan-basename>"
    else
        fail "prints <repo-root>/.superpowers/sdd/<plan-basename>"
        echo "    got: $dir_a"
    fi

    if [[ "$dir_a" != "$dir_b" && -d "$dir_a" && -d "$dir_b" ]]; then
        pass "two plans resolve to two distinct directories"
    else
        fail "two plans resolve to two distinct directories"
        echo "    a: $dir_a"
        echo "    b: $dir_b"
    fi

    if [[ -f "$repo/.superpowers/sdd/.gitignore" && "$(cat "$repo/.superpowers/sdd/.gitignore")" == "*" ]]; then
        pass "self-ignoring .gitignore created at .superpowers/sdd/ with '*'"
    else
        fail "self-ignoring .gitignore created at .superpowers/sdd/ with '*'"
    fi

    printf 'x\n' > "$dir_a/artifact.md"
    local status
    status="$(cd "$repo" && git status --porcelain)"
    # plan-a.md/plan-b.md are intentionally untracked fixture files; only the
    # workspace must be invisible.
    if [[ "$status" != *".superpowers"* ]]; then
        pass "workspace invisible to git status"
    else
        fail "workspace invisible to git status"
        echo "    status: $status"
    fi

    ( cd "$repo" && git add -A )
    local staged
    staged="$(cd "$repo" && git diff --cached --name-only)"
    if [[ "$staged" != *".superpowers"* ]]; then
        pass "git add -A does not stage the workspace"
    else
        fail "git add -A does not stage the workspace"
        echo "    staged: $staged"
    fi

    # --- task-brief lands in its plan's directory ---
    local brief_out brief_path
    brief_out="$(cd "$repo" && "$SDD_SCRIPTS/task-brief" plan-a.md 1)"
    brief_path="$(printf '%s\n' "$brief_out" | sed -n 's/^wrote \(.*\): [0-9][0-9]* lines$/\1/p')"
    if [[ "$brief_path" == "$repo/.superpowers/sdd/plan-a/task-1-brief.md" ]]; then
        pass "task-brief writes its brief under the plan's workspace"
    else
        fail "task-brief writes its brief under the plan's workspace"
        echo "    got: $brief_path"
    fi

    # --- task-brief: hostile task numbers and plan names (wftest/hostile) ---
    # A number is matched against headings and names the brief file: `1|.*` must not match
    # every heading, and `../x` must not name a file outside the workspace.
    local bad rc
    for bad in '1|.*' '../../x' '' '1 '; do
        rc=0; (cd "$repo" && "$SDD_SCRIPTS/task-brief" plan-a.md "$bad" >/dev/null 2>&1) || rc=$?
        if [[ "$rc" == 2 ]]; then pass "task-brief refuses task number '$bad'"; else fail "task-brief refuses task number '$bad' (exit $rc)"; fi
    done
    # A plan path spelled name=value is read as a file, not as an awk assignment.
    cp "$repo/plan-a.md" "$repo/intask=1"
    rc=0; (cd "$repo" && "$SDD_SCRIPTS/task-brief" 'intask=1' 1 "$repo/assign-brief.md" </dev/null >/dev/null) || rc=$?
    if [[ "$rc" == 0 ]] && cmp -s "$brief_path" "$repo/assign-brief.md"; then
        pass "task-brief reads a plan named intask=1"
    else
        fail "task-brief reads a plan named intask=1 (exit $rc)"
    fi
    rm -f "$repo/intask=1" "$repo/assign-brief.md"

    # --- review-package takes the plan first and lands in its directory ---
    local git_id=(-c user.email=t@example.com -c user.name=t -c commit.gpgsign=false)
    ( cd "$repo" \
        && git "${git_id[@]}" commit -qm c1 \
        && printf 'y\n' > f && git add f \
        && git "${git_id[@]}" commit -qm c2 )
    local rp_out rp_path
    rp_out="$(cd "$repo" && "$SDD_SCRIPTS/review-package" plan-a.md HEAD~1 HEAD)"
    rp_path="$(printf '%s\n' "$rp_out" | sed -n 's/^wrote \(.*\): [0-9].*$/\1/p')"
    case "$rp_path" in
        "$repo/.superpowers/sdd/plan-a/review-"*.diff)
            pass "review-package writes its diff under the plan's workspace" ;;
        *)
            fail "review-package writes its diff under the plan's workspace"
            echo "    got: $rp_path"
            ;;
    esac

    rc=0
    (cd "$repo" && "$SDD_SCRIPTS/review-package" HEAD~1 HEAD >/dev/null 2>&1) || rc=$?
    if [[ "$rc" -eq 2 ]]; then
        pass "review-package without a plan errors with exit 2"
    else
        fail "review-package without a plan errors with exit 2"
        echo "    exit: $rc"
    fi

    local rp_explicit
    rp_explicit="$(cd "$repo" && "$SDD_SCRIPTS/review-package" plan-a.md HEAD~1 HEAD "$TEST_ROOT/explicit.diff")"
    if [[ -s "$TEST_ROOT/explicit.diff" && "$rp_explicit" == *"$TEST_ROOT/explicit.diff"* ]]; then
        pass "review-package honors an explicit OUTFILE"
    else
        fail "review-package honors an explicit OUTFILE"
        echo "    got: $rp_explicit"
    fi

    # --- review-package --exclude scopes the package to code and states the scope ---
    ( cd "$repo" && mkdir -p docs/superpowers/runs/r evidence/e src \
        && printf 'rec\n' > docs/superpowers/runs/r/run.md && printf 'ev\n' > evidence/e/log.txt \
        && printf 'code\n' > src/code.go && git add -A \
        && git "${git_id[@]}" commit -qm scoped )
    local sc_out sc_path
    sc_out="$(cd "$repo" && "$SDD_SCRIPTS/review-package" --exclude 'docs/superpowers/runs/**' --exclude 'evidence/**' plan-a.md HEAD~1 HEAD "$TEST_ROOT/scoped.diff")"
    sc_path="$TEST_ROOT/scoped.diff"
    if grep -q 'src/code.go' "$sc_path" && ! grep -q 'run.md' "$sc_path" && ! grep -q 'log.txt' "$sc_path"; then
        pass "review-package --exclude drops the run record and evidence, keeps code"
    else
        fail "review-package --exclude drops the run record and evidence, keeps code"
    fi
    if grep -q '^Code only\. Excluded globs' "$sc_path" && grep -qx -- '- docs/superpowers/runs/\*\*' "$sc_path" && grep -qx -- '- evidence/\*\*' "$sc_path"; then
        pass "review-package states the code-only scope and names each excluded glob"
    else
        fail "review-package states the code-only scope and names each excluded glob"
    fi
    (cd "$repo" && "$SDD_SCRIPTS/review-package" plan-a.md HEAD~1 HEAD "$TEST_ROOT/unscoped.diff" >/dev/null)
    if grep -q 'run.md' "$TEST_ROOT/unscoped.diff" && grep -q 'No exclude globs were passed' "$TEST_ROOT/unscoped.diff"; then
        pass "review-package excludes nothing it was not passed"
    else
        fail "review-package excludes nothing it was not passed"
    fi
    ( cd "$repo" && printf 'only rec\n' > docs/superpowers/runs/r/run2.md && git add -A && git "${git_id[@]}" commit -qm recordonly )
    rc=0
    (cd "$repo" && "$SDD_SCRIPTS/review-package" --exclude 'docs/superpowers/runs/**' plan-a.md HEAD~1 HEAD "$TEST_ROOT/empty.diff" >/dev/null 2>&1) || rc=$?
    if [[ "$rc" -eq 3 ]]; then
        pass "a range holding only excluded paths is an empty package (exit 3)"
    else
        fail "a range holding only excluded paths is an empty package (exit 3)"
        echo "    exit: $rc"
    fi

    # --- review-package --import-trees brings patched vendored files back as their own diffs ---
    local it="$REPO_ROOT/skills/super-code/scripts/import-trees" vb vi
    vb="$(cd "$repo" && git rev-parse HEAD)"
    ( cd "$repo" && mkdir -p vendor/lib && printf 'pristine\n' > vendor/lib/keep.go \
        && printf 'upstream\n' > vendor/lib/fix.go && printf 'use\n' > src/use.go && git add -A \
        && git "${git_id[@]}" commit -qm import )
    vi="$(cd "$repo" && git rev-parse HEAD)"
    ( cd "$repo" && printf 'upstream\nlocal-patch-line\n' > vendor/lib/fix.go && git add -A \
        && git "${git_id[@]}" commit -qm patch )
    local ex=(--exclude 'vendor/**')
    (cd "$repo" && "$SDD_SCRIPTS/review-package" "${ex[@]}" --import-trees "$it" --import-root vendor --import-root third_party plan-a.md "$vb" HEAD "$TEST_ROOT/imp.diff" >/dev/null)
    local patched_sec
    patched_sec="$(sed -n '/^## Patched files under imported trees (each against its baseline)$/,$p' "$TEST_ROOT/imp.diff")"
    if [[ "$patched_sec" == *"local-patch-line"* && "$patched_sec" == *"vendor/lib/fix.go"* && "$patched_sec" != *"keep.go"* ]]; then
        pass "review-package --import-trees diffs the patched vendored file and not the pristine one"
    else
        fail "review-package --import-trees diffs the patched vendored file and not the pristine one"
        cat "$TEST_ROOT/imp.diff"
    fi
    if grep -qx -- '- vendor/: 2 files, +3 -0, imported at '"${vi:0:12}"', unverified, 1 patched' "$TEST_ROOT/imp.diff" \
        && grep -qx -- '- vendor/lib/fix.go' "$TEST_ROOT/imp.diff" \
        && grep -qx -- ' vendor/lib/fix.go (patched under an imported tree)' "$TEST_ROOT/imp.diff"; then
        pass "review-package --import-trees summarizes the tree and lists the patched file in scope and stat"
    else
        fail "review-package --import-trees summarizes the tree and lists the patched file in scope and stat"
        cat "$TEST_ROOT/imp.diff"
    fi
    # Without the flag the package is what the committed script writes, byte for byte.
    git -C "$REPO_ROOT" show HEAD:skills/subagent-driven-development/scripts/review-package > "$TEST_ROOT/rp-old"
    (cd "$repo" && "$SDD_SCRIPTS/review-package" "${ex[@]}" plan-a.md "$vb" HEAD "$TEST_ROOT/new.diff" >/dev/null)
    (cd "$repo" && bash "$TEST_ROOT/rp-old" "${ex[@]}" plan-a.md "$vb" HEAD "$TEST_ROOT/old.diff" >/dev/null)
    if cmp -s "$TEST_ROOT/new.diff" "$TEST_ROOT/old.diff" && ! grep -q '^## Imported trees' "$TEST_ROOT/new.diff"; then
        pass "review-package without --import-trees writes the same package as before"
    else
        fail "review-package without --import-trees writes the same package as before"
    fi
    # A range whose only change is a patch under an excluded tree is not empty with --import-trees.
    rc=0
    (cd "$repo" && "$SDD_SCRIPTS/review-package" "${ex[@]}" plan-a.md "$vi" HEAD "$TEST_ROOT/onlyvendor.diff" >/dev/null 2>&1) || rc=$?
    local rc2=0
    (cd "$repo" && "$SDD_SCRIPTS/review-package" "${ex[@]}" --import-trees "$it" --import-root vendor plan-a.md "$vi" HEAD "$TEST_ROOT/onlyvendor.diff" >/dev/null 2>&1) || rc2=$?
    if [[ "$rc" -eq 3 && "$rc2" -eq 0 ]] && grep -q 'local-patch-line' "$TEST_ROOT/onlyvendor.diff"; then
        pass "a range holding only a patched vendored file is reviewable with --import-trees"
    else
        fail "a range holding only a patched vendored file is reviewable with --import-trees (exit $rc, $rc2)"
    fi
    rc=0
    (cd "$repo" && "$SDD_SCRIPTS/review-package" "${ex[@]}" --import-trees "$TEST_ROOT/no-such-script" --import-root vendor plan-a.md "$vb" HEAD "$TEST_ROOT/bad.diff" >/dev/null 2>&1) || rc=$?
    if [[ "$rc" -eq 2 ]]; then
        pass "review-package exits 2 when import-trees cannot run"
    else
        fail "review-package exits 2 when import-trees cannot run (exit $rc)"
    fi

    # --- Worktree isolation: a linked worktree resolves its own workspace ---
    local wt="$TEST_ROOT/wt"
    ( cd "$repo" && git worktree add -q "$wt" -b wt-feature )
    local wt_root wt_dir
    wt_root="$(cd "$wt" && git rev-parse --show-toplevel)"
    wt_dir="$(cd "$wt" && "$SDD_SCRIPTS/sdd-workspace" plan-a.md)"
    if [[ "$wt_dir" == "$wt_root/.superpowers/sdd/plan-a" && "$wt_dir" != "$dir_a" ]]; then
        pass "linked worktree resolves its own distinct workspace"
    else
        fail "linked worktree resolves its own distinct workspace"
        echo "    main: $dir_a"
        echo "    wt:   $wt_dir"
    fi

    printf 'y\n' > "$wt_dir/artifact.md"
    local wt_status
    wt_status="$(cd "$wt" && git status --porcelain)"
    if [[ "$wt_status" != *".superpowers"* ]]; then
        pass "worktree workspace invisible to git status"
    else
        fail "worktree workspace invisible to git status"
        echo "    status: $wt_status"
    fi

    echo ""
    if [[ "$FAILURES" -ne 0 ]]; then
        echo "FAILED: $FAILURES assertion(s)."
        exit 1
    fi
    echo "PASS"
}

main "$@"
