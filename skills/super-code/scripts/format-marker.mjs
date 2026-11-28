#!/usr/bin/env node
// A run's record-format marker (format.json): one JSON object, a field per record kind
// ("progress" from progress-ledger.mjs, "reports" from the report writers, sw-y7pu slice 6d).
// mergeFormat is its one writer: every caller merges its own fields under one lock, so two
// writers never drop each other's field. The engine's run-level {records}/format.json has a
// writer in Go effects and, through dispatch-text's fallback, one run from an agent's dispatch.
//
// CLI:
//   format-marker.mjs reports --records <dir>
//       marks the run's report views: sets "reports": 1 in <dir>/format.json, but only when every
//       report the run has already rendered has its view (<report>.view.json), so a held run that
//       adopted the writer midway is never marked and keeps reading its reports' Markdown. Prints
//       `marked`, `marked already` or `not marked: <why>`; anything it cannot read means not
//       marked, never marked. Exit 0 on any of those, 2 on bad input, 1 when the merge failed.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

export class FormatError extends Error {
  constructor(code, message) { super(message); this.code = code; }
}

const LOCK_STALE_MS = 10000, LOCK_WAIT_MS = 30000, LOCK_POLL_MS = 20;
const sleep = ms => Atomics.wait(new Int32Array(new SharedArrayBuffer(4)), 0, 0, ms);

// withLock runs f holding <file>.lock (a directory: mkdir is atomic). A lock older than
// LOCK_STALE_MS is a crashed writer's and is broken; waiting longer than LOCK_WAIT_MS throws.
export function withLock(file, f) {
  const lock = `${file}.lock`, start = Date.now();
  fs.mkdirSync(path.dirname(file), { recursive: true });
  for (;;) {
    try { fs.mkdirSync(lock); break; } catch (e) {
      if (e.code !== 'EEXIST') throw e;
      try { if (Date.now() - fs.statSync(lock).mtimeMs > LOCK_STALE_MS) { fs.rmdirSync(lock); continue; } } catch (s) { if (s.code !== 'ENOENT') throw s; continue; }
      if (Date.now() - start > LOCK_WAIT_MS) throw new FormatError(1, `${lock}: held longer than ${LOCK_WAIT_MS} ms`);
      sleep(LOCK_POLL_MS);
    }
  }
  try { return f(); } finally { try { fs.rmdirSync(lock); } catch { /* broken as stale by another writer */ } }
}

// readFormat is the marker's fields: {} when there is no file; an error when the file is not a
// JSON object, never "no marker".
export function readFormat(file) {
  let text;
  try { text = fs.readFileSync(file, 'utf8'); } catch (e) { if (e.code === 'ENOENT') return {}; throw e; }
  let f;
  try { f = JSON.parse(text); } catch (e) { throw new FormatError(3, `${file}: ${e.message}`); }
  if (f === null || typeof f !== 'object' || Array.isArray(f)) throw new FormatError(3, `${file} is not an object`);
  return f;
}

// mergeFormat sets fields in the marker, keeping every other field, under the lock; it writes
// nothing when they are set already. It returns whether it wrote.
export function mergeFormat(file, fields) {
  return withLock(file, () => {
    const old = readFormat(file);
    if (Object.entries(fields).every(([k, v]) => JSON.stringify(old[k]) === JSON.stringify(v))) return false;
    const tmp = `${file}.${process.pid}.tmp`;
    fs.writeFileSync(tmp, JSON.stringify({ ...old, ...fields }) + '\n', { mode: 0o644 });
    fs.renameSync(tmp, file);
    return true;
  });
}

// The reports a run renders, by their fixed names (contracts.go RoastReportPath and
// FinalReviewPath), each with its view beside it.
// TODO(6c1): take the run's rendered reports from run.json's recorded report pointers instead.
const ROAST_REPORT = /^.+-roast-[a-z]+-[0-9]+\.md$/;
const FINAL_REVIEW = /^final-review-[A-Za-z0-9][A-Za-z0-9_-]*\.md$/;
export const viewOf = report => report.replace(/\.md$/, '.view.json');

function renderedReports(records) {
  const out = fs.readdirSync(records).filter(n => ROAST_REPORT.test(n)).map(n => path.join(records, n));
  let plans = [];
  try { plans = fs.readdirSync(path.join(records, 'sdd')).filter(n => n.endsWith('-plan')); } catch (e) { if (e.code !== 'ENOENT') throw e; }
  for (const p of plans) {
    const dir = path.join(records, 'sdd', p);
    out.push(...fs.readdirSync(dir).filter(n => FINAL_REVIEW.test(n)).map(n => path.join(dir, n)));
  }
  return out;
}

export function markReports(records) {
  let reports;
  try { reports = renderedReports(records); } catch (e) { return `not marked: cannot list the run's reports: ${e.message}`; }
  const bare = reports.filter(r => !fs.existsSync(viewOf(r)));
  if (bare.length) return `not marked: ${bare.length} rendered report(s) without a view, first ${bare[0]}`;
  return mergeFormat(path.join(records, 'format.json'), { reports: 1 }) ? 'marked' : 'marked already';
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) {
  const [op, flag, records, ...rest] = process.argv.slice(2);
  if (op !== 'reports' || flag !== '--records' || !records || rest.length) {
    process.stderr.write('usage: format-marker.mjs reports --records <dir>\n');
    process.exit(2);
  }
  try { process.stdout.write(markReports(records) + '\n'); } catch (e) {
    process.stderr.write(`format-marker: ${e.message}\n`);
    process.exit(1);
  }
}
