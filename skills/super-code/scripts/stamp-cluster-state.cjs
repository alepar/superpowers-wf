// stampClusterState CLI; see the stamp-cluster-state wrapper for the contract.
const fs = require('node:fs'), path = require('node:path')
const { stampClusterState } = require('../../super-auto/scripts/collection-records.cjs')
const usage = () => { console.error('usage: stamp-cluster-state DIR [--skip NAME=REASON]... [--skip-all REASON [--dispatch NAME]...]'); process.exit(2) }
const [dir, ...rest] = process.argv.slice(2)
if (!dir) usage()
const skipped = new Map(), dispatched = new Set()
let skipAll = null
for (let i = 0; i < rest.length; i += 2) {
  if (rest[i] === '--skip-all' && rest[i + 1]) { skipAll = rest[i + 1]; continue }
  if (rest[i] === '--dispatch' && rest[i + 1]) { dispatched.add(rest[i + 1]); continue }
  const m = rest[i] === '--skip' && /^([^=]+)=(.+)$/.exec(rest[i + 1] ?? '')
  if (!m) usage()
  skipped.set(m[1], m[2])
}
const file = path.join(dir, 'clusters.json')
if (!fs.existsSync(file)) { console.log('stamp: no manifest'); process.exit(0) }
let manifest
try { manifest = JSON.parse(fs.readFileSync(file, 'utf8')) } catch (e) { console.error('stamp: clusters.json is not JSON: ' + e.message); process.exit(2) }
if (!manifest || !Array.isArray(manifest.clusters)) { console.error('stamp: clusters.json has no clusters array'); process.exit(2) }
const names = new Set(manifest.clusters.map(c => c?.name))
for (const n of [...skipped.keys(), ...dispatched]) if (!names.has(n)) { console.error('stamp: --skip names no cluster: ' + n); process.exit(2) }
if (skipAll) for (const n of names) if (!dispatched.has(n) && !skipped.has(n)) skipped.set(n, skipAll)
const out = stampClusterState(manifest, skipped)
const tmp = file + '.tmp-' + process.pid
fs.writeFileSync(tmp, JSON.stringify(out, null, 2) + '\n'); fs.renameSync(tmp, file)
console.log('stamp: ' + out.clusters.length + ' clusters (' + skipped.size + ' skipped)')
