// The replay harness's driver (its source up to the span-scan marker) as a module, for the tests
// that drive the coordinator runtime without running the harness's own scenarios. Not a test.
//
// harnessDriver(names, edits) imports the driver and returns the named bindings. edits are
// [find, replace] pairs applied to the driver source in order; each must match exactly once, so a
// fault injection whose anchor moved fails here instead of silently testing nothing.
import { readFileSync } from 'node:fs'
import path from 'node:path'
import { fileURLToPath, pathToFileURL } from 'node:url'

const harnessPath = path.join(path.dirname(fileURLToPath(import.meta.url)), 'replay-harness.mjs')
const MARKER = '// ---------- template-literal span scan'

export async function harnessDriver(names, edits = []) {
  const text = readFileSync(harnessPath, 'utf8')
  const end = text.indexOf(MARKER)
  if (end < 0) throw new Error(`replay-harness.mjs: driver marker ${JSON.stringify(MARKER)} not found`)
  let source = text.slice(0, end)
  const all = [['const here = path.dirname(fileURLToPath(import.meta.url))', 'const here = ' + JSON.stringify(path.dirname(harnessPath))], ...edits]
  for (const [find, put] of all) {
    const n = source.split(find).length - 1
    if (n !== 1) throw new Error(`replay-harness.mjs driver: edit anchor matched ${n} times, want 1: ${JSON.stringify(find.slice(0, 80))}`)
    source = source.replace(find, () => put)
  }
  // A data: module has no base URL: resolve the driver's relative imports against the harness file.
  const base = pathToFileURL(harnessPath)
  source = source.replace(/^(import\s[^\n]*?\sfrom\s+)(['"])(\.{1,2}\/[^'"\n]+)\2/gm, (_, head, q, spec) => head + q + new URL(spec, base).href + q)
  return import('data:text/javascript;base64,' + Buffer.from(source + `\nexport { ${names.join(', ')} }`).toString('base64'))
}
