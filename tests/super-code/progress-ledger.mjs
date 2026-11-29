// progress-ledger.mjs: the progress ledger's records are its source, the view is their
// rendering (sw-y7pu slice 6b). One fixture pins the rendering; the rest drive the CLI.
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import cp from 'node:child_process';
import assert from 'node:assert/strict';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const tool = path.resolve(here, '../../skills/super-code/scripts/progress-ledger.mjs');
const L = await import(tool);
const fixture = f => fs.readFileSync(path.join(here, 'fixtures/progress-ledger', f), 'utf8');
let passed = 0, failed = 0;
const check = (name, f) => { try { f(); passed++; console.log('PASS ' + name); } catch (e) { failed++; console.error('FAIL ' + name + ' ' + e.stack); } };
const tmp = () => fs.mkdtempSync(path.join(os.tmpdir(), 'progress-ledger-'));
const run = (dir, args, input) => cp.spawnSync('node', [tool, ...args], { cwd: dir, input, encoding: 'utf8' });
const paths = dir => ({ ledger: path.join(dir, 'records/sdd/E1-plan/progress.md'), format: path.join(dir, 'records/format.json') });

check('a legacy view converts once, and its records render it byte for byte, carried lines in order', () => {
  const view = fixture('view.md');
  const records = L.convertLegacy(view);
  assert.equal(L.render(records), view);
  assert.deepEqual(records.filter(r => r.kind === 'carried').map(r => r.text), view.split('\n').filter((l, i, a) => i < a.length - 1 && !/\[code-(state|merge|sweep)\]$/.test(l) && !l.startsWith('Launch: ')));
  assert.deepEqual(records.map(r => r.kind), ['carried', 'launch', 'carried', 'carried', 'carried', 'task', 'merge', 'task', 'task', 'sweep']);
  // The other writer's Task line keeps its task and ordinal.
  assert.equal(records[2].task, 'E1.3'); assert.equal(records[2].ordinal, 3);
});

check('the committed records render the committed view (the one writer renders it)', () => {
  const records = L.parseRecords(fixture('records.jsonl'));
  assert.equal(L.render(records), fixture('view.md'));
});

check('a successor inheriting a legacy view: the first write keeps it and its order, and marks the run', () => {
  const dir = tmp(), p = paths(dir);
  fs.mkdirSync(path.dirname(p.ledger), { recursive: true });
  fs.writeFileSync(p.ledger, fixture('view.md'));
  const r = run(dir, ['snapshot', '--ledger', p.ledger, '--format', p.format], JSON.stringify({ tasks: [{ task: 'E1.5', state: 'complete' }], sweep: 'not-run' }));
  assert.equal(r.status, 0, r.stderr);
  const view = fs.readFileSync(p.ledger, 'utf8');
  const before = fixture('view.md').split('\n').filter(l => !l.endsWith('[code-sweep]') && l !== '');
  const after = view.split('\n');
  let i = 0; for (const l of after) if (l === before[i]) i++;
  assert.equal(i, before.length, 'every earlier line but the sweep, in order:\n' + view);
  assert.match(view, /^Task 5 \(E1\.5\): complete \[code-state\]\nMerge: E1\.5 — complete \[code-merge\]\nSweep: not-run \[code-sweep\]\n$/m);
  assert.deepEqual(JSON.parse(fs.readFileSync(p.format, 'utf8')), { progress: 1 });
  assert.equal(L.render(L.parseRecords(fs.readFileSync(path.join(path.dirname(p.ledger), 'progress.jsonl'), 'utf8'))), view);
});

check('a progress write keeps format.json fields it does not own', () => {
  const dir = tmp(), p = paths(dir);
  fs.mkdirSync(path.dirname(p.ledger), { recursive: true });
  fs.writeFileSync(p.format, JSON.stringify({ run: 1, reports: 1 }) + '\n');
  const r = run(dir, ['snapshot', '--ledger', p.ledger, '--format', p.format], JSON.stringify({ tasks: [], sweep: 'not-run' }));
  assert.equal(r.status, 0, r.stderr);
  assert.deepEqual(JSON.parse(fs.readFileSync(p.format, 'utf8')), { run: 1, reports: 1, progress: 1 });
});

check('a marker without its records is the typed refusal (exit 3), never the legacy view', () => {
  const dir = tmp(), p = paths(dir);
  fs.mkdirSync(path.dirname(p.ledger), { recursive: true });
  fs.writeFileSync(p.format, '{"progress":1}\n');
  fs.writeFileSync(p.ledger, 'Merge: E1.1 — complete [code-merge]\n');
  const r = run(dir, ['read', '--ledger', p.ledger, '--format', p.format]);
  assert.equal(r.status, 3); assert.match(r.stderr, /missing-sidecar/);
  const w = run(dir, ['snapshot', '--ledger', p.ledger, '--format', p.format], JSON.stringify({ tasks: [], sweep: 'x' }));
  assert.equal(w.status, 3, 'a write refuses too');
});

check('records exist before the marker: a failed view write leaves no marker', () => {
  const dir = tmp(), p = paths(dir);
  fs.mkdirSync(p.ledger, { recursive: true }); // the view cannot be replaced
  const r = run(dir, ['snapshot', '--ledger', p.ledger, '--format', p.format], JSON.stringify({ tasks: [], sweep: 'x' }));
  assert.notEqual(r.status, 0);
  assert.equal(fs.existsSync(p.format), false);
});

check('snapshot ordinals: the plan, then the first ordinal a task has, then the next free one', () => {
  const recs = [{ v: 1, kind: 'carried', text: 'Task 7 (a): complete (x)', task: 'a', ordinal: 7 }];
  const out = L.snapshot(recs, { tasks: [{ task: 'a', state: 'complete' }, { task: 'b', state: 'BLOCKED' }, { task: 'p', state: 'pending retry' }], sweep: 's' }, new Map([['p', 2]]));
  assert.deepEqual(out.filter(r => r.kind === 'task').map(r => [r.task, r.ordinal]), [['a', 7], ['b', 8], ['p', 2]]);
  assert.deepEqual(out.filter(r => r.kind === 'merge').map(r => r.task), ['a']);
});

check('a record the vocabulary or the renderer cannot carry is refused', () => {
  for (const bad of [{ v: 1, kind: 'task', task: 't', ordinal: 1, state: 'done' }, { v: 1, kind: 'sweep', value: 'a\nb' }, { v: 2, kind: 'merge', task: 't' }, { v: 1, kind: 'other' }]) {
    assert.throws(() => L.check(bad), L.LedgerError);
  }
});

console.log(`${passed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
