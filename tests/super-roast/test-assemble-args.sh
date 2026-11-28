#!/usr/bin/env bash
# Tests for skills/super-roast/scripts/assemble-args: assembled args shape by mode and round, input
# validation and the no-node path.
set -euo pipefail

SCRIPT_DIR="$(cd "$(dirname "$0")" && pwd)"
REPO_ROOT="$(cd "$SCRIPT_DIR/../.." && pwd)"
A="$REPO_ROOT/skills/super-roast/scripts/assemble-args"
T=$(mktemp -d)
trap 'rm -rf "$T"' EXIT
FAILURES=0

pass() { echo "  [PASS] $1"; }
fail() { echo "  [FAIL] $1"; FAILURES=$((FAILURES + 1)); }
assert_eq() { if [ "$1" = "$2" ]; then pass "$3"; else fail "$3"; echo "    expected: $2"; echo "    got:      $1"; fi; }
run() { set +e; out=$("$@" 2>"$T/err"); code=$?; set -e; }
q() { node -e "const d=JSON.parse(require('fs').readFileSync('$1','utf8')); console.log($2)"; }

printf 'super-roast verdict: Should-fix (1 confirmed)\nPRIOR-REPORT-MARKER\n## Confirmed findings\n- [Should-fix] c.js:1 — old\n' > "$T/prior.md"
printf '[Should-fix] c.js:1\n\n[Nit] d.js:2; e.js:3\n' > "$T/punch.txt"

echo "assemble-args: shape"
run bash "$A" --mode pr --inputs "b@1 vs m@0" --diff-stat "M a.js" --out "$T/pr1.json" \
  --report-dir docs/superpowers/reviews --topic demo --date 2026-10-01
assert_eq "$code" 0 "pr round 1 exits 0"
assert_eq "$(printf '%s\n' "$out" | grep '^report:')" "report: docs/superpowers/reviews/2026-10-01-demo-roast-pr-1.md" "report path carries mode and round"
assert_eq "$(q "$T/pr1.json" "d.config.coreLanes.join(',')")" "correctness,security,premortem,simplicity-design,hot-path-perf,concurrency-async,text-formats" "pr core lanes from triage-prompt.md"
assert_eq "$(q "$T/pr1.json" "Object.keys(d.prompts.scouts).length")" "17" "pr round 1: 17 lane prompts, no regression"
assert_eq "$(q "$T/pr1.json" "d.priorReport === '' && d.iteration === 1")" "true" "round 1: empty prior report, numeric iteration"
assert_eq "$(q "$T/pr1.json" "d.prompts.seatsSafe === undefined")" "true" "seatsSafe only on request"

run bash "$A" --mode pr --inputs "b@2 vs m@0" --iteration 2 --prior-report "$T/prior.md" --punch-listed "$T/punch.txt" --diff-stat "M a.js" --seats-safe --out "$T/pr2.json"
assert_eq "$code" 0 "pr round 2 exits 0"
assert_eq "$(q "$T/pr2.json" "d.config.coreLanes.includes('regression') && !!d.prompts.scouts.regression")" "true" "round 2 adds the regression lane"
assert_eq "$(q "$T/pr2.json" "Object.values(d.prompts.scouts).every(p => p.includes('## Late-round leads') && !p.includes('## Materiality bar') && !p.includes('## High recall'))")" "true" "round 2: scouts carry lead evidence guidance without the materiality bar"
assert_eq "$(q "$T/pr2.json" "Object.keys(d.prompts.seatsSafe).join(',')")" "reproduce,refute,ground" "seatsSafe for all three seats"
assert_eq "$(q "$T/pr2.json" "JSON.stringify(d.punchListed)")" '"[Should-fix] c.js:1\n[Nit] d.js:2; e.js:3"' "--punch-listed keys reach args.punchListed, blank lines dropped"
assert_eq "$(q "$T/pr2.json" "d.prompts.reporter.includes('<punch_listed>\\n{{PUNCH_LISTED}}\\n</punch_listed>')")" "true" "reporter prompt keeps the {{PUNCH_LISTED}} slot for the engine"
assert_eq "$(q "$T/pr2.json" "d.prompts.reporter.includes('<unlanded>\\n{{UNLANDED}}\\n</unlanded>')")" "true" "reporter prompt keeps the {{UNLANDED}} slot for the engine (spw-dcs)"
assert_eq "$(q "$T/pr1.json" "d.punchListed")" "" "no --punch-listed: empty punchListed"
assert_eq "$(q "$T/pr1.json" "d.independence")" "same-family (Claude) — seat-differentiated panel · rung: manual fan-out" "independence names the manual fan-out rung"

echo "assemble-args: model tiers and harness family"
run bash "$A" --mode pr --inputs "b@1 vs m@0" --diff-stat "M a.js" --out "$T/tier.json"
assert_eq "$code" 0 "no resolved models exits 0"
assert_eq "$(q "$T/tier.json" "JSON.stringify(d.config.models)")" '{"triage":"standard","scout":"strong","dedupe":"top","judge":"standard","reporter":"top"}' "config.models holds tiers without a resolved map"
run bash "$A" --mode pr --inputs "b@1 vs m@0" --diff-stat "M a.js" --out "$T/claude.json" --harness claude \
  --resolved-models '{"light":"haiku","standard":"sonnet","strong":"opus","top":"fable"}'
assert_eq "$code" 0 "claude resolved models exit 0"
assert_eq "$(q "$T/claude.json" "JSON.stringify(d.config.models)")" '{"triage":"sonnet","scout":"opus","dedupe":"fable","judge":"sonnet","reporter":"fable"}' "claude: config.models holds the resolved models"
assert_eq "$(q "$T/claude.json" "d.independence.startsWith('same-family (Claude) ')")" "true" "claude: family label Claude"
printf '%s' '{"light":"gpt-6-luna","standard":"gpt-6.1-sol","strong":"gpt-6-astra","top":"gpt-6-astra"}' > "$T/codex-models.json"
run bash "$A" --mode design --inputs "docs/spec.md" --spec /abs/spec.md --out "$T/codex.json" --harness codex --resolved-models "@$T/codex-models.json"
assert_eq "$code" 0 "codex resolved models exit 0"
assert_eq "$(q "$T/codex.json" "JSON.stringify(d.config.models)")" '{"triage":"gpt-6.1-sol","scout":"gpt-6-astra","dedupe":"gpt-6-astra","judge":"gpt-6.1-sol","reporter":"gpt-6-astra"}' "codex: config.models holds only GPT ids"
assert_eq "$(q "$T/codex.json" "d.independence.startsWith('same-family (Codex) ') && d.prompts.reporter.includes('independence: same-family (Codex) ')")" "true" "codex: family label Codex in args and reporter prompt"
run bash "$A" --mode pr --inputs "x" --diff-stat "M a.js" --harness codex
assert_eq "$code" 2 "--harness without --resolved-models exits 2"
run bash "$A" --mode pr --inputs "b@1 vs m@0" --diff-stat "M a.js" --out "$T/generic.json" --harness generic --resolved-models '{}'
assert_eq "$code" 0 "an empty resolved map (a run that resolved no tier) exits 0"
assert_eq "$(q "$T/generic.json" "JSON.stringify(d.config.models)")" '{"triage":"standard","scout":"strong","dedupe":"top","judge":"standard","reporter":"top"}' "an empty resolved map: config.models holds tiers, as with no map"
assert_eq "$(q "$T/generic.json" "d.independence.startsWith('same-family (generic) ')")" "true" "an empty resolved map: the family still follows --harness"
printf '{}' > "$T/empty-models.json"
run bash "$A" --mode design --inputs "docs/spec.md" --spec /abs/spec.md --out "$T/generic-file.json" --harness generic --resolved-models "@$T/empty-models.json"
assert_eq "$code" 0 "an empty resolved map from @file exits 0"
run bash "$A" --mode pr --inputs "b@1 vs m@0" --diff-stat "M a.js" --out "$T/empty-arg.json" --harness generic --resolved-models ''
assert_eq "$code" 0 "an empty --resolved-models value (no tier resolved) exits 0"
assert_eq "$(q "$T/empty-arg.json" "JSON.stringify(d.config.models)")" '{"triage":"standard","scout":"strong","dedupe":"top","judge":"standard","reporter":"top"}' "an empty --resolved-models value: config.models holds tiers"
run bash "$A" --mode pr --inputs "x" --diff-stat "M a.js" --resolved-models ''
assert_eq "$code" 2 "--resolved-models without --harness exits 2, even when empty"
run bash "$A" --mode pr --inputs "b@1 vs m@0" --diff-stat "M a.js" --out "$T/partial.json" --harness generic --resolved-models '{"standard":"x-mid"}'
assert_eq "$code" 0 "a resolved map missing a needed tier exits 0"
assert_eq "$(q "$T/partial.json" "JSON.stringify(d.config.models)")" '{"triage":"x-mid","scout":"strong","dedupe":"top","judge":"x-mid","reporter":"top"}' "a partial map: resolved tiers take the model, missing tiers keep the tier name"
assert_eq "$(grep -c "unresolved" "$T/err")" "2" "a partial map: one stderr note per unresolved tier (strong, top)"
run bash "$A" --mode pr --inputs x --diff-stat "M a.js" --script "$T/gone.js"
assert_eq "$code" 2 "--script is retired: an unknown option exits 2"
assert_eq "$(grep -c 'opus|sonnet' "$A.mjs")" "0" "no Claude-name regex in assemble-args.mjs"
run bash "$A" --mode pr --inputs "b@1 vs m@0" \
  --artifact "b@1 vs m@0 — stated intent: docs/r/x-design.md, docs/r/x--y-design.md" \
  --diff-stat "M a.js" --out "$T/pr-intent.json"
assert_eq "$code" 0 "pr with a stated intent exits 0"
assert_eq "$(q "$T/pr-intent.json" "[...Object.values(d.prompts.scouts), ...Object.values(d.prompts.seats)].every(p => p.includes('b@1 vs m@0 — stated intent: docs/r/x-design.md, docs/r/x--y-design.md'))")" "true" "stated intent appended to --artifact reaches every scout and judge-seat prompt"

run bash "$A" --mode design --inputs "docs/spec.md" --spec /abs/spec.md --context "Epic bd-1" --out "$T/d1.json"
assert_eq "$code" 0 "design round 1 exits 0"
assert_eq "$(q "$T/d1.json" "d.config.coreLenses.join(',') + ' | ' + d.config.widenLenses.join(',')")" "premortem,completeness,yagni,failure-mode,feasibility | security,maintainer" "design lens rosters"
assert_eq "$(q "$T/d1.json" "d.prompts.scoutDomainTemplate.includes('{{DOMAIN}}') && d.prompts.scoutDomainTemplate.includes('Epic bd-1')")" "true" "domain template keeps {{DOMAIN}} and carries caller context"
# The rosters live in lens-rosters.md: a skill copy without SKILL.md assembles the same ones.
mkdir -p "$T/noskill"
cp -R "$REPO_ROOT/skills/super-roast" "$T/noskill/super-roast"
rm -f "$T/noskill/super-roast/SKILL.md"
run bash "$T/noskill/super-roast/scripts/assemble-args" --mode design --inputs "docs/spec.md" --spec /abs/spec.md --out "$T/d1-nosk.json"
assert_eq "$code" 0 "design round 1 exits 0 with no SKILL.md in the skill dir"
assert_eq "$(q "$T/d1-nosk.json" "d.config.coreLenses.join(',') + ' | ' + d.config.widenLenses.join(',')")" "premortem,completeness,yagni,failure-mode,feasibility | security,maintainer" "design lens rosters read from lens-rosters.md"
rm -f "$T/noskill/super-roast/lens-rosters.md"
run bash "$T/noskill/super-roast/scripts/assemble-args" --mode design --inputs "docs/spec.md" --spec /abs/spec.md --out "$T/d1-nolr.json"
assert_eq "$code" 3 "missing lens-rosters.md exits 3 (prompt-file drift)"
run bash "$A" --mode design --inputs "docs/spec.md" --spec /abs/spec.md --out "$T/d1-manual.json"
assert_eq "$(q "$T/d1-manual.json" "d.independence.endsWith(' · rung: manual fan-out') && d.prompts.reporter.includes('independence: same-family (Claude) — seat-differentiated panel · rung: manual fan-out')")" "true" "the reporter prompt carries the manual fan-out rung"

echo "assemble-args: literal replacement metacharacters"
# Exercise the real generator: string replacements must not interpret caller/report text.
set +e
node --input-type=module - "$A" "$T" <<'NODE'
import assert from 'node:assert/strict'
import { readFileSync, writeFileSync } from 'node:fs'
import { spawnSync } from 'node:child_process'
const [assembler, dir] = process.argv.slice(2)
const literal = "$& $` $' $$"
const prior = `PRIOR-REPORT-MARKER\nPrior report: ${literal}\n`
writeFileSync(`${dir}/literal-prior.md`, prior)
let failures = 0
const check = (name, fn) => {
  try { fn(); console.log(`  [PASS] ${name}`) }
  catch (e) { failures++; console.log(`  [FAIL] ${name} — ${e.message}`) }
}
for (const scenario of ['prior', 'inputs', 'independence']) {
  const customIndependence = scenario === 'independence'
  const stem = `${dir}/literal-${scenario}`
  const artifact = scenario === 'inputs' ? `Caller artifact: ${literal}` : 'b@2 vs m@0'
  const diffStat = scenario === 'inputs' ? `Caller diff stat: ${literal}` : 'M a.js'
  const independence = `Caller independence: ${literal}`
  const result = spawnSync('bash', [assembler, '--mode', 'pr', '--inputs', artifact,
    '--artifact', artifact, '--diff-stat', diffStat, '--iteration', '2',
    '--prior-report', `${dir}/literal-prior.md`, '--punch-listed', `${dir}/punch.txt`,
    '--out', `${stem}.json`,
    ...(customIndependence ? ['--independence', independence] : [])], { encoding: 'utf8' })
  check(`${scenario}: generator accepts literal input`, () => assert.equal(result.status, 0, result.stderr))
  if (result.status !== 0) continue
  const args = JSON.parse(readFileSync(`${stem}.json`, 'utf8'))
  check('prior report keeps all replacement metacharacters in args', () => assert.equal(args.priorReport, prior))
  check('caller diff stat keeps all replacement metacharacters in triage', () => assert.ok(args.prompts.triage.includes(diffStat)))
  check('caller artifact keeps all replacement metacharacters in every scout', () => {
    for (const prompt of Object.values(args.prompts.scouts)) assert.ok(prompt.includes(artifact))
  })
  if (customIndependence) check('caller independence stays literal in both reporter insertions', () => {
    assert.ok(args.prompts.reporter.includes(`independence: ${independence}`))
    assert.ok(args.prompts.reporter.includes(`The \`independence:\` line is \`${independence}\` exactly as the`))
  })
}
process.exit(failures ? 1 : 0)
NODE
rc=$?
set -e
[ "$rc" -eq 0 ] || FAILURES=$((FAILURES + 1))

echo "assemble-args: pinned PR sources and isolated reproductions"
node --input-type=module - "$A" "$T" <<'NODE'
import assert from 'node:assert/strict'
import { mkdirSync, writeFileSync, readFileSync } from 'node:fs'
import { execFileSync, spawnSync } from 'node:child_process'
const [assembler, dir] = process.argv.slice(2)
const repo = `${dir}/caller`
mkdirSync(repo)
const git = (...args) => execFileSync('git', ['-C', repo, ...args], { encoding: 'utf8' }).trim()
git('init', '-q'); git('config', 'user.email', 'test@example.com'); git('config', 'user.name', 'Test')
writeFileSync(`${repo}/source.txt`, 'base\n'); git('add', '.'); git('commit', '-qm', 'base')
const base = git('rev-parse', 'HEAD')
writeFileSync(`${repo}/source.txt`, 'reviewed\n'); git('commit', '-qam', 'reviewed')
const head = git('rev-parse', 'HEAD')
git('branch', 'reviewed')
writeFileSync(`${repo}/source.txt`, 'advanced caller\n'); git('commit', '-qam', 'advance caller')
const result = spawnSync('bash', [assembler, '--mode', 'pr', '--inputs', 'reviewed vs base', '--repo', repo, '--base', base, '--head', 'reviewed'], { encoding: 'utf8' })
assert.equal(result.status, 0, result.stderr)
const args = JSON.parse(result.stdout)
assert.deepEqual(args.source, { repo, base, head })
for (const prompt of [...Object.values(args.prompts.scouts), ...Object.values(args.prompts.seats)]) {
  assert.ok(prompt.includes(`diff ${base}...${head}`), 'diff uses captured commits')
  assert.ok(prompt.includes(`show ${head}:<path>`), 'source uses captured head')
  assert.match(prompt, /detached\s+worktree/, 'filesystem access is review-owned')
}
assert.ok(args.prompts.triage.includes(`Diff ${base}...${head}`))
const status = git('status', '--porcelain=v1'), caller = readFileSync(`${repo}/source.txt`, 'utf8')
for (const name of ['review-one', 'review-two']) git('worktree', 'add', '--detach', `${dir}/${name}`, head)
writeFileSync(`${dir}/review-two/output.txt`, 'other review\n')
writeFileSync(`${dir}/review-one/source.txt`, 'mutation\n')
writeFileSync(`${dir}/review-one/output.txt`, 'reproduction\n')
assert.equal(readFileSync(`${repo}/source.txt`, 'utf8'), caller)
assert.equal(git('status', '--porcelain=v1'), status)
assert.equal(readFileSync(`${dir}/review-two/source.txt`, 'utf8'), 'reviewed\n')
assert.equal(readFileSync(`${dir}/review-two/output.txt`, 'utf8'), 'other review\n')
const bad = spawnSync('bash', [assembler, '--mode', 'pr', '--inputs', 'x', '--repo', repo, '--base', base, '--head', 'missing-ref', '--diff-stat', 'M source.txt'], { encoding: 'utf8' })
assert.equal(bad.status, 2, 'unresolved source is rejected even with a supplied stat')
assert.match(bad.stderr, /cannot resolve PR source commits: .*: fatal: /, 'the rejection keeps git\'s own fatal: reason')
console.log('  [PASS] captured PR inputs survive caller advancement; independent mutable reproductions preserve caller and sibling')
NODE

echo "assemble-args: validation"
run bash "$A" --mode pr --inputs x --iteration 2 --diff-stat x
assert_eq "$code" 2 "round 2 without a prior report exits 2"
run bash "$A" --mode pr --inputs x --prior-report "$T/prior.md" --diff-stat x
assert_eq "$code" 2 "round 1 with a prior report exits 2"
run bash "$A" --mode design --inputs x
assert_eq "$code" 2 "design without --spec exits 2"
run bash "$A" --mode pr --inputs x
assert_eq "$code" 2 "pr without a diff source exits 2"
run bash "$A" --mode pr --inputs x --diff-stat x --bogus 1
assert_eq "$code" 2 "unknown option exits 2"
run bash "$A" --mode pr --inputs x --diff-stat x --punch-listed "$T/punch.txt"
assert_eq "$code" 2 "--punch-listed without a prior report exits 2"
run bash "$A" --mode pr --inputs x --iteration 2 --prior-report "$T/prior.md" --diff-stat x --punch-listed "$T/nope.txt"
assert_eq "$code" 2 "missing --punch-listed file exits 2"
printf '[Blocking] a.js:1\n' > "$T/punch-blocking.txt"
run bash "$A" --mode pr --inputs x --iteration 2 --prior-report "$T/prior.md" --diff-stat x --punch-listed "$T/punch-blocking.txt"
assert_eq "$code" 2 "a Blocking key in --punch-listed exits 2 (punch-listed is sub-Blocking)"
printf 'c.js:1\n' > "$T/punch-bare.txt"
run bash "$A" --mode pr --inputs x --iteration 2 --prior-report "$T/prior.md" --diff-stat x --punch-listed "$T/punch-bare.txt"
assert_eq "$code" 2 "a --punch-listed line without [SEV] exits 2"

echo "assemble-args: source review readiness"
node --input-type=module - "$A" "$T" <<'NODE'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
import { readFileSync, writeFileSync } from 'node:fs'
const [assembler, dir] = process.argv.slice(2)
const base = ['--mode', 'pr', '--inputs', 'captured-source', '--diff-stat', 'M a.js']
const unknown = { coverage: 'unknown', provenance: 'unknown', basis: '' }
const values = [
  { coverage: 'complete', provenance: 'available', basis: 'Verified captured-source full-range inspection inventory.', evidenceRef: 'inventory.json' },
  { coverage: 'bounded', provenance: 'unavailable', basis: 'Only four inspected ranges; archived provenance missing.' },
  unknown,
]
for (const value of values) {
  writeFileSync(`${dir}/readiness.json`, JSON.stringify(value))
  for (const input of [JSON.stringify(value), `@${dir}/readiness.json`]) {
    const result = spawnSync('bash', [assembler, ...base, '--review-readiness', input], { encoding: 'utf8' })
    assert.equal(result.status, 0, result.stderr)
    assert.deepEqual(JSON.parse(result.stdout).reviewReadiness, value, 'same caller JSON object survives transport')
  }
}
assert.deepEqual(JSON.parse(readFileSync(`${dir}/pr1.json`)).reviewReadiness, unknown)
for (const value of ['', '{', 'null', '[]', JSON.stringify({ coverage: 'complete', provenance: 'available', basis: '' }), JSON.stringify({ coverage: 'all', provenance: 'available', basis: 'e' })]) {
  const result = spawnSync('bash', [assembler, ...base, '--review-readiness', value], { encoding: 'utf8' })
  assert.equal(result.status, 2, result.stderr)
}
console.log('  [PASS] readiness omission is unknown; JSON and @file preserve valid evidence; malformed input exits 2')
NODE

echo "assemble-args: caller-derived review readiness"
node --input-type=module - "$A" <<'NODE'
import assert from 'node:assert/strict'
import { spawnSync } from 'node:child_process'
const assembler = process.argv[2]
const pr = ['--mode', 'pr', '--inputs', 'captured-source', '--diff-stat', 'M a.js']
const design = ['--mode', 'design', '--inputs', 'docs/spec.md', '--spec', '/abs/spec.md']
const accepted = [
  [pr, { coverage: 'complete', provenance: 'available', basis: '/r/assembled/roast-code-r2/review-inputs.json: status complete, no gaps, captured 1111111..2222222' }],
  [pr, { coverage: 'bounded', provenance: 'unavailable', basis: 'review input selection: provenance unavailable; captured source available; inspected src/a.js; unreviewed docs/old/run.md' }],
  [pr, { coverage: 'unknown', provenance: 'unavailable', basis: 'assembler: unavailable — exit 1' }],
  [design, { coverage: 'complete', provenance: 'available', basis: 'settled tree @3333333: docs/spec.md' }],
  [design, { coverage: 'unknown', provenance: 'unknown', basis: 'docs/spec.md has uncommitted changes' }],
]
for (const [args, value] of accepted) {
  const result = spawnSync('bash', [assembler, ...args, '--review-readiness', JSON.stringify(value)], { encoding: 'utf8' })
  assert.equal(result.status, 0, result.stderr)
  assert.deepEqual(JSON.parse(result.stdout).reviewReadiness, value, 'derived readiness survives transport unchanged')
}
for (const args of [pr, design]) {
  for (const basis of ['', '   ']) {
    const result = spawnSync('bash', [assembler, ...args, '--review-readiness', JSON.stringify({ coverage: 'complete', provenance: 'available', basis })], { encoding: 'utf8' })
    assert.equal(result.status, 2, `complete+available with basis ${JSON.stringify(basis)} is rejected`)
  }
}
console.log('  [PASS] derived readiness values accepted; complete without a basis exits 2 in both modes')
NODE

has() {
  case "$1" in *"$3"*) pass "$2 has: $3" ;; *) fail "$2 lacks: $3" ;; esac
}
row=$(grep -- '--review-readiness <json|@file>' "$REPO_ROOT/skills/super-roast/scripts/assemble-args.mjs" || true)
for p in coverage provenance basis '--review-readiness'; do
  has "$row" "assemble-args --review-readiness usage line" "$p"
done

echo "assemble-args: --exclude scopes the diff command and the computed stat"
XR="$T/xrepo"; mkdir -p "$XR"
git -C "$XR" init -q . && git -C "$XR" config user.name t && git -C "$XR" config user.email t@t
printf 'a\n' > "$XR/code.go"; git -C "$XR" add . && git -C "$XR" commit -qm base
xbase=$(git -C "$XR" rev-parse HEAD)
mkdir -p "$XR/docs/superpowers/runs/r" "$XR/evidence/e" "$XR/.superpowers/s"
printf 'run\n' > "$XR/docs/superpowers/runs/r/run.md"; printf 'ev\n' > "$XR/evidence/e/log.txt"; printf 's\n' > "$XR/.superpowers/s/j.json"
printf 'b\n' >> "$XR/code.go"
git -C "$XR" add -A && git -C "$XR" commit -qm head
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-none.json"
assert_eq "$(q "$T/x-none.json" "d.prompts.triage.includes('run.md') && d.prompts.triage.includes('log.txt')")" "true" "no --exclude: the stat lists run records and evidence"
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-ex.json" \
  --exclude 'docs/superpowers/runs/**' --exclude '.superpowers/**' --exclude 'evidence/**'
assert_eq "$code" 0 "--exclude repeated exits 0"
assert_eq "$(q "$T/x-ex.json" "d.prompts.triage.includes('code.go') && !d.prompts.triage.includes('run.md') && !d.prompts.triage.includes('log.txt') && !d.prompts.triage.includes('j.json')")" "true" "excluded run record, evidence and .superpowers file drop out of the triage stat; code stays"
assert_eq "$(q "$T/x-ex.json" "Object.values(d.prompts.scouts).every(p => p.includes(\"':(top,exclude,glob)evidence/**'\") && p.includes(\"':(top,exclude,glob).superpowers/**'\"))")" "true" "the diff command every scout runs carries the pathspec for each passed glob"
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-one.json" --exclude 'evidence/**'
assert_eq "$(q "$T/x-one.json" "d.prompts.triage.includes('run.md') && !d.prompts.triage.includes('log.txt')")" "true" "excludes exactly what it is passed"

echo "assemble-args: --import-trees brings patched vendored files back into the review"
IT="$REPO_ROOT/skills/super-code/scripts/import-trees"
mkdir -p "$XR/vendor/lib"; printf 'keep\n' > "$XR/vendor/lib/keep.go"; printf 'up\n' > "$XR/vendor/lib/fix.go"
git -C "$XR" add -A && git -C "$XR" commit -qm import
printf 'up\nlocal\n' > "$XR/vendor/lib/fix.go"; git -C "$XR" add -A && git -C "$XR" commit -qm patch
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-it.json" \
  --exclude 'vendor/**' --import-trees "$IT" --import-root vendor --import-root third_party
assert_eq "$code" 0 "--import-trees exits 0"
assert_eq "$(q "$T/x-it.json" "d.prompts.triage.includes('M\tvendor/lib/fix.go') && !d.prompts.triage.includes('keep.go')")" "true" "the patched vendored file is listed for triage; the pristine one is not"
assert_eq "$(q "$T/x-it.json" "Object.values(d.prompts.scouts).every(p => p.includes(\" 'diff' '--unified' '10' '\" + d.source.base + \"' '\" + d.source.head + \"' 'vendor' 'third_party')\"))")" "true" "every scout gets the patched-files diff command"
assert_eq "$(q "$T/x-it.json" "Object.values(d.prompts.seats).every(p => p.includes(\"'diff' '--unified' '10'\"))")" "true" "every judge seat gets the patched-files diff command"
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-noit.json" --exclude 'vendor/**'
assert_eq "$(q "$T/x-noit.json" "!JSON.stringify(d).includes('import-trees') && !d.prompts.triage.includes('fix.go')")" "true" "without --import-trees nothing changes"
# The roast passes one argv in both modes: design mode ignores the PR-only import flags.
run bash "$A" --mode design --inputs "docs/spec.md" --spec /abs/spec.md --out "$T/x-design.json" --import-trees "$IT" --import-root vendor --import-root third_party
assert_eq "$code" 0 "design mode ignores --import-trees"
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-bad.json" --import-trees "$IT"
assert_eq "$code" 2 "--import-trees without --import-root exits 2"
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-bad.json" --import-trees "$T/no-such" --import-root vendor
assert_eq "$code" 2 "a failing import-trees exits 2"

echo "assemble-args: hostile inputs"
# wftest/hostile slash-dotdot: --topic and --date name one report file, never a path.
for v in '../../etc/x/./y//z' 'a/../../../victim' '' '..'; do
  run bash "$A" --mode pr --inputs x --diff-stat "M a.js" --out "$T/h.json" --report-dir "$T/r" --topic "$v"
  assert_eq "$code" 2 "--topic $(printf %q "$v") is refused"
done
run bash "$A" --mode pr --inputs x --diff-stat "M a.js" --out "$T/h.json" --report-dir "$T/r" --topic t --date '../x'
assert_eq "$code" 2 "a traversing --date is refused"
run bash "$A" --mode pr --inputs x --diff-stat "M a.js" --out "$T/h.json" --report-dir "$T/r" --topic "it's \$(echo pwned) a,b"
assert_eq "$code" 0 "a one-component hostile --topic is kept"
# wftest/hostile backtick: a glob holding backtick runs stays inside one code span, whose
# fence is longer than any run in it.
run bash "$A" --mode pr --inputs x --repo "$XR" --base "$xbase" --head HEAD --out "$T/x-bt.json" --exclude 'run `make` then ``code``/**'
assert_eq "$code" 0 "a backtick glob assembles"
assert_eq "$(node -e '
const d = JSON.parse(require("fs").readFileSync(process.argv[1], "utf8"))
const p = d.prompts.scouts.correctness, at = p.indexOf("all diffs use ") + 14
const fence = p.slice(at).match(/^`+/)[0], end = p.indexOf(fence + ".", at + fence.length)
let body = p.slice(at + fence.length, end)
if (body.startsWith(" ") && body.endsWith(" ")) body = body.slice(1, -1)
console.log(fence.length === 3 && body.startsWith("git -C ") && body.endsWith("'"'"':(top,exclude,glob)run `make` then ``code``/**'"'"'"))
' "$T/x-bt.json")" "true" "the diff command code span is fenced past its longest backtick run"

echo "assemble-args: no node"
nonode=$(mktemp -d)
for b in bash dirname; do ln -s "$(command -v "$b")" "$nonode/$b"; done
run env PATH="$nonode" bash "$A" --mode pr --inputs x
rm -rf "$nonode"
assert_eq "$code" 4 "missing node exits 4"
assert_eq "$(printf '%s' "$out" | cut -c1-17)" "NODE_UNAVAILABLE:" "missing node prints the manual-assembly line"

echo
if [ "$FAILURES" -eq 0 ]; then echo "All super-roast assemble-args tests passed"; else echo "$FAILURES failure(s)"; exit 1; fi
