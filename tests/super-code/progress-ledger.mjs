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
const K = await import(path.join(path.dirname(tool), "progress-kinds.mjs"));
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

const A = 'a'.repeat(40), B = 'b'.repeat(40), R = { base: A, head: B };
const E = (form, f) => ({ v: 1, kind: 'entry', task: 'E1.3', ordinal: 3, form, ...f });
check('every ordinary kind renders the spelling the coordinator has always written', () => {
  const cases = [
    [E('verification', { basis: 'resume' }), 'Task 3 (E1.3): complete (verification-only, reviewed acceptance evidence; tracker closure reconciled on resume)'],
    [{ ...E('verification', { basis: 'no-landing' }), ordinal: null }, 'Task ? (E1.3): complete (verification-only, reviewed acceptance evidence; no Git landing)'],
    [E('already-merged', { at: 'resume', range: R, branch: 'super-auto/x' }), 'Task 3 (E1.3): complete (commits aaaaaaa..bbbbbbb, already merged into super-auto/x — tracker closure reconciled on resume)'],
    [E('already-merged', { at: 'finish', branch: 'b', parked: true }), 'Task 3 (E1.3): complete (already merged into b — tracker reports closed at Finish reconciliation, 1 parked)'],
    [E('reentry', { branch: 'b' }), 'Task 3 (E1.3): complete (already merged into b before this re-entry — bead closed, no new review)'],
    [E('merged', { range: R, fixPass: true }), 'Task 3 (E1.3): complete (commits aaaaaaa..bbbbbbb, fix pass)'],
    [E('merged', { range: R }), 'Task 3 (E1.3): complete (commits aaaaaaa..bbbbbbb, review clean)'],
    [E('parked', { closed: true, range: R, reason: 'r', finding: 'test is verification-only' }), 'Task 3 (E1.3): complete (commits aaaaaaa..bbbbbbb, fix pass, 1 parked — reason: r — finding: test is verification-only)'],
    [E('parked', { range: R, report: 'rep.md' }), 'Task 3 (E1.3): parked finding (commits aaaaaaa..bbbbbbb, fix pass, 1 parked — reason and finding elided: see rep.md)'],
    [E('landed', { range: R, review: 'E1.9', parked: true }), `Task 3 (E1.3): landed (commits ${A}..${B}, review E1.9, parked, tracker closure unconfirmed)`],
    [E('released', { bead: 'E1.7' }), 'Task 3 (E1.3): released — blocker bead E1.7 closed'],
    [E('minor', { text: '[naming] rename x' }), 'Task 3 (E1.3): minor (deferred): [naming] rename x'],
    [E('minor', { cls: 'naming', review: 'rev.md', recurrenceId: 'v1-ab' }), 'Task 3 (E1.3): minor (deferred): [naming] text elided — see rev.md [recurrence-id: v1-ab]'],
    [E('cancelled', { parent: 'E1.1', reason: 'did not merge' }), 'Task 3 (E1.3): cancelled (parent E1.1 did not merge)'],
    [E('stacked', { parents: ['E1.1', 'E1.2'] }), 'Task 3 (E1.3): stacked on E1.1, E1.2 (dispatched at implementation-done)'],
    [E('fix-pass', { outcome: 'FIXED', finding: 'f', evidence: 'ev', range: R }), 'Task 3 (E1.3): fix pass FIXED (f; report evidence only: ev; commits aaaaaaa..bbbbbbb)'],
    [E('fix-pass', { outcome: 'BLOCKED', review: 'rev.md', evidence: 'ev' }), 'Task 3 (E1.3): fix pass BLOCKED (finding elided — see rev.md; report evidence only)'],
    [E('blocked-auth', { cmd: 'git push' }), 'Task 3 (E1.3): BLOCKED-AUTH — permission refused, coverage lost this run: git push'],
    [E('waiting', { waitFor: 'E1.2', detail: 'd' }), 'Task 3 (E1.3): waiting on E1.2 — RESOLVE: d'],
    [E('waiting', { waitFor: 'E1.2', bead: 'E1.3' }), 'Task 3 (E1.3): waiting on E1.2 — RESOLVE (detail elided — recorded on bead E1.3)'],
    [E('pending-retry', { cause: 'flaky net', detail: 'd' }), 'Task 3 (E1.3): pending retry [cause: flaky net] — RESOLVE: d'],
    [E('pending-retry', { bead: 'E1.3', blockerBead: 'E1.8' }), 'Task 3 (E1.3): pending retry — RESOLVE (clarification elided — recorded on bead E1.3 via bd comments; blocker bead E1.8)'],
    [E('blocked', { cause: 'c', detail: 'd' }), 'Task 3 (E1.3): BLOCKED [cause: c] — d'],
    [E('blocked', { blockerBead: 'E1.8', bounced: true }), 'Task 3 (E1.3): BLOCKED — detail elided (blocker bead E1.8; triage second RESOLVE bounced to ESCALATE)'],
    [{ v: 1, kind: 'merge-line', task: 'E1.3', rebaseConflictFiles: ['a.go', 'b.go'], seam: 'cleared', check: 'pass' }, 'Merge: E1.3 — rebase conflict: 2 files · seam-review cleared · check pass'],
    [{ v: 1, kind: 'merge-line', task: 'E1.3', rebaseConflictFiles: [], seam: 'none', check: 'none', outcome: { held: 'integration blocked' } }, 'Merge: E1.3 — rebase clean · seam-review none · check none → held: integration blocked'],
    [{ v: 1, kind: 'merge-cleanup', task: 'E1.3', removed: ['x', 'y'] }, 'Merge-cleanup: E1.3 — removed byte-identical untracked copies from the integration worktree before merging: x, y'],
    [{ v: 1, kind: 'cleanup', task: 'E1.3', exit: 0, lines: ['removed worktree', 'removed branch'] }, 'Cleanup: E1.3 — removed worktree; removed branch'],
    [{ v: 1, kind: 'recovery', record: { id: 'E1.4', kind: 'pending-closure' } }, 'Recovery: {"id":"E1.4","kind":"pending-closure"}'],
    [{ v: 1, kind: 'edge-add', dependent: 'E1.5', blocker: 'E1.2', source: 'graph' }, 'Edge add: E1.5 <- E1.2 (graph) — reason elided'],
    [{ v: 1, kind: 'human-action', task: 'E1.3', text: 'rotate the key' }, 'Human action: E1.3 — rotate the key'],
    [{ v: 1, kind: 'header', plan: 'E1-plan.md' }, '# SDD ledger — plan: E1-plan.md'],
    [{ v: 1, kind: 'split-partial', task: 'E1.3', kids: [] }, 'Split partial: E1.3 — filed none'],
  ];
  for (const [r, want] of cases) assert.equal(L.renderLine(r), want, JSON.stringify(r));
});

check('a record a renderer cannot write back is refused: a symbolic range, an unknown form, a stray state', () => {
  for (const bad of [E('merged', { range: { base: 'main', head: B } }), E('nope', {}), E('blocked', { cause: 'has [brackets]', detail: 'd' }), { v: 1, kind: 'merge-line', task: 't', rebaseConflictFiles: 2, seam: 'none', check: 'none' }]) {
    assert.throws(() => L.check(bad), L.LedgerError, JSON.stringify(bad));
  }
});

const blob = records => { const bytes = Buffer.from(JSON.stringify(records)); return { b64: bytes.toString('base64'), sha: cp.execFileSync('sha256sum', { input: bytes }).toString().split(' ')[0] }; };
check('append: the digest catches a blob copied short or with one character changed; oversize is refused', () => {
  const dir = tmp(), p = paths(dir);
  const { b64, sha } = blob([{ v: 1, kind: 'header', plan: 'E1-plan.md' }, E('merged', { range: R })]);
  const run2 = (r, d) => run(dir, ['append', '--ledger', p.ledger, '--format', p.format, '--records', r, '--sha256', d]);
  assert.equal(run2(b64.slice(0, -4), sha).status, 5, 'truncated');
  const flip = b64[10] === 'A' ? 'B' : 'A';
  assert.equal(run2(b64.slice(0, 10) + flip + b64.slice(11), sha).status, 5, 'one character changed');
  assert.equal(run2('A'.repeat(L.MAX_RECORDS_ARG + 4), sha).status, 6, 'oversize');
  assert.equal(fs.existsSync(p.format), false, 'nothing written on a refusal');
  const ok = run2(b64, sha);
  assert.equal(ok.status, 0, ok.stderr);
  assert.equal(fs.readFileSync(p.ledger, 'utf8'), '# SDD ledger — plan: E1-plan.md\nTask 3 (E1.3): complete (commits aaaaaaa..bbbbbbb, review clean)\n');
  assert.deepEqual(JSON.parse(fs.readFileSync(p.format, 'utf8')), { progress: 1 });
});

check('the record kinds are the generated vocabulary\'s, which the engine reads as known', () => {
  const vocab = JSON.parse(fs.readFileSync(new URL('../../skills/super-code/scripts/vocabulary.json', import.meta.url), 'utf8'));
  assert.deepEqual([...Object.keys(K.KINDS)].sort(), [...vocab.ordinaryRecordKinds].sort());
});

console.log(`${passed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
