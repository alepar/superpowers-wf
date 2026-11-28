// The ordinary path's progress record kinds (sw-y7pu slice 6b2a): each has typed fields only,
// and progress-ledger.mjs renders its line from them, in the spellings the coordinator has
// always written. Free text (a reason, a finding, a detail) is a field, never a line.
//
// A kind is { check(r), render(r) }: check throws on a record the renderer could not write back
// faithfully; render is the line. The one prose kind, `text`, is a line no reader parses.
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const here = path.dirname(fileURLToPath(import.meta.url));
const vocab = JSON.parse(fs.readFileSync(path.join(here, 'vocabulary.json'), 'utf8'));

export class KindError extends Error {}
const bad = m => { throw new KindError(m); };
const line = (f, v) => (typeof v === 'string' && v !== '' && !/[\r\n\u0000]/.test(v) ? v : bad(`${f} must be one non-empty line`));
const opt = (f, v) => (v === undefined || v === null ? undefined : line(f, v));
const list = (f, v, empty = false) => (Array.isArray(v) && (empty || v.length) ? v.map((x, i) => line(`${f}[${i}]`, x)) : bad(`${f} must be a${empty ? '' : ' non-empty'} list`));
const bool = (f, v) => (v === undefined || typeof v === 'boolean' ? !!v : bad(`${f} must be a boolean`));
const oneOf = (f, v, set) => (set.includes(v) ? v : bad(`${f} must be one of ${set.join(', ')}`));
// A commit id: the full one a merge or fix report recorded, or an abbreviation carried from a
// text-path ledger. Never a ref name.
const sha = (f, v) => (typeof v === 'string' && /^[0-9a-f]{7,40}$/.test(v) ? v : bad(`${f} must be a commit id`));

// A range is the two recorded commits, never a symbolic range: commits <base7>..<head7>.
export const range = r => `commits ${sha('range.base', r?.base).slice(0, 7)}..${sha('range.head', r?.head).slice(0, 7)}`;
// A landed entry keeps the ids as recorded: a text-path resume reads its head back for the
// closure re-check, so it is never abbreviated.
const exactRange = r => (r === undefined || r === null ? undefined : `commits ${sha('range.base', r.base)}..${sha('range.head', r.head)}`);
const cause = c => (c === undefined || c === null ? '' : ` [cause: ${line('cause', c).length <= 80 && !/[[\]]/.test(c) ? c : bad('cause must be at most 80 characters without brackets')}]`);

// An entry's rest of line, by its form.
const FORMS = {
  verification: r => `complete (verification-only, reviewed acceptance evidence; ${({ resume: 'tracker closure reconciled on resume', 'no-landing': 'no Git landing', 'tracker-closed': 'tracker reports closed' })[oneOf('basis', r.basis, ['resume', 'no-landing', 'tracker-closed'])]})`,
  'already-merged': r => oneOf('at', r.at, ['resume', 'finish']) === 'resume'
    ? `complete (${r.range ? range(r.range) + ', ' : ''}already merged into ${line('branch', r.branch)} — tracker closure reconciled on resume)`
    : `complete (already merged into ${line('branch', r.branch)} — tracker reports closed at Finish reconciliation${bool('parked', r.parked) ? ', 1 parked' : ''})`,
  reentry: r => `complete (already merged into ${line('branch', r.branch)} before this re-entry — bead closed, no new review${bool('parked', r.parked) ? ', 1 parked' : ''})`,
  merged: r => `complete (${range(r.range)}, ${bool('fixPass', r.fixPass) ? 'fix pass' : 'review clean'})`,
  parked: r => `${bool('closed', r.closed) ? 'complete' : 'parked finding'} (${range(r.range)}, fix pass, 1 parked — ` +
    (r.reason !== undefined ? `reason: ${line('reason', r.reason)} — finding: ${line('finding', r.finding)})` : `reason and finding elided: see ${line('report', r.report)})`),
  landed: r => `landed (${[exactRange(r.range), opt('review', r.review) && 'review ' + r.review, opt('blocker', r.blocker) && 'blocker ' + r.blocker, bool('parked', r.parked) && 'parked', 'tracker closure unconfirmed'].filter(Boolean).join(', ')})`,
  released: r => `released — blocker bead ${line('bead', r.bead)} closed`,
  minor: r => r.text !== undefined ? `minor (deferred): ${line('text', r.text)}`
    : `minor (deferred): ${opt('cls', r.cls) ? '[' + r.cls + '] ' : ''}text elided — see ${line('review', r.review)} [recurrence-id: ${line('recurrenceId', r.recurrenceId)}]`,
  cancelled: r => `cancelled (parent ${line('parent', r.parent)} ${line('reason', r.reason)})`,
  stacked: r => `stacked on ${list('parents', r.parents).join(', ')} (dispatched at implementation-done)`,
  'fix-pass': r => {
    const outcome = oneOf('outcome', r.outcome, ['FIXED', 'BLOCKED']);
    const evidence = r.evidence !== undefined ? (r.finding !== undefined ? `; report evidence only: ${line('evidence', r.evidence)}` : '; report evidence only') : '';
    const head = r.finding !== undefined ? line('finding', r.finding) : `finding elided — see ${line('review', r.review)}`;
    return `fix pass ${outcome} (${head}${evidence}${r.range ? '; ' + range(r.range) : ''})`;
  },
  'blocked-auth': r => `BLOCKED-AUTH — permission refused, coverage lost this run: ${line('cmd', r.cmd)}`,
  waiting: r => r.detail !== undefined ? `waiting on ${line('waitFor', r.waitFor)} — RESOLVE: ${line('detail', r.detail)}`
    : `waiting on ${line('waitFor', r.waitFor)} — RESOLVE (detail elided — recorded on bead ${line('bead', r.bead)})`,
  'pending-retry': r => r.detail !== undefined ? `pending retry${cause(r.cause)} — RESOLVE: ${line('detail', r.detail)}`
    : `pending retry${cause(r.cause)} — RESOLVE (clarification elided — recorded on bead ${line('bead', r.bead)} via bd comments; blocker bead ${line('blockerBead', r.blockerBead)})`,
  blocked: r => r.detail !== undefined ? `BLOCKED${cause(r.cause)} — ${line('detail', r.detail)}`
    : `BLOCKED${cause(r.cause)} — detail elided (blocker bead ${line('blockerBead', r.blockerBead)}; triage ${bool('bounced', r.bounced) ? 'second RESOLVE bounced to ESCALATE' : 'ESCALATE'})`,
};

// The state a form records, from the vocabulary: what a reader classifies an entry by.
export const FORM_STATE = {
  verification: 'complete', 'already-merged': 'complete', reentry: 'complete', merged: 'complete',
  parked: r => (r.closed ? 'complete' : 'parked finding'), landed: 'landed', released: 'released', minor: 'minor (deferred)',
  cancelled: 'cancelled', stacked: 'stacked on', 'fix-pass': 'fix pass', 'blocked-auth': 'BLOCKED-AUTH', waiting: 'waiting on',
  'pending-retry': 'pending retry', blocked: 'BLOCKED',
};
export const entryState = r => { const s = FORM_STATE[r.form]; return typeof s === 'function' ? s(r) : s; };

const mergeTail = o => o === undefined || o === null ? '' : o === 'blocker' ? ' → blocker' : o === 'auth-refused' ? ' → auth-refused' : typeof o === 'object' && o.held !== undefined ? ` → held: ${line('held', o.held)}` : bad('outcome must be blocker, auth-refused or {held}');

export const KINDS = {
  header: { render: r => `# SDD ledger — plan: ${line('plan', r.plan)}` },
  entry: {
    render: r => {
      line('task', r.task);
      if (r.ordinal !== null && !(Number.isInteger(r.ordinal) && r.ordinal >= 1)) bad('ordinal must be a positive integer or null');
      const form = FORMS[r.form] ?? bad(`unknown entry form ${JSON.stringify(r.form)}`);
      if (!vocab.ordinaryTaskStates.includes(entryState(r))) bad(`entry state ${entryState(r)} is not in the vocabulary`);
      return `Task ${r.ordinal ?? '?'} (${r.task}): ${form(r)}`;
    },
  },
  'merge-line': {
    render: r => {
      const files = list('rebaseConflictFiles', r.rebaseConflictFiles, true);
      return `Merge: ${line('task', r.task)} — rebase ${files.length ? `conflict: ${files.length} files` : 'clean'} · seam-review ${oneOf('seam', r.seam, ['none', 'fixed', 'cleared'])} · check ${oneOf('check', r.check, ['none', 'pass', 'fail', 'fail→fixed'])}${mergeTail(r.outcome)}`;
    },
  },
  'merge-cleanup': { render: r => `Merge-cleanup: ${line('task', r.task)} — removed byte-identical untracked copies from the integration worktree before merging: ${list('removed', r.removed).join(', ')}` },
  cleanup: { render: r => { if (!Number.isInteger(r.exit)) bad('cleanup exit must be an integer'); return `Cleanup: ${line('task', r.task)} — ${list('lines', r.lines).join('; ')}`; } },
  recovery: { render: r => (r.record && typeof r.record === 'object' && !Array.isArray(r.record) ? `Recovery: ${JSON.stringify(r.record)}` : bad('recovery record must be an object')) },
  'edge-add': { render: r => `Edge add: ${line('dependent', r.dependent)} <- ${line('blocker', r.blocker)} (${line('source', r.source)}) — ${opt('why', r.why) ?? 'reason elided'}` },
  'human-action': { render: r => `Human action: ${line('task', r.task)} — ${opt('text', r.text) ?? 'detail elided'}` },
  'launch-args': { render: r => (r.args && typeof r.args === 'object' && !Array.isArray(r.args) ? `Launch: args ${JSON.stringify(r.args)}` : bad('launch args must be an object')) },
  'sweep-baseline': { render: r => `Sweep baseline: ${opt('summary', r.summary) ?? 'summary elided'}` },
  split: { render: r => `Split: ${line('task', r.task)} → ${list('kids', r.kids).join(', ')}` },
  'split-unconfirmed': { render: r => `Split unconfirmed: ${line('task', r.task)} — exit 4 (by-hand path); bd readiness decides` },
  'split-refused': { render: r => `Split refused: ${line('task', r.task)} — ${opt('why', r.why) ?? 'reason elided'}` },
  'split-partial': { render: r => `Split partial: ${line('task', r.task)} — filed ${list('kids', r.kids, true).join(', ') || 'none'}` },
  'process-sweep': {
    render: r => {
      const n = f => (Number.isInteger(r[f]) && r[f] >= 0 ? r[f] : bad(`${f} must be a count`));
      const facts = list('facts', r.facts, true);
      return `Process sweep: ${n('stopped')} stopped · ${n('survived')} survived · ${n('unknown')} unknown · ${n('kept')} kept${facts.length ? ' — ' + facts.join('; ') : ''}`;
    },
  },
  // Finish's sweep summary: the sweep's own report text with the coordinator's comparison, prose
  // in one field; absent when it was elided.
  'sweep-result': { render: r => `Sweep: ${sweepText(r)}` },
  metrics: { render: r => `Metrics: ${metrics(r)}` },
  'final-review': { render: r => `Final review: ${finalReview(r)}` },
  // Prose a person reads and no reader parses (Recurring, detector, Edge audit and cut lines,
  // surface notes).
  text: { render: r => line('text', r.text) },
};

// sweepText is a sweep-result record's summary as the final reviewer reads it.
export const sweepText = r => opt('summary', r.summary) ?? "summary elided — see the sweep dispatch's own report";

// Finish's four Metrics records, one per aspect, in the order the coordinator writes them. An
// aspect whose Finish ledger re-read was unavailable records what this invocation alone knew.
const count = (r, f) => (Number.isInteger(r[f]) && r[f] >= 0 ? r[f] : bad(`${f} must be a count`));
const ids = (f, v) => '[' + list(f, v, true).join(', ') + ']';
export const METRICS_ASPECTS = ['merges', 'completions', 'fix-pass', 'ledger-check'];
function metrics(r) {
  const aspect = oneOf('aspect', r.aspect, METRICS_ASPECTS);
  if (r.unavailable !== undefined) {
    const u = r.unavailable && typeof r.unavailable === 'object' ? r.unavailable : bad('unavailable must be an object');
    return `UNAVAILABLE (${aspect}) — the Finish ledger re-read returned null or unavailable transport (${line('status', u.status)}); no ledger counts derived; ` +
      `this invocation only: completed ${count(u, 'completed')} (parked ${count(u, 'parked')}) · escalated ${count(u, 'escalated')} · pending retry ${count(u, 'pendingRetry')} · append-failed ${count(u, 'appendFailed')}; known historical FIXED ${count(u, 'historicalFixed')} (supported records only)`;
  }
  switch (aspect) {
    case 'merges':
      return `merges ${count(r, 'merges')} · merge-failed ${count(r, 'mergeFailed')} · rebase-conflicts ${count(r, 'rebaseConflicts')} · seam-reviews ${count(r, 'seamReviews')} (fixed ${count(r, 'seamFixed')}) · check-fails ${count(r, 'checkFails')} (fixed ${count(r, 'checkFixed')})`;
    case 'completions':
      return `completions — review clean ${count(r, 'reviewClean')} · after fix pass ${count(r, 'fixPass')} · parked ${count(r, 'parked')} · re-entry closes ${count(r, 'reentry')} · dispatched early ${count(r, 'stacked')} · cancelled ${count(r, 'cancelled')}` +
        (count(r, 'verification') ? ' · verification-only ' + r.verification : '');
    case 'fix-pass':
      return `fix-pass — entered ${count(r, 'entered')} · FIXED ${count(r, 'fixed')} · BLOCKED ${count(r, 'blocked')} (legacy event lines); durable attempts ${count(r, 'attempts')} · historical FIXED ${count(r, 'historicalFixed')}; repaired findings unavailable (use scope-dispositions --project)`;
    default: {
      const landed = count(r, 'landed'), completed = count(r, 'completed');
      const ledgerOnly = list('ledgerOnly', r.ledgerOnly, true), completedOnly = list('completedOnly', r.completedOnly, true);
      const check = ledgerOnly.length || completedOnly.length
        ? `${landed === 0 ? 'METRICS INVALID — ' : ''}landed≠completed: ${landed} vs ${completed} — ledger-only ${ids('ledgerOnly', ledgerOnly)} · completed-only ${ids('completedOnly', completedOnly)}`
        : 'ok';
      const git = r.gitOnly === undefined && r.ledgerOnlyGit === undefined ? '' : ` · git-only ${ids('gitOnly', r.gitOnly)} · ledger-only-git ${ids('ledgerOnlyGit', r.ledgerOnlyGit)}`;
      return `ledger-check ${check} · append-failed ${count(r, 'appendFailed')} · append-retried ${count(r, 'appendRetried')} · scope: observed ledger; completed after available tracker reconciliation${git} · gaps: ${list('gaps', r.gaps, true).join('; ') || 'none in observed sources'}`;
    }
  }
}

// Finish's final-review mode: how the whole-epic review ran, or why it could not.
const FINAL_REVIEW_UNAVAILABLE = { identity: 'invocation identity persistence unavailable', source: 'captured source commits unavailable', guard: 'source guard refused; partial bundle preserved' };
const FINAL_REVIEW_SINGLE = { 'clusters-rejected': 'inputs fit; clusters.json rejected — direct inputs', 'assembler-unavailable': 'assembler unavailable', capped: 'no usable clusters — capped' };
function finalReview(r) {
  switch (oneOf('mode', r.mode, ['unavailable', 'bounded', 'single', 'split'])) {
    case 'unavailable': return `unavailable (${FINAL_REVIEW_UNAVAILABLE[oneOf('cause', r.cause, Object.keys(FINAL_REVIEW_UNAVAILABLE))]})`;
    case 'bounded': return 'bounded (captured source available; omission provenance unavailable)';
  }
  if (r.mode === 'single' && r.basis !== undefined) return `single (${FINAL_REVIEW_SINGLE[oneOf('basis', r.basis, Object.keys(FINAL_REVIEW_SINGLE))]})`;
  return `${r.mode} (inputs ${count(r, 'inputsK')}K ${r.mode === 'single' ? '<=' : '>'} 40% of ${count(r, 'windowK')}K) · clusters ${count(r, 'clusters')}`;
}
