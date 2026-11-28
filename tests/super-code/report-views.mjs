#!/usr/bin/env node
// Report views (sw-y7pu slice 6d): format.json's one locked writer (format-marker.mjs) with two
// writers at once, the held-run rule for marking a run's report views, and report-verdict's
// typed refusal of a report with no view in a marked run. Readers' equivalence with the Markdown
// is the Go test TestReportViewReadsEqualMarkdownReads.
import assert from 'node:assert/strict';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import cp from 'node:child_process';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const scripts = path.resolve(here, '../../skills/super-code/scripts');
const marker = path.join(scripts, 'format-marker.mjs');
const rv = path.join(scripts, 'report-verdict');
const M = await import(marker);
let passed = 0, failed = 0;
const check = async (name, f) => { try { await f(); passed++; console.log('PASS ' + name); } catch (e) { failed++; console.error('FAIL ' + name + '\n' + e.stack); } };
const tmp = () => fs.mkdtempSync(path.join(os.tmpdir(), 'report-views-'));
const write = (f, s) => { fs.mkdirSync(path.dirname(f), { recursive: true }); fs.writeFileSync(f, s); };
const json = f => JSON.parse(fs.readFileSync(f, 'utf8'));

const finalMd = '## Verdict\nready\n\n## Must fix before landing\n- none\n\n## Untested scope\n- none\n\n## Deferred OK\n- none\n';
const finalView = JSON.stringify({ v: 1, kind: 'final-review', verdict: 'ready', sections: [
  { label: 'Must fix before landing', items: [] }, { label: 'Untested scope', items: [] }, { label: 'Deferred OK', items: [] }] }) + '\n';

await check('two writers merging different fields at once both land, and neither drops the other', () => {
  const dir = tmp(), file = path.join(dir, 'format.json');
  write(file, JSON.stringify({ base: 1 }) + '\n');
  // Each child merges its own field 400 times, all at once, through the one locked writer (without
  // the lock, a writer working from a stale read drops the others' latest values).
  const child = field => cp.spawn(process.execPath, ['--input-type=module', '-e', `
    const M = await import(${JSON.stringify(marker)});
    for (let i = 0; i < 400; i++) M.mergeFormat(${JSON.stringify(file)}, { ${field}: i });
  `]);
  const kids = ['progress', 'reports', 'run'].map(child);
  const codes = kids.map(k => new Promise(r => k.on('exit', r)));
  return Promise.all(codes).then(c => {
    assert.deepEqual(c, [0, 0, 0]);
    assert.deepEqual(json(file), { base: 1, progress: 399, reports: 399, run: 399 });
    assert(!fs.existsSync(file + '.lock'), 'the lock is released');
  });
});

await check('a crashed writer\'s stale lock is broken; a marker that is not an object is an error, never "no marker"', () => {
  const dir = tmp(), file = path.join(dir, 'format.json');
  fs.mkdirSync(file + '.lock');
  const old = new Date(Date.now() - 60000);
  fs.utimesSync(file + '.lock', old, old);
  assert.equal(M.mergeFormat(file, { reports: 1 }), true);
  assert.deepEqual(json(file), { reports: 1 });
  assert.equal(M.mergeFormat(file, { reports: 1 }), false, 'nothing to write when the field is set');
  write(file, '[1]\n');
  assert.throws(() => M.mergeFormat(file, { reports: 1 }), M.FormatError);
});

await check('marking: a fresh run is marked; an adopted held run with a report and no view never is', () => {
  const fresh = tmp();
  write(path.join(fresh, 's-roast-code-1.md'), 'x'); write(path.join(fresh, 's-roast-code-1.view.json'), '{}');
  write(path.join(fresh, 'sdd/E-plan/final-review-inv-1.md'), finalMd); write(path.join(fresh, 'sdd/E-plan/final-review-inv-1.view.json'), finalView);
  write(path.join(fresh, 's-roast-code-1-assemble.md'), 'not a report');
  write(path.join(fresh, 'format.json'), JSON.stringify({ progress: 1 }) + '\n');
  assert.equal(M.markReports(fresh), 'marked');
  assert.deepEqual(json(path.join(fresh, 'format.json')), { progress: 1, reports: 1 });
  assert.equal(M.markReports(fresh), 'marked already');

  const held = tmp();
  write(path.join(held, 's-roast-code-1.md'), 'rendered before the views');
  write(path.join(held, 's-roast-code-2.md'), 'x'); write(path.join(held, 's-roast-code-2.view.json'), '{}');
  assert.match(M.markReports(held), /^not marked: 1 rendered report\(s\) without a view, first .*s-roast-code-1\.md$/);
  assert(!fs.existsSync(path.join(held, 'format.json')));

  const heldFinal = tmp();
  write(path.join(heldFinal, 'sdd/E-plan/final-review-inv-0.md'), finalMd);
  assert.match(M.markReports(heldFinal), /^not marked/);

  // A records directory it cannot list is not marked, never marked.
  assert.match(M.markReports(path.join(tmp(), 'missing')), /^not marked: cannot list/);
  const cli = cp.spawnSync(process.execPath, [marker, 'reports', '--records', held], { encoding: 'utf8' });
  assert.equal(cli.status, 0); assert.match(cli.stdout, /^not marked/);
});

const verdict = (file, ...args) => cp.spawnSync('bash', [rv, ...args, file], { encoding: 'utf8' });

await check('a marked run\'s report with no view is the typed refusal (exit 5), in every reading mode', () => {
  const run = tmp(), report = path.join(run, 'sdd/E-plan/final-review-inv-1.md');
  write(report, finalMd);
  write(path.join(run, 'format.json'), JSON.stringify({ progress: 1, reports: 1 }) + '\n');
  for (const args of [[], ['--keys'], ['--complete', '--source', 's1']]) {
    const r = verdict(report, ...args);
    assert.equal(r.status, 5, `${args}: ${r.stdout}${r.stderr}`);
    assert.match(r.stderr, /missing-view/);
  }
  const roast = path.join(run, 's-roast-code-1.md');
  write(roast, 'super-roast verdict: clean (0 nits)\n\n## Confirmed findings\n- none\n');
  assert.equal(verdict(roast, '--keys').status, 5);
  // An unknown reports format is refused too.
  write(path.join(run, 'format.json'), JSON.stringify({ reports: 2 }) + '\n');
  assert.equal(verdict(report).status, 5);
});

await check('an unmarked run, and the ordinary path, read the Markdown; a view that is not version 1 is refused', () => {
  const held = tmp(), report = path.join(held, 'sdd/E-plan/final-review-inv-1.md');
  write(report, finalMd);
  write(path.join(held, 'format.json'), JSON.stringify({ progress: 1 }) + '\n');
  const r = verdict(report);
  assert.equal(r.status, 0, r.stderr);
  assert.match(r.stdout, /^verdict: ready\nkind: final-review\n/);
  // The ordinary path: the per-ledger format.json beside the review (progress only), no run marker.
  const ws = tmp(), ordinary = path.join(ws, '.superpowers/sdd/E-plan/final-review-inv-1.md');
  write(ordinary, finalMd);
  write(path.join(ws, '.superpowers/sdd/E-plan/format.json'), JSON.stringify({ progress: 1 }) + '\n');
  assert.equal(verdict(ordinary, '--complete', '--source', 's1').status, 0);
  write(report.replace(/\.md$/, '.view.json'), JSON.stringify({ v: 2 }) + '\n');
  assert.equal(verdict(report).status, 5);
});

console.log(`${passed} passed, ${failed} failed`);
process.exit(failed ? 1 : 0);
