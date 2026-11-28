#!/usr/bin/env node
// The progress ledger's one writer, renderer and reader (sw-y7pu slice 6b).
//
// The records are the source: <ledger dir>/progress.jsonl, JSON Lines, one record per line,
// each {"v":1,"kind":...}. progress.md is their rendering, written only here, never parsed
// again once the records exist. records/format.json marks a run whose writer keeps records:
// {"progress":1}, with fields other slices own (run, reports) kept as they are.
//
// Kinds and their rendered line (the spellings every view reader has always read):
//   launch   {mechanism, epic, branch, integrationWorktree, runTag, invocationId, mergeCheck}
//            Launch: mechanism <m> · epic <e> · branch <b> · integrationWorktree <w> · runTag <t> · invocationId <i> · mergeCheck <c>
//   task     {task, ordinal, state}     Task <ordinal> (<task>): <state> [code-state]
//   merge    {task}                     Merge: <task> — complete [code-merge]
//   sweep    {value}                    Sweep: <value> [code-sweep]
//   carried  {text[, task, ordinal]}    <text>, verbatim: a line written before the records existed;
//            a Task line of another writer keeps its task and ordinal, read once at conversion
//
// Write order (a marker always means the sidecar exists): progress.jsonl, then progress.md,
// then format.json, each to a temporary file renamed into place.
//
// CLI:
//   progress-ledger.mjs read     --ledger <progress.md> --format <format.json>
//       prints {"marker":bool,"records":[...]} with the records, or {"marker":false,"legacy":"<view>"}
//       for a run written before the records; exit 3 when the marker is present and the sidecar
//       is missing or unreadable (the typed error), 2 on bad input.
//   progress-ledger.mjs snapshot --ledger <progress.md> --format <format.json> [--plan <plan.md>]
//       stdin: {"tasks":[{"task":id,"state":s}...],"sweep":"..."}; replaces the engine's own task,
//       merge and sweep records and keeps every other record.
//   (--format defaults to the marker beside the ledger, markerOf.)
//   progress-ledger.mjs append   --ledger <progress.md> [--format <format.json>] --plan <plan file> --records <base64> --sha256 <hex>
//       appends the records, a JSON array, after every existing one. The digest is of the decoded
//       bytes: a blob copied wrong (cut short, a character changed) is refused, exit 5, and so is
//       one longer than MAX_RECORDS_ARG characters, exit 6; the caller splits its batch below it.
//       A run on the text path (a non-empty view and no marker: a held run, or one from before
//       the records) stays on it: the records' lines are appended to the view alone, and no
//       records or marker are written. A fresh ledger starts with its header record (--plan).
//   progress-ledger.mjs note     --ledger <progress.md> --plan <plan file> --text <one line>
//       appends one prose line (kind text) the same way: the run's first write, before launch
//       (coordinator-workflow.md step 2's Context line), creates a fresh ledger on the records path.
//   progress-ledger.mjs digest   --ledger <progress.md> [--format <format.json>]
//       for a run that keeps records: the records the coordinator acts on, free text cut, one JSON
//       record per line after the header `# ledger-records: <kept> of <total> records` (a reader
//       tells an empty ledger from a lost or truncated echo). A recovery record over 4096
//       characters becomes {"kind":"recovery-gap","index":N}. Exit 7 when the run keeps no records
//       (read its view), 3 when it is marked and its records are missing.
//   progress-ledger.mjs summary  --ledger <progress.md> [--format <format.json>]
//       run-digest's ledger section for a run that keeps records: `# ledger-summary: <n> tail lines`,
//       then the counts line, then the view lines of the last n records the coordinator acts on
//       (n at most 15). Exit 7 when the run keeps no records (run-digest reads ledger-digest), 3 when
//       it is marked and its records are missing.
//   progress-ledger.mjs launch   --ledger <progress.md> --format <format.json> --set <field> <value>...
//       appends one launch record (every launch field, each given once).
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import crypto from 'node:crypto';
import { KINDS, KindError, entryState } from './progress-kinds.mjs';

const here = path.dirname(fileURLToPath(import.meta.url));
const vocab = JSON.parse(fs.readFileSync(path.join(here, 'vocabulary.json'), 'utf8'));
const LAUNCH_FIELDS = ['mechanism', 'epic', 'branch', 'integrationWorktree', 'runTag', 'invocationId', 'mergeCheck'];

export class LedgerError extends Error {
  constructor(code, message) { super(message); this.code = code; }
}

const oneLine = (field, s) => {
  if (typeof s !== 'string' || /[\r\n\u0000]/.test(s)) throw new LedgerError(2, `${field} must be one line of text`);
  return s;
};

// check refuses a record the renderer could not write back faithfully.
export function check(r) {
  if (!r || r.v !== 1) throw new LedgerError(2, 'record version must be 1');
  switch (r.kind) {
    case 'launch': for (const f of LAUNCH_FIELDS) oneLine(`launch.${f}`, r[f]); return r;
    case 'task':
      oneLine('task', r.task);
      if (!Number.isInteger(r.ordinal) || r.ordinal < 1) throw new LedgerError(2, `task ${r.task}: ordinal must be a positive integer`);
      if (!vocab.engineTaskStates.includes(r.state)) throw new LedgerError(2, `task ${r.task}: state ${JSON.stringify(r.state)} is not an engine task state`);
      return r;
    case 'merge': oneLine('task', r.task); return r;
    case 'sweep': oneLine('sweep', r.value); return r;
    default:
      if (KINDS[r.kind]) {
        try { KINDS[r.kind].render(r); } catch (e) { throw new LedgerError(2, `${r.kind}: ${e.message}`); }
        return r;
      }
      break;
    case 'carried':
      oneLine('carried', r.text);
      if (r.task !== undefined) { oneLine('task', r.task); if (!Number.isInteger(r.ordinal) || r.ordinal < 1) throw new LedgerError(2, 'carried task line needs its ordinal'); }
      return r;
  }
  throw new LedgerError(2, `unknown record kind ${JSON.stringify(r.kind)}`);
}

// renderLine is a record's one line in progress.md.
export function renderLine(r) {
  check(r);
  switch (r.kind) {
    case 'launch': return 'Launch: ' + LAUNCH_FIELDS.map(f => `${f} ${r[f]}`).join(' · ');
    case 'task': return `Task ${r.ordinal} (${r.task}): ${r.state} [code-state]`;
    case 'merge': return `Merge: ${r.task} — complete [code-merge]`;
    case 'sweep': return `Sweep: ${r.value} [code-sweep]`;
    case 'carried': return r.text;
  }
  return KINDS[r.kind].render(r);
}

export const render = records => records.map(r => renderLine(r) + '\n').join('');

export const serialize = records => records.map(r => JSON.stringify(check(r)) + '\n').join('');

export function parseRecords(text) {
  return text.split('\n').filter(l => l !== '').map((l, i) => {
    let r;
    try { r = JSON.parse(l); } catch (e) { throw new LedgerError(3, `progress.jsonl line ${i + 1}: ${e.message}`); }
    try { return check(r); } catch (e) { throw new LedgerError(3, `progress.jsonl line ${i + 1}: ${e.message}`); }
  });
}

// convertLegacy is the one place a view written before the records is parsed: on a run's first
// write, each line in the engine's own tagged forms becomes its typed record, and every other
// line a carried record, in order, so the converted records render the input byte for byte.
export function convertLegacy(view) {
  if (view === '') return [];
  const lines = view.endsWith('\n') ? view.slice(0, -1).split('\n') : view.split('\n');
  const out = lines.map(text => {
    let m = /^Task ([1-9][0-9]*) \(([^()\s]+)\): (.+) \[code-state\]$/.exec(text);
    if (m && vocab.engineTaskStates.includes(m[3])) return { v: 1, kind: 'task', task: m[2], ordinal: Number(m[1]), state: m[3] };
    m = /^Merge: (\S+) — complete \[code-merge\]$/.exec(text);
    if (m) return { v: 1, kind: 'merge', task: m[1] };
    m = /^Sweep: (.*) \[code-sweep\]$/.exec(text);
    if (m) return { v: 1, kind: 'sweep', value: m[1] };
    m = /^Launch: (.*)$/.exec(text);
    if (m) {
      const parts = m[1].split(' · '), r = { v: 1, kind: 'launch' };
      if (parts.length === LAUNCH_FIELDS.length && parts.every((p, i) => p.startsWith(LAUNCH_FIELDS[i] + ' '))) {
        parts.forEach((p, i) => { r[LAUNCH_FIELDS[i]] = p.slice(LAUNCH_FIELDS[i].length + 1); });
        if (renderLine(r) === text) return r;
      }
    }
    m = /^Task ([0-9]+) \(([^)]+)\):/.exec(text);
    if (m && Number(m[1]) >= 1) return { v: 1, kind: 'carried', text, task: m[2], ordinal: Number(m[1]) };
    return { v: 1, kind: 'carried', text };
  });
  if (render(out) !== (view.endsWith('\n') ? view : view + '\n')) throw new LedgerError(2, 'legacy view does not convert faithfully');
  return out;
}

const readIf = file => { try { return fs.readFileSync(file, 'utf8'); } catch (e) { if (e.code === 'ENOENT') return null; throw e; } };

// read is the ledger as a reader takes it: the records when the run keeps them; the legacy
// view when it was written before them; a typed error (exit 3) when the marker says records
// exist and they do not.
export function read(ledger, formatFile) {
  const format = readIf(formatFile);
  let marker = false;
  if (format !== null) {
    let f;
    try { f = JSON.parse(format); } catch (e) { throw new LedgerError(3, `${formatFile}: ${e.message}`); }
    marker = f.progress === 1;
  }
  const sidecar = readIf(sidecarOf(ledger));
  if (marker) {
    if (sidecar === null) throw new LedgerError(3, `missing-sidecar: ${formatFile} marks progress records, and ${sidecarOf(ledger)} is missing`);
    return { marker: true, records: parseRecords(sidecar) };
  }
  return { marker: false, legacy: readIf(ledger) ?? '' };
}

export const sidecarOf = ledger => path.join(path.dirname(ledger), 'progress.jsonl');
// markerOf is a ledger's records marker: format.json beside it, one per ledger. It is the one
// derivation the ordinary path's writer and readers use (the coordinator and ledger-digest pass
// no --format). The engine path passes its run's one marker, {records}/format.json, as --format:
// an engine run has one ledger.
export const markerOf = ledger => path.join(path.dirname(ledger), 'format.json');

function writeAtomic(file, data) {
  fs.mkdirSync(path.dirname(file), { recursive: true });
  const tmp = `${file}.${process.pid}.tmp`;
  fs.writeFileSync(tmp, data, { mode: 0o644 });
  fs.renameSync(tmp, file);
}

// current is the records a write starts from: the sidecar, or the legacy view converted once.
function current(ledger, formatFile) {
  const r = read(ledger, formatFile);
  return r.marker ? r.records : convertLegacy(r.legacy);
}

// commit writes records in the ruled order and marks the run, keeping every other format field.
export function commit(ledger, formatFile, records) {
  writeAtomic(sidecarOf(ledger), serialize(records));
  writeAtomic(ledger, render(records));
  const old = readIf(formatFile);
  let f = {};
  if (old !== null) {
    try { f = JSON.parse(old); } catch (e) { throw new LedgerError(3, `${formatFile}: ${e.message}`); }
    if (f === null || typeof f !== 'object' || Array.isArray(f)) throw new LedgerError(3, `${formatFile} is not an object`);
  }
  if (f.progress !== 1) writeAtomic(formatFile, JSON.stringify({ ...f, progress: 1 }) + '\n');
}

// planOrdinals reads the plan's task ordinals ("## Task <n>:" then "Bead: <id>"), as the
// snapshot always has: an existing record's ordinal stays authoritative.
function planOrdinals(plan) {
  const out = new Map();
  const text = plan ? readIf(plan) : null;
  if (text === null) return out;
  let n = 0;
  for (const line of text.split('\n')) {
    const h = /^## Task ([0-9]+):/.exec(line);
    if (h) { n = Number(h[1]); continue; }
    const b = /^Bead: (\S+)/.exec(line);
    if (b && n) out.set(b[1], n);
  }
  return out;
}

// snapshot replaces the engine's own records: one task record per task it reports (keeping a
// task's ordinal), a merge record for each completed one, and the one sweep record, after every
// other record, which keeps its place.
export function snapshot(records, input, ordinals) {
  const incoming = new Map(input.tasks.map(t => [t.task, t.state]));
  // The plan's ordinals first, then the first ordinal the ledger already gives a task, which
  // stays authoritative; a new task takes the next ordinal after every one seen.
  const ordinal = new Map(ordinals);
  let max = Math.max(0, ...ordinal.values());
  const seen = new Set();
  for (const r of records) {
    if ((r.kind === 'task' || r.kind === 'carried') && r.task !== undefined) {
      if (!seen.has(r.task)) { ordinal.set(r.task, r.ordinal); seen.add(r.task); }
      max = Math.max(max, r.ordinal);
    }
  }
  const kept = records.filter(r => !(r.kind === 'task' && incoming.has(r.task)) && !(r.kind === 'merge' && incoming.has(r.task)) && r.kind !== 'sweep');
  const fresh = [];
  for (const t of input.tasks) {
    if (!ordinal.has(t.task)) ordinal.set(t.task, ++max);
    fresh.push({ v: 1, kind: 'task', task: t.task, ordinal: ordinal.get(t.task), state: t.state });
    if (t.state === 'complete') fresh.push({ v: 1, kind: 'merge', task: t.task });
  }
  return [...kept, ...fresh, { v: 1, kind: 'sweep', value: input.sweep }];
}

// MAX_RECORDS_ARG bounds one --records argument well under Linux's 128 KiB per-argument limit.
export const MAX_RECORDS_ARG = 64 * 1024;

// decodeRecords is the --records argument as records, checked against its digest.
export function decodeRecords(b64, digest) {
  if (typeof b64 !== 'string' || b64.length > MAX_RECORDS_ARG) throw new LedgerError(6, `--records is longer than ${MAX_RECORDS_ARG} characters: split the batch`);
  if (!/^[A-Za-z0-9+/]*={0,2}$/.test(b64) || b64.length % 4) throw new LedgerError(5, '--records is not base64: copy it again exactly');
  const bytes = Buffer.from(b64, 'base64');
  const got = crypto.createHash('sha256').update(bytes).digest('hex');
  if (got !== digest) throw new LedgerError(5, `--records does not match --sha256 (got ${got}): copy the command again exactly`);
  let records;
  try { records = JSON.parse(bytes.toString('utf8')); } catch (e) { throw new LedgerError(2, `--records: ${e.message}`); }
  if (!Array.isArray(records) || !records.length) throw new LedgerError(2, '--records must be a non-empty JSON array');
  return records.map(check);
}

// The fields of an entry the coordinator acts on; free text (a reason, a finding, a detail, a
// command) stays on disk, as the legacy digest cut it.
const DIGEST_ENTRY = ['task', 'ordinal', 'form', 'range', 'review', 'blocker', 'parked', 'closed', 'basis', 'at', 'cause', 'cls', 'recurrenceId', 'outcome', 'parent', 'parents', 'waitFor', 'bead', 'blockerBead', 'fixPass'];

// digest is the records a resume reads, with their index in the ledger.
export function digest(records) {
  const out = [];
  records.forEach((r, index) => {
    switch (r.kind) {
      case 'entry': {
        const d = { kind: 'entry', index };
        for (const f of DIGEST_ENTRY) if (r[f] !== undefined) d[f] = r[f];
        out.push(d);
        return;
      }
      case 'recovery': {
        const raw = JSON.stringify(r.record);
        out.push(raw.length > 4096 ? { kind: 'recovery-gap', index } : { kind: 'recovery', index, record: r.record });
        return;
      }
      case 'merge-line': out.push({ ...r, index }); return;
      case 'human-action': out.push({ kind: 'human-action', index, task: r.task, text: r.text }); return;
      case 'edge-add': out.push({ kind: 'edge-add', index, dependent: r.dependent, blocker: r.blocker, source: r.source }); return;
    }
  });
  return out;
}

// summary is run-digest's ledger counts and tail from records, counted as run-digest counts a
// view: each task's latest state of landed (complete or landed; a verification-only completion
// counts when the task also merged), BLOCKED, pending retry or cancelled.
export const SUMMARY_TAIL = 15;
export function summary(records) {
  const state = new Map(), merged = new Set();
  for (const r of records) {
    if (r.kind === 'merge-line' && (r.outcome === undefined || r.outcome === null)) merged.add(r.task);
    let s = null;
    if (r.kind === 'entry') {
      const st = entryState(r);
      s = st === 'complete' ? (r.form === 'verification' ? 'V' : 'L') : st === 'landed' ? 'L' : st === 'BLOCKED' || st === 'BLOCKED-AUTH' ? 'B' : st === 'pending retry' ? 'P' : st === 'cancelled' ? 'C' : null;
    } else if (r.kind === 'task') {
      s = r.state === 'complete' || r.state === 'complete, parked' ? 'L' : r.state === 'BLOCKED' ? 'B' : r.state === 'pending retry' ? 'P' : null;
    }
    if (!s) continue;
    if (s === 'L') merged.add(r.task);
    state.set(r.task, s);
  }
  const c = { L: 0, B: 0, P: 0, C: 0, V: 0 };
  for (const [id, s] of state) { c[s]++; if (s === 'V' && merged.has(id)) c.L++; }
  const counts = `ledger: landed ${c.L} · failed/BLOCKED ${c.B} · pending retry ${c.P} · cancelled ${c.C}` + (c.V ? ` · verification-only ${c.V}` : '');
  const tail = digest(records).slice(-SUMMARY_TAIL).map(d => renderLine(records[d.index]));
  return { counts, tail };
}

// appendRecords adds records after every existing one. A fresh ledger (no view, or an empty one)
// starts on the records path with its header; a non-empty view with no marker (a held run) stays
// on the text path, and gets the records' lines appended to the view alone.
export function appendRecords(ledger, formatFile, plan, add) {
  const r = read(ledger, formatFile);
  if (!r.marker && r.legacy.trim() !== '') {
    writeAtomic(ledger, r.legacy + (r.legacy.endsWith('\n') ? '' : '\n') + render(add));
    return;
  }
  const have = r.marker ? r.records : [];
  if (!have.length && add[0]?.kind !== 'header' && typeof plan !== 'string') throw new LedgerError(2, 'a fresh ledger needs --plan for its header');
  const head = have.length || add[0]?.kind === 'header' ? [] : [check({ v: 1, kind: 'header', plan })];
  commit(ledger, formatFile, [...have, ...head, ...add]);
}

function args(argv) {
  const o = { fields: {} };
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--ledger' || a === '--format' || a === '--plan' || a === '--records' || a === '--sha256' || a === '--text') { o[a.slice(2)] = argv[++i]; continue; }
    if (a === '--set' && i + 2 < argv.length) {
      const f = argv[++i];
      if (!LAUNCH_FIELDS.includes(f) || f in o.fields) throw new LedgerError(2, `--set ${f}: not a launch field, or given twice`);
      o.fields[f] = argv[++i];
      continue;
    }
    throw new LedgerError(2, `unexpected argument ${a}`);
  }
  if (!o.ledger) throw new LedgerError(2, '--ledger is required');
  o.format ??= markerOf(o.ledger);
  return o;
}

function main(argv) {
  const [op, ...rest] = argv;
  const o = args(rest);
  switch (op) {
    case 'read': process.stdout.write(JSON.stringify(read(o.ledger, o.format)) + '\n'); return;
    case 'snapshot': {
      const input = JSON.parse(fs.readFileSync(0, 'utf8'));
      if (!Array.isArray(input.tasks) || typeof input.sweep !== 'string') throw new LedgerError(2, 'snapshot input needs tasks and sweep');
      commit(o.ledger, o.format, snapshot(current(o.ledger, o.format), input, planOrdinals(o.plan)));
      return;
    }
    case 'digest': {
      const r = read(o.ledger, o.format);
      if (!r.marker) throw new LedgerError(7, 'the run keeps no progress records: read the view (ledger-digest)');
      const d = digest(r.records);
      process.stdout.write(`# ledger-records: ${d.length} of ${r.records.length} records\n` + d.map(x => JSON.stringify(x) + '\n').join(''));
      return;
    }
    case 'summary': {
      const r = read(o.ledger, o.format);
      if (!r.marker) throw new LedgerError(7, 'the run keeps no progress records: read the view (ledger-digest)');
      const { counts, tail } = summary(r.records);
      process.stdout.write(`# ledger-summary: ${tail.length} tail lines\n${counts}\n` + tail.map(l => l + '\n').join(''));
      return;
    }
    case 'append':
      appendRecords(o.ledger, o.format, o.plan, decodeRecords(o.records, o.sha256));
      return;
    case 'note':
      appendRecords(o.ledger, o.format, o.plan, [check({ v: 1, kind: 'text', text: o.text })]);
      return;
    case 'launch': {
      const r = { v: 1, kind: 'launch' };
      for (const f of LAUNCH_FIELDS) r[f] = o.fields[f];
      commit(o.ledger, o.format, [...current(o.ledger, o.format), check(r)]);
      return;
    }
  }
  throw new LedgerError(2, `unknown operation ${op}`);
}

if (process.argv[1] && fileURLToPath(import.meta.url) === path.resolve(process.argv[1])) {
  try { main(process.argv.slice(2)); } catch (e) {
    process.stderr.write(`progress-ledger: ${e.message}\n`);
    process.exit(e instanceof LedgerError ? e.code : 1);
  }
}
