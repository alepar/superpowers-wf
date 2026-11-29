#!/usr/bin/env node
// The run record's one writer, renderer and reader (sw-y7pu slice 6c).
//
// run.json beside run.md is the source: one JSON object, {"v":2, ...}. run.md is its rendering,
// written only here and never parsed again once run.json exists. records/format.json marks a run
// whose writer keeps the record: {"run":1}, merged without dropping the fields other writers own
// (progress, reports).
//
// Write order (a marker always means the record exists): run.json, then run.md, then format.json,
// each to a temporary file renamed into place. A marker without run.json is the typed error, exit 3.
//
// A run whose run.md exists without the marker (a held run, or one from before the record) stays on
// the text path: every write verb exits 7 and the caller applies its own text edit, as before. Only
// `create --fresh` starts the record over such a file (the fresh path writes run.md over a carried
// one).
//
// The record (every field the engine writes; an unknown field is refused at write, exit 2, and so is
// a value that is not one line):
//   {v:2, title:{skill, slug},
//    fields:[{name, value}],                 single-valued, in first-write order, each name once
//    codeBuckets: null | {completed:[], escalated:[], pendingRetry:[], parked:[],   bead ids
//                         stalled:bool|null, review:Review|null, sweep:Sweep|null,
//                         worktreesKept:[abs paths], externalChange:str|null},
//    approvals:[{type, data}]}               data is the record's JSON object
// Field values are typed by FIELDS below: flags {planOneShot, skipPlanRoast, skipCodeRoast,
// autonomous} booleans; phase {token, skipped}; roastCodeExit {kind, detail}; roastCodeCapped
// {round, report, keys, stopped}; the rest strings. The buckets' Review is {verdict, text} and
// Sweep {status, passed, failed, errors, sha, text} (sw-y7pu 6c3).
//
// The engine still writes roastCodeExit, roastCodeCapped, review and sweep as text. The writer
// parses that text once, through run-legacy-facts.awk (the one parser of it, which legacy run.md
// files are read through too), keeps the typed value, and refuses text that does not render back
// to itself (exit 2). run.md shows the text, so its bytes are what the writer was given.
//
// CLI (every verb takes --run <run.md>; --format defaults to format.json beside it):
//   create [--fresh]           stdin: {skill, slug, flags:{...}, phase, epic?, codeMechanism, runTag,
//                              context, idea, branch, base}. An existing record or run.md is left
//                              alone, exit 0, unless --fresh.
//   set --field F [--value V]  the value, or stdin when --value is absent; replaced by name.
//   phase --token T            T may end " (skipped)"; stdin, when not empty, is the resolved tier
//                              models as JSON, rendered into the models field.
//   buckets                    stdin: {completed, escalated, pendingRetry, parked, stalled, review,
//                              sweep, kept:[abs paths]}: the launch's snapshot. completed accumulates
//                              (earlier ids first, minus any now escalated, pending a retry or parked);
//                              the others are replaced; kept paths join worktreesKept, deduplicated by
//                              equality.
//   buckets-fallback           stdin: {stalled, review, kept}: the legacy outer write, a no-op when a
//                              snapshot already wrote completed.
//   bucket --key K [--value V] one scalar bucket field (sweep, externalChange), value as for set.
//   approve --type T           stdin: the record's JSON object, appended.
//   read                       {"marker":true,"record":{...}}, or {"marker":false,"legacy":"<run.md>"}
//                              (empty legacy text when there is no run.md); exit 3 when marked and
//                              run.json is missing.
//   get --field F              the field's rendered value, empty when absent. For a run without the
//                              marker, the legacy reader: the FIRST `F: ` line's value, its whole tail
//                              (a duplicate line after it is ignored; readRunField and every
//                              first-line reader agree, report-status's awk took the last).
//   facts                      the run's facts for the readers that act on them (report-status,
//                              run-digest, run-marker, compare-runs), one per line, tab-separated,
//                              the value last (it is one line; it may hold a tab):
//                                field <name> <value>       a named field, rendered (flags, phase and
//                                                           the typed fields below excepted)
//                                exit, capped, cappedkey, review, sweep
//                                                           the typed fields, as run-legacy-facts.awk
//                                                           prints them (its header lists them)
//                                flag <name> <t|f>          one per flag
//                                phase <token> <0|1>        the token and whether it was skipped
//                                buckets                    the codeBuckets block exists
//                                bucket <key> <value>       a scalar bucket field (stalled,
//                                                           externalChange, worktreesKept)
//                                item <key> <id>            one per id of a list bucket (completed,
//                                                           escalated, pendingRetry, parked)
//                                list <key>                 a list bucket exists (it may be empty)
//                                parked <kind> <0|1> <text> a parked-block item; 1 when it resolves
//                                                           on the sweep (legacy runs only)
//                              From the record for a marked run; for a run without it, from run.md
//                              through the legacy reader: the first line of a field, the blocks as
//                              report-status read them. No reader parses run.md text again.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { mergeFormat, FormatError } from '../../super-code/scripts/format-marker.mjs';
import { spawnSync } from 'node:child_process';

const here = path.dirname(fileURLToPath(import.meta.url));
const vocab = JSON.parse(fs.readFileSync(path.join(here, '..', '..', 'super-code', 'scripts', 'vocabulary.json'), 'utf8'));

export class RecordError extends Error {
  constructor(code, message) { super(message); this.code = code; }
}

// FIELDS are the single-valued fields the engine writes, in the creation header's order first.
const FLAGS = ['planOneShot', 'skipPlanRoast', 'skipCodeRoast', 'autonomous'];
export const FIELDS = ['flags', 'phase', 'models', 'epic', 'codeMechanism', 'runTag', 'context', 'idea', 'branch', 'base',
  'predecessor', 'depth', 'roastCodeExit', 'roastCodeCapped', 'scopeGrade', 'sweepFix', 'productDone', 'baseAbsorbed',
  'amendUnfiled', 'root', 'handoff', 'finishSuite', 'coordinator'];
const LISTS = ['completed', 'escalated', 'pendingRetry', 'parked'];
const SCALARS = ['sweep', 'externalChange'];

const oneLine = (what, s) => {
  if (typeof s !== 'string' || /[\r\n\u0000]/.test(s)) throw new RecordError(2, `${what} must be one line of text`);
  return s;
};

// typedFacts runs run-legacy-facts.awk over a few lines of run.md text: the typed facts of a
// value the engine wrote as text.
function typedFacts(lines) {
  const r = spawnSync('awk', ['-f', path.join(here, 'run-legacy-facts.awk')], { input: lines.join('\n') + '\n', encoding: 'utf8' });
  if (r.status !== 0) throw new RecordError(1, `run-legacy-facts.awk: ${r.error ? r.error.message : r.stderr}`);
  return r.stdout.split('\n').filter(Boolean).map(l => l.split('\t'));
}
const exitKind = k => vocab.roastCodeExits.includes(k) || /^degraded-[a-z][a-z-]*$/.test(k);
function roastCodeExitOf(v) {
  if (typeof v === 'string') {
    const f = typedFacts([`roastCodeExit: ${oneLine('roastCodeExit', v)}`]).find(x => x[0] === 'exit');
    v = { kind: f[1], detail: f.slice(2).join('\t') };
  }
  if (!v || typeof v !== 'object' || typeof v.kind !== 'string' || typeof v.detail !== 'string' || Object.keys(v).length !== 2)
    throw new RecordError(2, 'roastCodeExit must be {kind, detail}');
  if (!exitKind(v.kind)) throw new RecordError(2, `roastCodeExit: ${JSON.stringify(v.kind)} is not a roastCodeExit kind`);
  oneLine('roastCodeExit detail', v.detail);
  return v;
}
function roastCodeCappedOf(v) {
  if (typeof v === 'string') {
    const text = oneLine('roastCodeCapped', v);
    const f = typedFacts([`roastCodeCapped: ${text}`]);
    const c = f.find(x => x[0] === 'capped');
    v = { round: c[2] === '' ? null : Number(c[2]), report: c.slice(4).join('\t'), keys: f.filter(x => x[0] === 'cappedkey').map(x => x.slice(2).join('\t')), stopped: null };
    if (show('roastCodeCapped', v) !== text) throw new RecordError(2, `roastCodeCapped ${JSON.stringify(text)} is not <keys or capped-round-N> · <report>`);
  }
  if (!v || typeof v !== 'object' || !(v.round === null || Number.isSafeInteger(v.round)) || typeof v.report !== 'string' ||
      !Array.isArray(v.keys) || v.keys.some(k => typeof k !== 'string') || !(v.stopped === null || typeof v.stopped === 'boolean'))
    throw new RecordError(2, 'roastCodeCapped must be {round, report, keys, stopped}');
  return v;
}
// reviewOf and sweepOf type the buckets' review and sweep text.
// TODO(sw-uc53): the code child's sweep is free text, parsed here once as a transitional step;
// once super-code types it at the source, the writer takes the typed sweep instead.
function reviewOf(text) {
  const f = typedFacts(['codeBuckets:', `  review: ${oneLine('review', text)}`]).find(x => x[0] === 'review');
  return { verdict: f[1], text };
}
function sweepOf(text) {
  const f = typedFacts(['codeBuckets:', `  sweep: ${oneLine('sweep', text)}`]).find(x => x[0] === 'sweep');
  const n = x => x === '' ? null : Number(x);
  return { status: f[1], passed: n(f[2]), failed: n(f[3]), errors: n(f[4]), sha: f[5] === '' ? null : f[5], text };
}
// The awk trims what it reads: a value it would change is not one line of plain text.
const exact = (what, typed, text) => { if (typed.text !== text) throw new RecordError(2, `${what} ${JSON.stringify(text)} has surrounding blanks`); return typed; };

// RECORD_V is the record's version. Version 1 (6c1 to 6c2b) kept roastCodeExit, roastCodeCapped
// and the buckets' review and sweep as text; version 2 (6c3) keeps them typed.
const RECORD_V = 2;
// upgrade reads a version 1 record (a run held across 6c3): its four text values are typed once,
// through the same parser a write uses, and its next write saves it as version 2. A text it
// cannot type is refused, as a write of it would be.
function upgrade(r) {
  r.v = RECORD_V;
  for (const f of r.fields) if ((f.name === 'roastCodeExit' || f.name === 'roastCodeCapped') && typeof f.value === 'string') f.value = checkValue(f.name, f.value);
  const b = r.codeBuckets;
  if (b && typeof b.review === 'string') b.review = reviewOf(b.review);
  if (b && typeof b.sweep === 'string') b.sweep = sweepOf(b.sweep);
  return r;
}

function checkValue(name, v) {
  if (!FIELDS.includes(name)) throw new RecordError(2, `unknown run field ${JSON.stringify(name)}`);
  switch (name) {
    case 'flags':
      if (!v || typeof v !== 'object' || FLAGS.some(f => typeof v[f] !== 'boolean') || Object.keys(v).length !== FLAGS.length)
        throw new RecordError(2, `flags must be ${FLAGS.join(', ')}, each a boolean`);
      return v;
    case 'phase': {
      if (!v || typeof v !== 'object' || typeof v.skipped !== 'boolean') throw new RecordError(2, 'phase must be {token, skipped}');
      if (!vocab.runPhases.includes(v.token)) throw new RecordError(2, `phase ${JSON.stringify(v.token)} is not a run phase`);
      return v;
    }
    case 'roastCodeExit': {
      const e = roastCodeExitOf(v);
      if (typeof v === 'string' && show(name, e) !== v) throw new RecordError(2, `roastCodeExit ${JSON.stringify(v)} is not <kind> or <kind> (<detail>)`);
      return e;
    }
    case 'roastCodeCapped': return roastCodeCappedOf(v);
    default: return oneLine(name, v);
  }
}

// render is run.md, from the record: the title, the fields in order (a blank line after context,
// as the creation header always had), the codeBuckets block, then the approvals block.
export function render(r) {
  const out = [`# ${r.title.skill} run — ${r.title.slug}`, ''];
  for (const { name, value } of r.fields) {
    out.push(`${name}: ${show(name, value)}`);
    if (name === 'context') out.push('');
  }
  const b = r.codeBuckets;
  if (b) {
    out.push('codeBuckets:');
    for (const k of LISTS) if (b[k] !== null && b[k] !== undefined) out.push(`  ${k}: ${b[k].join(', ')}`);
    if (b.stalled !== null && b.stalled !== undefined) out.push(`  stalled: ${b.stalled}`);
    if (b.review !== null && b.review !== undefined) out.push(`  review: ${b.review.text}`);
    if (b.sweep !== null && b.sweep !== undefined) out.push(`  sweep: ${b.sweep.text}`);
    if (b.worktreesKept && b.worktreesKept.length) out.push(`  worktreesKept: ${b.worktreesKept.join(', ')}`);
    if (b.externalChange !== null && b.externalChange !== undefined) out.push(`  externalChange: ${b.externalChange}`);
  }
  if (r.approvals.length) {
    out.push('approvals:');
    for (const a of r.approvals) out.push(`- ${a.type} · ${JSON.stringify(a.data)}`);
  }
  return out.join('\n') + '\n';
}

function show(name, v) {
  if (name === 'flags') return FLAGS.map(f => `${f}=${v[f] ? 't' : 'f'}`).join(' ');
  if (name === 'phase') return v.token + (v.skipped ? ' (skipped)' : '');
  if (name === 'roastCodeExit') return v.kind + (v.detail !== '' ? ` (${v.detail})` : '');
  if (name === 'roastCodeCapped')
    return [v.keys.length ? v.keys.join(', ') : `capped-round-${v.round}`, v.report, ...(v.stopped === null ? [] : [v.stopped ? 'stopped' : 'proceeded'])].join(' · ');
  return v;
}

export const markerOf = run => path.join(path.dirname(run), 'format.json');
export const recordOf = run => path.join(path.dirname(run), 'run.json');
const readIf = f => { try { return fs.readFileSync(f, 'utf8'); } catch (e) { if (e.code === 'ENOENT') return null; throw e; } };

function formatOf(formatFile) {
  const raw = readIf(formatFile);
  if (raw === null) return {};
  let f;
  try { f = JSON.parse(raw); } catch (e) { throw new RecordError(3, `${formatFile}: ${e.message}`); }
  if (f === null || typeof f !== 'object' || Array.isArray(f)) throw new RecordError(3, `${formatFile} is not an object`);
  return f;
}

// load is the run's state: {marker:true, record} or {marker:false, legacy} (legacy null when there is
// no run.md). A marker without run.json is exit 3.
export function load(run, formatFile) {
  const marked = formatOf(formatFile).run === 1;
  if (marked) {
    const raw = readIf(recordOf(run));
    if (raw === null) throw new RecordError(3, `missing-record: ${formatFile} marks the run record, and ${recordOf(run)} is missing`);
    let r;
    try { r = JSON.parse(raw); } catch (e) { throw new RecordError(3, `${recordOf(run)}: ${e.message}`); }
    if (!r || (r.v !== 1 && r.v !== RECORD_V)) throw new RecordError(3, `${recordOf(run)} is not a version 1 or ${RECORD_V} run record`);
    return { marker: true, record: r.v === 1 ? upgrade(r) : r };
  }
  return { marker: false, legacy: readIf(run) };
}

function writeAtomic(file, data) {
  const tmp = `${file}.tmp-${process.pid}`;
  fs.writeFileSync(tmp, data, { mode: 0o644 });
  fs.renameSync(tmp, file);
}

// commit writes the record, then run.md rendered from it, then the marker.
export function commit(run, formatFile, r) {
  fs.mkdirSync(path.dirname(run), { recursive: true });
  writeAtomic(recordOf(run), JSON.stringify(r) + '\n');
  writeAtomic(run, render(r));
  // The marker's other writers (progress-ledger.mjs, the report views) take the same lock
  // (format-marker.mjs mergeFormat), so none drops another's field.
  try { mergeFormat(formatFile, { run: 1 }); } catch (e) { throw e instanceof FormatError ? new RecordError(e.code, e.message) : e; }
}

// editable is the record a write verb changes: exit 7 for a run on the text path.
function editable(run, formatFile) {
  const s = load(run, formatFile);
  if (s.marker) return s.record;
  if (s.legacy !== null) throw new RecordError(7, `text-path: ${run} has no record; the caller edits it as before`);
  throw new RecordError(2, `${run} does not exist; create it first`);
}

export function setField(r, name, value) {
  value = checkValue(name, value);
  const i = r.fields.findIndex(f => f.name === name);
  if (i >= 0) r.fields[i] = { name, value };
  else if (name === 'models') {
    const p = r.fields.findIndex(f => f.name === 'phase');
    r.fields.splice(p + 1, 0, { name, value });
  } else r.fields.push({ name, value });
  return r;
}

export function create(input) {
  const r = { v: RECORD_V, title: { skill: oneLine('skill', input.skill), slug: oneLine('slug', input.slug) }, fields: [], codeBuckets: null, approvals: [] };
  setField(r, 'flags', input.flags);
  setField(r, 'phase', parsePhaseToken(input.phase));
  if (input.epic) setField(r, 'epic', input.epic);
  for (const f of ['codeMechanism', 'runTag', 'context', 'idea', 'branch', 'base']) setField(r, f, input[f] ?? '');
  return r;
}

const parsePhaseToken = t => {
  oneLine('phase', t);
  const skipped = t.endsWith(' (skipped)');
  return { token: skipped ? t.slice(0, -' (skipped)'.length) : t, skipped };
};

// modelsLine is the models field for a resolved tier map: the lightest tier first, "harness
// defaults" when none resolved, as of the phase being written.
function modelsLine(raw, token) {
  let m;
  try { m = JSON.parse(raw); } catch { m = null; }
  const tiers = m && typeof m === 'object' ? ['light', 'standard', 'strong', 'top'].filter(t => m[t] != null).map(t => `${t}=${m[t]}`).join(' ') : raw.replace(/\n/g, ' ');
  return `${tiers || 'harness defaults'} (as of phase ${token}; wf status shows the current map)`;
}

const emptyBuckets = () => ({ completed: null, escalated: null, pendingRetry: null, parked: null, stalled: null, review: null, sweep: null, worktreesKept: [], externalChange: null });
const ids = (what, v) => {
  if (!Array.isArray(v) || v.some(x => typeof x !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9._:-]*$/.test(x))) throw new RecordError(2, `${what} must be a list of bead ids`);
  return v;
};
const keep = (b, kept) => {
  if (!Array.isArray(kept) || kept.some(p => typeof p !== 'string' || !path.isAbsolute(p) || /[\r\n\u0000]/.test(p))) throw new RecordError(2, 'kept must be a list of absolute paths');
  for (const p of kept) if (!b.worktreesKept.includes(p)) b.worktreesKept.push(p);
};

export function buckets(r, s) {
  const b = r.codeBuckets ?? emptyBuckets();
  const gone = new Set([...ids('escalated', s.escalated), ...ids('pendingRetry', s.pendingRetry), ...ids('parked', s.parked)]);
  const completed = [];
  for (const id of [...(b.completed ?? []), ...ids('completed', s.completed)]) if (!gone.has(id) && !completed.includes(id)) completed.push(id);
  Object.assign(b, { completed, escalated: s.escalated, pendingRetry: s.pendingRetry, parked: s.parked });
  if (typeof s.stalled !== 'boolean') throw new RecordError(2, 'stalled must be a boolean');
  b.stalled = s.stalled;
  b.review = exact('review', reviewOf(s.review), s.review);
  b.sweep = exact('sweep', sweepOf(s.sweep), s.sweep);
  keep(b, s.kept ?? []);
  r.codeBuckets = b;
  return r;
}

export function bucketsFallback(r, s) {
  if (r.codeBuckets && r.codeBuckets.completed !== null) return r;
  const b = r.codeBuckets ?? emptyBuckets();
  if (typeof s.stalled !== 'boolean') throw new RecordError(2, 'stalled must be a boolean');
  b.stalled = s.stalled;
  b.review = exact('review', reviewOf(s.review || 'none'), s.review || 'none');
  keep(b, s.kept ?? []);
  r.codeBuckets = b;
  return r;
}

export function bucket(r, key, value) {
  if (!SCALARS.includes(key)) throw new RecordError(2, `bucket field ${JSON.stringify(key)} is not one a writer sets alone`);
  const b = r.codeBuckets ?? emptyBuckets();
  b[key] = key === 'sweep' ? exact('sweep', sweepOf(value), value) : oneLine(key, value);
  r.codeBuckets = b;
  return r;
}

export function approve(r, type, data) {
  if (!/^[a-z][a-z0-9-]*$/.test(type)) throw new RecordError(2, `approval type ${JSON.stringify(type)} is not a record kind`);
  if (!data || typeof data !== 'object' || Array.isArray(data)) throw new RecordError(2, 'an approval record is a JSON object');
  r.approvals.push({ type, data });
  return r;
}

const LIST_BUCKETS = new Set(['completed', 'escalated', 'pendingRetry', 'parked']);
const fact = (...parts) => parts.join('\t');

// facts is the run's facts (see the CLI notes): from the record, or from run.md's text through the
// legacy reader.
export function facts(state) {
  const out = [];
  if (state.marker) {
    const r = state.record;
    for (const { name, value } of r.fields) {
      if (name === 'flags') { for (const f of FLAGS) out.push(fact('flag', f, value[f] ? 't' : 'f')); continue; }
      if (name === 'phase') { out.push(fact('phase', value.token, value.skipped ? '1' : '0')); continue; }
      if (name === 'roastCodeExit') { out.push(fact('exit', value.kind, value.detail)); continue; }
      if (name === 'roastCodeCapped') {
        out.push(fact('capped', 'code', value.round === null ? '' : String(value.round), value.stopped === null ? '' : value.stopped ? '1' : '0', value.report));
        for (const k of value.keys) out.push(fact('cappedkey', 'code', k));
        continue;
      }
      out.push(fact('field', name, show(name, value)));
    }
    const b = r.codeBuckets;
    if (b) {
      out.push('buckets');
      for (const k of LISTS) if (b[k] !== null && b[k] !== undefined) { out.push(fact('list', k)); for (const id of b[k]) out.push(fact('item', k, id)); }
      if (b.stalled !== null && b.stalled !== undefined) out.push(fact('bucket', 'stalled', String(b.stalled)));
      if (b.review !== null && b.review !== undefined) out.push(fact('review', b.review.verdict, b.review.text));
      if (b.sweep !== null && b.sweep !== undefined) {
        const w = b.sweep, n = x => x === null ? '' : String(x);
        out.push(fact('sweep', w.status, n(w.passed), n(w.failed), n(w.errors), w.sha ?? '', w.text));
      }
      if (b.externalChange !== null && b.externalChange !== undefined) out.push(fact('bucket', 'externalChange', b.externalChange));
      if (b.worktreesKept && b.worktreesKept.length) out.push(fact('bucket', 'worktreesKept', b.worktreesKept.join(', ')));
    }
    return out;
  }
  return legacyFacts(state.legacy ?? '');
}

// legacyFacts is the facts of a run.md written without the record: run-legacy-facts.awk, the one
// reader of run.md text (report-status runs it with awk alone), over the text.
export function legacyFacts(text) {
  const r = spawnSync('awk', ['-f', path.join(here, 'run-legacy-facts.awk')], { input: text, encoding: 'utf8' });
  if (r.status !== 0) throw new RecordError(1, `run-legacy-facts.awk: ${r.error ? r.error.message : r.stderr}`);
  return r.stdout.split('\n').filter(Boolean);
}

// get is a field's rendered value: from the record, or the legacy reader's first line.
export function get(state, name) {
  if (state.marker) {
    const f = state.record.fields.find(x => x.name === name);
    return f ? show(name, f.value) : '';
  }
  for (const line of (state.legacy ?? '').split('\n')) if (line.startsWith(name + ': ')) return line.slice(name.length + 2);
    else if (line === name + ':') return '';
  return '';
}

function main(argv) {
  const verb = argv[0];
  const opt = {};
  for (let i = 1; i < argv.length; i++) {
    const a = argv[i];
    if (a === '--fresh') { opt.fresh = true; continue; }
    if (!a.startsWith('--') || i + 1 >= argv.length) throw new RecordError(2, `bad argument ${a}`);
    opt[a.slice(2)] = argv[++i];
  }
  if (!opt.run) throw new RecordError(2, 'usage: run-record.mjs <verb> --run <run.md> [--format <format.json>] ...');
  const run = opt.run, formatFile = opt.format ?? markerOf(run);
  const stdin = () => { try { return fs.readFileSync(0, 'utf8'); } catch { return ''; } };
  const json = what => { const t = stdin(); try { return JSON.parse(t); } catch (e) { throw new RecordError(2, `${what}: stdin is not JSON: ${e.message}`); } };
  const value = () => opt.value ?? stdin().replace(/\n$/, '');
  switch (verb) {
    case 'create': {
      const s = load(run, formatFile);
      if ((s.marker || s.legacy !== null) && !opt.fresh) return;
      commit(run, formatFile, create(json('create')));
      return;
    }
    case 'set': commit(run, formatFile, setField(editable(run, formatFile), opt.field, value())); return;
    case 'phase': {
      const r = editable(run, formatFile);
      const p = parsePhaseToken(opt.token);
      setField(r, 'phase', p);
      const raw = stdin();
      if (raw.trim() !== '') setField(r, 'models', modelsLine(raw, opt.token));
      commit(run, formatFile, r);
      return;
    }
    case 'buckets': commit(run, formatFile, buckets(editable(run, formatFile), json('buckets'))); return;
    case 'buckets-fallback': commit(run, formatFile, bucketsFallback(editable(run, formatFile), json('buckets-fallback'))); return;
    case 'bucket': commit(run, formatFile, bucket(editable(run, formatFile), opt.key, value())); return;
    case 'approve': commit(run, formatFile, approve(editable(run, formatFile), opt.type, json('approve'))); return;
    case 'read': process.stdout.write(JSON.stringify(load(run, formatFile)) + '\n'); return;
    case 'get': { const v = get(load(run, formatFile), opt.field); if (v !== '') process.stdout.write(v + '\n'); return; }
    case 'facts': { const f = facts(load(run, formatFile)); if (f.length) process.stdout.write(f.join('\n') + '\n'); return; }
    default: throw new RecordError(2, `unknown verb ${verb}`);
  }
}

if (process.argv[1] && fs.realpathSync(process.argv[1]) === fileURLToPath(import.meta.url)) {
  try { main(process.argv.slice(2)); } catch (e) {
    if (e instanceof RecordError) { console.error('run-record: ' + e.message); process.exit(e.code); }
    console.error('run-record: ' + (e.stack || e)); process.exit(1);
  }
}
