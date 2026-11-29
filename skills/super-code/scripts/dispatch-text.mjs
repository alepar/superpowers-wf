// dispatch-text.mjs — the exact dispatch text the Workflow coordinator would send, for the
// ordinary-subagent coordinator (coordinator-subagents.md). Its prompt builders live in
// coordinator.js; this loads that script with stubbed runtime hooks and calls them, so the two
// paths never drift.
// Invoked through ./dispatch-text (bash wrapper, checks for node). Usage: --help.
// Exit codes: 0 ok, 2 bad input, 3 coordinator.js could not be loaded.
//
// Loading: coordinator.js is a Workflow script body (top-level await, no exports). Its prompt
// builders are function declarations, hoisted over the whole body, and the state they read is
// declared before the round loop. So a `return` of the builders goes just before the first top-level
// `while (true) {`; the rest of the body stays in place, unreachable. Everything before the return runs
// against an `agent` stub that returns null (the Resume ledger read degrades as on a null dispatch).
import { readFileSync, writeFileSync, mkdirSync, readdirSync, lstatSync, rmSync, existsSync } from 'node:fs'
import { dirname, join, resolve, posix } from 'node:path'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import { fileURLToPath } from 'node:url'
import assemblyArchive from './assembly-archive.cjs'
const { validateFailedAssembly, boundedReport } = assemblyArchive
import collectionRecords from '../../super-auto/scripts/collection-records.cjs'
import { read as readProgress, appendRecords, markerOf, renderLine } from './progress-ledger.mjs'
import { sweepText } from './progress-kinds.mjs'
const { clusterStateGaps, runScope, ownRecord, archiveOf } = collectionRecords

const OUT_OF_RANGE_SAMPLE = 20
const here = dirname(fileURLToPath(import.meta.url))
const codeSkill = resolve(here, '..')
const skillsRoot = resolve(codeSkill, '..')

const USAGE = `usage: dispatch-text --ledger <progress.md> [--stdout | --out <file>] <kind> [options]

Writes the dispatch text for one agent to <ledger dir>/dispatch/<label>.md (or --out) and prints
its path; spawn the agent with "Read <path> and follow it exactly." --stdout prints the text.
Run, epic, branch, integration worktree and mergeCheck come from the ledger's last Launch: line.

kinds and options:
  implement         --id ID --n N [--parents P1,P2] [--reentry] [--recut]
  review            --id ID --n N --base SHA --head SHA [--result-file F]
                    (verification-only: the implementer JSON RESULT supplies completionKind,
                    sourceTree, evidence and requiredLiveChecks)
  verification-close --id ID --result-file F (the accepted verification basis)
  fix               --id ID --n N --base SHA --kind review|seam|check --finding-file F
  seam-review       --id ID --n N --base SHA --merge-base SHA --head SHA --overlap F1,F2
                    (an overlap entry "consumes <id>" names a consumed blocker, not a file)
  check-fix-review  --id ID --n N --pre-fix-head SHA --head SHA --errors-file F
  merge             --id ID --n N --base SHA [--stacked] [--seam-cleared] [--review-bead ID]
                    [--resolved-bead ID] [--consumes ID1,ID2]
  plan              --ids ID1,ID2 [--mode ready|rest|refill] [--reentry-ids ID1,ID2]
  triage            --id ID --blocker BEAD
  check-evidence    --results-file F
                    (JSON array of {dispatch, result} replies; outputs the shared Workflow
                    classification, retaining source/check provenance and evidence gaps)
  assemble          --consumer final-review|roast-code|history|assess --instance I
                    [--threshold N] [--base SHA] [--head SHA] [--spec P1,P2] [--engine-result]
                    (--engine-result: roast-code has an engine handout with result and permission instructions)
  review-inputs     --base SHA --head SHA --out-dir DIR [--review-run-file captured/run.md]
                    [--exclude-trees T1,T2 [--import-trees SCRIPT [--declared-dir DIR]]]
                    (captured-Git selection, slices and generated-input provenance; exit 3 unavailable;
                    a changed path under an excluded tree is left out and counted per tree, except
                    the files import-trees SCRIPT reports patched there: those are selected, sliced
                    against their baselines and listed in patchedImports)
  bounded-review   --base SHA --head SHA --selection FILE --draft FILE --coverage FILE --out FILE
                    (preserve bounded draft and coverage; write a forced incomplete final report)
  bind-review-source --read | --base SHA --head SHA [--artifact PATH]
                    (persist immutable invocation source; refuse existing artifact writes)
  final-review      --mode single|cluster|seam|stub --base SHA --head SHA [--dir D] [--capped] [--sweep F|deferred]
                    [--metrics F] [--cluster N --name NAME] [--reviewed N1,N2|none] [--unreviewed F]
                    (single: --sweep/--metrics default to the ledger's last Sweep: line and last four
                    Metrics: lines; cluster needs --dir --cluster --name; seam needs --dir --reviewed,
                    the clusters whose review returned a verdict; stub needs --reviewed --unreviewed;
                    --unreviewed F holds one unreviewed entry per line)

common options:
  --quiet             omit the output-path announcement after writing dispatch text
  --plan <file>        the plan file (default: <ledger dir>/<epic>-plan.md)
  --test-paths P1,P2   config.testPaths, when the run set one
  --run-tag T          groups the enclosing run (default: the Launch: line's runTag, else the epic)
  --invocation-id I     must match the persisted Launch invocationId for review output
  --epic, --branch, --worktree, --merge-check   override the Launch: line`

const FLAGS = new Set(['stdout', 'quiet', 'reentry', 'recut', 'stacked', 'seam-cleared', 'capped', 'help', 'read', 'engine-result'])
function fail(msg) { process.stderr.write(`dispatch-text: ${msg}\n`); process.exit(2) }
function parse(argv) {
  const o = { _: [] }
  for (let i = 0; i < argv.length; i++) {
    const a = argv[i]
    if (!a.startsWith('--')) { o._.push(a); continue }
    const k = a.slice(2)
    if (FLAGS.has(k)) { o[k] = true; continue }
    if (i + 1 >= argv.length) fail(`${a} needs a value`)
    o[k] = argv[++i]
  }
  return o
}
const list = s => (s ? String(s).split(',').map(x => x.trim()).filter(Boolean) : [])

// `Launch: mechanism ordinary-subagents · epic <id> · branch <b> · integrationWorktree <p> · … ·
// mergeCheck <cmd or none>`; the Workflow form `Launch: args {json}` is read too.
function launchFrom(ledgerText) {
  const lines = ledgerText.split('\n').filter(l => l.trim().startsWith('Launch:'))
  if (!lines.length) return {}
  const line = lines[lines.length - 1].trim().replace(/^Launch:\s*/, '')
  if (line.startsWith('args ')) {
    try { return launchOfArgs(JSON.parse(line.slice(5))) } catch { return {} }
  }
  const f = {}
  for (const part of line.split(' · ')) {
    const m = part.match(/^(\S+)\s+(.*)$/)
    if (m) f[m[1]] = m[2].trim()
  }
  return { epic: f.epic, branch: f.branch, worktree: f.integrationWorktree, runTag: f.runTag, invocationId: f.invocationId, mergeCheck: f.mergeCheck, sweep: f.sweep, reviewBase: f.reviewBase, reviewHead: f.reviewHead, reviewRunFile: f.reviewRunFile }
}

// The Workflow coordinator's launch arguments (a launch-args record, or a `Launch: args` line).
const launchOfArgs = a => ({ epic: a.epicId, branch: a.integrationBranch, worktree: a.integrationWorktree, runTag: a.runTag, invocationId: a.invocationId, sweep: a.deferSweep ? 'deferred' : undefined, mergeCheck: a.config?.mergeCheck, testPaths: a.config?.testPaths, reviewBase: a.reviewBase, reviewHead: a.reviewHead, reviewRunFile: a.reviewRunFile })

// The ledger's last `Sweep: ` line (text after the prefix) and the last four `Metrics: ` lines (the
// Workflow appends exactly four, in one batch), as Finish passes them to the final-review builder.
const lastSweep = t => { const m = t.split('\n').filter(l => l.startsWith('Sweep: ')); return m.length ? m[m.length - 1].slice(7).trim() : null }
const lastMetrics = t => t.split('\n').filter(l => l.startsWith('Metrics: ')).slice(-4)
// The same from records: the last sweep-result (or the engine's sweep record), the last four metrics.
const recordSweep = rs => { const r = rs.filter(x => x.kind === 'sweep-result' || x.kind === 'sweep').pop(); return !r ? null : r.kind === 'sweep' ? r.value : sweepText(r) }

function loadBuilders(cfg) {
  let src
  try { src = readFileSync(join(codeSkill, 'coordinator.js'), 'utf8') } catch (e) { console.error(`dispatch-text: cannot read coordinator.js: ${e.message}`); process.exit(3) }
  // Rendering uses initialized declarations, then returns before operational Resume/Launch.
  // Keep the whole source for hoisted real builders; no public startup bypass or fake identity.
  const cut = src.search(/^\/\/ Resume from the ledger, read once before the round loop:/m)
  if (cut < 0) { console.error('dispatch-text: coordinator.js has no operational Resume boundary'); process.exit(3) }
  const ret = `return { SWEEP_DEFERRED, CHECK_EVIDENCE_VIEW, REVIEW_RESULT_VIEW, planPrompt, implementPrompt, taskReviewPrompt, fixPrompt, seamReviewPrompt, checkFixReviewPrompt, finalReviewPrompt, finalClusterReviewPrompt, finalSeamReviewPrompt, finalReviewStubPrompt, mergePrompt, triagePrompt, assemblePrompt, assembleOutDir, reviewBeadOf, mergeCheckCommand, recordCheckEvidence, classifyCheckEvidence, verificationClosePrompt, verificationProblem }\n`
  const body = (src.slice(0, cut) + ret + src.slice(cut)).replace(/^export const meta/m, 'const meta')
  const AsyncFunction = Object.getPrototypeOf(async function () {}).constructor
  const fn = new AsyncFunction('args', 'agent', 'log', 'phase', 'pipeline', 'parallel', 'budget', 'workflow', body)
  const noop = () => {}
  const operational = () => { throw new Error('dispatch-text: builder rendering attempted an operational dispatch') }
  return fn(cfg, operational, noop, operational, operational, operational, undefined, undefined)
}

// Mechanical captured-Git selection only. This path exits before loading Workflow builders.
// Collection metadata remains the authority; directory names alone never grant an exemption.
function reviewInputs(repo, base, head, out, current = null, trees = [], importTrees = null, declaredDir = null) {
  const git = (...args) => execFileSync('git', ['--literal-pathspecs', ...args], { cwd: repo, stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 64 * 1024 * 1024 })
  // A changed path under an excluded tree (vendored dependencies) is never sliced: the
  // definition declares the trees, and the selection reports each one's file count.
  const treeOf = p => trees.find(t => p.startsWith(t + '/'))
  const hash = bytes => createHash('sha256').update(bytes).digest('hex')
  const safe = p => typeof p === 'string' && p !== '' && !p.includes('\\') && !p.includes('\0') && !posix.isAbsolute(p) && p.split('/').every(s => s && s !== '.' && s !== '..')
  const idOK = id => typeof id === 'string' && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(id)
  const gaps = [], gap = text => { if (!gaps.includes(text)) gaps.push(text) }
  for (const sha of [base, head]) {
    if (!/^[0-9a-f]{40,64}$/.test(String(sha))) fail('review-inputs needs full captured --base and --head commits')
    try { if (git('rev-parse', '--verify', sha + '^{commit}').toString().trim() !== sha) throw Error() }
    catch (e) { fail('review-inputs cannot verify captured commit ' + sha + (e.message ? ': ' + (e.code ? e.code + ': ' : '') + e.message.trim() : '')) }
  }
  try {
    const entries = readdirSync(out)
    const emptySlices = entries.length === 1 && entries[0] === 'slices' && lstatSync(join(out, 'slices')).isDirectory() && !lstatSync(join(out, 'slices')).isSymbolicLink() && readdirSync(join(out, 'slices')).length === 0
    if (lstatSync(out).isSymbolicLink() || (entries.length && !emptySlices)) fail('review-inputs refuses existing partial output; preserve it: ' + out)
  } catch (e) { if (e.code !== 'ENOENT') fail(e.message) }
  // Files the range patched under an excluded tree come back as ordinary inputs: import-trees
  // names them, and its diff holds each one against its baseline. A failure is bad input.
  let patchedImports = [], patchedSlices = new Map()
  if (importTrees && trees.length) {
    const it = (...args) => execFileSync('bash', [importTrees, ...args, ...(declaredDir ? ['--declared-dir', declaredDir] : []), base, head, ...trees], { cwd: repo, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 256 * 1024 * 1024 })
    try {
      const listed = JSON.parse(it('trees')).trees
      if (!Array.isArray(listed)) throw Error('no trees array')
      patchedImports = listed.flatMap(t => t.patched ?? [])
      if (patchedImports.length) {
        const chunks = it('diff').split(/^(?=diff --git )/m)
        for (const p of patchedImports) {
          const chunk = chunks.find(c => c.startsWith('diff --git a/' + p + ' b/' + p + '\n'))
          if (chunk !== undefined) patchedSlices.set(p, chunk)
        }
      }
    } catch (e) { fail('review-inputs cannot run import-trees ' + importTrees + ': ' + (e.message ?? '').trim() + (e.stderr ? ': ' + String(e.stderr).trim() : '')) }
  } else if (importTrees) fail('review-inputs --import-trees needs --exclude-trees')
  mkdirSync(out, { recursive: true })
  const changed = git('diff', '--no-renames', '--name-only', '-z', base + '..' + head).toString().split('\0').filter(Boolean)
  // Range relevance rule: the one place that decides whether a run.md is in the captured range.
  // Paths and mirror-origin status only; an origin is relevant solely through a relevant mirror.
  const changedSet = new Set(changed)
  const reviewsDir = run => posix.join(posix.dirname(run), 'reviews')
  // A run that keeps the run record is its run.json and format.json as much as its run.md.
  const pathRelevant = run => run === current?.run || changedSet.has(run) || changedSet.has(run + '.collection-origin.json') ||
    changedSet.has(posix.join(posix.dirname(run), 'run.json')) || changedSet.has(posix.join(posix.dirname(run), 'format.json')) ||
    changed.some(p => p === reviewsDir(run) || p.startsWith(reviewsDir(run) + '/'))
  const reReadOrigins = new Set()
  const relevant = run => pathRelevant(run) || reReadOrigins.has(run)
  // Run-scoped gap sink: run-attributed problems buffer until origins are authenticated, then
  // go to blocking gaps (relevant run) or informational outOfRange. Unattributed problems use gap().
  const outOfRange = [], pending = []
  let buffering = true
  const classify = (run, text) => { if (relevant(run)) gap(text); else if (!outOfRange.includes(text)) outOfRange.push(text) }
  const runGap = (run, text) => { if (buffering) pending.push({ run, text }); else classify(run, text) }
  let currentIdentity = null, currentHistoryPristine = true
  const pristine = record => Object.keys(record).every(k => ['invocationId', 'workspace', 'reviewPath', 'review', 'required', 'settled'].includes(k)) &&
    record.invocationId === current?.invocationId && record.workspace === current?.workspace &&
    record.reviewPath === current?.reviewPath && record.review === 'pending' && record.settled === false
  // committedApprovals: a committed run's approval records at revision. A run that keeps the run
  // record reads its committed run.json, which must be committed in the same commit as the run.md
  // it renders (the last commit touching either touches both); a marker without run.json, or the
  // two committed apart, is a gap. A run written before it reads run.md's approvals block.
  function committedApprovals(revision, run, text, tree, blob) {
    const dir = posix.dirname(run), json = posix.join(dir, 'run.json'), format = posix.join(dir, 'format.json')
    let marked = false
    if (tree.has(format)) { try { marked = JSON.parse(blob(format).toString())?.run === 1 } catch { throw Error('unreadable format.json') } }
    if (!tree.has(json)) {
      if (marked) throw Error('format.json marks the run record but run.json is not committed')
      return collectionRecords.legacyApprovalRecords(text)
    }
    const last = p => git('log', '-1', '--format=%H', revision, '--', p).toString().trim()
    if (last(json) !== last(run)) throw Error('run.json and run.md are not committed in the same commit')
    let rec
    try { rec = JSON.parse(blob(json).toString()) } catch { throw Error('unparsable run.json') }
    // Approvals are the same in both versions (version 2 typed four fields outside them).
    if (!rec || ![1, 2].includes(rec.v) || !Array.isArray(rec.approvals)) throw Error('run.json is not a version 1 or 2 run record')
    return rec.approvals.map((a, index) => ({ type: a?.type, data: a?.data, index, line: '- ' + a?.type + ' · ' + JSON.stringify(a?.data) }))
  }
  function snapshot(revision, onlyRun = null) {
    let valid = true
    const snapshotGap = (run, text) => { valid = false; runGap(run, text) }
    const tree = new Map(git('ls-tree', '-r', '-z', revision).toString().split('\0').filter(Boolean).map(entry => {
      const tab = entry.indexOf('\t'), [mode, type, oid] = entry.slice(0, tab).split(' ')
      return [entry.slice(tab + 1), { mode, type, oid }]
    }))
    const blob = p => {
      const entry = tree.get(p)
      if (!entry || entry.type !== 'blob' || !['100644', '100755'].includes(entry.mode)) throw Error('missing or non-regular captured file: ' + p)
      return git('cat-file', 'blob', entry.oid)
    }
    const archives = [], claims = new Map(), saved = new Map(), collections = []
    for (const run of tree.keys()) {
      if (posix.basename(run) !== 'run.md' || (onlyRun !== null && run !== onlyRun)) continue
      let text
      try { text = blob(run).toString() } catch (e) { snapshotGap(run, revision + ': ' + e.message); continue }
      const latest = new Map(), identities = new Map(), savedHashes = new Map(), history = new Map()
      // A successor's run.md carries its predecessor's rows: only this run's
      // count (collection-records.cjs runScope; repository-relative here).
      const scope = runScope(run, { records: posix.dirname(run) })
      // The approval records: the committed run.json's when the run keeps the run record
      // (format.json "run":1 or run.json beside run.md, sw-y7pu 6c), else run.md's approvals block.
      let records
      try { records = committedApprovals(revision, run, text, tree, blob) } catch (e) { snapshotGap(run, revision + ':' + run + ': ' + e.message); continue }
      const collectionRecs = records.filter(rec => rec.type === 'review-collection')
      for (const rec of collectionRecs) {
        const where = rec.lineNo !== undefined ? String(rec.lineNo) : 'approvals[' + rec.index + ']'
        try {
          if (rec.malformed) throw Error(rec.reason === 'json' ? 'unparsable record JSON' : 'record outside approvals or invalid prefix')
          const r = rec.data
          if (!r || !idOK(r.invocationId) || typeof r.workspace !== 'string' || !posix.isAbsolute(r.workspace) ||
              !(r.reviewPath === null || (typeof r.reviewPath === 'string' && posix.isAbsolute(r.reviewPath))) ||
              typeof r.review !== 'string' || !r.review.trim() || typeof r.settled !== 'boolean' ||
              !Array.isArray(r.required) || !r.required.every(safe) ||
              !(r.complete === undefined || typeof r.complete === 'boolean') ||
              !(r.gaps === undefined || (Array.isArray(r.gaps) && r.gaps.every(g => typeof g === 'string' && g))) ||
              !(r.files === undefined || (Array.isArray(r.files) && r.files.every(f => f && safe(f.path) && /^[a-f0-9]{64}$/.test(f.sha256))))) throw Error('invalid collection fields')
          if (r.complete && (!r.settled || !Array.isArray(r.gaps) || r.gaps.length ||
              (r.reviewPath === null ? r.review !== 'no work landed' : !r.files?.some(f => f.path === 'final-review-' + r.invocationId + '.md')))) throw Error('invalid complete collection fields')
          if (!ownRecord(r, scope)) continue
          const identity = JSON.stringify([r.workspace, r.required])
          const old = identities.get(r.invocationId), previous = latest.get(r.invocationId)?.record
          let recovered = false
          // Match the collector's preserved settled-null transition, including mandatory
          // markers on every subsequent snapshot. Hash the exact parsed object, not line metadata.
          if (r.recovery !== undefined || previous?.recovery !== undefined || (previous?.settled && previous.reviewPath === null && r.reviewPath !== null)) {
            const recovery = r.recovery, original = history.get(recovery?.recordSha256)
            recovered = !!(recovery && recovery.kind === 'settled-null' && original?.settled && original.reviewPath === null &&
              original.review === recovery.review && original.invocationId === r.invocationId &&
              original.workspace === r.workspace && JSON.stringify(original.required) === JSON.stringify(r.required) &&
              r.settled && r.reviewPath === posix.join(r.workspace, 'final-review-' + r.invocationId + '.md') &&
              (hash(JSON.stringify(previous)) === recovery.recordSha256 || (previous?.reviewPath === r.reviewPath && previous.review === r.review && JSON.stringify(previous.recovery) === JSON.stringify(recovery))))
            if (!recovered) throw Error('invalid settled-null recovery provenance')
          }
          if (old && (old.identity !== identity || (old.settled && old.reviewPath !== r.reviewPath && !recovered))) snapshotGap(run, revision + ':' + run + ': conflicting collection identity ' + r.invocationId)
          identities.set(r.invocationId, { identity, settled: r.settled, reviewPath: r.reviewPath })
          for (const f of r.files || []) {
            const key = r.invocationId + '/' + f.path, previous = savedHashes.get(key)
            if (previous && previous !== f.sha256) snapshotGap(run, revision + ':' + run + ': conflicting saved hash ' + key)
            savedHashes.set(key, f.sha256)
          }
          latest.set(r.invocationId, { ...r, line: where, record: r })
          history.set(hash(JSON.stringify(r)), r)
        } catch (e) { snapshotGap(run, revision + ':' + run + ':' + where + ': malformed collection record: ' + e.message) }
      }
      collections.push({ run, scope, latest, savedHashes, collectionLines: collectionRecs.map(rec => rec.line) })
      if (onlyRun === null && current && run === current.run) for (const r of history.values()) {
        if (r.invocationId !== current.invocationId) continue
        const identity = JSON.stringify([r.workspace, r.required])
        if (currentIdentity !== null && currentIdentity !== identity) snapshotGap(run, revision + ':' + run + ': conflicting current collection identity across captured endpoints')
        currentIdentity = identity
        if (!pristine(r)) currentHistoryPristine = false
      }
    }
    return { tree, blob, archives, claims, saved, collections, valid }
  }
  function validateCollections(snapshot, revision, allowCurrent = true) {
    let valid = true
    const collectionGap = (run, text) => { valid = false; runGap(run, text) }
    const { tree, blob, archives, claims, saved } = snapshot
    for (const { run, scope, latest, savedHashes } of snapshot.collections) {
      for (const r of latest.values()) {
        const prefix = 'final-review-' + r.invocationId, assembled = 'assembled/' + prefix + '-final/'
        const archive = posix.join(posix.dirname(run), archiveOf(r))
        const files = new Map((r.files || []).map(f => [f.path, f.sha256]))
        const context = revision + ':' + run + ':' + r.line + ' ' + r.invocationId
        // A caller-bound prelaunch intent promises future artifacts; it grants no
        // archive/omission authority. Validate all history first and accept no claims.
        if (allowCurrent && current && run === current.run && pristine(r.record) &&
            currentHistoryPristine &&
            ![...tree.keys()].some(p => p.startsWith(archive + '/'))) continue
        if (!r.complete || !r.settled || !Array.isArray(r.gaps) || r.gaps.length) collectionGap(run, context + ': incomplete claimed collection')
        if (r.reviewPath === null) {
          if (r.review !== 'no work landed' || files.size) collectionGap(run, context + ': invalid null-review bundle')
        } else {
          if (!r.reviewPath.endsWith('/' + prefix + '.md') || !files.has(prefix + '.md')) collectionGap(run, context + ': incomplete claimed final report')
          for (const required of r.required) if (!files.has(required)) collectionGap(run, context + ': incomplete required bundle: ' + required)
        }
        if ((r.files || []).length !== files.size) collectionGap(run, context + ': conflicting duplicate manifest paths')
        for (const [key, sha256] of savedHashes) if (key.startsWith(r.invocationId + '/')) {
          const relative = key.slice(r.invocationId.length + 1)
          if (files.get(relative) !== sha256) collectionGap(run, context + ': previously saved claim lost: ' + relative)
        }
        const inputs = [...files.keys()].filter(p => p.startsWith(assembled))
        let bounded = false
        let boundedReportPresent = false
        try { boundedReportPresent = blob(posix.join(archive, prefix + '.md')).toString().startsWith('# Bounded captured-source review\n') } catch (e) { if (e.code) fail('review-inputs cannot run git: ' + e.code + ': ' + e.message) }
        if (r.assemblyArchive !== undefined || boundedReportPresent || (inputs.length && !files.has(assembled + 'digest.md'))) {
          try {
            validateFailedAssembly({ record: r, read: p => blob(posix.join(archive, p)), capturedSource: (b, h) => {
              for (const sha of [b, h]) if (git('rev-parse', '--verify', sha + '^{commit}').toString().trim() !== sha) throw Error('captured commit unavailable')
              return { changed: git('diff', '--no-renames', '--name-only', '-z', b + '..' + h).toString().split('\0').filter(Boolean), diff: p => git('diff', '--no-renames', b + '..' + h, '--', p).toString() }
            } })
            bounded = true
          } catch (e) { collectionGap(run, context + ': invalid failed assembly archive: ' + e.message) }
        }
        if (inputs.length && !bounded) for (const name of ['diffstat.txt', 'digest.md']) if (!files.has(assembled + name)) collectionGap(run, context + ': incomplete assembled bundle: ' + name)
        const clusters = [...files.keys()].filter(p => p.startsWith(prefix + '.cluster-') && /\.cluster-\d+\.md$/.test(p))
        if (clusters.length || files.has(assembled + 'clusters.json')) {
          try {
            const m = JSON.parse(blob(posix.join(archive, assembled + 'clusters.json')).toString())
            if (!files.has(assembled + 'clusters.json') || !Array.isArray(m.clusters) || (clusters.length && !m.clusters.length)) throw Error('missing manifest')
            for (const c of m.clusters) {
              if (!Array.isArray(c.slices)) throw Error('missing cluster slices')
              for (const slice of c.slices) if (!safe(slice) || !files.has(assembled + slice)) throw Error('missing claimed cluster slice')
            }
            // Only a dispatched cluster needs a report; a skipped one is complete without; no state is a gap.
            const stateGaps = clusterStateGaps(m, n => files.has(prefix + '.cluster-' + (n + 1) + '.md'))
            if (stateGaps.length) throw Error(stateGaps.join('; '))
          } catch (e) { collectionGap(run, context + ': incomplete split bundle: ' + e.message) }
        }
        for (const [relative, sha256] of files) {
          const p = posix.join(archive, relative)
          try { if (hash(blob(p)) !== sha256) collectionGap(run, context + ': saved hash mismatch: ' + p) }
          catch (e) { collectionGap(run, context + ': ' + e.message) }
          if (!buffering && !relevant(run)) continue
          saved.set(p, { sha256 })
          if (!bounded && (relative.startsWith(assembled) || relative === prefix + '.md.diff')) {
            const claim = { path: p, sha256, revision, run, recordLine: r.line, invocationId: r.invocationId, archive, report: archive + '/' + prefix + '.md' }
            if (claims.has(p) && claims.get(p).sha256 !== sha256) collectionGap(run, context + ': conflicting payload claim: ' + p)
            claims.set(p, claim)
          }
        }
        archives.push({ revision, run, recordLine: r.line, invocationId: r.invocationId, archive, report: r.reviewPath === null ? null : archive + '/' + prefix + '.md', files: r.files || [] })
      }
    }
    return valid
  }
  const collectionOrigins = []
  const declarationSuffix = '.collection-origin.json'
  const equalLines = (a, b) => a.length === b.length && a.every((line, n) => line === b[n])
  // Declarations confer semantics only after independent captured-byte and history checks.
  // Parse all runs first: malformed/conflicting mirror records remain evidence gaps.
  function authenticateOrigins(endpoint, revision, other, otherRevision, allowFallback) {
    const candidates = new Map()
    const declared = new Set([...endpoint.tree.keys()].filter(p => p.endsWith(declarationSuffix)).map(p => p.slice(0, -declarationSuffix.length)))
    if (allowFallback) for (const p of other.tree.keys()) {
      if (p.endsWith(declarationSuffix) && endpoint.tree.has(p.slice(0, -declarationSuffix.length))) declared.add(p.slice(0, -declarationSuffix.length))
    }
    for (const run of declared) {
      const sidecar = run + declarationSuffix
      const declarationRevision = endpoint.tree.has(sidecar) ? revision : otherRevision
      const declarationSnapshot = endpoint.tree.has(sidecar) ? endpoint : other
      const context = revision + ':' + sidecar
      try {
        const bytes = declarationSnapshot.blob(sidecar)
        if (endpoint.tree.has(sidecar) && other.tree.has(sidecar) && !bytes.equals(other.blob(sidecar))) throw Error('different declarations across captured endpoints')
        const d = JSON.parse(bytes.toString())
        if (!d || d.version !== 1 || d.kind !== 'collection-history-mirror' || !/^[a-f0-9]{64}$/.test(d.copySha256) ||
            !d.origin || !/^(?:[a-f0-9]{40}|[a-f0-9]{64})$/.test(d.origin.commit) || !/^[a-f0-9]{64}$/.test(d.origin.sha256) ||
            !safe(d.origin.run) || posix.basename(d.origin.run) !== 'run.md') throw Error('invalid collection origin declaration')
        if (pathRelevant(run)) reReadOrigins.add(d.origin.run)
        const copy = endpoint.collections.find(c => c.run === run)
        if (!copy || hash(endpoint.blob(run)) !== d.copySha256) throw Error('missing copy or copy hash mismatch')
        if (current?.run === run || run === d.origin.run) throw Error('mirror cannot be current run or its own origin')
        if (git('rev-parse', '--verify', d.origin.commit + '^{commit}').toString().trim() !== d.origin.commit) throw Error('origin must be a full commit')
        git('merge-base', '--is-ancestor', d.origin.commit, revision)
        const source = snapshot(d.origin.commit, d.origin.run)
        if (source.tree.has(d.origin.run + declarationSuffix) || endpoint.tree.has(d.origin.run + declarationSuffix)) throw Error('mirror origin cannot itself be a mirror')
        if (hash(source.blob(d.origin.run)) !== d.origin.sha256) throw Error('origin source hash mismatch')
        const historical = source.collections.find(c => c.run === d.origin.run)
        const retained = endpoint.collections.find(c => c.run === d.origin.run)
        if (!historical || !retained || !historical.collectionLines.length || !equalLines(copy.collectionLines, historical.collectionLines) ||
            !equalLines(historical.collectionLines, retained.collectionLines.slice(0, historical.collectionLines.length))) throw Error('origin requires exact complete ordered history retained as prefix')
        // Fatal decoding prevents different invalid byte sequences from becoming
        // equal replacement characters in the parser's raw-line projection.
        for (const bytes of [endpoint.blob(run), source.blob(d.origin.run), endpoint.blob(d.origin.run)]) {
          try { new TextDecoder('utf-8', { fatal: true }).decode(bytes) }
          catch { throw Error('invalid UTF-8 in mirror copy or origin source') }
        }
        const reviews = posix.join(posix.dirname(run), 'reviews')
        if ([...endpoint.tree.keys()].some(p => p.startsWith(reviews + '/') || (p === reviews && endpoint.tree.get(p).mode !== '120000'))) throw Error('mirror cannot own a sibling reviews archive')
        const validSourceCollections = validateCollections(source, d.origin.commit, false)
        if (!source.valid || !validSourceCollections) throw Error('historical source collection validation failed')
        for (const [p, claim] of source.saved) {
          if (hash(endpoint.blob(p)) !== claim.sha256) throw Error('historical source saved claim changed: ' + p)
        }
        for (const [key, sha256] of historical.savedHashes) if (retained.savedHashes.get(key) !== sha256) throw Error('historical source saved claim lost: ' + key)
        candidates.set(run, { copy, historical, d, declarationRevision })
      } catch (e) { runGap(run, context + ': invalid collection origin: ' + e.message) }
    }
    // Only authenticated declarations can remove an archive-owner candidate.
    // A forged sidecar must never suppress an otherwise ambiguous authoritative run.
    for (const [run, candidate] of candidates) {
      const matches = endpoint.collections.filter(c => !candidates.has(c.run) &&
        [...candidate.historical.latest.values()].some(source =>
          [...c.latest.values()].some(record => record.invocationId === source.invocationId && record.workspace === source.workspace)))
      if (matches.length !== 1 || matches[0].run !== candidate.d.origin.run) {
        runGap(run, revision + ':' + run + ': ambiguous collection origin identity')
        continue
      }
      collectionOrigins.push({ revision, run, declarationRevision: candidate.declarationRevision,
        origin: candidate.d.origin, copySha256: candidate.d.copySha256, collectionRecords: candidate.copy.collectionLines.length })
    }
    const valid = new Set(collectionOrigins.filter(o => o.revision === revision).map(o => o.run))
    endpoint.collections = endpoint.collections.filter(c => !valid.has(c.run))
  }
  let selected = changed, omitted = [], archives = [], slices = [], sourceAvailable = false, excludedTrees = []
  try {
    // Capture and validate current identity history at BOTH endpoints before any
    // pending-intent deferral; a settled identity cannot become fresh by replacement.
    const before = snapshot(base), after = snapshot(head)
    authenticateOrigins(before, base, after, head, true)
    authenticateOrigins(after, head, before, base, false)
    buffering = false
    for (const { run, text } of pending) classify(run, text)
    validateCollections(before, base)
    validateCollections(after, head)
    archives = after.archives
    for (const origin of collectionOrigins) {
      after.claims.delete(origin.run)
      after.claims.delete(origin.run + declarationSuffix)
    }
    // Previously claimed payload deletion/corruption stays reviewable even if its record was removed.
    for (const [p, claim] of before.saved) {
      try { if (hash(after.blob(p)) !== claim.sha256) gap(head + ': previously claimed payload hash changed: ' + p) }
      catch (e) { gap(head + ': previously claimed payload unavailable: ' + p) }
    }
    if (!gaps.length) {
      omitted = changed.filter(p => after.claims.has(p)).map(p => after.claims.get(p))
      selected = changed.filter(p => !after.claims.has(p))
    }
    if (trees.length) {
      const patchedSet = new Set(patchedImports)
      excludedTrees = trees.map(root => ({ root, files: selected.filter(p => treeOf(p) === root && !patchedSet.has(p)).length })).filter(t => t.files)
      selected = selected.filter(p => !treeOf(p) || patchedSet.has(p))
    }
    sourceAvailable = true
    // With zero omissions selected is the full captured range; a redundant long
    // path argv can exceed ARG_MAX even though the Git source is readable.
    const statPaths = omitted.length || patchedImports.length ? ['--', ...selected] : []
    const treeStat = () => execFileSync('git', ['diff', '--no-renames', '--stat', base + '..' + head, '--', '.', ...excludedTrees.map(t => ':(top,exclude,literal)' + t.root)], { cwd: repo, stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 64 * 1024 * 1024 })
    writeFileSync(join(out, 'diffstat.txt'), selected.length ? (excludedTrees.length && !statPaths.length ? treeStat() : git('diff', '--no-renames', '--stat', base + '..' + head, ...statPaths)) : '')
    if (!gaps.length) {
      mkdirSync(join(out, 'slices'), { recursive: true })
      for (const [n, p] of selected.entries()) {
        // Ordinals avoid collisions and platform filename limits for arbitrary Git paths.
        const slice = 'slices/' + String(n + 1).padStart(6, '0') + '.diff'
        writeFileSync(join(out, slice), patchedSlices.get(p) ?? git('diff', '--no-renames', base + '..' + head, '--', p))
        slices.push({ path: p, slice })
      }
    }
  } catch (e) { sourceAvailable = false; gap('captured input extraction unavailable: ' + e.message); selected = changed; omitted = [] }
  const result = { base, head, sourceAvailable, wholeRangeReady: false, status: gaps.length ? 'unavailable' : 'complete', changed: selected, slices, archives, collectionOrigins, omitted, excludedTrees, ...(importTrees ? { patchedImports } : {}), gaps, outOfRange }
  writeFileSync(join(out, 'review-inputs.json'), JSON.stringify(result, null, 2) + '\n')
  writeFileSync(join(out, 'generated-input-provenance.md'), [
    '## Generated-input provenance',
    'Captured range: ' + base + '..' + head,
    'Selection: ' + result.status + '; selected product/input paths: ' + selected.length + '; omitted historical payloads: ' + omitted.length + '.',
    'diffstat.txt describes selected product/input paths. Reports, findings and collection metadata remain ordinary review inputs.',
    ...collectionOrigins.map(o => '- Collection origin: ' + JSON.stringify(o)),
    ...omitted.map(o => '- ' + JSON.stringify(o)),
    ...excludedTrees.map(t => '- Excluded tree (not sliced; out of review scope): ' + t.root + '/, ' + t.files + ' changed files'),
    ...patchedImports.map(p => '- Patched under an excluded tree (selected; sliced against its baseline): ' + p),
    ...gaps.map(g => '- Selection/evidence gap (unavailable): ' + g),
    ...(outOfRange.length ? ['- Outside captured range: ' + outOfRange.length + ' informational entries (neither selected nor waived); the first ' + Math.min(outOfRange.length, OUT_OF_RANGE_SAMPLE) + ' are listed; the full list is review-inputs.json outOfRange.'] : []),
    ...outOfRange.slice(0, OUT_OF_RANGE_SAMPLE).map(g => '- Outside captured range (informational; neither selected nor waived): ' + g),
    'Open each report/archive at its recorded revision. Omission supplies no finding disposition or verdict.',
  ].join('\n') + '\n')
  console.log(JSON.stringify({ status: result.status, sourceAvailable, wholeRangeReady: false, dir: out, selected: selected.length, omitted: omitted.length, gaps }))
  process.exit(gaps.length ? 3 : 0)
}

const o = parse(process.argv.slice(2))
if (o.help || !o._.length) { console.log(USAGE); process.exit(o.help ? 0 : 2) }
const kind = o._[0]
if (!o.ledger) fail('--ledger is required')
let ledgerText = ''
try { ledgerText = readFileSync(o.ledger, 'utf8') } catch (e) { fail(`cannot read ledger ${o.ledger}: ${e.message}`) }
// A run that keeps progress records is read from them, never from its view. Its marker is
// format.json beside the ledger on the ordinary path (progress-ledger.mjs markerOf), or the engine
// run's one records/format.json. A run written before the records is read from its lines.
const markerFile = existsSync(markerOf(resolve(o.ledger))) ? markerOf(resolve(o.ledger)) : resolve(dirname(resolve(o.ledger)), '..', '..', 'format.json')
const progress = (() => {
  try { return readProgress(o.ledger, markerFile) }
  catch (e) { fail(`progress ledger ${o.ledger}: ${e.message}`) }
})()
const records = progress.marker ? progress.records : null
// A launch record (the engine's) or launch-args record (the Workflow coordinator's), the last one.
const launchOf = r => r.kind === 'launch'
  ? { epic: r.epic, branch: r.branch, worktree: r.integrationWorktree, runTag: r.runTag, invocationId: r.invocationId, mergeCheck: r.mergeCheck }
  : launchOfArgs(r.args)
const launchRecord = records ? records.filter(r => r.kind === 'launch' || r.kind === 'launch-args').pop() : null
const L = records ? (launchRecord ? launchOf(launchRecord) : {}) : launchFrom(ledgerText)
const epic = o.epic || L.epic, branch = o.branch || L.branch, worktree = o.worktree || L.worktree
if (!epic || !branch || !worktree) fail('epic, branch and integration worktree are needed: no Launch: line names them, and no --epic/--branch/--worktree was given')
const mergeCheck = o['merge-check'] ?? L.mergeCheck
const testPaths = o['test-paths'] ? list(o['test-paths']) : L.testPaths
const ws = dirname(resolve(o.ledger))
const runTag = o['run-tag'] || L.runTag || epic
const invocationId = L.invocationId
const reviewOutput = kind === 'bounded-review' || kind === 'bind-review-source' || kind === 'final-review' || (kind === 'assemble' && o.consumer === 'final-review')
if (reviewOutput && (typeof invocationId !== 'string' || !/^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(invocationId))) fail('review output needs a persisted filesystem-safe Launch invocationId')
if (o['invocation-id'] !== undefined && o['invocation-id'] !== invocationId) fail('--invocation-id must match the persisted Launch invocationId')
// Source facts use the existing compact Recovery transport (Launch lines are elided by digest).
const fullCommit = v => typeof v === 'string' && /^[0-9a-f]{40,64}$/.test(v)
// The launches and recovery records in ledger order: from the records, or from the lines of a run
// written before them.
const sourceFacts = () => records
  ? records.flatMap(r => r.kind === 'launch' || r.kind === 'launch-args' ? [{ launch: launchOf(r) }] : r.kind === 'recovery' ? [{ recovery: r.record }] : [])
  : ledgerText.split('\n').flatMap(line => {
    if (line.startsWith('Launch:')) return [{ launch: launchFrom(line) }]
    if (!line.startsWith('Recovery:')) return []
    try { return [{ recovery: JSON.parse(line.slice(9)) }] } catch { return [] }
  })
let boundSource = null
if (reviewOutput) for (const fact of sourceFacts()) {
  if (fact.launch) {
    const launch = fact.launch
    if (launch.invocationId !== invocationId || (!launch.reviewBase && !launch.reviewHead)) continue
    if (!fullCommit(launch.reviewBase) || !fullCommit(launch.reviewHead)) fail('invalid captured source in persisted Launch')
    if (boundSource && (boundSource.base !== launch.reviewBase || boundSource.head !== launch.reviewHead)) fail('conflicting persisted invocation source bindings; preserve bundle')
    boundSource = { invocationId, base: launch.reviewBase, head: launch.reviewHead }
    continue
  }
  const r = fact.recovery
  if (!r || typeof r !== 'object') continue
  const source = r.data?.reviewSource
  if (source?.invocationId !== invocationId && r.id !== 'review-source:' + invocationId) continue
  if (r.version !== 1 || r.kind !== 'deferred' || r.operation !== 'record' || !source || source.invocationId !== invocationId || !fullCommit(source.base) || !fullCommit(source.head)) fail('invalid persisted invocation source binding; preserve bundle as an evidence gap')
  if (boundSource && (boundSource.base !== source.base || boundSource.head !== source.head)) fail('conflicting persisted invocation source bindings; preserve bundle')
  boundSource = source
}
if (reviewOutput) {
  if (boundSource && ((o.base && o.base !== boundSource.base) || (o.head && o.head !== boundSource.head))) fail('invocation source mismatch; preserve existing partial bundle and use a fresh invocation identity for new source')
  if (kind === 'bind-review-source') {
    if (o.read) {
      if (!boundSource) fail('missing persisted invocation source binding')
      console.log(JSON.stringify(boundSource))
      process.exit(0)
    }
    if (!fullCommit(o.base) || !fullCommit(o.head)) fail('bind-review-source needs --base and --head as full captured commits (or --read)')
    if (!boundSource) {
      const prefix = 'final-review-' + invocationId
      const artifacts = readdirSync(ws).some(n => n === prefix + '.md' || n.startsWith(prefix + '.md.') || n.startsWith(prefix + '.cluster-'))
      let assembled = false
      try { assembled = readdirSync(join(ws, 'assembled')).some(n => n.startsWith(prefix + '-')) } catch (e) { if (e.code !== 'ENOENT') fail(e.message) }
      if (artifacts || assembled) fail('missing invocation source binding for existing partial bundle; preserve evidence gap')
      boundSource = { invocationId, base: o.base, head: o.head }
      const record = { version: 1, id: 'review-source:' + invocationId, kind: 'deferred', operation: 'record', reason: 'immutable invocation review source', evidence: [resolve(o.ledger)], data: { reviewSource: boundSource } }
      // Through the ledger's one writer: a recovery record on a run that keeps records, so the next
      // append, which renders the view from them, keeps it; a Recovery: line on a run written before.
      try { appendRecords(o.ledger, markerFile, undefined, [{ v: 1, kind: 'recovery', record }]) } catch (e) { fail('source binding persistence unavailable: ' + e.message) }
    }
    if (o.artifact) {
      for (const path of [o.artifact, o.artifact + '.diff']) {
        try { lstatSync(path); fail('partial artifact already exists; preserve it without rewriting: ' + path) } catch (e) { if (e.code !== 'ENOENT') fail(e.message) }
      }
    }
    console.log(JSON.stringify(boundSource))
    process.exit(0)
  }
  if (!boundSource && (!fullCommit(o.base) || !fullCommit(o.head))) fail('missing invocation source binding or full captured --base and --head; bind before artifact writes')
}
if (kind === 'review-inputs') {
  if (!o.base || !o.head || !o['out-dir']) fail('review-inputs needs --base, --head and --out-dir')
  // No inferred run path or command-line identity can replace persisted caller context.
  const run = o['review-run-file']
  const current = typeof run === 'string' && run === L.reviewRunFile &&
    run !== '' && !run.includes('\\') && !posix.isAbsolute(run) && run.split('/').every(s => s && s !== '.' && s !== '..') &&
    posix.basename(run) === 'run.md' && L.worktree === worktree &&
    typeof invocationId === 'string' && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(invocationId)
    ? { run, invocationId, workspace: ws, reviewPath: join(ws, 'final-review-' + invocationId + '.md') } : null
  reviewInputs(worktree, o.base, o.head, resolve(o['out-dir']), current, list(o['exclude-trees']), o['import-trees'] ? resolve(o['import-trees']) : null, o['declared-dir'] ? resolve(o['declared-dir']) : null)
}
// A bounded artifact is a new report, never a rewrite of an unavailable invocation.
// The writer rechecks captured source and inventory; sidecar claims alone grant no authority.
if (kind === 'bounded-review') {
  if (!boundSource || !['selection', 'draft', 'coverage', 'out'].every(k => o[k])) fail('bounded-review needs --selection, --draft, --coverage and --out plus persisted source')
  const { base, head } = boundSource
  const git = (...args) => execFileSync('git', ['--literal-pathspecs', ...args], { cwd: worktree, stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 64 * 1024 * 1024 }).toString()
  try {
    for (const sha of [base, head]) if (git('rev-parse', '--verify', sha + '^{commit}').trim() !== sha) throw Error('captured commit unavailable')
    const bytes = readFileSync(o.selection), selection = JSON.parse(bytes), coverage = JSON.parse(readFileSync(o.coverage, 'utf8'))
    const changed = git('diff', '--no-renames', '--name-only', '-z', base + '..' + head).split('\0').filter(Boolean)
    if (selection.base !== base || selection.head !== head || selection.status !== 'unavailable' || selection.sourceAvailable !== true ||
        selection.wholeRangeReady !== false || !Array.isArray(selection.omitted) || selection.omitted.length ||
        !Array.isArray(selection.gaps) || !selection.gaps.length || !selection.gaps.every(g => typeof g === 'string' && g.trim()) ||
        JSON.stringify(selection.changed) !== JSON.stringify(changed)) throw Error('bounded selection/source inventory mismatch')
    if (!Array.isArray(coverage.inspected) || !coverage.inspected.length) throw Error('actual inspected paths/hunks required')
    const seen = new Set()
    for (const item of coverage.inspected) {
      if (!item || !changed.includes(item.path) || seen.has(item.path) || !Array.isArray(item.hunks) || !item.hunks.length || !item.hunks.every(h => typeof h === 'string' && h.trim())) throw Error('invalid inspected coverage')
      // Exact captured hunk headers bind coverage to source rather than mutable checkout text.
      const diff = git('diff', '--no-renames', base + '..' + head, '--', item.path)
      for (const hunk of item.hunks) if (!diff.split('\n').includes(hunk) || !hunk.startsWith('@@ ')) throw Error('inspected hunk absent from captured source')
      seen.add(item.path)
    }
    const output = resolve(o.out)
    if (output !== join(ws, 'final-review-' + invocationId + '.md')) throw Error('output must be this invocation expected final report')
    if ([o.selection, o.draft, o.coverage].some(p => resolve(p) === output)) throw Error('preserve original bounded evidence')
    for (const p of [output, output + '.diff']) {
      try { lstatSync(p); throw Error('partial artifact already exists; preserve it: ' + p) } catch (e) { if (e.code !== 'ENOENT') throw e }
    }
    const draft = readFileSync(o.draft, 'utf8')
    const extraction = JSON.parse(execFileSync('bash', [join(here, 'report-verdict'), '--complete', '--source', invocationId + '/bounded-draft', resolve(o.draft)], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }))
    if (extraction.kind !== 'final-review' || !/^## Verdict\r?$/m.test(draft) || !/^## Untested scope\r?$/m.test(draft)) throw Error('bounded draft must use strict final-review headings')
    const verdict = 'not ready (unreviewed: whole-epic coverage and omission provenance remain incomplete)'
    const hash = b => createHash('sha256').update(b).digest('hex')
    const evidence = { base, head, selection: resolve(o.selection), selectionSha256: hash(bytes), draft: resolve(o.draft), draftSha256: hash(draft), coverage: resolve(o.coverage), coverageSha256: hash(readFileSync(o.coverage)), inspected: coverage.inspected, changed, unreviewedPaths: changed.filter(p => !seen.has(p)), gaps: selection.gaps, wholeRangeReady: false }
    const result = boundedReport(draft, evidence)
    writeFileSync(output, result, { flag: 'wx' })
    console.log(JSON.stringify({ verdict, path: output, wholeRangeReady: false }))
  } catch (e) { fail('bounded review unavailable: ' + e.message) }
  process.exit(0)
}
const planPath = o.plan || join(ws, `${epic}-plan.md`)

const B = await loadBuilders({
  epicId: epic, integrationBranch: branch, integrationWorktree: worktree, ledgerFile: resolve(o.ledger), skillsRoot, runTag, reviewRunFile: L.reviewRunFile, ...(typeof invocationId === 'string' && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(invocationId) ? { invocationId } : {}), dryRun: false,
  config: { mergeCheck: mergeCheck && !/^none\b/.test(mergeCheck) ? mergeCheck : 'none', ...(testPaths ? { testPaths } : {}) },
})

const need = (...ks) => { for (const k of ks) if (!o[k]) fail(`${kind} needs --${k}`) }
// A value that becomes one file or directory name must stay one path component:
// --instance names a directory this script empties recursively.
const component = (what, v) => {
  const s = String(v)
  if (s === '' || s === '.' || s === '..' || s.includes('/') || s.includes('\0')) fail(`${what} must be a single path component (no /, ., .., NUL or empty), got ${JSON.stringify(s)}`)
  return s
}
for (const k of ['id', 'n', 'instance']) if (o[k] !== undefined && o[k] !== true) component('--' + k, o[k])
// final-review assembles under its persisted identity, without the run tag.
if (kind === 'assemble' && o.consumer !== 'final-review') component('run tag', runTag)
component('epic', epic)
const commitId = value => {
  if (!/^[0-9a-f]{7,64}$/.test(String(value))) fail(`captured commit id required, got ${value}`)
  return value
}
const art = n => ({
  brief: `${ws}/task-${n}-brief.md`,
  report: `${ws}/task-${n}-report.md`,
  review: `${ws}/task-${n}-review.md`,
  diff: tag => `${ws}/task-${n}-review-${tag}.diff`,
})
const taskWorktree = id => `${worktree}/.worktrees/${String(branch).replace(/\//g, '-')}--task-${id}`
const task = () => ({ id: o.id, n: Number(o.n), branch: taskWorktree(o.id), base: o.base, head: o.head })
const readLines = k => readArg(k).split('\n').map(l => l.trim()).filter(Boolean)
const readArg = k => { try { return readFileSync(o[k], 'utf8').trim() } catch (e) { fail(`cannot read --${k} ${o[k]}: ${e.message}`) } }

// The two file readers project the fields they consume. Evidence values reach
// the existing evidence classifier, which reports bad entries as gaps.
function resultView(result, schema) {
  return Object.fromEntries(Object.keys(schema.properties)
    .filter(name => Object.hasOwn(result, name))
    .map(name => [name, result[name]]))
}

let text, label
switch (kind) {
  case 'check-evidence': {
    need('results-file')
    let replies
    try { replies = JSON.parse(readArg('results-file')) } catch (e) { fail(`invalid --results-file JSON: ${e.message}`) }
    if (!Array.isArray(replies) || !replies.every(r => r && typeof r.dispatch === 'string' && /^[^:]+:[^:]+/.test(r.dispatch) && r.result && typeof r.result === 'object' && !Array.isArray(r.result))) fail('--results-file must be an array of {dispatch, result} replies')
    for (const r of replies) B.recordCheckEvidence(resultView(r.result, B.CHECK_EVIDENCE_VIEW), r.dispatch)
    text = JSON.stringify(B.classifyCheckEvidence(), null, 2)
    label = 'check-evidence'
    break
  }
  case 'implement':
    need('id', 'n')
    text = B.implementPrompt(planPath, o.id, Number(o.n), branch, art(o.n), { parents: list(o.parents), reentry: !!o.reentry, recut: !!o.recut })
    label = `impl-${o.id}`
    break
  case 'verification-close': {
    need('id', 'result-file')
    let basis
    try { basis = JSON.parse(readArg('result-file')) } catch (e) { fail('invalid --result-file JSON: ' + e.message) }
    const problem = B.verificationProblem(basis, basis)
    if (problem || basis.reviewStatus !== 'CLEAN' || !basis.reportPath?.trim() || !basis.reviewPath?.trim()) fail(problem || 'independent verification report and review paths required')
    text = B.verificationClosePrompt(o.id, basis)
    label = 'close-only-' + o.id
    break
  }
  case 'review': {
    need('id', 'n', 'base', 'head')
    commitId(o.base); commitId(o.head)
    let outcome = {}
    if (o['result-file']) {
      try { outcome = JSON.parse(readArg('result-file')) } catch (e) { fail('invalid --result-file JSON: ' + e.message) }
      if (!outcome || typeof outcome !== 'object' || Array.isArray(outcome)) fail('--result-file must hold a RESULT object')
      outcome = resultView(outcome, B.REVIEW_RESULT_VIEW)
    }
    text = B.taskReviewPrompt({ ...outcome, ...task() }, planPath, art(o.n))
    label = `review-${o.id}`
    break
  }
  case 'fix': {
    need('id', 'n', 'base', 'kind', 'finding-file')
    if (!['review', 'seam', 'check'].includes(o.kind)) fail('--kind is review, seam or check')
    text = B.fixPrompt(task(), readArg('finding-file'), art(o.n), o.kind)
    label = o.kind === 'review' ? `fix-${o.id}` : `fix-${o.id}-${o.kind}`
    break
  }
  case 'seam-review':
    need('id', 'n', 'base', 'merge-base', 'head', 'overlap')
    commitId(o.base); commitId(o['merge-base']); commitId(o.head)
    text = B.seamReviewPrompt(task(), { seamOverlap: list(o.overlap), mergeBase: o['merge-base'], head: o.head }, branch, art(o.n))
    label = `seam-review-${o.id}`
    break
  case 'check-fix-review':
    need('id', 'n', 'pre-fix-head', 'head', 'errors-file')
    commitId(o['pre-fix-head']); commitId(o.head)
    text = B.checkFixReviewPrompt(task(), o['pre-fix-head'], readArg('errors-file'), art(o.n))
    label = `check-fix-review-${o.id}`
    break
  case 'merge': {
    need('id', 'n', 'base')
    if (o['review-bead']) B.reviewBeadOf.set(o.id, o['review-bead'])
    const r = { ...task(), stacked: !!o.stacked, seamCleared: !!o['seam-cleared'], composedWith: list(o.consumes) }
    text = B.mergePrompt(r, branch, worktree, o['resolved-bead'] || null, B.mergeCheckCommand, null)
    label = `merge-${o.id}`
    break
  }
  case 'plan': {
    need('ids')
    const mode = o.mode || 'refill'
    if (!['ready', 'rest', 'refill'].includes(mode)) fail('--mode is ready, rest or refill')
    text = B.planPrompt(epic, list(o.ids), `${epic}-plan.md`, list(o['reentry-ids']), mode)
    label = `plan-${mode}`
    break
  }
  case 'triage':
    need('id', 'blocker')
    text = B.triagePrompt(o.id, o.blocker, planPath)
    label = `triage-${o.id}`
    break
  case 'assemble': {
    need('consumer', 'instance')
    if (!['final-review', 'roast-code', 'history', 'assess'].includes(o.consumer)) fail('--consumer is final-review, roast-code, history or assess')
    const opts = { specPaths: list(o.spec), base: o.base || (reviewOutput ? boundSource?.base : L.reviewBase), head: o.head || (reviewOutput ? boundSource?.head : L.reviewHead) }
    opts.engineResult = o.consumer === 'roast-code' && o['engine-result']
    if (o.threshold !== undefined) { if (!/^\d+$/.test(o.threshold)) fail('--threshold is a non-negative integer'); opts.threshold = Number(o.threshold) }
    if (['final-review', 'roast-code'].includes(o.consumer) && (!opts.base || !opts.head)) fail('assemble needs captured --base and --head (or Launch reviewBase/reviewHead)')
    if (['final-review', 'roast-code'].includes(o.consumer)) { commitId(opts.base); commitId(opts.head) }
    text = B.assemblePrompt(o.consumer, o.instance, opts)
    // The workflow, not the assembler agent, empties the instance directory:
    // harness approval policies refuse an agent's rm -rf (spw-714).
    const outDir = B.assembleOutDir(o.consumer, o.instance)
    rmSync(outDir, { recursive: true, force: true })
    mkdirSync(join(outDir, 'slices'), { recursive: true })
    label = `assemble-${o.consumer}-${o.consumer === 'final-review' ? invocationId + '-' : ''}${o.instance}`
    break
  }
  case 'final-review': {
    need('mode')
    if (!['single', 'cluster', 'seam', 'stub'].includes(o.mode)) fail('--mode is single, cluster, seam or stub')
    const source = { base: o.base || (reviewOutput ? boundSource?.base : L.reviewBase), head: o.head || (reviewOutput ? boundSource?.head : L.reviewHead) }
    if (o.mode !== 'stub' && source.base && source.head) { commitId(source.base); commitId(source.head) }
    const reviewPath = `${ws}/final-review-${invocationId}.md`
    const clusterPath = n => `${ws}/final-review-${invocationId}.cluster-${n}.md`
    const posInt = k => { if (!/^[1-9]\d*$/.test(String(o[k]))) fail(`--${k} is a positive integer`); return Number(o[k]) }
    // --reviewed N1,N2|none: the cluster ordinals whose review returned a verdict, in the order given.
    const reviewedPaths = () => {
      need('reviewed')
      if (o.reviewed === 'none') return []
      const ns = list(o.reviewed)
      if (!ns.length || !ns.every(n => /^[1-9]\d*$/.test(n))) fail('--reviewed is positive cluster numbers, comma-separated, or none')
      return ns.map(n => clusterPath(Number(n)))
    }
    if (o.mode === 'single') {
      if (!source.base || !source.head) fail('final-review needs captured --base and --head (or Launch reviewBase/reviewHead)')
      const sweep = o.sweep === 'deferred' ? B.SWEEP_DEFERRED : o.sweep ? readArg('sweep')
        : (records ? recordSweep(records) : lastSweep(ledgerText)) ?? (L.sweep === 'deferred' ? B.SWEEP_DEFERRED : null)
      const metrics = o.metrics ? readLines('metrics') : records ? records.filter(r => r.kind === 'metrics').slice(-4).map(renderLine) : lastMetrics(ledgerText)
      text = B.finalReviewPrompt(epic, branch, worktree, resolve(o.ledger), planPath, sweep, metrics, { dir: o.dir || null, capped: !!o.capped, provenanceGap: null, selectionPath: o.dir ? o.dir + '/review-inputs.json' : null, reviewPath, base: source.base, head: source.head })
      label = `final-review-${invocationId}-single`
    } else if (o.mode === 'cluster') {
      need('dir', 'cluster', 'name')
      if (!source.base || !source.head) fail('final-review needs captured --base and --head (or Launch reviewBase/reviewHead)')
      const n = posInt('cluster')
      text = B.finalClusterReviewPrompt(n, o.name, o.dir, clusterPath(n), epic, branch, worktree, source)
      label = `final-review-${invocationId}-cluster-${n}`
    } else if (o.mode === 'seam') {
      need('dir')
      const paths = reviewedPaths()
      if (!source.base || !source.head) fail('final-review needs captured --base and --head (or Launch reviewBase/reviewHead)')
      text = B.finalSeamReviewPrompt(o.dir, paths, reviewPath, epic, branch, worktree, o.unreviewed ? readLines('unreviewed') : [], source)
      label = `final-review-${invocationId}-seam`
    } else {
      need('unreviewed')
      text = B.finalReviewStubPrompt(reviewedPaths(), readLines('unreviewed'), reviewPath, source)
      label = `final-review-${invocationId}-stub`
    }
    break
  }
  default:
    fail(`unknown kind ${kind}\n${USAGE}`)
}

if (o.stdout) { process.stdout.write(text + '\n'); process.exit(0) }
const out = o.out || join(ws, 'dispatch', `${label}.${kind === 'check-evidence' ? 'json' : 'md'}`)
mkdirSync(dirname(out), { recursive: true })
writeFileSync(out, text + '\n')
if (!o.quiet) console.log(out)
