#!/usr/bin/env node
// Regression (sw-plfo): on a ledger that keeps progress records, the final review's source binding
// survives the next append. dispatch-text bind-review-source used to write its Recovery line into
// progress.md alone; the next records append rendered the view from the records and dropped it, so
// the guard then refused the existing assembly ("missing invocation source binding for existing
// partial bundle"). The binding is now a recovery record written through progress-ledger.mjs, and
// dispatch-text reads the launch, recovery, sweep and metrics records rather than the view.
import assert from 'node:assert/strict'
import { readFileSync, writeFileSync, mkdirSync, mkdtempSync, rmSync, existsSync } from 'node:fs'
import { spawnSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { dirname, resolve, join } from 'node:path'
import { fileURLToPath } from 'node:url'
import os from 'node:os'

const root = resolve(dirname(fileURLToPath(import.meta.url)), '../..')
const scripts = join(root, 'skills/super-code/scripts')
const dispatchText = join(scripts, 'dispatch-text.mjs')
const writer = join(scripts, 'progress-ledger.mjs')
const sha = c => c.repeat(40)
const tmp = mkdtempSync(join(os.tmpdir(), 'records-binding-'))
let passed = 0, failed = 0
const check = (name, f) => { try { f(); passed++; console.log('PASS ' + name) } catch (e) { failed++; console.error('FAIL ' + name + '\n' + e.stack) } }

const cli = (ledger, ...args) => spawnSync(process.execPath, [dispatchText, '--ledger', ledger, '--stdout', ...args], { cwd: root, encoding: 'utf8' })
// One append exactly as the coordinator's append agent runs it: base64 records and their digest.
function append(ledger, records) {
  const bytes = Buffer.from(JSON.stringify(records))
  const r = spawnSync(process.execPath, [writer, 'append', '--ledger', ledger, '--plan', 'R-plan.md', '--records', bytes.toString('base64'), '--sha256', createHash('sha256').update(bytes).digest('hex')], { encoding: 'utf8' })
  assert.equal(r.status, 0, r.stderr)
}
const launchArgs = (worktree, id) => ({ v: 1, kind: 'launch-args', args: { epicId: 'R', integrationBranch: 'integ', integrationWorktree: worktree, runTag: 'shared', invocationId: id, config: {} } })
const records = ledger => readFileSync(join(dirname(ledger), 'progress.jsonl'), 'utf8').trim().split('\n').map(l => JSON.parse(l))
const bindings = (ledger, id) => records(ledger).filter(r => r.kind === 'recovery' && r.record.data?.reviewSource?.invocationId === id)

// A fresh ordinary-path ledger, in the production layout: step 2's note, then the launch.
function fixture(name, id = 'inv-1') {
  const worktree = join(tmp, name), ws = join(worktree, '.superpowers/sdd/R-plan')
  mkdirSync(ws, { recursive: true })
  const ledger = join(ws, 'progress.md')
  const note = spawnSync(process.execPath, [writer, 'note', '--ledger', ledger, '--plan', 'R-plan.md', '--text', 'Context: preflight'], { encoding: 'utf8' })
  assert.equal(note.status, 0, note.stderr)
  append(ledger, [launchArgs(worktree, id), { v: 1, kind: 'entry', task: 'T', ordinal: 1, form: 'merged', range: { base: sha('a'), head: sha('b') } }])
  assert(existsSync(join(ws, 'format.json')), 'the ledger is on the records path')
  return { worktree, ws, ledger, id }
}

try {
  check('bind-review-source writes a recovery record, and an append after it keeps the view and the binding', () => {
    const f = fixture('append-after')
    const bound = cli(f.ledger, 'bind-review-source', '--base', sha('a'), '--head', sha('b'))
    assert.equal(bound.status, 0, bound.stderr)
    assert.equal(bindings(f.ledger, f.id).length, 1, 'the binding is a record, not a line in the view alone')
    // The assembler writes its bundle; then Finish appends Metrics, which re-renders the view.
    mkdirSync(join(f.ws, 'assembled/final-review-inv-1-final'), { recursive: true })
    writeFileSync(join(f.ws, 'assembled/final-review-inv-1-final/digest.md'), 'digest\n')
    append(f.ledger, [{ v: 1, kind: 'metrics', aspect: 'merges', merges: 1, mergeFailed: 0, rebaseConflicts: 0, seamReviews: 0, seamFixed: 0, checkFails: 0, checkFixed: 0 }])
    const view = readFileSync(f.ledger, 'utf8')
    assert(view.split('\n').some(l => l.startsWith('Recovery: ') && l.includes('"review-source:inv-1"')), 'the view still shows the binding')
    assert(view.includes('Metrics: merges 1'), 'and the appended line')
    // The guard the final reviewer runs before writing finds the binding, so the assembly is kept.
    const guard = cli(f.ledger, 'bind-review-source', '--invocation-id', f.id, '--base', sha('a'), '--head', sha('b'), '--artifact', join(f.ws, 'final-review-inv-1.md'))
    assert.equal(guard.status, 0, guard.stderr)
    assert.deepEqual(JSON.parse(guard.stdout), { invocationId: f.id, base: sha('a'), head: sha('b') })
    assert.equal(bindings(f.ledger, f.id).length, 1, 'a re-run guard writes no second binding')
    const read = cli(f.ledger, 'bind-review-source', '--read')
    assert.equal(read.status, 0, read.stderr)
    assert.equal(JSON.parse(read.stdout).head, sha('b'))
  })

  check('a records ledger refuses a different source for the same invocation after an append', () => {
    const f = fixture('mismatch')
    assert.equal(cli(f.ledger, 'bind-review-source', '--base', sha('a'), '--head', sha('b')).status, 0)
    append(f.ledger, [{ v: 1, kind: 'sweep-result', summary: 'abc1234 — 3 passed' }])
    const before = readFileSync(join(f.ws, 'progress.jsonl'), 'utf8')
    assert.equal(cli(f.ledger, 'bind-review-source', '--base', sha('a'), '--head', sha('c')).status, 2)
    assert.equal(readFileSync(join(f.ws, 'progress.jsonl'), 'utf8'), before)
  })

  check('final-review reads its Sweep and Metrics from the records', () => {
    const f = fixture('final')
    assert.equal(cli(f.ledger, 'bind-review-source', '--base', sha('a'), '--head', sha('b')).status, 0)
    const metrics = [
      { v: 1, kind: 'metrics', aspect: 'merges', merges: 1, mergeFailed: 0, rebaseConflicts: 0, seamReviews: 0, seamFixed: 0, checkFails: 0, checkFixed: 0 },
      { v: 1, kind: 'metrics', aspect: 'completions', reviewClean: 1, fixPass: 0, parked: 0, reentry: 0, stacked: 0, cancelled: 0, verification: 0 },
      { v: 1, kind: 'metrics', aspect: 'fix-pass', entered: 0, fixed: 0, blocked: 0, attempts: 0, historicalFixed: 0 },
      { v: 1, kind: 'metrics', aspect: 'ledger-check', landed: 1, completed: 1, ledgerOnly: [], completedOnly: [], appendFailed: 0, appendRetried: 0, gaps: [] },
    ]
    append(f.ledger, [{ v: 1, kind: 'sweep-result', summary: 'abc1234 — 3 passed' }])
    append(f.ledger, [...metrics, { v: 1, kind: 'final-review', mode: 'single', inputsK: 12, windowK: 200, clusters: 0 }])
    const out = cli(f.ledger, 'final-review', '--mode', 'single')
    assert.equal(out.status, 0, out.stderr)
    assert(out.stdout.includes('abc1234 — 3 passed'), 'the sweep summary from its record')
    for (const line of ['Metrics: merges 1 ·', 'Metrics: completions — review clean 1', 'Metrics: fix-pass — entered 0', 'Metrics: ledger-check ok']) assert(out.stdout.includes(line), line)
    assert(out.stdout.includes(sha('b')), 'the bound source')
  })

  check('a ledger written before the records keeps its Recovery: line, and gets no records', () => {
    const worktree = join(tmp, 'text'), ws = join(worktree, '.superpowers/sdd/R-plan')
    mkdirSync(ws, { recursive: true })
    const ledger = join(ws, 'progress.md')
    writeFileSync(ledger, '# SDD ledger — plan: R-plan.md\nLaunch: args ' + JSON.stringify(launchArgs(worktree, 'inv-1').args) + '\nTask 1 (T): complete (review clean)\n')
    assert.equal(cli(ledger, 'bind-review-source', '--base', sha('a'), '--head', sha('b')).status, 0)
    const lines = readFileSync(ledger, 'utf8').split('\n')
    assert(lines.some(l => l.startsWith('Recovery: ') && l.includes('"review-source:inv-1"')), 'the binding line')
    assert(!existsSync(join(ws, 'progress.jsonl')) && !existsSync(join(ws, 'format.json')), 'the text path stays on it')
    assert.equal(cli(ledger, 'bind-review-source', '--read').status, 0)
  })
} finally {
  rmSync(tmp, { recursive: true, force: true })
}
console.log(`${passed} passed, ${failed} failed`)
process.exit(failed ? 1 : 0)
