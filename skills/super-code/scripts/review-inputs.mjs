// review-inputs.mjs — captured-Git review input selection, slicing and generated-input provenance.
// Invoked through ./review-inputs (bash wrapper, checks for node). Usage: --help.
// Exit codes: 0 complete, 2 bad input, 3 selection unavailable (gaps).
//
// Mechanical captured-Git selection only. Collection metadata remains the authority;
// directory names alone never grant an exemption.
import { readFileSync, writeFileSync, mkdirSync, readdirSync, lstatSync, existsSync } from 'node:fs'
import { dirname, join, resolve, posix } from 'node:path'
import { execFileSync } from 'node:child_process'
import { createHash } from 'node:crypto'
import assemblyArchive from './assembly-archive.cjs'
const { validateFailedAssembly } = assemblyArchive
import collectionRecords from '../../super-auto/scripts/collection-records.cjs'
import { read as readProgress, markerOf } from './progress-ledger.mjs'
const { clusterStateGaps, runScope, ownRecord, archiveOf } = collectionRecords

const OUT_OF_RANGE_SAMPLE = 20

const USAGE = `usage: review-inputs --base SHA --head SHA --out-dir DIR (--worktree DIR | --ledger FILE) [options]

Captured-Git selection, slices and generated-input provenance. Writes diffstat.txt, slices/,
review-inputs.json and generated-input-provenance.md under --out-dir.

options:
  --base SHA                  full captured base commit (required)
  --head SHA                  full captured head commit (required)
  --out-dir DIR               output directory; must be absent or hold only an empty slices/ (required)
  --worktree DIR              git worktree to inspect (required unless --ledger supplies it)
  --ledger FILE               progress ledger supplying worktree/invocation context
  --review-run-file PATH      captured run.md path for pending current-invocation deferral
  --exclude-trees T1,T2       comma-separated vendored roots left unsliced and counted per tree
  --import-trees SCRIPT       script reporting patched files under excluded trees (needs --exclude-trees)
  --declared-dir DIR          declared-imports directory passed to --import-trees
  --help                      show this help

exit codes: 0 complete, 2 bad input, 3 selection unavailable (gaps), 4 node unavailable`

const FLAGS = new Set(['help'])
function fail(msg) { process.stderr.write(`review-inputs: ${msg}\n`); process.exit(2) }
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

function launchOfArgs(a) {
  return { worktree: a.integrationWorktree, invocationId: a.invocationId, reviewRunFile: a.reviewRunFile }
}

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
  return { worktree: f.integrationWorktree, invocationId: f.invocationId, reviewRunFile: f.reviewRunFile }
}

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
    if (!/^[0-9a-f]{40,64}$/.test(String(sha))) fail('needs full captured --base and --head commits')
    try { if (git('rev-parse', '--verify', sha + '^{commit}').toString().trim() !== sha) throw Error() }
    catch (e) { fail('cannot verify captured commit ' + sha + (e.message ? ': ' + (e.code ? e.code + ': ' : '') + e.message.trim() : '')) }
  }
  try {
    const entries = readdirSync(out)
    const emptySlices = entries.length === 1 && entries[0] === 'slices' && lstatSync(join(out, 'slices')).isDirectory() && !lstatSync(join(out, 'slices')).isSymbolicLink() && readdirSync(join(out, 'slices')).length === 0
    if (lstatSync(out).isSymbolicLink() || (entries.length && !emptySlices)) fail('refuses existing partial output; preserve it: ' + out)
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
    } catch (e) { fail('cannot run import-trees ' + importTrees + ': ' + (e.message ?? '').trim() + (e.stderr ? ': ' + String(e.stderr).trim() : '')) }
  } else if (importTrees) fail('--import-trees needs --exclude-trees')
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
        try { boundedReportPresent = blob(posix.join(archive, prefix + '.md')).toString().startsWith('# Bounded captured-source review\n') } catch (e) { if (e.code) fail('cannot run git: ' + e.code + ': ' + e.message) }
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
if (o.help) { console.log(USAGE); process.exit(0) }
if (o._.length) fail('unexpected positional argument: ' + o._[0])
if (!o.base || !o.head || !o['out-dir']) fail('needs --base, --head and --out-dir')

let L = {}
let ws = null
if (o.ledger) {
  let ledgerText = ''
  try { ledgerText = readFileSync(o.ledger, 'utf8') } catch (e) { fail(`cannot read ledger ${o.ledger}: ${e.message}`) }
  const markerFile = existsSync(markerOf(resolve(o.ledger))) ? markerOf(resolve(o.ledger)) : resolve(dirname(resolve(o.ledger)), '..', '..', 'format.json')
  const progress = (() => {
    try { return readProgress(o.ledger, markerFile) }
    catch (e) { fail(`progress ledger ${o.ledger}: ${e.message}`) }
  })()
  const records = progress.marker ? progress.records : null
  const launchOf = r => r.kind === 'launch'
    ? { worktree: r.integrationWorktree, invocationId: r.invocationId }
    : launchOfArgs(r.args)
  const launchRecord = records ? records.filter(r => r.kind === 'launch' || r.kind === 'launch-args').pop() : null
  L = records ? (launchRecord ? launchOf(launchRecord) : {}) : launchFrom(ledgerText)
  ws = dirname(resolve(o.ledger))
}

const worktree = o.worktree || L.worktree
if (!worktree) fail('needs --worktree DIR (or --ledger with a Launch worktree)')
const invocationId = L.invocationId
const run = o['review-run-file']
const current = ws && typeof run === 'string' && run === L.reviewRunFile &&
  run !== '' && !run.includes('\\') && !posix.isAbsolute(run) && run.split('/').every(s => s && s !== '.' && s !== '..') &&
  posix.basename(run) === 'run.md' && L.worktree === worktree &&
  typeof invocationId === 'string' && /^[A-Za-z0-9][A-Za-z0-9_-]{0,127}$/.test(invocationId)
  ? { run, invocationId, workspace: ws, reviewPath: join(ws, 'final-review-' + invocationId + '.md') } : null

reviewInputs(worktree, o.base, o.head, resolve(o['out-dir']), current, list(o['exclude-trees']), o['import-trees'] ? resolve(o['import-trees']) : null, o['declared-dir'] ? resolve(o['declared-dir']) : null)
