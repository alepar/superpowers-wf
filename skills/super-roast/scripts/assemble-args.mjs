// assemble-args.mjs — build super-roast's engine `args` from this skill's own prompt files.
// Invoked through ./assemble-args (bash wrapper, checks for node). Usage: --help.
// Exit codes: 0 ok, 2 bad input, 3 prompt-file drift (a block or marker the assembly expects is missing).
import { readFileSync, writeFileSync, existsSync } from 'node:fs'
import { execFileSync } from 'node:child_process'
import { dirname, join, resolve } from 'node:path'
import { fileURLToPath } from 'node:url'

const SKILL = resolve(dirname(fileURLToPath(import.meta.url)), '..')
const USAGE = `usage: assemble-args --mode pr|design --inputs <header inputs> [options]

  --iteration <N|post-cap audit>  round number (default 1); rounds >= 2 require --prior-report
  --prior-report <path>           previous round's report; switches scouts to the late-round
                                  stance and adds the regression lane/lens
  --punch-listed <file>           prior round's punch-listed keys: the punch-list file's JSON array, or one \`[SEV] <location>\` per
                                  line: findings the caller left unfixed on purpose (needs
                                  --prior-report; sub-Blocking only)
  --profile <text>                environment profile for the reporter (default: infer)
  --spec <path>                   design mode: the spec under review (required)
  --context <text|@file>          design mode: caller context the spec must satisfy
  --repo <dir> --base <ref> --head <ref>
                                  PR mode: captures verified commits for diff/source commands
                                  and computes triage's stat
  --diff-stat <text|@file>        PR mode: triage input instead of computing it with git
  --exclude <glob>                PR mode, repeatable: a repo-root-relative glob dropped from the
                                  diff command and the computed stat (the caller passes the
                                  list; this script keeps none)
  --import-trees <script> --import-root <root> [--declared-dir <dir>]
                                  PR mode (design mode ignores them), with --repo/--base/--head;
                                  --import-root repeatable:
                                  runs the import-trees script over the summarized roots; files
                                  the range patched under them join the triage listing and get
                                  their own diff command (each against its baseline)
  --artifact <text>               PR mode: how scouts/judges name the change (default: --inputs)
  --independence <text>           independence label (default: the harness family, from --harness
                                  (default claude), ending \` · rung: manual fan-out\`)
  --review-readiness <json|@file> source coverage/provenance/basis evidence; omission is unknown
  --config <json|@file>           merged over the defaults (models merged per key)
  --harness <name> --resolved-models <json|@file>
                                  the run's harness and tier -> model map (given together):
                                  config.models then holds each role's resolved model and the
                                  independence family follows the harness. Without them,
                                  or with an empty value or map ({}), config.models holds
                                  tier names (light|standard|strong|top); a tier the map
                                  lacks keeps its tier name (noted on stderr)
  --seats-safe                    add prompts.seatsSafe (static-review wording for seat retries)
  --report-dir <dir> --topic <slug> [--date YYYY-MM-DD]
                                  print the report path the orchestrator writes to
  --out <file>                    write args JSON here (default: stdout)
  --quiet                         omit output-path announcements (use with --out)`

const die = (code, msg) => { process.stderr.write(`assemble-args: ${msg}\n`); process.exit(code) }
const drift = msg => die(3, `prompt-file drift: ${msg}`)

// ---- argv ----
const opt = {}
const excludes = []
const importRoots = []
const argv = process.argv.slice(2)
for (let i = 0; i < argv.length; i++) {
  const a = argv[i]
  if (a === '--help' || a === '-h') { console.log(USAGE); process.exit(0) }
  if (a === '--seats-safe') { opt.seatsSafe = true; continue }
  if (a === '--quiet') { opt.quiet = true; continue }
  if (!a.startsWith('--') || i + 1 >= argv.length) die(2, `bad argument '${a}'\n${USAGE}`)
  if (a === '--exclude') { excludes.push(argv[++i]); continue }
  if (a === '--import-root') { importRoots.push(argv[++i]); continue }
  opt[a.slice(2).replace(/-([a-z])/g, (_, c) => c.toUpperCase())] = argv[++i]
}
const known = ['mode','inputs','iteration','priorReport','punchListed','profile','spec','context','repo','base','head','diffStat','artifact','independence','reviewReadiness','config','harness','resolvedModels','seatsSafe','reportDir','topic','date','out','quiet','importTrees','declaredDir']
for (const k of Object.keys(opt)) if (!known.includes(k)) die(2, `unknown option --${k.replace(/[A-Z]/g, c => '-' + c.toLowerCase())}`)
const textArg = v => v?.startsWith('@') ? readFileSync(v.slice(1), 'utf8') : v

const mode = opt.mode
if (!opt.harness !== (opt.resolvedModels === undefined)) die(2, '--harness and --resolved-models go together')
let resolved = null
// A run that resolved no tier (a harness without a tier table and no --model-map) passes an
// empty value or {}: the same as no map, so config.models holds tier names.
const modelsText = opt.resolvedModels === undefined ? '' : textArg(opt.resolvedModels).trim()
if (modelsText) {
  try { resolved = JSON.parse(modelsText) } catch (e) { die(2, `--resolved-models is not JSON: ${e.message}`) }
  if (!resolved || Array.isArray(resolved) || typeof resolved !== 'object') die(2, '--resolved-models must be a JSON object of tier -> model')
  if (Object.keys(resolved).length === 0) resolved = null
}
if (mode !== 'pr' && mode !== 'design') die(2, '--mode must be pr or design')
if (!opt.inputs) die(2, '--inputs is required (spec paths, or branch@sha vs base@sha, or PR#)')
let reviewReadiness = { coverage: 'unknown', provenance: 'unknown', basis: '' }
let cycle, scopedAmend = false
if (opt.reviewReadiness !== undefined) {
  let r
  try { r = JSON.parse(textArg(opt.reviewReadiness)) }
  catch (e) { die(2, `--review-readiness is not readable JSON: ${e.message}`) }
  if (!r || Array.isArray(r) || !['complete', 'bounded', 'unknown'].includes(r.coverage)
      || !['available', 'unavailable', 'unknown'].includes(r.provenance) || typeof r.basis !== 'string'
      || (r.coverage === 'complete' && r.provenance === 'available' && !r.basis.trim()))
    die(2, '--review-readiness needs coverage complete|bounded|unknown, provenance available|unavailable|unknown, and a string basis (nonempty for complete/available)')
  const { cycle: frozenCycle, scopedAmend: scoped, ...readiness } = r
  reviewReadiness = readiness
  cycle = frozenCycle
  scopedAmend = mode === 'design' && scoped === true
}
const iteration = opt.iteration ?? '1'
const numbered = /^\d+$/.test(iteration)
if (numbered && Number(iteration) < 1) die(2, '--iteration must be >= 1')
if (numbered && Number(iteration) >= 2 && !opt.priorReport && !scopedAmend) die(2, `iteration ${iteration} needs --prior-report (rounds >= 2 run the late-round shape)`)
if (numbered && Number(iteration) === 1 && opt.priorReport && !scopedAmend) die(2, 'iteration 1 takes no --prior-report')
if (opt.priorReport && !existsSync(opt.priorReport)) die(2, `prior report not found: ${opt.priorReport}`)
const late = !!opt.priorReport || scopedAmend
let punchListed = ''
if (opt.punchListed) {
  if (!late) die(2, '--punch-listed needs --prior-report (it names the prior round\'s findings)')
  if (!existsSync(opt.punchListed)) die(2, `punch-listed file not found: ${opt.punchListed}`)
  // The punch-list file is a JSON array of keys (scope-dispositions --roast-keys); a hand-written
  // list may still give one key per line. Either way every key is checked, never split.
  const text = readFileSync(opt.punchListed, 'utf8')
  let keys = null
  if (text.trim().startsWith('[')) { try { const v = JSON.parse(text); if (Array.isArray(v)) keys = v } catch {} }
  if (keys === null) keys = text.split('\n').map(l => l.trim()).filter(Boolean)
  const bad = keys.find(k => typeof k !== 'string' || !/^\[(Should-fix|Nit|FYI)\] \S/.test(k) || /[\x00-\x1f\x7f\u2028\u2029]/.test(k))
  if (bad) die(2, `--punch-listed: not a sub-Blocking \`[SEV] <location>\` key: ${bad}`)
  punchListed = keys.join('\n')
}
if (mode === 'design' && !opt.spec) die(2, 'design mode needs --spec')
if ((opt.reportDir || opt.topic) && !(opt.reportDir && opt.topic)) die(2, '--report-dir and --topic go together')

// ---- prompt-file parsing: headings and fences, fence-aware ----
const read = f => readFileSync(join(SKILL, f), 'utf8')
function sections(text) {
  const out = []; let cur = null, inFence = false
  for (const line of text.split('\n')) {
    if (/^```/.test(line)) inFence = !inFence
    if (!inFence && /^## /.test(line)) { cur = { heading: line.slice(3).trim(), lines: [] }; out.push(cur); continue }
    if (cur) cur.lines.push(line)
  }
  return out
}
function fences(lines) {
  const out = []; let buf = null
  for (const line of lines) {
    if (/^```/.test(line)) { if (buf) { out.push(buf.join('\n')); buf = null } else buf = []; continue }
    if (buf) buf.push(line)
  }
  return out
}
const firstFence = text => {
  const f = fences(text.split('\n'))
  if (!f.length) drift('no fenced prompt block')
  return f[0]
}
const section = (secs, pred, file) => secs.find(s => pred(s.heading)) ?? drift(`${file}: section not found (${pred})`)
const fence = (sec, i, file) => fences(sec.lines)[i] ?? drift(`${file}: '## ${sec.heading}' has no fenced block ${i}`)
const prose = sec => sec.lines.join('\n').trim()

// Replace a marker that stands on a line of its own, exactly once.
function replaceLine(block, marker, value, where) {
  const lines = block.split('\n')
  const idx = lines.findIndex(l => l.trim() === marker)
  if (idx < 0) drift(`${where}: marker ${marker} not on a line of its own`)
  lines[idx] = value
  return lines.join('\n')
}
function replaceAll(block, marker, value, where) {
  if (!block.includes(marker)) drift(`${where}: marker ${marker} missing`)
  return block.split(marker).join(value)
}
// The output contract's category bullet names the lane/lens; fill it with this dispatch's name.
function fillCategory(block, name, noun, where) {
  const re = /- \*\*category:\*\*[^\n]*(\n {2,}[^\n]*)*/
  if (!re.test(block)) drift(`${where}: category bullet not found`)
  return block.replace(re, () => `- **category:** \`${name}\` — this dispatch's ${noun} name, verbatim (required)`)
}
const MARKERS = ['[LANE]', '[LENS]', '[ITERATION_STANCE]', '[RECALL_POLICY]', '[SEAT PROCEDURE]', '[SPEC_FILE_PATH', '[REQUIREMENTS / EPIC]', '[DIFF FILE LIST']
function assertClean(text, where) {
  const left = MARKERS.filter(m => text.includes(m))
  if (left.length) drift(`${where}: unfilled marker(s) ${left.join(', ')}`)
}

// ---- iteration stance ----
function stanceBlocks(secs, file) {
  const sec = section(secs, h => h.startsWith('Iteration stance'), file)
  const [s1, r1, s2, r2] = [0, 1, 2, 3].map(i => fence(sec, i, file))
  if (!s1.startsWith('A rubber-stamp') || !s2.startsWith('A rubber-stamp')) drift(`${file}: iteration stance blocks out of order`)
  if (!r1.startsWith('## High recall') || !r2.startsWith('## Late-round leads')) drift(`${file}: recall-policy blocks out of order`)
  return late ? { stance: s2, recall: r2 } : { stance: s1, recall: r1 }
}

// ---- inputs for the artifact under review ----
const shell = s => "'" + String(s).replaceAll("'", "'\\''") + "'"
// A Markdown code span: the fence is one backtick longer than the longest run inside, padded
// with a space when the text starts or ends with a backtick or space (CommonMark strips one).
const code = s => {
  const t = String(s), fence = '`'.repeat(Math.max(0, ...(t.match(/`+/g) ?? []).map(r => r.length)) + 1)
  const pad = /^[` ]|[` ]$/.test(t) ? ' ' : ''
  return fence + pad + t + pad + fence
}
// A git failure's first message line plus the first line of git's own stderr (its `fatal:` reason).
const gitError = e => [e.message.split('\n')[0], String(e.stderr ?? '').trim().split('\n')[0]].filter(Boolean).join(': ')
let source = null
if (mode === 'pr' && (opt.repo || opt.base || opt.head)) {
  if (!(opt.repo && opt.base && opt.head)) die(2, '--repo, --base and --head go together')
  try {
    const commit = ref => execFileSync('git', ['-C', opt.repo, 'rev-parse', '--verify', '--end-of-options', `${ref}^{commit}`], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim()
    source = { repo: resolve(opt.repo), base: commit(opt.base), head: commit(opt.head) }
  } catch (e) { die(2, `cannot resolve PR source commits: ${gitError(e)}`) }
}
const pathspec = excludes.length ? [':(top)', ...excludes.map(g => `:(top,exclude,glob)${g}`)] : []
const diffCmd = source ? `git -C ${shell(source.repo)} diff ${source.base}...${source.head}${pathspec.length ? ' -- ' + pathspec.map(shell).join(' ') : ''}` : null
// Files the range patched under an imported tree (vendor/, third_party/): an exclude pathspec
// drops them from diffCmd, so they get a command of their own, each against its baseline.
// PR-mode flags, like the source flags: design mode ignores them, so one argv serves both modes.
if ((opt.importTrees || opt.declaredDir || importRoots.length) && !(opt.importTrees && importRoots.length)) die(2, '--import-trees needs at least one --import-root (and --import-root, --declared-dir need --import-trees)')
if (mode === 'pr' && opt.importTrees && !source) die(2, '--import-trees needs --repo, --base and --head')
let patchedImports = [], patchedCmd = null
if (mode === 'pr' && opt.importTrees) {
  const script = resolve(opt.importTrees)
  const declared = opt.declaredDir ? ['--declared-dir', resolve(opt.declaredDir)] : []
  let top, trees
  try {
    top = execFileSync('git', ['-C', opt.repo, 'rev-parse', '--show-toplevel'], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim()
    trees = JSON.parse(execFileSync('bash', [script, 'trees', ...declared, source.base, source.head, ...importRoots], { cwd: top, encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'], maxBuffer: 64 * 1024 * 1024 })).trees
  } catch (e) { die(2, `import-trees failed: ${gitError(e)}`) }
  if (!Array.isArray(trees)) die(2, 'import-trees printed no trees array')
  patchedImports = trees.flatMap(t => t.patched ?? [])
  if (patchedImports.length) patchedCmd = `(cd ${shell(top)} && bash ${[script, 'diff', '--unified', '10', ...declared, source.base, source.head, ...importRoots].map(shell).join(' ')})`
}
const diffCmds = patchedCmd ? `${code(diffCmd)}, and the files patched under imported trees use ${code(patchedCmd)}` : code(diffCmd)
const sourceInput = source
  ? `Captured source: base ${source.base}, head ${source.head}. Read source with ${code(`git -C ${shell(source.repo)} show ${source.head}:<path>`)}; all diffs use ${diffCmds}.`
  : 'The caller supplied patch data without a repository source pair. Review that data; obtain captured base/head commit identities before opening repository source or running a reproduction.'
const artifact = opt.artifact ?? opt.inputs
function triageInput() {
  if (mode === 'design') return `Spec file: ${opt.spec} — read it.`
  if (opt.diffStat) return textArg(opt.diffStat).trim()
  if (!diffCmd) die(2, 'PR mode needs --diff-stat, or --repo/--base/--head to compute it')
  try {
    const range = `${source.base}...${source.head}`
    const names = execFileSync('git', ['-C', opt.repo, 'diff', '--name-status', range, ...(pathspec.length ? ['--', ...pathspec] : [])], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim()
    const stat = execFileSync('git', ['-C', opt.repo, 'diff', '--shortstat', range, ...(pathspec.length ? ['--', ...pathspec] : [])], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] }).trim()
    const patched = patchedImports.length ? `\nPatched under imported trees (in scope; diff: \`${patchedCmd}\`):\n${patchedImports.map(p => `M\t${p}`).join('\n')}` : ''
    return `Diff ${range}:\n${names}${patched}\n${stat}`
  } catch (e) { die(2, `git diff failed: ${gitError(e)}`) }
}

// ---- config defaults (rosters read from the skill's own files) ----
let rostersMd
try { rostersMd = read('lens-rosters.md') } catch (e) { drift(`lens-rosters.md not readable: ${e.code ?? e.message}`) }
const triageMd = read('triage-prompt.md')
const listFrom = (text, re, what) => {
  const m = text.match(re); if (!m) drift(`${what} not found`)
  return [...m[1].matchAll(/['`]([a-z0-9-]+)['`]/g)].map(x => x[1])
}
const coreLanesDefault = listFrom(triageMd, /Core lanes \(([^)]*)\) always run/, 'triage-prompt.md core-lane list')
const coreLensesDefault = listFrom(rostersMd, /`config\.coreLenses`\*\*[^`]*`\[([^\]]*)\]`/, 'lens-rosters.md config.coreLenses')
const widenLensesDefault = listFrom(rostersMd, /`config\.widenLenses`\*\*[^`]*`\[([^\]]*)\]`/, 'lens-rosters.md config.widenLenses')
// Each role runs at a tier; the run's harness resolves a tier to its concrete model.
const ROLE_TIER = { triage: 'standard', scout: 'strong', dedupe: 'top', judge: 'standard', reporter: 'top' }
// A tier the map lacks (a partial --model-map) keeps its tier name, as with no map, and is
// noted on stderr: never a failure, so a roast is never degraded by it.
function modelsFor() {
  const table = resolved
  const unresolved = new Set()
  const models = Object.fromEntries(Object.entries(ROLE_TIER).map(([role, tier]) => {
    if (!table) return [role, tier]
    if (!table[tier]) { unresolved.add(tier); return [role, tier] }
    return [role, table[tier]]
  }))
  for (const tier of unresolved) process.stderr.write(`assemble-args: tier '${tier}' unresolved in --resolved-models: its roles keep the tier name\n`)
  return models
}
const override = opt.config ? (() => { try { return JSON.parse(textArg(opt.config)) } catch (e) { die(2, `--config is not JSON: ${e.message}`) } })() : {}
const config = {
  remainderCap: 50,
  iterationCap: 3,
  ...(mode === 'pr' ? { coreLanes: coreLanesDefault } : { coreLenses: coreLensesDefault, widenLenses: widenLensesDefault }),
  ...override,
  models: { ...modelsFor(), ...(override.models ?? {}) },
}
const rosterKey = mode === 'pr' ? 'coreLanes' : 'coreLenses'
if (late && !config[rosterKey].includes('regression')) config[rosterKey] = [...config[rosterKey], 'regression']
if (!late) config[rosterKey] = config[rosterKey].filter(n => n !== 'regression')
if (scopedAmend) {
  config.coreLenses = ['regression', 'failure-mode']
  config.widenLenses = []
}

// ---- scouts ----
const prompts = { scouts: {} }
if (mode === 'pr') {
  const file = 'scout-prompts-pr.md', secs = sections(read(file))
  const pre = fence(section(secs, h => h === 'Shared preamble', file), 0, file)
  const { stance, recall } = stanceBlocks(secs, file)
  let base = replaceAll(pre, '[ITERATION_STANCE]', stance, file)
  base = replaceLine(base, '[RECALL_POLICY]', recall, file)
  const diffLine = '- The diff (patch/hunks) under review.'
  if (!base.includes(diffLine)) drift(`${file}: inputs diff line not found`)
  base = base.replace(diffLine, () => `- The diff under review: ${artifact}${diffCmd ? ` (\`${diffCmd}\`)` : ''}${patchedCmd ? `, plus the files patched under imported trees (\`${patchedCmd}\`)` : ''}.`)
  for (const sec of secs.filter(s => s.heading.startsWith('Lane: '))) {
    const name = sec.heading.slice('Lane: '.length).split(/[\s(]/)[0]
    if (name === 'regression' && !late) continue
    let p = replaceLine(base, '[LANE]', fence(sec, 0, file), `${file} lane ${name}`)
    p = fillCategory(p, name, 'lane', `${file} lane ${name}`)
    assertClean(p, `scout ${name}`)
    prompts.scouts[name] = p + '\n\n' + sourceInput
  }
  for (const n of config.coreLanes) if (!prompts.scouts[n]) drift(`${file}: core lane '${n}' has no Lane block`)
} else {
  const file = 'scout-prompts-design.md', secs = sections(read(file))
  const core = fence(section(secs, h => h === 'Shared core', file), 0, file)
  const { stance, recall } = stanceBlocks(secs, file)
  let base = replaceAll(core, '[ITERATION_STANCE]', stance, file)
  base = replaceLine(base, '[RECALL_POLICY]', recall, file)
  base = replaceAll(base, '[SPEC_FILE_PATH — read it]', `${opt.spec} — read it`, file)
  base = replaceLine(base, '[REQUIREMENTS / EPIC]', opt.context ? textArg(opt.context).trim() : 'none supplied', file)
  for (const sec of secs.filter(s => s.heading.startsWith('Lens: '))) {
    const label = sec.heading.slice('Lens: '.length)
    const block = fence(sec, 0, file)
    if (label.startsWith('domain:')) {
      let p = replaceLine(base, '[LENS]', block, `${file} domain template`)
      p = fillCategory(p, 'domain:{{DOMAIN}}', 'lens', `${file} domain template`)
      assertClean(p, 'scoutDomainTemplate')
      prompts.scoutDomainTemplate = p
      continue
    }
    for (const name of label.split(' (')[0].split(' / ').map(s => s.trim())) {
      if (name === 'regression' && !late) continue
      let p = replaceLine(base, '[LENS]', block, `${file} lens ${name}`)
      p = fillCategory(p, name, 'lens', `${file} lens ${name}`)
      assertClean(p, `scout ${name}`)
      prompts.scouts[name] = p
    }
  }
  if (!prompts.scoutDomainTemplate) drift(`${file}: domain template not found`)
  for (const n of [...config.coreLenses, ...(config.widenLenses ?? [])]) if (!prompts.scouts[n]) drift(`${file}: lens '${n}' has no Lens block`)
}

// ---- triage, dedupe ----
{
  const t = firstFence(triageMd)
  const line = t.split('\n').find(l => l.startsWith('[SPEC_FILE_PATH') && l.includes('[DIFF FILE LIST'))
  if (!line) drift('triage-prompt.md: input marker line not found')
  prompts.triage = t.replace(line, () => triageInput())
  assertClean(prompts.triage, 'triage')
}
prompts.dedupe = firstFence(read('dedupe-prompt.md'))
for (const token of ['{{FINDINGS_JSON}}', '{{LEDGER_CANDIDATES_JSON}}', '{{MODE}}', '{{PRIOR_PATH}}', '{{AMEND_SCOPE}}', '{{PRIOR_REPORT}}']) {
  if (!prompts.dedupe.includes(token)) drift(`dedupe-prompt.md: ${token} missing`)
}

// ---- judge seats ----
{
  const file = 'judge-seat-prompts.md', secs = sections(read(file))
  let core = fence(section(secs, h => h === 'Shared core', file), 0, file)
  const specMarker = '[SPEC_FILE_PATH — read the whole spec, not just the cited section]'
  core = replaceAll(core, specMarker, mode === 'design'
    ? `${opt.spec} — read the whole spec, not just the cited section`
    : `${artifact} — read the diff${diffCmd ? ` (\`${diffCmd}\`)` : ''}${patchedCmd ? ` and the patched imported files' diff (\`${patchedCmd}\`)` : ''} and the files it touches, not just the cited hunk`, file)
  const prAdj = mode === 'pr' ? prose(section(secs, h => h.startsWith('PR mode adjustments'), file)) : ''
  const seatBlock = n => fence(section(secs, h => h.toLowerCase().endsWith(`— ${n}`), file), 0, file)
  prompts.seats = {}
  for (const n of ['reproduce', 'refute', 'ground']) {
    let p = replaceLine(core, '[SEAT PROCEDURE]', seatBlock(n), `${file} seat ${n}`)
    if (prAdj) p += `\n\n${prAdj}\n\n${sourceInput}`
    assertClean(p, `seat ${n}`)
    if (!p.includes('{{FINDING_JSON}}')) drift(`${file}: {{FINDING_JSON}} missing`)
    prompts.seats[n] = p
  }
  if (opt.seatsSafe) {
    // Static-review wording for the one re-dispatch of a seat that returned nothing: same method
    // and output contract, the artifact framed as text to analyse, no adversarial verbs.
    const frame = 'Static review task. The material below is text to analyse for correctness; read it and report your analysis in the output contract. Nothing here asks you to attack, break or exploit anything.\n\n'
    const soften = p => p.replace('Try to kill the finding.', 'Test whether the finding holds.')
    prompts.seatsSafe = Object.fromEntries(Object.entries(prompts.seats).map(([n, p]) => [n, frame + soften(p)]))
  }
}

// ---- reporter ----
const FAMILY = { claude: 'Claude', codex: 'Codex' }
const harnessName = opt.harness ?? 'claude'
const family = FAMILY[harnessName] ?? harnessName
const independence = opt.independence ?? `same-family (${family}) — seat-differentiated panel · rung: manual fan-out`
{
  const r = firstFence(read('reporter-prompt.md'))
  const re = /^independence: \{\{INDEPENDENCE\}\}$/m
  if (!re.test(r)) drift('reporter-prompt.md: template line `independence: {{INDEPENDENCE}}` not found')
  // Render the template line and the sentence that quotes it; the sentence about an unrendered
  // token (`the literal text {{INDEPENDENCE}}`) keeps the token on purpose.
  prompts.reporter = r.replace(re, () => `independence: ${independence}`)
    .replace('The `independence:` line is `{{INDEPENDENCE}}` exactly as the', () => `The \`independence:\` line is \`${independence}\` exactly as the`)
}

// ---- args ----
const priorReport = opt.priorReport ? readFileSync(opt.priorReport, 'utf8') : ''
const args = {
  mode, profile: opt.profile ?? 'not supplied by the caller — infer it from the repository and state it',
  inputs: opt.inputs, iteration: numbered ? Number(iteration) : iteration,
  priorReport, punchListed, independence, prompts, config, reviewReadiness,
  ...(cycle ? { cycle } : {}),
  ...(source ? { source } : {}),
}
const json = JSON.stringify(args, null, 2)

// --topic and --date become part of one file name under --report-dir.
const component = (what, v) => {
  if (typeof v !== 'string' || v === '' || v === '.' || v === '..' || v.includes('/') || v.includes('\0')) die(2, `${what} must be a single path component (no /, ., .., NUL or empty), got ${JSON.stringify(v)}`)
}
if (opt.reportDir) { component('--topic', opt.topic); if (opt.date !== undefined) component('--date', opt.date) }
const report = opt.reportDir ? (() => {
  const d = new Date(), pad = n => String(n).padStart(2, '0')
  const date = opt.date ?? `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`
  const n = numbered ? iteration : iteration.toLowerCase().replace(/[^a-z0-9]+/g, '-')
  return join(opt.reportDir, `${date}-${opt.topic}-roast-${mode}-${n}.md`)
})() : null

if (opt.out) writeFileSync(opt.out, json + '\n')
if (!opt.out) process.stdout.write(json + '\n')
else if (!opt.quiet) console.log(`args: ${opt.out}`)
if (report && !opt.quiet) console.log(`report: ${report}`)
const roster = config[rosterKey]
const conditional = Object.keys(prompts.scouts).filter(n => !roster.includes(n) && !(config.widenLenses ?? []).includes(n))
process.stderr.write(`round: ${iteration} (${late ? 'late: regression + dedupe materiality' : 'round 1: high recall'}) · core ${roster.join(', ')}` +
  (mode === 'pr' ? ` · conditional ${conditional.join(', ')}` : ' · domain template') + '\n')
